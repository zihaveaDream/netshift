package store

import (
	"bytes"
	"encoding/json"
	"os"
	"sync"
	"testing"

	"netshift/internal/locale"
	"netshift/internal/model"
)

func TestLocaleFromSettingsDefaultAliasesAndExtraFields(t *testing.T) {
	empty := LocaleFromSettings(model.Settings{})
	if empty.EffectiveLanguage() != locale.Chinese {
		t.Errorf("missing locale = %q, want Chinese", empty.EffectiveLanguage())
	}
	cases := map[string]string{
		"":           locale.Chinese,
		"zh":         locale.Chinese,
		"zh-Hans-CN": locale.Chinese,
		"en":         locale.English,
		"en-US":      locale.English,
		"fr":         locale.Chinese,
	}
	for input, want := range cases {
		got := LocaleSettings{Language: input}.Normalize().EffectiveLanguage()
		if got != want {
			t.Errorf("Normalize(%q) = %q, want %q", input, got, want)
		}
	}
	var settings model.Settings
	if err := json.Unmarshal([]byte(`{"version":2,"locale":{"language":"en","future":true}}`), &settings); err != nil {
		t.Fatal(err)
	}
	if got := LocaleFromSettings(settings).EffectiveLanguage(); got != locale.English {
		t.Errorf("stored English = %q", got)
	}
	// Updating the language keeps unknown fields inside the locale section.
	ApplyLocaleSettings(&settings, locale.Chinese)
	var doc map[string]any
	if err := json.Unmarshal(settings.Extra[LocaleSectionKey], &doc); err != nil {
		t.Fatal(err)
	}
	if doc["language"] != locale.Chinese || doc["future"] != true {
		t.Errorf("locale section after update = %v", doc)
	}
	// A malformed locale section reads as the default and is replaced cleanly.
	settings.Extra[LocaleSectionKey] = json.RawMessage(`"not an object"`)
	if got := LocaleFromSettings(settings).EffectiveLanguage(); got != locale.Chinese {
		t.Errorf("malformed locale = %q", got)
	}
	ApplyLocaleSettings(&settings, locale.English)
	if got := LocaleFromSettings(settings).EffectiveLanguage(); got != locale.English {
		t.Errorf("repaired locale = %q", got)
	}
	if got := LocaleFromSettings(model.Settings{Extra: map[string]json.RawMessage{LocaleSectionKey: json.RawMessage(`{"language":5}`)}}).EffectiveLanguage(); got != locale.Chinese {
		t.Errorf("numeric language = %q", got)
	}
}

func TestLocaleSettingsPersistPreservesOtherSectionsAndFile(t *testing.T) {
	dir := t.TempDir()
	st := New(dir)
	initial := model.Settings{
		FavoriteAdapters:  []string{"GUID-1"},
		RouteWizardCombos: []model.RouteWizardCombo{{Name: "办公室", Gateway: "192.168.1.1"}},
		Appearance:        &model.AppearanceSettings{Theme: model.AppearanceThemeDark, Density: model.AppearanceDensityCompact},
		Windows:           &model.WindowSettings{Main: &model.WindowPlacement{X: 10, Y: 20, Width: 1100, Height: 700}},
		Extra: map[string]json.RawMessage{
			"profile_preferences": json.RawMessage(`{"preferred":"office"}`),
			"recommendations":     json.RawMessage(`[{"profile":"办公室","score":5}]`),
		},
	}
	if err := st.SaveSettings(initial); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveLocaleSettings(LocaleSettings{Language: "en-US"}); err != nil {
		t.Fatal(err)
	}
	loaded, err := st.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if got := LocaleFromSettings(loaded).EffectiveLanguage(); got != locale.English {
		t.Fatalf("locale after save = %q", got)
	}
	if loaded.AppearanceValue().EffectiveTheme() != model.AppearanceThemeDark ||
		loaded.AppearanceValue().EffectiveDensity() != model.AppearanceDensityCompact {
		t.Errorf("appearance changed: %+v", loaded.AppearanceValue())
	}
	if len(loaded.FavoriteAdapters) != 1 || loaded.FavoriteAdapters[0] != "GUID-1" {
		t.Errorf("favorites changed: %v", loaded.FavoriteAdapters)
	}
	if len(loaded.RouteWizardCombos) != 1 || loaded.RouteWizardCombos[0].Name != "办公室" {
		t.Errorf("combos changed: %+v", loaded.RouteWizardCombos)
	}
	w := loaded.WindowValue()
	if w.Main == nil || w.Main.Width != 1100 || w.Main.X != 10 {
		t.Errorf("windows changed: %+v", w.Main)
	}
	if string(loaded.Extra["profile_preferences"]) == "" || !bytes.Contains(loaded.Extra["profile_preferences"], []byte("office")) {
		t.Errorf("profile_preferences lost: %s", loaded.Extra["profile_preferences"])
	}
	if !bytes.Contains(loaded.Extra["recommendations"], []byte("办公室")) {
		t.Errorf("recommendations lost: %s", loaded.Extra["recommendations"])
	}
	// The locale lives in its own settings.json subsection, and saving it
	// uses the same checksummed atomic document as the other sections.
	raw, err := os.ReadFile(st.SettingsPath())
	if err != nil {
		t.Fatal(err)
	}
	var file map[string]json.RawMessage
	if err := json.Unmarshal(bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF}), &file); err != nil {
		t.Fatalf("settings.json is not JSON: %v", err)
	}
	if _, ok := file["locale"]; !ok {
		t.Fatalf("settings.json has no locale subsection: %s", raw)
	}
	if _, ok := file["appearance"]; !ok {
		t.Fatalf("settings.json lost appearance: %s", raw)
	}
	if got := LocaleFromSettings(loaded); got.Normalize().Language != locale.English {
		t.Errorf("loaded locale = %+v", got)
	}

	// Saving the default Chinese language keeps every other field too.
	if err := st.SaveLocaleSettings(LocaleSettings{Language: "zh_cn"}); err != nil {
		t.Fatal(err)
	}
	loaded, err = st.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if got := LocaleFromSettings(loaded).EffectiveLanguage(); got != locale.Chinese {
		t.Errorf("locale after switching back = %q", got)
	}
	if loaded.AppearanceValue().EffectiveTheme() != model.AppearanceThemeDark || len(loaded.FavoriteAdapters) != 1 ||
		!bytes.Contains(loaded.Extra["recommendations"], []byte("办公室")) {
		t.Errorf("sections lost after switching back: %+v extra=%v", loaded, loaded.Extra)
	}
	if direct, err := st.LoadLocaleSettings(); err != nil || direct.EffectiveLanguage() != locale.Chinese {
		t.Errorf("LoadLocaleSettings = %+v err=%v", direct, err)
	}
}

func TestLocaleSettingsSharedLockWithConcurrentWriters(t *testing.T) {
	dir := t.TempDir()
	first, second := New(dir), New(dir)
	if err := first.SaveSettings(model.Settings{Appearance: &model.AppearanceSettings{Theme: model.AppearanceThemeSystem}}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 41)
	for i := 0; i < 20; i++ {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			lang := LocaleSettings{Language: locale.English}
			if i%2 == 1 {
				lang.Language = locale.Chinese
			}
			errs <- first.SaveLocaleSettings(lang)
		}(i)
		go func(i int) {
			defer wg.Done()
			_, err := second.UpdateSettings(func(settings *model.Settings) {
				prefs := map[string]any{"writer": i}
				raw, _ := json.Marshal(prefs)
				if settings.Extra == nil {
					settings.Extra = map[string]json.RawMessage{}
				}
				settings.Extra["profile_preferences"] = raw
			})
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent update failed: %v", err)
		}
	}
	loaded, err := first.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.AppearanceValue().EffectiveTheme() != model.AppearanceThemeSystem {
		t.Errorf("appearance lost under concurrent updates: %+v", loaded.AppearanceValue())
	}
	if _, ok := loaded.Extra["profile_preferences"]; !ok {
		t.Errorf("profile_preferences lost under concurrent updates: %v", loaded.Extra)
	}
	if _, ok := loaded.Extra[LocaleSectionKey]; !ok {
		t.Errorf("locale lost under concurrent updates: %v", loaded.Extra)
	}
	if got := LocaleFromSettings(loaded).EffectiveLanguage(); got != locale.Chinese && got != locale.English {
		t.Errorf("locale has an unexpected value %q", got)
	}
}

func TestLocaleSettingsSaveFailureKeepsOldFileAndState(t *testing.T) {
	dir := t.TempDir()
	st := New(dir)
	if err := st.SaveLocaleSettings(LocaleSettings{Language: locale.English}); err != nil {
		t.Fatal(err)
	}
	// A file written by a newer layout is refused without a backup or write.
	newer := []byte{0xEF, 0xBB, 0xBF}
	newer = append(newer, []byte(`{"version":99,"locale":{"language":"en"}}`)...)
	if err := os.WriteFile(st.SettingsPath(), newer, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveLocaleSettings(LocaleSettings{Language: locale.Chinese}); err == nil {
		t.Fatal("saving into a newer settings layout succeeded")
	}
	after, err := os.ReadFile(st.SettingsPath())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, newer) {
		t.Errorf("settings file changed after failed locale save:\n got %q\nwant %q", after, newer)
	}
	loaded, err := st.LoadLocaleSettings()
	if err == nil {
		t.Errorf("LoadLocaleSettings on newer layout returned no error: %+v", loaded)
	}
	if loaded.EffectiveLanguage() != locale.Chinese {
		t.Errorf("failed load should read as the default Chinese, got %q", loaded.EffectiveLanguage())
	}
	// An unreadable file is also left untouched and reported.
	dir2 := t.TempDir()
	st2 := New(dir2)
	if err := os.WriteFile(st2.SettingsPath(), []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A corrupt file is backed up and refused for partial updates.
	if err := st2.SaveLocaleSettings(LocaleSettings{Language: locale.English}); err == nil {
		t.Fatal("saving a locale into a corrupt settings file succeeded")
	}
	raw, err := os.ReadFile(st2.SettingsPath())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, []byte("{broken")) || bytes.Contains(raw, []byte(`"locale"`)) {
		t.Errorf("failed locale save changed the corrupt file: %s", raw)
	}
}
