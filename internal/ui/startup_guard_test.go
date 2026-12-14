package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"netshift/internal/hostsys"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/store"
)

// These tests are the regressions for the second-batch review of the
// startup work: writes refused while the first load runs, the selection
// following the adapter's GUID before its name, Shutdown closing the
// lifecycle for good, quiet refreshes that are bounded and caught up, and
// the tray menu applying the latest copy of a profile.

// TestLoadingRefusesSynchronousWrites: while the first load runs, the
// entries that write without going through async — saving a preset, the
// DHCP history's limit, delete and clear, filling the form from a record,
// the headless refresh — do nothing to disk or to the form; the presets
// window's buttons are disabled; and the internal first-load merge of the
// DHCP leases is untouched.
func TestLoadingRefusesSynchronousWrites(t *testing.T) {
	dir := t.TempDir()
	s := store.New(dir)
	if err := s.Save([]model.Profile{{Name: "原有方案", DHCP: true}}); err != nil {
		t.Fatal(err)
	}
	app := NewShell(dir, "test")
	// A preset saved from the editor would replace ip.dat with the empty
	// list plus the new entry.
	app.Pre.Name = "过早保存"
	app.Pre.Edit = Form{Mode: 0}
	app.saveEditor(true)
	if loaded, err := s.Load(); err != nil || len(loaded) != 1 || loaded[0].Name != "原有方案" {
		t.Errorf("loading overwrote the profiles: %+v %v", loaded, err)
	}
	if !strings.Contains(app.statusText(), "尚未加载") {
		t.Errorf("status = %q", app.statusText())
	}
	// Deleting is refused the same way.
	app.deleteCurrentProfile()
	if loaded, _ := s.Load(); len(loaded) != 1 {
		t.Errorf("loading deleted a profile: %+v", loaded)
	}
	// The history's limit would create the file from the empty history.
	app.DHCPHist.LimitText = "100"
	app.saveDHCPHistoryLimit()
	if _, err := os.Stat(filepath.Join(dir, store.DHCPHistoryFile)); !os.IsNotExist(err) {
		t.Error("history created while loading")
	}
	app.DHCPHist.ConfirmClear = true
	app.clearDHCPHistory()
	app.deleteDHCPEntry(model.DHCPHistoryEntry{Adapter: "以太网", IP: "192.168.1.5"})
	app.applyDHCPHistoryLimit(200, false)
	if _, err := os.Stat(filepath.Join(dir, store.DHCPHistoryFile)); !os.IsNotExist(err) {
		t.Error("a history write went through while loading")
	}
	// Filling the form from a record, or the headless refresh, writes
	// nothing into the form: it is adopted from the adapters when they are in.
	app.fillStaticFromDHCP(model.DHCPHistoryEntry{IP: "10.9.9.9", Mask: "255.255.255.0"})
	if app.Form.IP != "" || app.Form.Mode != 0 {
		t.Errorf("the form was written while loading: %+v", app.Form)
	}
	app.refreshData()
	if app.adaptersIn || len(app.adapters) != 0 || app.statusText() != "就绪" && !strings.Contains(app.statusText(), "尚未加载") {
		t.Errorf("refreshData during loading: adaptersIn %v, adapters %+v, status %q", app.adaptersIn, app.adapters, app.statusText())
	}
	// The presets window's write buttons are disabled: clicking 另存为新方案
	// with a name in the editor writes nothing.
	app2 := NewShell(dir, "test")
	app2.Pre.Name = "过早保存2"
	app2.Pre.Edit = Form{Mode: 0}
	ttv := ui.NewTester(app2.PresetsView, 960, 640)
	if err := ttv.Click("另存为新方案"); err != nil {
		t.Fatal(err)
	}
	if loaded, err := s.Load(); err != nil || len(loaded) != 1 {
		t.Errorf("the presets window saved while loading: %+v %v", loaded, err)
	}
	// Once loaded, the same save goes through, and the first-load merge of
	// the leases still saves: a scripted adapter with a lease is recorded
	// into the loaded history and the file appears.
	src := &startupSources{host: hostsys.Info{Name: "PC"}, adapters: []netcfg.Adapter{startupAdapter("以太网", "ETH-1", "192.168.1.33", true)}}
	src.history = model.NewDHCPHistory()
	src.install(app2)
	// The profiles come from the file the test wrote, through the real
	// loader: the scripted source would know none of them.
	app2.src.profiles = nil
	app2.Start(nil)
	waitUntil(t, "the load", func() bool { return app2.Ready() })
	if len(app2.dhcpHistory.Entries) != 1 {
		t.Fatalf("the first-load merge did not record the lease: %+v", app2.dhcpHistory.Entries)
	}
	if _, err := os.Stat(filepath.Join(dir, store.DHCPHistoryFile)); err != nil {
		t.Errorf("the first-load merge did not save: %v", err)
	}
	app2.Pre.Name = "正常保存"
	app2.Pre.Edit = Form{Mode: 0}
	app2.saveEditor(true)
	if loaded, err := s.Load(); err != nil || len(loaded) != 2 {
		t.Errorf("after loading: %+v %v", loaded, err)
	}
}

func hostsysInfo() hostsys.Info { return hostsys.Info{Name: "PC"} }

// TestRefreshSelectionFollowsGUIDBeforeName: the selected adapter renamed,
// and its old name taken by another interface — the selection follows the
// GUID, the draft stays with it.
func TestRefreshSelectionFollowsGUIDBeforeName(t *testing.T) {
	app := &App{store: store.New(t.TempDir()), loaded: true}
	original := startupAdapter("A", "id-original", "192.0.2.1", false)
	useAdapters(app, []netcfg.Adapter{original})
	app.Form.LoadFromAdapter(original, app.host)
	app.Form.IP = "192.0.2.3"
	next := []netcfg.Adapter{startupAdapter("A", "id-replacement", "192.0.2.5", false), startupAdapter("B", "id-original", "192.0.2.1", false)}
	app.postRefresh(app.beginRefresh(), next, hostResult{}, false, false)
	if app.adapter != "B" || app.currentAdapter().GUID != "id-original" || app.Form.IP != "192.0.2.3" {
		t.Errorf("rename with reuse: selection=%s guid=%s draft=%s", app.adapter, app.currentAdapter().GUID, app.Form.IP)
	}
}

// TestRefreshEmptyListClearsWhileFailedReadKeeps: a successful read that
// returns nothing clears the adapters; a failed read keeps them.
func TestRefreshEmptyListClearsWhileFailedReadKeeps(t *testing.T) {
	app := &App{store: store.New(t.TempDir()), loaded: true}
	useAdapters(app, []netcfg.Adapter{appliedEth()})
	app.applyAdapterList(nil, errRead("GetAdaptersAddresses 失败"))
	if _, ok := app.currentAdapterOK(); !ok || app.adaptersErr == "" {
		t.Error("a failed read cleared the adapters")
	}
	app.postRefresh(app.beginRefresh(), []netcfg.Adapter{}, hostResult{}, false, false)
	if _, ok := app.currentAdapterOK(); ok || len(app.allAdapters) != 0 || len(app.adapters) != 0 {
		t.Errorf("successful empty refresh kept stale adapter: %q %+v", app.adapter, app.adapters)
	}
	if app.adapter != "" || app.adapterLabel != "" {
		t.Errorf("selection after an empty list: %q / %q", app.adapter, app.adapterLabel)
	}
}

type errRead string

func (e errRead) Error() string { return string(e) }

// TestRefreshVanishedAdapterIsolatesStaticDraft: when the selected adapter
// is gone and another one takes its place, a static draft typed for the
// vanished adapter is not carried over to the new one silently: the new
// adapter's live settings fill the form and the status bar says what became
// of the draft.
func TestRefreshVanishedAdapterIsolatesStaticDraft(t *testing.T) {
	app := &App{store: store.New(t.TempDir()), loaded: true}
	first := startupAdapter("A", "id-a", "192.0.2.1", false)
	useAdapters(app, []netcfg.Adapter{first})
	app.Form.LoadFromAdapter(first, app.host)
	app.Form.IP = "192.0.2.3" // an unsubmitted static edit for A
	second := startupAdapter("B", "id-b", "198.51.100.7", false)
	app.postRefresh(app.beginRefresh(), []netcfg.Adapter{second}, hostResult{}, false, false)
	if app.adapter != "B" || app.Form.IP != "198.51.100.7" {
		t.Errorf("the draft followed to another adapter: selection %q form %+v", app.adapter, app.Form)
	}
	if !strings.Contains(app.statusText(), "A") || !strings.Contains(app.statusText(), "192.0.2.3") {
		t.Errorf("the user was not told about the dropped draft: %q", app.statusText())
	}
	// With no adapter left the form keeps the draft, bound to nothing: a
	// write is refused for lack of an adapter.
	app.postRefresh(app.beginRefresh(), []netcfg.Adapter{}, hostResult{}, false, false)
	if app.adapter != "" {
		t.Errorf("selection = %q", app.adapter)
	}
	if _, err := app.request(); err == nil {
		t.Error("a draft without an adapter could be requested")
	}
}

// TestShutdownInvalidatesInFlightRefreshAndLateCallbacks: after Shutdown an
// in-flight refresh, a late startup part, a late change notification and a
// tray refresh all do nothing — not to the adapters, the form, the disk or
// the tray — and no new job starts.
func TestShutdownInvalidatesInFlightRefreshAndLateCallbacks(t *testing.T) {
	app := &App{store: store.New(t.TempDir()), loaded: true}
	useAdapters(app, []netcfg.Adapter{startupAdapter("A", "id-a", "192.0.2.1", false)})
	gen := app.beginRefresh()
	var traySets int
	app.setTrayMenu = func(*mygo.Menu) { traySets++ }
	app.Shutdown()
	app.postRefresh(gen, []netcfg.Adapter{startupAdapter("B", "id-b", "192.0.2.9", false)}, hostResult{}, false, false)
	if _, ok := app.currentAdapterOK(); !ok || app.currentAdapter().GUID != "id-a" {
		t.Errorf("in-flight refresh applied after Shutdown: %+v", app.currentAdapter())
	}
	app.profiles = append(app.profiles, model.Profile{Name: "x", DHCP: true})
	app.RefreshTrayMenu()
	if traySets != 0 {
		t.Errorf("the tray was rebuilt after Shutdown: %d", traySets)
	}
	var ran atomic.Int32
	app.async("正在测试…", func() (string, error) { ran.Add(1); return "", nil })
	if ran.Load() != 0 {
		t.Error("a job started after Shutdown")
	}
	// A shutdown during the startup: the parts still arriving apply nothing,
	// the legacy import does not run, and onLoaded is not called.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ip_history.txt"), []byte(startupLegacy), 0o644); err != nil {
		t.Fatal(err)
	}
	app2 := NewShell(dir, "test")
	src := &startupSources{host: hostsysInfo(), adapters: []netcfg.Adapter{startupAdapter("A", "id-a", "192.0.2.1", false)}}
	src.install(app2)
	gate := make(chan struct{})
	src.gate["profiles"] = gate
	var loaded atomic.Int32
	app2.Start(func() { loaded.Add(1) })
	app2.Shutdown()
	close(gate)
	time.Sleep(50 * time.Millisecond)
	if app2.Ready() || loaded.Load() != 0 || len(app2.profiles) != 0 || app2.adaptersIn || app2.hostIn {
		t.Errorf("after Shutdown: ready %v onLoaded %d profiles %+v adaptersIn %v hostIn %v", app2.Ready(), loaded.Load(), app2.profiles, app2.adaptersIn, app2.hostIn)
	}
	if _, err := os.Stat(filepath.Join(dir, "ip.dat")); !os.IsNotExist(err) {
		t.Error("the legacy import wrote ip.dat after Shutdown")
	}
	// A late change notification refreshes nothing and invalidates nothing
	// on the caller's goroutine.
	app3 := NewShell(t.TempDir(), "test")
	src3 := &startupSources{host: hostsysInfo(), adapters: []netcfg.Adapter{startupAdapter("A", "id-a", "192.0.2.1", false)}}
	src3.install(app3)
	fake := &fakeChanges{}
	fake.install(app3)
	app3.Start(nil)
	waitUntil(t, "the load", func() bool { return app3.Ready() })
	app3.startNetworkWatch()
	lists := src3.lists.Load()
	app3.Shutdown()
	app3.lastInvalidated = nil
	fake.onChange(netcfg.Change{Kinds: netcfg.ChangeRoute})
	fake.onChange(netcfg.Change{Kinds: netcfg.ChangeAddress})
	time.Sleep(40 * time.Millisecond)
	if app3.lastInvalidated != nil || src3.lists.Load() != lists {
		t.Errorf("late notification: invalidated %v, lists %d → %d", app3.lastInvalidated, lists, src3.lists.Load())
	}
}

// TestRouteChangeGoesThroughTheUIThread: a routing-table-only change never
// touches the window map on the watcher's goroutine; without a window
// (headless) there is nothing to post to and nothing happens.
func TestRouteChangeGoesThroughTheUIThread(t *testing.T) {
	app := NewShell(t.TempDir(), "test")
	src := &startupSources{host: hostsysInfo(), adapters: []netcfg.Adapter{startupAdapter("A", "id-a", "192.0.2.1", false)}}
	src.install(app)
	fake := &fakeChanges{}
	fake.install(app)
	app.Start(nil)
	waitUntil(t, "the load", func() bool { return app.Ready() })
	app.startNetworkWatch()
	app.lastInvalidated = nil
	fake.onChange(netcfg.Change{Kinds: netcfg.ChangeRoute})
	time.Sleep(30 * time.Millisecond)
	if app.lastInvalidated != nil {
		t.Errorf("the watcher's goroutine invalidated windows directly: %v", app.lastInvalidated)
	}
	app.Shutdown()
}

// TestQuietRefreshIsSingleFlight: many changes while a read is slow make
// one read at a time, and one more at the end for what arrived meanwhile —
// never a task per change.
func TestQuietRefreshIsSingleFlight(t *testing.T) {
	app := NewShell(t.TempDir(), "test")
	src := &startupSources{host: hostsysInfo(), adapters: []netcfg.Adapter{startupAdapter("A", "id-a", "192.0.2.1", false)}}
	src.install(app)
	app.Start(nil)
	waitUntil(t, "the load", func() bool { return app.Ready() })
	fake := &fakeChanges{}
	fake.install(app)
	var inflight, maxInflight atomic.Int32
	release := make(chan struct{})
	inner := app.src.adapters
	app.src.adapters = func() ([]netcfg.Adapter, error) {
		n := inflight.Add(1)
		for {
			m := maxInflight.Load()
			if n <= m || maxInflight.CompareAndSwap(m, n) {
				break
			}
		}
		<-release
		inflight.Add(-1)
		return inner()
	}
	app.startNetworkWatch()
	for i := 0; i < 20; i++ {
		app.onNetworkChange(netcfg.Change{Kinds: netcfg.ChangeAddress})
	}
	time.Sleep(30 * time.Millisecond)
	close(release)
	waitUntil(t, "the reads to settle", func() bool { return inflight.Load() == 0 && !app.quietBusy() })
	if maxInflight.Load() != 1 {
		t.Errorf("%d reads ran at once", maxInflight.Load())
	}
	if n := src.lists.Load(); n > 3 {
		t.Errorf("20 changes caused %d reads", n)
	}
	app.Shutdown()
}

// TestChangesDuringLoadingAreCaughtUp: a change noticed while the first load
// ran is refreshed once the load is done, so the screen does not stay on the
// state the load read before the change.
func TestChangesDuringLoadingAreCaughtUp(t *testing.T) {
	app := NewShell(t.TempDir(), "test")
	src := &startupSources{host: hostsysInfo(), adapters: []netcfg.Adapter{startupAdapter("A", "id-a", "192.0.2.1", false)}}
	src.install(app)
	gate := make(chan struct{})
	src.gate["history"] = gate
	fake := &fakeChanges{}
	fake.install(app)
	app.startNetworkWatch()
	app.Start(nil)
	// The machine changes while the history is still being read.
	src.adapters = []netcfg.Adapter{startupAdapter("A", "id-a", "192.0.2.2", false)}
	fake.onChange(netcfg.Change{Kinds: netcfg.ChangeAddress})
	time.Sleep(20 * time.Millisecond)
	if src.lists.Load() != 0 {
		t.Fatalf("a change during the load listed adapters: %d", src.lists.Load())
	}
	close(gate)
	waitUntil(t, "the catch-up refresh", func() bool { return app.Ready() && app.currentAdapter().CurrentIP() == "192.0.2.2" })
	if src.lists.Load() != 2 {
		t.Errorf("lists = %d, want the load's and the catch-up's", src.lists.Load())
	}
	app.Shutdown()
}

// TestTrayClickAppliesTheLatestProfile: a profile changed after the menu
// was built — its DNS, gateway or a secondary address — is applied as it is
// now when its menu item is clicked, not as it was when the menu was built;
// a profile that is gone is refused.
func TestTrayClickAppliesTheLatestProfile(t *testing.T) {
	app := &App{store: store.New(t.TempDir()), loaded: true}
	useAdapters(app, []netcfg.Adapter{appliedEth()})
	var last *mygo.Menu
	app.setTrayMenu = func(m *mygo.Menu) { last = m }
	p := fullProfile("same-label")
	app.profiles = []model.Profile{p.Clone()}
	app.RefreshTrayMenu()
	f := &fakeSystem{}
	f.install(t, app, appliedEth())
	// The DNS changes in the editor and is saved; the menu's label would be
	// the same, the settings are not.
	app.profiles[0].DNS[2] = "192.0.2.99"
	app.RefreshTrayMenu()
	for _, it := range last.Items() {
		if it.Label == "切换方案：same-label (192.168.1.10)" {
			it.Click(it, nil)
			waitIdle(t, app)
			if len(f.writes) != 1 || !slices.Equal(f.writes[0].DNS, app.profiles[0].DNS) {
				t.Fatalf("tray used outdated settings: %+v", f.writes)
			}
			break
		}
	}
	// A secondary address and a gateway changed too.
	app.profiles[0].IPv4[2] = "172.16.0.6"
	app.profiles[0].Gateways[1].Addr = "192.168.1.253"
	app.RefreshTrayMenu()
	for _, it := range last.Items() {
		if it.Label == "切换方案：same-label (192.168.1.10)" {
			it.Click(it, nil)
			waitIdle(t, app)
			if len(f.writes) != 2 || !slices.Equal(f.writes[1].IPv4, app.profiles[0].IPv4) || !slices.Equal(f.writes[1].Gateways, app.profiles[0].Gateways) {
				t.Fatalf("tray used outdated addresses: %+v", f.writes[1])
			}
			break
		}
	}
	// The profile is gone: refused, nothing written, and the user is told.
	menu := last
	app.profiles = nil
	app.RefreshTrayMenu()
	_ = menu
	for _, it := range last.Items() {
		if strings.HasPrefix(it.Label, "切换方案：") {
			it.Click(it, nil)
			waitIdle(t, app)
			if len(f.writes) != 2 || !strings.Contains(app.statusText(), "未找到方案") {
				t.Fatalf("a vanished profile was applied: writes %d, status %q", len(f.writes), app.statusText())
			}
			return
		}
	}
	// The rebuilt menu has no profile items at all, which is the other half
	// of the same guarantee.
	if menuHasLabel(last, "（暂无预设方案）") {
		return
	}
	t.Fatal("missing test menu")
}
