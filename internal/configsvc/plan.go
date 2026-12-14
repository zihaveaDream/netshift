package configsvc

import (
	"context"
	"fmt"
	"strings"
	"time"

	"netshift/internal/model"
	"netshift/internal/netcfg"
)

// Identity is what the plan's adapter must still be when the plan runs: the
// GUID Windows knows it by, the name the commands take, the interface index
// and the addresses it held when the plan was made.
type Identity struct {
	GUID    string
	Name    string
	IfIndex int
	IPs     []string
	Masks   []string
}

// IdentityOf freezes ad's identity.
func IdentityOf(ad netcfg.Adapter) Identity {
	return Identity{GUID: strings.ToLower(strings.TrimSpace(ad.GUID)), Name: ad.Name, IfIndex: ad.Index,
		IPs: append([]string(nil), ad.IPv4...), Masks: append([]string(nil), ad.Masks...)}
}

// Key is what serializes writes to this adapter: the GUID when there is one,
// else the name.
func (id Identity) Key() string {
	if id.GUID != "" {
		return id.GUID
	}
	return "name:" + id.Name
}

// Check reports why live is not the adapter the plan was made for, or "".
// The GUID decides when both sides have one; the name must still be the one
// the commands use; the index alone may change (the adapter was restarted)
// without making it another adapter.
func (id Identity) Check(live netcfg.Adapter) string {
	liveGUID := strings.ToLower(strings.TrimSpace(live.GUID))
	switch {
	case id.GUID != "" && liveGUID != "" && id.GUID != liveGUID:
		return "网卡 GUID 已变化"
	case (id.GUID == "" || liveGUID == "") && id.IfIndex > 0 && live.Index > 0 && id.IfIndex != live.Index:
		return "接口索引已变化"
	case live.Name != id.Name:
		return "连接名称已变化为 " + live.Name
	}
	return ""
}

// Find returns the adapter with this identity in list, by GUID when there is
// one, else by name.
func (id Identity) Find(list []netcfg.Adapter) (netcfg.Adapter, bool) {
	for _, ad := range list {
		if id.GUID != "" && strings.EqualFold(strings.TrimSpace(ad.GUID), id.GUID) {
			return ad, true
		}
	}
	if id.GUID != "" {
		return netcfg.Adapter{}, false
	}
	for _, ad := range list {
		if ad.Name == id.Name {
			return ad, true
		}
	}
	return netcfg.Adapter{}, false
}

// WriteKind is which netcfg write an intent runs.
type WriteKind int

const (
	WriteFull      WriteKind = iota // netcfg.Apply: the addresses with their gateways, and DNS
	WriteAddresses                  // netcfg.ApplyAddresses: the addresses with their gateways
	WriteGateways                   // netcfg.ApplyGateways
	WriteDNS                        // DNS-only, mode-aware (legacy list-only compatible)
)

// String names the kind for the report.
func (k WriteKind) String() string {
	switch k {
	case WriteAddresses:
		return "地址与网关"
	case WriteGateways:
		return "网关"
	case WriteDNS:
		return "DNS"
	default:
		return "完整配置"
	}
}

// Intent is what an entry asks for, before anything is read: the write, the
// scope the read-back verifies, the adapter as the UI holds it and the words
// the report and the log use.
type Intent struct {
	Source        string         // 表单 / 方案 / 托盘 / 高级选项 / IP 地址页 / 网关页 / DNS 页 / 恢复自动获取 / 回退快照
	Adapter       netcfg.Adapter // the selected adapter as the UI holds it: identity and preview diff
	Target        Target         // what the read-back verifies, carrying the scope
	Request       netcfg.Request // what is written; its InterfaceMetric rides along and is written once by Commands
	Write         WriteKind      // which netcfg write runs
	PrevStatic    string         // the static address a switch to DHCP releases, "" when already automatic
	Profile       model.Profile  // the log entry's profile
	Site          string         // the log entry's site
	Computer      string         // the log entry's computer name
	CountProfile  string         // the profile whose use counts once verified ("" for none)
	ConflictCheck bool           // the entry's policy runs the IP conflict pre-check (the form's static apply)
}

// Plan is an intent frozen against the live adapter: what would change,
// what would not, and what to watch for. Everything in it is a copy: the
// caller may change its request, target or adapter afterwards without
// moving what the plan writes or verifies.
type Plan struct {
	Intent
	Identity    Identity
	Live        netcfg.Adapter // the sample the diff was computed against (a copy)
	Changes     Diff           // Compare(Target, Live)
	NothingToDo bool           // every compared field matches and nothing in scope is unreadable: no write needed
	Empty       bool           // the scope is empty: the request keeps everything, so there is nothing to apply
	Notes       []string
}

// NewPlan freezes in against live: the identity, the diff and the notes.
// The intent and the sample are deep-copied first, so the plan stands on
// its own.
func NewPlan(in Intent, live netcfg.Adapter) Plan {
	p := Plan{Intent: in.Frozen(), Identity: IdentityOf(in.Adapter), Live: cloneAdapter(live)}
	p.Changes = Compare(p.Target, p.Live)
	_, _, unknown, _ := p.Changes.counts()
	p.NothingToDo = p.Target.Scope != 0 && !p.Changes.HasChanges() && unknown == 0
	p.Empty = p.Target.Scope == 0
	p.Notes = p.notes()
	return p
}

// Frozen returns a deep copy of the intent: every slice and pointer is
// the plan's own.
func (in Intent) Frozen() Intent {
	c := in
	c.Adapter = cloneAdapter(in.Adapter)
	c.Target = in.Target.Frozen()
	c.Request = cloneRequest(in.Request)
	c.Profile = in.Profile.Clone()
	return c
}

// Frozen returns a deep copy of the target.
func (t Target) Frozen() Target {
	c := t
	c.IPv4 = append([]string(nil), t.IPv4...)
	c.Masks = append([]string(nil), t.Masks...)
	c.Gateways = append([]model.Gateway(nil), t.Gateways...)
	c.DNS = append([]string(nil), t.DNS...)
	return c
}

// cloneAdapter copies ad's slices, its gateway metrics and its DNS servers.
func cloneAdapter(ad netcfg.Adapter) netcfg.Adapter {
	c := ad
	c.IPv4 = append([]string(nil), ad.IPv4...)
	c.Masks = append([]string(nil), ad.Masks...)
	c.Gateways = append([]string(nil), ad.Gateways...)
	c.DNS = append([]string(nil), ad.DNS...)
	c.DNSMode.Servers = append([]string(nil), ad.DNSMode.Servers...)
	if ad.GatewayMetrics != nil {
		c.GatewayMetrics = make(map[string]int, len(ad.GatewayMetrics))
		for k, v := range ad.GatewayMetrics {
			c.GatewayMetrics[k] = v
		}
	}
	return c
}

// cloneRequest copies r's slices.
func cloneRequest(r netcfg.Request) netcfg.Request {
	c := r
	c.IPv4 = append([]string(nil), r.IPv4...)
	c.Masks = append([]string(nil), r.Masks...)
	c.Gateways = append([]model.Gateway(nil), r.Gateways...)
	c.DNS = append([]string(nil), r.DNS...)
	return c
}

// ScopeFields lists the fields the write may change, in report order.
func (p Plan) ScopeFields() []string {
	var out []string
	if p.Target.Scope&ScopeMetric != 0 {
		out = append(out, string(FieldMetric))
	}
	if p.Target.Scope&ScopeMode != 0 {
		out = append(out, string(FieldMode))
	}
	if p.Target.Scope&ScopeAddresses != 0 {
		out = append(out, string(FieldAddress))
	}
	if p.Target.Scope&ScopeGateways != 0 {
		out = append(out, string(FieldGateway))
	}
	if p.Target.Scope&ScopeDNS != 0 {
		out = append(out, string(FieldDNS))
	}
	return out
}

func (p Plan) notes() []string {
	var notes []string
	live := p.Live
	switch {
	case p.Empty:
		notes = append(notes, "地址、DNS 和跃点均为保持，没有需要写入的字段")
	case p.NothingToDo:
		notes = append(notes, "已符合目标，无需写入")
	case p.Target.AddressMode == ModeAuto && !live.DHCP:
		notes = append(notes, "切换为自动获取会释放当前静态地址"+ipIn(live.CurrentIP())+"，租约需等待数秒")
	case p.Target.AddressMode == ModeManual && live.DHCP:
		notes = append(notes, "切换为静态地址会离开 DHCP，当前地址"+ipIn(live.CurrentIP())+"将被替换")
	}
	if !live.Up {
		notes = append(notes, "网卡未连接：写入可以执行，但地址在重新连接后才生效")
	}
	if p.Target.Scope&ScopeMetric != 0 {
		switch {
		case !live.InterfaceMetric.Read:
			notes = append(notes, "接口跃点数设为 "+metricSettingLabel(p.Target.Metric)+"：当前接口跃点未读取，结果中标为未验证")
		case live.InterfaceMetric.Automatic == netcfg.Unknown:
			notes = append(notes, "接口跃点数设为 "+metricSettingLabel(p.Target.Metric)+"：当前自动/手动来源未读取，结果中标为未验证")
		}
	}
	for _, g := range p.Target.Gateways {
		if g.Metric > 0 {
			if _, read := gatewayMetricOf(live, g.Addr); !read {
				notes = append(notes, fmt.Sprintf("网关 %s 的跃点数 %d 未读取，结果中标为未验证", g.Addr, g.Metric))
			}
		}
	}
	if p.Target.Scope&ScopeDNS != 0 && !live.DNSMode.Known() {
		notes = append(notes, "DNS 来源未读取：DNS "+modeLabel(p.Target.DNSMode)+"的结果中标为未验证")
	}
	if p.Identity.GUID == "" {
		notes = append(notes, "网卡无 GUID，仅按连接名称与接口索引识别")
	}
	return notes
}

func ipIn(ip string) string {
	if ip == "" {
		return ""
	}
	return " " + ip
}

// Summary is the one line the status bar and the preview start with.
func (p Plan) Summary() string {
	name := p.Identity.Name
	if name == "" {
		name = p.Request.Adapter
	}
	switch {
	case p.Empty:
		return fmt.Sprintf("[%s] 没有需要应用的字段（地址、DNS、跃点均为保持）", name)
	case p.NothingToDo:
		return fmt.Sprintf("[%s] 已符合目标（%s）", name, strings.Join(p.ScopeFields(), "、"))
	}
	n := 0
	for _, it := range p.Changes.Items {
		if it.State == StateDiffer {
			n++
		}
	}
	return fmt.Sprintf("将修改 [%s] 的 %s（%d 处变更）", name, strings.Join(p.ScopeFields(), "、"), n)
}

// KeptFields lists the fields of a full configuration the write leaves
// alone (out of scope), in report order: the preview names them as kept,
// never as automatic.
func (p Plan) KeptFields() []string {
	var kept []string
	for _, f := range []struct {
		scope Scope
		name  string
	}{{ScopeMetric, string(FieldMetric)}, {ScopeMode, string(FieldMode)}, {ScopeAddresses, string(FieldAddress)}, {ScopeGateways, string(FieldGateway)}, {ScopeDNS, string(FieldDNS)}} {
		if p.Target.Scope&f.scope == 0 {
			kept = append(kept, f.name)
		}
	}
	return kept
}

// kindScope is what each write kind sets on the adapter: a plan may verify
// a subset of it (a field the request keeps is left out of the scope), never
// more.
func kindScope(k WriteKind) Scope {
	switch k {
	case WriteFull:
		return ScopeMode | ScopeAddresses | ScopeGateways | ScopeDNS | ScopeMetric
	case WriteAddresses:
		return ScopeMode | ScopeAddresses | ScopeGateways
	case WriteGateways:
		return ScopeGateways
	case WriteDNS:
		return ScopeDNS
	}
	return 0
}

// Validate reports a plan whose parts do not agree: the verification scope
// names a field the write kind does not set, the adapters differ, the modes
// and their flags or scope bits disagree, the request resolves to other
// modes than the target, or a manual target lacks what it sets. The whole
// plan is checked before anything runs.
func (p Plan) Validate() error {
	if extra := p.Target.Scope &^ kindScope(p.Write); extra != 0 {
		return fmt.Errorf("验证范围（%d）超出了写入（%s）所改的字段：%d", p.Target.Scope, p.Write, extra)
	}
	if p.Request.Adapter == "" || (p.Target.Adapter != "" && p.Target.Adapter != p.Request.Adapter) {
		return fmt.Errorf("计划缺少网卡或网卡不一致：%q / %q", p.Request.Adapter, p.Target.Adapter)
	}
	if p.Identity.Name != "" && p.Identity.Name != p.Request.Adapter {
		return fmt.Errorf("计划针对网卡 %q，写入却指向 %q", p.Identity.Name, p.Request.Adapter)
	}
	t := p.Target
	if !t.AddressMode.IsKnown() || !t.DNSMode.IsKnown() {
		return fmt.Errorf("目标的模式未经解析：地址 %q，DNS %q", t.AddressMode, t.DNSMode)
	}
	if (t.AddressMode == ModeAuto) != t.DHCP || (t.DNSMode == ModeAuto) != t.DNSAuto {
		return fmt.Errorf("目标的模式与其标志不一致：地址 %v/%v，DNS %v/%v", t.AddressMode, t.DHCP, t.DNSMode, t.DNSAuto)
	}
	// The scope bits follow the modes: the address mode is in scope unless
	// kept, the addresses (with their gateways) only when manual, the DNS
	// unless kept, the metric unless kept. A page write may carry the
	// gateways alone.
	if (t.Scope&ScopeMode != 0) != (t.AddressMode != ModeKeep) ||
		(t.Scope&ScopeAddresses != 0) != (t.AddressMode == ModeManual) ||
		(t.Scope&ScopeAddresses != 0 && t.Scope&ScopeGateways == 0) ||
		(t.Scope&ScopeDNS != 0) != (t.DNSMode != ModeKeep) ||
		(t.Scope&ScopeMetric != 0) != (t.Metric.Effective() != ModeKeep) {
		return fmt.Errorf("作用范围（%d）与目标的模式（地址 %v，DNS %v，跃点 %v）不一致", t.Scope, t.AddressMode, t.DNSMode, t.Metric.Effective())
	}
	if t.Metric.Effective() == ModeManual && (t.Metric.Value < 1 || t.Metric.Value > 9999) {
		return fmt.Errorf("接口跃点数 %d 超出 1..9999", t.Metric.Value)
	}
	if t.AddressMode == ModeAuto && len(t.IPv4) > 0 {
		return fmt.Errorf("自动获取的目标不应携带地址")
	}
	if t.DNSMode != ModeManual && len(t.DNS) > 0 {
		return fmt.Errorf("自动获取或保持的 DNS 目标不应携带 DNS 列表")
	}
	if t.AddressMode == ModeManual && (len(t.IPv4) == 0 || len(t.IPv4) != len(t.Masks)) {
		return fmt.Errorf("手动地址的目标需要成对的地址与掩码：%d 个地址，%d 个掩码", len(t.IPv4), len(t.Masks))
	}
	// For every dimension the write touches (all of them for a full write),
	// the request must resolve to the target's mode and carry its values:
	// what is written is what is verified. A page write's request may say
	// anything about the dimensions the page does not touch.
	r := p.Request
	full := p.Write == WriteFull
	if (full || t.Scope&ScopeMode != 0) && r.ResolveAddress() != t.AddressMode {
		return fmt.Errorf("请求的地址模式（%s）与目标（%s）不一致", r.ResolveAddress(), t.AddressMode)
	}
	if (full || t.Scope&ScopeDNS != 0) && r.ResolveDNS() != t.DNSMode {
		return fmt.Errorf("请求的 DNS 模式（%s）与目标（%s）不一致", r.ResolveDNS(), t.DNSMode)
	}
	if (full || t.Scope&ScopeMetric != 0) && r.ResolveMetric() != t.Metric.Effective() {
		return fmt.Errorf("请求的跃点模式（%s）与目标（%s）不一致", r.ResolveMetric(), t.Metric.Effective())
	}
	if t.AddressMode == ModeManual {
		if strings.Join(cleanAll(r.IPv4), ",") != strings.Join(t.IPv4, ",") || strings.Join(cleanAll(r.Masks), ",") != strings.Join(t.Masks, ",") {
			return fmt.Errorf("目标的地址或掩码与请求不一致")
		}
	}
	if t.Scope&ScopeGateways != 0 && !gatewaysEqual(t.Gateways, r.Gateways) {
		return fmt.Errorf("目标的网关与请求不一致")
	}
	if t.DNSMode == ModeManual && strings.Join(cleanAll(r.DNS), ",") != strings.Join(t.DNS, ",") {
		return fmt.Errorf("目标的 DNS 与请求不一致")
	}
	if t.Metric.Effective() == ModeManual && r.InterfaceMetric.Value != t.Metric.Value {
		return fmt.Errorf("目标的接口跃点数与请求不一致")
	}
	// Validate every command line the write will run before anything can
	// run: an invalid address, mask, gateway, DNS server or metric refuses
	// the whole plan instead of stopping halfway through a bad one.
	switch p.Write {
	case WriteFull:
		if _, err := netcfg.Commands(r); err != nil {
			return fmt.Errorf("写入命令无效：%w", err)
		}
	case WriteAddresses:
		if _, err := netcfg.AddressCommands(r); err != nil {
			return fmt.Errorf("写入命令无效：%w", err)
		}
	case WriteGateways:
		if len(r.Gateways) > 0 {
			if _, err := netcfg.SetGatewaysCommands(r.Adapter, r.Gateways); err != nil {
				return fmt.Errorf("写入命令无效：%w", err)
			}
		}
	case WriteDNS:
		if _, err := netcfg.DNSCommands(r); err != nil {
			return fmt.Errorf("写入命令无效：%w", err)
		}
	}
	return nil
}

func gatewaysEqual(a, b []model.Gateway) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if strings.TrimSpace(a[i].Addr) != strings.TrimSpace(b[i].Addr) || a[i].Metric != b[i].Metric {
			return false
		}
	}
	return true
}

// Executor is the system boundary of Execute: production fills it from
// netcfg and the store, tests from fakes. SaveSnapshot is the hook a
// persistent snapshot (2E) plugs into: when it fails, nothing is written.
type Executor struct {
	Write         func(netcfg.Request) ([]string, error)
	WriteAddr     func(netcfg.Request) ([]string, error)
	WriteGateways func(string, []model.Gateway) ([]string, error)
	// WriteDNS accepts either the legacy list-only writer
	// func(string, []string) ([]string, error) or the mode-aware
	// func(netcfg.Request) ([]string, error); the latter receives the full
	// request (DNSMode included) so the write matches the verified target.
	WriteDNS     any
	Read         func() ([]netcfg.Adapter, error)
	SaveSnapshot func(Plan, netcfg.Adapter) (string, error)
}

// ExecuteOptions tunes the read-backs inside Execute.
type ExecuteOptions struct {
	Interval        time.Duration          // between reads for a static read-back
	StaticTimeout   time.Duration          // how long a static read-back may take
	LeaseInterval   time.Duration          // between reads while waiting for a lease
	LeaseFirstDelay time.Duration          // before the first lease read
	LeaseTimeout    time.Duration          // how long the lease wait may take
	LeaseSameAfter  time.Duration          // when the released static address counts as a fresh lease
	Now             func() time.Time       // the clock
	OnUpdate        func([]netcfg.Adapter) // on each in-time change of the adapter's state
}

// Step is one recorded step of an execution.
type Step struct {
	Name     string
	Commands []string
	Err      error
}

// Outcome is what Execute did and learned. Blocked and NothingToDo mean
// nothing was written; Result is the read-back of a static write, Lease of
// a DHCP one (Lease.Status == LeaseNone otherwise).
type Outcome struct {
	NothingToDo bool
	Empty       bool // the scope is empty: nothing was asked to change
	Blocked     bool
	Drifted     bool // the in-scope fields changed between the preview sample and the live read: re-preview
	Written     bool
	Changed     bool           // at least one command ran or a step completed: the system may differ from before
	PreWrite    netcfg.Adapter // the live adapter right before the write, for the caller's rollback snapshot
	Scope       []string       // the fields the plan could change, for the report
	Steps       []Step
	Result      Result
	Lease       LeaseResult
	SnapshotID  string
	Err         error
}

// Success reports whether the configuration counts as applied: a static
// write verified in every asked-for field on the adapter the plan was made
// for; or, for a switch to automatic addressing, the switch read back on a
// fresh sample of it and the DNS and metric the plan set beside it verified
// too (the lease itself is reported beside, see LeaseResult). A write that
// failed, was cut short, or whose read-back lost the adapter's identity is
// not a success, whatever a zero Result says.
func (o Outcome) Success() bool {
	if !o.Written || o.Err != nil || o.Result.Replaced || o.Lease.Replaced {
		return false
	}
	if o.Lease.Status != LeaseNone {
		if !o.Lease.Success() {
			return false
		}
		if o.Result.AdapterName == "" {
			return true // nothing set beside the switch
		}
		return o.Result.Status.Success()
	}
	return o.Result.AdapterName != "" && o.Result.Status.Success()
}

// Summary is the one line the status bar shows after the write's own words.
func (o Outcome) Summary() string {
	switch {
	case o.Blocked:
		return o.Err.Error()
	case o.Empty:
		return "[" + o.Result.AdapterName + "] 没有需要应用的字段（地址、DNS、跃点均为保持），未写入"
	case o.NothingToDo:
		return "[" + o.Result.AdapterName + "] 已符合目标（" + strings.Join(o.Scope, "、") + "），未写入"
	case o.Lease.Status != LeaseNone && o.Result.AdapterName != "":
		lease, rest := o.Lease.Summary(), o.Result.Summary()
		if strings.Contains(lease, "网卡未连接") && strings.HasSuffix(rest, "；网卡未连接") {
			rest = strings.TrimSuffix(rest, "；网卡未连接")
		}
		return lease + "；" + rest
	case o.Lease.Status != LeaseNone:
		return o.Lease.Summary()
	case o.Result.AdapterName != "":
		return o.Result.Summary()
	default:
		return o.Err.Error()
	}
}

// Execute runs plan against ex, serially: it reads the adapters and checks
// the identity, skips what the live state already satisfies, refuses when
// the in-scope fields changed since the plan's sample (the user must see
// the new state first), saves the snapshot through the hook when there is
// one, writes, and reads the result back. Every read-back sample must still
// show the adapter the plan was made for, by GUID: a replacement under the
// same name is never taken for it. ctx is checked before every step and
// after every read; the netsh commands themselves run under netcfg's own
// timeout, as before.
func Execute(ctx context.Context, plan Plan, ex Executor, opts ExecuteOptions) Outcome {
	var o Outcome
	plan.Intent = plan.Intent.Frozen()
	if err := plan.Validate(); err != nil {
		o.Blocked, o.Err = true, fmt.Errorf("计划无效，未执行任何写入：%w", err)
		return o
	}
	if err := ctx.Err(); err != nil {
		o.aborted(err)
		return o
	}
	if plan.Empty {
		o.Empty = true
		name := plan.Identity.Name
		if name == "" {
			name = plan.Request.Adapter
		}
		o.Result = Result{Status: StatusVerified, AdapterName: name}
		return o
	}
	list, err := ex.Read()
	if err != nil {
		o.Blocked, o.Err = true, fmt.Errorf("读取网卡信息失败，未执行任何写入：%w", err)
		return o
	}
	if err := ctx.Err(); err != nil {
		o.aborted(err)
		return o
	}
	live, found := plan.Identity.Find(list)
	if !found {
		if other, sameName := byName(list, plan.Identity.Name); sameName {
			o.Blocked, o.Err = true, fmt.Errorf("网卡 [%s] 身份已变化（%s），未执行任何写入", plan.Identity.Name, identityWhy(plan.Identity, other))
			return o
		}
		o.Blocked, o.Err = true, fmt.Errorf("网卡 [%s] 未出现在列表中，未执行任何写入", plan.Identity.Name)
		return o
	}
	if why := plan.Identity.Check(live); why != "" {
		o.Blocked, o.Err = true, fmt.Errorf("网卡 [%s] 身份已变化（%s），未执行任何写入", plan.Identity.Name, why)
		return o
	}
	fresh := NewPlan(plan.Intent, live)
	o.Scope = fresh.ScopeFields()
	if fresh.NothingToDo {
		o.NothingToDo = true
		o.Result = Result{Status: StatusVerified, AdapterName: live.Name, Adapter: cloneAdapter(live), List: list,
			Seen: true, Found: true, LatestOK: true, Sampled: true, Samples: 1, Diff: fresh.Changes}
		return o
	}
	if drift := plan.Drift(live); drift != "" {
		o.Blocked, o.Drifted, o.Err = true, true, fmt.Errorf("网卡 [%s] 的配置在预览后已变化（%s），未执行任何写入，请重新预览", plan.Identity.Name, drift)
		return o
	}
	if ex.SaveSnapshot != nil {
		if err := ctx.Err(); err != nil {
			o.aborted(err)
			return o
		}
		id, err := ex.SaveSnapshot(plan, live)
		if err != nil {
			o.Blocked, o.Err = true, fmt.Errorf("快照保存失败，未执行任何写入：%w", err)
			return o
		}
		o.SnapshotID = id
	}
	o.PreWrite = cloneAdapter(live)
	if err := ctx.Err(); err != nil {
		o.aborted(err)
		return o
	}
	// The whole plan goes through one write: netcfg.Commands validates every
	// line (the metric's included, written once through the request) before
	// the first one runs, so an invalid plan executes nothing.
	st := Step{Name: plan.Write.String()}
	req := cloneRequest(plan.Request)
	req.Adapter = live.Name
	var ran []string
	switch plan.Write {
	case WriteFull:
		ran, st.Err = ex.Write(req)
	case WriteAddresses:
		ran, st.Err = ex.WriteAddr(req)
	case WriteGateways:
		ran, st.Err = ex.WriteGateways(live.Name, req.Gateways)
	case WriteDNS:
		ran, st.Err = executeDNSWrite(ex.WriteDNS, live.Name, req)
	}
	st.Commands = ran
	o.Steps = append(o.Steps, st)
	o.Written = true
	if st.Err == nil || len(ran) > 0 {
		o.Changed = true
	}
	if st.Err != nil {
		o.Err = fmt.Errorf("%s 失败：%w", plan.Write, st.Err)
		return o
	}
	if err := ctx.Err(); err != nil {
		o.aborted(err)
		return o
	}
	// The read-back only ever sees the adapter the plan was made for: the
	// reads are filtered by identity, and the full samples still reach
	// the callbacks. A same-name replacement marks the outcome.
	rb := &identityRead{identity: plan.Identity, source: ex.Read, onUpdate: opts.OnUpdate}
	if plan.Target.AddressMode == ModeAuto {
		lctx, cancel := context.WithTimeout(ctx, opts.LeaseTimeout)
		defer cancel()
		o.Lease = WaitLease(lctx, live.Name, plan.PrevStatic, rb.read, LeaseOptions{
			Interval: opts.LeaseInterval, FirstDelay: opts.LeaseFirstDelay, SameAfter: opts.LeaseSameAfter,
			Now: opts.Now, OnUpdate: rb.update,
		})
		o.Lease.Replaced = rb.replaced
		if o.Lease.Status == LeaseCanceled {
			o.Err = context.Canceled
			return o
		}
		// The switch is read back; what the plan set beside it (the DNS
		// servers or their source, the interface metric) is read back too,
		// on the same identity-filtered reads, and the outcome counts as
		// applied only when both agree.
		rest := plan.Target.Frozen()
		rest.Scope &= ScopeDNS | ScopeMetric
		if rest.Scope == 0 || !o.Lease.Switched {
			return o
		}
		sctx, cancel := context.WithTimeout(ctx, opts.StaticTimeout)
		defer cancel()
		o.Result = Wait(sctx, rest, rb.read, Options{Interval: opts.Interval, Now: opts.Now, OnUpdate: rb.update})
		o.Result.Replaced = rb.replaced
		if o.Result.Status == StatusCanceled {
			o.Err = context.Canceled
		}
		return o
	}
	sctx, cancel := context.WithTimeout(ctx, opts.StaticTimeout)
	defer cancel()
	o.Result = Wait(sctx, plan.Target, rb.read, Options{Interval: opts.Interval, Now: opts.Now, OnUpdate: rb.update})
	o.Result.Replaced = rb.replaced
	if o.Result.Status == StatusCanceled {
		o.Err = context.Canceled
	}
	return o
}

// identityRead filters the read-back to the adapter with the plan's
// identity, so the wait never judges a replacement under the same name,
// while the callbacks still get the full sample.
type identityRead struct {
	identity Identity
	source   func() ([]netcfg.Adapter, error)
	onUpdate func([]netcfg.Adapter)
	full     []netcfg.Adapter
	replaced bool
	haveFull bool
}

func (r *identityRead) read() ([]netcfg.Adapter, error) {
	list, err := r.source()
	if err != nil {
		return nil, err
	}
	r.full, r.haveFull = list, true
	if ad, ok := r.identity.Find(list); ok {
		return []netcfg.Adapter{ad}, nil
	}
	if _, sameName := byName(list, r.identity.Name); sameName {
		r.replaced = true
	}
	return nil, nil
}

func (r *identityRead) update([]netcfg.Adapter) {
	if r.onUpdate != nil && r.haveFull {
		r.onUpdate(r.full)
	}
}

// executeDNSWrite calls the executor's DNS writer, accepting both the legacy
// list-only seam and the mode-aware request seam.
func executeDNSWrite(write any, name string, req netcfg.Request) ([]string, error) {
	switch fn := write.(type) {
	case nil:
		return nil, fmt.Errorf("DNS 写入器未配置")
	case func(netcfg.Request) ([]string, error):
		return fn(req)
	case func(string, []string) ([]string, error):
		return fn(name, req.DNS)
	default:
		return nil, fmt.Errorf("不支持的 DNS 写入器类型：%T", write)
	}
}

// byName returns the adapter called name in list.
func byName(list []netcfg.Adapter, name string) (netcfg.Adapter, bool) {
	for _, ad := range list {
		if ad.Name == name {
			return ad, true
		}
	}
	return netcfg.Adapter{}, false
}

// identityWhy names why other, which carries the identity's name, is not
// the adapter the identity describes.
func identityWhy(id Identity, other netcfg.Adapter) string {
	otherGUID := strings.ToLower(strings.TrimSpace(other.GUID))
	switch {
	case id.GUID != "" && otherGUID == "":
		return "名称相同但 GUID 已丢失"
	case id.GUID != "" && otherGUID != id.GUID:
		return "名称相同但 GUID 不同"
	case id.IfIndex > 0 && other.Index > 0 && id.IfIndex != other.Index:
		return fmt.Sprintf("名称与索引不同（%d → %d）", id.IfIndex, other.Index)
	default:
		return "名称相同但身份不同"
	}
}

// Drift reports how live differs from the plan's own sample in the fields
// the plan changes, or "": a change there means the user confirmed a
// preview of a state that no longer exists. Fields outside the scope are
// not looked at; a reading the sample did not carry (the DNS source, a
// metric) is not compared either.
func (p Plan) Drift(live netcfg.Adapter) string {
	// The baseline is the plan's own sample, field by field, and only the
	// fields the plan changes; a reading the sample did not carry is left
	// out rather than compared as "kept".
	scope := p.Target.Scope
	base := Target{Adapter: p.Target.Adapter, AddressMode: ModeKeep, DNSMode: ModeKeep}
	if scope&ScopeMode != 0 {
		base.AddressMode, base.DHCP = boolMode(p.Live.DHCP), p.Live.DHCP
		base.Scope |= ScopeMode
	}
	if scope&ScopeAddresses != 0 {
		base.AddressMode = ModeManual
		base.DHCP = false
		base.Scope |= ScopeAddresses
		base.IPv4, base.Masks = cloneStrings(p.Live.IPv4), cloneStrings(p.Live.Masks)
	}
	if scope&ScopeGateways != 0 {
		base.Scope |= ScopeGateways
		base.Gateways = gatewaysOf(p.Live.Gateways)
	}
	if scope&ScopeDNS != 0 {
		if p.Live.DNSMode.Known() {
			base.setDNS(p.Live.DNSMode.Mode, p.Live.DNSMode.Servers)
			if p.Live.DNSMode.Mode == ModeManual {
				// The servers in effect are what the write asked for; the source's
				// own list may differ in order.
				base.DNS = cleanAll(p.Live.DNS)
			}
		} else {
			base.setDNS(ModeManual, p.Live.DNS) // the list only
		}
	}
	cmpLive := live
	if scope&ScopeDNS != 0 && !p.Live.DNSMode.Known() {
		// The preview sample did not carry the source: compare the server
		// list only, not a source that has since become readable.
		cmpLive.DNSMode = netcfg.DNSConfig{Mode: base.DNSMode, Servers: cmpLive.DNS}
	}
	var parts []string
	if base.Scope != 0 {
		if d := Compare(base, cmpLive).Differences(); d != "" {
			parts = append(parts, d)
		}
	}
	// Gateway metrics are part of a gateway write when the plan set one;
	// a reading the preview sample carried is compared with the live one
	// (a key with 0 is a value, a missing key is unknown).
	if scope&ScopeGateways != 0 {
		for _, g := range p.Target.Gateways {
			if strings.TrimSpace(g.Addr) == "" || g.Metric <= 0 {
				continue
			}
			want, had := gatewayMetricOf(p.Live, g.Addr)
			if !had {
				continue
			}
			got, ok := gatewayMetricOf(live, g.Addr)
			if !ok || got != want {
				parts = append(parts, fmt.Sprintf("%s 目标 %s|%d，当前 %s", FieldGatewayMetric, strings.TrimSpace(g.Addr), want, metricOrUnknown(ok, got)))
			}
		}
	}
	// The interface metric is an in-scope field only when the plan set it;
	// compare the sample's reading with the live one when the sample had
	// one, keeping an unread automatic/manual source out of the comparison.
	if scope&ScopeMetric != 0 && p.Live.InterfaceMetric.Read {
		sm, lm := p.Live.InterfaceMetric, live.InterfaceMetric
		differ := !lm.Read || lm.Value != sm.Value ||
			(sm.Automatic != netcfg.Unknown && lm.Automatic != sm.Automatic)
		if differ {
			parts = append(parts, fmt.Sprintf("%s 目标 %s，当前 %s", FieldMetric, interfaceMetricLabel(sm), lm.String()))
		}
	}
	return strings.Join(parts, "；")
}

// interfaceMetricLabel renders a reading the way the metric comparison's
// target side does.
func interfaceMetricLabel(m netcfg.InterfaceMetric) string {
	switch m.Automatic {
	case netcfg.Yes:
		return "自动"
	case netcfg.No:
		return fmt.Sprintf("手动 %d", m.Value)
	}
	return fmt.Sprintf("当前 %d（自动/手动未知）", m.Value)
}

// gatewaysOf turns the gateway addresses of a sample into metric-less
// gateways (the plan's sample carries no request metrics of its own).
func gatewaysOf(addrs []string) []model.Gateway {
	out := make([]model.Gateway, 0, len(addrs))
	for _, a := range addrs {
		out = append(out, model.Gateway{Addr: a})
	}
	return out
}

func cloneStrings(vs []string) []string { return append([]string(nil), vs...) }

// aborted records that ctx ended before the step that follows: what ran
// so far stays listed, nothing further is claimed, and the outcome counts
// as blocked when nothing had been written yet.
func (o *Outcome) aborted(err error) {
	o.Blocked = !o.Written
	o.Err = err
}
