package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/netcfg"
)

// workspaceState holds the main window's per-adapter drafts and view state.
// Drafts are keyed by adapter GUID (falling back to the adapter name when a
// sample carries no GUID), so switching adapters never carries one adapter's
// uncommitted edits to another.
type workspaceState struct {
	page           networkPage
	toolHistory    bool // 从工具箱卡片进入配置历史时，Esc 返回工具箱。
	historyVisited bool
	historyAdapter string
	drafts         map[string]*adapterDraft
	externalNote   map[string]bool
	SystemOpen     bool
	AdaptersOpen   bool
	LiveOpen       bool
	SwitchOpen     bool
	Devices        deviceDialogState
	SearchOpen     bool
	DiffOpen       bool
	ResetOpen      bool
	KeysOpen       bool
	resetKey       string
	beforeContrast string
	PresetQuery    string
	SearchFocus    bool
	ipEditing      bool
	maskEditing    bool
	Layout         workspaceLayout
	Quick          quickFillState
	LeftScroll     ui.ScrollState
	RightScroll    ui.ScrollState
	SingleScroll   ui.ScrollState
}

// workspaceLayout records the responsive breakpoint of the last main frame.
type workspaceLayout int

const (
	layoutSingle   workspaceLayout = iota // below 780 DIP: one scrolling column
	layoutCompact                         // 780..943 DIP
	layoutStandard                        // 944..1099 DIP
	layoutFull                            // 1100 DIP and above
)

// adapterDraft is one adapter's uncommitted main-window edit: the form, the
// advanced lists, the metric intent and the subnet calculator fields.
type adapterDraft struct {
	Key      string
	Name     string
	GUID     string
	Form     Form
	IPs      []AddressRow
	GWs      []AddressRow
	DNS      []AddressRow
	Metric   model.MetricSetting
	SubIP    string
	SubPref  float64
	SubText  string
	BaseForm Form
}

// workspaceLive is the live, read-only truth of one adapter: what the real
// configuration panel shows and what a draft is compared against.
type workspaceLive struct {
	Key  string
	Form Form
	IPs  []AddressRow
	GWs  []AddressRow
	DNS  []AddressRow
}

// draftKey identifies an adapter for draft isolation: its GUID when present,
// otherwise its name.
func draftKey(ad netcfg.Adapter) string {
	if g := strings.ToUpper(strings.TrimSpace(ad.GUID)); g != "" {
		return "guid:" + g
	}
	if n := strings.TrimSpace(ad.Name); n != "" {
		return "name:" + strings.ToUpper(n)
	}
	return ""
}

func cloneRows(rows []AddressRow) []AddressRow {
	if len(rows) == 0 {
		return nil
	}
	return append([]AddressRow(nil), rows...)
}

// adapterRows builds the advanced tables from an adapter's live values.
func adapterRows(ad netcfg.Adapter) (ips, gws, dns []AddressRow) {
	for i, ip := range ad.IPv4 {
		mask := ""
		if i < len(ad.Masks) {
			mask = ad.Masks[i]
		}
		ips = append(ips, AddressRow{Value: ip, Mask: mask})
	}
	for _, gw := range ad.Gateways {
		gws = append(gws, AddressRow{Value: gw})
	}
	for _, d := range ad.DNS {
		dns = append(dns, AddressRow{Value: d})
	}
	return ips, gws, dns
}

// workspaceLiveFor computes the live configuration of ad together with the
// computer fields the form pairs with it.
func (a *App) workspaceLiveFor(ad netcfg.Adapter) workspaceLive {
	var f Form
	f.LoadFromAdapter(ad, a.host)
	ips, gws, dns := adapterRows(ad)
	return workspaceLive{Key: draftKey(ad), Form: f, IPs: ips, GWs: gws, DNS: dns}
}

// currentLive returns the live values of the selected adapter, false when
// there is none.
func (a *App) currentLive() (workspaceLive, netcfg.Adapter, bool) {
	ad, ok := a.currentAdapterOK()
	if !ok {
		return workspaceLive{}, netcfg.Adapter{}, false
	}
	return a.workspaceLiveFor(ad), ad, true
}

func normFormField(s string) string { return strings.TrimSpace(s) }

// formDiffers reports whether cur carries any uncommitted edit against live.
func formDiffers(cur, live Form) bool {
	return cur.Mode != live.Mode ||
		normFormField(cur.IP) != normFormField(live.IP) ||
		normFormField(cur.Mask) != normFormField(live.Mask) ||
		normFormField(cur.Gateway) != normFormField(live.Gateway) ||
		cur.DNSChoice() != live.DNSChoice() ||
		normFormField(cur.DNS1) != normFormField(live.DNS1) ||
		normFormField(cur.DNS2) != normFormField(live.DNS2) ||
		normFormField(cur.Computer) != normFormField(live.Computer) ||
		normFormField(cur.Workgroup) != normFormField(live.Workgroup) ||
		normFormField(cur.MAC) != normFormField(live.MAC)
}

func sameRow(a, b AddressRow) bool {
	return normFormField(a.Value) == normFormField(b.Value) &&
		normFormField(a.Mask) == normFormField(b.Mask) &&
		normFormField(a.Metric) == normFormField(b.Metric)
}

func extraIPsDiffer(cur, live []AddressRow) bool {
	if len(cur) <= 1 && len(live) <= 1 {
		return false
	}
	trim := func(rows []AddressRow) []AddressRow {
		if len(rows) <= 1 {
			return nil
		}
		return rows[1:]
	}
	ca, lb := trim(cur), trim(live)
	if len(ca) != len(lb) {
		return true
	}
	for i := range ca {
		if !sameRow(ca[i], lb[i]) {
			return true
		}
	}
	return false
}

func extraGWsDiffer(cur, live []AddressRow) bool {
	if len(cur) <= 1 && len(live) <= 1 {
		return false
	}
	trim := func(rows []AddressRow) []AddressRow {
		if len(rows) <= 1 {
			return nil
		}
		return rows[1:]
	}
	ca, lb := trim(cur), trim(live)
	if len(ca) != len(lb) {
		return true
	}
	// Gateway metrics are drafts even on the first gateway row.
	for i := range ca {
		if !sameRow(ca[i], lb[i]) || normFormField(ca[i].Metric) != normFormField(lb[i].Metric) {
			return true
		}
	}
	return false
}

func extraDNSDiffer(cur, live []AddressRow) bool {
	if len(cur) <= 2 && len(live) <= 2 {
		return false
	}
	trim := func(rows []AddressRow) []AddressRow {
		if len(rows) <= 2 {
			return nil
		}
		return rows[2:]
	}
	ca, lb := trim(cur), trim(live)
	if len(ca) != len(lb) {
		return true
	}
	for i := range ca {
		if !sameRow(ca[i], lb[i]) {
			return true
		}
	}
	return false
}

// draftDiffers reports whether the current form/advanced state differs from
// live in any tracked way.
func (a *App) draftDiffers(live workspaceLive) bool {
	if formDiffers(a.Form, live.Form) {
		return true
	}
	if a.MetricSetting() != (model.MetricSetting{}) {
		return true
	}
	return extraIPsDiffer(a.Adv.IPs, live.IPs) ||
		extraGWsDiffer(a.Adv.GWs, live.GWs) ||
		extraDNSDiffer(a.Adv.DNS, live.DNS)
}

// draftChange is one item of the draft diff panel.
type draftChange struct {
	ID      string
	Label   string
	Current string
	Live    string
}

func draftAddressModeText(mode int) string {
	switch mode {
	case formAddressAuto:
		return "自动 (DHCP)"
	case formAddressManual:
		return "静态 (手动)"
	case formAddressKeep:
		return "保持原样"
	}
	return fmt.Sprintf("未知(%d)", mode)
}

func dnsModeText(m model.Mode) string {
	switch m {
	case model.ModeAuto:
		return "自动获取"
	case model.ModeManual:
		return "手动填写"
	case model.ModeKeep:
		return "保持不变"
	}
	return "未指定"
}

func metricText(m model.MetricSetting) string {
	switch m.Mode {
	case model.ModeManual:
		return fmt.Sprintf("手动 %d", m.Value)
	case model.ModeAuto:
		return "自动"
	case model.ModeKeep:
		return "保持不变"
	}
	return "保持不变"
}

func rowsText(rows []AddressRow, from int) string {
	if len(rows) <= from {
		return "无"
	}
	var parts []string
	for _, r := range rows[from:] {
		if strings.TrimSpace(r.Value) == "" {
			continue
		}
		if strings.TrimSpace(r.Mask) != "" {
			parts = append(parts, r.Value+"/"+r.Mask)
		} else if strings.TrimSpace(r.Metric) != "" {
			parts = append(parts, r.Value+" ("+r.Metric+")")
		} else {
			parts = append(parts, r.Value)
		}
	}
	if len(parts) == 0 {
		return "无"
	}
	return strings.Join(parts, "、")
}

// draftChanges lists what the current draft changes against live, field by
// field, in display order. The count of this list is the change count shown
// on the main window.
func (a *App) draftChanges() []draftChange {
	live, _, ok := a.currentLive()
	if !ok {
		return nil
	}
	var out []draftChange
	add := func(id, label, cur, base string) {
		if normFormField(cur) == normFormField(base) {
			return
		}
		out = append(out, draftChange{ID: id, Label: label, Current: emptyDash(cur), Live: emptyDash(base)})
	}
	if a.Form.Mode != live.Form.Mode {
		out = append(out, draftChange{ID: "mode", Label: "地址模式", Current: draftAddressModeText(a.Form.Mode), Live: draftAddressModeText(live.Form.Mode)})
	}
	add("ip", "IP 地址", a.Form.IP, live.Form.IP)
	add("mask", "子网掩码", a.Form.Mask, live.Form.Mask)
	add("gateway", "默认网关", a.Form.Gateway, live.Form.Gateway)
	if a.Form.DNSChoice() != live.Form.DNSChoice() {
		out = append(out, draftChange{ID: "dnsmode", Label: "DNS 模式", Current: dnsModeText(a.Form.DNSChoice()), Live: dnsModeText(live.Form.DNSChoice())})
	}
	add("dns1", "首选 DNS", a.Form.DNS1, live.Form.DNS1)
	add("dns2", "备用 DNS", a.Form.DNS2, live.Form.DNS2)
	curMetric, liveMetric := a.MetricSetting(), model.MetricSetting{}
	if curMetric != liveMetric {
		out = append(out, draftChange{ID: "metric", Label: "接口跃点", Current: metricText(curMetric), Live: metricText(liveMetric)})
	}
	if extraIPsDiffer(a.Adv.IPs, live.IPs) {
		out = append(out, draftChange{ID: "extra-ips", Label: "附加地址", Current: rowsText(a.Adv.IPs, 1), Live: rowsText(live.IPs, 1)})
	}
	if extraGWsDiffer(a.Adv.GWs, live.GWs) {
		out = append(out, draftChange{ID: "extra-gws", Label: "附加网关", Current: rowsText(a.Adv.GWs, 1), Live: rowsText(live.GWs, 1)})
	}
	if extraDNSDiffer(a.Adv.DNS, live.DNS) {
		out = append(out, draftChange{ID: "extra-dns", Label: "附加 DNS", Current: rowsText(a.Adv.DNS, 2), Live: rowsText(live.DNS, 2)})
	}
	for _, id := range []string{"user", "workgroup", "mac"} {
		switch id {
		case "user":
			if normFormField(a.Form.Computer) != normFormField(live.Form.Computer) {
				out = append(out, draftChange{ID: "computer", Label: "计算机名", Current: emptyDash(a.Form.Computer), Live: emptyDash(live.Form.Computer)})
			}
		case "workgroup":
			if normFormField(a.Form.Workgroup) != normFormField(live.Form.Workgroup) {
				out = append(out, draftChange{ID: "workgroup", Label: "工作组", Current: emptyDash(a.Form.Workgroup), Live: emptyDash(live.Form.Workgroup)})
			}
		case "mac":
			if normFormField(a.Form.MAC) != normFormField(live.Form.MAC) {
				out = append(out, draftChange{ID: "mac", Label: "MAC 地址", Current: emptyDash(a.Form.MAC), Live: emptyDash(live.Form.MAC)})
			}
		}
	}
	return out
}

// draftChangeCount is how many fields the draft differs from the real
// adapter in.
func (a *App) draftChangeCount() int { return len(a.draftChanges()) }

// syncAdvancedFirstRows keeps the first form-mirrored rows in step with the
// form after a single-field restore, without discarding the extra rows.
func (a *App) syncAdvancedFirstRows() {
	a.syncFormToAdvanced()
}

// saveDraftFor captures ad's current uncommitted edit under its GUID key, or
// drops the stored draft when the form matches live again.
func (a *App) saveDraftFor(ad netcfg.Adapter, live workspaceLive) {
	key := draftKey(ad)
	if key == "" {
		return
	}
	if !a.draftDiffers(live) {
		if a.work.drafts != nil {
			delete(a.work.drafts, key)
		}
		if a.work.externalNote != nil {
			delete(a.work.externalNote, key)
		}
		return
	}
	if a.work.drafts == nil {
		a.work.drafts = map[string]*adapterDraft{}
	}
	prev := a.work.drafts[key]
	d := &adapterDraft{
		Key:      key,
		Name:     ad.Name,
		GUID:     ad.GUID,
		Form:     a.Form,
		IPs:      cloneRows(a.Adv.IPs),
		GWs:      cloneRows(a.Adv.GWs),
		DNS:      cloneRows(a.Adv.DNS),
		Metric:   a.MetricSetting(),
		SubIP:    a.Sub.IP,
		SubPref:  a.Sub.Prefix,
		SubText:  a.Sub.PrefixText,
		BaseForm: live.Form,
	}
	if prev != nil && a.work.externalNote != nil && a.work.externalNote[key] {
		// preserve the "external update kept draft" note across captures
		if a.work.externalNote == nil {
			a.work.externalNote = map[string]bool{}
		}
		a.work.externalNote[key] = true
	}
	a.work.drafts[key] = d
}

// saveCurrentDraft snapshots the selected adapter's draft before switching
// away from it or before an external sample changes its live values.
func (a *App) saveCurrentDraft() {
	ad, ok := a.currentAdapterOK()
	if !ok {
		return
	}
	a.saveDraftFor(ad, a.workspaceLiveFor(ad))
}

// applyDraft installs a stored draft into the form and advanced state.
func (a *App) applyDraft(d *adapterDraft) {
	a.Form = d.Form
	a.Adv.IPs = cloneRows(d.IPs)
	a.Adv.GWs = cloneRows(d.GWs)
	a.Adv.DNS = cloneRows(d.DNS)
	a.setAdvancedMetric(d.Metric)
	a.Sub.IP = d.SubIP
	a.Sub.Prefix = d.SubPref
	a.Sub.PrefixText = d.SubText
	a.resetFormUndo()
}

// restoreDraftFor switches to ad: a stored draft of its GUID returns as it
// was left, otherwise its live settings are adopted. A stored draft whose
// adapter changed externally in the meantime is flagged so the main window
// can mention that the live values moved underneath an uncommitted draft.
func (a *App) restoreDraftFor(ad netcfg.Adapter) bool {
	key := draftKey(ad)
	var d *adapterDraft
	if a.work.drafts != nil {
		d = a.work.drafts[key]
	}
	if d == nil {
		a.adoptAdapter(ad)
		return false
	}
	// The live interface metric belongs to this adapter, not the one the
	// user just left; the draft carries its own metric intent.
	a.Adv.MetricReadGen++
	a.Adv.MetricRead = ad.InterfaceMetric
	if !a.Adv.MetricRead.Read {
		a.Adv.MetricRead = netcfg.InterfaceMetric{}
	}
	live := a.workspaceLiveFor(ad)
	if formDiffers(d.BaseForm, live.Form) ||
		extraIPsDiffer(d.IPs, live.IPs) || extraGWsDiffer(d.GWs, live.GWs) || extraDNSDiffer(d.DNS, live.DNS) {
		if a.work.externalNote == nil {
			a.work.externalNote = map[string]bool{}
		}
		a.work.externalNote[key] = true
		d.BaseForm = live.Form
	}
	a.applyDraft(d)
	return true
}

// discardCurrentDraft abandons every uncommitted edit of the selected
// adapter and reloads the real values.
func (a *App) discardCurrentDraft() {
	ad, ok := a.currentAdapterOK()
	if !ok {
		a.setActionStatus("main", nsLabel("重置草稿", "Reset draft"), "✗ 没有可用的网卡")
		return
	}
	key := draftKey(ad)
	a.adoptAdapter(ad)
	if a.work.drafts != nil {
		delete(a.work.drafts, key)
	}
	if a.work.externalNote != nil {
		delete(a.work.externalNote, key)
	}
	a.resetFormUndo()
	a.setActionStatus("main", nsLabel("重置草稿", "Reset draft"), "✓ 已放弃 ["+ad.Name+"] 的全部未提交修改")
}

// restoreDraftField resets one changed item of the draft to the live value,
// leaving the other edited items alone.
func (a *App) restoreDraftField(id string) bool {
	live, ad, ok := a.currentLive()
	if !ok {
		return false
	}
	label := ""
	done := true
	switch id {
	case "mode":
		label = "地址模式"
		a.Form.Mode = live.Form.Mode
	case "ip":
		label = "IP 地址"
		a.Form.IP = live.Form.IP
	case "mask":
		label = "子网掩码"
		a.Form.Mask = live.Form.Mask
	case "gateway":
		label = "默认网关"
		a.Form.Gateway = live.Form.Gateway
	case "dnsmode":
		label = "DNS 模式"
		a.Form.DNSMode = live.Form.DNSMode
		if !a.Form.DNSMode.IsKnown() {
			a.Form.DNSMode = live.Form.DNSChoice()
		}
	case "dns1":
		label = "首选 DNS"
		a.Form.DNS1 = live.Form.DNS1
	case "dns2":
		label = "备用 DNS"
		a.Form.DNS2 = live.Form.DNS2
	case "metric":
		label = "接口跃点"
		a.setAdvancedMetric(model.MetricSetting{Mode: model.ModeKeep})
	case "extra-ips":
		label = "附加地址"
		a.Adv.IPs = cloneRows(live.IPs)
	case "extra-gws":
		label = "附加网关"
		a.Adv.GWs = cloneRows(live.GWs)
	case "extra-dns":
		label = "附加 DNS"
		a.Adv.DNS = cloneRows(live.DNS)
	case "computer":
		label = "计算机名"
		a.Form.Computer = live.Form.Computer
	case "workgroup":
		label = "工作组"
		a.Form.Workgroup = live.Form.Workgroup
	case "mac":
		label = "MAC 地址"
		a.Form.MAC = live.Form.MAC
	default:
		done = false
	}
	if !done {
		return false
	}
	// Keep the advanced rows' first entries mirroring the form where the
	// change touched the form's address/DNS fields; extra rows stay.
	switch id {
	case "ip", "mask", "gateway", "dns1", "dns2", "dnsmode":
		a.syncAdvancedFirstRows()
	case "extra-ips":
		a.syncAdvancedFirstRows()
	case "extra-gws":
		a.syncAdvancedFirstRows()
	case "extra-dns":
		a.syncAdvancedFirstRows()
	}
	a.resetFormUndo()
	// Re-derive the draft entry: drop it when the edit is now clean.
	if a.draftDiffers(live) {
		a.saveDraftFor(ad, live)
	} else {
		key := draftKey(ad)
		if a.work.drafts != nil {
			delete(a.work.drafts, key)
		}
		if a.work.externalNote != nil {
			delete(a.work.externalNote, key)
		}
	}
	a.setActionStatus("main", nsLabel("还原字段", "Restore field"), "✓ 已恢复「"+label+"」为实值")
	return true
}

// loadProfileIntoDraft fills the main form and advanced tables from a saved
// profile without writing anything to the system. The user still confirms
// with 应用配置.
func (a *App) loadProfileIntoDraft(p model.Profile) {
	a.Form.LoadFrom(p)
	a.loadAdvancedFromProfile(p)
	a.resetFormUndo()
	if ad, ok := a.currentAdapterOK(); ok {
		a.saveDraftFor(ad, a.workspaceLiveFor(ad))
	}
	a.setActionStatus("main", nsLabel("填入方案", "Load profile"), "✓ 已填入方案「"+p.Name+"」，尚未写入系统，确认后点「应用配置」")
}

// protectDraftOnRefresh merges a live sample into the form without
// overwriting any field that differs from the old live values: a field the
// user edited stays as typed, an untouched field follows the new sample.
// DNS and address tables are kept or reloaded by the same rule.
func (a *App) protectDraftOnRefresh(prev, next workspaceLive, ad netcfg.Adapter) {
	keep := a.Form
	out := keep
	pick := func(cur, old, now string) string {
		if normFormField(cur) != normFormField(old) {
			return cur
		}
		return now
	}
	if keep.Mode == prev.Form.Mode {
		out.Mode = next.Form.Mode
	}
	out.IP = pick(keep.IP, prev.Form.IP, next.Form.IP)
	out.Mask = pick(keep.Mask, prev.Form.Mask, next.Form.Mask)
	out.Gateway = pick(keep.Gateway, prev.Form.Gateway, next.Form.Gateway)
	if keep.DNSChoice() == prev.Form.DNSChoice() {
		out.DNSMode = next.Form.DNSMode
	}
	out.DNS1 = pick(keep.DNS1, prev.Form.DNS1, next.Form.DNS1)
	out.DNS2 = pick(keep.DNS2, prev.Form.DNS2, next.Form.DNS2)
	out.Computer = pick(keep.Computer, prev.Form.Computer, next.Form.Computer)
	out.Workgroup = pick(keep.Workgroup, prev.Form.Workgroup, next.Form.Workgroup)
	out.MAC = pick(keep.MAC, prev.Form.MAC, next.Form.MAC)
	a.Form = out

	addressDirty := keep.Mode != prev.Form.Mode ||
		normFormField(keep.IP) != normFormField(prev.Form.IP) ||
		normFormField(keep.Mask) != normFormField(prev.Form.Mask) ||
		normFormField(keep.Gateway) != normFormField(prev.Form.Gateway) ||
		extraIPsDiffer(a.Adv.IPs, prev.IPs) || extraGWsDiffer(a.Adv.GWs, prev.GWs)
	dnsDirty := keep.DNSChoice() != prev.Form.DNSChoice() ||
		normFormField(keep.DNS1) != normFormField(prev.Form.DNS1) ||
		normFormField(keep.DNS2) != normFormField(prev.Form.DNS2) ||
		extraDNSDiffer(a.Adv.DNS, prev.DNS)
	gwDirty := false
	for _, r := range a.Adv.GWs {
		if normFormField(r.Metric) != "" {
			gwDirty = true
		}
	}
	ips, gws, dns := adapterRows(ad)
	if addressDirty || gwDirty {
		// Keep extra addresses/gateways; re-sync the first row from the form.
		a.syncFormToAdvanced()
	} else {
		a.Adv.IPs, a.Adv.GWs = ips, gws
	}
	if dnsDirty {
		a.syncFormToAdvanced()
	} else {
		a.Adv.DNS = dns
	}
	if ad.InterfaceMetric.Read {
		a.Adv.MetricRead = ad.InterfaceMetric
	}
	if a.Sub.IP == prev.Form.IP {
		a.Sub.IP = out.IP
	}
}

// markDraftAfterRefresh records the draft state after an external refresh:
// a still-dirty draft stays stored and is flagged as having survived a live
// update; a form that now matches live again has its draft dropped.
func (a *App) markDraftAfterRefresh(ad netcfg.Adapter, live workspaceLive, hadDraft, liveMoved bool) {
	key := draftKey(ad)
	if key == "" {
		return
	}
	if !a.draftDiffers(live) {
		if a.work.drafts != nil {
			delete(a.work.drafts, key)
		}
		if a.work.externalNote != nil {
			delete(a.work.externalNote, key)
		}
		return
	}
	a.saveDraftFor(ad, live)
	if liveMoved && hadDraft {
		if a.work.externalNote == nil {
			a.work.externalNote = map[string]bool{}
		}
		a.work.externalNote[key] = true
	}
}

// draftExternalNote reports whether the selected adapter's draft survived a
// live update and should mention it in the diff panel.
func (a *App) draftExternalNote() bool {
	_, ad, ok := a.currentLive()
	if !ok || a.work.externalNote == nil {
		return false
	}
	return a.work.externalNote[draftKey(ad)]
}
