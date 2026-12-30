package ui

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

func fwChangeBanner(c *ui.Context, text string, bg, border, fg ui.Color) {
	ui.Column(c).PaddingX(10).PaddingY(7).Background(bg).Border(1, border).Radius(ctrlRadius).Children(func() {
		ui.Text(c, text).FontSize(bodySize - 1).TextColor(fg).Wrap()
	})
}

func (a *App) fwChangeBody(c *ui.Context, sess *fwChangeSession) {
	if sess.dlg != nil {
		sess.dlg.Error = sess.auxErr
		if sess.stage() == 0 && sess.currentIssue != nil {
			if issue := sess.currentIssue(); issue != "" && issue != fwPolicyChecking {
				sess.dlg.Error = issue
			} else if issue == fwPolicyChecking {
				sess.dlg.Error = ""
			}
		}
	}
	switch sess.stage() {
	case 1:
		a.fwChangeProgressBody(c, sess)
	case 2:
		a.fwChangeResultBody(c, sess)
	default:
		a.fwChangePreviewBody(c, sess)
	}
}

func (a *App) fwChangePreviewBody(c *ui.Context, sess *fwChangeSession) {
	p := sess.plan
	// 第一行只显示本次有变化的操作。版本、路径和恢复方式按需查看。
	ui.Row(c).AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
		nsIcon(c, "layers", 18, colAccent)
		fwSectionTitle(c, "变更清单")
		for _, stat := range []struct {
			name    string
			n, tone int
		}{
			{"新增", p.AddCount, trafficToneInfo}, {"修改", p.EditCount, trafficToneInfo},
			{"启用", p.EnableCount, trafficToneOK}, {"停用", p.DisableCount, trafficToneWarn},
			{"删除", p.DeleteCount, trafficToneDanger}, {"网络设置", p.SettingCount, trafficToneInfo},
			{"标签", p.TagCount, trafficToneInfo}, {"跳过", p.SkipCount, trafficToneNeutral},
		} {
			if stat.n != 0 {
				trafficPill(c, stat.name+" "+itoaUI(stat.n), stat.tone)
			}
		}
		ui.Spacer(c).Grow(1)
		nsAction(c, "info", "操作说明", func() { a.fwPreviewInfo(sess) }).Shrink(0)
	})
	if sess.origSnap != nil {
		fwCaption(c, "来源记录："+sess.origSnap.Name+"（"+fwHistTimeText(sess.origSnap.At)+"）")
	}
	if len(sess.req.Steps) == 1 && !p.NoDiff {
		st := sess.req.Steps[0]
		if r := st.After; r != nil && st.Kind == fw.Create && r.Action == fw.Allow && r.Enabled &&
			r.Direction == fw.Inbound && r.RemoteAddr != fw.Any && strings.HasPrefix(st.Group, "traffic-") {
			nic := strings.TrimPrefix(fwRuleIfaceSummary(*r, sess.frozenPolicy.Adapters), "VMware Network Adapter ")
			goal := "允许 "
			suffix := "其他来源的现有权限保持不变。"
			if st.Exclusive {
				goal, suffix = "仅允许 ", "其他来源将被阻止。"
			}
			fwPanel(c, func() {
				fwSectionTitle(c, goal+r.RemoteAddr+" 通过 "+nic+" 访问本机 "+r.Protocol+" "+r.LocalPort)
				fwCaption(c, "本机地址："+r.LocalAddr+"。"+suffix)
			})
		}
	}
	if sess.currentIssue != nil && sess.currentIssue() == fwPolicyChecking {
		fwCaption(c, fwPolicyChecking)
	}
	if sess.preloading {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Spinner(c).Size(14, 14)
			hint(c, "正在检查其他监听端口是否受影响…")
		})
	}
	if p.NoDiff {
		fwChangeBanner(c, "已符合目标，无需写入或创建快照。", colSuccessBg, colSuccessBorder, colSuccess)
	}
	if len(p.Blockers) != 0 {
		ui.Row(c).Gap(8).Padding(5, 12).AlignItems(ui.Center).Radius(ctrlRadius).Background(colDangerBg).Children(func() {
			nsIcon(c, "alert", 16, colDanger)
			msg := "确认已禁用，请先处理 " + itoaUI(len(p.Blockers)) + " 项问题"
			if len(p.Blockers) == 1 && len([]rune(p.Blockers[0])) <= 82 {
				msg = p.Blockers[0]
			}
			ui.Text(c, msg).FontSize(bodySize - 1).TextColor(colDanger).Grow(1).MinWidth(0).Wrap()
			nsAction(c, "right", "查看原因", func() { a.fwPreviewNotes("阻断原因", p.Blockers) }).Shrink(0)
		})
	}
	warnings := slices.Clone(sess.req.Warnings)
	if sess.listenerErr != "" {
		warnings = append(warnings, sess.listenerErr)
	}
	warnings = append(warnings, p.Warnings...)
	exclusive := 0
	for _, cf := range p.Conflicts {
		if cf.Kind == "existing_allow" {
			ui.Row(c.Key(cf.ID)).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, cf.Title).FontSize(bodySize - 1).TextColor(colLabel).Grow(1).MinWidth(0).Wrap()
				a.fwPreviewRelatedRules(c, cf.Rules)
			})
		} else if cf.Severity == fw.ConflictInfo {
			warnings = append(warnings, cf.Title+"："+cf.Detail)
		} else if cf.Kind == "exclusive" {
			exclusive++
		}
	}
	if len(warnings) > 0 {
		ui.Row(c).Padding(8, 12).Gap(8).AlignItems(ui.Center).Background(colWarnBg).Radius(ctrlRadius).Children(func() {
			nsIcon(c, "alert", 16, colWarn)
			warning := warnings[0]
			if len([]rune(warning)) > 80 {
				first, _, ok := strings.Cut(warning, "。")
				if ok && len([]rune(first)) <= 72 {
					warning = first + "。"
				}
			}
			ui.Text(c, warning).FontSize(bodySize - 1).TextColor(colWarn).Grow(1).MinWidth(0).Wrap()
			nsAction(c, "right", "风险提示（"+itoaUI(len(warnings))+"）", func() { a.fwPreviewNotes("风险提示", warnings) }).Shrink(0)
		})
	}
	if exclusive >= 2 {
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			fwSectionTitle(c, "批量设置其他来源")
			ui.Spacer(c).Grow(1)
			for _, choice := range []struct{ id, label string }{{"block_complement", "全部新增阻止规则"}, {"narrow_wide", "全部调整现有权限"}} {
				button(c, choice.label, 0, func() {
					for _, cf := range sess.plan.Conflicts {
						if cf.Kind != "exclusive" {
							continue
						}
						for _, opt := range cf.Options {
							if opt.ID == choice.id && !opt.Disabled {
								sess.choices[cf.ID] = opt.ID
							}
						}
					}
					sess.rebuild()
				})
			}
		})
	}
	for _, cf := range p.Conflicts {
		if cf.Severity != fw.ConflictInfo {
			a.fwChangeConflictCard(c, sess, cf)
		}
	}
	a.fwPreviewRows(c, sess)
	ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
		if len(sess.req.Steps) > 1 || sess.onlyExec {
			only := sess.onlyExec
			if ui.Checkbox(c, &only, "仅处理可执行项").FontSize(bodySize - 1).Changed() {
				sess.onlyExec = only
				sess.rebuild()
			}
			nsHelp(c, "仅处理可执行项", "排除不可执行或冲突未解决的项目。同组变更一起跳过，避免只执行一部分。")
		}
		ui.Spacer(c).Grow(1)
		if len(p.Steps) > 0 {
			nsIcon(c, "shield", 16, colTextMuted)
			if p.PureTags {
				hint(c, "仅保存本地标签")
			} else {
				hint(c, "写入前自动备份")
			}
		}
	})
}

func (a *App) fwPreviewNotes(title string, notes []string) {
	a.fwPush(fwDialog{Title: title, Width: 620, Cancel: "关闭", Body: func(c *ui.Context) {
		fwPanel(c, func() {
			for i, note := range notes {
				ui.Row(c).Gap(10).AlignItems(ui.Start).Children(func() {
					trafficPill(c, itoaUI(i+1), trafficToneNeutral)
					ui.Text(c, note).FontSize(bodySize - 1).TextColor(colText).Grow(1).MinWidth(0).Wrap()
				})
			}
		})
	}})
}

func (a *App) fwPreviewInfo(sess *fwChangeSession) {
	a.fwPush(fwDialog{Title: "操作说明", Width: 640, Cancel: "关闭", Body: func(c *ui.Context) {
		if len(sess.timings) > 0 {
			fwSectionTitle(c, "执行耗时")
			fwPanel(c, func() {
				for _, stage := range sess.timings {
					fwCaption(c, stage)
				}
			})
		}
		fwSectionTitle(c, "影响范围")
		fwPanel(c, func() {
			if sess.plan.PureTags {
				fwCaption(c, "只更新本地标签，保留 Windows 规则及其访问权限。“临时规则”标签没有自动到期时间。")
			} else {
				trafficKV(c, "流量方向", fwChangeStepDirs(sess.req.Steps))
				fwCaption(c, "仅修改清单列出的对象，保留其他同名规则、端口和网卡设置。相关步骤按组执行，标签按实际规则实例关联。")
			}
			if sess.req.ParentID != "" {
				trafficKV(c, "来源编号", sess.req.ParentID)
				if sess.origSnap != nil {
					trafficKV(c, "原记录状态", sess.origSnap.Status)
				}
			}
		})
		fwSectionTitle(c, "备份与恢复")
		fwPanel(c, func() {
			if sess.snapshotID != "" {
				trafficKV(c, "快照编号", sess.snapshotID)
			}
			trafficKV(c, "数据目录", nonEmptyUIString(sess.dir, "NetShift 数据目录"))
			fwCaption(c, "写入前自动备份受影响的规则、标签和网络设置。备份或写前检查失败时停止操作。")
			fwCaption(c, "写入失败时停止后续依赖步骤，回退已核实且未被外部改动的项目。可在“备份恢复”中查看记录和撤销操作。")
			fwCaption(c, "实时连接和访问事件不进入快照。标签保存失败可单独重试。")
		})
		fwSectionTitle(c, "策略依据")
		fwPanel(c, func() {
			if sess.req.Title != "" {
				trafficKV(c, "任务", sess.req.Title)
			}
			trafficKV(c, "策略版本", nonEmptyUIString(sess.req.PolicyVersion, "未设置"))
			trafficKV(c, "标签版本", nonEmptyUIString(sess.req.TagVersion, "未设置"))
			if sess.frozenPolicy.Device != "" {
				trafficKV(c, "设备标识", sess.frozenPolicy.Device)
			}
		})
	}})
}

func (a *App) fwPreviewRelatedRules(c *ui.Context, rules []fw.Rule) {
	nsAction(c, "layers", "查看规则（"+itoaUI(len(rules))+"）", func() {
		a.fwPush(fwDialog{Title: "涉及的现有规则", Width: 660, Cancel: "关闭", Body: func(c *ui.Context) {
			for _, r := range rules {
				fwPanel(c, func() { fwSectionTitle(c, r.Name); fwCaption(c, fw.ChangeRuleDetail(r)) })
			}
		}})
	}).Shrink(0)
}

func (a *App) fwChangeConflictCard(c *ui.Context, sess *fwChangeSession, cf fw.ChangeConflict) {
	tone, badge := trafficToneWarn, "待明确选择"
	switch {
	case cf.Resolved:
		tone, badge = trafficToneOK, "已选择方案"
	case cf.Severity == fw.ConflictBlocker:
		tone, badge = trafficToneDanger, "暂不可执行"
	case cf.Severity == fw.ConflictAck:
		tone, badge = trafficToneDanger, "高风险待确认"
	}
	_, _, border := trafficToneColors(tone)
	ui.Column(c.Key(cf.ID)).Gap(7).Padding(10, 14).Background(colSurface).Border(1, border).Radius(cardRadius).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			trafficPill(c, badge, tone)
			ui.Text(c, cf.Title).FontSize(bodySize - 1).FontWeight(weightHeading).TextColor(colText).Grow(1).MinWidth(0).Wrap()
			if len(cf.Rules) > 0 {
				a.fwPreviewRelatedRules(c, cf.Rules)
			}
		})
		if cf.Detail != "" {
			fwCaption(c, cf.Detail)
		}
		sel := sess.choices[cf.ID]
		if !cf.Resolved {
			sel = ""
		}
		for _, opt := range cf.Options {
			desc := opt.Description
			if opt.Disabled {
				desc = nonEmptyUIString(opt.Reason, "当前方案不可用")
			}
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				if ui.Radio(c, &sel, opt.ID, opt.Label).FontSize(bodySize - 1).Disabled(opt.Disabled).Changed() {
					sess.choices[cf.ID] = sel
					sess.rebuild()
				}
				if desc != "" && sel != opt.ID && !opt.Disabled {
					nsHelp(c, opt.Label, desc)
				}
			})
			if desc != "" && (sel == opt.ID || opt.Disabled) {
				ui.Row(c).PaddingStart(24).Children(func() {
					color := trafficToneFG(tone)
					if opt.Disabled {
						color = colTextMuted
					}
					ui.Text(c, desc).FontSize(hintSize).TextColor(color).Grow(1).MinWidth(0).Wrap()
				})
			}
		}
	})
}

func fwChangeDrawTags(c *ui.Context, tags []fw.Tag) {
	if len(tags) == 0 {
		ui.Text(c, "未标记").FontSize(hintSize).TextColor(colTextMuted)
		return
	}
	for _, t := range tags {
		col := colLabel
		if tc, ok := fwChangeTagsColor(t.Color); ok {
			col = tc
		}
		ui.Text(c, "● "+t.Name).FontSize(hintSize).TextColor(col)
	}
}

func onOff(b bool) string {
	if b {
		return "开启"
	}
	return "关闭"
}

func actionLabelUI(a string) string {
	switch strings.ToLower(strings.TrimSpace(a)) {
	case "allow":
		return "允许"
	case "block":
		return "阻止"
	default:
		return nonEmptyUIString(a, "未知")
	}
}

func fwChangeStepDirs(steps []fw.Step) string {
	seen := map[string]bool{}
	for _, s := range steps {
		if s.After != nil && s.After.Direction != "" {
			seen[s.After.Direction] = true
		} else if s.Before != nil && s.Before.Direction != "" {
			seen[s.Before.Direction] = true
		}
	}
	if seen[fw.Inbound] && seen[fw.Outbound] {
		return "入站与出站"
	}
	if seen[fw.Inbound] {
		return "入站"
	}
	if seen[fw.Outbound] {
		return "出站"
	}
	return "按所选对象"
}

// 3. 进度展示（写入期间固定显示步骤与已完成数）。
func (a *App) fwChangeProgressBody(c *ui.Context, sess *fwChangeSession) {
	if sess.progressTotal == 1 {
		ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Spinner(c).Size(16, 16)
			fwSectionTitle(c, sess.progressLabel)
		})
		if len(sess.execSteps) == 1 {
			st := sess.execSteps[0]
			if fwRenameOnly(st) {
				trafficKV(c, "新名称", st.After.Name)
			} else if r := st.After; r != nil && r.Direction == fw.Inbound && r.Enabled &&
				st.Kind == fw.Create && r.Action == fw.Allow && r.RemoteAddr != fw.Any {
				nic := strings.TrimPrefix(fwRuleIfaceSummary(*r, sess.frozenPolicy.Adapters), "VMware Network Adapter ")
				fwCaption(c, "允许 "+r.RemoteAddr+" 通过 "+nic+" 访问本机 "+r.Protocol+" "+r.LocalPort)
			}
		}
		return
	}
	fwCaption(c, "写入前会保存恢复快照。停止后续步骤时，已写入的修改仍会核对。")
	ratio := float64(0)
	if sess.progressTotal > 0 {
		ratio = float64(sess.progressDone) / float64(sess.progressTotal)
	}
	ui.Progress(c, ratio).Height(6)
	ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Spinner(c).Size(16, 16)
		ui.Text(c, "已处理 "+itoaUI(sess.progressDone)+" / "+itoaUI(sess.progressTotal)+" 项").FontSize(bodySize).FontFeatures("tnum").TextColor(colText)
	})
	ui.Text(c, sess.progressLabel).FontSize(bodySize - 1).TextColor(colAccent).Wrap()
	if sess.cancelRequested {
		fwChangeBanner(c, "已停止排队的步骤。正在核对已写入的修改，必要时撤销同组变更。", colWarnBg, colWarnBorder, colWarn)
	}
	ui.Column(c).Gap(6).Children(func() {
		for i, r := range sess.results {
			if r.Status != fw.ChangeNotRun {
				a.fwChangeResultRow(c, sess, i)
			}
		}
	})
}

func resultFlagsText(r fw.Result) string {
	var parts []string
	parts = append(parts, boolTextUI(r.Written, "已写入", "未写入"))
	if r.Verified {
		parts = append(parts, "已回读验证")
	}
	if r.Compensated {
		parts = append(parts, "已撤销")
	}
	if r.TagsVerified {
		parts = append(parts, "标签已验证")
	}
	return strings.Join(parts, "    ")
}

func boolTextUI(b bool, yes, no string) string {
	if b {
		return yes
	}
	return no
}

func (a *App) fwChangeActions(c *ui.Context, sess *fwChangeSession) {
	switch sess.stage() {
	case 1:
		if sess.progressTotal == 1 {
			if sess.progressLabel == "正在检查规则" && !sess.cancelRequested {
				button(c, "取消", fwButtonWidth("取消"), func() { a.fwChangeRequestStop(sess) }).Shrink(0)
			}
			return
		}
		button(c, "停止后续步骤", fwButtonWidth("停止后续步骤"), func() { a.fwChangeRequestStop(sess) }).Disabled(sess.cancelRequested || sess.auxRunning)
	case 0:
		bw := fwButtonWidth("返回修改", sess.confirmLabel())
		if len(a.fw.dialogs) > 1 {
			button(c, "返回修改", bw, func() { a.fwChangeBackToEditor(sess) }).Shrink(0)
		}
		disReason := sess.confirmDisabledReason()
		b := primaryButton(c, sess.confirmLabel(), bw, func() { a.fwChangeStartExecution(sess) }).Disabled(disReason != "").Shrink(0)
		if disReason != "" {
			nsTooltip(c, b, "确认暂不可用："+disReason)
		} else {
			nsTooltip(c, b, "确认后立即按计划执行；写入前自动保存并校验快照")
		}
	case 2:
		busy := sess.busy()
		bw := max(float32(80), 5*bodySize+8)
		restored := sess.restoredQuickChange()
		if sess.started && sess.execSnap.ID != "" && !restored {
			fwAction(c, "重新验证", bw, colLabel, func() { a.fwChangeReverify(sess) }).Disabled(busy)
		}
		if sess.hasTagFailures() {
			fwAction(c, "仅重试标签", bw, colAccent, func() { a.fwChangeRetryTags(sess) }).Disabled(busy || sess.execSnap.ID == "")
		}
		if sess.hasUnfinished() {
			button(c, "重试未完成项", fwButtonWidth("重试未完成项"), func() { a.fwChangeRetryItems(sess) }).Disabled(busy).Shrink(0)
		}
		if sess.started && sess.execSnap.ID != "" && !sess.plan.PureTags && !restored {
			nsTooltip(c, fwAction(c, "访问验证", bw, colLabel, func() {
				a.fwOpenEvidence(sess.execSnap.ID)
			}).Disabled(busy), "查看和录入实际访问记录")
		}
		if (!sess.started || restored) && len(a.fw.dialogs) > 1 {
			// 写前停止或整组回退时保留草稿。
			fwAction(c, "返回修改", bw, colLabel, a.fwPop).Disabled(busy)
			if !restored {
				return
			}
		}
		fwAction(c, "查看历史", bw, colLabel, func() {
			a.fwCloseAll()
			a.fwSelectTab(fwHistory)
		}).Disabled(busy)
	}
}
