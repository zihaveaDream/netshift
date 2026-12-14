package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"netshift/internal/sysnet"
)

func setupHostsSavedApp(t *testing.T) (*App, string, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	raw0 := "127.0.0.1 localhost # 本机\r\n"
	writeHostsSample(t, path, raw0)
	useHostsBoundaries(t, path)
	_ = dir
	app := newHostsUIApp()
	if _, ok := app.loadHostsOnly(false); !ok {
		t.Fatal("load failed")
	}
	if err := app.SysNet.Hosts.Add("10.0.0.5", "api.local", "项目：社保"); err != nil {
		t.Fatal(err)
	}
	app.saveHosts()
	if _, err := os.Stat(path + ".netshift.bak"); err != nil {
		t.Fatalf("precondition backup v1: %v", err)
	}
	return app, path, raw0
}

func selectHostsBackupVersion(t *testing.T, app *App, version int) sysnet.HostsBackup {
	t.Helper()
	for _, b := range app.SysNet.HostsBackups {
		if b.Version == version {
			app.SysNet.HostsBackupChoice = hostsBackupLabel(b)
			return b
		}
	}
	t.Fatalf("backup v%d not found in %+v", version, app.SysNet.HostsBackups)
	return sysnet.HostsBackup{}
}

// TestHostsRestoreConfirmFreezesTargetAndBackupFingerprints checks the
// confirmation-time fingerprints: rewriting the current file or the selected
// backup while the dialog is open makes confirm refuse and preserve the
// current file and the UI draft; a foreign/non-version backup path is
// rejected before opening confirmation.
func TestHostsRestoreConfirmFreezesTargetAndBackupFingerprints(t *testing.T) {
	app, path, raw0 := setupHostsSavedApp(t)
	raw1, _ := os.ReadFile(path)
	backup := selectHostsBackupVersion(t, app, 1)

	// A backup path that is not the regular version file is refused at request.
	evil := filepath.Join(filepath.Dir(path), "foreign-copy.bak")
	if err := os.WriteFile(evil, []byte(raw0), 0o644); err != nil {
		t.Fatal(err)
	}
	app.SysNet.HostsBackups = append([]sysnet.HostsBackup{{Version: 1, Path: evil, Legacy: true}}, app.SysNet.HostsBackups...)
	app.SysNet.HostsBackupChoice = hostsBackupLabel(sysnet.HostsBackup{Version: 1, Path: evil})
	app.requestRestoreSelectedHostsBackup()
	if app.SysNet.HostsRestoreConfirm {
		t.Error("foreign backup path opened restore confirmation")
	}
	if !strings.HasPrefix(app.statusText(), "✗") || !strings.Contains(app.statusText(), "常规版本") {
		t.Errorf("foreign backup status = %q", app.statusText())
	}
	app.refreshHostsBackups(path)

	// Freeze fingerprints, then rewrite current file while dialog is open.
	selectHostsBackupVersion(t, app, 1)
	app.requestRestoreSelectedHostsBackup()
	if !app.SysNet.HostsRestoreConfirm || app.SysNet.HostsPendingRestore.Version != 1 {
		t.Fatal("restore confirmation not opened")
	}
	if !app.SysNet.HostsPendingRestoreTarget.Exists || !app.SysNet.HostsPendingRestoreTarget.Regular ||
		!app.SysNet.HostsPendingRestoreBackup.Exists || !app.SysNet.HostsPendingRestoreBackup.Regular {
		t.Fatalf("restore fingerprints not frozen: target=%+v backup=%+v", app.SysNet.HostsPendingRestoreTarget, app.SysNet.HostsPendingRestoreBackup)
	}
	tampered := "10.9.9.9 tampered.local # 确认后改写当前文件\r\n"
	if err := os.WriteFile(path, []byte(tampered), 0o644); err != nil {
		t.Fatal(err)
	}
	draftBefore := app.SysNet.Hosts.Render()
	app.restoreHostsBackup(backup)
	if !strings.HasPrefix(app.statusText(), "✗") || !strings.Contains(app.statusText(), "发生变化") || !strings.Contains(app.statusText(), "当前文件未改动") {
		t.Errorf("changed-target confirm status = %q", app.statusText())
	}
	if got, _ := os.ReadFile(path); string(got) != tampered {
		t.Errorf("changed target overwritten: %q", got)
	}
	if app.SysNet.Hosts.Render() != draftBefore {
		t.Error("changed-target refusal lost UI draft")
	}
	if app.SysNet.HostsRestoreConfirm {
		t.Error("restore confirmation left open after refusal")
	}
	if temps := hostsTemps(t, filepath.Dir(path)); len(temps) != 0 {
		t.Errorf("changed-target restore left temp: %v", temps)
	}

	// Restore target baseline, then rewrite the selected backup while dialog
	// is open: confirm refuses, target stays raw1, draft kept.
	if err := os.WriteFile(path, raw1, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := app.loadHostsOnly(true); !ok {
		t.Fatal("reload baseline failed")
	}
	if err := app.SysNet.Hosts.Add("10.0.0.7", "draft.local", ""); err != nil {
		t.Fatal(err)
	}
	draftBefore = app.SysNet.Hosts.Render()
	selectHostsBackupVersion(t, app, 1)
	app.requestRestoreSelectedHostsBackup()
	if !app.SysNet.HostsRestoreConfirm {
		t.Fatal("second restore confirmation not opened")
	}
	if err := os.WriteFile(backup.Path, []byte("tampered backup\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.restoreHostsBackup(backup)
	if !strings.HasPrefix(app.statusText(), "✗") || !strings.Contains(app.statusText(), "发生变化") || !strings.Contains(app.statusText(), "当前文件未改动") {
		t.Errorf("changed-backup confirm status = %q", app.statusText())
	}
	if got, _ := os.ReadFile(path); string(got) != string(raw1) {
		t.Errorf("target changed when backup mismatched: %q", got)
	}
	if app.SysNet.Hosts.Render() != draftBefore {
		t.Error("changed-backup refusal lost UI draft")
	}
	if temps := hostsTemps(t, filepath.Dir(path)); len(temps) != 0 {
		t.Errorf("changed-backup restore left temp: %v", temps)
	}
}

// TestHostsRestoreFlushIsIndependent checks a successful restore reports its
// DNS cache refresh result independently, and a post-publish verification
// failure is reported as published (never as an untouched current file).
func TestHostsRestoreFlushIsIndependent(t *testing.T) {
	app, path, raw0 := setupHostsSavedApp(t)
	calls, flushErr := useHostsBoundariesOn(t, path)
	_ = calls
	backup := selectHostsBackupVersion(t, app, 1)
	app.requestRestoreSelectedHostsBackup()
	*flushErr = errors.New("恢复后缓存刷新失败")
	app.restoreHostsBackup(backup)
	if got, _ := os.ReadFile(path); string(got) != raw0 {
		t.Errorf("restore did not write original bytes: %q", got)
	}
	if !strings.HasPrefix(app.statusText(), "⚠") || !strings.Contains(app.statusText(), "hosts 备份已恢复") || !strings.Contains(app.statusText(), "刷新 DNS 缓存失败") {
		t.Errorf("restore flush failure status = %q", app.statusText())
	}
	if !strings.Contains(app.SysNet.HostsFlushErr, "恢复后缓存刷新失败") {
		t.Errorf("restore flush error state = %q", app.SysNet.HostsFlushErr)
	}
	if app.SysNet.Hosts.Dirty() || len(app.SysNet.Hosts.Entries) != 1 {
		t.Errorf("restored UI draft = %+v", app.SysNet.Hosts.Entries)
	}
	// A post-publish read-back failure is distinct: the disk was replaced, so
	// the status must not claim the current file is unchanged.
	app.requestRestoreSelectedHostsBackup()
	origRestore := hostsRestoreFunc
	hostsRestoreFunc = func(string, sysnet.HostsBackup, sysnet.HostsFingerprint, sysnet.HostsFingerprint) error {
		return fmt.Errorf("%w：模拟恢复发布后回读失败", sysnet.ErrHostsPublishedVerify)
	}
	defer func() { hostsRestoreFunc = origRestore }()
	app.restoreHostsBackup(app.SysNet.HostsPendingRestore)
	if !strings.HasPrefix(app.statusText(), "✗") || !strings.Contains(app.statusText(), "已发布") || !strings.Contains(app.statusText(), "回读校验失败") {
		t.Errorf("restore post-publish status = %q", app.statusText())
	}
	if strings.Contains(app.statusText(), "当前文件未改动") {
		t.Errorf("restore post-publish failure falsely claims current file unchanged: %q", app.statusText())
	}
	if !strings.Contains(app.statusText(), "草稿保留") {
		t.Errorf("restore post-publish failure did not mention kept draft: %q", app.statusText())
	}
}

// useHostsBoundariesOn replaces the flush boundary for an already-created app
// and returns shared call/error pointers.
func useHostsBoundariesOn(t *testing.T, path string) (*int, *error) {
	t.Helper()
	origFlush := hostsFlushDNS
	calls := 0
	var flushErr error
	hostsFlushDNS = func() (string, error) {
		calls++
		return "", flushErr
	}
	t.Cleanup(func() { hostsFlushDNS = origFlush })
	return &calls, &flushErr
}

// TestHostsSaveUsesDeepCloneAndKeepsLateNewDraft simulates a UI edit made
// while the background save of the frozen clone is running: the disk gets the
// submitted snapshot, the newer draft stays in the UI (late callback does not
// overwrite it), and its external-change baseline advances so a later save
// commits the new edit.
func TestHostsSaveUsesDeepCloneAndKeepsLateNewDraft(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	writeHostsSample(t, path, "127.0.0.1 localhost\r\n")
	calls, _ := useHostsBoundaries(t, path)
	app := newHostsUIApp()
	if _, ok := app.loadHostsOnly(false); !ok {
		t.Fatal("load failed")
	}
	if err := app.SysNet.Hosts.Add("10.0.0.5", "api.local", ""); err != nil {
		t.Fatal(err)
	}
	origSave := hostsSaveFunc
	hostsSaveFunc = func(clone *sysnet.HostFile) error {
		if clone == app.SysNet.Hosts {
			t.Error("background save received the live UI pointer instead of a deep clone")
		}
		if len(clone.Entries) != 2 {
			t.Errorf("clone snapshot entries = %d, want 2", len(clone.Entries))
		}
		// Simulate an edit that arrives on the UI draft while the background
		// save is still running.
		if err := app.SysNet.Hosts.Add("10.0.0.9", "late.local", "项目：迟到"); err != nil {
			t.Errorf("late edit: %v", err)
		}
		app.SysNet.Hosts.Entries[1].Comment = "编辑中"
		return origSave(clone)
	}
	app.saveHosts()
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "api.local") || strings.Contains(string(raw), "late.local") {
		t.Errorf("disk should hold the submitted snapshot without the late edit: %q", raw)
	}
	if len(app.SysNet.Hosts.Entries) != 3 || app.SysNet.Hosts.Entries[2].Host != "late.local" || app.SysNet.Hosts.Entries[1].Comment != "编辑中" {
		t.Errorf("late callback lost the newer draft: %+v", app.SysNet.Hosts.Entries)
	}
	if !strings.Contains(app.SysNet.HostsNotice, "保存期间检测到新的草稿修改") || !strings.Contains(app.statusText(), "新草稿已保留") {
		t.Errorf("late draft notice missing: notice=%q status=%q", app.SysNet.HostsNotice, app.statusText())
	}
	if !strings.HasPrefix(app.statusText(), "✓") {
		t.Errorf("save with late edit status = %q", app.statusText())
	}
	if *calls != 1 {
		t.Errorf("flush calls = %d, want 1", *calls)
	}
	if err := app.SysNet.Hosts.CheckExternal(); err != nil {
		t.Errorf("new draft baseline not advanced to saved file: %v", err)
	}
	// A second save (now no concurrent edit) commits the kept new draft.
	hostsSaveFunc = origSave
	app.saveHosts()
	if !strings.HasPrefix(app.statusText(), "✓") {
		t.Errorf("second save status = %q", app.statusText())
	}
	raw, _ = os.ReadFile(path)
	if !strings.Contains(string(raw), "late.local") || !strings.Contains(string(raw), "编辑中") {
		t.Errorf("second save did not commit the kept late draft: %q", raw)
	}
	if app.SysNet.Hosts.Dirty() {
		t.Errorf("hosts still dirty after second save: %+v", app.SysNet.Hosts.Diff())
	}
}

// TestHostsSavePostPublishErrorUI checks UI status wording distinguishes a
// post-publish read-back failure from a pre-publish failure (no false
// "original unchanged" claim) while keeping the draft.
func TestHostsSavePostPublishErrorUI(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	writeHostsSample(t, path, "127.0.0.1 localhost\r\n")
	useHostsBoundaries(t, path)
	app := newHostsUIApp()
	if _, ok := app.loadHostsOnly(false); !ok {
		t.Fatal("load failed")
	}
	if err := app.SysNet.Hosts.Add("10.0.0.5", "api.local", ""); err != nil {
		t.Fatal(err)
	}
	origSave := hostsSaveFunc
	hostsSaveFunc = func(*sysnet.HostFile) error {
		return fmt.Errorf("%w：模拟保存发布后回读失败", sysnet.ErrHostsPublishedVerify)
	}
	defer func() { hostsSaveFunc = origSave }()
	app.saveHosts()
	if !strings.HasPrefix(app.statusText(), "✗") || !strings.Contains(app.statusText(), "已发布") || !strings.Contains(app.statusText(), "回读校验失败") {
		t.Errorf("post-publish save status = %q", app.statusText())
	}
	if strings.Contains(app.statusText(), "原文件与草稿已保留") || strings.Contains(app.statusText(), "未改动") {
		t.Errorf("post-publish save status falsely claims source unchanged: %q", app.statusText())
	}
	if len(app.SysNet.Hosts.Entries) != 2 || !app.SysNet.Hosts.Dirty() {
		t.Errorf("post-publish failure lost draft: %+v", app.SysNet.Hosts.Entries)
	}
	if app.SysNet.HostsSaveErr == "" {
		t.Error("post-publish failure not recorded in HostsSaveErr")
	}
}

// TestHostsPanelControlsLockedDuringRestoreConfirm checks destructive/edit
// controls are disabled while the overwrite/restore confirmation is pending.
func TestHostsPanelControlsLockedDuringRestoreConfirm(t *testing.T) {
	app, _, _ := setupHostsSavedApp(t)
	app.SysNet.Tab = 1
	selectHostsBackupVersion(t, app, 1)
	app.requestRestoreSelectedHostsBackup()
	if !app.SysNet.HostsRestoreConfirm {
		t.Fatal("restore confirmation not pending")
	}
	tt := ui.NewTester(app.SysNetView, 760, 580)
	// The dialog's buttons are present; the underlying save/refresh/restore
	// controls must not be clickable while locked.
	if !tt.HasText("确认恢复") {
		t.Errorf("restore dialog missing")
	}
	beforeStatus := app.statusText()
	beforeRaw, _ := os.ReadFile(app.hostsPath())
	_ = tt.Click("保存并刷新 DNS")
	_ = tt.Click("重新读取")
	if app.statusText() != beforeStatus {
		t.Errorf("locked controls still acted: status %q -> %q", beforeStatus, app.statusText())
	}
	if afterRaw, _ := os.ReadFile(app.hostsPath()); string(afterRaw) != string(beforeRaw) {
		t.Errorf("locked save changed hosts file")
	}
	if !app.SysNet.HostsRestoreConfirm || app.SysNet.HostsPendingRestore.Version != 1 {
		t.Errorf("locked refresh/save changed pending restore: confirm=%v pending=%+v", app.SysNet.HostsRestoreConfirm, app.SysNet.HostsPendingRestore)
	}
}
