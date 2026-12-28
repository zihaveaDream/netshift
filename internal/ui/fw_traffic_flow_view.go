package ui

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

func (v *connFlowView) footer(c *ui.Context, width float32) {
	if width >= 740 {
		nsTooltip(c, ui.Text(c, "箭头表示发起方向，线宽表示连接数").FontSize(hintSize).TextColor(colTextMuted).SingleLine(),
			"入站与出站分别统计，连线不表示代理转发关系。光点提示发起方向，线宽按连接数绘制。")
	}
	animated := !v.still
	if ui.Checkbox(c, &animated, "流向动画").FontSize(hintSize).Changed() {
		v.still = !animated
	}
}

func (a *App) fwConnectionFlow(c *ui.Context, w, h float32, rows []*trafficConnRow) {
	v := a.fwView()
	ts := &a.fw.traffic
	processes, current := v.flow.group(rows)
	rail := min(float32(244), max(float32(184), w*.212))
	narrow := w < 790
	if narrow {
		rail = 0
		v.flow.processStrip(c, processes, current, &ts.icons)
	}
	// 采用实际剩余高度，工具栏换行、来源提示、暂停和错误均会占用空间。
	area := ui.Row(c).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Clip()
	height := area.Bounds().H
	if height <= 0 {
		height = h - 2*rowH - 24
		if narrow {
			height -= 52
		}
	}
	area.Children(func() {
		if !narrow {
			v.flow.processRail(c, rail, processes, current, &ts.icons)
		}
		ui.Column(c).Grow(1).MinWidth(0).MinHeight(0).Children(func() {
			if current == nil {
				reason := "原进程已结束或已没有匹配的连接"
				if ts.connsErr != "" {
					reason = "本次未读到原进程的连接"
				}
				ui.Column(c).Grow(1).MinHeight(0).Center().Gap(6).Children(func() {
					fwSectionTitle(c, reason)
					nsTooltip(c, flowText(c, fmt.Sprintf("%s（PID %s）", v.flow.lastName, trafficPID(v.flow.selected.pid)), bodySize, colText), v.flow.lastName)
					fwCaption(c, fmt.Sprintf("上次采样 %s，共 %d 条连接。请从进程列表重新选择。", trafficShortTime(v.flow.lastAt), v.flow.lastCount))
				})
				return
			}
			v.flow.lastAt = ts.connsAt
			changes := v.changesFor(current, ts.connChanges)
			compact := height < 310 || narrow || v.More || ts.paused || ts.connsErr != ""
			activityH := 3*rowH - 4
			if compact {
				activityH = 2*rowH - 2
			}
			showActivity := height-activityH >= rowH+11+105
			if showActivity {
				height -= activityH
			}
			limit := min(5, max(1, int((height-rowH-11)/(rowH+24))))
			if compact {
				limit = min(3, max(1, int((height-rowH-11)/48)))
			}
			in, out := current.peers(fw.Inbound, limit), current.peers(fw.Outbound, limit)
			a.flowPlot(c, w-rail, current, in, out, changes, compact, height)
			if showActivity {
				a.flowActivity(c, current, changes, compact)
			}
		})
	})
}

func flowText(c *ui.Context, value string, size float32, color ui.Color) ui.Element {
	return ui.Text(c, value).FontSize(size).TextColor(color).SingleLine().MinWidth(0).Ellipsis("…")
}

func (v *connFlowView) processButton(c *ui.Context, p *connProcess, active, small bool, icons *connIconCache) {
	count := len(p.rows)
	color, bg, edge := colText, colSurface, colSurface
	if active {
		color, bg, edge = colAccent, colAccentSoft, colAccent.Mix(colSurface, .65)
	}
	caption := p.caption()
	b := ui.ButtonBase(c.Key(p.id)).Label(caption).Row().Shrink(0).AlignItems(ui.Center).Gap(7).
		PaddingX(8).Radius(9).Border(1, edge).OnClick(func() { v.selected = p.id })
	if small {
		b.Width(165).Height(38)
	} else {
		b.Height(rowH + 24)
	}
	if !active && (b.Hovered() || b.FocusVisible()) {
		bg = colSurfaceHover
	}
	tip := fmt.Sprintf("%s\n入站 %d 条，出站 %d 条，方向未知 %d 条\n%s", caption, p.in, p.out, len(p.unknown), p.rows[0].Flow.Process.Path)
	nsTooltip(c, b.Background(bg), strings.TrimSpace(tip)).Children(func() {
		size := float32(25)
		if small {
			size = 18
		}
		connProgramIcon(c, icons.lookup(p.rows[0].Flow.Process), size, "monitor", colTextMuted)
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			flowText(c, p.name, bodySize-1, color).FontWeight(weightHeading)
			if !small || p.sameName {
				flowText(c, p.pidText(), hintSize, colTextMuted).Font(monoFont)
			}
		})
		ui.Column(c).AlignItems(ui.End).Gap(5).Shrink(0).Children(func() {
			flowText(c, strconv.Itoa(count), bodySize+1, color).FontWeight(weightHeading)
			if !small {
				ui.Row(c).Size(36, 4).Radius(2).Clip().Background(colControlBorder).Children(func() {
					ui.Box(c).Size(36*float32(p.in)/float32(count), 4).Background(colInfo)
					ui.Box(c).Size(36*float32(p.out)/float32(count), 4).Background(colSuccess)
				})
			}
		})
	})
}

func (v *connFlowView) processStrip(c *ui.Context, processes []*connProcess, current *connProcess, icons *connIconCache) {
	ui.ScrollHorizontal(c).Height(44).Shrink(0).Gap(5).Label("进程列表").TrackScroll(&v.scroll).Children(func() {
		for _, p := range processes {
			v.processButton(c, p, p == current, true, icons)
		}
	})
}

func (v *connFlowView) processRail(c *ui.Context, w float32, processes []*connProcess, current *connProcess, icons *connIconCache) {
	ui.Column(c).Width(w).MinHeight(0).Shrink(0).BorderWidth(0, 1, 0, 0).BorderColor(colBorderSoft).Children(func() {
		ui.Row(c).Height(rowH + 6).PaddingX(8).AlignItems(ui.Center).Shrink(0).Children(func() {
			flowText(c, fmt.Sprintf("进程列表 %d", len(processes)), bodySize, colText).FontWeight(weightHeading).Grow(1)
			label := "连接数 ↓"
			if v.ascending {
				label = "连接数 ↑"
			}
			fwAction(c, label, 70, colLabel, func() { v.ascending = !v.ascending; v.scroll.Y = 0 })
		})
		ui.Scroll(c).Grow(1).MinHeight(0).Label("进程列表").TrackScroll(&v.scroll).Children(func() {
			ui.Column(c).PaddingX(6).PaddingEnd(12).Children(func() {
				stride := rowH + 26
				_, height := c.Size()
				start := max(0, min(len(processes)-int(height/stride)-8, fwFirstVisibleRow(v.scroll.Y, stride, len(processes))-4))
				end := min(len(processes), start+int(height/stride)+12)
				if start > 0 {
					ui.Box(c).Height(float32(start) * stride).Shrink(0)
				}
				for _, p := range processes[start:end] {
					v.processButton(c, p, p == current, false, icons)
					ui.Box(c).Height(2).Shrink(0)
				}
				if end < len(processes) {
					ui.Box(c).Height(float32(len(processes)-end) * stride).Shrink(0)
				}
			})
		})
		ui.Row(c).Height(rowH).Shrink(0).Gap(5).Center().BorderWidth(1, 0, 0, 0).BorderColor(colBorderSoft).Children(func() {
			for i, label := range []string{"入站", "出站", "未知"} {
				ui.Box(c).Size(7, 7).Radius(2).Background([]ui.Color{colInfo, colSuccess, colControlBorder}[i])
				flowText(c, label, hintSize, colTextMuted)
			}
		})
	})
}

func (a *App) flowPlot(c *ui.Context, w float32, p *connProcess, in, out []connPeer, changes []connChange, compact bool, height float32) {
	ts := &a.fw.traffic
	width := w - 30
	nodeW := min(float32(240), max(float32(151), width*.27))
	hubW := min(float32(188), max(float32(130), width*.2))
	nodeH, hubH := rowH+18, float32(148)
	if compact {
		nodeH, hubH = 42, min(float32(105), max(float32(80), height-rowH-11))
	}
	animate := !a.fwView().flow.still && !ts.paused && ts.connsErr == "" && a.fwTop() == nil
	header := func(label string, count int, color ui.Color) {
		ui.Row(c).Width(nodeW).AlignItems(ui.Center).Gap(5).Children(func() {
			if nodeW >= 165 {
				nsIcon(c, "network", 16, color)
			}
			flowText(c, label, bodySize, color).FontWeight(weightHeading).Grow(1)
			flowText(c, fmt.Sprintf("%d 条", count), bodySize, color).FontWeight(weightHeading)
		})
	}
	ui.Column(c).Grow(1).MinHeight(0).Clip().Padding(0, 14, 6, 14).Background(colSurface.Mix(colSurfaceSubtle, .72)).Radius(10).Children(func() {
		ui.Row(c).Height(rowH + 5).Shrink(0).AlignItems(ui.Center).Children(func() {
			header("入站来源", p.in, colInfo)
			ui.Spacer(c).Grow(1)
			if len(p.unknown) == 0 {
				flowText(c, "本机进程", bodySize, colLabel).FontWeight(weightHeading)
			} else {
				label := fmt.Sprintf("方向未知 %d ›", len(p.unknown))
				nsTooltip(c, fwAction(c, label, hubW, colLabel, func() { a.openFlowGroup("方向未知", p, p.unknown) }), "仅有连接快照，点击查看没有明确方向的连接")
			}
			ui.Spacer(c).Grow(1)
			header("出站目标", p.out, colSuccess)
		})
		ui.Row(c).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			a.flowLane(c, p, in, fw.Inbound, nodeW, nodeH, changes)
			flowWires(c, in, true, hubH, animate)
			ui.Column(c).Width(hubW).Shrink(0).Justify(ui.Center).Children(func() {
				a.flowHub(c, p, hubH, compact)
			})
			flowWires(c, out, false, hubH, animate)
			a.flowLane(c, p, out, fw.Outbound, nodeW, nodeH, changes)
		})
	})
}

func (a *App) flowHub(c *ui.Context, p *connProcess, h float32, compact bool) {
	info := p.caption()
	b := ui.ButtonBase(c).Label("进程连接明细").Column().Height(h).Radius(14).Clip().
		Gradient(colPrimaryHover, colPrimary, 130).Gap(4).PaddingX(6).Center().
		OnClick(func() { a.openFlowGroup("进程连接明细", p, p.rows) })
	if b.Hovered() || b.FocusVisible() {
		b.Gradient(colPrimaryPressed, colPrimary, 130)
	}
	nsTooltip(c, b, info+"\n查看当前进程的全部匹配连接").Children(func() {
		icon := a.fw.traffic.icons.lookup(p.rows[0].Flow.Process)
		if compact {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				connProgramIcon(c, icon, 18, "monitor", colPrimaryText)
				flowText(c, p.name, bodySize, colPrimaryText).FontWeight(weightHeading)
			})
		} else {
			connProgramIcon(c, icon, 30, "monitor", colPrimaryText)
			flowText(c, p.name, bodySize+2, colPrimaryText).FontWeight(weightHeading)
		}
		flowText(c, p.pidText(), hintSize, colPrimaryText).Font(monoFont)
		ui.Row(c).AlignItems(ui.Center).Gap(5).BorderWidth(1, 0, 0, 0).BorderColor(colPrimaryText.Alpha(.35)).Padding(4, 6, 0, 6).Children(func() {
			flowText(c, strconv.Itoa(len(p.rows)), titleSize+5, colPrimaryText).FontWeight(weightHeading)
			flowText(c, "条连接", hintSize, colPrimaryText)
			nsIcon(c, "right", 13, colPrimaryText)
		})
	})
}

func (a *App) flowLane(c *ui.Context, p *connProcess, peers []connPeer, dir string, w, h float32, changes []connChange) {
	color, glyph := colInfo, "monitor"
	if dir == fw.Outbound {
		color, glyph = colSuccess, "globe"
	}
	ui.Column(c).Width(w).Shrink(0).MinHeight(0).Justify(ui.SpaceAround).Children(func() {
		if len(peers) == 0 {
			flowText(c, "暂无"+trafficDirLabel(dir)+"连接", hintSize, colTextMuted).TextAlign(ui.Center)
		}
		for _, peer := range peers {
			label := trafficDirLabel(dir) + "：" + peer.addr
			detail := peer.subtitle()
			symbol := glyph
			if peer.other > 0 {
				symbol = "layers"
			}
			b := ui.ButtonBase(c.Key(label)).Row().Label(label).Height(h).Shrink(1).MarginY(3).Gap(6).PaddingX(8).Clip().
				Radius(9).AlignItems(ui.Center).OnClick(func() { a.openFlowGroup(label, p, peer.rows) })
			fresh := false
			for _, change := range changes {
				if !change.at.Equal(a.fw.traffic.connsAt) {
					break
				}
				if !change.ended && change.row.Flow.Direction == dir && change.row.Flow.RemoteAddr == peer.addr {
					detail = change.state() + "  " + detail
					fresh = true
					break
				}
			}
			edge, bg := colSurface.Mix(color, .3), colSurface
			if fresh || b.Hovered() || b.FocusVisible() {
				edge, bg = color, colSurface.Mix(color, .09)
			}
			nsTooltip(c, b.Background(bg).Border(1, edge), fmt.Sprintf("%s\n%s\n共 %d 条连接\n点击查看两端地址和端口", label, detail, len(peer.rows))).Children(func() {
				if w >= 191 {
					ui.Box(c).Size(25, 25).Shrink(0).Radius(7).Center().Background(colSurface.Mix(color, .11)).Children(func() { nsIcon(c, symbol, 16, color) })
				}
				ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
					title := flowText(c, peer.addr, bodySize-1, colText).FontWeight(weightHeading)
					if peer.other == 0 {
						title.Font(monoFont)
					}
					sub := flowText(c, detail, hintSize, colTextMuted)
					if fresh {
						sub.TextColor(color)
					}
				})
				flowText(c, strconv.Itoa(len(peer.rows)), bodySize+1, color).FontWeight(weightHeading).Shrink(0)
				if w >= 215 {
					nsIcon(c, "right", 12, colTextMuted)
				}
			})
		}
	})
}

// 左右两组曲线各自终止于进程，移动光点只指示发起方向，不表示带宽。
func flowWires(c *ui.Context, peers []connPeer, inbound bool, hubH float32, animate bool) {
	color := colSuccess
	if inbound {
		color = colInfo
	}
	box := ui.Box(c).Width(0).Grow(1)
	if len(peers) == 0 {
		return
	}
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W < 8 || r.H < 1 {
			return
		}
		dot := func(x, y, d float32, fg ui.Color) { p.Fill(ui.Rect{X: x - d, Y: y - d, W: 2 * d, H: 2 * d}, fg, d) }
		if animate {
			for _, peer := range peers {
				if peer.active {
					p.AnimationFrameRate(24)
					break
				}
			}
		}
		for i, peer := range peers {
			// SpaceAround 等高节点的中心与曲线端点使用相同的等分比例。
			f := (float32(i) + .5) / float32(len(peers))
			y0, y1 := r.Y+f*r.H, r.Y+r.H/2+(f-.5)*min(hubH, r.H)*.78
			if !inbound {
				y0, y1 = y1, y0
			}
			x0, x1 := r.X, r.X+r.W
			mid := (x0 + x1) * .5
			width := min(float32(8), 1.6+float32(math.Sqrt(float64(len(peer.rows)))))
			var path ui.Path
			path.MoveTo(x0, y0).CubeTo(mid, y0, mid, y1, x1, y1)
			p.StrokePath(&path, width+3, color.Alpha(.08))
			p.StrokePath(&path, width, color.Alpha(.57))
			dot(x0+2, y0, 3, color)
			dot(x1-2, y1, 3, color)
			arrow := min(float32(7), r.W*.16)
			path.Reset().MoveTo(x1-2, y1).LineTo(x1-2-arrow, y1-arrow*.78).LineTo(x1-2-arrow, y1+arrow*.78).Close()
			p.FillPath(&path, color)
			if animate && peer.active {
				u := float32(math.Mod(float64(p.Now().UnixMilli()%3000)/3000+float64(i)*.31, 1))
				t := 1 - u
				x := x0 + r.W*(1.5*t*u+u*u*u)
				y := y0 + (y1-y0)*u*u*(3-2*u)
				dot(x, y, 4, colSurface)
				dot(x, y, 2.8, color)
			}
		}
	})
}
