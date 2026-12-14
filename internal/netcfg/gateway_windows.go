//go:build windows

package netcfg

import (
	"fmt"
	"net"
	"unsafe"

	"golang.org/x/sys/windows"
)

// getIpForwardTable2 and freeMibTable wrap the IP Helper API calls so tests
// can hand out a table built in memory and count the releases.
var (
	getIpForwardTable2 = func(family uint16, table **windows.MibIpForwardTable2) error {
		return windows.GetIpForwardTable2(family, table)
	}
	freeMibTable = func(memory unsafe.Pointer) { windows.FreeMibTable(memory) }
)

// readForwardRows reads the machine's IPv4 route table once, through
// GetIpForwardTable2, copies its rows and frees the table before returning:
// in process, read-only, nothing started. A nil slice means no route was
// read; the error says why.
func readForwardRows() ([]windows.MibIpForwardRow2, error) {
	var table *windows.MibIpForwardTable2
	if err := getIpForwardTable2(windows.AF_INET, &table); err != nil {
		return nil, fmt.Errorf("GetIpForwardTable2：%w", err)
	}
	if table == nil {
		return nil, nil
	}
	// The rows live in the table's memory: copy them out before it is freed.
	rows := append([]windows.MibIpForwardRow2(nil), table.Rows()...)
	freeMibTable(unsafe.Pointer(table))
	return rows, nil
}

// readGatewayMetrics fills each adapter's GatewayMetrics from one read of
// the IPv4 route table: for every gateway, the metric of the default route
// through it on that adapter. The table is read at most once however many
// adapters there are. A read that fails, or an adapter without exactly one
// agreeing default route per gateway, leaves that map unknown (nil) — any
// earlier map is dropped, so a value that is not known now never lingers.
func readGatewayMetrics(list []Adapter) {
	byIndex, _ := readForwardRowsMetrics()
	for i := range list {
		ad := &list[i]
		ad.GatewayMetrics = nil
		metrics := byIndex[ad.Index]
		// 两次系统查询之间路由可能变化，仅采用这张网卡列出的网关。
		for _, gw := range ad.Gateways {
			if value, ok := metrics[gw]; ok {
				if ad.GatewayMetrics == nil {
					ad.GatewayMetrics = make(map[string]int)
				}
				ad.GatewayMetrics[gw] = value
			}
		}
	}
}

// readForwardRowsMetrics reads the route table once and reduces it to the
// per-interface gateway metrics; a failed read gives no metrics.
func readForwardRowsMetrics() (map[int]map[string]int, error) {
	rows, err := readForwardRows()
	if err != nil {
		return nil, err
	}
	return gatewayMetricsFromRows(rows), nil
}

// gatewayMetricsFromRows maps, per interface index, each default route's
// next hop to the route's own metric. Only IPv4 default routes count
// (prefix length 0 on 0.0.0.0); a next hop of 0.0.0.0 is an on-link route
// with no gateway. A next hop with several default routes on one interface
// that disagree on the metric is left out — a conflict is not guessed — while
// duplicates that agree count once. The metric is the route's, which Windows
// adds to the interface metric; the two are different numbers and this
// never reads or returns the interface metric.
func gatewayMetricsFromRows(rows []windows.MibIpForwardRow2) map[int]map[string]int {
	type route struct {
		index int
		hop   string
	}
	metric := map[route]int{}
	conflict := map[route]bool{}
	for _, row := range rows {
		if !isDefaultRouteV4(row) {
			continue
		}
		hop, ok := ipv4OfSockaddr(row.NextHop)
		if !ok || hop == "0.0.0.0" {
			continue
		}
		r := route{int(row.InterfaceIndex), hop}
		if prev, seen := metric[r]; seen {
			if prev != int(row.Metric) {
				conflict[r] = true
			}
			continue
		}
		metric[r] = int(row.Metric)
	}
	out := map[int]map[string]int{}
	for r, m := range metric {
		if conflict[r] {
			continue
		}
		if out[r.index] == nil {
			out[r.index] = map[string]int{}
		}
		out[r.index][r.hop] = m
	}
	return out
}

// isDefaultRouteV4 reports whether row is an IPv4 default route: the
// destination is the whole address space, 0.0.0.0/0.
func isDefaultRouteV4(row windows.MibIpForwardRow2) bool {
	if row.DestinationPrefix.Prefix.Family != windows.AF_INET || row.DestinationPrefix.PrefixLength != 0 {
		return false
	}
	addr, ok := ipv4OfSockaddr(row.DestinationPrefix.Prefix)
	return ok && addr == "0.0.0.0"
}

// ipv4OfSockaddr reads the IPv4 address of a sockaddr the route table
// carries, the way x/sys reads a socket address: through the IPv4 layout
// when the family says so. ok is false for anything else.
func ipv4OfSockaddr(sa windows.RawSockaddrInet) (string, bool) {
	if sa.Family != windows.AF_INET {
		return "", false
	}
	in4 := (*windows.RawSockaddrInet4)(unsafe.Pointer(&sa))
	return net.IP(in4.Addr[:]).String(), true
}
