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
	"strings"
	"time"

	"netshift/internal/model"
	"netshift/internal/netcfg"
)

// Scope is the set of fields a write changes, and so the set the read-back
// compares. A page that edits only DNS leaves the address and the gateways
// alone, and the read-back must not fault the adapter for them.
type Scope uint8

const (
	ScopeMode      Scope = 1 << iota // DHCP or static
	ScopeAddresses                   // every IP/mask pair
	ScopeGateways                    // the gateway addresses
	ScopeDNS                         // the DNS servers, in order
)

// Target is what a write asked Windows to set, reduced to what the adapter
// list can read back. Gateway metrics and the DNS source are not part of the
// list's answer: Compare reports them as unverified rather than as a match.
type Target struct {
	Adapter  string
	DHCP     bool     // the mode, when ScopeMode is set
	IPv4     []string // with Masks, pair by pair, when ScopeAddresses is set
	Masks    []string
	Gateways []model.Gateway // addresses, when ScopeGateways is set
	DNS      []string        // servers in order, when ScopeDNS is set
	DNSAuto  bool            // the write asked for automatic DNS, which the list cannot confirm
	Scope    Scope
}

// FullTarget is the read-back target of netcfg.Apply: the mode and, for a
// static request, every address, gateway and DNS server. A DHCP request also
// hands DNS back to DHCP, which the list cannot confirm, so it only compares
// the mode and reports the DNS source as unverified.
func FullTarget(r netcfg.Request) Target {
	t := Target{Adapter: r.Adapter, DHCP: r.DHCP, Scope: ScopeMode}
	if r.DHCP {
		// Commands hands DNS back to DHCP as well; the list cannot confirm
		// the source, which Compare reports as unverified.
		t.Scope |= ScopeDNS
		t.DNSAuto = true
		return t
	}
	t.Scope |= ScopeAddresses | ScopeGateways | ScopeDNS
	t.IPv4, t.Masks = cleanAll(r.IPv4), cleanAll(r.Masks)
	t.Gateways = append([]model.Gateway(nil), r.Gateways...)
	t.DNS = cleanAll(r.DNS)
	return t
}

// AddressTarget is the target of netcfg.ApplyAddresses: the mode, the
// addresses and the gateways they carry; DNS is not touched.
func AddressTarget(r netcfg.Request) Target {
	t := Target{Adapter: r.Adapter, DHCP: r.DHCP, Scope: ScopeMode}
	if r.DHCP {
		return t
	}
	t.Scope |= ScopeAddresses | ScopeGateways
	t.IPv4, t.Masks = cleanAll(r.IPv4), cleanAll(r.Masks)
	t.Gateways = append([]model.Gateway(nil), r.Gateways...)
	return t
}

// GatewayTarget is the target of netcfg.ApplyGateways: the gateway addresses
// only, in any order (Windows orders them by metric, which the list does not
// expose).
func GatewayTarget(adapter string, gateways []model.Gateway) Target {
	return Target{Adapter: adapter, Gateways: append([]model.Gateway(nil), gateways...), Scope: ScopeGateways}
}

// DNSTarget is the target of netcfg.ApplyDNS. No servers means automatic,
// which the list cannot confirm: the comparison then has nothing to read
// back, and says so.
func DNSTarget(adapter string, servers []string) Target {
	t := Target{Adapter: adapter, DNS: cleanAll(servers), Scope: ScopeDNS}
	if len(t.DNS) == 0 {
		t.DNSAuto = true
	}
	return t
}

// comparable reports whether any field in scope is one the list can read
// back; when none is, waiting cannot change the answer.
func (t Target) comparable() bool {
	if t.Scope&ScopeMode != 0 {
		return true
	}
	if t.Scope&ScopeAddresses != 0 && len(t.IPv4) > 0 {
		return true
	}
	if t.Scope&ScopeGateways != 0 && len(t.Gateways) > 0 {
		return true
	}
	if t.Scope&ScopeDNS != 0 && !t.DNSAuto && len(t.DNS) > 0 {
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
	FielDDNSSource     Field = "DNS 来源"
	FieldDNS           Field = "DNS"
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

// differences renders the items that differ, for the status bar.
func (d Diff) differences() string {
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
// status bar of a verified write.
func (d Diff) matched() string {
	var parts []string
	for _, f := range []Field{FieldMode, FieldAddress, FieldGateway, FieldDNS} {
		var vals []string
		for _, it := range d.Items {
			if it.Field == f && it.State == StateMatch {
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

func modeLabel(dhcp bool) string {
	if dhcp {
		return "自动获取"
	}
	return "静态"
}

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
		item := Item{Field: FieldMode, Target: modeLabel(target.DHCP), Actual: modeLabel(live.DHCP)}
		if target.DHCP == live.DHCP {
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
		var want, metrics []string
		for _, g := range target.Gateways {
			if addr := strings.TrimSpace(g.Addr); addr != "" {
				want = append(want, normalizeIPv4(addr))
				if g.Metric > 0 {
					metrics = append(metrics, fmt.Sprintf("%s|%d", addr, g.Metric))
				}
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
		if len(metrics) > 0 {
			d.Items = append(d.Items, Item{Field: FieldGatewayMetric, Target: strings.Join(metrics, ", "), State: StateUnknown,
				Detail: "网卡列表不提供网关跃点数"})
		}
	} else {
		d.Items = append(d.Items, Item{Field: FieldGateway, State: StateSkipped})
	}

	if target.Scope&ScopeDNS != 0 {
		if target.DNSAuto {
			d.Items = append(d.Items, Item{Field: FielDDNSSource, Target: "自动获取", Actual: joinOr(live.DNS, "无"), State: StateUnknown,
				Detail: "网卡列表不提供 DNS 来源，无法确认已改为自动获取"})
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
			item := Item{Field: FieldDNS, Target: joinOr(want, "无"), Actual: joinOr(have, "无")}
			if sameOrder(want, have) {
				item.State = StateMatch
			} else {
				item.State = StateDiffer
				switch {
				case sameSet(want, have):
					item.Detail = "顺序不同"
				case len(want) == 0:
					item.Detail = "目标为自动获取"
				default:
					item.Detail = fmt.Sprintf("第 %d 个起不同", firstMismatch(want, have))
				}
			}
			d.Items = append(d.Items, item)
		}
	} else {
		d.Items = append(d.Items, Item{Field: FieldDNS, State: StateSkipped})
	}
	return d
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

// Status is the outcome of a read-back wait.
type Status int

const (
	StatusVerified Status = iota // a fresh sample matched every compared field
	StatusPartial                // the wait ended with some compared fields matching and some not
	StatusMismatch               // the wait ended with no compared field matching
	StatusUnknown                // the wait ended without a fresh sample of the adapter
	StatusCanceled               // the wait was canceled before any of the above
)

// String names the status the way the status bar shows it.
func (s Status) String() string {
	switch s {
	case StatusVerified:
		return "已验证"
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
	ReadErr     error            // the latest read's error
	Samples     int
	Failed      int // reads that failed
	Elapsed     time.Duration
	Diff        Diff
	Superseded  bool // set by the caller: a newer operation owns the status bar and the log
}

// Unverified renders the fields the read-back could not check.
func (r Result) Unverified() []string { return r.Diff.Unverified() }

// Summary renders the outcome in one line, for the status bar.
func (r Result) Summary() string {
	switch r.Status {
	case StatusCanceled:
		return "已取消"
	case StatusUnknown:
		switch {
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
		if m == 0 {
			s = "没有可回读的字段"
		} else {
			s = "已验证：" + r.Diff.matched()
		}
	case StatusPartial:
		s = fmt.Sprintf("部分生效（%d/%d 项符合）：%s", m, m+df, r.Diff.differences())
	default:
		s = fmt.Sprintf("未生效（0/%d 项符合）：%s", m+df, r.Diff.differences())
	}
	if u > 0 {
		s += "；未验证：" + strings.Join(r.Diff.Unverified(), "、")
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
// a list without the adapter never passes for success.
func Wait(ctx context.Context, target Target, readback func() ([]netcfg.Adapter, error), opts Options) Result {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	start := now()
	if !target.comparable() {
		// Nothing the list could tell: one sample is all there is to take.
		return sampleOnce(target, readback, now().Sub(start))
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

// sampleOnce takes a single read for a target with nothing to compare: the
// adapter is looked up for the refresh, and the outcome is Unknown without
// it, Verified with it (nothing contradicts the target, and the Diff lists
// what could not be checked).
func sampleOnce(target Target, readback func() ([]netcfg.Adapter, error), elapsed time.Duration) Result {
	res := Result{AdapterName: target.Adapter, Status: StatusUnknown, Samples: 1, Elapsed: elapsed}
	list, err := readback()
	res.LatestOK, res.ReadErr, res.Sampled = err == nil, err, err == nil
	if err != nil {
		return res
	}
	res.List = list
	for _, ad := range list {
		if ad.Name == target.Adapter {
			res.Adapter, res.Seen, res.Found = ad, true, true
			break
		}
	}
	if res.Found {
		res.Status = StatusVerified
		res.Diff = Compare(target, res.Adapter)
	}
	return res
}

// statusOf turns how the wait ended and what the latest sample says into
// one Status.
func statusOf(aw netcfg.AwaitResult, diff Diff) Status {
	switch aw.Status {
	case netcfg.AwaitMet:
		return StatusVerified
	case netcfg.AwaitCanceled:
		return StatusCanceled
	}
	if !aw.Found {
		// No fresh sample of the adapter: an older one is a picture, not a verdict.
		return StatusUnknown
	}
	m, df, _, _ := diff.counts()
	switch {
	case df > 0 && m > 0:
		return StatusPartial
	case df > 0:
		return StatusMismatch
	default:
		return StatusVerified
	}
}
