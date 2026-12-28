package ui

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
	"netshift/internal/model"
)

// c.Size 是缩放后的内容尺寸。先恢复窗口的实际 DIP，可避免来回调整时重复放大。
// 以 1200 × 710 为基准，每档 5%。宽屏受高度限制，窄屏不缩小原有控件。
func mainWindowZoom(width, height float32) float32 {
	ratio := min(float32(math.Round(float64(width)))/1200, float32(math.Round(float64(height)))/710)
	return min(float32(2.5), max(float32(1), float32(math.Round(float64(ratio*20)))/20))
}

// 主窗按可用宽度排列，状态栏和导航栏不随内容滚动。
func (a *App) MainView(c *ui.Context) {
	useTheme(c)
	a.localeEnsureLoaded()
	width, height := c.Size()
	zoom := c.Zoom()
	if target := mainWindowZoom(width*zoom, height*zoom); target != zoom {
		c.SetZoom(target)
		return
	}
	if a.work.page == pageNetwork {
		a.recordFormUndoTick()
	}
	a.mainShortcuts(c)
	bodyW := width - 2*networkSideInset(width)
	m := workspaceMetricsFor(bodyW)
	a.work.Layout = m.layout
	bar := float32(52)
	if height < 600 || rowH < 30 {
		bar = 46
	} else if height >= 730 {
		bar = 60
	}
	bodyH := max(float32(100), height-bar-statusH)

	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		a.networkNavigation(c, width, bar)
		page := a.work.page
		ui.Column(c).Width(bodyW).Height(bodyH).AlignSelf(ui.Center).Shrink(0).Key(page).Children(func() {
			switch page {
			case pagePresets:
				a.presetsPage(c, true)
			case pageSnapshots:
				a.snapshotPageView(c, true)
			case pageToolbox:
				a.toolboxPage(c, bodyW, bodyH, true)
			case pageFirewall:
				a.fwWorkspaceView(c, bodyW, bodyH)
			default:
				a.networkPageBody(c, bodyW, bodyH, m)
			}
		})
		a.mainStatusBar(c)
	})
	if a.work.page != pageFirewall {
		a.windowNotices(c, "main")
	}
	a.networkDeviceDialogs(c)
	a.networkAuxDialogs(c)
	if a.paste.Open {
		a.pasteDialog(c)
	}
	if a.ConfirmRestart {
		res := ui.AlertDialog(c, &a.ConfirmRestart, nsLabel("确认重启计算机", "Restart computer"),
			"重启将在 5 秒后开始，请确保已保存正在编辑的工作。\n确定立即重启计算机吗？",
			"取消", "立即重启")
		if res == 1 {
			a.restartComputer()
		}
	}
	if a.ConfirmShowVirtual {
		res := ui.AlertDialog(c, &a.ConfirmShowVirtual, "获取虚拟与 VPN 网卡", a.virtualShowDialogText(),
			"保持屏蔽", "获取并显示")
		if res == 1 {
			a.showVirtualVPN()
		}
	}
	// The unified apply path's questions: the IP conflict prompt and the
	// plan's preview dialog (apply_state.go).
	a.applyDialogs(c)
	// The configuration history's questions — a restore over external
	// changes, the exit with temporary configurations pending — are dialogs
	// of the main view itself, at its root.
	a.snapshotDialogs(c)
	if a.work.page == pageFirewall {
		a.fwDialogs(c)
		a.windowNotices(c, "main")
	}
}

// 两栏的宽度和高度都设有上限，宽高比异常时把剩余空间留在卡片外。
func (a *App) networkPageBody(c *ui.Context, width, bodyH float32, m workspaceMetrics) {
	if m.layout == layoutSingle {
		w := width - 2*m.padX
		ui.Scroll(c).Key("workspace-scroll-single").TrackScroll(&a.work.SingleScroll).Height(bodyH).Padding(m.pad, m.padX).Gap(m.gap).Children(func() {
			a.networkAdapterPanel(c, w, 276)
			a.networkEditor(c, w, 516)
			a.networkCommonPanel(c, w, 220)
		})
		return
	}
	innerH := min(bodyH-2*m.pad, float32(720))
	leftW := width - 2*m.padX - m.gap - m.rightWidth
	usable := innerH - m.gap
	cardH := max(float32(262), usable*.56)
	ui.Row(c).Height(bodyH).Padding(m.pad, m.padX).Gap(m.gap).AlignItems(ui.Center).Children(func() {
		ui.Scroll(c).Key("workspace-scroll-left").TrackScroll(&a.work.LeftScroll).Width(leftW).Height(innerH).Gap(m.gap).Children(func() {
			a.networkAdapterPanel(c, leftW, cardH)
			a.networkCommonPanel(c, leftW, max(float32(185), usable-cardH))
		})
		ui.Scroll(c).Key("workspace-scroll-right").TrackScroll(&a.work.RightScroll).Width(m.rightWidth).Height(innerH).Children(func() {
			a.networkEditor(c, m.rightWidth, innerH)
		})
	})
}

// virtualShowDialogText explains what showing the virtual and VPN adapters
// does, naming a few of them when the machine has any.
func (a *App) virtualShowDialogText() string {
	text := "是否获取并显示虚拟网卡与 VPN 网卡到适配器列表？\n\n"
	if a.HiddenVirtualCount == 0 {
		return text + "当前未检测到虚拟/VPN 网卡。开启后，下次刷新时检测到的虚拟/VPN 网卡也会自动纳入。"
	}
	text += fmt.Sprintf("当前检测到 %d 个虚拟/VPN 网卡", a.HiddenVirtualCount)
	if names := a.hiddenVirtualNames(3); len(names) > 0 {
		text += "（如 " + strings.Join(names, "、") + "…）"
	}
	return text + "。\n开启后这些网卡将加入下拉列表（排在物理网卡之后），可随时一键重新屏蔽。"
}

// hiddenVirtualNames returns up to n names of the hidden virtual and VPN
// adapters, for the dialog.
func (a *App) hiddenVirtualNames(n int) []string {
	var out []string
	for _, ad := range a.allAdapters {
		if !ad.VirtualOrVPN {
			continue
		}
		out = append(out, ad.Name)
		if len(out) == n {
			break
		}
	}
	return out
}

// formError reports the first validation error across the fields the form
// would apply: the address fields when the address is manual, the DNS
// fields when the DNS choice is manual. With nothing typed yet only the
// gateway and DNS entries are checked, so an empty address does not read as
// an error while the user is still filling the form in.
func (a *App) formError() error {
	addressManual := a.Form.Mode == formAddressManual
	dnsManual := a.Form.DNSChoice() == model.ModeManual
	if !addressManual && !dnsManual {
		return nil
	}
	if dnsManual && strings.TrimSpace(a.Form.DNS1) == "" && strings.TrimSpace(a.Form.DNS2) == "" && len(a.Adv.DNS) <= 2 {
		// 手动 with no server would clear the adapter's DNS; the user is
		// still filling the form in. The two form fields are the first two
		// advanced rows once synced, so a third row is a server of its own.
		return fmt.Errorf("请填写 DNS 服务器，或选择自动获取 DNS / DNS 保持不变")
	}
	p := a.Form.Profile("check", "", a.adapter)
	if !addressManual {
		p.IPv4, p.Masks, p.Gateways = nil, nil, nil
	}
	if !dnsManual {
		p.DNS = nil
	}
	if len(p.IPv4) == 0 && len(p.Masks) == 0 && len(p.Gateways) == 0 && len(p.DNS) == 0 {
		return nil
	}
	if len(p.IPv4) == 0 {
		for i, g := range p.Gateways {
			if err := model.ValidateIPv4(g.Addr); err != nil {
				return fmt.Errorf("第 %d 个网关：%w", i+1, err)
			}
		}
		for i, d := range p.DNS {
			if err := model.ValidateIPv4(d); err != nil {
				return fmt.Errorf("第 %d 个 DNS：%w", i+1, err)
			}
		}
		return nil
	}
	return p.Validate()
}

// AboutView draws the about window with the same Fluent header & statusBar.
func (a *App) AboutView(c *ui.Context) {
	useTheme(c)
	a.localeEnsureLoaded()
	headerRight := func() {
		pill(c, "v"+strings.TrimPrefix(a.Version(), "v"), colInfo, colInfoBg, colInfoBorder)
	}
	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		ui.Column(c).Grow(1).Padding(windowPad).Gap(colGap).Children(func() {
			panelHeader(c, tr("main.about.title"), 0, headerRight, func() {
				ui.Text(c, "灵感源于 kn007 的 IP 地址修改器 5.0 重制版，").FontSize(bodySize)
				ui.Text(c, "融合 mulNetworkTest.bat 的项目地点继承、内网分流路由、连通性诊断与代理/Hosts 管理。").FontSize(bodySize)
				ui.Divider(c)
				ui.Text(c, "支持系统：Windows 10 1607 (Build 14393) / Windows Server 2016 及以上 64 位系统").FontSize(hintSize).TextColor(colLabel)
				ui.Text(c, "含 Win10 LTSC / Win11；免安装 WebView2 / .NET / VC++ 运行库").FontSize(hintSize).TextColor(colTextMuted)
				ui.Text(c, "无独立显卡时自动回退 WARP 软件渲染").FontSize(hintSize).TextColor(colTextMuted)
				ui.Divider(c)
				ui.Text(c, "Crafted By OAyy").FontSize(hintSize).TextColor(colLabel)
				ui.Text(c, "Original Made By kn007  Blog: kn007.net").FontSize(hintSize).TextColor(colTextMuted)
				ui.Text(c, "技术栈：Go 1.27 + mygo 原生 GPU 渲染 UI").FontSize(hintSize).TextColor(colTextMuted)
			}).Grow(1)
		})
		statusBar(c, "就绪", a.Version(), false)
	})
}

func yesNo(b bool) string {
	if b {
		return "是"
	}
	return "否"
}
