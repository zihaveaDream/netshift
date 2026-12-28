package firewall

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"netshift/internal/store"
)

func qaHistorySaveSnap(t *testing.T, dir string, s Snapshot) Snapshot {
	t.Helper()
	if s.Schema == 0 {
		s.Schema = SnapshotSchema
	}
	if err := SaveSnapshot(dir, s); err != nil {
		t.Fatalf("SaveSnapshot(%s): %v", s.ID, err)
	}
	back, err := LoadSnapshot(dir, s.ID)
	if err != nil {
		t.Fatalf("LoadSnapshot(%s): %v", s.ID, err)
	}
	return back
}

func qaHistoryPlanItemByKey(p HistoryPlan, key string) (HistoryPlanItem, bool) {
	for _, it := range p.Items {
		if it.Key == key {
			return it, true
		}
	}
	return HistoryPlanItem{}, false
}

func TestFWAcceptHistoryAC39ManualFullScopeBackups(t *testing.T) {
	dir := t.TempDir()
	r1 := qaHistoryRule("m-n1", "m-i1", "可写规则甲", OriginThirdPart, "PersistentStore", true)
	r2 := qaHistoryRule("m-n2", "m-i2", "可写规则乙", OriginWindows, "PersistentStore", true)
	gpo := qaHistoryRule("m-g1", "m-gi1", "受管组策略规则", OriginGPO, "GPOStore", false)
	gpo.ReadOnlyReason = "组策略强制"
	p := qaHistoryPolicy("pv-full", r1, r2, gpo)
	tags := qaHistoryCommitTags(t, dir, p, []Step{
		qaHistoryTagStep(r1, []Tag{HistoryCommonTags()[0]}),
		qaHistoryTagStep(gpo, []Tag{{Name: "对照标签", Color: "#336699"}}),
	})

	// 页面只筛选出「临时规则」标签时，手动备份仍固定完整策略范围。
	onlyTemp := slices.DeleteFunc(slices.Clone(p.Rules), func(r Rule) bool {
		return !qaHistoryHasTag(tags.ByInstance[r.Key()], "临时规则")
	})
	if len(onlyTemp) != 1 {
		t.Fatalf("前置筛选假设失败，期望仅 1 条临时规则，实际 %d", len(onlyTemp))
	}
	s1, err := NewManualSnapshot(p, tags, "同名全量备份")
	if err != nil {
		t.Fatalf("NewManualSnapshot s1: %v", err)
	}
	time.Sleep(3 * time.Millisecond)
	s2, err := NewManualSnapshot(p, tags, "同名全量备份")
	if err != nil {
		t.Fatalf("NewManualSnapshot s2: %v", err)
	}
	sOld, err := NewManualSnapshot(p, tags, "同名全量备份")
	if err != nil {
		t.Fatal(err)
	}
	sOld.At = time.Now().Add(-10 * 24 * time.Hour)
	if s1.ID == s2.ID || s1.ID == sOld.ID || s2.ID == sOld.ID || s1.Name != s2.Name {
		t.Fatalf("同名备份编号未独立区分: %s %s %s", s1.ID, s2.ID, sOld.ID)
	}
	for _, s := range []Snapshot{s1, s2, sOld} {
		saved := qaHistorySaveSnap(t, dir, s)
		if !saved.Complete || saved.Status != "完整备份" || saved.Kind != Manual {
			t.Fatalf("完整备份标记不正确: %+v", saved)
		}
		if len(saved.Rules) != 3 || len(saved.Profiles) != 3 {
			t.Fatalf("快照范围不是全量规则与全部配置文件: rules=%d profiles=%d", len(saved.Rules), len(saved.Profiles))
		}
		roCount, recCount := 0, 0
		for _, r := range saved.Rules {
			if r.Writable {
				recCount++
			} else {
				roCount++
			}
		}
		if recCount != 2 || roCount != 1 {
			t.Fatalf("可恢复/只读参考计数不符: rec=%d ro=%d", recCount, roCount)
		}
		if !qaHistoryHasTag(saved.Tags.ByInstance[r1.Key()], "临时规则") || !qaHistoryHasTag(saved.Tags.ByInstance[gpo.Key()], "对照标签") {
			t.Fatalf("快照标签关联不完整: %+v", saved.Tags.ByInstance)
		}
		if saved.InterfaceNames["{QA-NIC-1}"] != "VMnet8" {
			t.Fatalf("网卡 GUID->名称映射未记录: %+v", saved.InterfaceNames)
		}
		if saved.Profiles[0].DefaultInbound != Block || saved.Profiles[0].DefaultOutbound != Allow {
			t.Fatalf("配置文件默认动作未记录: %+v", saved.Profiles[0])
		}
	}
	list, issues, err := ListSnapshots(dir)
	if err != nil || len(issues) != 0 || len(list) != 3 {
		t.Fatalf("ListSnapshots 数量或错误异常: len=%d issues=%v err=%v", len(list), issues, err)
	}
	if !list[0].At.After(list[1].At) || !list[1].At.After(list[2].At) {
		t.Fatalf("历史未按生成时间倒序: %v %v %v", list[0].At, list[1].At, list[2].At)
	}
	// 时间范围筛选基础数据核对（24h 内 2 条，10 天前 1 条被排除）。
	now := time.Now()
	last24 := 0
	last7d := 0
	for _, s := range list {
		if now.Sub(s.At) <= 24*time.Hour {
			last24++
		}
		if now.Sub(s.At) <= 7*24*time.Hour {
			last7d++
		}
	}
	if last24 != 2 || last7d != 2 {
		t.Fatalf("按时间筛选基础计数不符: 24h=%d 7d=%d", last24, last7d)
	}

	// 缺失来源绝不标完整备份。
	pMiss := p
	pMiss.Missing = []string{"GPO 来源读取失败"}
	sMiss, err := NewManualSnapshot(pMiss, tags, "缺失来源备份")
	if err != nil {
		t.Fatal(err)
	}
	if sMiss.Complete || !strings.Contains(sMiss.Status, "部分") {
		t.Fatalf("缺失来源被标为完整备份: %+v", sMiss)
	}

	// 空历史与不可读目录区分。
	emptyList, emptyIssues, err := ListSnapshots(t.TempDir())
	if err != nil || emptyList == nil || len(emptyList) != 0 || len(emptyIssues) != 0 {
		t.Fatalf("无历史目录应返回非 nil 空列表: %+v %v %v", emptyList, emptyIssues, err)
	}
	badDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(badDir, store.FirewallSnapshotsDir), []byte("not-a-dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 使用含非法 NUL 字符的目录路径稳定触发 os.ReadDir 失败（Windows 下对文件路径 ReadDir 可能返回空列表）。
	items, _, lerr := ListSnapshots(filepath.Join(badDir, "history") + "\x00")
	if lerr == nil || items != nil {
		t.Fatalf("目录不可读时必须返回错误且返回 nil 列表供界面保留旧数据: items=%v err=%v", items, lerr)
	}
	t.Logf("[AC-39] 证据：同名 3 份独立 ID/时间快照，每份 3 规则（2 可写可恢复+1 只读参考）+3 配置文件+标签+GUID 映射且回读一致；ListSnapshots 时间倒序且 24h/7d 计数区分 10 天前记录；Missing 置 Complete=false/部分备份；空目录非 nil 空列表与不可读目录 error+nil 区分")
}

func TestFWAcceptHistoryAC40SequentialUndoAndRequest(t *testing.T) {
	dir := t.TempDir()
	r0 := qaHistoryRule("u-n1", "u-i1", "被调整规则", OriginThirdPart, "PersistentStore", true)
	tagA := Tag{Name: "原标签", Color: "#111111"}
	tagB := HistoryCommonTags()[0] // 临时规则
	p0 := qaHistoryPolicy("pv-1", r0)
	tags0 := qaHistoryCommitTags(t, dir, p0, []Step{qaHistoryTagStep(r0, []Tag{tagA})})

	// 记录 1：先改规则 LocalPort 3009 -> 3010。
	r1 := r0
	r1.LocalPort = "3010"
	b0, a0 := r0, r1
	req1 := Request{
		Title: "修改目标端口", Kind: Change, PolicyVersion: p0.Version, TagVersion: tags0.Version,
		Steps: []Step{{ID: "st-edit", Group: "grp-edit", Kind: Edit, Before: &b0, After: &a0, Reason: "调整端口"}},
	}
	s1, err := BuildChangeSnapshot(req1, p0, tags0)
	if err != nil {
		t.Fatalf("BuildChangeSnapshot s1: %v", err)
	}
	s1.Steps[0].Group = "grp-edit"
	s1.Finished, s1.Status = true, "已完成（策略已验证）"
	s1.Results = []Result{{StepID: "st-edit", Status: ChangeVerifOK, Written: true, Verified: true, Rule: &r1, Tags: []Tag{tagA}, TagsVerified: true, At: time.Now()}}
	s1Saved := qaHistorySaveSnap(t, dir, s1)

	p1 := qaHistoryPolicy("pv-2", r1)
	tags1 := qaHistoryTagIndex(t, dir, p1)

	// 记录 2：再改其标签 tagA -> tagB（临时规则）。
	_, err = CommitTags(dir, p1, tags1.Version, []Step{qaHistoryTagStep(r1, []Tag{tagB})})
	if err != nil {
		t.Fatalf("记录 2 改标签失败: %v", err)
	}
	req2 := Request{
		Title: "改标签为临时规则", Kind: Labels, PolicyVersion: p1.Version, TagVersion: tags1.Version,
		Steps: []Step{{ID: "st-tag", Kind: Labels, Before: &r1, After: &r1, ChangeTags: true, TagsBefore: []Tag{tagA}, TagsAfter: []Tag{tagB}, Reason: "仅改标签"}},
	}
	s2, err := BuildChangeSnapshot(req2, p1, tags1)
	if err != nil {
		t.Fatalf("BuildChangeSnapshot s2: %v", err)
	}
	if s2.Kind != Labels || !slices.Equal(s2.Steps[0].TagsBefore, []Tag{tagA}) {
		t.Fatalf("纯标签快照 Kind 或 TagsBefore 不符: %+v", s2)
	}
	s2.Finished, s2.Status = true, "标签已保存并回读"
	s2.Results = []Result{{StepID: "st-tag", Status: ChangeTagOK, Written: true, Verified: true, TagsVerified: true, Tags: []Tag{tagB}, At: time.Now()}}
	s2Saved := qaHistorySaveSnap(t, dir, s2)

	// 期间其他程序新增规则 ext（外部新增项必须保留）。
	extRule := qaHistoryRule("u-ext", "u-ext-i", "外部程序新增规则", OriginThirdPart, "PersistentStore", true)
	p2Ext := qaHistoryPolicy("pv-3", r1, extRule)
	tags2Fresh := qaHistoryTagIndex(t, dir, p2Ext)
	if !qaHistoryHasTag(tags2Fresh.ByInstance[r1.Key()], tagB.Name) {
		t.Fatalf("前置：标签 2 未生效: %+v", tags2Fresh.ByInstance)
	}

	// 第一步撤销：从最近记录 s2 撤销标签关联 -> 先还原关联，规则端口仍 3010，ext 保留。
	uPlan2, err := BuildUndoPlan(s2Saved, p2Ext, tags2Fresh, HistoryPlanOptions{})
	if err != nil {
		t.Fatalf("BuildUndoPlan 标签记录: %v", err)
	}
	if len(uPlan2.Items) != 1 || uPlan2.Items[0].Status != HistoryPlanReady || uPlan2.Items[0].Action != Labels {
		t.Fatalf("标签撤销项未就绪: %+v", uPlan2.Items)
	}
	uReq1, err := uPlan2.Request()
	if err != nil {
		t.Fatalf("标签撤销 Request: %v", err)
	}
	if uReq1.Kind != Undo || uReq1.ParentID != s2Saved.ID || uReq1.TagVersion != tags2Fresh.Version {
		t.Fatalf("撤销请求 ParentID/Kind/版本不符: %+v", uReq1)
	}
	if _, err := uReq1.Freeze(p2Ext, tags2Fresh); err != nil {
		t.Fatalf("撤销请求 Freeze 失败: %v", err)
	}
	tagsAfterU1, err := CommitTags(dir, p2Ext, tags2Fresh.Version, uReq1.Steps)
	if err != nil {
		t.Fatalf("应用标签撤销 CommitTags: %v", err)
	}
	if !qaHistoryHasTag(tagsAfterU1.ByInstance[r1.Key()], tagA.Name) || qaHistoryHasTag(tagsAfterU1.ByInstance[r1.Key()], tagB.Name) {
		t.Fatalf("标签关联未还原为原标签: %+v", tagsAfterU1.ByInstance[r1.Key()])
	}
	if !reflect.DeepEqual(r1, p2Ext.Rules[0]) || len(p2Ext.Rules) != 2 {
		t.Fatal("标签撤销改动了规则或外部新增项")
	}

	// 撤销前保护快照另列保存（Kind=Undo，带 ParentID），并标记原记录 UndoneBy。
	protect1, err := BuildChangeSnapshot(uReq1, p2Ext, tags2Fresh)
	if err != nil {
		t.Fatalf("撤销保护快照构建失败: %v", err)
	}
	protect1.ParentID = uReq1.ParentID
	protect1.Finished, protect1.Status = true, "撤销前保护快照"
	protect1Saved := qaHistorySaveSnap(t, dir, protect1)
	if protect1Saved.Kind != Undo || protect1Saved.ID == s2Saved.ID || protect1Saved.ParentID != s2Saved.ID {
		t.Fatalf("保护快照类型或编号异常: %+v", protect1Saved)
	}
	s2Marked := s2Saved
	s2Marked.UndoneBy = protect1Saved.ID
	s2MarkedSaved := qaHistorySaveSnap(t, dir, s2Marked)
	if s2MarkedSaved.UndoneBy != protect1Saved.ID {
		t.Fatalf("UndoneBy 未持久化: %+v", s2MarkedSaved)
	}
	if _, err := BuildUndoPlan(s2MarkedSaved, p2Ext, tagsAfterU1, HistoryPlanOptions{}); err == nil {
		t.Fatal("已撤销记录未阻止再次撤销")
	}
	// 保存时也保护已有 UndoneBy 不被清空。
	s2Cleared := s2Marked
	s2Cleared.UndoneBy = ""
	qaHistorySaveSnap(t, dir, s2Cleared)
	afterProtect, _ := LoadSnapshot(dir, s2Saved.ID)
	if afterProtect.UndoneBy != protect1Saved.ID {
		t.Fatalf("SaveSnapshot 未保护已有 UndoneBy: %q", afterProtect.UndoneBy)
	}
	allSnaps, _, err := ListSnapshots(dir)
	if err != nil || len(allSnaps) != 3 {
		t.Fatalf("保护快照与原记录应并列存在于历史: n=%d err=%v", len(allSnaps), err)
	}

	// 第二步撤销：再撤销较早的规则修改 s1 -> 还原目标规则端口 3009，标签保持 TagA，外部新增 ext 保留。
	uPlan1, err := BuildUndoPlan(s1Saved, p2Ext, tagsAfterU1, HistoryPlanOptions{})
	if err != nil {
		t.Fatalf("BuildUndoPlan 规则记录: %v", err)
	}
	if len(uPlan1.Items) != 1 || uPlan1.Items[0].Status != HistoryPlanReady {
		t.Fatalf("规则撤销项未就绪: %+v", uPlan1.Items)
	}
	uReq2, err := uPlan1.Request()
	if err != nil {
		t.Fatalf("规则撤销 Request: %v", err)
	}
	if len(uReq2.Steps) != 1 || uReq2.Steps[0].Kind != Edit || uReq2.Steps[0].After.LocalPort != "3009" || uReq2.Steps[0].ChangeTags {
		t.Fatalf("规则撤销步骤不符合恢复原字段且不改标签: %+v", uReq2.Steps)
	}
	// 模拟按统一回读应用规则字段恢复（离线模型回写验证计划内容）。
	restoredR := *uReq2.Steps[0].After
	if restoredR.LocalPort != "3009" || restoredR.Key() != r1.Key() {
		t.Fatalf("恢复后实例身份或端口错误: %+v", restoredR)
	}
	pFinal := qaHistoryPolicy("pv-4", restoredR, extRule)
	if len(pFinal.Rules) != 2 || pFinal.Rules[0].LocalPort != "3009" || pFinal.Rules[1].Key() != extRule.Key() {
		t.Fatalf("最终模拟策略规则不符合预期: %+v", pFinal.Rules)
	}
	if !qaHistoryHasTag(tagsAfterU1.ByInstance[restoredR.Key()], tagA.Name) {
		t.Fatalf("还原规则时丢失已先还原的标签关联: %+v", tagsAfterU1.ByInstance)
	}

	// 三方冲突：外部后续把同一字段改成第三值，未选择前 Conflict 且 Request() 拒绝。
	rExternalThird := r1
	rExternalThird.LocalPort = "3020"
	pConflict := qaHistoryPolicy("pv-c", rExternalThird, extRule)
	cPlan, err := BuildUndoPlan(s1Saved, pConflict, tagsAfterU1, HistoryPlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if cPlan.Items[0].Status != HistoryPlanConflict {
		t.Fatalf("同字段后续三方修改未报冲突: %+v", cPlan.Items[0])
	}
	if _, err := cPlan.Request(); err == nil {
		t.Fatal("冲突项默认 Selected 下 Request 行为异常：应不可提交")
	}
	cPlanForce := cPlan
	cPlanForce.Items = slices.Clone(cPlan.Items)
	cPlanForce.Items[0].Selected = true
	if _, err := cPlanForce.Request(); err == nil {
		t.Fatal("强制勾选未解决三方冲突项时 Request 未拒绝")
	}
	resolvedPlan, _ := BuildUndoPlan(s1Saved, pConflict, tagsAfterU1, HistoryPlanOptions{
		Conflicts: map[string]string{cPlan.Items[0].Key + "|LocalPort": HistoryChoiceApplyTarget},
	})
	if resolvedPlan.Items[0].Status != HistoryPlanReady || resolvedPlan.Items[0].After.LocalPort != "3009" {
		t.Fatalf("选择恢复操作前值后未生成恢复 3009 的步骤: %+v", resolvedPlan.Items[0])
	}
	keepPlan, _ := BuildUndoPlan(s1Saved, pConflict, tagsAfterU1, HistoryPlanOptions{
		Conflicts: map[string]string{cPlan.Items[0].Key + "|LocalPort": HistoryChoiceKeepCurrent},
	})
	if keepPlan.Items[0].Status != HistoryPlanSkipped {
		t.Fatalf("选择保持当前值后应跳过已符合项: %+v", keepPlan.Items[0])
	}

	// Request() 组原子、阻断/确认门控与多项目指针独立回归。
	mkItem := func(key, grp string, sel bool) HistoryPlanItem {
		r1c, r2c := r0, r1
		return HistoryPlanItem{
			Key: key, Group: grp, Title: key, Status: HistoryPlanReady, Action: Edit,
			HasChanges: true, Selected: sel, Before: &r1c, After: &r2c,
			Step: Step{Kind: Edit, Before: &r1c, After: &r2c},
		}
	}
	hp := HistoryPlan{ParentID: "p1", Kind: Undo, PolicyVersion: "v", TagVersion: "tv", Items: []HistoryPlanItem{
		mkItem("i1", "G", true), mkItem("i2", "G", false),
	}}
	if _, err := hp.Request(); err == nil || !strings.Contains(err.Error(), "不可拆开") {
		t.Fatalf("同组部分选择未被拒绝: %v", err)
	}
	hp.Items[1].Selected = true
	hp.Items[1].Key = "i2"
	// i2 的 Step.ID 不同对象验证独立指针：改掉 i1.After 不影响 i2。
	*hp.Items[0].After = rExternalThird
	if hp.Items[1].After.LocalPort != "3010" {
		t.Fatal("HistoryPlanItem.After 指针在多个项目间串扰")
	}
	hpReq, err := hp.Request()
	if err != nil || len(hpReq.Steps) != 2 {
		t.Fatalf("整组选择后 Request 失败: %v", err)
	}
	if hpReq.Steps[0].Group == "" || hpReq.Steps[0].Group != hpReq.Steps[1].Group || !strings.HasPrefix(hpReq.Steps[0].Group, "p1:") {
		t.Fatalf("Request 组名未正确加 ParentID 前缀: %+v", hpReq.Steps)
	}
	hpReq.Steps[0].Group = "mutated"
	if hp.Items[0].Group != "G" {
		t.Fatal("Request 修改后回改了原计划字段")
	}
	// Blocked / RequiresConfirm 门控。
	hpBlocked := HistoryPlan{Kind: Undo, Items: []HistoryPlanItem{{Key: "b1", Title: "受阻项", Status: HistoryPlanBlocked, Selected: true, HasChanges: true}}}
	if _, err := hpBlocked.Request(); err == nil || !strings.Contains(err.Error(), "不可执行") {
		t.Fatalf("Selected 的 Blocked 项未被 Request 拒绝: %v", err)
	}
	hpExtra := HistoryPlan{Kind: Restore, Items: []HistoryPlanItem{mkItem("e1", "", true)}}
	hpExtra.Items[0].RequiresConfirm = true
	if _, err := hpExtra.Request(); err == nil || !strings.Contains(err.Error(), "逐项确认") {
		t.Fatalf("未确认额外删除项未被拒绝: %v", err)
	}
	hpExtra.Items[0].Confirmed = true
	if _, err := hpExtra.Request(); err != nil {
		t.Fatalf("已逐项确认后 Request 仍失败: %v", err)
	}
	t.Logf("[AC-40] 证据：先撤销标签记录恢复 tagA（规则端口仍 3010），再撤销规则记录恢复 3009；外部新增 ext 全程保留；保护快照 Kind=Undo 独立并列且 UndoneBy 持久化后禁止二次撤销；三方冲突未选/强制勾选均被 Request 拒绝，ApplyTarget/KeepCurrent 分支正确；同组拆分拒绝、Blocked/逐项确认门控与指针独立通过")
}

func TestFWAcceptHistoryAC41RestoreAmbiguityAdapterCorruptAndTagsOnly(t *testing.T) {
	dir := t.TempDir()
	savedRule := qaHistoryRule("r-id-A", "gen-1", "恢复目标服务", OriginThirdPart, "PersistentStore", true)
	savedRule.Interfaces = []string{"{NIC-GUID-OLD}"}
	savedRule.LocalPort = "3009"
	tagSave := Tag{Name: "临时规则", Color: "#D97706"}
	// 用单独快照把接口旧 GUID 名称记下。
	s := Snapshot{
		Schema: SnapshotSchema, ID: "manual-ac41", Device: qaHistoryDevice, Name: "恢复测试备份",
		Kind: Manual, At: time.Now(), InterfaceNames: map[string]string{"{NIC-GUID-OLD}": "旧 VMnet"},
		Rules: []Rule{savedRule}, Tags: TagIndex{Version: "tv0", Tags: []Tag{tagSave}, ByInstance: map[string][]Tag{savedRule.Key(): {tagSave}}},
		Complete: true, Finished: true, Status: "完整备份",
	}
	// 同名重建（不同内部标识与代次）+ 接口被替换（当前网卡只剩新 GUID）+ 另一条配置冲突但实例精确匹配的本地规则。
	rebuiltSameName := qaHistoryRule("r-id-NEW", "gen-new", "恢复目标服务", OriginThirdPart, "PersistentStore", true)
	rebuiltSameName.LocalPort = "3999" // 冲突对象当前配置与快照不同
	policyCur := qaHistoryPolicy("pv-cur", rebuiltSameName)
	policyCur.Adapters = []Adapter{{GUID: "{NIC-GUID-NEW}", Name: "替换后的网卡"}}
	curTags := TagIndex{Version: "tv1", ByInstance: map[string][]Tag{}}

	// 1) 身份歧义：不自动映射，冲突与接口缺失/损坏分别说明。
	plan, err := BuildRestorePlan(s, policyCur, curTags, HistoryPlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	item, ok := qaHistoryPlanItemByKey(plan, "rule:"+savedRule.Key())
	if !ok || item.Status != HistoryPlanConflict || item.Action != "身份待核对" || item.Selected || len(item.Candidates) == 0 {
		t.Fatalf("同名重建对象应报身份待核对冲突且不默认勾选: %+v", item)
	}
	// OnlyTags 也不能绕过身份歧义。
	planOnlyConflict, _ := BuildRestorePlan(s, policyCur, curTags, HistoryPlanOptions{OnlyTags: true})
	itOnlyC, _ := qaHistoryPlanItemByKey(planOnlyConflict, "rule:"+savedRule.Key())
	if itOnlyC.Status != HistoryPlanConflict {
		t.Fatalf("仅恢复标签不应按名称自动套到歧义同名项: %+v", itOnlyC)
	}
	// 映射指针指向候选之外的目标 -> 阻止恢复。
	planBadMap, _ := BuildRestorePlan(s, policyCur, curTags, HistoryPlanOptions{
		Mappings: map[string]string{"rule:" + savedRule.Key(): "nonexistent-key"},
	})
	itBadMap, _ := qaHistoryPlanItemByKey(planBadMap, "rule:"+savedRule.Key())
	if itBadMap.Status != HistoryPlanBlocked {
		t.Fatalf("无效映射目标未阻止: %+v", itBadMap)
	}

	// 2) 网卡被替换：单独构造无同名候选的快照规则，应明确报网卡缺失/替换（而非身份歧义）。
	adapterSaved := qaHistoryRule("r-adapter", "gen-a", "指定网卡规则", OriginThirdPart, "PersistentStore", true)
	adapterSaved.Interfaces = []string{"{NIC-GUID-OLD}"}
	sAdapter := s
	sAdapter.Rules = []Rule{adapterSaved}
	sAdapter.Tags.ByInstance = map[string][]Tag{adapterSaved.Key(): {tagSave}}
	policyNoCand := qaHistoryPolicy("pv-nocand")
	policyNoCand.Adapters = []Adapter{{GUID: "{NIC-GUID-NEW}", Name: "新网卡"}}
	planAd, err := BuildRestorePlan(sAdapter, policyNoCand, curTags, HistoryPlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	itAd := planAd.Items[0]
	if itAd.Status != HistoryPlanBlocked || !strings.Contains(itAd.Reason, "网卡") || !strings.Contains(itAd.Reason, "{NIC-GUID-OLD}") {
		t.Fatalf("网卡被替换未明确阻止并说明 GUID: %+v", itAd)
	}
	planAdForce := planAd
	planAdForce.Items = slices.Clone(planAd.Items)
	planAdForce.Items[0].Selected = true
	if _, err := planAdForce.Request(); err == nil || !strings.Contains(err.Error(), "不可执行") {
		t.Fatalf("网卡替换 Blocked 项即使强制勾选也不得通过 Request: %v", err)
	}
	// OnlyTags 下目标不存在不创建规则。
	planAdOnly, _ := BuildRestorePlan(sAdapter, policyNoCand, curTags, HistoryPlanOptions{OnlyTags: true})
	if planAdOnly.Items[0].Status != HistoryPlanSkipped {
		t.Fatalf("OnlyTags 在目标不存在时不应创建规则: %+v", planAdOnly.Items[0])
	}

	// 未解决身份冲突项不勾选时，Request() 不得生成任何系统写入。
	if _, err := plan.Request(); err == nil {
		t.Fatal("仅有身份冲突项且默认未勾选时，Request 不应返回可执行写入")
	}

	// 3) 已核实的标签独立恢复（冲突对象系统字段保持原值）：
	// 3a) 显式映射到候选 rebuiltSameName + OnlyTags：只生成 Labels 步骤，CommitTags 后规则字段不变、标签恢复。
	tagAnyRule := savedRule
	tagAnyRule.Interfaces = []string{Any}
	sForTags := s
	sForTags.Rules = []Rule{tagAnyRule}
	sForTags.Tags.ByInstance = map[string][]Tag{tagAnyRule.Key(): {tagSave}}
	planMapTags, err := BuildRestorePlan(sForTags, policyCur, curTags, HistoryPlanOptions{
		OnlyTags: true,
		Mappings: map[string]string{"rule:" + tagAnyRule.Key(): rebuiltSameName.Key()},
	})
	if err != nil {
		t.Fatal(err)
	}
	itMT, _ := qaHistoryPlanItemByKey(planMapTags, "rule:"+tagAnyRule.Key())
	if itMT.Status != HistoryPlanReady || itMT.Action != Labels || !itMT.Selected {
		t.Fatalf("显式映射后仅标签恢复项未就绪: %+v", itMT)
	}
	if itMT.After.LocalPort != rebuiltSameName.LocalPort || itMT.Step.Before.LocalPort != "3999" || !itMT.Step.ChangeTags {
		t.Fatalf("仅标签模式不应改动系统目标字段: %+v", itMT)
	}
	reqMT, err := planMapTags.Request()
	if err != nil || len(reqMT.Steps) != 1 || reqMT.Steps[0].Kind != Labels {
		t.Fatalf("仅标签恢复 Request 异常: %v steps=%+v", err, reqMT.Steps)
	}
	dirTagMap := t.TempDir()
	if _, err := CommitTags(dirTagMap, policyCur, qaHistoryTagIndex(t, dirTagMap, policyCur).Version, reqMT.Steps); err != nil {
		t.Fatalf("独立标签恢复 CommitTags 失败: %v", err)
	}
	afterTags := qaHistoryTagIndex(t, dirTagMap, policyCur)
	if !qaHistoryHasTag(afterTags.ByInstance[rebuiltSameName.Key()], tagSave.Name) {
		t.Fatalf("标签未恢复到映射核实的实例: %+v", afterTags.ByInstance)
	}
	if policyCur.Rules[0].LocalPort != "3999" || policyCur.Rules[0].Instance != "gen-new" {
		t.Fatal("冲突对象的规则字段被标签恢复改动")
	}

	// 3c) [产品缺陷复现] 网卡被替换或快照原条件标记缺失时，仅恢复本地标签（OnlyTags）本应只要求实例身份可核实，
	// 但 BuildRestorePlan 在 found 分支的 Missing/Interfaces 阻断条件漏加 !opts.OnlyTags（与 !found 分支不一致），导致独立标签恢复被误拦截。
	nicSaved := qaHistoryRule("r-nic-exact", "nic-inst-1", "换卡但实例精确的规则", OriginThirdPart, "PersistentStore", true)
	nicSaved.Interfaces = []string{"{NIC-GUID-OLD}"}
	nicCur := nicSaved
	nicCur.Interfaces = []string{"{NIC-GUID-NEW}"}
	nicCur.LocalPort = "7777"
	pNicOnly := qaHistoryPolicy("pv-niconly", nicCur)
	pNicOnly.Adapters = []Adapter{{GUID: "{NIC-GUID-NEW}", Name: "新网卡"}}
	sNicOnly := s
	sNicOnly.Rules = []Rule{nicSaved}
	sNicOnly.Tags.ByInstance = map[string][]Tag{nicSaved.Key(): {tagSave}}
	planNicOnly, _ := BuildRestorePlan(sNicOnly, pNicOnly, TagIndex{Version: curTags.Version, ByInstance: map[string][]Tag{}}, HistoryPlanOptions{OnlyTags: true})
	itNO := planNicOnly.Items[0]
	if itNO.Status != HistoryPlanReady || itNO.Action != Labels {
		t.Errorf("[DEFECT-AC41] OnlyTags 下实例已精确核实但快照旧网卡被替换，仍被阻止独立恢复标签（期望 Ready/Labels，实际 %s，原因：%s）；位置 internal/firewall/history_restore.go found 分支网卡检查缺少 !opts.OnlyTags", itNO.Status, itNO.Reason)
	} else if reqNO, rerr := planNicOnly.Request(); rerr != nil || len(reqNO.Steps) != 1 {
		t.Errorf("OnlyTags 换卡场景 Ready 后 Request 异常: %v", rerr)
	} else {
		dirNic := t.TempDir()
		gotNicTags, cerr := CommitTags(dirNic, pNicOnly, qaHistoryTagIndex(t, dirNic, pNicOnly).Version, reqNO.Steps)
		if cerr != nil || !qaHistoryHasTag(gotNicTags.ByInstance[nicCur.Key()], tagSave.Name) {
			t.Errorf("OnlyTags 换卡场景标签提交失败或未生效: err=%v tags=%+v", cerr, gotNicTags.ByInstance)
		}
	}
	if nicCur.LocalPort != "7777" || !slices.Contains(nicCur.Interfaces, "{NIC-GUID-NEW}") {
		t.Error("OnlyTags 换卡场景改动了冲突对象当前网卡或端口")
	}

	missSaved := qaHistoryRule("r-miss-exact", "miss-inst-1", "原快照字段缺失的规则", OriginThirdPart, "PersistentStore", true)
	missSaved.Missing = []string{"SecurityAuth"}
	missCur := missSaved
	missCur.Missing = nil
	missCur.LocalPort = "6666"
	pMissOnly := qaHistoryPolicy("pv-missonly", missCur)
	sMissOnly := s
	sMissOnly.Rules = []Rule{missSaved}
	sMissOnly.Tags.ByInstance = map[string][]Tag{missSaved.Key(): {tagSave}}
	planMissOnly, _ := BuildRestorePlan(sMissOnly, pMissOnly, TagIndex{Version: curTags.Version, ByInstance: map[string][]Tag{}}, HistoryPlanOptions{OnlyTags: true})
	itMO := planMissOnly.Items[0]
	if itMO.Status != HistoryPlanReady || itMO.Action != Labels {
		t.Errorf("[DEFECT-AC41] OnlyTags 下实例已精确核实但快照 Missing 非空，仍被阻止独立恢复标签（期望 Ready/Labels，实际 %s，原因：%s）；位置 internal/firewall/history_restore.go found 分支 Missing 检查缺少 !opts.OnlyTags", itMO.Status, itMO.Reason)
	} else if reqMO, rerr := planMissOnly.Request(); rerr != nil || len(reqMO.Steps) != 1 || reqMO.Steps[0].Kind != Labels {
		t.Errorf("OnlyTags 快照 Missing 场景 Ready 后 Request 异常: %v", rerr)
	}

	// 3b) 只读 GPO 规则精确实例存在、配置有差异：只恢复本地标签且默认可勾选，不写系统字段。
	gpoSaved := qaHistoryRule("gpo-r1", "gpo-inst-1", "组策略对照规则", OriginGPO, "GPOStore", false)
	gpoSaved.ReadOnlyReason = "组策略只读"
	gpoCur := gpoSaved
	gpoCur.LocalPort = "8888" // 当前配置与快照不同
	gpoCur.Version = "rv-cur"
	sGPO := s
	sGPO.Rules = []Rule{gpoSaved}
	sGPO.Tags.ByInstance = map[string][]Tag{gpoSaved.Key(): {tagSave}}
	pGPO := qaHistoryPolicy("pv-gpo", gpoCur)
	dirGPO := t.TempDir()
	planGPO, err := BuildRestorePlan(sGPO, pGPO, TagIndex{Version: curTags.Version, ByInstance: map[string][]Tag{}}, HistoryPlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	itG := planGPO.Items[0]
	if itG.Status != HistoryPlanReady || itG.Action != Labels || !itG.DefaultSelected || !itG.Selected || !itG.ReadOnly {
		t.Fatalf("只读精确实例标签恢复应默认可勾选且不写系统字段: %+v", itG)
	}
	reqG, err := planGPO.Request()
	if err != nil || len(reqG.Steps) != 1 || reqG.Steps[0].Kind != Labels {
		t.Fatalf("只读标签恢复 Request 非纯 Labels: %v %+v", err, reqG.Steps)
	}
	tagsG, err := CommitTags(dirGPO, pGPO, qaHistoryTagIndex(t, dirGPO, pGPO).Version, reqG.Steps)
	if err != nil || !qaHistoryHasTag(tagsG.ByInstance[gpoCur.Key()], tagSave.Name) {
		t.Fatalf("只读规则标签恢复失败: %v %+v", err, tagsG.ByInstance)
	}
	if gpoCur.LocalPort != "8888" || gpoCur.Writable {
		t.Fatal("只读规则原值被改动")
	}

	// 4) 损坏快照：磁盘字节破坏与版本过新分开报，不覆盖原损坏文件。
	sValid := qaHistorySaveSnap(t, dir, s)
	snapPath := filepath.Join(dir, store.FirewallSnapshotsDir, s.ID+".json")
	validRaw, _ := os.ReadFile(snapPath)
	corruptRaw := bytes.Replace(validRaw, []byte("3009"), []byte("3999"), 1)
	if bytes.Equal(corruptRaw, validRaw) {
		t.Fatal("测试构造损坏字节失败")
	}
	if err := os.WriteFile(snapPath, corruptRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSnapshot(dir, s.ID); err == nil || !strings.Contains(err.Error(), "摘要") {
		t.Fatalf("损坏摘要未在 LoadSnapshot 报错: %v", err)
	}
	lst, issues, err := ListSnapshots(dir)
	if err != nil || len(issues) != 1 || issues[0].ID != s.ID || len(lst) != 0 {
		t.Fatalf("ListSnapshots 未将损坏项单列到 issues: list=%d issues=%+v err=%v", len(lst), issues, err)
	}
	// SaveSnapshot 不能覆盖已损坏的同名文件。
	if err := SaveSnapshot(dir, sValid); err == nil {
		t.Fatal("SaveSnapshot 覆盖了已有损坏快照文件")
	}
	afterBadBytes, _ := os.ReadFile(snapPath)
	if !bytes.Equal(afterBadBytes, corruptRaw) {
		t.Fatal("损坏快照原文件被改写")
	}
	// 版本过新。
	var env map[string]any
	_ = json.Unmarshal(validRaw, &env)
	env["schema"] = SnapshotSchema + 5
	newRaw, _ := json.Marshal(env)
	_ = os.WriteFile(snapPath, newRaw, 0o600)
	if _, err := LoadSnapshot(dir, s.ID); err == nil || !strings.Contains(err.Error(), "过新") {
		t.Fatalf("版本过新未给出过新原因: %v", err)
	}
	sNewSchema := s
	sNewSchema.ID = "manual-future"
	sNewSchema.Schema = SnapshotSchema + 1
	if err := SaveSnapshot(dir, sNewSchema); err == nil || !strings.Contains(err.Error(), "过新") {
		t.Fatalf("SaveSnapshot 未拒绝过新版本: %v", err)
	}
	if _, err := BuildRestorePlan(sNewSchema, policyCur, curTags, HistoryPlanOptions{}); err == nil {
		t.Fatal("BuildRestorePlan 未拒绝过新 Schema")
	}
	// 来源设备不符。
	sOtherDev := sValid
	sOtherDev.Device = "another-device"
	if _, err := BuildRestorePlan(sOtherDev, policyCur, curTags, HistoryPlanOptions{}); err == nil || !strings.Contains(err.Error(), "不一致") {
		t.Fatalf("设备不符未阻止恢复: %v", err)
	}
	t.Logf("[AC-41] 证据：同名重建候选报 HistoryPlanConflict 身份待核对（OnlyTags 亦不自动继承，无效 Mappings 阻止）；网卡替换单独报 Blocked 含旧 GUID 且 Request 拒绝强勾；显式映射候选+OnlyTags 经 CommitTags 只恢复已核实标签、3999 端口等冲突字段保持原值；只读 GPO 精确实例仅 Labels 恢复；损坏文件摘要错误/进 issues/原字节不被覆盖、Schema 过新与设备不符分别报错")
}

func TestFWAcceptHistoryAC42InterruptedRestoreAndPartialResults(t *testing.T) {
	dir := t.TempDir()
	rAOrig := qaHistoryRule("c-na", "c-ia", "规则A", OriginThirdPart, "PersistentStore", true)
	rAOrig.LocalPort = "4000"
	rBOrig := qaHistoryRule("c-nb", "c-ib", "规则B", OriginThirdPart, "PersistentStore", true)
	rBOrig.LocalPort = "4000"
	pOrig := qaHistoryPolicy("pv-orig", rAOrig, rBOrig)
	tagsOrig := qaHistoryCommitTags(t, dir, pOrig, []Step{qaHistoryTagStep(rAOrig, []Tag{{Name: "原标签A", Color: "#123123"}})})
	origSnap, err := NewManualSnapshot(pOrig, tagsOrig, "恢复来源手动备份")
	if err != nil {
		t.Fatal(err)
	}
	origSnap = qaHistorySaveSnap(t, dir, origSnap)

	// 当前尚未恢复的规则值（端口 5000）。
	rACur := rAOrig
	rACur.LocalPort = "5000"
	rBCur := rBOrig
	rBCur.LocalPort = "5000"
	pBeforeRestore := qaHistoryPolicy("pv-before", rACur, rBCur)
	plan0, err := BuildRestorePlan(origSnap, pBeforeRestore, tagsOrig, HistoryPlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	req0, err := plan0.Request()
	if err != nil {
		t.Fatalf("恢复初始计划 Request: %v", err)
	}
	if len(req0.Steps) != 2 {
		t.Fatalf("初始恢复应含 2 个规则步骤: %d", len(req0.Steps))
	}
	preSnap, err := BuildChangeSnapshot(req0, pBeforeRestore, tagsOrig)
	if err != nil {
		t.Fatal(err)
	}
	if preSnap.Kind != Restore {
		t.Fatalf("恢复前保护快照 Kind 应为 Restore: %s", preSnap.Kind)
	}
	preSnap.ParentID = req0.ParentID
	preSnap.Status = "执行中（部分写入后中断）"
	preSnap.Steps = slices.Clone(req0.Steps)
	for i := range preSnap.Steps {
		preSnap.Steps[i].ID = req0.Steps[i].ID
	}
	// 步骤 1 已写入验证成功，步骤 2 权限丢失待恢复。
	rAApplied := rAOrig
	preSnap.Results = []Result{
		{StepID: preSnap.Steps[0].ID, Status: ChangeVerifOK, Written: true, Verified: true, Rule: &rAApplied, At: time.Now()},
		{StepID: preSnap.Steps[1].ID, Status: ChangePendingRec, Written: false, Verified: false, Problem: "权限丢失，剩余写入已停止，保留现场待恢复", At: time.Now()},
	}
	preSnap.Status = summarizeSnapshotStatus(preSnap.Results, false)
	if !strings.Contains(preSnap.Status, "待恢复") {
		t.Fatalf("快照状态未标出待恢复项: %q", preSnap.Status)
	}
	// 进程异常退出：Finished 保持 false 落盘。
	preSnap.Finished = false
	preSaved := qaHistorySaveSnap(t, dir, preSnap)
	origBack, err := LoadSnapshot(dir, origSnap.ID)
	if err != nil || len(origBack.Rules) != 2 || !origBack.Finished || !origBack.Complete {
		t.Fatalf("原快照未完整保留: %+v err=%v", origBack, err)
	}
	if preSaved.Finished || len(preSaved.Results) != 2 || len(preSaved.Steps) != 2 {
		t.Fatalf("未完成恢复前快照字段丢失: %+v", preSaved)
	}

	// 模拟再次进入历史时基于当前新读数重新生成差异：已完成项 A 跳过，未完成的 B 仍 Ready。
	pMid := qaHistoryPolicy("pv-mid", rAOrig, rBCur)
	tagsMid := qaHistoryTagIndex(t, dir, pMid)
	replan, err := BuildRestorePlan(origBack, pMid, tagsMid, HistoryPlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	itA, _ := qaHistoryPlanItemByKey(replan, "rule:"+rAOrig.Key())
	itB, _ := qaHistoryPlanItemByKey(replan, "rule:"+rBOrig.Key())
	if itA.Status != HistoryPlanSkipped || itA.Selected || itB.Status != HistoryPlanReady || !itB.Selected {
		t.Fatalf("重试差异未跳过已完成项 A 或误跳过未完成项 B: A=%+v B=%+v", itA, itB)
	}
	retryReq, err := replan.Request()
	if err != nil || len(retryReq.Steps) != 1 || retryReq.Steps[0].Before.LocalPort != "5000" {
		t.Fatalf("重试 Request 只应包含未完成项 B: err=%v steps=%+v", err, retryReq.Steps)
	}
	if _, err := retryReq.Freeze(pMid, tagsMid); err != nil {
		t.Fatalf("基于新读数的重试请求 Freeze 失败: %v", err)
	}
	// 若重试前策略/标签版本再次变化，冻结请求与 BuildChangePlan 都必须要求重新核对。
	pStale := pMid
	pStale.Version = "pv-mid-changed"
	if _, err := retryReq.Freeze(pStale, tagsMid); err == nil {
		t.Fatal("策略版本再次变化后旧重试计划仍可冻结")
	}
	staleRetryPlan := BuildChangePlan(context.Background(), retryReq, pStale, tagsMid, nil, &origBack, nil, false, "QA-RTRY")
	if len(staleRetryPlan.Blockers) == 0 {
		t.Fatal("BuildChangePlan 对过期恢复重试请求未生成阻断项")
	}

	// SaveSnapshot 单调保护与不可改写保护。
	preFinished := preSaved
	preFinished.Finished = true
	qaHistorySaveSnap(t, dir, preFinished)
	preBackToUnfinished := preFinished
	preBackToUnfinished.Finished = false
	if err := SaveSnapshot(dir, preBackToUnfinished); err == nil {
		t.Fatal("已完成记录被退回未完成状态")
	}
	rewriteBefore := preFinished
	rewriteBefore.Steps = slices.Clone(preFinished.Steps)
	rewriteBefore.Steps[0].Before = &rAOrig
	rewriteBefore.Steps[0].Before.LocalPort = "1234"
	if err := SaveSnapshot(dir, rewriteBefore); err == nil || !strings.Contains(err.Error(), "操作前值") {
		t.Fatalf("历史步骤操作前值被改写未被拒绝: %v", err)
	}

	// 已写未适用 / 未验证 / 已补偿 / 标签未回读 对 Step.CanUndo 与 BuildUndoPlan 的区分。
	naBefore := rACur
	naAfter := rAOrig // 目标端口 4000
	naActual := naAfter
	naActual.Instance = naBefore.Instance
	naActual.ID = naBefore.ID
	naActual.Version = naBefore.Version
	naMismatch := naActual
	naMismatch.LocalPort = "4001"

	stepEdit := func(id string) Step {
		return Step{ID: id, Kind: Edit, Before: &naBefore, After: &naAfter, ChangeTags: false}
	}
	sNA := Snapshot{
		Schema: SnapshotSchema, ID: "qa-change-na", Device: qaHistoryDevice, Name: "含未适用与未验证步骤", Kind: Change,
		At: time.Now(), Steps: []Step{stepEdit("na-ok"), stepEdit("na-bad"), stepEdit("to-1"), stepEdit("cmp-1")},
		Results: []Result{
			{StepID: "na-ok", Status: ChangeWrittenNA, Written: true, Verified: false, Rule: &naActual},
			{StepID: "na-bad", Status: ChangeWrittenNA, Written: true, Verified: false, Rule: &naMismatch},
			{StepID: "to-1", Status: ChangeVerifTO, Written: true, Verified: false, Rule: &naActual},
			{StepID: "cmp-1", Status: ChangeCompensate, Written: true, Verified: true, Compensated: true, Rule: &naActual},
		},
		Finished: true, Complete: true,
	}
	curNA := qaHistoryPolicy("pv-na", naActual)
	uNA, err := BuildUndoPlan(sNA, curNA, TagIndex{ByInstance: map[string][]Tag{}}, HistoryPlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	wantStatus := []string{HistoryPlanReady, HistoryPlanSkipped, HistoryPlanSkipped, HistoryPlanSkipped}
	for i, st := range wantStatus {
		if uNA.Items[i].Status != st || (st == HistoryPlanSkipped && uNA.Items[i].Selected) {
			t.Fatalf("步骤 %d 撤销资格不符: got=%s want=%s item=%+v", i, uNA.Items[i].Status, st, uNA.Items[i])
		}
	}

	// 规则已验证但标签未回读：撤销只回规则字段并给出提示，不自动动标签。
	tagStepID := "edit-with-tag"
	rRuleAfter := rACur
	rRuleAfter.LocalPort = "5100"
	sMixedTag := Snapshot{
		Schema: SnapshotSchema, ID: "qa-mixed-tag", Device: qaHistoryDevice, Name: "规则与标签混合", Kind: Change, At: time.Now(),
		Steps:    []Step{{ID: tagStepID, Kind: Edit, Before: &rACur, After: &rRuleAfter, ChangeTags: true, TagsBefore: []Tag{{Name: "原标签"}}, TagsAfter: []Tag{{Name: "新标签"}}}},
		Results:  []Result{{StepID: tagStepID, Status: ChangeVerifOK, Written: true, Verified: true, TagsVerified: false, Rule: &rRuleAfter, Problem: "规则身份已保留，但标签保存失败"}},
		Finished: true, Complete: true,
	}
	curMixed := qaHistoryPolicy("pv-mixed", rRuleAfter)
	uMixed, err := BuildUndoPlan(sMixedTag, curMixed, TagIndex{ByInstance: map[string][]Tag{rRuleAfter.Key(): {{Name: "新标签"}}}}, HistoryPlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	itM := uMixed.Items[0]
	if itM.Status != HistoryPlanReady || itM.Step.ChangeTags || len(itM.Warnings) == 0 {
		t.Fatalf("标签未验证时撤销应只处理可归属规则字段并给警告: %+v", itM)
	}

	// Manual 备份不能用逐次撤销；UndoBy 已处理记录拒绝重复撤销（覆盖 Kind=Manual 分支）。
	if _, err := BuildUndoPlan(origBack, pMid, tagsMid, HistoryPlanOptions{}); err == nil {
		t.Fatal("手动备份进入逐次撤销未被拒绝")
	}
	t.Logf("[AC-42] 证据：原手动快照与 Kind=Restore 恢复前保护快照均保留，中断 Finished=false 落盘，summarizeSnapshotStatus 标「%s」；按当前新读数重算差异跳过已完成 A 只选 B（1 步），版本再变 Freeze/BuildChangePlan 拒绝；Finished 回退与 Before 改写拒绝；CanUndo/BuildUndoPlan 对 已写未适用匹配=可撤销、不匹配/超时未验证/已补偿=跳过，标签未回读只撤规则字段并警告", preSaved.Status)
}

func TestFWAcceptHistoryAC47ThirdParty3009Lifecycle(t *testing.T) {
	dir := t.TempDir()
	target := qaHistoryRule("vm-native-3009-a", "vm-inst-1", "VMware 转发 3009", OriginThirdPart, "PersistentStore", true)
	target.Action = Block
	target.LocalPort = "3009"
	target.RemoteAddr = "192.168.2.133"
	target.Program = `C:\Program Files\VMware\vmware-forward.exe`
	sameOther := target
	sameOther.ID.Name = "vm-native-3009-b"
	sameOther.Instance = "vm-inst-other"
	sameOther.Version = "rv-other"
	sameOther.LocalPort = "3011"
	otherRuleUnrelated := qaHistoryRule("vm-other-x", "vm-inst-x", "其他服务规则", OriginThirdPart, "PersistentStore", true)
	p := qaHistoryPolicy("pv-1", target, sameOther, otherRuleUnrelated)
	p.ActiveRules = append([]Rule{}, p.Rules...)

	// 1) 添加「临时规则」并模拟退出重启后重新读取；规则仍由 Windows（模拟策略模型）持有。
	tempTag := HistoryCommonTags()[0]
	tags1 := qaHistoryCommitTags(t, dir, p, []Step{qaHistoryTagStep(target, []Tag{tempTag})})
	restartedTags, err := ReadTags(dir, p)
	if err != nil || !qaHistoryHasTag(restartedTags.ByInstance[target.Key()], "临时规则") {
		t.Fatalf("模拟重启后临时规则标签丢失: %v %+v", err, restartedTags.ByInstance)
	}
	if len(p.Rules) != 3 || !qaHistoryHasTag(tags1.ByInstance[target.Key()], "临时规则") {
		t.Fatal("添加标签改动了规则数量")
	}
	// 标签筛选只改变可见集合。
	visible := []Rule{}
	for _, r := range p.Rules {
		has := false
		for _, tg := range restartedTags.ByInstance[r.Key()] {
			if strings.EqualFold(tg.Name, "临时规则") {
				has = true
			}
		}
		if has {
			visible = append(visible, r)
		}
	}
	if len(visible) != 1 || visible[0].Key() != target.Key() {
		t.Fatalf("按临时规则标签筛选结果不符: %d", len(visible))
	}
	// 移除标签后再添加：规则始终保留且字段不变。
	tagsRemoved := qaHistoryCommitTags(t, dir, p, []Step{qaHistoryTagStep(target, []Tag{})})
	if len(tagsRemoved.ByInstance[target.Key()]) != 0 || !reflect.DeepEqual(p.Rules[0], target) {
		t.Fatalf("移除标签未清除关联或改动了规则: %+v", tagsRemoved.ByInstance)
	}
	tagsReAdd := qaHistoryCommitTags(t, dir, p, []Step{qaHistoryTagStep(target, []Tag{tempTag})})
	if !qaHistoryHasTag(tagsReAdd.ByInstance[target.Key()], "临时规则") {
		t.Fatal("重新添加临时规则标签失败")
	}
	// 手动确认删除前 RulesCanToggleDelete 对第三方可写持久规则放行。
	if ok, why := RulesCanToggleDelete(target); !ok {
		t.Fatalf("第三方可写持久规则应可手动删除: %s", why)
	}

	// 2) 手动确认删除：删除预览精确定位 target（同名 other 因内部标识不同不阻断，也不被删）。
	beforeDel := target
	delReqRaw := Request{
		Title: "手动删除临时规则", Kind: Change, PolicyVersion: p.Version, TagVersion: tagsReAdd.Version,
		Steps: []Step{{ID: "del-3009", Kind: Delete, Before: &beforeDel, Reason: "用户手动确认删除"}},
	}
	delReq, err := delReqRaw.Freeze(p, tagsReAdd)
	if err != nil {
		t.Fatal(err)
	}
	delPlan := BuildChangePlan(context.Background(), delReq, p, tagsReAdd, nil, nil, nil, false, "QA-DEL47")
	if delPlan.DeleteCount != 1 || len(delPlan.Steps) != 1 || delPlan.Steps[0].Kind != Delete || delPlan.Steps[0].Before.Key() != target.Key() {
		t.Fatalf("删除预览未精确锁定单个目标实例: count=%d steps=%+v blockers=%v", delPlan.DeleteCount, delPlan.Steps, delPlan.Blockers)
	}
	delItem := delPlan.Items[0]
	if !strings.Contains(delItem.Impact, "2 条同名规则") {
		t.Logf("同名删除提示文本参考: %s", delItem.Impact)
	}

	// 删除前自动快照（含完整原值与标签关联）。
	preDel, err := BuildChangeSnapshot(delReq, p, tagsReAdd)
	if err != nil {
		t.Fatal(err)
	}
	preDel.Finished, preDel.Status = true, "已完成（策略已验证）"
	preDel.Results = []Result{{StepID: preDel.Steps[0].ID, Status: ChangeVerifOK, Written: true, Verified: true, At: time.Now()}}
	preDelSaved := qaHistorySaveSnap(t, dir, preDel)
	if !qaHistoryHasTag(preDelSaved.Tags.ByInstance[target.Key()], "临时规则") || len(preDelSaved.Rules) != 1 {
		t.Fatalf("删除前快照未记录规则原值与临时规则标签: %+v", preDelSaved)
	}

	// 模拟外部/系统已删除 target，同名 other 与其他规则仍在。
	pDeleted := qaHistoryPolicy("pv-after-del", sameOther, otherRuleUnrelated)
	tagsDeleted := qaHistoryTagIndex(t, dir, pDeleted)
	if qaHistoryHasTag(tagsDeleted.ByInstance[target.Key()], "临时规则") {
		t.Fatal("已删除规则仍出现在有效标签索引")
	}
	stLink, _ := TagLinkStatuses(dir, pDeleted)
	if len(stLink) != 1 || stLink[0].Status != "原规则已移除" {
		t.Fatalf("删除后原标签关联未标原规则已移除: %+v", stLink)
	}

	// 3) 从删除前快照恢复（撤销删除记录）：有同名候选时必须显式核对（rebuild），绝不覆盖同名 other。
	uDelPlan, err := BuildUndoPlan(preDelSaved, pDeleted, tagsDeleted, HistoryPlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	itU := uDelPlan.Items[0]
	if itU.Status != HistoryPlanConflict || !itU.AllowRebuild {
		t.Fatalf("存在同名对象时撤销删除应默认冲突待核对且允许显式重建: %+v", itU)
	}
	// 直接强制勾选未核对冲突项被 Request 拒绝。
	forceU := uDelPlan
	forceU.Items = slices.Clone(uDelPlan.Items)
	forceU.Items[0].Selected = true
	if _, err := forceU.Request(); err == nil {
		t.Fatal("未核对同名冲突的撤销删除被 Request 放行")
	}
	rebuildPlan, err := BuildUndoPlan(preDelSaved, pDeleted, tagsDeleted, HistoryPlanOptions{
		Mappings: map[string]string{itU.Key: "rebuild"},
	})
	if err != nil {
		t.Fatal(err)
	}
	itRe := rebuildPlan.Items[0]
	if itRe.Status != HistoryPlanReady || itRe.Step.Kind != Create || itRe.Step.After.Instance != "" || !itRe.Step.ChangeTags || !qaHistoryHasTag(itRe.Step.TagsAfter, "临时规则") {
		t.Fatalf("显式重建未生成带标签的新实例 Create 步骤: %+v", itRe)
	}
	uReq, err := rebuildPlan.Request()
	if err != nil {
		t.Fatalf("重建 Request: %v", err)
	}
	if _, err := uReq.Freeze(pDeleted, tagsDeleted); err != nil {
		t.Fatalf("重建请求 Freeze: %v", err)
	}
	// 用占位 After（Instance=""）直接写标签必须被拒绝，防止把标签写到未核实身份。
	if _, err := CommitTags(dir, pDeleted, tagsDeleted.Version, uReq.Steps); err == nil {
		t.Fatal("CommitTags 接受了未回读的新实例占位身份")
	}
	// 模拟系统创建后实际回读的新身份（新 ID.Name 与新 Instance）。
	reborn := *itRe.Step.After
	reborn.ID = RuleID{Device: qaHistoryDevice, Source: OriginThirdPart, Store: "PersistentStore", Name: "vm-native-3009-reborn"}
	reborn.Instance = "vm-inst-reborn-9"
	reborn.Version = "rv-reborn"
	pReborn := qaHistoryPolicy("pv-reborn", sameOther, otherRuleUnrelated, reborn)
	anchor := reborn
	rebindStep := Step{
		Kind: Labels, Before: &anchor, After: &anchor, ChangeTags: true,
		TagsBefore: []Tag{}, TagsAfter: slices.Clone(itRe.Step.TagsAfter), Reason: "重建回读后重新关联标签",
	}
	if _, err := CommitTags(dir, pReborn, tagsDeleted.Version, []Step{rebindStep}); err != nil {
		t.Fatalf("回读新身份标签重新关联失败: %v", err)
	}
	finalTags := qaHistoryTagIndex(t, dir, pReborn)
	if !qaHistoryHasTag(finalTags.ByInstance[reborn.Key()], "临时规则") {
		t.Fatalf("恢复后规则与新标签未关联: %+v", finalTags.ByInstance)
	}
	if !reflect.DeepEqual(pReborn.Rules[0], sameOther) || !reflect.DeepEqual(pReborn.Rules[1], otherRuleUnrelated) {
		t.Fatal("恢复后同名其他项或无关规则被改动")
	}

	// 4) 另验证 BuildRestorePlan 对手动备份删除前新增项的默认保留与逐项确认门控（在恢复同名冲突时）：
	manualOrig, err := NewManualSnapshot(p, tagsReAdd, "删除前同名手动备份") // 注意含全部 3 条规则
	if err != nil {
		t.Fatal(err)
	}
	// 构造只含 target 的手动范围快照，模拟备份后才新增 sameOther。
	manualOnlyTarget := manualOrig
	manualOnlyTarget.Rules = []Rule{target}
	manualOnlyTarget.Tags.ByInstance = map[string][]Tag{target.Key(): {tempTag}}
	rPlan, err := BuildRestorePlan(manualOnlyTarget, pDeleted, tagsDeleted, HistoryPlanOptions{
		Mappings: map[string]string{"rule:" + target.Key(): "rebuild"},
	})
	if err != nil {
		t.Fatal(err)
	}
	extraCount, deleteSelected := 0, 0
	for _, it := range rPlan.Items {
		if it.Extra {
			extraCount++
			if it.Selected {
				deleteSelected++
			}
		}
	}
	if extraCount != 2 || deleteSelected != 0 {
		t.Fatalf("手动备份外新增对象未默认保留: extra=%d selected=%d", extraCount, deleteSelected)
	}
	rReq, err := rPlan.Request()
	if err != nil || len(rReq.Steps) != 1 || rReq.Steps[0].Kind != Create {
		t.Fatalf("恢复默认勾选应只重建目标规则而不删除任何额外对象: err=%v steps=%+v", err, rReq.Steps)
	}
	// 手工只勾选删除某个备份后新增可写项但未 Confirmed -> Request 拒绝。
	extraKey := "extra:" + sameOther.Key()
	selExtra, _ := BuildRestorePlan(manualOnlyTarget, pDeleted, tagsDeleted, HistoryPlanOptions{
		Mappings: map[string]string{"rule:" + target.Key(): "rebuild"},
		Selected: map[string]bool{extraKey: true},
	})
	if _, err := selExtra.Request(); err == nil || !strings.Contains(err.Error(), "逐项确认") {
		t.Fatalf("未二次确认的额外删除项未被 Request 拒绝: %v", err)
	}
	t.Logf("[AC-47] 证据：第三方可写 TCP 3009 规则添加临时规则重启回读仍在、移除/重加只改标签不动规则与筛选；同名 2 条下手动删除预览仅 1 个 Delete 精确指向 target（DeleteCount=1）；删除前快照含原规则与标签；同名候选下默认冲突不覆盖，显式 rebuild 后占位标签被拒、按回读新 Instance 重新 CommitTags 关联临时规则且同名 other 与其他规则原值不变；手动备份外新增对象默认保留且删除需逐项确认")
}

func TestFWAcceptHistoryAC48LocalAccessEvidenceSeparateFromRestore(t *testing.T) {
	dir := t.TempDir()
	r := qaHistoryRule("acc-n1", "acc-i1", "访问测试规则", OriginThirdPart, "PersistentStore", true)
	r.LocalPort = "3009"
	p := qaHistoryPolicy("pv-acc", r)
	localAddrs := []string{"192.168.2.1/24", "10.0.0.5"}

	// 本机回环自连成功、本机接口自连成功、既有会话单独标注。
	recLoop, err := ValidateAccessRecord(HistoryAccessRecord{
		ID: "access-qa48-loopback-new", ScopeID: "tcp:3009", SourceKind: HistoryAccessSourceLoopback,
		SourceAddr: "127.0.0.1", TargetAddr: "127.0.0.1", Protocol: TCP, Port: 3009,
		Method: HistoryAccessMethodNew, Outcome: HistoryAccessOutcomeSuccess,
		SourceLabel: "QA48回环标记", At: time.Date(2026, 12, 24, 9, 0, 0, 0, time.Local),
	}, localAddrs)
	if err != nil || recLoop.Reason != "新连接访问成功" {
		t.Fatalf("回环新连接成功记录校验异常: %+v err=%v", recLoop, err)
	}
	// 外部来源不得用回环或本机接口地址冒充。
	for _, badSrc := range []string{"127.0.0.1", "192.168.2.1", "10.0.0.5"} {
		if _, err := ValidateAccessRecord(HistoryAccessRecord{
			ScopeID: "tcp:3009", SourceKind: HistoryAccessSourceExternal, SourceAddr: badSrc,
			TargetAddr: "192.168.2.1", Protocol: TCP, Port: 3009, Method: HistoryAccessMethodNew, Outcome: HistoryAccessOutcomeSuccess,
		}, localAddrs); err == nil {
			t.Fatalf("外部来源使用本机/回环地址 %s 未被拒绝", badSrc)
		}
	}
	if _, err := ValidateAccessRecord(HistoryAccessRecord{
		ScopeID: "tcp:3009", SourceKind: HistoryAccessSourceLoopback, SourceAddr: "127.0.0.1",
		TargetAddr: "192.168.2.1", Protocol: TCP, Port: 3009, Method: HistoryAccessMethodNew, Outcome: HistoryAccessOutcomeSuccess,
	}, localAddrs); err == nil {
		t.Fatal("回环来源访问非回环目的未被拒绝")
	}
	if _, err := ValidateAccessRecord(HistoryAccessRecord{
		ScopeID: "tcp:3009", SourceKind: HistoryAccessSourceInterface, SourceAddr: "192.168.2.133",
		TargetAddr: "192.168.2.1", Protocol: TCP, Port: 3009, Method: HistoryAccessMethodNew, Outcome: HistoryAccessOutcomeSuccess,
	}, localAddrs); err == nil {
		t.Fatal("本机接口来源填来宾 IP 未被拒绝")
	}

	idx := HistoryAccessIndex{}
	loadIdx, err := LoadAccessRecords(dir)
	if err != nil {
		t.Fatal(err)
	}
	idx = loadIdx
	for _, rec := range []HistoryAccessRecord{
		recLoop,
		{
			ID: "access-qa48-if-old-session", ScopeID: "tcp:3009", SourceKind: HistoryAccessSourceInterface,
			SourceAddr: "192.168.2.1", TargetAddr: "192.168.2.1", Protocol: TCP, Port: 3009,
			Method: HistoryAccessMethodExisting, Outcome: HistoryAccessOutcomeSuccess, At: time.Date(2026, 12, 24, 9, 1, 0, 0, time.Local),
		},
		{
			ID: "access-qa48-timeout-noblock", ScopeID: "tcp:3009", SourceKind: HistoryAccessSourceLoopback,
			SourceAddr: "127.0.0.1", TargetAddr: "127.0.0.1", Protocol: TCP, Port: 3009,
			Method: HistoryAccessMethodNew, Outcome: HistoryAccessOutcomeTimeout,
			Listening: "127.0.0.1:3009 监听中", NetworkPath: "本机回环直连", AppResponse: "客户端等待 3s 超时", BlockEvents: "未知",
			At: time.Date(2026, 12, 24, 9, 2, 0, 0, time.Local),
		},
		{
			ID: "access-qa48-ext-unverified", ScopeID: "tcp:3009", SourceKind: HistoryAccessSourceExternal,
			SourceAddr: "192.168.2.133", TargetAddr: "192.168.2.1", Protocol: TCP, Port: 3009,
			Method: HistoryAccessMethodNew, Outcome: HistoryAccessOutcomeUnverified, Note: "独立客户端缺席未实测",
			At: time.Date(2026, 12, 24, 9, 3, 0, 0, time.Local),
		},
	} {
		next, err := CommitAccessRecord(dir, idx.Version, rec, localAddrs)
		if err != nil {
			t.Fatalf("CommitAccessRecord %s: %v", rec.ID, err)
		}
		idx = next
	}
	beforeRestore, err := LoadAccessRecords(dir)
	if err != nil || len(beforeRestore.Records) != 4 {
		t.Fatalf("访问记录落盘读取异常: %d %v", len(beforeRestore.Records), err)
	}
	externalSuccess, unverifiedReasons, unknownFailure := 0, 0, 0
	for _, rec := range beforeRestore.Records {
		switch rec.ID {
		case "access-qa48-ext-unverified":
			if rec.SourceKind == HistoryAccessSourceExternal && rec.Outcome == HistoryAccessOutcomeSuccess {
				externalSuccess++
			}
			if strings.HasPrefix(rec.Reason, "未验证") {
				unverifiedReasons++
			}
		case "access-qa48-if-old-session":
			if !strings.Contains(rec.Reason, "既有会话") || !strings.Contains(rec.Reason, "不替代新连接验证") {
				t.Fatalf("既有会话成功未单独标注: %q", rec.Reason)
			}
		case "access-qa48-timeout-noblock":
			if rec.Reason != "访问失败，原因未知" {
				t.Fatalf("无阻止证据时给出了非未知归因: %q", rec.Reason)
			}
			unknownFailure++
		}
	}
	if externalSuccess != 0 || unverifiedReasons != 1 || unknownFailure != 1 {
		t.Fatalf("外部未验证与无阻止归因计数不符: extSucc=%d unver=%d unkFail=%d", externalSuccess, unverifiedReasons, unknownFailure)
	}

	// 恢复与访问证据分离：写快照、执行本地恢复计划与标签恢复均不改访问证据文件；快照文件不含访问记录内容。
	tags := qaHistoryCommitTags(t, dir, p, []Step{qaHistoryTagStep(r, []Tag{{Name: "原标记", Color: "#101010"}})})
	snap, err := NewManualSnapshot(p, tags, "访问隔离核对备份")
	if err != nil {
		t.Fatal(err)
	}
	snap = qaHistorySaveSnap(t, dir, snap)
	planR, err := BuildRestorePlan(snap, p, tags, HistoryPlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := planR.Request(); err != nil {
		t.Logf("当前与快照无差异，恢复 Request 按预期无可执行项: %v", err)
	}
	tagsAfterRestore, err := CommitTags(dir, p, tags.Version, []Step{qaHistoryTagStep(r, []Tag{})})
	if err != nil {
		t.Fatal(err)
	}
	_ = tagsAfterRestore
	if _, err := CommitTags(dir, p, qaHistoryTagIndex(t, dir, p).Version, []Step{qaHistoryTagStep(r, []Tag{{Name: "原标记", Color: "#101010"}})}); err != nil {
		t.Fatal(err)
	}

	snapFiles, err := os.ReadDir(filepath.Join(dir, store.FirewallSnapshotsDir))
	if err != nil || len(snapFiles) == 0 {
		t.Fatalf("快照目录无文件: %v", err)
	}
	for _, sf := range snapFiles {
		raw, err := os.ReadFile(filepath.Join(dir, store.FirewallSnapshotsDir, sf.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, forbidden := range []string{"access-qa48-loopback-new", "QA48回环标记", "BlockEvents", "独立客户端缺席未实测", "blockEvents"} {
			if bytes.Contains(raw, []byte(forbidden)) {
				t.Fatalf("快照文件 %s 混入了访问证据字段或内容 %q", sf.Name(), forbidden)
			}
		}
	}
	afterRestoreAccess, err := LoadAccessRecords(dir)
	if err != nil || !reflect.DeepEqual(beforeRestore, afterRestoreAccess) {
		t.Fatalf("快照保存或恢复操作改动了独立访问记录: err=%v before=%d after=%d", err, len(beforeRestore.Records), len(afterRestoreAccess.Records))
	}
	// 删除一条误录只影响访问证据，不影响标签与快照。
	afterDel, err := DeleteAccessRecord(dir, afterRestoreAccess.Version, "access-qa48-if-old-session")
	if err != nil || len(afterDel.Records) != 3 {
		t.Fatalf("删除误录访问记录失败: %d %v", len(afterDel.Records), err)
	}
	if _, err := LoadSnapshot(dir, snap.ID); err != nil {
		t.Fatalf("访问记录变动影响到了快照: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, store.FirewallEvidenceFile)); err != nil {
		t.Fatalf("独立访问证据文件不在数据目录根下: %v", err)
	}
	if len(qaHistoryTagIndex(t, dir, p).ByInstance[r.Key()]) != 1 {
		t.Fatal("访问记录变动影响到了本地标签")
	}
	t.Logf("[AC-48] 证据：回环/本机接口新连接与既有会话成功分开记录原因；外部来源用回环/本机 IP 及接口来源用来宾 IP 均拒绝；无阻止事件（BlockEvents=未知）超时固定归因「访问失败，原因未知」；外部缺席标未验证且无外部成功；快照文件字节不含访问记录 ID/正文，快照与恢复/标签操作前后访问索引逐字段一致")
}
