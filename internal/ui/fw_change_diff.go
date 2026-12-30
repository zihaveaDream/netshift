package ui

import (
	"strings"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

// 预览以已排序的实际步骤为准。一个逻辑项可能拆为多条规则，
// 也可能因处理冲突，额外停用或收窄其他规则。
func (a *App) fwPreviewRows(c *ui.Context, sess *fwChangeSession) {
	byID := make(map[string]*fw.ChangePlanItem)
	var excluded, skipped []*fw.ChangePlanItem
	for i := range sess.plan.Items {
		it := &sess.plan.Items[i]
		switch {
		case it.Excluded:
			excluded = append(excluded, it)
		case it.Skipped:
			skipped = append(skipped, it)
		default:
			for _, step := range it.Steps {
				byID[step.ID] = it
			}
		}
	}
	steps := sess.plan.Steps
	if len(steps) == 1 && fwRenameOnly(steps[0]) {
		st := steps[0]
		fwPanel(c, func() {
			fwSectionTitle(c, "只修改规则名称，访问权限不变")
			trafficKV(c, "原名称", st.Before.Name)
			trafficKV(c, "新名称", st.After.Name)
			fwAction(c, "详情", 64, colAccent, func() {
				a.fwPreviewDetail(st, byID[st.ID], fwPreviewFields(st, sess.frozenPolicy.Adapters), sess.frozenPolicy.Adapters)
			}).Label("查看变更 " + st.ID)
		})
		steps = nil
	}
	for len(steps) > 0 {
		tags := steps[0].Kind == fw.Labels
		n := 1
		for n < len(steps) && (steps[n].Kind == fw.Labels) == tags {
			n++
		}
		ui.Column(c).Shrink(0).Radius(cardRadius).Clip().Background(colSurface).Border(1, colBorderSoft).Children(func() {
			ui.Row(c).Padding(7, 12).Gap(8).AlignItems(ui.Center).Background(colSurfaceSubtle).Children(func() {
				fwText(c, "操作", 56, false)
				title := "规则 / 适用范围"
				if tags {
					title = "本地标签"
				}
				ui.Text(c, title).FontSize(hintSize).TextColor(colLabel).Grow(1).MinWidth(0)
				fwText(c, "变更前", 112, false)
				ui.Box(c).Width(16).Shrink(0)
				fwText(c, "变更后", 126, false)
				ui.Box(c).Width(44).Shrink(0)
			})
			for _, step := range steps[:n] {
				a.fwPreviewRow(c, sess, step, byID[step.ID])
			}
		})
		steps = steps[n:]
	}
	if len(skipped) > 0 && !sess.plan.NoDiff {
		label := "查看跳过项（" + itoaUI(len(skipped)) + "）"
		if sess.showSkipped {
			label = "收起跳过项"
		}
		ui.Row(c).Children(func() { nsAction(c, "layers", label, func() { sess.showSkipped = !sess.showSkipped }) })
	}
	if sess.showSkipped || sess.plan.NoDiff {
		excluded = append(excluded, skipped...)
	}
	for _, it := range excluded {
		label, why := "本次不执行", it.ExcludeReason
		if !it.Excluded {
			label, why = "已跳过", it.Impact
		}
		ui.Row(c).Padding(8, 12).AlignItems(ui.Center).Gap(10).Radius(ctrlRadius).Background(colSurface).Children(func() {
			trafficPill(c, label, trafficToneMuted)
			nsTooltip(c, ui.Text(c, it.Object).FontSize(bodySize-1).Grow(1).MinWidth(0).SingleLine().Ellipsis("…"), it.Object+"\n"+why)
			fwAction(c, "原因", 44, colAccent, func() {
				a.fwDetails(label, it.Object+"\n"+why+"\n\n变更前："+it.Current+"\n原目标："+it.Target)
			})
		})
	}
}

type fwPreviewField struct {
	name, before, after string
}

// 使用真实字段做比较，避免拆解给人阅读的长摘要。
func fwPreviewFields(st fw.Step, ads []fw.Adapter) []fwPreviewField {
	var fields []fwPreviewField
	add := func(name, before, after string) {
		if before != after {
			fields = append(fields, fwPreviewField{name, before, after})
		}
	}
	if b, t := st.ProfileBefore, st.ProfileAfter; b != nil && t != nil {
		add("防火墙", onOff(b.Enabled), onOff(t.Enabled))
		add("默认入站", actionLabelUI(b.DefaultInbound), actionLabelUI(t.DefaultInbound))
		add("默认出站", actionLabelUI(b.DefaultOutbound), actionLabelUI(t.DefaultOutbound))
		add(portAllBlocked, onOff(b.BlockAll), onOff(t.BlockAll))
		add("合并本地规则", onOff(b.MergeLocal), onOff(t.MergeLocal))
	} else if st.Kind != fw.Labels {
		b, t := st.Before, st.After
		switch {
		case b == nil && t != nil:
			add("规则", "无此规则", fwPreviewRuleAction(*t))
		case b != nil && t == nil:
			add("规则", fwPreviewRuleAction(*b), "移除规则")
		case b != nil && t != nil:
			add("启用状态", boolOnOff(b.Enabled, "已启用", "已停用"), boolOnOff(t.Enabled, "已启用", "已停用"))
			add("动作", actionLabelUI(b.Action), actionLabelUI(t.Action))
			add("方向", fwRuleDirLabel(b.Direction), fwRuleDirLabel(t.Direction))
			add("协议", fwRuleProtoLabel(b.Protocol), fwRuleProtoLabel(t.Protocol))
			add("本地端口", fwRuleAnyText(b.LocalPort, "全部端口"), fwRuleAnyText(t.LocalPort, "全部端口"))
			add("远端端口", fwRuleAnyText(b.RemotePort, "全部端口"), fwRuleAnyText(t.RemotePort, "全部端口"))
			add("本地地址", fwRuleAnyText(b.LocalAddr, "全部地址"), fwRuleAnyText(t.LocalAddr, "全部地址"))
			add("远端地址", fwRuleAnyText(b.RemoteAddr, "全部地址"), fwRuleAnyText(t.RemoteAddr, "全部地址"))
			add("程序路径", fwRuleAnyText(b.Program, "全部程序"), fwRuleAnyText(t.Program, "全部程序"))
			add("服务", fwRuleAnyText(b.Service, "全部服务"), fwRuleAnyText(t.Service, "全部服务"))
			add("网卡", fwPreviewInterfaces(*b, ads), fwPreviewInterfaces(*t, ads))
			add("网卡类型", fwRuleIfaceTypeLabel(b.InterfaceType), fwRuleIfaceTypeLabel(t.InterfaceType))
			add("适用网络", fwRuleProfilesText(b.Profiles), fwRuleProfilesText(t.Profiles))
			add("ICMP", b.ICMP, t.ICMP)
			add("规则名", b.Name, t.Name)
			add("说明", b.Description, t.Description)
		}
	}
	if st.Kind == fw.Labels || st.ChangeTags {
		fields = append(fields, fwPreviewField{"标签", fwChangeTagsText(st.TagsBefore), fwChangeTagsText(st.TagsAfter)})
	}
	return fields
}

func fwRenameOnly(st fw.Step) bool {
	b, a := st.Before, st.After
	return st.Kind == fw.Edit && !st.ChangeTags && b != nil && a != nil &&
		b.Name != a.Name && b.Description == a.Description && b.Group == a.Group && fw.ChangeSameConditions(*b, *a)
}

func fwPreviewInterfaces(r fw.Rule, ads []fw.Adapter) string {
	if len(r.Interfaces) <= 1 {
		return fwRuleIfaceSummary(r, ads)
	}
	var names []string
	for _, guid := range r.Interfaces {
		names = append(names, fwRuleIfaceSummary(fw.Rule{Interfaces: []string{guid}}, ads))
	}
	return strings.Join(names, "、")
}

func fwPreviewRuleAction(r fw.Rule) string {
	if !r.Enabled {
		return "已停用"
	}
	dir := fwRuleDirLabel(r.Direction)
	switch r.Action {
	case fw.Block:
		return "拦截" + dir
	case fw.Allow:
		return "放行" + dir
	}
	return "动作未知"
}

func fwPreviewOperation(kind string) (string, int) {
	switch kind {
	case fw.Create:
		return "新增", trafficToneInfo
	case fw.Delete:
		return "删除", trafficToneDanger
	case fw.Enable:
		return "启用", trafficToneOK
	case fw.Disable:
		return "停用", trafficToneWarn
	case fw.Settings:
		return "设置", trafficToneInfo
	case fw.Labels:
		return "标签", trafficToneInfo
	}
	return "修改", trafficToneInfo
}

func (a *App) fwPreviewRow(c *ui.Context, sess *fwChangeSession, st fw.Step, it *fw.ChangePlanItem) {
	ads := sess.frozenPolicy.Adapters
	op, tone := fwPreviewOperation(st.Kind)
	fields := fwPreviewFields(st, ads)
	title, scope := "", ""
	r := st.After
	if r == nil {
		r = st.Before
	}
	if r != nil {
		title = r.Name
		scope = fwRuleProtoLabel(r.Protocol) + " " + fwRuleAnyText(r.LocalPort, "全部端口") + "    " + fwRuleIfaceSummary(*r, ads)
		if r.Direction == fw.Outbound {
			scope = fwRuleProtoLabel(r.Protocol) + " 远端 " + fwRuleAnyText(r.RemotePort, "全部端口") + "    " + fwRuleIfaceSummary(*r, ads)
		}
		if len(sess.req.Origin) > 0 && st.Kind == fw.Create && r.Direction == fw.Inbound &&
			r.Program == sess.req.Origin[0].Process.Path && r.Protocol == sess.req.Origin[0].Protocol && r.LocalPort == itoaUI(int(sess.req.Origin[0].LocalPort)) {
			title = strings.TrimPrefix(fwRuleIfaceSummary(*r, ads), "VMware Network Adapter ")
			scope = fwRuleAnyText(r.LocalAddr, "全部本地地址")
			if ipFamily := trafficIPFamilyOf(r.LocalAddr); ipFamily != "" {
				scope = ipFamily + "    " + scope
			}
		}
	} else if st.ProfileAfter != nil {
		title = fwRuleProfileShort(st.ProfileAfter.Name) + "网络"
	}
	if title == "" && it != nil {
		title = it.Object
	}
	before, after := "原条件", "新条件"
	afterTone := trafficToneInfo
	sub := ""
	if len(fields) > 0 {
		before, after = fields[0].before, fields[0].after
		if fields[0].name != "规则" {
			scope = fields[0].name
			if len(fields) > 1 {
				scope += " 等 " + itoaUI(len(fields)) + " 项"
			}
		}
	}
	if st.Kind == fw.Create && r != nil {
		if r.Action == fw.Block {
			afterTone = trafficToneDanger
		} else if r.Action == fw.Allow {
			afterTone = trafficToneOK
		}
		if !r.Enabled {
			afterTone = trafficToneMuted
		}
		sub = fwRuleAnyText(r.RemoteAddr, boolOnOff(r.Direction == fw.Outbound, "所有目标", "所有来源"))
		if r.Action == fw.Block && strings.HasPrefix(st.Group, "traffic-") && r.RemoteAddr != fw.Any {
			sub = "其他来源"
		}
	} else if st.Kind == fw.Delete {
		afterTone = trafficToneDanger
	}
	ui.Row(c.Key(st.ID)).Padding(7, 12).MinHeight(50).Gap(8).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(colBorderSoft).Children(func() {
		ui.Box(c).Width(56).Shrink(0).Center().Children(func() { trafficPill(c, op, tone) })
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			nsTooltip(c, ui.Text(c, title).FontSize(bodySize-1).FontWeight(weightMedium).TextColor(colText).SingleLine().Ellipsis("…"), title)
			if scope != "" {
				nsTooltip(c, ui.Text(c, scope).FontSize(hintSize).FontFeatures("tnum").TextColor(colTextMuted).SingleLine().Ellipsis("…"), scope)
			}
		})
		nsTooltip(c, fwText(c, nonEmptyUIString(before, "未设置"), 112, false).Shrink(0), before)
		nsIcon(c, "arrow", 16, colTextMuted)
		ui.Column(c).Width(126).Shrink(0).AlignItems(ui.Center).Gap(2).Children(func() {
			nsTooltip(c, fwText(c, nonEmptyUIString(after, "未设置"), 126, true).TextColor(trafficToneFG(afterTone)), after)
			if sub != "" {
				nsTooltip(c, fwData(c, sub, 126, false), sub)
			}
		})
		fwAction(c, "详情", 44, colAccent, func() { a.fwPreviewDetail(st, it, fields, ads) }).Label("查看变更 " + st.ID)
	})
}

func (a *App) fwPreviewDetail(st fw.Step, it *fw.ChangePlanItem, fields []fwPreviewField, ads []fw.Adapter) {
	var technical bool
	op, _ := fwPreviewOperation(st.Kind)
	a.fwPush(fwDialog{Title: "变更详情", Width: 680, Drawer: true, Cancel: "关闭", Body: func(c *ui.Context) {
		r := st.After
		if r == nil {
			r = st.Before
		}
		if r != nil {
			fwSectionTitle(c, r.Name)
		} else if st.ProfileAfter != nil {
			fwSectionTitle(c, fwRuleProfileShort(st.ProfileAfter.Name)+"网络")
		}
		fwPanel(c, func() {
			for _, f := range fields {
				if f.name == "标签" {
					continue
				}
				trafficKV(c, f.name, nonEmptyUIString(f.before, "未设置")+"  →  "+nonEmptyUIString(f.after, "未设置"))
			}
			if st.ChangeTags || st.Kind == fw.Labels {
				ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
					fwCaption(c, "标签")
					fwChangeDrawTags(c, st.TagsBefore)
					nsIcon(c, "arrow", 16, colTextMuted)
					fwChangeDrawTags(c, st.TagsAfter)
				})
			}
			if len(fields) == 0 && it != nil {
				trafficKV(c, "变更前", it.Current)
				trafficKV(c, "变更后", it.Target)
			}
		})
		if r != nil && st.Kind != fw.Labels {
			fwPanel(c, func() {
				trafficKV(c, "程序", fwRuleAnyText(r.Program, "全部程序"))
				trafficKV(c, "方向与协议", fwRuleDirLabel(r.Direction)+"    "+fwRuleProtoLabel(r.Protocol))
				trafficKV(c, "端口", fwRulePortsSummary(*r))
				trafficKV(c, "本地地址", fwRuleAnyText(r.LocalAddr, "全部本地地址"))
				trafficKV(c, "远端地址", fwRuleAnyText(r.RemoteAddr, "全部远端地址"))
				trafficKV(c, "适用网卡", fwPreviewInterfaces(*r, ads))
				trafficKV(c, "适用网络", fwRuleProfilesText(r.Profiles))
			})
		}
		if st.Reason != "" {
			fwCaption(c, st.Reason)
		}
		fwMoreButton(c, "执行依据与原始条件", &technical)
		if technical {
			fwPanel(c, func() {
				trafficKV(c, "操作", op+"（"+st.ID+"）")
				if st.Group != "" {
					trafficKV(c, "依赖组", st.Group)
				}
				if it != nil {
					trafficKV(c, "对象", it.Object)
					trafficKV(c, "来源", it.Origin)
					trafficKV(c, "影响与预期", it.Impact)
				}
				if st.Before != nil {
					trafficKV(c, "变更前", fw.ChangeRuleDetail(*st.Before))
				}
				if st.After != nil {
					trafficKV(c, "变更后", fw.ChangeRuleDetail(*st.After))
				}
			})
		}
	}})
}
