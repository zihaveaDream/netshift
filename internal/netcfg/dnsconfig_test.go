package netcfg

import (
	"slices"
	"testing"

	"netshift/internal/model"
)

// TestDNSConfigFromValues: the DNS source follows the interface's
// configuration, not whether server addresses happen to exist — DHCP with
// servers set by hand is manual, a static address with servers DHCP
// delivered and in effect is automatic, and anything the configuration does
// not settle is unknown.
func TestDNSConfigFromValues(t *testing.T) {
	cases := []struct {
		name           string
		enableDHCP     int64
		nameServer     string
		dhcpNameServer string
		effective      []string
		wantMode       model.Mode
		wantServers    []string
	}{
		{"dhcp with servers set by hand", 1, "10.130.2.17,114.114.114.114", "172.20.10.1", []string{"10.130.2.17", "114.114.114.114"}, model.ModeManual, []string{"10.130.2.17", "114.114.114.114"}},
		{"static with servers set by hand", 0, "1.1.1.1", "", []string{"1.1.1.1"}, model.ModeManual, []string{"1.1.1.1"}},
		{"dhcp, nothing set by hand", 1, "", "172.20.10.1", []string{"172.20.10.1"}, model.ModeAuto, []string{"172.20.10.1"}},
		{"dhcp, no lease yet", 1, "", "", nil, model.ModeAuto, nil},
		{"static, dhcp delivered and in effect", 0, "", "172.20.10.1,114.114.114.114", []string{"114.114.114.114", "172.20.10.1"}, model.ModeAuto, []string{"172.20.10.1", "114.114.114.114"}},
		{"static, stale dhcp list not in effect", 0, "", "10.0.0.53", []string{"1.1.1.1"}, model.ModeLegacy, nil},
		{"static, nothing configured", 0, "", "", nil, model.ModeLegacy, nil},
		{"static with servers in effect but no dhcp record", 0, "", "", []string{"1.1.1.1"}, model.ModeLegacy, nil},
		{"static, dhcp list only partly in effect", 0, "", "10.0.0.53,10.0.0.54", []string{"10.0.0.53"}, model.ModeLegacy, nil},
		{"enabledhcp absent, servers set by hand", -1, "1.1.1.1", "", []string{"1.1.1.1"}, model.ModeManual, []string{"1.1.1.1"}},
		{"enabledhcp absent, dhcp list in effect", -1, "", "10.0.0.53", []string{"10.0.0.53"}, model.ModeAuto, []string{"10.0.0.53"}},
		{"enabledhcp absent, nothing", -1, "", "", []string{"1.1.1.1"}, model.ModeLegacy, nil},
		{"garbage tokens among the servers", 1, " 1.1.1.1 , not-an-address ,8.8.8.8", "", nil, model.ModeManual, []string{"1.1.1.1", "8.8.8.8"}},
		{"dhcp enabled as 2 is not enabled", 2, "", "10.0.0.53", []string{"10.0.0.53"}, model.ModeAuto, []string{"10.0.0.53"}},
	}
	for _, tc := range cases {
		got := dnsConfigFromValues(tc.enableDHCP, tc.nameServer, tc.dhcpNameServer, tc.effective)
		if got.Mode != tc.wantMode || !slices.Equal(got.Servers, tc.wantServers) {
			t.Errorf("%s: = %+v, want mode %q servers %v", tc.name, got, tc.wantMode, tc.wantServers)
		}
		if tc.wantMode == model.ModeLegacy && got.Known() {
			t.Errorf("%s: an unknown source reported as known", tc.name)
		}
	}
}

// TestSameServers: order apart, only addresses count, equal length needed.
func TestSameServers(t *testing.T) {
	if sameServers([]string{"192.0.2.1", "192.0.2.2"}, []string{"192.0.2.1", "192.0.2.1"}) {
		t.Error("duplicate effective server masked a missing server")
	}
	if !sameServers([]string{"1.1.1.1", "8.8.8.8"}, []string{"8.8.8.8", "1.1.1.1"}) {
		t.Error("order must not matter")
	}
	if sameServers([]string{"1.1.1.1"}, []string{"1.1.1.1", "8.8.8.8"}) {
		t.Error("a different count passed")
	}
	if !sameServers([]string{"1.1.1.1", "junk"}, []string{" 1.1.1.1 "}) {
		t.Error("non-addresses must be ignored")
	}
	if sameServers(nil, nil) {
		t.Error("two empty lists are no confirmation")
	}
}
