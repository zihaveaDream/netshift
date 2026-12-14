package ui

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"netshift/internal/environment"
	"netshift/internal/model"
	"netshift/internal/netcfg"
)

func traySubmenu(t *testing.T, m *mygo.Menu, label string) *mygo.MenuItem {
	t.Helper()
	for _, it := range m.Items() {
		if it.Label == label {
			if len(it.Submenu) == 0 && !it.Disabled {
				t.Fatalf("menu item %q has no submenu", label)
			}
			return it
		}
	}
	t.Fatalf("menu has no %q: %v", label, menuLabels(m))
	return nil
}

func traySubmenuItem(t *testing.T, parent *mygo.MenuItem, contains string) *mygo.MenuItem {
	t.Helper()
	for _, it := range parent.Submenu {
		if strings.Contains(it.Label, contains) {
			return it
		}
	}
	labels := make([]string, 0, len(parent.Submenu))
	for _, it := range parent.Submenu {
		labels = append(labels, it.Label)
	}
	t.Fatalf("submenu %q has no item containing %q: %v", parent.Label, contains, labels)
	return nil
}

func trayClickItem(it *mygo.MenuItem) {
	if it.Click != nil {
		it.Click(it, nil)
	}
}

func TestTrayCategoriesAndAdapterSwitchLatestData(t *testing.T) {
	app := newTestApp(t)
	eth := appliedEth()
	wlan := netcfg.Adapter{GUID: "{WIFI-1}", Name: "WLAN", Up: true, IfType: 71, Category: netcfg.CategoryWiFi,
		IPv4: []string{"10.0.0.7"}, Masks: []string{"255.255.255.0"}, Gateways: []string{"10.0.0.1"}}
	wlan.VirtualOrVPN = wlan.IsVirtualOrVPN()
	useAdapters(app, []netcfg.Adapter{eth, wlan})

	profiles := []model.Profile{
		manageTestProfile("P1置顶", "北京", "10.1.1.1", "255.255.255.0", ""),
		manageTestProfile("P2网段", "北京", "192.168.1.50", "255.255.255.0", "192.168.1.1"),
		manageTestProfile("P3最近", "上海", "10.2.2.2", "255.255.255.0", ""),
		manageTestProfile("P4高频", "上海", "10.3.3.3", "255.255.255.0", ""),
		manageTestProfile("P5其他", "上海", "10.4.4.4", "255.255.255.0", ""),
	}
	profiles[3].Usage = 5
	if err := app.store.Save(profiles); err != nil {
		t.Fatal(err)
	}
	app.applyProfiles(profileLoad{profiles: profiles})
	if err := app.store.SaveProfilePreferences(model.ProfilePreferences{Profiles: map[string]model.ProfilePreference{
		"P1置顶": {Pinned: true},
		"P3最近": {LastUsedAt: time.Now().Add(-time.Hour)},
	}}); err != nil {
		t.Fatal(err)
	}
	app.reloadProfilePrefs()
	var last *mygo.Menu
	app.setTrayMenu = func(m *mygo.Menu) { last = m }
	app.RefreshTrayMenu()
	if last == nil {
		t.Fatal("tray menu was not built")
	}
	for _, want := range []string{"置顶方案", "匹配方案", "最近使用", "高频方案", "地点：北京", "地点：上海",
		"切换方案：P1置顶 (10.1.1.1)", "切换方案：P2网段 (192.168.1.50)", "切换方案：P3最近 (10.2.2.2)",
		"切换方案：P4高频 (10.3.3.3)", "切换方案：P5其他 (10.4.4.4)"} {
		if !menuHasLabel(last, want) {
			t.Errorf("tray menu missing %q: %v", want, menuLabels(last))
		}
	}

	// 切换网卡 submenu switches the app selection and reports a stale entry
	// when the adapter list changed after the menu was built.
	adItem := traySubmenu(t, last, "切换网卡")
	wlanItem := traySubmenuItem(t, adItem, "WLAN")
	trayClickItem(wlanItem)
	if app.adapter != "WLAN" {
		t.Fatalf("adapter switch did not select WLAN: %q", app.adapter)
	}
	app.adapters = []netcfg.Adapter{eth}
	app.allAdapters = []netcfg.Adapter{eth}
	trayClickItem(wlanItem)
	if !strings.Contains(app.statusText(), "已不在当前列表") {
		t.Errorf("stale adapter click status = %q", app.statusText())
	}
}

func TestTrayEnvironmentSwitchUsesLatestDataWithoutWriting(t *testing.T) {
	app, f := newEnvTestApp(t)
	app.envStartNew()
	fillSampleEnvDraft(app, "客户现场")
	app.envSaveDraft()
	if len(app.Env.Envs) != 1 {
		t.Fatalf("environment was not saved: %+v", app.Env.Envs)
	}
	envID := app.Env.Envs[0].ID
	var last *mygo.Menu
	app.setTrayMenu = func(m *mygo.Menu) { last = m }
	app.RefreshTrayMenu()
	envItem := traySubmenu(t, last, "切换网络环境")
	placeItem := traySubmenuItem(t, envItem, "客户现场")
	trayClickItem(placeItem)
	waitIdle(t, app)
	if app.Env.Preview == nil || !app.Env.PreviewOpen || app.Env.Preview.EnvironmentName != "客户现场" {
		t.Fatalf("preview was not built for the clicked environment: %+v", app.Env.Preview)
	}
	if len(f.writes) != 0 {
		t.Errorf("clicking the environment wrote the system instead of previewing: %+v", f.writes)
	}

	// Rename the environment on disk, keeping its ID: clicking the old menu
	// item must preview the latest name, not the stale captured one.
	st, err := environment.NewStore(app.store.Dir).Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range st.Environments {
		if e.ID == envID {
			e.Name = "客户现场-改名"
		}
	}
	if err := environment.NewStore(app.store.Dir).Save(st); err != nil {
		t.Fatal(err)
	}
	trayClickItem(placeItem)
	waitIdle(t, app)
	if app.Env.Preview == nil || app.Env.Preview.EnvironmentName != "客户现场-改名" {
		t.Fatalf("stale environment data was previewed: %+v", app.Env.Preview)
	}
	if len(f.writes) != 0 {
		t.Errorf("preview wrote the system: %+v", f.writes)
	}

	// Delete it on disk: the click is refused and nothing is previewed.
	st.Environments = []*environment.Environment{}
	if err := environment.NewStore(app.store.Dir).Save(st); err != nil {
		t.Fatal(err)
	}
	app.Env.Preview = nil
	app.Env.PreviewOpen = false
	trayClickItem(placeItem)
	if app.Env.Preview != nil || !strings.Contains(app.statusText(), "网络环境已不存在") {
		t.Errorf("deleted environment click: preview %+v status %q", app.Env.Preview, app.statusText())
	}
	if len(f.writes) != 0 {
		t.Errorf("deleted environment wrote the system: %+v", f.writes)
	}
}

func TestTrayEnvironmentReadFailureIsReported(t *testing.T) {
	app := newTestApp(t)
	if err := os.WriteFile(environment.NewStore(app.store.Dir).Path(), []byte("{坏的环境文件"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.Env.Loaded = false
	var last *mygo.Menu
	app.setTrayMenu = func(m *mygo.Menu) { last = m }
	app.RefreshTrayMenu()
	envItem := traySubmenu(t, last, "切换网络环境")
	if !envItem.Disabled || len(envItem.Submenu) != 1 || !strings.HasPrefix(envItem.Submenu[0].Label, "读取网络环境失败：") {
		t.Errorf("corrupt environments menu item = %+v", envItem)
	}
	if _, errMsg := app.trayEnvironments(); errMsg == "" {
		t.Error("corrupt environments.json did not report an error")
	}
}

func TestCountProfileUseUpdatesRecentPreferencesAndTray(t *testing.T) {
	app := newTestApp(t)
	useSyntheticAdapter(app, "以太网")
	mustSaveProfile(t, app, manageTestProfile("A", "北京", "192.168.1.10", "255.255.255.0", ""))
	var last *mygo.Menu
	app.setTrayMenu = func(m *mygo.Menu) { last = m }
	if err := app.countProfileUse("A"); err != nil {
		t.Fatal(err)
	}
	prefs, err := app.store.LoadProfilePreferences()
	if err != nil {
		t.Fatal(err)
	}
	pref := prefs.Pref("A")
	if pref.UseCount != 1 || pref.LastUsedAt.IsZero() {
		t.Errorf("use preference = %+v", pref)
	}
	if last == nil {
		t.Fatal("use count did not rebuild the tray menu")
	}
	for _, want := range []string{"最近使用", "高频方案", "切换方案：A (192.168.1.10)"} {
		if !menuHasLabel(last, want) {
			t.Errorf("tray after use missing %q: %v", want, menuLabels(last))
		}
	}
	lastPref := pref
	clear := blockSettingsWrite(t, app)
	err = app.countProfileUse("A")
	if err == nil || !strings.Contains(err.Error(), "最近使用偏好未能保存") {
		t.Fatalf("preference save failure = %v", err)
	}
	if app.profiles[0].Usage != 2 {
		t.Errorf("profile usage not saved before the preference failure: %+v", app.profiles)
	}
	prefs, _ = app.store.LoadProfilePreferences()
	if prefs.Pref("A").UseCount != lastPref.UseCount {
		t.Errorf("preference changed on disk after failed save: %+v", prefs.Pref("A"))
	}
	if app.Pre.Prefs.Pref("A").UseCount != lastPref.UseCount {
		t.Errorf("memory preference changed after failed save: %+v", app.Pre.Prefs.Pref("A"))
	}
	clear()
	if err := app.countProfileUse("A"); err != nil {
		t.Fatal(err)
	}
	prefs, _ = app.store.LoadProfilePreferences()
	if prefs.Pref("A").UseCount != 2 {
		t.Errorf("use preference after retry = %+v", prefs.Pref("A"))
	}
}
