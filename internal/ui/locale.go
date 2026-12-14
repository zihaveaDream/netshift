package ui

import (
	"fmt"
	"sync/atomic"

	"netshift/internal/locale"
	"netshift/internal/model"
	"netshift/internal/netcfg"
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

// 只翻译读取状态和类型枚举；网卡名称、方案名称等用户输入保持原文。
func adapterTerm(term string) string {
	switch term {
	case "以太网":
		return tr("main.type.ethernet")
	case "网络适配器":
		return tr("main.type.other")
	case "VPN / 隧道":
		return tr("main.type.vpn")
	case "虚拟网卡":
		return tr("main.type.virtual")
	case "已连接":
		return tr("main.status.connected")
	case "已断开":
		return tr("main.status.offline")
	case "无 IP":
		return tr("main.status.noip")
	}
	return term
}

func localeAdapterDetails(ad netcfg.Adapter) (string, string) {
	source := ad.DNSMode
	source.Servers = ad.DNS
	if currentUILanguage() != locale.English {
		return source.String(), ad.InterfaceMetric.String()
	}
	dns, metric := tr("main.real.unknown"), tr("main.real.unknown")
	switch source.Mode {
	case model.ModeManual:
		dns = tr("main.real.manual")
	case model.ModeAuto:
		dns = tr("main.real.automatic") + " (DHCP)"
	}
	if m := ad.InterfaceMetric; m.Read {
		switch m.Automatic {
		case netcfg.Yes:
			metric = tr("main.real.automatic")
		case netcfg.No:
			metric = tr("main.real.manual")
		}
		metric = fmt.Sprintf("%s (%d)", metric, m.Value)
	}
	return dns, metric
}

func hardwareSummary(ad netcfg.Adapter, mac string) string {
	if currentUILanguage() == locale.English {
		return fmt.Sprintf("MAC %s  ·  %s  ·  Index %d  ·  DHCP %t", mac, adapterTerm(ad.TypeLabel()), ad.Index, ad.DHCP)
	}
	return fmt.Sprintf("MAC %s  ·  %s  ·  索引 %d  ·  DHCP %s", mac, ad.TypeLabel(), ad.Index, yesNo(ad.DHCP))
}

func localeWidth(standard, english float32) float32 {
	if currentUILanguage() == locale.English {
		return english * bodySize / 13.5
	}
	return standard
}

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

// MainWindowTitle returns the persisted interface language's title before
// the first frame is constructed.
func (a *App) MainWindowTitle() string {
	a.localeEnsureLoaded()
	return tr("window.main")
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
