package ui

import (
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"netshift/internal/configsvc"
	"netshift/internal/hostsys"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/netdiag"
)

// formPlanForTest freezes the form's request with the conflict pre-check
// policy, as applyNow does.
func (a *App) formPlanForTest(req netcfg.Request, profile model.Profile) configsvc.Plan {
	in := a.formIntent(req, profile, true)
	return configsvc.NewPlan(in, in.Adapter)
}

// blockingWrite is a write seam that blocks until released, so a test can
// start a second apply while the first is still writing.
type blockingWrite struct {
	mu      sync.Mutex
	started []netcfg.Request
	release chan struct{}
	once    sync.Once
}

func (b *blockingWrite) install(t *testing.T) {
	t.Helper()
	old := writeRequest
	b.release = make(chan struct{})
	writeRequest = func(r netcfg.Request) ([]string, error) {
		b.mu.Lock()
		b.started = append(b.started, r)
		b.mu.Unlock()
		<-b.release
		return nil, nil
	}
	t.Cleanup(func() {
		writeRequest = old
		b.once.Do(func() { close(b.release) })
	})
}

func (b *blockingWrite) count() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.started)
}

func (b *blockingWrite) unblock() { b.once.Do(func() { close(b.release) }) }

// TestTrayApplyWhileWritingIsRefused is the old-behaviour evidence for the
// missing serialization: a profile applied from the tray while the same
// adapter is still being written must not start a second write.
func TestTrayApplyWhileWritingIsRefused(t *testing.T) {
	app := newTestApp(t)
	old := staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, nil, nil)
	useAdapters(app, []netcfg.Adapter{old})
	app.profiles = []model.Profile{{Name: "办公室", Adapter: "以太网", IPv4: []string{"192.168.1.10"},
		Masks: []string{"255.255.255.0"}, DNS: []string{"223.5.5.5"}}}
	oldLimit, oldEvery := staticPollLimit, staticPollEvery
	staticPollLimit, staticPollEvery = 150*time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() { staticPollLimit, staticPollEvery = oldLimit, oldEvery })
	// The read-back is scripted (the plan reads live before writing); the
	// write blocks until released.
	oldList := readbackList
	readbackList = func() ([]netcfg.Adapter, error) { return []netcfg.Adapter{old}, nil }
	t.Cleanup(func() { readbackList = oldList })
	bw := &blockingWrite{}
	bw.install(t)

	app.applyProfile(app.profiles[0])
	waitStarted(t, bw, 1)
	// The tray's click while the first write is still running.
	app.applyProfile(app.profiles[0])
	time.Sleep(20 * time.Millisecond)
	if got := bw.count(); got != 1 {
		t.Errorf("writes started = %d, want 1 (the second apply must be refused while the adapter is busy)", got)
	}
	bw.unblock()
	waitIdle(t, app)
}

// TestReapplyingASatisfiedConfigWritesNothing is the old-behaviour evidence
// for the missing skip: applying a profile the adapter already holds must
// not run a single command.
func TestReapplyingASatisfiedConfigWritesNothing(t *testing.T) {
	app := newTestApp(t)
	useAdapters(app, []netcfg.Adapter{appliedEth()})
	app.profiles = []model.Profile{{Name: "办公室", Adapter: "以太网", IPv4: []string{"192.168.1.10"},
		Masks: []string{"255.255.255.0"}, Gateways: []model.Gateway{{Addr: "192.168.1.1"}}, DNS: []string{"223.5.5.5", "114.114.114.114"}}}
	f := &fakeSystem{}
	f.install(t, app, appliedEth())

	app.applyProfile(app.profiles[0])
	waitIdle(t, app)
	if len(f.writes) != 0 {
		t.Errorf("writes = %d, want none for an already satisfied config", len(f.writes))
	}
	if got := app.statusText(); !strings.Contains(got, "已符合目标") {
		t.Errorf("status = %q", got)
	}
	if _, err := os.Stat(app.store.LogPath()); err == nil {
		t.Error("a skipped apply wrote a log entry")
	}
	if app.profiles[0].Usage != 0 {
		t.Errorf("a skipped apply counted as used: %d", app.profiles[0].Usage)
	}
}

// waitStarted waits until n writes have begun.
func waitStarted(t *testing.T, b *blockingWrite, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for b.count() < n {
		if time.Now().After(deadline) {
			t.Fatalf("writes started = %d, want %d", b.count(), n)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// fastWaits shortens every wait timing for a test.
func fastWaits(t *testing.T) {
	t.Helper()
	oldDelay, oldEvery, oldLimit, oldSEvery, oldTimeout := dhcpSampleDelay, syncPollEvery, staticPollLimit, staticPollEvery, syncPollTimeout
	dhcpSampleDelay, syncPollEvery, staticPollLimit, staticPollEvery, syncPollTimeout = 5*time.Millisecond, 5*time.Millisecond, 150*time.Millisecond, 5*time.Millisecond, 400*time.Millisecond
	t.Cleanup(func() {
		dhcpSampleDelay, syncPollEvery, staticPollLimit, staticPollEvery, syncPollTimeout = oldDelay, oldEvery, oldLimit, oldSEvery, oldTimeout
	})
}

// TestEveryEntrySubmitsTheSamePlan checks that the form, a profile, the DHCP
// restore, the advanced page with a metric, each advanced page and the
// rollback all go through submitPlan with the plan that matches their
// write: the kind, the verification scope, the identity, the log's profile
// and the DHCP history's reason.
func TestEveryEntrySubmitsTheSamePlan(t *testing.T) {
	old := staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, []string{"192.168.1.254"}, []string{"114.114.114.114", "223.5.5.5"})
	old.GUID = "NIC-1"
	newApp := func(t *testing.T) *App {
		t.Helper()
		app := newTestApp(t)
		useAdapters(app, []netcfg.Adapter{old})
		app.host = hostsys.Info{Name: "PC", Workgroup: "WG"}
		// The live read every submit does sees the same old state.
		f := &fakeSystem{}
		f.install(t, app, old)
		return app
	}
	var got []applyJob
	capture := func(t *testing.T, app *App) {
		t.Helper()
		app.Apply.confirm = func(j applyJob) { got = append(got, j) }
	}

	// The form: full write, conflict pre-check policy, no use count.
	app := newApp(t)
	capture(t, app)
	app.Form = Form{Mode: 1, IP: "192.168.1.10", Mask: "255.255.255.0", Gateway: "192.168.1.1", DNS1: "223.5.5.5", DNS2: "114.114.114.114", Computer: "PC"}
	app.Pre.Location = "北京"
	app.applyNow()
	waitIdle(t, app)
	if len(got) != 1 {
		t.Fatalf("applyNow submitted %d plans", len(got))
	}
	p := got[0].plan
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if p.Source != "表单" || p.Write != configsvc.WriteFull || !p.Intent.ConflictCheck || p.Target.Scope != configsvc.ScopeMode|configsvc.ScopeAddresses|configsvc.ScopeGateways|configsvc.ScopeDNS ||
		p.Identity.GUID != "nic-1" || p.Identity.Name != "以太网" || p.Request.IPv4[0] != "192.168.1.10" || p.Profile.Location != "北京" ||
		p.CountProfile != "" || got[0].history != "" || got[0].overwriteForm || p.NothingToDo {
		t.Errorf("form plan = %+v job=%+v", p, got[0])
	}
	if s := p.Summary(); s != "将修改 [以太网] 的 模式、地址、网关、DNS（4 处变更）" {
		t.Errorf("summary = %q", s)
	}
	// The same request without DNS servers is a plan too: the live fixture
	// carries a known manual DNS source, so the legacy automatic target is a
	// real difference (not an unread-source note).
	got = nil
	app.Form.DNS1, app.Form.DNS2 = "", ""
	app.applyNow()
	waitIdle(t, app)
	if len(got) != 1 || got[0].plan.NothingToDo || !got[0].plan.Target.DNSAuto ||
		!strings.Contains(got[0].plan.Changes.Differences(), "DNS 来源 目标 自动获取，当前 手动") {
		t.Errorf("form plan without DNS = %+v", got)
	}

	// A profile: full write, use count, the profile's site and computer for
	// the log, the DHCP history reason for a DHCP profile.
	got = nil
	app.applyProfile(model.Profile{Name: "办公室", Location: "上海", Adapter: "以太网", IPv4: []string{"192.168.1.10"},
		Masks: []string{"255.255.255.0"}, DNS: []string{"223.5.5.5"}, Computer: "OFFICE-PC"})
	waitIdle(t, app)
	if len(got) != 1 {
		t.Fatalf("applyProfile submitted %d plans", len(got))
	}
	p = got[0].plan
	if p.Source != "方案" || p.Write != configsvc.WriteFull || p.Intent.ConflictCheck || p.CountProfile != "办公室" ||
		p.Site != "上海" || p.Computer != "OFFICE-PC" || p.Profile.Name != "办公室" || got[0].history != "" || p.Target.DHCP {
		t.Errorf("profile plan = %+v job=%+v", p, got[0])
	}
	got = nil
	app.applyProfile(model.Profile{Name: "自动", Adapter: "以太网", DHCP: true})
	waitIdle(t, app)
	p = got[0].plan
	if !p.Target.DHCP || p.PrevStatic != "192.168.1.20" || got[0].history != "应用方案" || !strings.Contains(strings.Join(p.Notes, "|"), "切换为自动获取会释放当前静态地址 192.168.1.20") {
		t.Errorf("dhcp profile plan = %+v job=%+v", p, got[0])
	}
	// The form keeps the user's draft until the plan is confirmed: the
	// profile is loaded by onConfirmed, which the seam here stands in for.
	app.Form = Form{Mode: 1, IP: "10.9.9.9"}
	app.applyProfile(model.Profile{Name: "自动", Adapter: "以太网", DHCP: true})
	waitIdle(t, app)
	if app.Form.Mode != 1 || app.Form.IP != "10.9.9.9" || got[0].onConfirmed == nil {
		t.Errorf("the draft changed before confirmation: %+v", app.Form)
	}
	got[0].onConfirmed()
	if app.Form.Mode != 0 || app.Form.IP != "" {
		t.Errorf("onConfirmed did not load the profile: %+v", app.Form)
	}

	// The DHCP restore from the main window or the tray.
	got = nil
	app.Form.Mode = 1
	app.applyDHCP()
	waitIdle(t, app)
	p = got[0].plan
	if p.Source != "恢复自动获取" || p.Write != configsvc.WriteFull || !p.Target.DHCP || p.PrevStatic != "192.168.1.20" ||
		got[0].history != "恢复DHCP" || p.CountProfile != "" || app.Form.Mode != 0 {
		t.Errorf("dhcp restore plan = %+v job=%+v form=%+v", p, got[0], app.Form)
	}

	// The advanced page with a custom metric: the page's three-way choice
	// rides in the request (MetricSetting feeds request()), the plan's one
	// write applies it once, and the metric is in the verification scope.
	got = nil
	app.Form = Form{Mode: 1, IP: "192.168.1.10", Mask: "255.255.255.0", DNS1: "223.5.5.5"}
	app.loadAdvancedFromForm()
	app.Adv.MetricMode, app.Adv.MetricAuto, app.Adv.MetricCustom = model.ModeManual, false, "10"
	app.advancedApply(false)
	waitIdle(t, app)
	if len(got) != 1 {
		t.Fatalf("advanced plan not submitted: %q", app.statusText())
	}
	p = got[0].plan
	if p.Source != "高级选项" || p.Request.ResolveMetric() != model.ModeManual || p.Request.InterfaceMetric.Value != 10 ||
		p.Target.Scope&configsvc.ScopeMetric == 0 || p.NothingToDo || p.ScopeFields()[0] != "跃点数" {
		t.Errorf("advanced plan = %+v", p)
	}
	// The legacy boolean alone decides nothing: with the mode on keep the
	// page is the form's own apply, with no metric in the plan.
	got = nil
	app.Adv.MetricMode, app.Adv.MetricAuto = model.ModeKeep, true
	app.advancedApply(false)
	waitIdle(t, app)
	if len(got) != 1 || got[0].plan.Source != "表单" || got[0].plan.Target.Scope&configsvc.ScopeMetric != 0 {
		t.Errorf("advanced keep-metric plan = %+v", got)
	}
	// Automatic is a real setting: the plan writes metric=automatic once.
	got = nil
	app.Adv.MetricMode, app.Adv.MetricAuto = model.ModeAuto, true
	app.advancedApply(false)
	waitIdle(t, app)
	if len(got) != 1 || got[0].plan.Source != "高级选项" || got[0].plan.Request.ResolveMetric() != model.ModeAuto ||
		got[0].plan.Target.Scope&configsvc.ScopeMetric == 0 || got[0].done != "" {
		t.Errorf("advanced auto-metric plan = %+v", got)
	}
	// A value out of range is refused before any plan.
	got = nil
	app.Adv.MetricMode, app.Adv.MetricCustom = model.ModeManual, "0"
	app.advancedApply(false)
	waitIdle(t, app)
	if len(got) != 0 || !strings.Contains(app.statusText(), "跃点数") {
		t.Errorf("out-of-range metric: plans=%d status=%q", len(got), app.statusText())
	}

	// Each advanced page: its own write and scope, no log.
	for _, tc := range []struct {
		tab  int
		kind configsvc.WriteKind
	}{{0, configsvc.WriteAddresses}, {1, configsvc.WriteGateways}, {2, configsvc.WriteDNS}} {
		got = nil
		app.Adv.Tab = tc.tab
		app.Adv.IPs = []AddressRow{{Value: "192.168.1.10", Mask: "255.255.255.0"}}
		app.Adv.GWs = []AddressRow{{Value: "192.168.1.1"}}
		app.Adv.DNS = []AddressRow{{Value: "223.5.5.5"}}
		app.advancedApply(true)
		waitIdle(t, app)
		if len(got) != 1 {
			t.Fatalf("page %d submitted %d plans", tc.tab, len(got))
		}
		p = got[0].plan
		if err := p.Validate(); err != nil {
			t.Errorf("page %d: %v", tc.tab, err)
		}
		if p.Write != tc.kind || !pageOnlySource(p.Source) || logEntryOf(p.Intent) != "" {
			t.Errorf("page %d plan = %+v", tc.tab, p)
		}
	}

	// The rollback: the snapshot's request, the form reloaded, its own words.
	// The snapshot is taken while the adapter still holds the old state;
	// then the adapter moves on and the rollback brings it back. The live
	// read sees the moved-on state.
	got = nil
	useAdapters(app, []netcfg.Adapter{old})
	app.captureSnapshot("以太网")
	now := appliedEth()
	now.GUID = "NIC-1"
	useAdapters(app, []netcfg.Adapter{now})
	rb := &fakeSystem{}
	rb.install(t, app, now)
	app.rollbackSnapshot()
	waitIdle(t, app)
	if len(got) != 1 {
		t.Fatalf("rollback submitted %d plans", len(got))
	}
	p = got[0].plan
	if p.Source != "回退快照" || !got[0].overwriteForm || got[0].history != "快照回退" || got[0].done != "已回退 [以太网] 至 192.168.1.20" ||
		p.Request.IPv4[0] != "192.168.1.20" || p.Profile.Name != "回退快照" {
		t.Errorf("rollback plan = %+v job=%+v", p, got[0])
	}
	// Back at the snapshot already: nothing is submitted.
	got = nil
	useAdapters(app, []netcfg.Adapter{old})
	rb.install(t, app, old)
	app.rollbackSnapshot()
	waitIdle(t, app)
	if len(got) != 0 || !strings.Contains(app.statusText(), "已是回退快照的配置") {
		t.Errorf("rollback with nothing to do: plans=%d status=%q", len(got), app.statusText())
	}
}

// TestPreviewDialogDecidesThePlan checks the preview's text and its two
// answers without a window: the confirm seam stands in for the dialog.
func TestPreviewDialogDecidesThePlan(t *testing.T) {
	app := headlessApp(t)
	old := staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, nil, nil)
	old.GUID = "NIC-1"
	useAdapters(app, []netcfg.Adapter{old})
	req := netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"},
		Gateways: []model.Gateway{{Addr: "192.168.1.1", Metric: 5}}, DNS: []string{"223.5.5.5"}}
	profile := model.Profile{Name: "办公室", Location: "北京", Adapter: "以太网"}
	plan := app.formPlanForTest(req, profile)
	pending := &pendingApply{Job: applyJob{plan: plan}, Conflict: &netdiag.ConflictResult{IP: "192.168.1.10", Occupied: true, MAC: "AA:BB:CC:DD:EE:FF"}}
	text := app.applyPreviewText(pending)
	for _, want := range []string{"网卡：以太网（nic-1）", "来源：表单", "范围：模式、地址、网关、DNS\n", "保持（不改动）：跃点数\n",
		"地址 目标 192.168.1.10/255.255.255.0，当前 无", "网关 192.168.1.1 的跃点数 5 未读取",
		"冲突预检：192.168.1.10 已被设备 AA:BB:CC:DD:EE:FF 占用（ARP）", "确定写入以上变更吗？"} {
		if !strings.Contains(text, want) {
			t.Errorf("preview lacks %q:\n%s", want, text)
		}
	}
	// A page-only plan names what it keeps; a kept field is never worded as
	// automatic.
	page := pagePlan(staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, nil, nil), "DNS 页", configsvc.WriteDNS,
		configsvc.DNSTarget("以太网", []string{"223.5.5.5"}), netcfg.Request{Adapter: "以太网", DNS: []string{"223.5.5.5"}})
	text = app.applyPreviewText(&pendingApply{Job: applyJob{plan: page}})
	if !strings.Contains(text, "范围：DNS\n") || !strings.Contains(text, "保持（不改动）：跃点数、模式、地址、网关\n") || strings.Contains(text, "自动") {
		t.Errorf("page preview = %s", text)
	}
	// No conflict result, no note line for it; a free address is said so.
	pending.Conflict = &netdiag.ConflictResult{IP: "192.168.1.10"}
	if text := app.applyPreviewText(pending); !strings.Contains(text, "冲突预检：192.168.1.10 未检测到冲突") {
		t.Errorf("preview = %s", text)
	}
	pending.Conflict = nil
	if text := app.applyPreviewText(pending); strings.Contains(text, "冲突预检") {
		t.Errorf("preview = %s", text)
	}
	// A plan with nothing readable to change says so instead of an empty
	// change list.
	same := appliedEth()
	same.GUID = "NIC-1"
	noChange := configsvc.NewPlan(configsvc.Intent{Source: "表单", Adapter: same,
		Target:  configsvc.GatewayTarget("以太网", []model.Gateway{{Addr: "192.168.1.1", Metric: 5}}),
		Request: netcfg.Request{Adapter: "以太网", Gateways: []model.Gateway{{Addr: "192.168.1.1", Metric: 5}}}, Write: configsvc.WriteGateways}, same)
	if text := app.applyPreviewText(&pendingApply{Job: applyJob{plan: noChange}}); !strings.Contains(text, "变更：可回读字段已一致") {
		t.Errorf("preview = %s", text)
	}

	// Cancel and confirm around the dialog state.
	app.Apply.Pending = &pendingApply{Job: applyJob{plan: plan}, Open: true}
	f := &fakeSystem{}
	f.install(t, app, old, appliedEth())
	app.cancelPendingPlan()
	if app.Apply.Pending != nil || app.statusText() != "已取消，未写入任何配置" || len(f.writes) != 0 {
		t.Errorf("cancel: pending=%v status=%q writes=%d", app.Apply.Pending, app.statusText(), len(f.writes))
	}
	app.Apply.Pending = &pendingApply{Job: applyJob{plan: plan}, Checking: true}
	app.confirmPendingPlan() // still checking: not confirmed
	if len(f.writes) != 0 {
		t.Errorf("a plan still being pre-checked was run")
	}
	app.Apply.Pending = &pendingApply{Job: applyJob{plan: plan}, Open: true}
	app.confirmPendingPlan()
	waitIdle(t, app)
	if len(f.writes) != 1 || app.Apply.Pending != nil {
		t.Errorf("confirm: writes=%d pending=%v", len(f.writes), app.Apply.Pending)
	}
	// The conflict pre-check itself (a window-only policy, but its path is
	// the same headless through the seam): the result is attached to the
	// pending plan before it is decided, and a pending that was replaced
	// meanwhile is left alone. The check blocks until released so the test
	// can act while it runs.
	var decided []applyJob
	app.Apply.confirm = func(j applyJob) { decided = append(decided, j) }
	release := make(chan struct{})
	app.Apply.checkConflict = func(ip string, _ map[string]bool, _ time.Duration) netdiag.ConflictResult {
		<-release
		return netdiag.ConflictResult{IP: ip, Occupied: true, MAC: "AA:BB:CC:DD:EE:FF"}
	}
	first := &pendingApply{Job: applyJob{plan: plan}, Checking: true}
	app.runConflictCheck(first, "192.168.1.10")
	second := &pendingApply{Job: applyJob{plan: plan}, Checking: true}
	app.Apply.Pending = second // a newer plan came in while the check ran
	close(release)
	waitIdle(t, app)
	// The superseded pending is left alone entirely: still marked as
	// checking, no result attached, nothing decided.
	if !first.Checking || first.Conflict != nil {
		t.Errorf("a superseded pending was touched: %+v", first)
	}
	if app.Apply.Pending != second || len(decided) != 0 {
		t.Errorf("a superseded pre-check decided something: %+v / %d", app.Apply.Pending, len(decided))
	}
	app.Apply.checkConflict = func(ip string, _ map[string]bool, _ time.Duration) netdiag.ConflictResult {
		return netdiag.ConflictResult{IP: ip}
	}
	third := &pendingApply{Job: applyJob{plan: plan}, Checking: true}
	app.runConflictCheck(third, "192.168.1.10")
	waitIdle(t, app)
	if len(decided) != 1 || third.Conflict == nil || third.Conflict.Occupied {
		t.Errorf("decided=%d third=%+v", len(decided), third)
	}
	if app.Apply.Pending != nil {
		t.Errorf("headless decision left a pending plan: %+v", app.Apply.Pending)
	}
	if decided[0].plan.Source != "表单" {
		t.Errorf("decided plan = %+v", decided[0].plan)
	}
}

// TestApplyOutcomeLogsAndCountsPerEntry checks each entry's log entry, use
// count and status line with a simulated write and read-back: the same
// verified write logs the same words whichever way it came in, a page-only
// write never logs, and the DHCP restore logs and records its lease.
func TestApplyOutcomeLogsAndCountsPerEntry(t *testing.T) {
	old := staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, nil, nil)
	old.GUID = "NIC-1"

	// A profile: logged with the profile's words, counted once.
	app := newTestApp(t)
	useAdapters(app, []netcfg.Adapter{old})
	app.host = hostsys.Info{Name: "PC", Workgroup: "WG"}
	app.profiles = []model.Profile{{Name: "办公室", Location: "上海", Adapter: "以太网", IPv4: []string{"192.168.1.10"},
		Masks: []string{"255.255.255.0"}, Gateways: []model.Gateway{{Addr: "192.168.1.1"}}, DNS: []string{"223.5.5.5", "114.114.114.114"}, Computer: "OFFICE-PC"}}
	f := &fakeSystem{}
	f.installWrite(t, app, old, appliedEth())
	app.applyProfile(app.profiles[0])
	waitIdle(t, app)
	logged, _ := os.ReadFile(app.store.LogPath())
	for _, want := range []string{"项目地点：上海", "系统名称：OFFICE-PC", "网卡：以太网", "IP地址：192.168.1.10", "首选 DNS：223.5.5.5"} {
		if !strings.Contains(string(logged), want) {
			t.Errorf("profile log lacks %q:\n%s", want, logged)
		}
	}
	if app.profiles[0].Usage != 1 {
		t.Errorf("usage = %d", app.profiles[0].Usage)
	}

	// The form with the same target: the same log words, no count.
	app2 := newTestApp(t)
	useAdapters(app2, []netcfg.Adapter{old})
	app2.host = app.host
	app2.Pre.Name, app2.Pre.Location = "办公室", "上海"
	app2.Form = Form{Mode: 1, IP: "192.168.1.10", Mask: "255.255.255.0", Gateway: "192.168.1.1", DNS1: "223.5.5.5", DNS2: "114.114.114.114", Computer: "OFFICE-PC"}
	f2 := &fakeSystem{}
	f2.installWrite(t, app2, old, appliedEth())
	app2.applyNow()
	waitIdle(t, app2)
	logged2, _ := os.ReadFile(app2.store.LogPath())
	if string(logged2) == "" || !strings.Contains(string(logged2), "项目地点：上海") || !strings.Contains(string(logged2), "IP地址：192.168.1.10") ||
		!strings.Contains(string(logged2), "首选 DNS：223.5.5.5") || len(app2.profiles) != 0 {
		t.Errorf("form log = %q profiles=%+v", logged2, app2.profiles)
	}
	if got := app2.statusText(); !strings.HasPrefix(got, "✓ 已应用配置到 [以太网]，已验证：") {
		t.Errorf("form status = %q", got)
	}

	// A page-only write: verified, nothing logged.
	app3 := newTestApp(t)
	useAdapters(app3, []netcfg.Adapter{old})
	app3.Adv.Tab = 1
	app3.Adv.GWs = []AddressRow{{Value: "192.168.1.1"}}
	f3 := &fakeSystem{}
	f3.installWrite(t, app3, old, staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, []string{"192.168.1.1"}, nil))
	oldGw := writeGateway
	writeGateway = func(string, []model.Gateway) ([]string, error) { return nil, nil }
	t.Cleanup(func() { writeGateway = oldGw })
	app3.applyCurrentPage(app3.currentAdapter())
	waitIdle(t, app3)
	if got := app3.statusText(); got != "✓ 已应用 1 个网关，已验证：网关 192.168.1.1" {
		t.Errorf("page status = %q", got)
	}
	if _, err := os.Stat(app3.store.LogPath()); err == nil {
		t.Error("a page-only write logged")
	}
}

// TestDHCPRestoreReportsItsLease checks the DHCP restore through the plan:
// the switch read back and a lease in is the success, logged, counted in the
// DHCP history under the restore's reason; a lease still pending is the
// configuration's success with a warning; a switch that did not take is a
// failure with nothing logged.
func TestDHCPRestoreReportsItsLease(t *testing.T) {
	fastWaits(t)
	old := staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, []string{"192.168.1.1"}, nil)
	old.GUID = "NIC-1"
	switched := leaseEth("192.168.1.20") // DHCP on, the old address still listed
	switched.GUID = "NIC-1"
	lease := leaseEth("192.168.1.33")
	lease.GUID = "NIC-1"
	newApp := func(t *testing.T, samples ...netcfg.Adapter) *App {
		t.Helper()
		app := newTestApp(t)
		useAdapters(app, []netcfg.Adapter{old})
		app.host = hostsys.Info{Name: "PC", Workgroup: "WG"}
		f := &fakeSystem{}
		f.installWrite(t, app, old, samples...)
		return app
	}

	// Lease in: success, logged, recorded.
	app := newApp(t, switched, lease)
	app.applyDHCP()
	waitIdle(t, app)
	if got := app.statusText(); got != "✓ 已恢复 [以太网] 自动获取，已切换为自动获取（已验证），已获取 IP：192.168.1.33；已验证：DNS 自动获取；network_config.log 已记录" {
		t.Errorf("status = %q", got)
	}
	if logged, _ := os.ReadFile(app.store.LogPath()); !strings.Contains(string(logged), "获取方式：自动获取 IP 和 DNS") {
		t.Errorf("log = %q", logged)
	}
	if n := len(app.dhcpHistory.Entries); n != 1 || app.dhcpHistory.Entries[0].IP != "192.168.1.33" || app.dhcpHistory.Entries[0].Source != "恢复DHCP" {
		t.Errorf("history = %+v", app.dhcpHistory.Entries)
	}
	if app.dhcpWaitingFor("以太网") {
		t.Error("the DHCP wait flag survived the report")
	}

	// Same address handed back after a release.
	app = newApp(t, old, switched, leaseEth("192.168.1.20"), leaseEth("192.168.1.20"))
	app.applyDHCP()
	waitIdle(t, app)
	if got := app.statusText(); !strings.HasPrefix(got, "✓ 已恢复 [以太网] 自动获取，已切换为自动获取（已验证），") ||
		!strings.Contains(got, "重新取得与原静态地址相同的 IP：192.168.1.20") || !strings.HasSuffix(got, "；已验证：DNS 自动获取；network_config.log 已记录") {
		t.Errorf("status = %q", got)
	}

	// Switched, no lease in time (DHCP on, no address): the configuration's
	// success, a warning, logged, nothing recorded.
	app = newApp(t, old, leaseEth(""))
	app.applyDHCP()
	waitIdle(t, app)
	if got := app.statusText(); !strings.HasPrefix(got, "⚠ 已恢复 [以太网] 自动获取，已切换为自动获取（已验证），暂未获取到 IP（等待 ") ||
		!strings.HasSuffix(got, "请检查网络或稍后点击「刷新数据」；已验证：DNS 自动获取；network_config.log 已记录") {
		t.Errorf("status = %q", got)
	}
	if len(app.dhcpHistory.Entries) != 0 {
		t.Errorf("a pending lease was recorded: %+v", app.dhcpHistory.Entries)
	}

	// Only an APIPA address: switched, warned, logged.
	app = newApp(t, old, leaseEth("169.254.3.3"))
	app.applyDHCP()
	waitIdle(t, app)
	if got := app.statusText(); !strings.HasPrefix(got, "⚠ 已恢复 [以太网] 自动获取，已切换为自动获取（已验证），仅获取到自动专用地址") || !strings.HasSuffix(got, "；已验证：DNS 自动获取；network_config.log 已记录") {
		t.Errorf("status = %q", got)
	}

	// The switch did not take: failure, nothing logged.
	app = newApp(t, old, staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, nil, nil))
	app.applyDHCP()
	waitIdle(t, app)
	if got := app.statusText(); got != "✗ 已写入 [以太网]，未切换为自动获取：网卡仍报告为静态配置（192.168.1.20）；未记录日志" {
		t.Errorf("status = %q", got)
	}
	if _, err := os.Stat(app.store.LogPath()); err == nil {
		t.Error("a switch that did not take was logged")
	}

	// Disconnected while waiting: switched, said so, logged.
	down := leaseEth("192.168.1.20")
	down.Up = false
	app = newApp(t, old, down)
	app.applyDHCP()
	waitIdle(t, app)
	if got := app.statusText(); got != "⚠ 已恢复 [以太网] 自动获取，已切换为自动获取（已验证），当前网卡未连接；已验证：DNS 自动获取；network_config.log 已记录" {
		t.Errorf("status = %q", got)
	}

	// The DHCP history's save fails (1C's recorder rolls its record back and
	// says so): the configuration's success stands, the history failure is
	// reported beside it, on its own.
	app = newTestApp(t)
	useAdapters(app, []netcfg.Adapter{old})
	app.host = hostsys.Info{Name: "PC", Workgroup: "WG"}
	f := &fakeSystem{}
	f.installWrite(t, app, old, switched, lease)
	if err := os.MkdirAll(app.store.DHCPHistoryPath(), 0o755); err != nil {
		t.Fatal(err)
	}
	app.applyDHCP()
	waitIdle(t, app)
	got := app.statusText()
	if !strings.HasPrefix(got, "✓ 已恢复 [以太网] 自动获取，已切换为自动获取（已验证），已获取 IP：192.168.1.33；已验证：DNS 自动获取；network_config.log 已记录；保存 DHCP 历史失败") ||
		!strings.Contains(got, "本次记录已撤销") {
		t.Errorf("status = %q", got)
	}
	if len(app.dhcpHistory.Entries) != 0 {
		t.Errorf("the rolled-back record stayed in memory: %+v", app.dhcpHistory.Entries)
	}
	_ = os.RemoveAll(app.store.DHCPHistoryPath())
}

// leaseEth is 以太网 in DHCP mode holding ip (with a mask), up, its DNS
// source read as automatic the way List reads it after a switch.
func leaseEth(ip string) netcfg.Adapter {
	ad := netcfg.Adapter{GUID: testGUID, Name: "以太网", MAC: "021A2B3C4D5E", Up: true, DHCP: true, IfType: 6, Masks: []string{"255.255.255.0"},
		DNSMode: netcfg.DNSConfig{Mode: model.ModeAuto}}
	if ip != "" {
		ad.IPv4 = []string{ip}
	}
	return ad
}

// TestApplyOutcomeIsolatedFromStaleCallbacks checks that a refresh (a newer
// sync) or a cancelled task during the read-back drops the outcome: no
// status, no log, no count, as if the apply had handed the UI over.
func TestApplyOutcomeIsolatedFromStaleCallbacks(t *testing.T) {
	old := staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, nil, nil)
	old.GUID = "NIC-1"
	newApp := func(t *testing.T) *App {
		t.Helper()
		app := newTestApp(t)
		useAdapters(app, []netcfg.Adapter{old})
		app.profiles = []model.Profile{{Name: "办公室", Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}, DNS: []string{"223.5.5.5"}}}
		return app
	}
	// The refresh button during the read-back: the newer sync owns the
	// status bar; nothing is logged or counted.
	app := newApp(t)
	f := &fakeSystem{}
	calls := 0
	f.install(t, app, old)
	previous := readbackList
	readbackList = func() ([]netcfg.Adapter, error) {
		calls++
		if calls == 3 { // the read-back's first sample (after the plan's and the execution's live reads)
			app.cancelAdapterSync()
		}
		return previous()
	}
	t.Cleanup(func() { readbackList = previous })
	app.setStatus("刷新中")
	app.applyProfile(app.profiles[0])
	waitIdle(t, app)
	// async's own label stays (it is set when the job starts, after the
	// refresh); the stale outcome adds nothing over it.
	if got := app.statusText(); got != "正在应用方案 [办公室]…" {
		t.Errorf("a stale outcome overwrote the status: %q", got)
	}
	if _, err := os.Stat(app.store.LogPath()); err == nil || app.profiles[0].Usage != 0 {
		t.Errorf("a stale outcome logged=%v counted=%d", err == nil, app.profiles[0].Usage)
	}
	// The task's own cancellation (CancelAll) stops the read-back and is
	// reported as cancelled while the UI is still current: nothing is
	// logged or counted, and the task ends.
	app = newApp(t)
	f = &fakeSystem{}
	f.install(t, app, old)
	calls = 0
	previous = readbackList
	readbackList = func() ([]netcfg.Adapter, error) {
		calls++
		if calls == 3 {
			app.Apply.tasks.CancelAll()
		}
		return previous()
	}
	t.Cleanup(func() { readbackList = previous })
	app.applyProfile(app.profiles[0])
	waitIdle(t, app)
	if got := app.statusText(); got != "已取消 [以太网] 的应用" {
		t.Errorf("a cancelled task's status = %q", got)
	}
	if _, err := os.Stat(app.store.LogPath()); err == nil || app.profiles[0].Usage != 0 {
		t.Errorf("a cancelled outcome logged=%v counted=%d", err == nil, app.profiles[0].Usage)
	}
	if app.Apply.tasks.Count() != 0 {
		t.Errorf("tasks left active: %d", app.Apply.tasks.Count())
	}
	// The same cancellation with the window gone (sync invalid): dropped.
	app = newApp(t)
	f = &fakeSystem{}
	f.install(t, app, old)
	calls = 0
	previous = readbackList
	readbackList = func() ([]netcfg.Adapter, error) {
		calls++
		if calls == 3 {
			app.Apply.tasks.CancelAll()
			app.cancelAdapterSync()
		}
		return previous()
	}
	t.Cleanup(func() { readbackList = previous })
	app.applyProfile(app.profiles[0])
	waitIdle(t, app)
	if got := app.statusText(); got != "正在应用方案 [办公室]…" {
		t.Errorf("a cancelled, superseded task's outcome reached the status: %q", got)
	}
}
