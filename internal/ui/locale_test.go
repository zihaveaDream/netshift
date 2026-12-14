package ui

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"netshift/internal/locale"
	"netshift/internal/model"
	"netshift/internal/store"
)

func resetLocaleForTest(t *testing.T) {
	t.Helper()
	setUILanguage(locale.Chinese)
	t.Cleanup(func() { setUILanguage(locale.Chinese) })
}

func newLocaleTestApp(t *testing.T, dir string) *App {
	t.Helper()
	return &App{store: store.New(dir), version: "test"}
}

func TestLocaleSwitchPersistsRepeatedlyAndKeepsOtherSections(t *testing.T) {
	resetLocaleForTest(t)
	dir := t.TempDir()
	st := store.New(dir)
	if err := st.SaveSettings(model.Settings{
		Appearance: &model.AppearanceSettings{Theme: model.AppearanceThemeDark},
		Extra:      map[string]json.RawMessage{"profile_preferences": json.RawMessage(`{"preferred":"office"}`)},
	}); err != nil {
		t.Fatal(err)
	}
	app := newLocaleTestApp(t, dir)
	app.localeEnsureLoaded()
	if app.Locale.Applied != locale.Chinese || app.Locale.Draft != locale.Chinese {
		t.Fatalf("default locale = %+v", app.Locale)
	}
	if got := tr("main.hardware.title"); got != "选择硬件" {
		t.Fatalf("default Chinese label = %q", got)
	}
	var titles []string
	app.Locale.setTitle = func(key, title string) { titles = append(titles, key+"="+title) }
	if err := app.localeSwitch(locale.English); err != nil {
		t.Fatalf("switch to English: %v", err)
	}
	if app.Locale.Applied != locale.English || app.Locale.Draft != locale.English || app.Locale.Err != "" {
		t.Fatalf("after English switch: %+v", app.Locale)
	}
	if currentUILanguage() != locale.English {
		t.Fatalf("active UI language = %q", currentUILanguage())
	}
	if got := tr("main.hardware.title"); got != "Adapter" {
		t.Errorf("English label = %q", got)
	}
	if got := app.localeWindowTitle("toolbox", "工具箱 - NetShift"); got != "Toolbox - NetShift" {
		t.Errorf("English toolbox title = %q", got)
	}
	if len(titles) == 0 || titles[len(titles)-1] != "main=NetShift · Network Configuration Toolbox" {
		t.Errorf("title updates = %v", titles)
	}
	if !strings.Contains(app.statusText(), "Interface language") {
		t.Errorf("status after switch = %q", app.statusText())
	}
	loaded, err := st.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if got := store.LocaleFromSettings(loaded).EffectiveLanguage(); got != locale.English {
		t.Errorf("persisted locale = %q", got)
	}
	if loaded.AppearanceValue().EffectiveTheme() != model.AppearanceThemeDark {
		t.Errorf("appearance lost: %+v", loaded.AppearanceValue())
	}
	if !bytes.Contains(loaded.Extra["profile_preferences"], []byte("office")) {
		t.Errorf("unknown section lost: %s", loaded.Extra["profile_preferences"])
	}
	if app.Overview.Settings.AppearanceValue().EffectiveTheme() != model.AppearanceThemeDark {
		t.Errorf("in-memory settings lost appearance: %+v", app.Overview.Settings.AppearanceValue())
	}

	// Repeated switching in both directions stays consistent and persists the
	// last choice, without touching appearance or unknown sections.
	for i, want := range []string{locale.Chinese, locale.English, locale.Chinese, locale.English, locale.Chinese} {
		if err := app.localeSwitch(want); err != nil {
			t.Fatalf("round %d switch to %s: %v", i, want, err)
		}
		if app.Locale.Applied != want || currentUILanguage() != want {
			t.Fatalf("round %d: state=%+v ui=%q", i, app.Locale, currentUILanguage())
		}
		loaded, err := st.LoadLocaleSettings()
		if err != nil || loaded.EffectiveLanguage() != want {
			t.Fatalf("round %d persisted=%+v err=%v", i, loaded, err)
		}
		if tr("main.hardware.title") != locale.Text(want, "main.hardware.title") {
			t.Fatalf("round %d label did not follow language", i)
		}
	}
	// Selecting the active language again is a no-op that writes nothing and
	// clears a previous error.
	before, err := os.ReadFile(st.SettingsPath())
	if err != nil {
		t.Fatal(err)
	}
	app.Locale.Err = "stale"
	if err := app.localeSwitch(locale.Chinese); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(st.SettingsPath())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) || app.Locale.Err != "" {
		t.Errorf("same-language switch wrote the file or kept the error: err=%q", app.Locale.Err)
	}
	if !strings.Contains(string(after), `"appearance"`) || !strings.Contains(string(after), `"profile_preferences"`) {
		t.Errorf("settings.json lost sections: %s", after)
	}
}

func TestLocaleEnsureLoadedReadsSavedLanguageAndTitles(t *testing.T) {
	resetLocaleForTest(t)
	dir := t.TempDir()
	st := store.New(dir)
	if err := st.SaveLocaleSettings(store.LocaleSettings{Language: locale.English}); err != nil {
		t.Fatal(err)
	}
	app := newLocaleTestApp(t, dir)
	var titles []string
	app.Locale.setTitle = func(key, title string) { titles = append(titles, key+"="+title) }
	app.localeEnsureLoaded()
	if app.Locale.Applied != locale.English || app.Locale.Draft != locale.English || app.Locale.Err != "" {
		t.Fatalf("loaded locale = %+v", app.Locale)
	}
	if currentUILanguage() != locale.English {
		t.Fatalf("UI language = %q", currentUILanguage())
	}
	if len(titles) != 1 || titles[0] != "main=NetShift · Network Configuration Toolbox" {
		t.Errorf("startup title = %v", titles)
	}
	// A second load is a no-op and does not re-read or re-title.
	app.localeEnsureLoaded()
	if len(titles) != 1 {
		t.Errorf("titles after second ensure = %v", titles)
	}
	if err := app.localeSwitch(locale.Chinese); err != nil {
		t.Fatal(err)
	}
	app2 := newLocaleTestApp(t, dir)
	app2.localeEnsureLoaded()
	if app2.Locale.Applied != locale.Chinese || currentUILanguage() != locale.Chinese {
		t.Errorf("reloaded app locale = %+v ui=%q", app2.Locale, currentUILanguage())
	}
	if got := app2.localeWindowTitle("toolbox", "工具箱 - NetShift"); got != "工具箱 - NetShift" {
		t.Errorf("Chinese toolbox title = %q", got)
	}
	// A key without a catalog entry keeps the window's original title.
	if got := app2.localeWindowTitle("unknown-window", "原始标题 - NetShift"); got != "原始标题 - NetShift" {
		t.Errorf("missing title key = %q", got)
	}
}

func TestLocaleSwitchSaveFailureKeepsOldLanguageAndFile(t *testing.T) {
	resetLocaleForTest(t)
	dir := t.TempDir()
	app := newLocaleTestApp(t, dir)
	app.localeEnsureLoaded()
	if err := app.localeSwitch(locale.English); err != nil {
		t.Fatal(err)
	}
	if app.Locale.Applied != locale.English || currentUILanguage() != locale.English {
		t.Fatalf("setup failed: %+v", app.Locale)
	}
	// Make the next save fail with a settings file from a newer layout. The
	// old language, its title and the tray text must stay in place.
	newer := append([]byte{0xEF, 0xBB, 0xBF}, []byte(`{"version":99,"locale":{"language":"en"}}`)...)
	if err := os.WriteFile(app.store.SettingsPath(), newer, 0o644); err != nil {
		t.Fatal(err)
	}
	var titles []string
	app.Locale.setTitle = func(key, title string) { titles = append(titles, key+"="+title) }
	if err := app.localeSwitch(locale.Chinese); err == nil {
		t.Fatal("switch succeeded although the settings file is newer")
	}
	if app.Locale.Applied != locale.English || app.Locale.Draft != locale.English {
		t.Errorf("failed save changed applied/draft: %+v", app.Locale)
	}
	if currentUILanguage() != locale.English {
		t.Errorf("failed save changed UI language: %q", currentUILanguage())
	}
	if tr("main.hardware.title") != "Adapter" {
		t.Errorf("UI text changed after failed save: %q", tr("main.hardware.title"))
	}
	if app.Locale.Err == "" || !strings.Contains(app.statusText(), "Failed to save interface language") {
		t.Errorf("failure not reported: err=%q status=%q", app.Locale.Err, app.statusText())
	}
	if len(titles) != 0 {
		t.Errorf("failed save retitled windows: %v", titles)
	}
	after, err := os.ReadFile(app.store.SettingsPath())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, newer) {
		t.Errorf("failed save changed settings.json:\n got %q\nwant %q", after, newer)
	}
}

func TestLocaleFormatPlaceholderInStatusAndResources(t *testing.T) {
	resetLocaleForTest(t)
	dir := t.TempDir()
	app := newLocaleTestApp(t, dir)
	app.localeEnsureLoaded()
	if got := trf("main.draft.pending", map[string]string{"count": "2"}); got != "2 项待确认" {
		t.Errorf("Chinese placeholder = %q", got)
	}
	if err := app.localeSwitch(locale.English); err != nil {
		t.Fatal(err)
	}
	if got := trf("main.draft.pending", map[string]string{"count": "2"}); got != "2 pending" {
		t.Errorf("English placeholder = %q", got)
	}
	if got := tr("no.such.key"); got != "no.such.key" {
		t.Errorf("missing key fallback = %q", got)
	}
}
