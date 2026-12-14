package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"netshift/internal/configsvc"
	"netshift/internal/netdiag"
)

// applyDialogs draws the apply path's dialogs over the main window: the
// legacy IP conflict prompt (Conflict.DialogOpen, kept for callers that
// still set it) and the change preview that every apply goes through.
func (a *App) applyDialogs(c *ui.Context) {
	if a.Conflict.DialogOpen {
		res := ui.AlertDialog(c, &a.Conflict.DialogOpen, "检测到 IP 地址冲突", a.conflictDialogText(&a.Conflict.Result),
			"取消修改", "仍然应用")
		if res == 1 {
			a.Conflict.DialogOpen = false
			a.executeApplyReq(a.Conflict.PendingReq, a.Conflict.PendingProfile)
		}
	}
	p := a.Apply.Pending
	if p == nil || !p.Open {
		return
	}
	confirm := "应用"
	if p.Conflict != nil && p.Conflict.Occupied {
		confirm = "仍然应用"
	}
	// AlertDialog answers -1 in every frame the user did nothing (the
	// dialog stays), AlertDismissed when Escape closed it, and the button's
	// index in the frame it was clicked, which also closes it. Only an
	// explicit answer decides; a click confirms exactly once, as the pending
	// plan is gone before the next frame.
	switch ui.AlertDialog(c, &p.Open, "确认应用配置", a.applyPreviewText(p), "取消", confirm) {
	case 1:
		a.confirmPendingPlan()
	case 0, ui.AlertDismissed:
		a.cancelPendingPlan()
	}
}

// conflictDialogText is the legacy conflict prompt's body.
func (a *App) conflictDialogText(r *netdiag.ConflictResult) string {
	detail := fmt.Sprintf("目标 IP %s 已被局域网内其他主机占用。", r.IP)
	if r.MAC != "" {
		detail += fmt.Sprintf("\n占用设备 MAC：%s（ARP 探测）", r.MAC)
	} else {
		detail += fmt.Sprintf("\n主机有 ICMP 应答（%d ms）", r.RTT.Milliseconds())
	}
	return detail + "\n\n继续写入可能导致 IP 地址冲突，确定仍然应用吗？"
}

// applyPreviewText is the change preview's body: the adapter and where the
// request comes from, the scope, every change with the current value, the
// notes, and the IP conflict pre-check's result when one ran.
func (a *App) applyPreviewText(p *pendingApply) string {
	plan := p.Job.plan
	var b strings.Builder
	fmt.Fprintf(&b, "网卡：%s", plan.Identity.Name)
	if plan.Identity.GUID != "" {
		fmt.Fprintf(&b, "（%s）", plan.Identity.GUID)
	}
	b.WriteString("\n")
	fmt.Fprintf(&b, "来源：%s\n", applySourceLabel(plan.Intent))
	fmt.Fprintf(&b, "范围：%s\n", strings.Join(plan.ScopeFields(), "、"))
	if kept := plan.KeptFields(); len(kept) > 0 {
		fmt.Fprintf(&b, "保持（不改动）：%s\n", strings.Join(kept, "、"))
	}
	changes := plan.Changes.Differences()
	if changes == "" {
		// Something unreadable is set (a metric, the DNS source): the write
		// runs although nothing readable differs.
		b.WriteString("变更：可回读字段已一致；将写入列表无法回读的项（见注意）\n")
	} else {
		fmt.Fprintf(&b, "变更：%s\n", changes)
	}
	if len(plan.Notes) > 0 {
		b.WriteString("注意：\n")
		for _, n := range plan.Notes {
			b.WriteString("  • " + n + "\n")
		}
	}
	if p.Conflict != nil {
		r := p.Conflict
		switch {
		case r.Err != nil:
			fmt.Fprintf(&b, "冲突预检失败：%s\n", r.Err)
		case r.Occupied:
			if r.MAC != "" {
				fmt.Fprintf(&b, "冲突预检：%s 已被设备 %s 占用（ARP）\n", r.IP, r.MAC)
			} else {
				fmt.Fprintf(&b, "冲突预检：%s 有主机应答（ICMP %d ms）\n", r.IP, r.RTT.Milliseconds())
			}
		default:
			fmt.Fprintf(&b, "冲突预检：%s 未检测到冲突\n", r.IP)
		}
	}
	b.WriteString("\n确定写入以上变更吗？")
	return b.String()
}

// applySourceLabel names the entry in the preview.
func applySourceLabel(in configsvc.Intent) string {
	switch in.Source {
	case "方案":
		return "方案 " + in.Profile.Name
	case "托盘":
		return "托盘"
	default:
		return in.Source
	}
}
