package ui

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

func fwHistNumericKV(c *ui.Context, label, value string) {
	ui.Row(c).Gap(10).AlignItems(ui.Start).Children(func() {
		ui.Text(c, label).Width(108).Shrink(0).FontSize(hintSize).TextColor(colLabel).FontWeight(weightMedium).Wrap()
		ui.Text(c, value).Grow(1).MinWidth(0).Font(monoFont).FontFeatures("tnum").FontSize(bodySize).TextColor(colText).Wrap()
	})
}

func fwHistMissing(c *ui.Context, s fw.Snapshot) {
	if !s.Complete || len(s.Missing) > 0 {
		msg := "范围不完整"
		if len(s.Missing) > 0 {
			msg += "，缺失来源：" + strings.Join(s.Missing, "、")
		}
		ui.Text(c, msg).FontSize(bodySize).TextColor(colWarn).Wrap()
	}
}

func fwHistProfiles(c *ui.Context, profiles []fw.Profile) {
	for _, p := range profiles {
		label := fwRuleProfileShort(p.Name) + "网络"
		value := fmt.Sprintf("防护%s，默认入站%s，默认出站%s", onOff(p.Enabled), actionLabelUI(p.DefaultInbound), actionLabelUI(p.DefaultOutbound))
		if p.BlockAll {
			value += "，" + portAllBlocked
		}
		if len(p.Missing) > 0 {
			value += "（部分设置未读取）"
		}
		trafficKV(c, label, value)
	}
}

// 同名单独保留步骤序号；技术编号仅用于把执行结果与对应步骤关联。
func fwHistStepTitle(st fw.Step) string {
	switch {
	case st.ProfileAfter != nil:
		return fwRuleProfileShort(st.ProfileAfter.Name) + "网络"
	case st.ProfileBefore != nil:
		return fwRuleProfileShort(st.ProfileBefore.Name) + "网络"
	case st.After != nil:
		return nonEmptyFWHist(st.After.Name, "未命名规则")
	case st.Before != nil:
		return nonEmptyFWHist(st.Before.Name, "未命名规则")
	case st.Kind == fw.Labels:
		return "标签颜色"
	}
	return "未记录对象"
}

func fwHistStepCaption(i int, st fw.Step) string {
	action, _ := fwPreviewOperation(st.Kind)
	return fmt.Sprintf("%d. %s：%s", i+1, action, fwHistStepTitle(st))
}

func fwHistRuleScope(r fw.Rule) string {
	return strings.Join([]string{fwRuleDirLabel(r.Direction), fwRuleProtoLabel(r.Protocol), fwRulePortsSummary(r), fwRuleProfilesText(r.Profiles)}, "    ")
}

func fwHistTagsDiff(c *ui.Context, before, after []fw.Tag) {
	ui.Row(c).AlignItems(ui.Center).Wrap().Gap(8).Children(func() {
		fwChangeDrawTags(c, before)
		nsIcon(c, "arrow", 16, colTextMuted)
		fwChangeDrawTags(c, after)
	})
}

// 用于备份前后值和恢复计划中的实际步骤。规则变化与标签关联分开说明。
func fwHistStepDiff(c *ui.Context, st fw.Step, adapters []fw.Adapter, technical bool) {
	if st.Kind != fw.Labels {
		for _, f := range fwPreviewFields(st, adapters) {
			change := nonEmptyFWHist(f.before, "未设置") + "  →  " + nonEmptyFWHist(f.after, "未设置")
			switch f.name {
			case "标签":
				continue
			case "网卡":
				if st.Before != nil && st.After != nil {
					old := fwHistAdapterNames(strings.Join(st.Before.Interfaces, ", "), adapters)
					next := fwHistAdapterNames(strings.Join(st.After.Interfaces, ", "), adapters)
					trafficKV(c, f.name, old+"  →  "+next)
				}
			case "本地地址", "远端地址", "本地端口", "远端端口":
				fwHistNumericKV(c, f.name, change)
			default:
				trafficKV(c, f.name, change)
			}
		}
		if b, t := st.Before, st.After; b != nil && t != nil {
			if b.Group != t.Group {
				trafficKV(c, "分组", nonEmptyFWHist(b.Group, "无")+"  →  "+nonEmptyFWHist(t.Group, "无"))
			}
			if b.Origin != t.Origin {
				trafficKV(c, "规则来源", nonEmptyFWHist(b.Origin, "未知")+"  →  "+nonEmptyFWHist(t.Origin, "未知"))
			}
			if b.Persistent != t.Persistent {
				trafficKV(c, "持久存储", boolOnOff(b.Persistent, "是", "否")+"  →  "+boolOnOff(t.Persistent, "是", "否"))
			}
			if !maps.Equal(b.Extra, t.Extra) {
				trafficKV(c, "附加条件", fwHistExtraDelta(b.Extra, t.Extra))
				if technical {
					trafficKV(c, "原始条件（前）", fwHistExtraRaw(b.Extra))
					trafficKV(c, "原始条件（后）", fwHistExtraRaw(t.Extra))
				}
			} else if technical && len(b.Extra) > 0 {
				trafficKV(c, "原始附加条件", fwHistExtraRaw(b.Extra))
			}
		} else if b != nil || t != nil {
			ref := t
			if ref == nil {
				ref = b
			}
			fwHistNumericKV(c, "适用范围", fwHistRuleScope(*ref))
			trafficKV(c, "程序", fwHistPlanValue("Program", ref.Program))
			fwHistNumericKV(c, "本地地址", fwHistPlanValue("LocalAddr", ref.LocalAddr))
			fwHistNumericKV(c, "远端地址", fwHistPlanValue("RemoteAddr", ref.RemoteAddr))
			trafficKV(c, "网卡", fwHistAdapterNames(strings.Join(ref.Interfaces, ", "), adapters))
			if ref.Service != fw.Any && ref.Service != "" {
				trafficKV(c, "服务", ref.Service)
			}
			if ref.ICMP != "" {
				trafficKV(c, "ICMP", ref.ICMP)
			}
			if len(ref.Extra) > 0 {
				trafficKV(c, "附加条件", fwHistExtraText(ref.Extra))
				if technical {
					trafficKV(c, "原始附加条件", fwHistExtraRaw(ref.Extra))
				}
			}
		}
	}
	if st.ChangeTags || st.Kind == fw.Labels {
		fwHistTagsDiff(c, st.TagsBefore, st.TagsAfter)
	}
}

// 仅作用于长详情中的单个分组，避免打开大备份时一次绘制全部规则或整个 JSON。
func fwHistDetailPage(c *ui.Context, n int, page *int, size int) (int, int) {
	pages := max(1, (n+size-1)/size)
	*page = max(0, min(*page, pages-1))
	if pages > 1 {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			fwAction(c, "上页", 54, colLabel, func() { *page = max(0, *page-1) }).Disabled(*page == 0)
			fwData(c, fmt.Sprintf("%d / %d", *page+1, pages), 110, false)
			fwAction(c, "下页", 54, colLabel, func() { *page = min(pages-1, *page+1) }).Disabled(*page == pages-1)
		})
	}
	start := *page * size
	return start, min(start+size, n)
}

func (a *App) fwHistDetails(id string) {
	if a.store == nil {
		return
	}
	snap, err := fw.LoadSnapshot(a.store.Dir, id)
	if err != nil {
		a.fwDetails("备份详情不可用", err.Error())
		return
	}
	if listed := a.fw.history.findSnapshot(id); listed != nil && !fwHistSameSnapshot(*listed, snap) {
		a.fwDetails("原备份已变更", "请重新读取备份列表后查看最新记录。")
		return
	}
	a.fwHistShowDetails(snap)
}

func (a *App) fwHistShowDetails(snap fw.Snapshot) {
	source := a.fwHistFreezeSource(snap)
	if source == nil {
		return
	}
	snap = source.snap
	rec, ro, tagged := fwHistRuleStats(snap)
	var rules, profiles, tags []int
	adapters := fwHistAdapters(nil, snap.InterfaceNames)
	byID := make(map[string]int)
	for i, st := range snap.Steps {
		byID[st.ID] = i
		switch {
		case st.Kind == fw.Settings || st.ProfileBefore != nil || st.ProfileAfter != nil:
			profiles = append(profiles, i)
		case st.Kind != fw.Labels:
			rules = append(rules, i)
		}
		if st.Kind == fw.Labels || st.ChangeTags {
			tags = append(tags, i)
		}
	}
	var technical, raw, showRules bool
	var jsonText []rune
	var rulePage, profilePage, tagPage, resultPage, jsonPage int
	var dlg *fwDialog
	dlg = a.fwPush(fwDialog{
		Title: "备份详情", Cancel: "关闭", Drawer: true,
		Body: func(c *ui.Context) {
			dlg.Error = source.problem(a)
			fwSectionTitle(c, "基本信息")
			fwPanel(c, func() {
				trafficKV(c, "备份名称", snap.Name)
				fwHistNumericKV(c, "备份时间", fwHistTimeText(snap.At))
				trafficKV(c, "类型和状态", fwHistKindLabel(snap.Kind)+"，"+fwHistStatusText(snap))
				trafficKV(c, "范围", fmt.Sprintf("可恢复 %d 条，只读参考 %d 条，网络防护设置 %d 项，标签关联 %d 条", rec, ro, len(snap.Profiles), tagged))
				fwHistMissing(c, snap)
			})
			steps := func(title string, indexes []int, page *int, tagSection bool) {
				fwSectionTitle(c, title)
				if len(indexes) == 0 {
					fwCaption(c, "无变更")
					return
				}
				start, end := fwHistDetailPage(c, len(indexes), page, 20)
				for _, i := range indexes[start:end] {
					st := snap.Steps[i]
					fwPanel(c, func() {
						fwSectionTitle(c, fwHistStepCaption(i, st))
						if tagSection {
							before := st.TagsBefore
							if !st.ChangeTags && st.Before == nil && st.After == nil {
								// 目录改色的原色在写前标签目录里。
								before = nil
								for _, next := range st.TagsAfter {
									for _, prior := range snap.Tags.Tags {
										if strings.EqualFold(next.Name, prior.Name) {
											before = append(before, prior)
											break
										}
									}
								}
							}
							fwHistTagsDiff(c, before, st.TagsAfter)
						} else {
							st.ChangeTags = false
							fwHistStepDiff(c, st, adapters, false)
						}
					})
				}
			}
			if snap.Kind == fw.Manual {
				fwSectionTitle(c, "规则变更")
				fwCaption(c, fmt.Sprintf("手动备份保留了 %d 条规则的当前值。", len(snap.Rules)))
				if len(snap.Rules) > 0 {
					fwMoreButton(c, "规则清单", &showRules)
					if showRules {
						start, end := fwHistDetailPage(c, len(snap.Rules), &rulePage, 20)
						for _, r := range snap.Rules[start:end] {
							ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
								tip := r.Name + "\n" + fwHistRuleScope(r) + "\n" + fwRuleAnyText(r.Program, "全部程序") + "\n" + fwChangeTagsText(snap.Tags.ByInstance[r.Key()])
								nsTooltip(c, ui.Text(c, r.Name).Grow(1).MinWidth(0).SingleLine().Ellipsis("…"), tip)
								fwText(c, fwPreviewRuleAction(r), 82, true)
								fwText(c, boolOnOff(r.Writable, "可恢复", "只读参考"), 82, false)
							})
						}
					}
				}
				fwSectionTitle(c, "防护设置变更")
				if len(snap.Profiles) > 0 {
					fwHistProfiles(c, snap.Profiles)
				} else {
					fwCaption(c, "未记录防护设置")
				}
				fwSectionTitle(c, "标签变更")
				ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() { fwChangeDrawTags(c, snap.Tags.Tags) })
			} else {
				steps("规则变更", rules, &rulePage, false)
				steps("防护设置变更", profiles, &profilePage, false)
				steps("标签变更", tags, &tagPage, true)
			}
			fwSectionTitle(c, "执行结果")
			ui.Text(c, nonEmptyFWHist(snap.Status, fwHistStatusText(snap))).FontSize(bodySize).TextColor(fwHistStatusColor(snap)).Wrap()
			start, end := fwHistDetailPage(c, len(snap.Results), &resultPage, 20)
			for _, result := range snap.Results[start:end] {
				title := "未关联步骤"
				i, ok := byID[result.StepID]
				if ok {
					title = fwHistStepCaption(i, snap.Steps[i])
				}
				status := nonEmptyFWHist(result.Status, "未记录结果")
				if ok && snap.Steps[i].ChangeTags {
					status += boolOnOff(result.TagsVerified, "，标签已核实", "，标签未核实")
				}
				ui.Row(c).Gap(12).AlignItems(ui.Start).Children(func() {
					ui.Text(c, title).Grow(1).MinWidth(0).FontSize(bodySize).TextColor(colText).Wrap()
					ui.Text(c, status).FontSize(bodySize).TextColor(colLabel).Wrap()
				})
				if result.Problem != "" {
					ui.Text(c, result.Problem).TextColor(colDanger).Wrap()
				}
			}
			fwMoreButton(c, "技术信息", &technical)
			if !technical {
				return
			}
			fwPanel(c, func() {
				fwHistNumericKV(c, "备份编号", snap.ID)
				if snap.ParentID != "" {
					fwHistNumericKV(c, "来源编号", snap.ParentID)
				}
				if snap.UndoneBy != "" {
					fwHistNumericKV(c, "撤销编号", snap.UndoneBy)
				}
				trafficKV(c, "设备标识", snap.Device)
				fwHistNumericKV(c, "策略版本", snap.PolicyVersion)
				fwHistNumericKV(c, "标签版本", snap.TagVersion)
				fwMoreButton(c, "原始 JSON", &raw)
				if raw {
					if jsonText == nil {
						data, err := json.MarshalIndent(snap, "", "  ")
						if err != nil {
							note(c, "读取备份内容失败："+err.Error())
							return
						}
						jsonText = []rune(string(data))
					}
					lo, hi := fwHistDetailPage(c, len(jsonText), &jsonPage, 3000)
					ui.Text(c, string(jsonText[lo:hi])).Font(monoFont).FontSize(hintSize).Wrap()
				}
			})
		},
		Actions: func(c *ui.Context) {
			bw := fwButtonWidth("实际访问记录", "恢复规则", "撤销变更")
			disabled := dlg.Error != "" || a.fw.writing || a.fw.history.readingPlan
			if a.fw.history.readingPlan {
				ui.Spinner(c).Size(14, 14)
			}
			button(c, "实际访问记录", bw, func() {
				if source.problem(a) == "" {
					a.fwOpenEvidence(snap.ID)
				}
			}).Label("备份关联访问记录").Shrink(0).Disabled(disabled)
			button(c, "恢复规则", bw, func() {
				a.fwHistReadPlan(snap.ID, fw.Restore, source)
			}).Label("恢复规则").Shrink(0).Disabled(disabled || !fwHistCanRestore(snap))
			if fwHistCanUndo(snap) {
				button(c, "撤销变更", bw, func() {
					a.fwHistReadPlan(snap.ID, fw.Undo, source)
				}).Label("撤销变更").Shrink(0).Disabled(disabled)
			}
		},
	})
}
