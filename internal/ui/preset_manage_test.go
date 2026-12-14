package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/store"
)

// blockSettingsWrite blocks the settings.json temporary path with a directory
// holding a file, so a preference or recommendation save fails while the old
// settings.json stays readable. The returned function clears the block.
func blockSettingsWrite(t *testing.T, app *App) func() {
	t.Helper()
	block := filepath.Join(app.store.Dir, store.SettingsFile+".tmp")
	if err := os.MkdirAll(block, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(block, "keep"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return func() { _ = os.RemoveAll(block) }
}

func mustSaveProfile(t *testing.T, app *App, p model.Profile) {
	t.Helper()
	if err := app.saveProfileModel(p, "", true); err != nil {
		t.Fatalf("save profile %s: %v", p.Name, err)
	}
}

func manageTestProfile(name, loc, ip, mask, gw string, dns ...string) model.Profile {
	p := model.Profile{
		Name: name, Location: loc, Adapter: "以太网",
		IPv4: []string{ip}, Masks: []string{mask}, DNS: dns,
	}
	if gw != "" {
		p.Gateways = []model.Gateway{{Addr: gw}}
	}
	return p
}

func TestPresetPreferencesSearchFilterAndPersistence(t *testing.T) {
	app := newTestApp(t)
	useSyntheticAdapter(app, "以太网")
	a := manageTestProfile("北京办公", "北京", "192.168.1.10", "255.255.255.0", "192.168.1.1", "223.5.5.5", "114.114.114.114")
	// Secondary IP and secondary DNS on B for full-search checks.
	b := manageTestProfile("上海机房", "上海", "10.0.0.5", "255.0.0.0", "", "8.8.8.8", "1.1.1.1")
	b.IPv4 = append(b.IPv4, "172.16.5.5")
	b.Masks = append(b.Masks, "255.255.0.0")
	c := model.Profile{Name: "北京备用", Location: "北京", Adapter: "以太网", DHCP: true, AddressMode: model.ModeAuto, DNSMode: model.ModeAuto}
	d := a.Clone()
	d.Name = "北京办公副本"
	mustSaveProfile(t, app, a)
	mustSaveProfile(t, app, b)
	mustSaveProfile(t, app, c)
	mustSaveProfile(t, app, d)
	if err := app.store.SaveProfilePreferences(model.ProfilePreferences{Profiles: map[string]model.ProfilePreference{
		"北京办公": {Favorite: true, Pinned: true, Note: "二楼弱电间", ColorTag: model.ProfileColorBlue},
	}}); err != nil {
		t.Fatal(err)
	}
	app.reloadProfilePrefs()

	tt := ui.NewTester(app.PresetsView, 960, 640)
	for _, want := range []string{"★ 收藏", "↑ 置顶", "备注：二楼弱电间", "重复配置：与 北京办公副本 相同"} {
		if !tt.HasText(want) {
			t.Errorf("list is missing %q: %v", want, tt.Texts())
		}
	}
	// Full search: secondary IP, secondary DNS and the note.
	app.Pre.Query = "172.16.5.5"
	tt.Frame()
	if !tt.HasText("上海机房") || tt.HasText("北京办公") {
		t.Errorf("searching the secondary IP matched wrong profiles: %v", tt.Texts())
	}
	app.Pre.Query = "1.1.1.1"
	tt.Frame()
	if !tt.HasText("上海机房") || tt.HasText("北京办公") {
		t.Errorf("searching the secondary DNS matched wrong profiles: %v", tt.Texts())
	}
	app.Pre.Query = "弱电"
	tt.Frame()
	if !tt.HasText("北京办公") || tt.HasText("上海机房") {
		t.Errorf("searching the note matched wrong profiles: %v", tt.Texts())
	}
	app.Pre.Query = ""

	// Type filters.
	app.Pre.TypeFilter = "自动获取"
	tt.Frame()
	if got := profileNames(app.filteredProfiles()); got != "北京备用" {
		t.Errorf("自动获取 filter = %s", got)
	}
	tt.Frame()
	if !tt.HasText("北京备用") || tt.HasText("上海机房") {
		t.Errorf("自动获取 filter view = %v", tt.Texts())
	}
	app.Pre.TypeFilter = "静态地址"
	if got := profileNames(app.filteredProfiles()); strings.Contains(got, "北京备用") || !strings.Contains(got, "上海机房") {
		t.Errorf("静态地址 filter = %s", got)
	}
	app.Pre.TypeFilter = "重复配置"
	if got := profileNames(app.filteredProfiles()); !strings.Contains(got, "北京办公") || !strings.Contains(got, "北京办公副本") || strings.Contains(got, "上海机房") {
		t.Errorf("重复配置 filter = %s", got)
	}
	app.Pre.TypeFilter = "保持原样"
	if got := app.filteredProfiles(); len(got) != 0 {
		t.Errorf("保持原样 filter = %s", profileNames(got))
	}
	app.Pre.TypeFilter = "全部类型"
	app.Pre.OnlyFavorites = true
	if got := profileNames(app.filteredProfiles()); got != "北京办公" {
		t.Errorf("只看收藏 filter = %s", got)
	}
	app.Pre.OnlyFavorites = false
	app.Pre.OnlyPinned = true
	if got := profileNames(app.filteredProfiles()); got != "北京办公" {
		t.Errorf("只看置顶 filter = %s", got)
	}
	app.Pre.OnlyPinned = false
	tt.Frame()

	// Toggle favourite and pin through the list actions, persisted to the
	// independent namespace.
	if err := tt.Click("上海机房"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("收藏"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("置顶"); err != nil {
		t.Fatal(err)
	}
	prefs, err := app.store.LoadProfilePreferences()
	if err != nil {
		t.Fatal(err)
	}
	if !prefs.Pref("上海机房").Favorite || !prefs.Pref("上海机房").Pinned {
		t.Errorf("favorite/pin not persisted: %+v", prefs.Pref("上海机房"))
	}
	tt.Frame()
	if err := tt.Click("取消置顶"); err != nil {
		t.Fatal(err)
	}
	prefs, _ = app.store.LoadProfilePreferences()
	if prefs.Pref("上海机房").Pinned {
		t.Error("取消置顶 did not clear the pin")
	}

	// Save note and colour tag through the editor button.
	app.Pre.Note = " 核心交换机 "
	app.Pre.ColorLabel = "绿"
	ttTall := ui.NewTester(app.PresetsView, 960, 980)
	if err := ttTall.Click("保存备注标签"); err != nil {
		t.Fatal(err)
	}
	prefs, _ = app.store.LoadProfilePreferences()
	got := prefs.Pref("上海机房")
	if got.Note != "核心交换机" || got.ColorTag != model.ProfileColorGreen {
		t.Errorf("note/color = %+v", got)
	}
	ttTall.Frame()
	if !ttTall.HasText("备注：核心交换机") {
		t.Errorf("saved note is not shown in the list: %v", ttTall.Texts())
	}
	// A preference save failure keeps the old memory and file state.
	before, _ := app.store.LoadProfilePreferences()
	clear := blockSettingsWrite(t, app)
	if err := ttTall.Click("取消收藏"); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(app.statusText(), "✗ 预设偏好保存失败") {
		t.Errorf("failure status = %q", app.statusText())
	}
	if app.Pre.Prefs.Pref("上海机房").Favorite != before.Pref("上海机房").Favorite {
		t.Errorf("memory preference changed after failed save: %+v", app.Pre.Prefs.Pref("上海机房"))
	}
	after, _ := app.store.LoadProfilePreferences()
	if after.Pref("上海机房") != before.Pref("上海机房") {
		t.Errorf("file preference changed after failed save: %+v", after.Pref("上海机房"))
	}
	clear()
}

func TestPresetGroupCollapseSortCopyAndBatch(t *testing.T) {
	app := newTestApp(t)
	useSyntheticAdapter(app, "以太网")
	a := manageTestProfile("A", "北京", "192.168.1.10", "255.255.255.0", "")
	b := manageTestProfile("B", "北京", "192.168.1.11", "255.255.255.0", "")
	c := manageTestProfile("C", "上海", "10.0.0.5", "255.0.0.0", "")
	mustSaveProfile(t, app, a)
	mustSaveProfile(t, app, b)
	mustSaveProfile(t, app, c)
	app.Pre.GroupByLocation = true
	tt := ui.NewTester(app.PresetsView, 960, 640)
	heading := "北京 · 2 个方案（点击折叠）"
	if !tt.HasText(heading) {
		t.Fatalf("group heading missing: %v", tt.Texts())
	}
	if err := tt.Click(heading); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("北京 · 2 个方案（已折叠，点击展开）") || tt.HasText("192.168.1.11") || !tt.HasText("C") {
		t.Errorf("collapsed group view = %v", tt.Texts())
	}
	prefs, _ := app.store.LoadProfilePreferences()
	if !prefs.IsCollapsed("北京") {
		t.Error("collapsed location not persisted")
	}
	if err := tt.Click("北京 · 2 个方案（已折叠，点击展开）"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("192.168.1.11") {
		t.Error("expanded group did not show its profiles")
	}
	prefs, _ = app.store.LoadProfilePreferences()
	if prefs.IsCollapsed("北京") {
		t.Error("expanded location still collapsed on disk")
	}

	// Copy selected profile under the next free 副本 name, with note/tag.
	if err := app.store.SaveProfilePreferences(model.ProfilePreferences{Profiles: map[string]model.ProfilePreference{
		"A": {Note: "原备注", ColorTag: model.ProfileColorPurple, Favorite: true, UseCount: 9},
	}}); err != nil {
		t.Fatal(err)
	}
	app.reloadProfilePrefs()
	tt.Frame()
	if err := tt.Click("A"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("复制方案"); err != nil {
		t.Fatal(err)
	}
	copied := app.profileNamed("A 副本")
	if copied == nil {
		t.Fatalf("copy missing: %s", profileNames(app.profiles))
	}
	if copied.PrimaryIP() != "192.168.1.10" || copied.Usage != 0 || copied.Location != "北京" {
		t.Errorf("copied profile = %+v", *copied)
	}
	if disk := loadDisk(t, app); len(disk) != 4 {
		t.Errorf("disk after copy = %s", profileNames(disk))
	}
	prefs, _ = app.store.LoadProfilePreferences()
	cp := prefs.Pref("A 副本")
	if cp.Note != "原备注" || cp.ColorTag != model.ProfileColorPurple || cp.Favorite || cp.UseCount != 0 {
		t.Errorf("copied preference = %+v", cp)
	}
	if app.Pre.EditingOld != "A 副本" {
		t.Errorf("editor did not switch to the copy: %q", app.Pre.EditingOld)
	}

	// Custom sort: move the selected profile down and check the saved order.
	app.Pre.GroupByLocation = false
	tt.Frame()
	if err := tt.Click("A"); err != nil {
		t.Fatal(err)
	}
	before := profileNames(app.filteredProfiles())
	if err := tt.Click("下移"); err != nil {
		t.Fatal(err)
	}
	after := profileNames(app.filteredProfiles())
	if before == after {
		t.Fatalf("下移 did not change the displayed order: %s", after)
	}
	prefs, _ = app.store.LoadProfilePreferences()
	if prefs.SortMode != model.ProfileSortCustom || app.Pre.SortLabel != "自定义排序" {
		t.Errorf("sort mode = %q label %q", prefs.SortMode, app.Pre.SortLabel)
	}
	// A fresh app reading the same directory keeps the custom order.
	app2 := New(app.store.Dir, "test")
	app2.ensureProfilePrefs()
	if got := profileNames(app2.filteredProfiles()); got != after {
		t.Errorf("custom order after reload = %s, want %s", got, after)
	}

	// Batch change location: check two profiles and apply one location.
	app.Pre.SortLabel = profileSortLabel(app.Pre.Prefs.SortMode)
	if err := tt.Click("批量改地点"); err != nil {
		t.Fatal(err)
	}
	if !app.Pre.BatchMode {
		t.Fatal("batch mode did not open")
	}
	if err := tt.Click("A"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("C"); err != nil {
		t.Fatal(err)
	}
	if app.batchCheckedCount() != 2 {
		t.Fatalf("checked = %d: %v", app.batchCheckedCount(), app.Pre.Checked)
	}
	app.Pre.BatchLocation = "新地点"
	tt.Frame()
	if err := tt.Click("应用到已选"); err != nil {
		t.Fatal(err)
	}
	if app.Pre.BatchMode {
		t.Error("batch mode stayed open after apply")
	}
	disk := map[string]string{}
	for _, p := range loadDisk(t, app) {
		disk[p.Name] = p.Location
	}
	if disk["A"] != "新地点" || disk["C"] != "新地点" || disk["B"] != "北京" {
		t.Errorf("locations after batch = %v", disk)
	}
	if !strings.HasPrefix(app.statusText(), "✓ 已修改 2 个方案的地点") {
		t.Errorf("batch status = %q", app.statusText())
	}
	// Batch apply failure keeps the profiles and the batch state.
	app.Pre.BatchMode = true
	app.Pre.Checked = map[string]bool{"B": true}
	app.Pre.BatchLocation = "失败地点"
	blockProfileWrite(t, app)
	app.applyBatchLocation()
	if !strings.HasPrefix(app.statusText(), "✗ ") || !app.Pre.BatchMode || !app.Pre.Checked["B"] {
		t.Errorf("batch failure: status %q batch %v checked %v", app.statusText(), app.Pre.BatchMode, app.Pre.Checked)
	}
	if app.profileNamed("B").Location != "北京" {
		t.Errorf("failed batch changed memory: %+v", app.profileNamed("B"))
	}
	_ = os.RemoveAll(filepath.Join(app.store.Dir, store.ProfileFile+".tmp"))
	app.Pre.BatchMode = false
	app.Pre.Checked = nil
}

func TestPresetRenameAndDeleteKeepPreferences(t *testing.T) {
	app := newTestApp(t)
	useSyntheticAdapter(app, "以太网")
	a := manageTestProfile("A", "北京", "192.168.1.10", "255.255.255.0", "")
	b := manageTestProfile("B", "上海", "10.0.0.5", "255.0.0.0", "")
	mustSaveProfile(t, app, a)
	mustSaveProfile(t, app, b)
	if err := app.store.SaveProfilePreferences(model.ProfilePreferences{Profiles: map[string]model.ProfilePreference{
		"A": {Favorite: true, Note: "注释A"},
		"B": {Pinned: true},
	}}); err != nil {
		t.Fatal(err)
	}
	rec := model.RecommendationState{
		Bindings: []model.RecommendationBinding{{ProfileName: "A", EnvironmentKey: "guid={X}", GUID: "{X}"}, {ProfileName: "B", EnvironmentKey: "guid={Y}", GUID: "{Y}"}},
		Ignored:  []model.RecommendationIgnore{{ProfileName: "A", EnvironmentKey: "guid={Z}"}},
	}
	if err := app.store.SaveRecommendations(rec); err != nil {
		t.Fatal(err)
	}
	app.reloadProfilePrefs()
	app.Pre.RecLoaded = false
	// Rename A to A2.
	renamed := a.Clone()
	renamed.Name = "A2"
	if err := app.saveProfileModel(renamed, "A", false); err != nil {
		t.Fatal(err)
	}
	prefs, err := app.store.LoadProfilePreferences()
	if err != nil {
		t.Fatal(err)
	}
	if prefs.Pref("A").Favorite || !prefs.Pref("A2").Favorite || prefs.Pref("A2").Note != "注释A" {
		t.Errorf("preferences after rename = %+v", prefs.Profiles)
	}
	st, err := app.store.LoadRecommendations()
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Bindings) != 2 || st.Bindings[0].ProfileName != "A2" || st.Bindings[1].ProfileName != "B" {
		t.Errorf("bindings after rename = %+v", st.Bindings)
	}
	if len(st.Ignored) != 1 || st.Ignored[0].ProfileName != "A2" {
		t.Errorf("ignored after rename = %+v", st.Ignored)
	}
	// Delete B: its preference and recommendation records go with it.
	if err := app.deleteProfile("B"); err != nil {
		t.Fatal(err)
	}
	prefs, _ = app.store.LoadProfilePreferences()
	if _, ok := prefs.Profiles["B"]; ok {
		t.Errorf("deleted profile preference left: %+v", prefs.Profiles)
	}
	st, _ = app.store.LoadRecommendations()
	if len(st.Bindings) != 1 || st.Bindings[0].ProfileName != "A2" {
		t.Errorf("bindings after delete = %+v", st.Bindings)
	}
	// The independent namespaces preserve each other on write.
	if err := app.store.SaveRecommendations(st); err != nil {
		t.Fatal(err)
	}
	prefs, err = app.store.LoadProfilePreferences()
	if err != nil || !prefs.Pref("A2").Favorite {
		t.Errorf("preferences clobbered by recommendation save: %+v, %v", prefs, err)
	}
}

func TestPresetPreferenceImportErrorShownNotFatal(t *testing.T) {
	app := newTestApp(t)
	useSyntheticAdapter(app, "以太网")
	mustSaveProfile(t, app, manageTestProfile("A", "北京", "192.168.1.10", "255.255.255.0", ""))
	// A damaged settings.json is backed up and reported; the list still opens.
	if err := os.WriteFile(filepath.Join(app.store.Dir, store.SettingsFile), []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.reloadProfilePrefs()
	tt := ui.NewTester(app.PresetsView, 960, 640)
	if app.Pre.PrefsErr == "" {
		t.Fatal("damaged settings.json did not report an error")
	}
	if !tt.HasText("预设偏好问题：") || !tt.HasText("A") {
		t.Errorf("view with damaged settings = %v", tt.Texts())
	}
	backups, _ := filepath.Glob(filepath.Join(app.store.Dir, store.SettingsFile+".bak-*"))
	if len(backups) == 0 {
		t.Error("damaged settings.json was not backed up")
	}
	// Saving a new preference recovers the file.
	app.Pre.PrefsErr = ""
	app.loadIntoEditor(*app.profileNamed("A"))
	app.toggleFavoriteSelected()
	if app.Pre.PrefsErr != "" || !app.Pre.Prefs.Pref("A").Favorite {
		t.Errorf("recovery failed: err %q prefs %+v", app.Pre.PrefsErr, app.Pre.Prefs)
	}
}
