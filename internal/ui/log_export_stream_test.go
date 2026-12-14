package ui

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/store"
)

func tempExportFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".netshift-log-export-") || strings.HasSuffix(e.Name(), ".tmp") {
			out = append(out, e.Name())
		}
	}
	return out
}

// TestLogExportStreamsBeyondClipboardLimit drives the full UI export entry
// against a >100 MB log. The clipboard copy helper keeps its 64 MiB limit,
// while file export streams the complete file to the chosen target.
func TestLogExportStreamsBeyondClipboardLimit(t *testing.T) {
	app := newTestApp(t)
	f, err := os.Create(app.Store().LogPath())
	if err != nil {
		t.Fatal(err)
	}
	w := bufio.NewWriterSize(f, 1<<20)
	pad := strings.Repeat("x", 4000)
	var rawSize int64
	entries := 0
	for rawSize < 104<<20 {
		entry := fmt.Sprintf("===============================\r\n时间：2026-12-15 10:00:%02d\r\n项目地点：北京\r\n网卡：以太网\r\nIP地址：10.0.%d.%d\r\n备注：%s\r\n===============================\r\n",
			entries%60, entries/256%256, entries%256, pad)
		n, err := w.WriteString(entry)
		if err != nil {
			t.Fatal(err)
		}
		rawSize += int64(n)
		entries++
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if rawSize <= 100<<20 {
		t.Fatalf("fixture too small: %d", rawSize)
	}
	if _, err := app.Store().ReadWholeLog(); err == nil || !strings.Contains(err.Error(), "复制上限") {
		t.Fatalf("clipboard helper no longer refuses >64 MiB log: %v", err)
	}
	target := filepath.Join(t.TempDir(), "big-export.log")
	orig := logChooseExportPath
	logChooseExportPath = func(string) (string, error) { return target, nil }
	defer func() { logChooseExportPath = orig }()
	app.startLogExport()
	if !strings.HasPrefix(app.statusText(), "✓ 已导出完整日志") {
		t.Fatalf("export status = %q", app.statusText())
	}
	st, err := os.Stat(target)
	if err != nil {
		t.Fatalf("target: %v", err)
	}
	if st.Size() < 100<<20 {
		t.Errorf("exported size = %d, want >100 MB", st.Size())
	}
	head := make([]byte, 128)
	rf, err := os.Open(target)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rf.Read(head); err != nil {
		t.Fatal(err)
	}
	rf.Close()
	if !strings.HasPrefix(string(head), "\ufeff===============================\n时间：2026-12-15") {
		t.Errorf("export head = %q", head[:60])
	}
	if got, err := os.Stat(app.Store().LogPath()); err != nil || got.Size() != rawSize {
		t.Errorf("source changed during export: %+v, %v", got, err)
	}
	if temps := tempExportFiles(t, filepath.Dir(target)); len(temps) != 0 {
		t.Errorf("temporary export files left behind: %v", temps)
	}
}

// TestLogExportRefusesSourceTargetAndProtectsExistingTarget checks the
// destination guards: the source log itself can never be the target, a
// target that appeared after the free-path check is not overwritten, and a
// directory target is refused.
func TestLogExportRefusesSourceTargetAndProtectsExistingTarget(t *testing.T) {
	app := newTestApp(t)
	writeStructuredLog(t, app)
	source := app.Store().LogPath()
	sourceRaw, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	orig := logChooseExportPath
	defer func() { logChooseExportPath = orig }()

	// Target is the source log itself.
	logChooseExportPath = func(string) (string, error) { return source, nil }
	app.startLogExport()
	if !strings.Contains(app.statusText(), "不能是源日志文件本身") {
		t.Errorf("source target status = %q", app.statusText())
	}
	if got, _ := os.ReadFile(source); string(got) != string(sourceRaw) {
		t.Errorf("source log was modified: %q", got)
	}
	// Target same as source via another spelling (relative/separator) is also
	// refused.
	logChooseExportPath = func(string) (string, error) { return filepath.Join(filepath.Dir(source), ".", store.LogFile), nil }
	app.startLogExport()
	if !strings.Contains(app.statusText(), "不能是源日志文件本身") {
		t.Errorf("source spelling target status = %q", app.statusText())
	}
	if got, _ := os.ReadFile(source); string(got) != string(sourceRaw) {
		t.Errorf("source log was modified by alternate spelling: %q", got)
	}
	if temps := tempExportFiles(t, filepath.Dir(source)); len(temps) != 0 {
		t.Errorf("temp files left after source guard: %v", temps)
	}

	// The target appears between the free-path check and the write: the
	// newly appeared file must stay untouched.
	dir := t.TempDir()
	target := filepath.Join(dir, "appeared.log")
	logChooseExportPath = func(string) (string, error) {
		if err := os.WriteFile(target, []byte("other-writer"), 0o644); err != nil {
			t.Fatal(err)
		}
		return target, nil
	}
	app.startLogExport()
	if got, _ := os.ReadFile(target); string(got) != "other-writer" {
		t.Errorf("target that appeared was overwritten: %q", got)
	}
	if !app.Log.ConfirmExport || app.Log.PendingExport != target {
		t.Errorf("appeared target did not ask overwrite confirmation: confirm=%v pending=%q", app.Log.ConfirmExport, app.Log.PendingExport)
	}
	if temps := tempExportFiles(t, dir); len(temps) != 0 {
		t.Errorf("temp files left after existing target refusal: %v", temps)
	}
	app.cancelPendingLogExport()

	// Directory target.
	dirTarget := filepath.Join(dir, "folder.log")
	if err := os.Mkdir(dirTarget, 0o755); err != nil {
		t.Fatal(err)
	}
	logChooseExportPath = func(string) (string, error) { return dirTarget, nil }
	app.startLogExport()
	if !strings.Contains(app.statusText(), "文件夹") {
		t.Errorf("directory target status = %q", app.statusText())
	}
	if entries := listTempDir(t, dir); len(entries) != 2 {
		// target and folder only; no temp leaked
		t.Errorf("dir target left files: %v", entries)
	}
}

// TestLogExportOverwriteFreezesFilterAndKeepsTargetSafe checks the confirmed
// overwrite flow: the filter scope captured when export started is used even
// when UI filters change while the dialog is open, cancel/stale keeps the
// target, and a failure before publish leaves the target whole and cleans the
// exclusive temp file.
func TestLogExportOverwriteFreezesFilterAndKeepsTargetSafe(t *testing.T) {
	app := newTestApp(t)
	writeStructuredLog(t, app)
	dir := t.TempDir()
	target := filepath.Join(dir, "existing.log")
	if err := os.WriteFile(target, []byte("old-content"), 0o644); err != nil {
		t.Fatal(err)
	}
	orig := logChooseExportPath
	logChooseExportPath = func(string) (string, error) { return target, nil }
	defer func() { logChooseExportPath = orig }()

	app.Log.FilterDate = "2026-12-15"
	app.Log.FilterAdapter = "以太网"
	app.startLogExport()
	if !app.Log.ConfirmExport || app.Log.PendingExport != target {
		t.Fatalf("overwrite confirmation not pending: %v %q", app.Log.ConfirmExport, app.Log.PendingExport)
	}
	// The user changes filters while the overwrite dialog is open.
	app.Log.FilterDate, app.Log.FilterAdapter, app.Log.FilterOperation = "", "", ""
	tt := ui.NewTester(app.LogView, 740, 540)
	if !tt.HasText("确认覆盖导出文件") {
		t.Fatal("overwrite dialog missing")
	}
	// Cancel keeps target and leaves no temp.
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(target); string(got) != "old-content" {
		t.Errorf("cancel changed target: %q", got)
	}
	if temps := tempExportFiles(t, dir); len(temps) != 0 {
		t.Errorf("cancel left temp: %v", temps)
	}
	// Start again with filters, change UI filters, then confirm: the frozen
	// filter scope is what the exported target contains.
	app.Log.FilterDate = "2026-12-15"
	app.Log.FilterAdapter = "以太网"
	app.startLogExport()
	doc := app.Log.exportDoc
	if doc == nil || !app.Log.ConfirmExport {
		t.Fatal("second overwrite pending missing")
	}
	app.Log.FilterDate, app.Log.FilterAdapter = "2026-12-14", "WLAN"
	tt.Frame()
	if err := tt.Click("确认覆盖"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "现场分流") || strings.Contains(string(got), "WLAN") || strings.Contains(string(got), "2026-12-14") {
		t.Errorf("confirmed overwrite did not use frozen filter scope: %q", got)
	}
	if !strings.Contains(app.statusText(), "筛选结果 1 条") || !strings.Contains(app.statusText(), "共 3 条") {
		t.Errorf("overwrite export status = %q", app.statusText())
	}
	if temps := tempExportFiles(t, dir); len(temps) != 0 {
		t.Errorf("overwrite left temp: %v", temps)
	}
	// Stale job: a doc captured before cancel must not write after cancel.
	if err := os.WriteFile(target, []byte("old-2"), 0o644); err != nil {
		t.Fatal(err)
	}
	logChooseExportPath = func(string) (string, error) { return target, nil }
	app.Log.FilterDate, app.Log.FilterAdapter = "", ""
	app.startLogExport()
	stale := app.Log.exportDoc
	app.cancelPendingLogExport()
	app.writeLogExport(target, stale, true)
	if got, _ := os.ReadFile(target); string(got) != "old-2" {
		t.Errorf("stale export doc wrote after cancel: %q", got)
	}
	if temps := tempExportFiles(t, dir); len(temps) != 0 {
		t.Errorf("stale export left temp: %v", temps)
	}
	// Failure after temp creation but before commit: target becomes a
	// directory while the overwrite dialog is open; target is untouched and
	// the exclusive temp file is cleaned up.
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("old-3"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.startLogExport()
	if !app.Log.ConfirmExport {
		t.Fatal("third overwrite pending missing")
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("确认覆盖"); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(target); err != nil || !st.IsDir() {
		t.Errorf("directory target was replaced: %+v, %v", st, err)
	}
	if !strings.Contains(app.statusText(), "文件夹") {
		t.Errorf("target became directory status = %q", app.statusText())
	}
	if temps := tempExportFiles(t, dir); len(temps) != 0 {
		t.Errorf("failed export left temp: %v", temps)
	}
}

// TestLogExportEmptyMissingAndSourceErrors checks missing, empty and
// directory sources report cleanly without creating or changing targets.
func TestLogExportEmptyMissingAndSourceErrors(t *testing.T) {
	app := newTestApp(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "should-not-exist.log")
	orig := logChooseExportPath
	defer func() { logChooseExportPath = orig }()
	called := 0
	logChooseExportPath = func(string) (string, error) { called++; return target, nil }
	app.startLogExport()
	if !strings.Contains(app.statusText(), "日志文件不存在或为空") {
		t.Errorf("missing source status = %q", app.statusText())
	}
	if called != 0 {
		t.Errorf("path dialog called for missing source: %d", called)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Errorf("missing source created target: %v", err)
	}
	if err := os.WriteFile(app.Store().LogPath(), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	app.startLogExport()
	if !strings.Contains(app.statusText(), "日志文件不存在或为空") {
		t.Errorf("empty source status = %q", app.statusText())
	}
	if called != 0 {
		t.Errorf("path dialog called for empty source: %d", called)
	}
	// Replace the log path by a directory: error, no target, no temp.
	if err := os.Remove(app.Store().LogPath()); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(app.Store().LogPath(), 0o755); err != nil {
		t.Fatal(err)
	}
	app.startLogExport()
	if !strings.HasPrefix(app.statusText(), "✗") || !strings.Contains(app.statusText(), "目录") {
		t.Errorf("directory source status = %q", app.statusText())
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Errorf("directory source created target: %v", err)
	}
	if temps := tempExportFiles(t, dir); len(temps) != 0 {
		t.Errorf("error export left temp: %v", temps)
	}
}

// TestLogExportPublishRaceCleansTempAndKeepsTarget has the target appear
// after the export checked it was free and created the exclusive temp file:
// publishing without overwrite must fail atomically, keep the new target and
// remove the temporary file.
func TestLogExportPublishRaceCleansTempAndKeepsTarget(t *testing.T) {
	app := newTestApp(t)
	writeStructuredLog(t, app)
	dir := t.TempDir()
	target := filepath.Join(dir, "raced.log")
	origChoose, origHook := logChooseExportPath, logExportWriteHook
	defer func() {
		logChooseExportPath = origChoose
		logExportWriteHook = origHook
	}()
	logChooseExportPath = func(string) (string, error) { return target, nil }
	logExportWriteHook = func(string) {
		if err := os.WriteFile(target, []byte("raced-target"), 0o644); err != nil {
			t.Errorf("create raced target: %v", err)
		}
	}
	app.startLogExport()
	if got, _ := os.ReadFile(target); string(got) != "raced-target" {
		t.Errorf("publish without overwrite replaced raced target: %q", got)
	}
	if !strings.HasPrefix(app.statusText(), "✗") || !strings.Contains(app.statusText(), "未改动目标文件") {
		t.Errorf("publish race status = %q", app.statusText())
	}
	if temps := tempExportFiles(t, dir); len(temps) != 0 {
		t.Errorf("publish failure left temp: %v", temps)
	}
}

// TestLogExportAsyncCancelCleansTemp builds a controlled in-flight export:
// with an async boundary and a held temp file, Shutdown cancels the stream,
// the exclusive temp file is removed and the target is never created; a
// second run with the hook released finishes and publishes normally.
func TestLogExportAsyncCancelCleansTemp(t *testing.T) {
	app := newTestApp(t)
	writeStructuredLog(t, app)
	source := app.Store().LogPath()
	sourceRaw, _ := os.ReadFile(source)
	dir := t.TempDir()
	target := filepath.Join(dir, "async.log")
	origChoose, origHook := logChooseExportPath, logExportWriteHook
	defer func() {
		logChooseExportPath = origChoose
		logExportWriteHook = origHook
	}()
	logChooseExportPath = func(string) (string, error) { return target, nil }
	app.Log.asyncForTests = true

	tempReady := make(chan string, 1)
	release := make(chan struct{})
	var once sync.Once
	logExportWriteHook = func(tmp string) {
		once.Do(func() {
			tempReady <- tmp
			<-release
		})
	}
	app.startLogExport()
	flushDone := make(chan struct{})
	go func() {
		app.flushLogReads()
		close(flushDone)
	}()
	var tmpPath string
	select {
	case tmpPath = <-tempReady:
	case <-time.After(3 * time.Second):
		t.Fatal("export never reached the temp-file write step")
	}
	if _, err := os.Stat(tmpPath); err != nil {
		t.Fatalf("exclusive temp not present while in flight: %v", err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Errorf("target published before export finished: %v", err)
	}
	app.Shutdown()
	close(release)
	select {
	case <-flushDone:
	case <-time.After(3 * time.Second):
		t.Fatal("async export did not finish after cancellation")
	}
	if _, err := os.Stat(tmpPath); !os.IsNotExist(err) {
		t.Errorf("cancelled export left temp file: %v", err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Errorf("cancelled export published target: %v", err)
	}
	if got, _ := os.ReadFile(source); string(got) != string(sourceRaw) {
		t.Errorf("cancelled export changed source: %q", got)
	}

	// New app with the same controlled async hook, released immediately:
	// export runs off the calling UI path and publishes on completion.
	app2 := newTestApp(t)
	writeStructuredLog(t, app2)
	target2 := filepath.Join(dir, "async-ok.log")
	logChooseExportPath = func(string) (string, error) { return target2, nil }
	app2.Log.asyncForTests = true
	logExportWriteHook = func(tmp string) {}
	app2.startLogExport()
	app2.flushLogReads()
	if got, err := os.ReadFile(target2); err != nil || !strings.Contains(string(got), "现场分流") {
		t.Errorf("async export result = %q, %v", got, err)
	}
	if temps := tempExportFiles(t, dir); len(temps) != 0 {
		t.Errorf("async export left temp: %v", temps)
	}
}
