package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"

	"netshift/internal/assets"
)

// SetupTray creates the Windows notification-area tray icon with quick preset
// switching, DHCP restore and window show/quit actions. While the first load
// runs the menu says so and offers nothing that writes.
func (a *App) SetupTray() {
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:      "com.oayy.netshift.tray",
		Icon:    assets.IconPNG,
		ToolTip: "NetShift · 网络配置工具箱",
		Menu:    a.buildTrayMenu(),
	})
	if err != nil {
		return
	}
	tray.OnClick(func() {
		a.showMainWindow()
	})
	a.tray = tray
	// The menu just built is the current content; it is rebuilt only when
	// that changes.
	a.trayFP = a.trayFingerprint()
}

// RefreshTrayMenu rebuilds the tray context menu when its content — the
// active adapter, the saved profiles, the loading state — changed since it
// was last built; an unchanged menu is left alone, so a refresh that found
// nothing new costs no rebuild.
func (a *App) RefreshTrayMenu() {
	if a.isClosed() {
		return
	}
	fp := a.trayFingerprint()
	if fp == a.trayFP {
		return
	}
	a.trayFP = fp
	menu := a.buildTrayMenu()
	if a.setTrayMenu != nil {
		a.setTrayMenu(menu)
		return
	}
	if a.tray == nil {
		return
	}
	a.tray.SetMenu(menu)
}

// trayFingerprint is everything the tray menu shows or would apply: the
// loading state, the active adapter's identity, and for each listed
// profile its name, its address mode, and the addresses, gateways and DNS
// servers a click would write — so a profile edited after the menu was
// built rebuilds it even when its label did not change. Usage is left out:
// it changes every click and does not change what the menu applies.
func (a *App) trayFingerprint() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%v|", a.Loading)
	if ad, ok := a.currentAdapterOK(); ok {
		fmt.Fprintf(&b, "%s|%s|", ad.GUID, ad.Label())
	} else {
		b.WriteString("|")
	}
	for i, p := range a.profiles {
		if i >= 8 {
			break
		}
		fmt.Fprintf(&b, "%s|%s|%s|%v|%v|%v|%v|%v;", p.Name, p.Location, p.Computer, p.DHCP, p.IPv4, p.Masks, p.Gateways, p.DNS)
	}
	return b.String()
}

// applyProfileNamed applies the saved profile named name as it is now, not
// as it was when the menu item was built: a profile edited in between is
// applied with its current addresses, gateways and DNS, and one that is
// gone is refused.
func (a *App) applyProfileNamed(name string) {
	p := a.profileNamed(name)
	if p == nil {
		a.setStatus("✗ 未找到方案「" + name + "」，未执行")
		return
	}
	a.applyProfile(p.Clone())
}

func (a *App) showMainWindow() {
	if a.main == nil || a.main.IsDestroyed() {
		return
	}
	if a.main.IsMinimized() {
		a.main.Restore()
	}
	a.main.Show()
	a.main.Focus()
}

func (a *App) buildTrayMenu() *mygo.Menu {
	a.menuBuilds++
	adLabel := "当前网卡：无"
	if ad, ok := a.currentAdapterOK(); ok {
		adLabel = "网卡：" + ad.Label()
	}
	if a.Loading {
		adLabel = "网卡：正在加载…"
	}
	items := []*mygo.MenuItem{
		{
			Label: "显示主窗口",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) { a.showMainWindow() },
		},
		{
			Label:    adLabel,
			Disabled: true,
		},
		mygo.Separator(),
	}

	if a.Loading {
		items = append(items, &mygo.MenuItem{Label: "（正在读取方案与网卡…）", Disabled: true})
	} else if len(a.profiles) == 0 {
		items = append(items, &mygo.MenuItem{
			Label:    "（暂无预设方案）",
			Disabled: true,
		})
	} else {
		limit := len(a.profiles)
		if limit > 8 {
			limit = 8
		}
		for i := 0; i < limit; i++ {
			// The item remembers the profile's name — its stable identity — and
			// applies whatever that name holds when it is clicked.
			name := a.profiles[i].Name
			sub := "DHCP"
			if !a.profiles[i].DHCP && a.profiles[i].PrimaryIP() != "" {
				sub = a.profiles[i].PrimaryIP()
			}
			items = append(items, &mygo.MenuItem{
				Label: fmt.Sprintf("切换方案：%s (%s)", name, sub),
				Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					a.applyProfileNamed(name)
				},
			})
		}
	}

	items = append(items,
		mygo.Separator(),
		&mygo.MenuItem{
			Label:    "恢复自动获取 (DHCP)",
			Disabled: a.Loading,
			Click:    func(_ *mygo.MenuItem, _ *mygo.Window) { a.applyDHCP() },
		},
		&mygo.MenuItem{
			Label: "网络连通性诊断",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.showMainWindow()
				a.openDiag()
			},
		},
		&mygo.MenuItem{
			Label: "代理与 Hosts 管理",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.showMainWindow()
				a.openSysNet()
			},
		},
		&mygo.MenuItem{
			Label:    "刷新网卡数据",
			Disabled: a.Loading,
			Click:    func(_ *mygo.MenuItem, _ *mygo.Window) { a.refreshData() },
		},
		mygo.Separator(),
		&mygo.MenuItem{
			Label: "退出程序",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				// Temporary configurations pending: the main window asks what to
				// do with them first (RequestQuit); otherwise quitApp at once.
				a.RequestQuit(a.quitApp)
			},
		},
	)
	return mygo.NewMenu(items)
}
