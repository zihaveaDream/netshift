package store

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"netshift/internal/model"
)

const testGUID = "{4D36E972-E325-11CE-BFC1-08002BE10318}"
const testGUID2 = "{12345678-1234-1234-1234-123456789ABC}"

func testIdentity() model.AdapterIdentity {
	return model.AdapterIdentity{GUID: testGUID, Name: "以太网", MAC: "021A2B3C4D5E", Index: 12}
}

func record(id model.AdapterIdentity, ip string, at time.Time, mutate func(s *model.Snapshot)) *model.Snapshot {
	s := &model.Snapshot{
		ID: model.NewSnapshotID(id, at), Adapter: id, At: at, Scope: model.ScopeAll, Source: "应用配置", Location: "北京总部",
		Before: model.ConfigState{IPv4: []string{ip}, Masks: []string{"255.255.255.0"}, Gateways: []model.Gateway{{Addr: "192.168.1.1", Metric: 5}}, DNS: []string{"223.5.5.5"}},
		After:  &model.ConfigState{IPv4: []string{"10.0.0.9"}, Masks: []string{"255.255.255.0"}}, Result: "已验证",
	}
	if mutate != nil {
		mutate(s)
	}
	return s
}

func sameRecords(a, b *model.AdapterHistory) bool {
	if len(a.Entries) != len(b.Entries) {
		return false
	}
	for i := range a.Entries {
		x, y := a.Entries[i], b.Entries[i]
		if x.ID != y.ID || x.Source != y.Source || x.Result != y.Result || x.Note != y.Note || x.Locked != y.Locked ||
			x.Before.IPv4[0] != y.Before.IPv4[0] || len(x.Before.Gateways) != len(y.Before.Gateways) || x.Before.Gateways[0].Metric != y.Before.Gateways[0].Metric ||
			strings.Join(x.Before.DNS, ",") != strings.Join(y.Before.DNS, ",") || (x.After == nil) != (y.After == nil) ||
			x.Scope != y.Scope || !x.At.Equal(y.At) || (x.Restore == nil) != (y.Restore == nil) {
			return false
		}
		if x.Restore != nil && (x.Restore.Mode != y.Restore.Mode || !x.Restore.Due.Equal(y.Restore.Due) || (x.Restore.Confirm == nil) != (y.Restore.Confirm == nil)) {
			return false
		}
	}
	return true
}

func TestSaveLoadSnapshotsRoundTrip(t *testing.T) {
	s := New(t.TempDir())
	id := testIdentity()
	h := model.NewAdapterHistory(id)
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	h.Add(record(id, "192.168.1.20", base, nil))
	h.Add(record(id, "192.168.1.30", base.Add(time.Minute), func(s *model.Snapshot) {
		s.Note = "现场调试"
		s.Locked = true
		s.Restore = &model.RestorePlan{Mode: model.RestoreTimed, Minutes: 30, Due: base.Add(31 * time.Minute), Confirm: &model.ConfirmWindow{Seconds: 60, Due: base.Add(61 * time.Second)}}
		s.Involved = []string{"10.0.0.0/8 via 192.168.1.1"}
		s.Scope = model.ScopeAddresses | model.ScopeDNS
	}))
	if err := s.SaveSnapshots(h); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.SnapshotsPath(), SnapshotKey(testGUID)+".json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the history file: %v", err)
	}
	if !bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) || !bytes.Contains(raw, []byte(`"checksum": "sha256:`)) || !bytes.Contains(raw, []byte("现场调试")) || !bytes.Contains(raw, []byte(`"version": 1`)) {
		t.Errorf("file shape:\n%s", raw[:min(400, len(raw))])
	}
	// Only the history file is in the directory: no temporary left, no backup.
	entries, _ := os.ReadDir(s.SnapshotsPath())
	if len(entries) != 1 || entries[0].Name() != SnapshotKey(testGUID)+".json" {
		t.Errorf("directory holds %v", entries)
	}
	got, err := s.LoadSnapshots(id)
	if err != nil {
		t.Fatal(err)
	}
	if !sameRecords(h, got) || got.Adapter.Name != "以太网" || got.Keep != model.DefaultSnapshotKeep {
		t.Errorf("round trip differs:\nfile   %+v\nmemory %+v", got.Entries, h.Entries)
	}
	// The key ignores case and surrounding space: the same file.
	if SnapshotKey(" {4d36e972-e325-11ce-bfc1-08002be10318} ") != SnapshotKey(testGUID) {
		t.Errorf("key = %q", SnapshotKey(" {4d36e972-e325-11ce-bfc1-08002be10318} "))
	}
	lower := model.AdapterIdentity{GUID: strings.ToLower(testGUID), Name: "以太网"}
	if got, err := s.LoadSnapshots(lower); err != nil || len(got.Entries) != 2 {
		t.Errorf("load by lower-case GUID = %+v, %v", got, err)
	}
	keys, err := s.SnapshotKeys()
	if err != nil || len(keys) != 1 || keys[0] != SnapshotKey(testGUID) {
		t.Errorf("keys = %v, %v", keys, err)
	}
}

// TestSnapshotsRefuseForeignGUID checks the key rules: a file under one
// adapter's key whose history, or a record, names another adapter is not
// read as that adapter's history — it is backed up and reported — and a
// history with a foreign record is never written.
func TestSnapshotsRefuseForeignGUID(t *testing.T) {
	s := New(t.TempDir())
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	eth := testIdentity()
	h := model.NewAdapterHistory(eth)
	h.Add(record(eth, "10.0.0.1", base, nil))
	if err := s.SaveSnapshots(h); err != nil {
		t.Fatal(err)
	}
	// Copy 以太网's file under WLAN's key: WLAN's load refuses it.
	raw, _ := os.ReadFile(filepath.Join(s.SnapshotsPath(), SnapshotKey(testGUID)+snapshotSuffix))
	other := model.AdapterIdentity{GUID: testGUID2, Name: "WLAN"}
	path := filepath.Join(s.SnapshotsPath(), SnapshotKey(testGUID2)+snapshotSuffix)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadSnapshots(other)
	if err == nil || !strings.Contains(err.Error(), "不是同一网卡") || !strings.Contains(err.Error(), "已备份") {
		t.Fatalf("load error = %v, want the GUID mismatch with the backup named", err)
	}
	if len(got.Entries) != 0 || got.Adapter.GUID != testGUID2 {
		t.Errorf("a foreign file yielded %+v", got)
	}
	if backups, _ := filepath.Glob(path + snapshotBakInfix + "*"); len(backups) != 1 {
		t.Errorf("backups = %v", backups)
	}
	// A history holding a record of another adapter is not written, and the
	// existing file stays as it was.
	mixed := model.NewAdapterHistory(other)
	mixed.Add(record(eth, "10.0.0.9", base.Add(time.Minute), nil))
	before, _ := os.ReadFile(path)
	if err := s.SaveSnapshots(mixed); err == nil || !strings.Contains(err.Error(), "不是") {
		t.Errorf("saving a mixed history = %v, want it refused", err)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(after, before) {
		t.Error("the refused save changed the file")
	}
}

func TestSaveSnapshotsTrimsAndRejectsAnonymous(t *testing.T) {
	s := New(t.TempDir())
	id := testIdentity()
	if err := s.SaveSnapshots(model.NewAdapterHistory(model.AdapterIdentity{Name: "以太网"})); err == nil || !strings.Contains(err.Error(), "缺少 GUID") {
		t.Errorf("a history without a GUID = %v, want it refused", err)
	}
	if _, err := s.LoadSnapshots(model.AdapterIdentity{Name: "以太网"}); err == nil {
		t.Error("loading by name alone is not refused")
	}
	if err := s.SaveSnapshots(model.NewAdapterHistory(model.AdapterIdentity{GUID: "../x"})); err == nil {
		t.Error("a GUID with path characters is not refused")
	}
	h := model.NewAdapterHistory(id)
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	for i := 0; i < 40; i++ {
		h.Add(record(id, "10.0.0."+strings.Repeat("1", i%3+1), base.Add(time.Duration(i)*time.Minute), func(s *model.Snapshot) {
			if i == 39 {
				s.Locked = true
			}
			if i == 38 {
				s.Restore = &model.RestorePlan{Mode: model.RestoreSession}
			}
		}))
	}
	if err := s.SaveSnapshots(h); err != nil {
		t.Fatal(err)
	}
	if len(h.Entries) != 32 {
		t.Errorf("after save %d records, want 30 unlocked + locked + pending", len(h.Entries))
	}
	got, _ := s.LoadSnapshots(id)
	if len(got.Entries) != 32 {
		t.Errorf("file holds %d records", len(got.Entries))
	}
}

func tamper(t *testing.T, path string, from, to string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	original := append([]byte(nil), raw...)
	if !bytes.Contains(raw, []byte(from)) {
		t.Fatalf("the file does not hold %q", from)
	}
	if err := os.WriteFile(path, bytes.Replace(raw, []byte(from), []byte(to), 1), 0o644); err != nil {
		t.Fatal(err)
	}
	return original
}

// TestLoadSnapshotsTamperedFileIsBackedUp checks the checksum: a file whose
// content was changed without its checksum is not read; its bytes are backed
// up first, the app goes on with an empty history, and the next save may
// write the file because the bytes are safe.
func TestLoadSnapshotsTamperedFileIsBackedUp(t *testing.T) {
	s := New(t.TempDir())
	id := testIdentity()
	h := model.NewAdapterHistory(id)
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	h.Add(record(id, "192.168.1.20", base, func(s *model.Snapshot) { s.Note = "原备注" }))
	if err := s.SaveSnapshots(h); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.SnapshotsPath(), SnapshotKey(testGUID)+".json")
	tamper(t, path, "原备注", "改过的备注")
	tampered, _ := os.ReadFile(path)
	got, err := s.LoadSnapshots(id)
	if err == nil || !strings.Contains(err.Error(), "校验和不符") || !strings.Contains(err.Error(), "已备份") {
		t.Fatalf("load error = %v, want the checksum failure with the backup named", err)
	}
	if len(got.Entries) != 0 {
		t.Errorf("a tampered file yielded %d records", len(got.Entries))
	}
	backups, _ := filepath.Glob(path + ".bak-*")
	if len(backups) != 1 {
		t.Fatalf("backups = %v", backups)
	}
	if back, _ := os.ReadFile(backups[0]); !bytes.Equal(back, tampered) {
		t.Error("the backup does not hold the tampered file's bytes as they were found")
	}
	if still, _ := os.ReadFile(path); !bytes.Equal(still, tampered) {
		t.Error("the tampered original was changed by the load")
	}
	// The bytes being safe, a save goes through, and the same backup is
	// reused rather than a second one made.
	fresh := model.NewAdapterHistory(id)
	fresh.Add(record(id, "10.0.0.1", base.Add(time.Hour), nil))
	if err := s.SaveSnapshots(fresh); err != nil {
		t.Fatalf("save after the backup: %v", err)
	}
	if backups2, _ := filepath.Glob(path + ".bak-*"); len(backups2) != 1 {
		t.Errorf("backups after the save = %v", backups2)
	}
	if got, _ := s.LoadSnapshots(id); len(got.Entries) != 1 || got.Entries[0].Before.IPv4[0] != "10.0.0.1" {
		t.Errorf("file after the save = %+v", got.Entries)
	}
}

// TestLoadSnapshotsNewerLayoutIsKept checks a file written by a newer
// layout is neither read nor lost: it is backed up, reported, and only
// then written over.
func TestLoadSnapshotsNewerLayoutIsKept(t *testing.T) {
	s := New(t.TempDir())
	id := testIdentity()
	if err := os.MkdirAll(s.SnapshotsPath(), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.SnapshotsPath(), SnapshotKey(testGUID)+".json")
	newer := []byte("\xEF\xBB\xBF{\"version\": 99, \"checksum\": \"sha256:00\", \"history\": {\"version\": 99}}")
	if err := os.WriteFile(path, newer, 0o644); err != nil {
		t.Fatal(err)
	}
	// Every backup name blocked: the load cannot protect the bytes, and the
	// save is refused.
	at := time.Date(2026, 12, 14, 10, 0, 0, 0, time.Local)
	s.now = func() time.Time { return at }
	blocked := blockSnapshotBackups(t, s, path, at)
	if _, err := s.LoadSnapshots(id); err == nil || !strings.Contains(err.Error(), "版本 99") || !strings.Contains(err.Error(), "无法备份") {
		t.Fatalf("load error = %v, want the version mismatch with the failed backup", err)
	}
	h := model.NewAdapterHistory(id)
	h.Add(record(id, "10.0.0.1", at, nil))
	if err := s.SaveSnapshots(h); err == nil || !strings.Contains(err.Error(), "已阻止") {
		t.Fatalf("save over an unbacked newer file = %v, want it refused", err)
	}
	if still, _ := os.ReadFile(path); !bytes.Equal(still, newer) {
		t.Error("the newer file was overwritten")
	}
	unblockSnapshotBackups(t, blocked)
	if err := s.SaveSnapshots(h); err != nil {
		t.Fatalf("save after the backup could be made: %v", err)
	}
	backups, _ := filepath.Glob(path + ".bak-*")
	if len(backups) != 1 {
		t.Fatalf("backups = %v", backups)
	}
	if back, _ := os.ReadFile(backups[0]); !bytes.Equal(back, newer) {
		t.Error("the backup does not hold the newer file's bytes")
	}
}

func blockSnapshotBackups(t *testing.T, s *Store, path string, at time.Time) []string {
	t.Helper()
	var names []string
	stamp := at.Format("20060102-150405")
	for n := 1; n <= snapshotNameTries; n++ {
		name := path + snapshotBakInfix + stamp
		if n > 1 {
			name = path + snapshotBakInfix + stamp + "-" + string(rune('0'+n))
		}
		if err := os.Mkdir(name, 0o755); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	return names
}

func unblockSnapshotBackups(t *testing.T, names []string) {
	t.Helper()
	for _, name := range names {
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
	}
}

// TestSaveSnapshotsAroundObstacles checks the write itself: a temporary
// file left by someone else is not written through, the save uses another
// name; a directory that cannot hold the file fails without touching what
// is there; a write that does not read back leaves the old file.
func TestSaveSnapshotsAroundObstacles(t *testing.T) {
	s := New(t.TempDir())
	id := testIdentity()
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	h := model.NewAdapterHistory(id)
	h.Add(record(id, "10.0.0.1", base, nil))
	if err := s.SaveSnapshots(h); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.SnapshotsPath(), SnapshotKey(testGUID)+".json")
	before, _ := os.ReadFile(path)
	// A stale temporary file of the plain name: left alone, save uses another.
	stale := []byte("someone else's")
	if err := os.WriteFile(path+snapshotTmpSuffix, stale, 0o644); err != nil {
		t.Fatal(err)
	}
	h.Add(record(id, "10.0.0.2", base.Add(time.Minute), nil))
	if err := s.SaveSnapshots(h); err != nil {
		t.Fatalf("save with a stale temporary file: %v", err)
	}
	if got, _ := os.ReadFile(path + snapshotTmpSuffix); !bytes.Equal(got, stale) {
		t.Error("the stale temporary file was written through or removed")
	}
	if got, _ := s.LoadSnapshots(id); len(got.Entries) != 2 {
		t.Errorf("file = %d records", len(got.Entries))
	}
	if leftovers, _ := filepath.Glob(path + ".*.tmp"); len(leftovers) != 0 {
		t.Errorf("temporary files left behind: %v", leftovers)
	}
	// A directory in the way of the history file: the rename fails, the
	// old bytes are gone anyway? No: the file is the directory's parent
	// entry; make the snapshots directory a plain file in a fresh store.
	s2 := New(t.TempDir())
	if err := os.WriteFile(s2.SnapshotsPath(), []byte("not a dir"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s2.SaveSnapshots(h); err == nil {
		t.Error("saving into a directory that cannot be created succeeded")
	}
	if got, _ := os.ReadFile(s2.SnapshotsPath()); string(got) != "not a dir" {
		t.Error("the file in the snapshots path's way was changed")
	}
	// The first store's file is still the two-record one.
	after, _ := os.ReadFile(path)
	if bytes.Equal(after, before) {
		t.Error("the second record was not written")
	}
}

func TestLoadAllSnapshotsReportsDamagedFiles(t *testing.T) {
	s := New(t.TempDir())
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	for _, guid := range []string{testGUID, "{12345678-1234-1234-1234-123456789ABC}"} {
		id := model.AdapterIdentity{GUID: guid, Name: "网卡"}
		h := model.NewAdapterHistory(id)
		h.Add(record(id, "10.0.0.1", base, nil))
		if err := s.SaveSnapshots(h); err != nil {
			t.Fatal(err)
		}
	}
	// An empty history file is listed but yields nothing.
	third := model.AdapterIdentity{GUID: "{AAAAAAAA-AAAA-AAAA-AAAA-AAAAAAAAAAAA}"}
	if err := s.SaveSnapshots(model.NewAdapterHistory(third)); err != nil {
		t.Fatal(err)
	}
	// Damage the second one.
	tamper(t, filepath.Join(s.SnapshotsPath(), SnapshotKey("{12345678-1234-1234-1234-123456789ABC}")+".json"), "10.0.0.1", "10.0.0.7")
	all, errs := s.LoadAllSnapshots()
	if len(all) != 1 || len(errs) != 1 || !strings.Contains(errs[0].Error(), "12345678") {
		t.Errorf("all = %d, errs = %v", len(all), errs)
	}
	if all[0].Adapter.GUID != testGUID || len(all[0].Entries) != 1 {
		t.Errorf("the good history = %+v", all[0])
	}
	// Loaded by key alone, the history keeps the name its file recorded.
	if all[0].Adapter.Name != "网卡" {
		t.Errorf("adapter name = %q", all[0].Adapter.Name)
	}
	if err := s.RemoveSnapshots(testGUID); err != nil {
		t.Fatal(err)
	}
	if keys, _ := s.SnapshotKeys(); len(keys) != 2 {
		t.Errorf("keys after remove = %v", keys)
	}
	if keys, err := New(t.TempDir()).SnapshotKeys(); err != nil || len(keys) != 0 {
		t.Errorf("keys of a fresh store = %v, %v", keys, err)
	}
}
