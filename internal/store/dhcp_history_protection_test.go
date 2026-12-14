package store

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"netshift/internal/model"
)

// TestLoadDHCPHistoryBackupFailureBlocksOverwrite is the protection of a
// damaged file whose backup cannot be written: the app still starts with an
// empty history, but nothing overwrites the original until its backup
// succeeds, so what the user could still recover by hand is never lost.
func TestLoadDHCPHistoryBackupFailureBlocksOverwrite(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	at := time.Date(2026, 12, 14, 10, 0, 0, 0, time.Local)
	s.now = func() time.Time { return at }
	raw := []byte("\xEF\xBB\xBF{\"limit\": 50, \"entries\": [{\"adapter\": \"以太网\", \"ip\": \"192.168.1.33\"")
	if err := os.WriteFile(s.DHCPHistoryPath(), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	// Directories where the backups would go: none can be written, whatever
	// number it takes.
	blocked := blockBackupNames(t, s, at)
	h, err := s.LoadDHCPHistory()
	if err == nil || !strings.Contains(err.Error(), "无法备份") || !strings.Contains(err.Error(), "不会写入") {
		t.Fatalf("load error = %v, want it to say the backup failed and the file is kept", err)
	}
	if h.Limit != 50 || len(h.Entries) != 0 {
		t.Errorf("a damaged file yielded %+v, want the default empty history", h)
	}
	if !s.damaged {
		t.Fatal("the store did not note the file as damaged and unbacked")
	}
	// Nothing the app does next may overwrite the original.
	if err := s.SaveDHCPHistory(h); err == nil || !strings.Contains(err.Error(), "已阻止") {
		t.Fatalf("save over an unbacked damaged file = %v, want it refused", err)
	}
	h.Record(model.DHCPHistoryEntry{Adapter: "以太网", IP: "10.0.0.1", Source: "自动检测"}, true)
	if err := s.SaveDHCPHistory(h); err == nil || !strings.Contains(err.Error(), "已阻止") {
		t.Fatalf("save of a recorded history over an unbacked damaged file = %v, want it refused", err)
	}
	still, err := os.ReadFile(s.DHCPHistoryPath())
	if err != nil || !bytes.Equal(still, raw) {
		t.Errorf("the damaged original was changed: %v", err)
	}
	if s.writes != 0 {
		t.Errorf("%d writes went through", s.writes)
	}
	// The history in memory is intact: the record was not lost to the refusal.
	if len(h.Entries) != 1 {
		t.Errorf("the refused save dropped the in-memory record: %+v", h.Entries)
	}
	// Once the backups can be written, the save goes through: the backup holds
	// the original bytes, the file the new history.
	backup := unblockBackupNames(t, blocked)
	if err := s.SaveDHCPHistory(h); err != nil {
		t.Fatalf("save after the backup could be written: %v", err)
	}
	if s.writes != 1 || s.damaged {
		t.Errorf("writes = %d, damaged = %v, want 1 and false", s.writes, s.damaged)
	}
	if got, err := os.ReadFile(backup); err != nil || !bytes.Equal(got, raw) {
		t.Errorf("backup = %d bytes, %v, want the original %d bytes", len(got), err, len(raw))
	}
	loaded, err := s.LoadDHCPHistory()
	if err != nil || len(loaded.Entries) != 1 || loaded.Entries[0].IP != "10.0.0.1" {
		t.Errorf("after the save the file = %+v, %v", loaded, err)
	}
}

// blockBackupNames puts a directory at every name a backup of the history
// written at at could take, so none can be written; it returns the names.
func blockBackupNames(t *testing.T, s *Store, at time.Time) []string {
	t.Helper()
	base := s.dhcpHistoryBackupPath(at)
	names := []string{base}
	for n := 1; n < dhcpBackupAttempts; n++ {
		names = append(names, fmt.Sprintf("%s-%d", base, n))
	}
	for _, name := range names {
		if err := os.Mkdir(name, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return names
}

// unblockBackupNames removes the blockers and returns the base name.
func unblockBackupNames(t *testing.T, names []string) string {
	t.Helper()
	for _, name := range names {
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
	}
	return names[0]
}

// TestSaveDHCPHistorySkipIdentical checks the writes are merged by content:
// saving the same history again is free, a changed one is written, a file
// that changed behind the store's back is rewritten, and a fresh store
// writes once before merging.
func TestSaveDHCPHistorySkipIdentical(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	h := testDHCPHistory()
	if err := s.SaveDHCPHistory(h); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(s.DHCPHistoryPath())
	if err := s.SaveDHCPHistory(h); err != nil {
		t.Fatal(err)
	}
	if s.writes != 1 {
		t.Errorf("the same history was written twice")
	}
	after, _ := os.ReadFile(s.DHCPHistoryPath())
	if !bytes.Equal(before, after) {
		t.Error("the skipped write changed the file")
	}
	// A changed limit is a change, entries or not.
	h.SetLimit(200, false)
	if err := s.SaveDHCPHistory(h); err != nil {
		t.Fatal(err)
	}
	if s.writes != 2 {
		t.Errorf("a changed limit was not written: writes = %d", s.writes)
	}
	// A record is a change.
	h.Record(model.DHCPHistoryEntry{Adapter: "WLAN", IP: "10.0.0.9", At: time.Now()}, false)
	if err := s.SaveDHCPHistory(h); err != nil {
		t.Fatal(err)
	}
	if s.writes != 3 {
		t.Errorf("a record was not written: writes = %d", s.writes)
	}
	// The file gone or changed behind the store's back: written again.
	if err := os.Remove(s.DHCPHistoryPath()); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveDHCPHistory(h); err != nil {
		t.Fatal(err)
	}
	if s.writes != 4 {
		t.Errorf("a missing file was not rewritten: writes = %d", s.writes)
	}
	if err := os.WriteFile(s.DHCPHistoryPath(), []byte(`{"limit": 7, "entries": []}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveDHCPHistory(h); err != nil {
		t.Fatal(err)
	}
	if s.writes != 5 {
		t.Errorf("a file changed behind the store's back was not rewritten: writes = %d", s.writes)
	}
	loaded, _ := s.LoadDHCPHistory()
	if loaded.Limit != 200 || len(loaded.Entries) != 3 {
		t.Errorf("file = %+v", loaded)
	}
	// A new store, as after a restart: the first save writes, then merges.
	s2 := New(dir)
	if _, err := s2.LoadDHCPHistory(); err != nil {
		t.Fatal(err)
	}
	if err := s2.SaveDHCPHistory(loaded); err != nil {
		t.Fatal(err)
	}
	if s2.writes != 1 {
		t.Errorf("a fresh store wrote %d times, want once", s2.writes)
	}
	if err := s2.SaveDHCPHistory(loaded); err != nil {
		t.Fatal(err)
	}
	if s2.writes != 1 {
		t.Errorf("the fresh store wrote the same history twice")
	}
}

func TestHistoryPreservesExistingTemporaryFile(t *testing.T) {
	s := New(t.TempDir())
	path := s.DHCPHistoryPath() + ".tmp"
	before := []byte("previous writer")
	if err := os.WriteFile(path, before, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveDHCPHistory(testDHCPHistory()); err == nil {
		t.Error("临时文件已被占用时仍保存成功")
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, before) {
		t.Errorf("原临时文件被改动或删除：%v", err)
	}
	if _, err := os.Stat(s.DHCPHistoryPath()); !os.IsNotExist(err) {
		t.Errorf("提交了未独占写入的文件：%v", err)
	}
}

// A blocked write must leave the history and the existing directory intact.
func TestSaveDHCPHistoryKeepsFileWhenTmpFails(t *testing.T) {
	s := New(t.TempDir())
	if err := s.SaveDHCPHistory(testDHCPHistory()); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(s.DHCPHistoryPath())
	if err := os.Mkdir(s.DHCPHistoryPath()+".tmp", 0o755); err != nil {
		t.Fatal(err)
	}
	h := testDHCPHistory()
	h.Clear()
	if err := s.SaveDHCPHistory(h); err == nil {
		t.Fatal("save with a directory in the temporary file's way succeeded")
	}
	after, err := os.ReadFile(s.DHCPHistoryPath())
	if err != nil || !bytes.Equal(before, after) {
		t.Errorf("the old file changed: %v", err)
	}
	tmp := s.DHCPHistoryPath() + ".tmp"
	if info, err := os.Stat(tmp); err != nil || !info.IsDir() {
		t.Fatalf("原目录丢失：%v", err)
	}
	if err := os.Remove(tmp); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveDHCPHistory(h); err != nil {
		t.Fatal(err)
	}
	if loaded, _ := s.LoadDHCPHistory(); len(loaded.Entries) != 0 {
		t.Errorf("file after the retry = %+v", loaded)
	}
}

// TestRenameOverwriteRetriesWhileHeld checks the rename's retry: while
// another process holds the destination, Windows refuses the rename and the
// retries wait for it; once released, the rename goes through. Elsewhere the
// rename is not blocked by an open handle and succeeds at once.
func TestRenameOverwriteRetriesWhileHeld(t *testing.T) {
	dir := t.TempDir()
	dst, tmp := filepath.Join(dir, "dst"), filepath.Join(dir, "tmp")
	if err := os.WriteFile(dst, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tmp, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	held, err := os.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	err = renameOverwrite(tmp, dst)
	held.Close()
	if runtime.GOOS == "windows" {
		if err == nil || !transientRenameError(err) {
			t.Fatalf("rename over a held file = %v, want a transient error", err)
		}
		if waited := time.Since(start); waited < 70*time.Millisecond {
			t.Errorf("the retries gave up after %v, want the 5+10+20+40 ms backoff", waited)
		}
		if got, _ := os.ReadFile(dst); string(got) != "old" {
			t.Errorf("the held destination changed: %q", got)
		}
		if err := renameOverwrite(tmp, dst); err != nil {
			t.Fatalf("rename after the release: %v", err)
		}
	} else if err != nil {
		t.Fatalf("rename = %v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "new" {
		t.Errorf("destination = %q, want new", got)
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Errorf("the temporary file is still there: %v", err)
	}
	// A permanent error is returned at once, not retried.
	start = time.Now()
	if err := renameOverwrite(filepath.Join(dir, "missing"), dst); err == nil {
		t.Fatal("renaming a missing file succeeded")
	}
	if time.Since(start) > 50*time.Millisecond {
		t.Error("a missing source was retried")
	}
}

// BenchmarkDHCPHistorySaveSkip10000 is a save of the content the file already
// holds: the comparison of all records, and no write.
func BenchmarkDHCPHistorySaveSkip10000(b *testing.B) {
	s := New(b.TempDir())
	h := model.DHCPHistory{Unlimited: true}
	base := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local)
	for i := 0; i < 10000; i++ {
		h.Record(model.DHCPHistoryEntry{Adapter: "以太网", IP: "10." + fmt.Sprint(i/256%256) + "." + fmt.Sprint(i%256) + ".7",
			Mask: "255.255.255.0", Gateway: "192.168.1.1", DNS: []string{"223.5.5.5", "114.114.114.114"}, Source: "自动检测",
			At: base.Add(time.Duration(i) * time.Second)}, true)
	}
	if err := s.SaveDHCPHistory(h); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := s.SaveDHCPHistory(h); err != nil {
			b.Fatal(err)
		}
	}
	if s.writes != 1 {
		b.Fatalf("writes = %d, want 1", s.writes)
	}
}

// BenchmarkDHCPHistoryLatest10000 is the lookup Record's dedup relies on,
// on a 10000-entry history whose caches are warm.
func BenchmarkDHCPHistoryLatest10000(b *testing.B) {
	base := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local)
	h := bigHistoryForBench(10000, base)
	h.LatestForAdapter("以太网")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := h.LatestForAdapter("以太网"); !ok {
			b.Fatal("no latest")
		}
	}
}

func bigHistoryForBench(n int, base time.Time) model.DHCPHistory {
	h := model.DHCPHistory{Unlimited: true}
	for i := n - 1; i >= 0; i-- {
		h.Entries = append(h.Entries, model.DHCPHistoryEntry{Adapter: []string{"以太网", "WLAN", "VPN", "以太网 2", "Wi-Fi"}[i%5],
			AdapterType: "type-" + fmt.Sprint(i%7), MAC: fmt.Sprintf("02-1A-2B-3C-%02X-%02X", i/256, i%256),
			IP: "10." + fmt.Sprint(i/256%256) + "." + fmt.Sprint(i%256) + ".7", Mask: "255.255.255.0", Gateway: "192.168.1.1",
			DNS: []string{"223.5.5.5", "114.114.114.114"}, Source: "自动检测", At: base.Add(time.Duration(i) * time.Second)})
	}
	return h
}

// BenchmarkDHCPHistorySave10000 is the write the app does when a lease of a
// 10000-entry history changes: one record, one save.
func BenchmarkDHCPHistorySave10000(b *testing.B) {
	s := New(b.TempDir())
	h := model.DHCPHistory{Unlimited: true}
	base := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local)
	for i := 0; i < 10000; i++ {
		h.Record(model.DHCPHistoryEntry{Adapter: "以太网", IP: "10." + fmt.Sprint(i/256%256) + "." + fmt.Sprint(i%256) + ".7",
			Mask: "255.255.255.0", Gateway: "192.168.1.1", DNS: []string{"223.5.5.5", "114.114.114.114"}, Source: "自动检测",
			At: base.Add(time.Duration(i) * time.Second)}, true)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.Record(model.DHCPHistoryEntry{Adapter: "以太网", IP: "192.168.1." + fmt.Sprint(i%250+1),
			Mask: "255.255.255.0", Gateway: "192.168.1.1", DNS: []string{"223.5.5.5", "114.114.114.114"}, Source: "自动检测",
			At: base.Add(time.Duration(10000+i) * time.Second)}, true)
		if err := s.SaveDHCPHistory(h); err != nil {
			b.Fatal(err)
		}
	}
	if s.writes != b.N {
		b.Fatalf("writes = %d, want %d", s.writes, b.N)
	}
	if len(h.Entries) != 10000+b.N {
		b.Fatalf("entries = %d", len(h.Entries))
	}
}
