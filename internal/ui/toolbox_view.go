package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"netshift/internal/store"
)

// ToolboxView draws the toolbox window as clean descriptive action cards.
func (a *App) ToolboxView(c *ui.Context) {
	useTheme(c)
	a.localeEnsureLoaded()
	toolCard := func(title, desc string, onClick func()) {
		card := ui.ButtonBase(c).PaddingX(12).PaddingY(9).
			Background(colSurfaceSubtle).Border(1, colBorderSoft).Radius(ctrlRadius).
			AlignItems(ui.Center)
		if card.Hovered() {
			card = card.Background(colSurfaceHover).Border(1, colInfoBorder)
		}
		card.OnClick(onClick).Children(func() {
			ui.Column(c).Grow(1).Gap(3).Children(func() {
				ui.Text(c, title).FontSize(bodySize).FontWeight(weightHeading).TextColor(colText).SingleLine()
				ui.Text(c, desc).FontSize(hintSize).TextColor(colTextMuted).SingleLine()
			})
			ui.Text(c, "›").FontSize(18).TextColor(colTextMuted)
		})
	}
	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).Padding(windowPad).Gap(rowGap).Children(func() {
				panel(c, tr("toolbox.title"), 0, func() {
					toolCard(tr("toolbox.ping.title"), tr("toolbox.ping.desc"), a.openPing)
					toolCard(tr("toolbox.diag.title"), tr("toolbox.diag.desc"), a.openDiag)
					toolCard(tr("toolbox.subnet.title"), tr("toolbox.subnet.desc"), a.openSubnet)
					toolCard(tr("toolbox.overview.title"), tr("toolbox.overview.desc"), a.openAdapterOverview)
					toolCard(tr("toolbox.route.title"), tr("toolbox.route.desc"), a.openRoute)
					toolCard(tr("toolbox.dhcp.title"), tr("toolbox.dhcp.desc"), a.openDHCPHistory)
					toolCard(tr("toolbox.snapshots.title"), tr("toolbox.snapshots.desc"), a.openSnapshotHistory)
					toolCard(tr("toolbox.environments.title"), tr("toolbox.environments.desc"), a.openEnvironments)
					toolCard(tr("toolbox.sysnet.title"), tr("toolbox.sysnet.desc"), a.openSysNet)
					toolCard(tr("toolbox.ipv6.title"), tr("toolbox.ipv6.desc"), a.openIPv6)
					toolCard(tr("toolbox.appearance.title"), tr("toolbox.appearance.desc"), a.openAppearance)
					toolCard(tr("toolbox.transfer.title"), tr("toolbox.transfer.desc"), a.openTransfer)
					toolCard(tr("toolbox.log.title"), tr("toolbox.log.desc"), a.openLog)
				})
			})
		})
		footerBar(c, func() {
			button(c, tr("main.hardware.connections"), 0, a.openNetworkConnections).Grow(1)
			button(c, tr("toolbox.about"), 0, a.openAbout).Grow(1)
		})
		statusBar(c, a.statusText(), a.Version(), a.busyNow())
	})
}

// PingView draws the C-class ping screen with compact 254-cell grid, host
// selection for one-click "设为静态 IP", plus unified footerBar & statusBar.
func (a *App) PingView(c *ui.Context) {
	useTheme(c)
	a.localeEnsureLoaded()
	headerRight := func() {
		pill(c, fmt.Sprintf("进度 %d/254", a.Ping.Done), colInfo, colInfoBg, colInfoBorder)
		pill(c, fmt.Sprintf("在线 %d", a.Ping.Online), colSuccess, colSuccessBg, colSuccessBorder)
	}
	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		ui.Column(c).Grow(1).Padding(windowPad).Gap(rowGap).Children(func() {
			panelHeader(c, tr("ping.settings.title"), 0, headerRight, func() {
				ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "网段:").Width(42).FontSize(bodySize).TextColor(colLabel).SingleLine()
					monoField(c, &a.Ping.Prefix, 138).Placeholder("192.168.1").Disabled(a.Ping.Running)
					ui.Text(c, "并发:").Width(40).FontSize(bodySize).TextColor(colLabel).SingleLine()
					monoField(c, &a.Ping.WorkersText, 56).Placeholder("32").Disabled(a.Ping.Running)
					ui.Text(c, "超时(ms):").Width(68).FontSize(bodySize).TextColor(colLabel).SingleLine()
					monoField(c, &a.Ping.TimeoutText, 68).Placeholder("1000").Disabled(a.Ping.Running)
					ui.Spacer(c).Grow(1)
					button(c, "按当前网卡填入", 140, func() {
						if ip := a.currentAdapter().CurrentIP(); ip != "" {
							if i := lastDot(ip); i > 0 {
								a.Ping.Prefix = ip[:i]
								a.setStatus("已填入当前网卡网段 " + a.Ping.Prefix)
							}
						} else {
							a.setStatus("✗ 当前网卡暂无 IPv4 地址")
						}
					}).Disabled(a.Ping.Running)
				})
				if a.Ping.Running || a.Ping.Done > 0 {
					ui.Progress(c, float64(a.Ping.Done)/254.0).Height(5).Grow(1)
				}
			})
			panel(c, tr("ping.results.title"), 0, func() {
				ui.Scroll(c).Grow(1).Children(func() {
					ui.Grid(c).Columns(16).Gap(2).Children(func() {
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
							cell := ui.ButtonBase(c.Key(n)).Size(40, 22).
								Background(bg).Border(bdrW, bdr).Radius(ctrlRadius).
								AlignItems(ui.Center).Justify(ui.Center)
							if cell.Hovered() && a.Ping.State[n] != 1 {
								cell = cell.Background(colSurfaceHover).Border(bdrW, colAccent)
							}
							if a.Ping.State[n] == 1 {
								cell = cell.Tooltip(fmt.Sprintf("%s.%d 在线 · %d ms", a.Ping.Prefix, n, a.Ping.RTT[n]))
							} else if a.Ping.State[n] == 2 {
								cell = cell.Tooltip(fmt.Sprintf("%s.%d 无应答，地址占用状态未知", a.Ping.Prefix, n))
							} else {
								cell = cell.Tooltip(fmt.Sprintf("点击选中并探测 %s.%d", a.Ping.Prefix, n))
							}
							cell.OnClick(func() {
								a.Ping.SelectedHost = n
								a.setStatus(fmt.Sprintf("正在探测 %s.%d …", a.Ping.Prefix, n))
								go a.probeOne(n)
							}).Children(func() {
								ui.Text(c, strconv.Itoa(n)).FontSize(hintSize).TextColor(fg).SingleLine()
							})
						}
					})
				})
				ui.Row(c).Height(20).Gap(colGap).AlignItems(ui.Center).Children(func() {
					legend(c, colOnline, "在线")
					legend(c, colOffline, "无应答（未知）")
					legend(c, colUnknown, "未探测")
					ui.Spacer(c).Grow(1)
					if a.Ping.SelectedHost > 0 {
						hint(c, fmt.Sprintf("已选 %s.%d  ·  进度 %d/254 · 在线 %d", a.Ping.Prefix, a.Ping.SelectedHost, a.Ping.Done, a.Ping.Online))
					} else {
						hint(c, fmt.Sprintf("进度 %d/254 · 在线 %d", a.Ping.Done, a.Ping.Online))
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
			button(c, tr("ping.copy_online"), 112, func() {
				ips := a.onlineIPs()
				if len(ips) == 0 {
					a.setStatus("✗ 暂无在线主机可复制")
					return
				}
				c.WriteClipboard(strings.Join(ips, "\n"))
				a.setStatus(fmt.Sprintf("✓ 已复制 %d 个在线 IP 到剪贴板", len(ips)))
			})
			useLabel := tr("ping.set_static")
			if a.Ping.SelectedHost > 0 {
				useLabel = trf("ping.set_static_host", map[string]string{"host": strconv.Itoa(a.Ping.SelectedHost)})
			}
			button(c, useLabel, 148, a.useSelectedPingIP).Disabled(a.Ping.SelectedHost <= 0)
			ui.Spacer(c).Grow(1)
			button(c, tr("common.close"), 80, func() { a.closeWindow("ping") })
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
	rotLabel := "日志轮换：关"
	if rotCfg.Enabled {
		rotLabel = fmt.Sprintf("日志轮换：开 (%s × %d 份)", byteSizeText(rotCfg.MaxBytes), rotCfg.Keep)
	}
	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		ui.Column(c).Grow(1).Padding(windowPad).Gap(rowGap).Children(func() {
			panelHeader(c, tr("log.title"), 0, func() {
				if known && rangeText != "" && tail.Err == "" {
					pill(c, rangeText, colInfo, colInfoBg, colInfoBorder)
				}
				quickChip(c, tr("common.refresh"), false, a.refreshLog)
			}, func() {
				ui.Text(c, logFileText(a.store.LogPath(), tail, known)).FontSize(hintSize).TextColor(colTextMuted).SingleLine()
				if a.Log.Loading {
					hint(c, "正在读取日志…")
				}
				if tail.Err != "" {
					note(c, rangeText)
				}
				if tail.BudgetHit && tail.Err == "" {
					hint(c, logBudgetHint(tail))
				}
				if refusal := logWholeRefusal(tail, known); refusal != "" {
					hint(c, refusal)
				}
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					if doc := a.Log.exportDoc; a.Log.exporting && doc != nil {
						quickChip(c, "取消导出", doc.ctx.Err() != nil, func() {
							doc.stop()
							a.setStatus("正在取消导出…")
						})
					} else {
						quickChip(c, "导出完整日志", a.Log.exporting || a.Log.ConfirmExport, a.startLogExport)
					}
					quickChip(c, rotLabel, false, func() {
						if rotCfg.Enabled {
							a.disableLogRotation()
							return
						}
						a.Log.ConfirmRotation = true
					})
					if rotNotice != "" {
						ui.Text(c, rotNotice).Grow(1).MinWidth(0).FontSize(hintSize).TextColor(colTextMuted).SingleLine().Ellipsis("…").Tooltip(rotNotice)
					}
				})
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "筛选:").FontSize(hintSize).TextColor(colTextMuted)
					ui.Text(c, "日期").FontSize(hintSize).TextColor(colTextMuted)
					inlineField(c, &a.Log.FilterDate, 108, rowH-4, bodySize)
					ui.Text(c, "网卡").FontSize(hintSize).TextColor(colTextMuted)
					inlineField(c, &a.Log.FilterAdapter, 108, rowH-4, bodySize)
					ui.Text(c, "操作").FontSize(hintSize).TextColor(colTextMuted)
					inlineField(c, &a.Log.FilterOperation, 116, rowH-4, bodySize)
					if filtered {
						pill(c, fmt.Sprintf("筛选出 %d / %d 条", matched, total), colWarn, colWarnBg, colWarnBorder)
						quickChip(c, "清除筛选", false, func() {
							a.Log.FilterDate = ""
							a.Log.FilterAdapter = ""
							a.Log.FilterOperation = ""
							a.Log.invalidateFilter()
						})
					}
				})
				hint(c, "筛选仅作用于已加载的日志：日期如 2026-12-14，网卡和操作按包含匹配；完整导出默认导出整个文件，设有筛选时导出全部匹配记录。")
				ui.Scroll(c).Grow(1).Background(colCodeBg).Radius(ctrlRadius).Padding(10).Children(func() {
					ui.Column(c).Gap(2).Children(func() {
						if strings.TrimSpace(shownText) == "" {
							if filtered && strings.TrimSpace(a.LogText) != "" {
								ui.Text(c, "没有匹配当前筛选条件的记录。").
									Font(monoFont).FontSize(hintSize).TextColor(colCodeMuted)
								return
							}
							ui.Text(c, "暂无操作日志记录。应用 IP 配置或内网分流路由后会自动写入此处。").
								Font(monoFont).FontSize(hintSize).TextColor(colCodeMuted)
							return
						}
						for _, line := range strings.Split(shownText, "\n") {
							ui.Text(c, line).Font(monoFont).FontSize(hintSize).TextColor(colCodeText).SingleLine()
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
			button(c, tr("log.copy_shown"), 124, func() { a.copyShownLog(c) }).Disabled(shownText == "" && a.LogText == "")
			button(c, logWholeLabel(tail, known), 0, func() { a.copyWholeLog(c) }).Disabled(!logWholeAllowed(tail, known))
			ui.Spacer(c).Grow(1)
			button(c, tr("common.close"), 84, func() { a.closeWindow("log") })
		})
		statusBar(c, a.statusText(), a.Version(), a.busyNow())
	})
	if a.Log.ConfirmRotation {
		res := ui.AlertDialog(c, &a.Log.ConfirmRotation, "启用日志轮换",
			fmt.Sprintf("当前默认关闭。启用后（仅本次运行有效，重启后恢复关闭）：\n\n· 当日志达到 %s 时，先把 network_config.log 复制为同目录的时间戳备份并回读校验，然后开始新日志。\n· 保留数：最多创建 %d 份轮换备份；达到 %d 份后停止轮换，不会自动删除任何备份或已有用户文件。\n· 影响：审计日志会分散在多个文件中，查看更早记录需打开备份文件；已有备份与文件不会被覆盖。\n\n确定启用日志轮换吗？", byteSizeText(store.DefaultLogRotationBytes), store.DefaultLogRotationKeep, store.DefaultLogRotationKeep),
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
		a.setStatus("✗ 请先填写网段前缀")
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
			a.setStatus(fmt.Sprintf("✓ %s 在线（%d ms）", ip, r.RTT))
		} else {
			a.Ping.State[n] = 2
			if prevOnline && a.Ping.Online > 0 {
				a.Ping.Online--
			}
			a.setStatus(fmt.Sprintf("⚠ %s 无应答，地址占用状态未知", ip))
		}
	})
}
