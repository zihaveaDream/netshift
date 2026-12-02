package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/hostsys"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/routing"
	"netshift/internal/sysnet"
)

// newTestApp returns an app whose files live in a temporary directory.
func newTestApp(t *testing.T) *App {
	t.Helper()
	return New(t.TempDir(), "test")
}

func TestMainViewBuilds(t *testing.T) {
	app := newTestApp(t)
	tt := ui.NewTester(app.MainView, 820, 460)
	for _, want := range []string{
		"选择硬件", "网络适配器:", "启用网卡", "禁用网卡", "刷新数据",
		"计算机信息", "计算机名:", "工作组:", "修改计算机名", "修改工作组",
		"网卡 MAC 地址管理", "MAC 地址:", "随机生成MAC地址", "还原MAC地址",
		"Internet 协议版本 4 (TCP/IPv4) 属性", "自动获取地址", "使用以下地址",
		"IP 地址:", "子网掩码:", "默认网关:", "首选 DNS:", "备用 DNS:",
		"应用配置", "恢复自动获取", "导入配置", "保存当前配置", "高级选项", "工具箱",
	} {
		if !tt.HasText(want) {
			t.Errorf("main window is missing %q", want)
		}
	}
}

func TestRandomMACButton(t *testing.T) {
	app := newTestApp(t)
	tt := ui.NewTester(app.MainView, 820, 460)
	if err := tt.Click("随机生成MAC地址"); err != nil {
		t.Fatal(err)
	}
	if app.Form.MAC == "" {
		t.Fatal("the MAC field stayed empty")
	}
	if len(strings.ReplaceAll(app.Form.MAC, "-", "")) != 12 {
		t.Errorf("generated MAC %q is not 12 hex digits", app.Form.MAC)
	}
}

func TestRandomComputerNameButton(t *testing.T) {
	app := newTestApp(t)
	tt := ui.NewTester(app.MainView, 820, 460)
	if err := tt.Click("随机生成计算机名"); err != nil {
		t.Fatal(err)
	}
	if app.Form.Computer == "" {
		t.Error("the computer name stayed empty")
	}
}

func TestModeRadioSwitches(t *testing.T) {
	app := newTestApp(t)
	app.Form.Mode = 1
	tt := ui.NewTester(app.MainView, 820, 460)
	if err := tt.Click("自动获取地址"); err != nil {
		t.Fatal(err)
	}
	if app.Form.Mode != 0 {
		t.Errorf("mode = %d, want 0", app.Form.Mode)
	}
	if err := tt.Click("使用以下地址"); err != nil {
		t.Fatal(err)
	}
	if app.Form.Mode != 1 {
		t.Errorf("mode = %d, want 1", app.Form.Mode)
	}
}

func TestSubnetViewComputes(t *testing.T) {
	app := newTestApp(t)
	app.Sub.IP = "192.168.1.10"
	app.Sub.Prefix = 24
	app.recalcSubnet()
	tt := ui.NewTester(app.SubnetView, 460, 520)
	if !tt.HasText("192.168.1.0") {
		t.Errorf("network address missing, texts: %v", tt.Texts())
	}
	if !tt.HasText("192.168.1.255") {
		t.Errorf("broadcast address missing, texts: %v", tt.Texts())
	}
	if !tt.HasText("254") {
		t.Errorf("host count missing, texts: %v", tt.Texts())
	}
	if !tt.HasText("255.255.255.0") {
		t.Errorf("mask missing, texts: %v", tt.Texts())
	}
}

func TestAdvancedViewTabs(t *testing.T) {
	app := newTestApp(t)
	tt := ui.NewTester(app.AdvancedView, 620, 480)
	for _, want := range []string{"IP 地址", "网关地址", "DNS 服务器", "其他功能", "应用", "返回"} {
		if !tt.HasText(want) {
			t.Errorf("advanced view is missing %q", want)
		}
	}
	app.Adv.Tab = 1
	tt.Frame()
	if !tt.HasText("第一个网关写入主界面") {
		t.Errorf("gateway page not shown, texts: %v", tt.Texts())
	}
	app.Adv.Tab = 3
	tt.Frame()
	for _, want := range []string{"修改适配器跃点数", "自动", "自定义", "释放适配器的 IP 地址", "更新适配器的 IP 地址", "清除 DNS 解析程序缓存"} {
		if !tt.HasText(want) {
			t.Errorf("other page is missing %q", want)
		}
	}
}

func TestAdvancedAddsAddressRows(t *testing.T) {
	app := newTestApp(t)
	app.Adv.Tab = 0
	tt := ui.NewTester(app.AdvancedView, 620, 480)
	app.Adv.Draft.Value = "10.1.2.3"
	app.Adv.Draft.Mask = "255.255.0.0"
	tt.Frame()
	if err := tt.Click("添加"); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range app.Adv.IPs {
		if row.Value == "10.1.2.3" && row.Mask == "255.255.0.0" {
			found = true
		}
	}
	if !found {
		t.Errorf("the row was not added: %+v", app.Adv.IPs)
	}
}

func TestPresetsSavesProfile(t *testing.T) {
	app := newTestApp(t)
	app.Form.Mode = 1
	app.Form.IP = "192.168.5.10"
	app.Form.Mask = "255.255.255.0"
	app.Form.Gateway = "192.168.5.1"
	app.Form.DNS1 = "192.168.5.1"
	app.Pre.Name = "测试方案"
	app.Pre.Location = "测试地点"
	app.Pre.Edit = app.Form
	tt := ui.NewTester(app.PresetsView, 720, 520)
	if err := tt.Click("另存为新方案"); err != nil {
		t.Fatal(err)
	}
	if len(app.profiles) != 1 {
		t.Fatalf("saved %d profiles, want 1", len(app.profiles))
	}
	if app.profiles[0].Name != "测试方案" || app.profiles[0].PrimaryIP() != "192.168.5.10" {
		t.Errorf("profile = %+v", app.profiles[0])
	}
	// The file must round-trip through the store.
	reloaded, err := app.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded) != 1 || reloaded[0].Location != "测试地点" {
		t.Errorf("reloaded = %+v", reloaded)
	}
}

func TestPresetsDeleteProfile(t *testing.T) {
	app := newTestApp(t)
	if err := app.saveProfile("待删除", "某地"); err != nil {
		t.Fatal(err)
	}
	app.Pre.Name = "待删除"
	tt := ui.NewTester(app.PresetsView, 720, 520)
	if err := tt.Click("删除当前方案"); err != nil {
		t.Fatal(err)
	}
	if len(app.profiles) != 0 {
		t.Errorf("profiles left: %+v", app.profiles)
	}
}

func TestInheritFromLocation(t *testing.T) {
	app := newTestApp(t)
	older := model.Profile{Name: "办公室-旧", Location: "北京", IPv4: []string{"192.168.1.20"}, Masks: []string{"255.255.255.0"},
		DNS: []string{"192.168.1.1"}, Usage: 1}
	newer := model.Profile{Name: "办公室-新", Location: "北京", IPv4: []string{"192.168.1.30"}, Masks: []string{"255.255.0.0"},
		Gateways: []model.Gateway{{Addr: "192.168.0.1"}}, DNS: []string{"192.168.0.1", "8.8.8.8"}, Usage: 9}
	other := model.Profile{Name: "别处", Location: "上海", IPv4: []string{"10.0.0.5"}, Masks: []string{"255.0.0.0"}, Usage: 99}
	app.profiles = []model.Profile{older, newer, other}

	app.Pre.Location = "北京"
	app.Pre.Name = "办公室-新2"
	app.inheritFromLocation()

	if app.Pre.Edit.Gateway != "192.168.0.1" {
		t.Errorf("gateway = %q, want the most used profile's", app.Pre.Edit.Gateway)
	}
	if app.Pre.Edit.Mask != "255.255.0.0" || app.Pre.Edit.DNS1 != "192.168.0.1" || app.Pre.Edit.DNS2 != "8.8.8.8" {
		t.Errorf("inherited fields = %+v", app.Pre.Edit)
	}

	app.Pre.Location = "广州"
	app.inheritFromLocation()
	if app.Pre.Edit.Gateway != "192.168.0.1" {
		t.Error("a location with no profiles should leave the editor alone")
	}
}

func TestToolboxView(t *testing.T) {
	app := newTestApp(t)
	tt := ui.NewTester(app.ToolboxView, 480, 560)
	for _, want := range []string{"C网群Ping器", "网络连通性诊断", "子网掩码计算器", "内网分流路由", "代理与 Hosts 管理", "操作日志", "打开网络连接", "关于"} {
		if !tt.HasText(want) {
			t.Errorf("toolbox is missing %q", want)
		}
	}
}

func TestSnapshotAndPingSelectToMainForm(t *testing.T) {
	app := newTestApp(t)
	app.adapters = []netcfg.Adapter{{
		Name:     "以太网",
		IPv4:     []string{"192.168.10.20"},
		Masks:    []string{"255.255.255.0"},
		Gateways: []string{"192.168.10.1"},
		Up:       true,
	}}
	app.adapter = "以太网"
	app.captureSnapshot("以太网")
	snap, ok := app.currentSnapshot()
	if !ok || snap.Summary != "192.168.10.20" {
		t.Fatalf("snapshot = %+v, ok=%v", snap, ok)
	}

	app.Ping.Prefix = "10.0.5"
	app.Ping.SelectedHost = 88
	app.Form.Gateway = ""
	app.useSelectedPingIP()
	if app.Form.IP != "10.0.5.88" || app.Form.Mode != 1 {
		t.Errorf("useSelectedPingIP failed: %+v", app.Form)
	}
}

func TestDiagAndSysNetViewsBuild(t *testing.T) {
	app := newTestApp(t)
	tt := ui.NewTester(app.DiagView, 680, 560)
	for _, want := range []string{"基础连通性诊断", "一键开始诊断", "TCP 端口连通探测", "探测端口"} {
		if !tt.HasText(want) {
			t.Errorf("diag view missing %q", want)
		}
	}

	app.SysNet.Tab = 0
	tt2 := ui.NewTester(app.SysNetView, 760, 580)
	for _, want := range []string{"系统代理开关", "Hosts 快捷管理", "一键关闭代理", "保存并立即生效"} {
		if !tt2.HasText(want) {
			t.Errorf("sysnet proxy tab missing %q", want)
		}
	}

	app.SysNet.Tab = 1
	app.SysNet.Hosts = sysnet.ParseHosts("hosts", "127.0.0.1 localhost\n# 10.0.0.5 api.local # test\n")
	tt2.Frame()
	if !tt2.HasText("保存并刷新 DNS") {
		t.Errorf("sysnet hosts tab missing save button: %v", tt2.Texts())
	}
}

func TestRouteViewStructuredFilter(t *testing.T) {
	app := newTestApp(t)
	app.Route.Entries = []routing.RouteEntry{
		{Dest: "0.0.0.0", Mask: "0.0.0.0", Gateway: "192.168.1.1", Metric: "25"},
		{Dest: "10.0.0.0", Mask: "255.0.0.0", Gateway: "192.168.1.1", Metric: "1", Persistent: true},
	}
	app.Route.OnlyPersistent = true
	got := app.filteredRoutes()
	if len(got) != 1 || got[0].Dest != "10.0.0.0" {
		t.Errorf("filteredRoutes = %+v", got)
	}
}

func TestPresetsSaveEditorUsesEditorNotMainForm(t *testing.T) {
	app := newTestApp(t)
	app.Form.Mode = 1
	app.Form.IP = "10.0.0.1"
	app.Form.Mask = "255.0.0.0"

	app.Pre.Name = "独立方案"
	app.Pre.Location = "深圳"
	app.Pre.Edit = Form{
		Mode:    1,
		IP:      "192.168.88.10",
		Mask:    "255.255.255.0",
		Gateway: "192.168.88.1",
		DNS1:    "223.5.5.5",
	}
	app.saveEditor(false)
	if len(app.profiles) != 1 {
		t.Fatalf("saved %d profiles, want 1", len(app.profiles))
	}
	got := app.profiles[0]
	if got.PrimaryIP() != "192.168.88.10" || got.PrimaryGateway() != "192.168.88.1" || got.PrimaryDNS() != "223.5.5.5" {
		t.Errorf("saveEditor saved wrong fields (main form leaked?): %+v", got)
	}
}

func TestRequestPreservesMultiIPAndMainFormDNS(t *testing.T) {
	app := newTestApp(t)
	app.adapter = "以太网"
	app.Form.Mode = 1
	app.Form.IP = "192.168.1.10"
	app.Form.Mask = "255.255.255.0"
	app.Form.Gateway = "192.168.1.1"
	app.Form.DNS1 = "223.5.5.5"
	app.Form.DNS2 = "114.114.114.114"
	app.Adv.IPs = []AddressRow{
		{Value: "192.168.1.10", Mask: "255.255.255.0"},
		{Value: "10.20.30.40", Mask: "255.255.0.0"},
	}
	app.Adv.DNS = []AddressRow{{Value: "1.1.1.1"}} // stale DNS in Adv should be overridden by Form

	req, err := app.request()
	if err != nil {
		t.Fatal(err)
	}
	if len(req.IPv4) != 2 || req.IPv4[1] != "10.20.30.40" {
		t.Errorf("multi-IP lost: %+v", req.IPv4)
	}
	if len(req.DNS) != 2 || req.DNS[0] != "223.5.5.5" || req.DNS[1] != "114.114.114.114" {
		t.Errorf("main form DNS not synced: %+v", req.DNS)
	}
}

func TestDHCPModeIgnoresDisabledStaticDNS(t *testing.T) {
	app := newTestApp(t)
	app.adapter = "以太网"
	app.Form.Mode = 0 // 自动获取地址（输入框全部禁用）
	app.Form.IP = "192.168.1.10"
	app.Form.Mask = "255.255.255.0"
	app.Form.DNS1 = "invalid-leftover-dns"
	app.Adv.DNS = []AddressRow{{Value: "invalid-leftover-dns"}}

	req, err := app.request()
	if err != nil {
		t.Fatalf("request() failed in DHCP mode: %v", err)
	}
	if !req.DHCP || len(req.IPv4) != 0 || len(req.DNS) != 0 {
		t.Errorf("unexpected DHCP request: %+v", req)
	}
	profile := app.buildFullProfile("以太网", "")
	if err := profile.Validate(); err != nil {
		t.Errorf("DHCP profile validation blocked by stale disabled DNS: %v", err)
	}
}

func TestLogViewBuilds(t *testing.T) {
	app := newTestApp(t)
	app.LogText = "时间：2026-11-25 12:00:00\nIP地址：192.168.1.10"
	tt := ui.NewTester(app.LogView, 700, 560)
	if !tt.HasText("操作日志") || !tt.HasText("192.168.1.10") {
		t.Errorf("log view missing expected content: %v", tt.Texts())
	}
}

func TestPingViewBuilds(t *testing.T) {
	app := newTestApp(t)
	app.Ping.Prefix = "192.168.1"
	tt := ui.NewTester(app.PingView, 740, 740)
	for _, want := range []string{"网段:", "开始探测", "按当前网卡填入", "1", "254", "进度"} {
		if !tt.HasText(want) {
			t.Errorf("ping view is missing %q", want)
		}
	}
}

func TestRouteViewPreview(t *testing.T) {
	app := newTestApp(t)
	app.Route.Net = "10.0.0.0"
	app.Route.Mask = "255.0.0.0"
	app.Route.Gateway = "192.168.1.1"
	app.computeRoute()
	tt := ui.NewTester(app.RouteView, 700, 660)
	if !tt.HasText("分流设置") {
		t.Errorf("route view is missing the settings group: %v", tt.Texts())
	}
	if len(app.Route.Preview) == 0 {
		t.Errorf("no preview was computed: %v", app.Route.Err)
	}
}

// TestRefreshSummaryDistinguishesEqualCounts checks that two physical and two
// virtual adapters — where the visible and hidden counts are equal — report the
// hidden count instead of the all-virtual fallback wording.
func TestRefreshSummaryDistinguishesEqualCounts(t *testing.T) {
	if got, want := refreshSummary(2, 2, false), "✓ 已刷新：2 个网卡，已屏蔽 2 个虚拟/VPN 网卡"; got != want {
		t.Errorf("refreshSummary(2, 2, false) = %q, want %q", got, want)
	}
}

func TestAboutView(t *testing.T) {
	app := newTestApp(t)
	tt := ui.NewTester(app.AboutView, 420, 260)
	for _, want := range []string{"NetShift", "kn007", "mygo"} {
		if !tt.HasText(want) {
			t.Errorf("about window is missing %q", want)
		}
	}
}

// TestApplyRefreshedDataSyncsDHCPAdapter checks that a DHCP adapter whose lease
// arrives after the apply reaches every place showing it: the dropdown label, the
// status badge, the form fields and the advanced page.
func TestApplyRefreshedDataSyncsDHCPAdapter(t *testing.T) {
	app := newTestApp(t)
	app.host = hostsys.Info{Name: "PC", Workgroup: "WORKGROUP"}
	app.adapters = []netcfg.Adapter{{Name: "以太网", Up: true, DHCP: true}}
	app.adapter = "以太网"
	app.adapterLabel = app.adapterChoice()
	app.Form = Form{}
	app.Form.LoadFromAdapter(netcfg.Adapter{Name: "以太网", Up: true, DHCP: true}, app.host)
	if app.adapterLabel != "以太网 (无 IP)" {
		t.Fatalf("starting label = %q", app.adapterLabel)
	}

	app.applyRefreshedData([]netcfg.Adapter{{
		Name:     "以太网",
		Up:       true,
		DHCP:     true,
		IPv4:     []string{"192.168.1.33"},
		Masks:    []string{"255.255.255.0"},
		Gateways: []string{"192.168.1.1"},
		DNS:      []string{"223.5.5.5"},
	}}, app.host, false)

	if app.adapterLabel != "以太网 (192.168.1.33)" {
		t.Errorf("dropdown label = %q, want 以太网 (192.168.1.33)", app.adapterLabel)
	}
	if got := app.currentAdapter().Status(); got != "已连接" {
		t.Errorf("badge = %q, want 已连接", got)
	}
	if app.Form.IP != "192.168.1.33" || app.Form.Mask != "255.255.255.0" ||
		app.Form.Gateway != "192.168.1.1" || app.Form.DNS1 != "223.5.5.5" {
		t.Errorf("form = %+v", app.Form)
	}
	if app.Form.Mode != 0 {
		t.Errorf("mode = %d, want DHCP (0)", app.Form.Mode)
	}
	if len(app.Adv.IPs) != 1 || app.Adv.IPs[0].Value != "192.168.1.33" || app.Adv.IPs[0].Mask != "255.255.255.0" {
		t.Errorf("advanced page did not follow the DHCP lease: %+v", app.Adv.IPs)
	}
}

// syntheticAdapter builds an adapter for the virtual/VPN switch tests:
// virtual and VPN ones carry a category, physical ones Ethernet.
func syntheticAdapter(name, ip, mac string, category netcfg.AdapterCategory) netcfg.Adapter {
	ad := netcfg.Adapter{
		Name:     name,
		MAC:      mac,
		IPv4:     []string{ip},
		Masks:    []string{"255.255.255.0"},
		Gateways: []string{"192.168.1.1"},
		DNS:      []string{"223.5.5.5"},
		Up:       true,
		IfType:   6,
		Category: category,
	}
	ad.VirtualOrVPN = ad.IsVirtualOrVPN()
	return ad
}

// useAdapters installs list as the machine's adapters, sorted the way
// netcfg.List returns them, as a refresh does.
func useAdapters(app *App, list []netcfg.Adapter) {
	netcfg.SortAdapters(list)
	app.adapter = ""
	app.applyAdapters(list)
}

// TestVirtualAdaptersHiddenByDefault checks the default list: the virtual
// adapter is filtered out, sorted behind the physical one, counted for the
// switch label, and still in localMACSet so conflict checks know it as ours.
func TestVirtualAdaptersHiddenByDefault(t *testing.T) {
	app := newTestApp(t)
	vm := syntheticAdapter("VMware Network Adapter VMnet8", "192.168.56.1", "000C29AABBCC", netcfg.CategoryVirtual)
	eth := syntheticAdapter("以太网", "192.168.1.10", "AABBCCDDEEFF", netcfg.CategoryEthernet)
	useAdapters(app, []netcfg.Adapter{vm, eth})

	if app.ShowVirtualVPN {
		t.Error("virtual/VPN adapters are shown by default")
	}
	if len(app.adapters) != 1 || app.adapters[0].Name != "以太网" {
		t.Fatalf("visible adapters = %+v, want only 以太网", app.adapters)
	}
	if app.HiddenVirtualCount != 1 || app.VirtualFallback {
		t.Errorf("hidden count = %d, fallback = %v", app.HiddenVirtualCount, app.VirtualFallback)
	}
	if got := app.virtualToggleButtonLabel(); got != "显示虚拟/VPN (1)" {
		t.Errorf("switch label = %q", got)
	}
	if !app.localMACSet()["000C29AABBCC"] {
		t.Error("localMACSet() lost the hidden virtual adapter's MAC")
	}
}

// TestVirtualVPNSwitchDialogFlow drives the switch through its frames: the
// click opens the confirmation, 保持屏蔽 keeps the list, 获取并显示 adds the
// virtual adapter behind the physical one, and the next click hides it again,
// moving the selection back to a physical adapter.
func TestVirtualVPNSwitchDialogFlow(t *testing.T) {
	app := newTestApp(t)
	vm := syntheticAdapter("VMware Network Adapter VMnet8", "192.168.56.1", "000C29AABBCC", netcfg.CategoryVirtual)
	eth := syntheticAdapter("以太网", "192.168.1.10", "AABBCCDDEEFF", netcfg.CategoryEthernet)
	useAdapters(app, []netcfg.Adapter{vm, eth})
	tt := ui.NewTester(app.MainView, 900, 620)

	if err := tt.Click(app.virtualToggleButtonLabel()); err != nil {
		t.Fatal(err)
	}
	if !app.ConfirmShowVirtual {
		t.Fatal("clicking the switch did not ask before showing the adapters")
	}
	tt.Frame()
	if !tt.HasText("获取并显示") || !tt.HasText("保持屏蔽") {
		t.Fatalf("the confirmation dialog is not shown: %v", tt.Texts())
	}

	if err := tt.Click("保持屏蔽"); err != nil {
		t.Fatal(err)
	}
	if app.ConfirmShowVirtual || app.ShowVirtualVPN {
		t.Error("保持屏蔽 must close the dialog and leave the list alone")
	}
	if len(app.adapters) != 1 || app.HiddenVirtualCount != 1 {
		t.Errorf("keeping the filter changed the list: %+v", app.adapters)
	}

	if err := tt.Click(app.virtualToggleButtonLabel()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("获取并显示"); err != nil {
		t.Fatal(err)
	}
	if !app.ShowVirtualVPN {
		t.Fatal("获取并显示 did not show the virtual/VPN adapters")
	}
	if len(app.adapters) != 2 || app.adapters[0].Name != "以太网" || app.adapters[1].Name != vm.Name {
		t.Fatalf("shown adapters = %+v, want 以太网 then %s", app.adapters, vm.Name)
	}
	if got := app.statusText(); got != "✓ 已将 1 个虚拟/VPN 网卡加入适配器列表" {
		t.Errorf("status = %q", got)
	}

	// Select the virtual adapter, then hide it again with one click.
	app.selectAdapterByLabel(app.adapters[1].Label())
	tt.Frame()
	if app.adapter != vm.Name {
		t.Fatalf("selected adapter = %q, want the virtual one", app.adapter)
	}
	if err := tt.Click("屏蔽虚拟/VPN"); err != nil {
		t.Fatal(err)
	}
	if app.ShowVirtualVPN || len(app.adapters) != 1 || app.adapter != "以太网" {
		t.Errorf("hiding did not fall back to the physical adapter: shown=%v adapter=%q list=%+v",
			app.ShowVirtualVPN, app.adapter, app.adapters)
	}
	if app.Form.IP != "192.168.1.10" {
		t.Errorf("form still holds the virtual adapter's settings: %+v", app.Form)
	}
	if got := app.statusText(); got != "✓ 已一键屏蔽 1 个虚拟/VPN 网卡" {
		t.Errorf("status = %q", got)
	}
}

// TestAllVirtualAdaptersFallback checks the machine whose adapters are all
// virtual: they stay listed so there is something to configure, and the
// status bar says why instead of a count of hidden ones.
func TestAllVirtualAdaptersFallback(t *testing.T) {
	app := newTestApp(t)
	vm := syntheticAdapter("VMware Network Adapter VMnet8", "192.168.56.1", "000C29AABBCC", netcfg.CategoryVirtual)
	useAdapters(app, []netcfg.Adapter{vm})

	if !app.VirtualFallback || len(app.adapters) != 1 {
		t.Fatalf("fallback = %v, adapters = %+v", app.VirtualFallback, app.adapters)
	}
	if got := app.virtualToggleButtonLabel(); got != "仅虚拟/VPN 网卡 (1)" {
		t.Errorf("switch label = %q", got)
	}

	app.showVirtualVPN()
	if !app.ShowVirtualVPN || app.VirtualFallback {
		t.Errorf("showing them left fallback = %v", app.VirtualFallback)
	}
	if got := app.statusText(); got != "✓ 已将 1 个虚拟/VPN 网卡加入适配器列表" {
		t.Errorf("status = %q", got)
	}

	app.hideVirtualVPN()
	if !app.VirtualFallback || len(app.adapters) != 1 {
		t.Errorf("hiding left fallback = %v, adapters = %+v", app.VirtualFallback, app.adapters)
	}
	if got := app.statusText(); got != "⚠ 当前未检测到物理网卡，暂保留全部虚拟/VPN 网卡以便配置" {
		t.Errorf("status = %q", got)
	}
}

// TestVirtualVPNStatusWithoutVirtualAdapters covers a machine with none: the
// switch still works and the status bar says there was nothing to add or hide.
func TestVirtualVPNStatusWithoutVirtualAdapters(t *testing.T) {
	app := newTestApp(t)
	eth := syntheticAdapter("以太网", "192.168.1.10", "AABBCCDDEEFF", netcfg.CategoryEthernet)
	useAdapters(app, []netcfg.Adapter{eth})

	app.showVirtualVPN()
	if got := app.statusText(); got != "✓ 已开启显示虚拟/VPN 网卡（当前未检测到虚拟/VPN 网卡）" {
		t.Errorf("status after showing = %q", got)
	}
	app.hideVirtualVPN()
	if got := app.statusText(); got != "✓ 已开启屏蔽虚拟/VPN 网卡（当前无虚拟/VPN 网卡）" {
		t.Errorf("status after hiding = %q", got)
	}
}

// TestPresetsChineseNamesAndSearch checks the preset list renders Chinese
// names and locations, and that the search box filters by location and IP.
func TestPresetsChineseNamesAndSearch(t *testing.T) {
	app := newTestApp(t)
	app.profiles = []model.Profile{
		{Name: "北京总部-办公", Location: "北京总部", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}, Usage: 3},
		{Name: "上海机房-核心网", Location: "上海机房", IPv4: []string{"10.20.30.40"}, Masks: []string{"255.255.252.0"}, Usage: 7},
	}
	tt := ui.NewTester(app.PresetsView, 760, 560)
	for _, want := range []string{"北京总部-办公", "北京总部 · 192.168.1.10", "上海机房-核心网", "上海机房 · 10.20.30.40"} {
		if !tt.HasText(want) {
			t.Errorf("presets list is missing %q: %v", want, tt.Texts())
		}
	}

	app.Pre.Query = "上海"
	tt.Frame()
	if !tt.HasText("上海机房-核心网") {
		t.Errorf("searching by location dropped its profile: %v", tt.Texts())
	}
	if tt.HasText("北京总部-办公") {
		t.Errorf("searching by location kept the other profile: %v", tt.Texts())
	}

	app.Pre.Query = "192.168.1"
	tt.Frame()
	if !tt.HasText("北京总部-办公") || tt.HasText("上海机房-核心网") {
		t.Errorf("searching by IP matched the wrong profiles: %v", tt.Texts())
	}
}

func TestCancelAdapterSyncInvalidatesWait(t *testing.T) {
	app := newTestApp(t)
	app.mu.Lock()
	start := app.syncGen
	app.mu.Unlock()

	ctx, _, gen := app.startAdapterSync(time.Second)
	if !app.syncValid(gen) {
		t.Fatal("a freshly started sync should be valid")
	}
	if gen != start+1 {
		t.Errorf("generation = %d, want %d", gen, start+1)
	}

	app.cancelAdapterSync()
	if app.syncGen != gen+1 {
		t.Errorf("syncGen = %d, want %d", app.syncGen, gen+1)
	}
	if app.syncValid(gen) {
		t.Error("the cancelled generation must not post any more updates")
	}
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Error("cancelAdapterSync did not cancel the wait context")
	}

	// SetMainWindow(nil) must remain safe for headless callers/tests.
	app.SetMainWindow(nil)
}
