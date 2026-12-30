package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	fw "netshift/internal/firewall"
)

func quickStepsFingerprint(steps []fw.Step) string {
	raw, err := json.Marshal(steps)
	if err != nil {
		return fmt.Sprint(len(steps), steps)
	}
	return string(raw)
}

func (d *trafficQuickDraft) signature() string {
	var guids []string
	for g := range d.rows {
		guids = append(guids, g)
	}
	sortStringsLocal(guids)
	var b strings.Builder
	b.WriteString(strconv.FormatBool(d.onlySelected))
	b.WriteByte('\n')
	for _, g := range guids {
		r := d.rows[g]
		b.WriteString(g)
		b.WriteByte(':')
		b.WriteString(r.mode)
		b.WriteByte(':')
		b.WriteString(strings.TrimSpace(r.remoteText))
		b.WriteByte(':')
		b.WriteString(strconv.FormatBool(r.selected))
		if r.base != nil {
			b.WriteString(quickStepsFingerprint([]fw.Step{*r.base}))
		}
		b.WriteByte('\n')
	}
	b.WriteString(d.passthroughSig)
	return b.String()
}

func (a *App) fwReturnToQuick(req fw.Request) {
	if dlg := a.fwTop(); dlg != nil && dlg.quick != nil {
		a.restoreQuickSteps(dlg.quick, req)
	}
}

// 返回时保留弹窗、滚动位置和来源对象。未再次编辑时按原顺序交还全部高级步骤。
func (a *App) restoreQuickSteps(d *trafficQuickDraft, req fw.Request) {
	steps, err := fw.Clone(req.Steps)
	if err != nil || len(steps) == 0 {
		d.errText = "高级步骤未完整读取，已保留原草稿。"
		return
	}
	for _, row := range d.rows {
		*row = trafficQuickRow{mode: "保持原值"}
	}
	d.passthrough, d.onlySelected = nil, false
	d.wholeProgram, d.warnings = req.WholeProgram, slices.Clone(req.Warnings)
	a.applyQuickSteps(d, steps)
	d.passthroughSig = quickStepsFingerprint(d.passthrough)
	d.returned, d.returnedSig = steps, d.signature()
	d.errText = ""
}

func (a *App) applyQuickSteps(d *trafficQuickDraft, steps []fw.Step) {
	known := make(map[string]bool)
	for _, ad := range d.adapters {
		known[trafficNormGUID(ad.GUID)] = true
	}
	procPath := ""
	if len(d.origin) > 0 {
		procPath = d.origin[0].Process.Path
	}
	counts := make(map[string]int)
	for _, step := range steps {
		rule := step.After
		if rule == nil {
			rule = step.Before
		}
		if rule != nil {
			for _, guid := range rule.Interfaces {
				counts[trafficNormGUID(guid)]++
			}
		}
	}
	for _, cloned := range steps {
		rule := cloned.After
		if rule == nil {
			rule = cloned.Before
		}
		if rule == nil {
			d.passthrough = append(d.passthrough, cloned)
			continue
		}
		// 同一网卡的多个方向、协议或地址族保留为独立高级步骤。
		if len(rule.Interfaces) != 1 || counts[trafficNormGUID(rule.Interfaces[0])] != 1 {
			d.passthrough = append(d.passthrough, cloned)
			continue
		}
		// 恢复默认步骤优先按 Before/After 的接口映射回行。
		if cloned.ResetDefault {
			guids := quickSingleInterfaceGUIDs(rule.Interfaces, known)
			if len(guids) == 1 {
				r := d.rows[guids[0]]
				if !r.mappedIn {
					r.mode = "恢复默认"
					r.base = &cloned
					r.mappedIn = true
					r.selected = true
					r.mappedMode = r.mode
					continue
				}
			}
			d.passthrough = append(d.passthrough, cloned)
			continue
		}
		if cloned.After == nil || !rule.Enabled || rule.Direction != fw.Inbound || rule.Protocol != d.proto ||
			rule.LocalPort != d.portText || cleanPathLocal(rule.Program) != cleanPathLocal(procPath) ||
			rule.Program == fw.Any || rule.RemoteAddr == "" || rule.LocalAddr == "" || rule.LocalAddr == fw.Any {
			d.passthrough = append(d.passthrough, cloned)
			continue
		}
		guids := quickSingleInterfaceGUIDs(rule.Interfaces, known)
		if len(guids) != 1 {
			d.passthrough = append(d.passthrough, cloned)
			continue
		}
		r := d.rows[guids[0]]
		if r.mappedIn {
			d.passthrough = append(d.passthrough, cloned)
			continue
		}
		switch {
		case rule.Action == fw.Block && (rule.RemoteAddr == "" || rule.RemoteAddr == fw.Any):
			r.mode = "阻止"
		case rule.Action == fw.Allow:
			ra := strings.TrimSpace(rule.RemoteAddr)
			switch {
			case ra == "" || ra == fw.Any:
				r.mode = "允许"
			case trafficRemoteAllLoopback(ra):
				// 高级中的回环允许项不是“收紧全部外部入站”的指令。
				d.passthrough = append(d.passthrough, cloned)
				continue
			default:
				if _, errText := validateQuickRemote(ra); errText != "" {
					d.passthrough = append(d.passthrough, cloned)
					continue
				}
				r.mode = quickOnlySources
				if !cloned.Exclusive {
					if cloned.Kind != fw.Create || cloned.Before != nil {
						// 修改原有规则不能映射成“追加”，保留完整高级步骤。
						r.mode = "保持原值"
						d.passthrough = append(d.passthrough, cloned)
						continue
					}
					r.mode = quickAddSources
				}
				r.remoteText = ra
			}
		default:
			d.passthrough = append(d.passthrough, cloned)
			continue
		}
		r.base = &cloned
		r.mappedIn = true
		r.selected = true
		r.mappedMode, r.mappedRemote = r.mode, r.remoteText
	}
}

func quickSingleInterfaceGUIDs(list []string, known map[string]bool) []string {
	if len(list) != 1 || list[0] == fw.Any {
		return nil
	}
	g := trafficNormGUID(list[0])
	if !known[g] {
		return nil
	}
	return []string{g}
}

type quickResetSelection struct {
	rules []fw.Rule
	kept  int
}

func (s quickResetSelection) summary() string {
	text := "没有可直接撤销的程序端口例外。"
	if len(s.rules) > 0 {
		text = fmt.Sprintf("将撤销 %d 条例外，按剩余规则和默认策略重算权限。", len(s.rules))
	}
	if s.kept > 0 {
		text += fmt.Sprintf("保留 %d 条共用、只读、范围外或未核实的规则。", s.kept)
	}
	return text
}

// 只有整条规则都限于同一张网卡、同一地址族的已核实绑定时才允许整删。
// 遍历地址段遇到首个不在绑定集内的地址即返回，最多检查绑定数加一项。
func quickResetLocalMatch(r fw.Rule, ad fw.Adapter, bound map[netip.Addr]bool) bool {
	if len(bound) == 0 || r.LocalAddr == "" || r.LocalAddr == fw.Any || r.RemoteAddr == "" {
		return false
	}
	local, err := fw.ParseAddresses(r.LocalAddr)
	if err != nil || len(local) == 0 {
		return false
	}
	bits := local[0].First.BitLen()
	for _, span := range local {
		if span.First.BitLen() != bits || span.First.Zone() != "" && span.First.Zone() != strconv.Itoa(ad.IPv6Index) {
			return false
		}
		for ip, last := span.First.WithZone(""), span.Last.WithZone(""); ; ip = ip.Next() {
			if !bound[ip] {
				return false
			}
			if ip == last {
				break
			}
		}
	}
	if r.RemoteAddr != fw.Any {
		remote, err := fw.ParseAddresses(r.RemoteAddr)
		if err != nil || len(remote) == 0 {
			return false
		}
		for _, span := range remote {
			if span.First.BitLen() != bits || span.First.Zone() != "" && span.First.Zone() != strconv.Itoa(ad.IPv6Index) {
				return false
			}
		}
	}
	return true
}

func (a *App) quickResetMatches(d *trafficQuickDraft, ad fw.Adapter) quickResetSelection {
	var out quickResetSelection
	guid := trafficNormGUID(ad.GUID)
	if cached, ok := d.resetFrame[guid]; ok {
		return cached
	}
	if len(d.origin) == 0 || portIdentityProblem(d.origin[0].Process) != "" || guid == "" {
		return out
	}
	path := cleanPathLocal(d.origin[0].Process.Path)
	bound := make(map[netip.Addr]bool)
	for _, family := range d.fams {
		for _, ip := range quickBoundIPs(d, ad, family) {
			bound[ip] = true
		}
	}
	for _, r := range a.fw.policy.Rules {
		if r.Direction != fw.Inbound || r.Protocol != d.proto && r.Protocol != fw.TCPUDP && r.Protocol != fw.Any {
			continue
		}
		if r.Program != fw.Any && r.Program != "" && cleanPathLocal(r.Program) != path {
			continue
		}
		if len(r.Interfaces) > 0 && !slices.Contains(r.Interfaces, fw.Any) && !trafficContainsNormGUID(r.Interfaces, guid) {
			continue
		}
		norm, err := fw.NormalizePorts(r.LocalPort)
		if err == nil && norm != fw.Any && norm != d.portText && !fw.ContainsPort(norm, d.portText) {
			continue
		}
		ok, _ := fw.RulesCanToggleDelete(r)
		if err != nil || norm != d.portText || r.Protocol != d.proto || r.Program == fw.Any || r.Program == "" ||
			!ok || r.ID.Device != a.fw.policy.Device || r.Version == "" || r.Extra["UnsupportedConditions"] != "" ||
			len(r.Interfaces) != 1 || trafficNormGUID(r.Interfaces[0]) != guid ||
			r.Action != fw.Allow && r.Action != fw.Block || !quickResetLocalMatch(r, ad, bound) {
			out.kept++
			continue
		}
		out.rules = append(out.rules, r)
	}
	if d.resetFrame != nil {
		d.resetFrame[guid] = out
	}
	return out
}

func (a *App) findQuickExceptions(d *trafficQuickDraft, ad fw.Adapter) []fw.Rule {
	return a.quickResetMatches(d, ad).rules
}

// 高级编辑返回的删除步骤可能从原草稿直接透传，仍按本次绑定范围重新核对。
func (a *App) quickResetProblem(d *trafficQuickDraft, steps []fw.Step) string {
	const problem = "恢复默认包含超出当前绑定范围或无法核实的规则，已保留原规则。请重新选择。"
	var allowed map[string]fw.Rule
	checked := make(map[string]bool)
	for _, st := range steps {
		if !st.ResetDefault {
			continue
		}
		if st.Kind != fw.Delete || st.Before == nil || st.After != nil || len(st.Before.Interfaces) != 1 {
			return problem
		}
		guid := trafficNormGUID(st.Before.Interfaces[0])
		if !checked[guid] {
			ad, ok := trafficAdapterByGUID(d.adapters, guid)
			if !ok {
				return problem
			}
			if allowed == nil {
				allowed = make(map[string]fw.Rule)
			}
			for _, r := range a.findQuickExceptions(d, ad) {
				allowed[r.Key()] = r
			}
			checked[guid] = true
		}
		r, ok := allowed[st.Before.Key()]
		if !ok || r.Version != st.Before.Version || !fw.ChangeSameConditions(r, *st.Before) {
			return problem
		}
	}
	return ""
}

func cleanPathLocal(p string) string {
	p = strings.TrimSpace(p)
	p = strings.ReplaceAll(p, "/", `\`)
	return strings.ToLower(p)
}

// 将每个实际绑定与网卡的同族地址求交。通配监听只展开到该接口的
// 有效地址；无匹配时不将空条件扩为任意，也不创建针对回环的阻止项。
func quickBoundAddresses(d *trafficQuickDraft, ad fw.Adapter, family string) string {
	ips := quickBoundIPs(d, ad, family)
	addrs := make([]string, len(ips))
	for i, ip := range ips {
		addrs[i] = ip.String()
	}
	return strings.Join(addrs, ",")
}

func quickBoundIPs(d *trafficQuickDraft, ad fw.Adapter, family string) []netip.Addr {
	if !ad.Up || ad.GUID == "" || ad.Problem != "" {
		return nil
	}
	var ips []netip.Addr
	for _, addr := range trafficUsableIPs(ad, family) {
		for _, f := range d.origin {
			if f.Family != "" && f.Family != family || !trafficBindingCovers(f, ad, addr) {
				continue
			}
			if (f.InterfaceGUID == "" || f.InterfaceInferred) && !strings.Contains(f.LocalAddr, "%") && trafficAmbiguousIP(addr, ad, d.adapters) {
				continue
			}
			ips = append(ips, addr)
			break
		}
	}
	return ips
}

func (d *trafficQuickDraft) hasBoundAddress(ad fw.Adapter) bool {
	for _, fam := range d.fams {
		if len(quickBoundIPs(d, ad, fam)) > 0 {
			return true
		}
	}
	return false
}

func (a *App) buildQuickSteps(d *trafficQuickDraft, includeNotes bool) (steps []fw.Step, warns []string) {
	warns = append(warns, d.warnings...)
	if len(d.returned) > 0 && d.signature() == d.returnedSig {
		if problem := a.quickResetProblem(d, d.returned); problem != "" {
			return nil, []string{problem}
		}
		cp, err := fw.Clone(d.returned)
		if err != nil {
			return nil, append(warns, "读取高级步骤失败："+err.Error())
		}
		return cp, warns
	}
	// 透传保留的高级步骤（深拷贝）。
	if len(d.passthrough) > 0 {
		if problem := a.quickResetProblem(d, d.passthrough); problem != "" {
			return nil, []string{problem}
		}
		cp, err := fw.Clone(d.passthrough)
		if err != nil {
			return nil, append(warns, "读取扩展步骤失败："+err.Error())
		}
		steps = append(steps, cp...)
	}
	selected := make(map[string]bool)
	for _, ad := range d.adapters {
		r := d.ensureQuickRow(ad)
		if d.hasBoundAddress(ad) && (r.selected || (r.mode != "" && r.mode != "保持原值")) {
			selected[trafficNormGUID(ad.GUID)] = true
		}
	}
	if d.onlySelected && len(selected) == 0 {
		return nil, append(warns, "请勾选至少一张要保留的网卡。")
	}

	procPath := ""
	if len(d.origin) > 0 {
		procPath = d.origin[0].Process.Path
	}
	rowGroupFor := func(guid string) string { return "traffic-if-" + guid }
	createSigSeen := make(map[string]bool)
	appendStep := func(st fw.Step) {
		if st.Kind == fw.Create && st.After != nil {
			sig := strings.Join([]string{
				st.After.Action, st.After.Program, st.After.LocalAddr, st.After.RemoteAddr,
				st.After.LocalPort, st.After.RemotePort, st.After.Protocol, st.After.Direction,
				strings.Join(st.After.Interfaces, ","), strings.Join(st.After.Profiles, ","),
			}, "|")
			if createSigSeen[sig] {
				return
			}
			createSigSeen[sig] = true
		}
		steps = append(steps, st)
	}

	for _, ad := range d.adapters {
		r := d.ensureQuickRow(ad)
		mode := r.mode
		if mode == "" {
			mode = "保持原值"
		}
		if mode == "保持原值" {
			continue
		}
		guid := trafficNormGUID(ad.GUID)
		group := rowGroupFor(guid)
		displayName := fwAdapterDisplayName(ad, d.adapters)
		if r.base != nil && (r.mappedIn && r.mode == r.mappedMode && r.remoteText == r.mappedRemote ||
			mode == "恢复默认" && r.base.ResetDefault && r.base.Before != nil) {
			if r.base.ResetDefault {
				if problem := a.quickResetProblem(d, []fw.Step{*r.base}); problem != "" {
					return nil, []string{problem}
				}
			}
			saved, err := fw.Clone(*r.base)
			if err != nil {
				return nil, append(warns, "读取原始步骤失败："+err.Error())
			}
			appendStep(saved)
			continue
		}
		if mode == "恢复默认" {
			exceptions := a.quickResetMatches(d, ad)
			if exceptions.kept > 0 || includeNotes && len(exceptions.rules) == 0 {
				warns = append(warns, displayName+"："+exceptions.summary())
			}
			for _, ex := range exceptions.rules {
				before := fw.CloneRule(ex)
				appendStep(fw.Step{
					Group: group, Kind: fw.Delete, Before: &before, After: nil,
					ResetDefault: true,
					Reason:       "恢复默认：撤销对 " + displayName + " 的明确例外规则「" + firstNonEmptyUI(ex.Name, ex.ID.Name) + "」",
				})
			}
			continue
		}

		type famTarget struct{ fam, remote string }
		var targets []famTarget
		switch mode {
		case quickAddSources, quickOnlySources:
			norm, errText := validateQuickRemote(r.remoteText)
			if errText != "" {
				continue // 校验错误由预览禁用拦截；切高级时跳过无效行并记录警告
			}
			v4, v6, err := fw.SplitAddresses(norm)
			if err != nil {
				continue
			}
			if v4 != "" {
				targets = append(targets, famTarget{fw.IPv4, v4})
			}
			if v6 != "" {
				targets = append(targets, famTarget{fw.IPv6, v6})
			}
			// 独占目标还要明确列出另一地址族的外部入口，避免只限制 IPv4。
			if mode == quickOnlySources && (r.base == nil || r.mappedMode == quickAddSources) {
				for _, family := range d.fams {
					if (family == fw.IPv4 && v4 != "") || (family == fw.IPv6 && v6 != "") {
						continue
					}
					other := a.buildQuickAfterRule(d, ad, nil, mode, family, fw.Block, fw.Any, procPath)
					if other.LocalAddr != "" {
						appendStep(fw.Step{Group: group, Kind: fw.Create, After: &other,
							Reason: "指定来源未包含 " + family + "，阻止通过 " + displayName + " 的该族外部访问。"})
					}
				}
			}
		default:
			for _, fam := range d.fams {
				targets = append(targets, famTarget{fam, fw.Any})
			}
		}

		for _, t := range targets {
			action := fw.Allow
			if mode == "阻止" || mode == "仅本机" {
				action = fw.Block
			}
			exclusive := mode == quickOnlySources
			rule := a.buildQuickAfterRule(d, ad, r.base, mode, t.fam, action, t.remote, procPath)
			if rule.LocalAddr == "" {
				warns = append(warns, displayName+" "+t.fam+"：该网卡无已核实的外部绑定，未生成规则")
				continue
			}
			st := fw.Step{
				Group: group, Kind: fw.Create, After: &rule, Exclusive: exclusive,
				Reason: quickStepReason(mode, displayName, t.fam, t.remote),
			}
			if r.base != nil {
				st.ChangeTags = r.base.ChangeTags
				st.TagsBefore = append([]fw.Tag(nil), r.base.TagsBefore...)
				st.TagsAfter = append([]fw.Tag(nil), r.base.TagsAfter...)
			}
			if mode == quickAddSources {
				st.Group = "traffic-add-" + guid
				st.TagsBefore = nil
			} else if r.base != nil && r.base.Before != nil {
				before := fw.CloneRule(*r.base.Before)
				st.Before, st.Kind = &before, fw.Edit
				rule.ID, rule.Instance, rule.Version = before.ID, before.Instance, before.Version
			}
			appendStep(st)
		}
	}

	if d.onlySelected {
		var unselectedNames []string
		for _, ad := range d.adapters {
			guid := trafficNormGUID(ad.GUID)
			if guid == "" || selected[guid] || !d.hasBoundAddress(ad) {
				continue
			}
			r := d.ensureQuickRow(ad)
			if r.mode != "" && r.mode != "保持原值" {
				continue
			}
			unselectedNames = append(unselectedNames, fwAdapterDisplayName(ad, d.adapters))
			group := rowGroupFor(guid)
			for _, fam := range d.fams {
				rule := a.buildQuickAfterRule(d, ad, nil, "未选收紧", fam, fw.Block, fw.Any, procPath)
				if rule.LocalAddr == "" {
					continue
				}
				appendStep(fw.Step{
					Group: group, Kind: fw.Create, After: &rule,
					Reason: "拦截来自未勾选网卡 " + fwAdapterDisplayName(ad, d.adapters) + "（" + fam + "）的访问，保留本机回环。",
				})
			}
		}
		if len(unselectedNames) > 0 {
			warns = append(warns, "将拦截来自未勾选网卡的访问："+strings.Join(unselectedNames, "、"))
		}
	}

	ids := make(map[string]bool, len(steps))
	for _, step := range steps {
		ids[step.ID] = true
	}
	nextID := 1
	for i := range steps {
		if strings.TrimSpace(steps[i].ID) == "" {
			for ids["traffic-q-"+strconv.Itoa(nextID)] {
				nextID++
			}
			steps[i].ID = "traffic-q-" + strconv.Itoa(nextID)
			nextID++
		}
	}
	return steps, warns
}

func quickStepReason(mode, adName, fam, remote string) string {
	switch mode {
	case "仅本机":
		return "快捷配置：保留回环使用并收紧 " + adName + "（" + fam + "）的外部入站来源"
	case quickAddSources:
		return "允许 " + remote + " 通过 " + adName + " 访问，保留其他来源的现有权限。"
	case quickOnlySources:
		return "快捷配置：仅允许来源 " + remote + " 经 " + adName + "（" + fam + "）访问目标端口"
	case "阻止":
		return "快捷配置：阻止经 " + adName + "（" + fam + "）入站访问目标端口"
	case "允许":
		return "快捷配置：允许经 " + adName + "（" + fam + "）入站访问目标端口"
	}
	return "端口快捷配置"
}

func (a *App) buildQuickAfterRule(d *trafficQuickDraft, ad fw.Adapter, base *fw.Step, mode, fam, action, remote, procPath string) fw.Rule {
	var rule fw.Rule
	hasBase := base != nil && base.After != nil
	if hasBase {
		rule = fw.CloneRule(*base.After)
	}
	rule.ID = fw.RuleID{}
	rule.Instance = ""
	rule.Version = ""
	rule.Direction = fw.Inbound
	rule.Action = action
	rule.Protocol = d.proto
	rule.LocalPort = d.portText
	if rule.RemotePort == "" {
		rule.RemotePort = fw.Any
	}
	rule.Interfaces = []string{trafficCanonGUID(ad.GUID)}
	if len(rule.Profiles) == 0 {
		rule.Profiles = []string{fw.Any}
	}
	if !hasBase {
		rule.Persistent = true
		rule.Enabled = true
		rule.Name = fmt.Sprintf("NetShift    %s %s %s    %s %s", d.appLabel, d.proto, d.portText, fwAdapterDisplayName(ad, d.adapters), fam)
		if quickNeedsSources(mode) && action == fw.Block {
			rule.Name += " 阻止外部访问"
		}
		rule.Service, rule.InterfaceType = fw.Any, fw.Any
	}
	// 快捷配置始终绑定已核实的实际程序路径，绝不改为所有程序。
	rule.Program = procPath
	rule.RemoteAddr = remote
	bound := quickBoundAddresses(d, ad, fam)
	if hasBase {
		// 已从高级返回的范围只能取交集，不能补入原条件以外的地址或地址族。
		var kept []string
		ranges, _ := fw.ParseAddresses(rule.LocalAddr)
		for _, raw := range strings.Split(bound, ",") {
			ip, err := netip.ParseAddr(raw)
			if err != nil {
				continue
			}
			for _, span := range ranges {
				if ip.BitLen() == span.First.BitLen() && ip.Compare(span.First) >= 0 && ip.Compare(span.Last) <= 0 {
					kept = append(kept, raw)
					break
				}
			}
		}
		bound = strings.Join(kept, ",")
	}
	rule.LocalAddr = bound
	return rule
}

const quickNoIntent = "选择需要调整的权限，然后预览变更。"

func (d *trafficQuickDraft) remoteProblem(ad fw.Adapter, row *trafficQuickRow) string {
	norm, errText := validateQuickRemote(row.remoteText)
	if errText != "" {
		return errText
	}
	v4, v6, err := fw.SplitAddresses(norm)
	if err != nil || v4 != "" && quickBoundAddresses(d, ad, fw.IPv4) == "" ||
		v6 != "" && quickBoundAddresses(d, ad, fw.IPv6) == "" {
		return "指定来源与当前绑定的地址族不一致。"
	}
	return ""
}

// 预览、编辑和快捷配置共用原始对象。检查内存快照，不在绘制时调用系统采样。
func (a *App) fwQuickDraft() *trafficQuickDraft {
	for i := len(a.fw.dialogs) - 1; i >= 0; i-- {
		if d := a.fw.dialogs[i].quick; d != nil {
			return d
		}
	}
	return nil
}

func (a *App) fwQuickOriginProblem() string {
	if d := a.fwQuickDraft(); d != nil {
		return d.originProblem(a)
	}
	return ""
}

func (d *trafficQuickDraft) originProblem(a *App) string {
	s := &a.fw
	switch {
	case d.closed:
		return "原配置已关闭，请重新选择端口。"
	case d.checking:
		return "正在核对进程和端口绑定…"
	case s.writing:
		return "写操作正在执行，请稍候。"
	case len(d.origin) == 0 || d.localPort == 0 || d.proto != fw.TCP && d.proto != fw.UDP ||
		d.portText != strconv.Itoa(int(d.localPort)):
		return "原协议或端口未核实，请重新选择端口。"
	case s.policyErr != "" || s.watchErr != "" || len(s.policy.Missing) > 0 && s.policy.Version != "":
		return "防火墙策略读取不完整，请重新读取。"
	case s.tagErr != "":
		return "本地标签读取失败，请重新读取。"
	case s.reading || s.readAgain || s.policy.Device == "" || s.policy.Version == "" ||
		s.policy.ActiveRules == nil || len(s.policy.Profiles) == 0 || s.tags.Version == "":
		return "完整策略和本地标签就绪后即可预览。"
	case d.policyVersion != "" && d.policyVersion != s.policy.Version || d.tagVersion != "" && d.tagVersion != s.tags.Version:
		return "策略或标签已变化，请重新打开配置。"
	case s.traffic.adaptersErr != "" || s.traffic.portsErr != "" && len(s.traffic.portsMissing) == 0:
		return "网卡或端口数据已过期，请重新读取。"
	}
	for _, profile := range s.policy.Profiles {
		if len(profile.Missing) != 0 {
			return "网络配置文件读取不完整，请重新读取。"
		}
	}
	ref := d.origin[0].Process
	for _, f := range d.origin {
		if reason := portIdentityProblem(f.Process); reason != "" {
			return reason
		}
		fam := trafficIPFamilyOf(f.LocalAddr)
		if f.Process.PID != ref.PID || !f.Process.Started.Equal(ref.Started) || cleanPathLocal(f.Process.Path) != cleanPathLocal(ref.Path) ||
			f.LocalPort != d.localPort || f.Protocol != d.proto || f.Direction != "" && f.Direction != fw.Inbound ||
			fam == "" || f.Family != "" && f.Family != fam {
			return "进程、端口或绑定地址不一致，请重新选择。"
		}
		if label := trafficFamilyMissingText(s.traffic.portsMissing, d.proto, fam); label != "" {
			return label + " 绑定读取失败，请重新读取。"
		}
	}
	if d.source != nil {
		if s.traffic.portsAt.IsZero() {
			return "端口来源尚未就绪。"
		}
		if problem := s.traffic.portSampleProblem(*d.source); problem != "" {
			return problem
		}
	}
	ads := a.fwConnectedAdapters()
	for _, ad := range ads {
		if _, ok := trafficAdapterByGUID(d.adapters, ad.GUID); !ok && d.hasBoundAddress(ad) {
			return "可用网卡已变化，请重新打开配置。"
		}
	}
	available := false
	for _, ad := range d.adapters {
		if !d.hasBoundAddress(ad) {
			continue
		}
		live, ok := trafficAdapterByGUID(ads, ad.GUID)
		if !ok || portAdapterChanged(ad, ads) || portAdapterProblem(live, s.policy) != "" {
			return fwAdapterDisplayName(ad, d.adapters) + " 已断开、地址变化或读取失败，请重新选择。"
		}
		if d.source != nil {
			nv := a.trafficNICCached(*d.source, live, ads, s.traffic.portsMissing)
			for _, item := range nv.Fams {
				if item.ReadFailed && slices.Contains(d.fams, item.Family) {
					return fwAdapterDisplayName(ad, d.adapters) + "：" + item.Reason
				}
			}
		}
		available = true
	}
	if !available {
		return "没有已核实的外部绑定，请检查程序监听地址和网卡。"
	}
	// 允许在只读入站快照阶段先填写草稿。正式版本第一次就绪后只绑定一次。
	if d.policyVersion == "" {
		d.policyVersion = s.policy.Version
	}
	if d.tagVersion == "" {
		d.tagVersion = s.tags.Version
	}
	return ""
}

func (d *trafficQuickDraft) quickIntentProblem(a *App) string {
	if reason := d.originProblem(a); reason != "" {
		return reason
	}
	intent, selected := len(d.passthrough) > 0, false
	for _, ad := range d.adapters {
		r := d.ensureQuickRow(ad)
		changed := r.mode != "保持原值"
		if changed || d.onlySelected && r.selected {
			if !d.hasBoundAddress(ad) {
				return fwAdapterDisplayName(ad, d.adapters) + " 没有可用的外部绑定。"
			}
			selected, intent = true, true
		}
		if quickNeedsSources(r.mode) {
			if reason := d.remoteProblem(ad, r); reason != "" {
				return fwAdapterDisplayName(ad, d.adapters) + "：" + reason
			}
		}
	}
	if d.onlySelected && !selected {
		return "请勾选至少一张要保留的网卡。"
	}
	if !intent {
		return quickNoIntent
	}
	return ""
}

// 未调整时允许从绑定开始编辑；只有删除或恢复默认步骤时，只能按原意图预览。
func (d *trafficQuickDraft) quickButtonProblems(a *App) (preview, advanced string) {
	if reason := d.quickIntentProblem(a); reason != "" {
		if reason == quickNoIntent {
			return reason, ""
		}
		return reason, reason
	}
	steps, warnings := a.buildQuickSteps(d, false)
	if len(steps) == 0 {
		if len(warnings) > 0 {
			return warnings[len(warnings)-1], warnings[len(warnings)-1]
		}
		const empty = "当前没有可变更的绑定或可撤销的例外。"
		return empty, empty
	}
	if !slices.ContainsFunc(steps, func(st fw.Step) bool {
		return (st.Kind == fw.Create || st.Kind == fw.Edit) && st.After != nil
	}) {
		return "", "本次没有可编辑的规则，请直接预览变更。"
	}
	return "", ""
}

func (d *trafficQuickDraft) quickPreviewBlocker(a *App) string {
	problem, _ := d.quickButtonProblems(a)
	return problem
}

func (d *trafficQuickDraft) quickCanPreview(a *App) bool {
	return d.quickPreviewBlocker(a) == ""
}

func (d *trafficQuickDraft) request(steps []fw.Step, warns []string) fw.Request {
	return fw.Request{
		Title: d.title, Kind: d.kind, Steps: steps, Origin: slices.Clone(d.origin),
		WholeProgram: d.wholeProgram, Warnings: warns,
		PolicyVersion: d.policyVersion, TagVersion: d.tagVersion,
	}
}

func (a *App) previewQuickDraft(d *trafficQuickDraft) {
	if blocker := d.quickPreviewBlocker(a); blocker != "" {
		d.errText = blocker
		return
	}
	steps, warns := a.buildQuickSteps(d, true)
	a.recheckQuickPreview(d, d.request(steps, warns), d.signature, &d.errText)
}

func (a *App) fwQuickEditorPreview(req fw.Request) {
	d, ed := a.fwQuickDraft(), a.fw.rules.editor
	if d == nil || ed == nil {
		return
	}
	if blocker := d.originProblem(a); blocker != "" {
		ed.errText = blocker
		return
	}
	if blocker := a.quickResetProblem(d, req.Steps); blocker != "" {
		ed.errText = blocker
		return
	}
	req.Origin = slices.Clone(d.origin)
	a.recheckQuickPreview(d, req, ed.signature, &ed.errText)
}

// 复核仅属于发起它的弹窗，弹窗、视图、草稿或来源版本变化时丢弃旧回调。
func (a *App) recheckQuickPreview(d *trafficQuickDraft, req fw.Request, signature func() string, feedback *string) {
	dlg, viewCtx := a.fwTop(), a.fw.viewCtx
	if viewCtx == nil {
		viewCtx = a.fw.ctx
	}
	if dlg == nil || viewCtx == nil || viewCtx.Err() != nil {
		*feedback = "当前页面已关闭，请重新选择端口。"
		return
	}
	d.checking = true
	*feedback = ""
	d.gen++
	gen, sig := d.gen, signature()
	go func() {
		ctx, cancel := context.WithTimeout(viewCtx, 8*time.Second)
		defer cancel()
		var recheckErr error
		for _, f := range req.Origin {
			if err := fw.RecheckFlow(ctx, f); err != nil {
				recheckErr = err
				break
			}
		}
		checkErr := ctx.Err()
		a.postAffectingIf([]string{"main"}, func() bool {
			if d.closed || d.gen != gen || !d.checking {
				return false
			}
			d.checking = false
			if viewCtx.Err() != nil || a.fwTop() != dlg || a.fwQuickDraft() != d {
				return true
			}
			switch {
			case checkErr != nil || sig != signature():
				*feedback = "复核超时或草稿已变化，请重新预览。"
			case recheckErr != nil:
				*feedback = "进程或绑定复核失败：" + recheckErr.Error()
			default:
				if reason := d.originProblem(a); reason != "" {
					*feedback = reason
					return true
				}
				a.fwPreview(req)
			}
			return true
		})
	}()
}

// 没有选择调整项时按网卡、地址族生成停用草稿；不允许空步骤触发通用新增规则。
func (a *App) quickAdvancedRequest(d *trafficQuickDraft) (fw.Request, string) {
	blocker, advanced := d.quickButtonProblems(a)
	if advanced != "" {
		return fw.Request{}, advanced
	}
	steps, warns := a.buildQuickSteps(d, true)
	if blocker == quickNoIntent {
		for _, ad := range d.adapters {
			for _, fam := range d.fams {
				rule := a.buildQuickAfterRule(d, ad, nil, "", fam, fw.Block, fw.Any, d.origin[0].Process.Path)
				if rule.LocalAddr == "" {
					continue
				}
				rule.Enabled = false
				steps = append(steps, fw.Step{
					ID: "traffic-q-" + strconv.Itoa(len(steps)+1), Group: "traffic-if-" + trafficNormGUID(ad.GUID),
					Kind: fw.Create, After: &rule, Reason: "按当前程序、端口和绑定地址创建停用草稿",
				})
			}
		}
	}
	if len(steps) == 0 {
		return fw.Request{}, "缺少可用的外部绑定，已保留快捷配置。"
	}
	return d.request(steps, warns), ""
}

func (a *App) switchQuickToAdvanced(d *trafficQuickDraft) {
	req, blocker := a.quickAdvancedRequest(d)
	if blocker != "" {
		d.errText = blocker
		return
	}
	d.errText = ""
	a.fwOpenEditorFromQuick(req)
}
