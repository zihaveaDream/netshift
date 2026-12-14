// Package ipv6 holds the pure logic of NetShift's IPv6 page: what one local
// interface's IPv6 state is, how a manual address or DNS change is
// validated and planned, what the read-back must show, and how a failed
// change is undone from the restore record. Nothing here starts a process or
// calls a system API: internal/netcfg owns the Windows reads and writes and
// every test injects a fake at that boundary.
package ipv6

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
)

// Known refusal errors. ErrNotApplied marks a failure that happened before
// the step changed anything on the machine (validation, identity refuse,
// missing elevation), so no rollback is needed for that step.
// ErrAccessDenied marks the system refusing the write for lack of rights;
// the app reports it and never tries to bypass it.
var (
	ErrNotApplied   = errors.New("未写入")
	ErrAccessDenied = errors.New("权限不足")
)

// Origin is where Windows says an address came from. The zero value is
// unknown: a reading that could not tell is never taken for manual, so an
// unknown address is neither removed nor reported as user configured.
type Origin int

const (
	OriginUnknown Origin = iota
	OriginManual
	OriginWellKnown
	OriginDhcp
	OriginRouterAdvertisement
	OriginLinkLayer
	OriginRandom
)

// String names the origin for the UI.
func (o Origin) String() string {
	switch o {
	case OriginManual:
		return "手动"
	case OriginWellKnown:
		return "系统保留前缀"
	case OriginDhcp:
		return "DHCPv6"
	case OriginRouterAdvertisement:
		return "路由器通告"
	case OriginLinkLayer:
		return "链路层地址自动"
	case OriginRandom:
		return "随机（隐私）"
	}
	return "未知"
}

// OriginFromWindows maps the Windows prefix and suffix origin codes of one
// address row to an Origin. The codes are the documented IP_PREFIX_ORIGIN
// (0 Other, 1 Manual, 2 WellKnown, 3 Dhcp, 4 RouterAdvertisement) and
// IP_SUFFIX_ORIGIN (0 Other, 1 Manual, 2 WellKnown, 3 Dhcp, 4
// LinkLayerAddress, 5 Random) values. Only a manual prefix with a manual
// suffix counts as a manual address; anything else is automatic (and kept).
func OriginFromWindows(prefixOrigin, suffixOrigin uint32) Origin {
	switch {
	case prefixOrigin == 1 && suffixOrigin == 1:
		return OriginManual
	case prefixOrigin == 4:
		return OriginRouterAdvertisement
	case prefixOrigin == 3 || suffixOrigin == 3:
		return OriginDhcp
	case prefixOrigin == 2:
		return OriginWellKnown
	case suffixOrigin == 4:
		return OriginLinkLayer
	case suffixOrigin == 5:
		return OriginRandom
	}
	return OriginUnknown
}

// Scope is the reach of an IPv6 address, as displayed beside it.
type Scope int

const (
	ScopeUnknown Scope = iota
	ScopeUnspecified
	ScopeLoopback
	ScopeLinkLocal
	ScopeUniqueLocal
	ScopeGlobal
	ScopeMulticast
	ScopeSiteLocal
	ScopeOther
)

// String names the scope for the UI.
func (s Scope) String() string {
	switch s {
	case ScopeUnspecified:
		return "未指定"
	case ScopeLoopback:
		return "环回"
	case ScopeLinkLocal:
		return "链路本地"
	case ScopeUniqueLocal:
		return "唯一本地（ULA）"
	case ScopeGlobal:
		return "全局单播"
	case ScopeMulticast:
		return "组播"
	case ScopeSiteLocal:
		return "站点本地（已弃用）"
	case ScopeOther:
		return "其他"
	}
	return "未知"
}

// ScopeOf classifies an IPv6 address. An address that does not parse as a
// native IPv6 unicast/multicast address is ScopeUnknown.
func ScopeOf(text string) Scope {
	a, err := parseIPv6(text)
	if err != nil {
		return ScopeUnknown
	}
	b := a.As16()
	switch {
	case a.IsUnspecified():
		return ScopeUnspecified
	case a.IsLoopback():
		return ScopeLoopback
	case a.IsMulticast():
		return ScopeMulticast
	case b[0] == 0xfe && b[1]&0xc0 == 0x80:
		return ScopeLinkLocal // fe80::/10
	case b[0] == 0xfe && b[1]&0xc0 == 0xc0:
		return ScopeSiteLocal // fec0::/10, deprecated
	case b[0]&0xfe == 0xfc:
		return ScopeUniqueLocal // fc00::/7
	case b[0]&0xe0 == 0x20:
		return ScopeGlobal // 2000::/3
	}
	return ScopeOther
}

// parseIPv6 parses one native IPv6 address without a zone: IPv4 and
// IPv4-mapped addresses belong to the IPv4 pages and are refused here.
func parseIPv6(text string) (netip.Addr, error) {
	s := strings.TrimSpace(text)
	if s == "" {
		return netip.Addr{}, errors.New("IPv6 地址不能为空")
	}
	if strings.Contains(s, "%") {
		return netip.Addr{}, fmt.Errorf("不支持带作用域 ID 的地址：%s", s)
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Addr{}, fmt.Errorf("不是有效的 IPv6 地址：%s", s)
	}
	if a.Is4() || a.Is4In6() {
		return netip.Addr{}, fmt.Errorf("仅支持原生 IPv6 地址（IPv4 由主界面管理）：%s", s)
	}
	if a.Zone() != "" {
		return netip.Addr{}, fmt.Errorf("不支持带作用域 ID 的地址：%s", s)
	}
	return a, nil
}

// CanonicalIP returns the canonical text form of one native IPv6 address.
func CanonicalIP(text string) (string, error) {
	a, err := parseIPv6(text)
	if err != nil {
		return "", err
	}
	return a.String(), nil
}

// Address is one IPv6 address on the selected interface with its on-link
// prefix length and where it came from.
type Address struct {
	IP     string `json:"ip"`
	Prefix int    `json:"prefix"`
	Origin Origin `json:"origin"`
}

// String renders the address as "ip/prefix".
func (a Address) String() string {
	return fmt.Sprintf("%s/%d", a.IP, a.Prefix)
}

// Key names the address by IP and prefix, for the UI's selected-removal set.
func (a Address) Key() string {
	ip := a.IP
	if c, err := CanonicalIP(a.IP); err == nil {
		ip = c
	}
	return fmt.Sprintf("%s/%d", ip, a.Prefix)
}

// Scope is the address's scope.
func (a Address) Scope() Scope { return ScopeOf(a.IP) }

// Manual reports whether the address was set by hand, the only kind the
// IPv6 page ever changes.
func (a Address) Manual() bool { return a.Origin == OriginManual }

// NewManualAddress validates a manual IPv6 address and its prefix length:
// a native global unicast or unique-local (ULA) address, prefix 1..128.
func NewManualAddress(ip string, prefix int) (Address, error) {
	a, err := parseIPv6(ip)
	if err != nil {
		return Address{}, err
	}
	if prefix < 1 || prefix > 128 {
		return Address{}, fmt.Errorf("前缀长度应在 1..128 之间：%d", prefix)
	}
	switch ScopeOf(a.String()) {
	case ScopeGlobal, ScopeUniqueLocal:
	default:
		return Address{}, fmt.Errorf("仅支持全局单播或唯一本地（ULA）地址，%s 属于%s", a.String(), ScopeOf(a.String()).String())
	}
	return Address{IP: a.String(), Prefix: prefix, Origin: OriginManual}, nil
}

// NormalizeManualAddress re-validates a manual address and returns its
// canonical form.
func NormalizeManualAddress(a Address) (Address, error) {
	return NewManualAddress(a.IP, a.Prefix)
}

// DNSMode is an interface's IPv6 DNS source (Auto, Manual or Unknown) or,
// in a request only, Keep. Keep is the zero value so a request that names
// no DNS change leaves the DNS source alone.
type DNSMode int

const (
	DNSKeep DNSMode = iota
	DNSUnknown
	DNSAuto
	DNSManual
)

// String names the mode for the UI.
func (m DNSMode) String() string {
	switch m {
	case DNSKeep:
		return "保持不变"
	case DNSAuto:
		return "自动"
	case DNSManual:
		return "手动"
	}
	return "未知"
}

// DNSState is what one reading says about the interface's IPv6 DNS: its
// source and the IPv6 servers in effect. Mode is never DNSKeep; an unknown
// source is DNSUnknown, which blocks any DNS change and any attempt to
// display the source as known.
type DNSState struct {
	Mode    DNSMode  `json:"mode"`
	Servers []string `json:"servers,omitempty"`
}

// Known reports whether the DNS source was read.
func (d DNSState) Known() bool { return d.Mode == DNSAuto || d.Mode == DNSManual }

// StateLabel names a reading's DNS source; anything that is not a read
// automatic or manual source is unknown (a reading never carries Keep).
func (d DNSState) StateLabel() string {
	if d.Known() {
		return d.Mode.String()
	}
	return "未知"
}

// Target identifies the selected interface: its GUID, its IPv6 interface
// index and its connection name at the moment it was read. A blank or
// malformed field is unknown and blocks planning.
type Target struct {
	GUID  string `json:"guid"`
	Index int    `json:"index"`
	Name  string `json:"name"`
}

// NormalizeGUID trims a GUID, drops braces and upper-cases it, so the same
// adapter matches whether Windows or a file spelled it with braces or not.
func NormalizeGUID(s string) string {
	return strings.ToUpper(strings.Trim(strings.TrimSpace(s), "{}"))
}

// Validate reports why the target's identity fields cannot be trusted.
func (t Target) Validate() error {
	g := NormalizeGUID(t.GUID)
	if g == "" {
		return errors.New("接口身份缺少 GUID（字段未知）")
	}
	for _, r := range g {
		switch {
		case r >= '0' && r <= '9', r >= 'A' && r <= 'Z', r == '-':
		default:
			return fmt.Errorf("接口 GUID 含有不支持的字符：%q", t.GUID)
		}
	}
	if strings.TrimSpace(t.Name) == "" {
		return errors.New("接口名称未知")
	}
	if t.Index <= 0 {
		return errors.New("接口 IPv6 索引未知")
	}
	return nil
}

// State is what is known about one interface's IPv6 configuration.
type State struct {
	Target
	Up        bool      `json:"up"`
	Addresses []Address `json:"addresses"`
	Gateways  []string  `json:"gateways,omitempty"`
	DNS       DNSState  `json:"dns"`
}

// CloneState deep-copies a State.
func CloneState(s State) State {
	out := s
	out.Addresses = append([]Address(nil), s.Addresses...)
	out.Gateways = append([]string(nil), s.Gateways...)
	out.DNS.Servers = append([]string(nil), s.DNS.Servers...)
	return out
}

// CheckIdentity reports why live is not the interface the frozen target
// names: another GUID, a renamed interface or a changed IPv6 index. An empty
// string means the identity still matches.
func CheckIdentity(want Target, live State) string {
	if err := want.Validate(); err != nil {
		return "冻结的接口身份字段不完整：" + err.Error()
	}
	if err := live.Target.Validate(); err != nil {
		return "当前读取的接口身份字段不完整：" + err.Error()
	}
	if NormalizeGUID(want.GUID) != NormalizeGUID(live.GUID) {
		return fmt.Sprintf("网卡 GUID 不一致（预览时为 %s，当前为 %s）", want.GUID, live.GUID)
	}
	if want.Name != live.Name {
		return fmt.Sprintf("网卡名称已变化（预览时为「%s」，当前为「%s」，可能已重命名）", want.Name, live.Name)
	}
	if want.Index != live.Index {
		return fmt.Sprintf("网卡 IPv6 接口索引已变化（预览时为 %d，当前为 %d）", want.Index, live.Index)
	}
	return ""
}

// SameConfig reports whether two readings hold the same addresses (as a
// set, order apart), the same DNS source with the same servers in order, and
// the same link state. It detects an external change between preview and
// confirmation.
func SameConfig(a, b State) bool {
	if a.Up != b.Up {
		return false
	}
	if a.DNS.Mode != b.DNS.Mode {
		return false
	}
	if !sameServersOrder(a.DNS.Servers, b.DNS.Servers) {
		return false
	}
	return len(addressSetDiff(a.Addresses, b.Addresses)) == 0
}

// canonicalServers canonicalizes a server list; false when an entry is not
// a native IPv6 address.
func canonicalServers(list []string) ([]string, bool) {
	out := make([]string, 0, len(list))
	for _, s := range list {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		a, err := parseIPv6(s)
		if err != nil {
			return nil, false
		}
		out = append(out, a.String())
	}
	return out, true
}

// sameServersOrder reports whether two server lists hold the same canonical
// addresses in the same order.
func sameServersOrder(a, b []string) bool {
	ca, oka := canonicalServers(a)
	cb, okb := canonicalServers(b)
	if !oka || !okb || len(ca) != len(cb) {
		return false
	}
	for i := range ca {
		if ca[i] != cb[i] {
			return false
		}
	}
	return true
}

// ValidateDNSServers validates manual IPv6 DNS servers, canonicalizes them
// and drops duplicates while keeping the first occurrence's order. At least
// one server is required; unspecified, multicast and link-local addresses
// are refused (a link-local one would need a zone ID, which this page does
// not manage).
func ValidateDNSServers(servers []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	n := 0
	for _, raw := range servers {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		n++
		a, err := parseIPv6(raw)
		if err != nil {
			return nil, fmt.Errorf("第 %d 个 DNS 服务器：%w", n, err)
		}
		if a.IsUnspecified() || a.IsMulticast() {
			return nil, fmt.Errorf("第 %d 个 DNS 服务器不能是未指定或组播地址：%s", n, a.String())
		}
		if ScopeOf(a.String()) == ScopeLinkLocal {
			return nil, fmt.Errorf("第 %d 个 DNS 服务器不能是链路本地地址（需要作用域 ID，本程序不支持）：%s", n, a.String())
		}
		if !seen[a.String()] {
			seen[a.String()] = true
			out = append(out, a.String())
		}
	}
	if len(out) == 0 {
		return nil, errors.New("手动 DNS 至少需要一个 IPv6 地址")
	}
	return out, nil
}

// SplitDNSServers splits a user-typed DNS list on spaces, commas, Chinese
// commas, semicolons and newlines.
func SplitDNSServers(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool {
		switch r {
		case ' ', '\t', '\r', '\n', ',', '，', ';', '；':
			return true
		}
		return false
	})
}

// ProtectedAddresses lists the addresses the IPv6 page never removes:
// link-local addresses, router-advertised, DHCPv6, link-layer and random
// automatic addresses, and any address whose origin could not be read.
func ProtectedAddresses(state State) []Address {
	var out []Address
	for _, a := range state.Addresses {
		if !a.Manual() {
			out = append(out, a)
		}
	}
	return out
}
