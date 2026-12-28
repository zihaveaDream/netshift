package ui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

// 列表、流向图和最近变化使用同一组条件。纯数字只匹配完整端口或 PID。
func (v *fwViewState) matchesConnection(r *trafficConnRow) bool {
	state := v.Filters["state"]
	if r.Released && v.Filters["released"] != "yes" && state != "等待回收" {
		return false
	}
	f := &r.Flow
	if !v.matchesProcess(f.Process) {
		return false
	}
	if dir := v.Filters["dir"]; dir != "" && dir != "全部方向" && dir != trafficDirLabel(f.Direction) {
		return false
	}
	if proto := v.Filters["proto"]; (proto == fw.TCP || proto == fw.UDP) && proto != f.Protocol {
		return false
	}
	if nic := trafficNormGUID(v.Filters["nicGUID"]); nic != "" && trafficNormGUID(r.NICGUID) != nic {
		return false
	}
	if family := v.Filters["family"]; family == fw.IPv4 || family == fw.IPv6 {
		fam := f.Family
		if fam == "" {
			fam = trafficIPFamilyOf(f.LocalAddr)
		}
		if family != fam {
			return false
		}
	}
	if state != "" && state != "全部状态" {
		if state == "UDP 通信观测" {
			if !r.IsUDP {
				return false
			}
		} else if r.IsUDP || !strings.Contains(r.StateText, state) {
			return false
		}
	}
	if v.Query == "" {
		return true
	}
	pid := strconv.FormatUint(uint64(f.Process.PID), 10)
	ports := []string{strconv.Itoa(int(f.LocalPort)), strconv.Itoa(int(f.RemotePort))}
	return f.Process.PID > 0 && strings.TrimSpace(v.Query) == pid ||
		fwMatches(v.Query, ports, f.Process.App, f.Process.Name, f.Process.Path, pid, f.LocalAddr, f.RemoteAddr, trafficDirLabel(f.Direction))
}

// 快照在 UI 线程整批替换；两种视图只保存行引用，不在每次绘制时复制完整进程信息。
func (v *fwViewState) filteredConnections(rows []trafficConnRow) []*trafficConnRow {
	filtered := make([]*trafficConnRow, 0, len(rows))
	for i := range rows {
		if v.matchesConnection(&rows[i]) {
			filtered = append(filtered, &rows[i])
		}
	}
	return filtered
}

func (a *App) fwConnectionsPage(c *ui.Context, w, h float32) {
	v := a.fwView()
	ts := &a.fw.traffic
	cw := w
	released := 0
	for _, r := range ts.conns {
		if r.Released {
			released++
		}
	}

	ui.Column(c).Fill().Gap(8).Children(func() {
		ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
			ui.Segmented(c, &v.flow.mode, "流向图", "列表").Label("连接视图").Shrink(0)
			a.fwSearch(c, "搜索程序、端口或 IP", min(250, max(150, cw-810)))
			fwProcessSelect(c, v)
			trafficOptionSelect(c, v, "dir", "全部方向", []string{"全部方向", "入站", "出站", "未知"}, 100)
			nsTooltip(c, nsAction(c, "refresh", "刷新", func() { a.refreshTrafficConns(a.fw.viewCtx) }).Disabled(ts.paused), "立即重新采样当前连接")
			if ts.paused {
				fwAction(c, "继续显示", 90, colAccent, func() {
					ts.paused = false
					ts.pausedAt = time.Time{}
					ts.connsSerial++
					if a.fw.viewCtx != nil {
						a.refreshTrafficConns(a.fw.viewCtx)
					}
				}).Height(rowH - 2)
			} else {
				fwAction(c, "暂停显示", 90, colAccent, func() {
					ts.paused = true
					ts.pausedAt = time.Now()
					ts.connsSerial++ // 使尚未返回的采样结果作废
					ts.connsLoadCtx = nil
					ts.connsAgain = false
					ts.connsLoading = false
				}).Height(rowH - 2)
			}
			moreLabel := "更多筛选"
			if v.More {
				moreLabel = "收起筛选"
			}
			fwAction(c, moreLabel, 88, colLabel, func() { v.More = !v.More })
			if released > 0 || v.Filters["released"] == "yes" {
				include := v.Filters["released"] == "yes"
				if nsTooltip(c, ui.Checkbox(c, &include, fmt.Sprintf("显示回收中（%d）", released)).FontSize(hintSize), "已结束的 TCP 连接由系统暂存，进程信息可能已释放").Changed() {
					if include {
						v.Filters["released"] = "yes"
					} else {
						delete(v.Filters, "released")
					}
					v.ResetScroll()
				}
			}
		})

		if v.More {
			ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
				trafficOptionSelect(c, v, "proto", "全部协议", []string{"全部协议", "TCP", "UDP"}, 96)
				trafficNICSelect(c, v, a.fwConnectedAdapters(), min(180, max(130, cw*0.21)))
				trafficOptionSelect(c, v, "family", "全部地址族", []string{"全部地址族", "IPv4", "IPv6"}, 104)
				trafficOptionSelect(c, v, "state", "全部状态", []string{"全部状态", "已建立", "连接中", "正在握手", "关闭中", "关闭等待", "等待回收", "UDP 通信观测"}, 146)
				fwAction(c, "清除筛选", 76, colLabel, v.ClearFilters)
			})
		}

		if ts.paused || ts.connsErr != "" && !ts.connsAt.IsZero() {
			ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
				if ts.paused {
					trafficPill(c, "已暂停", trafficToneWarn)
					nsTooltip(c, fwData(c, trafficShortTime(ts.pausedAt), 72, false), "暂停时间："+trafficFullTime(ts.pausedAt)+"\n继续显示后重新采样")
				}
				if ts.connsErr != "" && !ts.connsAt.IsZero() {
					msg := "显示数据已过期（最后成功 " + trafficShortTime(ts.connsAt) + "）"
					if len(ts.connsMissing) > 0 {
						msg = "部分来源缺失（" + trafficShortTime(ts.connsAt) + "）"
					}
					ui.Text(c, msg).FontSize(hintSize).FontFeatures("tnum").TextColor(colWarn).Wrap().Grow(1).MinWidth(0)
					fwAction(c, "查看原因", 76, colAccent, func() {
						a.fwDetails("连接表读取失败", strings.Join(ts.connsMissing, "、")+"\n"+ts.connsErr)
					})
				}
			})
		}

		filtered := v.filteredConnections(ts.conns)
		v.syncFlowFilter(filtered)
		total := len(ts.conns)
		a.fwCounts(len(filtered), total, ts.connsAt)

		switch {
		case total == 0 && ts.connsAt.IsZero() && ts.connsErr != "":
			ui.Column(c).Grow(1).Center().Gap(8).Children(func() {
				ui.Text(c, "连接表读取失败").FontSize(bodySize).TextColor(colDanger)
				ui.Text(c, ts.connsErr).FontSize(hintSize).TextColor(colLabel).Wrap()
				button(c, "重试（保留当前筛选）", 184, a.fwRefresh)
			})
		case total == 0 && ts.connsAt.IsZero():
			toolEmpty(c, "network", "正在读取实时连接…", "")
		case v.flow.mode == connFlowMode && v.flow.selected != (connProcessID{}) && v.flow.lastName != "" && len(filtered) == 0:
			a.fwConnectionFlow(c, w, h, filtered)
		case total == 0 || (released == total && v.Filters["released"] != "yes" && v.Filters["state"] != "等待回收"):
			toolEmpty(c, "network", "暂无活动连接", "此处显示当前 TCP 会话和最近 30 秒内的 UDP 通信观测")
		case len(filtered) == 0:
			a.fwNoMatch(c)
		case v.flow.mode == connFlowMode:
			a.fwConnectionFlow(c, w, h, filtered)
		default:
			a.fwConnectionList(c, cw, filtered)
		}
	})
}

func (a *App) fwConnectionList(c *ui.Context, cw float32, filtered []*trafficConnRow) {
	v := a.fwView()
	opW, dirW, statusW, localW := float32(120), float32(72), float32(164), float32(112)
	if cw < 750 {
		opW, dirW, statusW, localW = 90, 54, 98, 88
	} else if cw < 910 {
		statusW = 112
	}
	free := fwGridWidth(cw, 6) - dirW - opW - statusW - localW
	progW := free * 0.44
	remoteW := free - progW
	visible := fwGridPage(v, filtered, func(r *trafficConnRow) fwOrderKey {
		f := r.Flow
		switch v.Sort {
		case "program":
			return fwTextKey(firstNonEmptyUI(f.Process.Name, f.Process.App))
		case "port":
			return fwOrderKey{n: int64(f.LocalPort), text: f.Protocol}
		case "direction":
			return fwTextKey(trafficDirLabel(f.Direction))
		case "remote":
			return fwAddrKey(f.RemoteAddr, f.RemotePort)
		default:
			return fwTextKey(r.StateText)
		}
	})
	fwGridHead(c, func() {
		fwSortHeading(c, v, "program", "进程", progW, true)
		fwSortHeading(c, v, "port", "本地端口", localW, false)
		fwSortHeading(c, v, "direction", "方向", dirW, false)
		fwSortHeading(c, v, "remote", "远端地址", remoteW, false)
		fwSortHeading(c, v, "state", "状态", statusW, false)
		fwHeading(c, "操作", opW)
	})
	fwGridScroll(c, v, "实时连接列表", visible, func(r *trafficConnRow) {
		a.fwConnRow(c, *r, progW, localW, dirW, remoteW, statusW, opW)
	})
}

func (a *App) fwConnRow(c *ui.Context, r trafficConnRow, progW, localW, dirW, remoteW, statusW, opW float32) {
	v := a.fwView()
	f := r.Flow
	expanded := v.Expanded[r.Key]
	name := firstNonEmptyUI(f.Process.Name, f.Process.App, fmt.Sprintf("PID %d", f.Process.PID))
	if r.Released && f.Process.PID == 0 {
		name = "进程已释放"
	}
	tone := trafficToneMuted
	if f.Direction == fw.Inbound {
		tone = trafficToneInfo
	} else if f.Direction == fw.Outbound {
		tone = trafficToneOK
	}
	var detail func()
	if expanded {
		detail = func() {
			ui.Column(c).Padding(10, 12).Gap(unit).Radius(ctrlRadius).Background(colSurface).Children(func() {
				trafficKV(c, "连接发起方", connInitiatorText(f.Direction))
				trafficKV(c, "证据来源", firstNonEmptyUI(r.DirEvidence, f.Evidence, "仅有连接快照，发起方未确认"))
				trafficKV(c, "采样 / 观测时间", trafficFullTime(firstTimeOr(r.ObservedAt, f.At)))
				trafficKV(c, "源 / 目的视角", a.connSrcDstText(f))
			})
		}
	}
	fwGridRow(c, "fw-conn-"+r.Key, expanded || v.Selected[r.Key], func() {
		nsTooltip(c, ui.Row(c).Width(progW).Shrink(0).AlignItems(ui.Center).Gap(6), name+"\n进程 ID："+trafficPID(f.Process.PID)+"\n程序路径："+firstNonEmptyUI(f.Process.Path, f.Process.Problem, "未读到路径")).Children(func() {
			connProgramIcon(c, a.fw.traffic.icons.lookup(f.Process), 18, "monitor", colTextMuted)
			fwText(c, name, max(0, progW-24), true).TextAlign(ui.Start)
		})
		nsTooltip(c, fwData(c, firstNonEmptyUI(f.Protocol, "未知")+" "+trafficPortText(f.LocalPort), localW, false).TextColor(colLabel), fw.FormatTrafficEndpoint(f.LocalAddr, f.LocalPort))
		b := nsTooltip(c, ui.ButtonBase(c).Width(dirW).Shrink(0).MinHeight(rowH).Center().Radius(ctrlRadius).
			Label("方向："+trafficDirLabel(f.Direction)), "连接方向："+trafficDirLabel(f.Direction)+"\n依据："+firstNonEmptyUI(r.DirEvidence, f.Evidence, "没有握手记录")+"\n点击展开连接信息").
			OnClick(func() { v.Current = r.Key; v.Expanded[r.Key] = !expanded })
		if b.Hovered() || b.FocusVisible() {
			b.Background(colSurfaceHover)
		}
		b.Children(func() { trafficPill(c, trafficDirLabel(f.Direction), tone) })
		remote := fw.FormatTrafficEndpoint(f.RemoteAddr, f.RemotePort)
		adapter := firstNonEmptyUI(r.NICName, "未匹配网卡")
		if r.NICByAddr {
			adapter += "（按地址推断）"
		}
		nsTooltip(c, fwData(c, remote, remoteW, true), remote+"\n网卡："+adapter)
		state := firstNonEmptyUI(r.StateText, "状态未提供")
		short, _, _ := strings.Cut(state, "（")
		if r.IsUDP {
			// 时间是次要信息。窄窗仅在提示和详情给出完整时间，保留一行状态全称。
			observed := firstTimeOr(r.ObservedAt, f.At)
			short = "UDP 通信观测"
			state = short + "\n观测时间：" + trafficFullTime(observed)
			if statusW >= 164 && !observed.IsZero() {
				short += " " + trafficShortTime(observed)
			}
		}
		nsTooltip(c, ui.Text(c, short).Width(statusW).Shrink(0).FontSize(bodySize-1).FontFeatures("tnum").
			SingleLine().TextAlign(ui.Center).TextColor(colLabel), state)
		fwActionRow(c, opW, 2, func(bw float32) {
			nsTooltip(c, fwAction(c, "规则", bw, colAccent, func() { a.openConnRelatedRules(r) }).Disabled(r.Released), boolOnOff(r.Released, "连接已结束，仅可查看最后样本", "查看关联规则"))
			nsTooltip(c, fwAction(c, "详情", bw, colLabel, func() { a.openConnDetail(r) }), "查看连接证据和操作")
		})
	}, detail)
}

func trafficPortText(port uint16) string {
	if port == 0 {
		return "未知"
	}
	return strconv.Itoa(int(port))
}

func firstTimeOr(vals ...time.Time) time.Time {
	for _, t := range vals {
		if !t.IsZero() {
			return t
		}
	}
	return time.Time{}
}

func (a *App) connSrcDstText(f fw.Flow) string {
	if f.Direction == fw.Inbound {
		return "源（对端）：" + fw.FormatTrafficEndpoint(f.RemoteAddr, f.RemotePort) + "  →  目的（本机）：" + fw.FormatTrafficEndpoint(f.LocalAddr, f.LocalPort)
	}
	if f.Direction == fw.Outbound {
		return "源（本机）：" + fw.FormatTrafficEndpoint(f.LocalAddr, f.LocalPort) + "  →  目的（对端）：" + fw.FormatTrafficEndpoint(f.RemoteAddr, f.RemotePort)
	}
	return "方向未知，不排列本地/远端顺序；套接字记录本地 " + fw.FormatTrafficEndpoint(f.LocalAddr, f.LocalPort) + "，对端 " + fw.FormatTrafficEndpoint(f.RemoteAddr, f.RemotePort)
}

func (a *App) openConnDetail(r trafficConnRow) {
	st := &trafficConnDetailState{
		key: r.Key, flow: r.Flow, stateText: r.StateText, ended: r.Released, endedAt: r.Flow.At,
		dirEvidence: r.DirEvidence, nicName: r.NICName, nicByAddr: r.NICByAddr || r.Flow.InterfaceInferred, observedAt: r.ObservedAt,
	}
	ts := &a.fw.traffic
	if ts.connDetails == nil {
		ts.connDetails = make(map[*trafficConnDetailState]bool)
	}
	ts.connDetails[st] = true
	configIssue := func() string {
		switch {
		case st.ended:
			return "连接已结束"
		case !st.flow.Process.Identified() || st.flow.Process.Problem != "":
			return "进程身份未核实，请重新读取后配置。"
		case ts.adaptersErr != "" || ts.connsErr != "":
			return "连接或网卡读取不完整，请重新读取后配置。"
		case st.flow.LocalAddr == "" || st.flow.RemoteAddr == "" || st.flow.LocalPort == 0 || st.flow.RemotePort == 0 ||
			(st.flow.Protocol != fw.TCP && st.flow.Protocol != fw.UDP):
			return "连接条件不完整，请重新读取两端地址和端口。"
		}
		return ""
	}
	var evidence bool
	dlg := fwDialog{
		Title: "连接详情", Width: 600, Drawer: true,
		Cancel: "关闭",
		OnClose: func() {
			delete(ts.connDetails, st)
		},
	}
	dlg.Body = func(c *ui.Context) {
		f := st.flow
		if st.ended {
			ui.Row(c).Padding(6, 8).Background(colDangerBg).Border(1, colDangerBorder).Radius(ctrlRadius).Children(func() {
				ui.Text(c, "已结束（"+trafficShortTime(st.endedAt)+" 断开或移除），以下为最后样本，相关操作已停止").FontSize(bodySize - 1).TextColor(colDanger).Wrap()
			})
		}
		name := firstNonEmptyUI(f.Process.Name, f.Process.App, "未读到进程名")
		fwSummaryWithIcon(c, ts.icons.lookup(f.Process), "monitor", name, strings.Join([]string{f.Protocol, trafficDirLabel(f.Direction), st.stateText}, "    "), trafficToneInfo)
		fwPanel(c, func() {
			trafficEndpointKV(c, "本机", f.LocalAddr, f.LocalPort)
			trafficEndpointKV(c, "对端", f.RemoteAddr, f.RemotePort)
			nic := firstNonEmptyUI(st.nicName, "未匹配")
			if st.nicByAddr {
				nic += "（按地址推断）"
			}
			trafficKV(c, "网卡", nic)
			if !st.observedAt.IsZero() {
				trafficKV(c, "观测时间", trafficFullTime(st.observedAt))
			}
		})
		if !st.ended {
			if reason := configIssue(); reason != "" {
				fwChangeBanner(c, reason, colWarnBg, colWarnBorder, colWarn)
			} else {
				fwCaption(c, "策略更改对新连接生效，已有会话请重连后验证。")
			}
		}
		fwMoreButton(c, "进程与方向依据", &evidence)
		if evidence {
			fwPanel(c, func() {
				if f.Process.App != "" {
					trafficKV(c, "应用", f.Process.App)
				}
				trafficKV(c, "程序路径", firstNonEmptyUI(f.Process.Path, f.Process.Problem, "未读取到路径"))
				trafficKV(c, "PID / 启动时间", trafficPID(f.Process.PID)+"    "+trafficFullTime(f.Process.Started))
				trafficKV(c, "发起方", connInitiatorText(f.Direction))
				trafficKV(c, "方向依据", firstNonEmptyUI(st.dirEvidence, f.Evidence, "没有握手记录"))
				trafficKV(c, "源与目的", a.connSrcDstText(f))
				trafficKV(c, "采样时间", trafficFullTime(f.At))
				if f.Process.Problem != "" {
					fwCaption(c, f.Process.Problem)
				}
			})
		}
	}
	dlg.Actions = func(c *ui.Context) {
		bw := fwButtonWidth("关联规则", "按当前条件配置")
		button(c, "关联规则", bw, func() {
			if st.ended {
				return
			}
			row := trafficConnRow{Key: st.key, Flow: st.flow, NICGUID: st.flow.InterfaceGUID, NICByAddr: st.nicByAddr}
			// 重新解析网卡保证 GUID 用于规则方向条件。
			ads := a.fwTrafficAdapters()
			guid, _, _ := a.trafficResolveFlowNIC(st.flow, ads)
			row.NICGUID = guid
			a.openConnRelatedRules(row) // 内部会先关闭详情再跳转
		}).Disabled(st.ended)
		primaryButton(c, "按当前条件配置", bw, func() {
			if configIssue() != "" {
				return
			}
			a.requestConnEditor(st.flow)
		}).Disabled(configIssue() != "")
	}
	a.fwPush(dlg)
}

func connInitiatorText(d string) string {
	switch d {
	case fw.Inbound:
		return "对端向本机服务发起"
	case fw.Outbound:
		return "本机程序向对端发起"
	default:
		return "发起方未知（无充分方向证据）"
	}
}

// 选择方向、编辑和预览时，原会话可能在下一次采样中消失。只接受同一实例的原端点。
func (a *App) fwConnOriginProblem(origin fw.Flow) string {
	ts := &a.fw.traffic
	if ts.connsErr != "" || ts.adaptersErr != "" {
		return "连接或网卡读取不完整，请刷新后重新选择。"
	}
	identity := connIdentity(&trafficConnRow{Flow: origin})
	for i := range ts.conns {
		row := &ts.conns[i]
		f := row.Flow
		if row.Released || origin.ObjectKey != "" && f.ObjectKey != origin.ObjectKey ||
			origin.Protocol != f.Protocol || origin.Family != f.Family ||
			origin.LocalAddr != f.LocalAddr || origin.RemoteAddr != f.RemoteAddr ||
			origin.LocalPort != f.LocalPort || origin.RemotePort != f.RemotePort ||
			connIdentity(row) != identity {
			continue
		}
		if origin.InterfaceGUID != "" && !strings.EqualFold(trafficNormGUID(origin.InterfaceGUID), trafficNormGUID(firstNonEmptyUI(row.NICGUID, f.InterfaceGUID))) {
			return "连接网卡已变化，请重新选择。"
		}
		if (f.Direction == fw.Inbound || f.Direction == fw.Outbound) && origin.Direction != "" && f.Direction != origin.Direction {
			return "连接方向已变化，请重新选择。"
		}
		return ""
	}
	return "原连接已结束或已变化，请重新选择。"
}

func (a *App) openConnRelatedRules(r trafficConnRow) {
	if r.Released {
		return
	}
	f := r.Flow
	dir := f.Direction
	if dir != fw.Inbound && dir != fw.Outbound {
		a.openConnDirectionChoice(r, false)
		return
	}
	flow := connRuleFlowForDirection(r, dir)
	summary := trafficDirLabel(dir) + " " + f.Protocol + " " + strconv.Itoa(int(ruleServicePort(f, dir)))
	a.fwCloseAll()
	a.fwRelatedRules([]fw.Flow{flow}, summary)
}

func ruleServicePort(f fw.Flow, dir string) uint16 {
	if dir == fw.Inbound {
		return f.LocalPort
	}
	if f.RemotePort != 0 {
		return f.RemotePort
	}
	return f.LocalPort
}

func connRuleFlowForDirection(r trafficConnRow, dir string) fw.Flow {
	f := r.Flow
	out := fw.Flow{
		Process: f.Process, Direction: dir, Protocol: f.Protocol, Family: f.Family,
		InterfaceGUID: r.NICGUID, InterfaceInferred: r.NICByAddr || f.InterfaceInferred, At: f.At, Evidence: f.Evidence,
	}
	if dir == fw.Inbound {
		out.LocalAddr = f.LocalAddr
		out.LocalPort = f.LocalPort
		out.RemoteAddr = f.RemoteAddr
		out.RemotePort = f.RemotePort
	} else {
		// 出站采用实际远端目标与服务端口；临时本地源端口仅作展示观测。
		out.LocalAddr = f.LocalAddr
		out.LocalPort = f.LocalPort
		out.RemoteAddr = f.RemoteAddr
		out.RemotePort = f.RemotePort
		out.Evidence = fmt.Sprintf("出站连接观测（远端 %s，本地临时端口 %d 仅作展示）", fw.FormatTrafficEndpoint(f.RemoteAddr, f.RemotePort), f.LocalPort)
	}
	if out.Family == "" {
		out.Family = trafficIPFamilyOf(firstNonEmptyUI(out.RemoteAddr, out.LocalAddr))
	}
	return out
}

func (a *App) openConnDirectionChoice(r trafficConnRow, forCreate bool) {
	f := r.Flow
	var dlg *fwDialog
	title := "方向未知：请先明确方向"
	body := func(c *ui.Context) {
		dlg.Error = a.fwConnOriginProblem(f)
		fwCaption(c, "当前缺少连接方向证据，请选择"+boolOnOff(forCreate, "配置", "查询")+"方向。")
		fwPanel(c, func() {
			trafficKV(c, "进程", firstNonEmptyUI(f.Process.Name, f.Process.App, "未知"))
			trafficEndpointKV(c, "本机", f.LocalAddr, f.LocalPort)
			trafficEndpointKV(c, "对端", f.RemoteAddr, f.RemotePort)
		})
		fwCaption(c, "NetShift 不按端口大小或监听重合推断方向。")
	}
	actions := func(c *ui.Context) {
		for _, dir := range []string{fw.Inbound, fw.Outbound} {
			d := dir
			label := "查看入站候选规则"
			if d == fw.Outbound {
				label = "查看出站候选规则"
			}
			if forCreate {
				label = "按" + trafficDirLabel(d) + "配置"
			}
			button(c, label, fwButtonWidth(label), func() {
				if a.fwTop() != dlg || a.fwConnOriginProblem(f) != "" {
					return
				}
				if forCreate {
					a.fwPop()
					a.openConnEditorWithDirection(f, r.NICGUID, d)
				} else {
					a.fwCloseAll()
					flow := connRuleFlowForDirection(r, d)
					summary := trafficDirLabel(d) + " " + f.Protocol + " " + strconv.Itoa(int(ruleServicePort(f, d))) + "（原方向未知，已人工选定）"
					a.fwRelatedRules([]fw.Flow{flow}, summary)
				}
			}).Disabled(dlg.Error != "")
		}
	}
	dlg = a.fwPush(fwDialog{Title: title, Width: 600, Cancel: "取消", Body: body, Actions: actions})
}

func (a *App) requestConnEditor(f fw.Flow) {
	if f.Direction != fw.Inbound && f.Direction != fw.Outbound {
		row := trafficConnRow{Flow: f, NICGUID: f.InterfaceGUID}
		ads := a.fwTrafficAdapters()
		guid, _, _ := a.trafficResolveFlowNIC(f, ads)
		row.NICGUID = guid
		a.openConnDirectionChoice(row, true)
		return
	}
	nicGUID := f.InterfaceGUID
	if nicGUID == "" {
		ads := a.fwTrafficAdapters()
		nicGUID, _, _ = a.trafficResolveFlowNIC(f, ads)
	}
	a.openConnEditorWithDirection(f, nicGUID, f.Direction)
}

// openConnEditorWithDirection 生成高级编辑草稿：入站带本地服务端口与远端来源，
// 出站带远端目标与服务端口（临时本地源端口不写入 LocalPort），并携带 Origin 供写前复核。
func (a *App) openConnEditorWithDirection(f fw.Flow, nicGUID, dir string) {
	s := &a.fw
	if !f.Process.Identified() || (f.Protocol != fw.TCP && f.Protocol != fw.UDP) ||
		f.LocalAddr == "" || f.RemoteAddr == "" || f.LocalPort == 0 || f.RemotePort == 0 {
		a.fwDetails("连接条件不完整", "请重新读取进程实例和两端地址、端口后再配置。"+f.Process.Problem)
		return
	}
	ruleFlow := connRuleFlowForDirection(trafficConnRow{Flow: f, NICGUID: nicGUID}, dir)
	rule := fw.Rule{
		Name:      fmt.Sprintf("%s %s %s %d", f.Process.Name, trafficDirLabel(dir), f.Protocol, ruleServicePort(f, dir)),
		Direction: dir, Action: fw.Allow,
		Protocol: f.Protocol, Program: f.Process.Path, Service: fw.Any, InterfaceType: fw.Any,
		LocalAddr:  ruleFlow.LocalAddr,
		RemoteAddr: ruleFlow.RemoteAddr,
		RemotePort: fw.Any,
		Profiles:   []string{fw.Any},
		Enabled:    true, Persistent: true,
	}
	if nicGUID != "" {
		rule.Interfaces = []string{trafficCanonGUID(nicGUID)}
	}
	var warns []string
	warns = append(warns, "草稿来自实时连接，方向由你确认；应用规则针对后续新连接，既有会话需重连验证")
	if nicGUID == "" {
		warns = append(warns, "连接网卡未知，请明确选择适配器范围")
	}
	if dir == fw.Inbound {
		rule.LocalPort = strconv.Itoa(int(f.LocalPort))
		rule.RemotePort = fw.Any
	} else {
		rule.LocalPort = fw.Any // 临时本地源端口只作展示，不进入出站规则条件
		if f.RemotePort != 0 {
			rule.RemotePort = strconv.Itoa(int(f.RemotePort))
		}
		warns = append(warns, fmt.Sprintf("出站草稿默认远端目标 %s 与服务端口 %d；观测到的本地临时端口 %d 仅作展示未写入规则", f.RemoteAddr, f.RemotePort, f.LocalPort))
	}
	st := fw.Step{
		ID:   "traffic-conn-draft-1",
		Kind: fw.Create, Before: nil, After: &rule,
		Reason: "实时连接按条件配置（" + trafficDirLabel(dir) + "）",
	}
	origin := f
	origin.Direction = dir
	origin.InterfaceInferred = f.InterfaceInferred || (f.InterfaceGUID == "" && nicGUID != "")
	origin.InterfaceGUID = nicGUID
	origin.Evidence = f.Evidence + "    建规则来源"
	title := fmt.Sprintf("按连接配置（%s） %s", trafficDirLabel(dir), firstNonEmptyUI(f.Process.Name, "应用"))
	req := fw.Request{
		Title: title, Kind: fw.Change,
		Steps: []fw.Step{st}, Origin: []fw.Flow{origin},
		PolicyVersion: s.policy.Version, TagVersion: s.tags.Version,
		Warnings: warns,
	}
	a.fwOpenEditor(req)
}
