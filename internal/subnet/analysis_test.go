package subnet

import (
	"strings"
	"testing"
)

func TestParseMaskAndCalcInputBoundaries(t *testing.T) {
	for input, want := range map[string]struct {
		mask   string
		prefix int
	}{
		"0": {"0.0.0.0", 0}, "/0": {"0.0.0.0", 0}, "32": {"255.255.255.255", 32},
		"/32": {"255.255.255.255", 32}, "255.255.255.192": {"255.255.255.192", 26},
		"255.255.254.0": {"255.255.254.0", 23},
	} {
		mask, prefix, err := ParseMaskInput(input)
		if err != nil || mask != want.mask || prefix != want.prefix {
			t.Errorf("ParseMaskInput(%q) = %q, %d, %v; want %q, %d", input, mask, prefix, err, want.mask, want.prefix)
		}
	}
	for _, bad := range []string{"", "-1", "33", "/33", "255.0.255.0", "abc"} {
		if _, _, err := ParseMaskInput(bad); err == nil {
			t.Errorf("ParseMaskInput(%q) accepted", bad)
		}
	}
	if ip, prefix, err := ParseCalcInput("10.0.0.5/255.255.255.0", 24); err != nil || ip != "10.0.0.5" || prefix != 24 {
		t.Errorf("calc ip/mask = %q %d %v", ip, prefix, err)
	}
	if ip, prefix, err := ParseCalcInput("10.0.0.5", 16); err != nil || ip != "10.0.0.5" || prefix != 16 {
		t.Errorf("calc default = %q %d %v", ip, prefix, err)
	}
	for _, bad := range []string{"", "10.0.0.256", "10.0.0.5/", "10.0.0.5/33", "10.0.0.5/255.0.255.0"} {
		if _, _, err := ParseCalcInput(bad, 24); err == nil {
			t.Errorf("ParseCalcInput(%q) accepted", bad)
		}
	}
	if _, err := ParseTarget("192.168.1.1"); err == nil {
		t.Error("ParseTarget without prefix accepted")
	}
	if info, err := ParseTarget("192.168.1.5/24"); err != nil || info.Network != "192.168.1.0" || info.Prefix != 24 {
		t.Errorf("ParseTarget cidr = %+v, %v", info, err)
	}
	if info, err := ParseTarget("192.168.1.5 255.255.255.0"); err != nil || info.Network != "192.168.1.0" || info.Prefix != 24 {
		t.Errorf("ParseTarget ip mask = %+v, %v", info, err)
	}
}

func TestComputePrefixBoundaryAndOverflow(t *testing.T) {
	cases := []struct {
		ip     string
		prefix int
		want   Info
	}{
		{"0.0.0.0", 0, Info{IP: "0.0.0.0", Prefix: 0, Mask: "0.0.0.0", Network: "0.0.0.0", Broadcast: "255.255.255.255",
			First: "0.0.0.1", Last: "255.255.255.254", Hosts: 4294967294, Total: 4294967296}},
		{"255.255.255.255", 32, Info{IP: "255.255.255.255", Prefix: 32, Mask: "255.255.255.255",
			Network: "255.255.255.255", Broadcast: "255.255.255.255", First: "255.255.255.255", Last: "255.255.255.255", Hosts: 1, Total: 1}},
		{"255.255.255.255", 31, Info{IP: "255.255.255.255", Prefix: 31, Mask: "255.255.255.254",
			Network: "255.255.255.254", Broadcast: "255.255.255.255", First: "255.255.255.254", Last: "255.255.255.255", Hosts: 2, Total: 2}},
		{"255.255.255.255", 24, Info{IP: "255.255.255.255", Prefix: 24, Mask: "255.255.255.0",
			Network: "255.255.255.0", Broadcast: "255.255.255.255", First: "255.255.255.1", Last: "255.255.255.254", Hosts: 254, Total: 256}},
	}
	for _, tc := range cases {
		got, err := ComputePrefix(tc.ip, tc.prefix)
		if err != nil {
			t.Fatalf("%s/%d: %v", tc.ip, tc.prefix, err)
		}
		if got != tc.want {
			t.Errorf("%s/%d = %+v, want %+v", tc.ip, tc.prefix, got, tc.want)
		}
	}
	for _, tc := range []struct {
		ip     string
		prefix int
	}{
		{"192.168.1.1", -1}, {"192.168.1.1", 33}, {"", 24}, {"192.168.1.256", 24},
	} {
		if _, err := ComputePrefix(tc.ip, tc.prefix); err == nil {
			t.Errorf("ComputePrefix(%q,%d) accepted", tc.ip, tc.prefix)
		}
	}
}

func TestCompareRelationsAdjacentOverlapContainAndMerge(t *testing.T) {
	a, _ := ComputePrefix("192.168.1.0", 25)
	b, _ := ComputePrefix("192.168.1.128", 25)
	if SameNetwork(a, b) {
		t.Error("adjacent halves reported same network")
	}
	rel := Compare(a, b)
	if !rel.Adjacent || !rel.CanMerge || rel.Overlap || rel.Same || rel.Merged.Network != "192.168.1.0" || rel.Merged.Prefix != 24 {
		t.Errorf("adjacent relation = %+v", rel)
	}
	merged, err := MergeAdjacent(a, b)
	if err != nil || merged.Network != "192.168.1.0" || merged.Prefix != 24 {
		t.Errorf("merged = %+v, %v", merged, err)
	}
	parent, _ := ComputePrefix("192.168.1.0", 24)
	child, _ := ComputePrefix("192.168.1.64", 26)
	rel = Compare(parent, child)
	if rel.Same || !rel.ContainsAB || rel.ContainsBA || !rel.Overlap || rel.OverlapStart != "192.168.1.64" || rel.OverlapEnd != "192.168.1.127" {
		t.Errorf("containment relation = %+v", rel)
	}
	// Partially overlapping prefixes where neither contains the other.
	p1, _ := ComputePrefix("10.0.0.0", 23) // 10.0.0.0-10.0.1.255
	p2, _ := ComputePrefix("10.0.1.0", 24) // contained actually
	if !Compare(p1, p2).ContainsAB {
		t.Error("10.0.0.0/23 should contain 10.0.1.0/24")
	}
	disjoint, _ := ComputePrefix("192.168.2.0", 25)
	if Compare(a, disjoint).Overlap || Compare(a, disjoint).Adjacent {
		t.Error("disjoint networks reported overlap/adjacent")
	}
	if _, err := MergeAdjacent(a, disjoint); err == nil || !strings.Contains(err.Error(), "不相邻") {
		t.Errorf("disjoint merge error = %v", err)
	}
	if _, err := MergeAdjacent(a, parent); err == nil || !strings.Contains(err.Error(), "前缀不同") {
		t.Errorf("different prefix merge error = %v", err)
	}
	if _, err := MergeAdjacent(a, a); err == nil || !strings.Contains(err.Error(), "相同") {
		t.Errorf("same merge error = %v", err)
	}
	// Different-prefix contiguous ranges are adjacent but cannot merge.
	oddA, _ := ComputePrefix("10.0.0.0", 24)
	oddB, _ := ComputePrefix("10.0.1.0", 25)
	if rel := Compare(oddA, oddB); !rel.Adjacent || rel.CanMerge || rel.Overlap {
		t.Errorf("different-prefix adjacency = %+v", rel)
	}
	top, _ := ComputePrefix("0.0.0.0", 0)
	half, _ := ComputePrefix("128.0.0.0", 1)
	if _, err := MergeAdjacent(top, half); err == nil || !strings.Contains(err.Error(), "前缀不同") {
		t.Errorf("top merge error = %v", err)
	}
	// Same /31 pair cannot merge past /0 but /31 to /30 works.
	h1, _ := ComputePrefix("10.0.0.0", 31)
	h2, _ := ComputePrefix("10.0.0.2", 31)
	if m, err := MergeAdjacent(h1, h2); err != nil || m.Prefix != 30 || m.Network != "10.0.0.0" {
		t.Errorf("merge /31 = %+v, %v", m, err)
	}
}

func TestSplitInfoBoundsAndChildren(t *testing.T) {
	base, _ := ComputePrefix("192.168.1.0", 24)
	parts, err := SplitInfo(base, 26, DefaultSplitLimit)
	if err != nil || len(parts) != 4 {
		t.Fatalf("split /24->/26 = %v, %v", parts, err)
	}
	want := []string{"192.168.1.0", "192.168.1.64", "192.168.1.128", "192.168.1.192"}
	for i, p := range parts {
		if p.Prefix != 26 || p.Network != want[i] || p.Hosts != 62 {
			t.Errorf("part %d = %+v, want network %s", i, p, want[i])
		}
	}
	if same, err := SplitInfo(base, 24, DefaultSplitLimit); err != nil || len(same) != 1 || same[0] != base {
		t.Errorf("same-prefix split = %+v, %v", same, err)
	}
	// /24 -> /32 is exactly the default limit of 256.
	if parts, err := SplitInfo(base, 32, DefaultSplitLimit); err != nil || len(parts) != 256 || parts[255].Network != "192.168.1.255" {
		t.Errorf("/24->/32 = len %d, %v", len(parts), err)
	}
	if _, err := SplitInfo(base, 32, 10); err == nil || !strings.Contains(err.Error(), "超过输出上限") {
		t.Errorf("split bound error = %v", err)
	}
	// Huge space is refused before allocating, not enumerated.
	zero, _ := ComputePrefix("0.0.0.0", 0)
	if _, err := SplitInfo(zero, 32, DefaultSplitLimit); err == nil || !strings.Contains(err.Error(), "4294967296") {
		t.Errorf("huge split error = %v", err)
	}
	if parts, err := SplitInfo(zero, 1, DefaultSplitLimit); err != nil || len(parts) != 2 || parts[1].Network != "128.0.0.0" {
		t.Errorf("/0->/1 = %+v, %v", parts, err)
	}
	for _, p := range []int{-1, 23, 33} {
		if _, err := SplitInfo(base, p, DefaultSplitLimit); err == nil {
			t.Errorf("invalid split prefix %d accepted", p)
		}
	}
}

func TestRangeToCIDRMinimalBoundedAndInvalid(t *testing.T) {
	got, err := RangeToCIDR("10.0.0.1", "10.0.0.6", 0)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"10.0.0.1/32", "10.0.0.2/31", "10.0.0.4/31", "10.0.0.6/32"}
	if len(got) != len(want) {
		t.Fatalf("range = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("range[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	if got, err := RangeToCIDR("192.168.1.0", "192.168.1.255", 0); err != nil || len(got) != 1 || got[0] != "192.168.1.0/24" {
		t.Errorf("full /24 range = %v, %v", got, err)
	}
	if got, err := RangeToCIDR("0.0.0.0", "255.255.255.255", 0); err != nil || len(got) != 1 || got[0] != "0.0.0.0/0" {
		t.Errorf("full IPv4 range = %v, %v", got, err)
	}
	if got, err := RangeToCIDR("255.255.255.255", "255.255.255.255", 0); err != nil || len(got) != 1 || got[0] != "255.255.255.255/32" {
		t.Errorf("single max address = %v, %v", got, err)
	}
	for _, tc := range []struct{ s, e string }{
		{"", "10.0.0.1"}, {"10.0.0.1", "bad"}, {"10.0.0.2", "10.0.0.1"},
	} {
		if _, err := RangeToCIDR(tc.s, tc.e, 0); err == nil {
			t.Errorf("bad range %q..%q accepted", tc.s, tc.e)
		}
	}
	// 0.0.0.1..255.255.255.254 needs many blocks; a small cap refuses it.
	if _, err := RangeToCIDR("0.0.0.1", "255.255.255.254", 4); err == nil || !strings.Contains(err.Error(), "输出上限") {
		t.Errorf("bounded range error = %v", err)
	}
}

func TestClassifyIPAndPrefixNotes(t *testing.T) {
	info, _ := ComputePrefix("192.168.1.10", 24)
	cases := []struct {
		ip     string
		role   string
		inside bool
	}{
		{"192.168.1.0", RoleNetwork, true},
		{"192.168.1.255", RoleBroadcast, true},
		{"192.168.1.10", RoleHost, true},
		{"192.168.2.1", RoleOutside, false},
	}
	for _, tc := range cases {
		role, inside, err := ClassifyIP(info, tc.ip)
		if err != nil || role != tc.role || inside != tc.inside {
			t.Errorf("classify %s = %q %v %v", tc.ip, role, inside, err)
		}
	}
	p31, _ := ComputePrefix("192.168.1.10", 31)
	if role, inside, err := ClassifyIP(p31, "192.168.1.11"); err != nil || !inside || role != RoleHost {
		t.Errorf("/31 endpoint = %q %v %v", role, inside, err)
	}
	p32, _ := ComputePrefix("192.168.1.10", 32)
	if role, inside, err := ClassifyIP(p32, "192.168.1.10"); err != nil || !inside || role != RoleHost {
		t.Errorf("/32 host = %q %v %v", role, inside, err)
	}
	if _, _, err := ClassifyIP(info, "bad"); err == nil {
		t.Error("bad classify address accepted")
	}
	if !strings.Contains(PrefixNote(31), "/31") || !strings.Contains(PrefixNote(32), "/32") || !strings.Contains(PrefixNote(0), "/0") {
		t.Error("special prefix notes missing")
	}
	if PrefixNote(24) != "" {
		t.Errorf("normal prefix note = %q", PrefixNote(24))
	}
	if got := FormatIPv4(0xffffffff); got != "255.255.255.255" {
		t.Errorf("FormatIPv4 = %q", got)
	}
}
