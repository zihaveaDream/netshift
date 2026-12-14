package ui

import (
	"fmt"
	"strconv"
	"strings"

	"netshift/internal/model"
)

// The presets editor edits a complete profile, not the simplified form the
// main window shows. Pre.Draft is the profile as it was loaded — its adapter,
// usage and update time carry over to the next save — and Pre.IPs, Pre.GWs
// and Pre.DNS hold every address, gateway and DNS server of the profile as
// rows. The basic form (Pre.Edit) shows and edits the first of them, so a
// profile with three addresses keeps the two the form has no field for. The
// form and the first rows are two views of the same entry: pushAddress,
// pushGateway and pushDNS write the form into the rows as the user types
// there, pullFirstToForm writes the rows back after a list edit, and
// commitEditor folds both into the draft a save persists.

// profileRows splits p into the editor's rows: one per address with its mask,
// one per gateway with its metric as text (blank for automatic), one per DNS
// server.
func profileRows(p model.Profile) (ips, gws, dns []AddressRow) {
	for i, ip := range p.IPv4 {
		mask := ""
		if i < len(p.Masks) {
			mask = p.Masks[i]
		}
		ips = append(ips, AddressRow{Value: ip, Mask: mask})
	}
	for _, g := range p.Gateways {
		gws = append(gws, AddressRow{Value: g.Addr, Metric: gatewayMetricText(g.Metric)})
	}
	for _, d := range p.DNS {
		dns = append(dns, AddressRow{Value: d})
	}
	return ips, gws, dns
}

// gatewayMetricText is the metric column of a gateway row: blank means the
// system decides, as in the advanced options.
func gatewayMetricText(metric int) string {
	if metric <= 0 {
		return ""
	}
	return strconv.Itoa(metric)
}

// loadAdvancedFromProfile seeds the main window's advanced tables with every
// address, gateway and DNS server of p, so the main window shows the whole
// configuration a loaded or applied profile holds, not only its first entries,
// and puts the metric page on the profile's interface metric — keep for a
// profile that carries none.
func (a *App) loadAdvancedFromProfile(p model.Profile) {
	a.Adv.IPs, a.Adv.GWs, a.Adv.DNS = profileRows(p)
	a.setAdvancedMetric(p.InterfaceMetric)
}

// writeFirstRow returns list with row as its first entry: the first entry
// gives way, a list without entries gets the row unless it is blank, and the
// entries after stay. keepMetric carries the first gateway's metric over to
// the new address, as the basic form shows no metric.
func writeFirstRow(list []AddressRow, row AddressRow, keepMetric bool) []AddressRow {
	if len(list) == 0 {
		if strings.TrimSpace(row.Value) == "" && strings.TrimSpace(row.Mask) == "" {
			return nil
		}
		return []AddressRow{row}
	}
	out := append([]AddressRow(nil), list...)
	if keepMetric {
		row.Metric = out[0].Metric
	}
	out[0] = row
	return out
}

// writeFirstTwo returns list with d1 and d2 as its first two entries and the
// entries after them. Both keep their slot even when blank, so a server typed
// into the second field while the first is empty stays the second entry; a
// blank row is skipped when the profile is built, and a list without entries
// gets only the rows that are set.
func writeFirstTwo(list []AddressRow, d1, d2 string) []AddressRow {
	if len(list) == 0 {
		var out []AddressRow
		if d1 != "" || d2 != "" {
			out = append(out, AddressRow{Value: d1})
		}
		if d2 != "" {
			out = append(out, AddressRow{Value: d2})
		}
		return out
	}
	out := make([]AddressRow, 0, 2+len(list)-min(2, len(list)))
	out = append(out, AddressRow{Value: d1}, AddressRow{Value: d2})
	return append(out, list[min(2, len(list)):]...)
}

// pushAddress writes the form's address and mask into the first address row.
func (a *App) pushAddress() {
	a.Pre.IPs = writeFirstRow(a.Pre.IPs, AddressRow{Value: a.Pre.Edit.IP, Mask: a.Pre.Edit.Mask}, false)
}

// pushGateway writes the form's gateway into the first gateway row, which
// keeps its metric.
func (a *App) pushGateway() {
	a.Pre.GWs = writeFirstRow(a.Pre.GWs, AddressRow{Value: a.Pre.Edit.Gateway}, true)
}

// pushDNS writes the form's two DNS servers into the first two DNS rows.
func (a *App) pushDNS() {
	a.Pre.DNS = writeFirstTwo(a.Pre.DNS, a.Pre.Edit.DNS1, a.Pre.Edit.DNS2)
}

// pullFirstToForm copies the first rows of the lists into the basic form
// after a list edit added, moved or removed them: the form shows the first
// address, the first gateway and the first two DNS servers, and must follow.
func (a *App) pullFirstToForm() {
	a.Pre.Edit.IP, a.Pre.Edit.Mask = "", ""
	if len(a.Pre.IPs) > 0 {
		a.Pre.Edit.IP, a.Pre.Edit.Mask = a.Pre.IPs[0].Value, a.Pre.IPs[0].Mask
	}
	a.Pre.Edit.Gateway = ""
	if len(a.Pre.GWs) > 0 {
		a.Pre.Edit.Gateway = a.Pre.GWs[0].Value
	}
	a.Pre.Edit.DNS1, a.Pre.Edit.DNS2 = "", ""
	if len(a.Pre.DNS) > 0 {
		a.Pre.Edit.DNS1 = a.Pre.DNS[0].Value
	}
	if len(a.Pre.DNS) > 1 {
		a.Pre.Edit.DNS2 = a.Pre.DNS[1].Value
	}
}

// commitEditor folds the basic form into the rows and rebuilds the draft from
// them, so the draft is the whole profile the editor shows: the form's
// address, gateway and DNS servers as the first rows (with the address
// automatic or kept the address and gateway are disabled, so the rows stay as
// they are), the rows after them as the additional entries, blank rows left
// out. The address mode and DNS choice are recorded on the draft; a DNS
// choice the form does not carry resolves as the old records did. The draft
// keeps the adapter, usage, update time and interface metric it was loaded
// with; a draft that is not a saved profile takes the selected adapter. A
// gateway whose metric text is not a number in 0..9999 is an error.
func (a *App) commitEditor() error {
	pre := &a.Pre
	if pre.Edit.Mode == formAddressManual {
		a.pushAddress()
		a.pushGateway()
	}
	a.pushDNS()

	p := pre.Draft.Clone()
	p.Name, p.Location = strings.TrimSpace(pre.Name), strings.TrimSpace(pre.Location)
	p.DHCP = pre.Edit.Mode == formAddressAuto
	p.AddressMode = addressMode(pre.Edit.Mode)
	p.DNSMode = pre.Edit.DNSMode
	if !p.DNSMode.IsKnown() {
		legacy := model.Profile{DHCP: p.DHCP}
		for _, r := range pre.DNS {
			if v := strings.TrimSpace(r.Value); v != "" {
				legacy.DNS = append(legacy.DNS, v)
			}
		}
		p.DNSMode = legacy.EffectiveDNSMode()
	}
	// The interface metric comes from the editor's radios and its value; a
	// value that does not parse is left for Validate to report by name.
	if p.InterfaceMetric.Mode == model.ModeManual {
		p.InterfaceMetric.Value = 0
		if v, err := strconv.Atoi(strings.TrimSpace(pre.MetricValue)); err == nil {
			p.InterfaceMetric.Value = v
		}
	}
	p.IPv4, p.Masks = nil, nil
	for _, r := range pre.IPs {
		if v := strings.TrimSpace(r.Value); v != "" {
			p.IPv4 = append(p.IPv4, v)
			p.Masks = append(p.Masks, strings.TrimSpace(r.Mask))
		}
	}
	p.Gateways = nil
	for _, r := range pre.GWs {
		v := strings.TrimSpace(r.Value)
		if v == "" {
			continue
		}
		metric, err := parseMetricText(r.Metric, v)
		if err != nil {
			return err
		}
		p.Gateways = append(p.Gateways, model.Gateway{Addr: v, Metric: metric})
	}
	p.DNS = nil
	for _, r := range pre.DNS {
		if v := strings.TrimSpace(r.Value); v != "" {
			p.DNS = append(p.DNS, v)
		}
	}
	p.Computer = strings.TrimSpace(pre.Edit.Computer)
	p.Workgroup = strings.TrimSpace(pre.Edit.Workgroup)
	p.MAC = strings.TrimSpace(pre.Edit.MAC)
	if pre.EditingOld == "" && p.Adapter == "" {
		p.Adapter = a.adapter
	}
	pre.Draft = p
	return nil
}

// parseMetricText reads a gateway row's metric column: blank is automatic.
func parseMetricText(text, gateway string) (int, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, nil
	}
	metric, err := strconv.Atoi(text)
	if err != nil || metric < 0 || metric > 9999 {
		return 0, fmt.Errorf("网关 %s 的跃点数无效：%s", gateway, text)
	}
	return metric, nil
}

// profileFromEditor commits the editor and returns the profile it holds.
func (a *App) profileFromEditor() (model.Profile, error) {
	if err := a.commitEditor(); err != nil {
		return model.Profile{}, err
	}
	return a.Pre.Draft.Clone(), nil
}

// profileNamed returns the saved profile of that name, or nil.
func (a *App) profileNamed(name string) *model.Profile {
	for i := range a.profiles {
		if a.profiles[i].Name == name {
			return &a.profiles[i]
		}
	}
	return nil
}

// uniqueProfileName returns name when no saved profile has it, else the first
// "name (2)", "name (3)"… that is free: what 自动编号 saves under.
func (a *App) uniqueProfileName(name string) string {
	if a.profileNamed(name) == nil {
		return name
	}
	for n := 2; ; n++ {
		candidate := fmt.Sprintf("%s (%d)", name, n)
		if a.profileNamed(candidate) == nil {
			return candidate
		}
	}
}

// editorDirty reports whether the editor holds something that is not saved
// as it stands: a new draft with any content, or a selected profile whose
// fields or rows no longer match its saved copy. An editor whose gateway
// metric does not parse is dirty too, as it is not what was saved.
func (a *App) editorDirty() bool {
	pre := &a.Pre
	if pre.EditingOld == "" {
		return strings.TrimSpace(pre.Name) != "" || strings.TrimSpace(pre.Location) != "" ||
			len(pre.IPs)+len(pre.GWs)+len(pre.DNS) > 0 || pre.Edit != (Form{})
	}
	saved := a.profileNamed(pre.EditingOld)
	if saved == nil {
		return true
	}
	if err := a.commitEditor(); err != nil {
		return true
	}
	return !sameProfileContent(pre.Draft, *saved)
}

// sameProfileContent reports whether two profiles hold the same
// configuration — every field but the usage count and the update time, the
// modes as they apply (a legacy record and its resolved equivalent are the
// same configuration), the lists compared as trimmed non-empty entries in
// order, the interface metric as it applies.
func sameProfileContent(a, b model.Profile) bool {
	sp := func(s string) string { return strings.TrimSpace(s) }
	return sp(a.Name) == sp(b.Name) && sp(a.Location) == sp(b.Location) && sp(a.Adapter) == sp(b.Adapter) &&
		a.EffectiveAddressMode() == b.EffectiveAddressMode() && a.EffectiveDNSMode() == b.EffectiveDNSMode() &&
		sameMetric(a.InterfaceMetric, b.InterfaceMetric) &&
		sameTrimmed(a.IPv4, b.IPv4) && sameTrimmed(a.Masks, b.Masks) &&
		sameGateways(a.Gateways, b.Gateways) && sameTrimmed(a.DNS, b.DNS) &&
		sp(a.Computer) == sp(b.Computer) && sp(a.Workgroup) == sp(b.Workgroup) && sp(a.MAC) == sp(b.MAC)
}

// sameMetric compares two metric settings as they apply: keep and legacy are
// the same, a manual value matters, an automatic setting's stale value does
// not.
func sameMetric(a, b model.MetricSetting) bool {
	am, bm := a.Effective(), b.Effective()
	if am != bm {
		return false
	}
	return am != model.ModeManual || a.Value == b.Value
}

// sameTrimmed compares two lists as the profile keeps them: trimmed, blank
// entries left out, nil and empty the same.
func sameTrimmed(a, b []string) bool {
	var as, bs []string
	for _, v := range a {
		if v = strings.TrimSpace(v); v != "" {
			as = append(as, v)
		}
	}
	for _, v := range b {
		if v = strings.TrimSpace(v); v != "" {
			bs = append(bs, v)
		}
	}
	if len(as) != len(bs) {
		return false
	}
	for i := range as {
		if as[i] != bs[i] {
			return false
		}
	}
	return true
}

// sameGateways compares two gateway lists: the address trimmed, the metric
// as it is, blank addresses left out.
func sameGateways(a, b []model.Gateway) bool {
	var as, bs []model.Gateway
	for _, g := range a {
		if g.Addr = strings.TrimSpace(g.Addr); g.Addr != "" {
			as = append(as, g)
		}
	}
	for _, g := range b {
		if g.Addr = strings.TrimSpace(g.Addr); g.Addr != "" {
			bs = append(bs, g)
		}
	}
	if len(as) != len(bs) {
		return false
	}
	for i := range as {
		if as[i] != bs[i] {
			return false
		}
	}
	return true
}
