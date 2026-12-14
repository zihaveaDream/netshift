package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"

	"netshift/internal/model"
)

// AppearanceState is the appearance settings window's state plus the
// injectable system-theme/display boundary. Real desktop probes are only made
// when the mygo application is ready; tests substitute probeSystem,
// setNativeSource and displays.
type AppearanceState struct {
	Loaded             bool
	Applied            model.AppearanceSettings
	Draft              model.AppearanceSettings
	Err                string
	SystemDark         bool
	SystemHighContrast bool

	probeSystem     func() (dark, highContrast bool)
	setNativeSource func(source string)
	displays        func() []displayArea
	probingSystem   bool
	watchStops      []func()
	watchOn         bool

	// placements caches the last observed rectangles of tracked windows so
	// their positions can be flushed on exit without touching destroyed
	// windows.
	placements map[string]model.WindowPlacement
}

// refreshSystemAppearance reads the real system theme without panicking in
// tests or before mygo starts. mygo.Theme.IsDark reports the app's forced
// theme source when one is set, so it temporarily asks for the system source
// and restores the previous source before returning; otherwise choosing
// follow-system after a forced dark session would read the old forced dark
// value instead of the desktop's actual appearance.
func (a *App) refreshSystemAppearance() {
	if a.Appearance.probeSystem != nil {
		a.Appearance.SystemDark, a.Appearance.SystemHighContrast = a.Appearance.probeSystem()
		return
	}
	if !mygo.App.IsReady() {
		return
	}
	if a.Appearance.probingSystem {
		return
	}
	a.Appearance.probingSystem = true
	prev := mygo.Theme.Source()
	if prev != mygo.ThemeSystem {
		mygo.Theme.SetSource(mygo.ThemeSystem)
	}
	dark := mygo.Theme.IsDark()
	prefs := mygo.Theme.Preferences()
	if prev != mygo.ThemeSystem {
		mygo.Theme.SetSource(prev)
	}
	a.Appearance.probingSystem = false
	a.Appearance.SystemDark = dark
	a.Appearance.SystemHighContrast = prefs.HighContrast
}

// appearanceEnsureLoaded copies the settings held by the shared preferences
// state into the appearance window state; it performs no file read of its
// own when Overview already loaded settings.
func (a *App) appearanceEnsureLoaded() {
	if a.Appearance.Loaded {
		return
	}
	a.overviewEnsureSettings()
	s := a.Overview.Settings.AppearanceValue()
	a.Appearance.Applied = s
	a.Appearance.Draft = s
	a.Appearance.Err = ""
	if a.Overview.SettingsErr != "" {
		a.Appearance.Err = a.Overview.SettingsErr
	}
	a.Appearance.Loaded = true
}

// LoadAppearance reads settings.json through the shared preferences loader,
// probes the system theme and applies the saved appearance. It is called
// before the main window is created. A corrupt or newer settings file is
// reported through the store's protected error; the default look is applied
// and the settings page shows the error.
func (a *App) LoadAppearance() error {
	a.Appearance.Loaded = false
	a.overviewEnsureSettings()
	a.appearanceEnsureLoaded()
	// Set the native source first: mygo.Theme.SetSource works before App.Run
	// and queues the source for the backend; probing must run after it so a
	// system theme is read with the system source, not an old forced one.
	a.applyNativeThemeSource(a.Appearance.Applied)
	a.refreshSystemAppearance()
	a.applyAppearanceSettings(a.Appearance.Applied)
	if a.Overview.SettingsErr != "" {
		return fmt.Errorf("%s", a.Overview.SettingsErr)
	}
	return nil
}

// RefreshAppearanceAfterReady re-resolves the saved appearance once mygo is
// ready (so the real system light/dark setting is readable) and applies it
// before the first window is created.
func (a *App) RefreshAppearanceAfterReady() {
	a.appearanceEnsureLoaded()
	a.applyNativeThemeSource(a.Appearance.Applied)
	a.refreshSystemAppearance()
	a.applyAppearanceSettings(a.Appearance.Applied)
}

// applyAppearanceSettings updates the active tokens without persisting.
func (a *App) applyAppearanceSettings(settings model.AppearanceSettings) {
	applyAppearanceTokens(settings, a.Appearance.SystemDark, a.Appearance.SystemHighContrast)
}

func nativeThemeSource(settings model.AppearanceSettings) string {
	switch settings.Normalize().EffectiveTheme() {
	case model.AppearanceThemeDark:
		return string(mygo.ThemeDark)
	case model.AppearanceThemeSystem:
		return string(mygo.ThemeSystem)
	default:
		return string(mygo.ThemeLight)
	}
}

// applyNativeThemeSource keeps mygo's own theme source (title bar controls,
// native menus) aligned with the chosen appearance. Calling SetSource before
// App.Run is supported by mygo and makes the backend start in the saved
// appearance; tests substitute setNativeSource to observe the call.
func (a *App) applyNativeThemeSource(settings model.AppearanceSettings) {
	src := nativeThemeSource(settings)
	if a.Appearance.setNativeSource != nil {
		a.Appearance.setNativeSource(src)
		return
	}
	mygo.Theme.SetSource(mygo.ThemeSource(src))
}

// saveSettingsWith applies mutate to a copy of the shared settings and saves
// it atomically. The in-memory copy changes only after the save succeeds.
func (a *App) saveSettingsWith(mutate func(*model.Settings)) error {
	if a.store == nil {
		return fmt.Errorf("存储未初始化")
	}
	a.overviewEnsureSettings()
	next := a.Overview.Settings.Clone()
	mutate(&next)
	next.Normalize()
	if err := a.store.SaveSettings(next); err != nil {
		a.Overview.SettingsErr = err.Error()
		return err
	}
	a.Overview.Settings = next.Clone()
	a.Overview.SettingsLoaded = true
	a.Overview.SettingsErr = ""
	return nil
}

// appearanceApplyDraft validates, persists and applies the draft.
func (a *App) appearanceApplyDraft() error {
	a.appearanceEnsureLoaded()
	draft := a.Appearance.Draft.Normalize()
	err := a.saveSettingsWith(func(s *model.Settings) {
		if draft.IsDefault() {
			s.Appearance = nil
			return
		}
		copied := draft
		s.Appearance = &copied
	})
	if err != nil {
		a.Appearance.Err = err.Error()
		a.setStatus("✗ 外观保存失败：" + err.Error())
		return err
	}
	// Switch the native source before probing: choosing follow-system after
	// a forced dark/light session must read the desktop's real theme.
	a.applyNativeThemeSource(draft)
	a.refreshSystemAppearance()
	a.Appearance.Applied = draft
	a.Appearance.Draft = draft
	a.Appearance.Err = ""
	a.applyAppearanceSettings(draft)
	a.invalidateAll()
	a.setStatus("✓ 外观已应用并保存")
	return nil
}

// appearanceRestoreDefaults resets the appearance to the original look,
// persists it and applies it. A failed save keeps the previous draft and
// applied look untouched.
func (a *App) appearanceRestoreDefaults() error {
	a.appearanceEnsureLoaded()
	prev := a.Appearance.Draft
	defaults := model.AppearanceSettings{}
	a.Appearance.Draft = defaults
	if err := a.appearanceApplyDraft(); err != nil {
		a.Appearance.Draft = prev
		return err
	}
	a.setStatus("✓ 已恢复默认外观并保存")
	return nil
}

// openAppearance shows the appearance & window settings window.
func (a *App) openAppearance() {
	a.appearanceEnsureLoaded()
	a.applyNativeThemeSource(a.Appearance.Applied)
	a.refreshSystemAppearance()
	a.applyAppearanceSettings(a.Appearance.Applied)
	a.Appearance.Draft = a.Appearance.Applied
	a.Appearance.Err = ""
	if a.Overview.SettingsErr != "" {
		a.Appearance.Err = a.Overview.SettingsErr
	}
	a.openWindow("appearance", "外观与窗口 - NetShift", 780, 720, 680, 560, a.AppearanceView)
}

// StartAppearanceWatch registers the real system theme and display change
// notifications. It must run on the UI thread after the app is ready.
func (a *App) StartAppearanceWatch() {
	if a.Appearance.watchOn || !mygo.App.IsReady() {
		return
	}
	a.Appearance.watchOn = true
	a.Appearance.watchStops = append(a.Appearance.watchStops,
		mygo.Theme.OnUpdated(func() { a.onSystemAppearanceChanged() }),
		mygo.Screen.OnDisplaysChanged(func() { a.onDisplaysChanged() }),
	)
}

// onSystemAppearanceChanged follows system light/dark/high-contrast changes
// only while the user chose follow-system.
func (a *App) onSystemAppearanceChanged() {
	if a.Appearance.probingSystem {
		return
	}
	a.appearanceEnsureLoaded()
	if a.Appearance.Applied.EffectiveTheme() != model.AppearanceThemeSystem {
		return
	}
	oldDark, oldHC := a.Appearance.SystemDark, a.Appearance.SystemHighContrast
	a.refreshSystemAppearance()
	if oldDark == a.Appearance.SystemDark && oldHC == a.Appearance.SystemHighContrast {
		return
	}
	a.applyAppearanceSettings(a.Appearance.Applied)
	a.invalidateAll()
}

// shutdownAppearance stops theme/display listeners and flushes remembered
// window placements. It is safe on an app with no settings store (tests).
func (a *App) shutdownAppearance() {
	for _, stop := range a.Appearance.watchStops {
		if stop != nil {
			stop()
		}
	}
	a.Appearance.watchStops = nil
	a.Appearance.watchOn = false
	a.flushWindowPlacements()
}

// appearancePreview returns the palette and layout the draft would apply with
// the current simulated/real system preference.
func (a *App) appearancePreview() (appearancePalette, appearanceLayout, string) {
	draft := a.Appearance.Draft.Normalize()
	p := paletteFor(draft, a.Appearance.SystemDark, a.Appearance.SystemHighContrast)
	return p, layoutFor(draft), appFontFamily(draft)
}

// appearanceSettingsError returns the error text to show in the settings
// window, including a store load error from an earlier read.
func (a *App) appearanceSettingsError() string {
	if a.Appearance.Err != "" {
		return a.Appearance.Err
	}
	if strings.TrimSpace(a.Overview.SettingsErr) != "" {
		return a.Overview.SettingsErr
	}
	return ""
}
