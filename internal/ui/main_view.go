package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"netshift/internal/hostsys"
	"netshift/internal/macaddr"
	"netshift/internal/model"
)

// MainView draws the responsive main window: top/left real adapter truth,
// common presets, drafts and recovery, right the IPv4/DNS form, with computer
// and MAC folded into system settings and scrolling on narrow or short screens.
func (a *App) MainView(c *ui.Context) {
	useTheme(c)
	a.localeEnsureLoaded()
	width, height := c.Size()
	m := workspaceMetricsFor(width)
	a.recordFormUndoTick()
	a.mainShortcuts(c)
	a.work.Layout = m.layout
	bodyH := height - statusH
	if bodyH < 120 {
		bodyH = 120
	}
	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		switch m.layout {
		case layoutSingle:
			ui.Scroll(c).Key("workspace-scroll-single").TrackScroll(&a.work.SingleScroll).
				Height(bodyH).Padding(m.pad).Gap(m.gap).Children(func() {
				a.workspacePanels(c, m, true)
			})
		default:
			ui.Row(c).Height(bodyH).Padding(m.pad).Gap(m.gap).AlignItems(ui.Stretch).Children(func() {
				innerH := bodyH - 2*m.pad
				if innerH < 80 {
					innerH = 80
				}
				ui.Scroll(c).Key("workspace-scroll-left").TrackScroll(&a.work.LeftScroll).
					Height(innerH).Grow(1).Gap(m.gap).Children(func() {
					a.workspacePanels(c, m, false)
				})
				ui.Scroll(c).Key("workspace-scroll-right").TrackScroll(&a.work.RightScroll).
					Width(m.rightWidth).Height(innerH).Children(func() {
					ui.Column(c).Shrink(0).Gap(m.gap).Children(func() {
						a.ipv4Panel(c)
					})
				})
			})
		}
		a.mainStatusBar(c)
	})
	if a.paste.Open {
		a.pasteDialog(c)
	}
	if a.ConfirmRestart {
		res := ui.AlertDialog(c, &a.ConfirmRestart, "确认重启计算机",
			"重启将在 5 秒后开始，请确保已保存正在编辑的工作。\n确定立即重启计算机吗？",
			"取消", "立即重启")
		if res == 1 {
			a.restartComputer()
		}
	}
	if a.ConfirmShowVirtual {
		res := ui.AlertDialog(c, &a.ConfirmShowVirtual, "获取虚拟与 VPN 网卡", a.virtualShowDialogText(),
			"保持屏蔽", "获取并显示")
		if res == 1 {
			a.showVirtualVPN()
		}
	}
	// The unified apply path's questions: the IP conflict prompt and the
	// plan's preview dialog (apply_state.go).
	a.applyDialogs(c)
	// The configuration history's questions — a restore over external
	// changes, the exit with temporary configurations pending — are dialogs
	// of the main view itself, at its root.
	a.snapshotDialogs(c)
}

// virtualShowDialogText explains what showing the virtual and VPN adapters
// does, naming a few of them when the machine has any.
func (a *App) virtualShowDialogText() string {
	text := "是否获取并显示虚拟网卡与 VPN 网卡到适配器列表？\n\n"
	if a.HiddenVirtualCount == 0 {
		return text + "当前未检测到虚拟/VPN 网卡。开启后，下次刷新时检测到的虚拟/VPN 网卡也会自动纳入。"
	}
	text += fmt.Sprintf("当前检测到 %d 个虚拟/VPN 网卡", a.HiddenVirtualCount)
	if names := a.hiddenVirtualNames(3); len(names) > 0 {
		text += "（如 " + strings.Join(names, "、") + "…）"
	}
	return text + "。\n开启后这些网卡将加入下拉列表（排在物理网卡之后），可随时一键重新屏蔽。"
}

// hiddenVirtualNames returns up to n names of the hidden virtual and VPN
// adapters, for the dialog.
func (a *App) hiddenVirtualNames(n int) []string {
	var out []string
	for _, ad := range a.allAdapters {
		if !ad.VirtualOrVPN {
			continue
		}
		out = append(out, ad.Name)
		if len(out) == n {
			break
		}
	}
	return out
}

func (a *App) mainStatusBar(c *ui.Context) {
	text := a.statusText()
	if text == "就绪" {
		text = tr("main.status.ready")
	}
	busy := a.busyNow()
	fg := colLabel
	switch {
	case strings.HasPrefix(text, "✗"):
		fg = colDanger
	case strings.HasPrefix(text, "✓"):
		fg = colSuccess
	case busy:
		fg = colAccent
	}
	ui.Row(c).Height(statusH).PaddingX(windowPad).Gap(8).AlignItems(ui.Center).
		Background(colStatusBar).
		BorderWidth(1, 0, 0, 0).BorderColor(colBorder).Children(func() {
		if busy {
			ui.Spinner(c).Size(13, 13)
		}
		ui.Text(c, text).SingleLine().Grow(1).FontSize(hintSize).TextColor(fg)
		if a.elevated {
			pill(c, tr("main.status.admin"), colInfo, colInfoBg, colInfoBorder)
		} else {
			pill(c, tr("main.status.standard"), colWarn, colWarnBg, colWarnBorder)
		}
		v := strings.TrimPrefix(a.Version(), "v")
		ui.Text(c, "Crafted By OAyy").FontSize(hintSize).TextColor(colTextMuted).SingleLine()
		ui.Text(c, "|").FontSize(hintSize).TextColor(colBorder).SingleLine()
		ui.Text(c, "v"+v).FontSize(hintSize).TextColor(colTextMuted).SingleLine()
	})
}

func (a *App) hardwarePanel(c *ui.Context) {
	ad, hasAd := a.currentAdapterOK()
	headerRight := func() {
		if !hasAd {
			return
		}
		switch ad.Status() {
		case "已连接":
			pill(c, tr("main.status.connected"), colSuccess, colSuccessBg, colSuccessBorder)
		case "无 IP":
			pill(c, tr("main.status.noip"), colWarn, colWarnBg, colWarnBorder)
		default:
			pill(c, tr("main.status.offline"), colDanger, colDangerBg, colDangerBorder)
		}
		if ad.DHCP {
			pill(c, "DHCP", colInfo, colInfoBg, colInfoBorder)
		} else {
			pill(c, tr("main.status.static"), colTextMuted, colSurfaceSubtle, colBorderSoft)
		}
		if spd := ad.SpeedLabel(); spd != "" && ad.Up {
			pill(c, spd, colTextMuted, colSurfaceSubtle, colBorderSoft)
		}
	}
	panelHeader(c, tr("main.hardware.title"), 0, headerRight, func() {
		ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
			ui.Text(c, tr("main.hardware.adapter")).Width(localeWidth(labelW, 132)).FontSize(bodySize).TextColor(colLabel).SingleLine()
			sel := ui.Select(c, &a.adapterLabel, a.adapterNames()).Grow(1).Height(rowH - 2).FontSize(bodySize)
			if sel.Changed() {
				a.selectAdapterByLabel(a.adapterLabel)
				a.RefreshTrayMenu()
			}
			button(c, tr("main.hardware.refresh"), localeWidth(100, 123), a.refreshData).Disabled(a.busyNow())
		})
		actionRow(c, func() {
			button(c, tr("main.hardware.enable"), 0, func() { a.toggleAdapter(true) }).Grow(1).Disabled(a.busyNow() || !hasAd)
			button(c, tr("main.hardware.disable"), 0, func() { a.toggleAdapter(false) }).Grow(1).Disabled(a.busyNow() || !hasAd)
			button(c, tr("main.hardware.connections"), 0, a.openNetworkConnections).Grow(1)
		})
		if a.adaptersErr != "" {
			note(c, "读取网卡失败："+a.adaptersErr)
		} else if hasAd {
			ui.Row(c).Height(24).Gap(rowGap).AlignItems(ui.Center).Children(func() {
				ui.Text(c, hardwareSummary(ad, emptyDash(macaddr.Format(ad.MAC)))).
					FontSize(hintSize).TextColor(colTextMuted).SingleLine().Ellipsis("…").MinWidth(0).Grow(1)
				// The virtual/VPN switch sits at the end of the meta line, so it
				// never narrows the adapter dropdown above.
				quickChip(c, a.virtualToggleButtonLabel(), false, a.toggleVirtualVPN).
					Tooltip("虚拟网卡与 VPN 网卡默认不显示；点击可获取显示，再次点击一键屏蔽")
				quickChip(c, tr("main.hardware.copy"), false, func() {
					c.WriteClipboard(a.currentSummary())
					a.setStatus("✓ 已复制当前网卡网络配置摘要")
				})
			})
			if a.VirtualFallback {
				hint(c, fmt.Sprintf("未检测到物理网卡，已临时展示全部 %d 个虚拟/VPN 网卡；接入物理网卡后它们会自动隐藏。", a.HiddenVirtualCount))
			}
		}
	})
}

func (a *App) computerPanel(c *ui.Context) {
	headerRight := func() {
		ui.Text(c, tr("main.computer.reboot_note")).FontSize(hintSize).TextColor(colTextMuted).SingleLine()
	}
	panelHeader(c, tr("main.computer.title"), 0, headerRight, func() {
		pairRow(c, tr("main.computer.name"), func() {
			textField(c, &a.Form.Computer, 0).Grow(1).Placeholder("如 PC-0001")
		}, tr("main.computer.workgroup"), 52, func() {
			textField(c, &a.Form.Workgroup, 0).Grow(1).Placeholder("WORKGROUP")
		})
		actionRow(c, func() {
			button(c, tr("main.computer.random"), 0, func() {
				a.Form.Computer = hostsys.RandomName()
				a.setStatus("已生成随机计算机名：" + a.Form.Computer)
			}).Grow(1)
			button(c, tr("main.computer.rename"), 0, a.renameComputer).Grow(1).Disabled(a.busyNow())
			button(c, tr("main.computer.join"), 0, a.joinWorkgroup).Grow(1).Disabled(a.busyNow())
			dangerButton(c, tr("main.computer.restart"), 84, func() {
				a.ConfirmRestart = true
			}).Disabled(a.busyNow())
		})
		if a.hostErr != "" {
			note(c, "读取计算机信息失败："+a.hostErr)
		}
	})
}

func (a *App) macPanel(c *ui.Context) {
	ad, hasAd := a.currentAdapterOK()
	status := tr("main.real.unselected")
	if hasAd {
		status = adapterTerm(ad.Status())
	}
	panel(c, tr("main.mac.title"), 0, func() {
		pairRow(c, tr("main.mac.label"), func() {
			monoField(c, &a.Form.MAC, 0).Grow(1).Placeholder("AA-BB-CC-DD-EE-FF")
		}, tr("main.mac.status"), 52, func() {
			textField(c, &status, 0).Grow(1).ReadOnly(true)
		})
		actionRow(c, func() {
			button(c, tr("main.mac.random"), 0, func() {
				a.Form.MAC = macaddr.Format(macaddr.Random())
				a.setStatus("已生成随机单播 MAC：" + a.Form.MAC)
			}).Grow(1)
			button(c, tr("main.mac.set"), 0, a.setMAC).Grow(1).Disabled(a.busyNow() || !hasAd)
			button(c, tr("main.mac.restore"), 0, a.restoreMAC).Grow(1).Disabled(a.busyNow() || !hasAd)
		})
		hint(c, tr("main.mac.hint"))
	}).Grow(1)
}

func (a *App) ipv4Panel(c *ui.Context) {
	snap, hasSnap := a.currentSnapshot()
	liveForm := Form{}
	live, _, hasLive := a.currentLive()
	if hasLive {
		liveForm = live.Form
	}
	fieldChanged := func(cur, base string) bool {
		return hasLive && normFormField(cur) != normFormField(base)
	}
	headerRight := func() {
		btn := quickChip(c, tr("main.ipv4.rollback"), !hasSnap || a.busyNow(), a.rollbackSnapshot)
		if hasSnap {
			btn.Tooltip(fmt.Sprintf("回退至 %s（%s 保存）", snap.Summary, snap.At.Format("15:04:05")))
		} else {
			btn.Tooltip("修改配置前会自动备份快照，届时可一键回退")
		}
		quickChip(c, tr("main.ipv4.history"), false, a.openSnapshotHistory).Tooltip("每次修改前的配置快照：对比、恢复、另存预设与临时配置倒计时")
	}
	panelHeader(c, tr("main.ipv4.title"), 0, headerRight, func() {
		// The nearest temporary configuration's countdown sits on the panel's
		// first row, under the title, so the header keeps its two chips within
		// the panel's width; red for a change that touched the mode or the
		// gateways.
		if text, important := a.SnapshotCountdownText(); text != "" {
			fg, bg, bdr := colWarn, colWarnBg, colWarnBorder
			if important {
				fg, bg, bdr = colDanger, colDangerBg, colDangerBorder
			}
			ui.Row(c).Height(26).Gap(6).AlignItems(ui.Center).Children(func() {
				pill(c, text, fg, bg, bdr).Tooltip("临时配置到时自动恢复；在「配置历史」中可延长、确认或查看原因")
				ui.Spacer(c).Grow(1)
				if id := a.nearestPendingSnapshot(); id != "" {
					quickChip(c, tr("main.ipv4.keep_restore"), a.busyNow(), func() { _ = a.KeepRestore(id) })
					quickChip(c, tr("main.ipv4.restore_now"), a.busyNow(), func() { a.restoreSnapshotRecord(id, snapshotSourceRestore, false) })
				}
			})
			ui.Divider(c)
		}
		ui.RadioGroup(c, func() {
			ui.Radio(c, &a.Form.Mode, formAddressAuto, tr("main.ipv4.auto")).FontSize(bodySize)
			ui.Radio(c, &a.Form.Mode, formAddressManual, tr("main.ipv4.manual")).FontSize(bodySize)
			ui.Radio(c, &a.Form.Mode, formAddressKeep, tr("main.ipv4.keep")).FontSize(bodySize)
		}).Row().Wrap().Gap(6)
		ui.Divider(c)
		auto := a.Form.Mode != formAddressManual
		fieldRow := func(label string, changed, disabled bool, build func()) {
			ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
				col := colLabel
				if changed {
					col = colAccent
				}
				ui.Text(c, label).Width(localeWidth(labelW, 100)).FontSize(bodySize).FontWeight(weightRegular).TextColor(col).SingleLine()
				build()
			})
		}
		fieldRow(tr("main.ipv4.ip"), fieldChanged(a.Form.IP, liveForm.IP), auto, func() {
			in := monoField(c, &a.Form.IP, 0).Grow(1).Disabled(auto).Placeholder("192.168.1.10")
			// /2 可能是 /24 的第一位。键入期间不提前替换未完成的前缀。
			if in.Changed() {
				a.work.ipEditing = true
			}
			_, suffix, slash := strings.Cut(a.Form.IP, "/")
			if a.work.ipEditing && (!in.Focused() || in.Submitted() || (slash && len(suffix) == 2 && !strings.Contains(suffix, "."))) {
				a.normalizeMainIPInput()
				a.work.ipEditing = false
			}
		})
		fieldRow(tr("main.ipv4.mask"), fieldChanged(a.Form.Mask, liveForm.Mask), auto, func() {
			in := monoField(c, &a.Form.Mask, 0).Grow(1).Disabled(auto).Placeholder("255.255.255.0")
			// 裸数字 2、25 也可能是点分掩码 255 的开头。
			if in.Changed() {
				a.work.maskEditing = true
			}
			if a.work.maskEditing && (!in.Focused() || in.Submitted() || (strings.HasPrefix(a.Form.Mask, "/") && len(a.Form.Mask) == 3)) {
				a.normalizeMainMaskInput()
				a.work.maskEditing = false
			}
			if hint := maskPrefixText(a.Form.Mask); hint != "" {
				ui.Text(c, hint).Width(34).FontSize(hintSize).TextColor(colTextMuted).SingleLine()
			}
		})
		fieldRow(tr("main.ipv4.gateway"), fieldChanged(a.Form.Gateway, liveForm.Gateway), auto, func() {
			monoField(c, &a.Form.Gateway, 0).Grow(1).Disabled(auto).Placeholder("192.168.1.1")
			quickChip(c, tr("main.ipv4.clear_gateway"), auto, func() {
				a.Form.Gateway = ""
				a.syncFormToAdvanced()
			}).Tooltip("清空默认网关草稿（不立即写入系统）")
		})
		// The DNS servers are chosen apart from the address: DNS can be set
		// by hand on a DHCP address, or left alone when only the address changes.
		ui.RadioGroup(c, func() {
			ui.Radio(c, &a.Form.DNSMode, model.ModeAuto, tr("main.ipv4.dns_auto")).FontSize(bodySize)
			ui.Radio(c, &a.Form.DNSMode, model.ModeManual, tr("main.ipv4.dns_manual")).FontSize(bodySize)
			ui.Radio(c, &a.Form.DNSMode, model.ModeKeep, tr("main.ipv4.dns_keep")).FontSize(bodySize)
		}).Row().Wrap().Gap(6)
		dnsOff := a.Form.DNSChoice() != model.ModeManual
		dnsField := func(label string, value *string, placeholder, live string) {
			ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
				col := colLabel
				if fieldChanged(*value, live) {
					col = colAccent
				}
				ui.Text(c, label).Width(localeWidth(labelW, 100)).FontSize(bodySize).FontWeight(weightRegular).TextColor(col).SingleLine()
				monoField(c, value, 0).Grow(1).Disabled(dnsOff).Placeholder(placeholder)
			})
		}
		dnsField(tr("main.ipv4.dns1"), &a.Form.DNS1, "192.168.1.1", liveForm.DNS1)
		dnsField(tr("main.ipv4.dns2"), &a.Form.DNS2, "8.8.8.8", liveForm.DNS2)

		// Quick preset chips: built-in masks/DNS stay first, followed by
		// recent and custom quick fills and the management entry.
		a.quickFillRow(c, auto, dnsOff)

		// Conflict pre-check toggle, DHCP history & manual conflict check shortcuts.
		ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Checkbox(c, &a.Conflict.Enabled, tr("main.ipv4.conflict")).FontSize(hintSize).Disabled(auto)
			ui.Spacer(c).Grow(1)
			quickChip(c, a.dhcpHistoryChipLabel(), a.busyNow(), a.openDHCPHistory).
				Tooltip("查看网卡通过 DHCP 自动获取过的 IP / 掩码 / 网关 / DNS 历史，可一键填入静态 IP")
			quickChip(c, tr("main.ipv4.check_conflict"), auto || a.busyNow(), a.checkConflictOnly)
		})

		if err := a.formError(); err != nil {
			note(c, err.Error())
		}
		ui.Divider(c)
		actionRow(c, func() {
			primaryButton(c, tr("main.ipv4.apply"), 0, a.applyNow).Grow(1).Disabled(a.busyNow())
			button(c, tr("main.ipv4.dhcp"), 0, a.applyDHCP).Grow(1).Disabled(a.busyNow())
		})
		actionRow(c, func() {
			button(c, tr("main.ipv4.import"), 0, a.openPresets).Grow(1).Disabled(a.busyNow())
			button(c, tr("main.ipv4.save"), 0, a.saveCurrent).Grow(1).Disabled(a.busyNow())
		})
		actionRow(c, func() {
			button(c, tr("main.ipv4.advanced"), 0, a.openAdvanced).Grow(1).Disabled(a.busyNow())
			button(c, tr("main.ipv4.toolbox"), 0, a.openToolbox).Grow(1).Disabled(a.busyNow())
		})
		ui.Spacer(c).Grow(1)
	}).Grow(1)
}

// formError reports the first validation error across IP, mask, gateway and DNS.
// formError reports the first validation error across the fields the form
// would apply: the address fields when the address is manual, the DNS
// fields when the DNS choice is manual. With nothing typed yet only the
// gateway and DNS entries are checked, so an empty address does not read as
// an error while the user is still filling the form in.
func (a *App) formError() error {
	addressManual := a.Form.Mode == formAddressManual
	dnsManual := a.Form.DNSChoice() == model.ModeManual
	if !addressManual && !dnsManual {
		return nil
	}
	if dnsManual && strings.TrimSpace(a.Form.DNS1) == "" && strings.TrimSpace(a.Form.DNS2) == "" && len(a.Adv.DNS) <= 2 {
		// 手动 with no server would clear the adapter's DNS; the user is
		// still filling the form in. The two form fields are the first two
		// advanced rows once synced, so a third row is a server of its own.
		return fmt.Errorf("请填写 DNS 服务器，或选择自动获取 DNS / DNS 保持不变")
	}
	p := a.Form.Profile("check", "", a.adapter)
	if !addressManual {
		p.IPv4, p.Masks, p.Gateways = nil, nil, nil
	}
	if !dnsManual {
		p.DNS = nil
	}
	if len(p.IPv4) == 0 && len(p.Masks) == 0 && len(p.Gateways) == 0 && len(p.DNS) == 0 {
		return nil
	}
	if len(p.IPv4) == 0 {
		for i, g := range p.Gateways {
			if err := model.ValidateIPv4(g.Addr); err != nil {
				return fmt.Errorf("第 %d 个网关：%w", i+1, err)
			}
		}
		for i, d := range p.DNS {
			if err := model.ValidateIPv4(d); err != nil {
				return fmt.Errorf("第 %d 个 DNS：%w", i+1, err)
			}
		}
		return nil
	}
	return p.Validate()
}

// AboutView draws the about window with the same Fluent header & statusBar.
func (a *App) AboutView(c *ui.Context) {
	useTheme(c)
	a.localeEnsureLoaded()
	headerRight := func() {
		pill(c, "v"+strings.TrimPrefix(a.Version(), "v"), colInfo, colInfoBg, colInfoBorder)
	}
	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		ui.Column(c).Grow(1).Padding(windowPad).Gap(colGap).Children(func() {
			panelHeader(c, tr("main.about.title"), 0, headerRight, func() {
				ui.Text(c, "灵感源于 kn007 的 IP 地址修改器 5.0 重制版，").FontSize(bodySize)
				ui.Text(c, "融合 mulNetworkTest.bat 的项目地点继承、内网分流路由、连通性诊断与代理/Hosts 管理。").FontSize(bodySize)
				ui.Divider(c)
				ui.Text(c, "支持系统：Windows 10 1607 (Build 14393) / Windows Server 2016 及以上 64 位系统").FontSize(hintSize).TextColor(colLabel)
				ui.Text(c, "含 Win10 LTSC / Win11；免安装 WebView2 / .NET / VC++ 运行库").FontSize(hintSize).TextColor(colTextMuted)
				ui.Text(c, "无独立显卡时自动回退 WARP 软件渲染").FontSize(hintSize).TextColor(colTextMuted)
				ui.Divider(c)
				ui.Text(c, "Crafted By OAyy").FontSize(hintSize).TextColor(colLabel)
				ui.Text(c, "Original Made By kn007 · Blog: kn007.net").FontSize(hintSize).TextColor(colTextMuted)
				ui.Text(c, "技术栈：Go 1.27 + mygo 原生 GPU 渲染 UI").FontSize(hintSize).TextColor(colTextMuted)
			}).Grow(1)
		})
		statusBar(c, "就绪", a.Version(), false)
	})
}

func yesNo(b bool) string {
	if b {
		return "是"
	}
	return "否"
}
