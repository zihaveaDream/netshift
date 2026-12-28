package ui

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

type fwProfileWork struct {
	orig        fw.Profile
	enabledSel  string
	inboundSel  string
	outboundSel string
	open        bool
}

type fwProfileEditState struct {
	items     []*fwProfileWork
	policyVer string
	tagVer    string
	adapters  []fw.Adapter
}

var fwProfEnabledOpts = []string{"保持原值", "开启防护", "关闭防护"}
var fwProfActionOpts = []string{"保持原值", "允许", "阻止"}

func (w *fwProfileWork) target() fw.Profile {
	t := fw.CloneProfile(w.orig)
	switch w.enabledSel {
	case "开启防护":
		t.Enabled = true
	case "关闭防护":
		t.Enabled = false
	}
	switch w.inboundSel {
	case "允许":
		t.DefaultInbound = fw.Allow
	case "阻止":
		t.DefaultInbound = fw.Block
	}
	switch w.outboundSel {
	case "允许":
		t.DefaultOutbound = fw.Allow
	case "阻止":
		t.DefaultOutbound = fw.Block
	}
	return t
}

func (w *fwProfileWork) changed() bool {
	if !w.orig.Writable {
		return false
	}
	t := w.target()
	return t.Enabled != w.orig.Enabled || t.DefaultInbound != w.orig.DefaultInbound || t.DefaultOutbound != w.orig.DefaultOutbound || t.BlockAll != w.orig.BlockAll
}

func (st *fwProfileEditState) dirty() bool {
	for _, w := range st.items {
		if w.changed() {
			return true
		}
	}
	return false
}

func (st *fwProfileEditState) problem(a *App) string {
	if a.fw.writing {
		return "正在应用其他变更。"
	}
	if issue := a.fw.draftReadProblem(); issue != "" {
		return issue
	}
	if st.policyVer != a.fw.policy.Version || st.tagVer != a.fw.tags.Version {
		return "策略或标签已更新，请重新打开防护设置。"
	}
	return ""
}

func (a *App) fwOpenProfiles() {
	s := &a.fw
	byName := map[string]fw.Profile{}
	for _, p := range s.policy.Profiles {
		byName[p.Name] = p
	}
	st := &fwProfileEditState{
		policyVer: s.policy.Version,
		tagVer:    s.tags.Version,
		adapters:  slices.Clone(s.policy.Adapters),
	}
	for _, name := range []string{fw.Domain, fw.Private, fw.Public} {
		if p, ok := byName[name]; ok {
			orig := fw.CloneProfile(p)
			st.items = append(st.items, &fwProfileWork{
				orig:        orig,
				enabledSel:  "保持原值",
				inboundSel:  "保持原值",
				outboundSel: "保持原值",
			})
		}
	}
	s.rules.profiles = st
	var d *fwDialog
	d = a.fwPush(fwDialog{
		Title: "防护状态与配置文件", Width: 704, Drawer: true,
		Cancel: "关闭",
		Dirty:  st.dirty,
		Locked: func() bool { return s.writing },
		Body: func(c *ui.Context) {
			d.Error = st.problem(a)
			a.fwProfilesBody(c, st)
		},
		Actions: func(c *ui.Context) {
			if len(st.items) == 0 {
				button(c, "重新读取", fwButtonWidth("重新读取"), func() { a.fwPop(); a.fwRefresh() }).Disabled(s.reading || s.writing)
				return
			}
			steps := st.buildSteps()
			risk := st.hasHighRisk(steps)
			label := "预览变更"
			if risk {
				label = "确认高风险影响"
			}
			primaryButton(c, label, fwButtonWidth("确认高风险影响"), func() {
				if st.problem(a) != "" {
					return
				}
				if risk {
					a.fwProfilesHighRiskConfirm(st, steps)
				} else {
					st.submitPreview(a)
				}
			}).Disabled(len(steps) == 0 || d.Error != "")
		},
	})
	d.OnClose = func() {
		if a.fw.rules.profiles == st {
			a.fw.rules.profiles = nil
		}
	}
}

func (a *App) fwProfilesBody(c *ui.Context, st *fwProfileEditState) {
	s := &a.fw
	if len(st.items) == 0 {
		fwPanel(c, func() {
			fwSummary(c, "shield", "尚未读取网络配置", firstNonEmptyUI(s.policyErr, "读取完成后，重新打开即可查看各网络的防护状态。"), trafficToneMuted)
		})
		return
	}
	var active []string
	writable := false
	for _, w := range st.items {
		if w.orig.Active {
			active = append(active, fwRuleProfileShort(w.orig.Name)+"网络")
		}
		writable = writable || w.orig.Writable
	}
	network := "当前没有活动网络"
	if len(active) > 0 {
		network = "正在使用：" + strings.Join(active, "、")
	}
	shield, tone := a.fwShield(), trafficToneOK
	switch shield {
	case "部分开启":
		shield, tone = "盾牌汇总：部分开启", trafficToneWarn
	case "防护已关闭":
		tone = trafficToneDanger
	case "状态不完整":
		tone = trafficToneWarn
		network = "部分设置读取失败，请检查来源"
	}
	locked := st.problem(a) != ""
	setAll := func(mode string) {
		for _, w := range st.items {
			if w.orig.Writable {
				w.enabledSel = mode
				if mode == "保持原值" {
					w.inboundSel, w.outboundSel = mode, mode
				}
			}
		}
	}
	ui.Row(c).Gap(12).Wrap().AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).MinWidth(220).Children(func() { fwSummary(c, "shield", shield, network, tone) })
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			bw := fwButtonWidth("全部开启", "全部关闭", "重置")
			button(c, "全部开启", bw, func() { setAll("开启防护") }).Disabled(!writable || locked)
			dangerButton(c, "全部关闭", bw, func() { setAll("关闭防护") }).Disabled(!writable || locked)
			nsTooltip(c, nsAction(c, "rotate", "重置", func() { setAll("保持原值") }).Width(bw).Shrink(0).Disabled(s.writing), "撤回本页所有未提交的选择")
		})
	})
	for _, w := range st.items {
		p := w.orig
		name := fwRuleProfileShort(p.Name) + "网络"
		icon := "building"
		if p.Name == fw.Public {
			icon = "globe"
		} else if p.Name == fw.Private {
			icon = "wifi"
		}
		fwPanel(c, func() {
			ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
				nsIcon(c, icon, 20, colLabel)
				ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
						ui.Text(c, name).FontSize(bodySize).FontWeight(weightHeading).TextColor(colText)
						if p.Active {
							ui.Text(c, "使用中").FontSize(hintSize).TextColor(colAccent)
						}
					})
					fwCaption(c, a.fwProfileAdapterSummary(p, st.adapters))
				})
				if len(p.Missing) > 0 {
					trafficPill(c, "读取不全", trafficToneWarn)
				} else if p.Enabled {
					trafficPill(c, "已开启", trafficToneOK)
				} else {
					trafficPill(c, "已关闭", trafficToneWarn)
				}
				defaults := "入站 " + firstNonEmptyUI(fwRuleActionLabel(p.DefaultInbound), "—") + "    出站 " + firstNonEmptyUI(fwRuleActionLabel(p.DefaultOutbound), "—")
				nsTooltip(c, ui.Text(c, defaults).FontSize(bodySize-1).TextColor(colLabel).Wrap(), "没有规则匹配时的默认动作")
				label := "调整"
				if !p.Writable {
					label = "查看"
				}
				if w.open {
					label = "收起"
				}
				fwAction(c, label, 50, colAccent, func() { w.open = !w.open }).Label(name + label)
			})
			if !p.Writable {
				ui.Text(c, "只读，编辑受限："+p.Source+"  "+p.ReadOnlyReason).FontSize(hintSize).TextColor(colWarn).Wrap()
			}
			if w.open {
				if p.Writable {
					ui.Row(c).Wrap().Gap(16).Children(func() {
						field := func(label string, value *string, opts []string) {
							ui.Column(c).Gap(5).Children(func() {
								fwCaption(c, label)
								ui.Select(c, value, opts).Width(148).Height(rowH).FontSize(bodySize).Label(name + label).Disabled(locked)
							})
						}
						field("防火墙", &w.enabledSel, fwProfEnabledOpts)
						field("默认入站", &w.inboundSel, fwProfActionOpts)
						field("默认出站", &w.outboundSel, fwProfActionOpts)
					})
					fwCaption(c, "默认动作只用于没有规则匹配的连接。来源："+p.Source)
				}
				blockAll := boolOnOff(p.BlockAll, "是", "否")
				if containsStr(p.Missing, "BlockAll") {
					blockAll = "未读取"
				}
				fwCaption(c, "本地规则合并："+boolOnOff(p.MergeLocal, "开启", "关闭")+"    阻止全部入站例外："+blockAll)
				if len(p.Missing) > 0 {
					fwCaption(c, "缺失字段："+strings.Join(p.Missing, "、"))
				}
			}
			if w.changed() {
				for _, change := range fwProfileDifferences(p, w.target()) {
					ui.Text(c, change).FontSize(bodySize).TextColor(colAccent).Wrap()
				}
			}
		})
	}
	if !a.launchIsElevated() {
		ui.Row(c).Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
			fwCaption(c, "可先预览，应用更改需要管理员权限。")
			nsAction(c, "", "请求管理员模式", a.fwElevate).Disabled(s.writing)
		})
	}
}

func (st *fwProfileEditState) buildSteps() []fw.Step {
	var steps []fw.Step
	for _, w := range st.items {
		if !w.changed() {
			continue
		}
		b := fw.CloneProfile(w.orig)
		t := w.target()
		steps = append(steps, fw.Step{
			ID:            "profile-" + b.Name,
			Group:         "profile-settings",
			Kind:          fw.Settings,
			ProfileBefore: &b,
			ProfileAfter:  &t,
			Reason:        "用户在配置文件详情明确选择调整",
		})
	}
	return steps
}

func (st *fwProfileEditState) hasHighRisk(steps []fw.Step) bool {
	for _, s := range steps {
		b, a := s.ProfileBefore, s.ProfileAfter
		if b == nil || a == nil {
			continue
		}
		if b.Enabled && !a.Enabled || a.DefaultInbound == fw.Allow && b.DefaultInbound != fw.Allow || a.DefaultOutbound == fw.Block && b.DefaultOutbound != fw.Block {
			return true
		}
	}
	return false
}

func (st *fwProfileEditState) submitPreview(a *App) {
	if problem := st.problem(a); problem != "" {
		a.fwNotice(problem)
		return
	}
	steps := st.buildSteps()
	if len(steps) == 0 {
		return
	}
	warns := []string{"配置文件调整仅影响本次列明项；未选与受管配置文件保持原值。"}
	for _, step := range steps {
		if !step.ProfileBefore.MergeLocal {
			warns = append(warns, fwRuleProfileShort(step.ProfileBefore.Name)+"网络已关闭本地规则合并，规则生效可能受限。")
		}
	}
	a.fwPreview(fw.Request{
		Title:         "防火墙配置文件与默认策略",
		Kind:          fw.Settings,
		PolicyVersion: st.policyVer,
		TagVersion:    st.tagVer,
		Steps:         steps,
		Warnings:      warns,
	})
}

func fwProfileDifferences(before, after fw.Profile) []string {
	var lines []string
	if before.Enabled != after.Enabled {
		lines = append(lines, "防火墙："+boolOnOff(before.Enabled, "开启", "关闭")+" → "+boolOnOff(after.Enabled, "开启", "关闭"))
	}
	if before.DefaultInbound != after.DefaultInbound {
		lines = append(lines, "默认入站："+firstNonEmptyUI(fwRuleActionLabel(before.DefaultInbound), "未读取")+" → "+fwRuleActionLabel(after.DefaultInbound))
	}
	if before.DefaultOutbound != after.DefaultOutbound {
		lines = append(lines, "默认出站："+firstNonEmptyUI(fwRuleActionLabel(before.DefaultOutbound), "未读取")+" → "+fwRuleActionLabel(after.DefaultOutbound))
	}
	return lines
}

type fwProfileAdapter struct{ name, guid string }

// 配置文件与网卡读数都可能提供关联。按 GUID 去重，相同名称不合并，未匹配的标识单独保留。
func fwProfileAdapters(p fw.Profile, adapters []fw.Adapter) []fwProfileAdapter {
	var out []fwProfileAdapter
	seen := map[string]bool{}
	for _, ad := range adapters {
		g := trafficNormGUID(ad.GUID)
		match := containsStr(p.Interfaces, fw.Any) || g != "" && trafficContainsNormGUID(p.Interfaces, g) || containsStr(ad.Profiles, p.Name)
		if !match || g != "" && seen[g] {
			continue
		}
		seen[g] = true
		out = append(out, fwProfileAdapter{fwAdapterDisplayName(ad, adapters), ad.GUID})
	}
	for _, guid := range p.Interfaces {
		g := trafficNormGUID(guid)
		if g != "" && g != fw.Any && !seen[g] {
			seen[g] = true
			out = append(out, fwProfileAdapter{fmt.Sprintf("未识别网卡 %d", len(out)+1), guid})
		}
	}
	return out
}

func (a *App) fwProfileAdapterSummary(p fw.Profile, adapters []fw.Adapter) string {
	var names []string
	for _, ad := range fwProfileAdapters(p, adapters) {
		names = append(names, ad.name)
	}
	if len(names) == 0 {
		if containsStr(p.Interfaces, fw.Any) {
			return "全部网卡（当前无适配器明细）"
		}
		return "暂无关联的网卡"
	}
	return strings.Join(names, "、")
}

func (a *App) fwProfilesHighRiskConfirm(st *fwProfileEditState, steps []fw.Step) {
	var risks []string
	seen := map[string]bool{}
	addRisk := func(text string) {
		if !seen[text] {
			seen[text] = true
			risks = append(risks, text)
		}
	}
	for _, step := range steps {
		b, t := step.ProfileBefore, step.ProfileAfter
		if b == nil || t == nil {
			continue
		}
		if b.Enabled && !t.Enabled {
			addRisk("关闭防护会使对应网络的防火墙规则筛选失效。")
		}
		if b.DefaultInbound != t.DefaultInbound && t.DefaultInbound == fw.Allow {
			addRisk("默认允许入站会放行未命中规则的入站连接，增加服务暴露风险。")
		}
		if b.DefaultOutbound != t.DefaultOutbound && t.DefaultOutbound == fw.Block {
			addRisk("默认阻止出站可能中断更新、身份验证和业务连接。")
		}
	}
	addRisk("远程管理连接可能中断或无法重连。")
	var showIDs bool
	var dlg *fwDialog
	dlg = a.fwPush(fwDialog{
		Title: "确认高风险影响", Width: 704, Cancel: "返回修改",
		Body: func(c *ui.Context) {
			dlg.Error = st.problem(a)
			if !reflect.DeepEqual(steps, st.buildSteps()) {
				dlg.Error = "待调整的设置已变化，请返回修改后重新确认。"
			}
			fwChangeBanner(c, strings.Join(risks, "\n"), colWarnBg, colWarnBorder, colWarn)
			for _, step := range steps {
				if step.ProfileBefore == nil || step.ProfileAfter == nil {
					continue
				}
				before, after := *step.ProfileBefore, *step.ProfileAfter
				fwPanel(c, func() {
					fwSectionTitle(c, fwRuleProfileShort(before.Name)+"网络")
					for _, change := range fwProfileDifferences(before, after) {
						ui.Text(c, change).FontSize(bodySize).TextColor(colText).Wrap()
					}
					fwFormLine(c, "可能受影响网卡", a.fwProfileAdapterSummary(before, st.adapters))
				})
			}
			fwMoreButton(c, "网卡标识", &showIDs)
			if showIDs {
				fwPanel(c, func() {
					for _, step := range steps {
						if p := step.ProfileBefore; p != nil {
							for _, ad := range fwProfileAdapters(*p, st.adapters) {
								fwFormLine(c, fwRuleProfileShort(p.Name)+"网络", ad.name+"\n"+firstNonEmptyUI(ad.guid, "标识未读取"))
							}
						}
					}
				})
			}
		},
		Actions: func(c *ui.Context) {
			dangerButton(c, "确认风险并预览", fwButtonWidth("确认风险并预览"), func() {
				if st.problem(a) == "" && reflect.DeepEqual(steps, st.buildSteps()) {
					a.fwPop()
					st.submitPreview(a)
				}
			}).Disabled(dlg.Error != "")
		},
	})
}

func boolOnOff(b bool, yes, no string) string {
	if b {
		return yes
	}
	return no
}
