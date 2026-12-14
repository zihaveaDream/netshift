package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"netshift/internal/model"
)

func TestSettingsMissingAndRoundTrip(t *testing.T) {
	s := New(t.TempDir())
	got, err := s.LoadSettings()
	if err != nil || got.Version != model.SettingsVersion || len(got.FavoriteAdapters) != 0 || len(got.RouteWizardCombos) != 0 {
		t.Fatalf("missing file = %+v, %v", got, err)
	}
	if _, err := os.Stat(s.SettingsPath()); !os.IsNotExist(err) {
		t.Errorf("loading created settings.json")
	}

	at := time.Date(2026, 12, 14, 10, 30, 0, 0, time.UTC)
	want := model.Settings{
		FavoriteAdapters: []string{" {aaaa-bbbb} ", "{AAAA-BBBB}", "ccdd-eeff"},
	}
	want.RouteWizardCombos = []model.RouteWizardCombo{{
		Name:          " 客户现场分流 ",
		InternetGUID:  " {wifi-guid} ",
		BusinessGUID:  "{eth-guid}",
		Networks:      []model.RouteNet{{Net: "10.0.0.0", Mask: "255.0.0.0"}, {Net: "10.0.0.0", Mask: "255.0.0.0"}, {Net: "172.16.0.0", Mask: "255.240.0.0"}},
		Gateway:       " 192.168.1.1 ",
		RemoveDefault: true,
		UpdatedAt:     at,
	}}
	if err := s.SaveSettings(want); err != nil {
		t.Fatal(err)
	}
	// The caller's copy is not modified in place; the file holds normalized data.
	if len(want.FavoriteAdapters) != 3 || want.RouteWizardCombos[0].Name != " 客户现场分流 " {
		t.Errorf("SaveSettings modified the caller's settings: %+v", want)
	}
	loaded, err := s.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.FavoriteAdapters) != 2 || loaded.FavoriteAdapters[0] != "{AAAA-BBBB}" || loaded.FavoriteAdapters[1] != "CCDD-EEFF" {
		t.Errorf("favorites = %v", loaded.FavoriteAdapters)
	}
	if !loaded.IsFavorite("{aaaa-bbbb}") || loaded.IsFavorite("") {
		t.Errorf("favorite lookup by normalized GUID failed: %v", loaded.FavoriteAdapters)
	}
	if len(loaded.RouteWizardCombos) != 1 {
		t.Fatalf("combos = %+v", loaded.RouteWizardCombos)
	}
	c := loaded.RouteWizardCombos[0]
	if c.Name != "客户现场分流" || c.InternetGUID != "{WIFI-GUID}" || c.BusinessGUID != "{ETH-GUID}" ||
		c.Gateway != "192.168.1.1" || !c.RemoveDefault || !c.UpdatedAt.Equal(at) ||
		len(c.Networks) != 2 || c.Networks[0].Net != "10.0.0.0" || c.Networks[1].Mask != "255.240.0.0" {
		t.Errorf("combo = %+v", c)
	}
}

func TestSettingsBackwardCompatibleOptionalFields(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	// An older/hand-written file without version or combo fields, with an
	// unknown key a newer version might write, still loads.
	raw := `{"favorite_adapters":["guid-1"],"future_option":{"keep":true}}`
	if err := os.WriteFile(s.SettingsPath(), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != model.SettingsVersion || !got.IsFavorite("GUID-1") || len(got.RouteWizardCombos) != 0 {
		t.Errorf("loaded = %+v", got)
	}
	// Empty/whitespace file and null are not valid settings; null must not
	// silently look like a good file.
	if err := os.WriteFile(s.SettingsPath(), []byte("null"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadSettings(); err == nil {
		t.Error("null settings loaded without error")
	}
}

func TestSettingsCorruptBackupAndFailureProtection(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	s.now = func() time.Time { return time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC) }
	corrupt := []byte("{not json")
	if err := os.WriteFile(s.SettingsPath(), corrupt, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadSettings(); err == nil || !strings.Contains(err.Error(), "已备份为") {
		t.Fatalf("load corrupt = %v", err)
	}
	backup := filepath.Join(dir, "settings.json.bak-20261214-120000")
	got, err := os.ReadFile(backup)
	if err != nil || string(got) != string(corrupt) {
		t.Fatalf("backup = %q, %v", got, err)
	}
	// Saving over a corrupt file takes its own verified backup and succeeds.
	if err := s.SaveSettings(model.Settings{FavoriteAdapters: []string{"g1"}}); err != nil {
		t.Fatal(err)
	}
	if loaded, err := s.LoadSettings(); err != nil || !loaded.IsFavorite("g1") {
		t.Fatalf("after repair = %+v, %v", loaded, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "settings.json.bak-20261214-120000-1")); err != nil {
		t.Errorf("save did not keep an independent backup of the corrupt file: %v", err)
	}

	// A write failure leaves the existing file exactly as it was.
	before, err := os.ReadFile(s.SettingsPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(settingsPathTmp(s), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSettings(model.Settings{FavoriteAdapters: []string{"g2"}}); err == nil {
		t.Fatal("save succeeded with the temporary path occupied")
	}
	after, _ := os.ReadFile(s.SettingsPath())
	if string(after) != string(before) {
		t.Errorf("a failed save changed the old file: %q -> %q", before, after)
	}
	_ = os.RemoveAll(settingsPathTmp(s))
	if loaded, err := s.LoadSettings(); err != nil || !loaded.IsFavorite("g1") || loaded.IsFavorite("g2") {
		t.Errorf("state after failed save = %+v, %v", loaded, err)
	}

	// A corrupt file whose backup cannot be written is never overwritten.
	s.now = func() time.Time { return time.Date(2026, 12, 14, 13, 0, 0, 0, time.UTC) }
	if err := os.WriteFile(s.SettingsPath(), corrupt, 0o644); err != nil {
		t.Fatal(err)
	}
	var occupied []string
	for n := 0; n < settingsBackupAttempts; n++ {
		name := "settings.json.bak-20261214-130000"
		if n > 0 {
			name = name + "-" + itoaSmall(n)
		}
		path := filepath.Join(dir, name)
		if err := os.Mkdir(path, 0o755); err != nil {
			t.Fatal(err)
		}
		occupied = append(occupied, path)
	}
	if err := s.SaveSettings(model.Settings{FavoriteAdapters: []string{"g3"}}); err == nil || !strings.Contains(err.Error(), "已阻止覆盖") {
		t.Fatalf("save over unbackupable corrupt file = %v", err)
	}
	if now, _ := os.ReadFile(s.SettingsPath()); string(now) != string(corrupt) {
		t.Errorf("corrupt file was overwritten anyway: %q", now)
	}
	for _, path := range occupied {
		_ = os.Remove(path)
	}

	// A newer version is backed up and refused rather than downgraded.
	s.now = func() time.Time { return time.Date(2026, 12, 14, 14, 0, 0, 0, time.UTC) }
	newer := []byte(`{"version":99,"favorite_adapters":["g9"]}`)
	if err := os.WriteFile(s.SettingsPath(), newer, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadSettings(); err == nil || !strings.Contains(err.Error(), "高于") {
		t.Fatalf("newer version load = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "settings.json.bak-20261214-140000")); err != nil {
		t.Errorf("newer version backup missing: %v", err)
	}
}

func settingsPathTmp(s *Store) string { return s.SettingsPath() + ".tmp" }

func itoaSmall(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
