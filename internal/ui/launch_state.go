package ui

import (
	"errors"
	"fmt"
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"netshift/internal/launch"
	"netshift/internal/store"
)

// LaunchController is the startup/elevation/login boundary injected by main.
// Tests substitute a fake implementation; no test touches real UAC, registry,
// mutexes or process launch.
type LaunchController interface {
	Elevate() error
	ElevationDisabled() bool
	IsElevated() bool
	OpenAtLogin() bool
	SetOpenAtLogin(open bool) error
}

// LaunchWriterGate is an optional controller capability reporting whether
// writes to the shared data directory are allowed right now.
type LaunchWriterGate interface {
	WriteBlocked() error
}

// LaunchWindow is the small window surface used by wake/close-to-tray, so
// tests can inject a fake instead of creating a native window.
type LaunchWindow interface {
	IsDestroyed() bool
	IsMinimized() bool
	Show()
	Hide()
	Focus()
	Restore()
}

type mygoLaunchWindow struct{ w *mygo.Window }

func (m mygoLaunchWindow) IsDestroyed() bool { return m.w == nil || m.w.IsDestroyed() }
func (m mygoLaunchWindow) IsMinimized() bool { return m.w != nil && m.w.IsMinimized() }
func (m mygoLaunchWindow) Show() {
	if m.w != nil {
		m.w.Show()
	}
}
func (m mygoLaunchWindow) Hide() {
	if m.w != nil {
		m.w.Hide()
	}
}
func (m mygoLaunchWindow) Focus() {
	if m.w != nil {
		m.w.Focus()
	}
}
func (m mygoLaunchWindow) Restore() {
	if m.w != nil {
		m.w.Restore()
	}
}

// LaunchState is the startup/close/login/elevation UI state and its
// injectable boundaries.
type LaunchState struct {
	Controller LaunchController

	Loaded         bool
	CloseToTray    bool
	OpenAtLogin    bool
	TrayUsable     bool
	ConfirmElevate bool
	Elevating      bool
	Err            string
	Notice         string

	// window, when non-nil, replaces the real main window for wake/close
	// behavior tests. quitForElevation lets tests observe the post-UAC quit
	// without calling mygo.App.Quit.
	window           LaunchWindow
	quitForElevation func()
	// wakePending is protected by App.mu: a second instance may signal before
	// the main window exists or while the first load is still running.
	wakePending bool
}

// SetLaunchController installs the production/fake launch controller.
func (a *App) SetLaunchController(c LaunchController) { a.Launch.Controller = c }

// LoadLaunchState reads launch preferences and queries the current login item
// state from the controller. It never changes the I1 data location.
func (a *App) LoadLaunchState() error {
	a.Launch.Loaded = false
	return a.loadLaunchStateNow()
}

func (a *App) launchEnsureLoaded() {
	if a.Launch.Loaded {
		return
	}
	_ = a.loadLaunchStateNow()
}

func (a *App) loadLaunchStateNow() error {
	if a.Launch.Loaded {
		return nil
	}
	a.Launch.Loaded = true
	a.Launch.CloseToTray = false
	a.Launch.OpenAtLogin = false
	a.Launch.Err = ""
	var prefs store.LaunchPrefs
	var err error
	if a.store == nil {
		err = fmt.Errorf("存储未初始化")
	} else {
		prefs, err = a.store.LoadLaunchPrefs()
	}
	if err != nil {
		a.Launch.Err = "读取启动设置失败：" + err.Error()
	} else {
		a.Launch.CloseToTray = prefs.CloseToTray
		a.Launch.OpenAtLogin = prefs.OpenAtLogin
	}
	if c := a.Launch.Controller; c != nil {
		a.Launch.OpenAtLogin = c.OpenAtLogin()
	}
	return err
}

func (a *App) launchPrefsSnapshot() store.LaunchPrefs {
	return store.LaunchPrefs{CloseToTray: a.Launch.CloseToTray, OpenAtLogin: a.Launch.OpenAtLogin}
}

func (a *App) saveLaunchPrefs(prefs store.LaunchPrefs) error {
	if a.store == nil {
		return fmt.Errorf("存储未初始化")
	}
	return a.store.SaveLaunchPrefs(prefs)
}

func (a *App) launchWindow() LaunchWindow {
	if a.Launch.window != nil {
		return a.Launch.window
	}
	if a.main == nil {
		return nil
	}
	return mygoLaunchWindow{w: a.main}
}

// launchIsElevated reports the effective elevation state for the panel and
// the write gate.
func (a *App) launchIsElevated() bool {
	if c := a.Launch.Controller; c != nil {
		return c.IsElevated()
	}
	return a.elevated
}

func (a *App) launchElevationDisabled() bool {
	if c := a.Launch.Controller; c != nil {
		return c.ElevationDisabled()
	}
	return os.Getenv("NETSHIFT_NO_ELEVATE") != ""
}

// LaunchRequireElevated reports a user-facing error when a system-changing
// write needs an administrator token. Coordinator write entries can call
// LaunchWriteBlocked() first (handoff/lock state for every write) and then
// LaunchRequireElevated() for writes that change Windows settings.
func (a *App) LaunchRequireElevated() error {
	if a.launchIsElevated() {
		return nil
	}
	return errors.New("当前以普通用户运行，修改系统配置需要先在外观与窗口的「启动、权限与关闭行为」中主动请求管理员模式并重启")
}

// LaunchIsElevated reports the effective administrator state for the
// coordinator's write interception helpers.
func (a *App) LaunchIsElevated() bool {
	return a.launchIsElevated()
}

// LaunchWriteBlocked reports why configuration writes are blocked during a
// startup/elevation handoff. Other write entries can call this before writing
// (it returns nil when writes may proceed).
func (a *App) LaunchWriteBlocked() error {
	a.mu.Lock()
	closed, elevating := a.closed, a.Launch.Elevating
	a.mu.Unlock()
	if closed {
		return errors.New("程序已关闭，不再写入")
	}
	if elevating {
		return launch.ErrLockUnavailable
	}
	if g, ok := a.Launch.Controller.(LaunchWriterGate); ok {
		return g.WriteBlocked()
	}
	return nil
}

// writeAccess 将实例所有权与系统权限分开。普通账户仍能编辑本地方案、
// 使用当前用户的代理设置。无窗口且未装载启动控制器的测试由注入后端执行。
func (a *App) writeAccess(admin bool) error {
	if err := a.LaunchWriteBlocked(); err != nil {
		return err
	}
	if admin && (a.Launch.Controller != nil || a.main != nil) {
		return a.LaunchRequireElevated()
	}
	return nil
}

func (a *App) permitWrite(admin bool) bool {
	if err := a.writeAccess(admin); err != nil {
		a.setStatus("✗ " + err.Error())
		return false
	}
	return true
}

// setCloseToTray applies and persists the close-window preference. Enabling it
// requires a usable tray; default remains false (close exits the app).
func (a *App) setCloseToTray(want bool) {
	if !a.permitWrite(false) {
		return
	}
	a.launchEnsureLoaded()
	if a.isClosed() {
		return
	}
	if want && !a.Launch.TrayUsable {
		a.Launch.Err = "托盘当前不可用，未启用关闭到托盘"
		a.setStatus("✗ 托盘当前不可用，未启用关闭到托盘；关闭主窗口仍将退出程序")
		a.invalidateAll()
		return
	}
	prefs := a.launchPrefsSnapshot()
	prefs.CloseToTray = want
	if err := a.saveLaunchPrefs(prefs); err != nil {
		a.Launch.Err = "保存关闭行为失败：" + err.Error()
		a.setStatus("✗ 保存关闭行为失败：" + err.Error())
		a.invalidateAll()
		return
	}
	a.Launch.CloseToTray = want
	a.Launch.Err = ""
	if want {
		a.setStatus("✓ 关闭主窗口时将最小化到托盘；托盘「退出程序」仍走退出保护")
	} else {
		a.setStatus("✓ 关闭主窗口时将退出程序（默认行为）")
	}
	a.invalidateAll()
}

// setOpenAtLogin enables or disables the current user's login startup entry
// through the injected boundary, verifies by query, then persists the choice.
// Any failure restores the prior state.
func (a *App) setOpenAtLogin(want bool) {
	if !a.permitWrite(false) {
		return
	}
	a.launchEnsureLoaded()
	if a.isClosed() {
		return
	}
	c := a.Launch.Controller
	if c == nil {
		a.Launch.Err = "登录启动控制未接入，无法修改"
		a.setStatus("✗ 登录启动控制未接入，无法修改")
		a.invalidateAll()
		return
	}
	prev := a.Launch.OpenAtLogin
	if err := c.SetOpenAtLogin(want); err != nil {
		a.Launch.OpenAtLogin = prev
		a.Launch.Err = "设置登录启动失败：" + err.Error()
		a.setStatus("✗ 设置当前账户登录启动失败：" + err.Error())
		a.invalidateAll()
		return
	}
	if actual := c.OpenAtLogin(); actual != want {
		rbErr := c.SetOpenAtLogin(prev)
		a.Launch.OpenAtLogin = c.OpenAtLogin()
		msg := "设置登录启动后核对失败"
		if rbErr != nil {
			msg += "；恢复系统登录项失败：" + rbErr.Error()
		} else if a.Launch.OpenAtLogin != prev {
			msg += "；原状态未能恢复"
		} else {
			msg += "，已恢复原状态"
		}
		a.Launch.Err = msg
		a.setStatus("✗ " + msg)
		a.invalidateAll()
		return
	}
	prefs := a.launchPrefsSnapshot()
	prefs.OpenAtLogin = want
	if err := a.saveLaunchPrefs(prefs); err != nil {
		rbErr := c.SetOpenAtLogin(prev)
		a.Launch.OpenAtLogin = c.OpenAtLogin()
		msg := "保存登录启动偏好失败：" + err.Error()
		if rbErr != nil {
			msg += "；恢复系统登录项失败：" + rbErr.Error()
		} else if a.Launch.OpenAtLogin != prev {
			msg += "；原状态未能恢复"
		}
		a.Launch.Err = msg
		a.setStatus("✗ " + msg)
		a.invalidateAll()
		return
	}
	a.Launch.OpenAtLogin = want
	a.Launch.Err = ""
	if want {
		a.setStatus("✓ 已启用当前账户登录启动（仅当前用户，可在此页或任务管理器关闭）")
	} else {
		a.setStatus("✓ 已关闭当前账户登录启动（已移除当前用户启动项）")
	}
	a.invalidateAll()
}

// requestElevation opens the explicit impact confirmation dialog. It never
// calls UAC directly and honors NETSHIFT_NO_ELEVATE.
func (a *App) requestElevation() {
	if a.isClosed() || a.Launch.Elevating || a.Launch.ConfirmElevate {
		return
	}
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能请求管理员模式")
		return
	}
	if a.busyNow() {
		a.setStatus("⚠ 当前操作尚未完成，暂不能请求管理员模式")
		return
	}
	if a.launchIsElevated() {
		a.setStatus("当前已是管理员身份，无需重启提权")
		return
	}
	if a.launchElevationDisabled() {
		a.setStatus("已禁用提权请求（NETSHIFT_NO_ELEVATE），未发起 UAC")
		return
	}
	if a.Launch.Controller == nil {
		a.setStatus("✗ 启动控制未接入，无法请求管理员模式")
		return
	}
	a.Launch.ConfirmElevate = true
	a.setStatus("请确认请求管理员模式并重启的影响")
	a.invalidateAll()
}

// confirmElevationRequest runs the handoff after the user confirmed the
// explicit restart/draft-impact dialog. In production the blocking UAC call
// runs off the UI thread; headless tests run it synchronously so fake
// controller results are deterministic.
func (a *App) confirmElevationRequest() {
	a.Launch.ConfirmElevate = false
	if a.isClosed() || a.Launch.Elevating {
		return
	}
	c := a.Launch.Controller
	if c == nil {
		a.setStatus("✗ 启动控制未接入，无法请求管理员模式")
		return
	}
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能请求管理员模式")
		return
	}
	if a.launchIsElevated() {
		a.setStatus("当前已是管理员身份，无需重启提权")
		return
	}
	if a.launchElevationDisabled() {
		a.setStatus("已禁用提权请求（NETSHIFT_NO_ELEVATE），未发起 UAC")
		return
	}
	// 对话框打开后仍可能有任务启动或用户切换到临时环境。
	if !a.permitWrite(false) {
		return
	}
	if a.busyNow() || a.ApplyBusy() || a.Log.exporting || a.Apply.Pending != nil || a.Snap.ExitOpen {
		a.setStatus("当前操作或确认尚未完成，请完成后再请求管理员模式")
		return
	}
	if a.DataLocation.Pending {
		a.setStatus("请先完成或取消数据迁移计划，再请求管理员模式")
		return
	}
	if err := a.flushDHCPHistory(); err != nil {
		a.setStatus("DHCP 历史保存失败，已暂停重启：" + err.Error())
		return
	}
	if err := a.flushWindowPlacements(); err != nil {
		a.setStatus("窗口位置保存失败，已暂停重启：" + err.Error())
		return
	}
	a.mu.Lock()
	a.Launch.Elevating = true
	a.busy++
	a.Launch.Err = ""
	a.Launch.Notice = ""
	a.mu.Unlock()
	a.invalidateAll()
	if a.main == nil {
		a.finishElevationRequest(c.Elevate())
		return
	}
	go func() {
		err := c.Elevate()
		if a.isClosed() {
			return
		}
		a.post(func() { a.finishElevationRequest(err) })
	}()
}

func (a *App) finishElevationRequest(err error) {
	if a.isClosed() {
		return
	}
	if err != nil {
		a.mu.Lock()
		if a.busy > 0 {
			a.busy--
		}
		a.Launch.Elevating = false
		a.mu.Unlock()
		if errors.Is(err, launch.ErrElevationDisabled) {
			a.setStatus("已禁用提权请求（NETSHIFT_NO_ELEVATE），未发起 UAC")
		} else if gateErr := a.LaunchWriteBlocked(); gateErr != nil {
			a.Launch.Err = err.Error()
			a.setStatus("✗ 未能恢复实例锁，已禁止写入，请关闭当前窗口：" + err.Error())
		} else {
			a.Launch.Err = err.Error()
			a.setStatus("✗ 请求管理员模式失败或已取消，当前实例继续运行：" + err.Error())
		}
		a.invalidateAll()
		return
	}
	// Success: keep the write gate/elevation state closed and quit this
	// instance; the elevated process owns the lock and no writes are replayed.
	a.setStatus("已将管理员启动请求交给系统，正在退出当前实例…")
	a.quitAfterElevationRequest()
}

func (a *App) quitAfterElevationRequest() {
	if a.Launch.quitForElevation != nil {
		a.Launch.quitForElevation()
		return
	}
	a.Snap.mu.Lock()
	a.Snap.exitOK = true
	a.Snap.mu.Unlock()
	a.quitApp()
}

// mainCloseShouldHide reports whether closing the main window hides to tray
// instead of exiting. It requires the user-enabled preference and a usable
// tray; default is false (current behavior exits).
func (a *App) mainCloseShouldHide() bool {
	if a.isClosed() || a.ExitApproved() {
		return false
	}
	return a.Launch.CloseToTray && a.Launch.TrayUsable
}

func (a *App) hideMainToTray() bool {
	if !a.mainCloseShouldHide() {
		return false
	}
	w := a.launchWindow()
	if w == nil || w.IsDestroyed() {
		return false
	}
	w.Hide()
	return true
}

// WakeFromSecondInstance brings the existing window back from hidden or
// minimized state. It may arrive before the main window exists or before the
// first load finishes; repeated calls coalesce to one pending wake.
func (a *App) WakeFromSecondInstance() {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	a.Launch.wakePending = true
	main := a.main
	fake := a.Launch.window != nil
	a.mu.Unlock()
	if fake {
		a.consumeLaunchWake()
		return
	}
	if main == nil {
		return
	}
	a.post(func() { a.consumeLaunchWake() })
}

func (a *App) consumePendingLaunchWake() {
	a.mu.Lock()
	pending := a.Launch.wakePending
	a.mu.Unlock()
	if pending {
		a.consumeLaunchWake()
	}
}

func (a *App) consumeLaunchWake() {
	if a.isClosed() {
		return
	}
	a.mu.Lock()
	if !a.Launch.wakePending {
		a.mu.Unlock()
		return
	}
	a.Launch.wakePending = false
	a.mu.Unlock()
	a.showMainWindow()
}

// launchSettingsPanel is the startup/permission/close behavior panel in the
// appearance window.
func (a *App) launchSettingsPanel(c *ui.Context) {
	a.launchEnsureLoaded()
	admin := a.launchIsElevated()
	help := nsLabel(
		"普通用户默认直接打开查看。只有主动点击并确认后，才会弹出标准 Windows UAC 请求管理员权限并重启；重启不会自动重放任何写入，UAC 取消或提权失败时本窗口保留并继续可用。",
		"Standard users can open and view directly. Windows UAC appears only after you click and confirm; the restart never replays writes, and cancelling or a failed elevation keeps this window open.")
	nsSection(c, "power", tr("launch.title"), help, func() {
		if admin {
			pill(c, nsLabel("当前进程：管理员模式", "Administrator"), colInfo, colInfoBg, colInfoBorder)
		} else {
			pill(c, nsLabel("当前进程：普通用户", "Standard user"), colTextMuted, colSurfaceSubtle, colBorderSoft)
		}
	}, func() {
		if a.Launch.Elevating {
			note(c, "正在请求管理员权限并准备重启…")
		}
		if a.Launch.Err != "" {
			note(c, a.Launch.Err)
		}
		toolField(c, nsLabel("权限：", "Privileges:"), func() {
			elevateDisabled := admin || a.Launch.Elevating || a.Launch.ConfirmElevate || a.busyNow() || a.isLoading() || a.launchElevationDisabled()
			button(c, tr("launch.admin"), localeWidth(216, 258), a.requestElevation).AlignSelf(ui.Start).Disabled(elevateDisabled)
			if a.launchElevationDisabled() {
				hint(c, "已设置 NETSHIFT_NO_ELEVATE：不会发起 UAC 请求")
			}
			hint(c, nsLabel("重启后未保存草稿将丢失，系统不会自动重放写入。", "Restarting discards unsaved drafts and never replays writes."))
		})
		ui.Divider(c)
		toolFormRow(c, nsLabel("关闭行为：", "On close:"), func() {
			closeToTray := a.Launch.CloseToTray
			if ui.Checkbox(c, &closeToTray, tr("launch.tray")).FontSize(bodySize).Changed() {
				a.setCloseToTray(closeToTray)
			}
			nsHelp(c, nsLabel("关闭到托盘", "Close to tray"), nsLabel(
				"关闭到托盘仅在托盘可用时生效；托盘菜单「退出程序」仍走退出保护（临时配置待恢复提示）。",
				"Close to tray applies only while the tray is available; the tray Exit command still uses exit protection for pending restores."))
		})
		if !a.Launch.TrayUsable {
			ui.Text(c, "当前托盘不可用：关闭主窗口仍将退出程序。").MarginStart(toolLabelWidth() + rowGap).FontSize(hintSize).TextColor(colWarn).Wrap()
		}
		toolFormRow(c, nsLabel("登录启动：", "Sign-in:"), func() {
			login := a.Launch.OpenAtLogin
			if ui.Checkbox(c, &login, tr("launch.login")).FontSize(bodySize).Changed() {
				a.setOpenAtLogin(login)
			}
			nsHelp(c, nsLabel("登录启动", "Launch at login"), nsLabel(
				"登录启动通过当前账户启动项管理；可在此取消，或在任务管理器启动项关闭，撤销后移除。",
				"Launch at login uses the current user's startup entry; disable it here or in Task Manager, and removing it clears the entry."))
		})
		ui.Text(c, nsLabel("仅当前用户，不以管理员权限自启动，不创建服务或计划任务，不修改安全策略。",
			"Current user only. Runs without elevation, services, scheduled tasks or security policy changes.")).
			MarginStart(toolLabelWidth() + rowGap).FontSize(hintSize).TextColor(colTextMuted).Wrap()
		if a.Launch.Notice != "" {
			hint(c, a.Launch.Notice)
		}
	})
}

func (a *App) launchDialogs(c *ui.Context) {
	if !a.Launch.ConfirmElevate {
		return
	}
	extra := ""
	if n, m := len(a.PendingRestores()), a.envActiveCount(); n+m > 0 {
		extra = fmt.Sprintf("\n- 有 %d 个待恢复配置、%d 个活动环境。重启后倒计时停止，记录保留在原账户数据目录，请在新窗口手动处理。", n, m)
	}
	res := ui.AlertDialog(c, &a.Launch.ConfirmElevate, "请求管理员模式并重启",
		"将弹出标准 Windows UAC 请求管理员权限并重启 NetShift。\n\n- 重启会关闭当前窗口：未保存草稿、未提交的表单修改不会带入新实例，程序不会自动重放任何写入操作。\n- 使用其他管理员账户时，账户和数据目录可能变化。请重新核对标签、备份和目标对象，再确认操作。\n- 新实例不携带任何操作命令或敏感参数。\n- 取消时当前窗口保留，重新取得数据锁后可继续操作。"+extra+"\n\n确定继续吗？",
		"取消", "请求管理员并重启")
	switch res {
	case 1:
		a.confirmElevationRequest()
	case 0:
		a.setStatus("已取消请求管理员模式，当前窗口保持不变")
	default:
		if !a.Launch.ConfirmElevate {
			a.setStatus("已取消请求管理员模式，当前窗口保持不变")
		}
	}
}
