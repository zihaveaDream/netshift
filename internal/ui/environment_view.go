package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"netshift/internal/environment"
)

// openEnvironments shows the network environments window (E2/3A): named
// combinations of several adapters by GUID, each with its role and complete
// preset, optional split routes and the system proxy.
func (a *App) openEnvironments() {
	if a.focusWindow("environments") != nil {
		return
	}
	a.loadEnvironments()
	a.openWindow("environments", "网络环境 - NetShift", 1020, 720, 820, 540, a.EnvironmentsView)
}

// EnvironmentsView draws the network environments window: the persisted
// active exit records, the environment list, the editor draft, the combined
// difference preview awaiting confirmation and the last report.
func (a *App) EnvironmentsView(c *ui.Context) {
	useTheme(c)
	a.localeEnsureLoaded()
	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).Padding(windowPad).Gap(colGap).Children(func() {
				a.envActivePanel(c)
				if a.Env.Draft == nil || len(a.Env.Envs) != 0 || a.Env.LoadErr != "" {
					a.envListPanel(c)
				}
				if a.Env.Draft != nil {
					a.envEditorPanel(c)
				}
				if a.Env.PreviewOpen && a.Env.Preview != nil {
					a.envPreviewPanel(c)
				}
				if a.Env.ReportOpen && a.Env.Report != nil {
					a.envReportPanel(c)
				}
			})
		})
		footerBar(c, func() {
			if a.Env.Draft == nil {
				primaryButton(c, tr("environment.new"), localeWidth(104, 152), a.envStartNew).Disabled(a.busyNow() || a.ApplyBusy())
			}
			button(c, tr("common.refresh"), localeWidth(104, 152), a.envRefresh).Disabled(a.busyNow() || a.ApplyBusy())
			ui.Spacer(c).Grow(1)
			button(c, tr("common.close"), 84, func() { a.closeWindow("environments") })
		})
		statusBar(c, a.statusText(), a.Version(), a.busyNow())
	})
}

// envActivePanel lists the environments whose original values are still
// owed back, with the one-click exit that restores them.
func (a *App) envActivePanel(c *ui.Context) {
	if len(a.Env.Active) == 0 {
		return
	}
	nsSection(c, "rotate", tr("environment.restore_pending"), "", func() {
		pill(c, fmt.Sprintf("%d 个环境活动中", len(a.Env.Active)), colSuccess, colSuccessBg, colSuccessBorder)
	}, func() {
		for _, rec := range a.Env.Active {
			rec := rec
			ui.Row(c).Height(rowH).Gap(6).AlignItems(ui.Center).Children(func() {
				longNameText(c, rec.EnvironmentName, "", bodySize, colText).Width(180).FontWeight(weightHeading)
				longNameText(c, rec.Summary(), "", hintSize, colTextMuted).Grow(1)
				if len(rec.Pending) > 0 {
					pill(c, fmt.Sprintf("待重试 %d 项", len(rec.Pending)), colWarn, colWarnBg, colWarnBorder)
				}
				button(c, tr("environment.exit_restore"), 128, func() { a.envExitActive(rec.EnvironmentID) }).Disabled(a.busyNow() || a.ApplyBusy())
			})
		}
	})
}

// envListPanel draws the saved environments and their operations.
func (a *App) envListPanel(c *ui.Context) {
	headerRight := func() {
		if a.Env.LoadErr != "" {
			pill(c, "读取失败", colDanger, colDangerBg, colDangerBorder)
		}
	}
	nsSection(c, "network", tr("environment.list.title"), nsLabel(
		"预设方案用于单张网卡。网络环境按网卡 GUID 组合多张网卡，可以一起切换分流路由和代理。",
		"A profile configures one adapter. An environment groups adapters by GUID and can switch routes and the system proxy with them."), headerRight, func() {
		if a.Env.LoadErr != "" {
			note(c, a.Env.LoadErr)
		}
		if len(a.Env.Envs) == 0 {
			if a.Env.LoadErr == "" {
				toolEmpty(c, "network", nsLabel("暂无网络环境", "No environments yet"),
					nsLabel("选择「新建环境」组合网卡、路由和代理", "Choose New environment to group adapters, routes and proxy settings"))
			}
			return
		}
		toolList(c, nsLabel("网络环境列表", "Environments"), len(a.Env.Envs), 5, rowH+26, func() {
			for _, env := range a.Env.Envs {
				env := env
				selected := a.Env.Selected == env.ID
				active := a.envActiveOf(env.ID) != nil
				row := toolDataRow(c.Key("env-" + env.ID)).MinHeight(rowH + 26).Gap(6)
				if selected {
					row.Background(colAccentSoft)
				}
				row.Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(unit).Children(func() {
						ui.Row(c).MinWidth(0).Gap(6).AlignItems(ui.Center).Children(func() {
							longNameText(c, env.Name, "", bodySize, colText).FontWeight(weightHeading).Shrink(1)
							if selected {
								pill(c, nsLabel("已选", "Selected"), colInfo, colInfoBg, colInfoBorder).Shrink(0)
							}
							if active {
								pill(c, nsLabel("活动中", "Active"), colSuccess, colSuccessBg, colSuccessBorder).Shrink(0)
							}
						})
						longNameText(c, env.Summary(), "", hintSize, colTextMuted)
					})
					button(c, tr("environment.select"), localeWidth(64, 74), func() {
						a.Env.Selected = env.ID
						a.Env.DeleteArmed = ""
					})
					button(c, tr("environment.load"), localeWidth(64, 74), func() {
						a.Env.Selected = env.ID
						a.Env.DeleteArmed = ""
						a.envPreviewByID(env.ID)
					}).Disabled(a.busyNow() || a.ApplyBusy())
					button(c, tr("environment.edit"), localeWidth(64, 74), func() {
						a.Env.Selected = env.ID
						a.envEditSelected()
					}).Disabled(a.busyNow() || a.ApplyBusy())
					button(c, tr("environment.copy"), localeWidth(64, 74), func() {
						a.Env.Selected = env.ID
						a.envCopySelected()
					}).Disabled(a.busyNow() || a.ApplyBusy())
					delLabel := "删除"
					if a.Env.DeleteArmed == env.ID {
						delLabel = "确认删除"
					}
					dangerButton(c, delLabel, 82, func() {
						a.Env.Selected = env.ID
						a.envDeleteSelected()
					}).Disabled(a.busyNow() || a.ApplyBusy())
				})
			}
		})
	})
}

// envEditorPanel draws the editor draft: name, note, each adapter's role and
// complete preset, the optional split routes and system proxy.
func (a *App) envEditorPanel(c *ui.Context) {
	d := a.Env.Draft
	title := "新建网络环境"
	if !d.IsNew {
		title = "编辑网络环境"
	}
	headerRight := func() {
		pill(c, fmt.Sprintf("%d 张网卡", len(d.Adapters)), colInfo, colInfoBg, colInfoBorder)
	}
	nsSection(c, "sliders", title, nsLabel(
		"保持：不改动此项，退出环境时也不恢复。应用：使用环境中的配置，退出时恢复原值。恢复原值：还原首次使用前记录的配置。",
		"Keep: leave this field unchanged, including on exit. Apply: use the environment setting and restore the original on exit. Restore: revert to the value recorded before first use."), headerRight, func() {
		toolFormRow(c, "名称：", func() {
			textField(c, &d.Name, 0).Grow(1).MinWidth(0).Placeholder("如 客户现场")
			ui.Text(c, "备注：").Width(4 * bodySize).FontSize(bodySize).TextColor(colLabel).SingleLine()
			textField(c, &d.Note, 0).Grow(1).MinWidth(0).Placeholder("地点、用途等（选填）")
		})
		if d.Err != "" {
			note(c, "✗ "+d.Err)
		}
		for i := range d.Adapters {
			a.envDraftAdapterRow(c, i)
		}
		ui.Divider(c)
		a.envDraftRoutesRow(c, d)
		ui.Divider(c)
		a.envDraftProxyRow(c, d)
		ui.Row(c).Height(rowH + 6).Gap(8).AlignItems(ui.Center).Children(func() {
			primaryButton(c, tr("environment.save"), localeWidth(124, 170), a.envSaveDraft).Disabled(a.busyNow())
			nsHelp(c, tr("environment.save"), nsLabel(
				"保存只写入 environments.json，不修改任何系统设置。",
				"Saving writes only environments.json and does not change any system settings."))
			button(c, tr("environment.discard"), localeWidth(124, 170), a.envCancelEdit)
			ui.Spacer(c).Grow(1)
		})
	})
}

// envDraftAdapterRow draws one adapter's role and preset fields.
func (a *App) envDraftAdapterRow(c *ui.Context, i int) {
	da := &a.Env.Draft.Adapters[i]
	modeWidth := max(float32(192), 13*bodySize)
	ui.Column(c).Gap(2*unit).Padding(panelPad).Background(colSurfaceSubtle).Border(1, colBorderSoft).Radius(ctrlRadius).Children(func() {
		ui.Row(c).Height(rowH).Gap(6).AlignItems(ui.Center).Children(func() {
			nsTooltip(c, ui.Text(c, da.Name).FontSize(bodySize).FontWeight(weightHeading).TextColor(colText).SingleLine().MinWidth(0).Ellipsis("…"), da.Name)
			if da.GUID != "" {
				nsHelp(c, da.Name+nsLabel("标识", " ID"), "GUID: "+da.GUID)
			}
			if da.Absent {
				pill(c, "当前系统未找到该 GUID", colWarn, colWarnBg, colWarnBorder)
			}
			ui.Spacer(c).Grow(1)
			ui.Text(c, "角色：").Width(4 * bodySize).FontSize(bodySize).TextColor(colLabel).SingleLine()
			nsTooltip(c, textField(c, &da.Role, 130).Placeholder("如 业务网卡"), "可填写业务网卡、互联网出口或备用等角色")
		})
		static := false
		toolFormRow(c, "地址：", func() {
			ui.Select(c, &da.AddressAction, envActionLabels).Width(96).Height(rowH - 2).FontSize(bodySize)
			if envActionOfLabel(da.AddressAction) == environment.ActionApply {
				ui.Select(c, &da.AddressMode, envAddrLabels).Width(modeWidth).Height(rowH - 2).FontSize(bodySize)
				static = envOptionKey(envAddrLabels, envAddrModes, da.AddressMode) == environment.ModeStatic
				if static {
					nsHelp(c, "静态地址", "多个地址、掩码或网关按顺序用逗号分隔。网关可填写为「网关:跃点」。")
				}
			}
		})
		if static {
			ui.Grid(c).Columns(3).Gap(rowGap).MarginStart(toolLabelWidth() + rowGap).Children(func() {
				for _, field := range []struct {
					name  string
					value *string
				}{{"IP 地址", &da.AddressIP}, {"子网掩码", &da.AddressMask}, {"默认网关", &da.AddressGW}} {
					ui.Column(c).MinWidth(0).Gap(unit).Children(func() {
						hint(c, field.name)
						monoField(c, field.value, 0).MinWidth(0).Label("静态地址：" + field.name)
					})
				}
			})
		}
		toolFormRow(c, "DNS：", func() {
			ui.Select(c, &da.DNSAction, envActionLabels).Width(96).Height(rowH - 2).FontSize(bodySize)
			if envActionOfLabel(da.DNSAction) == environment.ActionApply {
				ui.Select(c, &da.DNSMode, envDNSLabels).Width(modeWidth).Height(rowH - 2).FontSize(bodySize)
				if envOptionKey(envDNSLabels, envDNSModes, da.DNSMode) == environment.ModeManual {
					monoField(c, &da.DNSServers, 0).Grow(1).Placeholder("DNS 服务器，多个用逗号分隔")
				}
			}
		})
		toolFormRow(c, "跃点：", func() {
			ui.Select(c, &da.MetricAction, envActionLabels).Width(96).Height(rowH - 2).FontSize(bodySize)
			if envActionOfLabel(da.MetricAction) == environment.ActionApply {
				ui.Select(c, &da.MetricMode, envMetricLabels).Width(modeWidth).Height(rowH - 2).FontSize(bodySize)
				if envOptionKey(envMetricLabels, envMetricModes, da.MetricMode) == environment.ModeManual {
					monoField(c, &da.MetricValue, 80).Placeholder("1..9999")
				}
			}
		})
	})
}

// envDraftRoutesRow draws the optional split routing fields.
func (a *App) envDraftRoutesRow(c *ui.Context, d *envDraft) {
	toolFormRow(c, "分流路由：", func() {
		ui.Select(c, &d.RoutesAction, envActionLabels).Width(140).Height(rowH - 2).FontSize(bodySize)
		switch envActionOfLabel(d.RoutesAction) {
		case environment.ActionKeep:
			hint(c, "保持当前路由表，不改动也不在退出时恢复")
		case environment.ActionRestore:
			hint(c, "恢复原值：撤销本环境此前添加的分流路由")
		}
	})
	if envActionOfLabel(d.RoutesAction) != environment.ActionApply {
		return
	}
	options := make([]string, 0, len(d.Adapters))
	for _, da := range d.Adapters {
		if da.GUID != "" {
			options = append(options, da.GUID)
		}
	}
	if len(options) == 0 {
		options = []string{"（无网卡）"}
	}
	toolFormRow(c, "出口网卡：", func() {
		ui.Select(c, &d.RoutesAdapter, options).Grow(1).MinWidth(0).Height(rowH - 2).FontSize(bodySize).Label("出口网卡 GUID")
		for _, da := range d.Adapters {
			if da.GUID != "" && da.GUID == d.RoutesAdapter && da.Name != "" {
				longNameText(c, da.Name, "", bodySize, colLabel).MaxWidth(180)
				break
			}
		}
	})
	toolFormRow(c, "下一跳网关：", func() {
		monoField(c, &d.RoutesGateway, 0).Grow(1).MinWidth(0).Placeholder("下一跳网关").Label("分流网关")
	})
	toolFormRow(c, "路由选项：", func() {
		ui.Checkbox(c, &d.RoutesPersist, "重启后保留").FontSize(bodySize)
		ui.Box(c).Width(colGap)
		ui.Checkbox(c, &d.RoutesDelete, "删除该网关默认路由").FontSize(bodySize)
	})
	if d.RoutesDelete {
		routeRemovalWarning(c)
	}
	ui.Row(c).Gap(rowGap).AlignItems(ui.Start).Children(func() {
		ui.Text(c, "路由目标：").Width(toolLabelWidth()).FontSize(bodySize).FontWeight(weightMedium).TextColor(colLabel)
		addressInputStyle(ui.TextArea(c, &d.RoutesTargets)).Grow(1).MinWidth(0).MinHeight(0).Height(3*rowH).Padding(7, 10).
			FontSize(bodySize).FontWeight(weightInput).Label("路由目标网段").
			Placeholder("每行一个网段，如 172.16.0.0/12")
		nsHelp(c, "路由目标", "每行一个网段，支持 CIDR 或网段加点分掩码，如 172.16.0.0 255.240.0.0。行末可加「直连」。")
	})
}

// 将代理值与设置范围分行，窄窗口也能完整编辑地址与例外。
func (a *App) envDraftProxyRow(c *ui.Context, d *envDraft) {
	toolFormRow(c, "系统代理：", func() {
		ui.Select(c, &d.ProxyAction, envActionLabels).Width(140).Height(rowH - 2).FontSize(bodySize)
		switch envActionOfLabel(d.ProxyAction) {
		case environment.ActionKeep:
			hint(c, "保持当前系统代理，不改动也不在退出时恢复")
		case environment.ActionRestore:
			hint(c, "恢复原值：把系统代理设回首用前记录的原值（按当前账户校验）")
		default:
			if d.ProxyScope == "" || !stringInSlice(d.ProxyScope, envProxyScopeLabels) {
				d.ProxyScope = envProxyScopeLabels[0]
			}
			ui.Select(c, &d.ProxyScope, envProxyScopeLabels).Grow(1).MinWidth(0).Height(rowH - 2).FontSize(bodySize)
			ui.Checkbox(c, &d.ProxyEnabled, "启用").FontSize(bodySize)
		}
	})
	if envActionOfLabel(d.ProxyAction) != environment.ActionApply {
		return
	}
	if d.ProxyEnabled {
		toolFormRow(c, "代理地址：", func() {
			monoField(c, &d.ProxyServer, 0).Grow(1).MinWidth(0).Placeholder("如 127.0.0.1:7890（不含口令）")
		})
		toolFormRow(c, "例外列表：", func() {
			monoField(c, &d.ProxyOverride, 0).Grow(1).MinWidth(0).Placeholder("如 localhost;127.*;<local>")
		})
	}
	toolFormRow(c, "代理 PAC：", func() {
		monoField(c, &d.ProxyPAC, 0).Grow(1).MinWidth(0).Placeholder("仅配置文本，不下载执行；WinHTTP 不支持 PAC，请勿填写凭据")
	})
}

func stringInSlice(s string, list []string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// envItemStatePill renders one preview state.
func envItemStatePill(c *ui.Context, state environment.ItemState) {
	switch state {
	case environment.ItemChange:
		pill(c, "将改变", colWarn, colWarnBg, colWarnBorder)
	case environment.ItemMatch:
		pill(c, "已符合", colSuccess, colSuccessBg, colSuccessBorder)
	case environment.ItemBlocked:
		pill(c, "阻止", colDanger, colDangerBg, colDangerBorder)
	default:
		pill(c, "保持", colTextMuted, colSurfaceSubtle, colBorderSoft)
	}
}

// envPreviewPanel draws the combined difference preview and its confirm and
// cancel buttons. Nothing has been written at this point.
func (a *App) envPreviewPanel(c *ui.Context) {
	p := a.Env.Preview
	headerRight := func() {
		pill(c, fmt.Sprintf("%d 处将变更", p.Changes), colInfo, colInfoBg, colInfoBorder)
		if len(p.Blockers) > 0 {
			pill(c, fmt.Sprintf("%d 项阻止", len(p.Blockers)), colDanger, colDangerBg, colDangerBorder)
		}
	}
	nsSection(c, "split", tr("environment.preview.title"), nsLabel(
		"确认后按环境顺序写入网卡配置、分流路由与系统代理；写前保存完整组合快照与退出恢复记录；任一步失败只补偿本次已确认改变的项目，并保留外部改动。",
		"Confirming writes adapter settings, split routes and the system proxy in environment order; a full combined snapshot and exit-restore record are saved first. If a step fails, only items changed by this run are compensated and external changes are preserved."), headerRight, func() {
		ui.Column(c).Gap(3).Children(func() {
			for _, it := range p.Items {
				toolDataRow(c).PaddingY(5).Children(func() {
					envItemStatePill(c, it.State)
					longNameText(c, it.Label, "", bodySize, colText).Width(156)
					longNameText(c, it.Field, "", hintSize, colLabel).Width(78).FontWeight(weightHeading)
					longNameText(c, it.Action, "", hintSize, colTextMuted).Width(74)
					text := it.Have
					if it.Want != "" {
						text += " → " + it.Want
					}
					if it.Detail != "" {
						text += "（" + it.Detail + "）"
					}
					ui.Text(c, emptyDash(text)).Grow(1).MinWidth(0).Font(monoFont).FontSize(hintSize).TextColor(colText).Wrap()
				})
			}
		})
		if len(p.Blockers) > 0 {
			note(c, "阻止项（需先处理才能应用）："+strings.Join(p.Blockers, "；"))
		}
		ui.Row(c).Height(rowH + 6).Gap(8).AlignItems(ui.Center).Children(func() {
			primaryButton(c, tr("environment.confirm"), 110, a.envConfirmApply).Disabled(len(p.Blockers) > 0 || p.NoChange || a.busyNow() || a.ApplyBusy())
			button(c, tr("common.cancel"), 84, a.envCancelPreview)
			ui.Spacer(c).Grow(1)
			if p.NoChange && len(p.Blockers) == 0 {
				hint(c, "系统已符合该环境，无需写入。")
			}
		})
	})
}

// envReportPanel draws the last execution or exit report, item by item.
func (a *App) envReportPanel(c *ui.Context) {
	r := a.Env.Report
	headerRight := func() {
		switch r.Status {
		case environment.StatusVerified, environment.StatusExitVerified:
			pill(c, string(r.Status), colSuccess, colSuccessBg, colSuccessBorder)
		case environment.StatusPartial, environment.StatusExitPartial, environment.StatusDrift:
			pill(c, string(r.Status), colWarn, colWarnBg, colWarnBorder)
		case environment.StatusBlocked, environment.StatusCompensated:
			pill(c, string(r.Status), colDanger, colDangerBg, colDangerBorder)
		default:
			pill(c, string(r.Status), colInfo, colInfoBg, colInfoBorder)
		}
		quickChip(c, tr("environment.close_report"), false, func() { a.Env.ReportOpen = false })
	}
	nsSection(c, "history", nsLabel("执行报告", "Execution report"), "", headerRight, func() {
		if r.Err != nil {
			note(c, r.Err.Error())
		}
		if len(r.Items) == 0 {
			hint(c, "没有逐项结果。")
		}
		ui.Column(c).Gap(3).Children(func() {
			for _, it := range r.Items {
				toolDataRow(c).PaddingY(5).Children(func() {
					longNameText(c, it.Label, "", bodySize, colText).Width(156)
					longNameText(c, it.Field, "", hintSize, colLabel).Width(78).FontWeight(weightHeading)
					longNameText(c, it.Action, "", hintSize, colTextMuted).Width(74)
					outcome := emptyDash(it.Outcome)
					if it.Detail != "" {
						outcome += "（" + it.Detail + "）"
					}
					ui.Text(c, outcome).Grow(1).MinWidth(0).FontSize(hintSize).TextColor(colText).Wrap()
				})
			}
		})
		for _, w := range r.Warnings {
			note(c, "⚠ "+w)
		}
		if r.SnapshotID != "" {
			hint(c, "组合快照 ID："+r.SnapshotID)
		}
	})
}
