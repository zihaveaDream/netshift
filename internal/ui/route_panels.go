package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/routing"
)

// routePlanPanel draws what 执行 will do. With a routing table read, every
// step is listed with what it is — the commands to run, and the networks
// that exist already, are direct, or whose default route stays — and the
// title says when the table was read; without one, the plan's plain commands
// are an estimate and the hint says 执行 re-reads the table first.
func (a *App) routePlanPanel(c *ui.Context) {
	title := "将执行的路由命令"
	if len(a.Route.Steps) > 0 {
		title = "将执行的路由变更（已核对路由表）"
	}
	headerRight := func() {
		if len(a.Route.Steps) > 0 && !a.Route.TableAt.IsZero() {
			pill(c, "路由表 "+a.Route.TableAt.Format("15:04:05"), colTextMuted, colSurfaceSubtle, colBorderSoft)
		}
		if len(a.Route.Preview) > 0 {
			quickChip(c, "复制命令", false, func() {
				copyWithNotice(c, strings.Join(a.Route.Preview, "\n"), nsLabel("路由命令", "Route commands"))
				a.setStatus("✓ 已复制路由命令到剪贴板")
			})
		}
	}
	nsSection(c, "flash", title, nsLabel("逐条列出将执行的命令与判断结果：运行中的命令、已存在或直连而跳过的条目及其原因；已核对路由表时标题会显示核对时间。", "Lists every command to run and the reason for each skipped or existing route; when the table was read, the title shows its timestamp."), headerRight, func() {
		if len(a.Route.Steps) > 0 {
			ui.Column(c).Gap(4).Children(func() {
				for _, s := range a.Route.Steps {
					a.routeStepRow(c, s, "")
				}
			})
			return
		}
		ui.Column(c).Padding(10).Gap(4).Background(colCodeBg).Radius(ctrlRadius).Children(func() {
			if len(a.Route.Preview) == 0 {
				ui.Text(c, "# 勾选或添加目标网段后将自动预览待执行的 route 命令").Font(monoFont).FontSize(hintSize).TextColor(colCodeMuted)
			} else {
				for _, line := range a.Route.Preview {
					ui.Text(c, "> "+line).Font(monoFont).FontSize(hintSize).TextColor(colCodeText).SingleLine()
				}
			}
		})
		if len(a.Route.Preview) > 0 {
			hint(c, "尚未读取路由表，以上为预估命令；执行时会先重新读取并核对，计划有变化时要求再次确认。")
		}
	})
}

// Checked plans use the panel surface, unlike the dark raw preview.
func (a *App) routeStepRow(c *ui.Context, s routing.Step, state string) {
	runs := s.Kind.Runs()
	ui.Row(c).Height(24).PaddingX(6).Gap(8).AlignItems(ui.Center).Children(func() {
		text := s.Command
		if !runs {
			text = routeStepName(s)
		}
		if runs {
			ui.Text(c, "> "+text).Font(monoFont).FontSize(hintSize).TextColor(colText).SingleLine()
		} else {
			ui.Text(c, text).Font(monoFont).FontSize(hintSize).TextColor(colTextMuted).SingleLine()
		}
		fg, bg, border := routeStepColors(s.Kind, state)
		label := s.Kind.String()
		if state != "" {
			label = s.Kind.String() + "  " + state
		}
		pill(c, label, fg, bg, border)
		note := s.Note
		if note != "" {
			ui.Text(c, note).FontSize(hintSize).TextColor(colTextMuted).SingleLine().Ellipsis("…").MinWidth(0)
		}
		if runs {
			ui.Spacer(c).Grow(1)
		}
	})
}

// routeStepName is the line of a step that runs nothing.
func routeStepName(s routing.Step) string {
	switch s.Kind {
	case routing.StepKeepDefault:
		return "默认路由"
	case routing.StepGone:
		return "默认路由 0.0.0.0/0"
	}
	return s.Target.CIDR()
}

// routeStepColors is the badge color of a step kind and, for a result, its
// state.
func routeStepColors(k routing.StepKind, state string) (fg, bg, border ui.Color) {
	switch state {
	case routing.StepFailed.String(), routing.StepUndoFailed.String():
		return colDanger, colDangerBg, colDangerBorder
	case routing.StepUndone.String():
		return colWarn, colWarnBg, colWarnBorder
	case routing.StepDone.String():
		return colSuccess, colSuccessBg, colSuccessBorder
	case routing.StepSkipped.String(), routing.StepPending.String():
		return colTextMuted, colSurfaceSubtle, colBorderSoft
	}
	switch k {
	case routing.StepAdd, routing.StepDeleteDefault, routing.StepRemoveAdded, routing.StepRestoreDefault:
		return colInfo, colInfoBg, colInfoBorder
	case routing.StepDirect, routing.StepExists, routing.StepGone:
		return colSuccess, colSuccessBg, colSuccessBorder
	}
	return colTextMuted, colSurfaceSubtle, colBorderSoft
}

// routePendingPanel is shown when the table changed after the preview: the
// plan below is the one for the table now, and 执行 becomes 确认执行.
func (a *App) routePendingPanel(c *ui.Context) {
	ui.Row(c).PaddingX(9).PaddingY(6).Gap(rowGap).AlignItems(ui.Center).
		Background(colWarnBg).Border(1, colWarnBorder).Radius(ctrlRadius).Children(func() {
		pill(c, "需重新确认", colWarn, colWarnBg, colWarnBorder)
		ui.Text(c, "路由表与预览时不一致，已按当前路由表重新生成上方计划；请核对后点击「确认执行」，或点「刷新预览」重新读取。").
			FontSize(hintSize).TextColor(colWarn).Grow(1)
		quickChip(c, "放弃变更", false, a.cancelRouteConfirm)
	})
}

// routeUndoConfirmPanel asks before undoing the last split route.
func (a *App) routeUndoConfirmPanel(c *ui.Context) {
	ui.Row(c).PaddingX(9).PaddingY(6).Gap(rowGap).AlignItems(ui.Center).
		Background(colDangerBg).Border(1, colDangerBorder).Radius(ctrlRadius).Children(func() {
		pill(c, "确认撤销", colDanger, colDangerBg, colDangerBorder)
		ui.Text(c, "撤销上次分流："+undoRecordSummary(a.Route.Undo)+"；每一步都会回读确认，外部改动过的路由会保留。").
			FontSize(hintSize).TextColor(colDanger).Grow(1)
		dangerChip(c, "确认撤销", a.busyNow(), a.undoRouteConfirmed)
		quickChip(c, "取消", false, a.cancelUndoRoute)
	})
}

// routeResultPanel is the last run's outcome: the adapter, the status, and
// every step with what the readback or the undo found, then the last undo's
// steps and a log write that failed; the raw commands and output are on the
// manager tab.
func (a *App) routeResultPanel(c *ui.Context) {
	run := a.Route.Last
	if run == nil {
		return
	}
	title := "上次执行结果"
	if run.Plan.Adapter != "" {
		title = "上次执行结果（网卡 [" + run.Plan.Adapter + "]）"
	}
	headerRight := func() {
		fg, bg, border := colTextMuted, colSurfaceSubtle, colBorderSoft
		switch run.Status {
		case routing.StatusVerified:
			fg, bg, border = colSuccess, colSuccessBg, colSuccessBorder
		case routing.StatusCompensated, routing.StatusDrift:
			fg, bg, border = colWarn, colWarnBg, colWarnBorder
		case routing.StatusPartial, routing.StatusBlocked, routing.StatusReadFailed:
			fg, bg, border = colDanger, colDangerBg, colDangerBorder
		}
		pill(c, run.Status.String(), fg, bg, border)
		if !run.FinishedAt.IsZero() {
			pill(c, run.FinishedAt.Format("15:04:05"), colTextMuted, colSurfaceSubtle, colBorderSoft)
		}
		quickChip(c, "查看原始输出", false, func() { a.Route.Tab = 1 })
	}
	nsSection(c, "check", title, nsLabel("逐条列出本次执行的命令、类型与回读结果；失败步骤、补偿动作和未写回的路由都会在这里显示。", "Lists each command, its kind and read-back result; failed steps, compensation and routes not written back are shown here."), headerRight, func() {
		if run.Err != nil {
			hint(c, run.Err.Error())
		}
		if len(run.LostRoutes()) > 0 {
			hint(c, "随删除消失、未自动写回的路由："+strings.Join(routeEntryNames(run.LostRoutes()), "、")+"，请到「IPv4 路由表管理」核对")
		}
		if len(run.Steps) == 0 {
			return
		}
		ui.Column(c).Gap(4).Children(func() {
			for _, s := range run.Steps {
				if s.Step.Kind == routing.StepKeepDefault || s.Step.Kind == routing.StepGone {
					continue
				}
				a.routeResultRow(c, s)
			}
		})
	})
}

// routeLogErrPanel is the line that reports a log write that failed, apart
// from the run's outcome.
func (a *App) routeLogErrPanel(c *ui.Context) {
	if a.Route.LogErr == nil {
		return
	}
	ui.Row(c).PaddingX(9).PaddingY(5).Background(colWarnBg).Border(1, colWarnBorder).Radius(ctrlRadius).
		AlignItems(ui.Center).Children(func() {
		ui.Text(c, "操作日志写入失败（路由变更结果以上方为准）："+a.Route.LogErr.Error()).FontSize(hintSize).TextColor(colWarn)
	})
}

// routeEntryNames is "dest/mask 经 gw" of each route.
func routeEntryNames(entries []routing.RouteEntry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, strings.TrimSpace(e.Dest)+"/"+strings.TrimSpace(e.Mask)+" 经 "+strings.TrimSpace(e.Gateway))
	}
	return out
}

// routeUndoResultPanel is the last 撤销's outcome.
func (a *App) routeUndoResultPanel(c *ui.Context) {
	run := a.Route.LastUndo
	if run == nil {
		return
	}
	headerRight := func() {
		fg, bg, border := colSuccess, colSuccessBg, colSuccessBorder
		switch run.Status {
		case routing.StatusPartial, routing.StatusReadFailed:
			fg, bg, border = colDanger, colDangerBg, colDangerBorder
		case routing.StatusUndetermined:
			fg, bg, border = colWarn, colWarnBg, colWarnBorder
		}
		pill(c, run.Status.String(), fg, bg, border)
		if !run.FinishedAt.IsZero() {
			pill(c, run.FinishedAt.Format("15:04:05"), colTextMuted, colSurfaceSubtle, colBorderSoft)
		}
	}
	nsSection(c, "undo", "上次撤销结果", nsLabel("逐条列出上次撤销的执行结果与回读状态；部分完成时会保留剩余条目。", "Lists each undo step and read-back state; remaining items stay when the undo is partial."), headerRight, func() {
		if run.Err != nil {
			hint(c, run.Err.Error())
		}
		if len(run.Steps) == 0 {
			return
		}
		ui.Column(c).Gap(4).Children(func() {
			for _, s := range run.Steps {
				a.routeResultRow(c, s)
			}
		})
	})
}

// routeResultRow is one step of the result: the command, the kind and state
// badge, and what the readback found, then how it was undone.
func (a *App) routeResultRow(c *ui.Context, s routing.StepRun) {
	ui.Row(c).Height(24).PaddingX(6).Gap(8).AlignItems(ui.Center).Children(func() {
		text := s.Step.Command
		if text == "" {
			text = routeStepName(s.Step)
		}
		ui.Text(c, "> "+text).Font(monoFont).FontSize(hintSize).TextColor(colText).SingleLine().Ellipsis("…").MinWidth(0)
		fg, bg, border := routeStepColors(s.Step.Kind, s.State.String())
		pill(c, s.Step.Kind.String()+"  "+s.State.String(), fg, bg, border)
		detail := routeResultDetail(s)
		if detail != "" {
			ui.Text(c, detail).FontSize(hintSize).TextColor(colTextMuted).SingleLine().Ellipsis("…").MinWidth(0)
		}
	})
	if s.Undo != nil && s.Undo.Command != "" {
		ui.Row(c).Height(22).PaddingX(6).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "撤销 > "+s.Undo.Command).Font(monoFont).FontSize(hintSize).TextColor(colTextMuted).SingleLine().Ellipsis("…").MinWidth(0)
			pill(c, "撤销"+map[bool]string{true: "已回读确认", false: "未确认"}[s.Undo.Verified], colWarn, colWarnBg, colWarnBorder)
		})
	}
}

// routeResultDetail is what a step's result says beyond its state.
func routeResultDetail(s routing.StepRun) string {
	parts := make([]string, 0, 3)
	if s.Err != nil {
		parts = append(parts, s.Err.Error())
	}
	if s.Note != "" {
		parts = append(parts, s.Note)
	}
	if s.Undo != nil && s.Undo.Note != "" {
		parts = append(parts, "撤销："+s.Undo.Note)
	}
	return strings.Join(parts, " ")
}

// routeUndoSummary is the 撤销上次分流 chip's tooltip text.
func (a *App) routeUndoSummary() string {
	if a.Route.Undo == nil {
		return ""
	}
	return undoRecordSummary(a.Route.Undo) + "（" + a.Route.Undo.At.Format("2006-01-02 15:04:05") + "）"
}

// routeTableAtText is when the manager tab's table was read.
func routeTableAtText(at time.Time) string {
	if at.IsZero() {
		return "尚未读取"
	}
	return at.Format("15:04:05")
}

// routeInterfaceLabel is the 网卡 / 接口 column of a table row: the adapter
// holding the interface address, with the address; a persistent row names no
// interface.
func (a *App) routeInterfaceLabel(e routing.RouteEntry) string {
	iface := strings.TrimSpace(e.Interface)
	if iface == "" {
		return "-"
	}
	if name := a.routeAdapterFor(iface); name != "" {
		return fmt.Sprintf("%s (%s [%d])", name, iface, a.routeInterfaceIndex(iface))
	}
	return iface
}

// routeInterfaceIndex is the interface index of an interface address.
func (a *App) routeInterfaceIndex(iface string) int {
	for _, la := range a.routeLocalAddresses() {
		if la.IP == strings.TrimSpace(iface) {
			return la.IfIndex
		}
	}
	return 0
}

// routeEntryLabel is "dest/mask via gw" of a table row, for messages.
func routeEntryLabel(e routing.RouteEntry) string {
	return fmt.Sprintf("%s/%s 经 %s", e.Dest, e.Mask, e.Gateway)
}
