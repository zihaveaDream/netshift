package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

// 离线验收辅助：所有进程、网卡、套接字与策略均为内存合成数据。
// 禁止在此文件中调用 ListListeners / ListSocketSnapshot / ReadPolicy / RecheckFlow 真实路径。

const (
	qaTrafficWifiGUID = "11111111-1111-1111-1111-111111111111"
	qaTrafficVMGUID   = "22222222-2222-2222-2222-222222222222"
	qaTrafficProgPath = `C:\qa-traffic\node.exe`
	qaTrafficOtherPth = `C:\qa-traffic\other.exe`
)

func qaTrafficProc(pid uint32, name, path, app string, started time.Time) fw.Process {
	return fw.Process{PID: pid, Name: name, Path: path, App: app, Started: started}
}

func qaTrafficAdapters() []fw.Adapter {
	return []fw.Adapter{
		{GUID: qaTrafficWifiGUID, Name: "Wi-Fi", Index: 3, Up: true, Addresses: []string{"10.0.0.5", "2001:db8:1::5"}, Profiles: []string{fw.Private}},
		{GUID: qaTrafficVMGUID, Name: "VMnet8", Index: 8, Up: true, Addresses: []string{"192.168.2.1", "2001:db8:2::1"}, Profiles: []string{fw.Private}},
	}
}

func qaTrafficRule(guid, name, proto, lport, raddr, action string, enabled bool) fw.Rule {
	return fw.Rule{
		ID:       fw.RuleID{Device: "qa-dev", Source: fw.OriginWindows, Store: "PersistentStore", Name: guid},
		Instance: "inst-" + guid, Version: "rv-" + guid, Name: name, Origin: fw.OriginWindows,
		Direction: fw.Inbound, Action: action, Protocol: proto, Program: fw.Any,
		Service: fw.Any, InterfaceType: fw.Any, LocalAddr: fw.Any, RemoteAddr: raddr,
		LocalPort: lport, RemotePort: fw.Any, Interfaces: []string{fw.Any}, Profiles: []string{fw.Any},
		Enabled: enabled, Persistent: true, Active: enabled, Writable: true, Extra: map[string]string{},
	}
}

func qaTrafficBasePolicy() fw.Policy {
	return fw.Policy{
		Device: "qa-dev", Version: "pol-v1", At: time.Now().Add(-time.Minute),
		Adapters: qaTrafficAdapters(),
		Profiles: []fw.Profile{{
			Name: fw.Private, Source: "Local", Version: "pv1", Active: true, Enabled: true,
			MergeLocal: true, DefaultInbound: fw.Block, DefaultOutbound: fw.Allow, Writable: true,
		}},
		Rules:       []fw.Rule{},
		ActiveRules: []fw.Rule{},
	}
}

func qaTrafficApp() *App {
	a := &App{}
	a.fw.tab = fwPorts
	v := fwNewView()
	a.fw.view, a.fw.views[fwPorts] = v, v
	a.fw.policy = qaTrafficBasePolicy()
	a.fw.tags = fw.TagIndex{Version: "tags-v1"}
	a.fw.ctx = context.Background()
	return a
}

func qaTrafficTester(t *testing.T, w, h int, view func(*ui.Context)) *ui.Tester {
	t.Helper()
	return ui.NewTester(view, w, h)
}

func qaTrafficFamVerdict(nv trafficNICVerdict, fam string) trafficFamilyVerdict {
	for _, fv := range nv.Fams {
		if fv.Family == fam {
			return fv
		}
	}
	return trafficFamilyVerdict{}
}

func TestFWAcceptPortAddressSpecificAccess(t *testing.T) {
	a := qaTrafficApp()
	ads := a.fw.policy.Adapters
	ad := &ads[0]
	ad.Addresses = []string{"10.0.0.12", "10.0.0.2", "10.0.0.2", "127.0.0.1", "0.0.0.0", "239.1.1.1", "2001:db8::12", "2001:db8::2", "::1"}
	proc := qaTrafficProc(4321, "node.exe", qaTrafficProgPath, "服务", time.Unix(1, 0))
	v4 := fw.Flow{Process: proc, Protocol: fw.UDP, LocalAddr: "0.0.0.0", Family: fw.IPv4, LocalPort: 20128}
	v6 := v4
	v6.Family, v6.LocalAddr = fw.IPv6, "::"
	g := buildTrafficPortGroups([]fw.Flow{v6, v4})[0]
	r := qaTrafficRule("one", "仅部分地址", fw.UDP, "20128", fw.Any, fw.Allow, true)
	r.LocalAddr = "10.0.0.2,2001:db8::2"
	a.fw.policy.ActiveRules = []fw.Rule{r}
	nv := a.trafficNICCached(g, *ad, ads, nil)
	addresses := []string{"10.0.0.2", "10.0.0.12", "2001:db8::2", "2001:db8::12"}
	if label, _ := trafficNICLabel(g, nv); label != portRestricted || len(nv.Fams) != len(addresses) {
		t.Fatalf("多地址汇总丢失差异：%s %+v", label, nv.Fams)
	}
	for i, ip := range addresses {
		want := []string{portRuleAllow, portDefaultDeny}[i%2]
		label, _ := trafficFamilyLabel(g, nv.Fams[i], fw.Private)
		if label != want || nv.Fams[i].LocalIP != ip || !strings.Contains(trafficNICTooltip(g, nv, *ad), ip) {
			t.Fatalf("第 %d 个地址应为 %s %s：%+v", i, ip, want, nv.Fams[i])
		}
	}
	slices.Reverse(ad.Addresses)
	reordered := a.trafficNICCached(g, *ad, ads, nil)
	if len(a.fw.traffic.nicCache) != 1 || reordered.Fams[0].LocalIP != addresses[0] {
		t.Fatal("地址顺序变化不应改变判定或增加缓存项")
	}
	first, second := v4, v4
	first.LocalAddr, second.LocalAddr = "10.0.0.12", "10.0.0.2"
	specific := buildTrafficPortGroups([]fw.Flow{first, second})[0]
	multi := a.trafficNICCached(specific, *ad, ads, nil)
	if label, _ := trafficNICLabel(specific, multi); label != portRestricted || len(multi.Fams) != 2 ||
		multi.Fams[0].Status != fw.VerdictAllow || multi.Fams[1].Status != fw.VerdictDefBlock {
		t.Fatalf("多个指定绑定只判定了首个地址：%+v", multi.Fams)
	}
	ad.Addresses = []string{"10.0.0.12", "2001:db8::2"}
	changed := a.trafficNICCached(g, *ad, ads, nil)
	if label, _ := trafficNICLabel(g, changed); label != portDifferentFamilies {
		t.Fatalf("地址变更后沿用了旧缓存：%s", label)
	}
	missing := []string{"UDP IPv6"}
	partial := mergePartialPortGroups([]trafficPortGroup{g}, []fw.Flow{v4}, missing)
	if len(partial) != 1 || !partial[0].HasV6 || !partial[0].HasV4 {
		t.Fatalf("成功读取的 IPv4 覆盖了缺失的 IPv6：%+v", partial)
	}
	nv = a.trafficNICCached(partial[0], *ad, ads, missing)
	if len(nv.Fams) != 2 || nv.Fams[0].Status != fw.VerdictDefBlock || !nv.Fams[1].ReadFailed {
		t.Fatalf("缺失范围未按族隔离：%+v", nv.Fams)
	}
}

func TestFWAcceptPortCompleteSourceSets(t *testing.T) {
	for _, tc := range []struct {
		name, left, right, want string
	}{
		{"第三段不同", "192.0.2.1,192.0.2.3,192.0.2.5", "192.0.2.1,192.0.2.3,192.0.2.7", portRestricted},
		{"顺序重复和区间等价", "192.0.2.5,192.0.2.1,192.0.2.2,192.0.2.5", "192.0.2.1-192.0.2.2,192.0.2.5", portSpecificIP},
		{"子网与覆盖等价", "192.0.2.3/30,192.0.2.2", "192.0.2.0-192.0.2.3", portSpecificIP},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := qaTrafficApp()
			p := &a.fw.policy
			p.Profiles[0].Interfaces = []string{qaTrafficWifiGUID}
			p.Adapters[0].Addresses = []string{"10.0.0.5", "10.0.0.9"}
			for i, remote := range []string{tc.left, tc.right} {
				for j, item := range strings.Split(remote, ",") {
					id := fmt.Sprintf("source-%d-%d", i, j)
					r := qaTrafficRule(id, id, fw.TCP, "20128", item, fw.Allow, true)
					r.LocalAddr, r.Interfaces = p.Adapters[0].Addresses[i], []string{qaTrafficWifiGUID}
					p.ActiveRules = append(p.ActiveRules, r)
				}
			}
			// 未进入生效集的同名程序规则不参与来源比较。
			inactive := qaTrafficRule("inactive", "仅持久目录", fw.TCP, "20128", "203.0.113.111", fw.Allow, true)
			inactive.LocalAddr = "10.0.0.5"
			p.Rules = []fw.Rule{inactive}
			g, _ := qaViewPortGroup(qaTrafficProgPath, "node.exe", 701, "0.0.0.0", 20128, fw.TCP)
			nv := a.trafficNICCached(g, p.Adapters[0], p.Adapters, nil)
			if len(nv.Fams) != 2 || nv.Fams[0].Status != fw.VerdictOnlyIP || nv.Fams[1].Status != fw.VerdictOnlyIP {
				t.Fatalf("未取得两个独立来源判据：%+v", nv)
			}
			if got, _ := trafficNICLabel(g, nv); got != tc.want {
				t.Fatalf("汇总=%s，期望=%s；来源 %v / %v", got, tc.want, nv.Fams[0].sources, nv.Fams[1].sources)
			}
			if tc.want == portRestricted && nv.Fams[0].Restrict != nv.Fams[1].Restrict {
				t.Fatal("本例应覆盖两个摘要相同但完整来源不同的情况")
			}
		})
	}
}

func TestFWAcceptPortSourceBeyondDisplayLimit(t *testing.T) {
	a := qaTrafficApp()
	p := &a.fw.policy
	p.Adapters[0].Addresses = []string{"10.0.0.5", "10.0.0.9"}
	for i := 1; i <= 241; i++ {
		name := fmt.Sprintf("allow-%03d", i)
		r := qaTrafficRule(name, name, fw.TCP, "20128", fmt.Sprintf("192.0.2.%d", i), fw.Allow, true)
		r.LocalAddr = "10.0.0.5,10.0.0.9"
		p.ActiveRules = append(p.ActiveRules, r)
	}
	for i, local := range p.Adapters[0].Addresses {
		name := fmt.Sprintf("zz-%d", i)
		r := qaTrafficRule(name, name, fw.TCP, "20128", fmt.Sprintf("203.0.113.%d", i+1), fw.Allow, true)
		r.LocalAddr = local
		p.ActiveRules = append(p.ActiveRules, r)
	}
	g, _ := qaViewPortGroup(qaTrafficProgPath, "node.exe", 701, "0.0.0.0", 20128, fw.TCP)
	nv := a.trafficNICCached(g, p.Adapters[0], p.Adapters, nil)
	if label, _ := trafficNICLabel(g, nv); label != portRestricted || len(nv.Fams) != 2 {
		t.Fatalf("关联规则的展示上限影响了来源判定：%s", label)
	}
	for i, f := range nv.Fams {
		if !strings.Contains(portSourceSummary(f.sources, len(f.sources)), fmt.Sprintf("203.0.113.%d", i+1)) {
			t.Fatalf("第 %d 个地址的未展示来源丢失：%v", i, f.sources)
		}
	}
}

func TestFWAcceptPortDualStackSourceScopes(t *testing.T) {
	a := qaTrafficApp()
	p := &a.fw.policy
	v4 := qaTrafficRule("v4", "IPv4", fw.TCP, "20128", "192.0.2.1", fw.Allow, true)
	v6 := qaTrafficRule("v6", "IPv6", fw.TCP, "20128", "2001:db8:5::1", fw.Allow, true)
	v4.LocalAddr, v6.LocalAddr = "10.0.0.5", "2001:db8:1::5"
	p.ActiveRules = []fw.Rule{v4, v6}
	_, flows := qaViewPortGroup(qaTrafficProgPath, "node.exe", 701, "0.0.0.0", 20128, fw.TCP)
	other := flows[0]
	other.LocalAddr, other.Family = "::", fw.IPv6
	g := buildTrafficPortGroups(append(flows, other))[0]
	nv := a.trafficNICCached(g, p.Adapters[0], p.Adapters, nil)
	if got, _ := trafficNICLabel(g, nv); got != portDifferentFamilies || len(nv.Fams) != 2 || nv.Fams[0].Status != fw.VerdictOnlyIP || nv.Fams[1].Status != fw.VerdictOnlyIP {
		t.Fatalf("两族限制不同却合并展示：%s", got)
	}
	left := trafficFamilyVerdict{Status: fw.VerdictOnlyIP, sources: normalizedPortSources([]string{"2001:db8:1::1/127", "2001:db8:1::2"})}
	right := trafficFamilyVerdict{Status: fw.VerdictOnlyIP, sources: normalizedPortSources([]string{"2001:db8:1::-2001:db8:1::2"})}
	if !samePortSources(left, right) {
		t.Fatal("IPv6 相邻区间未合并")
	}
}

func TestFWAcceptPortLocalizedReason(t *testing.T) {
	for profile, name := range map[string]string{fw.Private: "专用", fw.Public: "公用", fw.Domain: "域"} {
		p := qaTrafficBasePolicy()
		p.Adapters[0].Profiles = []string{profile}
		p.Profiles[0].Name = profile
		g, _ := qaViewPortGroup(qaTrafficProgPath, "node.exe", 701, "0.0.0.0", 20128, fw.TCP)
		for _, action := range []string{fw.Allow, fw.Block} {
			p.Profiles[0].DefaultInbound = action
			nv := evalTrafficNIC(g, p.Adapters[0], p.Adapters, p, "", nil)
			if !strings.Contains(nv.Fams[0].Reason, "按"+name+"网络") || strings.Contains(nv.Fams[0].Reason, profile) {
				t.Fatalf("网络类型未按显示名称输出：%s", nv.Fams[0].Reason)
			}
		}
		const original = "Private 服务（按Private网络） Public Domain"
		p.ActiveRules = []fw.Rule{qaTrafficRule("allow", original, fw.TCP, "20128", fw.Any, fw.Allow, true)}
		nv := evalTrafficNIC(g, p.Adapters[0], p.Adapters, p, "", nil)
		if !strings.Contains(nv.Fams[0].Reason, original) || !strings.Contains(trafficNICTooltip(g, nv, p.Adapters[0]), original) {
			t.Fatal("用户规则名被当作内置文案翻译")
		}
	}
}

func TestFWAcceptPortIPv6ScopeIsolation(t *testing.T) {
	a := qaTrafficApp()
	ads := a.fw.policy.Adapters
	for i := range ads {
		ads[i].IPv6Index = i + 5
		ads[i].Addresses = []string{"fe80::b"}
	}
	proc := qaTrafficProc(201, "node.exe", qaTrafficProgPath, "服务", time.Unix(1, 0))
	flow := fw.Flow{Process: proc, Protocol: fw.TCP, Family: fw.IPv6, LocalAddr: "fe80::b%6", LocalPort: 8080}
	g := buildTrafficPortGroups([]fw.Flow{flow})[0]
	if wrong := a.trafficNICCached(g, ads[0], ads, nil); wrong.Fams[0].Bound {
		t.Fatalf("链路本地地址越过了接口作用域：%+v", wrong)
	}
	if right := a.trafficNICCached(g, ads[1], ads, nil); right.Fams[0].Status != fw.VerdictDefBlock {
		t.Fatalf("指定作用域的接口未独立判定：%+v", right)
	}
	d := &trafficQuickDraft{origin: []fw.Flow{flow}, adapters: ads}
	if quickBoundAddresses(d, ads[0], fw.IPv6) != "" || quickBoundAddresses(d, ads[1], fw.IPv6) != "fe80::b" {
		t.Fatal("草稿与地址作用域判定不一致")
	}
}

func TestFWAcceptPortPolicyMissingScopes(t *testing.T) {
	a := qaTrafficApp()
	s := &a.fw
	ad := s.policy.Adapters[0]
	proc := qaTrafficProc(4321, "node.exe", qaTrafficProgPath, "服务", time.Unix(1, 0))
	flow := fw.Flow{Process: proc, Protocol: fw.UDP, LocalAddr: "0.0.0.0", LocalPort: 20128}
	g := buildTrafficPortGroups([]fw.Flow{flow})[0]
	r := qaTrafficRule("ok", "有效入站", fw.UDP, "20128", fw.Any, fw.Allow, true)
	s.policy.ActiveRules = []fw.Rule{r}
	check := func(want string) {
		t.Helper()
		nv := a.trafficNICCached(g, ad, s.policy.Adapters, nil)
		if got, _ := trafficNICLabel(g, nv); got != want {
			t.Fatalf("缺失 %v：got %q want %q", s.policy.Missing, got, want)
		}
	}
	s.policy.Missing = []string{"PersistentStore 读取失败：权限不足"}
	check(portRuleAllow)
	if len(s.policy.Missing) != 1 || s.portPolicyProblem() != "" {
		t.Fatal("持久目录缺失应保留在完整策略中，且不影响生效入站读数")
	}
	s.policy.Profiles[0].Missing = []string{"PersistentStore 配置文件", "DefaultOutboundAction"}
	s.policy.Profiles[0].Local = map[string]string{"effective.Enabled": "true", "effective.DefaultInbound": fw.Block}
	s.policy.Version = "effective-inbound"
	check(portRuleAllow)
	s.policy.Profiles[0].Missing = append(s.policy.Profiles[0].Missing, "BlockAll")
	s.policy.Version = "missing-inbound"
	check(portUnknown)
	s.policy.Profiles[0].Missing = nil
	s.policy.Missing = append(s.policy.Missing, "ActiveStore 读取失败：超时")
	check(portUnknown)
	s.policy.Missing = []string{"PersistentStore 读取失败：权限不足"}
	s.policy.ActiveRules = nil
	check(portUnknown)
	s.policy.Version = "partial"
	s.policy.Missing = []string{"ActiveStore address 筛选器读取失败：超时"}
	r.LocalAddr, r.Missing = "", []string{"Filter:address"}
	s.policy.ActiveRules = []fw.Rule{r}
	check(portUnknown)
	flow.LocalPort = 20129
	g = buildTrafficPortGroups([]fw.Flow{flow})[0]
	check(portDefaultDeny)
}

func TestFWAcceptPortStatusMeanings(t *testing.T) {
	want := []string{portRuleAllow, portRuleDeny, portDefaultAllow, portDefaultDeny, portSpecificIP, portLocalOnly,
		portNotListening, portAllBlocked, portFirewallOff, portUnconfirmed, portUnknown, portConditionalAllow,
		portConditionalDeny, portRestricted, portDifferentFamilies}
	if len(want) != len(trafficPortStatusMeanings) {
		t.Fatalf("状态说明数量：%d", len(trafficPortStatusMeanings))
	}
	for _, label := range want {
		found := false
		for _, entry := range trafficPortStatusMeanings {
			found = found || entry.label == label && entry.meaning != ""
		}
		if !found {
			t.Errorf("缺少状态说明：%s", label)
		}
	}
}

func TestFWAcceptTrafficAC07PortsAndProcesses(t *testing.T) {
	t0 := time.Date(2026, 12, 24, 8, 0, 0, 0, time.Local)
	proc1 := qaTrafficProc(1011, "node.exe", qaTrafficProgPath, "9router", t0)
	proc1New := qaTrafficProc(1011, "node.exe", qaTrafficProgPath, "9router", t0.Add(time.Hour)) // PID 复用后的新实例
	proc2 := qaTrafficProc(2022, "other.exe", qaTrafficOtherPth, "", t0)                         // 无 App 归属证据

	mkFlow := func(p fw.Process, proto, addr string, fam string) fw.Flow {
		return fw.Flow{Process: p, Protocol: proto, LocalAddr: addr, LocalPort: 20128, Family: fam}
	}
	flows := []fw.Flow{
		mkFlow(proc1, fw.TCP, "127.0.0.1", fw.IPv4),
		mkFlow(proc1, fw.TCP, "192.168.2.1", fw.IPv4),
		mkFlow(proc1, fw.UDP, "0.0.0.0", fw.IPv4),        // 同号 UDP 必须分行
		mkFlow(proc2, fw.TCP, "10.0.0.5", fw.IPv4),       // 同号不同进程分行
		mkFlow(proc1New, fw.TCP, "192.168.2.1", fw.IPv4), // 同 PID 不同启动时间（新实例）分行
	}
	groups := buildTrafficPortGroups(flows)
	if len(groups) != 4 {
		t.Fatalf("汇总行数 = %d，期望 4（TCP/UDP 分协议、不同进程与不同实例分行）", len(groups))
	}
	var gTCP1, gUDP *trafficPortGroup
	for i := range groups {
		g := &groups[i]
		if g.Process.PID == 1011 && g.Process.Started.Equal(t0) && g.Protocol == fw.TCP {
			gTCP1 = g
		}
		if g.Process.PID == 1011 && g.Protocol == fw.UDP {
			gUDP = g
		}
		if g.Process.PID == 2022 && g.Process.App != "" {
			t.Fatalf("无证据应用归属被凭空填造: %+v", g.Process)
		}
	}
	if gTCP1 == nil || len(gTCP1.Bindings) != 2 {
		t.Fatalf("同实例同协议同端口未合并为一行或绑定数错误: %+v", gTCP1)
	}
	if !strings.Contains(gTCP1.AllAddrsText, "127.0.0.1") || !strings.Contains(gTCP1.AllAddrsText, "192.168.2.1") {
		t.Fatalf("汇总行未保留全部绑定地址: %q", gTCP1.AllAddrsText)
	}
	if gTCP1.Bindings[0].Flow.Process.PID != 1011 {
		t.Fatalf("绑定 PID 与样本不一致: %d", gTCP1.Bindings[0].Flow.Process.PID)
	}
	if gUDP == nil || !strings.Contains(trafficBindingDetailLine(gUDP.Bindings[0]), "UDP 端口使用中（无固定对端）") ||
		trafficPortStateLine(*gUDP) != "UDP 20128 使用中" {
		t.Fatalf("UDP 端口状态标注错误: %+v / %s", gUDP, trafficBindingDetailLine(gUDP.Bindings[0]))
	}
	if !strings.Contains(trafficBindingDetailLine(gTCP1.Bindings[0]), "TCP 监听") {
		t.Fatalf("TCP 监听状态标注错误: %s", trafficBindingDetailLine(gTCP1.Bindings[0]))
	}

	a := qaTrafficApp()
	a.fw.tab = fwPorts
	a.fw.traffic.ports = groups
	a.fw.traffic.portsAt = time.Now()
	v := a.fwView()

	t.Run("按端口与应用名即时筛选", func(t *testing.T) {
		v.Query = " 20128 "
		tt := qaTrafficTester(t, 1300, 900, func(c *ui.Context) { a.fwPortsPage(c, 1260, 840) })
		if v.Shown != 4 || !tt.HasText("9router") || !tt.HasText("other.exe") {
			t.Fatalf("搜索 20128 应命中全部 4 行: shown=%d", v.Shown)
		}
		v.Query = "9router"
		tt = qaTrafficTester(t, 1300, 900, func(c *ui.Context) { a.fwPortsPage(c, 1260, 840) })
		if v.Shown != 3 {
			t.Fatalf("按应用名 9router 搜索应命中 PID 1011 的 3 组行: shown=%d", v.Shown)
		}
	})

	t.Run("展开详情显示应用归属缺失说明与全部地址", func(t *testing.T) {
		v.Query = ""
		for _, g := range groups {
			if g.Process.PID == 2022 {
				v.Expanded[g.Key] = true
			}
		}
		tt := qaTrafficTester(t, 1300, 1100, func(c *ui.Context) { a.fwPortsPage(c, 1260, 1040) })
		if !tt.HasText("缺少应用归属显示名证据，优先按进程名展示（other.exe）") {
			t.Fatal("展开行未展示应用归属缺证据时优先进程名的说明")
		}
	})

	t.Run("FW-P01 按 PID 数字搜索进程行", func(t *testing.T) {
		v.Expanded = make(map[string]bool)
		v.Query = "2022"
		tt := qaTrafficTester(t, 1300, 900, func(c *ui.Context) { a.fwPortsPage(c, 1260, 840) })
		// 期望：FW-P01 规定「搜索覆盖应用名、进程名、完整路径、PID、端口和绑定地址」。
		// 实际：纯数字关键词只匹配端口列表，PID=2022 查不到对应进程（Shwon=0）。
		if v.Shown != 1 || !tt.HasText("other.exe") {
			t.Errorf("按 PID 2022 搜索应命中 other.exe 端口行（FW-P01），实际 shown=%d，页面含无匹配提示=%v",
				v.Shown, tt.HasText("没有匹配的记录"))
		}
		v.Query = ""
	})
}

func TestFWAcceptTrafficAC08NICExposureAndFamily(t *testing.T) {
	p := qaTrafficBasePolicy()
	ads := p.Adapters
	wifi, vm := ads[0], ads[1]
	t0 := time.Date(2026, 12, 24, 8, 0, 0, 0, time.Local)
	proc := qaTrafficProc(1011, "node.exe", qaTrafficProgPath, "9router", t0)

	mkGroup := func(proto string, port uint16, addrs ...string) trafficPortGroup {
		var flows []fw.Flow
		for _, ad := range addrs {
			fam := fw.IPv4
			if strings.Contains(ad, ":") {
				fam = fw.IPv6
			}
			flows = append(flows, fw.Flow{Process: proc, Protocol: proto, LocalAddr: ad, LocalPort: port, Family: fam})
		}
		gs := buildTrafficPortGroups(flows)
		return gs[0]
	}

	// 1) 仅回环绑定：两张网卡都标「仅本机」，提示先调整应用监听地址。
	gLoop := mkGroup(fw.TCP, 10808, "127.0.0.1", "::1")
	if !trafficGroupLoopbackOnly(gLoop) {
		t.Fatal("回环判定失败")
	}
	for _, ad := range []fw.Adapter{wifi, vm} {
		nv := evalTrafficNIC(gLoop, ad, ads, p, "", nil)
		if nv.Title != "仅本机" {
			t.Fatalf("仅回环组在 %s 标题=%q，期望 仅本机", ad.Name, nv.Title)
		}
		for _, fv := range nv.Fams {
			if fv.Status != "仅本机" || !strings.Contains(fv.Reason, "回环") || !strings.Contains(fv.Reason, "监听地址") {
				t.Errorf("仅回环说明不完整: %s %s %q", ad.Name, fv.Family, fv.Reason)
			}
		}
	}

	// 2) 指定地址绑定：只在绑定所属网卡 Bound，另一网卡给出未绑定原因。
	gSpec := mkGroup(fw.TCP, 20128, "192.168.2.1", "127.0.0.1")
	nvVM := evalTrafficNIC(gSpec, vm, ads, p, "", nil)
	if !nvVM.Fams[0].Bound || nvVM.Title != "默认阻止" {
		t.Fatalf("VMnet8 指定地址应已绑定且默认阻止: %+v", nvVM)
	}
	nvWifi := evalTrafficNIC(gSpec, wifi, ads, p, "", nil)
	if nvWifi.Title != "未绑定" || nvWifi.Fams[0].Bound || !strings.Contains(nvWifi.Fams[0].Reason, "未绑定到此网卡") {
		t.Fatalf("Wi-Fi 未绑定原因缺失: %+v", nvWifi)
	}

	// 规则放行不改变程序绑定：加入宽泛允许规则后 VMnet8 变为允许，但绑定地址与 Wi-Fi 未绑定状态不变。
	allowR := qaTrafficRule("guid-allow-20128", "qa-wide-allow", fw.TCP, "20128", fw.Any, fw.Allow, true)
	p.Rules = append(p.Rules, allowR)
	p.ActiveRules = append(p.ActiveRules, allowR)
	p.Version = "pol-v2"
	beforeAddrs := gSpec.AllAddrsText
	nvVM2 := evalTrafficNIC(gSpec, vm, ads, p, "", nil)
	nvWifi2 := evalTrafficNIC(gSpec, wifi, ads, p, "", nil)
	if nvVM2.Title != "允许" {
		t.Fatalf("宽泛允许规则下 VMnet8 策略判定应为允许: %s (%s)", nvVM2.Title, nvVM2.Sub)
	}
	if nvWifi2.Title != "未绑定" || gSpec.AllAddrsText != beforeAddrs {
		t.Fatalf("规则放行改变了应用绑定范围: %q -> %q, wifi=%s", beforeAddrs, gSpec.AllAddrsText, nvWifi2.Title)
	}
	// 规则放行也不能把「仅本机」变成对外可达绑定。
	if evalTrafficNIC(gLoop, wifi, ads, p, "", nil).Title != "仅本机" {
		t.Fatal("放行规则后仅回环绑定被误标为外部开放")
	}

	// 3) IPv4 / IPv6 独立计算：仅 :: 通配绑定时 IPv4 双栈未知、IPv6 按自身策略允许。
	gV6Any := mkGroup(fw.TCP, 9001, "::")
	allow9001 := qaTrafficRule("guid-allow-9001", "qa-allow-9001", fw.TCP, "9001", fw.Any, fw.Allow, true)
	p.Rules = append(p.Rules, allow9001)
	p.ActiveRules = append(p.ActiveRules, allow9001)
	nvV6 := evalTrafficNIC(gV6Any, vm, ads, p, "", nil)
	fV4, fV6 := qaTrafficFamVerdict(nvV6, fw.IPv4), qaTrafficFamVerdict(nvV6, fw.IPv6)
	if fV4.Status != "未知" || !strings.Contains(fV4.Reason, "双栈能力未知") {
		t.Fatalf("仅 :: 通配时 IPv4 应单列未知并解释双栈未知: %+v", fV4)
	}
	if fV6.Status != "允许" || !fV6.Bound || nvV6.Title != "按条件区分" {
		t.Fatalf("IPv6 通配应按自身策略独立允许且两族分开显示: %+v", nvV6)
	}

	// 4) IPv4 通配在无 IPv6 地址接口的地址族判断；断开网卡显示接口未连接。
	gV4Any := mkGroup(fw.TCP, 9000, "0.0.0.0")
	downAD := wifi
	downAD.Up = false
	nvDown := evalTrafficNIC(gV4Any, downAD, ads, p, "", nil)
	if nvDown.Title != "接口未连接" {
		t.Fatalf("断开网卡通配绑定应标接口未连接: %+v", nvDown)
	}
	noV6AD := wifi
	noV6AD.Addresses = []string{"10.0.0.5"}
	bound, fams := trafficGroupBoundOnAdapter(gV4Any, noV6AD)
	if !bound || len(fams) != 1 || fams[0] != fw.IPv4 {
		t.Fatalf("IPv4 通配在接口上的绑定族不符: %v %v", bound, fams)
	}

	// 5) 选择单张网卡时只切策略列、保留未绑定端口行；作用域筛选「仅本机」只留回环组。
	a := qaTrafficApp()
	a.fw.traffic.ports = []trafficPortGroup{gLoop, gSpec, gV4Any, gV6Any}
	a.fw.traffic.portsAt = time.Now()
	v := a.fwView()
	v.Filters["nicGUID"] = qaTrafficVMGUID
	shownNICs, _ := trafficVisibleNICs(a.fwTrafficAdapters(), v.Filters["nicGUID"], 1000)
	if len(shownNICs) != 1 || shownNICs[0].GUID != qaTrafficVMGUID {
		t.Fatalf("单网卡选择未只显示选中网卡: %+v", shownNICs)
	}
	qaTrafficTester(t, 1300, 1000, func(c *ui.Context) { a.fwPortsPage(c, 1260, 940) })
	if v.Shown != 4 {
		t.Fatalf("选择网卡不应删除未绑定端口行: shown=%d want=4", v.Shown)
	}
	v.Filters["scope"] = "仅本机访问"
	qaTrafficTester(t, 1300, 1000, func(c *ui.Context) { a.fwPortsPage(c, 1260, 940) })
	if v.Shown != 1 {
		t.Fatalf("scope=仅本机 筛选应只剩回环组: shown=%d", v.Shown)
	}
}

func TestFWAcceptTrafficAC09StaleProcessAndBlockedConfig(t *testing.T) {
	a := qaTrafficApp()
	t0 := time.Date(2026, 12, 24, 8, 0, 0, 0, time.Local)
	// 读取路径受限（Problem 非空且 Path 为空）：点「配置」必须直接拦截。
	gBad := trafficPortGroup{
		Key: "g-bad", Protocol: fw.TCP, LocalPort: 20128, HasV4: true,
		Process:  fw.Process{PID: 4321, Name: "node.exe", Started: t0, Problem: "权限不足：无法读取完整路径"},
		Bindings: []trafficPortBinding{{IP: "192.168.2.1", Family: fw.IPv4, Flow: fw.Flow{LocalAddr: "192.168.2.1"}}},
	}
	a.requestPortQuick(gBad, "")
	top := a.fwTop()
	if top == nil || top.Title != "进程身份未核实，已阻止程序级配置" {
		t.Fatalf("路径受限行点配置未弹阻断说明: %+v", top)
	}
	if a.fw.traffic.quickCheckSeq != 0 || a.fw.rules.editor != nil || a.fw.change.active != nil {
		t.Fatal("路径受限行触发了进程复核或打开了编辑器")
	}
	tt := qaTrafficTester(t, 1000, 600, func(c *ui.Context) { top.Body(c) })
	if !tt.HasText("权限不足：无法读取完整路径") || !tt.HasText("所有程序") {
		t.Fatal("阻断弹窗未标明具体原因或未声明不降级为所有程序")
	}
	a.fwCloseAll()

	// 草稿级防御：未核实身份的进程 quickCanPreview 必须为 false，buildQuickAfterRule 也绝不把 Program 设为 Any。
	guid := trafficNormGUID(a.fw.policy.Adapters[0].GUID)
	d := &trafficQuickDraft{
		title: "qa", appLabel: "node", proto: fw.TCP, localPort: 20128, portText: "20128",
		origin: []fw.Flow{gBad.Bindings[0].Flow}, fams: []string{fw.IPv4},
		adapters: a.fwTrafficAdapters(),
		rows:     map[string]*trafficQuickRow{guid: {mode: "允许", selected: true}},
	}
	d.origin[0].Process = gBad.Process
	d.origin[0].LocalAddr = "192.168.2.1"
	d.origin[0].Protocol = fw.TCP
	d.origin[0].LocalPort = 20128
	if d.quickPreviewBlocker(a) == "" || d.quickCanPreview(a) {
		t.Fatal("进程身份不完整时快捷预览未被阻断")
	}
	// 计划级防御：空 Program（等价通配风险）与仅文件名 Program 在 BuildChangePlan 中被阻断，不产出可执行步骤。
	for _, badProg := range []string{"", "node.exe"} {
		br := qaTrafficRule("r-bad-prog-"+badProg, "qa-bad-prog", fw.TCP, "20128", fw.Any, fw.Allow, true)
		br.Program = badProg
		req := fw.Request{
			Title: "qa-bad-prog", Kind: fw.Create, PolicyVersion: a.fw.policy.Version, TagVersion: "tags-v1",
			Steps: []fw.Step{{ID: "s1", Kind: fw.Create, After: &br}},
		}
		plan := fw.BuildChangePlan(context.Background(), req, a.fw.policy, a.fw.tags, nil, nil, nil, false, "qa-seed")
		if len(plan.Steps) != 0 || (len(plan.Blockers) == 0 && plan.ConflictCount == 0) {
			t.Errorf("Program=%q 的规则未被计划阻断: steps=%d blockers=%v conflicts=%d", badProg, len(plan.Steps), plan.Blockers, plan.ConflictCount)
		}
	}

	// 进程已核实但 IPv6 监听采集缺失：暂停依赖缺失范围的写入并说明原因。
	procOK := qaTrafficProc(4321, "node.exe", qaTrafficProgPath, "9router", t0)
	gDual := buildTrafficPortGroups([]fw.Flow{
		{Process: procOK, Protocol: fw.TCP, LocalAddr: "192.168.2.1", LocalPort: 20128, Family: fw.IPv4},
		{Process: procOK, Protocol: fw.TCP, LocalAddr: "2001:db8:2::1", LocalPort: 20128, Family: fw.IPv6},
	})[0]
	a.fw.traffic.portsMissing = []string{"TCP IPv6"}
	a.requestPortQuick(gDual, "")
	top2 := a.fwTop()
	if top2 == nil || top2.Title != "数据不完整，暂停依赖写入" || a.fw.traffic.quickCheckSeq != 0 {
		t.Fatalf("IPv6 采集缺失时未暂停快捷配置: %+v quickSeq=%d", top2, a.fw.traffic.quickCheckSeq)
	}
}

func TestFWAcceptTrafficAC10RelatedRulesAndPartialIPv6(t *testing.T) {
	a := qaTrafficApp()
	t0 := time.Date(2026, 12, 24, 8, 0, 0, 0, time.Local)
	proc := qaTrafficProc(1011, "node.exe", qaTrafficProgPath, "9router", t0)
	flow80 := fw.Flow{Process: proc, Protocol: fw.TCP, LocalAddr: "192.168.2.1", LocalPort: 80, Family: fw.IPv4}
	flow8080 := fw.Flow{Process: proc, Protocol: fw.TCP, LocalAddr: "192.168.2.1", LocalPort: 8080, Family: fw.IPv4}
	g80 := buildTrafficPortGroups([]fw.Flow{flow80})[0]
	g8080 := buildTrafficPortGroups([]fw.Flow{flow8080})[0]

	rExact := qaTrafficRule("r-exact80", "qa-exact-80", fw.TCP, "80", fw.Any, fw.Allow, true)
	rRange := qaTrafficRule("r-range80", "qa-range-80-90", fw.TCP, "80-90", fw.Any, fw.Allow, true)
	rAny := qaTrafficRule("r-anyport", "qa-any-port", fw.TCP, fw.Any, fw.Any, fw.Allow, true)
	rDis := qaTrafficRule("r-dis80", "qa-disabled-80", fw.TCP, "80", fw.Any, fw.Block, false)
	r8080 := qaTrafficRule("r-only8080", "qa-only-8080", fw.TCP, "8080", fw.Any, fw.Block, true)
	a.fw.policy.Rules = []fw.Rule{rExact, rRange, rAny, rDis, r8080}
	a.fw.policy.ActiveRules = []fw.Rule{rExact, rRange, rAny, r8080}
	a.fw.traffic.ports = []trafficPortGroup{g80, g8080}
	a.fw.traffic.portsAt = time.Now()
	v := a.fwView()

	// 1) 端口页搜索 80 排除 8080 单端口行。
	v.Query = "80"
	tt := qaTrafficTester(t, 1300, 800, func(c *ui.Context) { a.fwPortsPage(c, 1260, 740) })
	if v.Shown != 1 || tt.HasText("8080") {
		t.Fatalf("端口页搜索 80 不应命中 8080 单端口行: shown=%d has8080=%v", v.Shown, tt.HasText("8080"))
	}
	if !fwMatches("80", []string{"80-90"}) || fwMatches("80", []string{"8080"}) {
		t.Fatal("fwMatches 端口区间匹配行为异常")
	}
	v.Query = ""

	// 2) 关联规则：精确、区间、任意端口、停用分类有据可查，排除 8080 单端口规则。
	flows := portRuleFlows(g80, "")
	if len(flows) == 0 || flows[0].LocalPort != 80 || flows[0].Direction != fw.Inbound {
		t.Fatalf("portRuleFlows 构造的入站查询条件错误: %+v", flows)
	}
	related, meta := a.fwRelatedRuleSet(a.fw.policy, &fwOrigin{Summary: "TCP 80", Flows: flows})
	byGUID := map[string]fw.Rule{}
	cats := map[string]string{}
	for _, r := range related {
		byGUID[r.ID.Name] = r
		cats[r.ID.Name] = meta[r.Key()][0]
	}
	if byGUID["r-exact80"].ID.Name == "" || byGUID["r-range80"].ID.Name == "" || byGUID["r-anyport"].ID.Name == "" {
		t.Fatalf("关联规则缺少精确/区间/任意端口项: %v", byGUID)
	}
	if _, ok := byGUID["r-only8080"]; ok {
		t.Fatal("8080 单端口规则出现在 80 端口的关联规则中")
	}
	for _, guid := range []string{"r-exact80", "r-range80", "r-anyport"} {
		if cats[guid] != fw.RelApplicable {
			t.Errorf("启用且活动规则 %s 分类应为适用，实际 %q", guid, cats[guid])
		}
	}
	if rDisCat := cats["r-dis80"]; rDisCat != fw.RelInactive {
		t.Fatalf("停用规则分类应为 %q，实际 %q", fw.RelInactive, rDisCat)
	}
	// 规则页数字搜索同样不能把 80 与 8080 混淆。
	vSearch := fwNewView()
	vSearch.Query = "80"
	if !a.fwRuleMatches(rExact, nil, vSearch) || !a.fwRuleMatches(rRange, nil, vSearch) || a.fwRuleMatches(r8080, nil, vSearch) {
		t.Fatal("fwRuleMatches 对 80/区间/8080 的数值匹配结果不符")
	}

	// 3) IPv6 采集失败：IPv6 单列「采集缺失」，IPv4 独立正常判定，快捷配置暂停。
	gDual := buildTrafficPortGroups([]fw.Flow{
		{Process: proc, Protocol: fw.TCP, LocalAddr: "192.168.2.1", LocalPort: 80, Family: fw.IPv4},
		{Process: proc, Protocol: fw.TCP, LocalAddr: "2001:db8:2::1", LocalPort: 80, Family: fw.IPv6},
	})[0]
	missing := []string{"TCP IPv6"}
	nv := evalTrafficNIC(gDual, a.fw.policy.Adapters[1], a.fw.policy.Adapters, a.fw.policy, "", missing)
	fV4, fV6 := qaTrafficFamVerdict(nv, fw.IPv4), qaTrafficFamVerdict(nv, fw.IPv6)
	if fV6.Status != "采集缺失" || !strings.Contains(fV6.Reason, "读取失败") || fV6.PolicyOK {
		t.Fatalf("IPv6 缺失部分未单列标为采集缺失: %+v", fV6)
	}
	if fV4.Status != "允许" && fV4.Status != "默认阻止" {
		// 当前策略存在宽规则（range/any 允许 80），IPv4 允许；只要不标采集缺失即正确。
		if fV4.Status == "采集缺失" {
			t.Fatalf("IPv6 采集缺失错误扩散到了 IPv4: %+v", fV4)
		}
	}
	if fV4.Status == "采集缺失" {
		t.Fatalf("IPv4 不应标采集缺失: %+v", fV4)
	}
	if !trafficGroupInMissing(gDual, missing) || trafficGroupInMissing(buildTrafficPortGroups([]fw.Flow{{Process: proc, Protocol: fw.TCP, LocalAddr: "192.168.2.1", LocalPort: 443, Family: fw.IPv4}})[0], missing) {
		t.Fatal("trafficGroupInMissing 对受影响组的判定错误")
	}
	a.fw.traffic.portsMissing = missing
	a.requestPortQuick(gDual, "")
	if top := a.fwTop(); top == nil || top.Title != "数据不完整，暂停依赖写入" {
		t.Fatalf("IPv6 缺失时未阻断端口配置: %+v", top)
	}
}
