package ui

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

// Grid and type tokens, in DIPs. They are variables so the appearance
// settings can switch between standard, compact and large-text modes without
// changing the view files; applyAppearanceTokens writes them from one table.
var (
	unit         float32 = 4
	windowPad    float32 = 14
	colGap       float32 = 14
	rowGap       float32 = 9
	labelW       float32 = 88
	labelWNarrow float32 = 68
	rowH         float32 = 30
	buttonH      float32 = 30
	panelHeaderH float32 = 36
	panelPad     float32 = 13
	statusH      float32 = 30
	cardRadius   float32 = 14
	ctrlRadius   float32 = 8
)

// Type scale tuned for the default system sans-serif UI (Segoe UI / YaHei UI).
// Chinese body text is 14 DIP, hints 12 DIP and titles 16 DIP; the weight
// tokens below switch with the appearance setting (bold accents / all bold).
var (
	bodySize  float32 = 14
	hintSize  float32 = 12
	titleSize float32 = 16
)

// Weight tokens are variables because the appearance setting can raise every
// level at once; appearance_tokens.go writes them from one table.
var (
	weightRegular = 400
	weightMedium  = 500
	weightHeading = 650
	weightInput   = 400
)

// High-contrast palette: crisp obsidian ink on pure white cards over a defined
// cool-slate sheet; all text pairs exceed WCAG AA/AAA contrast ratios. These
// package variables are the active tokens every view reads; applyPalette in
// appearance_tokens.go is the single place that changes them.
var (
	colBackground     ui.Color
	colSurface        ui.Color
	colSurfaceSubtle  ui.Color
	colSurfaceHover   ui.Color
	colSurfacePressed ui.Color
	colBorder         ui.Color
	colBorderSoft     ui.Color
	colControlBorder  ui.Color
	colText           ui.Color
	colLabel          ui.Color
	colTextMuted      ui.Color
	colAccent         ui.Color
	colAccentHover    ui.Color
	colAccentPressed  ui.Color
	colAccentText     ui.Color
	colAccentSoft     ui.Color
	colAccentSoftText ui.Color
	colPrimary        ui.Color
	colPrimaryHover   ui.Color
	colPrimaryPressed ui.Color
	colPrimaryText    ui.Color
	colPanelHeader    ui.Color
	colStatusBar      ui.Color
	colShadow         ui.Color

	// Semantic colors + crisp pill backgrounds.
	colSuccess       ui.Color
	colSuccessBg     ui.Color
	colSuccessBorder ui.Color
	colDanger        ui.Color
	colDangerBg      ui.Color
	colDangerBorder  ui.Color
	colInfo          ui.Color
	colInfoBg        ui.Color
	colInfoBorder    ui.Color
	colWarn          ui.Color
	colWarnBg        ui.Color
	colWarnBorder    ui.Color

	// Ping grid cell colors.
	colOnline       ui.Color
	colOnlineBorder ui.Color
	colOffline      ui.Color
	colOfflineText  ui.Color
	colUnknown      ui.Color

	// Terminal preview block colors, kept distinct from the light sheet.
	colCodeBg    ui.Color
	colCodeText  ui.Color
	colCodeMuted ui.Color
)

const monoFont = "Consolas, Courier New, monospace"

// cachedTheme is rebuilt when the appearance tokens change.
var cachedTheme = buildAppTheme()

func buildAppTheme() *ui.Theme {
	base := ui.LightTheme()
	if activePalette.Dark {
		base = ui.DarkTheme()
	}
	t := *base
	t.Background = colBackground
	t.Surface = colSurface
	t.SurfaceHover = colSurfaceHover
	t.SurfacePressed = colSurfacePressed
	t.Border = colControlBorder
	t.Text = colText
	t.TextMuted = colTextMuted
	t.Accent = colAccent
	t.AccentHover = colAccentHover
	t.AccentPressed = colAccentPressed
	t.AccentText = colAccentText
	t.Danger = colDanger
	t.Warning = colWarn
	t.Success = colSuccess
	t.Selection = activePalette.Selection
	t.Focus = activePalette.Focus
	t.Scrollbar = activePalette.Scrollbar
	t.Radius = ctrlRadius
	t.Spacing = unit
	t.FontSize = bodySize
	t.Font = activeFontFamily
	return &t
}

// useTheme applies the active theme to the current frame.
func useTheme(c *ui.Context) *ui.Theme {
	c.SetTheme(cachedTheme)
	return cachedTheme
}

// panel renders a crisp white card with defined border, subtle elevation shadow,
// accent bar header and padded content body.
func panel(c *ui.Context, title string, width float32, fn func()) ui.Element {
	return panelHeader(c, title, width, nil, fn)
}

// panelHeader is panel with an optional right-side header slot.
func panelHeader(c *ui.Context, title string, width float32, right func(), fn func()) ui.Element {
	col := ui.Column(c).Background(colSurface).Border(1, colBorder).Radius(cardRadius).
		Shadow(0, 1, 3, 0, colShadow).Clip()
	if width > 0 {
		col = col.Width(width)
	}
	return col.Children(func() {
		if title != "" {
			ui.Row(c).Height(panelHeaderH).PaddingX(panelPad).Gap(8).AlignItems(ui.Center).
				Background(colPanelHeader).
				BorderWidth(0, 0, 1, 0).BorderColor(colBorderSoft).
				Children(func() {
					ui.Box(c).Size(3.5, 14).Background(colAccent).Radius(2)
					// MinWidth(0) with an ellipsis lets the title give way to the
					// header's chips instead of running past the panel's edge.
					ui.Text(c, title).FontSize(titleSize).FontWeight(weightHeading).TextColor(colText).
						SingleLine().Ellipsis("…").MinWidth(0)
					ui.Spacer(c).Grow(1)
					if right != nil {
						right()
					}
				})
		}
		ui.Column(c).Grow(1).Padding(panelPad).Gap(rowGap).Children(fn)
	})
}

// pill draws a crisp semantic status badge.
func pill(c *ui.Context, text string, fg, bg, border ui.Color) ui.Element {
	return ui.Row(c).Height(22).PaddingX(8).AlignItems(ui.Center).
		Background(bg).Border(1, border).Radius(11).Children(func() {
		ui.Text(c, text).FontSize(hintSize).FontWeight(weightMedium).TextColor(fg).SingleLine()
	})
}

// quickChip draws a crisp clickable shortcut tag (e.g. /24, 阿里 DNS).
func quickChip(c *ui.Context, label string, disabled bool, onClick func()) ui.Element {
	return styledChip(c, label, colLabel, disabled, onClick)
}

// dangerChip draws a compact destructive-tinted tag (e.g. 删除, 移除) that fits
// tight table action columns without truncating its text.
func dangerChip(c *ui.Context, label string, disabled bool, onClick func()) ui.Element {
	return styledChip(c, label, colDanger, disabled, onClick)
}

func styledChip(c *ui.Context, label string, fg ui.Color, disabled bool, onClick func()) ui.Element {
	bg := colSurfaceSubtle
	bdr := colBorder
	b := ui.ButtonBase(c).Height(22).PaddingX(8).AlignItems(ui.Center).Justify(ui.Center).
		Background(bg).Border(1, bdr).Radius(ctrlRadius).Disabled(disabled)
	if !disabled && b.Hovered() {
		b = b.Background(colSurfaceHover).Border(1, colAccent)
		if fg != colDanger {
			fg = colAccent
		}
	}
	b.OnClick(onClick).Children(func() {
		ui.Text(c, label).FontSize(hintSize).FontWeight(weightMedium).TextColor(fg).SingleLine()
	})
	return b
}

// formRow is one labelled row: crisp label column + controls on a 30 DIP line.
func formRow(c *ui.Context, label string, fn func()) {
	formRowW(c, label, labelW, fn)
}

// formRowW is formRow with another label width.
func formRowW(c *ui.Context, label string, width float32, fn func()) {
	ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).Width(width).FontSize(bodySize).FontWeight(weightMedium).TextColor(colLabel).SingleLine()
		fn()
	})
}

// pairRow is a row of two labelled fields that fill the row evenly.
func pairRow(c *ui.Context, label1 string, fn1 func(), label2 string, label2W float32, fn2 func()) {
	ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label1).Width(labelW).FontSize(bodySize).FontWeight(weightMedium).TextColor(colLabel).SingleLine()
		fn1()
		ui.Text(c, label2).Width(label2W).FontSize(bodySize).FontWeight(weightMedium).TextColor(colLabel).SingleLine()
		fn2()
	})
}

// actionRow is a row of buttons aligned on the grid.
func actionRow(c *ui.Context, fn func()) {
	ui.Row(c).Height(buttonH).Gap(rowGap).AlignItems(ui.Center).Children(fn)
}

// button is a crisp action button; width <= 0 lets it grow flexibly.
func button(c *ui.Context, label string, width float32, onClick func()) ui.Element {
	b := ui.Button(c, label).Height(buttonH).FontSize(bodySize).FontWeight(weightMedium).OnClick(onClick)
	if width > 0 {
		b = b.Width(width)
	}
	return trackDialogControl(c, b)
}

// primaryButton is the high-contrast accent primary action button.
func primaryButton(c *ui.Context, label string, width float32, onClick func()) ui.Element {
	b := ui.PrimaryButton(c, label).Height(buttonH).FontSize(bodySize).FontWeight(weightHeading).OnClick(onClick)
	b = b.Background(colPrimary).BorderColor(colPrimaryPressed).TextColor(colPrimaryText)
	if width > 0 {
		b = b.Width(width)
	}
	return trackDialogControl(c, b)
}

// dangerButton is a clear destructive-tinted button.
func dangerButton(c *ui.Context, label string, width float32, onClick func()) ui.Element {
	b := ui.Button(c, label).Height(buttonH).FontSize(bodySize).FontWeight(weightMedium).TextColor(colDanger).OnClick(onClick)
	if width > 0 {
		b = b.Width(width)
	}
	return trackDialogControl(c, b)
}

// textField is a crisp single-line input sized for the grid; width <= 0 lets it grow.
// Vertical padding is zeroed so mygo's single-line editor centers glyphs precisely
// along the input's vertical midline instead of pushing text toward the bottom border.
func textField(c *ui.Context, value *string, width float32) ui.Element {
	in := ui.TextInput(c, value).Height(rowH-2).Padding(0, 10).FontSize(bodySize).FontWeight(weightInput)
	if width > 0 {
		in = in.Width(width)
	}
	return trackDialogControl(c, in)
}

// inlineField is a compact single-line table input with exact vertical text centering.
func inlineField(c *ui.Context, value *string, width, height, fontSize float32) ui.Element {
	in := ui.TextInput(c, value).Height(height).Padding(0, 8).FontSize(fontSize).FontWeight(weightInput)
	if width > 0 {
		in = in.Width(width)
	}
	return in
}

// searchField is a single-line search input with centered icon and text.
func searchField(c *ui.Context, query *string, placeholder string) ui.Element {
	return ui.SearchField(c, query).Height(rowH-2).Padding(0, 8).FontSize(bodySize).FontWeight(weightInput).Placeholder(placeholder)
}

// 地址类输入默认等宽。指定字体后在该字体内优先使用等宽数字，不覆盖字母字形。
func addressInputStyle(in ui.Element) ui.Element {
	return in.Font(activeAddressFont).FontFeatures("tnum")
}

func monoField(c *ui.Context, value *string, width float32) ui.Element {
	return addressInputStyle(textField(c, value, width))
}

// hint is the readable secondary line under a group.
func hint(c *ui.Context, text string) {
	ui.Text(c, text).FontSize(hintSize).TextColor(colTextMuted)
}

// note draws a crisp inline error banner when text is not empty.
func note(c *ui.Context, text string) {
	if text == "" {
		return
	}
	ui.Row(c).PaddingX(9).PaddingY(5).Background(colDangerBg).Border(1, colDangerBorder).Radius(ctrlRadius).
		AlignItems(ui.Center).Children(func() {
		ui.Text(c, text).FontSize(hintSize).FontWeight(weightRegular).TextColor(colDanger)
	})
}

// footerBar is the unified action bar placed directly above statusBar on all
// secondary windows, giving every dialog an identical bottom rhythm.
func footerBar(c *ui.Context, fn func()) {
	ui.Row(c).MinHeight(buttonH+12).Shrink(0).Padding(6, windowPad).Wrap().Gap(rowGap).AlignItems(ui.Center).
		Background(colSurface).BorderWidth(1, 0, 0, 0).BorderColor(colBorderSoft).Children(fn)
}

// statusBar is the footer strip with high-contrast semantic status tinting.
func statusBar(c *ui.Context, text, version string, busy bool) {
	fg := colLabel
	switch {
	case strings.HasPrefix(text, "✗"):
		fg = colDanger
	case strings.HasPrefix(text, "✓"):
		fg = colSuccess
	case strings.HasPrefix(text, "⚠"):
		fg = colWarn
	case busy:
		fg = colAccent
	}
	ui.Row(c).Height(statusH).Shrink(0).PaddingX(windowPad).Gap(8).AlignItems(ui.Center).
		Background(colStatusBar).
		BorderWidth(1, 0, 0, 0).BorderColor(colBorder).Children(func() {
		if busy {
			ui.Spinner(c).Size(13, 13)
		}
		longNameText(c, text, "", hintSize, fg).Grow(1).FontWeight(weightRegular)
		if version != "" {
			v := strings.TrimPrefix(version, "v")
			ui.Text(c, "Crafted By OAyy").FontSize(hintSize).TextColor(colTextMuted).SingleLine()
			ui.Text(c, "|").FontSize(hintSize).TextColor(colBorder).SingleLine()
			ui.Text(c, "v"+v).FontSize(hintSize).TextColor(colTextMuted).SingleLine()
		}
	})
}

// headerCol is one column caption of an editable list.
type headerCol struct {
	name  string
	width float32
}

// tableHeader puts the column captions over the rows of an editable list.
func tableHeader(c *ui.Context, cols ...headerCol) {
	ui.Row(c).Height(24).Gap(rowGap).AlignItems(ui.Center).Children(func() {
		for _, col := range cols {
			ui.Text(c, col.name).Width(col.width).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel)
		}
	})
}

// monoText shows a crisp console line.
func monoText(c *ui.Context, text string) ui.Element {
	return ui.Text(c, text).Font(monoFont).FontSize(hintSize).TextColor(colText).SingleLine()
}
