package ipv6

import (
	"errors"
	"strings"
	"testing"
)

func TestOriginFromWindows(t *testing.T) {
	cases := []struct {
		prefix, suffix uint32
		want           Origin
	}{
		{1, 1, OriginManual},
		{4, 4, OriginRouterAdvertisement},
		{4, 5, OriginRouterAdvertisement},
		{2, 4, OriginWellKnown}, // fe80:: link-local
		{2, 2, OriginWellKnown},
		{3, 3, OriginDhcp},
		{1, 3, OriginDhcp},
		{1, 4, OriginLinkLayer},
		{1, 5, OriginRandom},
		{9, 9, OriginUnknown},
		{0, 0, OriginUnknown},
	}
	for _, c := range cases {
		if got := OriginFromWindows(c.prefix, c.suffix); got != c.want {
			t.Errorf("OriginFromWindows(%d, %d) = %s, want %s", c.prefix, c.suffix, got, c.want)
		}
	}
	// Only a manual prefix with a manual suffix is manual; everything else
	// stays protected from removal.
	for _, c := range [][2]uint32{{4, 1}, {1, 4}, {2, 1}, {3, 1}, {1, 5}, {0, 1}} {
		if OriginFromWindows(c[0], c[1]) == OriginManual {
			t.Errorf("OriginFromWindows(%d, %d) 不应判为手动地址", c[0], c[1])
		}
	}
}

func TestScopeOf(t *testing.T) {
	cases := map[string]Scope{
		"::":                                     ScopeUnspecified,
		"::1":                                    ScopeLoopback,
		"fe80::1":                                ScopeLinkLocal,
		"FE80::abcd":                             ScopeLinkLocal,
		"febf::1":                                ScopeLinkLocal,
		"fec0::1":                                ScopeSiteLocal,
		"fc00::1":                                ScopeUniqueLocal,
		"fd12:3456::1":                           ScopeUniqueLocal,
		"2001:db8::1":                            ScopeGlobal,
		"2400:3200::1":                           ScopeGlobal,
		"ff02::1":                                ScopeMulticast,
		"100::1":                                 ScopeOther,
		"192.168.1.1":                            ScopeUnknown,
		"::ffff:192.168.1.1":                     ScopeUnknown,
		"not-an-address":                         ScopeUnknown,
		"":                                       ScopeUnknown,
		"fe80::1%12":                             ScopeUnknown,
		"2001:0db8:0000::0001":                   ScopeGlobal,
		"2001:db8:0:0:0:0:0:1":                   ScopeGlobal,
		"2001:db8:0000:0000:0000:0000:0000:0001": ScopeGlobal,
	}
	for in, want := range cases {
		if got := ScopeOf(in); got != want {
			t.Errorf("ScopeOf(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestNewManualAddress(t *testing.T) {
	addr, err := NewManualAddress(" 2001:0DB8:0000:0000:0000:0000:0000:0005 ", 64)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if addr.IP != "2001:db8::5" || addr.Prefix != 64 || addr.Origin != OriginManual {
		t.Fatalf("canonical address = %+v", addr)
	}
	if addr.String() != "2001:db8::5/64" || addr.Key() != "2001:db8::5/64" || !addr.Manual() || addr.Scope() != ScopeGlobal {
		t.Fatalf("address helpers disagree: %+v", addr)
	}
	if _, err := NewManualAddress("fd00::1", 128); err != nil {
		t.Errorf("ULA /128 should be accepted: %v", err)
	}
	bad := []struct {
		ip     string
		prefix int
		want   string
	}{
		{"", 64, "不能为空"},
		{"192.168.1.10", 64, "IPv4"},
		{"::ffff:192.168.1.10", 64, "IPv4"},
		{"fe80::1%12", 64, "作用域"},
		{"fe80::1", 64, "链路本地"},
		{"::1", 64, "仅支持"},
		{"::", 64, "仅支持"},
		{"ff02::1", 64, "仅支持"},
		{"fec0::1", 64, "仅支持"},
		{"2001:db8::1", 0, "前缀长度"},
		{"2001:db8::1", 129, "前缀长度"},
		{"2001:db8::1", -1, "前缀长度"},
		{"2001:db8:::1", 64, "不是有效的 IPv6 地址"},
		{"2001:db8::1/64", 64, "不是有效的 IPv6 地址"},
	}
	for _, c := range bad {
		if _, err := NewManualAddress(c.ip, c.prefix); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("NewManualAddress(%q, %d) error = %v, want containing %q", c.ip, c.prefix, err, c.want)
		}
	}
}

func TestValidateDNSServers(t *testing.T) {
	got, err := ValidateDNSServers([]string{" 2001:0DB8::53 ", "", "2001:db8::53", "fd00::53", "::1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"2001:db8::53", "fd00::53", "::1"}
	if len(got) != len(want) {
		t.Fatalf("servers = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("servers = %v, want %v", got, want)
		}
	}
	bad := []struct {
		in   []string
		want string
	}{
		{nil, "至少需要一个"},
		{[]string{"", "  "}, "至少需要一个"},
		{[]string{"8.8.8.8"}, "仅支持原生 IPv6"},
		{[]string{"2001:db8::53", "8.8.8.8"}, "第 2 个"},
		{[]string{"fe80::53"}, "链路本地"},
		{[]string{"ff02::1"}, "组播"},
		{[]string{"::"}, "未指定"},
		{[]string{"2001:db8::53%3"}, "作用域"},
	}
	for _, c := range bad {
		if _, err := ValidateDNSServers(c.in); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("ValidateDNSServers(%v) error = %v, want containing %q", c.in, err, c.want)
		}
	}
	split := SplitDNSServers("2001:db8::53, fd00::53；2001:db8::54\n2001:db8::55;2001:db8::56\t2001:db8::57")
	if len(split) != 6 || split[0] != "2001:db8::53" || split[5] != "2001:db8::57" {
		t.Errorf("SplitDNSServers = %v", split)
	}
}

func TestTargetValidateAndIdentity(t *testing.T) {
	good := Target{GUID: "{0A1B2C3D-0000-0000-0000-000000000001}", Index: 12, Name: "以太网"}
	if err := good.Validate(); err != nil {
		t.Fatalf("valid target rejected: %v", err)
	}
	if NormalizeGUID(good.GUID) != "0A1B2C3D-0000-0000-0000-000000000001" {
		t.Errorf("NormalizeGUID = %q", NormalizeGUID(good.GUID))
	}
	if NormalizeGUID("  {abc} ") != "ABC" {
		t.Errorf("NormalizeGUID = %q", NormalizeGUID("  {abc} "))
	}
	bad := []Target{
		{GUID: "", Index: 12, Name: "以太网"},
		{GUID: "0A1B", Index: 0, Name: "以太网"},
		{GUID: "0A1B", Index: 12, Name: ""},
		{GUID: "0A1B/../x", Index: 12, Name: "以太网"},
	}
	for _, tg := range bad {
		if err := tg.Validate(); err == nil {
			t.Errorf("invalid target accepted: %+v", tg)
		}
	}

	live := State{Target: good, Up: true}
	if why := CheckIdentity(good, live); why != "" {
		t.Errorf("same identity reported: %s", why)
	}
	renamed := live
	renamed.Name = "以太网 2"
	if why := CheckIdentity(good, renamed); !strings.Contains(why, "重命名") || !strings.Contains(why, "以太网 2") {
		t.Errorf("rename not reported: %q", why)
	}
	reindexed := live
	reindexed.Index = 13
	if why := CheckIdentity(good, reindexed); !strings.Contains(why, "索引") {
		t.Errorf("index change not reported: %q", why)
	}
	otherGUID := live
	otherGUID.GUID = "0A1B2C3D-0000-0000-0000-000000000002"
	if why := CheckIdentity(good, otherGUID); !strings.Contains(why, "GUID 不一致") {
		t.Errorf("GUID change not reported: %q", why)
	}
	mystery := State{Target: Target{GUID: good.GUID}}
	if why := CheckIdentity(good, mystery); !strings.Contains(why, "字段不完整") {
		t.Errorf("unknown fields not reported: %q", why)
	}
	givenBraces := live
	givenBraces.GUID = "0a1b2c3d-0000-0000-0000-000000000001"
	if why := CheckIdentity(good, givenBraces); why != "" {
		t.Errorf("GUID spelling should match: %q", why)
	}
}

func TestSameConfig(t *testing.T) {
	base := State{
		Target:    Target{GUID: "A", Index: 3, Name: "以太网"},
		Up:        true,
		Addresses: []Address{{IP: "2001:db8::5", Prefix: 64, Origin: OriginManual}, {IP: "fe80::1", Prefix: 64, Origin: OriginLinkLayer}},
		DNS:       DNSState{Mode: DNSManual, Servers: []string{"2001:db8::53", "fd00::53"}},
	}
	if !SameConfig(base, CloneState(base)) {
		t.Fatal("clone must have the same config")
	}
	reordered := CloneState(base)
	reordered.Addresses = []Address{base.Addresses[1], base.Addresses[0]}
	if !SameConfig(base, reordered) {
		t.Error("address order must not matter")
	}
	prefixChanged := CloneState(base)
	prefixChanged.Addresses[0].Prefix = 56
	if SameConfig(base, prefixChanged) {
		t.Error("prefix change must be detected")
	}
	originChanged := CloneState(base)
	originChanged.Addresses[0].Origin = OriginRandom
	if SameConfig(base, originChanged) {
		t.Error("origin change must be detected")
	}
	dnsOrder := CloneState(base)
	dnsOrder.DNS.Servers = []string{"fd00::53", "2001:db8::53"}
	if SameConfig(base, dnsOrder) {
		t.Error("DNS server order change must be detected")
	}
	modeChanged := CloneState(base)
	modeChanged.DNS.Mode = DNSUnknown
	if SameConfig(base, modeChanged) {
		t.Error("DNS mode change must be detected")
	}
	linkDown := CloneState(base)
	linkDown.Up = false
	if SameConfig(base, linkDown) {
		t.Error("link state change must be detected")
	}
}

func TestProtectedAddresses(t *testing.T) {
	st := State{Addresses: []Address{
		{IP: "2001:db8::5", Prefix: 64, Origin: OriginManual},
		{IP: "fe80::1", Prefix: 64, Origin: OriginLinkLayer},
		{IP: "2001:db8::9", Prefix: 64, Origin: OriginRouterAdvertisement},
		{IP: "2001:db8::a", Prefix: 64, Origin: OriginUnknown},
	}}
	got := ProtectedAddresses(st)
	if len(got) != 3 {
		t.Fatalf("protected = %v", got)
	}
	for _, a := range got {
		if a.Origin == OriginManual {
			t.Errorf("manual address listed as protected: %+v", a)
		}
	}
}

func TestErrorsAreDistinct(t *testing.T) {
	if errors.Is(ErrNotApplied, ErrAccessDenied) || errors.Is(ErrAccessDenied, ErrNotApplied) {
		t.Fatal("sentinels must stay distinct")
	}
}
