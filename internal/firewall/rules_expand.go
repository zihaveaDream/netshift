package firewall

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// 网卡类型字符串与 InterfaceType 原生位掩码的对应值。
const (
	RuleIfaceWired        = "Wired"
	RuleIfaceWireless     = "Wireless"
	RuleIfaceRemoteAccess = "RemoteAccess"
)

// 常见来源分类。Rule.Origin 与 RuleID.Source 使用这些值以便筛选一致。
const (
	OriginNetShift  = "NetShift"
	OriginWindows   = "Windows 系统"
	OriginThirdPart = "第三方应用"
	OriginGPO       = "组策略"
	OriginMDM       = "MDM"
	OriginUnknown   = "来源不明"
)

// CloneRule 深拷贝规则中的切片与映射，供预览步骤和跨线程快照使用。
func CloneRule(r Rule) Rule {
	r.Interfaces = append([]string(nil), r.Interfaces...)
	r.Profiles = append([]string(nil), r.Profiles...)
	r.Missing = append([]string(nil), r.Missing...)
	if r.Extra != nil {
		m := make(map[string]string, len(r.Extra))
		for k, v := range r.Extra {
			m[k] = v
		}
		r.Extra = m
	}
	return r
}

// CloneProfile 深拷贝配置文件中的切片与 Local 映射，供设置步骤的 Before/After 使用。
func CloneProfile(p Profile) Profile {
	p.Interfaces = append([]string(nil), p.Interfaces...)
	p.Missing = append([]string(nil), p.Missing...)
	if p.Local != nil {
		m := make(map[string]string, len(p.Local))
		for k, v := range p.Local {
			m[k] = v
		}
		p.Local = m
	}
	return p
}

func normalizeAnyToken(s string) string {
	t := strings.TrimSpace(s)
	if t == Any || strings.EqualFold(t, "Any") || t == "全部" {
		return Any
	}
	return t
}

func canonicalAddressList(input string) (string, error) {
	trimmed := strings.TrimSpace(input)
	if trimmed == Any || strings.EqualFold(trimmed, "Any") {
		return Any, nil
	}
	if trimmed == "" {
		return "", errors.New("地址不能为空；如需任意地址请明确选择「任意」")
	}
	ranges, err := ParseAddresses(trimmed)
	if err != nil {
		return "", err
	}
	if len(ranges) == 0 {
		return "", errors.New("地址列表为空")
	}
	texts := make([]string, 0, len(ranges))
	for _, r := range ranges {
		texts = append(texts, r.Text)
	}
	// 去重后统一排序，保证幂等。
	sort.Strings(texts)
	out := texts[:0]
	for _, t := range texts {
		if len(out) == 0 || out[len(out)-1] != t {
			out = append(out, t)
		}
	}
	return strings.Join(out, ","), nil
}

func ruleAddressFamilyFlags(canon string) (v4, v6 bool, v4Text, v6Text string, err error) {
	if canon == Any {
		return true, true, Any, Any, nil
	}
	ranges, err := ParseAddresses(canon)
	if err != nil {
		return false, false, "", "", err
	}
	var a, b []string
	for _, r := range ranges {
		if r.First.Is4() {
			a = append(a, r.Text)
		} else {
			b = append(b, r.Text)
		}
	}
	if len(a) > 0 {
		v4 = true
		v4Text = strings.Join(a, ",")
	}
	if len(b) > 0 {
		v6 = true
		v6Text = strings.Join(b, ",")
	}
	return v4, v6, v4Text, v6Text, nil
}

func canonicalICMP(protocol, icmp string) (string, error) {
	raw := strings.TrimSpace(icmp)
	if protocol != ICMPv4 && protocol != ICMPv6 {
		if raw == "" || raw == Any || strings.EqualFold(raw, "Any") {
			return "", nil
		}
		return "", errors.New("仅 ICMPv4 或 ICMPv6 协议可配置 ICMP 类型与代码")
	}
	if raw == "" || raw == Any || strings.EqualFold(raw, "Any") {
		return Any, nil
	}
	seen := map[string]bool{}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		item := strings.TrimSpace(part)
		if item == "" {
			return "", errors.New("ICMP 类型与代码存在空分项")
		}
		item = strings.ReplaceAll(item, "/", ":")
		left, right, hasCode := strings.Cut(item, ":")
		tv, err := strconv.Atoi(strings.TrimSpace(left))
		if err != nil || tv < 0 || tv > 255 {
			return "", fmt.Errorf("ICMP 类型 %q 无效，须为 0–255 整数", left)
		}
		codeText := "*"
		if hasCode {
			ct := strings.TrimSpace(right)
			if ct != "*" && !strings.EqualFold(ct, "Any") {
				cv, err := strconv.Atoi(ct)
				if err != nil || cv < 0 || cv > 255 {
					return "", fmt.Errorf("ICMP 代码 %q 无效，须为 0–255 或 *", ct)
				}
				codeText = strconv.Itoa(cv)
			}
		}
		canon := fmt.Sprintf("%d:%s", tv, codeText)
		if !seen[canon] {
			seen[canon] = true
			out = append(out, canon)
		}
	}
	if len(out) == 0 {
		return "", errors.New("ICMP 条件为空")
	}
	sort.Strings(out)
	return strings.Join(out, ","), nil
}

func protocolGroup(p string) ([]string, error) {
	switch strings.TrimSpace(p) {
	case TCP, "6":
		return []string{TCP}, nil
	case UDP, "17":
		return []string{UDP}, nil
	case TCPUDP:
		return []string{TCP, UDP}, nil
	case ICMPv4, "1":
		return []string{ICMPv4}, nil
	case ICMPv6, "58":
		return []string{ICMPv6}, nil
	case Any:
		return []string{Any}, nil
	case "":
		return nil, errors.New("协议不能为空；如需任意协议请明确选择任意协议")
	default:
		s := strings.TrimSpace(p)
		n, perr := strconv.Atoi(s)
		if perr == nil && n >= 0 && n <= 255 {
			return []string{strconv.Itoa(n)}, nil
		}
		return nil, fmt.Errorf("不支持的协议 %q；支持 TCP、UDP、TCP+UDP、ICMPv4、ICMPv6 或任意协议", p)
	}
}

func normalizeStringSet(items []string, kind string) ([]string, error) {
	if len(items) == 0 {
		return nil, fmt.Errorf("%s列表为空；请明确选择全部（任意）或指定项", kind)
	}
	seen := map[string]bool{}
	var out []string
	hasAny := false
	for _, raw := range items {
		t := strings.TrimSpace(raw)
		if t == "" {
			return nil, fmt.Errorf("%s列表含空项", kind)
		}
		if t == Any || strings.EqualFold(t, "Any") {
			hasAny = true
			continue
		}
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	if hasAny {
		if len(out) > 0 {
			return nil, fmt.Errorf("%s「任意」与指定项互斥，不能同时选择", kind)
		}
		return []string{Any}, nil
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s列表为空", kind)
	}
	sort.Strings(out)
	return out, nil
}

func normalizeProfiles(profiles []string) ([]string, error) {
	out, err := normalizeStringSet(profiles, "配置文件")
	if err != nil {
		return nil, err
	}
	if len(out) == 1 && out[0] == Any {
		return out, nil
	}
	has := map[string]bool{}
	for _, p := range out {
		switch p {
		case Domain, Private, Public:
			has[p] = true
		default:
			return nil, fmt.Errorf("无效配置文件 %q；仅支持 Domain、Private、Public 或 Any", p)
		}
	}
	if has[Domain] && has[Private] && has[Public] {
		return []string{Any}, nil
	}
	ordered := make([]string, 0, 3)
	for _, p := range []string{Domain, Private, Public} {
		if has[p] {
			ordered = append(ordered, p)
		}
	}
	return ordered, nil
}

func isRuleASCIIPathLetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func validateRuleProgramFormat(program string) error {
	p := strings.TrimSpace(program)
	if p == Any || strings.EqualFold(p, "Any") {
		return nil
	}
	if p == "" {
		return errors.New("程序条件为空；请填写完整映像路径或明确选择「全部程序」")
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f || r == 0 {
			return errors.New("程序路径包含控制字符")
		}
	}
	norm := strings.ReplaceAll(p, "/", `\`)
	if len(norm) >= 3 && norm[1] == ':' && norm[2] == '\\' && isRuleASCIIPathLetter(norm[0]) {
		return nil
	}
	if strings.HasPrefix(norm, `\\`) {
		parts := strings.Split(strings.TrimPrefix(norm, `\\`), `\`)
		if len(parts) >= 3 && parts[0] != "" && parts[1] != "" {
			return nil
		}
		return errors.New(`UNC 程序路径须形如 \\服务器\共享\程序.exe`)
	}
	if strings.HasPrefix(norm, "%") {
		rest := strings.TrimPrefix(norm, "%")
		if end := strings.Index(rest, `\`); end > 1 && strings.Contains(rest[:end], "%") {
			return nil
		}
	}
	return errors.New("程序路径必须是完整映像路径（如 C:\\Tools\\app.exe 或 %ProgramFiles%\\Tools\\app.exe），不能只用文件名或 PID")
}

func validateRuleServiceFormat(service string) error {
	s := strings.TrimSpace(service)
	if s == Any || strings.EqualFold(s, "Any") {
		return nil
	}
	if s == "" {
		return errors.New("服务条件为空；请填写服务短名或明确选择「全部服务」")
	}
	if len(s) > 256 {
		return errors.New("服务短名过长")
	}
	for _, r := range s {
		if r <= 0x20 || r == 0x7f || r == '\\' || r == '/' {
			return fmt.Errorf("服务短名 %q 含空白、路径分隔符或控制字符", s)
		}
	}
	return nil
}

// ValidateProgramService 校验程序路径为磁盘上存在的映像、服务存在且宿主关系一致。
// 纯查询检查，不修改系统。
func ValidateProgramService(program, service string) error {
	p := normalizeAnyToken(program)
	s := normalizeAnyToken(service)
	if p != Any {
		if err := validateRuleProgramFormat(p); err != nil {
			return err
		}
	}
	if s != Any {
		if err := validateRuleServiceFormat(s); err != nil {
			return err
		}
	}
	return validateRulesProgramServiceNative(p, s)
}

// ExpandRule 规范化和校验规则草稿，并拆分双向、TCP+UDP 以及可配对的地址族组合。
// 返回结果按方向、协议、地址族固定顺序排列；重复调用保持幂等。
func ExpandRule(ctx context.Context, _ Policy, r Rule) ([]Rule, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" || strings.ContainsAny(r.Name, "\x00\r\n") {
		return nil, errors.New("请输入有效的规则名称")
	}

	var dirs []string
	switch r.Direction {
	case Inbound, Outbound:
		dirs = []string{r.Direction}
	case Both:
		dirs = []string{Inbound, Outbound}
	default:
		return nil, fmt.Errorf("方向 %q 无效，须为 Inbound、Outbound 或 Both", r.Direction)
	}
	if r.Action != Allow && r.Action != Block {
		return nil, fmt.Errorf("动作 %q 无效，须为 Allow 或 Block", r.Action)
	}

	protoList, err := protocolGroup(r.Protocol)
	if err != nil {
		return nil, err
	}

	type portCond struct{ lp, rp string }
	portsByProto := make(map[string]portCond, len(protoList))
	for _, proto := range protoList {
		lp, rp := strings.TrimSpace(r.LocalPort), strings.TrimSpace(r.RemotePort)
		if proto == TCP || proto == UDP {
			if lp == "" || rp == "" {
				return nil, errors.New("TCP/UDP 的本地端口和远端端口均不能为空；如需任意端口请明确选择「任意」")
			}
			ln, err := NormalizePorts(lp)
			if err != nil {
				return nil, fmt.Errorf("本地端口：%w", err)
			}
			rn, err := NormalizePorts(rp)
			if err != nil {
				return nil, fmt.Errorf("远端端口：%w", err)
			}
			portsByProto[proto] = portCond{ln, rn}
		} else {
			if (lp != "" && normalizeAnyToken(lp) != Any) || (rp != "" && normalizeAnyToken(rp) != Any) {
				return nil, fmt.Errorf("协议 %s 不使用端口，请先明确清除端口条件（设为任意）", proto)
			}
			portsByProto[proto] = portCond{Any, Any}
		}
	}

	type addrPair struct{ l, r string }
	var addrPairs []addrPair
	lc, err := canonicalAddressList(r.LocalAddr)
	if err != nil {
		return nil, fmt.Errorf("本地地址：%w", err)
	}
	rc, err := canonicalAddressList(r.RemoteAddr)
	if err != nil {
		return nil, fmt.Errorf("远端地址：%w", err)
	}
	lv4, lv6, lv4Text, lv6Text, err := ruleAddressFamilyFlags(lc)
	if err != nil {
		return nil, err
	}
	rv4, rv6, rv4Text, rv6Text, err := ruleAddressFamilyFlags(rc)
	if err != nil {
		return nil, err
	}
	switch r.Protocol {
	case ICMPv4:
		if (lc != Any && lv6Text != "") || (rc != Any && rv6Text != "") {
			return nil, errors.New("ICMPv4 仅接受 IPv4 地址或任意地址，输入中混有 IPv6 地址")
		}
		addrPairs = append(addrPairs, addrPair{lc, rc})
	case ICMPv6:
		if (lc != Any && lv4Text != "") || (rc != Any && rv4Text != "") {
			return nil, errors.New("ICMPv6 仅接受 IPv6 地址或任意地址，输入中混有 IPv4 地址")
		}
		addrPairs = append(addrPairs, addrPair{lc, rc})
	default:
		seenPair := map[string]bool{}
		candidates := [][2]string{}
		if lv4 && rv4 {
			l, rr := lv4Text, rv4Text
			if l == "" {
				l = Any
			}
			if rr == "" {
				rr = Any
			}
			candidates = append(candidates, [2]string{l, rr})
		}
		if lv6 && rv6 {
			l, rr := lv6Text, rv6Text
			if l == "" {
				l = Any
			}
			if rr == "" {
				rr = Any
			}
			candidates = append(candidates, [2]string{l, rr})
		}
		for _, cand := range candidates {
			key := cand[0] + "\x00" + cand[1]
			if !seenPair[key] {
				seenPair[key] = true
				addrPairs = append(addrPairs, addrPair{cand[0], cand[1]})
			}
		}
		if len(addrPairs) == 0 {
			return nil, errors.New("本地与远端地址没有可配对的地址族（例如一端仅 IPv4、另一端仅 IPv6），无法提交")
		}
	}

	ifaceList, err := normalizeStringSet(r.Interfaces, "网卡")
	if err != nil {
		return nil, err
	}
	profList, err := normalizeProfiles(r.Profiles)
	if err != nil {
		return nil, err
	}
	program := normalizeAnyToken(r.Program)
	if err := validateRuleProgramFormat(program); err != nil {
		return nil, err
	}
	service := normalizeAnyToken(r.Service)
	if err := validateRuleServiceFormat(service); err != nil {
		return nil, err
	}
	ifaceType := strings.TrimSpace(r.InterfaceType)
	switch ifaceType {
	case "", Any:
		ifaceType = Any
	case RuleIfaceWired, RuleIfaceWireless, RuleIfaceRemoteAccess:
	default:
		return nil, fmt.Errorf("网卡类型条件 %q 无效", r.InterfaceType)
	}

	out := make([]Rule, 0, len(dirs)*len(protoList)*len(addrPairs))
	seen := map[string]bool{}
	for _, dir := range dirs {
		for _, proto := range protoList {
			icmpVal, err := canonicalICMP(proto, r.ICMP)
			if err != nil {
				return nil, err
			}
			for _, ap := range addrPairs {
				base := CloneRule(r)
				base.Direction = dir
				base.Protocol = proto
				base.ICMP = icmpVal
				base.LocalAddr = ap.l
				base.RemoteAddr = ap.r
				base.LocalPort = portsByProto[proto].lp
				base.RemotePort = portsByProto[proto].rp
				base.Interfaces = append([]string(nil), ifaceList...)
				base.Profiles = append([]string(nil), profList...)
				base.InterfaceType = ifaceType
				base.Program = program
				base.Service = service
				base.ID.Source = strings.TrimSpace(base.ID.Source)
				if base.ID.Store == "" {
					base.ID.Store = "PersistentStore"
				}
				key := rulesExpandedKey(base)
				if !seen[key] {
					seen[key] = true
					out = append(out, base)
				}
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("拆分后没有可生成的规则组合")
	}
	return out, nil
}

func rulesExpandedKey(r Rule) string {
	return stringKey(r.Direction, r.Action, r.Protocol, r.ICMP, r.Program, r.Service,
		r.LocalAddr, r.RemoteAddr, r.LocalPort, r.RemotePort,
		strings.Join(r.Interfaces, "\x1f"), strings.Join(r.Profiles, "\x1f"), r.InterfaceType)
}

// ServiceSummary 返回服务显示名与宿主程序摘要（纯只读查询）；非本机服务或不可读时返回原因。
func ServiceSummary(service string) string {
	s := strings.TrimSpace(service)
	if s == "" || normalizeAnyToken(s) == Any {
		return ""
	}
	if err := validateRuleServiceFormat(s); err != nil {
		return err.Error()
	}
	return serviceSummaryNative(s)
}

// RulesCanToggleDelete 判断规则是否属于本机持久可启停/删除对象（原生写入时还会重核来源位）。
func RulesCanToggleDelete(r Rule) (bool, string) {
	if !r.Writable {
		if reason := strings.TrimSpace(r.ReadOnlyReason); reason != "" {
			return false, reason
		}
		return false, "当前规则只读"
	}
	if !r.ID.Valid() || strings.TrimSpace(r.ID.Name) == "" || r.Instance == "" {
		return false, "原生规则身份不完整"
	}
	if len(r.Missing) > 0 {
		return false, "原生条件缺失：" + strings.Join(r.Missing, "、")
	}
	if r.ID.Store != "PersistentStore" || !r.Persistent {
		return false, "非本地持久规则（组策略、活动策略临时项或动态规则不支持本地启停/删除）"
	}
	switch r.Origin {
	case OriginGPO, OriginMDM, OriginUnknown:
		if r.ReadOnlyReason != "" {
			return false, r.ReadOnlyReason
		}
		return false, "受管来源规则只读"
	}
	return true, ""
}

// RulesFamilyOf 判断规则条件的地址族标签，供界面展示与核对。
func RulesFamilyOf(r Rule) string {
	if r.Protocol == ICMPv4 {
		return IPv4
	}
	if r.Protocol == ICMPv6 {
		return IPv6
	}
	lc, err1 := canonicalAddressList(r.LocalAddr)
	rc, err2 := canonicalAddressList(r.RemoteAddr)
	if err1 == nil && err2 == nil {
		_, _, l4t, l6t, _ := ruleAddressFamilyFlags(lc)
		_, _, r4t, r6t, _ := ruleAddressFamilyFlags(rc)
		lOnly4 := l4t != "" && l6t == ""
		lOnly6 := l6t != "" && l4t == ""
		rOnly4 := r4t != "" && r6t == ""
		rOnly6 := r6t != "" && r4t == ""
		if (lOnly4 && (rOnly4 || rc == Any)) || (lc == Any && rOnly4) {
			return IPv4
		}
		if (lOnly6 && (rOnly6 || rc == Any)) || (lc == Any && rOnly6) {
			return IPv6
		}
	}
	return "IPv4/IPv6"
}
