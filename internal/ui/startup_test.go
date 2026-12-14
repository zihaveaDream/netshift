package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"netshift/internal/hostsys"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/store"
)

// waitUntil returns when cond holds, or fails the test after a deadline so a
// stuck background load reports instead of hanging.
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func startupAdapter(name, guid, ip string, dhcp bool) netcfg.Adapter {
	ad := netcfg.Adapter{Name: name, GUID: guid, Index: 12, Up: true, IfType: 6, Category: netcfg.CategoryEthernet,
		IPv4: []string{ip}, Masks: []string{"255.255.255.0"}, Gateways: []string{"192.168.1.1"}, DNS: []string{"223.5.5.5"}, DHCP: dhcp}
	ad.VirtualOrVPN = ad.IsVirtualOrVPN()
	return ad
}

// startupSources stands in for every read of a Start: scripted answers, the
// order the reads ran in, and gates a test holds a read behind.
type startupSources struct {
	mu       sync.Mutex
	order    []string
	profiles []model.Profile
	history  model.DHCPHistory
	adapters []netcfg.Adapter
	host     hostsys.Info
	listErr  error
	gate     map[string]chan struct{} // a read named k waits on gate[k] when present
	lists    atomic.Int32
}

func (s *startupSources) record(step string) {
	s.mu.Lock()
	s.order = append(s.order, step)
	s.mu.Unlock()
	if g, ok := s.gate[step]; ok {
		<-g
	}
}

func (s *startupSources) install(app *App) {
	s.gate = map[string]chan struct{}{}
	if s.history.Limit == 0 {
		s.history = model.NewDHCPHistory()
	}
	app.src.profiles = func(st *store.Store) profileLoad {
		s.record("profiles")
		return profileLoad{profiles: append([]model.Profile(nil), s.profiles...)}
	}
	app.src.history = func(*store.Store) (model.DHCPHistory, error) {
		s.record("history")
		return s.history, nil
	}
	app.src.adapters = func() ([]netcfg.Adapter, error) {
		s.record("adapters")
		s.lists.Add(1)
		return append([]netcfg.Adapter(nil), s.adapters...), s.listErr
	}
	app.src.host = func() (hostsys.Info, error) {
		s.record("host")
		return s.host, nil
	}
}

func (s *startupSources) steps() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.order...)
}

// TestNewShellLoadsNothingAndRefusesWrites is the loading state: the shell
// has read nothing, is not Ready, spins as busy, says it is reading, and
// starts no job — the adapter write included — until the first load is
// applied.
func TestNewShellLoadsNothingAndRefusesWrites(t *testing.T) {
	app := NewShell(t.TempDir(), "test")
	if !app.Loading || !app.busyNow() || app.Ready() || !strings.Contains(app.statusText(), "正在读取") {
		t.Fatalf("shell: loading %v busy %v ready %v status %q", app.Loading, app.busyNow(), app.Ready(), app.statusText())
	}
	var writes atomic.Int32
	oldWrite, oldRead := writeRequest, readbackList
	writeRequest = func(netcfg.Request) ([]string, error) { writes.Add(1); return nil, nil }
	readbackList = func() ([]netcfg.Adapter, error) { return nil, errors.New("no read") }
	t.Cleanup(func() { writeRequest, readbackList = oldWrite, oldRead })
	// Give the shell a form that would be applied; the guard must still
	// refuse it, and say why.
	app.adapters = []netcfg.Adapter{startupAdapter("以太网", "ETH-1", "192.168.1.10", false)}
	app.adapter = "以太网"
	app.adapterLabel = app.adapterChoice()
	app.Form = Form{Mode: 1, IP: "10.0.0.5", Mask: "255.0.0.0"}
	app.applyNow()
	if writes.Load() != 0 || !strings.HasPrefix(app.statusText(), "⚠ 数据尚未加载完成") {
		t.Fatalf("writes %d, status %q", writes.Load(), app.statusText())
	}
	// The view spins and shows the loading line; nothing is written.
	app.applyDHCP()
	if writes.Load() != 0 {
		t.Fatalf("a second entry point wrote while loading")
	}
	// Once loaded the same entry points run again.
	app.Loading = false
	app.loaded = true
	if !app.Ready() || app.busyNow() {
		t.Errorf("after load: ready %v busy %v", app.Ready(), app.busyNow())
	}
}

// TestStartLoadsInParallelAndMergesHistoryFirst: Start reads the profiles,
// the history and the computer name at once, lists the adapters only once the
// history is applied — the first list's leases are recorded into it — and
// adopts the form once the adapters and the computer name are both in; the
// last part ends Loading and runs onLoaded exactly once.
func TestStartLoadsInParallelAndMergesHistoryFirst(t *testing.T) {
	app := NewShell(t.TempDir(), "test")
	src := &startupSources{
		profiles: []model.Profile{{Name: "办公室", Location: "北京", IPv4: []string{"10.0.0.2"}, Masks: []string{"255.0.0.0"}}},
		host:     hostsys.Info{Name: "PC-0001", Workgroup: "OFFICE"},
		adapters: []netcfg.Adapter{startupAdapter("以太网", "ETH-1", "192.168.1.33", true)},
	}
	src.history = model.NewDHCPHistory()
	src.history.SetLimit(120, false)
	src.history.Record(model.DHCPHistoryEntry{Adapter: "以太网", IP: "192.168.1.20", Mask: "255.255.255.0"}, true)
	src.install(app)
	// The history is held behind a gate: whatever the goroutines' order, the
	// adapters must not be listed until it is applied.
	historyGate := make(chan struct{})
	src.gate["history"] = historyGate
	var loaded atomic.Int32
	app.Start(func() { loaded.Add(1) })
	// The profiles and the computer name run at once; the history is held;
	// the adapters wait for it.
	waitUntil(t, "the profiles and the host read", func() bool {
		steps := src.steps()
		return indexOf(steps, "profiles") >= 0 && indexOf(steps, "host") >= 0
	})
	if app.Ready() || src.lists.Load() != 0 {
		t.Fatalf("adapters listed before the history was applied: lists %d, ready %v", src.lists.Load(), app.Ready())
	}
	close(historyGate)
	waitUntil(t, "the load", func() bool { return app.Ready() })
	steps := src.steps()
	if len(steps) != 4 {
		t.Fatalf("steps = %v", steps)
	}
	historyAt, adaptersAt := indexOf(steps, "history"), indexOf(steps, "adapters")
	if historyAt < 0 || adaptersAt < historyAt {
		t.Errorf("the history must be read before the adapters: %v", steps)
	}
	if loaded.Load() != 1 || app.Loading || !app.loaded || app.statusText() != "就绪" {
		t.Errorf("onLoaded %d, loading %v, loaded %v, status %q", loaded.Load(), app.Loading, app.loaded, app.statusText())
	}
	// The first list's lease went into the loaded history: the old entry is
	// still there under the new one, and the limit came along.
	if len(app.dhcpHistory.Entries) != 2 || app.dhcpHistory.Entries[0].IP != "192.168.1.33" || app.dhcpHistory.Entries[1].IP != "192.168.1.20" || app.dhcpHistory.Limit != 120 {
		t.Errorf("history after the first merge: %+v limit %d", app.dhcpHistory.Entries, app.dhcpHistory.Limit)
	}
	if saved, err := app.store.LoadDHCPHistory(); err != nil || len(saved.Entries) != 2 {
		t.Errorf("file after the first merge: %+v %v", saved.Entries, err)
	}
	// The form was adopted with the computer name in.
	if app.adapter != "以太网" || app.Form.Computer != "PC-0001" || app.Form.Workgroup != "OFFICE" || app.Form.IP != "192.168.1.33" || app.Form.Mode != 0 {
		t.Errorf("form = %+v, adapter %q", app.Form, app.adapter)
	}
	if len(app.profiles) != 1 || app.profiles[0].Name != "办公室" {
		t.Errorf("profiles = %+v", app.profiles)
	}
	// Starting again is a no-op.
	app.Start(func() { loaded.Add(1) })
	if loaded.Load() != 1 {
		t.Errorf("a second Start ran onLoaded again")
	}
}

func indexOf(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i
		}
	}
	return -1
}

// TestStartAdoptsFormWhicheverPartIsLast: the adapters and the computer
// name arrive in either order, and the form is adopted once with both.
func TestStartAdoptsFormWhicheverPartIsLast(t *testing.T) {
	for _, last := range []string{"host", "adapters"} {
		app := NewShell(t.TempDir(), "test")
		src := &startupSources{host: hostsys.Info{Name: "PC-0002"}, adapters: []netcfg.Adapter{startupAdapter("以太网", "ETH-1", "192.168.1.10", false)}}
		src.install(app)
		src.gate[last] = make(chan struct{})
		if last == "host" {
			// Hold the host back until the adapters were listed and applied.
			go func() {
				waitUntil(t, "the adapters applied", func() bool { return app.adaptersIn })
				close(src.gate["host"])
			}()
		} else {
			go func() {
				waitUntil(t, "the host applied", func() bool { return app.hostIn })
				close(src.gate["adapters"])
			}()
		}
		app.Start(nil)
		waitUntil(t, "the load", func() bool { return app.Ready() })
		if app.Form.Computer != "PC-0002" || app.Form.IP != "192.168.1.10" || app.Form.Mode != 1 {
			t.Errorf("%s last: form = %+v", last, app.Form)
		}
	}
}

// TestStartReportsReadErrorsIndependently: a history that cannot be read, a
// list that fails and a computer name that cannot be read are each reported
// in their own place, and the load still completes; the status bar names the
// first problem.
func TestStartReportsReadErrorsIndependently(t *testing.T) {
	app := NewShell(t.TempDir(), "test")
	src := &startupSources{host: hostsys.Info{Name: "PC"}, listErr: errors.New("GetAdaptersAddresses 失败")}
	src.install(app)
	app.src.history = func(*store.Store) (model.DHCPHistory, error) {
		return model.NewDHCPHistory(), errors.New("历史文件损坏")
	}
	app.Start(nil)
	waitUntil(t, "the load", func() bool { return app.Ready() })
	if !strings.Contains(app.dhcpHistoryErr, "历史文件损坏") || !strings.Contains(app.adaptersErr, "GetAdaptersAddresses") || app.statusText() != "⚠ 历史文件损坏" {
		t.Errorf("history err %q, adapters err %q, status %q", app.dhcpHistoryErr, app.adaptersErr, app.statusText())
	}
	if app.adapter != "" || len(app.adapters) != 0 {
		t.Errorf("a failed list left adapters: %q %+v", app.adapter, app.adapters)
	}
	// A computer name that cannot be read is reported in its note.
	app2 := NewShell(t.TempDir(), "test")
	src2 := &startupSources{adapters: []netcfg.Adapter{startupAdapter("以太网", "ETH-1", "192.168.1.10", false)}}
	src2.install(app2)
	app2.src.host = func() (hostsys.Info, error) { return hostsys.Info{}, errors.New("计算机名读取失败") }
	app2.Start(nil)
	waitUntil(t, "the second load", func() bool { return app2.Ready() })
	if app2.hostErr != "计算机名读取失败" || app2.Form.IP != "192.168.1.10" {
		t.Errorf("host err %q, form %+v", app2.hostErr, app2.Form)
	}
}

// TestStartImportsLegacyHistoryOnceWithGuarantees: the background load runs
// the one-time import the synchronous New runs — into ip.dat, the old file
// copied to a backup first and archived after — and says so; the second
// start finds ip.dat and leaves everything alone.
func TestStartImportsLegacyHistoryOnceWithGuarantees(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ip_history.txt"), []byte(startupLegacy), 0o644); err != nil {
		t.Fatal(err)
	}
	app := NewShell(dir, "test")
	app.src.adapters = func() ([]netcfg.Adapter, error) { return nil, nil }
	app.src.host = func() (hostsys.Info, error) { return hostsys.Info{Name: "PC"}, nil }
	app.Start(nil)
	waitUntil(t, "the load", func() bool { return app.Ready() })
	if len(app.profiles) != 2 || app.profilesErr != "" {
		t.Fatalf("profiles %+v err %q", app.profiles, app.profilesErr)
	}
	if got := app.statusText(); !strings.HasPrefix(got, "✓ 已从 ip_history.txt 导入 2 条历史配置，原文件已归档为 ip_history.") {
		t.Errorf("status = %q", got)
	}
	dat, old, backups, archives := legacyFiles(t, dir)
	if len(dat) != 1 || len(old) != 0 || len(backups) != 1 || len(archives) != 1 {
		t.Errorf("files after the import: ip.dat %v old %v backups %v archives %v", dat, old, backups, archives)
	}
	for _, name := range append(backups, archives...) {
		if raw, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(raw) != startupLegacy {
			t.Errorf("%s is not the original: %v", name, err)
		}
	}
	app2 := NewShell(dir, "test")
	app2.src.adapters = func() ([]netcfg.Adapter, error) { return nil, nil }
	app2.Start(nil)
	waitUntil(t, "the second load", func() bool { return app2.Ready() })
	if len(app2.profiles) != 2 || app2.statusText() != "就绪" {
		t.Errorf("second start: %+v status %q", app2.profiles, app2.statusText())
	}
	if _, _, backups2, archives2 := legacyFiles(t, dir); len(backups2) != 1 || len(archives2) != 1 {
		t.Errorf("the second start imported again: backups %v archives %v", backups2, archives2)
	}
}

// TestRefreshDropsSupersededSamples: two refreshes in a row — the second
// one's sample is applied, the first one's is dropped when it arrives last,
// so a slow read never overwrites a newer one.
func TestRefreshDropsSupersededSamples(t *testing.T) {
	app := newTestApp(t)
	eth := startupAdapter("以太网", "ETH-1", "192.168.1.10", false)
	useAdapters(app, []netcfg.Adapter{eth})
	first := app.beginRefresh()
	second := app.beginRefresh()
	newer := []netcfg.Adapter{startupAdapter("以太网", "ETH-1", "192.168.1.99", false)}
	app.postRefresh(second, newer, hostResult{info: app.host}, true, true)
	if app.currentAdapter().CurrentIP() != "192.168.1.99" {
		t.Fatalf("the newer sample was not applied: %q", app.currentAdapter().CurrentIP())
	}
	older := []netcfg.Adapter{startupAdapter("以太网", "ETH-1", "192.168.1.10", false)}
	app.postRefresh(first, older, hostResult{info: app.host}, true, true)
	if app.currentAdapter().CurrentIP() != "192.168.1.99" {
		t.Errorf("the superseded sample overwrote the newer one: %q", app.currentAdapter().CurrentIP())
	}
	// A sample of the current generation that changes nothing redraws
	// nothing: the fingerprint stays, and lastInvalidated is not touched.
	app.lastInvalidated = nil
	app.postRefresh(second, append([]netcfg.Adapter(nil), newer...), hostResult{info: app.host}, false, false)
	if app.lastInvalidated != nil {
		t.Errorf("an unchanged sample redrew: %v", app.lastInvalidated)
	}
	// Forced (the user asked), the same sample is applied and redrawn.
	app.postRefresh(second, append([]netcfg.Adapter(nil), newer...), hostResult{info: app.host}, true, true)
	if len(app.lastInvalidated) == 0 || app.lastInvalidated[0] != "main" {
		t.Errorf("a forced refresh did not redraw the main window: %v", app.lastInvalidated)
	}
}

// TestQuietRefreshKeepsDraftsAndSelection: a refresh the watcher asked for
// keeps an unsubmitted static edit as it was typed, follows the adapter
// through a rename by its GUID, and leaves the status bar alone.
func TestQuietRefreshKeepsDraftsAndSelection(t *testing.T) {
	// A shell loaded from scripted sources: the form holds exactly what the
	// scripted adapter says, and nothing of the machine the test runs on.
	app := NewShell(t.TempDir(), "test")
	src := &startupSources{host: hostsys.Info{Name: "PC"}, adapters: []netcfg.Adapter{startupAdapter("以太网", "ETH-1", "192.168.1.10", false)}}
	src.install(app)
	app.Start(nil)
	waitUntil(t, "the load", func() bool { return app.Ready() })
	if app.adapterGUID != "ETH-1" {
		t.Fatalf("the selection's GUID was not remembered: %q", app.adapterGUID)
	}
	// An unsubmitted static edit, with the gateway cleared.
	app.Form.IP = "10.0.0.5"
	app.Form.Mask = "255.0.0.0"
	app.Form.Gateway = ""
	app.setStatus("就绪")
	// The adapter was renamed and its gateway changed; the selection follows
	// the GUID, the draft stays, the gateway (empty in the draft) follows.
	renamed := startupAdapter("以太网 2", "ETH-1", "192.168.1.10", false)
	renamed.Gateways = []string{"192.168.1.254"}
	gen := app.beginRefresh()
	app.postRefresh(gen, []netcfg.Adapter{renamed}, hostResult{info: app.host}, false, true)
	if app.adapter != "以太网 2" || app.adapterLabel != renamed.Label() || app.adapterGUID != "ETH-1" {
		t.Errorf("selection did not follow the rename: %q / %q / %q", app.adapter, app.adapterLabel, app.adapterGUID)
	}
	if app.Form.IP != "10.0.0.5" || app.Form.Mask != "255.0.0.0" || app.Form.Gateway != "" {
		t.Errorf("form = %+v, want the draft kept as it was typed (gateway included)", app.Form)
	}
	if app.statusText() != "就绪" {
		t.Errorf("a quiet refresh touched the status bar: %q", app.statusText())
	}
	// Without a GUID to go by, a renamed adapter is a different one and the
	// first visible adapter is selected.
	app.adapterGUID = ""
	app.postRefresh(app.beginRefresh(), []netcfg.Adapter{startupAdapter("以太网 2", "", "192.168.1.10", false)}, hostResult{info: app.host}, false, true)
	if app.adapter != "以太网 2" {
		t.Errorf("fallback selection = %q", app.adapter)
	}
}

// fakeChanges is a change source a test drives by hand: it captures the
// watcher's callback and counts its stops.
type fakeChanges struct {
	onChange func(netcfg.Change)
	stops    atomic.Int32
	starts   atomic.Int32
	err      error
}

func (f *fakeChanges) install(app *App) {
	app.src.changes = func(onChange func(netcfg.Change)) (func() error, error) {
		f.starts.Add(1)
		if f.err != nil {
			return nil, f.err
		}
		f.onChange = onChange
		return func() error { f.stops.Add(1); return nil }, nil
	}
}

// TestNetworkChangeRefreshesAndInvalidatesOnlyRelatedWindows: an address or
// interface change re-reads the adapters quietly — an arrived interface also
// drops the cached driver entries — a routing-table-only change just marks
// the route window, an unchanged sample redraws nothing, and Shutdown
// unregisters the source once and for all.
func TestNetworkChangeRefreshesAndInvalidatesOnlyRelatedWindows(t *testing.T) {
	app := NewShell(t.TempDir(), "test")
	eth := startupAdapter("以太网", "ETH-1", "192.168.1.10", true)
	src := &startupSources{host: hostsys.Info{Name: "PC"}, adapters: []netcfg.Adapter{eth}}
	src.install(app)
	fake := &fakeChanges{}
	fake.install(app)
	app.Start(nil)
	waitUntil(t, "the load", func() bool { return app.Ready() })
	// Without a window the watch is not started by SetMainWindow; start it.
	app.startNetworkWatch()
	if fake.onChange == nil {
		t.Fatal("the source was not registered")
	}
	netcfg.InvalidateClassCache()
	// The lease changes on the machine; a notification says so.
	lease := startupAdapter("以太网", "ETH-1", "192.168.1.34", true)
	src.adapters = []netcfg.Adapter{lease}
	lists := src.lists.Load()
	app.lastInvalidated = nil
	fake.onChange(netcfg.Change{Kinds: netcfg.ChangeAddress})
	waitUntil(t, "the quiet refresh", func() bool { return app.currentAdapter().CurrentIP() == "192.168.1.34" && len(app.lastInvalidated) > 0 })
	if src.lists.Load() != lists+1 {
		t.Errorf("lists %d after one change, want %d", src.lists.Load(), lists+1)
	}
	// 配置历史比较当前网卡，DHCP 历史展示本次采集的新租约。
	want := map[string]bool{"main": false, "route": false, "diag": false, "advanced": false, "snapshots": false, "dhcp-history": false}
	invalidated := append([]string(nil), app.lastInvalidated...)
	for _, k := range invalidated {
		if _, ok := want[k]; !ok {
			t.Errorf("unexpected window invalidated: %v", invalidated)
		}
		delete(want, k)
	}
	if len(want) != 0 || app.statusText() != "就绪" {
		t.Errorf("invalidated %v, status %q", invalidated, app.statusText())
	}
	// The new lease was recorded on top of the one the load found.
	if len(app.dhcpHistory.Entries) != 2 || app.dhcpHistory.Entries[0].IP != "192.168.1.34" || app.dhcpHistory.Entries[1].IP != "192.168.1.10" {
		t.Errorf("the new lease was not recorded: %+v", app.dhcpHistory.Entries)
	}
	// A routing-table-only change is posted to the UI thread: without a
	// window there is nothing to post to, and the watcher's goroutine never
	// touches the window map itself.
	app.lastInvalidated = nil
	fake.onChange(netcfg.Change{Kinds: netcfg.ChangeRoute})
	time.Sleep(30 * time.Millisecond)
	if app.lastInvalidated != nil || src.lists.Load() != lists+1 {
		t.Errorf("route change: invalidated %v, lists %d", app.lastInvalidated, src.lists.Load())
	}
	// An unchanged sample redraws nothing.
	app.lastInvalidated = nil
	fake.onChange(netcfg.Change{Kinds: netcfg.ChangeInterface})
	time.Sleep(40 * time.Millisecond)
	if app.lastInvalidated != nil || src.lists.Load() != lists+2 {
		t.Errorf("unchanged sample: invalidated %v, lists %d", app.lastInvalidated, src.lists.Load())
	}
	// Shutdown unregisters once; a change after it refreshes nothing.
	app.Shutdown()
	if fake.stops.Load() != 1 || fake.starts.Load() != 1 {
		t.Fatalf("starts %d stops %d", fake.starts.Load(), fake.stops.Load())
	}
	src.adapters = []netcfg.Adapter{startupAdapter("以太网", "ETH-1", "192.168.1.77", true)}
	fake.onChange(netcfg.Change{Kinds: netcfg.ChangeAddress})
	time.Sleep(40 * time.Millisecond)
	if app.currentAdapter().CurrentIP() != "192.168.1.34" || src.lists.Load() != lists+2 {
		t.Errorf("a change after Shutdown refreshed: ip %q lists %d", app.currentAdapter().CurrentIP(), src.lists.Load())
	}
	// A second Shutdown is harmless.
	app.Shutdown()
	if fake.stops.Load() != 1 {
		t.Errorf("stops = %d", fake.stops.Load())
	}
}

// TestDeviceChangeInvalidatesDriverEntries: a notification that says an
// interface arrived drops the cached driver entries, so the next real List
// reads the driver key again and the one after that does not. The Lists are
// read-only machine reads, as the synchronous New does.
func TestDeviceChangeInvalidatesDriverEntries(t *testing.T) {
	app := NewShell(t.TempDir(), "test")
	src := &startupSources{host: hostsys.Info{Name: "PC"}, adapters: []netcfg.Adapter{startupAdapter("以太网", "ETH-1", "192.168.1.10", false)}}
	src.install(app)
	fake := &fakeChanges{}
	fake.install(app)
	app.Start(nil)
	waitUntil(t, "the load", func() bool { return app.Ready() })
	app.startNetworkWatch()
	if _, err := netcfg.List(); err != nil {
		t.Skipf("本机网卡列表不可读：%v", err)
	}
	netcfg.InvalidateClassCache()
	if _, err := netcfg.List(); err != nil {
		t.Fatal(err)
	}
	reads := netcfg.ClassCacheReads()
	if _, err := netcfg.List(); err != nil || netcfg.ClassCacheReads() != reads {
		t.Fatalf("precondition: a cached List read the key (%d → %d, %v)", reads, netcfg.ClassCacheReads(), err)
	}
	fake.onChange(netcfg.Change{Kinds: netcfg.ChangeInterface, Device: true})
	waitUntil(t, "the refresh", func() bool { return src.lists.Load() >= 2 })
	if _, err := netcfg.List(); err != nil || netcfg.ClassCacheReads() != reads+1 {
		t.Errorf("a device change did not drop the driver cache: reads %d → %d, %v", reads, netcfg.ClassCacheReads(), err)
	}
	// A manual refresh drops it too.
	netcfg.InvalidateClassCache()
	if _, err := netcfg.List(); err != nil || netcfg.ClassCacheReads() != reads+2 {
		t.Errorf("a manual refresh did not drop the driver cache: reads %d → %d, %v", reads+1, netcfg.ClassCacheReads(), err)
	}
	app.Shutdown()
}

// TestRefreshSourceFailureFallsBackAndReports: a source that cannot register
// is reported in the status bar and the load goes on; the real watcher's
// poll fallback is covered in the netcfg package.
func TestRefreshSourceFailureFallsBackAndReports(t *testing.T) {
	app := NewShell(t.TempDir(), "test")
	src := &startupSources{host: hostsys.Info{Name: "PC"}, adapters: []netcfg.Adapter{startupAdapter("以太网", "ETH-1", "192.168.1.10", false)}}
	src.install(app)
	fake := &fakeChanges{err: errors.New("iphlpapi 不可用")}
	fake.install(app)
	app.Start(nil)
	waitUntil(t, "the load", func() bool { return app.Ready() })
	// The failure was reported when the watch started; it is only started
	// with a window, so start it by hand here.
	app.startNetworkWatch()
	if !strings.Contains(app.statusText(), "网络变化通知注册失败") {
		t.Errorf("status = %q", app.statusText())
	}
	app.Shutdown()
}

// TestNetworkChangeDuringLoadIsDeferred: a notification that arrives while
// the first load is still running lists nothing itself — the load lists the
// adapters once the history is in, and a list before that would record
// leases into a history that was not read yet — and is caught up once the
// load is done.
func TestNetworkChangeDuringLoadIsDeferred(t *testing.T) {
	app := NewShell(t.TempDir(), "test")
	src := &startupSources{host: hostsys.Info{Name: "PC"}, adapters: []netcfg.Adapter{startupAdapter("以太网", "ETH-1", "192.168.1.10", true)}}
	src.install(app)
	gate := make(chan struct{})
	src.gate["history"] = gate
	fake := &fakeChanges{}
	fake.install(app)
	app.startNetworkWatch()
	app.Start(nil)
	fake.onChange(netcfg.Change{Kinds: netcfg.ChangeAddress})
	time.Sleep(30 * time.Millisecond)
	if src.lists.Load() != 0 || !app.Loading {
		t.Fatalf("a change during the load listed adapters: lists %d, loading %v", src.lists.Load(), app.Loading)
	}
	close(gate)
	waitUntil(t, "the load and its catch-up", func() bool { return app.Ready() && src.lists.Load() >= 2 })
	time.Sleep(20 * time.Millisecond)
	if src.lists.Load() != 2 {
		t.Errorf("lists %d, want the load's and one catch-up", src.lists.Load())
	}
	app.Shutdown()
}

// TestRefreshTrayMenuRebuildsOnlyWhenChanged: the menu is rebuilt when the
// adapter, the profiles or the loading state change, and not otherwise.
func TestRefreshTrayMenuRebuildsOnlyWhenChanged(t *testing.T) {
	app := newTestApp(t)
	eth := startupAdapter("以太网", "ETH-1", "192.168.1.10", false)
	useAdapters(app, []netcfg.Adapter{eth})
	var sets int
	var last *mygo.Menu
	app.setTrayMenu = func(m *mygo.Menu) { sets++; last = m }
	app.profiles = []model.Profile{{Name: "办公室", IPv4: []string{"10.0.0.2"}, Masks: []string{"255.0.0.0"}}}
	app.RefreshTrayMenu()
	app.RefreshTrayMenu()
	app.RefreshTrayMenu()
	if sets != 1 || app.menuBuilds != 1 {
		t.Fatalf("sets %d builds %d, want 1 / 1", sets, app.menuBuilds)
	}
	if last == nil || !menuHasLabel(last, "网卡：以太网 (192.168.1.10)") || !menuHasLabel(last, "切换方案：办公室 (10.0.0.2)") {
		t.Errorf("menu = %v", menuLabels(last))
	}
	// A new IP for the adapter: rebuilt.
	app.adapters[0].IPv4 = []string{"192.168.1.11"}
	app.RefreshTrayMenu()
	if sets != 2 || !menuHasLabel(last, "网卡：以太网 (192.168.1.11)") {
		t.Errorf("after the adapter moved: sets %d, menu %v", sets, menuLabels(last))
	}
	// A profile added: rebuilt; a profile's usage count changed: not (the
	// menu does not show it).
	app.profiles = append(app.profiles, model.Profile{Name: "家里", DHCP: true})
	app.RefreshTrayMenu()
	if sets != 3 || !menuHasLabel(last, "切换方案：家里 (DHCP)") {
		t.Errorf("after a profile was added: sets %d, menu %v", sets, menuLabels(last))
	}
	app.profiles[0].Usage++
	app.RefreshTrayMenu()
	if sets != 3 {
		t.Errorf("a usage count rebuilt the menu: sets %d", sets)
	}
	// Loading: the write items go, then come back.
	app.Loading = true
	app.RefreshTrayMenu()
	if sets != 4 || !menuHasLabel(last, "（正在读取方案与网卡…）") || !menuDisabled(last, "恢复自动获取 (DHCP)") || !menuDisabled(last, "刷新网卡数据") {
		t.Errorf("loading menu: sets %d, %v", sets, menuLabels(last))
	}
	app.Loading = false
	app.RefreshTrayMenu()
	if sets != 5 || menuDisabled(last, "恢复自动获取 (DHCP)") {
		t.Errorf("loaded menu: sets %d, %v", sets, menuLabels(last))
	}
}

func menuLabels(m *mygo.Menu) []string {
	var out []string
	for _, it := range m.Items() {
		out = append(out, fmt.Sprintf("%s(disabled=%v)", it.Label, it.Disabled))
	}
	return out
}

func menuHasLabel(m *mygo.Menu, label string) bool {
	for _, it := range m.Items() {
		if it.Label == label {
			return true
		}
	}
	return false
}

func menuDisabled(m *mygo.Menu, label string) bool {
	for _, it := range m.Items() {
		if it.Label == label {
			return it.Disabled
		}
	}
	return false
}

// TestInvalidateWindowsScoped: the scoped invalidation names the windows it
// was asked for and nothing else; the unscoped one names them all. Without a
// window nothing is posted (headless callers apply results themselves).
func TestInvalidateWindowsScoped(t *testing.T) {
	app := newTestApp(t)
	app.invalidateWindows("route")
	if len(app.lastInvalidated) != 1 || app.lastInvalidated[0] != "route" {
		t.Errorf("scoped = %v", app.lastInvalidated)
	}
	app.postAffecting([]string{"main"}, func() { t.Error("a post without a window must not run") })
	app.invalidateWindows()
	if app.lastInvalidated != nil {
		t.Errorf("unscoped = %v, want nil (all)", app.lastInvalidated)
	}
}

// TestSyncNewLoadsEverythingAtOnce is the synchronous path the tests and
// the old callers use: it ends loaded, not Loading, with the status bar's
// default line.
func TestSyncNewLoadsEverythingAtOnce(t *testing.T) {
	app := New(t.TempDir(), "test")
	if app.Loading || !app.Ready() || app.statusText() != "就绪" || app.busyNow() {
		t.Errorf("loading %v ready %v status %q busy %v", app.Loading, app.Ready(), app.statusText(), app.busyNow())
	}
}

// BenchmarkAdapterApply measures what a refresh sample costs on the UI
// thread: applyAdapters (filter, selection, lease merge) and the form
// reconciliation for 32 adapters (the AdapterFiltering input), with the
// machine reads excluded.
func BenchmarkAdapterApply(b *testing.B) {
	list := make([]netcfg.Adapter, 32)
	for i := range list {
		list[i] = netcfg.Adapter{Name: fmt.Sprintf("以太网 %02d", i), GUID: fmt.Sprintf("ETH-%02d", i), Index: i + 1, Up: true, IfType: 6,
			IPv4: []string{fmt.Sprintf("192.168.%d.10", i)}, Masks: []string{"255.255.255.0"}, Gateways: []string{"192.168.1.1"}, DNS: []string{"223.5.5.5"}}
		list[i].VirtualOrVPN = list[i].IsVirtualOrVPN()
	}
	app := &App{store: store.New(b.TempDir()), loaded: true, adapter: list[0].Name, adapterGUID: list[0].GUID}
	app.applyAdapters(list)
	b.ReportAllocs()
	for b.Loop() {
		app.applyAdapters(list)
		app.applyRefreshedData(list, app.host, false)
	}
}

// BenchmarkStateFingerprint measures the fingerprint the poll compares, for
// the same 32 adapters.
func BenchmarkStateFingerprint(b *testing.B) {
	list := make([]netcfg.Adapter, 32)
	for i := range list {
		list[i] = netcfg.Adapter{Name: fmt.Sprintf("以太网 %02d", i), GUID: fmt.Sprintf("ETH-%02d", i), Index: i + 1, Up: true, IfType: 6,
			IPv4: []string{fmt.Sprintf("192.168.%d.10", i)}, Masks: []string{"255.255.255.0"}, Gateways: []string{"192.168.1.1"}, DNS: []string{"223.5.5.5"}}
	}
	b.ReportAllocs()
	for b.Loop() {
		adapterFingerprint(list)
	}
}
