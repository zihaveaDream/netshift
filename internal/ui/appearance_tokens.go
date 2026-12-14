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
	Dark bool

	Background     ui.Color
	Surface        ui.Color
	SurfaceSubtle  ui.Color
	SurfaceHover   ui.Color
	SurfacePressed ui.Color
	Border         ui.Color
	BorderSoft     ui.Color
	Text           ui.Color
	Label          ui.Color
	TextMuted      ui.Color
	Accent         ui.Color
	AccentHover    ui.Color
	AccentPressed  ui.Color
	AccentText     ui.Color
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

func lightAppearancePalette() appearancePalette {
	return appearancePalette{
		Background:     ui.Hex("#e8edf3"),
		Surface:        ui.Hex("#ffffff"),
		SurfaceSubtle:  ui.Hex("#f3f6fa"),
		SurfaceHover:   ui.Hex("#e3effc"),
		SurfacePressed: ui.Hex("#cfe4fa"),
		Border:         ui.Hex("#94a3b8"),
		BorderSoft:     ui.Hex("#c4d0dd"),
		Text:           ui.Hex("#05080d"),
		Label:          ui.Hex("#111827"),
		TextMuted:      ui.Hex("#334155"),
		Accent:         ui.Hex("#0052a8"),
		AccentHover:    ui.Hex("#00438a"),
		AccentPressed:  ui.Hex("#003570"),
		AccentText:     ui.Hex("#ffffff"),
		PanelHeader:    ui.Hex("#f4f7fb"),
		StatusBar:      ui.Hex("#e4eaf1"),
		Shadow:         ui.RGBA(11, 15, 20, 0.08),
		Selection:      ui.RGBA(0, 90, 181, 0.18),
		Focus:          ui.RGBA(0, 90, 181, 0.75),
		Scrollbar:      ui.RGBA(11, 15, 20, 0.34),

		Success:       ui.Hex("#0a6610"),
		SuccessBg:     ui.Hex("#e3f5e6"),
		SuccessBorder: ui.Hex("#93d19e"),
		Danger:        ui.Hex("#b42318"),
		DangerBg:      ui.Hex("#fde8e7"),
		DangerBorder:  ui.Hex("#efa7a3"),
		Info:          ui.Hex("#0052a3"),
		InfoBg:        ui.Hex("#e5f0fc"),
		InfoBorder:    ui.Hex("#9ec5f0"),
		Warn:          ui.Hex("#8a4b00"),
		WarnBg:        ui.Hex("#fff1db"),
		WarnBorder:    ui.Hex("#eab975"),

		Online:       ui.Hex("#117a37"),
		OnlineBorder: ui.Hex("#0b5c28"),
		Offline:      ui.Hex("#e2e8f0"),
		OfflineText:  ui.Hex("#334155"),
		Unknown:      ui.Hex("#ffffff"),

		CodeBg:    ui.Hex("#11161d"),
		CodeText:  ui.Hex("#f1f5f9"),
		CodeMuted: ui.Hex("#94a3b8"),
	}
}

func darkAppearancePalette() appearancePalette {
	return appearancePalette{
		Dark:           true,
		Background:     ui.Hex("#0f141a"),
		Surface:        ui.Hex("#18222d"),
		SurfaceSubtle:  ui.Hex("#1e2b39"),
		SurfaceHover:   ui.Hex("#26384b"),
		SurfacePressed: ui.Hex("#314a64"),
		Border:         ui.Hex("#62788f"),
		BorderSoft:     ui.Hex("#36495d"),
		Text:           ui.Hex("#f5f8fc"),
		Label:          ui.Hex("#e8eef6"),
		TextMuted:      ui.Hex("#b9c7d6"),
		Accent:         ui.Hex("#4da3ff"),
		AccentHover:    ui.Hex("#78bcff"),
		AccentPressed:  ui.Hex("#2f8ae8"),
		AccentText:     ui.Hex("#06101a"),
		PanelHeader:    ui.Hex("#1b2733"),
		StatusBar:      ui.Hex("#141e28"),
		Shadow:         ui.RGBA(0, 0, 0, 0.45),
		Selection:      ui.RGBA(77, 163, 255, 0.35),
		Focus:          ui.RGBA(120, 188, 255, 0.9),
		Scrollbar:      ui.RGBA(255, 255, 255, 0.35),

		Success:       ui.Hex("#58d67a"),
		SuccessBg:     ui.Hex("#143322"),
		SuccessBorder: ui.Hex("#2f7a4b"),
		Danger:        ui.Hex("#ff7b72"),
		DangerBg:      ui.Hex("#3a1d1e"),
		DangerBorder:  ui.Hex("#8f4645"),
		Info:          ui.Hex("#6cb6ff"),
		InfoBg:        ui.Hex("#162c42"),
		InfoBorder:    ui.Hex("#2f5f8a"),
		Warn:          ui.Hex("#f0b357"),
		WarnBg:        ui.Hex("#3a2c16"),
		WarnBorder:    ui.Hex("#8a6a2f"),

		Online:       ui.Hex("#3fbf6f"),
		OnlineBorder: ui.Hex("#2a8f51"),
		Offline:      ui.Hex("#22303d"),
		OfflineText:  ui.Hex("#b9c7d6"),
		Unknown:      ui.Hex("#18222d"),

		// Darker than the dark sheet so code blocks stay distinct.
		CodeBg:    ui.Hex("#05080c"),
		CodeText:  ui.Hex("#e6edf5"),
		CodeMuted: ui.Hex("#93a4b8"),
	}
}

func highContrastAppearancePalette() appearancePalette {
	return appearancePalette{
		Background:     ui.Hex("#ffffff"),
		Surface:        ui.Hex("#ffffff"),
		SurfaceSubtle:  ui.Hex("#f2f2f2"),
		SurfaceHover:   ui.Hex("#dbeafe"),
		SurfacePressed: ui.Hex("#bfdbfe"),
		Border:         ui.Hex("#000000"),
		BorderSoft:     ui.Hex("#000000"),
		Text:           ui.Hex("#000000"),
		Label:          ui.Hex("#000000"),
		TextMuted:      ui.Hex("#1a1a1a"),
		Accent:         ui.Hex("#003f8f"),
		AccentHover:    ui.Hex("#002f6c"),
		AccentPressed:  ui.Hex("#001f4a"),
		AccentText:     ui.Hex("#ffffff"),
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
		return darkAppearancePalette()
	case model.AppearanceThemeHighContrast:
		return highContrastAppearancePalette()
	case model.AppearanceThemeSystem:
		if systemHighContrast {
			return highContrastAppearancePalette()
		}
		if systemDark {
			return darkAppearancePalette()
		}
		return lightAppearancePalette()
	default:
		return lightAppearancePalette()
	}
}

func appFontFamily(settings model.AppearanceSettings) string {
	switch settings.Normalize().EffectiveFont() {
	case model.AppearanceFontYaHei:
		return "Microsoft YaHei UI, Microsoft YaHei, Segoe UI, sans-serif"
	case model.AppearanceFontSystem:
		return "system-ui, Segoe UI Variable, Segoe UI, Microsoft YaHei UI, sans-serif"
	case model.AppearanceFontMono:
		return monoFont
	default:
		return "Noto Serif SC, Source Han Serif SC, 思源宋体, SimSun, Microsoft YaHei UI, serif"
	}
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
		cardRadius: 6, ctrlRadius: 4, bodySize: 13.5, hintSize: 12, titleSize: 14,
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
		l.cardRadius = 5
	}
	if settings.EffectiveFontScale() == model.AppearanceFontScaleLarge {
		l.bodySize = 15.5
		l.hintSize = 13.5
		l.titleSize = 16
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
	activeFontFamily = appFontFamily(settings)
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
	colText = p.Text
	colLabel = p.Label
	colTextMuted = p.TextMuted
	colAccent = p.Accent
	colAccentHover = p.AccentHover
	colAccentPressed = p.AccentPressed
	colAccentText = p.AccentText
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

func init() {
	applyPalette(activePalette)
	cachedTheme = buildAppTheme()
}
