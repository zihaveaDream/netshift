package configsvc

import (
	"context"
	"strings"
	"testing"
	"time"

	"netshift/internal/model"
	"netshift/internal/netcfg"
)

// TestModeDNSSourceAndManualEmpty covers the DNS source readings and the rule
// that a manual empty list stays manual: unknown source is unverified, a known
// wrong source is a difference, and the command for manual empty is not DHCP.
func TestModeDNSSourceAndManualEmpty(t *testing.T) {
	req := netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"},
		DNS: []string{"223.5.5.5"}}
	target := FullTarget(req)
	live := staticSample("192.168.1.10", "255.255.255.0", nil, []string{"223.5.5.5"})
	live.DNSMode = netcfg.DNSConfig{} // unread source
	d := Compare(target, live)
	src := itemByField(d, FieldDNSSource)
	if len(src) != 1 || src[0].State != StateUnknown || src[0].Target != "手动" || src[0].Actual != "未知" {
		t.Fatalf("manual DNS with unread source = %+v", src)
	}
	plan := NewPlan(intentOf(WriteFull, req, live), live)
	if plan.NothingToDo || plan.Validate() != nil {
		t.Fatalf("unread source plan = %+v %v", plan, plan.Validate())
	}
	res := Wait(context.Background(), target, (&scriptedReadback{samples: []netcfg.Adapter{live}}).read, Options{Interval: time.Millisecond})
	if res.Status.Success() || res.Status != StatusPartialVerified || len(res.Unverified()) != 1 {
		t.Fatalf("unread source wait = %+v", res)
	}

	auto := live
	auto.DNSMode = netcfg.DNSConfig{Mode: model.ModeAuto, Servers: live.DNS}
	d = Compare(target, auto)
	src = itemByField(d, FieldDNSSource)
	if len(src) != 1 || src[0].State != StateDiffer ||
		!strings.Contains(d.Differences(), "DNS 来源 目标 手动，当前 自动 (DHCP)") {
		t.Fatalf("wrong manual source = %+v / %s", src, d.Differences())
	}

	manual := live
	manual.DNSMode = netcfg.DNSConfig{Mode: model.ModeManual, Servers: []string{"223.5.5.5"}}
	plan = NewPlan(intentOf(WriteFull, req, manual), manual)
	if !plan.NothingToDo || plan.Validate() != nil {
		t.Fatalf("known manual source = %+v %v", plan, plan.Validate())
	}

	// An explicit manual empty list is static-with-no-server, never DHCP.
	emptyReq := netcfg.Request{Adapter: "以太网", AddressMode: model.ModeKeep, DNSMode: model.ModeManual,
		InterfaceMetric: model.MetricSetting{Mode: model.ModeKeep}}
	emptyTarget := FullTarget(emptyReq)
	if emptyTarget.DNSAuto || emptyTarget.DNSMode != ModeManual || emptyTarget.Scope != ScopeDNS {
		t.Fatalf("manual empty target = %+v", emptyTarget)
	}
	cmds, err := netcfg.Commands(emptyReq)
	if err != nil || len(cmds) != 1 || !strings.Contains(cmds[0], "source=static") || strings.Contains(cmds[0], "source=dhcp") {
		t.Fatalf("manual empty commands = %v, %v", cmds, err)
	}
	emptyLive := live
	emptyLive.DNS = nil
	emptyLive.DNSMode = netcfg.DNSConfig{Mode: model.ModeManual}
	if d := Compare(emptyTarget, emptyLive); !d.AllMatch() || d.HasChanges() {
		t.Fatalf("manual empty match = %+v", d)
	}
	if p := NewPlan(intentOf(WriteFull, emptyReq, emptyLive), emptyLive); !p.NothingToDo || p.Validate() != nil {
		t.Fatalf("manual empty plan = %+v %v", p, p.Validate())
	}
	emptyAuto := emptyLive
	emptyAuto.DNSMode = netcfg.DNSConfig{Mode: model.ModeAuto}
	if d := Compare(emptyTarget, emptyAuto); d.AllMatch() ||
		!strings.Contains(d.Differences(), "DNS 来源 目标 手动，当前 自动 (DHCP)") {
		t.Fatalf("manual empty vs automatic = %s", d.Differences())
	}
}

// TestModeMetricAndGatewayReadings covers InterfaceMetric's Unknown/Yes/No
// readings, gateway metrics with a known 0 vs a missing key, and Drift
// noticing in-scope metric/DNS changes while ignoring unread sample fields.
func TestModeMetricAndGatewayReadings(t *testing.T) {
	adapter := "以太网"
	metricReq := netcfg.Request{Adapter: adapter, AddressMode: model.ModeKeep, DNSMode: model.ModeKeep,
		InterfaceMetric: model.MetricSetting{Mode: model.ModeManual, Value: 25}}
	metricTarget := FullTarget(metricReq)
	if metricTarget.Scope != ScopeMetric {
		t.Fatalf("metric target scope = %v", metricTarget.Scope)
	}
	mlive := liveAdapter(adapter, false, nil, nil, nil, nil)

	mlive.InterfaceMetric = netcfg.InterfaceMetric{Read: true, Value: 25, Automatic: netcfg.Unknown}
	d := Compare(metricTarget, mlive)
	if it := itemByField(d, FieldMetric); len(it) != 1 || it[0].State != StateUnknown {
		t.Fatalf("unknown automatic flag = %+v", it)
	}
	if NewPlan(intentOf(WriteFull, metricReq, mlive), mlive).NothingToDo {
		t.Error("unknown automatic flag counted as satisfied")
	}
	mlive.InterfaceMetric.Automatic = netcfg.Yes
	if it := itemByField(Compare(metricTarget, mlive), FieldMetric); it[0].State != StateDiffer {
		t.Fatalf("manual target with automatic reading = %+v", it)
	}
	mlive.InterfaceMetric.Automatic = netcfg.No
	if d := Compare(metricTarget, mlive); !d.AllMatch() {
		t.Fatalf("manual target with manual reading = %+v", d.Items)
	}

	autoReq := metricReq
	autoReq.InterfaceMetric = model.MetricSetting{Mode: model.ModeAuto}
	autoTarget := FullTarget(autoReq)
	mlive.InterfaceMetric.Automatic = netcfg.Yes
	if d := Compare(autoTarget, mlive); !d.AllMatch() {
		t.Fatalf("automatic target with automatic reading = %+v", d.Items)
	}
	mlive.InterfaceMetric.Automatic = netcfg.No
	if it := itemByField(Compare(autoTarget, mlive), FieldMetric); it[0].State != StateDiffer {
		t.Fatalf("automatic target with manual reading = %+v", it)
	}
	mlive.InterfaceMetric.Automatic = netcfg.Unknown
	if it := itemByField(Compare(autoTarget, mlive), FieldMetric); it[0].State != StateUnknown {
		t.Fatalf("automatic target with unknown flag = %+v", it)
	}
	mlive.InterfaceMetric = netcfg.InterfaceMetric{}
	if it := itemByField(Compare(metricTarget, mlive), FieldMetric); it[0].State != StateUnknown {
		t.Fatalf("unread interface metric = %+v", it)
	}

	// Gateway metrics: a key with 0 is known (and differs from 5), a missing
	// key is unknown.
	gwReq := netcfg.Request{Adapter: adapter, Gateways: []model.Gateway{{Addr: "192.168.1.1", Metric: 5}}}
	gwTarget := GatewayTarget(adapter, gwReq.Gateways)
	gwLive := liveAdapter(adapter, false, nil, nil, []string{"192.168.1.1"}, nil)
	if it := itemByField(Compare(gwTarget, gwLive), FieldGatewayMetric); len(it) != 1 || it[0].State != StateUnknown {
		t.Fatalf("missing gateway metric key = %+v", it)
	}
	gwLive.GatewayMetrics = map[string]int{"192.168.1.1": 0}
	d = Compare(gwTarget, gwLive)
	if it := itemByField(d, FieldGatewayMetric); len(it) != 1 || it[0].State != StateDiffer || it[0].Actual != "0" {
		t.Fatalf("zero gateway metric = %+v", it)
	}
	if !strings.Contains(d.Differences(), "网关跃点数 目标 192.168.1.1|5，当前 0") {
		t.Fatalf("zero gateway metric difference = %q", d.Differences())
	}
	gwLive.GatewayMetrics = map[string]int{"192.168.1.1": 5}
	if p := NewPlan(intentOf(WriteGateways, gwReq, gwLive), gwLive); !p.NothingToDo || p.Validate() != nil {
		t.Fatalf("matching gateway metric = %+v %v", p, p.Validate())
	}

	// Drift: a sample reading that changed in scope drifts; a reading the
	// sample did not carry is not compared.
	var gwPlan Plan
	gwLive.GatewayMetrics = map[string]int{"192.168.1.1": 0}
	gwPlan = NewPlan(intentOf(WriteGateways, gwReq, gwLive), gwLive)
	drifted := gwLive
	drifted.GatewayMetrics = map[string]int{"192.168.1.1": 5}
	if drift := gwPlan.Drift(drifted); !strings.Contains(drift, "网关跃点数 目标 192.168.1.1|0，当前 5") {
		t.Errorf("gateway metric drift = %q", drift)
	}
	if drift := gwPlan.Drift(gwLive); drift != "" {
		t.Errorf("unchanged gateway metric drifted: %q", drift)
	}

	mlive.InterfaceMetric = netcfg.InterfaceMetric{Read: true, Value: 25, Automatic: netcfg.No}
	metricPlan := NewPlan(intentOf(WriteFull, metricReq, mlive), mlive)
	if drift := metricPlan.Drift(mlive); drift != "" {
		t.Errorf("unchanged metric drifted: %q", drift)
	}
	metricDrift := mlive
	metricDrift.InterfaceMetric = netcfg.InterfaceMetric{Read: true, Value: 30, Automatic: netcfg.No}
	if drift := metricPlan.Drift(metricDrift); !strings.Contains(drift, "跃点数 目标 手动 25，当前 手动 30") {
		t.Errorf("metric value drift = %q", drift)
	}
	metricDrift.InterfaceMetric = netcfg.InterfaceMetric{Read: true, Value: 25, Automatic: netcfg.Yes}
	if drift := metricPlan.Drift(metricDrift); !strings.Contains(drift, "跃点数 目标 手动 25，当前 自动 (25)") {
		t.Errorf("metric source drift = %q", drift)
	}

	dnsReq := netcfg.Request{Adapter: adapter, IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"},
		DNS: []string{"223.5.5.5"}}
	dnsLive := staticSample("192.168.1.10", "255.255.255.0", nil, []string{"223.5.5.5"})
	dnsLive.DNSMode = netcfg.DNSConfig{Mode: model.ModeManual, Servers: []string{"223.5.5.5"}}
	dnsPlan := NewPlan(intentOf(WriteFull, dnsReq, dnsLive), dnsLive)
	if drift := dnsPlan.Drift(dnsLive); drift != "" {
		t.Errorf("unchanged DNS drifted: %q", drift)
	}
	dnsDrift := dnsLive
	dnsDrift.DNSMode = netcfg.DNSConfig{Mode: model.ModeAuto, Servers: []string{"223.5.5.5"}}
	if drift := dnsPlan.Drift(dnsDrift); !strings.Contains(drift, "DNS 来源 目标 手动，当前 自动 (DHCP)") {
		t.Errorf("DNS source drift = %q", drift)
	}
	// The preview sample did not carry the source: a source that becomes
	// readable later with the same list is not a drift.
	unknownSample := dnsLive
	unknownSample.DNSMode = netcfg.DNSConfig{}
	unknownPlan := NewPlan(intentOf(WriteFull, dnsReq, unknownSample), unknownSample)
	if drift := unknownPlan.Drift(dnsDrift); drift != "" {
		t.Errorf("source unread at preview should not drift: %q", drift)
	}
	listDrift := unknownSample
	listDrift.DNS = []string{"114.114.114.114"}
	if drift := unknownPlan.Drift(listDrift); !strings.Contains(drift, "DNS 目标 223.5.5.5，当前 114.114.114.114") {
		t.Errorf("DNS list drift = %q", drift)
	}
}

// TestModeEmptyAndInvalidPlansExecuteNothing covers the both-kept empty scope
// (nothing read, snapshotted or written) and a syntactically invalid plan
// (refused before any read, snapshot or partial write).
func TestModeEmptyAndInvalidPlansExecuteNothing(t *testing.T) {
	live := staticSample("192.168.1.20", "255.255.255.0", []string{"192.168.1.254"}, nil)
	live.GUID = "abc"
	keepReq := netcfg.Request{Adapter: "以太网", AddressMode: model.ModeKeep, DNSMode: model.ModeKeep,
		InterfaceMetric: model.MetricSetting{Mode: model.ModeKeep}}
	keepPlan := NewPlan(intentOf(WriteFull, keepReq, live), live)
	if !keepPlan.Empty || keepPlan.NothingToDo || keepPlan.Target.Scope != 0 || keepPlan.Validate() != nil {
		t.Fatalf("both kept plan = %+v %v", keepPlan, keepPlan.Validate())
	}
	f := &fakeExecutor{}
	o := Execute(context.Background(), keepPlan, f.exec(), fastOpts())
	if !o.Empty || o.Written || o.Blocked || f.reads != 0 || len(f.requests) != 0 || f.snapshots != 0 ||
		!strings.Contains(o.Summary(), "没有需要应用的字段") {
		t.Fatalf("empty execution = %+v reads=%d writes=%d snaps=%d", o, f.reads, len(f.requests), f.snapshots)
	}

	badReq := netcfg.Request{Adapter: "以太网", AddressMode: model.ModeManual, DNSMode: model.ModeKeep,
		InterfaceMetric: model.MetricSetting{Mode: model.ModeKeep}, IPv4: []string{"999.1.1.1"}, Masks: []string{"255.255.255.0"}}
	badPlan := NewPlan(intentOf(WriteFull, badReq, live), live)
	if err := badPlan.Validate(); err == nil || !strings.Contains(err.Error(), "写入命令无效") {
		t.Fatalf("invalid syntax validate = %v", err)
	}
	f = &fakeExecutor{}
	o = Execute(context.Background(), badPlan, f.exec(), fastOpts())
	if !o.Blocked || o.Written || f.reads != 0 || f.snapshots != 0 || len(f.requests) != 0 ||
		!strings.Contains(o.Err.Error(), "计划无效") {
		t.Fatalf("invalid syntax execution = %+v reads=%d writes=%d snaps=%d", o, f.reads, len(f.requests), f.snapshots)
	}
}

func TestReadbackPreservesOtherAdapters(t *testing.T) {
	old := staticSample("192.0.2.7", "255.255.255.0", nil, []string{"192.0.2.53"})
	old.GUID = "primary"
	other := old
	other.Name, other.GUID = "WLAN", "other"
	for _, dhcp := range []bool{false, true} {
		r := netcfg.Request{Adapter: old.Name, AddressMode: model.ModeManual, DNSMode: model.ModeKeep,
			IPv4: []string{"192.0.2.8"}, Masks: old.Masks}
		if dhcp {
			r.AddressMode, r.DHCP, r.IPv4, r.Masks = model.ModeAuto, true, nil, nil
		}
		next := old
		next.DHCP, next.IPv4 = dhcp, []string{"192.0.2.8"}
		f := &fakeExecutor{samples: func(n int) ([]netcfg.Adapter, error) {
			if n == 1 {
				return []netcfg.Adapter{old, other}, nil
			}
			return []netcfg.Adapter{next, other}, nil
		}}
		o := Execute(context.Background(), NewPlan(intentOf(WriteFull, r, old), old), f.exec(), fastOpts())
		list := o.Result.List
		if dhcp {
			list = o.Lease.List
		}
		if !o.Success() || len(list) != 2 || list[1].GUID != other.GUID {
			t.Errorf("DHCP=%v: success=%v, visible adapters after verification=%d", dhcp, o.Success(), len(list))
		}
	}
}

// TestModeDHCPVerifiesDNSAndMetricBesideTheSwitch covers a DHCP write with
// manual DNS and a manual interface metric: success requires both the switch
// and the DNS/metric read-back; wrong, unread or mismatching values are not a
// success however Switched the lease is.
func TestModeDHCPVerifiesDNSAndMetricBesideTheSwitch(t *testing.T) {
	old := staticSample("192.168.1.20", "255.255.255.0", nil, nil)
	old.GUID = "abc"
	req := netcfg.Request{Adapter: "以太网", DHCP: true, AddressMode: model.ModeAuto, DNSMode: model.ModeManual,
		DNS: []string{"192.0.2.53"}, InterfaceMetric: model.MetricSetting{Mode: model.ModeManual, Value: 25}}
	in := intentOf(WriteFull, req, old)
	in.PrevStatic = "192.168.1.20"
	plan := NewPlan(in, old)
	if err := plan.Validate(); err != nil {
		t.Fatalf("plan validate = %v", err)
	}
	after := leaseSample("以太网", true, true, "192.168.1.33")
	after.GUID = "abc"
	after.DNS = []string{"192.0.2.53"}
	after.DNSMode = netcfg.DNSConfig{Mode: model.ModeManual, Servers: []string{"192.0.2.53"}}
	after.InterfaceMetric = netcfg.InterfaceMetric{Read: true, Value: 25, Automatic: netcfg.No}
	run := func(a netcfg.Adapter) Outcome {
		reads := 0
		f := &fakeExecutor{samples: func(int) ([]netcfg.Adapter, error) {
			reads++
			if reads == 1 {
				return []netcfg.Adapter{old}, nil
			}
			return []netcfg.Adapter{a}, nil
		}}
		opts := fastOpts()
		opts.LeaseFirstDelay = 0
		opts.LeaseTimeout = 35 * time.Millisecond
		opts.StaticTimeout = 25 * time.Millisecond
		opts.LeaseInterval = 2 * time.Millisecond
		opts.Interval = 2 * time.Millisecond
		return Execute(context.Background(), plan, f.exec(), opts)
	}
	o := run(after)
	if !o.Success() || o.Result.Status != StatusVerified ||
		!strings.Contains(o.Summary(), "跃点数 手动 25") || !strings.Contains(o.Summary(), "DNS 192.0.2.53") {
		t.Fatalf("verified DHCP rest = %+v summary=%q", o, o.Summary())
	}
	for name, variant := range map[string]netcfg.Adapter{
		"wrong DNS list": func() netcfg.Adapter {
			a := after
			a.DNS = []string{"192.0.2.54"}
			return a
		}(),
		"wrong DNS source": func() netcfg.Adapter {
			a := after
			a.DNSMode = netcfg.DNSConfig{Mode: model.ModeAuto, Servers: a.DNS}
			return a
		}(),
		"unread DNS source": func() netcfg.Adapter {
			a := after
			a.DNSMode = netcfg.DNSConfig{}
			return a
		}(),
		"wrong metric": func() netcfg.Adapter {
			a := after
			a.InterfaceMetric = netcfg.InterfaceMetric{Read: true, Value: 25, Automatic: netcfg.Yes}
			return a
		}(),
		"unread metric": func() netcfg.Adapter {
			a := after
			a.InterfaceMetric = netcfg.InterfaceMetric{}
			return a
		}(),
	} {
		o := run(variant)
		if o.Success() || o.Result.Status.Success() || !o.Lease.Switched {
			t.Errorf("%s: success=%v lease=%+v result=%+v", name, o.Success(), o.Lease, o.Result)
		}
	}
}
