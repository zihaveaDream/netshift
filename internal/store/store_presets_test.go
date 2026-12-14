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

// externallyEditedFile is an ip.dat as an editor might leave it: comments
// and a key NetShift does not know, which a re-serialization from memory
// would drop. A failed Save must leave these bytes exactly as they are.
const externallyEditedFile = "\ufeff; NetShift 配置文件\n; 我自己的备注\n[旧方案]\nAdapter=以太网\nDHCP=1\nUsage=2\nCustomKey=keep me\n"

// writeProfileFile puts content at ip.dat and returns its bytes.
func writeProfileFile(t *testing.T, s *Store, content string) []byte {
	t.Helper()
	raw := []byte(content)
	if err := os.WriteFile(filepath.Join(s.Dir, ProfileFile), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return raw
}

// assertNoTempFile checks Save left no ip.dat.tmp behind.
func assertNoTempFile(t *testing.T, s *Store) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(s.Dir, ProfileFile+".tmp")); !os.IsNotExist(err) {
		t.Errorf("ip.dat.tmp was left behind (%v)", err)
	}
}

// TestSaveRefusesWhatTheFileCannotCarry: a profile the INI cannot hold whole
// — a gateway the parser skips, an address or DNS server a separator would
// split, a value a newline breaks, a time RFC3339 cannot write — is refused
// by name and field, and the real file keeps its bytes, comments and unknown
// keys included. Each case is a profile of the same name whose saved copy
// would come back with part of its content missing.
func TestSaveRefusesWhatTheFileCannotCarry(t *testing.T) {
	stamp := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		name    string
		profile model.Profile
		want    string
	}{
		{"gateway the parser skips", model.Profile{Name: "多址", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"},
			Gateways: []model.Gateway{{Addr: "192.168.1.1"}, {Addr: "not-an-address"}}, UpdatedAt: stamp}, "方案「多址」的网关"},
		{"negative gateway metric", model.Profile{Name: "多址", Gateways: []model.Gateway{{Addr: "192.168.1.1", Metric: -1}}, UpdatedAt: stamp}, "方案「多址」的网关"},
		{"gateway metric over 9999", model.Profile{Name: "多址", Gateways: []model.Gateway{{Addr: "192.168.1.1", Metric: 10000}}, UpdatedAt: stamp}, "方案「多址」的网关"},
		{"address with a pipe", model.Profile{Name: "多址", IPv4: []string{"192.168.1.10|9"}, Masks: []string{"255.255.255.0"}, UpdatedAt: stamp}, "方案「多址」的IP 地址"},
		{"mask with a pipe", model.Profile{Name: "多址", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0|1"}, UpdatedAt: stamp}, "方案「多址」的子网掩码"},
		{"DNS server with a semicolon", model.Profile{Name: "多址", DNS: []string{"1.1.1.1;2.2.2.2"}, UpdatedAt: stamp}, "方案「多址」的DNS"},
		{"location with a newline", model.Profile{Name: "多址", Location: "机房\n二楼", UpdatedAt: stamp}, "无法回读"},
		{"name with a newline", model.Profile{Name: "多\n址", UpdatedAt: stamp}, "无法回读"},
		{"time RFC3339 cannot write", model.Profile{Name: "多址", UpdatedAt: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)}, "方案「多址」的更新时间"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Over an existing file: its bytes stay.
			s := New(t.TempDir())
			original := writeProfileFile(t, s, externallyEditedFile)
			err := s.Save([]model.Profile{tc.profile})
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "原文件未改动") {
				t.Fatalf("Save() = %v, want an error naming %q", err, tc.want)
			}
			after, _ := os.ReadFile(filepath.Join(s.Dir, ProfileFile))
			if !bytes.Equal(after, original) {
				t.Errorf("the failed Save changed ip.dat:\n%q\nwant\n%q", after, original)
			}
			assertNoTempFile(t, s)

			// With no file yet: none appears.
			s2 := New(t.TempDir())
			if err := s2.Save([]model.Profile{tc.profile}); err == nil {
				t.Fatal("the first Save with a profile the file cannot carry succeeded")
			}
			if _, err := os.Stat(filepath.Join(s2.Dir, ProfileFile)); !os.IsNotExist(err) {
				t.Errorf("a failed first Save created ip.dat (%v)", err)
			}
			assertNoTempFile(t, s2)
		})
	}
}

// TestSaveAcceptedEquivalences: what the verification treats as the same —
// blank entries left out, nil and empty lists, values trimmed, a zero time
// stamped now, a time cut to the second RFC3339 writes — saves and loads.
func TestSaveAcceptedEquivalences(t *testing.T) {
	s := New(t.TempDir())
	precise := time.Date(2026, 12, 14, 10, 20, 30, 987654321, time.UTC)
	in := []model.Profile{
		{Name: "办公室", Location: " 北京 ", IPv4: []string{" 192.168.1.10 ", ""}, Masks: []string{"255.255.255.0", ""},
			Gateways: []model.Gateway{{Addr: " 192.168.1.1 "}}, DNS: []string{"", "1.1.1.1"}, UpdatedAt: precise},
		{Name: "家里", DHCP: true, DNS: nil},
		{Name: "空网关", IPv4: []string{"10.0.0.1"}, Masks: []string{"255.0.0.0"}, Gateways: []model.Gateway{}},
	}
	if err := s.Save(in); err != nil {
		t.Fatalf("Save() = %v, want the equivalences accepted", err)
	}
	got, err := s.Load()
	if err != nil || len(got) != 3 {
		t.Fatalf("Load() = %+v, %v", got, err)
	}
	byName := map[string]model.Profile{}
	for _, p := range got {
		byName[p.Name] = p
	}
	if p := byName["办公室"]; strings.Join(p.IPv4, ",") != "192.168.1.10" || strings.Join(p.Masks, ",") != "255.255.255.0" ||
		p.Location != "北京" || p.Gateways[0].Addr != "192.168.1.1" || strings.Join(p.DNS, ",") != "1.1.1.1" {
		t.Errorf("办公室 = %+v", p)
	}
	if p := byName["办公室"]; !p.UpdatedAt.Equal(precise.Truncate(time.Second)) || p.UpdatedAt.Nanosecond() != 0 {
		t.Errorf("UpdatedAt = %v, want %v", p.UpdatedAt, precise.Truncate(time.Second))
	}
	if p := byName["家里"]; p.UpdatedAt.IsZero() || !p.DHCP || len(p.DNS) != 0 {
		t.Errorf("家里 = %+v, want the zero time stamped and the nil list kept empty", p)
	}
	if p := byName["空网关"]; len(p.Gateways) != 0 {
		t.Errorf("空网关 = %+v", p)
	}
	// Saving what was loaded saves again: the file is already in the shape
	// the parser recovers.
	if err := s.Save(got); err != nil {
		t.Errorf("re-saving the loaded profiles: %v", err)
	}
}

// TestSaveWriteFailureLeavesOriginalUntouched: a temp file that cannot be
// written (a directory sits where Save writes it) is an error that leaves
// the real file and its bytes alone, with no partial file anywhere.
func TestSaveWriteFailureLeavesOriginalUntouched(t *testing.T) {
	s := New(t.TempDir())
	original := writeProfileFile(t, s, externallyEditedFile)
	// The directory blocking ip.dat.tmp holds a file: Save removes the temp
	// path after a failure, which would otherwise clear the block.
	block := filepath.Join(s.Dir, ProfileFile+".tmp")
	if err := os.Mkdir(block, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(block, "keep"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.Save([]model.Profile{testProfile("新方案")}); err == nil {
		t.Fatal("Save() succeeded over a blocked temp file")
	}
	after, _ := os.ReadFile(filepath.Join(s.Dir, ProfileFile))
	if !bytes.Equal(after, original) {
		t.Errorf("the failed Save changed ip.dat")
	}
	if entries := dirEntries(t, s); len(entries) != 2 {
		t.Errorf("unexpected files after a failed Save: %v", entries)
	}
}

const legacySample = "北京-XX,办公,以太网,192.168.1.10,255.255.255.0,192.168.1.1,192.168.1.1,8.8.8.8\r\n" +
	"上海-YY,测试,以太网,10.1.1.5,255.0.0.0,未填写,未填写,未填写\r\n" +
	"旧格式,以太网,172.16.1.5,255.255.0.0,172.16.0.1,1.1.1.1,2.2.2.2\r\n"

var migrationTime = time.Date(2026, 12, 14, 10, 30, 0, 0, time.Local)

func writeLegacy(t *testing.T, s *Store, content string) []byte {
	t.Helper()
	raw := []byte(content)
	if err := os.WriteFile(filepath.Join(s.Dir, LegacyFile), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return raw
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// TestMigrateLegacyBacksUpWritesThenArchives is the guarded import: the old
// file is copied and the copy verified, ip.dat is written from the import,
// and only then is the old file renamed — the backup, the archive and
// ip.dat all hold what they should, in that order of names.
func TestMigrateLegacyBacksUpWritesThenArchives(t *testing.T) {
	s := New(t.TempDir())
	original := writeLegacy(t, s, legacySample)

	m, err := s.MigrateLegacy(migrationTime)
	if err != nil {
		t.Fatalf("MigrateLegacy() = %+v, %v", m, err)
	}
	if len(m.Imported) != 3 || m.ArchiveErr != nil {
		t.Fatalf("migration = %+v", m)
	}
	stamp := migrationTime.Format("20060102-150405")
	if want := filepath.Join(s.Dir, "ip_history.bak-"+stamp+".txt"); m.Backup != want {
		t.Errorf("backup = %q, want %q", m.Backup, want)
	}
	if want := filepath.Join(s.Dir, "ip_history."+stamp+".txt"); m.Archived != want {
		t.Errorf("archive = %q, want %q", m.Archived, want)
	}
	if !bytes.Equal(read(t, m.Backup), original) || !bytes.Equal(read(t, m.Archived), original) {
		t.Error("the backup or the archive does not hold the original bytes")
	}
	if _, err := os.Stat(filepath.Join(s.Dir, LegacyFile)); !os.IsNotExist(err) {
		t.Errorf("ip_history.txt is still there (%v)", err)
	}
	got, err := s.Load()
	if err != nil || len(got) != 3 {
		t.Fatalf("ip.dat after the migration = %+v, %v", got, err)
	}
	// Load sorts by usage, then name: look the profiles up by name.
	byName := map[string]model.Profile{}
	for _, p := range got {
		byName[p.Name] = p
	}
	if p := byName["北京-XX 办公"]; p.PrimaryGateway() != "192.168.1.1" || p.SecondaryDNS() != "8.8.8.8" || p.Usage != 1 {
		t.Errorf("北京-XX 办公 = %+v", p)
	}
	if _, ok := byName["上海-YY 测试"]; !ok {
		t.Errorf("上海-YY 测试 is missing: %+v", got)
	}
	if s.ProfileFileMissing() || s.LegacyExists() {
		t.Error("ProfileFileMissing/LegacyExists disagree with the files")
	}
}

// TestMigrateLegacyRefusesAnExistingProfileFile: with ip.dat there — even
// one holding no profile — nothing is imported, moved or written.
func TestMigrateLegacyRefusesAnExistingProfileFile(t *testing.T) {
	for _, content := range []string{externallyEditedFile, "\ufeff; 只有注释\n"} {
		s := New(t.TempDir())
		before := writeProfileFile(t, s, content)
		original := writeLegacy(t, s, legacySample)
		m, err := s.MigrateLegacy(migrationTime)
		if err == nil || !strings.Contains(err.Error(), "已存在") || len(m.Imported) != 0 {
			t.Errorf("content %q: MigrateLegacy() = %+v, %v, want a refusal", content, m, err)
		}
		if !bytes.Equal(read(t, filepath.Join(s.Dir, ProfileFile)), before) || !bytes.Equal(read(t, filepath.Join(s.Dir, LegacyFile)), original) {
			t.Error("the refusal touched a file")
		}
		if entries, _ := os.ReadDir(s.Dir); len(entries) != 2 {
			t.Errorf("the refusal created files: %v", entries)
		}
	}
}

// TestMigrateLegacyWithNothingToImport: an old file without a usable line is
// left alone, no backup or ip.dat appears, and it is not an error.
func TestMigrateLegacyWithNothingToImport(t *testing.T) {
	s := New(t.TempDir())
	// A header line with no address, a line of blanks and a note: nothing
	// with an address to import.
	original := writeLegacy(t, s, "地点,系统名,网卡,,掩码,网关,首选DNS,备用DNS\n,,,\n只是备注\n")
	m, err := s.MigrateLegacy(migrationTime)
	if err != nil || len(m.Imported) != 0 || m.Backup != "" || m.Archived != "" {
		t.Errorf("MigrateLegacy() = %+v, %v, want nothing done", m, err)
	}
	if !bytes.Equal(read(t, filepath.Join(s.Dir, LegacyFile)), original) || !s.ProfileFileMissing() {
		t.Error("the old file or ip.dat changed")
	}
	if entries, _ := os.ReadDir(s.Dir); len(entries) != 1 {
		t.Errorf("files after nothing to import: %v", entries)
	}
}

// TestMigrateLegacyBackupFailureMigratesNothing: when the copy cannot be
// written — every name it could take is taken by a directory — the old
// file stays, no ip.dat appears, and the error says the backup failed.
func TestMigrateLegacyBackupFailureMigratesNothing(t *testing.T) {
	s := New(t.TempDir())
	original := writeLegacy(t, s, legacySample)
	stamp := migrationTime.Format("20060102-150405")
	for n := 1; n <= freeNameTries; n++ {
		name := "ip_history.bak-" + stamp
		if n > 1 {
			name = fmt.Sprintf("%s-%d", name, n)
		}
		if err := os.Mkdir(filepath.Join(s.Dir, name+".txt"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	m, err := s.MigrateLegacy(migrationTime)
	if err == nil || !strings.Contains(err.Error(), "备份 ip_history.txt 失败，未迁移") || m.Backup != "" {
		t.Errorf("MigrateLegacy() = %+v, %v, want the backup failure reported", m, err)
	}
	if !bytes.Equal(read(t, filepath.Join(s.Dir, LegacyFile)), original) || !s.ProfileFileMissing() {
		t.Error("a failed backup still migrated something")
	}
}

// TestMigrateLegacyWriteFailureRemovesTheBackup: when ip.dat cannot be
// written (its temp file is blocked), the copy taken first is removed
// again, the old file stays and no ip.dat appears.
func TestMigrateLegacyWriteFailureRemovesTheBackup(t *testing.T) {
	s := New(t.TempDir())
	original := writeLegacy(t, s, legacySample)
	if err := os.Mkdir(filepath.Join(s.Dir, ProfileFile+".tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	m, err := s.MigrateLegacy(migrationTime)
	if err == nil || !strings.Contains(err.Error(), "写入 ip.dat 失败，未迁移") || m.Backup != "" {
		t.Errorf("MigrateLegacy() = %+v, %v, want the write failure reported", m, err)
	}
	if !bytes.Equal(read(t, filepath.Join(s.Dir, LegacyFile)), original) || !s.ProfileFileMissing() {
		t.Error("a failed write still migrated something")
	}
	for _, e := range dirEntries(t, s) {
		if strings.HasPrefix(e.Name(), "ip_history.bak-") || strings.HasPrefix(e.Name(), "ip_history.2") {
			t.Errorf("the backup was left behind after the failed write: %s", e.Name())
		}
	}
}

// TestMigrateLegacyArchiveFailureKeepsTheImport: when the old file cannot
// be renamed — here it is held open without share-delete, as another
// program might — the import stands (ip.dat holds the profiles, the backup
// is there), the old file stays where it was, and ArchiveErr says why.
// The next start finds ip.dat and does not import again.
func TestMigrateLegacyArchiveFailureKeepsTheImport(t *testing.T) {
	s := New(t.TempDir())
	original := writeLegacy(t, s, legacySample)
	held, err := os.Open(filepath.Join(s.Dir, LegacyFile))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()

	m, err := s.MigrateLegacy(migrationTime)
	if err != nil || len(m.Imported) != 3 || m.Archived != "" || m.ArchiveErr == nil {
		t.Fatalf("MigrateLegacy() = %+v, %v, want the import done and the rename failure reported", m, err)
	}
	if got, err := s.Load(); err != nil || len(got) != 3 {
		t.Errorf("ip.dat after the failed archive = %+v, %v", got, err)
	}
	if !bytes.Equal(read(t, filepath.Join(s.Dir, LegacyFile)), original) || !s.LegacyExists() {
		t.Error("the old file was moved or changed although the rename failed")
	}
	if !bytes.Equal(read(t, m.Backup), original) {
		t.Error("the backup is not the original")
	}
	// With ip.dat in place the next call refuses: no second import.
	if _, err := s.MigrateLegacy(migrationTime); err == nil {
		t.Error("a second MigrateLegacy ran with ip.dat present")
	}
}

// TestMigrateLegacyNeverOverwritesAnEarlierBackupOrArchive: files of the
// same second under the names the migration would take make it pick the
// next free name, and leave the earlier ones as they were.
func TestMigrateLegacyNeverOverwritesAnEarlierBackupOrArchive(t *testing.T) {
	s := New(t.TempDir())
	writeLegacy(t, s, legacySample)
	stamp := migrationTime.Format("20060102-150405")
	oldBackup := filepath.Join(s.Dir, "ip_history.bak-"+stamp+".txt")
	oldArchive := filepath.Join(s.Dir, "ip_history."+stamp+".txt")
	for path, content := range map[string]string{oldBackup: "earlier backup", oldArchive: "earlier archive"} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m, err := s.MigrateLegacy(migrationTime)
	if err != nil || m.ArchiveErr != nil {
		t.Fatalf("MigrateLegacy() = %+v, %v", m, err)
	}
	if want := filepath.Join(s.Dir, "ip_history.bak-"+stamp+"-2.txt"); m.Backup != want {
		t.Errorf("backup = %q, want %q", m.Backup, want)
	}
	if want := filepath.Join(s.Dir, "ip_history."+stamp+"-2.txt"); m.Archived != want {
		t.Errorf("archive = %q, want %q", m.Archived, want)
	}
	if string(read(t, oldBackup)) != "earlier backup" || string(read(t, oldArchive)) != "earlier archive" {
		t.Error("an earlier backup or archive was overwritten")
	}
}

// TestMigrateLegacyLeavesOutAGatewayThatIsNotAnAddress: the old file's
// gateway column is free text; one that is not an address is not imported
// — the file cannot keep it, and insisting on it would refuse the import.
func TestMigrateLegacyLeavesOutAGatewayThatIsNotAnAddress(t *testing.T) {
	s := New(t.TempDir())
	writeLegacy(t, s, "北京-XX,办公,以太网,192.168.1.10,255.255.255.0,网关未填,192.168.1.1,8.8.8.8\r\n")
	m, err := s.MigrateLegacy(migrationTime)
	if err != nil || len(m.Imported) != 1 || len(m.Imported[0].Gateways) != 0 || m.Imported[0].PrimaryDNS() != "192.168.1.1" {
		t.Fatalf("MigrateLegacy() = %+v, %v", m, err)
	}
	if got, err := s.Load(); err != nil || len(got) != 1 || len(got[0].Gateways) != 0 {
		t.Errorf("ip.dat = %+v, %v", got, err)
	}
}

// TestMigrateLegacyWithoutTheOldFile: a missing old file is an error, not a
// silent success.
func TestMigrateLegacyWithoutTheOldFile(t *testing.T) {
	s := New(t.TempDir())
	if _, err := s.MigrateLegacy(migrationTime); err == nil {
		t.Error("MigrateLegacy() without ip_history.txt succeeded")
	}
}

func dirEntries(t *testing.T, s *Store) []os.DirEntry {
	t.Helper()
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		t.Fatal(err)
	}
	return entries
}
