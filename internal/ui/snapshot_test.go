package ui

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/store"
)

// These tests run the configuration history against simulated adapters with
// GUIDs, a simulated write with a scripted read-back (fakeSystem), a
// temporary directory and a fake clock: nothing reaches netsh, the timer
// never runs on its own, and the ticks are the tests' own.

const (
	guidEth  = "{4D36E972-E325-11CE-BFC1-08002BE10318}"
	guidWlan = "{12345678-1234-1234-1234-123456789ABC}"
)

func guided(guid string, ad netcfg.Adapter) netcfg.Adapter {
	ad.GUID = guid
	return ad
}

func staticState(ip, dns string) netcfg.Adapter {
	ad := staticEth([]string{ip}, []string{"255.255.255.0"}, []string{"192.168.1.1"}, []string{dns})
	ad.Index = 12
	return ad
}

func fakeClock(a *App, at time.Time) *time.Time {
	a.Snap.now = func() time.Time { return at }
	return &at
}

// installFake points every system write and the read-back at the fake, so
// no test here can reach netsh whichever write a restore picks.
func installFake(t *testing.T, app *App, f *fakeSystem, samples ...netcfg.Adapter) {
	t.Helper()
	oldAddress, oldGateway, oldDNS := writeAddress, writeGateway, writeDNS
	f.install(t, app, samples...)
	writeAddress = func(r netcfg.Request) ([]string, error) {
		f.writes = append(f.writes, r)
		return nil, f.err
	}
	writeGateway = func(adapter string, gateways []model.Gateway) ([]string, error) {
		f.writes = append(f.writes, netcfg.Request{Adapter: adapter, Gateways: gateways})
		return nil, f.err
	}
	writeDNS = func(adapter string, servers []string) ([]string, error) {
		f.writes = append(f.writes, netcfg.Request{Adapter: adapter, DNS: servers})
		return nil, f.err
	}
	t.Cleanup(func() { writeAddress, writeGateway, writeDNS = oldAddress, oldGateway, oldDNS })
}

func historyFile(a *App, guid string) string {
	return filepath.Join(a.Store().SnapshotsPath(), store.SnapshotKey(guid)+".json")
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition never met")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestSaveSnapshotBeforePersistsAndFinishes is the pipeline's entry: a
// record is written before the change, with the scope, source and target
// the caller knows, and finished after it with the read-back and the
// verdict. An adapter without a GUID, or a history that cannot be written,
// is an error the caller must not write after.
func TestSaveSnapshotBeforePersistsAndFinishes(t *testing.T) {
	app := newTestApp(t)
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	fakeClock(app, base)
	before := guided(guidEth, staticState("192.168.1.20", "223.5.5.5"))
	useAdapters(app, []netcfg.Adapter{before})
	target := model.ConfigState{IPv4: []string{"192.168.1.30"}, Masks: []string{"255.255.255.0"}}
	id, err := app.SaveSnapshotBefore(before, model.ScopeAddresses|model.ScopeDNS, "仅应用 DNS 页", "北京总部", &target)
	if err != nil {
		t.Fatalf("SaveSnapshotBefore: %v", err)
	}
	if !strings.HasPrefix(id, guidEth+"@") {
		t.Errorf("id = %q", id)
	}
	if _, err := os.Stat(historyFile(app, guidEth)); err != nil {
		t.Fatalf("the history file was not written before the change: %v", err)
	}
	snap, ok := app.currentSnapshot()
	if !ok || snap.ID != id || snap.Summary != "192.168.1.20" || snap.GUID != guidEth {
		t.Errorf("the latest snapshot = %+v, %v", snap, ok)
	}
	_, rec := app.recordOf(id)
	if rec == nil || rec.Scope != model.ScopeAddresses|model.ScopeDNS || rec.Source != "仅应用 DNS 页" || rec.Location != "北京总部" ||
		rec.Target == nil || rec.Target.IPv4[0] != "192.168.1.30" || rec.Before.IPv4[0] != "192.168.1.20" || rec.Before.DNS[0] != "223.5.5.5" ||
		rec.After != nil || rec.Result != "" || rec.Adapter.GUID != guidEth || !rec.At.Equal(base) {
		t.Fatalf("record = %+v", rec)
	}
	if err := app.FinishSnapshot(id, staticState("192.168.1.20", "114.114.114.114"), "已验证"); err != nil {
		t.Fatalf("FinishSnapshot: %v", err)
	}
	_, rec = app.recordOf(id)
	if rec.After == nil || rec.After.DNS[0] != "114.114.114.114" || rec.Result != "已验证" || rec.InProgress() {
		t.Errorf("finished record = %+v", rec)
	}
	// The file holds it: a fresh app reads the same record.
	loaded, err := app.Store().LoadSnapshots(model.AdapterIdentity{GUID: guidEth})
	if err != nil || len(loaded.Entries) != 1 || loaded.Entries[0].Result != "已验证" {
		t.Errorf("file = %+v, %v", loaded, err)
	}
	// An adapter without a GUID: refused, nothing written, the window told.
	anon := staticState("10.0.0.1", "223.5.5.5")
	if _, err := app.SaveSnapshotBefore(anon, model.ScopeAll, "应用配置", "", nil); err == nil || !strings.Contains(err.Error(), "缺少 GUID") {
		t.Errorf("a GUID-less adapter = %v, want it refused", err)
	}
	if !strings.Contains(app.SnapshotErr(), "缺少 GUID") {
		t.Errorf("the window is not told: %q", app.SnapshotErr())
	}
	if _, err := os.Stat(historyFile(app, "")); !os.IsNotExist(err) {
		t.Error("something was written for the GUID-less adapter")
	}
	// A history that cannot be written: an error, and the file untouched.
	other := guided(guidWlan, staticState("10.0.0.2", "223.5.5.5"))
	if err := os.MkdirAll(historyFile(app, guidWlan), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := app.SaveSnapshotBefore(other, model.ScopeAll, "应用配置", "", nil); err == nil || !strings.Contains(err.Error(), "未执行变更") {
		t.Errorf("an unwritable history = %v, want the caller told not to write", err)
	}
	if err := app.FinishSnapshot("bogus", netcfg.Adapter{}, "x"); err == nil {
		t.Error("finishing a bogus id succeeded")
	}
	if err := app.FinishSnapshot(guidWlan+"@nope", netcfg.Adapter{}, "x"); err == nil {
		t.Error("finishing a missing record succeeded")
	}
}

// TestCaptureSnapshotPersistsForGuidedAdapter checks the one-click paths'
// capture: with a GUID the record is persisted before the change and feeds
// 回退上次; without one the snapshot lives in memory only, as before.
func TestCaptureSnapshotPersistsForGuidedAdapter(t *testing.T) {
	app := newTestApp(t)
	eth := guided(guidEth, staticState("192.168.1.20", "223.5.5.5"))
	useAdapters(app, []netcfg.Adapter{eth})
	app.captureSnapshot("以太网")
	snap, ok := app.currentSnapshot()
	if !ok || snap.ID == "" || snap.Summary != "192.168.1.20" {
		t.Fatalf("snapshot = %+v, %v", snap, ok)
	}
	if _, err := os.Stat(historyFile(app, guidEth)); err != nil {
		t.Fatalf("no history file: %v", err)
	}
	_, rec := app.recordOf(snap.ID)
	if rec == nil || rec.Source != snapshotSourceChange || rec.Scope != model.ScopeAll {
		t.Errorf("record = %+v", rec)
	}
	app2 := newTestApp(t)
	plain := staticState("192.168.10.20", "223.5.5.5")
	useAdapters(app2, []netcfg.Adapter{plain})
	app2.captureSnapshot("以太网")
	if snap, ok := app2.currentSnapshot(); !ok || snap.ID != "" || snap.Summary != "192.168.10.20" {
		t.Errorf("memory-only snapshot = %+v, %v", snap, ok)
	}
	if _, err := os.Stat(filepath.Join(app2.Store().SnapshotsPath(), ".json")); err == nil {
		t.Error("a file was written without a GUID")
	}
	if app2.SnapshotErr() == "" {
		t.Error("the window is not told about the GUID-less snapshot")
	}
	app2.captureSnapshot("不存在")
	if _, ok := app2.snapshots["不存在"]; ok {
		t.Error("capturing an unknown adapter made a snapshot")
	}
}

// TestRestoreChecksIdentityAndExternalChanges checks the restore's guards:
// a record restores only onto the adapter with its GUID; a change made
// outside since the record's read-back needs the confirmation; with the
// confirmation the write is the recorded one, read back, and recorded; the
// live state already matching restores nothing; a second start while one
// is in flight writes nothing.
func TestRestoreChecksIdentityAndExternalChanges(t *testing.T) {
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	newRecord := func(t *testing.T) (*App, string, *fakeSystem) {
		t.Helper()
		app := newTestApp(t)
		fakeClock(app, base)
		before := guided(guidEth, staticState("192.168.1.20", "223.5.5.5"))
		after := guided(guidEth, staticState("192.168.1.10", "114.114.114.114"))
		useAdapters(app, []netcfg.Adapter{before})
		id, err := app.SaveSnapshotBefore(before, model.ScopeAll, "应用配置", "北京", nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := app.FinishSnapshot(id, after, "已验证"); err != nil {
			t.Fatal(err)
		}
		app.adapters = []netcfg.Adapter{after}
		f := &fakeSystem{}
		installFake(t, app, f, after, before)
		return app, id, f
	}
	// The adapter is gone: no write, the status says why.
	app, id, f := newRecord(t)
	app.adapters = []netcfg.Adapter{guided(guidWlan, staticState("10.0.0.1", "223.5.5.5"))}
	app.allAdapters = app.adapters
	app.RestoreSnapshot(id, true)
	waitIdle(t, app)
	if len(f.writes) != 0 || !strings.Contains(app.statusText(), "已不存在或被更换") {
		t.Errorf("gone: writes %d, status %q", len(f.writes), app.statusText())
	}
	// An external change since the read-back: the restore waits for the
	// confirmation, naming the fields.
	app, id, f = newRecord(t)
	edited := guided(guidEth, staticState("192.168.1.10", "9.9.9.9"))
	app.adapters = []netcfg.Adapter{edited}
	app.RestoreSnapshot(id, false)
	waitIdle(t, app)
	if len(f.writes) != 0 || app.Snap.ConfirmID != id || len(app.Snap.ConfirmWhy) == 0 || !strings.Contains(app.statusText(), "外部修改") {
		t.Fatalf("external change: writes %d, confirm %q, why %v, status %q", len(f.writes), app.Snap.ConfirmID, app.Snap.ConfirmWhy, app.statusText())
	}
	if joined := strings.Join(app.Snap.ConfirmWhy, "\n"); !strings.Contains(joined, "DNS") || !strings.Contains(joined, "9.9.9.9") {
		t.Errorf("the confirmation does not name the external change: %q", joined)
	}
	// Confirmed: the write is the recorded state, read back, recorded.
	app.RestoreSnapshot(id, true)
	waitIdle(t, app)
	if len(f.writes) != 1 || f.writes[0].IPv4[0] != "192.168.1.20" || f.writes[0].DNS[0] != "223.5.5.5" || f.writes[0].Gateways[0].Addr != "192.168.1.1" {
		t.Fatalf("writes = %+v", f.writes)
	}
	if !strings.HasPrefix(app.statusText(), "✓ 已恢复 [以太网] 至 192.168.1.20，已验证") {
		t.Errorf("status = %q", app.statusText())
	}
	if app.Snap.ConfirmID != "" {
		t.Error("the confirmation stayed open")
	}
	h, _ := app.historyFor(guidEth)
	if len(h.Entries) != 2 || h.Entries[0].Source != snapshotSourceRestore || h.Entries[0].Result != "已验证" || h.Entries[0].Before.IPv4[0] != "192.168.1.10" || h.Entries[0].After.IPv4[0] != "192.168.1.20" {
		t.Errorf("history after the restore = %+v", h.Entries)
	}
	// No external change: the restore goes through at once.
	app, id, f = newRecord(t)
	app.RestoreSnapshot(id, false)
	waitIdle(t, app)
	if len(f.writes) != 1 || !strings.HasPrefix(app.statusText(), "✓ 已恢复") {
		t.Errorf("clean restore: writes %d, status %q", len(f.writes), app.statusText())
	}
	// The live state already is the recorded one: nothing to do.
	app, id, f = newRecord(t)
	app.adapters = []netcfg.Adapter{guided(guidEth, staticState("192.168.1.20", "223.5.5.5"))}
	app.RestoreSnapshot(id, false)
	waitIdle(t, app)
	if len(f.writes) != 0 || !strings.Contains(app.statusText(), "无需恢复") {
		t.Errorf("already matching: writes %d, status %q", len(f.writes), app.statusText())
	}
	// Two starts while one is in flight: one write.
	app, id, f = newRecord(t)
	app.RestoreSnapshot(id, true)
	app.RestoreSnapshot(id, true)
	waitIdle(t, app)
	if len(f.writes) != 1 {
		t.Errorf("double start wrote %d times", len(f.writes))
	}
	// A failing write is recorded as such and the status carries the error.
	app, id, f = newRecord(t)
	f.err = os.ErrPermission
	app.RestoreSnapshot(id, true)
	waitIdle(t, app)
	h, _ = app.historyFor(guidEth)
	if len(h.Entries) != 2 || !strings.HasPrefix(h.Entries[0].Result, "失败") {
		t.Errorf("failed restore record = %+v", h.Entries)
	}
	if app.SnapshotErr() != "" {
		t.Errorf("history error = %q", app.SnapshotErr())
	}
}

// TestRollbackSnapshotUsesTheRecord checks 回退上次 with a persisted record:
// the write is the record's, with its checks.
func TestRollbackSnapshotUsesTheRecord(t *testing.T) {
	app := newTestApp(t)
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	fakeClock(app, base)
	before := guided(guidEth, staticState("192.168.1.20", "223.5.5.5"))
	useAdapters(app, []netcfg.Adapter{before})
	app.captureSnapshot("以太网")
	snap, _ := app.currentSnapshot()
	after := guided(guidEth, staticState("192.168.1.10", "114.114.114.114"))
	app.adapters = []netcfg.Adapter{after}
	if err := app.FinishSnapshot(snap.ID, after, "已验证"); err != nil {
		t.Fatal(err)
	}
	f := &fakeSystem{}
	installFake(t, app, f, after, before)
	app.rollbackSnapshot()
	waitIdle(t, app)
	if len(f.writes) != 1 || f.writes[0].IPv4[0] != "192.168.1.20" {
		t.Fatalf("writes = %+v", f.writes)
	}
	if !strings.HasPrefix(app.statusText(), "✓ 已回退 [以太网] 至 192.168.1.20，已验证") {
		t.Errorf("status = %q", app.statusText())
	}
	// An external change since the read-back holds the one-click rollback
	// for the confirmation too.
	app.captureSnapshot("以太网")
	snap, _ = app.currentSnapshot()
	_ = app.FinishSnapshot(snap.ID, guided(guidEth, staticState("192.168.1.10", "114.114.114.114")), "已验证")
	app.adapters = []netcfg.Adapter{guided(guidEth, staticState("192.168.1.10", "8.8.8.8"))}
	f2 := &fakeSystem{}
	installFake(t, app, f2, before, before)
	app.rollbackSnapshot()
	waitIdle(t, app)
	if len(f2.writes) != 0 || app.Snap.ConfirmID != snap.ID {
		t.Errorf("rollback over an external change: writes %d, confirm %q", len(f2.writes), app.Snap.ConfirmID)
	}
}

// TestTimedRestoreWithFakeClock drives the temporary configurations: the
// plan fires at its due time, not before; the confirm window fires earlier
// unless kept; extending pushes the due time; a plan held by an external
// change stays for the user; the restore is recorded under its source.
func TestTimedRestoreWithFakeClock(t *testing.T) {
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	app := newTestApp(t)
	now := fakeClock(app, base)
	before := guided(guidEth, staticState("192.168.1.20", "223.5.5.5"))
	after := guided(guidEth, staticState("192.168.1.10", "114.114.114.114"))
	useAdapters(app, []netcfg.Adapter{before})
	f := &fakeSystem{}
	installFake(t, app, f, after, before)
	var ids []string
	for i := 0; i < 4; i++ {
		useAdapters(app, []netcfg.Adapter{before})
		*now = base.Add(time.Duration(i) * time.Second)
		id, err := app.SaveSnapshotBefore(before, model.ScopeAll, "应用配置", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := app.FinishSnapshot(id, after, "已验证"); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if ids[0] == ids[1] || ids[2] == ids[3] {
		t.Fatalf("records share ids: %v", ids)
	}
	app.adapters = []netcfg.Adapter{after}
	T0 := base.Add(10 * time.Second)
	*now = T0
	// A 30 minute plan: nothing at 29, the restore at 31.
	if err := app.ScheduleRestore(ids[0], 30, 0); err != nil {
		t.Fatal(err)
	}
	if n := len(app.PendingRestores()); n != 1 {
		t.Fatalf("pending = %d", n)
	}
	if !strings.HasPrefix(app.statusText(), "⏱") {
		t.Errorf("status = %q", app.statusText())
	}
	*now = T0.Add(29 * time.Minute)
	app.snapshotTick(*now)
	if len(f.writes) != 0 {
		t.Fatal("the restore fired before its time")
	}
	*now = T0.Add(31 * time.Minute)
	app.snapshotTick(*now)
	waitIdle(t, app)
	waitFor(t, func() bool { return len(f.writes) == 1 })
	if f.writes[0].IPv4[0] != "192.168.1.20" {
		t.Errorf("write = %+v", f.writes[0])
	}
	if len(app.PendingRestores()) != 0 {
		t.Errorf("pending after the restore = %d", len(app.PendingRestores()))
	}
	if _, rec := app.recordOf(ids[0]); rec == nil || rec.Restore != nil {
		t.Errorf("the record's plan survived the restore: %+v", rec)
	}
	h, _ := app.historyFor(guidEth)
	if h.Entries[0].Source != snapshotSourceTimed {
		t.Errorf("the restore's record = %+v", h.Entries[0])
	}
	// Confirm window: kept within it, the change stays; not kept, it goes
	// back at the end of the window, long before the plan's time.
	app.adapters = []netcfg.Adapter{after}
	*now = T0.Add(32 * time.Minute)
	if err := app.ScheduleRestore(ids[1], 60, 15); err != nil {
		t.Fatal(err)
	}
	if err := app.KeepRestore(ids[1]); err != nil {
		t.Fatal(err)
	}
	*now = T0.Add(time.Hour)
	app.snapshotTick(*now)
	if len(f.writes) != 1 {
		t.Fatal("a kept change was restored")
	}
	if _, rec := app.recordOf(ids[1]); rec == nil || rec.Restore != nil || rec.Note != "已保留" {
		t.Errorf("kept record = %+v", rec)
	}
	app.adapters = []netcfg.Adapter{after}
	*now = T0.Add(time.Hour)
	if err := app.ScheduleRestore(ids[2], 60, 15); err != nil {
		t.Fatal(err)
	}
	*now = T0.Add(time.Hour + 10*time.Second)
	app.snapshotTick(*now)
	if len(f.writes) != 1 {
		t.Fatal("fired inside the confirm window")
	}
	*now = T0.Add(time.Hour + 16*time.Second)
	app.snapshotTick(*now)
	waitIdle(t, app)
	waitFor(t, func() bool { return len(f.writes) == 2 })
	h, _ = app.historyFor(guidEth)
	if h.Entries[0].Source != snapshotSourceConfirm {
		t.Errorf("unconfirmed restore record = %+v", h.Entries[0])
	}
	// Extending: the due time moves; the restore fires at the new time.
	app.adapters = []netcfg.Adapter{after}
	*now = T0.Add(2 * time.Hour)
	if err := app.ScheduleRestore(ids[3], 30, 0); err != nil {
		t.Fatal(err)
	}
	if err := app.ExtendRestore(ids[3], 15); err != nil {
		t.Fatal(err)
	}
	if _, rec := app.recordOf(ids[3]); rec == nil || rec.Restore == nil || rec.Restore.Extended != 1 || !rec.Restore.Due.Equal(T0.Add(2*time.Hour+45*time.Minute)) {
		t.Fatalf("extended plan = %+v", rec)
	}
	*now = T0.Add(2*time.Hour + 31*time.Minute)
	app.snapshotTick(*now)
	if len(f.writes) != 2 {
		t.Fatal("fired at the old time")
	}
	// Held: an external change before the due time keeps the restore for the
	// user, and later ticks do not write.
	edited := guided(guidEth, staticState("192.168.1.10", "9.9.9.9"))
	app.adapters = []netcfg.Adapter{edited}
	*now = T0.Add(2*time.Hour + 46*time.Minute)
	app.snapshotTick(*now)
	waitIdle(t, app)
	if len(f.writes) != 2 {
		t.Fatal("a held plan wrote")
	}
	if _, rec := app.recordOf(ids[3]); rec == nil || rec.Restore == nil || rec.Restore.Held != "外部修改" {
		t.Fatalf("held record = %+v", rec)
	}
	*now = T0.Add(3 * time.Hour)
	app.snapshotTick(*now)
	app.snapshotTick(*now)
	if len(f.writes) != 2 {
		t.Fatal("a held plan wrote on a later tick")
	}
	if text, important := app.SnapshotCountdownText(); text == "" || !important {
		t.Errorf("countdown text = %q, important %v", text, important)
	}
	// The user confirms: the write goes through and the plan is done.
	app.RestoreSnapshot(ids[3], true)
	waitIdle(t, app)
	if len(f.writes) != 3 {
		t.Errorf("confirmed restore wrote %d times in total", len(f.writes))
	}
	if err := app.ScheduleRestore(ids[0], -1, 0); err == nil {
		t.Error("a negative duration was accepted")
	}
	if err := app.ExtendRestore(ids[1], 15); err == nil {
		t.Error("extending a kept record succeeded")
	}
}

// TestStartupFindsUnfinishedPlans is the abnormal exit: the plans the last
// run left are found at the next start, expired or session ones counted as
// unfinished, a plan still in the future not; nothing is restored by itself.
func TestStartupFindsUnfinishedPlans(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	first := New(dir, "test")
	now := fakeClock(first, base)
	eth := guided(guidEth, staticState("192.168.1.20", "223.5.5.5"))
	wlan := guided(guidWlan, staticState("10.0.0.20", "223.5.5.5"))
	wlan.Name = "WLAN"
	third := guided("{AAAAAAAA-AAAA-AAAA-AAAA-AAAAAAAAAAAA}", staticState("10.0.1.20", "223.5.5.5"))
	for i, ad := range []netcfg.Adapter{eth, wlan, third} {
		useAdapters(first, []netcfg.Adapter{ad})
		id, err := first.SaveSnapshotBefore(ad, model.ScopeAll, "应用配置", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		switch i {
		case 0:
			err = first.ScheduleRestore(id, 30, 0) // expired by the next start
		case 1:
			err = first.ScheduleRestore(id, 0, 0) // session
		case 2:
			// Still in the future at the next start.
			*now = base.Add(2 * time.Hour)
			err = first.ScheduleRestore(id, 600, 0)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(first.PendingRestores()) != 3 {
		t.Fatalf("pending before the exit = %d", len(first.PendingRestores()))
	}
	// The next run, two hours later: the start uses the real clock, so the
	// test re-reads the histories under its own.
	second := New(dir, "test")
	fakeClock(second, base.Add(2*time.Hour))
	second.mu.Lock()
	second.status = "就绪"
	second.mu.Unlock()
	second.loadSnapshots()
	second.announceUnfinishedSnapshots()
	if second.Snap.timerOn {
		t.Error("the timer runs without a window")
	}
	if n := second.UnfinishedSnapshots(); n != 2 {
		t.Errorf("unfinished at start = %d, want the expired and the session plan", n)
	}
	if !strings.HasPrefix(second.statusText(), "⚠ 发现 2 项") {
		t.Errorf("status = %q", second.statusText())
	}
	if len(second.PendingRestores()) != 3 {
		t.Errorf("pending after the start = %d", len(second.PendingRestores()))
	}
	// The window shows the start's finding and the pending plans with their
	// state; the expired one says it is due.
	tt := ui.NewTester(second.SnapshotHistoryView, 1000, 720)
	for _, want := range []string{"上次运行未完成 2 项", "待恢复 3 项", "已到期，即将恢复", "退出时恢复", "配置历史"} {
		if !tt.HasText(want) {
			t.Errorf("window is missing %q", want)
		}
	}
	// The expired plan's restore writes: the adapter holds the changed state.
	f := &fakeSystem{}
	installFake(t, second, f, eth, eth)
	useAdapters(second, []netcfg.Adapter{guided(guidEth, staticState("192.168.1.10", "114.114.114.114"))})
	second.snapshotTick(base.Add(2 * time.Hour))
	waitIdle(t, second)
	if len(f.writes) != 1 || f.writes[0].IPv4[0] != "192.168.1.20" {
		t.Errorf("expired plan restore wrote %d times: %+v", len(f.writes), f.writes)
	}
	// A fresh start with nothing pending says nothing.
	third_ := newTestApp(t)
	if third_.UnfinishedSnapshots() != 0 || strings.Contains(third_.statusText(), "未完成") {
		t.Errorf("fresh start: %d, %q", third_.UnfinishedSnapshots(), third_.statusText())
	}
}

// TestExitPromptWithPendingPlans checks the exit: with a plan pending the
// quit waits for the user's answer, keep-all keeps them and quits, and
// restore-all restores first; without a plan the quit is at once.
func TestExitPromptWithPendingPlans(t *testing.T) {
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	app := newTestApp(t)
	now := fakeClock(app, base)
	var quits int32
	quit := func() { atomic.AddInt32(&quits, 1) }
	app.RequestQuit(quit)
	if atomic.LoadInt32(&quits) != 1 {
		t.Fatal("a quit with nothing pending did not quit")
	}
	before := guided(guidEth, staticState("192.168.1.20", "223.5.5.5"))
	after := guided(guidEth, staticState("192.168.1.10", "114.114.114.114"))
	useAdapters(app, []netcfg.Adapter{before})
	id, err := app.SaveSnapshotBefore(before, model.ScopeAll, "应用配置", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = app.FinishSnapshot(id, after, "已验证")
	app.adapters = []netcfg.Adapter{after}
	f := &fakeSystem{}
	installFake(t, app, f, after, before)
	if err := app.ScheduleRestore(id, 0, 0); err != nil {
		t.Fatal(err)
	}
	app.RequestQuit(quit)
	if atomic.LoadInt32(&quits) != 1 || !app.Snap.ExitOpen {
		t.Fatal("the quit did not wait for the user")
	}
	app.ExitCancel()
	if app.Snap.ExitOpen || atomic.LoadInt32(&quits) != 1 {
		t.Error("cancel did not close the question")
	}
	app.RequestQuit(quit)
	app.ExitKeepAll()
	if atomic.LoadInt32(&quits) != 2 || len(app.PendingRestores()) != 0 {
		t.Errorf("keep-all: quits %d, pending %d", quits, len(app.PendingRestores()))
	}
	// Restore-all: the write goes through before the quit.
	*now = base.Add(time.Minute)
	id2, err := app.SaveSnapshotBefore(after, model.ScopeAll, "应用配置", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = app.FinishSnapshot(id2, before, "已验证")
	if err := app.ScheduleRestore(id2, 0, 0); err != nil {
		t.Fatal(err)
	}
	// The adapter holds the later state; the restore puts the earlier one back.
	app.adapters = []netcfg.Adapter{before}
	app.RequestQuit(quit)
	app.ExitRestoreAll()
	waitIdle(t, app)
	waitFor(t, func() bool { return atomic.LoadInt32(&quits) == 3 })
	if len(f.writes) != 1 || f.writes[0].IPv4[0] != "192.168.1.10" {
		t.Errorf("restore-all wrote %d times: %+v", len(f.writes), f.writes)
	}
	if _, rec := app.recordOf(id2); rec.Restore != nil {
		t.Errorf("the plan survived: %+v", rec)
	}
}

// TestSnapshotHistoryWindowAndActions drives the window: the timeline, the
// filters, the plan editor, the note, the lock, the compare panel, 另存预设,
// and the main window's entry and countdown.
func TestSnapshotHistoryWindowAndActions(t *testing.T) {
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	app := newTestApp(t)
	now := fakeClock(app, base)
	eth := guided(guidEth, staticState("192.168.1.20", "223.5.5.5"))
	wlan := guided(guidWlan, staticState("10.0.0.20", "223.5.5.5"))
	wlan.Name = "WLAN"
	useAdapters(app, []netcfg.Adapter{eth})
	idEth, err := app.SaveSnapshotBefore(eth, model.ScopeAll, "应用配置", "北京", nil)
	if err != nil {
		t.Fatal(err)
	}
	useAdapters(app, []netcfg.Adapter{wlan})
	*now = base.Add(30 * time.Second)
	idWlan, err := app.SaveSnapshotBefore(wlan, model.ScopeDNS, "仅应用 DNS 页", "上海", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = app.FinishSnapshot(idWlan, guided(guidWlan, staticState("10.0.0.20", "114.114.114.114")), "部分验证")
	*now = base.Add(time.Minute)
	if err := app.ScheduleRestore(idWlan, 30, 0); err != nil {
		t.Fatal(err)
	}
	app.Snap.Adapter = snapshotFilterAllAdapters
	// The focus follows the selected adapter by its GUID, when it has a history.
	useAdapters(app, []netcfg.Adapter{eth, wlan})
	app.adapter = "以太网"
	app.snapshotHistoryFocus()
	if app.Snap.Adapter != "以太网" {
		t.Errorf("the window did not focus the selected adapter's history: %q", app.Snap.Adapter)
	}
	app.Snap.Adapter = snapshotFilterAllAdapters
	tt := ui.NewTester(app.SnapshotHistoryView, 1000, 720)
	for _, want := range []string{"配置历史（按网卡 GUID 记录）", "临时配置与倒计时", "以太网", "WLAN", "应用配置", "仅应用 DNS 页", "北京", "上海",
		"192.168.1.20", "部分验证", "30:00 后恢复", "恢复", "对比", "另存预设", "锁定", "备注", "临时…", "保留", "+15 分钟", "立即恢复"} {
		if !tt.HasText(want) {
			t.Errorf("window is missing %q: %v", want, tt.Texts()[:6])
		}
	}
	// The filters narrow the timeline (the pending panel above it is not
	// filtered: a temporary configuration stays in sight whatever the filter).
	app.Snap.Adapter = "WLAN"
	tt.Frame()
	if tt.HasText("192.168.1.20") || tt.HasText("北京") || !tt.HasText("10.0.0.20") {
		t.Error("the adapter filter did not narrow")
	}
	app.Snap.Adapter = snapshotFilterAllAdapters
	app.Snap.Location = "北京"
	tt.Frame()
	if tt.HasText("上海") || !tt.HasText("192.168.1.20") {
		t.Error("the location filter did not narrow")
	}
	app.Snap.Location = snapshotFilterAllLocations
	app.Snap.Query = "部分验证"
	tt.Frame()
	if tt.HasText("192.168.1.20") || !tt.HasText("10.0.0.20") {
		t.Error("the query did not narrow")
	}
	app.Snap.Query = ""
	// 对比 opens the comparison with the live adapter.
	if err := tt.Click("对比"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Snap.Selected == "" || !tt.HasText("记录（恢复后）") || !tt.HasText("判定") {
		var got []string
		for _, s := range tt.Texts() {
			if strings.Contains(s, "对比") || strings.Contains(s, "记录") || strings.Contains(s, "判定") || strings.Contains(s, "网卡") {
				got = append(got, s)
			}
		}
		t.Errorf("compare panel: selected %q, texts %v", app.Snap.Selected, got)
	}
	// 锁定 and 备注: the record changes and is saved.
	if err := tt.Click("锁定"); err != nil {
		t.Fatal(err)
	}
	if _, rec := app.recordOf(idWlan); rec == nil || !rec.Locked {
		t.Errorf("lock: %+v", rec)
	}
	if err := tt.Click("备注"); err != nil {
		t.Fatal(err)
	}
	app.Snap.NoteText = "客户现场"
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	if _, rec := app.recordOf(idWlan); rec == nil || rec.Note != "客户现场" {
		t.Errorf("note: %+v", rec)
	}
	// 临时… opens the plan editor; 设定 schedules.
	if err := tt.Click("临时…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("确认时限") || !tt.HasText("本次会话") {
		t.Error("the plan editor is not shown")
	}
	if err := tt.Click("15 分钟"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("60 秒"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("设定"); err != nil {
		t.Fatal(err)
	}
	if _, rec := app.recordOf(idWlan); rec == nil || rec.Restore == nil || rec.Restore.Minutes != 15 || rec.Restore.Confirm == nil || rec.Restore.Confirm.Seconds != 60 {
		t.Errorf("plan after 设定 = %+v", rec)
	}
	// 保留 from the pending panel drops the plan.
	tt.Frame()
	if err := tt.Click("保留"); err != nil {
		t.Fatal(err)
	}
	if _, rec := app.recordOf(idWlan); rec.Restore != nil {
		t.Errorf("plan survived 保留: %+v", rec)
	}
	// 另存预设 stores the first row's recorded state (WLAN's) as a preset.
	tt.Frame()
	if err := tt.Click("另存预设"); err != nil {
		t.Fatal(err)
	}
	var preset bool
	for _, p := range app.profiles {
		if len(p.IPv4) > 0 && p.IPv4[0] == "10.0.0.20" && p.DNS[0] == "223.5.5.5" && strings.HasPrefix(p.Name, "快照 WLAN") {
			preset = true
		}
	}
	if !preset || !strings.HasPrefix(app.statusText(), "✓ 已另存为预设") {
		t.Errorf("preset = %v, status %q", preset, app.statusText())
	}
	// A new record on the other adapter: the main window shows the entry
	// and, with a plan, the countdown and 保留.
	useAdapters(app, []netcfg.Adapter{eth})
	idEth2, err := app.SaveSnapshotBefore(eth, model.ScopeAll, "应用配置", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = app.FinishSnapshot(idEth2, eth, "已验证")
	if err := app.ScheduleRestore(idEth2, 30, 0); err != nil {
		t.Fatal(err)
	}
	app.adapter = "以太网"
	mt := ui.NewTester(app.MainView, 1020, 620)
	for _, want := range []string{"配置历史", "[以太网] 30:00 后恢复", "保留"} {
		if !mt.HasText(want) {
			t.Errorf("main window is missing %q", want)
		}
	}
	// The first record of 以太网 was completed by the second capture.
	if _, rec := app.recordOf(idEth); rec == nil || rec.Result != "下次变更前读取" {
		t.Errorf("the first record was not completed: %+v", rec)
	}
	// The toolbox lists the entry.
	tb := ui.NewTester(app.ToolboxView, 480, 636)
	if !tb.HasText("配置历史与恢复") {
		t.Error("the toolbox has no entry")
	}
}
