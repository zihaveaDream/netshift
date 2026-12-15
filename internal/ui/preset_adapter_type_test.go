package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/netcfg"
)

func hasProfileName(list, name string) bool {
	for _, n := range strings.Split(list, ",") {
		if n == name {
			return true
		}
	}
	return false
}

func adapterTypeTestProfiles() []model.Profile {
	mk := func(name, adapter string) model.Profile {
		p := manageTestProfile(name, "测试", "10.10.0.10", "255.255.255.0", "")
		p.Adapter = adapter
		return p
	}
	return []model.Profile{
		mk("P以太", "以太网"),
		mk("P无线", "wlan"),
		mk("P虚拟", "公司VPN"),
		mk("P其他", "串口"),
		mk("P未知", "不存在的网卡"),
		mk("P空", ""),
		mk("P绑定", ""),
		mk("P绑定未知", ""),
	}
}

func TestPresetAdapterTypeFilterAssociatesLocalAdapters(t *testing.T) {
	app := newTestApp(t)
	eth := appliedEth()
	eth.Name = "以太网"
	wifi := netcfg.Adapter{GUID: "{WIFI-1}", Name: "WLAN", Up: true, IfType: 71,
		Category: netcfg.CategoryWiFi, IPv4: []string{"10.0.0.7"}, Masks: []string{"255.255.255.0"}}
	vpn := netcfg.Adapter{GUID: "{VPN-1}", Name: "公司VPN", Up: true, IfType: 6,
		Category: netcfg.CategoryVPN, IPv4: []string{"10.9.0.2"}, Masks: []string{"255.255.255.0"}}
	other := netcfg.Adapter{GUID: "{OTH-1}", Name: "串口", Up: true, IfType: 999,
		Category: netcfg.CategoryEthernet, IPv4: []string{"10.8.0.2"}, Masks: []string{"255.255.255.0"}}
	useAdapters(app, []netcfg.Adapter{eth, wifi, vpn, other})

	profiles := adapterTypeTestProfiles()
	if err := app.store.Save(profiles); err != nil {
		t.Fatal(err)
	}
	app.applyProfiles(profileLoad{profiles: profiles})
	// Bindings provide a GUID association when the saved Adapter name does
	// not match a local adapter; an unknown GUID stays unknown.
	if err := app.store.SaveRecommendations(model.RecommendationState{Bindings: []model.RecommendationBinding{
		{ProfileName: "P绑定", EnvironmentKey: "guid={WIFI-1}", GUID: "{WIFI-1}"},
		{ProfileName: "P绑定未知", EnvironmentKey: "guid={GONE}", GUID: "{GONE}"},
	}}); err != nil {
		t.Fatal(err)
	}
	app.Pre.RecLoaded = false
	app.ensureRecommendations()

	filtered := func(filter string) string {
		app.Pre.RecSources.AdapterTypeFilter = filter
		names := make([]string, 0)
		for _, p := range app.filteredProfiles() {
			names = append(names, p.Name)
		}
		return strings.Join(names, ",")
	}

	if got := filtered(profileAdapterTypeEthernet); got != "P以太" {
		t.Errorf("有线以太网 = %q", got)
	}
	if got := filtered(profileAdapterTypeWiFi); got != "P绑定,P无线" && got != "P无线,P绑定" {
		t.Errorf("无线 Wi-Fi = %q", got)
	}
	if got := filtered(profileAdapterTypeVirtual); got != "P虚拟" {
		t.Errorf("虚拟/VPN = %q", got)
	}
	if got := filtered(profileAdapterTypeOther); got != "P其他" {
		t.Errorf("其他类型 = %q", got)
	}
	if got := filtered(profileAdapterTypeUnknown); !strings.Contains(got, "P未知") || !strings.Contains(got, "P空") ||
		!strings.Contains(got, "P绑定未知") || strings.Contains(got, "P以太") || hasProfileName(got, "P绑定") {
		t.Errorf("未知类型 = %q", got)
	}
	if got := filtered(profileAdapterTypeAll); len(strings.Split(got, ",")) != len(profiles) {
		t.Errorf("全部网卡类型 = %q", got)
	}
	if got := filtered(""); len(strings.Split(got, ",")) != len(profiles) {
		t.Errorf("空过滤器 = %q", got)
	}

	// The association follows the local adapter list: remove the Wi-Fi
	// adapter and its profiles fall into 未知类型, not a stale Wi-Fi bucket.
	useAdapters(app, []netcfg.Adapter{eth, vpn, other})
	if got := filtered(profileAdapterTypeWiFi); got != "" {
		t.Errorf("Wi-Fi after removing the local adapter = %q", got)
	}
	if got := filtered(profileAdapterTypeUnknown); !strings.Contains(got, "P无线") || !strings.Contains(got, "P绑定") {
		t.Errorf("未知 after removing the local adapter = %q", got)
	}
	// Restoring the adapter re-associates them.
	useAdapters(app, []netcfg.Adapter{eth, wifi, vpn, other})
	if got := filtered(profileAdapterTypeWiFi); !strings.Contains(got, "P无线") || !strings.Contains(got, "P绑定") {
		t.Errorf("Wi-Fi after restoring the local adapter = %q", got)
	}

	// The list UI renders the adapter-type selector and filters by it.
	app.Pre.RecSources.AdapterTypeFilter = profileAdapterTypeWiFi
	tt := ui.NewTester(app.PresetsView, 960, 640)
	assertHoverHelp(t, tt, "按本地网卡关联说明", "推荐绑定的网卡 GUID")
	if !tt.HasText("全部网卡类型") && !tt.HasText("无线 Wi-Fi") {
		t.Errorf("adapter filter row missing: %v", tt.Texts())
	}
	if !tt.HasText("P无线") || !tt.HasText("P绑定") || tt.HasText("P以太") {
		t.Errorf("adapter filter view = %v", tt.Texts())
	}
	app.Pre.RecSources.AdapterTypeFilter = profileAdapterTypeUnknown
	tt.Frame()
	if !tt.HasText("P未知") || tt.HasText("P以太") {
		t.Errorf("unknown filter view = %v", tt.Texts())
	}
	// Unknown profiles are listed separately, never mixed into a typed bucket.
	app.Pre.RecSources.AdapterTypeFilter = profileAdapterTypeEthernet
	tt.Frame()
	if !tt.HasText("P以太") || tt.HasText("P未知") {
		t.Errorf("ethernet filter view = %v", tt.Texts())
	}
}
