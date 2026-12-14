package ui

// These are the formal regressions of the joint acceptance cases (2A modes
// through the 2D plan): a profile's modes reach the plan intact, the
// targets separate address, DNS and metric, and the plan owns its mode
// metadata.

import (
	"netshift/internal/configsvc"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"slices"
	"strings"
	"testing"
)

func TestModePlanFromProfileEntry(t *testing.T) {
	app := headlessApp(t)
	ad := appliedEth()
	ad.GUID = "nic-a"
	ad.DNSMode = netcfg.DNSConfig{Mode: model.ModeManual, Servers: ad.DNS}
	useAdapters(app, []netcfg.Adapter{ad})
	app.Apply.live = func() ([]netcfg.Adapter, error) { return []netcfg.Adapter{ad}, nil }
	got := make(chan applyJob, 1)
	app.Apply.confirm = func(j applyJob) { got <- j }
	p := model.Profile{Name: "手动 DNS", AddressMode: model.ModeKeep, DNSMode: model.ModeManual, DNS: []string{"192.0.2.53"}, InterfaceMetric: model.MetricSetting{Mode: model.ModeManual, Value: 56}}
	app.applyProfile(p)
	waitIdle(t, app)
	select {
	case j := <-got:
		r := j.plan.Request
		if r.ResolveAddress() != model.ModeKeep || r.ResolveDNS() != model.ModeManual || !slices.Equal(r.DNS, p.DNS) || r.InterfaceMetric != p.InterfaceMetric || j.plan.Target.Scope&(configsvc.ScopeMode|configsvc.ScopeAddresses|configsvc.ScopeGateways) != 0 {
			t.Errorf("preset lost its scope: address=%s DNS=%s metric=%+v scope=%v", r.ResolveAddress(), r.ResolveDNS(), r.InterfaceMetric, j.plan.Target.Scope)
		}
	default:
		t.Errorf("missing preview: %s", app.statusText())
	}
}

func TestModeTargetsSeparateAddressDNSMetric(t *testing.T) {
	r := netcfg.Request{Adapter: "以太网", DHCP: true, AddressMode: model.ModeAuto, DNSMode: model.ModeManual, DNS: []string{"192.0.2.53"}}
	target := configsvc.FullTarget(r)
	if target.DNSAuto || !slices.Equal(target.DNS, r.DNS) {
		t.Error("manual DNS lost on DHCP")
	}
	r.AddressMode, r.DNSMode = model.ModeKeep, model.ModeKeep
	r.DNS = nil
	target = configsvc.FullTarget(r)
	if target.Scope != 0 {
		t.Errorf("both keep still verify scope %v", target.Scope)
	}
	r.DNSMode = model.ModeManual
	target = configsvc.FullTarget(r)
	if target.DNSAuto || target.Scope != configsvc.ScopeDNS {
		t.Error("manual empty DNS is not automatic")
	}
}

func TestModePlanOwnsModeMetadata(t *testing.T) {
	ad := appliedEth()
	ad.GatewayMetrics = map[string]int{ad.Gateways[0]: 25}
	ad.DNSMode = netcfg.DNSConfig{Mode: model.ModeManual, Servers: []string{"192.0.2.53"}}
	p := configsvc.NewPlan(configsvc.Intent{Adapter: ad}, ad)
	ad.GatewayMetrics[ad.Gateways[0]] = 90
	ad.DNSMode.Servers[0] = "192.0.2.200"
	if p.Live.GatewayMetrics[ad.Gateways[0]] != 25 || p.Live.DNSMode.Servers[0] != "192.0.2.53" {
		t.Error("mode metadata changed after preview")
	}
}

// TestModeKeptProfileAndGuardsDoNotLeakTasks covers the both-kept profile
// (nothing read or written), and the real write entries refusing while the
// first load runs or after Shutdown without leaving a scheduler task behind.
func TestModeKeptProfileAndGuardsDoNotLeakTasks(t *testing.T) {
	app := headlessApp(t)
	reads, writes := 0, 0
	app.Apply.exec = &configsvc.Executor{
		Read:  func() ([]netcfg.Adapter, error) { reads++; return []netcfg.Adapter{appliedEth()}, nil },
		Write: func(netcfg.Request) ([]string, error) { writes++; return nil, nil },
	}
	app.applyProfile(model.Profile{Name: "全保持", AddressMode: model.ModeKeep, DNSMode: model.ModeKeep,
		InterfaceMetric: model.MetricSetting{Mode: model.ModeKeep}})
	waitIdle(t, app)
	if reads != 0 || writes != 0 || app.Apply.tasks.Count() != 0 || !strings.Contains(app.statusText(), "没有需要应用的字段") {
		t.Fatalf("both kept profile: reads=%d writes=%d tasks=%d status=%q", reads, writes, app.Apply.tasks.Count(), app.statusText())
	}

	ad := appliedEth()
	req := netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.20"}, Masks: []string{"255.255.255.0"}, DNS: []string{"223.5.5.5"}}
	plan := configsvc.NewPlan(configsvc.Intent{Source: "表单", Adapter: ad, Target: configsvc.FullTarget(req), Request: req, Write: configsvc.WriteFull}, ad)
	if err := plan.Validate(); err != nil {
		t.Fatal(err)
	}
	app.Loading = true
	app.submitPlan(applyJob{plan: plan})
	if app.Apply.tasks.Count() != 0 || writes != 0 || !strings.Contains(app.statusText(), "尚未加载") {
		t.Fatalf("submit while loading: tasks=%d writes=%d status=%q", app.Apply.tasks.Count(), writes, app.statusText())
	}
	app.runPlan(applyJob{plan: plan})
	if app.Apply.tasks.Count() != 0 || writes != 0 || !strings.Contains(app.statusText(), "尚未加载") {
		t.Fatalf("run while loading: tasks=%d writes=%d status=%q", app.Apply.tasks.Count(), writes, app.statusText())
	}
	app.Loading = false
	app.Shutdown()
	app.submitPlan(applyJob{plan: plan})
	app.runPlan(applyJob{plan: plan})
	if app.Apply.tasks.Count() != 0 || writes != 0 {
		t.Fatalf("after Shutdown: tasks=%d writes=%d", app.Apply.tasks.Count(), writes)
	}
	dropped := false
	app.deliver(func() { t.Error("terminal delivery ran after Shutdown") }, func() { dropped = true })
	if !dropped {
		t.Error("terminal delivery after Shutdown did not drop")
	}
}

// TestModeDHCPUnverifiedRestDoesNotLogOrCount covers a DHCP profile whose
// manual DNS target is not confirmed after the switch: even with the lease
// acquired the outcome is not a success, so nothing is logged, counted or
// recorded in the DHCP history.
func TestModeDHCPUnverifiedRestDoesNotLogOrCount(t *testing.T) {
	fastWaits(t)
	app := newTestApp(t)
	old := staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, nil, nil)
	useAdapters(app, []netcfg.Adapter{old})
	app.profiles = []model.Profile{{Name: "DHCP手动DNS", Adapter: "以太网", DHCP: true, AddressMode: model.ModeAuto, DNSMode: model.ModeManual}}
	// The post-switch sample is DHCP with automatic DNS, not the manual
	// source the profile asked for.
	f := &fakeSystem{}
	f.installWrite(t, app, old, leaseEth("192.168.1.33"))
	app.applyProfile(app.profiles[0])
	waitIdle(t, app)
	got := app.statusText()
	if strings.HasPrefix(got, "✓") || !strings.Contains(got, "DNS") || !strings.Contains(got, "未记录日志") ||
		logExists(app) || app.profiles[0].Usage != 0 {
		t.Errorf("unverified DHCP rest: status=%q log=%v usage=%d", got, logExists(app), app.profiles[0].Usage)
	}
	for _, e := range app.dhcpHistory.Entries {
		if e.Source != "自动检测" {
			t.Errorf("unverified DHCP rest recorded as applied: %+v", e)
		}
	}
}

// TestModePageBlankSlotsDoNotWriteEmptyLines covers clearing address/gateway
// rows while keeping their empty table slots: the request, target and
// commands carry only the filled rows, and an all-blank IP tab submits no plan.
func TestModePageBlankSlotsDoNotWriteEmptyLines(t *testing.T) {
	old := staticEth([]string{"192.168.1.20"}, []string{"255.255.255.0"}, []string{"192.168.1.254"}, []string{"223.5.5.5"})
	app := newTestApp(t)
	useAdapters(app, []netcfg.Adapter{old})
	f := &fakeSystem{}
	f.install(t, app, old)
	got := make(chan applyJob, 2)
	app.Apply.confirm = func(j applyJob) { got <- j }
	app.Adv.Tab = 0
	app.Adv.IPs = []AddressRow{{Value: "", Mask: "255.255.255.0"}, {Value: "192.168.1.10", Mask: "255.255.255.0"}, {}}
	app.Adv.GWs = []AddressRow{{Value: "", Metric: "5"}, {Value: "192.168.1.1"}}
	app.applyCurrentPage(app.currentAdapter())
	waitIdle(t, app)
	select {
	case j := <-got:
		r := j.plan.Request
		if j.plan.Write != configsvc.WriteAddresses || len(r.IPv4) != 1 || r.IPv4[0] != "192.168.1.10" ||
			len(r.Gateways) != 1 || r.Gateways[0].Addr != "192.168.1.1" || len(j.plan.Target.IPv4) != 1 {
			t.Fatalf("blank IP slots reached the plan: %+v target=%+v", r, j.plan.Target)
		}
		cmds, err := netcfg.AddressCommands(r)
		if err != nil || len(cmds) != 1 || strings.Contains(cmds[0], "static  ") {
			t.Fatalf("blank IP slot wrote a line: %v %v", cmds, err)
		}
	default:
		t.Fatalf("missing IP page preview: %s", app.statusText())
	}
	app.Adv.Tab = 1
	app.Adv.GWs = []AddressRow{{Value: ""}, {Value: "192.168.1.1", Metric: "3"}}
	app.applyCurrentPage(app.currentAdapter())
	waitIdle(t, app)
	select {
	case j := <-got:
		r := j.plan.Request
		if j.plan.Write != configsvc.WriteGateways || len(r.Gateways) != 1 || r.Gateways[0].Metric != 3 ||
			len(j.plan.Target.Gateways) != 1 {
			t.Fatalf("blank gateway slot reached the plan: %+v", r)
		}
	default:
		t.Fatalf("missing gateway page preview: %s", app.statusText())
	}
	app.Adv.Tab = 0
	app.Adv.IPs = []AddressRow{{Value: "", Mask: "255.255.255.0"}}
	app.Adv.GWs = nil
	app.applyCurrentPage(app.currentAdapter())
	waitIdle(t, app)
	if len(got) != 0 || !strings.Contains(app.statusText(), "没有有效条目") {
		t.Fatalf("all-blank IP page submitted: queued=%d status=%q", len(got), app.statusText())
	}
}
