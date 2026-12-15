package ui

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/hostsys"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/routing"
	"netshift/internal/store"
	"netshift/internal/sysnet"
)

// newTestApp returns an app whose files live in a temporary directory.
func newTestApp(t *testing.T) *App {
	t.Helper()
	return New(t.TempDir(), "test")
}

func TestMainViewBuilds(t *testing.T) {
	app := newLayoutApp(t)
	tt := ui.NewTester(app.MainView, 1020, 620)
	for _, want := range []string{
		"以太网", "已连接", "静态 IP", "刷新", "网卡开关", "网卡总览", "计算机与网卡",
		"当前配置", "回退上次配置", "子网掩码", "默认网关", "首选 DNS", "备用 DNS",
		"常用方案", "全部方案", "IPv4 与 DNS", "智能粘贴", "高级选项",
		"IP 地址分配", "DNS 服务器", "自动获取", "手动设置", "保持不变",
		"IP 地址：", "子网掩码：", "默认网关：", "首选 DNS：", "备用 DNS：",
		"应用前检测 IP 冲突", "恢复自动获取", "DHCP 历史", "重置", "存为方案", "预览变更",
	} {
		if !tt.HasText(want) {
			t.Errorf("main window is missing %q", want)
		}
	}
	if tt.HasText("智能粘贴…") {
		t.Error("main window still shows the old ellipsis paste label")
	}
	// 计算机名、工作组和 MAC 在独立的“计算机与网卡”弹窗中编辑。
	if err := tt.Click("计算机与网卡"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !app.work.SystemOpen {
		t.Fatal("clicking 计算机与网卡 did not open the system dialog")
	}
	for _, want := range []string{
		"计算机与网卡", "计算机名", "工作组", "随机",
		"MAC 地址", "还原原始 MAC", "随机生成", "预览变更", "重启电脑",
	} {
		if !tt.HasText(want) {
			t.Errorf("system dialog is missing %q", want)
		}
	}
}

func TestRandomMACButton(t *testing.T) {
	app := newLayoutApp(t)
	origFormMAC := app.Form.MAC
	tt := ui.NewTester(app.MainView, 1020, 620)
	if err := tt.Click("计算机与网卡"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	d := &app.work.Devices
	orig := d.systemMAC
	if orig == "" {
		t.Fatal("the system dialog did not load the adapter MAC")
	}
	for i := 0; i < 5 && d.systemMAC == orig; i++ {
		if err := tt.Click("随机生成"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	if d.systemMAC == "" || d.systemMAC == orig {
		t.Fatalf("the MAC field stayed unchanged: %q", d.systemMAC)
	}
	if len(strings.ReplaceAll(d.systemMAC, "-", "")) != 12 {
		t.Errorf("generated MAC %q is not 12 hex digits", d.systemMAC)
	}
	if app.Form.MAC != origFormMAC {
		t.Errorf("random MAC polluted the main draft: %q", app.Form.MAC)
	}
}

func TestRandomComputerNameButton(t *testing.T) {
	app := newLayoutApp(t)
	origFormComputer := app.Form.Computer
	tt := ui.NewTester(app.MainView, 1020, 620)
	if err := tt.Click("计算机与网卡"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	d := &app.work.Devices
	if err := tt.Click("随机"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if d.systemComputer == "" {
		t.Error("the computer name stayed empty")
	}
	if app.Form.Computer != origFormComputer {
		t.Errorf("random computer name polluted the main draft: %q", app.Form.Computer)
	}
}

func TestModeRadioSwitches(t *testing.T) {
	app := newLayoutApp(t)
	app.Form.Mode = 1
	tt := ui.NewTester(app.MainView, 820, 460)
	ipTitle := bounds(t, tt, "IP 地址分配")
	auto := bounds(t, tt, "自动获取")
	tt.ClickAt(auto.X+auto.W/2, ipTitle.Y+ipTitle.H/2)
	tt.Frame()
	if app.Form.Mode != 0 {
		t.Errorf("mode = %d, want 0", app.Form.Mode)
	}
	ipTitle = bounds(t, tt, "IP 地址分配")
	manual := bounds(t, tt, "手动设置")
	tt.ClickAt(manual.X+manual.W/2, ipTitle.Y+ipTitle.H/2)
	tt.Frame()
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
	assertHoverHelp(t, tt, "网关地址列表说明", "第一个网关写入主界面")
	if !tt.HasText("网关地址列表") {
		t.Errorf("gateway page not shown, texts: %v", tt.Texts())
	}
	app.Adv.Tab = 3
	tt.Frame()
	// v0.2.0: the metric choice is threefold — 保持 / 自动 / 手动 (was 自动 / 自定义).
	for _, want := range []string{"修改适配器跃点数", "保持", "自动", "手动", "释放适配器的 IP 地址", "更新适配器的 IP 地址", "清除 DNS 解析程序缓存"} {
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
	// Select the saved profile in the list: 删除当前方案 acts on the selected
	// saved profile, never on a name typed into the editor.
	tt := ui.NewTester(app.PresetsView, 720, 520)
	if err := tt.Click("待删除"); err != nil {
		t.Fatal(err)
	}
	if app.Pre.EditingOld != "待删除" {
		t.Fatalf("clicking the row did not select the profile: %+v", app.Pre)
	}
	if err := tt.Click("删除当前方案"); err != nil {
		t.Fatal(err)
	}
	// 删除 asks first, naming the profile it will remove.
	tt.Frame()
	if !tt.HasText("确认删除方案") || !tt.HasText("确定删除方案「待删除」吗") {
		t.Fatalf("the delete confirmation is not shown: %v", tt.Texts())
	}
	if len(app.profiles) != 1 {
		t.Fatalf("the profile was deleted before the confirmation: %+v", app.profiles)
	}
	if err := tt.Click("确认删除"); err != nil {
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
	for _, want := range []string{
		"C 网群 Ping 器", "网络连通性诊断", "网卡总览", "子网掩码计算器", "打开网络连接",
		"内网分流路由", "DHCP 历史记录", "网络环境", "配置历史与恢复", "备份与导入",
		"代理与 Hosts 管理", "IPv6 地址与 DNS", "外观与窗口", "操作日志",
	} {
		if !tt.HasText(want) {
			t.Errorf("toolbox is missing %q", want)
		}
	}
	if _, ok := tt.Find("关于"); ok {
		t.Error("toolbox should not show the About entry")
	}
	if _, ok := tt.Find("关于说明"); ok {
		t.Error("toolbox should not show the About help button")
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
	app.Route.Tab = 1
	app.Route.Filter = "no-match"
	tt := ui.NewTester(app.RouteView, 720, 580)
	if !tt.HasText("没有匹配的路由") || tt.HasText("尚未读取路由表") {
		t.Fatal("已有路由时错误显示为未读取")
	}
	if err := tt.Click("清除筛选"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Route.OnlyPersistent || app.Route.Filter != "" || !tt.HasText("10.0.0.0") || !tt.HasText("0.0.0.0") {
		t.Fatal("清除筛选后未恢复全部路由")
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
	app.Form.Mode = 0                 // 自动获取地址（地址输入框全部禁用）
	app.Form.DNSMode = model.ModeAuto // 自动获取 DNS：DNS 输入框禁用，残留内容不应用（v0.2.0 起 DNS 与地址分开选择）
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
	for _, want := range []string{"网段：", "开始探测", "按当前网卡填入", "1", "254", "进度"} {
		if !tt.HasText(want) {
			t.Errorf("ping view is missing %q", want)
		}
	}
}

func TestRouteViewPreview(t *testing.T) {
	app := newTestApp(t)
	// The single-network form (Route.Net without Targets) still works.
	app.Route.Net = "10.0.0.0"
	app.Route.Mask = "255.0.0.0"
	app.Route.Gateway = "192.168.1.1"
	app.computeRoute()
	tt := ui.NewTester(app.RouteView, 700, 660)
	if !tt.HasText("分流设置") {
		t.Errorf("route view is missing the settings group: %v", tt.Texts())
	}
	if len(app.Route.Preview) != 2 || !strings.HasPrefix(app.Route.Preview[0], "route delete") || !strings.HasPrefix(app.Route.Preview[1], "route add 10.0.0.0 ") {
		t.Errorf("single-network preview = %v, err %v", app.Route.Preview, app.Route.Err)
	}
	if !tt.HasText("按手动填写的单网段 10.0.0.0 执行") {
		t.Errorf("the hand-typed single network is not announced: %v", tt.Texts())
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
	app := newLayoutApp(t)
	vm := syntheticAdapter("VMware Network Adapter VMnet8", "192.168.56.1", "000C29AABBCC", netcfg.CategoryVirtual)
	eth := syntheticAdapter("以太网", "192.168.1.10", "AABBCCDDEEFF", netcfg.CategoryEthernet)
	useAdapters(app, []netcfg.Adapter{vm, eth})
	tt := ui.NewTester(app.MainView, 900, 620)

	openPicker := func() {
		t.Helper()
		name := app.currentAdapter().Name
		if err := tt.Click(name); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !app.work.AdaptersOpen {
			t.Fatalf("clicking %q did not open the adapter picker", name)
		}
	}

	// 虚拟/VPN 开关在选择网卡弹窗里；点击网卡名打开选择器。
	openPicker()
	if err := tt.Click(app.virtualToggleButtonLabel()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.work.AdaptersOpen {
		t.Error("the adapter picker did not close before the confirmation")
	}
	if !app.ConfirmShowVirtual {
		t.Fatal("clicking the switch did not ask before showing the adapters")
	}
	if !tt.HasText("获取并显示") || !tt.HasText("保持屏蔽") {
		t.Fatalf("the confirmation dialog is not shown: %v", tt.Texts())
	}

	if err := tt.Click("保持屏蔽"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.ConfirmShowVirtual || app.ShowVirtualVPN {
		t.Error("保持屏蔽 must close the dialog and leave the list alone")
	}
	if len(app.adapters) != 1 || app.HiddenVirtualCount != 1 {
		t.Errorf("keeping the filter changed the list: %+v", app.adapters)
	}

	openPicker()
	if err := tt.Click(app.virtualToggleButtonLabel()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("获取并显示"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !app.ShowVirtualVPN {
		t.Fatal("获取并显示 did not show the virtual/VPN adapters")
	}
	if len(app.adapters) != 2 || app.adapters[0].Name != "以太网" || app.adapters[1].Name != vm.Name {
		t.Fatalf("shown adapters = %+v, want 以太网 then %s", app.adapters, vm.Name)
	}
	if got := app.statusText(); got != "✓ 已将 1 个虚拟/VPN 网卡加入适配器列表" {
		t.Errorf("status = %q", got)
	}

	// 在选择网卡弹窗中切换到虚拟网卡，再打开选择器一键屏蔽。
	openPicker()
	if err := tt.Click("切换"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.work.AdaptersOpen {
		t.Error("the adapter picker stayed open after switching")
	}
	if app.adapter != vm.Name {
		t.Fatalf("selected adapter = %q, want the virtual one", app.adapter)
	}
	openPicker()
	if err := tt.Click("屏蔽虚拟/VPN"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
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
	for _, want := range []string{"北京总部-办公", "北京总部  192.168.1.10", "上海机房-核心网", "上海机房  10.20.30.40"} {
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

// dhcpLease builds a DHCP adapter holding ip, as a refresh would list it.
func dhcpLease(name, ip string) netcfg.Adapter {
	return netcfg.Adapter{
		Name:     name,
		MAC:      "021A2B3C4D5E",
		Up:       true,
		DHCP:     true,
		IfType:   6,
		IPv4:     []string{ip},
		Masks:    []string{"255.255.255.0"},
		Gateways: []string{"192.168.1.1"},
		DNS:      []string{"223.5.5.5", "114.114.114.114"},
	}
}

// useDHCPAdapters installs list as both the visible and the complete adapter
// list, as a refresh does, without touching the machine.
func useDHCPAdapters(app *App, list []netcfg.Adapter) {
	app.allAdapters = list
	app.adapters = list
	if len(list) > 0 {
		app.adapter = list[0].Name
	}
	app.adapterLabel = app.adapterChoice()
}

func TestDHCPHistoryViewBuilds(t *testing.T) {
	app := newTestApp(t)
	tt := ui.NewTester(app.DHCPHistoryView, 900, 620)
	for _, want := range []string{"记录上限与筛选", "保留上限：", "无限制", "50", "200", "500", "保存上限", "筛选记录：",
		"DHCP 自动获取记录", "时间", "网卡", "IPv4 / 掩码", "默认网关", "DNS", "立即采集当前", "复制全部", "清空历史", "关闭", "已记录 0 / 50 条", "暂无 DHCP 自动获取记录"} {
		if !tt.HasText(want) {
			t.Errorf("history window is missing %q", want)
		}
	}
	if app.DHCPHist.AdapterFilter != "全部网卡" || app.DHCPHist.LimitText != "50" || app.DHCPHist.Unlimited {
		t.Errorf("limit fields were not seeded from the history: %+v", app.DHCPHist)
	}
}

func TestDHCPHistoryViewShowsEntries(t *testing.T) {
	app := newTestApp(t)
	at := time.Date(2026, 12, 2, 10, 20, 1, 0, time.Local)
	app.dhcpHistory.Entries = []model.DHCPHistoryEntry{
		{At: at, Adapter: "以太网", AdapterType: "以太网", MAC: "02-1A-2B-3C-4D-5E", IP: "192.168.1.33", Mask: "255.255.255.0",
			Gateway: "192.168.1.1", DNS: []string{"223.5.5.5", "114.114.114.114"}, Source: "恢复DHCP"},
		{At: at.Add(-time.Hour), Adapter: "WLAN", AdapterType: "Wi-Fi", IP: "192.168.10.25", Mask: "255.255.0.0", Source: "自动检测"},
	}
	tt := ui.NewTester(app.DHCPHistoryView, 900, 620)
	for _, want := range []string{"2026-12-02", "10:20:01", "恢复DHCP", "以太网", "192.168.1.33", "255.255.255.0 (/24)", "192.168.1.1",
		"223.5.5.5", "114.114.114.114", "WLAN", "192.168.10.25", "255.255.0.0 (/16)", "自动检测",
		"填入静态", "复制", "删除", "已记录 2 / 50 条"} {
		if !tt.HasText(want) {
			t.Errorf("history window is missing %q: %v", want, tt.Texts())
		}
	}
	if err := tt.Click("展开租约详情 192.168.10.25"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Wi-Fi") {
		t.Error("展开租约详情缺少网卡类型")
	}
}

// TestDHCPHistoryAutoRecordAndDedup checks the passive recorder behind every
// adapter list: a lease is recorded once, an unchanged lease never again, a
// changed one anew, and the file follows.
func TestDHCPHistoryAutoRecordAndDedup(t *testing.T) {
	app := newTestApp(t)
	list := []netcfg.Adapter{dhcpLease("以太网", "192.168.1.33")}
	useDHCPAdapters(app, list)
	app.applyAdapters(list)
	if len(app.dhcpHistory.Entries) != 1 {
		t.Fatalf("first list recorded %d entries, want 1", len(app.dhcpHistory.Entries))
	}
	e := app.dhcpHistory.Entries[0]
	if e.Adapter != "以太网" || e.IP != "192.168.1.33" || e.Mask != "255.255.255.0" || e.Gateway != "192.168.1.1" ||
		e.AdapterType != "以太网" || e.MAC != "02-1A-2B-3C-4D-5E" || e.Source != "自动检测" ||
		strings.Join(e.DNS, ",") != "223.5.5.5,114.114.114.114" || e.At.IsZero() {
		t.Errorf("recorded entry = %+v", e)
	}
	if app.dhcpHistoryChipLabel() != "DHCP 历史 (1)" {
		t.Errorf("chip label = %q", app.dhcpHistoryChipLabel())
	}
	// The same lease on every later list: nothing more.
	for i := 0; i < 3; i++ {
		app.applyAdapters(list)
	}
	if len(app.dhcpHistory.Entries) != 1 {
		t.Fatalf("unchanged lease recorded again: %+v", app.dhcpHistory.Entries)
	}
	// A second adapter is compared against its own latest lease.
	list = []netcfg.Adapter{dhcpLease("以太网", "192.168.1.33"), dhcpLease("WLAN", "192.168.10.25")}
	useDHCPAdapters(app, list)
	app.applyAdapters(list)
	if len(app.dhcpHistory.Entries) != 2 || app.dhcpHistory.Entries[0].Adapter != "WLAN" {
		t.Fatalf("two adapters: %+v", app.dhcpHistory.Entries)
	}
	// A changed lease is a new entry on top.
	list = []netcfg.Adapter{dhcpLease("以太网", "192.168.1.34"), dhcpLease("WLAN", "192.168.10.25")}
	app.applyAdapters(list)
	if len(app.dhcpHistory.Entries) != 3 || app.dhcpHistory.Entries[0].IP != "192.168.1.34" {
		t.Fatalf("changed lease: %+v", app.dhcpHistory.Entries)
	}
	// The file on disk holds the same three entries.
	loaded, err := app.store.LoadDHCPHistory()
	if err != nil || len(loaded.Entries) != 3 || loaded.Entries[0].IP != "192.168.1.34" {
		t.Errorf("file = %+v, %v", loaded, err)
	}
}

// TestDHCPHistorySkipsUnusableAdapters covers what the recorder must leave
// alone: static, down, APIPA and virtual adapters, and adapters whose lease
// a DHCP wait is still following.
func TestDHCPHistorySkipsUnusableAdapters(t *testing.T) {
	app := newTestApp(t)
	static := dhcpLease("静态网卡", "192.168.1.10")
	static.DHCP = false
	down := dhcpLease("断开网卡", "192.168.1.11")
	down.Up = false
	apipa := dhcpLease("自动地址", "169.254.10.20")
	vm := syntheticAdapter("VMware Network Adapter VMnet8", "192.168.56.1", "000C29AABBCC", netcfg.CategoryVirtual)
	vm.DHCP = true
	list := []netcfg.Adapter{static, down, apipa, vm}
	app.allAdapters = list
	app.applyAdapters(list)
	if len(app.dhcpHistory.Entries) != 0 {
		t.Fatalf("unusable adapters were recorded: %+v", app.dhcpHistory.Entries)
	}
	if ok, reason := app.dhcpRecordable(static); ok || !strings.Contains(reason, "静态") {
		t.Errorf("static: %v %q", ok, reason)
	}
	if ok, reason := app.dhcpRecordable(apipa); ok || !strings.Contains(reason, "169.254") {
		t.Errorf("APIPA: %v %q", ok, reason)
	}
	// A machine with nothing but virtual adapters records them.
	app.VirtualFallback = true
	app.applyAdapters([]netcfg.Adapter{vm})
	if len(app.dhcpHistory.Entries) != 1 || app.dhcpHistory.Entries[0].Adapter != vm.Name {
		t.Errorf("virtual adapter on an all-virtual machine: %+v", app.dhcpHistory.Entries)
	}
	// While a DHCP wait follows an adapter, the passive recorder skips it.
	app.VirtualFallback = false
	app.dhcpHistory.Clear()
	app.mu.Lock()
	app.dhcpWaitAdapter = "以太网"
	app.dhcpWaitGen = 7
	app.mu.Unlock()
	eth := dhcpLease("以太网", "192.168.1.33")
	app.applyAdapters([]netcfg.Adapter{eth})
	if len(app.dhcpHistory.Entries) != 0 {
		t.Fatalf("the waiting adapter was recorded passively: %+v", app.dhcpHistory.Entries)
	}
	// A forced record is the wait's own and goes through.
	if n := app.recordDHCPFromAdapters([]netcfg.Adapter{eth}, "恢复DHCP", "以太网"); n != 1 || len(app.dhcpHistory.Entries) != 1 || app.dhcpHistory.Entries[0].Source != "恢复DHCP" {
		t.Errorf("forced record: added %d, entries %+v", n, app.dhcpHistory.Entries)
	}
	app.endDHCPWait(7)
	if app.dhcpWaitingFor("以太网") {
		t.Error("endDHCPWait did not clear the flag")
	}
	// Once the wait is over, the passive recorder sees the same lease and
	// adds nothing on top of the forced record.
	app.applyAdapters([]netcfg.Adapter{eth})
	if len(app.dhcpHistory.Entries) != 1 {
		t.Errorf("twin after the wait: %+v", app.dhcpHistory.Entries)
	}
}

// TestDHCPWaitFlagFollowsGeneration checks that only the wait that set the
// flag clears it: a newer wait's flag survives an older wait ending.
func TestDHCPWaitFlagFollowsGeneration(t *testing.T) {
	app := newTestApp(t)
	app.mu.Lock()
	gen := app.syncGen
	app.mu.Unlock()
	app.markDHCPWait("以太网", gen)
	if !app.dhcpWaitingFor("以太网") {
		t.Fatal("markDHCPWait did not flag the current generation")
	}
	app.markDHCPWait("WLAN", gen+5) // a generation that is not current
	if app.dhcpWaitingFor("WLAN") || !app.dhcpWaitingFor("以太网") {
		t.Fatal("a stale generation changed the flag")
	}
	app.mu.Lock()
	app.syncGen++ // a newer wait started
	app.syncGen++
	app.mu.Unlock()
	app.markDHCPWait("WLAN", app.syncGen)
	app.endDHCPWait(gen) // the old wait ends
	if !app.dhcpWaitingFor("WLAN") {
		t.Error("the old wait's end cleared the new wait's flag")
	}
	app.endDHCPWait(app.syncGen)
	if app.dhcpWaitingFor("WLAN") {
		t.Error("the flag survived its own wait's end")
	}
}

// TestDHCPHistorySearchAndAdapterFilter checks the search box against every
// field and the adapter dropdown.
func TestDHCPHistorySearchAndAdapterFilter(t *testing.T) {
	app := newTestApp(t)
	at := time.Now()
	app.dhcpHistory.Entries = []model.DHCPHistoryEntry{
		{At: at, Adapter: "以太网", AdapterType: "以太网", MAC: "02-1A-2B-3C-4D-5E", IP: "192.168.1.33", Mask: "255.255.255.0",
			Gateway: "192.168.1.1", DNS: []string{"223.5.5.5"}, Source: "恢复DHCP"},
		{At: at, Adapter: "WLAN", AdapterType: "Wi-Fi", MAC: "02-1A-2B-3C-4D-5F", IP: "10.20.30.40", Mask: "255.255.252.0",
			Gateway: "10.20.28.1", DNS: []string{"10.20.0.53"}, Source: "快照回退"},
	}
	opts := app.dhcpHistoryAdapterOptions()
	if len(opts) != 3 || opts[0] != "全部网卡" || opts[1] != "以太网" || opts[2] != "WLAN" {
		t.Errorf("adapter options = %v", opts)
	}
	for q, wantIP := range map[string]string{
		"wlan":            "10.20.30.40",
		"10.20.28.1":      "10.20.30.40",  // gateway
		"10.20.0.53":      "10.20.30.40",  // DNS
		"3c-4d-5e":        "192.168.1.33", // MAC, case-insensitive
		"快照":              "10.20.30.40",  // source
		"wi-fi":           "10.20.30.40",  // type
		"255.255.252.0":   "10.20.30.40",  // mask
		"192.168.1.33":    "192.168.1.33",
		"nothing-matches": "",
	} {
		app.DHCPHist.Query = q
		rows := app.filteredDHCPHistory()
		if wantIP == "" {
			if len(rows) != 0 {
				t.Errorf("query %q matched %+v", q, rows)
			}
			continue
		}
		if len(rows) != 1 || rows[0].entry.IP != wantIP {
			t.Errorf("query %q = %+v, want %s", q, rows, wantIP)
		}
	}
	app.DHCPHist.Query = ""
	app.DHCPHist.AdapterFilter = "WLAN"
	rows := app.filteredDHCPHistory()
	if len(rows) != 1 || rows[0].entry.Adapter != "WLAN" || rows[0].index != 1 {
		t.Errorf("adapter filter = %+v, want the WLAN entry at index 1", rows)
	}
	tt := ui.NewTester(app.DHCPHistoryView, 900, 620)
	if !tt.HasText("筛选出 1 条") || !tt.HasText("清除筛选") || tt.HasText("192.168.1.33") {
		t.Errorf("filtered view = %v", tt.Texts())
	}
	// A filter whose adapter vanished falls back to 全部网卡.
	app.dhcpHistory.Entries = app.dhcpHistory.Entries[:1]
	tt.Frame()
	if app.DHCPHist.AdapterFilter != "全部网卡" {
		t.Errorf("stale filter kept: %q", app.DHCPHist.AdapterFilter)
	}
}

// TestDHCPHistoryLimitChanges drives the limit chips, the typed limit and
// 无限制: a larger limit is accepted without a cap and saved, a smaller one
// cuts at once, 无限制 never cuts, and an invalid number changes nothing.
func TestDHCPHistoryLimitChanges(t *testing.T) {
	app := newTestApp(t)
	for i := 0; i < 60; i++ {
		app.dhcpHistory.Record(model.DHCPHistoryEntry{Adapter: "以太网", IP: "10.0.0." + strconv.Itoa(i)}, true)
	}
	if len(app.dhcpHistory.Entries) != 50 {
		t.Fatalf("precondition: %d entries, want 50", len(app.dhcpHistory.Entries))
	}
	tt := ui.NewTester(app.DHCPHistoryView, 900, 620)
	// The 200 chip: no cap, nothing to cut, saved.
	if err := tt.Click("200"); err != nil {
		t.Fatal(err)
	}
	if app.dhcpHistory.Limit != 200 || app.DHCPHist.LimitText != "200" || app.dhcpHistory.Unlimited {
		t.Errorf("after the 200 chip: limit %d, text %q, unlimited %v", app.dhcpHistory.Limit, app.DHCPHist.LimitText, app.dhcpHistory.Unlimited)
	}
	if !strings.HasPrefix(app.statusText(), "✓ 保留上限已保存：200 条") {
		t.Errorf("status = %q", app.statusText())
	}
	loaded, _ := app.store.LoadDHCPHistory()
	if loaded.Limit != 200 || len(loaded.Entries) != 50 {
		t.Errorf("file after the chip: %+v", loaded)
	}
	if !tt.HasText("已记录 50 / 200 条") {
		t.Errorf("badge = %v", tt.Texts())
	}
	// A typed limit of 1000: accepted.
	app.DHCPHist.LimitText = "1000"
	app.saveDHCPHistoryLimit()
	if app.dhcpHistory.Limit != 1000 {
		t.Errorf("typed 1000 = %d", app.dhcpHistory.Limit)
	}
	// A typed limit of 10: cut at once, here and in the file.
	app.DHCPHist.LimitText = "10"
	app.saveDHCPHistoryLimit()
	if app.dhcpHistory.Limit != 10 || len(app.dhcpHistory.Entries) != 10 {
		t.Errorf("typed 10: limit %d, %d entries", app.dhcpHistory.Limit, len(app.dhcpHistory.Entries))
	}
	loaded, _ = app.store.LoadDHCPHistory()
	if loaded.Limit != 10 || len(loaded.Entries) != 10 {
		t.Errorf("file after lowering: %+v", loaded)
	}
	// Invalid numbers are refused and the field goes back to the saved limit.
	for _, bad := range []string{"0", "-5", "abc", ""} {
		app.DHCPHist.LimitText = bad
		app.saveDHCPHistoryLimit()
		if app.dhcpHistory.Limit != 10 || app.DHCPHist.LimitText != "10" || !strings.HasPrefix(app.statusText(), "✗ 保留条数必须为大于 0 的整数") {
			t.Errorf("invalid %q: limit %d, text %q, status %q", bad, app.dhcpHistory.Limit, app.DHCPHist.LimitText, app.statusText())
		}
	}
	// The 无限制 chip: never cut, the limit kept for later.
	tt.Frame()
	if err := tt.Click("无限制"); err != nil {
		t.Fatal(err)
	}
	if !app.dhcpHistory.Unlimited || app.dhcpHistory.Limit != 10 || app.dhcpHistory.EffectiveLimit() != 0 || !app.DHCPHist.Unlimited {
		t.Errorf("after 无限制: %+v", app.dhcpHistory)
	}
	for i := 0; i < 80; i++ {
		app.dhcpHistory.Record(model.DHCPHistoryEntry{Adapter: "以太网", IP: "172.16." + strconv.Itoa(i) + ".5"}, true)
	}
	if len(app.dhcpHistory.Entries) != 90 {
		t.Errorf("unlimited history was cut: %d entries", len(app.dhcpHistory.Entries))
	}
	if err := app.store.SaveDHCPHistory(app.dhcpHistory); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("已记录 90 条（无限制）") {
		t.Errorf("badge = %v", tt.Texts())
	}
	loaded, _ = app.store.LoadDHCPHistory()
	if !loaded.Unlimited || len(loaded.Entries) != 90 {
		t.Errorf("file after 无限制: %+v", loaded)
	}
	// Unticking the box goes back to the stored limit and cuts again.
	app.DHCPHist.Unlimited = false
	app.saveDHCPHistoryLimit()
	if app.dhcpHistory.Unlimited || len(app.dhcpHistory.Entries) != 10 {
		t.Errorf("back to limited: unlimited %v, %d entries", app.dhcpHistory.Unlimited, len(app.dhcpHistory.Entries))
	}
}

// TestDHCPHistoryFillStaticFromRecord checks 填入静态: the record's lease
// lands in the main form as a static configuration and in the advanced page.
func TestDHCPHistoryFillStaticFromRecord(t *testing.T) {
	app := newTestApp(t)
	app.dhcpHistory.Entries = []model.DHCPHistoryEntry{
		{At: time.Now(), Adapter: "以太网", IP: "192.168.1.33", Mask: "255.255.255.0", Gateway: "192.168.1.1", DNS: []string{"223.5.5.5", "114.114.114.114"}, Source: "自动检测"},
	}
	tt := ui.NewTester(app.DHCPHistoryView, 900, 620)
	if err := tt.Click("填入静态"); err != nil {
		t.Fatal(err)
	}
	if app.Form.Mode != 1 || app.Form.IP != "192.168.1.33" || app.Form.Mask != "255.255.255.0" ||
		app.Form.Gateway != "192.168.1.1" || app.Form.DNS1 != "223.5.5.5" || app.Form.DNS2 != "114.114.114.114" {
		t.Errorf("form = %+v", app.Form)
	}
	if len(app.Adv.IPs) != 1 || app.Adv.IPs[0].Value != "192.168.1.33" || len(app.Adv.DNS) != 2 || len(app.Adv.GWs) != 1 {
		t.Errorf("advanced page not synced: %+v", app.Adv)
	}
	if !strings.HasPrefix(app.statusText(), "✓ 已将 192.168.1.33 填入主界面静态 IP") {
		t.Errorf("status = %q", app.statusText())
	}
	// A record of another adapter names both in the status.
	app.fillStaticFromDHCP(model.DHCPHistoryEntry{Adapter: "测试网卡-不存在", IP: "10.0.0.5", Mask: "255.0.0.0"})
	if !strings.Contains(app.statusText(), "记录来自网卡 测试网卡-不存在") || app.Form.DNS1 != "" {
		t.Errorf("status = %q, form = %+v", app.statusText(), app.Form)
	}
}

// TestDHCPHistoryDeleteCopyAndClear drives the row buttons and the footer:
// 删除 removes one entry, 复制 puts its text on the clipboard, and 清空历史
// asks first, keeps everything on 取消 and empties the file on confirmation.
func TestDHCPHistoryDeleteCopyAndClear(t *testing.T) {
	app := newTestApp(t)
	app.dhcpHistory.SetLimit(7, false)
	app.dhcpHistory.Entries = []model.DHCPHistoryEntry{
		{At: time.Now(), Adapter: "以太网", IP: "192.168.1.33", Mask: "255.255.255.0", Gateway: "192.168.1.1", DNS: []string{"223.5.5.5"}, Source: "恢复DHCP"},
		{At: time.Now(), Adapter: "WLAN", IP: "192.168.10.25", Mask: "255.255.255.0"},
	}
	tt := ui.NewTester(app.DHCPHistoryView, 900, 620)
	// 复制 on the first row.
	if err := tt.Click("复制"); err != nil {
		t.Fatal(err)
	}
	clip := tt.Clipboard()
	for _, want := range []string{"IPv4：192.168.1.33", "子网掩码：255.255.255.0", "默认网关：192.168.1.1", "DNS：223.5.5.5", "来源：恢复DHCP"} {
		if !strings.Contains(clip, want) {
			t.Errorf("clipboard is missing %q:\n%s", want, clip)
		}
	}
	if strings.Contains(clip, "192.168.10.25") {
		t.Errorf("copying one entry copied the other one too:\n%s", clip)
	}
	// 复制全部.
	if err := tt.Click("复制全部"); err != nil {
		t.Fatal(err)
	}
	clip = tt.Clipboard()
	if !strings.Contains(clip, "共 2 条") || !strings.Contains(clip, "192.168.1.33") || !strings.Contains(clip, "192.168.10.25") {
		t.Errorf("copy all = %q", clip)
	}
	// 删除 on the first row removes that entry only, here and in the file.
	if err := tt.Click("删除"); err != nil {
		t.Fatal(err)
	}
	if len(app.dhcpHistory.Entries) != 1 || app.dhcpHistory.Entries[0].IP != "192.168.10.25" {
		t.Fatalf("after 删除: %+v", app.dhcpHistory.Entries)
	}
	loaded, _ := app.store.LoadDHCPHistory()
	if len(loaded.Entries) != 1 || loaded.Entries[0].IP != "192.168.10.25" {
		t.Errorf("file after 删除: %+v", loaded.Entries)
	}
	// 清空历史 asks first; 取消 keeps the entry.
	if err := tt.Click("清空历史"); err != nil {
		t.Fatal(err)
	}
	if !app.DHCPHist.ConfirmClear {
		t.Fatal("清空历史 did not open the confirmation")
	}
	tt.Frame()
	if !tt.HasText("确认清空 DHCP 历史") {
		t.Fatalf("the confirmation is not shown: %v", tt.Texts())
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if app.DHCPHist.ConfirmClear || len(app.dhcpHistory.Entries) != 1 {
		t.Errorf("取消 cleared or left the dialog open: %+v", app.dhcpHistory.Entries)
	}
	// 清空历史 again, confirmed (确认清空 is the dialog's button): empty,
	// the limit kept, the file empty.
	if err := tt.Click("清空历史"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("确认清空"); err != nil {
		t.Fatal(err)
	}
	if app.DHCPHist.ConfirmClear || len(app.dhcpHistory.Entries) != 0 || app.dhcpHistory.Limit != 7 {
		t.Errorf("after confirming: entries %+v, limit %d", app.dhcpHistory.Entries, app.dhcpHistory.Limit)
	}
	loaded, _ = app.store.LoadDHCPHistory()
	if len(loaded.Entries) != 0 || loaded.Limit != 7 {
		t.Errorf("file after clearing: %+v", loaded)
	}
	if !strings.HasPrefix(app.statusText(), "✓ 已清空 1 条 DHCP 历史记录") {
		t.Errorf("status = %q", app.statusText())
	}
	// With nothing left, the buttons are disabled and the chip has no count.
	tt.Frame()
	if app.dhcpHistoryChipLabel() != "DHCP 历史" || !tt.HasText("暂无 DHCP 自动获取记录") {
		t.Errorf("empty state: chip %q, texts %v", app.dhcpHistoryChipLabel(), tt.Texts())
	}
}

// TestDHCPHistoryCollectNowHeadless checks 立即采集当前 without a window: the
// cached adapter list is used, the lease is recorded even if unchanged, and a
// non-DHCP adapter is refused with the reason.
func TestDHCPHistoryCollectNowHeadless(t *testing.T) {
	app := newTestApp(t)
	eth := dhcpLease("以太网", "192.168.1.33")
	useDHCPAdapters(app, []netcfg.Adapter{eth})
	app.applyAdapters([]netcfg.Adapter{eth})
	if len(app.dhcpHistory.Entries) != 1 {
		t.Fatalf("precondition: %+v", app.dhcpHistory.Entries)
	}
	app.collectDHCPNow()
	if len(app.dhcpHistory.Entries) != 2 || app.dhcpHistory.Entries[0].Source != "手动采集" || app.dhcpHistory.Entries[1].Source != "自动检测" {
		t.Fatalf("collect now: %+v", app.dhcpHistory.Entries)
	}
	if !strings.HasPrefix(app.statusText(), "✓ 已采集 [以太网] 当前 DHCP 租约：192.168.1.33") {
		t.Errorf("status = %q", app.statusText())
	}
	// A static adapter is refused with the reason.
	static := dhcpLease("静态网卡", "192.168.1.10")
	static.DHCP = false
	useDHCPAdapters(app, []netcfg.Adapter{eth, static})
	app.adapter = "静态网卡"
	app.collectDHCPNow()
	if !strings.HasPrefix(app.statusText(), "⚠ [静态网卡] 当前为静态 IP") {
		t.Errorf("status = %q", app.statusText())
	}
	// No adapter at all.
	app.adapter = ""
	app.collectDHCPNow()
	if !strings.HasPrefix(app.statusText(), "✗ 没有可用的网卡") {
		t.Errorf("status = %q", app.statusText())
	}
}

// TestDHCPHistoryLoadedOnStartup checks the history file is read before the
// adapters at startup, a damaged file is reported but never in the way, and
// the main window's chip counts the entries.
func TestDHCPHistoryLoadedOnStartup(t *testing.T) {
	dir := t.TempDir()
	s := store.New(dir)
	h := model.NewDHCPHistory()
	h.SetLimit(120, false)
	h.Record(model.DHCPHistoryEntry{Adapter: "以太网", IP: "192.168.1.33", Source: "自动检测"}, true)
	if err := s.SaveDHCPHistory(h); err != nil {
		t.Fatal(err)
	}
	app := New(dir, "test")
	if app.dhcpHistory.Limit != 120 || len(app.dhcpHistory.Entries) != 1 || app.DHCPHist.LimitText != "120" || app.dhcpHistoryErr != "" {
		t.Errorf("startup load: %+v, fields %+v, err %q", app.dhcpHistory, app.DHCPHist, app.dhcpHistoryErr)
	}
	tt := ui.NewTester(app.MainView, 900, 560)
	if !tt.HasText("DHCP 历史 (1)") {
		t.Errorf("main window chip = %v", tt.Texts())
	}

	// A damaged file: reported in the status bar and the window, app usable.
	dir2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir2, store.DHCPHistoryFile), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	app2 := New(dir2, "test")
	if app2.dhcpHistoryErr == "" || !strings.Contains(app2.dhcpHistoryErr, "已备份") {
		t.Fatalf("damaged file not reported: %q", app2.dhcpHistoryErr)
	}
	if app2.dhcpHistory.Limit != 50 || len(app2.dhcpHistory.Entries) != 0 {
		t.Errorf("damaged file yielded %+v", app2.dhcpHistory)
	}
	if !strings.HasPrefix(app2.statusText(), "⚠ ") {
		t.Errorf("status = %q, want the history warning when nothing else is wrong", app2.statusText())
	}
	if _, err := os.Stat(filepath.Join(dir2, store.DHCPHistoryFile)); err != nil {
		t.Errorf("the damaged file disappeared: %v", err)
	}
}

// TestMainViewHistoryChipFits checks the IPv4 panel keeps its full title next
// to 智能粘贴 and 高级选项 while 应用前检测 IP 冲突、恢复自动获取 and DHCP 历史 fit
// on the small-actions row without overlap or overflow.
func TestMainViewHistoryChipFits(t *testing.T) {
	app := newLayoutApp(t)
	for i := 0; i < 3; i++ {
		app.dhcpHistory.Record(model.DHCPHistoryEntry{Adapter: "以太网", IP: "10.0.0." + strconv.Itoa(i)}, true)
	}
	tt := ui.NewTester(app.MainView, 1020, 620)
	title := bounds(t, tt, "IPv4 与 DNS")
	paste := bounds(t, tt, "智能粘贴")
	advanced := bounds(t, tt, "高级选项")
	live := bounds(t, tt, "当前配置")
	rollback := bounds(t, tt, "回退上次配置")
	precheck := bounds(t, tt, "应用前检测 IP 冲突")
	hist := bounds(t, tt, "DHCP 历史 (3)")
	detect := bounds(t, tt, "检测冲突")
	if !nearly(title.Y+title.H/2, paste.Y+paste.H/2) || !nearly(title.Y+title.H/2, advanced.Y+advanced.H/2) {
		t.Errorf("title strip off-line: title %v paste %v advanced %v", title, paste, advanced)
	}
	if paste.X <= title.X || advanced.X <= paste.X {
		t.Errorf("title strip out of order: title %v paste %v advanced %v", title, paste, advanced)
	}
	if title.X+title.W > paste.X || paste.X+paste.W > advanced.X {
		t.Errorf("title strip overlaps: title %v paste %v advanced %v", title, paste, advanced)
	}
	if !nearly(live.Y+live.H/2, rollback.Y+rollback.H/2) || rollback.X <= live.X {
		t.Errorf("live header off-line: live %v rollback %v", live, rollback)
	}
	if rollback.X+rollback.W > 16+405 {
		t.Errorf("rollback chip exceeds left column: rollback %v", rollback)
	}
	restore := bounds(t, tt, "恢复自动获取")
	if !nearly(hist.Y+hist.H/2, precheck.Y+precheck.H/2) || !nearly(hist.Y+hist.H/2, restore.Y+restore.H/2) {
		t.Errorf("DHCP 历史 is not on the small-actions row: precheck %v restore %v hist %v", precheck, restore, hist)
	}
	if restore.X <= precheck.X || hist.X <= restore.X {
		t.Errorf("small-actions row out of order: precheck %v restore %v hist %v", precheck, restore, hist)
	}
	if precheck.X+precheck.W > restore.X || restore.X+restore.W > hist.X {
		t.Errorf("small-actions row overlaps: precheck %v restore %v hist %v", precheck, restore, hist)
	}
	panelRight := float32(16 + 405 + 12 + 571)
	for _, r := range []ui.Rect{advanced, hist, detect} {
		if r.X+r.W > panelRight {
			t.Errorf("control exceeds panel right edge %v: %v", panelRight, r)
		}
	}
	if detect.Y >= precheck.Y {
		t.Errorf("检测冲突 is not on the IP row above the small-actions row: detect %v precheck %v", detect, precheck)
	}
}

// TestRouteViewMultiTargetSelection checks the multi-network selection: two
// candidates ticked give one delete and two adds, a custom CIDR is added with
// its host bits cleared, and 移除 / 清空已选 drop networks.
func TestRouteViewMultiTargetSelection(t *testing.T) {
	app := newTestApp(t)
	eth := netcfg.Adapter{Name: "以太网", Index: 12, Up: true, IfType: 6, Category: netcfg.CategoryEthernet,
		IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}, Gateways: []string{"192.168.1.1"}}
	eth.VirtualOrVPN = eth.IsVirtualOrVPN()
	useAdapters(app, []netcfg.Adapter{eth})
	app.Route.Gateway = "192.168.1.1"
	cands := routeCandidates("192.168.1.10")
	var ten, twelve routing.Candidate
	for _, c := range cands {
		switch c.Net {
		case "10.0.0.0":
			ten = c
		case "172.16.0.0":
			twelve = c
		}
	}
	if ten.Net == "" || twelve.Net == "" {
		t.Fatalf("candidates lack 10.0.0.0/8 or 172.16.0.0/12: %+v", cands)
	}
	app.toggleRouteCandidate(ten)
	app.toggleRouteCandidate(twelve)
	if len(app.Route.Targets) != 2 || !app.hasRouteTarget("10.0.0.0", "255.0.0.0") || !app.hasRouteTarget("172.16.0.0", "255.240.0.0") {
		t.Fatalf("targets = %+v", app.Route.Targets)
	}
	want := []string{
		"route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1",
		"route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12",
		"route add 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12",
	}
	if strings.Join(app.Route.Preview, "\n") != strings.Join(want, "\n") || app.Route.Err != "" {
		t.Errorf("preview = %v, err %v", app.Route.Preview, app.Route.Err)
	}
	// Ticking the first again drops it; the preview follows.
	app.toggleRouteCandidate(ten)
	if len(app.Route.Targets) != 1 || app.Route.Preview[1] != want[2] {
		t.Errorf("after unticking: targets %+v, preview %v", app.Route.Targets, app.Route.Preview)
	}
	app.toggleRouteCandidate(ten)
	// A custom CIDR with host bits: 192.168.50.1/24 is added as 192.168.50.0/24
	// and the field is cleared for the next one.
	app.Route.Net = "192.168.50.1/24"
	app.Route.Mask = "255.255.255.0"
	app.addCustomRouteTarget()
	if len(app.Route.Targets) != 3 || app.Route.Targets[2].Net != "192.168.50.0" || app.Route.Targets[2].Mask != "255.255.255.0" || app.Route.Net != "" {
		t.Errorf("custom CIDR: targets %+v, field %q", app.Route.Targets, app.Route.Net)
	}
	if !strings.HasPrefix(app.statusText(), "✓ 已添加网段 192.168.50.0/24") {
		t.Errorf("status = %q", app.statusText())
	}
	if len(app.Route.Preview) != 4 {
		t.Errorf("preview = %v", app.Route.Preview)
	}
	// The same network again is not added twice.
	app.Route.Net = "192.168.50.77"
	app.addCustomRouteTarget()
	if len(app.Route.Targets) != 3 || app.Route.Net != "" || !strings.HasPrefix(app.statusText(), "⚠ 网段 192.168.50.0/24 已在已选列表中") {
		t.Errorf("duplicate: targets %+v, field %q, status %q", app.Route.Targets, app.Route.Net, app.statusText())
	}
	// An invalid network is refused and keeps the field.
	app.Route.Net = "300.1.1.1"
	app.addCustomRouteTarget()
	if app.Route.Net != "300.1.1.1" || !strings.HasPrefix(app.statusText(), "✗ ") {
		t.Errorf("invalid network: field %q, status %q", app.Route.Net, app.statusText())
	}
	app.Route.Net = ""
	// 移除 the middle one; 清空已选 empties the plan.
	app.removeRouteTarget(1)
	if len(app.Route.Targets) != 2 || app.Route.Targets[1].Net != "192.168.50.0" {
		t.Errorf("after 移除: %+v", app.Route.Targets)
	}
	app.removeRouteTarget(9)
	if len(app.Route.Targets) != 2 {
		t.Error("an index out of range removed something")
	}
	app.clearRouteTargets()
	if len(app.Route.Targets) != 0 || len(app.Route.Preview) != 0 || app.Route.Err != "请至少选择或添加一个目标网段" {
		t.Errorf("after 清空已选: targets %+v, preview %v, err %q", app.Route.Targets, app.Route.Preview, app.Route.Err)
	}
	// Selecting a candidate fills an empty gateway from the network.
	app.Route.Gateway = ""
	app.toggleRouteCandidate(ten)
	if app.Route.Gateway != "192.168.1.1" && app.Route.Gateway != "10.0.0.1" {
		t.Errorf("gateway = %q", app.Route.Gateway)
	}
}

// TestRouteViewMultiTargetRenders checks the screen shows the two selected
// networks, the direct badge for the adapter's own one, and every command.
func TestRouteViewMultiTargetRenders(t *testing.T) {
	app := newTestApp(t)
	eth := netcfg.Adapter{Name: "以太网", Index: 12, Up: true, IfType: 6, Category: netcfg.CategoryEthernet,
		IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}, Gateways: []string{"192.168.1.1"}}
	eth.VirtualOrVPN = eth.IsVirtualOrVPN()
	useAdapters(app, []netcfg.Adapter{eth})
	app.Route.Gateway = "192.168.1.1"
	app.Route.Targets = []routing.Target{
		{Net: "10.0.0.0", Mask: "255.0.0.0"},
		{Net: "172.16.0.0", Mask: "255.240.0.0"},
		{Net: "192.168.1.0", Mask: "255.255.255.0"},
	}
	app.computeRoute()
	tt := ui.NewTester(app.RouteView, 900, 760)
	assertHoverHelp(t, tt, "分流设置说明", "勾选需要走内网的网段", "支持同时多选", "自动跳过当前网卡直连的网段")
	assertHoverHelp(t, tt, "重启后保留说明", "重启后保留这些静态路由（route add … -p）")
	for _, want := range []string{"已选 3 个网段", "清空已选",
		"10.0.0.0/8 (255.0.0.0)", "172.16.0.0/12 (255.240.0.0)", "192.168.0.0/16 (255.255.0.0)", "192.168.1.0/24 (255.255.255.0)",
		"添加网段：", "+ 添加", "下一跳网关：", "#1", "#2", "#3", "10.0.0.0/8", "172.16.0.0/12", "192.168.1.0/24",
		"直连，跳过添加", "移除", "保留默认路由", "重启后保留", "可能改变上网出口",
		"> route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1",
		"> route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12",
		"> route add 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12",
		"复制命令"} {
		if !tt.HasText(want) {
			t.Errorf("route view is missing %q", want)
		}
	}
	// Only one 直连 badge, for the adapter's own network.
	count := 0
	for _, s := range tt.Texts() {
		if s == "直连，跳过添加" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("直连 badges = %d, want 1", count)
	}
	// Ticking 10.0.0.0/8 on screen drops it; the preview loses its add.
	if err := tt.Click("10.0.0.0/8 (255.0.0.0)"); err != nil {
		t.Fatal(err)
	}
	if len(app.Route.Targets) != 2 || app.hasRouteTarget("10.0.0.0", "255.0.0.0") || len(app.Route.Preview) != 2 {
		t.Errorf("after unticking on screen: targets %+v, preview %v", app.Route.Targets, app.Route.Preview)
	}
	// 清空已选 on screen empties the plan and the screen says so.
	if err := tt.Click("清空已选"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(app.Route.Targets) != 0 || !tt.HasText("请至少选择或添加一个目标网段") || !tt.HasText("已选 0 个网段") || tt.HasText("将执行的路由命令") {
		t.Errorf("after 清空已选: targets %+v, texts %v", app.Route.Targets, tt.Texts())
	}
}

// TestSeedRouteTargetsDefaults checks the first open of the screen: the first
// candidate is selected, the custom field stays empty, the mask and gateway
// are set, the preview is ready, and the default route is kept (B1). Later
// opens keep the selection and the user's choice for the default route.
func TestSeedRouteTargetsDefaults(t *testing.T) {
	app := newTestApp(t)
	eth := netcfg.Adapter{Name: "以太网", Index: 12, Up: true, IfType: 6, Category: netcfg.CategoryEthernet,
		IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}, Gateways: []string{"192.168.1.1"}}
	eth.VirtualOrVPN = eth.IsVirtualOrVPN()
	useAdapters(app, []netcfg.Adapter{eth})
	app.seedRouteTargets()
	// Candidates(ip) offers the adapter's own /16 first.
	if len(app.Route.Targets) != 1 || app.Route.Targets[0].Net != "192.168.0.0" || app.Route.Targets[0].Mask != "255.255.0.0" {
		t.Errorf("first open selected %+v", app.Route.Targets)
	}
	if app.Route.Net != "" || app.Route.Mask != "255.255.255.0" || app.Route.MaskChoice != maskLabel("255.255.255.0") {
		t.Errorf("custom field = %q, mask = %q, choice = %q", app.Route.Net, app.Route.Mask, app.Route.MaskChoice)
	}
	// The default route is kept by default: 192.168.0.0/16 is not the
	// adapter's own /24, so the preview is that one add and no delete.
	if !app.Route.KeepDefault {
		t.Error("the first open should keep the default route")
	}
	if app.Route.Gateway != "192.168.1.1" || app.Route.Err != "" || len(app.Route.Preview) != 1 ||
		!strings.HasPrefix(app.Route.Preview[0], "route add ") || !strings.Contains(app.Route.Preview[0], "192.168.0.0 mask 255.255.0.0") {
		t.Errorf("gateway %q, err %q, preview %v", app.Route.Gateway, app.Route.Err, app.Route.Preview)
	}
	// A second open keeps what was selected and the box ticked: two adds,
	// still no delete.
	app.Route.Targets = append(app.Route.Targets, routing.Target{Net: "10.0.0.0", Mask: "255.0.0.0"})
	app.seedRouteTargets()
	if len(app.Route.Targets) != 2 || !app.Route.KeepDefault || len(app.Route.Preview) != 2 ||
		!strings.HasPrefix(app.Route.Preview[0], "route add 192.168.0.0 ") || !strings.HasPrefix(app.Route.Preview[1], "route add 10.0.0.0 ") {
		t.Errorf("second open: targets %+v, keep %v, preview %v", app.Route.Targets, app.Route.KeepDefault, app.Route.Preview)
	}
	// Unticking the box is the user's choice and survives reopening: the
	// delete is back, in front of the adds.
	app.Route.KeepDefault = false
	app.seedRouteTargets()
	if app.Route.KeepDefault || len(app.Route.Preview) != 3 ||
		!strings.HasPrefix(app.Route.Preview[0], "route delete 0.0.0.0") || len(app.Route.Targets) != 2 {
		t.Errorf("after unticking and reopening: keep %v, targets %+v, preview %v", app.Route.KeepDefault, app.Route.Targets, app.Route.Preview)
	}
	// Without an adapter there is nothing to plan.
	app2 := newTestApp(t)
	app2.allAdapters, app2.adapters, app2.adapter = nil, nil, ""
	app2.Route.Gateway = ""
	app2.seedRouteTargets()
	if app2.Route.Err != "没有可用的网卡" || app2.Route.Preview != nil {
		t.Errorf("no adapter: err %q, preview %v", app2.Route.Err, app2.Route.Preview)
	}
}

// TestBuildRoutePlanRecomputesDirect checks that the plan's Direct flags
// follow the adapter's current address, and that the log note counts them.
func TestBuildRoutePlanRecomputesDirect(t *testing.T) {
	app := newTestApp(t)
	eth := netcfg.Adapter{Name: "以太网", Index: 12, Up: true, IfType: 6, Category: netcfg.CategoryEthernet,
		IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}, Gateways: []string{"192.168.1.1"}}
	eth.VirtualOrVPN = eth.IsVirtualOrVPN()
	useAdapters(app, []netcfg.Adapter{eth})
	app.Route.Gateway = "192.168.1.1"
	app.Route.Targets = []routing.Target{{Net: "192.168.1.0", Mask: "255.255.255.0"}, {Net: "10.0.0.0", Mask: "255.0.0.0"}}
	plan, targets := app.buildRoutePlan(eth)
	if plan.Adapter != "以太网" || plan.IfIndex != 12 || !targets[0].Direct || targets[1].Direct || !plan.Targets[0].Direct {
		t.Errorf("plan = %+v, targets %+v", plan, targets)
	}
	// The adapter moved to another network: 192.168.1.0/24 is no longer direct.
	eth.IPv4 = []string{"10.20.30.40"}
	eth.Masks = []string{"255.255.255.0"}
	plan, targets = app.buildRoutePlan(eth)
	if targets[0].Direct || targets[1].Direct {
		t.Errorf("stale direct flags: %+v", targets)
	}
	// The stored targets are not modified by the plan.
	if app.Route.Targets[0].Direct {
		t.Error("buildRoutePlan wrote the Direct flag back into the selection")
	}
	// The log note.
	if got := routeApplyNote(nil); got != "" {
		t.Errorf("note for no targets = %q", got)
	}
	if got := routeApplyNote([]routing.Target{{Net: "10.0.0.0", Mask: "255.0.0.0"}}); got != "" {
		t.Errorf("note for one routed target = %q", got)
	}
	if got := routeApplyNote([]routing.Target{{Net: "10.0.0.0", Mask: "255.0.0.0", Direct: true}}); got != "目标网段为网卡直连，未添加路由" {
		t.Errorf("note for one direct target = %q", got)
	}
	if got := routeApplyNote(targets); got != "共 2 个网段" {
		t.Errorf("note for two routed targets = %q", got)
	}
	if got := routeApplyNote([]routing.Target{{Direct: true}, {Net: "10.0.0.0", Mask: "255.0.0.0"}, {Direct: true}}); got != "共 3 个网段，其中 2 个为网卡直连未添加" {
		t.Errorf("note for mixed targets = %q", got)
	}
	if got := routeApplyNote([]routing.Target{{Direct: true}, {Direct: true}}); got != "共 2 个网段，均为网卡直连，未添加路由" {
		t.Errorf("note for all direct = %q", got)
	}
}

// TestRouteViewLegacySingleNetworkWithTargets checks the plan prefers the
// selected targets over the single network field, and falls back to the
// field only when nothing is selected.
func TestRouteViewLegacySingleNetworkWithTargets(t *testing.T) {
	app := newTestApp(t)
	eth := netcfg.Adapter{Name: "以太网", Index: 12, Up: true, IfType: 6, Category: netcfg.CategoryEthernet,
		IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}, Gateways: []string{"192.168.1.1"}}
	eth.VirtualOrVPN = eth.IsVirtualOrVPN()
	useAdapters(app, []netcfg.Adapter{eth})
	app.Route.Gateway = "192.168.1.1"
	app.Route.Net = "10.9.9.0" // typed but not added
	app.Route.Mask = "255.255.255.0"
	app.Route.Targets = []routing.Target{{Net: "10.0.0.0", Mask: "255.0.0.0"}}
	app.computeRoute()
	if len(app.Route.Preview) != 2 || !strings.Contains(app.Route.Preview[1], "10.0.0.0 mask 255.0.0.0") {
		t.Errorf("targets should win over the typed field: %v", app.Route.Preview)
	}
	tt := ui.NewTester(app.RouteView, 900, 760)
	if tt.HasText("按手动填写的单网段") {
		t.Error("the single-network hint shows although targets are selected")
	}
	app.Route.Targets = nil
	app.computeRoute()
	if len(app.Route.Preview) != 2 || !strings.Contains(app.Route.Preview[1], "10.9.9.0 mask 255.255.255.0") {
		t.Errorf("fallback to the typed field: %v", app.Route.Preview)
	}
}
