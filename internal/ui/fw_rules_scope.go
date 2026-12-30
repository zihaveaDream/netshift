package ui

import (
	"context"
	"slices"
	"strings"

	fw "netshift/internal/firewall"
)

// 一份规则经 ExpandRule 按方向、协议及两端可配对的地址族拆分后，每个组合
// 至多一项。两端均为任意时同一项覆盖双栈；ICMP 仍受自身地址族限制。
type fwEditorScope map[string][]fw.Rule

func fwEditorScopeOf(parts []fw.Rule) fwEditorScope {
	scope := make(fwEditorScope, 2)
	for _, r := range parts {
		family := fw.RulesFamilyOf(r)
		if family != fw.IPv6 {
			scope[fw.IPv4] = append(scope[fw.IPv4], r)
		}
		if family != fw.IPv4 {
			scope[fw.IPv6] = append(scope[fw.IPv6], r)
		}
	}
	return scope
}

// 原始范围独立于可变草稿，重新打开同一份高级编辑时沿用。nil 表示独立新建；
// 非空来源解析失败时保留空的已核实范围，禁止把缺失字段当成任意。
func (ed *fwRuleEditorState) freezeScope() {
	seed := ed.seeds[0]
	base := seed.before
	if base == nil {
		if len(ed.baseReq.Origin) == 0 {
			return
		}
		base = ed.baseReq.Steps[seed.stepIdx].After
	}
	parts, err := fw.ExpandRule(context.Background(), fw.Policy{}, *base)
	if err != nil {
		ed.originalScope = fwEditorScope{}
		return
	}
	ed.originalScope = fwEditorScopeOf(parts)
}

func (scope fwEditorScope) extends(parts []fw.Rule) bool {
	if scope == nil {
		return false
	}
	for family, rules := range fwEditorScopeOf(parts) {
		for _, next := range rules {
			if !slices.ContainsFunc(scope[family], func(old fw.Rule) bool {
				return fwEditorRuleCovers(old, next, family)
			}) {
				return true
			}
		}
	}
	return false
}

func fwEditorRuleCovers(old, next fw.Rule, family string) bool {
	if old.Direction != next.Direction || old.Protocol != fw.Any && old.Protocol != next.Protocol ||
		old.Program != fw.Any && cleanPathLocal(old.Program) != cleanPathLocal(next.Program) ||
		old.Service != fw.Any && !strings.EqualFold(old.Service, next.Service) ||
		old.InterfaceType != fw.Any && old.InterfaceType != next.InterfaceType {
		return false
	}
	for _, guid := range next.Interfaces {
		if !containsStr(old.Interfaces, fw.Any) && !trafficContainsNormGUID(old.Interfaces, trafficNormGUID(guid)) {
			return false
		}
	}
	for _, profile := range next.Profiles {
		if !containsStr(old.Profiles, fw.Any) && !containsStr(old.Profiles, profile) {
			return false
		}
	}
	if old.Protocol == fw.ICMPv4 || old.Protocol == fw.ICMPv6 {
		if !fwEditorICMPCovers(old.ICMP, next.ICMP) {
			return false
		}
	}
	return fwEditorPortsCover(old.LocalPort, next.LocalPort) && fwEditorPortsCover(old.RemotePort, next.RemotePort) &&
		fwEditorAddressesCover(old.LocalAddr, next.LocalAddr, family) && fwEditorAddressesCover(old.RemoteAddr, next.RemoteAddr, family)
}

// ParsePorts 已排序并合并交叠段；相邻的多个旧区间也可共同覆盖一个目标段。
func fwEditorPortsCover(old, next string) bool {
	if old == fw.Any || old == next {
		return true
	}
	if next == fw.Any {
		next = "1-65535"
	}
	before, err := fw.ParsePorts(old)
	if err != nil {
		return false
	}
	after, err := fw.ParsePorts(next)
	if err != nil {
		return false
	}
	i := 0
	for _, target := range after {
		first := target.First
		for {
			for i < len(before) && before[i].Last < first {
				i++
			}
			if i == len(before) || before[i].First > first {
				return false
			}
			if before[i].Last >= target.Last {
				break
			}
			first = before[i].Last + 1 // 小于目标末端，最大端口不会溢出。
			i++
		}
	}
	return true
}

// 按实际地址范围比较，涵盖单 IP、CIDR、离散区间及 IPv6 接口作用域。
func fwEditorAddressesCover(old, next, family string) bool {
	if old == fw.Any || old == next {
		return true
	}
	if next == fw.Any {
		next = boolOnOff(family == fw.IPv4, "0.0.0.0/0", "::/0")
	}
	before, err := fw.ParseAddresses(old)
	if err != nil {
		return false
	}
	after, err := fw.ParseAddresses(next)
	if err != nil {
		return false
	}
	slices.SortFunc(before, func(a, b fw.AddressRange) int {
		return a.First.WithZone("").Compare(b.First.WithZone(""))
	})
targets:
	for _, target := range after {
		first, last := target.First.WithZone(""), target.Last.WithZone("")
		for _, span := range before {
			if zone := span.First.Zone(); zone != "" && zone != target.First.Zone() {
				continue
			}
			if span.First.WithZone("").Compare(first) > 0 {
				return false
			}
			end := span.Last.WithZone("")
			if end.Compare(last) >= 0 {
				continue targets
			}
			if end.Compare(first) >= 0 {
				first = end.Next()
			}
		}
		return false
	}
	return true
}

// ExpandRule 已将类型和代码规范为 type:code 或 type:*。
func fwEditorICMPCovers(old, next string) bool {
	if old == fw.Any || old == next {
		return true
	}
	codes := make(map[string]map[string]bool)
	for item := range strings.SplitSeq(old, ",") {
		kind, code, _ := strings.Cut(item, ":")
		if codes[kind] == nil {
			codes[kind] = make(map[string]bool)
		}
		codes[kind][code] = true
	}
	if next == fw.Any {
		for _, set := range codes {
			if !set[fw.Any] && len(set) != 256 {
				return false
			}
		}
		return len(codes) == 256
	}
	for item := range strings.SplitSeq(next, ",") {
		kind, code, _ := strings.Cut(item, ":")
		set := codes[kind]
		if !set[fw.Any] && !set[code] && len(set) != 256 {
			return false
		}
	}
	return true
}
