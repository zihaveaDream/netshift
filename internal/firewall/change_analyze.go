package firewall

import (
	"fmt"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
)

const (
	triNo = iota
	triYes
	triUnknown
)

// 关联分类与规格 FW-P05 / FW-A02 用词保持一致，供 traffic、rules 分组展示。
const (
	RelApplicable = "适用"
	RelPossible   = "可能相关"
	RelInactive   = "当前停用或配置文件不匹配"
)

// 判定摘要中的规范取值。
const (
	VerdictAllow     = "允许"
	VerdictOnlyIP    = "仅指定 IP"
	VerdictBlock     = "阻止"
	VerdictDefBlock  = "默认阻止"
	VerdictMixed     = "按条件区分"
	VerdictUnknown   = "未知"
	VerdictProtOff   = "此配置文件的防护已关闭"
	ChangeVerifOK    = "策略已验证"
	ChangeWrittenNA  = "已写入，当前未适用"
	ChangeVerifTO    = "验证超时，实际状态未验证"
	ChangeUnchanged  = "未修改"
	ChangeApplyFail  = "应用失败"
	ChangePartial    = "部分完成"
	ChangeCompensate = "已补偿"
	ChangePendingRec = "待恢复"
	ChangeNotRun     = "未执行"
	ChangeTagOK      = "标签已验证"
	ChangeTagFail    = "标签保存失败"
)

type ruleMatch struct {
	state    int
	unknowns []string
	reasons  []string
}

func (m *ruleMatch) addNo(reason string) {
	if m.state != triNo {
		m.reasons = append(m.reasons, reason)
	}
	m.state = triNo
}

func (m *ruleMatch) addUnknown(field, note string) {
	m.unknowns = appendUniqueFold(m.unknowns, field)
	if note != "" {
		m.reasons = append(m.reasons, note)
	}
	if m.state != triNo {
		m.state = triUnknown
	}
}

func appendUniqueFold(list []string, item string) []string {
	for _, s := range list {
		if strings.EqualFold(s, item) {
			return list
		}
	}
	return append(list, item)
}

func anyValue(s string) bool {
	t := strings.TrimSpace(s)
	return t == "" || t == Any
}

func normProto(s string) string {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "", "*":
		return Any
	case "TCP", "6":
		return TCP
	case "UDP", "17":
		return UDP
	case "TCP+UDP", "TCP,UDP", "TCP/UDP":
		return TCPUDP
	case "ICMPV4", "1":
		return ICMPv4
	case "ICMPV6", "58":
		return ICMPv6
	default:
		return strings.ToUpper(strings.TrimSpace(s))
	}
}

func normDir(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "inbound", "in":
		return Inbound
	case "outbound", "out":
		return Outbound
	case "both":
		return Both
	default:
		return strings.TrimSpace(s)
	}
}

func normGUID(s string) string {
	t := strings.TrimSpace(s)
	t = strings.TrimPrefix(t, "{")
	t = strings.TrimSuffix(t, "}")
	return strings.ToLower(t)
}

func normPath(s string) string {
	t := strings.TrimSpace(s)
	t = strings.Trim(t, `"`)
	if t == "" || t == Any {
		return ""
	}
	return strings.ToLower(filepath.Clean(filepath.FromSlash(t)))
}

func samePath(a, b string) bool {
	na, nb := normPath(a), normPath(b)
	return na != "" && nb != "" && na == nb
}

func sameStringSetFold(a, b []string, guid bool) bool {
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

func listHasFold(list []string, want string, guid bool) bool {
	want = strings.TrimSpace(want)
	if guid {
		want = normGUID(want)
	}
	for _, s := range list {
		s = strings.TrimSpace(s)
		if guid {
			s = normGUID(s)
		}
		if strings.EqualFold(s, want) {
			return true
		}
	}
	return false
}

func listHasAny(list []string) bool {
	return listHasFold(list, Any, false)
}

func parseFlowAddr(s string) (netip.Addr, bool) {
	t := strings.TrimSpace(s)
	t = strings.TrimPrefix(t, "[")
	t = strings.TrimSuffix(t, "]")
	if t == "" {
		return netip.Addr{}, false
	}
	if a, err := netip.ParseAddr(t); err == nil {
		return a, true
	}
	if p, err := netip.ParsePrefix(t); err == nil && p.Addr().Is4() == p.Masked().Addr().Is4() {
		return p.Masked().Addr(), true
	}
	return netip.Addr{}, false
}

func addrInRange(addr netip.Addr, r AddressRange) bool {
	if !addr.IsValid() || addr.BitLen() != r.First.BitLen() {
		return false
	}
	if addr.Zone() != "" && r.First.Zone() != "" && addr.Zone() != r.First.Zone() {
		return false
	}
	return addr.Compare(r.First) >= 0 && addr.Compare(r.Last) <= 0
}

func flowFamily(f Flow) string {
	switch strings.ToUpper(strings.TrimSpace(f.Family)) {
	case IPv4, "4":
		return IPv4
	case IPv6, "6":
		return IPv6
	}
	if a, ok := parseFlowAddr(f.LocalAddr); ok {
		if a.Is4() {
			return IPv4
		}
		return IPv6
	}
	if a, ok := parseFlowAddr(f.RemoteAddr); ok {
		if a.Is4() {
			return IPv4
		}
		return IPv6
	}
	return ""
}

func matchPortCond(rulePort string, flowPort uint16) (int, string) {
	if anyValue(rulePort) {
		return triYes, ""
	}
	ranges, err := ParsePorts(rulePort)
	if err != nil {
		return triUnknown, "规则端口条件无法解析（" + rulePort + "）"
	}
	if flowPort == 0 {
		return triUnknown, "流量端口未读取（规则限定端口 " + rulePort + "）"
	}
	for _, r := range ranges {
		if flowPort >= r.First && flowPort <= r.Last {
			return triYes, ""
		}
	}
	return triNo, fmt.Sprintf("端口不符（规则 %s，流量 %d）", rulePort, flowPort)
}

func matchAddrCond(ruleAddr, flowAddr, label string) (int, string) {
	if anyValue(ruleAddr) {
		return triYes, ""
	}
	ranges, err := ParseAddresses(ruleAddr)
	if err != nil {
		return triUnknown, label + "规则地址无法解析（" + ruleAddr + "）"
	}
	trim := strings.TrimSpace(flowAddr)
	if trim == "" {
		return triUnknown, label + "地址未读取（规则限定 " + ruleAddr + "）"
	}
	if trim == "0.0.0.0" || trim == "::" || trim == "[::]" {
		// 套接字通配绑定地址代表该族任意本地目标，不等于具体目的 IP，不能据此排除特定地址规则。
		wantBit := 32
		if trim != "0.0.0.0" {
			wantBit = 128
		}
		for _, r := range ranges {
			if r.First.BitLen() == wantBit {
				return triUnknown, label + "为通配绑定地址（" + trim + "），具体目的 IP 未指定，规则限 " + ruleAddr
			}
		}
		return triNo, label + "地址族不符（规则 " + ruleAddr + "，流量通配族 " + trim + "）"
	}
	if strings.Contains(trim, "/") {
		p, err := netip.ParsePrefix(strings.Trim(trim, "[]"))
		if err != nil {
			return triUnknown, label + "地址格式无法识别（" + trim + "）"
		}
		target := AddressRange{First: p.Masked().Addr(), Last: p.Masked().Addr()}
		bytes := p.Masked().Addr().AsSlice()
		for bit := p.Bits(); bit < len(bytes)*8; bit++ {
			bytes[bit/8] |= 1 << (7 - bit%8)
		}
		target.Last, _ = netip.AddrFromSlice(bytes)
		target.Text = target.First.String() + "-" + target.Last.String()
		for _, r := range ranges {
			if addressRangeCovered(target, r) {
				return triYes, ""
			}
		}
		return triUnknown, label + "地址段 " + trim + " 仅部分落在规则范围内"
	}
	addr, ok := parseFlowAddr(trim)
	if !ok {
		return triUnknown, label + "地址格式无法识别（" + trim + "）"
	}
	for _, r := range ranges {
		if addrInRange(addr, r) {
			return triYes, ""
		}
	}
	return triNo, fmt.Sprintf("%s地址不符（规则 %s，流量 %s）", label, ruleAddr, addr.String())
}

func addressRangeCovered(inner, outer AddressRange) bool {
	return inner.First.BitLen() == outer.First.BitLen() &&
		inner.First.Compare(outer.First) >= 0 && inner.Last.Compare(outer.Last) <= 0
}

func protoOverlaps(a, b string) bool {
	na, nb := normProto(a), normProto(b)
	if na == Any || nb == Any {
		return true
	}
	if na == nb {
		return true
	}
	if na == TCPUDP && (nb == TCP || nb == UDP) {
		return true
	}
	if nb == TCPUDP && (na == TCP || na == UDP) {
		return true
	}
	return false
}

// matchRuleFlow 按宿主机视角逐项计算规则与流量的条件交集。Flow 中的空值/0 端口
// 始终视为未读取，绝不当作 Any；规则侧只有 Any（或原生空条件）才表示任意。
func matchRuleFlow(r Rule, f Flow) ruleMatch {
	m := ruleMatch{state: triYes}
	if len(r.Missing) > 0 {
		m.addUnknown("规则条件", "未读到："+strings.Join(r.Missing, "、"))
	}
	if reason := r.Extra["UnsupportedConditions"]; reason != "" {
		m.addUnknown("附加限制", reason)
	}

	rd := normDir(r.Direction)
	fd := normDir(f.Direction)
	switch {
	case rd == Any || rd == Both:
	case fd == "" || fd == Both:
		m.addUnknown("方向", "流量方向未知，规则限定方向 "+rd)
	case strings.EqualFold(rd, fd):
	default:
		m.addNo("方向不符（规则 " + rd + "，流量 " + fd + "）")
	}

	rp := normProto(r.Protocol)
	fp := normProto(f.Protocol)
	fam := flowFamily(f)
	switch {
	case rp == Any:
	case fp == "":
		m.addUnknown("协议", "流量协议未读取，规则限定 "+rp)
	case protoOverlaps(rp, fp):
	default:
		m.addNo("协议不符（规则 " + rp + "，流量 " + fp + "）")
	}
	if rp == ICMPv4 && fam == IPv6 {
		m.addNo("ICMPv4 规则不适用于 IPv6 流量")
	}
	if rp == ICMPv6 && fam == IPv4 {
		m.addNo("ICMPv6 规则不适用于 IPv4 流量")
	}
	if rp == ICMPv4 || rp == ICMPv6 {
		if fam == "" && rp != Any {
			m.addUnknown("地址族", "规则限定 "+rp+"，流量地址族未知")
		}
		icmp := strings.TrimSpace(r.ICMP)
		if icmp != "" && !strings.EqualFold(icmp, Any) {
			m.addUnknown("ICMP 类型/代码", "规则限制 ICMP 类型/代码 "+icmp+"，观测样本未提供该字段")
		}
	}

	ps, note := matchPortCond(r.LocalPort, f.LocalPort)
	if ps == triNo {
		m.addNo("本地" + note)
	} else if ps == triUnknown {
		m.addUnknown("本地端口", note)
	}
	ps, note = matchPortCond(r.RemotePort, f.RemotePort)
	if ps == triNo {
		m.addNo("远端" + note)
	} else if ps == triUnknown {
		m.addUnknown("远端端口", note)
	}

	as, note := matchAddrCond(r.LocalAddr, f.LocalAddr, "本地")
	if as == triNo {
		m.addNo(note)
	} else if as == triUnknown {
		m.addUnknown("本地地址", note)
	}
	as, note = matchAddrCond(r.RemoteAddr, f.RemoteAddr, "远端")
	if as == triNo {
		m.addNo(note)
	} else if as == triUnknown {
		m.addUnknown("远端地址", note)
	}

	prog := strings.TrimSpace(r.Program)
	if !anyValue(prog) {
		switch {
		case strings.TrimSpace(f.Process.Path) == "":
			m.addUnknown("程序路径", "流量未提供完整程序路径（规则限定 "+prog+"）")
		case samePath(prog, f.Process.Path):
		default:
			m.addNo("程序路径不符（规则 " + prog + "，流量 " + f.Process.Path + "）")
		}
	}

	svc := strings.TrimSpace(r.Service)
	if !anyValue(svc) {
		switch {
		case f.Service != "" && strings.EqualFold(strings.TrimSpace(f.Service), svc):
		case f.Process.Services != nil && slices.ContainsFunc(f.Process.Services, func(s string) bool { return strings.EqualFold(strings.TrimSpace(s), svc) }):
		case strings.TrimSpace(f.Service) == "" && len(f.Process.Services) == 0:
			m.addUnknown("服务归属", "未读到连接所属服务（规则限定服务 "+svc+"）")
		default:
			m.addNo("服务不匹配（规则服务 " + svc + "）")
		}
	}

	switch {
	case listHasAny(r.Interfaces):
		if it := strings.TrimSpace(r.InterfaceType); it != "" && !strings.EqualFold(it, Any) {
			m.addUnknown("网卡类型", "规则限制网卡类型 "+it)
		}
	case len(r.Interfaces) == 0:
		m.addUnknown("接口条件", "规则接口列表为空，未明确是否为任意接口")
	case strings.TrimSpace(f.InterfaceGUID) == "":
		m.addUnknown("接口", "流量入/出接口 GUID 未读取，规则限定特定网卡")
	case listHasFold(r.Interfaces, f.InterfaceGUID, true):
	default:
		m.addNo("网卡不符（流量接口不在规则限定网卡列表中）")
	}

	switch {
	case listHasAny(r.Profiles):
	case strings.TrimSpace(f.Profile) != "":
		if !listHasFold(r.Profiles, f.Profile, false) {
			m.addNo("配置文件不匹配（规则限 " + strings.Join(r.Profiles, "/") + "，流量属 " + f.Profile + "）")
		}
	case len(r.Profiles) == 0:
		m.addUnknown("配置文件", "规则配置文件列表为空，未明确是否为任意配置文件")
	default:
		m.addUnknown("配置文件", "流量所属配置文件未确定，规则限 "+strings.Join(r.Profiles, "/"))
	}

	return m
}

func activeRuleKeySet(p Policy) map[string]bool {
	m := make(map[string]bool, len(p.ActiveRules))
	for _, r := range p.ActiveRules {
		if r.Enabled {
			m[r.Key()] = true
		}
	}
	return m
}

func inActiveSet(p Policy, keys map[string]bool, r Rule) (in bool, known bool) {
	if p.ActiveRules == nil {
		// 未提供 ActiveStore 集合时退回规则上的 Active 标志，但整体判定须标未知。
		return r.Active, false
	}
	return keys[r.Key()], true
}

func isGroupPolicyRule(r Rule) bool {
	s := strings.ToLower(r.Origin + " " + r.ID.Source + " " + r.ID.Store + " " + r.ReadOnlyReason)
	return strings.Contains(s, "gpo") || strings.Contains(s, "rsop") || strings.Contains(s, "组策略") || strings.Contains(s, "组织管理") || strings.Contains(s, "group policy") || strings.Contains(s, "mdm")
}

// ChangeRuleOrigin 返回规则面向用户的来源分类。
func ChangeRuleOrigin(r Rule) string {
	if isGroupPolicyRule(r) {
		return "组策略/组织管理"
	}
	origin := strings.TrimSpace(r.Origin)
	if origin != "" {
		switch strings.ToLower(origin) {
		case "netshift":
			return "NetShift"
		case "windows", "system", "windows system":
			return "Windows 系统"
		}
		return origin
	}
	store := strings.ToLower(r.ID.Store + " " + r.ID.Source)
	if strings.Contains(store, "local") || strings.Contains(store, "persistent") || strings.Contains(store, "netsecurity") {
		return "本机策略存储"
	}
	return "来源未标注"
}

func profileByName(p Policy, name string) *Profile {
	for i := range p.Profiles {
		if strings.EqualFold(p.Profiles[i].Name, name) {
			return &p.Profiles[i]
		}
	}
	return nil
}

// flowCandidateProfiles 解析流量实际经过的活动配置文件。空切片配合说明表示
// 当前接口没有活动配置文件或活动配置文件不唯一。
func flowCandidateProfiles(p Policy, f Flow) ([]string, string) {
	var adapterProfiles []string
	if guid := strings.TrimSpace(f.InterfaceGUID); guid != "" {
		for _, ad := range p.Adapters {
			if normGUID(ad.GUID) == normGUID(guid) {
				if !ad.Up || ad.Problem != "" {
					return nil, "接口未连接或不适用：" + ad.Problem
				}
				adapterProfiles = ad.Profiles
				break
			}
		}
		if len(adapterProfiles) == 0 {
			return nil, "无法核实接口对应的活动配置文件"
		}
	}
	if name := strings.TrimSpace(f.Profile); name != "" {
		if len(adapterProfiles) > 0 && !listHasFold(adapterProfiles, name, false) {
			return nil, "原观测配置文件与接口当前活动配置文件不符"
		}
		return []string{name}, ""
	}
	var active []string
	for _, prof := range p.Profiles {
		if !prof.Active {
			continue
		}
		if len(adapterProfiles) > 0 && !listHasFold(adapterProfiles, prof.Name, false) && !listHasAny(adapterProfiles) {
			continue
		}
		active = append(active, prof.Name)
	}
	if len(active) == 1 {
		return active, ""
	}
	if len(active) == 0 {
		if strings.TrimSpace(f.InterfaceGUID) != "" {
			return nil, "流量接口当前没有活动配置文件（网卡未连接或配置文件未激活）"
		}
		return nil, "当前未读取到活动配置文件"
	}
	names := make([]string, len(active))
	for i, name := range active {
		names[i] = networkProfileLabel(name)
	}
	return active, "流量未指定单一配置文件，当前有多个活动配置文件（" + strings.Join(names, "、") + "）"
}

func ruleProfileListHas(r Rule, name string) bool {
	return listHasAny(r.Profiles) || listHasFold(r.Profiles, name, false)
}

// 精确接口缺少普通活动映射时，只接受完整策略中按 GUID 核实的网络范围。
// compare 表示网络归属仍未知，要求所有候选网络都接受该规则，并另核对活动实例。
func ruleNetworkScope(p Policy, r Rule) (alternative bool, note, problem string) {
	if !r.Enabled || len(r.Interfaces) != 1 || listHasAny(r.Interfaces) {
		return false, "", ""
	}
	for _, ad := range p.Adapters {
		if normGUID(ad.GUID) != normGUID(r.Interfaces[0]) || !ad.Up {
			continue
		}
		if ad.Problem != "" {
			return false, "", ad.Name + "：" + ad.Problem
		}
		if len(ad.Profiles) != 0 {
			return false, "", ""
		}
		for _, pr := range p.Profiles {
			if pr.Active && listHasFold(pr.Interfaces, ad.GUID, true) {
				return false, "", ""
			}
		}
		scope := p.listenerScope(ad)
		if scope.problem != "" {
			return false, "", ad.Name + "：" + scope.problem
		}
		if len(scope.names) == 0 || scope.compare && !slices.Equal(scope.names, []string{Domain, Private, Public}) {
			return false, "", ad.Name + "：" + scope.note + "暂时无法确认规则是否适用。"
		}
		hasActive := false
		for _, name := range scope.names {
			pr := profileByName(p, name)
			if pr == nil || len(pr.Missing) != 0 || !pr.Enabled || !ruleProfileListHas(r, name) ||
				!pr.MergeLocal && !isGroupPolicyRule(r) || pr.BlockAll && r.Direction == Inbound && r.Action == Allow {
				return false, "", ad.Name + "：" + networkProfileLabel(name) + "网络下无法确认规则适用，请检查网络范围和防护设置。"
			}
			hasActive = hasActive || pr.Active
		}
		if !hasActive {
			return false, "", ad.Name + " 当前没有可核对的活动网络。"
		}
		if scope.compare {
			return true, ad.Name + " 未分配网络类型。已核对三种网络设置，实际访问需从来源设备验证。", ""
		}
		return true, "", ""
	}
	return false, "", ""
}

// 返回 false 时附带具体原因，用于区分「已写入，当前未适用」与真正的回读失败。
func ruleExpectedActive(p Policy, r Rule) (bool, string) {
	if !r.Enabled {
		return false, "规则当前为停用状态，已退出活动匹配（符合停用目标）"
	}
	if len(r.Missing) > 0 {
		return false, "规则存在缺失条件：" + strings.Join(r.Missing, "、")
	}
	if ok, _, problem := ruleNetworkScope(p, r); ok || problem != "" {
		return ok, problem
	}
	var profNames []string
	if listHasAny(r.Profiles) {
		for _, prof := range p.Profiles {
			if prof.Active {
				profNames = append(profNames, prof.Name)
			}
		}
	} else {
		profNames = r.Profiles
	}
	anyActiveProf := false
	for _, pn := range profNames {
		prof := profileByName(p, pn)
		if prof == nil || !prof.Active {
			continue
		}
		if !listHasAny(r.Interfaces) {
			matches := false
			for _, g := range prof.Interfaces {
				if listHasFold(r.Interfaces, g, true) {
					matches = true
					break
				}
			}
			if !matches {
				continue
			}
		}
		anyActiveProf = true
		if !prof.Enabled || len(prof.Missing) > 0 {
			return false, "配置文件 " + prof.Name + " 防护关闭或读取不完整"
		}
		if prof.BlockAll && r.Direction == Inbound && r.Action == Allow {
			return false, "配置文件 " + prof.Name + " 阻止所有入站例外"
		}
		if !prof.MergeLocal && !isGroupPolicyRule(r) {
			return false, "配置文件 " + prof.Name + " 未允许合并本地规则（MergeLocal 关闭）"
		}
	}
	if !anyActiveProf {
		return false, "规则适用的配置文件当前均未激活（" + strings.Join(nonEmptyOr(profNames, r.Profiles), "、") + "）"
	}
	if !listHasAny(r.Interfaces) {
		if len(r.Interfaces) == 0 {
			return false, "规则接口条件为空"
		}
		anyUpIface := false
		for _, guid := range r.Interfaces {
			for _, ad := range p.Adapters {
				if normGUID(ad.GUID) == normGUID(guid) && ad.Up {
					anyUpIface = true
				}
			}
		}
		if !anyUpIface {
			return false, "规则指定的接口当前未启用或未连接（按 GUID 核对）"
		}
	}
	return true, ""
}

func nonEmptyOr(list, fallback []string) []string {
	if len(list) > 0 {
		return list
	}
	return fallback
}

func ruleSpecificity(r Rule) int {
	score := 0
	if !anyValue(r.Program) {
		score += 4
	}
	if !anyValue(r.Service) {
		score += 3
	}
	if !anyValue(r.LocalPort) {
		score += 2
	}
	if !anyValue(r.RemotePort) {
		score++
	}
	if !anyValue(r.LocalAddr) {
		score += 2
	}
	if !anyValue(r.RemoteAddr) {
		score += 2
	}
	if len(r.Interfaces) > 0 && !listHasAny(r.Interfaces) {
		score++
	}
	return score
}

// Analyze 按完整策略对一条流进行策略判定（FW-A01）。它只读输入，使用 ActiveRules
// 参与实际判定，区分持久存储与活动策略，列出停用与可能相关项并给出具体原因。
func Analyze(p Policy, f Flow) Verdict {
	return analyzeRules(p, f, analysisRules(p), false)
}

// AnalyzeListener 只回答端口表的普通直连入站问题。跨边缘隧道、预览和写入
// 继续使用完整策略；这里不改动持久规则、编辑限制或原始关联信息。
func AnalyzeListener(p Policy, f Flow) Verdict {
	return analyzeRules(p, f, analysisRules(p), directListener(f))
}

func packageExcludesProcess(r Rule, proc Process) bool {
	return !strings.Contains(r.Extra["UnsupportedConditions"], "取反") &&
		(proc.unpackaged || proc.PID == 4) && strings.HasPrefix(strings.ToUpper(r.Extra["Package"]), "S-1-15-2-")
}

func matchListenerRule(r Rule, f Flow) ruleMatch {
	unsupported := r.Extra["UnsupportedConditions"]
	if !strings.Contains(unsupported, "取反") {
		// 包规则即使程序字段为 Any，也只适用于对应应用包。
		if packageExcludesProcess(r, f.Process) {
			return ruleMatch{state: triNo}
		}
		if f.Process.PID == 4 {
			f.Process.Path = "System"
		} else if f.Process.PID != 0 && strings.EqualFold(r.Program, "System") {
			return ruleMatch{state: triNo}
		}
	}
	m := matchRuleFlow(r, f)
	// EdgeTraversalPolicy 控制穿越网络边缘的流量，不限制本地接口的普通直连。
	// 只消除这个单独条件的歧义，其他未知项和取反筛选器保持原判。
	if m.state == triUnknown && len(m.unknowns) == 1 && m.unknowns[0] == "附加限制" &&
		unsupported == "需保留的原生附加条件：EdgeTraversalPolicy" {
		switch r.Extra["EdgeTraversalPolicy"] {
		case "1", "2", "3":
			return ruleMatch{state: triYes}
		}
	}
	return m
}

type analysisRule struct {
	rule   *Rule
	active bool
}

func analysisRules(p Policy) []analysisRule {
	keys := activeRuleKeySet(p)
	candidates := make([]analysisRule, 0, len(p.Rules)+len(p.ActiveRules))
	seen := make(map[string]bool, len(p.Rules))
	// 同一实例的活动条件优先于持久值。不同来源即使内部标识相同也不合并。
	for _, list := range [][]Rule{p.ActiveRules, p.Rules} {
		for i := range list {
			r := &list[i]
			key := r.Key()
			if seen[key] {
				continue
			}
			seen[key] = true
			active := keys[key]
			if p.ActiveRules == nil {
				active = r.Active
			}
			candidates = append(candidates, analysisRule{r, active})
		}
	}
	return candidates
}

func analyzeRules(p Policy, f Flow, candidates []analysisRule, listener bool) Verdict {
	return analyzeRulesWithSources(p, f, candidates, listener, nil)
}

func analyzeRulesWithSources(p Policy, f Flow, candidates []analysisRule, listener bool, sources *[]string) Verdict {
	type candidate struct {
		rule Rule
		m    ruleMatch
		inAc bool
		prof string // 针对哪个活动配置文件适用
	}
	profNames, profNote := flowCandidateProfiles(p, f)
	var related []Related

	// 先收集所有可能与流量相关的条目；对每个活动配置文件分别计算适用命中。
	var allEval []candidate
	for _, entry := range candidates {
		r := *entry.rule
		var m ruleMatch
		if listener {
			m = matchListenerRule(r, f)
		} else {
			m = matchRuleFlow(r, f)
		}
		if m.state == triNo {
			continue
		}
		// 配置文件维度若尚未能确定，按候选配置文件分别看规则是否覆盖。
		candsProf := profNames
		if len(candsProf) == 0 {
			candsProf = []string{""}
		}
		for _, pn := range candsProf {
			cm := m
			if pn != "" && !listHasAny(r.Profiles) {
				if ruleProfileListHas(r, pn) {
					// 从 unknowns 中移除纯由未指定配置文件引起的项。
					var kept []string
					for _, u := range cm.unknowns {
						if u != "配置文件" {
							kept = append(kept, u)
						}
					}
					cm.unknowns = kept
					if cm.state != triNo {
						cm.state = triYes
						if len(kept) > 0 {
							cm.state = triUnknown
						}
					}
				} else {
					continue
				}
			}
			allEval = append(allEval, candidate{rule: r, m: cm, inAc: entry.active, prof: pn})
		}
	}

	// 计算各候选配置文件下的判定。
	type profResult struct {
		name     string
		verdict  Verdict
		matchedA []string
		matchedB []string
	}
	var results []profResult
	for _, pn := range profNames {
		var allowYes, blockYes, blockUnk []string
		var allowUnkRules []string
		allowUnkRestricted := listener
		var bypassedAllow []string
		prof := profileByName(p, pn)
		for _, ce := range allEval {
			if ce.prof != "" && ce.prof != pn {
				continue
			}
			r := ce.rule
			if pn != "" && !ruleProfileListHas(r, pn) {
				continue
			}
			inProfActive := true
			if prof != nil {
				inProfActive = prof.Active
			}
			effective := r.Enabled && ce.inAc && inProfActive
			label := fmt.Sprintf("「%s」(%s)", r.Name, shortRuleID(r))
			switch {
			case !r.Enabled, !inProfActive:
				continue
			case !effective:
				// 启用了但未进入 ActiveStore 或未合并。
				if ce.m.state == triYes {
					reason := "持久规则启用，但未出现在当前活动策略集中"
					if prof != nil && !prof.MergeLocal && !isGroupPolicyRule(r) {
						reason = "配置文件未合并本地规则（MergeLocal 关闭），未进入活动判定"
					}
					related = append(related, Related{Rule: r, Category: RelPossible, Reason: label + "：" + reason + "（动作：" + r.Action + "）"})
				}
				continue
			}
			if !effective {
				continue
			}
			// 入站例外限制 BlockAll 使普通 Allow 规则不生效。
			if prof != nil && prof.BlockAll && normDir(f.Direction) != Outbound && strings.EqualFold(r.Action, Allow) {
				bypassedAllow = append(bypassedAllow, label)
				continue
			}
			switch {
			case strings.EqualFold(r.Action, Block) && ce.m.state == triYes:
				blockYes = append(blockYes, label)
			case strings.EqualFold(r.Action, Block) && ce.m.state == triUnknown:
				blockUnk = append(blockUnk, label+"（缺："+strings.Join(ce.m.unknowns, "、")+"）")
			case strings.EqualFold(r.Action, Allow) && ce.m.state == triYes:
				allowYes = append(allowYes, label)
			case strings.EqualFold(r.Action, Allow) && ce.m.state == triUnknown:
				allowUnkRules = append(allowUnkRules, label+"（限："+nonEmptyRuleText(r.RemoteAddr)+"）")
				if !listener {
					allowUnkRestricted = allowUnkRestricted || !anyValue(r.RemoteAddr)
				} else if anyValue(r.RemoteAddr) || len(ce.m.unknowns) != 1 || ce.m.unknowns[0] != "远端地址" {
					allowUnkRestricted = false
				} else if sources != nil {
					*sources = append(*sources, r.RemoteAddr)
				}
			}
		}

		v := Verdict{}
		switch {
		case prof == nil:
			v = Verdict{Summary: VerdictUnknown, Reason: "未读取到" + networkProfileLabel(pn) + "网络的参数（开关、默认动作或合并状态缺失）", Unknown: true}
		case !prof.Enabled:
			v = Verdict{Summary: VerdictProtOff, Reason: "此配置文件的防护已关闭；其他筛选机制的效果未知，规则匹配依据见关联列表。", Unknown: true}
		case len(blockYes) > 0:
			v.Summary = VerdictBlock
			v.Unknown = false
			v.Reason = "命中显式阻止规则（阻止优先）：" + strings.Join(limitStrings(blockYes, 4), "；")
			if len(allowYes) > 0 {
				v.Reason += fmt.Sprintf("；同时命中 %d 条允许规则，按阻止优先仍判定为阻止", len(allowYes))
			}
			if len(bypassedAllow) > 0 {
				v.Reason += "；另有允许规则受入站例外限制未生效"
			}
		case prof.BlockAll && normDir(f.Direction) != Outbound:
			v = Verdict{Summary: VerdictBlock, Reason: "配置文件已启用「阻止所有入站例外」（BlockAll），普通允许规则不生效", Unknown: false}
			if len(bypassedAllow) > 0 {
				v.Reason += "；未生效的允许规则见可能相关列表"
			}
		case len(allowYes) > 0:
			if len(blockUnk) > 0 {
				v.Summary = VerdictMixed
				v.Unknown = true
				v.Reason = "当前条件可命中显式允许规则（" + strings.Join(limitStrings(allowYes, 3), "；") + "），但另有阻止规则因缺少字段无法排除，阻止优先下结果取决于缺失条件：" + strings.Join(limitStrings(blockUnk, 2), "；")
			} else {
				v.Summary = VerdictAllow
				v.Reason = "命中适用显式允许规则：" + strings.Join(limitStrings(allowYes, 4), "；")
			}
		default:
			defAct := prof.DefaultInbound
			if normDir(f.Direction) == Outbound {
				defAct = prof.DefaultOutbound
			}
			defActNorm := strings.TrimSpace(defAct)
			if listener && len(allowUnkRules) == 0 && strings.EqualFold(defActNorm, Block) {
				v.Summary = VerdictDefBlock
				v.Reason = "没有匹配的允许规则，按" + networkProfileLabel(pn) + "网络的默认入站动作阻止"
			} else if listener && len(blockUnk) == 0 && strings.EqualFold(defActNorm, Allow) {
				v.Summary = VerdictAllow
				v.Reason = "没有匹配的阻止规则，按" + networkProfileLabel(pn) + "网络的默认入站动作允许"
			} else if len(allowUnkRules) > 0 || len(blockUnk) > 0 {
				// 区分「仅指定来源可允许、其余默认阻止」与普通部分重叠。
				restrictedOnly := len(blockUnk) == 0 && allowUnkRestricted &&
					normDir(f.Direction) != Outbound &&
					strings.EqualFold(defActNorm, Block) && strings.TrimSpace(f.RemoteAddr) == ""
				if restrictedOnly {
					v.Summary = VerdictOnlyIP
					v.Unknown = false
					v.Reason = "存在限定来源 IP 的适用允许规则，其余来源按默认入站动作阻止；具体允许来源：" + strings.Join(limitStrings(allowUnkRules, 3), "；")
				} else {
					v.Summary = VerdictMixed
					v.Unknown = true
					v.Reason = "部分规则因流量字段缺失仅能判定为可能命中，且配置文件默认动作"
					if defActNorm == "" {
						v.Reason += "未读取；"
					} else {
						v.Reason += "为「" + actionLabel(defActNorm) + "」；"
					}
					if len(allowUnkRules) > 0 {
						v.Reason += " 可能允许的规则：" + strings.Join(limitStrings(allowUnkRules, 3), "；") + "；"
					}
					if len(blockUnk) > 0 {
						v.Reason += " 可能阻止的规则：" + strings.Join(limitStrings(blockUnk, 3), "；")
					}
				}
			} else if strings.EqualFold(defActNorm, Block) {
				v.Summary = VerdictDefBlock
				v.Reason = "未命中适用的显式规则，采用" + networkProfileLabel(prof.Name) + "网络的默认" + dirLabel(f.Direction) + "动作：阻止"
			} else if strings.EqualFold(defActNorm, Allow) {
				v.Summary = VerdictAllow
				v.Reason = "未命中适用的显式规则，采用" + networkProfileLabel(prof.Name) + "网络的默认" + dirLabel(f.Direction) + "动作：允许（默认允许不等于显式独占放行）"
			} else {
				v.Summary = VerdictUnknown
				v.Unknown = true
				v.Reason = networkProfileLabel(prof.Name) + "网络的默认" + dirLabel(f.Direction) + "动作未读取，无法完成策略判定"
			}
		}
		if profNote != "" && len(profNames) > 1 {
			v.Reason = profNote + "。" + networkProfileLabel(pn) + "网络：" + v.Reason
		}
		if len(p.Missing) > 0 {
			v.Unknown = true
			v.Summary = VerdictUnknown
			v.Reason += "；策略读取存在缺失范围：" + strings.Join(p.Missing, "、")
		}
		results = append(results, profResult{name: pn, verdict: v})
	}

	// 构建统一 Related：适用、可能相关、当前停用或配置文件不匹配，去重并排序。
	type relItem struct {
		rel  Related
		rank int
		spec int
	}
	relMap := map[string]relItem{}
	for _, ce := range allEval {
		r := ce.rule
		// 只针对其方向/条件与流量相符的条目给一次最贴切的分类。
		key := r.Key()
		inProfScope := len(profNames) == 0
		for _, pn := range profNames {
			if ruleProfileListHas(r, pn) {
				inProfScope = true
			}
		}
		_ = f.Profile
		prof := profileByName(p, firstOr(profNames, f.Profile))
		profActive := true
		if prof != nil {
			profActive = prof.Active
		}
		var item relItem
		switch {
		case !r.Enabled:
			item = relItem{rel: Related{Rule: r, Category: RelInactive, Reason: "规则已停用，不参与当前判定（动作：" + actionLabel(r.Action) + "）"}, rank: 2, spec: ruleSpecificity(r)}
		case !inProfScope || (len(profNames) > 0 && !ruleProfileListHasAnyOf(r, profNames)):
			item = relItem{rel: Related{Rule: r, Category: RelInactive, Reason: "配置文件不匹配：规则限 " + strings.Join(r.Profiles, "/") + "，流量属 " + strings.Join(nonEmptyOr(profNames, []string{f.Profile}), "、")}, rank: 2, spec: ruleSpecificity(r)}
		case !profActive && prof != nil:
			item = relItem{rel: Related{Rule: r, Category: RelInactive, Reason: "配置文件 " + prof.Name + " 当前未激活，规则当前未适用"}, rank: 2, spec: ruleSpecificity(r)}
		case ce.m.state == triYes && ce.inAc && prof != nil && prof.Enabled:
			rank := 0
			if strings.EqualFold(r.Action, Block) {
				rank = -1
			}
			item = relItem{rel: Related{Rule: r, Category: RelApplicable, Reason: "条件相符且位于活动策略集（动作：" + actionLabel(r.Action) + "）"}, rank: rank, spec: ruleSpecificity(r)}
		default:
			var parts []string
			if ce.m.state == triUnknown && len(ce.m.unknowns) > 0 {
				parts = append(parts, "缺少判断字段："+strings.Join(ce.m.unknowns, "、"))
			}
			if !ce.inAc {
				parts = append(parts, "未确认位于当前活动策略集 ActiveStore")
			}
			if prof != nil && !prof.Enabled {
				parts = append(parts, "配置文件防护已关闭，规则当前不生效")
			}
			if prof != nil && prof.BlockAll && strings.EqualFold(r.Action, Allow) {
				parts = append(parts, "受 BlockAll 入站例外限制，此允许规则不生效")
			}
			if len(parts) == 0 {
				parts = append(parts, "条件部分重叠，需核对实际流量字段")
			}
			item = relItem{rel: Related{Rule: r, Category: RelPossible, Reason: strings.Join(parts, "；") + "（动作：" + actionLabel(r.Action) + "）"}, rank: 1, spec: ruleSpecificity(r)}
		}
		prev, ok := relMap[key]
		if !ok || item.rank < prev.rank || (item.rank == prev.rank && item.spec > prev.spec) {
			relMap[key] = item
		}
	}
	items := make([]relItem, 0, len(relMap))
	for _, it := range relMap {
		items = append(items, it)
	}
	slices.SortFunc(items, func(a, b relItem) int {
		if a.rank != b.rank {
			return a.rank - b.rank
		}
		if a.spec != b.spec {
			return b.spec - a.spec
		}
		return strings.Compare(a.rel.Rule.Name, b.rel.Rule.Name)
	})
	const maxRelated = 240
	var truncated int
	if len(items) > maxRelated {
		truncated = len(items) - maxRelated
		items = items[:maxRelated]
	}
	for _, it := range items {
		related = append(related, it.rel)
	}

	if len(profNames) == 0 {
		v := Verdict{Summary: VerdictUnknown, Unknown: true, Reason: "无法确定流量经过的活动配置文件：" + profNote}
		v.Related = related
		return v
	}
	v := results[0].verdict
	v.Related = related
	if len(results) > 1 {
		allSame := true
		for _, r := range results[1:] {
			if r.verdict.Summary != v.Summary || r.verdict.Unknown != v.Unknown {
				allSame = false
				break
			}
		}
		if !allSame {
			var per []string
			for _, r := range results {
				per = append(per, networkProfileLabel(r.name)+"网络："+r.verdict.Summary)
			}
			v.Summary = VerdictMixed
			v.Unknown = true
			v.Reason = "不同活动配置文件下的判定不同（" + strings.Join(per, "，") + "）；" + v.Reason
		}
	}
	if p.ActiveRules == nil && v.Summary != VerdictProtOff {
		v.Unknown = true
		if v.Summary != VerdictMixed && v.Summary != VerdictUnknown {
			v.Reason = "缺少 ActiveStore 活动策略集，以下仅按规则属性推断（" + v.Reason + "）"
			v.Summary = VerdictUnknown
		} else {
			v.Reason = "缺少 ActiveStore 活动策略集，活动规则范围未确认；" + v.Reason
		}
	}
	if truncated > 0 {
		v.Reason += fmt.Sprintf("（关联列表已按优先级显示前 %d 项，另有 %d 项从略）", maxRelated, truncated)
	}
	return v
}

func ruleProfileListHasAnyOf(r Rule, names []string) bool {
	for _, n := range names {
		if ruleProfileListHas(r, n) {
			return true
		}
	}
	return false
}

func firstOr(list []string, fallback string) string {
	if len(list) > 0 && strings.TrimSpace(list[0]) != "" {
		return list[0]
	}
	return fallback
}

func limitStrings(list []string, n int) []string {
	if len(list) <= n {
		return list
	}
	return append(append([]string{}, list[:n]...), fmt.Sprintf("等 %d 项", len(list)))
}

func shortRuleID(r Rule) string {
	name := r.ID.Name
	if name == "" {
		name = r.Instance
	}
	if len(name) > 8 {
		return "…" + name[len(name)-8:]
	}
	if name == "" {
		return "标识未读"
	}
	return name
}

func nonEmptyRuleText(s string) string {
	if anyValue(s) {
		return "任意"
	}
	return s
}

// 只翻译结构化的网络类型；规则名称、程序路径和原生标识保持原值。
func networkProfileLabel(name string) string {
	switch name {
	case Domain:
		return "域"
	case Private:
		return "专用"
	case Public:
		return "公用"
	}
	return name
}

func actionLabel(a string) string {
	switch strings.ToLower(strings.TrimSpace(a)) {
	case "allow":
		return "允许"
	case "block":
		return "阻止"
	default:
		if a == "" {
			return "未知"
		}
		return a
	}
}

func dirLabel(d string) string {
	switch normDir(d) {
	case Inbound:
		return "入站"
	case Outbound:
		return "出站"
	default:
		return "入/出站"
	}
}

func kindLabel(k string) string {
	switch k {
	case Create:
		return "新增"
	case Edit:
		return "修改"
	case Enable:
		return "启用"
	case Disable:
		return "停用"
	case Delete:
		return "删除"
	case Settings:
		return "配置文件设置"
	case Labels:
		return "标签调整"
	default:
		return k
	}
}

// ChangeRuleOriginLabel 与方向/动作标签一起供界面与预览使用。
func ChangeRuleOriginLabel(r Rule) string { return ChangeRuleOrigin(r) }

// ChangeDescribeRule 生成一行简洁的规则条件摘要（供当前值/目标值列）。
func ChangeDescribeRule(r Rule) string {
	parts := []string{
		dirLabel(r.Direction),
		actionLabel(r.Action),
		normProtoDisplay(r.Protocol),
		"本地端口 " + nonEmptyRuleText(r.LocalPort),
	}
	if !anyValue(r.RemotePort) {
		parts = append(parts, "远端端口 "+r.RemotePort)
	}
	parts = append(parts, "来源/远端 "+addrDisplay(r.RemoteAddr), "本地 "+addrDisplay(r.LocalAddr))
	if !anyValue(r.Program) {
		parts = append(parts, "程序 "+r.Program)
	}
	if !anyValue(r.Service) {
		parts = append(parts, "服务 "+r.Service)
	}
	parts = append(parts, "网卡 "+ifaceDisplay(r.Interfaces), "配置文件 "+profileDisplay(r.Profiles))
	en := "停用"
	if r.Enabled {
		en = "启用"
	}
	parts = append(parts, en)
	return strings.Join(parts, "；")
}

func normProtoDisplay(p string) string {
	switch normProto(p) {
	case Any:
		return "任意协议"
	case TCPUDP:
		return "TCP 和 UDP"
	default:
		return strings.ToUpper(strings.TrimSpace(p))
	}
}

func addrDisplay(a string) string {
	if anyValue(a) {
		return "任意"
	}
	return a
}

func ifaceDisplay(list []string) string {
	if len(list) == 0 {
		return "未明确"
	}
	if listHasAny(list) {
		return "全部"
	}
	return strings.Join(list, ", ")
}

func profileDisplay(list []string) string {
	if len(list) == 0 {
		return "未明确"
	}
	if listHasAny(list) {
		return "全部"
	}
	return strings.Join(list, "/")
}

// ChangeRuleDetail 输出未变条件与完整字段详情，供预览展开区使用。
func ChangeRuleDetail(r Rule) string {
	lines := []string{
		"显示名称：" + r.Name + "    内部标识：" + r.ID.Name + "    实例：" + r.Instance,
		"来源：" + ChangeRuleOrigin(r) + "    存储：" + r.ID.Store + "    分组：" + r.Group + "    权限：" + writableText(r),
		"方向/动作/状态：" + dirLabel(r.Direction) + " / " + actionLabel(r.Action) + " / " + boolText(r.Enabled, "启用", "停用") + " / 活动判定：" + boolText(r.Active, "是", "否"),
		"协议：" + normProtoDisplay(r.Protocol) + "    ICMP 类型/代码：" + nonEmptyRuleText(r.ICMP),
		"本地地址：" + addrDisplay(r.LocalAddr) + "    本地端口：" + nonEmptyRuleText(r.LocalPort),
		"远端地址：" + addrDisplay(r.RemoteAddr) + "    远端端口：" + nonEmptyRuleText(r.RemotePort),
		"程序：" + anyDisplay(r.Program) + "    服务：" + anyDisplay(r.Service),
		"接口 GUID：" + strings.Join(r.Interfaces, ", ") + "    接口类型：" + nonEmptyRuleText(r.InterfaceType) + "    配置文件：" + profileDisplay(r.Profiles),
	}
	if r.Description != "" {
		lines = append(lines, "描述："+r.Description)
	}
	if len(r.Missing) > 0 {
		lines = append(lines, "缺失条件："+strings.Join(r.Missing, "、"))
	}
	if r.ReadOnlyReason != "" {
		lines = append(lines, "只读原因："+r.ReadOnlyReason)
	}
	if len(r.Extra) > 0 {
		lines = append(lines, fmt.Sprintf("附加原生条件：%d 项（原样保留）", len(r.Extra)))
	}
	return strings.Join(lines, "\n")
}

func writableText(r Rule) string {
	if r.Writable {
		return "可写"
	}
	if r.ReadOnlyReason != "" {
		return "只读（" + r.ReadOnlyReason + "）"
	}
	return "只读"
}

func boolText(b bool, yes, no string) string {
	if b {
		return yes
	}
	return no
}

func anyDisplay(s string) string {
	if strings.TrimSpace(s) == "" {
		return "未指定"
	}
	if strings.TrimSpace(s) == Any {
		return "任意"
	}
	return s
}
