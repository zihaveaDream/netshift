package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

func (s *fwChangeSession) busy() bool {
	return s.running || s.auxRunning || s.retrying
}

func (s *fwChangeSession) hasUnfinished() bool {
	if s.preWriteErr != "" {
		return true
	}
	for _, r := range s.results {
		if r.Compensated || (!r.Verified && r.Status != fw.ChangeWrittenNA && r.Status != fw.ChangeUnchanged &&
			r.Status != fw.ChangeTagOK && r.Status != fw.ChangeTagFail) {
			return true
		}
	}
	return false
}

func (st fwChangeResultStats) labels() []string {
	var out []string
	for _, item := range []struct {
		name string
		n    int
	}{
		{"待恢复", st.PendingRecover}, {"失败", st.Failed}, {"标签失败", st.TagFailed},
		{"待验证", st.Unverified}, {"未执行", st.NotRun}, {"无需修改", st.Skipped}, {"未确认生效", st.WrittenNA},
		{"已撤销", st.Compensated}, {"已验证", st.Verified},
	} {
		if item.n > 0 {
			out = append(out, fmt.Sprintf("%s %d 项", item.name, item.n))
		}
	}
	return out
}

// 先展示需用户处理的项目。每组内沿用实际执行顺序，不调整快照及重试使用的下标。
func (s *fwChangeSession) resultAt(i int) (*fw.Step, string, int) {
	r := s.results[i]
	var step *fw.Step
	if i < len(s.execSteps) && s.execSteps[i].ID == r.StepID {
		step = &s.execSteps[i]
	} else {
		step = s.findStepByID(r.StepID)
	}
	switch {
	case r.Compensated:
		return step, "已撤销本次修改", trafficToneInfo
	case r.Status == fw.ChangeApplyFail || r.Status == fw.ChangePendingRec || r.Status == fw.ChangeTagFail:
		return step, r.Status, trafficToneDanger
	case r.Status == fw.ChangeVerifTO:
		return step, "验证超时", trafficToneWarn
	case r.Status == fw.ChangeWrittenNA:
		return step, "已写入，未确认生效", trafficToneWarn
	case r.Status == fw.ChangeNotRun || r.Status == fw.ChangeUnchanged:
		return step, r.Status, trafficToneWarn
	case step != nil && (step.ChangeTags || step.Kind == fw.Labels) && !r.TagsVerified:
		return step, "标签未验证", trafficToneWarn
	case r.Verified || r.Status == fw.ChangeTagOK && r.TagsVerified:
		return step, nonEmptyUIString(r.Status, "已验证"), trafficToneOK
	default:
		return step, "未验证", trafficToneWarn
	}
}

func (s *fwChangeSession) resultOrder() []int {
	var pending, complete []int
	for i := range s.results {
		_, _, tone := s.resultAt(i)
		if tone == trafficToneDanger || tone == trafficToneWarn {
			pending = append(pending, i)
		} else {
			complete = append(complete, i)
		}
	}
	return append(pending, complete...)
}

func fwResultObject(step *fw.Step, i int) string {
	if step != nil {
		if step.Kind == fw.Create && step.After != nil && strings.HasPrefix(step.Group, "traffic-") {
			r := step.After
			family := trafficIPFamilyOf(strings.Split(r.LocalAddr, ",")[0])
			if r.Action == fw.Allow && r.RemoteAddr != fw.Any {
				return "允许 " + r.RemoteAddr
			}
			if r.Action == fw.Block && r.RemoteAddr != fw.Any {
				return "阻止其他 " + family + " 来源"
			}
		}
		return fwHistStepTitle(*step)
	}
	return fmt.Sprintf("第 %d 项", i+1)
}

const (
	fwResultKindW    = 62
	fwResultStateW   = 148
	fwResultActionsW = 150
	fwResultPageSize = 50
)

func (s *fwChangeSession) restoredQuickChange() bool {
	if len(s.results) == 0 || len(s.results) != len(s.execSteps) || len(s.req.Steps) == 0 {
		return false
	}
	restored := false
	for i, r := range s.results {
		if !strings.HasPrefix(s.execSteps[i].Group, "traffic-") {
			return false
		}
		switch {
		case r.Compensated:
			restored = true
		case !r.Written && (r.Status == fw.ChangeNotRun || r.Status == fw.ChangeApplyFail || r.Status == fw.ChangeUnchanged):
		default:
			return false
		}
	}
	return restored
}

func (s *fwChangeSession) failureReason() string {
	if s.firstIssue != "" && s.stats().Compensated > 0 {
		return s.firstIssue
	}
	for _, r := range s.results {
		switch r.Status {
		case fw.ChangeApplyFail, fw.ChangeVerifTO, fw.ChangePendingRec, fw.ChangeWrittenNA, fw.ChangeTagFail:
			if r.Problem != "" {
				return r.Problem
			}
		}
	}
	return ""
}

func (a *App) fwChangeResultBody(c *ui.Context, s *fwChangeSession) {
	st := s.stats()
	reason := s.failureReason()
	switch {
	case s.preWriteErr != "":
		fwChangeBanner(c, "未修改："+s.preWriteErr, colWarnBg, colWarnBorder, colWarn)
	case s.cancelled:
		fwChangeBanner(c, "已取消后续步骤，已开始的项目见下方结果。", colWarnBg, colWarnBorder, colWarn)
	case len(s.results) == 0:
		fwChangeBanner(c, "尚未取得回读结果，请查看历史。", colWarnBg, colWarnBorder, colWarn)
	case s.restoredQuickChange():
		fwChangeBanner(c, "配置未成功，已恢复原有设置。", colWarnBg, colWarnBorder, colWarn)
	case st.PendingRecover > 0:
		fwChangeBanner(c, "部分修改尚未恢复，请查看原因。", colDangerBg, colDangerBorder, colDanger)
	case st.Compensated > 0:
		fwChangeBanner(c, "部分修改已撤销，其他项目的结果见下表。", colWarnBg, colWarnBorder, colWarn)
	case st.Verified == 1 && len(s.execSteps) == 1 && st.TagFailed == 0 && strings.HasPrefix(s.execSteps[0].Group, "traffic-add-"):
		fwChangeBanner(c, "已添加允许规则，实际连接尚未验证。", colSuccessBg, colSuccessBorder, colSuccess)
	}
	if reason != "" && s.preWriteErr == "" {
		brief, _, _ := strings.Cut(reason, "；")
		if len([]rune(brief)) > 90 {
			brief = "请打开对应项目查看完整原因。"
		}
		fwCaption(c, "原因："+brief)
	}
	ui.Row(c).Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
		for _, label := range st.labels() {
			tone := trafficToneWarn
			switch {
			case strings.Contains(label, "失败") || strings.HasPrefix(label, "待恢复"):
				tone = trafficToneDanger
			case strings.HasPrefix(label, "已验证"):
				tone = trafficToneOK
			case strings.HasPrefix(label, "已撤销"):
				tone = trafficToneInfo
			}
			trafficPill(c, label, tone)
		}
		ui.Spacer(c).Grow(1)
		nsAction(c, "info", "操作说明", func() { a.fwPreviewInfo(s) }).Shrink(0)
	})
	if s.snapErr != "" {
		fwChangeBanner(c, "快照更新失败："+s.snapErr, colDangerBg, colDangerBorder, colDanger)
	}
	if s.undoMarkErr != "" {
		fwChangeBanner(c, "撤销记录更新失败："+s.undoMarkErr, colWarnBg, colWarnBorder, colWarn)
	}
	if s.tagNote != "" {
		fwCaption(c, s.tagNote)
	}
	if s.busy() {
		fwCaption(c, boolOnOff(s.retrying, "正在重新分析未完成项…", "正在核实结果…"))
	}
	order := s.resultOrder()
	if len(order) == 0 {
		return
	}
	pages := (len(order) + fwResultPageSize - 1) / fwResultPageSize
	s.resultPage = min(s.resultPage, pages-1)
	if pages > 1 {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			fwSectionTitle(c, "处理结果")
			ui.Spacer(c).Grow(1)
			fwAction(c, "上页", 56, colLabel, func() { s.resultPage-- }).Disabled(s.resultPage == 0)
			fwCaption(c, fmt.Sprintf("%d / %d", s.resultPage+1, pages))
			fwAction(c, "下页", 56, colLabel, func() { s.resultPage++ }).Disabled(s.resultPage+1 == pages)
		})
	}
	ui.Column(c).Shrink(0).Radius(cardRadius).Clip().Background(colSurface).Border(1, colBorderSoft).Children(func() {
		ui.Row(c).Padding(7, 10).Gap(8).AlignItems(ui.Center).Background(colSurfaceSubtle).Children(func() {
			ui.Text(c, "对象").FontSize(hintSize).TextColor(colLabel).Grow(1).MinWidth(0)
			fwText(c, "变更", fwResultKindW, false)
			fwText(c, "处理结果", fwResultStateW, false)
			fwText(c, "操作", fwResultActionsW, false)
		})
		start := s.resultPage * fwResultPageSize
		for _, i := range order[start:min(start+fwResultPageSize, len(order))] {
			a.fwChangeResultRow(c, s, i)
		}
	})
	if s.started && s.execSnap.ID != "" && !s.plan.PureTags && !s.restoredQuickChange() {
		fwCaption(c, "策略回读和实际访问分开记录，可在「访问验证」中查看实测结果。")
	}
}

func (a *App) fwChangeResultRow(c *ui.Context, s *fwChangeSession, i int) {
	step, label, tone := s.resultAt(i)
	r := s.results[i]
	name := fwResultObject(step, i)
	op := "—"
	if step != nil {
		op, _ = fwPreviewOperation(step.Kind)
	}
	ui.Row(c.Key(i)).MinHeight(rowH+8).PaddingX(10).Gap(8).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(colBorderSoft).Children(func() {
		nsTooltip(c, ui.Text(c, name).FontSize(bodySize).TextColor(colText).SingleLine().Ellipsis("…").Grow(1).MinWidth(0), name)
		fwText(c, op, fwResultKindW, false)
		nsTooltip(c, ui.Text(c, label).Width(fwResultStateW).Shrink(0).Wrap().FontSize(bodySize).TextAlign(ui.Center).TextColor(trafficToneFG(tone)), strings.TrimSpace(label+"\n"+r.Problem))
		if s.running {
			return
		}
		fwActionRow(c, fwResultActionsW, 2, func(bw float32) {
			if r.Status == fw.ChangeVerifTO {
				nsTooltip(c, fwAction(c, "重新验证", bw, colAccent, func() { a.fwChangeReverify(s) }).Disabled(s.busy() || s.execSnap.ID == ""),
					"重新核实本次操作中已写入或超时的项目")
			} else {
				ui.Box(c).Width(bw).Shrink(0)
			}
			action := boolOnOff(r.Problem != "" && (r.Compensated || tone == trafficToneDanger || tone == trafficToneWarn), "查看原因", "详情")
			fwAction(c, action, bw, colAccent, func() { a.fwResultDetail(step, name, op, label, r) }).Disabled(s.busy())
		})
	})
}

func (a *App) fwResultDetail(step *fw.Step, name, op, label string, r fw.Result) {
	a.fwPush(fwDialog{Title: "处理详情", Width: 650, Cancel: "关闭", Body: func(c *ui.Context) {
		fwSectionTitle(c, name)
		fwPanel(c, func() {
			trafficKV(c, "操作", op)
			trafficKV(c, "处理结果", label)
			if r.Problem != "" {
				trafficKV(c, "说明", r.Problem)
			}
			if !r.At.IsZero() {
				trafficKV(c, "回读时间", trafficFullTime(r.At))
			}
			trafficKV(c, "执行依据", resultFlagsText(r))
			if step != nil && step.Reason != "" {
				trafficKV(c, "操作原因", step.Reason)
			}
			if step != nil && step.After != nil && r.Rule == nil {
				trafficKV(c, "原计划", fw.ChangeRuleDetail(*step.After))
			}
			if r.Rule != nil {
				trafficKV(c, "回读规则", fw.ChangeRuleDetail(*r.Rule))
			}
			if p := r.Profile; p != nil {
				trafficKV(c, fwRuleProfileShort(p.Name)+"网络", "防护"+onOff(p.Enabled)+"，默认入站"+actionLabelUI(p.DefaultInbound)+"，默认出站"+actionLabelUI(p.DefaultOutbound))
			}
			if r.TagsVerified || len(r.Tags) > 0 {
				trafficKV(c, "回读标签", fwChangeTagsText(r.Tags))
			}
		})
	}})
}
