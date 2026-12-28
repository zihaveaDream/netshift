package ui

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/configsvc"
	"netshift/internal/hostsys"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/netdiag"
	"netshift/internal/store"
)

// regression2DPlan is the plan the coordinator's reproduction uses: a
// static 以太网 with GUID "original", index 5, holding 192.0.2.7, and the
// standard test target.
func regression2DPlan() configsvc.Plan {
	ad := appliedEth()
	ad.GUID = "original"
	ad.Index = 5
	ad.IPv4 = []string{"192.0.2.7"}
	req := targetReq()
	return configsvc.NewPlan(configsvc.Intent{Adapter: ad, Target: configsvc.FullTarget(req), Request: req, Write: configsvc.WriteFull, Source: "表单", Profile: model.Profile{Name: "模拟"}}, ad)
}

// TestRegression2DPreviewWaitsForInput is the coordinator's preview
// reproduction: the dialog must still be there after the first frame.
func TestRegression2DPreviewWaitsForInput(t *testing.T) {
	app := &App{store: store.New(t.TempDir()), loaded: true}
	plan := regression2DPlan()
	useAdapters(app, []netcfg.Adapter{plan.Live})
	app.Apply.Pending = &pendingApply{Job: applyJob{plan: plan}, Open: true}
	tt := ui.NewTester(app.MainView, 1020, 620)
	if app.Apply.Pending == nil || !app.Apply.Pending.Open || !tt.HasText("确认应用配置") {
		t.Fatalf("dialog disappeared before input: pending=%v status=%s", app.Apply.Pending, app.statusText())
	}
}

// TestRegression2DPlanIsFrozen is the coordinator's frozen-request
// reproduction: mutating the caller's request after the plan was made must
// not change what the plan writes.
func TestRegression2DPlanIsFrozen(t *testing.T) {
	p := regression2DPlan()
	in := p.Intent
	frozen := configsvc.NewPlan(in, p.Live)
	in.Request.IPv4[0] = "192.0.2.234"
	if frozen.Request.IPv4[0] != frozen.Target.IPv4[0] {
		t.Fatal("mutating caller changed write after preview")
	}
}

// TestRegression2DExecuteGuards is the coordinator's write-guard
// reproduction: a failing snapshot blocks before any write, a drift between
// the preview and the live read aborts before any write, and an adapter
// replaced under the same name during the read-back never counts as success.
func TestRegression2DExecuteGuards(t *testing.T) {
	for _, tc := range []string{"snapshot failure", "adapter replaced after write", "preview drift"} {
		t.Run(tc, func(t *testing.T) {
			p := regression2DPlan()
			read, wrote := 0, 0
			ex := configsvc.Executor{
				Read: func() ([]netcfg.Adapter, error) {
					read++
					ad := p.Live
					if read > 1 {
						ad = appliedEth()
						ad.GUID = p.Identity.GUID
						ad.Index = p.Identity.IfIndex
						if tc == "adapter replaced after write" {
							ad.GUID = "replacement"
						}
					} else if tc == "preview drift" {
						ad.IPv4 = []string{"192.0.2.8"}
					}
					return []netcfg.Adapter{ad}, nil
				},
				SaveSnapshot: func(configsvc.Plan, netcfg.Adapter) (string, error) {
					if tc == "snapshot failure" {
						return "", errors.New("snapshot unavailable")
					}
					return "ok", nil
				},
				Write: func(netcfg.Request) ([]string, error) { wrote++; return nil, nil },
			}
			result := configsvc.Execute(context.Background(), p, ex, configsvc.ExecuteOptions{StaticTimeout: time.Millisecond * 100, Interval: time.Millisecond * 2})
			if result.Success() || tc != "adapter replaced after write" && wrote != 0 {
				t.Errorf("unexpected status: success=%v writes=%d blocked=%v", result.Success(), wrote, result.Blocked)
			}
		})
	}
}

// dialogApp is an app with a rendered main window view (ui.NewTester)
// and a scripted write, for the dialog tests.
func dialogApp(t *testing.T) (*App, *fakeSystem, *ui.Tester) {
	t.Helper()
	app := &App{store: store.New(t.TempDir()), loaded: true}
	old := staticEth([]string{"192.0.2.7"}, []string{"255.255.255.0"}, []string{"192.0.2.1"}, []string{"192.0.2.53"})
	useAdapters(app, []netcfg.Adapter{old})
	app.host = hostsys.Info{Name: "PC", Workgroup: "WG"}
	app.profiles = []model.Profile{{Name: "办公室", Adapter: "以太网", IPv4: []string{"192.0.2.10"}, Masks: []string{"255.255.255.0"},
		Gateways: []model.Gateway{{Addr: "192.0.2.1"}}, DNS: []string{"192.0.2.53"}}}
	f := &fakeSystem{}
	applied := staticEth([]string{"192.0.2.10"}, []string{"255.255.255.0"}, []string{"192.0.2.1"}, []string{"192.0.2.53"})
	f.installWrite(t, app, old, applied)
	return app, f, ui.NewTester(app.MainView, 1020, 620)
}

// TestApplyDialogWaitsAcrossFrames checks the preview dialog against
// AlertDialog's frame contract: -1 keeps the plan pending (every frame the
// user did nothing), a click confirms exactly once, the cancel button and
// Escape drop it, and the user's form draft is untouched until confirmed.
// The dialog needs a main window to be opened by decidePlan, which the
// headless tester cannot provide; the test opens it the way the view does
// (a pending plan marked Open) and drives the view from there.
func TestApplyDialogWaitsAcrossFrames(t *testing.T) {
	app, f, tt := dialogApp(t)
	app.Form = Form{Mode: 1, IP: "10.9.9.9"} // the user's draft
	old := staticEth([]string{"192.0.2.7"}, []string{"255.255.255.0"}, []string{"192.0.2.1"}, []string{"192.0.2.53"})
	applied := satisfiedEth()
	f.install(t, app, old, applied)
	pending := func() {
		t.Helper()
		p := app.profiles[0]
		req := targetReq()
		req.IPv4, req.Gateways, req.DNS = p.IPv4, p.Gateways, p.DNS
		req.Masks = p.Masks
		plan := configsvc.NewPlan(configsvc.Intent{Source: "方案", Adapter: old, Target: configsvc.FullTarget(req), Request: req,
			Write: configsvc.WriteFull, Profile: p, Site: p.Location, Computer: p.Computer, CountProfile: p.Name}, old)
		app.Apply.Pending = &pendingApply{Job: applyJob{plan: plan, history: "", onConfirmed: func() { app.Form.LoadFrom(p) }}, Open: true}
	}
	pending()
	for i := 0; i < 3; i++ {
		tt.Frame()
		if app.Apply.Pending == nil || !app.Apply.Pending.Open || !tt.HasText("确认应用配置") || !tt.HasText("范围：模式、地址、网关、DNS") {
			t.Fatalf("frame %d: dialog gone or incomplete: pending=%+v texts=%v", i, app.Apply.Pending, tt.Texts())
		}
	}
	if len(f.writes) != 0 || app.Form.IP != "10.9.9.9" {
		t.Errorf("waiting frames wrote=%d or touched the draft: %+v", len(f.writes), app.Form)
	}
	// Confirm: one write, the form now shows the profile, the dialog is gone.
	if err := tt.Click("确认应用"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, app)
	if len(f.writes) != 1 || app.Apply.Pending != nil {
		t.Errorf("confirm: writes=%d pending=%+v", len(f.writes), app.Apply.Pending)
	}
	if !strings.HasPrefix(app.statusText(), "✓ 已应用方案 办公室，已验证：") {
		t.Errorf("status = %q", app.statusText())
	}
	tt.Frame()
	if tt.HasText("确认应用配置") || len(f.writes) != 1 {
		t.Errorf("the dialog came back or a second write ran: writes=%d", len(f.writes))
	}
	if app.Form.IP != "192.0.2.10" || app.Form.DNS1 != "192.0.2.53" {
		t.Errorf("the form did not take the profile on confirmation: %+v", app.Form)
	}
	if app.profiles[0].Usage != 1 {
		t.Errorf("usage = %d", app.profiles[0].Usage)
	}

	// Cancel keeps everything as it was.
	useAdapters(app, []netcfg.Adapter{old})
	pending()
	tt.Frame()
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if app.Apply.Pending != nil || app.statusText() != "已取消，未写入任何配置" || len(f.writes) != 1 {
		t.Errorf("cancel: pending=%+v status=%q writes=%d", app.Apply.Pending, app.statusText(), len(f.writes))
	}
	// Escape is a cancel too.
	pending()
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if app.Apply.Pending != nil || app.statusText() != "已取消，未写入任何配置" || len(f.writes) != 1 {
		t.Errorf("escape: pending=%+v status=%q writes=%d", app.Apply.Pending, app.statusText(), len(f.writes))
	}
	// A click outside does nothing: the next frame still has the dialog.
	pending()
	tt.Frame()
	tt.ClickAt(5, 5)
	tt.Frame()
	if app.Apply.Pending == nil || !app.Apply.Pending.Open {
		t.Errorf("a click outside dismissed the dialog: %+v", app.Apply.Pending)
	}
}

func nextPreviewCallback(t *testing.T, queue <-chan func()) func() {
	t.Helper()
	select {
	case fn := <-queue:
		return fn
	case <-time.After(2 * time.Second):
		t.Fatal("等待预览回调超时")
		return nil
	}
}

// 阻塞网卡读取，检查预检确实从点击时启动，结果先到也要等实时网卡核验。
func TestPreviewStartsCheckOnClick(t *testing.T) {
	for _, name := range []string{"free", "occupied", "missing", "read-error", "unchanged", "cancel"} {
		t.Run(name, func(t *testing.T) {
			app := newLayoutApp(t)
			app.Launch.window = &fakeLaunchWindow{}
			app.Conflict.Enabled = true
			app.Form.IP = "192.168.1.99"
			app.Apply.exec = &configsvc.Executor{}
			queue := make(chan func(), 3)
			app.Apply.post = func(fn func()) { queue <- fn }
			var checks atomic.Int32
			app.Apply.checkConflict = func(ip string, _ map[string]bool, _ time.Duration) netdiag.ConflictResult {
				checks.Add(1)
				return netdiag.ConflictResult{IP: ip, Occupied: name == "occupied"}
			}
			read := make(chan struct{}, 1)
			t.Cleanup(func() { close(read); waitIdle(t, app) })
			app.Apply.live = func() ([]netcfg.Adapter, error) {
				<-read
				ad := appliedEth()
				switch name {
				case "missing":
					ad.GUID = "different"
				case "read-error":
					return nil, errors.New("read failed")
				case "unchanged":
					ad.IPv4[0] = "192.168.1.99"
				}
				return []netcfg.Adapter{ad}, nil
			}
			tt := ui.NewTester(app.MainView, 1020, 620)
			if err := tt.Click("预览变更"); err != nil {
				t.Fatal(err)
			}
			done := nextPreviewCallback(t, queue)
			done()
			tt.Frame()
			if checks.Load() != 1 || tt.HasText("确认应用配置") || app.ApplyBusy() {
				t.Fatal("网卡未读完时应仅完成一次预检，不能打开预览或写入")
			}
			if name == "cancel" {
				app.cancelPendingPlan()
			}
			read <- struct{}{}
			show := nextPreviewCallback(t, queue)
			show()
			waitIdle(t, app)
			tt.Frame()
			p := app.Apply.Pending
			if checks.Load() != 1 || app.ApplyBusy() || len(queue) != 0 {
				t.Fatal("预检重复执行或提前写入")
			}
			if name != "free" && name != "occupied" {
				if p != nil || tt.HasText("确认应用配置") {
					t.Fatal("已取消、网卡读取异常或配置相同时不应展示预览")
				}
				return
			}
			label := "确认应用"
			if name == "occupied" {
				label = "仍然应用"
			}
			if p == nil || !p.Open || p.Checking || p.Conflict == nil || p.Conflict.IP != app.Form.IP || !tt.HasText(label) {
				t.Fatalf("首帧未采用已完成的预检：%v", tt.Texts())
			}
		})
	}
}

// 只投递网卡读取结果，暂不投递冲突预检结果，验证两帧之间能核对差异但不能写入。
func TestDHCPToStaticPreviewDuringCheck(t *testing.T) {
	for _, tc := range []struct {
		name          string
		width, height int
		result        netdiag.ConflictResult
		want          string
	}{
		{"free", 1020, 620, netdiag.ConflictResult{}, "冲突预检：192.0.2.99 未检测到冲突"},
		{"occupied", 680, 540, netdiag.ConflictResult{Occupied: true, MAC: "02-00-00-00-00-01"}, "冲突预检：192.0.2.99 已被设备 02-00-00-00-00-01 占用（ARP）"},
		{"failed", 1560, 900, netdiag.ConflictResult{Err: errors.New("检测失败")}, "冲突预检失败：检测失败"},
		{"cancel", 1020, 620, netdiag.ConflictResult{}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := headlessApp(t)
			app.Launch.window = &fakeLaunchWindow{}
			app.Conflict.Enabled = true
			lease := staticEth([]string{"192.0.2.15"}, []string{"255.255.252.0"}, []string{"192.0.2.1"}, []string{"192.0.2.53"})
			lease.DHCP, lease.DNSMode = true, netcfg.DNSConfig{Mode: model.ModeAuto}
			target := staticEth([]string{"192.0.2.99"}, lease.Masks, lease.Gateways, []string{"192.0.2.53", "192.0.2.54"})
			cached := lease
			cached.IPv4 = []string{"192.0.2.12"}
			useAdapters(app, []netcfg.Adapter{cached})
			app.adoptAdapter(cached)
			app.Form.Mode, app.Form.IP = formAddressManual, target.CurrentIP()
			app.Form.DNSMode, app.Form.DNS2 = model.ModeManual, target.DNS[1]
			f := &fakeSystem{}
			f.installWrite(t, app, lease, target)
			queue := make(chan func(), 2)
			app.Apply.post = func(fn func()) { queue <- fn }
			release := make(chan struct{}, 1)
			t.Cleanup(func() { close(release); waitIdle(t, app) })
			app.Apply.checkConflict = func(ip string, _ map[string]bool, _ time.Duration) netdiag.ConflictResult {
				<-release
				res := tc.result
				res.IP = ip
				return res
			}
			tt := ui.NewTester(app.MainView, tc.width, tc.height)
			if tc.width == 680 {
				tt.Key(ui.Cmd, ui.KeyEnter)
			} else if err := tt.Click("预览变更"); err != nil {
				t.Fatal(err)
			}
			show := nextPreviewCallback(t, queue)
			show()
			p := app.Apply.Pending
			if p == nil || !p.Open || !p.Checking {
				t.Fatalf("预检阻塞差异展示，状态 %s", app.statusText())
			}
			release <- struct{}{}
			finish := nextPreviewCallback(t, queue)
			waitIdle(t, app)
			app.Apply.post = nil
			tt.Frame()
			if !tt.HasText("确认应用配置") || !tt.HasText(lease.CurrentIP()) || !tt.HasText(target.CurrentIP()) ||
				!tt.HasText("正在预检 192.0.2.99 是否存在 IP 冲突…") || tt.HasText("确定写入以上变更吗？") {
				t.Fatalf("实时差异或预检状态不符：%v", tt.Texts())
			}
			b := bounds(t, tt, "确认应用")
			ip := bounds(t, tt, target.CurrentIP())
			tt.ClickAt(b.X+b.W/2, b.Y+b.H/2)
			if app.Apply.Pending != p {
				t.Fatalf("点击预检中的确认按钮关闭了预览：%s", app.statusText())
			}
			tt.Key(0, ui.KeyEnter)
			app.confirmPendingPlan()
			if app.Apply.Pending != p || len(f.writes) != 0 {
				t.Fatalf("检测期间确认导致预览关闭或写入：%s，写入 %d 次", app.statusText(), len(f.writes))
			}
			if tc.name == "cancel" {
				tt.Key(0, ui.KeyEscape)
				tt.Frame()
			}
			finish()
			tt.Frame()
			if tc.name == "cancel" {
				if app.Apply.Pending != nil || p.Conflict != nil || tt.HasText("确认应用配置") || len(f.writes) != 0 || app.Form.IP != target.CurrentIP() {
					t.Fatal("取消后迟到结果重新打开预览、写入或更改了草稿")
				}
				return
			}
			if app.Apply.Pending != p || p.Checking || !tt.HasText(tc.want) || len(f.writes) != 0 ||
				!tt.HasText("确定写入以上变更吗？") || strings.Contains(app.statusText(), "正在预检") {
				t.Fatalf("未在原预览正确显示结果：%v", tt.Texts())
			}
			label := "确认应用"
			if tc.result.Occupied {
				label = "仍然应用"
				if tt.Focused(label) {
					t.Fatal("检测到冲突时默认聚焦了仍然应用")
				}
			}
			ready := bounds(t, tt, label)
			if !nearly(ready.Y, b.Y) || !nearly(bounds(t, tt, target.CurrentIP()).Y, ip.Y) || ready.Y+ready.H > float32(tc.height) {
				t.Fatalf("预检结果移动了表格或操作按钮：%v → %v", b, ready)
			}
			if tc.name == "free" {
				if err := tt.Click("确认应用"); err != nil {
					t.Fatal(err)
				}
				waitIdle(t, app)
				if len(f.writes) != 1 || f.writes[0].DHCP || f.writes[0].IPv4[0] != target.CurrentIP() || !strings.Contains(app.statusText(), "已验证") {
					t.Fatalf("DHCP 转静态：writes=%v，状态 %s", f.writes, app.statusText())
				}
				tt.Frame()
				checkApplyNoticeText(t, tt, "DHCP", lease.CurrentIP(), "静态 IP", target.CurrentIP())
			}
		})
	}
}

// TestApplyOutcomeDeliveredOnceThroughTheQueue checks the non-synchronous
// path: the execution's finish callback waits in the UI queue while the
// task stays held; when it runs it shows the outcome, logs, counts and
// releases; a second apply decided meanwhile is refused; and a callback
// whose task was cancelled while it waited is released by the watchdog and
// then claims nothing.
func TestApplyOutcomeDeliveredOnceThroughTheQueue(t *testing.T) {
	oldGrace := applyReleaseGrace
	applyReleaseGrace = 30 * time.Millisecond
	t.Cleanup(func() { applyReleaseGrace = oldGrace })
	app, f, _ := dialogApp(t)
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
	// The first apply: its live-read decision is queued; run it, the plan
	// starts, the write runs, the finish callback is queued and the task
	// stays held.
	app.applyProfile(app.profiles[0])
	waitIdle(t, app)
	if decide := pop(); decide != nil {
		decide()
	}
	waitIdle(t, app)
	if !app.ApplyBusy() || len(queue) != 1 || len(f.writes) != 1 {
		t.Fatalf("after the write: busy=%v queued=%d writes=%d status=%q", app.ApplyBusy(), len(queue), len(f.writes), app.statusText())
	}
	if strings.HasPrefix(app.statusText(), "✓") {
		t.Errorf("the outcome leaked before its callback ran: %q", app.statusText())
	}
	// Re-entrancy: a second apply decided while the first is unconsumed is
	// refused (its live read still shows the old state), and its refused
	// decision is not the finish callback.
	f.install(t, app, staticEth([]string{"192.0.2.7"}, []string{"255.255.255.0"}, []string{"192.0.2.1"}, []string{"192.0.2.53"}))
	app.applyProfile(app.profiles[0])
	waitIdle(t, app)
	if len(queue) != 2 {
		t.Fatalf("queued = %d, want finish + the second decision", len(queue))
	}
	finish := queue[0]
	decide2 := queue[1]
	queue = nil
	decide2()
	if len(f.writes) != 1 || !strings.Contains(app.statusText(), "正在应用其他配置") {
		t.Errorf("a second apply ran while the first was unconsumed: writes=%d status=%q", len(f.writes), app.statusText())
	}
	if !app.ApplyBusy() {
		t.Error("the refused apply released the first task")
	}
	// The consumer runs: outcome shown, log written, use counted, task released.
	finish()
	if app.ApplyBusy() {
		t.Error("the task stayed held after its callback ran")
	}
	if got := app.statusText(); !strings.HasPrefix(got, "✓ 已应用方案 办公室，已验证：") || !strings.HasSuffix(got, "；network_config.log 已记录") {
		t.Errorf("status = %q", got)
	}
	if app.profiles[0].Usage != 1 || !logExists(app) {
		t.Errorf("usage=%d log=%v", app.profiles[0].Usage, logExists(app))
	}
	// Running the consumer again claims nothing (no double log, no double count).
	finish()
	if app.profiles[0].Usage != 1 {
		t.Errorf("a second run of the consumer counted again: %d", app.profiles[0].Usage)
	}
	// The released key is free again.
	useAdapters(app, []netcfg.Adapter{staticEth([]string{"192.0.2.7"}, []string{"255.255.255.0"}, []string{"192.0.2.1"}, []string{"192.0.2.53"})})
	f.installWrite(t, app, staticEth([]string{"192.0.2.7"}, []string{"255.255.255.0"}, []string{"192.0.2.1"}, []string{"192.0.2.53"}), satisfiedEth())
	app.applyProfile(app.profiles[0])
	waitIdle(t, app)
	if decide := pop(); decide != nil {
		decide()
	}
	waitIdle(t, app)
	if len(f.writes) != 2 || !app.ApplyBusy() || len(queue) != 1 {
		t.Errorf("after release: writes=%d busy=%v queued=%d status=%q", len(f.writes), app.ApplyBusy(), len(queue), app.statusText())
	}
	queue[0]()
	queue = nil
	if app.ApplyBusy() {
		t.Error("the second task stayed held")
	}

	// A callback that never runs (the queue is gone) with the task
	// cancelled meanwhile: the watchdog releases the task and the sync, and
	// the late callback claims nothing.
	useAdapters(app, []netcfg.Adapter{staticEth([]string{"192.0.2.7"}, []string{"255.255.255.0"}, []string{"192.0.2.1"}, []string{"192.0.2.53"})})
	f.installWrite(t, app, staticEth([]string{"192.0.2.7"}, []string{"255.255.255.0"}, []string{"192.0.2.1"}, []string{"192.0.2.53"}), satisfiedEth())
	app.applyProfile(app.profiles[0])
	waitIdle(t, app)
	if decide := pop(); decide != nil {
		decide()
	}
	waitIdle(t, app)
	late := queue[0]
	queue = nil
	app.Apply.tasks.CancelAll()
	deadline := time.Now().Add(2 * time.Second)
	for app.ApplyBusy() && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	if app.ApplyBusy() {
		t.Fatal("the watchdog did not release the cancelled task")
	}
	before := app.statusText()
	late()
	if app.statusText() != before {
		t.Errorf("a late callback of a released task changed the status: %q -> %q", before, app.statusText())
	}
	// CancelApply is the interface 2F's shutdown uses: it cancels and the
	// finish path releases, leaving no task behind, with the cancellation
	// reported while the UI is still current. The read-back sample is slow,
	// so the task is still waiting when the cancel comes.
	app.Apply.post = nil
	oldState := staticEth([]string{"192.0.2.7"}, []string{"255.255.255.0"}, []string{"192.0.2.1"}, []string{"192.0.2.53"})
	useAdapters(app, []netcfg.Adapter{oldState})
	var reads atomic.Int32
	previous := readbackList
	readbackList = func() ([]netcfg.Adapter, error) {
		n := reads.Add(1)
		if n > 2 {
			time.Sleep(300 * time.Millisecond) // the read-back's sample: still the old state when it lands
		}
		return []netcfg.Adapter{oldState}, nil
	}
	t.Cleanup(func() { readbackList = previous })
	app.applyProfile(app.profiles[0])
	// The plan's live read, the execution's live read and the write go by
	// quickly; the read-back's first sample is the slow one.
	deadline = time.Now().Add(2 * time.Second)
	for reads.Load() < 3 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	if reads.Load() < 3 || !app.ApplyBusy() {
		t.Fatalf("no task waiting to cancel: reads=%d busy=%v status=%q", reads.Load(), app.ApplyBusy(), app.statusText())
	}
	if n := app.CancelApply(); n != 1 {
		t.Errorf("CancelApply = %d", n)
	}
	waitIdle(t, app)
	if app.ApplyBusy() {
		t.Error("a cancelled task stayed held")
	}
	if got := app.statusText(); got != "已取消 [以太网] 的应用" {
		t.Errorf("status = %q", got)
	}
}

// TestRollbackSnapshotFollowsTheWrite checks the in-memory rollback
// snapshot: untouched by a skipped, refused or drifted plan, replaced by the
// live pre-write state once a write changed something.
func TestRollbackSnapshotFollowsTheWrite(t *testing.T) {
	app, f, _ := dialogApp(t)
	// A previous recoverable snapshot exists.
	previous := staticEth([]string{"192.0.2.5"}, []string{"255.255.255.0"}, nil, nil)
	app.snapshotAdapter(previous)
	// Skipped: the live state already satisfies the profile.
	satisfied := staticEth([]string{"192.0.2.10"}, []string{"255.255.255.0"}, []string{"192.0.2.1"}, []string{"192.0.2.53"})
	f.install(t, app, satisfied)
	app.applyProfile(app.profiles[0])
	waitIdle(t, app)
	if snap, _ := app.currentSnapshot(); snap.Request.IPv4[0] != "192.0.2.5" || len(f.writes) != 0 {
		t.Errorf("a skipped plan moved the snapshot: %+v writes=%d", snap, len(f.writes))
	}
	// Refused: the persistent snapshot hook fails, nothing is written.
	old := staticEth([]string{"192.0.2.7"}, []string{"255.255.255.0"}, []string{"192.0.2.1"}, []string{"192.0.2.53"})
	f.installWrite(t, app, old, satisfied)
	app.Apply.snapshot = func(configsvc.Plan, netcfg.Adapter) (string, error) { return "", errors.New("snapshot unavailable") }
	app.applyProfile(app.profiles[0])
	waitIdle(t, app)
	if snap, _ := app.currentSnapshot(); snap.Request.IPv4[0] != "192.0.2.5" || len(f.writes) != 0 || !strings.Contains(app.statusText(), "快照保存失败") {
		t.Errorf("a refused plan moved the snapshot: %+v writes=%d status=%q", snap, len(f.writes), app.statusText())
	}
	app.Apply.snapshot = nil
	// Drifted: the live read differs from the plan's sample.
	drifted := staticEth([]string{"192.0.2.8"}, []string{"255.255.255.0"}, []string{"192.0.2.1"}, []string{"192.0.2.53"})
	f.install(t, app, old, drifted, satisfied)
	app.applyProfile(app.profiles[0])
	waitIdle(t, app)
	if snap, _ := app.currentSnapshot(); snap.Request.IPv4[0] != "192.0.2.5" || len(f.writes) != 0 || !strings.Contains(app.statusText(), "请重新预览") {
		t.Errorf("a drifted plan moved the snapshot: %+v writes=%d status=%q", snap, len(f.writes), app.statusText())
	}
	// The retry re-reads live and succeeds: the snapshot is now the
	// pre-write state.
	f.install(t, app, drifted, drifted, satisfied)
	app.applyProfile(app.profiles[0])
	waitIdle(t, app)
	if snap, _ := app.currentSnapshot(); snap.Request.IPv4[0] != "192.0.2.8" || len(f.writes) != 1 || !strings.HasPrefix(app.statusText(), "✓ 已应用方案") {
		t.Errorf("the write did not update the snapshot: %+v writes=%d status=%q", snap, len(f.writes), app.statusText())
	}
}

// TestNothingToDoIsReadLive checks that the UI cache saying "already
// satisfied" never skips the live read: the plan is frozen against the
// machine, and a difference there opens the preview instead of a success.
func TestNothingToDoIsReadLive(t *testing.T) {
	app, f, _ := dialogApp(t)
	var seen []configsvc.Plan
	app.Apply.confirm = func(j applyJob) { seen = append(seen, j.plan) }
	// The cache holds the target; the machine holds something else.
	useAdapters(app, []netcfg.Adapter{staticEth([]string{"192.0.2.10"}, []string{"255.255.255.0"}, []string{"192.0.2.1"}, []string{"192.0.2.53"})})
	old := staticEth([]string{"192.0.2.7"}, []string{"255.255.255.0"}, []string{"192.0.2.1"}, []string{"192.0.2.53"})
	f.install(t, app, old)
	app.applyProfile(app.profiles[0])
	waitIdle(t, app)
	if len(seen) != 1 || seen[0].NothingToDo || seen[0].Live.IPv4[0] != "192.0.2.7" || strings.Contains(app.statusText(), "已符合目标") {
		t.Errorf("the cache decided: seen=%d status=%q", len(seen), app.statusText())
	}
	// The machine agrees with the cache: reported, nothing written.
	f.install(t, app, satisfiedEth())
	app.applyProfile(app.profiles[0])
	waitIdle(t, app)
	if len(seen) != 1 || len(f.writes) != 0 || !strings.HasPrefix(app.statusText(), "✓ [以太网] 已符合目标") {
		t.Errorf("satisfied on the machine: seen=%d writes=%d status=%q", len(seen), len(f.writes), app.statusText())
	}
	// The adapter is gone: no plan, no write.
	f.install(t, app, netcfg.Adapter{Name: "WLAN", GUID: "wlan", Up: true})
	app.applyProfile(app.profiles[0])
	waitIdle(t, app)
	if len(seen) != 1 || !strings.Contains(app.statusText(), "未出现在列表中") {
		t.Errorf("missing adapter: seen=%d status=%q", len(seen), app.statusText())
	}
}

func satisfiedEth() netcfg.Adapter {
	return staticEth([]string{"192.0.2.10"}, []string{"255.255.255.0"}, []string{"192.0.2.1"}, []string{"192.0.2.53"})
}

// TestDHCPHistoryErrorShownEveryTime checks that a DHCP history save
// failure is reported beside the configuration's success each time it
// happens, repeated or not.
func TestDHCPHistoryErrorShownEveryTime(t *testing.T) {
	fastWaits(t)
	old := staticEth([]string{"192.0.2.7"}, []string{"255.255.255.0"}, nil, nil)
	app := newTestApp(t)
	useAdapters(app, []netcfg.Adapter{old})
	app.host = hostsys.Info{Name: "PC", Workgroup: "WG"}
	lease := leaseEth("192.0.2.30")
	f := &fakeSystem{}
	f.installWrite(t, app, old, leaseEth("192.0.2.7"), lease)
	if err := os.MkdirAll(app.store.DHCPHistoryPath(), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(app.store.DHCPHistoryPath()) })
	for i := 0; i < 2; i++ {
		// Each round switches a static adapter again (the machine went back
		// to the old state between rounds), so each round writes, verifies and
		// tries to record the lease.
		useAdapters(app, []netcfg.Adapter{old})
		f.installWrite(t, app, old, leaseEth("192.0.2.7"), lease)
		app.applyDHCP()
		waitIdle(t, app)
		got := app.statusText()
		if !strings.HasPrefix(got, "✓ 已恢复 [以太网] 自动获取，已切换为自动获取（已验证），") || !strings.Contains(got, "；保存 DHCP 历史失败") {
			t.Errorf("round %d: status = %q", i, got)
		}
	}
}
