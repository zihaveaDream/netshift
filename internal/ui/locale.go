package ui

import (
	"fmt"
	"sync/atomic"

	"netshift/internal/locale"
	"netshift/internal/model"
	"netshift/internal/store"
)

// LocaleState is the interface-language state of one App plus the small test
// seams used to check title updates without a native window. Applied is what
// the UI currently shows; Draft is the same value after a successful save and
// reverts to Applied when a save fails, so the old language stays in place.
type LocaleState struct {
	Loaded  bool
	Applied string
	Draft   string
	Err     string

	// windowFallbacks remembers the Chinese title each window was opened
	// with, so a window whose key has no localized title keeps its original
	// text. setTitle, when set by a test, records the titles that switching
	// would push to native windows.
	windowFallbacks map[string]string
	setTitle        func(windowKey, title string)
}

// uiLanguage is the language the shared display helpers read. It follows the
// App's applied language; the default zero value is Simplified Chinese.
var uiLanguage atomic.Value

func currentUILanguage() string {
	if value := uiLanguage.Load(); value != nil {
		if lang, ok := value.(string); ok && lang != "" {
			return lang
		}
	}
	return locale.Chinese
}

func setUILanguage(lang string) { uiLanguage.Store(locale.Normalize(lang)) }

// tr translates a static display key into the currently applied language.
func tr(key string) string { return locale.Text(currentUILanguage(), key) }

// trf translates a display key with {name} placeholders.
func trf(key string, vars map[string]string) string {
	return locale.Format(currentUILanguage(), key, vars)
}

// localeEnsureLoaded copies the stored language from the shared settings state
// into the App and applies it to the shared helpers. Like the appearance
// loader it reads no file of its own when settings were already loaded; a
// settings error leaves the default Chinese UI active and is reported on the
// appearance page.
func (a *App) localeEnsureLoaded() {
	if a.Locale.Loaded {
		return
	}
	a.overviewEnsureSettings()
	applied := store.LocaleFromSettings(a.Overview.Settings).EffectiveLanguage()
	a.Locale.Applied = applied
	a.Locale.Draft = applied
	a.Locale.Err = ""
	if a.Overview.SettingsErr != "" {
		a.Locale.Err = a.Overview.SettingsErr
	}
	a.Locale.Loaded = true
	setUILanguage(applied)
	a.applyLocaleWindowTitles()
}

// localeCurrent returns the applied language code, loading it if needed.
func (a *App) localeCurrent() string {
	a.localeEnsureLoaded()
	return a.Locale.Applied
}

// localeSwitch persists and applies an interface language. The save goes
// through the shared settings save path (the same settings.json lock as theme,
// windows and favorites). A failed save leaves the previous language, the
// open windows and the tray untouched and reports the error.
func (a *App) localeSwitch(lang string) error {
	a.localeEnsureLoaded()
	target := locale.Normalize(lang)
	if target == a.Locale.Applied {
		a.Locale.Draft = target
		a.Locale.Err = ""
		return nil
	}
	err := a.saveSettingsWith(func(settings *model.Settings) {
		store.ApplyLocaleSettings(settings, target)
	})
	if err != nil {
		a.Locale.Draft = a.Locale.Applied
		a.Locale.Err = err.Error()
		a.setStatus("✗ " + trf("locale.save_failed", map[string]string{"error": err.Error()}))
		return err
	}
	a.Locale.Applied = target
	a.Locale.Draft = target
	a.Locale.Err = ""
	setUILanguage(target)
	a.applyLocaleWindowTitles()
	a.applyLocaleTray()
	a.invalidateAll()
	a.setStatus("✓ " + trf("locale.saved", map[string]string{"language": locale.DisplayName(target)}))
	return nil
}

func (a *App) localeRememberWindowTitle(key, fallback string) {
	if key == "" || fallback == "" {
		return
	}
	if a.Locale.windowFallbacks == nil {
		a.Locale.windowFallbacks = map[string]string{}
	}
	a.Locale.windowFallbacks[key] = fallback
}

// localeWindowTitle resolves a window's title from the "window.<key>" entry
// for the current language, keeping fallback when that key is missing.
func (a *App) localeWindowTitle(key, fallback string) string {
	if key == "" {
		return fallback
	}
	catalogKey := "window." + key
	if locale.HasKey(currentUILanguage(), catalogKey) {
		if title := tr(catalogKey); title != "" {
			return title
		}
	}
	return fallback
}

// applyLocaleWindowTitles re-titles the main window and every open child
// window in the currently applied language.
func (a *App) applyLocaleWindowTitles() {
	a.retitleLocaleWindow("main")
	for key := range a.wins {
		a.retitleLocaleWindow(key)
	}
}

func (a *App) retitleLocaleWindow(key string) {
	fallback := a.Locale.windowFallbacks[key]
	if fallback == "" && key == "main" {
		fallback = locale.Text(locale.Chinese, "window.main")
	}
	title := a.localeWindowTitle(key, fallback)
	if title == "" {
		return
	}
	if a.Locale.setTitle != nil {
		a.Locale.setTitle(key, title)
		return
	}
	if key == "main" {
		if a.main != nil && !a.main.IsDestroyed() {
			a.main.SetTitle(title)
		}
		return
	}
	if w := a.wins[key]; w != nil && !w.IsDestroyed() {
		w.SetTitle(title)
	}
}

func (a *App) trayTooltip() string { return tr("tray.tooltip") }

// applyLocaleTray refreshes the tray tooltip and menu after a language change.
// The menu fingerprint includes the language, so RefreshTrayMenu rebuilds it
// even when nothing else changed.
func (a *App) applyLocaleTray() {
	if a.tray != nil {
		a.tray.SetToolTip(a.trayTooltip())
	}
	a.RefreshTrayMenu()
}

// localeErrorText is the message shown under the language entry, including a
// settings load error from an earlier read.
func (a *App) localeErrorText() string {
	if a.Locale.Err != "" {
		return a.Locale.Err
	}
	if a.Overview.SettingsErr != "" {
		return a.Overview.SettingsErr
	}
	return ""
}

// localeDebugState is used by tests to describe the active language.
func (a *App) localeDebugState() string {
	return fmt.Sprintf("applied=%s draft=%s ui=%s", a.Locale.Applied, a.Locale.Draft, currentUILanguage())
}
