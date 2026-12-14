package ui

import (
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"netshift/internal/assets"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/routing"
	"netshift/internal/store"
)

// fitToWorkArea clamps a desired window size (and minimum size) to the current
// display's available work area in DIPs so no dialog ever overflows a scaled
// screen (e.g. 125% / 150% DPI laptops).
func fitToWorkArea(wantW, wantH, minW, minH int) (w, h, outMinW, outMinH int) {
	w, h = wantW, wantH
	workW, workH, _ := netcfg.WorkAreaDIPs()
	if workW > 0 && workH > 0 {
		if maxW := workW - 48; maxW > 320 && w > maxW {
			w = maxW
		}
		if maxH := workH - 48; maxH > 240 && h > maxH {
			h = maxH
		}
	}
	outMinW = minInt(w, minW)
	outMinH = minInt(h, minH)
	return w, h, outMinW, outMinH
}

// openWindow shows a window of the app, creating it the first time, sized to
// fit both its content and the screen's work area.
func (a *App) openWindow(key, title string, wantW, wantH, minW, minH int, view func(*ui.Context)) *mygo.Window {
	a.localeEnsureLoaded()
	a.localeRememberWindowTitle(key, title)
	title = a.localeWindowTitle(key, title)
	if w, ok := a.wins[key]; ok && w != nil && !w.IsDestroyed() {
		w.Show()
		w.Focus()
		w.Invalidate()
		return w
	}
	a.appearanceEnsureLoaded()
	geom := a.fitWindowFor(key, wantW, wantH, minW, minH)
	a.rememberWindowPlacement(key, model.WindowPlacement{X: geom.X, Y: geom.Y, Width: geom.Width, Height: geom.Height, Maximized: geom.Maximized})
	w := mygo.NewWindow(mygo.WindowOptions{
		Title:     title,
		X:         geom.X,
		Y:         geom.Y,
		Width:     geom.Width,
		Height:    geom.Height,
		Maximized: geom.Maximized,
		Parent:    a.main,
		MinWidth:  geom.MinWidth,
		MinHeight: geom.MinHeight,
		Content:   ui.View(view),
	})
	_ = w.SetIcon(assets.IconPNG)
	a.wins[key] = w
	a.hookWindow(key, w)
	w.OnClosed(func() {
		if key == "ping" {
			a.stopPing()
		}
		if a.wins[key] == w {
			delete(a.wins, key)
		}
	})
	return w
}

// closeWindow closes a window of the app by key.
func (a *App) closeWindow(key string) {
	if key == "ping" {
		a.stopPing()
	}
	if w, ok := a.wins[key]; ok && w != nil && !w.IsDestroyed() {
		w.Close()
	}
	delete(a.wins, key)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// IdealAdvancedSize returns the ideal size of the advanced options window
// based on the number of rows currently configured.
func (a *App) IdealAdvancedSize() (int, int) {
	rows := len(a.Adv.IPs)
	if len(a.Adv.GWs) > rows {
		rows = len(a.Adv.GWs)
	}
	if len(a.Adv.DNS) > rows {
		rows = len(a.Adv.DNS)
	}
	h := 480
	if rows > 4 {
		h += (rows - 4) * 34
		if h > 640 {
			h = 640
		}
	}
	return 760, h
}

// IdealPresetsSize returns the ideal size of the presets manager window.
func (a *App) IdealPresetsSize() (int, int) {
	return 960, 640
}

// IdealRouteSize returns the ideal size of the split-routing window, adapting
// width to the current adapter's name length; the height leaves room for the
// candidate networks, the selected ones and the command preview.
func (a *App) IdealRouteSize() (int, int) {
	w := 800
	if ad := a.currentAdapter(); ad.Name != "" {
		need := int(estimateLabelWidthDIP(ad.Name)) + 420
		if need > w {
			w = need
		}
		if w > 980 {
			w = 980
		}
	}
	h := 840
	if a.Route.Output != "" {
		h = 860
	}
	return w, h
}

// openAdvanced shows the advanced options window.
func (a *App) openAdvanced() {
	a.syncFormToAdvanced()
	w, h := a.IdealAdvancedSize()
	a.openWindow("advanced", "高级选项 - NetShift", w, h, 680, 460, a.AdvancedView)
}

// openPresets shows the presets window.
func (a *App) openPresets() {
	w, h := a.IdealPresetsSize()
	a.openWindow("presets", "预设配置方案 - NetShift", w, h, 880, 560, a.PresetsView)
}

// openToolbox shows the toolbox window.
func (a *App) openToolbox() {
	a.openWindow("toolbox", "工具箱 - NetShift", 480, 636, 440, 500, a.ToolboxView)
}

// openDiag shows the network connectivity diagnostic window.
func (a *App) openDiag() {
	a.overviewRefreshTableAsync()
	if ad := a.currentAdapter(); len(ad.Gateways) > 0 && a.Diag.PortHost == "192.168.1.1" {
		a.Diag.PortHost = ad.Gateways[0]
	}
	a.openWindow("diag", "网络连通性诊断 - NetShift", 680, 600, 580, 480, a.DiagView)
}

// openSysNet shows the Windows system proxy & hosts file manager window.
func (a *App) openSysNet() {
	a.loadSysNet()
	a.openWindow("sysnet", "代理与 Hosts 管理 - NetShift", 760, 580, 660, 480, a.SysNetView)
}

// openSubnet shows the subnet calculator.
func (a *App) openSubnet() {
	a.recalcSubnet()
	a.ensureSubnetRecent()
	a.openWindow("subnet", "子网掩码计算器 - NetShift", 760, 760, 620, 500, a.SubnetView)
}

// openPing shows the C-class ping screen.
func (a *App) openPing() {
	if a.Ping.Prefix == "" {
		ip := a.currentAdapter().CurrentIP()
		if i := lastDot(ip); i > 0 {
			a.Ping.Prefix = ip[:i]
		} else {
			a.Ping.Prefix = "192.168.1"
		}
	}
	a.openWindow("ping", "C网群Ping器 - NetShift", 772, 712, 720, 580, a.PingView)
}

// openRoute shows the split-routing screen. The first time, with nothing
// selected, the first candidate network is selected so the preview has
// something to show; the custom field stays empty for adding more.
func (a *App) openRoute() {
	a.seedRouteTargets()
	w, h := a.IdealRouteSize()
	a.openWindow("route", "内网分流路由 - NetShift", w, h, 720, 580, a.RouteView)
}

// seedRouteTargets prepares the split-routing state for the window: the
// default selection the first time — the first candidate network, the
// default route kept unless the user asks otherwise — the mask dropdown
// aligned with the mask field, a preview computed from the current adapter
// and, with a window, a table read that checks the preview against the live
// table once it completes.
func (a *App) seedRouteTargets() {
	ad := a.currentAdapter()
	if len(a.Route.Targets) == 0 && strings.TrimSpace(a.Route.Net) == "" {
		cands := routeCandidates(ad.CurrentIP())
		first := ""
		if len(cands) > 0 {
			a.Route.Targets = []routing.Target{{Net: cands[0].Net, Mask: cands[0].Mask}}
			first = cands[0].Net
		}
		a.Route.Mask = "255.255.255.0"
		a.Route.MaskChoice = maskLabel(a.Route.Mask)
		a.Route.NetChoice = "（手动填写）"
		a.Route.Gateway = routing.GatewayFor(ad.Gateways, a.savedGatewayForLocation(), first)
		// The default route stays unless the user unticks the box: the
		// batch script's delete-everything default took the other adapter's
		// default route down with it more than once.
		a.Route.KeepDefault = true
	} else {
		if a.Route.Mask == "" {
			a.Route.Mask = "255.255.255.0"
		}
		if a.Route.MaskChoice == "" {
			a.Route.MaskChoice = maskLabel(a.Route.Mask)
		}
		if a.Route.NetChoice == "" {
			a.Route.NetChoice = "（手动填写）"
		}
	}
	a.computeRoute()
	if a.main != nil {
		a.refreshRoutePreview()
	}
}

// openLog shows the operation log viewer.
func (a *App) openLog() {
	a.reloadLog()
	a.openWindow("log", "操作日志 - NetShift", 740, 540, 600, 420, a.LogView)
}

// openDHCPHistory shows the DHCP lease history window.
func (a *App) openDHCPHistory() {
	a.openWindow("dhcp-history", "DHCP 历史记录 - NetShift", 920, 640, 800, 500, a.DHCPHistoryView)
}

// openSnapshotHistory shows the configuration history window, with the
// records of the selected adapter's history in view.
func (a *App) openSnapshotHistory() {
	a.snapshotHistoryFocus()
	a.openWindow("snapshots", "配置历史与恢复 - NetShift", 1000, 720, 820, 520, a.SnapshotHistoryView)
}

// snapshotHistoryFocus narrows the history window to the selected adapter
// when that adapter has a history; otherwise the filter stays as it was.
func (a *App) snapshotHistoryFocus() {
	ad := a.currentAdapter()
	if ad.Name == "" {
		return
	}
	for _, h := range a.snapshotHistories() {
		if store.SnapshotKey(h.Adapter.GUID) == store.SnapshotKey(ad.GUID) {
			a.Snap.Adapter = ad.Name
			return
		}
	}
}

// openAbout shows the about window.
func (a *App) openAbout() {
	a.openWindow("about", "关于 NetShift", 540, 440, 480, 400, a.AboutView)
}

func lastDot(s string) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == '.' {
			return i
		}
	}
	return -1
}
