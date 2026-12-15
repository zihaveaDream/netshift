package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/store"
)

func writeStructuredLog(t *testing.T, app *App) {
	t.Helper()
	p := model.Profile{Name: "办公室", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}}
	var b strings.Builder
	b.WriteString(store.LogFormat(time.Date(2026, 12, 14, 10, 0, 0, 0, time.Local), "北京", "办公", "以太网", p))
	b.WriteString(store.LogFormat(time.Date(2026, 12, 15, 11, 0, 0, 0, time.Local), "上海", "办公", "WLAN", p))
	b.WriteString(store.LogRoutes(time.Date(2026, 12, 15, 12, 0, 0, 0, time.Local), "北京", "办公", "以太网",
		[]store.RouteLogTarget{{Net: "10.0.0.0", Mask: "255.0.0.0"}}, "192.168.1.1", "现场分流"))
	if err := os.WriteFile(filepath.Join(app.Store().Dir, store.LogFile), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLogFilterViewAndCopyShown(t *testing.T) {
	app := newTestApp(t)
	writeStructuredLog(t, app)
	app.reloadLog()
	app.Log.FilterDate = "2026-12-15"
	app.Log.FilterAdapter = "以太网"
	tt := ui.NewTester(app.LogView, 740, 540)
	for _, want := range []string{"2026-12-15 12:00:00", "现场分流", "筛选出 1 / 3 条", "筛选：", "导出全部匹配记录"} {
		if !tt.HasText(want) {
			t.Errorf("filtered view missing %q: %v", want, tt.Texts()[:6])
		}
	}
	if tt.HasText("2026-12-14 10:00:00") || tt.HasText("WLAN") {
		t.Errorf("filtered view shows a non-matching record")
	}
	if got, m, n, filtered := app.displayedLogText(); !filtered || m != 1 || n != 3 || !strings.Contains(got, "现场分流") {
		t.Errorf("displayedLogText = %q, %d/%d, filtered %v", got, m, n, filtered)
	}
	if err := tt.Click("复制当前显示"); err != nil {
		t.Fatal(err)
	}
	clip := tt.Clipboard()
	if !strings.Contains(clip, "现场分流") || strings.Contains(clip, "WLAN") || strings.Contains(clip, "2026-12-14") {
		t.Errorf("copy shown with filter = %q", clip)
	}
	// Operation filter uses the inferred/explicit operation labels.
	app.Log.FilterDate, app.Log.FilterAdapter, app.Log.FilterOperation = "", "", "内网分流路由"
	tt.Frame()
	if !tt.HasText("筛选出 1 / 3 条") || tt.HasText("2026-12-14 10:00:00") {
		t.Errorf("operation filter view wrong")
	}
	// Clear filter restores all three entries.
	if err := tt.Click("清除筛选"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("2026-12-14 10:00:00") || !tt.HasText("WLAN") || !tt.HasText("现场分流") || !tt.HasText("导出完整日志") {
		t.Errorf("clear filter did not restore all entries")
	}
	// No match yields an explicit empty note instead of copying stale data.
	app.Log.FilterOperation = "不存在的操作"
	tt.Frame()
	if !tt.HasText("没有匹配当前筛选条件的记录") {
		t.Errorf("no-match state missing: %v", tt.Texts()[:5])
	}
	if _, m, n, _ := app.displayedLogText(); m != 0 || n != 3 {
		t.Errorf("no-match counts = %d/%d", m, n)
	}
	app.Log.FilterDate, app.Log.FilterAdapter, app.Log.FilterOperation = "", "", ""
	tt.Frame()
	if err := tt.Click("复制当前显示"); err != nil {
		t.Fatal(err)
	}
	if clip = tt.Clipboard(); !strings.Contains(clip, "2026-12-14 10:00:00") || !strings.Contains(clip, "WLAN") {
		t.Errorf("copy shown without filter = %q", clip)
	}
}

func TestLogAsyncTailReadDrainsAndKeepsLatestGeneration(t *testing.T) {
	app := newTestApp(t)
	writeStructuredLog(t, app)
	app.Log.asyncForTests = true
	app.reloadLog()
	if !app.Log.Loading {
		t.Fatal("async log read did not mark Loading")
	}
	app.flushLogReads()
	if app.Log.Loading {
		t.Fatal("Loading stayed set after flushLogReads")
	}
	if !strings.Contains(app.LogText, "现场分流") || !app.Log.tailKnown {
		t.Fatalf("async tail text = %q, known %v", app.LogText, app.Log.tailKnown)
	}
	// A refresh updates the status after the asynchronous read applied.
	app.refreshLog()
	app.flushLogReads()
	if !strings.HasPrefix(app.statusText(), "✓ 日志已刷新") {
		t.Errorf("refresh status = %q", app.statusText())
	}
}

func TestLogExportFullFileWithFiltersAndOverwrite(t *testing.T) {
	app := newTestApp(t)
	writeStructuredLog(t, app)
	app.reloadLog()
	dir := t.TempDir()
	target := filepath.Join(dir, "export.log")
	orig := logChooseExportPath
	logChooseExportPath = func(string) (string, error) { return target, nil }
	defer func() { logChooseExportPath = orig }()

	app.startLogExport()
	raw, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("exported file: %v", err)
	}
	if !strings.HasPrefix(string(raw), "\ufeff") || !strings.Contains(string(raw), "2026-12-14 10:00:00") ||
		!strings.Contains(string(raw), "WLAN") || !strings.Contains(string(raw), "现场分流") {
		t.Errorf("full export missing entries or BOM: %q", raw[:minInt(60, len(raw))])
	}
	if !strings.Contains(app.statusText(), "已导出完整日志") {
		t.Errorf("export status = %q", app.statusText())
	}

	// Filtered full export includes only matching records across the file.
	app.Log.FilterDate = "2026-12-15"
	app.Log.FilterAdapter = "以太网"
	target2 := filepath.Join(dir, "export-filtered.log")
	logChooseExportPath = func(string) (string, error) { return target2, nil }
	app.startLogExport()
	raw, err = os.ReadFile(target2)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "现场分流") || strings.Contains(string(raw), "WLAN") || strings.Contains(string(raw), "2026-12-14") {
		t.Errorf("filtered full export = %q", raw)
	}
	if !strings.Contains(app.statusText(), "筛选结果 1 条") || !strings.Contains(app.statusText(), "共 3 条") {
		t.Errorf("filtered export status = %q", app.statusText())
	}

	// Existing target: nothing is written until confirmed; cancel keeps it,
	// confirm overwrites it with the frozen text.
	app.Log.FilterDate, app.Log.FilterAdapter = "", ""
	if err := os.WriteFile(target, []byte("old-content"), 0o644); err != nil {
		t.Fatal(err)
	}
	logChooseExportPath = func(string) (string, error) { return target, nil }
	app.startLogExport()
	if !app.Log.ConfirmExport || app.Log.PendingExport != target {
		t.Fatalf("existing target did not ask first: confirm=%v pending=%q", app.Log.ConfirmExport, app.Log.PendingExport)
	}
	if got, _ := os.ReadFile(target); string(got) != "old-content" {
		t.Errorf("existing target changed before confirmation: %q", got)
	}
	tt := ui.NewTester(app.LogView, 740, 540)
	if !tt.HasText("确认覆盖导出文件") {
		t.Fatalf("overwrite dialog missing: %v", tt.Texts()[:6])
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if app.Log.ConfirmExport || app.Log.PendingExport != "" {
		t.Errorf("cancel left dialog state: confirm=%v pending=%q", app.Log.ConfirmExport, app.Log.PendingExport)
	}
	if got, _ := os.ReadFile(target); string(got) != "old-content" {
		t.Errorf("cancel changed target: %q", got)
	}
	app.startLogExport()
	tt.Frame()
	if err := tt.Click("确认覆盖"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(target); !strings.Contains(string(got), "现场分流") {
		t.Errorf("confirm did not overwrite target: %q", got)
	}
	// Cancelled path choice writes nothing.
	logChooseExportPath = func(string) (string, error) { return "", nil }
	app.Log.FilterDate = "2026-12-15"
	app.Log.FilterAdapter = "以太网"
	before := len(listTempDir(t, dir))
	app.startLogExport()
	if len(listTempDir(t, dir)) != before {
		t.Errorf("cancelled export wrote a file")
	}
	if !strings.Contains(app.statusText(), "已取消导出") {
		t.Errorf("cancel path status = %q", app.statusText())
	}
}

func listTempDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestLogRotationExplicitOptInDialog(t *testing.T) {
	app := newTestApp(t)
	tt := ui.NewTester(app.LogView, 740, 540)
	if !tt.HasText("日志轮换：关") {
		t.Fatalf("rotation control missing: %v", tt.Texts()[:6])
	}
	if cfg, _, _ := app.Store().LogRotation(); cfg.Enabled {
		t.Fatalf("rotation enabled by default: %+v", cfg)
	}
	if err := tt.Click("日志轮换：关"); err != nil {
		t.Fatal(err)
	}
	if !app.Log.ConfirmRotation {
		t.Fatal("rotation did not ask for explicit confirmation")
	}
	tt.Frame()
	for _, want := range []string{"启用日志轮换", "5.0 MB", "10 份", "不会自动删除", "仅本次运行有效"} {
		if !tt.HasText(want) {
			t.Errorf("rotation dialog missing %q", want)
		}
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if cfg, _, _ := app.Store().LogRotation(); cfg.Enabled {
		t.Errorf("cancel enabled rotation: %+v", cfg)
	}
	if err := tt.Click("日志轮换：关"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("确认开启"); err != nil {
		t.Fatal(err)
	}
	cfg, _, _ := app.Store().LogRotation()
	if !cfg.Enabled || cfg.MaxBytes != store.DefaultLogRotationBytes || cfg.Keep != store.DefaultLogRotationKeep {
		t.Fatalf("confirmed rotation config = %+v", cfg)
	}
	if !strings.HasPrefix(app.statusText(), "✓ 已开启日志轮换") {
		t.Errorf("enable status = %q", app.statusText())
	}
	tt.Frame()
	if !tt.HasText("日志轮换：开 (5.0 MB × 10 份)") {
		t.Errorf("enabled rotation control missing")
	}
	if err := tt.Click("日志轮换：开 (5.0 MB × 10 份)"); err != nil {
		t.Fatal(err)
	}
	if cfg, _, _ := app.Store().LogRotation(); cfg.Enabled {
		t.Errorf("disabling left rotation enabled: %+v", cfg)
	}
	if !strings.Contains(app.statusText(), "已关闭日志轮换") {
		t.Errorf("disable status = %q", app.statusText())
	}
}

func TestLogFilterOn10000LinesUsesCache(t *testing.T) {
	app := newTestApp(t)
	var b strings.Builder
	for i := 1; i <= 10000; i++ {
		fmt.Fprintf(&b, "line-%05d 网卡：以太网\n", i)
	}
	if err := os.WriteFile(filepath.Join(app.Store().Dir, store.LogFile), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	app.LogText = b.String()
	app.Log.gen = 1
	app.Log.FilterAdapter = "以太网"
	first, m, n, filtered := app.displayedLogText()
	if !filtered || m != 10000 || n != 10000 || strings.Count(first, "\n") != 9999 {
		t.Fatalf("large filter = matched %d total %d", m, n)
	}
	second, _, _, _ := app.displayedLogText()
	if len(second) != len(first) {
		t.Errorf("cached filter text differs")
	}
}
