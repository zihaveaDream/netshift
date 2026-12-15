package ui

import (
	"errors"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/store"
)

func TestNetworkShellCopiesLiveAndIsolatesModals(t *testing.T) {
	resetLocaleForTest(t)
	app := newLayoutApp(t)
	live := app.currentAdapter().CurrentIP()
	app.Form.IP = "192.0.2.78"
	tt := ui.NewTester(app.MainView, 1020, 620)
	if err := tt.Click("复制当前配置"); err != nil {
		t.Fatal(err)
	}
	copied := tt.Clipboard()
	if !strings.Contains(copied, live) || strings.Contains(copied, app.Form.IP) {
		t.Fatalf("复制的不是网卡实值：%s", copied)
	}
	if err := tt.Click("计算机与网卡"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("计算机名") || !tt.HasText("工作组") || !tt.HasText("MAC 地址") || !app.mainModalOpen() {
		t.Fatal(tt.Texts())
	}
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if app.mainModalOpen() || app.work.SearchOpen || app.Form.IP != "192.0.2.78" {
		t.Fatal("弹窗操作影响了工作区")
	}
}

func TestNetworkPrefixSelector(t *testing.T) {
	app := newLayoutApp(t)
	app.Form.Mask = "255.255.255.0"
	tt := ui.NewTester(app.MainView, 1020, 620)
	if err := tt.Click("/24"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("/23") {
		t.Fatalf("前缀菜单未显示：%v", tt.Texts())
	}
	tt.Key(0, ui.KeyUp)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if app.Form.Mask != "255.255.254.0" || app.currentAdapter().Masks[0] != "255.255.255.0" {
		t.Fatalf("当前值或草稿不匹配：%s", app.Form.Mask)
	}
}

func TestNetworkThemeShortcutsPreserveDraft(t *testing.T) {
	resetAppearanceForTest(t)
	app := newLayoutApp(t)
	app.Appearance.setNativeSource = func(string) {}
	app.Appearance.probeSystem = func() (bool, bool) { return false, false }
	app.appearanceEnsureLoaded()
	app.Appearance.Draft.Accent = model.AppearanceAccentTeal
	app.Appearance.Draft.Weight = model.AppearanceWeightStrong
	app.toggleNetworkTheme(false)
	app.toggleNetworkTheme(true)
	if !activePalette.HighContrast {
		t.Fatal("高对比快捷入口未生效")
	}
	app.toggleNetworkTheme(true)
	if !activePalette.Dark || app.Appearance.Draft.Accent != model.AppearanceAccentTeal || app.Appearance.Draft.Weight != model.AppearanceWeightStrong {
		t.Fatal(app.Appearance)
	}
	got, err := app.store.LoadSettings()
	if err != nil || got.AppearanceValue().EffectiveTheme() != model.AppearanceThemeDark || got.AppearanceValue().Accent != "" || got.AppearanceValue().Weight != "" {
		t.Fatalf("快捷切换保存了未提交的偏好：%+v %v", got.Appearance, err)
	}
}

func TestNetworkNamedFillFromManager(t *testing.T) {
	resetLocaleForTest(t)
	app := newLayoutApp(t)
	app.Form.DNSMode = model.ModeManual
	app.work.Quick.Loaded = true
	servers := "10.20.0.52,10.20.0.53,10.20.0.54"
	app.work.Quick.Prefs = store.QuickFillPrefs{CustomDNS: []string{servers}, DNSNames: map[string]string{servers: "机房 DNS"}}
	tt := ui.NewTester(app.QuickFillView, 720, 940)
	if !tt.HasText("机房 DNS") {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click("填入"); err != nil {
		t.Fatal(err)
	}
	if app.Form.DNS1 != "10.20.0.52" || app.Form.DNS2 != "10.20.0.53" || len(app.Adv.DNS) != 3 || app.Adv.DNS[2].Value != "10.20.0.54" {
		t.Fatal(app.Adv.DNS)
	}
}

func TestNetworkFailedPreviewDoesNotScheduleRestore(t *testing.T) {
	app, id, writes, _, _ := restorePreviewFixture(t)
	read := readbackList
	readbackList = func() ([]netcfg.Adapter, error) { return nil, errors.New("offline fixture") }
	t.Cleanup(func() { readbackList = read })
	app.openRestorePreview(id)
	_, record := app.recordOf(id)
	if app.restorePreviewOpen() || len(writes.writes) != 0 || record.Restore != nil || len(app.PendingRestores()) != 0 {
		t.Fatal("预览失败改变了待恢复列表")
	}
}

func TestNetworkRollbackHighlightsOnlyDifferentSnapshotValues(t *testing.T) {
	ad := manualDNS(appliedEth(), "223.5.5.5", "114.114.114.114")
	target := stateOf(ad)
	target.DHCP = true
	target.IPv4 = []string{"192.168.1.33"}
	target.DNSSource = model.DNSSourceAuto
	target.DNS = []string{"192.168.1.1"}
	rows := buildConfigDiffRows(ad, target, model.ScopeAll, true)
	if len(rows) != 9 || previewCountChanged(rows) != 5 {
		t.Fatalf("对比内容不正确：%+v", rows)
	}
	for _, r := range rows {
		switch r.Key {
		case "mask", "gateway", "extra", "metric":
			if r.Changed {
				t.Errorf("未发生改变的字段被标记：%+v", r)
			}
		case "dns1":
			if !strings.Contains(r.After, "192.168.1.1") {
				t.Errorf("DNS快照读数缺失：%+v", r)
			}
		}
	}
}
