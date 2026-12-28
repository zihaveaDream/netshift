package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
)

// 各工具共用分流设置的标签列，随语言和字号变化，单位为 DIP。
func toolLabelWidth() float32 {
	return max(labelW, bodySize*localeWidth(6.5, 8))
}

func toolFormRow(c *ui.Context, label string, controls func()) {
	formRowW(c, label, toolLabelWidth(), controls)
}

// 多行选项与首行标签对齐，换行时不侵入标签列。
func toolField(c *ui.Context, label string, content func()) {
	ui.Row(c).Gap(rowGap).AlignItems(ui.Start).Children(func() {
		ui.Row(c).Width(toolLabelWidth()).Shrink(0).Height(rowH).AlignItems(ui.Center).Children(func() {
			ui.Text(c, label).FontSize(bodySize).FontWeight(weightMedium).TextColor(colLabel).SingleLine()
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(unit).Children(content)
	})
}

// 按实际可用宽度等分一组选项，窄窗按整组换行。
func toolChoiceGrid(c *ui.Context, count, maxCols int, minCell float32, choices func()) {
	width, _ := c.Size()
	gap := 2 * unit
	room := width - 2*(windowPad+panelPad+1) - toolLabelWidth() - rowGap
	columns := max(1, min(maxCols, int((room+gap)/(minCell+gap))))
	grid := func() {
		ui.Grid(c).Columns(columns).Gap(gap).Children(choices)
	}
	if count > 3*columns {
		ui.Scroll(c).Height(3*(rowH+4) + 2*gap).MarginEnd(-panelPad).Children(func() {
			ui.Column(c).PaddingEnd(panelPad).Children(grid)
		})
	} else {
		grid()
	}
}

// 短列表按内容展开，长列表在卡片内滚动，滚动条留在右侧内边距。
func toolList(c *ui.Context, label string, count, visible int, lineH float32, rows func()) {
	if count <= visible {
		ui.Column(c).MinWidth(0).Children(rows)
		return
	}
	ui.Scroll(c).Label(label).Height(float32(visible) * lineH).MarginEnd(-panelPad).Children(func() {
		ui.Column(c).PaddingEnd(panelPad).MinWidth(0).Children(rows)
	})
}

type toolFact struct{ label, value, font string }

func toolFacts(c *ui.Context, columns int, facts ...toolFact) {
	ui.Grid(c).Columns(columns).Gap(colGap).Children(func() {
		for _, item := range facts {
			ui.Column(c).Gap(unit).MinWidth(0).Children(func() {
				longNameText(c, item.label, "", hintSize, colTextMuted)
				longNameText(c, emptyDash(item.value), item.font, bodySize, colText).FontWeight(weightMedium)
			})
		}
	})
}

// 无结果和首次使用共用布局。下一步通常指向固定操作栏，避免重复按钮。
func toolEmpty(c *ui.Context, glyph, title, next string) ui.Element {
	return ui.Column(c).Grow(1).MinWidth(0).Center().Padding(12, 8).Gap(5).Children(func() {
		nsIcon(c, glyph, 22, colTextMuted)
		ui.Text(c, title).TextAlign(ui.Center).FontSize(bodySize).FontWeight(weightMedium).TextColor(colText).Wrap()
		if next != "" {
			ui.Text(c, next).TextAlign(ui.Center).FontSize(hintSize).TextColor(colTextMuted).Wrap()
		}
	})
}

// 只给只读数据提供整行复制。图标始终保留宽度，移动鼠标不会改变数值起点。
func (a *App) toolReading(c *ui.Context, label, value string, labelWidth float32) {
	value = strings.TrimSpace(value)
	valid := value != "" && value != "—" && value != "-"
	field := strings.TrimRight(label, "：:")
	name := nsLabel("复制：", "Copy: ") + field
	row := ui.ButtonBase(c).MinHeight(rowH).MinWidth(0).PaddingX(6).Gap(6).
		Radius(ctrlRadius).AlignItems(ui.Center).Disabled(!valid).Label(name)
	ink := colText
	active := valid && (row.Hovered() || row.FocusVisible())
	if valid {
		row = nsTooltip(c, row.KeepFocus().Cursor(ui.CursorPointer), nsLabel("单击复制：", "Click to copy: ")+value).OnClick(func() {
			copyWithNotice(c, value, field)
			a.setStatus("✓ " + nsLabel("已复制：", "Copied: ") + field + "  " + value)
		})
		if active {
			row = row.Background(colAccentSoft)
			ink = colAccentSoftText
		}
	} else {
		ink = colTextMuted
	}
	row.Children(func() {
		ui.Text(c, label).Width(labelWidth).Shrink(0).FontSize(hintSize).TextColor(colLabel).SingleLine()
		ui.Text(c, emptyDash(value)).Grow(1).MinWidth(0).Font(monoFont).FontSize(bodySize).
			FontWeight(weightMedium).TextColor(ink).SingleLine().Ellipsis("…")
		ui.Box(c).Size(16, 16).Shrink(0).Center().Children(func() {
			if active {
				nsIcon(c, "copy", 15, ink).IgnoreInput(true)
			}
		})
	})
}

func toolHead(c *ui.Context) ui.Element {
	return ui.Row(c).Height(rowH).PaddingX(7).Gap(rowGap).AlignItems(ui.Center).
		Background(colSurfaceSubtle).Radius(ctrlRadius)
}

func toolHeading(c *ui.Context, label string, width float32) ui.Element {
	t := longNameText(c, label, "", hintSize, colLabel).FontWeight(weightHeading)
	if width > 0 {
		return t.Width(width).Shrink(0)
	}
	return t.Grow(1)
}

// 分页放在筛选行下方，不与标题、筛选计数和导出操作抢占同一行。
func toolPager(c *ui.Context, page *int, pages int) {
	if pages <= 1 {
		return
	}
	ui.Row(c).Wrap().Gap(2 * unit).AlignItems(ui.Center).Justify(ui.End).Children(func() {
		quickChip(c, nsLabel("‹ 上一页", "‹ Prev"), *page == 0, func() { *page -= 1 }).Width(78)
		pill(c, fmt.Sprintf(nsLabel("第 %d / %d 页", "Page %d / %d"), *page+1, pages), colLabel, colSurfaceSubtle, colBorderSoft)
		quickChip(c, nsLabel("下一页 ›", "Next ›"), *page >= pages-1, func() { *page += 1 }).Width(78)
		quickChip(c, nsLabel("末页", "Last"), *page >= pages-1, func() { *page = pages - 1 })
	})
}

func toolDataRow(c *ui.Context) ui.Element {
	row := ui.Row(c).MinHeight(rowH+6).PaddingX(7).Gap(rowGap).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(colBorderSoft)
	if row.Hovered() {
		row = row.Background(colSurfaceHover)
	}
	return row
}
