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
	if addr.Scope != ScopeMode|ScopeAddresses|ScopeGateways || len(addr.IPv4) != 2 || len(addr.Gateways) != 2 || addr.DNSAuto {
		t.Errorf("AddressTarget = %+v", addr)
	}
	// A static request without DNS servers: SetDNSCommands falls back to
	// source=dhcp, so the DNS source is what the write asked for and the list
	// cannot confirm, exactly as for the DNS page set to automatic.
	noDNS := FullTarget(netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}})
	if noDNS.Scope != ScopeMode|ScopeAddresses|ScopeGateways|ScopeDNS || !noDNS.DNSAuto || noDNS.DHCP || len(noDNS.DNS) != 0 {
		t.Errorf("FullTarget(static, no DNS) = %+v", noDNS)
	}
	if !noDNS.comparable() {
		t.Error("a static request without DNS still has its mode and addresses to compare")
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
	// The manual list's source is read by the real List; the gateway metric
	// is the one unread field this test leaves unknown.
	live.DNSMode = netcfg.DNSConfig{Mode: model.ModeManual, Servers: append([]string(nil), live.DNS...)}
	d := Compare(target, live)
	// One item for the mode, one per address pair, one for the gateway set
	// and one for the DNS sequence.
	if !d.AllMatch() || d.HasChanges() || d.Compared() != 5 {
		t.Errorf("match: all=%v changes=%v compared=%d items=%+v", d.AllMatch(), d.HasChanges(), d.Compared(), d.Items)
	}
	if m, df, u, sk := d.counts(); m != 5 || df != 0 || u != 1 || sk != 1 {
		t.Errorf("counts = %d %d %d %d, want 5 0 1 1 (one gateway metric unread, the interface metric out of scope)", m, df, u, sk)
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
	if got := d.Differences(); !strings.Contains(got, "地址 目标 10.0.0.5/255.255.255.128，当前 无") {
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
	// The DNS-only check needs the source reading to tell manual from
	// automatic: the fixture explicitly holds the manual source List reads.
	lease.DNSMode = netcfg.DNSConfig{Mode: model.ModeManual, Servers: append([]string(nil), lease.DNS...)}

	// A DNS-only write: mode, address and gateways are skipped even though
	// they differ from what a full request would ask.
	dns := DNSTarget("以太网", []string{"223.5.5.5", "114.114.114.114"})
	d := Compare(dns, lease)
	if !d.AllMatch() || d.Compared() != 1 {
		t.Errorf("DNS-only: all=%v compared=%d items=%+v", d.AllMatch(), d.Compared(), d.Items)
	}
	if m, _, u, sk := d.counts(); m != 1 || u != 0 || sk != 4 {
		t.Errorf("DNS-only counts = %d %d %d, want 1 0 4 (mode, addresses, gateways and the metric kept)", m, u, sk)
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
	if m, _, _, sk := d.counts(); m != 3 || sk != 2 {
		t.Errorf("address page counts = %d %d, want 3 2 (DNS and the metric kept)", m, sk)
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
	src := itemByField(d, FieldDNSSource)
	if len(src) != 1 || src[0].State != StateUnknown || src[0].Target != "自动获取" || src[0].Actual != "未知" {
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
	ad := liveAdapter("以太网", false, []string{ip}, []string{mask}, gateways, dns)
	// The real List reads the DNS source with the servers: a static adapter
	// carrying a manual list reads as mode manual. Tests that need an unread
	// source clear DNSMode explicitly.
	if len(dns) > 0 {
		ad.DNSMode = netcfg.DNSConfig{Mode: model.ModeManual, Servers: append([]string(nil), dns...)}
	}
	return ad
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

	// Never listed: reads happened and the adapter was in none of them, which
	// is an unknown read-back, not the timeout of a wait that never read.
	rb := &scriptedReadback{samples: []netcfg.Adapter{{Name: "WLAN", Up: true}}}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	res := Wait(ctx, target, rb.read, Options{Interval: 5 * time.Millisecond})
	if res.Status != StatusUnknown || res.Seen || res.Found || !res.LatestOK || res.Diff.Compared() != 0 || res.Samples == 0 || res.Late {
		t.Errorf("never listed = %+v", res)
	}
	if s := res.Summary(); s != "回读未知：网卡 [以太网] 未出现在网卡列表中" {
		t.Errorf("summary = %q", s)
	}

	// Listed with the old address at first, gone from the fresh list
	// afterwards: the old sample is a picture, not a verdict, and must not
	// pass for one. The picture still describes the old address (missing,
	// and one extra) for the UI to show; the DNS source is not compared.
	rb = &scriptedReadback{samples: []netcfg.Adapter{staticSample("192.168.1.20", "255.255.255.0", nil, nil), {Name: "WLAN", Up: true}}}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel2()
	res = Wait(ctx2, target, rb.read, Options{Interval: 5 * time.Millisecond})
	if res.Status != StatusUnknown || !res.Seen || res.Found || res.Samples < 2 || res.Diff.Compared() != 4 {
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
	// sample is taken and the outcome is Unverified with the source listed
	// as what could not be checked (or Unknown without the adapter, or when
	// the read fails). Nothing was verified, so nothing is a success.
	auto := DNSTarget("以太网", nil)
	rb = &scriptedReadback{samples: []netcfg.Adapter{liveAdapter("以太网", false, nil, nil, nil, []string{"223.5.5.5"})}}
	res := Wait(context.Background(), auto, rb.read, Options{})
	if res.Status != StatusUnverified || res.Status.Success() || res.Samples != 1 || rb.calls != 1 || res.Diff.Compared() != 0 || !res.Found {
		t.Errorf("dns auto = %+v calls=%d", res, rb.calls)
	}
	if s := res.Summary(); s != "未验证：DNS 来源 自动获取（DNS 来源未读取，无法确认已改为自动获取）" {
		t.Errorf("summary = %q", s)
	}
	if len(res.Unverified()) != 1 || res.Status.String() != "未验证" {
		t.Errorf("unverified = %v, name %q", res.Unverified(), res.Status.String())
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
	target := FullTarget(netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}, DNS: []string{"223.5.5.5"}})
	down := staticSample("192.168.1.10", "255.255.255.0", nil, []string{"223.5.5.5"})
	down.Up = false
	rb := &scriptedReadback{samples: []netcfg.Adapter{down}}
	res := Wait(context.Background(), target, rb.read, Options{})
	if res.Status != StatusVerified {
		t.Errorf("a down adapter holding the address still verifies the configuration: %+v", res)
	}
	if s := res.Summary(); s != "已验证：静态；地址 192.168.1.10/255.255.255.0；DNS 223.5.5.5；网卡未连接" {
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
	m, df, u, _ := res.Diff.counts()
	if res.Status != StatusUnknown || m != 2 || df != 1 || u != 1 || res.Found {
		t.Errorf("result = %+v matched=%d differed=%d unknown=%d", res, m, df, u)
	}
}

// TestWaitSeparatesVerifiedFromPartiallyVerified pins the product rule that
// only a write with nothing left unread is a success: what the adapter list
// can show must match, and what it cannot show (the DNS source, a gateway
// metric) keeps the outcome at partial verification, however briefly the
// readable part settled.
func TestWaitSeparatesVerifiedFromPartiallyVerified(t *testing.T) {
	// Fully readable: static with DNS servers and a gateway without metric.
	full := FullTarget(netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"},
		Gateways: []model.Gateway{{Addr: "192.168.1.1"}}, DNS: []string{"223.5.5.5", "114.114.114.114"}})
	// Static without DNS servers: Windows falls back to source=dhcp, and
	// the lease's servers (whatever they are) must not be compared with an
	// empty list, nor must the source pass as confirmed.
	noDNS := FullTarget(netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"},
		Gateways: []model.Gateway{{Addr: "192.168.1.1"}}})
	// A gateway with a metric: the address is readable, the metric is not.
	metric := FullTarget(netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"},
		Gateways: []model.Gateway{{Addr: "192.168.1.1", Metric: 5}}, DNS: []string{"223.5.5.5"}})
	// The lease hands out servers the static request never asked for.
	live := liveAdapter("以太网", false, []string{"192.168.1.10"}, []string{"255.255.255.0"}, []string{"192.168.1.1"},
		[]string{"192.168.1.1", "114.114.114.114"})

	verified := Wait(context.Background(), full, (&scriptedReadback{samples: []netcfg.Adapter{
		staticSample("192.168.1.20", "255.255.255.0", nil, nil),
		staticSample("192.168.1.10", "255.255.255.0", []string{"192.168.1.1"}, []string{"223.5.5.5", "114.114.114.114"}),
	}}).read, Options{Interval: 5 * time.Millisecond})
	if verified.Status != StatusVerified || !verified.Status.Success() || verified.Samples != 2 || len(verified.Unverified()) != 0 {
		t.Errorf("fully readable = %+v", verified)
	}
	if s := verified.Summary(); s != "已验证：静态；地址 192.168.1.10/255.255.255.0；网关 192.168.1.1；DNS 223.5.5.5, 114.114.114.114" {
		t.Errorf("summary = %q", s)
	}

	// Partially verified: settles on the first sample (nothing to wait for),
	// and is not a success.
	rb := &scriptedReadback{samples: []netcfg.Adapter{live}}
	partial := Wait(context.Background(), noDNS, rb.read, Options{Interval: 5 * time.Millisecond})
	if partial.Status != StatusPartialVerified || partial.Status.Success() || partial.Samples != 1 || rb.calls != 1 ||
		partial.Diff.Compared() != 3 || strings.Join(partial.Unverified(), "|") != "DNS 来源 自动获取" {
		t.Errorf("static without DNS = %+v calls=%d", partial, rb.calls)
	}
	if s := partial.Summary(); s != "部分验证：已确认 静态；地址 192.168.1.10/255.255.255.0；网关 192.168.1.1；未验证：DNS 来源 自动获取（DNS 来源未读取，无法确认已改为自动获取）" {
		t.Errorf("summary = %q", s)
	}
	// The lease's servers were not compared with the empty list: no DNS item
	// carries them.
	for _, it := range partial.Diff.Items {
		if it.Field == FieldDNS && it.State == StateDiffer {
			t.Errorf("the lease's DNS was compared with the empty target: %+v", it)
		}
	}

	metricLive := staticSample("192.168.1.10", "255.255.255.0", []string{"192.168.1.1"}, []string{"223.5.5.5"})
	rb = &scriptedReadback{samples: []netcfg.Adapter{metricLive}}
	partial = Wait(context.Background(), metric, rb.read, Options{Interval: 5 * time.Millisecond})
	if partial.Status != StatusPartialVerified || partial.Samples != 1 || partial.Diff.Compared() != 4 ||
		strings.Join(partial.Unverified(), "|") != "网关跃点数 192.168.1.1|5" {
		t.Errorf("gateway with metric = %+v", partial)
	}
	if s := partial.Summary(); s != "部分验证：已确认 静态；地址 192.168.1.10/255.255.255.0；网关 192.168.1.1；DNS 223.5.5.5；未验证：网关跃点数 192.168.1.1|5（网关跃点数未读取）" {
		t.Errorf("summary = %q", s)
	}

	// Status names, for the reports.
	if StatusPartialVerified.String() != "部分验证" || StatusTimeout.String() != "验证超时" || StatusVerified.Success() != true ||
		StatusPartial.Success() || StatusMismatch.Success() || StatusUnknown.Success() || StatusCanceled.Success() || StatusTimeout.Success() {
		t.Error("status names or Success changed")
	}
}

// TestWaitCancellationIsControllable checks the context checks around every
// read: a context already done takes no sample, one that ends during a read
// keeps that read for diagnosis without judging it or reporting it, and the
// wait never reports success after the context ended.
func TestWaitCancellationIsControllable(t *testing.T) {
	target := FullTarget(netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}, DNS: []string{"223.5.5.5"}})
	applied := staticSample("192.168.1.10", "255.255.255.0", nil, []string{"223.5.5.5"})

	// Cancelled before the wait: no read at all, nothing to show.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rb := &scriptedReadback{samples: []netcfg.Adapter{applied}}
	updates := 0
	res := Wait(ctx, target, rb.read, Options{OnUpdate: func([]netcfg.Adapter) { updates++ }})
	if res.Status != StatusCanceled || res.Samples != 0 || rb.calls != 0 || res.Found || res.Late || updates != 0 || res.Summary() != "已取消" {
		t.Errorf("pre-cancelled = %+v calls=%d", res, rb.calls)
	}

	// Expired before the wait: no read is taken, and the verdict is the
	// same whichever path would have taken it: a deadline that was already
	// gone is a verification timeout, not an unknown read-back (the earlier
	// assertion here said Unknown for a comparable target and Timeout for
	// one with nothing to compare; the two paths now agree, and Unknown is
	// kept for reads that did happen and could not show the adapter).
	ctx2, cancel2 := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel2()
	res = Wait(ctx2, target, rb.read, Options{})
	if res.Status != StatusTimeout || res.Samples != 0 || rb.calls != 0 || res.Found || res.Late ||
		res.Summary() != "验证超时：等待已结束，未读取网卡列表" {
		t.Errorf("pre-expired = %+v calls=%d", res, rb.calls)
	}
	// The same for a target with nothing to compare.
	res = Wait(ctx2, DNSTarget("以太网", nil), rb.read, Options{})
	if res.Status != StatusTimeout || res.Samples != 0 || rb.calls != 0 || res.Summary() != "验证超时：等待已结束，未读取网卡列表" {
		t.Errorf("pre-expired, nothing to compare = %+v calls=%d", res, rb.calls)
	}

	// Cancelled while the read is in flight: the read finishes and is kept
	// for diagnosis (the adapter is there, the diff describes it), but it is
	// late, so it is not a verdict, not a success, and reaches no callback.
	entered := make(chan struct{})
	release := make(chan struct{})
	ctx3, cancel3 := context.WithCancel(context.Background())
	defer cancel3()
	updates = 0
	done := make(chan Result, 1)
	go func() {
		done <- Wait(ctx3, target, func() ([]netcfg.Adapter, error) {
			close(entered)
			<-release
			return []netcfg.Adapter{applied}, nil
		}, Options{Interval: 5 * time.Millisecond, OnUpdate: func([]netcfg.Adapter) { updates++ }})
	}()
	<-entered
	cancel3()
	close(release)
	select {
	case res = <-done:
		if res.Status != StatusCanceled || res.Late != true || res.Samples != 1 || !res.Found || !res.LatestOK ||
			res.Diff.Compared() != 4 || updates != 0 {
			t.Errorf("cancelled during read = %+v updates=%d", res, updates)
		}
		if res.Status.Success() {
			t.Error("a read that outlived a cancelled wait must not be a success")
		}
	case <-time.After(time.Second):
		t.Fatal("the wait did not return after the read was released")
	}

	// The deadline passes during the read and the read matches: kept as a
	// diagnostic timeout, not a success.
	ctx4, cancel4 := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel4()
	entered2 := make(chan struct{})
	release2 := make(chan struct{})
	done2 := make(chan Result, 1)
	go func() {
		done2 <- Wait(ctx4, target, func() ([]netcfg.Adapter, error) {
			close(entered2)
			<-release2
			return []netcfg.Adapter{applied}, nil
		}, Options{Interval: 5 * time.Millisecond})
	}()
	<-entered2
	time.Sleep(30 * time.Millisecond) // let the deadline pass
	close(release2)
	select {
	case res = <-done2:
		if res.Status != StatusTimeout || !res.Late || res.Status.Success() || !res.Found || res.Diff.Compared() != 4 {
			t.Errorf("deadline during read = %+v", res)
		}
		if s := res.Summary(); s != "验证超时：期限后返回的读取已符合目标（静态；地址 192.168.1.10/255.255.255.0；DNS 223.5.5.5）" {
			t.Errorf("summary = %q", s)
		}
	case <-time.After(time.Second):
		t.Fatal("the wait did not return after the read was released")
	}
}

// TestSampleOnceElapsedCoversTheRead checks that a single-sample outcome
// reports the time the read took, not the time before it.
func TestSampleOnceElapsedCoversTheRead(t *testing.T) {
	ticks := 0
	clock := func() time.Time { ticks++; return time.Unix(0, int64(ticks)*int64(7*time.Millisecond)) }
	res := Wait(context.Background(), DNSTarget("以太网", nil),
		func() ([]netcfg.Adapter, error) {
			return []netcfg.Adapter{staticSample("192.168.1.10", "255.255.255.0", nil, nil)}, nil
		},
		Options{Now: clock})
	if res.Elapsed != 7*time.Millisecond {
		t.Errorf("elapsed = %v, want the 7ms between start and the end of the read", res.Elapsed)
	}
}

// TestSampleOnceChecksContextAfterAFailedRead is the regression for a
// single read that failed while the wait was being cancelled: the
// cancellation must win over the read error (the caller moved on), with
// the read error kept and counted; an ordinary failed read stays Unknown.
func TestSampleOnceChecksContextAfterAFailedRead(t *testing.T) {
	auto := DNSTarget("以太网", nil)

	// Cancelled during the read, which then fails.
	ctx, cancel := context.WithCancel(context.Background())
	res := Wait(ctx, auto, func() ([]netcfg.Adapter, error) {
		cancel()
		return nil, errors.New("test read error")
	}, Options{})
	if res.Status != StatusCanceled || !res.Late || res.Failed != 1 || res.Samples != 1 || res.ReadErr == nil ||
		res.ReadErr.Error() != "test read error" || res.LatestOK || res.Sampled || res.Found || res.List != nil {
		t.Errorf("cancelled with a read error = %+v", res)
	}
	if s := res.Summary(); s != "已取消；读取失败：test read error" {
		t.Errorf("summary = %q", s)
	}
	// Cancelled during the read, which then succeeds: the sample is kept
	// for diagnosis, still not a verdict.
	ctx2, cancel2 := context.WithCancel(context.Background())
	res = Wait(ctx2, auto, func() ([]netcfg.Adapter, error) {
		cancel2()
		return []netcfg.Adapter{staticSample("192.168.1.10", "255.255.255.0", nil, nil)}, nil
	}, Options{})
	if res.Status != StatusCanceled || !res.Late || res.Failed != 0 || !res.Found || res.Diff.Compared() != 0 || res.Summary() != "已取消" {
		t.Errorf("cancelled with a good read = %+v", res)
	}

	// An ordinary failed read: Unknown, counted, not late, error kept.
	res = Wait(context.Background(), auto, func() ([]netcfg.Adapter, error) {
		return nil, errors.New("plain failure")
	}, Options{})
	if res.Status != StatusUnknown || res.Late || res.Failed != 1 || res.Samples != 1 || res.ReadErr == nil || res.List != nil {
		t.Errorf("plain failure = %+v", res)
	}
	if s := res.Summary(); s != "回读未知：读取网卡列表失败（plain failure）" {
		t.Errorf("summary = %q", s)
	}

	// The deadline passes during the read, which then fails: a late timeout
	// with the error kept, the same shape as the main wait gives.
	ctx3, cancel3 := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel3()
	res = Wait(ctx3, auto, func() ([]netcfg.Adapter, error) {
		time.Sleep(30 * time.Millisecond)
		return nil, errors.New("slow failure")
	}, Options{})
	if res.Status != StatusTimeout || !res.Late || res.Failed != 1 || res.ReadErr == nil || res.Samples != 1 {
		t.Errorf("deadline during a failing read = %+v", res)
	}
	if s := res.Summary(); s != "验证超时：读取在等待结束后才返回，不作判定" {
		t.Errorf("summary = %q", s)
	}
	// The main wait gives the same for a comparable target.
	target := FullTarget(netcfg.Request{Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}})
	ctx4, cancel4 := context.WithCancel(context.Background())
	res = Wait(ctx4, target, func() ([]netcfg.Adapter, error) {
		cancel4()
		return nil, errors.New("test read error")
	}, Options{})
	if res.Status != StatusCanceled || !res.Late || res.Failed != 1 || res.ReadErr == nil || res.Summary() != "已取消；读取失败：test read error" {
		t.Errorf("main wait cancelled with a read error = %+v", res)
	}
}

// TestResultShowable pins which final samples the UI may show as the state
// now: one that arrived in time and lists the adapter, whatever it says
// about the target, and nothing else.
func TestResultShowable(t *testing.T) {
	cases := []struct {
		name string
		res  Result
		want bool
	}{
		{"verified", Result{Status: StatusVerified, Found: true}, true},
		{"partially verified", Result{Status: StatusPartialVerified, Found: true}, true},
		{"unverified", Result{Status: StatusUnverified, Found: true}, true},
		{"partial at the deadline, in time", Result{Status: StatusPartial, Found: true}, true},
		{"mismatch at the deadline, in time", Result{Status: StatusMismatch, Found: true}, true},
		{"late read that matched", Result{Status: StatusTimeout, Found: true, Late: true}, false},
		{"expired before any read", Result{Status: StatusTimeout}, false},
		{"cancelled after an in-time read", Result{Status: StatusCanceled, Found: true}, false},
		{"cancelled during the read", Result{Status: StatusCanceled, Found: true, Late: true}, false},
		{"latest read failed, older sample only", Result{Status: StatusUnknown, Seen: true, Found: false, LatestOK: false, Sampled: true}, false},
		{"adapter missing from the latest read", Result{Status: StatusUnknown, Seen: false, Found: false, LatestOK: true}, false},
		{"every read failed", Result{Status: StatusUnknown}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.res.Showable() != tc.want {
				t.Errorf("Showable() = %v, want %v", tc.res.Showable(), tc.want)
			}
		})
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
