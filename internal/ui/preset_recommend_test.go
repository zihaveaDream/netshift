package ui

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/store"
)

func recTestApp(t *testing.T) *App {
	t.Helper()
	app := newTestApp(t)
	useAdapters(app, []netcfg.Adapter{appliedEth()})
	mustSaveProfile(t, app, manageTestProfile("办公", "北京", "192.168.1.50", "255.255.255.0", "192.168.1.1", "223.5.5.5"))
	mustSaveProfile(t, app, manageTestProfile("绑定卡", "北京", "10.9.9.10", "255.255.255.0", ""))
	frequent := manageTestProfile("常用", "上海", "10.8.8.10", "255.255.255.0", "")
	frequent.Usage = 3
	mustSaveProfile(t, app, frequent)
	mustSaveProfile(t, app, manageTestProfile("无关", "广州", "172.31.1.10", "255.255.255.0", "172.31.1.1"))
	if err := app.store.SaveProfilePreferences(model.ProfilePreferences{Profiles: map[string]model.ProfilePreference{
		"绑定卡": {LastUsedAt: time.Now().Add(-time.Hour)},
	}}); err != nil {
		t.Fatal(err)
	}
	app.reloadProfilePrefs()
	app.Pre.RecSources.Environment = func() (recommendationEnvironment, error) {
		return recommendationEnvironment{
			GUID: "{ETH-1}", SSID: "OfficeWiFi", DNSSuffix: "corp.local",
			IPv4: []string{"192.168.1.20"}, Masks: []string{"255.255.255.0"},
			Gateways: []string{"192.168.1.1"},
		}, nil
	}
	return app
}

func TestRecommendationPanelReasonsBindIgnoreDelete(t *testing.T) {
	app := recTestApp(t)
	tt := ui.NewTester(app.PresetsView, 960, 900)
	if err := tt.Click("环境推荐"); err != nil {
		t.Fatal(err)
	}
	if !app.Pre.RecOpen {
		t.Fatal("recommendation panel did not open")
	}
	for _, want := range []string{
		"当前环境：", "SSID OfficeWiFi", "DNS 后缀 corp.local",
		"匹配依据：", "地址网段匹配 192.168.1.0/24", "网关匹配 192.168.1.1",
		"成功使用 3 次", "最近使用",
	} {
		if !tt.HasText(want) {
			t.Errorf("recommendation panel is missing %q: %v", want, tt.Texts())
		}
	}
	// 无关 is absent from the candidates.
	for _, item := range app.Pre.RecItems {
		if item.ProfileName == "无关" {
			t.Errorf("unrelated profile was recommended: %+v", app.Pre.RecItems)
		}
	}

	// Bind the first candidate through the panel and check the persisted
	// binding carries the injected environment identifiers.
	if err := tt.Click("绑定当前环境"); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(app.statusText(), "✓ 已绑定方案 办公 到当前环境") {
		t.Errorf("bind status = %q", app.statusText())
	}
	rec, err := app.store.LoadRecommendations()
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.Bindings) != 1 || rec.Bindings[0].ProfileName != "办公" ||
		rec.Bindings[0].GUID != "{ETH-1}" || rec.Bindings[0].SSID != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("ssid\x00officewifi"))) ||
		rec.Bindings[0].DNSSuffix != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("dns\x00corp.local"))) || rec.Bindings[0].Subnet != "192.168.1.0/24" ||
		rec.Bindings[0].Gateway != "192.168.1.1" {
		t.Fatalf("binding = %+v", rec.Bindings)
	}
	tt.Frame()
	if !tt.HasText("已绑定（1）") {
		t.Errorf("binding list not shown: %v", tt.Texts())
	}

	// Ignore the first candidate: it leaves the recommendation list and is
	// stored in the recommendations namespace.
	if err := tt.Click("忽略推荐"); err != nil {
		t.Fatal(err)
	}
	rec, _ = app.store.LoadRecommendations()
	if len(rec.Ignored) != 1 || rec.Ignored[0].ProfileName != "办公" {
		t.Fatalf("ignored = %+v", rec.Ignored)
	}
	if _, err := app.computeRecommendations(time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, item := range app.Pre.RecItems {
		if item.ProfileName == "办公" {
			t.Errorf("ignored profile still recommended: %+v", app.Pre.RecItems)
		}
	}
	tt.Frame()
	if !tt.HasText("已忽略（1）") {
		t.Errorf("ignored list not shown: %v", tt.Texts())
	}

	// Delete the ignore record: the candidate comes back.
	if err := tt.Click("删除忽略"); err != nil {
		t.Fatal(err)
	}
	rec, _ = app.store.LoadRecommendations()
	if len(rec.Ignored) != 0 {
		t.Errorf("delete ignore left %+v", rec.Ignored)
	}
	if !strings.HasPrefix(app.statusText(), "✓ 已删除方案 办公 的忽略记录") {
		t.Errorf("delete ignore status = %q", app.statusText())
	}
	tt.Frame()
	if !tt.HasText("办公（匹配分") {
		t.Errorf("candidate did not return after deleting the ignore: %v", tt.Texts())
	}

	// Delete the binding from the binding list.
	if err := tt.Click("删除绑定"); err != nil {
		t.Fatal(err)
	}
	rec, _ = app.store.LoadRecommendations()
	if len(rec.Bindings) != 0 {
		t.Errorf("delete binding left %+v", rec.Bindings)
	}
	tt.Frame()
}

func TestRecommendationSelectLoadsEditorOnlyAndFailureCases(t *testing.T) {
	app := recTestApp(t)
	f := &fakeSystem{}
	f.install(t, app, appliedEth())
	tt := ui.NewTester(app.PresetsView, 960, 900)
	if err := tt.Click("环境推荐"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("选择方案"); err != nil {
		t.Fatal(err)
	}
	if app.Pre.EditingOld != "办公" || app.Pre.Edit.IP != "192.168.1.50" {
		t.Errorf("selection did not load the profile into the editor: %q %+v", app.Pre.EditingOld, app.Pre.Edit)
	}
	if len(f.writes) != 0 || app.Apply.Pending != nil {
		t.Errorf("selecting a recommendation wrote or scheduled an apply: writes=%d pending=%v", len(f.writes), app.Apply.Pending)
	}
	if !strings.HasPrefix(app.statusText(), "✓ 已载入推荐方案 办公") {
		t.Errorf("select status = %q", app.statusText())
	}

	// A recommendation source failure is reported on refresh and never panics.
	app.Pre.RecSources.Environment = func() (recommendationEnvironment, error) {
		return recommendationEnvironment{}, errors.New("模拟 SSID 读取失败")
	}
	tt.Frame()
	if err := tt.Click("刷新推荐"); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(app.statusText(), "✗ 读取本机环境失败") || !strings.Contains(app.statusText(), "模拟 SSID 读取失败") {
		t.Errorf("source failure status = %q", app.statusText())
	}
	tt.Frame()
	if !tt.HasText("读取本机环境失败，未生成推荐：模拟 SSID 读取失败") {
		t.Errorf("source failure not shown in panel: %v", tt.Texts())
	}
	if len(app.Pre.RecItems) != 0 {
		t.Errorf("stale candidates after source failure: %+v", app.Pre.RecItems)
	}
	// The tray also reports the source failure instead of silently hiding the
	// matched section.
	menu := app.buildTrayMenu()
	if !menuHasLabel(menu, "匹配方案") || !menuHasLabel(menu, "读取本机环境失败：模拟 SSID 读取失败") {
		t.Errorf("tray did not report the source failure: %v", menuLabels(menu))
	}

	// Recommendation save failure keeps memory and disk unchanged.
	app.Pre.RecSources.Environment = func() (recommendationEnvironment, error) {
		return recommendationEnvironment{
			GUID: "{ETH-1}", IPv4: []string{"192.168.1.20"}, Masks: []string{"255.255.255.0"},
		}, nil
	}
	tt.Frame()
	before := app.Pre.Rec.Clone()
	clear := blockSettingsWrite(t, app)
	if err := tt.Click("绑定当前环境"); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(app.statusText(), "✗ 推荐记录保存失败") {
		t.Errorf("save failure status = %q", app.statusText())
	}
	if len(app.Pre.Rec.Bindings) != len(before.Bindings) {
		t.Errorf("memory recommendations changed after failed save: %+v", app.Pre.Rec)
	}
	disk, err := app.store.LoadRecommendations()
	if err != nil {
		t.Fatal(err)
	}
	if len(disk.Bindings) != 0 {
		t.Errorf("disk recommendations changed after failed save: %+v", disk.Bindings)
	}
	clear()

	// Selecting a recommendation that vanished is refused.
	app.recommendationSelect("已删除方案")
	if !strings.HasPrefix(app.statusText(), "✗ 推荐方案「已删除方案」已不存在") {
		t.Errorf("missing candidate status = %q", app.statusText())
	}
	// Ensure the recommendations namespace and other settings fields coexist.
	if err := app.store.SaveRecommendations(model.RecommendationState{Bindings: []model.RecommendationBinding{{ProfileName: "办公", EnvironmentKey: "guid={ETH-1}", GUID: "{ETH-1}"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(app.store.Dir, store.SettingsFile)); err != nil {
		t.Errorf("settings.json was not written: %v", err)
	}
}
