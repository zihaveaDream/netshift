package ui

import (
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

// 详情始终展示打开时的副本。只核对原实例，避免其他规则的变化误关当前对象。
func (a *App) fwRuleDetailProblem(frozen fw.Rule) string {
	if a.fw.policyErr != "" {
		return "策略读取失败，已保留上次详情。请重新读取后再操作。"
	}
	for i := range a.fw.policy.Rules {
		live := &a.fw.policy.Rules[i]
		if live.ID != frozen.ID || live.Instance != frozen.Instance {
			continue
		}
		if live.Version != frozen.Version || !reflect.DeepEqual(fw.CloneRule(*live), frozen) {
			return "该规则已变更，当前显示原详情。请重新打开规则。"
		}
		if a.fw.policy.Version == "" || !fwRuleSelectable(frozen) {
			return "规则身份尚未核实，当前只可查看。"
		}
		return ""
	}
	return "该规则已移除，当前显示原详情。"
}

func fwRuleCondition(r fw.Rule, value, anyLabel string, fields ...string) string {
	for _, key := range fields {
		if containsStr(r.Missing, key) {
			return "未读取"
		}
	}
	return fwRuleAnyText(value, anyLabel)
}

// fwOpenRuleDetail 冻结当前实例，先显示匹配条件，按需展开原生信息。
func (a *App) fwOpenRuleDetail(ruleKey string) {
	var found *fw.Rule
	for _, r := range a.fw.policy.Rules {
		if r.Key() == ruleKey {
			cp := fw.CloneRule(r)
			found = &cp
			break
		}
	}
	if found == nil {
		a.fwNotice("该规则已不在当前读数中，请刷新后重试")
		return
	}
	r := *found
	s := &a.fw
	adapters := slices.Clone(s.policy.Adapters)

	sameName := 0
	for _, other := range s.policy.Rules {
		if other.Name == r.Name {
			sameName++
		}
	}
	tags := append([]fw.Tag(nil), s.tags.ByInstance[r.Key()]...)
	// 标签副本排序，保证展示稳定。
	sort.SliceStable(tags, func(i, j int) bool { return tags[i].Name < tags[j].Name })

	svcText := ""
	if r.Service != fw.Any && r.Service != "" {
		svcText = fw.ServiceSummary(r.Service)
	}

	// 判定依据在打开详情时计算一次，避免每帧重复分析整套策略。
	judgmentLines := a.fwRuleJudgmentLines(r, s.policy)
	profileStateText := a.fwProfileApplicabilityText(r.Profiles, s.policy)
	extraLines := rulesSortedExtraLines(r.Extra)

	program := fwRuleCondition(r, r.Program, "全部程序", "Filter:application", "ApplicationName")
	var technical, blocked, showPath bool
	var dlg *fwDialog
	dlg = a.fwPush(fwDialog{
		Title: "规则详情", Width: 680, Cancel: "关闭", Drawer: true,
		Body: func(c *ui.Context) {
			dlg.Error = a.fwRuleDetailProblem(r)
			blocked = s.writing || dlg.Error != ""
			tone := trafficStatusTone(fwRuleActionLabel(r.Action))
			if !r.Enabled {
				tone = trafficToneMuted
			}
			state := boolOnOff(r.Enabled, "已启用", "已停用")
			if containsStr(r.Missing, "Enabled") {
				state, tone = "启用状态未读取", trafficToneWarn
			}
			fwSummary(c, "shield", r.Name, strings.Join([]string{
				state, firstNonEmptyUI(fwRuleDirLabel(r.Direction), "方向未读取"), firstNonEmptyUI(fwRuleActionLabel(r.Action), "动作未读取"), r.Origin,
			}, "    "), tone)
			if sameName > 1 {
				fwFormLine(c, fmt.Sprintf("同名规则 %d 条", sameName), fwRuleDash(r.ID.Name))
			}
			if r.ReadOnlyReason != "" {
				ui.Text(c, "系统写入限制："+r.ReadOnlyReason).FontSize(hintSize).TextColor(colWarn).Wrap()
			}
			if len(r.Missing) > 0 {
				note(c, "未读取的条件："+strings.Join(r.Missing, "、"))
			}
			fwPanel(c, func() {
				if len([]rune(program)) > 36 {
					trafficKV(c, "程序", filepath.Base(program))
					fwMoreButton(c, "完整程序路径", &showPath)
					if showPath {
						trafficKV(c, "程序路径", program)
					}
				} else {
					trafficKV(c, "程序路径", program)
				}
				if service := fwRuleCondition(r, r.Service, "全部服务", "Filter:service", "ServiceName"); service != "全部服务" {
					if svcText != "" && service == r.Service {
						service += "（" + svcText + "）"
					}
					trafficKV(c, "服务", service)
				}
				if r.Extra["Package"] != "" {
					trafficKV(c, "应用包", r.Extra["Package"])
				}
				proto := fwRuleProtocolText(r)
				if r.ICMP != "" && r.ICMP != fw.Any {
					proto += "（" + r.ICMP + "）"
				}
				trafficKV(c, "协议与端口", strings.TrimSpace(proto+"  "+fwRulePortsSummary(r)))
				trafficKV(c, "本地地址", fwRuleCondition(r, r.LocalAddr, "任意", "Filter:address", "LocalAddresses"))
				trafficKV(c, "远端地址", fwRuleCondition(r, r.RemoteAddr, "任意", "Filter:address", "RemoteAddresses"))
				trafficKV(c, "适用网络", fwRuleIfaceSummary(r, adapters)+"（"+fwRuleProfileCondition(r)+"）")
				if containsStr(r.Missing, "Filter:interfaceType") {
					trafficKV(c, "网卡类型", "未读取")
				} else if r.InterfaceType != fw.Any {
					trafficKV(c, "网卡类型", fwRuleIfaceTypeLabel(r.InterfaceType))
				}
				if len(tags) > 0 {
					ui.Row(c).Gap(5).Wrap().Children(func() {
						for _, tg := range tags {
							styledChip(c, tg.Name, fwRuleTagColor(tg.Color), blocked, func() { a.fwOpenTags([]fw.Rule{fw.CloneRule(r)}) })
						}
					})
				}
			})
			ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				bw := fwButtonWidth("编辑标签", "另存为新草稿", "停用规则", "删除规则")
				button(c, "编辑标签", bw, func() { a.fwOpenTags([]fw.Rule{fw.CloneRule(r)}) }).Label("编辑标签").Shrink(0).Disabled(blocked)
				copyButton := button(c, "另存为新草稿", bw, func() { a.fwPop(); a.fwOpenCopyRuleDraft(r) }).Label("另存为新草稿").Shrink(0).Disabled(blocked || !draftWritableClean(r))
				if !draftWritableClean(r) {
					nsTooltip(c, copyButton, "匹配条件尚未完整读取，请重新读取后另存。")
				}
				if can, _ := fw.RulesCanToggleDelete(r); can {
					label := boolOnOff(r.Enabled, "停用规则", "启用规则")
					button(c, label, bw, func() { a.fwPop(); a.fwRequestToggleRule(r, !r.Enabled) }).Label(label).Shrink(0).Disabled(blocked)
					dangerButton(c, "删除规则", bw, func() { a.fwPop(); a.fwRequestDeleteRule(r) }).Label("删除规则").Shrink(0).Disabled(blocked)
				} else {
					fwCaption(c, "系统字段写操作受限，已保留标签入口")
				}
			})
			fwMoreButton(c, "原始条件与判定依据", &technical)
			if !technical {
				return
			}
			fwPanel(c, func() {
				if sameName < 2 {
					fwFormLine(c, "规则标识", fwRuleDash(r.ID.Name))
				}
				fwFormLine(c, "实例", fwRuleDash(r.Instance))
				fwFormLine(c, "版本", fwRuleDash(r.Version))
				fwFormLine(c, "本机标识", fwRuleDash(r.ID.Device))
				fwFormLine(c, "策略存储区", fwRuleDash(r.ID.Store)+"，"+boolOnOff(r.Persistent, "本地持久规则", "非持久规则"))
				fwFormLine(c, "活动策略集", boolOnOff(r.Active, "已匹配", "未匹配或尚未核对"))
				fwFormLine(c, "配置文件现状", profileStateText)
				if r.Group != "" {
					fwFormLine(c, "规则分组", r.Group)
				}
				if r.Description != "" {
					fwFormLine(c, "说明", r.Description)
				}
				fwFormLine(c, "地址族", fw.RulesFamilyOf(r))
				fwFormLine(c, "网卡", a.fwRuleInterfacesDetailText(r, adapters))
				for _, ln := range extraLines {
					fwCaption(c, ln)
				}
				for _, line := range judgmentLines {
					fwCaption(c, line)
				}
			})
		},
		Actions: func(c *ui.Context) {
			bw := fwButtonWidth("关联端口", "编辑规则")
			button(c, "关联端口", bw, func() { a.fwPop(); a.fwRelatedPorts(r) }).Disabled(blocked)
			primaryButton(c, "编辑规则", bw, func() { a.fwPop(); a.fwOpenEditorForRule(r) }).Disabled(!r.Writable || blocked)
		},
	})
}

func (a *App) fwOpenCopyRuleDraft(src fw.Rule) {
	if !draftWritableClean(src) {
		a.fwNotice("匹配条件尚未完整读取，请重新读取后另存。")
		return
	}
	draft := fw.CloneRule(src)
	draft.Name = strings.TrimSpace(src.Name) + "（副本）"
	draft.ID = fw.RuleID{
		Device: a.fw.policy.Device,
		Source: fw.OriginNetShift,
		Store:  "PersistentStore",
	}
	draft.Instance = ""
	draft.Version = ""
	draft.Origin = fw.OriginNetShift
	draft.Writable = true
	draft.ReadOnlyReason = ""
	draft.Persistent = true
	a.fwOpenEditor(fw.Request{
		Title:    "另存为新规则草稿",
		Kind:     fw.Create,
		Steps:    []fw.Step{{Kind: fw.Create, After: &draft, Reason: "从既有规则另存独立草稿"}},
		Warnings: []string{"将创建新规则，原规则不会被修改。"},
	})
}

func draftWritableClean(r fw.Rule) bool {
	return len(r.Missing) == 0 && r.Extra["MultiPortFilter"] == "" && r.Direction != "" &&
		r.Action != "" && r.Protocol != "" && r.InterfaceType != "" &&
		r.Program != "" && r.Service != "" && r.LocalAddr != "" && r.RemoteAddr != ""
}

func fwRuleDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "（未读到/为空）"
	}
	return s
}

func fwRuleIfaceTypeLabel(t string) string {
	switch t {
	case fw.RuleIfaceWired:
		return "有线网络（Wired）"
	case fw.RuleIfaceWireless:
		return "无线网络（Wireless）"
	case fw.RuleIfaceRemoteAccess:
		return "远程访问网络（RemoteAccess）"
	case fw.Any:
		return "全部类型"
	case "":
		return "未读取"
	}
	return t
}

func (a *App) fwProfileApplicabilityText(profiles []string, p fw.Policy) string {
	all := []string{fw.Domain, fw.Private, fw.Public}
	var out []string
	for _, name := range all {
		want := containsStr(profiles, fw.Any) || containsStr(profiles, name)
		if !want {
			continue
		}
		for _, pr := range p.Profiles {
			if pr.Name != name {
				continue
			}
			st := "未激活"
			if pr.Active {
				st = "当前活动"
			}
			fwSt := "防护关"
			if pr.Enabled {
				fwSt = "防护开"
			}
			mrg := ""
			if !pr.MergeLocal {
				mrg = "，本地合并关闭"
			}
			out = append(out, fmt.Sprintf("%s（%s，%s%s）", fwRuleProfileShort(name), st, fwSt, mrg))
		}
	}
	if len(out) == 0 {
		return "未匹配到已读取的配置文件状态"
	}
	return strings.Join(out, "、")
}

func (a *App) fwRuleInterfacesDetailText(r fw.Rule, adapters []fw.Adapter) string {
	if containsStr(r.Missing, "Filter:interface") {
		return "未读取"
	}
	if len(r.Interfaces) == 1 && r.Interfaces[0] == fw.Any {
		return "全部网卡（Any）"
	}
	if len(r.Interfaces) == 0 {
		return "未读取到网卡 GUID 列表（保留原别名，不做任意扩展）"
	}
	var lines []string
	for _, g := range r.Interfaces {
		matched := false
		for _, ad := range adapters {
			if trafficNormGUID(ad.GUID) == trafficNormGUID(g) {
				up := "离线/未连接"
				if ad.Up {
					up = "已连接"
				}
				lines = append(lines, fmt.Sprintf("%s    %s    索引 %d    %s", fwAdapterDisplayName(ad, adapters), g, ad.Index, up))
				matched = true
				break
			}
		}
		if !matched {
			lines = append(lines, g+"（当前未发现该适配器，原选择保留）")
		}
	}
	return strings.Join(lines, "\n")
}

func (a *App) fwRuleJudgmentLines(r fw.Rule, p fw.Policy) []string {
	out := []string{}
	out = append(out, fmt.Sprintf("基础判定条件：%s、%s、配置文件 %s。", fwRuleDirLabel(r.Direction), fwRuleActionLabel(r.Action), fwRuleProfileCondition(r)))
	if p.Device == "" {
		return out
	}
	// 若当前视图带来源流量，运行 Analyze 展示本规则相关的判定与原因。
	v := a.fwView()
	if v.Source != nil && len(v.Source.Flows) > 0 {
		shown := 0
		for i, f := range v.Source.Flows {
			if i >= 6 || shown >= 3 {
				break
			}
			vd := fw.Analyze(p, f)
			for _, rel := range vd.Related {
				if rel.Rule.Key() == r.Key() {
					out = append(out, fmt.Sprintf("来源流量判定参考：%s — %s（本条角色：%s，%s）", vd.Summary, vd.Reason, rel.Category, rel.Reason))
					shown++
					break
				}
			}
		}
		if shown == 0 {
			out = append(out, "当前来源流量候选中 Analyze 未将本条列为直接相关项（可能为全局条件或非当前配置文件项）。")
		}
	}
	return out
}

func rulesSortedExtraLines(extra map[string]string) []string {
	if len(extra) == 0 {
		return nil
	}
	keys := make([]string, 0, len(extra))
	for k := range extra {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	names := map[string]string{
		"PolicyStoreSource":      "策略存储来源",
		"PolicyStoreSourceType":  "策略存储来源类型",
		"RuleGroupRaw":           "原生分组标识",
		"DisplayGroup":           "显示分组",
		"Owner":                  "所有者 Owner",
		"PolicyAppId":            "策略应用标识 PolicyAppId",
		"PrimaryStatus":          "主要状态码",
		"Status":                 "状态说明",
		"Platforms":              "平台约束",
		"EdgeTraversalPolicy":    "边界遍历策略",
		"LooseSourceMapping":     "松散源映射",
		"LocalOnlyMapping":       "仅本机映射",
		"DynamicTransport":       "动态传输目标",
		"Package":                "应用包",
		"SecurityAuth":           "安全认证要求",
		"SecurityEncryption":     "安全加密要求",
		"SecurityOverrideBlock":  "覆盖阻止规则",
		"SecurityLocalUsers":     "允许本地用户",
		"SecurityRemoteUsers":    "允许远端用户",
		"SecurityRemoteMachines": "允许远端计算机",
		"LocalPortRaw":           "原始本地端口 JSON",
		"RemotePortRaw":          "原始远端端口 JSON",
		"LocalAddressRaw":        "原始本地地址 JSON",
		"RemoteAddressRaw":       "原始远端地址 JSON",
		"InterfaceAliasesRaw":    "原始网卡别名 JSON",
		"UnresolvedInterfaces":   "未解析网卡别名",
		"OriginNote":             "来源提示",
		"ProfilesRaw":            "原始配置文件掩码",
	}
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		label := names[k]
		if label == "" {
			label = k
		}
		v := extra[k]
		if len(v) > 600 {
			v = v[:600] + "…（已截断显示）"
		}
		out = append(out, label+"（"+k+"）："+v)
	}
	return out
}
