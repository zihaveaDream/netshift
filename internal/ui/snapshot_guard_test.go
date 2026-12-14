package ui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/store"
)

// setupGuardApp is the shared fixture of the restore-guard regressions: a
// DNS-only change on a quiet adapter with trusted GUIDs and a fake clock.
func setupGuardApp(t *testing.T) (*App, string, netcfg.Adapter) {
	t.Helper()
	app := &App{store: store.New(t.TempDir()), snapshots: map[string]AdapterSnapshot{}, loaded: true, Snap: newSnapshotState()}
	fakeClock(app, time.Date(2026, 12, 14, 9, 0, 0, 0, time.Local))
	before := manualDNS(guided(guidEth, staticState("192.168.1.20", "192.0.2.53")), "192.0.2.53")
	after := manualDNS(guided(guidEth, staticState("192.168.1.20", "192.0.2.54")), "192.0.2.54")
	useAdapters(app, []netcfg.Adapter{after})
	id, err := app.SaveSnapshotBefore(before, model.ScopeDNS, "DNS", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.FinishSnapshot(id, after, "已验证"); err != nil {
		t.Fatal(err)
	}
	return app, id, after
}

func TestGuardSnapshotPersistFailureKeepsPending(t *testing.T) {
	app, id, _ := setupGuardApp(t)
	block := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(block, []byte("block"), 0o600); err != nil {
		t.Fatal(err)
	}
	app.store = store.New(block)
	if err := app.ScheduleRestore(id, 5, 0); err == nil {
		t.Fatal("expected persistence error")
	}
	if len(app.PendingRestores()) != 0 {
		t.Fatal("unsaved timer was armed in memory")
	}
}

func TestGuardFailedRestoreKeepsPending(t *testing.T) {
	app, id, after := setupGuardApp(t)
	f := &snapFake{err: errors.New("simulated write failure")}
	live := []netcfg.Adapter{after}
	installFake(t, app, f, &live, &live)
	if err := app.ScheduleRestore(id, 5, 0); err != nil {
		t.Fatal(err)
	}
	app.RestoreSnapshot(id, false)
	waitIdle(t, app)
	if len(f.writes) != 1 {
		t.Fatalf("expected one simulated write; got %d, status=%q", len(f.writes), app.statusText())
	}
	if r := f.writes[0]; r.AddressMode != model.ModeKeep || r.DNSMode != model.ModeManual || r.DHCP || len(r.IPv4) != 0 || len(r.Gateways) != 0 {
		t.Errorf("DNS-only restore also wrote address or gateways: %+v", r)
	}
	if len(app.PendingRestores()) == 0 {
		t.Error("failed restore dropped pending recovery")
	}
}

func TestGuardFailedExitKeepsPending(t *testing.T) {
	app, id, after := setupGuardApp(t)
	f := &snapFake{err: errors.New("simulated write failure")}
	live := []netcfg.Adapter{after}
	installFake(t, app, f, &live, &live)
	if err := app.ScheduleRestore(id, 0, 0); err != nil {
		t.Fatal(err)
	}
	quit := make(chan struct{}, 1)
	app.RequestQuit(func() { quit <- struct{}{} })
	app.ExitRestoreAll()
	waitIdle(t, app)
	if len(f.writes) != 1 || len(app.PendingRestores()) == 0 {
		t.Fatalf("failed exit should try once and retain pending; attempts=%d pending=%d status=%q", len(f.writes), len(app.PendingRestores()), app.statusText())
	}
	select {
	case <-quit:
		t.Fatal("quit despite failed restore")
	case <-time.After(200 * time.Millisecond):
	}
}

func TestGuardFinishRejectsForeignGUID(t *testing.T) {
	app, id, after := setupGuardApp(t)
	after.GUID = guidWlan
	if err := app.FinishSnapshot(id, after, "已验证"); err == nil {
		t.Error("accepted readback from a different GUID")
	}
}

func TestGuardForeignReadbackDuringRestore(t *testing.T) {
	app, id, after := setupGuardApp(t)
	live := []netcfg.Adapter{after}
	other := manualDNS(guided(guidWlan, staticState("192.168.1.20", "192.0.2.53")), "192.0.2.53")
	restored := []netcfg.Adapter{other}
	f := &snapFake{}
	installFake(t, app, f, &live, &restored)
	if err := app.ScheduleRestore(id, 5, 0); err != nil {
		t.Fatal(err)
	}
	app.RestoreSnapshot(id, false)
	waitIdle(t, app)
	if len(f.writes) != 1 || len(app.PendingRestores()) == 0 {
		t.Errorf("replacement adapter must not verify the restore: writes=%d pending=%d status=%s", len(f.writes), len(app.PendingRestores()), app.statusText())
	}
}

func TestGuardRestoreIdentityMismatchesKeepPending(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*netcfg.Adapter)
	}{
		{"guid lost", func(ad *netcfg.Adapter) { ad.GUID = "" }},
		{"name changed", func(ad *netcfg.Adapter) { ad.Name = "新以太网" }},
		{"index changed", func(ad *netcfg.Adapter) { ad.Index = 99 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, id, after := setupGuardApp(t)
			restored := manualDNS(guided(guidEth, staticState("192.168.1.20", "192.0.2.53")), "192.0.2.53")
			tc.mutate(&restored)
			live := []netcfg.Adapter{after}
			restoredList := []netcfg.Adapter{restored}
			f := &snapFake{}
			installFake(t, app, f, &live, &restoredList)
			if err := app.ScheduleRestore(id, 5, 0); err != nil {
				t.Fatal(err)
			}
			originalGUID := app.currentAdapter().GUID
			app.RestoreSnapshot(id, false)
			waitIdle(t, app)
			if len(f.writes) != 1 || len(app.PendingRestores()) == 0 {
				t.Fatalf("identity mismatch must keep recovery: writes=%d pending=%d status=%q", len(f.writes), len(app.PendingRestores()), app.statusText())
			}
			if strings.HasPrefix(app.statusText(), "✓") || !strings.Contains(app.statusText(), "身份失配") {
				t.Errorf("status does not name the identity failure: %q", app.statusText())
			}
			if app.currentAdapter().GUID != originalGUID {
				t.Errorf("UI refreshed with the replacement adapter: %+v", app.currentAdapter())
			}
			if _, err := os.Stat(app.store.LogPath()); !os.IsNotExist(err) {
				t.Errorf("an identity mismatch wrote a log entry: %v", err)
			}
			h, _ := app.historyFor(guidEth)
			if len(h.Entries) == 0 || h.Entries[0].After != nil || strings.Contains(h.Entries[0].Result, "已验证") {
				t.Errorf("an identity mismatch wrote an After or verified record: %+v", h.Entries[0])
			}
			if _, rec := app.recordOf(id); rec == nil || rec.Restore == nil || rec.Restore.Held == "" {
				t.Errorf("the pending plan is not held: %+v", rec)
			}
		})
	}
}

func TestGuardDNSRestoreVerification(t *testing.T) {
	newCase := func(t *testing.T, restored netcfg.Adapter, setup func(*App)) (*App, string, *snapFake) {
		t.Helper()
		app := &App{store: store.New(t.TempDir()), snapshots: map[string]AdapterSnapshot{}, loaded: true, Snap: newSnapshotState()}
		fakeClock(app, time.Date(2026, 12, 14, 9, 0, 0, 0, time.Local))
		before := autoDNS(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), "223.5.5.5")
		after := manualDNS(guided(guidEth, staticState("192.168.1.20", "192.0.2.54")), "192.0.2.54")
		useAdapters(app, []netcfg.Adapter{after})
		id := recordSnapshot(t, app, before, after, model.ScopeDNS, "已验证")
		if err := app.ScheduleRestore(id, 5, 0); err != nil {
			t.Fatal(err)
		}
		if setup != nil {
			setup(app)
		}
		live := []netcfg.Adapter{after}
		restoredList := []netcfg.Adapter{restored}
		f := &snapFake{}
		installFake(t, app, f, &live, &restoredList)
		app.RestoreSnapshot(id, false)
		waitIdle(t, app)
		return app, id, f
	}
	success := func(t *testing.T, app *App, f *snapFake) {
		t.Helper()
		if len(f.writes) != 1 || len(app.PendingRestores()) != 0 || !strings.HasPrefix(app.statusText(), "✓ 已恢复") {
			t.Errorf("verified DNS restore: writes=%d pending=%d status=%q", len(f.writes), len(app.PendingRestores()), app.statusText())
		}
		if _, err := os.Stat(app.store.LogPath()); err != nil {
			t.Errorf("verified DNS restore logged nothing: %v", err)
		}
	}
	failed := func(t *testing.T, app *App, f *snapFake, wantStatus string) {
		t.Helper()
		if len(f.writes) != 1 || len(app.PendingRestores()) == 0 || strings.HasPrefix(app.statusText(), "✓") {
			t.Errorf("unverified DNS restore: writes=%d pending=%d status=%q", len(f.writes), len(app.PendingRestores()), app.statusText())
		}
		if !strings.Contains(app.statusText(), wantStatus) {
			t.Errorf("status = %q, want %q", app.statusText(), wantStatus)
		}
		if _, err := os.Stat(app.store.LogPath()); !os.IsNotExist(err) {
			t.Errorf("unverified DNS restore wrote a log entry: %v", err)
		}
	}

	beforeAuto := autoDNS(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), "223.5.5.5")
	t.Run("source auto matches", func(t *testing.T) {
		app, _, f := newCase(t, beforeAuto, nil)
		success(t, app, f)
	})
	t.Run("source unread is unknown", func(t *testing.T) {
		restored := guided(guidEth, staticState("192.168.1.20", "223.5.5.5"))
		app, _, f := newCase(t, restored, nil)
		failed(t, app, f, "未验证")
	})
	t.Run("source manual is explicit mismatch", func(t *testing.T) {
		restored := manualDNS(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), "223.5.5.5")
		app, _, f := newCase(t, restored, nil)
		failed(t, app, f, "明确不符")
		if !strings.Contains(app.statusText(), "DNS 来源") {
			t.Errorf("mismatch does not name the DNS source: %q", app.statusText())
		}
	})
	t.Run("injected reader fills unknown source", func(t *testing.T) {
		restored := guided(guidEth, staticState("192.168.1.20", "223.5.5.5"))
		app, _, f := newCase(t, restored, func(app *App) {
			app.Snap.exec.readDNS = func(string) netcfg.DNSConfig {
				return netcfg.DNSConfig{Mode: model.ModeAuto, Servers: []string{"223.5.5.5"}}
			}
		})
		success(t, app, f)
	})
	t.Run("real adapter DNSMode wins over injected reader", func(t *testing.T) {
		restored := manualDNS(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), "223.5.5.5")
		app, _, f := newCase(t, restored, func(app *App) {
			app.Snap.exec.readDNS = func(string) netcfg.DNSConfig {
				return netcfg.DNSConfig{Mode: model.ModeAuto, Servers: []string{"223.5.5.5"}}
			}
		})
		failed(t, app, f, "明确不符")
	})
}

func TestGuardGatewayMetricVerification(t *testing.T) {
	newCase := func(t *testing.T, targetMetric int, actual func(*netcfg.Adapter)) (*App, string, *snapFake) {
		t.Helper()
		app := &App{store: store.New(t.TempDir()), snapshots: map[string]AdapterSnapshot{}, loaded: true, Snap: newSnapshotState()}
		fakeClock(app, time.Date(2026, 12, 14, 9, 0, 0, 0, time.Local))
		before := manualDNS(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), "223.5.5.5")
		before.Gateways = []string{"192.168.1.1"}
		before.GatewayMetrics = map[string]int{"192.168.1.1": targetMetric}
		after := before
		after.Gateways = []string{"192.168.1.254"}
		after.GatewayMetrics = map[string]int{"192.168.1.254": 0}
		useAdapters(app, []netcfg.Adapter{after})
		id := recordSnapshot(t, app, before, after, model.ScopeGateways, "已验证")
		if err := app.ScheduleRestore(id, 5, 0); err != nil {
			t.Fatal(err)
		}
		restored := before
		actual(&restored)
		live := []netcfg.Adapter{after}
		restoredList := []netcfg.Adapter{restored}
		f := &snapFake{}
		installFake(t, app, f, &live, &restoredList)
		app.RestoreSnapshot(id, false)
		waitIdle(t, app)
		return app, id, f
	}
	t.Run("known zero matches", func(t *testing.T) {
		app, _, f := newCase(t, 0, func(ad *netcfg.Adapter) { ad.GatewayMetrics = map[string]int{"192.168.1.1": 0} })
		if len(f.writes) != 1 || len(app.PendingRestores()) != 0 || !strings.HasPrefix(app.statusText(), "✓") {
			t.Errorf("known zero metric: writes=%d pending=%d status=%q", len(f.writes), len(app.PendingRestores()), app.statusText())
		}
	})
	t.Run("known zero differs from nonzero", func(t *testing.T) {
		app, _, f := newCase(t, 0, func(ad *netcfg.Adapter) { ad.GatewayMetrics = map[string]int{"192.168.1.1": 25} })
		if len(f.writes) != 1 || len(app.PendingRestores()) == 0 || !strings.Contains(app.statusText(), "明确不符") || !strings.Contains(app.statusText(), "网关跃点") {
			t.Errorf("zero mismatch: writes=%d pending=%d status=%q", len(f.writes), len(app.PendingRestores()), app.statusText())
		}
	})
	t.Run("positive metric matches", func(t *testing.T) {
		app, _, f := newCase(t, 25, func(ad *netcfg.Adapter) { ad.GatewayMetrics = map[string]int{"192.168.1.1": 25} })
		if len(f.writes) != 1 || len(app.PendingRestores()) != 0 || !strings.HasPrefix(app.statusText(), "✓") {
			t.Errorf("positive metric: writes=%d pending=%d status=%q", len(f.writes), len(app.PendingRestores()), app.statusText())
		}
	})
	t.Run("zero is a known mismatching value", func(t *testing.T) {
		app, _, f := newCase(t, 25, func(ad *netcfg.Adapter) { ad.GatewayMetrics = map[string]int{"192.168.1.1": 0} })
		if len(f.writes) != 1 || len(app.PendingRestores()) == 0 || !strings.Contains(app.statusText(), "明确不符") {
			t.Errorf("zero actual: writes=%d pending=%d status=%q", len(f.writes), len(app.PendingRestores()), app.statusText())
		}
	})
	t.Run("missing metric is unknown", func(t *testing.T) {
		app, _, f := newCase(t, 25, func(ad *netcfg.Adapter) { ad.GatewayMetrics = nil })
		if len(f.writes) != 1 || len(app.PendingRestores()) == 0 || strings.HasPrefix(app.statusText(), "✓") || !strings.Contains(app.statusText(), "未验证") || !strings.Contains(app.statusText(), "网关跃点") {
			t.Errorf("missing metric: writes=%d pending=%d status=%q", len(f.writes), len(app.PendingRestores()), app.statusText())
		}
	})
}

func TestGuardMetricRestoreVerification(t *testing.T) {
	newCase := func(t *testing.T, restoredMetric netcfg.InterfaceMetric, setup func(*App)) (*App, *snapFake) {
		t.Helper()
		app := &App{store: store.New(t.TempDir()), snapshots: map[string]AdapterSnapshot{}, loaded: true, Snap: newSnapshotState()}
		fakeClock(app, time.Date(2026, 12, 14, 9, 0, 0, 0, time.Local))
		before := manualDNS(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), "223.5.5.5")
		before.InterfaceMetric = netcfg.InterfaceMetric{Read: true, Automatic: netcfg.No, Value: 56}
		after := before
		after.InterfaceMetric = netcfg.InterfaceMetric{Read: true, Automatic: netcfg.No, Value: 9}
		useAdapters(app, []netcfg.Adapter{after})
		id := recordSnapshot(t, app, before, after, model.ScopeMetric, "已验证")
		if err := app.ScheduleRestore(id, 5, 0); err != nil {
			t.Fatal(err)
		}
		if setup != nil {
			setup(app)
		}
		restored := after
		restored.InterfaceMetric = restoredMetric
		live := []netcfg.Adapter{after}
		restoredList := []netcfg.Adapter{restored}
		f := &snapFake{}
		installFake(t, app, f, &live, &restoredList)
		app.RestoreSnapshot(id, false)
		waitIdle(t, app)
		return app, f
	}
	t.Run("adapter reading matches", func(t *testing.T) {
		app, f := newCase(t, netcfg.InterfaceMetric{Read: true, Automatic: netcfg.No, Value: 56}, nil)
		if len(f.writes) != 1 || len(app.PendingRestores()) != 0 || !strings.HasPrefix(app.statusText(), "✓") {
			t.Errorf("metric success: writes=%d pending=%d status=%q", len(f.writes), len(app.PendingRestores()), app.statusText())
		}
		if _, err := os.Stat(app.store.LogPath()); err != nil {
			t.Errorf("verified metric restore logged nothing: %v", err)
		}
	})
	t.Run("adapter reading differs", func(t *testing.T) {
		app, f := newCase(t, netcfg.InterfaceMetric{Read: true, Automatic: netcfg.No, Value: 9}, nil)
		if len(f.writes) != 1 || len(app.PendingRestores()) == 0 || !strings.Contains(app.statusText(), "明确不符") {
			t.Errorf("metric mismatch: writes=%d pending=%d status=%q", len(f.writes), len(app.PendingRestores()), app.statusText())
		}
	})
	t.Run("unread metric is unknown", func(t *testing.T) {
		app, f := newCase(t, netcfg.InterfaceMetric{}, nil)
		if len(f.writes) != 1 || len(app.PendingRestores()) == 0 || strings.HasPrefix(app.statusText(), "✓") || !strings.Contains(app.statusText(), "未验证") || !strings.Contains(app.statusText(), "跃点") {
			t.Errorf("metric unknown: writes=%d pending=%d status=%q", len(f.writes), len(app.PendingRestores()), app.statusText())
		}
	})
	t.Run("injected reader fills unread metric", func(t *testing.T) {
		app, f := newCase(t, netcfg.InterfaceMetric{}, func(app *App) {
			app.Snap.exec.readMetric = func(int) netcfg.InterfaceMetric {
				return netcfg.InterfaceMetric{Read: true, Automatic: netcfg.No, Value: 56}
			}
		})
		if len(f.writes) != 1 || len(app.PendingRestores()) != 0 || !strings.HasPrefix(app.statusText(), "✓") {
			t.Errorf("injected metric success: writes=%d pending=%d status=%q", len(f.writes), len(app.PendingRestores()), app.statusText())
		}
	})
	t.Run("automatic metric mismatch is explicit", func(t *testing.T) {
		app := &App{store: store.New(t.TempDir()), snapshots: map[string]AdapterSnapshot{}, loaded: true, Snap: newSnapshotState()}
		fakeClock(app, time.Date(2026, 12, 14, 9, 0, 0, 0, time.Local))
		before := manualDNS(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), "223.5.5.5")
		before.InterfaceMetric = netcfg.InterfaceMetric{Read: true, Automatic: netcfg.Yes, Value: 25}
		after := before
		after.InterfaceMetric = netcfg.InterfaceMetric{Read: true, Automatic: netcfg.No, Value: 9}
		useAdapters(app, []netcfg.Adapter{after})
		id := recordSnapshot(t, app, before, after, model.ScopeMetric, "已验证")
		if err := app.ScheduleRestore(id, 5, 0); err != nil {
			t.Fatal(err)
		}
		restored := after
		restored.InterfaceMetric = netcfg.InterfaceMetric{Read: true, Automatic: netcfg.No, Value: 25}
		live := []netcfg.Adapter{after}
		restoredList := []netcfg.Adapter{restored}
		f := &snapFake{}
		installFake(t, app, f, &live, &restoredList)
		app.RestoreSnapshot(id, false)
		waitIdle(t, app)
		if len(f.writes) != 1 || len(app.PendingRestores()) == 0 || !strings.Contains(app.statusText(), "明确不符") {
			t.Errorf("automatic metric mismatch: writes=%d pending=%d status=%q", len(f.writes), len(app.PendingRestores()), app.statusText())
		}
	})
}

func TestGuardRestoreCancelStopsLaterSteps(t *testing.T) {
	app := &App{store: store.New(t.TempDir()), snapshots: map[string]AdapterSnapshot{}, loaded: true, Snap: newSnapshotState()}
	fakeClock(app, time.Date(2026, 12, 14, 9, 0, 0, 0, time.Local))
	before := manualDNS(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), "223.5.5.5")
	before.InterfaceMetric = netcfg.InterfaceMetric{Read: true, Automatic: netcfg.No, Value: 56}
	after := manualDNS(guided(guidEth, staticState("192.168.1.20", "192.0.2.54")), "192.0.2.54")
	after.InterfaceMetric = netcfg.InterfaceMetric{Read: true, Automatic: netcfg.No, Value: 9}
	useAdapters(app, []netcfg.Adapter{after})
	id := recordSnapshot(t, app, before, after, model.ScopeMetric|model.ScopeDNS, "已验证")
	if err := app.ScheduleRestore(id, 5, 0); err != nil {
		t.Fatal(err)
	}
	oldWrite, oldList, oldLimit, oldEvery := writeRequest, readbackList, staticPollLimit, staticPollEvery
	oldAddress, oldGateway, oldDNS := writeAddress, writeGateway, writeDNS
	staticPollLimit, staticPollEvery = 150*time.Millisecond, 5*time.Millisecond
	var mu sync.Mutex
	var writes []netcfg.Request
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	var closeOnce sync.Once
	unblock := func() { closeOnce.Do(func() { close(release) }) }
	record := func(r netcfg.Request) ([]string, error) {
		mu.Lock()
		writes = append(writes, r)
		n := len(writes)
		mu.Unlock()
		if n == 1 {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
		}
		return nil, nil
	}
	writeRequest = record
	writeAddress = record
	writeGateway = func(adapter string, gateways []model.Gateway) ([]string, error) {
		return record(netcfg.Request{Adapter: adapter, Gateways: gateways})
	}
	writeDNS = func(adapter string, servers []string) ([]string, error) {
		return record(netcfg.Request{Adapter: adapter, DNS: servers})
	}
	readbackList = func() ([]netcfg.Adapter, error) {
		mu.Lock()
		wrote := len(writes) > 0
		mu.Unlock()
		if wrote {
			return []netcfg.Adapter{before}, nil
		}
		return []netcfg.Adapter{after}, nil
	}
	t.Cleanup(func() {
		unblock()
		writeRequest, readbackList, staticPollLimit, staticPollEvery = oldWrite, oldList, oldLimit, oldEvery
		writeAddress, writeGateway, writeDNS = oldAddress, oldGateway, oldDNS
	})

	app.RestoreSnapshot(id, true)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("the first restore step did not start")
	}
	if n := app.CancelApply(); n != 1 {
		t.Fatalf("CancelApply = %d, want the active restore", n)
	}
	unblock()
	waitIdle(t, app)
	mu.Lock()
	gotWrites := len(writes)
	mu.Unlock()
	if gotWrites != 1 {
		t.Errorf("a cancelled restore ran later steps: writes=%d", gotWrites)
	}
	if len(app.PendingRestores()) == 0 {
		t.Error("a cancelled restore dropped its pending plan")
	}
	if strings.HasPrefix(app.statusText(), "✓") || !strings.Contains(app.statusText(), "取消") {
		t.Errorf("status = %q", app.statusText())
	}
	if _, err := os.Stat(app.store.LogPath()); !os.IsNotExist(err) {
		t.Errorf("a cancelled restore wrote a log entry: %v", err)
	}
}

func TestGuardHistorySaveFailurePausesRestoreAndExit(t *testing.T) {
	blockedStore := func(t *testing.T) *store.Store {
		t.Helper()
		block := filepath.Join(t.TempDir(), "not-a-dir")
		if err := os.WriteFile(block, []byte("block"), 0o600); err != nil {
			t.Fatal(err)
		}
		return store.New(block)
	}
	t.Run("manual restore", func(t *testing.T) {
		app, id, after := setupGuardApp(t)
		f := &snapFake{}
		live := []netcfg.Adapter{after}
		restored := []netcfg.Adapter{manualDNS(guided(guidEth, staticState("192.168.1.20", "192.0.2.53")), "192.0.2.53")}
		installFake(t, app, f, &live, &restored)
		if err := app.ScheduleRestore(id, 5, 0); err != nil {
			t.Fatal(err)
		}
		app.store = blockedStore(t)
		app.RestoreSnapshot(id, true)
		waitIdle(t, app)
		if len(f.writes) != 1 || len(app.PendingRestores()) == 0 {
			t.Fatalf("history failure: writes=%d pending=%d status=%q", len(f.writes), len(app.PendingRestores()), app.statusText())
		}
		if strings.HasPrefix(app.statusText(), "✓") || !strings.Contains(app.statusText(), "配置历史保存失败") {
			t.Errorf("history failure was reported as success: %q", app.statusText())
		}
		if _, rec := app.recordOf(id); rec == nil || rec.Restore == nil {
			t.Errorf("history failure cleared the pending plan: %+v", rec)
		}
	})
	t.Run("exit", func(t *testing.T) {
		app, id, after := setupGuardApp(t)
		f := &snapFake{}
		live := []netcfg.Adapter{after}
		restored := []netcfg.Adapter{manualDNS(guided(guidEth, staticState("192.168.1.20", "192.0.2.53")), "192.0.2.53")}
		installFake(t, app, f, &live, &restored)
		if err := app.ScheduleRestore(id, 0, 0); err != nil {
			t.Fatal(err)
		}
		app.store = blockedStore(t)
		quit := make(chan struct{}, 1)
		app.RequestQuit(func() { quit <- struct{}{} })
		app.ExitRestoreAll()
		waitIdle(t, app)
		if len(f.writes) != 1 || len(app.PendingRestores()) == 0 {
			t.Fatalf("history failure exit: writes=%d pending=%d status=%q", len(f.writes), len(app.PendingRestores()), app.statusText())
		}
		select {
		case <-quit:
			t.Fatal("quit despite a history save failure")
		default:
		}
		if !strings.Contains(app.statusText(), "退出已暂停") || !strings.Contains(app.statusText(), "配置历史保存失败") {
			t.Errorf("status = %q", app.statusText())
		}
		if !strings.Contains(app.Snap.exitNote, "保存失败") {
			t.Errorf("exit note = %q", app.Snap.exitNote)
		}
	})
}

func TestGuardUnconfirmedMetricKeepsPending(t *testing.T) {
	app, _, after := setupGuardApp(t)
	before := after
	before.InterfaceMetric = netcfg.InterfaceMetric{Read: true, Automatic: netcfg.No, Value: 56}
	after.InterfaceMetric = netcfg.InterfaceMetric{Read: true, Automatic: netcfg.No, Value: 9}
	id := recordSnapshot(t, app, before, after, model.ScopeMetric, "已验证")
	if err := app.ScheduleRestore(id, 5, 0); err != nil {
		t.Fatal(err)
	}
	live := []netcfg.Adapter{after}
	f := &snapFake{}
	installFake(t, app, f, &live, &live)
	app.Snap.exec.readMetric = func(int) netcfg.InterfaceMetric { return after.InterfaceMetric }
	app.RestoreSnapshot(id, false)
	waitIdle(t, app)
	if len(f.writes) != 1 || len(app.PendingRestores()) == 0 {
		t.Errorf("metric mismatch must keep recovery: writes=%d pending=%d status=%s", len(f.writes), len(app.PendingRestores()), app.statusText())
	}
}
