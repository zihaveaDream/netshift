package ui

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
)

// 工作区共享一个原生主窗口，切换时保留各自的编辑数据。
type networkPage uint8

const (
	pageNetwork networkPage = iota
	pagePresets
	pageSnapshots
	pageToolbox
	pageFirewall
)

func (a *App) switchNetworkPage(page networkPage) {
	if a.work.page == page || a.mainModalOpen() {
		return
	}
	if a.work.page == pageNetwork {
		a.finishAddressInput()
	}
	if a.work.page == pageFirewall {
		a.fwSuspend()
	}
	if page == pageSnapshots {
		ad, _ := a.currentAdapterOK()
		id := draftKey(ad)
		if !a.work.historyVisited || id != a.work.historyAdapter {
			a.Snap.Adapter = snapshotFilterAllAdapters
			a.snapshotHistoryFocus()
			a.work.historyVisited = true
			a.work.historyAdapter = id
		}
	}
	a.work.toolHistory = false
	a.work.page = page
	if page == pageFirewall {
		a.fwResume()
	}
	a.invalidateWindows("main")
}

func (a *App) showNetworkPage()     { a.switchNetworkPage(pageNetwork) }
func (a *App) openPresets()         { a.switchNetworkPage(pagePresets) }
func (a *App) openSnapshotHistory() { a.switchNetworkPage(pageSnapshots) }
func (a *App) openToolbox()         { a.switchNetworkPage(pageToolbox) }
func (a *App) openFirewall()        { a.switchNetworkPage(pageFirewall) }

func (a *App) openToolHistory() {
	a.openSnapshotHistory()
	a.work.toolHistory = a.work.page == pageSnapshots
}

func networkSideInset(width float32) float32 { return max(float32(0), (width-1320)/2) }

func (a *App) networkNavigation(c *ui.Context, width, h float32) {
	compact := width < 980
	pad, gap := float32(17), float32(22)
	if compact {
		pad, gap = 12, 10
	}
	ui.Row(c).Height(h).Shrink(0).PaddingX(pad+networkSideInset(width)).Gap(gap).AlignItems(ui.Center).Background(colSurface).BorderWidth(0, 0, 1, 0).BorderColor(colBorderSoft).Children(func() {
		// 标准最小窗宽仍保留名称，空间不足时先收起装饰图标。
		if width >= 680 {
			ui.Row(c).AlignItems(ui.Center).Gap(8).PaddingX(2).Children(func() {
				if width >= 790 {
					ui.Image(c, networkLogo).Size(29, 29)
				}
				ui.Text(c, "NetShift").Font("Segoe UI, sans-serif").FontSize(20).FontWeight(700).SingleLine().TextColor(colText)
			})
		}
		if !compact {
			ui.Box(c).Width(8)
		}
		nav := func(id networkPage, name, label string, click func()) {
			fg, weight := colLabel, weightRegular
			tab := ui.ButtonBase(c).Height(h - 1).AlignItems(ui.Center).Justify(ui.Center).Gap(7).PaddingX(4)
			if id == a.work.page {
				fg, weight = colAccent, weightHeading
				tab = tab.BorderWidth(0, 0, 3, 0).BorderColor(colAccent)
			} else {
				tab = tab.OnClick(click)
				if tab.Hovered() {
					fg = colAccent
				}
			}
			tab.Label(label).Children(func() {
				if !compact {
					nsIcon(c, name, 18, fg)
				}
				ui.Text(c, label).FontSize(bodySize).FontWeight(weight).TextColor(fg).SingleLine()
			})
		}
		nav(pageNetwork, "network", nsLabel("网络配置", "Network"), a.showNetworkPage)
		nav(pagePresets, "layers", nsLabel("预设方案", "Profiles"), a.openPresets)
		nav(pageSnapshots, "history", nsLabel("配置历史", "History"), a.openSnapshotHistory)
		nav(pageFirewall, "shield", nsLabel("防火墙", "Firewall"), a.openFirewall)
		nav(pageToolbox, "box", nsLabel("工具箱", "Toolbox"), a.openToolbox)
		ui.Spacer(c).Grow(1)
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			dark := activePalette.Dark
			glyph, tip := "moon", nsLabel("切换深色", "Switch to dark")
			if dark {
				glyph, tip = "sun", nsLabel("切换浅色", "Switch to light")
			}
			nsTooltip(c, nsAction(c, glyph, "", func() { a.toggleNetworkTheme(false) }).Label(tip), tip).Disabled(a.busyNow())
			ui.Box(c).Size(1, 18).Background(colBorderSoft)
			label := nsLabel("外观", "Appearance")
			text := label
			if width < 885 {
				text = ""
			}
			nsTooltip(c, nsAction(c, "palette", text, a.openAppearance).Label(label), label)
		})
	})
}

// 快捷切换只保存主题字段；保留外观窗口中尚未保存的字号和颜色。
func (a *App) toggleNetworkTheme(contrast bool) {
	a.appearanceEnsureLoaded()
	current := a.Appearance.Applied
	next := current
	switch {
	case contrast && current.EffectiveTheme() == model.AppearanceThemeHighContrast:
		next.Theme = a.work.beforeContrast
	case contrast:
		a.work.beforeContrast = current.Theme
		next.Theme = model.AppearanceThemeHighContrast
	case activePalette.Dark:
		next.Theme = ""
	default:
		next.Theme = model.AppearanceThemeDark
	}
	draft := a.Appearance.Draft
	a.Appearance.Draft = next
	if err := a.appearanceApplyDraft(); err == nil {
		draft.Theme = next.Theme
	}
	a.Appearance.Draft = draft
}

func (a *App) mainStatusBar(c *ui.Context) {
	width, _ := c.Size()
	text := a.statusText()
	if text == "就绪" {
		text = tr("main.status.ready")
	}
	fg := colTextMuted
	switch {
	case strings.HasPrefix(text, "✗"):
		fg = colDanger
	case strings.HasPrefix(text, "✓"):
		fg = colSuccess
	case a.busyNow():
		fg = colAccent
	}
	ui.Row(c).Height(statusH).Shrink(0).PaddingX(windowPad+networkSideInset(width)).Gap(8).AlignItems(ui.Center).
		Background(colSurface).BorderWidth(1, 0, 0, 0).BorderColor(colBorderSoft).Children(func() {
		role := tr("main.status.standard")
		if a.elevated {
			role = tr("main.status.admin")
		}
		nsIcon(c, "shield", 15, colTextMuted)
		ui.Text(c, role).FontSize(hintSize).TextColor(colTextMuted).SingleLine()
		ui.Box(c).Size(1, 13).Background(colBorderSoft)
		if a.busyNow() {
			ui.Spinner(c).Size(13, 13)
		}
		nsTooltip(c, ui.Text(c, text).SingleLine().MinWidth(0).Grow(1).FontSize(hintSize).TextColor(fg).Ellipsis("…"), text)
		label := nsLabel("高对比", "High contrast")
		if a.Appearance.Applied.EffectiveTheme() == model.AppearanceThemeHighContrast {
			label = nsLabel("标准对比", "Standard")
		}
		nsAction(c, "split", label, func() { a.toggleNetworkTheme(true) }).Height(statusH - 2).Disabled(a.busyNow())
		nsAction(c, "keys", nsLabel("快捷键", "Shortcuts"), func() { a.work.KeysOpen = true }).Height(statusH - 2)
		ui.Box(c).Size(1, 13).Background(colBorderSoft)
		mainAboutLink(c, a.Version(), a.openAbout)
	})
}

// 署名、版本号及中间的空白共用一个点击区域，常态保持原有排版。
func mainAboutLink(c *ui.Context, version string, open func()) {
	link := nsTooltip(c, ui.ButtonBase(c).Height(statusH-4).Shrink(0).Gap(8).PaddingX(4).MarginX(-4).
		AlignItems(ui.Center).Radius(5).Cursor(ui.CursorPointer).
		Label(tr("toolbox.about")), tr("window.about")).Description(tr("toolbox.about.desc")).OnClick(open)
	fg := colTextMuted
	if link.Hovered() || link.FocusVisible() {
		link.Background(colAccentSoft)
		fg = colAccentSoftText
	}
	link.Children(func() {
		ui.Text(c, "Crafted By OAyy").Font("Segoe UI, sans-serif").FontSize(hintSize).TextColor(fg).SingleLine().Shrink(0)
		ui.Text(c, "v"+strings.TrimPrefix(version, "v")).FontSize(hintSize).TextColor(fg).SingleLine().Shrink(0)
	})
}

func (a *App) networkAuxDialogs(c *ui.Context) {
	w := &a.work
	width, height := c.Size()
	switch {
	case w.KeysOpen:
		ui.Modal(c, &w.KeysOpen, func() {
			ui.Column(c).Width(min(420, width-64)).Gap(12).Children(func() {
				ui.Text(c, nsLabel("快捷键", "Shortcuts")).FontSize(titleSize).FontWeight(weightHeading)
				for _, r := range [][3]string{
					{"F5", "刷新数据", "Refresh"}, {"Ctrl + F", "搜索常用方案", "Search profiles"},
					{"Ctrl + 1–9", "填入常用方案", "Fill a profile"}, {"Ctrl + O", "预设方案", "Profiles"},
					{"Ctrl + S", "存为方案", "Save profile"}, {"Ctrl + Z", "撤销表单编辑", "Undo edit"},
					{"Ctrl + Enter", "预览变更", "Preview changes"}, {"Ctrl + H", "配置历史", "History"},
					{"Ctrl + D", "DHCP 历史", "DHCP history"}, {"Ctrl + L", "操作日志", "Log"},
					{"Esc", "关闭当前弹层或子窗口", "Dismiss the overlay or child window"},
				} {
					ui.Row(c).Gap(12).Children(func() {
						ui.Text(c, nsLabel(r[1], r[2])).Grow(1)
						ui.Text(c, r[0]).Font(monoFont).TextColor(colAccent)
					})
				}
				button(c, tr("common.close"), 90, func() { w.KeysOpen = false }).AlignSelf(ui.End)
			})
		})
	case w.ResetOpen:
		ad, ok := a.currentAdapterOK()
		if w.resetKey == "" {
			w.resetKey = draftKey(ad)
		}
		if !ok || draftKey(ad) != w.resetKey {
			w.ResetOpen = false
			w.resetKey = ""
			return
		}
		res := ui.AlertDialog(c, &w.ResetOpen, nsLabel("重置草稿", "Reset draft"),
			nsLabel("将以下网卡的草稿重置为当前生效值：", "Revert the draft to live settings for: ")+ad.Name,
			tr("common.cancel"), nsLabel("重置", "Reset"))
		if res == 1 && !a.busyNow() {
			a.discardCurrentDraft()
		}
		if !w.ResetOpen {
			w.resetKey = ""
		}
	case w.DiffOpen:
		ui.Modal(c, &w.DiffOpen, func() {
			ui.Column(c).Width(min(630, width-68)).Gap(12).Children(func() {
				ui.Text(c, nsLabel("草稿差异", "Draft changes")).FontSize(titleSize).FontWeight(weightHeading)
				if a.draftExternalNote() {
					hint(c, tr("main.draft.external"))
				}
				list := a.draftChanges()
				if len(list) == 0 {
					hint(c, tr("main.draft.aligned"))
				} else {
					ui.Scroll(c).Height(min(float32(len(list))*37, height-264)).Gap(5).Children(func() {
						for _, change := range list {
							ui.Row(c.Key("diff-" + change.ID)).Height(32).Shrink(0).Gap(10).AlignItems(ui.Center).Children(func() {
								ui.Text(c, change.Label).Width(96).FontWeight(weightHeading).SingleLine()
								longNameText(c, change.Live, "", bodySize, colTextMuted).Grow(1)
								nsIcon(c, "arrow", 16, colAccent)
								longNameText(c, change.Current, "", bodySize, colAccent).Grow(1)
								nsAction(c, "undo", tr("main.draft.restore"), func() { a.restoreDraftField(change.ID) }).Disabled(a.busyNow())
							})
						}
					})
				}
				ui.Divider(c)
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					nsTooltip(c, nsAction(c, "copy", tr("main.draft.copy_group"), func() { a.copyQuickFillGroup(c) }), nsLabel("复制草稿中的全部地址、掩码、网关和 DNS", "Copy all draft addresses, masks, gateways and DNS"))
					ui.Spacer(c).Grow(1)
					button(c, tr("common.close"), 80, func() { w.DiffOpen = false })
					primaryButton(c, nsLabel("预览变更", "Preview changes"), localeWidth(105, 148), func() {
						w.DiffOpen = false
						a.finishAddressInput()
						a.applyNow()
					}).Disabled(a.busyNow() || len(list) == 0 || a.formError() != nil)
				})
			})
		})
	}
}
