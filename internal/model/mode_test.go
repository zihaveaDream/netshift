package model

import (
	"strings"
	"testing"
)

// TestLegacyProfileResolvesToOldBehaviour pins what a file from before the
// modes existed means: DHCP sets both address and DNS automatically, whatever
// DNS values the record still carries; a static record sets its address, and
// its DNS list when it has one, or leaves DNS to DHCP when it has none.
func TestLegacyProfileResolvesToOldBehaviour(t *testing.T) {
	cases := []struct {
		name              string
		profile           Profile
		wantAddr, wantDNS Mode
	}{
		{"dhcp", Profile{DHCP: true}, ModeAuto, ModeAuto},
		{"dhcp with residual dns", Profile{DHCP: true, DNS: []string{"1.1.1.1"}}, ModeAuto, ModeAuto},
		{"static with dns", Profile{IPv4: []string{"10.0.0.1"}, Masks: []string{"255.0.0.0"}, DNS: []string{"1.1.1.1", "8.8.8.8"}}, ModeManual, ModeManual},
		{"static without dns", Profile{IPv4: []string{"10.0.0.1"}, Masks: []string{"255.0.0.0"}}, ModeManual, ModeAuto},
		{"empty record", Profile{}, ModeManual, ModeAuto},
	}
	for _, tc := range cases {
		if got := tc.profile.EffectiveAddressMode(); got != tc.wantAddr {
			t.Errorf("%s: address mode = %q, want %q", tc.name, got, tc.wantAddr)
		}
		if got := tc.profile.EffectiveDNSMode(); got != tc.wantDNS {
			t.Errorf("%s: dns mode = %q, want %q", tc.name, got, tc.wantDNS)
		}
		if !tc.profile.AppliesDNS() || !tc.profile.AppliesAddress() || tc.profile.AppliesMetric() {
			t.Errorf("%s: a legacy record applies address and DNS and no metric", tc.name)
		}
	}
}

// TestRecordedModesWinOverTheLists: a recorded mode decides even when the
// lists say otherwise — DHCP with manual DNS, automatic DNS with servers
// recorded, a kept address with a list present.
func TestRecordedModesWinOverTheLists(t *testing.T) {
	p := Profile{DHCP: true, AddressMode: ModeAuto, DNSMode: ModeManual, DNS: []string{"1.1.1.1"}}
	if p.EffectiveAddressMode() != ModeAuto || p.EffectiveDNSMode() != ModeManual {
		t.Errorf("dhcp with manual dns: %q %q", p.EffectiveAddressMode(), p.EffectiveDNSMode())
	}
	p = Profile{DHCP: false, AddressMode: ModeManual, IPv4: []string{"10.0.0.1"}, Masks: []string{"255.0.0.0"}, DNSMode: ModeAuto, DNS: []string{"1.1.1.1"}}
	if p.EffectiveDNSMode() != ModeAuto {
		t.Error("automatic dns with servers recorded must stay automatic")
	}
	p = Profile{Name: "x", DHCP: false, AddressMode: ModeKeep, IPv4: []string{"10.0.0.1"}, Masks: []string{"255.0.0.0"}, DNSMode: ModeKeep}
	if p.AppliesAddress() || p.AppliesDNS() {
		t.Error("kept address and DNS must not apply")
	}
	if err := p.Validate(); err != nil {
		t.Errorf("a kept address needs no list: %v", err)
	}
	// Manual DNS with no server is a valid record: it means no servers.
	p = Profile{DHCP: false, AddressMode: ModeKeep, DNSMode: ModeManual}
	if p.EffectiveDNSMode() != ModeManual || !p.AppliesDNS() {
		t.Error("manual dns with an empty list is manual, not automatic")
	}
}

// TestMetricSetting: automatic and manual apply, keep and legacy do not; a
// manual value is bounded.
func TestMetricSetting(t *testing.T) {
	for _, tc := range []struct {
		setting MetricSetting
		applies bool
	}{
		{MetricSetting{Mode: ModeAuto}, true},
		{MetricSetting{Mode: ModeManual, Value: 10}, true},
		{MetricSetting{Mode: ModeKeep}, false},
		{MetricSetting{}, false},
	} {
		if got := tc.setting.Effective() != ModeKeep; got != tc.applies {
			t.Errorf("%+v applies = %v", tc.setting, got)
		}
	}
	if err := (MetricSetting{Mode: ModeManual}).Validate(); err == nil || !strings.Contains(err.Error(), "接口跃点数应在 1..9999") {
		t.Errorf("manual metric without a value: %v", err)
	}
	if err := (MetricSetting{Mode: ModeManual, Value: 10000}).Validate(); err == nil {
		t.Error("manual metric over 9999 accepted")
	}
	if err := (MetricSetting{Mode: ModeManual, Value: 1}).Validate(); err != nil {
		t.Errorf("manual metric 1: %v", err)
	}
	if err := (MetricSetting{Mode: "sometimes"}).Validate(); err == nil {
		t.Error("an unknown metric mode accepted")
	}
	if err := (Profile{Name: "x", AddressMode: "sometimes"}).Validate(); err == nil || !strings.Contains(err.Error(), "地址模式") {
		t.Errorf("unknown address mode: %v", err)
	}
	if err := (Profile{Name: "x", DNSMode: "sometimes"}).Validate(); err == nil || !strings.Contains(err.Error(), "DNS 模式") {
		t.Errorf("unknown dns mode: %v", err)
	}
	p := Profile{InterfaceMetric: MetricSetting{Mode: ModeManual, Value: 7}}
	if !p.AppliesMetric() {
		t.Error("a manual metric applies")
	}
}

// TestValidateFollowsTheAddressMode: the address list is checked only when
// the address is set to manual, for recorded and legacy records alike.
func TestValidateFollowsTheAddressMode(t *testing.T) {
	bad := []string{"10.0.0.300"}
	if err := (Profile{Name: "x", DHCP: false, IPv4: bad, Masks: []string{"255.0.0.0"}}).Validate(); err == nil {
		t.Error("legacy static record with a bad address accepted")
	}
	if err := (Profile{Name: "x", DHCP: true, IPv4: bad, Masks: []string{"255.0.0.0"}}).Validate(); err != nil {
		t.Errorf("legacy dhcp record with a stale address list must not be checked: %v", err)
	}
	if err := (Profile{Name: "x", AddressMode: ModeKeep, IPv4: bad, Masks: []string{"255.0.0.0"}}).Validate(); err != nil {
		t.Errorf("kept address must not be checked: %v", err)
	}
	if err := (Profile{Name: "x", AddressMode: ModeManual}).Validate(); err == nil || err.Error() != "请填写 IP 地址" {
		t.Errorf("manual address without a list: %v", err)
	}
	if err := (Profile{Name: "x", AddressMode: ModeAuto, DNS: []string{"bad"}}).Validate(); err == nil || !strings.Contains(err.Error(), "DNS") {
		t.Errorf("a bad recorded DNS server is reported whatever the mode: %v", err)
	}
}
