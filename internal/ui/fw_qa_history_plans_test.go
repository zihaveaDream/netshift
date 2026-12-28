package ui

import (
	"slices"
	"strings"
	"testing"
	"time"

	fw "netshift/internal/firewall"
)

func TestFWAcceptHistoryAC39UIHistoryFilterAndStats(t *testing.T) {
	rw1 := qaHistoryUIRule("hs-r1", "hs-i1", "备份内可写一", fw.OriginThirdPart, "PersistentStore", true)
	rw2 := qaHistoryUIRule("hs-r2", "hs-i2", "备份内可写二", fw.OriginWindows, "PersistentStore", true)
	ro1 := qaHistoryUIRule("hs-g1", "hs-gi1", "备份内只读组策略", fw.OriginGPO, "GPOStore", false)
	sManual := fw.Snapshot{
		ID: "snap-manual-1", Name: "Full-BACKUP-特殊名", Kind: fw.Manual, Device: qaHistoryUIDevice,
		At: time.Now().Add(-time.Hour), Rules: []fw.Rule{rw1, rw2, ro1},
		Tags: fw.TagIndex{
			Tags:       []fw.Tag{{Name: "标签甲"}, {Name: "标签乙"}},
			ByInstance: map[string][]fw.Tag{rw1.Key(): {{Name: "标签甲"}}, rw2.Key(): {{Name: "标签乙"}}},
		},
		Complete: true, Finished: true, Status: "完整备份",
	}
	recoverable, readOnly, tagAssoc := fwHistRuleStats(sManual)
	if recoverable != 2 || readOnly != 1 || tagAssoc != 2 {
		t.Fatalf("历史行统计可恢复/只读参考/标签实例数不符: %d %d %d", recoverable, readOnly, tagAssoc)
	}
	if fwHistCanUndo(sManual) {
		t.Fatal("手动备份不应提供逐次撤销")
	}
	now := time.Now()
	sRecentChange := fw.Snapshot{
		ID: "snap-chg-2", Name: "端口变更记录", Kind: fw.Change, At: now.Add(-2 * time.Hour),
		Steps: []fw.Step{{ID: "c1", Kind: fw.Edit}}, Results: []fw.Result{{StepID: "c1", Status: fw.ChangeVerifOK, Written: true, Verified: true}},
		Finished: true, Complete: true, Status: "已完成",
	}
	sOldLabel := fw.Snapshot{
		ID: "snap-lbl-3", Name: "十天前标签记录", Kind: fw.Labels, At: now.Add(-10 * 24 * time.Hour),
		Finished: false, Complete: false, Missing: []string{"某来源"}, Status: "中断",
	}
	all := []fw.Snapshot{sRecentChange, sManual, sOldLabel}
	v := fwNewView()
	v.Query = "full-backup" // 大小写不敏感搜索名称
	got := fwHistFiltered(v, all)
	if len(got) != 1 || got[0].ID != sManual.ID {
		t.Fatalf("历史名称关键词大小写筛选失败: %+v", got)
	}
	v.Query = ""
	v.Filters[fwHistTypeKey] = "手动备份"
	if got := fwHistFiltered(v, all); len(got) != 1 || got[0].Kind != fw.Manual {
		t.Fatalf("手动备份类型筛选失败: %+v", got)
	}
	v.Filters[fwHistTypeKey] = "自动记录"
	if got := fwHistFiltered(v, all); len(got) != 2 {
		t.Fatalf("自动记录类型筛选失败: %+v", got)
	}
	v.Filters[fwHistTypeKey] = "全部类型"
	v.Filters[fwHistKindKey] = "标签"
	if got := fwHistFiltered(v, all); len(got) != 1 || got[0].Kind != fw.Labels {
		t.Fatalf("操作类型「标签」筛选失败: %+v", got)
	}
	v.Filters[fwHistKindKey] = "全部操作"
	v.Filters[fwHistRangeKey] = "最近 24 小时"
	if got := fwHistFiltered(v, all); len(got) != 2 {
		t.Fatalf("最近 24 小时筛选失败: %+v", got)
	}
	v.Filters[fwHistRangeKey] = "最近 7 天"
	if got := fwHistFiltered(v, all); len(got) != 2 {
		t.Fatalf("最近 7 天筛选失败（10 天前应排除）: %+v", got)
	}
	v.Filters[fwHistRangeKey] = "全部时间"
	v.Filters[fwHistStatusKey] = "未完成"
	if got := fwHistFiltered(v, all); len(got) != 1 || got[0].ID != sOldLabel.ID {
		t.Fatalf("「未完成」结果筛选失败: %+v", got)
	}
	v.Filters[fwHistStatusKey] = "范围不完整"
	if got := fwHistFiltered(v, all); len(got) != 1 || got[0].ID != sOldLabel.ID {
		t.Fatalf("「范围不完整」筛选失败: %+v", got)
	}
	// 已验证变更支持撤销；标记 UndoneBy 后不再可撤销。
	if !fwHistCanUndo(sRecentChange) {
		t.Fatal("有已验证结果的变更记录应可撤销")
	}
	sUndone := sRecentChange
	sUndone.UndoneBy = "undo-snap-1"
	if fwHistCanUndo(sUndone) || !fwHistStatusMatch("已撤销", sUndone) {
		t.Fatal("已撤销记录状态或可撤销标记不正确")
	}
	t.Logf("[AC-39-UI] 证据：fwHistRuleStats 可恢复=2/只读=1/标签实例=2；fwHistFiltered 名称不区分大小写、手动/自动类型、标签操作、24h/7d 时间范围排除 10 天前记录、状态筛选均准确；手动备份不可逐次撤销且 UndoneBy 后隐藏撤销")
}

func TestFWAcceptHistoryAC40UIPlanDraftGroupToggle(t *testing.T) {
	rA0 := qaHistoryUIRule("ug-a", "ug-ai", "依赖成员A", fw.OriginThirdPart, "PersistentStore", true)
	rB0 := qaHistoryUIRule("ug-b", "ug-bi", "依赖成员B", fw.OriginThirdPart, "PersistentStore", true)
	rC0 := qaHistoryUIRule("ug-c", "ug-ci", "独立成员C", fw.OriginThirdPart, "PersistentStore", true)
	rA1 := rA0
	rA1.LocalPort = "3001"
	rB1 := rB0
	rB1.LocalPort = "3002"
	rC1 := rC0
	rC1.LocalPort = "3003"
	pCur := qaHistoryUIPolicy("pv-undo-ui", rA1, rB1, rC1)
	tagsCur := fw.TagIndex{ByInstance: map[string][]fw.Tag{}}
	snap := fw.Snapshot{
		ID: "snap-undo-grp", Device: qaHistoryUIDevice, Name: "成组编辑记录", Kind: fw.Change,
		Steps: []fw.Step{
			{ID: "g-a", Group: "grp-ab", Kind: fw.Edit, Before: &rA0, After: &rA1},
			{ID: "g-b", Group: "grp-ab", Kind: fw.Edit, Before: &rB0, After: &rB1},
			{ID: "s-c", Kind: fw.Edit, Before: &rC0, After: &rC1},
		},
		Results: []fw.Result{
			{StepID: "g-a", Status: fw.ChangeVerifOK, Written: true, Verified: true},
			{StepID: "g-b", Status: fw.ChangeVerifOK, Written: true, Verified: true},
			{StepID: "s-c", Status: fw.ChangeVerifOK, Written: true, Verified: true},
		},
		Finished: true, Complete: true,
	}
	d := &fwHistPlanDraft{
		snap: snap, mode: "undo",
		selected: map[string]bool{}, confirmed: map[string]bool{},
		mappings: map[string]string{}, conflicts: map[string]string{},
	}
	d.compute(pCur, tagsCur)
	if d.err != "" || len(d.plan.Items) != 3 {
		t.Fatalf("撤销草稿 compute 失败: err=%s items=%d", d.err, len(d.plan.Items))
	}
	// 默认全部 Ready 可勾选时，先全取消再单独勾选组内一项 -> toggleItem 应同步选中整组。
	for _, it := range d.plan.Items {
		d.selected[it.Key] = false
	}
	d.compute(pCur, tagsCur)
	d.toggleItem(d.plan.Items[0], true)
	d.compute(pCur, tagsCur)
	if !d.touched {
		t.Fatal("toggleItem 后 touched 未置位")
	}
	groupSelected, groupTotal := 0, 0
	for _, it := range d.plan.Items {
		if it.Group == "grp-ab" {
			groupTotal++
			if it.Selected {
				groupSelected++
			}
		}
	}
	if groupSelected != groupTotal || groupTotal != 2 {
		t.Fatalf("toggleItem 未同步整组选中: %d/%d", groupSelected, groupTotal)
	}
	req, err := d.plan.Request()
	if err != nil || len(req.Steps) != 2 {
		t.Fatalf("整组撤销 Request 失败: err=%v steps=%d", err, len(req.Steps))
	}
	for _, st := range req.Steps {
		if !strings.HasPrefix(st.Group, snap.ID+":grp-ab") {
			t.Fatalf("Request 组名未带原记录前缀: %s", st.Group)
		}
	}
	// 取消整组并单独勾选独立项 C。
	d.toggleItem(d.plan.Items[0], false)
	d.toggleItem(d.plan.Items[2], true)
	d.compute(pCur, tagsCur)
	reqOnlyC, err := d.plan.Request()
	if err != nil || len(reqOnlyC.Steps) != 1 || reqOnlyC.Steps[0].After.LocalPort != "3009" {
		t.Fatalf("取消依赖组后 Request 未只保留独立项 C: err=%v steps=%+v", err, reqOnlyC.Steps)
	}
	t.Logf("[AC-40-UI] 证据：fwHistPlanDraft compute 渲染撤销计划，toggleItem 同步依赖组整选/整取消，Request() 只输出选定整组（带 ParentID 前缀）或独立项")
}

func TestFWAcceptHistoryAC41UIPlanDraftRestoreAndConflictChoices(t *testing.T) {
	for _, code := range []string{"", fw.HistoryChoiceKeepCurrent, fw.HistoryChoiceApplyTarget} {
		for _, targetLabel := range []string{"恢复操作前值", "应用快照值"} {
			lbl := fwHistChoiceLabel(code, targetLabel)
			if got := fwHistChoiceCode(lbl, targetLabel); got != code {
				t.Fatalf("冲突选项 label/code 往返不一致: code=%q lbl=%q got=%q", code, lbl, got)
			}
		}
	}
	itSupport := fw.HistoryPlanItem{AllowRebuild: false, Candidates: []fw.Rule{{}}, Action: fw.Edit}
	if !mappingFWHistSupported(itSupport, "restore") {
		t.Fatal("有候选的恢复项应支持映射选择")
	}
	if !mappingFWHistSupported(fw.HistoryPlanItem{MappedKey: "some-key"}, "undo") {
		t.Fatal("已映射的撤销项应支持映射选择")
	}

	// 通过真实 BuildRestorePlan + fwHistPlanDraft 验证 OnlyTags 切换与冲突勾选门控。
	savedR := qaHistoryUIRule("ui-m-r", "ui-m-i1", "待映射恢复规则", fw.OriginThirdPart, "PersistentStore", true)
	savedR.Interfaces = []string{fw.Any}
	candRule := qaHistoryUIRule("ui-m-cand", "ui-m-cand-i", "待映射恢复规则", fw.OriginThirdPart, "PersistentStore", true)
	candRule.Interfaces = []string{fw.Any}
	candRule.LocalPort = "9999"
	snap := fw.Snapshot{
		ID: "snap-ui41", Device: qaHistoryUIDevice, Name: "UI 恢复映射", Kind: fw.Manual, Schema: fw.SnapshotSchema,
		At: time.Now(), Rules: []fw.Rule{savedR}, Complete: true, Finished: true,
		Tags: fw.TagIndex{ByInstance: map[string][]fw.Tag{savedR.Key(): {fw.HistoryCommonTags()[0]}}},
	}
	pCur := qaHistoryUIPolicy("pv-ui41", candRule)
	tagsCur := fw.TagIndex{Version: "tv-ui41", ByInstance: map[string][]fw.Tag{}}
	d := &fwHistPlanDraft{
		snap: snap, mode: "restore", selected: map[string]bool{}, confirmed: map[string]bool{},
		mappings: map[string]string{}, conflicts: map[string]string{}, onlyTags: true,
	}
	itemKey := "rule:" + savedR.Key()
	findItem := func() fw.HistoryPlanItem {
		for _, it := range d.plan.Items {
			if it.Key == itemKey {
				return it
			}
		}
		return fw.HistoryPlanItem{}
	}
	d.compute(pCur, tagsCur)
	if it := findItem(); it.Status != fw.HistoryPlanConflict || it.Selected || it.Key == "" {
		t.Fatalf("同名候选未映射时应为未勾选冲突: %+v", it)
	}
	// 即使强制 Selected 写入 d.selected，Request 仍因冲突拒绝。
	d.selected[itemKey] = true
	d.compute(pCur, tagsCur)
	if _, err := d.plan.Request(); err == nil {
		t.Fatal("UI 草稿强制勾选冲突项后 Request 未拒绝")
	}
	// 用户取消冲突项后映射到核实候选：toggleItem 与 OnlyTags 共同生效。
	d.toggleItem(findItem(), false)
	d.mappings[itemKey] = candRule.Key()
	d.selected[itemKey] = true // 与 UI 选择映射时自动勾选该项一致
	d.compute(pCur, tagsCur)
	if it := findItem(); it.Status != fw.HistoryPlanReady || it.Action != fw.Labels || !it.Selected {
		t.Fatalf("映射核实候选 + OnlyTags 后草稿项未变为 Labels 就绪: %+v", it)
	}
	req, err := d.plan.Request()
	if err != nil || len(req.Steps) != 1 || req.Steps[0].Kind != fw.Labels {
		t.Fatalf("UI 恢复草稿 Request 未产出纯标签步骤: err=%v steps=%+v", err, req.Steps)
	}
	// 切到非 OnlyTags 时若候选系统字段与快照不同，列出字段差异供核对。
	d.onlyTags = false
	d.compute(pCur, tagsCur)
	if len(findItem().Fields) == 0 {
		t.Fatal("非 OnlyTags 模式应列出规则字段差异供核对")
	}
	t.Logf("[AC-41-UI] 证据：冲突选项 label/code 往返一致；mappingFWHistSupported 分支正确；fwHistPlanDraft 同名候选未映射时默认不勾选且强勾 Request 拒绝，映射核实候选+OnlyTags 后仅产出 Labels 步骤，关闭 OnlyTags 后展示系统字段差异")
}

func TestFWAcceptHistoryAC42UIUnfinishedPromptAndFailureStatus(t *testing.T) {
	dir := t.TempDir()
	app := qaHistoryUIApp(dir, fw.Policy{}, fw.TagIndex{})
	sUnfin := fw.Snapshot{
		ID: "unfin-restore-1", Name: "中断恢复", Kind: fw.Restore, Finished: false, Complete: true,
		Status: "执行中", Steps: make([]fw.Step, 3), Results: make([]fw.Result, 1),
	}
	sPartialFail := fw.Snapshot{
		ID: "fin-partial-2", Name: "部分失败恢复", Kind: fw.Restore, Finished: true, Complete: true,
		Status:  "部分完成（含待恢复项 1）",
		Results: []fw.Result{{StepID: "p1", Status: fw.ChangePendingRec, Problem: "权限丢失待恢复"}, {StepID: "p2", Status: fw.ChangeVerifTO}},
	}
	if !fwHistStatusMatch("未完成", sUnfin) || fwHistStatusMatch("处理成功", sUnfin) {
		t.Fatal("未完成记录状态匹配错误")
	}
	if !fwHistStatusMatch("部分或失败", sPartialFail) || !fwHistHasFailure(sPartialFail) {
		t.Fatal("部分失败/待恢复记录未被识别为失败或异常")
	}
	if fwHistHasFailure(sUnfin) || fwHistStatusMatch("部分或失败", sUnfin) {
		t.Fatal("干净进行中的未完成记录不应被误报为部分或失败")
	}
	timeoutSnap := fw.Snapshot{Finished: true, Results: []fw.Result{{Status: fw.ChangeVerifTO}}}
	if !fwHistHasFailure(timeoutSnap) {
		t.Fatal("验证超时结果未计入异常显示")
	}
	app.fwHistPromptUnfinished(nil)
	if len(app.fw.dialogs) != 0 {
		t.Fatal("空未完成列表不应弹窗")
	}
	app.fwHistPromptUnfinished([]fw.Snapshot{sUnfin, sUnfin})
	top := app.fwTop()
	if top == nil || top.Title != "存在未完成的历史记录" || len(app.fw.dialogs) != 1 {
		t.Fatalf("进入历史未完成提示弹窗未生成: top=%+v", top)
	}
	if app.fw.writing || app.fwTop().Locked != nil && app.fwTop().Locked() {
		t.Fatal("未完成提示不应触发写入或锁定对话框")
	}
	if len(app.fw.policy.Rules) != 0 || len(app.fw.tags.ByInstance) != 0 {
		t.Fatal("提示未完成记录时改动了策略或标签缓存")
	}
	t.Logf("[AC-42-UI] 证据：fwHistStatusMatch「未完成/部分或失败」与 fwHistHasFailure（待恢复/超时未验证识别为异常、普通中断未完成不误标失败）正确；fwHistPromptUnfinished 非空列表弹出「存在未完成的历史记录」且零自动写入")
}

func TestFWAcceptHistoryAC48UIEvidenceDraftFormAndReload(t *testing.T) {
	dir := t.TempDir()
	p := qaHistoryUIPolicy("pv-ev", qaHistoryUIRule("ev-r", "ev-i", "证据规则", fw.OriginThirdPart, "PersistentStore", true))
	app := qaHistoryUIApp(dir, p, fw.TagIndex{})

	for _, label := range fwEvidenceSourceLabels {
		code := fwEvidenceCode(label)
		if code == "" || fwEvidenceLabelForCode("x", code) != label {
			t.Fatalf("来源类型标签与代码映射不一致: %s %s", label, code)
		}
	}
	for _, label := range append(slices.Clone(fwEvidenceMethodLabels), fwEvidenceOutcomeLabels...) {
		code := fwEvidenceCode(label)
		if code == "" || fwEvidenceLabelForCode("x", code) != label {
			t.Fatalf("方式/结果标签与代码映射不一致: %s %s", label, code)
		}
	}

	d := &fwEvidenceDraft{
		dir: dir, scopeID: "tcp:3009",
		sourceKindLabel: "本机回环", sourceAddr: "127.0.0.1", sourceLabel: "本机自连",
		targetAddr: "127.0.0.1", protocol: fw.TCP, portText: "3009",
		methodLabel: "新连接", outcomeLabel: "成功", successResponse: "收到服务端确认", atText: "2026-12-24 11:30:00",
	}
	d.baseline = d.fingerprint()
	d.reload(dir)
	if d.loadErr != "" {
		t.Fatal(d.loadErr)
	}
	if d.dirty() {
		t.Fatal("刚初始化基线时草稿不应为脏")
	}
	rec, err := d.recordFromForm(app)
	if err != nil || rec.Reason != "新连接访问成功" || rec.SourceKind != fw.HistoryAccessSourceLoopback || rec.AppResponse != d.successResponse {
		t.Fatalf("UI 表单生成合法回环记录失败: %+v err=%v", rec, err)
	}
	committed, err := fw.CommitAccessRecord(dir, d.index.Version, rec, d.localAddrs(app))
	if err != nil {
		t.Fatalf("录入访问记录失败: %v", err)
	}
	d.index = committed
	d.reload(dir)
	if d.loadErr != "" || len(d.index.Records) != 1 || d.index.Records[0].ID == "" || d.index.Records[0].SourceAddr != rec.SourceAddr || !d.index.Records[0].At.Equal(rec.At) {
		t.Fatalf("UI reload 从磁盘重读访问记录失败: err=%s n=%d", d.loadErr, len(d.index.Records))
	}

	// 非法端口/时间/冒充外部来源报错且表单草稿保留。
	d.portText = "70000"
	if _, err := d.recordFromForm(app); err == nil || d.portText != "70000" {
		t.Fatalf("越界端口未报错或未保留草稿: err=%v port=%q", err, d.portText)
	}
	if !d.dirty() {
		t.Fatal("修改表单后 dirty 应为 true")
	}
	d.portText = "3009"
	d.atText = "不是时间"
	if _, err := d.recordFromForm(app); err == nil {
		t.Fatal("非法时间格式未报错")
	}
	d.atText = "2026-12-24 11:35:00"
	d.sourceKindLabel = "外部客户端"
	d.sourceAddr = "192.168.2.1" // 本机网卡 IP 冒充外部客户端
	if _, err := d.recordFromForm(app); err == nil {
		t.Fatal("本机接口 IP 冒充外部客户端未报错")
	}
	if d.sourceKindLabel != "外部客户端" || d.sourceAddr != "192.168.2.1" {
		t.Fatal("校验失败后表单输入被改写")
	}

	// 无阻止事件时界面表单生成的超时记录固定为「访问失败，原因未知」。
	d2 := &fwEvidenceDraft{
		dir: dir, scopeID: "tcp:3009", sourceKindLabel: "本机回环", sourceAddr: "127.0.0.1",
		targetAddr: "127.0.0.1", protocol: fw.TCP, portText: "3009", methodLabel: "新连接", outcomeLabel: "超时",
		atText: "2026-12-24 11:40:00", listening: "已监听", blockEvents: "未检查",
	}
	rec2, err := d2.recordFromForm(app)
	if err != nil || rec2.Reason != "访问失败，原因未知" {
		t.Fatalf("部分证据超时未固定为原因未知: %+v err=%v", rec2, err)
	}
	t.Logf("[AC-48-UI] 证据：fwEvidenceCode/fwEvidenceLabelForCode 全量标签代码互逆；recordFromForm 合法回环生成「新连接访问成功」、reload 从磁盘回读一致；70000 端口/坏时间/本机 IP 冒充外部均拒绝且表单输入原样保留；无阻止事件时表单生成「访问失败，原因未知」")
}
