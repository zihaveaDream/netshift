package ui

import (
	"errors"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"netshift/internal/launch"
	"netshift/internal/store"
)

type fakeLaunchController struct {
	elevated bool
	disabled bool

	elevateCalls int
	elevateErr   error
	elevateHook  func() error

	login       bool
	setLoginErr error
	setLogins   int
	writeErr    error
}

func (f *fakeLaunchController) Elevate() error {
	f.elevateCalls++
	if f.elevateHook != nil {
		return f.elevateHook()
	}
	return f.elevateErr
}
func (f *fakeLaunchController) ElevationDisabled() bool { return f.disabled }
func (f *fakeLaunchController) IsElevated() bool        { return f.elevated }
func (f *fakeLaunchController) OpenAtLogin() bool       { return f.login }
func (f *fakeLaunchController) SetOpenAtLogin(open bool) error {
	f.setLogins++
	if f.setLoginErr != nil {
		return f.setLoginErr
	}
	f.login = open
	return nil
}
func (f *fakeLaunchController) WriteBlocked() error { return f.writeErr }

type fakeLaunchWindow struct {
	destroyed bool
	minimized bool
	restores  int
	shows     int
	focuses   int
	hides     int
	last      string
}

func (w *fakeLaunchWindow) IsDestroyed() bool { return w.destroyed }
func (w *fakeLaunchWindow) IsMinimized() bool { return w.minimized }
func (w *fakeLaunchWindow) Show()             { w.shows++; w.last = "show" }
func (w *fakeLaunchWindow) Hide()             { w.hides++; w.last = "hide" }
func (w *fakeLaunchWindow) Focus()            { w.focuses++; w.last = "focus" }
func (w *fakeLaunchWindow) Restore()          { w.restores++; w.minimized = false; w.last = "restore" }

func newLaunchTestApp(t *testing.T, c *fakeLaunchController) (*App, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	app := &App{store: store.New(dir), loaded: true, version: "test"}
	app.SetLaunchController(c)
	app.Appearance.setNativeSource = func(string) {}
	return app, app.store
}

func TestLaunchElevationConfirmationGuardsAndFailure(t *testing.T) {
	ctrl := &fakeLaunchController{}
	app, _ := newLaunchTestApp(t, ctrl)
	if err := app.LoadLaunchState(); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(app.AppearanceView, 820, 1500)
	for _, want := range []string{"启动、权限与关闭行为", "当前进程：普通用户", "请求管理员模式（重启）", "关闭主窗口时最小化到托盘", "当前 Windows 账户登录时自动启动", "未保存草稿", "不以管理员权限自启动", "不创建服务", "不修改安全策略"} {
		if !tt.HasText(want) {
			t.Errorf("launch panel missing %q", want)
		}
	}
	// Opening the dialog does not call UAC; cancel leaves the window usable.
	if err := tt.Click("请求管理员模式（重启）"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !app.Launch.ConfirmElevate || ctrl.elevateCalls != 0 {
		t.Fatalf("request elevation = confirm %v calls %d", app.Launch.ConfirmElevate, ctrl.elevateCalls)
	}
	for _, want := range []string{"请求管理员模式并重启", "标准 Windows UAC", "未保存草稿", "不会自动重放任何写入", "操作命令或敏感参数", "取消", "请求管理员并重启"} {
		if !tt.HasText(want) {
			t.Errorf("elevation dialog missing %q", want)
		}
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Launch.ConfirmElevate || ctrl.elevateCalls != 0 || app.Launch.Elevating {
		t.Errorf("cancel changed state: confirm=%v calls=%d elevating=%v", app.Launch.ConfirmElevate, ctrl.elevateCalls, app.Launch.Elevating)
	}
	if !strings.Contains(app.statusText(), "已取消请求管理员模式") {
		t.Errorf("cancel status = %q", app.statusText())
	}

	// UAC cancel/failure: the instance remains usable and the draft state is
	// untouched; repeated clicks are guarded.
	ctrl.elevateErr = errors.New("用户取消 UAC")
	quitCalls := 0
	app.Launch.quitForElevation = func() { quitCalls++ }
	if err := tt.Click("请求管理员模式（重启）"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	app.requestElevation() // repeated click while the dialog is open must not stack dialogs
	if !app.Launch.ConfirmElevate {
		t.Error("repeated click closed the confirmation")
	}
	if err := tt.Click("请求管理员并重启"); err != nil {
		t.Fatal(err)
	}
	if ctrl.elevateCalls != 1 || quitCalls != 0 {
		t.Errorf("failure calls = %d, quit = %d", ctrl.elevateCalls, quitCalls)
	}
	if app.Launch.Elevating || app.busyNow() {
		t.Errorf("failure left busy/elevating: elevating=%v busy=%v", app.Launch.Elevating, app.busyNow())
	}
	if !strings.HasPrefix(app.statusText(), "✗") || !strings.Contains(app.statusText(), "继续运行") {
		t.Errorf("UAC failure status = %q", app.statusText())
	}
	if err := app.LaunchWriteBlocked(); err != nil {
		t.Errorf("writes blocked after UAC cancel: %v", err)
	}
	// NETSHIFT_NO_ELEVATE: request does not even open the dialog or call UAC.
	ctrl.disabled = true
	app.requestElevation()
	if app.Launch.ConfirmElevate || ctrl.elevateCalls != 1 {
		t.Errorf("no-elevate still opened/called: confirm=%v calls=%d", app.Launch.ConfirmElevate, ctrl.elevateCalls)
	}
	if !strings.Contains(app.statusText(), "NETSHIFT_NO_ELEVATE") {
		t.Errorf("no-elevate status = %q", app.statusText())
	}
	ctrl.disabled = false
	// Already elevated: no dialog and no UAC.
	ctrl.elevated = true
	app.requestElevation()
	if app.Launch.ConfirmElevate || ctrl.elevateCalls != 1 || !strings.Contains(app.statusText(), "已是管理员") {
		t.Errorf("elevated guard status=%q calls=%d", app.statusText(), ctrl.elevateCalls)
	}
	ctrl.elevated = false
	// Startup not ready: no dialog.
	app.Loading = true
	app.requestElevation()
	if app.Launch.ConfirmElevate || !strings.Contains(app.statusText(), "尚未加载完成") {
		t.Errorf("loading guard status=%q", app.statusText())
	}
	app.Loading = false
	// Success path: quit hook runs, write gate stays closed for handoff.
	ctrl.elevateErr = nil
	app.requestElevation()
	if !app.Launch.ConfirmElevate {
		t.Fatal("success path confirmation not open")
	}
	app.confirmElevationRequest()
	if ctrl.elevateCalls != 2 || quitCalls != 1 {
		t.Errorf("success calls=%d quit=%d", ctrl.elevateCalls, quitCalls)
	}
	if err := app.LaunchWriteBlocked(); err == nil {
		t.Error("write gate still open after elevation handoff")
	}
}

func TestLaunchCloseToTrayAndWake(t *testing.T) {
	ctrl := &fakeLaunchController{}
	app, st := newLaunchTestApp(t, ctrl)
	win := &fakeLaunchWindow{}
	app.Launch.window = win
	if err := app.LoadLaunchState(); err != nil {
		t.Fatal(err)
	}
	if app.Launch.CloseToTray || app.mainCloseShouldHide() {
		t.Fatal("close-to-tray must default off")
	}
	// Enabling without a usable tray is refused and not persisted.
	app.setCloseToTray(true)
	if app.Launch.CloseToTray || app.StatusForTest() == "" {
		t.Errorf("enabled without tray: %+v status %q", app.Launch, app.statusText())
	}
	if !strings.Contains(app.statusText(), "托盘当前不可用") {
		t.Errorf("no-tray status = %q", app.statusText())
	}
	prefs, _ := st.LoadLaunchPrefs()
	if prefs.CloseToTray {
		t.Error("no-tray enable was persisted")
	}
	app.Launch.TrayUsable = true
	app.setCloseToTray(true)
	if !app.Launch.CloseToTray || !app.mainCloseShouldHide() {
		t.Fatalf("close-to-tray not enabled with tray: %+v", app.Launch)
	}
	prefs, _ = st.LoadLaunchPrefs()
	if !prefs.CloseToTray {
		t.Error("close-to-tray preference not persisted")
	}
	if !app.hideMainToTray() || win.hides != 1 {
		t.Errorf("hide to tray = hides %d", win.hides)
	}
	// Explicit exit approval (RequestQuit path) must not hide-to-tray.
	app.Snap.mu.Lock()
	app.Snap.exitOK = true
	app.Snap.mu.Unlock()
	if app.mainCloseShouldHide() || app.hideMainToTray() {
		t.Error("approved explicit quit was hidden to tray")
	}
	if win.hides != 1 {
		t.Errorf("approved quit called Hide: %d", win.hides)
	}
	app.Snap.mu.Lock()
	app.Snap.exitOK = false
	app.Snap.mu.Unlock()

	// Wake before the main window exists is queued; once a minimized window
	// exists the pending wake restores, shows and focuses it once. Repeated
	// wake events coalesce while pending.
	app.Launch.window = nil
	app.WakeFromSecondInstance()
	app.WakeFromSecondInstance()
	if !app.Launch.wakePending {
		t.Fatal("wake before window was not queued")
	}
	win.minimized = true
	app.Launch.window = win
	app.consumePendingLaunchWake()
	if win.restores != 1 || win.shows != 1 || win.focuses != 1 || app.Launch.wakePending {
		t.Errorf("wake restore/show/focus = %d/%d/%d pending=%v", win.restores, win.shows, win.focuses, app.Launch.wakePending)
	}
	// Repeated wake events on a visible window still focus it; a destroyed
	// window is ignored safely.
	app.WakeFromSecondInstance()
	if win.shows != 2 || win.focuses != 2 {
		t.Errorf("second wake = shows %d focuses %d", win.shows, win.focuses)
	}
	win.destroyed = true
	app.WakeFromSecondInstance()
	if win.shows != 2 {
		t.Errorf("destroyed window was shown")
	}
	win.destroyed = false
	// Persisted close preference reloads in a new app instance.
	app2 := &App{store: st, loaded: true, version: "test"}
	app2.SetLaunchController(ctrl)
	if err := app2.LoadLaunchState(); err != nil {
		t.Fatal(err)
	}
	if !app2.Launch.CloseToTray {
		t.Errorf("close-to-tray preference not reloaded")
	}
}

func TestLaunchLoginStartupToggleQueryAndRollback(t *testing.T) {
	ctrl := &fakeLaunchController{}
	app, st := newLaunchTestApp(t, ctrl)
	if err := app.LoadLaunchState(); err != nil {
		t.Fatal(err)
	}
	if app.Launch.OpenAtLogin {
		t.Fatal("login startup must default off")
	}
	app.setOpenAtLogin(true)
	if !ctrl.login || !app.Launch.OpenAtLogin || ctrl.setLogins != 1 {
		t.Fatalf("enable login: login=%v state=%v sets=%d", ctrl.login, app.Launch.OpenAtLogin, ctrl.setLogins)
	}
	prefs, _ := st.LoadLaunchPrefs()
	if !prefs.OpenAtLogin {
		t.Error("login preference not persisted")
	}
	if !strings.Contains(app.statusText(), "当前账户登录启动") || !strings.Contains(app.statusText(), "当前用户") {
		t.Errorf("enable login status = %q", app.statusText())
	}
	app.setOpenAtLogin(false)
	if ctrl.login || app.Launch.OpenAtLogin {
		t.Errorf("disable login failed: login=%v state=%v", ctrl.login, app.Launch.OpenAtLogin)
	}
	prefs, _ = st.LoadLaunchPrefs()
	if prefs.OpenAtLogin {
		t.Error("disabled login preference still persisted true")
	}
	if !strings.Contains(app.statusText(), "当前账户登录启动") {
		t.Errorf("disable login status = %q", app.statusText())
	}
	// OS failure keeps previous state and preference.
	ctrl.setLoginErr = errors.New("registry denied")
	app.setOpenAtLogin(true)
	if ctrl.login || app.Launch.OpenAtLogin || !strings.Contains(app.statusText(), "设置当前账户登录启动失败") {
		t.Errorf("login failure state=%v login=%v status=%q", app.Launch.OpenAtLogin, ctrl.login, app.statusText())
	}
	prefs, _ = st.LoadLaunchPrefs()
	if prefs.OpenAtLogin {
		t.Error("failed login enable persisted true")
	}
	// Query mismatch after Set rolls back the OS item and keeps state off.
	ctrl.setLoginErr = nil
	origLogin := ctrl.login
	app.Launch.Controller = &mismatchLoginController{fakeLaunchController: ctrl, forceQuery: false}
	app.setOpenAtLogin(true)
	if app.Launch.OpenAtLogin != origLogin {
		t.Errorf("verification mismatch changed state: %v", app.Launch.OpenAtLogin)
	}
	if !strings.Contains(app.statusText(), "核对失败") {
		t.Errorf("verification mismatch status = %q", app.statusText())
	}
}

type mismatchLoginController struct {
	*fakeLaunchController
	forceQuery bool
}

func (m *mismatchLoginController) OpenAtLogin() bool { return m.forceQuery }

func TestLaunchPanelCloseAndLoginTogglesPersist(t *testing.T) {
	ctrl := &fakeLaunchController{}
	app, st := newLaunchTestApp(t, ctrl)
	if err := app.LoadLaunchState(); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(app.AppearanceView, 820, 1500)
	closeLabel := "关闭主窗口时最小化到托盘（默认关闭：关闭主窗口即退出程序）"
	loginLabel := "当前 Windows 账户登录时自动启动 NetShift（默认关闭）"
	// Tray unavailable: clicking the close-to-tray checkbox must not enable or
	// persist it.
	if err := tt.Click(closeLabel); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Launch.CloseToTray {
		t.Error("close-to-tray enabled while tray unavailable")
	}
	if prefs, _ := st.LoadLaunchPrefs(); prefs.CloseToTray {
		t.Error("close-to-tray persisted while tray unavailable")
	}
	// With a usable tray the checkbox saves on and off.
	app.Launch.TrayUsable = true
	tt.Frame()
	if err := tt.Click(closeLabel); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !app.Launch.CloseToTray {
		t.Error("close-to-tray checkbox did not enable")
	}
	if prefs, _ := st.LoadLaunchPrefs(); !prefs.CloseToTray {
		t.Error("close-to-tray checkbox did not persist")
	}
	if err := tt.Click(closeLabel); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Launch.CloseToTray {
		t.Error("close-to-tray checkbox did not disable")
	}
	// Login startup checkbox queries/sets through the injected controller and
	// persists; toggling off removes it.
	if err := tt.Click(loginLabel); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !ctrl.login || !app.Launch.OpenAtLogin {
		t.Errorf("login checkbox enable: ctrl=%v state=%v", ctrl.login, app.Launch.OpenAtLogin)
	}
	if prefs, _ := st.LoadLaunchPrefs(); !prefs.OpenAtLogin {
		t.Error("login checkbox enable not persisted")
	}
	if err := tt.Click(loginLabel); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ctrl.login || app.Launch.OpenAtLogin {
		t.Errorf("login checkbox disable: ctrl=%v state=%v", ctrl.login, app.Launch.OpenAtLogin)
	}
	if prefs, _ := st.LoadLaunchPrefs(); prefs.OpenAtLogin {
		t.Error("login checkbox disable not persisted")
	}
}

func TestLaunchWriteGateDelegatesController(t *testing.T) {
	ctrl := &fakeLaunchController{}
	app, _ := newLaunchTestApp(t, ctrl)
	app.launchEnsureLoaded()
	if err := app.LaunchWriteBlocked(); err != nil {
		t.Fatalf("healthy write gate = %v", err)
	}
	ctrl.writeErr = launch.ErrLockUnavailable
	if err := app.LaunchWriteBlocked(); !errors.Is(err, launch.ErrLockUnavailable) {
		t.Errorf("controller write gate = %v", err)
	}
	ctrl.writeErr = nil
	app.Launch.Elevating = true
	if err := app.LaunchWriteBlocked(); !errors.Is(err, launch.ErrLockUnavailable) {
		t.Errorf("elevating write gate = %v", err)
	}
	app.Launch.Elevating = false
	ctrl.elevated = false
	if err := app.LaunchRequireElevated(); err == nil || app.LaunchIsElevated() {
		t.Errorf("normal user elevation guard = %v, elevated=%v", err, app.LaunchIsElevated())
	}
	ctrl.elevated = true
	if err := app.LaunchRequireElevated(); err != nil || !app.LaunchIsElevated() {
		t.Errorf("elevated guard = %v, elevated=%v", err, app.LaunchIsElevated())
	}
	app.Shutdown()
	if err := app.LaunchWriteBlocked(); err == nil {
		t.Error("closed app allowed writes")
	}
}

// StatusForTest avoids unused helper warning; returns the status text.
func (a *App) StatusForTest() string { return a.statusText() }
