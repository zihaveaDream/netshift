//go:build windows

package netcfg

import (
	"os"
	"testing"
)

// TestLiveAdapters prints what the machine reports. It is skipped unless
// NETSHIFT_LIVE=1, so `go test ./...` stays offline and read-only; run it with
//
//	$env:NETSHIFT_LIVE='1'; go test -count=1 -run TestLiveAdapters -v ./internal/netcfg
//
// Each line carries the classification (Category, TypeLabel, VirtualOrVPN)
// and the list comes out in SortAdapters order, so a real machine's virtual
// and VPN adapters can be checked against what the main window will show.
func TestLiveAdapters(t *testing.T) {
	if os.Getenv("NETSHIFT_LIVE") != "1" {
		t.Skip("set NETSHIFT_LIVE=1 to read the machine's adapters")
	}
	list, err := List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for i, a := range list {
		t.Logf("#%d name=%q desc=%q guid=%s index=%d up=%v dhcp=%v mac=%s",
			i+1, a.Name, a.Description, a.GUID, a.Index, a.Up, a.DHCP, a.MAC)
		t.Logf("    ifType=%d category=%s typeLabel=%q virtualOrVPN=%v physical=%v",
			a.IfType, a.Category, a.TypeLabel(), a.VirtualOrVPN, a.IsPhysical())
		t.Logf("    IPv4=%v Masks=%v Gateways=%v DNS=%v label=%q",
			a.IPv4, a.Masks, a.Gateways, a.DNS, a.Label())
		if a.Index <= 0 {
			t.Errorf("%s has no interface index", a.Name)
		}
		if a.VirtualOrVPN != a.IsVirtualOrVPN() {
			t.Errorf("%s: VirtualOrVPN flag %v disagrees with category %v", a.Name, a.VirtualOrVPN, a.Category)
		}
		if a.IfType == 71 && a.Category == CategoryEthernet {
			t.Errorf("%s: IfType 71 was not classified", a.Name)
		}
	}
	visible, hidden := FilterAdapters(list, false)
	t.Logf("default view: %d shown, %d virtual/VPN hidden, fallback=%v",
		len(visible), hidden, hidden > 0 && len(visible) == len(list))
	if len(list) == 0 {
		t.Skip("this machine reports no adapters (offline VM?)")
	}
}
