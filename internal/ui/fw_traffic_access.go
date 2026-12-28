package ui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

const trafficAccessRetainLimit = 2000

var trafficSourceOptionLabels = map[string]string{
	fw.TrafficSourceSecurity: "安全日志（5156 允许 / 5157 阻止）",
	fw.TrafficSourceTextLog:  "防火墙文本日志",
	fw.TrafficSourceSessions: "TCP 连接观测（仅已建立）",
}

func (a *App) probeTrafficAccessSources(ctx context.Context) {
	ts := &a.fw.traffic
	if ts.logProbing {
		return
	}
	baseCtx := a.fw.ctx
	if baseCtx == nil || baseCtx.Err() != nil {
		if ctx == nil || ctx.Err() != nil {
			return
		}
		baseCtx = ctx
	}
	ts.logProbing = true
	ts.logProbeErr = ""
	ts.logProbeSeq++
	seq := ts.logProbeSeq
	go func() {
		cctx, cancel := context.WithTimeout(baseCtx, 12*time.Second)
		defer cancel()
		sources := fw.ProbeTrafficAccessSources(cctx)
		probeErr := cctx.Err()
		a.postAffectingIf([]string{"main"}, func() bool {
			t := &a.fw.traffic
			if t.logProbeSeq != seq {
				return false
			}
			t.logProbing = false
			t.logProbeDone = true
			if probeErr != nil || baseCtx.Err() != nil {
				t.logProbeErr = "来源检测中断，请重新检测"
				return true
			}
			t.logSources = sources
			if len(sources) == 0 {
				t.logProbeErr = "未获取到来源检测结果（平台不支持或检测被取消）"
			}
			return true
		})
	}()
}

func trafficFindSourceStatus(list []fw.TrafficAccessSourceStatus, kind string) *fw.TrafficAccessSourceStatus {
	for i := range list {
		if list[i].Kind == kind {
			return &list[i]
		}
	}
	return nil
}

func (ts *fwTrafficState) availableLogKinds(switching bool) []string {
	var kinds []string
	for _, kind := range []string{fw.TrafficSourceSecurity, fw.TrafficSourceTextLog, fw.TrafficSourceSessions} {
		if (!switching || ts.logKind != kind) && trafficSelectedSourceUsable(ts, kind) {
			kinds = append(kinds, kind)
		}
	}
	return kinds
}

func (a *App) openAccessEnableDialog(switching bool) {
	ts := &a.fw.traffic
	if ts.logOpening || switching != ts.logEnabled {
		return
	}
	if !ts.logProbeDone || ts.logProbing || ts.logProbeErr != "" {
		a.fwNotice("请先手动检测日志来源")
		return
	}
	kinds := ts.availableLogKinds(switching)
	if len(kinds) == 0 {
		a.fwNotice("没有可切换的记录来源，请重新检测。")
		return
	}
	chosenKind := kinds[0]
	openedGen := ts.logGen
	var labels []string
	for _, kind := range kinds {
		labels = append(labels, trafficSourceOptionLabels[kind])
	}
	chosenLabel := trafficSourceOptionLabels[chosenKind]
	title := "开启访问日志"
	if switching {
		title = "切换记录来源"
	} else if chosenKind == fw.TrafficSourceSessions {
		title = "开启连接观测"
	}
	var storedDlg *fwDialog
	var details bool
	dlgVal := fwDialog{
		Title: title, Width: 540, Cancel: "取消",
		Locked: func() bool { return ts.logOpening },
	}
	dlgVal.Body = func(c *ui.Context) {
		if len(labels) > 1 {
			ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "记录来源").FontSize(bodySize).TextColor(colLabel)
				sel := ui.Select(c, &chosenLabel, labels).Grow(1).MinWidth(0).Height(rowH).FontSize(bodySize).Label("选择数据来源").Disabled(ts.logOpening)
				if sel.Changed() {
					for k, v := range trafficSourceOptionLabels {
						if v == chosenLabel {
							chosenKind = k
							storedDlg.Error = ""
							if !switching {
								storedDlg.Title = boolOnOff(k == fw.TrafficSourceSessions, "开启连接观测", "开启访问日志")
							}
						}
					}
				}
			})
		}
		src := trafficFindSourceStatus(ts.logSources, chosenKind)
		if src == nil || !src.AnyAvailable() {
			fwCaption(c, "此来源当前不可用，请关闭窗口后重新检测。")
		} else {
			fwPanel(c, func() {
				if chosenKind == fw.TrafficSourceSessions {
					fwSummary(c, "network", "只看新建立的 TCP 连接", "每 2 秒采样一次，首次采样用于识别已有连接。", trafficToneInfo)
					fwCaption(c, "短连接可能遗漏。观测不记录阻止事件，也不判定防火墙是否放行。")
				} else {
					fwSummary(c, "shield", trafficShortSourceLabel(chosenKind), trafficSourceCoverage(*src), trafficToneInfo)
					if src.Path != "" {
						trafficKV(c, "日志文件", src.Path)
					}
				}
			})
		}
		fwPanel(c, func() {
			trafficKV(c, "记录内容", "时间、程序和通信地址等信息，不采集通信正文。")
			trafficKV(c, "保存方式", "最近 2,000 条仅存于内存，关闭记录或退出即清空。")
			fwCaption(c, "NetShift 不上传记录，也不更改 Windows 审核和日志设置。")
		})
		if switching {
			note(c, fmt.Sprintf("切换会清空本次的 %d 条记录，并从现在开始重新采集。", len(ts.logEvents)))
		}
		fwMoreButton(c, "权限与隐私说明", &details)
		if details {
			fwPanel(c, func() {
				fwCaption(c, "程序路径、进程 ID、协议、源和目的地址、端口、方向与筛选器标识以来源提供的字段为准，可能包含个人信息。高频记录会增加系统负担。")
				fwCaption(c, "安全日志需要 Security 读取权限，文本日志需要文件读取权限。连接观测无需启用审核。系统原始日志由 Windows 管理。")
				if src != nil && src.AuditDetail != "" {
					fwCaption(c, src.AuditDetail)
				}
			})
		}
	}
	dlgVal.Actions = func(c *ui.Context) {
		ready := func() bool {
			return ts.logGen == openedGen && ts.logEnabled == switching && !ts.logOpening && !ts.logProbing &&
				ts.logProbeErr == "" && (!switching || ts.logKind != chosenKind) && trafficSelectedSourceUsable(ts, chosenKind)
		}
		primaryButton(c, boolOnOff(switching, "确认切换", "确认开启"), fwButtonWidth("确认切换"), func() {
			t := &a.fw.traffic
			src := trafficFindSourceStatus(t.logSources, chosenKind)
			if !ready() || src == nil || storedDlg != a.fwTop() {
				return
			}
			allowOK, denyOK, path := src.AllowAvailable, src.DenyAvailable, src.Path
			kind := chosenKind
			if switching {
				// 切换来源时停止旧订阅并清空缓存后按新来源开启。
				a.stopTrafficAccessSession(true)
				switching = false
				storedDlg.Title = "开启访问日志"
			}
			storedDlg.Error = ""
			a.startTrafficAccessSession(kind, path, allowOK, denyOK, false, storedDlg)
			openedGen = t.logGen
		}).Disabled(!ready()).Shrink(0)
	}
	storedDlg = a.fwPush(dlgVal)
}

func trafficSourceCoverage(s fw.TrafficAccessSourceStatus) string {
	switch {
	case s.Kind == fw.TrafficSourceSessions:
		return "仅记录已建立的 TCP 连接"
	case s.AllowAvailable && s.DenyAvailable:
		return "允许和阻止事件可用"
	case s.AllowAvailable:
		return "允许事件可用，阻止事件不可用"
	case s.DenyAvailable:
		return "阻止事件可用，允许事件不可用"
	}
	return "未开启"
}

func trafficSelectedSourceUsable(ts *fwTrafficState, kind string) bool {
	src := trafficFindSourceStatus(ts.logSources, kind)
	return src != nil && src.AnyAvailable()
}

// startTrafficAccessSession 在后台创建订阅/日志监视器。成功后回调到 UI 线程置为已开启；
// 首次开启失败保持关闭；重连失败保留已读事件和重试入口。
func (a *App) startTrafficAccessSession(kind, path string, allowOK, denyOK bool, keepCache bool, confirmDlg *fwDialog) {
	s := &a.fw
	ts := &s.traffic
	if ts.logOpening || ts.logEnabled != keepCache {
		return
	}
	if a.fw.ctx == nil || a.fw.ctx.Err() != nil {
		a.fwNotice("防火墙会话尚未就绪，无法开启访问日志")
		return
	}
	if !allowOK && !denyOK && kind != fw.TrafficSourceSessions {
		ts.logOpenErr = "所选来源没有可用的允许或阻止事件类别，保持关闭"
		return
	}
	monCtx, cancel := context.WithCancel(a.fw.ctx)
	ts.logGen++
	gen := ts.logGen
	ts.logCancel = cancel
	ts.logOpening = true
	ts.logOpenErr = ""

	go func() {
		mon, err := fw.StartTrafficAccessMonitor(monCtx, kind, path, allowOK, denyOK)
		a.postAffectingIf([]string{"main"}, func() bool {
			t := &s.traffic
			if t.logGen != gen || a.fw.ctx == nil || a.fw.ctx.Err() != nil {
				// 旧代次或退出后的迟到结果只释放句柄，不改动状态。
				cancel()
				if mon != nil {
					_ = mon.Close()
				}
				return false
			}
			t.logOpening = false
			if err != nil || mon == nil {
				cancel()
				if mon != nil {
					_ = mon.Close()
				}
				t.logCancel = nil
				t.logOpenErr = errStringTraffic(err)
				if keepCache {
					// 重连失败仍保留当前查看会话及事件，用户可继续重连或明确清空。
					if t.logInterrupt.IsZero() {
						t.logInterrupt = time.Now()
					}
					t.logInterrupted = "重新连接失败：" + t.logOpenErr
					return true
				}
				t.logEnabled = false
				if confirmDlg != nil && a.fwTop() == confirmDlg {
					confirmDlg.Error = "开启失败：" + t.logOpenErr
				}
				return true
			}
			if !keepCache {
				t.logEvents = nil
				t.logEvicted, t.logDropped, t.logOverrun, t.logParseFail, t.logGaps = 0, 0, 0, 0, 0
				t.logGapNotes = nil
				t.logLastEvent = time.Time{}
				t.logFilterKey = ""
				t.logFiltered = nil
				t.logStarted = time.Now()
			} else {
				t.logGaps++
				t.logGapNotes = appendBoundedString(t.logGapNotes, trafficShortTime(time.Now())+" 手动重新连接来源，中断时段标为观测缺口", 24)
			}
			t.logEnabled = true
			t.logKind = kind
			t.logPath = path
			t.logMon = mon
			t.logAllowOK = allowOK
			t.logDenyOK = denyOK
			t.logPrevStats = fw.TrafficAccessStats{}
			t.logLastAt = time.Now()
			t.logInterrupted = ""
			t.logInterrupt = time.Time{}
			t.logFilterKey = ""
			if confirmDlg != nil && a.fwTop() == confirmDlg {
				a.fwPop()
			}
			go a.runTrafficAccessCollector(mon, gen, monCtx)
			if a.work.page == pageFirewall && s.tab == fwAccess {
				a.fwFeedback(boolOnOff(keepCache, "已重新连接", "访问日志已开启") + "（" + trafficShortSourceLabel(kind) + "）")
			}
			return true
		})
	}()
}

func errStringTraffic(err error) string {
	if err == nil {
		return "未知原因"
	}
	return err.Error()
}

func trafficShortSourceLabel(kind string) string {
	if kind == fw.TrafficSourceSessions {
		return "TCP 连接观测"
	}
	if kind == fw.TrafficSourceSecurity {
		return "Windows 安全日志"
	}
	return "防火墙文本日志"
}

func appendBoundedString(list []string, item string, maxLen int) []string {
	out := append(append([]string(nil), list...), item)
	if len(out) > maxLen {
		out = out[len(out)-maxLen:]
	}
	return out
}

func (a *App) runTrafficAccessCollector(mon *fw.TrafficAccessMonitor, gen uint64, ctx context.Context) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	var cursor uint64
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		evs, st := mon.ReadSince(cursor)
		cursor = st.Cursor
		a.postAffectingIf([]string{"main"}, func() bool {
			ts := &a.fw.traffic
			if ts.logGen != gen || !ts.logEnabled || ts.logMon != mon || a.fw.ctx == nil || a.fw.ctx.Err() != nil {
				return false
			}
			a.mergeTrafficAccessBatchUI(evs, st)
			return a.fw.tab == fwAccess
		})
	}
}

func (a *App) mergeTrafficAccessBatchUI(evs []fw.TrafficAccessEvent, st fw.TrafficAccessStats) {
	ts := &a.fw.traffic
	if len(evs) > 0 {
		tagged := make([]fw.TrafficAccessEvent, 0, len(evs))
		ads := a.fwTrafficAdapters()
		adByGUID := make(map[string]*fw.Adapter, len(ads))
		for i := range ads {
			adByGUID[trafficNormGUID(ads[i].GUID)] = &ads[i]
		}
		if ts.udpTrack == nil {
			ts.udpTrack = make(map[string]trafficUDPEntry)
		}
		now := time.Now()
		for key, sample := range ts.udpTrack {
			if now.Sub(sample.SeenAt) > 30*time.Second {
				delete(ts.udpTrack, key)
			}
		}
		for _, e := range evs {
			// 重连后来源会重置内部游标。界面序号在整个会话内保持唯一。
			ts.logSeq++
			e.Seq = ts.logSeq
			// 规则关联在事件到达此刻基于当前策略快照完成并冻结。
			fw.MatchTrafficAccessRule(&e, a.fw.policy)
			if e.Flow.InterfaceGUID != "" {
				if ad, ok := adByGUID[trafficNormGUID(e.Flow.InterfaceGUID)]; ok {
					if e.Flow.Profile == "" {
						e.Flow.Profile = trafficFlowProfileName(ad)
					}
				}
			}
			// 实时连接的 UDP 通信证据（最近 30 秒内有通信证据才进入连接页观测）。
			if e.Flow.Protocol == fw.UDP && e.Result == fw.Allow && e.Flow.RemoteAddr != "" &&
				e.Flow.RemotePort != 0 && !e.Flow.At.After(now) && now.Sub(e.Flow.At) <= 30*time.Second {
				f := e.Flow
				// 将 Local/Remote 固定到套接字本地/对端视角供连接表展示；方向未知时保留未知。
				if f.LocalAddr == "" && f.LocalPort == 0 {
					// 方向未知的事件不臆造本地与远端归属，不加入带固定本地/对端顺序的观测。
				} else {
					f.Evidence = firstNonEmptyUI(e.Flow.Evidence, "访问事件 UDP 通信证据")
					key := strings.Join([]string{
						f.Protocol, f.Family, f.LocalAddr, strconv.Itoa(int(f.LocalPort)),
						f.RemoteAddr, strconv.Itoa(int(f.RemotePort)), f.Process.Path,
						strconv.FormatUint(uint64(f.Process.PID), 10), f.Process.Started.Format(time.RFC3339Nano),
					}, "|")
					f.ObjectKey = key
					if prev, ok := ts.udpTrack[key]; (!ok && len(ts.udpTrack) < trafficAccessRetainLimit) || (ok && f.At.After(prev.SeenAt)) {
						ts.udpTrack[key] = trafficUDPEntry{Flow: f, SeenAt: f.At}
					}
				}
			}
			tagged = append(tagged, e)
		}
		merged, evicted := fw.MergeTrafficAccessEvents(ts.logEvents, tagged, trafficAccessRetainLimit)
		ts.logEvents = merged
		ts.logEvicted += evicted
		ts.logFilterKey = ""
		for _, e := range tagged {
			if e.Flow.At.After(ts.logLastEvent) {
				ts.logLastEvent = e.Flow.At
			}
		}
	}
	// 累计统计按增量合并，支持重连后新监视器从零计数继续累加。
	delta := func(cur, prev uint64) uint64 {
		if cur >= prev {
			return cur - prev
		}
		return cur
	}
	gapDelta := delta(st.Gaps, ts.logPrevStats.Gaps)
	ts.logDropped += delta(st.Dropped, ts.logPrevStats.Dropped)
	ts.logOverrun += delta(st.Overrun, ts.logPrevStats.Overrun)
	ts.logParseFail += delta(st.ParseFailed, ts.logPrevStats.ParseFailed)
	ts.logGaps += gapDelta
	if gapDelta > 0 && len(st.GapNotes) > 0 {
		start := len(st.GapNotes) - int(minU64(gapDelta, uint64(len(st.GapNotes))))
		for _, note := range st.GapNotes[max(0, start):] {
			ts.logGapNotes = appendBoundedString(ts.logGapNotes, note, 24)
		}
	}
	ts.logPrevStats = st
	if !st.LastReadOK.IsZero() {
		ts.logLastAt = st.LastReadOK
	}
	if st.LastError != ts.logInterrupted {
		if st.LastError != "" && ts.logInterrupted == "" {
			ts.logInterrupt = time.Now()
		}
		ts.logInterrupted = st.LastError
	}
}

func minU64(a, b uint64) uint64 {
	if a < b {
		return a
	}
	return b
}

// stopTrafficAccessSession 立即取消后台采集并释放订阅句柄，再按参数清空内存事件。
func (a *App) stopTrafficAccessSession(clearEvents bool) {
	ts := &a.fw.traffic
	ts.logGen++
	if ts.logCancel != nil {
		ts.logCancel()
		ts.logCancel = nil
	}
	if ts.logMon != nil {
		_ = ts.logMon.Close()
		ts.logMon = nil
	}
	ts.logEnabled = false
	ts.logOpening = false
	ts.logOpenErr = ""
	ts.logInterrupted = ""
	ts.logInterrupt = time.Time{}
	ts.udpTrack = make(map[string]trafficUDPEntry) // 关闭事件证据后同步撤下无证据的 UDP 观测
	if clearEvents {
		ts.logEvents = nil
		ts.evLinkCache = nil
		ts.evLinkVer = ""
		ts.logKind, ts.logPath = "", ""
		ts.logAllowOK, ts.logDenyOK = false, false
		ts.logEvicted, ts.logDropped, ts.logOverrun, ts.logParseFail, ts.logGaps = 0, 0, 0, 0, 0
		ts.logPrevStats = fw.TrafficAccessStats{}
		ts.logGapNotes = nil
		ts.logLastAt = time.Time{}
		ts.logLastEvent = time.Time{}
		ts.logStarted = time.Time{}
		ts.logFilterKey = ""
		ts.logFiltered = nil
	}
}

func (a *App) confirmStopTrafficAccess() {
	ts := &a.fw.traffic
	if !ts.logEnabled {
		return
	}
	a.fwPush(fwDialog{
		Title: "关闭访问日志记录", Width: 500, Cancel: "继续记录",
		Body: func(c *ui.Context) {
			ui.Text(c, fmt.Sprintf("停止记录并清空本次内存中的 %d 条事件。", len(ts.logEvents))).Wrap().FontSize(bodySize)
			fwCaption(c, "Windows 原始日志和系统审计设置保持原样。")
		},
		Actions: func(c *ui.Context) {
			dangerButton(c, "确认关闭并清空缓存", 170, func() {
				a.fwPop()
				a.stopTrafficAccessSession(true)
				a.fwFeedback("访问日志已关闭，本次内存缓存已清空")
			})
		},
	})
}

func (a *App) reconnectTrafficAccess() {
	ts := &a.fw.traffic
	if !ts.logEnabled || ts.logOpening || ts.logProbing {
		return
	}
	kind, path, allowOK, denyOK := ts.logKind, ts.logPath, ts.logAllowOK, ts.logDenyOK
	if src := trafficFindSourceStatus(ts.logSources, kind); src != nil {
		if src.AnyAvailable() {
			allowOK, denyOK = src.AllowAvailable, src.DenyAvailable
		}
		if path == "" {
			path = src.Path
		}
	}
	// 停止旧监视器但保留已缓存事件与开启时间，重连成功后由新监视器继续追加。
	ts.logGen++
	if ts.logCancel != nil {
		ts.logCancel()
		ts.logCancel = nil
	}
	if ts.logMon != nil {
		_ = ts.logMon.Close()
		ts.logMon = nil
	}
	a.startTrafficAccessSession(kind, path, allowOK, denyOK, true, nil)
}

func (ts *fwTrafficState) logStatus() (string, int) {
	switch {
	case ts.logOpening:
		return "正在重新连接", trafficToneInfo
	case ts.logInterrupted != "":
		return "来源中断", trafficToneDanger
	default:
		return "记录中", trafficToneOK
	}
}

func (a *App) fwAccessPage(c *ui.Context, w, h float32) {
	v := a.fwView()
	ts := &a.fw.traffic
	cw := w

	ui.Column(c).Fill().Gap(8).Children(func() {
		if ts.logEnabled {
			ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
				state, tone := ts.logStatus()
				trafficPill(c, state, tone)
				ui.Text(c, trafficShortSourceLabel(ts.logKind)).FontSize(bodySize).FontWeight(weightMedium)
				nsTooltip(c, ui.Text(c, trafficAvailableEventText(ts)).FontSize(hintSize).TextColor(colTextMuted), trafficCategoryDetail(ts)+"\n开启时间："+trafficFullTime(ts.logStarted))
				if cw >= 780 {
					fwData(c, trafficShortTime(ts.logStarted)+" 开始", 112, false)
				}
				ui.Spacer(c).Grow(1)
				ui.MenuButton(c, "记录选项", func(m *ui.Menu) {
					if len(ts.availableLogKinds(true)) > 0 && ts.logProbeErr == "" && m.Item("切换数据源").Chosen() {
						a.openAccessEnableDialog(true)
					}
					if m.Item("重新连接当前来源（保留已有记录）").Chosen() {
						a.reconnectTrafficAccess()
					}
					if m.Item("只读重新检测来源").Chosen() {
						a.probeTrafficAccessSources(a.fw.ctx)
					}
					m.Separator()
					if m.Item("关闭记录并清空本次缓存").Chosen() {
						a.confirmStopTrafficAccess()
					}
				}).Height(rowH - 2).FontSize(bodySize - 1).Disabled(ts.logOpening || ts.logProbing)
				nsAction(c, "", "停止记录", a.confirmStopTrafficAccess)
			})
			a.fwAccessEnabledBody(c, v, ts, cw, h)
		} else {
			a.fwAccessClosedBody(c, ts, cw)
		}
	})
}

func trafficAvailableEventText(ts *fwTrafficState) string {
	if ts.logKind == fw.TrafficSourceSessions {
		return "仅已建立的 TCP 连接"
	}
	switch {
	case ts.logAllowOK && ts.logDenyOK:
		return "允许 + 阻止"
	case ts.logAllowOK:
		return "仅允许（阻止事件不可用）"
	case ts.logDenyOK:
		return "仅阻止（允许事件不可用）"
	default:
		return "未知"
	}
}

func trafficCategoryDetail(ts *fwTrafficState) string {
	if ts.logKind == fw.TrafficSourceSessions {
		return "连接观测不提供防火墙允许或阻止判定，可能遗漏短连接"
	}
	s := ""
	if !ts.logAllowOK {
		s += "允许事件不可用；"
	}
	if !ts.logDenyOK {
		s += "阻止事件不可用；"
	}
	if s == "" {
		return "允许与阻止事件类别均已可用"
	}
	return s
}

func (a *App) fwAccessClosedBody(c *ui.Context, ts *fwTrafficState, cw float32) {
	a.fwCounts(0, len(ts.logEvents), ts.logLastAt)
	native := trafficSelectedSourceUsable(ts, fw.TrafficSourceSecurity) || trafficSelectedSourceUsable(ts, fw.TrafficSourceTextLog)
	observe := trafficSelectedSourceUsable(ts, fw.TrafficSourceSessions)
	label, info := "开启访问日志", "开启后可查看允许和阻止事件，具体类别取决于系统配置。"
	if !ts.logProbeDone {
		label, info = "检测日志来源", "手动检查可用的 Windows 日志和 TCP 连接观测，确认后再开始记录。"
	} else if !native && observe {
		label, info = "开启连接观测", "Windows 暂无可读的访问事件。你可以先查看新建立的 TCP 连接。"
	} else if !native && ts.logProbeDone {
		info = "暂未检测到可用来源。配置并开启后可查看允许和阻止事件。"
	}
	ui.Scroll(c).Grow(1).MinHeight(0).Children(func() {
		ui.Column(c).AlignItems(ui.Center).PaddingY(4).Children(func() {
			ui.Column(c).Width(min(cw-32, 660)).Gap(16).Children(func() {
				ui.Column(c).AlignItems(ui.Center).Padding(14, 20).Gap(9).Background(colSurface.Mix(colAccentSoft, 0.52)).Radius(cardRadius).Children(func() {
					ui.Box(c).Size(46, 46).Radius(14).Center().Background(colSurface).Children(func() { nsIcon(c, "clock", 26, colAccent) })
					ui.Text(c, "访问日志已关闭").FontSize(titleSize + 2).FontWeight(weightHeading).TextColor(colText)
					ui.Text(c, info).FontSize(bodySize).TextColor(colLabel).TextAlign(ui.Center).Wrap()
					ui.Row(c).Gap(10).Padding(4, 0, 0, 0).Center().Children(func() {
						if !ts.logProbeDone {
							primaryButton(c, label, 0, func() { a.probeTrafficAccessSources(a.fw.ctx) }).Disabled(ts.logProbing)
						} else {
							primaryButton(c, label, 0, func() { a.openAccessEnableDialog(false) }).Disabled(ts.logOpening || ts.logProbing || ts.logProbeErr != "" || (!native && !observe))
						}
						button(c, "查看设置说明", 0, func() { a.fwAccessGuide(0) })
					})
				})
				if ts.logOpenErr != "" {
					note(c, "开启失败："+ts.logOpenErr)
				}
				if ts.logProbeErr != "" {
					note(c, ts.logProbeErr)
				}
				if len(ts.logEvents) > 0 {
					fwCaption(c, fmt.Sprintf("中断前保留 %d 条，重新开启或退出后清空。", len(ts.logEvents)))
				}
				ui.Column(c).PaddingX(8).Gap(2).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						fwSectionTitle(c, "本机记录来源")
						ui.Spacer(c).Grow(1)
						if ts.logProbing {
							ui.Spinner(c).Size(14, 14)
							fwCaption(c, "正在检测")
						}
						if ts.logProbeDone {
							nsAction(c, "refresh", "重新检测", func() { a.probeTrafficAccessSources(a.fw.ctx) }).Disabled(ts.logProbing)
						}
					})
					if !ts.logProbeDone && !ts.logProbing {
						fwCaption(c, "尚未检测。打开页面、切换网络或刷新规则均不会自动检测。")
					}
					for _, s := range ts.logSources {
						idx := accessGuideIndex(s.Kind)
						state, tone := "未开启", trafficToneMuted
						switch {
						case s.AnyAvailable():
							state, tone = "可用", trafficToneOK
						case strings.Contains(s.Problem, "权限"):
							state, tone = "权限不足", trafficToneWarn
						case strings.Contains(s.Problem, "未配置"):
							state = "未配置"
						case !s.Readable && !strings.Contains(s.Problem, "未启用"):
							state, tone = "读取受限", trafficToneWarn
						}
						b := nsTooltip(c, ui.ButtonBase(c.Key(s.Kind)).MinHeight(40).Gap(10).AlignItems(ui.Center).PaddingX(4).
							BorderWidth(1, 0, 0, 0).BorderColor(colBorderSoft).Label(trafficShortSourceLabel(s.Kind)+"设置说明"), firstNonEmptyUI(s.Problem, s.Name)).OnClick(func() { a.fwAccessGuide(idx) })
						if b.Hovered() {
							b.Background(colSurfaceHover)
						}
						b.Children(func() {
							nsIcon(c, accessGuideItems[idx].icon, 17, colLabel)
							ui.Text(c, trafficShortSourceLabel(s.Kind)).FontSize(bodySize).TextColor(colText)
							ui.Spacer(c).Grow(1)
							if s.AnyAvailable() {
								ui.Text(c, trafficSourceCoverage(s)).TextColor(colTextMuted).FontSize(hintSize).Wrap()
							}
							trafficPill(c, state, tone)
							nsIcon(c, "arrow", 14, colTextMuted)
						})
					}
				})
			})
		})
	})
}

var accessGuideItems = []struct {
	kind, label, icon, title, purpose string
	steps                             []string
}{
	{fw.TrafficSourceSecurity, "安全日志", "shield", "查看放行或阻止的程序", "适合按进程和地址排查连接。读取 Security 日志需要相应权限。", []string{
		"打开“本地安全策略”，进入“高级审核策略配置”。",
		"在“系统审核策略 → 对象访问”中找到“审核筛选平台连接”。",
		"成功审核记录允许事件 5156，失败审核记录阻止事件 5157。",
	}},
	{fw.TrafficSourceTextLog, "防火墙日志", "server", "查看允许或丢弃的数据包", "适合按地址与端口排查，文本日志通常没有程序名称。", []string{
		"打开“高级安全 Windows 防火墙”，进入防火墙属性。",
		"选择正在使用的网络配置文件，打开“日志记录 → 自定义”。",
		"检查丢弃的数据包、成功的连接和日志文件路径，确认当前账户有读取权限。",
	}},
	{fw.TrafficSourceSessions, "连接观测", "network", "直接观察新的 TCP 连接", "无需调整 Windows 审核策略。", []string{
		"选择 TCP 连接观测，确认开启后再发起连接。",
		"每 2 秒采样一次，可能遗漏短连接；只显示已建立的连接。",
		"如需判断防火墙是否允许或阻止访问，请查看安全日志或防火墙日志。",
	}},
}

func accessGuideIndex(kind string) int {
	for i, item := range accessGuideItems {
		if item.kind == kind {
			return i
		}
	}
	return 0
}

func (a *App) fwAccessGuide(index int) {
	var expanded bool
	a.fwPush(fwDialog{Title: "访问日志设置说明", Width: 576, Drawer: true, Cancel: "关闭", Body: func(c *ui.Context) {
		ui.Row(c).Children(func() {
			ui.Segmented(c, &index, accessGuideItems[0].label, accessGuideItems[1].label, accessGuideItems[2].label)
		})
		item := accessGuideItems[index]
		fwPanel(c, func() {
			fwSummary(c, item.icon, item.title, item.purpose, trafficToneInfo)
			for i, line := range item.steps {
				ui.Row(c).Gap(10).AlignItems(ui.Center).PaddingY(4).Children(func() {
					ui.Box(c).Size(23, 23).Shrink(0).Radius(12).Center().Background(colAccentSoft).Children(func() {
						ui.Text(c, strconv.Itoa(i+1)).FontSize(hintSize).FontWeight(weightHeading).TextColor(colAccent)
					})
					ui.Text(c, line).FontSize(bodySize).TextColor(colLabel).Grow(1).MinWidth(0).Wrap()
				})
			}
		})
		if src := trafficFindSourceStatus(a.fw.traffic.logSources, item.kind); src != nil {
			fwMoreButton(c, "本机检测结果", &expanded)
			if expanded {
				fwPanel(c, func() {
					for _, line := range []string{src.Problem, src.Path, src.AllowReason, src.DenyReason, src.AuditDetail} {
						if line != "" {
							fwCaption(c, line)
						}
					}
					if src.AnyAvailable() {
						fwCaption(c, trafficSourceCoverage(*src))
					}
				})
			}
		}
	}, Actions: func(c *ui.Context) {
		button(c, boolOnOff(a.fw.traffic.logProbeDone, "重新检测", "检测日志来源"), 0, func() { a.fwPop(); a.probeTrafficAccessSources(a.fw.ctx) }).Disabled(a.fw.traffic.logProbing)
	}})
}

func (a *App) fwAccessEnabledBody(c *ui.Context, v *fwViewState, ts *fwTrafficState, cw, pageH float32) {
	if ts.logProbing && !ts.logOpening {
		fwCaption(c, "正在检测日志来源…")
	}
	if ts.logInterrupted != "" && !ts.logOpening {
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
			fwData(c, "上次成功 "+trafficShortTime(ts.logLastAt), 152, false).TextColor(colDanger)
			ui.Spacer(c).Grow(1)
			button(c, "查看原因", fwButtonWidth("查看原因"), func() {
				a.fwDetails("来源中断", ts.logInterrupted+"\n中断时间："+trafficFullTime(ts.logInterrupt)+"\n上次成功："+trafficFullTime(ts.logLastAt))
			})
			button(c, "重新连接", fwButtonWidth("重新连接"), a.reconnectTrafficAccess).Disabled(ts.logProbing)
		})
	}

	// 常用条件和展开按钮始终在前，避免展开后按钮跳到另一行。
	ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
		a.fwSearch(c, "搜索程序、端口或 IP", min(255, max(162, cw*0.25)))
		trafficOptionSelect(c, v, "timeRange", "全部时间", []string{"全部时间", "最近 5 分钟", "最近 15 分钟", "最近 1 小时", "本次开启以来"}, 138)
		trafficOptionSelect(c, v, "result", "全部结果", []string{"全部结果", "允许", "阻止", "已建立", "未知"}, 106)
		trafficOptionSelect(c, v, "dir", "全部方向", []string{"全部方向", "入站", "出站", "未知"}, 96)
		if cw >= 800 {
			trafficOptionSelect(c, v, "proto", "全部协议", []string{"全部协议", "TCP", "UDP"}, 108)
		}
		fwAction(c, boolOnOff(v.More, "收起筛选", "更多筛选"), 72, colLabel, func() { v.More = !v.More })
	})
	if v.More {
		ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
			if cw < 800 {
				trafficOptionSelect(c, v, "proto", "全部协议", []string{"全部协议", "TCP", "UDP"}, 108)
			}
			trafficNICSelect(c, v, a.fwConnectedAdapters(), 150)
			trafficOptionSelect(c, v, "sourceKind", "全部来源", []string{"全部来源", "安全日志", "防火墙文本日志", "TCP 连接观测"}, 170)
			fwAction(c, "清除筛选", 76, colLabel, v.ClearFilters)
		})
	}

	// 保留与丢失/缺口状态条（固定不随数据区滚动）。
	retStart := "—"
	if len(ts.logEvents) > 0 {
		retStart = trafficFullTime(ts.logEvents[0].Flow.At)
	}
	keepLine := fmt.Sprintf("保留 %d / %d 条\n起始时间：%s\n超过上限淘汰：%d\n丢失或覆盖：%d\n解析失败：%d\n观测缺口：%d",
		len(ts.logEvents), trafficAccessRetainLimit, retStart, ts.logEvicted, ts.logDropped+ts.logOverrun, ts.logParseFail, ts.logGaps)
	ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
		summary := fmt.Sprintf("保留 %d / %d 条", len(ts.logEvents), trafficAccessRetainLimit)
		if ts.logEvicted > 0 {
			summary += fmt.Sprintf("    已淘汰 %d", ts.logEvicted)
		}
		if ts.logGaps+ts.logOverrun+ts.logDropped+ts.logParseFail > 0 {
			summary += "    记录有缺口"
		}
		nsTooltip(c, ui.Text(c, summary).FontSize(hintSize).FontFeatures("tnum").TextColor(colTextMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0), keepLine)
		// 检测可选来源与当前订阅相互独立。重连时只展示本次进度，不让上轮错误代替当前状态。
		if !ts.logOpening && !ts.logProbing && ts.logProbeErr != "" {
			problem := ts.logProbeErr
			nsTooltip(c, fwAction(c, "上次来源检测失败", 128, colWarn, func() {
				a.fwDetails("上次来源检测失败", problem+"\n此结果只涉及上次检测。可在「记录选项」中重新检测可用来源。")
			}), problem)
		}
		fwAction(c, "记录统计", 86, colLabel, func() { a.openAccessGapDialog(ts) })
	})

	shown := a.trafficAccessFilteredLockedUI(v, ts)
	a.fwCounts(len(shown), len(ts.logEvents), ts.logLastAt)

	timeW, progW, localW, srcW, resultW, actionsW := trafficAccessColWidths(cw)
	visible := fwGridPage(v, shown, func(e fw.TrafficAccessEvent) fwOrderKey { return fwEventOrder(v.Sort, e) })
	fwGridHead(c, func() {
		fwSortHeading(c, v, "time", "时间", timeW, false)
		fwSortHeading(c, v, "program", "程序", progW, true)
		if localW > 0 {
			fwSortHeading(c, v, "port", "本地端口", localW, false)
		}
		fwSortHeading(c, v, "endpoint", "通信端点", srcW, false)
		fwSortHeading(c, v, "result", "结果", resultW, false)
		fwHeading(c, "操作", actionsW)
	})
	switch {
	case len(ts.logEvents) == 0 && (ts.logOpening || ts.logInterrupted != ""):
		toolEmpty(c, "clock", "尚无已保留的记录", "连接恢复后会继续显示新事件。")
	case len(ts.logEvents) == 0:
		toolEmpty(c, "clock", "已开启，尚未收到事件", trafficCategoryDetail(ts))
	case len(shown) == 0:
		a.fwNoMatch(c)
	default:
		fwGridScroll(c, v, "访问事件列表", visible, func(ev fw.TrafficAccessEvent) {
			a.fwAccessEventRow(c, ev, timeW, progW, localW, srcW, resultW, actionsW)
		})
	}
}

func trafficAccessColWidths(cw float32) (timeW, progW, localW, srcW, resultW, actionsW float32) {
	width := fwGridWidth(cw, 5)
	timeW, resultW, actionsW = 104, 76, 98
	if cw >= 750 {
		localW = 108
		resultW, actionsW = 92, 120
		width = fwGridWidth(cw, 6)
	}
	free := width - timeW - resultW - localW - actionsW
	progW = free * 0.40
	srcW = free - progW
	return
}
func (a *App) openAccessGapDialog(ts *fwTrafficState) {
	// 拷贝快照避免弹窗闭包直接绑定可变切片。
	notes := append([]string(nil), ts.logGapNotes...)
	evicted, dropped, overrun, parseFail, gaps := ts.logEvicted, ts.logDropped, ts.logOverrun, ts.logParseFail, ts.logGaps
	start, first := trafficFullTime(ts.logStarted), "—"
	if len(ts.logEvents) > 0 {
		first = trafficFullTime(ts.logEvents[0].Flow.At)
	}
	var details bool
	a.fwPush(fwDialog{
		Title: "记录统计", Width: 520, Cancel: "关闭",
		Body: func(c *ui.Context) {
			fwPanel(c, func() {
				trafficKV(c, "开始记录", start)
				trafficKV(c, "最早保留", first)
				trafficKV(c, "已淘汰", strconv.FormatUint(evicted, 10)+" 条")
				trafficKV(c, "投递丢失", strconv.FormatUint(dropped, 10)+" 条")
				trafficKV(c, "覆盖丢失", strconv.FormatUint(overrun, 10)+" 条")
				trafficKV(c, "解析失败", strconv.FormatUint(parseFail, 10)+" 条")
				trafficKV(c, "观测缺口", strconv.FormatUint(gaps, 10)+" 次")
			})
			fwCaption(c, "只在内存中保留最近 2,000 条记录，关闭记录或退出时清空。")
			if len(notes) > 0 {
				fwMoreButton(c, "断点与重连记录", &details)
				if details {
					for i := len(notes) - 1; i >= 0; i-- {
						fwCaption(c, notes[i])
					}
				}
			}
		},
	})
}

func (a *App) trafficAccessFilteredLockedUI(v *fwViewState, ts *fwTrafficState) []fw.TrafficAccessEvent {
	var keyB strings.Builder
	keyB.WriteString(v.Query)
	keyB.WriteByte('|')
	for _, k := range []string{"timeRange", "result", "dir", "nicGUID", "proto", "sourceKind"} {
		keyB.WriteString(v.Filters[k])
		keyB.WriteByte(';')
	}
	keyB.WriteByte('|')
	keyB.WriteString(strconv.Itoa(len(ts.logEvents)))
	if len(ts.logEvents) > 0 {
		keyB.WriteByte(':')
		keyB.WriteString(strconv.FormatUint(ts.logEvents[len(ts.logEvents)-1].Seq, 10))
	}
	keyB.WriteString("|" + strconv.FormatUint(ts.logEvicted, 10))
	keyB.WriteString("|" + strconv.FormatInt(ts.logStarted.UnixNano(), 10))
	// 时间段筛选依赖当前时间，按 10 秒粒度刷新缓存避免每帧全量扫描 2000 条。
	keyB.WriteString("|" + strconv.FormatInt(time.Now().Truncate(10*time.Second).Unix(), 10))
	cacheKey := keyB.String()
	if ts.logFilterKey == cacheKey && ts.logFiltered != nil {
		return ts.logFiltered
	}

	now := time.Now()
	var minTime time.Time
	switch v.Filters["timeRange"] {
	case "最近 5 分钟":
		minTime = now.Add(-5 * time.Minute)
	case "最近 15 分钟":
		minTime = now.Add(-15 * time.Minute)
	case "最近 1 小时":
		minTime = now.Add(-time.Hour)
	case "本次开启以来":
		minTime = ts.logStarted
	}
	nicGUID := trafficNormGUID(v.Filters["nicGUID"])
	dirF, resultF, protoF, srcF := v.Filters["dir"], v.Filters["result"], v.Filters["proto"], v.Filters["sourceKind"]

	// logEvents 已按发生时间升序；反向遍历即得到事件时间倒序。
	out := make([]fw.TrafficAccessEvent, 0, min(len(ts.logEvents), 512))
	for i := len(ts.logEvents) - 1; i >= 0; i-- {
		ev := ts.logEvents[i]
		if !minTime.IsZero() && ev.Flow.At.Before(minTime) {
			continue
		}
		if resultF != "" && resultF != "全部结果" {
			want := ""
			switch resultF {
			case "允许":
				want = fw.Allow
			case "阻止":
				want = fw.Block
			case "已建立":
				want = fw.TrafficEstablished
			}
			if ev.Result != want {
				continue
			}
		}
		switch dirF {
		case "入站":
			if ev.Flow.Direction != fw.Inbound {
				continue
			}
		case "出站":
			if ev.Flow.Direction != fw.Outbound {
				continue
			}
		case "未知":
			if ev.Flow.Direction == fw.Inbound || ev.Flow.Direction == fw.Outbound {
				continue
			}
		}
		if protoF == "TCP" && ev.Flow.Protocol != fw.TCP || protoF == "UDP" && ev.Flow.Protocol != fw.UDP {
			continue
		}
		if srcF == "安全日志" && ev.SourceKind != fw.TrafficSourceSecurity || srcF == "防火墙文本日志" && ev.SourceKind != fw.TrafficSourceTextLog || srcF == "TCP 连接观测" && ev.SourceKind != fw.TrafficSourceSessions {
			continue
		}
		if nicGUID != "" {
			eg := trafficNormGUID(ev.Flow.InterfaceGUID)
			if eg != nicGUID && !strings.Contains(strings.ToLower(ev.InterfaceText), nicGUID) {
				continue
			}
		}
		var ports []string
		for _, port := range [...]uint16{ev.SrcPort, ev.DstPort, ev.Flow.LocalPort, ev.Flow.RemotePort} {
			if port != 0 {
				ports = append(ports, strconv.Itoa(int(port)))
			}
		}
		ruleNames := []string{ev.FilterName}
		if ev.MatchedRule != nil {
			ruleNames = append(ruleNames, ev.MatchedRule.Name, ev.MatchedRule.ID.Name)
		}
		fields := append([]string{
			ev.Flow.Process.App, ev.Flow.Process.Name, ev.Flow.Process.Path,
			strconv.FormatUint(uint64(ev.Flow.Process.PID), 10),
			ev.SrcAddr, ev.DstAddr, ev.Flow.LocalAddr, ev.Flow.RemoteAddr,
		}, ruleNames...)
		if !fwMatches(v.Query, ports, fields...) {
			continue
		}
		out = append(out, ev)
	}
	ts.logFilterKey = cacheKey
	ts.logFiltered = out
	return out
}

func (a *App) fwAccessEventRow(c *ui.Context, ev fw.TrafficAccessEvent, timeW, progW, localW, srcW, resultW, actionsW float32) {
	at := ev.Flow.At.Local()
	stamp := at.Format("15:04:05.000")
	if ev.Flow.At.IsZero() {
		stamp = "时间未知"
	} else if strings.Contains(ev.Precision, "秒（") || strings.Contains(ev.Precision, "（秒）") || ev.SourceKind == fw.TrafficSourceSessions {
		stamp = at.Format("15:04:05")
	}
	tone := trafficToneMuted
	switch ev.Result {
	case fw.Allow:
		tone = trafficToneOK
	case fw.Block:
		tone = trafficToneDanger
	case fw.TrafficEstablished:
		tone = trafficToneInfo
	}
	fwGridRow(c, fmt.Sprintf("event:%d:%d", ev.Seq, ev.Flow.At.UnixNano()), false, func() {
		nsTooltip(c, fwData(c, stamp, timeW, false).TextColor(colLabel), trafficFullTime(at))
		pname := firstNonEmptyUI(ev.Flow.Process.Name, ev.Flow.Process.App, "未知（来源不含进程）")
		nsTooltip(c, fwText(c, pname, progW, true).TextAlign(ui.Start), firstNonEmptyUI(ev.Flow.Process.Path, pname))
		if localW > 0 {
			port := firstNonEmptyUI(ev.Flow.Protocol, "—")
			if ev.Flow.LocalPort != 0 {
				port += " " + strconv.Itoa(int(ev.Flow.LocalPort))
			}
			fwData(c, port, localW, false).TextColor(colLabel)
		}
		text := formatAccessSrcDstShort(ev)
		switch {
		case ev.SourceKind == fw.TrafficSourceSessions:
			text = fw.FormatTrafficEndpoint(ev.Flow.RemoteAddr, ev.Flow.RemotePort)
			if ev.Flow.Direction == fw.Inbound || ev.Flow.Direction == fw.Outbound {
				text = trafficDirLabel(ev.Flow.Direction) + "  " + text
			}
		case ev.Flow.Direction == fw.Inbound:
			text = "入站  " + fw.FormatTrafficEndpoint(ev.SrcAddr, ev.SrcPort)
		case ev.Flow.Direction == fw.Outbound:
			text = "出站  " + fw.FormatTrafficEndpoint(ev.DstAddr, ev.DstPort)
		}
		nsTooltip(c, fwData(c, text, srcW, true), a.trafficEventSourceTooltip(ev))
		nsTooltip(c, ui.Box(c).Width(resultW).Shrink(0).Center(), "记录来源："+trafficShortSourceLabel(ev.SourceKind)).Children(func() {
			trafficPill(c, trafficResultLabel(ev.Result), tone)
		})
		fwActionRow(c, actionsW, 2, func(bw float32) {
			fwAction(c, "规则", bw, colAccent, func() { a.openAccessRules(ev) })
			fwAction(c, "详情", bw, colLabel, func() { a.openAccessEventDetail(ev) })
		})
	}, nil)
}

func formatAccessSrcDstShort(ev fw.TrafficAccessEvent) string {
	s := ev.SrcAddr
	d := ev.DstAddr
	if s == "" {
		s = "未知"
	}
	if d == "" {
		d = "未知"
	}
	return s + " → " + d
}

func trafficEventIfaceShort(ev fw.TrafficAccessEvent, ads []fw.Adapter) string {
	if ev.Flow.InterfaceGUID != "" {
		for _, ad := range ads {
			if trafficNormGUID(ad.GUID) == trafficNormGUID(ev.Flow.InterfaceGUID) {
				return ad.Name
			}
		}
		return ev.Flow.InterfaceGUID
	}
	if ev.InterfaceText != "" {
		return ev.InterfaceText
	}
	return "网卡未知"
}

func (a *App) trafficEventSourceTooltip(ev fw.TrafficAccessEvent) string {
	if ev.SourceKind == fw.TrafficSourceSessions {
		return "TCP 连接观测\n本机：" + fw.FormatTrafficEndpoint(ev.Flow.LocalAddr, ev.Flow.LocalPort) +
			"\n对端：" + fw.FormatTrafficEndpoint(ev.Flow.RemoteAddr, ev.Flow.RemotePort) + "\n方向：" + trafficDirLabel(ev.Flow.Direction)
	}
	return "方向：" + trafficDirLabel(ev.Flow.Direction) +
		"\n源端点：" + fw.FormatTrafficEndpoint(ev.SrcAddr, ev.SrcPort) +
		"\n目的端点：" + fw.FormatTrafficEndpoint(ev.DstAddr, ev.DstPort) +
		"\n数据源：" + ev.SourceLabel
}

// trafficEventLinkLabel 区分「已关联」（事件筛选器信息唯一指向当时策略）与「候选规则」
// （按当前条件匹配）及「原因未知」。原始允许/阻止结果不参与此标签计算。
func (a *App) trafficEventLinkLabel(ev fw.TrafficAccessEvent) (string, int) {
	if ev.MatchedRule != nil {
		return "已关联：" + firstNonEmptyUI(ev.MatchedRule.Name, ev.MatchedRule.ID.Name), trafficToneOK
	}
	ts := &a.fw.traffic
	ver := a.fw.policy.Version + "|" + strconv.FormatInt(ts.logStarted.UnixNano(), 10)
	if ts.evLinkCache == nil || ts.evLinkVer != ver {
		ts.evLinkCache = make(map[uint64]string)
		ts.evLinkVer = ver
	}
	if label, ok := ts.evLinkCache[ev.Seq]; ok {
		if strings.HasPrefix(label, "候选规则") {
			return label, trafficToneInfo
		}
		return label, trafficToneMuted
	}
	label := "原因未知"
	if ev.SourceKind == fw.TrafficSourceSessions {
		label = "仅连接观测"
	}
	if ev.Flow.Direction == fw.Inbound || ev.Flow.Direction == fw.Outbound {
		v := fw.Analyze(a.fw.policy, eventCandidateFlow(ev, ev.Flow.Direction))
		if len(v.Related) > 0 {
			label = fmt.Sprintf("候选规则（%d 项）", len(v.Related))
		}
	}
	if len(ts.evLinkCache) < 4096 {
		ts.evLinkCache[ev.Seq] = label
	}
	if strings.HasPrefix(label, "候选规则") {
		return label, trafficToneInfo
	}
	return label, trafficToneMuted
}

func eventCandidateFlow(ev fw.TrafficAccessEvent, dir string) fw.Flow {
	f := ev.Flow
	f.Direction = dir
	if ev.SourceKind == fw.TrafficSourceSessions {
		return f
	}
	if dir == fw.Inbound {
		f.LocalAddr, f.LocalPort = ev.DstAddr, ev.DstPort
		f.RemoteAddr, f.RemotePort = ev.SrcAddr, ev.SrcPort
	} else {
		f.LocalAddr, f.LocalPort = ev.SrcAddr, ev.SrcPort
		f.RemoteAddr, f.RemotePort = ev.DstAddr, ev.DstPort
	}
	f.Family = trafficIPFamilyOf(firstNonEmptyUI(f.LocalAddr, f.RemoteAddr))
	return f
}

func (a *App) openAccessEventDetail(ev fw.TrafficAccessEvent) {
	s := &a.fw
	// 拷贝一份快照，详情展示的事件字段与后续规则变化无关。
	snap := ev
	if snap.MatchedRule != nil {
		r := fw.CloneRule(*snap.MatchedRule)
		snap.MatchedRule = &r
	}
	policyAtOpen := s.policy.At
	policyVerAtOpen := s.policy.Version
	type candGroup struct {
		title string
		v     fw.Verdict
	}
	var groups []candGroup
	if snap.Flow.Direction == fw.Inbound || snap.Flow.Direction == fw.Outbound {
		groups = append(groups, candGroup{title: "按当前条件匹配（方向明确）", v: fw.Analyze(s.policy, eventCandidateFlow(snap, snap.Flow.Direction))})
	} else {
		groups = append(groups, candGroup{title: "入站假设下的候选（方向未知，仅供参考）", v: fw.Analyze(s.policy, eventCandidateFlow(snap, fw.Inbound))})
		groups = append(groups, candGroup{title: "出站假设下的候选（方向未知，仅供参考）", v: fw.Analyze(s.policy, eventCandidateFlow(snap, fw.Outbound))})
	}
	analyzeAt := time.Now()
	link, _ := a.trafficEventLinkLabel(snap)
	if snap.SourceKind == fw.TrafficSourceSessions {
		link = "仅观测到已建立连接，系统未提供防火墙判定。"
	}
	iface := trafficEventIfaceShort(snap, a.fwTrafficAdapters())

	var detail bool
	dlg := fwDialog{
		Title: "访问事件详情", Width: 640, Drawer: true, Cancel: "关闭",
		Body: func(c *ui.Context) {
			source := firstNonEmptyUI(snap.SourceLabel, trafficShortSourceLabel(snap.SourceKind))
			if snap.EventID != 0 {
				source += fmt.Sprintf("（事件 %d）", snap.EventID)
			}
			fwSummary(c, "clock", trafficResultLabel(snap.Result)+"（"+trafficDirLabel(snap.Flow.Direction)+"）", trafficFullTime(snap.Flow.At)+"   "+source, trafficStatusTone(trafficResultLabel(snap.Result)))
			fwPanel(c, func() {
				trafficKV(c, "程序", firstNonEmptyUI(snap.Flow.Process.Name, snap.Flow.Process.App, "来源未提供")+"  "+firstNonEmptyUI(snap.Flow.Protocol, "协议未知"))
				if snap.SourceKind == fw.TrafficSourceSessions {
					trafficEndpointKV(c, "本地端点", snap.Flow.LocalAddr, snap.Flow.LocalPort)
					trafficEndpointKV(c, "远端端点", snap.Flow.RemoteAddr, snap.Flow.RemotePort)
				} else {
					trafficEndpointKV(c, "源端点", snap.SrcAddr, snap.SrcPort)
					trafficEndpointKV(c, "目的端点", snap.DstAddr, snap.DstPort)
				}
				trafficKV(c, "网卡", iface)
			})
			if s.policy.Version != policyVerAtOpen {
				fwCaption(c, "策略已更新，以下保留打开详情时的分析。查询规则将使用当前策略。")
			}
			ui.Text(c, link).FontSize(bodySize).TextColor(colLabel).Wrap()
			fwMoreButton(c, "判定依据", &detail)
			if !detail {
				return
			}
			zoneName, _ := snap.Flow.At.In(time.Local).Zone()
			fwPanel(c, func() {
				trafficKV(c, "时区 / 精度", zoneName+"  "+firstNonEmptyUI(snap.Precision, "精度未知"))
				if snap.Flow.Process.Path != "" {
					trafficKV(c, "程序路径", snap.Flow.Process.Path)
				}
				trafficKV(c, "进程 ID", trafficPID(snap.Flow.Process.PID))
				trafficKV(c, "发起方", connInitiatorText(snap.Flow.Direction))
				if snap.Flow.Profile != "" {
					trafficKV(c, "配置文件", fwRuleProfileShort(snap.Flow.Profile))
				}
				trafficKV(c, "归属依据", firstNonEmptyUI(snap.Flow.Evidence, "日志字段"))
				if snap.Flow.Process.Problem != "" {
					fwCaption(c, snap.Flow.Process.Problem)
				}
				if snap.FieldNote != "" {
					fwCaption(c, snap.FieldNote)
				}
			})
			fwSectionTitle(c, "规则关联与原因")
			if snap.FilterRTID != "" || snap.FilterKey != "" || snap.FilterName != "" {
				trafficKV(c, "事件筛选器证据", "运行时标识："+firstNonEmptyUI(snap.FilterRTID, "未提供")+"    筛选器键："+firstNonEmptyUI(snap.FilterKey, "未提供")+"\n筛选器名称："+firstNonEmptyUI(snap.FilterName, "未提供"))
			}
			if snap.MatchedRule != nil {
				r := *snap.MatchedRule
				trafficKV(c, "关联可信程度", "已关联 — "+snap.LinkBasis)
				trafficKV(c, "关联时的规则", fmt.Sprintf("%s（%s）\n方向 %s    动作 %s    协议 %s    本地端口 %s    远端地址 %s", firstNonEmptyUI(r.Name, "未命名规则"), fwRuleDash(r.ID.Name), trafficDirLabel(r.Direction), actionText(r.Action), fwRuleProtocolText(r), fwRuleCondition(r, r.LocalPort, "任意", "Filter:port", "LocalPort"), fwRuleCondition(r, r.RemoteAddr, "任意", "Filter:address", "RemoteAddresses")))
			} else if (snap.Flow.Direction == fw.Inbound || snap.Flow.Direction == fw.Outbound) && len(groups) > 0 && len(groups[0].v.Related) > 0 {
				trafficKV(c, "关联可信程度", "候选规则（当前条件匹配，非事件当时确定规则）")
			} else if snap.SourceKind == fw.TrafficSourceSessions {
				trafficKV(c, "关联可信程度", "仅观测到连接，系统未提供防火墙判定")
			} else {
				trafficKV(c, "关联可信程度", "原因未知（无唯一筛选器关联证据；已知的允许/阻止结果单独保留如上）")
			}

			ui.Text(c, fmt.Sprintf("当前规则分析（分析时间 %s，策略采样 %s，版本 %s）", trafficShortTime(analyzeAt), trafficShortTime(policyAtOpen), shortVer(policyVerAtOpen))).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel).Wrap()
			for _, g := range groups {
				ui.Column(c).Gap(4).Padding(6, 8).Background(colSurfaceSubtle).Radius(ctrlRadius).Children(func() {
					ui.Text(c, g.title+fmt.Sprintf("：判定 %s", firstNonEmptyUI(g.v.Summary, "未知"))).FontSize(bodySize - 1).FontWeight(weightMedium).TextColor(colLabel).Wrap()
					if g.v.Reason != "" {
						hint(c, g.v.Reason)
					}
					limit := min(len(g.v.Related), 12)
					for i := 0; i < limit; i++ {
						rel := g.v.Related[i]
						ui.Text(c, fmt.Sprintf("• %s [%s] %s    动作 %s", firstNonEmptyUI(rel.Rule.Name, rel.Rule.ID.Name), rel.Category, firstNonEmptyUI(rel.Reason, ""), actionText(rel.Rule.Action))).FontSize(hintSize).TextColor(colText).Wrap()
					}
					if len(g.v.Related) > limit {
						hint(c, fmt.Sprintf("其余 %d 项可通过下方操作在规则管理中查看。", len(g.v.Related)-limit))
					}
					if len(g.v.Related) == 0 {
						hint(c, "无匹配候选规则。")
					}
				})
			}
		},
		Actions: func(c *ui.Context) {
			if snap.Flow.Direction != fw.Inbound && snap.Flow.Direction != fw.Outbound {
				a.accessDirectionActions(c, snap)
			} else {
				nsTooltip(c, button(c, "规则", 90, func() { a.jumpEventRules(snap, snap.Flow.Direction) }), "关闭详情并进入规则管理查看相关规则")
			}
		},
	}
	a.fwPush(dlg)
}

func shortVer(v string) string {
	if len(v) > 12 {
		return v[:12] + "…"
	}
	if v == "" {
		return "未知"
	}
	return v
}

func (a *App) accessDirectionActions(c *ui.Context, ev fw.TrafficAccessEvent) {
	for _, dir := range []string{fw.Inbound, fw.Outbound} {
		button(c, "按"+trafficDirLabel(dir)+"查规则", fwButtonWidth("按入站查规则"), func() {
			a.jumpEventRules(ev, dir)
		}).Shrink(0)
	}
}

func (a *App) openAccessRules(ev fw.TrafficAccessEvent) {
	if dir := ev.Flow.Direction; dir == fw.Inbound || dir == fw.Outbound {
		a.jumpEventRules(ev, dir)
		return
	}
	a.fwPush(fwDialog{Title: "选择查询方向", Width: 520, Body: func(c *ui.Context) {
		fwCaption(c, "事件未提供方向。请选择要查看的候选规则。")
		fwPanel(c, func() { fwCaption(c, a.trafficEventSourceTooltip(ev)) })
	}, Actions: func(c *ui.Context) { a.accessDirectionActions(c, ev) }})
}

func (a *App) jumpEventRules(ev fw.TrafficAccessEvent, dir string) {
	flow := eventCandidateFlow(ev, dir)
	flow.Process = ev.Flow.Process
	ads := a.fwTrafficAdapters()
	guid, _, _ := a.trafficResolveFlowNIC(flow, ads)
	flow.InterfaceGUID = guid
	summary := fmt.Sprintf("事件    %s %s", trafficDirLabel(dir), firstNonEmptyUI(flow.Protocol, "协议未知"))
	if dir == fw.Inbound && flow.LocalPort != 0 {
		summary += " " + strconv.Itoa(int(flow.LocalPort))
	} else if dir == fw.Outbound && flow.RemotePort != 0 {
		summary += " " + strconv.Itoa(int(flow.RemotePort))
	}
	a.fwCloseAll()
	a.fwRelatedRules([]fw.Flow{flow}, summary)
}
