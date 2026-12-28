package ui

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

func trafficGroupLoopbackOnly(g trafficPortGroup) bool {
	has := false
	for _, b := range g.Bindings {
		if !b.Loopback {
			return false
		}
		has = true
	}
	return has
}

func (a *App) trafficNICCached(g trafficPortGroup, ad fw.Adapter, ads []fw.Adapter, missing []string) trafficNICVerdict {
	ts := &a.fw.traffic
	s := &a.fw
	problem := s.portPolicyProblem()
	ver := strings.Join([]string{s.policy.Version, strconv.FormatBool(s.policy.HasListenerPolicy()),
		strings.Join(s.policy.Missing, ";"), problem, s.policyErr, strings.Join(missing, ";")}, "|")
	if ts.nicCache == nil || ts.nicCacheVer != ver {
		ts.nicCache = make(map[string]trafficNICVerdict)
		ts.nicCacheVer = ver
		ts.listeners = nil
		if problem == "" && s.policy.HasListenerPolicy() {
			ts.listeners = portListenerIndex(s.policy)
		}
	}
	key := strings.Join([]string{g.Key, trafficBindingKey(g), g.Process.Problem, strings.Join(g.Process.Services, ","), trafficAdapterKey(ad, ads)}, "|")
	if v, ok := ts.nicCache[key]; ok {
		return v
	}
	if len(ts.nicCache) >= 4096 {
		clear(ts.nicCache)
	}
	if problem == "" && s.policyErr != "" {
		problem = s.portNetworkProblem(ad)
	}
	v := evalTrafficNICIndexed(g, ad, ads, s.policy, problem, missing, ts.listeners)
	ts.nicCache[key] = v
	return v
}

func (a *App) fwPortsPage(c *ui.Context, w, h float32) fwPortDisplay {
	v := a.fwView()
	ts := &a.fw.traffic
	ads := a.fwConnectedAdapters()
	display := a.fw.portDisplay(c, ads)
	cw := w
	narrow := cw < 750

	// 工具栏固定，数据区在剩余高度内滚动。
	ui.Column(c).Fill().Gap(8).Children(func() {
		ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
			a.fwSearch(c, "搜索端口或程序", min(250, max(124, cw*0.20)))
			fwProcessSelect(c, v)
			_, maxCols := trafficVisibleNICs(ads, "", cw)
			if len(ads) <= maxCols {
				trafficNICSelect(c, v, ads, min(185, max(130, cw*0.2)))
			} else {
				labels, ids := trafficNICOptions(ads)
				nsTooltip(c, ui.MenuButton(c, fmt.Sprintf("切换网卡（共 %d）", len(ads)), func(m *ui.Menu) {
					for _, label := range labels {
						if m.Item(label).Chosen() {
							v.Filters["nicGUID"] = ids[label]
							v.ResetScroll()
						}
					}
				}).Height(rowH-2).FontSize(bodySize), "选择单张已连接的网卡，或恢复并排比较")
			}
			if narrow {
				nsTooltip(c, fwAction(c, "刷新", 44, colLabel, a.fwRefresh), "立即重新读取端口、网卡和防火墙策略")
			} else {
				nsTooltip(c, nsAction(c, "refresh", "刷新", a.fwRefresh), "立即重新读取端口、网卡和防火墙策略")
			}
			moreLabel := "更多筛选"
			if v.More {
				moreLabel = "收起筛选"
			}
			fwAction(c, moreLabel, 72, colLabel, func() { v.More = !v.More })
			ui.Spacer(c).Grow(1)
			if cw < 870 {
				fwAction(c, "状态说明", 72, colLabel, a.fwPortStatusHelp)
			} else {
				nsTooltip(c, nsAction(c, "help", "状态说明", a.fwPortStatusHelp), "查看端口状态说明")
			}
		})
		if v.More {
			ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
				trafficOptionSelect(c, v, "proto", "全部协议", []string{"全部协议", "TCP", "UDP"}, 96)
				trafficOptionSelect(c, v, "family", "全部地址族", []string{"全部地址族", "IPv4", "IPv6"}, 104)
				trafficOptionSelect(c, v, "scope", "全部范围", []string{"全部范围", "仅本机访问", "全部地址", "指定地址"}, 124)
				nsTooltip(c, fwAction(c, "清除筛选", 92, colLabel, v.ClearFilters), "清空关键词和手动筛选，保留来源条件")
			})
		}

		nicGUID := trafficNormGUID(v.Filters["nicGUID"])
		shownNICs, _ := trafficVisibleNICs(ads, nicGUID, cw)
		if hold := v.portHold; hold != nil && len(hold.adapters) > 0 {
			shownNICs, _ = trafficVisibleNICs(hold.adapters, nicGUID, cw)
			shownNICs = slices.Clone(shownNICs)
			for i, ad := range shownNICs {
				if live, ok := trafficAdapterByGUID(ads, ad.GUID); ok && !portAdapterChanged(ad, ads) {
					shownNICs[i] = live
				}
			}
		}

		if display.quiet || (ts.portsLoading && ts.portsAt.IsZero() && ts.portsErr == "") {
			return
		}
		if v.Source != nil && v.Source.Rule != nil {
			ui.Row(c).Shrink(0).Children(func() {
				hint(c, "来源条件："+v.Source.Summary+"（匹配本地端口、协议、程序、地址与网卡；条件在返回前保留）")
			})
		}

		// 计算过滤结果。网卡筛选只切列，不删除未绑定到该网卡的端口行。
		var filtered []trafficPortGroup
		proto := v.Filters["proto"]
		family := v.Filters["family"]
		scope := v.Filters["scope"]
		for _, g := range ts.ports {
			if !v.matchesProcess(g.Process) {
				continue
			}
			if v.Source != nil && v.Source.Rule != nil && !trafficPortMatchesRule(g, *v.Source.Rule, ads) {
				continue
			}
			if proto == "TCP" && g.Protocol != fw.TCP || proto == "UDP" && g.Protocol != fw.UDP {
				continue
			}
			if family == "IPv4" && !g.HasV4 || family == "IPv6" && !g.HasV6 {
				continue
			}
			switch scope {
			case "仅本机访问":
				if !trafficGroupLoopbackOnly(g) {
					continue
				}
			case "全部地址":
				if !g.HasV4Any && !g.HasV6Any {
					continue
				}
			case "指定地址":
				hasSpecific := false
				for _, b := range g.Bindings {
					if !b.Wildcard && !b.Loopback {
						hasSpecific = true
					}
				}
				if !hasSpecific {
					continue
				}
			}
			ports := []string{strconv.Itoa(int(g.LocalPort))}
			pidMatch := g.Process.PID != 0 && strings.TrimSpace(v.Query) == strconv.FormatUint(uint64(g.Process.PID), 10)
			fields := []string{
				g.Process.App, g.Process.Name, g.Process.Path,
				strings.Join(g.Process.Services, " "), g.Protocol, g.AllAddrsText,
			}
			if !pidMatch && !fwMatches(v.Query, ports, fields...) {
				continue
			}
			filtered = append(filtered, g)
		}
		var visible []trafficPortGroup
		var latest map[string]trafficPortGroup
		var changedAdapters []fw.Adapter
		if hold := v.portHold; hold != nil {
			visible = hold.rows
			a.fwCounts(hold.shown, hold.total, hold.at)
			latest = make(map[string]trafficPortGroup, len(ts.ports))
			for _, row := range ts.ports {
				latest[row.Key] = row
			}
			for _, ad := range hold.adapters {
				if (nicGUID == "" || nicGUID == trafficNormGUID(ad.GUID)) && portAdapterChanged(ad, ads) {
					changedAdapters = append(changedAdapters, ad)
				}
			}
		} else {
			a.fwCounts(len(filtered), len(ts.ports), ts.portsAt)
			visible = fwGridPage(v, filtered, func(g trafficPortGroup) fwOrderKey { return a.fwPortOrder(v.Sort, g, ads) })
		}
		total := v.Total
		// 地址列展示实际监听，网卡列只展示该接口的证据。
		cols := max(1, len(shownNICs))
		actions, ports, bind := float32(166), float32(96), min(float32(195), cw*0.17)
		n := cols + 4
		if narrow {
			actions, ports, bind = 140, 0, 0
			n -= 2
		}
		space := fwGridWidth(cw, n) - ports - actions - bind
		program := space * 1.5 / (float32(cols) + 1.5)
		if narrow {
			program = space * 0.67
		}
		nic := (space - program) / float32(cols)
		fwGridHead(c, func() {
			if narrow {
				fwSortHeading(c, v, "port", "程序 / 端口", program, true)
			} else {
				fwSortHeading(c, v, "program", "程序", program, true)
				fwSortHeading(c, v, "port", "端口", ports, false)
				fwSortHeading(c, v, "binding", "本地地址", bind, false)
			}
			if len(shownNICs) == 0 {
				fwHeading(c, "本地状态", nic)
			}
			for _, ad := range shownNICs {
				label := strings.TrimPrefix(fwAdapterDisplayName(ad, ads), "VMware Network Adapter ")
				info := "入站策略"
				if problem := a.fw.portNetworkProblem(ad); problem != "" {
					info = problem
				} else if ad.Problem != "" || len(ad.Profiles) == 0 && a.fw.policy.HasListenerPolicy() {
					info, _ = a.fw.policy.ListenerNetworkStatus(ad)
				}
				fwSortHeading(c, v, "nic:"+trafficNormGUID(ad.GUID), label, nic, false, ad.Name+"\n"+info, strings.Join(ad.Addresses, "、"), ad.GUID)
			}
			fwHeading(c, "操作", actions)
		})
		switch {
		case total == 0 && ts.portsAt.IsZero() && ts.portsErr != "":
			toolEmpty(c, "network", "首次读取端口与绑定失败", "请在下方查看原因或重新读取")
		case total == 0:
			toolEmpty(c, "network", "当前没有监听端口或 UDP 绑定", "启动本地服务后刷新")
		case v.Shown == 0 && v.Source != nil && v.Source.Rule != nil && v.Query == "":
			ui.Column(c).Grow(1).Center().Gap(8).Children(func() {
				hint(c, "当前没有符合该规则条件的监听或绑定")
				ui.Row(c).Gap(8).Center().Children(func() {
					button(c, "返回来源", 106, a.fwBack)
					button(c, "清除筛选", 106, v.ClearFilters)
				})
			})
		case v.Shown == 0:
			a.fwNoMatch(c)
		default:
			fwGridScroll(c, v, "端口列表", visible, func(g trafficPortGroup) {
				live, seen := latest[g.Key]
				stale := ""
				if latest != nil && (!seen || !sameTrafficPort(g, live)) {
					stale = "原进程已结束或绑定已变化。"
				} else {
					for _, ad := range changedAdapters {
						if bound, _ := trafficGroupBoundOnAdapter(g, ad); nicGUID != "" || bound {
							stale = "原网卡已移除或地址已变化。"
							break
						}
					}
				}
				a.fwPortRow(c, g, shownNICs, nicGUID, program, ports, bind, nic, actions, narrow, ads, ts.portsMissing, visible, stale, cw-2*fwGridInset)
			})
		}
		// 窄窗口的多页操作区和已有操作通知需要独占页脚。
		if display.message != "" && (v.Notice != "" || (cw < 780 && v.pageCount(v.Shown) > 1 && display.reason != "")) {
			ui.Row(c).Height(rowH).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
				a.fwPortFeedback(c, display)
			})
			display = fwPortDisplay{}
		}
	})
	return display
}

// 固定正在阅读的页面和计数。后台照常采样，消失的进程不会被同端口的新实例替换。
type fwPortHold struct {
	rows         []trafficPortGroup
	shown, total int
	at           time.Time
	adapters     []fw.Adapter
	last         map[string]trafficNICVerdict
}

func (v *fwViewState) releasePortHold() {
	if v.portHold == nil {
		return
	}
	delete(v.Selected, v.Current)
	delete(v.Expanded, v.Current)
	v.Current = ""
	v.portHold = nil
}

func (v *fwViewState) togglePortDetail(key string, page []trafficPortGroup) {
	closeOnly := v.Expanded[key]
	v.releasePortHold()
	clear(v.Expanded)
	clear(v.Selected)
	if closeOnly {
		return
	}
	v.Current = key
	v.Selected[key], v.Expanded[key] = true, true
	rows := slices.Clone(page)
	for i := range rows {
		rows[i].Bindings = slices.Clone(rows[i].Bindings)
	}
	v.portHold = &fwPortHold{rows: rows, shown: v.Shown, total: v.Total, at: v.At}
}

func (a *App) fwPortOrder(key string, g trafficPortGroup, ads []fw.Adapter) fwOrderKey {
	switch key {
	case "program":
		return fwTextKey(firstNonEmptyUI(g.Process.App, g.Process.Name))
	case "port":
		return fwOrderKey{n: int64(g.LocalPort), text: g.Protocol}
	case "binding":
		if len(g.Bindings) == 1 {
			return fwAddrKey(g.Bindings[0].IP, 0)
		}
		return fwTextKey(trafficBindingSummary(g))
	}
	if guid, ok := strings.CutPrefix(key, "nic:"); ok {
		for _, ad := range ads {
			if trafficNormGUID(ad.GUID) == guid {
				nv := a.trafficNICCached(g, ad, ads, a.fw.traffic.portsMissing)
				label, _ := trafficNICLabel(g, nv)
				return fwTextKey(label)
			}
		}
	}
	return fwOrderKey{}
}

func clampF(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func trafficVisibleNICs(ads []fw.Adapter, nicGUID string, cw float32) ([]fw.Adapter, int) {
	if nicGUID != "" {
		for _, ad := range ads {
			if trafficNormGUID(ad.GUID) == nicGUID {
				return []fw.Adapter{ad}, 1
			}
		}
		return []fw.Adapter{{GUID: nicGUID, Name: "原网卡已变更或移除", Problem: "GUID 不在当前接口列表"}}, 1
	}
	maxCols := 4
	if cw < 750 {
		maxCols = 1
	} else if cw < 900 {
		maxCols = 2
	} else if cw < 1170 {
		maxCols = 3
	}
	if len(ads) <= maxCols {
		return ads, maxCols
	}
	return ads[:maxCols], maxCols
}

func (a *App) fwPortRow(c *ui.Context, g trafficPortGroup, shownNICs []fw.Adapter, nicGUID string, progW, portW, bindW, nicW, opW float32, narrow bool, ads []fw.Adapter, missing []string, page []trafficPortGroup, stale string, width float32) {
	v := a.fwView()
	expanded := v.Expanded[g.Key]
	configProblem := firstNonEmptyUI(stale, portIdentityProblem(g.Process))
	if configProblem == "" {
		switch {
		case a.fw.traffic.adaptersErr != "" || a.fw.traffic.portsErr != "" && len(missing) == 0:
			configProblem = "网卡或端口数据已过期，请重新读取。"
		case trafficGroupInMissing(g, missing):
			configProblem = "部分绑定读取失败，请重新读取。"
		case nicGUID != "" && (len(shownNICs) == 0 || !shownNICs[0].Up):
			configProblem = "原网卡已断开，请重新选择网卡。"
		}
	}
	var detail func()
	if expanded {
		detail = func() { a.fwPortExpanded(c, g, nicGUID, stale, configProblem, width) }
	}
	fwGridRow(c, "fw-port-"+g.Key, v.Selected[g.Key] || expanded, func() {
		p := g.Process
		title := firstNonEmptyUI(p.App, p.Name, fmt.Sprintf("PID %d", p.PID))
		tip := fmt.Sprintf("%s\n进程 ID：%d\n程序路径：%s\n绑定地址：%s", p.Name, p.PID, firstNonEmptyUI(p.Path, p.Problem), g.AllAddrsText)
		if configProblem != "" {
			tip += "\n" + configProblem
		}
		if narrow {
			inline := min(float32(114), progW*0.52)
			ui.Row(c).Width(progW).Shrink(0).Gap(5).AlignItems(ui.Center).Children(func() {
				nsTooltip(c, fwText(c, title, progW-inline-5, true).TextAlign(ui.Start), tip)
				nsTooltip(c, fwData(c, trafficPortStateLine(g), inline, false).TextColor(colLabel), g.AllAddrsText)
			})
		} else {
			nsTooltip(c, fwText(c, title, progW, true).TextAlign(ui.Start), tip)
			nsTooltip(c, ui.Row(c).Width(portW).Shrink(0).Center().Gap(6), trafficPortStateLine(g)).Children(func() {
				fwText(c, g.Protocol, 34, false)
				fwData(c, strconv.Itoa(int(g.LocalPort)), portW-40, true).TextAlign(ui.Start)
			})
			nsTooltip(c, fwData(c, trafficBindingSummary(g), bindW, false).TextColor(colLabel), g.AllAddrsText)
		}
		if len(shownNICs) == 0 {
			nsTooltip(c, fwText(c, boolOnOff(narrow, trafficBindingSummary(g), "无在线网卡"), nicW, false), g.AllAddrsText)
		}
		for _, ad := range shownNICs {
			var nv trafficNICVerdict
			if expanded && v.portHold != nil && stale != "" {
				nv = v.portHold.last[ad.GUID]
			}
			if len(nv.Fams) == 0 {
				nv = a.trafficNICCached(g, ad, ads, missing)
				if expanded && v.portHold != nil && v.portHold.last != nil {
					v.portHold.last[ad.GUID] = nv
				}
			}
			label, tone := trafficNICLabel(g, nv)
			if label == portPlaceholder {
				fwText(c, portPlaceholder, nicW, false).Shrink(0)
				continue
			}
			b := nsTooltip(c, ui.ButtonBase(c).Width(nicW).Shrink(0).MinHeight(rowH).Radius(ctrlRadius).Center().
				Label(g.Process.Name+" "+fwAdapterDisplayName(ad, ads)+" "+label), trafficNICTooltip(g, nv, ad)).
				OnClick(func() { a.openPortNICDetail(g, ad) }).Disabled(stale != "")
			if b.Hovered() || b.FocusVisible() {
				b.Background(colSurfaceHover)
			}
			b.Children(func() {
				if tone == trafficToneMuted || float32(len([]rune(label)))*hintSize+18 > nicW {
					ui.Text(c, label).FontSize(hintSize).TextColor(trafficToneFG(tone)).TextAlign(ui.Center).MaxWidth(nicW).Wrap()
					return
				}
				fg, bg, bd := trafficToneColors(tone)
				pill(c, label, fg, bg, bd).MaxWidth(nicW)
			})
		}
		fwActionRow(c, opW, 3, func(bw float32) {
			configColor := colAccent
			if configProblem != "" {
				configColor = colTextMuted
			}
			nsTooltip(c, fwAction(c, "配置", bw, configColor, func() { a.requestPortQuick(g, nicGUID) }).Disabled(configProblem != ""), firstNonEmptyUI(configProblem, "配置入站权限"))
			nsTooltip(c, fwAction(c, "规则", bw, colLabel, func() { a.openPortRelatedRules(g, nicGUID) }).Disabled(stale != ""), firstNonEmptyUI(stale, "查看相关入站规则"))
			label := "详情"
			if expanded {
				label = "收起"
			}
			fwAction(c, label, bw, colLabel, func() {
				v.togglePortDetail(g.Key, page)
				if hold := v.portHold; hold != nil {
					hold.adapters = slices.Clone(ads)
					for i := range hold.adapters {
						hold.adapters[i] = snapshotPortAdapter(hold.adapters[i])
					}
					hold.last = make(map[string]trafficNICVerdict, len(shownNICs))
					for _, ad := range shownNICs {
						hold.last[ad.GUID] = a.trafficNICCached(g, ad, ads, missing)
					}
				}
			})
		})
	}, detail)
}

func trafficPortStateLine(g trafficPortGroup) string {
	if g.Protocol == fw.UDP {
		return fmt.Sprintf("UDP %d 使用中", g.LocalPort)
	}
	return fmt.Sprintf("TCP %d 监听", g.LocalPort)
}

func trafficBindingSummary(g trafficPortGroup) string {
	switch {
	case trafficGroupLoopbackOnly(g):
		return "本机回环地址"
	case g.HasV4Any && g.HasV6Any:
		return "全部地址"
	case g.HasV4Any && !g.HasV6:
		return "全部 IPv4"
	case g.HasV6Any && !g.HasV4:
		return "全部 IPv6"
	case len(g.Bindings) == 1:
		return g.Bindings[0].Flow.LocalAddr
	default:
		return fmt.Sprintf("%d 个绑定地址", len(g.Bindings))
	}
}

func trafficMatchedAction(f trafficFamilyVerdict, action string) bool {
	for _, rel := range f.Verdict.Related {
		if rel.Category == fw.RelApplicable && rel.Rule.Action == action {
			return true
		}
	}
	return false
}

// 列表、排序、悬停、网卡详情和快捷配置共用同一套访问文案。
func trafficFamilyLabel(g trafficPortGroup, f trafficFamilyVerdict, profile string) (string, int) {
	if f.ReadFailed {
		return portUnknown, trafficToneWarn
	}
	if len(f.networks) > 1 && f.Status != fw.VerdictUnknown {
		return f.networks[0].label, f.networks[0].tone
	}
	switch f.Status {
	case fw.VerdictDefBlock:
		return portDefaultDeny, trafficToneNeutral
	case fw.VerdictAllow:
		if !trafficMatchedAction(f, fw.Allow) && f.DefaultInbound == fw.Allow {
			return portDefaultAllow, trafficToneOK
		}
		return portRuleAllow, trafficToneOK
	case fw.VerdictBlock:
		if !trafficMatchedAction(f, fw.Block) {
			return portAllBlocked, trafficToneDanger
		}
		return portRuleDeny, trafficToneDanger
	case "仅本机":
		return portLocalOnly, trafficToneInfo
	case fw.VerdictUnknown:
		if f.networkNote != "" || profile == "" && f.Bound && f.Verdict.Unknown {
			return portUnconfirmed, trafficToneMuted
		}
		if g.HasV6Any && !g.HasV4 && f.Family == fw.IPv4 {
			return "IPv4 访问权限不明", trafficToneWarn
		}
		return portUnknown, trafficToneWarn
	case "网卡待确认":
		return portUnconfirmed, trafficToneMuted
	case "未绑定", "不适用", "接口未连接":
		return portNotListening, trafficToneMuted
	case fw.VerdictProtOff:
		return portFirewallOff, trafficToneWarn
	case fw.VerdictOnlyIP:
		return portSpecificIP, trafficToneWarn
	case fw.VerdictMixed:
		if trafficMatchedAction(f, fw.Allow) {
			return portRestricted, trafficToneWarn
		}
		if f.DefaultInbound == fw.Block {
			return portConditionalAllow, trafficToneWarn
		}
		if f.DefaultInbound == fw.Allow {
			return portConditionalDeny, trafficToneWarn
		}
		return portUnconfirmed, trafficToneWarn
	}
	return f.Status, trafficStatusTone(f.Status)
}

func trafficNICLabel(g trafficPortGroup, nv trafficNICVerdict) (string, int) {
	// 每个绑定地址保留独立判据，同族不一致时提示查看详情，避免第一项覆盖其余地址。
	type summary struct {
		label                  string
		tone                   int
		first                  trafficFamilyVerdict
		failed, waiting, mixed bool
	}
	var v4, v6 summary
	for _, f := range nv.Fams {
		if f.Status == "不适用" {
			continue
		}
		family := &v4
		if f.Family == fw.IPv6 {
			family = &v6
		}
		label, tone := trafficFamilyLabel(g, f, nv.Profile)
		if family.label == "" {
			family.label, family.tone, family.first = label, tone, f
		} else if family.label != label || !samePortSources(family.first, f) {
			family.mixed = true
		}
		family.failed = family.failed || f.ReadFailed
		family.waiting = family.waiting || label == portPlaceholder
	}
	for _, family := range []*summary{&v4, &v6} {
		switch {
		case family.failed:
			family.label, family.tone = portUnknown, trafficToneWarn
		case family.waiting:
			family.label, family.tone = portPlaceholder, trafficToneMuted
		case family.mixed:
			family.label, family.tone = portRestricted, trafficToneWarn
		}
	}
	switch {
	case v4.label == "" && v6.label == "":
		return portUnknown, trafficToneWarn
	case v4.label == portSpecificIP && v6.label == portSpecificIP && !samePortSources(v4.first, v6.first):
		return portDifferentFamilies, trafficToneWarn
	case v6.label == "" || v4.label == v6.label || v6.first.Status == "未绑定" && v4.first.Bound:
		return v4.label, v4.tone
	case v4.label == "" || v4.first.Status == "未绑定" && v6.first.Bound:
		return v6.label, v6.tone
	case v4.failed:
		return fw.IPv4 + " " + portUnknown, trafficToneWarn
	case v6.failed:
		return fw.IPv6 + " " + portUnknown, trafficToneWarn
	case v4.waiting || v6.waiting:
		return portPlaceholder, trafficToneMuted
	case g.HasV6Any && !g.HasV4 && v4.first.Status == fw.VerdictUnknown:
		return "IPv6 " + v6.label, v6.tone
	}
	return portDifferentFamilies, trafficToneWarn
}

func trafficSocketNote(protocol string) string {
	if protocol == fw.UDP {
		return "程序正在使用这个 UDP 端口，尚未确认有设备在通信"
	}
	return "程序正在监听这个 TCP 端口，等待连接"
}

var trafficPortStatusMeanings = []struct {
	label, meaning string
	tone           int
}{
	{portRuleAllow, "匹配了允许规则。实际连通还取决于网络和程序。", trafficToneOK},
	{portRuleDeny, "匹配了阻止规则，优先于同时匹配的允许规则。", trafficToneDanger},
	{portDefaultAllow, "没有命中阻止规则，按网络默认设置允许访问。", trafficToneOK},
	{portDefaultDeny, "没有命中允许规则，按网络默认设置拒绝访问。", trafficToneNeutral},
	{portSpecificIP, "只允许符合规则的来源 IP 或网段访问。", trafficToneWarn},
	{portLocalOnly, "程序只监听本机回环地址，其他设备无法直接访问。", trafficToneInfo},
	{portNotListening, "程序没有绑定这张网卡上的可用地址。", trafficToneMuted},
	{portAllBlocked, "当前网络禁止全部外部入站连接，包括允许规则中的例外。", trafficToneDanger},
	{portFirewallOff, "当前网络没有开启 Windows 防火墙防护。", trafficToneWarn},
	{portUnconfirmed, "网卡归属不明，或不同网络的策略结果有差异。点击状态查看原因。", trafficToneMuted},
	{portUnknown, "读取失败。点击页面底部的「查看原因」了解详情。", trafficToneWarn},
	{portConditionalAllow, "默认禁止访问，符合允许规则的来源或连接可以访问。", trafficToneWarn},
	{portConditionalDeny, "默认允许访问，符合阻止规则的来源或连接会被拦截。", trafficToneWarn},
	{portRestricted, "允许规则另有限制，或同一网卡各地址的权限不同。", trafficToneWarn},
	{portDifferentFamilies, "IPv4 和 IPv6 的判定不同，点击状态可逐个查看。", trafficToneWarn},
}

func (a *App) fwPortStatusHelp() {
	a.fwPush(fwDialog{
		Title: "端口状态说明", Width: 600, Cancel: "关闭",
		Body: func(c *ui.Context) {
			fwCaption(c, "网卡列显示其他设备通过该网卡访问本机时，Windows 防火墙会如何处理。")
			fwPanel(c, func() {
				for _, row := range trafficPortStatusMeanings {
					ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
						ui.Text(c, row.label).Width(12 * hintSize).Shrink(0).FontSize(hintSize).FontWeight(weightMedium).TextColor(trafficToneFG(row.tone)).Wrap()
						ui.Text(c, row.meaning).FontSize(bodySize - 1).Grow(1).MinWidth(0).TextColor(colLabel).Wrap()
					})
				}
			})
			fwCaption(c, "点击网卡列中的状态，可查看每个地址的访问条件和适用规则。")
		},
	})
}

// 悬浮提示仅列最重要的判据，GUID、全部条件和长规则清单留在详情内。
func trafficNICTooltip(g trafficPortGroup, nv trafficNICVerdict, ad fw.Adapter) string {
	status, _ := trafficNICLabel(g, nv)
	title := fmt.Sprintf("%s %d    %s", g.Protocol, g.LocalPort, status)
	lines := []string{title, "网卡：" + ad.Name}
	shown := map[string]int{}
	omitted := 0
	for _, f := range nv.Fams {
		if f.Status == "不适用" {
			continue
		}
		if shown[f.Family] >= 3 {
			omitted++
			continue
		}
		shown[f.Family]++
		label, _ := trafficFamilyLabel(g, f, nv.Profile)
		line := f.Family + "：" + label
		if f.LocalIP != "" {
			line += "（" + f.LocalIP + "）"
		}
		lines = append(lines, line)
	}
	if omitted != 0 {
		lines = append(lines, fmt.Sprintf("另有 %d 个地址，详见完整依据", omitted))
	}
	reasons := map[string]bool{}
	add := func(s string) {
		if !reasons[s] && len(reasons) < 3 {
			lines = append(lines, s)
			reasons[s] = true
		}
	}
	for _, f := range nv.Fams {
		if f.ReadFailed {
			add("原因：" + f.Reason)
			continue
		}
		if f.networkNote != "" {
			add(f.networkNote)
			if f.Status == fw.VerdictUnknown {
				add(trafficSocketNote(g.Protocol))
			} else if f.Restrict != "" {
				add(f.Restrict)
			}
			continue
		}
		switch f.Status {
		case fw.VerdictAllow, fw.VerdictBlock:
			matched := false
			for _, rel := range f.Verdict.Related {
				if rel.Category == fw.RelApplicable && actionText(rel.Rule.Action) == f.Status {
					add("命中规则：" + firstNonEmptyUI(rel.Rule.Name, rel.Rule.ID.Name))
					matched = true
					break
				}
			}
			if !matched {
				add("依据：" + f.Reason)
			}
		case fw.VerdictDefBlock:
			add("没有匹配的放行规则，Windows 按网络默认设置拦截外部访问")
		case fw.VerdictOnlyIP:
			add("允许来源：" + strings.TrimPrefix(f.Restrict, "受限来源："))
			add("其他来源按默认设置拦截")
		case fw.VerdictMixed:
			if trafficMatchedAction(f, fw.Allow) {
				add("例外：另有阻止规则，命中时优先阻止")
			} else if f.DefaultInbound == fw.Block {
				add("例外：满足允许规则时可放行")
			} else if f.DefaultInbound == fw.Allow {
				add("例外：匹配阻止规则时会阻止")
			} else {
				add("依据：多个网络策略的结果不一致")
			}
			for _, rel := range f.Verdict.Related {
				if rel.Category != fw.RelPossible {
					continue
				}
				if fields, ok := strings.CutPrefix(rel.Reason, "缺少判断字段："); ok {
					fields, _, _ = strings.Cut(fields, "（动作")
					add("待核条件：" + fields)
					break
				}
			}
		case "仅本机":
			add("范围：只监听回环地址，外部设备无法连接")
		case "未绑定":
			add("原因：" + firstNonEmptyUI(f.Sub, f.Reason))
		case fw.VerdictUnknown:
			add("原因：" + firstNonEmptyUI(f.Sub, f.Reason))
		case "不适用":
		default:
			add("依据：" + firstNonEmptyUI(f.Sub, f.Reason))
		}
	}
	if status == portUnconfirmed && slices.ContainsFunc(nv.Fams, func(f trafficFamilyVerdict) bool { return len(f.networks) > 1 }) {
		return strings.Join(append(lines, "点击查看各网络的判定结果"), "\n")
	}
	return strings.Join(append(lines, "点击查看完整依据与关联规则"), "\n")
}

func (a *App) fwPortExpanded(c *ui.Context, g trafficPortGroup, nicGUID string, stale, configProblem string, width float32) {
	p := g.Process
	ui.Column(c).Padding(12, 14).Radius(ctrlRadius).Gap(12).Background(colSurfaceSubtle).Children(func() {
		process := func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				nsIcon(c, "monitor", 16, colAccent)
				ui.Text(c, firstNonEmptyUI(p.Name, p.App, "进程信息")).Grow(1).MinWidth(0).FontSize(bodySize).TextColor(colText).FontWeight(weightHeading).Wrap()
				trafficPill(c, fmt.Sprintf("PID %d", p.PID), trafficToneNeutral)
			})
			ui.Text(c, "启动时间："+trafficFullTime(p.Started)).FontFeatures("tnum").FontSize(hintSize).TextColor(colTextMuted).Wrap()
			ui.Text(c, firstNonEmptyUI(p.Path, p.Problem, "未读到完整路径")).FontSize(bodySize - 1).TextColor(colLabel).Wrap()
			if len(p.Services) > 0 {
				fwCaption(c, "服务："+strings.Join(p.Services, "、"))
			}
			if p.App == "" {
				fwCaption(c, "缺少应用归属显示名证据，优先按进程名展示（"+p.Name+"）")
			}
		}
		bindings := func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				nsIcon(c, "port", 16, colAccent)
				fwSectionTitle(c, fmt.Sprintf("%s %d（%d 个绑定地址）", g.Protocol, g.LocalPort, len(g.Bindings)))
			})
			for _, b := range g.Bindings {
				ui.Text(c, trafficBindingDetailLine(b)).FontFeatures("tnum").FontSize(bodySize - 1).TextColor(colLabel).Wrap()
			}
		}
		if width >= 690 {
			ui.Row(c).Gap(20).AlignItems(ui.Start).Children(func() {
				ui.Column(c).Width((width - 54) * 0.48).Gap(6).Children(process)
				ui.Column(c).Grow(1).MinWidth(0).PaddingStart(16).BorderWidth(0, 0, 0, 1).BorderColor(colBorder).Gap(6).Children(bindings)
			})
		} else {
			process()
			bindings()
		}
		if configProblem != "" {
			note(c, configProblem)
		}
		ui.Row(c).Gap(10).Wrap().AlignItems(ui.Center).Padding(9, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(colBorderSoft).Children(func() {
			fwCaption(c, "收起详情后更新列表")
			ui.Spacer(c).Grow(1)
			bw := fwButtonWidth("查看关联规则", "配置入站权限")
			button(c, "查看关联规则", bw, func() { a.openPortRelatedRules(g, nicGUID) }).Label("查看关联规则").Shrink(0).Disabled(stale != "")
			primaryButton(c, "配置入站权限", bw, func() { a.requestPortQuick(g, nicGUID) }).Label("配置入站权限").Shrink(0).Disabled(configProblem != "")
		})
	})
}

func trafficBindingDetailLine(b trafficPortBinding) string {
	scope := "非回环"
	if b.Loopback {
		scope = "本机回环（仅本机可达）"
	} else if b.Wildcard {
		scope = "通配监听全部接口地址"
	}
	raw := b.Flow.LocalAddr
	if i := strings.Index(raw, "%"); i >= 0 {
		scope += "，接口作用域索引 " + raw[i+1:]
	}
	st := "TCP 监听"
	if b.Flow.Protocol == fw.UDP {
		st = "UDP 端口使用中（无固定对端）"
	}
	return fmt.Sprintf("%s    %s    %s    %s", b.Family, raw, scope, st)
}

func (a *App) openPortRelatedRules(g trafficPortGroup, nicGUID string) {
	summary := fmt.Sprintf("%s %d", g.Protocol, g.LocalPort)
	flows := portRuleFlows(g, nicGUID)
	a.fwCloseAll()
	a.fwRelatedRules(flows, summary)
}

const portQuickProgress = "正在复核进程启动时间、映像路径与套接字绑定…"

func (a *App) cancelPortQuickCheck() {
	ts := &a.fw.traffic
	if ts.quickCheckStop == nil {
		return
	}
	ts.quickCheckStop()
	ts.quickCheckStop = nil
	ts.quickCheckSeq++
	if v := a.fw.view; v != nil && v.Notice == portQuickProgress {
		v.Notice = ""
	}
}

func (a *App) requestPortQuick(g trafficPortGroup, nicGUID string) {
	p := g.Process
	if portIdentityProblem(p) != "" {
		reason := firstNonEmptyUI(p.Problem, "缺少可核实的完整路径或启动时间")
		a.fwDetails("进程身份未核实，已阻止程序级配置",
			fmt.Sprintf("原因：%s\nPID：%d\n路径：%s\n\n配置仅限已核实的程序，不会改为「所有程序」。请刷新后重试。", reason, p.PID, p.Path))
		return
	}
	for _, fam := range []string{fw.IPv4, fw.IPv6} {
		if (fam == fw.IPv4 && !g.HasV4) || (fam == fw.IPv6 && !g.HasV6) {
			continue
		}
		if label := trafficFamilyMissingText(a.fw.traffic.portsMissing, g.Protocol, fam); label != "" {
			a.fwDetails("数据不完整，暂停依赖写入", "当前 "+label+" 读取失败。为避免在缺失监听范围上误判并覆盖外部访问边界，已暂停该配置入口。请先重试采集。")
			return
		}
	}
	origins := a.quickOriginsForGroup(g, nicGUID)
	if len(origins) == 0 {
		a.fwDetails("未找到可复核的绑定端点", "该端口组当前没有可复核的套接字绑定，请刷新后重试。")
		return
	}
	s := &a.fw
	viewCtx := s.viewCtx
	if viewCtx == nil || viewCtx.Err() != nil {
		viewCtx = s.ctx
	}
	if viewCtx == nil || viewCtx.Err() != nil {
		a.fwDetails("请稍后重试", "防火墙工作区尚未完成初始化。")
		return
	}
	ts := &s.traffic
	if problem := ts.portSampleProblem(g); problem != "" {
		a.fwDetails("原实例操作已失效", problem)
		return
	}
	a.cancelPortQuickCheck()
	ts.quickCheckSeq++
	seq := ts.quickCheckSeq
	view, top := a.fwView(), a.fwTop()
	filterGUID, family := view.Filters["nicGUID"], view.Filters["family"]
	cctx, cancel := context.WithTimeout(viewCtx, 6*time.Second)
	ts.quickCheckStop = cancel
	if top == nil {
		a.fwNotice(portQuickProgress)
	} else {
		// 网卡详情已在正文显示复核进度，不将正常等待写入错误栏。
		a.invalidateWindows("main")
	}
	go func() {
		defer cancel()
		var recheckErr error
		for _, f := range origins {
			if err := fw.RecheckFlow(cctx, f); err != nil {
				recheckErr = err
				break
			}
		}
		if recheckErr == nil {
			recheckErr = cctx.Err()
		}
		a.postAffectingIf([]string{"main"}, func() bool {
			if seq != ts.quickCheckSeq {
				return false
			}
			a.cancelPortQuickCheck()
			if viewCtx.Err() != nil || (s.viewCtx != nil && viewCtx != s.viewCtx) ||
				s.tab != fwPorts || s.view != view || s.writing || a.fwTop() != top ||
				filterGUID != view.Filters["nicGUID"] || family != view.Filters["family"] {
				return true
			}
			if recheckErr != nil {
				a.fwDetails("原实例操作已失效", "进程或绑定复核失败："+recheckErr.Error()+"。请刷新后重试。")
				return true
			}
			if problem := ts.portSampleProblem(g); problem != "" {
				a.fwDetails("原实例操作已失效", problem)
				return true
			}
			req := fw.Request{
				Title:         quickRequestTitle(origins[0]),
				Kind:          fw.Change,
				Origin:        origins,
				PolicyVersion: s.policy.Version,
				TagVersion:    s.tags.Version,
			}
			a.fwOpenQuick(req)
			return true
		})
	}()
}

// 快捷配置保存每个实际绑定和作用域，避免仅核对同族的第一个地址。
func (a *App) quickOriginsForGroup(g trafficPortGroup, nicGUID string) []fw.Flow {
	var out []fw.Flow
	var selected fw.Adapter
	family := ""
	if a.fw.view != nil && a.fw.tab == fwPorts {
		family = a.fw.view.Filters["family"]
	}
	if nicGUID != "" {
		var ok bool
		selected, ok = trafficAdapterByGUID(a.fwConnectedAdapters(), nicGUID)
		if !ok {
			return nil
		}
	}
	for _, b := range g.Bindings {
		if (family == fw.IPv4 || family == fw.IPv6) && b.Family != family {
			continue
		}
		f := b.Flow
		f.Direction, f.Family = fw.Inbound, b.Family
		if nicGUID != "" && !b.Loopback {
			if !slices.ContainsFunc(trafficUsableIPs(selected, b.Family), func(ip netip.Addr) bool {
				return trafficBindingCovers(f, selected, ip)
			}) {
				continue
			}
			f.InterfaceGUID = selected.GUID
			f.InterfaceInferred = false
		}
		out = append(out, f)
	}
	return out
}

func (a *App) openPortNICDetail(g trafficPortGroup, ad fw.Adapter) {
	s := &a.fw
	g.Bindings = slices.Clone(g.Bindings)
	nicGUID := trafficNormGUID(ad.GUID)
	ads := a.fwConnectedAdapters()
	nv := a.trafficNICCached(g, ad, ads, s.traffic.portsMissing)
	profiles := slices.Clone(s.policy.Profiles)
	ad = snapshotPortAdapter(ad)
	stale, configProblem := "", ""
	var evidence bool
	dlg := fwDialog{Title: fmt.Sprintf("%s %d（%s）", g.Protocol, g.LocalPort, fwAdapterDisplayName(ad, ads)), Width: 620, Cancel: "关闭"}
	dlg.OnClose = a.cancelPortQuickCheck
	var dialog *fwDialog
	dlg.Body = func(c *ui.Context) {
		ads := a.fwConnectedAdapters()
		stale = s.traffic.portSampleProblem(g)
		if stale == "" && portAdapterChanged(ad, ads) {
			stale = "原网卡已移除或地址已变化。"
		}
		if stale == "" {
			current, _ := trafficAdapterByGUID(ads, nicGUID)
			ad = snapshotPortAdapter(current)
			nv = a.trafficNICCached(g, ad, ads, s.traffic.portsMissing)
			profiles = slices.Clone(s.policy.Profiles)
		}
		configProblem = firstNonEmptyUI(stale, portIdentityProblem(g.Process))
		if configProblem == "" {
			if bound, _ := trafficGroupBoundOnAdapter(g, ad); !bound {
				configProblem = "此网卡未监听外部地址。"
			}
		}
		dialog.Error = configProblem
		if stale != "" {
			dialog.Error = stale + "保留最后一次读取的详情。"
		}
		detailFams, profileNote := nv.Fams, nv.Profile
		label, tone := trafficNICLabel(g, nv)
		fwSummary(c, "port", label, firstNonEmptyUI(g.Process.Name, g.Process.App), tone)
		if s.traffic.quickCheckStop != nil {
			fwCaption(c, portQuickProgress)
		}
		hasNetworkNote := slices.ContainsFunc(detailFams, func(f trafficFamilyVerdict) bool { return f.networkNote != "" })
		if !hasNetworkNote {
			switch label {
			case portDefaultDeny:
				fwCaption(c, "没有匹配的允许规则，Windows 按这张网卡的默认设置拒绝外部访问。")
			case portDefaultAllow:
				fwCaption(c, "没有匹配的阻止规则，Windows 按这张网卡的默认设置允许外部访问。")
			case portRuleAllow:
				fwCaption(c, "匹配了允许规则。能否连通还取决于网络和程序。")
			case portRuleDeny:
				fwCaption(c, "匹配了阻止规则。即使同时匹配允许规则，也优先拦截。")
			case portLocalOnly:
				fwCaption(c, "程序只监听本机回环地址。要让其他设备访问，请先调整程序的监听地址。")
			case portSpecificIP:
				fwCaption(c, "仅允许下方列出的来源 IP 或网段访问，其他来源按默认设置拦截。")
			}
		} else if label == portUnconfirmed {
			fwCaption(c, trafficSocketNote(g.Protocol)+"。")
		}
		fwPanel(c, func() {
			trafficKV(c, "监听地址", g.AllAddrsText)
			if len(detailFams) <= 2 {
				trafficKV(c, "网卡地址", firstNonEmptyUI(strings.Join(ad.Addresses, "、"), "无可用地址"))
			}
			if !hasNetworkNote && label != portUnknown && label != portPlaceholder {
				for _, prof := range profiles {
					if trafficContainsFold(ad.Profiles, prof.Name) {
						trafficKV(c, fwRuleProfileShort(prof.Name)+"网络", "防护"+boolOnOff(prof.Enabled, "开启", "关闭")+"，默认入站"+defaultActionText(prof.DefaultInbound)+"，"+boolOnOff(prof.MergeLocal, "合并本地规则", "忽略本地规则"))
					}
				}
			}
			for _, fv := range detailFams {
				if fv.Status == "不适用" {
					continue
				}
				result, _ := trafficFamilyLabel(g, fv, profileNote)
				if fv.LocalIP != "" {
					result += "（" + fv.LocalIP + "）"
				}
				trafficKV(c, fv.Family, result)
				if fv.networkNote != "" {
					fwCaption(c, fv.networkNote)
					if fv.Status == fw.VerdictUnknown {
						portNetworkRows(c, fv.networks, evidence)
					}
				} else if fv.ReadFailed || fv.Status == fw.VerdictMixed || fv.Status == "网卡待确认" || fv.Status == fw.VerdictUnknown {
					fwCaption(c, fv.Reason)
				}
				if fv.Restrict != "" {
					fwCaption(c, fv.Restrict)
				}
			}
		})
		fwMoreButton(c, "判定依据", &evidence)
		if !evidence {
			return
		}
		fwPanel(c, func() {
			trafficKV(c, "网卡标识", ad.GUID)
			if len(detailFams) > 2 {
				trafficKV(c, "网卡地址", strings.Join(ad.Addresses, "、"))
			}
			trafficKV(c, "接口状态", boolOnOff(ad.Up, "已连接", "断开或停用")+"  "+ad.Kind)
			for _, fv := range detailFams {
				if len(fv.networks) > 0 {
					if fv.Status != fw.VerdictUnknown {
						trafficKV(c, "策略对照", firstNonEmptyUI(fv.LocalIP, fv.Family))
						portNetworkRows(c, fv.networks, true)
					}
					continue
				}
				if fv.Reason != "" {
					trafficKV(c, firstNonEmptyUI(fv.LocalIP, fv.Family), fv.Reason)
				}
				if len(fv.sources) > 2 {
					fwCaption(c, portSourceSummary(fv.sources, len(fv.sources)))
				}
			}
		})
		fwSectionTitle(c, "关联规则")
		shownRelated := 0
		totalRelated := 0
		seenRule := make(map[string]bool)
		for _, fv := range detailFams {
			for _, rel := range fv.Verdict.Related {
				rk := rel.Rule.Key()
				if seenRule[rk] {
					continue
				}
				seenRule[rk] = true
				totalRelated++
				if shownRelated >= 30 {
					continue
				}
				shownRelated++
				ui.Column(c).Gap(2).PaddingY(4).BorderWidth(0, 0, 1, 0).BorderColor(colBorderSoft).Children(func() {
					ui.Text(c, fmt.Sprintf("%s（%s）", firstNonEmptyUI(rel.Rule.Name, rel.Rule.ID.Name), rel.Category)).FontSize(bodySize - 1).FontWeight(weightMedium).Wrap()
					reason := firstNonEmptyUI(rel.Reason, "按当前条件匹配")
					ui.Text(c, reason+"    动作 "+actionText(rel.Rule.Action)+"    来源 "+condOrAnyText(rel.Rule.RemoteAddr)+"    接口 "+interfacesSummary(rel.Rule.Interfaces)).FontSize(hintSize).TextColor(colTextMuted).Wrap()
				})
			}
		}
		if totalRelated == 0 && hasNetworkNote {
			fwCaption(c, "点击「关联规则」查看与此端口相关的规则。")
		} else if totalRelated == 0 {
			fwCaption(c, "本次未找到可关联的规则。")
		} else if totalRelated > shownRelated {
			hint(c, fmt.Sprintf("另有 %d 条关联规则未在弹窗内展开，可点「关联规则」查看完整列表。", totalRelated-shownRelated))
		}
	}
	dlg.Actions = func(c *ui.Context) {
		bw := fwButtonWidth("关联规则", "配置")
		button(c, "关联规则", bw, func() {
			a.openPortRelatedRules(g, nicGUID)
		}).Label("网卡详情关联规则").Disabled(stale != "")
		nsTooltip(c, button(c, "配置", bw, func() {
			a.requestPortQuick(g, nicGUID)
		}).Label("网卡详情配置").Disabled(configProblem != "" || s.traffic.quickCheckStop != nil), firstNonEmptyUI(configProblem, "配置入站权限"))
	}
	dialog = a.fwPush(dlg)
}

func actionText(a string) string {
	switch a {
	case fw.Allow:
		return "允许"
	case fw.Block:
		return "阻止"
	default:
		return "未知"
	}
}

func defaultActionText(a string) string {
	if a == "" {
		return "未知"
	}
	return actionText(a)
}

func condOrAnyText(s string) string {
	if strings.TrimSpace(s) == "" {
		return "未读到"
	}
	if s == fw.Any {
		return "任意"
	}
	return s
}

func interfacesSummary(list []string) string {
	if len(list) == 0 {
		return "未读到"
	}
	if trafficContainsFold(list, fw.Any) {
		return "全部"
	}
	return fmt.Sprintf("%d 个指定接口", len(list))
}

func trafficToneFG(tone int) (c ui.Color) {
	fg, _, _ := trafficToneColors(tone)
	return fg
}

func quickRequestTitle(f fw.Flow) string {
	app := firstNonEmptyUI(f.Process.App, f.Process.Name)
	if app == "" {
		app = "端口"
	}
	return fmt.Sprintf("%s / %s %d", app, f.Protocol, f.LocalPort)
}
