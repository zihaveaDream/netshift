package store

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"netshift/internal/model"
)

func TestSettingsAppearanceAndWindowsRoundTripWithFavoritesAndCombos(t *testing.T) {
	s := New(t.TempDir())
	in := model.Settings{
		FavoriteAdapters:  []string{"guid-1"},
		RouteWizardCombos: []model.RouteWizardCombo{{Name: "现场", Gateway: "192.168.1.1"}},
		Appearance:        &model.AppearanceSettings{Theme: model.AppearanceThemeDark, Density: model.AppearanceDensityCompact, FontScale: model.AppearanceFontScaleLarge, Font: model.AppearanceFontSystem},
		Windows: &model.WindowSettings{
			Main:     &model.WindowPlacement{X: 120, Y: 80, Width: 1180, Height: 720, Maximized: true},
			Children: map[string]model.WindowPlacement{"appearance": {X: 300, Y: 180, Width: 760, Height: 680}},
		},
		Extra: map[string]json.RawMessage{
			"profile_preferences": json.RawMessage(`{"preferred":"office"}`),
			"recommendations":     json.RawMessage(`[{"profile":"办公室","score":3}]`),
		},
	}
	if err := s.SaveSettings(in); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if !got.IsFavorite("GUID-1") || len(got.RouteWizardCombos) != 1 || got.RouteWizardCombos[0].Name != "现场" {
		t.Errorf("existing settings lost: %+v", got)
	}
	if got.AppearanceValue() != *in.Appearance {
		t.Errorf("appearance = %+v", got.AppearanceValue())
	}
	w := got.WindowValue()
	if w.Main == nil || *w.Main != *in.Windows.Main || w.Children["appearance"] != in.Windows.Children["appearance"] {
		t.Errorf("windows = %+v", w)
	}
	if len(got.Extra) != 2 || !strings.Contains(string(got.Extra["profile_preferences"]), "office") ||
		!strings.Contains(string(got.Extra["recommendations"]), "办公室") {
		t.Errorf("unknown fields = %+v", got.Extra)
	}
	// A caller that loaded and resaves a modified copy keeps unknown fields.
	next := got.Clone()
	next.Appearance.Theme = model.AppearanceThemeLight
	next.Appearance.Density = ""
	if err := s.SaveSettings(next); err != nil {
		t.Fatal(err)
	}
	back, err := s.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Extra) != 2 || back.AppearanceValue().EffectiveTheme() != model.AppearanceThemeLight {
		t.Errorf("resave lost fields: %+v extra=%+v", back.AppearanceValue(), back.Extra)
	}
	raw, _ := os.ReadFile(s.SettingsPath())
	if !strings.Contains(string(raw), "profile_preferences") || !strings.Contains(string(raw), "recommendations") {
		t.Errorf("file lost unknown fields: %s", raw)
	}
}

func TestSettingsSavePreservesUnknownFieldsOnDiskWhenCallerDidNotLoad(t *testing.T) {
	s := New(t.TempDir())
	raw := `{"version":2,"favorite_adapters":["g1"],"profile_preferences":{"preferred":"x"},"recommendations":["a"],"future":{"n":7}}`
	if err := os.WriteFile(s.SettingsPath(), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	// A fresh Settings value without Extra still keeps unknown fields.
	if err := s.SaveSettings(model.Settings{FavoriteAdapters: []string{"g2"}}); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Extra) != 3 || !strings.Contains(string(got.Extra["future"]), "7") || !got.IsFavorite("g2") {
		t.Errorf("unknown fields not merged: %+v extra=%+v", got.FavoriteAdapters, got.Extra)
	}
}

func TestSettingsOldLayoutFirstUpgradeBacksUpAndValidates(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	s.now = func() time.Time { return time.Date(2026, 12, 15, 9, 30, 0, 0, time.UTC) }
	old := []byte(`{"version":1,"favorite_adapters":["g1"],"profile_preferences":{"keep":true},"recommendations":[1,2]}`)
	if err := os.WriteFile(s.SettingsPath(), old, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != model.SettingsVersion || !got.IsFavorite("g1") || len(got.Extra) != 2 {
		t.Errorf("upgraded settings = %+v", got)
	}
	backup := filepath.Join(dir, "settings.json.bak-20261215-093000")
	rawBackup, err := os.ReadFile(backup)
	if err != nil || string(rawBackup) != string(old) {
		t.Fatalf("old layout backup = %q, %v", rawBackup, err)
	}
	rawFile, err := os.ReadFile(s.SettingsPath())
	if err != nil {
		t.Fatal(err)
	}
	rawFile = bytes.TrimPrefix(rawFile, []byte{0xEF, 0xBB, 0xBF})
	var file map[string]json.RawMessage
	if err := json.Unmarshal(rawFile, &file); err != nil {
		t.Fatal(err)
	}
	if string(file["version"]) != "2" || !strings.Contains(string(rawFile), "profile_preferences") {
		t.Errorf("upgraded file = %s", rawFile)
	}
	// A second load does not create another migration backup.
	s.now = func() time.Time { return time.Date(2026, 12, 15, 9, 31, 0, 0, time.UTC) }
	if _, err := s.LoadSettings(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "settings.json.bak-20261215-093100")); !os.IsNotExist(err) {
		t.Errorf("second load backed up an already upgraded file: %v", err)
	}

	// If the migration backup cannot be written, the old file is left as is.
	dir2 := t.TempDir()
	s2 := New(dir2)
	s2.now = func() time.Time { return time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC) }
	if err := os.WriteFile(s2.SettingsPath(), old, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir2, "settings.json.bak-20261215-100000"), 0o755); err != nil {
		t.Fatal(err)
	}
	// All 20 names occupied? One conflict just uses suffix -1, so occupy all.
	for n := 1; n < settingsBackupAttempts; n++ {
		name := "settings.json.bak-20261215-100000-" + itoaSmall(n)
		if err := os.Mkdir(filepath.Join(dir2, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s2.LoadSettings(); err == nil || !strings.Contains(err.Error(), "保留原文件") {
		t.Fatalf("unbackupable old layout load = %v", err)
	}
	if now, _ := os.ReadFile(s2.SettingsPath()); string(now) != string(old) {
		t.Errorf("unbackupable old layout was modified: %q", now)
	}
}

func TestSettingsNewerVersionIsNeverOverwrittenBySave(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	s.now = func() time.Time { return time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC) }
	newer := []byte(`{"version":99,"favorite_adapters":["g9"],"profile_preferences":{"keep":true}}`)
	if err := os.WriteFile(s.SettingsPath(), newer, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadSettings(); err == nil || !strings.Contains(err.Error(), "高于") {
		t.Fatalf("newer load = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "settings.json.bak-20261215-110000")); err != nil {
		t.Fatalf("newer load did not back up: %v", err)
	}
	if err := s.SaveSettings(model.Settings{FavoriteAdapters: []string{"g1"}}); err == nil || !strings.Contains(err.Error(), "未保存") {
		t.Fatalf("save over newer version = %v", err)
	}
	if now, _ := os.ReadFile(s.SettingsPath()); string(now) != string(newer) {
		t.Errorf("newer version file was overwritten: %q", now)
	}
}

func TestSettingsSaveOldLayoutBacksUpBeforeUpgrade(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	s.now = func() time.Time { return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC) }
	old := []byte(`{"version":1,"favorite_adapters":["g1"],"profile_preferences":{"keep":true}}`)
	if err := os.WriteFile(s.SettingsPath(), old, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSettings(model.Settings{FavoriteAdapters: []string{"g1"}, Appearance: &model.AppearanceSettings{Theme: model.AppearanceThemeDark}}); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "settings.json.bak-20261215-120000")); err != nil || string(got) != string(old) {
		t.Fatalf("save upgrade backup = %q, %v", got, err)
	}
	loaded, err := s.LoadSettings()
	if err != nil || loaded.AppearanceValue().EffectiveTheme() != model.AppearanceThemeDark ||
		!strings.Contains(string(loaded.Extra["profile_preferences"]), "keep") {
		t.Errorf("after save upgrade = %+v, %v", loaded, err)
	}
}
