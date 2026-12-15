package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/configsvc"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/store"
)

// restorePreviewFixture 构造一条完整的配置历史记录和模拟网卡，供对比与确认测试使用。
func restorePreviewFixture(t *testing.T) (*App, string, *snapFake, *[]netcfg.Adapter, netcfg.Adapter) {
	t.Helper()
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	app := newTestApp(t)
	fakeClock(app, base)
	before := manualDNS(metricRead(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), 56, netcfg.No),
		"223.5.5.5", "114.114.114.114", "9.9.9.9")
	before.Gateways = []string{"192.168.1.1"}
	before.GatewayMetrics = map[string]int{"192.168.1.1": 0}
	after := manualDNS(metricRead(guided(guidEth, staticState("192.168.1.10", "223.5.5.5")), 56, netcfg.No), "223.5.5.5")
	after.Gateways = []string{"192.168.1.254"}
	after.GatewayMetrics = map[string]int{"192.168.1.254": 0}
	useAdapters(app, []netcfg.Adapter{after})
	app.adoptAdapter(after)
	id := recordSnapshot(t, app, before, after, model.ScopeEverything, "已验证")
	f := &snapFake{}
	live := []netcfg.Adapter{after}
	restored := []netcfg.Adapter{before}
	installFake(t, app, f, &live, &restored)
	return app, id, f, &live, after
}

func TestRestorePreviewShowsFieldsAndCancelDoesNotWrite(t *testing.T) {
	app, id, f, _, _ := restorePreviewFixture(t)
	app.Form.IP = "10.0.0.9" // 草稿影响提示
	app.openRestorePreview(id)
	if !app.restorePreviewOpen() || app.Snap.manualPreview == nil {
		t.Fatal("手动恢复预览没有打开")
	}
	st := app.Snap.manualPreview
	if st.ChangeCount != 4 {
		t.Fatalf("对比变更数 = %d，期望 4（地址、网关、备用 DNS、附加 DNS）", st.ChangeCount)
	}
	tt := ui.NewTester(app.SnapshotHistoryView, 1020, 620)
	tt.Frame()
	for _, label := range []string{
		previewLabel("地址模式", "Address mode"),
		previewLabel("IP 地址", "IP address"),
		previewLabel("子网掩码", "Subnet mask"),
		previewLabel("默认网关", "Default gateway"),
		previewLabel("DNS 模式", "DNS mode"),
		previewLabel("首选 DNS", "Primary DNS"),
		previewLabel("备用 DNS", "Secondary DNS"),
		previewLabel("附加 DNS", "Additional DNS"),
		previewLabel("接口跃点", "Interface metric"),
		previewLabel("只看变更", "Only changes"),
		previewLabel("恢复历史配置", "Restore saved configuration"),
	} {
		if !tt.HasText(label) {
			t.Errorf("对比框缺少 %q", label)
		}
	}
	if !tt.HasText("−") || !tt.HasText("+") {
		t.Error("对比框没有旧值减号和新值加号")
	}
	if !tt.HasText("应用配置") {
		t.Error("对比框没有显示快照来源")
	}
	if len(f.writes) != 0 || app.busyNow() {
		t.Fatalf("仅打开对比框就写了 %d 次", len(f.writes))
	}

	// 只看变更：切换后未变更字段隐藏，再切回全部显示。
	if err := tt.Click(previewLabel("只看变更", "Only changes")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !app.Snap.manualPreview.OnlyDiff {
		t.Fatal("只看变更未勾选")
	}
	if tt.HasText(previewLabel("接口跃点", "Interface metric")) {
		t.Error("只看变更后仍显示未变更的接口跃点")
	}
	if err := tt.Click(previewLabel("只看变更", "Only changes")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Snap.manualPreview.OnlyDiff || !tt.HasText(previewLabel("接口跃点", "Interface metric")) {
		t.Fatal("取消只看变更后未恢复全部字段")
	}

	// 取消：不写入，保留原记录与计划状态。
	if err := tt.Click(previewLabel("取消", "Cancel")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.restorePreviewOpen() || app.Snap.manualPreview != nil {
		t.Fatal("取消后预览仍打开")
	}
	if len(f.writes) != 0 {
		t.Fatalf("取消写了 %d 次", len(f.writes))
	}
	if !strings.Contains(app.statusText(), previewLabel("已取消", "Canceled")) {
		t.Errorf("取消状态 = %q", app.statusText())
	}
	if _, rec := app.recordOf(id); rec == nil || rec.Restore != nil {
		t.Errorf("取消改动了记录：%+v", rec)
	}

	// Esc 同样只取消，不写入。
	app.openRestorePreview(id)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if app.restorePreviewOpen() || len(f.writes) != 0 {
		t.Fatalf("Esc 取消后 preview=%v writes=%d", app.restorePreviewOpen(), len(f.writes))
	}
}

func TestRestorePreviewSecondConfirmMultipleFrames(t *testing.T) {
	app, id, f, _, _ := restorePreviewFixture(t)
	app.Form.IP = "10.0.0.9"
	app.openRestorePreview(id)
	if !app.restorePreviewOpen() {
		t.Fatal("手动恢复预览没有打开")
	}
	tt := ui.NewTester(app.SnapshotHistoryView, 1020, 620)
	tt.Frame()
	next := previewLabel("下一步：确认恢复", "Next: Confirm restore")
	for i := 0; i < 3; i++ {
		tt.Frame()
		if !app.restorePreviewOpen() || app.Snap.manualPreview.Stage != previewStageCompare {
			t.Fatalf("第 %d 帧对比框未保持", i)
		}
	}
	if err := tt.Click(next); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	st := app.Snap.manualPreview
	if st == nil || st.Stage != previewStageConfirm {
		t.Fatalf("未进入二次确认：%+v", st)
	}
	if !tt.HasText(previewLabel("确认恢复历史配置？", "Confirm restoring saved configuration?")) {
		t.Errorf("二次确认标题缺失：%v", tt.Texts())
	}
	if !tt.HasText(previewLabel("返回对比", "Back to comparison")) || !tt.HasText(previewLabel("确认恢复", "Confirm restore")) {
		t.Errorf("二次确认按钮缺失：%v", tt.Texts())
	}
	if st.DraftCount != 1 || !tt.HasText(previewLabel("未应用的草稿", "unapplied draft")) {
		t.Errorf("草稿影响未提示：count=%d texts=%v", st.DraftCount, tt.Texts())
	}
	for i := 0; i < 2; i++ {
		tt.Frame()
		if app.Snap.manualPreview == nil || app.Snap.manualPreview.Stage != previewStageConfirm || len(f.writes) != 0 {
			t.Fatalf("二次确认等待帧异常：writes=%d preview=%v", len(f.writes), app.Snap.manualPreview)
		}
	}

	// 返回对比不写入，且可再次进入确认。
	if err := tt.Click(previewLabel("返回对比", "Back to comparison")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Snap.manualPreview.Stage != previewStageCompare || !tt.HasText(next) || len(f.writes) != 0 {
		t.Fatalf("返回对比后状态异常：writes=%d texts=%v", len(f.writes), tt.Texts())
	}

	// 二次确认前取消不写入。
	if err := tt.Click(next); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(previewLabel("取消", "Cancel")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.restorePreviewOpen() || len(f.writes) != 0 {
		t.Fatalf("二次确认取消后 preview=%v writes=%d", app.restorePreviewOpen(), len(f.writes))
	}

	// 重新打开并最终确认：按计划先写跃点再写地址与 DNS，验证后关闭预览。
	app.openRestorePreview(id)
	tt.Frame()
	if err := tt.Click(next); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(previewLabel("确认恢复", "Confirm restore")); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, app)
	if len(f.writes) != 2 {
		t.Fatalf("确认后写入 %d 次，期望 2（先跃点，再地址与 DNS）", len(f.writes))
	}
	metricReq, addrReq := f.writes[0], f.writes[1]
	if metricReq.ResolveMetric() != model.ModeManual || metricReq.InterfaceMetric.Value != 56 ||
		metricReq.ResolveAddress() != model.ModeKeep || metricReq.ResolveDNS() != model.ModeKeep ||
		len(metricReq.IPv4) != 0 || len(metricReq.Masks) != 0 || len(metricReq.Gateways) != 0 || len(metricReq.DNS) != 0 {
		t.Errorf("第一步应为仅跃点写入：%+v", metricReq)
	}
	if addrReq.ResolveAddress() != model.ModeManual || len(addrReq.IPv4) != 1 || addrReq.IPv4[0] != "192.168.1.20" ||
		len(addrReq.Masks) != 1 || addrReq.Masks[0] != "255.255.255.0" ||
		addrReq.ResolveDNS() != model.ModeManual || len(addrReq.DNS) != 3 ||
		len(addrReq.Gateways) != 1 || addrReq.Gateways[0].Addr != "192.168.1.1" ||
		addrReq.ResolveMetric() != model.ModeKeep {
		t.Errorf("第二步应为地址与 DNS 写入：%+v", addrReq)
	}
	if app.restorePreviewOpen() {
		t.Fatal("确认后预览未关闭")
	}
	if !strings.HasPrefix(app.statusText(), "✓ 已恢复") {
		t.Errorf("恢复状态 = %q", app.statusText())
	}
}

func TestRestorePreviewRechecksAfterApproval(t *testing.T) {
	app, id, f, live, after := restorePreviewFixture(t)
	app.openRestorePreview(id)
	tt := ui.NewTester(app.SnapshotHistoryView, 1020, 620)
	tt.Frame()
	if err := tt.Click(previewLabel("下一步：确认恢复", "Next: Confirm restore")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// 对比打开后、批准前，网卡被外部改动：不能 force 跳过，必须拒绝写入并关闭旧对比。
	changed := after
	changed.IPv4 = []string{"192.168.1.99"}
	(*live)[0] = changed
	if err := tt.Click(previewLabel("确认恢复", "Confirm restore")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(f.writes) != 0 {
		t.Fatalf("批准后配置已变化却写入 %d 次", len(f.writes))
	}
	if app.restorePreviewOpen() {
		t.Fatal("变化后仍保留旧预览")
	}
	if !strings.Contains(app.statusText(), previewLabel("已变化", "changed")) {
		t.Errorf("变化提示 = %q", app.statusText())
	}
}

func TestRollbackPreviewDiffAndSecondConfirm(t *testing.T) {
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	app := &App{store: store.New(t.TempDir()), loaded: true, Snap: newSnapshotState(), snapshots: map[string]AdapterSnapshot{}}
	app.Snap.now = func() time.Time { return base }
	before := manualDNS(metricRead(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), 56, netcfg.No), "223.5.5.5")
	after := manualDNS(metricRead(guided(guidEth, staticState("192.168.1.10", "223.5.5.5")), 9, netcfg.No), "223.5.5.5")
	useAdapters(app, []netcfg.Adapter{after})
	f := &fakeSystem{}
	f.installWrite(t, app, after, before)
	app.snapshotAdapter(before)
	req := rollbackRequest(before.Name, stateOf(before))
	in := configsvc.Intent{
		Source: "回退快照", Adapter: after, Target: configsvc.FullTarget(req), Request: req, Write: configsvc.WriteFull,
		Profile: model.Profile{Name: "回退快照", Adapter: before.Name},
	}
	plan := configsvc.NewPlan(in, after)
	app.Apply.Pending = &pendingApply{Job: applyJob{plan: plan, overwriteForm: true, history: "快照回退"}, Open: true}
	tt := ui.NewTester(app.MainView, 1020, 620)
	tt.Frame()
	if !tt.HasText(previewLabel("回退上次配置", "Roll back the last change")) {
		t.Fatalf("回退对比标题缺失：%v", tt.Texts())
	}
	for _, label := range []string{
		previewLabel("IP 地址", "IP address"), previewLabel("接口跃点", "Interface metric"),
		previewLabel("只看变更", "Only changes"),
	} {
		if !tt.HasText(label) {
			t.Errorf("回退对比缺少 %q", label)
		}
	}
	if !tt.HasText("−") || !tt.HasText("+") {
		t.Error("回退对比缺少旧值减号或新值加号")
	}
	if len(f.writes) != 0 {
		t.Fatalf("回退对比打开时就写入：%d", len(f.writes))
	}
	next := previewLabel("下一步：确认回退", "Next: Confirm rollback")
	if err := tt.Click(next); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(previewLabel("确认回退上次配置？", "Confirm rollback of the last change?")) {
		t.Fatalf("回退二次确认标题缺失：%v", tt.Texts())
	}
	if !tt.HasText(previewLabel("返回对比", "Back to comparison")) || !tt.HasText(previewLabel("确认回退", "Confirm rollback")) {
		t.Fatalf("回退二次确认按钮缺失：%v", tt.Texts())
	}
	if len(f.writes) != 0 || app.Apply.Pending == nil {
		t.Fatalf("二次确认阶段提前写入：writes=%d pending=%v", len(f.writes), app.Apply.Pending)
	}
	if err := tt.Click(previewLabel("返回对比", "Back to comparison")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(next) || len(f.writes) != 0 {
		t.Fatalf("回退返回对比异常：writes=%d texts=%v", len(f.writes), tt.Texts())
	}
	if err := tt.Click(next); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(previewLabel("确认回退", "Confirm rollback")); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, app)
	if len(f.writes) != 1 || app.Apply.Pending != nil {
		t.Fatalf("最终确认写入 %d 次，pending=%v", len(f.writes), app.Apply.Pending)
	}
}

// TestRollbackPreviewBindsSnapshotAndStaysWithFrozenPlan 验证回退计划绑定快照副本：
// 发起后切到另一块网卡，预览与确认仍使用原网卡的快照和已冻结计划。
func TestRollbackPreviewBindsSnapshotAndStaysWithFrozenPlan(t *testing.T) {
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	app := newTestApp(t)
	fakeClock(app, base)
	beforeA := manualDNS(metricRead(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), 56, netcfg.No), "223.5.5.5")
	afterA := manualDNS(metricRead(guided(guidEth, staticState("192.168.1.10", "223.5.5.5")), 9, netcfg.No), "223.5.5.5")
	beforeB := manualDNS(metricRead(guided(guidWlan, staticState("10.0.0.20", "10.0.0.53")), 77, netcfg.No), "10.0.0.53")
	beforeB.Name = "WLAN"
	afterB := beforeB
	afterB.IPv4 = []string{"10.0.0.10"}
	useAdapters(app, []netcfg.Adapter{afterA, afterB})
	app.adapter = "以太网"
	idA := recordSnapshot(t, app, beforeA, afterA, model.ScopeEverything, "已验证")
	_ = recordSnapshot(t, app, beforeB, afterB, model.ScopeEverything, "已验证")

	f := &fakeSystem{}
	f.installWrite(t, app, afterA, beforeA)
	// 本例验证并存的两张网卡，不把 B 从执行后的系统读数中移除。
	readA := readbackList
	readbackList = func() ([]netcfg.Adapter, error) {
		list, err := readA()
		return append(list, afterB), err
	}
	var frozen applyJob
	app.Apply.confirm = func(j applyJob) { frozen = j }
	app.rollbackSnapshot()
	waitIdle(t, app)
	if frozen.plan.Identity.Name != "以太网" || frozen.rollback == nil || frozen.rollback.ID != idA {
		t.Fatalf("回退计划未绑定 A 的快照：identity=%+v rollback=%+v", frozen.plan.Identity, frozen.rollback)
	}
	pending := &pendingApply{Job: frozen, Open: true}
	app.Apply.Pending = pending
	app.Apply.confirm = nil
	app.adapter, app.adapterGUID = afterB.Name, afterB.GUID
	app.adoptAdapter(afterB)
	st := app.rollbackPreviewState(pending)
	if st.AdapterName != "以太网" || st.SnapID != idA || st.Record == nil || st.Record.ID != idA {
		t.Fatalf("预览取错了快照：name=%q snap=%q record=%v", st.AdapterName, st.SnapID, st.Record)
	}
	var ipRow *previewDiffRow
	for i := range st.Rows {
		if st.Rows[i].Key == "ip" {
			ipRow = &st.Rows[i]
		}
	}
	if ipRow == nil || ipRow.Before != "192.168.1.10" || ipRow.After != "192.168.1.20" {
		t.Fatalf("对比仍不是 A 的目标地址：%+v", ipRow)
	}
	pending.preview = st
	app.confirmRollbackPreview(st)
	waitIdle(t, app)
	if len(f.writes) != 1 || f.writes[0].Adapter != "以太网" || len(f.writes[0].IPv4) != 1 || f.writes[0].IPv4[0] != "192.168.1.20" {
		t.Fatalf("确认后写入的不是 A 的回退计划：%+v", f.writes)
	}
	if app.adapter != afterB.Name || app.Form.IP != afterB.CurrentIP() {
		t.Fatalf("回退 A 改写了 B 的表单：%s %s", app.adapter, app.Form.IP)
	}
	if !strings.HasPrefix(app.statusText(), "✓ 已回退") {
		t.Errorf("回退状态 = %q", app.statusText())
	}
}

// TestRollbackPlanVerifiesLiveIdentity 验证回退计划发起时仍用实时网卡核对快照身份，
// 同名但 GUID 已变化时不进入预览、不写入。
func TestRollbackPlanVerifiesLiveIdentity(t *testing.T) {
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	app := newTestApp(t)
	fakeClock(app, base)
	before := manualDNS(metricRead(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), 56, netcfg.No), "223.5.5.5")
	after := manualDNS(metricRead(guided(guidEth, staticState("192.168.1.10", "223.5.5.5")), 9, netcfg.No), "223.5.5.5")
	useAdapters(app, []netcfg.Adapter{after})
	app.adapter = "以太网"
	app.snapshotAdapter(before)
	wrong := previewCloneAdapter(after)
	wrong.GUID = "{00000000-0000-0000-0000-000000000000}"
	f := &fakeSystem{}
	f.install(t, app, wrong)
	confirmed := false
	app.Apply.confirm = func(j applyJob) { confirmed = true }
	app.rollbackSnapshot()
	waitIdle(t, app)
	if confirmed || len(f.writes) != 0 || !strings.Contains(app.statusText(), "身份已变化") {
		t.Fatalf("同名不同 GUID 未被拦下：confirmed=%v writes=%d status=%q", confirmed, len(f.writes), app.statusText())
	}
}

// TestManualRestoreConfirmReusesVerifiedRead 验证手动恢复确认不再二次读取网卡，
// 而是复用确认时已与快照核对过的 rec/live。
func TestManualRestoreConfirmReusesVerifiedRead(t *testing.T) {
	app, id, f, _, _ := restorePreviewFixture(t)
	app.openRestorePreview(id)
	if app.Snap.manualPreview == nil {
		t.Fatal("手动恢复预览没有打开")
	}
	app.Snap.manualPreview.Stage = previewStageConfirm
	baseRead := readbackList
	baseWrite := writeRequest
	var reads, readsAtFirstWrite int
	readsAtFirstWrite = -1
	readbackList = func() ([]netcfg.Adapter, error) {
		reads++
		return baseRead()
	}
	writeRequest = func(r netcfg.Request) ([]string, error) {
		if readsAtFirstWrite < 0 {
			readsAtFirstWrite = reads
		}
		return baseWrite(r)
	}
	t.Cleanup(func() {
		readbackList = baseRead
		writeRequest = baseWrite
	})
	app.confirmManualRestorePreview(app.Snap.manualPreview)
	waitIdle(t, app)
	if readsAtFirstWrite != 1 {
		t.Errorf("首次写入前读取网卡 %d 次，期望 1（复用确认时读到的 live）", readsAtFirstWrite)
	}
	if len(f.writes) == 0 {
		t.Fatal("确认恢复没有写入")
	}
	if app.restorePreviewOpen() || app.Snap.ConfirmID != "" {
		t.Errorf("恢复后状态异常：preview=%v confirmID=%q", app.Snap.manualPreview != nil, app.Snap.ConfirmID)
	}
}

// TestExternalRestoreGuardReusesReadAndKeepsProtection 验证旧外部修改确认路径
// 先过可写/忙碌守卫，核对外部变化后复用同次读到的 rec/live，不匹配时不写入。
func TestExternalRestoreGuardReusesReadAndKeepsProtection(t *testing.T) {
	app, id, f, live, after := restorePreviewFixture(t)
	changed := after
	changed.IPv4 = []string{"192.168.1.99"}
	(*live)[0] = changed
	_, rec := app.recordOf(id)
	plan, err := planRestore(rec, changed)
	if err != nil {
		t.Fatal(err)
	}
	why := changeLines(plan.external)
	if len(why) == 0 {
		t.Fatal("测试需要外部变化")
	}

	// 未预览的新变化：不写入，保留外部修改确认保护。
	app.approveExternalRestoreGuard(id, []string{"其他变化"})
	if len(f.writes) != 0 || app.Snap.ConfirmID != "" || !strings.Contains(app.statusText(), "已变化") {
		t.Fatalf("外部变化不匹配时仍继续：writes=%d confirm=%q status=%q", len(f.writes), app.Snap.ConfirmID, app.statusText())
	}
	app.Snap.manualPreview = nil

	// 只读/忙碌守卫：不得读取网卡或写入。
	baseRead := readbackList
	baseWrite := writeRequest
	var reads, readsAtFirstWrite int
	readsAtFirstWrite = -1
	readbackList = func() ([]netcfg.Adapter, error) {
		reads++
		return baseRead()
	}
	writeRequest = func(r netcfg.Request) ([]string, error) {
		if readsAtFirstWrite < 0 {
			readsAtFirstWrite = reads
		}
		return baseWrite(r)
	}
	t.Cleanup(func() {
		readbackList = baseRead
		writeRequest = baseWrite
	})
	app.mu.Lock()
	app.Loading = true
	app.mu.Unlock()
	before := reads
	app.approveExternalRestoreGuard(id, why)
	if reads != before || len(f.writes) != 0 || !strings.Contains(app.statusText(), "数据尚未加载完成") {
		t.Fatalf("加载中未拦下：reads=%d writes=%d status=%q", reads, len(f.writes), app.statusText())
	}
	app.mu.Lock()
	app.Loading = false
	app.busy = 1
	app.mu.Unlock()
	before = reads
	app.approveExternalRestoreGuard(id, why)
	if reads != before || len(f.writes) != 0 {
		t.Fatalf("忙碌时仍读取或写入：reads=%d writes=%d", reads, len(f.writes))
	}
	app.mu.Lock()
	app.busy = 0
	app.mu.Unlock()

	// 外部变化与确认框一致：复用同次读取执行强制恢复，不再二次复读。
	reads = 0
	f.writes = nil
	app.approveExternalRestoreGuard(id, why)
	waitIdle(t, app)
	if readsAtFirstWrite != 1 {
		t.Errorf("首次写入前读取网卡 %d 次，期望 1", readsAtFirstWrite)
	}
	if len(f.writes) != 2 || app.Snap.ConfirmID != "" {
		t.Errorf("外部变化确认后写入 %d 次，confirm=%q", len(f.writes), app.Snap.ConfirmID)
	}
}

// TestPreviewDiffPairedAddressesAndAutomaticLeases 验证地址掩码按配对比较，
// 两边同为自动获取时旧租约地址或 DNS 不同不标成可写变更。
func TestPreviewDiffPairedAddressesAndAutomaticLeases(t *testing.T) {
	live := autoDNS(metricRead(guided(guidEth, staticState("192.168.2.10", "192.168.2.53")), 0, netcfg.Yes), "192.168.2.53")
	live.DHCP = true
	live.Gateways = []string{"192.168.2.1"}
	live.GatewayMetrics = map[string]int{"192.168.2.1": 0}
	target := model.ConfigState{
		DHCP: true, IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"},
		Gateways:  []model.Gateway{{Addr: "192.168.1.1"}},
		DNSSource: model.DNSSourceAuto, DNS: []string{"192.168.1.53"},
		Metric: model.MetricRecord{Mode: model.MetricModeAuto},
	}
	rows := buildConfigDiffRows(live, target, model.ScopeEverything, true)
	if n := previewCountChanged(rows); n != 0 {
		var changed []string
		for _, r := range rows {
			if r.Changed {
				changed = append(changed, r.Key+":"+r.Before+"→"+r.After)
			}
		}
		t.Errorf("两边同为自动获取却标出 %d 项可写变更：%v", n, changed)
	}
	otherLease := previewCloneAdapter(live)
	otherLease.IPv4 = []string{"192.168.2.99"}
	otherLease.DNS = []string{"192.168.2.99"}
	otherLease.Gateways = []string{"192.168.2.254"}
	otherLease.GatewayMetrics = map[string]int{"192.168.2.254": 0}
	if previewLiveChanged(live, otherLease, model.ScopeEverything) {
		t.Error("同为 DHCP 自动获取时旧租约变化被判成配置变化")
	}

	prev := manualDNS(metricRead(guided(guidEth, staticState("192.168.1.10", "223.5.5.5")), 56, netcfg.No), "223.5.5.5")
	prev.IPv4 = []string{"192.168.1.10", "192.168.1.20"}
	prev.Masks = []string{"255.255.255.0", "255.255.0.0"}
	next := previewCloneAdapter(prev)
	next.Masks = []string{"255.255.0.0", "255.255.255.0"}
	if !previewLiveChanged(prev, next, model.ScopeAddresses) {
		t.Error("IP 与掩码集合相同但配对错位，未判成地址变化")
	}
	rows = buildConfigDiffRows(prev, stateOf(next), model.ScopeAddresses, false)
	if !rows[1].Changed || rows[1].Key != "ip" || !rows[2].Changed || rows[2].Key != "mask" {
		t.Errorf("配对错位未同时标出地址与掩码变更：%+v", rows)
	}
}

// TestPreviewCompactRowEstimate 验证窄屏行高估算按 24 + 行数*13 + 行间距，而非整项乘以 13。
func TestPreviewCompactRowEstimate(t *testing.T) {
	if got := previewCompactRowEstimate(2); got != 64 {
		t.Errorf("两行窄屏行高 = %v，期望 64", got)
	}
	if got := previewCompactRowEstimate(3); got != previewCompactRowEstimate(2)+13 {
		t.Errorf("增加一行应增加 13，得到 %v", got)
	}
}
