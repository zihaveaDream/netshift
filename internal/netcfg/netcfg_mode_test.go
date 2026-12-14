package netcfg

import (
	"errors"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"netshift/internal/model"
)

// oneLine returns r's commands when there is exactly one, for the cases that
// expect one line.
func oneLine(t *testing.T, cmds []string, err error) string {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if len(cmds) != 1 {
		t.Fatalf("commands = %q, want exactly one", cmds)
	}
	return cmds[0]
}

// TestLegacyRequestMeansWhatItDid pins the request without modes: DHCP
// obtains address and DNS automatically, whatever servers are recorded; a
// static request sets its address and its servers, or leaves DNS to DHCP
// when none is recorded. The existing TestCommandsStatic, TestCommandsDHCP
// and TestCommandsMultiAddressAndMetric assert the exact lines.
func TestLegacyRequestMeansWhatItDid(t *testing.T) {
	r := Request{Adapter: "以太网", DHCP: true, DNS: []string{"1.1.1.1"}}
	if r.ResolveAddress() != model.ModeAuto || r.ResolveDNS() != model.ModeAuto || r.ResolveMetric() != model.ModeKeep {
		t.Errorf("legacy dhcp request resolves to %q %q %q", r.ResolveAddress(), r.ResolveDNS(), r.ResolveMetric())
	}
	r = Request{Adapter: "以太网", IPv4: []string{"10.0.0.1"}, Masks: []string{"255.0.0.0"}}
	if r.ResolveAddress() != model.ModeManual || r.ResolveDNS() != model.ModeAuto {
		t.Errorf("legacy static request without servers resolves to %q %q, want manual/auto", r.ResolveAddress(), r.ResolveDNS())
	}
	r = Request{Adapter: "以太网", IPv4: []string{"10.0.0.1"}, Masks: []string{"255.0.0.0"}, DNS: []string{"1.1.1.1"}}
	if r.ResolveDNS() != model.ModeManual {
		t.Errorf("legacy static request with servers resolves dns to %q, want manual", r.ResolveDNS())
	}
	// No metric command comes of a legacy request.
	cmds, err := Commands(Request{Adapter: "以太网", DHCP: true})
	if err != nil || len(cmds) != 2 {
		t.Fatalf("legacy dhcp commands = %q, %v", cmds, err)
	}
}

// TestDHCPWithManualDNS: the combination the old request could not express —
// the address from DHCP, the DNS servers set by hand.
func TestDHCPWithManualDNS(t *testing.T) {
	cmds, err := Commands(Request{Adapter: "以太网", DHCP: true, AddressMode: model.ModeAuto, DNSMode: model.ModeManual, DNS: []string{"1.1.1.1", "8.8.8.8"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		`netsh interface ip set address name="以太网" source=dhcp`,
		`netsh interface ip set dns name="以太网" static 1.1.1.1 validate=no primary`,
		`netsh interface ip add dns name="以太网" 8.8.8.8 index=2 validate=no`,
	}
	if strings.Join(cmds, "\n") != strings.Join(want, "\n") {
		t.Errorf("commands = %q, want %q", cmds, want)
	}
}

// TestDNSOnlyChange: the address kept, the servers set — nothing but the DNS
// lines. TestIPOnlyChange: the servers kept, the address set.
func TestDNSOnlyAndIPOnlyChanges(t *testing.T) {
	cmds, err := Commands(Request{Adapter: "以太网", AddressMode: model.ModeKeep, DNSMode: model.ModeManual, DNS: []string{"1.1.1.1"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(cmds) != 1 || cmds[0] != `netsh interface ip set dns name="以太网" static 1.1.1.1 validate=no primary` {
		t.Errorf("dns-only commands = %q", cmds)
	}
	cmds, err = Commands(Request{Adapter: "以太网", AddressMode: model.ModeManual, DNSMode: model.ModeKeep,
		IPv4: []string{"10.0.0.1"}, Masks: []string{"255.0.0.0"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(cmds) != 1 || cmds[0] != `netsh interface ip set address name="以太网" static 10.0.0.1 255.0.0.0` {
		t.Errorf("ip-only commands = %q", cmds)
	}
	// Both kept: nothing to run.
	cmds, err = Commands(Request{Adapter: "以太网", AddressMode: model.ModeKeep, DNSMode: model.ModeKeep})
	if err != nil || len(cmds) != 0 {
		t.Errorf("everything kept = %q, %v", cmds, err)
	}
}

// TestManualDNSWithNoServerIsNotAutomatic: an explicit manual mode with an
// empty list asks for DNS set statically to no server — a state apart from
// automatic — where the legacy request's empty list meant automatic.
func TestManualDNSWithNoServerIsNotAutomatic(t *testing.T) {
	cmds, err := DNSCommands(Request{Adapter: "以太网", DNSMode: model.ModeManual})
	got := oneLine(t, cmds, err)
	if got != `netsh interface ip set dns name="以太网" source=static addr=none` {
		t.Errorf("manual dns with no server = %s", got)
	}
	cmds, err = DNSCommands(Request{Adapter: "以太网", DNSMode: model.ModeAuto, DNS: []string{"1.1.1.1"}})
	got = oneLine(t, cmds, err)
	if got != `netsh interface ip set dns name="以太网" source=dhcp` {
		t.Errorf("automatic dns with servers recorded = %s, want the dhcp line", got)
	}
	cmds, err = DNSCommands(Request{Adapter: "以太网", IPv4: []string{"10.0.0.1"}, Masks: []string{"255.0.0.0"}})
	got = oneLine(t, cmds, err)
	if got != `netsh interface ip set dns name="以太网" source=dhcp` {
		t.Errorf("legacy static request with no server = %s, want the dhcp line as before", got)
	}
}

// TestAddressModeDrivesAddressCommands: automatic, manual and kept give the
// dhcp line, the static lines and nothing, for the address alone too.
func TestAddressModeDrivesAddressCommands(t *testing.T) {
	cmds, err := AddressCommands(Request{Adapter: "以太网", AddressMode: model.ModeAuto, IPv4: []string{"10.0.0.1"}, Masks: []string{"255.0.0.0"}})
	got := oneLine(t, cmds, err)
	if got != `netsh interface ip set address name="以太网" source=dhcp` {
		t.Errorf("automatic address = %s", got)
	}
	if cmds, err := AddressCommands(Request{Adapter: "以太网", AddressMode: model.ModeKeep}); err != nil || len(cmds) != 0 {
		t.Errorf("kept address = %q, %v", cmds, err)
	}
	if _, err := AddressCommands(Request{Adapter: "以太网", AddressMode: model.ModeManual}); err == nil {
		t.Error("manual address without a list accepted")
	}
}

// TestMetricCommands: a manual value and automatic each give one netsh line,
// first in the request's order; keep and legacy give none, and the gateway
// metrics stay on the address lines, apart.
func TestMetricCommands(t *testing.T) {
	cmds, err := Commands(Request{Adapter: "以太网", DHCP: true, InterfaceMetric: model.MetricSetting{Mode: model.ModeManual, Value: 10}})
	if err != nil || len(cmds) != 3 || cmds[0] != `netsh interface ip set interface interface="以太网" metric=10` {
		t.Errorf("manual metric commands = %q, %v", cmds, err)
	}
	cmds, err = Commands(Request{Adapter: "以太网", DHCP: true, InterfaceMetric: model.MetricSetting{Mode: model.ModeAuto}})
	if err != nil || len(cmds) != 3 || cmds[0] != `netsh interface ip set interface interface="以太网" metric=automatic` {
		t.Errorf("automatic metric commands = %q, %v", cmds, err)
	}
	for _, setting := range []model.MetricSetting{{Mode: model.ModeKeep}, {}} {
		if cmds, err := MetricCommands(setting, "以太网"); err != nil || len(cmds) != 0 {
			t.Errorf("%+v = %q, %v, want nothing", setting, cmds, err)
		}
	}
	if _, err := MetricCommands(model.MetricSetting{Mode: model.ModeManual}, "以太网"); err == nil {
		t.Error("manual metric without a value accepted")
	}
	if _, err := MetricCommands(model.MetricSetting{Mode: model.ModeManual, Value: 10000}, "以太网"); err == nil {
		t.Error("metric over 9999 accepted")
	}
	// The gateway metric is a different thing: it stays on the address line.
	cmds, err = Commands(Request{Adapter: "以太网", AddressMode: model.ModeManual, DNSMode: model.ModeKeep,
		IPv4: []string{"10.0.0.1"}, Masks: []string{"255.0.0.0"}, Gateways: []model.Gateway{{Addr: "10.0.0.254", Metric: 5}}})
	if err != nil || len(cmds) != 1 || cmds[0] != `netsh interface ip set address name="以太网" static 10.0.0.1 255.0.0.0 10.0.0.254 gwmetric=5` {
		t.Errorf("gateway metric line = %q, %v", cmds, err)
	}
	if _, err := SetMetricAutomatic(`bad"name`); err == nil {
		t.Error("an unquotable adapter name accepted")
	}
}

// showInterfacesSample is what `netsh interface ipv4 show interfaces` printed
// on a Chinese-locale Windows 11 with an English display language.
const showInterfacesSample = "\nIdx     Met         MTU          State                Name\n---  ----------  ----------  ------------  ---------------------------\n" +
	"  1          75  4294967295  connected     Loopback Pseudo-Interface 1\n" +
	" 22          45        1500  connected     WLAN\n" +
	" 21           5        1500  disconnected  以太网\n" +
	" 25          25        1500  disconnected  本地连接* 4\n"

// TestParseShowInterfacesMetric: the value-only fallback's parser, with the
// sample netsh printed here, and the readings' wording.
func TestParseShowInterfacesMetric(t *testing.T) {
	v := parseShowInterfacesMetric(showInterfacesSample)
	if len(v) != 4 || v[22] != 45 || v[21] != 5 || v[25] != 25 || v[1] != 75 {
		t.Errorf("parsed show interfaces sample = %+v", v)
	}
	if got := parseShowInterfacesMetric("garbage\n"); len(got) != 0 {
		t.Errorf("unparseable output = %+v", got)
	}
	for flag, want := range map[uint8]Known{1: Yes, 0: No, 2: Unknown} {
		if got := automaticFromFlag(flag); got != want {
			t.Errorf("automaticFromFlag(%d) = %v, want %v", flag, got, want)
		}
	}
	if got := (InterfaceMetric{Value: 25, Automatic: Yes, Read: true}).String(); got != "自动 (25)" {
		t.Errorf("automatic String() = %q", got)
	}
	if got := (InterfaceMetric{Value: 5, Automatic: No, Read: true}).String(); got != "手动 5" {
		t.Errorf("manual String() = %q", got)
	}
	if got := (InterfaceMetric{Value: 45, Automatic: Unknown, Read: true}).String(); got != "当前 45（自动/手动未知）" {
		t.Errorf("value-only String() = %q", got)
	}
	if got := (InterfaceMetric{}).String(); got != "未知" {
		t.Errorf("unread String() = %q", got)
	}
}

// TestReadInterfaceMetricNative: the read goes through the IP Helper API's
// row — value and automatic flag — and starts nothing; a failing read, an
// index nobody has and no index at all are explicitly unknown.
func TestReadInterfaceMetricNative(t *testing.T) {
	defer func(prev func(uint32) (windows.MibIpInterfaceRow, error)) { readIpInterfaceEntry = prev }(readIpInterfaceEntry)
	defer func(prev func() (string, error)) { runShowInterfaces = prev }(runShowInterfaces)
	runShowInterfaces = func() (string, error) {
		t.Error("ReadInterfaceMetric must not start a process")
		return "", errors.New("must not run")
	}
	readIpInterfaceEntry = func(index uint32) (windows.MibIpInterfaceRow, error) {
		switch index {
		case 22:
			return windows.MibIpInterfaceRow{InterfaceIndex: 22, Metric: 45, UseAutomaticMetric: 1}, nil
		case 21:
			return windows.MibIpInterfaceRow{InterfaceIndex: 21, Metric: 5, UseAutomaticMetric: 0}, nil
		case 7:
			return windows.MibIpInterfaceRow{InterfaceIndex: 7, Metric: 25, UseAutomaticMetric: 2}, nil
		}
		return windows.MibIpInterfaceRow{}, windows.ERROR_NOT_FOUND
	}
	if got := ReadInterfaceMetric(22); got != (InterfaceMetric{Value: 45, Automatic: Yes, Read: true}) {
		t.Errorf("automatic read = %+v", got)
	}
	if got := ReadInterfaceMetric(21); got != (InterfaceMetric{Value: 5, Automatic: No, Read: true}) {
		t.Errorf("manual read = %+v", got)
	}
	if got := ReadInterfaceMetric(7); got != (InterfaceMetric{Value: 25, Automatic: Unknown, Read: true}) {
		t.Errorf("odd flag read = %+v, want the value read and the flag unknown", got)
	}
	if got := ReadInterfaceMetric(99); got.Read || got.Automatic != Unknown {
		t.Errorf("a failed read = %+v, want unknown", got)
	}
	if got := ReadInterfaceMetric(0); got.Read {
		t.Errorf("index 0 = %+v", got)
	}
}

// TestReadInterfaceMetricFallback: with the native read unavailable, the
// value comes from one netsh call with the flag unknown; the fallback is
// explicit and the plain read never uses it.
func TestReadInterfaceMetricFallback(t *testing.T) {
	defer func(prev func(uint32) (windows.MibIpInterfaceRow, error)) { readIpInterfaceEntry = prev }(readIpInterfaceEntry)
	defer func(prev func() (string, error)) { runShowInterfaces = prev }(runShowInterfaces)
	readIpInterfaceEntry = func(uint32) (windows.MibIpInterfaceRow, error) {
		return windows.MibIpInterfaceRow{}, windows.ERROR_NOT_FOUND
	}
	calls := 0
	runShowInterfaces = func() (string, error) { calls++; return showInterfacesSample, nil }
	if got := ReadInterfaceMetric(22); got.Read {
		t.Errorf("the plain read fell back: %+v", got)
	}
	if calls != 0 {
		t.Errorf("the plain read started %d processes", calls)
	}
	if got := ReadInterfaceMetricWithFallback(22); got != (InterfaceMetric{Value: 45, Automatic: Unknown, Read: true}) {
		t.Errorf("fallback read = %+v", got)
	}
	all := ReadInterfaceMetricsNetsh()
	if len(all) != 4 || all[21].Value != 5 || all[21].Automatic != Unknown {
		t.Errorf("netsh values = %+v", all)
	}
	if got := ReadInterfaceMetricWithFallback(99); got.Read {
		t.Errorf("unlisted index = %+v", got)
	}
	runShowInterfaces = func() (string, error) { return "", errors.New("netsh failed") }
	if got := ReadInterfaceMetricWithFallback(22); got.Read || ReadInterfaceMetricsNetsh() != nil {
		t.Errorf("nothing read must be unknown: %+v", got)
	}
	// With the native read available the fallback is not used at all.
	readIpInterfaceEntry = func(index uint32) (windows.MibIpInterfaceRow, error) {
		return windows.MibIpInterfaceRow{InterfaceIndex: index, Metric: 3, UseAutomaticMetric: 0}, nil
	}
	runShowInterfaces = func() (string, error) { t.Error("fallback ran although the native read answered"); return "", nil }
	if got := ReadInterfaceMetricWithFallback(22); got != (InterfaceMetric{Value: 3, Automatic: No, Read: true}) {
		t.Errorf("native read through the fallback entry = %+v", got)
	}
}

const showDNSStatic = "\nConfiguration for interface \"WLAN\"\n    Statically Configured DNS Servers:    10.130.2.17\n                                          114.114.114.114\n    Register with which suffix:           Primary only\n"
const showDNSStaticNone = "\nConfiguration for interface \"VMware Network Adapter VMnet1\"\n    Statically Configured DNS Servers:    None\n    Register with which suffix:           Primary only\n"
const showDNSDHCPNone = "\nConfiguration for interface \"以太网\"\n    DNS servers configured through DHCP:  None\n    Register with which suffix:           Primary only\n"
const showDNSDHCPChinese = "\n接口 \"以太网\" 的配置\n    通过 DHCP 配置的 DNS 服务器:    172.20.10.1\n                                      114.114.114.114\n    用哪个后缀注册:                 仅主要\n"

func TestParseShowDNS(t *testing.T) {
	if got := parseShowDNS(showDNSStatic); got.Mode != model.ModeManual || strings.Join(got.Servers, ",") != "10.130.2.17,114.114.114.114" {
		t.Errorf("static sample = %+v", got)
	}
	if got := parseShowDNS(showDNSStaticNone); got.Mode != model.ModeManual || len(got.Servers) != 0 || !got.Known() {
		t.Errorf("static none sample = %+v", got)
	}
	if got := parseShowDNS(showDNSDHCPNone); got.Mode != model.ModeAuto || len(got.Servers) != 0 {
		t.Errorf("dhcp none sample = %+v", got)
	}
	if got := parseShowDNS(showDNSDHCPChinese); got.Mode != model.ModeAuto || strings.Join(got.Servers, ",") != "172.20.10.1,114.114.114.114" {
		t.Errorf("chinese dhcp sample = %+v", got)
	}
	if got := parseShowDNS("The parameter is incorrect.\n"); got.Known() {
		t.Errorf("output without a label = %+v", got)
	}
	if got := (DNSConfig{Mode: model.ModeManual}).String(); got != "手动 (无服务器)" {
		t.Errorf("String() = %q", got)
	}
}

// TestParseShowDNSLabelIsStrict: only the label before the colon decides
// the source. An interface name containing 静态, DHCP or the English label
// words, a label padded with extra spaces or cased differently, and a Chinese
// static label all read right; a line whose label is something else leaves
// the mode unknown rather than guessing.
func TestParseShowDNSLabelIsStrict(t *testing.T) {
	cases := []struct {
		name string
		out  string
		want model.Mode
		dns  string
	}{
		{"dhcp behind a static-looking name", "\nConfiguration for interface \"静态网卡-测试\"\n    DNS servers configured through DHCP:  10.0.0.1\n\n", model.ModeAuto, "10.0.0.1"},
		{"static behind a dhcp-looking name", "\nConfiguration for interface \"DHCP 备用\"\n    Statically Configured DNS Servers:    10.0.0.2\n\n", model.ModeManual, "10.0.0.2"},
		{"name carrying the whole english label", "\nConfiguration for interface \"Statically Configured DNS Servers\"\n    DNS servers configured through DHCP:  None\n\n", model.ModeAuto, ""},
		{"label padded and cased", "    DNS   Servers Configured   THROUGH DHCP :   10.0.0.3 10.0.0.4\n", model.ModeAuto, "10.0.0.3,10.0.0.4"},
		{"chinese static", "\n接口 \"静态\" 的配置\n    静态配置的 DNS 服务器:    10.0.0.5\n                              10.0.0.6\n    使用哪个后缀注册:           仅主要\n", model.ModeManual, "10.0.0.5,10.0.0.6"},
		{"chinese name with 静态, dhcp label", "\n接口 \"静态\" 的配置\n    通过 DHCP 配置的 DNS 服务器:    10.0.0.7\n", model.ModeAuto, "10.0.0.7"},
		{"unknown label", "\nConfiguration for interface \"X\"\n    DNS servers configured by policy:  10.0.0.8\n", model.ModeLegacy, ""},
		{"label words without a colon are no label", "\nStatically Configured DNS Servers 10.0.0.9\n", model.ModeLegacy, ""},
	}
	for _, tc := range cases {
		got := parseShowDNS(tc.out)
		if got.Mode != tc.want || strings.Join(got.Servers, ",") != tc.dns {
			t.Errorf("%s: = %+v, want mode %q servers %q", tc.name, got, tc.want, tc.dns)
		}
	}
}

// TestReadAdapterDNS: the read parses netsh's answer; a failing command or a
// name that cannot be quoted leaves the mode unknown.
func TestReadAdapterDNS(t *testing.T) {
	defer func(prev func(string) (string, error)) { runDNSQuery = prev }(runDNSQuery)
	var asked string
	runDNSQuery = func(line string) (string, error) { asked = line; return showDNSStatic, nil }
	if got := ReadAdapterDNS("WLAN"); got.Mode != model.ModeManual || len(got.Servers) != 2 || asked != `netsh interface ipv4 show dns name="WLAN"` {
		t.Errorf("read = %+v, asked %q", got, asked)
	}
	runDNSQuery = func(string) (string, error) { return "", errors.New("netsh failed") }
	if got := ReadAdapterDNS("WLAN"); got.Known() {
		t.Errorf("a failed read guessed a mode: %+v", got)
	}
	runDNSQuery = func(string) (string, error) { t.Error("a bad name must not be asked"); return "", nil }
	if got := ReadAdapterDNS(`bad"name`); got.Known() {
		t.Errorf("a bad name guessed a mode: %+v", got)
	}
}

// TestLiveReadMetricAndDNS reads this machine's real interface metric and DNS
// mode, read-only — the metric through the IP Helper API in process, the DNS
// mode through one netsh query — and is skipped unless NETSHIFT_LIVE is set
// like the other live tests: it proves the two read paths against whatever
// Windows answers.
func TestLiveReadMetricAndDNS(t *testing.T) {
	if os.Getenv("NETSHIFT_LIVE") != "1" {
		t.Skip("set NETSHIFT_LIVE to read this machine's interface metric and DNS mode")
	}
	adapters, err := List()
	if err != nil {
		t.Fatalf("List failed: %T", err)
	}
	if len(adapters) == 0 {
		t.Skip("no adapters to read")
	}
	values := ReadInterfaceMetricsNetsh()
	metrics, dns, unknown := 0, 0, 0
	for _, ad := range adapters {
		m := ad.InterfaceMetric
		d := ReadAdapterDNS(ad.Name)
		if m.Read && values[ad.Index].Read {
			metrics++
			if m.Value != values[ad.Index].Value {
				t.Error("native interface metric disagrees with netsh")
			}
		}
		if !d.Known() || !ad.DNSMode.Known() {
			unknown++
			continue
		}
		dns++
		if d.Mode != ad.DNSMode.Mode {
			t.Errorf("DNS source differs: registry=%s netsh=%s", ad.DNSMode.Mode, d.Mode)
		}
	}
	t.Logf("adapters=%d metric_comparisons=%d dns_comparisons=%d dns_unconfirmed=%d", len(adapters), metrics, dns, unknown)
	if metrics == 0 && dns == 0 {
		t.Skip("no comparable readings")
	}
}
