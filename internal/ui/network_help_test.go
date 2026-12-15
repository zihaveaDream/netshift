package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"netshift/internal/netcfg"
	"netshift/internal/routing"
)

// 等待的是测试器的虚拟时钟，不依赖桌面和真实鼠标。
func hoverHelp(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	r := bounds(t, tt, label)
	if r.W < 12 || r.H < 12 {
		t.Fatalf("%s 的命中区域不足：%v", label, r)
	}
	tt.Move(r.X+r.W/2, r.Y+r.H/2)
	tt.Advance(700 * time.Millisecond)
	tt.Frame()
}

func TestQuickFillFieldColumns(t *testing.T) {
	resetLocaleForTest(t)
	tt := ui.NewTester(newLayoutApp(t).QuickFillView, 720, 720)
	first := bounds(t, tt, "掩码显示名称")
	for _, label := range []string{"掩码值", "DNS 显示名称", "DNS 地址"} {
		r := bounds(t, tt, label)
		if r.X != first.X || r.W <= 0 || r.H != first.H {
			t.Errorf("%s 输入框未对齐：%+v vs %+v", label, r, first)
		}
	}
	mask, dns := bounds(t, tt, "掩码值"), bounds(t, tt, "DNS 地址")
	if mask.W != dns.W {
		t.Errorf("掩码和 DNS 操作列没有对齐：%+v vs %+v", mask, dns)
	}
}

func TestRouteTableMetricColumn(t *testing.T) {
	app := newLayoutApp(t)
	app.Route.Tab = 1
	app.Route.Entries = []routing.RouteEntry{{Dest: "0.0.0.0", Mask: "0.0.0.0", Gateway: "192.168.1.1", Interface: "192.168.1.10", Metric: "25"}}
	tt := ui.NewTester(app.RouteView, 800, 720)
	head := bounds(t, tt, "类型 / 跃点")
	actual := bounds(t, tt, "活动  25")
	if head.X != actual.X || actual.W == 0 {
		t.Errorf("路由表跃点值与列标题错位：%+v vs %+v", head, actual)
	}
}

func assertHoverHelp(t *testing.T, tt *ui.Tester, label string, lines ...string) {
	t.Helper()
	for _, s := range lines {
		if tt.HasText(s) {
			t.Fatalf("%q 默认常驻，应由 %s 显示", s, label)
		}
	}
	hoverHelp(t, tt, label)
	for _, s := range lines {
		if !tt.HasText(s) {
			t.Errorf("%s 没有显示 %q：%v", label, s, tt.Texts())
		}
	}
	tt.Move(1, 1)
	tt.Advance(time.Second)
	tt.Frame()
	for _, s := range lines {
		if tt.HasText(s) {
			t.Errorf("%s 悬浮提示未收起", label)
		}
	}
}

func TestHelpPointsAreSeparateAndKeepAddresses(t *testing.T) {
	resetLocaleForTest(t)
	tests := []struct {
		tip    string
		points []string
	}{
		{"先选网卡；再填 IP 地址。\n核对 10.0.0.1/24。", []string{"先选网卡；", "再填 IP 地址。", "核对 10.0.0.1/24。"}},
		{"Open settings.json. Check 192.0.2.1; keep host.example:8080.", []string{"Open settings.json.", "Check 192.0.2.1;", "keep host.example:8080."}},
	}
	for _, test := range tests {
		tt := ui.NewTester(func(c *ui.Context) {
			useTheme(c)
			ui.Column(c).Fill().Padding(40).Children(func() { nsHelp(c, "示例", test.tip) })
		}, 420, 290)
		hoverHelp(t, tt, "示例说明")
		var previous ui.Rect
		for i, p := range test.points {
			r := bounds(t, tt, p)
			if r.W <= 0 || r.X < 0 || r.X+r.W > 420 || r.Y+r.H > 290 || (i > 0 && (r.Y < previous.Y+previous.H+3 || !nearly(r.X, previous.X))) {
				t.Fatalf("说明要点没有分行、留白或对齐：%q %+v %+v", p, previous, r)
			}
			previous = r
		}
	}
}

func TestHelpKeyboardAndHover(t *testing.T) {
	resetLocaleForTest(t)
	const tip = "不修改当前草稿"
	tt := ui.NewTester(func(c *ui.Context) {
		useTheme(c)
		ui.Column(c).Fill().Padding(40).Children(func() {
			nsHelp(c, "示例", tip)
		})
	}, 360, 200)
	assertHoverHelp(t, tt, "示例说明", tip)
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if !tt.HasText(tip) {
		t.Fatalf("Tab 无法显示说明: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if tt.HasText(tip) {
		t.Fatal("Esc 没有关闭悬浮说明")
	}
}

func TestOverviewShowsMissingStateWithoutExplanatoryParagraphs(t *testing.T) {
	resetLocaleForTest(t)
	app := newLayoutApp(t)
	ad := ovAdapter("{WLAN-1}", "WLAN", "192.168.1.25", "255.255.255.0", "192.168.1.1", 21, true)
	useAdapters(app, []netcfg.Adapter{ad})
	app.overviewEnsureSettings()
	entries := []routing.RouteEntry{ovDefault("192.168.1.1", "192.168.1.25", "")}
	app.Overview.TableRead = true
	app.Overview.TableEntries = entries
	tt := ui.NewTester(app.OverviewView, 1020, 720)
	if !tt.HasText("信息缺失") || !tt.HasText("路由跃点") || tt.HasText("单击选中") {
		t.Fatal(tt.Texts())
	}
	assertHoverHelp(t, tt, "系统默认出口说明", "总跃点 = 路由跃点 + 接口跃点", "0.0.0.0/0")
	assertHoverHelp(t, tt, "WLAN详情说明", "单击选中网卡", "{WLAN-1}")
}

func TestToolboxQuestionDoesNotLaunchTool(t *testing.T) {
	resetLocaleForTest(t)
	a := newLayoutApp(t)
	a.openToolbox()
	tt := ui.NewTester(a.MainView, 1020, 620)
	label := tr("toolbox.snapshots.title") + "说明"
	assertHoverHelp(t, tt, label, tr("toolbox.snapshots.desc"))
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.work.page != pageToolbox || len(a.wins) != 0 {
		t.Fatal("帮助图标误开了工具")
	}
	if err := tt.Click(tr("toolbox.snapshots.title")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.work.page != pageSnapshots {
		t.Fatal("配置历史入口失效")
	}
	if strings.Count(strings.Join(tt.Texts(), ""), "记录按网卡 GUID 归档") != 0 {
		t.Fatal("配置历史的说明默认应收起")
	}
	assertHoverHelp(t, tt, "配置历史说明", "记录按网卡 GUID 归档")
}
