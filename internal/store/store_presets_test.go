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
	if len(m.Imported) != 3 || m.ArchiveErr != nil || m.Report.HasIssues() {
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

// TestMigrateLegacyWithAnEmptyFile: an old file with nothing but blank lines
// is left alone, nothing is written, and it is not an error or a report.
func TestMigrateLegacyWithAnEmptyFile(t *testing.T) {
	s := New(t.TempDir())
	original := writeLegacy(t, s, "\r\n \r\n\n")
	m, err := s.MigrateLegacy(migrationTime)
	if err != nil || len(m.Imported) != 0 || m.Backup != "" || m.Archived != "" || m.Report.HasIssues() || m.Report.Lines != 0 {
		t.Errorf("MigrateLegacy() = %+v, %v, want nothing done", m, err)
	}
	if !bytes.Equal(read(t, filepath.Join(s.Dir, LegacyFile)), original) || !s.ProfileFileMissing() {
		t.Error("the old file or ip.dat changed")
	}
	if entries := dirEntries(t, s); len(entries) != 1 {
		t.Errorf("files after an empty old file: %v", entries)
	}
}

// TestMigrateLegacyWithDataButNoValidRecord: an old file with lines but no
// line that yields a profile is kept as it is, nothing is written, and the
// report names every line and why it was skipped — not an error, since
// nothing failed, but not silent either.
func TestMigrateLegacyWithDataButNoValidRecord(t *testing.T) {
	s := New(t.TempDir())
	// A header line with no address, a line of blanks and a note.
	original := writeLegacy(t, s, "地点,系统名,网卡,,掩码,网关,首选DNS,备用DNS\n,,\n只是备注\n")
	m, err := s.MigrateLegacy(migrationTime)
	if err != nil || len(m.Imported) != 0 || m.Backup != "" || m.Archived != "" {
		t.Errorf("MigrateLegacy() = %+v, %v, want nothing written", m, err)
	}
	if want := "跳过 3 行（第 1 行：IP 为空、第 2 行：字段数 3 不是 7 或 8、第 3 行：字段数 1 不是 7 或 8）"; m.Report.Summary() != want {
		t.Errorf("report = %q, want %q", m.Report.Summary(), want)
	}
	if !bytes.Equal(read(t, filepath.Join(s.Dir, LegacyFile)), original) || !s.ProfileFileMissing() {
		t.Error("the old file or ip.dat changed")
	}
	if entries := dirEntries(t, s); len(entries) != 1 {
		t.Errorf("files after a file with no valid record: %v", entries)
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

// blockTempFile puts a directory with a file in it where Save writes its
// temporary file, so every Save fails, and returns the block's path.
func blockTempFile(t *testing.T, s *Store) string {
	t.Helper()
	block := filepath.Join(s.Dir, ProfileFile+".tmp")
	if err := os.Mkdir(block, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(block, "keep"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return block
}

// filesWithPrefix lists the names in the store's directory starting with
// prefix, files only.
func filesWithPrefix(t *testing.T, s *Store, prefix string) []string {
	t.Helper()
	var out []string
	for _, e := range dirEntries(t, s) {
		if !e.IsDir() && strings.HasPrefix(e.Name(), prefix) {
			out = append(out, e.Name())
		}
	}
	return out
}

// TestMigrateLegacyWriteFailureKeepsTheBackup: when ip.dat cannot be
// written, the copy taken before is the user's backup and stays, byte for
// byte, the old file is as it was, no ip.dat appears, and the error names
// the backup. Retries that fail the same way reuse that one backup instead
// of piling up copies; once the write can go through, the attempt completes
// on it.
func TestMigrateLegacyWriteFailureKeepsTheBackup(t *testing.T) {
	s := New(t.TempDir())
	original := writeLegacy(t, s, legacySample)
	block := blockTempFile(t, s)

	m, err := s.MigrateLegacy(migrationTime)
	if err == nil || !strings.Contains(err.Error(), "写入 ip.dat 失败，未迁移；原文件未改动，备份已保留为 ") {
		t.Fatalf("MigrateLegacy() = %+v, %v, want the write failure reported with the backup kept", m, err)
	}
	if m.Backup == "" || !strings.Contains(err.Error(), m.Backup) {
		t.Errorf("the error does not name the backup: %q (backup %q)", err, m.Backup)
	}
	if !bytes.Equal(read(t, m.Backup), original) {
		t.Error("the backup kept is not the original bytes")
	}
	if !bytes.Equal(read(t, filepath.Join(s.Dir, LegacyFile)), original) || !s.ProfileFileMissing() {
		t.Error("a failed write changed the old file or created ip.dat")
	}
	if got := filesWithPrefix(t, s, "ip_history.bak-"); len(got) != 1 {
		t.Fatalf("backups after the first failure: %v", got)
	}

	// Retries on an unchanged file fail the same way and reuse the backup.
	for i := 1; i <= 3; i++ {
		m2, err := s.MigrateLegacy(migrationTime.Add(time.Duration(i) * time.Second))
		if err == nil || m2.Backup != m.Backup {
			t.Errorf("retry %d: backup %q, err %v; want the failure again on the same backup", i, m2.Backup, err)
		}
	}
	if got := filesWithPrefix(t, s, "ip_history.bak-"); len(got) != 1 || !bytes.Equal(read(t, m.Backup), original) {
		t.Errorf("retries piled up backups or changed the one: %v", got)
	}
	if got := filesWithPrefix(t, s, "ip_history.2"); len(got) != 0 || !s.LegacyExists() {
		t.Errorf("a failed retry archived the old file: %v", got)
	}

	// The block gone, the next attempt completes on that backup.
	if err := os.RemoveAll(block); err != nil {
		t.Fatal(err)
	}
	later := migrationTime.Add(time.Minute)
	m3, err := s.MigrateLegacy(later)
	if err != nil || len(m3.Imported) != 3 || m3.Backup != m.Backup || m3.ArchiveErr != nil {
		t.Fatalf("MigrateLegacy() after the block = %+v, %v", m3, err)
	}
	if want := filepath.Join(s.Dir, "ip_history."+later.Format("20060102-150405")+".txt"); m3.Archived != want {
		t.Errorf("archive = %q, want %q", m3.Archived, want)
	}
	if loaded, err := s.Load(); err != nil || len(loaded) != 3 {
		t.Errorf("ip.dat = %+v, %v", loaded, err)
	}
	if s.LegacyExists() || len(filesWithPrefix(t, s, "ip_history.bak-")) != 1 || len(filesWithPrefix(t, s, "ip_history.2")) != 1 {
		t.Errorf("files after the completed migration: %v", dirEntries(t, s))
	}
}

// TestMigrateLegacyRetryWithAChangedFileGetsItsOwnBackup: a retry after the
// user edited the old file backs the edited text up separately; the backup
// of the earlier text stays.
func TestMigrateLegacyRetryWithAChangedFileGetsItsOwnBackup(t *testing.T) {
	s := New(t.TempDir())
	original := writeLegacy(t, s, legacySample)
	blockTempFile(t, s)
	first, err := s.MigrateLegacy(migrationTime)
	if err == nil || first.Backup == "" {
		t.Fatalf("first attempt = %+v, %v, want the write failure with a backup", first, err)
	}
	changed := []byte(strings.Replace(legacySample, "192.168.1.10", "192.168.1.11", 1))
	if err := os.WriteFile(filepath.Join(s.Dir, LegacyFile), changed, 0o644); err != nil {
		t.Fatal(err)
	}
	second, err := s.MigrateLegacy(migrationTime.Add(time.Second))
	if err == nil || second.Backup == "" || second.Backup == first.Backup {
		t.Fatalf("second attempt = %+v, %v, want the write failure with a backup of its own", second, err)
	}
	if !bytes.Equal(read(t, first.Backup), original) || !bytes.Equal(read(t, second.Backup), changed) {
		t.Error("the two backups do not hold the two versions of the old file")
	}
	if got := filesWithPrefix(t, s, "ip_history.bak-"); len(got) != 2 {
		t.Errorf("backups: %v", got)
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
// — the file cannot keep it — and the line is reported incomplete, not
// dropped.
func TestMigrateLegacyLeavesOutAGatewayThatIsNotAnAddress(t *testing.T) {
	s := New(t.TempDir())
	writeLegacy(t, s, "北京-XX,办公,以太网,192.168.1.10,255.255.255.0,gw-bad,192.168.1.1,8.8.8.8\r\n")
	m, err := s.MigrateLegacy(migrationTime)
	if err != nil || len(m.Imported) != 1 || len(m.Imported[0].Gateways) != 0 || m.Imported[0].PrimaryDNS() != "192.168.1.1" {
		t.Fatalf("MigrateLegacy() = %+v, %v", m, err)
	}
	if want := "1 条不完整（第 1 行：网关不是地址，未导入该网关）"; m.Report.Summary() != want {
		t.Errorf("report = %q, want %q", m.Report.Summary(), want)
	}
	if strings.Contains(m.Report.Summary(), "gw-bad") {
		t.Error("the report shows the line's content")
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

// TestParseLegacyReportsEveryLine: every line of the old file is accounted
// for — imported, skipped with the reason, or imported incomplete with what
// is wrong in it — and the reasons name the field, never the line's content.
// The 7-field and 8-field layouts and 未填写 read as before.
func TestParseLegacyReportsEveryLine(t *testing.T) {
	text := "北京-XX,办公,以太网,192.168.1.10,255.255.255.0,192.168.1.1,192.168.1.1,8.8.8.8\r\n" + // 1: complete
		"\r\n" + // 2: blank
		"旧格式,以太网,172.16.1.5,255.255.0.0,172.16.0.1,1.1.1.1,2.2.2.2\r\n" + // 3: complete, 7 fields
		"上海-YY,测试,以太网,,255.0.0.0,未填写,未填写,未填写\r\n" + // 4: skipped, no address
		"残缺,一行\r\n" + // 5: skipped, 2 fields
		"坏网关,甲,以太网,10.0.0.1,255.255.255.0,gw-bad,1.1.1.1,\r\n" + // 6: incomplete, gateway not an address; trailing comma
		"坏掩码,乙,以太网,10.0.0.2,255.0.255.0,10.0.0.254,,\r\n" + // 7: incomplete, mask not a mask
		"缺掩码,丙,以太网,10.0.0.3,未填写,10.0.0.254,,\r\n" + // 8: incomplete, mask blank
		"坏DNS,丁,以太网,10.0.0.4,255.255.255.0,10.0.0.254,dns-one,dns-two\r\n" + // 9: incomplete, both DNS wrong
		"坏IP,戊,以太网,自动获取,255.255.255.0,10.0.0.254,,\r\n" + // 10: incomplete, address not an address
		"多列,己,以太网,10.0.0.5,255.255.255.0,10.0.0.254,1.1.1.1,8.8.8.8,多余\r\n" // 11: incomplete, a field too many
	profiles, report := parseLegacy(text)
	if report.Lines != 10 || len(profiles) != 8 {
		t.Fatalf("lines %d, profiles %d, want 10 and 8: %+v", report.Lines, len(profiles), report)
	}
	wantSkipped := []LegacyIssue{{4, "IP 为空"}, {5, "字段数 2 不是 7 或 8"}}
	wantPartial := []LegacyIssue{
		{6, "网关不是地址，未导入该网关"},
		{7, "子网掩码不是合法掩码"},
		{8, "子网掩码未填写"},
		{9, "首选 DNS 不是地址，备用 DNS 不是地址"},
		{10, "IP 不是地址"},
		{11, "多出 1 个字段，已忽略"},
	}
	if fmt.Sprint(report.Skipped) != fmt.Sprint(wantSkipped) || fmt.Sprint(report.Partial) != fmt.Sprint(wantPartial) {
		t.Errorf("skipped = %v, want %v\nincomplete = %v, want %v", report.Skipped, wantSkipped, report.Partial, wantPartial)
	}
	// The complete lines are as before; the incomplete ones keep what the
	// file can hold, with the gateway that cannot be held left out.
	byName := map[string]model.Profile{}
	for _, p := range profiles {
		byName[p.Name] = p
	}
	if p := byName["北京-XX 办公"]; p.PrimaryGateway() != "192.168.1.1" || p.SecondaryDNS() != "8.8.8.8" || p.Computer != "办公" {
		t.Errorf("北京-XX 办公 = %+v", p)
	}
	if p := byName["旧格式"]; p.PrimaryGateway() != "172.16.0.1" || p.Computer != "" {
		t.Errorf("7-field line = %+v", p)
	}
	if p := byName["坏网关 甲"]; len(p.Gateways) != 0 || p.PrimaryDNS() != "1.1.1.1" || p.Location != "坏网关" {
		t.Errorf("坏网关 = %+v, want no gateway and the DNS kept", p)
	}
	if p := byName["坏掩码 乙"]; p.PrimaryMask() != "255.0.255.0" {
		t.Errorf("坏掩码 = %+v, want the mask text kept for the user to fix", p)
	}
	if p := byName["缺掩码 丙"]; len(p.Masks) != 1 || p.PrimaryMask() != "" {
		t.Errorf("缺掩码 = %+v", p)
	}
	if p := byName["坏DNS 丁"]; strings.Join(p.DNS, ",") != "dns-one,dns-two" {
		t.Errorf("坏DNS = %+v, want the servers kept as text", p)
	}
	if p := byName["坏IP 戊"]; p.PrimaryIP() != "自动获取" {
		t.Errorf("坏IP = %+v, want the address kept as text", p)
	}
	if p := byName["多列 己"]; p.PrimaryDNS() != "1.1.1.1" || p.SecondaryDNS() != "8.8.8.8" || len(p.DNS) != 2 {
		t.Errorf("多列 = %+v, want the ninth field ignored", p)
	}
	// The summary counts and names the first lines of each list, and shows
	// none of the lines' values.
	want := "跳过 2 行（第 4 行：IP 为空、第 5 行：字段数 2 不是 7 或 8）；6 条不完整（第 6 行：网关不是地址，未导入该网关、第 7 行：子网掩码不是合法掩码、第 8 行：子网掩码未填写 等 6 行）"
	if got := report.Summary(); got != want {
		t.Errorf("Summary() = %q, want %q", got, want)
	}
	for _, raw := range []string{"gw-bad", "dns-one", "dns-two", "自动获取", "多余", "255.0.255.0", "坏网关", "残缺"} {
		if strings.Contains(report.Summary(), raw) {
			t.Errorf("the summary shows %q from the file", raw)
		}
	}
	if !report.HasIssues() {
		t.Error("HasIssues() = false with skipped and incomplete lines")
	}
	// A clean file reports nothing.
	if _, clean := parseLegacy(legacySample); clean.HasIssues() || clean.Lines != 3 || clean.Summary() != "" {
		t.Errorf("clean file report = %+v", clean)
	}
}

// TestMigrateLegacyWithIssuesImportsReportsAndStillGuards: a file with
// skipped and incomplete lines is imported (the complete and the incomplete
// profiles), backed up and archived as usual, and the migration result
// carries the report so the UI can show it.
func TestMigrateLegacyWithIssuesImportsReportsAndStillGuards(t *testing.T) {
	s := New(t.TempDir())
	original := writeLegacy(t, s, "北京-XX,办公,以太网,192.168.1.10,255.255.255.0,192.168.1.1,192.168.1.1,8.8.8.8\r\n"+
		"坏网关,甲,以太网,10.0.0.1,255.255.255.0,gw-bad,1.1.1.1,\r\n"+
		"没有地址,乙,以太网,,255.255.255.0,,,\r\n")
	m, err := s.MigrateLegacy(migrationTime)
	if err != nil || len(m.Imported) != 2 || m.ArchiveErr != nil || m.Backup == "" || m.Archived == "" {
		t.Fatalf("MigrateLegacy() = %+v, %v", m, err)
	}
	if want := "跳过 1 行（第 3 行：IP 为空）；1 条不完整（第 2 行：网关不是地址，未导入该网关）"; m.Report.Summary() != want {
		t.Errorf("report = %q, want %q", m.Report.Summary(), want)
	}
	if !bytes.Equal(read(t, m.Backup), original) || !bytes.Equal(read(t, m.Archived), original) || s.LegacyExists() {
		t.Error("the backup or the archive is not the original, or the old file is still there")
	}
	if loaded, err := s.Load(); err != nil || len(loaded) != 2 {
		t.Errorf("ip.dat = %+v, %v", loaded, err)
	}
}

// TestSaveUsesExclusiveTempFile: a file or directory already under the temp
// name is someone else's — Save fails without writing through it or removing
// it, and ip.dat stays as it was; once it is gone, saving works.
func TestSaveUsesExclusiveTempFile(t *testing.T) {
	s := New(t.TempDir())
	original := writeProfileFile(t, s, externallyEditedFile)
	other := filepath.Join(s.Dir, ProfileFile+".tmp")
	if err := os.WriteFile(other, []byte("another process's temporary file"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := s.Save([]model.Profile{testProfile("新方案")})
	if err == nil || !strings.Contains(err.Error(), "ip.dat.tmp 已存在，未保存") {
		t.Fatalf("Save() over a foreign temp file = %v, want a refusal naming it", err)
	}
	if got := read(t, other); string(got) != "another process's temporary file" {
		t.Errorf("the foreign temp file was written through or removed: %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(s.Dir, ProfileFile)); !bytes.Equal(got, original) {
		t.Error("ip.dat changed although Save refused")
	}

	// An empty directory under that name is not removed either.
	s2 := New(t.TempDir())
	block := filepath.Join(s2.Dir, ProfileFile+".tmp")
	if err := os.Mkdir(block, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s2.Save([]model.Profile{testProfile("新方案")}); err == nil {
		t.Fatal("Save() succeeded over a foreign temp directory")
	}
	if st, err := os.Stat(block); err != nil || !st.IsDir() {
		t.Errorf("the foreign temp directory was removed (%v)", err)
	}
	if !s2.ProfileFileMissing() {
		t.Error("a refused Save created ip.dat")
	}

	// Gone, the next Save goes through and leaves no temp file behind.
	if err := os.Remove(block); err != nil {
		t.Fatal(err)
	}
	if err := s2.Save([]model.Profile{testProfile("新方案")}); err != nil {
		t.Fatalf("Save() after the block = %v", err)
	}
	if _, err := os.Stat(block); !os.IsNotExist(err) {
		t.Errorf("a temp file was left behind (%v)", err)
	}
	if loaded, err := s2.Load(); err != nil || len(loaded) != 1 || loaded[0].Name != "新方案" {
		t.Errorf("ip.dat = %+v, %v", loaded, err)
	}
}

// TestRenameNoReplace: the move the archive step uses refuses to land on an
// existing file, which os.Rename on Windows would replace.
func TestRenameNoReplace(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.txt")
	dst := filepath.Join(dir, "dst.txt")
	if err := os.WriteFile(src, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("earlier"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := renameNoReplace(src, dst); err == nil {
		t.Fatal("renameNoReplace replaced an existing file")
	}
	if got := read(t, dst); string(got) != "earlier" {
		t.Errorf("the existing file was replaced: %q", got)
	}
	if got := read(t, src); string(got) != "new" {
		t.Errorf("the source was moved or changed: %q", got)
	}
	if err := os.Remove(dst); err != nil {
		t.Fatal(err)
	}
	if err := renameNoReplace(src, dst); err != nil {
		t.Fatalf("renameNoReplace onto a free name = %v", err)
	}
	if got := read(t, dst); string(got) != "new" {
		t.Errorf("dst = %q after the move", got)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Errorf("the source is still there after the move (%v)", err)
	}
}
