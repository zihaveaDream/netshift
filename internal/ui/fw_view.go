package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

func (a *App) fwShield() string {
	s := &a.fw
	if s.reading && s.policyErr == "" && len(s.policy.Profiles) == 0 {
		return "防火墙设置"
	}
	if s.policyErr != "" {
		return "状态不完整"
	}
	seen := make(map[string]bool)
	enabled := 0
	for _, p := range s.policy.Profiles {
		if seen[p.Name] || len(p.Missing) != 0 {
			return "状态不完整"
		}
		seen[p.Name] = true
		if p.Enabled {
			enabled++
		}
	}
	if len(seen) != 3 || !seen[fw.Domain] || !seen[fw.Private] || !seen[fw.Public] {
		return "状态不完整"
	}
	switch enabled {
	case 3:
		return "防护已开启"
	case 0:
		return "防护已关闭"
	default:
		return "部分开启"
	}
}

func (a *App) fwWorkspaceView(c *ui.Context, w, h float32) {
	s := &a.fw
	if s.viewCtx == nil && a.main != nil && a.main.IsVisible() && !a.main.IsMinimized() {
		a.fwResume()
	}
	header, footer := max(rowH+14, float32(44)), max(rowH+4, float32(34))
	line := max(rowH+4, float32(32))
	gap := float32(8)
	pad := float32(14)
	if w < 820 {
		pad = 8
		gap = 5
	}
	w -= 2 * (pad + panelPad)
	tight := w < 790
	admin := func() {
		nsAction(c, "", "请求管理员模式（重启）", a.fwElevate).Shrink(0).Disabled(s.writing || a.Launch.Elevating)
	}
	ui.Column(c).Fill().Padding(gap, pad).Children(func() {
		nsCard(c).Fill().PaddingX(panelPad).Children(func() {
			next := s.tab
			ui.Row(c).Height(header).Shrink(0).AlignItems(ui.Center).Gap(8).BorderWidth(0, 0, 1, 0).BorderColor(colBorderSoft).Children(func() {
				ui.Tabs(c, &next, fwTabNames...)
				ui.Spacer(c).Grow(1)
				if s.tab != fwPorts && s.showReading && !tight {
					ui.Spinner(c).Size(14, 14)
					if s.policy.Version == "" && len(s.policy.Rules) == 0 {
						hint(c, "读取规则中")
					}
				}
				if !a.launchIsElevated() {
					if tight {
						nsTooltip(c, nsAction(c, "keys", "", a.fwElevate).Label("请求管理员模式（重启）"), "请求管理员模式并重启").Disabled(s.writing || a.Launch.Elevating)
					} else {
						admin()
					}
				}
				nsTooltip(c, nsAction(c, "shield", a.fwShield(), a.fwOpenProfiles).Shrink(0), "查看配置文件、默认动作与管理限制")
			})
			if next != s.tab {
				a.fwSelectTab(next)
			}
			v := a.fwView()
			room := h - header - footer - 4*gap - 2
			if n := len(s.trail); n > 0 {
				room -= line
				ui.Row(c).Height(line).Shrink(0).Gap(10).AlignItems(ui.Center).Children(func() {
					nsTooltip(c, button(c, fwTabNames[s.trail[n-1].tab], 0, a.fwBack), "返回来源，恢复原筛选和位置")
					if v.Source == nil {
						hint(c, "已解除来源条件")
						return
					}
					nsTooltip(c, ui.Text(c, v.Source.Summary).Grow(1).MinWidth(0).SingleLine().Ellipsis("…"), v.Source.Summary)
					label := "全部规则"
					if s.tab == fwPorts {
						label = "全部端口"
					}
					button(c, label, 0, func() {
						v.Source = nil
						v.ClearFilters()
					})
				})
			}
			if problems := a.fwSourceProblems(s.tab != fwPorts); problems != "" {
				room -= line
				ui.Row(c).Height(line).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
					nsTooltip(c, ui.Text(c, problems).TextColor(colDanger).FontSize(hintSize).SingleLine().Grow(1).MinWidth(0).Ellipsis("…"), problems)
					nsAction(c, "", "详情", func() { a.fwDetails("数据来源", problems) })
					nsAction(c, "refresh", "重试", a.fwRefresh)
				})
			}
			room = max(0, room)
			var portDisplay fwPortDisplay
			ui.Column(c).Height(room).MarginY(gap).Shrink(0).Key(v).Children(func() {
				switch s.tab {
				case fwPorts:
					portDisplay = a.fwPortsPage(c, w, room)
				case fwRules:
					a.fwRulesPage(c, w, room)
				case fwConnections:
					a.fwConnectionsPage(c, w, room)
				case fwAccess:
					a.fwAccessPage(c, w, room)
				case fwHistory:
					a.fwHistoryPage(c, w, room)
				}
			})
			ui.Row(c).Height(footer).Shrink(0).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(colBorderSoft).Gap(8).Children(func() {
				text := v.feedback()
				if v.Notice == "" && s.tab == fwAccess && !s.traffic.logEnabled {
					text = "记录只保存在内存中，关闭记录后清空。"
				}
				if v.Notice == "" && s.tab == fwPorts && v.portHold != nil {
					text = "详情已固定，收起后更新列表"
				}
				if v.Notice == "" && portDisplay.quiet {
					return
				}
				if v.Notice == "" && s.tab == fwRules && s.reading && s.policy.Version == "" {
					if len(s.policy.Rules) > 0 {
						text = fmt.Sprintf("已识别 %d 条规则，正在读取匹配条件", len(s.policy.Rules))
					} else {
						text = "正在读取 Windows 防火墙规则"
					}
				}
				if v.Notice == "" && portDisplay.message != "" {
					a.fwPortFeedback(c, portDisplay)
				} else {
					nsTooltip(c, ui.Text(c, text).SingleLine().MinWidth(0).Grow(1).FontSize(hintSize).TextColor(colLabel).Ellipsis("…"), text)
				}
				if v.Notice != "" {
					nsAction(c, "", "查看详情", func() { a.fwDetails("操作结果", text) })
					nsAction(c, "", "收起", func() { v.Notice = "" })
				}
				if s.tab == fwConnections && v.flow.mode == connFlowMode {
					v.flow.footer(c, w)
				} else if s.tab != fwAccess || s.traffic.logEnabled {
					fwPager(c, v)
				}
			})
		})
	})
	if !a.mainModalOpen() && c.Shortcut(0, ui.KeyEscape) {
		a.fwBack()
	}
}

// 搜索框绑定当前视图，关键词与筛选器从相同的视图读取。
func (a *App) fwSearch(c *ui.Context, placeholder string, width float32) {
	v := a.fwView()
	field := textField(c, &v.Query, width).Placeholder(placeholder).Label(placeholder)
	if a.fw.focusSearch {
		field.Focus()
		a.fw.focusSearch = false
	}
	if field.Changed() {
		v.ResetScroll()
	}
	if field.Focused() && v.Query != "" && field.Shortcut(0, ui.KeyEscape) {
		v.Query = ""
		v.ResetScroll()
	}
}

// 不把纯数字搜索作为文本子串。端口段的两个端点都须合法。
func fwMatches(query string, ports []string, fields ...string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	if strings.Trim(q, "0123456789") == "" {
		for _, list := range ports {
			if fw.ContainsPort(list, q) {
				return true
			}
		}
		return false
	}
	for _, field := range fields {
		if strings.Contains(strings.ToLower(field), q) {
			return true
		}
	}
	return false
}

func (a *App) fwNoMatch(c *ui.Context) {
	v := a.fwView()
	ui.Column(c).Grow(1).MinHeight(0).Center().Gap(8).Children(func() {
		nsIcon(c, "search", 22, colTextMuted)
		ui.Text(c, "没有匹配的记录").FontSize(bodySize).FontWeight(weightMedium).TextColor(colText)
		button(c, "清除筛选", 0, v.ClearFilters)
	})
}

type fwDialog struct {
	Title, Cancel string
	Error         string
	quick         *trafficQuickDraft
	Width         float32
	Drawer        bool
	Body, Actions func(*ui.Context)
	Confirm       func(*ui.Context) // 必选的确认条件固定在正文之外
	Dirty, Locked func() bool
	hideCancel    bool
	OnClose       func()
	scroll        ui.ScrollState
	entered       bool
	focusID       uint64
	restoreFocus  bool
}

// 子弹窗取代父窗内容时，MyGo 会释放父窗的控件。每个窗口复用一个句柄，
// 返回时重新绑定原控件，仅在当帧可用时恢复一次焦点。
type fwFocusKey struct{}
type fwFocusPass struct {
	dialog *fwDialog
	target ui.Handle
}

func fwFocusFor(c *ui.Context) *fwFocusPass {
	return ui.Local(c.Root(), fwFocusKey{}, func() fwFocusPass { return fwFocusPass{} })
}

func trackDialogControl(c *ui.Context, e ui.Element) ui.Element {
	pass := fwFocusFor(c)
	if pass == nil || pass.dialog == nil {
		return e
	}
	d := pass.dialog
	if d.restoreFocus && d.focusID != 0 && d.focusID == e.ID() {
		e.Bind(&pass.target)
	} else if !d.restoreFocus && e.Focused() {
		d.focusID = e.ID()
	}
	return e
}

func (a *App) fwTop() *fwDialog {
	stack := a.fw.dialogs
	if len(stack) == 0 {
		return nil
	}
	return stack[len(stack)-1]
}

func (a *App) fwPush(d fwDialog) *fwDialog {
	a.cancelPortQuickCheck()
	if h := &a.fw.history; h.readingPlan {
		h.planSerial++
		h.readingPlan = false
	}
	a.fw.dialogs = append(a.fw.dialogs, &d)
	a.invalidateWindows("main")
	return &d
}

func (a *App) fwPop() {
	if d := a.fwTop(); d != nil {
		stack := a.fw.dialogs
		stack[len(stack)-1] = nil
		a.fw.dialogs = stack[:len(stack)-1]
		if parent := a.fwTop(); parent != nil {
			parent.restoreFocus = true
		}
		if d.OnClose != nil {
			d.OnClose()
		}
		a.invalidateWindows("main")
	}
}

func (a *App) fwCloseAll() {
	for n := len(a.fw.dialogs); n > 0; n-- {
		a.fwPop()
	}
}

func (a *App) fwDismiss(d *fwDialog) {
	if d != a.fwTop() || (d.Locked != nil && d.Locked()) {
		return
	}
	if d.Dirty == nil || !d.Dirty() {
		a.fwPop()
		return
	}
	a.fwPush(fwDialog{
		Title: "放弃未保存的更改", Cancel: "继续编辑",
		Body: func(c *ui.Context) { fwCaption(c, "关闭后将丢弃当前草稿。") },
		Actions: func(c *ui.Context) {
			dangerButton(c, "放弃更改", fwButtonWidth("放弃更改"), func() {
				a.fwPop()
				if a.fwTop() == d {
					a.fwPop()
				}
			})
		},
	})
}

func (a *App) fwDetails(title, text string) {
	a.fwPush(fwDialog{
		Title: title, Cancel: "关闭",
		Body: func(c *ui.Context) { ui.Text(c, text).FontSize(bodySize).Wrap() },
	})
}

func fwPanel(c *ui.Context, body func()) {
	ui.Column(c).Shrink(0).Gap(9).Padding(14, 16).Radius(cardRadius).Background(colSurface).Border(1, colBorderSoft).Children(body)
}

func fwCaption(c *ui.Context, text string) {
	ui.Text(c, text).FontSize(hintSize).TextColor(colTextMuted).Wrap()
}

func fwSummary(c *ui.Context, glyph, title, detail string, tone int) {
	fwSummaryWithIcon(c, nil, glyph, title, detail, tone)
}

func fwSummaryWithIcon(c *ui.Context, bitmap *ui.Bitmap, glyph, title, detail string, tone int) {
	fg, bg, _ := trafficToneColors(tone)
	ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
		ui.Box(c).Size(42, 42).Shrink(0).Radius(12).Background(bg).Center().Children(func() {
			if bitmap != nil {
				ui.Image(c, bitmap).Size(30, 30)
			} else {
				nsIcon(c, glyph, 23, fg)
			}
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
			ui.Text(c, title).FontSize(bodySize + 2).FontWeight(weightHeading).TextColor(colText).Wrap()
			if detail != "" {
				fwCaption(c, detail)
			}
		})
	})
}

func fwMoreButton(c *ui.Context, label string, open *bool) {
	prefix, glyph := "查看", "plus"
	if *open {
		prefix, glyph = "收起", "close"
	}
	ui.Row(c).Children(func() {
		nsAction(c, glyph, prefix+label, func() { *open = !*open })
	})
}

func (a *App) fwDialogs(c *ui.Context) {
	if a.fw.elevateHere {
		a.launchDialogs(c)
		a.fw.elevateHere = a.Launch.ConfirmElevate
		return
	}
	d := a.fwTop()
	if d == nil {
		return
	}
	w, h := c.Size()
	open := true
	// 整个弹窗栈共用遮罩，切换子弹窗时不替换最初的打开控件。
	var initialFocus ui.Element
	focus := fwFocusFor(c)
	focus.dialog = d
	width := d.Width
	if width == 0 {
		width = 800
	}
	draw := func() {
		content := ui.Column(c.Key(d)).Gap(12)
		if d.Drawer {
			content.Fill()
		} else {
			content.Width(min(width, w-104)).MaxHeight(h - 88)
		}
		content.Children(func() {
			locked := d.Locked != nil && d.Locked()
			header := ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(0)
			if d.Drawer {
				header.Padding(0, 0, 10, 0).BorderWidth(0, 0, 1, 0).BorderColor(colBorderSoft)
			}
			header.Children(func() {
				title := ui.Text(c, d.Title).FontWeight(weightHeading).FontSize(bodySize + 3).TextColor(colText).Grow(1).MinWidth(0)
				if len([]rune(d.Title)) > 30 {
					nsTooltip(c, title.SingleLine().Ellipsis("…"), d.Title)
				} else {
					title.Wrap()
				}
				if d.Drawer {
					nsTooltip(c, nsAction(c, "close", "", func() { a.fwDismiss(d) }).Label("关闭侧栏").Width(buttonH).Shrink(0).Disabled(locked), "关闭（Esc）")
				}
			})
			// 侧栏只有正文随字段数滚动；错误和确认条件占用正文空间，不移动底栏。
			body := ui.Scroll(c).MinHeight(0).Shrink(1).TrackScroll(&d.scroll)
			if d.Drawer {
				body.Grow(1)
			} else {
				body.MaxHeight(max(80, h-154-buttonH))
			}
			body.Children(func() {
				ui.Column(c).Gap(10).PaddingEnd(14).Shrink(0).Children(func() { d.Body(c) })
			})
			if d.Confirm != nil {
				d.Confirm(c)
			}
			if fwDraftReadMessage(d.Error) {
				a.fwDraftReadBanner(c, d.Error)
			} else if d.Error != "" {
				a.fwDialogError(c, d.Error)
			}
			ui.Row(c).Wrap().Shrink(0).AlignItems(ui.Center).Gap(8).Padding(10, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(colBorderSoft).Children(func() {
				label := d.Cancel
				if label == "" {
					label = "取消"
				}
				if !d.hideCancel {
					cancel := button(c, label, fwButtonWidth(label), func() { a.fwDismiss(d) }).Disabled(locked).Shrink(0)
					if (!d.entered || d.restoreFocus) && !locked {
						initialFocus = cancel
					}
				}
				ui.Spacer(c).Grow(1)
				if d.Actions != nil {
					d.Actions(c)
				}
			})
		})
	}
	layer := c.Key(&a.fw.dialogs)
	if d.Drawer {
		// 使用与 Modal 相同的原生对话框层，保留遮罩、Esc、Tab 焦点范围和返回路径。
		ui.DialogBase(layer, &open, func(backdrop, panel ui.Element) {
			backdrop.Background(ui.RGBA(0, 0, 0, .32))
			panel.Absolute().Top(0).Right(0).Width(min(w-48, width+40)).Height(h).Column().
				Padding(16, 20).Background(c.Theme().Background).BorderWidth(0, 0, 0, 1).BorderColor(colBorderSoft).
				Shadow(-6, 0, 20, 0, ui.RGBA(0, 0, 0, .15)).Label("右侧面板：" + d.Title)
			draw()
		})
	} else {
		ui.Modal(layer, &open, draw)
	}
	if d.restoreFocus {
		if target := c.Resolve(focus.target); target.Valid() && target.ID() == d.focusID && !target.IsDisabled() {
			initialFocus = target
		}
	}
	focus.dialog = nil
	d.restoreFocus = false
	if !open {
		a.fwDismiss(d)
	} else if initialFocus.Valid() && d == a.fwTop() {
		// MyGo 在 Modal 返回前记录打开时的焦点，提前 Focus 会错误记录取消按钮。
		initialFocus.Focus()
		d.entered = true
	}
}

// 读取状态固定在操作区上方，长表单滚动时也能看到预览暂不可用的原因。
func (a *App) fwDraftReadBanner(c *ui.Context, message string) {
	if message == fwPolicyChecking {
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(8).Padding(7, 10).Radius(ctrlRadius).Background(colAccentSoft).Children(func() {
			ui.Spinner(c).Size(15, 15).Shrink(0)
			ui.Text(c, message).FontSize(bodySize - 1).TextColor(colAccentSoftText).Grow(1).MinWidth(0).Wrap()
		})
		return
	}
	ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(8).Padding(6, 10).Radius(ctrlRadius).Background(colDangerBg).Children(func() {
		nsIcon(c, "alert", 16, colDanger)
		ui.Text(c, message).FontSize(bodySize - 1).TextColor(colDanger).Grow(1).MinWidth(0).Wrap()
		if reason := a.fwProblems(); reason != "" {
			nsAction(c, "info", "查看原因", func() { a.fwDetails(message, reason) }).Label("配置预览：查看原因").Shrink(0)
		}
		button(c, "重新读取", fwButtonWidth("重新读取"), a.fwRetryDraftRead).Label("配置预览：重新读取").Disabled(a.fw.writing || a.fw.reading).Shrink(0)
	})
}

func (a *App) fwDialogError(c *ui.Context, message string) {
	ui.Row(c).Shrink(0).Gap(8).AlignItems(ui.Center).Padding(6, 10).Radius(ctrlRadius).Background(colDangerBg).Children(func() {
		nsIcon(c, "alert", 16, colDanger)
		head, _, more := strings.Cut(message, "\n")
		if len([]rune(head)) > 52 {
			head, more = "操作未完成，请查看原因。", true
		}
		ui.Text(c, head).Grow(1).MinWidth(0).FontSize(bodySize).TextColor(colDanger).Wrap()
		if more {
			fwAction(c, "查看原因", 76, colDanger, func() { a.fwDetails("操作未完成", message) })
		}
	})
}
