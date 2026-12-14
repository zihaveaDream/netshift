package store

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"netshift/internal/model"
)

const oldSchemaJSON = `{"limit": 50, "unlimited": false, "entries": [
 {"at":"2026-12-14T08:00:00+08:00","adapter":"以太网","adapter_type":"以太网","mac":"02-1A-2B-3C-4D-5E",
  "ip":"192.168.1.33","mask":"255.255.255.0","gateway":"192.168.1.1","dns":["223.5.5.5","114.114.114.114"],"source":"自动检测"},
 {"at":"2026-12-13T08:00:00+08:00","adapter":"WLAN","ip":"10.20.30.40","mask":"255.255.0.0","dns":["192.168.1.1"],"source":"恢复DHCP"}
]}`

func migrationNames(s *Store, at time.Time) []string {
	base := s.dhcpMigrationBackupPath(at)
	names := []string{base}
	for n := 1; n < dhcpBackupAttempts; n++ {
		names = append(names, fmt.Sprintf("%s-%d", base, n))
	}
	return names
}

// TestLoadDHCPHistoryOldSchemaMigratesWithVerifiedBackup checks the first
// structural migration: the old file is backed up exclusively byte for byte
// under a migration name before anything writes the new structure, the
// original stays until a save, and the saved file carries schema 2 with the
// old records intact.
func TestLoadDHCPHistoryOldSchemaMigratesWithVerifiedBackup(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	at := time.Date(2026, 12, 14, 10, 0, 0, 0, time.Local)
	s.now = func() time.Time { return at }
	raw := []byte(oldSchemaJSON)
	if err := os.WriteFile(s.DHCPHistoryPath(), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	h, err := s.LoadDHCPHistory()
	if err != nil {
		t.Fatalf("load old history: %v", err)
	}
	if h.Schema != model.DHCPHistorySchema || len(h.Entries) != 2 {
		t.Fatalf("loaded = schema %d, %d entries", h.Schema, len(h.Entries))
	}
	// The pre-migration backup holds the exact original bytes and the
	// original file itself is still what it was.
	backup := s.dhcpMigrationBackupPath(at)
	if got, err := os.ReadFile(backup); err != nil || !bytes.Equal(got, raw) {
		t.Fatalf("migration backup = %d bytes, %v; want the original %d bytes", len(got), err, len(raw))
	}
	if got, err := os.ReadFile(s.DHCPHistoryPath()); err != nil || !bytes.Equal(got, raw) {
		t.Errorf("the original file was changed before a save: %v", err)
	}
	// Old records keep their data and order; optional fields read as unset.
	first := h.Entries[0]
	if first.Adapter != "以太网" || first.IP != "192.168.1.33" || strings.Join(first.DNS, ";") != "223.5.5.5;114.114.114.114" {
		t.Errorf("old record changed: %+v", first)
	}
	if first.GUID != "" || first.Server != "" || !first.ExpiresAt.IsZero() || first.Note != "" || first.Favorite {
		t.Errorf("old record gained optional fields: %+v", first)
	}
	if !first.EffectiveFirstAt().Equal(first.At) || first.EffectiveCount() != 1 {
		t.Errorf("old record summary = %+v", first)
	}
	// First save writes the new structure; a later load needs no migration
	// and adds no backup.
	if err := s.SaveDHCPHistory(h); err != nil {
		t.Fatalf("save migrated history: %v", err)
	}
	if s.writes != 1 {
		t.Errorf("writes = %d, want 1", s.writes)
	}
	backupsBefore, _ := filepath.Glob(filepath.Join(dir, DHCPHistoryFile+".bak-migration-*"))
	if len(backupsBefore) != 1 {
		t.Fatalf("migration backups = %v, want 1", backupsBefore)
	}
	s2 := New(dir)
	if _, err := s2.LoadDHCPHistory(); err != nil {
		t.Fatalf("reload migrated file: %v", err)
	}
	backupsAfter, _ := filepath.Glob(filepath.Join(dir, DHCPHistoryFile+".bak-migration-*"))
	if len(backupsAfter) != 1 {
		t.Errorf("reload of the migrated file made another backup: %v", backupsAfter)
	}
}

// TestLoadDHCPHistoryMigrationBackupFailureBlocksWrites checks that when the
// pre-migration backup cannot be written, the original file stays as it was,
// nothing overwrites it, and the save retries the backup and succeeds once it
// can be written.
func TestLoadDHCPHistoryMigrationBackupFailureBlocksWrites(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	at := time.Date(2026, 12, 14, 10, 0, 0, 0, time.Local)
	s.now = func() time.Time { return at }
	raw := []byte(oldSchemaJSON)
	if err := os.WriteFile(s.DHCPHistoryPath(), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	blocked := migrationNames(s, at)
	for _, name := range blocked {
		if err := os.Mkdir(name, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	h, err := s.LoadDHCPHistory()
	if err == nil || !strings.Contains(err.Error(), "备份") || !strings.Contains(err.Error(), "不会写入") {
		t.Fatalf("load error = %v, want it to say the backup failed and writes are blocked", err)
	}
	if len(h.Entries) != 2 {
		t.Errorf("the readable history was dropped: %d entries", len(h.Entries))
	}
	if got, err := os.ReadFile(s.DHCPHistoryPath()); err != nil || !bytes.Equal(got, raw) {
		t.Errorf("the original was changed: %v", err)
	}
	h.Record(model.DHCPHistoryEntry{Adapter: "以太网", IP: "10.0.0.1", Source: "自动检测"}, false)
	if err := s.SaveDHCPHistory(h); err == nil || !strings.Contains(err.Error(), "已阻止写入") {
		t.Fatalf("save over an unbacked migration = %v, want it refused", err)
	}
	if got, err := os.ReadFile(s.DHCPHistoryPath()); err != nil || !bytes.Equal(got, raw) {
		t.Errorf("the original was overwritten without a backup: %v", err)
	}
	if s.writes != 0 {
		t.Errorf("%d writes went through", s.writes)
	}
	for _, name := range blocked {
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SaveDHCPHistory(h); err != nil {
		t.Fatalf("save after the backup could be written: %v", err)
	}
	if s.writes != 1 {
		t.Errorf("writes = %d, want 1", s.writes)
	}
	backup := s.dhcpMigrationBackupPath(at)
	if got, err := os.ReadFile(backup); err != nil || !bytes.Equal(got, raw) {
		t.Errorf("migration backup = %d bytes, %v; want the original %d bytes", len(got), err, len(raw))
	}
	loaded, err := s.LoadDHCPHistory()
	if err != nil || len(loaded.Entries) != 3 || loaded.Schema != model.DHCPHistorySchema {
		t.Errorf("after the save: schema %d, %d entries, %v", loaded.Schema, len(loaded.Entries), err)
	}
}

// TestSaveDHCPHistoryOverOldFileMigratesFirst checks a first save from a
// fresh store over an old-structure file also makes the verified exclusive
// pre-migration backup before replacing it, and refuses to write when that
// backup cannot be made.
func TestSaveDHCPHistoryOverOldFileMigratesFirst(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	at := time.Date(2026, 12, 14, 10, 0, 0, 0, time.Local)
	s.now = func() time.Time { return at }
	raw := []byte(oldSchemaJSON)
	if err := os.WriteFile(s.DHCPHistoryPath(), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	h := model.NewDHCPHistory()
	h.Record(model.DHCPHistoryEntry{Adapter: "以太网", IP: "10.0.0.1", At: at, Source: "自动检测"}, true)
	// Blocked backup: the old file is not overwritten.
	blocked := migrationNames(s, at)
	for _, name := range blocked {
		if err := os.Mkdir(name, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SaveDHCPHistory(h); err == nil || !strings.Contains(err.Error(), "已阻止写入") {
		t.Fatalf("save over old file without backup = %v, want refusal", err)
	}
	if got, err := os.ReadFile(s.DHCPHistoryPath()); err != nil || !bytes.Equal(got, raw) {
		t.Errorf("the old file changed without a backup: %v", err)
	}
	for _, name := range blocked {
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SaveDHCPHistory(h); err != nil {
		t.Fatalf("save after unblocking: %v", err)
	}
	if got, err := os.ReadFile(s.dhcpMigrationBackupPath(at)); err != nil || !bytes.Equal(got, raw) {
		t.Errorf("migration backup does not hold the old bytes: %v", err)
	}
	loaded, err := s.LoadDHCPHistory()
	if err != nil || loaded.Schema != model.DHCPHistorySchema || len(loaded.Entries) != 1 {
		t.Errorf("after migration: schema %d, %d entries, %v", loaded.Schema, len(loaded.Entries), err)
	}
}

// of an old UTF-16 file is the file's own bytes, not the decoded text.
// TestLoadDHCPHistoryUTF16MigrationBackupIsExact checks the migration backup
// of an old UTF-16 file is the file's own bytes, not the decoded text.
func TestLoadDHCPHistoryUTF16MigrationBackupIsExact(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	at := time.Date(2026, 12, 14, 10, 0, 0, 0, time.Local)
	s.now = func() time.Time { return at }
	body := `{"limit": 100, "entries": [{"at": "2026-12-02T10:20:01+08:00", "adapter": "以太网", "ip": "192.168.1.33", "dns": ["1.1.1.1", "8.8.8.8", "9.9.9.9"]}]}`
	raw := append([]byte{0xFF, 0xFE}, utf16LE(body)...)
	if err := os.WriteFile(s.DHCPHistoryPath(), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadDHCPHistory(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(s.dhcpMigrationBackupPath(at))
	if err != nil || !bytes.Equal(got, raw) {
		t.Errorf("UTF-16 migration backup differs from the original file: %v", err)
	}
	// A second load of the untouched old file reuses the verified backup.
	s2 := New(dir)
	if _, err := s2.LoadDHCPHistory(); err != nil {
		t.Fatal(err)
	}
	backups, _ := filepath.Glob(filepath.Join(dir, DHCPHistoryFile+".bak-migration-*"))
	if len(backups) != 1 {
		t.Errorf("a retried load piled up backups: %v", backups)
	}
}

// TestDHCPHistoryNewFieldsPersistAndFavoritesSurviveSave checks the new
// optional fields round-trip through the file, DNS order and count survive,
// and a save that trims keeps favorites while cutting normal records.
func TestDHCPHistoryNewFieldsPersistAndFavoritesSurviveSave(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	h := model.NewDHCPHistory()
	h.SetLimit(0, true)
	fav := model.DHCPHistoryEntry{At: base, Adapter: "以太网", AdapterType: "以太网", GUID: "G-1", MAC: "02-1A-2B-3C-4D-5E",
		IP: "10.0.0.5", Mask: "255.255.255.0", Gateway: "10.0.0.1", DNS: []string{"223.5.5.5", "114.114.114.114", "1.1.1.1"},
		Source: "自动检测", Server: "10.0.0.254", ExpiresAt: base.Add(24 * time.Hour), Note: "现场备注"}
	for i := 0; i < 6; i++ {
		fav.At = base.Add(time.Duration(i) * time.Second)
		h.Record(fav, true)
	}
	// Mark the top and the bottom record as favorites, so a trim at limit 3
	// keeps both and cuts only the normal records between them.
	if !h.SetFavorite(h.Entries[0], true) {
		t.Fatal("top favorite not set")
	}
	if !h.SetFavorite(h.Entries[len(h.Entries)-1], true) {
		t.Fatal("bottom favorite not set")
	}
	if !h.SetNote(fav, "现场备注-修改") {
		t.Fatal("note not updated")
	}
	if err := s.SaveDHCPHistory(h); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadDHCPHistory()
	if err != nil {
		t.Fatal(err)
	}
	if got.Schema != model.DHCPHistorySchema || len(got.Entries) != 6 {
		t.Fatalf("round trip = schema %d, %d entries", got.Schema, len(got.Entries))
	}
	top := got.Entries[0]
	if top.GUID != "G-1" || top.Server != "10.0.0.254" || !top.ExpiresAt.Equal(base.Add(24*time.Hour)) ||
		top.Note != "现场备注-修改" || !top.Favorite || top.Count != 6 {
		t.Errorf("new fields lost: %+v", top)
	}
	if !top.FirstAt.Equal(base) || !top.LastAt.Equal(base.Add(5*time.Second)) || top.Count != 6 {
		t.Errorf("summary lost: first %v last %v count %d", top.FirstAt, top.LastAt, top.Count)
	}
	if strings.Join(top.DNS, ",") != "223.5.5.5,114.114.114.114,1.1.1.1" {
		t.Errorf("DNS order lost: %v", top.DNS)
	}
	// Lowering the limit keeps the favorites and cuts normal records.
	if err := got.SetLimit(3, false); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveDHCPHistory(got); err != nil {
		t.Fatal(err)
	}
	again, err := s.LoadDHCPHistory()
	if err != nil {
		t.Fatal(err)
	}
	favs := 0
	for _, e := range again.Entries {
		if e.Favorite {
			favs++
		}
	}
	if favs != 2 || len(again.Entries) != 5 {
		t.Errorf("after trimmed save: %d entries, %d favorites: %+v", len(again.Entries), favs, again.Entries)
	}
}
