package ui

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/store"
)

func resetAccentWeightTokensForTest(t *testing.T) {
	t.Helper()
	applyAppearanceTokens(model.AppearanceSettings{}, false, false)
	t.Cleanup(func() { applyAppearanceTokens(model.AppearanceSettings{}, false, false) })
}

func TestAppearanceAccentColorsAndDefaultStyle(t *testing.T) {
	resetAccentWeightTokensForTest(t)

	if colBackground != ui.Hex("#f2f5fa") || colSurface != ui.Hex("#ffffff") ||
		colText != ui.Hex("#132138") || colTextMuted != ui.Hex("#526178") {
		t.Fatalf("default light palette = bg %v surface %v text %v muted %v", colBackground, colSurface, colText, colTextMuted)
	}
	if colBorder != ui.Hex("#dce3ed") || colControlBorder != ui.Hex("#afbdd1") {
		t.Fatalf("default borders = %v / control %v", colBorder, colControlBorder)
	}
	if colAccent != ui.Hex("#205de1") || colPrimary != ui.Hex("#2565ec") {
		t.Fatalf("default cobalt accent = %v / primary %v", colAccent, colPrimary)
	}
	if bodySize != 14 || hintSize != 12 || titleSize != 16 {
		t.Fatalf("default type scale = body %v hint %v title %v", bodySize, hintSize, titleSize)
	}
	if cardRadius != 14 || ctrlRadius != 8 {
		t.Fatalf("default radii = card %v control %v", cardRadius, ctrlRadius)
	}
	if !strings.Contains(activeFontFamily, "Segoe UI") || !strings.Contains(activeFontFamily, "Microsoft YaHei UI") || strings.Contains(activeFontFamily, "Noto Serif SC") {
		t.Fatalf("default font = %q, want system sans-serif", activeFontFamily)
	}
	if cachedTheme.Font != activeFontFamily || cachedTheme.FontSize != bodySize || cachedTheme.Radius != ctrlRadius {
		t.Fatalf("cached theme not synced: %+v", cachedTheme)
	}

	applyAppearanceTokens(model.AppearanceSettings{Accent: model.AppearanceAccentTeal}, false, false)
	if colAccent != ui.Hex("#007c78") || colPrimary != ui.Hex("#008885") ||
		colAccentSoft != ui.Hex("#e2f6f3") || cachedTheme.Accent != colAccent {
		t.Fatalf("teal accent = %v primary %v soft %v theme %v", colAccent, colPrimary, colAccentSoft, cachedTheme.Accent)
	}
	applyAppearanceTokens(model.AppearanceSettings{Accent: model.AppearanceAccentViolet}, false, false)
	if colAccent != ui.Hex("#6742cc") || colPrimary != ui.Hex("#7451ec") ||
		colAccentSoft != ui.Hex("#f3eeff") || colAccent == colPrimary {
		t.Fatalf("violet accent = %v primary %v soft %v", colAccent, colPrimary, colAccentSoft)
	}
	applyAppearanceTokens(model.AppearanceSettings{Theme: model.AppearanceThemeDark, Accent: model.AppearanceAccentBlue}, false, false)
	if !activePalette.Dark || colBackground != ui.Hex("#101620") || colSurface != ui.Hex("#1a2331") ||
		colAccent != ui.Hex("#8ab7ff") || colPrimary != ui.Hex("#376fe5") {
		t.Fatalf("dark cobalt = dark %v bg %v surface %v accent %v primary %v", activePalette.Dark, colBackground, colSurface, colAccent, colPrimary)
	}
	darkBluePrimary := colPrimary
	applyAppearanceTokens(model.AppearanceSettings{Theme: model.AppearanceThemeDark, Accent: model.AppearanceAccentTeal}, false, false)
	if colAccent != ui.Hex("#67ded2") || colPrimary != ui.Hex("#007e79") || colPrimary == darkBluePrimary {
		t.Fatalf("dark teal accent = %v primary %v", colAccent, colPrimary)
	}
	applyAppearanceTokens(model.AppearanceSettings{Theme: model.AppearanceThemeDark, Accent: model.AppearanceAccentViolet}, false, false)
	if colAccent != ui.Hex("#c4adff") || colPrimary != ui.Hex("#7047d8") {
		t.Fatalf("dark violet accent = %v primary %v", colAccent, colPrimary)
	}

	// 高对比度保持固定高反差配色和加粗字重，不被强调色削弱。
	applyAppearanceTokens(model.AppearanceSettings{Theme: model.AppearanceThemeHighContrast, Accent: model.AppearanceAccentViolet}, false, false)
	if !activePalette.HighContrast || colBackground != ui.Hex("#ffffff") || colBorder != ui.Hex("#000000") ||
		colAccent != ui.Hex("#003f8f") || colPrimary != ui.Hex("#003f8f") {
		t.Fatalf("high contrast changed by accent: bg %v border %v accent %v primary %v", colBackground, colBorder, colAccent, colPrimary)
	}
	if weightRegular < 500 || weightHeading < 700 || weightInput != 700 {
		t.Fatalf("high contrast weights weakened: regular %d heading %d input %d", weightRegular, weightHeading, weightInput)
	}
	applyAppearanceTokens(model.AppearanceSettings{Theme: model.AppearanceThemeSystem, Accent: model.AppearanceAccentTeal}, false, true)
	if !activePalette.HighContrast || colAccent != ui.Hex("#003f8f") {
		t.Fatalf("system high contrast with teal = hc %v accent %v", activePalette.HighContrast, colAccent)
	}
	applyAppearanceTokens(model.AppearanceSettings{Theme: model.AppearanceThemeSystem, Accent: model.AppearanceAccentTeal}, true, false)
	if !activePalette.Dark || colPrimary != ui.Hex("#007e79") {
		t.Fatalf("system dark with teal = dark %v primary %v", activePalette.Dark, colPrimary)
	}

	// 显式宋体仍可选，且不能被默认字体覆盖。
	applyAppearanceTokens(model.AppearanceSettings{Font: model.AppearanceFontSerif}, false, false)
	if !strings.Contains(activeFontFamily, "Source Han Serif SC") || !strings.Contains(cachedTheme.Font, "Noto Serif SC") {
		t.Fatalf("explicit serif font = %q / %q", activeFontFamily, cachedTheme.Font)
	}
	applyAppearanceTokens(model.AppearanceSettings{}, false, false)
	if strings.Contains(activeFontFamily, "Noto Serif SC") || !strings.Contains(activeFontFamily, "Segoe UI") {
		t.Fatalf("default font not restored: %q", activeFontFamily)
	}
}

func TestAppearanceWeightOptionsAndLayoutSync(t *testing.T) {
	resetAccentWeightTokensForTest(t)

	if weightRegular != 400 || weightMedium != 500 || weightHeading != 650 || weightInput != 400 {
		t.Fatalf("default weights = %d/%d/%d/%d", weightRegular, weightMedium, weightHeading, weightInput)
	}
	applyAppearanceTokens(model.AppearanceSettings{Weight: model.AppearanceWeightStrong}, false, false)
	if weightRegular != 500 || weightMedium != 650 || weightHeading != 750 || weightInput != 700 {
		t.Fatalf("strong weights = %d/%d/%d/%d", weightRegular, weightMedium, weightHeading, weightInput)
	}
	applyAppearanceTokens(model.AppearanceSettings{Theme: model.AppearanceThemeDark, Weight: model.AppearanceWeightStrong}, false, false)
	if weightRegular != 500 || weightMedium != 650 || weightHeading != 750 || weightInput != 700 {
		t.Fatalf("dark strong weights = %d/%d/%d/%d", weightRegular, weightMedium, weightHeading, weightInput)
	}
	applyAppearanceTokens(model.AppearanceSettings{Theme: model.AppearanceThemeHighContrast}, false, false)
	if weightRegular != 500 || weightMedium != 600 || weightHeading != 700 || weightInput != 700 {
		t.Fatalf("high contrast weights = %d/%d/%d/%d", weightRegular, weightMedium, weightHeading, weightInput)
	}
	applyAppearanceTokens(model.AppearanceSettings{Theme: model.AppearanceThemeSystem, Weight: model.AppearanceWeightStrong}, false, true)
	if weightRegular != 500 || weightMedium != 650 || weightHeading != 750 || weightInput != 700 {
		t.Fatalf("system high contrast strong weights = %d/%d/%d/%d", weightRegular, weightMedium, weightHeading, weightInput)
	}

	applyAppearanceTokens(model.AppearanceSettings{Density: model.AppearanceDensityCompact}, false, false)
	if bodySize != 14 || hintSize != 12 || titleSize != 16 || rowH != 26 || buttonH != 26 || cardRadius != 12 || ctrlRadius != 7 {
		t.Fatalf("compact layout = body %v hint %v title %v rowH %v buttonH %v r %v/%v", bodySize, hintSize, titleSize, rowH, buttonH, cardRadius, ctrlRadius)
	}
	applyAppearanceTokens(model.AppearanceSettings{FontScale: model.AppearanceFontScaleLarge}, false, false)
	if bodySize != 15.5 || hintSize != 13.5 || titleSize != 18 || rowH != 36 {
		t.Fatalf("large layout = body %v hint %v title %v rowH %v", bodySize, hintSize, titleSize, rowH)
	}
	applyAppearanceTokens(model.AppearanceSettings{Density: model.AppearanceDensityCompact, FontScale: model.AppearanceFontScaleLarge}, false, false)
	if bodySize != 15.5 || hintSize != 13.5 || titleSize != 18 || rowH != 32 || buttonH != 32 {
		t.Fatalf("compact+large layout = body %v rowH %v buttonH %v", bodySize, rowH, buttonH)
	}
	applyAppearanceTokens(model.AppearanceSettings{}, false, false)
	if bodySize != 14 || hintSize != 12 || titleSize != 16 || rowH != 30 || cardRadius != 14 || ctrlRadius != 8 {
		t.Fatalf("default layout not restored: body %v rowH %v r %v/%v", bodySize, rowH, cardRadius, ctrlRadius)
	}
}

func TestAppearanceAccentWeightViewPreviewApplyPersistAndRestore(t *testing.T) {
	resetAccentWeightTokensForTest(t)
	dir := t.TempDir()
	st := store.New(dir)
	initial := model.Settings{
		FavoriteAdapters:  []string{"guid-view"},
		RouteWizardCombos: []model.RouteWizardCombo{{Name: "办公室", Gateway: "192.168.1.1"}},
		Extra: map[string]json.RawMessage{
			"profile_preferences": json.RawMessage(`{"preferred":"office"}`),
		},
	}
	if err := st.SaveSettings(initial); err != nil {
		t.Fatal(err)
	}
	app := New(dir, "test")
	app.Appearance.setNativeSource = func(string) {}
	t.Cleanup(func() { delete(mainWindowFitStates, app) })
	app.Appearance.probeSystem = func() (bool, bool) { return false, false }
	if err := app.LoadAppearance(); err != nil {
		t.Fatal(err)
	}

	tt := ui.NewTester(app.AppearanceView, 820, 1100)
	for _, text := range []string{"钴蓝", "青绿", "紫罗兰", "重点加粗", "整体加粗"} {
		if !tt.HasText(text) {
			t.Fatalf("appearance view missing %q: %v", text, tt.Texts())
		}
	}
	if err := tt.Click("青绿"); err != nil {
		t.Fatalf("click teal: %v", err)
	}
	if err := tt.Click("整体加粗"); err != nil {
		t.Fatalf("click strong weight: %v", err)
	}
	tt.Frame()
	if app.Appearance.Draft.EffectiveAccent() != model.AppearanceAccentTeal || app.Appearance.Draft.EffectiveWeight() != model.AppearanceWeightStrong {
		t.Fatalf("draft after clicks = %+v", app.Appearance.Draft)
	}
	// 草稿只影响预览，应用前全局 token 保持默认钴蓝与重点加粗。
	if colPrimary != ui.Hex("#2565ec") || weightRegular != 400 || weightHeading != 650 {
		t.Fatalf("preview changed applied tokens: primary %v weights %d/%d", colPrimary, weightRegular, weightHeading)
	}
	p, _, _ := app.appearancePreview()
	if p.Primary != ui.Hex("#008885") || p.Accent != ui.Hex("#007c78") || p.Background != ui.Hex("#f2f5fa") {
		t.Fatalf("draft preview palette = primary %v accent %v bg %v", p.Primary, p.Accent, p.Background)
	}
	pw := appearanceWeightsFor(app.Appearance.Draft, p)
	if pw.Regular != 500 || pw.Heading != 750 || pw.Input != 700 {
		t.Fatalf("draft preview weights = %+v", pw)
	}

	if err := tt.Click("应用并保存"); err != nil {
		t.Fatalf("click apply: %v", err)
	}
	if colPrimary != ui.Hex("#008885") || colAccent != ui.Hex("#007c78") || weightRegular != 500 || weightHeading != 750 {
		t.Fatalf("applied accent/weight = primary %v accent %v weights %d/%d", colPrimary, colAccent, weightRegular, weightHeading)
	}
	loaded, err := st.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	la := loaded.AppearanceValue()
	if la.Accent != model.AppearanceAccentTeal || la.Weight != model.AppearanceWeightStrong ||
		la.EffectiveAccent() != model.AppearanceAccentTeal || la.EffectiveWeight() != model.AppearanceWeightStrong {
		t.Fatalf("persisted accent/weight = %+v", la)
	}
	if !loaded.IsFavorite("GUID-VIEW") || len(loaded.RouteWizardCombos) != 1 || len(loaded.Extra) != 1 ||
		!strings.Contains(string(loaded.Extra["profile_preferences"]), "office") {
		t.Fatalf("other settings lost: %+v", loaded)
	}

	tt.Frame()
	if err := tt.Click("恢复默认"); err != nil {
		t.Fatalf("click restore defaults: %v", err)
	}
	if colPrimary != ui.Hex("#2565ec") || colAccent != ui.Hex("#205de1") || weightRegular != 400 || weightHeading != 650 || weightInput != 400 {
		t.Fatalf("defaults not restored: primary %v accent %v weights %d/%d/%d", colPrimary, colAccent, weightRegular, weightHeading, weightInput)
	}
	loaded, err = st.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Appearance != nil || !loaded.AppearanceValue().IsDefault() {
		t.Fatalf("default appearance not saved cleanly: %+v", loaded.Appearance)
	}
	if !loaded.IsFavorite("GUID-VIEW") || len(loaded.RouteWizardCombos) != 1 || len(loaded.Extra) != 1 || loaded.WindowValue().Main != nil {
		t.Fatalf("restore defaults dropped other settings: %+v", loaded)
	}
}
