package routing

import (
	"strings"
	"testing"
	"unicode/utf8"

	"netshift/internal/netcfg"
)

func TestCandidatesStartWithOwnNetworks(t *testing.T) {
	got := Candidates("192.168.1.10")
	if len(got) != 5 {
		t.Fatalf("got %d candidates: %+v", len(got), got)
	}
	want := []struct{ net, mask string }{
		{"192.168.0.0", "255.255.0.0"},
		{"192.168.1.0", "255.255.255.0"},
		{"192.0.0.0", "255.0.0.0"},
		{"172.16.0.0", "255.240.0.0"},
		{"10.0.0.0", "255.0.0.0"},
	}
	for i, w := range want {
		if i >= len(got) {
			break
		}
		if got[i].Net != w.net || got[i].Mask != w.mask {
			t.Errorf("candidate %d = %s/%s, want %s/%s", i, got[i].Net, got[i].Mask, w.net, w.mask)
		}
	}
	// The duplicate of 192.168.0.0/16 appears once.
	count := 0
	for _, c := range got {
		if c.Net == "192.168.0.0" && c.Mask == "255.255.0.0" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("192.168.0.0/16 listed %d times", count)
	}
}

func TestIsDirect(t *testing.T) {
	if !IsDirect("192.168.1.10", "255.255.255.0", "192.168.1.0", "255.255.255.0") {
		t.Error("own network should be direct")
	}
	if IsDirect("192.168.1.10", "255.255.255.0", "10.0.0.0", "255.0.0.0") {
		t.Error("another network should not be direct")
	}
	if IsDirect("192.168.1.10", "255.255.255.0", "192.168.1.0", "255.255.0.0") {
		t.Error("a different mask should not be direct")
	}
}

func TestCommands(t *testing.T) {
	p := Plan{Adapter: "以太网", IfIndex: 12, Net: "10.0.0.0", Mask: "255.0.0.0", Gateway: "192.168.1.1"}
	got, err := p.Commands()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %v", got)
	}
	if got[0] != `route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1` {
		t.Errorf("delete = %s", got[0])
	}
	if got[1] != `route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12` {
		t.Errorf("add = %s", got[1])
	}
}

func TestCommandsPersist(t *testing.T) {
	p := Plan{Adapter: "以太网", IfIndex: 12, Net: "10.0.0.0", Mask: "255.0.0.0", Gateway: "192.168.1.1", Persist: true}
	got, err := p.Commands()
	if err != nil {
		t.Fatal(err)
	}
	if got[1] != `route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12 -p` {
		t.Errorf("persistent add = %s", got[1])
	}
}

func TestCommandsDirect(t *testing.T) {
	p := Plan{Adapter: "以太网", IfIndex: 12, Net: "192.168.1.0", Mask: "255.255.255.0",
		Gateway: "192.168.1.1", Direct: true}
	got, err := p.Commands()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !strings.HasPrefix(got[0], "route delete") {
		t.Errorf("direct plan should only delete the default route: %v", got)
	}
}

func TestCommandsKeepDefault(t *testing.T) {
	p := Plan{Adapter: "以太网", Net: "10.0.0.0", Mask: "255.0.0.0", Gateway: "192.168.1.1", KeepDefault: true}
	got, err := p.Commands()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !strings.HasPrefix(got[0], "route add") {
		t.Errorf("keeping the default route should only add: %v", got)
	}
}

func TestPlanValidation(t *testing.T) {
	bad := []Plan{
		{Adapter: "以太网", Net: "", Mask: "255.0.0.0", Gateway: "1.1.1.1"},
		{Adapter: "以太网", Net: "10.0.0.0", Mask: "255.0.255.0", Gateway: "1.1.1.1"},
		{Adapter: "以太网", Net: "10.0.0.0", Mask: "255.0.0.0", Gateway: ""},
		{Adapter: `a"b`, Net: "10.0.0.0", Mask: "255.0.0.0", Gateway: "1.1.1.1"},
	}
	for i, p := range bad {
		if err := p.Validate(); err == nil {
			t.Errorf("plan %d should be invalid: %+v", i, p)
		}
	}
	good := Plan{Adapter: "以太网", Net: "10.0.0.0", Mask: "255.0.0.0", Gateway: "1.1.1.1"}
	if err := good.Validate(); err != nil {
		t.Errorf("valid plan rejected: %v", err)
	}
}

func TestRouteExists(t *testing.T) {
	table := `
          0.0.0.0          0.0.0.0      192.168.1.1     192.168.1.10     25
       10.0.0.0        255.0.0.0      192.168.1.1     192.168.1.10     26
`
	if !RouteExists(table, "10.0.0.0", "192.168.1.1") {
		t.Error("route not found")
	}
	if RouteExists(table, "10.0.0.0", "10.9.9.9") {
		t.Error("route found through the wrong gateway")
	}
}

func TestGatewayFor(t *testing.T) {
	if got := GatewayFor([]string{"192.168.1.1"}, "10.0.0.1", "10.0.0.0"); got != "192.168.1.1" {
		t.Errorf("adapter gateway should win: %s", got)
	}
	if got := GatewayFor(nil, "10.0.0.1", "10.0.0.0"); got != "10.0.0.1" {
		t.Errorf("saved gateway should be used: %s", got)
	}
	if got := GatewayFor(nil, "", "10.7.0.0"); got != "10.7.0.1" {
		t.Errorf("fallback should be the network's .1: %s", got)
	}
}

func TestParseInterfaceIndexSafeOnShortLines(t *testing.T) {
	sample := "Idx     Met\n---\n  12    25    1500  connected     以太网\n  15    50    1500  connected     WLAN 2\n"
	if idx := parseInterfaceIndex(sample, "以太网"); idx != 12 {
		t.Errorf("以太网 idx = %d, want 12", idx)
	}
	if idx := parseInterfaceIndex(sample, "WLAN 2"); idx != 15 {
		t.Errorf("WLAN 2 idx = %d, want 15", idx)
	}
}

func TestParseTableAndDeleteCommand(t *testing.T) {
	sample := `
活动路由:
网络目标        网络掩码          网关       接口   跃点数
          0.0.0.0          0.0.0.0      192.168.1.1     192.168.1.10     25
       10.0.0.0        255.0.0.0      192.168.1.1     192.168.1.10     26
    192.168.1.0    255.255.255.0            在链路上     192.168.1.10    281
永久路由:
  网络地址          网络掩码  网关地址  跃点数
     172.16.0.0      255.240.0.0      192.168.1.1       1
`
	entries := ParseTable(sample)
	if len(entries) != 4 {
		t.Fatalf("parsed %d routes, want 4: %+v", len(entries), entries)
	}
	if entries[1].Dest != "10.0.0.0" || entries[1].Persistent {
		t.Errorf("active route 1 = %+v", entries[1])
	}
	if !entries[3].Persistent || entries[3].Dest != "172.16.0.0" || entries[3].Gateway != "192.168.1.1" {
		t.Errorf("persistent route = %+v", entries[3])
	}
	cmd, err := DeleteCommand(entries[3])
	if err != nil || cmd != "route delete 172.16.0.0 mask 255.240.0.0 192.168.1.1 -p" {
		t.Errorf("DeleteCommand(persistent) = %q, %v", cmd, err)
	}
	cmd2, err := DeleteCommand(entries[2])
	if err != nil || cmd2 != "route delete 192.168.1.0 mask 255.255.255.0" {
		t.Errorf("DeleteCommand(on-link) = %q, %v", cmd2, err)
	}
}

// TestParseTableAfterConsoleDecode feeds ParseTable what `route print -4` prints
// on a Chinese Windows: GBK bytes decoded through netcfg.DecodeConsole. The
// on-link gateway must come out as 在链路上 instead of U+FFFD garbage.
func TestParseTableAfterConsoleDecode(t *testing.T) {
	var gbk []byte
	add := func(s string) { gbk = append(gbk, []byte(s)...) }
	// 活动路由:
	gbk = append(gbk, 0xBB, 0xEE, 0xB6, 0xAF, 0xC2, 0xB7, 0xD3, 0xC9)
	add(":\r\n")
	add("          0.0.0.0          0.0.0.0      192.168.1.1     192.168.1.10     25\r\n")
	add("    192.168.1.0    255.255.255.0   ")
	// 在链路上
	gbk = append(gbk, 0xD4, 0xDA, 0xC1, 0xB4, 0xC2, 0xB7, 0xC9, 0xCF)
	add("     192.168.1.10    281\r\n")
	// 永久路由:
	gbk = append(gbk, 0xD3, 0xC0, 0xBE, 0xC3, 0xC2, 0xB7, 0xD3, 0xC9)
	add(":\r\n")
	add("     172.16.0.0      255.240.0.0      192.168.1.1       1\r\n")

	text := netcfg.DecodeConsole(gbk)
	if strings.ContainsRune(text, utf8.RuneError) {
		t.Fatalf("decoded route table still carries U+FFFD:\n%s", text)
	}
	entries := ParseTable(text)
	if len(entries) != 3 {
		t.Fatalf("parsed %d routes, want 3:\n%s", len(entries), text)
	}
	if entries[1].Dest != "192.168.1.0" || entries[1].Gateway != "在链路上" {
		t.Errorf("on-link route = %+v, want gateway 在链路上", entries[1])
	}
	if !entries[2].Persistent || entries[2].Dest != "172.16.0.0" || entries[2].Gateway != "192.168.1.1" {
		t.Errorf("persistent route = %+v", entries[2])
	}
}

func TestTargetKeyAndCIDR(t *testing.T) {
	tgt := Target{Net: " 172.16.0.0 ", Mask: " 255.240.0.0 "}
	if got := tgt.Key(); got != "172.16.0.0/255.240.0.0" {
		t.Errorf("Key() = %q", got)
	}
	if got := tgt.CIDR(); got != "172.16.0.0/12" {
		t.Errorf("CIDR() = %q, want 172.16.0.0/12", got)
	}
	if got := (Target{Net: "10.0.0.0"}).CIDR(); got != "10.0.0.0" {
		t.Errorf("CIDR() without mask = %q", got)
	}
	if got := (Target{Net: "10.0.0.0", Mask: "255.0.255.0"}).CIDR(); got != "10.0.0.0 (255.0.255.0)" {
		t.Errorf("CIDR() with a bad mask = %q", got)
	}
	if got := (Target{Net: "10.20.30.0", Mask: "255.255.255.0"}).CIDR(); got != "10.20.30.0/24" {
		t.Errorf("CIDR() /24 = %q", got)
	}
}

func TestParseTarget(t *testing.T) {
	good := []struct {
		input, mask string
		wantNet     string
		wantMask    string
	}{
		// A network with its mask.
		{"10.0.0.0", "255.0.0.0", "10.0.0.0", "255.0.0.0"},
		// A host address with its mask: the network is computed.
		{"10.20.30.5", "255.255.255.0", "10.20.30.0", "255.255.255.0"},
		{"192.168.1.77", "255.255.255.192", "192.168.1.64", "255.255.255.192"},
		// CIDR, network or host address.
		{"172.16.0.0/12", "", "172.16.0.0", "255.240.0.0"},
		{"10.20.30.40/24", "", "10.20.30.0", "255.255.255.0"},
		{" 192.168.50.1/24 ", "", "192.168.50.0", "255.255.255.0"},
		{"10.0.0.0/8", "255.255.255.0", "10.0.0.0", "255.0.0.0"},
		{"0.0.0.0/0", "", "0.0.0.0", "0.0.0.0"},
	}
	for _, g := range good {
		got, err := ParseTarget(g.input, g.mask)
		if err != nil {
			t.Errorf("ParseTarget(%q, %q) failed: %v", g.input, g.mask, err)
			continue
		}
		if got.Net != g.wantNet || got.Mask != g.wantMask || got.Direct {
			t.Errorf("ParseTarget(%q, %q) = %+v, want %s %s", g.input, g.mask, got, g.wantNet, g.wantMask)
		}
	}
	bad := []struct{ input, mask string }{
		{"", "255.255.255.0"},
		{"   ", "255.255.255.0"},
		{"abc", "255.255.255.0"},
		{"10.0.0", "255.255.255.0"},
		{"10.0.0.256", "255.255.255.0"},
		{"10.0.0.0", ""},
		{"10.0.0.0", "255.0.255.0"},
		{"10.0.0.0/33", ""},
		{"10.0.0.0/", ""},
		{"::1/128", ""},
		{"2001:db8::/32", ""},
		{"10.0.0.0/24/8", ""},
	}
	for _, b := range bad {
		if got, err := ParseTarget(b.input, b.mask); err == nil {
			t.Errorf("ParseTarget(%q, %q) accepted as %+v", b.input, b.mask, got)
		}
	}
}

func TestEffectiveTargets(t *testing.T) {
	// Targets win over Net/Mask.
	p := Plan{Net: "192.168.1.0", Mask: "255.255.255.0", Targets: []Target{{Net: "10.0.0.0", Mask: "255.0.0.0"}}}
	if got := p.EffectiveTargets(); len(got) != 1 || got[0].Net != "10.0.0.0" {
		t.Errorf("targets should win: %+v", got)
	}
	// Without Targets, Net/Mask is one target carrying the plan's Direct flag.
	p = Plan{Net: "192.168.1.0", Mask: "255.255.255.0", Direct: true}
	if got := p.EffectiveTargets(); len(got) != 1 || got[0].Net != "192.168.1.0" || !got[0].Direct {
		t.Errorf("single network fallback = %+v", got)
	}
	// Nothing at all.
	if got := (Plan{}).EffectiveTargets(); got != nil {
		t.Errorf("an empty plan has targets %+v", got)
	}
	// Duplicates collapse, keeping the first occurrence's position and flag.
	p = Plan{Targets: []Target{
		{Net: "10.0.0.0", Mask: "255.0.0.0"},
		{Net: "172.16.0.0", Mask: "255.240.0.0"},
		{Net: " 10.0.0.0 ", Mask: " 255.0.0.0 ", Direct: true},
		{Net: "10.0.0.0", Mask: "255.255.0.0"},
	}}
	got := p.EffectiveTargets()
	if len(got) != 3 || got[0].Net != "10.0.0.0" || got[0].Direct || got[1].Net != "172.16.0.0" || got[2].Mask != "255.255.0.0" {
		t.Errorf("deduplication = %+v", got)
	}
}

func multiTargetPlan() Plan {
	return Plan{
		Adapter: "以太网",
		IfIndex: 12,
		Targets: []Target{
			{Net: "10.0.0.0", Mask: "255.0.0.0"},
			{Net: "172.16.0.0", Mask: "255.240.0.0"},
		},
		Gateway: "192.168.1.1",
	}
}

func TestMultiTargetCommands(t *testing.T) {
	got, err := multiTargetPlan().Commands()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		`route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1`,
		`route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12`,
		`route add 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12`,
	}
	if len(got) != len(want) {
		t.Fatalf("got %d commands, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("command %d = %s, want %s", i, got[i], want[i])
		}
	}
	// Without an interface index the commands have no "if".
	p := multiTargetPlan()
	p.IfIndex = 0
	got, _ = p.Commands()
	if got[2] != `route add 172.16.0.0 mask 255.240.0.0 192.168.1.1` {
		t.Errorf("add without index = %s", got[2])
	}
}

func TestMultiTargetCommandsKeepDefault(t *testing.T) {
	p := multiTargetPlan()
	p.KeepDefault = true
	got, err := p.Commands()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != `route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12` || got[1] != `route add 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12` {
		t.Errorf("keeping the default route should only add: %v", got)
	}
}

func TestMultiTargetCommandsPersist(t *testing.T) {
	p := multiTargetPlan()
	p.Persist = true
	got, err := p.Commands()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("got %v", got)
	}
	if strings.HasSuffix(got[0], " -p") {
		t.Errorf("route delete must not carry -p: %s", got[0])
	}
	for _, add := range got[1:] {
		if !strings.HasSuffix(add, " -p") {
			t.Errorf("route add without -p: %s", add)
		}
	}
	if got[1] != `route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12 -p` || got[2] != `route add 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12 -p` {
		t.Errorf("persistent adds = %v", got)
	}
}

func TestMultiTargetCommandsDedup(t *testing.T) {
	p := multiTargetPlan()
	p.Targets = append(p.Targets, Target{Net: "10.0.0.0", Mask: "255.0.0.0"}, Target{Net: "172.16.0.0", Mask: "255.240.0.0"})
	got, err := p.Commands()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Errorf("duplicates were added: %v", got)
	}
}

func TestMultiTargetDirectSkipsAdd(t *testing.T) {
	// One direct and one routed network: only the routed one gets a route.
	p := multiTargetPlan()
	p.Targets = []Target{
		{Net: "192.168.1.0", Mask: "255.255.255.0", Direct: true},
		{Net: "10.0.0.0", Mask: "255.0.0.0"},
	}
	got, err := p.Commands()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !strings.HasPrefix(got[0], "route delete") || got[1] != `route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12` {
		t.Errorf("direct target should be skipped: %v", got)
	}
	// Only direct networks and no gateway: valid, and nothing to run.
	p.Targets = []Target{{Net: "192.168.1.0", Mask: "255.255.255.0", Direct: true}}
	p.Gateway = ""
	if err := p.Validate(); err != nil {
		t.Errorf("a direct-only plan without a gateway should be valid: %v", err)
	}
	got, err = p.Commands()
	if err != nil || len(got) != 0 {
		t.Errorf("direct-only plan without gateway = %v, %v", got, err)
	}
	// With a gateway the default route still goes.
	p.Gateway = "192.168.1.1"
	got, _ = p.Commands()
	if len(got) != 1 || !strings.HasPrefix(got[0], "route delete") {
		t.Errorf("direct-only plan with gateway = %v", got)
	}
}

func TestMultiTargetValidation(t *testing.T) {
	// A routed network without a gateway.
	p := multiTargetPlan()
	p.Gateway = ""
	if err := p.Validate(); err == nil || !strings.Contains(err.Error(), "下一跳网关不能为空") {
		t.Errorf("routed networks without a gateway = %v", err)
	}
	// No network at all.
	if err := (Plan{Adapter: "以太网", Gateway: "192.168.1.1"}).Validate(); err == nil || !strings.Contains(err.Error(), "至少选择或添加一个目标网段") {
		t.Errorf("empty plan = %v, want the 至少选择 error", err)
	}
	// A bad network or mask among the targets.
	for _, bad := range []Target{{Net: "10.0.0", Mask: "255.0.0.0"}, {Net: "10.0.0.0", Mask: "255.0.255.0"}, {Net: "", Mask: "255.0.0.0"}} {
		p := multiTargetPlan()
		p.Targets = append(p.Targets, bad)
		if err := p.Validate(); err == nil {
			t.Errorf("bad target %+v accepted", bad)
		}
		if _, err := p.Commands(); err == nil {
			t.Errorf("Commands accepted bad target %+v", bad)
		}
	}
	// A bad gateway.
	p = multiTargetPlan()
	p.Gateway = "gateway"
	if err := p.Validate(); err == nil || !strings.Contains(err.Error(), "下一跳网关") {
		t.Errorf("bad gateway = %v", err)
	}
	// A bad adapter name.
	p = multiTargetPlan()
	p.Adapter = `a"b`
	if err := p.Validate(); err == nil || !strings.Contains(err.Error(), "网卡名") {
		t.Errorf("bad adapter = %v", err)
	}
	// The good one.
	if err := multiTargetPlan().Validate(); err != nil {
		t.Errorf("valid multi-target plan rejected: %v", err)
	}
}
