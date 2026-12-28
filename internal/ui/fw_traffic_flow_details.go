package ui

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

func flowSnapshot(rows []*trafficConnRow, at time.Time) []connChange {
	out := make([]connChange, len(rows))
	for i, r := range rows {
		out[i] = connChange{row: *r, at: at}
	}
	return out
}

func (a *App) flowActivity(c *ui.Context, p *connProcess, changes []connChange, compact bool) {
	n := 2
	if compact {
		n = 1
	}
	sample := len(changes) == 0
	if sample {
		changes = flowSnapshot(p.rows[:min(n, len(p.rows))], a.fw.traffic.connsAt)
	}
	ui.Column(c).Height(rowH + float32(n)*(rowH-2)).Shrink(0).PaddingX(8).Children(func() {
		ui.Row(c).Height(rowH).AlignItems(ui.Center).Gap(6).Children(func() {
			nsIcon(c, "history", 16, colAccent)
			flowText(c, "连接动态", bodySize, colText).FontWeight(weightHeading)
			flowText(c, p.name, hintSize, colTextMuted).Grow(1)
			if sample {
				flowText(c, "当前快照", hintSize, colTextMuted).Shrink(0)
				fwAction(c, "全部连接", 80, colAccent, func() { a.openFlowGroup("进程连接明细", p, p.rows) })
			} else {
				fwAction(c, "全部动态", 80, colAccent, func() { a.openFlowRows("连接动态", p, changes) })
			}
		})
		for _, e := range changes[:min(len(changes), n)] {
			a.flowChangeRow(c, e)
		}
	})
}

func (a *App) flowChangeRow(c *ui.Context, e connChange) {
	f := e.row.Flow
	from, to := fw.FormatTrafficEndpoint(f.LocalAddr, f.LocalPort), fw.FormatTrafficEndpoint(f.RemoteAddr, f.RemotePort)
	color := colTextMuted
	direction := "方向未知"
	switch f.Direction {
	case fw.Inbound:
		direction = trafficDirLabel(f.Direction)
		from, to = to, from
		color = colInfo
	case fw.Outbound:
		direction = trafficDirLabel(f.Direction)
		color = colSuccess
	}
	label := trafficShortTime(e.at) + " " + e.state() + " " + from + " " + to
	b := ui.ButtonBase(c).Row().Label(label).Height(rowH - 2).Shrink(0).AlignItems(ui.Center).Radius(6).Gap(8).PaddingX(5).
		OnClick(func() { a.openFlowDetail(e) })
	if b.Hovered() || b.FocusVisible() {
		b.Background(colSurfaceHover)
	}
	nsTooltip(c, trackDialogControl(c, b), e.state()+"\n"+a.connSrcDstText(f)+"\n点击查看连接详情").Children(func() {
		flowText(c, trafficShortTime(e.at), hintSize, colTextMuted).Font(monoFont).FontFeatures("tnum").Width(61).Shrink(0)
		flowText(c, direction, hintSize, color).FontWeight(weightHeading).Shrink(0)
		flowText(c, f.Protocol, hintSize, colLabel).Width(32).Shrink(0)
		flowText(c, from, bodySize-1, colText).Font(monoFont).FontFeatures("tnum").Grow(1).Width(0)
		if f.Direction == fw.Inbound || f.Direction == fw.Outbound {
			nsIcon(c, "arrow", 15, color)
		} else {
			ui.Box(c).Width(15).Shrink(0)
		}
		flowText(c, to, bodySize-1, colText).Font(monoFont).FontFeatures("tnum").Grow(1).Width(0)
		stateW := float32(68)
		if e.row.IsUDP {
			stateW = 151
		}
		flowText(c, e.state(), hintSize, colLabel).Width(stateW).Shrink(0).TextAlign(ui.End)
		nsIcon(c, "right", 14, colTextMuted)
	})
}

func (a *App) openFlowGroup(title string, p *connProcess, rows []*trafficConnRow) {
	a.openFlowRows(title, p, flowSnapshot(rows, a.fw.traffic.connsAt))
}

// 地址详情固定打开时的筛选结果。进入单条详情时重新定位存活会话，防止旧记录触发配置。
func (a *App) openFlowRows(title string, p *connProcess, rows []connChange) {
	at := a.fw.traffic.connsAt
	v := fwNewView()
	v.Filters["released"] = "yes"
	var dlg *fwDialog
	dlg = a.fwPush(fwDialog{
		Title: title, Width: 900, Cancel: "关闭", Drawer: true,
		Body: func(c *ui.Context) {
			filtered := make([]*connChange, 0, len(rows))
			ui.Row(c).Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
				field := trackDialogControl(c, ui.SearchField(c, &v.Query).Width(210).Height(rowH).Placeholder("搜索 IP 或端口").Label("搜索连接明细"))
				if field.Changed() {
					v.ResetScroll()
					dlg.scroll.Y = 0
				}
				connProgramIcon(c, a.fw.traffic.icons.lookup(p.rows[0].Flow.Process), 18, "monitor", colTextMuted)
				flowText(c, p.caption(), hintSize, colTextMuted)
				flowText(c, trafficShortTime(at)+" 快照", hintSize, colTextMuted)
			})
			for i := range rows {
				if v.matchesConnection(&rows[i].row) {
					filtered = append(filtered, &rows[i])
				}
			}
			v.Shown = len(filtered)
			v.goPage(v.Page)
			if len(filtered) == 0 {
				fwCaption(c, "没有匹配的连接")
				return
			}
			start := v.Page * v.PageSize
			ui.Column(c).Shrink(0).Children(func() {
				for _, e := range filtered[start:min(start+v.PageSize, len(filtered))] {
					a.flowChangeRow(c, *e)
				}
			})
		},
		Actions: func(c *ui.Context) {
			nsAction(c, "", "上页", func() { v.goPage(v.Page - 1); dlg.scroll.Y = 0 }).Disabled(v.Page == 0)
			flowText(c, fmt.Sprintf("第 %d / %d 页，共 %d 条", v.Page+1, v.pageCount(v.Shown), v.Shown), hintSize, colLabel)
			nsAction(c, "", "下页", func() { v.goPage(v.Page + 1); dlg.scroll.Y = 0 }).Disabled(v.Page+1 >= v.pageCount(v.Shown))
		},
	})
}

func (a *App) openFlowDetail(e connChange) {
	if !e.ended && !e.row.Released {
		for i := range a.fw.traffic.conns {
			r := &a.fw.traffic.conns[i]
			if r.Key == e.row.Key && !r.Released && connIdentity(r) == connIdentity(&e.row) {
				a.openConnDetail(*r)
				return
			}
		}
	}
	a.fwDetails("连接快照", "时间："+trafficFullTime(e.at)+"\n状态："+e.state()+"\n"+a.connSrcDstText(e.row.Flow)+"\n"+e.row.DirEvidence)
}
