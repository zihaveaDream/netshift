package ui

import (
	"context"
	"errors"
	"net/netip"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	fw "netshift/internal/firewall"
)

// trafficPortBinding 是端口汇总行中的一条实际套接字绑定。
type trafficPortBinding struct {
	Flow     fw.Flow
	Family   string
	IP       string
	Loopback bool
	Wildcard bool
}

type trafficPortGroup struct {
	Key          string
	Process      fw.Process
	Protocol     string
	LocalPort    uint16
	Bindings     []trafficPortBinding
	HasV4        bool
	HasV6        bool
	HasV4Any     bool
	HasV6Any     bool
	HasV4Loop    bool
	HasV6Loop    bool
	AllAddrsText string
}

type trafficConnRow struct {
	Key         string
	Flow        fw.Flow
	StateText   string
	Released    bool
	IsUDP       bool
	ObservedAt  time.Time
	DirEvidence string
	NICGUID     string
	NICName     string
	NICByAddr   bool
}

type trafficUDPEntry struct {
	Flow   fw.Flow
	SeenAt time.Time
}

type trafficConnDetailState struct {
	key         string
	flow        fw.Flow
	stateText   string
	dirEvidence string
	nicName     string
	nicByAddr   bool
	observedAt  time.Time
	ended       bool
	endedAt     time.Time
}

// fwTrafficState 由公共工作区嵌入；所有字段只在 UI 线程读写，后台线程结果经
// postAffectingIf 回到 UI 线程并校验视图上下文与序号后才合并。
type fwTrafficState struct {
	adapters    []fw.Adapter
	adaptersErr string

	ports          []trafficPortGroup
	portsAt        time.Time
	portDeadline   time.Time
	portsErr       string
	portsMissing   []string
	portsLoading   bool
	portsLoadCtx   context.Context
	portsAgain     bool
	portsSerial    uint64
	quickCheckSeq  uint64
	quickCheckStop context.CancelFunc

	conns        []trafficConnRow
	icons        connIconCache
	connChanges  []connChange
	connsAt      time.Time
	connsErr     string
	connsMissing []string
	connsLoading bool
	connsLoadCtx context.Context
	connsAgain   bool
	connsSerial  uint64
	paused       bool
	pausedAt     time.Time
	udpTrack     map[string]trafficUDPEntry
	connDetails  map[*trafficConnDetailState]bool

	// 网卡、绑定、身份或策略发生变化时刷新判定，普通定时重读复用结果。
	nicCacheVer string
	nicCache    map[string]trafficNICVerdict
	listeners   *fw.ListenerIndex

	logSources     []fw.TrafficAccessSourceStatus
	logProbing     bool
	logProbeSeq    uint64
	logProbeErr    string
	logProbeDone   bool
	logOpenErr     string
	logOpening     bool
	logEnabled     bool
	logKind        string
	logPath        string
	logMon         *fw.TrafficAccessMonitor
	logCancel      context.CancelFunc
	logGen         uint64
	logSeq         uint64
	logEvents      []fw.TrafficAccessEvent // 发生时间升序，最多 2000 条
	logEvicted     uint64
	logDropped     uint64
	logOverrun     uint64
	logParseFail   uint64
	logGaps        uint64
	logPrevStats   fw.TrafficAccessStats
	logLastAt      time.Time
	logLastEvent   time.Time
	logInterrupt   time.Time
	logInterrupted string
	logGapNotes    []string
	logAllowOK     bool
	logDenyOK      bool
	logStarted     time.Time

	logFilterKey string
	logFiltered  []fw.TrafficAccessEvent
	evLinkVer    string
	evLinkCache  map[uint64]string
}

func (a *App) fwTrafficAdapters() []fw.Adapter {
	ts := &a.fw.traffic
	var out []fw.Adapter
	byGUID := make(map[string]int)
	byIndex := make(map[int]int)
	for _, pa := range a.fw.policy.Adapters {
		merged := pa
		merged.GUID = trafficCanonGUID(pa.GUID)
		idx := len(out)
		out = append(out, merged)
		if g := trafficNormGUID(pa.GUID); g != "" {
			byGUID[g] = idx
		}
		if pa.Index != 0 {
			byIndex[pa.Index] = idx
		}
	}
	for _, ba := range ts.adapters {
		i := -1
		if g := trafficNormGUID(ba.GUID); g != "" {
			if k, ok := byGUID[g]; ok {
				i = k
			}
		}
		if i < 0 && ba.Index != 0 && trafficNormGUID(ba.GUID) == "" {
			if k, ok := byIndex[ba.Index]; ok {
				i = k
			}
		}
		if i < 0 {
			i = len(out)
			cp := ba
			cp.GUID = trafficCanonGUID(ba.GUID)
			out = append(out, cp)
			if g := trafficNormGUID(cp.GUID); g != "" {
				byGUID[g] = i
			}
			if ba.Index != 0 {
				byIndex[ba.Index] = i
			}
			continue
		}
		// 地址迁移后不把旧地址并入新采样，更不能按复用的索引换绑 GUID。
		if trafficNormGUID(ba.GUID) == "" {
			out[i].Problem = "网卡 GUID 待确认"
			continue
		}
		out[i].Addresses = append([]string(nil), ba.Addresses...)
		out[i].Up = ba.Up
		out[i].Index, out[i].IPv6Index = ba.Index, ba.IPv6Index
	}
	return out
}

// 策略目录保留离线网卡供旧规则反查；流量页面只列出当前可使用的接口。
// 已取到实时快照时，旧策略中的同名、同索引记录不能替代原 GUID。
func (a *App) fwConnectedAdapters() []fw.Adapter {
	live := a.fw.traffic.adapters
	present := make(map[string]bool, len(live))
	for _, ad := range live {
		present[trafficNormGUID(ad.GUID)] = true
	}
	seen := make(map[string]bool)
	var connected []fw.Adapter
	for _, ad := range a.fwTrafficAdapters() {
		id := trafficNormGUID(ad.GUID)
		if id == "" || seen[id] || (live != nil && !present[id]) || !ad.Up || ad.Kind == "回环" {
			continue
		}
		for _, raw := range ad.Addresses {
			ip, err := netip.ParseAddr(raw)
			if err != nil || ip.IsUnspecified() || ip.IsLoopback() || ip.IsMulticast() {
				continue
			}
			connected = append(connected, ad)
			seen[id] = true
			break
		}
	}
	// 优先展示 Windows 已返回活动配置文件的接口；保留在用的虚拟机和 VPN 网络。
	sort.SliceStable(connected, func(i, j int) bool {
		x, y := connected[i], connected[j]
		if (len(x.Profiles) > 0) != (len(y.Profiles) > 0) {
			return len(x.Profiles) > 0
		}
		return x.Kind != "虚拟网卡" && y.Kind == "虚拟网卡"
	})
	return connected
}

func (a *App) fwRefreshTraffic(ctx context.Context, tab int) {
	if ctx == nil || ctx.Err() != nil || a.isClosed() {
		return
	}
	switch tab {
	case fwPorts:
		a.refreshTrafficPorts(ctx)
	case fwConnections:
		a.refreshTrafficConns(ctx)
	}
}

func (a *App) fwStopTraffic() {
	ts := &a.fw.traffic
	ts.logProbeSeq++
	ts.logProbing = false
	a.stopTrafficAccessSession(true)
	ts.portsSerial++
	ts.connsSerial++
	ts.portsLoading = false
	ts.connsLoading = false
	ts.icons = connIconCache{}
	ts.paused = false
	ts.connDetails = nil
}

func (a *App) refreshTrafficPorts(ctx context.Context) {
	s := &a.fw
	ts := &s.traffic
	if ts.portsLoading && ts.portsLoadCtx == ctx {
		ts.portsAgain = true
		return
	}
	if s.viewCtx != ctx && ctx != s.ctx {
		return
	}
	// 同一视图合并未完成的刷新；跨视图换代时序号递增，旧任务结果与标志一律不再生效。
	ts.portsLoading = true
	ts.portsLoadCtx = ctx
	ts.portsAgain = false
	ts.portsSerial++
	serial := ts.portsSerial
	view := a.fwView()
	viewCtx := ctx
	go func() {
		cctx, cancel := context.WithTimeout(viewCtx, 12*time.Second)
		defer cancel()
		flows, ads, sockErr, adErr := fw.ListListenerSnapshot(cctx)
		a.postAffectingIf([]string{"main"}, func() bool {
			t := &s.traffic
			if serial != t.portsSerial {
				// 已被新视图或更新任务取代：不触碰新任务的 loading/again 标志。
				return false
			}
			t.portsLoading = false
			if viewCtx.Err() != nil {
				t.portsAgain = false
				return false
			}
			if t.portsAgain && viewCtx == s.viewCtx && a.fwView() == view && a.fw.tab == fwPorts {
				// 慢于定时周期时仍发布本轮有效结果，合并的重读放在发布之后。
				defer a.refreshTrafficPorts(viewCtx)
			}
			t.portsErr = ""
			t.portsMissing = nil
			if adErr != nil || !reflect.DeepEqual(t.adapters, ads) {
				t.nicCache = nil
			}
			if adErr != nil {
				t.adaptersErr = adErr.Error()
			} else {
				t.adapters = ads
				t.adaptersErr = ""
			}
			if sockErr != nil {
				var pe *fw.TrafficPartialError
				if errors.As(sockErr, &pe) {
					t.portsMissing = append([]string(nil), pe.Missing...)
					t.portsErr = sockErr.Error()
					t.ports = mergePartialPortGroups(t.ports, flows, t.portsMissing)
					if len(t.ports) > 0 || len(pe.Missing) < 4 {
						t.portsAt = time.Now()
					}
				} else {
					// 完全失败：保留旧样本与最后成功时间，标为已过期。
					t.portsErr = sockErr.Error()
					return true
				}
			} else {
				t.ports = buildTrafficPortGroups(flows)
				t.portsAt = time.Now()
			}
			if s.viewCtx != viewCtx || a.fwView() != view {
				return false
			}
			present := make(map[string]bool, len(t.ports))
			for _, g := range t.ports {
				present[g.Key] = true
			}
			if sockErr == nil && viewCtx.Err() == nil && a.fw.tab == fwPorts && view.portHold == nil {
				view.CheckCurrent(present)
			}
			return true
		})
	}()
}

func (a *App) refreshTrafficConns(ctx context.Context) {
	s := &a.fw
	ts := &s.traffic
	if ts.paused {
		a.loadConnIcons(ctx)
		return
	}
	if ts.connsLoading && ts.connsLoadCtx == ctx {
		ts.connsAgain = true
		return
	}
	if s.viewCtx != ctx && ctx != s.ctx {
		return
	}
	continuous := ts.connsLoadCtx == ctx && ts.connsErr == "" && !ts.connsAt.IsZero()
	ts.connsLoading = true
	ts.connsLoadCtx = ctx
	ts.connsAgain = false
	ts.connsSerial++
	serial := ts.connsSerial
	view := a.fwView()
	viewCtx := ctx
	go func() {
		cctx, cancel := context.WithTimeout(viewCtx, 12*time.Second)
		defer cancel()
		obs, sockErr := fw.ListSocketSnapshot(cctx)
		ads, adErr := fw.ListTrafficAdapters(cctx)
		a.postAffectingIf([]string{"main"}, func() bool {
			t := &s.traffic
			if serial != t.connsSerial {
				return false
			}
			t.connsLoading = false
			if viewCtx.Err() != nil {
				t.connsAgain = false
				return false
			}
			if t.paused {
				return false // 暂停后禁止迟到样本改写冻结表格
			}
			if t.connsAgain && viewCtx == s.viewCtx && a.fwView() == view && a.fw.tab == fwConnections {
				defer a.refreshTrafficConns(viewCtx)
			}
			t.connsErr = ""
			t.connsMissing = nil
			if adErr != nil || !reflect.DeepEqual(t.adapters, ads) {
				t.nicCache = nil
			}
			if adErr != nil {
				t.adaptersErr = adErr.Error()
			} else {
				t.adapters = ads
				t.adaptersErr = ""
			}
			mergedAds := a.fwTrafficAdapters()
			now := time.Now()
			if sockErr != nil {
				var pe *fw.TrafficPartialError
				if errors.As(sockErr, &pe) {
					t.connsMissing = append([]string(nil), pe.Missing...)
					t.connsErr = sockErr.Error()
				} else {
					t.connsErr = sockErr.Error()
					return true // 完全失败保留旧样本，底部显示已过期
				}
			}
			// 先清理超过 30 秒没有新通信证据的 UDP 观测。
			for k, e := range t.udpTrack {
				if now.Sub(e.SeenAt) > 30*time.Second {
					delete(t.udpTrack, k)
				}
			}
			var rows []trafficConnRow
			seenRow := make(map[string]bool)
			for _, o := range obs {
				if o.LocalOnly {
					continue // TCP 监听与单纯 UDP 绑定留在端口管理
				}
				f := o.Flow
				dirEvidence := f.Evidence
				if d, basis := a.correlateTCPDirectionLockedUI(f, now); d != "" {
					if f.Direction != "" && f.Direction != d {
						f.Direction, dirEvidence = "", "握手信息与安全日志方向不一致"
					} else if f.Direction == "" {
						f.Direction, dirEvidence = d, basis
					}
				}
				guid, name, byAddr := a.trafficResolveFlowNIC(f, mergedAds)
				key := f.ObjectKey
				if key == "" {
					key = trafficFlowLocalKey(f)
				}
				if seenRow[key] {
					continue
				}
				seenRow[key] = true
				rows = append(rows, trafficConnRow{
					Key: key, Flow: f, StateText: o.StateText, Released: o.State == 1 || o.State == 11 || o.State == 12,
					DirEvidence: dirEvidence, NICGUID: guid, NICName: name, NICByAddr: byAddr,
				})
			}
			// 有近期通信证据的 UDP 观测（按实际对端分别列出）。
			for _, e := range t.udpTrack {
				f := e.Flow
				guid, name, byAddr := a.trafficResolveFlowNIC(f, mergedAds)
				key := f.ObjectKey
				if key == "" {
					key = trafficFlowLocalKey(f)
				}
				if seenRow[key] {
					continue
				}
				seenRow[key] = true
				rows = append(rows, trafficConnRow{
					Key: key, Flow: f, IsUDP: true,
					StateText:   "UDP 通信观测",
					ObservedAt:  f.At,
					DirEvidence: trafficFirstText(f.Evidence, "访问事件给出方向证据"),
					NICGUID:     guid, NICName: name, NICByAddr: byAddr,
				})
			}
			sort.Slice(rows, func(i, j int) bool {
				if rows[i].Flow.LocalPort != rows[j].Flow.LocalPort {
					return rows[i].Flow.LocalPort < rows[j].Flow.LocalPort
				}
				if rows[i].Flow.Protocol != rows[j].Flow.Protocol {
					return rows[i].Flow.Protocol < rows[j].Flow.Protocol
				}
				if rows[i].Flow.RemoteAddr != rows[j].Flow.RemoteAddr {
					return rows[i].Flow.RemoteAddr < rows[j].Flow.RemoteAddr
				}
				if rows[i].Flow.RemotePort != rows[j].Flow.RemotePort {
					return rows[i].Flow.RemotePort < rows[j].Flow.RemotePort
				}
				return rows[i].Key < rows[j].Key
			})
			byKey := make(map[string]trafficConnRow, len(rows))
			present := make(map[string]bool, len(rows))
			for _, r := range rows {
				byKey[r.Key] = r
				present[r.Key] = true
			}
			// 只对连续的完整样本计算变化，首次进入、恢复显示或来源缺失时重建基线。
			if continuous && sockErr == nil {
				t.recordConnChanges(rows, byKey, now)
			} else {
				t.connChanges = nil
			}
			t.conns, t.connsAt = rows, now
			a.loadConnIcons(viewCtx)
			// 已打开的连接详情跟随存活样本；连接消失后保留最后样本并标「已结束」。
			for d := range t.connDetails {
				if d == nil || d.ended {
					continue
				}
				if r, ok := byKey[d.key]; ok && !r.Released && connIdentity(&r) == connIdentity(&trafficConnRow{Flow: d.flow}) {
					d.flow = r.Flow
					d.stateText = r.StateText
					d.dirEvidence = r.DirEvidence
					d.nicName = r.NICName
					d.nicByAddr = r.NICByAddr || r.Flow.InterfaceInferred
					d.observedAt = r.ObservedAt
				} else if !t.connsErrOnlyPartial() {
					d.ended = true
					d.endedAt = now
				}
			}
			if sockErr == nil && viewCtx == s.viewCtx && a.fwView() == view && a.fw.tab == fwConnections {
				view.CheckCurrent(present)
			}
			return true
		})
	}()
}

func (t *fwTrafficState) connsErrOnlyPartial() bool {
	return len(t.connsMissing) > 0
}

// correlateTCPDirectionLockedUI 将 TCP 套接字快照与已开启日志中的 5156 事件按
// 协议、两端地址与端口、PID 和近期时间唯一关联。证据冲突或缺失时保持未知。
func (a *App) correlateTCPDirectionLockedUI(f fw.Flow, now time.Time) (string, string) {
	ts := &a.fw.traffic
	if !ts.logEnabled || !f.Process.Identified() || len(ts.logEvents) == 0 {
		return "", ""
	}
	var matched *fw.Flow
	for i := len(ts.logEvents) - 1; i >= 0; i-- {
		ev := ts.logEvents[i]
		age := now.Sub(ev.Flow.At)
		if age > 5*time.Minute || age < -5*time.Second {
			continue
		}
		if ev.SourceKind != fw.TrafficSourceSecurity || ev.EventID != 5156 || ev.Result != fw.Allow ||
			ev.Flow.Protocol != fw.TCP || (ev.Flow.Direction != fw.Inbound && ev.Flow.Direction != fw.Outbound) {
			continue
		}
		if ev.Flow.LocalPort != f.LocalPort || ev.Flow.RemotePort != f.RemotePort {
			continue
		}
		if !trafficSameIPLoose(ev.Flow.LocalAddr, f.LocalAddr) || !trafficSameIPLoose(ev.Flow.RemoteAddr, f.RemoteAddr) {
			continue
		}
		if !ev.Flow.Process.Identified() || f.Process.PID != ev.Flow.Process.PID ||
			!f.Process.Started.Equal(ev.Flow.Process.Started) || !strings.EqualFold(f.Process.Path, ev.Flow.Process.Path) {
			continue
		}
		if matched != nil {
			return "", "多条建立事件符合条件，方向未知"
		}
		matched = &ev.Flow
	}
	if matched != nil {
		return matched.Direction, "5156 允许事件与协议、两端端点、进程实例及时间唯一关联（" + matched.At.Local().Format("15:04:05") + "）"
	}
	return "", ""
}

func (a *App) trafficResolveFlowNIC(f fw.Flow, ads []fw.Adapter) (guid, name string, byAddr bool) {
	if ip, err := netip.ParseAddr(f.LocalAddr); err == nil && ip.Unmap().IsLoopback() {
		return "", "本机回环", false
	}
	if f.InterfaceGUID != "" {
		g := trafficNormGUID(f.InterfaceGUID)
		for _, ad := range ads {
			if trafficNormGUID(ad.GUID) == g && g != "" {
				return trafficCanonGUID(ad.GUID), ad.Name, f.InterfaceInferred
			}
		}
		// 原接口已经消失时，不把复用同一地址的新接口当作原接口。
		return "", "原网卡已移除或待核实", false
	}
	// 仅能依据本地地址推断网卡时标注“按地址推断”；多条路径可选时返回未知。
	lip := trafficStripZone(f.LocalAddr)
	if lip == "" {
		return "", "未知", false
	}
	owners := make(map[string]fw.Adapter)
	for _, ad := range ads {
		for _, s := range ad.Addresses {
			if trafficStripZone(s) == lip {
				owners[trafficNormGUID(ad.GUID)] = ad
				break
			}
		}
	}
	if len(owners) == 1 {
		for _, ad := range owners {
			return trafficCanonGUID(ad.GUID), ad.Name, true
		}
	}
	return "", "未知", false
}

func trafficSameIPLoose(a, b string) bool {
	a, b = trafficStripZone(a), trafficStripZone(b)
	if a == "" || b == "" {
		return false
	}
	return strings.EqualFold(a, b) || a == b
}

func trafficFirstText(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func trafficFlowLocalKey(f fw.Flow) string {
	return strings.Join([]string{
		f.Protocol, f.LocalAddr, strconv.Itoa(int(f.LocalPort)), f.RemoteAddr, strconv.Itoa(int(f.RemotePort)),
		strconv.FormatUint(uint64(f.Process.PID), 10), f.Process.Started.Format(time.RFC3339Nano),
	}, "|")
}
