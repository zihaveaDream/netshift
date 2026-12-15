package ui

import (
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/routing"
)

// bounds returns where a text sits in the frame.
func bounds(t *testing.T, tt *ui.Tester, label string) ui.Rect {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("%q is not in the frame; texts: %v", label, tt.Texts())
	}
	return r
}

func nearly(a, b float32) bool {
	d := a - b
	if d < 0 {
		d = -d
	}
	return d < 0.5
}

// newLayoutApp builds a deterministic main window app whose form matches its
// scripted adapter, so layout tests do not depend on the machine they run on.
func newLayoutApp(t *testing.T) *App {
	t.Helper()
	app := headlessApp(t)
	app.version = "test"
	app.adoptAdapter(app.currentAdapter())
	return app
}

// TestMainLayoutOnTheGrid checks the geometry the design depends on at the
// standard 1020 DIP width: the left column stacks the adapter cover, current
// configuration and common profiles; the right column carries the IPv4/DNS
// editor with one label column and even row rhythm; action rows share a line;
// the status bar is last.
func TestMainLayoutOnTheGrid(t *testing.T) {
	app := newLayoutApp(t)
	tt := ui.NewTester(app.MainView, 1020, 620)
	if app.work.Layout != layoutStandard {
		t.Fatalf("1020 DIP layout = %s, want standard", workspaceLayoutName(app.work.Layout))
	}

	// 左栏从上到下：网卡封面、当前配置、常用方案；都在 405 DIP 左栏内。
	adapterName := bounds(t, tt, "以太网")
	live := bounds(t, tt, "当前配置")
	common := bounds(t, tt, "常用方案")
	if !(adapterName.Y < live.Y && live.Y < common.Y) {
		t.Errorf("left sections are not stacked in order: adapter %v, live %v, common %v", adapterName, live, common)
	}
	leftRight := float32(16 + 405)
	for _, r := range []ui.Rect{adapterName, live, common} {
		if r.X < 16 || r.X+r.W > leftRight {
			t.Errorf("left column item is outside the 405 DIP column: %+v", r)
		}
	}

	// 网卡主卡的操作按钮同一行从左到右。
	row := []string{"刷新", "网卡开关", "网卡总览", "计算机与网卡"}
	first := bounds(t, tt, row[0])
	prev := first
	for _, label := range row[1:] {
		r := bounds(t, tt, label)
		if !nearly(r.Y, first.Y) || !nearly(r.H, first.H) {
			t.Errorf("%q is off the button row: %+v vs %+v", label, r, first)
		}
		if r.X <= prev.X {
			t.Errorf("%q is not right of the previous button (x %v after %v)", label, r.X, prev.X)
		}
		prev = r
	}

	// 当前配置的 2×2 实值摘要：两行两列，标签与对应列对齐。
	liveMask := bounds(t, tt, "子网掩码")
	liveGateway := bounds(t, tt, "默认网关")
	liveDNS1 := bounds(t, tt, "首选 DNS")
	liveDNS2 := bounds(t, tt, "备用 DNS")
	if !nearly(centerY(liveMask), centerY(liveGateway)) || liveGateway.X <= liveMask.X {
		t.Errorf("live config first row is not two columns: %+v %+v", liveMask, liveGateway)
	}
	if !nearly(centerY(liveDNS1), centerY(liveDNS2)) || liveDNS2.X <= liveDNS1.X {
		t.Errorf("live config second row is not two columns: %+v %+v", liveDNS1, liveDNS2)
	}
	if liveDNS1.Y <= liveMask.Y || !nearly(liveDNS1.X, liveMask.X) || !nearly(liveDNS2.X, liveGateway.X) {
		t.Errorf("live config rows do not stack on the same columns: %+v %+v %+v %+v", liveMask, liveGateway, liveDNS1, liveDNS2)
	}

	// 编辑卡在左栏右侧，标题与顶部工具在第一屏内。
	title := bounds(t, tt, "IPv4 与 DNS")
	if title.X <= common.X {
		t.Errorf("the editor is not right of the left column: %v vs %v", title.X, common.X)
	}
	for _, label := range []string{"智能粘贴", "高级选项"} {
		r := bounds(t, tt, label)
		if r.X < title.X-18 || r.X+r.W > 1020 || r.Y+r.H > 620 {
			t.Errorf("%q is not in the editor header at 1020x620: %+v", label, r)
		}
	}

	// 编辑卡的字段共用标签列，IP/掩码/网关与两条 DNS 均匀逐行向下。
	ip := bounds(t, tt, "IP 地址：")
	mask := bounds(t, tt, "子网掩码：")
	gateway := bounds(t, tt, "默认网关：")
	dns1 := bounds(t, tt, "首选 DNS：")
	dns2 := bounds(t, tt, "备用 DNS：")
	if ip.X <= common.X {
		t.Errorf("the IPv4 panel is not right of the left column: %v vs %v", ip.X, common.X)
	}
	for _, r := range []ui.Rect{mask, gateway, dns1, dns2} {
		if !nearly(r.X, ip.X) || !nearly(r.W, ip.W) {
			t.Errorf("IPv4 labels do not share the label column: %+v vs %+v", r, ip)
		}
	}
	step1 := mask.Y - ip.Y
	step2 := gateway.Y - mask.Y
	step3 := dns2.Y - dns1.Y
	if !nearly(step1, step2) || !nearly(step1, step3) {
		t.Errorf("IPv4/DNS rows do not step evenly: ip %v, gateway %v, dns %v", step1, step2, step3)
	}
	if step1 < 24 || step1 > 40 {
		t.Errorf("IPv4 row step %v is off the grid", step1)
	}
	// 清空网关图标与网关行同行并位于输入框右侧。
	clearGateway := bounds(t, tt, "清空网关")
	if !nearly(centerY(clearGateway), centerY(gateway)) || clearGateway.X <= gateway.X {
		t.Errorf("清空网关 is not on the gateway row: %+v vs %+v", clearGateway, gateway)
	}

	// 首屏边界：底部操作栏、左栏方案入口、导航与状态栏都在 1020×620 内。
	for _, label := range []string{"检测冲突", "应用前检测 IP 冲突", "恢复自动获取", "DHCP 历史", "重置", "存为方案", "预览变更", "全部方案", "工具箱"} {
		r := bounds(t, tt, label)
		if r.X < 0 || r.Y < 0 || r.X+r.W > 1020 || r.Y+r.H > 620 {
			t.Errorf("%q is not in view at 1020x620: %+v", label, r)
		}
	}

	// 状态栏在最下方，低于左右栏的内容。
	version := bounds(t, tt, "vtest")
	preview := bounds(t, tt, "预览变更")
	if version.Y <= dns2.Y || version.Y <= preview.Y {
		t.Errorf("the status bar is not below the content: %v vs dns2 %v, preview %v", version.Y, dns2.Y, preview.Y)
	}
}

// TestMainLayoutBreakpoints checks the responsive breakpoints: full dual
// column at 1100+, standard dual column 944..1099, compact dual column
// 780..943 and one scrolling column below 780. In dual mode the editor stays
// beside the left column without horizontal overflow; in single mode the
// adapter card, editor and common profiles stack in one scrollable column.
func TestMainLayoutBreakpoints(t *testing.T) {
	cases := []struct {
		width  int
		layout workspaceLayout
	}{
		{780, layoutCompact}, {900, layoutCompact}, {944, layoutStandard},
		{1020, layoutStandard}, {1100, layoutFull}, {760, layoutSingle},
	}
	for _, tc := range cases {
		app := newLayoutApp(t)
		tt := ui.NewTester(app.MainView, tc.width, 620)
		if app.work.Layout != tc.layout {
			t.Errorf("w%d: layout = %s, want %s", tc.width, workspaceLayoutName(app.work.Layout), workspaceLayoutName(tc.layout))
		}
		if tc.layout == layoutSingle {
			adapter := bounds(t, tt, "当前配置")
			right := bounds(t, tt, "IPv4 与 DNS")
			common := bounds(t, tt, "常用方案")
			if !(adapter.Y < right.Y && right.Y < common.Y) {
				t.Errorf("w%d: single column should stack adapter, editor, profiles: adapter %v, form %v, common %v", tc.width, adapter, right, common)
			}
			if app.work.SingleScroll.MaxY <= 0 {
				t.Errorf("w%d: single column is not scrollable (MaxY=%v)", tc.width, app.work.SingleScroll.MaxY)
			}
			for _, label := range []string{"刷新", "智能粘贴", "存为方案", "预览变更", "常用方案"} {
				r := bounds(t, tt, label)
				if r.X < 0 || r.X+r.W > float32(tc.width)+0.5 {
					t.Errorf("w%d: %q overflows horizontally: %+v", tc.width, label, r)
				}
			}
			continue
		}
		left := bounds(t, tt, "常用方案")
		right := bounds(t, tt, "IPv4 与 DNS")
		if right.X <= left.X {
			t.Errorf("w%d: editor is not right of the left column: %v vs %v", tc.width, right, left)
		}
		if app.work.RightScroll.MaxX > 0.5 || app.work.LeftScroll.MaxX > 0.5 {
			t.Errorf("w%d: column overflows horizontally: left %+v, right %+v", tc.width, app.work.LeftScroll, app.work.RightScroll)
		}
		// 首屏主操作与表单标签都在窗口内。
		for _, label := range []string{"刷新", "计算机与网卡", "智能粘贴", "高级选项", "IP 地址：", "存为方案", "预览变更"} {
			r := bounds(t, tt, label)
			if r.X < -0.5 || r.Y < -0.5 || r.X+r.W > float32(tc.width)+0.5 || r.Y+r.H > 620.5 {
				t.Errorf("w%d: %q is outside the 620 DIP first screen: %+v", tc.width, label, r)
			}
		}
		// 较矮窗口下左右栏都会产生真实纵向滚动。
		ui.NewTester(app.MainView, tc.width, 420)
		if app.work.LeftScroll.MaxY <= 0 {
			t.Errorf("w%d: left column has no scrollable overflow at 420 height (MaxY=%v)", tc.width, app.work.LeftScroll.MaxY)
		}
		if app.work.RightScroll.MaxY <= 0 {
			t.Errorf("w%d: right column has no scrollable overflow at 420 height (MaxY=%v)", tc.width, app.work.RightScroll.MaxY)
		}
	}
}

// TestMainViewSmallScreenScrollReachesFoldedSections checks that a short
// window's scroll really reaches the last rows of both columns, and that the
// computer/NIC settings open in their independent dialog instead of folding
// inside the left column.
func TestMainViewSmallScreenScrollReachesFoldedSections(t *testing.T) {
	app := newLayoutApp(t)
	tt := ui.NewTester(app.MainView, 780, 420)
	if app.work.LeftScroll.MaxY <= 0 || app.work.RightScroll.MaxY <= 0 {
		t.Fatalf("short window did not overflow: left %+v, right %+v", app.work.LeftScroll, app.work.RightScroll)
	}
	// 左栏滚到底后，常用方案卡的最后一行提示完整出现在状态栏之上。
	commonBefore := bounds(t, tt, "常用方案")
	emptyHint := tr("main.presets.empty")
	hintBefore := bounds(t, tt, emptyHint)
	tt.Scroll(200, 300, 0, 600)
	tt.Frame()
	if app.work.LeftScroll.Y <= 0 {
		t.Errorf("left scroll offset stayed 0: %+v", app.work.LeftScroll)
	}
	commonAfter := bounds(t, tt, "常用方案")
	hintAfter := bounds(t, tt, emptyHint)
	if commonAfter.Y >= commonBefore.Y || hintAfter.Y >= hintBefore.Y {
		t.Errorf("scroll did not move the left column: common %v->%v, hint %v->%v", commonBefore, commonAfter, hintBefore, hintAfter)
	}
	version := bounds(t, tt, "vtest")
	if hintAfter.Y < 0 || hintAfter.Y+hintAfter.H > version.Y {
		t.Errorf("last left line is not visible after scrolling: hint %+v, status %v", hintAfter, version)
	}
	// 回到顶部后，网卡主卡的“计算机与网卡”打开独立弹窗。
	tt.Scroll(200, 300, 0, -600)
	tt.Frame()
	if app.work.LeftScroll.Y > 0.5 {
		t.Errorf("left column did not scroll back to top: %+v", app.work.LeftScroll)
	}
	// 右栏滚到底后，底部操作栏的“预览变更”完整可见。
	tt.Scroll(600, 300, 0, 600)
	tt.Frame()
	if app.work.RightScroll.Y <= 0 {
		t.Errorf("right scroll offset stayed 0: %+v", app.work.RightScroll)
	}
	preview := bounds(t, tt, "预览变更")
	if preview.Y < 0 || preview.Y+preview.H > version.Y {
		t.Errorf("last right action is not visible after scrolling: %+v, status %v", preview, version)
	}
	if err := tt.Click("计算机与网卡"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !app.work.SystemOpen {
		t.Error("clicking 计算机与网卡 did not open the independent dialog")
	}
	for _, want := range []string{"计算机名", "工作组", "MAC 地址", "还原原始 MAC", "预览变更"} {
		if !tt.HasText(want) {
			t.Errorf("independent computer/NIC dialog missing %q", want)
		}
	}
}

// 问号两侧都应保留卡片底色；点击问号不得触发旁边的「配置历史与恢复」。
func TestToolboxHelpInsideTile(t *testing.T) {
	resetAppearanceForTest(t)
	for _, width := range []int{1020, 680} {
		app := newNetworkTabsApp(t)
		app.openToolbox()
		tt := ui.NewTester(app.MainView, width, 1000)
		title := tr("toolbox.snapshots.title")
		help := bounds(t, tt, title+"说明")
		open := bounds(t, tt, title)
		if open.X+open.W > help.X || !nearly(centerY(open), centerY(help)) {
			t.Errorf("宽度 %d：入口与问号错位或重叠：%v %v", width, open, help)
		}
		frame := tt.Image()
		if frame == nil {
			t.Fatal("未生成工具箱画面")
		}
		want := color.RGBA{R: colSurfaceSubtle.R, G: colSurfaceSubtle.G, B: colSurfaceSubtle.B, A: 255}
		for _, x := range []float32{help.X - 2, help.X + help.W + 2} {
			if got := frame.RGBAAt(int(x), int(centerY(help))); got != want {
				t.Errorf("宽度 %d：问号边缘 x=%.1f 的底色 %v，期望卡片底色 %v", width, x, got, want)
			}
		}
		if err := tt.Click(title + "说明"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if app.work.page != pageToolbox || len(app.wins) != 0 {
			t.Fatal("点击问号误开工具")
		}
	}
}

// TestWindowBackgroundIsTheSheet checks the palette reached the frame: the
// navigation bar is the white surface, the sheet outside the cards is the
// grey background, and the editor card face is white.
func TestWindowBackgroundIsTheSheet(t *testing.T) {
	app := newLayoutApp(t)
	tt := ui.NewTester(app.MainView, 900, 560)
	img := tt.Image()
	if img == nil {
		t.Skip("no frame was rendered")
	}
	nav := color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
	sheet := color.RGBA{R: 0xf2, G: 0xf5, B: 0xfa, A: 0xff}
	if got := img.RGBAAt(0, 0); got != nav {
		t.Errorf("navigation background = %v, want white %v", got, nav)
	}
	if got := img.RGBAAt(2, 300); got != sheet {
		t.Errorf("window sheet outside the cards = %v, want %v", got, sheet)
	}
	// A card's face is white: sample just left of the editor title inside
	// its padding.
	title := bounds(t, tt, "IPv4 与 DNS")
	panelFace := img.RGBAAt(int(title.X)-6, int(title.Y+title.H/2))
	if panelFace != nav {
		t.Errorf("panel face = %v, want the white card surface %v", panelFace, nav)
	}
	if panelFace == sheet {
		t.Errorf("panel face is the window background, the panel border and fill are missing")
	}
}

// 已核对的路由命令绘制在浅色卡片上，检查文字区域确实存在清晰的笔画。
func TestCheckedRouteCommandContrast(t *testing.T) {
	app, _ := routeTestApp(t)
	app.refreshRoutePreview()
	if len(app.Route.Preview) == 0 || app.Route.PlanStamp == "" {
		t.Fatal("未生成已核对的路由预览")
	}
	tt := ui.NewTester(app.RouteView, 900, 900)
	r := bounds(t, tt, "> "+app.Route.Preview[0])
	img := tt.Image()
	if img == nil {
		t.Fatal("未生成路由预览画面")
	}
	dark := 0
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			p := img.RGBAAt(x, y)
			if p.A == 255 && int(p.R)+int(p.G)+int(p.B) < 3*120 {
				dark++
			}
		}
	}
	if dark < 30 {
		t.Fatalf("路由命令与卡片对比不足：文字边界 %+v 内只有 %d 个深色像素", r, dark)
	}
}

// TestAdvancedLayoutOnTheGrid checks the editable lists line their header and
// rows up on the same columns.
func TestAdvancedLayoutOnTheGrid(t *testing.T) {
	app := newTestApp(t)
	app.Adv.Tab = 0
	app.Adv.IPs = []AddressRow{
		{Value: "192.168.1.10", Mask: "255.255.255.0"},
		{Value: "10.0.0.5", Mask: "255.0.0.0"},
	}
	tt := ui.NewTester(app.AdvancedView, 700, 560)
	tab := bounds(t, tt, "IP 地址")
	h1 := bounds(t, tt, "地址")
	h2 := bounds(t, tt, "掩码")
	if !nearly(h1.Y, h2.Y) {
		t.Errorf("table headers are not on one line: %v %v", h1.Y, h2.Y)
	}
	if h2.X <= h1.X {
		t.Errorf("the second header is not right of the first: %v %v", h1.X, h2.X)
	}
	if h1.Y <= tab.Y {
		t.Errorf("the header is not below the tabs: %v vs %v", h1.Y, tab.Y)
	}
	// The rows are below the header, and the add row under them.
	firstRow := bounds(t, tt, "删除")
	if firstRow.Y <= h1.Y {
		t.Errorf("the first row is not below the header: %v vs %v", firstRow.Y, h1.Y)
	}
	add := bounds(t, tt, "添加")
	if !nearly(add.X+add.W, firstRow.X+firstRow.W) {
		t.Errorf("添加和删除按钮的右边缘不齐：%+v %+v", add, firstRow)
	}
	if add.Y <= firstRow.Y {
		t.Errorf("the add button is not below the rows: %v vs %v", add.Y, firstRow.Y)
	}
}

// centerY is the vertical middle of a rect, for comparing lines of elements
// of different heights.
func centerY(r ui.Rect) float32 { return r.Y + r.H/2 }

// TestDHCPHistoryLayoutOnTheGrid checks the history window's geometry at its
// default and minimum widths: the limit row on one line in order, the header
// cells and the first row's cells on the same columns, the row's buttons on
// one line, the footer buttons in order, and nothing running past the right
// edge of the window.
func TestDHCPHistoryLayoutOnTheGrid(t *testing.T) {
	at := time.Date(2026, 12, 2, 10, 20, 1, 0, time.Local)
	for _, width := range []int{920, 800} {
		app := newTestApp(t)
		app.dhcpHistory.Entries = []model.DHCPHistoryEntry{
			{At: at, Adapter: "以太网", AdapterType: "以太网", IP: "192.168.1.33", Mask: "255.255.255.0", Gateway: "192.168.1.1",
				DNS: []string{"223.5.5.5", "114.114.114.114"}, Source: "恢复DHCP"},
			{At: at, Adapter: "WLAN", AdapterType: "Wi-Fi", IP: "10.20.30.40", Mask: "255.255.252.0", Source: "自动检测"},
		}
		tt := ui.NewTester(app.DHCPHistoryView, width, 620)
		limit := float32(width)

		// The limit row: label, field, box, chips, button, left to right on one line.
		row := []string{"保留上限：", "无限制", "50", "200", "500", "保存上限"}
		prev := bounds(t, tt, row[0])
		for _, label := range row[1:] {
			r := bounds(t, tt, label)
			if !nearly(centerY(r), centerY(prev)) {
				t.Errorf("w%d: %q is off the limit row: %v vs %v", width, label, r, prev)
			}
			if r.X <= prev.X {
				t.Errorf("w%d: %q is not right of the previous control: %v after %v", width, label, r.X, prev.X)
			}
			prev = r
		}
		// The filter row: search field then the adapter select, on one line.
		search := bounds(t, tt, "筛选记录：")
		selectAll := bounds(t, tt, "全部网卡")
		if !nearly(centerY(search), centerY(selectAll)) || selectAll.X <= search.X {
			t.Errorf("w%d: the filter row is not on one line: %v %v", width, search, selectAll)
		}
		// Header cells on one line; the first row's cells under their headers.
		headers := []string{"时间", "网卡", "IPv4 / 掩码", "默认网关", "DNS"}
		hprev := bounds(t, tt, headers[0])
		for _, h := range headers[1:] {
			r := bounds(t, tt, h)
			if !nearly(centerY(r), centerY(hprev)) || r.X <= hprev.X {
				t.Errorf("w%d: header %q is off the header row: %v vs %v", width, h, r, hprev)
			}
			hprev = r
		}
		stamp := bounds(t, tt, "2026-12-02")
		clock := bounds(t, tt, "10:20:01")
		if !nearly(stamp.X, clock.X) || clock.Y <= stamp.Y {
			t.Errorf("w%d: 日期与时间应上下对齐：%v %v", width, stamp, clock)
		}
		ip := bounds(t, tt, "192.168.1.33")
		gw := bounds(t, tt, "192.168.1.1")
		source := bounds(t, tt, "恢复DHCP")
		for _, pair := range [][2]ui.Rect{{stamp, bounds(t, tt, "时间")}, {bounds(t, tt, "以太网"), bounds(t, tt, "网卡")},
			{ip, bounds(t, tt, "IPv4 / 掩码")}, {gw, bounds(t, tt, "默认网关")}} {
			cell, head := pair[0], pair[1]
			if !nearly(cell.X, head.X) {
				t.Errorf("w%d: a row cell does not sit under its header: %v vs %v", width, cell, head)
			}
			if cell.Y <= head.Y {
				t.Errorf("w%d: a row cell is not below its header: %v vs %v", width, cell, head)
			}
		}
		// The two-line cells start within a pixel of each other (their line
		// heights differ by font size), and the one-line gateway is centred
		// against them: between the top of the timestamp and the bottom of the
		// source line under it.
		if d := ip.Y - stamp.Y; d > 2 || d < -2 {
			t.Errorf("w%d: the IP cell does not start with the timestamp cell: %v vs %v", width, ip, stamp)
		}
		if c := centerY(gw); c < stamp.Y || c > source.Y+source.H {
			t.Errorf("w%d: the gateway %v is not centred against the two-line cells %v..%v", width, gw, stamp, source)
		}
		// The second row is below the first.
		second := bounds(t, tt, "10.20.30.40")
		if second.Y <= ip.Y+ip.H {
			t.Errorf("w%d: the second row is not below the first: %v vs %v", width, second, ip)
		}
		// The row's buttons on one line, in order, and inside the window.
		bprev := bounds(t, tt, "填入静态")
		for _, label := range []string{"复制", "删除"} {
			r := bounds(t, tt, label)
			if !nearly(centerY(r), centerY(bprev)) || r.X <= bprev.X {
				t.Errorf("w%d: %q is off the button group: %v vs %v", width, label, r, bprev)
			}
			bprev = r
		}
		if bprev.X+bprev.W > limit-windowPad {
			t.Errorf("w%d: the row's last button ends at %v, past the window's inner edge %v", width, bprev.X+bprev.W, limit-windowPad)
		}
		// The footer: three buttons on the left in order, 关闭 at the right, on one line.
		fprev := bounds(t, tt, "立即采集当前")
		for _, label := range []string{"复制全部", "清空历史", "关闭"} {
			r := bounds(t, tt, label)
			if !nearly(centerY(r), centerY(fprev)) || r.X <= fprev.X {
				t.Errorf("w%d: footer %q is off the footer row: %v vs %v", width, label, r, fprev)
			}
			fprev = r
		}
		if fprev.X+fprev.W > limit {
			t.Errorf("w%d: 关闭 ends at %v, past the window edge %v", width, fprev.X+fprev.W, limit)
		}
		// The status bar is the last line.
		if version := bounds(t, tt, "vtest"); version.Y <= fprev.Y {
			t.Errorf("w%d: the status bar is not below the footer: %v vs %v", width, version.Y, fprev.Y)
		}
	}
}

func TestRouteSelectionScrollAndOptions(t *testing.T) {
	resetLocaleForTest(t)
	resetAppearanceForTest(t)
	app, _ := routeTestApp(t)
	app.Route.KeepDefault = true
	app.Route.Targets = append(app.Route.Targets,
		routing.Target{Net: "192.168.1.0", Mask: "255.255.255.0"},
		routing.Target{Net: "192.168.3.0", Mask: "255.255.255.0"},
		routing.Target{Net: "192.168.4.0", Mask: "255.255.255.0"})
	app.computeRoute()
	tt := ui.NewTester(app.RouteView, 800, 840)
	list := bounds(t, tt, "已选网段列表")
	gateway := bounds(t, tt, "分流网关")
	if list.H > 3*(rowH+4)+1 || gateway.Y <= list.Y+list.H || tt.HasText("可能改变上网出口") {
		t.Fatalf("已选清单与网关布局异常：%v %v", list, gateway)
	}
	tt.Scroll(list.X+40, centerY(list), 0, 300)
	tt.Frame()
	last := bounds(t, tt, "#5")
	if last.Y < list.Y || last.Y+last.H > list.Y+list.H+1 || !nearly(bounds(t, tt, "分流网关").Y, gateway.Y) {
		t.Fatalf("清单未独立滚动：%v %v", list, last)
	}
	if err := tt.Click("保留默认路由"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Route.KeepDefault || !tt.HasText("可能改变上网出口") {
		t.Fatal("取消保留默认路由后未提示出口变化")
	}
}

func TestEnvironmentRouteFieldsFit(t *testing.T) {
	resetLocaleForTest(t)
	resetAppearanceForTest(t)
	app, _ := newEnvTestApp(t)
	app.envStartNew()
	fillSampleEnvDraft(app, "布局检查")
	d := app.Env.Draft
	d.RoutesAction, d.RoutesAdapter = "应用", envGUIDEth
	d.RoutesTargets = "10.0.0.0/8\n172.16.0.0/12"
	applyAppearanceTokens(model.AppearanceSettings{FontScale: model.AppearanceFontScaleLarge}, false, false)
	tt := ui.NewTester(app.EnvironmentsView, 820, 1500)
	for _, label := range []string{"静态地址：IP 地址", "静态地址：子网掩码", "静态地址：默认网关", "出口网卡 GUID", "分流网关", "删除该网关默认路由", "路由目标网段", "代理地址：", "例外列表："} {
		r := bounds(t, tt, label)
		if r.W <= 0 || r.X < windowPad || r.X+r.W > 820-windowPad {
			t.Errorf("%s 超出编辑区域：%+v", label, r)
		}
	}
	if r := bounds(t, tt, "路由目标网段"); r.H < 2*rowH {
		t.Errorf("路由目标无法显示多行：%+v", r)
	}
}

// TestRouteViewLayoutOnTheGrid checks the split-routing screen's geometry: the
// responsive candidate grid, the selected rows stacked, the commands
// in order, and nothing past the right edge at the minimum width.
func TestRouteViewLayoutOnTheGrid(t *testing.T) {
	for _, width := range []int{900, 720} {
		app := newTestApp(t)
		eth := netcfg.Adapter{Name: "以太网", Index: 12, Up: true, IfType: 6, Category: netcfg.CategoryEthernet,
			IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}, Gateways: []string{"192.168.1.1"}}
		eth.VirtualOrVPN = eth.IsVirtualOrVPN()
		useAdapters(app, []netcfg.Adapter{eth})
		app.Route.Gateway = "192.168.1.1"
		app.Route.Targets = []routing.Target{{Net: "10.0.0.0", Mask: "255.0.0.0"}, {Net: "172.16.0.0", Mask: "255.240.0.0"}}
		app.computeRoute()
		tt := ui.NewTester(app.RouteView, width, 760)

		// 窄窗两列、宽窗三列。始终按原候选顺序填充，列线与间距保持一致。
		own16 := bounds(t, tt, "192.168.0.0/16 (255.255.0.0)")
		own24 := bounds(t, tt, "192.168.1.0/24 (255.255.255.0)")
		own8 := bounds(t, tt, "192.0.0.0/8 (255.0.0.0)")
		twelve := bounds(t, tt, "172.16.0.0/12 (255.240.0.0)")
		ten := bounds(t, tt, "10.0.0.0/8 (255.0.0.0)")
		cols := 2
		if width == 900 {
			cols = 3
		}
		for i, r := range []ui.Rect{own16, own24, own8, twelve, ten} {
			x := own16.X + float32(i%cols)*(own16.W+2*unit)
			y := own16.Y + float32(i/cols)*(own16.H+2*unit)
			if !nearly(r.X, x) || !nearly(r.Y, y) || !nearly(r.W, own16.W) || r.X+r.W > float32(width)-windowPad {
				t.Errorf("w%d: 候选 %d 应位于 %.1f, %.1f，实际 %+v", width, i, x, y, r)
			}
		}
		// The add row: label, field, mask select, button, in order on one line.
		aprev := bounds(t, tt, "添加网段：")
		for _, label := range []string{"/24（约 254 台主机）", "+ 添加"} {
			r := bounds(t, tt, label)
			if !nearly(centerY(r), centerY(aprev)) || r.X <= aprev.X {
				t.Errorf("w%d: %q is off the add row: %v vs %v", width, label, r, aprev)
			}
			aprev = r
		}
		// The selected rows: #1 above #2, their networks on the same column.
		one := bounds(t, tt, "#1")
		two := bounds(t, tt, "#2")
		net1 := bounds(t, tt, "已选网段 10.0.0.0/8")
		net2 := bounds(t, tt, "已选网段 172.16.0.0/12")
		if two.Y <= one.Y || !nearly(net1.X, net2.X) || !nearly(centerY(net1), centerY(one)) {
			t.Errorf("w%d: the selected rows are not stacked on one column: %v %v %v %v", width, one, two, net1, net2)
		}
		// The commands in order, one under the other.
		cmds := []string{"> route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1",
			"> route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12",
			"> route add 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12"}
		cprev := bounds(t, tt, cmds[0])
		for _, cmd := range cmds[1:] {
			r := bounds(t, tt, cmd)
			if r.Y <= cprev.Y || !nearly(r.X, cprev.X) {
				t.Errorf("w%d: the commands are not stacked: %v vs %v", width, r, cprev)
			}
			cprev = r
		}
		// The footer: 刷新预览, then 执行 and 关闭 at the right, on one line.
		refresh := bounds(t, tt, "刷新预览")
		exec := bounds(t, tt, "执行")
		closeBtn := bounds(t, tt, "关闭")
		if !nearly(centerY(refresh), centerY(exec)) || !nearly(centerY(exec), centerY(closeBtn)) ||
			exec.X <= refresh.X || closeBtn.X <= exec.X {
			t.Errorf("w%d: the footer is not on one line in order: %v %v %v", width, refresh, exec, closeBtn)
		}
		if closeBtn.X+closeBtn.W > float32(width) {
			t.Errorf("w%d: 关闭 ends at %v, past the window edge %v", width, closeBtn.X+closeBtn.W, width)
		}
		if r := bounds(t, tt, "vtest"); r.Y <= closeBtn.Y {
			t.Errorf("w%d: the status bar is not below the footer", width)
		}
	}
}
