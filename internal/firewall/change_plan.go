package firewall

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

const (
	// 冲突严重程度：阻断、需选择、高风险确认、纯提示。
	ConflictBlocker = "blocker"
	ConflictChoice  = "choice"
	ConflictAck     = "ack"
	ConflictInfo    = "info"
)

type ChangeOption struct {
	ID, Label, Description string
	Disabled               bool
	Reason                 string
}

type ChangeConflict struct {
	ID       string
	ItemKey  string // 所属逻辑项；全局冲突为空
	Kind     string
	Severity string
	Title    string
	Detail   string
	StepIDs  []string
	Rules    []Rule // 冲突涉及的现有规则
	Options  []ChangeOption
	Selected string
	Resolved bool
}

type ChangePlanItem struct {
	Key           string
	Group         string // 有效执行组键（非空 Group 或独立项标识）
	Kind          string
	Object        string
	Origin        string
	Current       string
	Target        string
	Action        string
	Impact        string
	Reason        string
	TagsBefore    []Tag
	TagsAfter     []Tag
	TagChange     bool
	PureTag       bool
	Skipped       bool // 已符合目标，本次跳过写入
	Excluded      bool // 被排除（skip/仅处理可执行项/同组排除），本次不执行
	ExcludeReason string
	Steps         []Step // 该逻辑项包含的原生步骤（含冲突处理伴随步骤）
}

type ChangePlan struct {
	Steps                                                       []Step
	Items                                                       []ChangePlanItem
	Conflicts                                                   []ChangeConflict
	Blockers                                                    []string
	Warnings                                                    []string
	PureTags, Admin, HighRisk, NoDiff                           bool
	AddCount, EditCount, EnableCount, DisableCount, DeleteCount int
	TagCount, SettingCount, SkipCount, ConflictCount            int
}

type planWorkItem struct {
	key       string // 稳定逻辑键
	groupKey  string // 非空 caller Group 或自身 key
	origIndex int
	base      Step
	kind      string
	pureTag   bool
	item      ChangePlanItem
	steps     []Step // 应用冲突选择后输出的原生步骤
	skip      bool   // 已符合跳过
	excluded  bool
	exclWhy   string
	confIDs   []string // 关联的冲突 ID（按添加顺序）
}

func stepIsPureTag(s Step) bool {
	if s.ProfileBefore != nil || s.ProfileAfter != nil {
		return false
	}
	if s.Kind == Labels {
		return true
	}
	if s.Kind == "" && s.ChangeTags {
		return true
	}
	return false
}

func isRuleStepKind(k string) bool {
	switch k {
	case Create, Edit, Enable, Disable, Delete:
		return true
	}
	return false
}

func tagSliceEqual(a, b []Tag) bool {
	norm := func(in []Tag) []string {
		var out []string
		for _, t := range in {
			out = append(out, strings.ToLower(strings.TrimSpace(t.Name))+"="+strings.ToUpper(strings.TrimSpace(t.Color)))
		}
		slices.Sort(out)
		return out
	}
	return slices.Equal(norm(a), norm(b))
}

func tagsLabel(tags []Tag) string {
	if len(tags) == 0 {
		return "未标记"
	}
	names := make([]string, 0, len(tags))
	for _, t := range tags {
		names = append(names, t.Name)
	}
	return strings.Join(names, "、")
}

func profileSummary(p Profile) string {
	return strings.Join([]string{
		"防护 " + boolText(p.Enabled, "开启", "关闭"),
		"默认入站 " + actionLabel(p.DefaultInbound) + "，默认出站 " + actionLabel(p.DefaultOutbound),
		boolText(p.BlockAll, "阻止所有入站例外", "允许入站例外按规则"),
		"本地规则合并 " + boolText(p.MergeLocal, "开启", "关闭"),
		"活动 " + boolText(p.Active, "是", "否") + "，可写 " + boolText(p.Writable, "是", "否"),
	}, "；")
}

func cloneStepPtr(s Step) Step {
	out := s
	if s.Before != nil {
		b := *s.Before
		if s.Before.Extra != nil {
			b.Extra = map[string]string{}
			for k, v := range s.Before.Extra {
				b.Extra[k] = v
			}
		}
		b.Interfaces = slices.Clone(s.Before.Interfaces)
		b.Profiles = slices.Clone(s.Before.Profiles)
		b.Missing = slices.Clone(s.Before.Missing)
		out.Before = &b
	}
	if s.After != nil {
		a := *s.After
		if s.After.Extra != nil {
			a.Extra = map[string]string{}
			for k, v := range s.After.Extra {
				a.Extra[k] = v
			}
		}
		a.Interfaces = slices.Clone(s.After.Interfaces)
		a.Profiles = slices.Clone(s.After.Profiles)
		a.Missing = slices.Clone(s.After.Missing)
		out.After = &a
	}
	if s.ProfileBefore != nil {
		p := *s.ProfileBefore
		p.Local = map[string]string{}
		for k, v := range s.ProfileBefore.Local {
			p.Local[k] = v
		}
		out.ProfileBefore = &p
	}
	if s.ProfileAfter != nil {
		p := *s.ProfileAfter
		out.ProfileAfter = &p
	}
	out.TagsBefore = slices.Clone(s.TagsBefore)
	out.TagsAfter = slices.Clone(s.TagsAfter)
	return out
}

func findRuleExact(p Policy, target *Rule) (Rule, bool) {
	if target == nil || !target.ID.Valid() || target.Instance == "" {
		return Rule{}, false
	}
	var found Rule
	ok := false
	for _, r := range p.Rules {
		if target.ID == r.ID {
			if ok || r.Instance != target.Instance {
				return Rule{}, false
			}
			found, ok = r, true
		}
	}
	return found, ok
}

func findRuleByID(p Policy, id RuleID) (Rule, bool) {
	for _, r := range p.Rules {
		if id.Name != "" && r.ID.Name == id.Name {
			return r, true
		}
	}
	return Rule{}, false
}

func ruleObjectLabel(r Rule) string {
	name := strings.TrimSpace(r.Name)
	if name == "" {
		name = r.ID.Name
	}
	return fmt.Sprintf("%s（%s    内部标识 %s    尾段 %s）", name, ChangeRuleOrigin(r), r.ID.Name, shortRuleID(r))
}

func validateDraftFields(r Rule) string {
	if strings.TrimSpace(r.Name) == "" {
		return "名称去除首尾空白后不能为空"
	}
	proto := normProto(r.Protocol)
	if strings.TrimSpace(r.Program) == "" {
		return "程序字段为空：请明确填写完整程序路径，或明确选择任意（*）"
	}
	if prog := strings.TrimSpace(r.Program); !anyValue(prog) {
		if !strings.Contains(prog, "\\") && !strings.Contains(prog, "/") {
			return "程序需填写完整映像路径（当前仅为文件名或不完整路径：" + prog + "）"
		}
	}
	if strings.TrimSpace(r.Direction) == "" {
		return "方向未明确（入站或出站）"
	}
	if strings.TrimSpace(r.Action) == "" || (!strings.EqualFold(r.Action, Allow) && !strings.EqualFold(r.Action, Block)) {
		return "动作未明确（允许或阻止）"
	}
	if strings.TrimSpace(r.Protocol) == "" {
		return "协议未明确（明确任意协议请填写 *）"
	}
	if proto == TCP || proto == UDP || proto == TCPUDP || proto == Any {
		if strings.TrimSpace(r.LocalPort) == "" {
			return "本地端口为空：请填写端口/区间或明确填写任意（*）"
		}
		if strings.TrimSpace(r.RemotePort) == "" {
			return "远端端口为空：请填写端口/区间或明确填写任意（*），不得把空值当作任意"
		}
		if r.LocalPort != Any {
			if _, err := ParsePorts(r.LocalPort); err != nil {
				return "本地端口无效：" + err.Error()
			}
		}
		if r.RemotePort != Any {
			if _, err := ParsePorts(r.RemotePort); err != nil {
				return "远端端口无效：" + err.Error()
			}
		}
	}
	if strings.TrimSpace(r.LocalAddr) == "" || strings.TrimSpace(r.RemoteAddr) == "" {
		return "地址条件存在空值：请明确填写地址/网段或明确选择任意（*），空值不扩展为任意"
	}
	if r.Extra["AddressKeyword"] == "" {
		if _, err := canonicalAddressList(r.LocalAddr); err != nil {
			return "本地地址无效：" + err.Error()
		}
		if _, err := canonicalAddressList(r.RemoteAddr); err != nil {
			return "远端地址无效：" + err.Error()
		}
	}
	return ""
}

func editChanges(before, after Rule) bool {
	return !ChangeSameConditions(before, after) ||
		before.Name != after.Name || before.Description != after.Description || before.Group != after.Group
}

// 仅改变名称或说明时，原有访问条件、启用状态及规则归属全部保留。
// 仅在已有实例通过身份、权限和完整性检查后使用。
func metadataEdit(st Step) bool {
	b, a := st.Before, st.After
	return st.Kind == Edit && !st.Exclusive && !st.ResetDefault && b != nil && a != nil &&
		b.ID == a.ID && b.Instance != "" && a.Instance == b.Instance && b.Group == a.Group &&
		(b.Name != a.Name || b.Description != a.Description) &&
		len(b.Missing) == 0 && len(a.Missing) == 0 && maps.Equal(b.Extra, a.Extra) && b.Extra["UnsupportedConditions"] == "" &&
		a.Extra["UnsupportedConditions"] == "" && ChangeSameConditions(*b, *a)
}

func (wi *planWorkItem) metadataOnly() bool {
	return !wi.base.Exclusive && !wi.base.ResetDefault && len(wi.steps) == 1 && metadataEdit(wi.steps[0])
}

// 任意本地端口是一项需要确认的选择，不是发现了其他服务的证据。
// 只有实际观测到的同程序监听和已读取的规则才计入补充说明。
func programScopeSummary(target Rule, before *Rule, original string, listeners []Flow, rules []Rule) (string, string) {
	title := "确认程序的适用范围"
	var notes []string
	if normDir(target.Direction) == Outbound {
		title = "确认出站规则的适用范围"
		if anyValue(target.LocalPort) {
			notes = append(notes, "本地源端口不限，远端地址和服务端口仍按下方条件匹配。")
		}
	} else {
		ports := make([]string, 0)
		for _, f := range listeners {
			if f.LocalPort == 0 || !samePath(f.Process.Path, target.Program) {
				continue
			}
			port := strconv.Itoa(int(f.LocalPort))
			if !ContainsPort(original, port) && !ContainsPort(target.LocalPort, port) {
				ports = appendUniqueFold(ports, port)
			}
		}
		if len(ports) > 0 {
			notes = append(notes, "同一程序还监听以下端口："+strings.Join(limitStrings(ports, 8), "、")+"。")
		}
		if anyValue(target.LocalPort) {
			notes = append(notes, "规则不限本地端口，也会匹配以后符合条件的新端口。")
		}
	}
	n := 0
	for _, r := range rules {
		if samePath(r.Program, target.Program) && (before == nil || r.Key() != before.Key()) {
			n++
		}
	}
	if n > 0 {
		notes = append(notes, fmt.Sprintf("同一路径另有 %d 条规则。", n))
	}
	if len(notes) == 0 {
		notes = append(notes, "请核对该程序的协议、端口、地址和网卡范围。")
	}
	return title, strings.Join(notes, "")
}

// BuildChangePlan 根据冻结请求、完整策略与标签快照、冲突选项计算差异与可执行步骤。
// 纯函数式重建：不修改传入策略/请求；所有未决冲突保留给用户显式选择，绝不静默扩权。
func BuildChangePlan(ctx context.Context, req Request, p Policy, tags TagIndex, listeners []Flow, origSnap *Snapshot, choices map[string]string, onlyExecutable bool, idSeed string) ChangePlan {
	plan := ChangePlan{}
	if idSeed == "" {
		idSeed = NewChangeIDSeed()
	}
	idSeed = strings.TrimSuffix(idSeed, "-")
	usedNativeNames := map[string]bool{}
	for _, r := range p.Rules {
		if r.ID.Name != "" {
			usedNativeNames[strings.ToLower(r.ID.Name)] = true
		}
	}
	nameSeq := 0
	nextNativeName := func() string {
		for {
			nameSeq++
			n := fmt.Sprintf("%s-%04d", idSeed, nameSeq)
			if !usedNativeNames[strings.ToLower(n)] {
				usedNativeNames[strings.ToLower(n)] = true
				return n
			}
		}
	}

	var globalBlockers []string
	if req.PolicyVersion != "" && p.Version != "" && req.PolicyVersion != p.Version {
		globalBlockers = append(globalBlockers, fmt.Sprintf("策略版本已变化（预览冻结 %s，当前读取 %s），旧预览已失效，请重新预览", req.PolicyVersion, p.Version))
	}
	if req.TagVersion != "" && tags.Version != "" && req.TagVersion != tags.Version {
		// 标签版本过期只影响标签关联，系统步骤会在执行前复核；此处提示并要求重新预览纯标签请求。
		plan.Warnings = append(plan.Warnings, "预览标签版本与当前标签版本不同，涉及标签的步骤需按新读数核对")
	}

	if req.ParentID != "" || req.Kind == Restore || req.Kind == Undo {
		if origSnap == nil || req.ParentID == "" || origSnap.ID != req.ParentID {
			globalBlockers = append(globalBlockers, "恢复或撤销的原快照未能唯一定位")
		} else {
			if origSnap.Schema != SnapshotSchema {
				globalBlockers = append(globalBlockers, fmt.Sprintf("来源快照数据版本（%d）不受支持", origSnap.Schema))
			}
			if origSnap.Device == "" || p.Device == "" || origSnap.Device != p.Device {
				globalBlockers = append(globalBlockers, "来源快照所属设备与当前设备不一致，已阻止恢复/撤销")
			}
		}
	}

	// 1. 规范化输入步骤并去重（同一原生对象只执行一次）。
	dedupOrder := []string{}
	mergedSteps := map[string][]Step{}
	origIdxOf := map[string]int{}
	for i, raw := range req.Steps {
		s := cloneStepPtr(raw)
		if s.Kind == "" {
			switch {
			case s.ProfileBefore != nil || s.ProfileAfter != nil:
				s.Kind = Settings
			case stepIsPureTag(s):
				s.Kind = Labels
			case s.Before != nil && s.After == nil:
				s.Kind = Delete
			case s.Before == nil && s.After != nil:
				s.Kind = Create
			default:
				s.Kind = Edit
			}
		}
		key := ""
		switch {
		case s.Kind == Settings || s.ProfileBefore != nil || s.ProfileAfter != nil:
			pn := ""
			if s.ProfileBefore != nil {
				pn = s.ProfileBefore.Name
			} else if s.ProfileAfter != nil {
				pn = s.ProfileAfter.Name
			}
			key = "P:" + strings.ToLower(pn)
		case stepIsPureTag(s):
			if s.Before != nil {
				key = "T:" + s.Before.Key()
			} else {
				key = fmt.Sprintf("T:orphan:%d", i)
			}
		case s.Before != nil:
			key = "R:" + s.Before.Key()
		default:
			// 新建步骤不去重不同草稿项，除非 Before 指向同一原对象。
			key = fmt.Sprintf("C:%d", i)
		}
		if _, ok := mergedSteps[key]; !ok {
			dedupOrder = append(dedupOrder, key)
			origIdxOf[key] = i
		}
		mergedSteps[key] = append(mergedSteps[key], s)
	}

	var items []*planWorkItem
	conflicts := []ChangeConflict{}
	addConflict := func(c ChangeConflict) {
		c.Selected = choices[c.ID]
		if c.Severity == ConflictInfo {
			c.Resolved = true
			if c.Selected == "" {
				c.Selected = "info"
			}
		}
		conflicts = append(conflicts, c)
	}

	// 选项工厂。
	skipOpt := func(desc string) ChangeOption {
		return ChangeOption{ID: "skip", Label: "不处理此项", Description: desc}
	}
	editNote := "可在下方点击「返回高级编辑」调整草稿后重新生成预览。"

	for _, key := range dedupOrder {
		list := mergedSteps[key]
		wi := &planWorkItem{key: key, origIndex: origIdxOf[key], groupKey: key}
		base := list[0]
		if base.Group != "" {
			wi.groupKey = base.Group
		}
		wi.base = base
		wi.kind = base.Kind
		item := ChangePlanItem{
			Key: key, Group: wi.groupKey, Kind: base.Kind, Action: kindLabel(base.Kind),
			Reason: base.Reason,
		}

		// 多草稿指向同一目标时的冲突处理：同一对象只执行一次，冲突目标由用户确认。
		variantConflictID := "dup_variant|" + key
		if len(list) > 1 {
			variants := distinctVariants(list)
			if len(variants) > 1 {
				var desc []string
				for vi, v := range variants {
					desc = append(desc, fmt.Sprintf("方案 %d：%s（%s）", vi+1, kindLabel(v.Kind), summarizeVariantTarget(v)))
				}
				opts := []ChangeOption{
					{ID: "use_first", Label: "采用首个目标：" + kindLabel(variants[0].Kind), Description: summarizeVariantTarget(variants[0]) + "。同一原生对象只执行一次。"},
					skipOpt("跳过此对象的所有请求，返回列表调整选择后重新提交"),
				}
				c := ChangeConflict{
					ID: variantConflictID, ItemKey: key, Kind: "dup_variant", Severity: ConflictChoice,
					Title: "同一对象存在多个不同目标，需明确选择", Detail: strings.Join(desc, "；") + "。每个原生对象在单次计划中只执行一次。",
					Options: opts,
				}
				addConflict(c)
				wi.confIDs = append(wi.confIDs, c.ID)
				base = variants[0]
				wi.base = base
				wi.kind = base.Kind
				item.Kind = base.Kind
				item.Action = kindLabel(base.Kind)
			} else {
				merged := variants[0]
				for _, extra := range list[1:] {
					if extra.ChangeTags {
						merged.ChangeTags = true
						if merged.TagsAfter == nil {
							merged.TagsAfter = slices.Clone(extra.TagsAfter)
						}
					}
				}
				base = merged
				wi.base = merged
				wi.kind = merged.Kind
				item.Kind = merged.Kind
				item.Action = kindLabel(base.Kind)
			}
		}

		// 按类型构建基础步骤与初始项目内容。
		switch {
		case base.Kind == Settings || base.ProfileBefore != nil || base.ProfileAfter != nil:
			buildSettingsItem(wi, &item, base, p, addConflict)

		case stepIsPureTag(base):
			wi.pureTag = true
			item.PureTag = true
			buildPureTagItem(wi, &item, base, p, tags, req, addConflict)

		default:
			buildRuleBaseItem(ctx, wi, &item, base, p, tags, req, nextNativeName, addConflict)
		}
		if item.Object == "" {
			item.Object = wi.key
		}

		if wi.skip {
			item.Skipped = true
		}
		item.Steps = slices.Clone(wi.steps)
		// 暂存 item 指针于 workItem。
		wi.item = item
		items = append(items, wi)
	}

	// 2. 跨项/环境级冲突：共享进程、来宾地址、出站默认允许、独占补集、ResetDefault、宽允许、显式阻止、条件交集、受管配置。
	// 为避免 stepIDs 引用在重算时混乱，冲突与项通过 ItemKey 关联。
	// 冲突检测基于全部来源与完整策略，不受界面筛选影响。
	for _, wi := range items {
		if wi.pureTag || wi.kind == Settings || wi.metadataOnly() {
			continue
		}
		after := firstAfterRule(wi)
		if after == nil {
			continue
		}
		target := *after
		itemExclusive := wi.base.Exclusive

		// 共享进程与不可区分应用检查。
		if prog := strings.TrimSpace(target.Program); !anyValue(prog) {
			seenOriginApps := map[string]bool{}
			for _, f := range req.Origin {
				if !samePath(f.Process.Path, prog) {
					continue
				}
				if f.Process.App != "" {
					seenOriginApps[f.Process.App] = true
				}
			}
			if len(seenOriginApps) > 1 && anyValue(target.LocalPort) {
				c := ChangeConflict{
					ID: "shared_indist|" + wi.key, ItemKey: wi.key, Kind: "shared_process", Severity: ConflictBlocker,
					Title:   "现有条件不足以区分应用",
					Options: []ChangeOption{skipOpt("暂停单应用提交，仅保留高级编辑通道")},
				}
				c.Detail = "多个不同应用共享同一程序路径（" + strings.Join(sortedMapKeys(seenOriginApps), "、") + "，路径 " + prog + "），且目标未限定可区分的端口条件。" + editNote
				addConflict(c)
				wi.confIDs = append(wi.confIDs, c.ID)
			} else if req.WholeProgram || anyValue(target.LocalPort) {
				opts := []ChangeOption{}
				origPorts := originPortsForProgram(req.Origin, prog, wi.base.Before)
				if origPorts != "" {
					opts = append(opts, ChangeOption{ID: "limit_scope", Label: "仅限制原目标端口（" + origPorts + "）", Description: "保留协议、地址、网卡限制，仅对所选端口生效，其他共享同一程序的服务不受影响。"})
				} else if normDir(target.Direction) != Outbound {
					opts = append(opts, ChangeOption{ID: "limit_scope", Label: "仅限制原目标端口（缺少观测端口）", Disabled: true, Reason: "未从来源观测读到具体端口，请返回高级编辑手动限定"})
				}
				wpLabel := "确认整程序范围"
				if !req.WholeProgram {
					wpLabel = "确认对任意本地端口的规则生效"
				}
				opts = append(opts, ChangeOption{ID: "whole_program", Label: wpLabel, Description: "按所列范围应用规则，同一程序的其他匹配连接也可能受影响。"}, skipOpt("跳过此项，保持现有规则"))
				title, detail := programScopeSummary(target, wi.base.Before, origPorts, listeners, p.Rules)
				c := ChangeConflict{
					ID: "shared_process|" + wi.key, ItemKey: wi.key, Kind: "shared_process", Severity: ConflictChoice,
					Title: title, Options: opts, Detail: detail,
				}
				addConflict(c)
				wi.confIDs = append(wi.confIDs, c.ID)
			}
		}

		// 来宾地址与实际入接口核对（第九节、AC-45）。
		if normDir(target.Direction) == Inbound && strings.EqualFold(target.Action, Allow) && !anyValue(target.RemoteAddr) {
			var obsIPs []string
			var mismatchIfaces []string
			for _, f := range req.Origin {
				ip, ok := parseFlowAddr(f.RemoteAddr)
				if !ok || ip.Unmap().IsUnspecified() || normDir(f.Direction) != Inbound || f.Protocol == TCP && f.RemotePort == 0 {
					continue
				}
				plan.Warnings = appendUniqueFold(plan.Warnings, "共享源地址的设备会匹配同一条规则，来宾身份未验证。")
				if f.InterfaceInferred {
					plan.Warnings = appendUniqueFold(plan.Warnings, "网卡按本地地址推断，实际入接口未验证。")
				}
				st, _ := matchAddrCond(target.RemoteAddr, ip.Unmap().String(), "来源")
				if st != triYes {
					obsIPs = appendUniqueFold(obsIPs, ip.String())
				}
				if !f.InterfaceInferred && f.InterfaceGUID != "" && !isAnyInterfaces(target.Interfaces) && len(target.Interfaces) > 0 && !listHasFold(target.Interfaces, f.InterfaceGUID, true) {
					mismatchIfaces = appendUniqueFold(mismatchIfaces, f.InterfaceGUID)
				}
			}
			if len(obsIPs) > 0 || len(mismatchIfaces) > 0 {
				detail := ""
				if len(obsIPs) > 0 {
					detail += "实际来源 " + strings.Join(limitStrings(obsIPs, 5), "、") + " 不在填写的范围 " + target.RemoteAddr + " 内。旧地址可能继续获准，新地址仍可能受限。"
				}
				if len(mismatchIfaces) > 0 {
					detail += "实际接入网卡与所选网卡不同，请检查地址转换或同名换卡。当前无法确认来源设备。"
				}
				c := ChangeConflict{
					ID: "guest_addr|" + wi.key, ItemKey: wi.key, Kind: "guest_address", Severity: ConflictChoice,
					Title: "实际访问来源与配置不一致", Detail: detail,
					Options: []ChangeOption{
						{ID: "keep_addr", Label: "保留填写的地址和网卡", Description: "只使用填写的范围，不自动替换 IP 或扩大到整个网段。"},
						skipOpt("暂不确定来宾地址时跳过此项，保持原值"),
					},
				}
				addConflict(c)
				wi.confIDs = append(wi.confIDs, c.ID)
			}
		}

		// 出站默认允许环境：窄允许不是独占放行。
		if normDir(target.Direction) == Outbound && strings.EqualFold(target.Action, Allow) {
			for _, prof := range p.Profiles {
				if strings.EqualFold(prof.DefaultOutbound, Allow) && (listHasAny(target.Profiles) || ruleProfileListHas(target, prof.Name)) {
					if itemExclusive {
						opts := []ChangeOption{}
						cbOK, cbReason := complementDraftsValid(target)
						opts = append(opts, ChangeOption{ID: "block_complement", Label: "新增非目标远端的显式补集阻止", Description: "默认出站仍为允许时，只有显式补集阻止才能让「只允许该目标」成立。不修改全局默认动作。", Disabled: !cbOK, Reason: cbReason})
						opts = append(opts, ChangeOption{ID: "relax_to_normal", Label: "改为普通窄允许（不声称独占）", Description: "仅添加窄允许规则，其余目的地仍按默认允许出站访问，结果明确标注非独占。"}, skipOpt("跳过此项"))
						c := ChangeConflict{
							ID: "outbound_default|" + wi.key, ItemKey: wi.key, Kind: "outbound_default", Severity: ConflictChoice,
							Title: "默认出站为允许，窄允许不等于「仅允许该目标」", Detail: "配置文件 " + prof.Name + " 默认出站动作是允许。仅添加一条窄允许不会限制其他目标。请选择补集限制方案或明确改为普通窄允许（禁止顺带修改全局默认出站动作）。",
							Options: opts,
						}
						addConflict(c)
						wi.confIDs = append(wi.confIDs, c.ID)
					} else {
						addConflict(ChangeConflict{
							ID: "outbound_note|" + wi.key, ItemKey: wi.key, Kind: "outbound_default", Severity: ConflictInfo,
							Title: "默认出站允许环境下的普通窄允许", Detail: "配置文件 " + prof.Name + " 默认出站允许；此规则只限定目标路径/接口/远端组合，其他目标仍按默认允许访问，不作为独占放行结论。",
							Options: []ChangeOption{{ID: "info", Label: "已知悉"}},
						})
					}
					break
				}
			}
		}

		// 受管/未激活配置文件与接口适用性（非独占冲突，独占方案也共享该判断）。
		managedReasons := []string{}
		for _, pn := range targetProfilesForCheck(target, p) {
			prof := profileByName(p, pn)
			if prof == nil {
				continue
			}
			if !prof.Enabled {
				managedReasons = append(managedReasons, "配置文件 "+pn+" 的防护已关闭，写入后当前不生效")
			}
			if !prof.MergeLocal && !isGroupPolicyRule(target) {
				managedReasons = append(managedReasons, "配置文件 "+pn+" 未合并本地规则（MergeLocal 关闭）")
			}
		}
		if len(managedReasons) > 0 {
			c := ChangeConflict{
				ID: "managed_prof|" + wi.key, ItemKey: wi.key, Kind: "managed_profile", Severity: ConflictChoice,
				Title: "受管或防护关闭条件使本地写入难以立即生效", Detail: strings.Join(limitStrings(managedReasons, 5), "；") + "。禁止把未生效项列为已验证成功，执行时将按回读结果区分「已写入，当前未适用」。",
				Options: []ChangeOption{
					{ID: "write_na", Label: "知悉未生效风险并写入", Description: "仍按目标写入；回读若确认持久规则存在但未进入活动判定，将标为「已写入，当前未适用」，不计入已验证成功。"},
					skipOpt("暂不写入，跳过此项"),
				},
			}
			addConflict(c)
			wi.confIDs = append(wi.confIDs, c.ID)
		}

		notAppReasons := []string{}
		if !isAnyInterfaces(target.Interfaces) && len(target.Interfaces) > 0 {
			anyUp := false
			for _, g := range target.Interfaces {
				for _, ad := range p.Adapters {
					if normGUID(ad.GUID) == normGUID(g) && ad.Up {
						anyUp = true
					}
				}
			}
			if !anyUp {
				notAppReasons = append(notAppReasons, "指定接口当前均未连接或停用")
			}
		}
		if !listHasAny(target.Profiles) && len(target.Profiles) > 0 {
			anyActiveProf := false
			for _, pn := range target.Profiles {
				if prof := profileByName(p, pn); prof != nil && prof.Active {
					anyActiveProf = true
				}
			}
			if !anyActiveProf {
				notAppReasons = append(notAppReasons, "指定配置文件（"+strings.Join(target.Profiles, "/")+"）当前均未激活")
			}
		}
		if len(notAppReasons) > 0 && target.Enabled {
			c := ChangeConflict{
				ID: "not_applicable|" + wi.key, ItemKey: wi.key, Kind: "not_applicable", Severity: ConflictChoice,
				Title: "规则目标当前非活动环境，结果将列为「当前未适用」", Detail: strings.Join(notAppReasons, "；") + "。规则可写入持久存储，但不保证在当前流量上生效。",
				Options: []ChangeOption{
					{ID: "keep_noncurrent", Label: "保留为明确的非当前配置", Description: "用户明确写入非当前适用配置；结果标记「已写入，当前未适用」。"},
					skipOpt("跳过此项"),
				},
			}
			addConflict(c)
			wi.confIDs = append(wi.confIDs, c.ID)
		}
	}

	// 3. ResetDefault 与 Exclusive 独占补集（依赖自身目标及现有规则，独立于宽规则冲突，但若选窄化宽规则会合并处理）。
	for _, wi := range items {
		if wi.pureTag || wi.kind == Settings || wi.metadataOnly() || wi.skip && !wi.base.Exclusive {
			continue
		}
		after := firstAfterRule(wi)
		// ResetDefault：列出拟撤销的明确例外，并按剩余规则和默认策略重算。
		if wi.base.ResetDefault && !(wi.base.Kind == Delete && wi.base.Before != nil) {
			scope := scopeRuleFromItem(wi)
			exceptions := findExplicitAllowExceptions(p, scope)
			var desc []string
			writableCount := 0
			for _, ex := range exceptions {
				state := "可写"
				if !ex.Writable {
					state = "只读/受管，将保留"
				} else {
					writableCount++
				}
				desc = append(desc, fmt.Sprintf("「%s」本地端口 %s 远端 %s（%s）", ex.Name, nonEmptyRuleText(ex.LocalPort), nonEmptyRuleText(ex.RemoteAddr), state))
			}
			var opts []ChangeOption
			if writableCount > 0 {
				opts = append(opts, ChangeOption{ID: "revoke", Label: fmt.Sprintf("撤销明确例外（停用 %d 条可写例外规则）", writableCount), Description: "规则与本地标签保留，仅停用例外使剩余策略和默认动作接管；可通过撤销本次恢复。"})
			}
			opts = append(opts, ChangeOption{ID: "keep", Label: "保持原例外，不撤销", Description: "不改动现有例外规则，按剩余规则与默认策略重算预期效果。"}, skipOpt("跳过此项"))
			detail := "当前配置文件默认入站策略为基线，以下明确允许例外与该范围重叠："
			if len(desc) == 0 {
				detail = "该范围内未发现需要撤销的明确允许例外；将按剩余规则和配置文件默认动作重算。"
			} else {
				detail += strings.Join(limitStrings(desc, 12), "；")
			}
			c := ChangeConflict{
				ID: "reset_default|" + wi.key, ItemKey: wi.key, Kind: "reset_default", Severity: ConflictChoice,
				Title: "恢复默认需处理现有明确例外", Detail: detail, Options: opts, Rules: exceptions,
			}
			addConflict(c)
			wi.confIDs = append(wi.confIDs, c.ID)
		}

		if after != nil && wi.base.Exclusive && strings.EqualFold(after.Action, Allow) {
			cbOK, cbReason := complementDraftsValid(*after)
			wideRules := collectWideAllowsForItem(p, wi, *after, req.Origin)
			narrowOK := true
			narrowWhy := ""
			if after.Direction == Inbound {
				if len(p.Profiles) == 0 {
					narrowOK, narrowWhy = false, "缺少默认入站权限，无法确认其他来源是否被阻止。"
				}
				for _, profile := range p.Profiles {
					if !ruleProfileListHas(*after, profile.Name) {
						continue
					}
					if !profile.Enabled || len(profile.Missing) != 0 || profile.DefaultInbound == "" {
						narrowOK, narrowWhy = false, "当前网络设置不足以确认其他来源已被阻止。"
					} else if profile.DefaultInbound != Block {
						narrowOK, narrowWhy = false, "默认入站权限不限制其他来源，请选择阻止其他来源访问。"
					}
				}
			}
			for _, w := range wideRules {
				if !w.Writable || w.Extra["Package"] != "" || w.Extra["UnsupportedConditions"] != "" {
					narrowOK = false
					narrowWhy = "部分规则受管理或另有适用条件，无法安全调整。"
					break
				}
				if after.Direction == Inbound && (normPath(w.Program) != normPath(after.Program) ||
					normProto(w.Protocol) != normProto(after.Protocol) || w.Direction != Inbound ||
					normAddrsForCompare(w.LocalAddr) != normAddrsForCompare(after.LocalAddr) ||
					!strings.EqualFold(w.Service, after.Service) || normPortsForCompare(w.RemotePort) != normPortsForCompare(after.RemotePort) ||
					!stringSetsEqualFoldAny(w.Profiles, after.Profiles, false) || isAnyInterfaces(w.Interfaces) && !isAnyInterfaces(after.Interfaces)) {
					narrowOK, narrowWhy = false, "调整现有规则会影响其他程序、地址或网络。"
					break
				}
				if _, _, err := wideAllowReplacement(w, *after, p); err != nil {
					narrowOK = false
					narrowWhy = err.Error()
					break
				}
			}
			c := ChangeConflict{
				ID: "exclusive|" + wi.key, ItemKey: wi.key, Kind: "exclusive", Severity: ConflictChoice,
				Title: "其他来源的访问权限", Detail: "仅允许填写的来源。要保留原有权限，请返回选择「添加允许的 IP/网段」。",
				Rules: wideRules,
				Options: []ChangeOption{
					{ID: "block_complement", Label: "阻止其他来源访问", Description: "保留原有规则，新增阻止规则。", Disabled: !cbOK, Reason: cbReason},
					{ID: "narrow_wide", Label: "调整现有允许规则", Description: "按清单收紧现有规则，其他来源按网络默认权限处理。", Disabled: !narrowOK, Reason: narrowWhy},
				},
			}
			if after.Direction == Outbound {
				c.Title, c.Detail = "其他目标的访问权限", "选择如何处理指定目标以外的连接。"
				c.Options[0].Label = "阻止访问其他目标"
			} else if len(wideRules) == 0 {
				c.Options[1].Label = "沿用默认阻止策略"
				c.Options[1].Description = "当前没有额外放行的来源，不新增阻止规则。"
			}
			addConflict(c)
			wi.confIDs = append(wi.confIDs, c.ID)
		}
	}

	// 4. 针对目标规则的现有规则冲突：宽允许、显式阻止、同动作交集（与 Exclusive 选 narrow_wide 联动但分开列出宽规则明细时去重）。
	for _, wi := range items {
		if wi.pureTag || wi.kind == Settings || wi.metadataOnly() || wi.skip && !wi.base.Exclusive {
			continue
		}
		after := firstAfterRule(wi)
		if after == nil {
			continue
		}
		target := *after
		isExclusive := wi.base.Exclusive
		appendOnly := !isExclusive && wi.base.Kind == Create && strings.HasPrefix(wi.base.Group, "traffic-add-") &&
			target.Direction == Inbound && !anyValue(target.RemoteAddr)

		if strings.EqualFold(target.Action, Allow) && target.Enabled {
			var wideRules []Rule
			var blockRules []Rule
			var overlapAllowRules []Rule
			for _, r := range p.Rules {
				if wi.base.Before != nil && r.Key() == wi.base.Before.Key() {
					continue
				}
				if r.ID.Name != "" && wi.base.Before != nil && r.ID.Name == wi.base.Before.ID.Name {
					continue
				}
				if !r.Enabled || packageExcludedForTarget(r, target, req.Origin) {
					continue
				}
				overlap, _ := rulesOverlap(r, target)
				if !overlap {
					continue
				}
				switch {
				case strings.EqualFold(r.Action, Block):
					blockRules = append(blockRules, r)
				case strings.EqualFold(r.Action, Allow):
					if ruleWiderThan(r, target) {
						wideRules = append(wideRules, r)
					} else if ChangeSameConditions(r, target) {
						// 完全相同已在基础阶段处理。
					} else {
						overlapAllowRules = append(overlapAllowRules, r)
					}
				}
			}

			// 显式阻止覆盖拟允许流量。
			if len(blockRules) > 0 && appendOnly {
				addItemConflict(wi, addConflict, ChangeConflict{
					ID: "blocked_add|" + wi.key, Kind: "blocked_add", Severity: ConflictBlocker,
					Title: "现有阻止规则可能拦截填写的来源", Rules: blockRules,
					Detail: "请先核对阻止范围。添加允许规则会保留原有阻止规则。",
				})
			} else if len(blockRules) > 0 && !isExclusive {
				var opts []ChangeOption
				narrowOK, narrowWhy := blockNarrowBatchValid(blockRules, target, p)
				opts = append(opts, ChangeOption{ID: "narrow", Label: "只从阻止范围中移除本次要放行的流量", Description: "保留对其他端口、来源和网卡的拦截。", Disabled: !narrowOK, Reason: narrowWhy})
				opts = append(opts, ChangeOption{ID: "disable", Label: "停用冲突的可编辑规则，其他端口也可能受影响", Description: "整条规则将停用，其中的其他端口和来源也会失去这条规则的保护。", Disabled: slices.ContainsFunc(blockRules, func(r Rule) bool { return !r.Writable }), Reason: "包含只读规则，无法停用。"})
				opts = append(opts, ChangeOption{ID: "keep", Label: "保留原规则，继续拦截", Description: "允许规则仍会写入，匹配阻止规则的访问会被拦截。"})
				c := ChangeConflict{
					ID: "explicit_block|" + wi.key, ItemKey: wi.key, Kind: "explicit_block", Severity: ConflictChoice,
					Title:   fmt.Sprintf("本次放行与 %d 条阻止规则冲突", len(blockRules)),
					Detail:  "Windows 优先执行阻止规则。受组织管理的规则保持只读。",
					Options: opts, Rules: blockRules,
				}
				addConflict(c)
				wi.confIDs = append(wi.confIDs, c.ID)
			} else if len(blockRules) > 0 && isExclusive {
				// 独占方案同样需要说明已有显式阻止与目标允许重叠。
				c := ChangeConflict{
					ID: "explicit_block|" + wi.key, ItemKey: wi.key, Kind: "explicit_block", Severity: ConflictChoice,
					Title:  "现有阻止规则可能拦截填写的来源",
					Detail: "请先从阻止范围中移除需要允许的来源。",
					Options: []ChangeOption{
						{ID: "narrow", Label: "从阻止范围移除指定来源", Description: "保留其他来源和端口的阻止规则。", Disabled: func() bool { ok, _ := blockNarrowBatchValid(blockRules, target, p); return !ok }(), Reason: "现有规则不支持单独调整该范围。"},
					}, Rules: blockRules,
				}
				addConflict(c)
				wi.confIDs = append(wi.confIDs, c.ID)
			}

			// 宽允许冲突：非独占直接列出；独占在 exclusive 方案中联动处理，避免重复二选一。
			if appendOnly && len(wideRules)+len(overlapAllowRules) > 0 {
				related := append(wideRules, overlapAllowRules...)
				addConflict(ChangeConflict{
					ID: "existing_allow|" + wi.key, ItemKey: wi.key, Kind: "existing_allow", Severity: ConflictInfo,
					Title:  fmt.Sprintf("%d 条现有规则可能覆盖填写的来源", len(related)),
					Detail: "保留原有权限，仅追加允许规则。", Rules: related,
				})
			} else if len(wideRules) > 0 && !isExclusive {
				opts := buildWideAllowOptions(wideRules, target, p, true)
				c := ChangeConflict{
					ID: "wide_allow|" + wi.key, ItemKey: wi.key, Kind: "wide_allow", Severity: ConflictChoice,
					Title:   "其他规则也可能允许访问",
					Detail:  wideRulesExtraScopeText(wideRules, target, p),
					Options: opts, Rules: wideRules,
				}
				addConflict(c)
				wi.confIDs = append(wi.confIDs, c.ID)
			}

			// 同动作交集（非宽允许的情况）。
			if len(overlapAllowRules) > 0 && !appendOnly && !isExclusive {
				var opts []ChangeOption
				opts = append(opts, ChangeOption{ID: "keep", Label: "保留重叠规则，不合并删除", Description: "动作相同且单纯重复不触发合并删除；保留现有规则并写入目标规则。"})
				allWritable := true
				for _, r := range overlapAllowRules {
					if !r.Writable {
						allWritable = false
					}
				}
				opts = append(opts, ChangeOption{ID: "narrow", Label: "缩窄可写重叠规则到目标范围之外", Description: "保留无关端口与其他接口原条件。", Disabled: !allWritable, Reason: "包含只读/受管规则，不能统一缩窄"})
				addConflict(ChangeConflict{
					ID: "overlap_allow|" + wi.key, ItemKey: wi.key, Kind: "overlap_same_action", Severity: ConflictChoice,
					Title: "存在配置交集且动作相同的规则", Detail: "显示重叠段与额外开放范围，单纯重复不触发合并删除。",
					Options: opts, Rules: overlapAllowRules,
				})
				wi.confIDs = append(wi.confIDs, "overlap_allow|"+wi.key)
			}
		}

		// 恢复/撤销时的同名与标识歧义保护（FW-B04、AC-41、AC-50）。
		if (req.Kind == Restore || req.Kind == Undo) && wi.base.Before == nil {
			sameNameCount := 0
			for _, r := range p.Rules {
				if r.Name == target.Name && strings.TrimSpace(target.Name) != "" {
					sameNameCount++
				}
			}
			if sameNameCount > 0 {
				c := ChangeConflict{
					ID: "restore_name|" + wi.key, ItemKey: wi.key, Kind: "restore_name", Severity: ConflictChoice,
					Title:  fmt.Sprintf("当前已存在 %d 条同名对象，需重新确认对应关系", sameNameCount),
					Detail: "重建前查重发现同名规则。同名不代表同一实例，确认后将创建独立内部标识的新实例，不覆盖现有同名对象。",
					Options: []ChangeOption{
						{ID: "recreate_distinct", Label: "创建独立新实例，不覆盖同名项", Description: "新建后按实际回读的 Rule.Key() 重新关联选定标签；同名原对象保持不动。"},
						skipOpt("保留现场，跳过此项重建"),
					},
				}
				addConflict(c)
				wi.confIDs = append(wi.confIDs, c.ID)
			}
		}
	}

	// 5. 高风险变更统一显式确认（FW-A03、FW-R07）。
	highRiskDetails := []string{}
	for _, wi := range items {
		if wi.pureTag || wi.metadataOnly() {
			continue
		}
		for _, st := range wi.steps {
			if st.ProfileBefore != nil && st.ProfileAfter != nil {
				pb, pa := st.ProfileBefore, st.ProfileAfter
				if pb.Enabled && !pa.Enabled {
					highRiskDetails = append(highRiskDetails, "配置文件 "+pb.Name+" 将关闭防火墙总开关（影响关联活动网卡与远程管理）")
				}
				if !strings.EqualFold(pb.DefaultInbound, Allow) && strings.EqualFold(pa.DefaultInbound, Allow) {
					highRiskDetails = append(highRiskDetails, "配置文件 "+pb.Name+" 默认入站将由阻止改为允许（未匹配流量将全部放行）")
				}
				if strings.EqualFold(pb.DefaultOutbound, Allow) && strings.EqualFold(pa.DefaultOutbound, Block) {
					highRiskDetails = append(highRiskDetails, "配置文件 "+pb.Name+" 默认出站将由允许改为阻止（可能导致业务与远程连接中断）")
				}
				if !pb.BlockAll && pa.BlockAll {
					highRiskDetails = append(highRiskDetails, "配置文件 "+pb.Name+" 将启用阻止所有入站例外（所有入站允许规则均失效）")
				}
			}
			if st.After != nil && st.After.Enabled && strings.EqualFold(st.After.Action, Allow) &&
				normDir(st.After.Direction) == Inbound && anyValue(st.After.RemoteAddr) && anyValue(st.After.Program) && anyValue(st.After.LocalPort) {
				highRiskDetails = append(highRiskDetails, "规则「"+st.After.Name+"」对所有来源、所有程序、所有本地端口开放入站允许，属极高风险宽放行")
			}
		}
	}
	if len(highRiskDetails) > 0 {
		plan.HighRisk = true
		addConflict(ChangeConflict{
			ID: "high_risk|global", Kind: "high_risk", Severity: ConflictAck,
			Title: "高风险变更需额外确认影响", Detail: strings.Join(limitStrings(highRiskDetails, 10), "；"),
			Options: []ChangeOption{
				{ID: "ack", Label: "我已了解上述防护降低或业务中断风险，确认纳入本次变更", Description: "仍需点击最终确认按钮才会执行。"},
			},
		})
	}

	// 6. 重新应用选项计算最终步骤与排除项（含同组不可部分执行规则）。
	// 先刷新每个冲突的 Selected/Resolved 状态（conflicts 切片已完整，索引稳定）。
	for i := range conflicts {
		c := &conflicts[i]
		c.Selected = choices[c.ID]
		if c.Severity == ConflictInfo {
			c.Resolved = true
			continue
		}
		c.Resolved = validOptionSelected(*c)
	}

	excludedGroups := map[string]string{} // groupKey -> 原因
	// 第一轮：显式 skip 或 onlyExecutable 排除的组。
	for _, wi := range items {
		why := ""
		for _, cid := range wi.confIDs {
			if cp := findConflictByID(conflicts, cid); cp != nil {
				if cp.Selected == "skip" {
					why = "用户选择「不处理此项」"
					break
				}
			}
		}
		if onlyExecutable && !whyNonEmpty(why) {
			if unres := unresolvedItemConflicts(conflicts, wi); len(unres) > 0 {
				why = "仅处理可执行项：该项存在未解决冲突或不可执行条件"
			} else if itemHasIntrinsicSkipBlocker(*wi) {
				why = "仅处理可执行项：该项包含只读/缺失/实例冲突条件"
			}
		}
		if why != "" {
			wi.excluded = true
			wi.exclWhy = why
			excludedGroups[wi.groupKey] = why
		}
	}
	// 第二轮：Step.Group 相同的不可拆开部分执行 —— 同组任一项被排除则整组排除。
	for _, wi := range items {
		if why, ok := excludedGroups[wi.groupKey]; ok {
			wi.excluded = true
			if wi.exclWhy == "" {
				wi.exclWhy = "同组依赖项被排除（" + why + "），按规则整组不执行"
			}
		}
	}

	// 生成未排除项的最终原生步骤（基础步骤 + 冲突伴随步骤）。
	for _, wi := range items {
		if wi.excluded {
			wi.item.Excluded = true
			wi.item.ExcludeReason = wi.exclWhy
			wi.item.Group = effectiveGroupTag(wi)
			wi.item.Steps = nil
			// 清单保留被排除的对象及依赖关系；执行步骤仅从有效项生成。
			plan.Items = append(plan.Items, wi.item)
			continue
		}
		extraWarn, extraBlock := applyItemChoices(ctx, wi, conflicts, p, tags, req, choices, nextNativeName)
		wi.item.Steps = slices.Clone(wi.steps)
		for _, w := range extraWarn {
			plan.Warnings = append(plan.Warnings, w)
		}
		for _, b := range extraBlock {
			globalBlockers = append(globalBlockers, b)
		}

		// 检查关联冲突中未选择方案的非排除项（全局阻断项另行汇总）。
		for _, cid := range wi.confIDs {
			c := findConflictByID(conflicts, cid)
			if c == nil || c.Severity == ConflictInfo {
				continue
			}
			if !c.Resolved {
				if c.Severity == ConflictBlocker && !hasSkipOption(*c) {
					globalBlockers = append(globalBlockers, c.Title+"："+c.Detail)
				} else {
					globalBlockers = append(globalBlockers, "请选择处理方式："+c.Title)
				}
			}
		}
		wi.item.Skipped = wi.skip || (len(wi.steps) == 0 && !wi.excluded)
		if wi.item.Skipped && wi.item.Action != "已符合跳过" {
			wi.item.Action = kindLabel(wi.item.Kind) + "（跳过）"
		}
		wi.item.Group = effectiveGroupTag(wi)
		plan.Items = append(plan.Items, wi.item)
	}

	// 汇总全局阻断项（去重）。
	plan.Blockers = removeEmptyStrings(globalBlockers)
	plan.ConflictCount = 0
	for _, c := range conflicts {
		if c.Severity != ConflictInfo {
			plan.ConflictCount++
		}
	}
	plan.Conflicts = conflicts

	// 展平有效原生步骤并排序（组原子、保留安全边界优先、标签最后）。
	plan.Steps = flattenAndOrderSteps(plan.Items, tags, p)
	// 必须检查最终步骤，包括选择方案后才生成的阻止与拆分项。
	for _, step := range plan.Steps {
		if step.After == nil || stepIsPureTag(step) || metadataEdit(step) {
			continue
		}
		_, note, problem := ruleNetworkScope(p, *step.After)
		if problem != "" {
			plan.Blockers = appendUniqueFold(plan.Blockers, problem)
		} else if note != "" {
			plan.Warnings = appendUniqueFold(plan.Warnings, note)
		}
	}
	if !allStepsPureTag(plan.Steps) && len(plan.Steps) > 0 && (len(p.Missing) != 0 || p.ActiveRules == nil) {
		plan.Blockers = append(plan.Blockers, "策略来源不完整，请重新读取："+strings.Join(p.Missing, "、"))
	}
	computePlanCounts(&plan, items)

	plan.NoDiff = len(plan.Steps) == 0 && len(plan.Blockers) == 0 && len(excludedGroups) == 0
	plan.Admin = false
	plan.PureTags = true
	for _, s := range plan.Steps {
		if stepIsPureTag(s) {
			continue
		}
		plan.PureTags = false
		plan.Admin = true
	}
	if len(plan.Steps) == 0 {
		plan.PureTags = allStepsPureTag(req.Steps)
		plan.Admin = false
	}
	return plan
}

func whyNonEmpty(s string) bool { return s != "" }

func joinNotes(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	return a + "；" + b
}

func removeEmptyStrings(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range in {
		if strings.TrimSpace(s) == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func sortedMapKeys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
