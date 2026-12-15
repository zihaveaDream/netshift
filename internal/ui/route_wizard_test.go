package ui

import (
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/routing"
)

func wizardEth() netcfg.Adapter {
	ad := ovAdapter("{ETH-1}", "以太网", "192.168.1.10", "255.255.255.0", "192.168.1.1", 10, true)
	ad.Description = "PCIe GbE"
	return ad
}

func wizardWLAN() netcfg.Adapter {
	ad := ovAdapter("{WIFI-1}", "WLAN", "192.168.50.20", "255.255.255.0", "192.168.50.1", 40, true)
	ad.Index = 15
	ad.IfType = 71
	ad.Category = netcfg.CategoryWiFi
	ad.Description = "Wi-Fi 6"
	ad.VirtualOrVPN = false
	return ad
}

// wizardTestApp builds an app on two GUID-bearing adapters with an injected
// routing table and command runner. The active table has a default route via
// WLAN only; the Ethernet default is added by tests that opt into removing it.
func wizardTestApp(t *testing.T, withEthernetDefault bool) (*App, *fakeRoutes) {
	t.Helper()
	app := newTestApp(t)
	eth, wlan := wizardEth(), wizardWLAN()
	useAdapters(app, []netcfg.Adapter{eth, wlan})
	app.adapter = "以太网"
	app.adapterGUID = eth.GUID
	app.adapterLabel = eth.Label()
	app.adoptAdapter(eth)

	f := newFakeRoutes()
	f.local = []routing.LocalAddress{
		{IP: "192.168.1.10", Mask: "255.255.255.0", IfIndex: 12, Adapter: "以太网"},
		{IP: "192.168.50.20", Mask: "255.255.255.0", IfIndex: 15, Adapter: "WLAN"},
	}
	f.active = []routing.RouteEntry{
		{Dest: "0.0.0.0", Mask: "0.0.0.0", Gateway: "192.168.50.1", Interface: "192.168.50.20", Metric: "50"},
		{Dest: "192.168.1.0", Mask: "255.255.255.0", Gateway: "在链路上", Interface: "192.168.1.10", Metric: "266"},
		{Dest: "192.168.50.0", Mask: "255.255.255.0", Gateway: "在链路上", Interface: "192.168.50.20", Metric: "306"},
	}
	if withEthernetDefault {
		f.active = append(f.active, routing.RouteEntry{Dest: "0.0.0.0", Mask: "0.0.0.0", Gateway: "192.168.1.1", Interface: "192.168.1.10", Metric: "30"})
	}
	f.live = []netcfg.Adapter{eth, wlan}
	app.Route.run = f.run
	app.Route.readTable = f.read
	app.Route.local = func() []routing.LocalAddress { return f.local }
	app.Route.ifIndex = func(ad netcfg.Adapter) int { return ad.Index }
	app.Route.liveAdapters = func() ([]netcfg.Adapter, error) {
		if f.liveErr != nil {
			return nil, f.liveErr
		}
		return append([]netcfg.Adapter(nil), f.live...), nil
	}
	app.overviewEnsureSettings()
	app.overviewRefreshTable()
	app.prepareRouteWizard()
	return app, f
}

func TestRouteWizardNetworkSourcesAndCustomSelection(t *testing.T) {
	profiles := []model.Profile{
		{Name: "客户现场", Adapter: "以太网", IPv4: []string{"10.20.30.40", "172.16.5.9"}, Masks: []string{"255.255.255.0", "255.255.0.0"}},
		{Name: "重复地址", Adapter: "WLAN", IPv4: []string{"10.20.30.99"}, Masks: []string{"255.255.255.0"}},
		{Name: "自动获取", Adapter: "WLAN", DHCP: true, AddressMode: model.ModeAuto, IPv4: []string{"192.168.9.9"}, Masks: []string{"255.255.255.0"}},
	}
	saved := savedRouteNetworks(profiles)
	if len(saved) != 2 || saved[0].Key() != "10.20.30.0/255.255.255.0" || saved[1].Key() != "172.16.0.0/255.255.0.0" {
		t.Errorf("saved networks = %+v", saved)
	}

	leases := []model.DHCPHistoryEntry{{IP: "192.168.100.7", Mask: "255.255.255.0"}, {IP: "192.168.100.8", Mask: "255.255.255.0"}, {IP: "bad", Mask: "255.255.255.0"}}
	before := model.ConfigState{IPv4: []string{"10.8.0.5"}, Masks: []string{"255.0.0.0"}}
	hist := []*model.AdapterHistory{{
		Adapter: model.AdapterIdentity{GUID: "{ETH-1}", Name: "以太网"},
		Entries: []*model.Snapshot{{
			Before: before,
			After:  &model.ConfigState{IPv4: []string{"172.31.2.3"}, Masks: []string{"255.255.0.0"}},
		}},
	}}
	history := historyRouteNetworks(leases, hist)
	if len(history) != 3 {
		t.Fatalf("history networks = %+v, want 3 deduplicated", history)
	}
	for i, want := range []string{"192.168.100.0/255.255.255.0", "10.0.0.0/255.0.0.0", "172.31.0.0/255.255.0.0"} {
		if history[i].Key() != want {
			t.Errorf("history[%d] = %s, want %s", i, history[i].Key(), want)
		}
	}

	app, _ := wizardTestApp(t, false)
	app.profiles = profiles
	app.Wizard.HistoryNets = history
	app.Wizard.Targets = nil
	// Click a saved network chip and add a custom CIDR through the real view.
	app.Wizard.CustomNet = "10.77.1.9/16"
	tt := ui.NewTester(app.RouteWizardView, 940, 1500)
	if !tt.HasText("已保存网段") || !tt.HasText("历史网段") || !tt.HasText("命名组合") {
		t.Fatalf("wizard sources missing: %v", tt.Texts())
	}
	if err := tt.Click("＋ 10.20.30.0/24"); err != nil {
		t.Fatalf("click saved network: %v", err)
	}
	if len(app.Wizard.Targets) != 1 || app.Wizard.Targets[0].Key() != "10.20.30.0/255.255.255.0" {
		t.Errorf("saved network click = %+v", app.Wizard.Targets)
	}
	if err := tt.Click("添加自定义网段"); err != nil {
		t.Fatalf("click add custom: %v", err)
	}
	if len(app.Wizard.Targets) != 2 || app.Wizard.Targets[1].CIDR() != "10.77.0.0/16" {
		t.Errorf("custom target = %+v", app.Wizard.Targets)
	}
	if app.Wizard.CustomNet != "" {
		t.Errorf("custom field not cleared: %q", app.Wizard.CustomNet)
	}
	// Invalid custom CIDR is rejected and leaves the selection unchanged.
	app.Wizard.CustomNet = "not-a-cidr"
	tt.Frame()
	if err := tt.Click("添加自定义网段"); err != nil {
		t.Fatalf("click add invalid custom: %v", err)
	}
	if len(app.Wizard.Targets) != 2 || app.Wizard.Err == "" {
		t.Errorf("invalid custom accepted: targets=%+v err=%q", app.Wizard.Targets, app.Wizard.Err)
	}
}

func TestRouteWizardNamedComboRoundTripAndGUIDCheck(t *testing.T) {
	app, _ := wizardTestApp(t, false)
	app.Wizard.Targets = []routing.Target{{Net: "10.0.0.0", Mask: "255.0.0.0"}, {Net: "172.16.0.0", Mask: "255.240.0.0"}}
	app.Wizard.Gateway = "192.168.1.1"
	app.Wizard.RemoveDefault = false
	app.Wizard.ComboName = "客户现场分流"
	if err := ui.NewTester(app.RouteWizardView, 940, 1500).Click("另存命名组合"); err != nil {
		t.Fatalf("click save combo: %v", err)
	}
	if app.Wizard.Err != "" {
		t.Fatalf("save combo error = %q", app.Wizard.Err)
	}
	loaded, err := app.store.LoadSettings()
	if err != nil || len(loaded.RouteWizardCombos) != 1 {
		t.Fatalf("settings combos = %+v, %v", loaded.RouteWizardCombos, err)
	}
	c := loaded.RouteWizardCombos[0]
	if c.Name != "客户现场分流" || c.BusinessGUID != "{ETH-1}" || c.InternetGUID != "{WIFI-1}" ||
		c.Gateway != "192.168.1.1" || c.RemoveDefault || len(c.Networks) != 2 {
		t.Errorf("saved combo = %+v", c)
	}
	// Clear the wizard and load the combination back from settings.
	app.Wizard.Targets = nil
	app.Wizard.Gateway = ""
	app.Wizard.BusinessGUID = ""
	app.Wizard.InternetGUID = ""
	app.Wizard.RemoveDefault = true
	app.Wizard.ComboName = ""
	app.overviewReloadSettings()
	app.prepareRouteWizard()
	tt := ui.NewTester(app.RouteWizardView, 940, 1500)
	if !tt.HasText("客户现场分流") || !tt.HasText("10.0.0.0/8、172.16.0.0/12") {
		t.Errorf("combo row missing: %v", tt.Texts())
	}
	if err := tt.Click("载入"); err != nil {
		t.Fatalf("click load combo: %v", err)
	}
	if app.Wizard.BusinessGUID != "{ETH-1}" || app.Wizard.InternetGUID != "{WIFI-1}" ||
		app.Wizard.Gateway != "192.168.1.1" || app.Wizard.RemoveDefault || len(app.Wizard.Targets) != 2 {
		t.Errorf("loaded wizard = %+v", app.Wizard)
	}
	// A rename with the same GUID still loads: identity is the GUID.
	ethRenamed := wizardEth()
	ethRenamed.Name = "以太网-改名"
	useAdapters(app, []netcfg.Adapter{ethRenamed, wizardWLAN()})
	if err := ui.NewTester(app.RouteWizardView, 940, 1500).Click("载入"); err != nil {
		t.Fatalf("click load after rename: %v", err)
	}
	if app.Wizard.Err != "" || app.Wizard.BusinessGUID != "{ETH-1}" {
		t.Errorf("GUID load after rename: err=%q wizard=%+v", app.Wizard.Err, app.Wizard)
	}
	// A missing GUID is refused, never matched by the old adapter name.
	ethOther := wizardEth()
	ethOther.GUID = "{ETH-NEW}"
	useAdapters(app, []netcfg.Adapter{ethOther, wizardWLAN()})
	app.Wizard.Targets = []routing.Target{{Net: "10.9.0.0", Mask: "255.255.0.0"}}
	app.Wizard.BusinessGUID = "{ETH-NEW}"
	app.Wizard.ComboName = "组合"
	app.Wizard.Err = ""
	app.wizardLoadCombo("客户现场分流")
	if !strings.Contains(app.Wizard.Err, "已不存在") || len(app.Wizard.Targets) != 1 || app.Wizard.Targets[0].CIDR() != "10.9.0.0/16" {
		t.Errorf("missing GUID combo loaded or error wrong: err=%q targets=%+v", app.Wizard.Err, app.Wizard.Targets)
	}

	// A failed save leaves the in-memory and on-disk settings unchanged.
	if err := os.Mkdir(app.store.SettingsPath()+".tmp", 0o755); err != nil {
		t.Fatal(err)
	}
	app.Wizard.ComboName = "不会保存"
	before := app.Overview.Settings.Clone()
	app.wizardSaveCombo()
	if app.Wizard.Err == "" || len(app.Overview.Settings.RouteWizardCombos) != len(before.RouteWizardCombos) {
		t.Errorf("failed combo save changed settings: err=%q combos=%+v", app.Wizard.Err, app.Overview.Settings.RouteWizardCombos)
	}
	if _, err := app.store.LoadSettings(); err != nil {
		t.Errorf("settings became unreadable after failed save: %v", err)
	}
}

func TestRouteWizardDefaultKeepsEgressAndUsesB1PlanAndUndo(t *testing.T) {
	app, f := wizardTestApp(t, false)
	if app.Wizard.RemoveDefault {
		t.Fatal("wizard must keep the default route by default")
	}
	if app.Wizard.InternetGUID != "{WIFI-1}" || app.Wizard.BusinessGUID != "{ETH-1}" || app.Wizard.Gateway != "192.168.1.1" {
		t.Fatalf("role defaults = %+v", app.Wizard)
	}
	before, after, impact := app.wizardPredictEgress()
	if before.State != EgressOK || before.AdapterName != "WLAN" || after.State != EgressOK || after.AdapterName != "WLAN" || !strings.Contains(impact, "默认保留") {
		t.Errorf("keep-default impact before=%+v after=%+v note=%q", before, after, impact)
	}
	app.Wizard.Targets = []routing.Target{{Net: "10.0.0.0", Mask: "255.0.0.0"}}
	tt := ui.NewTester(app.RouteWizardView, 940, 900)
	if !tt.HasText("保留现有默认出口") || !tt.HasText("默认保留现有默认出口，不删除任何默认路由") {
		t.Errorf("keep-default text missing: %v", tt.Texts())
	}
	app.wizardPreparePlan()
	if app.Wizard.Step != 1 || app.Wizard.Err != "" || app.Wizard.review.plan.KeepDefault != true || app.Wizard.review.assessment.Fingerprint() == "" {
		t.Fatalf("prepared wizard step=%d err=%q keep=%v stamp=%q routeErr=%q", app.Wizard.Step, app.Wizard.Err, app.Wizard.review.plan.KeepDefault, app.Wizard.review.assessment.Fingerprint(), app.Wizard.Err)
	}
	if len(app.Wizard.review.assessment.Commands()) != 1 || app.Wizard.review.assessment.Commands()[0] != "route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12" {
		t.Fatalf("preview = %v", app.Wizard.review.assessment.Commands())
	}
	tt.Frame()
	if !tt.HasText("核对精确计划") || !tt.HasText("> route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12") || !tt.HasText("保留现有默认出口") {
		t.Errorf("plan step text missing: %v", tt.Texts())
	}
	// Confirm goes through the existing B1 apply path and leaves its undo record.
	app.wizardConfirmApply()
	if app.Wizard.Step != 2 || app.Wizard.Err != "" {
		t.Fatalf("after confirm step=%d err=%q status=%q", app.Wizard.Step, app.Wizard.Err, app.statusText())
	}
	if app.Route.Last == nil || app.Route.Last.Status != routing.StatusVerified {
		t.Fatalf("run = %+v", app.Route.Last)
	}
	if strings.Join(f.commands, "|") != "route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12" {
		t.Errorf("commands = %v", f.commands)
	}
	if app.Route.Undo == nil || len(app.Route.Undo.Added) != 1 || app.Route.Undo.RemovedDefault != nil {
		t.Errorf("undo record = %+v", app.Route.Undo)
	}
	tt.Frame()
	for _, want := range []string{"已验证", "可撤销本次变更", "撤销上次分流"} {
		if !tt.HasText(want) {
			t.Errorf("result step missing %q: %v", want, tt.Texts())
		}
	}
	// The existing B1 undo flow reverses exactly the added route.
	app.undoRouteConfirmed()
	if app.Route.LastUndo == nil || app.Route.LastUndo.Status != routing.StatusVerified || app.Route.Undo != nil {
		t.Errorf("undo result = %+v, undo=%+v", app.Route.LastUndo, app.Route.Undo)
	}
	if len(f.commands) != 2 || !strings.Contains(f.commands[1], "route delete 10.0.0.0 mask 255.0.0.0 192.168.1.1") {
		t.Errorf("undo commands = %v", f.commands)
	}
	if hasRoute(f.active, "10.0.0.0", "192.168.1.1", "192.168.1.10") {
		t.Error("undo left the added route in the fake table")
	}
}

func TestRouteWizardExplicitDeleteDefaultAndUndo(t *testing.T) {
	app, f := wizardTestApp(t, true)
	// Both cards have default routes; Ethernet's effective metric 20+10=30
	// beats WLAN's 10+40=50, so it is the system egress before any change.
	before := app.overviewEgress()
	if before.State != EgressOK || before.AdapterName != "以太网" || before.Effective != 30 {
		t.Fatalf("before egress = %+v", before)
	}
	app.Wizard.RemoveDefault = true
	app.Wizard.Targets = []routing.Target{{Net: "10.0.0.0", Mask: "255.0.0.0"}}
	_, after, impact := app.wizardPredictEgress()
	if after.State != EgressOK || after.AdapterName != "WLAN" || after.Effective != 50 {
		t.Errorf("after predicted egress = %+v", after)
	}
	if !strings.Contains(impact, "删除业务卡") || !strings.Contains(impact, "192.168.1.1") {
		t.Errorf("impact note = %q", impact)
	}
	tt := ui.NewTester(app.RouteWizardView, 940, 900)
	if !tt.HasText("已显式选择删除默认出口") || !tt.HasText("应用后默认出口") {
		t.Errorf("delete-default warning missing: %v", tt.Texts())
	}
	app.wizardPreparePlan()
	if app.Wizard.Err != "" || app.Wizard.review.plan.KeepDefault {
		t.Fatalf("prepared delete plan err=%q keep=%v", app.Wizard.Err, app.Wizard.review.plan.KeepDefault)
	}
	wantAdd := "route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12"
	wantDelete := "route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1 if 12"
	if len(app.Wizard.review.assessment.Commands()) != 2 || app.Wizard.review.assessment.Commands()[0] != wantAdd || app.Wizard.review.assessment.Commands()[1] != wantDelete {
		t.Fatalf("preview = %v", app.Wizard.review.assessment.Commands())
	}
	app.wizardConfirmApply()
	if app.Route.Last == nil || app.Route.Last.Status != routing.StatusVerified {
		t.Fatalf("run = %+v", app.Route.Last)
	}
	if strings.Join(f.commands, "|") != wantAdd+"|"+wantDelete {
		t.Errorf("commands = %v", f.commands)
	}
	if app.Route.Undo == nil || app.Route.Undo.RemovedDefault == nil || app.Route.Undo.RemovedDefault.Gateway != "192.168.1.1" || len(app.Route.Undo.Added) != 1 {
		t.Fatalf("undo = %+v", app.Route.Undo)
	}
	if hasRoute(f.active, "0.0.0.0", "192.168.1.1", "192.168.1.10") {
		t.Error("business default was not deleted")
	}
	if !hasRoute(f.active, "0.0.0.0", "192.168.50.1", "192.168.50.20") {
		t.Error("internet default must not be deleted")
	}
	// Existing B1 undo restores the removed default and removes the added route.
	app.undoRouteConfirmed()
	if app.Route.LastUndo == nil || app.Route.LastUndo.Status != routing.StatusVerified {
		t.Fatalf("undo = %+v", app.Route.LastUndo)
	}
	if !hasRoute(f.active, "0.0.0.0", "192.168.1.1", "192.168.1.10") {
		t.Errorf("undo did not restore the business default; table=%+v", f.active)
	}
	if hasRoute(f.active, "10.0.0.0", "192.168.1.1", "192.168.1.10") {
		t.Error("undo did not remove the added route")
	}
	// A fresh wizard starts with the explicit deletion flag off again.
	app.Wizard = RouteWizardState{}
	app.prepareRouteWizard()
	if app.Wizard.RemoveDefault {
		t.Error("reopened wizard inherited remove-default")
	}
}

func TestRouteWizardSameGatewayDeletesOnlyBusinessDefault(t *testing.T) {
	app := newTestApp(t)
	eth := wizardEth()
	wlan := wizardWLAN()
	// Both cards share the same gateway; only the interface address differs.
	wlan.IPv4 = []string{"192.168.1.20"}
	wlan.Masks = []string{"255.255.255.0"}
	wlan.Gateways = []string{"192.168.1.1"}
	useAdapters(app, []netcfg.Adapter{eth, wlan})
	app.adapter = "以太网"
	app.adapterGUID = eth.GUID
	app.adapterLabel = eth.Label()
	app.adoptAdapter(eth)
	f := newFakeRoutes()
	f.local = []routing.LocalAddress{
		{IP: "192.168.1.10", Mask: "255.255.255.0", IfIndex: 12, Adapter: "以太网"},
		{IP: "192.168.1.20", Mask: "255.255.255.0", IfIndex: 15, Adapter: "WLAN"},
	}
	f.active = []routing.RouteEntry{
		{Dest: "0.0.0.0", Mask: "0.0.0.0", Gateway: "192.168.1.1", Interface: "192.168.1.10", Metric: "30"}, // 20+10=30
		{Dest: "0.0.0.0", Mask: "0.0.0.0", Gateway: "192.168.1.1", Interface: "192.168.1.20", Metric: "45"}, // 5+40=45
	}
	f.live = []netcfg.Adapter{eth, wlan}
	app.Route.run = f.run
	app.Route.readTable = f.read
	app.Route.local = func() []routing.LocalAddress { return f.local }
	app.Route.ifIndex = func(ad netcfg.Adapter) int { return ad.Index }
	app.Route.liveAdapters = func() ([]netcfg.Adapter, error) { return append([]netcfg.Adapter(nil), f.live...), nil }
	app.overviewEnsureSettings()
	app.overviewRefreshTable()
	app.prepareRouteWizard()
	if app.Wizard.BusinessGUID != "{ETH-1}" || app.Wizard.InternetGUID != "{WIFI-1}" {
		t.Fatalf("roles = %+v", app.Wizard)
	}
	before := app.overviewEgress()
	if before.State != EgressOK || before.Effective != 30 {
		t.Fatalf("before = %+v", before)
	}
	app.Wizard.RemoveDefault = true
	app.Wizard.Targets = []routing.Target{{Net: "10.0.0.0", Mask: "255.0.0.0"}}
	_, after, _ := app.wizardPredictEgress()
	if after.State != EgressOK || after.AdapterName != "WLAN" || after.Effective != 45 {
		t.Errorf("after = %+v", after)
	}
	app.wizardPreparePlan()
	if app.Wizard.Err != "" || len(app.Wizard.review.assessment.Commands()) != 2 {
		t.Fatalf("prepare err=%q preview=%v", app.Wizard.Err, app.Wizard.review.assessment.Commands())
	}
	if app.Wizard.review.assessment.Commands()[1] != "route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1 if 12" {
		t.Errorf("delete command = %q", app.Wizard.review.assessment.Commands()[1])
	}
	app.wizardConfirmApply()
	if app.Route.Last == nil || app.Route.Last.Status != routing.StatusVerified {
		t.Fatalf("run = %+v", app.Route.Last)
	}
	if hasRoute(f.active, "0.0.0.0", "192.168.1.1", "192.168.1.10") {
		t.Error("business default still present")
	}
	if !hasRoute(f.active, "0.0.0.0", "192.168.1.1", "192.168.1.20") {
		t.Errorf("same-gateway WLAN default was removed: %+v", f.active)
	}
	app.undoRouteConfirmed()
	if app.Route.LastUndo == nil || app.Route.LastUndo.Status != routing.StatusVerified {
		t.Fatalf("undo = %+v", app.Route.LastUndo)
	}
	if !hasRoute(f.active, "0.0.0.0", "192.168.1.1", "192.168.1.10") || !hasRoute(f.active, "0.0.0.0", "192.168.1.1", "192.168.1.20") {
		t.Errorf("undo left table = %+v", f.active)
	}
}

func TestRouteWizardRoleSelectionAndNarrowLayout(t *testing.T) {
	app, _ := wizardTestApp(t, false)
	eth, wlan := wizardEth(), wizardWLAN()
	app.wizardSetBusinessByChoice(overviewAdapterChoice(wlan))
	if app.Wizard.BusinessGUID != "{WIFI-1}" || app.Wizard.Gateway != "192.168.50.1" {
		t.Errorf("business selection = %+v", app.Wizard)
	}
	app.wizardSetBusinessByChoice(overviewAdapterChoice(eth))
	if app.Wizard.BusinessGUID != "{ETH-1}" || app.Wizard.Gateway != "192.168.1.1" {
		t.Errorf("business selection back = %+v", app.Wizard)
	}
	app.wizardSetInternetByChoice(overviewAdapterChoice(eth))
	if app.Wizard.InternetGUID != "{ETH-1}" {
		t.Errorf("internet selection = %+v", app.Wizard)
	}
	app.wizardSetBusinessByChoice("不存在的网卡")
	if !strings.Contains(app.Wizard.Err, "不在可见网卡列表") {
		t.Errorf("unknown business choice err = %q", app.Wizard.Err)
	}
	// 角色选为同一卡时禁止生成计划，切回两张不同网卡后再测窄屏。
	app.wizardSetInternetByChoice(overviewAdapterChoice(wlan))
	// Narrow layout still builds step 0, plan and result with unique keys.
	app.Wizard.Err = ""
	app.Wizard.Targets = []routing.Target{{Net: "10.0.0.0", Mask: "255.0.0.0"}}
	tt := ui.NewTester(app.RouteWizardView, 760, 620)
	for _, want := range []string{"内网分流向导", "① 选择网卡与网段", "② 核对精确计划", "③ 执行结果", "① 选择互联网卡与业务卡", "② 选择内网业务网段", "③ 命名组合", "下一步：核对精确计划"} {
		if !tt.HasText(want) {
			t.Errorf("narrow wizard step 0 missing %q", want)
		}
	}
	app.wizardPreparePlan()
	tt.Frame()
	for _, want := range []string{"② 核对精确计划", "返回修改", "确认执行"} {
		if !tt.HasText(want) {
			t.Errorf("narrow wizard step 1 missing %q", want)
		}
	}
}

func TestRouteWizardIdentityDriftBlocksBeforeCommands(t *testing.T) {
	app, f := wizardTestApp(t, false)
	app.Wizard.Targets = []routing.Target{{Net: "10.0.0.0", Mask: "255.0.0.0"}}
	app.wizardPreparePlan()
	if app.Wizard.Err != "" || app.Wizard.Step != 1 {
		t.Fatalf("prepare: err=%q step=%d", app.Wizard.Err, app.Wizard.Step)
	}
	// The live adapter's interface index changes after the plan was confirmed.
	changed := wizardEth()
	changed.Index = 99
	f.live = []netcfg.Adapter{changed, wizardWLAN()}
	app.wizardConfirmApply()
	if len(f.commands) != 0 {
		t.Fatalf("commands ran despite identity drift: %v", f.commands)
	}
	if app.Route.Last == nil || app.Route.Last.Status != routing.StatusBlocked || !strings.Contains(app.statusText(), "身份已变化") {
		t.Fatalf("drift result = %+v status=%q", app.Route.Last, app.statusText())
	}
	if app.Route.Undo != nil {
		t.Errorf("drift left an undo record: %+v", app.Route.Undo)
	}
	if app.Wizard.Step != 2 {
		t.Errorf("wizard step = %d, want result step", app.Wizard.Step)
	}
	tt := ui.NewTester(app.RouteWizardView, 940, 900)
	if !tt.HasText("已阻止") || !tt.HasText("身份已变化") {
		t.Errorf("drift result not shown: %v", tt.Texts())
	}
}

func TestRouteWizardRefusesStaleSelectionAndMissingAdapters(t *testing.T) {
	app, f := wizardTestApp(t, false)
	app.Wizard.Targets = []routing.Target{{Net: "10.0.0.0", Mask: "255.0.0.0"}}
	app.wizardPreparePlan()
	if app.Wizard.Err != "" {
		t.Fatal(app.Wizard.Err)
	}
	// Switching the app's adapter after confirmation must stop before B1.
	app.adapter = "WLAN"
	app.adapterGUID = "{WIFI-1}"
	app.wizardConfirmApply()
	if len(f.commands) != 0 || app.Wizard.Step != 1 || !strings.Contains(app.Wizard.Err, "当前选中网卡已变化") {
		t.Errorf("stale selection: commands=%v step=%d err=%q", f.commands, app.Wizard.Step, app.Wizard.Err)
	}
	// A business adapter gone from the visible list is refused.
	app.Wizard.Step = 1
	useAdapters(app, []netcfg.Adapter{wizardWLAN()})
	app.wizardConfirmApply()
	if len(f.commands) != 0 || !strings.Contains(app.Wizard.Err, "已不在可见列表") {
		t.Errorf("missing adapter: commands=%v err=%q", f.commands, app.Wizard.Err)
	}
}
