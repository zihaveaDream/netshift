package firewall

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

func effectiveGroupTag(wi *planWorkItem) string {
	if wi.base.Group != "" {
		return wi.base.Group
	}
	if len(wi.steps) > 1 {
		return "grp|" + wi.key
	}
	return ""
}

func distinctVariants(list []Step) []Step {
	var out []Step
	for _, s := range list {
		found := false
		for _, o := range out {
			if variantSame(o, s) {
				found = true
				break
			}
		}
		if !found {
			out = append(out, s)
		}
	}
	return out
}

func variantSame(a, b Step) bool {
	if a.Kind != b.Kind || a.ChangeTags != b.ChangeTags || !tagSliceEqual(a.TagsAfter, b.TagsAfter) {
		return false
	}
	if (a.After == nil) != (b.After == nil) || (a.Before == nil) != (b.Before == nil) {
		return false
	}
	if a.After != nil && b.After != nil && (!ChangeSameConditions(*a.After, *b.After) || a.After.Name != b.After.Name) {
		return false
	}
	if a.ProfileAfter != nil && b.ProfileAfter != nil {
		return profileSameTarget(*a.ProfileAfter, *b.ProfileAfter)
	}
	return true
}

func summarizeVariantTarget(s Step) string {
	switch {
	case s.Kind == Settings && s.ProfileAfter != nil:
		return s.ProfileAfter.Name + "：" + profileSummary(*s.ProfileAfter)
	case s.After == nil && s.Before != nil:
		return "删除「" + s.Before.Name + "」（" + s.Before.ID.Name + "）"
	case s.After != nil:
		return ChangeDescribeRule(*s.After)
	default:
		return s.Kind + " / " + s.Reason
	}
}

func profileSameTarget(cur, want Profile) bool {
	return cur.Enabled == want.Enabled &&
		strings.EqualFold(strings.TrimSpace(cur.DefaultInbound), strings.TrimSpace(want.DefaultInbound)) &&
		strings.EqualFold(strings.TrimSpace(cur.DefaultOutbound), strings.TrimSpace(want.DefaultOutbound)) &&
		cur.BlockAll == want.BlockAll && cur.MergeLocal == want.MergeLocal
}

func profileDiffText(b, a Profile) string {
	var diffs []string
	if b.Enabled != a.Enabled {
		diffs = append(diffs, "开关 "+boolText(b.Enabled, "开启", "关闭")+"→"+boolText(a.Enabled, "开启", "关闭"))
	}
	if !strings.EqualFold(b.DefaultInbound, a.DefaultInbound) {
		diffs = append(diffs, "默认入站 "+actionLabel(b.DefaultInbound)+"→"+actionLabel(a.DefaultInbound))
	}
	if !strings.EqualFold(b.DefaultOutbound, a.DefaultOutbound) {
		diffs = append(diffs, "默认出站 "+actionLabel(b.DefaultOutbound)+"→"+actionLabel(a.DefaultOutbound))
	}
	if b.BlockAll != a.BlockAll {
		diffs = append(diffs, "阻止所有入站例外 "+boolText(b.BlockAll, "开", "关")+"→"+boolText(a.BlockAll, "开", "关"))
	}
	if b.MergeLocal != a.MergeLocal {
		diffs = append(diffs, "本地规则合并 "+boolText(b.MergeLocal, "开", "关")+"→"+boolText(a.MergeLocal, "开", "关"))
	}
	return strings.Join(diffs, "；")
}

func addItemConflict(wi *planWorkItem, add func(ChangeConflict), c ChangeConflict) {
	if c.ItemKey == "" {
		c.ItemKey = wi.key
	}
	add(c)
	wi.confIDs = append(wi.confIDs, c.ID)
}

func buildSettingsItem(wi *planWorkItem, item *ChangePlanItem, base Step, p Policy, add func(ChangeConflict)) {
	skipOpt := ChangeOption{ID: "skip", Label: "不处理此项", Description: "保持当前配置文件设置不变"}
	pn := ""
	if base.ProfileBefore != nil {
		pn = base.ProfileBefore.Name
	} else if base.ProfileAfter != nil {
		pn = base.ProfileAfter.Name
	}
	item.Object = pn + "（配置文件设置）"
	item.Kind = Settings
	item.Action = "修改设置"
	prof := profileByName(p, pn)
	if prof == nil || base.ProfileAfter == nil {
		item.Current = "未读取到该配置文件或目标为空"
		item.Target = "无法生成有效设置"
		addItemConflict(wi, add, ChangeConflict{
			ID: "settings_invalid|" + wi.key, ItemKey: wi.key, Kind: "missing_object", Severity: ConflictBlocker,
			Title: "配置文件不存在或目标为空", Detail: "全量策略中未找到配置文件 " + pn + "，或请求缺少 ProfileAfter。",
			Options: []ChangeOption{skipOpt},
		})
		return
	}
	cur := *prof
	after := *base.ProfileAfter
	after.Name = cur.Name
	item.Origin = nonEmptyStr(cur.Source, "本机配置文件")
	item.Current = profileSummary(cur)
	item.Target = profileSummary(after)
	item.Steps = nil
	if !cur.Writable || len(cur.Missing) > 0 {
		reason := cur.ReadOnlyReason
		if reason == "" {
			reason = "配置文件标记为不可写或存在缺失字段"
		}
		addItemConflict(wi, add, ChangeConflict{
			ID: "settings_ro|" + wi.key, ItemKey: wi.key, Kind: "read_only", Severity: ConflictBlocker,
			Title: "配置文件不可写或受管限制", Detail: reason + "。原配置保持只读。",
			Options: []ChangeOption{skipOpt},
		})
		return
	}
	if profileSameTarget(cur, after) {
		wi.skip = true
		item.Skipped = true
		item.Action = "已符合跳过"
		item.Impact = "开关、默认动作与合并/例外设置已与目标一致，跳过写入。"
		wi.steps = nil
		return
	}
	item.Impact = profileDiffText(cur, after)
	pb, pa := cur, after
	st := Step{Kind: Settings, ProfileBefore: &pb, ProfileAfter: &pa, Reason: base.Reason}
	wi.steps = []Step{st}
	item.Steps = slices.Clone(wi.steps)
}

func buildPureTagItem(wi *planWorkItem, item *ChangePlanItem, base Step, p Policy, tags TagIndex, req Request, add func(ChangeConflict)) {
	skipOpt := ChangeOption{ID: "skip", Label: "不处理此项", Description: "保留原标签关联不变"}
	item.Kind = Labels
	item.Action = "标签调整"
	item.PureTag = true
	if base.Before == nil && base.After == nil && !base.ChangeTags {
		item.Object = "本地标签颜色目录调整"
		item.Origin = "本地标签元数据"
		item.Current = "原颜色目录按保存快照保留"
		item.Target = "目标颜色/目录：" + tagsLabel(base.TagsAfter)
		item.TagsAfter = slices.Clone(base.TagsAfter)
		item.TagChange = true
		item.Impact = "仅更新标签颜色目录（CommitTags 目录模式），不新增或移除任何规则的标签关联。"
		st := cloneStepPtr(base)
		st.Kind = Labels
		wi.steps = []Step{st}
		item.Steps = slices.Clone(wi.steps)
		return
	}
	if base.Before == nil {
		item.Current = "缺少目标规则"
		item.Target = "无法关联标签"
		addItemConflict(wi, add, ChangeConflict{
			ID: "tag_nobefore|" + wi.key, ItemKey: wi.key, Kind: "tag_identity", Severity: ConflictBlocker,
			Title: "标签步骤缺少明确的规则实例", Detail: "标签必须关联到具体实例（Rule.Key()），不能仅凭显示名称附加。",
			Options: []ChangeOption{skipOpt},
		})
		return
	}
	found, ok := findRuleExact(p, base.Before)
	if !ok {
		if other, byID := findRuleByID(p, base.Before.ID); byID {
			item.Object = ruleObjectLabel(other)
			item.Current = "原实例标签：" + tagsLabel(tags.ByInstance[base.Before.Key()])
			item.Target = "禁止映射到新实例"
			addItemConflict(wi, add, ChangeConflict{
				ID: "tag_inst|" + wi.key, ItemKey: wi.key, Kind: "tag_identity", Severity: ConflictBlocker,
				Title: "规则实例连续性存疑，标签不自动继承", Detail: fmt.Sprintf("原实例 %s 已不在当前策略中，同名/同标识规则现为实例 %s。禁止把旧标签按名称或复用标识自动套到新实例。", base.Before.Instance, other.Instance),
				Options: []ChangeOption{skipOpt},
			})
		} else {
			item.Object = ruleObjectLabel(*base.Before)
			item.Current = "规则已移除"
			item.Target = "无对象可标注"
			addItemConflict(wi, add, ChangeConflict{
				ID: "tag_gone|" + wi.key, ItemKey: wi.key, Kind: "missing_object", Severity: ConflictBlocker,
				Title: "关联规则已不存在", Detail: "完整策略读取中未找到该规则实例，标签修改已暂停。",
				Options: []ChangeOption{skipOpt},
			})
		}
		return
	}
	bCopy := found
	tBefore := tags.ByInstance[found.Key()]
	tAfter := base.TagsAfter
	if tAfter == nil {
		tAfter = []Tag{}
	}
	item.Object = ruleObjectLabel(found)
	item.Origin = ChangeRuleOrigin(found)
	item.Current = "当前标签：" + tagsLabel(tBefore)
	item.Target = "目标标签：" + tagsLabel(tAfter)
	item.TagsBefore = slices.Clone(tBefore)
	item.TagsAfter = slices.Clone(tAfter)
	item.TagChange = !tagSliceEqual(tBefore, tAfter)
	item.Impact = "仅修改 NetShift 数据目录中的本地标签元数据，不更改 Windows 规则名称、启停或权限。「临时规则」只是普通标签，移除标签会保留规则。"
	if !item.TagChange {
		wi.skip = true
		item.Skipped = true
		item.Action = "已符合跳过"
		item.Impact = "标签已与目标一致，跳过本地写入。"
		return
	}
	st := Step{Kind: Labels, Before: &bCopy, After: &bCopy, ChangeTags: true, TagsBefore: slices.Clone(tBefore), TagsAfter: slices.Clone(tAfter), Reason: base.Reason}
	wi.steps = []Step{st}
	item.Steps = slices.Clone(wi.steps)
}

func buildRuleBaseItem(ctx context.Context, wi *planWorkItem, item *ChangePlanItem, base Step, p Policy, tags TagIndex, req Request, nextNativeName func() string, add func(ChangeConflict)) {
	skipOpt := ChangeOption{ID: "skip", Label: "不处理此项", Description: "跳过该规则操作，保留原规则不变"}

	// 纯恢复默认意图（After 为空）交由 reset_default 冲突产生明确撤销步骤。
	if base.ResetDefault && base.After == nil && base.Kind != Delete {
		item.Object = "撤销目标范围内的明确例外"
		if base.Before != nil {
			item.Object = ruleObjectLabel(*base.Before)
			item.Current = ChangeDescribeRule(*base.Before)
		}
		item.Target = "撤销选定例外后按剩余规则与默认动作重算"
		item.Steps = nil
		return
	}

	mkInvalid := func(id, kind, title, detail string) {
		item.Current = "条件不完整"
		item.Target = "暂停提交"
		addItemConflict(wi, add, ChangeConflict{
			ID: id + "|" + wi.key, ItemKey: wi.key, Kind: kind, Severity: ConflictBlocker,
			Title: title, Detail: detail + "。请查看原条件或通过「返回高级编辑」调整后重新预览。",
			Options: []ChangeOption{skipOpt},
		})
	}

	switch base.Kind {
	case Delete:
		item.Kind = Delete
		item.Action = "删除"
		if base.Before == nil {
			mkInvalid("del_nobefore", "missing_condition", "删除步骤缺少原对象", "Before 为空")
			return
		}
		found, ok := findRuleExact(p, base.Before)
		if !ok {
			if other, byID := findRuleByID(p, base.Before.ID); byID {
				item.Object = ruleObjectLabel(other)
				mkInvalid("del_inst", "instance_reused", "原实例已被替换或标识复用", "原实例已不存在，当前同标识规则的实例为 "+other.Instance+"，拒绝误删新实例")
				return
			}
			item.Object = ruleObjectLabel(*base.Before)
			item.Current = "当前已不存在"
			item.Target = "已删除（目标状态）"
			wi.skip = true
			item.Skipped = true
			item.Action = "已符合跳过"
			item.Impact = "原对象在完整策略中已不存在，视为已符合删除目标，不重复删除。"
			return
		}
		bCopy := found
		item.Object = ruleObjectLabel(found)
		item.Origin = ChangeRuleOrigin(found)
		item.Current = ChangeDescribeRule(found)
		item.Target = "删除该实例（其他规则与同名其他实例保持不变）"
		if !found.Writable {
			mkInvalid("del_ro", "read_only", "规则为只读或受管，禁止删除", "来源 "+ChangeRuleOrigin(found)+"；"+nonEmptyStr(found.ReadOnlyReason, "规则不可写"))
			return
		}
		if len(found.Missing) > 0 {
			mkInvalid("del_miss", "missing_condition", "规则条件缺失，禁止删除", strings.Join(found.Missing, "、"))
			return
		}
		sameName, sameID := countRuleNameAndID(p, found)
		if found.ID.Name == "" || (sameName > 1 && sameID != 1) || (found.ID.Name == found.Name && sameName > 1) {
			mkInvalid("del_dupname", "duplicate_name", "同名规则无法安全区分，已停止删除", fmt.Sprintf("全量策略中有 %d 条同名规则、%d 条相同内部标识记录，系统接口存在只能按显示名称定位的风险", sameName, sameID))
			return
		}
		if sameName > 1 {
			item.Impact = fmt.Sprintf("存在 %d 条同名规则；本次仅按内部标识 %s 定位选中实例，回读将核对另外 %d 条同名项保持不变。", sameName, found.ID.Name, sameName-1)
		} else {
			item.Impact = "删除前自动保存原值与相关标签快照；仅当回读确认原实例移除且同名项未受影响时标为策略已验证。"
		}
		st := Step{Kind: Delete, Before: &bCopy, After: nil, Reason: base.Reason}
		wi.steps = []Step{st}
		item.Steps = slices.Clone(wi.steps)

	case Enable, Disable:
		item.Kind = base.Kind
		item.Action = kindLabel(base.Kind)
		if base.Before == nil {
			mkInvalid("en_nobefore", "missing_condition", "启停步骤缺少原对象", "Before 为空")
			return
		}
		found, ok := findRuleExact(p, base.Before)
		if !ok {
			item.Object = ruleObjectLabel(*base.Before)
			mkInvalid("en_missing", "missing_object", "目标规则已不存在或实例已变化", "未找到原实例 "+base.Before.Instance)
			return
		}
		wantEnabled := base.Kind == Enable
		if base.After != nil && base.Kind != Enable && base.Kind != Disable {
			wantEnabled = base.After.Enabled
		}
		bCopy := found
		after := found
		after.Enabled = wantEnabled
		item.Object = ruleObjectLabel(found)
		item.Origin = ChangeRuleOrigin(found)
		item.Current = ChangeDescribeRule(found)
		item.Target = ChangeDescribeRule(after)
		item.TagsBefore = slices.Clone(tags.ByInstance[found.Key()])
		item.TagsAfter = slices.Clone(tags.ByInstance[found.Key()])
		if !found.Writable {
			mkInvalid("en_ro", "read_only", "规则为只读或受管，禁止启停", "来源 "+ChangeRuleOrigin(found)+"；"+nonEmptyStr(found.ReadOnlyReason, "规则不可写"))
			return
		}
		if len(found.Missing) > 0 {
			mkInvalid("en_miss", "missing_condition", "规则条件缺失，暂停启停", strings.Join(found.Missing, "、"))
			return
		}
		if found.Enabled == wantEnabled {
			wi.skip = true
			item.Skipped = true
			item.Action = "已符合跳过"
			item.Impact = "启停状态已与目标一致，跳过写入。"
			return
		}
		item.Impact = boolText(wantEnabled, "启用后核对持久启停与 ActiveStore 活动匹配。", "停用后规则与标签保留，回读核对规则仍在且已退出活动匹配。")
		st := Step{Kind: base.Kind, Before: &bCopy, After: &after, Reason: base.Reason}
		wi.steps = []Step{st}
		item.Steps = slices.Clone(wi.steps)

	case Edit:
		item.Kind = Edit
		item.Action = "修改"
		if base.Before == nil || base.After == nil {
			mkInvalid("edit_ptr", "missing_condition", "编辑步骤前后值不完整", "编辑操作必须同时提供 Before 与 After")
			return
		}
		found, ok := findRuleExact(p, base.Before)
		if !ok {
			item.Object = ruleObjectLabel(*base.Before)
			mkInvalid("edit_missing", "missing_object", "待编辑的原规则实例已不存在", "实例 "+base.Before.Instance+" 未在当前完整策略中找到")
			return
		}
		item.Object = ruleObjectLabel(found)
		item.Origin = ChangeRuleOrigin(found)
		item.Current = ChangeDescribeRule(found)
		item.Target = ChangeDescribeRule(*base.After)
		item.TagsBefore = slices.Clone(tags.ByInstance[found.Key()])
		if !found.Writable {
			mkInvalid("edit_ro", "read_only", "规则为只读、第三方保护或组策略受管", nonEmptyStr(found.ReadOnlyReason, "来源 "+ChangeRuleOrigin(found)+" 的规则不可直接编辑"))
			return
		}
		if len(found.Missing) > 0 || len(base.After.Missing) > 0 {
			mkInvalid("edit_miss", "missing_condition", "原规则或目标存在未完整表达的条件，停止快捷提交", "缺失字段："+strings.Join(append(slices.Clone(found.Missing), base.After.Missing...), "、"))
			return
		}
		if msg := validateDraftFields(*base.After); msg != "" {
			mkInvalid("edit_invalid", "missing_condition", "目标条件校验未通过", msg)
			return
		}
		if msg := checkAdapterGUIDs(*base.After, p); msg != "" {
			mkInvalid("edit_adapter", "adapter_missing", "目标网卡 GUID 核对失败", msg)
			return
		}
		expanded, err := ExpandRule(ctx, p, *base.After)
		if err != nil || len(expanded) == 0 {
			msg := "规则拆分结果为空"
			if err != nil {
				msg = err.Error()
			}
			mkInvalid("edit_expand", "missing_condition", "目标规则规范化/拆分失败", msg)
			return
		}
		primaryTags := slices.Clone(tags.ByInstance[found.Key()])
		if base.ChangeTags {
			primaryTags = slices.Clone(base.TagsAfter)
			if primaryTags == nil {
				primaryTags = []Tag{}
			}
		}
		item.TagsAfter = slices.Clone(primaryTags)
		item.TagChange = base.ChangeTags && !tagSliceEqual(tags.ByInstance[found.Key()], primaryTags)
		var steps []Step
		for i, part := range expanded {
			partCopy := part
			if i == 0 {
				partCopy.ID = found.ID
				bc := found
				tagChg := item.TagChange
				st := Step{Kind: Edit, Before: &bc, After: &partCopy, ChangeTags: tagChg, TagsBefore: slices.Clone(tags.ByInstance[found.Key()]), TagsAfter: slices.Clone(primaryTags), Reason: base.Reason}
				if !tagChg {
					st.TagsAfter = nil
				}
				steps = append(steps, st)
			} else {
				partCopy.ID = freshCreateRuleID(partCopy.ID, p.Device, nextNativeName())
				st := Step{Kind: Create, Before: nil, After: &partCopy, ChangeTags: len(primaryTags) > 0, TagsAfter: slices.Clone(primaryTags), Reason: "编辑拆分新增实例（继承标签映射）"}
				steps = append(steps, st)
			}
		}
		if len(expanded) > 1 {
			item.Impact = fmt.Sprintf("编辑需拆分为 %d 条原生规则：原实例 %s 承载第 1 部分，其余 %d 条新建实例；标签映射为原实例保留/应用目标标签 %s，新建实例拟继承标签 %s，由本次确认统一授权。",
				len(expanded), shortRuleID(found), len(expanded)-1, tagsLabel(primaryTags), tagsLabel(primaryTags)) +
				" 同组步骤原子执行，任一拆分失败整体反向补偿；若原条件不能完整重现会停止拆分。"
		}
		if len(steps) == 1 && !editChanges(found, *steps[0].After) && !item.TagChange {
			wi.skip = true
			item.Skipped = true
			item.Action = "已符合跳过"
			item.Impact = "当前规则条件与标签已与目标一致，无需修改。"
			return
		}
		wi.steps = steps
		item.Steps = slices.Clone(wi.steps)

	case Create:
		item.Kind = Create
		item.Action = "新增"
		if base.After == nil {
			mkInvalid("cre_noafter", "missing_condition", "新增步骤缺少目标规则", "After 为空")
			return
		}
		item.Current = "原先不存在（新增独立规则）"
		item.Target = ChangeDescribeRule(*base.After)
		item.Origin = "NetShift"
		if strings.TrimSpace(base.After.Name) != "" {
			item.Object = "新建「" + strings.TrimSpace(base.After.Name) + "」（独立内部标识）"
		} else {
			item.Object = "新建防火墙规则"
		}
		if msg := validateDraftFields(*base.After); msg != "" {
			mkInvalid("cre_invalid", "missing_condition", "新增条件校验未通过", msg)
			return
		}
		if msg := checkAdapterGUIDs(*base.After, p); msg != "" {
			mkInvalid("cre_adapter", "adapter_missing", "目标网卡 GUID 核对失败", msg)
			return
		}
		expanded, err := ExpandRule(ctx, p, *base.After)
		if err != nil || len(expanded) == 0 {
			msg := "规则展开结果为空"
			if err != nil {
				msg = err.Error()
			}
			mkInvalid("cre_expand", "missing_condition", "新增规则规范化/拆分失败", msg)
			return
		}
		var remain []Rule
		var matchedNames []string
		var disabledDup *Rule
		for i := range expanded {
			part := expanded[i]
			if ex, ok := findIdenticalRule(p, part, true); ok {
				matchedNames = append(matchedNames, "「"+ex.Name+"」("+shortRuleID(ex)+")")
				continue
			}
			if dis, ok := findIdenticalRule(p, part, false); ok && disabledDup == nil && dis.Name == part.Name {
				d := dis
				disabledDup = &d
			}
			remain = append(remain, part)
		}
		if len(remain) == 0 {
			wi.skip = true
			item.Skipped = true
			item.Action = "已符合跳过"
			item.Impact = "已有完全相同且已生效的规则：" + strings.Join(matchedNames, "、") + "。保持原规则并跳过，避免重复创建（无差异不生成快照与系统写入）。"
			return
		}
		if disabledDup != nil {
			c := ChangeConflict{
				ID: "disabled_dup|" + wi.key, ItemKey: wi.key, Kind: "disabled_dup", Severity: ConflictChoice,
				Title: "已存在相同条件的停用规则", Detail: "规则「" + disabledDup.Name + "」（内部标识 " + disabledDup.ID.Name + "）条件相同但当前停用。可新建独立规则，或在确认可写时启用现有规则。",
				Options: []ChangeOption{
					{ID: "create_new", Label: "新建独立规则", Description: "创建新的内部标识实例，不改动现有停用对象。"},
					{ID: "enable_existing", Label: "改为启用现有同条件规则", Description: "复用现有实例并启用，仅当其原生可写且本次只对应一条规则时可选。", Disabled: !disabledDup.Writable || len(remain) != 1, Reason: "原规则只读/受管或本次目标拆分多条"},
					skipOpt,
				},
			}
			addItemConflict(wi, add, c)
		}
		var steps []Step
		tagAfter := slices.Clone(base.TagsAfter)
		for _, part := range remain {
			pc := part
			pc.ID = freshCreateRuleID(pc.ID, p.Device, nextNativeName())
			st := Step{Kind: Create, After: &pc, ChangeTags: len(tagAfter) > 0, TagsAfter: slices.Clone(tagAfter), Reason: base.Reason}
			if !st.ChangeTags && base.ChangeTags {
				st.ChangeTags = true
				st.TagsAfter = []Tag{}
			}
			steps = append(steps, st)
		}
		item.Target = ChangeDescribeRule(*base.After)
		if len(steps) > 1 {
			item.Impact = fmt.Sprintf("按方向/协议/地址族展开为 %d 条原生规则，共用新内部标识前缀段，各自回读真实实例身份。标签映射：%d 个新实例拟关联标签 %s。",
				len(steps), len(steps), tagsLabel(tagAfter))
		} else {
			item.Impact = "写前确定唯一内部标识 " + steps[0].After.ID.Name + "，回读核对全部条件及活动策略后确认实际实例身份。"
			if len(tagAfter) > 0 {
				item.Impact += " 回读身份后关联标签：" + tagsLabel(tagAfter) + "。"
			}
		}
		wi.steps = steps
		item.Steps = slices.Clone(wi.steps)
	default:
		mkInvalid("unknown_kind", "missing_condition", "不支持的变更类型", "Kind="+base.Kind)
	}
}

func nonEmptyStr(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

func checkAdapterGUIDs(r Rule, p Policy) string {
	if isAnyInterfaces(r.Interfaces) || len(r.Interfaces) == 0 || len(p.Adapters) == 0 {
		return ""
	}
	var missing []string
	for _, g := range r.Interfaces {
		found := false
		for _, ad := range p.Adapters {
			if normGUID(ad.GUID) == normGUID(g) {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, g)
		}
	}
	if len(missing) > 0 {
		return "指定网卡 GUID 在当前策略读取中不存在（可能已更换/同名换卡）：" + strings.Join(missing, "、")
	}
	return ""
}

func countRuleNameAndID(p Policy, target Rule) (nameCount, idCount int) {
	for _, r := range p.Rules {
		if r.Name == target.Name {
			nameCount++
		}
		if r.ID.Name != "" && r.ID.Name == target.ID.Name {
			idCount++
		}
	}
	return
}

func findIdenticalRule(p Policy, target Rule, enabledOnly bool) (Rule, bool) {
	for _, r := range p.Rules {
		if enabledOnly && !r.Enabled {
			continue
		}
		if !enabledOnly && r.Enabled {
			continue
		}
		if r.Name == target.Name && ChangeSameConditions(r, target) {
			return r, true
		}
	}
	return Rule{}, false
}

func firstAfterRule(wi *planWorkItem) *Rule {
	if len(wi.steps) > 0 && wi.steps[0].After != nil {
		return wi.steps[0].After
	}
	return wi.base.After
}

func originPortsForProgram(origin []Flow, prog string, before *Rule) string {
	if before != nil && !anyValue(before.LocalPort) {
		return nonEmptyRuleText(before.LocalPort)
	}
	var ports []uint16
	seen := map[uint16]bool{}
	for _, f := range origin {
		// 出站观测中的本地端口是临时源端口，不用它收窄服务范围。
		if normDir(f.Direction) == Outbound {
			continue
		}
		if f.LocalPort != 0 && !seen[f.LocalPort] && (samePath(f.Process.Path, prog) || prog == "") {
			seen[f.LocalPort] = true
			ports = append(ports, f.LocalPort)
		}
	}
	if len(ports) == 0 {
		return ""
	}
	slices.Sort(ports)
	var parts []string
	for _, p := range ports {
		parts = append(parts, strconv.Itoa(int(p)))
	}
	return strings.Join(parts, ",")
}

func complementDraftsValid(target Rule) (bool, string) {
	drafts, err := complementBlockDrafts(target)
	if err != nil {
		return false, err.Error()
	}
	if len(drafts) == 0 {
		return false, "目标已覆盖全部非回环地址，无剩余补集需要生成"
	}
	return true, ""
}

func targetProfilesForCheck(target Rule, p Policy) []string {
	if !listHasAny(target.Profiles) && len(target.Profiles) > 0 {
		return slices.Clone(target.Profiles)
	}
	var out []string
	for _, prof := range p.Profiles {
		if prof.Active {
			out = append(out, prof.Name)
		}
	}
	return out
}

func scopeRuleFromItem(wi *planWorkItem) Rule {
	if after := firstAfterRule(wi); after != nil {
		return *after
	}
	if wi.base.Before != nil {
		return *wi.base.Before
	}
	return Rule{Direction: Inbound, Action: Allow, Protocol: Any, LocalPort: Any}
}

func findExplicitAllowExceptions(p Policy, scope Rule) []Rule {
	var out []Rule
	for _, r := range p.Rules {
		if !r.Enabled || !strings.EqualFold(r.Action, Allow) {
			continue
		}
		if overlap, _ := rulesOverlap(r, scope); overlap {
			// 只列显式允许例外；默认 Block 的配置文件中显式 Allow 即例外。
			out = append(out, r)
		}
	}
	return out
}

// ruleWiderThan 判断现有允许规则 r 是否在来源或接口维度比目标规则更宽（覆盖目标之外的访问者）。
func ruleWiderThan(r, target Rule) bool {
	wider := false
	// 远端来源更宽。
	switch {
	case anyValue(r.RemoteAddr) && !anyValue(target.RemoteAddr):
		wider = true
	case !anyValue(r.RemoteAddr) && !anyValue(target.RemoteAddr):
		// r 在远端地址上覆盖了目标未包含的其他来源地址。
		if rem, _, err := subtractAddressRangesForSimple(r.RemoteAddr, target.RemoteAddr); err == nil && rem != "" {
			wider = true
		}
	}
	if !wider && (isAnyInterfaces(r.Interfaces) || isAnyInterfaces(target.Interfaces)) {
		if isAnyInterfaces(r.Interfaces) && !isAnyInterfaces(target.Interfaces) {
			wider = true
		}
	} else if !wider && len(r.Interfaces) > 0 && len(target.Interfaces) > 0 && !listHasAny(r.Interfaces) && !listHasAny(target.Interfaces) {
		extraIface := false
		for _, gi := range r.Interfaces {
			if !listHasFold(target.Interfaces, gi, true) {
				extraIface = true
			}
		}
		if extraIface {
			wider = true
		}
	}
	return wider
}

func wideRulesExtraScopeText(wideRules []Rule, target Rule, p Policy) string {
	otherPortsSet := map[string]bool{}
	otherIfaces := map[string]bool{}
	anyIfaceAll := false
	hasIPv6 := false
	for _, w := range wideRules {
		if wb, e1 := portRangesOf(w.LocalPort); e1 == nil {
			if tb, e2 := portRangesOf(target.LocalPort); e2 == nil {
				if rem := portRangesText(subtractPortRangeList(wb, tb)); rem != "" {
					otherPortsSet[rem] = true
				}
			}
		}
		if isAnyInterfaces(w.Interfaces) {
			anyIfaceAll = true
		} else {
			for _, g := range w.Interfaces {
				if !isAnyInterfaces(target.Interfaces) && listHasFold(target.Interfaces, g, true) {
					continue
				}
				name := g
				for _, ad := range p.Adapters {
					if normGUID(ad.GUID) == normGUID(g) && ad.Name != "" {
						name = ad.Name
						break
					}
				}
				otherIfaces[name] = true
			}
		}
		if !anyValue(w.RemoteAddr) {
			if _, v6, err := SplitAddresses(w.RemoteAddr); err == nil && v6 != "" {
				hasIPv6 = true
			}
		} else {
			hasIPv6 = true
		}
	}
	var parts []string
	if len(otherPortsSet) > 0 {
		var list []string
		for k := range otherPortsSet {
			list = append(list, k)
		}
		slices.Sort(list)
		parts = append(parts, "宽规则还覆盖其他本地端口（收窄/拆分将原样保留，整条停用会波及）："+strings.Join(limitStrings(list, 5), ", "))
	}
	if anyIfaceAll {
		parts = append(parts, "宽规则作用于全部接口，除目标接口外还覆盖其他适用接口上的访问路径")
	} else if len(otherIfaces) > 0 {
		var names []string
		for k := range otherIfaces {
			names = append(names, k)
		}
		slices.Sort(names)
		parts = append(parts, "宽规则还覆盖未选接口："+strings.Join(limitStrings(names, 8), "、")+"（方案 A/B 保留未选接口原行为）")
	}
	if hasIPv6 {
		parts = append(parts, "宽规则同样可能覆盖 IPv6 入站路径（方案 A 补集同时封住非目标 IPv6 来源，方案 B 按目标地址族/接口范围收窄）")
	}
	return strings.Join(parts, "；")
}

func subtractAddressRangesForSimple(base, minus string) (string, bool, error) {
	b, err := baseForSubtract(base)
	if err != nil {
		return "", false, err
	}
	return subtractAddressRanges(b, mustParseAddrs(minus), 128)
}

func mustParseAddrs(s string) []AddressRange {
	r, err := ParseAddresses(s)
	if err != nil {
		return nil
	}
	return r
}

func blockNarrowBatchValid(blockRules []Rule, target Rule, p Policy) (bool, string) {
	for _, b := range blockRules {
		if !b.Writable {
			return false, "包含只读/受管阻止规则「" + b.Name + "」（" + ChangeRuleOrigin(b) + "），只能保留现状并说明管理来源"
		}
		if _, _, err := blockNarrowReplacement(b, target, p); err != nil {
			return false, err.Error()
		}
	}
	return true, ""
}

func buildWideAllowOptions(wideRules []Rule, target Rule, p Policy, allowKeep bool) []ChangeOption {
	narrowOK := true
	narrowWhy := ""
	for _, w := range wideRules {
		if !w.Writable {
			narrowOK = false
			narrowWhy = "包含不可写/受管宽规则「" + w.Name + "」，只能对可写项处理或保留"
			break
		}
		if _, _, err := wideAllowReplacement(w, target, p); err != nil {
			narrowOK = false
			narrowWhy = err.Error()
			break
		}
	}
	cbOK, cbWhy := complementDraftsValid(target)
	var opts []ChangeOption
	opts = append(opts, ChangeOption{ID: "narrow", Label: "缩窄/无损拆分可写宽规则（保留无关端口）", Description: "原规则的其他端口部分保留原条件与实例，拆分新实例按预览映射标签；全部步骤成组执行。", Disabled: !narrowOK, Reason: narrowWhy})
	opts = append(opts, ChangeOption{ID: "disable", Label: "停用上述可写宽规则", Description: "若宽规则还包含其他端口，停用将同时影响那些端口，请在影响列核对。"})
	opts = append(opts, ChangeOption{ID: "block_complement", Label: "不改原宽规则，新增目标之外的补集阻止", Description: "利用阻止优先压制宽允许对其他来源的开放；补集排除目标来源与本机回环，仅作用于目标接口。", Disabled: !cbOK, Reason: cbWhy})
	if allowKeep {
		opts = append(opts, ChangeOption{ID: "keep", Label: "保留宽规则，仅叠加窄允许", Description: "其他来源仍可能通过宽规则访问，预览与结果明确保留此剩余风险。"})
	}
	return opts
}

func appendUniqueRules(dst []Rule, add ...Rule) []Rule {
	for _, r := range add {
		dup := false
		for _, d := range dst {
			if d.Key() == r.Key() && r.Key() != "" {
				dup = true
				break
			}
			if d.ID.Name != "" && d.ID.Name == r.ID.Name {
				dup = true
				break
			}
		}
		if !dup {
			dst = append(dst, r)
		}
	}
	return dst
}

func ruleNamesSummary(rules []Rule) string {
	var names []string
	for _, r := range rules {
		names = append(names, "「"+r.Name+"」("+shortRuleID(r)+"，端口 "+nonEmptyRuleText(r.LocalPort)+")")
	}
	return strings.Join(limitStrings(names, 8), "；")
}

func findConflictByID(conflicts []ChangeConflict, id string) *ChangeConflict {
	for i := range conflicts {
		if conflicts[i].ID == id {
			return &conflicts[i]
		}
	}
	return nil
}

func unresolvedItemConflicts(conflicts []ChangeConflict, wi *planWorkItem) []string {
	var out []string
	for _, cid := range wi.confIDs {
		if c := findConflictByID(conflicts, cid); c != nil {
			if c.Severity != ConflictInfo && !c.Resolved {
				out = append(out, c.Title)
			}
		}
	}
	return out
}

func itemHasIntrinsicSkipBlocker(wi planWorkItem) bool {
	return len(wi.steps) == 0 && !wi.skip
}

func validOptionSelected(c ChangeConflict) bool {
	if strings.TrimSpace(c.Selected) == "" {
		return false
	}
	for _, o := range c.Options {
		if o.ID == c.Selected && !o.Disabled {
			return true
		}
	}
	return false
}

func hasSkipOption(c ChangeConflict) bool {
	for _, o := range c.Options {
		if o.ID == "skip" && !o.Disabled {
			return true
		}
	}
	return false
}
