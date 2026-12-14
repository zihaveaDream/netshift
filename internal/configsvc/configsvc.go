// Package configsvc verifies that Windows took a configuration: it compares
// what the adapter list reads back with what a request asked for, field by
// field and only within the scope the write changed, and waits for the state
// to settle. It writes nothing itself; the write is netcfg's, the status bar
// is the UI's.
package configsvc

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"netshift/internal/model"
	"netshift/internal/netcfg"
)

// Scope is the set of fields a write changes, and so the set the read-back
// compares. A page that edits only DNS leaves the address and the gateways
// alone, and the read-back must not fault the adapter for them. ScopeMetric
// is 1<<4 as agreed with 2E's snapshot scope.
type Scope uint8

const (
	ScopeMode      Scope = 1 << iota // the address mode: automatic or manual
	ScopeAddresses                   // every IP/mask pair
	ScopeGateways                    // the gateway addresses (with their metrics when set)
	ScopeDNS                         // the DNS servers, in order, and their source
	ScopeMetric                      // the interface metric
)

// Mode is what a write asks of a setting, 2A's model.Mode: keep it as it
// is (out of the plan's scope), make it automatic, or set it by hand. A
// Target never carries ModeLegacy: its constructors resolve a request's
// modes first (Request.ResolveAddress, ResolveDNS, ResolveMetric), so a
// field the request keeps is left out of the scope instead of being read
// as "automatic" or as an empty list.
type Mode = model.Mode

const (
	ModeKeep   = model.ModeKeep   // not in scope: left as it is
	ModeAuto   = model.ModeAuto   // automatic (DHCP, or Windows-computed)
	ModeManual = model.ModeManual // set by hand
)

// modeLabel names the mode the way the status bar shows it.
func modeLabel(m Mode) string {
	switch m {
	case ModeAuto:
		return "自动获取"
	case ModeManual:
		return "手动"
	case ModeKeep:
		return "保持"
	}
	return "未解析"
}

// addressLabel names an address mode the way the main window does.
func addressLabel(m Mode) string {
	switch m {
	case ModeAuto:
		return "自动获取"
	case ModeManual:
		return "静态"
	}
	return modeLabel(m)
}

// Target is what a write asked Windows to set, reduced to what the adapter
// list can read back, and the scope: the fields the write changes. Fields
// outside the scope are kept and never compared. The list reads the address
// mode (DHCP), the DNS source (DNSMode), the interface metric
// (InterfaceMetric) and the default-route metric of each gateway
// (GatewayMetrics); a reading that was not taken is reported as unverified
// rather than as a match.
type Target struct {
	Adapter     string
	DHCP        bool     // = AddressMode == ModeAuto, the address mode as the list reads it
	AddressMode Mode     // what the write asks of the addressing, when ScopeMode is set
	IPv4        []string // with Masks, pair by pair, when ScopeAddresses is set
	Masks       []string
	Gateways    []model.Gateway     // addresses, when ScopeGateways is set; a metric > 0 is compared through GatewayMetrics
	DNS         []string            // servers in order, when ScopeDNS is set and DNSMode is ModeManual (possibly none: static with no server)
	DNSAuto     bool                // = DNSMode == ModeAuto
	DNSMode     Mode                // what the write asks of the DNS, when ScopeDNS is set
	Metric      model.MetricSetting // the interface metric the write sets, when ScopeMetric is set; its Effective() is Auto or Manual
	Scope       Scope
}

// FullTarget is the read-back target of netcfg.Apply, field by field as the
// request's modes decide: the address mode, the addresses with their
// gateways when manual, the DNS servers and their source, and the interface
// metric. A request that keeps everything gives an empty scope, which no
// write may run; a manual DNS with no server is a manual target with an
// empty list, never automatic.
func FullTarget(r netcfg.Request) Target {
	t := Target{Adapter: r.Adapter}
	t.setAddress(r.ResolveAddress(), r.IPv4, r.Masks, r.Gateways)
	t.setDNS(r.ResolveDNS(), r.DNS)
	if m := r.ResolveMetric(); m != ModeKeep {
		t.Scope |= ScopeMetric
		t.Metric = model.MetricSetting{Mode: m, Value: r.InterfaceMetric.Value}
	}
	return t
}

// setAddress sets the addressing part of the target: the mode (keep
// included, so the target never carries an unresolved mode), and for a
// manual one the addresses with their gateways.
func (t *Target) setAddress(mode Mode, ips, masks []string, gateways []model.Gateway) {
	t.AddressMode, t.DHCP = mode, mode == ModeAuto
	switch mode {
	case ModeAuto:
		t.Scope |= ScopeMode
	case ModeManual:
		t.Scope |= ScopeMode | ScopeAddresses | ScopeGateways
		t.IPv4, t.Masks = cleanAll(ips), cleanAll(masks)
		t.Gateways = append([]model.Gateway(nil), gateways...)
	}
}

// setDNS sets the DNS part of the target: automatic compares the source
// only, manual the servers in order and the source, keep nothing.
func (t *Target) setDNS(mode Mode, servers []string) {
	t.DNSMode, t.DNSAuto = mode, mode == ModeAuto
	switch mode {
	case ModeAuto:
		t.Scope |= ScopeDNS
	case ModeManual:
		t.Scope |= ScopeDNS
		t.DNS = cleanAll(servers)
	}
}

// AddressTarget is the target of netcfg.ApplyAddresses: the address mode,
// the addresses and the gateways they carry; DNS and the metric are not
// touched (kept).
func AddressTarget(r netcfg.Request) Target {
	t := Target{Adapter: r.Adapter, DNSMode: ModeKeep}
	t.setAddress(r.ResolveAddress(), r.IPv4, r.Masks, r.Gateways)
	return t
}

// GatewayTarget is the target of netcfg.ApplyGateways: the gateway addresses
// only, in any order (Windows orders them by metric), with the metric of
// each when the request sets one; addressing, DNS and the metric are kept.
func GatewayTarget(adapter string, gateways []model.Gateway) Target {
	return Target{Adapter: adapter, AddressMode: ModeKeep, DNSMode: ModeKeep,
		Gateways: append([]model.Gateway(nil), gateways...), Scope: ScopeGateways}
}

// DNSTarget is the target of netcfg.ApplyDNS under its legacy semantics
// (SetDNSCommands: no servers means source=dhcp): the DNS page, which does
// not record a mode, applies as it always did. Addressing and the metric
// are kept.
func DNSTarget(adapter string, servers []string) Target {
	return DNSTargetMode(adapter, (model.Profile{DNS: servers}).EffectiveDNSMode(), servers)
}

// DNSTargetMode is the target of a DNS write with an explicit mode: manual
// sets the servers in order (none at all for an empty list), automatic
// hands them to DHCP.
func DNSTargetMode(adapter string, mode Mode, servers []string) Target {
	t := Target{Adapter: adapter, AddressMode: ModeKeep}
	t.setDNS(mode, servers)
	return t
}

// comparable reports whether any field in scope is one the adapter list
// always carries: the address mode, a manual address list, the gateway
// addresses, a manual DNS list. The DNS source and the metrics depend on a
// reading the sample may not hold; a target with only those is sampled
// once and judged on what the sample says, not polled for a reading that
// is not there.
func (t Target) comparable() bool {
	if t.Scope&(ScopeMode|ScopeAddresses) != 0 {
		return true
	}
	if t.Scope&ScopeGateways != 0 && len(t.Gateways) > 0 {
		return true
	}
	if t.Scope&ScopeDNS != 0 && t.DNSMode == ModeManual {
		return true
	}
	return false
}

func cleanAll(vs []string) []string {
	var out []string
	for _, v := range vs {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// Field names the compared aspect, for the report.
type Field string

const (
	FieldMode          Field = "模式"
	FieldAddress       Field = "地址"
	FieldGateway       Field = "网关"
	FieldGatewayMetric Field = "网关跃点数"
	FieldDNSSource     Field = "DNS 来源"
	FieldDNS           Field = "DNS"
	FieldMetric        Field = "跃点数"
)

// State is what the read-back says about one field.
type State int

const (
	StateMatch   State = iota // the adapter lists the field as asked
	StateDiffer               // the adapter lists something else
	StateUnknown              // the list does not expose the field, so nothing can be said
	StateSkipped              // outside the write's scope, not looked at
)

// String names the state for reports.
func (s State) String() string {
	switch s {
	case StateMatch:
		return "符合"
	case StateDiffer:
		return "不符"
	case StateUnknown:
		return "未验证"
	default:
		return "未改动"
	}
}

// Item is one field's comparison.
type Item struct {
	Field  Field
	Target string // what was asked, rendered
	Actual string // what the adapter lists, rendered
	State  State
	Detail string // why it differs or cannot be verified
}

// Diff is the comparison of one sample against a target.
type Diff struct {
	Items []Item
}

// counts tallies the items by state.
func (d Diff) counts() (matched, differed, unknown, skipped int) {
	for _, it := range d.Items {
		switch it.State {
		case StateMatch:
			matched++
		case StateDiffer:
			differed++
		case StateUnknown:
			unknown++
		default:
			skipped++
		}
	}
	return
}

// Compared is how many fields the read-back could judge.
func (d Diff) Compared() int {
	m, df, _, _ := d.counts()
	return m + df
}

// AllMatch reports whether every compared field matches and at least one was
// compared: the state a wait accepts as settled.
func (d Diff) AllMatch() bool {
	m, df, _, _ := d.counts()
	return m > 0 && df == 0
}

// HasChanges reports whether any compared field differs: the write would
// change something, so it is worth running.
func (d Diff) HasChanges() bool {
	_, df, _, _ := d.counts()
	return df > 0
}

// Unverified renders the fields the adapter list cannot expose, in order,
// each with what was asked of it.
func (d Diff) Unverified() []string {
	var out []string
	for _, it := range d.Items {
		if it.State != StateUnknown {
			continue
		}
		s := string(it.Field)
		if it.Target != "" {
			s += " " + it.Target
		}
		out = append(out, s)
	}
	return out
}

// unverifiedDetail renders the same fields with why each cannot be read.
func (d Diff) unverifiedDetail() string {
	var parts []string
	for _, it := range d.Items {
		if it.State != StateUnknown {
			continue
		}
		s := string(it.Field)
		if it.Target != "" {
			s += " " + it.Target
		}
		if it.Detail != "" {
			s += "（" + it.Detail + "）"
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, "、")
}

// Differences renders the items that differ, for the status bar and the
// change preview.
func (d Diff) Differences() string {
	var parts []string
	for _, it := range d.Items {
		if it.State != StateDiffer {
			continue
		}
		actual := it.Actual
		if actual == "" {
			actual = "无"
		}
		target := it.Target
		if target == "" {
			target = "无"
		}
		s := fmt.Sprintf("%s 目标 %s，当前 %s", it.Field, target, actual)
		// The detail adds what the two values do not already say: an extra
		// address has no target, a missing one no actual; a wrong mask shows
		// in the actual.
		if it.Detail != "" && (it.Target == "" || it.Actual == "") {
			s += "（" + it.Detail + "）"
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, "；")
}

// matched renders what the sample confirmed, grouped by field, for the
// status bar of a verified write. The DNS source, the interface metric and
// a gateway's metric are confirmed under their own names.
func (d Diff) matched() string {
	var parts []string
	for _, f := range []Field{FieldMetric, FieldMode, FieldAddress, FieldGateway, FieldGatewayMetric, FieldDNS, FieldDNSSource} {
		var vals []string
		for _, it := range d.Items {
			if it.Field != f || it.State != StateMatch {
				continue
			}
			switch f {
			case FieldDNSSource:
				vals = append(vals, "DNS "+it.Target)
			case FieldGatewayMetric:
				vals = append(vals, "网关跃点 "+it.Target)
			case FieldMetric:
				vals = append(vals, "跃点数 "+it.Target)
			default:
				vals = append(vals, it.Target)
			}
		}
		if len(vals) == 0 {
			continue
		}
		if f == FieldMode {
			parts = append(parts, vals[0])
			continue
		}
		if f == FieldDNSSource || f == FieldGatewayMetric || f == FieldMetric {
			// These carry their own name already.
			parts = append(parts, vals...)
			continue
		}
		if f == FieldGateway || f == FieldDNS {
			// "无" on both sides is a match, but not something to boast about.
			if vals = without(vals, "无"); len(vals) == 0 {
				continue
			}
		}
		parts = append(parts, string(f)+" "+strings.Join(vals, ", "))
	}
	return strings.Join(parts, "；")
}

func without(vals []string, drop string) []string {
	var out []string
	for _, v := range vals {
		if v != drop {
			out = append(out, v)
		}
	}
	return out
}

type ipMask struct{ ip, mask string }

// normalizeIPv4 returns s in the dotted form the adapter list uses, or s
// trimmed when it does not parse (a target the write already accepted still
// compares, and shows, as it was written).
func normalizeIPv4(s string) string {
	s = strings.TrimSpace(s)
	if ip := net.ParseIP(s); ip != nil && ip.To4() != nil {
		return ip.To4().String()
	}
	return s
}

func pairs(ips, masks []string) []ipMask {
	out := make([]ipMask, 0, len(ips))
	for i, ip := range ips {
		mask := ""
		if i < len(masks) {
			mask = masks[i]
		}
		out = append(out, ipMask{normalizeIPv4(ip), normalizeIPv4(mask)})
	}
	return out
}

func (p ipMask) String() string { return p.ip + "/" + p.mask }

func joinOr(vals []string, or string) string {
	if len(vals) == 0 {
		return or
	}
	return strings.Join(vals, ", ")
}

// Compare matches live against target, field by field, within target's scope.
// Addresses compare as a set of IP/mask pairs (Windows lists them in its own
// order), gateways as a set (Windows orders them by metric), DNS servers in
// order (the request fixes their indexes). Fields the list does not expose
// come out as StateUnknown, fields outside the scope as StateSkipped.
func Compare(target Target, live netcfg.Adapter) Diff {
	var d Diff
	if target.Scope&ScopeMode != 0 {
		item := Item{Field: FieldMode, Target: addressLabel(target.AddressMode), Actual: addressLabel(boolMode(live.DHCP))}
		if target.AddressMode == boolMode(live.DHCP) {
			item.State = StateMatch
		} else {
			item.State = StateDiffer
		}
		d.Items = append(d.Items, item)
	} else {
		d.Items = append(d.Items, Item{Field: FieldMode, State: StateSkipped})
	}

	if target.Scope&ScopeAddresses != 0 {
		want := pairs(target.IPv4, target.Masks)
		have := pairs(live.IPv4, live.Masks)
		inHave := make(map[ipMask]bool, len(have))
		for _, p := range have {
			inHave[p] = true
		}
		wantedIP := make(map[string]bool, len(want))
		for _, p := range want {
			wantedIP[p.ip] = true
			item := Item{Field: FieldAddress, Target: p.String(), Actual: p.String()}
			switch {
			case inHave[p]:
				item.State = StateMatch
			case hasIP(have, p.ip):
				item.State, item.Actual, item.Detail = StateDiffer, liveMaskOf(have, p.ip), "掩码不同"
			default:
				item.State, item.Actual = StateDiffer, ""
			}
			d.Items = append(d.Items, item)
		}
		var extra []string
		for _, p := range have {
			if !wantedIP[p.ip] {
				extra = append(extra, p.String())
			}
		}
		if len(extra) > 0 {
			d.Items = append(d.Items, Item{Field: FieldAddress, Actual: strings.Join(extra, ", "), State: StateDiffer,
				Detail: fmt.Sprintf("多出 %d 个地址", len(extra))})
		}
	} else {
		d.Items = append(d.Items, Item{Field: FieldAddress, State: StateSkipped})
	}

	if target.Scope&ScopeGateways != 0 {
		var want []string
		for _, g := range target.Gateways {
			if addr := strings.TrimSpace(g.Addr); addr != "" {
				want = append(want, normalizeIPv4(addr))
			}
		}
		have := make([]string, 0, len(live.Gateways))
		for _, g := range live.Gateways {
			if g = strings.TrimSpace(g); g != "" {
				have = append(have, normalizeIPv4(g))
			}
		}
		item := Item{Field: FieldGateway, Target: joinOr(want, "无"), Actual: joinOr(have, "无")}
		switch {
		case sameSet(want, have):
			item.State = StateMatch
		case len(want) == 0 && len(have) > 0:
			item.State, item.Detail = StateDiffer, "目标无网关"
		default:
			item.State = StateDiffer
			if missing := missingFrom(want, have); len(missing) > 0 {
				item.Detail = "缺少 " + strings.Join(missing, ", ")
			}
			if extra := missingFrom(have, want); len(extra) > 0 {
				if item.Detail != "" {
					item.Detail += "，"
				}
				item.Detail += "多出 " + strings.Join(extra, ", ")
			}
		}
		d.Items = append(d.Items, item)
		if sameSet(want, have) && item.State == StateMatch {
			// The addresses agree; their metrics count when the request set
			// them and the list read them (a missing reading is unknown, 0 is
			// a value like any other).
			for _, g := range target.Gateways {
				addr := strings.TrimSpace(g.Addr)
				if addr == "" || g.Metric <= 0 {
					continue
				}
				gm, read := gatewayMetricOf(live, addr)
				mi := Item{Field: FieldGatewayMetric, Target: fmt.Sprintf("%s|%d", addr, g.Metric), Actual: metricOrUnknown(read, gm)}
				switch {
				case !read:
					mi.State, mi.Detail = StateUnknown, "网关跃点数未读取"
				case gm == g.Metric:
					mi.State = StateMatch
				default:
					mi.State = StateDiffer
				}
				d.Items = append(d.Items, mi)
			}
		}
	} else {
		d.Items = append(d.Items, Item{Field: FieldGateway, State: StateSkipped})
	}

	if target.Scope&ScopeMetric != 0 {
		want := target.Metric.Effective()
		lm := live.InterfaceMetric
		item := Item{Field: FieldMetric, Target: metricSettingLabel(target.Metric), Actual: lm.String()}
		switch {
		case !lm.Read:
			item.State, item.Detail = StateUnknown, "接口跃点数未读取"
		case want == ModeManual && lm.Automatic == netcfg.No && lm.Value == target.Metric.Value:
			item.State = StateMatch
		case want == ModeManual && lm.Automatic == netcfg.Unknown && lm.Value == target.Metric.Value:
			item.State, item.Detail = StateUnknown, "接口跃点的自动/手动来源未读取"
		case want == ModeAuto && lm.Automatic == netcfg.Yes:
			item.State = StateMatch
		case want == ModeAuto && lm.Automatic == netcfg.Unknown:
			item.State, item.Detail = StateUnknown, "接口跃点的自动/手动来源未读取"
		default:
			item.State = StateDiffer
		}
		d.Items = append(d.Items, item)
	} else {
		d.Items = append(d.Items, Item{Field: FieldMetric, State: StateSkipped})
	}

	if target.Scope&ScopeDNS != 0 {
		if target.DNSAuto {
			item := Item{Field: FieldDNSSource, Target: "自动获取", Actual: live.DNSMode.String()}
			switch {
			case !live.DNSMode.Known():
				item.State, item.Detail = StateUnknown, "DNS 来源未读取，无法确认已改为自动获取"
			case live.DNSMode.Mode == ModeAuto:
				item.State = StateMatch
			default:
				item.State, item.Detail = StateDiffer, "DNS 来源仍为手动"
			}
			d.Items = append(d.Items, item)
		} else {
			want := make([]string, 0, len(target.DNS))
			for _, s := range target.DNS {
				want = append(want, normalizeIPv4(s))
			}
			have := make([]string, 0, len(live.DNS))
			for _, s := range live.DNS {
				if s = strings.TrimSpace(s); s != "" {
					have = append(have, normalizeIPv4(s))
				}
			}
			// The servers in effect, in order: what the write asked for.
			item := Item{Field: FieldDNS, Target: joinOr(want, "无"), Actual: joinOr(have, "无")}
			if sameOrder(want, have) {
				item.State = StateMatch
			} else {
				item.State = StateDiffer
				switch {
				case sameSet(want, have):
					item.Detail = "顺序不同"
				case len(want) == 0:
					item.Detail = "目标为手动且无服务器"
				default:
					item.Detail = fmt.Sprintf("第 %d 个起不同", firstMismatch(want, have))
				}
			}
			d.Items = append(d.Items, item)
			// The source: a manual list must come from a manual setting,
			// whatever servers happen to be in effect. A source the list did
			// not read leaves the verification partial; a known manual source
			// that agrees is not listed (the list item says it).
			src := Item{Field: FieldDNSSource, Target: "手动", Actual: live.DNSMode.String()}
			switch {
			case !live.DNSMode.Known():
				src.State, src.Detail = StateUnknown, "DNS 来源未读取，未完全验证"
				d.Items = append(d.Items, src)
			case live.DNSMode.Mode != ModeManual:
				src.State, src.Detail = StateDiffer, "DNS 来源为自动获取"
				d.Items = append(d.Items, src)
			}
		}
	} else {
		d.Items = append(d.Items, Item{Field: FieldDNS, State: StateSkipped})
	}
	return d
}

// gatewayMetricOf reads the metric of one gateway from the adapter list's
// map: a key with the value 0 is a known reading, a missing key is unknown.
func gatewayMetricOf(ad netcfg.Adapter, addr string) (int, bool) {
	addr = strings.TrimSpace(addr)
	if v, ok := ad.GatewayMetrics[normalizeIPv4(addr)]; ok {
		return v, true
	}
	if v, ok := ad.GatewayMetrics[addr]; ok {
		return v, true
	}
	return 0, false
}

// boolMode is the address mode a DHCP flag reads as.
func boolMode(dhcp bool) Mode {
	if dhcp {
		return ModeAuto
	}
	return ModeManual
}

// metricOrUnknown renders a gateway metric reading, or 未知.
func metricOrUnknown(read bool, v int) string {
	if !read {
		return "未知"
	}
	return strconv.Itoa(v)
}

// metricSettingLabel renders the metric a write asks for.
func metricSettingLabel(m model.MetricSetting) string {
	switch m.Effective() {
	case ModeManual:
		return fmt.Sprintf("手动 %d", m.Value)
	case ModeAuto:
		return "自动"
	}
	return "保持"
}

func hasIP(have []ipMask, ip string) bool {
	for _, p := range have {
		if p.ip == ip {
			return true
		}
	}
	return false
}

func liveMaskOf(have []ipMask, ip string) string {
	for _, p := range have {
		if p.ip == ip {
			return p.String()
		}
	}
	return ""
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	count := make(map[string]int, len(a))
	for _, s := range a {
		count[s]++
	}
	for _, s := range b {
		count[s]--
		if count[s] < 0 {
			return false
		}
	}
	return true
}

func sameOrder(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func missingFrom(want, have []string) []string {
	inHave := make(map[string]bool, len(have))
	for _, s := range have {
		inHave[s] = true
	}
	var out []string
	for _, s := range want {
		if !inHave[s] {
			out = append(out, s)
		}
	}
	return out
}

func firstMismatch(a, b []string) int {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		if a[i] != b[i] {
			return i + 1
		}
	}
	return n + 1
}

// Status is the outcome of a read-back wait. Only StatusVerified is a
// success: the UI counts it and logs it. Everything else is reported with
// what the read-back did see.
type Status int

const (
	StatusVerified        Status = iota // 已验证：最新样本逐项符合，且没有要求验证却读不到的项
	StatusPartialVerified               // 部分验证：能读到的项都符合，但有要求验证却读不到的项（DNS 来源、网关跃点数）
	StatusUnverified                    // 未验证：没有任何能读到的项
	StatusTimeout                       // 验证超时：期限之后读取才返回，样本符合但不算成功
	StatusPartial                       // 部分生效：期限到了，能读到的项部分符合
	StatusMismatch                      // 未生效：期限到了，能读到的项都不符合
	StatusUnknown                       // 回读未知：没有最新样本
	StatusCanceled                      // 已取消
)

// Success reports whether the outcome counts as applied: verified, and
// nothing the write asked for is left unread.
func (s Status) Success() bool { return s == StatusVerified }

// String names the status the way the status bar shows it.
func (s Status) String() string {
	switch s {
	case StatusVerified:
		return "已验证"
	case StatusPartialVerified:
		return "部分验证"
	case StatusUnverified:
		return "未验证"
	case StatusTimeout:
		return "验证超时"
	case StatusPartial:
		return "部分生效"
	case StatusMismatch:
		return "未生效"
	case StatusUnknown:
		return "回读未知"
	default:
		return "已取消"
	}
}

// Result is what Wait learned. Adapter and Diff describe the adapter as the
// latest successful sample listed it; Found says whether that sample is also
// the latest read, which is what separates a verdict from a stale picture.
type Result struct {
	Status      Status
	AdapterName string           // the adapter the wait followed, named whether or not it was seen
	Adapter     netcfg.Adapter   // zero when no sample ever listed it
	List        []netcfg.Adapter // the latest successful sample, for a refresh
	Seen        bool             // some sample listed the adapter
	Found       bool             // the latest read succeeded and listed the adapter
	LatestOK    bool             // the latest read succeeded
	Sampled     bool             // at least one read succeeded
	Late        bool             // the latest read came back after ctx ended: diagnosis, not a verdict
	ReadErr     error            // the latest read's error
	Samples     int
	Failed      int // reads that failed
	Elapsed     time.Duration
	Diff        Diff
	Replaced    bool // a read listed an adapter with the target's name but not its identity: never a verdict
	Superseded  bool // set by the caller: a newer operation owns the status bar and the log
}

// Unverified renders the fields the read-back could not check.
func (r Result) Unverified() []string { return r.Diff.Unverified() }

// Showable reports whether the final sample is a timely, valid picture of
// the adapter that the UI may show as the state now: the latest read
// succeeded, listed the adapter and came back before the wait ended, and
// the wait was not cancelled. A late read, a cancelled wait, an adapter the
// latest read did not list, or a latest read that failed (leaving only an
// older sample) leave the UI what it had; a partial or mismatching sample
// that arrived in time is still the truth at the end of the wait and is
// shown.
func (r Result) Showable() bool {
	return r.Found && !r.Late && r.Status != StatusCanceled
}

// Summary renders the outcome in one line, for the status bar.
func (r Result) Summary() string {
	switch r.Status {
	case StatusCanceled:
		if r.ReadErr != nil {
			return "已取消；读取失败：" + errText(r.ReadErr)
		}
		return "已取消"
	case StatusUnknown:
		if r.Replaced {
			return "回读未知：网卡 [" + r.AdapterName + "] 身份已变化（名称相同但 GUID 不同），未采用其结果"
		}
		switch {
		case r.Samples == 0:
			return "回读未知：等待已结束，未读取网卡列表"
		case !r.Sampled:
			return "回读未知：读取网卡列表失败（" + errText(r.ReadErr) + "）"
		case !r.LatestOK:
			return "回读未知：最新读取失败（" + errText(r.ReadErr) + "），仅有旧样本"
		case !r.Seen:
			return "回读未知：网卡 [" + r.AdapterName + "] 未出现在网卡列表中"
		default:
			return "回读未知：网卡 [" + r.AdapterName + "] 不在最新列表中"
		}
	}
	m, df, u, _ := r.Diff.counts()
	var s string
	switch r.Status {
	case StatusVerified:
		s = "已验证：" + r.Diff.matched()
	case StatusPartialVerified:
		s = "部分验证：已确认 " + r.Diff.matched() + "；未验证：" + r.Diff.unverifiedDetail()
	case StatusUnverified:
		if u == 0 {
			s = "未验证：没有可回读的字段"
		} else {
			s = "未验证：" + r.Diff.unverifiedDetail()
		}
	case StatusTimeout:
		switch {
		case r.Samples == 0:
			s = "验证超时：等待已结束，未读取网卡列表"
		case r.Found && r.Diff.Compared() > 0:
			s = "验证超时：期限后返回的读取已符合目标（" + r.Diff.matched() + "）"
			if u > 0 {
				s += "；未验证：" + r.Diff.unverifiedDetail()
			}
		default:
			s = "验证超时：读取在等待结束后才返回，不作判定"
		}
	case StatusPartial:
		s = fmt.Sprintf("部分生效（%d/%d 项符合）：%s", m, m+df, r.Diff.Differences())
	default:
		s = fmt.Sprintf("未生效（0/%d 项符合）：%s", m+df, r.Diff.Differences())
	}
	if r.Status == StatusVerified && u > 0 {
		s += "；未验证：" + r.Diff.unverifiedDetail()
	}
	if r.Found && !r.Adapter.Up {
		s += "；网卡未连接"
	}
	return s
}

func errText(err error) string {
	if err == nil || err.Error() == "" {
		return "未知错误"
	}
	return err.Error()
}

// Options tunes Wait.
type Options struct {
	Interval time.Duration          // between reads; 0 means 250ms
	OnUpdate func([]netcfg.Adapter) // called from the waiting goroutine whenever the adapter's state changes
	Now      func() time.Time       // the clock Elapsed is measured with
}

// Wait reads the adapter back until it matches target, ctx ends, or there is
// nothing left to compare. The predicate only ever sees the adapter as the
// latest read listed it (see netcfg.AwaitAdapterResult), so a failed read or
// a list without the adapter never passes for success; a context that ends
// before or during a read ends the wait without a verdict or a callback.
// Only what the adapter list exposes is compared: a field the write asked
// for that the list cannot show (the DNS source, a gateway metric) is kept
// as an unverified item, which keeps the outcome short of success without
// polling for something that will never come.
func Wait(ctx context.Context, target Target, readback func() ([]netcfg.Adapter, error), opts Options) Result {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	start := now()
	if !target.comparable() {
		// Nothing the list could tell: one sample is all there is to take.
		return sampleOnce(ctx, target, readback, start, now)
	}
	aw := netcfg.AwaitAdapterResult(ctx, target.Adapter, opts.Interval, readback,
		func(ad netcfg.Adapter) bool { return Compare(target, ad).AllMatch() },
		func(list []netcfg.Adapter, _ netcfg.Adapter) {
			if opts.OnUpdate != nil {
				opts.OnUpdate(list)
			}
		})
	res := Result{
		AdapterName: target.Adapter,
		List:        aw.List,
		Seen:        aw.Seen,
		Found:       aw.Found,
		LatestOK:    aw.LatestOK,
		Sampled:     aw.Sampled,
		Late:        aw.Late,
		ReadErr:     aw.LastErr,
		Samples:     aw.Samples,
		Failed:      aw.Failed,
		Elapsed:     now().Sub(start),
	}
	if aw.Seen {
		res.Adapter = aw.Target
		res.Diff = Compare(target, aw.Target)
	}
	res.Status = statusOf(aw, res.Diff)
	return res
}

// sampleOnce takes a single read for a target with nothing the list always
// carries: the adapter is looked up for the refresh, and the outcome is
// judged on that one sample (Verified when every readable field matches and
// nothing is unreadable, Unverified when nothing could be checked,
// Mismatch when what could be checked differs) or Unknown without the
// adapter. The context is checked after the read whatever it returned,
// so a read that failed while the wait was cancelled or expired comes back
// as that, with the read error kept and counted. Elapsed covers the read.
func sampleOnce(ctx context.Context, target Target, readback func() ([]netcfg.Adapter, error), start time.Time, now func() time.Time) Result {
	res := Result{AdapterName: target.Adapter, Status: StatusUnknown}
	if err := ctx.Err(); err != nil {
		res.Status = statusOfCtx(err)
		return res
	}
	list, err := readback()
	res.Samples = 1
	res.LatestOK, res.Sampled = err == nil, err == nil
	res.Elapsed = now().Sub(start)
	if err != nil {
		res.ReadErr, res.Failed = err, 1
	}
	if err == nil {
		res.List = list
		for _, ad := range list {
			if ad.Name == target.Adapter {
				res.Adapter, res.Seen, res.Found = ad, true, true
				break
			}
		}
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		// The read outlived the wait, or was cut short by its cancellation:
		// whatever it returned stays for diagnosis only.
		res.Late = true
		res.Status = statusOfCtx(ctxErr)
		if res.Found {
			res.Diff = Compare(target, res.Adapter)
		}
		return res
	}
	if err != nil {
		return res
	}
	if res.Found {
		res.Diff = Compare(target, res.Adapter)
		// Judged on the one sample: what it could read matches or not, what
		// it could not read stays unverified; nothing is polled for.
		res.Status = statusOf(netcfg.AwaitResult{Status: netcfg.AwaitTimeout, Found: true, Seen: true, LatestOK: true, Sampled: true, Samples: 1, List: res.List, Target: res.Adapter}, res.Diff)
	}
	return res
}

func statusOfCtx(err error) Status {
	if err == context.DeadlineExceeded {
		return StatusTimeout
	}
	return StatusCanceled
}

// statusOf turns how the wait ended and what the latest sample says into
// one Status. Only a wait that met its predicate on a fresh, in-time sample
// with nothing left unverified is Verified; a sample that matched but came
// after the deadline is a timeout, not a success. A deadline that had
// already passed when the wait began is a timeout too (no read was taken,
// whichever path took it), while Unknown is kept for reads that did happen
// and could not show the adapter.
func statusOf(aw netcfg.AwaitResult, diff Diff) Status {
	if aw.Status == netcfg.AwaitCanceled {
		return StatusCanceled
	}
	if aw.Status == netcfg.AwaitTimeout && aw.Samples == 0 {
		// Expired before the first read: the same verdict as sampleOnce gives
		// for a target with nothing to compare.
		return StatusTimeout
	}
	if !aw.Found {
		// No fresh sample of the adapter: an older one is a picture, not a verdict.
		return StatusUnknown
	}
	m, df, u, _ := diff.counts()
	if df == 0 && m == 0 {
		return StatusUnverified
	}
	if aw.Late {
		// Matched, but only after the context ended: not a verdict.
		return StatusTimeout
	}
	switch {
	case df > 0 && m > 0:
		return StatusPartial
	case df > 0:
		return StatusMismatch
	case u > 0:
		return StatusPartialVerified
	default:
		return StatusVerified
	}
}
