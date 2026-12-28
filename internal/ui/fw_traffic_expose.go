package ui

import (
	"net/netip"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	fw "netshift/internal/firewall"
)

func buildTrafficPortGroups(flows []fw.Flow) []trafficPortGroup {
	type bucket struct {
		g        trafficPortGroup
		ips      map[string]bool
		seenAddr map[string]bool
	}
	buckets := make(map[string]*bucket)
	order := make([]string, 0)
	for _, f := range flows {
		if f.LocalPort == 0 || (f.Protocol != fw.TCP && f.Protocol != fw.UDP) {
			continue
		}
		p := f.Process
		pathKey := strings.ToLower(strings.TrimSpace(p.Path))
		if pathKey == "" {
			pathKey = strings.ToLower(p.Name)
		}
		startKey := strconv.FormatInt(p.Started.UnixNano(), 10)
		key := strings.Join([]string{
			strconv.FormatUint(uint64(p.PID), 10), startKey, pathKey, f.Protocol,
			strconv.Itoa(int(f.LocalPort)),
		}, "|")
		b, ok := buckets[key]
		if !ok {
			b = &bucket{g: trafficPortGroup{
				Key: key, Process: p, Protocol: f.Protocol, LocalPort: f.LocalPort,
			}, ips: make(map[string]bool), seenAddr: make(map[string]bool)}
			buckets[key] = b
			order = append(order, key)
		}
		// 选信息更完整且不缺少进程身份的样本作为代表。
		if betterTrafficProcess(p, b.g.Process) {
			svcs := b.g.Process.Services
			b.g.Process = p
			if len(b.g.Process.Services) == 0 {
				b.g.Process.Services = svcs
			}
		}
		raw := strings.TrimSpace(f.LocalAddr)
		if raw == "" {
			continue
		}
		fam := f.Family
		plain := raw
		isLoop, isWild := false, false
		if a, err := netip.ParseAddr(raw); err == nil {
			plain = a.WithZone("").String()
			isLoop = a.IsLoopback()
			isWild = a.IsUnspecified()
			if fam != fw.IPv4 && fam != fw.IPv6 {
				if a.Is4() {
					fam = fw.IPv4
				} else {
					fam = fw.IPv6
				}
			}
		} else {
			continue
		}
		addrKey := raw + "|" + trafficNormGUID(f.InterfaceGUID)
		if b.seenAddr[addrKey] {
			continue
		}
		b.seenAddr[addrKey] = true
		b.g.Bindings = append(b.g.Bindings, trafficPortBinding{
			Flow: f, Family: fam, IP: plain, Loopback: isLoop, Wildcard: isWild,
		})
		if !isLoop {
			b.ips[plain] = true
		}
	}
	out := make([]trafficPortGroup, 0, len(order))
	for _, key := range order {
		g := buckets[key].g
		for _, b := range g.Bindings {
			switch b.Family {
			case fw.IPv4:
				g.HasV4 = true
				if b.Wildcard {
					g.HasV4Any = true
				}
				if b.Loopback {
					g.HasV4Loop = true
				}
			case fw.IPv6:
				g.HasV6 = true
				if b.Wildcard {
					g.HasV6Any = true
				}
				if b.Loopback {
					g.HasV6Loop = true
				}
			}
		}
		var addrs []string
		seen := make(map[string]bool)
		for _, b := range g.Bindings {
			label := b.IP
			if b.Wildcard {
				label = b.IP + "（通配）"
			} else if b.Loopback {
				label = b.IP + "（回环）"
			}
			if _, zone, ok := strings.Cut(b.Flow.LocalAddr, "%"); ok {
				label += "%" + zone
			}
			if !seen[label] {
				seen[label] = true
				addrs = append(addrs, label)
			}
		}
		sort.Strings(addrs)
		g.AllAddrsText = strings.Join(addrs, ", ")
		out = append(out, g)
	}
	sortTrafficPortGroups(out)
	return out
}

func betterTrafficProcess(a, b fw.Process) bool {
	score := func(p fw.Process) int {
		s := 0
		if p.Path != "" {
			s += 4
		}
		if !p.Started.IsZero() {
			s += 4
		}
		if p.Problem == "" {
			s += 4
		}
		if p.App != "" {
			s += 1
		}
		if len(p.Services) > 0 {
			s += 1
		}
		return s
	}
	return score(a) > score(b)
}

func sortTrafficPortGroups(groups []trafficPortGroup) {
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].LocalPort != groups[j].LocalPort {
			return groups[i].LocalPort < groups[j].LocalPort
		}
		if groups[i].Protocol != groups[j].Protocol {
			return groups[i].Protocol < groups[j].Protocol
		}
		return groups[i].Key < groups[j].Key
	})
}

// 部分采集失败时仅沿用失败范围的旧绑定。成功读取的另一族可新增、变更或消失。
func mergePartialPortGroups(old []trafficPortGroup, flows []fw.Flow, missing []string) []trafficPortGroup {
	merged := slices.Clone(flows)
	for _, group := range old {
		for _, binding := range group.Bindings {
			if trafficFamilyMissingText(missing, group.Protocol, binding.Family) != "" {
				merged = append(merged, binding.Flow)
			}
		}
	}
	return buildTrafficPortGroups(merged)
}

func trafficGroupInMissing(g trafficPortGroup, missing []string) bool {
	for _, m := range missing {
		if !strings.Contains(m, g.Protocol) {
			continue
		}
		if strings.Contains(m, "IPv4") && g.HasV4 {
			return true
		}
		if strings.Contains(m, "IPv6") && g.HasV6 {
			return true
		}
	}
	return false
}

func trafficFamilyMissingText(missing []string, proto, family string) string {
	for _, m := range missing {
		if strings.Contains(m, proto) && strings.Contains(m, family) {
			return m
		}
	}
	return ""
}

func trafficGroupBoundOnAdapter(g trafficPortGroup, ad fw.Adapter) (bool, []string) {
	var fams []string
families:
	for _, fam := range []string{fw.IPv4, fw.IPv6} {
		for _, ip := range trafficUsableIPs(ad, fam) {
			for _, binding := range g.Bindings {
				if binding.Family == fam && trafficBindingCovers(binding.Flow, ad, ip) {
					fams = append(fams, fam)
					continue families
				}
			}
		}
	}
	return len(fams) != 0, fams
}

// 网卡地址的排序、作用域及有效性由端口判定和规则草稿共用。
func trafficUsableIPs(ad fw.Adapter, family string) []netip.Addr {
	var ips []netip.Addr
	for _, raw := range ad.Addresses {
		ip, err := netip.ParseAddr(strings.TrimSpace(raw))
		if err != nil || !ip.IsGlobalUnicast() && !ip.IsLinkLocalUnicast() ||
			ip.Is4In6() || (ip.Is4() && family == fw.IPv6 || ip.Is6() && family == fw.IPv4) {
			continue
		}
		if ip.Zone() != "" && ip.Zone() != strconv.Itoa(ad.IPv6Index) {
			continue
		}
		ips = append(ips, ip.WithZone(""))
	}
	slices.SortFunc(ips, netip.Addr.Compare)
	return slices.Compact(ips)
}

func trafficBindingCovers(f fw.Flow, ad fw.Adapter, ip netip.Addr) bool {
	local, err := netip.ParseAddr(f.LocalAddr)
	if err != nil || local.BitLen() != ip.BitLen() || local.IsLoopback() ||
		(local.Zone() != "" && local.Zone() != strconv.Itoa(ad.IPv6Index)) ||
		(f.InterfaceGUID != "" && trafficNormGUID(f.InterfaceGUID) != trafficNormGUID(ad.GUID)) {
		return false
	}
	return local.IsUnspecified() || local.WithZone("") == ip
}

func trafficAmbiguousIP(ip netip.Addr, ad fw.Adapter, ads []fw.Adapter) bool {
	for _, other := range ads {
		if other.Up && trafficNormGUID(other.GUID) != trafficNormGUID(ad.GUID) && trafficAdapterHasAddr(other, ip.String()) {
			return true
		}
	}
	return false
}

type trafficFamilyVerdict struct {
	Family         string
	Status         string
	Sub            string
	Reason         string
	LocalIP        string
	Bound          bool
	Restrict       string
	sources        []fw.AddressRange // 独立于悬停摘要的完整允许来源集合
	Verdict        fw.Verdict
	PolicyOK       bool
	ReadFailed     bool
	DefaultInbound string
	networkNote    string
	networks       []portNetworkResult
}

type trafficNICVerdict struct {
	Title   string
	Sub     string
	Tone    int
	Fams    []trafficFamilyVerdict
	Profile string
}

func trafficStatusTone(status string) int {
	switch status {
	case "此配置文件的防护已关闭":
		return trafficToneWarn
	case "允许":
		return trafficToneOK
	case "阻止":
		return trafficToneDanger
	case "默认阻止":
		return trafficToneNeutral
	case "仅指定 IP", "按条件区分":
		return trafficToneWarn
	case "仅本机":
		return trafficToneInfo
	case "未绑定", "未绑定到此网卡", "接口未连接", portPlaceholder:
		return trafficToneMuted
	case "未知", "采集缺失", "网卡待确认", portDifferentFamilies:
		return trafficToneWarn
	default:
		return trafficToneNeutral
	}
}

// evalTrafficNIC 先判断地址绑定，再对绑定有效的地址族调用直连入站策略判定（fw.AnalyzeListener）。
// IPv4 与 IPv6 独立计算；策略不全或失败标「未知」而不冒充允许或阻止。
func evalTrafficNIC(g trafficPortGroup, ad fw.Adapter, ads []fw.Adapter, p fw.Policy, policyErr string, missing []string) trafficNICVerdict {
	return evalTrafficNICIndexed(g, ad, ads, p, policyErr, missing, nil)
}

func evalTrafficNICIndexed(g trafficPortGroup, ad fw.Adapter, ads []fw.Adapter, p fw.Policy, policyErr string, missing []string, index *fw.ListenerIndex) trafficNICVerdict {
	if index == nil && policyErr == "" && p.HasListenerPolicy() {
		index = portListenerIndex(p)
	}
	res := trafficNICVerdict{Profile: trafficProfileForAdapter(&ad, p)}
	if g.HasV4 || g.HasV6Any || !g.HasV6 {
		res.Fams = append(res.Fams, evalTrafficFamilyNIC(g, ad, ads, p, policyErr, missing, fw.IPv4, index)...)
	}
	if g.HasV6 {
		res.Fams = append(res.Fams, evalTrafficFamilyNIC(g, ad, ads, p, policyErr, missing, fw.IPv6, index)...)
	}
	first := res.Fams[0]
	res.Title, res.Sub = first.Status, firstNonEmptyUI(first.Restrict, first.Sub)
	for _, item := range res.Fams[1:] {
		if first.Status != item.Status || first.DefaultInbound != item.DefaultInbound || !samePortSources(first, item) {
			res.Title, res.Sub = fw.VerdictMixed, "各地址的访问权限见详情"
			break
		}
	}
	res.Tone = trafficStatusTone(res.Title)
	return res
}

func firstNonEmptyUI(vals ...string) string {
	for _, s := range vals {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func evalTrafficFamilyNIC(g trafficPortGroup, ad fw.Adapter, ads []fw.Adapter, p fw.Policy, policyErr string, missing []string, fam string, index *fw.ListenerIndex) []trafficFamilyVerdict {
	out := trafficFamilyVerdict{Family: fam}
	if miss := trafficFamilyMissingText(missing, g.Protocol, fam); miss != "" {
		out.Status, out.ReadFailed = "采集缺失", true
		out.Reason = miss + " 读取失败，已暂停依赖这些绑定的变更。"
		return []trafficFamilyVerdict{out}
	}
	var bindings []trafficPortBinding
	var addrs []string
	onlyLoop, wildcard := true, false
	for _, b := range g.Bindings {
		if b.Family != fam {
			continue
		}
		bindings = append(bindings, b)
		addrs = append(addrs, b.Flow.LocalAddr)
		onlyLoop = onlyLoop && b.Loopback
		wildcard = wildcard || b.Wildcard
	}
	sort.Strings(addrs)
	ips := trafficUsableIPs(ad, fam)
	switch {
	case len(bindings) == 0:
		out.Status, out.Reason = "不适用", "该端口没有 "+fam+" 绑定"
		if fam == fw.IPv4 && g.HasV6Any && len(ips) != 0 {
			out.Status, out.Bound = fw.VerdictUnknown, true
			out.Reason, out.Sub = "仅有 IPv6 通配绑定（::），双栈能力未知。", "IPv6 双栈能力未知"
		}
	case onlyLoop:
		out.Status = "仅本机"
		out.Reason = "仅监听回环地址（" + strings.Join(addrs, ", ") + "）。接受外部连接前需先调整程序监听地址。"
	case !ad.Up:
		out.Status, out.Reason = "接口未连接", "网卡当前断开或已停用。"
	case len(ips) == 0 && wildcard:
		out.Status, out.Reason = "未绑定", "此网卡当前没有 "+fam+" 地址。"
	default:
		var results []trafficFamilyVerdict
		for _, ip := range ips {
			bound, scoped := false, false
			for _, b := range bindings {
				if trafficBindingCovers(b.Flow, ad, ip) {
					bound = true
					if strings.Contains(b.Flow.LocalAddr, "%") || b.Flow.InterfaceGUID != "" && !b.Flow.InterfaceInferred {
						scoped = true
					}
				}
			}
			if !bound {
				continue
			}
			item := trafficFamilyVerdict{Family: fam, Bound: true, LocalIP: ip.String()}
			if !scoped && trafficAmbiguousIP(ip, ad, ads) {
				item.Status = "网卡待确认"
				item.Reason = item.LocalIP + " 同时属于多张网卡，实际入接口待确认。"
			} else {
				item = evalTrafficAddress(g, ad, p, policyErr, item, index)
			}
			results = append(results, item)
		}
		if len(results) != 0 {
			return results
		}
		out.Status = "未绑定"
		out.Reason = "未绑定到此网卡（当前绑定地址：" + strings.Join(addrs, ", ") + "）"
		out.Sub = "绑定在其他地址：" + strings.Join(addrs, ", ")
	}
	return []trafficFamilyVerdict{out}
}

func evalTrafficAddress(g trafficPortGroup, ad fw.Adapter, p fw.Policy, policyErr string, out trafficFamilyVerdict, index *fw.ListenerIndex) trafficFamilyVerdict {
	// 已绑定到该接口，继续判定防火墙策略。
	flow := fw.Flow{
		Process:   g.Process,
		Direction: fw.Inbound, Protocol: g.Protocol, Family: out.Family,
		LocalAddr: out.LocalIP, LocalPort: g.LocalPort,
		InterfaceGUID: trafficCanonGUID(ad.GUID), Profile: trafficFlowProfileName(&ad),
		Evidence: "端口页网卡暴露判定",
	}
	// 只有已绑定且需要防火墙判断的单元格依赖策略。回环、本地未监听等
	// 已由套接字数据确定的结果，不因其他网卡的读取错误而改变。
	if policyErr == "" {
		var note string
		note, policyErr = p.ListenerNetworkStatus(ad)
		if ad.Problem != "" && policyErr == "" {
			return portNetworkUnclear(out, note, nil)
		}
	}
	if policyErr != "" {
		out.Status, out.ReadFailed, out.Reason = fw.VerdictUnknown, true, policyErr
		return out
	}
	if index == nil {
		out.Status = portPlaceholder
		return out
	}
	if len(ad.Profiles) != 1 {
		if p.Version == "" && len(ad.Profiles) == 0 {
			out.Status = portPlaceholder
			return out
		}
		return comparePortNetworks(g, ad, flow, out, index)
	}
	v, sources := index.AnalyzeWithSources(flow)
	if flow.Profile != "" {
		for _, pr := range p.Profiles {
			if pr.Name == flow.Profile && pr.Active && pr.Enabled {
				out.DefaultInbound = pr.DefaultInbound
			}
		}
	}
	return trafficAddressResult(out, v, sources)
}

func trafficAddressResult(out trafficFamilyVerdict, v fw.Verdict, sources []string) trafficFamilyVerdict {
	out.Verdict = v
	st := v.Summary
	if st == "" {
		st = "未知"
	}
	if v.Unknown && st == "允许" {
		// 分析器标出影响判断的未知项时不直接报允许。
		st = "未知"
	}
	out.Status = st
	out.ReadFailed = v.Unknown && st == fw.VerdictUnknown
	out.Reason = firstNonEmptyUI(v.Reason, "已按当前活动策略判定")
	out.PolicyOK = !v.Unknown && st != "未知"
	if st == fw.VerdictOnlyIP {
		out.sources = normalizedPortSources(sources)
		out.Restrict = portSourceSummary(out.sources, 2)
		out.Sub = out.Restrict
		return out
	}
	// 汇总受限来源说明。
	restrictSeen := make(map[string]bool)
	var restricts []string
	for _, rel := range v.Related {
		ra := strings.TrimSpace(rel.Rule.RemoteAddr)
		if ra == "" || ra == fw.Any {
			continue
		}
		if strings.Contains(rel.Category, "停用") {
			continue
		}
		if !restrictSeen[ra] {
			restrictSeen[ra] = true
			restricts = append(restricts, ra)
		}
	}
	sort.Strings(restricts)
	if len(restricts) > 0 {
		txt := strings.Join(restricts[:min(len(restricts), 2)], ", ")
		if len(restricts) > 2 {
			txt += " 等 " + strconv.Itoa(len(restricts)) + " 段"
		}
		out.Restrict = "受限来源：" + txt
	}
	out.Sub = firstNonEmptyUI(out.Restrict, "接口地址 "+out.LocalIP)
	return out
}

func trafficPortMatchesRule(g trafficPortGroup, r fw.Rule, ads []fw.Adapter) bool {
	if r.Protocol != "" && r.Protocol != fw.Any && r.Protocol != fw.TCPUDP && !strings.EqualFold(r.Protocol, g.Protocol) {
		return false
	}
	if r.LocalPort != "" && r.LocalPort != fw.Any {
		if !fw.ContainsPort(r.LocalPort, strconv.Itoa(int(g.LocalPort))) {
			return false
		}
	}
	if !trafficProgramCondMatches(r.Program, g.Process) {
		return false
	}
	if r.Service != "" && r.Service != fw.Any {
		ok := false
		for _, sv := range g.Process.Services {
			if strings.EqualFold(sv, r.Service) || strings.Contains(strings.ToLower(sv), strings.ToLower(r.Service)) {
				ok = true
			}
		}
		if !ok {
			return false
		}
	}
	if r.LocalAddr != "" && r.LocalAddr != fw.Any {
		ranges, err := fw.ParseAddresses(r.LocalAddr)
		if err != nil || !trafficBindingsOverlapRanges(g.Bindings, ranges) {
			return false
		}
	}
	if len(r.Interfaces) > 0 && !trafficContainsFold(r.Interfaces, fw.Any) {
		matchedIf := false
		for _, guid := range r.Interfaces {
			ng := trafficNormGUID(guid)
			for _, ad := range ads {
				if trafficNormGUID(ad.GUID) == ng {
					if bound, _ := trafficGroupBoundOnAdapter(g, ad); bound {
						matchedIf = true
					}
				}
			}
		}
		if !matchedIf {
			return false
		}
	}
	return true
}

func trafficProgramCondMatches(cond string, p fw.Process) bool {
	cond = strings.TrimSpace(cond)
	if cond == "" || cond == fw.Any {
		return true
	}
	for _, item := range strings.Split(cond, ",") {
		item = strings.TrimSpace(item)
		if item == "" || item == fw.Any {
			return true
		}
		if strings.Contains(item, `\`) || strings.Contains(item, "/") {
			if p.Path != "" && strings.EqualFold(filepath.Clean(item), filepath.Clean(p.Path)) {
				return true
			}
		} else if strings.EqualFold(item, p.Name) || (p.Path != "" && strings.EqualFold(item, filepath.Base(p.Path))) {
			return true
		}
	}
	return false
}

func trafficBindingsOverlapRanges(bs []trafficPortBinding, ranges []fw.AddressRange) bool {
	for _, b := range bs {
		if b.Loopback {
			// 回环仍可按显式回环地址条件匹配。
			ip, err := netip.ParseAddr(b.IP)
			if err != nil {
				continue
			}
			for _, r := range ranges {
				if ip.BitLen() == r.First.BitLen() && ip.Compare(r.First) >= 0 && ip.Compare(r.Last) <= 0 {
					return true
				}
			}
			continue
		}
		ip, err := netip.ParseAddr(b.IP)
		if err != nil {
			continue
		}
		for _, r := range ranges {
			if r.First.BitLen() != ip.BitLen() {
				continue
			}
			if b.Wildcard {
				return true
			}
			if ip.Compare(r.First) >= 0 && ip.Compare(r.Last) <= 0 {
				return true
			}
		}
	}
	return false
}

// portRuleFlows 构造进入规则管理关联视图的观测流。本地端口与协议、进程、已确认
// 网卡方向条件显式给出；出站或未知方向不在此处生成。
func portRuleFlows(g trafficPortGroup, nicGUID string) []fw.Flow {
	fams := []string{}
	if g.HasV4 {
		fams = append(fams, fw.IPv4)
	}
	if g.HasV6 {
		fams = append(fams, fw.IPv6)
	}
	if len(fams) == 0 {
		fams = []string{""}
	}
	var out []fw.Flow
	for _, fam := range fams {
		localAddr := ""
		for _, b := range g.Bindings {
			if (fam == "" || b.Family == fam) && !b.Wildcard && !b.Loopback {
				if localAddr == "" {
					localAddr = b.IP
				} else if localAddr != b.IP {
					localAddr = "" // 多地址保留未知通配，不偏向单一地址
					break
				}
			}
		}
		f := fw.Flow{
			Process: g.Process, Direction: fw.Inbound, Protocol: g.Protocol,
			Family: fam, LocalAddr: localAddr, LocalPort: g.LocalPort,
			InterfaceGUID: nicGUID,
			Evidence:      "端口页关联入站规则查询（绑定地址：" + g.AllAddrsText + "）",
			At:            g.firstAt(),
		}
		out = append(out, f)
	}
	return out
}

func (g trafficPortGroup) firstAt() (t time.Time) {
	for _, b := range g.Bindings {
		return b.Flow.At
	}
	return t
}
