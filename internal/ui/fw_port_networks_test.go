//go:build windows

package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

func portNetworkFixture() (fw.Policy, trafficPortGroup) {
	p := qaTrafficBasePolicy()
	p.Adapters[1].Profiles = []string{fw.Domain, fw.Private, fw.Public}
	p.Profiles = nil
	for _, name := range p.Adapters[1].Profiles {
		p.Profiles = append(p.Profiles, fw.Profile{Name: name, Active: true, Enabled: true,
			MergeLocal: true, DefaultInbound: fw.Block, DefaultOutbound: fw.Allow, Interfaces: []string{qaTrafficVMGUID}})
	}
	g, _ := qaViewPortGroup(qaTrafficProgPath, "node.exe", 701, "0.0.0.0", 20128, fw.TCP)
	return p, g
}

func TestFWAcceptPortNetworkConsensus(t *testing.T) {
	for _, tc := range []struct{ name, base, public, action, want string }{
		{"默认拦截", "", "", "", portDefaultDeny},
		{"全局允许", fw.Any, fw.Any, fw.Allow, portRuleAllow},
		{"全局禁止", fw.Any, fw.Any, fw.Block, portRuleDeny},
		{"仅公用网络允许", "", fw.Any, fw.Allow, portUnconfirmed},
		{"等价来源", "192.0.2.0/24", "192.0.2.0/25,192.0.2.128/25", fw.Allow, portSpecificIP},
		{"截断后不同", "192.0.2.1,192.0.2.3,192.0.2.5", "192.0.2.1,192.0.2.3,192.0.2.7", fw.Allow, portUnconfirmed},
		{"动态来源", "LocalSubnet", "LocalSubnet", fw.Allow, portUnconfirmed},
		{"地址族不符", "2001:db8::1", "2001:db8::1", fw.Allow, portUnconfirmed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, g := portNetworkFixture()
			ad := p.Adapters[1]
			for _, name := range ad.Profiles {
				source := tc.base
				if name == fw.Public {
					source = tc.public
				}
				if source != "" {
					r := qaTrafficRule(name, name, fw.TCP, "20128", source, tc.action, true)
					r.Profiles = []string{name}
					p.ActiveRules = append(p.ActiveRules, r)
				}
			}
			v := evalTrafficNIC(g, ad, p.Adapters, p, "", nil)
			label, _ := trafficNICLabel(g, v)
			if label != tc.want || v.Fams[0].ReadFailed {
				t.Fatalf("判定 %s，期望 %s：%s", label, tc.want, trafficNICTooltip(g, v, ad))
			}
			if tc.want == portUnconfirmed && !strings.Contains(trafficNICTooltip(g, v, ad), "网络") {
				t.Fatal("未解释各网络的差异")
			}
		})
	}
}

func TestFWAcceptPortNetworkEvidence(t *testing.T) {
	p, g := portNetworkFixture()
	ad := p.Adapters[1]
	for j := range p.Profiles {
		p.Profiles[j].DefaultInbound = fw.Allow
	}
	verify := func(want string) {
		t.Helper()
		v := evalTrafficNIC(g, ad, p.Adapters, p, "", nil)
		if got, _ := trafficNICLabel(g, v); got != want {
			t.Fatalf("汇总 %s，期望 %s：%s", got, want, trafficNICTooltip(g, v, ad))
		}
	}
	verify(portDefaultAllow)
	r := qaTrafficRule("allow", "显式允许", fw.TCP, "20128", fw.Any, fw.Allow, true)
	r.Profiles = []string{fw.Public}
	p.ActiveRules = []fw.Rule{r}
	verify(portUnconfirmed)
	p.ActiveRules[0].Missing = []string{"Service"}
	verify(portUnknown)
	p.ActiveRules[0].LocalPort = "8080"
	verify(portDefaultAllow)
	for j := range p.Profiles {
		p.Profiles[j].BlockAll = true
	}
	verify(portAllBlocked)
	p.ActiveRules[0] = qaTrafficRule("block", "显式拦截", fw.TCP, "20128", fw.Any, fw.Block, true)
	verify(portRuleDeny)
}

func TestFWAcceptPortNetworkFailures(t *testing.T) {
	a := portDisplayFixture(t)
	p, g := portNetworkFixture()
	p.Adapters[1].Profiles = nil
	p.Adapters[1].Problem = "网络类型读取失败"
	p.Missing = []string{"网络类型读取失败：" + qaTrafficVMGUID}
	a.fw.policy = p
	if a.fw.portPolicyProblem() != "" {
		t.Fatal("单卡问题成为全局错误")
	}
	for j, want := range []string{portDefaultDeny, portUnknown} {
		v := a.trafficNICCached(g, p.Adapters[j], p.Adapters, nil)
		if got, _ := trafficNICLabel(g, v); got != want {
			t.Fatalf("网卡 %d：%s，期望 %s", j, got, want)
		}
	}
	if len(a.fw.policy.Missing) != 1 {
		t.Fatal("只读展示清除了系统策略的缺失记录")
	}
	a.fw.policy.Missing = []string{"网络类型读取失败：其他网卡"}
	if a.fw.portPolicyProblem() == "" {
		t.Fatal("未定位的错误被忽略")
	}
	p, g = portNetworkFixture()
	p.Profiles[0].Missing = []string{"DefaultInboundAction"}
	v := evalTrafficNIC(g, p.Adapters[1], p.Adapters, p, "", nil)
	if !v.Fams[0].ReadFailed || !strings.Contains(v.Fams[0].Reason, "域网络") {
		t.Fatal("网络配置缺失被当作策略分歧")
	}
	p, g = portNetworkFixture()
	p.Adapters[1].Profiles = nil
	v = evalTrafficNIC(g, p.Adapters[1], p.Adapters, p, "", nil)
	if got, _ := trafficNICLabel(g, v); got != portUnconfirmed || v.Fams[0].ReadFailed {
		t.Fatal("未经核对的网卡借用了其他接口的活动网络")
	}
	p.Adapters[1].Problem = "接口被当前防火墙配置文件排除"
	excluded := p.Adapters[1]
	v = evalTrafficNIC(g, excluded, p.Adapters, p, "", nil)
	if got, _ := trafficNICLabel(g, v); got != portUnconfirmed || v.Fams[0].ReadFailed ||
		!strings.Contains(trafficNICTooltip(g, v, excluded), "排除") || portAdapterProblem(excluded, p) == "" {
		t.Fatal("接口排除被误报为读取失败，或放宽了配置门槛")
	}
	g.HasV4, g.HasV6Any = false, true
	family := trafficFamilyVerdict{Family: fw.IPv4, Status: fw.VerdictUnknown, Bound: true}
	if got, _ := trafficFamilyLabel(g, family, ""); got != "IPv4 访问权限不明" {
		t.Fatal(got)
	}
}

func TestFWAcceptPortNetworkDetails(t *testing.T) {
	for _, size := range [][2]int{{680, 540}, {1020, 620}, {1560, 900}} {
		t.Run(fmt.Sprint(size[0]), func(t *testing.T) {
			a := portDisplayFixture(t)
			p, g := portNetworkFixture()
			r := qaTrafficRule("public", "公用示例", fw.TCP, "20128", fw.Any, fw.Allow, true)
			r.Profiles = []string{fw.Public}
			p.ActiveRules = []fw.Rule{r}
			p.Adapters = p.Adapters[1:]
			a.fw.policy = p
			a.fw.traffic.adapters = p.Adapters
			a.fw.traffic.ports = []trafficPortGroup{g}
			tt := ui.NewTester(a.MainView, size[0], size[1])
			tt.Frame()
			if err := tt.Click("node.exe VMnet8 " + portUnconfirmed); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			for _, label := range []string{"域网络", "专用网络", "公用网络", portRuleAllow, portDefaultDeny, "不同网络的入站判定有差异", "判定依据"} {
				if !tt.HasText(label) {
					t.Fatalf("详情缺少 %s：%v", label, tt.Texts())
				}
			}
			captureFWDialog(t, tt, fmt.Sprintf("networks-%d", size[0]))
			a.fw.policy.ActiveRules = []fw.Rule{}
			a.fw.policy.Version = "updated"
			tt.Frame()
			if !tt.HasText("入站策略判定一致") || tt.HasText("不同网络的入站判定有差异") || tt.HasText(portRuleAllow) {
				t.Fatalf("已打开的详情沿用了上一轮策略：%v", tt.Texts())
			}
			if err := tt.Click("查看判定依据"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !tt.HasText("策略对照") || !tt.HasText("公用网络") {
				t.Fatal("一致时没有保留详细对照")
			}
			captureFWDialog(t, tt, fmt.Sprintf("network-match-%d", size[0]))
		})
	}
}
