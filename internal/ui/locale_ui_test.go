package ui

import (
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"netshift/internal/locale"
	"netshift/internal/model"
	"netshift/internal/store"
)

func localeMenuLabels(items []*mygo.MenuItem) []string {
	var out []string
	for _, item := range items {
		if item == nil {
			continue
		}
		out = append(out, item.Label)
		out = append(out, localeMenuLabels(item.Submenu)...)
	}
	return out
}

func containsLabel(labels []string, want string) bool {
	for _, label := range labels {
		if label == want {
			return true
		}
	}
	return false
}

func TestAppearanceLanguageEntrySwitchesRepeatedly(t *testing.T) {
	resetLocaleForTest(t)
	dir := t.TempDir()
	st := store.New(dir)
	app := &App{store: st, version: "test"}
	app.localeEnsureLoaded()
	tt := ui.NewTester(app.AppearanceView, 820, 1200)
	if !tt.HasText("界面语言") || !tt.HasText("简体中文（默认）") || !tt.HasText("English") {
		t.Fatalf("language entry missing: %v", tt.Texts())
	}
	if err := tt.Click("English"); err != nil {
		t.Fatalf("click English: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if app.Locale.Applied != locale.English || currentUILanguage() != locale.English {
		t.Fatalf("after clicking English: state=%+v ui=%q texts=%v", app.Locale, currentUILanguage(), tt.Texts())
	}
	if !tt.HasText("Language") || !tt.HasText("Simplified Chinese (default)") {
		t.Errorf("language entry did not redraw in English: %v", tt.Texts())
	}
	if loaded, err := st.LoadLocaleSettings(); err != nil || loaded.EffectiveLanguage() != locale.English {
		t.Errorf("persisted locale = %+v err=%v", loaded, err)
	}
	// Switch back using the English label of the Chinese option.
	if err := tt.Click("Simplified Chinese (default)"); err != nil {
		t.Fatalf("click Simplified Chinese: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if app.Locale.Applied != locale.Chinese || currentUILanguage() != locale.Chinese {
		t.Fatalf("after clicking back: state=%+v ui=%q texts=%v", app.Locale, currentUILanguage(), tt.Texts())
	}
	if _, ok := tt.Find("界面语言"); !ok {
		t.Errorf("appearance page did not redraw in Chinese: %v", tt.Texts())
	}
	if _, ok := tt.Find("Language"); ok {
		t.Errorf("appearance page still shows the English panel title: %v", tt.Texts())
	}
	for i := 0; i < 3; i++ {
		if err := tt.Click("English"); err != nil {
			t.Fatalf("round %d click English: %v", i, err)
		}
		tt.Frame()
		tt.Frame()
		if app.Locale.Applied != locale.English {
			t.Fatalf("round %d did not switch to English", i)
		}
		if err := tt.Click("Simplified Chinese (default)"); err != nil {
			t.Fatalf("round %d click Chinese: %v", i, err)
		}
		tt.Frame()
		tt.Frame()
		if app.Locale.Applied != locale.Chinese {
			t.Fatalf("round %d did not switch back", i)
		}
	}
}

func TestTrayLabelsAndFingerprintFollowLanguage(t *testing.T) {
	resetLocaleForTest(t)
	dir := t.TempDir()
	app := &App{store: store.New(dir), version: "test", loaded: true, wins: map[string]*mygo.Window{}}
	app.profiles = []model.Profile{{Name: "办公室", DHCP: true}}
	app.localeEnsureLoaded()
	if got := app.trayTooltip(); got != "NetShift · 网络配置工具箱" {
		t.Fatalf("Chinese tooltip = %q", got)
	}
	zhMenu := app.buildTrayMenu()
	if labels := localeMenuLabels(zhMenu.Items()); !containsLabel(labels, "显示主窗口") || !containsLabel(labels, "退出程序") {
		t.Fatalf("Chinese tray labels = %v", labels)
	}
	app.trayFP = app.trayFingerprint()
	var builds int
	var last *mygo.Menu
	app.setTrayMenu = func(m *mygo.Menu) {
		builds++
		last = m
	}
	// Same language, nothing changed: no rebuild.
	app.RefreshTrayMenu()
	if builds != 0 {
		t.Fatalf("unchanged tray rebuilt %d times", builds)
	}
	if err := app.localeSwitch(locale.English); err != nil {
		t.Fatal(err)
	}
	if builds != 1 || last == nil {
		t.Fatalf("language switch did not rebuild tray: builds=%d", builds)
	}
	labels := localeMenuLabels(last.Items())
	for _, want := range []string{"Show main window", "Switch adapter", "Switch environment", "Obtain automatically (DHCP)", "Connectivity diagnostics", "Proxy & Hosts", "Refresh adapters", "Quit"} {
		if !containsLabel(labels, want) {
			t.Errorf("English tray missing %q in %v", want, labels)
		}
	}
	if got := app.trayTooltip(); got != "NetShift · Network Configuration Toolbox" {
		t.Errorf("English tooltip = %q", got)
	}
	// Business data is not translated: the saved profile name stays as saved.
	if !containsLabel(labels, "Switch profile: 办公室 (DHCP)") {
		t.Errorf("profile name was translated or missing: %v", labels)
	}
	for _, forbidden := range []string{"显示主窗口", "退出程序", "切换方案：办公室 (DHCP)"} {
		if containsLabel(labels, forbidden) {
			t.Errorf("English tray kept Chinese label %q", forbidden)
		}
	}
	// Switching back and forth rebuilds each time and never leaves stale text.
	for i := 0; i < 3; i++ {
		before := builds
		if err := app.localeSwitch(locale.Chinese); err != nil {
			t.Fatal(err)
		}
		if builds != before+1 {
			t.Fatalf("round %d Chinese switch builds=%d want %d", i, builds, before+1)
		}
		if labels := localeMenuLabels(last.Items()); !containsLabel(labels, "显示主窗口") || containsLabel(labels, "Show main window") {
			t.Fatalf("round %d Chinese tray labels = %v", i, labels)
		}
		if err := app.localeSwitch(locale.English); err != nil {
			t.Fatal(err)
		}
		if labels := localeMenuLabels(last.Items()); !containsLabel(labels, "Show main window") || containsLabel(labels, "显示主窗口") {
			t.Fatalf("round %d English tray labels = %v", i, labels)
		}
	}
}

func TestLocaleWindowTitlesCoverChildWindows(t *testing.T) {
	resetLocaleForTest(t)
	keys := []string{
		"main", "advanced", "presets", "toolbox", "diag", "sysnet", "subnet", "ping",
		"route", "log", "dhcp-history", "snapshots", "about", "appearance",
		"environments", "overview", "quickfill", "route-wizard", "transfer",
	}
	app := &App{store: store.New(t.TempDir()), version: "test"}
	app.localeEnsureLoaded()
	for _, key := range keys {
		zh := app.localeWindowTitle(key, "")
		if zh == "" || zh == "window."+key {
			t.Errorf("Chinese title for %q = %q", key, zh)
		}
	}
	if err := app.localeSwitch(locale.English); err != nil {
		t.Fatal(err)
	}
	for _, key := range keys {
		en := app.localeWindowTitle(key, "")
		wantKey := "window." + key
		if en == "" || en == wantKey || en == locale.Text(locale.Chinese, wantKey) {
			t.Errorf("English title for %q = %q (zh %q)", key, en, locale.Text(locale.Chinese, wantKey))
		}
	}
	// The main window title follows the switch through the title seam.
	var got []string
	app.Locale.setTitle = func(key, title string) { got = append(got, key+"="+title) }
	if err := app.localeSwitch(locale.Chinese); err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 || got[len(got)-1] != "main=NetShift · 网络配置工具箱" {
		t.Errorf("main title after switching back = %v", got)
	}
}

func TestEnglishMainViewFitsNarrowWidth(t *testing.T) {
	resetLocaleForTest(t)
	app := newLayoutApp(t)
	app.localeEnsureLoaded()
	if err := app.localeSwitch(locale.English); err != nil {
		t.Fatal(err)
	}
	required := []string{
		"Adapter", "Network adapter:", "Refresh data", "Enable adapter", "Disable adapter", "Open connections",
		"Live configuration", "Common profiles", "Draft changes", "System settings",
		"IPv4 & DNS", "Automatic address", "Use the following", "Keep address",
		"IP address:", "Subnet mask:", "Gateway:", "DNS 1:", "DNS 2:",
		"Apply settings", "Restore DHCP", "Load profile", "Save current", "Advanced", "Toolbox",
	}
	for _, width := range []int{780, 944, 1020} {
		tt := ui.NewTester(app.MainView, width, 620)
		for _, want := range required {
			r, ok := tt.Find(want)
			if !ok {
				t.Errorf("w%d: English main window missing %q; texts: %v", width, want, tt.Texts())
				continue
			}
			if r.X < -0.5 || r.X+r.W > float32(width)+0.5 {
				t.Errorf("w%d: %q overflows horizontally: %+v", width, want, r)
			}
		}
		// Chinese labels of the translated set are gone.
		for _, forbidden := range []string{"选择硬件", "应用配置", "草稿差异", "系统设置"} {
			if tt.HasText(forbidden) {
				t.Errorf("w%d: English main window still shows %q", width, forbidden)
			}
		}
	}
}

func TestEnglishToolboxFitsWindowWidth(t *testing.T) {
	resetLocaleForTest(t)
	app := &App{store: store.New(t.TempDir()), version: "test"}
	app.localeEnsureLoaded()
	if err := app.localeSwitch(locale.English); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(app.ToolboxView, 480, 636)
	for i := 0; i < 12; i++ {
		key := []string{
			"toolbox.ping.title", "toolbox.diag.title", "toolbox.subnet.title", "toolbox.overview.title",
			"toolbox.route.title", "toolbox.dhcp.title", "toolbox.snapshots.title", "toolbox.environments.title",
			"toolbox.sysnet.title", "toolbox.appearance.title", "toolbox.transfer.title", "toolbox.log.title",
		}[i]
		want := locale.Text(locale.English, key)
		r, ok := tt.Find(want)
		if !ok {
			t.Errorf("toolbox missing %q; texts: %v", want, tt.Texts())
			continue
		}
		if r.X < -0.5 || r.X+r.W > 480.5 {
			t.Errorf("toolbox %q overflows: %+v", want, r)
		}
	}
	// Descriptions must fit the 480 DIP window as well (single line, no wrap).
	for _, key := range []string{
		"toolbox.ping.desc", "toolbox.diag.desc", "toolbox.subnet.desc", "toolbox.overview.desc",
		"toolbox.route.desc", "toolbox.dhcp.desc", "toolbox.snapshots.desc", "toolbox.environments.desc",
		"toolbox.sysnet.desc", "toolbox.appearance.desc", "toolbox.transfer.desc", "toolbox.log.desc",
	} {
		want := locale.Text(locale.English, key)
		r, ok := tt.Find(want)
		if !ok {
			t.Errorf("toolbox missing description %q", want)
			continue
		}
		if strings.TrimSpace(want) != "" && (r.X < -0.5 || r.X+r.W > 480.5) {
			t.Errorf("toolbox description %q overflows: %+v", want, r)
		}
	}
	if tt.HasText("工具箱") || tt.HasText("C网群Ping器") {
		t.Errorf("English toolbox still shows Chinese labels")
	}
}

func TestLocaleSwitchSaveFailureKeepsAppearanceSelection(t *testing.T) {
	resetLocaleForTest(t)
	dir := t.TempDir()
	st := store.New(dir)
	if err := st.SaveLocaleSettings(store.LocaleSettings{Language: locale.Chinese}); err != nil {
		t.Fatal(err)
	}
	app := &App{store: st, version: "test"}
	app.localeEnsureLoaded()
	// Seed a newer settings file so the next save fails.
	newer := []byte(`{"version":99,"locale":{"language":"zh-CN"}}`)
	if err := os.WriteFile(st.SettingsPath(), newer, 0o644); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(app.AppearanceView, 820, 1200)
	if err := tt.Click("English"); err != nil {
		t.Fatalf("click English: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if app.Locale.Applied != locale.Chinese || currentUILanguage() != locale.Chinese {
		t.Fatalf("failed save changed language: %+v ui=%q", app.Locale, currentUILanguage())
	}
	if _, ok := tt.Find("界面语言"); !ok {
		t.Errorf("appearance page left Chinese after failed save: %v", tt.Texts())
	}
	if _, ok := tt.Find("Language"); ok {
		t.Errorf("appearance page switched to English after failed save: %v", tt.Texts())
	}
	if !tt.HasText("简体中文（默认）") {
		t.Errorf("failed save did not keep the Chinese option selected/labeled: %v", tt.Texts())
	}
	if app.Locale.Err == "" || !strings.Contains(app.statusText(), "保存界面语言失败") {
		t.Errorf("failure not reported: err=%q status=%q", app.Locale.Err, app.statusText())
	}
	if raw, err := os.ReadFile(st.SettingsPath()); err != nil || string(raw) != string(newer) {
		t.Errorf("failed save changed settings.json: %q err=%v", raw, err)
	}
}
