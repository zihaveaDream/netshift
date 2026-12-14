package netcfg

import (
	"reflect"
	"testing"

	"netshift/internal/ipv6"
)

func ipv6TestTarget() ipv6.Target {
	return ipv6.Target{GUID: "0A1B2C3D-0000-0000-0000-000000000001", Index: 12, Name: "以太网"}
}

func TestIPv6StepCommands(t *testing.T) {
	target := ipv6TestTarget()
	cases := []struct {
		name string
		step ipv6.Step
		want [][]string
	}{
		{
			"add address",
			ipv6.Step{Kind: ipv6.StepAddAddress, Address: ipv6.Address{IP: "2001:db8::20", Prefix: 64, Origin: ipv6.OriginManual}},
			[][]string{{"interface", "ipv6", "add", "address", "interface=以太网", "address=2001:db8::20/64", "type=manual", "store=persistent"}},
		},
		{
			"remove address",
			ipv6.Step{Kind: ipv6.StepRemoveAddress, Address: ipv6.Address{IP: "2001:db8::9", Prefix: 64, Origin: ipv6.OriginManual}},
			[][]string{{"interface", "ipv6", "delete", "address", "interface=以太网", "address=2001:db8::9", "store=persistent"}},
		},
		{
			"dns auto",
			ipv6.Step{Kind: ipv6.StepSetDNSAuto},
			[][]string{{"interface", "ipv6", "set", "dnsservers", "name=以太网", "source=dhcp"}},
		},
		{
			"dns manual one server",
			ipv6.Step{Kind: ipv6.StepSetDNSManual, Servers: []string{"2001:0DB8::54"}},
			[][]string{{"interface", "ipv6", "set", "dnsservers", "name=以太网", "source=static", "address=2001:db8::54", "register=primary", "validate=no"}},
		},
		{
			"dns manual three servers",
			ipv6.Step{Kind: ipv6.StepSetDNSManual, Servers: []string{"2001:db8::54", "fd00::53", "2001:db8::54"}},
			[][]string{
				{"interface", "ipv6", "set", "dnsservers", "name=以太网", "source=static", "address=2001:db8::54", "register=primary", "validate=no"},
				{"interface", "ipv6", "add", "dnsservers", "name=以太网", "address=fd00::53", "index=2", "validate=no"},
			},
		},
	}
	for _, c := range cases {
		got, err := IPv6StepCommands(target, c.step)
		if err != nil {
			t.Errorf("%s: unexpected error: %v", c.name, err)
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: args = %#v, want %#v", c.name, got, c.want)
		}
	}

	// A name with a space stays one argument; names that could alter a
	// command are refused before any argv is built.
	spaced := ipv6TestTarget()
	spaced.Name = "My Ethernet"
	got, err := IPv6StepCommands(spaced, ipv6.Step{Kind: ipv6.StepSetDNSAuto})
	if err != nil || len(got) != 1 || got[0][4] != "name=My Ethernet" {
		t.Errorf("spaced name: %v %#v", err, got)
	}
	for _, bad := range []string{"", "  ", `a"b`, "a&b", "a|b", "a>b", "a<b", "a^b", "a%b", "a`b", "a'b", "a;b", "a\nb", "a\x00b"} {
		tg := ipv6TestTarget()
		tg.Name = bad
		if _, err := IPv6StepCommands(tg, ipv6.Step{Kind: ipv6.StepSetDNSAuto}); err == nil {
			t.Errorf("unsafe name %q accepted", bad)
		}
	}
	// Invalid target or step: refused.
	if _, err := IPv6StepCommands(ipv6.Target{Name: "以太网", Index: 3}, ipv6.Step{Kind: ipv6.StepSetDNSAuto}); err == nil {
		t.Error("target without GUID accepted")
	}
	if _, err := IPv6StepCommands(target, ipv6.Step{Kind: ipv6.StepAddAddress, Address: ipv6.Address{IP: "fe80::9", Prefix: 64}}); err == nil {
		t.Error("link-local add accepted")
	}
	if _, err := IPv6StepCommands(target, ipv6.Step{Kind: ipv6.StepSetDNSManual, Servers: []string{"8.8.8.8"}}); err == nil {
		t.Error("IPv4 DNS server accepted")
	}
	if _, err := IPv6StepCommands(target, ipv6.Step{Kind: ipv6.StepKind(42)}); err == nil {
		t.Error("unknown step kind accepted")
	}
}

func TestIPv6DNSQueryArgs(t *testing.T) {
	args, err := IPv6DNSQueryArgs("以太网")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"interface", "ipv6", "show", "dnsservers", "name=以太网"}
	if !reflect.DeepEqual(args, want) {
		t.Errorf("args = %#v, want %#v", args, want)
	}
	if _, err := IPv6DNSQueryArgs("a&b"); err == nil {
		t.Error("unsafe name accepted for DNS query")
	}
}

func TestParseShowDNSv6(t *testing.T) {
	englishManual := "Configuration for interface \"以太网\"\r\n" +
		"    Statically Configured DNS Servers:    2001:db8::53\r\n" +
		"                                          2001:0DB8::54, 10.0.0.2\r\n" +
		"    Register with which suffix:           Primary only\r\n"
	got := parseShowDNSv6(englishManual)
	if got.Mode != ipv6.DNSManual || len(got.Servers) != 2 || got.Servers[0] != "2001:db8::53" || got.Servers[1] != "2001:db8::54" {
		t.Errorf("english manual = %+v", got)
	}

	chineseAuto := "接口“以太网”的配置\n" +
		"    通过 DHCP 配置的 DNS 服务器: 2001:db8::53\n" +
		"    注册后缀: 仅主要\n"
	got = parseShowDNSv6(chineseAuto)
	if got.Mode != ipv6.DNSAuto || len(got.Servers) != 1 || got.Servers[0] != "2001:db8::53" {
		t.Errorf("chinese auto = %+v", got)
	}

	// Only IPv4 servers under a known label: the source is known, the IPv6
	// server list is empty (the native read still shows the servers).
	got = parseShowDNSv6("Configuration for interface \"Ethernet\"\n    DNS Servers Configured Through DHCP: 10.0.0.2\n")
	if got.Mode != ipv6.DNSAuto || len(got.Servers) != 0 {
		t.Errorf("IPv4-only list = %+v", got)
	}

	// "None" under a known label: source known, no servers.
	got = parseShowDNSv6("    静态配置的 DNS 服务器: 无\n")
	if got.Mode != ipv6.DNSManual || len(got.Servers) != 0 {
		t.Errorf("none list = %+v", got)
	}

	// Unknown label or empty output: source unknown, never guessed.
	for _, out := range []string{"", "Configuration for interface \"以太网\"\n    Something Else: 2001:db8::53\n", "2001:db8::53\n"} {
		got = parseShowDNSv6(out)
		if got.Known() {
			t.Errorf("unknown output %q parsed as %+v", out, got)
		}
		if len(got.Servers) != 0 {
			t.Errorf("unknown output %q carries servers %v", out, got.Servers)
		}
	}
}
