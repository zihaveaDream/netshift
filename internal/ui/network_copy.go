package ui

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

// 图标只提示操作，鼠标事件仍由整个复制区域处理，不占用原有文字宽度。
func copyIndicator(c *ui.Context, size float32, ink ui.Color) ui.Element {
	return nsIcon(c, "copy", size, ink).Absolute().IgnoreInput(true).
		Label(nsLabel("复制图标", "Copy icon"))
}

// actionToast 构造统一操作提示，固定 ID 便于连续操作时更新同一条通知并重新计时。
func actionToast(kind, title, detail string) ui.Toast {
	timeout := 2 * time.Second
	switch kind {
	case "copy":
		timeout = 1400 * time.Millisecond
	case "warning", "error":
		timeout = 3600 * time.Millisecond
	}
	return ui.Toast{
		ID: "network-action", Type: kind, Title: title, Description: detail, Timeout: timeout,
	}
}

// 使用固定 ID，连续复制时更新提示内容并重新计时，不堆叠多条通知。
func copyWithNotice(c *ui.Context, text, detail string) {
	c.WriteClipboard(text)
	c.AddToast(actionToast("copy", nsLabel("已复制", "Copied"), detail))
}

// actionNoticeStyle 描述一种操作提示的底色、文字、图标与边框配色。
type actionNoticeStyle struct {
	bg, fg, badgeBg, badgeFg, border ui.Color
	icon                             string
	bordered                         bool
}

func actionNoticeStyleFor(kind string) actionNoticeStyle {
	if kind == "copy" {
		// 复制提示保持原有的深色反色样式，深浅与高对比主题下都可读。
		bg, fg := ui.Hex("#162237"), ui.Hex("#f9fbff")
		badgeBg, badgeFg := ui.Hex("#a0f1d1"), ui.Hex("#07593e")
		if activePalette.Dark {
			bg, fg = ui.Hex("#e9eef7"), ui.Hex("#19263b")
			badgeBg, badgeFg = ui.Hex("#087855"), ui.Hex("#ffffff")
		}
		if activePalette.HighContrast {
			bg, fg = ui.Hex("#000000"), ui.Hex("#ffffff")
			badgeBg, badgeFg = fg, bg
		}
		return actionNoticeStyle{bg: bg, fg: fg, badgeBg: badgeBg, badgeFg: badgeFg, icon: "check"}
	}
	// 非复制提示取主题色板，类型色用于图标底色与边框，文字使用正文色保证对比度。
	switch kind {
	case "success":
		return actionNoticeStyle{
			bg: colSuccessBg, fg: colText, badgeBg: colSuccess, badgeFg: colSurface,
			border: colSuccessBorder, bordered: true, icon: "check",
		}
	case "error":
		return actionNoticeStyle{
			bg: colDangerBg, fg: colText, badgeBg: colDanger, badgeFg: colSurface,
			border: colDangerBorder, bordered: true, icon: "close",
		}
	case "warning":
		return actionNoticeStyle{
			bg: colWarnBg, fg: colText, badgeBg: colWarn, badgeFg: colSurface,
			border: colWarnBorder, bordered: true, icon: "alert",
		}
	default:
		return actionNoticeStyle{
			bg: colInfoBg, fg: colText, badgeBg: colInfo, badgeFg: colSurface,
			border: colInfoBorder, bordered: true, icon: "info",
		}
	}
}

// actionNoticeInline 判断短提示是否能一行展示，含换行或字数较多的提示改为上下分行。
func actionNoticeInline(title, detail string) bool {
	return !strings.ContainsAny(title+detail, "\r\n") &&
		utf8.RuneCountInString(title)+utf8.RuneCountInString(detail) <= 24
}

// actionNoticeBody 绘制非复制提示的图标与标题正文，空正文不占额外位置。
func actionNoticeBody(c *ui.Context, notice ui.Toast, style actionNoticeStyle) {
	ui.Box(c).Size(22, 22).Shrink(0).Center().Radius(11).Background(style.badgeBg).
		Children(func() { nsIcon(c, style.icon, 15, style.badgeFg) })
	switch {
	case notice.Title == "" && notice.Description == "":
		// 标题与正文都为空时只保留类型图标。
	case notice.Title == "":
		ui.Text(c, notice.Description).Grow(1).MinWidth(0).FontSize(bodySize).
			FontWeight(weightRegular).TextColor(style.fg).LineHeight(1.35)
	case notice.Description == "":
		ui.Text(c, notice.Title).Grow(1).MinWidth(0).FontSize(bodySize).
			FontWeight(weightHeading).TextColor(style.fg).LineHeight(1.35)
	case actionNoticeInline(notice.Title, notice.Description):
		ui.Row(c).AlignItems(ui.Center).Gap(8).Grow(1).MinWidth(0).Children(func() {
			ui.Text(c, notice.Title).FontSize(bodySize).FontWeight(weightHeading).TextColor(style.fg).
				SingleLine().Shrink(0)
			ui.Text(c, notice.Description).FontSize(bodySize).FontWeight(weightRegular).TextColor(style.fg).
				SingleLine().MinWidth(0).Ellipsis("…")
		})
	default:
		ui.Column(c).AlignItems(ui.Start).Gap(3).Grow(1).MinWidth(0).Children(func() {
			ui.Text(c, notice.Title).FontSize(bodySize).FontWeight(weightHeading).TextColor(style.fg).
				LineHeight(1.35).MinWidth(0)
			ui.Text(c, notice.Description).FontSize(bodySize).FontWeight(weightRegular).TextColor(style.fg).
				LineHeight(1.4).MinWidth(0).Wrap().MaxLines(5).Ellipsis("…")
		})
	}
}

func networkCopyNotices(c *ui.Context) {
	ui.ToastViewportBase(c, func(viewport ui.Element, notices []ui.Toast) {
		viewport.Center().IgnoreInput(true)
		if len(notices) == 0 {
			return
		}
		width, _ := c.Size()
		for _, notice := range notices {
			style := actionNoticeStyleFor(notice.Type)
			toast := ui.ToastBase(c, notice)
			label := nsLabel("操作提示", "Action notification")
			maxWidth := float32(400)
			change, hasChange := notice.Data.(applyChange)
			showChange := hasChange && notice.Type == "success"
			if showChange {
				style.bg = colSurface
				style.bordered = activePalette.HighContrast
			}
			if notice.Type == "copy" {
				label = nsLabel("复制成功", "Copy successful")
				maxWidth = 420
			}
			root := toast.Root.Row().AlignItems(ui.Center).
				Label(label).MaxWidth(min(width-32, maxWidth)).
				Background(style.bg).Radius(12).
				Transition(ui.ElementTransition{
					Duration: 120 * time.Millisecond, Colors: true,
					Enter: &ui.Motion{Y: 4}, Exit: &ui.Motion{Y: -3},
				})
			if style.bordered {
				root = root.Border(1, style.border)
			}
			if showChange {
				root.Gap(13).Padding(10, 15).Shadow(0, 3, 12, 0, ui.RGBA(25, 47, 76, .14)).
					Children(func() { drawApplyChange(c, change) })
				continue
			}
			root.Gap(10).Padding(12, 17).Shadow(0, 5, 18, 0, ui.RGBA(10, 21, 45, .23))
			if notice.Type == "copy" {
				// 复制提示沿用原有的单行布局与图标配色。
				root.Children(func() {
					ui.Box(c).Size(22, 22).Shrink(0).Center().Radius(11).Background(style.badgeBg).
						Children(func() { nsIcon(c, style.icon, 15, style.badgeFg) })
					ui.Text(c, notice.Title).FontSize(bodySize).FontWeight(weightHeading).TextColor(style.fg).
						SingleLine().Shrink(0)
					ui.Text(c, notice.Description).FontSize(bodySize).FontWeight(weightRegular).TextColor(style.fg).
						SingleLine().MinWidth(0).Ellipsis("…")
				})
			} else {
				root.Children(func() { actionNoticeBody(c, notice, style) })
			}
		}
	})
}
