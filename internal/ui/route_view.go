package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/netcfg"
	"netshift/internal/pingfan"
	"netshift/internal/routing"
)

// routeCandidates returns the networks the split-routing screen offers.
func routeCandidates(ip string) []routing.Candidate { return routing.Candidates(ip) }

// pingResult is what one ping is reported as.
type pingResult struct {
	Online bool
	RTT    int
	Err    error
}

// pingOne probes one address and returns its result in milliseconds.
func pingOne(ip string, timeoutMs float64) pingResult {
	d := time.Duration(timeoutMs) * time.Millisecond
	if d <= 0 {
		d = time.Second
	}
	r := pingfan.Probe(ip, d)
	return pingResult{Online: r.Online, RTT: int(r.RTT / time.Millisecond), Err: r.Err}
}

// RouteView draws the split-routing screen with unified Fluent cards,
// structured filterable route table with one-click delete, footerBar & statusBar.
func (a *App) RouteView(c *ui.Context) {
	useTheme(c)
	a.localeEnsureLoaded()
	ad := a.currentAdapter()
	adapterHeaderRight := func() {
		if ad.Name != "" {
			overviewStatusChip(c, ad)
		}
		actionW := localeWidth(136, 164)
		button(c, tr("route.refresh_adapter"), actionW, func() {
			a.refreshDataFor("route")
			if cur := a.currentAdapter(); cur.Name != "" {
				a.Route.Gateway = routing.GatewayFor(cur.Gateways, a.savedGatewayForLocation(), a.routePrimaryNet())
			}
			a.computeRoute()
		}).PaddingX(8).Disabled(a.busyNow())
		button(c, tr("route.view_table"), actionW, a.loadRouteTable).PaddingX(8).Disabled(a.busyNow())
	}
	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		ui.Column(c).Grow(1).Padding(windowPad).Gap(rowGap).Children(func() {
			ui.Tabs(c, &a.Route.Tab, tr("route.tab.config"), tr("route.tab.table")).Height(34).FontSize(bodySize)
			if a.Route.Tab == 0 {
				ui.Scroll(c).Grow(1).MinHeight(0).MarginEnd(-windowPad).Children(func() {
					ui.Column(c).Gap(colGap).PaddingEnd(windowPad).Children(func() {
						nsSection(c, "server", tr("route.adapter.title"), nsLabel("所选网卡的 IPv4 地址、掩码与默认网关；刷新后会重新匹配默认网关并更新预览。", "The selected adapter's IPv4 address, mask and default gateway; refreshing re-matches the gateway and updates the preview."), adapterHeaderRight, func() {
							adapter := nsLabel("网卡名称", "Adapter")
							if ad.Name != "" {
								adapter += fmt.Sprintf(nsLabel("（索引 %d）", " (index %d)"), ad.Index)
							}
							toolFacts(c, 4,
								toolFact{adapter, ad.Name, ""},
								toolFact{nsLabel("IPv4 地址", "IPv4 address"), ad.CurrentIP(), monoFont},
								toolFact{nsLabel("子网掩码", "Subnet mask"), firstMask(ad.Masks), monoFont},
								toolFact{nsLabel("默认网关", "Default gateway"), firstOr(ad.Gateways), monoFont},
							)
							switch {
							case ad.Name == "":
								note(c, "没有可用的网卡，请先刷新网卡信息。")
							case ad.CurrentIP() == "":
								note(c, "当前网卡没有 IPv4 地址，请先应用一个静态 IP。")
							case strings.HasPrefix(ad.CurrentIP(), "169.254."):
								note(c, "当前网卡是 169.254 自动地址，请先应用一个静态 IP。")
							}
						})
						a.routeSettingsPanel(c, ad)
						if a.Route.ConfirmUndo {
							a.routeUndoConfirmPanel(c)
						}
						if a.Route.Pending != nil {
							a.routePendingPanel(c)
						}
						if a.hasRouteInput() || len(a.Route.Preview) > 0 || len(a.Route.Steps) > 0 {
							a.routePlanPanel(c)
						}
						if a.Route.Last != nil {
							a.routeResultPanel(c)
						}
						if a.Route.LastUndo != nil {
							a.routeUndoResultPanel(c)
						}
						a.routeLogErrPanel(c)
					})
				})
			} else {
				a.routeTablePanel(c)
			}
		})
		if a.Route.Tab == 0 {
			footerBar(c, func() {
				button(c, tr("route.wizard"), 108, a.openRouteWizard)
				button(c, tr("route.refresh_preview"), 108, func() { a.refreshRoutePreviewFor("route") }).Disabled(a.busyNow())
				if a.Route.Undo != nil && !a.Route.Undo.Empty() && !a.Route.ConfirmUndo {
					dangerChip(c, tr("route.undo"), a.busyNow(), a.undoLastRoute)
				}
				ui.Spacer(c).Grow(1)
				if a.Route.Pending != nil {
					primaryButton(c, tr("route.confirm_run"), 104, a.confirmRouteApply).Disabled(a.busyNow())
				} else {
					primaryButton(c, tr("route.run"), 104, a.applyRoute).Disabled(a.busyNow())
				}
				button(c, tr("common.close"), 84, func() { a.closeWindow("route") })
			})
		} else {
			footerBar(c, func() {
				button(c, tr("route.refresh_table"), 112, a.loadRouteTable).Disabled(a.busyNow())
				ui.Spacer(c).Grow(1)
				button(c, tr("common.close"), 84, func() { a.closeWindow("route") })
			})
		}
		statusBar(c, a.statusText(), a.Version(), a.busyNow())
	})
}

func (a *App) hasRouteInput() bool {
	return len(a.Route.Targets) > 0 || strings.TrimSpace(a.Route.Net) != ""
}

// routeSettingsPanel draws the split-routing settings: the candidate networks
// to tick (any number of them), the custom network to add, the selected ones,
// and the gateway and route options they share.
func (a *App) routeSettingsPanel(c *ui.Context, ad netcfg.Adapter) {
	headerRight := func() {
		pill(c, fmt.Sprintf(nsLabel("已选 %d 个网段", "%d selected"), len(a.Route.Targets)), colInfo, colInfoBg, colInfoBorder)
		quickChip(c, nsLabel("清空已选", "Clear selection"), len(a.Route.Targets) == 0, a.clearRouteTargets)
	}
	nsSection(c, "split", nsLabel("分流设置", "Split routing"), nsLabel("勾选需要走内网的网段，支持同时多选。悬停可查看掩码。设置下一跳网关后，自动跳过当前网卡直连的网段。", "Choose one or more networks. Hover to see the subnet mask. Networks directly connected to this adapter are skipped."), headerRight, func() {
		cands := routeCandidates(ad.CurrentIP())
		toolField(c, nsLabel("常用网段：", "Networks:"), func() {
			routeChoiceGrid(c, len(cands), func() {
				for _, cand := range cands {
					target := routing.Target{Net: cand.Net, Mask: cand.Mask}
					label := fmt.Sprintf("%s (%s)", target.CIDR(), cand.Mask)
					if routeChoice(c, target, a.hasRouteTarget(cand.Net, cand.Mask), label) {
						a.toggleRouteCandidate(cand)
					}
				}
			})
		})

		// A custom network: a.b.c.0 with the mask dropdown, or a CIDR.
		masks := routing.Masks()
		maskLabels := make([]string, 0, len(masks))
		for _, m := range masks {
			maskLabels = append(maskLabels, m.Label)
		}
		if a.Route.MaskChoice == "" {
			if a.Route.Mask == "" {
				a.Route.Mask = "255.255.255.0"
			}
			a.Route.MaskChoice = maskLabel(a.Route.Mask)
		}
		toolFormRow(c, nsLabel("添加网段：", "Add network:"), func() {
			if monoField(c, &a.Route.Net, 0).Grow(1).MinWidth(0).Placeholder(nsLabel("网段或 CIDR，如 10.0.0.0/8", "Network or CIDR")).Changed() {
				// A CIDR carries its own mask: show it in the dropdown.
				if t, err := routing.ParseTarget(a.Route.Net, a.Route.Mask); err == nil && strings.Contains(a.Route.Net, "/") {
					a.Route.Mask = t.Mask
					a.Route.MaskChoice = maskLabel(t.Mask)
				}
			}
			sel := ui.Select(c, &a.Route.MaskChoice, maskLabels).Width(210).Shrink(0).Height(rowH - 2).FontSize(bodySize)
			if sel.Changed() {
				for _, m := range masks {
					if m.Label == a.Route.MaskChoice {
						a.Route.Mask = m.Mask
					}
				}
			}
			button(c, nsLabel("+ 添加", "+ Add"), 88, a.addCustomRouteTarget).Shrink(0).Disabled(strings.TrimSpace(a.Route.Net) == "")
		})

		toolField(c, nsLabel("已选网段：", "Selected:"), func() {
			switch {
			case len(a.Route.Targets) > 0:
				routeTargetList(c, a.Route.Targets, ad, func(n int) string { return fmt.Sprintf("#%d", n) }, a.removeRouteTarget)
			case strings.TrimSpace(a.Route.Net) != "":
				hint(c, fmt.Sprintf(nsLabel("按手动填写的单网段 %s 执行", "Using the entered network %s"), strings.TrimSpace(a.Route.Net)))
			default:
				ui.Row(c).Height(rowH).AlignItems(ui.Center).Children(func() {
					message := a.Route.Err
					if message == "" {
						message = nsLabel("请至少选择或添加一个目标网段", "Select a network or add one above.")
					}
					longNameText(c, message, "", hintSize, colTextMuted).Grow(1)
				})
			}
		})

		ui.Box(c).Height(1).Background(colBorderSoft).MarginY(unit)
		toolFormRow(c, nsLabel("下一跳网关：", "Next hop:"), func() {
			if monoField(c, &a.Route.Gateway, 0).Grow(1).MinWidth(0).Placeholder("192.168.1.1").Label(nsLabel("分流网关", "Route gateway")).Changed() {
				a.computeRoute()
			}
		})
		toolFormRow(c, nsLabel("路由选项：", "Options:"), func() {
			if ui.Checkbox(c, &a.Route.KeepDefault, nsLabel("保留默认路由", "Keep default route")).FontSize(bodySize).Changed() {
				a.computeRoute()
			}
			nsHelp(c, nsLabel("保留默认路由", "Keep default route"), nsLabel("默认保留现有出口。取消勾选后，先添加并核对目标路由，再移除所选网卡的匹配默认路由。", "Keeps the current default route. If unchecked, verifies new routes before removing the matching default route."))
			ui.Box(c).Width(colGap)
			if ui.Checkbox(c, &a.Route.Persist, nsLabel("重启后保留", "Persistent")).FontSize(bodySize).Changed() {
				a.computeRoute()
			}
			nsHelp(c, nsLabel("重启后保留", "Persistent"), nsLabel("重启后保留这些静态路由（route add … -p）。", "Keep added static routes after restarting Windows."))
		})
		if a.hasRouteInput() {
			if !a.Route.KeepDefault {
				routeRemovalWarning(c)
			}
			note(c, a.Route.Err)
		}
	})
}

// routePrimaryNet is the first selected network, or the hand-typed one: the
// network a suggested gateway is derived from.
func (a *App) routePrimaryNet() string {
	if len(a.Route.Targets) > 0 {
		return a.Route.Targets[0].Net
	}
	return a.Route.Net
}

// hasRouteTarget reports whether a network with that mask is selected.
func (a *App) hasRouteTarget(netStr, maskStr string) bool {
	key := (routing.Target{Net: netStr, Mask: maskStr}).Key()
	for _, t := range a.Route.Targets {
		if t.Key() == key {
			return true
		}
	}
	return false
}

// toggleRouteCandidate selects a candidate network, or drops it when it is
// selected already. Selecting fills the gateway from the network when the
// field is empty, and refreshes the preview.
func (a *App) toggleRouteCandidate(cand routing.Candidate) {
	for i, t := range a.Route.Targets {
		if t.Net == cand.Net && t.Mask == cand.Mask {
			a.Route.Targets = append(a.Route.Targets[:i], a.Route.Targets[i+1:]...)
			a.computeRoute()
			a.setStatus("已取消网段 " + (routing.Target{Net: cand.Net, Mask: cand.Mask}).CIDR() +
				fmt.Sprintf("，已选 %d 个", len(a.Route.Targets)))
			return
		}
	}
	a.Route.Targets = append(a.Route.Targets, routing.Target{Net: cand.Net, Mask: cand.Mask})
	if strings.TrimSpace(a.Route.Gateway) == "" {
		a.Route.Gateway = routing.GatewayFor(a.currentAdapter().Gateways, a.savedGatewayForLocation(), cand.Net)
	}
	a.computeRoute()
	a.setStatus("已勾选网段 " + (routing.Target{Net: cand.Net, Mask: cand.Mask}).CIDR() +
		fmt.Sprintf("，已选 %d 个", len(a.Route.Targets)))
}

// addCustomRouteTarget reads the custom network field, appends it to the
// selection and clears the field, keeping the mask dropdown for the next one.
func (a *App) addCustomRouteTarget() {
	t, err := routing.ParseTarget(a.Route.Net, a.Route.Mask)
	if err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	if a.hasRouteTarget(t.Net, t.Mask) {
		a.Route.Net = ""
		a.setStatus("⚠ 网段 " + t.CIDR() + " 已在已选列表中")
		return
	}
	a.Route.Targets = append(a.Route.Targets, t)
	if strings.TrimSpace(a.Route.Gateway) == "" {
		a.Route.Gateway = routing.GatewayFor(a.currentAdapter().Gateways, a.savedGatewayForLocation(), t.Net)
	}
	a.Route.Net = ""
	a.computeRoute()
	a.setStatus("✓ 已添加网段 " + t.CIDR() + "（掩码 " + t.Mask + "）" +
		fmt.Sprintf("，已选 %d 个", len(a.Route.Targets)))
}

// removeRouteTarget drops the selected network at idx and refreshes the preview.
func (a *App) removeRouteTarget(idx int) {
	if idx < 0 || idx >= len(a.Route.Targets) {
		return
	}
	removed := a.Route.Targets[idx]
	a.Route.Targets = append(a.Route.Targets[:idx], a.Route.Targets[idx+1:]...)
	a.computeRoute()
	a.setStatus("已移除网段 " + removed.CIDR() + fmt.Sprintf("，已选 %d 个", len(a.Route.Targets)))
}

// clearRouteTargets drops every selected network and refreshes the preview.
func (a *App) clearRouteTargets() {
	a.Route.Targets = nil
	a.computeRoute()
	a.setStatus("已清空已选网段")
}

func (a *App) routeTablePanel(c *ui.Context) {
	filtered := a.filteredRoutes()
	modeLabel := "原始输出"
	if a.Route.ShowRawOutput {
		modeLabel = "可视化列表"
	}
	headerRight := func() {
		summary := routeTableAtText(a.Route.TableAt)
		if !a.Route.TableAt.IsZero() {
			summary = fmt.Sprintf("%d 条，读取于 %s", len(filtered), summary)
		}
		pill(c, summary, colTextMuted, colSurfaceSubtle, colBorderSoft)
		quickChip(c, modeLabel, false, func() {
			a.Route.ShowRawOutput = !a.Route.ShowRawOutput
		})
		if a.Route.Output != "" {
			quickChip(c, "复制原文", false, func() {
				copyWithNotice(c, a.Route.Output, nsLabel("路由表原文", "Route table"))
				a.setStatus("✓ 已复制路由表原文")
			})
		}
	}
	nsSection(c, "layers", "IPv4 路由表管理", nsLabel("查看、筛选路由表并删除单条静态或永久路由；删除时会按网卡接口定位并回读确认。", "View and filter the route table and delete a single static or persistent route; deletion targets the adapter interface and reads back to verify."), headerRight, func() {
		if a.Route.ShowRawOutput {
			if strings.TrimSpace(a.Route.Output) == "" {
				toolEmpty(c, "layers", nsLabel("暂无路由表原文", "No raw output"), nsLabel("选择「刷新路由表」读取当前数据", "Refresh the routing table to load data"))
				return
			}
			ui.Scroll(c).Grow(1).Background(colCodeBg).Radius(ctrlRadius).Padding(10).Children(func() {
				ui.Column(c).Gap(2).Children(func() {
					for _, line := range strings.Split(a.Route.Output, "\n") {
						ui.Text(c, line).Font(monoFont).FontSize(hintSize).TextColor(colCodeText).Wrap()
					}
				})
			})
			return
		}
		ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
			searchField(c, &a.Route.Filter, "按目标网段、掩码、网关或接口筛选").Grow(1).MinWidth(0)
			ui.Checkbox(c, &a.Route.OnlyPersistent, "仅看永久路由").FontSize(bodySize)
			if strings.TrimSpace(a.Route.Filter) != "" || a.Route.OnlyPersistent {
				quickChip(c, nsLabel("清除筛选", "Clear filters"), false, func() {
					a.Route.Filter, a.Route.OnlyPersistent = "", false
				})
			}
		})
		if len(filtered) == 0 {
			switch {
			case len(a.Route.Entries) > 0:
				toolEmpty(c, "search", nsLabel("没有匹配的路由", "No matching routes"), nsLabel("修改条件或清除筛选", "Edit or clear the filters"))
			case a.Route.TableAt.IsZero():
				toolEmpty(c, "layers", nsLabel("尚未读取路由表", "Routing table not loaded"), nsLabel("选择「刷新路由表」读取 IPv4 路由", "Refresh the routing table to load IPv4 routes"))
			default:
				toolEmpty(c, "layers", nsLabel("未读取到 IPv4 路由条目", "No IPv4 routes found"), nsLabel("查看原始输出或重新刷新路由表", "Check raw output or refresh the table"))
			}
			return
		}
		ipW := max(float32(112), 9*hintSize)
		const kindW, actionW = 100, 60
		toolHead(c).Children(func() {
			toolHeading(c, "目标网段", ipW)
			toolHeading(c, "子网掩码", ipW)
			toolHeading(c, "网关", ipW)
			toolHeading(c, "网卡 / 接口", 0)
			toolHeading(c, "类型 / 跃点", kindW)
			toolHeading(c, "操作", actionW).TextAlign(ui.Center)
		})
		ui.Scroll(c).Grow(1).MarginEnd(-panelPad).Children(func() {
			ui.Column(c).PaddingEnd(panelPad).Children(func() {
				for i, entry := range filtered {
					key := fmt.Sprintf("rt-%d-%s-%s-%v", i, entry.Dest, entry.Gateway, entry.Persistent)
					toolDataRow(c.Key(key)).Children(func() {
						longNameText(c, entry.Dest, monoFont, hintSize, colText).Width(ipW).Shrink(0)
						longNameText(c, entry.Mask, monoFont, hintSize, colText).Width(ipW).Shrink(0)
						longNameText(c, entry.Gateway, monoFont, hintSize, colLabel).Width(ipW).Shrink(0)
						longNameText(c, a.routeInterfaceLabel(entry), "", hintSize, colTextMuted).Grow(1)
						ui.Box(c).Width(kindW).Shrink(0).Children(func() {
							if entry.Persistent {
								pill(c, "永久  "+entry.Metric, colInfo, colInfoBg, colInfoBorder)
							} else {
								ui.Text(c, "活动  "+entry.Metric).FontSize(hintSize).TextColor(colTextMuted).SingleLine()
							}
						})
						ui.Button(c, "删除").Size(actionW, rowH-4).FontSize(hintSize).TextColor(colDanger).
							Disabled(a.busyNow()).OnClick(func() {
							a.deleteRouteEntry(entry)
						})
					})
				}
			})
		})
	}).Grow(1)
}

func (a *App) filteredRoutes() []routing.RouteEntry {
	q := strings.ToLower(strings.TrimSpace(a.Route.Filter))
	var out []routing.RouteEntry
	for _, e := range a.Route.Entries {
		if a.Route.OnlyPersistent && !e.Persistent {
			continue
		}
		if q != "" {
			if !strings.Contains(strings.ToLower(e.Dest), q) &&
				!strings.Contains(strings.ToLower(e.Mask), q) &&
				!strings.Contains(strings.ToLower(e.Gateway), q) &&
				!strings.Contains(strings.ToLower(e.Interface), q) {
				continue
			}
		}
		out = append(out, e)
	}
	return out
}

// savedGatewayForLocation returns the gateway the saved profiles know for the
// location being edited, as the batch script does.
func (a *App) savedGatewayForLocation() string {
	site := strings.TrimSpace(a.Pre.Location)
	if site == "" {
		return ""
	}
	var gw string
	for _, p := range a.profiles {
		if p.Location == site && p.PrimaryGateway() != "" {
			gw = p.PrimaryGateway()
		}
	}
	return gw
}

func maskLabel(mask string) string {
	for _, m := range routing.Masks() {
		if m.Mask == mask {
			return m.Label
		}
	}
	return ""
}

func emptyDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

func firstOr(list []string) string {
	if len(list) == 0 {
		return ""
	}
	return list[0]
}
