package store

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"netshift/internal/model"
)

func TestSettingsAppearanceAccentWeightRoundTripAndOldFiles(t *testing.T) {
	s := New(t.TempDir())
	in := model.Settings{
		FavoriteAdapters: []string{"guid-accent"},
		Appearance: &model.AppearanceSettings{
			Theme:  model.AppearanceThemeDark,
			Accent: model.AppearanceAccentTeal,
			Weight: model.AppearanceWeightStrong,
			Font:   model.AppearanceFontSerif,
		},
		Extra: map[string]json.RawMessage{
			"profile_preferences": json.RawMessage(`{"preferred":"office"}`),
		},
	}
	if err := s.SaveSettings(in); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	a := got.AppearanceValue()
	if a.Theme != model.AppearanceThemeDark || a.Accent != model.AppearanceAccentTeal ||
		a.Weight != model.AppearanceWeightStrong || a.Font != model.AppearanceFontSerif {
		t.Fatalf("appearance round trip = %+v", a)
	}
	if !got.IsFavorite("GUID-ACCENT") {
		t.Fatalf("favorite lost: %+v", got.FavoriteAdapters)
	}
	if len(got.Extra) != 1 || !strings.Contains(string(got.Extra["profile_preferences"]), "office") {
		t.Fatalf("unknown fields lost: %+v", got.Extra)
	}
	raw, err := os.ReadFile(s.SettingsPath())
	if err != nil {
		t.Fatal(err)
	}
	var written struct {
		Appearance map[string]string `json:"appearance"`
	}
	if err := json.Unmarshal(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf}), &written); err != nil {
		t.Fatal(err)
	}
	if written.Appearance["accent"] != "teal" || written.Appearance["weight"] != "strong" {
		t.Fatalf("accent/weight not persisted: %s", raw)
	}

	// 旧版本文件没有 accent / weight 字段时仍按默认钴蓝、重点加粗读取。
	oldDir := t.TempDir()
	oldStore := New(oldDir)
	old := []byte(`{"version":2,"favorite_adapters":["G1"],"appearance":{"theme":"dark","density":"compact","font_scale":"large","font":"system"}}`)
	if err := os.WriteFile(oldStore.SettingsPath(), old, 0o644); err != nil {
		t.Fatal(err)
	}
	oldGot, err := oldStore.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	oa := oldGot.AppearanceValue()
	if oa.EffectiveTheme() != model.AppearanceThemeDark || oa.EffectiveDensity() != model.AppearanceDensityCompact ||
		oa.EffectiveFontScale() != model.AppearanceFontScaleLarge || oa.EffectiveFont() != model.AppearanceFontSystem ||
		oa.EffectiveAccent() != model.AppearanceAccentBlue || oa.EffectiveWeight() != model.AppearanceWeightNormal {
		t.Fatalf("old appearance read = %+v", oa)
	}
	if !oldGot.IsFavorite("G1") {
		t.Fatalf("old favorite lost: %+v", oldGot.FavoriteAdapters)
	}
}

func TestSettingsDocumentPreservesUnknownAppearanceKeysWithoutRestoringOwnedOnes(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	raw := []byte(`{"version":2,"appearance":{"theme":"dark","accent":"violet","weight":"strong","future_appearance":"keep"},"profile_preferences":{"preferred":"office"}}`)
	if err := os.WriteFile(s.SettingsPath(), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	// 保存新外观时 accent/weight 属于本版本已知字段，重置后不能被旧值带回；
	// 同一分区里的未来字段仍须保留。
	if err := s.SaveSettings(model.Settings{Appearance: &model.AppearanceSettings{Theme: model.AppearanceThemeDark}}); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if a := got.AppearanceValue(); a.Accent != "" || a.Weight != "" || a.EffectiveAccent() != model.AppearanceAccentBlue || a.EffectiveWeight() != model.AppearanceWeightNormal {
		t.Fatalf("owned accent/weight restored from old file: %+v", a)
	}
	file, err := os.ReadFile(s.SettingsPath())
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(bytes.TrimPrefix(file, []byte{0xef, 0xbb, 0xbf}), &doc); err != nil {
		t.Fatal(err)
	}
	var appearance map[string]json.RawMessage
	if err := json.Unmarshal(doc["appearance"], &appearance); err != nil {
		t.Fatal(err)
	}
	if string(appearance["future_appearance"]) != `"keep"` {
		t.Fatalf("future appearance field lost: %s", file)
	}
	if _, ok := appearance["accent"]; ok {
		t.Fatalf("stale accent copied back: %s", file)
	}
	if _, ok := appearance["weight"]; ok {
		t.Fatalf("stale weight copied back: %s", file)
	}
	if !strings.Contains(string(file), "office") {
		t.Fatalf("other preferences lost: %s", file)
	}
}
