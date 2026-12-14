package ui

import (
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"netshift/internal/configsvc"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/store"
	"netshift/internal/tasks"
)

// integrationApp builds an app with only a temporary store and the snapshot
// state, with no machine read and no window. Every test below installs fake
// write/read boundaries before it applies or restores anything.
func integrationApp(t *testing.T) *App {
	t.Helper()
	return &App{
		store:     store.New(t.TempDir()),
		loaded:    true,
		snapshots: map[string]AdapterSnapshot{},
		Snap:      newSnapshotState(),
	}
}

// integrationAdapter is a static adapter with a real-looking GUID, a known
// manual DNS source and gateway route metrics, so snapshots record what was
// actually read rather than guessing.
func integrationAdapter(ip string) netcfg.Adapter {
	ad := staticEth([]string{ip}, []string{"255.255.255.0"}, []string{"192.0.2.1"}, []string{"192.0.2.53"})
	ad.GUID = "INT-ETH"
	ad.DNSMode = netcfg.DNSConfig{Mode: model.ModeManual, Servers: []string{"192.0.2.53"}}
	ad.GatewayMetrics = map[string]int{"192.0.2.1": 25}
	return ad
}

func integrationProfile() model.Profile {
	return model.Profile{
		Name: "办公室", Location: "北京", Adapter: "以太网",
		IPv4: []string{"192.0.2.10"}, Masks: []string{"255.255.255.0"},
		Gateways: []model.Gateway{{Addr: "192.0.2.1"}}, DNS: []string{"192.0.2.53"},
	}
}

func integrationHistory(t *testing.T, app *App, guid string) *model.AdapterHistory {
	t.Helper()
	h, err := app.Store().LoadSnapshots(model.AdapterIdentity{GUID: guid})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// TestIntegrationApplyPersistsAndFinishesSnapshot drives the real apply
// entry with a simulated write and read-back: the persistent record is
// written before the change with the plan's scope, source, location, target
// and live readings, and finished with the read-back sample of the same GUID.
func TestIntegrationApplyPersistsAndFinishesSnapshot(t *testing.T) {
	app := integrationApp(t)
	old := integrationAdapter("192.0.2.7")
	useAdapters(app, []netcfg.Adapter{old})
	prof := integrationProfile()
	app.profiles = []model.Profile{prof}
	after := integrationAdapter("192.0.2.10")
	after.GatewayMetrics = map[string]int{"192.0.2.1": 30}
	f := &fakeSystem{}
	f.installWrite(t, app, old, after)

	app.applyProfile(prof)
	waitIdle(t, app)
	if len(f.writes) != 1 || !strings.HasPrefix(app.statusText(), "✓ 已应用方案 办公室，已验证：") {
		t.Fatalf("apply: writes=%d status=%q", len(f.writes), app.statusText())
	}
	h := integrationHistory(t, app, old.GUID)
	if len(h.Entries) != 1 {
		t.Fatalf("history entries = %d, want the one change", len(h.Entries))
	}
	rec := h.Entries[0]
	wantScope := model.ScopeMode | model.ScopeAddresses | model.ScopeGateways | model.ScopeDNS
	if rec.Scope != wantScope || rec.Source != "方案" || rec.Location != "北京" || rec.Target == nil ||
		rec.Target.IPv4[0] != "192.0.2.10" || rec.Target.Masks[0] != "255.255.255.0" || rec.Target.DNS[0] != "192.0.2.53" {
		t.Errorf("record metadata = scope %v source %q loc %q target %+v", rec.Scope, rec.Source, rec.Location, rec.Target)
	}
	if rec.Before.IPv4[0] != "192.0.2.7" || len(rec.Before.Gateways) != 1 || rec.Before.Gateways[0].Addr != "192.0.2.1" ||
		rec.Before.Gateways[0].Metric != 25 || !rec.Before.DNSKnown() {
		t.Errorf("before = %+v", rec.Before)
	}
	if rec.After == nil || rec.After.IPv4[0] != "192.0.2.10" || rec.After.Gateways[0].Metric != 30 ||
		rec.Result != "已验证" || rec.DoneAt.IsZero() || rec.InProgress() {
		t.Errorf("after/result = after %+v result %q done %v", rec.After, rec.Result, rec.DoneAt)
	}
	snap, ok := app.currentSnapshot()
	if !ok || snap.ID != rec.ID || snap.Request.IPv4[0] != "192.0.2.7" || snap.GUID != old.GUID {
		t.Errorf("latest snapshot = %+v ok=%v, want record %s", snap, ok, rec.ID)
	}
}

// TestIntegrationApplyBlocksWithoutGUIDAndHonoursInjectedExecutor checks the
// two isolation boundaries: a production write without a GUID is blocked
// before any write because no restore record can be persisted, while an
// injected simulated executor runs its own write without touching the real
// write boundary or the persistent snapshot store.
func TestIntegrationApplyBlocksWithoutGUIDAndHonoursInjectedExecutor(t *testing.T) {
	t.Run("no guid production write", func(t *testing.T) {
		app := integrationApp(t)
		old := integrationAdapter("192.0.2.7")
		old.GUID = ""
		useAdapters(app, []netcfg.Adapter{old})
		prof := integrationProfile()
		app.profiles = []model.Profile{prof}
		f := &fakeSystem{}
		f.installWrite(t, app, old, integrationAdapter("192.0.2.10"))
		app.applyProfile(prof)
		waitIdle(t, app)
		if len(f.writes) != 0 {
			t.Errorf("a GUID-less production write was not blocked: %+v", f.writes)
		}
		if got := app.statusText(); !strings.Contains(got, "快照保存失败") || !strings.Contains(got, "缺少 GUID") {
			t.Errorf("status = %q", got)
		}
		if !strings.Contains(app.SnapshotErr(), "缺少 GUID") {
			t.Errorf("snapshot error = %q", app.SnapshotErr())
		}
	})
	t.Run("injected executor", func(t *testing.T) {
		app := integrationApp(t)
		old := integrationAdapter("192.0.2.7")
		useAdapters(app, []netcfg.Adapter{old})
		prof := integrationProfile()
		app.profiles = []model.Profile{prof}
		var wrote atomic.Int32
		after := integrationAdapter("192.0.2.10")
		app.Apply.live = func() ([]netcfg.Adapter, error) {
			if wrote.Load() > 0 {
				return []netcfg.Adapter{after}, nil
			}
			return []netcfg.Adapter{old}, nil
		}
		app.Apply.exec = &configsvc.Executor{
			Read: app.Apply.live,
			Write: func(netcfg.Request) ([]string, error) {
				wrote.Add(1)
				return nil, nil
			},
		}
		oldWrite := writeRequest
		writeRequest = func(netcfg.Request) ([]string, error) {
			t.Error("the production write boundary was called for an injected executor")
			return nil, nil
		}
		t.Cleanup(func() { writeRequest = oldWrite })

		app.applyProfile(prof)
		waitIdle(t, app)
		if wrote.Load() != 1 || !strings.HasPrefix(app.statusText(), "✓ 已应用方案 办公室") {
			t.Errorf("injected executor: writes=%d status=%q", wrote.Load(), app.statusText())
		}
		if h := integrationHistory(t, app, old.GUID); len(h.Entries) != 0 {
			t.Errorf("an injected executor wrote persistent snapshots: %+v", h.Entries)
		}
		if snap, ok := app.currentSnapshot(); !ok || snap.Request.IPv4[0] != "192.0.2.7" {
			t.Errorf("in-memory rollback snapshot = %+v ok=%v", snap, ok)
		}
	})
}

// TestIntegrationSnapshotScopeIncludesMetric checks the scope mapping into
// the fifth bit and the target's metric record without running a real metric
// write.
func TestIntegrationSnapshotScopeIncludesMetric(t *testing.T) {
	old := integrationAdapter("192.0.2.7")
	req := netcfg.Request{Adapter: "以太网", IPv4: []string{"192.0.2.10"}, Masks: []string{"255.255.255.0"}}
	req.InterfaceMetric = model.MetricSetting{Mode: model.ModeManual, Value: 10}
	plan := configsvc.NewPlan(configsvc.Intent{
		Source: "高级选项", Adapter: old, Target: configsvc.FullTarget(req), Request: req,
		Write: configsvc.WriteFull,
	}, old)
	want := model.ScopeMode | model.ScopeAddresses | model.ScopeGateways | model.ScopeDNS | model.ScopeMetric
	if got := snapshotScopeOfPlan(plan); got != want {
		t.Errorf("scope = %v, want %v", got, want)
	}
	target := snapshotTargetOfPlan(plan)
	if target.Metric.Mode != model.MetricModeManual || target.Metric.Value != 10 {
		t.Errorf("target metric = %+v", target.Metric)
	}
}

func TestIntegrationSnapshotUsesLastDHCPVerification(t *testing.T) {
	lease := integrationAdapter("192.0.2.10")
	lease.DHCP = true
	final := lease
	final.InterfaceMetric = netcfg.InterfaceMetric{Read: true, Automatic: netcfg.No, Value: 9}
	out := configsvc.Outcome{
		Written: true, Changed: true,
		Lease:  configsvc.LeaseResult{Status: configsvc.LeaseVerified, Switched: true, Adapter: lease, Found: true},
		Result: configsvc.Result{Status: configsvc.StatusMismatch, AdapterName: final.Name, Adapter: final, Found: true},
	}
	after, exists, timely, _ := snapshotOutcomeSample(out)
	if !exists || !timely || after.InterfaceMetric != final.InterfaceMetric {
		t.Fatal("带跃点的 DHCP 计划未采用最后的回读")
	}
	if out.Success() || snapshotResultIsSuccess(snapshotResultText(out)) {
		t.Fatalf("跃点不一致却计为成功：%s", snapshotResultText(out))
	}
	out.Lease.List = []netcfg.Adapter{lease}
	out.Result.List = []netcfg.Adapter{final}
	if list := finalShowableList(out); len(list) != 1 || list[0].InterfaceMetric != final.InterfaceMetric {
		t.Error("界面仍展示旧租约而非最终回读")
	}
	out.Result.Late = true
	if list := finalShowableList(out); len(list) != 0 {
		t.Error("迟到回读仍刷新界面")
	}
	if _, _, timely, _ := snapshotOutcomeSample(out); timely {
		t.Error("过期的最终样本不能用较早的成功租约代替")
	}
}

func TestIntegrationRestoreAppliesMetricOnlyOnce(t *testing.T) {
	before := integrationAdapter("192.0.2.7")
	before.InterfaceMetric = netcfg.InterfaceMetric{Read: true, Automatic: netcfg.No, Value: 56}
	live := integrationAdapter("192.0.2.10")
	live.InterfaceMetric = netcfg.InterfaceMetric{Read: true, Automatic: netcfg.No, Value: 9}
	rec := &model.Snapshot{Scope: model.ScopeEverything, Before: stateOf(before)}
	plan, err := planRestore(rec, live)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, step := range plan.steps {
		if step.req.ResolveMetric() != model.ModeKeep {
			n++
		}
	}
	if n != 1 || plan.target.AddressMode != model.ModeManual {
		t.Fatalf("跃点写入次数 %d，恢复地址模式 %s", n, plan.target.AddressMode)
	}
	req := netcfg.Request{Adapter: before.Name, AddressMode: model.ModeAuto, DNSMode: model.ModeKeep}
	scope := snapshotScopeOfPlan(configsvc.Plan{Intent: configsvc.Intent{Request: req, Target: configsvc.FullTarget(req)}})
	if scope != model.ScopeMode|model.ScopeAddresses|model.ScopeGateways {
		t.Fatalf("DHCP 变更未完整保留原静态地址与网关：%v", scope)
	}
}

// TestIntegrationFinishSnapshotRecordsRealVerdicts covers the persistent
// record's completion for success, partial, failure, timeout, cancellation
// and a foreign read-back: only a sample matching the record's GUID is kept
// as After, and every outcome records its real verdict.
func TestIntegrationFinishSnapshotRecordsRealVerdicts(t *testing.T) {
	before := integrationAdapter("192.0.2.7")
	after := integrationAdapter("192.0.2.20")
	after.GatewayMetrics = map[string]int{"192.0.2.1": 30}
	foreign := after
	foreign.GUID = "OTHER-GUID"
	missingGUID := after
	missingGUID.GUID = ""
	cases := []struct {
		name       string
		out        configsvc.Outcome
		wantResult string
		wantAfter  bool
	}{
		{"verified", configsvc.Outcome{Written: true, Changed: true,
			Result: configsvc.Result{Status: configsvc.StatusVerified, AdapterName: "以太网", Found: true, Adapter: after, Samples: 1}},
			"已验证", true},
		{"verified late", configsvc.Outcome{Written: true, Changed: true,
			Result: configsvc.Result{Status: configsvc.StatusVerified, AdapterName: "以太网", Found: true, Adapter: after, Late: true, Samples: 1}},
			"未验证：回读样本迟到，不可作为完成依据", false},
		{"partial verified", configsvc.Outcome{Written: true, Changed: true,
			Result: configsvc.Result{Status: configsvc.StatusPartialVerified, AdapterName: "以太网", Found: true, Adapter: after, Samples: 1}},
			"部分验证", true},
		{"partial timeout", configsvc.Outcome{Written: true, Changed: true,
			Result: configsvc.Result{Status: configsvc.StatusPartial, AdapterName: "以太网", Found: true, Adapter: after, Samples: 2}},
			"部分生效", true},
		{"timeout", configsvc.Outcome{Written: true, Changed: true,
			Result: configsvc.Result{Status: configsvc.StatusTimeout, AdapterName: "以太网", Found: true, Adapter: after, Late: true, Samples: 2}},
			"验证超时", false},
		{"cancel", configsvc.Outcome{Written: true, Changed: true,
			Result: configsvc.Result{Status: configsvc.StatusCanceled, AdapterName: "以太网", Found: true, Adapter: after, Samples: 1}},
			"已取消", false},
		{"write failure", configsvc.Outcome{Written: true, Changed: false, Err: errors.New("拒绝访问")},
			"失败：拒绝访问", false},
		{"foreign readback", configsvc.Outcome{Written: true, Changed: true,
			Result: configsvc.Result{Status: configsvc.StatusVerified, AdapterName: "以太网", Found: true, Adapter: foreign, Samples: 1}},
			"未验证：回读网卡身份不符（GUID 不同）", false},
		{"missing guid readback", configsvc.Outcome{Written: true, Changed: true,
			Result: configsvc.Result{Status: configsvc.StatusVerified, AdapterName: "以太网", Found: true, Adapter: missingGUID, Samples: 1}},
			"未验证：回读网卡身份无法确认（缺少 GUID）", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := integrationApp(t)
			id, err := app.SaveSnapshotBefore(before, model.ScopeAll, "应用配置", "北京", nil)
			if err != nil {
				t.Fatal(err)
			}
			out := tc.out
			out.SnapshotID = id
			if err := app.finishApplySnapshot(out); err != nil {
				t.Fatalf("finishApplySnapshot: %v", err)
			}
			_, rec := app.recordOf(id)
			if rec == nil || rec.Result != tc.wantResult || rec.DoneAt.IsZero() {
				t.Fatalf("record result = %+v, want %q", rec, tc.wantResult)
			}
			if tc.wantAfter {
				if rec.After == nil || rec.After.IPv4[0] != "192.0.2.20" || rec.After.Gateways[0].Metric != 30 {
					t.Errorf("after = %+v", rec.After)
				}
			} else if rec.After != nil {
				t.Errorf("after was guessed: %+v", rec.After)
			}
		})
	}
}

// TestIntegrationFailedApplyKeepsPreviousSnapshot checks that a write which
// failed before changing anything still records its failure in the history
// but does not replace the last valid in-memory rollback snapshot.
func TestIntegrationFailedApplyKeepsPreviousSnapshot(t *testing.T) {
	app := integrationApp(t)
	previous := integrationAdapter("192.0.2.5")
	app.snapshotAdapter(previous)
	old := integrationAdapter("192.0.2.7")
	useAdapters(app, []netcfg.Adapter{old})
	prof := integrationProfile()
	app.profiles = []model.Profile{prof}
	f := &fakeSystem{err: errors.New("refused")}
	f.installWrite(t, app, old, integrationAdapter("192.0.2.10"))

	app.applyProfile(prof)
	waitIdle(t, app)
	if len(f.writes) != 1 {
		t.Fatalf("writes = %d, want the one attempted write", len(f.writes))
	}
	if snap, _ := app.currentSnapshot(); snap.Request.IPv4[0] != "192.0.2.5" {
		t.Errorf("a failed write replaced the previous snapshot: %+v", snap)
	}
	h := integrationHistory(t, app, old.GUID)
	if len(h.Entries) != 1 || !strings.HasPrefix(h.Entries[0].Result, "失败：") || h.Entries[0].After != nil {
		t.Errorf("failed record = %+v", h.Entries)
	}
}

// TestIntegrationFinishNotLostWhenUICallbackIsQueued: the record is finished
// on the worker as soon as the execution returns, before the UI callback is
// consumed; the callback still shows the outcome once it runs.
func TestIntegrationFinishNotLostWhenUICallbackIsQueued(t *testing.T) {
	app := integrationApp(t)
	old := integrationAdapter("192.0.2.7")
	useAdapters(app, []netcfg.Adapter{old})
	prof := integrationProfile()
	app.profiles = []model.Profile{prof}
	f := &fakeSystem{}
	f.installWrite(t, app, old, integrationAdapter("192.0.2.10"))
	var queue []func()
	app.Apply.post = func(fn func()) { queue = append(queue, fn) }
	pop := func() func() {
		if len(queue) == 0 {
			return nil
		}
		fn := queue[0]
		queue = queue[1:]
		return fn
	}

	app.applyProfile(prof)
	waitFor(t, func() bool { return len(queue) >= 1 })
	if decide := pop(); decide != nil {
		decide() // decides and starts the execution
	}
	waitFor(t, func() bool {
		h, err := app.Store().LoadSnapshots(model.AdapterIdentity{GUID: old.GUID})
		return err == nil && len(h.Entries) == 1 && h.Entries[0].Result != ""
	})
	h, err := app.Store().LoadSnapshots(model.AdapterIdentity{GUID: old.GUID})
	if err != nil || len(h.Entries) != 1 || h.Entries[0].Result != "已验证" || h.Entries[0].After == nil {
		t.Fatalf("record before UI callback = %+v, %v", h, err)
	}
	waitFor(t, func() bool { return len(queue) >= 1 })
	if finish := pop(); finish != nil {
		finish()
	}
	app.Apply.post = nil
	waitIdle(t, app)
	if app.ApplyBusy() || !strings.HasPrefix(app.statusText(), "✓ 已应用方案 办公室，已验证：") {
		t.Errorf("after callback: busy=%v status=%q", app.ApplyBusy(), app.statusText())
	}
}

// TestIntegrationApplyRecordDrivesTemporaryCountdown uses the record created
// by a real apply as the temporary-configuration entry: scheduling it arms
// the countdown, and the fake clock's tick restores the pre-apply state.
func TestIntegrationApplyRecordDrivesTemporaryCountdown(t *testing.T) {
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	now := base
	app := integrationApp(t)
	app.Snap.now = func() time.Time { return now }
	before := integrationAdapter("192.0.2.7")
	after := integrationAdapter("192.0.2.10")
	before.GatewayMetrics = map[string]int{"192.0.2.1": 0}
	after.GatewayMetrics = map[string]int{"192.0.2.1": 0}
	useAdapters(app, []netcfg.Adapter{before})
	prof := integrationProfile()
	app.profiles = []model.Profile{prof}
	f := &fakeSystem{}
	f.installWrite(t, app, before, after)
	app.applyProfile(prof)
	waitIdle(t, app)
	h := integrationHistory(t, app, before.GUID)
	if len(h.Entries) != 1 || h.Entries[0].Result != "已验证" {
		t.Fatalf("applied record = %+v", h.Entries)
	}
	id := h.Entries[0].ID
	if err := app.ScheduleRestore(id, 5, 0); err != nil {
		t.Fatal(err)
	}
	if len(app.PendingRestores()) != 1 || !strings.HasPrefix(app.statusText(), "⏱") {
		t.Fatalf("pending=%d status=%q", len(app.PendingRestores()), app.statusText())
	}
	live, restored := []netcfg.Adapter{after}, []netcfg.Adapter{before}
	rf := &snapFake{}
	installFake(t, app, rf, &live, &restored)
	// 打开历史并刷新不应把本次计时计划变成上次会话的遗留记录。
	now = base.Add(time.Minute)
	app.refreshSnapshots()
	if app.UnfinishedSnapshots() != 0 || app.planStatus() == "" {
		t.Fatal("刷新历史后本次会话的倒计时被停用")
	}
	now = base.Add(6 * time.Minute)
	app.snapshotTick(now)
	waitIdle(t, app)
	if len(rf.writes) != 1 || rf.writes[0].IPv4[0] != "192.0.2.7" {
		t.Fatalf("timed restore writes = %+v", rf.writes)
	}
	if len(app.PendingRestores()) != 0 {
		t.Errorf("pending after the timed restore = %d", len(app.PendingRestores()))
	}
	h = integrationHistory(t, app, before.GUID)
	if len(h.Entries) != 2 || h.Entries[0].Source != snapshotSourceTimed || h.Entries[0].Result != "已验证" {
		t.Errorf("timed restore record len=%d source=%q result=%q", len(h.Entries), h.Entries[0].Source, h.Entries[0].Result)
	}
}

// TestIntegrationRestoreSharesApplyMutexAndKeepsPendingOnConflict checks that
// a restore and an apply cannot write the same adapter at once (same
// scheduler key), and that a restore refused by a busy adapter keeps its
// pending plan intact.
func TestIntegrationRestoreSharesApplyMutexAndKeepsPendingOnConflict(t *testing.T) {
	app := integrationApp(t)
	before := integrationAdapter("192.0.2.7")
	after := integrationAdapter("192.0.2.10")
	useAdapters(app, []netcfg.Adapter{after})
	prof := integrationProfile()
	app.profiles = []model.Profile{prof}
	id, err := app.SaveSnapshotBefore(before, model.ScopeAll, "应用配置", "北京", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.FinishSnapshot(id, after, "已验证"); err != nil {
		t.Fatal(err)
	}
	if err := app.ScheduleRestore(id, 0, 0); err != nil {
		t.Fatal(err)
	}

	// While an apply holds the adapter's key, the restore is refused and
	// keeps its pending plan.
	key := tasks.Key(configsvc.IdentityOf(after).Key())
	task, err := app.Apply.tasks.Begin(key, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	oldWrite, oldList := writeRequest, readbackList
	var writes atomic.Int32
	writeRequest = func(netcfg.Request) ([]string, error) { writes.Add(1); return nil, nil }
	readbackList = func() ([]netcfg.Adapter, error) { return []netcfg.Adapter{after}, nil }
	app.RestoreSnapshot(id, true)
	waitIdle(t, app)
	if writes.Load() != 0 || !strings.Contains(app.statusText(), "正在应用其他配置") {
		t.Errorf("restore ran under an apply task: writes=%d status=%q", writes.Load(), app.statusText())
	}
	if _, rec := app.recordOf(id); rec == nil || rec.Restore == nil {
		t.Fatalf("the refused restore dropped its pending plan: %+v", rec)
	}
	app.Apply.tasks.End(task)

	// A running restore holds the key too: an apply started meanwhile is
	// refused, and once the restore finishes the pending plan is cleared.
	var released atomic.Bool
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	var closeOnce sync.Once
	unblock := func() { closeOnce.Do(func() { close(release) }) }
	writes.Store(0)
	writeRequest = func(netcfg.Request) ([]string, error) {
		writes.Add(1)
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		released.Store(true)
		return nil, nil
	}
	readbackList = func() ([]netcfg.Adapter, error) {
		if released.Load() {
			return []netcfg.Adapter{before}, nil
		}
		return []netcfg.Adapter{after}, nil
	}
	t.Cleanup(func() {
		writeRequest, readbackList = oldWrite, oldList
		unblock()
	})
	app.RestoreSnapshot(id, true)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("the restore write did not start")
	}
	if _, ok := app.Apply.tasks.Active(key); !ok {
		t.Error("the restore did not hold the adapter's scheduler key")
	}
	concurrent := integrationProfile()
	concurrent.Name, concurrent.IPv4 = "并发方案", []string{"192.0.2.55"}
	app.profiles = []model.Profile{concurrent}
	app.applyProfile(concurrent)
	waitFor(t, func() bool { return strings.Contains(app.statusText(), "正在应用其他配置") })
	if writes.Load() != 1 {
		t.Errorf("an apply wrote while the restore held the key: writes=%d", writes.Load())
	}
	unblock()
	waitIdle(t, app)
	if _, rec := app.recordOf(id); rec == nil || rec.Restore != nil {
		t.Errorf("a verified restore did not clear its plan: %+v", rec)
	}
	if strings.Contains(app.statusText(), "正在应用其他配置") {
		t.Errorf("status = %q", app.statusText())
	}
}
