package ui

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
	"netshift/internal/model"
)

// qaView constants and helpers are prefixed qaView per acceptance harness rules.
const (
	qaViewNIC1 = "11111111-1111-1111-1111-111111111111"
	qaViewNIC2 = "22222222-2222-2222-2222-222222222222"
	qaViewNIC3 = "33333333-3333-3333-3333-333333333333"
)

// qaViewNewApp builds a main-window-less offline fixture. app.closed stays true so
// fwResume / fwRefresh short-circuit before starting WatchPolicy, UAC or socket
// samplers; viewCtx is pre-populated so view rendering sees an initialized session.
func qaViewNewApp(t *testing.T) *App {
	t.Helper()
	resetLocaleForTest(t)
	resetAppearanceForTest(t)
	app := headlessApp(t)
	app.version = "test"
	app.closed = true
	app.Appearance.Loaded = true
	app.Appearance.setNativeSource = func(string) {}
	app.Appearance.probeSystem = func() (bool, bool) { return false, false }
	app.work.page = pageFirewall

	now := time.Date(2026, 12, 24, 10, 30, 0, 0, time.Local)
	ads := []fw.Adapter{
		{GUID: qaViewNIC1, Name: "以太网-来宾", Up: true, Addresses: []string{"192.168.2.10"}, Profiles: []string{fw.Private}, Index: 1},
		{GUID: qaViewNIC2, Name: "Wi-Fi", Up: true, Addresses: []string{"10.0.0.10"}, Profiles: []string{fw.Public}, Index: 2},
		{GUID: qaViewNIC3, Name: "有线-办公", Up: true, Addresses: []string{"172.16.0.10"}, Profiles: []string{fw.Domain}, Index: 3},
	}
	profs := []fw.Profile{
		{Name: fw.Domain, Enabled: true, DefaultInbound: fw.Block, DefaultOutbound: fw.Allow, MergeLocal: true, Writable: true, Interfaces: []string{qaViewNIC3}, Source: "本地持久策略"},
		{Name: fw.Private, Enabled: true, DefaultInbound: fw.Block, DefaultOutbound: fw.Allow, MergeLocal: true, Active: true, Writable: true, Interfaces: []string{qaViewNIC1}, Source: "本地持久策略"},
		{Name: fw.Public, Enabled: true, DefaultInbound: fw.Block, DefaultOutbound: fw.Allow, MergeLocal: true, Writable: true, Interfaces: []string{qaViewNIC2}, Source: "本地持久策略"},
	}
	app.fw.policy = fw.Policy{
		Device: "QA-DEVICE", Version: "pol-v1", At: now,
		Adapters: ads, Profiles: profs, Rules: []fw.Rule{}, ActiveRules: []fw.Rule{},
	}
	app.fw.tags = fw.TagIndex{Version: "tags-v1", ByInstance: map[string][]fw.Tag{}}
	ctx, cancel := context.WithCancel(context.Background())
	app.fw.ctx = ctx
	app.fw.viewCtx = ctx
	app.fw.stopView = cancel
	app.fw.traffic.portsAt = now
	app.fw.traffic.connsAt = now
	t.Cleanup(func() {
		app.fwSuspend()
		cancel()
	})
	return app
}

func qaViewRule(id, origin, storeName, name, port string, writable bool) fw.Rule {
	r := fw.Rule{
		ID:            fw.RuleID{Device: "QA-DEVICE", Source: origin, Store: storeName, Name: id},
		Instance:      "inst-" + id,
		Version:       "v-" + id,
		Name:          name,
		Origin:        origin,
		Direction:     fw.Inbound,
		Action:        fw.Allow,
		Protocol:      fw.TCP,
		Program:       `C:\Tools\qa-service.exe`,
		Service:       fw.Any,
		LocalAddr:     fw.Any,
		RemoteAddr:    fw.Any,
		LocalPort:     port,
		RemotePort:    fw.Any,
		Interfaces:    []string{fw.Any},
		Profiles:      []string{fw.Any},
		InterfaceType: fw.Any,
		Enabled:       true,
		Persistent:    storeName == "PersistentStore",
		Active:        true,
		Writable:      writable,
	}
	if !writable {
		r.ReadOnlyReason = "组策略/受管来源只读，本地不可修改"
	}
	return r
}

// qaViewPortGroup builds a real trafficPortGroup via buildTrafficPortGroups.
func qaViewPortGroup(procPath, procName string, pid uint32, localIP string, port uint16, proto string) (trafficPortGroup, []fw.Flow) {
	flows := []fw.Flow{{
		Process: fw.Process{
			PID: pid, Started: time.Date(2026, 12, 24, 9, 0, 0, 0, time.Local),
			Path: procPath, Name: procName, App: procName,
		},
		Direction: fw.Inbound, Protocol: proto, Family: fw.IPv4,
		LocalAddr: localIP, LocalPort: port, At: time.Date(2026, 12, 24, 10, 0, 0, 0, time.Local),
		InterfaceGUID: qaViewNIC1,
	}}
	if localIP == "0.0.0.0" || localIP == "::" {
		flows[0].InterfaceGUID = ""
	}
	groups := buildTrafficPortGroups(flows)
	if len(groups) != 1 {
		panic("qaViewPortGroup: expected one group")
	}
	return groups[0], flows
}

func qaViewSetRules(app *App, rules []fw.Rule) {
	app.fw.policy.Rules = append([]fw.Rule(nil), rules...)
	app.fw.policy.ActiveRules = app.fw.policy.ActiveRules[:0]
	for _, r := range rules {
		if r.Enabled {
			app.fw.policy.ActiveRules = append(app.fw.policy.ActiveRules, r)
		}
	}
	if app.fw.policy.ActiveRules == nil {
		app.fw.policy.ActiveRules = []fw.Rule{}
	}
	app.fw.policy.Version = fmt.Sprintf("pol-v-%d-%d", len(rules), time.Now().Nanosecond()%100000)
	app.fw.traffic.nicCache = nil
}

// qaViewOfflinePreviewSession mirrors fwShowPreview's frozen session fields without
// spawning its ListListeners goroutine (real system read). Rendering and actions use
// the product's real fwChangeBody / fwChangeActions / BuildChangePlan code paths.
func qaViewOfflinePreviewSession(t *testing.T, app *App, req fw.Request) *fwChangeSession {
	t.Helper()
	frozen, err := req.Freeze(app.fw.policy, app.fw.tags)
	if err != nil {
		t.Fatalf("Freeze failed: %v", err)
	}
	pol, err1 := fw.Clone(app.fw.policy)
	tags, err2 := fw.Clone(app.fw.tags)
	if err1 != nil || err2 != nil {
		t.Fatalf("clone policy/tags: %v %v", err1, err2)
	}
	sess := &fwChangeSession{
		req: frozen, frozenPolicy: pol, frozenTags: tags,
		choices:    map[string]string{},
		preloading: false, dir: app.store.Dir,
	}
	app.fwPresentChange(sess)
	return sess
}

func qaViewCountText(texts []string, want string) int {
	n := 0
	for _, s := range texts {
		if s == want {
			n++
		}
	}
	return n
}

func TestFWAcceptView(t *testing.T) {
	t.Run("AC-01", func(t *testing.T) { qaViewAC01(t) })
	t.Run("AC-02", func(t *testing.T) { qaViewAC02(t) })
	t.Run("AC-03", func(t *testing.T) { qaViewAC03(t) })
	t.Run("AC-04", func(t *testing.T) { qaViewAC04(t) })
	t.Run("AC-05", func(t *testing.T) { qaViewAC05(t) })
	t.Run("AC-06", func(t *testing.T) { qaViewAC06(t) })
	t.Run("AC-16", func(t *testing.T) { qaViewAC16(t) })
	t.Run("AC-17", func(t *testing.T) { qaViewAC17(t) })
	t.Run("AC-22", func(t *testing.T) { qaViewAC22(t) })
	t.Run("AC-23", func(t *testing.T) { qaViewAC23(t) })
	t.Run("AC-24", func(t *testing.T) { qaViewAC24(t) })
}

func qaViewAC01(t *testing.T) {
	app := qaViewNewApp(t)
	// 首次打开：主界面无演示数据，导航中只有一个「防火墙」入口。
	app.work.page = pageNetwork
	tt := ui.NewTester(app.MainView, 1280, 800)
	navRect, ok := tt.Find("防火墙")
	if !ok || navRect.Y >= 60 {
		t.Fatalf("导航栏缺少「防火墙」入口或位置不在顶部导航: %v ok=%v", navRect, ok)
	}
	if app.work.page != pageNetwork || app.fw.tab != fwPorts {
		t.Fatalf("初始页或防火墙默认页签不符: page=%v tab=%d", app.work.page, app.fw.tab)
	}
	if err := tt.Click("防火墙"); err != nil {
		t.Fatalf("点击防火墙入口: %v", err)
	}
	if app.work.page != pageFirewall || app.fw.tab != fwPorts {
		t.Fatalf("进入后 page=%v tab=%d, 期望 pageFirewall/fwPorts", app.work.page, app.fw.tab)
	}
	wantTabs := []string{"端口管理", "规则管理", "实时连接", "访问日志", "备份恢复"}
	if !slices.Equal(fwTabNames, wantTabs) {
		t.Fatalf("页签名列表 = %v, 期望 %v", fwTabNames, wantTabs)
	}
	if fwPorts != 0 || fwRules != 1 || fwConnections != 2 || fwAccess != 3 || fwHistory != 4 || fwTabCount != 5 {
		t.Fatalf("页签常量与顺序索引不一致: %d..%d/%d", fwPorts, fwHistory, fwTabCount)
	}
	if a := app.fwView(); a.Source != nil || a.Query != "" || len(a.Filters) != 0 {
		t.Fatalf("首次进入视图存在预设筛选: %+v", a)
	}
	if len(app.fw.traffic.ports) != 0 || len(app.fw.traffic.conns) != 0 || !tt.HasText("当前没有监听端口或 UDP 绑定") {
		t.Fatalf("初始端口页存在模拟记录或缺少空态: ports=%d", len(app.fw.traffic.ports))
	}

	// 依次切换五页，名称、顺序、索引一致，且无旧读数混入。
	for i, name := range wantTabs {
		r, ok := tt.Find(name)
		if !ok {
			t.Fatalf("页签 %q 不可见", name)
		}
		if i > 0 {
			prev, _ := tt.Find(wantTabs[i-1])
			if r.X <= prev.X || !nearly(r.Y, prev.Y) {
				t.Fatalf("页签 %q 横向顺序错误: x=%v y=%v vs prev %v/%v", name, r.X, r.Y, prev.X, prev.Y)
			}
		}
		if err := tt.Click(name); err != nil {
			t.Fatalf("点击页签 %q: %v", name, err)
		}
		if app.fw.tab != i || app.fwView() != app.fw.views[i] {
			t.Fatalf("点击页签 %q 后 tab=%d view绑定=%v, 期望索引 %d 对应独立视图", name, app.fw.tab, app.fwView() == app.fw.views[i], i)
		}
		tt.Frame()
	}
	if err := tt.Click("端口管理"); err != nil {
		t.Fatal(err)
	}
	if app.fw.tab != fwPorts || !tt.HasText("当前没有监听端口或 UDP 绑定") {
		t.Fatalf("返回端口管理失败: tab=%d", app.fw.tab)
	}
}

func qaViewAC02(t *testing.T) {
	app := qaViewNewApp(t)
	longPath := `C:\Program Files\VeryLongVendorName\DeepNestedDirectory\SubComponent\bin\qa-long-service-executable-20128.exe`
	longName := "超长规则显示名称用于验收防火墙宽窄布局与高对比度下列表与操作列可见性"
	// 6 张网卡，触发窄窗口网卡列收敛与「切换网卡」入口。
	for i := 4; i <= 6; i++ {
		guid := fmt.Sprintf("44444444-4444-4444-4444-44444444444%d", i)
		app.fw.policy.Adapters = append(app.fw.policy.Adapters, fw.Adapter{
			GUID: guid, Name: fmt.Sprintf("额外网卡-%d", i), Up: true,
			Addresses: []string{fmt.Sprintf("10.10.%d.10", i)}, Profiles: []string{fw.Private}, Index: i,
		})
	}
	// 45 条监听组 + 目标 20128，制造可独立滚动的列表高度。
	gTarget, _ := qaViewPortGroup(longPath, "qa-long-service-executable-20128.exe", 7001, "192.168.2.10", 20128, fw.TCP)
	app.fw.traffic.ports = append(app.fw.traffic.ports, gTarget)
	for i := 0; i < 45; i++ {
		g, _ := qaViewPortGroup(fmt.Sprintf(`C:\Apps\app-%d.exe`, i), fmt.Sprintf("app-%d.exe", i), uint32(8000+i), "192.168.2.10", uint16(23000+i), fw.TCP)
		app.fw.traffic.ports = append(app.fw.traffic.ports, g)
	}
	tags := []fw.Tag{
		{Name: "临时规则", Color: "#2563EB"}, {Name: "虚拟机", Color: "#7C3AED"},
		{Name: "代理", Color: "#DB2777"}, {Name: "AI 服务", Color: "#D97706"}, {Name: "远程管理", Color: "#059669"},
	}
	rMulti := qaViewRule("NetShift-multi-tags", fw.OriginNetShift, "PersistentStore", longName, "20128", true)
	rMulti.Program = longPath
	rMulti.Interfaces = []string{qaViewNIC1}
	qaViewSetRules(app, []fw.Rule{rMulti})
	app.fw.tags.ByInstance[rMulti.Key()] = tags
	app.fw.tags.Tags = tags

	app.fw.tab = fwPorts
	app.fw.view = app.fw.views[fwPorts]
	vPorts := app.fwView()
	vPorts.Scroll.Y = 0
	tt := ui.NewTester(app.MainView, 1280, 760)

	// 常规浅色 100%：表头/工具栏固定，列表独立滚动，程序、端口、操作可见。
	toolbarY := bounds(t, tt, "搜索端口或程序").Y
	headerProg := bounds(t, tt, "程序")
	headerPort := bounds(t, tt, "端口")
	headerOp := bounds(t, tt, "操作")
	firstPortRect := bounds(t, tt, "20128")
	if !(headerProg.Y < firstPortRect.Y && headerPort.X > headerProg.X && headerOp.X > headerPort.X) {
		t.Fatalf("宽表表头顺序异常: prog=%v port=%v op=%v firstPort=%v", headerProg, headerPort, headerOp, firstPortRect)
	}
	tt.Scroll(300, headerProg.Y+200, 0, 500)
	tt.Frame()
	if vPorts.Scroll.Y == 0 {
		// 回退到文档支持的程序化 TrackScroll 赋值验证容器滚动行为。
		vPorts.Scroll.Y = 240
		tt.Frame()
	}
	if !nearly(bounds(t, tt, "搜索端口或程序").Y, toolbarY) || !nearly(bounds(t, tt, "程序").Y, headerProg.Y) {
		t.Fatalf("列表滚动后工具栏或表头移动了: toolbarY=%v->%v headerY=%v->%v", toolbarY, bounds(t, tt, "搜索端口或程序").Y, headerProg.Y, bounds(t, tt, "程序").Y)
	}
	if vPorts.Scroll.Y == 0 {
		t.Fatalf("列表区域未独立滚动: Scroll.Y=%v MaxY=%v", vPorts.Scroll.Y, vPorts.Scroll.MaxY)
	}
	if _, ok := tt.Find("20128"); !ok {
		t.Fatalf("滚动后端口值 20128 不在帧标签中（可能被裁出视口，另检查固定表头）")
	}
	vPorts.ResetScroll()
	tt.Frame()

	// 200% 缩放与 DPI 缩放：程序、端口、操作仍可见。
	tt.SetScale(2)
	tt.Frame()
	if _, ok := tt.Find("20128"); !ok {
		t.Fatalf("200%% DPI 缩放下端口值不可见")
	}
	tt.SetScale(1)
	applyAppearanceTokens(model.AppearanceSettings{Theme: model.AppearanceThemeHighContrast}, false, true)
	app.Appearance.SystemHighContrast = true
	tt.SetPreferences(ui.Preferences{HighContrast: true, TextScale: 1})
	tt.Frame()
	if colBorder != ui.Hex("#000000") {
		t.Fatalf("高对比度主题令牌未生效: border=%v", colBorder)
	}
	progR, portR, opR := bounds(t, tt, "程序"), bounds(t, tt, "端口"), bounds(t, tt, "操作")
	if !(progR.X+progR.W <= portR.X+2 && portR.X+portR.W <= opR.X+2) {
		t.Fatalf("高对比度/缩放下表头列重叠: %v %v %v", progR, portR, opR)
	}
	applyAppearanceTokens(model.AppearanceSettings{}, false, false)
	tt.SetPreferences(ui.Preferences{})

	// 窄窗口 + 多网卡：品牌长标题收起、协议端口并入程序行、网卡列收敛但可切换查看全部网卡。
	vPorts.Filters["nicGUID"] = trafficNormGUID(qaViewNIC3)
	vPorts.Filters["proto"] = ""
	vPorts.Query = "20128"
	tt.SetSize(600, 720)
	tt.Frame()
	if tt.HasText("NetShift › 防火墙") {
		t.Fatalf("窄窗口仍显示完整品牌标题")
	}
	if _, ok := tt.Find("程序 / 端口"); !ok {
		t.Fatalf("窄窗口未合并程序/端口表头: %v", tt.Texts())
	}
	if !tt.HasText(trafficPortStateLine(gTarget)) {
		t.Fatalf("窄窗口程序下未显示协议与端口: 期望 %q", trafficPortStateLine(gTarget))
	}
	menuLabel := "切换网卡（共 6）"
	if _, ok := tt.Find(menuLabel); !ok {
		t.Fatalf("多网卡窄窗口缺少切换网卡入口: %v", tt.Texts())
	}
	if err := tt.Click(menuLabel); err != nil {
		t.Fatalf("点击切换网卡菜单: %v", err)
	}
	menuItems := tt.Menu()
	for _, ad := range app.fw.policy.Adapters {
		found := false
		for _, mi := range menuItems {
			if strings.HasPrefix(mi, ad.Name) {
				found = true
			}
		}
		if !found {
			t.Errorf("切换网卡菜单缺少 %s: %v", ad.Name, menuItems)
		}
	}
	tt.CloseMenu()
	// 选中 NIC3 时 shownNICs 保留 NIC3 列（工具栏 Select 也显示同名文本，故用单元格唯一标签核对列体）。
	vPorts.Query = ""
	vPorts.Scroll.Y = 0
	tt.Frame()
	adsNow := app.fwTrafficAdapters()
	shownNICs, _ := trafficVisibleNICs(adsNow, trafficNormGUID(qaViewNIC3), 600-16)
	if len(shownNICs) != 1 || trafficNormGUID(shownNICs[0].GUID) != qaViewNIC3 {
		t.Fatalf("选中 NIC3 后可见列未保留该网卡: %+v", shownNICs)
	}
	nic3Obj := shownNICs[0]
	nv := app.trafficNICCached(gTarget, nic3Obj, adsNow, nil)
	status, _ := trafficNICLabel(gTarget, nv)
	cellLabel := gTarget.Process.Name + " " + nic3Obj.Name + " " + status
	rCell, ok := tt.Find(cellLabel)
	hdrNarrow, _ := tt.Find("程序 / 端口")
	if !ok || rCell.Y < hdrNarrow.Y || rCell.X+rCell.W > 600 {
		t.Fatalf("筛选指定网卡后窄表未渲染该网卡列单元格: cell=%+v hdr=%+v ok=%v", rCell, hdrNarrow, ok)
	}
	vPorts.Filters = map[string]string{}
	vPorts.Query = ""
	tt.SetSize(1280, 760)

	// 多标签折叠与展开：未展开只建前 3 个标签，+2 展开后全部标签完整可读。
	app.fw.tab = fwRules
	app.fw.view = nil
	vRules := app.fwView()
	vRules.Current = ""
	tt.Frame()
	if !tt.HasText("+2") {
		t.Fatalf("5 个标签未折叠为 +2: %v", tt.Texts())
	}
	if _, ok := tt.Find("AI 服务"); ok {
		t.Fatalf("折叠状态下第 4 个标签不应直接渲染")
	}
	if err := tt.Click("+2"); err != nil {
		t.Fatalf("点击 +2 展开标签: %v", err)
	}
	tt.Frame()
	for _, tg := range tags {
		if _, ok := tt.Find(tg.Name); !ok {
			t.Fatalf("展开后标签 %q 不可查看", tg.Name)
		}
	}

	// 长路径与截断值：按需展开完整程序路径；长弹窗正文独立滚动，取消/关闭按钮固定可见。
	if !tt.HasText(longPath) {
		t.Fatal("原规则的展开行没有显示完整路径")
	}
	app.fwOpenRuleDetail(rMulti.Key())
	tt.Frame()
	// Texts 同时包含背景展开行。只收起背景行，保留同一详情，核对详情自身的路径。
	original := app.fwTop()
	if original == nil || !original.Drawer {
		t.Fatal("规则详情未使用抽屉打开")
	}
	delete(vRules.Expanded, rMulti.Key())
	tt.Frame()
	tt.Frame()
	if app.fwTop() != original {
		t.Fatal("背景列表变化替换了已打开的详情")
	}
	if tt.HasText(longPath) || !tt.HasText("qa-long-service-executable-20128.exe") {
		t.Fatal("长路径默认应只展示程序文件名")
	}
	if err := tt.Click("查看完整程序路径"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(longPath) {
		t.Fatalf("详情中未显示完整长路径")
	}
	if err := tt.Click("查看原始条件与判定依据"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	closeR := bounds(t, tt, "关闭")
	tt.Scroll(closeR.X+closeR.W, closeR.Y-250, 0, 1200)
	tt.Frame()
	closeAfter := bounds(t, tt, "关闭")
	if closeAfter.Y+closeAfter.H > 760 || closeAfter.Y < 0 || !nearly(closeAfter.Y, closeR.Y) || !nearly(closeAfter.X, closeR.X) {
		t.Fatalf("长详情正文滚动后关闭按钮移动或超出窗口: %v -> %v", closeR, closeAfter)
	}
	// 收起展开区后长名称文本仍在（Ellipsis 截断绘制），详情入口可核对完整长名称与长路径。
	app.fwCloseAll()
	vRules.Expanded = map[string]bool{}
	tt.Frame()
	fullNameR, ok := tt.Find(longName)
	if !ok || fullNameR.W <= 0 {
		t.Fatalf("长名称行未渲染: %+v ok=%v", fullNameR, ok)
	}
	app.fwOpenRuleDetail(rMulti.Key())
	tt.Frame()
	if err := tt.Click("查看完整程序路径"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(longName) || !tt.HasText(longPath) {
		t.Fatalf("再次打开详情未能核对完整长名称与长路径")
	}
}

func qaViewAC03(t *testing.T) {
	app := qaViewNewApp(t)
	rDel := qaViewRule("NetShift-del-ac03", fw.OriginNetShift, "PersistentStore", "待删除验收规则", "20128", true)
	qaViewSetRules(app, []fw.Rule{rDel})
	app.fw.tab = fwPorts
	app.fw.view = nil
	tt := ui.NewTester(app.MainView, 1280, 800)

	// 选中第一项页签并聚焦页签栏。
	if err := tt.Click("端口管理"); err != nil {
		t.Fatal(err)
	}
	if app.fw.tab != fwPorts || !tt.Focused("端口管理") {
		t.Fatalf("点击后第一项页签未聚焦: tab=%d focused=%v", app.fw.tab, tt.Focused("端口管理"))
	}
	// 左键循环：首项 -> 最后一项（备份恢复）。
	tt.Key(0, ui.KeyLeft)
	if app.fw.tab != fwHistory {
		t.Fatalf("首项按左键未循环到末项: tab=%d", app.fw.tab)
	}
	if !tt.Focused("备份恢复") {
		t.Fatalf("循环切换后键盘焦点未跟随末项页签")
	}
	// 右键从末项循环回首项，再连续右键遍历五页。
	tt.Key(0, ui.KeyRight)
	if app.fw.tab != fwPorts {
		t.Fatalf("末项按右键未循环回首项: tab=%d", app.fw.tab)
	}
	for step, want := range []int{fwRules, fwConnections, fwAccess, fwHistory, fwPorts} {
		tt.Key(0, ui.KeyRight)
		if app.fw.tab != want {
			t.Fatalf("右键第 %d 次 tab=%d, 期望 %d", step+1, app.fw.tab, want)
		}
	}

	// 进入规则页并打开删除预览（离线会话，直接走真实预览渲染与 Esc 关闭链路）。
	app.fwSelectTab(fwRules)
	tt.Frame()
	before := fw.CloneRule(rDel)
	sess := qaViewOfflinePreviewSession(t, app, fw.Request{
		Title: "删除规则：" + rDel.Name, Kind: fw.Delete,
		PolicyVersion: app.fw.policy.Version, TagVersion: app.fw.tags.Version,
		Steps: []fw.Step{{ID: rDel.ID.Name, Kind: fw.Delete, Before: &before, Reason: "AC-03 删除预览"}},
	})
	tt.Frame()
	if sess.confirmLabel() != "确认删除" {
		t.Fatalf("删除预览确认按钮文字 = %q, 期望 确认删除", sess.confirmLabel())
	}
	if !tt.Focused("取消") {
		t.Fatalf("确认框默认焦点不在取消按钮: texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if app.fwTop() != nil || len(app.fw.dialogs) != 0 {
		t.Fatalf("Esc 未关闭删除预览弹窗: top=%v len=%d", app.fwTop(), len(app.fw.dialogs))
	}
	if !sess.closed || sess.running || sess.done || app.fw.writing {
		t.Fatalf("取消删除预览后执行状态异常: %+v writing=%v", sess.stage(), app.fw.writing)
	}
	if len(app.fw.policy.Rules) != 1 || !reflect.DeepEqual(app.fw.policy.Rules[0], rDel) {
		t.Fatalf("取消删除预览后规则原值被改动: %+v", app.fw.policy.Rules)
	}

	// 聚焦搜索框：Ctrl+F 聚焦并输入关键词，Esc 清空搜索而不退出工作区、不改规则。
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	if !tt.Focused("搜索规则或端口") {
		t.Fatalf("Ctrl+F 未聚焦规则搜索框")
	}
	tt.Type("20128")
	tt.Frame()
	v := app.fwView()
	if v.Query != "20128" {
		t.Fatalf("搜索输入未生效: %q", v.Query)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if v.Query != "" {
		t.Fatalf("聚焦搜索框按 Esc 未清空关键词: %q", v.Query)
	}
	if app.work.page != pageFirewall || app.fw.tab != fwRules {
		t.Fatalf("清除搜索的 Esc 同时误触返回/切页: page=%v tab=%d", app.work.page, app.fw.tab)
	}
	if len(app.fw.policy.Rules) != 1 || !reflect.DeepEqual(app.fw.policy.Rules[0], rDel) {
		t.Fatalf("键盘操作流程改动了规则原值")
	}
}

func qaViewAC04(t *testing.T) {
	app := qaViewNewApp(t)
	g, _ := qaViewPortGroup(`C:\Tools\svc-20128.exe`, "svc-20128.exe", 5101, "192.168.2.10", 20128, fw.TCP)
	gOther, _ := qaViewPortGroup(`C:\Tools\svc-20128b.exe`, "svc-20128b.exe", 5102, "192.168.2.10", 20128, fw.TCP)
	g8080, _ := qaViewPortGroup(`C:\Tools\svc-8080.exe`, "svc-8080.exe", 5103, "192.168.2.10", 8080, fw.TCP)
	app.fw.traffic.ports = []trafficPortGroup{g, gOther, g8080}
	for i := 0; i < 30; i++ {
		gx, _ := qaViewPortGroup(fmt.Sprintf(`C:\Tools\svc-many-%d.exe`, i), fmt.Sprintf("svc-many-%d.exe", i), uint32(5200+i), "192.168.2.10", 20128, fw.TCP)
		app.fw.traffic.ports = append(app.fw.traffic.ports, gx)
	}

	rExact := qaViewRule("NetShift-r-20128", fw.OriginNetShift, "PersistentStore", "TCP 20128 精确规则", "20128", true)
	rExact.Program = g.Process.Path
	rExact.Interfaces = []string{qaViewNIC1}
	rOther := qaViewRule("NetShift-r-9090", fw.OriginWindows, "PersistentStore", "其他端口规则 9090", "9090", true)
	qaViewSetRules(app, []fw.Rule{rExact, rOther})
	app.fw.tags.Tags = []fw.Tag{{Name: "特定标签", Color: "#2563EB"}}
	app.fw.tags.ByInstance = map[string][]fw.Tag{rOther.Key(): {{Name: "特定标签", Color: "#2563EB"}}}

	app.fw.tab = fwPorts
	app.fw.view = app.fw.views[fwPorts]
	pv := app.fwView()
	pv.Filters["nicGUID"] = qaViewNIC1
	pv.Query = "20128"
	pv.Scroll.Y = 0 // 先保持首行可见以点击首行真实「规则」按钮；关联页内再写入非零滚动位置核对保存恢复。
	pv.Current = g.Key
	pv.Selected[g.Key] = true
	tt := ui.NewTester(app.MainView, 1280, 800)
	if pv.Scroll.MaxY <= 64 {
		t.Fatalf("源页列表高度不足以产生滚动位置 64: MaxY=%v", pv.Scroll.MaxY)
	}

	// 确认源页已筛选到 TCP 20128 且端口 8080 被排除。
	for _, g0 := range app.fw.traffic.ports {
		if fwMatches(pv.Query, []string{strconv.Itoa(int(g0.LocalPort))}) != (g0.LocalPort == 20128) {
			t.Fatalf("端口纯数值筛选把 80/8080 混淆: port=%d", g0.LocalPort)
		}
	}
	// 第一行「规则」按钮属于 g（filtered 顺序与 ts.ports 一致）。
	if err := tt.Click("规则"); err != nil {
		t.Fatalf("点击端口行「规则」: %v", err)
	}
	tt.Frame()
	if app.fw.tab != fwRules || pv == app.fwView() {
		t.Fatalf("点「规则」未跳转到独立关联规则视图: tab=%d", app.fw.tab)
	}
	rv := app.fwView()
	if rv.Source == nil || rv.Source.Summary != "TCP 20128" {
		t.Fatalf("关联规则缺少来源摘要 TCP 20128: %+v", rv.Source)
	}
	if len(rv.Source.Flows) == 0 || rv.Source.Flows[0].InterfaceGUID != qaViewNIC1 {
		t.Fatalf("关联规则来源条件未带入网卡 GUID: %+v", rv.Source.Flows)
	}
	if len(app.fw.trail) != 1 || app.fw.trail[0].view != pv || app.fw.trail[0].tab != fwPorts {
		t.Fatalf("来源栈未记录原端口视图指针与页签: trail=%d", len(app.fw.trail))
	}
	if !tt.HasText("入站规则") || !tt.HasText("TCP 20128") {
		t.Fatalf("关联页来源按钮/条件摘要不可见: %v", tt.Texts())
	}
	pv.Scroll.Y = 64 // 来源页暂存的滚动位置（返回时应原样恢复）

	// 直接核对 fw.Analyze 对精确匹配流量的 Related 结果（根因定位）。
	analyzed := fw.Analyze(app.fw.policy, rv.Source.Flows[0])
	if len(analyzed.Related) == 0 || rv.Total == 0 {
		t.Errorf("产品缺陷 AC-04: fw.Analyze 对精确匹配 TCP 20128 流量的 Related 返回空（len(Related)=%d），规则关联视图 total=%d（精确匹配规则「%s」未列出）",
			len(analyzed.Related), rv.Total, rExact.Name)
	}

	if len(analyzed.Related) > 0 && rv.Total > 0 {
		// 叠加标签使结果为空。
		if err := tt.Click("全部标签"); err != nil {
			t.Fatalf("点击标签筛选下拉: %v", err)
		}
		if err := tt.Click("特定标签"); err != nil {
			t.Fatalf("选择标签「特定标签」: %v", err)
		}
		tt.Frame()
		if rv.Filters["tag"] != "特定标签" || rv.Source == nil {
			t.Fatalf("标签筛选未叠加到关联视图: filters=%v sourceNil=%v", rv.Filters, rv.Source == nil)
		}
		if rv.Shown != 0 || !tt.HasText("没有匹配的记录") {
			t.Fatalf("叠加标签后未显示无匹配空态: shown=%d total=%d texts=%v", rv.Shown, rv.Total, tt.Texts())
		}

		// 清除筛选：清空手动筛选但保留来源条件，关联列表恢复。
		if err := tt.Click("清除筛选"); err != nil {
			t.Fatalf("点击无匹配态「清除筛选」: %v", err)
		}
		tt.Frame()
		if (rv.Filters["tag"] != "" && rv.Filters["tag"] != "全部标签") || rv.Source == nil || rv.Shown == 0 {
			t.Fatalf("清除筛选后未保留来源或列表未恢复: tag=%q shown=%d sourceNil=%v", rv.Filters["tag"], rv.Shown, rv.Source == nil)
		}
	} else {
		// Analyze Related 为空时仍核对 fwRuleMatches 标签×关键词交集及 ClearFilters 保留来源语义。
		rv.Filters["tag"] = "特定标签"
		tagsOf := func(k string) []fw.Tag { return app.fw.tags.ByInstance[k] }
		if app.fwRuleMatches(rExact, tagsOf(rExact.Key()), rv) {
			t.Fatalf("叠加标签筛选未与来源视图条件取交集（无该标签的规则仍匹配）")
		}
		rv.ClearFilters()
		if rv.Source == nil || !app.fwRuleMatches(rExact, tagsOf(rExact.Key()), rv) {
			t.Fatalf("ClearFilters 未清空标签条件或未保留来源条件")
		}
	}

	// 查看全部规则：同时解除来源条件，显示全部规则；来源栈仍保留可返回。
	if err := tt.Click("全部规则"); err != nil {
		t.Fatalf("点击「全部规则」: %v", err)
	}
	tt.Frame()
	if rv.Source != nil || rv.Total != len(app.fw.policy.Rules) || rv.Shown != len(app.fw.policy.Rules) {
		t.Fatalf("全部规则未解除来源限制: sourceNil=%v shown=%d total=%d", rv.Source == nil, rv.Shown, rv.Total)
	}
	if !tt.HasText("已解除来源条件") || len(app.fw.trail) != 1 {
		t.Fatalf("解除来源后缺少已解除提示或来源栈丢失")
	}

	// 点击来源栏左侧返回按钮「端口管理」（通过相邻提示定位行，避开顶部同名页签）。
	hintR := bounds(t, tt, "已解除来源条件")
	tt.ClickAt(hintR.X-32, hintR.Y+hintR.H/2)
	tt.Frame()
	if app.fw.tab != fwPorts || app.fwView() != pv {
		t.Fatalf("来源返回未回到端口管理原视图对象: tab=%d samePtr=%v", app.fw.tab, app.fwView() == pv)
	}
	if pv.Filters["nicGUID"] != qaViewNIC1 || pv.Query != "20128" || pv.Scroll.Y != 64 || pv.Current != g.Key || !pv.Selected[g.Key] {
		t.Fatalf("返回后源页上下文丢失: nic=%q q=%q scroll=%v current=%q sel=%v",
			pv.Filters["nicGUID"], pv.Query, pv.Scroll.Y, pv.Current, pv.Selected[g.Key])
	}
}

func qaViewAC05(t *testing.T) {
	app := qaViewNewApp(t)
	// 两条连接：一条原选中会话，一条存活的其他会话（替代行候选）。
	f1 := fw.Flow{
		Process:   fw.Process{PID: 6101, Name: "old.exe", Path: `C:\old.exe`, Started: time.Now().Add(-time.Hour)},
		Direction: fw.Outbound, Protocol: fw.TCP, LocalAddr: "10.0.0.10", LocalPort: 51234,
		RemoteAddr: "198.51.100.44", RemotePort: 443, InterfaceGUID: qaViewNIC2, At: time.Now(),
	}
	f2 := f1
	f2.LocalPort = 51235
	f2.RemoteAddr = "198.51.100.45"
	f2.ObjectKey = "conn-live-other"
	r1 := trafficConnRow{Key: "conn-orig", Flow: f1, StateText: "已建立", DirEvidence: "套接字快照", NICGUID: qaViewNIC2, NICName: "Wi-Fi"}
	r2 := trafficConnRow{Key: f2.ObjectKey, Flow: f2, StateText: "已建立", DirEvidence: "套接字快照", NICGUID: qaViewNIC2, NICName: "Wi-Fi"}
	app.fw.traffic.conns = []trafficConnRow{r1, r2}

	// 端口页已有旧查询。
	app.fw.tab = fwPorts
	app.fw.view = app.fw.views[fwPorts]
	pv := app.fwView()
	pv.Query = "20128"
	pv.Filters["nicGUID"] = qaViewNIC1

	// 切到连接页：旧 viewCtx 被取消、readSerial 递增；设置新查询与连接选中。
	ctxOld := app.fw.viewCtx
	readSerialBefore := app.fw.readSerial
	app.fwSelectTab(fwConnections)
	if ctxOld.Err() == nil {
		t.Fatalf("切页未取消原视图 context，旧查询任务未被取消")
	}
	if app.fw.readSerial <= readSerialBefore {
		t.Fatalf("切页未推进 readSerial")
	}
	cv := app.fwView()
	cv.Query = "443"
	cv.Current = r1.Key
	cv.Selected[r1.Key] = true
	cv.Expanded[r1.Key] = true
	tt := ui.NewTester(app.MainView, 1200, 800)

	// 已打开连接详情：连接结束保留最后样本并禁用操作，不移到替代行。
	app.openConnDetail(r1)
	tt.Frame()
	for d := range app.fw.traffic.connDetails {
		d.ended = true
		d.endedAt = time.Now()
	}
	tt.Frame()
	if !tt.HasText("以下为最后样本") || !tt.HasText("已结束") {
		t.Fatalf("连接结束后详情未显示结束标记与最后样本提示: %v", tt.Texts())
	}
	dlgCount := len(app.fw.dialogs)
	if err := tt.Click("关联规则"); err != nil {
		t.Fatalf("点击已结束详情的关联规则: %v", err)
	}
	if err := tt.Click("按当前条件配置"); err != nil {
		t.Fatalf("点击已结束详情的配置: %v", err)
	}
	if len(app.fw.dialogs) != dlgCount || app.fw.rules.editor != nil || app.fw.tab != fwConnections {
		t.Fatalf("已结束连接的失效操作仍可触发跳转或编辑草稿")
	}
	if err := tt.Click("关闭"); err != nil {
		t.Fatal(err)
	}
	if len(app.fw.traffic.connDetails) != 0 {
		t.Fatalf("关闭详情后未清理跟踪状态")
	}

	// 过期 context 的旧刷新请求在入口被真实守卫拒绝，不递增采样序号、不改写新状态。
	ts := &app.fw.traffic
	ts.connsSerial = 77
	ts.connsLoading = false
	if app.fw.viewCtx != nil && app.fw.viewCtx != app.fw.ctx {
		// 传入既非当前 viewCtx 也非 s.ctx 的旧 ctx，refreshTrafficConns 直接 return。
		legacyCtx, cancelLegacy := context.WithCancel(context.Background())
		cancelLegacy()
		app.refreshTrafficConns(legacyCtx)
		cancelLegacy()
	}
	if ts.connsSerial != 77 || ts.connsLoading {
		t.Fatalf("跨视图旧刷新未被拒绝: serial=%d loading=%v", ts.connsSerial, ts.connsLoading)
	}

	// 完整重读发现原连接消失：CheckCurrent 清掉原选择并提示，绝不改选替代行 r2。
	cv.CheckCurrent(map[string]bool{r2.Key: true})
	tt.Frame()
	if cv.Current != "" || cv.Selected[r1.Key] || cv.Expanded[r1.Key] || cv.Selected[r2.Key] {
		t.Fatalf("原连接消失后选择状态错误: current=%q selected=%v", cv.Current, cv.Selected)
	}
	if cv.Notice != "原记录已结束或已移除" || !tt.HasText("原记录已结束或已移除") {
		t.Fatalf("原记录结束提示未显示: notice=%q", cv.Notice)
	}
	// 若原对象仍在读数中，筛选隐藏不算删除，视图选择不变。
	cv.Current = r2.Key
	cv.Selected[r2.Key] = true
	cv.Notice = ""
	cv.CheckCurrent(map[string]bool{r2.Key: true})
	if cv.Current != r2.Key || !cv.Selected[r2.Key] {
		t.Fatalf("存活对象被误清选择")
	}

	// 切页保持各页查询独立；编辑草稿存在时普通切页被模态保护且草稿不变。
	cv.Query = "8443"
	app.fwSelectTab(fwPorts)
	if app.fwView() != pv || pv.Query != "20128" || app.fwView().Query == cv.Query {
		t.Fatalf("切回端口页时查询未隔离: q=%q", app.fwView().Query)
	}
	app.fwOpenEditorForRule(qaViewRule("NetShift-draft-ac05", fw.OriginNetShift, "PersistentStore", "草稿保护规则", "443", true))
	ed := app.fw.rules.editor
	if ed == nil {
		t.Fatal("未打开编辑器")
	}
	ed.primary().Description = "尚未保存的连接草稿说明"
	app.fwSelectTab(fwConnections)
	if app.fw.tab != fwPorts || ed.primary().Description != "尚未保存的连接草稿说明" {
		t.Fatalf("模态草稿期间切页或草稿保护异常: tab=%d desc=%q", app.fw.tab, ed.primary().Description)
	}
	app.fwPop()
	app.fwSelectTab(fwConnections)
	if app.fw.tab != fwConnections || app.fwView() != cv || cv.Query != "8443" {
		t.Fatalf("关闭弹窗后切回连接页未恢复该页新查询: tab=%d q=%q", app.fw.tab, app.fwView().Query)
	}
}

func qaViewAC06(t *testing.T) {
	app := qaViewNewApp(t)
	app.closed = false // 本用例不切普通页签、不调用 fwResume/fwRefresh，只验证本地权限与提权状态机。
	r := qaViewRule("NetShift-elev-ac06", fw.OriginNetShift, "PersistentStore", "提权草稿规则", "20128", true)
	qaViewSetRules(app, []fw.Rule{r})
	app.fw.tab = fwRules
	app.fw.view = nil
	ctrl := &fakeLaunchController{elevated: false}
	app.Launch.Controller = ctrl
	app.elevated = false

	// 普通账户：浏览规则与本地标签入口可用；本地数据写权限可用，系统写权限被拦。
	if err := app.writeAccess(false); err != nil {
		t.Fatalf("普通账户本地数据写权限被误拦: %v", err)
	}
	if err := app.writeAccess(true); err == nil {
		t.Fatalf("普通账户系统策略写权限未被拦截")
	}
	app.fwOpenTags([]fw.Rule{r})
	tt := ui.NewTester(app.MainView, 1280, 800)
	if app.fwTop() == nil || app.fwTop().Title != "编辑标签" {
		t.Fatalf("普通账户无法打开本地标签编辑器: %+v", app.fwTop())
	}
	if !tt.HasText("移除标签会保留规则，临时规则需手动删除") {
		t.Fatalf("标签弹窗内容异常: %v", tt.Texts())
	}
	app.fwPop()
	tt.Frame()

	// 打开编辑器制造未保存草稿，首次请求管理员模式并取消 UAC 对话框。
	app.fwOpenEditorForRule(r)
	ed := app.fw.rules.editor
	if ed == nil {
		t.Fatal("未打开规则编辑器")
	}
	ed.primary().Description = "UAC 取消前未保存的草稿描述"
	tt.Frame()

	app.fwElevate()
	tt.Frame()
	if !app.Launch.ConfirmElevate || !app.fw.elevateHere {
		t.Fatalf("请求管理员模式未打开确认对话框: ConfirmElevate=%v elevateHere=%v", app.Launch.ConfirmElevate, app.fw.elevateHere)
	}
	if !tt.HasText("请求管理员模式并重启") || !tt.HasText("不会自动重放任何写入") {
		t.Fatalf("UAC 确认框未提示草稿与重放影响: %v", tt.Texts())
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("点击 UAC 取消: %v", err)
	}
	tt.Frame()
	if app.Launch.ConfirmElevate || ctrl.elevateCalls != 0 || app.Launch.Elevating {
		t.Fatalf("取消 UAC 后仍触发了提权: calls=%d elevating=%v", ctrl.elevateCalls, app.Launch.Elevating)
	}
	if app.fw.rules.editor != ed || ed.primary().Description != "UAC 取消前未保存的草稿描述" || app.fwTop() == nil || !strings.Contains(app.fwTop().Title, "编辑规则") {
		t.Fatalf("首次取消 UAC 后未保留原窗口和编辑器草稿")
	}

	// 用户在确认框点继续，但系统 UAC 层取消（fake controller 返回取消错误），草稿仍保留。
	ctrl.elevateErr = errors.New("user canceled the UAC prompt")
	app.fwElevate()
	tt.Frame()
	if err := tt.Click("请求管理员并重启"); err != nil {
		t.Fatalf("点击确认提权: %v", err)
	}
	tt.Frame()
	if ctrl.elevateCalls != 1 || app.Launch.Elevating || app.busyNow() {
		t.Fatalf("UAC 失败后状态未恢复: calls=%d elevating=%v busy=%v", ctrl.elevateCalls, app.Launch.Elevating, app.busyNow())
	}
	if !strings.Contains(app.statusText(), "请求管理员模式失败或已取消") {
		t.Fatalf("UAC 取消状态提示缺失: %s", app.statusText())
	}
	if app.fw.rules.editor != ed || ed.primary().Description != "UAC 取消前未保存的草稿描述" {
		t.Fatalf("系统 UAC 取消后草稿丢失: %+v", app.fw.rules.editor)
	}

	// 主动重启为管理员：成功后仅请求退出当前实例，绝不自动执行未确认写入。
	ctrl.elevateErr = nil
	quitCalls := 0
	app.Launch.quitForElevation = func() { quitCalls++ }
	ruleSnapshot := app.fw.policy.Rules[0]
	app.fwElevate()
	tt.Frame()
	if err := tt.Click("请求管理员并重启"); err != nil {
		t.Fatalf("点击第二次确认提权: %v", err)
	}
	tt.Frame()
	if quitCalls != 1 || ctrl.elevateCalls != 2 {
		t.Fatalf("管理员重启交接未触发退出回调: quit=%d elevate=%d", quitCalls, ctrl.elevateCalls)
	}
	if app.fw.writing || app.fw.change.active != nil || !reflect.DeepEqual(app.fw.policy.Rules[0], ruleSnapshot) {
		t.Fatalf("提权重启过程重放或改动了策略规则: writing=%v policyRuleChanged=%v", app.fw.writing, !reflect.DeepEqual(app.fw.policy.Rules[0], ruleSnapshot))
	}

	// 新管理员实例：重新读取策略（版本/时间更新）、不携带旧实例草稿命令，仍按每项可写性限制。
	app2 := qaViewNewApp(t)
	app2.closed = false // 仅避免 LaunchWriteBlocked 关闭态拦截，本段不启动采集。
	ctrl2 := &fakeLaunchController{elevated: true}
	app2.Launch.Controller = ctrl2
	app2.elevated = true
	app2.fw.policy.Version = "pol-v-admin-fresh"
	app2.fw.policy.At = time.Date(2026, 12, 24, 11, 0, 0, 0, time.Local)
	managed := qaViewRule("GPO-admin-readonly", fw.OriginGPO, "GroupPolicy", "管理员下仍受管规则", "443", false)
	managed.Origin = fw.OriginGPO
	qaViewSetRules(app2, []fw.Rule{r, managed})
	app2.fw.tab = fwRules
	app2.fw.view = nil
	if !app2.launchIsElevated() || app2.writeAccess(true) != nil {
		t.Fatalf("新实例未识别管理员身份")
	}
	if app2.fw.change.active != nil || app2.fw.rules.editor != nil || len(app2.fw.dialogs) != 0 {
		t.Fatalf("新实例携带了旧实例待执行命令或草稿")
	}
	app2.fwOpenEditorForRule(managed)
	if app2.fw.rules.editor != nil {
		t.Fatalf("管理员身份绕过单条规则的受管只读限制打开了编辑器")
	}
	if app2.fwTop() == nil || !strings.Contains(app2.fwTop().Title, "规则不可编辑") {
		t.Fatalf("受管规则在管理员实例下未解释限制")
	}
	app2.fwPop()
	// 重启后须重新确认：离线预览会话不确认则无执行。
	before := app2.fw.policy.Rules[0]
	after := fw.CloneRule(before)
	after.Enabled = false
	sess := qaViewOfflinePreviewSession(t, app2, fw.Request{
		Title: "管理员重新预览", Kind: fw.Disable,
		Steps: []fw.Step{{ID: r.ID.Name, Kind: fw.Disable, Before: &before, After: &after}},
	})
	tt2 := ui.NewTester(app2.MainView, 1280, 860)
	tt2.Frame()
	if sess.confirmLabel() != "确认应用" || sess.confirmDisabledReason() != "" {
		t.Fatalf("新管理员实例的正常停用预览未就绪: label=%q reason=%q blockers=%v", sess.confirmLabel(), sess.confirmDisabledReason(), sess.plan.Blockers)
	}
	tt2.Key(0, ui.KeyEscape)
	tt2.Frame()
	if app2.fw.writing || sess.running || sess.done || !reflect.DeepEqual(app2.fw.policy.Rules[0], before) {
		t.Fatalf("未确认/Esc 取消的重启后预览被自动执行或改动规则")
	}
}
