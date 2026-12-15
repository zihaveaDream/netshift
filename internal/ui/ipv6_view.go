package ui

import (
	"fmt"
	"strconv"

	"github.com/egoist/mygo/ui"
)

// IPv6View draws the IPv6 page of the selected adapter: its addresses with
// prefix, scope and origin, its gateways and DNS source, the manual address
// draft, the DNS mode draft, the frozen preview and the last result. It
// only shows and edits drafts; nothing here writes before the confirmation
// dialog, and every write goes through the injected executor seams.
func (a *App) IPv6View(c *ui.Context) {
	useTheme(c)
	a.localeEnsureLoaded()
	a.ipv6RenderInitial()
	locked := a.busyNow()
	st := &a.IPv6
	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).Padding(windowPad).Gap(colGap).Children(func() {
				a.ipv6InfoPanel(c)
				a.ipv6AddressPanel(c, locked)
				a.ipv6DNSPanel(c, locked)
				a.ipv6PreviewPanel(c)
			})
		})
		footerBar(c, func() {
			ready := st.Preview != nil && st.PreviewFingerprint == a.ipv6DraftFingerprint()
			preview, confirm := primaryButton, button
			if ready {
				preview, confirm = button, primaryButton
			}
			width := localeWidth(126, 160)
			button(c, tr("v6.reload"), width, a.ipv6Refresh).Disabled(locked)
			preview(c, tr("v6.preview"), width, func() { a.ipv6Preview() }).Disabled(locked)
			confirm(c, tr("v6.confirm"), width, a.ipv6RequestConfirm).Disabled(!ready || locked)
			ui.Spacer(c).Grow(1)
			button(c, tr("common.close"), 84, func() { a.closeWindow("ipv6") })
		})
		statusBar(c, a.statusText(), a.Version(), a.busyNow())
	})
	if st.Confirm && st.Preview != nil {
		res := ui.AlertDialog(c, &st.Confirm, "确认应用 IPv6 变更",
			fmt.Sprintf("将修改所选网卡的手动 IPv6 地址或 DNS：\n\n%s\n\n- 只修改上面列出的手动地址和 IPv6 DNS；链路本地与自动地址保持不变，不会关闭 IPv6。\n- 修改前会先把修改前状态写入数据目录 ipv6_restore 的恢复记录并回读校验；写入后会回读验证，失败时按恢复记录回滚。\n\n确定应用吗？", ipv6PlanLines(st.Preview)),
			"取消", "确认应用")
		switch res {
		case 1:
			a.applyIPv6Preview()
		case 0:
			st.Confirm = false
			a.setStatus("已取消，未写入任何配置")
		}
	}
}

// ipv6RenderInitial keeps the DNS choice at its 保持不变 default before the
// select binds to it, and never starts a read from the draw path.
func (a *App) ipv6RenderInitial() {
	if a.IPv6.DNSChoice == "" {
		a.IPv6.DNSChoice = ipv6DNSKeepChoice
	}
	if a.IPv6.NewPrefix == "" {
		a.IPv6.NewPrefix = "64"
	}
}

func (a *App) ipv6InfoPanel(c *ui.Context) {
	st := &a.IPv6
	nsSection(c, "monitor", tr("v6.info"), nsLabel("这里显示所选网卡的 IPv6 地址、网关与 DNS 来源，不进行任何主动探测，也不会关闭 IPv6。确认前只编辑草稿。", "IPv6 addresses, gateway and DNS source of the selected interface; no active probes, IPv6 shutdown or configuration changes before confirmation."), func() {
		if st.Loaded {
			pill(c, fmt.Sprintf("%d 个地址", len(st.State.Addresses)), colInfo, colInfoBg, colInfoBorder)
			dnsFg, dnsBg, dnsBorder := colTextMuted, colSurfaceSubtle, colBorderSoft
			if !st.State.DNS.Known() {
				dnsFg, dnsBg, dnsBorder = colWarn, colWarnBg, colWarnBorder
			}
			pill(c, "DNS 来源："+st.State.DNS.StateLabel(), dnsFg, dnsBg, dnsBorder)
		}
	}, func() {
		if st.GUID == "" {
			toolEmpty(c, "network", nsLabel("未选择网卡", "No adapter selected"), nsLabel("请先在主界面选择一张网卡。", "Select an adapter in the main window."))
			return
		}
		if st.Loaded {
			link := nsLabel("已断开", "Disconnected")
			if st.State.Up {
				link = nsLabel("已连接", "Connected")
			}
			toolFacts(c, 3,
				toolFact{nsLabel("网卡", "Adapter"), st.AdapterName, ""},
				toolFact{tr("v6.index"), strconv.Itoa(st.State.Index), monoFont},
				toolFact{tr("v6.link"), link, ""},
			)
		} else {
			toolFormRow(c, nsLabel("网卡：", "Adapter:"), func() {
				longNameText(c, st.AdapterName, "", bodySize, colText).Grow(1)
			})
		}
		labelWidth := max(toolLabelWidth(), 10*hintSize)
		a.toolReading(c, nsLabel("GUID：", "GUID:"), st.GUID, labelWidth)
		if !st.Loaded {
			if st.ReadErr != "" {
				note(c, st.ReadErr)
			} else {
				hint(c, "尚未读取 IPv6 信息，点击「重新读取」。")
			}
			return
		}
		ui.Column(c).Gap(unit).Children(func() {
			a.toolReading(c, tr("v6.gateway"), ipv6JoinOrDash(st.State.Gateways), labelWidth)
			a.toolReading(c, tr("v6.servers"), ipv6JoinOrDash(st.State.DNS.Servers), labelWidth)
		})
		if !st.State.DNS.Known() {
			hint(c, "DNS 来源未知：读取不到自动或手动的来源标签，无法保存 DNS 的恢复记录，因此不会修改 DNS；增删手动地址不受影响。")
		}
		note(c, st.ReadErr)
	})
}

func (a *App) ipv6AddressPanel(c *ui.Context, locked bool) {
	st := &a.IPv6
	nsSection(c, "network", "IPv6 地址", nsLabel("只增删你明确选中的手动地址；链路本地、路由器通告、DHCPv6、链路层自动、随机与来源未知的地址一律保留。仅支持全局单播或唯一本地（ULA）地址，前缀 1~128；IPv4 由主界面管理。", "Only explicitly selected manual addresses are added or removed; link-local, router-advertised, DHCPv6, link-layer automatic, random and unknown-origin addresses are kept. Only global unicast or unique local (ULA) addresses with prefix 1~128 are supported; IPv4 is managed in the main window."), nil, func() {
		scopeW, originW, actionW := float32(100), float32(108), 12*hintSize+12
		toolHead(c).Children(func() {
			toolHeading(c, nsLabel("地址 / 前缀", "Address / prefix"), 0)
			toolHeading(c, nsLabel("作用域", "Scope"), scopeW)
			toolHeading(c, nsLabel("来源", "Origin"), originW)
			toolHeading(c, nsLabel("操作", "Actions"), actionW).TextAlign(ui.Center)
		})
		if !st.Loaded || len(st.State.Addresses) == 0 {
			if st.Loaded {
				hint(c, "当前没有读取到 IPv6 地址。")
			} else {
				hint(c, "尚未读取 IPv6 地址。")
			}
		}
		if st.Loaded && len(st.State.Addresses) > 0 {
			toolList(c, nsLabel("IPv6 地址列表", "IPv6 addresses"), len(st.State.Addresses), 5, rowH+6, func() {
				for _, addr := range st.State.Addresses {
					addr := addr
					toolDataRow(c.Key("ipv6-addr-" + addr.Key())).Children(func() {
						longNameText(c, addr.String(), monoFont, bodySize, colText).Grow(1)
						longNameText(c, addr.Scope().String(), "", hintSize, colLabel).Width(scopeW).Shrink(0)
						longNameText(c, addr.Origin.String(), "", hintSize, colLabel).Width(originW).Shrink(0)
						ui.Row(c).Width(actionW).Shrink(0).Gap(6).Center().Children(func() {
							if !addr.Manual() {
								hint(c, "保留，不修改")
								return
							}
							if st.Remove[addr.Key()] {
								pill(c, "将删除", colWarn, colWarnBg, colWarnBorder)
								quickChip(c, "取消删除", locked, func() { a.ipv6ToggleRemove(addr) })
							} else {
								quickChip(c, "标记删除", locked, func() { a.ipv6ToggleRemove(addr) })
							}
						})
					})
				}
			})
		}
		ui.Divider(c)
		ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
			ui.Text(c, tr("v6.address")).Width(9 * bodySize).FontSize(bodySize).TextColor(colLabel).SingleLine()
			monoField(c, &st.NewIP, 0).MinWidth(0).Grow(1).Placeholder("如 2001:db8::20").Disabled(locked)
			ui.Text(c, "前缀 /").FontSize(hintSize).TextColor(colLabel).SingleLine()
			monoField(c, &st.NewPrefix, 54).Placeholder("64").Disabled(locked)
			button(c, nsLabel("加入草稿", "Add to draft"), localeWidth(108, 132), func() { a.ipv6AddDraftAddress() }).Disabled(locked)
		})
		if len(st.DraftAdds) > 0 {
			toolList(c, nsLabel("待新增地址", "Draft addresses"), len(st.DraftAdds), 4, rowH+6, func() {
				for _, d := range st.DraftAdds {
					d := d
					toolDataRow(c).Children(func() {
						longNameText(c, "待新增："+d.String(), monoFont, hintSize, colText).Grow(1)
						pill(c, d.Scope().String(), colInfo, colInfoBg, colInfoBorder)
						quickChip(c, "移除", locked, func() { a.ipv6RemoveDraftAddress(d) })
					})
				}
			})
		}
		note(c, st.DraftErr)
	})
}

func (a *App) ipv6DNSPanel(c *ui.Context, locked bool) {
	st := &a.IPv6
	nsSection(c, "globe", "IPv6 DNS", nsLabel("保持不改动当前 DNS；自动把 IPv6 DNS 交回 DHCP / 路由器通告提供（netsh source=dhcp）；手动按输入顺序写入 DNS 列表，至少一个，不接受 IPv4、链路本地或组播地址。", "Keep leaves DNS unchanged; Auto returns IPv6 DNS to DHCP/router advertisements (netsh source=dhcp); Manual writes the DNS list in input order, requires at least one entry and rejects IPv4, link-local or multicast addresses."), nil, func() {
		ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
			ui.Text(c, nsLabel("DNS 模式：", "DNS mode:")).Width(9 * bodySize).FontSize(bodySize).TextColor(colLabel).SingleLine()
			ui.Select(c, &st.DNSChoice, ipv6DNSChoices).Disabled(locked).Grow(1).MinWidth(0).Height(rowH - 2).FontSize(bodySize)
			if st.Loaded {
				hint(c, "当前："+st.State.DNS.StateLabel())
			}
		})
		switch st.DNSChoice {
		case ipv6DNSManualChoice:
			ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
				ui.Text(c, nsLabel("DNS 服务器：", "DNS servers:")).Width(9 * bodySize).FontSize(bodySize).TextColor(colLabel).SingleLine()
				monoField(c, &st.DNSServers, 0).Grow(1).Placeholder("IPv6 地址，逗号或空格分隔，如 2001:db8::53, fd00::53").Disabled(locked)
			})
		}
	})
}

func (a *App) ipv6PreviewPanel(c *ui.Context) {
	st := &a.IPv6
	stale := st.Preview != nil && st.PreviewFingerprint != a.ipv6DraftFingerprint()
	nsSection(c, "shield", "变更预览与结果", nsLabel("列出待执行步骤、恢复记录路径与上次执行结果；执行后会逐条回读验证，失败时按恢复记录回滚。", "Lists pending steps, restore record path and last result; execution reads back each change and rolls back from the restore record on failure."), func() {
		if stale {
			pill(c, nsLabel("草稿已修改", "Draft changed"), colWarn, colWarnBg, colWarnBorder)
		} else if st.Preview != nil {
			pill(c, fmt.Sprintf("%d 项待确认", len(st.Preview.Steps)), colWarn, colWarnBg, colWarnBorder)
		}
		if st.RecordPath != "" {
			pill(c, "恢复记录已保存", colInfo, colInfoBg, colInfoBorder)
		}
	}, func() {
		if stale {
			hint(c, nsLabel("上次预览已失效，请重新预览变更。", "Preview the updated draft before applying changes."))
		} else if st.Preview == nil {
			hint(c, nsLabel("选择「预览变更」核对草稿，确认后才会写入。", "Preview the draft before confirming changes."))
		} else {
			ui.Scroll(c).MaxHeight(176).Background(colSurfaceSubtle).Radius(ctrlRadius).Children(func() {
				ui.Column(c).Gap(6).Padding(8, 16, 8, 8).Children(func() {
					for i, step := range st.Preview.Steps {
						ui.Text(c, fmt.Sprintf("%d. %s", i+1, step.String())).Font(monoFont).FontSize(hintSize).TextColor(colText).Wrap()
					}
				})
			})
			hint(c, "以上仅为预览，尚未写入任何配置；确认后才会写入。")
		}
		if st.RecordPath != "" {
			hint(c, "最近一次恢复记录："+st.RecordPath)
		}
		if st.LastNotice != "" {
			hint(c, "上次结果："+st.LastNotice)
		}
		for _, line := range st.Report {
			hint(c, "- "+line)
		}
		note(c, st.LastErr)
	})
}
