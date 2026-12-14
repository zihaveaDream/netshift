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
// standard 1020 DIP width: the left column carries adapter truth, presets,
// draft diff and system settings; the right column carries the IPv4/DNS form
// with one label column and even row rhythm; buttons of a row share a line;
// the status bar is last.
func TestMainLayoutOnTheGrid(t *testing.T) {
	app := newLayoutApp(t)
	tt := ui.NewTester(app.MainView, 1020, 620)
	if app.work.Layout != layoutStandard {
		t.Fatalf("1020 DIP layout = %s, want standard", workspaceLayoutName(app.work.Layout))
	}

	hardware := bounds(t, tt, "选择硬件")
	real := bounds(t, tt, "真实配置")
	presets := bounds(t, tt, "常用方案")
	draft := bounds(t, tt, "草稿差异")
	system := bounds(t, tt, "系统设置")
	if !nearly(hardware.X, real.X) || !nearly(real.X, presets.X) || !nearly(presets.X, draft.X) || !nearly(draft.X, system.X) {
		t.Errorf("left column section titles do not share x: %v %v %v %v %v", hardware.X, real.X, presets.X, draft.X, system.X)
	}
	if !(hardware.Y < real.Y && real.Y < presets.Y && presets.Y < draft.Y && draft.Y < system.Y) {
		t.Errorf("left sections are not stacked in priority order: %v %v %v %v %v", hardware.Y, real.Y, presets.Y, draft.Y, system.Y)
	}

	// A row of hardware buttons: same y, same height, left to right.
	row := []string{"启用网卡", "禁用网卡", "打开网络连接"}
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

	// The IPv4 panel sits right of the left column, and its rows keep one
	// rhythm: the same label width and an even step between rows.
	ip := bounds(t, tt, "IP 地址:")
	mask := bounds(t, tt, "子网掩码:")
	gateway := bounds(t, tt, "默认网关:")
	dns1 := bounds(t, tt, "首选 DNS:")
	dns2 := bounds(t, tt, "备用 DNS:")
	if ip.X <= real.X {
		t.Errorf("the IPv4 panel is not right of the left column: %v vs %v", ip.X, real.X)
	}
	for _, r := range []ui.Rect{mask, gateway, dns1, dns2} {
		if !nearly(r.X, ip.X) || !nearly(r.W, ip.W) {
			t.Errorf("IPv4 labels do not share the label column: %+v vs %+v", r, ip)
		}
	}
	step1 := mask.Y - ip.Y
	step2 := gateway.Y - mask.Y
	if !nearly(step1, step2) {
		t.Errorf("IPv4 rows do not step evenly: %v then %v", step1, step2)
	}
	if step1 < 24 || step1 > 40 {
		t.Errorf("IPv4 row step %v is off the grid", step1)
	}
	for _, label := range []string{"DNS 保持不变", "应用配置", "恢复自动获取", "工具箱"} {
		r := bounds(t, tt, label)
		if r.Y+r.H > 620 {
			t.Errorf("%q is not in view at 1020x620: %+v", label, r)
		}
	}

	// The status bar is the last line of the window.
	version := bounds(t, tt, "vtest")
	if version.Y <= dns2.Y {
		t.Errorf("the status bar is not below the content: %v vs %v", version.Y, dns2.Y)
	}
}

// TestMainLayoutBreakpoints checks the G1 responsive breakpoints: full dual
// column at 1100+, standard dual column 944..1099, compact dual column
// 780..943 and one scrolling column below 780. At every width the right form
// stays beside the left column (or below it in single mode) without running
// past the window edge.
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
		left := bounds(t, tt, "选择硬件")
		right := bounds(t, tt, "IPv4 与 DNS")
		if tc.layout == layoutSingle {
			if right.Y >= left.Y {
				t.Errorf("w%d: single column should put the form first: form %v, hardware %v", tc.width, right, left)
			}
			if app.work.SingleScroll.MaxY <= 0 {
				t.Errorf("w%d: single column is not scrollable (MaxY=%v)", tc.width, app.work.SingleScroll.MaxY)
			}
			continue
		}
		if right.X <= left.X {
			t.Errorf("w%d: form is not right of the left column: %v vs %v", tc.width, right, left)
		}
		if right.X+app.work.RightScroll.MaxX > float32(tc.width) {
			t.Errorf("w%d: form runs past the window edge", tc.width)
		}
		// The right form controls stay inside the window at 620 height.
		if r := bounds(t, tt, "应用配置"); r.X+r.W > float32(tc.width) {
			t.Errorf("w%d: 应用配置 ends at %v, past %d", tc.width, r.X+r.W, tc.width)
		}
		// The left column must be scrollable when its content is taller
		// than the viewport (true at every compact/standard height).
		if app.work.LeftScroll.MaxY <= 0 {
			t.Errorf("w%d: left column has no scrollable overflow (MaxY=%v)", tc.width, app.work.LeftScroll.MaxY)
		}
	}
}

// TestMainViewSmallScreenScrollReachesFoldedSections checks that a small
// window's scroll really reaches the lower left panels: scrolling the left
// column brings the folded system settings into view and expanding them
// reveals the MAC controls.
func TestMainViewSmallScreenScrollReachesFoldedSections(t *testing.T) {
	app := newLayoutApp(t)
	tt := ui.NewTester(app.MainView, 780, 560)
	before := bounds(t, tt, "系统设置")
	tt.Scroll(200, 300, 0, 600)
	tt.Frame()
	after := bounds(t, tt, "系统设置")
	if after.Y >= before.Y {
		t.Errorf("scroll did not move the left column: before %v, after %v", before, after)
	}
	if app.work.LeftScroll.Y <= 0 {
		t.Errorf("left scroll offset stayed 0: %+v", app.work.LeftScroll)
	}
	if err := tt.Click("计算机与 MAC 系统设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !app.work.SystemOpen {
		t.Error("clicking the disclosure did not expand system settings")
	}
	for _, want := range []string{"计算机信息", "网卡 MAC 地址管理"} {
		if !tt.HasText(want) {
			t.Errorf("expanded system settings missing %q", want)
		}
	}
}

// TestWindowBackgroundIsTheSheet checks the palette reached the frame: the
// window is the light grey of the design, not the theme's default white.
func TestWindowBackgroundIsTheSheet(t *testing.T) {
	app := newTestApp(t)
	tt := ui.NewTester(app.MainView, 900, 560)
	img := tt.Image()
	if img == nil {
		t.Skip("no frame was rendered")
	}
	want := color.RGBA{R: 0xe8, G: 0xed, B: 0xf3, A: 0xff}
	got := img.RGBAAt(1, 1)
	if got != want {
		t.Errorf("window background = %v, want %v", got, want)
	}
	// A panel's face is white: sample inside the first panel, right of its
	// border and under its title strip.
	panelFace := img.RGBAAt(60, 120)
	if panelFace == want {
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
		row := []string{"保留上限:", "无限制", "50", "200", "500", "保存上限"}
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
		search := bounds(t, tt, "筛选记录:")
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
		stamp := bounds(t, tt, "2026-12-02 10:20:01")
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

// TestRouteViewLayoutOnTheGrid checks the split-routing screen's geometry: the
// candidate networks in two columns, the selected rows stacked, the commands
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

		// The candidate grid fills row by row: the adapter's own /16 and /24
		// share the first line, then its /8 and 172.16.0.0/12, then 10.0.0.0/8
		// alone at the bottom left, under the first.
		own16 := bounds(t, tt, "192.168.0.0/16 (255.255.0.0)")
		own24 := bounds(t, tt, "192.168.1.0/24 (255.255.255.0)")
		twelve := bounds(t, tt, "172.16.0.0/12 (255.240.0.0)")
		ten := bounds(t, tt, "10.0.0.0/8 (255.0.0.0)")
		if !nearly(centerY(own16), centerY(own24)) || own24.X <= own16.X {
			t.Errorf("w%d: the first two candidates are not side by side: %v %v", width, own16, own24)
		}
		if !(centerY(twelve) > centerY(own24)) || !nearly(twelve.X, own24.X) {
			t.Errorf("w%d: 172.16.0.0/12 is not under the right column: %v vs %v", width, twelve, own24)
		}
		if !(centerY(ten) > centerY(twelve)) || !nearly(ten.X, own16.X) {
			t.Errorf("w%d: 10.0.0.0/8 is not under the left column: %v vs %v", width, ten, own16)
		}
		// The add row: label, field, mask select, button, in order on one line.
		aprev := bounds(t, tt, "添加网段:")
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
		net1 := bounds(t, tt, "10.0.0.0/8")
		net2 := bounds(t, tt, "172.16.0.0/12")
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
