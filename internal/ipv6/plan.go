package ipv6

import (
	"errors"
	"fmt"
	"strings"
)

// StepKind is what one change step does.
type StepKind int

const (
	StepAddAddress StepKind = iota + 1
	StepRemoveAddress
	StepSetDNSAuto
	StepSetDNSManual
)

// String names the step kind for the UI.
func (k StepKind) String() string {
	switch k {
	case StepAddAddress:
		return "添加地址"
	case StepRemoveAddress:
		return "删除地址"
	case StepSetDNSAuto:
		return "DNS 自动"
	case StepSetDNSManual:
		return "DNS 手动"
	}
	return "未知步骤"
}

// Step is one validated change to the selected interface: add or remove one
// manual address with its prefix, or set the IPv6 DNS source. Only manual
// addresses ever appear here; link-local and automatic addresses are never
// named by a step.
type Step struct {
	Kind    StepKind `json:"kind"`
	Address Address  `json:"address,omitempty"`
	Servers []string `json:"servers,omitempty"`
}

// String renders the step for the preview list and the status bar.
func (s Step) String() string {
	switch s.Kind {
	case StepAddAddress:
		return "添加手动地址 " + s.Address.String()
	case StepRemoveAddress:
		return "删除手动地址 " + s.Address.String()
	case StepSetDNSAuto:
		return "IPv6 DNS 设为自动（DHCP / 路由器通告）"
	case StepSetDNSManual:
		return "IPv6 DNS 设为手动：" + strings.Join(s.Servers, "，")
	}
	return "未知步骤"
}

// Validate checks that the step carries exactly the fields its kind needs.
func (s Step) Validate() error {
	switch s.Kind {
	case StepAddAddress, StepRemoveAddress:
		if _, err := NewManualAddress(s.Address.IP, s.Address.Prefix); err != nil {
			return err
		}
		if len(s.Servers) > 0 {
			return errors.New("地址步骤不应携带 DNS 服务器")
		}
	case StepSetDNSAuto:
		if strings.TrimSpace(s.Address.IP) != "" || len(s.Servers) > 0 {
			return errors.New("自动 DNS 步骤不应携带地址或服务器")
		}
	case StepSetDNSManual:
		if strings.TrimSpace(s.Address.IP) != "" {
			return errors.New("手动 DNS 步骤不应携带地址")
		}
		if _, err := ValidateDNSServers(s.Servers); err != nil {
			return err
		}
	default:
		return fmt.Errorf("未知的 IPv6 步骤类型：%d", int(s.Kind))
	}
	return nil
}

// DNSRequest is the IPv6 DNS part of a request: keep the current source,
// hand it to automatic configuration, or set the listed manual servers.
type DNSRequest struct {
	Mode    DNSMode  `json:"mode"`
	Servers []string `json:"servers,omitempty"`
}

// Request is what the user selected on the IPv6 page: manual addresses to
// add or remove and the DNS mode.
type Request struct {
	Add    []Address  `json:"add,omitempty"`
	Remove []Address  `json:"remove,omitempty"`
	DNS    DNSRequest `json:"dns"`
}

// Empty reports whether the request selects nothing at all.
func (r Request) Empty() bool {
	return len(r.Add) == 0 && len(r.Remove) == 0 && r.DNS.Mode == DNSKeep
}

// Plan is the validated change to one interface: the frozen before state
// (the base of the restore record) and the ordered steps to run.
type Plan struct {
	Target Target `json:"target"`
	Before State  `json:"before"`
	Steps  []Step `json:"steps,omitempty"`
	Empty  bool   `json:"empty,omitempty"`
}

// Summary renders the plan for the preview and the status bar.
func (p Plan) Summary() string {
	if len(p.Steps) == 0 {
		return "已符合目标，无需写入"
	}
	parts := make([]string, 0, len(p.Steps))
	for _, s := range p.Steps {
		parts = append(parts, s.String())
	}
	return strings.Join(parts, "；")
}

// Clone copies a plan deeply.
func (p Plan) Clone() Plan {
	out := p
	out.Before = CloneState(p.Before)
	out.Steps = make([]Step, len(p.Steps))
	for i, s := range p.Steps {
		out.Steps[i] = Step{Kind: s.Kind, Address: s.Address, Servers: append([]string(nil), s.Servers...)}
	}
	return out
}

// canonicalAddressMap indexes the state's addresses by canonical IP.
func canonicalAddressMap(addresses []Address) (map[string]Address, error) {
	out := make(map[string]Address, len(addresses))
	for _, a := range addresses {
		ip, err := parseIPv6(a.IP)
		if err != nil {
			return nil, fmt.Errorf("当前 IPv6 地址 %q 无法解析，字段未知：%w", a.IP, err)
		}
		out[ip.String()] = a
	}
	return out, nil
}

// requireRestorableDNS refuses a DNS change whose before state could not be
// written into a verifiable restore record and later restored exactly.
func requireRestorableDNS(b DNSState) error {
	if !b.Known() {
		return errors.New("当前 IPv6 DNS 来源未知，无法在修改前保存可验证的恢复记录，未生成计划")
	}
	if b.Mode == DNSManual {
		if len(b.Servers) == 0 {
			return errors.New("当前手动 DNS 列表为空，无法保存可验证的恢复记录，未生成计划")
		}
		for _, s := range b.Servers {
			if _, err := parseIPv6(s); err != nil {
				return fmt.Errorf("当前 IPv6 DNS 服务器 %q 无法解析，无法保存可验证的恢复记录，未生成计划", s)
			}
		}
	}
	return nil
}

// BuildPlan validates req against the before state and returns the ordered
// steps that reach it, or an error explaining why nothing may be written.
// It never writes and never plans a step against a field it could not read:
// an unknown interface identity, unknown address origin, unknown DNS source
// or a prefix mismatch refuses the plan.
func BuildPlan(before State, req Request) (Plan, error) {
	if err := before.Target.Validate(); err != nil {
		return Plan{}, fmt.Errorf("所选接口身份字段不完整，不能生成 IPv6 计划：%w", err)
	}
	switch req.DNS.Mode {
	case DNSKeep, DNSAuto, DNSManual:
	default:
		return Plan{}, errors.New("未知的 IPv6 DNS 模式")
	}
	existing, err := canonicalAddressMap(before.Addresses)
	if err != nil {
		return Plan{}, fmt.Errorf("%w，未生成计划", err)
	}
	plan := Plan{Target: before.Target, Before: CloneState(before)}
	var steps []Step

	// Adds first: a new manual address may not collide with any address the
	// interface already holds (same IP with another prefix or another origin).
	added := map[string]bool{}
	for i, raw := range req.Add {
		addr, err := NormalizeManualAddress(raw)
		if err != nil {
			return Plan{}, fmt.Errorf("新增地址 %d：%w", i+1, err)
		}
		if added[addr.IP] {
			return Plan{}, fmt.Errorf("新增地址重复：%s", addr.String())
		}
		added[addr.IP] = true
		if cur, ok := existing[addr.IP]; ok {
			switch {
			case cur.Prefix != addr.Prefix:
				return Plan{}, fmt.Errorf("地址 %s 已存在（当前前缀 /%d），与请求的前缀 /%d 不一致，未生成计划", addr.IP, cur.Prefix, addr.Prefix)
			case cur.Origin == OriginManual:
				return Plan{}, fmt.Errorf("地址 %s 已是手动地址，无需重复添加", addr.String())
			default:
				return Plan{}, fmt.Errorf("地址 %s 已由系统配置（来源：%s），不会改为手动地址", addr.String(), cur.Origin.String())
			}
		}
		steps = append(steps, Step{Kind: StepAddAddress, Address: addr})
	}

	// Removes: only addresses the snapshot holds as manual, with the prefix
	// the snapshot holds. Link-local, automatic and unknown-origin addresses
	// are kept.
	removed := map[string]bool{}
	for i, raw := range req.Remove {
		ip, err := parseIPv6(raw.IP)
		if err != nil {
			return Plan{}, fmt.Errorf("要删除的地址 %d：%w", i+1, err)
		}
		canon := ip.String()
		if raw.Prefix < 1 || raw.Prefix > 128 {
			return Plan{}, fmt.Errorf("要删除的地址 %s 前缀长度无效：/%d", canon, raw.Prefix)
		}
		if removed[canon] {
			return Plan{}, fmt.Errorf("要删除的地址重复：%s/%d", canon, raw.Prefix)
		}
		removed[canon] = true
		cur, ok := existing[canon]
		if !ok {
			return Plan{}, fmt.Errorf("要删除的地址 %s/%d 当前不存在，请重新读取", canon, raw.Prefix)
		}
		if cur.Prefix != raw.Prefix {
			return Plan{}, fmt.Errorf("地址 %s 的当前前缀为 /%d，与所选 /%d 不一致，请重新读取", canon, cur.Prefix, raw.Prefix)
		}
		switch cur.Origin {
		case OriginManual:
			if _, err := NewManualAddress(canon, cur.Prefix); err != nil {
				return Plan{}, fmt.Errorf("地址 %s 是受保护地址（%s），不会删除", cur.String(), err.Error())
			}
		case OriginUnknown:
			return Plan{}, fmt.Errorf("地址 %s 来源未知，无法确认是手动地址，不会删除", cur.String())
		default:
			return Plan{}, fmt.Errorf("地址 %s 由系统配置（来源：%s），属于保留地址，不会删除", cur.String(), cur.Origin.String())
		}
		steps = append(steps, Step{Kind: StepRemoveAddress, Address: Address{IP: canon, Prefix: cur.Prefix, Origin: OriginManual}})
	}

	// DNS: keep runs nothing; auto or manual only plan a step when the
	// interface is not already in that state.
	switch req.DNS.Mode {
	case DNSKeep:
	case DNSAuto:
		if before.DNS.Mode != DNSAuto {
			if err := requireRestorableDNS(before.DNS); err != nil {
				return Plan{}, err
			}
			steps = append(steps, Step{Kind: StepSetDNSAuto})
		}
	case DNSManual:
		servers, err := ValidateDNSServers(req.DNS.Servers)
		if err != nil {
			return Plan{}, err
		}
		if before.DNS.Mode == DNSManual && sameServersOrder(before.DNS.Servers, servers) {
			break
		}
		if err := requireRestorableDNS(before.DNS); err != nil {
			return Plan{}, err
		}
		steps = append(steps, Step{Kind: StepSetDNSManual, Servers: servers})
	}

	plan.Steps = steps
	plan.Empty = len(steps) == 0
	return plan, nil
}

// addressKey names one address by canonical IP and prefix.
func addressKey(a Address) string {
	ip := a.IP
	if c, err := CanonicalIP(a.IP); err == nil {
		ip = c
	}
	return fmt.Sprintf("%s/%d", ip, a.Prefix)
}

// addressSet indexes addresses by IP and prefix, keeping the origin with each.
func addressSet(list []Address) map[string]Address {
	out := make(map[string]Address, len(list))
	for _, a := range list {
		out[addressKey(a)] = a
	}
	return out
}

// addressSetDiff lists the addresses that differ between two lists by IP,
// prefix or origin.
func addressSetDiff(before, after []Address) []string {
	b := addressSet(before)
	a := addressSet(after)
	var out []string
	for k, x := range b {
		y, ok := a[k]
		if !ok {
			out = append(out, "缺少 "+x.String())
			continue
		}
		if y.Origin != x.Origin {
			out = append(out, fmt.Sprintf("%s 来源为%s，预期%s", x.String(), y.Origin.String(), x.Origin.String()))
		}
	}
	for k, y := range a {
		if _, ok := b[k]; !ok {
			out = append(out, "多出 "+y.String())
		}
	}
	return out
}

// Verify checks the read-back after the plan's steps ran. It reports:
//   - the interface identity still matches the plan's target;
//   - every added address is present as a manual address with its prefix;
//   - every removed address is gone;
//   - every other address the interface held before (link-local, automatic
//     and untouched manual addresses) is still there with the same prefix and
//     origin;
//   - when the plan sets DNS, the read-back DNS source is the one asked for
//     and, for manual servers, the same servers in the same order.
//
// The returned list is empty when the plan is verified.
func Verify(plan Plan, after State) []string {
	if why := CheckIdentity(plan.Target, after); why != "" {
		return []string{"回读接口身份不一致：" + why}
	}
	byIP := map[string]Address{}
	for _, a := range after.Addresses {
		if ip, err := parseIPv6(a.IP); err == nil {
			byIP[ip.String()] = a
		}
	}
	var out []string
	touched := map[string]bool{}
	for _, step := range plan.Steps {
		switch step.Kind {
		case StepAddAddress:
			ip := step.Address.IP
			touched[ip] = true
			cur, ok := byIP[ip]
			if !ok {
				out = append(out, fmt.Sprintf("新增地址 %s 未出现在回读结果中", step.Address.String()))
				continue
			}
			if cur.Prefix != step.Address.Prefix {
				out = append(out, fmt.Sprintf("新增地址 %s 的前缀回读为 /%d，预期 /%d", ip, cur.Prefix, step.Address.Prefix))
			}
			if cur.Origin != OriginManual {
				out = append(out, fmt.Sprintf("新增地址 %s 回读来源为%s，预期为手动", ip, cur.Origin.String()))
			}
		case StepRemoveAddress:
			ip := step.Address.IP
			touched[ip] = true
			if cur, ok := byIP[ip]; ok {
				out = append(out, fmt.Sprintf("要删除的地址 %s 仍存在（回读前缀 /%d，来源 %s）", ip, cur.Prefix, cur.Origin.String()))
			}
		case StepSetDNSAuto:
			if after.DNS.Mode != DNSAuto {
				out = append(out, fmt.Sprintf("IPv6 DNS 来源回读为%s，预期为自动", after.DNS.StateLabel()))
			}
		case StepSetDNSManual:
			if after.DNS.Mode != DNSManual {
				out = append(out, fmt.Sprintf("IPv6 DNS 来源回读为%s，预期为手动", after.DNS.StateLabel()))
				continue
			}
			if !sameServersOrder(after.DNS.Servers, step.Servers) {
				out = append(out, fmt.Sprintf("IPv6 DNS 服务器回读为 [%s]，预期为 [%s]（值和顺序都需一致）",
					strings.Join(after.DNS.Servers, ", "), strings.Join(step.Servers, ", ")))
			}
		}
	}
	for _, a := range plan.Before.Addresses {
		ip := a.IP
		if c, err := CanonicalIP(a.IP); err == nil {
			ip = c
		}
		if touched[ip] {
			continue
		}
		cur, ok := byIP[ip]
		if !ok {
			out = append(out, fmt.Sprintf("原有地址 %s 在回读结果中缺失（链路本地和自动地址必须保留）", addressKey(a)))
			continue
		}
		if cur.Prefix != a.Prefix {
			out = append(out, fmt.Sprintf("原有地址 %s 的前缀回读为 /%d，预期保持 /%d", ip, cur.Prefix, a.Prefix))
		}
		if cur.Origin != a.Origin {
			out = append(out, fmt.Sprintf("原有地址 %s 的来源回读为%s，预期保持%s", ip, cur.Origin.String(), a.Origin.String()))
		}
	}
	return out
}

// ChangedDNS reports whether any step sets the IPv6 DNS source.
func ChangedDNS(steps []Step) bool {
	for _, s := range steps {
		if s.Kind == StepSetDNSAuto || s.Kind == StepSetDNSManual {
			return true
		}
	}
	return false
}

// RestorePlan builds the steps that put the forward steps back, from the
// before state saved in the restore record before the change: address steps
// are reversed in reverse order, and a DNS step is put back to the recorded
// source and servers. It fails when the record cannot express the DNS
// restore or carries an invalid step.
func RestorePlan(before State, steps []Step) (Plan, error) {
	if err := before.Target.Validate(); err != nil {
		return Plan{}, fmt.Errorf("恢复记录的接口身份不完整：%w", err)
	}
	plan := Plan{Target: before.Target, Before: CloneState(before)}
	dnsDone := false
	var out []Step
	for i := len(steps) - 1; i >= 0; i-- {
		s := steps[i]
		if err := s.Validate(); err != nil {
			return Plan{}, fmt.Errorf("恢复记录第 %d 步无效：%w", i+1, err)
		}
		switch s.Kind {
		case StepAddAddress:
			out = append(out, Step{Kind: StepRemoveAddress, Address: s.Address})
		case StepRemoveAddress:
			out = append(out, Step{Kind: StepAddAddress, Address: s.Address})
		case StepSetDNSAuto, StepSetDNSManual:
			if dnsDone {
				continue
			}
			dnsDone = true
			rs, err := restoreDNSStep(before.DNS)
			if err != nil {
				return Plan{}, err
			}
			out = append(out, rs)
		}
	}
	plan.Steps = out
	plan.Empty = len(out) == 0
	return plan, nil
}

// CheckUndoStep 仅撤销仍能归属到本次操作的变更。回读已是原值时无需重写；
// 地址来源、前缀或 DNS 值被外部修改时保留现场。
func CheckUndoStep(before State, forward Step, live State) (bool, error) {
	if why := CheckIdentity(before.Target, live); why != "" {
		return false, errors.New(why)
	}
	switch forward.Kind {
	case StepAddAddress, StepRemoveAddress:
		for _, cur := range live.Addresses {
			ip, err := CanonicalIP(cur.IP)
			if err != nil || ip != forward.Address.IP {
				continue
			}
			if !cur.Manual() || cur.Prefix != forward.Address.Prefix {
				return false, fmt.Errorf("地址 %s 的来源或前缀与本次变更不一致，已保留现场", ip)
			}
			return forward.Kind == StepAddAddress, nil
		}
		return forward.Kind == StepRemoveAddress, nil
	case StepSetDNSAuto, StepSetDNSManual:
		if before.DNS.Mode == live.DNS.Mode && (live.DNS.Mode == DNSAuto || sameServersOrder(before.DNS.Servers, live.DNS.Servers)) {
			return false, nil
		}
		if forward.Kind == StepSetDNSAuto && live.DNS.Mode == DNSAuto {
			return true, nil
		}
		// 多条 DNS 命令可能只成功写入了本次指定的前几项。
		n := len(live.DNS.Servers)
		if forward.Kind == StepSetDNSManual && live.DNS.Mode == DNSManual && n > 0 && n <= len(forward.Servers) && sameServersOrder(live.DNS.Servers, forward.Servers[:n]) {
			return true, nil
		}
		return false, errors.New("DNS 来源或服务器不符合本次写入，已保留现场")
	}
	return false, errors.New("未知的恢复步骤")
}

// restoreDNSStep is the step that returns the DNS source to the recorded
// before state.
func restoreDNSStep(b DNSState) (Step, error) {
	switch b.Mode {
	case DNSAuto:
		return Step{Kind: StepSetDNSAuto}, nil
	case DNSManual:
		servers, err := ValidateDNSServers(b.Servers)
		if err != nil {
			return Step{}, fmt.Errorf("恢复记录的 DNS 服务器无效：%w", err)
		}
		return Step{Kind: StepSetDNSManual, Servers: servers}, nil
	}
	return Step{}, errors.New("恢复记录的 IPv6 DNS 来源未知，无法恢复 DNS")
}

// VerifyRestored checks the read-back after a rollback: the interface
// identity matches, the address set (IP, prefix and origin) is the recorded
// before set again, and when the rolled-back steps touched DNS the DNS state
// is the recorded one again.
func VerifyRestored(before State, after State, dnsTouched bool) []string {
	if why := CheckIdentity(before.Target, after); why != "" {
		return []string{"回滚后接口身份不一致：" + why}
	}
	var out []string
	b := addressSet(before.Addresses)
	a := addressSet(after.Addresses)
	for k, x := range b {
		y, ok := a[k]
		if !ok {
			out = append(out, fmt.Sprintf("回滚后缺少原有地址 %s（来源 %s）", x.String(), x.Origin.String()))
			continue
		}
		if y.Origin != x.Origin {
			out = append(out, fmt.Sprintf("回滚后原有地址 %s 的来源为%s，预期%s", x.String(), y.Origin.String(), x.Origin.String()))
		}
	}
	for k, y := range a {
		if _, ok := b[k]; !ok {
			out = append(out, fmt.Sprintf("回滚后仍存在本次变更的地址 %s（来源 %s）", y.String(), y.Origin.String()))
		}
	}
	if dnsTouched {
		if after.DNS.Mode != before.DNS.Mode {
			out = append(out, fmt.Sprintf("回滚后 IPv6 DNS 来源为%s，预期%s", after.DNS.StateLabel(), before.DNS.StateLabel()))
		} else if before.DNS.Mode == DNSManual && !sameServersOrder(after.DNS.Servers, before.DNS.Servers) {
			out = append(out, fmt.Sprintf("回滚后 IPv6 DNS 服务器为 [%s]，预期为 [%s]",
				strings.Join(after.DNS.Servers, ", "), strings.Join(before.DNS.Servers, ", ")))
		}
	}
	return out
}

// SameSteps reports whether two step lists are the same steps in order.
func SameSteps(a, b []Step) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Kind != b[i].Kind {
			return false
		}
		if a[i].Address != b[i].Address {
			return false
		}
		if !sameServersOrder(a[i].Servers, b[i].Servers) {
			return false
		}
	}
	return true
}
