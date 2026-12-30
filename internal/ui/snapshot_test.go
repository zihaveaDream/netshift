package ui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/hostsys"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/store"
)

// These tests run the configuration history against simulated adapters with
// GUIDs, a simulated write with a scripted read-back, a temporary directory
// and a fake clock: nothing reaches netsh, the timer never runs on its own,
// and the ticks are the tests' own. With A2 the DNS source and the metric
// are separate readings: an adapter the tests want restored with its DNS
// carries DNSMode (manualDNS/autoDNS); one without it is unknown, and a
// restore then leaves the DNS alone.

const (
	guidEth  = "{4D36E972-E325-11CE-BFC1-08002BE10318}"
	guidWlan = "{12345678-1234-1234-1234-123456789ABC}"
)

func guided(guid string, ad netcfg.Adapter) netcfg.Adapter {
	ad.GUID = guid
	return ad
}

// staticState is a static 以太网 with ip and dns, the DNS source unread.
func staticState(ip, dns string) netcfg.Adapter {
	ad := staticEth([]string{ip}, []string{"255.255.255.0"}, []string{"192.168.1.1"}, []string{dns})
	// 快照测试独立指定网卡身份和 DNS 来源，避免继承执行测试的默认值。
	ad.GUID = ""
	ad.DNSMode = netcfg.DNSConfig{}
	ad.Index = 12
	ad.GatewayMetrics = map[string]int{"192.168.1.1": 0}
	return ad
}

// manualDNS marks the adapter's DNS source as read: static, with servers
// (none when servers is empty).
func manualDNS(ad netcfg.Adapter, servers ...string) netcfg.Adapter {
	ad.DNS = append([]string(nil), servers...)
	ad.DNSMode = netcfg.DNSConfig{Mode: model.ModeManual, Servers: append([]string(nil), servers...)}
	return ad
}

// autoDNS marks the adapter's DNS source as read: from DHCP.
func autoDNS(ad netcfg.Adapter, servers ...string) netcfg.Adapter {
	ad.DNS = append([]string(nil), servers...)
	ad.DNSMode = netcfg.DNSConfig{Mode: model.ModeAuto, Servers: append([]string(nil), servers...)}
	return ad
}

// metricRead marks the interface metric as read.
func metricRead(ad netcfg.Adapter, value int, automatic netcfg.Known) netcfg.Adapter {
	ad.InterfaceMetric = netcfg.InterfaceMetric{Value: value, Automatic: automatic, Read: true}
	return ad
}

// fakeClock fixes the app's clock and re-reads the start under it, so the
// records the tests take afterwards belong to this run, not to "the last".
func fakeClock(a *App, at time.Time) *time.Time {
	a.Snap.now = func() time.Time { return at }
	a.loadSnapshots()
	return &at
}

// snapFake is the simulated system: every write is recorded, the first
// error is returned for every write while set, and okWrites counts the
// writes that went through.
type snapFake struct {
	writes   []netcfg.Request
	err      error
	okWrites int
}

// installFake points every system write and the read-back at the fake, so
// no test here can reach netsh whichever write a restore picks. The machine
// lists *live until a write goes through and *restored from then on; a test
// moves the two as the machine would change. A restore with the address in
// scope is one write (address, gateways and DNS as its modes say); the
// metric alone, the gateways alone and the DNS alone are one write each.
func installFake(t *testing.T, app *App, f *snapFake, live, restored *[]netcfg.Adapter) {
	t.Helper()
	oldWrite, oldAddress, oldGateway, oldDNS := writeRequest, writeAddress, writeGateway, writeDNSRequest
	oldList, oldLimit, oldEvery := readbackList, staticPollLimit, staticPollEvery
	staticPollLimit, staticPollEvery = 150*time.Millisecond, 5*time.Millisecond
	record := func(r netcfg.Request) ([]string, error) {
		f.writes = append(f.writes, r)
		if f.err == nil {
			f.okWrites++
		}
		return nil, f.err
	}
	writeRequest = record
	writeAddress = record
	writeGateway = func(adapter string, gateways []model.Gateway) ([]string, error) {
		return record(netcfg.Request{Adapter: adapter, Gateways: gateways})
	}
	writeDNSRequest = record
	readbackList = func() ([]netcfg.Adapter, error) {
		if f.okWrites > 0 {
			return append([]netcfg.Adapter(nil), (*restored)...), nil
		}
		return append([]netcfg.Adapter(nil), (*live)...), nil
	}
	t.Cleanup(func() {
		writeRequest, writeAddress, writeGateway, writeDNSRequest = oldWrite, oldAddress, oldGateway, oldDNS
		readbackList, staticPollLimit, staticPollEvery = oldList, oldLimit, oldEvery
	})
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

// recordSnapshot saves a record of before and finishes it with after, the
// way the pipeline does.
func recordSnapshot(t *testing.T, app *App, before, after netcfg.Adapter, scope model.Scope, result string) string {
	t.Helper()
	id, err := app.SaveSnapshotBefore(before, scope, "应用配置", "北京", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.FinishSnapshot(id, after, result); err != nil {
		t.Fatal(err)
	}
	return id
}

// TestSnapshotPipelinePersistsAndFinishes is the pipeline's entry: a
// record is written before the change, with the scope, source and target
// the caller knows, and finished after it with the read-back and the
// verdict. An adapter without a GUID, or a history that cannot be written,
// is an error the caller must not write after, and nothing stays in memory.
func TestSnapshotPipelinePersistsAndFinishes(t *testing.T) {
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	app := newTestApp(t)
	fakeClock(app, base)
	before := manualDNS(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), "223.5.5.5")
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
	if !ok || snap.ID != id || snap.Summary != "192.168.1.20" || snap.GUID != guidEth || snap.Name != "以太网" {
		t.Errorf("the latest snapshot = %+v, %v", snap, ok)
	}
	_, rec := app.recordOf(id)
	if rec == nil || rec.Scope != model.ScopeAddresses|model.ScopeDNS || rec.Source != "仅应用 DNS 页" || rec.Location != "北京总部" ||
		rec.Target == nil || rec.Target.IPv4[0] != "192.168.1.30" || rec.Before.IPv4[0] != "192.168.1.20" || rec.Before.DNS[0] != "223.5.5.5" ||
		rec.After != nil || rec.Result != "" || rec.Adapter.GUID != guidEth || !rec.At.Equal(base) || !rec.Before.DNSKnown() {
		t.Fatalf("record = %+v", rec)
	}
	after := manualDNS(guided(guidEth, staticState("192.168.1.20", "114.114.114.114")), "114.114.114.114")
	if err := app.FinishSnapshot(id, after, "已验证"); err != nil {
		t.Fatalf("FinishSnapshot: %v", err)
	}
	_, rec = app.recordOf(id)
	if rec.After == nil || rec.After.DNS[0] != "114.114.114.114" || rec.Result != "已验证" || rec.InProgress() || !rec.After.DNSKnown() {
		t.Errorf("finished record = %+v", rec)
	}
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
	// A history that cannot be written: an error naming the reason, nothing
	// in memory for it (no record).
	other := manualDNS(guided(guidWlan, staticState("10.0.0.2", "223.5.5.5")), "223.5.5.5")
	other.Name = "WLAN"
	if err := os.MkdirAll(historyFile(app, guidWlan), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := app.SaveSnapshotBefore(other, model.ScopeAll, "应用配置", "", nil); err == nil || !strings.Contains(err.Error(), "未执行变更") {
		t.Errorf("an unwritable history = %v, want the caller told not to write", err)
	}
	if e, _ := app.entry(guidWlan); len(e.h.Entries) != 0 {
		t.Errorf("the refused save left a record in memory: %+v", e.h.Entries)
	}
	if err := app.FinishSnapshot("bogus", netcfg.Adapter{}, "x"); err == nil {
		t.Error("finishing a bogus id succeeded")
	}
	if err := app.FinishSnapshot(guidWlan+"@nope", netcfg.Adapter{}, "x"); err == nil {
		t.Error("finishing a missing record succeeded")
	}
}

// TestSnapshotFinishRejectsReadbackOfAnotherAdapter: a read-back from an
// adapter with another GUID is refused and the record stays as it was.
func TestSnapshotFinishRejectsReadbackOfAnotherAdapter(t *testing.T) {
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	app := newTestApp(t)
	fakeClock(app, base)
	before := manualDNS(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), "223.5.5.5")
	after := manualDNS(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), "223.5.5.5")
	id, err := app.SaveSnapshotBefore(before, model.ScopeDNS, "DNS", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.FinishSnapshot(id, after, "已验证"); err != nil {
		t.Fatal(err)
	}
	_, rec := app.recordOf(id)
	foreign := after
	foreign.GUID = guidWlan
	if err := app.FinishSnapshot(id, foreign, "已验证"); err == nil || !strings.Contains(err.Error(), "不是快照") {
		t.Errorf("accepted a readback from another GUID: %v", err)
	}
	_, again := app.recordOf(id)
	if again == nil || again.Result != rec.Result || again.After == nil || !again.DoneAt.Equal(rec.DoneAt) {
		t.Errorf("the record changed: %+v vs %+v", again, rec)
	}
	// A read-back that lost its GUID cannot vouch for the record's adapter:
	// it is refused and the record stays as it was.
	plain := staticState("192.168.1.20", "223.5.5.5")
	if err := app.FinishSnapshot(id, plain, "部分验证"); err == nil || !strings.Contains(err.Error(), "缺少 GUID") {
		t.Errorf("a GUID-less readback = %v, want it refused", err)
	}
	_, still := app.recordOf(id)
	if still == nil || still.Result != rec.Result || still.After == nil || !still.DoneAt.Equal(rec.DoneAt) {
		t.Errorf("a refused GUID-less readback changed the record: %+v vs %+v", still, rec)
	}
	// A read-back naming the record's own GUID is accepted.
	plain = guided(guidEth, plain)
	if err := app.FinishSnapshot(id, plain, "部分验证"); err != nil {
		t.Errorf("a trusted readback = %v", err)
	}
}

// TestSnapshotPlanPersistFailureKeepsMemory: a plan the file could not
// hold is an error, and nothing of it stays in memory — no pending
// restore, no timer armed, no note, no success shown.
func TestSnapshotPlanPersistFailureKeepsMemory(t *testing.T) {
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	app := newTestApp(t)
	fakeClock(app, base)
	before := manualDNS(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), "223.5.5.5")
	after := manualDNS(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), "223.5.5.5")
	id := recordSnapshot(t, app, before, after, model.ScopeDNS, "已验证")
	block := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(block, []byte("block"), 0o600); err != nil {
		t.Fatal(err)
	}
	app.store = store.New(block)
	if err := app.ScheduleRestore(id, 5, 0); err == nil {
		t.Fatal("expected a persistence error")
	}
	if len(app.PendingRestores()) != 0 {
		t.Fatal("an unsaved plan is armed in memory")
	}
	if app.Snap.timerOn {
		t.Error("the timer was armed for an unsaved plan")
	}
	if _, rec := app.recordOf(id); rec == nil || rec.Restore != nil {
		t.Errorf("the record carries the unsaved plan: %+v", rec)
	}
	if strings.Contains(app.statusText(), "⏱") {
		t.Errorf("a countdown is shown for an unsaved plan: %q", app.statusText())
	}
	// A note or a lock that cannot be saved is not shown as saved either.
	if err := app.SetSnapshotNote(id, "x"); err == nil {
		t.Error("a note on a blocked store succeeded")
	}
	if err := app.LockSnapshot(id, true); err == nil {
		t.Error("a lock on a blocked store succeeded")
	}
	if _, rec := app.recordOf(id); rec == nil || rec.Note != "" || rec.Locked {
		t.Errorf("the unsaved note or lock is in memory: %+v", rec)
	}
	// Nothing to keep on a record without a plan: no error, no claim.
	if err := app.KeepRestore(id); err != nil {
		t.Errorf("keeping a record without a plan = %v", err)
	}
	if strings.Contains(app.statusText(), "已保留") {
		t.Errorf("a no-op keep claimed a success: %q", app.statusText())
	}
}

// TestSnapshotFirstLoadErrorIsKeptUntilReload: a history file that cannot
// be read at the first load is an error every change on that adapter
// reports until a reload succeeds; nothing is built on the empty history.
func TestSnapshotFirstLoadErrorIsKeptUntilReload(t *testing.T) {
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	app := newTestApp(t)
	fakeClock(app, base)
	before := manualDNS(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), "223.5.5.5")
	if err := os.MkdirAll(app.Store().SnapshotsPath(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(historyFile(app, guidEth), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := app.SaveSnapshotBefore(before, model.ScopeAll, "应用配置", "", nil); err == nil || !strings.Contains(err.Error(), "未执行变更") {
		t.Errorf("a change on an unreadable history = %v, want it refused", err)
	}
	if err := app.LockSnapshot(guidEth+"@x", true); err == nil {
		t.Error("a change on an unreadable history was not refused")
	}
	if !strings.Contains(app.SnapshotErr(), "读取配置历史失败") {
		t.Errorf("the window is not told: %q", app.SnapshotErr())
	}
	if err := os.Remove(historyFile(app, guidEth)); err != nil {
		t.Fatal(err)
	}
	if _, err := app.SaveSnapshotBefore(before, model.ScopeAll, "应用配置", "", nil); err == nil {
		t.Error("the load error was forgotten without a reload")
	}
	app.refreshSnapshots()
	if _, err := app.SaveSnapshotBefore(before, model.ScopeAll, "应用配置", "", nil); err != nil {
		t.Fatalf("after the reload: %v", err)
	}
	if app.SnapshotErr() != "" {
		t.Errorf("the error survived the successful save: %q", app.SnapshotErr())
	}
}

// TestSnapshotDNSOnlyRestoreWritesDNSOnly: a DNS-only change restores DNS
// alone — its mode and servers, the address, the gateways and the metric
// kept — and a write that fails keeps the plan, held with the reason; the
// retry then restores and clears it.
func TestSnapshotDNSOnlyRestoreWritesDNSOnly(t *testing.T) {
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	app := newTestApp(t)
	now := fakeClock(app, base)
	before := manualDNS(guided(guidEth, staticState("192.168.1.20", "192.0.2.53")), "192.0.2.53")
	after := manualDNS(guided(guidEth, staticState("192.168.1.20", "192.0.2.54")), "192.0.2.54")
	useAdapters(app, []netcfg.Adapter{after})
	id := recordSnapshot(t, app, before, after, model.ScopeDNS, "已验证")
	live, restored := []netcfg.Adapter{after}, []netcfg.Adapter{before}
	f := &snapFake{err: errors.New("simulated write failure")}
	installFake(t, app, f, &live, &restored)
	if err := app.ScheduleRestore(id, 5, 0); err != nil {
		t.Fatal(err)
	}
	app.RestoreSnapshot(id, false)
	waitIdle(t, app)
	if len(f.writes) != 1 {
		t.Fatalf("expected one simulated write; got %d (%+v)", len(f.writes), f.writes)
	}
	if r := f.writes[0]; r.DHCP || len(r.IPv4) != 0 || len(r.Gateways) != 0 || r.AddressMode != model.ModeKeep || r.DNSMode != model.ModeManual ||
		r.InterfaceMetric.Mode != model.ModeKeep || strings.Join(r.DNS, ",") != "192.0.2.53" {
		t.Errorf("the DNS-only restore wrote more than DNS: %+v", r)
	}
	if len(app.PendingRestores()) == 0 {
		t.Error("the failed restore dropped the pending recovery")
	}
	_, rec := app.recordOf(id)
	if rec == nil || rec.Restore == nil || !strings.HasPrefix(rec.Restore.Held, "恢复失败") {
		t.Errorf("the plan is not held with the reason: %+v", rec)
	}
	if !strings.Contains(app.statusText(), "失败") || strings.HasPrefix(app.statusText(), "✓") {
		t.Errorf("a failed restore is shown as a success: %q", app.statusText())
	}
	// The retry, once the write works, restores DNS alone and clears the plan.
	f.err = nil
	*now = base.Add(time.Minute)
	app.RestoreSnapshot(id, false)
	waitIdle(t, app)
	if len(f.writes) != 2 || strings.Join(f.writes[1].DNS, ",") != "192.0.2.53" || len(f.writes[1].IPv4) != 0 {
		t.Fatalf("retry writes = %+v", f.writes)
	}
	if _, rec := app.recordOf(id); rec.Restore != nil {
		t.Errorf("the plan survived the verified retry: %+v", rec.Restore)
	}
	if !strings.HasPrefix(app.statusText(), "✓ 已恢复 [以太网] 至 192.168.1.20") || !strings.Contains(app.statusText(), "DNS 192.0.2.53") {
		t.Errorf("status = %q", app.statusText())
	}
	h, _ := app.historyFor(guidEth)
	if len(h.Entries) != 3 || h.Entries[0].Result != "已验证" || !strings.HasPrefix(h.Entries[1].Result, "失败") || h.Entries[1].Restore != nil {
		t.Errorf("history = %+v", h.Entries)
	}
	if len(app.PendingRestores()) != 0 {
		t.Errorf("pending after the retry = %d", len(app.PendingRestores()))
	}
}

// TestSnapshotUnknownDNSSourceIsKept: a DNS-only change whose DNS source
// was not read has nothing it can restore — not the servers by hand, not
// automatic — and a full change with an unread DNS source restores the
// address and gateways and leaves the DNS as it is, servers or not; a
// failed read is kept too; with the source read, automatic and
// static-with-no-server are each asked for exactly.
func TestSnapshotUnknownDNSSourceIsKept(t *testing.T) {
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	app := newTestApp(t)
	now := fakeClock(app, base)
	before := guided(guidEth, staticState("192.168.1.20", "223.5.5.5"))
	after := guided(guidEth, staticState("192.168.1.20", "223.5.5.5"))
	live, restored := []netcfg.Adapter{after}, []netcfg.Adapter{before}
	f := &snapFake{}
	installFake(t, app, f, &live, &restored)
	id := recordSnapshot(t, app, before, after, model.ScopeDNS, "已验证")
	app.RestoreSnapshot(id, true)
	waitIdle(t, app)
	if len(f.writes) != 0 || !strings.Contains(app.statusText(), "没有可确定恢复的字段") {
		t.Errorf("a DNS-only change with an unread source wrote %d times: %q", len(f.writes), app.statusText())
	}
	// A full change: the address and gateways go back, the DNS stays.
	*now = base.Add(time.Second)
	id2 := recordSnapshot(t, app, guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), guided(guidEth, staticState("192.168.1.10", "114.114.114.114")), model.ScopeAll, "已验证")
	after2 := guided(guidEth, staticState("192.168.1.10", "114.114.114.114"))
	live = []netcfg.Adapter{after2}
	restored = []netcfg.Adapter{guided(guidEth, staticState("192.168.1.20", "223.5.5.5"))}
	app.RestoreSnapshot(id2, true)
	waitIdle(t, app)
	if len(f.writes) != 1 {
		t.Fatalf("writes = %+v", f.writes)
	}
	if r := f.writes[0]; r.DNSMode != model.ModeKeep || len(r.DNS) != 0 || r.AddressMode != model.ModeManual || r.IPv4[0] != "192.168.1.20" || r.Gateways[0].Addr != "192.168.1.1" {
		t.Errorf("the restore with an unread DNS source touched the DNS: %+v", r)
	}
	if strings.Contains(app.statusText(), "DNS ") {
		t.Errorf("the verdict vouches for DNS it did not set: %q", app.statusText())
	}
	// A read that failed is kept too, servers or not.
	*now = base.Add(2 * time.Second)
	f.okWrites = 0
	live = []netcfg.Adapter{after2}
	id3, _ := app.SaveSnapshotBefore(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), model.ScopeAll, "应用配置", "", nil)
	_ = app.updateRecord(id3, func(r *model.Snapshot) bool {
		r.Before.DNSSource, r.Before.ReadErr = model.DNSSourceError, "denied"
		return true
	})
	_ = app.FinishSnapshot(id3, after2, "已验证")
	app.RestoreSnapshot(id3, true)
	waitIdle(t, app)
	if len(f.writes) != 2 || f.writes[1].DNSMode != model.ModeKeep {
		t.Errorf("a failed DNS read was restored as something: %+v", f.writes)
	}
	// With the source read as automatic, the restore asks for automatic DNS
	// and no servers; manual with none asks for static, no server.
	*now = base.Add(3 * time.Second)
	f.okWrites = 0
	live = []netcfg.Adapter{after2}
	auto := autoDNS(staticState("192.168.1.20", "223.5.5.5"), "223.5.5.5")
	id4 := recordSnapshot(t, app, guided(guidEth, auto), after2, model.ScopeAll, "已验证")
	restored = []netcfg.Adapter{guided(guidEth, auto)}
	app.RestoreSnapshot(id4, true)
	waitIdle(t, app)
	if r := f.writes[2]; r.DNSMode != model.ModeAuto || len(r.DNS) != 0 {
		t.Errorf("automatic DNS restore = %+v", r)
	}
	*now = base.Add(4 * time.Second)
	f.okWrites = 0
	live = []netcfg.Adapter{after2}
	none := manualDNS(staticState("192.168.1.20", ""))
	id5 := recordSnapshot(t, app, guided(guidEth, none), after2, model.ScopeAll, "已验证")
	restored = []netcfg.Adapter{guided(guidEth, none)}
	app.RestoreSnapshot(id5, true)
	waitIdle(t, app)
	if r := f.writes[3]; r.DNSMode != model.ModeManual || len(r.DNS) != 0 {
		t.Errorf("static-no-server DNS restore = %+v", r)
	}
	if !strings.HasPrefix(app.statusText(), "✓") {
		t.Errorf("status = %q", app.statusText())
	}
}

// TestSnapshotRestoreScopePerField: gateways alone and the metric alone
// each write only their field; an address change with the gateways out of
// scope writes no gateway and does not call a gateway changed since an
// external change; with the gateways in scope the write carries them.
func TestSnapshotRestoreScopePerField(t *testing.T) {
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	app := newTestApp(t)
	now := fakeClock(app, base)
	before := manualDNS(metricRead(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), 20, netcfg.No), "223.5.5.5")
	before.Gateways = []string{"192.168.1.254"}
	before.GatewayMetrics = map[string]int{"192.168.1.254": 0}
	after := before
	after.Gateways = []string{"192.168.1.1"}
	after.GatewayMetrics = map[string]int{"192.168.1.1": 0}
	live, restored := []netcfg.Adapter{after}, []netcfg.Adapter{before}
	f := &snapFake{}
	installFake(t, app, f, &live, &restored)
	// Gateways alone: the gateway write, no address.
	id := recordSnapshot(t, app, before, after, model.ScopeGateways, "已验证")
	app.RestoreSnapshot(id, true)
	waitIdle(t, app)
	if len(f.writes) != 1 || len(f.writes[0].Gateways) != 1 || f.writes[0].Gateways[0].Addr != "192.168.1.254" || len(f.writes[0].IPv4) != 0 {
		t.Fatalf("gateway-only restore = %+v", f.writes)
	}
	// The metric alone: a request with every other field kept; the list
	// cannot read it back, so the verdict says so.
	*now = base.Add(time.Second)
	f.okWrites = 0
	live = []netcfg.Adapter{after}
	id2, _ := app.SaveSnapshotBefore(before, model.ScopeMetric, "跃点", "", nil)
	_ = app.FinishSnapshot(id2, after, "已验证")
	app.RestoreSnapshot(id2, true)
	waitIdle(t, app)
	if r := f.writes[1]; r.InterfaceMetric != (model.MetricSetting{Mode: model.ModeManual, Value: 20}) || r.AddressMode != model.ModeKeep || r.DNSMode != model.ModeKeep {
		t.Errorf("metric-only restore = %+v", r)
	}
	if !strings.HasPrefix(app.statusText(), "✓ 已恢复 [以太网]") || !strings.Contains(app.statusText(), "已验证") {
		t.Errorf("status = %q", app.statusText())
	}
	if len(app.PendingRestores()) != 0 {
		t.Errorf("a verified metric restore left pending plans: %d", len(app.PendingRestores()))
	}
	// An address change whose gateways are out of scope: the static write
	// carries no gateway, and a gateway changed since is not an external
	// change for it.
	*now = base.Add(2 * time.Second)
	f.okWrites = 0
	id3, _ := app.SaveSnapshotBefore(before, model.ScopeAddresses, "地址", "", nil)
	_ = app.FinishSnapshot(id3, manualDNS(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), "223.5.5.5"), "已验证")
	// The machine holds another address with another gateway: the restore
	// writes the address and no gateway.
	live = []netcfg.Adapter{guided(guidEth, manualDNS(staticState("192.168.1.10", "223.5.5.5"), "223.5.5.5"))}
	live[0].Gateways = []string{"10.0.0.1"}
	restored = []netcfg.Adapter{guided(guidEth, manualDNS(staticState("192.168.1.20", "223.5.5.5"), "223.5.5.5"))}
	app.RestoreSnapshot(id3, true)
	waitIdle(t, app)
	if r := f.writes[2]; len(r.IPv4) != 1 || r.IPv4[0] != "192.168.1.20" || len(r.Gateways) != 0 || r.AddressMode != model.ModeManual || r.DNSMode != model.ModeKeep {
		t.Errorf("address-only restore = %+v", r)
	}
	if app.Snap.ConfirmID != "" {
		t.Errorf("a gateway outside the scope was held as an external change: %v", app.Snap.ConfirmWhy)
	}
	// An address change with the gateways in scope: one write with them.
	*now = base.Add(3 * time.Second)
	f.okWrites = 0
	live = []netcfg.Adapter{after}
	restored = []netcfg.Adapter{before}
	id4 := recordSnapshot(t, app, before, after, model.ScopeMode|model.ScopeAddresses|model.ScopeGateways|model.ScopeDNS, "已验证")
	app.RestoreSnapshot(id4, true)
	waitIdle(t, app)
	if r := f.writes[3]; len(r.Gateways) != 1 || r.Gateways[0].Addr != "192.168.1.254" || r.DNSMode != model.ModeManual || len(r.DNS) != 1 {
		t.Errorf("address with gateways and DNS = %+v", r)
	}
	if len(f.writes) != 4 {
		t.Errorf("writes = %d", len(f.writes))
	}
}

// TestSnapshotRestoreReReadsAndGuardsIdentity: the adapter is re-read by
// GUID before the write; one swapped for another under the same name, or
// gone, blocks the restore even though the UI cache still shows it; an
// external change within the scope is confirmed; a failed re-read holds
// the plan.
func TestSnapshotRestoreReReadsAndGuardsIdentity(t *testing.T) {
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	app := newTestApp(t)
	now := fakeClock(app, base)
	before := manualDNS(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), "223.5.5.5")
	after := manualDNS(guided(guidEth, staticState("192.168.1.10", "223.5.5.5")), "223.5.5.5")
	id := recordSnapshot(t, app, before, after, model.ScopeAll, "已验证")
	// The UI cache still shows the adapter; the machine lists another one
	// under the same name: the fresh read decides, not the cache.
	useAdapters(app, []netcfg.Adapter{after})
	swapped := after
	swapped.GUID = guidWlan
	live, restored := []netcfg.Adapter{swapped}, []netcfg.Adapter{before}
	f := &snapFake{}
	installFake(t, app, f, &live, &restored)
	_ = app.ScheduleRestore(id, 0, 0)
	app.RestoreSnapshot(id, true)
	waitIdle(t, app)
	if len(f.writes) != 0 || !strings.Contains(app.statusText(), "已不存在或被更换") {
		t.Errorf("a swapped adapter was written: %d writes, status %q", len(f.writes), app.statusText())
	}
	if _, rec := app.recordOf(id); rec.Restore == nil || rec.Restore.Held == "" {
		t.Errorf("the plan is not held: %+v", rec.Restore)
	}
	// The right adapter, changed externally within the scope: confirm first.
	live = []netcfg.Adapter{guided(guidEth, manualDNS(staticState("192.168.1.10", "9.9.9.9"), "9.9.9.9"))}
	app.RestoreSnapshot(id, false)
	waitIdle(t, app)
	if len(f.writes) != 0 || app.Snap.ConfirmID != id || !strings.Contains(app.statusText(), "外部修改") {
		t.Errorf("external change: writes %d, confirm %q, status %q", len(f.writes), app.Snap.ConfirmID, app.statusText())
	}
	if joined := strings.Join(app.Snap.ConfirmWhy, "\n"); !strings.Contains(joined, "DNS") {
		t.Errorf("the confirmation does not name the change: %q", joined)
	}
	app.RestoreSnapshot(id, true)
	waitIdle(t, app)
	if len(f.writes) != 1 || f.writes[0].IPv4[0] != "192.168.1.20" || !strings.HasPrefix(app.statusText(), "✓ 已恢复") {
		t.Errorf("confirmed restore: writes %+v, status %q", f.writes, app.statusText())
	}
	// A failed re-read holds the plan and writes nothing.
	*now = base.Add(time.Hour)
	id2 := recordSnapshot(t, app, before, after, model.ScopeAll, "已验证")
	f2 := &snapFake{}
	installFake(t, app, f2, &live, &restored)
	oldList := readbackList
	readbackList = func() ([]netcfg.Adapter, error) { return nil, errors.New("timed out") }
	_ = app.ScheduleRestore(id2, 0, 0)
	app.RestoreSnapshot(id2, true)
	waitIdle(t, app)
	readbackList = oldList
	if len(f2.writes) != 0 || !strings.Contains(app.statusText(), "无法读取网卡列表") {
		t.Errorf("a failed re-read wrote %d times: %q", len(f2.writes), app.statusText())
	}
	if _, rec := app.recordOf(id2); rec.Restore == nil || rec.Restore.Held == "" {
		t.Errorf("the plan is not held after the failed re-read: %+v", rec.Restore)
	}
}

// TestSnapshotRestoreNotDoubledAndRefusedWhileLoading: two starts while
// one is in flight write once; while the first load runs, and after
// Shutdown, nothing changes or writes.
func TestSnapshotRestoreNotDoubledAndRefusedWhileLoading(t *testing.T) {
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	app := newTestApp(t)
	fakeClock(app, base)
	before := manualDNS(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), "223.5.5.5")
	after := manualDNS(guided(guidEth, staticState("192.168.1.10", "223.5.5.5")), "223.5.5.5")
	id := recordSnapshot(t, app, before, after, model.ScopeAll, "已验证")
	live, restored := []netcfg.Adapter{after}, []netcfg.Adapter{before}
	f := &snapFake{}
	installFake(t, app, f, &live, &restored)
	app.RestoreSnapshot(id, true)
	app.RestoreSnapshot(id, true)
	waitIdle(t, app)
	if len(f.writes) != 1 {
		t.Errorf("two starts wrote %d times", len(f.writes))
	}
	// While the first load runs: refused, nothing changes or writes.
	app.Loading = true
	if _, err := app.SaveSnapshotBefore(before, model.ScopeAll, "应用配置", "", nil); err == nil {
		t.Error("a snapshot was saved while loading")
	}
	if err := app.ScheduleRestore(id, 5, 0); err == nil {
		t.Error("a plan was armed while loading")
	}
	if err := app.KeepRestore(id); err == nil {
		t.Error("a keep ran while loading")
	}
	app.RestoreSnapshot(id, true)
	if len(f.writes) != 1 {
		t.Errorf("a restore ran while loading: %d writes", len(f.writes))
	}
	app.Loading = false
	// After Shutdown: refused too, and the timer is gone.
	app.Snap.mu.Lock()
	app.Snap.timerOn = true
	app.Snap.timerStop = make(chan struct{})
	app.Snap.mu.Unlock()
	app.Shutdown()
	if app.Snap.timerOn {
		t.Error("the timer survived Shutdown")
	}
	if err := app.KeepRestore(id); err == nil {
		t.Error("a change ran after Shutdown")
	}
	app.RestoreSnapshot(id, true)
	if len(f.writes) != 1 {
		t.Errorf("a restore ran after Shutdown: %d writes", len(f.writes))
	}
}

// TestSnapshotTimedPlansWithFakeClock drives the temporary configurations:
// the plan fires at its due time, not before, and stays on the record until
// the restore is verified; the confirm window fires earlier unless kept;
// extending pushes the due time; a plan held by an external change stays
// for the user; one plan per adapter; the restore is recorded under its
// source.
func TestSnapshotTimedPlansWithFakeClock(t *testing.T) {
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	app := newTestApp(t)
	now := fakeClock(app, base)
	before := manualDNS(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), "223.5.5.5")
	after := manualDNS(guided(guidEth, staticState("192.168.1.10", "114.114.114.114")), "114.114.114.114")
	live, restored := []netcfg.Adapter{after}, []netcfg.Adapter{before}
	f := &snapFake{}
	installFake(t, app, f, &live, &restored)
	var ids []string
	for i := 0; i < 4; i++ {
		*now = base.Add(time.Duration(i) * time.Second)
		ids = append(ids, recordSnapshot(t, app, before, after, model.ScopeAll, "已验证"))
	}
	T0 := base.Add(10 * time.Second)
	*now = T0
	if err := app.ScheduleRestore(ids[0], 30, 0); err != nil {
		t.Fatal(err)
	}
	// One plan per adapter.
	if err := app.ScheduleRestore(ids[1], 30, 0); err == nil || !strings.Contains(err.Error(), "已有一项") {
		t.Errorf("a second plan for the adapter = %v", err)
	}
	if len(app.PendingRestores()) != 1 || !strings.HasPrefix(app.statusText(), "⏱") {
		t.Errorf("pending %d, status %q", len(app.PendingRestores()), app.statusText())
	}
	*now = T0.Add(29 * time.Minute)
	app.snapshotTick(*now)
	if len(f.writes) != 0 {
		t.Fatal("the restore fired before its time")
	}
	if _, rec := app.recordOf(ids[0]); rec.Restore == nil {
		t.Fatal("the plan was cleared before the write")
	}
	*now = T0.Add(31 * time.Minute)
	app.snapshotTick(*now)
	waitIdle(t, app)
	if len(f.writes) != 1 || f.writes[0].IPv4[0] != "192.168.1.20" {
		t.Fatalf("timed restore wrote %d times: %+v", len(f.writes), f.writes)
	}
	if len(app.PendingRestores()) != 0 {
		t.Errorf("pending after the restore = %d", len(app.PendingRestores()))
	}
	h, _ := app.historyFor(guidEth)
	if h.Entries[0].Source != snapshotSourceTimed || h.Entries[0].Result != "已验证" {
		t.Errorf("the restore's record = %+v", h.Entries[0])
	}
	// The machine is back at the recorded state; the next plans were taken
	// against the changed one, so the fake lists it again for them.
	f.okWrites = 0
	live = []netcfg.Adapter{after}
	// Confirm window: kept within it, the change stays; not kept, it goes
	// back at the end of the window.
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
	if len(f.writes) != 2 {
		t.Fatalf("unconfirmed restore wrote %d times", len(f.writes))
	}
	h, _ = app.historyFor(guidEth)
	if h.Entries[0].Source != snapshotSourceConfirm {
		t.Errorf("unconfirmed restore record = %+v", h.Entries[0])
	}
	f.okWrites = 0
	live = []netcfg.Adapter{after}
	// Extending: the due time moves; the restore fires at the new time.
	*now = T0.Add(2 * time.Hour)
	if err := app.ScheduleRestore(ids[3], 30, 0); err != nil {
		t.Fatal(err)
	}
	if err := app.ExtendRestore(ids[3], 15); err != nil {
		t.Fatal(err)
	}
	if _, rec := app.recordOf(ids[3]); rec.Restore.Extended != 1 || !rec.Restore.Due.Equal(T0.Add(2*time.Hour+45*time.Minute)) {
		t.Fatalf("extended plan = %+v", rec.Restore)
	}
	*now = T0.Add(2*time.Hour + 31*time.Minute)
	app.snapshotTick(*now)
	if len(f.writes) != 2 {
		t.Fatal("fired at the old time")
	}
	// Held by an external change: the plan stays for the user, later ticks
	// do not write, and the user's confirmation restores.
	f.okWrites = 0
	live = []netcfg.Adapter{guided(guidEth, manualDNS(staticState("192.168.1.10", "9.9.9.9"), "9.9.9.9"))}
	*now = T0.Add(2*time.Hour + 46*time.Minute)
	app.snapshotTick(*now)
	waitIdle(t, app)
	if len(f.writes) != 2 {
		t.Fatal("a held plan wrote")
	}
	if _, rec := app.recordOf(ids[3]); rec.Restore == nil || rec.Restore.Held != "外部修改" {
		t.Fatalf("held record = %+v", rec.Restore)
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

// TestSnapshotStartupFindsLastRunPlansAndNeverFiresThem: the plans the
// last run left are found at the next start, due or not; nothing is
// restored by itself, a new timer never wakes them, and they cannot be
// re-armed — only restored or kept by the user.
func TestSnapshotStartupFindsLastRunPlansAndNeverFiresThem(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	first := New(dir, "test")
	now := fakeClock(first, base)
	eth := manualDNS(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), "223.5.5.5")
	wlan := manualDNS(guided(guidWlan, staticState("10.0.0.20", "223.5.5.5")), "223.5.5.5")
	wlan.Name = "WLAN"
	third := manualDNS(guided("{AAAAAAAA-AAAA-AAAA-AAAA-AAAAAAAAAAAA}", staticState("10.0.1.20", "223.5.5.5")), "223.5.5.5")
	third.Name = "THIRD"
	ids := map[string]string{}
	for i, ad := range []netcfg.Adapter{eth, wlan, third} {
		*now = base.Add(time.Duration(i) * time.Second)
		id, err := first.SaveSnapshotBefore(ad, model.ScopeAll, "应用配置", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		ids[ad.Name] = id
		switch i {
		case 0:
			err = first.ScheduleRestore(id, 30, 0) // expired by the next start
		case 1:
			err = first.ScheduleRestore(id, 0, 0) // session
		case 2:
			*now = base.Add(2 * time.Hour) // still in the future at the next start
			err = first.ScheduleRestore(id, 600, 0)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	// The next run, two hours later.
	second := New(dir, "test")
	fakeClock(second, base.Add(2*time.Hour))
	if second.Snap.timerOn {
		t.Error("the timer runs without a window")
	}
	if n := second.UnfinishedSnapshots(); n != 3 {
		t.Errorf("plans of the last run = %d, want all three (due or not)", n)
	}
	if !strings.HasPrefix(second.statusText(), "⚠ 发现 3 项") {
		t.Errorf("status = %q", second.statusText())
	}
	if len(second.PendingRestores()) != 3 {
		t.Errorf("pending after the start = %d", len(second.PendingRestores()))
	}
	tt := ui.NewTester(second.SnapshotHistoryView, 1000, 720)
	for _, want := range []string{"上次运行未完成 3 项", "待恢复 3 项", "已到期，即将恢复", "退出时恢复", "不会自动恢复", "配置历史"} {
		if !tt.HasText(want) {
			t.Errorf("window is missing %q", want)
		}
	}
	// Ticks in the new run never fire the last run's plans, whatever their
	// due time; none of them can be re-armed either.
	f := &snapFake{}
	live, restored := []netcfg.Adapter{eth, wlan, third}, []netcfg.Adapter{eth, wlan, third}
	installFake(t, second, f, &live, &restored)
	for _, s := range second.PendingRestores() {
		if err := second.ScheduleRestore(s.ID, 5, 0); err == nil || !strings.Contains(err.Error(), "上次运行") {
			t.Errorf("re-arming the last run's plan %s = %v", s.ID, err)
		}
	}
	second.snapshotTick(base.Add(14 * time.Hour))
	second.snapshotTick(base.Add(15 * time.Hour))
	if len(f.writes) != 0 {
		t.Fatalf("the last run's plans were fired by the new run's ticks: %+v", f.writes)
	}
	// The user restores one by hand: the explicit action goes through.
	live = []netcfg.Adapter{guided(guidEth, manualDNS(staticState("192.168.1.10", "223.5.5.5"), "223.5.5.5"))}
	restored = []netcfg.Adapter{eth}
	f.okWrites = 0
	second.RestoreSnapshot(ids["以太网"], true)
	waitIdle(t, second)
	if len(f.writes) != 1 || f.writes[0].IPv4[0] != "192.168.1.20" {
		t.Errorf("the user's restore wrote %d times: %+v", len(f.writes), f.writes)
	}
	// Keeping one: the plan goes, committed.
	if err := second.KeepRestore(ids["WLAN"]); err != nil {
		t.Fatal(err)
	}
	if len(second.PendingRestores()) != 1 {
		t.Errorf("pending after keep = %d", len(second.PendingRestores()))
	}
	// A fresh start with nothing pending says nothing.
	fresh := newTestApp(t)
	if fresh.UnfinishedSnapshots() != 0 || strings.Contains(fresh.statusText(), "未完成") {
		t.Errorf("fresh start: %d, %q", fresh.UnfinishedSnapshots(), fresh.statusText())
	}
}

// TestSnapshotExitRestoresSequentiallyOrStops: the exit question. A quit
// with nothing pending is at once. 恢复并退出 runs the restores one after
// the other and quits only when every one was verified and saved; a write
// that fails or an external change keeps the window with the reason —
// force is never assumed — without a busy wait; 保留并退出 quits only when
// every keep was saved.
func TestSnapshotExitRestoresSequentiallyOrStops(t *testing.T) {
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	app := newTestApp(t)
	now := fakeClock(app, base)
	var quits atomic.Int32
	quit := func() { quits.Add(1) }
	app.RequestQuit(quit)
	if quits.Load() != 1 {
		t.Fatal("a quit with nothing pending did not quit")
	}
	ethBefore := manualDNS(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), "223.5.5.5")
	ethAfter := manualDNS(guided(guidEth, staticState("192.168.1.10", "223.5.5.5")), "223.5.5.5")
	wlanBefore := manualDNS(guided(guidWlan, staticState("10.0.0.20", "223.5.5.5")), "223.5.5.5")
	wlanBefore.Name = "WLAN"
	wlanAfter := wlanBefore
	wlanAfter.IPv4 = []string{"10.0.0.10"}
	ethChanged := manualDNS(guided(guidEth, staticState("192.168.1.10", "9.9.9.9")), "9.9.9.9")
	live, restored := []netcfg.Adapter{ethAfter, wlanAfter}, []netcfg.Adapter{ethBefore, wlanBefore}
	f := &snapFake{err: errors.New("simulated write failure")}
	installFake(t, app, f, &live, &restored)
	idEth := recordSnapshot(t, app, ethBefore, ethAfter, model.ScopeAll, "已验证")
	*now = base.Add(time.Second)
	idWlan, err := app.SaveSnapshotBefore(wlanBefore, model.ScopeAll, "应用配置", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = app.FinishSnapshot(idWlan, wlanAfter, "已验证")
	for _, id := range []string{idEth, idWlan} {
		if err := app.ScheduleRestore(id, 0, 0); err != nil {
			t.Fatal(err)
		}
	}
	// A failing write: the exit stops at the first restore (the newest
	// plan, WLAN's), nothing quits, the window explains, and the other
	// adapter is not touched.
	app.RequestQuit(quit)
	if quits.Load() != 1 || !app.Snap.ExitOpen {
		t.Fatal("the quit did not wait for the user")
	}
	app.ExitRestoreAll()
	waitIdle(t, app)
	if quits.Load() != 1 || !app.Snap.ExitOpen || !strings.Contains(app.Snap.exitNote, "未成功恢复") {
		t.Fatalf("quit despite a failed restore: quits %d, note %q", quits.Load(), app.Snap.exitNote)
	}
	if len(f.writes) != 1 || f.writes[0].Adapter != "WLAN" {
		t.Errorf("the failing exit wrote %+v", f.writes)
	}
	if len(app.PendingRestores()) != 2 {
		t.Errorf("pending after the failed exit = %d", len(app.PendingRestores()))
	}
	// A write that works: WLAN's restore goes through; 以太网's is then held
	// by an external change — force is never assumed — and the question
	// names what needs confirming.
	f.err = nil
	live = []netcfg.Adapter{ethChanged, wlanAfter}
	app.ExitRestoreAll()
	waitIdle(t, app)
	if quits.Load() != 1 || !strings.Contains(app.Snap.exitNote, "外部修改") || app.Snap.ConfirmID != idEth || len(f.writes) != 2 {
		t.Fatalf("external change: quits %d, note %q, confirm %q, writes %d", quits.Load(), app.Snap.exitNote, app.Snap.ConfirmID, len(f.writes))
	}
	// The user confirms that one: the restore goes through; with nothing
	// pending a quit is at once.
	restored = []netcfg.Adapter{ethBefore, wlanBefore}
	app.RestoreSnapshot(idEth, true)
	waitIdle(t, app)
	if len(f.writes) != 3 || !strings.HasPrefix(app.statusText(), "✓ 已恢复 [以太网]") {
		t.Fatalf("the confirmed restore: writes %+v, status %q", f.writes, app.statusText())
	}
	if len(app.PendingRestores()) != 0 {
		t.Errorf("pending after the confirmations = %d", len(app.PendingRestores()))
	}
	app.RequestQuit(quit)
	if quits.Load() != 2 {
		t.Fatal("the quit after the restores was not at once")
	}
	// 保留并退出 with a save that fails: no quit, the plan stays.
	*now = base.Add(time.Minute)
	id3 := recordSnapshot(t, app, ethBefore, ethAfter, model.ScopeAll, "已验证")
	_ = app.ScheduleRestore(id3, 0, 0)
	block := filepath.Join(t.TempDir(), "not-a-dir")
	_ = os.WriteFile(block, []byte("block"), 0o600)
	good := app.store
	app.store = store.New(block)
	app.RequestQuit(func() { quits.Add(1) })
	app.ExitKeepAll()
	if quits.Load() != 2 || !app.Snap.ExitOpen || !strings.Contains(app.Snap.exitNote, "失败") {
		t.Fatalf("keep-all with a failing save quit: quits %d, open %v, note %q", quits.Load(), app.Snap.ExitOpen, app.Snap.exitNote)
	}
	if _, rec := app.recordOf(id3); rec.Restore == nil {
		t.Error("the unsaved keep dropped the plan in memory")
	}
	app.store = good
	app.ExitKeepAll()
	waitFor(t, func() bool { return quits.Load() == 3 })
	if len(app.PendingRestores()) != 0 {
		t.Errorf("pending after keep-all = %d", len(app.PendingRestores()))
	}
}

// TestSnapshotHistoryWindowAndActions drives the window: the timeline, the
// filters, the plan editor, the note, the lock, the compare panel, 另存预设
// with the modes kept and no overwrite, and the main window's row.
func TestSnapshotHistoryWindowAndActions(t *testing.T) {
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	app := newTestApp(t)
	now := fakeClock(app, base)
	eth := manualDNS(metricRead(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), 30, netcfg.Yes), "223.5.5.5")
	wlan := manualDNS(guided(guidWlan, staticState("10.0.0.20", "223.5.5.5")), "223.5.5.5")
	wlan.Name = "WLAN"
	useAdapters(app, []netcfg.Adapter{eth})
	_ = recordSnapshot(t, app, eth, eth, model.ScopeAll, "已验证")
	*now = base.Add(30 * time.Second)
	useAdapters(app, []netcfg.Adapter{wlan})
	idWlan, err := app.SaveSnapshotBefore(wlan, model.ScopeDNS, "仅应用 DNS 页", "上海", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = app.FinishSnapshot(idWlan, manualDNS(guided(guidWlan, staticState("10.0.0.20", "114.114.114.114")), "114.114.114.114"), "部分验证")
	*now = base.Add(time.Minute)
	if err := app.ScheduleRestore(idWlan, 30, 0); err != nil {
		t.Fatal(err)
	}
	useAdapters(app, []netcfg.Adapter{eth, wlan})
	app.adapter = "以太网"
	app.snapshotHistoryFocus()
	if app.Snap.Adapter != "以太网" {
		t.Errorf("the window did not focus the selected adapter's history: %q", app.Snap.Adapter)
	}
	app.Snap.Adapter = snapshotFilterAllAdapters
	tt := ui.NewTester(app.SnapshotHistoryView, 1000, 720)
	assertHoverHelp(t, tt, "配置历史说明", "按网卡 GUID 归档")
	for _, want := range []string{"配置历史", "临时配置与倒计时", "以太网", "WLAN", "应用配置", "仅应用 DNS 页", "北京", "上海",
		"192.168.1.20", "部分验证", "30:00 后恢复", "恢复", "对比", "另存预设", "锁定", "备注", "定时恢复", "保留", "+15 分钟", "立即恢复"} {
		if !tt.HasText(want) {
			t.Errorf("window is missing %q", want)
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
	if err := tt.Click("对比"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Snap.Selected == "" || !tt.HasText("记录（恢复后）") || !tt.HasText("判定") {
		t.Errorf("compare dialog: selected %q", app.Snap.Selected)
	}
	if err := tt.Click("关闭对比"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Snap.Selected != "" || tt.HasText("关闭对比") {
		t.Fatal("关闭后应回到配置历史列表")
	}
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
	// The plan editor on the first row (WLAN's, which already has a plan):
	// re-scheduling the same record's plan is the user's call.
	if err := tt.Click("定时恢复"); err != nil {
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
	if _, rec := app.recordOf(idWlan); rec.Restore == nil || rec.Restore.Minutes != 15 || rec.Restore.Confirm == nil || rec.Restore.Confirm.Seconds != 60 {
		t.Fatalf("plan after 设定 = %+v", rec.Restore)
	}
	// 保留 from the pending panel drops the plan.
	tt.Frame()
	if err := tt.Click("保留"); err != nil {
		t.Fatal(err)
	}
	if _, rec := app.recordOf(idWlan); rec.Restore != nil {
		t.Errorf("plan survived 保留: %+v", rec.Restore)
	}
	// 另存预设 stores the first row's recorded state (WLAN's) with its DNS
	// mode; a second one takes the next number instead of overwriting.
	tt.Frame()
	if err := tt.Click("另存预设"); err != nil {
		t.Fatal(err)
	}
	var preset model.Profile
	for _, p := range app.profiles {
		if strings.HasPrefix(p.Name, "快照 WLAN") {
			preset = p
		}
	}
	if preset.Name == "" || len(preset.IPv4) == 0 || preset.IPv4[0] != "10.0.0.20" || preset.DNSMode != model.ModeManual || preset.AddressMode != model.ModeManual || len(preset.DNS) != 1 {
		t.Errorf("preset = %+v", preset)
	}
	if err := tt.Click("另存预设"); err != nil {
		t.Fatal(err)
	}
	names := 0
	for _, p := range app.profiles {
		if strings.HasPrefix(p.Name, "快照 WLAN") {
			names++
		}
	}
	if names != 2 || !strings.Contains(app.statusText(), "(2)") {
		t.Errorf("presets = %d, status %q", names, app.statusText())
	}
	// The main window: the entry chip in the header, the countdown row in
	// the panel with 保留 and 立即恢复, all inside the panel's width.
	useAdapters(app, []netcfg.Adapter{eth})
	*now = base.Add(2 * time.Minute)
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
	for _, want := range []string{"配置历史", "[以太网] 30:00 后恢复", "保留", "立即恢复"} {
		if !mt.HasText(want) {
			t.Errorf("main window is missing %q", want)
		}
	}
	restore := bounds(t, mt, "立即恢复")
	title := bounds(t, mt, "IPv4 与 DNS")
	// 右编辑卡在 1020 DIP 标准布局下宽 571，内边距 16，边框 1。
	const (
		rightPanelWidth = float32(571)
		rightPanelPadX  = float32(16)
		editorBorder    = float32(1)
	)
	panelLeft := title.X - rightPanelPadX - editorBorder
	panelRight := panelLeft + rightPanelWidth
	if restore.X+restore.W > panelRight || restore.X <= title.X {
		t.Errorf("the countdown row runs past the panel: 立即恢复 %v, panel %v..%v", restore, panelLeft, panelRight)
	}
	// The toolbox lists the entry.
	tb := ui.NewTester(app.ToolboxView, 480, 636)
	if !tb.HasText("配置历史与恢复") {
		t.Error("the toolbox has no entry")
	}
}

// TestSnapshotStartLoadsHistoriesInBackground: the window path's Start
// reads the configuration histories as a fifth part, applied before the
// load ends; the plans of the last run are announced then; nothing changes
// the history while the load runs or after Shutdown.
func TestSnapshotStartLoadsHistoriesInBackground(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	first := New(dir, "test")
	fakeClock(first, base)
	eth := manualDNS(guided(guidEth, staticState("192.168.1.20", "223.5.5.5")), "223.5.5.5")
	id := recordSnapshot(t, first, eth, eth, model.ScopeAll, "已验证")
	if err := first.ScheduleRestore(id, 30, 0); err != nil {
		t.Fatal(err)
	}
	second := NewShell(dir, "test")
	src := &startupSources{host: hostsys.Info{Name: "PC-0001"}, adapters: []netcfg.Adapter{guided(guidEth, staticState("192.168.1.20", "223.5.5.5"))}}
	src.history = model.NewDHCPHistory()
	src.install(second)
	if second.Ready() || second.UnfinishedSnapshots() != 0 {
		t.Fatalf("the shell read something before Start: ready %v", second.Ready())
	}
	if _, err := second.SaveSnapshotBefore(eth, model.ScopeAll, "应用配置", "", nil); err == nil {
		t.Error("a snapshot was saved while loading")
	}
	var loaded atomic.Int32
	second.Start(func() { loaded.Add(1) })
	waitUntil(t, "the load", func() bool { return second.Ready() })
	if loaded.Load() != 1 || second.UnfinishedSnapshots() != 1 || len(second.PendingRestores()) != 1 {
		t.Errorf("onLoaded %d, unfinished %d, pending %d", loaded.Load(), second.UnfinishedSnapshots(), len(second.PendingRestores()))
	}
	if !strings.HasPrefix(second.statusText(), "⚠ 发现 1 项") {
		t.Errorf("status = %q", second.statusText())
	}
	second.Shutdown()
	if _, err := second.SaveSnapshotBefore(eth, model.ScopeAll, "应用配置", "", nil); err == nil {
		t.Error("a snapshot was saved after Shutdown")
	}
}
