package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFilterLogTextDateAdapterOperation(t *testing.T) {
	p := testProfile("办公室")
	b := strings.Builder{}
	b.WriteString(LogFormat(time.Date(2026, 12, 14, 10, 0, 0, 0, time.Local), "北京", "办公", "以太网", p))
	b.WriteString(LogFormat(time.Date(2026, 12, 15, 11, 0, 0, 0, time.Local), "上海", "办公", "WLAN", p))
	b.WriteString(LogRoutes(time.Date(2026, 12, 15, 12, 0, 0, 0, time.Local), "北京", "办公", "以太网",
		[]RouteLogTarget{{Net: "10.0.0.0", Mask: "255.0.0.0"}, {Net: "172.16.0.0", Mask: "255.240.0.0", Direct: true}},
		"192.168.1.1", "现场分流"))
	text := b.String()

	out, m, n := FilterLogText(text, LogFilter{})
	if out != text || m != 3 || n != 3 {
		t.Fatalf("no filter changed text: matched %d total %d out len %d", m, n, len(out))
	}
	out, m, n = FilterLogText(text, LogFilter{Date: "2026-12-15"})
	if m != 2 || n != 3 || strings.Contains(out, "2026-12-14") || !strings.Contains(out, "WLAN") || !strings.Contains(out, "现场分流") {
		t.Errorf("date filter: matched %d total %d out=%q", m, n, out)
	}
	out, m, n = FilterLogText(text, LogFilter{Adapter: "以太网"})
	if m != 2 || n != 3 || strings.Contains(out, "WLAN") || !strings.Contains(out, "现场分流") {
		t.Errorf("adapter filter: matched %d total %d out=%q", m, n, out)
	}
	out, m, n = FilterLogText(text, LogFilter{Operation: "内网分流路由"})
	if m != 1 || n != 3 || !strings.Contains(out, "现场分流") || strings.Contains(out, "WLAN") {
		t.Errorf("operation filter route: matched %d total %d out=%q", m, n, out)
	}
	out, m, n = FilterLogText(text, LogFilter{Operation: "应用配置"})
	if m != 2 || n != 3 || strings.Contains(out, "现场分流") || !strings.Contains(out, "2026-12-14") {
		t.Errorf("operation filter apply: matched %d total %d out=%q", m, n, out)
	}
	out, m, n = FilterLogText(text, LogFilter{Date: "2026-12-15", Adapter: "以太网", Operation: "分流"})
	if m != 1 || !strings.Contains(out, "现场分流") || strings.Contains(out, "WLAN") {
		t.Errorf("combined filter: matched %d total %d out=%q", m, n, out)
	}
	out, m, n = FilterLogText(text, LogFilter{Date: "2025-01-01"})
	if m != 0 || n != 3 || out != "" {
		t.Errorf("no match: matched %d total %d out=%q", m, n, out)
	}
	// A tail that starts in the middle of an entry keeps the partial entry
	// instead of dropping or merging it into the next one.
	idx := strings.Index(text, "项目地点：上海")
	if idx < 0 {
		t.Fatal("test fixture missing second entry")
	}
	partial := text[idx:]
	out, m, n = FilterLogText(partial, LogFilter{Adapter: "WLAN"})
	if m != 1 || n != 2 || !strings.Contains(out, "WLAN") || strings.Contains(out, "现场分流") {
		t.Errorf("partial tail filter: matched %d total %d out=%q", m, n, out)
	}
}

func listDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestLogRotationDefaultOffAndExplicitEnable(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	cfg, _, rotated := s.LogRotation()
	if cfg.Enabled || rotated != 0 {
		t.Fatalf("rotation default = %+v, rotated %d", cfg, rotated)
	}
	// Off by default: appends never rotate however small a threshold a test
	// would like; the whole log stays one file.
	big := strings.Repeat("a", 200) + "\n"
	if err := s.AppendLog(big); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendLog(big); err != nil {
		t.Fatal(err)
	}
	if names := listDir(t, dir); len(names) != 1 || names[0] != LogFile {
		t.Fatalf("rotation ran while disabled: %v", names)
	}
	// Invalid settings are refused.
	if err := s.SetLogRotation(true, 0, 10); err == nil {
		t.Error("zero threshold accepted")
	}
	if err := s.SetLogRotation(true, 64, 0); err == nil {
		t.Error("zero keep accepted")
	}
	// Explicit opt-in: crossing the threshold archives the old bytes into an
	// exclusive verified backup and starts a new log.
	if err := s.SetLogRotation(true, 20, 10); err != nil {
		t.Fatal(err)
	}
	first := "first-entry\n"
	second := "second-entry\n"
	if err := os.WriteFile(s.LogPath(), []byte(first), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendLog(second); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(s.LogPath())
	if err != nil || string(raw) != second {
		t.Fatalf("current log = %q, %v", raw, err)
	}
	backups := []string{}
	for _, name := range listDir(t, dir) {
		if strings.HasPrefix(name, LogFile+".bak-") {
			backups = append(backups, name)
		}
	}
	if len(backups) != 1 {
		t.Fatalf("backups = %v", backups)
	}
	got, err := os.ReadFile(filepath.Join(dir, backups[0]))
	if err != nil || string(got) != first {
		t.Fatalf("backup %s = %q, %v; want original log bytes", backups[0], got, err)
	}
}

func TestLogRotationKeepsExistingFilesAndNeverDeletesBackups(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	fixed := time.Date(2026, 12, 15, 9, 0, 0, 0, time.Local)
	s.now = func() time.Time { return fixed }
	if err := s.SetLogRotation(true, 32, 3); err != nil {
		t.Fatal(err)
	}
	// A pre-existing user file whose name collides with the first backup name
	// must stay untouched; rotation takes the next free number.
	existing := filepath.Join(dir, fmt.Sprintf("%s.bak-%s", LogFile, fixed.Format("20060102-150405")))
	if err := os.WriteFile(existing, []byte("user data"), 0o644); err != nil {
		t.Fatal(err)
	}
	userFile := filepath.Join(dir, "user-notes.txt")
	if err := os.WriteFile(userFile, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Three rotations would be needed, but keep is 3 and the pre-existing
	// colliding file counts: after two created backups the third crossing
	// stops rotating and keeps appending to the current log.
	for i := 0; i < 4; i++ {
		if err := os.WriteFile(s.LogPath(), []byte(strings.Repeat("x", 20)+fmt.Sprintf("-%d\n", i)), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := s.AppendLog(strings.Repeat("z", 20) + "\n"); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := os.ReadFile(existing); string(got) != "user data" {
		t.Errorf("pre-existing backup-looking user file changed: %q", got)
	}
	if got, _ := os.ReadFile(userFile); string(got) != "keep me" {
		t.Errorf("unrelated user file changed: %q", got)
	}
	backups := []string{}
	for _, name := range listDir(t, dir) {
		if strings.HasPrefix(name, LogFile+".bak-") {
			backups = append(backups, name)
		}
	}
	// existing + two created rotation backups = 3; rotation stopped at keep=2.
	if len(backups) != 3 {
		t.Fatalf("backups = %v, want existing file plus 2 rotation backups", backups)
	}
	cfg, notice, rotated := s.LogRotation()
	if !cfg.Enabled || rotated != 2 {
		t.Fatalf("rotation state = %+v, rotated %d", cfg, rotated)
	}
	if !strings.Contains(notice, "保留数 3") || !strings.Contains(notice, "不会自动删除") {
		t.Errorf("notice = %q, want it to explain the retention limit and no deletion", notice)
	}
	// All backup files were verified copies of what the log held before a
	// rotation, never empty and never overwritten.
	for _, name := range backups {
		if name == filepath.Base(existing) {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !strings.Contains(string(raw), "-") || len(raw) != 23 {
			t.Errorf("rotation backup %s = %q, %v", name, raw, err)
		}
	}
	// The current log kept appending after rotation stopped: it is not empty.
	if raw, err := os.ReadFile(s.LogPath()); err != nil || len(raw) == 0 {
		t.Errorf("current log = %q, %v; appends continued after the keep limit", raw, err)
	}
	// Disabling is allowed at any time and stops further rotation.
	if err := s.SetLogRotation(false, 0, 0); err != nil {
		t.Fatal(err)
	}
	if cfg, _, _ := s.LogRotation(); cfg.Enabled {
		t.Errorf("rotation still enabled after disabling: %+v", cfg)
	}
}
