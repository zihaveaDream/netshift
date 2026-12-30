package ui

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

// fwRuleState 属于规则管理页自身的状态，挂在共享 firewallWorkspace.rules 上。
type fwRuleState struct {
	sel        map[string]*bool
	filterPtrs map[string]*string
	selAll     *bool
	editor     *fwRuleEditorState
	profiles   *fwProfileEditState
}

func (s *fwRuleState) selPtr(key string, v *fwViewState) *bool {
	if s.sel == nil {
		s.sel = map[string]*bool{}
	}
	if b, ok := s.sel[key]; ok {
		return b
	}
	b := new(bool)
	*b = v.Selected[key]
	s.sel[key] = b
	return b
}

// 跨视图只保留实际勾选的实例。绘制可见行或计算全选状态不注册新的选择。
func (s *fwRuleState) selected(key string) bool {
	b := s.sel[key]
	return b != nil && *b
}

func (s *fwRuleState) setSelected(key string, v *fwViewState, selected bool) {
	if selected {
		*s.selPtr(key, v) = true
		v.Selected[key] = true
		return
	}
	if b := s.sel[key]; b != nil {
		*b = false
	}
	delete(s.sel, key)
	delete(v.Selected, key)
}

func (s *fwRuleState) clearSelection(v *fwViewState) {
	for k := range s.sel {
		*s.sel[k] = false
	}
	s.sel = map[string]*bool{}
	v.Selected = map[string]bool{}
	if s.selAll != nil {
		*s.selAll = false
	}
}

// 单选、全选与批量入口共用同一身份条件。只读对象仍可选中以编辑本地标签。
func fwRuleSelectable(r fw.Rule) bool {
	return r.ID.Valid() && strings.TrimSpace(r.ID.Name) != "" && strings.TrimSpace(r.Instance) != ""
}

func (s *fwRuleState) setMatchingSelected(v *fwViewState, shown []fw.Rule, selected bool) {
	for _, r := range shown {
		if fwRuleSelectable(r) {
			s.setSelected(r.Key(), v, selected)
		}
	}
}

func (s *fwRuleState) filterPtr(v *fwViewState, key, def string) *string {
	if s.filterPtrs == nil {
		s.filterPtrs = map[string]*string{}
	}
	p, ok := s.filterPtrs[key]
	if !ok {
		val := def
		p = &val
		s.filterPtrs[key] = p
	}
	cur, inMap := v.Filters[key]
	if inMap {
		if cur != "" && cur != *p {
			*p = cur
		}
	} else if *p != def {
		// 外部「全部规则」或 ClearFilters 清空筛选时同步回到默认项。
		*p = def
	}
	return p
}

func fwFilterSelect(c *ui.Context, st *fwRuleState, v *fwViewState, key string, options []string, width float32) {
	if len(options) == 0 {
		return
	}
	p := st.filterPtr(v, key, options[0])
	field := ui.Select(c, p, options).Width(width).MinWidth(0).Shrink(0).PaddingX(8).Height(rowH - 2).FontSize(bodySize).Label(options[0])
	nsTooltip(c, field, *p)
	if field.Changed() {
		if *p == options[0] {
			delete(v.Filters, key)
		} else {
			v.Filters[key] = *p
		}
		v.ResetScroll()
	}
}

func fwRuleDirLabel(d string) string {
	switch d {
	case fw.Inbound:
		return "入站"
	case fw.Outbound:
		return "出站"
	case fw.Both:
		return "双向"
	}
	return d
}

func fwRuleActionLabel(a string) string {
	switch a {
	case fw.Allow:
		return "允许"
	case fw.Block:
		return "阻止"
	}
	return a
}

func fwRuleProtoLabel(p string) string {
	switch p {
	case fw.TCPUDP:
		return "TCP 和 UDP"
	case fw.Any:
		return "任意协议"
	}
	return p
}

func fwRuleProfileShort(p string) string {
	switch p {
	case fw.Domain:
		return "域"
	case fw.Private:
		return "专用"
	case fw.Public:
		return "公用"
	}
	return p
}

func fwRuleProfilesText(ps []string) string {
	if len(ps) == 0 {
		return "未读取配置文件"
	}
	for _, p := range ps {
		if p == fw.Any {
			return "全部配置文件"
		}
	}
	var names []string
	for _, p := range ps {
		names = append(names, fwRuleProfileShort(p))
	}
	return strings.Join(names, "、")
}

func fwRuleProfileCondition(r fw.Rule) string {
	if containsStr(r.Missing, "Profiles") {
		return "未读取配置文件"
	}
	return fwRuleProfilesText(r.Profiles)
}

func fwRuleTagColor(hexText string) ui.Color {
	s := strings.TrimPrefix(strings.TrimSpace(hexText), "#")
	if len(s) != 6 {
		return colAccent
	}
	n, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return colAccent
	}
	return ui.RGB(uint8(n>>16), uint8(n>>8), uint8(n))
}

func fwRuleShortID(id string) string {
	runes := []rune(id)
	if len(runes) <= 8 {
		return id
	}
	return "…" + string(runes[len(runes)-8:])
}

func fwRuleIfaceSummary(r fw.Rule, adapters []fw.Adapter) string {
	if len(r.Interfaces) == 0 || containsStr(r.Missing, "Filter:interface") {
		return "网卡未读取"
	}
	for _, g := range r.Interfaces {
		if g == fw.Any {
			return "全部网卡"
		}
	}
	var names []string
	for _, g := range r.Interfaces {
		n := g
		for _, ad := range adapters {
			if trafficNormGUID(ad.GUID) == trafficNormGUID(g) {
				n = fwAdapterDisplayName(ad, adapters)
				break
			}
		}
		names = append(names, n)
	}
	if len(names) == 1 {
		return names[0]
	}
	return fmt.Sprintf("%s 等 %d 张网卡", names[0], len(names))
}

func fwRulePortsSummary(r fw.Rule) string {
	if r.Extra["MultiPortFilter"] != "" {
		return "多组端口条件"
	}
	if r.Protocol == "" || containsStr(r.Missing, "Filter:port") || containsStr(r.Missing, "Protocol") {
		return "端口条件未读取"
	}
	if r.Protocol == fw.ICMPv4 || r.Protocol == fw.ICMPv6 {
		return ""
	}
	var parts []string
	if local := fwRuleCondition(r, r.LocalPort, "", "LocalPorts"); local != "" {
		parts = append(parts, "本地 "+local)
	}
	if remote := fwRuleCondition(r, r.RemotePort, "", "RemotePorts"); remote != "" {
		parts = append(parts, "远端 "+remote)
	}
	if len(parts) == 0 {
		return "任意端口"
	}
	return strings.Join(parts, " / ")
}

func fwFormRow(c *ui.Context, label string, width float32, fn func()) {
	ui.Row(c).MinHeight(rowH).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
		ui.Text(c, label).Width(width).Shrink(0).FontSize(bodySize).TextColor(colLabel)
		ui.Row(c).Grow(1).MinWidth(0).Gap(8).AlignItems(ui.Center).Wrap().Children(fn)
	})
}

func fwFormLine(c *ui.Context, label, value string) {
	ui.Row(c).Gap(8).AlignItems(ui.Start).Children(func() {
		ui.Text(c, label).Width(120).Shrink(0).FontSize(hintSize).TextColor(colTextMuted).Wrap()
		ui.Text(c, value).Grow(1).MinWidth(0).FontSize(hintSize).FontFeatures("tnum").TextColor(colLabel).Wrap()
	})
}

func fwSectionTitle(c *ui.Context, title string) {
	ui.Text(c, title).FontSize(bodySize).FontWeight(weightHeading).TextColor(colLabel).Wrap()
}

// fwRuleMatchesInView 在分页前求来源与全部手动筛选的交集。页面、批量清单共用这一个入口。
func (a *App) fwRuleMatchesInView(v *fwViewState) (shown []fw.Rule, total int, meta map[string][2]string, empty string) {
	base := a.fw.policy.Rules
	if v.Source != nil {
		base, meta, empty = a.fwRelatedRulesResult(a.fw.policy, v.Source)
	}
	shown = make([]fw.Rule, 0, len(base))
	for _, r := range base {
		if a.fwRuleMatches(r, a.fw.tags.ByInstance[r.Key()], v) {
			shown = append(shown, r)
		}
	}
	return shown, len(base), meta, empty
}

func (a *App) fwRulesPage(c *ui.Context, w, h float32) {
	s := &a.fw
	st := &s.rules
	v := a.fwView()
	bw, gap := fwButtonWidth("更多筛选", "刷新", "新增规则"), float32(6)
	if w < 720 {
		bw, gap = 76, 4
	}
	headerH := rowH + 6
	tagW := min(float32(196), max(110, w*0.17))
	processW := max(float32(140), 6*bodySize+54)
	sw := w - tagW - processW - 3*bw - 6*gap
	wrap := sw < 7*bodySize+22
	if wrap {
		headerH *= 2
		sw = w - tagW - processW - 2*gap
	}
	ui.Column(c).Height(h).Shrink(0).Children(func() {
		header := ui.Row(c).Height(headerH).Shrink(0).Gap(gap).AlignItems(ui.Center)
		if wrap {
			header = header.Wrap()
		}
		header.Children(func() {
			a.fwSearch(c, "搜索规则或端口", min(sw, 280))
			tags := []string{"全部标签", "未标记"}
			seen := map[string]bool{"全部标签": true, "未标记": true}
			add := func(name string) {
				key := strings.ToLower(name)
				if name != "" && !seen[key] {
					tags = append(tags, name)
					seen[key] = true
				}
			}
			for _, tg := range s.tags.Tags {
				add(tg.Name)
			}
			add(v.Filters["tag"])
			fwFilterSelect(c, st, v, "tag", tags, tagW)
			fwProcessSelect(c, v)
			ui.Spacer(c).Grow(1)
			fwAction(c, boolOnOff(v.More, "收起筛选", "更多筛选"), bw, colLabel, func() { v.More = !v.More })
			nsAction(c, "refresh", "刷新", a.fwRefresh).Width(bw).Shrink(0).Disabled(s.writing)
			// 新建空白草稿无需等待系统规则。只在预览时绑定完整策略和标签版本。
			primaryButton(c, "新增规则", bw, a.fwOpenRuleCreateChooser).PaddingX(6).Shrink(0).Disabled(s.writing)
		})

		shown, total, meta, empty := a.fwRuleMatchesInView(v)
		a.fwCounts(len(shown), total, s.policy.At)
		room := h - headerH
		if sel := a.fwRuleSelection(st, shown); sel.total > 0 {
			room -= rowH + 4
			ui.Row(c).Height(rowH + 4).Shrink(0).Gap(8).AlignItems(ui.Center).Children(func() {
				a.fwRuleSelectionBar(c, v, sel, st)
			})
		}
		if v.More {
			room -= a.fwRulesFilterPanelHeight(w)
			a.fwRulesFilterPanel(c, v, st, w, a.fwConnectedAdapters())
		}
		badges := fwRuleIdentityBadges(s.policy.Rules)
		room = max(0, room)
		ui.Column(c).Height(room).Shrink(0).Children(func() {
			a.fwRulesTable(c, v, shown, total, s.tags.ByInstance, badges, meta, s.policy.Adapters, w, room, empty)
		})
	})
}

// 同名标识独占名称列的右侧，长名称只压缩自身。尾段相同时使用稳定的实例序号。
func fwRuleIdentityBadges(rules []fw.Rule) map[string]string {
	count := make(map[string]int)
	for i := range rules {
		count[rules[i].Name]++
	}
	badges := make(map[string]string)
	duplicates := map[string][]string{}
	for i := range rules {
		r := &rules[i]
		if count[r.Name] < 2 {
			continue
		}
		short := firstNonEmptyUI(fwRuleShortID(r.ID.Name), "标识未读取")
		key := r.Key()
		badges[key] = short
		duplicates[r.Name] = append(duplicates[r.Name], key)
	}
	for _, keys := range duplicates {
		shortCount := map[string]int{}
		for _, k := range keys {
			shortCount[badges[k]]++
		}
		sort.Strings(keys)
		for i, k := range keys {
			if shortCount[badges[k]] > 1 {
				badges[k] = fmt.Sprintf("实例 %d", i+1)
			}
		}
	}
	return badges
}

func (a *App) fwRelatedRuleSet(p fw.Policy, src *fwOrigin) ([]fw.Rule, map[string][2]string) {
	rules, meta, _ := a.fwRelatedRulesResult(p, src)
	return rules, meta
}

func (a *App) fwRelatedRulesResult(p fw.Policy, src *fwOrigin) ([]fw.Rule, map[string][2]string, string) {
	meta := map[string][2]string{}
	byKey := map[string]fw.Rule{}
	if src.Rule != nil {
		meta[src.Rule.Key()] = [2]string{"来源规则", "从规则详情发起的关联视图"}
		byKey[src.Rule.Key()] = *src.Rule
	}
	limit := len(src.Flows)
	if limit > 16 {
		limit = 16
	}
	var verdicts []fw.Verdict
	for i := 0; i < limit; i++ {
		vd := fw.Analyze(p, src.Flows[i])
		verdicts = append(verdicts, vd)
		for _, rel := range vd.Related {
			k := rel.Rule.Key()
			if _, exists := meta[k]; !exists {
				cat := rel.Category
				if cat == "" {
					cat = "可能相关"
				}
				meta[k] = [2]string{cat, rel.Reason}
			}
			if _, inMap := byKey[k]; !inMap {
				byKey[k] = rel.Rule
			}
		}
	}
	byCatalogKey := map[string]fw.Rule{}
	for _, r := range p.Rules {
		byCatalogKey[r.Key()] = r
	}
	out := make([]fw.Rule, 0, len(byKey))
	seenOut := map[string]bool{}
	for k := range byKey {
		if seenOut[k] {
			continue
		}
		seenOut[k] = true
		if catR, ok := byCatalogKey[k]; ok {
			out = append(out, catR)
		} else if rr, ok := byKey[k]; ok {
			out = append(out, rr)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Name == out[j].Name {
			return out[i].Key() < out[j].Key()
		}
		return out[i].Name < out[j].Name
	})
	if len(out) == 0 {
		return out, meta, a.fwRuleDefaultSummary(p, src.Flows, verdicts)
	}
	return out, meta, ""
}

// 沿用关联查询的全部判定，不从单条流量或表格当前页推测整组结果。
func (a *App) fwRuleDefaultSummary(p fw.Policy, flows []fw.Flow, verdicts []fw.Verdict) string {
	if a.fw.policyErr != "" || p.Version == "" || p.ActiveRules == nil || len(p.Missing) != 0 {
		return "活动策略读取不完整，暂时无法确定默认动作。请重新读取策略。"
	}
	if len(flows) == 0 || len(flows) != len(verdicts) {
		return "缺少完整的来源条件，请按具体网卡和端口查看默认动作。"
	}
	var summary string
	for i, vd := range verdicts {
		f := flows[i]
		if f.Direction != fw.Inbound && f.Direction != fw.Outbound {
			return "来源方向未确定，请分别查看默认入站和出站动作。"
		}
		for _, prof := range p.Profiles {
			if (f.Profile == prof.Name || f.Profile == "" && prof.Active) && len(prof.Missing) > 0 {
				return "网络防护设置读取不完整，暂时无法确定默认动作。"
			}
		}
		var text string
		switch {
		case vd.Summary == fw.VerdictProtOff:
			text = "当前网络的防火墙已关闭。"
		case vd.Summary == fw.VerdictMixed:
			return "当前网络的默认动作不同，请按网卡和方向分别查看。"
		case vd.Unknown:
			return "缺少活动网络或默认动作的读取结果，请重新读取防护设置。"
		case vd.Summary == fw.VerdictBlock:
			text = "当前网络禁止全部外部访问。"
		case vd.Summary == fw.VerdictDefBlock || vd.Summary == fw.VerdictAllow:
			text = "当前网络的默认" + fwRuleDirLabel(f.Direction) + "动作：" + boolOnOff(vd.Summary == fw.VerdictAllow, "允许", "阻止")
		default:
			return "来源条件不足，请在防护设置中查看各网络的默认动作。"
		}
		if summary != "" && text != summary {
			return "各来源的防护设置或默认动作不同，请按网卡和方向分别查看。"
		}
		summary = text
	}
	return summary
}

func (a *App) fwRuleColumnTitle(v *fwViewState) string {
	if v.Source == nil || len(v.Source.Flows) == 0 {
		return "规则"
	}
	in, out := false, false
	for _, f := range v.Source.Flows {
		switch f.Direction {
		case fw.Inbound:
			in = true
		case fw.Outbound:
			out = true
		}
	}
	switch {
	case in && !out:
		return "入站规则"
	case out && !in:
		return "出站规则"
	default:
		return "规则"
	}
}

func (a *App) fwRuleMatches(r fw.Rule, tags []fw.Tag, v *fwViewState) bool {
	if !v.matchesProcess(fw.Process{Path: r.Program}) {
		return false
	}
	var tagNames []string
	for _, t := range tags {
		tagNames = append(tagNames, t.Name)
	}
	fields := []string{r.Name, r.Description, r.Origin, r.Group, r.Program, r.Service, r.LocalAddr, r.RemoteAddr, r.ID.Name, strings.Join(tagNames, " ")}
	if !fwMatches(v.Query, []string{r.LocalPort, r.RemotePort}, fields...) {
		return false
	}
	fv := v.Filters
	if d := fv["dir"]; d != "" && d != "全部方向" {
		if (d == "入站" && r.Direction != fw.Inbound) || (d == "出站" && r.Direction != fw.Outbound) {
			return false
		}
	}
	if act := fv["action"]; act != "" && act != "全部动作" {
		if (act == "允许" && r.Action != fw.Allow) || (act == "阻止" && r.Action != fw.Block) {
			return false
		}
	}
	switch fv["enabled"] {
	case "已启用":
		if !r.Enabled || containsStr(r.Missing, "Enabled") {
			return false
		}
	case "已停用":
		if r.Enabled || containsStr(r.Missing, "Enabled") {
			return false
		}
	}
	if o := fv["origin"]; o != "" && o != "全部来源" && r.Origin != o {
		return false
	}
	switch fv["writable"] {
	case "仅可编辑":
		if !r.Writable {
			return false
		}
	case "仅只读/受限":
		if r.Writable {
			return false
		}
	}
	if p := fv["proto"]; p != "" && p != "全部协议" {
		switch p {
		case fw.TCPUDP, "TCP 和 UDP":
			if r.Protocol != fw.TCP && r.Protocol != fw.UDP && r.Protocol != fw.TCPUDP {
				return false
			}
		case fw.TCP, fw.UDP:
			if r.Protocol != p && r.Protocol != fw.TCPUDP {
				return false
			}
		case "任意协议":
			if r.Protocol != fw.Any || r.Extra["MultiPortFilter"] != "" {
				return false
			}
		default:
			if r.Protocol != p {
				return false
			}
		}
		if containsStr(r.Missing, "Protocol") || containsStr(r.Missing, "Filter:port") {
			return false
		}
	}
	if id := trafficNormGUID(fv["nicGUID"]); id != "" {
		if !trafficContainsNormGUID(r.Interfaces, id) && !containsFoldStr(r.Interfaces, fw.Any) {
			return false
		}
	}
	switch fv["profile"] {
	case "域":
		if !containsStr(r.Profiles, fw.Domain) && !containsStr(r.Profiles, fw.Any) {
			return false
		}
	case "专用":
		if !containsStr(r.Profiles, fw.Private) && !containsStr(r.Profiles, fw.Any) {
			return false
		}
	case "公用":
		if !containsStr(r.Profiles, fw.Public) && !containsStr(r.Profiles, fw.Any) {
			return false
		}
	}
	if tg := fv["tag"]; tg == "未标记" {
		if len(tags) > 0 {
			return false
		}
	} else if tg != "" && tg != "全部标签" {
		found := false
		for _, t := range tags {
			if strings.EqualFold(t.Name, tg) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func containsStr(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func containsFoldStr(list []string, want string) bool {
	for _, s := range list {
		if strings.EqualFold(s, want) {
			return true
		}
	}
	return false
}

func (a *App) fwRulesFilterPanelHeight(w float32) float32 {
	rows := float32(2)
	if a.fwView().Source != nil && w < 820 {
		rows++
	}
	return rows*rowH + (rows-1)*4 + 8
}

func (a *App) fwRulesFilterPanel(c *ui.Context, v *fwViewState, st *fwRuleState, w float32, adapters []fw.Adapter) {
	h := a.fwRulesFilterPanelHeight(w)
	separate := v.Source != nil && w < 820
	bw := fwButtonWidth("清除筛选条件", "查看全部规则")
	actions := func() {
		button(c, "清除筛选条件", bw, func() {
			v.ClearFilters()
			st.filterPtrs = nil
		}).Shrink(0)
		if v.Source != nil {
			button(c, "查看全部规则", bw, func() {
				v.Source = nil
				v.ClearFilters()
				st.filterPtrs = nil
			}).Shrink(0)
		}
	}
	row := func(body func()) {
		ui.Row(c).Height(rowH).Shrink(0).Gap(8).AlignItems(ui.Center).Children(body)
	}
	ui.Column(c).Height(h).Shrink(0).Gap(4).PaddingY(4).BorderWidth(0, 0, 1, 0).BorderColor(colBorderSoft).Children(func() {
		row(func() {
			space := w - 26
			if !separate {
				space -= bw + 8
				if v.Source != nil {
					space -= bw + 8
				}
			}
			selW := min(175, (space-24)/4)
			fwFilterSelect(c, st, v, "dir", []string{"全部方向", "入站", "出站"}, selW)
			fwFilterSelect(c, st, v, "action", []string{"全部动作", "允许", "阻止"}, selW)
			fwFilterSelect(c, st, v, "enabled", []string{"全部状态", "已启用", "已停用"}, selW)
			fwFilterSelect(c, st, v, "origin", []string{"全部来源", fw.OriginNetShift, fw.OriginWindows, fw.OriginThirdPart, fw.OriginGPO, fw.OriginMDM, fw.OriginUnknown}, selW+24)
			if !separate {
				actions()
			}
		})
		row(func() {
			selW := min(175, (w-46)/4)
			fwFilterSelect(c, st, v, "writable", []string{"全部可编辑性", "仅可编辑", "仅只读/受限"}, selW)
			fwFilterSelect(c, st, v, "proto", []string{"全部协议", fw.TCP, fw.UDP, fwRuleProtoLabel(fw.TCPUDP), fw.ICMPv4, fw.ICMPv6, "任意协议"}, selW)
			fwFilterSelect(c, st, v, "profile", []string{"全部配置文件", "域", "专用", "公用"}, selW)
			nicW := w - 3*selW - 26
			if w >= 875 {
				nicW -= 44
			}
			trafficNICSelect(c, v, adapters, min(260, nicW))
			if w >= 875 {
				nsHelp(c, "筛选范围", "来源、搜索与筛选条件取交集。跨页勾选保留，隐藏项不参与批量操作。")
			}
		})
		if separate {
			row(actions)
		}
	})
}

type fwRuleSelection struct {
	total, writable, readonly, hidden int
	rules                             []fw.Rule
}

func (a *App) fwRuleSelection(st *fwRuleState, shown []fw.Rule) fwRuleSelection {
	var sel fwRuleSelection
	for _, b := range st.sel {
		if b != nil && *b {
			sel.total++
		}
	}
	if sel.total == 0 {
		return sel
	}
	sel.rules = a.fwSelectedRules(st, true, shown)
	for _, r := range sel.rules {
		if can, _ := fw.RulesCanToggleDelete(r); can {
			sel.writable++
		} else {
			sel.readonly++
		}
	}
	sel.hidden = sel.total - len(sel.rules)
	return sel
}

func (a *App) fwRuleSelectionBar(c *ui.Context, v *fwViewState, sel fwRuleSelection, st *fwRuleState) {
	txt := fmt.Sprintf("已选 %d    可写 %d    只读 %d    隐藏 %d", sel.total, sel.writable, sel.readonly, sel.hidden)
	nsTooltip(c, ui.Text(c, txt).FontSize(hintSize).FontFeatures("tnum").TextColor(colAccent).Shrink(0), "跨页勾选保留。可写和只读只统计当前筛选结果。隐藏项包含已消失的规则，均不参与处理。")
	ui.Spacer(c).Grow(1)
	disabled := a.fw.writing || a.fw.policy.Version == "" || len(sel.rules) == 0
	fwActionRow(c, 242, 5, func(bw float32) {
		fwAction(c, "标签", bw, colAccent, func() { a.fwOpenTags(sel.rules) }).Disabled(disabled)
		fwAction(c, "启用", bw, colAccent, func() { a.fwOpenBatchDialog(fw.Enable) }).Disabled(disabled)
		fwAction(c, "停用", bw, colAccent, func() { a.fwOpenBatchDialog(fw.Disable) }).Disabled(disabled)
		fwAction(c, "删除", bw, colDanger, func() { a.fwOpenBatchDialog(fw.Delete) }).Disabled(disabled)
		fwAction(c, "清除", bw, colLabel, func() { st.clearSelection(v) })
	})
}

func (a *App) fwSelectedRules(st *fwRuleState, visibleOnly bool, visible []fw.Rule) []fw.Rule {
	allowed := map[string]bool{}
	if visibleOnly {
		for _, r := range visible {
			allowed[r.Key()] = true
		}
	}
	var out []fw.Rule
	seen := map[string]bool{}
	for _, r := range a.fw.policy.Rules {
		k := r.Key()
		if st.selected(k) && fwRuleSelectable(r) && !seen[k] && (!visibleOnly || allowed[k]) {
			out = append(out, r)
			seen[k] = true
		}
	}
	return out
}

type fwRuleWidths struct {
	name, origin, ports, policy, tags, actions float32
}

func fwRuleColumnWidths(w float32) fwRuleWidths {
	cols := 5
	d := fwRuleWidths{actions: 150, policy: 116, tags: 100}
	if w >= 740 {
		cols++
		d.ports = min(208, w*0.22)
		d.tags = min(158, w*0.15)
		d.actions = 166
	} else if w < 620 {
		d.tags, d.actions = 72, 130
	}
	if w >= 1080 {
		cols++
		d.origin = 98
		d.tags = min(286, w*0.22)
	}
	d.name = fwGridWidth(w, cols) - 24 - d.actions - d.policy - d.tags - d.origin - d.ports
	return d
}

func (a *App) fwRulesTable(c *ui.Context, v *fwViewState, shown []fw.Rule, baseTotal int, tagsByKey map[string][]fw.Tag, badges map[string]string, relMeta map[string][2]string, adapters []fw.Adapter, w, room float32, empty string) {
	s := &a.fw
	isRelated := v.Source != nil
	if len(shown) == 0 {
		switch {
		case s.policyErr != "" && len(s.policy.Rules) == 0:
			toolEmpty(c, "shield", "策略读取失败，当前无法展示完整规则库", "查看上方详情后重试")
		case s.reading && s.policy.Version == "":
			toolEmpty(c, "shield", "正在加载 Windows 防火墙规则", "先显示规则名称，再补齐匹配条件")
		case baseTotal == 0 && isRelated:
			toolEmpty(c, "search", "来源条件下没有关联的规则", empty)
		case baseTotal == 0:
			toolEmpty(c, "shield", "暂无可见规则", "可刷新列表或在右上角新增规则")
		default:
			a.fwNoMatch(c)
		}
		return
	}

	titleCol := "规则"
	if isRelated {
		titleCol = a.fwRuleColumnTitle(v)
	}
	d := fwRuleColumnWidths(w)
	st := &s.rules
	ui.Column(c).Height(room).Shrink(0).Gap(5).Children(func() {
		visible := fwGridPage(v, shown, func(r fw.Rule) fwOrderKey {
			return fwRuleOrder(v.Sort, r, tagsByKey[r.Key()])
		})
		fwGridHead(c, func() {
			allChecked, selectable := true, false
			for _, r := range shown {
				if !fwRuleSelectable(r) {
					continue
				}
				selectable = true
				if !st.selected(r.Key()) {
					allChecked = false
					break
				}
			}
			if st.selAll == nil {
				st.selAll = new(bool)
			}
			*st.selAll = selectable && allChecked
			if ui.Checkbox(c, st.selAll, "").Label("全选当前筛选结果").Disabled(s.policy.Version == "" || !selectable).Width(24).Changed() {
				st.setMatchingSelected(v, shown, *st.selAll)
			}
			fwSortHeading(c, v, "name", titleCol, d.name, true)
			if d.origin > 0 {
				fwSortHeading(c, v, "origin", "来源", d.origin, false)
			}
			if d.ports > 0 {
				fwSortHeading(c, v, "port", "方向 / 端口", d.ports, false)
			}
			fwSortHeading(c, v, "policy", "策略", d.policy, false)
			fwSortHeading(c, v, "tags", "标签", d.tags, false)
			fwHeading(c, "操作", d.actions)
		})
		fwGridScroll(c, v, "防火墙规则列表", visible, func(r fw.Rule) {
			relInfo, hasRel := relMeta[r.Key()]
			a.fwRuleRow(c, v, r, tagsByKey[r.Key()], badges[r.Key()], adapters, d, hasRel, relInfo)
		})
	})
}

func (a *App) fwRuleRow(c *ui.Context, v *fwViewState, r fw.Rule, tags []fw.Tag, badge string, adapters []fw.Adapter, d fwRuleWidths, hasRel bool, relInfo [2]string) {
	st := &a.fw.rules
	key := r.Key()
	expanded := v.Expanded[key]
	ifaceText := fwRuleIfaceSummary(r, adapters)
	scope := strings.TrimSpace(strings.Join([]string{fwRuleDirLabel(r.Direction), fwRuleProtocolText(r), fwRulePortsSummary(r)}, " "))
	identityMissing := a.fw.policy.Version == "" || !fwRuleSelectable(r)
	if a.fw.reading && a.fw.policy.Version == "" && r.Protocol == "" {
		scope = fwRuleDirLabel(r.Direction) + "  正在读取条件"
	}
	var detail func()
	if expanded {
		detail = func() {
			ui.Column(c).Padding(6, 16).Gap(4).Background(colSurfaceSubtle).Children(func() {
				fwFormLine(c, "协议与端口", scope)
				fwFormLine(c, "地址", fwRuleScopeHint(r))
				fwFormLine(c, "程序", fwRuleCondition(r, r.Program, "全部程序", "Filter:application", "ApplicationName"))
				fwFormLine(c, "服务", fwRuleCondition(r, r.Service, "全部服务", "Filter:service", "ServiceName"))
				if r.ReadOnlyReason != "" {
					ui.Text(c, "限制说明："+r.ReadOnlyReason).FontSize(hintSize).TextColor(colWarn).Wrap()
				}
				if overlap := a.fwRuleOverlapSummary(r); overlap != "" {
					fwCaption(c, overlap)
				}
				if len(tags) > 0 {
					ui.Row(c).Gap(4).Wrap().Children(func() {
						for _, t := range tags {
							styledChip(c, t.Name, fwRuleTagColor(t.Color), identityMissing || a.fw.writing, func() {
								a.fwOpenTags([]fw.Rule{fw.CloneRule(r)})
							})
						}
					})
				}
				ui.Row(c).Gap(10).Children(func() {
					bw := fwButtonWidth("详情", "编辑")
					button(c, "详情", bw, func() { a.fwOpenRuleDetail(key) })
					button(c, "编辑", bw, func() { a.fwOpenEditorForRule(r) }).Disabled(identityMissing || !r.Writable || a.fw.writing)
					ui.Text(c, r.ID.Store+" / "+fwRuleShortID(r.ID.Name)).FontSize(hintSize).TextColor(colTextMuted)
				})
			})
		}
	}
	fwGridRow(c, "rule:"+key, expanded || st.selected(key), func() {
		selected := st.selected(key)
		if ui.Checkbox(c, &selected, "").Label("选择规则 " + r.Name + " " + fwRuleShortID(r.ID.Name)).Disabled(identityMissing).Width(24).Shrink(0).Changed() {
			st.setSelected(key, v, selected)
		}
		nameLine := r.Name
		if badge != "" {
			nameLine += "\n规则标识：" + fwRuleDash(r.ID.Name)
		}
		tip := strings.Join([]string{
			nameLine, "方向与端口：" + scope,
			"程序：" + fwRuleCondition(r, r.Program, "全部程序", "Filter:application", "ApplicationName"),
			"网络：" + ifaceText, "配置文件：" + fwRuleProfileCondition(r),
			"地址：" + fwRuleScopeHint(r), "规则来源：" + r.Origin,
		}, "\n")
		if hasRel {
			tip += "\n" + relInfo[0] + "：" + relInfo[1]
		}
		if badge == "" {
			nsTooltip(c, fwText(c, r.Name, d.name, true).TextAlign(ui.Start), tip)
		} else {
			nsTooltip(c, ui.Row(c).Width(d.name).Shrink(0).Gap(4).AlignItems(ui.Center), tip).Children(func() {
				longNameText(c, r.Name, "", bodySize, colText).Grow(1).MinWidth(0).FontWeight(weightMedium)
				ui.Text(c, badge).FontSize(hintSize).FontFeatures("tnum").TextColor(colLabel).Shrink(0).SingleLine()
			})
		}
		if d.origin > 0 {
			fwText(c, r.Origin, d.origin, false)
		}
		if d.ports > 0 {
			nsTooltip(c, fwData(c, scope, d.ports, false).TextColor(colLabel), scope+"\n"+fwRuleScopeHint(r))
		}
		state, tone := "已停用", trafficToneMuted
		if r.Enabled {
			state, tone = "已启用", trafficStatusTone(fwRuleActionLabel(r.Action))
		}
		if r.Enabled && r.Persistent && !r.Active && a.fw.policy.Version != "" {
			state, tone = "未生效", trafficToneWarn
		}
		if containsStr(r.Missing, "Enabled") {
			state, tone = "未读取", trafficToneWarn
		}
		nsTooltip(c, ui.Row(c).Width(d.policy).Shrink(0).Center().Gap(6), fwRuleActionLabel(r.Action)+"（"+state+"）\n"+tip+"\n"+r.ReadOnlyReason).Children(func() {
			trafficPill(c, firstNonEmptyUI(fwRuleActionLabel(r.Action), "待读取"), tone)
			ui.Text(c, state).FontSize(hintSize).TextColor(colLabel).SingleLine()
		})
		ui.Row(c).Width(d.tags).Shrink(0).Center().Gap(4).Children(func() {
			if len(tags) == 0 {
				nsTooltip(c, fwText(c, "—", d.tags, false), "未标记")
				return
			}
			n := min(3, len(tags), max(1, int((d.tags-38)/68)))
			avail := d.tags - float32(n-1)*4
			if len(tags) > n {
				avail -= 42
			}
			chipW := avail / float32(n)
			for _, tag := range tags[:n] {
				chip := nsTooltip(c, ui.ButtonBase(c).MaxWidth(chipW).Height(22).PaddingX(5).Center().Radius(ctrlRadius).Border(1, colBorderSoft).
					Background(colSurfaceSubtle), tag.Name).OnClick(func() { a.fwOpenTags([]fw.Rule{fw.CloneRule(r)}) }).Disabled(identityMissing || a.fw.writing)
				if chip.Hovered() {
					chip.BorderColor(colAccent)
				}
				chip.Children(func() {
					ui.Box(c).Size(6, 6).Radius(3).Shrink(0).MarginEnd(4).Background(fwRuleTagColor(tag.Color))
					longNameText(c, tag.Name, "", hintSize, colLabel).MaxWidth(max(0, chipW-22)).TextAlign(ui.Center)
				})
			}
			if len(tags) > n {
				nsTooltip(c, quickChip(c, fmt.Sprintf("+%d", len(tags)-n), false, func() { v.Expanded[key] = !expanded }), "展开查看全部标签")
			}
		})
		fwActionRow(c, d.actions, 3, func(bw float32) {
			fwAction(c, "标签", bw, colAccent, func() { a.fwOpenTags([]fw.Rule{fw.CloneRule(r)}) }).Disabled(a.fw.writing || identityMissing)
			can, why := fw.RulesCanToggleDelete(r)
			color := colDanger
			if !can {
				color = colTextMuted
			}
			nsTooltip(c, fwAction(c, "删除", bw, color, func() { a.fwRequestDeleteRule(r) }).Disabled(identityMissing || !can || a.fw.writing), firstNonEmptyUI(why, "预览删除这条规则"))
			nsTooltip(c, fwAction(c, "详情", bw, colLabel, func() { a.fwOpenRuleDetail(key) }), "详细条件、编辑、启停和关联端口")
		})
	}, detail)
}

func fwRuleAnyText(v, label string) string {
	if strings.TrimSpace(v) == "" {
		return "未读取"
	}
	if v == fw.Any {
		return label
	}
	return v
}

func fwRuleProtocolText(r fw.Rule) string {
	if r.Extra["MultiPortFilter"] != "" {
		return "多组协议"
	}
	if containsStr(r.Missing, "Filter:port") || containsStr(r.Missing, "Protocol") || r.Protocol == "" {
		return "协议未读取"
	}
	return fwRuleProtoLabel(r.Protocol)
}

func fwRuleScopeHint(r fw.Rule) string {
	if r.LocalAddr == "" || r.RemoteAddr == "" || containsStr(r.Missing, "Filter:address") || containsStr(r.Missing, "LocalAddresses") || containsStr(r.Missing, "RemoteAddresses") {
		return "地址条件未读取"
	}
	var parts []string
	if r.RemoteAddr != "" && r.RemoteAddr != fw.Any {
		parts = append(parts, "远端受限："+r.RemoteAddr)
	}
	if r.LocalAddr != "" && r.LocalAddr != fw.Any {
		parts = append(parts, "本地："+r.LocalAddr)
	}
	if len(parts) == 0 {
		return "地址未限定"
	}
	return strings.Join(parts, "    ")
}

// fwRuleOverlapSummary 给出轻量覆盖提示；完整判定仍以 Analyze 与变更预览为准。
func (a *App) fwRuleOverlapSummary(r fw.Rule) string {
	if r.Protocol != fw.TCP && r.Protocol != fw.UDP {
		return ""
	}
	count := 0
	for _, other := range a.fw.policy.ActiveRules {
		if other.Key() == r.Key() || !other.Enabled || other.Direction != r.Direction || other.Protocol != r.Protocol {
			continue
		}
		if other.LocalPort == fw.Any || r.LocalPort == fw.Any || fwPortStringsOverlap(other.LocalPort, r.LocalPort) {
			count++
		}
	}
	if count == 0 {
		return "同一方向与协议下未发现其他启用规则的端口重叠（以策略分析与预览为准）"
	}
	return fmt.Sprintf("另有 %d 条启用规则在协议/方向/本地端口上存在重叠可能，策略分析以 ActiveStore 判定为准", count)
}

func fwPortStringsOverlap(a, b string) bool {
	// 检查任一端点值是否被对方包含，避免误把不相交区间视为重叠。
	for _, p := range strings.Split(a, ",") {
		p = strings.TrimSpace(p)
		if p != "" && (fw.ContainsPort(b, p) || a == b) {
			return true
		}
	}
	return false
}

func (a *App) fwRequestDeleteRule(r fw.Rule) {
	can, reason := fw.RulesCanToggleDelete(r)
	if !can {
		a.fwDetails("该规则不可本地删除", reason+"\n\n你可以为该规则添加本地标签、查看关联端口，或在详情中另存为新的可管理草稿。")
		return
	}
	before := fw.CloneRule(r)
	steps := []fw.Step{{
		ID:     r.ID.Name,
		Kind:   fw.Delete,
		Before: &before,
		Reason: "用户在规则列表选择删除指定原生实例",
	}}
	a.fwPreview(fw.Request{
		Title:         "删除规则",
		Kind:          fw.Delete,
		PolicyVersion: a.fw.policy.Version,
		TagVersion:    a.fw.tags.Version,
		Steps:         steps,
	})
}

func (a *App) fwRequestToggleRule(r fw.Rule, enable bool) {
	can, reason := fw.RulesCanToggleDelete(r)
	if !can {
		a.fwDetails("该规则不可本地启停", reason)
		return
	}
	if r.Enabled == enable {
		a.fwNotice("规则「" + r.Name + "」已处于目标状态，未生成写入")
		return
	}
	before := fw.CloneRule(r)
	after := fw.CloneRule(r)
	after.Enabled = enable
	kind := fw.Disable
	if enable {
		kind = fw.Enable
	}
	a.fwPreview(fw.Request{
		Title:         fwRuleToggleTitle(enable),
		Kind:          kind,
		PolicyVersion: a.fw.policy.Version,
		TagVersion:    a.fw.tags.Version,
		Steps: []fw.Step{{
			ID:     r.ID.Name,
			Kind:   kind,
			Before: &before,
			After:  &after,
			Reason: "规则列表单条启停操作",
		}},
	})
}

func fwRuleToggleTitle(enable bool) string {
	if enable {
		return "启用规则"
	}
	return "停用规则"
}

func (a *App) fwOpenRuleCreateChooser() {
	if a.fw.writing {
		return
	}
	a.fwPush(fwDialog{
		Title: "新增防火墙规则", Cancel: "取消",
		Body: func(c *ui.Context) {
			fwFormLine(c, "入站规则", "控制其他设备对本机服务的访问。")
			fwFormLine(c, "出站规则", "控制本机程序对外部地址和服务的访问。")
		},
		Actions: func(c *ui.Context) {
			bw := fwButtonWidth("新增入站规则", "新增出站规则")
			button(c, "新增入站规则", bw, func() {
				a.fwPop()
				a.fwOpenNewRuleDraft(fw.Inbound)
			})
			button(c, "新增出站规则", bw, func() {
				a.fwPop()
				a.fwOpenNewRuleDraft(fw.Outbound)
			})
		},
	})
}

func (a *App) fwOpenNewRuleDraft(dir string) {
	draft := fw.Rule{
		Name:          "NetShift 规则",
		Direction:     dir,
		Action:        fw.Allow,
		Protocol:      fw.TCP,
		Program:       fw.Any,
		Service:       fw.Any,
		LocalAddr:     fw.Any,
		RemoteAddr:    fw.Any,
		LocalPort:     fw.Any,
		RemotePort:    fw.Any,
		Interfaces:    []string{fw.Any},
		Profiles:      []string{fw.Any},
		InterfaceType: fw.Any,
		Enabled:       true,
		Persistent:    true,
		ID: fw.RuleID{
			Device: a.fw.policy.Device,
			Source: fw.OriginNetShift,
			Store:  "PersistentStore",
		},
	}
	origin := []fw.Flow(nil)
	a.fwOpenEditor(fw.Request{
		Title:  "新增" + fwRuleDirLabel(dir) + "规则",
		Kind:   fw.Create,
		Steps:  []fw.Step{{Kind: fw.Create, After: &draft, Reason: "规则管理页新增"}},
		Origin: origin,
	})
}

func (a *App) fwOpenEditorForRule(r fw.Rule) {
	if !r.Writable {
		a.fwDetails("规则不可编辑", r.ReadOnlyReason+"\n\n可在详情中选择「另存为新草稿」创建独立规则，原件保持不变。")
		return
	}
	before := fw.CloneRule(r)
	draft := fw.CloneRule(r)
	a.fwOpenEditor(fw.Request{
		Title: "编辑规则",
		Kind:  fw.Edit,
		Steps: []fw.Step{{ID: r.ID.Name, Kind: fw.Edit, Before: &before, After: &draft}},
	})
}

// 批量操作对话框：冻结勾选与版本，先区分可执行/已符合/只读/消失，再明确确认子集。
type fwBatchState struct {
	kind          string
	keys          []string
	snapshot      map[string]fw.Rule
	policyVersion string
	tagVersion    string
	visibleKeys   map[string]bool
	hidden        []fw.Rule
	subsetOK      bool
	submitError   string
	expanded      map[string]bool
	pages         map[string]int
}

func (a *App) fwFreezeRuleBatch(kind string) *fwBatchState {
	shown, _, _, _ := a.fwRuleMatchesInView(a.fwView())
	bs := &fwBatchState{
		kind: kind, snapshot: map[string]fw.Rule{}, visibleKeys: map[string]bool{},
		policyVersion: a.fw.policy.Version, tagVersion: a.fw.tags.Version,
		expanded: map[string]bool{}, pages: map[string]int{},
	}
	for _, r := range shown {
		if fwRuleSelectable(r) {
			bs.visibleKeys[r.Key()] = true
		}
	}
	st := &a.fw.rules
	seen := map[string]bool{}
	for _, r := range a.fw.policy.Rules {
		k := r.Key()
		if !st.selected(k) || seen[k] {
			continue
		}
		seen[k] = true
		if !bs.visibleKeys[k] {
			bs.hidden = append(bs.hidden, fw.CloneRule(r))
			continue
		}
		bs.snapshot[k] = fw.CloneRule(r)
		bs.keys = append(bs.keys, k)
	}
	// 已消失项没有快照，只列在排除原因里。
	var missing []string
	for k := range st.sel {
		if st.selected(k) && !seen[k] {
			missing = append(missing, k)
		}
	}
	sort.Strings(missing)
	bs.keys = append(bs.keys, missing...)
	return bs
}

func (a *App) fwBatchProblem(bs *fwBatchState) string {
	if a.fw.writing {
		return "正在应用其他变更。"
	}
	if issue := a.fw.draftReadProblem(); issue != "" {
		return issue
	}
	if a.fw.policy.Version != bs.policyVersion || a.fw.tags.Version != bs.tagVersion {
		return "策略或标签已有变化，请返回调整勾选后重新预览。"
	}
	return ""
}

func (a *App) fwOpenBatchDialog(kind string) {
	if a.fw.writing {
		return
	}
	bs := a.fwFreezeRuleBatch(kind)
	if len(bs.keys) == 0 {
		a.fwNotice("当前筛选内没有已勾选规则")
		return
	}
	var group fwBatchGroup
	var dlg *fwDialog
	dlg = a.fwPush(fwDialog{
		Title: a.fwBatchActionVerb(kind), Width: 720,
		Body: func(c *ui.Context) {
			group = a.fwBatchClassify(bs)
			dlg.Error = firstNonEmptyUI(a.fwBatchProblem(bs), bs.submitError)
			a.fwBatchBody(c, bs, group)
		},
		Actions: func(c *ui.Context) {
			confirmSubset := group.needSubset() && !bs.subsetOK
			label := boolOnOff(confirmSubset, "仅处理可执行项", "生成变更预览")
			bw := fwButtonWidth("返回调整勾选", "仅处理可执行项", "生成变更预览")
			button(c, "返回调整勾选", bw, a.fwPop)
			primaryButton(c, label, bw, func() {
				if a.fwBatchProblem(bs) != "" {
					return
				}
				if confirmSubset {
					bs.subsetOK = true
					return
				}
				a.fwBatchPreview(bs)
			}).Disabled(len(group.exec) == 0 || dlg.Error != "")
		},
	})
}

func (a *App) fwBatchActionVerb(kind string) string {
	switch kind {
	case fw.Enable:
		return "批量启用"
	case fw.Disable:
		return "批量停用"
	case fw.Delete:
		return "批量删除"
	}
	return kind
}

type fwBatchGroup struct {
	exec     []fw.Rule
	already  []fw.Rule
	readonly []fw.Rule
	drifted  []fw.Rule
	gone     []string
}

func (g fwBatchGroup) needSubset() bool {
	return len(g.already)+len(g.readonly)+len(g.gone)+len(g.drifted) > 0
}

func (a *App) fwBatchClassify(bs *fwBatchState) fwBatchGroup {
	liveByKey := make(map[string]*fw.Rule, len(bs.snapshot))
	for i := range a.fw.policy.Rules {
		r := &a.fw.policy.Rules[i]
		k := r.Key()
		if _, selected := bs.snapshot[k]; selected {
			liveByKey[k] = r
		}
	}
	var g fwBatchGroup
	for _, k := range bs.keys {
		orig, hadSnap := bs.snapshot[k]
		cur, present := liveByKey[k]
		switch {
		case !hadSnap || !present:
			g.gone = append(g.gone, k)
		case cur.ID != orig.ID || cur.Instance != orig.Instance || cur.Version != orig.Version:
			g.drifted = append(g.drifted, *cur)
		case bs.kind == fw.Enable && cur.Enabled || bs.kind == fw.Disable && !cur.Enabled:
			g.already = append(g.already, *cur)
		default:
			if can, _ := fw.RulesCanToggleDelete(*cur); can {
				g.exec = append(g.exec, *cur)
			} else {
				g.readonly = append(g.readonly, *cur)
			}
		}
	}
	return g
}

func (a *App) fwBatchBody(c *ui.Context, bs *fwBatchState, g fwBatchGroup) {
	ui.Row(c).Gap(12).AlignItems(ui.Center).Wrap().Children(func() {
		ui.Text(c, fmt.Sprintf("可执行 %d 项", len(g.exec))).FontSize(bodySize).FontWeight(weightHeading).FontFeatures("tnum").TextColor(colText)
		if len(bs.hidden) > 0 {
			ui.Text(c, fmt.Sprintf("已排除筛选隐藏 %d 项", len(bs.hidden))).FontSize(hintSize).FontFeatures("tnum").TextColor(colLabel)
		}
	})
	if bs.kind == fw.Delete {
		fwChangeBanner(c, "删除选定规则后，其他规则和默认动作仍会生效。", colWarnBg, colWarnBorder, colWarn)
	}
	if len(g.exec) == 0 {
		fwCaption(c, "没有可执行项，请展开查看原因或返回调整勾选。")
	} else if g.needSubset() {
		fwCaption(c, boolOnOff(bs.subsetOK, "将只预览可执行项，其他勾选保持不变。", "请先确认仅处理可执行项，或返回调整勾选。"))
	}
	group := func(title, reason string, rules []fw.Rule, gone []string) {
		count := len(rules) + len(gone)
		if count == 0 {
			return
		}
		ui.Column(c.Key(title)).Gap(5).Padding(6, 10).Radius(ctrlRadius).Background(colSurfaceSubtle).Border(1, colBorderSoft).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, fmt.Sprintf("%s %d", title, count)).FontSize(bodySize).FontFeatures("tnum").FontWeight(weightMedium).TextColor(colText)
				ui.Spacer(c).Grow(1)
				label := boolOnOff(bs.expanded[title], "收起", "展开")
				fwAction(c, label, 54, colAccent, func() {
					bs.expanded[title] = !bs.expanded[title]
				}).Label(label + title)
			})
			if !bs.expanded[title] {
				return
			}
			fwCaption(c, reason)
			const pageSize = 30
			pages := (count + pageSize - 1) / pageSize
			page := min(bs.pages[title], pages-1)
			if pages > 1 {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					fwAction(c, "上页", 52, colAccent, func() { bs.pages[title] = page - 1 }).Disabled(page == 0).Label(title + "上页")
					ui.Text(c, fmt.Sprintf("%d / %d", page+1, pages)).FontSize(hintSize).FontFeatures("tnum").TextColor(colLabel)
					fwAction(c, "下页", 52, colAccent, func() { bs.pages[title] = page + 1 }).Disabled(page+1 >= pages).Label(title + "下页")
				})
			}
			for i := page * pageSize; i < min(count, (page+1)*pageSize); i++ {
				var r fw.Rule
				if len(gone) != 0 {
					var found bool
					if r, found = bs.snapshot[gone[i]]; !found {
						fwFormLine(c, "原实例标识", gone[i])
						continue
					}
				} else {
					r = rules[i]
				}
				detail := strings.Join([]string{r.Origin, fwRuleDirLabel(r.Direction), fwRuleProtocolText(r), fwRulePortsSummary(r)}, " ")
				if title == "只读/受限" {
					_, why := fw.RulesCanToggleDelete(r)
					detail = firstNonEmptyUI(why, r.ReadOnlyReason, "原生条件受限")
				}
				ui.Row(c).Gap(8).AlignItems(ui.Start).Children(func() {
					nsTooltip(c, ui.Text(c, r.Name).Grow(1).MinWidth(0).FontSize(bodySize).TextColor(colText).Wrap(), r.Name+"\n"+r.ID.Name)
					ui.Text(c, detail).Grow(1).MinWidth(0).FontSize(hintSize).FontFeatures("tnum").TextColor(colLabel).Wrap()
					nsTooltip(c, ui.Text(c, fwRuleShortID(r.ID.Name)).FontSize(hintSize).FontFeatures("tnum").TextColor(colTextMuted).Shrink(0), r.ID.Name)
				})
			}
		})
	}
	group("可处理", "只有这些规则会进入变更预览。", g.exec, nil)
	group("已符合", "规则已处于目标状态。", g.already, nil)
	group("只读/受限", "这些规则受策略或原生条件限制。", g.readonly, nil)
	group("已变更", "规则在勾选后已变化，请重新核对。", g.drifted, nil)
	group("已消失", "当前读数中已找不到原规则实例。", nil, g.gone)
	group("隐藏", "这些规则不在当前来源和筛选范围内。", bs.hidden, nil)
}

func (a *App) fwBatchRequest(bs *fwBatchState) (fw.Request, string) {
	if problem := a.fwBatchProblem(bs); problem != "" {
		return fw.Request{}, problem
	}
	g := a.fwBatchClassify(bs)
	if len(g.exec) == 0 {
		return fw.Request{}, "没有可执行项，未生成预览"
	}
	if g.needSubset() && !bs.subsetOK {
		return fw.Request{}, "请先确认仅处理可执行项。"
	}
	// 不使用页面上次绘制时的分类。筛选或来源在确认期间改变时，重新勾选再提交。
	shown, _, _, _ := a.fwRuleMatchesInView(a.fwView())
	current := a.fwSelectedRules(&a.fw.rules, true, shown)
	visible := make(map[string]bool, len(current))
	for _, r := range current {
		visible[r.Key()] = true
	}
	steps := make([]fw.Step, 0, len(g.exec))
	for i, live := range g.exec {
		key := live.Key()
		orig, ok := bs.snapshot[key]
		if !ok || !bs.visibleKeys[key] || !visible[key] {
			return fw.Request{}, "来源或勾选范围已变化，请返回调整勾选。"
		}
		before := fw.CloneRule(orig)
		step := fw.Step{
			ID:   fmt.Sprintf("batch-%d", i+1),
			Kind: bs.kind, Before: &before, Reason: a.fwBatchActionVerb(bs.kind),
		}
		if bs.kind != fw.Delete {
			after := fw.CloneRule(orig)
			after.Enabled = bs.kind == fw.Enable
			step.After = &after
		}
		steps = append(steps, step)
	}
	return fw.Request{
		Title: a.fwBatchActionVerb(bs.kind) + fmt.Sprintf("（%d 项）", len(steps)),
		Kind:  bs.kind, PolicyVersion: bs.policyVersion, TagVersion: bs.tagVersion, Steps: steps,
	}, ""
}

func (a *App) fwBatchPreview(bs *fwBatchState) {
	req, problem := a.fwBatchRequest(bs)
	if problem != "" {
		bs.submitError = problem
		a.fwNotice(problem)
		return
	}
	a.fwPreview(req)
}
