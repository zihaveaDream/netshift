package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"netshift/internal/netcfg"
	"netshift/internal/routing"
	"netshift/internal/store"
)

// fakeRoutes stands in for the Windows routing table behind the screen: it
// renders itself like `route print -4`, takes the `route add` / `route delete`
// commands the way route.exe does (a delete without "if" takes every matching
// route, with "if" only the interface's) and answers with Windows' messages.
// Commands and reads are recorded; a command or a read can be made to fail.
type fakeRoutes struct {
	active     []routing.RouteEntry
	persistent []routing.RouteEntry
	local      []routing.LocalAddress

	commands  []string
	failOnce  map[string]error
	readErrAt map[int]error
	live      []netcfg.Adapter // what the pre-write adapter read returns
	liveErr   error
	reads     int
}

func newFakeRoutes() *fakeRoutes {
	f := &fakeRoutes{failOnce: map[string]error{}, readErrAt: map[int]error{}}
	f.local = []routing.LocalAddress{
		{IP: "192.168.1.10", Mask: "255.255.255.0", IfIndex: 12, Adapter: "以太网"},
		{IP: "192.168.1.11", Mask: "255.255.255.0", IfIndex: 15, Adapter: "WLAN"},
	}
	f.active = []routing.RouteEntry{
		{Dest: "0.0.0.0", Mask: "0.0.0.0", Gateway: "192.168.1.1", Interface: "192.168.1.10", Metric: "25"},
		{Dest: "0.0.0.0", Mask: "0.0.0.0", Gateway: "192.168.1.1", Interface: "192.168.1.11", Metric: "50"},
		{Dest: "127.0.0.0", Mask: "255.0.0.0", Gateway: "在链路上", Interface: "127.0.0.1", Metric: "331"},
		{Dest: "192.168.1.0", Mask: "255.255.255.0", Gateway: "在链路上", Interface: "192.168.1.10", Metric: "281"},
		{Dest: "192.168.1.0", Mask: "255.255.255.0", Gateway: "在链路上", Interface: "192.168.1.11", Metric: "281"},
	}
	return f
}

func (f *fakeRoutes) text() string {
	b := &strings.Builder{}
	fmt.Fprintln(b, "===========================================================================")
	fmt.Fprintln(b, "Interface List")
	fmt.Fprintln(b, "12.........以太网")
	fmt.Fprintln(b, "15.........WLAN")
	fmt.Fprintln(b, "===========================================================================")
	fmt.Fprintln(b, "\n活动路由:")
	fmt.Fprintln(b, "网络目标        网络掩码          网关       接口   跃点数")
	for _, e := range f.active {
		fmt.Fprintf(b, "%16s%16s%16s%16s%8s\n", e.Dest, e.Mask, e.Gateway, e.Interface, e.Metric)
	}
	fmt.Fprintln(b, "永久路由:")
	fmt.Fprintln(b, "  网络地址          网络掩码  网关地址  跃点数")
	for _, e := range f.persistent {
		fmt.Fprintf(b, "%16s%16s%16s%8s\n", e.Dest, e.Mask, e.Gateway, e.Metric)
	}
	return b.String()
}

func (f *fakeRoutes) read() (string, error) {
	f.reads++
	if err, ok := f.readErrAt[f.reads]; ok {
		return "", err
	}
	return f.text(), nil
}

func (f *fakeRoutes) ifaceIP(index int, gw string) string {
	if index > 0 {
		for _, la := range f.local {
			if la.IfIndex == index {
				return la.IP
			}
		}
		return ""
	}
	for _, la := range f.local {
		if la.Mask != "" && strings.HasPrefix(gw, la.IP[:strings.LastIndex(la.IP, ".")]) {
			return la.IP
		}
	}
	return ""
}

func (f *fakeRoutes) run(cmd string) (string, error) {
	f.commands = append(f.commands, cmd)
	if err, ok := f.failOnce[cmd]; ok {
		delete(f.failOnce, cmd)
		return err.Error(), err
	}
	fields := strings.Fields(cmd)
	if len(fields) < 3 || fields[0] != "route" {
		return "命令语法不正确", errors.New("exit status 1")
	}
	op, dest, mask, gw, index, metric, persist := fields[1], fields[2], "255.255.255.255", "", 0, "1", false
	rest := fields[3:]
	if len(rest) >= 2 && rest[0] == "mask" {
		mask, rest = rest[1], rest[2:]
	}
	if len(rest) > 0 && rest[0] != "if" && rest[0] != "metric" && rest[0] != "-p" {
		gw, rest = rest[0], rest[1:]
	}
	for len(rest) > 0 {
		switch rest[0] {
		case "if":
			fmt.Sscanf(rest[1], "%d", &index)
			rest = rest[2:]
		case "metric":
			metric, rest = rest[1], rest[2:]
		case "-p":
			persist, rest = true, rest[1:]
		default:
			return "命令语法不正确", errors.New("exit status 1")
		}
	}
	iface := f.ifaceIP(index, gw)
	if op == "add" {
		for _, e := range append(append([]routing.RouteEntry(nil), f.active...), f.persistent...) {
			if e.Dest == dest && e.Mask == mask && e.Gateway == gw && (e.Persistent || e.Interface == iface) {
				return "对象已存在。", errors.New("exit status 1")
			}
		}
		f.active = append(f.active, routing.RouteEntry{Dest: dest, Mask: mask, Gateway: gw, Interface: iface, Metric: metric})
		if persist {
			f.persistent = append(f.persistent, routing.RouteEntry{Dest: dest, Mask: mask, Gateway: gw, Metric: metric, Persistent: true})
		}
		return "", nil
	}
	n := 0
	keep := f.active[:0]
	for _, e := range f.active {
		if e.Dest == dest && e.Mask == mask && (gw == "" || e.Gateway == gw) && (index == 0 || e.Interface == iface) {
			n++
			continue
		}
		keep = append(keep, e)
	}
	f.active = keep
	keepP := f.persistent[:0]
	for _, e := range f.persistent {
		if e.Dest == dest && e.Mask == mask && (gw == "" || e.Gateway == gw) {
			n++
			continue
		}
		keepP = append(keepP, e)
	}
	f.persistent = keepP
	if n == 0 {
		return "路由找不到。", errors.New("exit status 1")
	}
	return "", nil
}

func hasRoute(entries []routing.RouteEntry, dest, gw, iface string) bool {
	for _, e := range entries {
		if e.Dest == dest && e.Gateway == gw && e.Interface == iface && !e.Persistent {
			return true
		}
	}
	return false
}

// sameRoutes compares two tables as sets, the order route print lists them
// being whatever Windows feels like.
func sameRoutes(a, b []routing.RouteEntry) bool {
	key := func(e routing.RouteEntry) string {
		return fmt.Sprintf("%s/%s>%s@%s", e.Dest, e.Mask, e.Gateway, e.Interface)
	}
	set := map[string]int{}
	for _, e := range a {
		set[key(e)]++
	}
	for _, e := range b {
		set[key(e)]--
	}
	for _, n := range set {
		if n != 0 {
			return false
		}
	}
	return true
}

// routeTestApp is an app on the two-adapter machine, with the fake table
// behind the screen and the plan the window seeds: 10/8 and 172.16/12 through
// the gateway, with the default route removed (the box unticked).
func routeTestApp(t *testing.T) (*App, *fakeRoutes) {
	t.Helper()
	app := newTestApp(t)
	eth := netcfg.Adapter{Name: "以太网", Index: 12, Up: true, IfType: 6, Category: netcfg.CategoryEthernet,
		IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}, Gateways: []string{"192.168.1.1"}}
	eth.VirtualOrVPN = eth.IsVirtualOrVPN()
	wlan := netcfg.Adapter{Name: "WLAN", Index: 15, Up: true, IfType: 71, Category: netcfg.CategoryWiFi,
		IPv4: []string{"192.168.1.11"}, Masks: []string{"255.255.255.0"}, Gateways: []string{"192.168.1.1"}}
	wlan.VirtualOrVPN = wlan.IsVirtualOrVPN()
	useAdapters(app, []netcfg.Adapter{eth, wlan})
	app.adapter = "以太网"
	app.adapterLabel = app.adapterChoice()
	f := newFakeRoutes()
	app.Route.run = f.run
	app.Route.readTable = f.read
	app.Route.local = func() []routing.LocalAddress { return f.local }
	app.Route.ifIndex = func(ad netcfg.Adapter) int { return ad.Index }
	// The pre-write adapter read stands still unless a test moves it.
	f.live = []netcfg.Adapter{eth, wlan}
	app.Route.liveAdapters = func() ([]netcfg.Adapter, error) {
		if f.liveErr != nil {
			return nil, f.liveErr
		}
		return append([]netcfg.Adapter(nil), f.live...), nil
	}
	app.Route.Targets = []routing.Target{{Net: "10.0.0.0", Mask: "255.0.0.0"}, {Net: "172.16.0.0", Mask: "255.240.0.0"}}
	app.Route.Gateway = "192.168.1.1"
	app.Route.KeepDefault = false
	return app, f
}

// routeTestAdapter replaces the 以太网 entry of app's lists with ad.
func routeTestAdapter(app *App, ad netcfg.Adapter) {
	for i := range app.allAdapters {
		if app.allAdapters[i].Name == "以太网" {
			app.allAdapters[i] = ad
		}
	}
	for i := range app.adapters {
		if app.adapters[i].Name == "以太网" {
			app.adapters[i] = ad
		}
	}
}

// TestRoutePreviewLegacyWithoutTable: with no table read the preview is the
// plan's plain commands, the stamp is empty, and 执行 will have to confirm
// the checked plan first.
func TestRoutePreviewLegacyWithoutTable(t *testing.T) {
	app, _ := routeTestApp(t)
	app.computeRoute()
	want := []string{"route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1", "route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12", "route add 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12"}
	if strings.Join(app.Route.Preview, "|") != strings.Join(want, "|") || app.Route.Steps != nil || app.Route.PlanStamp != "" || app.Route.Err != "" {
		t.Fatalf("preview = %v, steps %v, stamp %q, err %q", app.Route.Preview, app.Route.Steps, app.Route.PlanStamp, app.Route.Err)
	}
	tt := ui.NewTester(app.RouteView, 900, 900)
	for _, want := range []string{"将执行的路由命令", "> route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1", "尚未读取路由表，以上为预估命令", "执行", "关闭"} {
		if !tt.HasText(want) {
			t.Errorf("view is missing %q: %v", want, tt.Texts())
		}
	}
	if tt.HasText("撤销上次分流") || tt.HasText("确认执行") {
		t.Errorf("nothing to undo or confirm yet: %v", tt.Texts())
	}
}

// TestRoutePreviewBoundToTable: once the table is read, the preview is the
// checked plan — adds first, then the delete by interface with the other
// adapter's default route named — and carries the stamp 执行 must find again.
func TestRoutePreviewBoundToTable(t *testing.T) {
	app, f := routeTestApp(t)
	f.active = append(f.active, routing.RouteEntry{Dest: "172.16.0.0", Mask: "255.240.0.0", Gateway: "192.168.1.1", Interface: "192.168.1.10", Metric: "1"})
	app.refreshRoutePreview()
	if len(app.Route.Entries) != 6 || app.Route.TableAt.IsZero() || !strings.HasPrefix(app.statusText(), "✓ 预览已刷新（已核对 6 条路由）") {
		t.Fatalf("entries %d, tableAt %v, status %q", len(app.Route.Entries), app.Route.TableAt, app.statusText())
	}
	if len(app.Route.Steps) != 3 || app.Route.Steps[0].Kind != routing.StepAdd || app.Route.Steps[1].Kind != routing.StepExists || app.Route.Steps[2].Kind != routing.StepDeleteDefault {
		t.Fatalf("steps = %+v", app.Route.Steps)
	}
	if strings.Join(app.Route.Preview, "|") != "route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12|route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1 if 12" {
		t.Errorf("preview = %v", app.Route.Preview)
	}
	if app.Route.PlanStamp == "" || len(app.Route.PlanStamp) > 4 && !strings.Contains(app.Route.PlanStamp, "route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1 if 12") {
		t.Errorf("stamp = %q", app.Route.PlanStamp)
	}
	tt := ui.NewTester(app.RouteView, 900, 900)
	for _, want := range []string{"将执行的路由变更（已核对路由表）", "> route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12", "> route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1 if 12",
		"新增", "已存在", "删除默认路由", "活动条目已存在（跃点 1），跳过", "接口 192.168.1.11 经同一网关的默认路由不受影响"} {
		if !tt.HasText(want) {
			t.Errorf("view is missing %q: %v", want, tt.Texts())
		}
	}
	if tt.HasText("尚未读取路由表") {
		t.Errorf("the legacy hint shows although the table was read")
	}
	// A conflict (a route through another gateway) stops the plan and names it.
	f.active[5].Gateway = "192.168.1.254"
	app.refreshRoutePreview()
	if app.Route.Err == "" || !strings.Contains(app.Route.Err, "经 192.168.1.254") || app.Route.Preview != nil || app.Route.PlanStamp != "" {
		t.Errorf("conflict: err %q, preview %v, stamp %q", app.Route.Err, app.Route.Preview, app.Route.PlanStamp)
	}
	tt.Frame()
	if !tt.HasText("目标 172.16.0.0/255.240.0.0 已有活动路由经 192.168.1.254") {
		t.Errorf("conflict not shown: %v", tt.Texts())
	}
}

// TestSeedRouteTargetsKeepsDefaultByDefault: the first open keeps the default
// route; the user opts into removing it.
func TestSeedRouteTargetsKeepsDefaultByDefault(t *testing.T) {
	app, _ := routeTestApp(t)
	app.Route = RouteState{}
	app.seedRouteTargets()
	if !app.Route.KeepDefault {
		t.Error("the first open should keep the default route")
	}
	if len(app.Route.Preview) != 1 || !strings.HasPrefix(app.Route.Preview[0], "route add") {
		t.Errorf("preview = %v, want the add alone", app.Route.Preview)
	}
	// A later open keeps the user's choice.
	app.Route.KeepDefault = false
	app.seedRouteTargets()
	if app.Route.KeepDefault || len(app.Route.Preview) != 2 {
		t.Errorf("second open: keep %v, preview %v", app.Route.KeepDefault, app.Route.Preview)
	}
}

// TestApplyRouteRunsCheckedPlanAndRecordsUndo: 执行 on a table-backed preview
// runs the adds, then the delete by interface, reads each back, and leaves
// the result panel and the undo record; WLAN's default route stays.
func TestApplyRouteRunsCheckedPlanAndRecordsUndo(t *testing.T) {
	app, f := routeTestApp(t)
	app.refreshRoutePreview()
	f.commands = nil
	app.applyRoute()
	run := app.Route.Last
	if run == nil || run.Status != routing.StatusVerified || app.Route.Err != "" || app.Route.Pending != nil {
		t.Fatalf("run = %+v, err %q, pending %v", run, app.Route.Err, app.Route.Pending)
	}
	if strings.Join(f.commands, ";") != "route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12;route add 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12;route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1 if 12" {
		t.Errorf("commands = %v", f.commands)
	}
	if hasRoute(f.active, "0.0.0.0", "192.168.1.1", "192.168.1.10") || !hasRoute(f.active, "0.0.0.0", "192.168.1.1", "192.168.1.11") {
		t.Errorf("table = %+v", f.active)
	}
	if app.Route.Undo == nil || len(app.Route.Undo.Added) != 2 || app.Route.Undo.RemovedDefault == nil || app.Route.Undo.Adapter != "以太网" {
		t.Errorf("undo record = %+v", app.Route.Undo)
	}
	if !strings.HasPrefix(app.statusText(), "✓ 网卡 [以太网] 已执行 3 步并回读验证：") || !app.Route.Done {
		t.Errorf("status = %q, done %v", app.statusText(), app.Route.Done)
	}
	// The screen shows the result: the adapter, the status, every step read back.
	tt := ui.NewTester(app.RouteView, 900, 1100)
	for _, want := range []string{"上次执行结果（网卡 [以太网]）", "已验证", "> route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12", "新增 · 已完成", "回读确认", "删除默认路由 · 已完成", "撤销上次分流", "查看原始输出"} {
		if !tt.HasText(want) {
			t.Errorf("view is missing %q", want)
		}
	}
	// The preview after the run reflects the table: everything in place.
	if len(app.Route.Preview) != 0 || len(app.Route.Steps) != 3 || app.Route.Steps[2].Kind != routing.StepGone {
		t.Errorf("preview = %v, steps %+v", app.Route.Preview, app.Route.Steps)
	}
	// The log has the run with its outcome.
	log, _ := app.store.ReadRecentLog(50)
	if !strings.Contains(log, "结果：已验证") || !strings.Contains(log, "新增路由 2 条") || !strings.Contains(log, "默认路由：已完成") {
		t.Errorf("log = %q", log)
	}
	// The manager tab names the adapter behind each interface.
	app.Route.Tab = 1
	tt.Frame()
	for _, want := range []string{"网卡 / 接口", "以太网 (192.168.1.10 [12])", "WLAN (192.168.1.11 [15])", "条 · 读取于"} {
		if !tt.HasText(want) {
			t.Errorf("table tab is missing %q: %v", want, tt.Texts())
		}
	}
}

// TestApplyRouteDriftAsksToConfirm: when the table changed after the preview,
// 执行 runs nothing, shows the plan for the table now, and 确认执行 runs it.
func TestApplyRouteDriftAsksToConfirm(t *testing.T) {
	app, f := routeTestApp(t)
	app.refreshRoutePreview()
	// 10/8 is added by hand after the preview.
	f.active = append(f.active, routing.RouteEntry{Dest: "10.0.0.0", Mask: "255.0.0.0", Gateway: "192.168.1.1", Interface: "192.168.1.10", Metric: "1"})
	app.applyRoute()
	if len(f.commands) != 0 || app.Route.Pending == nil {
		t.Fatalf("commands %v, pending %v", f.commands, app.Route.Pending)
	}
	if !strings.HasPrefix(app.statusText(), "⚠ 路由表与预览时不一致") || app.Route.Err != "" {
		t.Errorf("status = %q, err %q", app.statusText(), app.Route.Err)
	}
	if strings.Join(app.Route.Preview, "|") != "route add 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12|route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1 if 12" || app.Route.Steps[0].Kind != routing.StepExists {
		t.Errorf("pending preview = %v, steps %+v", app.Route.Preview, app.Route.Steps)
	}
	tt := ui.NewTester(app.RouteView, 900, 1100)
	for _, want := range []string{"需重新确认", "路由表与预览时不一致", "放弃变更", "确认执行", "已存在"} {
		if !tt.HasText(want) {
			t.Errorf("view is missing %q: %v", want, tt.Texts())
		}
	}
	// 放弃 goes back to the preview, which now shows the plan for the table as
	// it is; the next 执行 runs that plan without asking again.
	if err := tt.Click("放弃变更"); err != nil {
		t.Fatal(err)
	}
	if app.Route.Pending != nil || !strings.HasPrefix(app.statusText(), "已放弃本次变更") {
		t.Errorf("after 放弃: pending %v, status %q", app.Route.Pending, app.statusText())
	}
	if app.Route.Steps[0].Kind != routing.StepExists || app.Route.PlanStamp == "" {
		t.Errorf("preview after 放弃 = %+v, stamp %q", app.Route.Steps, app.Route.PlanStamp)
	}
	f.commands = nil
	app.applyRoute()
	if app.Route.Last.Status != routing.StatusVerified || app.Route.Pending != nil || app.Route.Err != "" {
		t.Fatalf("status %v, pending %v, err %q", app.Route.Last.Status, app.Route.Pending, app.Route.Err)
	}
	if strings.Join(f.commands, ";") != "route add 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12;route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1 if 12" {
		t.Errorf("commands = %v", f.commands)
	}
	// The default route comes back by hand: drift again, and this time the
	// plan for the table now is confirmed with 确认执行.
	f.active = append(f.active, routing.RouteEntry{Dest: "0.0.0.0", Mask: "0.0.0.0", Gateway: "192.168.1.1", Interface: "192.168.1.10", Metric: "25"})
	app.applyRoute()
	if app.Route.Pending == nil || len(f.commands) != 2 {
		t.Fatalf("precondition: drift expected, pending %v, commands %v", app.Route.Pending, f.commands)
	}
	if app.Route.Steps[2].Kind != routing.StepDeleteDefault {
		t.Errorf("pending steps = %+v", app.Route.Steps)
	}
	f.commands = nil
	app.confirmRouteApply()
	if app.Route.Last.Status != routing.StatusVerified || app.Route.Pending != nil || app.Route.Err != "" {
		t.Fatalf("status %v, pending %v, err %q", app.Route.Last.Status, app.Route.Pending, app.Route.Err)
	}
	if strings.Join(f.commands, ";") != "route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1 if 12" {
		t.Errorf("commands = %v", f.commands)
	}
	tt.Frame()
	if tt.HasText("需重新确认") || tt.HasText("确认执行") {
		t.Errorf("the confirmation is still shown: %v", tt.Texts())
	}
	// Confirming with nothing pending is refused.
	app.confirmRouteApply()
	if !strings.HasPrefix(app.statusText(), "✗ 没有待确认的路由变更") {
		t.Errorf("status = %q", app.statusText())
	}
}

// TestApplyRouteLegacyPreviewConfirmsFirst: without a table the preview is an
// estimate, so the first 执行 reads the table and asks to confirm the checked
// plan instead of running the estimate.
func TestApplyRouteLegacyPreviewConfirmsFirst(t *testing.T) {
	app, f := routeTestApp(t)
	app.computeRoute()
	app.applyRoute()
	if len(f.commands) != 0 || app.Route.Pending == nil || f.reads != 1 {
		t.Fatalf("commands %v, pending %v, reads %d", f.commands, app.Route.Pending, f.reads)
	}
	if app.Route.Last.Status != routing.StatusDrift || len(app.Route.Entries) != 5 {
		t.Errorf("run %v, entries %d", app.Route.Last.Status, len(app.Route.Entries))
	}
	app.confirmRouteApply()
	if app.Route.Last.Status != routing.StatusVerified || len(f.commands) != 3 {
		t.Errorf("after confirm: %v, commands %v", app.Route.Last.Status, f.commands)
	}
}

// TestApplyRouteBlockedAndReadFailed: a plan that cannot aim at its default
// route, or a table that cannot be read, runs nothing and says why.
func TestApplyRouteBlockedAndReadFailed(t *testing.T) {
	app, f := routeTestApp(t)
	app.refreshRoutePreview()
	// The adapter loses its index: the twin default route makes the delete
	// impossible to aim.
	eth := app.currentAdapter()
	eth.Index = 0
	routeTestAdapter(app, eth)
	app.refreshRoutePreview()
	if app.Route.Err == "" || !strings.Contains(app.Route.Err, "接口索引") {
		t.Fatalf("precondition: the preview should be blocked: %q", app.Route.Err)
	}
	f.commands = nil
	app.applyRoute()
	if len(f.commands) != 0 || app.Route.Last.Status != routing.StatusBlocked || !strings.HasPrefix(app.statusText(), "✗ 已停止，未执行任何命令：") {
		t.Errorf("blocked: commands %v, status %q", f.commands, app.statusText())
	}
	// A table that cannot be read.
	app, f = routeTestApp(t)
	app.refreshRoutePreview()
	f.readErrAt[2] = errors.New("route print 退出码 1")
	f.commands = nil
	app.applyRoute()
	if len(f.commands) != 0 || app.Route.Last.Status != routing.StatusReadFailed || !strings.HasPrefix(app.statusText(), "✗ 读取路由表失败：route print 退出码 1") {
		t.Errorf("read failed: commands %v, status %q", f.commands, app.statusText())
	}
	// An invalid plan is refused before anything.
	app, f = routeTestApp(t)
	app.Route.Gateway = ""
	app.applyRoute()
	if !strings.HasPrefix(app.statusText(), "✗ 下一跳网关不能为空") || f.reads != 0 {
		t.Errorf("invalid plan: status %q, reads %d", app.statusText(), f.reads)
	}
}

// TestApplyRouteFailureIsCompensatedAndShown: the second add fails; the first
// is removed again and the result panel says so, with nothing left to undo.
func TestApplyRouteFailureIsCompensatedAndShown(t *testing.T) {
	app, f := routeTestApp(t)
	app.refreshRoutePreview()
	before := append([]routing.RouteEntry(nil), f.active...)
	f.failOnce["route add 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12"] = errors.New("请求的操作需要提升")
	app.applyRoute()
	run := app.Route.Last
	if run.Status != routing.StatusCompensated || !sameRoutes(f.active, before) || app.Route.Undo != nil {
		t.Fatalf("status %v, undo %+v, table restored %v", run.Status, app.Route.Undo, sameRoutes(f.active, before))
	}
	if !strings.Contains(app.statusText(), "已按相反顺序撤销本次全部变更") {
		t.Errorf("status = %q", app.statusText())
	}
	tt := ui.NewTester(app.RouteView, 900, 1100)
	for _, want := range []string{"失败已补偿", "新增 · 失败", "新增 · 已撤销", "撤销 > route delete 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12", "撤销已回读确认", "删除默认路由 · 未执行"} {
		if !tt.HasText(want) {
			t.Errorf("view is missing %q", want)
		}
	}
	if tt.HasText("撤销上次分流") {
		t.Error("nothing is left to undo")
	}
	log, _ := app.store.ReadRecentLog(50)
	if !strings.Contains(log, "结果：失败已补偿") {
		t.Errorf("log = %q", log)
	}
}

// TestUndoLastRoute: 撤销上次分流 asks first, then removes the added routes
// and restores the default route, each read back; the chip goes away.
func TestUndoLastRoute(t *testing.T) {
	app, f := routeTestApp(t)
	app.refreshRoutePreview()
	before := append([]routing.RouteEntry(nil), f.active...)
	app.applyRoute()
	if app.Route.Undo == nil {
		t.Fatal("precondition: nothing to undo")
	}
	app.undoLastRoute()
	if !app.Route.ConfirmUndo || len(f.commands) != 3 {
		t.Fatalf("confirm = %v, commands %v", app.Route.ConfirmUndo, f.commands)
	}
	tt := ui.NewTester(app.RouteView, 900, 1100)
	for _, want := range []string{"撤销上次分流：网卡 [以太网]：删除本次添加的 2 条路由（10.0.0.0/255.0.0.0、172.16.0.0/255.240.0.0）；恢复经 192.168.1.1 的默认路由", "确认撤销", "取消"} {
		if !tt.HasText(want) {
			t.Errorf("view is missing %q", want)
		}
	}
	// 取消 keeps everything; the chip is still there.
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if app.Route.ConfirmUndo || app.Route.Undo == nil {
		t.Fatal("取消 closed the dialog and dropped the record")
	}
	app.undoLastRoute()
	f.commands = nil
	app.undoRouteConfirmed()
	if app.Route.Undo != nil || app.Route.ConfirmUndo || !strings.HasPrefix(app.statusText(), "✓ 已撤销上次分流并回读确认：route delete 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12；route delete 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12；route add 0.0.0.0 mask 0.0.0.0 192.168.1.1 if 12 metric 25") {
		t.Fatalf("undo = %+v, confirm %v, status %q", app.Route.Undo, app.Route.ConfirmUndo, app.statusText())
	}
	if !sameRoutes(f.active, before) {
		t.Errorf("table not restored:\n%v\n%v", before, f.active)
	}
	tt.Frame()
	if tt.HasText("撤销上次分流：") {
		t.Error("the confirmation is still shown")
	}
	// The preview is back to the original plan.
	if len(app.Route.Preview) != 3 || !strings.HasPrefix(app.Route.Preview[0], "route add 10.0.0.0") {
		t.Errorf("preview after undo = %v", app.Route.Preview)
	}
	// With nothing left, the chip reports it.
	app.undoLastRoute()
	if app.Route.ConfirmUndo || !strings.HasPrefix(app.statusText(), "✗ 没有可撤销的分流变更") {
		t.Errorf("status = %q, confirm %v", app.statusText(), app.Route.ConfirmUndo)
	}
}

// TestUndoLastRoutePartialKeepsRest: an undo whose default-route restore
// fails keeps the rest for another try and says what is left.
func TestUndoLastRoutePartialKeepsRest(t *testing.T) {
	app, f := routeTestApp(t)
	app.refreshRoutePreview()
	app.applyRoute()
	f.failOnce["route add 0.0.0.0 mask 0.0.0.0 192.168.1.1 if 12 metric 25"] = errors.New("拒绝访问")
	app.undoRouteConfirmed()
	if app.Route.Undo == nil || app.Route.Undo.RemovedDefault == nil || len(app.Route.Undo.Added) != 0 {
		t.Fatalf("rest = %+v", app.Route.Undo)
	}
	if !strings.Contains(app.statusText(), "撤销中断") || !strings.Contains(app.statusText(), "剩余：恢复默认路由 0.0.0.0/0.0.0.0 经 192.168.1.1 接口 192.168.1.10 未完成") || strings.Contains(app.statusText(), "已生效") {
		t.Errorf("status = %q", app.statusText())
	}
	if app.Route.LastUndo == nil || app.Route.LastUndo.Status != routing.StatusPartial {
		t.Errorf("last undo = %+v", app.Route.LastUndo)
	}
	tt := ui.NewTester(app.RouteView, 900, 1200)
	for _, want := range []string{"上次撤销结果", "部分完成", "恢复默认路由 · 失败", "拒绝访问"} {
		if !tt.HasText(want) {
			t.Errorf("view is missing %q", want)
		}
	}
	// The second try restores it.
	app.undoRouteConfirmed()
	if app.Route.Undo != nil || !hasRoute(f.active, "0.0.0.0", "192.168.1.1", "192.168.1.10") || !strings.HasPrefix(app.statusText(), "✓ 已撤销上次分流") {
		t.Errorf("second undo: rest %+v, table %+v, status %q", app.Route.Undo, f.active, app.statusText())
	}
}

// TestDeleteRouteEntryPrecise: the manager tab's delete names the interface,
// refreshes the table, and refuses a route it cannot tell from a twin.
func TestDeleteRouteEntryPrecise(t *testing.T) {
	app, f := routeTestApp(t)
	app.deleteRouteEntry(f.active[1]) // WLAN's default route
	if strings.Join(f.commands, ";") != "route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1 if 15" {
		t.Fatalf("commands = %v", f.commands)
	}
	if !strings.HasPrefix(app.statusText(), "✓ 已删除并回读确认：route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1 if 15") || len(app.Route.Entries) != 4 {
		t.Errorf("status = %q, entries %d", app.statusText(), len(app.Route.Entries))
	}
	if !hasRoute(f.active, "0.0.0.0", "192.168.1.1", "192.168.1.10") {
		t.Error("以太网's default route was taken too")
	}
	// Without the interface's index a twin cannot be aimed at.
	app, f = routeTestApp(t)
	f.local = nil
	f.commands = nil
	app.deleteRouteEntry(f.active[0])
	if len(f.commands) != 0 || !strings.HasPrefix(app.statusText(), "✗ ") || !strings.Contains(app.statusText(), "无法唯一定位") {
		t.Errorf("twin without index: commands %v, status %q", f.commands, app.statusText())
	}
	// A route that is gone already.
	f.commands = nil
	app.deleteRouteEntry(routing.RouteEntry{Dest: "10.9.0.0", Mask: "255.255.0.0", Gateway: "192.168.1.1", Interface: "192.168.1.10"})
	if len(f.commands) != 0 || !strings.Contains(app.statusText(), "已不存在") {
		t.Errorf("gone: commands %v, status %q", f.commands, app.statusText())
	}
}

// TestRouteSecondaryAddressIsDirectInPreview: a target equal to the network
// of the adapter's additional address gets no route and the badge says so.
func TestRouteSecondaryAddressIsDirectInPreview(t *testing.T) {
	app, f := routeTestApp(t)
	eth := app.currentAdapter()
	eth.IPv4 = []string{"192.168.1.10", "10.20.30.40"}
	eth.Masks = []string{"255.255.255.0", "255.255.0.0"}
	routeTestAdapter(app, eth)
	f.local = append(f.local, routing.LocalAddress{IP: "10.20.30.40", Mask: "255.255.0.0", IfIndex: 12, Adapter: "以太网"})
	app.Route.Targets = []routing.Target{{Net: "10.20.0.0", Mask: "255.255.0.0"}, {Net: "10.0.0.0", Mask: "255.0.0.0"}}
	app.refreshRoutePreview()
	if len(app.Route.Preview) != 2 || !strings.HasPrefix(app.Route.Preview[0], "route add 10.0.0.0") {
		t.Fatalf("preview = %v", app.Route.Preview)
	}
	if app.Route.Steps[0].Kind != routing.StepDirect || !strings.Contains(app.Route.Steps[0].Note, "10.20.30.40") {
		t.Errorf("step 0 = %+v", app.Route.Steps[0])
	}
	tt := ui.NewTester(app.RouteView, 900, 1000)
	if !tt.HasText("直连") || !tt.HasText("与网卡 以太网 的直连网络相同（10.20.30.40 255.255.0.0）") {
		t.Errorf("direct not shown: %v", tt.Texts())
	}
	n := 0
	for _, s := range tt.Texts() {
		if s == "直连 · 跳过添加" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("直连 badges in the target list = %d, want 1", n)
	}
}

// TestLoadRouteTableHeadless: without a window the manager tab's refresh
// reads synchronously through the stand-in and re-checks the preview.
func TestLoadRouteTableHeadless(t *testing.T) {
	app, f := routeTestApp(t)
	app.loadRouteTable()
	if app.Route.Tab != 1 || len(app.Route.Entries) != 5 || !strings.HasPrefix(app.statusText(), "✓ 已读取 IPv4 路由表（共 5 条路由）") || app.Route.Steps == nil {
		t.Errorf("tab %d, entries %d, status %q, steps %v", app.Route.Tab, len(app.Route.Entries), app.statusText(), app.Route.Steps)
	}
	// A failed read is reported and changes nothing.
	f.readErrAt[2] = errors.New("boom")
	app.loadRouteTable()
	if !strings.HasPrefix(app.statusText(), "✗ boom") || len(app.Route.Entries) != 5 {
		t.Errorf("failed read: status %q, entries %d", app.statusText(), len(app.Route.Entries))
	}
}

// TestRouteUndoRecordSurvivesNoChangeRun: a later run that finds everything
// in place does not drop the record of the run before.
func TestRouteUndoRecordSurvivesNoChangeRun(t *testing.T) {
	app, _ := routeTestApp(t)
	app.refreshRoutePreview()
	app.applyRoute()
	if app.Route.Undo == nil {
		t.Fatal("precondition")
	}
	app.applyRoute()
	if app.Route.Last.Status != routing.StatusNoChange || app.Route.Undo == nil || !strings.Contains(app.statusText(), "无需变更") {
		t.Errorf("second run: %v, undo %+v, status %q", app.Route.Last.Status, app.Route.Undo, app.statusText())
	}
}

// TestRouteViewFitsWithResultAndPending keeps the footer on one line with the
// undo chip and the confirm button, and the status bar below it.
func TestRouteViewFitsWithResultAndPending(t *testing.T) {
	app, _ := routeTestApp(t)
	app.refreshRoutePreview()
	app.applyRoute()
	app.Route.Tab = 0
	tt := ui.NewTester(app.RouteView, 720, 1000)
	refresh := bounds(t, tt, "刷新预览")
	undo := bounds(t, tt, "撤销上次分流")
	closeBtn := bounds(t, tt, "关闭")
	if undo.X <= refresh.X || !nearly(centerY(undo), centerY(refresh)) || closeBtn.X <= undo.X || !nearly(centerY(closeBtn), centerY(undo)) {
		t.Errorf("footer out of order: refresh %v undo %v close %v", refresh, undo, closeBtn)
	}
	if closeBtn.X+closeBtn.W > 720 {
		t.Errorf("关闭 ends at %v, past the window edge", closeBtn.X+closeBtn.W)
	}
	if v := bounds(t, tt, "vtest"); v.Y <= closeBtn.Y {
		t.Errorf("status bar %v is not below the footer %v", v, closeBtn)
	}
	// Pending: the primary button is 确认执行, still on the line.
	app.Route.Pending = &routing.Assessment{Steps: app.Route.Steps}
	app.Route.Preview = commandsOf(app.Route.Steps)
	tt.Frame()
	confirm := bounds(t, tt, "确认执行")
	closeBtn = bounds(t, tt, "关闭")
	if closeBtn.X <= confirm.X || !nearly(centerY(confirm), centerY(closeBtn)) {
		t.Errorf("confirm %v close %v", confirm, closeBtn)
	}
}

// TestApplyRouteStopsWhenAdapterChanged: before any write the adapters are
// read live; a re-plugged adapter (new index), an adapter that is gone (its
// index reused by another), a moved address, or a failed read each stop the
// run with nothing written.
func TestApplyRouteStopsWhenAdapterChanged(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		mutate     func(f *fakeRoutes)
	}{
		{"re-plugged, new index", "接口索引已由 12 变为 20", func(f *fakeRoutes) { f.live[0].Index = 20 }},
		{"gone, index reused", "已不存在", func(f *fakeRoutes) {
			f.live[0].GUID = "OTHER"
		}},
		{"address moved", "地址 192.168.1.10 已不在该网卡上", func(f *fakeRoutes) { f.live[0].IPv4 = []string{"192.168.1.99"} }},
		{"adapter read failed", "读取网卡信息失败，未执行任何命令：boom", func(f *fakeRoutes) { f.liveErr = errors.New("boom") }},
	} {
		app, f := routeTestApp(t)
		eth := app.currentAdapter()
		eth.GUID = "ETH-1"
		routeTestAdapter(app, eth)
		f.live[0].GUID = "ETH-1"
		app.refreshRoutePreview()
		tc.mutate(f)
		f.commands = nil
		app.applyRoute()
		run := app.Route.Last
		want := routing.StatusBlocked
		if tc.name == "adapter read failed" {
			want = routing.StatusReadFailed
		}
		if run.Status != want || len(f.commands) != 0 || app.Route.Undo != nil || !strings.Contains(app.statusText(), tc.want) || !strings.Contains(app.statusText(), "未执行任何命令") {
			t.Errorf("%s: status %v, commands %v, undo %v, status %q", tc.name, run.Status, f.commands, app.Route.Undo, app.statusText())
		}
		if app.Route.Preview == nil {
			t.Errorf("%s: the preview was cleared by the identity stop", tc.name)
		}
	}
	// With everything as it was the run goes through.
	app, f := routeTestApp(t)
	eth := app.currentAdapter()
	eth.GUID = "ETH-1"
	routeTestAdapter(app, eth)
	f.live[0].GUID = "ETH-1"
	app.refreshRoutePreview()
	app.applyRoute()
	if app.Route.Last.Status != routing.StatusVerified || len(f.commands) != 3 {
		t.Errorf("unchanged adapter: %v %v", app.Route.Last.Status, f.commands)
	}
}

// TestUndoStopsWhenAdapterChanged: 撤销 reads the adapters live too; a
// changed adapter or a failed read leaves the record and writes nothing.
func TestUndoStopsWhenAdapterChanged(t *testing.T) {
	app, f := routeTestApp(t)
	app.refreshRoutePreview()
	app.applyRoute()
	if app.Route.Undo == nil {
		t.Fatal("precondition")
	}
	f.live[0].Index = 20
	f.commands = nil
	app.undoRouteConfirmed()
	if app.Route.Undo == nil || len(f.commands) != 0 || !strings.Contains(app.statusText(), "身份已变化：接口索引已由 12 变为 20") {
		t.Errorf("changed: undo %v, commands %v, status %q", app.Route.Undo, f.commands, app.statusText())
	}
	f.liveErr = errors.New("boom")
	app.undoRouteConfirmed()
	if app.Route.Undo == nil || len(f.commands) != 0 || !strings.Contains(app.statusText(), "读取网卡信息失败") {
		t.Errorf("unread: undo %v, commands %v, status %q", app.Route.Undo, f.commands, app.statusText())
	}
	// A failed table read before the first undo step writes nothing either.
	f.liveErr = nil
	f.live[0].Index = 12
	f.readErrAt[6] = errors.New("route print 退出码 1") // 1 preview read + 4 run reads so far
	app.undoRouteConfirmed()
	if app.Route.Undo == nil || len(f.commands) != 0 || !strings.HasPrefix(app.statusText(), "✗ 读取路由表失败") {
		t.Errorf("unread table: undo %v, commands %v, status %q", app.Route.Undo, f.commands, app.statusText())
	}
	// Then it goes through.
	app.undoRouteConfirmed()
	if app.Route.Undo != nil || len(f.commands) != 3 || !strings.HasPrefix(app.statusText(), "✓ 已撤销上次分流") {
		t.Errorf("retry: undo %v, commands %v, status %q", app.Route.Undo, f.commands, app.statusText())
	}
}

// TestRouteLogFailureReportedSeparately: a log file that cannot be written
// does not hide the run's outcome; the failure is reported on its own, in
// the status bar and on the screen.
func TestRouteLogFailureReportedSeparately(t *testing.T) {
	app, f := routeTestApp(t)
	// A directory where the log file should be makes every append fail.
	if err := os.MkdirAll(filepath.Join(app.store.Dir, store.LogFile), 0o755); err != nil {
		t.Fatal(err)
	}
	app.refreshRoutePreview()
	app.applyRoute()
	if app.Route.Last.Status != routing.StatusVerified || app.Route.Undo == nil || !strings.HasPrefix(app.statusText(), "✓ 网卡 [以太网] 已执行 3 步并回读验证：") || !strings.Contains(app.statusText(), "；操作日志写入失败：") {
		t.Fatalf("status %q, run %v, undo %v", app.statusText(), app.Route.Last.Status, app.Route.Undo)
	}
	if app.Route.LogErr == nil {
		t.Error("the log failure was swallowed")
	}
	tt := ui.NewTester(app.RouteView, 900, 1200)
	if !tt.HasText("操作日志写入失败（路由变更结果以上方为准）：") || !tt.HasText("已验证") {
		t.Errorf("view: %v", tt.Texts())
	}
	// The undo's log line fails the same way and is reported the same way.
	app.undoRouteConfirmed()
	if app.Route.Undo != nil || !strings.HasPrefix(app.statusText(), "✓ 已撤销上次分流并回读确认：") || !strings.Contains(app.statusText(), "操作日志写入失败") {
		t.Errorf("undo status = %q", app.statusText())
	}
	_ = f
}

// TestApplyRouteResultKeepsNewerPreview: a result that arrives after the
// user changed the plan updates the table, the result and the undo record,
// but not the preview the user is looking at.
func TestApplyRouteResultKeepsNewerPreview(t *testing.T) {
	app, f := routeTestApp(t)
	app.refreshRoutePreview()
	gen := app.Route.previewGen
	f.commands = nil
	plan, targets := app.buildRoutePlan(app.currentAdapter())
	job := routeJob{exe: app.routeExecutor(app.routeLocalAddresses()), live: app.routeLiveAdapters(), plan: plan, targets: targets, stamp: app.Route.PlanStamp}
	run, logErr := app.runRoutePlan(job)
	if run.Status != routing.StatusVerified {
		t.Fatalf("precondition: %v %v", run.Status, run.Err)
	}
	// Meanwhile the user drops a target and adds another: a new preview.
	app.Route.Targets = []routing.Target{{Net: "10.0.0.0", Mask: "255.0.0.0"}, {Net: "192.168.50.0", Mask: "255.255.255.0"}}
	app.computeRoute()
	if app.Route.previewGen == gen {
		t.Fatal("precondition: the preview generation did not move")
	}
	app.applyRouteResult(run, logErr, gen)
	if app.Route.Undo == nil || len(app.Route.Entries) != 6 || !strings.HasPrefix(app.statusText(), "✓ 网卡 [以太网] 已执行 3 步") {
		t.Errorf("undo %v, entries %d, status %q", app.Route.Undo, len(app.Route.Entries), app.statusText())
	}
	if len(app.Route.Steps) != 3 || app.Route.Steps[1].Target.Net != "192.168.50.0" || len(app.Route.Preview) != 3 || !strings.Contains(app.Route.Preview[1], "route add 192.168.50.0") {
		t.Errorf("the newer preview was overwritten: steps %+v, preview %v", app.Route.Steps, app.Route.Preview)
	}
	// A result of the current generation does refresh the preview.
	app.applyRouteResult(run, logErr, app.Route.previewGen)
	if len(app.Route.Steps) != 3 || app.Route.Steps[1].Target.Net != "172.16.0.0" {
		t.Errorf("steps = %+v", app.Route.Steps)
	}
}
