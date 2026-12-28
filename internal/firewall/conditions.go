package firewall

import (
	"cmp"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

type PortRange struct {
	First, Last uint16
}

func portNumber(s string) (uint16, error) {
	n, err := strconv.ParseUint(strings.TrimSpace(s), 10, 16)
	if err != nil || n == 0 {
		return 0, fmt.Errorf("端口 %q 无效，请填写 1–65535 的整数", s)
	}
	return uint16(n), nil
}

// ParsePorts 只解析明确的范围。任意由调用方单独处理，避免空值被放宽。
func ParsePorts(input string) ([]PortRange, error) {
	var ranges []PortRange
	for _, item := range strings.Split(input, ",") {
		left, right, pair := strings.Cut(item, "-")
		first, err := portNumber(left)
		if err != nil {
			return nil, err
		}
		last := first
		if pair {
			last, err = portNumber(right)
			if err != nil {
				return nil, err
			}
			if last < first {
				return nil, fmt.Errorf("端口段 %q 起点大于终点，例如 8000-8010", item)
			}
		}
		ranges = append(ranges, PortRange{first, last})
	}
	slices.SortFunc(ranges, func(a, b PortRange) int { return cmp.Compare(a.First, b.First) })
	out := ranges[:0]
	for _, r := range ranges {
		if n := len(out); n > 0 && r.First <= out[n-1].Last {
			out[n-1].Last = max(out[n-1].Last, r.Last)
		} else {
			out = append(out, r)
		}
	}
	return out, nil
}

func NormalizePorts(input string) (string, error) {
	if strings.TrimSpace(input) == Any {
		return Any, nil
	}
	ranges, err := ParsePorts(input)
	if err != nil {
		return "", err
	}
	var items []string
	for _, r := range ranges {
		text := strconv.Itoa(int(r.First))
		if r.Last != r.First {
			text += "-" + strconv.Itoa(int(r.Last))
		}
		items = append(items, text)
	}
	return strings.Join(items, ","), nil
}

// ContainsPort 用于数值搜索，避免将任意远端端口当作关键词命中。
// 候选规则的策略匹配需额外处理 Any。
func ContainsPort(input, query string) bool {
	if input == Any || input == "" {
		return false
	}
	port, err := portNumber(query)
	if err != nil {
		return false
	}
	ranges, err := ParsePorts(input)
	if err != nil {
		return false
	}
	for _, r := range ranges {
		if port >= r.First && port <= r.Last {
			return true
		}
	}
	return false
}

type AddressRange struct {
	First, Last netip.Addr
	Text        string
}

func addressItem(item string) (AddressRange, error) {
	var zero AddressRange
	if strings.Contains(item, "/") {
		prefix, err := netip.ParsePrefix(item)
		if err != nil || prefix.Addr().Is4In6() {
			return zero, fmt.Errorf("网段 %q 无效，例如 192.0.2.0/24 或 2001:db8::/64", item)
		}
		prefix = prefix.Masked()
		bytes := prefix.Addr().AsSlice()
		for bit := prefix.Bits(); bit < len(bytes)*8; bit++ {
			bytes[bit/8] |= 1 << (7 - bit%8)
		}
		last, _ := netip.AddrFromSlice(bytes)
		return AddressRange{prefix.Addr(), last, prefix.String()}, nil
	}
	parse := func(s string) (netip.Addr, error) {
		addr, err := netip.ParseAddr(strings.TrimSpace(s))
		if err != nil || addr.Is4In6() {
			return netip.Addr{}, fmt.Errorf("地址 %q 无效，例如 192.0.2.1 或 2001:db8::1", s)
		}
		if z := addr.Zone(); z != "" {
			scope, err := strconv.ParseUint(z, 10, 32)
			if err != nil || scope == 0 || !addr.IsLinkLocalUnicast() {
				return netip.Addr{}, fmt.Errorf("作用域 %q 无效，链路本地地址需指定有效的接口索引", z)
			}
		}
		return addr, nil
	}
	left, right, pair := strings.Cut(item, "-")
	first, err := parse(left)
	if err != nil {
		return zero, err
	}
	if !pair {
		return AddressRange{first, first, first.String()}, nil
	}
	last, err := parse(right)
	if err != nil {
		return zero, err
	}
	if first.BitLen() != last.BitLen() || first.Zone() != last.Zone() || first.Compare(last) > 0 {
		return zero, fmt.Errorf("地址范围 %q 必须同族、同作用域且起点不大于终点", item)
	}
	return AddressRange{first, last, first.String() + "-" + last.String()}, nil
}

func ParseAddresses(input string) ([]AddressRange, error) {
	var ranges []AddressRange
	seen := make(map[string]bool)
	for _, part := range strings.Split(input, ",") {
		item, err := addressItem(strings.TrimSpace(part))
		if err != nil {
			return nil, err
		}
		if !seen[item.Text] {
			ranges = append(ranges, item)
			seen[item.Text] = true
		}
	}
	return ranges, nil
}

// SplitAddresses 将一端的条件按地址族分开。返回空串表示该族没有可配对的条件。
func SplitAddresses(input string) (v4, v6 string, err error) {
	if strings.TrimSpace(input) == Any {
		return Any, Any, nil
	}
	ranges, err := ParseAddresses(input)
	if err != nil {
		return "", "", err
	}
	var a, b []string
	for _, r := range ranges {
		if r.First.Is4() {
			a = append(a, r.Text)
		} else {
			b = append(b, r.Text)
		}
	}
	return strings.Join(a, ","), strings.Join(b, ","), nil
}
