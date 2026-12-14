package environment

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"netshift/internal/configsvc"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/routing"
)

const (
	guidA = "{11111111-1111-1111-1111-111111111111}"
	guidB = "{22222222-2222-2222-2222-222222222222}"
)

func adapterA() netcfg.Adapter {
	return netcfg.Adapter{GUID: guidA, Name: "以太网", Index: 12, Up: true,
		DHCP: false, IPv4: []string{"192.168.10.50"}, Masks: []string{"255.255.255.0"}, Gateways: []string{"192.168.10.1"},
		DNS: []string{"192.168.10.2"}, DNSMode: netcfg.DNSConfig{Mode: model.ModeManual, Servers: []string{"192.168.10.2"}},
		InterfaceMetric: netcfg.InterfaceMetric{Value: 30, Automatic: netcfg.Yes, Read: true},
		GatewayMetrics:  map[string]int{"192.168.10.1": 0}}
}

func adapterB() netcfg.Adapter {
	return netcfg.Adapter{GUID: guidB, Name: "WLAN", Index: 7, Up: true,
		DHCP: true, IPv4: []string{"10.0.0.7"}, Masks: []string{"255.255.255.0"}, Gateways: []string{"10.0.0.1"},
		DNS: []string{"10.0.0.2"}, DNSMode: netcfg.DNSConfig{Mode: model.ModeManual, Servers: []string{"10.0.0.2"}},
		InterfaceMetric: netcfg.InterfaceMetric{Value: 25, Automatic: netcfg.Yes, Read: true},
		GatewayMetrics:  map[string]int{"10.0.0.1": 0}}
}

// fakeSystem is the simulated machine: adapter configs written through the
// configsvc boundary, a routing table changed by the route runner and a
// system proxy, all in memory. Nothing touches a real adapter or netsh.
type fakeSystem struct {
	adapters      []netcfg.Adapter
	proxy         ProxyConfig
	proxyReadErr  error
	proxyWriteErr error
	adapterErr    error
	tableReadErr  error
	routeErr      func(cmd string) error
	writeErr      func(req netcfg.Request) error
	writeCalls    []netcfg.Request
	routeCmds     []string
	proxyWrites   []ProxyConfig
	activeRoutes  []routing.RouteEntry
	tableBase     string

	snapErr    error
	exitErr    error
	dropErr    error
	savedSnaps []Snapshot
	savedExits []ExitRecord
	dropped    []string
	now        time.Time
}

func newFakeSystem() *fakeSystem {
	f := &fakeSystem{adapters: []netcfg.Adapter{adapterA(), adapterB()}, now: time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)}
	f.proxy = ProxyConfig{Enabled: false, Server: "127.0.0.1:7890", Override: "localhost"}
	f.tableBase = "活动路由:\n  0.0.0.0          0.0.0.0      192.168.10.1     192.168.10.10     25\n"
	return f
}

func (f *fakeSystem) clock() time.Time { return f.now }

func (f *fakeSystem) readAdapters() ([]netcfg.Adapter, error) {
	if f.adapterErr != nil {
		return nil, f.adapterErr
	}
	out := make([]netcfg.Adapter, 0, len(f.adapters))
	for _, ad := range f.adapters {
		out = append(out, cloneAdapter(ad))
	}
	return out, nil
}

func (f *fakeSystem) indexOf(name string) int {
	for i := range f.adapters {
		if f.adapters[i].Name == name {
			return i
		}
	}
	return -1
}

// write simulates the netsh write the single-adapter path would run: only
// the fields whose mode is not keep are changed.
func (f *fakeSystem) write(req netcfg.Request) ([]string, error) {
	f.writeCalls = append(f.writeCalls, req)
	if f.writeErr != nil {
		if err := f.writeErr(req); err != nil {
			return nil, err
		}
	}
	i := f.indexOf(req.Adapter)
	if i < 0 {
		return nil, fmt.Errorf("网卡 %s 不在系统中", req.Adapter)
	}
	ad := &f.adapters[i]
	switch req.ResolveAddress() {
	case model.ModeAuto:
		ad.DHCP = true
		ad.IPv4, ad.Masks, ad.Gateways = nil, nil, nil
	case model.ModeManual:
		ad.DHCP = false
		ad.IPv4 = append([]string(nil), req.IPv4...)
		ad.Masks = append([]string(nil), req.Masks...)
		ad.Gateways = ad.Gateways[:0]
		for _, g := range req.Gateways {
			ad.Gateways = append(ad.Gateways, strings.TrimSpace(g.Addr))
		}
	}
	switch req.ResolveDNS() {
	case model.ModeAuto:
		ad.DNS = nil
		ad.DNSMode = netcfg.DNSConfig{Mode: model.ModeAuto}
	case model.ModeManual:
		servers := trimmed(req.DNS)
		ad.DNS = append([]string(nil), servers...)
		ad.DNSMode = netcfg.DNSConfig{Mode: model.ModeManual, Servers: append([]string(nil), servers...)}
	}
	switch req.ResolveMetric() {
	case model.ModeAuto:
		ad.InterfaceMetric = netcfg.InterfaceMetric{Value: 5, Automatic: netcfg.Yes, Read: true}
	case model.ModeManual:
		ad.InterfaceMetric = netcfg.InterfaceMetric{Value: req.InterfaceMetric.Value, Automatic: netcfg.No, Read: true}
	}
	return []string{"(模拟写入) " + req.Adapter}, nil
}

func (f *fakeSystem) tableText() string {
	var b strings.Builder
	b.WriteString(f.tableBase)
	for _, e := range f.activeRoutes {
		fmt.Fprintf(&b, "  %-16s %-16s %-15s %-15s %s\n", e.Dest, e.Mask, e.Gateway, e.Interface, "26")
	}
	return b.String()
}

func (f *fakeSystem) readTable() (string, error) {
	if f.tableReadErr != nil {
		return "", f.tableReadErr
	}
	return f.tableText(), nil
}

// runRoute simulates `route add` and `route delete` on the fake table.
func (f *fakeSystem) runRoute(cmd string) (string, error) {
	f.routeCmds = append(f.routeCmds, cmd)
	if f.routeErr != nil {
		if err := f.routeErr(cmd); err != nil {
			return "", err
		}
	}
	fields := strings.Fields(cmd)
	if len(fields) < 5 || fields[0] != "route" {
		return "", fmt.Errorf("未知命令：%s", cmd)
	}
	switch fields[1] {
	case "add":
		netStr, maskStr, gw := fields[2], fields[4], fields[5]
		iface := ""
		for i := 6; i+1 < len(fields); i++ {
			if fields[i] == "if" {
				iface = fields[i+1]
			}
		}
		f.activeRoutes = append(f.activeRoutes, routing.RouteEntry{Dest: netStr, Mask: maskStr, Gateway: gw, Interface: f.ifaceIP(iface)})
		return "确定。", nil
	case "delete":
		netStr, maskStr, gw := fields[2], fields[4], fields[5]
		kept := f.activeRoutes[:0]
		for _, e := range f.activeRoutes {
			if e.Dest == netStr && e.Mask == maskStr && e.Gateway == gw {
				continue
			}
			kept = append(kept, e)
		}
		f.activeRoutes = kept
		return "确定。", nil
	}
	return "", fmt.Errorf("未知命令：%s", cmd)
}

// ifaceIP maps a fake interface index to the adapter's current address.
func (f *fakeSystem) ifaceIP(index string) string {
	for _, ad := range f.adapters {
		if fmt.Sprintf("%d", ad.Index) == index {
			if len(ad.IPv4) > 0 {
				return ad.IPv4[0]
			}
		}
	}
	return ""
}

func (f *fakeSystem) readProxy() (ProxyConfig, error) {
	if f.proxyReadErr != nil {
		return ProxyConfig{}, f.proxyReadErr
	}
	return f.proxy, nil
}

func (f *fakeSystem) writeProxy(cfg ProxyConfig) error {
	f.proxyWrites = append(f.proxyWrites, cfg)
	if f.proxyWriteErr != nil {
		return f.proxyWriteErr
	}
	f.proxy = cfg
	return nil
}

func (f *fakeSystem) saveSnapshot(sn Snapshot) error {
	if f.snapErr != nil {
		return f.snapErr
	}
	c := sn.Clone()
	for i := range f.savedSnaps {
		if f.savedSnaps[i].ID == sn.ID {
			f.savedSnaps[i] = *c
			return nil
		}
	}
	f.savedSnaps = append(f.savedSnaps, *c)
	return nil
}

func (f *fakeSystem) saveExit(rec ExitRecord) error {
	if f.exitErr != nil {
		return f.exitErr
	}
	c := rec.Clone()
	for i := range f.savedExits {
		if f.savedExits[i].EnvironmentID == rec.EnvironmentID {
			f.savedExits[i] = *c
			return nil
		}
	}
	f.savedExits = append(f.savedExits, *c)
	return nil
}

func (f *fakeSystem) dropExit(id string) error {
	if f.dropErr != nil {
		return f.dropErr
	}
	f.dropped = append(f.dropped, id)
	kept := f.savedExits[:0]
	for _, r := range f.savedExits {
		if r.EnvironmentID != id {
			kept = append(kept, r)
		}
	}
	f.savedExits = kept
	return nil
}

func (f *fakeSystem) activeExit(id string) *ExitRecord {
	for _, r := range f.savedExits {
		if r.EnvironmentID == id {
			c := r.Clone()
			return c
		}
	}
	return nil
}

func (f *fakeSystem) executor() Executor {
	opts := configsvc.ExecuteOptions{Interval: time.Millisecond, StaticTimeout: 300 * time.Millisecond,
		LeaseInterval: time.Millisecond, LeaseFirstDelay: time.Millisecond, LeaseTimeout: 40 * time.Millisecond,
		LeaseSameAfter: 10 * time.Millisecond, Now: f.clock}
	return Executor{
		ReadAdapters: f.readAdapters,
		Config: configsvc.Executor{Write: f.write, WriteAddr: f.write, WriteGateways: func(name string, gws []model.Gateway) ([]string, error) {
			return f.write(netcfg.Request{Adapter: name, Gateways: gws, AddressMode: model.ModeManual})
		}, WriteDNSRequest: f.write, Read: f.readAdapters},
		ConfigOpts:   opts,
		Routes:       routing.Executor{Run: f.runRoute, ReadTable: f.readTable},
		ReadProxy:    f.readProxy,
		WriteProxy:   f.writeProxy,
		SaveSnapshot: f.saveSnapshot,
		SaveExit:     f.saveExit,
		DropExit:     f.dropExit,
		Now:          f.clock,
	}
}

// sampleEnv builds the two-adapter environment: eth gets a static address,
// manual DNS and a manual metric; WLAN switches to DHCP with automatic DNS
// and a manual metric; split routes go through eth; the system proxy is
// enabled.
func sampleEnv() *Environment {
	gw := model.Gateway{Addr: "192.168.10.1"}
	return &Environment{
		ID: "env-site-a", Name: "客户现场", Note: "有线业务网 + Wi-Fi 出口",
		CreatedAt: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
		Adapters: []AdapterEntry{
			{GUID: guidA, Name: "以太网", Role: RoleBusiness,
				Address: AddressSpec{Action: ActionApply, Mode: ModeStatic, IPv4: []string{"192.168.10.10"}, Masks: []string{"255.255.255.0"}, Gateways: []model.Gateway{gw}},
				DNS:     DNSSpec{Action: ActionApply, Mode: ModeManual, Servers: []string{"192.168.10.53"}},
				Metric:  MetricSpec{Action: ActionApply, Mode: ModeManual, Value: 50}},
			{GUID: guidB, Name: "WLAN", Role: RoleInternet,
				Address: AddressSpec{Action: ActionApply, Mode: ModeDHCP},
				DNS:     DNSSpec{Action: ActionApply, Mode: ModeAuto},
				Metric:  MetricSpec{Action: ActionKeep}},
		},
		Routes: &RouteSpec{Action: ActionApply, AdapterGUID: guidA,
			Targets: []RouteTarget{{Net: "172.16.0.0", Mask: "255.240.0.0"}}, Gateway: "192.168.10.1"},
		Proxy: &ProxySpec{Action: ActionApply, Enabled: true, Server: "10.0.0.8:8080", Override: "*.local"},
	}
}

func TestValidateRejectsMissingGUIDDuplicateAndBadSpecs(t *testing.T) {
	env := sampleEnv()
	env.Adapters[0].GUID = ""
	if err := env.Validate(); err == nil || !strings.Contains(err.Error(), "GUID") {
		t.Fatalf("缺少 GUID 应被拒绝，得到 %v", err)
	}
	env = sampleEnv()
	env.Adapters[1].GUID = guidA
	if err := env.Validate(); err == nil || !strings.Contains(err.Error(), "重复") {
		t.Fatalf("重复 GUID 应被拒绝，得到 %v", err)
	}
	env = sampleEnv()
	env.Adapters[0].Address.Masks = nil
	if err := env.Validate(); err == nil || !strings.Contains(err.Error(), "掩码") {
		t.Fatalf("地址与掩码不配对应被拒绝，得到 %v", err)
	}
	env = sampleEnv()
	env.Adapters[0].Metric.Value = 0
	if err := env.Validate(); err == nil || !strings.Contains(err.Error(), "跃点") {
		t.Fatalf("手动跃点 0 应被拒绝，得到 %v", err)
	}
	env = sampleEnv()
	env.Routes.AdapterGUID = "{99999999-9999-9999-9999-999999999999}"
	if err := env.Validate(); err == nil || !strings.Contains(err.Error(), "分流路由") {
		t.Fatalf("分流路由指向不在环境中的网卡应被拒绝，得到 %v", err)
	}
	env = sampleEnv()
	if err := env.Validate(); err != nil {
		t.Fatalf("样例环境应有效：%v", err)
	}
}

func TestPreviewCombinesTwoAdaptersRoutesAndProxy(t *testing.T) {
	f := newFakeSystem()
	env := sampleEnv()
	plan, err := f.executor().Preview(env, nil)
	if err != nil {
		t.Fatalf("预览失败：%v", err)
	}
	if len(plan.Blockers) != 0 {
		t.Fatalf("不应有阻止项：%v", plan.Blockers)
	}
	// eth: 地址 / DNS / 跃点 3 项；WLAN: 地址 / DNS 2 项（跃点保持）；分流路由；系统代理。
	wantChanges := map[string]bool{"以太网（业务网卡）|地址": true, "以太网（业务网卡）|DNS": true, "以太网（业务网卡）|跃点": true,
		"WLAN（互联网出口）|DNS": true, "分流路由|分流路由": true, "系统代理|用户代理": true}
	got := map[string]bool{}
	for _, it := range plan.Items {
		if it.State == ItemChange {
			got[it.Label+"|"+it.Field] = true
		}
	}
	for k := range wantChanges {
		if !got[k] {
			t.Errorf("预览缺少变更项 %s；实际 %v", k, got)
		}
	}
	if plan.Changes != len(wantChanges) {
		t.Errorf("变更数应为 %d，得到 %d (%v)", len(wantChanges), plan.Changes, got)
	}
	if len(plan.Adapters) != 2 {
		t.Fatalf("应冻结两张网卡的写入，得到 %d", len(plan.Adapters))
	}
	if len(f.writeCalls) != 0 || len(f.routeCmds) != 0 || len(f.proxyWrites) != 0 {
		t.Fatalf("预览不得写入任何系统设置")
	}
}

func TestDriftBlocksBeforeAnyWrite(t *testing.T) {
	f := newFakeSystem()
	env := sampleEnv()
	ex := f.executor()
	plan, err := ex.Preview(env, nil)
	if err != nil {
		t.Fatalf("预览失败：%v", err)
	}
	// 外部修改第一张网卡的地址（在确认的范围内）：确认过的预览已过期。
	f.adapters[0].IPv4 = []string{"192.168.10.77"}
	res := ex.Execute(context.Background(), env, nil, plan.Fingerprint)
	if res.Status != StatusDrift {
		t.Fatalf("应判定为需重新确认，得到 %s（%v）", res.Status, res.Err)
	}
	if len(f.writeCalls) != 0 || len(f.routeCmds) != 0 || len(f.proxyWrites) != 0 || len(f.savedSnaps) != 0 || len(f.savedExits) != 0 {
		t.Fatalf("漂移时不得写入或保存任何记录：writes=%d routes=%d proxy=%d snaps=%d exits=%d", len(f.writeCalls), len(f.routeCmds), len(f.proxyWrites), len(f.savedSnaps), len(f.savedExits))
	}
	// 重新预览并确认后可以执行。
	fresh, _ := ex.Preview(env, nil)
	if fresh.Fingerprint == plan.Fingerprint {
		t.Fatalf("网卡状态改变后预览指纹应不同")
	}
	res = ex.Execute(context.Background(), env, nil, fresh.Fingerprint)
	if res.Status != StatusVerified {
		t.Fatalf("重新确认后应验证通过，得到 %s（%v）", res.Status, res.Err)
	}
}

func TestApplyOrderAndExitRestoresOriginalValues(t *testing.T) {
	f := newFakeSystem()
	env := sampleEnv()
	ex := f.executor()
	plan, _ := ex.Preview(env, nil)
	res := ex.Execute(context.Background(), env, nil, plan.Fingerprint)
	if res.Status != StatusVerified {
		t.Fatalf("应全部验证通过，得到 %s（%v）%v", res.Status, res.Err, res.Details())
	}
	// 执行顺序：先两张网卡的配置（按环境顺序），再分流路由，最后系统代理。
	if len(f.writeCalls) != 2 {
		t.Fatalf("应写入两张网卡，得到 %d 次", len(f.writeCalls))
	}
	if f.writeCalls[0].Adapter != "以太网" || f.writeCalls[1].Adapter != "WLAN" {
		t.Fatalf("网卡写入顺序应为环境顺序，得到 %q, %q", f.writeCalls[0].Adapter, f.writeCalls[1].Adapter)
	}
	if len(f.routeCmds) == 0 || len(f.proxyWrites) != 1 {
		t.Fatalf("应执行分流路由与系统代理：routes=%d proxy=%d", len(f.routeCmds), len(f.proxyWrites))
	}
	if f.adapters[0].IPv4[0] != "192.168.10.10" || f.adapters[0].DNS[0] != "192.168.10.53" || f.adapters[0].InterfaceMetric.Value != 50 {
		t.Fatalf("以太网未设为环境目标：%+v", f.adapters[0])
	}
	if !f.adapters[1].DHCP || f.adapters[1].DNSMode.Mode != model.ModeAuto {
		t.Fatalf("WLAN 未切到 DHCP + 自动 DNS：%+v", f.adapters[1])
	}
	if f.adapters[1].InterfaceMetric.Value != 25 || f.adapters[1].InterfaceMetric.Automatic != netcfg.Yes {
		t.Fatalf("WLAN 跃点为保持，不应被改动：%+v", f.adapters[1].InterfaceMetric)
	}
	if !f.proxy.Enabled || f.proxy.Server != "10.0.0.8:8080" {
		t.Fatalf("系统代理未应用：%+v", f.proxy)
	}
	// 完整组合快照：写前保存过一次，完成后带结论回写。
	if len(f.savedSnaps) != 1 || f.savedSnaps[0].Result != "已验证" || len(f.savedSnaps[0].Adapters) != 2 {
		t.Fatalf("组合快照应完整并带结论：%+v", f.savedSnaps)
	}
	if f.savedSnaps[0].Adapters[0].Before.IPv4[0] != "192.168.10.50" || f.savedSnaps[0].ProxyBefore == nil || f.savedSnaps[0].ProxyBefore.Enabled {
		t.Fatalf("组合快照应保存写前状态：%+v", f.savedSnaps[0])
	}
	// 退出恢复记录：原值为首次应用前的状态。
	rec := f.activeExit(env.ID)
	if rec == nil {
		t.Fatalf("应保存退出恢复记录")
	}
	a := rec.Adapter(guidA)
	if a == nil || a.Before.IPv4[0] != "192.168.10.50" || a.Before.DNSSource != model.DNSSourceManual {
		t.Fatalf("退出恢复记录应保存以太网原值：%+v", a)
	}
	if rec.Proxy == nil || rec.Proxy.Before.Enabled {
		t.Fatalf("退出恢复记录应保存代理原值：%+v", rec.Proxy)
	}

	// 模拟重启：新的执行器只从记录恢复，不依赖内存状态。
	ex2 := f.executor()
	exit := ex2.RestoreExit(context.Background(), rec)
	if exit.Status != StatusExitVerified {
		t.Fatalf("退出环境应恢复原值，得到 %s（%v）%v", exit.Status, exit.Err, exit.Details())
	}
	if f.adapters[0].IPv4[0] != "192.168.10.50" || f.adapters[0].DNS[0] != "192.168.10.2" || f.adapters[0].InterfaceMetric.Automatic != netcfg.Yes {
		t.Fatalf("以太网未恢复原值：%+v", f.adapters[0])
	}
	if !f.adapters[1].DHCP || f.adapters[1].DNSMode.Mode != model.ModeManual || len(f.adapters[1].DNS) != 1 || f.adapters[1].DNS[0] != "10.0.0.2" {
		t.Fatalf("WLAN 应回到 DHCP 与手动 DNS 原值：%+v", f.adapters[1])
	}
	if len(f.activeRoutes) != 0 {
		t.Fatalf("退出环境应撤销添加的分流路由：%+v", f.activeRoutes)
	}
	if f.proxy.Enabled || f.proxy.Server != "127.0.0.1:7890" || f.proxy.Override != "localhost" {
		t.Fatalf("系统代理未恢复原值：%+v", f.proxy)
	}
	if f.activeExit(env.ID) != nil || len(f.dropped) != 1 {
		t.Fatalf("退出完成后应删除退出恢复记录：dropped=%v exits=%v", f.dropped, f.savedExits)
	}
}

func TestDuplicateApplyKeepsOriginalAndExitStillRestores(t *testing.T) {
	f := newFakeSystem()
	env := sampleEnv()
	ex := f.executor()
	plan, _ := ex.Preview(env, nil)
	if res := ex.Execute(context.Background(), env, nil, plan.Fingerprint); res.Status != StatusVerified {
		t.Fatalf("首次应用应通过：%s %v", res.Status, res.Err)
	}
	first := f.activeExit(env.ID)
	writesAfterFirst := len(f.writeCalls)

	// 重复应用：系统已符合环境，不再写入，原值记录不变。
	plan2, _ := ex.Preview(env, first)
	if plan2.Changes != 0 || !plan2.NoChange {
		t.Fatalf("重复预览应显示无需变更：changes=%d blockers=%v", plan2.Changes, plan2.Blockers)
	}
	res := ex.Execute(context.Background(), env, first, plan2.Fingerprint)
	if res.Status != StatusNoChange {
		t.Fatalf("重复应用应无需变更，得到 %s（%v）", res.Status, res.Err)
	}
	if len(f.writeCalls) != writesAfterFirst || len(f.routeCmds) != 1 || len(f.proxyWrites) != 1 {
		t.Fatalf("重复应用不得再写入：writes=%d routes=%d proxy=%d", len(f.writeCalls), len(f.routeCmds), len(f.proxyWrites))
	}
	// 原值仍是第一次应用前的值。
	a := first.Adapter(guidA)
	if a.Before.IPv4[0] != "192.168.10.50" {
		t.Fatalf("原值应保留首次应用前状态：%+v", a.Before)
	}
	exit := ex.RestoreExit(context.Background(), f.activeExit(env.ID))
	if exit.Status != StatusExitVerified || f.adapters[0].IPv4[0] != "192.168.10.50" {
		t.Fatalf("重复应用后退出仍应恢复首次原值：%s %+v", exit.Status, f.adapters[0])
	}
}

func TestAdapterFailureCompensatesEarlierAdapterOnly(t *testing.T) {
	f := newFakeSystem()
	env := sampleEnv()
	ex := f.executor()
	plan, _ := ex.Preview(env, nil)
	// 第二张网卡（WLAN）写入失败；第一张（以太网）应被补偿回原值。
	f.writeErr = func(req netcfg.Request) error {
		if req.Adapter == "WLAN" {
			return errors.New("模拟 WLAN 写入失败")
		}
		return nil
	}
	res := ex.Execute(context.Background(), env, nil, plan.Fingerprint)
	if res.Status != StatusCompensated {
		t.Fatalf("第二张网卡失败后应补偿成功，得到 %s（%v）%v", res.Status, res.Err, res.Details())
	}
	if f.adapters[0].IPv4[0] != "192.168.10.50" || f.adapters[0].DNS[0] != "192.168.10.2" || f.adapters[0].InterfaceMetric.Automatic != netcfg.Yes {
		t.Fatalf("以太网应补偿回原值：%+v", f.adapters[0])
	}
	if f.adapters[1].DNSMode.Mode != model.ModeManual {
		t.Fatalf("WLAN 未写入，应保持原样：%+v", f.adapters[1])
	}
	if len(f.routeCmds) != 0 || len(f.proxyWrites) != 0 {
		t.Fatalf("失败后不得继续执行路由或代理：routes=%d proxy=%d", len(f.routeCmds), len(f.proxyWrites))
	}
	if f.adapters[1].DNSMode.Mode != model.ModeManual || f.adapters[1].DNS[0] != "10.0.0.2" {
		t.Fatalf("WLAN 的写入失败不应改变其状态：%+v", f.adapters[1])
	}
	if f.activeExit(env.ID) != nil {
		t.Fatalf("全部补偿后应删除退出恢复记录：%+v", f.savedExits)
	}
	found := false
	for _, it := range res.Items {
		if it.Label == "WLAN（互联网出口）" && it.Field == FieldAddress && it.Outcome == OutFailed {
			found = true
		}
	}
	if !found {
		t.Fatalf("报告应逐项写明 WLAN 地址失败：%v", res.Details())
	}
	if f.savedSnaps[0].Result == "" {
		t.Fatalf("组合快照应回写补偿结论")
	}
}

func TestRouteFailureCompensatesAdaptersAndProxyNotApplied(t *testing.T) {
	f := newFakeSystem()
	env := sampleEnv()
	ex := f.executor()
	plan, _ := ex.Preview(env, nil)
	f.routeErr = func(cmd string) error {
		if strings.HasPrefix(cmd, "route add") {
			return errors.New("模拟路由命令失败")
		}
		return nil
	}
	res := ex.Execute(context.Background(), env, nil, plan.Fingerprint)
	if res.Status != StatusCompensated {
		t.Fatalf("路由失败后应补偿网卡改动，得到 %s（%v）%v", res.Status, res.Err, res.Details())
	}
	if f.adapters[0].IPv4[0] != "192.168.10.50" || f.adapters[1].DNSMode.Mode != model.ModeManual {
		t.Fatalf("路由失败后两张网卡应回到原值：%+v %+v", f.adapters[0], f.adapters[1])
	}
	if len(f.proxyWrites) != 0 {
		t.Fatalf("路由失败后不得写入系统代理")
	}
	if len(f.activeRoutes) != 0 {
		t.Fatalf("路由表应无残留：%+v", f.activeRoutes)
	}
	if f.activeExit(env.ID) != nil {
		t.Fatalf("全部补偿后应删除退出恢复记录")
	}
}

func TestProxyFailureCompensatesRoutesAndAdapters(t *testing.T) {
	f := newFakeSystem()
	env := sampleEnv()
	ex := f.executor()
	plan, _ := ex.Preview(env, nil)
	f.proxyWriteErr = errors.New("模拟代理注册表写入失败")
	res := ex.Execute(context.Background(), env, nil, plan.Fingerprint)
	if res.Status != StatusCompensated {
		t.Fatalf("代理失败后应补偿，得到 %s（%v）%v", res.Status, res.Err, res.Details())
	}
	if f.adapters[0].IPv4[0] != "192.168.10.50" || f.adapters[1].DNSMode.Mode != model.ModeManual {
		t.Fatalf("代理失败后网卡应回到原值：%+v %+v", f.adapters[0], f.adapters[1])
	}
	if len(f.activeRoutes) != 0 {
		t.Fatalf("代理失败后应撤销本次添加的路由：%+v", f.activeRoutes)
	}
	if f.proxy.Enabled {
		t.Fatalf("代理未写入成功，应保持原值")
	}
}

func TestCompensationFailureKeepsPendingRecordForLaterRetry(t *testing.T) {
	f := newFakeSystem()
	env := sampleEnv()
	ex := f.executor()
	plan, _ := ex.Preview(env, nil)
	wlanWrites := 0
	ethWrites := 0
	f.writeErr = func(req netcfg.Request) error {
		switch req.Adapter {
		case "WLAN":
			wlanWrites++
			return errors.New("模拟 WLAN 写入失败")
		case "以太网":
			ethWrites++
			if ethWrites == 2 {
				return errors.New("模拟补偿写入失败")
			}
		}
		return nil
	}
	res := ex.Execute(context.Background(), env, nil, plan.Fingerprint)
	if res.Status != StatusPartial {
		t.Fatalf("补偿失败应报告部分完成，得到 %s（%v）%v", res.Status, res.Err, res.Details())
	}
	if wlanWrites != 1 {
		t.Fatalf("WLAN 不应被重试写入")
	}
	if f.adapters[0].IPv4[0] != "192.168.10.10" {
		t.Fatalf("以太网补偿失败后应仍为环境值：%+v", f.adapters[0])
	}
	rec := f.activeExit(env.ID)
	if rec == nil {
		t.Fatalf("补偿失败应保留退出恢复记录")
	}
	orig := rec.Adapter(guidA)
	if orig == nil || orig.Scope == 0 || orig.Before.IPv4[0] != "192.168.10.50" {
		t.Fatalf("记录应保留以太网原值以待重试：%+v", orig)
	}
	if len(rec.Pending) == 0 {
		t.Fatalf("记录应写明未补偿项")
	}
	if rec.Adapter(guidB) != nil {
		t.Fatalf("WLAN 未改变，不应留在待恢复记录中")
	}
	// 障碍排除后重试退出恢复：原值恢复，记录删除。
	f.writeErr = nil
	exit := ex.RestoreExit(context.Background(), rec)
	if exit.Status != StatusExitVerified {
		t.Fatalf("重试退出恢复应成功，得到 %s（%v）%v", exit.Status, exit.Err, exit.Details())
	}
	if f.adapters[0].IPv4[0] != "192.168.10.50" || f.adapters[0].DNS[0] != "192.168.10.2" {
		t.Fatalf("重试后应恢复原值：%+v", f.adapters[0])
	}
	if f.activeExit(env.ID) != nil {
		t.Fatalf("恢复完成后应删除记录")
	}
}

func TestExitKeepsExternalChangeAndRestoresTheRest(t *testing.T) {
	f := newFakeSystem()
	env := sampleEnv()
	ex := f.executor()
	plan, _ := ex.Preview(env, nil)
	if res := ex.Execute(context.Background(), env, nil, plan.Fingerprint); res.Status != StatusVerified {
		t.Fatalf("应用应通过：%s %v", res.Status, res.Err)
	}
	// 外部在应用后修改了以太网的 DNS 与系统代理。
	f.adapters[0].DNS = []string{"203.0.113.5"}
	f.adapters[0].DNSMode = netcfg.DNSConfig{Mode: model.ModeManual, Servers: []string{"203.0.113.5"}}
	f.proxy = ProxyConfig{Enabled: true, Server: "198.51.100.9:3128"}
	rec := f.activeExit(env.ID)
	exit := ex.RestoreExit(context.Background(), rec)
	if exit.Status != StatusExitVerified && exit.Status != StatusExitNothing && exit.Status != StatusExitPartial {
		t.Fatalf("退出应给出明确结论：%s（%v）", exit.Status, exit.Err)
	}
	// 外部修改被保留。
	if f.adapters[0].DNS[0] != "203.0.113.5" {
		t.Fatalf("外部修改的 DNS 应被保留：%+v", f.adapters[0].DNS)
	}
	if f.proxy.Server != "198.51.100.9:3128" {
		t.Fatalf("外部修改的系统代理应被保留：%+v", f.proxy)
	}
	// 未被外部修改的项目照常恢复原值。
	if f.adapters[0].IPv4[0] != "192.168.10.50" || f.adapters[0].InterfaceMetric.Automatic != netcfg.Yes {
		t.Fatalf("以太网地址与跃点应恢复原值：%+v", f.adapters[0])
	}
	if !f.adapters[1].DHCP || f.adapters[1].DNSMode.Mode != model.ModeManual || f.adapters[1].DNS[0] != "10.0.0.2" {
		t.Fatalf("WLAN 应回到 DHCP + 手动 DNS 原值：%+v", f.adapters[1])
	}
	if len(f.activeRoutes) != 0 {
		t.Fatalf("分流路由应被撤销：%+v", f.activeRoutes)
	}
	sawExternal := false
	for _, it := range exit.Items {
		if it.Outcome == OutExternal {
			sawExternal = true
		}
	}
	if !sawExternal {
		t.Fatalf("报告应写明外部更改被保留：%v", exit.Details())
	}
	if f.activeExit(env.ID) != nil {
		t.Fatalf("外部修改已不再是本环境的责任，记录应清除")
	}
}

func TestMissingAdapterBlocksWholeApply(t *testing.T) {
	f := newFakeSystem()
	env := sampleEnv()
	env.Adapters = append(env.Adapters, AdapterEntry{GUID: "{33333333-3333-3333-3333-333333333333}", Name: "USB 网卡", Role: RoleStandby,
		Address: AddressSpec{Action: ActionApply, Mode: ModeDHCP}})
	ex := f.executor()
	plan, err := ex.Preview(env, nil)
	if err != nil {
		t.Fatalf("预览不应失败：%v", err)
	}
	if len(plan.Blockers) == 0 {
		t.Fatalf("缺网卡应列为阻止项")
	}
	res := ex.Execute(context.Background(), env, nil, plan.Fingerprint)
	if res.Status != StatusBlocked {
		t.Fatalf("缺网卡应阻止整次应用，得到 %s（%v）", res.Status, res.Err)
	}
	if len(f.writeCalls) != 0 || len(f.routeCmds) != 0 || len(f.proxyWrites) != 0 || len(f.savedSnaps) != 0 {
		t.Fatalf("阻止时不得写入任何内容")
	}
}

func TestSnapshotSaveFailureBlocksAllWrites(t *testing.T) {
	f := newFakeSystem()
	env := sampleEnv()
	ex := f.executor()
	plan, _ := ex.Preview(env, nil)
	f.snapErr = errors.New("磁盘只读")
	res := ex.Execute(context.Background(), env, nil, plan.Fingerprint)
	if res.Status != StatusBlocked || !strings.Contains(res.Err.Error(), "组合快照") {
		t.Fatalf("组合快照保存失败应阻止写入，得到 %s（%v）", res.Status, res.Err)
	}
	if len(f.writeCalls) != 0 || len(f.routeCmds) != 0 || len(f.proxyWrites) != 0 || len(f.savedExits) != 0 {
		t.Fatalf("快照保存失败后不得写入或保存退出记录")
	}
}

func TestExitRecordSaveFailureBlocksAllWrites(t *testing.T) {
	f := newFakeSystem()
	env := sampleEnv()
	ex := f.executor()
	plan, _ := ex.Preview(env, nil)
	f.exitErr = errors.New("磁盘已满")
	res := ex.Execute(context.Background(), env, nil, plan.Fingerprint)
	if res.Status != StatusBlocked || !strings.Contains(res.Err.Error(), "退出恢复记录") {
		t.Fatalf("退出恢复记录保存失败应阻止写入，得到 %s（%v）", res.Status, res.Err)
	}
	if len(f.writeCalls) != 0 || len(f.routeCmds) != 0 || len(f.proxyWrites) != 0 {
		t.Fatalf("退出记录保存失败后不得写入任何设置")
	}
}

func TestRouteTableReadFailureBlocksRoutesOnly(t *testing.T) {
	f := newFakeSystem()
	env := sampleEnv()
	ex := f.executor()
	plan, _ := ex.Preview(env, nil)
	f.tableReadErr = errors.New("路由表不可读")
	plan2, _ := ex.Preview(env, nil)
	if len(plan2.Blockers) == 0 {
		t.Fatalf("读取路由表失败应阻止分流路由项")
	}
	res := ex.Execute(context.Background(), env, nil, plan2.Fingerprint)
	if res.Status != StatusBlocked {
		t.Fatalf("阻止项存在时应不写入，得到 %s（%v）", res.Status, res.Err)
	}
	_ = plan
	if len(f.writeCalls) != 0 {
		t.Fatalf("阻止时不得写入网卡")
	}
}

func TestRestoreActionSetsCapturedOriginalValue(t *testing.T) {
	f := newFakeSystem()
	env := sampleEnv()
	ex := f.executor()
	plan, _ := ex.Preview(env, nil)
	if res := ex.Execute(context.Background(), env, nil, plan.Fingerprint); res.Status != StatusVerified {
		t.Fatalf("应用应通过：%s %v", res.Status, res.Err)
	}
	rec := f.activeExit(env.ID)
	// 外部把地址改掉后，用「恢复原值」动作把以太网地址设回首用前记录的原值。
	f.adapters[0].IPv4 = []string{"192.168.10.77"}
	f.adapters[0].Masks = []string{"255.255.255.0"}
	restoreEnv := &Environment{ID: "env-restore", Name: "恢复现场原值",
		Adapters: []AdapterEntry{{GUID: guidA, Name: "以太网", Role: RoleBusiness,
			Address: AddressSpec{Action: ActionRestore}, DNS: DNSSpec{Action: ActionKeep}, Metric: MetricSpec{Action: ActionKeep}}}}
	rp, err := ex.Preview(restoreEnv, rec)
	if err != nil || len(rp.Blockers) != 0 {
		t.Fatalf("恢复原值预览不应被阻止：%v %v", err, rp.Blockers)
	}
	res := ex.Execute(context.Background(), restoreEnv, rec, rp.Fingerprint)
	if res.Status != StatusVerified {
		t.Fatalf("恢复原值应验证通过：%s（%v）%v", res.Status, res.Err, res.Details())
	}
	if f.adapters[0].IPv4[0] != "192.168.10.50" {
		t.Fatalf("地址应恢复为首用前原值 192.168.10.50，得到 %v", f.adapters[0].IPv4)
	}
}

func TestStoreRoundTripBackupAndAtomicFailure(t *testing.T) {
	dir := t.TempDir()
	st := NewStore(dir)
	st.clock = func() time.Time { return time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC) }
	state := NewState()
	env := sampleEnv()
	state.Environments = append(state.Environments, env)
	if err := st.Save(state); err != nil {
		t.Fatalf("保存失败：%v", err)
	}
	loaded, err := st.Load()
	if err != nil || len(loaded.Environments) != 1 || loaded.Environments[0].Name != "客户现场" {
		t.Fatalf("回读失败：%v %+v", err, loaded)
	}
	if loaded.Environments[0].Adapters[0].Address.IPv4[0] != "192.168.10.10" {
		t.Fatalf("回读的地址不符：%+v", loaded.Environments[0].Adapters[0].Address)
	}
	path := st.Path()

	// 文件被外部破坏：Load 报告并备份原文件，备份内容逐字节一致。
	broken := []byte(`{"version":1,"checksum":"sha256:bad","state":{}}`)
	if err := os.WriteFile(path, broken, 0o644); err != nil {
		t.Fatalf("写入损坏文件失败：%v", err)
	}
	if _, err := st.Load(); err == nil || !strings.Contains(err.Error(), "备份") {
		t.Fatalf("损坏文件应报告并备份，得到 %v", err)
	}
	matches, _ := filepath.Glob(path + ".bak-*")
	if len(matches) != 1 {
		t.Fatalf("应有 1 个备份，得到 %v", matches)
	}
	if raw, _ := os.ReadFile(matches[0]); string(raw) != string(broken) {
		t.Fatalf("备份内容应与损坏文件逐字节一致")
	}

	// 备份写不进去时：Load 报错，Save 拒绝覆盖，原损坏文件保持不变。
	if err := os.Remove(matches[0]); err != nil {
		t.Fatalf("清理备份失败：%v", err)
	}
	realWrite := st.writeFile
	st.writeFile = func(p string, data []byte) error {
		if strings.Contains(p, ".bak-") {
			return errors.New("备份盘只读")
		}
		return realWrite(p, data)
	}
	if _, err := st.Load(); err == nil || !strings.Contains(err.Error(), "无法备份") {
		t.Fatalf("备份失败应写明，得到 %v", err)
	}
	if err := st.Save(state); err == nil {
		t.Fatalf("备份未成功时保存应被拒绝")
	}
	if raw, _ := os.ReadFile(path); string(raw) != string(broken) {
		t.Fatalf("保存被拒绝时原文件不得改动")
	}

	// 正常保存中临时文件写入失败：原文件保持上一份完好内容。
	st.writeFile = func(p string, data []byte) error {
		if strings.HasSuffix(p, ".tmp") {
			return errors.New("模拟磁盘写满")
		}
		return realWrite(p, data)
	}
	st.writeFile = realWrite
	if err := st.Save(state); err != nil {
		t.Fatalf("恢复写能力后保存应成功：%v", err)
	}
	good, _ := os.ReadFile(path)
	st.writeFile = func(p string, data []byte) error {
		if strings.HasSuffix(p, ".tmp") {
			return errors.New("模拟磁盘写满")
		}
		return realWrite(p, data)
	}
	env2 := sampleEnv()
	env2.Name = "另一个环境"
	state2 := NewState()
	state2.Environments = append(state2.Environments, env2)
	if err := st.Save(state2); err == nil {
		t.Fatalf("临时文件写入失败应报错")
	}
	if now, _ := os.ReadFile(path); string(now) != string(good) {
		t.Fatalf("临时文件写入失败时原文件应保持不变")
	}
	// 无效环境不落盘。
	st.writeFile = realWrite
	bad := NewState()
	badEnv := sampleEnv()
	badEnv.Name = ""
	bad.Environments = append(bad.Environments, badEnv)
	if err := st.Save(bad); err == nil {
		t.Fatalf("无效环境应拒绝保存")
	}
	if now, _ := os.ReadFile(path); string(now) != string(good) {
		t.Fatalf("无效环境不应改动文件")
	}
	// 版本不同的文件按损坏处理，不读取。
	newer := []byte(strings.Replace(string(good), `"version": 1`, `"version": 99`, 1))
	if err := os.WriteFile(path, newer, 0o644); err != nil {
		t.Fatalf("写入新版本文件失败：%v", err)
	}
	if _, err := st.Load(); err == nil || !strings.Contains(err.Error(), "版本") {
		t.Fatalf("新版本文件应报告版本不符，得到 %v", err)
	}
}

func TestPersistedFileDrivesRestartRestore(t *testing.T) {
	dir := t.TempDir()
	st := NewStore(dir)
	state := NewState()
	env := sampleEnv()
	state.Environments = append(state.Environments, env)
	if err := st.Save(state); err != nil {
		t.Fatalf("保存环境失败：%v", err)
	}
	f := newFakeSystem()
	ex := f.executor()
	// 执行器的持久化钩子写到真实文件（隔离在测试临时目录内）。
	ex.SaveExit = st.SaveExit
	ex.DropExit = st.DropExit
	plan, _ := ex.Preview(env, nil)
	if res := ex.Execute(context.Background(), env, nil, plan.Fingerprint); res.Status != StatusVerified {
		t.Fatalf("应用应通过：%s %v", res.Status, res.Err)
	}
	// 模拟进程重启：重新从文件读取活动记录与执行器（无内存状态）。
	state2, err := st.Load()
	if err != nil {
		t.Fatalf("重启读取文件失败：%v", err)
	}
	if len(state2.Active) != 1 || state2.Active[0].EnvironmentID != env.ID {
		t.Fatalf("重启后应读到活动退出记录：%+v", state2.Active)
	}
	f2 := &fakeSystem{adapters: f.adapters, proxy: f.proxy, tableBase: f.tableBase, now: f.now}
	f2.activeRoutes = append([]routing.RouteEntry(nil), f.activeRoutes...)
	ex2 := f2.executor()
	ex2.SaveExit = st.SaveExit
	ex2.DropExit = st.DropExit
	exit := ex2.RestoreExit(context.Background(), state2.Active[0])
	if exit.Status != StatusExitVerified {
		t.Fatalf("重启后退出恢复应成功：%s（%v）%v", exit.Status, exit.Err, exit.Details())
	}
	if f2.adapters[0].IPv4[0] != "192.168.10.50" || f2.proxy.Enabled || len(f2.activeRoutes) != 0 {
		t.Fatalf("重启后应恢复原值：%+v %+v routes=%+v", f2.adapters[0], f2.proxy, f2.activeRoutes)
	}
	state3, _ := st.Load()
	if len(state3.Active) != 0 {
		t.Fatalf("退出恢复后文件中不应再有活动记录：%+v", state3.Active)
	}
	if len(state3.Environments) != 1 || state3.Environments[0].Name != "客户现场" {
		t.Fatalf("退出恢复不得影响环境定义：%+v", state3.Environments)
	}
}
