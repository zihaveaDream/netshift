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
		if ad.Name == "" {
			return
		}
		if ad.Status() == "已连接" {
			pill(c, "已连接", colSuccess, colSuccessBg, colSuccessBorder)
		} else {
			pill(c, ad.Status(), colWarn, colWarnBg, colWarnBorder)
		}
		pill(c, fmt.Sprintf("索引 %d", ad.Index), colTextMuted, colSurfaceSubtle, colBorderSoft)
	}
	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		ui.Column(c).Grow(1).Padding(windowPad).Gap(rowGap).Children(func() {
			ui.Tabs(c, &a.Route.Tab, tr("route.tab.config"), tr("route.tab.table")).Height(34).FontSize(bodySize)
			if a.Route.Tab == 0 {
				ui.Scroll(c).Grow(1).Children(func() {
					ui.Column(c).Gap(rowGap).Children(func() {
						nsSection(c, "server", tr("route.adapter.title"), nsLabel("所选网卡的 IPv4 地址、掩码与默认网关；刷新后会重新匹配默认网关并更新预览。", "The selected adapter's IPv4 address, mask and default gateway; refreshing re-matches the gateway and updates the preview."), adapterHeaderRight, func() {
							ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
								ui.Text(c, emptyDash(ad.Name)).Grow(1).FontSize(bodySize).TextColor(colText).SingleLine()
								button(c, tr("route.refresh_adapter"), 124, func() {
									a.refreshDataFor("route")
									if cur := a.currentAdapter(); cur.Name != "" {
										a.Route.Gateway = routing.GatewayFor(cur.Gateways, a.savedGatewayForLocation(), a.routePrimaryNet())
									}
									a.computeRoute()
								}).Disabled(a.busyNow())
								button(c, tr("route.view_table"), 108, a.loadRouteTable).Disabled(a.busyNow())
							})
							ui.Row(c).Height(22).Gap(colGap).AlignItems(ui.Center).Children(func() {
								hint(c, fmt.Sprintf("IPv4：%s    掩码：%s    默认网关：%s",
									emptyDash(ad.CurrentIP()), emptyDash(firstMask(ad.Masks)), emptyDash(firstOr(ad.Gateways))))
							})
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
						a.routePlanPanel(c)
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
				button(c, tr("route.wizard"), 96, a.openRouteWizard)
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

// routeSettingsPanel draws the split-routing settings: the candidate networks
// to tick (any number of them), the custom network to add, the selected ones,
// and the gateway and route options they share.
func (a *App) routeSettingsPanel(c *ui.Context, ad netcfg.Adapter) {
	headerRight := func() {
		pill(c, fmt.Sprintf("已选 %d 个网段", len(a.Route.Targets)), colInfo, colInfoBg, colInfoBorder)
		quickChip(c, "清空已选", len(a.Route.Targets) == 0, a.clearRouteTargets)
	}
	nsSection(c, "split", "分流设置", nsLabel("勾选需要走内网的网段，支持同时多选，如 10 段和 172.16 段。设置下一跳网关后，自动跳过当前网卡直连的网段。", "Choose the destination networks for the internal route and set the next-hop gateway; networks directly connected to this adapter are skipped."), headerRight, func() {
		// Candidate networks: a tick is a selection, a second click drops it.
		cands := routeCandidates(ad.CurrentIP())
		ui.Grid(c).Columns(2).Gap(6).Children(func() {
			for _, cand := range cands {
				cand := cand
				checked := a.hasRouteTarget(cand.Net, cand.Mask)
				box := ui.Checkbox(c, &checked, fmt.Sprintf("%s (%s)", (routing.Target{Net: cand.Net, Mask: cand.Mask}).CIDR(), cand.Mask)).
					FontSize(bodySize).Tooltip(cand.Label)
				if box.Changed() {
					a.toggleRouteCandidate(cand)
				}
			}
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
		formRow(c, "添加网段:", func() {
			if monoField(c, &a.Route.Net, 0).Grow(1).MinWidth(0).Placeholder("172.16.0.0 或 10.0.0.0/8").Changed() {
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
			button(c, "+ 添加", 84, a.addCustomRouteTarget).Shrink(0)
		})

		// The selected networks, each with its live direct flag and a 移除.
		if len(a.Route.Targets) == 0 && strings.TrimSpace(a.Route.Net) == "" {
			hint(c, "请从上方勾选或手动添加至少一个目标网段。")
		} else {
			ui.Column(c).Gap(4).Children(func() {
				for i, t := range a.Route.Targets {
					i, t := i, t
					direct := routing.IsDirectOn(ad.IPv4, ad.Masks, t.Net, t.Mask)
					ui.Row(c.Key(fmt.Sprintf("route-target-%d-%s", i, t.CIDR()))).Height(28).PaddingX(8).Gap(8).
						AlignItems(ui.Center).Background(colSurfaceSubtle).Border(1, colBorderSoft).Radius(ctrlRadius).Children(func() {
						ui.Text(c, fmt.Sprintf("#%d", i+1)).Width(24).FontSize(hintSize).TextColor(colTextMuted).SingleLine()
						ui.Text(c, t.CIDR()).Width(150).FontSize(bodySize).TextColor(colText).SingleLine()
						ui.Text(c, t.Mask).Width(120).FontSize(hintSize).TextColor(colTextMuted).SingleLine()
						if direct {
							pill(c, "直连，跳过添加", colSuccess, colSuccessBg, colSuccessBorder).
								Tooltip("该网段与当前网卡同网段，视为直连，不执行 route add")
						}
						ui.Spacer(c).Grow(1)
						dangerChip(c, "移除", false, func() { a.removeRouteTarget(i) })
					})
				}
				// A hand-typed network not added yet is still part of the plan (the
				// single-network form); say so, so the preview never surprises.
				if len(a.Route.Targets) == 0 {
					hint(c, fmt.Sprintf("按手动填写的单网段 %s 执行；点「+ 添加」可继续追加更多网段。", emptyDash(strings.TrimSpace(a.Route.Net))))
				}
			})
		}

		formRow(c, "下一跳网关:", func() {
			if monoField(c, &a.Route.Gateway, 220).Placeholder("192.168.1.1").Changed() {
				a.computeRoute()
			}
		})
		ui.Column(c).Gap(unit).Children(func() {
			if ui.Checkbox(c, &a.Route.KeepDefault, "保留默认路由（不执行 route delete 0.0.0.0）").FontSize(bodySize).Changed() {
				a.computeRoute()
			}
			if ui.Checkbox(c, &a.Route.Persist, "重启后保留这些静态路由（route add … -p）").FontSize(bodySize).Changed() {
				a.computeRoute()
			}
		})
		hint(c, "默认保留现有出口。取消勾选后，先添加并核对目标路由，再移除所选网卡的匹配默认路由。")
		note(c, a.Route.Err)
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
			ui.Scroll(c).Grow(1).Background(colCodeBg).Radius(ctrlRadius).Padding(10).Children(func() {
				ui.Column(c).Gap(2).Children(func() {
					for _, line := range strings.Split(a.Route.Output, "\n") {
						ui.Text(c, line).Font(monoFont).FontSize(hintSize).TextColor(colCodeText).SingleLine()
					}
				})
			})
			return
		}
		ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
			searchField(c, &a.Route.Filter, "按目标网段、掩码、网关或接口筛选").Grow(1)
			ui.Checkbox(c, &a.Route.OnlyPersistent, "仅看永久路由").FontSize(bodySize)
		})
		ui.Row(c).Height(24).PaddingX(7).Gap(rowGap).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "目标网段").Width(120).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel)
			ui.Text(c, "子网掩码").Width(120).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel)
			ui.Text(c, "网关").Width(130).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel)
			ui.Text(c, "网卡 / 接口").Grow(1).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel)
			ui.Text(c, "类型 / 跃点").Width(100).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel)
			ui.Box(c).Width(60)
		})
		ui.Scroll(c).Grow(1).Children(func() {
			if len(filtered) == 0 {
				hint(c, "尚未加载路由表或没有匹配条目，请点击左下角「刷新路由表」。")
				return
			}
			ui.Column(c).Gap(4).Children(func() {
				for i, entry := range filtered {
					entry := entry
					key := fmt.Sprintf("rt-%d-%s-%s-%v", i, entry.Dest, entry.Gateway, entry.Persistent)
					ui.Row(c.Key(key)).Height(rowH).PaddingX(6).Gap(rowGap).AlignItems(ui.Center).
						Background(colSurfaceSubtle).Border(1, colBorderSoft).Radius(ctrlRadius).Children(func() {
						ui.Text(c, entry.Dest).Width(120).FontSize(hintSize).TextColor(colText).SingleLine()
						ui.Text(c, entry.Mask).Width(120).FontSize(hintSize).TextColor(colText).SingleLine()
						ui.Text(c, entry.Gateway).Width(130).FontSize(hintSize).TextColor(colLabel).SingleLine()
						iface := a.routeInterfaceLabel(entry)
						ui.Text(c, iface).Grow(1).FontSize(hintSize).TextColor(colTextMuted).SingleLine().Ellipsis("…").MinWidth(0).Tooltip(iface)
						ui.Box(c).Width(100).Children(func() {
							if entry.Persistent {
								pill(c, "永久  "+entry.Metric, colInfo, colInfoBg, colInfoBorder)
							} else {
								ui.Text(c, "活动  "+entry.Metric).FontSize(hintSize).TextColor(colTextMuted).SingleLine()
							}
						})
						ui.Button(c, "删除").Size(60, rowH-6).FontSize(hintSize).TextColor(colDanger).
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
