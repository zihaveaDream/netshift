package ui

import (
	"github.com/egoist/mygo/ui"
)

const (
	listMoveW   = 28
	listDeleteW = 56
)

// 新增按钮占满操作列，和已有行的上移、下移、删除共用两侧边界。
func listAddButton(c *ui.Context, onAdd func()) ui.Element {
	ui.Spacer(c).Grow(1)
	label := nsLabel("添加", "Add")
	return button(c, label, 2*listMoveW+listDeleteW+2*rowGap, onAdd).Height(rowH - 2).Label(label).TextColor(colAccent)
}

// listRow is one row of an editable list of the advanced options: the fields
// on the given columns, then the move and delete buttons, all on one line.
func listRow(c *ui.Context, key string, index, total int, cells func(), onUp, onDown, onDelete func()) {
	ui.Row(c.Key(key)).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
		cells()
		ui.Spacer(c).Grow(1)
		iconBtn := func(sym string, disabled bool, onClick func()) {
			fg := colText
			bg := colSurface
			bdr := colBorder
			if disabled {
				fg = colBorder
				bg = colSurfaceSubtle
				bdr = colBorderSoft
			}
			b := ui.ButtonBase(c).Size(listMoveW, rowH-4).Background(bg).Border(1, bdr).Radius(ctrlRadius).
				AlignItems(ui.Center).Justify(ui.Center).Disabled(disabled)
			if !disabled && b.Hovered() {
				b = b.Background(colSurfaceHover).Border(1, colAccent)
			}
			b.OnClick(onClick).Children(func() {
				ui.Text(c, sym).FontSize(hintSize).TextColor(fg).SingleLine()
			})
		}
		iconBtn("↑", index == 0, onUp)
		iconBtn("↓", index >= total-1, onDown)
		ui.Button(c, tr("common.delete")).Size(listDeleteW, rowH-4).Label(tr("common.delete")).FontSize(hintSize).TextColor(colDanger).OnClick(onDelete)
	})
}

// longNameText shows a single-line name with an ellipsis and keeps the full
// text in a tooltip, for long adapter names and other labels that may not fit
// at the current window width. width is usually Grow(1).
func longNameText(c *ui.Context, text, font string, size float32, color ui.Color) ui.Element {
	el := nsTooltip(c, ui.Text(c, text).FontSize(size).TextColor(color).SingleLine().Ellipsis("…").MinWidth(0), text)
	if font != "" {
		el = el.Font(font)
	}
	return el
}

// columnWidths are the widths of the editable lists, so the header and the
// rows share one grid.
const (
	colIP     float32 = 156
	colMask   float32 = 156
	colGW     float32 = 160
	colMetric float32 = 72
	colDNS    float32 = 260
)
