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
				button(c, tr("environment.new"), 96, a.envStartNew).Disabled(a.busyNow() || a.ApplyBusy())
			}
			button(c, tr("common.refresh"), 80, a.envRefresh).Disabled(a.busyNow() || a.ApplyBusy())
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
				ui.Text(c, rec.EnvironmentName).Width(180).FontSize(bodySize).FontWeight(weightHeading).TextColor(colText).SingleLine()
				ui.Text(c, rec.Summary()).Grow(1).FontSize(hintSize).TextColor(colTextMuted).SingleLine()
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
			hint(c, nsLabel("暂无网络环境", "No environments yet"))
			return
		}
		ui.Column(c).Gap(4).Children(func() {
			for _, env := range a.Env.Envs {
				env := env
				selected := a.Env.Selected == env.ID
				active := a.envActiveOf(env.ID) != nil
				row := ui.Row(c).Height(rowH).PaddingX(6).Gap(6).AlignItems(ui.Center)
				if selected {
					row = row.Background(colSurfaceSubtle).Radius(ctrlRadius)
				}
				row.Children(func() {
					ui.Text(c, env.Name).Width(180).FontSize(bodySize).FontWeight(weightHeading).TextColor(colText).SingleLine()
					if selected {
						pill(c, "已选", colInfo, colInfoBg, colInfoBorder)
					}
					if active {
						pill(c, "活动中", colSuccess, colSuccessBg, colSuccessBorder)
					}
					ui.Text(c, env.Summary()).Grow(1).FontSize(hintSize).TextColor(colTextMuted).SingleLine()
					button(c, tr("environment.select"), 56, func() {
						a.Env.Selected = env.ID
						a.Env.DeleteArmed = ""
					})
					button(c, tr("environment.load"), 60, func() {
						a.Env.Selected = env.ID
						a.Env.DeleteArmed = ""
						a.envPreviewByID(env.ID)
					}).Disabled(a.busyNow() || a.ApplyBusy())
					button(c, tr("environment.edit"), 60, func() {
						a.Env.Selected = env.ID
						a.envEditSelected()
					}).Disabled(a.busyNow() || a.ApplyBusy())
					button(c, tr("environment.copy"), 60, func() {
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
		formRow(c, "名称:", func() {
			textField(c, &d.Name, 240).Placeholder("如 客户现场")
			ui.Text(c, "备注:").Width(42).FontSize(bodySize).TextColor(colLabel).SingleLine()
			textField(c, &d.Note, 0).Grow(1).Placeholder("地点、用途等说明")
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
			primaryButton(c, tr("environment.save"), 104, a.envSaveDraft).Disabled(a.busyNow())
			nsHelp(c, tr("environment.save"), nsLabel(
				"保存只写入 environments.json，不修改任何系统设置。",
				"Saving writes only environments.json and does not change any system settings."))
			button(c, tr("environment.discard"), 96, a.envCancelEdit)
			ui.Spacer(c).Grow(1)
		})
	})
}

// envDraftAdapterRow draws one adapter's role and preset fields.
func (a *App) envDraftAdapterRow(c *ui.Context, i int) {
	da := &a.Env.Draft.Adapters[i]
	ui.Column(c).Gap(4).Padding(8).Background(colSurfaceSubtle).Border(1, colBorderSoft).Radius(ctrlRadius).Children(func() {
		ui.Row(c).Height(rowH).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, da.Name).FontSize(bodySize).FontWeight(weightHeading).TextColor(colText).SingleLine().MinWidth(0).Ellipsis("…").Tooltip(da.Name)
			if da.GUID != "" {
				nsHelp(c, da.Name+nsLabel("标识", " ID"), "GUID: "+da.GUID)
			}
			if da.Absent {
				pill(c, "当前系统未找到该 GUID", colWarn, colWarnBg, colWarnBorder)
			}
			ui.Spacer(c).Grow(1)
			ui.Text(c, "角色:").Width(38).FontSize(bodySize).TextColor(colLabel).SingleLine()
			textField(c, &da.Role, 130).Placeholder("如 业务网卡").Tooltip("可填写业务网卡、互联网出口或备用等角色")
		})
		formRow(c, "地址:", func() {
			ui.Select(c, &da.AddressAction, envActionLabels).Width(96).Height(rowH - 2).FontSize(bodySize)
			if envActionOfLabel(da.AddressAction) == environment.ActionApply {
				ui.Select(c, &da.AddressMode, envAddrLabels).Width(140).Height(rowH - 2).FontSize(bodySize)
				if envOptionKey(envAddrLabels, envAddrModes, da.AddressMode) == environment.ModeStatic {
					textField(c, &da.AddressIP, 150).Placeholder("IP，多个用逗号分隔")
					textField(c, &da.AddressMask, 150).Placeholder("掩码，多个用逗号分隔")
					textField(c, &da.AddressGW, 0).Grow(1).Placeholder("网关，多个用逗号分隔，可写 网关:跃点")
				}
			}
		})
		formRow(c, "DNS:", func() {
			ui.Select(c, &da.DNSAction, envActionLabels).Width(96).Height(rowH - 2).FontSize(bodySize)
			if envActionOfLabel(da.DNSAction) == environment.ActionApply {
				ui.Select(c, &da.DNSMode, envDNSLabels).Width(110).Height(rowH - 2).FontSize(bodySize)
				if envOptionKey(envDNSLabels, envDNSModes, da.DNSMode) == environment.ModeManual {
					textField(c, &da.DNSServers, 0).Grow(1).Placeholder("DNS 服务器，多个用逗号分隔")
				}
			}
		})
		formRow(c, "跃点:", func() {
			ui.Select(c, &da.MetricAction, envActionLabels).Width(96).Height(rowH - 2).FontSize(bodySize)
			if envActionOfLabel(da.MetricAction) == environment.ActionApply {
				ui.Select(c, &da.MetricMode, envMetricLabels).Width(96).Height(rowH - 2).FontSize(bodySize)
				if envOptionKey(envMetricLabels, envMetricModes, da.MetricMode) == environment.ModeManual {
					textField(c, &da.MetricValue, 80).Placeholder("1..9999")
				}
			}
		})
	})
}

// envDraftRoutesRow draws the optional split routing fields.
func (a *App) envDraftRoutesRow(c *ui.Context, d *envDraft) {
	formRow(c, "分流路由:", func() {
		ui.Select(c, &d.RoutesAction, envActionLabels).Width(96).Height(rowH - 2).FontSize(bodySize)
		if envActionOfLabel(d.RoutesAction) == environment.ActionKeep {
			hint(c, "保持当前路由表，不改动也不在退出时恢复")
			return
		}
		if envActionOfLabel(d.RoutesAction) == environment.ActionApply {
			options := make([]string, 0, len(d.Adapters))
			for _, da := range d.Adapters {
				if da.GUID != "" {
					options = append(options, da.GUID)
				}
			}
			if len(options) == 0 {
				options = []string{"（无网卡）"}
			}
			ui.Text(c, "经网卡 GUID:").FontSize(hintSize).TextColor(colLabel).SingleLine()
			ui.Select(c, &d.RoutesAdapter, options).Width(300).Height(rowH - 2).FontSize(hintSize)
			textField(c, &d.RoutesGateway, 150).Placeholder("下一跳网关")
			ui.Checkbox(c, &d.RoutesPersist, "永久路由").FontSize(hintSize)
			ui.Checkbox(c, &d.RoutesDelete, "删除该网关默认路由").FontSize(hintSize)
		} else {
			hint(c, "恢复原值：撤销本环境此前添加的分流路由")
		}
	})
	if envActionOfLabel(d.RoutesAction) == environment.ActionApply {
		formRow(c, "路由目标:", func() {
			monoField(c, &d.RoutesTargets, 0).Grow(1).Placeholder("每行一个：172.16.0.0/12 或 172.16.0.0 255.240.0.0，可加 直连")
		})
	}
}

// envDraftProxyRow draws the optional system proxy fields. Scope selects
// user WinINet, machine WinHTTP or both; PAC is configuration text only.
func (a *App) envDraftProxyRow(c *ui.Context, d *envDraft) {
	formRow(c, "系统代理:", func() {
		ui.Select(c, &d.ProxyAction, envActionLabels).Width(96).Height(rowH - 2).FontSize(bodySize)
		switch envActionOfLabel(d.ProxyAction) {
		case environment.ActionKeep:
			hint(c, "保持当前系统代理，不改动也不在退出时恢复")
		case environment.ActionRestore:
			hint(c, "恢复原值：把系统代理设回首用前记录的原值（按当前账户校验）")
		default:
			if d.ProxyScope == "" || !stringInSlice(d.ProxyScope, envProxyScopeLabels) {
				d.ProxyScope = envProxyScopeLabels[0]
			}
			ui.Select(c, &d.ProxyScope, envProxyScopeLabels).Width(190).Height(rowH - 2).FontSize(hintSize)
			ui.Checkbox(c, &d.ProxyEnabled, "启用").FontSize(hintSize)
			if d.ProxyEnabled {
				textField(c, &d.ProxyServer, 190).Placeholder("代理服务器，如 127.0.0.1:7890（不含口令）")
				textField(c, &d.ProxyOverride, 0).Grow(1).Placeholder("例外列表，如 localhost;127.*;<local>")
			}
		}
	})
	if envActionOfLabel(d.ProxyAction) == environment.ActionApply {
		formRow(c, "代理 PAC:", func() {
			textField(c, &d.ProxyPAC, 0).Grow(1).Placeholder("仅配置文本，不下载执行；WinHTTP 不支持 PAC，不能含口令或带凭据 URL")
		})
	}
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
				ui.Row(c).MinHeight(22).Gap(6).AlignItems(ui.Center).Children(func() {
					envItemStatePill(c, it.State)
					ui.Text(c, it.Label).Width(170).FontSize(hintSize).TextColor(colText).SingleLine()
					ui.Text(c, it.Field).Width(64).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel).SingleLine()
					ui.Text(c, it.Action).Width(60).FontSize(hintSize).TextColor(colTextMuted).SingleLine()
					text := it.Have
					if it.Want != "" {
						text += " → " + it.Want
					}
					if it.Detail != "" {
						text += "（" + it.Detail + "）"
					}
					ui.Text(c, emptyDash(text)).Grow(1).FontSize(hintSize).TextColor(colText).SingleLine()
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
		pill(c, string(r.Status), colInfo, colInfoBg, colInfoBorder)
		quickChip(c, tr("environment.close_report"), false, func() { a.Env.ReportOpen = false })
	}
	title := "执行报告"
	if r.Err != nil {
		title = "执行报告 — " + r.Err.Error()
	}
	nsSection(c, "history", title, "", headerRight, func() {
		if len(r.Items) == 0 {
			hint(c, "没有逐项结果。")
		}
		ui.Column(c).Gap(3).Children(func() {
			for _, it := range r.Items {
				ui.Row(c).MinHeight(22).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, it.Label).Width(170).FontSize(hintSize).TextColor(colText).SingleLine()
					ui.Text(c, it.Field).Width(64).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel).SingleLine()
					ui.Text(c, it.Action).Width(60).FontSize(hintSize).TextColor(colTextMuted).SingleLine()
					outcome := emptyDash(it.Outcome)
					if it.Detail != "" {
						outcome += "（" + it.Detail + "）"
					}
					ui.Text(c, outcome).Grow(1).FontSize(hintSize).TextColor(colText).SingleLine()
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
