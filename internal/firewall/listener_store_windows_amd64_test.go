//go:build windows && amd64

package firewall

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestFWAcceptNativeListenerRelease(t *testing.T) {
	if listenerFree.Name != "FWFreeFirewallRulesByHandle" {
		t.Fatalf("规则列表必须按枚举句柄释放，当前绑定 %s", listenerFree.Name)
	}

	// 模拟系统缺少配套的释放入口，在打开策略存储前就应返回错误。
	saved := listenerFree
	t.Cleanup(func() { listenerFree = saved })
	listenerFree = listenerDLL.NewProc("NetShiftMissingFWFreeFirewallRulesByHandle")
	rules, err := nativeListenerRules(context.Background())
	var lookup *windows.DLLError
	if rules != nil || !errors.As(err, &lookup) || lookup.ObjName != listenerFree.Name {
		t.Fatalf("缺少释放入口时应停止原生读取：规则数=%d，错误=%v", len(rules), err)
	}
}

func TestFWAcceptNativeListenerFields(t *testing.T) {
	// MS-FASP 的 TCP/UDP 联合体和地址列表按 Windows x64 自然对齐。
	var raw listenerNativeRule
	if unsafe.Sizeof(listenerPorts{}) != 24 || unsafe.Sizeof(listenerAddresses{}) != 72 ||
		unsafe.Offsetof(raw.LocalPorts) != 56 || unsafe.Offsetof(raw.Local) != 104 || unsafe.Offsetof(raw.Action) != 288 {
		t.Fatal("Windows x64 规则布局不匹配")
	}
	ports := []PortRange{{First: 80, Last: 80}, {First: 443, Last: 445}}
	nets := []listenerSubnet4{{IP: 0xc0000200, Mask: 0xffffff00}}
	single := []listenerSubnet6{{IP: netip.MustParseAddr("2001:db8::7").As16(), Bits: 128}}
	ids := []windows.GUID{rulesMustGUID(qaPolicyWifiGUID)}
	raw = listenerNativeRule{
		Direction: 1, Action: 3, Flags: 1, Profiles: 2, Protocol: 6, Status: 0x10000, Origin: 1,
		LocalPorts: listenerPorts{Ranges: listenerArray[PortRange]{2, &ports[0]}},
		Local:      listenerAddresses{Subnets6: listenerArray[listenerSubnet6]{1, &single[0]}},
		Remote:     listenerAddresses{Subnets4: listenerArray[listenerSubnet4]{1, &nets[0]}},
		Interfaces: listenerArray[windows.GUID]{1, &ids[0]},
	}
	r, err := raw.listenerRule("test")
	if err != nil || r.LocalPort != "80,443-445" || r.RemoteAddr != "192.0.2.0/24" || r.LocalAddr != "2001:db8::7" ||
		!listHasFold(r.Interfaces, qaPolicyWifiGUID, true) || r.Protocol != TCP || !r.Enabled || r.Action != Allow || r.Writable || r.Persistent {
		t.Fatalf("端口、地址、接口或只读标记错误：%+v %v", r, err)
	}
	raw.Local = listenerAddresses{}
	raw.Remote = listenerAddresses{Keywords4: 1, Keywords6: 1}
	raw.LocalPorts = listenerPorts{Keywords: 2}
	raw.Flags = 0x101
	raw.TrustTuple = 4
	r, err = raw.listenerRule("special")
	if err != nil || r.RemoteAddr != "LocalSubnet" || r.LocalPort != "RPCEPMap" || r.Extra["EdgeTraversalPolicy"] != "2" || r.Extra["UnsupportedConditions"] == "" {
		t.Fatalf("原生限制条件丢失：%+v %v", r, err)
	}
	for label, alter := range map[string]func(*listenerNativeRule){
		"无端口数组": func(r *listenerNativeRule) { r.LocalPorts.Ranges.Count = 1 },
		"未知端口":  func(r *listenerNativeRule) { r.LocalPorts.Keywords = 0x8000 },
		"无效掩码": func(r *listenerNativeRule) {
			r.Remote.Subnets4 = listenerArray[listenerSubnet4]{1, &listenerSubnet4{Mask: 0xff00ff00}}
		},
		"无效前缀": func(r *listenerNativeRule) {
			r.Local.Subnets6 = listenerArray[listenerSubnet6]{1, &listenerSubnet6{Bits: 129}}
		},
		"动态地址":  func(r *listenerNativeRule) { r.DynamicIDs.Count = 1 },
		"未知动作":  func(r *listenerNativeRule) { r.Action = 0 },
		"未完成规则": func(r *listenerNativeRule) { r.Status = 0 },
	} {
		candidate := raw
		alter(&candidate)
		if _, err := candidate.listenerRule("invalid"); err == nil {
			t.Errorf("%s 应回到完整策略", label)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := nativeListenerRules(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("已取消的查询不应访问策略存储")
	}
}

func TestFWAcceptNativePortPolicyIsolation(t *testing.T) {
	r := qaPolicyRule("限定来源", "test", Inbound, Allow, TCP, "8080", "192.0.2.0/24", nil)
	r.Writable = false
	p := Policy{Device: qaPolicyDev, Profiles: []Profile{qaPolicyProfile(), {Name: Public}, {Name: Domain}},
		Adapters: qaPolicyAdapters(), Missing: []string{catalogPending}, listenerRules: []Rule{r}}
	f := qaPolicyFlow(Inbound, TCP, "192.168.1.50", "", 8080, 0, qaPolicyWifiGUID, Private, "demo.exe", "")
	index := NewListenerIndex(p)
	if !p.HasListenerPolicy() || index == nil || index.Analyze(f).Summary != VerdictOnlyIP {
		t.Fatal("完整生效规则应直接完成仅限来源的端口判定")
	}
	if p.Version != "" || p.ActiveRules != nil || !Analyze(p, f).Unknown {
		t.Fatal("端口读数被误用于全量策略")
	}
	dup, err := Clone(p)
	if err != nil || dup.HasListenerPolicy() {
		t.Fatal("端口专用临时读数写入了可持久化数据")
	}
	f.Direction = Outbound
	if !index.Analyze(f).Unknown {
		t.Fatal("入站索引被用于出站流量")
	}
	p.Profiles[0].MergeLocal = false
	if p.HasListenerPolicy() {
		t.Fatal("受管配置不应使用快速判定")
	}
}
