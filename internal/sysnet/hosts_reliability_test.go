package sysnet

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestHostsPreservesUneditedLinesCommentsMultiDomainNewlinesAndEncoding(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	// Mixed LF and CRLF endings, prose comments, blank lines, an unusual
	// unedited multi-domain row and Chinese comments.
	raw := "# 顶部注释\n" +
		"  127.0.0.1   localhost  # 本机\r\n" +
		"10.0.0.5 api.local www.api.local # 项目：社保\r\n" +
		"# 10.0.0.6 portal.local # 内网门户\r\n" +
		"\r\n" +
		"10.0.0.7 old.local # 旧系统\r\n"
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	hf, err := LoadHosts(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(hf.Entries) != 4 {
		t.Fatalf("entries = %d, want 4: %+v", len(hf.Entries), hf.Entries)
	}
	if hf.Dirty() {
		t.Fatalf("freshly loaded hosts is dirty: %+v", hf.Diff())
	}
	// Edit only the last mapping; all other rows stay untouched.
	hf.Entries[3].Enabled = false
	if err := hf.Save(); err != nil {
		t.Fatalf("save: %v", err)
	}
	out, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.Valid(out) {
		t.Fatalf("UTF-8 hosts became invalid UTF-8")
	}
	// Unedited original lines keep their exact bytes and endings.
	for _, want := range []string{
		"# 顶部注释\n",
		"  127.0.0.1   localhost  # 本机\r\n",
		"10.0.0.5 api.local www.api.local # 项目：社保\r\n",
		"# 10.0.0.6 portal.local # 内网门户\r\n",
		"\r\n",
	} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("unedited raw line/ending changed: missing %q in %q", want, out)
		}
	}
	if bytes.Contains(out, []byte("# 顶部注释\r\n")) {
		t.Error("LF ending of an unedited line was converted to CRLF")
	}
	if !bytes.Contains(out, []byte("# 10.0.0.7\told.local # 旧系统")) {
		t.Errorf("edited line lost its comment or was not formatted: %q", out)
	}
	// The first-save backup is the exact original bytes.
	bak, err := os.ReadFile(path + ".netshift.bak")
	if err != nil {
		t.Fatalf("first backup: %v", err)
	}
	if !bytes.Equal(bak, []byte(raw)) {
		t.Errorf("backup bytes differ from original")
	}
	if hf.Dirty() {
		t.Errorf("saved hosts still reports diff: %+v", hf.Diff())
	}
	// Reloading sees the saved state and decodes all comments.
	reloaded, err := LoadHosts(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.Entries) != 4 || reloaded.Entries[3].Enabled || reloaded.Entries[3].Comment != "旧系统" {
		t.Errorf("reloaded entries = %+v", reloaded.Entries)
	}
}

func TestHostsPreservesUTF16LEEncodingOnSave(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	text := "127.0.0.1 localhost\r\n10.0.0.5 api.local # 中文备注\r\n"
	raw := append([]byte{0xFF, 0xFE}, utf16LE(text)...)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	hf, err := LoadHosts(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(hf.Entries) != 2 || hf.Entries[1].Comment != "中文备注" {
		t.Fatalf("entries = %+v", hf.Entries)
	}
	hf.Entries[1].Enabled = false
	if err := hf.Save(); err != nil {
		t.Fatal(err)
	}
	out, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) < 2 || out[0] != 0xFF || out[1] != 0xFE {
		t.Fatalf("UTF-16LE BOM not preserved: % x", out[:minIntTest(4, len(out))])
	}
	reloaded, err := LoadHosts(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.Entries) != 2 || reloaded.Entries[1].Enabled || reloaded.Entries[1].Comment != "中文备注" {
		t.Errorf("reloaded UTF-16 entries = %+v", reloaded.Entries)
	}
	bak, err := os.ReadFile(path + ".netshift.bak")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bak, raw) {
		t.Error("UTF-16 backup is not the exact original bytes")
	}
}

func minIntTest(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func TestHostsDiffGroupsAndDuplicateDomains(t *testing.T) {
	sample := "# prose\n" +
		"127.0.0.1 localhost # 项目：系统\n" +
		"10.0.0.5 api.local www.api.local # 项目：社保\n" +
		"10.0.0.6 portal.local # [内网] 门户\n" +
		"# 10.0.0.7 api.local # 项目：社保\n"
	hf := ParseHosts("hosts", sample)
	if len(hf.Entries) != 4 {
		t.Fatalf("entries = %d: %+v", len(hf.Entries), hf.Entries)
	}
	if got := ProjectOf(hf.Entries[1]); got != "社保" {
		t.Errorf("explicit project = %q, want 社保", got)
	}
	if got := ProjectOf(hf.Entries[2]); got != "内网" {
		t.Errorf("bracket project = %q, want 内网", got)
	}
	groups := hf.Groups()
	if len(groups) != 3 || groups[1].Project != "社保" || groups[1].Count != 2 || groups[1].Enabled != 1 {
		t.Errorf("groups = %+v", groups)
	}
	if hf.Dirty() || len(hf.Diff()) != 0 {
		t.Errorf("fresh parse should have no diff: %+v", hf.Diff())
	}
	dups := hf.Duplicates()
	if len(dups) != 1 || dups[0].Domain != "api.local" || len(dups[0].Indices) != 2 || dups[0].Enabled != 1 {
		t.Errorf("duplicates = %+v", dups)
	}
	// A multi-domain line contributes each domain independently.
	hf2 := ParseHosts("hosts", "10.0.0.1 a.local b.local # P\n10.0.0.2 b.local # P\n")
	dups = hf2.Duplicates()
	if len(dups) != 1 || dups[0].Domain != "b.local" {
		t.Errorf("multi-domain duplicate = %+v", dups)
	}
	// Group disable/enable changes only that project's entries and previews diff.
	hf = ParseHosts("hosts", sample)
	if n := hf.SetGroupEnabled("社保", false); n != 1 {
		t.Fatalf("SetGroupEnabled changed %d, want 1 (one already disabled)", n)
	}
	groups = hf.Groups()
	if groups[1].Project != "社保" || groups[1].Enabled != 0 || groups[1].Count != 2 {
		t.Errorf("groups after disable = %+v", groups)
	}
	diffs := hf.Diff()
	if len(diffs) != 1 || diffs[0].Kind != DiffDisabled || !strings.Contains(diffs[0].Before, "10.0.0.5") {
		t.Errorf("diff after group disable = %+v", diffs)
	}
	if n := hf.SetGroupEnabled("社保", true); n != 2 {
		t.Errorf("SetGroupEnabled enable changed %d, want 2", n)
	}
	diffs = hf.Diff()
	if len(diffs) != 1 || diffs[0].Kind != DiffEnabled || !strings.Contains(diffs[0].After, "10.0.0.7") {
		t.Errorf("diff after enabling group = %+v", diffs)
	}
}

func TestHostsSaveRefusesExternalChangeAndKeepsDraft(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	original := "127.0.0.1 localhost # 本机\r\n"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	hf, err := LoadHosts(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := hf.Add("10.0.0.5", "api.local", "项目：社保"); err != nil {
		t.Fatal(err)
	}
	external := "10.9.9.9 external.local # 外部改写\r\n"
	if err := os.WriteFile(path, []byte(external), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := hf.CheckExternal(); !errors.Is(err, ErrHostsChanged) {
		t.Fatalf("CheckExternal = %v, want ErrHostsChanged", err)
	}
	if err := hf.Save(); !errors.Is(err, ErrHostsChanged) {
		t.Fatalf("Save = %v, want ErrHostsChanged", err)
	}
	if got, _ := os.ReadFile(path); string(got) != external {
		t.Errorf("external change was overwritten: %q", got)
	}
	if len(hf.Entries) != 2 || hf.Entries[1].Host != "api.local" {
		t.Errorf("draft was lost: %+v", hf.Entries)
	}
	if !hf.Dirty() {
		t.Error("draft lost its dirty state after refused save")
	}
	if _, err := os.Stat(path + ".netshift.bak"); !os.IsNotExist(err) {
		t.Errorf("refused save created a backup before checking external change: %v", err)
	}
	if temps := hostsTempFiles(t, dir); len(temps) != 0 {
		t.Errorf("refused save left temp files: %v", temps)
	}
}

func TestHostsBackupFailureKeepsSourceAndDraft(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	original := "127.0.0.1 localhost\r\n"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	hf, err := LoadHosts(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := hf.Add("10.0.0.5", "api.local", "项目：社保"); err != nil {
		t.Fatal(err)
	}
	// Make the first backup path impossible to create exclusively: a
	// directory sits where version 1 must be written.
	if err := os.Mkdir(path+".netshift.bak", 0o755); err != nil {
		t.Fatal(err)
	}
	err = hf.Save()
	if err == nil || !strings.Contains(err.Error(), "备份失败") {
		t.Fatalf("Save with blocked backup = %v, want backup failure", err)
	}
	if got, _ := os.ReadFile(path); string(got) != original {
		t.Errorf("source changed despite backup failure: %q", got)
	}
	if len(hf.Entries) != 2 || !hf.Dirty() {
		t.Errorf("draft changed/lost after backup failure: %+v", hf.Entries)
	}
	if temps := hostsTempFiles(t, dir); len(temps) != 0 {
		t.Errorf("backup failure left temp files: %v", temps)
	}
}

func hostsTempFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".netshift-hosts-") {
			out = append(out, e.Name())
		}
	}
	return out
}

func TestHostsVersionedBackupsAndRestore(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	raw0 := "127.0.0.1 localhost\r\n"
	if err := os.WriteFile(path, []byte(raw0), 0o644); err != nil {
		t.Fatal(err)
	}
	hf, err := LoadHosts(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := hf.Add("10.0.0.5", "api.local", "项目：社保"); err != nil {
		t.Fatal(err)
	}
	if err := hf.Save(); err != nil {
		t.Fatal(err)
	}
	raw1, _ := os.ReadFile(path)
	hf, _ = LoadHosts(path)
	if err := hf.Add("10.0.0.6", "portal.local", "项目：内网"); err != nil {
		t.Fatal(err)
	}
	if err := hf.Save(); err != nil {
		t.Fatal(err)
	}
	raw2, _ := os.ReadFile(path)
	if bytes.Equal([]byte(raw0), raw1) || bytes.Equal(raw1, raw2) {
		t.Fatal("fixture saves did not change content")
	}
	backups, err := ListHostsBackups(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 2 || backups[0].Version != 2 || backups[1].Version != 1 || !backups[1].Legacy {
		t.Fatalf("backups = %+v", backups)
	}
	if got, _ := os.ReadFile(backups[1].Path); !bytes.Equal(got, []byte(raw0)) {
		t.Errorf("v1 backup = %q, want original", got)
	}
	if got, _ := os.ReadFile(backups[0].Path); !bytes.Equal(got, raw1) {
		t.Errorf("v2 backup = %q, want first saved content", got)
	}
	// Restore v1: current file becomes raw0, and the pre-restore current
	// content raw2 is backed up as v3. Older backups stay intact.
	if err := RestoreHostsBackup(path, backups[1]); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, []byte(raw0)) {
		t.Errorf("restored content = %q, want original", got)
	}
	after, err := ListHostsBackups(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 3 || after[0].Version != 3 {
		t.Fatalf("backups after restore = %+v", after)
	}
	if got, _ := os.ReadFile(after[0].Path); !bytes.Equal(got, raw2) {
		t.Errorf("pre-restore backup = %q, want current raw2", got)
	}
	for _, b := range backups {
		if _, err := os.Stat(b.Path); err != nil {
			t.Errorf("old backup %s disappeared: %v", b.Path, err)
		}
	}
	// Missing backup fails without changing the current file.
	missing := HostsBackup{Version: 99, Path: filepath.Join(dir, "missing.bak")}
	if err := RestoreHostsBackup(path, missing); err == nil {
		t.Fatal("restoring a missing backup succeeded")
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, []byte(raw0)) {
		t.Errorf("failed restore changed current file: %q", got)
	}
	if temps := hostsTempFiles(t, dir); len(temps) != 0 {
		t.Errorf("restore left temp files: %v", temps)
	}
}

func TestHostsSaveValidatesAndPreservesPermissions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	original := "127.0.0.1 localhost\r\n"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	beforeMode := os.FileMode(0)
	if st, err := os.Stat(path); err == nil {
		beforeMode = st.Mode().Perm()
	}
	hf, err := LoadHosts(path)
	if err != nil {
		t.Fatal(err)
	}
	// Invalid inline edit: fails before touching the source or temp.
	hf.Entries[0].IP = "not-an-ip"
	if err := hf.Save(); err == nil {
		t.Fatal("invalid IP saved")
	}
	if got, _ := os.ReadFile(path); string(got) != original {
		t.Errorf("validation failure changed source: %q", got)
	}
	if temps := hostsTempFiles(t, dir); len(temps) != 0 {
		t.Errorf("validation failure left temp: %v", temps)
	}
	if _, err := os.Stat(path + ".netshift.bak"); !os.IsNotExist(err) {
		t.Errorf("validation failure created backup: %v", err)
	}
	// Fix and save; permissions match the pre-save file and readback passes.
	hf.Entries[0].IP = "127.0.0.1"
	if err := hf.Save(); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(path); err != nil {
		t.Fatal(err)
	} else if st.Mode().Perm() != beforeMode {
		t.Errorf("permissions changed: %o, want %o", st.Mode().Perm(), beforeMode)
	}
	if _, err := LoadHosts(path); err != nil {
		t.Errorf("readback failed: %v", err)
	}
	if temps := hostsTempFiles(t, dir); len(temps) != 0 {
		t.Errorf("save left temp: %v", temps)
	}
}
