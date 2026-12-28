package ui

import (
	"github.com/egoist/mygo/ui"

	"netshift/internal/netcfg"
	"netshift/internal/routing"
)

func routeChoiceGrid(c *ui.Context, count int, choices func()) {
	toolChoiceGrid(c, count, 3, 12*bodySize+32, choices)
}

// 整格可勾选。CIDR 常显，点分掩码保留在提示、无障碍名称和已选清单中。
func routeChoice(c *ui.Context, target routing.Target, selected bool, label string) bool {
	cidr := target.CIDR()
	choice := nsTooltip(c, ui.Checkbox(c.Key(target.Key()), &selected, cidr).Label(label), cidr+nsLabel("  掩码：", "  Mask: ")+target.Mask).
		Height(rowH + 4).PaddingX(10).Radius(ctrlRadius).AlignItems(ui.Center).
		Font(monoFont).FontSize(bodySize).Cursor(ui.CursorPointer)
	bg, fg, border := colSurfaceSubtle, colText, colBorderSoft
	if selected {
		bg, fg, border = colAccentSoft, colAccentSoftText, colAccent
		choice.FontWeight(weightHeading)
	} else if activePalette.HighContrast {
		border = colControlBorder
	}
	if choice.Hovered() || choice.FocusVisible() {
		border = colAccent
		if !selected {
			bg = colSurfaceHover
		}
	}
	choice.Background(bg).TextColor(fg).Border(1, border)
	return choice.Changed()
}

// 已选项保持原顺序；长清单在组内滚动，给网关和路由选项留出空间。
func routeTargetList(c *ui.Context, targets []routing.Target, ad netcfg.Adapter, ordinal func(int) string, remove func(int)) {
	rows := func() {
		for i, target := range targets {
			row := toolDataRow(c.Key(target.Key())).MinHeight(rowH + 4)
			row.Children(func() {
				ui.Text(c, ordinal(i+1)).Width(34).FontSize(bodySize).TextColor(colLabel).SingleLine()
				longNameText(c, target.CIDR(), monoFont, bodySize, colText).Label(nsLabel("已选网段 ", "Selected network ") + target.CIDR()).Grow(1)
				longNameText(c, target.Mask, monoFont, hintSize, colTextMuted).Width(10 * hintSize)
				ui.Row(c).Width(10 * hintSize).Center().Children(func() {
					if routing.IsDirectOn(ad.IPv4, ad.Masks, target.Net, target.Mask) {
						pill(c, nsLabel("直连，跳过添加", "Direct, skip"), colSuccess, colSuccessBg, colSuccessBorder)
					} else if ad.Name != "" {
						hint(c, nsLabel("经网关转发", "Via gateway"))
					}
				})
				removeButton := nsTooltip(c, nsAction(c, "close", nsLabel("移除", "Remove"), func() { remove(i) }).
					Shrink(0), nsLabel("移除 ", "Remove ")+target.CIDR())
				if removeButton.Hovered() || removeButton.FocusVisible() {
					removeButton.Background(colDangerBg).TextColor(colDanger)
				}
			})
		}
	}
	toolList(c, nsLabel("已选网段列表", "Selected networks"), len(targets), 3, rowH+4, rows)
}

func routeRemovalWarning(c *ui.Context) {
	ui.Row(c).Gap(7).AlignItems(ui.Center).Padding(7, 10).Radius(ctrlRadius).
		Background(colWarnBg).Border(1, colWarnBorder).Children(func() {
		nsIcon(c, "alert", 16, colWarn)
		ui.Text(c, nsLabel("将移除此网卡经所选网关的默认路由，可能改变上网出口。", "Removing this adapter's default route via the selected gateway may change internet access.")).
			Grow(1).MinWidth(0).FontSize(hintSize).TextColor(colWarn).Wrap()
	})
}
