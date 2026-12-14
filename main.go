// Command netshift is a Windows native network configuration and operations
// toolbox written in Go with mygo's native UI. Inspired by kn007's IP 地址修改器
// 5.0 and mulNetworkTest.bat, it manages adapters, IPv4/DNS, computer name,
// workgroup, MAC address, presets, split routing, diagnostics, proxy and hosts.
package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"netshift/internal/assets"
	"netshift/internal/launch"
	"netshift/internal/netcfg"
	"netshift/internal/store"
	appui "netshift/internal/ui"
)

// version is shown in the status bar and the about window.
const version = "0.2.0"

const (
	appTitle = "NetShift · 网络配置工具箱"
)

func main() {
	// Text stays crisp on a scaled display: ask for real pixels first.
	netcfg.EnableDPIAwareness()

	exe, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	dir := filepath.Dir(exe)

	// The window needs Windows 10 1607+ and the system's Direct3D/DirectWrite
	// libraries; say so in Chinese rather than failing inside the UI toolkit.
	// NETSHIFT_SKIP_COMPAT=1 bypasses the check for special debugging setups.
	if os.Getenv("NETSHIFT_SKIP_COMPAT") == "" {
		if err := netcfg.CheckCompatibility(); err != nil {
			netcfg.MessageBox(appTitle, "NetShift 无法在此系统上启动\n\n"+err.Error())
			return
		}
	}

	// Single instance is now resolved after the I1 data location: a short
	// bootstrap lock serializes location resolution/migration across all
	// accounts sharing this executable, then the lock is per resolved data
	// directory. Normal users start directly; elevation is only requested by
	// an explicit user action in the window and never forwards command-line
	// arguments or replays writes.
	coord := launch.NewCoordinator(launch.NewBackend())
	var location store.DataLocation
	var locErr error
	var wakeMu sync.Mutex
	var appRef *appui.App
	var wakePending bool
	onWake := func() {
		wakeMu.Lock()
		app := appRef
		if app == nil {
			wakePending = true
		}
		wakeMu.Unlock()
		if app != nil {
			app.WakeFromSecondInstance()
		}
	}
	resolve := func() (string, error) {
		loc, err := store.StartupLocation(dir)
		location, locErr = loc, err
		if loc.Dir == "" {
			loc.Dir = dir
		}
		if err != nil && !loc.Pending {
			return "", err
		}
		return filepath.Clean(loc.Dir), nil
	}
	already, _, err := coord.Startup(dir, resolve, onWake)
	if err != nil {
		if locErr != nil {
			netcfg.MessageBox(appTitle, locErr.Error())
		} else {
			netcfg.MessageBox(appTitle, "启动单实例检查失败："+err.Error())
		}
		return
	}
	defer coord.Close()
	if already {
		return
	}
	if locErr != nil {
		netcfg.MessageBox(appTitle, locErr.Error())
		if !location.Pending {
			return
		}
		location.Problem = locErr.Error()
	}

	app := appui.NewShell(location.Dir, version)
	app.DataLocation = location
	app.SetLaunchController(coord)
	if err := app.LoadAppearance(); err != nil {
		log.Printf("外观设置读取失败，使用默认外观：%v", err)
	}
	wantW, wantH := app.IdealMainSize()
	mygo.App.WhenReady(func() {
		// mygo is ready now: re-read the real system theme and apply the
		// saved source/tokens before the first window is created.
		app.RefreshAppearanceAfterReady()
		if err := app.LoadLaunchState(); err != nil {
			log.Printf("启动设置读取失败，使用默认值：%v", err)
		}
		geom := app.MainWindowGeometry(wantW, wantH, 680, 480)
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:     app.MainWindowTitle(),
			X:         geom.X,
			Y:         geom.Y,
			Width:     geom.Width,
			Height:    geom.Height,
			Maximized: geom.Maximized,
			MinWidth:  geom.MinWidth,
			MinHeight: geom.MinHeight,
			Content:   ui.View(app.MainView),
		})
		// mygo treats X=0,Y=0 as "center on the primary display", which
		// would lose a remembered top-left placement at the origin.
		if geom.X == 0 && geom.Y == 0 && !geom.Maximized {
			win.SetPosition(0, 0)
		}
		_ = win.SetIcon(assets.IconPNG)
		app.HookMainWindow(win)
		app.SetMainWindow(win)
		wakeMu.Lock()
		appRef = app
		pending := wakePending
		wakeMu.Unlock()
		if pending {
			app.WakeFromSecondInstance()
		}
		app.StartAppearanceWatch()
		app.SetupTray()
		app.Start(func() { fitWindowToAdapters(win, geom.Width, geom.Height, app) })
	})
	if err := mygo.App.Run(); err != nil {
		_ = coord.Close()
		netcfg.MessageBox(appTitle, fmt.Sprintf("启动失败：%v", err))
		log.Fatal(err)
	}
}

// fitWindowToAdapters widens a default first-open main window once the
// adapters are known and the longest visible label needs more room than the
// width the window opened with (the shell knows no adapter yet). A memorized,
// moved/resized or maximized window is left alone; the grown width is
// re-clamped and centered in the work area of the display it is on.
func fitWindowToAdapters(win *mygo.Window, openedW, openedH int, app *appui.App) {
	if win == nil || win.IsDestroyed() {
		return
	}
	app.FitMainWindowToAdapters(win, openedW, openedH)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// windowSize adapts the desired main window size (computed from adapter label
// length) to the screen's available work area in DIPs, so long adapter names
// display in full whenever the display has room while never overflowing.
func windowSize(wantW, wantH int) (int, int) {
	w, h, scale := netcfg.WorkAreaDIPs()
	if w <= 0 || h <= 0 {
		return wantW, wantH
	}
	width, height := wantW, wantH
	if maxW := w - 48; width > maxW {
		width = maxW
	}
	if maxH := h - 48; height > maxH {
		height = maxH
	}
	// The main view is responsive down to a single scrolling column; keep
	// the window usable on small or highly scaled screens.
	if width < 680 {
		width = 680
	}
	if height < 480 {
		height = 480
	}
	if os.Getenv("NETSHIFT_NO_ELEVATE") != "" {
		log.Printf("窗口 %dx%d DIP（理想 %dx%d）：可用工作区 %dx%d DIP（缩放 %v）", width, height, wantW, wantH, w, h, scale)
	}
	return width, height
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
