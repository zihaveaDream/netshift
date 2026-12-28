package ui

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

type fwHistPlanDraft struct {
	snap                            fw.Snapshot
	mode                            string // restore 或 undo
	selected, confirmed             map[string]bool
	mappings, conflicts             map[string]string
	onlyChanges, onlyTags, skipTags bool
	touched, changed, technical     bool
	reviewChanges                   bool
	stale                           bool
	adapters                        []fw.Adapter
	open                            map[string]bool
	page                            int
	plan                            fw.HistoryPlan
	err                             string
}

func (d *fwHistPlanDraft) compute(policy fw.Policy, tags fw.TagIndex) {
	d.adapters = fwHistAdapters(policy.Adapters, d.snap.InterfaceNames)
	// 勾选和关联保留在原草稿，删除授权和覆盖当前值的决定只适用于当时看到的版本。
	if d.plan.PolicyVersion != "" && (d.plan.PolicyVersion != policy.Version || d.plan.TagVersion != tags.Version) {
		clear(d.confirmed)
		for key, choice := range d.conflicts {
			if choice == fw.HistoryChoiceApplyTarget {
				delete(d.conflicts, key)
			}
		}
		d.reviewChanges = true
	}
	opts := fw.HistoryPlanOptions{
		Selected: d.selected, Confirmed: d.confirmed, Mappings: d.mappings, Conflicts: d.conflicts,
		OnlyTags: d.onlyTags, SkipTags: d.skipTags,
	}
	var err error
	if d.mode == "undo" {
		d.plan, err = fw.BuildUndoPlan(d.snap, policy, tags, opts)
	} else {
		d.plan, err = fw.BuildRestorePlan(d.snap, policy, tags, opts)
	}
	d.changed, d.err = false, ""
	if err != nil {
		d.err = err.Error()
		d.plan.Items = nil
		return
	}
	// 额外规则属于备份范围外的对象。仅恢复标签时排除系统操作，
	// 保留其他模式的勾选和确认草稿，不把它们带到本次请求中。
	if d.onlyTags && d.mode == fw.Restore {
		for i := range d.plan.Items {
			it := &d.plan.Items[i]
			if it.Extra {
				it.Selected, it.HasChanges, it.RequiresConfirm = false, false, false
				it.Status, it.Action, it.Reason = fw.HistoryPlanSkipped, "keep", "仅恢复标签，保留这条规则"
			}
		}
	}
}

func (d *fwHistPlanDraft) markChanged() {
	d.changed, d.touched = true, true
}

func (d *fwHistPlanDraft) toggleItem(it fw.HistoryPlanItem, on bool) {
	d.markChanged()
	d.selected[it.Key] = on
	if !on {
		delete(d.confirmed, it.Key)
	}
	if it.Group != "" {
		for _, peer := range d.plan.Items {
			if peer.Group == it.Group && peer.Status != fw.HistoryPlanBlocked {
				d.selected[peer.Key] = on
				if !on {
					delete(d.confirmed, peer.Key)
				}
			}
		}
	}
}

func (d *fwHistPlanDraft) mapItem(it fw.HistoryPlanItem, code string) {
	if code == "" {
		delete(d.mappings, it.Key)
	} else {
		d.mappings[it.Key] = code
	}
	for key := range d.conflicts {
		if strings.HasPrefix(key, it.Key+"|") {
			delete(d.conflicts, key)
		}
	}
	delete(d.confirmed, it.Key)
	d.toggleItem(it, code != "")
}

func fwHistChoiceLabel(code, targetLabel string) string {
	switch code {
	case fw.HistoryChoiceKeepCurrent:
		return "保持当前值"
	case fw.HistoryChoiceApplyTarget:
		return targetLabel
	}
	return "请选择处理方式"
}

func fwHistChoiceCode(label, targetLabel string) string {
	switch label {
	case "保持当前值":
		return fw.HistoryChoiceKeepCurrent
	case targetLabel:
		return fw.HistoryChoiceApplyTarget
	}
	return ""
}

func mappingFWHistSupported(it fw.HistoryPlanItem, mode string) bool {
	if mode == "restore" {
		return len(it.Candidates) > 0 || it.AllowRebuild
	}
	// 撤销新增仅能删除原实例，出现同名对象时禁止改为删除候选规则。
	return it.AllowRebuild || it.MappedKey != "" || len(it.Candidates) > 0 &&
		(it.Action == fw.Edit || it.Action == fw.Create || strings.HasPrefix(it.Key, "label-undo:"))
}

func fwHistPlanTitle(it fw.HistoryPlanItem) string {
	if it.ProfileBefore != nil {
		return fwRuleProfileShort(it.ProfileBefore.Name) + "网络防护"
	}
	if strings.HasPrefix(it.Key, "profile:") {
		return fwRuleProfileShort(strings.TrimPrefix(it.Key, "profile:")) + "网络防护"
	}
	return nonEmptyFWHist(it.Title, "未命名规则")
}

func fwHistPlanReason(it fw.HistoryPlanItem, technical bool) string {
	if !technical && it.Status == fw.HistoryPlanBlocked {
		switch {
		case strings.HasPrefix(it.Reason, "快照引用的网卡已不存在或被替换"), strings.HasPrefix(it.Reason, "网卡接口已替换或缺失"):
			return "备份中的网卡已移除或被替换，无法恢复到原网卡。请展开技术信息核对。"
		case strings.HasPrefix(it.Reason, "快照原条件缺失"), strings.HasPrefix(it.Reason, "原始条件缺失"):
			return "备份缺少规则条件，请核对后选择仅恢复本地标签。"
		case strings.HasPrefix(it.Reason, "快照配置文件字段不完整"):
			return "备份中的防护设置不完整，已暂停恢复。"
		}
	}
	return it.Reason
}

func fwHistPlanState(it fw.HistoryPlanItem) (string, ui.Color) {
	switch it.Status {
	case fw.HistoryPlanConflict:
		return "待处理冲突", colWarn
	case fw.HistoryPlanBlocked:
		return "不可执行", colDanger
	case fw.HistoryPlanReady:
		action, _ := fwPreviewOperation(it.Action)
		if it.Extra && !it.Selected {
			return "保留", colLabel
		}
		if it.Action == fw.Delete {
			return "删除", colDanger
		}
		return action, colAccent
	default:
		return "已跳过", colTextMuted
	}
}

func fwHistPlanValue(field, value string) string {
	if value == "" {
		return "未设置"
	}
	switch field {
	case "Action", "DefaultInbound", "DefaultOutbound":
		return actionLabelUI(value)
	case "Direction":
		return fwRuleDirLabel(value)
	case "Protocol":
		return fwRuleProtoLabel(value)
	case "Profiles":
		return fwRuleProfilesText(strings.Split(value, ", "))
	case "Extra":
		var values map[string]string
		if err := json.Unmarshal([]byte(value), &values); err != nil {
			return "附加条件未读取"
		}
		return fwHistExtraText(values)
	case "InterfaceType":
		return fwRuleIfaceTypeLabel(value)
	case "LocalAddr", "RemoteAddr":
		return fwRuleAnyText(value, "全部地址")
	case "LocalPort", "RemotePort":
		return fwRuleAnyText(value, "全部端口")
	case "Program":
		return fwRuleAnyText(value, "全部程序")
	case "Service":
		return fwRuleAnyText(value, "全部服务")
	}
	return value
}

func (d *fwHistPlanDraft) drawMapping(c *ui.Context, it fw.HistoryPlanItem) {
	labels := []string{"暂不关联"}
	codes := map[string]string{}
	selected := labels[0]
	badges := fwRuleIdentityBadges(it.Candidates)
	for j, cand := range it.Candidates {
		label := fmt.Sprintf("%d. %s，%s %s", j+1, boolOnOff(cand.Enabled, "已启用", "已停用"), fwRuleProtocolText(cand), fwRuleAnyText(cand.LocalPort, "全部端口"))
		if badge := badges[cand.Key()]; badge != "" {
			label += "（" + badge + "）"
		}
		labels = append(labels, label)
		codes[label] = cand.Key()
		if cand.Key() == it.MappedKey {
			selected = label
		}
	}
	if it.AllowRebuild {
		const rebuild = "重建规则，保留同名规则"
		labels = append(labels, rebuild)
		codes[rebuild] = "rebuild"
		if it.MappedKey == "rebuild" {
			selected = rebuild
		}
	}
	if it.MappedKey != "" && selected == labels[0] {
		selected = "原关联已失效，请重新选择"
		labels = append(labels, selected)
	}
	formRowW(c, "关联规则", 90, func() {
		if ui.Select(c, &selected, labels).Grow(1).MinWidth(0).Height(rowH - 2).Label("实例映射选择").FontSize(bodySize).Disabled(d.stale).Changed() {
			d.mapItem(it, codes[selected])
		}
	})
	// 用候选序号对照全名与范围，任何决定都按完整 Rule.Key 保存。
	for i, r := range it.Candidates {
		nics := fwHistAdapterNames(strings.Join(r.Interfaces, ", "), d.adapters)
		desc := fmt.Sprintf("%d. %s（%s，%s）", i+1, r.Name, fwHistRuleScope(r), nics)
		tip := strings.Join([]string{r.Name, fwRuleAnyText(r.Program, "全部程序"), r.ID.Store, r.ID.Name, r.Instance, strings.Join(r.Interfaces, "、")}, "\n")
		nsTooltip(c, ui.Text(c, desc).FontSize(hintSize).FontFeatures("tnum").TextColor(colLabel).Wrap(), tip)
	}
}

func (d *fwHistPlanDraft) drawFields(c *ui.Context, it fw.HistoryPlanItem, adapters []fw.Adapter) {
	undo := d.mode == fw.Undo
	line := func(field, label string, values ...string) {
		ui.Row(c).Gap(8).AlignItems(ui.Start).Children(func() {
			ui.Text(c, label).Width(100).Shrink(0).FontSize(hintSize).TextColor(colLabel).Wrap()
			for _, value := range values {
				text := ui.Text(c, value).Basis(0).Grow(1).MinWidth(0).FontSize(bodySize).Wrap()
				if field == "" {
					text.FontSize(hintSize).FontWeight(weightMedium).TextColor(colLabel)
				} else if field == "LocalAddr" || field == "RemoteAddr" || field == "LocalPort" || field == "RemotePort" {
					text.Font(monoFont).FontFeatures("tnum")
				}
			}
		})
	}
	shown, heading := false, false
	for _, f := range it.Fields {
		if !f.Relevant && !f.Conflict || it.ReadOnly && !f.Conflict && it.Step.Kind == fw.Labels {
			continue
		}
		if !heading && (f.Field != "Extra" || d.technical) {
			if undo {
				line("", "项目", "操作前", "操作后", "当前值")
			} else {
				line("", "项目", "当前值", "备份值")
			}
			heading = true
		}
		shown = true
		label := f.Label
		value := func(raw string) string {
			if f.Field == "Interfaces" {
				label = "网卡"
				if d.technical {
					return raw
				}
				return fwHistAdapterNames(raw, adapters)
			}
			if f.Field == "Extra" && d.technical {
				return firstNonEmptyUI(raw, "未记录")
			}
			return fwHistPlanValue(f.Field, raw)
		}
		if f.Field == "Extra" && !d.technical {
			line(f.Field, label, fwHistPlanExtra(f, undo))
		} else {
			current, after := value(f.Current), value(f.After)
			if undo {
				line(f.Field, label, value(f.Before), after, current)
			} else {
				line(f.Field, label, current, after)
			}
		}
		if f.Conflict {
			target := "恢复操作前值"
			if f.Field == "*" {
				target = "确认删除此规则"
			} else if !undo {
				target = "使用备份值"
			}
			opts := []string{fwHistChoiceLabel("", target), fwHistChoiceLabel(fw.HistoryChoiceKeepCurrent, target), target}
			choice := fwHistChoiceLabel(f.Choice, target)
			formRowW(c, "冲突处理", 100, func() {
				if ui.Select(c, &choice, opts).Grow(1).MinWidth(0).Label("冲突处理 " + label).FontSize(bodySize).Height(rowH - 2).Disabled(d.stale).Changed() {
					key, code := it.Key+"|"+f.Field, fwHistChoiceCode(choice, target)
					if code == "" {
						delete(d.conflicts, key)
					} else {
						d.conflicts[key] = code
					}
					d.markChanged()
				}
			})
		}
	}
	if !it.HasChanges {
		return
	}
	if !shown || it.Step.Kind == fw.Create || it.Step.Kind == fw.Delete {
		fwHistStepDiff(c, it.Step, adapters, d.technical)
	} else if it.Step.ChangeTags {
		fwHistTagsDiff(c, it.Step.TagsBefore, it.Step.TagsAfter)
	}
}

func (d *fwHistPlanDraft) drawItem(c *ui.Context, it fw.HistoryPlanItem, adapters []fw.Adapter) {
	title := fwHistPlanTitle(it)
	state, color := fwHistPlanState(it)
	open := d.open[it.Key]
	mapping := mappingFWHistSupported(it, d.mode)
	showMapping := mapping && (it.Status == fw.HistoryPlanConflict || it.Status == fw.HistoryPlanBlocked || it.MappedKey != "" || open)
	ui.Column(c.Key("plan-"+it.Key)).Padding(10).Background(colSurface).Border(1, colBorderSoft).Radius(ctrlRadius).Gap(7).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			sel := it.Selected && it.Status != fw.HistoryPlanSkipped
			locked := d.stale || it.Status == fw.HistoryPlanSkipped || it.Status == fw.HistoryPlanBlocked && !it.Selected
			if ui.Checkbox(c, &sel, "").Label("选择 " + title).Disabled(locked).Changed() {
				d.toggleItem(it, sel)
			}
			ui.Text(c, title).FontSize(bodySize).FontWeight(weightMedium).Grow(1).MinWidth(0).Wrap()
			ui.Text(c, state).FontSize(bodySize).TextColor(color).Shrink(0).SingleLine()
			label := boolOnOff(open, "收起", "详情")
			if !open && mapping && !showMapping {
				label = "关联"
			}
			fwAction(c, label, 48, colLabel, func() { d.open[it.Key] = !open }).Label(label + " " + title)
		})
		if it.Reason != "" && (it.Status != fw.HistoryPlanSkipped || open || it.Extra) {
			ui.Text(c, fwHistPlanReason(it, d.technical)).FontSize(hintSize).TextColor(color).Wrap()
		}
		for _, warn := range it.Warnings {
			ui.Text(c, warn).FontSize(hintSize).TextColor(colWarn).Wrap()
		}
		if it.ReadOnly {
			fwCaption(c, "只读规则仅允许恢复本地标签。")
		}
		if it.Group != "" {
			fwCaption(c, "勾选或取消会同步到同组步骤。")
		}
		if showMapping {
			d.drawMapping(c, it)
		}
		if open {
			trafficKV(c, "来源", nonEmptyFWHist(it.Source, "未记录"))
			if it.Group != "" {
				trafficKV(c, "依赖组", it.Group)
			}
			if it.Current != nil {
				trafficKV(c, "当前规则", fwHistRuleScope(*it.Current))
				trafficKV(c, "当前网卡", fwHistAdapterNames(strings.Join(it.Current.Interfaces, ", "), adapters))
				trafficKV(c, "规则实例", it.Current.Instance)
			}
		}
		if (it.Status != fw.HistoryPlanSkipped || open) && (!it.Extra || it.Selected || open) {
			d.drawFields(c, it, adapters)
		}
		if it.RequiresConfirm && it.Selected {
			confirm := d.confirmed[it.Key]
			if ui.Checkbox(c, &confirm, "确认删除此规则，恢复前将另存一份备份").FontSize(bodySize).TextColor(colDanger).Disabled(d.stale).Changed() {
				d.confirmed[it.Key] = confirm
				d.markChanged()
			}
		}
		if it.Status == fw.HistoryPlanConflict && it.Selected {
			ui.Row(c).Children(func() {
				button(c, "跳过此项", fwButtonWidth("跳过此项"), func() { d.toggleItem(it, false) }).Disabled(d.stale)
			})
		}
	})
}

func (d *fwHistPlanDraft) drawPlan(c *ui.Context, policy fw.Policy, tags fw.TagIndex) {
	ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
		nsTooltip(c, ui.Text(c, d.snap.Name).Grow(1).MinWidth(0).FontSize(bodySize).FontWeight(weightHeading).SingleLine().Ellipsis("…"), d.snap.Name)
		ui.Text(c, fwHistTimeText(d.snap.At)).Font(monoFont).FontFeatures("tnum").FontSize(bodySize).Shrink(0)
	})
	ui.Row(c).AlignItems(ui.Center).Gap(14).Wrap().Children(func() {
		if ui.Checkbox(c, &d.onlyChanges, "只看变更").Changed() {
			d.page = 0
		}
		if d.mode == fw.Restore {
			if ui.Checkbox(c, &d.onlyTags, "仅恢复本地标签").Disabled(d.stale).Changed() {
				if d.onlyTags {
					d.skipTags = false
				}
				d.page = 0
				d.markChanged()
			}
			if ui.Checkbox(c, &d.skipTags, "不恢复本地标签").Disabled(d.stale || d.onlyTags).Changed() {
				d.page = 0
				d.markChanged()
			}
		}
	})
	if !d.stale && (d.changed || d.plan.PolicyVersion != policy.Version || d.plan.TagVersion != tags.Version) {
		d.compute(policy, tags)
	}
	if d.err != "" {
		return
	}
	if d.reviewChanges {
		ui.Text(c, "策略或标签已更新，请重新核对变更并确认删除和冲突处理。").FontSize(bodySize).TextColor(colWarn).Wrap()
	}
	if d.mode == fw.Restore && !d.onlyTags {
		fwCaption(c, "防护设置默认不恢复。备份范围外的规则默认保留，删除须逐条确认。")
	}
	if d.snap.Kind != fw.Labels {
		fwCaption(c, "已中断的连接、已发生的访问和组织策略变更无法撤回。")
	}
	if !d.snap.Complete || len(d.snap.Missing) > 0 {
		fwHistMissing(c, d.snap)
	}
	if len(policy.Missing) > 0 {
		ui.Text(c, "当前策略读取不完整："+strings.Join(policy.Missing, "、")).TextColor(colWarn).Wrap()
	}
	fwMoreButton(c, "技术信息", &d.technical)
	if d.technical {
		fwPanel(c, func() {
			fwHistNumericKV(c, "备份编号", d.snap.ID)
			fwHistNumericKV(c, "策略版本", d.plan.PolicyVersion)
			fwHistNumericKV(c, "标签版本", d.plan.TagVersion)
			for _, w := range d.plan.Warnings {
				fwCaption(c, w)
			}
		})
	}
	var shown []int
	selected := 0
	for i, it := range d.plan.Items {
		if it.Selected && it.HasChanges {
			selected++
		}
		if !d.onlyChanges || it.HasChanges || it.Status == fw.HistoryPlanBlocked || it.Status == fw.HistoryPlanConflict || it.MappedKey != "" || it.Extra && !d.onlyTags {
			shown = append(shown, i)
		}
	}
	fwSectionTitle(c, fmt.Sprintf("已选 %d 项，当前显示 %d 项", selected, len(shown)))
	start, end := fwHistDetailPage(c, len(shown), &d.page, 30)
	for _, i := range shown[start:end] {
		d.drawItem(c, d.plan.Items[i], d.adapters)
	}
	if len(shown) == 0 {
		fwCaption(c, "没有符合显示条件的项目。")
	}
}

func (a *App) fwHistPlanSummary(plan fw.HistoryPlan, req fw.Request, err error, ads []fw.Adapter) {
	var page int
	var technical bool
	source := a.fw.history.planSource
	// 成功生成请求时完全沿用 Request 的步骤和顺序。受阻时仍列出已选项和具体原因。
	var blocked []fw.HistoryPlanItem
	selected := 0
	if err != nil {
		for _, it := range plan.Items {
			if it.Selected && it.Status != fw.HistoryPlanSkipped {
				selected++
				blocked = append(blocked, it)
			}
		}
		// 身份冲突默认不勾选。仍要列出这些待核对项，不把零选择当作已符合。
		if selected == 0 {
			for _, it := range plan.Items {
				if it.Status == fw.HistoryPlanConflict || it.Status == fw.HistoryPlanBlocked {
					blocked = append(blocked, it)
				}
			}
		}
	}
	var dlg *fwDialog
	dlg = a.fwPush(fwDialog{
		Title: "变更摘要", Cancel: "返回", Drawer: true,
		Body: func(c *ui.Context) {
			dlg.Error = firstNonEmptyUI(source.problem(a), errTextFWHistPlan(err))
			if err != nil {
				fwSectionTitle(c, fmt.Sprintf("已选 %d 项，尚未生成执行步骤", selected))
				if len(blocked) > 0 {
					fwMoreButton(c, "技术信息", &technical)
				}
				lo, hi := fwHistDetailPage(c, len(blocked), &page, 20)
				for _, it := range blocked[lo:hi] {
					fwPanel(c, func() {
						label, _ := fwHistPlanState(it)
						fwSectionTitle(c, fwHistPlanTitle(it)+"（"+label+"）")
						fwCaption(c, fwHistPlanReason(it, technical))
						if it.HasChanges {
							fwHistStepDiff(c, it.Step, ads, technical)
						}
					})
				}
				return
			}
			fwSectionTitle(c, fmt.Sprintf("已选 %d 个变更步骤", len(req.Steps)))
			for _, step := range req.Steps {
				if step.Before != nil && len(step.Before.Extra) > 0 || step.After != nil && len(step.After.Extra) > 0 {
					fwMoreButton(c, "技术信息", &technical)
					break
				}
			}
			lo, hi := fwHistDetailPage(c, len(req.Steps), &page, 20)
			for i := lo; i < hi; i++ {
				st := req.Steps[i]
				fwPanel(c, func() {
					fwSectionTitle(c, fwHistStepCaption(i, st))
					fwHistStepDiff(c, st, ads, technical)
				})
			}
		},
	})
}

func errTextFWHistPlan(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (a *App) fwHistOpenPlan(snap fw.Snapshot, mode string) {
	if a.store == nil {
		return
	}
	if snap.Device != "" && a.fw.policy.Device != "" && snap.Device != a.fw.policy.Device {
		a.fwDetails("来源设备不一致", "这份备份来自其他设备，已停止恢复或撤销。")
		return
	}
	source := a.fwHistFreezeSource(snap)
	if source == nil {
		return
	}
	d := &fwHistPlanDraft{
		snap: source.snap, mode: mode, onlyChanges: true, open: make(map[string]bool),
		selected: make(map[string]bool), confirmed: make(map[string]bool),
		mappings: make(map[string]string), conflicts: make(map[string]string),
	}
	// 暂时读取不完整时保留可阅读的上次差异与当前草稿；完整的新版本到达后再核对选择。
	displayPolicy, displayTags := a.fw.policy, a.fw.tags
	d.compute(displayPolicy, displayTags)
	if d.err != "" {
		a.fwDetails("生成变更计划失败", d.err)
		return
	}
	a.fw.history.planSource = source
	var dlg *fwDialog
	var req fw.Request
	var reqErr error
	dlg = a.fwPush(fwDialog{
		Title: boolOnOff(mode == fw.Undo, "撤销变更", "恢复规则"), Cancel: "取消", Drawer: true,
		Dirty: func() bool { return d.touched },
		OnClose: func() {
			if a.fw.history.planSource == source {
				a.fw.history.planSource = nil
			}
		},
		Body: func(c *ui.Context) {
			problem := source.problem(a)
			readProblem := a.fw.draftReadProblem()
			if problem == "" && snap.Device != "" && a.fw.policy.Device != "" && snap.Device != a.fw.policy.Device {
				problem = "当前设备与备份来源不一致，请重新核对。"
			}
			d.stale = problem != ""
			if !d.stale && readProblem == "" {
				displayPolicy, displayTags = a.fw.policy, a.fw.tags
			}
			d.drawPlan(c, displayPolicy, displayTags)
			if d.stale {
				req, reqErr = fw.Request{}, nil
				dlg.Error = problem
				return
			}
			if d.changed {
				d.compute(displayPolicy, displayTags)
			}
			req, reqErr = d.plan.Request()
			dlg.Error = firstNonEmptyUI(d.err, readProblem, errTextFWHistPlan(reqErr))
		},
		Actions: func(c *ui.Context) {
			width := fwButtonWidth("查看变更摘要", "预览变更")
			button(c, "查看变更摘要", width, func() {
				if !d.stale && source.problem(a) == "" {
					a.fwHistPlanSummary(d.plan, req, reqErr, d.adapters)
				}
			}).Label("计划操作：查看变更摘要").Shrink(0).Disabled(d.stale)
			primaryButton(c, "预览变更", width, func() {
				if a.fwTop() != dlg || dlg.Error != "" || a.fw.writing || d.stale || source.problem(a) != "" || a.fw.draftReadProblem() != "" {
					return
				}
				// 预览压栈，返回后继续原有筛选、勾选和冲突选择。
				a.fwPreview(req)
			}).Label("计划操作：预览变更").Shrink(0).Disabled(dlg.Error != "" || a.fw.writing)
		},
	})
}
