package firewall

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const (
	HistoryPlanReady    = "ready"
	HistoryPlanSkipped  = "skipped"
	HistoryPlanConflict = "conflict"
	HistoryPlanBlocked  = "blocked"

	HistoryChoiceKeepCurrent = "keep-current"
	HistoryChoiceApplyTarget = "apply-target"
)

// HistoryFieldTriple 是字段级操作前值、操作后实值和当前值的三方比较。
type HistoryFieldTriple struct {
	Field, Label           string
	Before, After, Current string
	Relevant               bool
	Conflict               bool
	Choice                 string
}

type HistoryPlanItem struct {
	Key, StepID, Group, Title, Source string
	Status, Action, Reason            string
	Before, After, Current            *Rule
	ProfileBefore, ProfileAfter       *Profile
	ProfileCurrent                    *Profile
	TagsBefore, TagsAfter             []Tag
	TagsCurrent                       []Tag
	Fields                            []HistoryFieldTriple
	Candidates                        []Rule
	MappedKey                         string
	AllowRebuild                      bool
	ReadOnly                          bool
	HasChanges                        bool
	DefaultSelected                   bool
	Selected                          bool
	Extra                             bool
	RequiresConfirm                   bool
	Confirmed                         bool
	Step                              Step
	Warnings                          []string
}

type HistoryPlanOptions struct {
	// Selected 以 map 中是否存在键区分“未设置默认”和“用户明确取消”。
	Selected  map[string]bool
	Mappings  map[string]string // item.Key -> 当前 Rule.Key()，或显式 "rebuild"
	Conflicts map[string]string // item.Key+"|"+field 或 item.Key+"|*"
	Confirmed map[string]bool
	OnlyTags  bool
	SkipTags  bool
}

type HistoryPlan struct {
	ParentID, Kind, Title, PolicyVersion, TagVersion string
	Items                                            []HistoryPlanItem
	Warnings                                         []string
}

type ruleFieldDesc struct {
	name, label string
	get         func(Rule) string
	set         func(*Rule, string) error
	format      func(string) string
}

func historyJSONText(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

func historyStrGetter(f func(*Rule) *string) func(Rule) string {
	return func(r Rule) string { return historyJSONText(*f(&r)) }
}

func historyStrSetter(f func(*Rule) *string) func(*Rule, string) error {
	return func(r *Rule, raw string) error {
		var v string
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return err
		}
		*f(r) = v
		return nil
	}
}

func historyPlainStringDisplay(raw string) string {
	var s string
	if json.Unmarshal([]byte(raw), &s) == nil {
		return s
	}
	return raw
}

func historySliceDisplay(raw string) string {
	var v []string
	if json.Unmarshal([]byte(raw), &v) == nil {
		return strings.Join(v, ", ")
	}
	return raw
}

var historyRuleFields = []ruleFieldDesc{
	{"Name", "显示名称", historyStrGetter(func(r *Rule) *string { return &r.Name }), historyStrSetter(func(r *Rule) *string { return &r.Name }), historyPlainStringDisplay},
	{"Description", "描述", historyStrGetter(func(r *Rule) *string { return &r.Description }), historyStrSetter(func(r *Rule) *string { return &r.Description }), historyPlainStringDisplay},
	{"Group", "分组", historyStrGetter(func(r *Rule) *string { return &r.Group }), historyStrSetter(func(r *Rule) *string { return &r.Group }), historyPlainStringDisplay},
	{"Origin", "来源说明", historyStrGetter(func(r *Rule) *string { return &r.Origin }), historyStrSetter(func(r *Rule) *string { return &r.Origin }), historyPlainStringDisplay},
	{"Direction", "方向", historyStrGetter(func(r *Rule) *string { return &r.Direction }), historyStrSetter(func(r *Rule) *string { return &r.Direction }), historyPlainStringDisplay},
	{"Action", "动作", historyStrGetter(func(r *Rule) *string { return &r.Action }), historyStrSetter(func(r *Rule) *string { return &r.Action }), historyPlainStringDisplay},
	{"Protocol", "协议", historyStrGetter(func(r *Rule) *string { return &r.Protocol }), historyStrSetter(func(r *Rule) *string { return &r.Protocol }), historyPlainStringDisplay},
	{"ICMP", "ICMP 条件", historyStrGetter(func(r *Rule) *string { return &r.ICMP }), historyStrSetter(func(r *Rule) *string { return &r.ICMP }), historyPlainStringDisplay},
	{"Program", "程序路径", historyStrGetter(func(r *Rule) *string { return &r.Program }), historyStrSetter(func(r *Rule) *string { return &r.Program }), historyPlainStringDisplay},
	{"Service", "服务", historyStrGetter(func(r *Rule) *string { return &r.Service }), historyStrSetter(func(r *Rule) *string { return &r.Service }), historyPlainStringDisplay},
	{"LocalAddr", "本地地址", historyStrGetter(func(r *Rule) *string { return &r.LocalAddr }), historyStrSetter(func(r *Rule) *string { return &r.LocalAddr }), historyPlainStringDisplay},
	{"RemoteAddr", "远端地址", historyStrGetter(func(r *Rule) *string { return &r.RemoteAddr }), historyStrSetter(func(r *Rule) *string { return &r.RemoteAddr }), historyPlainStringDisplay},
	{"LocalPort", "本地端口", historyStrGetter(func(r *Rule) *string { return &r.LocalPort }), historyStrSetter(func(r *Rule) *string { return &r.LocalPort }), historyPlainStringDisplay},
	{"RemotePort", "远端端口", historyStrGetter(func(r *Rule) *string { return &r.RemotePort }), historyStrSetter(func(r *Rule) *string { return &r.RemotePort }), historyPlainStringDisplay},
	{"Interfaces", "网卡 GUID", func(r Rule) string { return historyJSONText(r.Interfaces) }, func(r *Rule, raw string) error {
		var v []string
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return err
		}
		r.Interfaces = v
		return nil
	}, historySliceDisplay},
	{"Profiles", "配置文件", func(r Rule) string { return historyJSONText(r.Profiles) }, func(r *Rule, raw string) error {
		var v []string
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return err
		}
		r.Profiles = v
		return nil
	}, historySliceDisplay},
	{"InterfaceType", "接口类型", historyStrGetter(func(r *Rule) *string { return &r.InterfaceType }), historyStrSetter(func(r *Rule) *string { return &r.InterfaceType }), historyPlainStringDisplay},
	{"Enabled", "启停", func(r Rule) string { return historyJSONText(r.Enabled) }, func(r *Rule, raw string) error {
		var v bool
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return err
		}
		r.Enabled = v
		return nil
	}, func(raw string) string {
		if raw == "true" {
			return "启用"
		}
		return "停用"
	}},
	{"Persistent", "持久存储", func(r Rule) string { return historyJSONText(r.Persistent) }, func(r *Rule, raw string) error {
		var v bool
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return err
		}
		r.Persistent = v
		return nil
	}, historyPlainBoolDisplay},
	{"Extra", "附加条件", func(r Rule) string { return historyJSONText(r.Extra) }, func(r *Rule, raw string) error {
		var v map[string]string
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return err
		}
		r.Extra = v
		return nil
	}, func(raw string) string { return raw }},
}

func historyPlainBoolDisplay(raw string) string {
	if raw == "true" {
		return "是"
	}
	return "否"
}

// 比较时忽略同一网卡标识的大小写、外层花括号和排列顺序。原始值留给恢复步骤和技术详情。
func historyFieldEqual(field string, left, right string, a, b *Rule) bool {
	if left == right {
		return true
	}
	if field != "Interfaces" || a == nil || b == nil {
		return false
	}
	for _, ids := range [][]string{a.Interfaces, b.Interfaces} {
		for _, id := range ids {
			if normGUID(id) == "" {
				return false
			}
		}
	}
	return sameStringSetFoldGuid(a.Interfaces, b.Interfaces, true)
}

// historyCompareRuleFields 比较三方字段并给出哪些字段是原操作改动的。
func historyCompareRuleFields(before, after, current *Rule) []HistoryFieldTriple {
	out := make([]HistoryFieldTriple, 0)
	if current == nil {
		return out
	}
	for _, f := range historyRuleFields {
		b, a, c := "", "", f.get(*current)
		if before != nil {
			b = f.get(*before)
		}
		if after != nil {
			a = f.get(*after)
		} else {
			a = c
		}
		changedByOp := before != nil && after != nil && !historyFieldEqual(f.name, b, a, before, after)
		sameBefore := before == nil || historyFieldEqual(f.name, b, c, before, current)
		sameAfter := after == nil || historyFieldEqual(f.name, a, c, after, current)
		if !changedByOp && sameBefore && sameAfter {
			continue
		}
		out = append(out, HistoryFieldTriple{
			Field: f.name, Label: f.label, Before: f.format(b), After: f.format(a), Current: f.format(c),
			Relevant: changedByOp, Conflict: changedByOp && !sameBefore && !sameAfter,
		})
	}
	return out
}

func mergeRuleFields(before, after, current Rule, itemKey string, choices map[string]string) (Rule, []HistoryFieldTriple, bool) {
	merged := current
	triples := make([]HistoryFieldTriple, 0)
	unresolved := false
	for _, f := range historyRuleFields {
		b, a, c := f.get(before), f.get(after), f.get(current)
		changedByOp := !historyFieldEqual(f.name, b, a, &before, &after)
		sameBefore := historyFieldEqual(f.name, b, c, &before, &current)
		if !changedByOp && sameBefore {
			continue
		}
		t := HistoryFieldTriple{
			Field: f.name, Label: f.label, Before: f.format(b), After: f.format(a), Current: f.format(c),
			Relevant: changedByOp,
		}
		rawToSet := c
		if changedByOp {
			switch {
			case historyFieldEqual(f.name, c, a, &current, &after):
				rawToSet = b
			case sameBefore:
				rawToSet = c
			default:
				t.Conflict = true
				t.Choice = choices[itemKey+"|"+f.name]
				switch t.Choice {
				case HistoryChoiceApplyTarget:
					rawToSet = b
				case HistoryChoiceKeepCurrent:
					rawToSet = c
				default:
					rawToSet = c
					unresolved = true
				}
			}
		}
		_ = f.set(&merged, rawToSet)
		triples = append(triples, t)
	}
	return merged, triples, unresolved
}

func historyRuleConfigEqual(a, b Rule) bool {
	for _, f := range historyRuleFields {
		if !historyFieldEqual(f.name, f.get(a), f.get(b), &a, &b) {
			return false
		}
	}
	return true
}

func historyTagMap(tags []Tag) map[string]Tag {
	m := make(map[string]Tag, len(tags))
	for _, t := range tags {
		m[strings.ToLower(t.Name)] = t
	}
	return m
}

func sameTagSet(a, b []Tag) bool {
	if len(a) != len(b) {
		return false
	}
	ma, mb := historyTagMap(a), historyTagMap(b)
	for k, ta := range ma {
		tb, ok := mb[k]
		if !ok || !strings.EqualFold(ta.Color, tb.Color) {
			return false
		}
	}
	return true
}

type tagState struct {
	has   bool
	color string
}

func tagStateOf(m map[string]Tag, key string) tagState {
	t, ok := m[key]
	if !ok {
		return tagState{}
	}
	return tagState{has: true, color: strings.ToUpper(t.Color)}
}

func tagStateLabel(s tagState) string {
	if !s.has {
		return "无此标签"
	}
	return "有（颜色 " + s.ColorString() + "）"
}

func (s tagState) ColorString() string { return s.color }

func mergeThreeWayTags(before, after, current []Tag, itemKey string, choices map[string]string) ([]Tag, []HistoryFieldTriple, bool) {
	bm, am, cm := historyTagMap(before), historyTagMap(after), historyTagMap(current)
	mergedMap := historyTagMap(current)
	outMap := make(map[string]Tag, len(mergedMap))
	for k, v := range mergedMap {
		outMap[k] = v
	}
	var order []string
	seen := make(map[string]bool)
	for _, list := range [][]Tag{before, after} {
		for _, t := range list {
			k := strings.ToLower(t.Name)
			if !seen[k] {
				seen[k] = true
				order = append(order, k)
			}
		}
	}
	triples := make([]HistoryFieldTriple, 0)
	unresolved := false
	for _, k := range order {
		bs, as, cs := tagStateOf(bm, k), tagStateOf(am, k), tagStateOf(cm, k)
		if bs == as {
			continue // 原操作未改这个标签，外部或其余关系保持现状。
		}
		t := HistoryFieldTriple{Field: "tag:" + k, Label: "标签「" + bmName(bm, am, k) + "」", Before: tagStateLabel(bs), After: tagStateLabel(as), Current: tagStateLabel(cs), Relevant: true}
		target := cs
		applyBefore := func() {
			if bs.has {
				tb := bm[k]
				if tt, ok := outMap[k]; ok && tt.Color != "" {
					tb.Color = bs.color
				}
				outMap[k] = tb
			} else {
				delete(outMap, k)
			}
		}
		switch {
		case cs == as:
			applyBefore()
		case cs == bs:
			// 已经处于原值。
		default:
			t.Conflict = true
			t.Choice = choices[itemKey+"|"+t.Field]
			switch t.Choice {
			case HistoryChoiceApplyTarget:
				applyBefore()
			case HistoryChoiceKeepCurrent:
				target = cs
				_ = target
			default:
				unresolved = true
			}
		}
		triples = append(triples, t)
	}
	// 按当前顺序及原顺序输出，保证稳定可读。
	var result []Tag
	added := make(map[string]bool)
	for _, list := range [][]Tag{current, before, after} {
		for _, t := range list {
			k := strings.ToLower(t.Name)
			if !added[k] {
				if v, ok := outMap[k]; ok {
					result = append(result, v)
					added[k] = true
				}
			}
		}
	}
	if result == nil {
		result = []Tag{}
	}
	return result, triples, unresolved
}

func bmName(bm, am map[string]Tag, key string) string {
	if t, ok := bm[key]; ok {
		return t.Name
	}
	return am[key].Name
}

type profileFieldDesc struct {
	name, label string
	get         func(Profile) string
	set         func(*Profile, string) error
	format      func(string) string
}

var historyProfileFields = []profileFieldDesc{
	{"Enabled", "防火墙开关", func(p Profile) string { return historyJSONText(p.Enabled) }, func(p *Profile, raw string) error {
		var v bool
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return err
		}
		p.Enabled = v
		return nil
	}, func(raw string) string {
		if raw == "true" {
			return "开启"
		}
		return "关闭"
	}},
	{"BlockAll", "阻止所有入站例外", func(p Profile) string { return historyJSONText(p.BlockAll) }, func(p *Profile, raw string) error {
		var v bool
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return err
		}
		p.BlockAll = v
		return nil
	}, historyPlainBoolDisplay},
	{"MergeLocal", "合并本地规则", func(p Profile) string { return historyJSONText(p.MergeLocal) }, func(p *Profile, raw string) error {
		var v bool
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return err
		}
		p.MergeLocal = v
		return nil
	}, historyPlainBoolDisplay},
	{"DefaultInbound", "默认入站动作", func(p Profile) string { return historyJSONText(p.DefaultInbound) }, func(p *Profile, raw string) error {
		var v string
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return err
		}
		p.DefaultInbound = v
		return nil
	}, historyPlainStringDisplay},
	{"DefaultOutbound", "默认出站动作", func(p Profile) string { return historyJSONText(p.DefaultOutbound) }, func(p *Profile, raw string) error {
		var v string
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return err
		}
		p.DefaultOutbound = v
		return nil
	}, historyPlainStringDisplay},
}

func mergeProfileFields(before, after, current Profile, itemKey string, choices map[string]string) (Profile, []HistoryFieldTriple, bool) {
	merged := current
	triples := make([]HistoryFieldTriple, 0)
	unresolved := false
	for _, f := range historyProfileFields {
		b, a, c := f.get(before), f.get(after), f.get(current)
		changedByOp := b != a
		if !changedByOp && c == b {
			continue
		}
		t := HistoryFieldTriple{Field: f.name, Label: f.label, Before: f.format(b), After: f.format(a), Current: f.format(c), Relevant: changedByOp}
		rawToSet := c
		if changedByOp {
			switch {
			case c == a:
				rawToSet = b
			case c == b:
				rawToSet = c
			default:
				t.Conflict = true
				t.Choice = choices[itemKey+"|"+f.name]
				switch t.Choice {
				case HistoryChoiceApplyTarget:
					rawToSet = b
				case HistoryChoiceKeepCurrent:
					rawToSet = c
				default:
					unresolved = true
				}
			}
		}
		_ = f.set(&merged, rawToSet)
		triples = append(triples, t)
	}
	return merged, triples, unresolved
}

func historyProfileConfigEqual(a, b Profile) bool {
	for _, f := range historyProfileFields {
		if f.get(a) != f.get(b) {
			return false
		}
	}
	return true
}

func historyChooseRuleStepKind(before, after *Rule, tagsChanged bool) string {
	if before == nil {
		return Create
	}
	if after == nil {
		return Delete
	}
	changedEnabled := before.Enabled != after.Enabled
	onlyEnabled := changedEnabled
	for _, f := range historyRuleFields {
		if f.name == "Enabled" {
			continue
		}
		if f.get(*before) != f.get(*after) {
			onlyEnabled = false
			break
		}
	}
	if onlyEnabled {
		if after.Enabled {
			return Enable
		}
		return Disable
	}
	if tagsChanged && historyRuleConfigEqual(*before, *after) {
		return Labels
	}
	return Edit
}

func historyFindRuleByKey(cur []Rule, key string) (Rule, bool) {
	for _, r := range cur {
		if r.Key() == key {
			return r, true
		}
	}
	return Rule{}, false
}

// historyCandidates 仅用于用户显式核对选择，绝不自动映射。同内部标识候选优先。
func historyCandidates(target Rule, current []Rule) []Rule {
	seen := make(map[string]bool)
	var out []Rule
	for _, r := range current {
		if target.ID.Valid() && r.ID.Key() == target.ID.Key() && !seen[r.Key()] {
			seen[r.Key()] = true
			out = append(out, r)
		}
	}
	for _, r := range current {
		if target.Name != "" && r.Name == target.Name && !seen[r.Key()] {
			seen[r.Key()] = true
			out = append(out, r)
		}
	}
	return out
}

func mappedCurrent(mapping string, candidates []Rule, current []Rule) (Rule, bool) {
	if mapping == "" || mapping == "rebuild" {
		return Rule{}, false
	}
	allowed := false
	for _, r := range candidates {
		if r.Key() == mapping {
			allowed = true
			break
		}
	}
	if !allowed {
		return Rule{}, false
	}
	return historyFindRuleByKey(current, mapping)
}

func historyOptionSelected(opts HistoryPlanOptions, key string, def bool) bool {
	if v, ok := opts.Selected[key]; ok {
		return v
	}
	return def
}

// BuildUndoPlan 对一条已保存记录生成逐次撤销计划。只处理有已验证结果且未补偿的
// 步骤；新增删除新实例、删除按原值重建、编辑按字段三方回退、标签按关联三方回退。
func BuildUndoPlan(s Snapshot, current Policy, currentTags TagIndex, opts HistoryPlanOptions) (HistoryPlan, error) {
	if s.Kind == Labels {
		return buildLabelUndoPlan(s, current, currentTags, opts)
	}
	if s.Kind == Manual {
		return HistoryPlan{}, errors.New("手动备份请使用恢复；逐次撤销用于操作记录")
	}
	if s.UndoneBy != "" {
		return HistoryPlan{}, fmt.Errorf("该记录已由撤销记录 %s 处理", s.UndoneBy)
	}
	latestResult := make(map[string]Result, len(s.Results))
	for _, r := range s.Results {
		latestResult[r.StepID] = r
	}
	p := HistoryPlan{
		ParentID: s.ID, Kind: Undo, Title: "逐次撤销：" + s.Name,
		PolicyVersion: current.Version, TagVersion: currentTags.Version,
		Warnings: []string{"每次撤销单独预览、确认和回读；已中断的连接、已发生的访问和外部组织策略变更不可回退"},
	}
	if len(current.Missing) > 0 {
		p.Warnings = append(p.Warnings, "当前策略存在缺失来源，关联对象核实受限："+strings.Join(current.Missing, "、"))
	}
	for i, st := range s.Steps {
		itemKey := fmt.Sprintf("step:%d:%s", i, st.ID)
		title := st.ID
		refRule := st.After
		if refRule == nil {
			refRule = st.Before
		}
		if refRule != nil {
			title = refRule.Name
		} else if st.ProfileBefore != nil {
			title = st.ProfileBefore.Name
		} else if st.ProfileAfter != nil {
			title = st.ProfileAfter.Name
		}
		item := HistoryPlanItem{
			Key: itemKey, StepID: st.ID, Group: st.Group, Title: title, Source: "记录 " + s.ID,
			Status: HistoryPlanSkipped, Action: "skip", Selected: false, DefaultSelected: false,
		}
		res, foundResult := latestResult[st.ID]
		eligible := foundResult && st.CanUndo(res)
		if !eligible {
			item.Reason = "缺少已回读验证且可归属的结果（或未执行/已补偿），跳过撤销"
			p.Items = append(p.Items, item)
			continue
		}
		if st.ProfileBefore != nil || st.ProfileAfter != nil {
			beforeP := st.ProfileBefore
			afterP := st.ProfileAfter
			if res.Profile != nil {
				afterP = res.Profile
			}
			if beforeP == nil || afterP == nil {
				item.Status, item.Reason = HistoryPlanBlocked, "配置文件前后值不完整，无法三方比较"
				p.Items = append(p.Items, item)
				continue
			}
			var curP *Profile
			for j := range current.Profiles {
				if current.Profiles[j].Name == beforeP.Name {
					curP = &current.Profiles[j]
					break
				}
			}
			if curP == nil {
				item.Status, item.Reason = HistoryPlanBlocked, "当前未找到对应配置文件"
				p.Items = append(p.Items, item)
				continue
			}
			if opts.OnlyTags {
				item.Reason = "当前仅处理标签"
				p.Items = append(p.Items, item)
				continue
			}
			merged, triples, unresolved := mergeProfileFields(*beforeP, *afterP, *curP, itemKey, opts.Conflicts)
			item.Fields = triples
			item.Before, item.After = nil, nil
			bp, ap, cp := *curP, merged, *curP
			item.ProfileBefore, item.ProfileAfter, item.ProfileCurrent = &bp, &ap, &cp
			if unresolved {
				item.Status, item.Action = HistoryPlanConflict, "三方冲突"
				item.Reason = "部分字段已被后续修改，请逐项选择保持当前或恢复本次前值"
			} else if historyProfileConfigEqual(*curP, merged) {
				item.Status, item.Reason = HistoryPlanSkipped, "配置文件已回到操作前值"
			} else {
				item.Status, item.Action, item.HasChanges = HistoryPlanReady, Settings, true
				item.Step = Step{Kind: Settings, Reason: "撤销 " + s.Name, ProfileBefore: &bp, ProfileAfter: &ap}
			}
			item.DefaultSelected = item.HasChanges && !unresolved
			item.Selected = historyOptionSelected(opts, itemKey, item.DefaultSelected)
			p.Items = append(p.Items, item)
			continue
		}

		before := st.Before
		afterActual := st.After
		if res.Rule != nil {
			afterActual = res.Rule
		}
		tagsBefore := st.TagsBefore
		if tagsBefore == nil && before != nil {
			tagsBefore = s.Tags.ByInstance[before.Key()]
		}
		tagsPost := st.TagsAfter
		tagsVerified := false
		if st.ChangeTags || st.Kind == Labels {
			if res.TagsVerified {
				tagsPost = res.Tags
				tagsVerified = true
			}
		}

		// 撤销新增：仅删除精确回读出的本实例。
		if st.Kind == Create || (before == nil && afterActual != nil && st.Kind != Labels) {
			if afterActual == nil {
				item.Status, item.Reason = HistoryPlanBlocked, "缺少本次新增实例的回读身份"
				p.Items = append(p.Items, item)
				continue
			}
			cur, exists := historyFindRuleByKey(current.Rules, afterActual.Key())
			if !exists {
				if cands := historyCandidates(*afterActual, current.Rules); len(cands) > 0 {
					item.Status, item.Action = HistoryPlanConflict, "标识冲突"
					item.Candidates = cands
					item.Reason = "本次新增实例已不存在，但同标识或同名对象仍存在；不删除其他实例"
				} else {
					item.Status, item.Reason = HistoryPlanSkipped, "本次新增实例已不存在，已回到原状态"
				}
				item.DefaultSelected = false
				item.Selected = historyOptionSelected(opts, itemKey, false)
				p.Items = append(p.Items, item)
				continue
			}
			choice := opts.Conflicts[itemKey+"|*"]
			// 比较当前值与本次写后值；外部修改需要用户明确决定是否仍删除整个实例。
			extraDiff := !historyRuleConfigEqual(*afterActual, cur)
			item.Before, item.Current = historyPtrCloneRule(afterActual), historyPtrCloneRule(&cur)
			item.TagsCurrent = slices.Clone(currentTags.ByInstance[cur.Key()])
			if extraDiff {
				item.Fields = append(item.Fields, HistoryFieldTriple{Field: "*", Label: "整个实例内容", Before: "本次新增时的值", After: "本次新增时的值", Current: "当前已被外部修改", Relevant: true, Conflict: true, Choice: choice})
			}
			switch {
			case extraDiff && choice == "":
				item.Status, item.Action = HistoryPlanConflict, Delete
				item.Reason = "该实例在本次写入后又被修改，须确认是否仍删除此实例"
			case extraDiff && choice == HistoryChoiceKeepCurrent:
				item.Status, item.Action, item.Reason = HistoryPlanSkipped, "skip", "用户选择保留当前实例"
			default:
				b := cur
				item.Status, item.Action, item.HasChanges = HistoryPlanReady, Delete, true
				item.Step = Step{Kind: Delete, Reason: "撤销新增：" + s.Name, Before: &b}
			}
			item.DefaultSelected = item.HasChanges && !(extraDiff && choice == "")
			item.Selected = historyOptionSelected(opts, itemKey, item.DefaultSelected)
			p.Items = append(p.Items, item)
			continue
		}

		// 撤销删除：重建前查重，支持显式映射或确认重建。
		if st.Kind == Delete || (st.After == nil && before != nil && st.Kind != Labels) {
			if before == nil {
				item.Status, item.Reason = HistoryPlanBlocked, "缺少删除前原值"
				p.Items = append(p.Items, item)
				continue
			}
			cands := historyCandidates(*before, current.Rules)
			mapping := opts.Mappings[itemKey]
			item.Candidates = cands
			item.MappedKey = mapping
			item.AllowRebuild = true
			for _, c := range cands {
				if c.ID.Key() == before.ID.Key() {
					item.AllowRebuild = false
				}
			}
			item.TagsBefore = slices.Clone(tagsBefore)
			var target *Rule
			if mapping == "rebuild" {
				if !item.AllowRebuild {
					item.Status, item.Reason = HistoryPlanBlocked, "同标识对象仍存在，禁止直接重建；请显式选择现有对象映射"
					item.DefaultSelected, item.Selected = false, historyOptionSelected(opts, itemKey, false)
					p.Items = append(p.Items, item)
					continue
				}
				rebuilt := *before
				rebuilt.Instance, rebuilt.Version = "", ""
				target = &rebuilt
			} else if mapping != "" {
				if m, ok := mappedCurrent(mapping, cands, current.Rules); ok {
					merged := *before
					merged.ID, merged.Instance = m.ID, m.Instance
					merged.Writable, merged.ReadOnlyReason = m.Writable, m.ReadOnlyReason
					target = &merged
				}
			} else if _, ok := historyFindRuleByKey(current.Rules, before.Key()); ok {
				item.Candidates = cands
				item.Reason = "同一实例标识再次出现，须核对是否恢复原值"
			}
			if target == nil && mapping == "" && len(cands) == 0 {
				rebuilt := *before
				rebuilt.Instance, rebuilt.Version = "", ""
				target = &rebuilt
			}
			if target == nil {
				item.Status, item.Action = HistoryPlanConflict, Create
				if item.Reason == "" {
					item.Reason = "原规则当前不存在或有同名/同标识对象，请明确选择映射、重建或跳过"
				}
				item.DefaultSelected, item.Selected = false, historyOptionSelected(opts, itemKey, false)
				p.Items = append(p.Items, item)
				continue
			}
			if exact, ok := historyFindRuleByKey(current.Rules, target.Key()); ok && target.Instance != "" {
				// 映射到现有实例：三方字段按“删除后无值”恢复 before。
				merged, triples, unresolved := mergeDeletedRestore(*before, exact, itemKey, opts.Conflicts)
				if unresolved {
					item.Status, item.Action = HistoryPlanConflict, historyChooseRuleStepKind(&exact, &merged, false)
					item.Reason = "目标实例存在三方字段冲突，请逐项确认"
					item.Fields = triples
					item.Before, item.After, item.Current = historyPtrCloneRule(&exact), &merged, historyPtrCloneRule(&exact)
					item.DefaultSelected, item.Selected = false, historyOptionSelected(opts, itemKey, false)
					p.Items = append(p.Items, item)
					continue
				}
				target = &merged
			}
			step := Step{Kind: historyChooseRuleStepKind(nil, target, len(tagsBefore) > 0), Reason: "撤销删除并恢复原标签：" + s.Name, Before: nil, After: target}
			// 若映射到已存在实例，则按编辑而非新增提交。
			if curMapped, ok := historyFindRuleByKey(current.Rules, target.Key()); ok && target.Instance != "" {
				curCopy := curMapped
				step.Kind = historyChooseRuleStepKind(&curCopy, target, !sameTagSet(currentTags.ByInstance[curMapped.Key()], tagsBefore))
				step.Before = &curCopy
				step.TagsBefore = slices.Clone(currentTags.ByInstance[curMapped.Key()])
				step.TagsAfter = slices.Clone(tagsBefore)
				step.ChangeTags = !sameTagSet(step.TagsBefore, tagsBefore)
			} else {
				step.ChangeTags = len(tagsBefore) > 0
				step.TagsAfter = slices.Clone(tagsBefore)
			}
			if step.Kind != Labels && step.Kind != Create && step.Kind != Edit && step.Kind != Enable && step.Kind != Disable {
				step.Kind = Edit
			}
			already := step.Kind != Create && step.Before != nil && step.After != nil && historyRuleConfigEqual(*step.Before, *step.After) && !step.ChangeTags
			if already {
				item.Status, item.Reason = HistoryPlanSkipped, "已恢复到原值"
			} else {
				item.Status, item.Action, item.HasChanges, item.Step = HistoryPlanReady, step.Kind, true, step
				item.Step.ID = st.ID
			}
			item.Before, item.After = step.Before, step.After
			item.TagsAfter, item.TagsCurrent = slices.Clone(tagsBefore), slices.Clone(currentTags.ByInstance[before.Key()])
			item.DefaultSelected = item.HasChanges
			item.Selected = historyOptionSelected(opts, itemKey, item.DefaultSelected)
			p.Items = append(p.Items, item)
			continue
		}

		// 编辑、启停或纯标签：按 Rule.Key 找实例，必要时由用户显式映射。
		identityTarget := before
		if afterActual != nil {
			identityTarget = afterActual
		}
		if identityTarget == nil {
			item.Status, item.Reason = HistoryPlanBlocked, "步骤缺少目标规则身份"
			p.Items = append(p.Items, item)
			continue
		}
		cands := historyCandidates(*identityTarget, current.Rules)
		var cur Rule
		var exists bool
		if m, ok := mappedCurrent(opts.Mappings[itemKey], cands, current.Rules); ok {
			cur, exists = m, true
			item.MappedKey = m.Key()
		} else {
			cur, exists = historyFindRuleByKey(current.Rules, identityTarget.Key())
		}
		item.Candidates = cands
		item.TagsCurrent = slices.Clone(currentTags.ByInstance[cur.Key()])
		if !exists {
			item.Status, item.Action = HistoryPlanConflict, Edit
			item.Reason = "操作对应实例已不存在或代次不一致，请显式映射或跳过"
			item.DefaultSelected, item.Selected = false, historyOptionSelected(opts, itemKey, false)
			p.Items = append(p.Items, item)
			continue
		}
		curTags := currentTags.ByInstance[cur.Key()]
		mergedRule := cur
		var triples []HistoryFieldTriple
		unresolvedFields := false
		if before != nil && afterActual != nil {
			mergedRule, triples, unresolvedFields = mergeRuleFields(*before, *afterActual, cur, itemKey, opts.Conflicts)
		}
		// 使用当前实例身份承载恢复值，避免旧 Instance 覆盖新映射对象。
		mergedRule.ID, mergedRule.Instance = cur.ID, cur.Instance
		mergedRule.Writable, mergedRule.ReadOnlyReason = cur.Writable, cur.ReadOnlyReason
		mergedTags := slices.Clone(curTags)
		unresolvedTags := false
		tagsChanged := false
		if st.ChangeTags || (st.Kind == Labels && tagsPost != nil) {
			if !tagsVerified {
				item.Warnings = append(item.Warnings, "标签写后回读未验证，本次仅处理可归属的规则字段，不自动撤销标签")
			} else {
				mergedTags, triplesTag, unresTag := mergeThreeWayTags(tagsBefore, tagsPost, curTags, itemKey, opts.Conflicts)
				triples = append(triples, triplesTag...)
				unresolvedTags = unresTag
				tagsChanged = !sameTagSet(curTags, mergedTags)
			}
		}
		item.Fields = triples
		bCopy, aCopy := cur, mergedRule
		item.Before, item.After, item.Current = &bCopy, &aCopy, &cur
		item.TagsBefore, item.TagsAfter, item.TagsCurrent = slices.Clone(tagsBefore), slices.Clone(mergedTags), slices.Clone(curTags)
		item.ReadOnly = !cur.Writable
		unresolved := unresolvedFields || unresolvedTags
		switch {
		case unresolved:
			item.Status, item.Action = HistoryPlanConflict, "三方冲突"
			item.Reason = "存在后续修改导致的字段或标签三方冲突，请逐项选择"
		case !historyRuleConfigEqual(cur, mergedRule) || tagsChanged:
			item.Status = HistoryPlanReady
			item.Action = historyChooseRuleStepKind(&cur, &mergedRule, tagsChanged)
			item.HasChanges = true
			item.Step = Step{Kind: item.Action, Reason: "逐次撤销：" + s.Name, Before: &bCopy, After: &aCopy, ChangeTags: tagsChanged, TagsBefore: slices.Clone(curTags), TagsAfter: slices.Clone(mergedTags)}
		default:
			item.Status, item.Reason = HistoryPlanSkipped, "当前值已等于原值，无需重复处理"
		}
		item.DefaultSelected = item.HasChanges
		item.Selected = historyOptionSelected(opts, itemKey, item.DefaultSelected)
		p.Items = append(p.Items, item)
	}
	return p, nil
}

func historyPtrCloneRule(r *Rule) *Rule {
	if r == nil {
		return nil
	}
	c := *r
	c.Interfaces = slices.Clone(r.Interfaces)
	c.Profiles = slices.Clone(r.Profiles)
	c.Missing = slices.Clone(r.Missing)
	if r.Extra != nil {
		c.Extra = make(map[string]string, len(r.Extra))
		for k, v := range r.Extra {
			c.Extra[k] = v
		}
	}
	return &c
}

// mergeDeletedRestore 用于用户已明确将原已删除规则映射到某个现存实例时的字段核对。
func mergeDeletedRestore(original, cur Rule, itemKey string, choices map[string]string) (Rule, []HistoryFieldTriple, bool) {
	merged := cur
	triples := make([]HistoryFieldTriple, 0)
	unresolved := false
	for _, f := range historyRuleFields {
		b, c := f.get(original), f.get(cur)
		if historyFieldEqual(f.name, b, c, &original, &cur) {
			continue
		}
		choice := choices[itemKey+"|"+f.name]
		rawSet := b
		if choice == "" {
			unresolved = true
			rawSet = c
		} else if choice == HistoryChoiceKeepCurrent {
			rawSet = c
		}
		_ = f.set(&merged, rawSet)
		triples = append(triples, HistoryFieldTriple{Field: f.name, Label: f.label, Before: f.format(b), After: f.format(b), Current: f.format(c), Relevant: true, Conflict: true, Choice: choice})
	}
	return merged, triples, unresolved
}

// ValidateSelection 检查当前选择是否可生成可执行请求（供界面即时禁用确认）。
func (p HistoryPlan) ValidateSelection() error {
	_, err := p.Request()
	return err
}

// Request 把用户已勾选且无未解决冲突的项目转换为统一变更预览请求。
// 相同非空 Group 的可执行项目必须整组选择或整组不选，绝不拆开依赖步骤。
func (p HistoryPlan) Request() (Request, error) {
	type groupState struct{ selected, unselected int }
	groups := make(map[string]*groupState)
	for _, it := range p.Items {
		if it.Group == "" || it.Status == HistoryPlanBlocked || it.Status == HistoryPlanSkipped {
			continue
		}
		g := groups[it.Group]
		if g == nil {
			g = &groupState{}
			groups[it.Group] = g
		}
		if it.Selected {
			g.selected++
		} else {
			g.unselected++
		}
	}
	for name, g := range groups {
		if g.selected > 0 && g.unselected > 0 {
			return Request{}, fmt.Errorf("相互依赖的一组步骤不可拆开部分执行（组 %s），请整组选择或整组跳过", name)
		}
	}
	var steps []Step
	warnings := slices.Clone(p.Warnings)
	for _, it := range p.Items {
		if !it.Selected || it.Status == HistoryPlanSkipped {
			continue
		}
		if it.Status == HistoryPlanBlocked {
			return Request{}, fmt.Errorf("项目「%s」不可执行：%s", it.Title, it.Reason)
		}
		if it.Status == HistoryPlanConflict {
			return Request{}, fmt.Errorf("项目「%s」仍有未解决的三方或身份冲突", it.Title)
		}
		if it.RequiresConfirm && !it.Confirmed {
			return Request{}, fmt.Errorf("删除备份后新增对象「%s」需要逐项确认", it.Title)
		}
		if !it.HasChanges {
			continue
		}
		st := it.Step
		st.Group = it.Group
		if st.Kind == "" {
			return Request{}, fmt.Errorf("项目「%s」未生成有效步骤", it.Title)
		}
		st.ID = fmt.Sprintf("%s-%d", p.Kind, len(steps)+1)
		if st.Group != "" {
			st.Group = p.ParentID + ":" + st.Group
		}
		steps = append(steps, st)
	}
	if len(steps) == 0 {
		var conflicts, blocked, available int
		for _, it := range p.Items {
			switch it.Status {
			case HistoryPlanConflict:
				conflicts++
			case HistoryPlanBlocked:
				blocked++
			case HistoryPlanReady:
				if it.HasChanges {
					available++
				}
			}
		}
		switch {
		case conflicts > 0:
			return Request{}, fmt.Errorf("有 %d 项冲突待处理，请核对关联规则和处理方式，或勾选其他可执行项。", conflicts)
		case available > 0:
			return Request{}, errors.New("尚未选择变更，请勾选要处理的项目。")
		case blocked > 0:
			return Request{}, fmt.Errorf("有 %d 项不可执行，请查看各项原因。", blocked)
		default:
			return Request{}, errors.New("当前范围没有需要执行的变更。")
		}
	}
	return Request{
		Title: p.Title, Kind: p.Kind, ParentID: p.ParentID,
		PolicyVersion: p.PolicyVersion, TagVersion: p.TagVersion,
		Steps: steps, Warnings: warnings,
	}, nil
}
