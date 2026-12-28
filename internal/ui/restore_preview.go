package ui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/configsvc"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/netdiag"
)

// restorePreviewKind 区分三类配置对比：普通应用、回退上次、历史手动恢复。
type restorePreviewKind int

const (
	restorePreviewApply restorePreviewKind = iota
	restorePreviewRollback
	restorePreviewHistory
)

type restorePreviewStage int

const (
	previewStageCompare restorePreviewStage = iota
	previewStageConfirm
)

// previewDiffRow 是配置对比表的一行，Before 为当前生效值，After 为操作后的值。
type previewDiffRow struct {
	Key     string
	Label   string
	Before  string
	After   string
	Changed bool
	Numeric bool
}

// restorePreviewState 只活在 UI 线程；手动历史恢复放在 SnapshotState，
// 回退与普通应用放在 pendingApply.preview。翻页、二次确认和“只看变更”
// 都在这份状态上推进，不触碰原恢复计划与写入逻辑。
type restorePreviewState struct {
	Open     bool
	Kind     restorePreviewKind
	Stage    restorePreviewStage
	OnlyDiff bool

	TitleZh, TitleEn string
	VerbZh, VerbEn   string

	AdapterName  string
	AdapterGUID  string
	SnapshotAt   time.Time
	SnapshotSrc  string
	SnapshotSum  string
	SnapshotLine string

	Rows        []previewDiffRow
	ChangeCount int
	DraftCount  int
	Overwritten []string
	External    []string
	Notes       []string
	Conflict    []string
	Occupied    bool
	AutoNote    string
	NoChange    bool
	AutoIPv4    bool

	// 手动历史恢复与回退用于批准后的复核；普通应用不改动原有计划。
	Record       *model.Snapshot
	Live         netcfg.Adapter
	Plan         restorePlan
	Pending      *pendingApply
	SnapID       string
	SnapCheckSum string
}

// restorePreviewOpen 报告手动历史恢复弹窗是否打开，供主窗口阻止快捷键。
func (a *App) restorePreviewOpen() bool {
	return a.Snap.manualPreview != nil && a.Snap.manualPreview.Open
}

func previewLabel(zh, en string) string { return nsLabel(zh, en) }

func previewKeep() string {
	return previewLabel("保持不变", "Keep")
}

func previewKeepUnknownDNS() string {
	return previewLabel("保持不变（来源未读取）", "Keep (DNS source not read)")
}

func previewKeepUnknownMetric() string {
	return previewLabel("保持不变（未读取）", "Keep (not read)")
}

func previewUnknownRead() string {
	return previewLabel("未知（未读取）", "Unknown (not read)")
}

func previewUnset() string {
	return previewLabel("未设置", "Not set")
}

func previewModeLabel(auto bool) string {
	if auto {
		return previewLabel("自动获取 (DHCP)", "Automatic (DHCP)")
	}
	return previewLabel("手动设置", "Manual")
}

func previewDNSModeLabel(mode model.Mode) string {
	switch mode {
	case model.ModeAuto:
		return previewLabel("自动获取 (DHCP)", "Automatic (DHCP)")
	case model.ModeManual:
		return previewLabel("手动设置", "Manual")
	default:
		return previewUnknownRead()
	}
}

func previewAutoNone() string {
	return previewLabel("自动获取（由 DHCP 分配）", "Automatic (assigned by DHCP)")
}

func previewAutoNoSample() string {
	return previewLabel("自动获取（快照无示例）", "Automatic (no sample)")
}

func previewExamplePrefix() string { return previewLabel("示例：", "Example: ") }

func previewMetricLive(m netcfg.InterfaceMetric) string {
	if !m.Read {
		return previewUnknownRead()
	}
	switch m.Automatic {
	case netcfg.Yes:
		return previewLabel("自动", "Automatic")
	case netcfg.No:
		return strconv.Itoa(m.Value)
	default:
		return previewLabel("未知（来源未读取）", "Unknown (source not read)")
	}
}

func previewMetricMatches(m netcfg.InterfaceMetric, mode model.Mode, value int) bool {
	if !m.Read {
		return false
	}
	switch mode {
	case model.ModeAuto:
		return m.Automatic == netcfg.Yes
	case model.ModeManual:
		return m.Automatic == netcfg.No && m.Value == value
	default:
		return true
	}
}

func previewMetricRecord(m model.MetricRecord) string {
	switch m.Mode {
	case model.MetricModeAuto:
		return previewLabel("自动", "Automatic")
	case model.MetricModeManual:
		return strconv.Itoa(m.Value)
	default:
		return previewUnknownRead()
	}
}

func previewCleanStrings(vals []string) []string {
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func previewSameStringSet(a, b []string) bool {
	as, bs := previewCleanStrings(a), previewCleanStrings(b)
	if len(as) != len(bs) {
		return false
	}
	counts := map[string]int{}
	for _, s := range as {
		counts[s]++
	}
	for _, s := range bs {
		counts[s]--
		if counts[s] < 0 {
			return false
		}
	}
	return true
}

// previewAddressPairs 把 IP 与掩码按索引配对，避免两个独立集合相等却配对错位。
func previewAddressPairs(ips, masks []string) []string {
	n := len(ips)
	if len(masks) > n {
		n = len(masks)
	}
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		ip, mask := "", ""
		if i < len(ips) {
			ip = strings.TrimSpace(ips[i])
		}
		if i < len(masks) {
			mask = strings.TrimSpace(masks[i])
		}
		if ip == "" && mask == "" {
			continue
		}
		out = append(out, ip+"\x00"+mask)
	}
	return out
}

func previewSameAddressPairs(aIP, aMask, bIP, bMask []string) bool {
	return previewSameStringSet(previewAddressPairs(aIP, aMask), previewAddressPairs(bIP, bMask))
}

func previewSameStrings(a, b []string) bool {
	return slices.Equal(previewCleanStrings(a), previewCleanStrings(b))
}

func previewListText(vals []string, auto, example bool) string {
	clean := previewCleanStrings(vals)
	if len(clean) == 0 {
		if auto {
			if example {
				return previewAutoNoSample()
			}
			return previewAutoNone()
		}
		return previewUnset()
	}
	text := strings.Join(clean, "\n")
	if auto && example {
		return previewExamplePrefix() + text
	}
	return text
}

func previewDNSValue(vals []string, part int) string {
	clean := previewCleanStrings(vals)
	switch part {
	case 0:
		if len(clean) > 0 {
			return clean[0]
		}
	case 1:
		if len(clean) > 1 {
			return clean[1]
		}
	default:
		if len(clean) > 2 {
			return strings.Join(clean[2:], "\n")
		}
	}
	return ""
}

func previewLiveDNSValue(live netcfg.Adapter, part int) string {
	if v := previewDNSValue(live.DNS, part); v != "" {
		return v
	}
	if !live.DNSMode.Known() {
		return previewUnknownRead()
	}
	if live.DNSMode.Mode == model.ModeAuto {
		return previewLabel("自动获取（暂无）", "Automatic (none)")
	}
	return previewUnset()
}

func previewTargetDNSValue(vals []string, part int, mode model.Mode, example bool) string {
	v := previewDNSValue(vals, part)
	if mode == model.ModeAuto {
		if v == "" {
			if example {
				return previewAutoNoSample()
			}
			return previewAutoNone()
		}
		if example {
			return previewExamplePrefix() + v
		}
		return previewAutoNone()
	}
	if v == "" {
		return previewUnset()
	}
	return v
}

func previewLiveGatewayText(live netcfg.Adapter) string {
	gws := previewCleanStrings(live.Gateways)
	if len(gws) == 0 {
		if live.DHCP {
			return previewAutoNone()
		}
		return previewUnset()
	}
	lines := make([]string, 0, len(gws))
	for _, gw := range gws {
		line := gw
		if metric, ok := live.GatewayMetrics[gw]; ok {
			line += " " + previewLabel(fmt.Sprintf("（跃点 %d）", metric), fmt.Sprintf("(metric %d)", metric))
		} else {
			line += " " + previewLabel("（跃点未知）", "(metric unknown)")
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func previewTargetGatewayText(gws []model.Gateway, auto, example bool) string {
	lines := make([]string, 0, len(gws))
	for _, g := range gws {
		addr := strings.TrimSpace(g.Addr)
		if addr == "" {
			continue
		}
		line := addr
		if g.Metric > 0 {
			line += " " + previewLabel(fmt.Sprintf("（跃点 %d）", g.Metric), fmt.Sprintf("(metric %d)", g.Metric))
		} else {
			line += " " + previewLabel("（跃点未知）", "(metric unknown)")
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		if auto {
			if example {
				return previewAutoNoSample()
			}
			return previewAutoNone()
		}
		return previewUnset()
	}
	text := strings.Join(lines, "\n")
	if auto && example {
		return previewExamplePrefix() + text
	}
	return text
}

func previewSameGateways(live netcfg.Adapter, target []model.Gateway) bool {
	want := make([]string, 0, len(target))
	for _, g := range target {
		if a := strings.TrimSpace(g.Addr); a != "" {
			want = append(want, a)
		}
	}
	if !previewSameStringSet(live.Gateways, want) {
		return false
	}
	for _, g := range target {
		addr := strings.TrimSpace(g.Addr)
		if addr == "" || g.Metric <= 0 {
			continue
		}
		metric, ok := live.GatewayMetrics[addr]
		if !ok || metric != g.Metric {
			return false
		}
	}
	return true
}

// buildConfigDiffRows 构造当前生效与目标状态的完整对比行。
// autoSample 为真表示目标来自记录快照：自动获取时显示快照示例，并明确不是保证值；
// 未读取的来源或跃点保持“未知”，不推断为自动。
func buildConfigDiffRows(live netcfg.Adapter, target model.ConfigState, scope model.Scope, autoSample bool) []previewDiffRow {
	rows := make([]previewDiffRow, 0, 9)
	add := func(key, zh, en, before, after string, changed, numeric bool) {
		rows = append(rows, previewDiffRow{Key: key, Label: previewLabel(zh, en), Before: before, After: after, Changed: changed, Numeric: numeric})
	}

	modeIn := scope&model.ScopeMode != 0
	autoTarget := modeIn && target.DHCP
	modeBefore := previewModeLabel(live.DHCP)
	modeAfter := previewKeep()
	modeChanged := false
	if modeIn {
		modeAfter = previewModeLabel(target.DHCP)
		modeChanged = target.DHCP != live.DHCP
	}
	add("addrMode", "地址模式", "Address mode", modeBefore, modeAfter, modeChanged, false)

	ipBefore := previewListText(live.IPv4, live.DHCP, false)
	ipAfter := previewKeep()
	ipChanged := false
	maskBefore := previewListText(live.Masks, live.DHCP, false)
	maskAfter := previewKeep()
	maskChanged := false
	switch {
	case autoTarget:
		// 目标与当前都是自动获取时，旧租约地址不同不构成可写变更。
		ipAfter = previewListText(target.IPv4, true, autoSample)
		maskAfter = previewListText(target.Masks, true, autoSample)
		ipChanged = !live.DHCP && (!autoSample || !previewSameStringSet(live.IPv4, target.IPv4))
		maskChanged = !live.DHCP && (!autoSample || !previewSameStringSet(live.Masks, target.Masks))
	case scope&model.ScopeAddresses != 0:
		ipAfter = previewListText(target.IPv4, false, false)
		maskAfter = previewListText(target.Masks, false, false)
		if !previewSameAddressPairs(live.IPv4, live.Masks, target.IPv4, target.Masks) {
			ipSetDiff := !previewSameStringSet(live.IPv4, target.IPv4)
			maskSetDiff := !previewSameStringSet(live.Masks, target.Masks)
			// 集合相同但配对错位时两行都标为变更，单独改掩码时仍只标掩码行。
			pairOnly := !ipSetDiff && !maskSetDiff
			ipChanged = ipSetDiff || pairOnly
			maskChanged = maskSetDiff || pairOnly
		}
	}
	add("ip", "IP 地址", "IP address", ipBefore, ipAfter, ipChanged, true)
	add("mask", "子网掩码", "Subnet mask", maskBefore, maskAfter, maskChanged, true)

	gwBefore := previewLiveGatewayText(live)
	gwAfter := previewKeep()
	gwChanged := false
	switch {
	case autoTarget:
		gwAfter = previewTargetGatewayText(target.Gateways, true, autoSample)
		gwChanged = !live.DHCP && (!autoSample || !previewSameGateways(live, target.Gateways))
	case scope&model.ScopeGateways != 0:
		gwAfter = previewTargetGatewayText(target.Gateways, false, false)
		gwChanged = !previewSameGateways(live, target.Gateways)
	}
	add("gateway", "默认网关", "Default gateway", gwBefore, gwAfter, gwChanged, true)

	dnsIn := scope&model.ScopeDNS != 0
	dnsTargetKnown := target.DNSSource == model.DNSSourceAuto || target.DNSSource == model.DNSSourceManual
	dnsModeBefore := previewDNSModeLabel(live.DNSMode.Mode)
	dnsModeAfter := previewKeep()
	dnsModeChanged := false
	if dnsIn && dnsTargetKnown {
		dnsModeAfter = previewDNSModeLabel(target.DNSMode())
		dnsModeChanged = !live.DNSMode.Known() || live.DNSMode.Mode != target.DNSMode()
	} else if !dnsIn && !dnsTargetKnown && autoSample {
		dnsModeAfter = previewKeepUnknownDNS()
	}
	add("dnsMode", "DNS 模式", "DNS mode", dnsModeBefore, dnsModeAfter, dnsModeChanged, false)

	addDNS := func(key, zh, en string, part int) {
		before := previewLiveDNSValue(live, part)
		after := previewKeep()
		if !dnsIn && !dnsTargetKnown && autoSample {
			after = previewKeepUnknownDNS()
		}
		changed := false
		if dnsIn && dnsTargetKnown {
			mode := target.DNSMode()
			after = previewTargetDNSValue(target.DNS, part, mode, autoSample)
			livePart := previewDNSValue(live.DNS, part)
			targetPart := previewDNSValue(target.DNS, part)
			switch mode {
			case model.ModeAuto:
				// 两边都已自动获取时，旧租约 DNS 与快照示例不同不算可写变更。
				if live.DNSMode.Mode != model.ModeAuto {
					if autoSample {
						changed = livePart != targetPart
					} else {
						changed = livePart != ""
					}
				}
			case model.ModeManual:
				changed = livePart != targetPart
			}
		}
		add(key, zh, en, before, after, changed, true)
	}
	addDNS("dns1", "首选 DNS", "Primary DNS", 0)
	addDNS("dns2", "备用 DNS", "Secondary DNS", 1)
	addDNS("extra", "附加 DNS", "Additional DNS", 2)

	metricBefore := previewMetricLive(live.InterfaceMetric)
	metricAfter := previewKeep()
	metricChanged := false
	if scope&model.ScopeMetric != 0 {
		switch target.Metric.Mode {
		case model.MetricModeAuto:
			metricAfter = previewMetricRecord(target.Metric)
			metricChanged = !previewMetricMatches(live.InterfaceMetric, model.ModeAuto, 0)
		case model.MetricModeManual:
			metricAfter = previewMetricRecord(target.Metric)
			metricChanged = !previewMetricMatches(live.InterfaceMetric, model.ModeManual, target.Metric.Value)
		default:
			metricAfter = previewUnknownRead()
		}
	} else if autoSample && (target.Metric.Mode == model.MetricModeUnknown || target.Metric.Mode == model.MetricModeError) {
		metricAfter = previewKeepUnknownMetric()
	}
	add("metric", "接口跃点", "Interface metric", metricBefore, metricAfter, metricChanged, true)
	return rows
}

func previewCountChanged(rows []previewDiffRow) int {
	n := 0
	for _, r := range rows {
		if r.Changed {
			n++
		}
	}
	return n
}

func previewTargetAutoIPv4(target model.ConfigState, scope model.Scope) bool {
	return scope&model.ScopeMode != 0 && target.DHCP
}

func previewTargetDynamic(target model.ConfigState, scope model.Scope) bool {
	if previewTargetAutoIPv4(target, scope) {
		return true
	}
	return scope&model.ScopeDNS != 0 && target.DNSSource == model.DNSSourceAuto
}

func previewAutoNote(autoSample bool) string {
	if autoSample {
		return previewLabel("自动获取时显示的是快照中的历史值，实际地址和 DNS 由网络分配。",
			"Addresses and DNS shown for automatic mode are snapshot examples; the network assigns the actual values.")
	}
	return previewLabel("自动获取时，地址和 DNS 由网络分配。",
		"Addresses and DNS for automatic mode are assigned by the network.")
}

func previewSnapshotLine(at time.Time, source string) string {
	if at.IsZero() {
		return previewLabel("上次变更前的快照", "Snapshot before the last change")
	}
	ts := at.Format("2006-01-02 15:04:05")
	if strings.TrimSpace(source) == "" {
		return previewLabel(ts+" 的快照", "Snapshot at "+ts)
	}
	return previewLabel(fmt.Sprintf("%s 执行「%s」前的快照", ts, source), fmt.Sprintf("Snapshot before \"%s\" at %s", source, ts))
}

func previewFieldLabel(f configsvc.Field) string {
	switch f {
	case configsvc.FieldMode:
		return previewLabel("模式", "Mode")
	case configsvc.FieldAddress:
		return previewLabel("地址", "Address")
	case configsvc.FieldGateway:
		return previewLabel("网关", "Gateway")
	case configsvc.FieldGatewayMetric:
		return previewLabel("网关跃点数", "Gateway metric")
	case configsvc.FieldDNSSource:
		return previewLabel("DNS 来源", "DNS source")
	case configsvc.FieldDNS:
		return previewLabel("DNS", "DNS")
	case configsvc.FieldMetric:
		return previewLabel("跃点数", "Metric")
	default:
		return string(f)
	}
}

func previewChangeLines(items []configsvc.Item) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		s := previewFieldLabel(it.Field)
		switch {
		case it.Target == "":
			s += "：" + it.Actual + previewLabel("（多出）", " (extra)")
		case it.Actual == "":
			s += "：" + it.Target + previewLabel("（缺少）", " (missing)")
		default:
			s += "：" + previewLabel("记录 ", "target ") + it.Target + previewLabel("，当前 ", ", current ") + it.Actual
		}
		if it.Detail != "" {
			s += "，" + it.Detail
		}
		out = append(out, s)
	}
	return out
}

func conflictCheckLabel(ip string) string {
	return nsLabel("正在预检 "+ip+" 是否存在 IP 冲突…", "Checking "+ip+" for IP conflicts…")
}

func previewConflictResult(r netdiag.ConflictResult) ([]string, bool) {
	switch {
	case r.Err != nil:
		return []string{previewLabel("冲突预检失败：", "Conflict check failed: ") + r.Err.Error()}, false
	case r.Occupied:
		if r.MAC != "" {
			return []string{previewLabel(fmt.Sprintf("冲突预检：%s 已被设备 %s 占用（ARP）", r.IP, r.MAC),
				fmt.Sprintf("Conflict check: %s is in use by device %s (ARP)", r.IP, r.MAC))}, true
		}
		return []string{previewLabel(fmt.Sprintf("冲突预检：%s 有主机应答（ICMP %d ms）", r.IP, r.RTT.Milliseconds()),
			fmt.Sprintf("Conflict check: %s answered (ICMP %d ms)", r.IP, r.RTT.Milliseconds()))}, true
	default:
		return []string{previewLabel(fmt.Sprintf("冲突预检：%s 未检测到冲突", r.IP),
			fmt.Sprintf("Conflict check: no conflict detected for %s", r.IP))}, false
	}
}

func previewConflictLines(r *netdiag.ConflictResult, target model.ConfigState, scope model.Scope) ([]string, bool) {
	if r != nil {
		return previewConflictResult(*r)
	}
	if target.DHCP || scope&(model.ScopeMode|model.ScopeAddresses) == 0 {
		return nil, false
	}
	ips := previewCleanStrings(target.IPv4)
	if len(ips) == 0 {
		return nil, false
	}
	return []string{previewLabel(fmt.Sprintf("冲突预检：本次操作未运行地址冲突预检，请留意目标地址 %s 是否被占用。", ips[0]),
		fmt.Sprintf("Conflict check: not run for this action; make sure %s is not in use.", ips[0]))}, false
}

func previewDraftCount(a *App, name, guid string) int {
	ad, ok := a.currentAdapterOK()
	if !ok {
		return 0
	}
	if guid != "" && ad.GUID != "" {
		if !strings.EqualFold(strings.TrimSpace(guid), strings.TrimSpace(ad.GUID)) {
			return 0
		}
	} else if name != "" && ad.Name != name {
		return 0
	}
	return a.draftChangeCount()
}

func previewConfigStateDiffers(a, b model.ConfigState, group string) bool {
	switch group {
	case "ipv4":
		if a.DHCP != b.DHCP || !previewSameAddressPairs(a.IPv4, a.Masks, b.IPv4, b.Masks) {
			return true
		}
		ag, bg := make([]string, 0, len(a.Gateways)), make([]string, 0, len(b.Gateways))
		for _, g := range a.Gateways {
			ag = append(ag, g.Addr+"|"+strconv.Itoa(g.Metric))
		}
		for _, g := range b.Gateways {
			bg = append(bg, g.Addr+"|"+strconv.Itoa(g.Metric))
		}
		return !previewSameStringSet(ag, bg)
	case "dns":
		if a.DNSSource != b.DNSSource || !previewSameStrings(a.DNS, b.DNS) {
			return true
		}
		return false
	case "metric":
		if a.Metric.Mode != b.Metric.Mode {
			return true
		}
		return a.Metric.Mode == model.MetricModeManual && a.Metric.Value != b.Metric.Value
	}
	return false
}

func previewOverwrittenGroups(live netcfg.Adapter, rec *model.Snapshot, target model.ConfigState, scope model.Scope) []string {
	if rec == nil || rec.After == nil {
		return nil
	}
	liveState := stateOf(live)
	after := *rec.After
	var groups []string
	if scope&(model.ScopeMode|model.ScopeAddresses|model.ScopeGateways) != 0 &&
		previewConfigStateDiffers(liveState, target, "ipv4") && previewConfigStateDiffers(liveState, after, "ipv4") {
		groups = append(groups, previewLabel("IPv4", "IPv4"))
	}
	if scope&model.ScopeDNS != 0 && previewConfigStateDiffers(liveState, target, "dns") && previewConfigStateDiffers(liveState, after, "dns") {
		groups = append(groups, previewLabel("DNS", "DNS"))
	}
	if scope&model.ScopeMetric != 0 && previewConfigStateDiffers(liveState, target, "metric") && previewConfigStateDiffers(liveState, after, "metric") {
		groups = append(groups, previewLabel("接口跃点", "Interface metric"))
	}
	return groups
}

func previewConfigStateFromRequest(req netcfg.Request) model.ConfigState {
	cs := model.ConfigState{DHCP: req.ResolveAddress() == model.ModeAuto}
	cs.IPv4 = append([]string(nil), req.IPv4...)
	cs.Masks = append([]string(nil), req.Masks...)
	cs.Gateways = append([]model.Gateway(nil), req.Gateways...)
	switch req.ResolveDNS() {
	case model.ModeAuto:
		cs.DNSSource = model.DNSSourceAuto
	case model.ModeManual:
		cs.DNSSource = model.DNSSourceManual
		cs.DNS = append([]string(nil), req.DNS...)
	}
	switch req.ResolveMetric() {
	case model.ModeAuto:
		cs.Metric = model.MetricRecord{Mode: model.MetricModeAuto}
	case model.ModeManual:
		cs.Metric = model.MetricRecord{Mode: model.MetricModeManual, Value: req.InterfaceMetric.Value}
	}
	return cs
}

func previewConfigStateFromTarget(target configsvc.Target) (model.ConfigState, model.Scope) {
	scope := model.Scope(target.Scope)
	cs := model.ConfigState{}
	if scope&model.ScopeMode != 0 {
		cs.DHCP = target.DHCP
	}
	if scope&model.ScopeAddresses != 0 {
		cs.IPv4 = append([]string(nil), target.IPv4...)
		cs.Masks = append([]string(nil), target.Masks...)
	}
	if scope&model.ScopeGateways != 0 {
		cs.Gateways = append([]model.Gateway(nil), target.Gateways...)
	}
	if scope&model.ScopeDNS != 0 {
		switch target.DNSMode {
		case model.ModeAuto:
			cs.DNSSource = model.DNSSourceAuto
		case model.ModeManual:
			cs.DNSSource = model.DNSSourceManual
			cs.DNS = append([]string(nil), target.DNS...)
		}
	}
	if scope&model.ScopeMetric != 0 {
		switch target.Metric.Effective() {
		case model.ModeAuto:
			cs.Metric = model.MetricRecord{Mode: model.MetricModeAuto}
		case model.ModeManual:
			cs.Metric = model.MetricRecord{Mode: model.MetricModeManual, Value: target.Metric.Value}
		}
	}
	return cs, scope
}

func previewCloneAdapter(ad netcfg.Adapter) netcfg.Adapter {
	c := ad
	c.IPv4 = append([]string(nil), ad.IPv4...)
	c.Masks = append([]string(nil), ad.Masks...)
	c.Gateways = append([]string(nil), ad.Gateways...)
	c.DNS = append([]string(nil), ad.DNS...)
	c.DNSMode.Servers = append([]string(nil), ad.DNSMode.Servers...)
	if ad.GatewayMetrics != nil {
		c.GatewayMetrics = make(map[string]int, len(ad.GatewayMetrics))
		for k, v := range ad.GatewayMetrics {
			c.GatewayMetrics[k] = v
		}
	}
	return c
}

func (a *App) rollbackPreviewState(p *pendingApply) *restorePreviewState {
	plan := p.Job.plan
	live := previewCloneAdapter(plan.Live)
	scope := model.Scope(plan.Target.Scope)
	// 目标只取已冻结的执行计划；快照副本仅补充来源与覆盖提示。
	target := previewConfigStateFromRequest(plan.Request)
	name := plan.Identity.Name
	if name == "" {
		name = plan.Request.Adapter
	}
	st := &restorePreviewState{
		Open: true, Kind: restorePreviewRollback, Stage: previewStageCompare,
		TitleZh: "回退上次配置", TitleEn: "Roll back the last change",
		VerbZh: "回退", VerbEn: "roll back",
		AdapterName: name, AdapterGUID: plan.Identity.GUID, Pending: p,
	}
	var snap AdapterSnapshot
	var hasSnap bool
	if p.Job.rollback != nil {
		snap, hasSnap = cloneAdapterSnapshot(*p.Job.rollback), true
	} else {
		// 旧数据没有绑定快照时按计划身份查找，不读取当前选中的网卡。
		snap, hasSnap = a.snapshotForAdapter(plan.Identity.GUID, name)
	}
	if hasSnap {
		st.SnapID = snap.ID
		st.SnapCheckSum = snap.Summary
		st.SnapshotAt = snap.At
		st.SnapshotSum = snap.Summary
		// 自动 DNS 不向系统提交固定服务器；只在对比列展示同一快照的历史读数。
		if target.DNSMode() == model.ModeAuto && snap.State.DNSMode() == model.ModeAuto {
			target.DNS = snap.State.DNS
		}
		if snap.ID != "" {
			if _, rec := a.recordOf(snap.ID); rec != nil {
				st.Record = rec
				st.SnapshotAt = rec.At
				st.SnapshotSrc = rec.Source
				st.SnapshotSum = rec.Before.Summary()
			}
		}
	}
	st.SnapshotLine = previewSnapshotLine(st.SnapshotAt, st.SnapshotSrc)
	st.Rows = buildConfigDiffRows(live, target, scope, true)
	st.ChangeCount = previewCountChanged(st.Rows)
	st.NoChange = st.ChangeCount == 0
	st.DraftCount = previewDraftCount(a, name, plan.Identity.GUID)
	st.Overwritten = previewOverwrittenGroups(live, st.Record, target, scope)
	st.Notes = append([]string(nil), plan.Notes...)
	st.AutoIPv4 = previewTargetAutoIPv4(target, scope) && !live.DHCP
	if previewTargetDynamic(target, scope) {
		st.AutoNote = previewAutoNote(true)
	}
	st.Conflict, st.Occupied = previewConflictLines(p.Conflict, target, scope)
	return st
}

func (a *App) buildHistoryPreviewState(rec *model.Snapshot, live netcfg.Adapter, plan restorePlan) *restorePreviewState {
	target := rec.Before
	scope := plan.scope
	st := &restorePreviewState{
		Open: true, Kind: restorePreviewHistory, Stage: previewStageCompare,
		TitleZh: "恢复历史配置", TitleEn: "Restore saved configuration",
		VerbZh: "恢复", VerbEn: "restore",
		AdapterName: rec.Adapter.Name, AdapterGUID: rec.Adapter.GUID,
		SnapshotAt: rec.At, SnapshotSrc: rec.Source, SnapshotSum: rec.Before.Summary(),
		Record: rec, Live: previewCloneAdapter(live), Plan: plan,
	}
	st.SnapshotLine = previewSnapshotLine(st.SnapshotAt, st.SnapshotSrc)
	st.Rows = buildConfigDiffRows(live, target, scope, true)
	st.ChangeCount = previewCountChanged(st.Rows)
	st.NoChange = st.ChangeCount == 0
	st.DraftCount = previewDraftCount(a, rec.Adapter.Name, rec.Adapter.GUID)
	st.Overwritten = previewOverwrittenGroups(live, rec, target, scope)
	st.External = previewChangeLines(plan.external)
	st.AutoIPv4 = previewTargetAutoIPv4(target, scope) && !live.DHCP
	if previewTargetDynamic(target, scope) {
		st.AutoNote = previewAutoNote(true)
	}
	st.Conflict, st.Occupied = previewConflictLines(nil, target, scope)
	return st
}

func (a *App) buildApplyPreviewState(p *pendingApply) *restorePreviewState {
	plan := p.Job.plan
	target, scope := previewConfigStateFromTarget(plan.Target)
	live := plan.Live
	name := plan.Identity.Name
	if name == "" {
		name = plan.Request.Adapter
	}
	st := &restorePreviewState{
		Open: true, Kind: restorePreviewApply, Stage: previewStageCompare,
		TitleZh: "确认应用配置", TitleEn: "Confirm configuration changes",
		VerbZh: "应用", VerbEn: "apply",
		AdapterName: name, AdapterGUID: plan.Identity.GUID, Pending: p,
	}
	st.Rows = buildConfigDiffRows(live, target, scope, false)
	st.ChangeCount = previewCountChanged(st.Rows)
	st.NoChange = st.ChangeCount == 0
	if previewTargetDynamic(target, scope) {
		st.AutoNote = previewAutoNote(false)
	}
	return st
}

// openRestorePreview 是历史窗口手动恢复的 UI 入口：先读取真实网卡并用
// planRestore 生成预演计划，打开对比弹窗；此时不写入任何配置。
func (a *App) openRestorePreview(id string) {
	if a.restorePreviewOpen() || a.Snap.ConfirmID != "" {
		return
	}
	if err := a.snapshotWritable(); err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	if a.busyNow() {
		return
	}
	_, rec := a.recordOf(id)
	if rec == nil {
		a.setStatus("✗ 快照 " + id + " 不在配置历史中")
		return
	}
	live, found, err := a.liveAdapterFor(rec)
	switch {
	case err != nil:
		a.setStatus(fmt.Sprintf("✗ 恢复前无法读取网卡列表：%v", err))
		return
	case !found:
		a.setStatus(fmt.Sprintf("✗ 无法恢复：网卡 [%s] 已不存在或被更换", rec.Adapter.Name))
		return
	}
	plan, err := planRestore(rec, live)
	if err != nil {
		a.setStatus("✗ 无法恢复：" + err.Error())
		return
	}
	a.Snap.manualPreview = a.buildHistoryPreviewState(rec, live, plan)
}

func (a *App) cancelRestorePreview() {
	if a.Snap.manualPreview != nil {
		a.Snap.manualPreview = nil
	}
	a.setStatus(previewLabel("已取消，未写入任何配置", "Canceled; nothing was written"))
}

func previewConfigStateEqual(a, b model.ConfigState) bool {
	if a.DHCP != b.DHCP || a.DNSSource != b.DNSSource || a.ReadErr != b.ReadErr || a.Metric != b.Metric {
		return false
	}
	if !previewSameStrings(a.IPv4, b.IPv4) || !previewSameStrings(a.Masks, b.Masks) || !previewSameStrings(a.DNS, b.DNS) {
		return false
	}
	if len(a.Gateways) != len(b.Gateways) {
		return false
	}
	for i := range a.Gateways {
		if a.Gateways[i] != b.Gateways[i] {
			return false
		}
	}
	return true
}

func previewSnapshotTargetSame(a, b *model.Snapshot) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.ID == b.ID && a.At.Equal(b.At) && a.Scope == b.Scope && a.Source == b.Source &&
		a.Adapter.GUID == b.Adapter.GUID && a.Adapter.Name == b.Adapter.Name &&
		previewConfigStateEqual(a.Before, b.Before)
}

func previewGatewayStateSame(a, b netcfg.Adapter) bool {
	if !previewSameStringSet(a.Gateways, b.Gateways) {
		return false
	}
	check := func(x, y netcfg.Adapter) bool {
		for _, gw := range previewCleanStrings(x.Gateways) {
			xm, xok := x.GatewayMetrics[gw]
			ym, yok := y.GatewayMetrics[gw]
			if xok != yok || (xok && xm != ym) {
				return false
			}
		}
		return true
	}
	return check(a, b) && check(b, a)
}

func previewLiveChanged(prev, live netcfg.Adapter, scope model.Scope) bool {
	if scope&model.ScopeMode != 0 && prev.DHCP != live.DHCP {
		return true
	}
	// 两边都为 DHCP 时，地址、网关和自动 DNS 的旧租约变化不是配置变化。
	bothDHCP := prev.DHCP && live.DHCP
	if scope&model.ScopeAddresses != 0 && !bothDHCP {
		if !previewSameAddressPairs(prev.IPv4, prev.Masks, live.IPv4, live.Masks) {
			return true
		}
	}
	if scope&model.ScopeGateways != 0 && !bothDHCP {
		if !previewGatewayStateSame(prev, live) {
			return true
		}
	}
	if scope&model.ScopeDNS != 0 {
		if prev.DNSMode.Known() != live.DNSMode.Known() {
			return true
		}
		if prev.DNSMode.Known() && prev.DNSMode.Mode != live.DNSMode.Mode {
			return true
		}
		bothAutoDNS := prev.DNSMode.Known() && live.DNSMode.Known() &&
			prev.DNSMode.Mode == model.ModeAuto && live.DNSMode.Mode == model.ModeAuto
		if !bothAutoDNS && !previewSameStrings(prev.DNS, live.DNS) {
			return true
		}
	}
	if scope&model.ScopeMetric != 0 {
		pm, lm := stateOf(prev).Metric, stateOf(live).Metric
		if pm.Mode != lm.Mode || (pm.Mode == model.MetricModeManual && pm.Value != lm.Value) {
			return true
		}
	}
	return false
}

func previewTargetSame(a, b configsvc.Target) bool {
	if a.Adapter != b.Adapter || a.DHCP != b.DHCP || a.AddressMode != b.AddressMode ||
		a.DNSAuto != b.DNSAuto || a.DNSMode != b.DNSMode || a.Scope != b.Scope || a.Metric != b.Metric {
		return false
	}
	if !previewSameStrings(a.IPv4, b.IPv4) || !previewSameStrings(a.Masks, b.Masks) || !previewSameStrings(a.DNS, b.DNS) {
		return false
	}
	if len(a.Gateways) != len(b.Gateways) {
		return false
	}
	for i := range a.Gateways {
		if a.Gateways[i] != b.Gateways[i] {
			return false
		}
	}
	return true
}

func previewPlanSame(a, b restorePlan) bool {
	return a.scope == b.scope && previewTargetSame(a.target, b.target)
}

func previewExternalKey(items []configsvc.Item) string {
	var sb strings.Builder
	for _, it := range items {
		fmt.Fprintf(&sb, "%s|%s|%s|%d|%s\n", it.Field, it.Target, it.Actual, it.State, it.Detail)
	}
	return sb.String()
}

func (a *App) confirmManualRestorePreview(st *restorePreviewState) {
	if a.Snap.manualPreview != st || !st.Open || st.Record == nil {
		return
	}
	if err := a.snapshotWritable(); err != nil {
		a.cancelRestorePreview()
		a.setStatus("✗ " + err.Error())
		return
	}
	if a.busyNow() {
		a.setStatus(previewLabel("⚠ 正在执行其他操作，请稍候再试", "⚠ Another operation is running; try again later"))
		return
	}
	_, cur := a.recordOf(st.Record.ID)
	if cur == nil || !previewSnapshotTargetSame(st.Record, cur) {
		a.cancelRestorePreview()
		a.setStatus(previewLabel("⚠ 网卡或快照已变化，请重新查看对比", "⚠ Adapter or snapshot changed; review the comparison again"))
		return
	}
	live, found, err := a.liveAdapterFor(cur)
	switch {
	case err != nil:
		a.cancelRestorePreview()
		a.holdRestore(cur.ID, "读取网卡列表失败")
		a.setStatus(fmt.Sprintf("✗ 恢复前无法读取网卡列表，已停止自动恢复：%v", err))
		return
	case !found:
		a.cancelRestorePreview()
		a.holdRestore(cur.ID, "网卡已不存在或被更换")
		a.setStatus(fmt.Sprintf("✗ 无法恢复：网卡 [%s] 已不存在或被更换，已停止自动恢复", cur.Adapter.Name))
		return
	}
	if why := configsvc.IdentityOf(st.Live).Check(live); why != "" {
		a.cancelRestorePreview()
		a.setStatus(previewLabel("⚠ 网卡身份已变化，请重新查看对比", "⚠ Adapter identity changed; review the comparison again"))
		return
	}
	fresh, err := planRestore(cur, live)
	if err != nil {
		a.cancelRestorePreview()
		a.holdRestore(cur.ID, err.Error())
		a.setStatus("✗ 无法恢复：" + err.Error())
		return
	}
	if previewLiveChanged(st.Live, live, fresh.scope) || !previewPlanSame(st.Plan, fresh) ||
		previewExternalKey(st.Plan.external) != previewExternalKey(fresh.external) {
		a.cancelRestorePreview()
		a.setStatus(previewLabel("⚠ 网卡或配置已变化，请重新查看对比", "⚠ Adapter or configuration changed; review the comparison again"))
		return
	}
	// 手动路径绝不传 force：期间新出现的外部变化仍走原外部修改确认守卫。
	a.Snap.manualPreview = nil
	a.restoreRecord(cur, live, snapshotSourceRestore, false)
}

// approveExternalRestoreGuard 处理旧的外部修改确认框：确认前重新读取并核对
// 外部变化仍是原先展示的那些；出现未预览的新变化时重新打开对比，绝不用 force 跳过。
func (a *App) approveExternalRestoreGuard(id string, why []string) {
	if err := a.snapshotWritable(); err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	if a.busyNow() {
		return
	}
	_, cur := a.recordOf(id)
	if cur == nil {
		a.setStatus(previewLabel("⚠ 网卡或快照已变化，请重新查看对比", "⚠ Adapter or snapshot changed; review the comparison again"))
		return
	}
	live, found, err := a.liveAdapterFor(cur)
	switch {
	case err != nil:
		a.holdRestore(id, "读取网卡列表失败")
		a.setStatus(fmt.Sprintf("✗ 恢复前无法读取网卡列表，已停止自动恢复：%v", err))
		return
	case !found:
		a.holdRestore(id, "网卡已不存在或被更换")
		a.setStatus(fmt.Sprintf("✗ 无法恢复：网卡 [%s] 已不存在或被更换，已停止自动恢复", cur.Adapter.Name))
		return
	}
	plan, err := planRestore(cur, live)
	if err != nil {
		a.holdRestore(id, err.Error())
		a.setStatus("✗ 无法恢复：" + err.Error())
		return
	}
	if slices.Equal(changeLines(plan.external), why) {
		a.restoreRecord(cur, live, snapshotSourceRestore, true)
		return
	}
	a.setStatus(previewLabel("⚠ 网卡或配置已变化，请重新查看对比", "⚠ Adapter or configuration changed; review the comparison again"))
	a.openRestorePreview(id)
}

func (a *App) confirmRollbackPreview(st *restorePreviewState) {
	p := st.Pending
	if p == nil || a.Apply.Pending != p || !p.Open {
		return
	}
	if p.Checking {
		return
	}
	if st.SnapID != "" || p.Job.rollback != nil {
		snap, ok := a.snapshotForAdapter(st.AdapterGUID, st.AdapterName)
		if !ok || snap.ID != st.SnapID || !snap.At.Equal(st.SnapshotAt) || snap.Summary != st.SnapCheckSum || (p.Job.rollback != nil && !previewConfigStateEqual(snap.State, p.Job.rollback.State)) {
			p.preview = nil
			a.Apply.Pending = nil
			a.setStatus(previewLabel("⚠ 网卡或快照已变化，请重新查看对比", "⚠ Adapter or snapshot changed; review the comparison again"))
			return
		}
	}
	a.confirmPendingPlan()
}

func (a *App) rollbackPreviewDialog(c *ui.Context, p *pendingApply) {
	st := p.preview
	if st == nil || st.Kind != restorePreviewRollback {
		st = a.rollbackPreviewState(p)
		p.preview = st
	}
	if st.Stage == previewStageConfirm {
		a.drawRestoreConfirmDialog(c, st, func() { a.confirmRollbackPreview(st) }, func() { st.Stage = previewStageCompare }, func() { a.cancelPendingPlan() })
		return
	}
	a.drawRestoreCompareDialog(c, st, func() {
		if st.ChangeCount > 0 {
			st.Stage = previewStageConfirm
		}
	}, func() { a.cancelPendingPlan() })
}

func (a *App) manualRestorePreviewDialog(c *ui.Context) {
	st := a.Snap.manualPreview
	if st == nil || !st.Open {
		return
	}
	if st.Stage == previewStageConfirm {
		a.drawRestoreConfirmDialog(c, st, func() { a.confirmManualRestorePreview(st) }, func() { st.Stage = previewStageCompare }, func() { a.cancelRestorePreview() })
		return
	}
	a.drawRestoreCompareDialog(c, st, func() {
		if st.ChangeCount > 0 {
			st.Stage = previewStageConfirm
		}
	}, func() { a.cancelRestorePreview() })
}

func (a *App) applyPreviewDialog(c *ui.Context, p *pendingApply, confirmLabel string) {
	st := p.preview
	if st == nil || st.Kind != restorePreviewApply {
		st = a.buildApplyPreviewState(p)
		p.preview = st
	}
	// 预检可能在首帧之前或之后完成，只补充结果，保留差异表和滚动位置。
	if p.Conflict != nil && st.Conflict == nil {
		st.Conflict, st.Occupied = previewConflictResult(*p.Conflict)
	}
	plan := p.Job.plan
	question := previewLabel("确定写入以上变更吗？", "Write the changes above?")
	a.showPreviewDialog(c, st.TitleZh, st.TitleEn, func() { a.cancelPendingPlan() }, func(c *ui.Context, contentW, maxBodyH float32) {
		a.drawPreviewMeta(c, st, contentW)
		a.drawApplyPreviewDetails(c, p, plan, contentW)
		tableMax := maxBodyH - 150
		if tableMax < 90 {
			tableMax = 90
		}
		a.drawPreviewTable(c, st, contentW, tableMax)
		if st.AutoNote != "" {
			hint(c, st.AutoNote)
		}
		if !p.Checking && p.Conflict == nil {
			hint(c, question)
			return
		}
		// 给带边框的冲突提示留出空间，预检完成时保持表格与按钮位置不变。
		ui.Column(c).MinHeight(40).Justify(ui.Center).Children(func() {
			switch {
			case p.Checking:
				// 焦点留在提示上，避免 Enter 触发此时唯一可点击的“取消”。
				ui.Text(c, conflictCheckLabel(firstOr(plan.Request.IPv4))).FontSize(hintSize).TextColor(colTextMuted).Focusable().AutoFocus()
			case st.Occupied:
				a.drawPreviewRiskBox(c, st.Conflict)
			default:
				hint(c, strings.Join(st.Conflict, " "))
			}
		})
	}, func(c *ui.Context) {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			button(c, previewLabel("取消", "Cancel"), 0, func() { a.cancelPendingPlan() })
			ui.Spacer(c).Grow(1)
			if p.Checking {
				button(c.Key("checking"), confirmLabel, 0, a.confirmPendingPlan).Disabled(true)
				return
			}
			if p.Conflict != nil {
				hint(c, question)
			}
			confirm := primaryButton(c, confirmLabel, 0, a.confirmPendingPlan)
			if !st.Occupied {
				confirm.AutoFocus()
			}
		})
	})
}

func (a *App) drawApplyPreviewDetails(c *ui.Context, p *pendingApply, plan configsvc.Plan, contentW float32) {
	lines := []string{previewLabel("来源：", "Source: ") + applySourceLabel(plan.Intent)}
	lines = append(lines, previewLabel("范围：", "Scope: ")+strings.Join(plan.ScopeFields(), "、"))
	if kept := plan.KeptFields(); len(kept) > 0 {
		lines = append(lines, previewLabel("保持（不改动）：", "Kept: ")+strings.Join(kept, "、"))
	}
	for _, line := range lines {
		ui.Text(c, line).FontSize(hintSize).TextColor(colLabel)
	}
	for _, n := range plan.Notes {
		ui.Text(c, "- "+n).FontSize(hintSize).TextColor(colTextMuted)
	}
}

func (a *App) drawPreviewMeta(c *ui.Context, st *restorePreviewState, contentW float32) {
	compact := contentW < 560
	meta := func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).MinWidth(0).Children(func() {
			nsIcon(c, "history", 16, colAccent)
			ui.Column(c).Gap(2).MinWidth(0).Grow(1).Children(func() {
				longNameText(c, st.AdapterName, "", bodySize, colText).FontWeight(weightHeading)
				if st.Kind != restorePreviewApply {
					nsTooltip(c, ui.Text(c, st.SnapshotLine).FontSize(hintSize).TextColor(colTextMuted).SingleLine().Ellipsis("…").MinWidth(0), st.SnapshotLine)
				}
			})
		})
	}
	controls := func() {
		if st.Kind == restorePreviewApply || st.Stage == previewStageConfirm {
			return
		}
		ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
			ui.Text(c, previewLabel(fmt.Sprintf("%d 项变更", st.ChangeCount), fmt.Sprintf("%d change(s)", st.ChangeCount))).
				FontSize(hintSize).FontWeight(weightHeading).TextColor(colAccent).SingleLine()
			if st.ChangeCount > 0 && st.Stage == previewStageCompare {
				ui.Checkbox(c, &st.OnlyDiff, previewLabel("只看变更", "Only changes")).FontSize(hintSize)
			}
		})
	}
	if compact {
		ui.Column(c).Gap(8).Children(func() {
			meta()
			controls()
		})
	} else {
		ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Children(meta)
			controls()
		})
	}
}

func (a *App) drawPreviewTable(c *ui.Context, st *restorePreviewState, contentW, maxH float32) {
	rows := st.Rows
	if st.OnlyDiff && st.Kind != restorePreviewApply {
		filtered := make([]previewDiffRow, 0, len(rows))
		for _, r := range rows {
			if r.Changed {
				filtered = append(filtered, r)
			}
		}
		rows = filtered
	}
	compact := contentW < 560
	innerW := contentW - 2
	if innerW < 120 {
		innerW = contentW
	}
	var labelW, valW float32
	if !compact {
		labelW = innerW * 0.24
		valW = (innerW - labelW) / 2
	}
	headerH := float32(32)
	rowEstimate := func(r previewDiffRow) float32 {
		if compact {
			lines := previewTextLines(r.Before, contentW-60) + previewTextLines(r.After, contentW-60)
			if lines < 2 {
				lines = 2
			}
			return previewCompactRowEstimate(lines)
		}
		lb := previewTextLines(r.Before, valW-40)
		la := previewTextLines(r.After, valW-40)
		ll := previewTextLines(r.Label, labelW-24)
		if ll > lb {
			lb = ll
		}
		if ll > la {
			la = ll
		}
		if lb < 1 {
			lb = 1
		}
		if la < 1 {
			la = 1
		}
		lines := lb
		if la > lines {
			lines = la
		}
		return float32(lines)*18 + 13
	}
	needed := headerH
	for _, r := range rows {
		needed += rowEstimate(r)
	}
	if len(rows) == 0 {
		needed += 44
	}
	tableH := needed
	if tableH > maxH {
		tableH = maxH
	}
	if tableH < 60 {
		tableH = 60
	}

	nsCard(c).Width(contentW).Children(func() {
		ui.Scroll(c).Width(innerW).Height(tableH).Children(func() {
			if !compact {
				ui.Row(c).Height(headerH).AlignItems(ui.Center).Background(colSurfaceSubtle).
					BorderWidth(0, 0, 1, 0).BorderColor(colBorderSoft).Children(func() {
					ui.Text(c, previewLabel("配置项", "Field")).Width(labelW).PaddingX(12).
						FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel).SingleLine()
					ui.Box(c).Width(valW).PaddingX(12).BorderWidth(0, 0, 0, 1).BorderColor(colBorderSoft).Children(func() {
						ui.Text(c, previewLabel("当前生效", "Current")).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel).SingleLine()
					})
					ui.Box(c).Width(valW).PaddingX(12).BorderWidth(0, 0, 0, 1).BorderColor(colBorderSoft).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
							nsIcon(c, "arrow", 13, colAccent)
							ui.Text(c, st.VerbZhOr(previewLabel("操作后", "After"))).FontSize(hintSize).
								FontWeight(weightHeading).TextColor(colAccent).SingleLine()
						})
					})
				})
			}
			if len(rows) == 0 {
				ui.Row(c).Padding(14).Children(func() {
					hint(c, previewLabel("没有符合条件的字段。", "No fields match."))
				})
				return
			}
			for i, r := range rows {
				last := i == len(rows)-1
				a.drawPreviewRow(c, st, r, compact, contentW, labelW, valW, last)
			}
		})
	})
}

func (st *restorePreviewState) VerbZhOr(fallback string) string {
	if st == nil {
		return fallback
	}
	if st.Kind == restorePreviewRollback {
		return previewLabel("回退后", "After rollback")
	}
	if st.Kind == restorePreviewHistory {
		return previewLabel("恢复后", "After restore")
	}
	if st.Kind == restorePreviewApply {
		return previewLabel("应用后", "After apply")
	}
	return fallback
}

func previewTextLines(s string, width float32) int {
	if width < 20 {
		width = 20
	}
	lines := 0
	for _, part := range strings.Split(s, "\n") {
		if part == "" {
			lines++
			continue
		}
		w := float32(estimateLabelWidthDIP(part))
		n := int((w + width - 1) / width)
		if n < 1 {
			n = 1
		}
		lines += n
	}
	if lines < 1 {
		lines = 1
	}
	return lines
}

// previewCompactRowEstimate 估算窄屏对比行高：固定部分 24 加每行 13，再加行间距。
func previewCompactRowEstimate(lines int) float32 {
	return float32(24+lines*13) + 14
}

func (a *App) drawPreviewRow(c *ui.Context, st *restorePreviewState, r previewDiffRow, compact bool, contentW, labelW, valW float32, last bool) {
	borderBottom := float32(1)
	if last {
		borderBottom = 0
	}
	beforeBg := colSurface
	afterBg := colSurface
	beforeFg := colTextMuted
	afterFg := colTextMuted
	labelFg := colTextMuted
	if r.Changed {
		beforeBg = colDangerBg
		afterBg = colSuccessBg
		beforeFg = colDanger
		afterFg = colSuccess
		labelFg = colLabel
	}
	signBefore, signAfter := "", ""
	if r.Changed {
		signBefore, signAfter = "−", "+"
	}
	valueFont := func(e ui.Element) ui.Element {
		if r.Numeric {
			e = e.Font(monoFont)
		}
		return e
	}
	if compact {
		ui.Column(c).BorderWidth(0, 0, borderBottom, 0).BorderColor(colBorderSoft).Children(func() {
			ui.Row(c).PaddingX(9).PaddingY(5).Background(colSurfaceSubtle).Children(func() {
				ui.Text(c, r.Label).FontSize(hintSize).FontWeight(weightHeading).TextColor(labelFg).Wrap()
			})
			cell := func(sign, prefix, text string, bg, fg ui.Color) {
				ui.Row(c).PaddingX(9).PaddingY(6).Background(bg).AlignItems(ui.Start).Gap(6).Children(func() {
					ui.Text(c, prefix).FontSize(hintSize - 1).TextColor(colTextMuted).Width(52).Shrink(0)
					ui.Text(c, sign).Width(12).Shrink(0).FontSize(hintSize + 1).FontWeight(weightHeading).TextColor(fg)
					valueFont(ui.Text(c, text).FontSize(bodySize - 0.5)).TextColor(fg).Grow(1).MinWidth(0).Wrap()
				})
			}
			cell(signBefore, previewLabel("当前生效", "Current"), r.Before, beforeBg, beforeFg)
			ui.Box(c).Height(1).Background(colBorderSoft)
			cell(signAfter, previewLabel("操作后", "After"), r.After, afterBg, afterFg)
		})
		return
	}
	ui.Row(c).AlignItems(ui.Stretch).BorderWidth(0, 0, borderBottom, 0).BorderColor(colBorderSoft).Children(func() {
		ui.Column(c).Width(labelW).Padding(5, 12).Justify(ui.Center).Children(func() {
			ui.Text(c, r.Label).FontSize(hintSize).FontWeight(func() int {
				if r.Changed {
					return weightHeading
				}
				return weightRegular
			}()).TextColor(labelFg).Wrap()
		})
		cell := func(sign, text string, bg, fg ui.Color, leftBorder bool) {
			bw := float32(0)
			if leftBorder {
				bw = 1
			}
			ui.Column(c).Width(valW).Padding(5, 12).Justify(ui.Center).Background(bg).
				BorderWidth(0, 0, 0, bw).BorderColor(colBorderSoft).Children(func() {
				ui.Row(c).AlignItems(ui.Start).Gap(2).Children(func() {
					ui.Text(c, sign).Width(16).Shrink(0).FontSize(bodySize + 1).FontWeight(weightHeading).TextColor(fg)
					valueFont(ui.Text(c, text).FontSize(bodySize - 0.5)).TextColor(fg).Grow(1).MinWidth(0).Wrap()
				})
			})
		}
		cell(signBefore, r.Before, beforeBg, beforeFg, true)
		cell(signAfter, r.After, afterBg, afterFg, true)
	})
}

func (a *App) drawPreviewRiskBox(c *ui.Context, lines []string) {
	if len(lines) == 0 {
		return
	}
	ui.Row(c).Padding(10).Gap(8).AlignItems(ui.Start).Background(colWarnBg).
		Border(1, colWarnBorder).Radius(ctrlRadius).Children(func() {
		nsIcon(c, "alert", 16, colWarn)
		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			for _, line := range lines {
				ui.Text(c, line).FontSize(hintSize).TextColor(colWarn).Wrap()
			}
		})
	})
}

func (a *App) drawRestoreCompareDialog(c *ui.Context, st *restorePreviewState, onNext, onCancel func()) {
	titleZh, titleEn := st.TitleZh, st.TitleEn
	a.showPreviewDialog(c, titleZh, titleEn, onCancel, func(c *ui.Context, contentW, maxBodyH float32) {
		a.drawPreviewMeta(c, st, contentW)
		tableMax := maxBodyH - 90
		if tableMax < 100 {
			tableMax = 100
		}
		a.drawPreviewTable(c, st, contentW, tableMax)
		if st.NoChange {
			hint(c, previewLabel(fmt.Sprintf("当前配置已与目标一致，无需%s。", st.VerbZh),
				fmt.Sprintf("Current configuration already matches the target; nothing to %s.", st.VerbEn)))
		}
		if st.AutoNote != "" {
			hint(c, st.AutoNote)
		}
		for _, line := range st.Notes {
			hint(c, line)
		}
		for _, line := range st.External {
			hint(c, line)
		}
		if len(st.Conflict) > 0 {
			if st.Occupied {
				a.drawPreviewRiskBox(c, st.Conflict)
			} else {
				hint(c, strings.Join(st.Conflict, " "))
			}
		}
	}, func(c *ui.Context) {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			button(c, previewLabel("取消", "Cancel"), 0, onCancel)
			ui.Spacer(c).Grow(1)
			if st.ChangeCount > 0 {
				nextZh, nextEn := "下一步：确认回退", "Next: Confirm rollback"
				if st.Kind == restorePreviewHistory {
					nextZh, nextEn = "下一步：确认恢复", "Next: Confirm restore"
				}
				primaryButton(c, previewLabel(nextZh, nextEn), 0, onNext).AutoFocus()
			}
		})
	})
}

func (a *App) drawRestoreConfirmDialog(c *ui.Context, st *restorePreviewState, onConfirm, onBack, onCancel func()) {
	titleZh, titleEn := "确认回退上次配置？", "Confirm rollback of the last change?"
	if st.Kind == restorePreviewHistory {
		titleZh, titleEn = "确认恢复历史配置？", "Confirm restoring saved configuration?"
	}
	a.showPreviewDialog(c, titleZh, titleEn, onCancel, func(c *ui.Context, contentW, maxBodyH float32) {
		scrollH := min(maxBodyH, float32(205+24*len(st.External)+18*len(st.Notes)))
		if scrollH < 140 {
			scrollH = 140
		}
		ui.Scroll(c).Width(contentW).Height(scrollH).Children(func() {
			ui.Column(c).Gap(10).Children(func() {
				a.drawPreviewMeta(c, st, contentW)
				summaryZh := fmt.Sprintf("本次将%s %d 项配置，可能短暂中断连接。", st.VerbZh, st.ChangeCount)
				summaryEn := fmt.Sprintf("This will %s %d configuration item(s); the connection may drop briefly.", st.VerbEn, st.ChangeCount)
				if st.AutoIPv4 {
					summaryZh += "IPv4 将恢复为自动获取。"
					summaryEn += " IPv4 will return to automatic (DHCP)."
				}
				ui.Text(c, previewLabel(summaryZh, summaryEn)).FontSize(bodySize).TextColor(colText).Wrap()
				var warnings []string
				if len(st.External) > 0 {
					warnings = append(warnings, previewLabel("网卡在快照之后发生外部修改：", "External changes since the snapshot: "))
					for _, line := range st.External {
						warnings = append(warnings, "  "+line)
					}
				}
				if len(st.Overwritten) > 0 {
					warnings = append(warnings,
						previewLabel(fmt.Sprintf("快照保存后，%s 又发生过修改，本次会覆盖这些后续更改。", strings.Join(st.Overwritten, "、")),
							fmt.Sprintf("After the snapshot was saved, %s changed again; this will overwrite those later changes.", strings.Join(st.Overwritten, ", "))))
				}
				if st.DraftCount > 0 {
					warnings = append(warnings,
						previewLabel(fmt.Sprintf("这张网卡有 %d 项未应用的草稿，确认后会被替换。", st.DraftCount),
							fmt.Sprintf("This adapter has %d unapplied draft change(s); confirming will replace the draft.", st.DraftCount)))
				}
				if len(st.Conflict) > 0 {
					warnings = append(warnings, st.Conflict...)
				}
				if len(warnings) > 0 {
					a.drawPreviewRiskBox(c, warnings)
				}
				if st.AutoNote != "" {
					hint(c, st.AutoNote)
				}
				for _, line := range st.Notes {
					hint(c, line)
				}
				hint(c, previewLabel(fmt.Sprintf("%s前将保留当前配置的快照，便于需要时恢复。", st.VerbZh),
					fmt.Sprintf("Nothing is written before you confirm; the current configuration before the %s is saved to Configuration History.", st.VerbEn)))
			})
		})
	}, func(c *ui.Context) {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			button(c, previewLabel("返回对比", "Back to comparison"), 0, onBack)
			ui.Spacer(c).Grow(1)
			button(c, previewLabel("取消", "Cancel"), 0, onCancel).AutoFocus()
			confirmZh, confirmEn := "确认回退", "Confirm rollback"
			if st.Kind == restorePreviewHistory {
				confirmZh, confirmEn = "确认恢复", "Confirm restore"
			}
			if st.Occupied {
				if st.Kind == restorePreviewHistory {
					confirmZh, confirmEn = "仍然确认恢复", "Restore anyway"
				} else {
					confirmZh, confirmEn = "仍然确认回退", "Roll back anyway"
				}
			}
			primaryButton(c, previewLabel(confirmZh, confirmEn), 0, onConfirm)
		})
	})
}

// showPreviewDialog 绘制自定义模态框：点遮罩不关闭，Esc 退出并取消；
// 面板自身注册 Esc 以便区分“点到遮罩”与“按 Esc”，保持原预览的行为。
func (a *App) showPreviewDialog(c *ui.Context, titleZh, titleEn string, onEscape func(), body func(c *ui.Context, contentW, maxBodyH float32), footer func(c *ui.Context)) {
	w, h := c.Size()
	dialogW := float32(730)
	maxW := w - 24
	if maxW < 200 {
		maxW = w - 8
	}
	if maxW < 160 {
		maxW = 160
	}
	if dialogW > maxW {
		dialogW = maxW
	}
	panelPad := float32(18)
	if dialogW < 420 {
		panelPad = 12
	}
	contentW := dialogW - 2*panelPad
	if contentW < 100 {
		contentW = 100
	}
	maxBodyH := h - 200
	if maxBodyH < 110 {
		maxBodyH = 110
	}
	open := true
	escaped := false
	ui.DialogBase(c, &open, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.42))
		panel.Width(dialogW).MaxWidth(maxW).MaxHeight(h-16).Padding(panelPad).Gap(12).Radius(10).
			Background(colSurface).Border(1, colBorderSoft).Shadow(0, 10, 30, 0, ui.RGBA(0, 0, 0, 0.28))
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			nsTooltip(c, ui.Text(c, previewLabel(titleZh, titleEn)).FontSize(titleSize+1).FontWeight(weightHeading).
				TextColor(colText).Grow(1).MinWidth(0).SingleLine().Ellipsis("…"), previewLabel(titleZh, titleEn))
		})
		body(c, contentW, maxBodyH)
		footer(c)
		escaped = panel.OverlayShortcut(0, ui.KeyEscape)
	})
	if escaped && onEscape != nil {
		onEscape()
	}
}
