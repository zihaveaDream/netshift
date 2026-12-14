package ui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/routing"
)

// EgressState is how firmly the system's actual default egress could be
// determined from the routing table and the adapters' interface metrics.
type EgressState string

const (
	EgressUnknown EgressState = "unknown" // the routing table has not been read
	EgressError   EgressState = "error"   // reading the routing table failed
	EgressOK      EgressState = "ok"      // one default route wins on total metric
	EgressTie     EgressState = "tie"     // two or more default routes share the lowest total metric
	EgressMissing EgressState = "missing" // a candidate's adapter, route metric or interface metric is missing
	EgressNone    EgressState = "none"    // the active table has no default route
)

// EgressCandidate is one active default route (0.0.0.0/0) and the metrics
// that rank it. Windows ranks a default route by its route metric plus the
// interface metric of the adapter holding the route's interface address.
type EgressCandidate struct {
	AdapterGUID string
	AdapterName string
	AdapterOK   bool
	InterfaceIP string
	Gateway     string

	RouteMetric     int
	RouteKnown      bool
	InterfaceMetric int
	InterfaceKnown  bool

	Effective      int
	EffectiveKnown bool
	Missing        []string // adapter, route metric, interface metric that could not be read
}

// EgressInfo is the default-egress reading shown by the overview and used by
// the wizard's egress-impact preview. It is always derived from a real route
// table read; unread, missing and tied readings are named rather than guessed.
type EgressInfo struct {
	State       EgressState
	Read        bool
	TableAt     time.Time
	Err         string
	Summary     string
	Candidates  []EgressCandidate
	AdapterGUID string
	AdapterName string
	InterfaceIP string
	Gateway     string
	Effective   int
	Tied        []string
}

// deriveDefaultEgress ranks the active default routes in entries against
// adapters (all adapters, including hidden virtual/VPN ones, because a VPN
// default route is the real egress even when its card is filtered out of the
// overview list).
func deriveDefaultEgress(adapters []netcfg.Adapter, entries []routing.RouteEntry, tableRead bool, tableAt time.Time, readErr error) EgressInfo {
	info := EgressInfo{Read: tableRead, TableAt: tableAt}
	if readErr != nil {
		info.State = EgressError
		info.Err = readErr.Error()
		info.Summary = "读取路由表失败，无法判断系统实际默认出口：" + readErr.Error()
		return info
	}
	if !tableRead {
		info.State = EgressUnknown
		info.Summary = "尚未读取路由表，无法判断系统实际默认出口"
		return info
	}
	for _, e := range entries {
		if e.Persistent || !isDefaultRouteEntry(e) {
			continue
		}
		cand := EgressCandidate{InterfaceIP: strings.TrimSpace(e.Interface), Gateway: strings.TrimSpace(e.Gateway)}
		if ad, ok := adapterByIP(adapters, cand.InterfaceIP); ok {
			cand.AdapterOK = true
			cand.AdapterGUID = ad.GUID
			cand.AdapterName = ad.Name
			if ad.InterfaceMetric.Read {
				cand.InterfaceKnown = true
				cand.InterfaceMetric = ad.InterfaceMetric.Value
			}
		}
		// route print 的活动表已包含接口跃点；拆出路由自身的跃点用于展示。
		if m, err := strconv.Atoi(strings.TrimSpace(e.Metric)); err == nil && m >= cand.InterfaceMetric && cand.InterfaceKnown {
			cand.RouteKnown = true
			cand.RouteMetric = m - cand.InterfaceMetric
			if ad, ok := adapterByIP(adapters, cand.InterfaceIP); ok {
				if raw, known := ad.GatewayMetrics[cand.Gateway]; known && raw != cand.RouteMetric {
					cand.RouteKnown = false
					cand.Missing = append(cand.Missing, "路由表与网卡读数不一致，请刷新")
				}
			}
		}
		if !cand.AdapterOK {
			cand.Missing = append(cand.Missing, "网卡")
		}
		if !cand.RouteKnown {
			cand.Missing = append(cand.Missing, "路由跃点")
		}
		if cand.AdapterOK && !cand.InterfaceKnown {
			cand.Missing = append(cand.Missing, "接口跃点")
		}
		if len(cand.Missing) == 0 {
			cand.EffectiveKnown = true
			cand.Effective = cand.RouteMetric + cand.InterfaceMetric
		}
		info.Candidates = append(info.Candidates, cand)
	}
	if len(info.Candidates) == 0 {
		info.State = EgressNone
		info.Summary = "路由表没有活动默认路由（0.0.0.0/0）"
		return info
	}
	var missing []string
	for _, c := range info.Candidates {
		if !c.EffectiveKnown {
			missing = append(missing, candidateName(c)+" 缺少"+strings.Join(c.Missing, "、"))
		}
	}
	if len(missing) > 0 {
		info.State = EgressMissing
		info.Summary = "默认出口无法综合判断（信息缺失）：" + strings.Join(missing, "；")
		return info
	}
	min := info.Candidates[0].Effective
	for _, c := range info.Candidates[1:] {
		if c.Effective < min {
			min = c.Effective
		}
	}
	var winners []EgressCandidate
	for _, c := range info.Candidates {
		if c.Effective == min {
			winners = append(winners, c)
		}
	}
	if len(winners) > 1 {
		info.State = EgressTie
		info.Effective = min
		for _, c := range winners {
			info.Tied = append(info.Tied, candidateName(c))
		}
		parts := make([]string, 0, len(winners))
		for _, c := range winners {
			parts = append(parts, candidateSummary(c))
		}
		info.Summary = fmt.Sprintf("默认出口并列（总跃点相同 %d）：%s", min, strings.Join(parts, "；"))
		return info
	}
	w := winners[0]
	info.State = EgressOK
	info.AdapterGUID = w.AdapterGUID
	info.AdapterName = w.AdapterName
	info.InterfaceIP = w.InterfaceIP
	info.Gateway = w.Gateway
	info.Effective = w.Effective
	info.Summary = "系统实际默认出口：" + candidateSummary(w)
	return info
}

func isDefaultRouteEntry(e routing.RouteEntry) bool {
	return strings.TrimSpace(e.Dest) == routing.DefaultDest && strings.TrimSpace(e.Mask) == routing.DefaultMask
}

func adapterByIP(adapters []netcfg.Adapter, ip string) (netcfg.Adapter, bool) {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return netcfg.Adapter{}, false
	}
	var match netcfg.Adapter
	found := false
	for _, ad := range adapters {
		for _, a := range ad.IPv4 {
			if strings.TrimSpace(a) == ip {
				if found {
					return netcfg.Adapter{}, false
				}
				match, found = ad, true
				break
			}
		}
	}
	return match, found
}

func candidateName(c EgressCandidate) string {
	switch {
	case c.AdapterOK && c.AdapterName != "":
		return fmt.Sprintf("网卡 [%s] 接口 %s 经 %s", c.AdapterName, c.InterfaceIP, c.Gateway)
	case c.InterfaceIP != "":
		return fmt.Sprintf("接口 %s 经 %s", c.InterfaceIP, c.Gateway)
	default:
		return "经 " + c.Gateway
	}
}

func candidateSummary(c EgressCandidate) string {
	return fmt.Sprintf("%s（路由跃点 %d + 接口跃点 %d = 总跃点 %d）", candidateName(c), c.RouteMetric, c.InterfaceMetric, c.Effective)
}

// RoleOf says what part ad plays in the system's default egress, without
// guessing when the reading is incomplete or tied.
func (e EgressInfo) RoleOf(ad netcfg.Adapter) string {
	same := func(guid, name string) bool {
		if ad.GUID != "" && guid != "" {
			return model.NormalizeGUID(ad.GUID) == model.NormalizeGUID(guid)
		}
		return ad.Name != "" && ad.Name == name
	}
	switch e.State {
	case EgressOK:
		if same(e.AdapterGUID, e.AdapterName) {
			return "系统默认出口"
		}
		return "非默认出口"
	case EgressTie:
		for _, c := range e.Candidates {
			if c.EffectiveKnown && c.Effective == e.Effective && same(c.AdapterGUID, c.AdapterName) {
				return "默认出口并列"
			}
		}
		return "非默认出口"
	case EgressMissing:
		for _, c := range e.Candidates {
			if !c.EffectiveKnown && same(c.AdapterGUID, c.AdapterName) {
				return "默认出口无法判断（信息缺失）"
			}
		}
		return "非默认出口"
	case EgressUnknown:
		return "默认出口未判断（未读取路由表）"
	case EgressError:
		return "默认出口未判断（读取失败）"
	case EgressNone:
		return "无默认路由"
	}
	return "非默认出口"
}

// GatewayMetricInfo is one gateway's route and interface metrics as read.
type GatewayMetricInfo struct {
	Address         string
	RouteMetric     int
	RouteKnown      bool
	RouteNote       string
	InterfaceMetric int
	InterfaceKnown  bool
	Effective       int
	EffectiveKnown  bool
}

// gatewayMetricFor reads the route metric of the default route through gw on
// ad from the table entries, falling back to the adapter's own gateway-metric
// reading only when the table has no matching entry. Conflicting entries are
// reported as unknown rather than guessed; the interface metric is included
// so the effective total is visible.
func gatewayMetricFor(ad netcfg.Adapter, entries []routing.RouteEntry, tableRead bool, gw string) GatewayMetricInfo {
	gw = strings.TrimSpace(gw)
	info := GatewayMetricInfo{Address: gw}
	if ad.InterfaceMetric.Read {
		info.InterfaceKnown = true
		info.InterfaceMetric = ad.InterfaceMetric.Value
	}
	seen := map[int]bool{}
	if tableRead {
		for _, e := range entries {
			if e.Persistent || !isDefaultRouteEntry(e) || strings.TrimSpace(e.Gateway) != gw {
				continue
			}
			if _, ok := adapterIPMatch(ad, strings.TrimSpace(e.Interface)); !ok {
				continue
			}
			if m, err := strconv.Atoi(strings.TrimSpace(e.Metric)); err == nil && info.InterfaceKnown && m >= info.InterfaceMetric {
				seen[m-info.InterfaceMetric] = true
			}
		}
	}
	switch {
	case len(seen) == 1:
		for m := range seen {
			if raw, known := ad.GatewayMetrics[gw]; known && raw != m {
				info.RouteNote = "路由表与网卡读数不一致，请刷新"
				return info
			}
			info.RouteKnown = true
			info.RouteMetric = m
		}
		info.RouteNote = "路由表"
	case len(seen) > 1:
		info.RouteNote = "多条默认路由跃点不一致"
	default:
		if ad.GatewayMetrics != nil {
			if m, ok := ad.GatewayMetrics[gw]; ok {
				info.RouteKnown = true
				info.RouteMetric = m
				if tableRead {
					info.RouteNote = "网卡读取"
				} else {
					info.RouteNote = "网卡读取（未读取路由表）"
				}
			}
		}
		if !info.RouteKnown {
			info.RouteNote = "未读取"
		}
	}
	if info.RouteKnown && info.InterfaceKnown {
		info.EffectiveKnown = true
		info.Effective = info.RouteMetric + info.InterfaceMetric
	}
	return info
}

func adapterIPMatch(ad netcfg.Adapter, ip string) (string, bool) {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return "", false
	}
	for _, a := range ad.IPv4 {
		if strings.TrimSpace(a) == ip {
			return ip, true
		}
	}
	return "", false
}

// GatewayLine renders one gateway with its metrics, calling out what could
// not be read instead of showing a zero as if it were known.
func GatewayLine(ad netcfg.Adapter, entries []routing.RouteEntry, tableRead bool, gw string) string {
	m := gatewayMetricFor(ad, entries, tableRead, gw)
	var b strings.Builder
	b.WriteString(gw)
	if m.RouteKnown {
		fmt.Fprintf(&b, " · 路由跃点 %d", m.RouteMetric)
	} else {
		fmt.Fprintf(&b, " · 路由跃点缺失（%s）", m.RouteNote)
	}
	if m.InterfaceKnown {
		fmt.Fprintf(&b, " · 接口跃点 %d", m.InterfaceMetric)
	} else {
		b.WriteString(" · 接口跃点缺失")
	}
	if m.EffectiveKnown {
		fmt.Fprintf(&b, " · 合计 %d", m.Effective)
	} else {
		b.WriteString(" · 合计未知")
	}
	return b.String()
}

// PresetMatch is one saved preset that looks like ad, with why it matched.
type PresetMatch struct {
	Name     string
	Location string
	Reason   string
}

// matchAdapterPresets finds saved profiles matching ad by adapter name or by
// any shared address. Adapter-name matching is case-insensitive and trimmed;
// address matching compares every configured address on both sides.
func matchAdapterPresets(ad netcfg.Adapter, profiles []model.Profile) []PresetMatch {
	name := strings.TrimSpace(ad.Name)
	var out []PresetMatch
	seen := map[string]bool{}
	add := func(p model.Profile, reasons []string) {
		if strings.TrimSpace(p.Name) == "" || seen[p.Name] {
			return
		}
		seen[p.Name] = true
		out = append(out, PresetMatch{Name: strings.TrimSpace(p.Name), Location: strings.TrimSpace(p.Location), Reason: strings.Join(reasons, "、")})
	}
	for _, p := range profiles {
		var reasons []string
		if name != "" && strings.EqualFold(strings.TrimSpace(p.Adapter), name) {
			reasons = append(reasons, "网卡名")
		}
		if profilesShareAddress(p, ad) {
			reasons = append(reasons, "地址")
		}
		if len(reasons) > 0 {
			add(p, reasons)
		}
	}
	return out
}

func profilesShareAddress(p model.Profile, ad netcfg.Adapter) bool {
	for _, pip := range p.IPv4 {
		pip = strings.TrimSpace(pip)
		if pip == "" {
			continue
		}
		for _, aip := range ad.IPv4 {
			if pip == strings.TrimSpace(aip) {
				return true
			}
		}
	}
	return false
}

// PresetNamesText lists matching presets for display.
func PresetNamesText(matches []PresetMatch) string {
	if len(matches) == 0 {
		return "无匹配预设"
	}
	parts := make([]string, 0, len(matches))
	for _, m := range matches {
		s := m.Name
		if m.Location != "" {
			s += "（" + m.Location + "）"
		}
		s += " [" + m.Reason + "]"
		parts = append(parts, s)
	}
	return strings.Join(parts, "、")
}

// adapterIPLines lists every IPv4 address with its mask; a missing mask is
// called out rather than hidden.
func adapterIPLines(ad netcfg.Adapter) []string {
	if len(ad.IPv4) == 0 {
		return []string{"无 IPv4 地址"}
	}
	out := make([]string, 0, len(ad.IPv4))
	for i, ip := range ad.IPv4 {
		ip = strings.TrimSpace(ip)
		mask := ""
		if i < len(ad.Masks) {
			mask = strings.TrimSpace(ad.Masks[i])
		}
		if ip == "" {
			continue
		}
		if mask == "" {
			out = append(out, ip+"（掩码缺失）")
			continue
		}
		out = append(out, ip+"/"+mask)
	}
	if len(out) == 0 {
		return []string{"无 IPv4 地址"}
	}
	return out
}

// adapterDNSLines returns the DNS source and server addresses, marking an
// unread source as missing instead of implying automatic.
func adapterDNSLines(ad netcfg.Adapter) (source, servers string, missing bool) {
	if ad.DNSMode.Known() {
		source = ad.DNSMode.String()
	} else {
		source = "未知（来源缺失）"
		missing = true
	}
	list := ad.DNS
	if len(ad.DNSMode.Servers) > 0 {
		list = ad.DNSMode.Servers
	}
	clean := make([]string, 0, len(list))
	for _, d := range list {
		if d = strings.TrimSpace(d); d != "" {
			clean = append(clean, d)
		}
	}
	if len(clean) == 0 {
		servers = "无地址"
	} else {
		servers = strings.Join(clean, ", ")
	}
	return source, servers, missing
}

// compareField is one row of an adapter's overview and of the two-adapter
// comparison table. Missing marks a value that could not be read, as opposed
// to one that is genuinely absent (for example no configured gateway).
type compareField struct {
	Label   string
	Value   string
	Missing bool
}

// adapterOverviewFields builds every displayed overview field for ad so the
// card and the comparison table agree on values and on what is missing.
func adapterOverviewFields(ad netcfg.Adapter, profiles []model.Profile, entries []routing.RouteEntry, tableRead bool, egress EgressInfo) []compareField {
	identity := []string{}
	if strings.TrimSpace(ad.Name) != "" {
		identity = append(identity, ad.Name)
	}
	identityMissing := false
	if strings.TrimSpace(ad.GUID) != "" {
		identity = append(identity, "GUID "+ad.GUID)
	} else {
		identity = append(identity, "GUID 缺失")
		identityMissing = true
	}
	if strings.TrimSpace(ad.MAC) != "" {
		identity = append(identity, "MAC "+ad.MAC)
	}
	if ad.Index > 0 {
		identity = append(identity, fmt.Sprintf("接口索引 %d", ad.Index))
	}
	status := ad.Status()
	if ad.Up {
		status += " · 已启用"
	} else {
		status += " · 已断开"
	}
	if sp := ad.SpeedLabel(); sp != "" {
		status += " · " + sp
	}
	desc := ad.TypeLabel()
	if d := strings.TrimSpace(ad.Description); d != "" {
		desc += " · " + d
	}
	ipLines := adapterIPLines(ad)
	ipMissing := false
	for _, line := range ipLines {
		if strings.Contains(line, "掩码缺失") {
			ipMissing = true
		}
	}
	dnsSource, dnsServers, dnsMissing := adapterDNSLines(ad)
	dnsValue := dnsSource + "：" + dnsServers
	var gwValues []string
	gwMissing := false
	if len(ad.Gateways) == 0 {
		gwValues = append(gwValues, "无网关")
	}
	for _, gw := range ad.Gateways {
		if strings.TrimSpace(gw) == "" {
			continue
		}
		m := gatewayMetricFor(ad, entries, tableRead, gw)
		line := GatewayLine(ad, entries, tableRead, gw)
		gwValues = append(gwValues, line)
		if !m.RouteKnown || !m.InterfaceKnown || !m.EffectiveKnown {
			gwMissing = true
		}
	}
	if len(gwValues) == 0 {
		gwValues = append(gwValues, "无网关")
	}
	metricValue := ad.InterfaceMetric.String()
	metricMissing := !ad.InterfaceMetric.Read
	role := egress.RoleOf(ad)
	roleMissing := egress.State == EgressMissing || egress.State == EgressUnknown || egress.State == EgressError
	matches := matchAdapterPresets(ad, profiles)
	return []compareField{
		{Label: "网卡与身份", Value: strings.Join(identity, " · "), Missing: identityMissing},
		{Label: "类型与描述", Value: desc},
		{Label: "连接状态", Value: status},
		{Label: "全部 IP/掩码", Value: strings.Join(ipLines, "；"), Missing: ipMissing},
		{Label: "DNS 来源与地址", Value: dnsValue, Missing: dnsMissing},
		{Label: "网关", Value: strings.Join(gwValues, "；"), Missing: gwMissing},
		{Label: "接口跃点", Value: metricValue, Missing: metricMissing},
		{Label: "默认出口角色", Value: role, Missing: roleMissing},
		{Label: "匹配预设", Value: PresetNamesText(matches)},
	}
}

// overviewCopyText is the full plain-text summary copied for one adapter.
func overviewCopyText(ad netcfg.Adapter, profiles []model.Profile, entries []routing.RouteEntry, tableRead bool, egress EgressInfo) string {
	var b strings.Builder
	for _, f := range adapterOverviewFields(ad, profiles, entries, tableRead, egress) {
		label := f.Label
		if f.Missing {
			label += "（含缺失项）"
		}
		fmt.Fprintf(&b, "%s：%s\n", label, f.Value)
	}
	fmt.Fprintf(&b, "默认出口：%s\n", egress.Summary)
	if !egress.TableAt.IsZero() {
		fmt.Fprintf(&b, "路由表读取时间：%s\n", egress.TableAt.Format("2006-01-02 15:04:05"))
	}
	return b.String()
}
