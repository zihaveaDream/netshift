package ui

import (
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

// 防火墙各页与 DHCP 历史共用表头、卡片色板和行分隔线。
// 列宽不含表头的左右内边距和列间距，滚动条在卡片内边距中独占一条轨道。
const (
	fwGridInset float32 = 7
	fwGridGap   float32 = 6
	fwButtonGap float32 = 4
)

func fwGridWidth(width float32, columns int) float32 {
	return max(0, width-2*fwGridInset-float32(columns-1)*fwGridGap)
}

// 操作组采用最长标签的宽度，留出两侧内边距；空间不足时由外层换行。
func fwButtonWidth(labels ...string) float32 {
	n := 0
	for _, label := range labels {
		n = max(n, utf8.RuneCountInString(label))
	}
	return max(float32(80), float32(n)*bodySize+36)
}

func fwGridHead(c *ui.Context, body func()) {
	toolHead(c).Gap(fwGridGap).PaddingX(fwGridInset).Shrink(0).Children(body)
}

func fwHeading(c *ui.Context, title string, width float32) ui.Element {
	return toolHeading(c, title, width).TextAlign(ui.Center)
}

// 后台刷新插入或删除前方的记录时，尽量保持当前页内正在阅读的对象和行内偏移。
// 不切换页码、不保存事件正文。主动改变筛选、排序或页码由 ResetScroll/goPage 解除。
type fwScrollAnchor struct {
	key   any
	index int
}

func fwRowIdentity[T any](row T) any {
	switch r := any(row).(type) {
	case fw.TrafficAccessEvent:
		return r.Seq
	case *trafficConnRow:
		return r.Key
	case fw.Rule:
		return r.Key()
	case fw.Snapshot:
		return r.ID
	case trafficPortGroup:
		return r.Key
	}
	return nil
}

// 最后一行定位可能用远大于内容高度的滚动值。先在浮点域限定范围，再转行号。
func fwFirstVisibleRow(offset, stride float32, count int) int {
	if !(offset > 0) || !(stride > 0) || count <= 1 {
		return 0
	}
	row := float64(offset) / float64(stride)
	if row >= float64(count-1) {
		return count - 1
	}
	return int(row)
}

func fwKeepReadingRow[T any](v *fwViewState, rows []T) {
	previous := v.anchor
	v.anchor = fwScrollAnchor{}
	if len(rows) == 0 || v.portHold != nil {
		return
	}
	stride := rowH + 11
	index := -1
	if v.Current != "" && v.Expanded[v.Current] {
		for i, r := range rows {
			if fwRowIdentity(r) == v.Current {
				index = i
				break
			}
		}
		if index < 0 {
			return
		}
	} else if v.Scroll.Y <= 0 {
		return
	}
	if previous.key != nil && (previous.index >= len(rows) || fwRowIdentity(rows[previous.index]) != previous.key) {
		for i, r := range rows {
			if fwRowIdentity(r) == previous.key {
				v.Scroll.Y = max(0, v.Scroll.Y+float32(i-previous.index)*stride)
				break
			}
		}
	}
	if index < 0 {
		index = fwFirstVisibleRow(v.Scroll.Y, stride, len(rows))
	}
	v.anchor = fwScrollAnchor{key: fwRowIdentity(rows[index]), index: index}
}

func fwGridScroll[T any](c *ui.Context, v *fwViewState, label string, rows []T, draw func(T)) {
	fwKeepReadingRow(v, rows)
	ui.Scroll(c).Label(label).TrackScroll(&v.Scroll).Grow(1).MinHeight(0).MarginEnd(-panelPad).Children(func() {
		ui.Column(c).PaddingEnd(panelPad).Children(func() {
			// 大页只绘制视口附近的等高行。展开后按实际内容布局，避免错算详情高度。
			start, end := 0, len(rows)
			stride := rowH + 11
			expanded := false
			for _, open := range v.Expanded {
				if open {
					expanded = true
					break
				}
			}
			if len(rows) > 100 && !expanded {
				_, h := c.Size()
				start = min(max(0, len(rows)-int(h/stride)-20), max(0, fwFirstVisibleRow(v.Scroll.Y, stride, len(rows))-8))
				end = min(len(rows), start+int(h/stride)+20)
				if start > 0 {
					ui.Box(c).Shrink(0).Height(float32(start) * stride)
				}
			}
			for _, row := range rows[start:end] {
				draw(row)
			}
			if end < len(rows) {
				ui.Box(c).Shrink(0).Height(float32(len(rows)-end) * stride)
			}
		})
	})
}

func fwGridRow(c *ui.Context, key string, selected bool, body func(), detail func()) {
	row := ui.Column(c.Key(key)).Shrink(0).PaddingX(fwGridInset).PaddingY(5).Gap(unit).BorderWidth(0, 0, 1, 0).BorderColor(colBorderSoft)
	if selected {
		row.Background(colSurface.Mix(colAccentSoft, 0.48))
	} else if row.Hovered() {
		row.Background(colSurfaceHover)
	}
	row.Children(func() {
		ui.Row(c).MinHeight(rowH).AlignItems(ui.Center).Gap(fwGridGap).Children(body)
		if detail != nil {
			detail()
		}
	})
}

func fwText(c *ui.Context, value string, width float32, main bool) ui.Element {
	size, fg := hintSize, colTextMuted
	if main {
		size, fg = bodySize, colText
	}
	text := ui.Text(c, value).FontSize(size).TextColor(fg).SingleLine().Ellipsis("…").MinWidth(0).Width(width).TextAlign(ui.Center)
	if main {
		text.FontWeight(weightMedium)
	}
	return text
}

func fwData(c *ui.Context, value string, width float32, main bool) ui.Element {
	return fwText(c, value, width, main).Font(monoFont).FontFeatures("tnum")
}

// 高频操作使用等宽的完整文字按钮，保持默认、悬停和键盘焦点的边界相同。
func fwAction(c *ui.Context, label string, width float32, color ui.Color, click func()) ui.Element {
	b := ui.ButtonBase(c).Width(width).Shrink(0).Height(max(buttonH-4, 26)).PaddingX(2).Radius(ctrlRadius).Center().Label(label).OnClick(click)
	if b.Hovered() || b.FocusVisible() {
		b.Background(colAccentSoft)
	}
	if b.Pressed() {
		b.Background(colSurfacePressed)
	}
	return trackDialogControl(c, b).Children(func() {
		ui.Text(c, label).FontSize(bodySize - 1).FontWeight(weightMedium).TextColor(color).SingleLine().Shrink(0).TextAlign(ui.Center)
	})
}

func fwActionRow(c *ui.Context, width float32, count int, draw func(float32)) {
	ui.Row(c).Width(width).Shrink(0).Gap(fwButtonGap).Center().Children(func() {
		draw((width - float32(count-1)*fwButtonGap) / float32(count))
	})
}
