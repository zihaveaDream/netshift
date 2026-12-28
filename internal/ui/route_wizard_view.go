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
	a.localeEnsureLoaded()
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

// 仅更改向导中的行号，网段、前缀和命令文本保持原值。
func wizardOrdinal(n int) string {
	switch {
	case n >= 1 && n <= 20:
		return string('①' + rune(n-1))
	case n >= 21 && n <= 35:
		return string('㉑' + rune(n-21))
	case n >= 36 && n <= 50:
		return string('㊱' + rune(n-36))
	default:
		return fmt.Sprintf("(%d)", n)
	}
}

func (a *App) wizardHeader(c *ui.Context) {
	var errorBody func()
	if a.Wizard.Err != "" && a.Wizard.Step == 0 {
		errorBody = func() { note(c, a.Wizard.Err) }
	}
	nsSection(c, "split", tr("wizard.title"), nsLabel("选择两张不同的网卡，核对分流前后的出口，再确认执行；默认保留现有出口。", "Choose two adapters, review the egress before and after, then confirm; existing default routes are kept by default."), func() {
		labels := []string{nsLabel("① 选择网卡与网段", "① Select"), nsLabel("② 核对精确计划", "② Review"), nsLabel("③ 执行结果", "③ Results")}
		for i, label := range labels {
			if i > 0 {
				nsIcon(c, "right", 14, colTextMuted)
			}
			if i == a.Wizard.Step {
				pill(c, label, colAccentSoftText, colAccentSoft, colAccent)
			} else {
				ui.Text(c, label).FontSize(hintSize).TextColor(colTextMuted).SingleLine()
			}
		}
	}, errorBody)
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
	toolFormRow(c, label, func() {
		if len(choices) == 0 {
			hint(c, "没有可见网卡")
			return
		}
		sel := ui.Select(c, &cur, choices).Grow(1).MinWidth(0).Height(rowH - 2).FontSize(bodySize)
		if sel.Changed() {
			pick(cur)
		}
	})
}

func (a *App) wizardAdapterDetailLine(c *ui.Context, ad netcfg.Adapter) {
	route := a.overviewEgress().RoleOf(ad)
	ui.Row(c).MarginStart(toolLabelWidth() + rowGap).Gap(rowGap).AlignItems(ui.Center).Children(func() {
		overviewStatusChip(c, ad)
		if route != "" {
			hint(c, route)
		}
		addresses := strings.Join(adapterIPLines(ad), "；")
		gateways := emptyDash(strings.Join(ad.Gateways, ", "))
		longNameText(c, addresses+"    "+nsLabel("网关：", "Gateway: ")+gateways, monoFont, hintSize, colTextMuted).Grow(1)
	})
}

func (a *App) wizardChooseStep(c *ui.Context) {
	inet, inetOK := a.wizardInternetAdapter()
	biz, bizOK := a.wizardBusinessAdapter()
	nsSection(c, "network", tr("wizard.step1"), nsLabel("为互联网卡与业务卡选择不同网卡，并填写业务卡下一跳网关；双卡分流通常需要两张不同网卡。", "Choose different adapters for internet and business roles and enter the business next-hop gateway; split routing normally needs two distinct adapters."), func() {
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
		a.wizardAdapterSelectRow(c, "互联网卡：", a.Wizard.InternetGUID, a.wizardSetInternetByChoice)
		if inetOK {
			a.wizardAdapterDetailLine(c, inet)
		}
		a.wizardAdapterSelectRow(c, "业务卡：", a.Wizard.BusinessGUID, a.wizardSetBusinessByChoice)
		if bizOK {
			a.wizardAdapterDetailLine(c, biz)
		}
		if inetOK && bizOK && overviewKey(inet) == overviewKey(biz) {
			note(c, "互联网卡与业务卡选择了同一张网卡；双卡分流通常应选择两张不同的网卡。")
		}
		toolFormRow(c, "下一跳网关：", func() {
			if monoField(c, &a.Wizard.Gateway, 0).Grow(1).MinWidth(0).Placeholder("业务卡网关，如 192.168.1.1").Changed() {
				a.Wizard.Step = 0
				a.Wizard.Err = ""
				a.Wizard.planGen++
				a.setStatus("下一跳网关已改为 " + emptyDash(strings.TrimSpace(a.Wizard.Gateway)))
			}
			if ui.Checkbox(c, &a.Wizard.RemoveDefault, "移除业务卡默认路由").FontSize(bodySize).Changed() {
				a.Wizard.Step = 0
				a.Wizard.Err = ""
				a.Wizard.planGen++
				if a.Wizard.RemoveDefault {
					a.setStatus("已选择移除业务卡的默认路由")
				} else {
					a.setStatus("已恢复为保留默认出口")
				}
			}
			nsHelp(c, "移除业务卡默认路由", "勾选后先验证新增路由，再移除业务卡经所选网关的默认路由。")
		})
		if a.Wizard.RemoveDefault {
			routeRemovalWarning(c)
		}
	})

	nsSection(c, "globe", nsLabel("② 选择内网业务网段", "② Choose business networks"), nsLabel("已保存网段来自方案中的静态地址。历史网段来自 DHCP 历史和配置快照。自定义网段也支持点分掩码格式。", "Choose target networks from saved networks, history or a custom CIDR; custom input also accepts a dotted mask."), func() {
		pill(c, fmt.Sprintf("已选 %d 个网段", len(a.Wizard.Targets)), colInfo, colInfoBg, colInfoBorder)
		quickChip(c, "清空已选", len(a.Wizard.Targets) == 0, func() {
			a.Wizard.Targets = nil
			a.Wizard.Step = 0
			a.Wizard.Err = ""
			a.Wizard.planGen++
			a.setStatus("已清空已选网段")
		})
	}, func() {
		a.wizardNetworkSource(c, "已保存网段：", savedRouteNetworks(a.profiles))
		a.wizardNetworkSource(c, "历史网段：", a.Wizard.HistoryNets)
		toolFormRow(c, "添加网段：", func() {
			nsTooltip(c, monoField(c, &a.Wizard.CustomNet, 0).Grow(1).MinWidth(0).Placeholder("自定义 CIDR，如 10.20.0.0/16"), "也可输入点分掩码，如 10.20.0.0/255.255.0.0")
			button(c, "添加自定义网段", 144, a.wizardAddCustomTarget).Disabled(strings.TrimSpace(a.Wizard.CustomNet) == "")
		})
		toolField(c, "已选网段：", func() {
			if len(a.Wizard.Targets) == 0 {
				hint(c, "请从上方勾选或手动添加至少一个目标网段。")
				return
			}
			routeTargetList(c, a.Wizard.Targets, biz, wizardOrdinal, func(i int) { a.wizardToggleTarget(a.Wizard.Targets[i]) })
		})
	})

	a.wizardComboPanel(c)
	a.wizardImpactPanel(c, true)
}

func (a *App) wizardNetworkSource(c *ui.Context, title string, list []routing.Target) {
	toolField(c, title, func() {
		if len(list) == 0 {
			ui.Row(c).Height(rowH).AlignItems(ui.Center).Children(func() { hint(c, "暂无可选网段") })
			return
		}
		routeChoiceGrid(c, len(list), func() {
			for _, target := range list {
				selected := hasRouteWizardTarget(a.Wizard.Targets, target)
				label := "＋ " + target.CIDR()
				if selected {
					label = "✓ " + target.CIDR()
				}
				if routeChoice(c, target, selected, label) {
					a.wizardToggleTarget(target)
				}
			}
		})
	})
}

func (a *App) wizardComboPanel(c *ui.Context) {
	nsSection(c, "save", nsLabel("③ 命名组合", "③ Name the combination"), nsLabel("命名组合保存到本机 settings.json，载入后恢复网卡角色、网段与默认出口选择。", "Named combinations are saved to the local settings.json and restore adapter roles, networks and the default-route choice when loaded."), func() {
		pill(c, fmt.Sprintf("%d 个组合", len(a.Overview.Settings.RouteWizardCombos)), colTextMuted, colSurfaceSubtle, colBorderSoft)
	}, func() {
		combos := a.Overview.Settings.RouteWizardCombos
		if len(combos) > 0 {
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
		toolFormRow(c, "组合名称：", func() {
			textField(c, &a.Wizard.ComboName, 0).Grow(1).MinWidth(0).Placeholder("如 客户现场-有线业务网")
			button(c, "另存命名组合", 144, a.wizardSaveCombo)
		})
		if a.Overview.SettingsErr != "" {
			note(c, "偏好文件问题："+a.Overview.SettingsErr)
		}
	})
}

// wizardImpactPanel shows the default-egress impact and the restore method;
// the egress before/after comes from the explicit routing-table read.
func (a *App) wizardImpactPanel(c *ui.Context, compact bool) {
	help := nsLabel("应用前后默认出口与目标网段转发影响；保留默认出口时只新增经业务卡的静态路由，现有默认出口保持不变。", "Default egress before and after, target forwarding impact, and the restore method; keeping the default route only adds static routes via the business adapter.")
	if !compact {
		help += "\n" + nsLabel("精确计划详情在「内网分流路由」窗口保留，可继续用专业模式调整或查看原始命令。", "Full plan details remain in the split-routing window for professional adjustments or raw commands.")
	}
	nsSection(c, "globe", "出口影响与恢复方式", help, nil, func() {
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
			hint(c, impactNote)
		}
		hint(c, "目标网段转发影响：")
		for _, line := range a.wizardTargetsImpact() {
			ui.Text(c, "- "+line).FontSize(hintSize).TextColor(colTextMuted)
		}
		if a.Wizard.RemoveDefault {
			row := ui.Row(c).PaddingX(9).PaddingY(6).Gap(8).AlignItems(ui.Center).
				Background(colWarnBg).Border(1, colWarnBorder).Radius(ctrlRadius)
			row.Children(func() {
				pill(c, "已显式选择删除默认出口", colWarn, colWarnBg, colWarnBorder)
				ui.Text(c, "执行时先新增并回读目标路由，成功后才按业务卡接口删除该网关的默认路由；任一步失败按相反顺序补偿并回读。").FontSize(hintSize).TextColor(colWarn).Grow(1)
			})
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
	review := a.Wizard.review
	if review == nil {
		note(c, "请返回重新核对计划")
		return
	}
	biz, bizOK := a.wizardBusinessAdapter()
	inet, inetOK := a.wizardInternetAdapter()
	nsSection(c, "check", nsLabel("② 核对精确计划", "② Review"), nsLabel("精确计划按当前路由表生成；每条命令与跳过原因都列在下方。", "The exact plan is generated from the current route table; every command and skip reason is listed below."), func() {
		pill(c, fmt.Sprintf("%d 个网段", len(a.Wizard.Targets)), colInfo, colInfoBg, colInfoBorder)
		if !review.at.IsZero() {
			pill(c, "路由表 "+review.at.Format("15:04:05"), colTextMuted, colSurfaceSubtle, colBorderSoft)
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
			ui.Text(c, "互联网卡："+inetName+"    业务卡："+bizName+"    下一跳网关："+emptyDash(strings.TrimSpace(a.Wizard.Gateway))).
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
		if len(review.assessment.Steps) > 0 {
			ui.Column(c).Gap(4).Children(func() {
				for _, s := range review.assessment.Steps {
					a.routeStepRow(c, s, "")
				}
			})
		} else {
			hint(c, "尚未得到精确计划；请返回修改或点击「重新读取路由表」。")
		}
		hint(c, "确认后会重新核对两张网卡和路由表，逐条验证变更。失败时只撤销本次确认写入的条目。")
	})
	a.wizardImpactPanel(c, false)
}

func (a *App) wizardResultStep(c *ui.Context) {
	biz, _ := a.wizardBusinessAdapter()
	nsSection(c, "shield", nsLabel("③ 执行结果", "③ Results"), nsLabel("显示执行状态、每一步的回读结果与可撤销信息；失败补偿也会在这里标明。专业模式保留完整参数，可打开「内网分流路由」查看原始输出、精确单条删除或撤销上次分流。", "Shows the run status, each read-back result and undo details, including compensation on failure. Professional mode keeps full parameters, raw output, single-route deletion and undo in the split-routing window."), nil, func() {
		if a.busyNow() || a.Wizard.Reading {
			hint(c, "正在执行精确计划，请稍候；完成后本窗口会自动刷新结果。")
			return
		}
		run := a.Wizard.result
		if run != nil && (biz.Name == "" || run.Plan.Adapter == biz.Name) {
			fg, bg, border := colTextMuted, colSurfaceSubtle, colBorderSoft
			switch run.Status {
			case routing.StatusVerified:
				fg, bg, border = colSuccess, colSuccessBg, colSuccessBorder
			case routing.StatusCompensated, routing.StatusDrift:
				fg, bg, border = colWarn, colWarnBg, colWarnBorder
			case routing.StatusPartial, routing.StatusBlocked, routing.StatusReadFailed, routing.StatusUndetermined:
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
			if a.Route.Last == run && run.Status.Changed() && a.Route.Undo != nil && !a.Route.Undo.Empty() {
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
}

func (a *App) wizardFooter(c *ui.Context) {
	footerBar(c, func() {
		switch a.Wizard.Step {
		case 0:
			button(c, tr("common.close"), 84, func() { a.closeWindow("route-wizard") })
			ui.Spacer(c).Grow(1)
			primaryButton(c, tr("wizard.next"), 176, a.wizardPreparePlan).Disabled(a.busyNow() || a.Wizard.Reading)
		case 1:
			button(c, "返回修改", 96, func() {
				a.Wizard.Step = 0
				a.Wizard.Err = ""
			})
			button(c, "重新读取路由表", 132, a.wizardPreparePlan).Disabled(a.busyNow() || a.Wizard.Reading)
			ui.Spacer(c).Grow(1)
			button(c, "打开专业模式", 136, func() { a.openRoute() })
			primaryButton(c, tr("wizard.confirm"), 104, a.wizardConfirmApply).Disabled(a.busyNow() || a.Wizard.Reading || a.Wizard.Err != "" || a.Wizard.review == nil)
		default:
			button(c, "再做一次", 96, func() {
				a.Wizard.Step = 0
				a.Wizard.Err = ""
			})
			button(c, "打开专业模式（撤销/详情）", 238, func() { a.openRoute() })
			ui.Spacer(c).Grow(1)
			button(c, tr("common.close"), 84, func() { a.closeWindow("route-wizard") })
		}
	})
}
