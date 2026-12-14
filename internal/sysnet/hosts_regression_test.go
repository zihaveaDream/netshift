package sysnet

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestHostsSaveRechecksTargetBeforePublish changes the target after the save
// froze it and wrote its temp file: the final pre-publish re-check must refuse
// the write, keep the external target and the draft, and clean the temp.
func TestHostsSaveRechecksTargetBeforePublish(t *testing.T) {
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
	external := "10.9.9.9 external.local # 发布前外部改写\r\n"
	origHook := hostsBeforePublishHook
	hostsBeforePublishHook = func(string) {
		if err := os.WriteFile(path, []byte(external), 0o644); err != nil {
			t.Errorf("rewrite target: %v", err)
		}
	}
	defer func() { hostsBeforePublishHook = origHook }()
	err = hf.Save()
	if !errors.Is(err, ErrHostsChanged) {
		t.Fatalf("Save with target changed before publish = %v, want ErrHostsChanged", err)
	}
	if got, _ := os.ReadFile(path); string(got) != external {
		t.Errorf("external target was overwritten: %q", got)
	}
	if len(hf.Entries) != 2 || !hf.Dirty() {
		t.Errorf("draft lost after pre-publish refusal: %+v", hf.Entries)
	}
	if temps := hostsTempFiles(t, dir); len(temps) != 0 {
		t.Errorf("pre-publish refusal left temp: %v", temps)
	}
}

// TestHostsRestoreFreezesTargetAndBackupFingerprints checks the confirmed
// restore: changing the current file or the selected backup after the
// fingerprint snapshot must refuse the restore and keep the current file.
func TestHostsRestoreFreezesTargetAndBackupFingerprints(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	raw0 := "127.0.0.1 localhost\r\n"
	if err := os.WriteFile(path, []byte(raw0), 0o644); err != nil {
		t.Fatal(err)
	}
	hf, _ := LoadHosts(path)
	if err := hf.Add("10.0.0.5", "api.local", ""); err != nil {
		t.Fatal(err)
	}
	if err := hf.Save(); err != nil {
		t.Fatal(err)
	}
	raw1, _ := os.ReadFile(path)
	backups, err := ListHostsBackups(path)
	if err != nil || len(backups) != 1 {
		t.Fatalf("backups = %+v, %v", backups, err)
	}
	backup := backups[0]
	targetFP, err := FingerprintHostsFile(path)
	if err != nil {
		t.Fatal(err)
	}
	backupFP, err := CheckHostsBackup(path, backup)
	if err != nil {
		t.Fatal(err)
	}

	// Target rewritten after confirmation snapshot: refuse, keep external.
	externalTarget := "10.2.2.2 changed.local # 确认后当前文件改写\r\n"
	if err := os.WriteFile(path, []byte(externalTarget), 0o644); err != nil {
		t.Fatal(err)
	}
	err = RestoreHostsBackupChecked(path, backup, targetFP, backupFP)
	if !errors.Is(err, ErrHostsChanged) {
		t.Fatalf("restore with changed target = %v, want ErrHostsChanged", err)
	}
	if got, _ := os.ReadFile(path); string(got) != externalTarget {
		t.Errorf("changed target was overwritten: %q", got)
	}
	if temps := hostsTempFiles(t, dir); len(temps) != 0 {
		t.Errorf("changed-target restore left temp: %v", temps)
	}

	// Restore the target baseline, then change only the selected backup after
	// confirmation: refuse, keep current target, clean temp.
	if err := os.WriteFile(path, raw1, 0o644); err != nil {
		t.Fatal(err)
	}
	changedBackup := []byte("127.0.0.1 localhost # 确认后备份被改写\r\n")
	if err := os.WriteFile(backup.Path, changedBackup, 0o644); err != nil {
		t.Fatal(err)
	}
	err = RestoreHostsBackupChecked(path, backup, targetFP, backupFP)
	if !errors.Is(err, ErrHostsBackupChanged) {
		t.Fatalf("restore with changed backup = %v, want ErrHostsBackupChanged", err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, raw1) {
		t.Errorf("current target changed on backup mismatch: %q", got)
	}
	if temps := hostsTempFiles(t, dir); len(temps) != 0 {
		t.Errorf("changed-backup restore left temp: %v", temps)
	}

	// Backup changed during a later restore, after the temp was written but
	// before publish: final re-check catches it and leaves the target whole.
	if err := os.WriteFile(backup.Path, []byte(raw0), 0o644); err != nil {
		t.Fatal(err)
	}
	backupFP, _ = CheckHostsBackup(path, backup)
	targetFP, _ = FingerprintHostsFile(path)
	origHook := hostsBeforePublishHook
	hostsBeforePublishHook = func(string) {
		if err := os.WriteFile(backup.Path, changedBackup, 0o644); err != nil {
			t.Errorf("rewrite backup: %v", err)
		}
	}
	defer func() { hostsBeforePublishHook = origHook }()
	err = RestoreHostsBackupChecked(path, backup, targetFP, backupFP)
	if !errors.Is(err, ErrHostsBackupChanged) {
		t.Fatalf("restore with backup changed before publish = %v, want ErrHostsBackupChanged", err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, raw1) {
		t.Errorf("target changed when backup changed before publish: %q", got)
	}
}

// TestHostsBackupMustBeRegularVersionFile rejects arbitrary paths, wrong
// versions and directories even when they contain valid-looking backups.
func TestHostsBackupMustBeRegularVersionFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	raw0 := "127.0.0.1 localhost\r\n"
	if err := os.WriteFile(path, []byte(raw0), 0o644); err != nil {
		t.Fatal(err)
	}
	hf, _ := LoadHosts(path)
	if err := hf.Add("10.0.0.5", "api.local", ""); err != nil {
		t.Fatal(err)
	}
	if err := hf.Save(); err != nil {
		t.Fatal(err)
	}
	raw1, _ := os.ReadFile(path)
	// A copy of a backup at another path is not the version file.
	evil := filepath.Join(dir, "evil.bak")
	if err := os.WriteFile(evil, []byte(raw0), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := CheckHostsBackup(path, HostsBackup{Version: 1, Path: evil}); err == nil {
		t.Error("arbitrary backup path accepted")
	}
	if err := RestoreHostsBackup(path, HostsBackup{Version: 1, Path: evil}); err == nil {
		t.Error("restore from arbitrary backup path accepted")
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, raw1) {
		t.Errorf("rejected restore changed target: %q", got)
	}
	// Wrong version for the legacy v1 filename is rejected.
	if _, err := CheckHostsBackup(path, HostsBackup{Version: 2, Path: path + ".netshift.bak"}); err == nil {
		t.Error("version/filename mismatch accepted")
	}
	// A directory at the next version name is not a regular backup.
	dirVersion := path + ".netshift.bak-2"
	if err := os.Mkdir(dirVersion, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := CheckHostsBackup(path, HostsBackup{Version: 2, Path: dirVersion}); err == nil {
		t.Error("directory backup accepted")
	}
	backups, err := ListHostsBackups(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range backups {
		if b.Version == 2 || !strings.HasPrefix(filepath.Base(b.Path), "hosts.netshift.bak") {
			t.Errorf("non-regular/non-version backup listed: %+v", b)
		}
	}
}

// TestHostsPostPublishVerifyFailureIsDistinct injects a read-back failure
// after publish: the target already holds the new bytes (the error must not
// claim it is untouched), the draft remains, and errors.Is distinguishes it.
func TestHostsPostPublishVerifyFailureIsDistinct(t *testing.T) {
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
	if err := hf.Add("10.0.0.5", "api.local", ""); err != nil {
		t.Fatal(err)
	}
	origRead := hostsReadAfterPublish
	hostsReadAfterPublish = func(string) ([]byte, error) {
		return nil, errors.New("模拟发布后回读失败")
	}
	defer func() { hostsReadAfterPublish = origRead }()
	err = hf.Save()
	if !errors.Is(err, ErrHostsPublishedVerify) {
		t.Fatalf("Save error = %v, want ErrHostsPublishedVerify", err)
	}
	if strings.Contains(err.Error(), "原文件未改动") || strings.Contains(err.Error(), "原文件与草稿已保留") {
		t.Errorf("post-publish error wrongly claims source untouched: %v", err)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "api.local") {
		t.Errorf("post-publish failure did not leave published bytes: %q", raw)
	}
	if len(hf.Entries) != 2 || !hf.Dirty() {
		t.Errorf("draft changed/lost on post-publish failure: %+v", hf.Entries)
	}
	// A second failure mode: read-back mismatch.
	hostsReadAfterPublish = func(string) ([]byte, error) { return []byte("wrong"), nil }
	if err := hf.Save(); !errors.Is(err, ErrHostsPublishedVerify) {
		// The first save left disk changed while baseline stayed old; it may
		// refuse as external change first, which is also a pre-publish error.
		if !errors.Is(err, ErrHostsChanged) {
			t.Errorf("second post-publish mismatch error = %v", err)
		}
	}
}

func TestHostsCloneIsDeepCopy(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	if err := os.WriteFile(path, []byte("127.0.0.1 localhost\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hf, err := LoadHosts(path)
	if err != nil {
		t.Fatal(err)
	}
	clone := hf.Clone()
	hf.Entries[0].IP = "10.0.0.9"
	hf.Entries[0].Comment = "draft"
	if clone.Entries[0].IP != "127.0.0.1" || clone.Entries[0].Comment != "" {
		t.Errorf("clone shares entry mutations: %+v", clone.Entries[0])
	}
	if clone.SameDraft(hf) {
		t.Error("SameDraft reported mutated drafts equal")
	}
	clone.Entries[0].Enabled = false
	if hf.Entries[0].Enabled != true {
		t.Error("clone mutation changed original enabled")
	}
}
