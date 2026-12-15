package ui

import (
	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
)

// appearancePalette is the one table of colour tokens the whole app reads.
// Views keep using the package-level col* variables; applyAppearanceTokens
// copies the active palette into them, so switching appearance never requires
// touching individual views.
type appearancePalette struct {
	Dark         bool
	HighContrast bool

	Background     ui.Color
	Surface        ui.Color
	SurfaceSubtle  ui.Color
	SurfaceHover   ui.Color
	SurfacePressed ui.Color
	Border         ui.Color
	BorderSoft     ui.Color
	ControlBorder  ui.Color
	Text           ui.Color
	Label          ui.Color
	TextMuted      ui.Color
	Accent         ui.Color
	AccentHover    ui.Color
	AccentPressed  ui.Color
	AccentText     ui.Color
	AccentSoft     ui.Color
	AccentSoftText ui.Color
	Primary        ui.Color
	PrimaryHover   ui.Color
	PrimaryPressed ui.Color
	PrimaryText    ui.Color
	PanelHeader    ui.Color
	StatusBar      ui.Color
	Shadow         ui.Color
	Selection      ui.Color
	Focus          ui.Color
	Scrollbar      ui.Color

	Success       ui.Color
	SuccessBg     ui.Color
	SuccessBorder ui.Color
	Danger        ui.Color
	DangerBg      ui.Color
	DangerBorder  ui.Color
	Info          ui.Color
	InfoBg        ui.Color
	InfoBorder    ui.Color
	Warn          ui.Color
	WarnBg        ui.Color
	WarnBorder    ui.Color

	Online       ui.Color
	OnlineBorder ui.Color
	Offline      ui.Color
	OfflineText  ui.Color
	Unknown      ui.Color

	CodeBg    ui.Color
	CodeText  ui.Color
	CodeMuted ui.Color
}

// appearanceAccent 是一套强调色在浅色/深色背景下的完整取值。
// Accent 用于文字、图标与选中态，Primary 用于主按钮填充。
type appearanceAccent struct {
	Accent, AccentHover, AccentPressed, AccentText     ui.Color
	AccentSoft, AccentSoftText                         ui.Color
	Primary, PrimaryHover, PrimaryPressed, PrimaryText ui.Color
	Selection, Focus                                   ui.Color
}

func lightAccentColors(tone string) appearanceAccent {
	switch tone {
	case model.AppearanceAccentTeal:
		return appearanceAccent{
			Accent: ui.Hex("#007c78"), AccentHover: ui.Hex("#006962"), AccentPressed: ui.Hex("#00524e"), AccentText: ui.Hex("#ffffff"),
			AccentSoft: ui.Hex("#e2f6f3"), AccentSoftText: ui.Hex("#006860"),
			Primary: ui.Hex("#008885"), PrimaryHover: ui.Hex("#006962"), PrimaryPressed: ui.Hex("#00524e"), PrimaryText: ui.Hex("#ffffff"),
			Selection: ui.RGBA(0, 136, 133, 0.20), Focus: ui.RGBA(0, 136, 133, 0.75),
		}
	case model.AppearanceAccentViolet:
		return appearanceAccent{
			Accent: ui.Hex("#6742cc"), AccentHover: ui.Hex("#5733b2"), AccentPressed: ui.Hex("#452791"), AccentText: ui.Hex("#ffffff"),
			AccentSoft: ui.Hex("#f3eeff"), AccentSoftText: ui.Hex("#6034bf"),
			Primary: ui.Hex("#7451ec"), PrimaryHover: ui.Hex("#5733b2"), PrimaryPressed: ui.Hex("#452791"), PrimaryText: ui.Hex("#ffffff"),
			Selection: ui.RGBA(116, 81, 236, 0.18), Focus: ui.RGBA(116, 81, 236, 0.75),
		}
	default:
		return appearanceAccent{
			Accent: ui.Hex("#205de1"), AccentHover: ui.Hex("#154dc2"), AccentPressed: ui.Hex("#123f9e"), AccentText: ui.Hex("#ffffff"),
			AccentSoft: ui.Hex("#edf4ff"), AccentSoftText: ui.Hex("#1d56ca"),
			Primary: ui.Hex("#2565ec"), PrimaryHover: ui.Hex("#154dc2"), PrimaryPressed: ui.Hex("#123f9e"), PrimaryText: ui.Hex("#ffffff"),
			Selection: ui.RGBA(37, 101, 236, 0.18), Focus: ui.RGBA(37, 101, 236, 0.75),
		}
	}
}

func darkAccentColors(tone string) appearanceAccent {
	switch tone {
	case model.AppearanceAccentTeal:
		return appearanceAccent{
			Accent: ui.Hex("#67ded2"), AccentHover: ui.Hex("#84e8df"), AccentPressed: ui.Hex("#4ec8bc"), AccentText: ui.Hex("#04201e"),
			AccentSoft: ui.Hex("#103d41"), AccentSoftText: ui.Hex("#6fe1d1"),
			Primary: ui.Hex("#007e79"), PrimaryHover: ui.Hex("#006863"), PrimaryPressed: ui.Hex("#005450"), PrimaryText: ui.Hex("#ffffff"),
			Selection: ui.RGBA(103, 222, 210, 0.30), Focus: ui.RGBA(103, 222, 210, 0.90),
		}
	case model.AppearanceAccentViolet:
		return appearanceAccent{
			Accent: ui.Hex("#c4adff"), AccentHover: ui.Hex("#d2c1ff"), AccentPressed: ui.Hex("#b095f5"), AccentText: ui.Hex("#160b2e"),
			AccentSoft: ui.Hex("#372d5b"), AccentSoftText: ui.Hex("#d0beff"),
			Primary: ui.Hex("#7047d8"), PrimaryHover: ui.Hex("#5937b6"), PrimaryPressed: ui.Hex("#4a2c9c"), PrimaryText: ui.Hex("#ffffff"),
			Selection: ui.RGBA(196, 173, 255, 0.30), Focus: ui.RGBA(196, 173, 255, 0.90),
		}
	default:
		return appearanceAccent{
			Accent: ui.Hex("#8ab7ff"), AccentHover: ui.Hex("#a6c8ff"), AccentPressed: ui.Hex("#6ea5f5"), AccentText: ui.Hex("#06101a"),
			AccentSoft: ui.Hex("#203657"), AccentSoftText: ui.Hex("#a2c6ff"),
			Primary: ui.Hex("#376fe5"), PrimaryHover: ui.Hex("#2d60cb"), PrimaryPressed: ui.Hex("#2652b0"), PrimaryText: ui.Hex("#ffffff"),
			Selection: ui.RGBA(138, 183, 255, 0.32), Focus: ui.RGBA(138, 183, 255, 0.90),
		}
	}
}

// accentSwatchColor 返回选项色板里的圆点颜色，始终取浅色主色以便在两种主题下辨认。
func accentSwatchColor(accent string) ui.Color { return lightAccentColors(accent).Primary }

func lightAppearancePalette() appearancePalette { return lightAppearancePaletteFor("") }

func lightAppearancePaletteFor(accent string) appearancePalette {
	a := lightAccentColors(accent)
	return appearancePalette{
		Background:     ui.Hex("#f2f5fa"),
		Surface:        ui.Hex("#ffffff"),
		SurfaceSubtle:  ui.Hex("#f5f7fa"),
		SurfaceHover:   ui.Hex("#ecf1f7"),
		SurfacePressed: ui.Hex("#dfe8f4"),
		Border:         ui.Hex("#dce3ed"),
		BorderSoft:     ui.Hex("#e8eef5"),
		ControlBorder:  ui.Hex("#afbdd1"),
		Text:           ui.Hex("#132138"),
		Label:          ui.Hex("#303e55"),
		TextMuted:      ui.Hex("#526178"),
		Accent:         a.Accent,
		AccentHover:    a.AccentHover,
		AccentPressed:  a.AccentPressed,
		AccentText:     a.AccentText,
		AccentSoft:     a.AccentSoft,
		AccentSoftText: a.AccentSoftText,
		Primary:        a.Primary,
		PrimaryHover:   a.PrimaryHover,
		PrimaryPressed: a.PrimaryPressed,
		PrimaryText:    a.PrimaryText,
		PanelHeader:    ui.Hex("#ffffff"),
		StatusBar:      ui.Hex("#f4f7fb"),
		Shadow:         ui.RGBA(35, 52, 85, 0.06),
		Selection:      a.Selection,
		Focus:          a.Focus,
		Scrollbar:      ui.RGBA(19, 33, 56, 0.28),

		Success:       ui.Hex("#087e60"),
		SuccessBg:     ui.Hex("#e3f8f1"),
		SuccessBorder: ui.Hex("#a7ddcb"),
		Danger:        ui.Hex("#bb3038"),
		DangerBg:      ui.Hex("#fff0f1"),
		DangerBorder:  ui.Hex("#f0b9bd"),
		Info:          ui.Hex("#205de1"),
		InfoBg:        ui.Hex("#edf4ff"),
		InfoBorder:    ui.Hex("#b9d0f8"),
		Warn:          ui.Hex("#8a4b00"),
		WarnBg:        ui.Hex("#fff1db"),
		WarnBorder:    ui.Hex("#eab975"),

		Online:       ui.Hex("#087e60"),
		OnlineBorder: ui.Hex("#065f48"),
		Offline:      ui.Hex("#e9eef5"),
		OfflineText:  ui.Hex("#526178"),
		Unknown:      ui.Hex("#ffffff"),

		CodeBg:    ui.Hex("#11161d"),
		CodeText:  ui.Hex("#f1f5f9"),
		CodeMuted: ui.Hex("#94a3b8"),
	}
}

func darkAppearancePalette() appearancePalette { return darkAppearancePaletteFor("") }

func darkAppearancePaletteFor(accent string) appearancePalette {
	a := darkAccentColors(accent)
	return appearancePalette{
		Dark:           true,
		Background:     ui.Hex("#101620"),
		Surface:        ui.Hex("#1a2331"),
		SurfaceSubtle:  ui.Hex("#131c29"),
		SurfaceHover:   ui.Hex("#253244"),
		SurfacePressed: ui.Hex("#2f4057"),
		Border:         ui.Hex("#2e3a4d"),
		BorderSoft:     ui.Hex("#232f40"),
		ControlBorder:  ui.Hex("#475873"),
		Text:           ui.Hex("#f0f4fd"),
		Label:          ui.Hex("#cbd6e6"),
		TextMuted:      ui.Hex("#a2b2ca"),
		Accent:         a.Accent,
		AccentHover:    a.AccentHover,
		AccentPressed:  a.AccentPressed,
		AccentText:     a.AccentText,
		AccentSoft:     a.AccentSoft,
		AccentSoftText: a.AccentSoftText,
		Primary:        a.Primary,
		PrimaryHover:   a.PrimaryHover,
		PrimaryPressed: a.PrimaryPressed,
		PrimaryText:    a.PrimaryText,
		PanelHeader:    ui.Hex("#1a2331"),
		StatusBar:      ui.Hex("#131c29"),
		Shadow:         ui.RGBA(0, 0, 0, 0.45),
		Selection:      a.Selection,
		Focus:          a.Focus,
		Scrollbar:      ui.RGBA(255, 255, 255, 0.32),

		Success:       ui.Hex("#6addbb"),
		SuccessBg:     ui.Hex("#103e33"),
		SuccessBorder: ui.Hex("#2a7a66"),
		Danger:        ui.Hex("#ff969e"),
		DangerBg:      ui.Hex("#4f262d"),
		DangerBorder:  ui.Hex("#8f4a52"),
		Info:          ui.Hex("#8ab7ff"),
		InfoBg:        ui.Hex("#203657"),
		InfoBorder:    ui.Hex("#3c5f8e"),
		Warn:          ui.Hex("#f0b357"),
		WarnBg:        ui.Hex("#3a2c16"),
		WarnBorder:    ui.Hex("#8a6a2f"),

		Online:       ui.Hex("#6addbb"),
		OnlineBorder: ui.Hex("#2b8f80"),
		Offline:      ui.Hex("#22303d"),
		OfflineText:  ui.Hex("#a2b2ca"),
		Unknown:      ui.Hex("#1a2331"),

		// Darker than the dark sheet so code blocks stay distinct.
		CodeBg:    ui.Hex("#05080c"),
		CodeText:  ui.Hex("#e6edf5"),
		CodeMuted: ui.Hex("#93a4b8"),
	}
}

func highContrastAppearancePalette() appearancePalette {
	return appearancePalette{
		HighContrast:   true,
		Background:     ui.Hex("#ffffff"),
		Surface:        ui.Hex("#ffffff"),
		SurfaceSubtle:  ui.Hex("#f2f2f2"),
		SurfaceHover:   ui.Hex("#dbeafe"),
		SurfacePressed: ui.Hex("#bfdbfe"),
		Border:         ui.Hex("#000000"),
		BorderSoft:     ui.Hex("#000000"),
		ControlBorder:  ui.Hex("#000000"),
		Text:           ui.Hex("#000000"),
		Label:          ui.Hex("#000000"),
		TextMuted:      ui.Hex("#1a1a1a"),
		Accent:         ui.Hex("#003f8f"),
		AccentHover:    ui.Hex("#002f6c"),
		AccentPressed:  ui.Hex("#001f4a"),
		AccentText:     ui.Hex("#ffffff"),
		AccentSoft:     ui.Hex("#e6f0ff"),
		AccentSoftText: ui.Hex("#003376"),
		Primary:        ui.Hex("#003f8f"),
		PrimaryHover:   ui.Hex("#002f6c"),
		PrimaryPressed: ui.Hex("#001f4a"),
		PrimaryText:    ui.Hex("#ffffff"),
		PanelHeader:    ui.Hex("#f2f2f2"),
		StatusBar:      ui.Hex("#e6e6e6"),
		Shadow:         ui.RGBA(0, 0, 0, 0),
		Selection:      ui.RGBA(0, 63, 143, 0.35),
		Focus:          ui.RGBA(0, 0, 0, 1),
		Scrollbar:      ui.RGBA(0, 0, 0, 0.75),

		Success:       ui.Hex("#005c00"),
		SuccessBg:     ui.Hex("#e6ffe6"),
		SuccessBorder: ui.Hex("#005c00"),
		Danger:        ui.Hex("#a40000"),
		DangerBg:      ui.Hex("#ffe6e6"),
		DangerBorder:  ui.Hex("#a40000"),
		Info:          ui.Hex("#003f8f"),
		InfoBg:        ui.Hex("#e6f0ff"),
		InfoBorder:    ui.Hex("#003f8f"),
		Warn:          ui.Hex("#6b3b00"),
		WarnBg:        ui.Hex("#fff0d6"),
		WarnBorder:    ui.Hex("#6b3b00"),

		Online:       ui.Hex("#005c00"),
		OnlineBorder: ui.Hex("#000000"),
		Offline:      ui.Hex("#e6e6e6"),
		OfflineText:  ui.Hex("#000000"),
		Unknown:      ui.Hex("#ffffff"),

		// Black code panel on the white high-contrast sheet.
		CodeBg:    ui.Hex("#000000"),
		CodeText:  ui.Hex("#ffffff"),
		CodeMuted: ui.Hex("#e6e6e6"),
	}
}

// paletteFor resolves the configured appearance against the simulated or
// real system preference.
func paletteFor(settings model.AppearanceSettings, systemDark, systemHighContrast bool) appearancePalette {
	s := settings.Normalize()
	switch s.EffectiveTheme() {
	case model.AppearanceThemeDark:
		return darkAppearancePaletteFor(s.EffectiveAccent())
	case model.AppearanceThemeHighContrast:
		return highContrastAppearancePalette()
	case model.AppearanceThemeSystem:
		if systemHighContrast {
			return highContrastAppearancePalette()
		}
		if systemDark {
			return darkAppearancePaletteFor(s.EffectiveAccent())
		}
		return lightAppearancePaletteFor(s.EffectiveAccent())
	default:
		return lightAppearancePaletteFor(s.EffectiveAccent())
	}
}

func appFontFamily(settings model.AppearanceSettings) string {
	switch settings.Normalize().EffectiveFont() {
	case model.AppearanceFontYaHei:
		return "Microsoft YaHei UI, Microsoft YaHei, Segoe UI, sans-serif"
	case model.AppearanceFontSerif:
		return "Source Han Serif SC, Noto Serif SC, 思源宋体, SimSun, serif"
	case model.AppearanceFontMono:
		return monoFont
	default:
		// 明确指定西文和简体中文字体，避免 generic system-ui 提前匹配其它替代字体。
		return "Segoe UI Variable Text, Segoe UI, Microsoft YaHei UI, Microsoft YaHei, system-ui, sans-serif"
	}
}

// appearanceWeights 是某一字重选项下的四档字重（正文/按钮/标题/输入）。
type appearanceWeights struct {
	Regular, Medium, Heading, Input int
}

func appearanceWeightsFor(settings model.AppearanceSettings, p appearancePalette) appearanceWeights {
	s := settings.Normalize()
	w := appearanceWeights{Regular: 400, Medium: 500, Heading: 650, Input: 400}
	if s.EffectiveWeight() == model.AppearanceWeightStrong {
		w = appearanceWeights{Regular: 500, Medium: 650, Heading: 750, Input: 700}
	}
	// 高对比度字重不能比标准/整体加粗更轻，保证系统高对比下可读性不被削弱。
	if p.HighContrast {
		if w.Regular < 500 {
			w.Regular = 500
		}
		if w.Medium < 600 {
			w.Medium = 600
		}
		if w.Heading < 700 {
			w.Heading = 700
		}
		w.Input = 700
	}
	return w
}

func applyWeightTokens(settings model.AppearanceSettings, p appearancePalette) {
	w := appearanceWeightsFor(settings, p)
	weightRegular = w.Regular
	weightMedium = w.Medium
	weightHeading = w.Heading
	weightInput = w.Input
}

// appearanceLayout is the complete geometry/type token set for one
// appearance, so the settings preview and the applied UI use the same values.
type appearanceLayout struct {
	unit, windowPad, colGap, rowGap                float32
	labelW, labelWNarrow                           float32
	rowH, buttonH, panelHeaderH, panelPad, statusH float32
	cardRadius, ctrlRadius                         float32
	bodySize, hintSize, titleSize                  float32
}

func defaultAppearanceLayout() appearanceLayout {
	return appearanceLayout{
		unit: 4, windowPad: 14, colGap: 14, rowGap: 9, labelW: 88, labelWNarrow: 68,
		rowH: 30, buttonH: 30, panelHeaderH: 36, panelPad: 13, statusH: 30,
		cardRadius: 14, ctrlRadius: 8, bodySize: 14, hintSize: 12, titleSize: 16,
	}
}

func layoutFor(settings model.AppearanceSettings) appearanceLayout {
	settings = settings.Normalize()
	l := defaultAppearanceLayout()
	if settings.EffectiveDensity() == model.AppearanceDensityCompact {
		l.unit = 3.5
		l.windowPad = 10
		l.colGap = 10
		l.rowGap = 7
		l.labelW = 82
		l.labelWNarrow = 62
		l.rowH = 26
		l.buttonH = 26
		l.panelHeaderH = 32
		l.panelPad = 10
		l.statusH = 26
		l.cardRadius = 12
		l.ctrlRadius = 7
	}
	if settings.EffectiveFontScale() == model.AppearanceFontScaleLarge {
		l.bodySize = 15.5
		l.hintSize = 13.5
		l.titleSize = 18
		l.rowH += 6
		l.buttonH += 6
		l.panelHeaderH += 4
		l.statusH += 4
	}
	return l
}

// applyLayoutTokens copies layoutFor(settings) into the active variables.
func applyLayoutTokens(settings model.AppearanceSettings) {
	l := layoutFor(settings)
	unit = l.unit
	windowPad = l.windowPad
	colGap = l.colGap
	rowGap = l.rowGap
	labelW = l.labelW
	labelWNarrow = l.labelWNarrow
	rowH = l.rowH
	buttonH = l.buttonH
	panelHeaderH = l.panelHeaderH
	panelPad = l.panelPad
	statusH = l.statusH
	cardRadius = l.cardRadius
	ctrlRadius = l.ctrlRadius
	bodySize = l.bodySize
	hintSize = l.hintSize
	titleSize = l.titleSize
}

// resetLayoutTokens puts the geometry back to the original standard values.
func resetLayoutTokens() {
	applyLayoutTokens(model.AppearanceSettings{})
}

// applyAppearanceTokens updates every active token and rebuilds the cached
// mygo theme. It returns the palette that became active.
func applyAppearanceTokens(settings model.AppearanceSettings, systemDark, systemHighContrast bool) appearancePalette {
	settings = settings.Normalize()
	p := paletteFor(settings, systemDark, systemHighContrast)
	activePalette = p
	applyPalette(p)
	applyLayoutTokens(settings)
	applyWeightTokens(settings, p)
	activeFontFamily = appFontFamily(settings)
	activeAddressFont = activeFontFamily
	if settings.EffectiveFont() == model.AppearanceFontSystem {
		activeAddressFont = monoFont
	}
	cachedTheme = buildAppTheme()
	return p
}

func applyPalette(p appearancePalette) {
	colBackground = p.Background
	colSurface = p.Surface
	colSurfaceSubtle = p.SurfaceSubtle
	colSurfaceHover = p.SurfaceHover
	colSurfacePressed = p.SurfacePressed
	colBorder = p.Border
	colBorderSoft = p.BorderSoft
	colControlBorder = p.ControlBorder
	colText = p.Text
	colLabel = p.Label
	colTextMuted = p.TextMuted
	colAccent = p.Accent
	colAccentHover = p.AccentHover
	colAccentPressed = p.AccentPressed
	colAccentText = p.AccentText
	colAccentSoft = p.AccentSoft
	colAccentSoftText = p.AccentSoftText
	colPrimary = p.Primary
	colPrimaryHover = p.PrimaryHover
	colPrimaryPressed = p.PrimaryPressed
	colPrimaryText = p.PrimaryText
	colPanelHeader = p.PanelHeader
	colStatusBar = p.StatusBar
	colShadow = p.Shadow
	colSuccess = p.Success
	colSuccessBg = p.SuccessBg
	colSuccessBorder = p.SuccessBorder
	colDanger = p.Danger
	colDangerBg = p.DangerBg
	colDangerBorder = p.DangerBorder
	colInfo = p.Info
	colInfoBg = p.InfoBg
	colInfoBorder = p.InfoBorder
	colWarn = p.Warn
	colWarnBg = p.WarnBg
	colWarnBorder = p.WarnBorder
	colOnline = p.Online
	colOnlineBorder = p.OnlineBorder
	colOffline = p.Offline
	colOfflineText = p.OfflineText
	colUnknown = p.Unknown
	colCodeBg = p.CodeBg
	colCodeText = p.CodeText
	colCodeMuted = p.CodeMuted
}

// activePalette and activeFontFamily hold the look currently applied. The
// initial values are the default light standard appearance.
var activePalette = lightAppearancePalette()
var activeFontFamily = appFontFamily(model.AppearanceSettings{})
var activeAddressFont = monoFont

func init() {
	applyPalette(activePalette)
	applyWeightTokens(model.AppearanceSettings{}, activePalette)
	cachedTheme = buildAppTheme()
}
