package firewall

import (
	"fmt"
	"slices"
	"strings"
)

// buildLabelUndoPlan 针对纯标签历史生成逐实例标准 Labels 步骤，避免撤销颜色目录
// 时需要修改规则关联以外的隐式行为。快照 Tags 保存关联前值目录与映射。
func buildLabelUndoPlan(s Snapshot, current Policy, currentTags TagIndex, opts HistoryPlanOptions) (HistoryPlan, error) {
	latest := make(map[string]Result, len(s.Results))
	for _, r := range s.Results {
		latest[r.StepID] = r
	}
	p := HistoryPlan{
		ParentID: s.ID, Kind: Undo, Title: "逐次撤销：" + s.Name,
		PolicyVersion: current.Version, TagVersion: currentTags.Version,
		Warnings: []string{"纯标签撤销仍只写本地标签元数据，并由变更流程核对版本、权限与回读；规则本身保持不变"},
	}
	beforeCat := make(map[string]Tag, len(s.Tags.Tags))
	for _, t := range s.Tags.Tags {
		beforeCat[strings.ToLower(t.Name)] = t
	}
	// 先从有回读结果的步骤收集本次涉及的颜色后值，避免把未执行步骤当成事实。
	postColors := make(map[string]Tag)
	stepByTarget := make(map[string]int)
	stepPostTags := make(map[string][]Tag)
	eligibleTarget := make(map[string]bool)
	targetRuleByKey := make(map[string]Rule)
	for i, st := range s.Steps {
		res, ok := latest[st.ID]
		if !ok || res.Compensated || !(res.TagsVerified || res.Verified) {
			continue
		}
		if st.Kind == Labels && !st.ChangeTags && st.Before == nil && st.After == nil {
			for _, t := range st.TagsAfter {
				postColors[strings.ToLower(t.Name)] = t
			}
			continue
		}
		ref := st.Before
		if ref == nil {
			ref = st.After
		}
		if ref != nil {
			eligibleTarget[ref.Key()] = true
			stepByTarget[ref.Key()] = i
			stepPostTags[ref.Key()] = st.TagsAfter
			if _, exists := targetRuleByKey[ref.Key()]; !exists {
				targetRuleByKey[ref.Key()] = *ref
			}
		}
		for _, t := range st.TagsAfter {
			if b, had := beforeCat[strings.ToLower(t.Name)]; had && b.Color != t.Color {
				postColors[strings.ToLower(t.Name)] = t
			}
		}
	}
	for _, r := range s.Rules {
		if _, exists := targetRuleByKey[r.Key()]; !exists && eligibleTarget[r.Key()] {
			targetRuleByKey[r.Key()] = r
		}
	}
	// 颜色目录改动会影响全库同名关联：额外纳入当前携带这些标签的其他实例，仅还原颜色。
	type candidate struct {
		saved     Rule
		colorOnly bool
	}
	candMap := make(map[string]candidate)
	for k, r := range targetRuleByKey {
		candMap[k] = candidate{saved: r}
	}
	for _, r := range current.Rules {
		if _, exists := candMap[r.Key()]; exists {
			continue
		}
		ct := currentTags.ByInstance[r.Key()]
		touchedColor := false
		for _, t := range ct {
			if _, isColor := postColors[strings.ToLower(t.Name)]; isColor {
				touchedColor = true
			}
		}
		if touchedColor {
			candMap[r.Key()] = candidate{saved: r, colorOnly: true}
		}
	}
	keys := make([]string, 0, len(candMap))
	for k := range candMap {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	for _, key := range keys {
		cand := candMap[key]
		saved := cand.saved
		itemKey := "label-undo:" + key
		group := ""
		var tagsBefore, tagsPost []Tag
		if stIdx, ok := stepByTarget[key]; ok {
			// 本地标签由 CommitTags 一次性原子应用，不绑定外部系统写入组。
			group = ""
			tagsBefore = s.Steps[stIdx].TagsBefore
			if tagsBefore == nil {
				tagsBefore = s.Tags.ByInstance[key]
			}
			tagsPost = stepPostTags[key]
		}
		title := saved.Name + "（标签）"
		it := HistoryPlanItem{Key: itemKey, Group: group, Title: title, Source: "纯标签记录 " + s.ID, Status: HistoryPlanSkipped, Action: "skip"}
		cands := historyCandidates(saved, current.Rules)
		it.Candidates = cands
		var cur Rule
		found := false
		if m, ok := mappedCurrent(opts.Mappings[itemKey], cands, current.Rules); ok {
			cur, found = m, true
			it.MappedKey = m.Key()
		} else {
			cur, found = historyFindRuleByKey(current.Rules, key)
		}
		if !found {
			it.Status, it.Action = HistoryPlanConflict, "身份待核对"
			it.Reason = "标签原实例当前不存在或代次不一致，禁止按名称自动映射；请显式选择映射或跳过"
			it.DefaultSelected, it.Selected = false, historyOptionSelected(opts, itemKey, false)
			p.Items = append(p.Items, it)
			continue
		}
		curTags := currentTagList(currentTags.ByInstance[cur.Key()])
		var desired []Tag
		var fields []HistoryFieldTriple
		unresolved := false
		if cand.colorOnly {
			desired = slices.Clone(curTags)
			for i := range desired {
				pk := strings.ToLower(desired[i].Name)
				if pc, changed := postColors[pk]; changed {
					if b, ok := beforeCat[pk]; ok {
						// 当前颜色已是旧色则无需变化；已是第三方颜色时列入冲突。
						if strings.EqualFold(desired[i].Color, pc.Color) {
							desired[i].Color = b.Color
						} else if strings.EqualFold(desired[i].Color, b.Color) {
							// 已回到旧色。
						} else {
							fk := itemKey + "|color:" + pk
							choice := opts.Conflicts[fk]
							fields = append(fields, HistoryFieldTriple{
								Field: "color:" + pk, Label: "标签颜色「" + desired[i].Name + "」", Before: b.Color, After: pc.Color, Current: desired[i].Color,
								Relevant: true, Conflict: true, Choice: choice,
							})
							if choice == HistoryChoiceApplyTarget {
								desired[i].Color = b.Color
							} else if choice != HistoryChoiceKeepCurrent {
								unresolved = true
							}
						}
					}
				}
			}
		} else {
			merged, triples, unres := mergeThreeWayTags(tagsBefore, tagsPost, curTags, itemKey, opts.Conflicts)
			desired, fields, unresolved = merged, triples, unres
			// 同名全局颜色在关联恢复时同步恢复本次前值颜色。
			for i := range desired {
				if pc, ok := postColors[strings.ToLower(desired[i].Name)]; ok {
					if b, exists := beforeCat[strings.ToLower(desired[i].Name)]; exists && strings.EqualFold(desired[i].Color, pc.Color) {
						desired[i].Color = b.Color
					}
				}
			}
		}
		it.Fields, it.TagsBefore, it.TagsCurrent = fields, slices.Clone(curTags), slices.Clone(curTags)
		it.TagsAfter = slices.Clone(desired)
		bc, ac := cur, cur
		it.Before, it.After, it.Current = &bc, &ac, &cur
		switch {
		case unresolved:
			it.Status, it.Action, it.Reason = HistoryPlanConflict, Labels, "标签或颜色存在后续修改冲突，请逐项选择"
		case !sameTagSet(curTags, desired):
			it.Status, it.Action, it.HasChanges = HistoryPlanReady, Labels, true
			it.Step = Step{
				ID: fmt.Sprintf("labels-%d", len(p.Items)+1), Group: group, Kind: Labels, Reason: "撤销纯标签变更：" + s.Name,
				Before: &bc, After: &ac, ChangeTags: true, TagsBefore: slices.Clone(curTags), TagsAfter: slices.Clone(desired),
			}
		default:
			it.Reason = "标签关联与颜色已回到原值"
		}
		it.DefaultSelected = it.HasChanges
		it.Selected = historyOptionSelected(opts, itemKey, it.DefaultSelected)
		p.Items = append(p.Items, it)
	}
	if s.UndoneBy != "" {
		return HistoryPlan{}, fmt.Errorf("该记录已由撤销记录 %s 处理", s.UndoneBy)
	}
	return p, nil
}

func currentTagList(in []Tag) []Tag {
	out := slices.Clone(in)
	if out == nil {
		out = []Tag{}
	}
	return out
}
