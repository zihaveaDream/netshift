package firewall

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// ChangeRuleMatchesTarget 比较持久规则条件是否与目标一致；忽略实例流水号与标签。
// 双方内部标识均明确给出时必须一致。
func ChangeRuleMatchesTarget(got, want Rule) bool {
	if strings.TrimSpace(got.ID.Name) != "" && strings.TrimSpace(want.ID.Name) != "" &&
		!strings.EqualFold(got.ID.Name, want.ID.Name) {
		return false
	}
	if got.Name != want.Name || got.Description != want.Description || got.Group != want.Group {
		return false
	}
	if len(got.Missing) != 0 || got.Extra["UnsupportedConditions"] != "" {
		return false
	}
	return ChangeSameConditions(got, want)
}

// ChangeSameConditions 只比较条件与启停，不比较 ID（供补偿现值归属检查）。
func ChangeSameConditions(got, want Rule) bool {
	if got.Enabled != want.Enabled {
		return false
	}
	if normDir(got.Direction) != normDir(want.Direction) || !strings.EqualFold(strings.TrimSpace(got.Action), strings.TrimSpace(want.Action)) {
		return false
	}
	if normProto(got.Protocol) != normProto(want.Protocol) {
		return false
	}
	if !icmpEqual(got.ICMP, want.ICMP) {
		return false
	}
	if normPath(got.Program) != normPath(want.Program) {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(got.Service), strings.TrimSpace(want.Service)) {
		return false
	}
	if normPortsForCompare(got.LocalPort) != normPortsForCompare(want.LocalPort) ||
		normPortsForCompare(got.RemotePort) != normPortsForCompare(want.RemotePort) {
		return false
	}
	if normAddrsForCompare(got.LocalAddr) != normAddrsForCompare(want.LocalAddr) ||
		normAddrsForCompare(got.RemoteAddr) != normAddrsForCompare(want.RemoteAddr) {
		return false
	}
	if !stringSetsEqualFoldAny(got.Interfaces, want.Interfaces, true) {
		return false
	}
	if !stringSetsEqualFoldAny(got.Profiles, want.Profiles, false) {
		return false
	}
	if strings.TrimSpace(want.InterfaceType) != "" && !strings.EqualFold(strings.TrimSpace(got.InterfaceType), strings.TrimSpace(want.InterfaceType)) {
		return false
	}
	return true
}

func icmpEqual(a, b string) bool {
	ta, tb := strings.TrimSpace(a), strings.TrimSpace(b)
	if anyValue(ta) && anyValue(tb) {
		return true
	}
	return strings.EqualFold(ta, tb)
}

func normPortsForCompare(s string) string {
	if anyValue(s) {
		return Any
	}
	if n, err := NormalizePorts(s); err == nil {
		return n
	}
	return strings.TrimSpace(s)
}

func normAddrsForCompare(s string) string {
	if anyValue(s) {
		return Any
	}
	ranges, err := ParseAddresses(s)
	if err != nil {
		return strings.TrimSpace(s)
	}
	texts := make([]string, 0, len(ranges))
	for _, r := range ranges {
		texts = append(texts, r.Text)
	}
	slices.Sort(texts)
	return strings.Join(texts, ",")
}

func stringSetsEqualFoldAny(a, b []string, guid bool) bool {
	aAll := len(a) > 0 && listHasAny(a)
	bAll := len(b) > 0 && listHasAny(b)
	if aAll || bAll {
		return aAll && bAll
	}
	return sameStringSetFoldGuid(a, b, guid)
}

func sameStringSetFoldGuid(a, b []string, guid bool) bool {
	norm := func(list []string) []string {
		var out []string
		seen := map[string]bool{}
		for _, s := range list {
			s = strings.TrimSpace(s)
			if guid {
				s = normGUID(s)
			}
			s = strings.ToLower(s)
			if s == "" || seen[s] {
				continue
			}
			seen[s] = true
			out = append(out, s)
		}
		slices.Sort(out)
		return out
	}
	return slices.Equal(norm(a), norm(b))
}

// ChangeExpectedActive 判断规则按当前接口、配置文件和合并设置是否应进入活动策略。
func ChangeExpectedActive(p Policy, r Rule) (bool, string) {
	return ruleExpectedActive(p, r)
}

func ruleAnyValue(s string) string {
	if anyValue(s) {
		return Any
	}
	return strings.TrimSpace(s)
}

func portRangesOf(s string) ([]PortRange, error) {
	if anyValue(s) {
		return []PortRange{{First: 1, Last: 65535}}, nil
	}
	return ParsePorts(s)
}

func mergePortRanges(in []PortRange) []PortRange {
	if len(in) == 0 {
		return nil
	}
	out := slices.Clone(in)
	slices.SortFunc(out, func(a, b PortRange) int { return int(a.First) - int(b.First) })
	res := out[:0]
	for _, r := range out {
		if n := len(res); n > 0 && uint32(r.First) <= uint32(res[n-1].Last)+1 && res[n-1].Last < 65535 {
			res[n-1].Last = max(res[n-1].Last, r.Last)
		} else {
			res = append(res, r)
		}
	}
	return res
}

func subtractPortRangeList(base, minus []PortRange) []PortRange {
	cur := mergePortRanges(base)
	for _, m := range minus {
		var next []PortRange
		for _, b := range cur {
			if m.Last < b.First || m.First > b.Last {
				next = append(next, b)
				continue
			}
			if m.First > b.First {
				next = append(next, PortRange{First: b.First, Last: m.First - 1})
			}
			if m.Last < b.Last {
				next = append(next, PortRange{First: m.Last + 1, Last: b.Last})
			}
		}
		cur = next
	}
	return mergePortRanges(cur)
}

func intersectPortRangeList(a, b []PortRange) []PortRange {
	var out []PortRange
	for _, x := range a {
		for _, y := range b {
			f, l := max(x.First, y.First), min(x.Last, y.Last)
			if f <= l {
				out = append(out, PortRange{First: f, Last: l})
			}
		}
	}
	return mergePortRanges(out)
}

func portRangesText(ranges []PortRange) string {
	if len(ranges) == 0 {
		return ""
	}
	var parts []string
	for _, r := range ranges {
		if r.First == r.Last {
			parts = append(parts, fmt.Sprint(r.First))
		} else {
			parts = append(parts, fmt.Sprintf("%d-%d", r.First, r.Last))
		}
	}
	return strings.Join(parts, ",")
}

func portSetIntersectText(a, b string) (string, bool) {
	x, err1 := portRangesOf(a)
	y, err2 := portRangesOf(b)
	if err1 != nil || err2 != nil {
		return "", false
	}
	out := intersectPortRangeList(x, y)
	if len(out) == 0 {
		return "", false
	}
	return portRangesText(out), true
}

func addrSetsOverlap(a, b string) bool {
	if anyValue(a) || anyValue(b) {
		return true
	}
	x, err1 := ParseAddresses(a)
	y, err2 := ParseAddresses(b)
	if err1 != nil || err2 != nil {
		return true
	}
	for _, ra := range x {
		for _, rb := range y {
			if ra.First.BitLen() != rb.First.BitLen() {
				continue
			}
			if ra.First.Compare(rb.Last) <= 0 && rb.First.Compare(ra.Last) <= 0 {
				return true
			}
		}
	}
	return false
}

// subtractAddressRanges 计算 base（nil 表示任意两族）减去 minus 的精确区间并集。
// 返回 isAny 表示结果覆盖两族全域（不截断成段）。maxItems 限制单结果段数。
func subtractAddressRanges(base, minus []AddressRange, maxItems int) (text string, isAny bool, err error) {
	type iv struct{ f, l netip.Addr }
	var cur []iv
	if base == nil {
		v4f, v4l, err1 := mustParsePair("0.0.0.0", "255.255.255.255")
		v6f, v6l, err2 := mustParsePair("::", "ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff")
		if err1 != nil || err2 != nil {
			return "", false, fmt.Errorf("地址常量解析失败")
		}
		cur = append(cur, iv{v4f, v4l}, iv{v6f, v6l})
	} else {
		for _, r := range base {
			cur = append(cur, iv{r.First, r.Last})
		}
	}
	for _, m := range minus {
		var next []iv
		for _, c := range cur {
			if c.f.BitLen() != m.First.BitLen() || m.Last.Compare(c.f) < 0 || m.First.Compare(c.l) > 0 {
				next = append(next, c)
				continue
			}
			if m.First.Compare(c.f) > 0 {
				if prev := m.First.Prev(); prev.IsValid() {
					next = append(next, iv{c.f, prev})
				}
			}
			if m.Last.Compare(c.l) < 0 {
				if nxt := m.Last.Next(); nxt.IsValid() {
					next = append(next, iv{nxt, c.l})
				}
			}
		}
		cur = next
	}
	var items []string
	for _, c := range cur {
		if c.f.Compare(c.l) == 0 {
			items = append(items, c.f.String())
		} else {
			items = append(items, c.f.String()+"-"+c.l.String())
		}
	}
	if len(items) == 0 {
		return "", false, nil
	}
	if maxItems > 0 && len(items) > maxItems {
		return "", false, fmt.Errorf("补集地址段过多（%d 段，超过 %d 段上限），请改用接口或端口收窄", len(items), maxItems)
	}
	return strings.Join(items, ","), false, nil
}

func mustParsePair(f, l string) (netip.Addr, netip.Addr, error) {
	fa, err := netip.ParseAddr(f)
	if err != nil {
		return netip.Addr{}, netip.Addr{}, err
	}
	la, err := netip.ParseAddr(l)
	if err != nil {
		return netip.Addr{}, netip.Addr{}, err
	}
	return fa, la, nil
}

func freshCreateRuleID(template RuleID, device, name string) RuleID {
	return RuleID{Device: device, Name: name, Source: OriginNetShift, Store: "PersistentStore"}
}

func isAnyInterfaces(list []string) bool {
	return len(list) > 0 && listHasAny(list)
}

func interfaceSetSubtract(base, remove []string, allAdapters []Adapter) ([]string, string, error) {
	if listHasAny(remove) {
		return nil, "目标范围已包含全部接口，宽规则在该条件上无剩余接口", nil
	}
	excluded := map[string]bool{}
	for _, g := range remove {
		if strings.TrimSpace(g) != "" {
			excluded[normGUID(g)] = true
		}
	}
	var pool []string
	note := ""
	if isAnyInterfaces(base) {
		for _, ad := range allAdapters {
			if strings.TrimSpace(ad.GUID) != "" {
				pool = append(pool, ad.GUID)
			}
		}
		if len(pool) == 0 {
			return nil, "", fmt.Errorf("宽规则接口为任意且当前网卡清单为空，无法无损展开为显式网卡列表")
		}
		note = fmt.Sprintf("原「全部接口」已按当前 %d 张网卡展开为显式列表以排除目标网卡；今后新增网卡不再自动落入该保留部分", len(pool))
	} else {
		pool = append(pool, base...)
	}
	var out []string
	for _, g := range pool {
		if !excluded[normGUID(g)] && !slices.ContainsFunc(out, func(s string) bool { return normGUID(s) == normGUID(g) }) {
			out = append(out, g)
		}
	}
	return out, note, nil
}

// rulesOverlap 判断两条规则的匹配条件是否存在非空交集，并返回交集说明。
func rulesOverlap(a, b Rule) (bool, string) {
	da, db := normDir(a.Direction), normDir(b.Direction)
	if (da == Inbound || da == Outbound) && (db == Inbound || db == Outbound) && da != db {
		return false, ""
	}
	if !protoOverlaps(a.Protocol, b.Protocol) {
		return false, ""
	}
	ports, ok := portSetIntersectText(a.LocalPort, b.LocalPort)
	if !ok {
		return false, ""
	}
	if _, ok := portSetIntersectText(a.RemotePort, b.RemotePort); !ok {
		return false, ""
	}
	if !addrSetsOverlap(a.LocalAddr, b.LocalAddr) || !addrSetsOverlap(a.RemoteAddr, b.RemoteAddr) {
		return false, ""
	}
	if !anyValue(a.Program) && !anyValue(b.Program) && !samePath(a.Program, b.Program) {
		return false, ""
	}
	if !anyValue(a.Service) && !anyValue(b.Service) && !strings.EqualFold(strings.TrimSpace(a.Service), strings.TrimSpace(b.Service)) {
		return false, ""
	}
	if len(a.Interfaces) > 0 && len(b.Interfaces) > 0 && !listHasAny(a.Interfaces) && !listHasAny(b.Interfaces) {
		share := false
		for _, ga := range a.Interfaces {
			if listHasFold(b.Interfaces, ga, true) {
				share = true
				break
			}
		}
		if !share {
			return false, ""
		}
	}
	if len(a.Profiles) > 0 && len(b.Profiles) > 0 && !listHasAny(a.Profiles) && !listHasAny(b.Profiles) {
		share := false
		for _, pa := range a.Profiles {
			if listHasFold(b.Profiles, pa, false) {
				share = true
				break
			}
		}
		if !share {
			return false, ""
		}
	}
	return true, "重叠本地端口 " + nonEmptyRuleText(ports) + "，协议 " + protoOverlapText(a.Protocol, b.Protocol)
}

func protoOverlapText(a, b string) string {
	if anyValue(a) {
		return nonEmptyRuleText(b)
	}
	return nonEmptyRuleText(a)
}

// wideAllowReplacement 计算把宽允许 w 在「目标端口 × 目标接口」矩形范围内让位给
// 目标策略后的无损剩余部分。返回的各部分互不相交，并保留 w 的其他端口条件。
func wideAllowReplacement(w, target Rule, p Policy) ([]Rule, string, error) {
	if len(w.Missing) > 0 {
		return nil, "", fmt.Errorf("规则存在未读取完整的条件（%s），不能无损拆分", strings.Join(w.Missing, "、"))
	}
	if len(w.Interfaces) == 0 || len(w.Profiles) == 0 {
		return nil, "", fmt.Errorf("宽规则接口或配置文件列表为空，无法确认原始范围，拒绝拆分")
	}
	wPorts, err := portRangesOf(w.LocalPort)
	if err != nil {
		return nil, "", fmt.Errorf("原规则本地端口无法解析：%w", err)
	}
	tPorts, err := portRangesOf(target.LocalPort)
	if err != nil {
		return nil, "", fmt.Errorf("目标本地端口无法解析：%w", err)
	}
	part1Ports := subtractPortRangeList(wPorts, tPorts)
	part2Ports := intersectPortRangeList(wPorts, tPorts)

	var parts []Rule
	var notes []string
	if len(part1Ports) > 0 {
		r1 := w
		r1.LocalPort = portRangesText(part1Ports)
		r1.ID = w.ID
		r1.Instance = w.Instance
		parts = append(parts, r1)
		notes = append(notes, "非本次目标端口 "+r1.LocalPort+" 保留原规则全部条件")
	}
	if len(part2Ports) > 0 {
		if isAnyInterfaces(target.Interfaces) {
			notes = append(notes, "原宽规则在目标端口 "+portRangesText(part2Ports)+" 上的全部接口放行已让位给目标策略")
		} else {
			remIfaces, note, err := interfaceSetSubtract(w.Interfaces, target.Interfaces, p.Adapters)
			if err != nil {
				return nil, "", err
			}
			if note != "" {
				notes = append(notes, note)
			}
			if len(remIfaces) > 0 {
				r2 := w
				r2.LocalPort = normalizePortFieldOr(portRangesText(part2Ports))
				r2.Interfaces = remIfaces
				r2.ID = w.ID
				r2.Instance = w.Instance
				parts = append(parts, r2)
				notes = append(notes, "重叠端口仅在非目标接口（"+strings.Join(remIfaces, ", ")+"）保留原宽放行，未选接口保持原值")
			}
		}
	}
	return parts, strings.Join(notes, "；"), nil
}

func normalizePortFieldOr(s string) string {
	if strings.TrimSpace(s) == Any {
		return Any
	}
	if n, err := NormalizePorts(s); err == nil {
		return n
	}
	return s
}

// blockNarrowReplacement 计算阻止规则 b 扣除目标允许范围（本地端口 × 远端地址 × 接口）
// 后的精确不相交剩余部分，使目标来宾不再被 b 阻止，而 b 对其他来源/其他端口的阻止不变。
func blockNarrowReplacement(b, target Rule, p Policy) ([]Rule, string, error) {
	if len(b.Missing) > 0 {
		return nil, "", fmt.Errorf("阻止规则存在未读取完整的条件（%s），不能无损收窄", strings.Join(b.Missing, "、"))
	}
	if len(b.Interfaces) == 0 || len(b.Profiles) == 0 {
		return nil, "", fmt.Errorf("阻止规则接口或配置文件列表为空，无法确认原始范围，拒绝收窄")
	}
	bPorts, err := portRangesOf(b.LocalPort)
	if err != nil {
		return nil, "", fmt.Errorf("阻止规则本地端口无法解析：%w", err)
	}
	tPorts, err := portRangesOf(target.LocalPort)
	if err != nil {
		return nil, "", fmt.Errorf("目标本地端口无法解析：%w", err)
	}
	keepPorts := subtractPortRangeList(bPorts, tPorts)
	overlapPorts := intersectPortRangeList(bPorts, tPorts)

	var parts []Rule
	appendPart := func(ports []PortRange, raddr string, ifaces []string) {
		if len(ports) == 0 || len(ifaces) == 0 || strings.TrimSpace(raddr) == "" {
			return
		}
		r := b
		r.LocalPort = normalizePortFieldOr(portRangesText(ports))
		r.RemoteAddr = ruleAnyValue(raddr)
		r.Interfaces = slices.Clone(ifaces)
		r.ID = b.ID
		r.Instance = b.Instance
		parts = append(parts, r)
	}

	// 部分 1：不在目标端口内的端口保持原阻止。
	appendPart(keepPorts, ruleAnyValue(b.RemoteAddr), b.Interfaces)

	// 部分 2：目标端口上，远端地址扣除目标地址后的其他来源仍被阻止。
	if len(overlapPorts) > 0 {
		if !anyValue(target.RemoteAddr) {
			base, err := baseForSubtract(b.RemoteAddr)
			if err != nil {
				return nil, "", fmt.Errorf("阻止规则远端地址无法解析：%w", err)
			}
			remAddr, err := subtractAddressRangesFor(base, target.RemoteAddr, 48)
			if err != nil {
				return nil, "", err
			}
			if remAddr != "" {
				appendPart(overlapPorts, remAddr, b.Interfaces)
			}
		} else if len(overlapPorts) > 0 && !isAnyInterfaces(target.Interfaces) {
			// 目标未限定远端地址但限定接口：按接口扣除在部分 3 处理。
		}
	}

	// 部分 3：目标端口和远端地址下，未选中的其他接口仍被原阻止覆盖。
	if len(overlapPorts) > 0 && !isAnyInterfaces(target.Interfaces) {
		remIfaces, _, err := interfaceSetSubtract(b.Interfaces, target.Interfaces, p.Adapters)
		if err != nil {
			return nil, "", err
		}
		if len(remIfaces) > 0 {
			appendPart(overlapPorts, ruleAnyValue(target.RemoteAddr), remIfaces)
		}
	}

	// 自检：剩余部分不得再与目标允许范围重叠。
	for _, part := range parts {
		if overlap, detail := rulesOverlap(part, target); overlap {
			return nil, "", fmt.Errorf("阻止规则剩余部分仍与目标允许条件重叠（%s），无法无损收窄", detail)
		}
	}
	return parts, "原阻止规则已扣除目标允许范围，其余端口与来源的阻止保持有效", nil
}

func baseForSubtract(s string) ([]AddressRange, error) {
	if anyValue(s) {
		return nil, nil
	}
	return ParseAddresses(s)
}

func subtractAddressRangesFor(base []AddressRange, minusText string, maxItems int) (string, error) {
	minus, err := ParseAddresses(minusText)
	if err != nil {
		return "", err
	}
	text, _, err := subtractAddressRanges(base, minus, maxItems)
	return text, err
}

// complementBlockDrafts 为独占目标生成「允许远端地址之外」的显式补集阻止草稿：
// 排除目标来源及本机回环，并限定在目标的本地端口与接口内，不触碰其他网卡与端口。
func complementBlockDrafts(target Rule) ([]Rule, error) {
	var drafts []Rule
	mk := func(proto string, local, remote string) {
		r := target
		r.Action = Block
		r.ID = RuleID{}
		r.Instance = ""
		r.Version = ""
		r.Protocol = proto
		r.LocalAddr = ruleAnyValue(local)
		r.RemoteAddr = remote
		// 端口与 ICMP 随协议保持；非 ICMP 协议不写入 ICMP 码。
		if normProto(proto) != ICMPv4 && normProto(proto) != ICMPv6 {
			r.ICMP = ""
		}
		drafts = append(drafts, r)
	}

	// IPv4 补集：0.0.0.0/0 扣除目标 IPv4 来源与回环。
	v4Local, v6Local, err := SplitAddresses(target.LocalAddr)
	if !anyValue(target.LocalAddr) && err != nil {
		return nil, err
	}
	v4Text, err := familyComplementText(target.RemoteAddr, IPv4, 48)
	if err != nil {
		return nil, err
	}
	if v4Text != "" && (anyValue(target.LocalAddr) || v4Local != "") {
		mk(target.Protocol, localAddrForFamily(target.LocalAddr, IPv4), v4Text)
	}
	// 另一族的实际监听由快捷配置单列，禁止把缺失的本地绑定推成任意地址。
	v6Text, err := familyComplementText(target.RemoteAddr, IPv6, 48)
	if err != nil {
		return nil, err
	}
	if v6Text != "" && (anyValue(target.LocalAddr) || v6Local != "") {
		proto := target.Protocol
		if normProto(target.Protocol) == ICMPv4 {
			proto = ICMPv6
		}
		mk(proto, localAddrForFamily(target.LocalAddr, IPv6), v6Text)
	}
	return drafts, nil
}

func localAddrForFamily(local string, fam string) string {
	if anyValue(local) {
		return Any
	}
	v4, v6, err := SplitAddresses(local)
	if err != nil {
		return Any
	}
	if fam == IPv6 {
		if v6 == "" {
			return Any
		}
		return v6
	}
	if v4 == "" {
		return Any
	}
	return v4
}

func familyComplementText(target, family string, maxItems int) (string, error) {
	allText, loopText := "0.0.0.0/0", "127.0.0.0/8"
	if family == IPv6 {
		allText, loopText = "::/0", "::1/128"
	}
	parsedAll, err := ParseAddresses(allText)
	if err != nil {
		return "", err
	}
	minusSpec := loopText
	if !anyValue(target) {
		ranges, err := ParseAddresses(target)
		if err != nil {
			return "", err
		}
		var own []string
		for _, r := range ranges {
			if (family == IPv4 && r.First.Is4()) || (family == IPv6 && !r.First.Is4()) {
				own = append(own, r.Text)
			}
		}
		if len(own) > 0 {
			minusSpec = strings.Join(own, ",") + "," + loopText
		}
	}
	minus, err := ParseAddresses(minusSpec)
	if err != nil {
		return "", err
	}
	text, _, err := subtractAddressRanges(parsedAll, minus, maxItems)
	return text, err
}
