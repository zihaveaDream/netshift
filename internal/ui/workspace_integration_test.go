package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/netcfg"
)

func TestWorkspaceTypedPrefixAcrossFrames(t *testing.T) {
	a := newLayoutApp(t)
	tt := ui.NewTester(a.MainView, 1020, 900)
	typeField := func(label, input string) {
		r := bounds(t, tt, label)
		tt.ClickAt(r.X+r.W+rowGap+22, r.Y+r.H/2)
		tt.Key(ui.Cmd, ui.KeyA)
		for _, ch := range input {
			tt.Type(string(ch))
			tt.Frame()
		}
		tt.Key(0, ui.KeyTab)
		tt.Frame()
	}
	typeField("IP 地址：", "10.0.0.5/24")
	if a.Form.IP != "10.0.0.5" || a.Form.Mask != "255.255.255.0" {
		t.Errorf("CIDR: %+v", a.Form)
	}
	typeField("子网掩码：", "255.255.0.0")
	if a.Form.Mask != "255.255.0.0" {
		t.Errorf("手输掩码: %q", a.Form.Mask)
	}
	typeField("子网掩码：", "/8")
	if a.Form.Mask != "255.0.0.0" {
		t.Errorf("短前缀: %q", a.Form.Mask)
	}
}

func TestWorkspaceLargeTextFitsModeControls(t *testing.T) {
	resetAppearanceForTest(t)
	applyAppearanceTokens(model.AppearanceSettings{FontScale: model.AppearanceFontScaleLarge, Theme: model.AppearanceThemeDark}, false, false)
	a := newLayoutApp(t)
	for _, width := range []int{680, 780, 920, 944, 1020, 1100} {
		tt := ui.NewTester(a.MainView, width, 580)
		labels := []string{"IP 地址分配", "DNS 服务器", "保持不变", "清空网关", "配置历史", "网卡总览"}
		labels = append(labels, "工具箱", "Crafted By OAyy")
		if tt.HasText("网络环境") {
			t.Errorf("%d DIP 主窗底栏仍包含网络环境", width)
		}
		for _, label := range labels {
			r := bounds(t, tt, label)
			if r.X < 0 || r.X+r.W > float32(width) {
				t.Errorf("%d DIP %s 越界: %+v", width, label, r)
			}
		}
		if err := tt.Click("工具箱"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		r := bounds(t, tt, "网络环境")
		if r.X < 0 || r.X+r.W > float32(width) {
			t.Errorf("%d DIP 工具箱网络环境越界: %+v", width, r)
		}
		a.showNetworkPage()
	}
}

func TestOverviewSwitchAndPinnedWorkspace(t *testing.T) {
	a := headlessApp(t)
	left, right := appliedEth(), appliedEth()
	right.Name, right.GUID = "乙", "NIC-2"
	useAdapters(a, []netcfg.Adapter{left, right})
	a.adoptAdapter(left)
	a.Form.IP = "10.23.4.5"
	a.overviewEditAdapter(right)
	a.Form.IP = "10.23.4.6"
	a.overviewEditAdapter(left)
	if a.Form.IP != "10.23.4.5" {
		t.Fatalf("切回时草稿丢失: %+v", a.Form)
	}
	a.profiles = keyboardTestProfiles()
	a.Pre.PrefsLoaded = true
	p := a.profiles[1]
	a.Pre.Prefs.SetPref(p.Name, model.ProfilePreference{Pinned: true})
	a.selectFixedProfile(1)
	if a.Form.IP != p.PrimaryIP() {
		t.Fatalf("置顶方案未优先: %+v", a.Form)
	}
	if got := profileUseTotal(model.Profile{Usage: 8}, model.ProfilePreference{UseCount: 1}); got != 8 {
		t.Fatalf("成功次数重复累加: %d", got)
	}
}
