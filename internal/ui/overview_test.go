package ui

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/routing"
)

func ovAdapter(guid, name, ip, mask, gw string, ifMetric int, metricRead bool) netcfg.Adapter {
	ad := netcfg.Adapter{
		GUID: guid, Name: name, Description: name + " 驱动", Index: 12, MAC: "02AA11BB22CC",
		IPv4: []string{ip}, Masks: []string{mask}, Gateways: []string{gw},
		DNS: []string{"223.5.5.5", "114.114.114.114"}, DNSMode: netcfg.DNSConfig{Mode: model.ModeManual, Servers: []string{"223.5.5.5", "114.114.114.114"}},
		Up: true, DHCP: false, IfType: 6, Category: netcfg.CategoryEthernet, LinkSpeedMbps: 1000,
		InterfaceMetric: netcfg.InterfaceMetric{Value: ifMetric, Automatic: netcfg.No, Read: metricRead},
	}
	ad.VirtualOrVPN = ad.IsVirtualOrVPN()
	return ad
}

func ovTableText(entries []routing.RouteEntry) string {
	var b strings.Builder
	fmt.Fprintln(&b, "活动路由:")
	fmt.Fprintln(&b, "网络目标        网络掩码          网关       接口   跃点数")
	for _, e := range entries {
		if e.Persistent {
			continue
		}
		fmt.Fprintf(&b, "%s %s %s %s %s\n", e.Dest, e.Mask, e.Gateway, e.Interface, e.Metric)
	}
	fmt.Fprintln(&b, "永久路由:")
	fmt.Fprintln(&b, "  网络地址          网络掩码  网关地址  跃点数")
	for _, e := range entries {
		if !e.Persistent {
			continue
		}
		fmt.Fprintf(&b, "%s %s %s %s\n", e.Dest, e.Mask, e.Gateway, e.Metric)
	}
	return b.String()
}

func ovDefault(gw, iface, metric string) routing.RouteEntry {
	return routing.RouteEntry{Dest: "0.0.0.0", Mask: "0.0.0.0", Gateway: gw, Interface: iface, Metric: metric}
}

func TestOverviewEgressUsesAllAddressesAndBothMetrics(t *testing.T) {
	eth := ovAdapter("{ETH-1}", "以太网", "192.168.1.10", "255.255.255.0", "192.168.1.1", 10, true)
	eth.IPv4 = []string{"192.168.1.10", "10.0.0.5"}
	eth.Masks = []string{"255.255.255.0", "255.0.0.0"}
	eth.Gateways = []string{"192.168.1.1", "10.0.0.1"}
	wlan := ovAdapter("{WIFI-1}", "WLAN", "192.168.50.20", "255.255.255.0", "192.168.50.1", 40, true)
	wlan.Index = 15
	wlan.IfType = 71
	wlan.Category = netcfg.CategoryWiFi
	wlan.VirtualOrVPN = false
	entries := []routing.RouteEntry{
		ovDefault("10.0.0.1", "10.0.0.5", "15"),          // secondary address: 5 + 10 = 15
		ovDefault("192.168.50.1", "192.168.50.20", "70"), // 30 + 40 = 70
		{Dest: "127.0.0.0", Mask: "255.0.0.0", Gateway: "在链路上", Interface: "127.0.0.1", Metric: "331"},
	}
	info := deriveDefaultEgress([]netcfg.Adapter{eth, wlan}, entries, true, time.Now(), nil)
	if info.State != EgressOK || info.AdapterName != "以太网" || info.Effective != 15 {
		t.Fatalf("egress = %+v", info)
	}
	if !strings.Contains(info.Summary, "10.0.0.5") || !strings.Contains(info.Summary, "路由跃点 5 + 接口跃点 10 = 总跃点 15") {
		t.Errorf("summary = %q", info.Summary)
	}
	if info.RoleOf(eth) != "系统默认出口" || info.RoleOf(wlan) != "非默认出口" {
		t.Errorf("roles = %q / %q", info.RoleOf(eth), info.RoleOf(wlan))
	}
	line := GatewayLine(eth, entries, true, "10.0.0.1")
	if !strings.Contains(line, "路由跃点 5") || !strings.Contains(line, "接口跃点 10") || !strings.Contains(line, "合计 15") {
		t.Errorf("gateway line = %q", line)
	}
	// A gateway without a default route and no adapter gateway metric is
	// marked missing, never shown as 0.
	missingLine := GatewayLine(eth, entries, true, "192.168.1.1")
	if !strings.Contains(missingLine, "路由跃点缺失") {
		t.Errorf("missing gateway line = %q", missingLine)
	}
}

func TestOverviewEgressSameGatewayTieMissingNoneAndError(t *testing.T) {
	eth := ovAdapter("{ETH-1}", "以太网", "192.168.1.10", "255.255.255.0", "192.168.1.1", 10, true)
	wlan := ovAdapter("{WIFI-1}", "WLAN", "192.168.1.11", "255.255.255.0", "192.168.1.1", 5, true)
	wlan.Index = 15
	ads := []netcfg.Adapter{eth, wlan}

	// Same gateway on two cards, different effective totals: the lower wins.
	diff := []routing.RouteEntry{
		ovDefault("192.168.1.1", "192.168.1.10", "30"), // 30
		ovDefault("192.168.1.1", "192.168.1.11", "15"), // 15
	}
	info := deriveDefaultEgress(ads, diff, true, time.Now(), nil)
	if info.State != EgressOK || info.AdapterName != "WLAN" || info.Effective != 15 {
		t.Errorf("same gateway different totals = %+v", info)
	}
	if r := info.RoleOf(eth); r != "非默认出口" {
		t.Errorf("ethernet role = %q", r)
	}

	// Equal totals are a tie, both cards are labelled, never silently picked.
	tie := []routing.RouteEntry{
		ovDefault("192.168.1.1", "192.168.1.10", "15"), // 15
		ovDefault("192.168.1.1", "192.168.1.11", "15"), // 15
	}
	info = deriveDefaultEgress(ads, tie, true, time.Now(), nil)
	if info.State != EgressTie || len(info.Tied) != 2 || !strings.Contains(info.Summary, "并列") || info.Effective != 15 {
		t.Fatalf("tie = %+v", info)
	}
	if info.RoleOf(eth) != "默认出口并列" || info.RoleOf(wlan) != "默认出口并列" {
		t.Errorf("tie roles = %q / %q", info.RoleOf(eth), info.RoleOf(wlan))
	}

	// Missing interface metric: cannot rank, clearly labelled as missing.
	wlan.InterfaceMetric.Read = false
	ads[1] = wlan
	info = deriveDefaultEgress(ads, tie, true, time.Now(), nil)
	if info.State != EgressMissing || !strings.Contains(info.Summary, "信息缺失") || !strings.Contains(info.Summary, "接口跃点") {
		t.Fatalf("missing = %+v", info)
	}
	if info.RoleOf(wlan) != "默认出口无法判断（信息缺失）" {
		t.Errorf("missing role = %q", info.RoleOf(wlan))
	}

	// No default route in the active table.
	none := deriveDefaultEgress(ads, []routing.RouteEntry{{Dest: "10.0.0.0", Mask: "255.0.0.0", Gateway: "在链路上", Interface: "10.0.0.5", Metric: "1"}}, true, time.Now(), nil)
	if none.State != EgressNone || !strings.Contains(none.Summary, "没有活动默认路由") {
		t.Errorf("none = %+v", none)
	}

	// Unread and failed reads are distinct and never guessed.
	unread := deriveDefaultEgress(ads, nil, false, time.Now(), nil)
	if unread.State != EgressUnknown {
		t.Errorf("unread = %+v", unread)
	}
	failed := deriveDefaultEgress(ads, nil, false, time.Now(), errors.New("route print 失败"))
	if failed.State != EgressError || !strings.Contains(failed.Summary, "route print 失败") {
		t.Errorf("failed = %+v", failed)
	}
}

func TestOverviewViewShowsIdentityAddressesDNSMetricsEgressAndPresets(t *testing.T) {
	app := newTestApp(t)
	eth := ovAdapter("{11111111-AAAA}", "以太网", "192.168.1.10", "255.255.255.0", "192.168.1.1", 10, true)
	eth.IPv4 = []string{"192.168.1.10", "10.20.0.5"}
	eth.Masks = []string{"255.255.255.0", "255.255.0.0"}
	wlan := ovAdapter("{22222222-BBBB}", "WLAN", "192.168.50.20", "255.255.255.0", "192.168.50.1", 40, true)
	wlan.Index = 15
	wlan.IfType = 71
	wlan.Category = netcfg.CategoryWiFi
	wlan.VirtualOrVPN = false
	wlan.IPv4 = []string{"192.168.50.20"}
	wlan.Masks = []string{"255.255.255.0"}
	wlan.DNS = []string{"192.168.50.1"}
	wlan.DNSMode = netcfg.DNSConfig{Mode: model.ModeAuto, Servers: []string{"192.168.50.1"}}
	useAdapters(app, []netcfg.Adapter{eth, wlan})
	app.profiles = []model.Profile{
		{Name: "办公室", Location: "北京", Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}},
		{Name: "现场备用", Location: "天津", Adapter: "旧名字", IPv4: []string{"10.20.0.5"}, Masks: []string{"255.255.0.0"}},
		{Name: "无关方案", Location: "上海", Adapter: "USB网卡", IPv4: []string{"172.16.1.1"}, Masks: []string{"255.255.0.0"}},
	}
	app.overviewEnsureSettings()
	entries := []routing.RouteEntry{
		ovDefault("192.168.1.1", "192.168.1.10", "15"),
		ovDefault("192.168.50.1", "192.168.50.20", "70"),
	}
	app.overviewSetTable(ovTableText(entries), nil)

	tt := ui.NewTester(app.OverviewView, 1020, 900)
	for _, want := range []string{
		"系统默认出口说明", "以太网详情说明", "WLAN详情说明",
		"192.168.1.10/255.255.255.0", "10.20.0.5/255.255.0.0",
		"手动：223.5.5.5, 114.114.114.114", "自动 (DHCP)：192.168.50.1",
		"192.168.1.1", "总跃点 15", "系统默认出口",
		"办公室（北京） [网卡名、地址]", "现场备用（天津） [地址]",
		"192.168.50.1",
	} {
		if !tt.HasText(want) {
			t.Errorf("overview view missing %q; texts: %v", want, tt.Texts())
		}
	}
	assertHoverHelp(t, tt, "以太网详情说明", "{11111111-AAAA}", "以太网 驱动", "02AA11BB22CC", "路由跃点 5", "接口跃点 10", "合计 15")
	assertHoverHelp(t, tt, "WLAN详情说明", "非默认出口", "192.168.50.1  路由跃点 30  接口跃点 40  合计 70")
}

func TestOverviewVisibilityFollowsVirtualVPNFilter(t *testing.T) {
	app := newTestApp(t)
	eth := ovAdapter("{ETH-1}", "以太网", "192.168.1.10", "255.255.255.0", "192.168.1.1", 10, true)
	vm := syntheticAdapter("VMware Network Adapter VMnet8", "192.168.56.1", "000C29AABBCC", netcfg.CategoryVirtual)
	vm.GUID = "{VM-1}"
	vm.InterfaceMetric = netcfg.InterfaceMetric{Value: 5, Read: true}
	useAdapters(app, []netcfg.Adapter{eth, vm})
	app.overviewEnsureSettings()
	app.overviewSetTable("", nil)

	tt := ui.NewTester(app.OverviewView, 1020, 800)
	if !tt.HasText("以太网") || tt.HasText("VMware Network Adapter VMnet8") {
		t.Errorf("hidden virtual card is wrong: %v", tt.Texts())
	}
	if !tt.HasText("已隐藏 1 张虚拟/VPN 网卡") {
		t.Errorf("hidden visibility note missing: %v", tt.Texts())
	}
	// Showing them lists the virtual card too.
	app.ShowVirtualVPN = true
	app.applyAdapters([]netcfg.Adapter{eth, vm})
	tt.Frame()
	if !tt.HasText("VMware Network Adapter VMnet8") || !tt.HasText("包含虚拟/VPN 网卡") {
		t.Errorf("visible virtual card missing: %v", tt.Texts())
	}
	// The system default egress still considers a hidden VPN adapter's route:
	// a VPN default route is the real egress even when its card is filtered.
	app.ShowVirtualVPN = false
	app.applyAdapters([]netcfg.Adapter{eth, vm})
	entries := []routing.RouteEntry{ovDefault("192.168.56.1", "192.168.56.1", "6")}
	app.overviewSetTable(ovTableText(entries), nil)
	eg := app.overviewEgress()
	if eg.State != EgressOK || eg.AdapterName != "VMware Network Adapter VMnet8" {
		t.Errorf("hidden VPN egress = %+v", eg)
	}
	tt.Frame()
	if !tt.HasText("VMware Network Adapter VMnet8") || !tt.HasText("总跃点 6") {
		t.Errorf("hidden VPN egress not shown in summary: %v", tt.Texts())
	}
}

func TestOverviewFavoritesAreByGUIDAndPersist(t *testing.T) {
	app := newTestApp(t)
	eth := ovAdapter("{AAAA-1111}", "以太网", "192.168.1.10", "255.255.255.0", "192.168.1.1", 10, true)
	wlan := ovAdapter("{BBBB-2222}", "WLAN", "192.168.50.20", "255.255.255.0", "192.168.50.1", 20, true)
	wlan.Index = 15
	wlan.IfType = 71
	wlan.Category = netcfg.CategoryWiFi
	wlan.VirtualOrVPN = false
	useAdapters(app, []netcfg.Adapter{eth, wlan})
	app.adapters = []netcfg.Adapter{eth, wlan}
	app.overviewEnsureSettings()
	// Favorite the first card through the real view button.
	tt0 := ui.NewTester(app.OverviewView, 1020, 900)
	if err := tt0.Click("收藏"); err != nil {
		t.Fatalf("click favorite: %v", err)
	}
	if loaded, err := app.store.LoadSettings(); err != nil || !loaded.IsFavorite("{aaaa-1111}") || loaded.IsFavorite("{BBBB-2222}") {
		t.Fatalf("settings after favorite = %+v, %v", loaded, err)
	}
	// Rename the adapter: same GUID keeps its favorite, old name on another
	// GUID does not inherit it.
	renamed := eth
	renamed.Name = "以太网-新名"
	other := wlan
	other.Name = "以太网"
	other.GUID = "{CCCC-3333}"
	useAdapters(app, []netcfg.Adapter{renamed, other})
	tt := ui.NewTester(app.OverviewView, 1020, 900)
	if !tt.HasText("以太网-新名") || !tt.HasText("已收藏") {
		t.Errorf("favorite lost after rename: %v", tt.Texts())
	}
	// Toggle off saves the removal.
	app.overviewToggleFavorite(renamed)
	if loaded, err := app.store.LoadSettings(); err != nil || loaded.IsFavorite("{AAAA-1111}") {
		t.Errorf("favorite removal = %+v, %v", loaded, err)
	}
	// An adapter without a GUID cannot be favorited and writes nothing.
	noGUID := renamed
	noGUID.GUID = ""
	noGUID.Name = "无GUID网卡"
	useAdapters(app, []netcfg.Adapter{noGUID})
	before, _ := os.ReadFile(app.store.SettingsPath())
	app.overviewToggleFavorite(noGUID)
	if !strings.Contains(app.statusText(), "缺少 GUID") {
		t.Errorf("no-GUID status = %q", app.statusText())
	}
	after, _ := os.ReadFile(app.store.SettingsPath())
	if string(after) != string(before) {
		t.Errorf("settings changed for an adapter without GUID")
	}

	// A failed save leaves the previous favorite state in memory and on disk.
	app2 := newTestApp(t)
	eth2 := ovAdapter("{DDDD-4444}", "以太网", "192.168.1.10", "255.255.255.0", "192.168.1.1", 10, true)
	useAdapters(app2, []netcfg.Adapter{eth2})
	app2.overviewEnsureSettings()
	if err := os.Mkdir(app2.store.SettingsPath()+".tmp", 0o755); err != nil {
		t.Fatal(err)
	}
	app2.overviewToggleFavorite(eth2)
	if app2.Overview.Settings.IsFavorite("{DDDD-4444}") || !strings.Contains(app2.statusText(), "收藏保存失败") {
		t.Errorf("failed favorite save changed state: %+v status %q", app2.Overview.Settings, app2.statusText())
	}
	if _, err := os.Stat(app2.store.SettingsPath()); !os.IsNotExist(err) {
		t.Errorf("failed favorite save created settings.json: %v", err)
	}
}

func TestOverviewCopyAndDoubleClickEdit(t *testing.T) {
	app := newTestApp(t)
	eth := ovAdapter("{COPY-1}", "以太网", "192.168.1.10", "255.255.255.0", "192.168.1.1", 10, true)
	wlan := ovAdapter("{OTHER-2}", "WLAN", "192.168.50.20", "255.255.255.0", "192.168.50.1", 30, true)
	useAdapters(app, []netcfg.Adapter{eth, wlan})
	// Pin the card order so the first 复制 button is the Ethernet card.
	app.adapters = []netcfg.Adapter{eth, wlan}
	app.adapter = "WLAN"
	app.adapterGUID = wlan.GUID
	app.adapterLabel = wlan.Label()
	app.profiles = []model.Profile{{Name: "办公室", Adapter: "以太网"}}
	app.overviewEnsureSettings()
	app.overviewSetTable(ovTableText([]routing.RouteEntry{ovDefault("192.168.1.1", "192.168.1.10", "15")}), nil)

	edited := ""
	app.Overview.edit = func(ad netcfg.Adapter) { edited = ad.Name }
	tt := ui.NewTester(app.OverviewView, 1020, 900)
	initial := app.Overview.Selected
	for i := 0; i < 2; i++ {
		if err := tt.Click("以太网详情说明"); err != nil {
			t.Fatal(err)
		}
	}
	if app.Overview.Selected != initial || edited != "" || app.adapter != "WLAN" {
		t.Errorf("点击说明触发了网卡操作：selected=%q edit=%q current=%q", app.Overview.Selected, edited, app.adapter)
	}
	// Copy the first card's summary to the clipboard.
	if err := tt.Click("复制"); err != nil {
		t.Fatalf("copy click: %v", err)
	}
	clip := tt.Clipboard()
	for _, want := range []string{"网卡与身份：以太网  GUID {COPY-1}", "192.168.1.10/255.255.255.0", "DNS 来源与地址：手动：223.5.5.5, 114.114.114.114",
		"接口跃点：手动 10", "默认出口角色：系统默认出口", "匹配预设：办公室 [网卡名]", "系统实际默认出口："} {
		if !strings.Contains(clip, want) {
			t.Errorf("clipboard missing %q:\n%s", want, clip)
		}
	}
	// Double click the first card's title switches the selected adapter and
	// opens the edit action.
	r, ok := tt.Find("以太网")
	if !ok {
		t.Fatalf("card title not found: %v", tt.Texts())
	}
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	if edited != "以太网" {
		t.Errorf("double click edit hook = %q, want 以太网", edited)
	}
	if app.adapter != "以太网" || app.adapterGUID != eth.GUID {
		t.Errorf("selected adapter = %q / %q", app.adapter, app.adapterGUID)
	}
}

func TestOverviewTwoAdapterCompareAndLayout(t *testing.T) {
	app := newTestApp(t)
	eth := ovAdapter("{CMP-1}", "以太网", "192.168.1.10", "255.255.255.0", "192.168.1.1", 10, true)
	eth.IPv4 = []string{"192.168.1.10", "10.1.1.5"}
	eth.Masks = []string{"255.255.255.0"} // second address has a missing mask
	wlan := ovAdapter("{CMP-2}", "WLAN", "192.168.50.20", "255.255.255.0", "192.168.50.1", 40, false)
	wlan.Index = 15
	wlan.IfType = 71
	wlan.Category = netcfg.CategoryWiFi
	wlan.VirtualOrVPN = false
	wlan.DNSMode = netcfg.DNSConfig{}
	useAdapters(app, []netcfg.Adapter{eth, wlan})
	app.overviewEnsureSettings()
	app.overviewSetTable(ovTableText([]routing.RouteEntry{
		ovDefault("192.168.1.1", "192.168.1.10", "15"),
		ovDefault("192.168.50.1", "192.168.50.20", "50"),
	}), nil)
	app.Overview.CompareOpen = true
	tt := ui.NewTester(app.OverviewView, 1020, 1000)
	for _, want := range []string{"两卡对比", "网卡与身份", "全部 IP/掩码", "DNS 来源与地址", "接口跃点", "默认出口角色",
		"10.1.1.5（掩码缺失）", "未知（来源缺失）", "有缺失", "不同", "网卡 A：", "网卡 B："} {
		if !tt.HasText(want) {
			t.Errorf("compare view missing %q: %v", want, tt.Texts())
		}
	}
	// Narrow layout still builds with unique keys and all core panels.
	tt.SetSize(760, 620)
	tt.Frame()
	for _, want := range []string{"系统默认出口", "系统默认出口说明", "两卡对比", "以太网", "WLAN"} {
		if !tt.HasText(want) {
			t.Errorf("narrow overview missing %q", want)
		}
	}
}

func TestOverviewRouteViewAndToolboxEntryOrder(t *testing.T) {
	app, _ := routeTestApp(t)
	tt := ui.NewTester(app.RouteView, 900, 900)
	if !tt.HasText("分流向导") {
		t.Errorf("route view lost the wizard entry: %v", tt.Texts())
	}
	// The professional controls stay in place.
	for _, want := range []string{"分流路由配置", "IPv4 路由表管理", "执行", "关闭"} {
		if !tt.HasText(want) {
			t.Errorf("route view missing professional control %q", want)
		}
	}
	tb := ui.NewTester(app.ToolboxView, 480, 760)
	overview, okOverview := tb.Find("网卡总览")
	route, okRoute := tb.Find("内网分流路由")
	if !okOverview || !okRoute {
		t.Fatalf("toolbox cards missing: overview=%v route=%v", okOverview, okRoute)
	}
	if overview.Y >= route.Y {
		t.Errorf("网卡总览 should appear before 内网分流路由: overview y=%v route y=%v", overview.Y, route.Y)
	}
}
