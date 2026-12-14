package configsvc

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"netshift/internal/model"
	"netshift/internal/netcfg"
)

func intentOf(kind WriteKind, req netcfg.Request, ad netcfg.Adapter) Intent {
	var target Target
	switch kind {
	case WriteFull:
		target = FullTarget(req)
	case WriteAddresses:
		target = AddressTarget(req)
	case WriteGateways:
		target = GatewayTarget(req.Adapter, req.Gateways)
	case WriteDNS:
		target = DNSTarget(req.Adapter, req.DNS)
	}
	return Intent{Source: "测试", Adapter: ad, Target: target, Request: req, Write: kind}
}

// fakeExecutor records every call and returns scripted results.
type fakeExecutor struct {
	requests  []netcfg.Request
	gateways  [][]model.Gateway
	dns       [][]string
	reads     int
	samples   func(n int) ([]netcfg.Adapter, error)
	writeErr  error
	snapErr   error
	snapshots int
	ran       []string
}

func (f *fakeExecutor) exec() Executor {
	return Executor{
		Write: func(r netcfg.Request) ([]string, error) {
			f.requests = append(f.requests, r)
			if f.writeErr != nil {
				return nil, f.writeErr
			}
			f.ran = []string{"full"}
			return f.ran, nil
		},
		WriteAddr: func(r netcfg.Request) ([]string, error) {
			f.requests = append(f.requests, r)
			f.ran = []string{"addr"}
			return f.ran, f.writeErr
		},
		WriteGateways: func(name string, gws []model.Gateway) ([]string, error) {
			f.requests = append(f.requests, netcfg.Request{Adapter: name, Gateways: gws})
			f.ran = []string{"gw"}
			return f.ran, f.writeErr
		},
		WriteDNS: func(name string, servers []string) ([]string, error) {
			f.requests = append(f.requests, netcfg.Request{Adapter: name, DNS: servers})
			f.ran = []string{"dns"}
			return f.ran, f.writeErr
		},
		Read: func() ([]netcfg.Adapter, error) {
			f.reads++
			if f.samples == nil {
				return nil, nil
			}
			return f.samples(f.reads)
		},
		SaveSnapshot: func(Plan, netcfg.Adapter) (string, error) {
			f.snapshots++
			if f.snapErr != nil {
				return "", f.snapErr
			}
			return "snap-1", nil
		},
	}
}

func fastOpts() ExecuteOptions {
	return ExecuteOptions{Interval: 5 * time.Millisecond, StaticTimeout: 60 * time.Millisecond,
		LeaseInterval: 5 * time.Millisecond, LeaseTimeout: 80 * time.Millisecond, LeaseSameAfter: time.Hour}
}

func TestNewPlanDiffNotesAndSkip(t *testing.T) {
	live := staticSample("192.168.1.20", "255.255.255.0", []string{"192.168.1.254"}, []string{"114.114.114.114", "223.5.5.5"})
	live.GUID = "ABC-123"
	live.Up = true
	live.DNSMode = netcfg.DNSConfig{Mode: model.ModeManual, Servers: live.DNS} // the real List reads the source
	req := netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"},
		Gateways: []model.Gateway{{Addr: "192.168.1.1"}}, DNS: []string{"223.5.5.5", "114.114.114.114"}}
	p := NewPlan(intentOf(WriteFull, req, live), live)
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if p.NothingToDo || p.Identity.Key() != "abc-123" || len(p.ScopeFields()) != 4 {
		t.Errorf("plan = %+v nothing=%v key=%q fields=%v", p, p.NothingToDo, p.Identity.Key(), p.ScopeFields())
	}
	if got := p.Summary(); got != "将修改 [以太网] 的 模式、地址、网关、DNS（4 处变更）" {
		t.Errorf("summary = %q", got)
	}
	// All four fields differ (mode included: the sample is static but the
	// address does, the gateway does, the DNS order does).
	if m, df, _, _ := p.Changes.counts(); m != 1 || df != 4 {
		t.Errorf("counts = %d %d, want 1 match (mode) 4 differ (missing, extra, gateway, DNS)", m, df)
	}
	if len(p.Notes) != 0 {
		t.Errorf("a plain static change needs no note: %v", p.Notes)
	}

	// The same config already in place: nothing to do.
	same := staticSample("192.168.1.10", "255.255.255.0", []string{"192.168.1.1"}, []string{"223.5.5.5", "114.114.114.114"})
	same.GUID = "ABC-123"
	same.DNSMode = netcfg.DNSConfig{Mode: model.ModeManual, Servers: same.DNS}
	p = NewPlan(intentOf(WriteFull, req, same), same)
	if !p.NothingToDo || p.Summary() != "[以太网] 已符合目标（模式、地址、网关、DNS）" || len(p.Notes) != 1 {
		t.Errorf("satisfied = %+v summary=%q", p, p.Summary())
	}

	// A gateway metric the sample did not read, a DNS source the sample did
	// not read, or an interface metric the sample did not read keeps the
	// state unknowable, so nothing is skipped even when everything readable
	// matches; once the sample carries the reading, the plan can tell.
	metricReq := req
	metricReq.Gateways = []model.Gateway{{Addr: "192.168.1.1", Metric: 5}}
	p = NewPlan(intentOf(WriteFull, metricReq, same), same)
	if p.NothingToDo || !strings.Contains(strings.Join(p.Notes, "|"), "网关 192.168.1.1 的跃点数 5 未读取") {
		t.Errorf("metric plan = %+v notes=%v", p, p.Notes)
	}
	read := same
	read.GatewayMetrics = map[string]int{"192.168.1.1": 5}
	p = NewPlan(intentOf(WriteFull, metricReq, read), read)
	if !p.NothingToDo || strings.Contains(strings.Join(p.Notes, "|"), "未读取") {
		t.Errorf("metric read plan = %+v notes=%v", p, p.Notes)
	}
	read.GatewayMetrics = map[string]int{"192.168.1.1": 9}
	p = NewPlan(intentOf(WriteFull, metricReq, read), read)
	if p.NothingToDo || !strings.Contains(p.Changes.Differences(), "跃点数 目标 192.168.1.1|5，当前 9") {
		t.Errorf("metric differs plan = %+v changes=%q", p, p.Changes.Differences())
	}
	// An empty DNS list under legacy semantics is automatic: without the
	// source read, the state is unknowable; with it, it is satisfied.
	noDNSReq := req
	noDNSReq.DNS = nil
	p = NewPlan(intentOf(WriteFull, noDNSReq, same), same)
	if p.NothingToDo || !strings.Contains(p.Changes.Differences(), "DNS 来源 目标 自动获取，当前 手动") {
		t.Errorf("no-DNS plan = %+v changes=%q", p, p.Changes.Differences())
	}
	noSource := same
	noSource.DNSMode = netcfg.DNSConfig{}
	p = NewPlan(intentOf(WriteFull, noDNSReq, noSource), noSource)
	if p.NothingToDo || !strings.Contains(strings.Join(p.Notes, "|"), "DNS 来源未读取") {
		t.Errorf("no-DNS plan without a source reading = %+v notes=%v", p, p.Notes)
	}
	auto := same
	auto.DNS = nil
	auto.DNSMode = netcfg.DNSConfig{Mode: ModeAuto}
	p = NewPlan(intentOf(WriteFull, noDNSReq, auto), auto)
	if !p.NothingToDo {
		t.Errorf("DNS automatic and read = %+v changes=%q", p, p.Changes.Differences())
	}
	// An explicit manual DNS with no servers is a manual target, never
	// automatic: the list (none) is compared and the source must read manual.
	manualNone := noDNSReq
	manualNone.DNSMode = model.ModeManual
	p = NewPlan(intentOf(WriteFull, manualNone, auto), auto)
	if p.Target.DNSAuto || p.Target.DNSMode != ModeManual || p.NothingToDo || !strings.Contains(p.Changes.Differences(), "DNS 来源 目标 手动，当前 自动 (DHCP)") {
		t.Errorf("manual-none plan = %+v changes=%q", p, p.Changes.Differences())
	}
	// DHCP with manual DNS keeps the manual list: it is verified in order
	// and by source, never turned into automatic.
	dhcpDNS := netcfg.Request{Adapter: "以太网", DHCP: true, AddressMode: model.ModeAuto, DNSMode: model.ModeManual, DNS: []string{"223.5.5.5", "114.114.114.114"}}
	p = NewPlan(intentOf(WriteFull, dhcpDNS, auto), auto)
	if p.Target.DNSAuto || p.Target.AddressMode != ModeAuto || !strings.Contains(p.Changes.Differences(), "DNS 目标 223.5.5.5, 114.114.114.114，当前 无") {
		t.Errorf("dhcp with manual DNS = %+v changes=%q", p, p.Changes.Differences())
	}
	m := 10
	in := intentOf(WriteFull, req, same)
	in.Request.InterfaceMetric = model.MetricSetting{Mode: model.ModeManual, Value: m}
	in.Target = FullTarget(in.Request)
	p = NewPlan(in, same)
	if p.NothingToDo || p.ScopeFields()[0] != "跃点数" || !strings.Contains(strings.Join(p.Notes, "|"), "接口跃点数设为 手动 10：当前接口跃点未读取") {
		t.Errorf("interface metric plan = %+v notes=%v", p, p.Notes)
	}
	readMet := same
	readMet.InterfaceMetric = netcfg.InterfaceMetric{Read: true, Value: 10, Automatic: netcfg.No}
	p = NewPlan(in, readMet)
	if !p.NothingToDo {
		t.Errorf("interface metric read and equal = %+v changes=%q", p, p.Changes.Differences())
	}
	readMet.InterfaceMetric = netcfg.InterfaceMetric{Read: true, Value: 10, Automatic: netcfg.Yes}
	p = NewPlan(in, readMet)
	if p.NothingToDo || !strings.Contains(p.Changes.Differences(), "跃点数 目标 手动 10，当前 自动 (10)") {
		t.Errorf("interface metric automatic = %+v changes=%q", p, p.Changes.Differences())
	}
	in.Request.InterfaceMetric = model.MetricSetting{Mode: model.ModeAuto}
	in.Target = FullTarget(in.Request)
	p = NewPlan(in, readMet)
	if !p.NothingToDo || p.Target.Metric.Effective() != ModeAuto || p.Target.Scope&ScopeMetric == 0 {
		t.Errorf("automatic metric plan = %+v changes=%q", p, p.Changes.Differences())
	}
	// Everything kept: an empty scope, nothing to apply.
	in.Request.AddressMode, in.Request.DNSMode, in.Request.InterfaceMetric = model.ModeKeep, model.ModeKeep, model.MetricSetting{}
	in.Target = FullTarget(in.Request)
	p = NewPlan(in, same)
	if !p.Empty || p.Target.Scope != 0 || p.Summary() != "[以太网] 没有需要应用的字段（地址、DNS、跃点均为保持）" || len(p.KeptFields()) != 5 {
		t.Errorf("all kept = %+v summary=%q kept=%v", p, p.Summary(), p.KeptFields())
	}

	// Switching to DHCP releases the static address; the other way leaves DHCP.
	dhcpReq := netcfg.Request{Adapter: "以太网", DHCP: true}
	p = NewPlan(intentOf(WriteFull, dhcpReq, live), live)
	if p.NothingToDo || !strings.Contains(strings.Join(p.Notes, "|"), "切换为自动获取会释放当前静态地址 192.168.1.20") {
		t.Errorf("dhcp plan = %+v notes=%v", p, p.Notes)
	}
	lease := leaseSample("以太网", true, true, "192.168.1.33")
	lease.GUID = "ABC-123"
	lease.DNSMode = netcfg.DNSConfig{Mode: model.ModeAuto, Servers: lease.DNS}
	p = NewPlan(intentOf(WriteFull, req, lease), lease)
	if p.NothingToDo || !strings.Contains(strings.Join(p.Notes, "|"), "切换为静态地址会离开 DHCP，当前地址 192.168.1.33将被替换") {
		t.Errorf("to-static plan = %+v notes=%v", p, p.Notes)
	}
	// A DHCP adapter already in DHCP mode with its DNS source read as
	// automatic: everything the request asks for is in place, nothing runs.
	p = NewPlan(intentOf(WriteFull, dhcpReq, lease), lease)
	if !p.NothingToDo || len(p.Notes) != 1 {
		t.Errorf("dhcp-again plan = %+v notes=%v", p, p.Notes)
	}
	// Without the source reading the DNS side is unknowable: the write runs.
	noSourceLease := lease
	noSourceLease.DNSMode = netcfg.DNSConfig{}
	p = NewPlan(intentOf(WriteFull, dhcpReq, noSourceLease), noSourceLease)
	if p.NothingToDo || !strings.Contains(strings.Join(p.Notes, "|"), "DNS 来源未读取") {
		t.Errorf("dhcp-again plan without a source reading = %+v notes=%v", p, p.Notes)
	}

	// Down adapter and missing GUID get their notes.
	down := live
	down.Up = false
	down.GUID = ""
	p = NewPlan(intentOf(WriteFull, req, down), down)
	if notes := strings.Join(p.Notes, "|"); !strings.Contains(notes, "网卡未连接") || !strings.Contains(notes, "网卡无 GUID") {
		t.Errorf("notes = %v", p.Notes)
	}
	if p.Identity.Key() != "name:以太网" {
		t.Errorf("key without GUID = %q", p.Identity.Key())
	}
}

func TestIdentityCheckAndFind(t *testing.T) {
	id := Identity{GUID: "abc", Name: "以太网", IfIndex: 7, IPs: []string{"192.168.1.10"}}
	same := liveAdapter("以太网", false, nil, nil, nil, nil)
	same.GUID, same.Index = "ABC", 9 // index changed: the adapter restarted, still the same one
	if why := id.Check(same); why != "" {
		t.Errorf("same GUID, other index: %q", why)
	}
	renamed := same
	renamed.Name = "以太网 2"
	if why := id.Check(renamed); why != "连接名称已变化为 以太网 2" {
		t.Errorf("renamed = %q", why)
	}
	other := same
	other.GUID = "def"
	if why := id.Check(other); why != "网卡 GUID 已变化" {
		t.Errorf("other GUID = %q", why)
	}
	// Without a GUID the index decides.
	noGUID := Identity{Name: "以太网", IfIndex: 7}
	if why := noGUID.Check(same); why != "接口索引已变化" {
		t.Errorf("no GUID = %q", why)
	}
	same.Index = 7
	if why := noGUID.Check(same); why != "" {
		t.Errorf("no GUID, same index = %q", why)
	}
	// Find by GUID, else by name.
	list := []netcfg.Adapter{{Name: "别的", GUID: "zzz"}, {Name: "WLAN"}, same}
	if ad, ok := id.Find(list); !ok || ad.Name != "以太网" {
		t.Errorf("find by GUID = %+v %v", ad, ok)
	}
	if ad, ok := noGUID.Find(list); !ok || ad.Name != "以太网" {
		t.Errorf("find by name = %+v %v", ad, ok)
	}
	if _, ok := id.Find([]netcfg.Adapter{{Name: "以太网", GUID: "other"}}); ok {
		t.Error("a GUID identity must not match another adapter with the same name")
	}
}

func TestPlanValidate(t *testing.T) {
	live := staticSample("192.168.1.10", "255.255.255.0", nil, nil)
	req := netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}}
	for _, kind := range []WriteKind{WriteFull, WriteAddresses, WriteGateways, WriteDNS} {
		if p := NewPlan(intentOf(kind, req, live), live); p.Validate() != nil {
			t.Errorf("%v: %v", kind, p.Validate())
		}
	}
	bad := intentOf(WriteDNS, req, live)
	bad.Target = FullTarget(req)
	if p := NewPlan(bad, live); p.Validate() == nil {
		t.Error("a DNS write with a full scope must not validate")
	}
	// A narrower scope is fine: a full write whose request keeps the DNS
	// verifies only what it changes (2A's modes land as such scopes).
	kept := intentOf(WriteFull, req, live)
	kept.Target = FullTarget(req)
	kept.Target.Scope &^= ScopeDNS
	kept.Target.DNSMode, kept.Target.DNSAuto = ModeKeep, false
	kept.Request.DNSMode = model.ModeKeep // the request must keep it too
	if p := NewPlan(kept, live); p.Validate() != nil {
		t.Errorf("a plan keeping the DNS must validate: %v", p.Validate())
	} else if k := p.KeptFields(); strings.Join(k, ",") != "跃点数,DNS" {
		t.Errorf("kept = %v", k)
	}
	if p := NewPlan(intentOf(WriteDNS, req, live), live); strings.Join(p.KeptFields(), ",") != "跃点数,模式,地址,网关" {
		t.Errorf("a DNS-only write keeps everything else: %v", NewPlan(intentOf(WriteDNS, req, live), live).KeptFields())
	}
	bad = intentOf(WriteFull, req, live)
	bad.Target.Adapter = "WLAN"
	if p := NewPlan(bad, live); p.Validate() == nil {
		t.Error("a target for another adapter must not validate")
	}
	// The constructors carry today's signals as explicit modes, so the
	// integration can tell a kept field from an automatic one.
	full := FullTarget(netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}})
	if full.AddressMode != ModeManual || full.DNSMode != ModeAuto || !full.DNSAuto || full.DHCP {
		t.Errorf("static without DNS = %+v", full)
	}
	full = FullTarget(netcfg.Request{Adapter: "以太网", DHCP: true})
	if full.AddressMode != ModeAuto || full.DNSMode != ModeAuto || !full.DHCP {
		t.Errorf("dhcp = %+v", full)
	}
	full = FullTarget(netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}, DNS: []string{"223.5.5.5"}})
	if full.AddressMode != ModeManual || full.DNSMode != ModeManual || full.DNSAuto || modeLabel(full.AddressMode) != "手动" || modeLabel(ModeKeep) != "保持" || modeLabel(ModeAuto) != "自动获取" || addressLabel(ModeManual) != "静态" {
		t.Errorf("static with DNS = %+v", full)
	}
	if tgt := AddressTarget(netcfg.Request{Adapter: "以太网", DHCP: true}); tgt.AddressMode != ModeAuto || tgt.DNSMode != ModeKeep || tgt.DNSAuto {
		t.Errorf("address target keeps DNS = %+v", tgt)
	}
	if tgt := DNSTarget("以太网", []string{"223.5.5.5"}); tgt.DNSMode != ModeManual || tgt.AddressMode != ModeKeep {
		t.Errorf("dns target keeps addressing = %+v", tgt)
	}
	if WriteFull.String() != "完整配置" || WriteAddresses.String() != "地址与网关" || WriteGateways.String() != "网关" || WriteDNS.String() != "DNS" {
		t.Error("write kind names changed")
	}
}

func TestExecuteBlocksBeforeWriting(t *testing.T) {
	live := staticSample("192.168.1.20", "255.255.255.0", nil, nil)
	live.GUID = "abc"
	req := netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}}
	plan := NewPlan(intentOf(WriteFull, req, live), live)

	// The read fails: blocked, nothing written.
	f := &fakeExecutor{samples: func(int) ([]netcfg.Adapter, error) { return nil, errors.New("拒绝访问") }}
	o := Execute(context.Background(), plan, f.exec(), fastOpts())
	if !o.Blocked || o.Written || f.reads != 1 || len(f.requests) != 0 || !strings.Contains(o.Err.Error(), "读取网卡信息失败，未执行任何写入") {
		t.Errorf("read failed = %+v reads=%d", o, f.reads)
	}
	// The adapter is missing.
	f = &fakeExecutor{samples: func(int) ([]netcfg.Adapter, error) { return []netcfg.Adapter{{Name: "WLAN", GUID: "zzz"}}, nil }}
	o = Execute(context.Background(), plan, f.exec(), fastOpts())
	if !o.Blocked || o.Written || !strings.Contains(o.Err.Error(), "未出现在列表中") {
		t.Errorf("missing = %+v", o)
	}
	// Another adapter now carries the name: the GUID decides, and the
	// refusal says so.
	f = &fakeExecutor{samples: func(int) ([]netcfg.Adapter, error) { return []netcfg.Adapter{{Name: "以太网", GUID: "other"}}, nil }}
	o = Execute(context.Background(), plan, f.exec(), fastOpts())
	if !o.Blocked || !strings.Contains(o.Err.Error(), "身份已变化（名称相同但 GUID 不同）") {
		t.Errorf("same name, other GUID = %+v", o)
	}
	// The same adapter, renamed: found by GUID, refused by name.
	f = &fakeExecutor{samples: func(int) ([]netcfg.Adapter, error) {
		renamed := live
		renamed.Name = "以太网 2"
		return []netcfg.Adapter{renamed}, nil
	}}
	o = Execute(context.Background(), plan, f.exec(), fastOpts())
	if !o.Blocked || !strings.Contains(o.Err.Error(), "身份已变化（连接名称已变化为 以太网 2）") {
		t.Errorf("renamed = %+v", o)
	}
	if got := o.Summary(); !strings.HasPrefix(got, "网卡 [以太网]") {
		t.Errorf("summary = %q", got)
	}
	// The snapshot hook refuses: blocked, nothing written.
	f = &fakeExecutor{samples: func(int) ([]netcfg.Adapter, error) { return []netcfg.Adapter{live}, nil }, snapErr: errors.New("磁盘已满")}
	o = Execute(context.Background(), plan, f.exec(), fastOpts())
	if !o.Blocked || o.Written || f.snapshots != 1 || len(f.requests) != 0 || !strings.Contains(o.Err.Error(), "快照保存失败，未执行任何写入：磁盘已满") {
		t.Errorf("snapshot refused = %+v snapshots=%d", o, f.snapshots)
	}
	// Cancelled before anything: blocked, nothing read.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f = &fakeExecutor{}
	o = Execute(ctx, plan, f.exec(), fastOpts())
	if !o.Blocked || o.Written || f.reads != 0 || !errors.Is(o.Err, context.Canceled) {
		t.Errorf("pre-cancelled = %+v reads=%d", o, f.reads)
	}
	// An invalid plan is refused outright: a scope beyond what the write sets.
	bad := plan
	bad.Write = WriteAddresses
	bad.Target = FullTarget(req) // includes DNS, which ApplyAddresses never sets
	f = &fakeExecutor{}
	o = Execute(context.Background(), bad, f.exec(), fastOpts())
	if !o.Blocked || f.reads != 0 || !strings.Contains(o.Err.Error(), "计划无效") {
		t.Errorf("invalid = %+v", o)
	}
}

func TestExecuteSkipsWhatIsSatisfied(t *testing.T) {
	live := staticSample("192.168.1.10", "255.255.255.0", []string{"192.168.1.1"}, []string{"223.5.5.5"})
	live.GUID = "abc"
	req := netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"},
		Gateways: []model.Gateway{{Addr: "192.168.1.1"}}, DNS: []string{"223.5.5.5"}}
	// The preview was made against an older sample that still differed.
	stale := staticSample("192.168.1.20", "255.255.255.0", []string{"192.168.1.1"}, []string{"223.5.5.5"})
	stale.GUID = "abc"
	plan := NewPlan(intentOf(WriteFull, req, stale), stale)
	if plan.NothingToDo {
		t.Fatal("the stale preview must show a change")
	}
	f := &fakeExecutor{samples: func(int) ([]netcfg.Adapter, error) { return []netcfg.Adapter{live}, nil }}
	o := Execute(context.Background(), plan, f.exec(), fastOpts())
	if !o.NothingToDo || o.Written || o.Success() || f.snapshots != 0 || len(f.requests) != 0 || f.reads != 1 {
		t.Errorf("satisfied = %+v snapshots=%d requests=%d reads=%d", o, f.snapshots, len(f.requests), f.reads)
	}
	if o.Summary() != "[以太网] 已符合目标（模式、地址、网关、DNS），未写入" || o.Result.Status != StatusVerified || o.Result.Adapter.CurrentIP() != "192.168.1.10" {
		t.Errorf("summary = %q result = %+v", o.Summary(), o.Result)
	}
}

func TestExecuteWritesAndReadsBack(t *testing.T) {
	live := staticSample("192.168.1.20", "255.255.255.0", []string{"192.168.1.1"}, []string{"223.5.5.5", "114.114.114.114"})
	live.GUID = "abc"
	req := netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"},
		Gateways: []model.Gateway{{Addr: "192.168.1.1"}}, DNS: []string{"223.5.5.5", "114.114.114.114"}}
	plan := NewPlan(intentOf(WriteFull, req, live), live)
	applied := staticSample("192.168.1.10", "255.255.255.0", []string{"192.168.1.1"}, []string{"223.5.5.5", "114.114.114.114"})
	applied.GUID = "abc"

	// Verified on the second read-back sample; the snapshot came first.
	f := &fakeExecutor{samples: func(n int) ([]netcfg.Adapter, error) {
		if n <= 2 {
			return []netcfg.Adapter{live}, nil
		}
		return []netcfg.Adapter{applied}, nil
	}}
	o := Execute(context.Background(), plan, f.exec(), fastOpts())
	if o.Blocked || !o.Written || !o.Success() || o.SnapshotID != "snap-1" || f.snapshots != 1 || len(f.requests) != 1 {
		t.Errorf("verified = %+v", o)
	}
	if o.Result.Status != StatusVerified || o.Result.Samples != 2 || o.Summary() != "已验证：静态；地址 192.168.1.10/255.255.255.0；网关 192.168.1.1；DNS 223.5.5.5, 114.114.114.114" {
		t.Errorf("result = %+v summary = %q", o.Result, o.Summary())
	}
	if len(o.Steps) != 1 || o.Steps[0].Name != "完整配置" || o.Steps[0].Err != nil || strings.Join(o.Steps[0].Commands, ",") != "full" {
		t.Errorf("steps = %+v", o.Steps)
	}
	if f.requests[0].IPv4[0] != "192.168.1.10" {
		t.Errorf("request = %+v", f.requests[0])
	}

	// Never confirmed: partial, not a success. The live read shows the
	// pre-write state first (the plan's own sample), then the partial one.
	partial := staticSample("192.168.1.10", "255.255.255.0", []string{"192.168.1.254"}, []string{"223.5.5.5", "114.114.114.114"})
	partial.GUID = "abc"
	f = &fakeExecutor{samples: func(n int) ([]netcfg.Adapter, error) {
		if n == 1 {
			return []netcfg.Adapter{live}, nil
		}
		return []netcfg.Adapter{partial}, nil
	}}
	o = Execute(context.Background(), plan, f.exec(), fastOpts())
	if o.Written != true || o.Success() || o.Result.Status != StatusPartial || !strings.HasPrefix(o.Summary(), "部分生效") {
		t.Errorf("partial = %+v", o)
	}

	// The write fails: the commands so far are listed, nothing is claimed.
	f = &fakeExecutor{samples: func(int) ([]netcfg.Adapter, error) { return []netcfg.Adapter{live}, nil }, writeErr: errors.New("netsh 失败")}
	o = Execute(context.Background(), plan, f.exec(), fastOpts())
	if !o.Written || o.Success() || o.Blocked || !strings.Contains(o.Err.Error(), "完整配置 失败：netsh 失败") || o.Result.AdapterName != "" {
		t.Errorf("write failed = %+v", o)
	}
	if len(o.Steps) != 1 || o.Steps[0].Err == nil {
		t.Errorf("steps = %+v", o.Steps)
	}
	if got := o.Summary(); got != "完整配置 失败：netsh 失败" {
		t.Errorf("summary = %q", got)
	}

	// Cancelled after the write, during the read-back: written, not a
	// success, the cancellation named.
	f = &fakeExecutor{samples: func(int) ([]netcfg.Adapter, error) { return []netcfg.Adapter{live}, nil }}
	ctx, cancel := context.WithCancel(context.Background())
	o = runCancellingAfterWrite(ctx, cancel, plan, f)
	if !o.Written || o.Success() || o.Blocked || !errors.Is(o.Err, context.Canceled) || o.Result.Status != StatusCanceled {
		t.Errorf("cancelled after write = %+v", o)
	}
}

// runCancellingAfterWrite cancels ctx once the write has run, from the
// read-back's first read.
func runCancellingAfterWrite(ctx context.Context, cancel context.CancelFunc, plan Plan, f *fakeExecutor) Outcome {
	ex := f.exec()
	read := ex.Read
	ex.Read = func() ([]netcfg.Adapter, error) {
		list, err := read()
		if f.reads == 2 { // 1: identity, 2: the read-back's first sample
			cancel()
		}
		return list, err
	}
	return Execute(ctx, plan, ex, fastOpts())
}

func TestExecuteRoutesEachWriteKind(t *testing.T) {
	live := staticSample("192.168.1.20", "255.255.255.0", []string{"192.168.1.254"}, []string{"114.114.114.114"})
	live.GUID = "abc"
	base := netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"},
		Gateways: []model.Gateway{{Addr: "192.168.1.1", Metric: 3}}, DNS: []string{"223.5.5.5"}}
	cases := []struct {
		kind    WriteKind
		want    string
		success bool
		check   func(f *fakeExecutor) bool
		applied netcfg.Adapter
	}{
		{WriteAddresses, "addr", false, func(f *fakeExecutor) bool {
			return len(f.requests) == 1 && f.requests[0].IPv4[0] == "192.168.1.10" && len(f.requests[0].Gateways) == 1
		},
			staticSample("192.168.1.10", "255.255.255.0", []string{"192.168.1.1"}, nil)},
		{WriteGateways, "gw", false, func(f *fakeExecutor) bool { return len(f.requests) == 1 && f.requests[0].Gateways[0].Metric == 3 },
			staticSample("192.168.1.20", "255.255.255.0", []string{"192.168.1.1"}, nil)},
		{WriteDNS, "dns", true, func(f *fakeExecutor) bool { return len(f.requests) == 1 && f.requests[0].DNS[0] == "223.5.5.5" },
			staticSample("192.168.1.20", "255.255.255.0", []string{"192.168.1.254"}, []string{"223.5.5.5"})},
	}
	for _, tc := range cases {
		plan := NewPlan(intentOf(tc.kind, base, live), live)
		applied := tc.applied
		applied.GUID = "abc"
		f := &fakeExecutor{samples: func(n int) ([]netcfg.Adapter, error) {
			if n == 1 {
				return []netcfg.Adapter{live}, nil
			}
			return []netcfg.Adapter{applied}, nil
		}}
		o := Execute(context.Background(), plan, f.exec(), fastOpts())
		// A gateway metric is unreadable, so the address and gateway writes
		// only verify in part; the DNS write has nothing unreadable.
		want := StatusPartialVerified
		if tc.success {
			want = StatusVerified
		}
		if !o.Written || o.Success() != tc.success || o.Result.Status != want || strings.Join(f.ran, ",") != tc.want || !tc.check(f) {
			t.Errorf("%v: outcome=%+v ran=%v requests=%+v", tc.kind, o, f.ran, f.requests)
		}
	}

	// The interface metric rides in the request and is written once, by the
	// same write as the configuration: the request the executor received
	// carries it, there is one step, and the read-back verifies it against
	// the adapter's metric reading.
	m := 25
	in := intentOf(WriteFull, base, live)
	in.Request.InterfaceMetric = model.MetricSetting{Mode: model.ModeManual, Value: m}
	in.Target = FullTarget(in.Request)
	plan := NewPlan(in, live)
	if plan.Target.Scope&ScopeMetric == 0 || plan.Validate() != nil {
		t.Fatalf("metric plan = %+v %v", plan.Target, plan.Validate())
	}
	applied := staticSample("192.168.1.10", "255.255.255.0", []string{"192.168.1.1"}, []string{"223.5.5.5"})
	applied.GUID = "abc"
	applied.InterfaceMetric = netcfg.InterfaceMetric{Read: true, Value: 25, Automatic: netcfg.No}
	applied.GatewayMetrics = map[string]int{"192.168.1.1": 3}
	run := func(a netcfg.Adapter) (Outcome, *fakeExecutor) {
		f := &fakeExecutor{samples: func(n int) ([]netcfg.Adapter, error) {
			if n == 1 {
				return []netcfg.Adapter{live}, nil
			}
			return []netcfg.Adapter{a}, nil
		}}
		return Execute(context.Background(), plan, f.exec(), fastOpts()), f
	}
	o, f := run(applied)
	if !o.Success() || len(f.requests) != 1 || f.requests[0].InterfaceMetric != (model.MetricSetting{Mode: model.ModeManual, Value: 25}) || len(o.Steps) != 1 || o.Steps[0].Name != "完整配置" {
		t.Errorf("metric in the write = %+v steps=%+v requests=%+v", o, o.Steps, f.requests)
	}
	if !strings.Contains(o.Summary(), "跃点数 192.168.1.1|3") && o.Result.Status != StatusVerified {
		t.Errorf("summary = %q", o.Summary())
	}
	// Windows computes the metric instead of holding 25: a mismatch.
	applied.InterfaceMetric = netcfg.InterfaceMetric{Read: true, Value: 25, Automatic: netcfg.Yes}
	o, f = run(applied)
	if o.Success() || !strings.Contains(o.Summary(), "跃点数 目标 手动 25，当前 自动 (25)") {
		t.Errorf("metric automatic = %+v summary=%q", o, o.Summary())
	}
	// The metric reading is missing: unverified, not a success.
	applied.InterfaceMetric = netcfg.InterfaceMetric{}
	o, f = run(applied)
	if o.Success() || !strings.Contains(o.Summary(), "未验证：跃点数 手动 25") {
		t.Errorf("metric unread = %+v summary=%q", o, o.Summary())
	}
	// An invalid plan (the metric out of range) runs nothing at all.
	in.Request.InterfaceMetric = model.MetricSetting{Mode: model.ModeManual, Value: 0}
	bad := NewPlan(in, live)
	f = &fakeExecutor{}
	o = Execute(context.Background(), bad, f.exec(), fastOpts())
	if !o.Blocked || len(f.requests) != 0 || !strings.Contains(o.Err.Error(), "计划无效") {
		t.Errorf("invalid metric plan = %+v requests=%d", o, len(f.requests))
	}
}

func TestExecuteWaitsForTheLease(t *testing.T) {
	old := staticSample("192.168.1.20", "255.255.255.0", nil, nil)
	old.GUID = "abc"
	req := netcfg.Request{Adapter: "以太网", DHCP: true}
	in := intentOf(WriteFull, req, old)
	in.PrevStatic = "192.168.1.20"
	plan := NewPlan(in, old)
	if plan.Target.DHCP != true {
		t.Fatal("the target must be the DHCP switch")
	}
	// First the old address with DHCP on, then the lease. The post-switch
	// samples carry the DNS source the real List reads (automatic), so the
	// rest of the full target can be verified.
	lease := leaseSample("以太网", true, true, "192.168.1.33")
	lease.GUID = "abc"
	lease.DNSMode = netcfg.DNSConfig{Mode: model.ModeAuto}
	switched := leaseSample("以太网", true, true, "192.168.1.20")
	switched.GUID = "abc"
	switched.DNSMode = netcfg.DNSConfig{Mode: model.ModeAuto}
	f := &fakeExecutor{samples: func(n int) ([]netcfg.Adapter, error) {
		switch n {
		case 1:
			return []netcfg.Adapter{old}, nil
		case 2:
			return []netcfg.Adapter{switched}, nil
		}
		return []netcfg.Adapter{lease}, nil
	}}
	opts := fastOpts()
	opts.LeaseFirstDelay = 10 * time.Millisecond
	started := time.Now()
	o := Execute(context.Background(), plan, f.exec(), opts)
	if !o.Written || !o.Success() || o.Lease.Status != LeaseVerified || o.Lease.IP != "192.168.1.33" ||
		o.Result.AdapterName != "以太网" || o.Result.Status != StatusVerified {
		t.Errorf("lease = %+v", o)
	}
	if time.Since(started) < 10*time.Millisecond {
		t.Error("the first delay was not waited")
	}
	if got := o.Summary(); got != "已切换为自动获取（已验证），已获取 IP：192.168.1.33；已验证：DNS 自动获取" {
		t.Errorf("summary = %q", got)
	}
	// Switched, no lease in time: still the configuration's success, the
	// lease pending.
	f = &fakeExecutor{samples: func(n int) ([]netcfg.Adapter, error) {
		if n == 1 {
			return []netcfg.Adapter{old}, nil
		}
		noLease := leaseSample("以太网", true, true)
		noLease.GUID = "abc"
		noLease.DNSMode = netcfg.DNSConfig{Mode: model.ModeAuto}
		return []netcfg.Adapter{noLease}, nil
	}}
	lease.GUID = "abc"
	o = Execute(context.Background(), plan, f.exec(), fastOpts())
	if !o.Success() || o.Lease.Status != LeaseWaiting || o.Lease.LeaseGood() {
		t.Errorf("waiting = %+v", o)
	}
	// Never switched: not a success.
	f = &fakeExecutor{samples: func(n int) ([]netcfg.Adapter, error) {
		if n == 1 {
			return []netcfg.Adapter{old}, nil
		}
		still := staticSample("192.168.1.20", "255.255.255.0", nil, nil)
		still.GUID = "abc"
		return []netcfg.Adapter{still}, nil
	}}
	o = Execute(context.Background(), plan, f.exec(), fastOpts())
	if o.Success() || o.Lease.Status != LeaseNotSwitched || o.Written != true {
		t.Errorf("not switched = %+v", o)
	}
	if got := o.Summary(); got != "未切换为自动获取：网卡仍报告为静态配置（192.168.1.20）" {
		t.Errorf("summary = %q", got)
	}
}
