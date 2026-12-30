package firewall

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

func cloneStepList(in []Step) []Step {
	out := make([]Step, 0, len(in))
	for _, s := range in {
		out = append(out, cloneStepPtr(s))
	}
	return out
}

func rebuildAfterForItem(ctx context.Context, wi *planWorkItem, after Rule, p Policy, nextNativeName func() string) ([]Step, error) {
	expanded, err := ExpandRule(ctx, p, after)
	if err != nil {
		return nil, err
	}
	if len(expanded) == 0 {
		return nil, fmt.Errorf("调整后规则展开结果为空")
	}
	base := wi.base
	var steps []Step
	primaryTags := slices.Clone(base.TagsAfter)
	if !base.ChangeTags && base.Before != nil {
		primaryTags = nil
	}
	for i, part := range expanded {
		pc := part
		if base.Kind == Edit && base.Before != nil && i == 0 {
			pc.ID = base.Before.ID
			bc := *base.Before
			st := Step{Kind: Edit, Before: &bc, After: &pc, ChangeTags: base.ChangeTags, TagsAfter: slices.Clone(primaryTags), Reason: base.Reason}
			if !st.ChangeTags {
				st.TagsAfter = nil
			}
			steps = append(steps, st)
		} else {
			pc.ID = freshCreateRuleID(pc.ID, p.Device, nextNativeName())
			st := Step{Kind: Create, After: &pc, ChangeTags: base.ChangeTags && len(primaryTags) > 0, TagsAfter: slices.Clone(primaryTags), Reason: base.Reason}
			steps = append(steps, st)
		}
	}
	return steps, nil
}

func stepsFromReplacement(w Rule, parts []Rule, p Policy, tags TagIndex, reason string, nextNativeName func() string) []Step {
	origTags := slices.Clone(tags.ByInstance[w.Key()])
	if len(parts) == 0 {
		wc := w
		dis := w
		dis.Enabled = false
		return []Step{{Kind: Disable, Before: &wc, After: &dis, Reason: reason + "（范围内无剩余部分，停用原规则）"}}
	}
	var out []Step
	for i, part := range parts {
		pc := part
		if i == 0 {
			pc.ID = w.ID
			wc := w
			out = append(out, Step{Kind: Edit, Before: &wc, After: &pc, Reason: reason + "（原实例承载保留部分）"})
		} else {
			pc.ID = freshCreateRuleID(pc.ID, p.Device, nextNativeName())
			pc.Enabled = w.Enabled
			out = append(out, Step{Kind: Create, After: &pc, ChangeTags: len(origTags) > 0, TagsAfter: slices.Clone(origTags), Reason: reason + "（无损拆分新建实例，继承原标签）"})
		}
	}
	return out
}

func narrowWideCompanions(ctx context.Context, wideRules []Rule, target Rule, p Policy, tags TagIndex, nextNativeName func() string) ([]Step, string, error) {
	_ = ctx
	var out []Step
	var notes []string
	handled := map[string]bool{}
	for _, w0 := range wideRules {
		w := w0
		k := "W:" + w.ID.Name
		if handled[k] {
			continue
		}
		handled[k] = true
		if !w.Writable {
			return nil, "", fmt.Errorf("宽规则「%s」只读或受管，不能缩窄", w.Name)
		}
		parts, note, err := wideAllowReplacement(w, target, p)
		if err != nil {
			return nil, "", err
		}
		origTags := tags.ByInstance[w.Key()]
		out = append(out, stepsFromReplacement(w, parts, p, tags, "收窄宽允许让出目标受限范围", nextNativeName)...)
		tagNote := "标签映射：原实例保留原标签 " + tagsLabel(origTags)
		if len(parts) > 1 {
			tagNote += "，新建拆分实例拟继承同一组标签（回读新实例身份后写入）"
		} else if len(parts) == 0 {
			tagNote += "（规则仅停用不删除，标签原样保留）"
		}
		if note != "" {
			note = note + "；"
		}
		notes = append(notes, "规则「"+w.Name+"」："+note+tagNote)
	}
	return out, strings.Join(notes, "；"), nil
}

func blockNarrowCompanions(blockRules []Rule, target Rule, p Policy, tags TagIndex, nextNativeName func() string) ([]Step, error) {
	var out []Step
	handled := map[string]bool{}
	for _, b0 := range blockRules {
		b := b0
		k := "B:" + b.ID.Name
		if handled[k] {
			continue
		}
		handled[k] = true
		if !b.Writable {
			return nil, fmt.Errorf("阻止规则「%s」只读或受管，不可修改", b.Name)
		}
		parts, _, err := blockNarrowReplacement(b, target, p)
		if err != nil {
			return nil, err
		}
		out = append(out, stepsFromReplacement(b, parts, p, tags, "收窄阻止规则使目标允许范围不被覆盖", nextNativeName)...)
	}
	return out, nil
}

func companionBlockCompanions(ctx context.Context, target Rule, p Policy, nextNativeName func() string) ([]Step, string, error) {
	drafts, err := complementBlockDrafts(target)
	if err != nil {
		return nil, "", err
	}
	var out []Step
	var rangesDesc []string
	for _, d := range drafts {
		ex, err := ExpandRule(ctx, p, d)
		if err != nil {
			return nil, "", err
		}
		for _, part := range ex {
			pc := part
			family := IPv4
			if strings.Contains(pc.RemoteAddr, ":") {
				family = IPv6
			}
			pc.Name = strings.TrimSuffix(strings.TrimSuffix(pc.Name, " IPv4"), " IPv6") + " " + family + " 阻止其他来源"
			pc.ID = freshCreateRuleID(pc.ID, p.Device, nextNativeName())
			pc.Enabled = true
			out = append(out, Step{Kind: Create, After: &pc, Reason: "阻止指定范围以外的 " + family + " 来源，保留本机回环。"})
			rangesDesc = append(rangesDesc, "远端 "+pc.RemoteAddr+" 端口 "+nonEmptyRuleText(pc.LocalPort))
		}
	}
	return out, "新增 " + fmt.Sprint(len(out)) + " 条补集阻止规则：" + strings.Join(limitStrings(rangesDesc, 4), "；"), nil
}

// 只有同一实际程序的全部来源证据都能排除包规则时，才从冲突分析移除。
func packageExcludedForTarget(r, target Rule, origins []Flow) bool {
	if r.Extra["Package"] == "" || anyValue(target.Program) {
		return false
	}
	found := false
	for _, f := range origins {
		if !samePath(f.Process.Path, target.Program) {
			continue
		}
		if !f.Process.Identified() || !packageExcludesProcess(r, f.Process) {
			return false
		}
		found = true
	}
	return found
}

func collectWideAllowsForItem(p Policy, wi *planWorkItem, target Rule, origins []Flow) []Rule {
	var wide []Rule
	scope := target
	if target.Direction == Inbound {
		// 只允许指定来源时，原来独立放行的其他地址也要处理。
		scope.RemoteAddr = Any
		if v4, v6, err := SplitAddresses(target.LocalAddr); err == nil {
			switch {
			case v4 != "" && v6 == "":
				scope.RemoteAddr = "0.0.0.0/0"
			case v6 != "" && v4 == "":
				scope.RemoteAddr = "::/0"
			}
		}
	}
	for _, r := range p.Rules {
		if wi.base.Before != nil && r.Key() == wi.base.Before.Key() {
			continue
		}
		if wi.base.Before != nil && r.ID.Name != "" && r.ID.Name == wi.base.Before.ID.Name {
			continue
		}
		if !r.Enabled || !strings.EqualFold(r.Action, Allow) {
			continue
		}
		if ok, _ := rulesOverlap(r, scope); !ok || packageExcludedForTarget(r, target, origins) {
			continue
		}
		if target.Direction == Inbound {
			if !anyValue(r.RemoteAddr) {
				remaining, _, err := subtractAddressRangesForSimple(r.RemoteAddr, target.RemoteAddr)
				if err == nil && remaining == "" {
					continue
				}
			}
			wide = append(wide, r)
			continue
		}
		if ruleWiderThan(r, target) {
			wide = append(wide, r)
		}
	}
	return wide
}

func applyItemChoices(ctx context.Context, wi *planWorkItem, conflicts []ChangeConflict, p Policy, tags TagIndex, req Request, choices map[string]string, nextNativeName func() string) (warns []string, blocks []string) {
	_ = choices
	steps := cloneStepList(wi.steps)
	var pre []Step
	handledRules := map[string]bool{}
	relaxedOutbound := false

	addBeforeSteps := func(in []Step) {
		// 跳过与基础步骤已修改同一 Before 的规则，避免同一对象重复执行。
		existing := map[string]bool{}
		for _, s := range steps {
			if s.Before != nil {
				existing["b:"+s.Before.Key()] = true
			}
		}
		for _, s := range in {
			if s.Before != nil && existing["b:"+s.Before.Key()] {
				continue
			}
			pre = append(pre, s)
			if s.Before != nil {
				existing["b:"+s.Before.Key()] = true
			}
		}
	}

	for _, cid := range wi.confIDs {
		cp := findConflictByID(conflicts, cid)
		if cp == nil || cp.Severity == ConflictInfo || !cp.Resolved {
			continue
		}
		sel := cp.Selected
		switch cp.Kind {
		case "shared_process":
			if sel == "limit_scope" && wi.base.After != nil {
				prog := strings.TrimSpace(wi.base.After.Program)
				ports := originPortsForProgram(req.Origin, prog, wi.base.Before)
				if ports == "" {
					blocks = append(blocks, "项目「"+wi.item.Object+"」无法限定原目标端口（无观测端口）")
					continue
				}
				na := *wi.base.After
				na.LocalPort = ports
				if rebuilt, err := rebuildAfterForItem(ctx, wi, na, p, nextNativeName); err == nil {
					steps = rebuilt
					wi.item.Target = ChangeDescribeRule(na)
					wi.item.Impact = joinNotes(wi.item.Impact, "已按选择将本地端口限定回原目标端口 "+ports+"，不扩大到整程序。")
				} else {
					blocks = append(blocks, "项目「"+wi.item.Object+"」端口限定展开失败："+err.Error())
				}
			} else if sel == "whole_program" {
				if req.WholeProgram {
					warns = append(warns, "已确认整程序范围，其他符合条件的服务和端口也可能受影响。")
				} else {
					warns = append(warns, "已确认不限制本地端口，其他条件按预览中的规则执行。")
				}
			}

		case "disabled_dup":
			if sel == "enable_existing" {
				target := wi.base.After
				if target != nil {
					if dis, ok := findIdenticalRule(p, *target, false); ok {
						bc, ac := dis, dis
						ac.Enabled = true
						steps = []Step{{Kind: Enable, Before: &bc, After: &ac, Reason: "复用并启用已存在的同条件停用规则"}}
						wi.item.Action = "启用现有"
						wi.item.Kind = Enable
						wi.item.Impact = "改为启用现有规则实例，不新建重复规则；原标签随实例保留。"
					}
				}
			}

		case "wide_allow", "overlap_same_action":
			target := firstAfterRule(wi)
			if target == nil {
				continue
			}
			switch sel {
			case "narrow":
				if cp.Kind == "wide_allow" {
					comp, note, err := narrowWideCompanions(ctx, cp.Rules, *target, p, tags, nextNativeName)
					if err != nil {
						blocks = append(blocks, "宽规则收窄方案受阻："+err.Error())
					} else {
						addBeforeSteps(comp)
						wi.item.Impact = joinNotes(wi.item.Impact, "标签映射与保留范围："+note)
					}
				} else {
					comp, note, err := narrowWideCompanions(ctx, cp.Rules, *target, p, tags, nextNativeName)
					if err != nil {
						blocks = append(blocks, "重叠规则缩窄失败："+err.Error())
					} else {
						addBeforeSteps(comp)
						wi.item.Impact = joinNotes(wi.item.Impact, note)
					}
				}
			case "disable":
				var dis []Step
				for _, w0 := range cp.Rules {
					w := w0
					if handledRules["wd:"+w.ID.Name] {
						continue
					}
					handledRules["wd:"+w.ID.Name] = true
					if !w.Writable {
						continue
					}
					wc, wa := w, w
					wa.Enabled = false
					dis = append(dis, Step{Kind: Disable, Before: &wc, After: &wa, Reason: "按用户选择停用宽允许规则"})
					if other, _ := portRangesOf(w.LocalPort); len(other) > 0 {
						tb, _ := portRangesOf(target.LocalPort)
						rem := portRangesText(subtractPortRangeList(other, tb))
						if rem != "" {
							wi.item.Impact = joinNotes(wi.item.Impact, fmt.Sprintf("注意：停用宽规则「%s」同时影响其其他端口（%s）。", w.Name, rem))
						}
					}
				}
				addBeforeSteps(dis)
				if kept := len(cp.Rules) - len(dis); kept > 0 {
					warns = append(warns, fmt.Sprintf("保留 %d 条未停用的规则，其他设备仍可能访问。", kept))
				}
				wi.item.Impact = joinNotes(wi.item.Impact, fmt.Sprintf("将停用 %d 条规则。", len(dis)))
			case "block_complement":
				comp, desc, err := companionBlockCompanions(ctx, *target, p, nextNativeName)
				if err != nil {
					blocks = append(blocks, "补集阻止生成失败："+err.Error())
				} else {
					addBeforeSteps(comp)
					wi.item.Impact = joinNotes(wi.item.Impact, "保留原宽规则不动；"+desc)
				}
			case "keep":
				if cp.Kind == "wide_allow" {
					warns = append(warns, "保留其他规则后，其他设备仍可能访问。")
					wi.item.Impact = joinNotes(wi.item.Impact, "保留其他规则。")
				} else {
					wi.item.Impact = joinNotes(wi.item.Impact, "保留重叠规则，未合并删除。")
				}
			}

		case "exclusive":
			target := firstAfterRule(wi)
			if target == nil {
				continue
			}
			switch sel {
			case "block_complement":
				comp, desc, err := companionBlockCompanions(ctx, *target, p, nextNativeName)
				if err != nil {
					blocks = append(blocks, "独占补集方案生成失败："+err.Error())
				} else {
					addBeforeSteps(comp)
					wi.item.Impact = joinNotes(wi.item.Impact, "独占采用补集方案："+desc+"；原规则对象保持不动，本机回环不在补集阻止内。")
				}
			case "narrow_wide":
				wide := cp.Rules
				comp, note, err := narrowWideCompanions(ctx, wide, *target, p, tags, nextNativeName)
				if err != nil {
					blocks = append(blocks, "独占宽规则收窄受阻："+err.Error())
				} else if len(comp) == 0 {
					wi.item.Impact = joinNotes(wi.item.Impact, "未发现需要收窄的重叠宽允许，独占范围主要由目标规则与默认动作界定。")
				} else {
					addBeforeSteps(comp)
					wi.item.Impact = joinNotes(wi.item.Impact, "独占采用宽规则无损收窄："+note+"（标签随原实例保留、新建实例按预览映射继承）")
				}
			}

		case "explicit_block":
			target := firstAfterRule(wi)
			if target == nil {
				continue
			}
			switch sel {
			case "narrow":
				comp, err := blockNarrowCompanions(cp.Rules, *target, p, tags, nextNativeName)
				if err != nil {
					blocks = append(blocks, "显式阻止收窄受阻："+err.Error())
				} else {
					addBeforeSteps(comp)
					wi.item.Impact = joinNotes(wi.item.Impact, "可写阻止规则已按无损拆分收窄至与目标允许互不重叠，其他来源与端口阻止保持不变。")
				}
			case "disable":
				var dis []Step
				for _, b0 := range cp.Rules {
					b := b0
					if !b.Writable {
						blocks = append(blocks, "阻止规则「"+b.Name+"」受管或只读（"+ChangeRuleOrigin(b)+"）无法停用，方案受阻。")
						continue
					}
					bc, ba := b, b
					ba.Enabled = false
					dis = append(dis, Step{Kind: Disable, Before: &bc, After: &ba, Reason: "按用户选择停用覆盖目标的显式阻止"})
				}
				addBeforeSteps(dis)
				wi.item.Impact = joinNotes(wi.item.Impact, "已选择停用上述显式阻止规则，其余作用域影响见上。")
			case "keep":
				wi.item.Impact = joinNotes(wi.item.Impact, "保留显式阻止现状：目标流量在策略上仍会被阻止（阻止优先），不声称有效放行。")
				warns = append(warns, "保留阻止规则后，匹配的访问仍会被拦截。涉及项目："+wi.item.Object)
				if wi.base.Exclusive {
					blocks = append(blocks, "独占/仅允许目标受现有显式阻止覆盖且未处理，方案受阻（"+strings.Join(blockRuleNames(cp.Rules), "、")+"）。")
				}
			}

		case "reset_default":
			if sel == "revoke" {
				var rev []Step
				nonWritable := 0
				for _, ex0 := range cp.Rules {
					ex := ex0
					if !ex.Writable {
						nonWritable++
						continue
					}
					if handledRules["rd:"+ex.ID.Name] {
						continue
					}
					handledRules["rd:"+ex.ID.Name] = true
					bc, ac := ex, ex
					ac.Enabled = false
					rev = append(rev, Step{Kind: Disable, Before: &bc, After: &ac, Reason: "撤销明确例外（恢复默认，保留规则与标签）"})
				}
				if wi.base.After == nil && wi.base.ResetDefault {
					steps = rev
				} else {
					addBeforeSteps(rev)
				}
				wi.item.Impact = joinNotes(wi.item.Impact, fmt.Sprintf("撤销方案：停用 %d 条明确例外（规则与标签保留，可通过撤销本次恢复）；%d 条只读/受管例外保留原样。", len(rev), nonWritable))
			} else if sel == "keep" {
				wi.item.Impact = joinNotes(wi.item.Impact, "保持现有明确例外不变。")
			}

		case "outbound_default":
			if sel == "block_complement" {
				target := firstAfterRule(wi)
				if target != nil {
					comp, desc, err := companionBlockCompanions(ctx, *target, p, nextNativeName)
					if err != nil {
						blocks = append(blocks, "出站补集方案生成失败："+err.Error())
					} else {
						addBeforeSteps(comp)
						wi.item.Impact = joinNotes(wi.item.Impact, desc)
					}
				}
			} else if sel == "relax_to_normal" {
				relaxedOutbound = true
				wi.item.Impact = joinNotes(wi.item.Impact, "已按用户明确选择作为普通窄允许处理：不修改默认出站，不标为独占放行。")
			}

		case "managed_profile":
			if sel == "write_na" {
				wi.item.Impact = joinNotes(wi.item.Impact, "用户已知悉受管/防护关闭条件；回读结果按实际活动状态标记（当前未适用不计入已验证）。")
			}
		case "not_applicable":
			if sel == "keep_noncurrent" {
				wi.item.Impact = joinNotes(wi.item.Impact, "用户明确保留为当前非适用配置；结果将列「当前未适用」。")
			}
		case "guest_address":
			if sel == "keep_addr" {
				wi.item.Impact = joinNotes(wi.item.Impact, "保留配置的来源地址与接口，不改为观测源或子网；实际来宾访问另记验证。")
			}
		}
	}

	// 生效中的阻止规则不能先停用再逐个改过滤器。将替换显式列为同组
	// 两步，先确认新对象及其标签映射，再精确删除旧对象。
	var combined []Step
	for _, st := range append(pre, steps...) {
		if st.Kind != Edit || st.Before == nil || st.After == nil || !st.Before.Enabled ||
			st.Before.Action != Block || ChangeSameConditions(*st.Before, *st.After) {
			combined = append(combined, st)
			continue
		}
		original := st.Before
		next := CloneRule(*st.After)
		next.ID = freshCreateRuleID(RuleID{}, p.Device, nextNativeName())
		next.Instance, next.Version = "", ""
		next.Active = false
		oldTags := slices.Clone(tags.ByInstance[original.Key()])
		newTags := oldTags
		if st.ChangeTags {
			newTags = slices.Clone(st.TagsAfter)
		}
		combined = append(combined,
			Step{Kind: Create, After: &next, ChangeTags: len(newTags) != 0, TagsAfter: newTags, Reason: "先建立替换项：" + st.Reason},
			Step{Kind: Delete, Before: original, TagsBefore: oldTags, Reason: "替换项回读后移除原阻止规则"})
		wi.item.Impact = joinNotes(wi.item.Impact, "阻止规则替换："+original.ID.Name+" → "+next.ID.Name+"。先建立新项并核对标签映射，再删除原项。")
	}
	// 去重同一组内完全相同的目标操作。
	var dedup []Step
	seenOp := map[string]bool{}
	for _, s := range combined {
		s.Exclusive = false
		s.ResetDefault = false
		if relaxedOutbound {
			s.Exclusive = false
		}
		key := s.Kind + "|"
		if s.Before != nil {
			key += s.Before.Key()
		}
		if s.After != nil {
			key += "|" + s.After.ID.Name + "|" + normPortsForCompare(s.After.LocalPort) + "|" + normAddrsForCompare(s.After.RemoteAddr)
		}
		if s.ProfileAfter != nil {
			key += s.ProfileAfter.Name
		}
		if seenOp[key] {
			continue
		}
		seenOp[key] = true
		dedup = append(dedup, s)
	}
	gTag := wi.base.Group
	if gTag == "" && len(dedup) > 1 {
		gTag = "grp|" + wi.key
	}
	for i := range dedup {
		dedup[i].Group = gTag
		dedup[i].ID = fmt.Sprintf("it-%04d-%02d", wi.origIndex, i+1)
	}
	wi.steps = dedup
	if len(dedup) != 0 {
		wi.skip, wi.item.Skipped = false, false
	}
	wi.item.Steps = slices.Clone(dedup)
	wi.item.Group = gTag

	// 基于本项调整后的步骤做策略模拟重算，给出预期判定与「删除后仍可能允许」提示。
	if wi.metadataOnly() {
		wi.item.Impact = "访问权限不变。"
	} else if len(dedup) > 0 || wi.item.Current != "" {
		sim := simulatePolicyWithSteps(p, dedup)
		var probe *Flow
		var label string
		if wi.base.Exclusive && wi.base.After != nil {
			f := probeFlowForRule(*wi.base.After)
			probe = &f
			label = "指定来源的预计访问权限"
		} else if len(wi.steps) > 0 && wi.steps[0].After != nil && wi.item.Kind != Settings {
			f := probeFlowForRule(*wi.steps[0].After)
			probe = &f
			label = "调整后目标流量预期策略判定"
		} else if wi.base.Before != nil {
			f := probeFlowForRule(*wi.base.Before)
			probe = &f
			label = "变更后原流量预期策略判定"
		}
		if probe != nil {
			v := Analyze(sim, *probe)
			wi.item.Impact = joinNotes(wi.item.Impact, fmt.Sprintf("%s：%s（%s）", label, v.Summary, shortVerdictReason(v)))
			if wi.item.Kind == Delete && (v.Summary == VerdictAllow || v.Summary == VerdictOnlyIP) {
				warns = append(warns, "删除后仍可能允许："+wi.item.Object+"（"+v.Reason+"）")
				wi.item.Impact = joinNotes(wi.item.Impact, "提示：删除后仍可能允许（其他允许规则或默认动作仍覆盖）")
			}
		}
	}
	return warns, blocks
}

func shortVerdictReason(v Verdict) string {
	r := v.Reason
	runes := []rune(r)
	if len(runes) > 110 {
		return string(runes[:110]) + "…"
	}
	if strings.TrimSpace(r) == "" {
		return "详见判定依据"
	}
	return r
}

func blockRuleNames(rules []Rule) []string {
	var out []string
	for _, r := range rules {
		out = append(out, r.Name)
	}
	return out
}

func firstIPText(addrs string) string {
	if anyValue(addrs) {
		return ""
	}
	ranges, err := ParseAddresses(addrs)
	if err != nil || len(ranges) == 0 {
		return ""
	}
	return ranges[0].First.String()
}

func firstPortNum(ports string) uint16 {
	if anyValue(ports) {
		return 0
	}
	ranges, err := ParsePorts(ports)
	if err != nil || len(ranges) == 0 {
		return 0
	}
	return ranges[0].First
}

func probeFlowForRule(r Rule) Flow {
	f := Flow{
		Direction:  normDir(r.Direction),
		Protocol:   normProto(r.Protocol),
		LocalPort:  firstPortNum(r.LocalPort),
		RemotePort: firstPortNum(r.RemotePort),
		LocalAddr:  firstIPText(r.LocalAddr),
		RemoteAddr: firstIPText(r.RemoteAddr),
		Service:    r.Service,
	}
	if f.Protocol == Any {
		f.Protocol = TCP
	}
	if len(r.Interfaces) > 0 && !listHasAny(r.Interfaces) {
		f.InterfaceGUID = r.Interfaces[0]
	}
	if len(r.Profiles) > 0 && !listHasAny(r.Profiles) {
		f.Profile = r.Profiles[0]
	}
	// 分析器按规则条件反推代表流：Program 填规则程序确保命中规则本身。
	if !anyValue(r.Program) {
		f.Process.Path = r.Program
	}
	return f
}

// simulatePolicyWithSteps 在内存中把计划步骤应用到策略副本上，供预览重算预期判定。
func simulatePolicyWithSteps(p Policy, steps []Step) Policy {
	sim := p
	sim.Rules = slices.Clone(p.Rules)
	sim.Profiles = slices.Clone(p.Profiles)
	sim.ActiveRules = nil
	for _, s := range steps {
		if s.Kind == Settings && s.ProfileAfter != nil {
			for i := range sim.Profiles {
				if strings.EqualFold(sim.Profiles[i].Name, s.ProfileAfter.Name) {
					sim.Profiles[i].Enabled = s.ProfileAfter.Enabled
					sim.Profiles[i].DefaultInbound = s.ProfileAfter.DefaultInbound
					sim.Profiles[i].DefaultOutbound = s.ProfileAfter.DefaultOutbound
					sim.Profiles[i].BlockAll = s.ProfileAfter.BlockAll
					sim.Profiles[i].MergeLocal = s.ProfileAfter.MergeLocal
				}
			}
			continue
		}
		if stepIsPureTag(s) {
			continue
		}
		switch s.Kind {
		case Create:
			if s.After != nil {
				r := *s.After
				r.Active = r.Enabled
				sim.Rules = append(sim.Rules, r)
			}
		case Edit, Enable, Disable:
			if s.After == nil {
				continue
			}
			idx := -1
			for i, r := range sim.Rules {
				if s.Before != nil && r.Key() == s.Before.Key() {
					idx = i
					break
				}
			}
			r := *s.After
			if idx >= 0 {
				r.Instance = sim.Rules[idx].Instance
				r.ID = sim.Rules[idx].ID
				r.Active = r.Enabled
				sim.Rules[idx] = r
			} else {
				r.Active = r.Enabled
				sim.Rules = append(sim.Rules, r)
			}
		case Delete:
			if s.Before == nil {
				continue
			}
			sim.Rules = slices.DeleteFunc(sim.Rules, func(r Rule) bool {
				return r.Key() == s.Before.Key()
			})
		}
	}
	// 模拟 ActiveRules：简单按 Enabled + 规则在 ActiveRules 中原有成员或新创建且条件适用估算，
	// 仅用于预览提示；正式回读与 Analyze 仍以真实 ActiveRules 为准。
	for i := range sim.Rules {
		sim.Rules[i].Active = sim.Rules[i].Enabled
	}
	sim.ActiveRules = activeRulesForSimulation(sim)
	return sim
}

func activeRulesForSimulation(p Policy) []Rule {
	var out []Rule
	for _, r := range p.Rules {
		if !r.Enabled {
			continue
		}
		expect, _ := ruleExpectedActive(p, r)
		if expect || listHasAny(r.Profiles) {
			out = append(out, r)
		}
	}
	return out
}

func flattenAndOrderSteps(items []ChangePlanItem, tags TagIndex, p Policy) []Step {
	_ = tags
	_ = p
	type stepWrap struct {
		step Step
		seq  int
	}
	var flat []stepWrap
	seq := 0
	for _, it := range items {
		if it.Skipped || it.Excluded {
			continue
		}
		for _, s := range it.Steps {
			c := cloneStepPtr(s)
			c.Exclusive = false
			c.ResetDefault = false
			flat = append(flat, stepWrap{step: c, seq: seq})
			seq++
		}
	}
	type groupWrap struct {
		key   string
		rank  int
		first int
		steps []stepWrap
	}
	groups := map[string]*groupWrap{}
	var orderKeys []string
	for _, fw := range flat {
		gk := fw.step.Group
		if gk == "" {
			gk = fmt.Sprintf("__solo__%d", fw.seq)
		}
		g, ok := groups[gk]
		if !ok {
			g = &groupWrap{key: gk, rank: stepSafetyRank(fw.step), first: fw.seq}
			groups[gk] = g
			orderKeys = append(orderKeys, gk)
		}
		g.steps = append(g.steps, fw)
		if r := stepSafetyRank(fw.step); r < g.rank {
			g.rank = r
		}
		if fw.seq < g.first {
			g.first = fw.seq
		}
	}
	_ = orderKeys
	var orderedGroups []*groupWrap
	for _, k := range orderKeys {
		orderedGroups = append(orderedGroups, groups[k])
	}
	slices.SortStableFunc(orderedGroups, func(a, b *groupWrap) int {
		if a.rank != b.rank {
			return a.rank - b.rank
		}
		return a.first - b.first
	})
	var out []Step
	for _, g := range orderedGroups {
		slices.SortStableFunc(g.steps, func(a, b stepWrap) int {
			ra, rb := stepSafetyRank(a.step), stepSafetyRank(b.step)
			if ra != rb {
				return ra - rb
			}
			return a.seq - b.seq
		})
		for _, sw := range g.steps {
			out = append(out, sw.step)
		}
	}
	// 保留 item 内已分配的稳定 Step.ID，使预览项与实际执行 Result.StepID 一一对应。
	for i := range out {
		if out[i].ID == "" {
			out[i].ID = fmt.Sprintf("st-%04d", i+1)
		}
	}
	return out
}

func stepSafetyRank(s Step) int {
	if stepIsPureTag(s) {
		return 100
	}
	if s.Kind == Settings || s.ProfileBefore != nil {
		return 80
	}
	switch s.Kind {
	case Create:
		if s.After != nil && strings.EqualFold(s.After.Action, Block) {
			return 0
		}
		return 40
	case Enable:
		return 10
	case Disable:
		return 20
	case Edit:
		if s.After != nil && strings.EqualFold(s.After.Action, Block) {
			return 5
		}
		return 25
	case Delete:
		if s.Before != nil && s.Before.Enabled && s.Before.Action == Block {
			return 60
		}
		return 30
	}
	return 50
}

func computePlanCounts(plan *ChangePlan, items []*planWorkItem) {
	plan.TagCount = 0
	for _, s := range plan.Steps {
		switch s.Kind {
		case Create:
			plan.AddCount++
		case Edit:
			plan.EditCount++
		case Enable:
			plan.EnableCount++
		case Disable:
			plan.DisableCount++
		case Delete:
			plan.DeleteCount++
		case Settings:
			plan.SettingCount++
		case Labels:
			plan.TagCount++
		}
	}
	for _, it := range items {
		if it.skip || it.excluded {
			plan.SkipCount++
		}
	}
}
