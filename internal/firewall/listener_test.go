package firewall

import (
	"reflect"
	"testing"
)

func TestFWAcceptListenerUsesProcessIdentity(t *testing.T) {
	f := qaPolicyFlow(Inbound, TCP, "192.168.1.50", "", 8080, 0, qaPolicyWifiGUID, Private, `C:\Apps\demo.exe`, "")
	f.Process.PID = 6000
	r := qaPolicyRule("商店应用", "store", Inbound, Allow, TCP, Any, Any, nil)
	r.Extra["Package"] = "S-1-15-2-123"
	r.Extra["UnsupportedConditions"] = "需保留的原生附加条件：Package"
	p := qaPolicyPolicy(r)
	if got := AnalyzeListener(p, f); got.Summary != VerdictMixed {
		t.Fatalf("包身份未读到时应保留未知项：%+v", got)
	}
	f.Process.unpackaged = true
	if got := AnalyzeListener(p, f); got.Summary != VerdictDefBlock || len(got.Related) != 0 {
		t.Fatalf("无包进程错误匹配包 SID 规则：%+v", got)
	}
	if got := Analyze(p, f); got.Summary != VerdictMixed {
		t.Fatal("端口页分析改变了普通匹配逻辑")
	}
	r.Extra = map[string]string{"EdgeTraversalPolicy": "1", "UnsupportedConditions": "需保留的原生附加条件：EdgeTraversalPolicy"}
	p = qaPolicyPolicy(r)
	if got := AnalyzeListener(p, f); got.Summary != VerdictAllow || got.Unknown {
		t.Fatalf("直连错误受到边缘遍历条件限制：%+v", got)
	}
	if got := Analyze(p, f); got.Summary != VerdictMixed {
		t.Fatal("端口页分析改动了原始条件")
	}
	r.Extra["UnsupportedConditions"] += "；需保留的原生附加条件：SecurityLocalUsers"
	if got := AnalyzeListener(qaPolicyPolicy(r), f); got.Summary != VerdictMixed {
		t.Fatal("额外用户条件被忽略")
	}
	r.Extra = nil
	r.Program = "System"
	if AnalyzeListener(qaPolicyPolicy(r), f).Summary != VerdictDefBlock {
		t.Fatal("System 规则错误应用于用户程序")
	}
	f.Process = Process{PID: 4, Name: "System"}
	if AnalyzeListener(qaPolicyPolicy(r), f).Summary != VerdictAllow {
		t.Fatal("未识别内核所属监听")
	}
	r.Program = `C:\Apps\demo.exe`
	if AnalyzeListener(qaPolicyPolicy(r), f).Summary != VerdictDefBlock {
		t.Fatal("内核监听命中了普通程序规则")
	}
}

func TestFWAcceptListenerUnverifiedConditions(t *testing.T) {
	f := qaPolicyFlow(Inbound, TCP, "192.168.1.50", "", 8080, 0, qaPolicyWifiGUID, Private, "C:/Apps/port.exe", "")
	allow := qaPolicyRule("未读全", "partial", Inbound, Allow, TCP, "8080", Any, []string{qaPolicyWifiGUID})
	for name, change := range map[string]func(*Rule){
		"应用筛选器": func(r *Rule) { r.Program, r.Missing = "", []string{"Filter:application"} },
		"地址筛选器": func(r *Rule) { r.RemoteAddr = "" },
		"方向":    func(r *Rule) { r.Direction, r.Missing = "", []string{"Direction"} },
		"配置文件":  func(r *Rule) { r.Profiles, r.Missing = nil, []string{"Profiles"} },
	} {
		t.Run(name, func(t *testing.T) {
			p := qaPolicyPolicy(allow)
			change(&p.ActiveRules[0])
			idx := NewListenerIndex(p)
			if v := idx.Analyze(f); v.Summary != VerdictUnknown || !v.Unknown {
				t.Fatalf("缺失条件被当成通配：%+v", v)
			}
			other := f
			other.LocalPort = 8081
			if v := idx.Analyze(other); v.Summary != VerdictDefBlock || v.Unknown {
				t.Fatalf("无关端口受到影响：%+v", v)
			}
			if !reflect.DeepEqual(p.Rules[0], allow) {
				t.Fatal("只读分析改写了原始规则")
			}
		})
	}
}

func TestFWAcceptListenerExceptions(t *testing.T) {
	f := qaPolicyFlow(Inbound, TCP, "192.168.1.50", "", 8080, 0, qaPolicyWifiGUID, Private, `C:\Apps\demo.exe`, "")
	r := qaPolicyRule("限定来源", "allow", Inbound, Allow, TCP, "8080", "192.0.2.0/24", nil)
	deny := qaPolicyRule("阻止", "deny", Inbound, Block, TCP, "8080", Any, nil)
	if AnalyzeListener(qaPolicyPolicy(r), f).Summary != VerdictOnlyIP {
		t.Fatal("应显示按 IP 限制")
	}
	if AnalyzeListener(qaPolicyPolicy(r, deny), f).Summary != VerdictBlock {
		t.Fatal("显式阻止应当优先")
	}
	deny.RemoteAddr = "192.0.2.9"
	if AnalyzeListener(qaPolicyPolicy(deny), f).Summary != VerdictDefBlock {
		t.Fatal("阻止例外无法改变默认阻止结果")
	}
	r.RemoteAddr = Any
	if AnalyzeListener(qaPolicyPolicy(r, deny), f).Summary != VerdictMixed {
		t.Fatal("没有来源地址时不应把可能被阻止的请求判成明确允许")
	}
	r.Service = "SpecificSvc"
	if AnalyzeListener(qaPolicyPolicy(r), f).Summary != VerdictMixed {
		t.Fatal("缺少服务信息时不能放行")
	}
}

func TestFWAcceptListenerIndexMatchesFullAnalysis(t *testing.T) {
	allow := qaPolicyRule("区间", "range", Inbound, Allow, TCPUDP, "80,2000-2099", Any, nil)
	allow.Program = "C:/Apps/demo.exe"
	block := qaPolicyRule("活动覆盖", "override", Inbound, Block, TCP, "80", Any, nil)
	other := qaPolicyRule("同名其他来源", "override", Both, Block, UDP, "2000", "192.0.2.0/24", nil)
	other.ID.Source = OriginGPO
	inactive := qaPolicyRule("停用", "inactive", Inbound, Block, Any, Any, Any, nil)
	inactive.Enabled = false
	system := qaPolicyRule("内核", "system", Inbound, Allow, TCP, "RPC", Any, nil)
	system.Program = "System"
	p := qaPolicyPolicy(allow, block, other, inactive, system)
	p.ActiveRules[1].LocalPort = "2099"
	p.ActiveRules = append(p.ActiveRules, qaPolicyRule("仅活动", "active", Inbound, Block, TCP, "2000", Any, nil))
	flow := qaPolicyFlow(Inbound, TCP, "192.168.1.50", "", 80, 0, qaPolicyWifiGUID, Private, "c:/apps/DEMO.exe", "")
	check := func(p Policy) {
		t.Helper()
		idx := NewListenerIndex(p)
		if idx == nil {
			t.Fatal("完整策略没有建立正式索引")
		}
		for _, port := range []uint16{80, 1999, 2000, 2099, 2100} {
			for _, proto := range []string{TCP, UDP, "6", ICMPv4} {
				f := flow
				f.Protocol, f.LocalPort = proto, port
				for _, proc := range []Process{flow.Process, {}, {PID: 4, Path: "kernel"}, {PID: 9, Path: "other.exe"}} {
					f.Process = proc
					if got, want := idx.Analyze(f), AnalyzeListener(p, f); !reflect.DeepEqual(got, want) {
						t.Fatalf("%s %d PID=%d：索引与全量分析不一致：%+v / %+v", proto, port, proc.PID, got, want)
					}
				}
			}
		}
	}
	check(p)
	p.ActiveRules = nil
	check(p)
	p.Missing = []string{"活动策略缺失"}
	check(p)
}

func TestFWAcceptListenerCatalogIsOnlyEvidence(t *testing.T) {
	r := qaPolicyRule("目录", "", Inbound, Allow, TCP, Any, Any, nil)
	r.ID.Store, r.Instance, r.Version = "INetFwPolicy2", "view-0", ""
	r.Active, r.Writable, r.Persistent = false, false, false
	r.Missing = []string{"原生规则身份", "策略来源", "网卡及高级筛选条件"}
	deny := r
	deny.Instance, deny.Action, deny.LocalPort = "view-1", Block, "443"
	p := Policy{Device: qaPolicyDev, Adapters: qaPolicyAdapters(), Rules: []Rule{r, deny},
		Profiles: []Profile{qaPolicyProfile(), {Name: Domain}, {Name: Public}}, Missing: []string{catalogPending}}
	p.Profiles[0].Writable = false
	f := qaPolicyFlow(Inbound, TCP, "192.168.1.50", "", 443, 0, qaPolicyWifiGUID, Private, "demo.exe", "")
	if p.HasListenerPolicy() || NewListenerIndex(p) != nil {
		t.Fatal("有允许和阻止条件的只读目录不应生成端口判定")
	}
	for _, port := range []uint16{443, 80} {
		f.LocalPort = port
		if v := AnalyzeListener(p, f); !v.Unknown || v.Summary != VerdictUnknown || p.ActiveRules != nil || p.Version != "" {
			t.Fatalf("端口 %d 的浏览目录被当作生效规则：%+v", port, v)
		}
	}
	for name, alter := range map[string]func(*Policy){
		"目录缺项":   func(q *Policy) { q.Rules[0].Direction = "" },
		"来源错误":   func(q *Policy) { q.Rules[0].ID.Store = "PersistentStore" },
		"缺少配置文件": func(q *Policy) { q.Profiles = nil },
		"缺少接口归属": func(q *Policy) { q.Profiles[0].Interfaces = nil },
		"禁用本地合并": func(q *Policy) { q.Profiles[0].MergeLocal = false },
		"读取不完整":  func(q *Policy) { q.Missing = append(q.Missing, "部分失败") },
	} {
		t.Run(name, func(t *testing.T) {
			q, err := Clone(p)
			if err != nil {
				t.Fatal(err)
			}
			alter(&q)
			if NewListenerIndex(q) != nil {
				t.Fatal("不完整目录不能生成候选结果")
			}
		})
	}
}
