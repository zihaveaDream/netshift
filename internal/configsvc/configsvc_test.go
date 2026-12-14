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

// liveAdapter builds the adapter as a read would list it.
func liveAdapter(name string, dhcp bool, ips, masks, gateways, dns []string) netcfg.Adapter {
	return netcfg.Adapter{Name: name, Up: true, DHCP: dhcp, IPv4: ips, Masks: masks, Gateways: gateways, DNS: dns}
}

func staticRequest() netcfg.Request {
	return netcfg.Request{
		Adapter:  "以太网",
		IPv4:     []string{"192.168.1.10", "10.0.0.5"},
		Masks:    []string{"255.255.255.0", "255.255.255.128"},
		Gateways: []model.Gateway{{Addr: "192.168.1.1", Metric: 5}, {Addr: "10.0.0.1"}},
		DNS:      []string{"223.5.5.5", "114.114.114.114", "8.8.8.8"},
	}
}

func itemByField(d Diff, f Field) []Item {
	var out []Item
	for _, it := range d.Items {
		if it.Field == f {
			out = append(out, it)
		}
	}
	return out
}

func TestTargetsFollowTheWriteScope(t *testing.T) {
	full := FullTarget(staticRequest())
	if full.Scope != ScopeMode|ScopeAddresses|ScopeGateways|ScopeDNS || full.DHCP || full.DNSAuto || len(full.DNS) != 3 {
		t.Errorf("FullTarget = %+v", full)
	}
	dhcp := FullTarget(netcfg.Request{Adapter: "以太网", DHCP: true, DNS: []string{"1.1.1.1"}})
	if dhcp.Scope != ScopeMode|ScopeDNS || !dhcp.DHCP || !dhcp.DNSAuto || len(dhcp.DNS) != 0 {
		t.Errorf("FullTarget(dhcp) = %+v", dhcp)
	}
	addr := AddressTarget(staticRequest())
	if addr.Scope != ScopeMode|ScopeAddresses|ScopeGateways || len(addr.IPv4) != 2 || len(addr.Gateways) != 2 {
		t.Errorf("AddressTarget = %+v", addr)
	}
	addrDHCP := AddressTarget(netcfg.Request{Adapter: "以太网", DHCP: true})
	if addrDHCP.Scope != ScopeMode || !addrDHCP.DHCP || addrDHCP.DNSAuto {
		t.Errorf("AddressTarget(dhcp) = %+v", addrDHCP)
	}
	gw := GatewayTarget("以太网", []model.Gateway{{Addr: "192.168.1.1"}})
	if gw.Scope != ScopeGateways || gw.Adapter != "以太网" || len(gw.Gateways) != 1 {
		t.Errorf("GatewayTarget = %+v", gw)
	}
	dns := DNSTarget("以太网", []string{" 223.5.5.5 ", "", "114.114.114.114"})
	if dns.Scope != ScopeDNS || dns.DNSAuto || strings.Join(dns.DNS, ",") != "223.5.5.5,114.114.114.114" {
		t.Errorf("DNSTarget = %+v", dns)
	}
	dnsAuto := DNSTarget("以太网", nil)
	if !dnsAuto.DNSAuto || dnsAuto.comparable() || !full.comparable() || !dns.comparable() || !dhcp.comparable() || !gw.comparable() {
		t.Errorf("comparable: auto=%v full=%v dns=%v dhcp=%v gw=%v",
			dnsAuto.comparable(), full.comparable(), dns.comparable(), dhcp.comparable(), gw.comparable())
	}
	// The target holds its own copies: a later change to the request's slices
	// must not move the goalposts under a running wait.
	req := staticRequest()
	full = FullTarget(req)
	req.Gateways[0].Addr = "1.2.3.4"
	req.IPv4[0] = "1.2.3.4"
	if full.Gateways[0].Addr != "192.168.1.1" || full.IPv4[0] != "192.168.1.10" {
		t.Errorf("FullTarget aliases the request: %+v", full)
	}
}

func TestCompareFullStaticMatch(t *testing.T) {
	target := FullTarget(staticRequest())
	live := liveAdapter("以太网", false,
		[]string{"10.0.0.5", "192.168.1.10"}, []string{"255.255.255.128", "255.255.255.0"}, // Windows lists its own order
		[]string{"10.0.0.1", "192.168.1.1"}, // gateway order follows metrics, not the request
		[]string{"223.5.5.5", "114.114.114.114", "8.8.8.8"})
	d := Compare(target, live)
	// One item for the mode, one per address pair, one for the gateway set
	// and one for the DNS sequence.
	if !d.AllMatch() || d.HasChanges() || d.Compared() != 5 {
		t.Errorf("match: all=%v changes=%v compared=%d items=%+v", d.AllMatch(), d.HasChanges(), d.Compared(), d.Items)
	}
	if m, df, u, sk := d.counts(); m != 5 || df != 0 || u != 1 || sk != 0 {
		t.Errorf("counts = %d %d %d %d, want 5 0 1 0", m, df, u, sk)
	}
	if got := strings.Join(d.Unverified(), "|"); got != "网关跃点数 192.168.1.1|5" {
		t.Errorf("unverified = %q", got)
	}
	want := "静态；地址 192.168.1.10/255.255.255.0, 10.0.0.5/255.255.255.128；网关 192.168.1.1, 10.0.0.1；DNS 223.5.5.5, 114.114.114.114, 8.8.8.8"
	if got := d.matched(); got != want {
		t.Errorf("matched = %q\nwant   %q", got, want)
	}
}

func TestCompareAddressesPairByPair(t *testing.T) {
	target := FullTarget(staticRequest()) // 192.168.1.10/24 and 10.0.0.5/25
	live := liveAdapter("以太网", false,
		[]string{"192.168.1.10", "10.0.0.5", "192.168.1.99"},
		[]string{"255.255.255.0", "255.255.255.0", "255.255.255.0"},
		[]string{"192.168.1.1", "10.0.0.1"}, []string{"223.5.5.5", "114.114.114.114", "8.8.8.8"})
	d := Compare(target, live)
	items := itemByField(d, FieldAddress)
	if len(items) != 3 {
		t.Fatalf("address items = %+v", items)
	}
	if items[0].State != StateMatch || items[1].State != StateDiffer || items[1].Detail != "掩码不同" ||
		items[1].Actual != "10.0.0.5/255.255.255.0" {
		t.Errorf("pair items = %+v", items)
	}
	if items[2].State != StateDiffer || items[2].Detail != "多出 1 个地址" || items[2].Actual != "192.168.1.99/255.255.255.0" || items[2].Target != "" {
		t.Errorf("extra address item = %+v", items[2])
	}
	if !d.HasChanges() || d.AllMatch() {
		t.Error("a wrong mask and an extra address must count as changes")
	}

	// The address missing altogether.
	live.IPv4, live.Masks = []string{"192.168.1.10"}, []string{"255.255.255.0"}
	d = Compare(target, live)
	items = itemByField(d, FieldAddress)
	if len(items) != 2 || items[1].State != StateDiffer || items[1].Actual != "" || items[1].Detail != "" {
		t.Errorf("missing address item = %+v", items)
	}
	if got := d.differences(); !strings.Contains(got, "地址 目标 10.0.0.5/255.255.255.128，当前 无") {
		t.Errorf("differences = %q", got)
	}
}

func TestCompareGatewaysAsASet(t *testing.T) {
	target := FullTarget(netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"},
		Gateways: []model.Gateway{{Addr: "192.168.1.1"}, {Addr: "10.0.0.1"}}})
	live := liveAdapter("以太网", false, []string{"192.168.1.10"}, []string{"255.255.255.0"}, []string{"10.0.0.1", "192.168.1.1"}, nil)
	if it := itemByField(Compare(target, live), FieldGateway)[0]; it.State != StateMatch {
		t.Errorf("same set, other order = %+v", it)
	}
	live.Gateways = []string{"192.168.1.1"}
	it := itemByField(Compare(target, live), FieldGateway)[0]
	if it.State != StateDiffer || it.Detail != "缺少 10.0.0.1" {
		t.Errorf("missing gateway = %+v", it)
	}
	live.Gateways = []string{"192.168.1.1", "10.0.0.1", "10.9.9.9"}
	it = itemByField(Compare(target, live), FieldGateway)[0]
	if it.State != StateDiffer || it.Detail != "多出 10.9.9.9" {
		t.Errorf("extra gateway = %+v", it)
	}
	// No gateway asked, one listed.
	target.Gateways = nil
	it = itemByField(Compare(target, live), FieldGateway)[0]
	if it.State != StateDiffer || it.Detail != "目标无网关" || it.Target != "无" {
		t.Errorf("no gateway asked = %+v", it)
	}
	// No gateway asked, none listed.
	live.Gateways = nil
	it = itemByField(Compare(target, live), FieldGateway)[0]
	if it.State != StateMatch || it.Target != "无" || it.Actual != "无" {
		t.Errorf("no gateway either side = %+v", it)
	}
}

func TestCompareDNSInOrder(t *testing.T) {
	target := FullTarget(netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"},
		DNS: []string{"223.5.5.5", "114.114.114.114"}})
	live := liveAdapter("以太网", false, []string{"192.168.1.10"}, []string{"255.255.255.0"}, nil, []string{"114.114.114.114", "223.5.5.5"})
	it := itemByField(Compare(target, live), FieldDNS)[0]
	if it.State != StateDiffer || it.Detail != "顺序不同" {
		t.Errorf("swapped DNS = %+v", it)
	}
	live.DNS = []string{"223.5.5.5", "114.114.114.114", "8.8.8.8"}
	it = itemByField(Compare(target, live), FieldDNS)[0]
	if it.State != StateDiffer || it.Detail != "第 3 个起不同" {
		t.Errorf("extra DNS = %+v", it)
	}
	live.DNS = []string{"223.5.5.5", "8.8.8.8", "114.114.114.114"}
	it = itemByField(Compare(target, live), FieldDNS)[0]
	if it.State != StateDiffer || it.Detail != "第 2 个起不同" {
		t.Errorf("second DNS differs = %+v", it)
	}
	live.DNS = []string{"223.5.5.5", "114.114.114.114"}
	it = itemByField(Compare(target, live), FieldDNS)[0]
	if it.State != StateMatch {
		t.Errorf("same DNS = %+v", it)
	}
}

func TestCompareStaysWithinScope(t *testing.T) {
	lease := liveAdapter("以太网", true, []string{"169.254.1.1"}, []string{"255.255.0.0"}, []string{"192.168.1.1"}, []string{"223.5.5.5", "114.114.114.114"})

	// A DNS-only write: mode, address and gateways are skipped even though
	// they differ from what a full request would ask.
	dns := DNSTarget("以太网", []string{"223.5.5.5", "114.114.114.114"})
	d := Compare(dns, lease)
	if !d.AllMatch() || d.Compared() != 1 {
		t.Errorf("DNS-only: all=%v compared=%d items=%+v", d.AllMatch(), d.Compared(), d.Items)
	}
	if m, _, u, sk := d.counts(); m != 1 || u != 0 || sk != 3 {
		t.Errorf("DNS-only counts = %d %d %d, want 1 0 3", m, u, sk)
	}

	// A gateway-only write on a DHCP adapter: the mode is not looked at.
	gw := GatewayTarget("以太网", []model.Gateway{{Addr: "192.168.1.1"}})
	d = Compare(gw, lease)
	if !d.AllMatch() || d.Compared() != 1 {
		t.Errorf("gateway-only: all=%v compared=%d items=%+v", d.AllMatch(), d.Compared(), d.Items)
	}

	// An address-page write: DNS is skipped, so the lease's servers do not
	// count against it; the mode is in scope, as AddressCommands sets static.
	static := lease
	static.DHCP = false
	addr := AddressTarget(netcfg.Request{Adapter: "以太网", IPv4: []string{"169.254.1.1"}, Masks: []string{"255.255.0.0"},
		Gateways: []model.Gateway{{Addr: "192.168.1.1"}}})
	d = Compare(addr, static)
	if !d.AllMatch() || d.Compared() != 3 {
		t.Errorf("address page: all=%v compared=%d items=%+v", d.AllMatch(), d.Compared(), d.Items)
	}
	if m, _, _, sk := d.counts(); m != 3 || sk != 1 {
		t.Errorf("address page counts = %d %d, want 3 1", m, sk)
	}
	d = Compare(addr, lease)
	if d.AllMatch() || itemByField(d, FieldMode)[0].State != StateDiffer {
		t.Errorf("address page on a DHCP adapter must fault the mode: %+v", d.Items)
	}
}

func TestCompareModeAndUnverifiableFields(t *testing.T) {
	// Static asked, DHCP still on: the mode differs; the rest may match.
	target := FullTarget(netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"},
		DNS: []string{"223.5.5.5"}})
	live := liveAdapter("以太网", true, []string{"192.168.1.10"}, []string{"255.255.255.0"}, nil, []string{"223.5.5.5"})
	d := Compare(target, live)
	it := itemByField(d, FieldMode)[0]
	if it.State != StateDiffer || it.Target != "静态" || it.Actual != "自动获取" {
		t.Errorf("mode item = %+v", it)
	}
	if d.AllMatch() || d.Compared() != 4 || !d.HasChanges() {
		t.Errorf("mode mismatch: all=%v compared=%d", d.AllMatch(), d.Compared())
	}

	// DHCP asked: the mode is compared and the DNS source is unverified.
	dhcp := FullTarget(netcfg.Request{Adapter: "以太网", DHCP: true, DNS: []string{"1.1.1.1"}})
	d = Compare(dhcp, live)
	if !d.AllMatch() || d.Compared() != 1 {
		t.Errorf("dhcp: all=%v compared=%d items=%+v", d.AllMatch(), d.Compared(), d.Items)
	}
	src := itemByField(d, FielDDNSSource)
	if len(src) != 1 || src[0].State != StateUnknown || src[0].Target != "自动获取" || src[0].Actual != "223.5.5.5" {
		t.Errorf("dns source item = %+v", src)
	}
	if got := strings.Join(d.Unverified(), "|"); got != "DNS 来源 自动获取" {
		t.Errorf("unverified = %q", got)
	}

	// Gateway metrics are not in the list, whatever the gateways say.
	withMetric := FullTarget(netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"},
		Gateways: []model.Gateway{{Addr: "192.168.1.1", Metric: 5}, {Addr: "10.0.0.1", Metric: 0}}})
	live.DHCP = false
	live.Gateways = []string{"192.168.1.1", "10.0.0.1"}
	live.DNS = nil
	d = Compare(withMetric, live)
	if !d.AllMatch() {
		t.Errorf("metric target: all=%v items=%+v", d.AllMatch(), d.Items)
	}
	met := itemByField(d, FieldGatewayMetric)
	if len(met) != 1 || met[0].State != StateUnknown || met[0].Target != "192.168.1.1|5" {
		t.Errorf("metric item = %+v", met)
	}

	// State names, for the reports.
	if StateMatch.String() != "符合" || StateDiffer.String() != "不符" || StateUnknown.String() != "未验证" || StateSkipped.String() != "未改动" {
		t.Error("State.String names changed")
	}
}

// scriptedReadback returns the samples in order, repeating the last one, and
// fails with errs' last entry from that call on (a nil entry is a good read).
type scriptedReadback struct {
	samples []netcfg.Adapter
	errs    []error
	calls   int
	list    []netcfg.Adapter // the other adapters in every sample
}

func (s *scriptedReadback) read() ([]netcfg.Adapter, error) {
	i := s.calls
	if i >= len(s.samples) {
		i = len(s.samples) - 1
	}
	e := s.calls
	if len(s.errs) > 0 {
		if e >= len(s.errs) {
			e = len(s.errs) - 1
		}
	} else {
		e = -1
	}
	s.calls++
	if e >= 0 && s.errs[e] != nil {
		return nil, s.errs[e]
	}
	return append(append([]netcfg.Adapter(nil), s.list...), s.samples[i]), nil
}

func staticSample(ip, mask string, gateways, dns []string) netcfg.Adapter {
	return liveAdapter("以太网", false, []string{ip}, []string{mask}, gateways, dns)
}

func TestWaitVerifiedOnceTheStateSettles(t *testing.T) {
	target := FullTarget(netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"},
		Gateways: []model.Gateway{{Addr: "192.168.1.1"}}, DNS: []string{"223.5.5.5"}})
	// The first sample still shows the old address, the second the new one.
	rb := &scriptedReadback{list: []netcfg.Adapter{{Name: "WLAN", Up: true}},
		samples: []netcfg.Adapter{
			staticSample("192.168.1.20", "255.255.255.0", []string{"192.168.1.1"}, []string{"223.5.5.5"}),
			staticSample("192.168.1.10", "255.255.255.0", []string{"192.168.1.1"}, []string{"223.5.5.5"}),
		}}
	updates := 0
	res := Wait(context.Background(), target, rb.read, Options{Interval: 5 * time.Millisecond,
		OnUpdate: func([]netcfg.Adapter) { updates++ }})
	if res.Status != StatusVerified || res.Samples != 2 || !res.Found || !res.LatestOK || !res.Seen || res.Failed != 0 {
		t.Errorf("result = %+v", res)
	}
	if updates != 1 {
		t.Errorf("onUpdate called %d times, want 1 (the old state)", updates)
	}
	if res.Adapter.CurrentIP() != "192.168.1.10" || len(res.List) != 2 || res.AdapterName != "以太网" {
		t.Errorf("adapter/list = %+v / %d", res.Adapter, len(res.List))
	}
	if s := res.Summary(); s != "已验证：静态；地址 192.168.1.10/255.255.255.0；网关 192.168.1.1；DNS 223.5.5.5" {
		t.Errorf("summary = %q", s)
	}
	if res.Status.String() != "已验证" || res.Diff.Compared() != 4 {
		t.Errorf("status string %q compared %d", res.Status, res.Diff.Compared())
	}
}

func TestWaitTimeoutTellsPartialFromMismatch(t *testing.T) {
	// The address lands, the gateway never does: partial.
	target := FullTarget(netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"},
		Gateways: []model.Gateway{{Addr: "192.168.1.1"}}, DNS: []string{"223.5.5.5"}})
	rb := &scriptedReadback{samples: []netcfg.Adapter{staticSample("192.168.1.10", "255.255.255.0", []string{"192.168.1.254"}, []string{"223.5.5.5"})}}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	res := Wait(ctx, target, rb.read, Options{Interval: 5 * time.Millisecond})
	if res.Status != StatusPartial || !res.Found || !res.LatestOK || res.Samples < 2 || res.Elapsed < 40*time.Millisecond {
		t.Errorf("partial result = %+v", res)
	}
	if s := res.Summary(); s != "部分生效（3/4 项符合）：网关 目标 192.168.1.1，当前 192.168.1.254" {
		t.Errorf("partial summary = %q", s)
	}

	// Nothing lands: mismatch, with every field spelled out.
	rb = &scriptedReadback{samples: []netcfg.Adapter{liveAdapter("以太网", true, []string{"192.168.1.20"}, []string{"255.255.255.0"}, nil, nil)}}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel2()
	res = Wait(ctx2, target, rb.read, Options{Interval: 5 * time.Millisecond})
	if res.Status != StatusMismatch || !res.Found {
		t.Errorf("mismatch result = %+v", res)
	}
	if s := res.Summary(); s != "未生效（0/5 项符合）：模式 目标 静态，当前 自动获取；地址 目标 192.168.1.10/255.255.255.0，当前 无；地址 目标 无，当前 192.168.1.20/255.255.255.0（多出 1 个地址）；网关 目标 192.168.1.1，当前 无；DNS 目标 223.5.5.5，当前 无" {
		t.Errorf("mismatch summary = %q", s)
	}
	if res.Status.String() != "未生效" || StatusPartial.String() != "部分生效" || StatusUnknown.String() != "回读未知" || StatusCanceled.String() != "已取消" {
		t.Error("status names changed")
	}
}

func TestWaitUnknownWhenTheAdapterIsNotInTheLatestSample(t *testing.T) {
	target := FullTarget(netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}})

	// Never listed.
	rb := &scriptedReadback{samples: []netcfg.Adapter{{Name: "WLAN", Up: true}}}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	res := Wait(ctx, target, rb.read, Options{Interval: 5 * time.Millisecond})
	if res.Status != StatusUnknown || res.Seen || res.Found || !res.LatestOK || res.Diff.Compared() != 0 {
		t.Errorf("never listed = %+v", res)
	}
	if s := res.Summary(); s != "回读未知：网卡 [以太网] 未出现在网卡列表中" {
		t.Errorf("summary = %q", s)
	}

	// Listed with the old address at first, gone from the fresh list
	// afterwards: the old sample is a picture, not a verdict, and must not
	// pass for one. The picture still describes the old address (missing,
	// and one extra) for the UI to show.
	rb = &scriptedReadback{samples: []netcfg.Adapter{staticSample("192.168.1.20", "255.255.255.0", nil, nil), {Name: "WLAN", Up: true}}}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel2()
	res = Wait(ctx2, target, rb.read, Options{Interval: 5 * time.Millisecond})
	if res.Status != StatusUnknown || !res.Seen || res.Found || res.Samples < 2 || res.Diff.Compared() != 5 {
		t.Errorf("listed then gone = %+v", res)
	}
	if s := res.Summary(); s != "回读未知：网卡 [以太网] 不在最新列表中" {
		t.Errorf("summary = %q", s)
	}
	// The old picture is still there for the UI to show, labelled as old by
	// Found being false.
	if res.Adapter.CurrentIP() != "192.168.1.20" || res.Diff.AllMatch() {
		t.Errorf("old sample = %+v / %+v", res.Adapter, res.Diff.Items)
	}

	// The read fails from the second sample on.
	rb = &scriptedReadback{samples: []netcfg.Adapter{staticSample("192.168.1.20", "255.255.255.0", nil, nil)},
		errs: []error{nil, errors.New("GetAdaptersAddresses: 拒绝访问")}}
	ctx3, cancel3 := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel3()
	res = Wait(ctx3, target, rb.read, Options{Interval: 5 * time.Millisecond})
	if res.Status != StatusUnknown || !res.Seen || res.Found || res.LatestOK || res.ReadErr == nil || res.Failed != res.Samples-1 || !res.Sampled {
		t.Errorf("read fails later = %+v", res)
	}
	if s := res.Summary(); s != "回读未知：最新读取失败（GetAdaptersAddresses: 拒绝访问），仅有旧样本" {
		t.Errorf("summary = %q", s)
	}

	// Every read fails.
	rb = &scriptedReadback{samples: []netcfg.Adapter{{Name: "x"}}, errs: []error{errors.New("down")}}
	ctx4, cancel4 := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel4()
	res = Wait(ctx4, target, rb.read, Options{Interval: 5 * time.Millisecond})
	if res.Status != StatusUnknown || res.Sampled || res.Seen || res.List != nil || res.Samples < 2 || res.Failed != res.Samples {
		t.Errorf("all reads fail = %+v", res)
	}
	if s := res.Summary(); s != "回读未知：读取网卡列表失败（down）" {
		t.Errorf("summary = %q", s)
	}
}

func TestWaitCanceledAndNothingToCompare(t *testing.T) {
	target := FullTarget(netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}})
	rb := &scriptedReadback{samples: []netcfg.Adapter{staticSample("192.168.1.20", "255.255.255.0", nil, nil)}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan Result, 1)
	go func() { done <- Wait(ctx, target, rb.read, Options{Interval: time.Second}) }()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case res := <-done:
		if res.Status != StatusCanceled || res.Samples != 1 || res.Summary() != "已取消" || !res.Seen {
			t.Errorf("canceled = %+v", res)
		}
	case <-time.After(time.Second):
		t.Fatal("the wait kept running after it was cancelled")
	}

	// DNS back to automatic: the list cannot confirm the source, so one
	// sample is taken and the outcome is Verified with the source listed as
	// unverified (or Unknown without the adapter, or when the read fails).
	auto := DNSTarget("以太网", nil)
	rb = &scriptedReadback{samples: []netcfg.Adapter{liveAdapter("以太网", false, nil, nil, nil, []string{"223.5.5.5"})}}
	res := Wait(context.Background(), auto, rb.read, Options{})
	if res.Status != StatusVerified || res.Samples != 1 || rb.calls != 1 || res.Diff.Compared() != 0 || !res.Found {
		t.Errorf("dns auto = %+v calls=%d", res, rb.calls)
	}
	if s := res.Summary(); s != "没有可回读的字段；未验证：DNS 来源 自动获取" {
		t.Errorf("summary = %q", s)
	}
	if len(res.Unverified()) != 1 {
		t.Errorf("unverified = %v", res.Unverified())
	}
	rb = &scriptedReadback{samples: []netcfg.Adapter{{Name: "WLAN"}}}
	res = Wait(context.Background(), auto, rb.read, Options{})
	if res.Status != StatusUnknown || res.Samples != 1 || rb.calls != 1 || res.Found {
		t.Errorf("dns auto, adapter missing = %+v calls=%d", res, rb.calls)
	}
	rb = &scriptedReadback{samples: []netcfg.Adapter{{Name: "x"}}, errs: []error{errors.New("down")}}
	res = Wait(context.Background(), auto, rb.read, Options{})
	if res.Status != StatusUnknown || res.Samples != 1 || rb.calls != 1 || !strings.Contains(res.Summary(), "down") {
		t.Errorf("dns auto, read fails = %+v calls=%d", res, rb.calls)
	}
}

func TestWaitFlagsADownAdapter(t *testing.T) {
	target := FullTarget(netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}})
	down := staticSample("192.168.1.10", "255.255.255.0", nil, nil)
	down.Up = false
	rb := &scriptedReadback{samples: []netcfg.Adapter{down}}
	res := Wait(context.Background(), target, rb.read, Options{})
	if res.Status != StatusVerified {
		t.Errorf("a down adapter holding the address still verifies the configuration: %+v", res)
	}
	if s := res.Summary(); s != "已验证：静态；地址 192.168.1.10/255.255.255.0；网卡未连接" {
		t.Errorf("summary = %q", s)
	}
}

// TestWaitNeverJudgesTheOldSample is the regression for a wait that accepts
// an earlier sample once the read stops producing fresh ones.
func TestWaitNeverJudgesTheOldSample(t *testing.T) {
	// The old sample matches except for the gateway, which never shows up
	// because the reads fail from the second one on: the wait must not settle
	// on the old picture, neither as partial nor as anything else.
	target := FullTarget(netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"},
		Gateways: []model.Gateway{{Addr: "192.168.1.1"}}})
	rb := &scriptedReadback{samples: []netcfg.Adapter{staticSample("192.168.1.10", "255.255.255.0", []string{"192.168.1.254"}, nil)},
		errs: []error{nil, errors.New("boom")}}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	res := Wait(ctx, target, rb.read, Options{Interval: 5 * time.Millisecond})
	m, df, _, _ := res.Diff.counts()
	if res.Status != StatusUnknown || m != 3 || df != 1 || res.Found {
		t.Errorf("result = %+v matched=%d differed=%d", res, m, df)
	}
}

func BenchmarkConfigDiff(b *testing.B) {
	target := FullTarget(staticRequest())
	live := liveAdapter("以太网", false,
		[]string{"10.0.0.5", "192.168.1.10", "192.168.1.99"}, []string{"255.255.255.128", "255.255.255.0", "255.255.255.0"},
		[]string{"10.0.0.1", "192.168.1.1"}, []string{"223.5.5.5", "114.114.114.114", "8.8.8.8"})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if d := Compare(target, live); !d.HasChanges() {
			b.Fatal("the sample differs from the target")
		}
	}
}
