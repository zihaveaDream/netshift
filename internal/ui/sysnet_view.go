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
	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		ui.Column(c).Grow(1).Padding(windowPad).Gap(rowGap).Children(func() {
			ui.Tabs(c, &a.SysNet.Tab, "系统代理开关", "Hosts 快捷管理").Height(34).FontSize(bodySize)
			if a.SysNet.Tab == 0 {
				a.proxyPanel(c)
			} else {
				a.hostsPanel(c)
			}
		})
		if a.SysNet.Tab == 0 {
			footerBar(c, func() {
				button(c, "刷新读取", 100, func() {
					a.loadSysNet()
					a.setStatus("✓ 已重新读取系统代理状态")
				})
				dangerButton(c, "一键关闭代理", 122, func() {
					cfg := a.SysNet.Proxy
					cfg.Enabled = false
					a.saveProxy(cfg)
				}).Disabled(a.busyNow())
				ui.Spacer(c).Grow(1)
				primaryButton(c, "保存并立即生效", 140, func() {
					a.saveProxy(a.SysNet.Proxy)
				}).Disabled(a.busyNow())
				button(c, "关闭", 80, func() { a.closeWindow("sysnet") })
			})
		} else {
			footerBar(c, func() {
				button(c, "重新读取", 100, a.refreshHostsAction).Disabled(a.busyNow() || a.SysNet.HostsRestoreConfirm)
				ui.Spacer(c).Grow(1)
				primaryButton(c, "保存并刷新 DNS", 148, a.saveHosts).Disabled(a.busyNow() || a.SysNet.HostsRestoreConfirm)
				button(c, "关闭", 80, func() { a.closeWindow("sysnet") })
			})
		}
		statusBar(c, a.statusText(), a.Version(), a.busyNow())
	})
}

func (a *App) proxyPanel(c *ui.Context) {
	headerRight := func() {
		if a.SysNet.Proxy.Enabled {
			pill(c, "代理已启用", colSuccess, colSuccessBg, colSuccessBorder)
		} else {
			pill(c, "代理已关闭", colTextMuted, colSurfaceSubtle, colBorderSoft)
		}
	}
	panelHeader(c, "Windows 系统代理（WinINet）", 0, headerRight, func() {
		ui.Checkbox(c, &a.SysNet.Proxy.Enabled, "启用系统代理服务器（保存后立即通知浏览器与系统生效）").FontSize(bodySize)
		ui.Divider(c)
		formRow(c, "代理地址:", func() {
			textField(c, &a.SysNet.Proxy.Server, 0).Grow(1).Placeholder("如 127.0.0.1:7890")
		})
		formRow(c, "忽略地址:", func() {
			textField(c, &a.SysNet.Proxy.Override, 0).Grow(1).Placeholder("localhost;127.*;10.*;192.168.*;<local>")
		})
		ui.Row(c).Height(24).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "快捷填值:").FontSize(hintSize).TextColor(colLabel).SingleLine()
			quickChip(c, "本地 :7890", false, func() {
				a.SysNet.Proxy.Enabled = true
				a.SysNet.Proxy.Server = "127.0.0.1:7890"
				if a.SysNet.Proxy.Override == "" {
					a.SysNet.Proxy.Override = "localhost;127.*;10.*;172.16.*;192.168.*;<local>"
				}
			})
			quickChip(c, "本地 :10809", false, func() {
				a.SysNet.Proxy.Enabled = true
				a.SysNet.Proxy.Server = "127.0.0.1:10809"
			})
			quickChip(c, "补全内网忽略", false, func() {
				a.SysNet.Proxy.Override = "localhost;127.*;10.*;172.16.*;192.168.*;<local>"
			})
		})
		note(c, a.SysNet.ProxyErr)
		ui.Divider(c)
		hint(c, "排查内网断网或切换环境后浏览器打不开网页时，可点下方「一键关闭代理」快速复位。")
		ui.Spacer(c).Grow(1)
	}).Grow(1)
}

func (a *App) hostsPanel(c *ui.Context) {
	hf := a.SysNet.Hosts
	total := 0
	if hf != nil {
		total = len(hf.Entries)
	}
	var diffs []sysnet.HostDiff
	var dups []sysnet.HostDuplicate
	if hf != nil {
		diffs = hf.Diff()
		dups = hf.Duplicates()
	}
	backupOptions := hostsBackupLabels(a.SysNet.HostsBackups)
	locked := a.busyNow() || a.SysNet.HostsRestoreConfirm
	headerRight := func() {
		pill(c, fmt.Sprintf("%d 条映射", total), colInfo, colInfoBg, colInfoBorder)
		if len(diffs) > 0 {
			pill(c, fmt.Sprintf("%d 处差异待保存", len(diffs)), colWarn, colWarnBg, colWarnBorder)
		}
	}
	panelHeader(c, "系统 Hosts 映射管理（保留原注释，首次保存自动备份）", 0, headerRight, func() {
		ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
			searchField(c, &a.SysNet.HostsQuery, "按 IP、域名或备注搜索").Grow(1)
			hint(c, a.hostsPath())
		})
		if a.SysNet.HostsExternal {
			note(c, "⚠ 检测到 hosts 文件被外部修改；保存会拒绝覆盖，请先重新读取或放弃草稿后重载。")
		}
		note(c, a.SysNet.HostsErr)
		if a.SysNet.HostsSaveErr != "" && a.SysNet.HostsSaveErr != a.SysNet.HostsErr {
			note(c, "保存失败（原文件与草稿已保留）："+a.SysNet.HostsSaveErr)
		}
		if a.SysNet.HostsFlushErr != "" {
			note(c, "缓存刷新结果（独立）：hosts 已保存，但刷新 DNS 缓存失败："+a.SysNet.HostsFlushErr)
		}
		if a.SysNet.HostsNotice != "" {
			hint(c, a.SysNet.HostsNotice)
		}
		if len(dups) > 0 {
			note(c, hostsDuplicateText(dups))
		}
		if len(diffs) > 0 {
			ui.Row(c).Height(24).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, fmt.Sprintf("差异预览（%d 处，尚未保存）：", len(diffs))).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel)
				ui.Spacer(c).Grow(1)
				quickChip(c, "放弃草稿并重新读取", locked, a.discardHostsDraftAndReload)
			})
			ui.Scroll(c).Height(86).Background(colCodeBg).Radius(ctrlRadius).Padding(8).Children(func() {
				ui.Column(c).Gap(2).Children(func() {
					for _, d := range diffs {
						ui.Text(c, hostsDiffText(d)).Font(monoFont).FontSize(hintSize).TextColor(colCodeText).SingleLine()
					}
				})
			})
		}
		ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "版本化备份:").FontSize(hintSize).TextColor(colLabel)
			if len(backupOptions) == 0 {
				hint(c, "尚无备份（首次保存前会自动备份原文件）")
			} else {
				ui.Select(c, &a.SysNet.HostsBackupChoice, backupOptions).Width(240).Height(rowH - 2).FontSize(hintSize)
				button(c, "恢复所选备份", 112, a.requestRestoreSelectedHostsBackup).Disabled(locked)
			}
		})
		if a.SysNet.HostsBackupErr != "" {
			note(c, a.SysNet.HostsBackupErr)
		}
		ui.Row(c).Height(24).PaddingX(4).Gap(rowGap).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "启用").Width(42).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel)
			ui.Text(c, "IP 地址").Width(142).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel)
			ui.Text(c, "域名").Grow(1).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel)
			ui.Text(c, "备注").Width(120).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel)
			ui.Box(c).Width(60)
		})
		ui.Scroll(c).Grow(1).Children(func() {
			if hf == nil || len(hf.Entries) == 0 {
				hint(c, "当前 hosts 文件没有可切换的映射条目，可在下方直接新增。")
				return
			}
			q := strings.ToLower(strings.TrimSpace(a.SysNet.HostsQuery))
			type groupView struct {
				name string
				idx  []int
			}
			var views []groupView
			pos := map[string]int{}
			for i := range hf.Entries {
				e := &hf.Entries[i]
				if q != "" &&
					!strings.Contains(strings.ToLower(e.IP), q) &&
					!strings.Contains(strings.ToLower(e.Host), q) &&
					!strings.Contains(strings.ToLower(e.Comment), q) {
					continue
				}
				name := sysnet.ProjectOf(*e)
				if k, ok := pos[name]; ok {
					views[k].idx = append(views[k].idx, i)
				} else {
					pos[name] = len(views)
					views = append(views, groupView{name: name, idx: []int{i}})
				}
			}
			if len(views) == 0 {
				hint(c, "没有匹配当前搜索条件的 hosts 条目。")
				return
			}
			ui.Column(c).Gap(4).Children(func() {
				for _, g := range views {
					g := g
					ui.Row(c).Height(24).PaddingX(4).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, fmt.Sprintf("项目分组：%s（%d 条）", g.name, len(g.idx))).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel)
						ui.Spacer(c).Grow(1)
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
						ui.Row(c.Key(fmt.Sprintf("host-%d", i))).Height(rowH).PaddingX(4).Gap(rowGap).
							AlignItems(ui.Center).Background(colSurfaceSubtle).Border(1, colBorderSoft).Radius(ctrlRadius).Children(func() {
							ui.Box(c).Width(42).AlignItems(ui.Center).Children(func() {
								ui.Checkbox(c, &e.Enabled, "").Disabled(locked)
							})
							inlineField(c, &e.IP, 142, rowH-6, hintSize).Disabled(locked)
							inlineField(c, &e.Host, 0, rowH-6, hintSize).Grow(1).Disabled(locked)
							inlineField(c, &e.Comment, 120, rowH-6, hintSize).Placeholder("备注").Disabled(locked)
							ui.Button(c, "删除").Size(60, rowH-6).FontSize(hintSize).TextColor(colDanger).Disabled(locked).OnClick(func() {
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
			textField(c, &a.SysNet.NewHostIP, 148).Placeholder("新增 IP，如 127.0.0.1").Disabled(locked)
			textField(c, &a.SysNet.NewHostDomain, 0).Grow(1).Placeholder("域名，如 api.local").Disabled(locked)
			textField(c, &a.SysNet.NewHostNote, 120).Placeholder("备注（可选）").Disabled(locked)
			button(c, "添加", 76, a.addHostEntry).Disabled(locked)
		})
	}).Grow(1)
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
