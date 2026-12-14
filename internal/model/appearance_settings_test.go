package model

import (
	"encoding/json"
	"testing"
)

func TestAppearanceNormalizeDefaultsAndAliases(t *testing.T) {
	if got := (AppearanceSettings{}).Normalize(); got != (AppearanceSettings{}) {
		t.Errorf("default appearance changed: %+v", got)
	}
	got := AppearanceSettings{Theme: "bogus", Density: "compact", FontScale: "large", Font: "yahei"}.Normalize()
	if got.Theme != "" || got.Density != AppearanceDensityCompact || got.FontScale != AppearanceFontScaleLarge || got.Font != AppearanceFontYaHei {
		t.Errorf("normalize = %+v", got)
	}
	if got.EffectiveTheme() != AppearanceThemeLight || got.EffectiveDensity() != AppearanceDensityCompact ||
		got.EffectiveFontScale() != AppearanceFontScaleLarge || got.EffectiveFont() != AppearanceFontYaHei {
		t.Errorf("effective = %+v", got)
	}
	for _, want := range []string{AppearanceThemeDark, AppearanceThemeSystem, AppearanceThemeHighContrast} {
		a := AppearanceSettings{Theme: want}.Normalize()
		if a.Theme != want || a.EffectiveTheme() != want {
			t.Errorf("theme %q normalized to %+v", want, a)
		}
	}
	if !(AppearanceSettings{Theme: AppearanceThemeLight}.Normalize().IsDefault()) {
		t.Error("explicit light is the default look but not reported as default")
	}
	if (AppearanceSettings{Theme: AppearanceThemeDark}).IsDefault() {
		t.Error("dark reported as default")
	}
}

func TestSettingsJSONPreservesUnknownFieldsAndAppearanceWindows(t *testing.T) {
	raw := []byte(`{
		"version": 1,
		"favorite_adapters": ["{AAAA}"],
		"profile_preferences": {"preferred": "office", "by_adapter": {"{AAAA}": "office"}},
		"recommendations": [{"profile": "办公室", "score": 3}],
		"appearance": {"theme": "dark", "density": "compact", "font_scale": "large", "font": "system"},
		"windows": {"main": {"x": 100, "y": 80, "width": 1200, "height": 760, "maximized": true}, "children": {"route": {"x": 40, "y": 50, "width": 900, "height": 700}}}
	}`)
	var s Settings
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	s.Normalize()
	if len(s.Extra) != 2 || len(s.Extra["profile_preferences"]) == 0 || len(s.Extra["recommendations"]) == 0 {
		t.Fatalf("unknown fields not preserved: %+v", s.Extra)
	}
	if s.AppearanceValue().EffectiveTheme() != AppearanceThemeDark || s.AppearanceValue().EffectiveDensity() != AppearanceDensityCompact ||
		s.AppearanceValue().EffectiveFont() != AppearanceFontSystem {
		t.Errorf("appearance = %+v", s.AppearanceValue())
	}
	w := s.WindowValue()
	if w.Main == nil || *w.Main != (WindowPlacement{X: 100, Y: 80, Width: 1200, Height: 760, Maximized: true}) {
		t.Errorf("main placement = %+v", w.Main)
	}
	if w.Children["route"] != (WindowPlacement{X: 40, Y: 50, Width: 900, Height: 700}) {
		t.Errorf("child placement = %+v", w.Children)
	}
	clone := s.Clone()
	clone.Windows.Children["route"] = WindowPlacement{X: 1, Y: 2, Width: 3, Height: 4}
	clone.Extra["profile_preferences"][0] = 'X'
	if s.Windows.Children["route"].X != 40 || s.Extra["profile_preferences"][0] == 'X' {
		t.Error("Clone shared windows or Extra memory")
	}
	out, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var back map[string]json.RawMessage
	if err := json.Unmarshal(out, &back); err != nil {
		t.Fatal(err)
	}
	if _, ok := back["profile_preferences"]; !ok {
		t.Errorf("profile_preferences dropped on marshal: %s", out)
	}
	if _, ok := back["recommendations"]; !ok {
		t.Errorf("recommendations dropped on marshal: %s", out)
	}
}

func TestWindowSettingsNormalizeDropsInvalid(t *testing.T) {
	w := WindowSettings{
		Main: &WindowPlacement{X: 1, Y: 2},
		Children: map[string]WindowPlacement{
			"ok":  {X: 0, Y: 0, Width: 500, Height: 400},
			"bad": {Width: 0, Height: 100},
			" ":   {Width: 300, Height: 200},
		},
	}
	w.Normalize()
	if w.Main != nil || len(w.Children) != 1 || w.Children["ok"].Width != 500 {
		t.Errorf("normalize windows = %+v", w)
	}
	s := Settings{Windows: &WindowSettings{}}
	s.Normalize()
	if s.Windows != nil {
		t.Errorf("empty windows section kept: %+v", s.Windows)
	}
}
