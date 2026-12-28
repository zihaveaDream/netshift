package firewall

import (
	"fmt"
	"slices"
	"strings"
)

func restoreTargetRules(s Snapshot) []Rule {
	seen := make(map[string]bool)
	var out []Rule
	for _, r := range s.Rules {
		if !seen[r.Key()] {
			seen[r.Key()] = true
			out = append(out, *historyPtrCloneRule(&r))
		}
	}
	for _, st := range s.Steps {
		if st.Before != nil && !seen[st.Before.Key()] {
			seen[st.Before.Key()] = true
			out = append(out, *historyPtrCloneRule(st.Before))
		}
	}
	return out
}

func restoreTargetProfiles(s Snapshot) []Profile {
	seen := make(map[string]bool)
	var out []Profile
	for _, p := range s.Profiles {
		if !seen[p.Name] {
			seen[p.Name] = true
			out = append(out, p)
		}
	}
	for _, st := range s.Steps {
		if st.ProfileBefore != nil && !seen[st.ProfileBefore.Name] {
			seen[st.ProfileBefore.Name] = true
			out = append(out, *st.ProfileBefore)
		}
	}
	return out
}

func historyCurrentProfile(cur Policy, name string) (Profile, bool) {
	for _, p := range cur.Profiles {
		if p.Name == name {
			return p, true
		}
	}
	return Profile{}, false
}

func currentTagIndexTags(tags TagIndex, key string) []Tag {
	out := slices.Clone(tags.ByInstance[key])
	if out == nil {
		out = []Tag{}
	}
	return out
}

// BuildRestorePlan 生成恢复到快照目标状态的计划。恢复身份歧义、同标识新实例、
// 网卡缺失和原始条件缺失分别说明；配置文件项默认不勾选，备份后新增对象默认保留。
func BuildRestorePlan(s Snapshot, current Policy, currentTags TagIndex, opts HistoryPlanOptions) (HistoryPlan, error) {
	if s.Schema != 0 && s.Schema != SnapshotSchema {
		return HistoryPlan{}, fmt.Errorf("快照 Schema %d 不受支持", s.Schema)
	}
	if s.Device != "" && current.Device != "" && s.Device != current.Device {
		return HistoryPlan{}, fmt.Errorf("快照来源设备（%s）与当前设备（%s）不一致，禁止恢复", s.Device, current.Device)
	}
	p := HistoryPlan{
		ParentID: s.ID, Kind: Restore, Title: "恢复备份：" + s.Name,
		PolicyVersion: current.Version, TagVersion: currentTags.Version,
		Warnings: []string{
			"恢复仅处理勾选项目并走统一变更预览、快照保护与写后回读",
			"已中断的连接、已发生的访问和外部组织策略变更属于不可回退项，恢复不会反向制造这些历史事实",
		},
	}
	if !s.Complete || len(s.Missing) > 0 {
		p.Warnings = append(p.Warnings, "该快照不是完整范围快照，缺失来源或范围项不会由本计划补齐："+strings.Join(s.Missing, "、"))
	}
	if len(current.Missing) > 0 {
		p.Warnings = append(p.Warnings, "当前策略来源读取不完整，部分身份或冲突可能尚未核实："+strings.Join(current.Missing, "、"))
	}
	// 只归一化查找键，恢复步骤保留备份中记录的原生 GUID。
	adapterIDs := make(map[string]bool)
	for _, a := range current.Adapters {
		if id := normGUID(a.GUID); id != "" {
			adapterIDs[id] = true
		}
	}
	savedNames := make(map[string]string)
	for guid, name := range s.InterfaceNames {
		savedNames[normGUID(guid)] = name
	}
	targetRules := restoreTargetRules(s)
	usedCurrent := make(map[string]bool)

	for _, saved := range targetRules {
		itemKey := "rule:" + saved.Key()
		item := HistoryPlanItem{
			Key: itemKey, Group: "", Title: saved.Name, Source: saved.ID.Source + " / " + saved.ID.Store,
			Before: nil, After: historyPtrCloneRule(&saved),
			TagsBefore: slices.Clone(s.Tags.ByInstance[saved.Key()]),
		}
		savedTags := currentTagIndexTags(s.Tags, saved.Key())
		item.TagsBefore = slices.Clone(savedTags)
		cands := historyCandidates(saved, current.Rules)
		item.Candidates = cands
		item.MappedKey = opts.Mappings[itemKey]
		item.AllowRebuild = true

		mapping := opts.Mappings[itemKey]
		var cur Rule
		found := false
		explicitMap := false
		if mapping == "rebuild" {
			// 显式重建会保留任何同名对象，由变更组分配唯一内部标识并回读新实例。
		} else if mapping != "" {
			if m, ok := mappedCurrent(mapping, cands, current.Rules); ok {
				cur, found, explicitMap = m, true, true
			} else {
				item.Status, item.Reason = HistoryPlanBlocked, "所选映射目标不在当前候选中，请重新选择"
				item.DefaultSelected, item.Selected = false, historyOptionSelected(opts, itemKey, false)
				p.Items = append(p.Items, item)
				continue
			}
		} else if exact, ok := historyFindRuleByKey(current.Rules, saved.Key()); ok {
			cur, found = exact, true
		} else if len(cands) > 0 {
			item.Status, item.Action = HistoryPlanConflict, "身份待核对"
			item.Reason = "目标实例不存在，但有同标识或同名对象；须明确选择映射到哪个对象或作为新实例重建"
			item.DefaultSelected, item.Selected = false, historyOptionSelected(opts, itemKey, false)
			p.Items = append(p.Items, item)
			continue
		}

		if !found {
			// 当前不存在目标对象：本地可写规则可新建；只读参考项只说明不可恢复。
			item.TagsCurrent = []Tag{}
			if !saved.Writable {
				item.Status, item.Action = HistoryPlanBlocked, "只读参考"
				item.Reason = "快照中的只读/受管规则当前不存在，不能用本地权限重建原策略"
				item.DefaultSelected, item.Selected = false, false
				p.Items = append(p.Items, item)
				continue
			}
			if len(saved.Missing) > 0 && !opts.OnlyTags {
				item.Status, item.Reason = HistoryPlanBlocked, "快照原条件缺失，禁止跳过条件后扩大授权："+strings.Join(saved.Missing, "、")+"（可切换仅恢复本地标签）"
				item.DefaultSelected, item.Selected = false, historyOptionSelected(opts, itemKey, false)
				p.Items = append(p.Items, item)
				continue
			}
			if len(saved.Interfaces) > 0 && !slices.Contains(saved.Interfaces, Any) && len(current.Adapters) > 0 && !opts.OnlyTags {
				var lost []string
				for _, guid := range saved.Interfaces {
					if guid == Any {
						continue
					}
					if id := normGUID(guid); !adapterIDs[id] {
						name := savedNames[id]
						lost = append(lost, strings.TrimSpace(name+" ("+guid+")"))
					}
				}
				if len(lost) > 0 {
					item.Status, item.Reason = HistoryPlanBlocked, "快照引用的网卡已不存在或被替换："+strings.Join(lost, "、")
					item.DefaultSelected, item.Selected = false, historyOptionSelected(opts, itemKey, false)
					p.Items = append(p.Items, item)
					continue
				}
			}
			if opts.OnlyTags {
				item.Status, item.Reason = HistoryPlanSkipped, "目标实例当前不存在，仅恢复标签模式下不会创建规则"
				item.DefaultSelected, item.Selected = false, historyOptionSelected(opts, itemKey, false)
				p.Items = append(p.Items, item)
				continue
			}
			rebuilt := *historyPtrCloneRule(&saved)
			rebuilt.Instance, rebuilt.Version = "", ""
			after := rebuilt
			tagsAfter := savedTags
			changeTags := !opts.SkipTags && len(tagsAfter) > 0
			step := Step{Kind: Create, Reason: "按快照重建规则：" + s.Name, Before: nil, After: &after, ChangeTags: changeTags, TagsAfter: slices.Clone(tagsAfter)}
			item.Status, item.Action, item.HasChanges, item.Step = HistoryPlanReady, Create, true, step
			item.After = &after
			item.TagsAfter = slices.Clone(tagsAfter)
			item.DefaultSelected = true
			item.Selected = historyOptionSelected(opts, itemKey, true)
			p.Items = append(p.Items, item)
			continue
		}

		usedCurrent[cur.Key()] = true
		curTags := currentTagIndexTags(currentTags, cur.Key())
		item.Current = historyPtrCloneRule(&cur)
		item.TagsCurrent = slices.Clone(curTags)
		item.ReadOnly = !cur.Writable || !saved.Writable
		if explicitMap {
			item.Warnings = append(item.Warnings, "已按用户明确选择映射到当前实例，撤销/回读时以当前实例身份为准")
		}

		// 标签映射：精确 Rule.Key 或用户明确选择的目标才可恢复；快照未标记该实例时恢复为空关联。
		tagsChanged := !opts.SkipTags && !sameTagSet(curTags, savedTags)

		mergedAfter := saved
		mergedAfter.ID, mergedAfter.Instance = cur.ID, cur.Instance
		mergedAfter.Writable, mergedAfter.ReadOnlyReason = cur.Writable, cur.ReadOnlyReason
		mergedAfter.Active = cur.Active
		mergedAfter.Missing = slices.Clone(cur.Missing)
		mergedAfter.Version = cur.Version

		var fields []HistoryFieldTriple
		configChanged := false
		if !opts.OnlyTags {
			fields = historyCompareRuleFields(&cur, &mergedAfter, &cur)
			for _, f := range fields {
				if f.Before != f.After {
					configChanged = true
				}
			}
		}
		item.Fields = fields
		item.After = &mergedAfter

		// 关联身份已由上方的实例匹配或明确映射核实。仅标签恢复不依赖
		// 快照中的旧网卡或系统字段，始终保留当前规则的全部条件。
		policyAllowed := !opts.OnlyTags && saved.Writable && cur.Writable
		if !policyAllowed && configChanged {
			item.Warnings = append(item.Warnings, "原策略或当前对象为只读/受管来源，仅允许在身份核实后恢复本地标签")
			configChanged = false
		}
		if policyAllowed && len(saved.Missing) > 0 {
			item.Status, item.Reason = HistoryPlanBlocked, "原始条件缺失，禁止缩小条件后继续恢复系统字段："+strings.Join(saved.Missing, "、")+"（可切换仅恢复本地标签）"
			item.DefaultSelected, item.Selected = false, historyOptionSelected(opts, itemKey, false)
			p.Items = append(p.Items, item)
			continue
		}
		if policyAllowed && len(saved.Interfaces) > 0 && !slices.Contains(saved.Interfaces, Any) && len(current.Adapters) > 0 {
			var lost []string
			for _, guid := range saved.Interfaces {
				if guid != Any {
					if id := normGUID(guid); !adapterIDs[id] {
						lost = append(lost, strings.TrimSpace(savedNames[id]+" ("+guid+")"))
					}
				}
			}
			if len(lost) > 0 {
				item.Status, item.Reason = HistoryPlanBlocked, "网卡接口已替换或缺失："+strings.Join(lost, "、")
				item.DefaultSelected, item.Selected = false, historyOptionSelected(opts, itemKey, false)
				p.Items = append(p.Items, item)
				continue
			}
		}

		// 系统策略不可写或用户选择仅标签时，After 必须保留当前系统字段，只提交标签差异。
		if !policyAllowed || opts.OnlyTags {
			mergedAfter = cur
		}
		item.After = &mergedAfter
		bCopy, aCopy := cur, mergedAfter
		hasChange := (configChanged && policyAllowed && !opts.OnlyTags) || tagsChanged
		switch {
		case !hasChange:
			item.Status, item.Action, item.Reason = HistoryPlanSkipped, "skip", "当前规则与所选标签范围已符合快照"
		default:
			step := Step{
				Kind: historyChooseRuleStepKind(&bCopy, &aCopy, tagsChanged), Reason: "恢复到快照 " + s.Name,
				Before: &bCopy, After: &aCopy, ChangeTags: tagsChanged,
				TagsBefore: slices.Clone(curTags), TagsAfter: slices.Clone(savedTags),
			}
			if step.Kind == Labels {
				onlyTagsCopy := cur
				step.Before, step.After = &onlyTagsCopy, &bCopy
			}
			item.Status, item.Action, item.HasChanges, item.Step = HistoryPlanReady, step.Kind, true, step
		}
		item.DefaultSelected = item.HasChanges && policyAllowed && !item.ReadOnly
		// 已存在且仅标签可恢复（包括只读参考项）默认可勾选，因为身份已精确核实且只写本地。
		if item.HasChanges && tagsChanged && (!policyAllowed || !configChanged) {
			item.DefaultSelected = true
		}
		item.Selected = historyOptionSelected(opts, itemKey, item.DefaultSelected)
		p.Items = append(p.Items, item)
	}

	// 配置文件单独列出，默认一律不勾选，须用户明确勾选。
	targetProfiles := restoreTargetProfiles(s)
	for _, savedP := range targetProfiles {
		itemKey := "profile:" + savedP.Name
		item := HistoryPlanItem{Key: itemKey, Title: "配置文件：" + savedP.Name, Source: savedP.Source, DefaultSelected: false}
		curP, ok := historyCurrentProfile(current, savedP.Name)
		if !ok {
			item.Status, item.Reason = HistoryPlanBlocked, "当前未找到该配置文件"
			item.Selected = historyOptionSelected(opts, itemKey, false)
			p.Items = append(p.Items, item)
			continue
		}
		item.ProfileBefore, item.ProfileAfter, item.ProfileCurrent = ptrCloneProfile(&curP), ptrCloneProfile(&savedP), ptrCloneProfile(&curP)
		var fields []HistoryFieldTriple
		for _, f := range historyProfileFields {
			b, c := f.get(savedP), f.get(curP)
			if b != c {
				fields = append(fields, HistoryFieldTriple{Field: f.name, Label: f.label, Before: f.format(c), After: f.format(b), Current: f.format(c), Relevant: true})
			}
		}
		item.Fields = fields
		if opts.OnlyTags {
			item.Status, item.Reason = HistoryPlanSkipped, "仅恢复本地标签模式下不修改配置文件"
		} else if !savedP.Writable || !curP.Writable {
			item.Status, item.Reason = HistoryPlanBlocked, "配置文件受只读策略或组织管理限制，不可直接恢复"
			item.Warnings = append(item.Warnings, "只读配置文件仅作对照，不执行系统写入")
		} else if len(savedP.Missing) > 0 {
			item.Status, item.Reason = HistoryPlanBlocked, "快照配置文件字段不完整："+strings.Join(savedP.Missing, "、")
		} else if len(fields) == 0 {
			item.Status, item.Reason = HistoryPlanSkipped, "配置文件开关与默认动作已符合快照"
		} else {
			b, a := curP, curP
			a.Enabled, a.BlockAll, a.MergeLocal = savedP.Enabled, savedP.BlockAll, savedP.MergeLocal
			a.DefaultInbound, a.DefaultOutbound = savedP.DefaultInbound, savedP.DefaultOutbound
			item.Status, item.Action, item.HasChanges = HistoryPlanReady, Settings, true
			item.Step = Step{Kind: Settings, Reason: "恢复配置文件：" + savedP.Name, ProfileBefore: &b, ProfileAfter: &a}
			item.Warnings = append(item.Warnings, "关闭防护或修改默认动作可能影响当前连接和管理会话，需在变更预览中单独确认风险")
		}
		item.DefaultSelected = false
		item.Selected = historyOptionSelected(opts, itemKey, false)
		p.Items = append(p.Items, item)
	}

	// 手动备份之后新增的无关规则默认保留，只有逐项勾选并确认才进入删除步骤。
	if s.Kind == Manual {
		for _, cur := range current.Rules {
			if usedCurrent[cur.Key()] {
				continue
			}
			curCopy := cur
			item := HistoryPlanItem{
				Key: "extra:" + cur.Key(), Title: cur.Name, Source: cur.ID.Source + " / " + cur.ID.Store,
				Status: HistoryPlanSkipped, Action: "keep", Reason: "备份后新增或快照范围外的对象，默认保留",
				Current: &curCopy, Before: &curCopy, Extra: true, DefaultSelected: false, Selected: false,
			}
			if cur.Writable {
				item.Status, item.Action, item.HasChanges = HistoryPlanReady, Delete, true
				item.RequiresConfirm = true
				item.Step = Step{Kind: Delete, Reason: "用户逐项确认删除备份后新增对象", Before: &curCopy}
				item.Confirmed = opts.Confirmed[item.Key]
			} else {
				item.Warnings = append(item.Warnings, "只读/受管对象不可删除，已强制保留")
			}
			item.Confirmed = opts.Confirmed[item.Key]
			item.Selected = historyOptionSelected(opts, item.Key, false)
			p.Items = append(p.Items, item)
		}
	}
	return p, nil
}

func ptrCloneProfile(p *Profile) *Profile {
	if p == nil {
		return nil
	}
	c := *p
	c.Interfaces = slices.Clone(p.Interfaces)
	c.Missing = slices.Clone(p.Missing)
	if p.Local != nil {
		c.Local = make(map[string]string, len(p.Local))
		for k, v := range p.Local {
			c.Local[k] = v
		}
	}
	return &c
}
