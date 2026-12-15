package ui

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/store"
)

func resetAppearanceForTest(t *testing.T) {
	t.Helper()
	applyAppearanceTokens(model.AppearanceSettings{}, false, false)
	t.Cleanup(func() { applyAppearanceTokens(model.AppearanceSettings{}, false, false) })
}

// newAppearanceTestApp creates an app whose native theme source is recorded
// locally instead of calling into mygo's main-thread loop (which is not
// running in unit tests).
func newAppearanceTestApp(t *testing.T, dir string) *App {
	t.Helper()
	app := New(dir, "test")
	app.Appearance.setNativeSource = func(string) {}
	t.Cleanup(func() { delete(mainWindowFitStates, app) })
	return app
}

// 只用英文和数字，避免中文回退字体掩盖输入框仍在使用 Consolas 的问题。
func TestAddressInputFollowsFontChoice(t *testing.T) {
	resetAppearanceForTest(t)
	value := "WiFi-ABCxyz 0123456789"
	view := func(c *ui.Context) {
		useTheme(c)
		monoField(c, &value, 280)
	}
	tt := ui.NewTester(view, 280, 36)
	for _, choice := range []string{model.AppearanceFontYaHei, model.AppearanceFontMono, model.AppearanceFontYaHei, model.AppearanceFontSystem} {
		applyAppearanceTokens(model.AppearanceSettings{Font: choice}, false, false)
		tt.Frame()
		want := monoFont
		if choice == model.AppearanceFontYaHei {
			want = activeFontFamily
		}
		ref := ui.NewTester(func(c *ui.Context) {
			useTheme(c)
			textField(c, &value, 280).Font(want).FontFeatures("tnum")
		}, 280, 36)
		if !bytes.Equal(tt.Image().Pix, ref.Image().Pix) {
			t.Errorf("字体选项 %s：输入框中的字母和数字未按 %s 绘制", choice, want)
		}
	}
}

func TestAppearanceTokensModesAndRepeatedSwitching(t *testing.T) {
	resetAppearanceForTest(t)
	lightBg := colBackground
	lightCode := colCodeBg
	if lightBg != ui.Hex("#f2f5fa") || lightCode == lightBg {
		t.Fatalf("default light tokens changed: bg=%v code=%v", lightBg, lightCode)
	}
	if rowH != 30 || buttonH != 30 || bodySize != 14 || hintSize != 12 || titleSize != 16 || unit != 4 {
		t.Fatalf("default geometry changed: rowH=%v buttonH=%v body=%v hint=%v title=%v unit=%v", rowH, buttonH, bodySize, hintSize, titleSize, unit)
	}

	applyAppearanceTokens(model.AppearanceSettings{Theme: model.AppearanceThemeDark}, false, false)
	if !activePalette.Dark || !cachedTheme.Dark || colBackground == lightBg || colCodeBg == colBackground {
		t.Errorf("dark tokens wrong: bg=%v code=%v dark=%v", colBackground, colCodeBg, cachedTheme.Dark)
	}
	applyAppearanceTokens(model.AppearanceSettings{Theme: model.AppearanceThemeHighContrast}, false, false)
	if colBackground != ui.Hex("#ffffff") || colBorder != ui.Hex("#000000") || colCodeBg != ui.Hex("#000000") || colCodeBg == colBackground {
		t.Errorf("high contrast tokens wrong: bg=%v border=%v code=%v", colBackground, colBorder, colCodeBg)
	}
	// System follows dark/light and system high contrast.
	applyAppearanceTokens(model.AppearanceSettings{Theme: model.AppearanceThemeSystem}, true, false)
	if !activePalette.Dark {
		t.Error("system dark did not pick dark palette")
	}
	applyAppearanceTokens(model.AppearanceSettings{Theme: model.AppearanceThemeSystem}, false, true)
	if colBackground != ui.Hex("#ffffff") || colBorder != ui.Hex("#000000") {
		t.Errorf("system high contrast not picked: bg=%v border=%v", colBackground, colBorder)
	}
	applyAppearanceTokens(model.AppearanceSettings{Theme: model.AppearanceThemeSystem}, false, false)
	if colBackground != lightBg || activePalette.Dark {
		t.Error("system light did not pick light palette")
	}

	// Compact and large text change layout tokens; standard/large combine.
	applyAppearanceTokens(model.AppearanceSettings{Density: model.AppearanceDensityCompact}, false, false)
	if rowH != 26 || buttonH != 26 || panelHeaderH != 32 || windowPad != 10 || bodySize != 14 {
		t.Errorf("compact tokens = rowH %v buttonH %v header %v pad %v body %v", rowH, buttonH, panelHeaderH, windowPad, bodySize)
	}
	applyAppearanceTokens(model.AppearanceSettings{FontScale: model.AppearanceFontScaleLarge}, false, false)
	if bodySize != 15.5 || hintSize != 13.5 || titleSize != 18 || rowH != 36 {
		t.Errorf("large tokens = body %v hint %v title %v rowH %v", bodySize, hintSize, titleSize, rowH)
	}
	applyAppearanceTokens(model.AppearanceSettings{Density: model.AppearanceDensityCompact, FontScale: model.AppearanceFontScaleLarge}, false, false)
	if rowH != 32 || buttonH != 32 {
		t.Errorf("compact+large = rowH %v buttonH %v", rowH, buttonH)
	}
	// Every font option maps to a real family; default keeps the existing one.
	applyAppearanceTokens(model.AppearanceSettings{Font: model.AppearanceFontSystem}, false, false)
	if !strings.Contains(activeFontFamily, "system-ui") || !strings.Contains(cachedTheme.Font, "system-ui") {
		t.Errorf("system font not applied: %q / %q", activeFontFamily, cachedTheme.Font)
	}
	applyAppearanceTokens(model.AppearanceSettings{Font: model.AppearanceFontYaHei}, false, false)
	if !strings.Contains(activeFontFamily, "Microsoft YaHei UI") {
		t.Errorf("yahei font = %q", activeFontFamily)
	}
	applyAppearanceTokens(model.AppearanceSettings{Font: model.AppearanceFontMono}, false, false)
	if activeFontFamily != monoFont {
		t.Errorf("mono font = %q", activeFontFamily)
	}
	// Switching back restores the exact original light standard tokens.
	applyAppearanceTokens(model.AppearanceSettings{}, false, false)
	if colBackground != lightBg || colCodeBg != lightCode || rowH != 30 || buttonH != 30 || bodySize != 14 || hintSize != 12 || titleSize != 16 || unit != 4 {
		t.Errorf("switching back changed defaults: bg=%v code=%v rowH=%v body=%v", colBackground, colCodeBg, rowH, bodySize)
	}
	if !strings.Contains(activeFontFamily, "system-ui") || !strings.Contains(activeFontFamily, "Segoe UI") || strings.Contains(activeFontFamily, "Noto Serif SC") {
		t.Errorf("default font not restored: %q", activeFontFamily)
	}
}

func TestAppearanceViewPreviewApplyPersistAndRestoreDefaults(t *testing.T) {
	resetAppearanceForTest(t)
	dir := t.TempDir()
	st := store.New(dir)
	initial := model.Settings{
		FavoriteAdapters:  []string{"guid-1"},
		RouteWizardCombos: []model.RouteWizardCombo{{Name: "办公室", Gateway: "192.168.1.1"}},
		Windows:           &model.WindowSettings{Main: &model.WindowPlacement{X: 10, Y: 20, Width: 1100, Height: 700}},
		Extra: map[string]json.RawMessage{
			"profile_preferences": json.RawMessage(`{"preferred":"office"}`),
			"recommendations":     json.RawMessage(`[{"profile":"办公室","score":5}]`),
		},
	}
	if err := st.SaveSettings(initial); err != nil {
		t.Fatal(err)
	}
	app := newAppearanceTestApp(t, dir)
	app.Appearance.probeSystem = func() (bool, bool) { return true, false }
	if err := app.LoadAppearance(); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(app.AppearanceView, 820, 1100)
	assertHoverHelp(t, tt, "外观预览说明", "选择后立即更新预览", "所有窗口使用新的外观")
	if !tt.HasText("外观预览") || !tt.HasText("超长名称预览") {
		t.Fatalf("preview missing: %v", tt.Texts())
	}
	if err := tt.Click("深色"); err != nil {
		t.Fatalf("click dark: %v", err)
	}
	if err := tt.Click("紧凑"); err != nil {
		t.Fatalf("click compact: %v", err)
	}
	if err := tt.Click("大字体"); err != nil {
		t.Fatalf("click large: %v", err)
	}
	if err := tt.Click("系统 UI"); err != nil {
		t.Fatalf("click system font: %v", err)
	}
	tt.Frame()
	if app.Appearance.Draft.EffectiveTheme() != model.AppearanceThemeDark ||
		app.Appearance.Draft.EffectiveDensity() != model.AppearanceDensityCompact ||
		app.Appearance.Draft.EffectiveFontScale() != model.AppearanceFontScaleLarge ||
		app.Appearance.Draft.EffectiveFont() != model.AppearanceFontSystem {
		t.Fatalf("draft after clicks = %+v", app.Appearance.Draft)
	}
	// Draft selection previews only; applied tokens are still the light default.
	if activePalette.Dark {
		t.Fatal("preview changed applied tokens before 应用并保存")
	}
	if p, _, _ := app.appearancePreview(); !p.Dark || p.CodeBg == p.Background {
		t.Errorf("draft preview palette not dark/distinct: %+v", p)
	}
	if err := tt.Click("应用并保存"); err != nil {
		t.Fatalf("click apply: %v", err)
	}
	if !activePalette.Dark || rowH != 32 || bodySize != 15.5 || !strings.Contains(activeFontFamily, "system-ui") {
		t.Errorf("applied tokens = dark %v rowH %v body %v font %q", activePalette.Dark, rowH, bodySize, activeFontFamily)
	}
	loaded, err := st.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.AppearanceValue().EffectiveTheme() != model.AppearanceThemeDark ||
		loaded.AppearanceValue().EffectiveDensity() != model.AppearanceDensityCompact ||
		loaded.AppearanceValue().EffectiveFontScale() != model.AppearanceFontScaleLarge ||
		loaded.AppearanceValue().EffectiveFont() != model.AppearanceFontSystem {
		t.Errorf("persisted appearance = %+v", loaded.AppearanceValue())
	}
	if !loaded.IsFavorite("GUID-1") || len(loaded.RouteWizardCombos) != 1 || loaded.RouteWizardCombos[0].Name != "办公室" {
		t.Errorf("existing settings lost: %+v", loaded)
	}
	if len(loaded.Extra) != 2 || !strings.Contains(string(loaded.Extra["profile_preferences"]), "office") {
		t.Errorf("unknown fields lost: %+v", loaded.Extra)
	}
	if loaded.WindowValue().Main == nil || loaded.WindowValue().Main.Width != 1100 {
		t.Errorf("window settings lost: %+v", loaded.WindowValue())
	}
	// Restore defaults persists the default look while keeping everything else.
	tt.Frame()
	if err := tt.Click("恢复默认"); err != nil {
		t.Fatalf("click restore defaults: %v", err)
	}
	if activePalette.Dark || rowH != 30 || buttonH != 30 || bodySize != 14 || hintSize != 12 || !strings.Contains(activeFontFamily, "system-ui") || strings.Contains(activeFontFamily, "Noto Serif SC") {
		t.Errorf("defaults not restored: dark=%v rowH=%v body=%v font=%q", activePalette.Dark, rowH, bodySize, activeFontFamily)
	}
	loaded, err = st.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.AppearanceValue().IsDefault() || loaded.Appearance != nil {
		t.Errorf("default appearance not saved cleanly: %+v", loaded.Appearance)
	}
	if !loaded.IsFavorite("GUID-1") || len(loaded.Extra) != 2 || loaded.WindowValue().Main == nil || loaded.WindowValue().Main.Width != 1100 {
		t.Errorf("restore defaults dropped other settings: %+v", loaded)
	}
}

func TestAppearanceSaveFailureKeepsPreviousLookAndDraft(t *testing.T) {
	resetAppearanceForTest(t)
	app := newAppearanceTestApp(t, t.TempDir())
	if err := app.LoadAppearance(); err != nil {
		t.Fatal(err)
	}
	app.Appearance.Draft = model.AppearanceSettings{Theme: model.AppearanceThemeDark}
	if err := os.Mkdir(app.store.SettingsPath()+".tmp", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := app.appearanceApplyDraft(); err == nil {
		t.Fatal("apply succeeded with temporary path occupied")
	}
	if activePalette.Dark || app.Appearance.Applied.Theme != "" || app.Appearance.Draft.Theme != model.AppearanceThemeDark {
		t.Errorf("failed apply changed state: activeDark=%v applied=%+v draft=%+v", activePalette.Dark, app.Appearance.Applied, app.Appearance.Draft)
	}
	if !strings.Contains(app.statusText(), "外观保存失败") {
		t.Errorf("status = %q", app.statusText())
	}
	_ = os.RemoveAll(app.store.SettingsPath() + ".tmp")
	// Restore defaults failure also leaves the previous draft/applied intact.
	app.Appearance.Draft = model.AppearanceSettings{Theme: model.AppearanceThemeDark}
	app.Appearance.Applied = model.AppearanceSettings{Theme: model.AppearanceThemeDark}
	applyAppearanceTokens(app.Appearance.Applied, false, false)
	_ = os.Mkdir(app.store.SettingsPath()+".tmp", 0o755)
	if err := app.appearanceRestoreDefaults(); err == nil {
		t.Fatal("restore defaults succeeded with temporary path occupied")
	}
	if app.Appearance.Draft.EffectiveTheme() != model.AppearanceThemeDark || app.Appearance.Applied.EffectiveTheme() != model.AppearanceThemeDark || !activePalette.Dark {
		t.Errorf("failed restore changed state: draft=%+v applied=%+v dark=%v", app.Appearance.Draft, app.Appearance.Applied, activePalette.Dark)
	}
}

func TestAppearanceFollowsSystemThemeChangesOnlyWhenSelected(t *testing.T) {
	resetAppearanceForTest(t)
	app := newAppearanceTestApp(t, t.TempDir())
	dark := true
	hc := false
	app.Appearance.probeSystem = func() (bool, bool) { return dark, hc }
	if err := app.LoadAppearance(); err != nil {
		t.Fatal(err)
	}
	app.Appearance.Draft = model.AppearanceSettings{Theme: model.AppearanceThemeSystem}
	if err := app.appearanceApplyDraft(); err != nil {
		t.Fatal(err)
	}
	if !activePalette.Dark {
		t.Fatal("system dark was not applied")
	}
	dark = false
	app.onSystemAppearanceChanged()
	if activePalette.Dark || colBackground != ui.Hex("#f2f5fa") {
		t.Errorf("system light change not followed: dark=%v bg=%v", activePalette.Dark, colBackground)
	}
	hc = true
	app.onSystemAppearanceChanged()
	if colBorder != ui.Hex("#000000") {
		t.Errorf("system high contrast not followed: border=%v", colBorder)
	}
	// An explicit dark choice ignores a later system light change.
	app.Appearance.Draft = model.AppearanceSettings{Theme: model.AppearanceThemeDark}
	if err := app.appearanceApplyDraft(); err != nil {
		t.Fatal(err)
	}
	hc = false
	dark = false
	app.onSystemAppearanceChanged()
	if !activePalette.Dark {
		t.Error("explicit dark followed the system")
	}
}

func TestAppearanceCorruptAndNewerSettingsAreProtected(t *testing.T) {
	resetAppearanceForTest(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, store.SettingsFile), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	app := newAppearanceTestApp(t, dir)
	if err := app.LoadAppearance(); err == nil || !strings.Contains(err.Error(), "已备份") {
		t.Fatalf("corrupt load error = %v", err)
	}
	if activePalette.Dark || colBackground != ui.Hex("#f2f5fa") {
		t.Error("corrupt settings did not fall back to default light look")
	}
	tt := ui.NewTester(app.AppearanceView, 820, 900)
	if !tt.HasText("设置读取/保存异常") {
		t.Errorf("settings page did not show load error: %v", tt.Texts())
	}

	dir2 := t.TempDir()
	newer := []byte(`{"version":99,"favorite_adapters":["g9"],"profile_preferences":{"keep":true}}`)
	if err := os.WriteFile(filepath.Join(dir2, store.SettingsFile), newer, 0o644); err != nil {
		t.Fatal(err)
	}
	app2 := newAppearanceTestApp(t, dir2)
	if err := app2.LoadAppearance(); err == nil || !strings.Contains(err.Error(), "高于") {
		t.Fatalf("newer load error = %v", err)
	}
	app2.Appearance.Draft = model.AppearanceSettings{Theme: model.AppearanceThemeDark}
	if err := app2.appearanceApplyDraft(); err == nil || !strings.Contains(err.Error(), "未保存") {
		t.Fatalf("save over newer settings = %v", err)
	}
	if now, _ := os.ReadFile(filepath.Join(dir2, store.SettingsFile)); string(now) != string(newer) {
		t.Errorf("newer settings overwritten: %q", now)
	}
}
