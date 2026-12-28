package firewall

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"
)

// 访问日志来源标识。仅作为内存元数据，不写盘、不进入快照。
const (
	TrafficSourceSecurity = "security"
	TrafficSourceTextLog  = "textlog"
	TrafficSourceSessions = "tcp-sessions"
	TrafficEstablished    = "established"
)

// TrafficSocketObservation 是一条套接字观测。LocalOnly 表示 TCP 监听或 UDP 本地绑定
// （没有固定对端）；false 表示有远端端点的活动 TCP 会话。方向只在有明确证据时给出。
type TrafficSocketObservation struct {
	Flow      Flow
	State     uint32
	StateText string
	LocalOnly bool
	ScopeID   uint32 // IPv6 套接字的作用域索引（0 表示无作用域）
}

// TrafficPartialError 表示部分协议或地址族读取失败，但仍带有可用的其他部分数据。
type TrafficPartialError struct {
	Missing []string
	Causes  []string
}

func (e *TrafficPartialError) Error() string {
	return strings.Join(e.Causes, "；")
}

// ListSocketSnapshot 读取宿主机当前 TCP（v4/v6）与 UDP（v4/v6）套接字。
// 若部分地址族或协议读取失败，返回已读取的部分及 *TrafficPartialError。
func ListSocketSnapshot(ctx context.Context) ([]TrafficSocketObservation, error) {
	return collectTrafficSockets(ctx, true)
}

// ListListeners 返回当前 TCP 监听套接字与 UDP 本地绑定端点。
// 部分来源失败时同时返回已读取部分和错误，调用方不得把部分数据当作全集。
func ListListeners(ctx context.Context) ([]Flow, error) {
	flows, _, err, _ := ListListenerSnapshot(ctx)
	return flows, err
}

// ListListenerSnapshot 用同一批网卡数据计算地址归属并绘制端口页。
// 网卡错误也计入套接字的部分失败，保留 ListListeners 的错误语义。
func ListListenerSnapshot(ctx context.Context) (flows []Flow, adapters []Adapter, socketErr, adapterErr error) {
	adapters, adapterErr = listTrafficAdaptersImpl(ctx)
	obs, socketErr := collectListenerSockets(ctx, adapters, adapterErr)
	flows = make([]Flow, 0, len(obs))
	for _, o := range obs {
		if o.LocalOnly {
			flows = append(flows, o.Flow)
		}
	}
	return flows, adapters, socketErr, adapterErr
}

// ListTrafficAdapters 读取当前接口 GUID、名称、状态与 IPv4/IPv6 地址。
func ListTrafficAdapters(ctx context.Context) ([]Adapter, error) {
	return listTrafficAdaptersImpl(ctx)
}

// RecheckFlow 复核进程实例身份（PID、启动时间、映像路径）、套接字仍存在及接口归属。
// 任一条件不满足或进程信息不完整时返回具体原因，绝不退化为“所有程序”。
func RecheckFlow(ctx context.Context, f Flow) error {
	return recheckFlowImpl(ctx, f)
}

// TrafficAccessSourceStatus 描述某类现有访问事件来源的只读检测结果。
type TrafficAccessSourceStatus struct {
	Kind           string
	Name           string
	Path           string
	AllowAvailable bool
	DenyAvailable  bool
	AllowReason    string
	DenyReason     string
	Readable       bool
	Problem        string
	AuditDetail    string
	LastChecked    time.Time
}

func (s TrafficAccessSourceStatus) AnyAvailable() bool {
	return s.Readable && (s.Kind == TrafficSourceSessions || s.AllowAvailable || s.DenyAvailable)
}

// TrafficAccessEvent 保存一条事件当时的原始字段快照。Flow.At 为事件发生时间，永不改写。
// Src*/Dst* 为日志原始源/目的端点；仅当方向明确时 Flow 的 Local/Remote 才有值。
type TrafficAccessEvent struct {
	Seq           uint64
	Flow          Flow
	Result        string // Allow / Block / TrafficEstablished（仅连接观测）/ ""（未知）
	SourceKind    string
	SourceLabel   string
	EventID       uint32
	SrcAddr       string
	DstAddr       string
	SrcPort       uint16
	DstPort       uint16
	InterfaceText string
	ProfileText   string
	FilterRTID    string
	FilterName    string
	FilterKey     string
	MatchedRule   *Rule
	LinkBasis     string
	Precision     string
	FieldNote     string
}

// TrafficAccessStats 是监视器的累计运行统计。Dropped 为投递队列溢出丢失，Overrun 为
// 读取前已被覆盖的条数，ParseFailed 为解析失败条数，Gaps 为断点/中断次数。
type TrafficAccessStats struct {
	Cursor      uint64
	Received    uint64
	Dropped     uint64
	Overrun     uint64
	ParseFailed uint64
	Gaps        uint64
	LastEventAt time.Time
	LastReadOK  time.Time
	LastError   string
	GapNotes    []string
}

// FormatTrafficEndpoint 格式化端点，IPv6 地址自动带方括号；缺失字段显示未知而不是空串。
func FormatTrafficEndpoint(addr string, port uint16) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		if port != 0 {
			return fmt.Sprintf("未知地址:%d", port)
		}
		return "未知"
	}
	if a, err := netip.ParseAddr(addr); err == nil {
		if port != 0 {
			return netip.AddrPortFrom(a, port).String()
		}
		return a.String()
	}
	if port != 0 {
		return fmt.Sprintf("%s:%d", addr, port)
	}
	return addr
}

// TrafficProtocolFromNumber 把系统日志协议号转为共享协议常量。
func TrafficProtocolFromNumber(n uint32) string {
	switch n {
	case 6:
		return TCP
	case 17:
		return UDP
	case 1:
		return ICMPv4
	case 58:
		return ICMPv6
	}
	return ""
}

// TrafficTCPStateText 返回面向用户的 TCP 状态中文说明。
func TrafficTCPStateText(state uint32) string {
	switch state {
	case 1:
		return "已关闭"
	case 2:
		return "监听中"
	case 3:
		return "连接中（SYN-SENT）"
	case 4:
		return "正在握手（SYN-RCVD）"
	case 5:
		return "已建立"
	case 6, 7:
		return "关闭中（FIN-WAIT）"
	case 8:
		return "关闭等待（CLOSE-WAIT）"
	case 9, 10:
		return "关闭中"
	case 11:
		return "等待回收（TIME-WAIT）"
	case 12:
		return "正在释放"
	default:
		return fmt.Sprintf("状态 %d", state)
	}
}

// TrafficDirectionFromSecurity 解析安全日志 5156/5157 的 Direction 字段。
// Windows 原始 XML 中为 %%14592（入站）或 %%14593（出站）；无法识别时返回空串（未知）。
func TrafficDirectionFromSecurity(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "%%14592", "inbound", "in":
		return Inbound
	case "%%14593", "outbound", "out":
		return Outbound
	}
	return ""
}

type trafficEventXMLData struct {
	Name  string `xml:"Name,attr"`
	Value string `xml:",chardata"`
}

type trafficEventXMLDoc struct {
	System struct {
		EventID     uint32 `xml:"EventID"`
		TimeCreated struct {
			SystemTime string `xml:"SystemTime,attr"`
		} `xml:"TimeCreated"`
	} `xml:"System"`
	EventData struct {
		Data []trafficEventXMLData `xml:"Data"`
	} `xml:"EventData"`
}

func trafficParseUint32(s string) (uint32, bool) {
	s = strings.TrimSpace(s)
	if n, err := strconv.ParseUint(s, 10, 32); err == nil {
		return uint32(n), true
	}
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
		if n, err := strconv.ParseUint(s[2:], 16, 32); err == nil {
			return uint32(n), true
		}
	}
	return 0, false
}

// ParseTrafficSecurityXML 仅解析判断访问所需的事件元数据字段，忽略正文与无关字段。
// 应用路径取事件当时的 Application 字段（原始 NT 路径，由调用方转换为 Win32 路径）。
func ParseTrafficSecurityXML(xmlText string) (TrafficAccessEvent, error) {
	var doc trafficEventXMLDoc
	if err := xml.Unmarshal([]byte(xmlText), &doc); err != nil {
		return TrafficAccessEvent{}, fmt.Errorf("事件 XML 解析失败：%w", err)
	}
	if doc.System.EventID != 5156 && doc.System.EventID != 5157 {
		return TrafficAccessEvent{}, fmt.Errorf("非连接审计事件（ID=%d）", doc.System.EventID)
	}
	fields := make(map[string]string, len(doc.EventData.Data))
	for _, d := range doc.EventData.Data {
		if _, exists := fields[d.Name]; !exists {
			fields[d.Name] = strings.TrimSpace(d.Value)
		}
	}
	at := time.Now()
	precision := "系统时间（事件到达时间兜底）"
	if ts := strings.TrimSpace(doc.System.TimeCreated.SystemTime); ts != "" {
		parsed, err := time.Parse(time.RFC3339Nano, ts)
		if err != nil {
			return TrafficAccessEvent{}, fmt.Errorf("事件时间解析失败：%w", err)
		}
		at = parsed
		precision = "系统事件时间（秒）"
		if i := strings.IndexByte(ts, '.'); i >= 0 {
			j := i + 1
			for j < len(ts) && ts[j] >= '0' && ts[j] <= '9' {
				j++
			}
			fracDigits := min(max(j-i-1, 1), 9)
			precision = fmt.Sprintf("文件时间格式（小数秒位 %d 位）", fracDigits)
		}
	}
	result := ""
	if doc.System.EventID == 5156 {
		result = Allow
	} else {
		result = Block
	}
	direction := TrafficDirectionFromSecurity(fields["Direction"])
	proto := ""
	if raw := fields["Protocol"]; raw != "" {
		if n, err := strconv.ParseUint(raw, 10, 32); err == nil {
			proto = TrafficProtocolFromNumber(uint32(n))
		}
	}
	var pid uint32
	if n, ok := trafficParseUint32(fields["ProcessId"]); ok {
		pid = n
	}
	srcAddr, dstAddr := trafficNormalizeEventIP(fields["SourceAddress"]), trafficNormalizeEventIP(fields["DestAddress"])
	srcPort := trafficParseEventPort(fields["SourcePort"])
	dstPort := trafficParseEventPort(fields["DestPort"])
	rawApp := fields["Application"]
	procName := ""
	if rawApp != "" {
		parts := strings.Split(strings.ReplaceAll(rawApp, "/", `\`), `\`)
		procName = parts[len(parts)-1]
	}
	flow := Flow{
		Process:   Process{PID: pid, Path: rawApp, Name: procName},
		Direction: direction,
		Protocol:  proto,
		At:        at,
		Evidence:  fmt.Sprintf("安全日志事件 %d", doc.System.EventID),
	}
	var notes []string
	if direction == Inbound {
		flow.LocalAddr, flow.LocalPort = dstAddr, dstPort
		flow.RemoteAddr, flow.RemotePort = srcAddr, srcPort
	} else if direction == Outbound {
		flow.LocalAddr, flow.LocalPort = srcAddr, srcPort
		flow.RemoteAddr, flow.RemotePort = dstAddr, dstPort
	} else {
		notes = append(notes, "方向字段未识别，本地与远端归属保留未知")
	}
	flow.Family = trafficFamilyOfIP(trafficFirstNonEmpty(flow.LocalAddr, srcAddr))
	ev := TrafficAccessEvent{
		Flow:        flow,
		Result:      result,
		SourceKind:  TrafficSourceSecurity,
		SourceLabel: "Windows 安全日志",
		EventID:     doc.System.EventID,
		SrcAddr:     srcAddr, DstAddr: dstAddr,
		SrcPort: srcPort, DstPort: dstPort,
		FilterRTID: fields["FilterRTID"],
		Precision:  precision,
	}
	if rawApp == "" {
		notes = append(notes, "事件未提供程序路径字段")
	}
	if proto == "" {
		notes = append(notes, "协议号未识别")
	}
	ev.FieldNote = strings.Join(notes, "；")
	return ev, nil
}

func trafficNormalizeEventIP(s string) string {
	s = strings.TrimSpace(s)
	if a, err := netip.ParseAddr(s); err == nil {
		return a.String()
	}
	return s
}

func trafficParseEventPort(s string) uint16 {
	n, err := strconv.ParseUint(strings.TrimSpace(s), 10, 16)
	if err != nil {
		return 0
	}
	return uint16(n)
}

func trafficFamilyOfIP(s string) string {
	a, err := netip.ParseAddr(s)
	if err != nil {
		return ""
	}
	if a.Is4() {
		return IPv4
	}
	return IPv6
}

func trafficFirstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// ParseTrafficFirewallLine 按 pfirewall 日志 #Fields 表头解析一行。
// 文本日志缺少进程与规则标识；除非日志自身带 direction 列，方向保持未知。
func ParseTrafficFirewallLine(line string, fields []string) (TrafficAccessEvent, bool) {
	if len(fields) == 0 || strings.HasPrefix(strings.TrimSpace(line), "#") {
		return TrafficAccessEvent{}, false
	}
	parts := strings.Fields(line)
	if len(parts) != len(fields) {
		return TrafficAccessEvent{}, false
	}
	col := make(map[string]string, len(fields))
	for i, name := range fields {
		col[strings.ToLower(strings.TrimSpace(name))] = parts[i]
	}
	at, err := time.ParseInLocation("2006-01-02 15:04:05", col["date"]+" "+col["time"], time.Local)
	if err != nil {
		return TrafficAccessEvent{}, false
	}
	result := ""
	switch strings.ToUpper(col["action"]) {
	case "ALLOW":
		result = Allow
	case "DROP", "BLOCK", "DENY":
		result = Block
	}
	proto := ""
	if n, err := strconv.ParseUint(col["protocol"], 10, 32); err == nil {
		proto = TrafficProtocolFromNumber(uint32(n))
	} else {
		switch strings.ToUpper(col["protocol"]) {
		case "TCP":
			proto = TCP
		case "UDP":
			proto = UDP
		}
	}
	srcAddr := trafficNormalizeEventIP(col["src-ip"])
	dstAddr := trafficNormalizeEventIP(col["dst-ip"])
	srcPort, dstPort := trafficParseEventPort(col["src-port"]), trafficParseEventPort(col["dst-port"])
	direction := ""
	switch strings.ToLower(col["direction"]) {
	case "in", "inbound":
		direction = Inbound
	case "out", "outbound":
		direction = Outbound
	}
	flow := Flow{
		Direction: direction,
		Protocol:  proto,
		At:        at,
		Evidence:  "Windows 防火墙文本日志（不含进程与规则标识）",
	}
	notes := []string{"文本日志不含进程标识"}
	if direction == Inbound {
		flow.LocalAddr, flow.LocalPort = dstAddr, dstPort
		flow.RemoteAddr, flow.RemotePort = srcAddr, srcPort
	} else if direction == Outbound {
		flow.LocalAddr, flow.LocalPort = srcAddr, srcPort
		flow.RemoteAddr, flow.RemotePort = dstAddr, dstPort
	} else {
		notes = append(notes, "方向未知（未从端口或地址推断）")
	}
	flow.Family = trafficFamilyOfIP(trafficFirstNonEmpty(flow.LocalAddr, srcAddr))
	return TrafficAccessEvent{
		Flow:        flow,
		Result:      result,
		SourceKind:  TrafficSourceTextLog,
		SourceLabel: "防火墙文本日志",
		SrcAddr:     srcAddr, DstAddr: dstAddr,
		SrcPort: srcPort, DstPort: dstPort,
		ProfileText: col["profile"],
		Precision:   "秒（日志文本时间）",
		FieldNote:   strings.Join(notes, "；"),
	}, true
}

// MergeTrafficAccessEvents 按发生时间升序合并并保留最近 limit 条，返回被淘汰的条数。
func MergeTrafficAccessEvents(dst, batch []TrafficAccessEvent, limit int) ([]TrafficAccessEvent, uint64) {
	if len(batch) == 0 {
		return dst, 0
	}
	all := make([]TrafficAccessEvent, 0, len(dst)+len(batch))
	all = append(all, dst...)
	all = append(all, batch...)
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].Flow.At.Equal(all[j].Flow.At) {
			return all[i].Seq < all[j].Seq
		}
		return all[i].Flow.At.Before(all[j].Flow.At)
	})
	if limit <= 0 || len(all) <= limit {
		return all, 0
	}
	n := len(all) - limit
	out := make([]TrafficAccessEvent, limit)
	copy(out, all[n:])
	return out, uint64(n)
}

// MatchTrafficAccessRule 仅在筛选器信息能唯一指向当前读取的策略对象时标记“已关联”。
// 规则快照在此刻冻结；后续改名、删除或恢复不改写已保存的事件字段。
func MatchTrafficAccessRule(ev *TrafficAccessEvent, p Policy) {
	if ev == nil || ev.MatchedRule != nil || ev.LinkBasis != "" {
		return
	}
	// 事件早于这份策略或来源不完整时，当前匹配只能作为候选。
	if ev.Flow.At.IsZero() || p.At.IsZero() || ev.Flow.At.Before(p.At) || len(p.Missing) != 0 {
		return
	}
	rid := strings.TrimSpace(ev.FilterRTID)
	rtNum := uint64(0)
	if rid != "" {
		rtNum, _ = strconv.ParseUint(rid, 10, 64)
	}
	key := strings.ToLower(strings.Trim(ev.FilterKey, "{}"))
	seen := make(map[string]bool)
	var hits []Rule
	var bases []string
	addCandidate := func(r Rule) {
		if seen[r.Key()] {
			return
		}
		matched := false
		basis := ""
		for k, v := range r.Extra {
			lk := strings.ToLower(k)
			if rtNum != 0 && (strings.Contains(lk, "filterrtid") || strings.Contains(lk, "filterid")) {
				if v == rid || v == strconv.FormatUint(rtNum, 10) {
					matched = true
					basis = "运行时筛选器 ID 精确匹配"
				}
			}
			if key != "" && strings.Contains(lk, "filterkey") && strings.EqualFold(strings.Trim(v, "{}"), key) {
				matched = true
				basis = "WFP 筛选器键匹配"
			}
		}
		if matched && r.ID.Valid() && r.Instance != "" {
			seen[r.Key()] = true
			hits = append(hits, r)
			bases = append(bases, basis)
		}
	}
	for _, r := range p.ActiveRules {
		addCandidate(r)
	}
	if len(hits) == 1 {
		if copied, err := Clone(hits[0]); err == nil {
			r := copied
			ev.MatchedRule = &r
			ev.LinkBasis = "FilterRTID/筛选器信息唯一指向当时的策略（" + bases[0] + "）"
		}
	}
}
