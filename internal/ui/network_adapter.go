package ui

import (
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/locale"
	"netshift/internal/model"
	"netshift/internal/netcfg"
)

// 网卡封面采用强调色渐变，文字与图标固定为白色，
// 叠层底色用半透明深蓝，在明暗主题与高对比主题下都保持足够对比度。
var (
	netCoverInk     = ui.RGBA(255, 255, 255, 1)
	netCoverChip    = ui.RGBA(6, 24, 78, 0.3)
	netCoverDivider = ui.RGBA(255, 255, 255, 0.45)
)

// netCardPadX 统一左栏两张卡的左右内边距：默认 405 宽取 16，宽窗增长到 20~22，紧凑栏位取 10。
func netCardPadX(width float32) float32 {
	if width < 340 {
		return 10
	}
	if width <= 405 {
		return 16
	}
	return 16 + min(float32(1), (width-405)/80)*6
}

// netAdapterSize 是网卡主卡按宽高取用的一组间距与字号。左栏默认 405×282，
// 紧凑栏位 297×265 换用较小的一组；逻辑窗口变大时封面只增长到约 108 DIP，
// 字号与间距做有限增长，不跟随物理屏比例二次放大。
type netAdapterSize struct {
	compact   bool
	grow      float32
	pad       float32
	padY      float32
	gap       float32
	coverH    float32
	coverPadY float32
	actionsH  float32
	headH     float32

	cellGap float32

	labelSize  float32
	valueSize  float32
	nameSize   float32
	ipSize     float32
	metaSize   float32
	actionFont float32
	actionPad  float32
	glyphSize  float32
}

func netAdapterSizes(width, height float32) netAdapterSize {
	s := netAdapterSize{pad: netCardPadX(width), padY: 6, gap: 5, coverH: 96, coverPadY: 8, actionsH: 34,
		headH: 28, cellGap: 4,
		labelSize: 13, valueSize: 15, nameSize: 16, ipSize: 26, metaSize: 12.5,
		actionFont: 13, actionPad: 0, glyphSize: 16}
	if width < 340 || height < 274 {
		s.compact = true
		s.padY, s.gap = 6, 4
		s.coverH, s.coverPadY = 88, 7
		s.actionsH = 32
		s.headH = 26
		s.cellGap = 3
		s.labelSize, s.valueSize = 12, 14
		s.nameSize, s.ipSize, s.metaSize = 13, 23, 11.5
		s.actionFont, s.actionPad, s.glyphSize = 12, 0, 15
		return s
	}
	// 高度或宽度增加时按有限比例放大，并以默认尺寸为基线保持 1020×620 不变。
	t := min((height-282)/45, (width-405)/80)
	if t < 0 {
		t = 0
	}
	if t > 1 {
		t = 1
	}
	s.grow = t
	s.padY += 8 * t
	s.gap += 6 * t
	s.coverH += 12 * t
	s.coverPadY += 2 * t
	s.actionsH += 2 * t
	s.headH += 2 * t
	s.cellGap += t
	s.labelSize += .8 * t
	s.valueSize += 1.2 * t
	s.nameSize += .8 * t
	s.ipSize += 2 * t
	s.metaSize += .5 * t
	s.actionFont += .5 * t
	s.actionPad += t
	s.glyphSize += t
	return s
}

// networkAdapterPanel 绘制左栏的网卡主卡：蓝色渐变封面显示网卡名与状态、
// 实时 IP、链路速率与模式；下方是刷新、网卡开关、网卡总览、计算机与网卡四个透明按钮，
// 以及当前配置的标题（可点开详情）、复制摘要、回退快照与 2×2 实值摘要。
// 外部已是 Scroll/Column，高度由主窗口传入，卡片自身不收缩也不超出这个高度。
func (a *App) networkAdapterPanel(c *ui.Context, width, height float32) {
	s := netAdapterSizes(width, height)
	ad, hasAd := a.currentAdapterOK()
	snap, hasSnap := a.currentSnapshot()
	nsCard(c).Width(width).MinHeight(height).Shrink(0).AlignItems(ui.Stretch).Clip().Gap(0).Children(func() {
		a.networkAdapterCover(c, s, ad, hasAd)
		a.networkAdapterActions(c, s, width, hasAd)
		a.networkAdapterLive(c, s, width, ad, hasAd, hasSnap, snap)
	})
}

// networkAdapterCover 在渐变背景上显示：网卡名与状态、大号 IP、速率与模式。
func (a *App) networkAdapterCover(c *ui.Context, s netAdapterSize, ad netcfg.Adapter, hasAd bool) {
	nsCover(c, s.coverH).PaddingX(s.pad).Children(func() {
		// 内层列显式拉伸到封面宽度，标题行的 Spacer 才能把状态推到右上角。
		ui.Column(c).Grow(1).AlignSelf(ui.Stretch).Justify(ui.SpaceBetween).PaddingY(s.coverPadY).Gap(4).Children(func() {
			a.networkAdapterTitle(c, s, ad, hasAd)
			ip := "—"
			if hasAd {
				if v := ad.CurrentIP(); v != "" {
					ip = v
				}
			}
			ui.Row(c).AlignItems(ui.Center).Gap(s.cellGap + 5).Children(func() {
				address := a.networkCopyButton(c, nsLabel("IP 地址", "IP address"), ip, "", false).Grow(1).Justify(ui.Start).AlignItems(ui.Center).PaddingEnd(s.glyphSize + 9)
				showCopy := ip != "—" && (address.Hovered() || address.FocusVisible())
				if showCopy {
					address.Background(netCoverChip)
				}
				ipSize := s.ipSize
				if room := address.Bounds().W - s.glyphSize - 9; room > 0 {
					if w, _ := c.MeasureText(0, ui.Span{Text: ip, Size: ipSize, Weight: weightHeading}); w > room {
						ipSize = max(bodySize, ipSize*room/w)
					}
				}
				address.Children(func() {
					ui.Text(c, ip).FontSize(ipSize).FontWeight(weightHeading).TextColor(netCoverInk).
						SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
					if showCopy {
						size := s.glyphSize
						copyIndicator(c, size, netCoverInk).Right(5).TopPercent(50).Translate(0, -size/2)
					}
				})
				a.networkAdapterMeta(c, s, ad, hasAd)
			})
		})
	})
}

// networkAdapterTitle 是封面的第一行：可点的网卡名（打开主窗口的网卡选择器，含虚拟/VPN 管理）
// 与右侧状态。名称过长时省略，不挤压状态。
func (a *App) networkAdapterTitle(c *ui.Context, s netAdapterSize, ad netcfg.Adapter, hasAd bool) {
	name := nsLabel("未选择网卡", "No adapter")
	if hasAd {
		name = ad.Name
	}
	tip := name
	if hasAd && ad.Description != "" {
		tip += "\n" + ad.Description
	}
	statusGlyph, statusText := "alert", tr("main.real.unselected")
	if hasAd {
		switch ad.Status() {
		case "已连接":
			statusGlyph, statusText = "check", tr("main.status.connected")
		case "无 IP":
			statusGlyph, statusText = "alert", tr("main.status.noip")
		default:
			statusGlyph, statusText = "close", tr("main.status.offline")
		}
	}
	pillH := s.metaSize * 1.8
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		btn := ui.ButtonBase(c).Height(s.headH - 2).PaddingX(5).Gap(6).AlignItems(ui.Center).Radius(ctrlRadius).
			MinWidth(0).Shrink(1)
		if btn.Hovered() {
			btn = btn.Background(netCoverChip)
		}
		nsTooltip(c, btn.OnClick(func() { a.work.AdaptersOpen = true }), tip).Children(func() {
			nsIcon(c, netAdapterGlyph(ad), s.glyphSize, netCoverInk)
			ui.Text(c, name).FontSize(s.nameSize).FontWeight(weightHeading).TextColor(netCoverInk).
				SingleLine().Ellipsis("…").MinWidth(0)
			nsIcon(c, "down", s.metaSize+1, netCoverInk)
		})
		ui.Spacer(c).Grow(1)
		ui.Row(c).Height(pillH).PaddingX(9).Gap(6).AlignItems(ui.Center).Radius(pillH / 2).
			Background(netCoverChip).Children(func() {
			nsIcon(c, statusGlyph, s.metaSize+1, netCoverInk)
			ui.Text(c, statusText).FontSize(s.metaSize).TextColor(netCoverInk).SingleLine()
		})
	})
}

// networkAdapterMeta 显示封面上的：链路速率与地址模式。
func (a *App) networkAdapterMeta(c *ui.Context, s netAdapterSize, ad netcfg.Adapter, hasAd bool) {
	speed := "—"
	mode := "—"
	if hasAd {
		if !ad.Up {
			speed = nsLabel("未连接", "Not connected")
		} else if v := ad.SpeedLabel(); v != "" {
			speed = v
		}
		if ad.DHCP {
			mode = nsLabel("自动获取 (DHCP)", "Automatic (DHCP)")
		} else {
			mode = nsLabel("静态 IP", "Static IP")
		}
	}
	if s.compact || len(ad.CurrentIP()) > 13 || currentUILanguage() == locale.English {
		ui.Column(c).AlignItems(ui.End).Gap(2).Children(func() {
			ui.Text(c, speed).FontSize(s.metaSize).TextColor(netCoverInk).SingleLine()
			ui.Text(c, mode).FontSize(s.metaSize).TextColor(netCoverInk).SingleLine()
		})
		return
	}
	ui.Row(c).Height(s.metaSize * 1.95).PaddingX(9).Gap(6).AlignItems(ui.Center).Radius(7).
		Background(netCoverChip).Children(func() {
		nsIcon(c, "speed", s.metaSize+1.5, netCoverInk)
		ui.Text(c, speed).FontSize(s.metaSize).TextColor(netCoverInk).SingleLine()
		ui.Box(c).Size(1, 12).Background(netCoverDivider)
		ui.Text(c, mode).FontSize(s.metaSize).TextColor(netCoverInk).SingleLine()
	})
}

// networkAdapterActions 是一排四个等宽透明按钮，占满卡片内宽且热区首尾相接。
// 没有可靠的管理状态读数，所以不把链路断开当成已禁用：第二个按钮固定叫「网卡开关」，
// 只请求主窗口弹出启用/禁用两个选项。窄屏统一隐藏图标，把整格宽度留给文字。
func (a *App) networkAdapterActions(c *ui.Context, s netAdapterSize, width float32, hasAd bool) {
	font, pad := s.actionFont, s.actionPad
	glyph := func(name string) string {
		if width < 405 {
			return ""
		}
		return name
	}
	innerW := max(width-2, 0)
	buttonW := innerW / 4
	ui.Row(c).Width(innerW).Height(s.actionsH).AlignItems(ui.Center).Gap(0).
		BorderWidth(0, 0, 1, 0).BorderColor(colBorderSoft).Children(func() {
		netPlainAction(c, glyph("refresh"), nsLabel("刷新", "Refresh"), buttonW, font, pad, a.busyNow(),
			nsLabel("刷新数据（F5）", "Refresh data (F5)"), a.refreshData)
		netPlainAction(c, glyph("power"), nsLabel("网卡开关", "Switch"), buttonW, font, pad, !hasAd || a.busyNow(),
			nsLabel("启用或禁用当前网卡", "Enable or disable the current adapter"), func() { a.work.SwitchOpen = true })
		netPlainAction(c, glyph("network"), nsLabel("网卡总览", "Overview"), buttonW, font, pad, false,
			nsLabel("比较网卡地址、连接方式与链路速率", "Compare adapter addresses, connection types and link speeds"),
			a.openAdapterOverview)
		netPlainAction(c, glyph("gear"), nsLabel("计算机与网卡", "PC & NIC"), buttonW, font, pad, false,
			nsLabel("查看设备信息，修改计算机名、工作组和 MAC 地址", "View device details and edit computer name, workgroup and MAC address"),
			func() { a.work.SystemOpen = true })
	})
}

// networkAdapterLive 是当前配置区：标题（可点开详细信息）、复制摘要、回退快照与 2×2 实值。
func (a *App) networkAdapterLive(c *ui.Context, s netAdapterSize, width float32, ad netcfg.Adapter, hasAd, hasSnap bool, snap AdapterSnapshot) {
	mask, gw, dns1, dns2 := "—", "—", "—", "—"
	maskTip, gwTip, dnsTip := "—", "—", "—"
	if hasAd {
		sep := nsLabel("、", ", ")
		if len(ad.Masks) > 0 && ad.Masks[0] != "" {
			mask = ad.Masks[0]
		}
		if len(ad.IPv4) > 0 {
			var pairs []string
			for i, ip := range ad.IPv4 {
				entry := ip
				if i < len(ad.Masks) && ad.Masks[i] != "" {
					entry = ip + "/" + ad.Masks[i]
				}
				pairs = append(pairs, entry)
			}
			maskTip = strings.Join(pairs, sep)
		}
		if len(ad.Gateways) > 0 && ad.Gateways[0] != "" {
			gw = ad.Gateways[0]
			gwTip = strings.Join(ad.Gateways, sep)
		}
		if len(ad.DNS) > 0 && ad.DNS[0] != "" {
			dns1 = ad.DNS[0]
			dnsTip = strings.Join(ad.DNS, sep)
		}
		if len(ad.DNS) > 1 && ad.DNS[1] != "" {
			dns2 = ad.DNS[1]
		}
	}
	liveFont, monitorIcon, arrowIcon := bodySize+0.5+s.grow*0.8, float32(15)+s.grow*1.5, float32(13)+s.grow
	if s.compact {
		liveFont, monitorIcon, arrowIcon = bodySize, 14.5, 12.5
	}
	ui.Column(c).Grow(1).PaddingX(s.pad).PaddingY(s.padY).Gap(s.gap).Children(func() {
		ui.Row(c).Height(s.headH).AlignItems(ui.Center).Gap(3).Children(func() {
			// 左侧负外边距抵消按钮内边距，让标题图标与常用方案标题共用同一左对齐轴。
			live := ui.ButtonBase(c).Height(s.headH).PaddingX(4).MarginStart(-4).Gap(6).AlignItems(ui.Center).Radius(ctrlRadius)
			liveInk, arrowInk := colLabel, colTextMuted
			if live.Hovered() {
				live = live.Background(colSurfaceHover)
				liveInk, arrowInk = colAccent, colAccent
			}
			nsTooltip(c, live.OnClick(func() { a.work.LiveOpen = true }), nsLabel("查看当前配置详情", "View live configuration details")).Children(func() {
				nsIcon(c, "monitor", monitorIcon, colAccent)
				ui.Text(c, nsLabel("当前配置", "Live config")).FontSize(liveFont).
					FontWeight(weightHeading).TextColor(liveInk).SingleLine()
				nsIcon(c, "right", arrowIcon, arrowInk)
			})
			nsTooltip(c, nsAction(c, "copy", "", func() {
				copyWithNotice(c, a.currentSummary(), nsLabel("当前配置", "Current configuration"))
				a.setStatus("✓ " + nsLabel("已复制当前配置（不含草稿）", "Copied the current configuration without the draft"))
			}).Label(nsLabel("复制当前配置", "Copy live configuration")).Disabled(!hasAd), nsLabel("复制当前配置（不含草稿）", "Copy the current configuration (without draft)"))
			ui.Spacer(c).Grow(1)
			tip := nsLabel("把网卡恢复为上次修改前保存的快照", "Restore the adapter to the snapshot saved before the last change")
			if hasSnap && snap.Summary != "" {
				tip += "\n" + snap.Summary
			}
			nsTooltip(c, nsAction(c, "rotate", nsLabel("回退上次配置", "Roll back"), a.rollbackSnapshot).
				Border(1, colControlBorder).PaddingX(9).FontWeight(weightMedium).Disabled(!hasSnap || a.busyNow()), tip)
		})
		if a.adaptersErr != "" {
			msg := trf("main.real.load_failed", map[string]string{"error": a.adaptersErr})
			ui.Row(c).PaddingX(7).PaddingY(2).Background(colDangerBg).Border(1, colDangerBorder).
				Radius(ctrlRadius).AlignItems(ui.Center).Children(func() {
				nsTooltip(c, ui.Text(c, msg).FontSize(s.labelSize).TextColor(colDanger).
					SingleLine().Ellipsis("…").MinWidth(0), msg)
			})
		} else if !hasAd {
			msg := tr("main.real.none")
			nsTooltip(c, ui.Text(c, msg).FontSize(s.labelSize).TextColor(colTextMuted).
				SingleLine().Ellipsis("…").MinWidth(0), msg)
		}
		// 两列以各自的几何中心为对齐轴。上、下行均占一半空间，数值长度不影响位置。
		gridW := width - 2 - 2*s.pad
		colW := (gridW - 1) / 2
		cellH := s.labelSize + s.valueSize + s.cellGap + 10
		ui.Column(c).Grow(1).MinHeight(2*cellH + 1).Radius(ctrlRadius + 2).
			Background(colSurfaceSubtle).Children(func() {
			pair := func(l1, v1, t1, l2, v2, t2 string) {
				ui.Row(c).Width(gridW).Grow(1).MinHeight(cellH).AlignItems(ui.Center).Children(func() {
					a.netLiveCell(c, s, l1, v1, t1).Width(colW)
					ui.Box(c).Width(1).Height(cellH - 6).Shrink(0).Background(colBorder)
					a.netLiveCell(c, s, l2, v2, t2).Width(colW)
				})
			}
			pair(nsLabel("子网掩码", "Subnet mask"), mask, maskTip, nsLabel("默认网关", "Default gateway"), gw, gwTip)
			ui.Box(c).Height(1).MarginX(14).Shrink(0).Background(colBorderSoft)
			pair(nsLabel("首选 DNS", "Primary DNS"), dns1, dnsTip, nsLabel("备用 DNS", "Secondary DNS"), dns2, dnsTip)
		})
	})
}

// 保留输入焦点，只复制点击时显示的单个值。整组明细只用于悬浮提示。
func (a *App) networkCopyButton(c *ui.Context, label, value, detail string, draft bool) ui.Element {
	value = strings.TrimSpace(value)
	if value == "" || value == "—" {
		return ui.Row(c).MinWidth(0)
	}
	name := strings.TrimRight(label, ":：")
	action, tip := nsLabel("复制实值：", "Copy live: "), nsLabel("单击复制当前值：", "Copy current value: ")
	if draft {
		action, tip = nsLabel("复制草稿：", "Copy draft: "), nsLabel("单击复制输入值：", "Copy input value: ")
	}
	tip += value
	if detail != "" && detail != value && detail != "—" {
		tip += "\n" + nsLabel("完整列表：", "All entries: ") + detail
	}
	return nsTooltip(c, ui.ButtonBase(c).MinWidth(0).KeepFocus().Radius(5).Cursor(ui.CursorPointer).
		Label(action+name), tip).OnClick(func() {
		copyWithNotice(c, value, value)
		a.setStatus("✓ " + nsLabel("已复制：", "Copied: ") + value)
	})
}

// netLiveCell 是 2×2 实值摘要的一格：小号标签在上，实值在下，长值省略并把全文放进提示。
func (a *App) netLiveCell(c *ui.Context, s netAdapterSize, label, value, tip string) ui.Element {
	cell := a.networkCopyButton(c, label, value, tip, false).Column().Justify(ui.Center).AlignItems(ui.Center).Gap(s.cellGap)
	fg := colText
	showCopy := value != "—" && (cell.Hovered() || cell.FocusVisible())
	if showCopy {
		cell.Background(colAccentSoft)
		fg = colAccentSoftText
	}
	return cell.Children(func() {
		ui.Text(c, label).FillWidth().TextAlign(ui.Center).FontSize(s.labelSize).TextColor(colTextMuted).
			SingleLine().Ellipsis("…").MinWidth(0)
		ui.Text(c, value).FillWidth().TextAlign(ui.Center).Font(monoFont).FontWeight(weightInput).FontSize(s.valueSize).TextColor(fg).
			SingleLine().Ellipsis("…").MinWidth(0)
		if showCopy {
			copyIndicator(c, s.labelSize+1, fg).Top(1).Right(6)
		}
	})
}

// netPlainAction 是动作栏里的透明文字按钮：定宽交给父行等分，图标可省略，
// 图文整体在格内水平垂直居中，视觉沿用原型的 .plain（透明底、悬停浅底、禁用弱化）。
func netPlainAction(c *ui.Context, glyph, label string, width, fontSize, pad float32, disabled bool, tip string, click func()) ui.Element {
	b := ui.ButtonBase(c).Width(width).Height(fontSize + 15.5).PaddingX(pad).Gap(3).
		AlignItems(ui.Center).Justify(ui.Center).Shrink(0).Radius(ctrlRadius).Label(label)
	ink := colLabel
	if disabled {
		ink = colTextMuted
	} else if b.Hovered() {
		b = b.Background(colSurfaceHover)
		ink = colAccent
	}
	b = nsTooltip(c, b.Disabled(disabled), tip).OnClick(click)
	return b.Children(func() {
		if glyph != "" {
			nsIcon(c, glyph, fontSize+2.5, ink)
		}
		ui.Text(c, label).FontSize(fontSize).FontWeight(weightRegular).TextColor(ink).SingleLine().Shrink(0)
	})
}

// netAdapterGlyph 取网卡类别对应的图标名。
func netAdapterGlyph(ad netcfg.Adapter) string {
	switch ad.Category {
	case netcfg.CategoryWiFi:
		return "wifi"
	case netcfg.CategoryVPN:
		return "shield"
	case netcfg.CategoryVirtual:
		return "network"
	}
	if ad.IfType == 71 {
		return "wifi"
	}
	return "port"
}

// networkCommonPanel 绘制下部的常用方案卡：标题、搜索开关与全部方案入口，下方最多三行常用方案，
// 每行带彩色图标方块、名称、地址与独立的填入/应用按钮。推荐结果既标在对应行上，
// 也留在标题栏的推荐入口里，行不会因为推荐信息被挤掉。
func (a *App) networkCommonPanel(c *ui.Context, width, height float32) {
	compact := width < 340 || height < 212
	pad := netCardPadX(width)
	padY, gap := float32(8), float32(6)
	searchH, titleFont := float32(30), titleSize
	headH := float32(28)
	if compact {
		padY, gap = 6, 5
		searchH = 26
		headH = 26
	}
	if !compact && width > 405 {
		grow := min(float32(1), (width-405)/80)
		padY += 2 * grow
		gap += 2 * grow
		headH += 2 * grow
		searchH += 2 * grow
	}

	// Ctrl+F 只置 SearchFocus；搜索框因此展开，并获得本帧的焦点。
	if a.work.SearchFocus {
		a.work.SearchOpen = true
	}
	searchOpen := a.work.SearchOpen
	list := a.commonFilteredProfiles()

	topName, recTip := "", ""
	if a.work.PresetQuery == "" && !a.isLoading() {
		if result, err := a.computeRecommendations(time.Now()); err != nil {
			recTip = trf("main.presets.recommend_unavailable", map[string]string{"error": err.Error()})
		} else if len(result.Candidates) > 0 {
			top := result.Candidates[0]
			topName = top.ProfileName
			recTip = nsLabel("推荐：", "Recommended: ") + top.ProfileName
			if len(top.Reasons) > 0 {
				recTip += "\n" + nsLabel("原因：", "Reasons: ") + strings.Join(top.Reasons, nsLabel("、", ", "))
			}
		}
	}

	rows := len(list)
	if rows > 3 {
		rows = 3
	}
	// 固定扣掉边框、标题、分隔线、搜索框与所有列间距，剩余高度再平分给方案行。
	avail := height - 2 - 2*padY - headH - 1
	n := 2 + rows
	if searchOpen {
		avail -= searchH
		n++
	}
	avail -= gap * float32(n-1)
	rowH := float32(0)
	if rows > 0 {
		rowH = avail / float32(rows)
		if rowH > 60 {
			rowH = 60
		}
		if rowH < 36 {
			rowH = 36
		}
	}

	nsCard(c).Width(width).MinHeight(height).Shrink(0).AlignItems(ui.Stretch).Clip().
		PaddingX(pad).PaddingY(padY).Gap(gap).Children(func() {
		ui.Row(c).Height(headH).AlignItems(ui.Center).Gap(2).Children(func() {
			ui.Text(c, tr("main.presets.title")).FontSize(titleFont).FontWeight(weightHeading).
				TextColor(colText).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
			if recTip != "" {
				glyph := "flash"
				if topName == "" {
					glyph = "alert"
				}
				nsTooltip(c, nsAction(c, glyph, "", func() {
					a.openPresets()
					if topName != "" {
						a.recommendationSelect(topName)
						a.Pre.RecOpen = true
					}
				}).Label(nsLabel("查看推荐", "View recommendation")), recTip)
			}
			ui.Spacer(c).Grow(1)
			nsTooltip(c, nsAction(c, "search", "", func() {
				a.work.SearchOpen = !a.work.SearchOpen
				if a.work.SearchOpen {
					a.work.SearchFocus = true
				} else {
					a.work.PresetQuery = ""
					a.work.SearchFocus = false
				}
			}), nsLabel("搜索常用方案（Ctrl+F）", "Search common profiles (Ctrl+F)"))
			allTip := nsLabel("打开全部方案管理（Ctrl+O）", "Open all profiles (Ctrl+O)")
			if len(list) > rows {
				allTip += "\n" + trf("main.presets.more", map[string]string{"count": strconv.Itoa(len(list))})
			}
			netLinkAction(c, nsLabel("全部方案", "All"), allTip, a.openPresets)
		})
		ui.Box(c).Height(1).Shrink(0).Background(colBorderSoft)
		if searchOpen {
			field := textField(c, &a.work.PresetQuery, 0).Grow(1).Height(searchH).
				Placeholder(tr("main.presets.search"))
			if a.work.SearchFocus {
				field = field.Focus()
				a.work.SearchFocus = false
			}
		}
		if len(a.profiles) == 0 {
			iconSize, emptyTitleSize := float32(30), bodySize+0.5
			if compact {
				iconSize, emptyTitleSize = 26, bodySize
			}
			innerW := width - 2 - 2*pad
			ui.Column(c).Grow(1).AlignItems(ui.Center).Justify(ui.Center).Gap(5).Children(func() {
				nsIcon(c, "layers", iconSize, colTextMuted.Mix(colSurface, .55))
				ui.Text(c, tr("main.presets.empty_title")).
					FontSize(emptyTitleSize).FontWeight(weightMedium).TextColor(colText).
					TextAlign(ui.Center).SingleLine()
				ui.Text(c, tr("main.presets.empty")).
					FontSize(hintSize).TextColor(colTextMuted).TextAlign(ui.Center).Wrap().Width(innerW)
			})
			return
		}
		if len(list) == 0 {
			netHintLine(c, tr("main.presets.no_match"))
			return
		}
		for i := 0; i < rows; i++ {
			p := list[i]
			a.networkCommonRow(c, p, i, rowH, compact, p.Name == topName, recTip)
		}
	})
}

// networkCommonRow 是常用方案的一行：彩色图标方块、名称与地址、推荐标记，以及独立的填入和应用。
func (a *App) networkCommonRow(c *ui.Context, p model.Profile, index int, rowH float32, compact, recommended bool, recTip string) {
	pref := a.Pre.Prefs.Pref(p.Name)
	color := profileColorUI(pref.ColorTag)
	if model.NormalizeProfileColorTag(pref.ColorTag) == model.ProfileColorNone {
		// 没有颜色标签时按行序轮流取主题色，让每行的图标方块都有可区分的底色。
		palette := [...]ui.Color{colAccent, ui.Hex("#8255ce"), colSuccess, colWarn}
		color = palette[index%len(palette)]
	}
	addr := p.PrimaryIP()
	if p.DHCP {
		addr = nsLabel("自动获取 (DHCP)", "Automatic (DHCP)")
	} else if addr == "" {
		addr = nsLabel("未配置 IP", "No IP configured")
	}
	sub := addr
	if p.Location != "" {
		sub = p.Location + " " + addr
	}
	glyph := "server"
	if p.DHCP {
		glyph = "wifi"
	} else if p.Location != "" {
		glyph = "building"
	}
	tileSize := float32(36)
	nameSize, subSize := bodySize, hintSize+0.5
	rowGap := float32(8)
	tileIcon, badgeFont, badgeH, badgePadX := float32(18), float32(11), float32(18), float32(6)
	if compact {
		tileSize = 28
		nameSize, subSize = 13, 11.5
		rowGap = 6
		tileIcon, badgeFont, badgeH, badgePadX = 16, 10.5, 16, 5
	}
	tip := p.Name + "\n" + sub
	nsTooltip(c, ui.Row(c).Key("ns-common-"+strconv.Itoa(index)+"-"+p.Name).Height(rowH).Gap(rowGap).AlignItems(ui.Center).
		Radius(ctrlRadius), tip).Children(func() {
		ui.Box(c).Size(tileSize, tileSize).Shrink(0).Background(colSurface.Mix(color, .1)).Radius(tileSize / 4).
			AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			nsIcon(c, glyph, tileIcon, color)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
			ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, p.Name).FontSize(nameSize).FontWeight(weightHeading).TextColor(colText).
					SingleLine().Ellipsis("…").MinWidth(0).Grow(1)
				if recommended {
					nsTooltip(c, ui.Row(c).Height(badgeH).PaddingX(badgePadX).AlignItems(ui.Center).Radius(badgeH/2).
						Background(colSurfaceHover), recTip).Children(func() {
						ui.Text(c, nsLabel("推荐", "Top")).FontSize(badgeFont).FontWeight(weightHeading).
							TextColor(colAccent).SingleLine()
					})
				}
			})
			nsTooltip(c, ui.Text(c, sub).FontSize(subSize).TextColor(colTextMuted).SingleLine().Ellipsis("…").
				MinWidth(0), sub)
		})
		nsTooltip(c, nsAction(c, "", nsLabel("填入", "Fill"), func() { a.loadProfileIntoDraft(p) }).
			Disabled(a.busyNow()), nsLabel("只填入表单草稿，不写入系统；确认后点「预览变更」", "Fill the form draft only, nothing is written; confirm with Apply"))
		nsTooltip(c, nsAction(c, "", nsLabel("应用", "Apply"), func() { a.applyProfile(p) }).TextColor(colAccent).FontWeight(weightHeading).
			Disabled(a.busyNow()), nsLabel("通过统一计划预览并确认后应用到当前网卡", "Preview through the unified plan and apply to the current adapter after confirmation"))
	})
}

// netLinkAction 是带尾部箭头图标的透明跳转按钮，用在卡片标题栏。
func netLinkAction(c *ui.Context, label, tip string, click func()) ui.Element {
	b := ui.ButtonBase(c).Height(28).PaddingX(6).Gap(5).AlignItems(ui.Center).Radius(ctrlRadius)
	ink := colAccent
	if b.Hovered() {
		b = b.Background(colSurfaceHover)
		ink = colAccentHover
	}
	b = nsTooltip(c, b.OnClick(click), tip)
	return b.Children(func() {
		ui.Text(c, label).FontSize(bodySize - 0.5).FontWeight(weightRegular).TextColor(ink).SingleLine()
		nsIcon(c, "right", 14, ink)
	})
}

// netHintLine 是常用方案卡没有匹配项时的整行提示，占满剩余高度并可换行。
func netHintLine(c *ui.Context, text string) {
	ui.Row(c).Grow(1).AlignItems(ui.Start).Children(func() {
		ui.Text(c, text).FontSize(hintSize).TextColor(colTextMuted).Wrap().MinWidth(0).Grow(1)
	})
}
