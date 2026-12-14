package model

import "fmt"

// Mode says what applying a profile does with one setting — its address, its
// DNS servers, its interface metric: obtain it automatically, set it to the
// values the profile holds, or leave it as it is. The zero value, ModeLegacy,
// defers to the older fields so a file written before the modes existed
// behaves as it did: the address follows DHCP, the DNS servers follow DHCP
// and the DNS list.
type Mode string

const (
	ModeLegacy Mode = ""       // not recorded: resolve from DHCP and the lists
	ModeAuto   Mode = "auto"   // obtain automatically
	ModeManual Mode = "manual" // set to the recorded values
	ModeKeep   Mode = "keep"   // leave the system's current value alone
)

// IsKnown reports whether m is one of the recorded modes (anything but
// ModeLegacy); a value from a newer file that this version does not know is
// not known either.
func (m Mode) IsKnown() bool {
	switch m {
	case ModeAuto, ModeManual, ModeKeep:
		return true
	}
	return false
}

// String names the mode the way the file keeps it.
func (m Mode) String() string { return string(m) }

// MetricSetting is the interface metric a profile asks for: automatic, a
// fixed value, kept, or legacy — not part of the profile at all, which leaves
// the metric to whatever else applies it. Value is only read for ModeManual.
type MetricSetting struct {
	Mode  Mode
	Value int
}

// Effective resolves the metric setting: legacy and keep both mean "not
// applied by this profile".
func (m MetricSetting) Effective() Mode {
	if m.Mode == ModeManual || m.Mode == ModeAuto {
		return m.Mode
	}
	return ModeKeep
}

// Validate reports the first problem with the metric setting.
func (m MetricSetting) Validate() error {
	if m.Mode == ModeManual && (m.Value < 1 || m.Value > 9999) {
		return fmt.Errorf("接口跃点数应在 1..9999 之间：%d", m.Value)
	}
	if m.Mode != ModeLegacy && !m.Mode.IsKnown() {
		return fmt.Errorf("未知的接口跃点模式：%s", m.Mode)
	}
	return nil
}

// EffectiveAddressMode is the address mode a profile applies: the recorded
// one, or for a profile written before modes existed, automatic when DHCP is
// set and manual otherwise.
func (p Profile) EffectiveAddressMode() Mode {
	if p.AddressMode.IsKnown() {
		return p.AddressMode
	}
	if p.DHCP {
		return ModeAuto
	}
	return ModeManual
}

// EffectiveDNSMode is the DNS mode a profile applies. A recorded mode wins.
// A profile from before the modes existed keeps the behaviour it had: with
// DHCP the DNS servers came from DHCP — whatever DNS values the record
// carries are not switched on — and with a static address the recorded list
// was set, or DNS was left to DHCP when the list was empty.
func (p Profile) EffectiveDNSMode() Mode {
	if p.DNSMode.IsKnown() {
		return p.DNSMode
	}
	if p.DHCP || len(p.DNS) == 0 {
		return ModeAuto
	}
	return ModeManual
}

// EffectiveMetric is the interface metric the profile applies, or ModeKeep
// when it carries none (legacy included).
func (p Profile) EffectiveMetric() Mode { return p.InterfaceMetric.Effective() }

// AppliesAddress reports whether applying p sets the adapter's address.
func (p Profile) AppliesAddress() bool {
	return p.EffectiveAddressMode() != ModeKeep
}

// AppliesDNS reports whether applying p sets the adapter's DNS servers.
func (p Profile) AppliesDNS() bool { return p.EffectiveDNSMode() != ModeKeep }

// AppliesMetric reports whether applying p sets the adapter's interface metric.
func (p Profile) AppliesMetric() bool { return p.EffectiveMetric() != ModeKeep }
