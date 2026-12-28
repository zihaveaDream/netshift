package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"netshift/internal/store"
)

// 工具箱条目对应的图标色块：沿用主题语义色，在明暗与高对比主题下都保持可读。
type toolboxTone struct {
	fg ui.Color
	bg ui.Color
}

// 工具箱单个入口的数据，图标与配色按功能分组，标题和说明沿用既有翻译键。
type toolboxEntry struct {
	glyph     string
	tone      toolboxTone
	titleKey  string
	descKey   string
	windowKey string // 仅原生工具窗口使用，主窗页签和系统入口留空
	click     func()
}

// toolboxGroup 是按用途归并的一组工具入口。
type toolboxGroup struct {
	glyph   string
	title   string
	entries []toolboxEntry
}

// ToolboxView 在独立渲染时复用主窗口的工具箱页面。
func (a *App) ToolboxView(c *ui.Context) {
	width, height := c.Size()
	a.toolboxPage(c, width, height-statusH, false)
}

// 工具箱按用途分组，原生子窗口通过 windowKey 显示打开状态。
func (a *App) toolboxGroups() []toolboxGroup {
	blue := toolboxTone{fg: colInfo, bg: colInfoBg}
	green := toolboxTone{fg: colSuccess, bg: colSuccessBg}
	violet := toolboxTone{fg: colAccentSoftText, bg: colAccentSoft}
	amber := toolboxTone{fg: colWarn, bg: colWarnBg}
	return []toolboxGroup{
		{
			glyph: "network", title: nsLabel("连接与诊断", "Diagnostics"),
			entries: []toolboxEntry{
				{glyph: "network", tone: blue, titleKey: "toolbox.ping.title", descKey: "toolbox.ping.desc", windowKey: "ping", click: a.openPing},
				{glyph: "speed", tone: green, titleKey: "toolbox.diag.title", descKey: "toolbox.diag.desc", windowKey: "diag", click: a.openDiag},
				{glyph: "monitor", tone: blue, titleKey: "toolbox.overview.title", descKey: "toolbox.overview.desc", windowKey: "overview", click: a.openAdapterOverview},
				{glyph: "calc", tone: violet, titleKey: "toolbox.subnet.title", descKey: "toolbox.subnet.desc", windowKey: "subnet", click: a.openSubnet},
				{glyph: "port", tone: green, titleKey: "main.hardware.connections", descKey: "toolbox.connections.desc", click: a.openNetworkConnections},
			},
		},
		{
			glyph: "sliders", title: nsLabel("配置与切换", "Configuration"),
			entries: []toolboxEntry{
				{glyph: "split", tone: amber, titleKey: "toolbox.route.title", descKey: "toolbox.route.desc", windowKey: "route", click: a.openRoute},
				{glyph: "clock", tone: green, titleKey: "toolbox.dhcp.title", descKey: "toolbox.dhcp.desc", windowKey: "dhcp-history", click: a.openDHCPHistory},
				{glyph: "layers", tone: blue, titleKey: "toolbox.environments.title", descKey: "toolbox.environments.desc", windowKey: "environments", click: a.openEnvironments},
				{glyph: "rotate", tone: violet, titleKey: "toolbox.snapshots.title", descKey: "toolbox.snapshots.desc", click: a.openToolHistory},
				{glyph: "box", tone: blue, titleKey: "toolbox.transfer.title", descKey: "toolbox.transfer.desc", windowKey: "transfer", click: a.openTransfer},
			},
		},
		{
			glyph: "shield", title: nsLabel("系统与维护", "Maintenance"),
			entries: []toolboxEntry{
				{glyph: "shield", tone: amber, titleKey: "toolbox.sysnet.title", descKey: "toolbox.sysnet.desc", windowKey: "sysnet", click: a.openSysNet},
				{glyph: "globe", tone: green, titleKey: "toolbox.ipv6.title", descKey: "toolbox.ipv6.desc", windowKey: "ipv6", click: a.openIPv6},
				{glyph: "palette", tone: violet, titleKey: "toolbox.appearance.title", descKey: "toolbox.appearance.desc", windowKey: "appearance", click: a.openAppearance},
				{glyph: "history", tone: green, titleKey: "toolbox.log.title", descKey: "toolbox.log.desc", windowKey: "log", click: a.openLog},
			},
		},
	}
}

// 工具保持分组和顺序。由主窗传入实际工作区尺寸，独立窗口只扣除状态栏。
func (a *App) toolboxPage(c *ui.Context, width, height float32, embedded bool) {
	useTheme(c)
	a.localeEnsureLoaded()
	columns := width >= localeWidth(780, 900)
	compact := width < 900 || !columns
	tilePad, iconBox, textGap := float32(10), float32(34), float32(11)
	if compact {
		tilePad, iconBox, textGap = 7, 28, 7
	}
	groups := a.toolboxGroups()
	longest := 1
	for _, group := range groups {
		longest = max(longest, len(group.entries))
	}
	tileH := max(float32(50), rowH+18)
	if columns {
		available := height - 2*windowPad - 2*panelPad - panelHeaderH - 8 - float32(longest-1)*rowGap
		tileH = min(96, max(tileH, available/float32(longest)))
	}
	// 整张卡片共用底色与边框，工具入口和问号分别响应鼠标与键盘。
	toolCard := func(entry toolboxEntry) {
		title, help := tr(entry.titleKey), tr(entry.descKey)
		w := a.wins[entry.windowKey]
		opened := w != nil && !w.IsDestroyed()
		tile := ui.Row(c.Key(entry.titleKey)).MinWidth(0).MinHeight(tileH).PaddingEnd(tilePad).Gap(6).
			AlignItems(ui.Center).Radius(ctrlRadius+2).Background(colSurfaceSubtle).Border(1, colBorderSoft)
		if tile.Hovered() || activePalette.HighContrast {
			tile.BorderColor(colControlBorder)
		}
		if tile.Hovered() {
			tile.Background(colSurfaceHover)
		}
		tile.Children(func() {
			open := ui.ButtonBase(c).MinHeight(tileH - 2).PaddingY(4).PaddingStart(tilePad).MinWidth(0).Grow(1).
				Gap(textGap).Radius(ctrlRadius).Cursor(ui.CursorPointer).Label(title).Description(help).OnClick(entry.click)
			ink := colText
			switch {
			case open.Pressed():
				tile.Background(colSurfacePressed).BorderColor(colAccent)
			case open.FocusVisible():
				tile.Background(colAccentSoft).BorderColor(colAccent)
				ink = colAccentSoftText
			}
			open.Children(func() {
				ui.Box(c).Size(iconBox, iconBox).Shrink(0).Radius(ctrlRadius).Background(entry.tone.bg).Center().Children(func() {
					nsIcon(c, entry.glyph, 19, entry.tone.fg)
				})
				ui.Column(c).Grow(1).MinWidth(0).AlignItems(ui.Start).Gap(2).Children(func() {
					ui.Text(c, title).FillWidth().FontWeight(weightMedium).FontSize(bodySize).TextColor(ink).MinWidth(0).Wrap()
					if opened {
						ui.Row(c).Gap(unit).AlignItems(ui.Center).Children(func() {
							nsIcon(c, "monitor", 13, colAccent)
							ui.Text(c, nsLabel("已打开", "Open")).FontSize(hintSize).TextColor(colLabel).SingleLine()
						})
					}
				})
			})
			nsHelp(c, title, help)
		})
	}
	drawGroup := func(group toolboxGroup) {
		card := nsSection(c, group.glyph, group.title, "", nil, func() {
			count := 1
			if !columns && width >= localeWidth(472, 540) {
				count = 2
			}
			ui.Grid(c).Columns(count).Gap(rowGap).Children(func() {
				for _, entry := range group.entries {
					toolCard(entry)
				}
			})
		})
		if columns {
			card.Basis(0).Grow(1)
		}
	}
	ui.Column(c).Key("toolbox-page").Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		ui.Scroll(c).Key("toolbox-scroll").Grow(1).Children(func() {
			var frame ui.Element
			if columns {
				frame = ui.Row(c).AlignItems(ui.Stretch)
			} else {
				frame = ui.Column(c)
			}
			frame.Padding(windowPad).Gap(colGap).Children(func() {
				for _, group := range groups {
					drawGroup(group)
				}
			})
		})
		if !embedded {
			statusBar(c, a.statusText(), a.Version(), a.busyNow())
		}
	})
}

// PingView draws the C-class ping screen with compact 254-cell grid, host
// selection for one-click "填入静态 IP", plus unified footerBar & statusBar.
func (a *App) PingView(c *ui.Context) {
	useTheme(c)
	a.localeEnsureLoaded()
	headerRight := func() {
		pill(c, fmt.Sprintf(nsLabel("进度 %d/254", "Progress %d/254"), a.Ping.Done), colInfo, colInfoBg, colInfoBorder)
		pill(c, fmt.Sprintf(nsLabel("在线 %d", "%d online"), a.Ping.Online), colSuccess, colSuccessBg, colSuccessBorder)
	}
	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		ui.Column(c).Grow(1).MinHeight(0).Padding(windowPad).Gap(colGap).Children(func() {
			nsSection(c, "network", tr("ping.settings.title"), "", func() {
				button(c, nsLabel("按当前网卡填入", "Use adapter subnet"), localeWidth(146, 188), func() {
					if ip := a.currentAdapter().CurrentIP(); ip != "" {
						if i := lastDot(ip); i > 0 {
							a.Ping.Prefix = ip[:i]
							a.setStatus("已填入当前网卡网段 " + a.Ping.Prefix)
						}
					} else {
						a.setStatus("✗ 当前网卡暂无 IPv4 地址")
					}
				}).Disabled(a.Ping.Running)
			}, func() {
				ui.Grid(c).Columns(3).Gap(colGap).Children(func() {
					for _, field := range []struct {
						label, example string
						value          *string
					}{
						{nsLabel("网段：", "Subnet:"), "192.168.1", &a.Ping.Prefix},
						{nsLabel("并发：", "Workers:"), "32", &a.Ping.WorkersText},
						{nsLabel("超时 (ms)：", "Timeout (ms):"), "1000", &a.Ping.TimeoutText},
					} {
						ui.Row(c).Gap(unit).MinWidth(0).AlignItems(ui.Center).Children(func() {
							ui.Text(c, field.label).FontSize(bodySize).TextColor(colLabel).SingleLine().Shrink(0)
							monoField(c, field.value, 0).Grow(1).MinWidth(0).Label(field.label).Placeholder(field.example).Disabled(a.Ping.Running)
						})
					}
				})
				if a.Ping.Running || a.Ping.Done > 0 {
					ui.Progress(c, float64(a.Ping.Done)/254.0).Height(5)
				}
			})
			nsSection(c, "monitor", nsLabel("探测结果", "Results"),
				nsLabel("点击主机号可单点重测。填入静态 IP 只修改主窗口草稿。无应答时占用状态未知，使用前请核对分配记录。",
					"Click a host number to check it again. Filling in an address only edits the main draft. No response means occupancy is unknown."),
				headerRight, func() {
					ui.Scroll(c).Grow(1).MinHeight(0).MarginEnd(-panelPad).Children(func() {
						ui.Grid(c).Columns(16).PaddingEnd(panelPad).Gap(2).Children(func() {
							for n := 1; n <= 254; n++ {
								n := n
								bg := colUnknown
								fg := colText
								bdr := colBorderSoft
								bdrW := float32(1)
								switch a.Ping.State[n] {
								case 1:
									bg = colOnline
									fg = colAccentText
									bdr = colOnlineBorder
								case 2:
									bg = colOffline
									fg = colOfflineText
									bdr = colBorderSoft
								}
								if a.Ping.SelectedHost == n {
									bdr = colAccent
									bdrW = 2
								}
								cell := ui.ButtonBase(c.Key(n)).Height(max(22, hintSize+9)).MinWidth(0).
									Background(bg).Border(bdrW, bdr).Radius(min(ctrlRadius, 5)).
									AlignItems(ui.Center).Justify(ui.Center)
								if (cell.Hovered() || cell.FocusVisible()) && a.Ping.State[n] != 1 {
									cell = cell.Background(colSurfaceHover).Border(bdrW, colAccent)
								}
								if a.Ping.State[n] == 1 {
									cell = nsTooltip(c, cell, fmt.Sprintf("%s.%d 在线  %d ms", a.Ping.Prefix, n, a.Ping.RTT[n]))
								} else if a.Ping.State[n] == 2 {
									cell = nsTooltip(c, cell, fmt.Sprintf("%s.%d 无应答，地址占用状态未知", a.Ping.Prefix, n))
								} else {
									cell = nsTooltip(c, cell, fmt.Sprintf("点击选中并探测 %s.%d", a.Ping.Prefix, n))
								}
								cell.OnClick(func() {
									a.Ping.SelectedHost = n
									a.setStatus(fmt.Sprintf("正在探测 %s.%d …", a.Ping.Prefix, n))
									go a.probeOne(n)
								}).Children(func() {
									ui.Text(c, strconv.Itoa(n)).Font(monoFont).FontSize(hintSize).TextColor(fg).SingleLine()
								})
							}
						})
					})
					ui.Row(c).Wrap().Gap(colGap).AlignItems(ui.Center).Children(func() {
						legend(c, colOnline, nsLabel("在线", "Online"))
						legend(c, colOffline, nsLabel("无应答（未知）", "No response (unknown)"))
						legend(c, colUnknown, nsLabel("未探测", "Not probed"))
						if n := a.Ping.SelectedHost; n > 0 {
							ui.Spacer(c).Grow(1)
							selected := fmt.Sprintf(nsLabel("已选主机 .%d", "Selected .%d"), n)
							pill(c, selected, colInfo, colInfoBg, colInfoBorder)
						}
					})
				}).Grow(1)
		})
		footerBar(c, func() {
			if a.Ping.Running {
				dangerButton(c, tr("ping.stop"), 104, a.stopPing)
			} else {
				primaryButton(c, tr("ping.start"), 104, a.startPing)
			}
			button(c, tr("ping.copy_online"), localeWidth(164, 184), func() {
				ips := a.onlineIPs()
				if len(ips) == 0 {
					a.setActionStatus("ping", nsLabel("复制地址", "Copy addresses"), "✗ 暂无在线主机可复制")
					return
				}
				copyWithNotice(c, strings.Join(ips, "\n"), fmt.Sprintf(nsLabel("%d 个在线 IP", "%d active IPs"), len(ips)))
				a.setStatus(fmt.Sprintf("✓ 已复制 %d 个在线 IP 到剪贴板", len(ips)))
			}).Disabled(a.Ping.Online == 0)
			useLabel := tr("ping.set_static")
			if a.Ping.SelectedHost > 0 {
				useLabel = trf("ping.set_static_host", map[string]string{"host": strconv.Itoa(a.Ping.SelectedHost)})
			}
			button(c, useLabel, localeWidth(164, 184), a.useSelectedPingIP).Disabled(a.Ping.SelectedHost <= 0)
			ui.Spacer(c).Grow(1)
			button(c, tr("common.close"), 84, func() { a.closeWindow("ping") })
		})
		statusBar(c, a.statusText(), a.Version(), a.Ping.Running)
	})
}

// LogView shows the recent entries of network_config.log with unified chrome:
// the last logTailLines lines at first, 加载更早 for the lines above them,
// and two copies with distinct scopes, the lines shown and the whole file.
// Where the shown lines sit in the file comes from the store's last read.
func (a *App) LogView(c *ui.Context) {
	useTheme(c)
	a.localeEnsureLoaded()
	tail, known := a.logTail()
	rangeText := logRangeText(tail)
	shownText, matched, total, filtered := a.displayedLogText()
	rotCfg, rotNotice, _ := a.logRotationActive()
	hasText := strings.TrimSpace(shownText) != ""
	exportLabel := nsLabel("导出完整日志", "Export full log")
	if filtered {
		exportLabel = nsLabel("导出全部匹配记录", "Export all matches")
	}
	rotLabel := "日志轮换：关"
	if rotCfg.Enabled {
		rotLabel = fmt.Sprintf("日志轮换：开 (%s × %d 份)", byteSizeText(rotCfg.MaxBytes), rotCfg.Keep)
	}
	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		ui.Column(c).Grow(1).Padding(windowPad).Gap(rowGap).Children(func() {
			nsSection(c, "history", tr("log.title"), "", func() {
				if a.Log.Loading {
					pill(c, nsLabel("正在读取", "Reading"), colInfo, colInfoBg, colInfoBorder)
				}
				if known && rangeText != "" && tail.Err == "" {
					pill(c, rangeText, colInfo, colInfoBg, colInfoBorder)
				}
			}, func() {
				longNameText(c, logFileText(a.store.LogPath(), tail, known), monoFont, hintSize, colTextMuted)
				if tail.Err != "" {
					note(c, rangeText)
				}
				if tail.BudgetHit && tail.Err == "" {
					hint(c, logBudgetHint(tail))
				}
				if refusal := logWholeRefusal(tail, known); refusal != "" {
					hint(c, refusal)
				}
				ui.Row(c).Gap(rowGap).AlignItems(ui.Center).Children(func() {
					ui.Row(c).Width(toolLabelWidth()).Gap(unit).AlignItems(ui.Center).Children(func() {
						ui.Text(c, nsLabel("筛选：", "Filter:")).FontSize(bodySize).TextColor(colLabel)
						nsTip(c, "info", nsLabel("日志筛选与导出", "Log filters and export"),
							nsLabel("筛选仅作用于已加载的日志：日期如 2026-12-14，网卡和操作按包含匹配；完整导出默认导出整个文件，设有筛选时导出全部匹配记录。",
								"Filters apply only to the loaded log: dates like 2026-12-14 and adapter/operation substring matches. Full export writes the whole file by default, or all matching entries when a filter is set."))
					})
					ui.Grid(c).Columns(3).Gap(rowGap).Grow(1).MinWidth(0).Children(func() {
						for _, field := range []struct {
							label string
							value *string
						}{
							{nsLabel("日期", "Date"), &a.Log.FilterDate},
							{nsLabel("网卡", "Adapter"), &a.Log.FilterAdapter},
							{nsLabel("操作", "Action"), &a.Log.FilterOperation},
						} {
							ui.Column(c).MinWidth(0).Gap(unit).Children(func() {
								ui.Text(c, field.label).FontSize(hintSize).TextColor(colTextMuted)
								input := inlineField(c, field.value, 0, rowH-2, bodySize).MinWidth(0).Label(field.label)
								if field.value == &a.Log.FilterDate {
									input.Font(activeAddressFont).Placeholder("YYYY-MM-DD")
								}
							})
						}
					})
				})
				ui.Row(c).Wrap().Gap(2 * unit).AlignItems(ui.Center).Children(func() {
					if filtered {
						pill(c, fmt.Sprintf(nsLabel("筛选出 %d / %d 条", "%d / %d matches"), matched, total), colInfo, colInfoBg, colInfoBorder)
						quickChip(c, nsLabel("清除筛选", "Clear filters"), false, func() {
							a.Log.FilterDate = ""
							a.Log.FilterAdapter = ""
							a.Log.FilterOperation = ""
							a.Log.invalidateFilter()
						})
					}
					ui.Spacer(c).Grow(1)
					if doc := a.Log.exportDoc; a.Log.exporting && doc != nil {
						quickChip(c, "取消导出", doc.ctx.Err() != nil, func() {
							doc.stop()
							a.setStatus("正在取消导出…")
						})
					} else {
						quickChip(c, exportLabel, a.Log.exporting || a.Log.ConfirmExport, a.startLogExport)
					}
					quickChip(c, rotLabel, false, func() {
						if rotCfg.Enabled {
							a.disableLogRotation()
							return
						}
						a.Log.ConfirmRotation = true
					})
				})
				if rotNotice != "" {
					hint(c, rotNotice)
				}
				if !hasText {
					switch {
					case a.Log.Loading:
						ui.Spacer(c).Grow(1)
					case tail.Err != "":
						toolEmpty(c, "alert", nsLabel("未能读取日志", "Log unavailable"), nsLabel("检查文件路径和访问权限，然后刷新日志", "Check the path and permissions, then refresh"))
					case filtered && strings.TrimSpace(a.LogText) != "":
						toolEmpty(c, "search", nsLabel("没有匹配当前筛选条件的记录。", "No matches in the loaded log"), nsLabel("修改条件或清除筛选", "Edit or clear the filters"))
					default:
						toolEmpty(c, "history", nsLabel("暂无操作日志", "No log entries"), nsLabel("应用 IP 配置或分流路由后，刷新日志查看记录", "Refresh after applying an IP or routing change"))
					}
					return
				}
				ui.Scroll(c).Grow(1).MinHeight(0).Background(colCodeBg).Radius(ctrlRadius).Children(func() {
					ui.Column(c).Padding(10, 16, 10, 10).Gap(2).Children(func() {
						for _, line := range strings.Split(shownText, "\n") {
							ui.Text(c, line).Font(monoFont).FontSize(hintSize).TextColor(colCodeText).Wrap()
						}
					})
				})
			}).Grow(1)
		})
		footerBar(c, func() {
			button(c, tr("log.refresh"), 104, a.refreshLog)
			// At the top budget 加载更早 cannot reach further back; the hint says so.
			if known && tail.Truncated && tail.Err == "" && !tail.BudgetMaxed && !a.Log.Loading {
				button(c, tr("log.load_more"), 132, a.loadMoreLog)
			}
			button(c, tr("log.copy_shown"), 124, func() { a.copyShownLog(c) }).Disabled(!hasText)
			button(c, logWholeLabel(tail, known), 0, func() { a.copyWholeLog(c) }).Disabled(!logWholeAllowed(tail, known))
			ui.Spacer(c).Grow(1)
			button(c, tr("common.close"), 84, func() { a.closeWindow("log") })
		})
		statusBar(c, a.statusText(), a.Version(), a.busyNow() || a.Log.Loading || a.Log.exporting)
	})
	if a.Log.ConfirmRotation {
		res := ui.AlertDialog(c, &a.Log.ConfirmRotation, "启用日志轮换",
			fmt.Sprintf("当前默认关闭。启用后（仅本次运行有效，重启后恢复关闭）：\n\n- 当日志达到 %s 时，先把 network_config.log 复制为同目录的时间戳备份并回读校验，然后开始新日志。\n- 保留数：最多创建 %d 份轮换备份；达到 %d 份后停止轮换，不会自动删除任何备份或已有用户文件。\n- 影响：审计日志会分散在多个文件中，查看更早记录需打开备份文件；已有备份与文件不会被覆盖。\n\n确定启用日志轮换吗？", byteSizeText(store.DefaultLogRotationBytes), store.DefaultLogRotationKeep, store.DefaultLogRotationKeep),
			"取消", "确认开启")
		switch res {
		case 1:
			a.enableLogRotation()
		case 0:
			a.setStatus("已取消启用日志轮换，保持默认关闭")
		}
	}
	if a.Log.ConfirmExport {
		path := a.Log.PendingExport
		res := ui.AlertDialog(c, &a.Log.ConfirmExport, "确认覆盖导出文件",
			fmt.Sprintf("文件已存在：\n%s\n\n覆盖后该文件原有内容将被替换，确定覆盖吗？", path),
			"取消", "确认覆盖")
		switch res {
		case 1:
			doc := a.Log.exportDoc
			a.Log.exportDoc = nil
			a.Log.PendingExport = ""
			a.Log.ConfirmExport = false
			a.writeLogExport(path, doc, true)
		case 0:
			a.cancelPendingLogExport()
			a.setStatus("已取消导出，原文件保持不变")
		default:
			if !a.Log.ConfirmExport {
				a.cancelPendingLogExport()
			}
		}
	}
}

// legend draws one colour of the ping grid with its meaning.
func legend(c *ui.Context, color ui.Color, label string) {
	ui.Row(c).Gap(unit).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Size(12, 12).Background(color).Border(1, colBorder).Radius(2)
		ui.Text(c, label).FontSize(hintSize).TextColor(colTextMuted)
	})
}

// probeOne pings a single host of the screen's network.
func (a *App) probeOne(n int) {
	prefix := strings.TrimSuffix(strings.TrimSpace(a.Ping.Prefix), ".")
	if prefix == "" {
		a.setActionStatus("ping", "Ping", "✗ 请先填写网段前缀")
		return
	}
	ip := fmt.Sprintf("%s.%d", prefix, n)
	r := pingOne(ip, a.Ping.Timeout)
	a.post(func() {
		prevOnline := a.Ping.State[n] == 1
		if r.Online {
			a.Ping.State[n] = 1
			a.Ping.RTT[n] = r.RTT
			if !prevOnline {
				a.Ping.Online++
			}
			a.setActionStatus("ping", "Ping", fmt.Sprintf("✓ %s 在线（%d ms）", ip, r.RTT))
		} else {
			a.Ping.State[n] = 2
			if prevOnline && a.Ping.Online > 0 {
				a.Ping.Online--
			}
			a.setActionStatus("ping", "Ping", fmt.Sprintf("⚠ %s 无应答，地址占用状态未知", ip))
		}
	})
}
