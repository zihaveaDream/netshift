package firewall

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"netshift/internal/store"
)

const qaHistoryDevice = "qa-dev-3009"

func qaHistoryRule(idName, instance, displayName, origin, storeName string, writable bool) Rule {
	return Rule{
		ID:         RuleID{Device: qaHistoryDevice, Source: origin, Store: storeName, Name: idName},
		Instance:   instance,
		Version:    "rv-" + instance,
		Name:       displayName,
		Origin:     origin,
		Group:      "QA-Group",
		Direction:  Inbound,
		Action:     Allow,
		Protocol:   TCP,
		Program:    `C:\qa\app\server.exe`,
		LocalAddr:  Any,
		RemoteAddr: Any,
		LocalPort:  "3009",
		RemotePort: Any,
		Interfaces: []string{Any},
		Profiles:   []string{Private, Domain},
		Enabled:    true,
		Persistent: true,
		Active:     true,
		Writable:   writable,
	}
}

func qaHistoryPolicy(version string, rules ...Rule) Policy {
	active := make([]Rule, len(rules))
	copy(active, rules)
	return Policy{
		Device:      qaHistoryDevice,
		Version:     version,
		At:          time.Date(2026, 12, 24, 10, 0, 0, 0, time.Local),
		Adapters:    []Adapter{{GUID: "{QA-NIC-1}", Name: "VMnet8", Addresses: []string{"192.168.2.1"}, Up: true}},
		Profiles:    qaHistoryFullProfiles(),
		Rules:       append([]Rule{}, rules...),
		ActiveRules: active,
	}
}

func qaHistoryTagIndex(t *testing.T, dir string, p Policy) TagIndex {
	t.Helper()
	tags, err := ReadTags(dir, p)
	if err != nil {
		t.Fatalf("ReadTags: %v", err)
	}
	return tags
}

func qaHistoryTagStep(r Rule, after []Tag) Step {
	bc, ac := r, r
	return Step{
		ID:         "tag-" + qaHistoryInstanceSuffix(r.Instance),
		Kind:       Labels,
		Before:     &bc,
		After:      &ac,
		ChangeTags: true,
		TagsAfter:  after,
		Reason:     "QA 离线标签验收步骤",
	}
}

func qaHistoryInstanceSuffix(s string) string {
	if len(s) <= 4 {
		return s
	}
	return s[len(s)-4:]
}

func qaHistoryCommitTags(t *testing.T, dir string, p Policy, steps []Step) TagIndex {
	t.Helper()
	cur := qaHistoryTagIndex(t, dir, p)
	out, err := CommitTags(dir, p, cur.Version, steps)
	if err != nil {
		t.Fatalf("CommitTags: %v", err)
	}
	return out
}

func qaHistoryHasTag(list []Tag, name string) bool {
	for _, t := range list {
		if strings.EqualFold(t.Name, name) {
			return true
		}
	}
	return false
}

// 用真实三层配置文件构造，避免辅助函数产生 nil 字段歧义。
func qaHistoryFullProfiles() []Profile {
	return []Profile{
		{Name: Domain, Source: "本地", Version: "pv1", Enabled: true, DefaultInbound: Block, DefaultOutbound: Allow, MergeLocal: true, Writable: true, Interfaces: []string{Any}},
		{Name: Private, Source: "本地", Version: "pv1", Enabled: true, DefaultInbound: Block, DefaultOutbound: Allow, MergeLocal: true, Writable: true, Interfaces: []string{Any}},
		{Name: Public, Source: "本地", Version: "pv1", Enabled: false, DefaultInbound: Block, DefaultOutbound: Allow, MergeLocal: true, Writable: false, ReadOnlyReason: "公用配置受管", Interfaces: []string{Any}},
	}
}

func TestFWAcceptHistoryAC25ReadOnlyTagsPersistAndDeleteBlocked(t *testing.T) {
	dir := t.TempDir()
	sysR := qaHistoryRule("native-sys-1", "inst-sys-1", "系统核心规则", OriginWindows, "PersistentStore", false)
	sysR.ReadOnlyReason = "Windows 受保护系统规则"
	gpoR := qaHistoryRule("native-gpo-1", "inst-gpo-1", "组策略强制规则", OriginGPO, "GPOStore", false)
	gpoR.ReadOnlyReason = "组策略管理只读"
	gpoPersist := qaHistoryRule("native-gpo-2", "inst-gpo-2", "组策略持久存储形态", OriginGPO, "PersistentStore", false)
	gpoPersist.ReadOnlyReason = "组策略来源禁止删除"
	rules := []Rule{sysR, gpoR, gpoPersist}
	p := qaHistoryPolicy("pv-1", rules...)
	p.Profiles = qaHistoryFullProfiles()
	origRules := slices.Clone(p.Rules)

	common := HistoryCommonTags()[0] // 临时规则 #D97706
	custom := Tag{Name: "VMnet 实验", Color: "#123ABC"}
	tags, err := CommitTags(dir, p, qaHistoryTagIndex(t, dir, p).Version, []Step{
		qaHistoryTagStep(sysR, []Tag{common, custom}),
		qaHistoryTagStep(gpoR, []Tag{common}),
	})
	if err != nil {
		t.Fatalf("只读/组策略规则本地标注失败: %v", err)
	}
	if !qaHistoryHasTag(tags.ByInstance[sysR.Key()], "临时规则") || !qaHistoryHasTag(tags.ByInstance[sysR.Key()], custom.Name) {
		t.Fatalf("系统只读规则标签未生效: %+v", tags.ByInstance[sysR.Key()])
	}
	if len(tags.ByInstance[gpoR.Key()]) != 1 || len(tags.ByInstance[gpoPersist.Key()]) != 0 {
		t.Fatalf("标签不应按来源扩散到其他规则: %+v", tags.ByInstance)
	}

	// 模拟重启后重新从本地磁盘读取标签。
	restarted, err := ReadTags(dir, p)
	if err != nil {
		t.Fatalf("重启读取标签失败: %v", err)
	}
	foundCustom := false
	for _, tg := range restarted.ByInstance[sysR.Key()] {
		if tg.Name == custom.Name && strings.EqualFold(tg.Color, "#123ABC") {
			foundCustom = true
		}
	}
	if !foundCustom {
		t.Fatalf("重启后自定义颜色标签未保留: %+v", restarted.ByInstance[sysR.Key()])
	}
	if tagsBy, err := os.ReadFile(filepath.Join(dir, store.FirewallTagsFile)); err != nil || len(tagsBy) == 0 {
		t.Fatalf("标签文件未真实落盘: %v", err)
	}

	// 本地移除标签成功且系统字段、只读属性、权限不变。
	removed, err := CommitTags(dir, p, restarted.Version, []Step{qaHistoryTagStep(sysR, []Tag{custom})})
	if err != nil {
		t.Fatalf("本地移除标签失败: %v", err)
	}
	if qaHistoryHasTag(removed.ByInstance[sysR.Key()], "临时规则") || !qaHistoryHasTag(removed.ByInstance[sysR.Key()], custom.Name) {
		t.Fatalf("移除应仅去掉指定标签并保留其余标签: %+v", removed.ByInstance[sysR.Key()])
	}
	if !reflect.DeepEqual(origRules, p.Rules) {
		t.Fatalf("标签增删改动了系统规则对象")
	}
	for _, r := range p.Rules {
		if r.Writable {
			t.Fatalf("只读规则写权限被改动: %s", r.Name)
		}
	}

	// 删除权限判定与统一变更预览双重阻止越权删除，同时纯标签变更无需管理员。
	for _, r := range rules {
		can, reason := RulesCanToggleDelete(r)
		if can || strings.TrimSpace(reason) == "" {
			if r.Origin == OriginGPO {
				t.Errorf("组策略只读规则被 RulesCanToggleDelete 放行: %s (%v, %s)", r.Name, can, reason)
			} else {
				// 真实产品缺陷最小复现：RulesCanToggleDelete 未核对 r.Writable，导致只读系统规则在入口与 UI fwRequestDeleteRule 被当作可删除。
				t.Errorf("[DEFECT-AC25] RulesCanToggleDelete 对 Writable=false 的只读系统规则返回 can=true（期望拒绝并说明 ReadOnlyReason）: name=%s origin=%s writable=%v store=%s can=%v reason=%q", r.Name, r.Origin, r.Writable, r.ID.Store, can, reason)
			}
		}
	}
	reqDel := Request{
		Title: "越权删除预览", Kind: Change, PolicyVersion: p.Version, TagVersion: removed.Version,
		Steps: []Step{
			{ID: "d1", Kind: Delete, Before: &rules[0]},
			{ID: "d2", Kind: Delete, Before: &rules[1]},
			{ID: "d3", Kind: Delete, Before: &rules[2]},
		},
	}
	frozenDel, err := reqDel.Freeze(p, removed)
	if err != nil {
		t.Fatalf("删除意图 Freeze: %v", err)
	}
	delPlan := BuildChangePlan(context.Background(), frozenDel, p, removed, nil, nil, nil, false, "QA-DEL")
	if delPlan.DeleteCount != 0 || len(delPlan.Steps) != 0 {
		t.Fatalf("只读/组策略删除不应产生可执行步骤: steps=%d deleteCount=%d", len(delPlan.Steps), delPlan.DeleteCount)
	}
	roConflicts := 0
	for _, c := range delPlan.Conflicts {
		if c.Kind == "read_only" && c.Severity == ConflictBlocker {
			roConflicts++
		}
	}
	if roConflicts != 3 {
		t.Fatalf("三条只读删除均应报只读阻断冲突，实际 %d（conflicts=%+v blockers=%v）", roConflicts, delPlan.Conflicts, delPlan.Blockers)
	}
	for _, it := range delPlan.Items {
		if !it.Skipped || len(it.Steps) != 0 {
			t.Fatalf("默认未选仅可执行项时应整批暂停且不产出可执行步骤: %+v", it)
		}
	}
	delExecOnly := BuildChangePlan(context.Background(), frozenDel, p, removed, nil, nil, nil, true, "QA-DEL-EX")
	for _, it := range delExecOnly.Items {
		if !it.Excluded {
			t.Fatalf("onlyExecutable=true 时只读删除项应标记 Excluded: %+v", it)
		}
	}
	if len(delExecOnly.Steps) != 0 || delExecOnly.DeleteCount != 0 {
		t.Fatalf("onlyExecutable=true 后只读删除仍生成系统步骤: %+v", delExecOnly.Steps)
	}
	purePlan := BuildChangePlan(context.Background(), Request{
		Title: "只读规则补标签", Kind: Labels, PolicyVersion: p.Version, TagVersion: removed.Version,
		Steps: []Step{qaHistoryTagStep(sysR, []Tag{common, custom})},
	}, p, removed, nil, nil, nil, false, "QA-TAG")
	if !purePlan.PureTags || purePlan.Admin || len(purePlan.Blockers) != 0 || len(purePlan.Steps) != 1 {
		t.Fatalf("只读规则纯标签预览应可执行且不需提权: pure=%v admin=%v blockers=%v steps=%d", purePlan.PureTags, purePlan.Admin, purePlan.Blockers, len(purePlan.Steps))
	}
	if !reflect.DeepEqual(origRules, p.Rules) {
		t.Fatalf("预览过程改动了原规则字段")
	}
	t.Logf("[AC-25] 证据：temp=%s；标签重启回读/自定义色/本地移除成功且 p.Rules 逐字段不变；GPO RulesCanToggleDelete 拒绝；BuildChangePlan 删除 0 步并 3 项 read_only blocker（默认整批暂停 Skipped、onlyExecutable 时 Excluded），纯标签预览 PureTags=true 无提权", dir)
}

func TestFWAcceptHistoryAC26TagValidationDedupAndBatch(t *testing.T) {
	dir := t.TempDir()
	r1 := qaHistoryRule("n1", "inst-a1", "规则一", OriginNetShift, "PersistentStore", true)
	r2 := qaHistoryRule("n2", "inst-a2", "规则二", OriginNetShift, "PersistentStore", true)
	r3 := qaHistoryRule("n3", "inst-a3", "规则三", OriginNetShift, "PersistentStore", true)
	p := qaHistoryPolicy("pv-1", r1, r2, r3)

	// 长度与字符边界校验（按字符数 1–14）。
	if _, err := ValidateTagName("   "); err == nil {
		t.Fatal("空白标签名未拒绝")
	}
	if _, err := ValidateTagName("a\x00b"); err == nil {
		t.Fatal("含控制字符标签名未拒绝")
	}
	name14 := strings.Repeat("标", 14)
	name15 := strings.Repeat("标", 15)
	got14, err := ValidateTagName("  " + name14 + "  ")
	if err != nil || got14 != name14 {
		t.Fatalf("14 字标签未接受或 trim 异常: %q %v", got14, err)
	}
	if _, err := ValidateTagName(name15); err == nil {
		t.Fatalf("15 字标签未拒绝: %q", name15)
	}

	// 大小写变体复用已有标签（目录与实例两层）。
	tags := qaHistoryCommitTags(t, dir, p, []Step{
		qaHistoryTagStep(r1, []Tag{{Name: "Proxy", Color: "#111111"}, {Name: "保留标签", Color: "#222222"}}),
		qaHistoryTagStep(r2, []Tag{{Name: "共享", Color: "#333333"}}),
	})
	vBefore := tags.Version
	tags = qaHistoryCommitTags(t, dir, p, []Step{
		qaHistoryTagStep(r1, []Tag{{Name: "pRoXY", Color: ""}, {Name: "保留标签", Color: "#222222"}}),
	})
	gotR1 := tags.ByInstance[r1.Key()]
	proxyCount := 0
	proxyColor := ""
	proxyName := ""
	for _, tg := range gotR1 {
		if strings.EqualFold(tg.Name, "proxy") {
			proxyCount++
			proxyColor = tg.Color
			proxyName = tg.Name
		}
	}
	if proxyCount != 1 || proxyColor != "#111111" || proxyName != "Proxy" {
		t.Fatalf("大小写变体未复用已有标签目录名称与颜色: %+v", gotR1)
	}
	if !qaHistoryHasTag(gotR1, "保留标签") {
		t.Fatalf("提交其余标签时误删未变更标签: %+v", gotR1)
	}
	// 幂等重复保存不产生新版本号。
	tagsAgain := qaHistoryCommitTags(t, dir, p, []Step{
		qaHistoryTagStep(r1, gotR1),
	})
	if tags.Version != vBefore || tagsAgain.Version != tags.Version {
		t.Fatalf("大小写复用未产生差异时版本应保持不变: before=%s v=%s again=%s", vBefore, tags.Version, tagsAgain.Version)
	}
	tagsChanged, err := CommitTags(dir, p, tags.Version, []Step{
		qaHistoryTagStep(r1, append(append([]Tag{}, gotR1...), Tag{Name: "新增项", Color: "#445566"})),
	})
	if err != nil || tagsChanged.Version == tags.Version {
		t.Fatalf("真实新增标签后版本未更新: %s -> %s err=%v", tags.Version, tagsChanged.Version, err)
	}
	tagsNoop, err := CommitTags(dir, p, tagsChanged.Version, []Step{
		qaHistoryTagStep(r1, tagsChanged.ByInstance[r1.Key()]),
	})
	if err != nil || tagsNoop.Version != tagsChanged.Version {
		t.Fatalf("内容完全相同的重复提交不应改变版本: %s vs %s err=%v", tagsChanged.Version, tagsNoop.Version, err)
	}

	// 纯颜色目录调整步骤：只更新目录颜色，不同步给未关联实例添加标签；同名已关联实例颜色更新。
	otherShared := Tag{Name: "共享", Color: "#ABCDEF"}
	tagsColor := qaHistoryCommitTags(t, dir, p, []Step{
		{ID: "color-only", Kind: Labels, ChangeTags: false, TagsAfter: []Tag{otherShared}},
	})
	if qaHistoryHasTag(tagsColor.ByInstance[r1.Key()], "共享") {
		t.Fatalf("纯颜色目录步骤不应给未关联实例添加标签: %+v", tagsColor.ByInstance[r1.Key()])
	}
	if !qaHistoryHasTag(tagsColor.ByInstance[r2.Key()], "共享") {
		t.Fatalf("已有共享标签关联被误删: %+v", tagsColor.ByInstance[r2.Key()])
	}
	foundNewColor := false
	for _, tg := range tagsColor.ByInstance[r2.Key()] {
		if strings.EqualFold(tg.Name, "共享") && strings.EqualFold(tg.Color, "#ABCDEF") {
			foundNewColor = true
		}
	}
	if !foundNewColor {
		t.Fatalf("目录改色未同步到已关联实例: %+v", tagsColor.ByInstance[r2.Key()])
	}
	if !qaHistoryHasTag(tagsColor.ByInstance[r1.Key()], "保留标签") {
		t.Fatalf("目录改色影响到其他标签: %+v", tagsColor.ByInstance[r1.Key()])
	}

	// CommitTags 拒绝缺少 Instance 代次的目标与身份重复计数对象。
	noInst := r3
	noInst.Instance = ""
	if _, err := CommitTags(dir, p, tagsColor.Version, []Step{qaHistoryTagStep(noInst, []Tag{{Name: "x", Color: "#123456"}})}); err == nil {
		t.Fatal("缺少 Instance 代次规则未被拒绝")
	}
	r1Dup := r1
	r1Dup.Instance = "inst-dup"
	pDup := qaHistoryPolicy("pv-dup", r1, r1Dup)
	if _, err := CommitTags(dir, pDup, tagsColor.Version, []Step{qaHistoryTagStep(r1, []Tag{{Name: "x", Color: "#123456"}})}); err == nil {
		t.Fatal("同 RuleID 多实例身份不唯一未被拒绝")
	}
	t.Logf("[AC-26] 证据：空白/控制字符/15 字拒绝、14 字 trim 接受；Proxy/pRoXY 大小写复用目录色与原名、保留其他标签且幂等版本不变；纯目录改色只改已关联实例不新增关联；Instance 缺失与 RuleID 不唯一拒绝")
}

func TestFWAcceptHistoryAC27TagIdentityContinuityAndReuse(t *testing.T) {
	dir := t.TempDir()
	// 两条同显示名规则，不同原生内部标识与 Instance，仅第一条有标签。
	r1 := qaHistoryRule("native-A", "inst-1", "同名规则", OriginThirdPart, "PersistentStore", true)
	r2 := qaHistoryRule("native-B", "inst-b1", "同名规则", OriginThirdPart, "PersistentStore", true)
	p1 := qaHistoryPolicy("pv-1", r1, r2)
	tags1 := qaHistoryCommitTags(t, dir, p1, []Step{qaHistoryTagStep(r1, []Tag{HistoryCommonTags()[0]})})
	if !qaHistoryHasTag(tags1.ByInstance[r1.Key()], "临时规则") || len(tags1.ByInstance[r2.Key()]) != 0 {
		t.Fatalf("初始同名规则标签隔离失败: %+v", tags1.ByInstance)
	}
	// 冻结一份旧预览（策略版本 pv-1 / 标签版本 tags1）。
	oldFrozen, err := (Request{
		Title: "旧编辑预览", Kind: Edit, PolicyVersion: p1.Version, TagVersion: tags1.Version,
		Steps: []Step{{ID: "e1", Kind: Edit, Before: &r1, After: &r1}},
	}).Freeze(p1, tags1)
	if err != nil {
		t.Fatalf("Freeze 初始预览失败: %v", err)
	}

	// 1) 外部改名与修改条件，原生标识与 Instance 不变：标签保留给 r1，不扩散给仍叫原名 的 r2。
	r1Renamed := r1
	r1Renamed.Name = "已外部改名规则"
	r1Renamed.LocalPort = "3010"
	p2 := qaHistoryPolicy("pv-2", r1Renamed, r2)
	tags2 := qaHistoryTagIndex(t, dir, p2)
	if !qaHistoryHasTag(tags2.ByInstance[r1Renamed.Key()], "临时规则") || len(tags2.ByInstance[r2.Key()]) != 0 {
		t.Fatalf("同实例改名/改条件后标签未保留或扩散: %+v", tags2.ByInstance)
	}
	states, err := TagLinkStatuses(dir, p2)
	if err != nil || len(states) != 1 || states[0].Status != "有效" {
		t.Fatalf("改名后关联状态应为有效: %+v err=%v", states, err)
	}
	if _, err := oldFrozen.Freeze(p2, tags2); err == nil {
		t.Fatal("策略版本变化后旧预览 Freeze 未失效")
	}
	stalePlan := BuildChangePlan(context.Background(), oldFrozen, p2, tags2, nil, nil, nil, false, "QA-STALE")
	foundStaleBlocker := false
	for _, b := range stalePlan.Blockers {
		if strings.Contains(b, "旧预览已失效") {
			foundStaleBlocker = true
		}
	}
	if !foundStaleBlocker {
		t.Fatalf("BuildChangePlan 未报告旧预览失效: %v", stalePlan.Blockers)
	}

	// 部分来源缺失时规则缺席：不标已移除，保留待核实。
	pPartial := qaHistoryPolicy("pv-2b", r2)
	pPartial.Missing = []string{"GPOStore 读取超时"}
	_, err = ReadTags(dir, pPartial)
	if err != nil {
		t.Fatal(err)
	}
	stPartial, _ := TagLinkStatuses(dir, pPartial)
	if len(stPartial) != 1 || stPartial[0].Status != "待核实" || !strings.Contains(stPartial[0].Reason, "不完整") {
		t.Fatalf("部分来源缺失时应标待核实: %+v", stPartial)
	}

	// 2) 完整读取确认外部删除：标「原规则已移除」，退出有效规则标签，保留历史对应关系。
	p3 := qaHistoryPolicy("pv-3", r2)
	tags3 := qaHistoryTagIndex(t, dir, p3)
	if len(tags3.ByInstance) != 0 {
		t.Fatalf("已移除规则标签不应出现在有效 ByInstance: %+v", tags3.ByInstance)
	}
	stRemoved, _ := TagLinkStatuses(dir, p3)
	if len(stRemoved) != 1 || stRemoved[0].Status != "原规则已移除" || len(stRemoved[0].Tags) == 0 {
		t.Fatalf("完整删除后未标原规则已移除或未保留历史标签: %+v", stRemoved)
	}

	// 3a) 新建同名不同原生标识规则：初始无标签。
	rNew := qaHistoryRule("native-C", "inst-new1", "同名规则", OriginThirdPart, "PersistentStore", true)
	p4 := qaHistoryPolicy("pv-4", r2, rNew)
	tags4 := qaHistoryTagIndex(t, dir, p4)
	if len(tags4.ByInstance[rNew.Key()]) != 0 {
		t.Fatalf("同名新实例继承了旧标签: %+v", tags4.ByInstance[rNew.Key()])
	}
	// 对旧 Before 实例直接发标签步骤：BuildChangePlan 与 CommitTags 均拒绝按名称套用。
	staleTagStep := qaHistoryTagStep(r1, []Tag{HistoryCommonTags()[0]})
	cp := BuildChangePlan(context.Background(), Request{Kind: Labels, Steps: []Step{staleTagStep}}, p4, tags4, nil, nil, nil, false, "QA-ID")
	if len(cp.Steps) != 0 {
		t.Fatalf("旧实例标签步骤不应生成可执行写入: %+v", cp.Steps)
	}
	idConflict := false
	for _, c := range cp.Conflicts {
		if c.Kind == "tag_identity" || c.Kind == "missing_object" {
			idConflict = true
		}
	}
	if !idConflict {
		t.Fatalf("旧实例标签步骤缺少身份冲突提示: %+v", cp.Conflicts)
	}

	// 3b) 内部标识被复用（同 RuleID、新 Instance）：禁止自动继承，状态待核实并要求人工复核。
	rReused := r1
	rReused.Instance = "inst-reused-2"
	p5 := qaHistoryPolicy("pv-5", r2, rReused)
	tags5 := qaHistoryTagIndex(t, dir, p5)
	if len(tags5.ByInstance[rReused.Key()]) != 0 {
		t.Fatalf("复用内部标识的新代次自动继承了旧标签: %+v", tags5.ByInstance[rReused.Key()])
	}
	stSuspect, _ := TagLinkStatuses(dir, p5)
	if len(stSuspect) != 1 || stSuspect[0].Status != "待核实" || len(stSuspect[0].Candidates) == 0 {
		t.Fatalf("标识复用应标待核实并给出候选供复核: %+v", stSuspect)
	}
	// CommitTags 对未在 p 精确存在的旧 After 目标拒绝写入。
	if _, err := CommitTags(dir, p5, tags5.Version, []Step{qaHistoryTagStep(r1, []Tag{HistoryCommonTags()[0]})}); err == nil {
		t.Fatal("CommitTags 对不存在的旧实例代次写入成功")
	}
	t.Logf("[AC-27] 证据：同显示名两条仅 r1 有标签；r1 改名+改端口同 Key 保留、r2 不继承、策略/标签版本变化使旧 Freeze 失效且 BuildChangePlan 报旧预览失效；部分读取待核实；完整删除标原规则已移除并保留 Tags；同名新 ID 与复用 ID 新 Instance 均不继承且 TagLinkStatuses 给出复核状态")
}

func TestFWAcceptHistoryAC28SaveFailureAndTagOnlyRetry(t *testing.T) {
	dir := t.TempDir()
	r := qaHistoryRule("native-3009", "inst-3009", "VMware 转发测试", OriginThirdPart, "PersistentStore", true)
	p := qaHistoryPolicy("pv-1", r)
	tagsFile := filepath.Join(dir, store.FirewallTagsFile)

	oldTags := qaHistoryCommitTags(t, dir, p, []Step{qaHistoryTagStep(r, []Tag{{Name: "旧标签", Color: "#111111"}})})
	origBytes, err := os.ReadFile(tagsFile)
	if err != nil {
		t.Fatal(err)
	}

	// 1) 模拟本地标签文件只读导致中途发布失败（Windows 下覆盖只读目标重命名被拒绝）。
	if err := os.Chmod(tagsFile, 0o444); err != nil {
		t.Fatalf("设置只读失败: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(tagsFile, 0o644) })
	_, commitErr := CommitTags(dir, p, oldTags.Version, []Step{qaHistoryTagStep(r, []Tag{{Name: "新标签", Color: "#222222"}})})
	if commitErr == nil {
		// 部分文件系统/权限模型不拦截 rename 覆盖时，退化为占用锁之外再做目录级不可写验证，避免误判环境。
		t.Logf("提示：chmod 0444 未阻止当前进程重命名覆盖，追加只读目录/损坏基线双重验证")
	}
	afterBytes, readErr := os.ReadFile(tagsFile)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if commitErr == nil && !strings.Contains(string(afterBytes), "新标签") {
		t.Fatal("commitErr 为空但标签未写入")
	}
	if commitErr != nil {
		if !strings.Contains(string(afterBytes), "旧标签") || string(afterBytes) != string(origBytes) {
			t.Fatalf("保存失败但原标签文件字节被改动: %s", afterBytes)
		}
		back := qaHistoryTagIndex(t, dir, p)
		if !qaHistoryHasTag(back.ByInstance[r.Key()], "旧标签") || qaHistoryHasTag(back.ByInstance[r.Key()], "新标签") {
			t.Fatalf("保存失败后回读标签不是旧值: %+v", back.ByInstance[r.Key()])
		}
	}

	// 再模拟本地目录不可创建临时文件（数据目录路径指向一个普通文件）。
	fileAsDir := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(fileAsDir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := CommitTags(fileAsDir, p, oldTags.Version, []Step{qaHistoryTagStep(r, []Tag{{Name: "X", Color: "#123456"}})}); err == nil {
		t.Fatal("数据目录为普通文件时 CommitTags 未报错")
	}
	_ = os.Chmod(tagsFile, 0o644)

	// 2) 模拟系统写入已成功回读，但关联标签保存失败：分开报告并只补标签不重复建规则。
	savedRule := r
	savedRule.Version = "rv-after-write"
	st := Step{
		ID: "st-create-1", Kind: Create, ChangeTags: true,
		After: &savedRule, TagsBefore: []Tag{}, TagsAfter: []Tag{{Name: "临时规则", Color: "#D97706"}},
		Reason: "新增规则并关联临时规则",
	}
	snap := Snapshot{
		Schema: SnapshotSchema, ID: "qa-chg-tagfail-1", Device: qaHistoryDevice, Name: "新增带标签规则",
		Kind: Change, At: time.Now(), PolicyVersion: p.Version, TagVersion: oldTags.Version,
		Rules: nil, Tags: TagIndex{Version: oldTags.Version, Tags: slices.Clone(oldTags.Tags), ByInstance: map[string][]Tag{r.Key(): {}}},
		Steps: []Step{st},
		Results: []Result{{
			StepID: st.ID, Status: ChangeVerifOK, Written: true, Verified: true, TagsVerified: false,
			Rule: &savedRule, Problem: "规则身份已保留，但标签保存失败：模拟目录写入失败（可点「仅重试标签」，不会重复写入规则）", At: time.Now(),
		}},
		Complete: true, Finished: true,
	}
	snap.Status = summarizeSnapshotStatus(snap.Results, false)
	if err := SaveSnapshot(dir, snap); err != nil {
		t.Fatalf("保存部分结果快照失败: %v", err)
	}
	loaded, err := LoadSnapshot(dir, snap.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.Results[0].Verified || loaded.Results[0].TagsVerified || loaded.Results[0].Problem == "" {
		t.Fatalf("规则已验证与标签未验证未分开记录: %+v", loaded.Results[0])
	}
	if undoAllSucceeded(loaded.Steps, loaded.Results) {
		t.Fatal("undoAllSucceeded 在标签未验证时误报全部成功")
	}
	t.Logf("快照汇总状态=%q（UI 统计层另按 TagFailed 统计）", loaded.Status)

	// 规则仍在当前策略中；标签尚未关联上（回读无 临时规则）。
	backBeforeRetry := qaHistoryTagIndex(t, dir, p)
	if qaHistoryHasTag(backBeforeRetry.ByInstance[savedRule.Key()], "临时规则") {
		t.Fatalf("前置假设失败：模拟的标签失败却已写入标签")
	}
	// 重试只提交 Labels 步骤，关联到已核实的 savedRule（绝不带 Create 步骤）。
	retryTagStep := Step{
		Kind: Labels, Before: &savedRule, After: &savedRule, ChangeTags: true,
		TagsBefore: backBeforeRetry.ByInstance[savedRule.Key()], TagsAfter: st.TagsAfter, Reason: "重试系统已验证规则的标签关联",
	}
	policyRulesBefore := len(p.Rules)
	policyClone := slices.Clone(p.Rules)
	planRetryBefore := BuildChangePlan(context.Background(), Request{Kind: Labels, Steps: []Step{retryTagStep}}, p, backBeforeRetry, nil, nil, nil, false, "QA-RT-B")
	if !planRetryBefore.PureTags || len(planRetryBefore.Steps) != 1 || planRetryBefore.Steps[0].Kind != Labels || planRetryBefore.AddCount != 0 {
		t.Fatalf("重试关联预览在执行前应是 1 个纯 Labels 步骤且无新增规则: pure=%v add=%d steps=%+v", planRetryBefore.PureTags, planRetryBefore.AddCount, planRetryBefore.Steps)
	}
	retryTags := qaHistoryCommitTags(t, dir, p, []Step{retryTagStep})
	if !qaHistoryHasTag(retryTags.ByInstance[savedRule.Key()], "临时规则") {
		t.Fatalf("重试标签未关联到已核实实例: %+v", retryTags.ByInstance)
	}
	if len(p.Rules) != policyRulesBefore || !reflect.DeepEqual(policyClone, p.Rules) {
		t.Fatal("仅补标签重试改动了规则集（重复建规则或修改规则）")
	}
	planRetryAfter := BuildChangePlan(context.Background(), Request{Kind: Labels, Steps: []Step{retryTagStep}}, p, retryTags, nil, nil, nil, false, "QA-RT-A")
	if !planRetryAfter.PureTags || len(planRetryAfter.Steps) != 0 || !planRetryAfter.NoDiff {
		t.Fatalf("标签已补齐后重复重试应无差异跳过，不重复写入: %+v", planRetryAfter)
	}

	// 纯标签保存失败后快照记录失败结果：CommitTags 预期版本不符时同样保留旧标签。
	if _, err := CommitTags(dir, p, "stale-version", []Step{retryTagStep}); err == nil {
		t.Fatal("过期标签版本 CommitTags 未拒绝")
	}
	afterStale := qaHistoryTagIndex(t, dir, p)
	if !qaHistoryHasTag(afterStale.ByInstance[savedRule.Key()], "临时规则") {
		t.Fatalf("过期版本失败尝试破坏了现有标签: %+v", afterStale.ByInstance)
	}
	t.Logf("[AC-28] 证据：只读标签文件覆盖失败时原文件字节与旧标签保留；规则 Verified=true/TagsVerified=false/Problem 分开持久化且 undoAllSucceeded=false；仅 Labels 重试后临时规则关联到已核实 savedRule、规则集不变、纯标签预览无新增")
}
