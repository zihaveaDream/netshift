package ui

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/configsvc"
	"netshift/internal/environment"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/tasks"
)

const (
	envGUIDEth  = "{11111111-1111-1111-1111-111111111111}"
	envGUIDWLAN = "{22222222-2222-2222-2222-222222222222}"
)

func envFakeAdapterEth() netcfg.Adapter {
	return netcfg.Adapter{GUID: envGUIDEth, Name: "以太网", Index: 12, Up: true, IfType: 6,
		DHCP: false, IPv4: []string{"192.168.10.50"}, Masks: []string{"255.255.255.0"}, Gateways: []string{"192.168.10.1"},
		DNS: []string{"192.168.10.2"}, DNSMode: netcfg.DNSConfig{Mode: model.ModeManual, Servers: []string{"192.168.10.2"}},
		InterfaceMetric: netcfg.InterfaceMetric{Value: 30, Automatic: netcfg.Yes, Read: true},
		GatewayMetrics:  map[string]int{"192.168.10.1": 0}}
}

func envFakeAdapterWLAN() netcfg.Adapter {
	return netcfg.Adapter{GUID: envGUIDWLAN, Name: "WLAN", Index: 7, Up: true, IfType: 71,
		DHCP: true, IPv4: []string{"10.0.0.7"}, Masks: []string{"255.255.255.0"}, Gateways: []string{"10.0.0.1"},
		DNS: []string{"10.0.0.2"}, DNSMode: netcfg.DNSConfig{Mode: model.ModeManual, Servers: []string{"10.0.0.2"}},
		InterfaceMetric: netcfg.InterfaceMetric{Value: 25, Automatic: netcfg.Yes, Read: true},
		GatewayMetrics:  map[string]int{"10.0.0.1": 0}}
}

// envFake is the simulated system of the environment window tests: adapter
// writes through the configsvc boundary and a system proxy, all in memory.
type envFake struct {
	adapters    []netcfg.Adapter
	proxy       environment.ProxyConfig
	writes      []netcfg.Request
	proxyWrites []environment.ProxyConfig
	writeErr    func(req netcfg.Request) error
	savedSnaps  []environment.Snapshot
}

func newEnvFake() *envFake {
	return &envFake{adapters: []netcfg.Adapter{envFakeAdapterEth(), envFakeAdapterWLAN()},
		proxy: environment.ProxyConfig{Enabled: false, Server: "127.0.0.1:7890"}}
}

func (f *envFake) readAdapters() ([]netcfg.Adapter, error) {
	out := make([]netcfg.Adapter, 0, len(f.adapters))
	for _, ad := range f.adapters {
		c := ad
		c.IPv4 = append([]string(nil), ad.IPv4...)
		c.Masks = append([]string(nil), ad.Masks...)
		c.Gateways = append([]string(nil), ad.Gateways...)
		c.DNS = append([]string(nil), ad.DNS...)
		c.DNSMode.Servers = append([]string(nil), ad.DNSMode.Servers...)
		out = append(out, c)
	}
	return out, nil
}

func (f *envFake) write(req netcfg.Request) ([]string, error) {
	f.writes = append(f.writes, req)
	if f.writeErr != nil {
		if err := f.writeErr(req); err != nil {
			return nil, err
		}
	}
	for i := range f.adapters {
		ad := &f.adapters[i]
		if ad.Name != req.Adapter {
			continue
		}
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
			srv := append([]string(nil), req.DNS...)
			ad.DNS = srv
			ad.DNSMode = netcfg.DNSConfig{Mode: model.ModeManual, Servers: srv}
		}
		switch req.ResolveMetric() {
		case model.ModeAuto:
			ad.InterfaceMetric = netcfg.InterfaceMetric{Value: 5, Automatic: netcfg.Yes, Read: true}
		case model.ModeManual:
			ad.InterfaceMetric = netcfg.InterfaceMetric{Value: req.InterfaceMetric.Value, Automatic: netcfg.No, Read: true}
		}
		return []string{"(模拟写入) " + req.Adapter}, nil
	}
	return nil, fmt.Errorf("网卡 %s 不在系统中", req.Adapter)
}

func (f *envFake) executor() environment.Executor {
	return environment.Executor{
		ReadAdapters: f.readAdapters,
		Config: configsvc.Executor{Write: f.write, WriteAddr: f.write, WriteDNSRequest: f.write,
			WriteGateways: func(name string, gws []model.Gateway) ([]string, error) {
				return f.write(netcfg.Request{Adapter: name, Gateways: gws, AddressMode: model.ModeManual})
			}, Read: f.readAdapters},
		ConfigOpts: configsvc.ExecuteOptions{Interval: time.Millisecond, StaticTimeout: 200 * time.Millisecond,
			LeaseInterval: time.Millisecond, LeaseFirstDelay: time.Millisecond, LeaseTimeout: 30 * time.Millisecond,
			LeaseSameAfter: 10 * time.Millisecond},
		ReadProxy: func() (environment.ProxyConfig, error) { return f.proxy, nil },
		WriteProxy: func(p environment.ProxyConfig) error {
			f.proxyWrites = append(f.proxyWrites, p)
			f.proxy = p
			return nil
		},
		SaveSnapshot: func(sn environment.Snapshot) error {
			c := sn.Clone()
			for i := range f.savedSnaps {
				if f.savedSnaps[i].ID == sn.ID {
					f.savedSnaps[i] = *c
					return nil
				}
			}
			f.savedSnaps = append(f.savedSnaps, *c)
			return nil
		},
	}
}

// newEnvTestApp builds a headless app with the fake system, a temporary
// environments.json and the fake adapters already listed.
func newEnvTestApp(t *testing.T) (*App, *envFake) {
	t.Helper()
	app := newTestApp(t)
	f := newEnvFake()
	ex := f.executor()
	st := environment.NewStore(app.store.Dir)
	app.Env.store = st
	app.Env.exec = &ex
	ex.SaveSnapshot = func(sn environment.Snapshot) error {
		// 组合快照落真实临时文件，验证持久化钩子；退出记录同理。
		return st.SaveSnapshot(sn)
	}
	ex.SaveExit = st.SaveExit
	ex.DropExit = st.DropExit
	app.Env.exec = &ex
	app.applyAdapters(f.adapters)
	app.loadEnvironments()
	return app, f
}

// fillSampleEnvDraft fills the new-environment draft with a two-adapter
// environment: eth static .10 + manual DNS .53 + manual metric 50, WLAN DHCP
// + automatic DNS, system proxy enabled.
func fillSampleEnvDraft(app *App, name string) {
	d := app.Env.Draft
	d.Name = name
	d.Note = "测试环境"
	if len(d.Adapters) < 2 {
		return
	}
	a := &d.Adapters[0]
	a.Role = environment.RoleBusiness
	a.AddressAction = "应用"
	a.AddressMode = "静态"
	a.AddressIP = "192.168.10.10"
	a.AddressMask = "255.255.255.0"
	a.AddressGW = "192.168.10.1"
	a.DNSAction = "应用"
	a.DNSMode = "手动"
	a.DNSServers = "192.168.10.53"
	a.MetricAction = "应用"
	a.MetricMode = "手动"
	a.MetricValue = "50"
	b := &d.Adapters[1]
	b.Role = environment.RoleInternet
	b.AddressAction = "应用"
	b.AddressMode = "自动获取（DHCP）"
	b.DNSAction = "应用"
	b.DNSMode = "自动获取"
	b.MetricAction = "保持"
	d.ProxyAction = "应用"
	d.ProxyEnabled = true
	d.ProxyServer = "10.0.0.8:8080"
}

func TestEnvironmentEditorCreateEditCopyDelete(t *testing.T) {
	app, _ := newEnvTestApp(t)
	if len(app.Env.Envs) != 0 {
		t.Fatalf("新数据目录应没有环境")
	}
	// 新建并保存。
	app.envStartNew()
	editor := ui.NewTester(app.EnvironmentsView, 1020, 720)
	assertHoverHelp(t, editor, "以太网标识说明", envGUIDEth)
	if editor.HasText("暂无网络环境") || editor.HasText("点击「新建环境」") {
		t.Fatal("开始编辑后还在提示新建环境")
	}
	if app.Env.Draft == nil || len(app.Env.Draft.Adapters) != 2 {
		t.Fatalf("新建草稿应列出两张网卡：%+v", app.Env.Draft)
	}
	fillSampleEnvDraft(app, "客户现场")
	app.envSaveDraft()
	if app.Env.Draft != nil {
		t.Fatalf("保存后应关闭编辑：%q", app.Env.Draft.Err)
	}
	if len(app.Env.Envs) != 1 || app.Env.Envs[0].Name != "客户现场" || app.Env.Selected != app.Env.Envs[0].ID {
		t.Fatalf("保存后应选中新环境：%+v", app.Env.Envs)
	}
	saved := app.Env.Envs[0]
	if saved.Adapters[0].Address.Mode != environment.ModeStatic || saved.Adapters[0].Address.IPv4[0] != "192.168.10.10" {
		t.Fatalf("地址预设未保存：%+v", saved.Adapters[0].Address)
	}
	if saved.Adapters[0].DNS.Servers[0] != "192.168.10.53" || saved.Adapters[0].Metric.Value != 50 || saved.Adapters[0].Role != environment.RoleBusiness {
		t.Fatalf("DNS/跃点/角色未保存：%+v", saved.Adapters[0])
	}
	if saved.Proxy == nil || !saved.Proxy.Enabled || saved.Proxy.Server != "10.0.0.8:8080" {
		t.Fatalf("系统代理未保存：%+v", saved.Proxy)
	}
	// 文件确实写入临时数据目录。
	st, err := environment.NewStore(app.store.Dir).Load()
	if err != nil || len(st.Environments) != 1 || st.Environments[0].Name != "客户现场" {
		t.Fatalf("environments.json 应可回读：%v %+v", err, st)
	}

	// 同名拒绝，不落盘。
	app.envStartNew()
	fillSampleEnvDraft(app, "客户现场")
	app.envSaveDraft()
	if app.Env.Draft == nil || !strings.Contains(app.Env.Draft.Err, "同名") {
		t.Fatalf("同名环境应被拒绝并保留草稿：%+v", app.Env.Draft)
	}
	if len(app.Env.Envs) != 1 {
		t.Fatalf("同名拒绝后环境数不应变化")
	}
	app.envCancelEdit()

	// 编辑改名，保留创建时间与使用计数。
	created := app.Env.Envs[0].CreatedAt
	app.envEditSelected()
	if app.Env.Draft == nil || app.Env.Draft.IsNew || app.Env.Draft.Name != "客户现场" {
		t.Fatalf("编辑草稿应带出原值：%+v", app.Env.Draft)
	}
	app.Env.Draft.Name = "客户现场 B"
	app.Env.Draft.Note = "改名后"
	app.envSaveDraft()
	if len(app.Env.Envs) != 1 || app.Env.Envs[0].Name != "客户现场 B" || app.Env.Envs[0].Note != "改名后" {
		t.Fatalf("改名未保存：%+v", app.Env.Envs[0])
	}
	if !app.Env.Envs[0].CreatedAt.Equal(created) {
		t.Fatalf("改名不应改变创建时间")
	}

	// 复制。
	app.envCopySelected()
	if len(app.Env.Envs) != 2 {
		t.Fatalf("复制后应有 2 个环境：%d", len(app.Env.Envs))
	}
	copied := app.envSelected()
	if copied == nil || copied.ID == saved.ID || copied.Name != "客户现场 B 副本" {
		t.Fatalf("副本命名或选择不符：%+v", copied)
	}
	if copied.Adapters[0].Address.IPv4[0] != "192.168.10.10" {
		t.Fatalf("副本应保留完整预设")
	}

	// 删除需要两次点击；第一次只提示。
	app.Env.Selected = saved.ID
	app.envDeleteSelected()
	if len(app.Env.Envs) != 2 || app.Env.DeleteArmed != saved.ID {
		t.Fatalf("第一次删除点击应只提示确认")
	}
	app.envDeleteSelected()
	if len(app.Env.Envs) != 1 || app.Env.Envs[0].ID != copied.ID {
		t.Fatalf("第二次点击应删除所选环境：%+v", app.Env.Envs)
	}
}

func TestEnvironmentPreviewConfirmApplyAndExitRestore(t *testing.T) {
	app, f := newEnvTestApp(t)
	app.envStartNew()
	fillSampleEnvDraft(app, "客户现场")
	app.envSaveDraft()
	id := app.Env.Selected

	// 预览只读：不写入任何系统设置。
	app.envPreviewSelected()
	if app.Env.Preview == nil || !app.Env.PreviewOpen {
		t.Fatalf("应生成组合差异预览")
	}
	if len(f.writes) != 0 || len(f.proxyWrites) != 0 || len(app.Env.Active) != 0 {
		t.Fatalf("预览不得写入或保存退出记录：writes=%d proxy=%d active=%d", len(f.writes), len(f.proxyWrites), len(app.Env.Active))
	}
	if app.Env.Preview.Changes == 0 {
		t.Fatalf("预览应显示变更项：%+v", app.Env.Preview.Items)
	}
	// 渲染预览面板，确认界面可构建且列出确认按钮。
	tt := ui.NewTester(app.EnvironmentsView, 1020, 720)
	assertHoverHelp(t, tt, "网络环境说明", "预设方案用于单张网卡", "按网卡 GUID 组合多张网卡")
	for _, want := range []string{"网络环境", "客户现场", "组合差异预览 — 确认后才会写入", "确认执行", "取消"} {
		if !tt.HasText(want) {
			t.Errorf("预览界面缺少 %q", want)
		}
	}

	// 确认执行：共享 Apply.tasks，写两张网卡与系统代理，保存组合快照与退出记录。
	app.envConfirmApply()
	if app.Env.Report == nil || app.Env.Report.Status != environment.StatusVerified {
		t.Fatalf("应用应全部验证通过：%+v", app.Env.Report)
	}
	if app.ApplyBusy() {
		t.Fatalf("应用结束后应释放 Apply.tasks")
	}
	if len(f.writes) != 2 || len(f.proxyWrites) != 1 {
		t.Fatalf("应写入两张网卡与一次代理：writes=%d proxy=%d", len(f.writes), len(f.proxyWrites))
	}
	if f.adapters[0].IPv4[0] != "192.168.10.10" || f.adapters[0].DNS[0] != "192.168.10.53" || f.adapters[0].InterfaceMetric.Value != 50 {
		t.Fatalf("以太网未设为环境目标：%+v", f.adapters[0])
	}
	if f.adapters[1].DNSMode.Mode != model.ModeAuto || f.adapters[1].InterfaceMetric.Value != 25 {
		t.Fatalf("WLAN 应为自动 DNS 且跃点保持：%+v", f.adapters[1])
	}
	if !f.proxy.Enabled || f.proxy.Server != "10.0.0.8:8080" {
		t.Fatalf("系统代理未应用：%+v", f.proxy)
	}
	if len(app.Env.Active) != 1 || app.Env.Active[0].EnvironmentID != id {
		t.Fatalf("应保存退出恢复记录：%+v", app.Env.Active)
	}
	// 组合快照已写入临时数据目录的 environments.json。
	if stNow, err := environment.NewStore(app.store.Dir).Load(); err != nil || len(stNow.Snapshots) != 1 || stNow.Snapshots[0].Result != "已验证" || len(stNow.Snapshots[0].Adapters) != 2 {
		t.Fatalf("组合快照未持久化：%v %+v", err, stNow)
	}
	if app.Env.PreviewOpen || app.Env.Preview != nil {
		t.Fatalf("执行后应关闭预览")
	}
	// 报告面板可渲染。
	tt = ui.NewTester(app.EnvironmentsView, 1020, 720)
	if !tt.HasText("执行报告") || !tt.HasText("已验证") {
		t.Errorf("执行报告面板未显示结论")
	}
	// 活动环境不能删除，切换到另一环境被阻止。
	app.envDeleteSelected()
	app.envDeleteSelected()
	if len(app.Env.Envs) != 1 {
		t.Fatalf("活动环境不应被删除")
	}
	app.envStartNew()
	fillSampleEnvDraft(app, "另一个现场")
	app.envSaveDraft()
	otherID := app.Env.Selected
	app.envPreviewByID(otherID)
	if app.Env.PreviewOpen || !strings.Contains(app.statusText(), "仍处于活动状态") {
		t.Fatalf("另一环境活动时应阻止切换：%s", app.statusText())
	}

	// 退出环境：恢复全部原值并删除活动记录。
	app.Env.Selected = id
	app.envExitActive(id)
	if app.Env.Report == nil || app.Env.Report.Status != environment.StatusExitVerified {
		t.Fatalf("退出环境应恢复原值：%+v", app.Env.Report)
	}
	if len(app.Env.Active) != 0 {
		t.Fatalf("退出后不应再有活动记录：%+v", app.Env.Active)
	}
	if f.adapters[0].IPv4[0] != "192.168.10.50" || f.adapters[0].DNS[0] != "192.168.10.2" || f.adapters[0].InterfaceMetric.Automatic != netcfg.Yes {
		t.Fatalf("以太网未恢复原值：%+v", f.adapters[0])
	}
	if f.adapters[1].DNSMode.Mode != model.ModeManual || f.adapters[1].DNS[0] != "10.0.0.2" {
		t.Fatalf("WLAN 未恢复原值：%+v", f.adapters[1])
	}
	if f.proxy.Enabled || f.proxy.Server != "127.0.0.1:7890" {
		t.Fatalf("系统代理未恢复原值：%+v", f.proxy)
	}
	// 退出记录已从文件删除。
	st, err := environment.NewStore(app.store.Dir).Load()
	if err != nil || len(st.Active) != 0 || len(st.Environments) != 2 {
		t.Fatalf("退出后文件应保留定义且无活动记录：%v active=%d envs=%d", err, len(st.Active), len(st.Environments))
	}
}

func TestEnvironmentQuitHonorsChoiceAndFailure(t *testing.T) {
	for _, choice := range []string{"keep", "restore", "retry"} {
		t.Run(choice, func(t *testing.T) {
			app, f := newEnvTestApp(t)
			app.envStartNew()
			fillSampleEnvDraft(app, "临时现场")
			app.envSaveDraft()
			app.envPreviewSelected()
			app.envConfirmApply()
			if app.envActiveCount() != 1 {
				t.Fatalf("未创建环境恢复记录：%s", app.statusText())
			}
			quit := 0
			app.RequestQuit(func() { quit++ })
			if quit != 0 || !app.Snap.ExitOpen {
				t.Fatal("有活动环境时退出未确认")
			}
			app.ExitCancel()
			if quit != 0 || app.envActiveCount() != 1 {
				t.Fatal("取消退出修改了活动状态")
			}
			app.RequestQuit(func() { quit++ })
			if choice == "keep" {
				app.ExitKeepAll()
				if quit != 1 || app.envActiveCount() != 1 || !f.proxy.Enabled {
					t.Fatal("保留退出应保留环境状态和恢复依据")
				}
				return
			}
			if choice == "retry" {
				f.writeErr = func(netcfg.Request) error { return errors.New("模拟恢复故障") }
				app.ExitRestoreAll()
				if quit != 0 || !app.Snap.ExitOpen || app.envActiveCount() != 1 {
					t.Fatal("失败后应保留窗口和活动环境")
				}
				f.writeErr = nil
			}
			app.ExitRestoreAll()
			if quit != 1 || app.envActiveCount() != 0 || f.proxy.Enabled || f.adapters[0].IPv4[0] != "192.168.10.50" {
				t.Fatalf("退出时未恢复原环境：%s", app.statusText())
			}
		})
	}
}

func TestEnvironmentConfirmDriftWritesNothing(t *testing.T) {
	app, f := newEnvTestApp(t)
	app.envStartNew()
	fillSampleEnvDraft(app, "客户现场")
	app.envSaveDraft()
	app.envPreviewSelected()
	if app.Env.Preview == nil {
		t.Fatalf("应有预览")
	}
	// 外部修改网卡地址：确认的预览已过期。
	f.adapters[0].IPv4 = []string{"192.168.10.77"}
	app.envConfirmApply()
	if app.Env.Report == nil || app.Env.Report.Status != environment.StatusDrift {
		t.Fatalf("预览后外部变化应判为需重新确认：%+v", app.Env.Report)
	}
	if len(f.writes) != 0 || len(f.proxyWrites) != 0 || len(app.Env.Active) != 0 {
		t.Fatalf("漂移时不得写入任何设置或记录")
	}
}

func TestEnvironmentApplySharesApplyTasksAndReportsFailure(t *testing.T) {
	app, f := newEnvTestApp(t)
	app.envStartNew()
	fillSampleEnvDraft(app, "客户现场")
	app.envSaveDraft()
	app.envPreviewSelected()

	// 单卡应用占用同一张网卡的任务：环境应用应拒绝，且不动已确认的预览。
	key := strings.ToLower(envGUIDEth)
	held, err := app.Apply.tasks.Begin(tasks.Key(key), time.Minute)
	if err != nil {
		t.Fatalf("占用任务失败：%v", err)
	}
	app.envConfirmApply()
	if app.Env.Report != nil {
		t.Fatalf("网卡正忙时不得执行")
	}
	if !strings.Contains(app.statusText(), "正在应用其他配置") {
		t.Fatalf("应提示网卡正忙：%s", app.statusText())
	}
	if len(f.writes) != 0 {
		t.Fatalf("网卡正忙时不得写入")
	}
	if app.Env.Preview == nil || !app.Env.PreviewOpen {
		t.Fatalf("网卡正忙时已确认的预览应保留")
	}
	app.Apply.tasks.End(held)

	// 第二张网卡失败：第一张网卡被补偿，报告逐项写明。
	f.writeErr = func(req netcfg.Request) error {
		if req.Adapter == "WLAN" {
			return errors.New("模拟 WLAN 写入失败")
		}
		return nil
	}
	app.envConfirmApply()
	if app.Env.Report == nil || app.Env.Report.Status != environment.StatusCompensated {
		t.Fatalf("第二张网卡失败应补偿成功：%+v", app.Env.Report)
	}
	if f.adapters[0].IPv4[0] != "192.168.10.50" || f.adapters[0].DNS[0] != "192.168.10.2" {
		t.Fatalf("以太网应补偿回原值：%+v", f.adapters[0])
	}
	if len(app.Env.Active) != 0 {
		t.Fatalf("补偿完成后不应留下活动记录：%+v", app.Env.Active)
	}
	sawWLANFail, sawEthComp := false, false
	for _, it := range app.Env.Report.Items {
		if it.Label == "WLAN（互联网出口）" && it.Field == environment.FieldDNS && it.Outcome == environment.OutFailed {
			sawWLANFail = true
		}
		if it.Label == "以太网（业务网卡）" && it.Field == environment.FieldAddress && it.Outcome == environment.OutCompensated {
			sawEthComp = true
		}
	}
	if !sawWLANFail || !sawEthComp {
		t.Fatalf("报告应逐项写明失败与补偿：%v", app.Env.Report.Details())
	}
	if app.ApplyBusy() {
		t.Fatalf("失败补偿后也应释放 Apply.tasks")
	}
}

func TestEnvironmentFileLoadAndSaveFailureKeepsState(t *testing.T) {
	app, _ := newEnvTestApp(t)
	app.envStartNew()
	fillSampleEnvDraft(app, "客户现场")
	app.envSaveDraft()
	if len(app.Env.Envs) != 1 {
		t.Fatalf("应保存 1 个环境")
	}
	// 损坏 environments.json：读取报告备份，保存被拒绝并保留原文件。
	path := environment.NewStore(app.store.Dir).Path()
	broken := []byte(`{"version":1,"checksum":"sha256:bad","state":{}}`)
	if err := os.WriteFile(path, broken, 0o644); err != nil {
		t.Fatalf("写入损坏文件失败：%v", err)
	}
	app.envRefresh()
	if app.Env.LoadErr == "" || !strings.Contains(app.Env.LoadErr, "备份") {
		t.Fatalf("损坏文件应报告已备份：%q", app.Env.LoadErr)
	}
	app.envStartNew()
	fillSampleEnvDraft(app, "新的")
	app.envSaveDraft()
	if app.Env.Draft == nil || !strings.Contains(app.Env.Draft.Err, "读取失败") {
		t.Fatalf("读取失败时应拒绝覆盖文件：%+v", app.Env.Draft)
	}
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != string(broken) {
		t.Fatalf("拒绝保存后原文件不得改动：%v", err)
	}
}

func TestEnvironmentEditorRejectsBadDraft(t *testing.T) {
	app, _ := newEnvTestApp(t)
	app.envStartNew()
	d := app.Env.Draft
	d.Name = ""
	app.envSaveDraft()
	if app.Env.Draft == nil || !strings.Contains(app.Env.Draft.Err, "名称") {
		t.Fatalf("空名称应被拒绝：%+v", app.Env.Draft)
	}
	d.Name = "坏地址"
	a := &d.Adapters[0]
	a.AddressAction = "应用"
	a.AddressMode = "静态"
	a.AddressIP = "999.1.1.1"
	a.AddressMask = "255.255.255.0"
	app.envSaveDraft()
	if app.Env.Draft == nil || !strings.Contains(app.Env.Draft.Err, "地址") {
		t.Fatalf("坏地址应被拒绝：%+v", app.Env.Draft)
	}
	if len(app.Env.Envs) != 0 {
		t.Fatalf("无效草稿不得保存")
	}
	// 分流目标解析：每行一个，支持 /prefix 与空格掩码。
	targets, err := parseEnvRouteTargets("172.16.0.0/12\n10.20.0.0 255.255.0.0 直连")
	if err != nil || len(targets) != 2 || targets[0].Mask != "255.240.0.0" || !targets[1].Direct || targets[1].Mask != "255.255.0.0" {
		t.Fatalf("分流目标解析不符：%v %+v", err, targets)
	}
}
