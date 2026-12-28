package configsvc

import (
	"context"
	"errors"
	"strings"
	"testing"

	"netshift/internal/model"
	"netshift/internal/netcfg"
)

// TestPlanOwnsItsInputs checks the deep copy: whatever the caller does to
// its request, target, adapter, profile, metric, gateway metrics or DNS
// servers after NewPlan, the plan writes and verifies what it froze.
func TestPlanOwnsItsInputs(t *testing.T) {
	live := staticSample("192.0.2.7", "255.255.255.0", []string{"192.0.2.1"}, []string{"192.0.2.53"})
	live.GUID, live.Index = "original", 5
	req := netcfg.Request{Adapter: "以太网", IPv4: []string{"192.0.2.10"}, Masks: []string{"255.255.255.0"},
		Gateways: []model.Gateway{{Addr: "192.0.2.1"}}, DNS: []string{"192.0.2.53"}}
	req.InterfaceMetric = model.MetricSetting{Mode: model.ModeManual, Value: 10}
	live.GatewayMetrics = map[string]int{"192.0.2.1": 25}
	live.DNSMode = netcfg.DNSConfig{Mode: model.ModeManual, Servers: []string{"192.0.2.53"}}
	in := Intent{Adapter: live, Target: FullTarget(req), Request: req, Write: WriteFull, Source: "表单",
		Profile: model.Profile{Name: "模拟", IPv4: []string{"192.0.2.10"}, DNS: []string{"a"}}}
	p := NewPlan(in, live)
	// Mutate every input the caller still holds.
	in.Request.IPv4[0] = "192.0.2.234"
	in.Request.Gateways[0].Addr = "192.0.2.254"
	in.Request.DNS[0] = "192.0.2.99"
	in.Target.IPv4[0] = "192.0.2.235"
	in.Target.DNS[0] = "192.0.2.98"
	in.Adapter.IPv4[0] = "192.0.2.236"
	in.Profile.IPv4[0] = "192.0.2.237"
	in.Profile.DNS[0] = "b"
	req.InterfaceMetric.Value = 20
	live.IPv4[0] = "192.0.2.238"
	live.Gateways[0] = "192.0.2.253"
	live.GatewayMetrics["192.0.2.1"] = 90
	live.DNSMode.Servers[0] = "192.0.2.200"
	in.Target.Metric.Value = 30
	if p.Request.IPv4[0] != "192.0.2.10" || p.Request.Gateways[0].Addr != "192.0.2.1" || p.Request.DNS[0] != "192.0.2.53" {
		t.Errorf("request = %+v", p.Request)
	}
	if p.Target.IPv4[0] != "192.0.2.10" || p.Target.DNS[0] != "192.0.2.53" || p.Request.IPv4[0] != p.Target.IPv4[0] {
		t.Errorf("target = %+v", p.Target)
	}
	if p.Identity.IPs[0] != "192.0.2.7" || p.Live.IPv4[0] != "192.0.2.7" || p.Live.Gateways[0] != "192.0.2.1" {
		t.Errorf("identity/live = %+v / %+v", p.Identity, p.Live)
	}
	if p.Profile.IPv4[0] != "192.0.2.10" || p.Profile.DNS[0] != "a" || p.Request.InterfaceMetric.Value != 10 || p.Target.Metric.Value != 10 || p.Target.Scope&ScopeMetric == 0 {
		t.Errorf("profile = %+v request metric = %+v target = %+v", p.Profile, p.Request.InterfaceMetric, p.Target.Metric)
	}
	if p.Live.GatewayMetrics["192.0.2.1"] != 25 || p.Live.DNSMode.Servers[0] != "192.0.2.53" || p.Adapter.GatewayMetrics["192.0.2.1"] != 25 {
		t.Errorf("mode metadata not copied: %+v", p.Live)
	}
	p.Live.GatewayMetrics["192.0.2.1"] = 1
	if in.Adapter.GatewayMetrics["192.0.2.1"] != 90 {
		t.Error("the plan's copy aliases the caller's map")
	}
	// The frozen intent is a copy too, and Execute re-freezes.
	frozen := in.Frozen()
	in.Request.IPv4[0] = "192.0.2.232"
	if frozen.Request.IPv4[0] != "192.0.2.234" {
		t.Errorf("frozen request = %+v", frozen.Request)
	}
	if err := p.Validate(); err != nil {
		t.Errorf("validate = %v", err)
	}
}

// TestPlanValidateSemantics covers the consistency checks beyond the scope.
func TestPlanValidateSemantics(t *testing.T) {
	live := staticSample("192.0.2.7", "255.255.255.0", nil, nil)
	live.GUID = "g"
	req := netcfg.Request{Adapter: "以太网", IPv4: []string{"192.0.2.10"}, Masks: []string{"255.255.255.0"}}
	base := func() Intent {
		return Intent{Adapter: live, Target: FullTarget(req), Request: req, Write: WriteFull}
	}
	// Target for another adapter than the identity names.
	in := base()
	bad := NewPlan(in, live)
	bad.Identity.Name = "WLAN"
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "写入却指向") {
		t.Errorf("identity/request mismatch = %v", err)
	}
	// Mode flags disagreeing with the mode fields.
	bad = NewPlan(base(), live)
	bad.Target.AddressMode = ModeAuto
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "模式与其标志不一致") {
		t.Errorf("mode flags = %v", err)
	}
	// Addresses without masks.
	bad = NewPlan(base(), live)
	bad.Target.Masks = nil
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "掩码") {
		t.Errorf("masks = %v", err)
	}
	// An automatic target carrying addresses.
	dhcp := FullTarget(netcfg.Request{Adapter: "以太网", DHCP: true})
	bad = NewPlan(Intent{Adapter: live, Target: dhcp, Request: netcfg.Request{Adapter: "以太网", DHCP: true}, Write: WriteFull}, live)
	bad.Target.IPv4 = []string{"192.0.2.10"}
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "自动获取的目标不应携带地址") {
		t.Errorf("auto with addresses = %v", err)
	}
	// A full write whose request disagrees with the target.
	bad = NewPlan(base(), live)
	bad.Request.DHCP = true
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "与目标") {
		t.Errorf("request mode = %v", err)
	}
	bad = NewPlan(base(), live)
	bad.Request.IPv4 = []string{"192.0.2.11"}
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "与请求不一致") {
		t.Errorf("request addresses = %v", err)
	}
	// An interface metric out of range.
	in = base()
	in.Request.InterfaceMetric = model.MetricSetting{Mode: model.ModeManual, Value: 0}
	in.Target = FullTarget(in.Request)
	bad = NewPlan(in, live)
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "跃点数 0 超出") {
		t.Errorf("metric range = %v", err)
	}
	// The sane ones validate.
	for _, kind := range []WriteKind{WriteFull, WriteAddresses, WriteGateways, WriteDNS} {
		if p := NewPlan(intentOf(kind, req, live), live); p.Validate() != nil {
			t.Errorf("%v: %v", kind, p.Validate())
		}
	}
	in = base()
	in.Request.InterfaceMetric = model.MetricSetting{Mode: model.ModeManual, Value: 25}
	in.Target = FullTarget(in.Request)
	if p := NewPlan(in, live); p.Validate() != nil {
		t.Errorf("metric plan: %v", p.Validate())
	}
	// The request and the target must agree on the metric: a request that sets
	// one against a target that does not is refused before anything runs.
	bad = NewPlan(in, live)
	bad.Request.InterfaceMetric = model.MetricSetting{}
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "与目标") {
		t.Errorf("request/target metric mismatch = %v", err)
	}
	// Modes that were never resolved are refused.
	bad = NewPlan(base(), live)
	bad.Target.AddressMode = model.ModeLegacy
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "未经解析") {
		t.Errorf("unresolved mode = %v", err)
	}
}

func TestExecuteDHCPToStaticPreview(t *testing.T) {
	lease := staticSample("192.0.2.15", "255.255.255.0", []string{"192.0.2.1"}, []string{"192.0.2.53"})
	lease.GUID, lease.DHCP = "g", true
	lease.DNSMode.Mode = model.ModeAuto
	applied := staticSample("192.0.2.99", "255.255.255.0", lease.Gateways, []string{"192.0.2.53", "192.0.2.54"})
	applied.GUID = lease.GUID
	req := netcfg.Request{Adapter: lease.Name, IPv4: applied.IPv4, Masks: applied.Masks,
		Gateways: []model.Gateway{{Addr: lease.Gateways[0]}}, DNS: applied.DNS}
	for _, kind := range []WriteKind{WriteFull, WriteAddresses} {
		plan := NewPlan(intentOf(kind, req, lease), lease)
		for _, tc := range []struct {
			name  string
			edit  func(*netcfg.Adapter)
			field Field
		}{
			{"unchanged", nil, ""},
			{"mode", func(a *netcfg.Adapter) { a.DHCP = false }, FieldMode},
			{"lease", func(a *netcfg.Adapter) { a.IPv4[0] = "192.0.2.16" }, FieldAddress},
			{"mask", func(a *netcfg.Adapter) { a.Masks[0] = "255.255.254.0" }, FieldAddress},
			{"gateway", func(a *netcfg.Adapter) { a.Gateways[0] = "192.0.2.254" }, FieldGateway},
		} {
			t.Run(kind.String()+"/"+tc.name, func(t *testing.T) {
				before := cloneAdapter(lease)
				if tc.edit != nil {
					tc.edit(&before)
				}
				f := &fakeExecutor{samples: func(n int) ([]netcfg.Adapter, error) {
					if n == 1 {
						return []netcfg.Adapter{before}, nil
					}
					return []netcfg.Adapter{applied}, nil
				}}
				o := Execute(context.Background(), plan, f.exec(), fastOpts())
				if tc.edit == nil {
					if !o.Success() || !o.PreWrite.DHCP || f.snapshots != 1 || len(f.requests) != 1 {
						t.Fatalf("DHCP 转静态：err=%v snapshots=%d writes=%d", o.Err, f.snapshots, len(f.requests))
					}
				} else if !o.Blocked || !o.Drifted || f.snapshots != 0 || len(f.requests) != 0 ||
					!strings.Contains(o.Err.Error(), "预览后已变化（"+string(tc.field)) {
					t.Fatalf("写前变化：err=%v snapshots=%d writes=%d", o.Err, f.snapshots, len(f.requests))
				}
			})
		}
	}
}

// TestExecuteRefusesDriftAndPassesUnaffectedChanges checks the pre-write
// comparison with the plan's own sample: a change in a field the write is
// about to replace aborts and asks for a new preview, a change elsewhere
// does not, and the drift never reaches the snapshot or the write.
func TestExecuteRefusesDriftAndPassesUnaffectedChanges(t *testing.T) {
	live := staticSample("192.0.2.7", "255.255.255.0", []string{"192.0.2.1"}, []string{"192.0.2.53"})
	live.GUID = "g"
	req := netcfg.Request{Adapter: "以太网", IPv4: []string{"192.0.2.10"}, Masks: []string{"255.255.255.0"}, Gateways: []model.Gateway{{Addr: "192.0.2.1"}}}
	plan := NewPlan(intentOf(WriteAddresses, req, live), live) // scope: mode, addresses, gateways; DNS kept
	// The gateway (in scope) changed since the preview: abort.
	drifted := staticSample("192.0.2.7", "255.255.255.0", []string{"192.0.2.254"}, []string{"192.0.2.53"})
	drifted.GUID = "g"
	f := &fakeExecutor{samples: func(int) ([]netcfg.Adapter, error) { return []netcfg.Adapter{drifted}, nil }}
	o := Execute(context.Background(), plan, f.exec(), fastOpts())
	if !o.Blocked || !o.Drifted || o.Written || f.snapshots != 0 || len(f.requests) != 0 || !strings.Contains(o.Err.Error(), "预览后已变化（网关 目标 192.0.2.1，当前 192.0.2.254）") {
		t.Errorf("drift = %+v snapshots=%d requests=%d", o, f.snapshots, len(f.requests))
	}
	// The DNS list (out of scope) changed: no drift, the write proceeds.
	otherDNS := staticSample("192.0.2.7", "255.255.255.0", []string{"192.0.2.1"}, []string{"192.0.2.99"})
	otherDNS.GUID = "g"
	applied := staticSample("192.0.2.10", "255.255.255.0", []string{"192.0.2.1"}, []string{"192.0.2.99"})
	applied.GUID = "g"
	f = &fakeExecutor{samples: func(n int) ([]netcfg.Adapter, error) {
		if n == 1 {
			return []netcfg.Adapter{otherDNS}, nil
		}
		return []netcfg.Adapter{applied}, nil
	}}
	o = Execute(context.Background(), plan, f.exec(), fastOpts())
	if o.Blocked || o.Drifted || !o.Success() || f.snapshots != 1 || len(f.requests) != 1 {
		t.Errorf("unaffected change = %+v", o)
	}
	// The site already satisfies the target: skipped, whatever else moved.
	satisfied := staticSample("192.0.2.10", "255.255.255.0", []string{"192.0.2.1"}, []string{"192.0.2.99"})
	satisfied.GUID = "g"
	f = &fakeExecutor{samples: func(int) ([]netcfg.Adapter, error) { return []netcfg.Adapter{satisfied}, nil }}
	o = Execute(context.Background(), plan, f.exec(), fastOpts())
	if !o.NothingToDo || o.Written || o.Drifted || f.snapshots != 0 {
		t.Errorf("satisfied on site = %+v", o)
	}
	// The snapshot hook and the write see the same live adapter and the
	// frozen request.
	var snapPlan Plan
	var snapLive netcfg.Adapter
	f = &fakeExecutor{samples: func(n int) ([]netcfg.Adapter, error) {
		if n == 1 {
			return []netcfg.Adapter{live}, nil
		}
		return []netcfg.Adapter{applied}, nil
	}}
	ex := f.exec()
	save := ex.SaveSnapshot
	ex.SaveSnapshot = func(p Plan, ad netcfg.Adapter) (string, error) {
		snapPlan, snapLive = p, ad
		return save(p, ad)
	}
	o = Execute(context.Background(), plan, ex, fastOpts())
	if !o.Success() || snapLive.IPv4[0] != "192.0.2.7" || snapPlan.Request.IPv4[0] != "192.0.2.10" ||
		o.PreWrite.IPv4[0] != "192.0.2.7" || !o.Changed || f.requests[0].IPv4[0] != "192.0.2.10" {
		t.Errorf("snapshot/write consistency = %+v snap=%+v/%+v", o, snapPlan.Request, snapLive)
	}
}

// TestExecuteReadBackChecksIdentityEverySample checks that a replacement
// under the same name during the read-back is never taken for the adapter:
// neither the static nor the lease path reports success, and the outcome
// says the identity changed.
func TestExecuteReadBackChecksIdentityEverySample(t *testing.T) {
	live := staticSample("192.0.2.7", "255.255.255.0", nil, nil)
	live.GUID, live.Index = "original", 5
	req := netcfg.Request{Adapter: "以太网", IPv4: []string{"192.0.2.10"}, Masks: []string{"255.255.255.0"}, DNS: []string{"192.0.2.53"}}
	plan := NewPlan(intentOf(WriteFull, req, live), live)
	applied := staticSample("192.0.2.10", "255.255.255.0", nil, []string{"192.0.2.53"})
	applied.GUID, applied.Index = "original", 5
	replacement := staticSample("192.0.2.10", "255.255.255.0", nil, []string{"192.0.2.53"})
	replacement.GUID, replacement.Index = "replacement", 5
	other := netcfg.Adapter{Name: "WLAN", GUID: "wlan", Up: true, DHCP: true, IfType: 71}
	var fulls [][]netcfg.Adapter
	opts := fastOpts()
	opts.OnUpdate = func(list []netcfg.Adapter) { fulls = append(fulls, list) }
	// Sample 2 already holds the target values, but under another GUID.
	f := &fakeExecutor{samples: func(n int) ([]netcfg.Adapter, error) {
		if n == 1 {
			return []netcfg.Adapter{live, other}, nil
		}
		return []netcfg.Adapter{replacement, other}, nil
	}}
	o := Execute(context.Background(), plan, f.exec(), opts)
	if o.Success() || !o.Written || o.Result.Status != StatusUnknown || !o.Result.Replaced || o.Result.Found || o.Result.Showable() {
		t.Errorf("replacement = %+v", o)
	}
	if s := o.Summary(); s != "回读未知：网卡 [以太网] 身份已变化（名称相同但 GUID 不同），未采用其结果" {
		t.Errorf("summary = %q", s)
	}
	// A lost GUID counts as a replacement too.
	lost := staticSample("192.0.2.10", "255.255.255.0", nil, []string{"192.0.2.53"})
	lost.GUID, lost.Index = "", 5
	f = &fakeExecutor{samples: func(n int) ([]netcfg.Adapter, error) {
		if n == 1 {
			return []netcfg.Adapter{live}, nil
		}
		return []netcfg.Adapter{lost}, nil
	}}
	o = Execute(context.Background(), plan, f.exec(), fastOpts())
	if o.Success() || !o.Result.Replaced || o.Result.Found {
		t.Errorf("lost GUID = %+v", o)
	}
	// 回读只核对目标网卡，但中间更新和最终结果都要保留同一次采集的完整列表。
	intermediate := staticSample("192.0.2.10", "255.255.255.0", nil, nil)
	intermediate.GUID, intermediate.Index = "original", 5
	f = &fakeExecutor{samples: func(n int) ([]netcfg.Adapter, error) {
		if n == 1 {
			return []netcfg.Adapter{live, other}, nil
		}
		if n == 2 {
			return []netcfg.Adapter{intermediate, other}, nil
		}
		return []netcfg.Adapter{applied, other}, nil
	}}
	fulls = nil
	o = Execute(context.Background(), plan, f.exec(), opts)
	if !o.Success() || o.Result.Replaced {
		t.Errorf("same identity = %+v", o)
	}
	if len(fulls) == 0 || len(fulls[0]) != 2 || fulls[0][1].Name != "WLAN" ||
		len(o.Result.List) != 2 || o.Result.List[0].GUID != live.GUID || o.Result.List[1].GUID != other.GUID ||
		o.Result.Adapter.GUID != live.GUID {
		t.Errorf("callbacks = %v result list = %+v", fulls, o.Result.List)
	}

	// The lease path: the switch "takes" on a replacement adapter.
	old := live
	dhcpReq := netcfg.Request{Adapter: "以太网", DHCP: true}
	in := intentOf(WriteFull, dhcpReq, old)
	in.PrevStatic = "192.0.2.7"
	dhcpPlan := NewPlan(in, old)
	lease := leaseSample("以太网", true, true, "192.0.2.30")
	lease.GUID, lease.Index = "replacement", 5
	f = &fakeExecutor{samples: func(n int) ([]netcfg.Adapter, error) {
		if n == 1 {
			return []netcfg.Adapter{old}, nil
		}
		return []netcfg.Adapter{lease}, nil
	}}
	o = Execute(context.Background(), dhcpPlan, f.exec(), fastOpts())
	if o.Success() || !o.Lease.Replaced || o.Lease.Status != LeaseUnknown || o.Lease.Switched || o.Lease.Showable() {
		t.Errorf("lease on a replacement = %+v", o)
	}
	if s := o.Summary(); s != "回读未知：网卡 [以太网] 身份已变化（名称相同但 GUID 不同），未采用其结果" {
		t.Errorf("summary = %q", s)
	}
}

// TestExecuteChecksContextAfterTheFirstRead checks that a context ended
// while the first read was in flight is reported as cancelled, not as a
// skip of an already satisfied target.
func TestExecuteChecksContextAfterTheFirstRead(t *testing.T) {
	same := staticSample("192.0.2.10", "255.255.255.0", []string{"192.0.2.1"}, []string{"192.0.2.53"})
	same.GUID = "g"
	req := netcfg.Request{Adapter: "以太网", IPv4: []string{"192.0.2.10"}, Masks: []string{"255.255.255.0"},
		Gateways: []model.Gateway{{Addr: "192.0.2.1"}}, DNS: []string{"192.0.2.53"}}
	plan := NewPlan(intentOf(WriteFull, req, same), same)
	ctx, cancel := context.WithCancel(context.Background())
	f := &fakeExecutor{samples: func(int) ([]netcfg.Adapter, error) {
		cancel()
		return []netcfg.Adapter{same}, nil
	}}
	o := Execute(ctx, plan, f.exec(), fastOpts())
	if o.NothingToDo || !o.Blocked || !errors.Is(o.Err, context.Canceled) || f.snapshots != 0 {
		t.Errorf("cancelled after the read = %+v", o)
	}
}

// TestExecuteChangedAndPreWrite checks what the caller needs for its own
// snapshot: the live adapter right before the write, and Changed only once
// a command ran or a step completed.
func TestExecuteChangedAndPreWrite(t *testing.T) {
	live := staticSample("192.0.2.7", "255.255.255.0", nil, nil)
	live.GUID = "g"
	req := netcfg.Request{Adapter: "以太网", IPv4: []string{"192.0.2.10"}, Masks: []string{"255.255.255.0"}}
	plan := NewPlan(intentOf(WriteFull, req, live), live)
	// Snapshot refused: nothing changed, no pre-write.
	f := &fakeExecutor{samples: func(int) ([]netcfg.Adapter, error) { return []netcfg.Adapter{live}, nil }, snapErr: errors.New("disk")}
	o := Execute(context.Background(), plan, f.exec(), fastOpts())
	if o.Changed || o.PreWrite.Name != "" {
		t.Errorf("blocked = %+v", o)
	}
	// The write fails before any command ran: written, not changed.
	f = &fakeExecutor{samples: func(int) ([]netcfg.Adapter, error) { return []netcfg.Adapter{live}, nil }, writeErr: errors.New("refused")}
	o = Execute(context.Background(), plan, f.exec(), fastOpts())
	if !o.Written || o.Changed || o.PreWrite.IPv4[0] != "192.0.2.7" {
		t.Errorf("refused write = %+v", o)
	}
	// Commands ran and then failed: changed.
	f = &fakeExecutor{samples: func(int) ([]netcfg.Adapter, error) { return []netcfg.Adapter{live}, nil }}
	ex := f.exec()
	ex.Write = func(r netcfg.Request) ([]string, error) {
		return []string{"netsh ..."}, errors.New("second command failed")
	}
	o = Execute(context.Background(), plan, ex, fastOpts())
	if !o.Changed || !o.Written || o.Success() || len(o.Steps[0].Commands) != 1 || o.PreWrite.GUID != "g" {
		t.Errorf("partial write = %+v", o)
	}
}
