package subnet

import (
	"encoding/binary"
	"fmt"
	"math/bits"
	"net"
	"strconv"
	"strings"

	"netshift/internal/model"
)

// Output bounds for operations that could otherwise enumerate huge spaces.
const (
	DefaultSplitLimit     = 256
	DefaultRangeCIDRLimit = 64
	RoleNetwork           = "网络地址"
	RoleBroadcast         = "广播地址"
	RoleHost              = "可用主机地址"
	RoleOutside           = "子网外"
)

// ParseIPv4 parses one dotted decimal IPv4 address into its 32-bit value.
func ParseIPv4(s string) (uint32, error) {
	s = strings.TrimSpace(s)
	if err := model.ValidateIPv4(s); err != nil {
		return 0, err
	}
	ip := net.ParseIP(s)
	if ip == nil || ip.To4() == nil {
		return 0, fmt.Errorf("IP 地址无效：%s", s)
	}
	return binary.BigEndian.Uint32(ip.To4()), nil
}

// FormatIPv4 renders a 32-bit value as dotted decimal.
func FormatIPv4(v uint32) string {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], v)
	return net.IP(b[:]).String()
}

// ParseMaskInput accepts a dotted mask, a /prefix or a bare prefix number and
// returns the canonical dotted mask and prefix length.
func ParseMaskInput(s string) (string, int, error) {
	v := strings.TrimSpace(s)
	if v == "" {
		return "", 0, fmt.Errorf("子网掩码为空")
	}
	if strings.HasPrefix(v, "/") {
		v = strings.TrimSpace(strings.TrimPrefix(v, "/"))
	}
	if !strings.Contains(v, ".") {
		n, err := strconv.ParseUint(v, 10, 8)
		if err != nil || n > 32 {
			return "", 0, fmt.Errorf("前缀长度应在 0~32 之间：%s", v)
		}
		return model.PrefixMask(int(n)), int(n), nil
	}
	if err := model.ValidateMask(v); err != nil {
		return "", 0, err
	}
	prefix := model.MaskPrefix(v)
	if prefix < 0 {
		return "", 0, fmt.Errorf("子网掩码无效：%s", v)
	}
	return v, prefix, nil
}

// ParseCalcInput parses the calculator's main address input: an IPv4 address
// (using defaultPrefix) or an IP followed by /prefix or /dotted-mask.
func ParseCalcInput(s string, defaultPrefix int) (ip string, prefix int, err error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", 0, fmt.Errorf("IP 地址为空")
	}
	ipPart := s
	maskPart := ""
	if i := strings.IndexByte(s, '/'); i >= 0 {
		ipPart = strings.TrimSpace(s[:i])
		maskPart = strings.TrimSpace(s[i+1:])
		if ipPart == "" {
			return "", 0, fmt.Errorf("IP 地址为空")
		}
		if maskPart == "" {
			return "", 0, fmt.Errorf("CIDR 缺少前缀或掩码：%s", s)
		}
	}
	if _, err := ParseIPv4(ipPart); err != nil {
		return "", 0, err
	}
	if maskPart != "" {
		if strings.Contains(maskPart, "/") {
			return "", 0, fmt.Errorf("CIDR 只能包含一个斜杠：%s", s)
		}
		_, p, err := ParseMaskInput(maskPart)
		if err != nil {
			return "", 0, err
		}
		return ipPart, p, nil
	}
	if defaultPrefix < 0 || defaultPrefix > 32 {
		return "", 0, fmt.Errorf("前缀长度无效：%d", defaultPrefix)
	}
	return ipPart, defaultPrefix, nil
}

// ParseTarget parses a CIDR ("10.0.0.0/24", "10.0.0.1/255.255.255.0") or
// "IP mask" into a subnet Info. A prefix or mask is required.
func ParseTarget(s string) (Info, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Info{}, fmt.Errorf("请输入 CIDR 网段或 IP 掩码")
	}
	if strings.Count(s, "/") > 1 {
		return Info{}, fmt.Errorf("CIDR 只能包含一个斜杠：%s", s)
	}
	ipPart, suffix := "", ""
	fields := strings.Fields(s)
	if len(fields) == 2 {
		ipPart, suffix = fields[0], fields[1]
	} else if len(fields) > 2 {
		return Info{}, fmt.Errorf("无法识别的网段：%s", s)
	} else if i := strings.IndexByte(s, '/'); i > 0 {
		ipPart, suffix = strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+1:])
	} else {
		return Info{}, fmt.Errorf("请输入带前缀或掩码的网段（如 192.168.1.0/24）：%s", s)
	}
	if ipPart == "" || suffix == "" {
		return Info{}, fmt.Errorf("无法识别的网段：%s", s)
	}
	if _, err := ParseIPv4(ipPart); err != nil {
		return Info{}, err
	}
	_, prefix, err := ParseMaskInput(suffix)
	if err != nil {
		return Info{}, err
	}
	return ComputePrefix(ipPart, prefix)
}

func mustUint32(s string) uint32 {
	v, _ := ParseIPv4(s)
	return v
}

func infoRange(i Info) (uint32, uint32) {
	return mustUint32(i.Network), mustUint32(i.Broadcast)
}

// SameNetwork reports whether two subnets have the same network address and
// prefix length.
func SameNetwork(a, b Info) bool {
	return a.Prefix == b.Prefix && a.Network != "" && a.Network == b.Network
}

// Relation describes how two subnets relate.
type Relation struct {
	Same         bool
	ContainsAB   bool // A contains B
	ContainsBA   bool // B contains A
	Overlap      bool
	Adjacent     bool
	CanMerge     bool
	Merged       Info
	OverlapStart string
	OverlapEnd   string
}

// Compare compares two subnets: same, containment, overlap, adjacency and
// whether a single adjacent merge is possible.
func Compare(a, b Info) Relation {
	var r Relation
	if a.Network == "" || b.Network == "" {
		return r
	}
	aStart, aEnd := infoRange(a)
	bStart, bEnd := infoRange(b)
	aS, aE, bS, bE := uint64(aStart), uint64(aEnd), uint64(bStart), uint64(bEnd)
	r.Same = SameNetwork(a, b)
	r.ContainsAB = aS <= bS && bE <= aE
	r.ContainsBA = bS <= aS && aE <= bE
	if aS <= bE && bS <= aE {
		r.Overlap = true
		lo, hi := aS, aE
		if bS > lo {
			lo = bS
		}
		if bE < hi {
			hi = bE
		}
		r.OverlapStart = FormatIPv4(uint32(lo))
		r.OverlapEnd = FormatIPv4(uint32(hi))
	}
	r.Adjacent = aE+1 == bS || bE+1 == aS
	if r.Adjacent && a.Prefix == b.Prefix && a.Prefix > 0 {
		merged, err := MergeAdjacent(a, b)
		if err == nil {
			r.CanMerge = true
			r.Merged = merged
		}
	}
	return r
}

// MergeAdjacent merges two equal-prefix adjacent subnets into their common
// supernet. Identical subnets are invalid for merge; different prefixes,
// non-adjacent ranges and /0 are refused with an error.
func MergeAdjacent(a, b Info) (Info, error) {
	if a.Network == "" || b.Network == "" {
		return Info{}, fmt.Errorf("网段无效")
	}
	if SameNetwork(a, b) {
		return Info{}, fmt.Errorf("两个网段相同，无需合并")
	}
	if a.Prefix != b.Prefix {
		return Info{}, fmt.Errorf("前缀不同（/%d 与 /%d），无法直接合并为单一网段", a.Prefix, b.Prefix)
	}
	aStart, aEnd := infoRange(a)
	bStart, bEnd := infoRange(b)
	if uint64(aEnd)+1 != uint64(bStart) && uint64(bEnd)+1 != uint64(aStart) {
		return Info{}, fmt.Errorf("两个网段不相邻，不能合并为单一上级网段")
	}
	if a.Prefix == 0 {
		return Info{}, fmt.Errorf("/0 已是最大网段，无法继续合并")
	}
	start := aStart
	if bStart < start {
		start = bStart
	}
	// 等长、相邻的两个子网不一定共享一个直接父网段。
	// 低地址必须是合并后网段的起点；/1 合并时跨度为 2^32。
	span := uint64(1) << uint(33-a.Prefix)
	if uint64(start)%span != 0 {
		return Info{}, fmt.Errorf("两个网段相邻，但不在同一个 /%d 父网段内", a.Prefix-1)
	}
	return ComputePrefix(FormatIPv4(start), a.Prefix-1)
}

// SplitInfo divides info into equal subnets with newPrefix. The result is
// bounded by max: a split that would exceed max returns an error instead of
// allocating an enormous slice.
func SplitInfo(info Info, newPrefix, max int) ([]Info, error) {
	if info.Network == "" {
		return nil, fmt.Errorf("请先得到有效的当前网段")
	}
	if newPrefix < info.Prefix || newPrefix > 32 {
		return nil, fmt.Errorf("目标前缀 /%d 必须在当前前缀 /%d 到 /32 之间", newPrefix, info.Prefix)
	}
	if newPrefix == info.Prefix {
		return []Info{info}, nil
	}
	if max <= 0 {
		max = DefaultSplitLimit
	}
	count := uint64(1) << uint(newPrefix-info.Prefix)
	if count > uint64(max) {
		return nil, fmt.Errorf("拆分将产生 %d 个子网，超过输出上限 %d；请减小目标前缀或缩小范围", count, max)
	}
	base := uint64(mustUint32(info.Network))
	step := uint64(1) << uint(32-newPrefix)
	out := make([]Info, 0, int(count))
	for i := uint64(0); i < count; i++ {
		network := uint32(base + i*step)
		child, err := ComputePrefix(FormatIPv4(network), newPrefix)
		if err != nil {
			return nil, err
		}
		out = append(out, child)
	}
	return out, nil
}

// RangeToCIDR converts an inclusive IPv4 range into the minimal list of CIDR
// blocks. The output is bounded by max (DefaultRangeCIDRLimit when <= 0).
func RangeToCIDR(start, end string, max int) ([]string, error) {
	sVal, err := ParseIPv4(start)
	if err != nil {
		return nil, fmt.Errorf("起始地址：%w", err)
	}
	eVal, err := ParseIPv4(end)
	if err != nil {
		return nil, fmt.Errorf("结束地址：%w", err)
	}
	if sVal > eVal {
		return nil, fmt.Errorf("起始地址 %s 大于结束地址 %s", FormatIPv4(sVal), FormatIPv4(eVal))
	}
	if max <= 0 {
		max = DefaultRangeCIDRLimit
	}
	s := uint64(sVal)
	e := uint64(eVal)
	var out []string
	for s <= e {
		if len(out) >= max {
			return nil, fmt.Errorf("结果超过输出上限 %d 个 CIDR，请缩小地址范围", max)
		}
		maxAlign := 32
		if s != 0 {
			maxAlign = bits.TrailingZeros32(uint32(s))
		}
		remaining := e - s + 1
		maxFit := 32
		for maxFit > 0 && (uint64(1)<<uint(maxFit)) > remaining {
			maxFit--
		}
		fit := maxAlign
		if maxFit < fit {
			fit = maxFit
		}
		prefix := 32 - fit
		out = append(out, fmt.Sprintf("%s/%d", FormatIPv4(uint32(s)), prefix))
		s += uint64(1) << uint(fit)
	}
	return out, nil
}

// ClassifyIP reports how addr relates to info: network address, broadcast
// address, usable host address, or outside. /31 and /32 follow Windows
// semantics where every address is usable.
func ClassifyIP(info Info, addr string) (role string, inside bool, err error) {
	v, err := ParseIPv4(addr)
	if err != nil {
		return "", false, err
	}
	if info.Network == "" {
		return "", false, fmt.Errorf("请先得到有效的当前网段")
	}
	n, b := infoRange(info)
	if v < n || v > b {
		return RoleOutside, false, nil
	}
	switch info.Prefix {
	case 31, 32:
		return RoleHost, true, nil
	}
	switch v {
	case n:
		return RoleNetwork, true, nil
	case b:
		return RoleBroadcast, true, nil
	default:
		return RoleHost, true, nil
	}
}

// PrefixNote explains special prefix lengths, especially /31 and /32.
func PrefixNote(prefix int) string {
	switch prefix {
	case 0:
		return "前缀 /0：覆盖整个 IPv4 地址空间（0.0.0.0/0），无法再合并或拆分为更少网段。"
	case 31:
		return "前缀 /31：点对点链路地址，按 Windows 语义 2 个地址均可用，不保留网络地址和广播地址。"
	case 32:
		return "前缀 /32：单主机地址，仅该地址 1 个可用，常用于单机路由或环回。"
	}
	return ""
}
