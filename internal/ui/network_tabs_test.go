package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
)

// newNetworkTabsApp 准备页签测试夹具：临时目录、一个已应用网卡、一份编辑中的
// 预设草稿和一份带筛选条件的配置历史；所有状态只留在内存与临时目录。
func newNetworkTabsApp(t *testing.T) *App {
	t.Helper()
	resetLocaleForTest(t)
	app := newLayoutApp(t)
	app.profiles = keyboardTestProfiles()
	app.loadIntoEditor(app.profiles[0])
	app.Pre.Name = "预设草稿保留"
	app.Pre.Location = "草稿地点"
	app.Pre.Edit.IP = "10.99.88.77"
	if len(app.Pre.IPs) > 0 {
		app.Pre.IPs[0].Value = "10.99.88.77"
	}

	base := time.Date(2026, 12, 20, 10, 0, 0, 0, time.Local)
	hist := model.NewAdapterHistory(model.AdapterIdentity{GUID: testGUID, Name: "以太网"})
	hist.Add(&model.Snapshot{
		ID: "tabs-match", Adapter: hist.Adapter, At: base,
		Scope: model.ScopeAddresses, Source: "筛选保留", Location: "北京",
		Before: model.ConfigState{IPv4: []string{"192.168.1.77"}, Masks: []string{"255.255.255.0"}},
		After:  &model.ConfigState{IPv4: []string{"192.168.1.88"}, Masks: []string{"255.255.255.0"}},
		Result: "已验证", DoneAt: base.Add(time.Second),
	})
	hist.Add(&model.Snapshot{
		ID: "tabs-other", Adapter: hist.Adapter, At: base.Add(-time.Minute),
		Scope: model.ScopeAddresses, Source: "不应显示", Location: "上海",
		Before: model.ConfigState{IPv4: []string{"10.9.9.9"}, Masks: []string{"255.255.255.0"}},
		After:  &model.ConfigState{IPv4: []string{"10.9.9.10"}, Masks: []string{"255.255.255.0"}},
		Result: "已验证", DoneAt: base.Add(-time.Minute + time.Second),
	})
	app.publishSnapshots([]*model.AdapterHistory{hist}, nil, base)
	app.Snap.Query = "筛选保留"
	app.Snap.Adapter = "以太网"
	app.Snap.Location = "北京"
	return app
}

// 四个页签共用一个关于入口，按钮要覆盖署名、间距和版本号。
func TestMainAboutLink(t *testing.T) {
	app := newNetworkTabsApp(t)
	app.version = "v0.2.0"
	tt := ui.NewTester(app.MainView, 1020, 620)
	for _, page := range []networkPage{pageNetwork, pagePresets, pageSnapshots, pageToolbox} {
		app.switchNetworkPage(page)
		tt.Frame()
		link := bounds(t, tt, "关于")
		author, version := bounds(t, tt, "Crafted By OAyy"), bounds(t, tt, "v0.2.0")
		if link.X > author.X || link.X+link.W < version.X+version.W || link.Y < 580 || link.H < 20 || link.Y+link.H > 620 {
			t.Fatalf("页签 %d 署名和版本号未共用右下角点击区域：%+v %+v %+v", page, link, author, version)
		}
		if tt.HasText("关于说明") {
			t.Fatal("工具箱仍有独立的关于卡片")
		}
	}
	assertHoverHelp(t, tt, "Crafted By OAyy", "关于 NetShift")
	assertHoverHelp(t, tt, "v0.2.0", "关于 NetShift")
}

func TestMainAboutLinkActivation(t *testing.T) {
	resetLocaleForTest(t)
	opened := 0
	tt := ui.NewTester(func(c *ui.Context) {
		useTheme(c)
		ui.Row(c).Fill().PaddingX(16).AlignItems(ui.Center).Children(func() {
			mainAboutLink(c, "0.2.0", func() { opened++ })
		})
	}, 320, 44)
	tt.Key(0, ui.KeyTab)
	tt.Key(0, ui.KeyEnter)
	if opened != 1 {
		t.Fatalf("键盘激活次数 %d", opened)
	}
	author, version := bounds(t, tt, "Crafted By OAyy"), bounds(t, tt, "v0.2.0")
	for i, x := range []float32{author.X + author.W/2, (author.X + author.W + version.X) / 2, version.X + version.W/2} {
		tt.Move(x, centerY(author))
		if tt.Cursor() != ui.CursorPointer {
			t.Errorf("署名区域 x=%.1f 没有显示手形光标", x)
		}
		tt.ClickAt(x, centerY(author))
		if opened != i+2 {
			t.Fatalf("署名区域 x=%.1f 应只触发一次关于操作，累计 %d 次", x, opened)
		}
	}
}

// 主界面按钮、工具卡和快捷键要和顶部导航落在同一页。
func TestWorkspaceInlineNavigationPaths(t *testing.T) {
	app := newNetworkTabsApp(t)
	tt := ui.NewTester(app.MainView, 1020, 620)
	click := func(label string, want networkPage) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if app.work.page != want || len(app.wins) != 0 {
			t.Fatalf("%q: page=%d, windows=%v", label, app.work.page, app.wins)
		}
	}
	click("全部方案", pagePresets)
	click(tr("presets.load_main"), pageNetwork)
	if app.Form.IP != "10.99.88.77" {
		t.Fatalf("主草稿没有收到预设：%+v", app.Form)
	}
	click("工具箱", pageToolbox)
	click(tr("toolbox.snapshots.title"), pageSnapshots)
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if app.work.page != pageToolbox {
		t.Fatal("从工具箱打开历史后，Esc 应返回工具箱")
	}
	click("配置历史", pageSnapshots)
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if app.work.page != pageNetwork {
		t.Fatal("从导航栏切换到历史后，Esc 应返回网络配置")
	}
	click("工具箱", pageToolbox)
	click("网络配置", pageNetwork)
	tt.Key(ui.Cmd, ui.KeyS)
	tt.Frame()
	if app.work.page != pagePresets || app.Pre.Edit.IP != "10.99.88.77" || len(app.wins) != 0 {
		t.Fatal("保存当前配置未切换到主窗方案编辑页")
	}
}

func TestWorkspaceHistoryDialogStaysOnActiveTab(t *testing.T) {
	app, id, f, _, _ := restorePreviewFixture(t)
	app.openSnapshotHistory()
	tt := ui.NewTester(app.MainView, 1020, 620)
	if err := tt.Click("恢复"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !app.restorePreviewOpen() || app.Snap.manualPreview.Record.ID != id || !tt.HasText("恢复历史配置") {
		t.Fatal(tt.Texts())
	}
	tt.Key(ui.Cmd, ui.KeyO)
	tt.Frame()
	if app.work.page != pageSnapshots || !app.restorePreviewOpen() {
		t.Fatal("快捷键绕过了恢复确认")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if app.restorePreviewOpen() || app.work.page != pageSnapshots || len(f.writes) != 0 {
		t.Fatal("取消预览应保留历史页面且不触发写入")
	}
}

func TestWorkspaceNarrowHistoryActionsInView(t *testing.T) {
	app := newNetworkTabsApp(t)
	app.openSnapshotHistory()
	tt := ui.NewTester(app.MainView, 680, 540)
	for _, label := range []string{"恢复", "对比", "另存预设", "锁定", "备注", "定时恢复"} {
		r := bounds(t, tt, label)
		if r.W <= 0 || r.H <= 0 || r.X < 0 || r.X+r.W > 680 || r.Y+r.H > 540 {
			t.Fatalf("%s 未在首屏完整展示：%+v", label, r)
		}
	}
	if err := tt.Click("备注"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Snap.NoteID != "tabs-match" {
		t.Fatal("窄屏历史操作未触发")
	}
}

func tabsAssertTop(t *testing.T, tt *ui.Tester, width float32) {
	t.Helper()
	for _, label := range []string{
		nsLabel("网络配置", "Network"),
		nsLabel("预设方案", "Profiles"),
		nsLabel("配置历史", "History"),
		nsLabel("防火墙", "Firewall"),
		nsLabel("工具箱", "Toolbox"),
	} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("顶部页签缺少 %q，当前文本：%v", label, tt.Texts())
		}
		if r.X < -0.5 || r.X+r.W > width+0.5 || r.Y < -0.5 {
			t.Errorf("顶部页签 %q 超出窗口横向范围：%+v", label, r)
		}
	}
	if !tt.HasText("NetShift") {
		t.Errorf("顶部缺少 NetShift 文字：%v", tt.Texts())
	}
}

func tabsAssertNoWindows(t *testing.T, app *App) {
	t.Helper()
	if len(app.wins) != 0 {
		t.Fatalf("页签切换不应打开原生窗口，当前窗口：%v", app.wins)
	}
}

func tabsAssertPage(t *testing.T, app *App, tt *ui.Tester, width float32, page networkPage, present, absent []string) {
	t.Helper()
	if app.work.page != page {
		t.Fatalf("当前页签 = %v，期望 %v", app.work.page, page)
	}
	tabsAssertTop(t, tt, width)
	tabsAssertNoWindows(t, app)
	for _, text := range present {
		if !tt.HasText(text) {
			t.Errorf("页面 %v 缺少独有内容 %q，当前文本：%v", page, text, tt.Texts())
		}
	}
	for _, text := range absent {
		if tt.HasText(text) {
			t.Errorf("页面 %v 不应出现 %q", page, text)
		}
	}
}

func tabsAssertStatePreserved(t *testing.T, app *App, wantForm Form) {
	t.Helper()
	if app.Form != wantForm {
		t.Errorf("页签切换丢失主草稿：%+v，期望 %+v", app.Form, wantForm)
	}
	if app.Pre.Name != "预设草稿保留" || app.Pre.Location != "草稿地点" || app.Pre.Edit.IP != "10.99.88.77" {
		t.Errorf("页签切换丢失预设草稿：name=%q location=%q ip=%q", app.Pre.Name, app.Pre.Location, app.Pre.Edit.IP)
	}
	if len(app.Pre.IPs) == 0 || app.Pre.IPs[0].Value != "10.99.88.77" {
		t.Errorf("页签切换丢失预设地址草稿：%+v", app.Pre.IPs)
	}
	if app.profileNamed("预设草稿保留") != nil {
		t.Error("页签切换不应把预设草稿写入方案库")
	}
	if app.Snap.Query != "筛选保留" || app.Snap.Adapter != "以太网" || app.Snap.Location != "北京" {
		t.Errorf("页签切换丢失配置历史筛选：query=%q adapter=%q location=%q", app.Snap.Query, app.Snap.Adapter, app.Snap.Location)
	}
}

// TestNetworkTabsSwitchWithinMainWindow 验证主窗口四个页签只在窗口内切换，
// 顶部文字常驻、各页独有内容和活动页正确，真实点按与 Ctrl+O、Ctrl+H 均不弹窗，
// 并且跨页保留主草稿、预设草稿与配置历史筛选。
func TestNetworkTabsSwitchWithinMainWindow(t *testing.T) {
	app := newNetworkTabsApp(t)
	tt := ui.NewTester(app.MainView, 1020, 620)
	const width float32 = 1020
	app.Form.IP = "10.88.77.66"
	tt.Frame()
	wantForm := app.Form

	if pageNetwork != 0 {
		t.Fatalf("pageNetwork 应为零值，当前 %d", pageNetwork)
	}

	networkPresent := []string{"当前配置", tr("main.ipv4.title"), "IP 地址分配"}
	networkAbsent := []string{tr("presets.list.title"), tr("presets.editor.title"), "筛选记录：", tr("toolbox.ping.title")}
	presetsPresent := []string{tr("presets.list.title"), tr("presets.editor.title")}
	presetsAbsent := []string{tr("main.ipv4.title"), "筛选记录：", tr("toolbox.ping.title")}
	snapshotsPresent := []string{tr("snapshot.history.title"), "筛选记录：", "变更前 → 变更后", "筛选保留", "192.168.1.77"}
	snapshotsAbsent := []string{tr("main.ipv4.title"), tr("presets.list.title"), tr("toolbox.ping.title"), "不应显示", "10.9.9.9"}
	toolboxPresent := []string{tr("toolbox.ping.title"), tr("toolbox.overview.title"), tr("toolbox.diag.title")}
	toolboxAbsent := []string{tr("main.ipv4.title"), tr("presets.list.title"), "筛选记录："}

	tabsAssertPage(t, app, tt, width, pageNetwork, networkPresent, networkAbsent)
	if tt.HasText("筛选保留") || tt.HasText("不应显示") {
		t.Error("网络配置页不应出现配置历史记录")
	}
	tabsAssertStatePreserved(t, app, wantForm)

	steps := []struct {
		tab     string
		page    networkPage
		present []string
		absent  []string
	}{
		{nsLabel("预设方案", "Profiles"), pagePresets, presetsPresent, presetsAbsent},
		{nsLabel("配置历史", "History"), pageSnapshots, snapshotsPresent, snapshotsAbsent},
		{nsLabel("工具箱", "Toolbox"), pageToolbox, toolboxPresent, toolboxAbsent},
		{nsLabel("网络配置", "Network"), pageNetwork, networkPresent, networkAbsent},
	}
	for _, step := range steps {
		if err := tt.Click(step.tab); err != nil {
			t.Fatalf("点按页签 %q：%v", step.tab, err)
		}
		tt.Frame()
		tabsAssertPage(t, app, tt, width, step.page, step.present, step.absent)
		tabsAssertStatePreserved(t, app, wantForm)
	}

	// 直接调用集成入口同样只切页签。
	app.openPresets()
	tt.Frame()
	tabsAssertPage(t, app, tt, width, pagePresets, presetsPresent, presetsAbsent)
	app.openSnapshotHistory()
	tt.Frame()
	tabsAssertPage(t, app, tt, width, pageSnapshots, snapshotsPresent, snapshotsAbsent)
	app.openToolbox()
	tt.Frame()
	tabsAssertPage(t, app, tt, width, pageToolbox, toolboxPresent, toolboxAbsent)
	app.showNetworkPage()
	tt.Frame()
	tabsAssertPage(t, app, tt, width, pageNetwork, networkPresent, networkAbsent)
	tabsAssertStatePreserved(t, app, wantForm)

	// Ctrl+O 与 Ctrl+H 走真实快捷键路径切页签，不打开原生窗口。
	tt.Key(ui.Cmd, ui.KeyO)
	tt.Frame()
	tabsAssertPage(t, app, tt, width, pagePresets, presetsPresent, presetsAbsent)
	if err := tt.Click(nsLabel("网络配置", "Network")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyH)
	tt.Frame()
	tabsAssertPage(t, app, tt, width, pageSnapshots, snapshotsPresent, snapshotsAbsent)
	tabsAssertStatePreserved(t, app, wantForm)
}

// TestNetworkTabsBlockMainShortcutsOffNetwork 验证非网络配置页签下，主窗的
// 写入、保存、撤销和选方案快捷键不会作用到隐藏的主草稿，也不会触发真实写入。
func TestNetworkTabsBlockMainShortcutsOffNetwork(t *testing.T) {
	resetLocaleForTest(t)
	cases := []struct {
		name string
		tab  string
		page networkPage
	}{
		{"presets", nsLabel("预设方案", "Profiles"), pagePresets},
		{"snapshots", nsLabel("配置历史", "History"), pageSnapshots},
		{"toolbox", nsLabel("工具箱", "Toolbox"), pageToolbox},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := newNetworkTabsApp(t)
			app.Conflict.Enabled = false
			f := &fakeSystem{}
			after := appliedEth()
			after.IPv4 = []string{"10.88.77.66"}
			f.installWrite(t, app, appliedEth(), after)
			saves := 0
			app.keys.hooks = &keyboardHooks{save: func() { saves++ }}

			tt := ui.NewTester(app.MainView, 1020, 620)
			app.Form.IP = "10.88.77.66"
			tt.Frame()
			wantForm := app.Form
			if err := tt.Click(tc.tab); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if app.work.page != tc.page {
				t.Fatalf("当前页签 = %v，期望 %v", app.work.page, tc.page)
			}

			tt.Key(ui.Cmd, ui.KeyEnter)
			tt.Frame()
			waitIdle(t, app)
			tt.Key(ui.Cmd, ui.KeyS)
			tt.Frame()
			tt.Key(ui.Cmd, ui.KeyZ)
			tt.Frame()
			tt.Key(ui.Cmd, ui.Key1)
			tt.Frame()

			if len(f.writes) != 0 {
				t.Errorf("非网络配置页签触发了写入：%+v", f.writes)
			}
			if saves != 0 {
				t.Errorf("非网络配置页签触发了保存快捷键：%d", saves)
			}
			if app.Apply.Pending != nil || app.mainModalOpen() {
				t.Error("非网络配置页签触发了应用计划或弹窗")
			}
			if app.Form != wantForm {
				t.Errorf("非网络配置页签下快捷键改动了主草稿：%+v，期望 %+v", app.Form, wantForm)
			}
			tabsAssertNoWindows(t, app)

			if err := tt.Click(nsLabel("网络配置", "Network")); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if app.work.page != pageNetwork {
				t.Fatalf("切回网络配置失败：%v", app.work.page)
			}
			if app.Form != wantForm {
				t.Errorf("跨页返回后主草稿丢失：%+v，期望 %+v", app.Form, wantForm)
			}
			if len(f.writes) != 0 {
				t.Errorf("切回网络配置时不应写入：%+v", f.writes)
			}
		})
	}
}

// tabsReachHorizontally 检查目标文字在窗口内横向可达：已完整可见，或在页面内
// 横向滚动后进入窗口宽度范围。
func tabsReachHorizontally(t *testing.T, tt *ui.Tester, width, height int, label string) {
	t.Helper()
	visible := func(r ui.Rect) bool {
		return r.X >= -0.5 && r.X+r.W <= float32(width)+0.5
	}
	r, found := tt.Find(label)
	if !found {
		t.Fatalf("%q 未渲染，当前文本：%v", label, tt.Texts())
	}
	if visible(r) {
		return
	}
	points := [][2]float32{
		{float32(width) / 2, 90},
		{float32(width) - 16, 120},
		{float32(width) / 2, 240},
		{float32(width) - 16, 280},
		{float32(width) / 2, 340},
		{float32(width) - 16, float32(height) - 110},
	}
	for _, p := range points {
		for _, dx := range []float32{4000, -4000} {
			tt.Scroll(p[0], p[1], dx, 0)
			tt.Frame()
			r, found = tt.Find(label)
			if found && visible(r) {
				return
			}
		}
	}
	t.Errorf("%q 在 %dx%d 下无法横向到达：%+v", label, width, height, r)
}

// TestNetworkTabsSmallWidthReachable 在 680x540 下检查四个页签仍可点按切换，
// 页面关键内容可横向到达，且切换不打开原生窗口。
func TestNetworkTabsSmallWidthReachable(t *testing.T) {
	resetLocaleForTest(t)
	const (
		width  = 680
		height = 540
	)
	cases := []struct {
		name   string
		tab    string
		page   networkPage
		labels []string
	}{
		{"network", nsLabel("网络配置", "Network"), pageNetwork, []string{tr("main.ipv4.title"), "预览变更"}},
		{"presets", nsLabel("预设方案", "Profiles"), pagePresets, []string{tr("presets.list.title"), tr("presets.editor.title")}},
		{"snapshots", nsLabel("配置历史", "History"), pageSnapshots, []string{"筛选记录：", "变更前 → 变更后", "另存预设"}},
		{"toolbox", nsLabel("工具箱", "Toolbox"), pageToolbox, []string{tr("toolbox.overview.title"), tr("toolbox.diag.title")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := newNetworkTabsApp(t)
			tt := ui.NewTester(app.MainView, width, height)
			if app.work.page != pageNetwork {
				t.Fatalf("初始页签 = %v，期望网络配置", app.work.page)
			}
			if tc.page != pageNetwork {
				if err := tt.Click(tc.tab); err != nil {
					t.Fatalf("680x540 点按页签 %q：%v", tc.tab, err)
				}
				tt.Frame()
			}
			if app.work.page != tc.page {
				t.Fatalf("当前页签 = %v，期望 %v", app.work.page, tc.page)
			}
			tabsAssertTop(t, tt, width)
			tabsAssertNoWindows(t, app)
			for _, label := range tc.labels {
				tabsReachHorizontally(t, tt, width, height, label)
			}
			if tc.page != pageToolbox {
				if err := tt.Click(nsLabel("工具箱", "Toolbox")); err != nil {
					t.Fatalf("680x540 点按工具箱页签：%v", err)
				}
				tt.Frame()
				if app.work.page != pageToolbox {
					t.Fatalf("680x540 切换工具箱失败：%v", app.work.page)
				}
				tabsAssertNoWindows(t, app)
			}
		})
	}
}
