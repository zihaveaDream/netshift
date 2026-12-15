package ui

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

// 显式换行与句末标点都可分隔要点。英文标点只匹配后跟空格的情形，
// 保留缩写、小数、网址、IPv4 地址和分号连接的参数列表。
var helpBreaks = strings.NewReplacer(
	"。", "。\n", "；", "；\n", "！", "！\n", "？", "？\n",
	"e.g. ", "e.g. ", "i.e. ", "i.e. ", ". ", ".\n", "; ", ";\n",
)

// 帮助锚点可用 Tab 聚焦。悬浮气泡由原生界面绘制，不占布局高度。
func nsHelp(c *ui.Context, label, text string) ui.Element {
	return nsTip(c, "help", label, text)
}

// 规则用问号，数据来源与统计口径用信息图标，键盘和鼠标共用同一套提示。
func nsTip(c *ui.Context, glyph, label, text string) ui.Element {
	name := strings.TrimSuffix(label, nsLabel("说明", " help")) + nsLabel("说明", " help")
	anchor := ui.Box(c).Size(20, 20).Shrink(0).Radius(10).AlignItems(ui.Center).Justify(ui.Center).
		Focusable().Label(name).Description(text)
	ink := colTextMuted
	if anchor.Hovered() || anchor.FocusVisible() {
		anchor = anchor.Background(colAccentSoft)
		ink = colAccentSoftText
	}
	anchor.Children(func() { nsIcon(c, glyph, 16, ink) })
	ui.TooltipBase(c, anchor, func(tip ui.Element) {
		width, _ := c.Size()
		bg, fg := ui.Hex("#162237"), ui.Hex("#f9fbff")
		if activePalette.Dark {
			bg, fg = ui.Hex("#e9eef7"), ui.Hex("#19263b")
		}
		if activePalette.HighContrast {
			bg, fg = ui.Hex("#000000"), ui.Hex("#ffffff")
		}
		tip.Column().MaxWidth(min(float32(376), width-28)).Padding(11, 14).Gap(6).Radius(8).Background(bg).TextColor(fg).
			Shadow(0, 3, 10, 0, ui.RGBA(15, 30, 59, .18)).
			Children(func() {
				for line := range strings.SplitSeq(helpBreaks.Replace(text), "\n") {
					if point := strings.TrimSpace(line); point != "" {
						ui.Text(c, point).FontSize(hintSize + 1).LineHeight(1.45).FontWeight(weightRegular).TextColor(fg).Wrap()
					}
				}
			}).
			AttachTo(anchor, ui.AnchorTop, ui.AnchorBottom).Margin(0, 0, 6, 0)
	})
	return anchor
}

// 主工作区和二级工具共用的卡片标题，帮助紧跟所属标题，操作靠右。
func nsSection(c *ui.Context, glyph, title, help string, right, body func()) ui.Element {
	return nsCard(c).MinWidth(0).Children(func() {
		ui.Row(c).MinHeight(panelHeaderH+6).Padding(5, panelPad).Gap(7).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(colBorderSoft).Children(func() {
			if glyph != "" {
				nsIcon(c, glyph, 18, colAccent)
			}
			ui.Text(c, title).FontSize(titleSize).FontWeight(weightHeading).TextColor(colText).
				SingleLine().MinWidth(0).Ellipsis("…").Tooltip(title)
			if help != "" {
				nsHelp(c, title, help)
			}
			ui.Spacer(c).Grow(1)
			if right != nil {
				right()
			}
		})
		if body != nil {
			ui.Column(c).Grow(1).MinWidth(0).Padding(panelPad).Gap(rowGap).Children(body)
		}
	})
}
