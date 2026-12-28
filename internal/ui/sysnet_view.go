package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"netshift/internal/sysnet"
)

// SysNetView draws the System Proxy & Hosts file manager window using the same
// unified Fluent chrome as AdvancedView.
func (a *App) SysNetView(c *ui.Context) {
	useTheme(c)
	a.localeEnsureLoaded()
	var diffs []sysnet.HostDiff
	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		ui.Column(c).Grow(1).Padding(windowPad).Gap(rowGap).Children(func() {
			ui.Tabs(c, &a.SysNet.Tab, tr("sysnet.tab.proxy"), tr("sysnet.tab.hosts")).Height(34).FontSize(bodySize)
			if a.SysNet.Tab == 0 {
				a.proxyPanel(c)
			} else {
				if a.SysNet.Hosts != nil {
					diffs = a.SysNet.Hosts.Diff()
				}
				a.hostsPanel(c, diffs)
			}
		})
		if a.SysNet.Tab == 0 {
			footerBar(c, func() {
				button(c, tr("sysnet.refresh"), 128, func() {
					a.loadSysNetProxy()
					if a.SysNet.ProxyErr != "" {
						a.setStatus("⚠ " + a.SysNet.ProxyErr + "（Hosts 草稿未改动）")
						return
					}
					a.setStatus("✓ 已重新读取系统代理状态（Hosts 草稿未改动）")
				}).Disabled(a.busyNow())
				dangerButton(c, tr("sysnet.proxy_off"), 128, func() {
					cfg := a.SysNet.Proxy
					cfg.Enabled = false
					cfg.PAC = ""
					a.saveProxy(cfg)
				}).Disabled(a.busyNow())
				ui.Spacer(c).Grow(1)
				primaryButton(c, tr("sysnet.proxy_save"), 140, func() {
					a.saveProxy(a.SysNet.Proxy)
				}).Disabled(a.busyNow())
				button(c, tr("common.close"), 80, func() { a.closeWindow("sysnet") })
			})
		} else {
			footerBar(c, func() {
				button(c, tr("sysnet.hosts_reload"), 100, a.refreshHostsAction).Disabled(a.busyNow() || a.SysNet.HostsRestoreConfirm)
				if len(diffs) > 0 {
					quickChip(c, "放弃草稿并重新读取", a.busyNow() || a.SysNet.HostsRestoreConfirm, a.discardHostsDraftAndReload)
				}
				ui.Spacer(c).Grow(1)
				primaryButton(c, tr("sysnet.hosts_save"), 148, a.saveHosts).Disabled(a.SysNet.Hosts == nil || a.busyNow() || a.SysNet.HostsRestoreConfirm)
				button(c, tr("common.close"), 80, func() { a.closeWindow("sysnet") })
			})
		}
		statusBar(c, a.statusText(), a.Version(), a.busyNow())
	})
}

func (a *App) proxyPanel(c *ui.Context) {
	a.proxyPanelContent(c)
}

// 错误和外部修改警告保留在主视图。多条消息单独滚动，不挤占整张映射表。
func (a *App) hostsMessages(c *ui.Context) {
	state := &a.SysNet
	if !state.HostsExternal && state.HostsErr == "" && state.HostsSaveErr == "" &&
		state.HostsFlushErr == "" && state.HostsNotice == "" && state.HostsBackupErr == "" {
		return
	}
	_, height := c.Size()
	ui.Scroll(c).MaxHeight(min(float32(108), max(float32(36), height-490))).MarginEnd(-panelPad).Children(func() {
		ui.Column(c).Gap(4).PaddingEnd(panelPad + 2).Children(func() {
			if state.HostsExternal {
				note(c, "检测到 Hosts 文件被外部修改，保存时将拒绝覆盖。请先重新读取或放弃草稿后重载。")
			}
			note(c, state.HostsErr)
			if state.HostsSaveErr != "" && state.HostsSaveErr != state.HostsErr {
				note(c, "保存失败（原文件与草稿已保留）："+state.HostsSaveErr)
			}
			if state.HostsFlushErr != "" {
				note(c, "缓存刷新结果（独立）：Hosts 已保存，但刷新 DNS 缓存失败："+state.HostsFlushErr)
			}
			if state.HostsNotice != "" {
				hint(c, state.HostsNotice)
			}
			note(c, state.HostsBackupErr)
		})
	})
}

// 详细内容只在用户打开时渲染，清单可滚动，关闭后保留原来的编辑草稿。
func (a *App) hostsDetailsDialog(c *ui.Context, duplicates []sysnet.HostDuplicate, diffs []sysnet.HostDiff) {
	state := &a.SysNet
	showDiff := state.hostsShowDiff
	if (showDiff && len(diffs) == 0) || (!showDiff && len(duplicates) == 0) {
		state.hostsDetailsOpen = false
		return
	}
	title := fmt.Sprintf("重复域名（%d 组）", len(duplicates))
	if showDiff {
		title = fmt.Sprintf("差异预览（%d 处，尚未保存）", len(diffs))
	}
	width, height := c.Size()
	closeDetails := func() { state.hostsDetailsOpen = false }
	ui.Modal(c, &state.hostsDetailsOpen, func() {
		ui.Column(c).Width(min(width-80, 720)).Gap(12).Children(func() {
			ndDialogHeader(c, title, "", closeDetails)
			ui.Scroll(c).Key("hosts-details").Label("Hosts 明细列表").MaxHeight(min(height-180, 480)).Children(func() {
				ui.Column(c).Gap(5).PaddingEnd(15).Children(func() {
					if showDiff {
						for _, d := range diffs {
							toolDataRow(c).PaddingY(6).Children(func() {
								ui.Text(c, hostsDiffText(d)).Font(monoFont).FontSize(bodySize).TextColor(colText).MinWidth(0).Grow(1).Wrap()
							})
						}
						return
					}
					for _, d := range duplicates {
						ui.Row(c.Key(d.Domain)).MinHeight(rowH+8).PaddingX(9).Gap(8).AlignItems(ui.Center).
							Background(colSurface).Border(1, colBorderSoft).Radius(ctrlRadius).Children(func() {
							longNameText(c, d.Domain, "", bodySize, colText).Grow(1)
							counts := fmt.Sprintf("%d 条映射，启用 %d", len(d.Indices), d.Enabled)
							ink := colTextMuted
							if d.Enabled > 1 {
								ink = colWarn
							}
							ui.Text(c, counts).FontSize(hintSize).TextColor(ink).SingleLine().Shrink(0)
							nsTooltip(c, nsAction(c, "search", "筛选", func() {
								state.HostsQuery = d.Domain
								closeDetails()
							}).TextColor(colAccent).Shrink(0), "在映射列表中搜索 "+d.Domain)
						})
					}
				})
			})
			button(c, "返回列表", 100, closeDetails).AlignSelf(ui.End)
		})
	})
}

func (a *App) hostsPanel(c *ui.Context, diffs []sysnet.HostDiff) {
	hf := a.SysNet.Hosts
	total := 0
	var dups []sysnet.HostDuplicate
	if hf != nil {
		total = len(hf.Entries)
		dups = hf.Duplicates()
	}
	backupOptions := hostsBackupLabels(a.SysNet.HostsBackups)
	locked := a.busyNow() || a.SysNet.HostsRestoreConfirm
	headerRight := func() {
		pill(c, fmt.Sprintf("%d 条映射", total), colInfo, colInfoBg, colInfoBorder)
		if len(dups) > 0 {
			icon, ink, border := "layers", colLabel, colBorder
			for _, d := range dups {
				if d.Enabled > 1 {
					icon, ink, border = "alert", colWarn, colWarnBorder
					break
				}
			}
			label := fmt.Sprintf("重复域名 %d 组", len(dups))
			nsTooltip(c, nsAction(c, icon, label, func() {
				a.SysNet.hostsShowDiff = false
				a.SysNet.hostsDetailsOpen = true
			}).Label("重复域名提示"), "查看重复域名及各自的启用数量").
				TextColor(ink).Border(1, border).Shrink(0)
		}
		if len(diffs) > 0 {
			label := fmt.Sprintf("%d 处差异待保存", len(diffs))
			nsTooltip(c, nsAction(c, "split", label, func() {
				a.SysNet.hostsShowDiff = true
				a.SysNet.hostsDetailsOpen = true
			}).Label("差异预览"), "查看尚未保存的修改").
				TextColor(colAccent).Border(1, colControlBorder).Shrink(0)
		}
	}
	nsSection(c, "server", "系统 Hosts 管理", nsLabel("保留原注释，首次保存前自动备份。点击「重复域名」查看明细，点击待保存的差异数量核对修改。保存前会检查文件是否已被外部修改。", "Original comments are preserved and the first save backs up automatically; diff preview and external-change detection protect the file, and versioned backups can be restored below."), headerRight, func() {
		toolFormRow(c, nsLabel("搜索映射：", "Search:"), func() {
			searchField(c, &a.SysNet.HostsQuery, "按 IP、域名或备注搜索").Grow(1).MinWidth(180)
			if strings.TrimSpace(a.SysNet.HostsQuery) != "" {
				quickChip(c, nsLabel("清除筛选", "Clear filters"), false, func() { a.SysNet.HostsQuery = "" })
			}
			nsTip(c, "info", nsLabel("Hosts 文件路径", "Hosts file path"), a.hostsPath())
		})
		a.hostsMessages(c)
		toolFormRow(c, nsLabel("版本化备份：", "Backup:"), func() {
			if len(backupOptions) == 0 {
				hint(c, "尚无备份")
			} else {
				ui.Select(c, &a.SysNet.HostsBackupChoice, backupOptions).MinWidth(0).Grow(1).Height(rowH - 2).FontSize(bodySize)
				button(c, "恢复所选备份", 132, a.requestRestoreSelectedHostsBackup).Disabled(locked)
			}
		})
		const toggleW, noteW, actionW = 42, 120, 60
		ipW := max(float32(142), 9*hintSize+18)
		toolHead(c).Height(24).Padding(0, 7, 0, 5).Children(func() {
			toolHeading(c, "启用", toggleW).TextAlign(ui.Center)
			toolHeading(c, "IP 地址", ipW)
			toolHeading(c, "域名", 0)
			toolHeading(c, "备注", noteW)
			toolHeading(c, "操作", actionW).TextAlign(ui.Center)
		})
		// 把滚动条放在卡片内边距里，避免覆盖每一行的删除按钮。
		ui.Scroll(c).Label("Hosts 映射列表").Grow(1).MinHeight(0).MarginEnd(-panelPad).Children(func() {
			if hf == nil {
				toolEmpty(c, "alert", nsLabel("尚未读取 Hosts", "Hosts not loaded"), nsLabel("选择「重新读取」加载文件", "Reload to read the file"))
				return
			}
			if len(hf.Entries) == 0 {
				toolEmpty(c, "server", nsLabel("暂无 Hosts 映射", "No Hosts mappings"), nsLabel("在下方填写 IP 地址和域名，然后添加", "Enter an IP address and domain below, then add them"))
				return
			}
			q := strings.ToLower(strings.TrimSpace(a.SysNet.HostsQuery))
			type groupView struct {
				name string
				idx  []int
			}
			var views []groupView
			pos := map[string]int{}
			groupSizes := map[string]int{}
			for i := range hf.Entries {
				e := &hf.Entries[i]
				name := sysnet.ProjectOf(*e)
				groupSizes[name]++
				if q != "" &&
					!strings.Contains(strings.ToLower(e.IP), q) &&
					!strings.Contains(strings.ToLower(e.Host), q) &&
					!strings.Contains(strings.ToLower(e.Comment), q) {
					continue
				}
				if k, ok := pos[name]; ok {
					views[k].idx = append(views[k].idx, i)
				} else {
					pos[name] = len(views)
					views = append(views, groupView{name: name, idx: []int{i}})
				}
			}
			if len(views) == 0 {
				toolEmpty(c, "search", nsLabel("没有匹配的 Hosts 映射", "No matching Hosts mappings"), nsLabel("修改条件或清除筛选", "Edit or clear the filters"))
				return
			}
			ui.Column(c).Gap(unit).PaddingEnd(panelPad + 2).Children(func() {
				for _, g := range views {
					g := g
					ui.Row(c).Height(rowH).PaddingX(4).Gap(6).AlignItems(ui.Center).Children(func() {
						groupTitle := fmt.Sprintf("项目分组：%s（%d 条）", g.name, len(g.idx))
						longNameText(c, groupTitle, "", hintSize, colLabel).FontWeight(weightHeading).Grow(1)
						if count := groupSizes[g.name]; count > len(g.idx) {
							pill(c, fmt.Sprintf("整组操作影响 %d 条", count), colWarn, colWarnBg, colWarnBorder)
						}
						quickChip(c, "启用本组", locked, func() {
							n := hf.SetGroupEnabled(g.name, true)
							a.setStatus(fmt.Sprintf("已启用项目「%s」的 %d 条映射，点击「保存并刷新 DNS」生效", g.name, n))
						})
						quickChip(c, "停用本组", locked, func() {
							n := hf.SetGroupEnabled(g.name, false)
							a.setStatus(fmt.Sprintf("已停用项目「%s」的 %d 条映射，点击「保存并刷新 DNS」生效", g.name, n))
						})
					})
					for _, i := range g.idx {
						i := i
						e := &hf.Entries[i]
						toolDataRow(c.Key(fmt.Sprintf("host-%d", i))).MinHeight(rowH + 2).PaddingX(5).Children(func() {
							ui.Box(c).Width(toggleW).Center().Children(func() {
								ui.Checkbox(c, &e.Enabled, "").Disabled(locked)
							})
							addressInputStyle(inlineField(c, &e.IP, ipW, rowH-3, hintSize)).Disabled(locked)
							inlineField(c, &e.Host, 0, rowH-3, hintSize).Grow(1).MinWidth(0).Disabled(locked)
							inlineField(c, &e.Comment, noteW, rowH-3, hintSize).Placeholder("备注").Disabled(locked)
							ui.Button(c, "删除").Size(actionW, rowH-3).FontSize(hintSize).TextColor(colDanger).Disabled(locked).OnClick(func() {
								a.SysNet.Hosts.Delete(i)
								a.setStatus("已移除条目，点击「保存并刷新 DNS」生效")
							})
						})
					}
				}
			})
		})
		ui.Divider(c)
		ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
			monoField(c, &a.SysNet.NewHostIP, ipW+toggleW+rowGap+5).Placeholder("新增 IP，如 127.0.0.1").Disabled(locked)
			textField(c, &a.SysNet.NewHostDomain, 0).Grow(1).MinWidth(0).Placeholder("域名，如 api.local").Disabled(locked)
			textField(c, &a.SysNet.NewHostNote, noteW).Placeholder("备注（选填）").Disabled(locked)
			button(c, "添加", actionW+7, a.addHostEntry).Disabled(locked || hf == nil)
		})
	}).Grow(1).MinHeight(0)
	if a.SysNet.hostsDetailsOpen && !a.SysNet.HostsRestoreConfirm {
		a.hostsDetailsDialog(c, dups, diffs)
	}
	if a.SysNet.HostsRestoreConfirm {
		b := a.SysNet.HostsPendingRestore
		res := ui.AlertDialog(c, &a.SysNet.HostsRestoreConfirm, "恢复 hosts 备份",
			fmt.Sprintf("将用备份 v%d（%s，%d 字节）覆盖当前 hosts 文件。\n恢复前会自动备份当前文件；当前未保存的修改将被替换。\n确定恢复吗？", b.Version, b.Path, b.Size),
			"取消", "确认恢复")
		switch res {
		case 1:
			a.restoreHostsBackup(b)
		case 0:
			a.SysNet.HostsPendingRestore = sysnet.HostsBackup{}
			a.SysNet.HostsPendingRestoreTarget = sysnet.HostsFingerprint{}
			a.SysNet.HostsPendingRestoreBackup = sysnet.HostsFingerprint{}
			a.setStatus("已取消恢复 hosts 备份，当前文件保持不变")
		default:
			if !a.SysNet.HostsRestoreConfirm {
				a.SysNet.HostsPendingRestore = sysnet.HostsBackup{}
				a.SysNet.HostsPendingRestoreTarget = sysnet.HostsFingerprint{}
				a.SysNet.HostsPendingRestoreBackup = sysnet.HostsFingerprint{}
			}
		}
	}
}
