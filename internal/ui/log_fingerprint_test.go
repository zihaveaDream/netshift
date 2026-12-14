package ui

import (
	"testing"

	"netshift/internal/netcfg"
)

// TestAdapterFingerprintSeesMiddleAdapterChange guards the refresh fingerprint
// against a head-tail sampling shortcut: changing only a middle adapter's
// address/DNS/status must change the fingerprint, so a refresh is not missed.
func TestAdapterFingerprintSeesMiddleAdapterChange(t *testing.T) {
	list := []netcfg.Adapter{
		{Name: "以太网", GUID: "g1", Index: 1, Up: true, DHCP: true, IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}, DNS: []string{"223.5.5.5"}},
		{Name: "WLAN", GUID: "g2", Index: 2, Up: true, DHCP: true, IPv4: []string{"10.0.0.10"}, Masks: []string{"255.255.255.0"}, DNS: []string{"223.5.5.5"}},
		{Name: "以太网 2", GUID: "g3", Index: 3, Up: true, DHCP: false, IPv4: []string{"172.16.0.10"}, Masks: []string{"255.255.255.0"}, DNS: []string{"223.5.5.5"}},
	}
	before := adapterFingerprint(list)
	// Head and tail are unchanged; only the middle adapter changes.
	changed := append([]netcfg.Adapter(nil), list...)
	changed[1].IPv4 = []string{"10.0.0.11"}
	if after := adapterFingerprint(changed); after == before {
		t.Fatal("fingerprint missed a middle adapter address change")
	}
	changed = append([]netcfg.Adapter(nil), list...)
	changed[1].DNS = []string{"114.114.114.114"}
	if after := adapterFingerprint(changed); after == before {
		t.Fatal("fingerprint missed a middle adapter DNS change")
	}
	changed = append([]netcfg.Adapter(nil), list...)
	changed[1].Up = false
	if after := adapterFingerprint(changed); after == before {
		t.Fatal("fingerprint missed a middle adapter link change")
	}
	// An identical list keeps the same fingerprint (no false refresh).
	same := append([]netcfg.Adapter(nil), list...)
	if after := adapterFingerprint(same); after != before {
		t.Fatal("identical adapter list changed the fingerprint")
	}
}
