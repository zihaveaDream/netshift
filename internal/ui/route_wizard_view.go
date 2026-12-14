package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"netshift/internal/netcfg"
	"netshift/internal/routing"
)

// RouteWizardView draws the split-routing wizard. It only collects the
// internet/business adapter roles, destination networks and the explicit
// default-route choice, then hands the plan to the existing B1 route screen
// code (RouteState, computeRoute/Assess, applyRouteWith and undo).
func (a *App) RouteWizardView(c *ui.Context) {
	useTheme(c)
	a.overviewEnsureSettings()
	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).Padding(windowPad).Gap(rowGap).Children(func() {
				a.wizardHeader(c)
				switch a.Wizard.Step {
				case 0:
					a.wizardChooseStep(c)
				case 1:
					a.wizardPlanStep(c)
				default:
					a.wizardResultStep(c)
				}
			})
		})
		a.wizardFooter(c)
		statusBar(c, a.statusText(), a.Version(), a.busyNow() || a.Wizard.Reading)
	})
}

func (a *App) wizardHeader(c *ui.Context) {
	panelHeader(c, "内网分流向导（默认保留现有出口）", 0, func() {
		labels := []string{"1 选择网卡与网段", "2 核对精确计划", "3 执行结果"}
		for i, label := range labels {
			fg, bg, border := colTextMuted, colSurfaceSubtle, colBorderSoft
			if i == a.Wizard.Step {
				fg, bg, border = colInfo, colInfoBg, colInfoBorder
			}
			pill(c, label, fg, bg, border)
		}
	}, func() {
		hint(c, "向导只负责选择与核对；实际写入、逐条回读、失败补偿与撤销全部沿用「内网分流路由」的 B1 精确计划流程，默认保留现有默认出口，只有显式勾选才会删除业务卡上的默认出口。")
		if a.Wizard.Err != "" && a.Wizard.Step != 2 {
			note(c, a.Wizard.Err)
		}
	})
}

func (a *App) wizardAdapterSelectRow(c *ui.Context, label, currentGUID string, pick func(string)) {
	choices := make([]string, 0, len(a.adapters))
	for _, ad := range a.adapters {
		choices = append(choices, overviewAdapterChoice(ad))
	}
	cur := ""
	if ad, ok := wizardAdapterByGUID(a.adapters, currentGUID); ok {
		cur = overviewAdapterChoice(ad)
	}
	if cur == "" && len(choices) > 0 {
		cur = choices[0]
	}
	formRow(c, label, func() {
		if len(choices) == 0 {
			hint(c, "没有可见网卡")
			return
		}
		sel := ui.Select(c, &cur, choices).Width(380).Height(rowH - 2).FontSize(bodySize)
		if sel.Changed() {
			pick(cur)
		}
	})
}

func (a *App) wizardAdapterDetailLine(c *ui.Context, ad netcfg.Adapter, tag string) {
	egress := a.overviewEgress()
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, tag).Width(132).FontSize(hintSize).TextColor(colTextMuted).SingleLine()
		ui.Text(c, fmt.Sprintf("%s · %s · 网关 %s · %s", ad.Name, ad.Status(), emptyDash(strings.Join(ad.Gateways, ", ")), egress.RoleOf(ad))).
			FontSize(hintSize).TextColor(colText).Grow(1)
	})
}

func (a *App) wizardChooseStep(c *ui.Context) {
	inet, inetOK := a.wizardInternetAdapter()
	biz, bizOK := a.wizardBusinessAdapter()
	panelHeader(c, "1 选择互联网卡与业务卡", 0, func() {
		if a.overviewEgress().Read {
			pill(c, "已读取路由表", colSuccess, colSuccessBg, colSuccessBorder)
		} else {
			pill(c, "路由表未读取", colWarn, colWarnBg, colWarnBorder)
		}
	}, func() {
		if len(a.adapters) == 0 {
			hint(c, "没有可见网卡，请先在主界面刷新数据。")
			return
		}
		if len(a.adapters) < 2 {
			hint(c, "当前只有一张可见网卡：可继续为它配置分流，但两卡分流的角色分离需要第二张网卡。")
		}
		a.wizardAdapterSelectRow(c, "互联网卡:", a.Wizard.InternetGUID, a.wizardSetInternetByChoice)
		if inetOK {
			a.wizardAdapterDetailLine(c, inet, "互联网卡状态:")
		}
		a.wizardAdapterSelectRow(c, "业务卡:", a.Wizard.BusinessGUID, a.wizardSetBusinessByChoice)
		if bizOK {
			a.wizardAdapterDetailLine(c, biz, "业务卡状态:")
		}
		if inetOK && bizOK && overviewKey(inet) == overviewKey(biz) {
			note(c, "互联网卡与业务卡选择了同一张网卡；双卡分流通常应选择两张不同的网卡。")
		}
		formRow(c, "下一跳网关:", func() {
			if monoField(c, &a.Wizard.Gateway, 220).Placeholder("业务卡网关，如 192.168.1.1").Changed() {
				a.Wizard.Step = 0
				a.Wizard.Err = ""
				a.Wizard.planGen++
				a.setStatus("下一跳网关已改为 " + emptyDash(strings.TrimSpace(a.Wizard.Gateway)))
			}
		})
		if bizOK {
			hint(c, "业务卡地址："+strings.Join(adapterIPLines(biz), "；")+"；可用网关："+emptyDash(strings.Join(biz.Gateways, ", ")))
		}
		if ui.Checkbox(c, &a.Wizard.RemoveDefault, "显式选择：删除业务卡上的默认出口（默认不勾选，默认保留所有默认出口）").
			FontSize(bodySize).Changed() {
			a.Wizard.Step = 0
			a.Wizard.Err = ""
			a.Wizard.planGen++
			if a.Wizard.RemoveDefault {
				a.setStatus("已显式选择删除业务卡的默认出口（默认保留出口不会删除）")
			} else {
				a.setStatus("已恢复为保留默认出口")
			}
		}
		hint(c, "默认保留出口：目标网段按下方选择走业务卡。只有显式勾选上一项，B1 精确计划才会在新增路由并回读成功后，按业务卡接口精确删除该网关的默认路由；其他网卡经同一网关的默认路由不受影响。")
		note(c, a.Wizard.Err)
	})

	panelHeader(c, "2 选择内网业务网段", 0, func() {
		pill(c, fmt.Sprintf("已选 %d 个网段", len(a.Wizard.Targets)), colInfo, colInfoBg, colInfoBorder)
		quickChip(c, "清空已选", len(a.Wizard.Targets) == 0, func() {
			a.Wizard.Targets = nil
			a.Wizard.Step = 0
			a.Wizard.Err = ""
			a.Wizard.planGen++
			a.setStatus("已清空已选网段")
		})
	}, func() {
		a.wizardNetworkSource(c, "已保存网段（来自已保存方案的静态地址）", savedRouteNetworks(a.profiles))
		a.wizardNetworkSource(c, "历史网段（来自 DHCP 历史与配置快照）", a.Wizard.HistoryNets)
		formRow(c, "自定义 CIDR:", func() {
			monoField(c, &a.Wizard.CustomNet, 220).Placeholder("如 10.20.0.0/16 或 10.20.0.0/255.255.0.0")
			button(c, "添加自定义网段", 132, a.wizardAddCustomTarget)
		})
		if len(a.Wizard.Targets) == 0 {
			hint(c, "尚未选择网段；至少选择一个目标网段后才能生成精确计划。")
			return
		}
		ui.Column(c).Gap(4).Children(func() {
			for i, t := range a.Wizard.Targets {
				i, t := i, t
				ui.Row(c.Key(fmt.Sprintf("wiz-target-%d-%s", i, t.Key()))).Height(28).PaddingX(8).Gap(8).AlignItems(ui.Center).
					Background(colSurfaceSubtle).Border(1, colBorderSoft).Radius(ctrlRadius).Children(func() {
					ui.Text(c, fmt.Sprintf("#%d", i+1)).Width(24).FontSize(hintSize).TextColor(colTextMuted).SingleLine()
					ui.Text(c, t.CIDR()).Width(150).FontSize(bodySize).TextColor(colText).SingleLine()
					if bizOK && routing.IsDirectOn(biz.IPv4, biz.Masks, t.Net, t.Mask) {
						pill(c, "直连业务卡 · 不添加", colSuccess, colSuccessBg, colSuccessBorder)
					} else if bizOK {
						pill(c, "经业务卡转发", colInfo, colInfoBg, colInfoBorder)
					}
					ui.Spacer(c).Grow(1)
					dangerChip(c, "移除", false, func() { a.wizardToggleTarget(t) })
				})
			}
		})
	})

	a.wizardComboPanel(c)
	a.wizardImpactPanel(c, true)
}

func (a *App) wizardNetworkSource(c *ui.Context, title string, list []routing.Target) {
	hint(c, title)
	if len(list) == 0 {
		hint(c, "（无）")
		return
	}
	ui.Grid(c).Columns(3).Gap(6).Children(func() {
		for _, t := range list {
			t := t
			selected := hasRouteWizardTarget(a.Wizard.Targets, t)
			label := "＋ " + t.CIDR()
			if selected {
				label = "✓ " + t.CIDR()
			}
			quickChip(c, label, false, func() { a.wizardToggleTarget(t) })
		}
	})
}

func (a *App) wizardComboPanel(c *ui.Context) {
	panelHeader(c, "3 命名组合", 0, func() {
		pill(c, fmt.Sprintf("%d 个组合", len(a.Overview.Settings.RouteWizardCombos)), colTextMuted, colSurfaceSubtle, colBorderSoft)
	}, func() {
		combos := a.Overview.Settings.RouteWizardCombos
		if len(combos) == 0 {
			hint(c, "还没有命名组合；选好网卡与网段后可在下方输入名称另存，组合会保存到本机 settings.json。")
		} else {
			ui.Column(c).Gap(4).Children(func() {
				for i, combo := range combos {
					i, combo := i, combo
					ui.Row(c.Key(fmt.Sprintf("wiz-combo-%d", i))).PaddingX(8).PaddingY(5).Gap(8).AlignItems(ui.Center).
						Background(colSurfaceSubtle).Border(1, colBorderSoft).Radius(ctrlRadius).Children(func() {
						ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
							ui.Text(c, combo.Name).FontSize(bodySize).FontWeight(weightHeading).TextColor(colText).SingleLine()
							ui.Text(c, comboSummary(combo)).FontSize(hintSize).TextColor(colTextMuted).SingleLine().Ellipsis("…").MinWidth(0)
						})
						quickChip(c, "载入", false, func() { a.wizardLoadCombo(combo.Name) })
					})
				}
			})
		}
		formRow(c, "组合名称:", func() {
			monoField(c, &a.Wizard.ComboName, 240).Placeholder("如 客户现场-有线业务网")
			button(c, "另存命名组合", 124, a.wizardSaveCombo)
		})
		if a.Overview.SettingsErr != "" {
			note(c, "偏好文件问题："+a.Overview.SettingsErr)
		}
		note(c, a.Wizard.Err)
	})
}

// wizardImpactPanel shows the default-egress impact and the restore method;
// the egress before/after comes from the explicit routing-table read.
func (a *App) wizardImpactPanel(c *ui.Context, compact bool) {
	panelHeader(c, "出口影响与恢复方式", 0, nil, func() {
		before, after, impactNote := a.wizardPredictEgress()
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			egressPill(c, "应用前默认出口", before)
			ui.Text(c, before.Summary).FontSize(hintSize).TextColor(colText).Grow(1)
		})
		if a.Wizard.RemoveDefault {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				egressPill(c, "应用后默认出口", after)
				ui.Text(c, after.Summary).FontSize(hintSize).TextColor(colText).Grow(1)
			})
			hint(c, impactNote)
			if after.State == EgressMissing || after.State == EgressTie || after.State == EgressError || after.State == EgressUnknown {
				note(c, "应用后的默认出口存在缺失/并列/未读取，向导不会猜测，请按上方标注核对。")
			}
		} else {
			hint(c, impactNote+"；目标网段只新增经业务卡的静态路由，现有默认出口保持不变。")
		}
		hint(c, "目标网段转发影响：")
		for _, line := range a.wizardTargetsImpact() {
			ui.Text(c, "· "+line).FontSize(hintSize).TextColor(colTextMuted)
		}
		if a.Wizard.RemoveDefault {
			row := ui.Row(c).PaddingX(9).PaddingY(6).Gap(8).AlignItems(ui.Center).
				Background(colWarnBg).Border(1, colWarnBorder).Radius(ctrlRadius)
			row.Children(func() {
				pill(c, "已显式选择删除默认出口", colWarn, colWarnBg, colWarnBorder)
				ui.Text(c, "执行时先新增并回读目标路由，成功后才按业务卡接口删除该网关的默认路由；任一步失败按相反顺序补偿并回读。").FontSize(hintSize).TextColor(colWarn).Grow(1)
			})
		}
		if !compact {
			hint(c, "精确计划详情在「内网分流路由」窗口保留，可继续用专业模式调整或查看原始命令。")
		}
		hint(c, wizardRestoreText())
	})
}

func egressPill(c *ui.Context, label string, egress EgressInfo) {
	fg, bg, border := colTextMuted, colSurfaceSubtle, colBorderSoft
	switch egress.State {
	case EgressOK:
		fg, bg, border = colSuccess, colSuccessBg, colSuccessBorder
	case EgressTie, EgressMissing, EgressNone:
		fg, bg, border = colWarn, colWarnBg, colWarnBorder
	case EgressError:
		fg, bg, border = colDanger, colDangerBg, colDangerBorder
	case EgressUnknown:
		fg, bg, border = colInfo, colInfoBg, colInfoBorder
	}
	pill(c, label, fg, bg, border)
}

func (a *App) wizardPlanStep(c *ui.Context) {
	biz, bizOK := a.wizardBusinessAdapter()
	inet, inetOK := a.wizardInternetAdapter()
	panelHeader(c, "2 核对精确计划（沿用 B1）", 0, func() {
		pill(c, fmt.Sprintf("%d 个网段", len(a.Wizard.Targets)), colInfo, colInfoBg, colInfoBorder)
		if !a.Route.TableAt.IsZero() {
			pill(c, "路由表 "+a.Route.TableAt.Format("15:04:05"), colTextMuted, colSurfaceSubtle, colBorderSoft)
		}
	}, func() {
		inetName, bizName := a.Wizard.InternetGUID, a.Wizard.BusinessGUID
		if inetOK {
			inetName = inet.Name
		}
		if bizOK {
			bizName = biz.Name
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "互联网卡: "+inetName+"    业务卡: "+bizName+"    下一跳网关: "+emptyDash(strings.TrimSpace(a.Wizard.Gateway))).
				FontSize(bodySize).TextColor(colText).Grow(1)
		})
		keepText := "默认出口：保留现有默认出口（不删除任何默认路由）"
		if a.Wizard.RemoveDefault {
			keepText = "默认出口：已显式选择删除业务卡经 " + emptyDash(strings.TrimSpace(a.Wizard.Gateway)) + " 的默认出口"
		}
		if a.Wizard.RemoveDefault {
			note(c, keepText)
		} else {
			hint(c, keepText)
		}
		if a.Wizard.Err != "" {
			note(c, a.Wizard.Err)
		}
		if a.Route.Err != "" && a.Route.Err != a.Wizard.Err {
			note(c, a.Route.Err)
		}
		if len(a.Route.Steps) > 0 {
			ui.Column(c).Gap(4).Children(func() {
				for _, s := range a.Route.Steps {
					a.routeStepRow(c, s, "")
				}
			})
		} else if len(a.Route.Preview) > 0 {
			ui.Column(c).Padding(10).Gap(3).Background(colCodeBg).Radius(ctrlRadius).Children(func() {
				for _, line := range a.Route.Preview {
					ui.Text(c, "> "+line).Font(monoFont).FontSize(hintSize).TextColor(colCodeText).SingleLine()
				}
			})
		} else {
			hint(c, "尚未得到精确计划；请返回修改或点击「重新读取路由表」。")
		}
		hint(c, "点击「确认执行」后走现有 B1 精确计划与执行器：按确认的 PlanStamp 核对路由表、冻结并复核网卡身份、逐步回读、失败按相反顺序补偿并记录撤销。")
	})
	a.wizardImpactPanel(c, false)
}

func (a *App) wizardResultStep(c *ui.Context) {
	biz, _ := a.wizardBusinessAdapter()
	panelHeader(c, "3 执行结果", 0, nil, func() {
		if a.busyNow() || a.Wizard.Reading {
			hint(c, "正在执行精确计划，请稍候；完成后本窗口会自动刷新结果。")
			return
		}
		run := a.Route.Last
		if run != nil && (biz.Name == "" || run.Plan.Adapter == biz.Name) {
			fg, bg, border := colTextMuted, colSurfaceSubtle, colBorderSoft
			switch run.Status {
			case routing.StatusVerified:
				fg, bg, border = colSuccess, colSuccessBg, colSuccessBorder
			case routing.StatusCompensated, routing.StatusDrift:
				fg, bg, border = colWarn, colWarnBg, colWarnBorder
			case routing.StatusPartial, routing.StatusBlocked, routing.StatusReadFailed:
				fg, bg, border = colDanger, colDangerBg, colDangerBorder
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				pill(c, run.Status.String(), fg, bg, border)
				ui.Text(c, run.Summary()).FontSize(bodySize).TextColor(colText).Grow(1)
			})
			if run.Err != nil {
				note(c, run.Err.Error())
			}
			if len(run.Steps) > 0 {
				ui.Column(c).Gap(4).Children(func() {
					for _, s := range run.Steps {
						a.routeResultRow(c, s)
					}
				})
			}
			if a.Route.Undo != nil && !a.Route.Undo.Empty() {
				hint(c, "可撤销本次变更："+undoRecordSummary(a.Route.Undo))
				hint(c, "撤销入口在「内网分流路由」窗口的「撤销上次分流」，确认后同样按相反顺序执行并逐条回读，外部改动过的路由保留。")
			} else {
				hint(c, "本次没有留下可撤销的变更（无需变更、未执行或失败已补偿）。")
			}
		} else {
			hint(c, "尚未得到执行结果："+a.statusText())
		}
		if a.Wizard.Err != "" {
			note(c, a.Wizard.Err)
		}
	})
	panel(c, "后续操作", 0, func() {
		hint(c, "专业模式保留完整参数：可打开「内网分流路由」查看路由表原始输出、精确单条删除或撤销上次分流。")
	})
}

func (a *App) wizardFooter(c *ui.Context) {
	footerBar(c, func() {
		switch a.Wizard.Step {
		case 0:
			button(c, "关闭", 84, func() { a.closeWindow("route-wizard") })
			ui.Spacer(c).Grow(1)
			primaryButton(c, "下一步：核对精确计划", 176, a.wizardPreparePlan).Disabled(a.busyNow() || a.Wizard.Reading)
		case 1:
			button(c, "返回修改", 96, func() {
				a.Wizard.Step = 0
				a.Wizard.Err = ""
			})
			button(c, "重新读取路由表", 132, a.wizardPreparePlan).Disabled(a.busyNow() || a.Wizard.Reading)
			ui.Spacer(c).Grow(1)
			button(c, "打开专业模式", 108, func() { a.openRoute() })
			primaryButton(c, "确认执行", 104, a.wizardConfirmApply).Disabled(a.busyNow() || a.Wizard.Reading || a.Route.Err != "" || a.Route.PlanStamp == "")
		default:
			button(c, "再做一次", 96, func() {
				a.Wizard.Step = 0
				a.Wizard.Err = ""
			})
			button(c, "打开专业模式（撤销/详情）", 192, func() { a.openRoute() })
			ui.Spacer(c).Grow(1)
			button(c, "关闭", 84, func() { a.closeWindow("route-wizard") })
		}
	})
}
