package ui

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/locale"
	"netshift/internal/model"
	"netshift/internal/netcfg"
)

// netPanelTester 把左栏的单个面板放进与面板同尺寸的无头窗口，便于核对文字不越界。
func netPanelTester(w, h float32, panel func(c *ui.Context, width, height float32)) *ui.Tester {
	return ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Background(colBackground).Children(func() {
			panel(c, w, h)
		})
	}, int(w), int(h))
}

// netAssertInside 断言这些文字都在给定的面板范围内。
func netAssertInside(t *testing.T, tt *ui.Tester, w, h float32, texts []string) {
	t.Helper()
	for _, text := range texts {
		r, ok := tt.Find(text)
		if !ok {
			t.Errorf("%q is not in the panel; texts: %v", text, tt.Texts())
			continue
		}
		if r.X < -0.5 || r.Y < -0.5 || r.X+r.W > w+0.5 || r.Y+r.H > h+0.5 {
			t.Errorf("%q is outside the %vx%v panel: %+v", text, w, h, r)
		}
	}
}

// TestNetworkAdapterPanelShowsLiveValuesAndOpensTargets 核对网卡主卡显示的是真实读数，
// 并且每个入口只请求主控打开对应的选择器、弹窗或详情，不在本卡里自行展开。
func TestNetworkAdapterPanelShowsLiveValuesAndOpensTargets(t *testing.T) {
	setUILanguage(locale.Chinese)
	t.Cleanup(func() { setUILanguage(locale.Chinese) })
	app := headlessApp(t)
	tt := netPanelTester(405, 282, app.networkAdapterPanel)
	for _, want := range []string{
		"以太网", "192.168.1.10", "已连接", "静态 IP",
		"刷新", "网卡开关", "网卡总览", "计算机与网卡",
		"当前配置", "回退上次配置",
		"子网掩码", "255.255.255.0", "默认网关", "192.168.1.1",
		"首选 DNS", "223.5.5.5", "备用 DNS", "114.114.114.114",
	} {
		if !tt.HasText(want) {
			t.Errorf("adapter panel missing %q; texts: %v", want, tt.Texts())
		}
	}
	if err := tt.Click("以太网"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !app.work.AdaptersOpen {
		t.Error("clicking the adapter name did not request the adapter picker")
	}
	if err := tt.Click("网卡开关"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !app.work.SwitchOpen {
		t.Error("网卡开关 did not request the enable/disable options")
	}
	if err := tt.Click("计算机与网卡"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !app.work.SystemOpen {
		t.Error("计算机与网卡 did not request the system dialog")
	}
	if err := tt.Click("当前配置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !app.work.LiveOpen {
		t.Error("当前配置 did not request the live details")
	}
	// 没有快照时回退按钮禁用：点击不改变状态栏，也不会发起任何回退。
	before := app.statusText()
	if err := tt.Click("回退上次配置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := app.statusText(); got != before {
		t.Errorf("rollback without a snapshot ran: status %q -> %q", before, got)
	}
}

// TestNetworkAdapterPanelGuardsEmptyErrorAndBusy 核对无网卡、读取失败与忙碌三种状态：
// 空态和错误都有说明，忙碌时刷新与网卡开关不触发动作。
func TestNetworkAdapterPanelGuardsEmptyErrorAndBusy(t *testing.T) {
	setUILanguage(locale.Chinese)
	t.Cleanup(func() { setUILanguage(locale.Chinese) })
	app := newTestApp(t)
	useAdapters(app, nil)
	tt := netPanelTester(405, 282, app.networkAdapterPanel)
	for _, want := range []string{"未选择网卡", "未选择", "没有可用的网卡", "—"} {
		if !tt.HasText(want) {
			t.Errorf("empty adapter panel missing %q; texts: %v", want, tt.Texts())
		}
	}
	app.adaptersErr = "读取超时"
	tt.Frame()
	if !tt.HasText("读取网卡失败") || !tt.HasText("读取超时") {
		t.Errorf("error line missing; texts: %v", tt.Texts())
	}
	app.adaptersErr = ""
	app.Loading = true
	tt.Frame()
	before := app.statusText()
	if err := tt.Click("刷新"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := app.statusText(); got != before {
		t.Errorf("refresh ran while busy: status %q -> %q", before, got)
	}
	if err := tt.Click("网卡开关"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.work.SwitchOpen {
		t.Error("网卡开关 opened while busy")
	}
}

// TestNetworkCommonPanelShowsThreeRowsFillAndRecommendation 核对常用方案卡默认三行、
// 第 4 个方案不占位、当前推荐方案带推荐标记，并且「填入」只改草稿不写系统。
func TestNetworkCommonPanelShowsThreeRowsFillAndRecommendation(t *testing.T) {
	setUILanguage(locale.Chinese)
	t.Cleanup(func() { setUILanguage(locale.Chinese) })
	app := newTestApp(t)
	useAdapters(app, []netcfg.Adapter{appliedEth()})
	app.profiles = []model.Profile{
		{Name: "办公", Location: "北京", Adapter: "以太网", Usage: 9, IPv4: []string{"192.168.1.50"}, Masks: []string{"255.255.255.0"},
			Gateways: []model.Gateway{{Addr: "192.168.1.1"}}, DNS: []string{"223.5.5.5"}},
		{Name: "备用", Usage: 3, IPv4: []string{"10.8.8.10"}, Masks: []string{"255.255.255.0"}},
		{Name: "现场", Usage: 2, DHCP: true},
		{Name: "无关", Location: "广州", Usage: 1, IPv4: []string{"172.31.1.10"}, Masks: []string{"255.255.255.0"}},
	}
	app.Pre.RecSources.Environment = func() (recommendationEnvironment, error) {
		return recommendationEnvironment{
			GUID: "{ETH-1}", IPv4: []string{"192.168.1.20"}, Masks: []string{"255.255.255.0"},
			Gateways: []string{"192.168.1.1"},
		}, nil
	}
	tt := netPanelTester(405, 220, app.networkCommonPanel)
	for _, want := range []string{"常用方案", "全部方案", "办公", "备用", "现场", "推荐", "填入", "应用", "自动获取 (DHCP)"} {
		if !tt.HasText(want) {
			t.Errorf("common panel missing %q; texts: %v", want, tt.Texts())
		}
	}
	if tt.HasText("无关") {
		t.Errorf("fourth profile was drawn in the three common rows: %v", tt.Texts())
	}
	res, err := app.computeRecommendations(time.Now())
	if err != nil || len(res.Candidates) == 0 || res.Candidates[0].ProfileName != "办公" {
		t.Fatalf("recommendation setup = %+v err=%v", res.Candidates, err)
	}
	if err := tt.Click("填入"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Form.IP != "192.168.1.50" {
		t.Errorf("fill did not load the first profile into the draft: %q", app.Form.IP)
	}
	if !strings.Contains(app.statusText(), "已填入方案「办公」") {
		t.Errorf("fill status = %q", app.statusText())
	}
}

// TestNetworkCommonPanelSearchToggleAndFilter 核对 Ctrl+F 的 SearchFocus 会展开搜索框、
// 查询词按 commonFilteredProfiles 过滤行，收起时清掉关键词，行不会因隐藏筛选凭空消失。
func TestNetworkCommonPanelSearchToggleAndFilter(t *testing.T) {
	setUILanguage(locale.Chinese)
	t.Cleanup(func() { setUILanguage(locale.Chinese) })
	app := newTestApp(t)
	useAdapters(app, []netcfg.Adapter{appliedEth()})
	app.profiles = []model.Profile{
		{Name: "办公", Usage: 9, IPv4: []string{"192.168.1.50"}, Masks: []string{"255.255.255.0"}},
		{Name: "备用", Usage: 3, IPv4: []string{"10.8.8.10"}, Masks: []string{"255.255.255.0"}},
		{Name: "现场", Usage: 2, DHCP: true},
	}
	tt := netPanelTester(405, 220, app.networkCommonPanel)
	app.work.SearchFocus = true
	app.work.PresetQuery = "现场"
	tt.Frame()
	if !app.work.SearchOpen || app.work.SearchFocus {
		t.Errorf("search focus was not consumed into an open search row: open=%v focus=%v", app.work.SearchOpen, app.work.SearchFocus)
	}
	if !tt.HasText("现场") || tt.HasText("办公") || tt.HasText("备用") {
		t.Errorf("filtered rows are wrong: %v", tt.Texts())
	}
	// 收起搜索会清空关键词，避免隐藏的筛选继续挡掉方案。
	app.work.SearchOpen = false
	app.work.PresetQuery = ""
	tt.Frame()
	if !tt.HasText("办公") || !tt.HasText("备用") || !tt.HasText("现场") {
		t.Errorf("rows did not come back after clearing the search: %v", tt.Texts())
	}
}

// TestNetworkCommonPanelEmptyBusyAndNoMatch 核对没有方案、没有匹配项与忙碌时的填入/应用保护。
func TestNetworkCommonPanelEmptyBusyAndNoMatch(t *testing.T) {
	setUILanguage(locale.Chinese)
	t.Cleanup(func() { setUILanguage(locale.Chinese) })
	app := newTestApp(t)
	useAdapters(app, []netcfg.Adapter{appliedEth()})
	tt := netPanelTester(405, 220, app.networkCommonPanel)
	if !tt.HasText("还没有保存的方案") {
		t.Errorf("empty hint missing; texts: %v", tt.Texts())
	}
	app.profiles = []model.Profile{{Name: "办公", IPv4: []string{"192.168.1.50"}, Masks: []string{"255.255.255.0"}}}
	app.work.PresetQuery = "没有这个方案"
	tt.Frame()
	if !tt.HasText("没有匹配当前关键词的方案") {
		t.Errorf("no-match hint missing; texts: %v", tt.Texts())
	}
	app.work.PresetQuery = ""
	app.Loading = true
	tt.Frame()
	app.Form.IP = ""
	before := app.statusText()
	if err := tt.Click("填入"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Form.IP != "" || app.statusText() != before {
		t.Errorf("fill ran while busy: ip=%q status=%q", app.Form.IP, app.statusText())
	}
}

// TestNetworkPanelsFitDefaultAndCompactInBothLanguages 用长网卡名、长方案名在中文与英文、
// 默认与紧凑尺寸下核对两个面板的文字都在卡片范围内，且三行方案和搜索展开态都不越界。
func TestNetworkPanelsFitDefaultAndCompactInBothLanguages(t *testing.T) {
	profiles := []model.Profile{
		{Name: "北京总部办公网超长方案名称测试", Location: "北京", Usage: 9, IPv4: []string{"192.168.1.50"}, Masks: []string{"255.255.255.0"}},
		{Name: "Shanghai Core Data Center Production Network", Location: "Shanghai", Usage: 5, IPv4: []string{"10.20.30.40"}, Masks: []string{"255.255.252.0"}},
		{Name: "临时自动获取", Usage: 3, DHCP: true},
		{Name: "第四行不显示", Usage: 1, IPv4: []string{"172.31.1.10"}, Masks: []string{"255.255.255.0"}},
	}
	for _, tc := range []struct {
		name string
		lang string
	}{{"zh", locale.Chinese}, {"en", locale.English}} {
		t.Run(tc.name, func(t *testing.T) {
			setUILanguage(tc.lang)
			t.Cleanup(func() { setUILanguage(locale.Chinese) })
			app := headlessApp(t)
			ad := app.currentAdapter()
			ad.Name = "VMware Network Adapter VMnet8 很长很长的网卡名称"
			ad.Description = "Wi-Fi 6 Wireless Adapter Long Description"
			useAdapters(app, []netcfg.Adapter{ad})
			app.profiles = profiles

			for _, sz := range []struct{ w, h float32 }{{405, 282}, {297, 265}} {
				tt := netPanelTester(sz.w, sz.h, app.networkAdapterPanel)
				netAssertInside(t, tt, sz.w, sz.h, []string{
					nsLabel("刷新", "Refresh"), nsLabel("网卡开关", "Switch"),
					nsLabel("网卡总览", "Overview"), nsLabel("计算机与网卡", "PC & NIC"),
					nsLabel("当前配置", "Live config"), nsLabel("回退上次配置", "Roll back"),
					nsLabel("子网掩码", "Subnet mask"), nsLabel("默认网关", "Default gateway"),
					nsLabel("首选 DNS", "Primary DNS"), nsLabel("备用 DNS", "Secondary DNS"),
					"192.168.1.10", "255.255.255.0", "192.168.1.1", "223.5.5.5", "114.114.114.114",
				})
			}

			// 搜索展开是三行方案最挤的状态：默认与紧凑尺寸都必须放得下。
			app.work.SearchOpen = true
			for _, sz := range []struct{ w, h float32 }{{405, 220}, {297, 206}} {
				tt := netPanelTester(sz.w, sz.h, app.networkCommonPanel)
				netAssertInside(t, tt, sz.w, sz.h, []string{
					tr("main.presets.title"), nsLabel("全部方案", "All"),
					nsLabel("填入", "Fill"), nsLabel("应用", "Apply"),
					"北京总部办公网超长方案名称测试", "Shanghai Core Data Center Production Network",
					"临时自动获取",
				})
			}
		})
	}
}

// TestNetworkAdapterActionsEvenQuartersAndCenter 核对动作栏四个按钮在 405、297、520
// 面板与中英文下都按卡片内宽四等分、首尾相接，且垂直中心对齐动作行。
func TestNetworkAdapterActionsEvenQuartersAndCenter(t *testing.T) {
	for _, tc := range []struct {
		name string
		lang string
	}{
		{"zh", locale.Chinese},
		{"en", locale.English},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setUILanguage(tc.lang)
			t.Cleanup(func() { setUILanguage(locale.Chinese) })
			app := headlessApp(t)
			labels := []string{
				nsLabel("刷新", "Refresh"), nsLabel("网卡开关", "Switch"),
				nsLabel("网卡总览", "Overview"), nsLabel("计算机与网卡", "PC & NIC"),
			}
			for _, sz := range []struct{ w, h float32 }{{405, 282}, {297, 265}, {520, 282}} {
				tt := netPanelTester(sz.w, sz.h, app.networkAdapterPanel)
				s := netAdapterSizes(sz.w, sz.h)
				innerW := sz.w - 2
				cellW := innerW / 4
				rowTop := 1 + s.coverH
				centerY := rowTop + (s.actionsH-1)/2
				var prev ui.Rect
				for i, label := range labels {
					r, ok := tt.Find(label)
					if !ok {
						t.Fatalf("%vx%v: action %q missing; texts: %v", sz.w, sz.h, label, tt.Texts())
					}
					wantX := 1 + float32(i)*cellW
					if math.Abs(float64(r.X-wantX)) > 0.5 {
						t.Errorf("%vx%v %q x = %.2f, want %.2f", sz.w, sz.h, label, r.X, wantX)
					}
					if math.Abs(float64(r.W-cellW)) > 0.5 {
						t.Errorf("%vx%v %q width = %.2f, want %.2f", sz.w, sz.h, label, r.W, cellW)
					}
					if i > 0 && math.Abs(float64(r.X-(prev.X+prev.W))) > 0.5 {
						t.Errorf("%vx%v %q leaves a gap after previous button: %.2f -> %.2f", sz.w, sz.h, label, prev.X+prev.W, r.X)
					}
					if math.Abs(float64(r.Y+r.H/2-centerY)) > 0.75 {
						t.Errorf("%vx%v %q center y = %.2f, want %.2f", sz.w, sz.h, label, r.Y+r.H/2, centerY)
					}
					if r.X < 0.5 || r.X+r.W > sz.w-0.5 || r.Y < rowTop-0.5 || r.Y+r.H > rowTop+s.actionsH+0.5 {
						t.Errorf("%vx%v %q outside action row: %+v", sz.w, sz.h, label, r)
					}
					if i > 0 && (math.Abs(float64(r.Y-prev.Y)) > 0.5 || math.Abs(float64(r.H-prev.H)) > 0.5) {
						t.Errorf("%vx%v %q vertical alignment differs: %+v vs %+v", sz.w, sz.h, label, r, prev)
					}
					prev = r
				}
				if math.Abs(float64(prev.X+prev.W-(sz.w-1))) > 0.5 {
					t.Errorf("%vx%v actions end at %.2f, want %.2f", sz.w, sz.h, prev.X+prev.W, sz.w-1)
				}
			}
		})
	}
}
