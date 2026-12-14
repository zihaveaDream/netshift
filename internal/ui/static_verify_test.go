package ui

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"netshift/internal/configsvc"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/store"
)

// These tests run the static apply paths against a simulated write and a
// scripted read-back: nothing reaches netsh, nothing is read from the
// machine, and the outcome the status bar shows is checked against what the
// read-back said. Only a fully verified write is a success: it gets the check
// mark, the log entry and the use count; a partially verified, unverified,
// unconfirmed, timed-out or cancelled one gets neither.

// fakeSystem replaces the write and the read-back boundaries for one test
// and restores them at the end. write records every request it is given.
type fakeSystem struct {
	writes []netcfg.Request
	err    error // the write's error
}

func (f *fakeSystem) install(t *testing.T, a *App, samples ...netcfg.Adapter) {
	t.Helper()
	oldWrite, oldList, oldLimit, oldEvery := writeRequest, readbackList, staticPollLimit, staticPollEvery
	writeRequest = func(r netcfg.Request) ([]string, error) {
		f.writes = append(f.writes, r)
		return nil, f.err
	}
	calls := 0
	readbackList = func() ([]netcfg.Adapter, error) {
		i := calls
		if i >= len(samples) {
			i = len(samples) - 1
		}
		calls++
		return append([]netcfg.Adapter(nil), samples[i]), nil
	}
	// The waits end quickly; the read-back logic is the same.
	staticPollLimit, staticPollEvery = 150*time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() {
		writeRequest, readbackList, staticPollLimit, staticPollEvery = oldWrite, oldList, oldLimit, oldEvery
	})
}

// installWrite scripts a read-back around a write the way the apply path
// reads: the adapter's state before the write for the plan's live read and
// for the execution's own pre-write read (which must agree with the plan's
// sample, or the plan is drifted), then the after samples in order, the
// last one repeating. write records every request it is given.
func (f *fakeSystem) installWrite(t *testing.T, a *App, before netcfg.Adapter, after ...netcfg.Adapter) {
	t.Helper()
	samples := append([]netcfg.Adapter{before, before}, after...)
	f.install(t, a, samples...)
}

// waitIdle waits for every async job of a to finish.
func waitIdle(t *testing.T, a *App) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for a.busyNow() {
		if time.Now().After(deadline) {
			t.Fatal("the job did not finish")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// staticEth is a static 以太网 holding ips/masks, gateways and dns, under
// the test GUID every 以太网 sample of these tests carries (the plan's
// identity check compares GUIDs).
func staticEth(ips, masks, gateways, dns []string) netcfg.Adapter {
	ad := netcfg.Adapter{GUID: testGUID, Name: "以太网", MAC: "021A2B3C4D5E", Up: true, DHCP: false, IfType: 6,
		IPv4: ips, Masks: masks, Gateways: gateways, DNS: dns}
	// The real List reads the DNS source with the servers: a static adapter
	// carrying a manual list reads as mode manual. Tests that need an unread
	// source clear DNSMode explicitly.
	if len(dns) > 0 {
		ad.DNSMode = netcfg.DNSConfig{Mode: model.ModeManual, Servers: append([]string(nil), dns...)}
	}
	return ad
}

// testGUID is the GUID of the 以太网 the UI tests script.
const testGUID = "NIC-1"

func targetReq() netcfg.Request {
	return netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"},
		Gateways: []model.Gateway{{Addr: "192.168.1.1"}}, DNS: []string{"223.5.5.5", "114.114.114.114"}}
}

func appliedEth() netcfg.Adapter {
	return staticEth([]string{"192.168.1.10"}, []string{"255.255.255.0"}, []string{"192.168.1.1"}, []string{"223.5.5.5", "114.114.114.114"})
}

func logExists(a *App) bool {
	_, err := os.Stat(a.store.LogPath())
	return err == nil
}

// TestWaitAdapterStaticReturnsTheVerdict is the regression for the static
// wait discarding AwaitAdapter's result: a read-back that never shows the
// address must come back as a non-verified verdict, not as nothing.
func TestWaitAdapterStaticReturnsTheVerdict(t *testing.T) {
	app := newTestApp(t)
	old := staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, []string{"192.168.1.1"}, []string{"223.5.5.5", "114.114.114.114"})
	f := &fakeSystem{}
	f.install(t, app, old)
	useAdapters(app, []netcfg.Adapter{old})

	res := app.waitAdapterStatic(configsvc.FullTarget(targetReq()), false)
	// Mode, gateway and DNS already agree; the address does not and the old
	// one is extra: partial, and the wait ran to its limit.
	if res.Status != configsvc.StatusPartial || res.Superseded || !res.Found || res.Elapsed < 150*time.Millisecond {
		t.Errorf("never confirmed = %+v", res)
	}
	if res.Diff.Compared() != 5 || !strings.Contains(res.Summary(), "部分生效（3/5 项符合）：地址 目标 192.168.1.10/255.255.255.0，当前 无；地址 目标 无，当前 192.168.1.20/255.255.255.0（多出 1 个地址）") {
		t.Errorf("summary = %q compared=%d", res.Summary(), res.Diff.Compared())
	}
	if res.gen == 0 || app.syncGen != res.gen {
		t.Errorf("the wait must carry the generation it ran under: gen=%d syncGen=%d", res.gen, app.syncGen)
	}

	// The state settles on the second sample: verified, and the UI holds the
	// new sample.
	f.install(t, app, old, appliedEth())
	useAdapters(app, []netcfg.Adapter{old})
	res = app.waitAdapterStatic(configsvc.FullTarget(targetReq()), false)
	if res.Status != configsvc.StatusVerified || res.Samples != 2 || res.Superseded {
		t.Errorf("settled = %+v", res)
	}
	if app.currentAdapter().CurrentIP() != "192.168.1.10" || app.adapterLabel != "以太网 (192.168.1.10)" {
		t.Errorf("the UI kept the old sample: %+v / %q", app.currentAdapter(), app.adapterLabel)
	}
	// overwriteForm reloads the form from the sample.
	res = app.waitAdapterStatic(configsvc.AddressTarget(targetReq()), true)
	if res.Status != configsvc.StatusVerified || app.Form.IP != "192.168.1.10" || app.Form.Gateway != "192.168.1.1" {
		t.Errorf("overwriteForm = %+v form %+v", res, app.Form)
	}
}

// TestWaitAdapterStaticSuperseded checks the generation guard: a newer sync
// cancels the wait, the result says so, and reportStatic then leaves the
// status bar and the log to the newer operation.
func TestWaitAdapterStaticSuperseded(t *testing.T) {
	app := newTestApp(t)
	old := staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, nil, nil)
	f := &fakeSystem{}
	f.install(t, app, old)
	useAdapters(app, []netcfg.Adapter{old})
	app.setStatus("新操作的状态")

	done := make(chan staticWait, 1)
	go func() { done <- app.waitAdapterStatic(configsvc.FullTarget(targetReq()), false) }()
	time.Sleep(20 * time.Millisecond)
	app.cancelAdapterSync()
	select {
	case res := <-done:
		if res.Status != configsvc.StatusCanceled || !res.Superseded {
			t.Errorf("superseded wait = %+v", res)
		}
		if msg, err := app.reportStatic(res, applyReport{done: "x", log: "x"}); msg != "" || err != nil {
			t.Errorf("reportStatic returned %q, %v for a superseded wait", msg, err)
		}
	case <-time.After(time.Second):
		t.Fatal("the wait did not stop when superseded")
	}
	if got := app.statusText(); got != "新操作的状态" {
		t.Errorf("status = %q, want the newer operation's", got)
	}
	if logExists(app) {
		t.Error("a superseded wait wrote a log entry")
	}
}

// bareApp is an app with no window and no machine read: only the adapters
// the test installs, for the tests that check what waitAdapterStatic hands
// to the UI.
func bareApp(t *testing.T, list []netcfg.Adapter) *App {
	t.Helper()
	app := &App{store: store.New(t.TempDir())}
	useAdapters(app, list)
	return app
}

// TestWaitAdapterStaticKeepsTheUIOnLateAndUnfoundResults checks what the
// static wait hands to the UI at the end: only a timely sample that lists
// the adapter. A read that comes back after the deadline (the coordinator's
// case: a 65 ms read under a 10 ms limit), a read cut short by a
// cancellation, a latest read that failed or that no longer lists the
// adapter leaves the UI what it had; a partial sample that arrived in time
// is shown, as the truth at the end of the wait.
func TestWaitAdapterStaticKeepsTheUIOnLateAndUnfoundResults(t *testing.T) {
	old := appliedEth()
	old.IPv4 = []string{"192.0.2.2"}
	target := configsvc.FullTarget(targetReq())
	install := func(t *testing.T, app *App, readback func() ([]netcfg.Adapter, error)) {
		t.Helper()
		oldList, oldLimit, oldEvery := readbackList, staticPollLimit, staticPollEvery
		readbackList, staticPollLimit, staticPollEvery = readback, 10*time.Millisecond, 2*time.Millisecond
		t.Cleanup(func() { readbackList, staticPollLimit, staticPollEvery = oldList, oldLimit, oldEvery })
	}
	unchanged := func(t *testing.T, app *App) {
		t.Helper()
		if got := app.currentAdapter().CurrentIP(); got != "192.0.2.2" || app.adapter != "以太网" || app.Form.IP != "" {
			t.Errorf("the UI moved to %q / adapter %q / form %q, want 192.0.2.2 untouched", got, app.adapter, app.Form.IP)
		}
	}

	t.Run("late read", func(t *testing.T) {
		app := bareApp(t, []netcfg.Adapter{old})
		install(t, app, func() ([]netcfg.Adapter, error) {
			time.Sleep(65 * time.Millisecond)
			return []netcfg.Adapter{appliedEth()}, nil
		})
		res := app.waitAdapterStatic(target, true)
		// The late sample is kept for diagnosis (Found), but is not showable.
		if !res.Late || res.Status != configsvc.StatusTimeout || !res.Found || res.Showable() {
			t.Errorf("verdict = %+v, want a late timeout that is not showable", res)
		}
		unchanged(t, app)
	})

	t.Run("cancelled during the read", func(t *testing.T) {
		app := bareApp(t, []netcfg.Adapter{old})
		install(t, app, func() ([]netcfg.Adapter, error) {
			// Cancelled from inside the read, which then completes normally.
			app.cancelAdapterSync()
			return []netcfg.Adapter{appliedEth()}, nil
		})
		res := app.waitAdapterStatic(target, true)
		if res.Status != configsvc.StatusCanceled || !res.Late || !res.Superseded || res.Showable() {
			t.Errorf("verdict = %+v, want a cancelled, superseded wait", res)
		}
		unchanged(t, app)
	})

	t.Run("latest read failed, older sample only", func(t *testing.T) {
		app := bareApp(t, []netcfg.Adapter{old})
		calls := 0
		install(t, app, func() ([]netcfg.Adapter, error) {
			calls++
			if calls == 1 {
				// In time, partial: the UI is shown it as the wait goes.
				return []netcfg.Adapter{staticEth([]string{"192.168.1.10"}, []string{"255.255.255.0"}, []string{"192.168.1.254"}, []string{"223.5.5.5", "114.114.114.114"})}, nil
			}
			if calls == 2 {
				// The UI changes meanwhile (a refresh of its own); the wait's
				// final old list must not put its earlier sample back.
				app.adapters[0].IPv4 = []string{"198.51.100.1"}
			}
			return nil, errors.New("read failed")
		})
		res := app.waitAdapterStatic(target, true)
		if res.Status != configsvc.StatusUnknown || res.LatestOK || res.Found || !res.Seen || res.Failed == 0 || res.Showable() {
			t.Errorf("verdict = %+v, want unknown on a failed latest read", res)
		}
		if got := app.currentAdapter().CurrentIP(); got != "198.51.100.1" {
			t.Errorf("the wait's old sample %q was handed to the UI over its own state", got)
		}
	})

	t.Run("adapter missing from the latest read", func(t *testing.T) {
		app := bareApp(t, []netcfg.Adapter{old, {Name: "WLAN", Up: true, DHCP: true, IfType: 71}})
		install(t, app, func() ([]netcfg.Adapter, error) {
			return []netcfg.Adapter{{Name: "WLAN", Up: true, DHCP: true, IfType: 71}}, nil
		})
		res := app.waitAdapterStatic(target, false)
		if res.Status != configsvc.StatusUnknown || res.Seen || res.Found || res.Showable() {
			t.Errorf("verdict = %+v, want unknown with the adapter never listed", res)
		}
		unchanged(t, app)
	})

	t.Run("partial sample in time is shown", func(t *testing.T) {
		app := bareApp(t, []netcfg.Adapter{old})
		install(t, app, func() ([]netcfg.Adapter, error) {
			return []netcfg.Adapter{staticEth([]string{"192.168.1.10"}, []string{"255.255.255.0"}, []string{"192.168.1.254"}, []string{"223.5.5.5", "114.114.114.114"})}, nil
		})
		res := app.waitAdapterStatic(target, true)
		if res.Status != configsvc.StatusPartial || !res.Showable() || res.Late {
			t.Errorf("verdict = %+v, want an in-time partial that is showable", res)
		}
		if got := app.currentAdapter(); got.CurrentIP() != "192.168.1.10" || got.Gateways[0] != "192.168.1.254" || app.Form.IP != "192.168.1.10" {
			t.Errorf("the UI did not take the in-time sample: %+v / form %q", got, app.Form.IP)
		}
	})

	t.Run("verified sample is shown", func(t *testing.T) {
		app := bareApp(t, []netcfg.Adapter{old})
		install(t, app, func() ([]netcfg.Adapter, error) { return []netcfg.Adapter{appliedEth()}, nil })
		res := app.waitAdapterStatic(target, true)
		if res.Status != configsvc.StatusVerified || !res.Showable() {
			t.Errorf("verdict = %+v", res)
		}
		if got := app.currentAdapter(); got.CurrentIP() != "192.168.1.10" || app.Form.IP != "192.168.1.10" {
			t.Errorf("the UI did not take the verified sample: %+v / form %q", got, app.Form.IP)
		}
	})
}

// TestReportStaticRechecksGenerationOnTheUIThread checks the guard that
// matters after the report is queued: a newer sync started between the
// verdict and the callback running leaves the status bar, the log and the
// use count to that newer operation.
func TestReportStaticRechecksGenerationOnTheUIThread(t *testing.T) {
	app := newTestApp(t)
	useAdapters(app, []netcfg.Adapter{appliedEth()})
	app.profiles = []model.Profile{{Name: "办公室", Adapter: "以太网"}}
	f := &fakeSystem{}
	f.install(t, app, appliedEth())
	app.setStatus("之前的状态")

	res := app.waitAdapterStatic(configsvc.FullTarget(targetReq()), false)
	if res.Status != configsvc.StatusVerified || res.Superseded {
		t.Fatalf("wait = %+v", res)
	}
	r := applyReport{done: "已应用方案 办公室", log: "log entry", onVerified: func() error { return app.countProfileUse("办公室") }}

	// A newer sync before the callback runs: nothing happens.
	app.cancelAdapterSync()
	app.staticShow(res, r)()
	if got := app.statusText(); got != "之前的状态" {
		t.Errorf("a stale callback overwrote the status: %q", got)
	}
	if logExists(app) || app.profiles[0].Usage != 0 {
		t.Errorf("a stale callback logged=%v or counted=%d", logExists(app), app.profiles[0].Usage)
	}

	// The same report under the current generation: status, log and count.
	res = app.waitAdapterStatic(configsvc.FullTarget(targetReq()), false)
	app.staticShow(res, r)()
	if got := app.statusText(); !strings.HasPrefix(got, "✓ 已应用方案 办公室，已验证：") || !strings.HasSuffix(got, "；network_config.log 已记录") {
		t.Errorf("status = %q", got)
	}
	if !logExists(app) || app.profiles[0].Usage != 1 {
		t.Errorf("logged=%v usage=%d", logExists(app), app.profiles[0].Usage)
	}
	// reportStatic itself does the first check; the callback it posts does
	// the second, so a report built while current and run while stale does
	// nothing either.
	res = app.waitAdapterStatic(configsvc.FullTarget(targetReq()), false)
	show := app.staticShow(res, r)
	app.cancelAdapterSync()
	show()
	if app.profiles[0].Usage != 1 {
		t.Errorf("usage = %d, want 1 (the stale run counted again)", app.profiles[0].Usage)
	}
}

// TestExecuteApplyReqReportsWhatTheReadbackSaw is the regression for the
// apply path reporting a bare success and writing the log whatever the
// read-back said: the log and the check mark now follow the verdict.
func TestExecuteApplyReqReportsWhatTheReadbackSaw(t *testing.T) {
	app := newTestApp(t)
	useAdapters(app, []netcfg.Adapter{staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, nil, nil)})
	app.Form = Form{Mode: 1, IP: "192.168.1.10", Mask: "255.255.255.0", Gateway: "192.168.1.1", DNS1: "223.5.5.5", DNS2: "114.114.114.114"}
	req := targetReq()
	profile := app.buildFullProfile("办公室", "北京")

	// Never confirmed: the write ran, no log, no check mark, the old
	// address is named.
	f := &fakeSystem{}
	f.install(t, app, staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, nil, nil))
	app.executeApplyReq(req, profile)
	waitIdle(t, app)
	if len(f.writes) != 1 || f.writes[0].IPv4[0] != "192.168.1.10" {
		t.Fatalf("writes = %+v", f.writes)
	}
	got := app.statusText()
	if !strings.HasPrefix(got, "✗ 已写入 [以太网]，未生效") && !strings.HasPrefix(got, "⚠ 已写入 [以太网]，部分生效") {
		t.Errorf("status = %q", got)
	}
	if !strings.Contains(got, "地址 目标 192.168.1.10/255.255.255.0，当前 无") || !strings.Contains(got, "未记录日志") {
		t.Errorf("status = %q", got)
	}
	if logExists(app) {
		t.Error("an unconfirmed write was logged")
	}
	if _, ok := app.currentSnapshot(); !ok {
		t.Error("the snapshot was not captured before the write")
	}

	// Confirmed: check mark, the verified values, the log entry.
	f = &fakeSystem{}
	f.install(t, app, staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, nil, nil), appliedEth())
	app.executeApplyReq(req, profile)
	waitIdle(t, app)
	want := "✓ 已应用配置到 [以太网]，已验证：静态；地址 192.168.1.10/255.255.255.0；网关 192.168.1.1；DNS 223.5.5.5, 114.114.114.114；network_config.log 已记录"
	if got := app.statusText(); got != want {
		t.Errorf("status = %q\nwant     %q", got, want)
	}
	logged, err := os.ReadFile(app.store.LogPath())
	if err != nil || !strings.Contains(string(logged), "IP地址：192.168.1.10") || !strings.Contains(string(logged), "首选 DNS：223.5.5.5") {
		t.Errorf("log = %q, %v", logged, err)
	}

	// The read-back cannot see the adapter: the plan's identity check now
	// refuses before any write (the old line said 已写入 and read back
	// unknown; nothing is written to an adapter the list does not have).
	f = &fakeSystem{}
	f.install(t, app, netcfg.Adapter{Name: "WLAN", Up: true})
	app.executeApplyReq(req, profile)
	waitIdle(t, app)
	if got := app.statusText(); got != "✗ 网卡 [以太网] 未出现在列表中，未执行任何写入" {
		t.Errorf("status = %q", got)
	}

	// The write itself fails: the outcome names the failing write and that
	// nothing was logged. The cache goes back to the pre-write state first,
	// as the plan's sample must agree with the execution's live read.
	useAdapters(app, []netcfg.Adapter{staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, nil, nil)})
	f = &fakeSystem{err: errors.New("netsh 失败")}
	f.install(t, app, staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, nil, nil), appliedEth())
	app.executeApplyReq(req, profile)
	waitIdle(t, app)
	if got := app.statusText(); got != "✗ 完整配置 失败：netsh 失败；未记录日志" {
		t.Errorf("status = %q", got)
	}
}

// TestExecuteApplyReqStaticWithoutDNSIsOnlyPartiallyVerified checks the
// static request with no DNS servers: netsh hands DNS to DHCP, which the
// adapter list cannot confirm, so the addresses being in effect is reported
// as a partial verification, not a success, and neither log nor anything
// else follows.
func TestExecuteApplyReqStaticWithoutDNSIsOnlyPartiallyVerified(t *testing.T) {
	app := newTestApp(t)
	useAdapters(app, []netcfg.Adapter{staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, nil, nil)})
	app.Form = Form{Mode: 1, IP: "192.168.1.10", Mask: "255.255.255.0", Gateway: "192.168.1.1"}
	req := netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}, Gateways: []model.Gateway{{Addr: "192.168.1.1"}}}
	profile := app.buildFullProfile("办公室", "北京")
	// Windows lists the lease's servers on the static adapter; they must not
	// be compared with the empty target, and the source stays unverified.
	// The fixture explicitly has no source reading (the old List could not
	// read one), so the automatic source is unverified rather than manual.
	dhcpDNS := staticEth([]string{"192.168.1.10"}, []string{"255.255.255.0"}, []string{"192.168.1.1"}, []string{"192.168.1.1", "114.114.114.114"})
	dhcpDNS.DNSMode = netcfg.DNSConfig{}
	f := &fakeSystem{}
	f.install(t, app, staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, nil, nil), dhcpDNS)
	app.executeApplyReq(req, profile)
	waitIdle(t, app)
	want := "⚠ 已写入 [以太网]，部分验证：已确认 静态；地址 192.168.1.10/255.255.255.0；网关 192.168.1.1；未验证：DNS 来源 自动获取（DNS 来源未读取，无法确认已改为自动获取）；未记录日志"
	if got := app.statusText(); got != want {
		t.Errorf("status = %q\nwant     %q", got, want)
	}
	if logExists(app) {
		t.Error("a partially verified write was logged")
	}
}

// TestExecuteApplyReqReportsLogFailureSeparately checks that a verified
// write whose log cannot be written is still reported as verified, with the
// log failure named on its own.
func TestExecuteApplyReqReportsLogFailureSeparately(t *testing.T) {
	app := newTestApp(t)
	useAdapters(app, []netcfg.Adapter{staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, nil, nil)})
	// A directory where the log file should be makes the append fail.
	if err := os.MkdirAll(app.store.LogPath(), 0o755); err != nil {
		t.Fatal(err)
	}
	f := &fakeSystem{}
	f.install(t, app, staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, nil, nil), appliedEth())
	app.executeApplyReq(targetReq(), app.buildFullProfile("办公室", "北京"))
	waitIdle(t, app)
	got := app.statusText()
	if !strings.HasPrefix(got, "✓ 已应用配置到 [以太网]，已验证：") || !strings.Contains(got, "network_config.log 写入失败：") {
		t.Errorf("status = %q", got)
	}
}

// TestApplyProfileCountsUseOnlyWhenVerified checks that a profile's use
// count, like its log entry, follows the read-back and not netsh's exit.
func TestApplyProfileCountsUseOnlyWhenVerified(t *testing.T) {
	app := newTestApp(t)
	useAdapters(app, []netcfg.Adapter{staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, nil, nil)})
	app.profiles = []model.Profile{{Name: "办公室", Location: "北京", Adapter: "以太网", IPv4: []string{"192.168.1.10"},
		Masks: []string{"255.255.255.0"}, Gateways: []model.Gateway{{Addr: "192.168.1.1"}}, DNS: []string{"223.5.5.5", "114.114.114.114"}}}

	f := &fakeSystem{}
	f.install(t, app, staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, []string{"192.168.1.254"}, []string{"223.5.5.5", "114.114.114.114"}))
	app.applyProfile(app.profiles[0])
	waitIdle(t, app)
	if got := app.statusText(); !strings.HasPrefix(got, "⚠ 已写入 [以太网]，部分生效（2/5 项符合）：地址 目标 192.168.1.10/255.255.255.0，当前 无") ||
		!strings.Contains(got, "网关 目标 192.168.1.1，当前 192.168.1.254") {
		t.Errorf("status = %q", got)
	}
	if app.profiles[0].Usage != 0 || logExists(app) {
		t.Errorf("an unconfirmed profile counted as used: usage=%d log=%v", app.profiles[0].Usage, logExists(app))
	}

	// A profile without DNS servers only verifies in part: no count, no log.
	// The fixture keeps the source unread, so the legacy automatic DNS target
	// is unverified rather than a known manual source.
	app.profiles[0].DNS = nil
	leak := staticEth([]string{"192.168.1.10"}, []string{"255.255.255.0"}, []string{"192.168.1.1"}, []string{"192.168.1.1"})
	leak.DNSMode = netcfg.DNSConfig{}
	f = &fakeSystem{}
	f.install(t, app, leak)
	app.applyProfile(app.profiles[0])
	waitIdle(t, app)
	if got := app.statusText(); !strings.HasPrefix(got, "⚠ 已写入 [以太网]，部分验证：已确认 静态；地址 192.168.1.10/255.255.255.0；网关 192.168.1.1；未验证：DNS 来源 自动获取") ||
		!strings.HasSuffix(got, "；未记录日志") {
		t.Errorf("status = %q", got)
	}
	if app.profiles[0].Usage != 0 || logExists(app) {
		t.Errorf("a partially verified profile counted as used: usage=%d log=%v", app.profiles[0].Usage, logExists(app))
	}

	// A fully readable profile: verified, counted and logged. The read-back
	// scripts the state before the write (twice: the plan's live read and the
	// execution's), then the applied one.
	app.profiles[0].DNS = []string{"223.5.5.5", "114.114.114.114"}
	f = &fakeSystem{}
	f.installWrite(t, app, staticEth([]string{"192.168.1.10"}, []string{"255.255.255.0"}, []string{"192.168.1.1"}, []string{"192.168.1.1"}), appliedEth())
	app.applyProfile(app.profiles[0])
	waitIdle(t, app)
	if got := app.statusText(); !strings.HasPrefix(got, "✓ 已应用方案 办公室，已验证：") {
		t.Errorf("status = %q", got)
	}
	if app.profiles[0].Usage != 1 || !logExists(app) {
		t.Errorf("verified profile: usage=%d log=%v", app.profiles[0].Usage, logExists(app))
	}
	if len(f.writes) != 1 || f.writes[0].DNS[0] != "223.5.5.5" || f.writes[0].IPv4[0] != "192.168.1.10" {
		t.Errorf("write = %+v", f.writes)
	}
	// The count reached the file.
	saved, err := app.store.Load()
	if err != nil || len(saved) != 1 || saved[0].Usage != 1 {
		t.Errorf("saved profiles = %+v, %v", saved, err)
	}
}

// TestCountProfileUseSavesBeforeReplacing checks the use count's failure
// protection: the app's list changes only once the file holds the new count,
// a failed save leaves it as it was and is reported, and the status bar
// shows that report next to a verified outcome.
func TestCountProfileUseSavesBeforeReplacing(t *testing.T) {
	app := newTestApp(t)
	app.profiles = []model.Profile{{Name: "A", Usage: 0}, {Name: "B", Usage: 2}}
	if err := app.store.Save(app.profiles); err != nil {
		t.Fatal(err)
	}
	before := append([]model.Profile(nil), app.profiles...)

	// A directory where the temporary file should be makes the save fail.
	if err := os.MkdirAll(filepath.Join(app.store.Dir, store.ProfileFile+".tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	err := app.countProfileUse("A")
	if err == nil || !strings.Contains(err.Error(), "方案 A 的使用次数未能保存") {
		t.Errorf("save failure = %v", err)
	}
	if len(app.profiles) != 2 || !reflect.DeepEqual(app.profiles, before) {
		t.Errorf("the list changed although the save failed: %+v", app.profiles)
	}
	loaded, _ := app.store.Load()
	if len(loaded) != 2 || loaded[0].Name != "B" || loaded[0].Usage != 2 || loaded[1].Usage != 0 {
		t.Errorf("file changed: %+v", loaded)
	}
	// The failure is reported on its own after a verified outcome.
	line := staticStatusLine(configsvc.Result{Status: configsvc.StatusVerified, AdapterName: "以太网", Diff: configsvc.Compare(configsvc.FullTarget(targetReq()), appliedEth())},
		applyReport{done: "已应用方案 A", log: "x"}, nil, err)
	if !strings.HasPrefix(line, "✓ 已应用方案 A，已验证：") || !strings.HasSuffix(line, "；network_config.log 已记录；方案 A 的使用次数未能保存：") && !strings.Contains(line, "方案 A 的使用次数未能保存：") {
		t.Errorf("line = %q", line)
	}

	// With the way clear the count goes to the file first, then to the app.
	// (Save's own cleanup removed the blocking directory after its failure.)
	_ = os.RemoveAll(filepath.Join(app.store.Dir, store.ProfileFile+".tmp"))
	if err := app.countProfileUse("A"); err != nil {
		t.Fatal(err)
	}
	loaded, err = app.store.Load()
	if err != nil || len(loaded) != 2 {
		t.Fatalf("loaded = %+v, %v", loaded, err)
	}
	byName := map[string]int{}
	for _, p := range loaded {
		byName[p.Name] = p.Usage
	}
	if byName["A"] != 1 || byName["B"] != 2 {
		t.Errorf("file = %v", byName)
	}
	for _, p := range app.profiles {
		if p.Name == "A" && p.Usage != 1 {
			t.Errorf("app list = %+v", app.profiles)
		}
	}
	// An unknown profile is nothing to count, and no error either.
	if err := app.countProfileUse("无"); err != nil || len(app.profiles) != 2 {
		t.Errorf("unknown profile: %v %+v", err, app.profiles)
	}
}

// TestApplyCurrentPageVerifiesEachPage checks the page-only writes: the IP
// page reads back addresses and gateways, the gateway page the gateways
// (their metrics stay unverified), the DNS page the servers in order, and
// the DNS page set to automatic says it cannot verify the source instead of
// pretending to.
func TestApplyCurrentPageVerifiesEachPage(t *testing.T) {
	app := newTestApp(t)
	old := staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, []string{"192.168.1.254"}, []string{"114.114.114.114", "223.5.5.5"})
	useAdapters(app, []netcfg.Adapter{old})

	// IP page: the address lands, the gateway stays the old one.
	app.Adv.Tab = 0
	app.Adv.IPs = []AddressRow{{Value: "192.168.1.10", Mask: "255.255.255.0"}}
	app.Adv.GWs = []AddressRow{{Value: "192.168.1.1"}}
	f := &fakeSystem{}
	f.install(t, app, staticEth([]string{"192.168.1.10"}, []string{"255.255.255.0"}, []string{"192.168.1.254"}, []string{"114.114.114.114", "223.5.5.5"}))
	ran := 0
	oldAddrWrite := writeAddress
	writeAddress = func(r netcfg.Request) ([]string, error) { ran++; return nil, nil }
	t.Cleanup(func() { writeAddress = oldAddrWrite })
	app.applyCurrentPage(app.currentAdapter())
	waitIdle(t, app)
	if ran != 1 {
		t.Fatalf("address page wrote %d times", ran)
	}
	got := app.statusText()
	if !strings.HasPrefix(got, "⚠ 已写入 [以太网]，部分生效（2/3 项符合）：网关 目标 192.168.1.1，当前 192.168.1.254") {
		t.Errorf("ip page status = %q", got)
	}
	if strings.Contains(got, "DNS") {
		t.Errorf("the IP page must not judge DNS: %q", got)
	}

	// Gateway page: the gateway lands, its metric cannot be read, so the
	// outcome is a partial verification and not a success.
	app.Adv.Tab = 1
	app.Adv.GWs = []AddressRow{{Value: "192.168.1.1", Metric: "5"}}
	f.install(t, app, staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, []string{"192.168.1.1"}, []string{"114.114.114.114", "223.5.5.5"}))
	ran = 0
	oldGwWrite := writeGateway
	writeGateway = func(string, []model.Gateway) ([]string, error) { ran++; return nil, nil }
	t.Cleanup(func() { writeGateway = oldGwWrite })
	app.applyCurrentPage(app.currentAdapter())
	waitIdle(t, app)
	if ran != 1 {
		t.Fatalf("gateway page wrote %d times", ran)
	}
	if got := app.statusText(); got != "⚠ 已写入 [以太网]，部分验证：已确认 网关 192.168.1.1；未验证：网关跃点数 192.168.1.1|5（网关跃点数未读取）" {
		t.Errorf("gateway page status = %q", got)
	}
	// A gateway without metric is fully verifiable; the adapter goes back to
	// the old gateway first (what the UI and the plan's live read see), then
	// the read-back shows the applied one.
	app.Adv.GWs = []AddressRow{{Value: "192.168.1.1"}}
	oldGw := staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, []string{"192.168.1.254"}, []string{"114.114.114.114", "223.5.5.5"})
	useAdapters(app, []netcfg.Adapter{oldGw})
	f.installWrite(t, app, oldGw, staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, []string{"192.168.1.1"}, []string{"114.114.114.114", "223.5.5.5"}))
	app.applyCurrentPage(app.currentAdapter())
	waitIdle(t, app)
	if got := app.statusText(); got != "✓ 已应用 1 个网关，已验证：网关 192.168.1.1" {
		t.Errorf("gateway page status = %q", got)
	}

	// DNS page with servers in an order the adapter does not hold. The mode
	// is explicit (the old fixture relied on the machine's initial DNS state):
	// manual with the listed servers.
	app.Adv.Tab = 2
	app.Form.DNSMode = model.ModeManual
	app.Adv.DNS = []AddressRow{{Value: "223.5.5.5"}, {Value: "114.114.114.114"}}
	ran = 0
	oldDNSRequestWrite := writeDNSRequest
	writeDNSRequest = func(netcfg.Request) ([]string, error) { ran++; return nil, nil }
	t.Cleanup(func() { writeDNSRequest = oldDNSRequestWrite })
	app.applyCurrentPage(app.currentAdapter())
	waitIdle(t, app)
	if ran != 1 {
		t.Fatalf("dns page wrote %d times", ran)
	}
	got = app.statusText()
	if !strings.HasPrefix(got, "✗ 已写入 [以太网]，未生效（0/1 项符合）：DNS 目标 223.5.5.5, 114.114.114.114，当前 114.114.114.114, 223.5.5.5（等待 ") ||
		!strings.HasSuffix(got, " 秒）") || strings.Contains(got, "日志") {
		t.Errorf("dns page status = %q", got)
	}

	// DNS page back to automatic: with the source unread (the old List
	// fixture this case pins), nothing can confirm it, said so, and not a
	// success. The rest of the live fixture keeps a known manual source,
	// which would instead report a source mismatch.
	unreadDNS := staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, []string{"192.168.1.1"}, []string{"114.114.114.114", "223.5.5.5"})
	unreadDNS.DNSMode = netcfg.DNSConfig{}
	useAdapters(app, []netcfg.Adapter{unreadDNS})
	f.install(t, app, unreadDNS)
	app.Form.DNSMode = model.ModeAuto
	app.Adv.DNS = nil
	app.applyCurrentPage(app.currentAdapter())
	waitIdle(t, app)
	if got := app.statusText(); got != "⚠ 已写入 [以太网]，未验证：DNS 来源 自动获取（DNS 来源未读取，无法确认已改为自动获取）" {
		t.Errorf("dns auto status = %q", got)
	}
}

// TestRollbackSnapshotVerifiesTheRestore checks the rollback path: the
// restored configuration is read back, the form is reloaded from it, and the
// log entry follows the verdict.
func TestRollbackSnapshotVerifiesTheRestore(t *testing.T) {
	app := newTestApp(t)
	before := staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, []string{"192.168.1.254"}, []string{"114.114.114.114"})
	// The DNS source is a separate reading (A2): with it read as manual the
	// rollback sets the servers back; unread, a restore leaves the DNS alone.
	before.DNSMode = netcfg.DNSConfig{Mode: model.ModeManual, Servers: []string{"114.114.114.114"}}
	useAdapters(app, []netcfg.Adapter{before})
	app.captureSnapshot("以太网")
	// The adapter now holds something else; the rollback puts it back.
	now := staticEth([]string{"192.168.1.10"}, []string{"255.255.255.0"}, nil, nil)
	app.adapters = []netcfg.Adapter{now}
	f := &fakeSystem{}
	f.installWrite(t, app, now, before)
	app.rollbackSnapshot()
	waitIdle(t, app)
	if len(f.writes) != 1 || f.writes[0].IPv4[0] != "192.168.1.20" || f.writes[0].Gateways[0].Addr != "192.168.1.254" {
		t.Fatalf("rollback write = %+v", f.writes)
	}
	want := "✓ 已回退 [以太网] 至 192.168.1.20，已验证：静态；地址 192.168.1.20/255.255.255.0；网关 192.168.1.254；DNS 114.114.114.114；network_config.log 已记录"
	if got := app.statusText(); got != want {
		t.Errorf("status = %q\nwant     %q", got, want)
	}
	// overwriteForm: the form shows the restored configuration.
	if app.Form.IP != "192.168.1.20" || app.Form.Gateway != "192.168.1.254" || app.Form.DNS1 != "114.114.114.114" {
		t.Errorf("form after rollback = %+v", app.Form)
	}
	if logged, err := os.ReadFile(app.store.LogPath()); err != nil || !strings.Contains(string(logged), "IP地址：192.168.1.20") ||
		!strings.Contains(string(logged), "网关：192.168.1.254") {
		t.Errorf("log = %q, %v", logged, err)
	}
}

// TestStaticStatusLine checks the line for every verdict, the log part and
// the separate report of a failed use-count save.
func TestStaticStatusLine(t *testing.T) {
	target := configsvc.FullTarget(targetReq())
	live := appliedEth()
	diff := configsvc.Compare(target, live)
	partialDiff := configsvc.Compare(target, staticEth([]string{"192.168.1.10"}, []string{"255.255.255.0"}, []string{"192.168.1.254"}, []string{"223.5.5.5", "114.114.114.114"}))
	metricDiff := configsvc.Compare(configsvc.FullTarget(netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"},
		Gateways: []model.Gateway{{Addr: "192.168.1.1", Metric: 5}}, DNS: []string{"223.5.5.5"}}),
		staticEth([]string{"192.168.1.10"}, []string{"255.255.255.0"}, []string{"192.168.1.1"}, []string{"223.5.5.5"}))
	// The DNS source the old List could not read is explicitly unknown here:
	// back to automatic is then unverified, not a claimed success.
	unreadDNS := live
	unreadDNS.DNSMode = netcfg.DNSConfig{}
	autoDiff := configsvc.Compare(configsvc.DNSTarget("以太网", nil), unreadDNS)
	cases := []struct {
		name     string
		res      configsvc.Result
		rep      applyReport
		logErr   error
		countErr error
		want     string
	}{
		{"verified with log", configsvc.Result{Status: configsvc.StatusVerified, AdapterName: "以太网", Diff: diff},
			applyReport{done: "已应用配置到 [以太网]", log: "x"}, nil, nil,
			"✓ 已应用配置到 [以太网]，已验证：静态；地址 192.168.1.10/255.255.255.0；网关 192.168.1.1；DNS 223.5.5.5, 114.114.114.114；network_config.log 已记录"},
		{"verified, log fails", configsvc.Result{Status: configsvc.StatusVerified, AdapterName: "以太网", Diff: diff},
			applyReport{done: "已应用配置到 [以太网]", log: "x"}, errors.New("拒绝访问"), nil,
			"✓ 已应用配置到 [以太网]，已验证：静态；地址 192.168.1.10/255.255.255.0；网关 192.168.1.1；DNS 223.5.5.5, 114.114.114.114；network_config.log 写入失败：拒绝访问"},
		{"verified, use count fails", configsvc.Result{Status: configsvc.StatusVerified, AdapterName: "以太网", Diff: diff},
			applyReport{done: "已应用方案 办公室", log: "x"}, nil, errors.New("方案 办公室 的使用次数未能保存：拒绝访问"),
			"✓ 已应用方案 办公室，已验证：静态；地址 192.168.1.10/255.255.255.0；网关 192.168.1.1；DNS 223.5.5.5, 114.114.114.114；network_config.log 已记录；方案 办公室 的使用次数未能保存：拒绝访问"},
		{"partially verified, static without DNS", configsvc.Result{Status: configsvc.StatusPartialVerified, AdapterName: "以太网", Diff: metricDiff},
			applyReport{done: "x", log: "x"}, nil, nil,
			"⚠ 已写入 [以太网]，部分验证：已确认 静态；地址 192.168.1.10/255.255.255.0；网关 192.168.1.1；DNS 223.5.5.5；未验证：网关跃点数 192.168.1.1|5（网关跃点数未读取）；未记录日志"},
		{"partially verified, page without a log entry", configsvc.Result{Status: configsvc.StatusPartialVerified, AdapterName: "以太网", Diff: metricDiff},
			applyReport{done: "x"}, nil, nil,
			"⚠ 已写入 [以太网]，部分验证：已确认 静态；地址 192.168.1.10/255.255.255.0；网关 192.168.1.1；DNS 223.5.5.5；未验证：网关跃点数 192.168.1.1|5（网关跃点数未读取）"},
		{"unverified, DNS back to automatic", configsvc.Result{Status: configsvc.StatusUnverified, AdapterName: "以太网", Diff: autoDiff},
			applyReport{done: "已恢复自动获取 DNS"}, nil, nil,
			"⚠ 已写入 [以太网]，未验证：DNS 来源 自动获取（DNS 来源未读取，无法确认已改为自动获取）"},
		{"timed out", configsvc.Result{Status: configsvc.StatusTimeout, AdapterName: "以太网", Seen: true, Found: true, LatestOK: true, Sampled: true, Samples: 1, Adapter: live, Late: true, Diff: diff, Elapsed: 2500 * time.Millisecond},
			applyReport{done: "x", log: "x"}, nil, nil,
			"✗ 已写入 [以太网]，验证超时：期限后返回的读取已符合目标（静态；地址 192.168.1.10/255.255.255.0；网关 192.168.1.1；DNS 223.5.5.5, 114.114.114.114）；未记录日志"},
		{"canceled", configsvc.Result{Status: configsvc.StatusCanceled, AdapterName: "以太网"},
			applyReport{done: "x", log: "x"}, nil, nil, "已取消 [以太网] 的回读等待"},
		{"unknown", configsvc.Result{Status: configsvc.StatusUnknown, AdapterName: "以太网", Seen: true, Found: false, LatestOK: true, Sampled: true, Samples: 1},
			applyReport{done: "x", log: "x"}, nil, nil, "✗ 已写入 [以太网]，回读未知：网卡 [以太网] 不在最新列表中；未记录日志"},
		{"partial", configsvc.Result{Status: configsvc.StatusPartial, AdapterName: "以太网", Found: true, Adapter: live,
			Elapsed: 2500 * time.Millisecond, Diff: partialDiff},
			applyReport{done: "x", log: "x"}, nil, nil,
			"⚠ 已写入 [以太网]，部分生效（3/4 项符合）：网关 目标 192.168.1.1，当前 192.168.1.254（等待 2.5 秒）；未记录日志"},
		{"mismatch without a log entry", configsvc.Result{Status: configsvc.StatusMismatch, AdapterName: "以太网", Found: true, Adapter: live,
			Elapsed: 200 * time.Millisecond,
			Diff:    configsvc.Compare(configsvc.DNSTarget("以太网", []string{"223.5.5.5"}), staticEth(nil, nil, nil, []string{"114.114.114.114", "223.5.5.5"}))},
			applyReport{done: "x"}, nil, nil,
			"✗ 已写入 [以太网]，未生效（0/1 项符合）：DNS 目标 223.5.5.5，当前 114.114.114.114, 223.5.5.5（等待 0.2 秒）"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := staticStatusLine(tc.res, tc.rep, tc.logErr, tc.countErr); got != tc.want {
				t.Errorf("line = %q\nwant   %q", got, tc.want)
			}
		})
	}
	// Only the verified outcome counts as success; the marks follow.
	for s, want := range map[configsvc.Status]bool{
		configsvc.StatusVerified: true, configsvc.StatusPartialVerified: false, configsvc.StatusUnverified: false,
		configsvc.StatusTimeout: false, configsvc.StatusPartial: false, configsvc.StatusMismatch: false,
		configsvc.StatusUnknown: false, configsvc.StatusCanceled: false,
	} {
		if s.Success() != want {
			t.Errorf("%v.Success() = %v, want %v", s, s.Success(), want)
		}
	}
	// The file name in the line is the one the app writes.
	if store.LogFile != "network_config.log" {
		t.Errorf("LogFile = %q", store.LogFile)
	}
}
