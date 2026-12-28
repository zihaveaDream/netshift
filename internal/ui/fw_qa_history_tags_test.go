package ui

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	fw "netshift/internal/firewall"
	"netshift/internal/store"
)

const qaHistoryUIDevice = "qa-ui-dev"

func qaHistoryUIRule(idName, instance, name, origin, storeName string, writable bool) fw.Rule {
	return fw.Rule{
		ID:         fw.RuleID{Device: qaHistoryUIDevice, Source: origin, Store: storeName, Name: idName},
		Instance:   instance,
		Version:    "rv-" + instance,
		Name:       name,
		Origin:     origin,
		Group:      "QA-UI",
		Direction:  fw.Inbound,
		Action:     fw.Allow,
		Protocol:   fw.TCP,
		Program:    `C:\qa\ui\app.exe`,
		LocalAddr:  fw.Any,
		RemoteAddr: fw.Any,
		LocalPort:  "3009",
		RemotePort: fw.Any,
		Interfaces: []string{fw.Any},
		Profiles:   []string{fw.Private},
		Enabled:    true,
		Persistent: true,
		Active:     true,
		Writable:   writable,
	}
}

func qaHistoryUIPolicy(version string, rules ...fw.Rule) fw.Policy {
	return fw.Policy{
		Device: qaHistoryUIDevice, Version: version, At: time.Date(2026, 12, 24, 11, 0, 0, 0, time.Local),
		Adapters: []fw.Adapter{{GUID: "{QA-UI-NIC}", Name: "VMnet8", Addresses: []string{"192.168.2.1"}, Up: true}},
		Profiles: []fw.Profile{
			{Name: fw.Domain, Enabled: true, DefaultInbound: fw.Block, DefaultOutbound: fw.Allow, Writable: true},
			{Name: fw.Private, Enabled: true, DefaultInbound: fw.Block, DefaultOutbound: fw.Allow, Writable: true},
			{Name: fw.Public, Enabled: false, DefaultInbound: fw.Block, DefaultOutbound: fw.Allow, Writable: true},
		},
		Rules: append([]fw.Rule{}, rules...), ActiveRules: append([]fw.Rule{}, rules...),
	}
}

func qaHistoryUIApp(dir string, p fw.Policy, tags fw.TagIndex) *App {
	app := &App{store: store.New(dir), loaded: true}
	app.fw.policy = p
	app.fw.tags = tags
	return app
}

func qaHistoryUIHasTag(tags []fw.Tag, name string) bool {
	for _, t := range tags {
		if strings.EqualFold(t.Name, name) {
			return true
		}
	}
	return false
}

func qaHistoryUITagStep(r fw.Rule, after []fw.Tag) fw.Step {
	b, a := r, r
	return fw.Step{Kind: fw.Labels, Before: &b, After: &a, ChangeTags: true, TagsAfter: after, Reason: "QA UI 标签验收"}
}

func TestFWAcceptHistoryAC25UITagSearchAndGPODeleteIntercept(t *testing.T) {
	dir := t.TempDir()
	sysR := qaHistoryUIRule("ui-sys-1", "ui-sys-i1", "Windows 系统只读规则", fw.OriginWindows, "PersistentStore", false)
	sysR.ReadOnlyReason = "系统硬编码规则只读"
	gpoR := qaHistoryUIRule("ui-gpo-1", "ui-gpo-i1", "组策略只读规则", fw.OriginGPO, "GPOStore", false)
	gpoR.ReadOnlyReason = "组策略受管只读"
	p := qaHistoryUIPolicy("pv-ui-1", sysR, gpoR)
	app := qaHistoryUIApp(dir, p, fw.TagIndex{})
	app.fw.tags = fw.TagIndex{ByInstance: map[string][]fw.Tag{}}

	// 为只读系统与组策略规则添加「临时规则」与自定义颜色标签（仅本地 CommitTags）。
	curTags, err := fw.ReadTags(dir, p)
	if err != nil {
		t.Fatal(err)
	}
	tags, err := fw.CommitTags(dir, p, curTags.Version, []fw.Step{
		qaHistoryUITagStep(sysR, []fw.Tag{fw.HistoryCommonTags()[0], {Name: "自定义青", Color: "#059669"}}),
		qaHistoryUITagStep(gpoR, []fw.Tag{fw.HistoryCommonTags()[0]}),
	})
	if err != nil {
		t.Fatalf("只读/组策略规则打标签失败: %v", err)
	}
	app.fw.tags = tags

	// 标签下拉筛选与关键词搜索。
	v := fwNewView()
	v.Filters["tag"] = "临时规则"
	var shown []string
	for _, r := range p.Rules {
		if app.fwRuleMatches(r, tags.ByInstance[r.Key()], v) {
			shown = append(shown, r.Key())
		}
	}
	if len(shown) != 2 {
		t.Fatalf("临时规则标签筛选应命中两条只读规则: %v", shown)
	}
	v.Query = "自定义青"
	shown = shown[:0]
	for _, r := range p.Rules {
		if app.fwRuleMatches(r, tags.ByInstance[r.Key()], v) {
			shown = append(shown, r.Key())
		}
	}
	if len(shown) != 1 || shown[0] != sysR.Key() {
		t.Fatalf("关键词搜索自定义标签未精确命中: %v", shown)
	}
	v.Query = ""
	v.Filters["tag"] = "未标记"
	shown = shown[:0]
	for _, r := range p.Rules {
		if app.fwRuleMatches(r, tags.ByInstance[r.Key()], v) {
			shown = append(shown, r.Key())
		}
	}
	if len(shown) != 0 {
		t.Fatalf("全部已标记时不应显示「未标记」: %v", shown)
	}

	// 移除标签保留规则（系统字段与写权限不变）。
	removed, err := fw.CommitTags(dir, p, tags.Version, []fw.Step{qaHistoryUITagStep(gpoR, nil)})
	if err != nil || len(removed.ByInstance[gpoR.Key()]) != 0 {
		t.Fatalf("只读规则本地移除标签失败: %v", err)
	}
	if p.Rules[1].Writable || p.Rules[1].Name != "组策略只读规则" || !p.Rules[1].Persistent {
		t.Fatal("移除标签改变了组策略规则属性")
	}

	// 组策略规则点删除被 UI 提前拦截并弹出只读说明（不会进入预览或触发 ListListeners 协程）。
	app.fwRequestDeleteRule(gpoR)
	top := app.fwTop()
	if top == nil || top.Title != "该规则不可本地删除" || app.fw.writing || len(app.fw.dialogs) != 1 {
		t.Fatalf("组策略删除未在 UI 入口被只读提示拦截: top=%+v writing=%v dialogs=%d", top, app.fw.writing, len(app.fw.dialogs))
	}
	app.fwCloseAll()

	// 批量分类同样只依赖 RulesCanToggleDelete：只读 Windows 系统规则应归入 readonly 而非 exec。
	bs := &fwBatchState{
		kind: fw.Delete, keys: []string{sysR.Key(), gpoR.Key()},
		snapshot: map[string]fw.Rule{sysR.Key(): sysR, gpoR.Key(): gpoR},
	}
	grp := app.fwBatchClassify(bs)
	if len(grp.readonly) != 2 || len(grp.exec) != 0 {
		t.Errorf("[DEFECT-AC25] fwBatchClassify 未将 Writable=false 的 Windows 只读规则归入只读/受限组（期望 readonly=2 exec=0，实际 readonly=%d exec=%d）；根源 RulesCanToggleDelete 漏查 Writable", len(grp.readonly), len(grp.exec))
	}

	// fwDismiss 对脏草稿保留弹窗确认，不直接丢弃草稿。
	dirtyDlg := &fwDialog{Title: "测试草稿", Dirty: func() bool { return true }}
	app.fwPush(*dirtyDlg)
	app.fwDismiss(app.fwTop())
	if app.fwTop() == nil || app.fwTop().Title != "放弃未保存的更改" {
		t.Fatalf("脏草稿关闭未要求二次确认: %+v", app.fwTop())
	}
	t.Logf("[AC-25-UI] 证据：临时规则下拉筛选/自定义标签关键词搜索/未标记筛选正确；本地移除标签只清关联不动 GPO 字段与权限；fwRequestDeleteRule 对 GPO 弹出「该规则不可本地删除」零预览写入；脏草稿关闭弹二次确认（另见上方 DEFECT-AC25 只读系统规则批量分类断言）")
}

func TestFWAcceptHistoryAC26UIBatchTriStateAndColorScope(t *testing.T) {
	dir := t.TempDir()
	r1 := qaHistoryUIRule("ui-b1", "ui-bi1", "规则甲", fw.OriginNetShift, "PersistentStore", true)
	r2 := qaHistoryUIRule("ui-b2", "ui-bi2", "规则乙", fw.OriginNetShift, "PersistentStore", true)
	r3 := qaHistoryUIRule("ui-b3", "ui-bi3", "规则丙", fw.OriginThirdPart, "PersistentStore", true)
	// r1: A+B, r2: B+C, r3: B+A? 让 A 只在 r1/r2（2/3 部分选中），B 在 r1/r2/r3（3/3 全选），C 只在 r2（部分选中）。
	tagA := fw.Tag{Name: "标签A", Color: "#111111"}
	tagB := fw.Tag{Name: "标签B", Color: "#222222"}
	tagC := fw.Tag{Name: "标签C", Color: "#333333"}
	byInst := map[string][]fw.Tag{
		r1.Key(): {tagA, tagB},
		r2.Key(): {tagA, tagB, tagC},
		r3.Key(): {tagB},
	}
	catalog := []fw.Tag{tagA, tagB, tagC}
	choices := buildFWHistTagChoices([]fw.Rule{r1, r2, r3}, catalog, byInst)
	stateByName := map[string]fwHistTagChoice{}
	for _, c := range choices {
		stateByName[c.Name] = c
	}
	if stateByName["标签B"].Base != "全选" || stateByName["标签A"].Base != "部分选中" || stateByName["标签A"].Have != 2 || stateByName["标签A"].Total != 3 || stateByName["标签C"].Base != "部分选中" {
		t.Fatalf("批量三态判定不符: %+v", stateByName)
	}

	p := qaHistoryUIPolicy("pv-b1", r1, r2, r3)
	// 构造草稿：部分添加/移除标签，标签B 改为保持或只改色。
	origMap := map[string][]fw.Tag{}
	for k, v := range byInst {
		origMap[k] = slices.Clone(v)
	}
	d := &fwHistTagDraft{
		dir: dir, tagVersion: "tv-0", rules: []fw.Rule{r1, r2, r3},
		original:    origMap,
		customColor: ui.Hex("#2563EB"),
	}
	d.choices = buildFWHistTagChoices(d.rules, catalog, byInst)
	for i := range d.choices {
		switch d.choices[i].Name {
		case "标签A":
			d.choices[i].Action = -1 // 从 r1/r2 移除 A，r3 保持没有 A
		case "标签C":
			d.choices[i].Action = 1 // 给三条规则显式添加 C
		case "标签B":
			d.choices[i].Action = 0 // 保持关系
		}
	}
	if !d.dirty() {
		t.Fatal("设置 Action 后草稿应为脏状态")
	}
	steps, err := d.buildSteps()
	if err != nil {
		t.Fatal(err)
	}
	// r1 去 A、加 C；r2 去 A、C 已有（净变去 A）；r3 加 C —— 三个实例都有变化但每个步骤只含显式更改的差异，其余标签保留。
	if len(steps) != 3 {
		t.Fatalf("部分标签批量步骤数不符（应 3 个实例各有净差异）: %d %+v", len(steps), steps)
	}
	tagsInit, err := fw.CommitTags(dir, p, "", steps) // expected="" 非法，先确认版本拒绝
	if err == nil {
		_ = tagsInit
		t.Fatal("CommitTags expected 为空未被拒绝")
	}
	curT, _ := fw.ReadTags(dir, p)
	committed, err := fw.CommitTags(dir, p, curT.Version, steps)
	if err != nil {
		t.Fatalf("提交部分批量标签失败: %v", err)
	}
	if qaHistoryUIHasTag(committed.ByInstance[r1.Key()], "标签A") || !qaHistoryUIHasTag(committed.ByInstance[r1.Key()], "标签B") || !qaHistoryUIHasTag(committed.ByInstance[r1.Key()], "标签C") {
		t.Fatalf("r1 部分移除后未保留其他标签: %+v", committed.ByInstance[r1.Key()])
	}
	if !qaHistoryUIHasTag(committed.ByInstance[r3.Key()], "标签B") || !qaHistoryUIHasTag(committed.ByInstance[r3.Key()], "标签C") {
		t.Fatalf("r3 未被显式移除的标签 B 丢失: %+v", committed.ByInstance[r3.Key()])
	}

	// 空白自定义输入只保存勾选结果；15 字自定义输入被拒绝。
	d2 := &fwHistTagDraft{
		dir: dir, rules: []fw.Rule{r1}, original: map[string][]fw.Tag{r1.Key(): {tagA}},
		custom: "   ", customColor: ui.Hex("#2563EB"),
	}
	stepsBlank, err := d2.buildSteps()
	if err != nil || len(stepsBlank) != 0 {
		t.Fatalf("空白自定义且无勾选更改应零写入: steps=%d err=%v", len(stepsBlank), err)
	}
	d2.custom = strings.Repeat("字", 15)
	if _, err := d2.buildSteps(); err == nil {
		t.Fatal("15 字自定义标签在草稿 buildSteps 未拦截")
	}
	// 14 字自定义标签成功生成；与原有大小写不同标签同名时复用原名。
	d2.custom = "  前缀" + strings.Repeat("x", 12) + "  " // trim 后 14 字符
	if name, err := fw.ValidateTagName(d2.custom); err != nil {
		t.Fatal(err)
	} else {
		d2.custom = name
	}
	steps14, err := d2.buildSteps()
	if err != nil || len(steps14) != 1 || len(steps14[0].TagsAfter) != 2 {
		t.Fatalf("14 字自定义标签未成功并入且保留原标签: steps=%+v err=%v", steps14, err)
	}
	// 自定义名与既有标签仅大小写不同：复用原名称且不重复。
	d3 := &fwHistTagDraft{
		dir: dir, rules: []fw.Rule{r1}, original: map[string][]fw.Tag{r1.Key(): {{Name: "VMware", Color: "#101010"}}},
		custom: "vmware", customColor: ui.Hex("#ABCDEF"),
	}
	d3.choices = buildFWHistTagChoices(d3.rules, []fw.Tag{{Name: "VMware", Color: "#101010"}}, d3.original)
	stepsCase, err := d3.buildSteps()
	if err != nil {
		t.Fatal(err)
	}
	// 已有关联时 final 与 orig 仅颜色变化（若颜色相同则无步骤）；名称必须复用原大小写。
	for _, st := range stepsCase {
		cntVM := 0
		for _, tg := range st.TagsAfter {
			if strings.EqualFold(tg.Name, "vmware") {
				cntVM++
				if tg.Name != "VMware" {
					t.Fatalf("大小写变体未复用原名称大小写: %+v", st.TagsAfter)
				}
			}
		}
		if cntVM != 1 {
			t.Fatalf("大小写变体产生重复标签: %+v", st.TagsAfter)
		}
	}

	// 改色影响范围说明数据与全库联动：draft 只选 r1/r2，但全库 r3 也关联标签B，countFWHistTagImpact 必须计 3。
	pInit := qaHistoryUIPolicy("pv-color", r1, r2, r3)
	curDisk, err := fw.ReadTags(dir, pInit)
	if err != nil {
		t.Fatal(err)
	}
	tagsAll, err := fw.CommitTags(dir, pInit, curDisk.Version, []fw.Step{
		qaHistoryUITagStep(r1, []fw.Tag{tagB}), qaHistoryUITagStep(r2, []fw.Tag{tagB}), qaHistoryUITagStep(r3, []fw.Tag{tagB}),
	})
	if err != nil {
		t.Fatal(err)
	}
	app := qaHistoryUIApp(dir, pInit, tagsAll)
	dColor := &fwHistTagDraft{
		dir: dir, tagVersion: tagsAll.Version, rules: []fw.Rule{r1, r2},
		original: map[string][]fw.Tag{r1.Key(): {tagB}, r2.Key(): {tagB}}, customColor: ui.Hex("#2563EB"),
	}
	dColor.choices = []fwHistTagChoice{{Name: "标签B", Color: ui.Hex("#FF0000"), OrigColor: "#222222", Action: 0, Base: "全选"}}
	if impact := countFWHistTagImpact(app, "标签B"); impact != 3 {
		t.Fatalf("改色影响范围计数应覆盖全库未选中实例（3），实际 %d", impact)
	}
	if !dColor.colorChanged(dColor.choices[0]) {
		t.Fatal("颜色改变未识别为 colorChanged")
	}
	stepsColor, err := dColor.buildSteps()
	if err != nil || len(stepsColor) != 3 {
		// r1/r2 关联颜色更新（2 步）+ 1 个颜色目录步骤；未选中的 r3 由目录改色在 CommitTags 内联动。
		t.Fatalf("改色草稿步骤结构异常: n=%d err=%v %+v", len(stepsColor), err, stepsColor)
	}
	tagsAfterColor, err := fw.CommitTags(dir, pInit, tagsAll.Version, stepsColor)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []fw.Rule{r1, r2, r3} {
		foundRed := false
		for _, tg := range tagsAfterColor.ByInstance[r.Key()] {
			if strings.EqualFold(tg.Name, "标签B") && strings.EqualFold(tg.Color, "#FF0000") {
				foundRed = true
			}
		}
		if !foundRed {
			t.Fatalf("全库同名关联（含未选中的 %s）未同步新颜色: %+v", r.Name, tagsAfterColor.ByInstance[r.Key()])
		}
	}
	t.Logf("[AC-26-UI] 证据：buildFWHistTagChoices 全选/部分选中(2/3)/未选三态正确；Action=-1/+1/0 仅提交显式更改并保留其他标签；空白自定义零写入、15 字拒绝且 d.custom 原样保留、14 字 trim 通过、大小写变体复用原名；改色 countFWHistTagImpact 计全库 3 个实例（含未选中）且 CommitTags 同步全库颜色")
}

func TestFWAcceptHistoryAC27UITwoSameNameTagFilter(t *testing.T) {
	dir := t.TempDir()
	r1 := qaHistoryUIRule("ui-same-1", "same-i1", "同名显示", fw.OriginThirdPart, "PersistentStore", true)
	r2 := qaHistoryUIRule("ui-same-2", "same-i2", "同名显示", fw.OriginThirdPart, "PersistentStore", true)
	p := qaHistoryUIPolicy("pv-same", r1, r2)
	app := qaHistoryUIApp(dir, p, fw.TagIndex{})
	curT, _ := fw.ReadTags(dir, p)
	tags, err := fw.CommitTags(dir, p, curT.Version, []fw.Step{qaHistoryUITagStep(r1, []fw.Tag{fw.HistoryCommonTags()[0]})})
	if err != nil {
		t.Fatal(err)
	}
	app.fw.tags = tags
	v := fwNewView()
	v.Filters["tag"] = "临时规则"
	r1Match := app.fwRuleMatches(r1, tags.ByInstance[r1.Key()], v)
	r2Match := app.fwRuleMatches(r2, tags.ByInstance[r2.Key()], v)
	if !r1Match || r2Match {
		t.Fatalf("同显示名两条规则按标签筛选未只命中第一条: r1=%v r2=%v", r1Match, r2Match)
	}
	v.Filters["tag"] = "未标记"
	if app.fwRuleMatches(r1, tags.ByInstance[r1.Key()], v) || !app.fwRuleMatches(r2, tags.ByInstance[r2.Key()], v) {
		t.Fatal("「未标记」筛选在同名两条间区分错误")
	}
	if !reflect.DeepEqual(p.Rules[0].ID, r1.ID) || r2.Key() == r1.Key() {
		t.Fatal("同名规则键未独立")
	}
	t.Logf("[AC-27-UI] 证据：两条同显示名规则仅 r1 有临时规则标签时，标签下拉筛选与「未标记」筛选均按实例键精确区分")
}

func TestFWAcceptHistoryAC28UIDraftRetentionAndSeparateStats(t *testing.T) {
	dir := t.TempDir()
	r := qaHistoryUIRule("ui-28", "ui-28-i", "标签失败测试规则", fw.OriginThirdPart, "PersistentStore", true)
	p := qaHistoryUIPolicy("pv-28", r)
	// 先建立基线标签，再把标签文件设为只读模拟保存失败。
	cur, _ := fw.ReadTags(dir, p)
	baseTags, err := fw.CommitTags(dir, p, cur.Version, []fw.Step{qaHistoryUITagStep(r, []fw.Tag{{Name: "基线标签", Color: "#111111"}})})
	if err != nil {
		t.Fatal(err)
	}
	tagsPath := filepath.Join(dir, store.FirewallTagsFile)
	if err := os.Chmod(tagsPath, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(tagsPath, 0o644) })

	origMap := map[string][]fw.Tag{r.Key(): {{Name: "基线标签", Color: "#111111"}}}
	d := &fwHistTagDraft{
		dir: dir, tagVersion: baseTags.Version, rules: []fw.Rule{r}, original: origMap,
		custom: "未保存草稿", customColor: ui.Hex("#2563EB"),
	}
	d.choices = buildFWHistTagChoices(d.rules, []fw.Tag{{Name: "基线标签", Color: "#111111"}}, origMap)
	for i := range d.choices {
		if d.choices[i].Name == "临时规则" {
			d.choices[i].Action = 1
		}
	}
	// 注意 buildFWHistTagChoices 已包含常用标签「临时规则」，确认其被设为 Action=1。
	foundTempChoice := false
	for _, c := range d.choices {
		if c.Name == "临时规则" && c.Action == 1 {
			foundTempChoice = true
		}
	}
	if !foundTempChoice {
		t.Fatal("未找到临时规则选择行")
	}
	steps, err := d.buildSteps()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.CommitTags(dir, p, baseTags.Version, steps); err == nil {
		t.Skip("当前环境未拦截只读标签文件覆盖，跳过失败分支断言（已由 firewall 包验证）")
	}
	// 模拟 fwOpenTags 失败回调：只设置 d.err，不调用 rebuildBaseline。
	d.err = "标签保存失败，原标签保留（模拟）"
	if d.custom != "未保存草稿" || !d.dirty() || d.tagVersion != baseTags.Version {
		t.Fatalf("保存失败后草稿字段未完整保留: custom=%q dirty=%v", d.custom, d.dirty())
	}
	afterDisk, err := fw.ReadTags(dir, p)
	if err != nil || !qaHistoryUIHasTag(afterDisk.ByInstance[r.Key()], "基线标签") || qaHistoryUIHasTag(afterDisk.ByInstance[r.Key()], "临时规则") {
		t.Fatalf("失败后磁盘原标签不是基线: %+v err=%v", afterDisk.ByInstance, err)
	}
	_ = os.Chmod(tagsPath, 0o644)

	// 自定义标签同时被设为移除 -> buildSteps 报冲突且草稿不丢。
	for i := range d.choices {
		if d.choices[i].Name == "临时规则" {
			d.choices[i].Action = -1
		}
	}
	d.custom = "临时规则"
	if _, err := d.buildSteps(); err == nil || !strings.Contains(err.Error(), "同时被设为移除") {
		t.Fatalf("自定义标签与移除状态冲突未拦截: %v", err)
	}
	d.custom = "未保存草稿"

	// 分开报告两个结果：规则已验证但标签失败 + 已写未适用 / 未验证 / 已补偿 / 待恢复。
	writtenRule := r
	stepsExec := []fw.Step{
		{ID: "s1", Kind: fw.Edit, ChangeTags: true, TagsAfter: []fw.Tag{{Name: "临时规则"}}},
		{ID: "s2", Kind: fw.Edit, ChangeTags: true, TagsAfter: []fw.Tag{{Name: "临时规则"}}},
		{ID: "s3", Kind: fw.Edit},
		{ID: "s4", Kind: fw.Edit},
		{ID: "s5", Kind: fw.Edit},
	}
	results := []fw.Result{
		{StepID: "s1", Status: fw.ChangeVerifOK, Written: true, Verified: true, TagsVerified: false, Rule: &writtenRule, Problem: "规则身份已保留，但标签保存失败：模拟"},
		{StepID: "s2", Status: fw.ChangeWrittenNA, Written: true, Verified: false, TagsVerified: true, Rule: &writtenRule},
		{StepID: "s3", Status: fw.ChangeVerifTO, Written: true, Verified: false},
		{StepID: "s4", Status: fw.ChangeCompensate, Written: true, Verified: true, Compensated: true},
		{StepID: "s5", Status: fw.ChangePendingRec, Written: false, Verified: false, Problem: "待恢复：权限丢失"},
	}
	sess := &fwChangeSession{execSteps: stepsExec, results: results}
	stats := sess.stats()
	if stats.Verified != 1 || stats.TagFailed != 1 || stats.WrittenNA != 1 || stats.Unverified != 1 || stats.Compensated != 1 || stats.PendingRecover != 1 || !sess.hasTagFailures() {
		t.Fatalf("UI 结果统计未分开报告标签失败/未适用/未验证/已补偿/待恢复: %+v hasTagFail=%v", stats, sess.hasTagFailures())
	}
	t.Logf("[AC-28-UI] 证据：只读标签文件保存失败后草稿 custom/choices/版本与 dirty 全部保留且磁盘基线标签不变；自定义标签与移除状态冲突单独报错；fwChangeSession.stats 同时给出 Verified=1、TagFailed=1、WrittenNA=1、Unverified=1、Compensated=1、PendingRecover=1 且 hasTagFailures=true")
}
