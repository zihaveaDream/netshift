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
	WriteDNS                        // netcfg.ApplyDNS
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
	Request       netcfg.Request // what is written
	Write         WriteKind      // which netcfg write runs
	Metric        *int           // interface metric to set before the write, when the advanced page asks for one
	PrevStatic    string         // the static address a switch to DHCP releases, "" when already automatic
	Profile       model.Profile  // the log entry's profile
	Site          string         // the log entry's site
	Computer      string         // the log entry's computer name
	CountProfile  string         // the profile whose use counts once verified ("" for none)
	ConflictCheck bool           // the entry's policy runs the IP conflict pre-check (the form's static apply)
}

// Plan is an intent frozen against the live adapter: what would change,
// what would not, and what to watch for.
type Plan struct {
	Intent
	Identity    Identity
	Live        netcfg.Adapter // the sample the diff was computed against
	Changes     Diff           // Compare(Target, Live)
	NothingToDo bool           // every compared field matches and nothing unreadable is set: no write needed
	Notes       []string
}

// NewPlan freezes in against live: the identity, the diff and the notes.
func NewPlan(in Intent, live netcfg.Adapter) Plan {
	p := Plan{Intent: in, Identity: IdentityOf(in.Adapter), Live: live, Changes: Compare(in.Target, live)}
	p.NothingToDo = !p.Changes.HasChanges() && !p.setsUnreadable()
	p.Notes = p.notes()
	return p
}

// setsUnreadable reports whether the write sets something the adapter list
// cannot read back, which makes "already satisfied" unknowable.
func (p Plan) setsUnreadable() bool {
	if p.Metric != nil {
		return true
	}
	if p.Target.DNSAuto {
		return true
	}
	for _, g := range p.Target.Gateways {
		if g.Metric > 0 {
			return true
		}
	}
	return false
}

// ScopeFields lists the fields the write may change, in report order.
func (p Plan) ScopeFields() []string {
	var out []string
	add := func(s string) {
		out = append(out, s)
	}
	if p.Metric != nil {
		add("跃点数")
	}
	if p.Target.Scope&ScopeMode != 0 {
		add(string(FieldMode))
	}
	if p.Target.Scope&ScopeAddresses != 0 {
		add(string(FieldAddress))
	}
	if p.Target.Scope&ScopeGateways != 0 {
		add(string(FieldGateway))
	}
	if p.Target.Scope&ScopeDNS != 0 {
		add(string(FieldDNS))
	}
	return out
}

func (p Plan) notes() []string {
	var notes []string
	live := p.Live
	switch {
	case p.NothingToDo:
		notes = append(notes, "已符合目标，无需写入")
	case p.Target.DHCP && !live.DHCP:
		notes = append(notes, "切换为自动获取会释放当前静态地址"+ipIn(live.CurrentIP())+"，租约需等待数秒")
	case !p.Target.DHCP && live.DHCP:
		notes = append(notes, "切换为静态地址会离开 DHCP，当前地址"+ipIn(live.CurrentIP())+"将被替换")
	}
	if !live.Up {
		notes = append(notes, "网卡未连接：写入可以执行，但地址在重新连接后才生效")
	}
	if p.Metric != nil {
		notes = append(notes, fmt.Sprintf("接口跃点数设为 %d：网卡列表不提供接口跃点，结果中标为未验证", *p.Metric))
	}
	for _, g := range p.Target.Gateways {
		if g.Metric > 0 {
			notes = append(notes, fmt.Sprintf("网关 %s 的跃点数 %d 无法从网卡列表回读，结果中标为未验证", g.Addr, g.Metric))
			break
		}
	}
	if p.Target.DNSAuto {
		notes = append(notes, "DNS 设为自动获取：网卡列表不提供 DNS 来源，结果中标为未验证")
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
	if p.NothingToDo {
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
	if p.Metric == nil {
		kept = append(kept, "跃点数")
	}
	for _, f := range []struct {
		scope Scope
		name  string
	}{{ScopeMode, string(FieldMode)}, {ScopeAddresses, string(FieldAddress)}, {ScopeGateways, string(FieldGateway)}, {ScopeDNS, string(FieldDNS)}} {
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
		return ScopeMode | ScopeAddresses | ScopeGateways | ScopeDNS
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
// names a field the write kind does not set, or the adapters differ.
func (p Plan) Validate() error {
	if extra := p.Target.Scope &^ kindScope(p.Write); extra != 0 {
		return fmt.Errorf("验证范围（%d）超出了写入（%s）所改的字段：%d", p.Target.Scope, p.Write, extra)
	}
	if p.Request.Adapter == "" || (p.Target.Adapter != "" && p.Target.Adapter != p.Request.Adapter) {
		return fmt.Errorf("计划缺少网卡或网卡不一致：%q / %q", p.Request.Adapter, p.Target.Adapter)
	}
	return nil
}

// Executor is the system boundary of Execute: production fills it from
// netcfg and the store, tests from fakes. SaveSnapshot is the hook a
// persistent snapshot (2E) plugs into: when it fails, nothing is written.
type Executor struct {
	Write         func(netcfg.Request) ([]string, error)
	WriteAddr     func(netcfg.Request) ([]string, error)
	WriteGateways func(string, []model.Gateway) ([]string, error)
	WriteDNS      func(string, []string) ([]string, error)
	SetMetric     func(string, int) error
	Read          func() ([]netcfg.Adapter, error)
	SaveSnapshot  func(Plan, netcfg.Adapter) (string, error)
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
	Blocked     bool
	Written     bool
	Scope       []string // the fields the plan could change, for the report
	Steps       []Step
	Result      Result
	Lease       LeaseResult
	SnapshotID  string
	Err         error
}

// Success reports whether the configuration counts as applied: a static
// write verified in every asked-for field, or a switch to DHCP read back on
// a fresh sample (the lease is reported beside it, see LeaseResult). A
// write that failed or was cut short is not a success, whatever a zero
// Result says.
func (o Outcome) Success() bool {
	if !o.Written || o.Err != nil {
		return false
	}
	if o.Lease.Status != LeaseNone {
		return o.Lease.Success()
	}
	return o.Result.AdapterName != "" && o.Result.Status.Success()
}

// Summary is the one line the status bar shows after the write's own words.
func (o Outcome) Summary() string {
	switch {
	case o.Blocked:
		return o.Err.Error()
	case o.NothingToDo:
		return "[" + o.Result.AdapterName + "] 已符合目标（" + strings.Join(o.Scope, "、") + "），未写入"
	case o.Lease.Status != LeaseNone:
		return o.Lease.Summary()
	case o.Result.AdapterName != "":
		return o.Result.Summary()
	default:
		return o.Err.Error()
	}
}

// Execute runs plan against ex, serially: it reads the adapters and checks
// the identity, skips what the live state already satisfies, saves the
// snapshot through the hook when there is one, writes, and reads the result
// back. ctx is checked before every step and during the read-backs; the
// netsh commands themselves run under netcfg's own timeout, as before.
func Execute(ctx context.Context, plan Plan, ex Executor, opts ExecuteOptions) Outcome {
	var o Outcome
	if err := plan.Validate(); err != nil {
		o.Blocked, o.Err = true, fmt.Errorf("计划无效，未执行任何写入：%w", err)
		return o
	}
	if err := ctx.Err(); err != nil {
		o.aborted(err)
		return o
	}
	list, err := ex.Read()
	if err != nil {
		o.Blocked, o.Err = true, fmt.Errorf("读取网卡信息失败，未执行任何写入：%w", err)
		return o
	}
	live, found := plan.Identity.Find(list)
	if !found {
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
		o.Result = Result{Status: StatusVerified, AdapterName: live.Name, Adapter: live, List: list,
			Seen: true, Found: true, LatestOK: true, Sampled: true, Samples: 1, Diff: fresh.Changes}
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
	if plan.Metric != nil {
		if err := ctx.Err(); err != nil {
			o.aborted(err)
			return o
		}
		st := Step{Name: fmt.Sprintf("接口跃点数 → %d", *plan.Metric)}
		if st.Err = ex.SetMetric(live.Name, *plan.Metric); st.Err != nil {
			st.Err = fmt.Errorf("设置接口跃点数失败：%w", st.Err)
			o.Steps = append(o.Steps, st)
			o.Err = st.Err
			return o
		}
		o.Steps = append(o.Steps, st)
		o.Written = true
	}
	if err := ctx.Err(); err != nil {
		o.aborted(err)
		return o
	}
	st := Step{Name: plan.Write.String()}
	req := plan.Request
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
		ran, st.Err = ex.WriteDNS(live.Name, req.DNS)
	}
	st.Commands = ran
	o.Steps = append(o.Steps, st)
	o.Written = true
	if st.Err != nil {
		o.Err = fmt.Errorf("%s 失败：%w", plan.Write, st.Err)
		return o
	}
	if err := ctx.Err(); err != nil {
		o.aborted(err)
		return o
	}
	if plan.Target.DHCP {
		lctx, cancel := context.WithTimeout(ctx, opts.LeaseTimeout)
		defer cancel()
		o.Lease = WaitLease(lctx, live.Name, plan.PrevStatic, ex.Read, LeaseOptions{
			Interval: opts.LeaseInterval, FirstDelay: opts.LeaseFirstDelay, SameAfter: opts.LeaseSameAfter,
			Now: opts.Now, OnUpdate: opts.OnUpdate,
		})
		if o.Lease.Status == LeaseCanceled {
			o.Err = context.Canceled
		}
		return o
	}
	sctx, cancel := context.WithTimeout(ctx, opts.StaticTimeout)
	defer cancel()
	o.Result = Wait(sctx, plan.Target, ex.Read, Options{Interval: opts.Interval, Now: opts.Now, OnUpdate: opts.OnUpdate})
	if o.Result.Status == StatusCanceled {
		o.Err = context.Canceled
	}
	return o
}

// aborted records that ctx ended before the step that follows: what ran
// so far stays listed, nothing further is claimed, and the outcome counts
// as blocked when nothing had been written yet.
func (o *Outcome) aborted(err error) {
	o.Blocked = !o.Written
	o.Err = err
}
