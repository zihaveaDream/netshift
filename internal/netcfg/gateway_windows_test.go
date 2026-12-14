//go:build windows

package netcfg

import (
	"errors"
	"net"
	"os"
	"slices"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"netshift/internal/model"
)

// forwardRow builds an IPv4 route table row: a destination prefix of the
// given length on dest, through hop, with the route's own metric.
func forwardRow(index int, prefixLength uint8, dest, hop string, metric uint32) windows.MibIpForwardRow2 {
	row := windows.MibIpForwardRow2{InterfaceIndex: uint32(index), Metric: metric}
	row.DestinationPrefix.PrefixLength = prefixLength
	row.DestinationPrefix.Prefix = sockaddrV4(dest)
	row.NextHop = sockaddrV4(hop)
	return row
}

// sockaddrV4 is a RawSockaddrInet carrying an IPv4 address, the way the
// route table does: family first, then port, then the address.
func sockaddrV4(ip string) windows.RawSockaddrInet {
	var sa windows.RawSockaddrInet
	sa.Family = windows.AF_INET
	in4 := (*windows.RawSockaddrInet4)(unsafe.Pointer(&sa))
	copy(in4.Addr[:], net.ParseIP(ip).To4())
	return sa
}

// TestGatewayMetricsFromRows: each adapter's gateways get their default
// route's own metric — the route metric, not the interface metric; the same
// gateway on two adapters is keyed per adapter; a gateway with disagreeing
// default routes is left out, agreeing duplicates count once; on-link,
// non-default and IPv6 routes are no gateway; 0 is a value; nothing read
// gives nothing.
func TestGatewayMetricsFromRows(t *testing.T) {
	rows := []windows.MibIpForwardRow2{
		forwardRow(12, 0, "0.0.0.0", "192.168.1.1", 25), // route metric 25; the interface's is 5
		forwardRow(22, 0, "0.0.0.0", "10.0.0.1", 35),    // same gateway on two adapters
		forwardRow(23, 0, "0.0.0.0", "10.0.0.1", 50),
		forwardRow(30, 0, "0.0.0.0", "172.16.0.1", 5), // disagreeing: a conflict
		forwardRow(30, 0, "0.0.0.0", "172.16.0.1", 10),
		forwardRow(31, 0, "0.0.0.0", "172.16.0.2", 7), // agreeing duplicates
		forwardRow(31, 0, "0.0.0.0", "172.16.0.2", 7),
		forwardRow(40, 0, "0.0.0.0", "0.0.0.0", 3),       // on-link: no gateway
		forwardRow(41, 8, "10.0.0.0", "10.0.0.254", 5),   // not a default route
		forwardRow(12, 0, "0.0.0.0", "192.168.1.254", 0), // 0 is a value
		forwardRow(50, 0, "0.0.0.0", "10.9.9.9", 9),      // IPv6 family below
	}
	rows[len(rows)-1].NextHop.Family = windows.AF_INET6
	rows[len(rows)-1].DestinationPrefix.Prefix.Family = windows.AF_INET6

	got := gatewayMetricsFromRows(rows)
	want := map[int]map[string]int{
		12: {"192.168.1.1": 25, "192.168.1.254": 0},
		22: {"10.0.0.1": 35},
		23: {"10.0.0.1": 50},
		31: {"172.16.0.2": 7},
	}
	if len(got) != len(want) {
		t.Fatalf("indexes = %v, want %v", got, want)
	}
	for idx, m := range want {
		if !mapsEqual(got[idx], m) {
			t.Errorf("index %d = %v, want %v", idx, got[idx], m)
		}
	}
	if _, conflict := got[30]; conflict {
		t.Errorf("a conflicting gateway was guessed: %v", got[30])
	}
	if gatewayMetricsFromRows(nil) == nil || len(gatewayMetricsFromRows(nil)) != 0 {
		t.Error("no rows must give an empty result")
	}
	if isDefaultRouteV4(forwardRow(1, 0, "10.0.0.0", "10.0.0.1", 1)) {
		t.Error("a /0 prefix on a non-zero destination counted as default")
	}
}

func mapsEqual(a, b map[string]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// forwardTable builds an IPv4 route table in memory the way the API hands
// one out: a count followed by the rows. The struct declares one row; the
// rest follow it in memory, which Rows() exposes as a slice.
func forwardTable(rows ...windows.MibIpForwardRow2) *windows.MibIpForwardTable2 {
	tableSize := int(unsafe.Sizeof(windows.MibIpForwardTable2{}))
	rowSize := int(unsafe.Sizeof(windows.MibIpForwardRow2{}))
	bytes := tableSize
	if len(rows) > 1 {
		bytes += (len(rows) - 1) * rowSize
	}
	backing := make([]uint64, (bytes+7)/8)
	table := (*windows.MibIpForwardTable2)(unsafe.Pointer(&backing[0]))
	table.NumEntries = uint32(len(rows))
	all := table.Rows()
	for i, row := range rows {
		all[i] = row
	}
	return table
}

// TestReadForwardRowsCopiesAndFrees: the rows are copied out of the table
// and the table is freed exactly once, before the caller sees the rows; a
// failed read frees nothing and returns the error.
func TestReadForwardRowsCopiesAndFrees(t *testing.T) {
	defer func(prevGet func(uint16, **windows.MibIpForwardTable2) error, prevFree func(unsafe.Pointer)) {
		getIpForwardTable2, freeMibTable = prevGet, prevFree
	}(getIpForwardTable2, freeMibTable)
	freed := 0
	var freedPtr unsafe.Pointer
	freeMibTable = func(p unsafe.Pointer) { freed++; freedPtr = p }
	var handed *windows.MibIpForwardTable2
	getIpForwardTable2 = func(family uint16, table **windows.MibIpForwardTable2) error {
		if family != windows.AF_INET {
			t.Errorf("family = %d, want AF_INET", family)
		}
		handed = forwardTable(forwardRow(12, 0, "0.0.0.0", "192.168.1.1", 25), forwardRow(12, 0, "0.0.0.0", "192.168.1.254", 0))
		*table = handed
		return nil
	}
	rows, err := readForwardRows()
	if err != nil || len(rows) != 2 || rows[1].NextHop.Family != windows.AF_INET || freed != 1 || freedPtr != unsafe.Pointer(handed) {
		t.Errorf("rows = %d, freed = %d, err = %v", len(rows), freed, err)
	}
	// A failing read frees nothing.
	getIpForwardTable2 = func(uint16, **windows.MibIpForwardTable2) error { return errors.New("no table") }
	freeMibTable = func(unsafe.Pointer) { freed++ }
	if rows, err := readForwardRows(); err == nil || rows != nil || freed != 1 {
		t.Errorf("failed read = %v, %v, freed %d", rows, err, freed)
	}
	// An empty table is freed and reads as no rows.
	getIpForwardTable2 = func(_ uint16, table **windows.MibIpForwardTable2) error { *table = forwardTable(); return nil }
	if rows, err := readForwardRows(); err != nil || len(rows) != 0 || freed != 2 {
		t.Errorf("empty table = %v, %v, freed %d", rows, err, freed)
	}
}

// TestReadGatewayMetricsReadsTheTableOnce: however many adapters, the route
// table is read once; each adapter gets its own gateways' metrics, an
// adapter without a default route keeps an unknown (nil) map, and a read
// that fails leaves every map unknown.
func TestReadGatewayMetricsReadsTheTableOnce(t *testing.T) {
	defer func(prevGet func(uint16, **windows.MibIpForwardTable2) error, prevFree func(unsafe.Pointer)) {
		getIpForwardTable2, freeMibTable = prevGet, prevFree
	}(getIpForwardTable2, freeMibTable)
	freeMibTable = func(unsafe.Pointer) {}
	reads := 0
	getIpForwardTable2 = func(_ uint16, table **windows.MibIpForwardTable2) error {
		reads++
		*table = forwardTable(
			forwardRow(12, 0, "0.0.0.0", "192.168.1.1", 25),
			forwardRow(22, 0, "0.0.0.0", "192.168.1.1", 35),
			forwardRow(22, 0, "0.0.0.0", "10.0.0.1", 50),
		)
		return nil
	}
	list := []Adapter{{Name: "以太网", Index: 12, Gateways: []string{"192.168.1.1"}}, {Name: "WLAN", Index: 22, Gateways: []string{"192.168.1.1", "10.0.0.1"}}, {Name: "VPN", Index: 99}}
	readGatewayMetrics(list)
	if reads != 1 {
		t.Errorf("route table read %d times, want once", reads)
	}
	if !mapsEqual(list[0].GatewayMetrics, map[string]int{"192.168.1.1": 25}) {
		t.Errorf("以太网 = %v", list[0].GatewayMetrics)
	}
	if !mapsEqual(list[1].GatewayMetrics, map[string]int{"192.168.1.1": 35, "10.0.0.1": 50}) {
		t.Errorf("WLAN = %v, want its own metric for the gateway it shares with 以太网", list[1].GatewayMetrics)
	}
	if list[2].GatewayMetrics != nil {
		t.Errorf("an adapter without routes = %v, want unknown (nil)", list[2].GatewayMetrics)
	}
	// A gateway missing from the map is unknown; one present with 0 is a value.
	list[0].GatewayMetrics = nil
	list[0].Gateways = []string{"192.168.1.1", "192.168.1.254"}
	getIpForwardTable2 = func(_ uint16, table **windows.MibIpForwardTable2) error {
		*table = forwardTable(
			forwardRow(12, 0, "0.0.0.0", "192.168.1.254", 0),
			forwardRow(12, 0, "0.0.0.0", "192.168.1.200", 9),
		)
		return nil
	}
	readGatewayMetrics(list)
	if _, known := list[0].GatewayMetrics["192.168.1.200"]; known {
		t.Error("unlisted gateway leaked into the adapter's metrics")
	}
	if v, known := list[0].GatewayMetrics["192.168.1.1"]; known {
		t.Errorf("a gateway without a default route read as %d", v)
	}
	if v, known := list[0].GatewayMetrics["192.168.1.254"]; !known || v != 0 {
		t.Errorf("a 0 metric = %d known %v, want 0 known", v, known)
	}
	// A failing read leaves everything unknown.
	for i := range list {
		list[i].GatewayMetrics = map[string]int{"x": 1}
	}
	getIpForwardTable2 = func(uint16, **windows.MibIpForwardTable2) error { return errors.New("down") }
	readGatewayMetrics(list)
	for i := range list {
		if list[i].GatewayMetrics != nil {
			t.Errorf("a failed read left adapter %d with %v", i, list[i].GatewayMetrics)
		}
	}
}

// TestDecorateFillsEveryReadingInProcess: the decoration List applies reads
// the interface metric per adapter, the route table once, and the DNS source
// per adapter through the injected readers — nothing else.
func TestDecorateFillsEveryReadingInProcess(t *testing.T) {
	defer func(prevRow func(uint32) (windows.MibIpInterfaceRow, error), prevGet func(uint16, **windows.MibIpForwardTable2) error, prevFree func(unsafe.Pointer), prevDNS func(string, []string) DNSConfig) {
		readIpInterfaceEntry, getIpForwardTable2, freeMibTable, readInterfaceDNS = prevRow, prevGet, prevFree, prevDNS
	}(readIpInterfaceEntry, getIpForwardTable2, freeMibTable, readInterfaceDNS)
	freeMibTable = func(unsafe.Pointer) {}
	reads := 0
	getIpForwardTable2 = func(_ uint16, table **windows.MibIpForwardTable2) error {
		reads++
		*table = forwardTable(forwardRow(12, 0, "0.0.0.0", "192.168.1.1", 25), forwardRow(22, 0, "0.0.0.0", "10.0.0.1", 50))
		return nil
	}
	readIpInterfaceEntry = func(index uint32) (windows.MibIpInterfaceRow, error) {
		if index == 99 {
			return windows.MibIpInterfaceRow{}, windows.ERROR_NOT_FOUND
		}
		return windows.MibIpInterfaceRow{InterfaceIndex: index, Metric: 5, UseAutomaticMetric: 1}, nil
	}
	readInterfaceDNS = func(guid string, effective []string) DNSConfig {
		switch guid {
		case "{a}":
			return DNSConfig{Mode: model.ModeManual, Servers: []string{"1.1.1.1"}}
		case "{b}":
			return DNSConfig{Mode: model.ModeAuto, Servers: effective}
		}
		return DNSConfig{}
	}
	list := []Adapter{
		{GUID: "{a}", Name: "以太网", Index: 12, Gateways: []string{"192.168.1.1"}, DNS: []string{"1.1.1.1"}},
		{GUID: "{b}", Name: "WLAN", Index: 22, Gateways: []string{"10.0.0.1"}, DNS: []string{"172.20.10.1"}},
		{GUID: "{c}", Name: "VPN", Index: 99},
	}
	decorate(list)
	if reads != 1 {
		t.Errorf("route table read %d times", reads)
	}
	if list[0].InterfaceMetric != (InterfaceMetric{Value: 5, Automatic: Yes, Read: true}) || !mapsEqual(list[0].GatewayMetrics, map[string]int{"192.168.1.1": 25}) {
		t.Errorf("以太网: metric %+v gateways %v — the interface metric 5 and the route metric 25 are different numbers", list[0].InterfaceMetric, list[0].GatewayMetrics)
	}
	if list[0].DNSMode.Mode != model.ModeManual || !slices.Equal(list[0].DNSMode.Servers, []string{"1.1.1.1"}) {
		t.Errorf("以太网 dns = %+v", list[0].DNSMode)
	}
	if list[1].DNSMode.Mode != model.ModeAuto || list[1].GatewayMetrics["10.0.0.1"] != 50 {
		t.Errorf("WLAN: dns %+v gateways %v", list[1].DNSMode, list[1].GatewayMetrics)
	}
	if list[2].DNSMode.Known() || list[2].GatewayMetrics != nil || list[2].InterfaceMetric.Read {
		t.Errorf("unread adapter = dns %+v gateways %v metric %+v", list[2].DNSMode, list[2].GatewayMetrics, list[2].InterfaceMetric)
	}
}

// 只读检查仅输出计数，不打印接口名称、GUID、地址或 DNS。
func TestLiveListCarriesGatewayMetricsAndDNS(t *testing.T) {
	if os.Getenv("NETSHIFT_LIVE") != "1" {
		t.Skip("set NETSHIFT_LIVE to read this machine's route metrics and DNS sources")
	}
	old := readIpInterfaceEntry
	calls := 0
	readIpInterfaceEntry = func(index uint32) (windows.MibIpInterfaceRow, error) {
		calls++
		return old(index)
	}
	defer func() { readIpInterfaceEntry = old }()
	list, err := List()
	if err != nil {
		t.Fatalf("List failed: %T", err)
	}
	if len(list) == 0 {
		t.Skip("no adapters to read")
	}
	if calls != len(list) {
		t.Errorf("interface metric reads=%d, want %d", calls, len(list))
	}
	known, metrics, gateways := 0, 0, 0
	for _, ad := range list {
		if ad.InterfaceMetric.Read {
			metrics++
		}
		if ad.DNSMode.Known() {
			known++
		}
		gateways += len(ad.GatewayMetrics)
		for gw := range ad.GatewayMetrics {
			if !slices.Contains(ad.Gateways, gw) {
				t.Error("metric for an unlisted gateway")
			}
		}
		if ad.DNSMode.Mode != model.ModeAuto && ad.DNSMode.Mode != model.ModeManual && ad.DNSMode.Mode != model.ModeLegacy {
			t.Error("invalid DNS mode")
		}
		if ad.DNSMode.Mode == model.ModeManual && len(ad.DNSMode.Servers) == 0 {
			t.Error("manual DNS without registry server values")
		}
	}
	t.Logf("adapters=%d interface_metrics=%d gateway_metrics=%d known_dns_modes=%d", len(list), metrics, gateways, known)
}

// TestFillDNSModesUsesTheGUID: each adapter's source is read for its own GUID
// with its own servers; an adapter without a GUID stays unknown.
func TestFillDNSModesUsesTheGUID(t *testing.T) {
	defer func(prev func(string, []string) DNSConfig) { readInterfaceDNS = prev }(readInterfaceDNS)
	asked := map[string][]string{}
	readInterfaceDNS = func(guid string, effective []string) DNSConfig {
		asked[guid] = effective
		return DNSConfig{Mode: model.ModeAuto, Servers: effective}
	}
	list := []Adapter{{GUID: "{a}", DNS: []string{"1.1.1.1"}}, {GUID: ""}, {GUID: "{c}"}}
	fillDNSModes(list)
	if len(asked) != 2 || !slices.Equal(asked["{a}"], []string{"1.1.1.1"}) {
		t.Errorf("asked = %v", asked)
	}
	if list[0].DNSMode.Mode != model.ModeAuto || list[1].DNSMode.Known() {
		t.Errorf("dns modes = %+v %+v", list[0].DNSMode, list[1].DNSMode)
	}
}
