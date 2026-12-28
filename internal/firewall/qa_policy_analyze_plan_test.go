package firewall

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	qaPolicyDev      = "qa-device-1"
	qaPolicyWifiGUID = "11111111-1111-1111-1111-111111111111"
	qaPolicyVmGUID   = "22222222-2222-2222-2222-222222222222"
)

func qaPolicyAdapters() []Adapter {
	return []Adapter{
		{GUID: qaPolicyWifiGUID, Name: "QA-Wi-Fi", Up: true, Addresses: []string{"192.168.1.50"}, Profiles: []string{Private}, Index: 11, IPv6Index: 21},
		{GUID: qaPolicyVmGUID, Name: "VMware Network Adapter VMnet8", Up: true, Addresses: []string{"192.168.2.1"}, Profiles: []string{Private}, Index: 12, IPv6Index: 22},
	}
}

func qaPolicyProfile() Profile {
	return Profile{
		Name: Private, Source: "Local", Version: "prof-v1", Active: true, Enabled: true,
		MergeLocal: true, DefaultInbound: Block, DefaultOutbound: Allow,
		Interfaces: []string{qaPolicyWifiGUID, qaPolicyVmGUID}, Writable: true,
	}
}

func qaPolicyRule(name, nativeID, dir, action, proto, localPort, remoteAddr string, ifaces []string) Rule {
	if ifaces == nil {
		ifaces = []string{Any}
	}
	return Rule{
		ID:   RuleID{Device: qaPolicyDev, Source: OriginNetShift, Store: "PersistentStore", Name: nativeID},
		Name: name, Direction: dir, Action: action, Protocol: proto,
		Program: Any, Service: Any, LocalAddr: Any, RemoteAddr: remoteAddr,
		LocalPort: localPort, RemotePort: Any,
		Interfaces: slices.Clone(ifaces), Profiles: []string{Any}, InterfaceType: Any,
		Enabled: true, Persistent: true, Active: true, Writable: true,
		Instance: "inst-" + nativeID, Version: "rv-" + nativeID,
		Extra: map[string]string{},
	}
}

func qaPolicyPolicy(rules ...Rule) Policy {
	act := []Rule{}
	for _, r := range rules {
		if r.Enabled {
			r.Active = true
			act = append(act, CloneRule(r))
		}
	}
	return Policy{
		Device: qaPolicyDev, Version: "pv-base-1",
		Adapters: qaPolicyAdapters(), Profiles: []Profile{qaPolicyProfile()},
		Rules:       rules,
		ActiveRules: act,
	}
}

func qaPolicyTags() TagIndex {
	return TagIndex{Version: "tv-1", Tags: []Tag{}, ByInstance: map[string][]Tag{}}
}

func qaPolicyDraft(name, dir, action, proto, localPort, remoteAddr string, ifaces []string) Rule {
	r := qaPolicyRule(name, "", dir, action, proto, localPort, remoteAddr, ifaces)
	r.ID = RuleID{Device: qaPolicyDev, Source: OriginNetShift, Store: "PersistentStore"}
	r.Instance, r.Version, r.Active = "", "", false
	return r
}

func qaPolicySimPolicy(p Policy, steps []Step) Policy {
	cp := cloneStepList(steps)
	seq := 0
	for i := range cp {
		if cp[i].After != nil {
			if cp[i].After.Instance == "" {
				seq++
				cp[i].After.Instance = "qa-sim-inst-" + cp[i].After.ID.Name + "-" + string(rune('a'+seq%26))
			}
			cp[i].After.Version = "ver-" + cp[i].After.Instance
		}
	}
	return simulatePolicyWithSteps(p, cp)
}

func qaPolicyConflict(plan ChangePlan, kind string) *ChangeConflict {
	for i := range plan.Conflicts {
		if plan.Conflicts[i].Kind == kind {
			return &plan.Conflicts[i]
		}
	}
	return nil
}

func qaPolicyOptEnabled(c ChangeConflict, id string) (string, bool) {
	for _, o := range c.Options {
		if o.ID == id && !o.Disabled {
			return o.ID, true
		}
	}
	return "", false
}

func qaPolicyRelatedHas(v Verdict, key, substr string) bool {
	for _, rel := range v.Related {
		if rel.Rule.Key() == key && (substr == "" || strings.Contains(rel.Reason, substr)) {
			return true
		}
	}
	return false
}

func qaPolicyFlow(dir, proto, laddr, raddr string, lport, rport uint16, guid, prof, prog, svc string) Flow {
	f := Flow{
		Direction: dir, Protocol: proto, LocalAddr: laddr, RemoteAddr: raddr,
		LocalPort: lport, RemotePort: rport, InterfaceGUID: guid, Profile: prof,
		Service: svc, Family: IPv4,
	}
	if strings.Contains(laddr, ":") || strings.Contains(raddr, ":") {
		f.Family = IPv6
	}
	if prog != "" || svc != "" {
		f.Process = Process{Path: prog, Name: "qa.exe", Services: nil}
		if svc != "" {
			f.Process.Services = []string{svc}
		}
	}
	return f
}

// AC-34：宽允许、显式阻止、受管规则与 MergeLocal 受限下，创建窄允许仍分析全部来源并解释阻止优先/本地限制。
func TestFWAcceptPolicyAC34AnalysisIgnoresHiddenFilter(t *testing.T) {
	wide := qaPolicyRule("wide-allow", "qa-wide-1", Inbound, Allow, TCP, "20128", Any, []string{Any})
	wide.Origin = OriginWindows
	wide.ID.Source = OriginWindows
	block := qaPolicyRule("gpo-explicit-block", "qa-gpo-block", Inbound, Block, TCP, "20128", "192.168.2.0/24", []string{Any})
	block.Origin = OriginGPO
	block.ID.Source = OriginGPO
	block.ID.Store = "GPO"
	block.Writable = false
	block.ReadOnlyReason = "组策略来源只读"
	managed := qaPolicyRule("gpo-managed", "qa-gpo-managed", Inbound, Allow, TCP, "20128", "192.168.2.0/24", []string{Any})
	managed.Origin = OriginGPO
	managed.ID.Source = OriginGPO
	managed.ID.Store = "GPO"
	managed.Writable = false
	managed.ReadOnlyReason = "组策略来源只读"

	p := qaPolicyPolicy(wide, block, managed)
	// MergeLocal 关闭是本地限制前提；ActiveRules 保持真实活动集（GPO 与已生效规则）。
	for i := range p.Profiles {
		p.Profiles[i].MergeLocal = false
	}
	profilesBefore, _ := Clone(p.Profiles)

	narrow := qaPolicyDraft("narrow-guest", Inbound, Allow, TCP, "20128", "192.168.2.133", []string{qaPolicyVmGUID})
	narrow.LocalAddr = "192.168.2.1"
	narrow.Profiles = []string{Private}
	req := Request{Title: "AC-34 narrow", Kind: Change, Steps: []Step{{Kind: Create, After: &narrow}}}

	// 未选择冲突处理方案时：宽允许、显式阻止、本地合并受限均被列出，且计划阻断确认。
	plan0 := BuildChangePlan(context.Background(), req, p, qaPolicyTags(), nil, nil, nil, false, "QaAc34Seed")
	if qaPolicyConflict(plan0, "wide_allow") == nil {
		t.Fatalf("应识别隐藏来源中的宽允许冲突，conflicts=%+v", plan0.Conflicts)
	}
	if qaPolicyConflict(plan0, "explicit_block") == nil {
		t.Fatalf("应识别显式阻止冲突（阻止优先）")
	}
	mg := qaPolicyConflict(plan0, "managed_profile")
	if mg == nil || !strings.Contains(mg.Detail, "未合并本地规则") {
		t.Fatalf("应列出 MergeLocal 关闭的本地合并限制，got=%+v", mg)
	}
	if len(plan0.Blockers) == 0 {
		t.Fatalf("存在未决冲突时不得允许直接确认写入")
	}

	// 选择保留显式阻止与宽规则、知悉未生效风险：分析必须把未生效本地规则标为未进入活动判定，不标有效放行。
	choices := map[string]string{}
	for _, c := range plan0.Conflicts {
		switch c.Kind {
		case "wide_allow":
			choices[c.ID] = "keep"
		case "explicit_block":
			choices[c.ID] = "keep"
		case "managed_profile":
			choices[c.ID] = "write_na"
		}
	}
	plan := BuildChangePlan(context.Background(), req, p, qaPolicyTags(), nil, nil, choices, false, "QaAc34Seed")
	if len(plan.Blockers) != 0 {
		t.Fatalf("选择处理方案后不应残留阻断项：%v", plan.Blockers)
	}
	sim := qaPolicySimPolicy(p, plan.Steps)

	guestFlow := qaPolicyFlow(Inbound, TCP, "192.168.2.1", "192.168.2.133", 20128, 51000, qaPolicyVmGUID, Private, "", "")
	guestFlow.Process.Path = "" // 程序条件为 Any，无需特定进程路径
	v := Analyze(sim, guestFlow)
	if v.Summary == VerdictAllow || v.Summary == VerdictOnlyIP {
		t.Fatalf("显式阻止与 MergeLocal 受限下新增窄允许不得判定为有效放行，got=%+v", v)
	}
	if v.Summary != VerdictBlock || !strings.Contains(v.Reason, "阻止优先") {
		t.Fatalf("应解释显式阻止优先，got=%+v", v)
	}
	// 完整相关条件不受任何隐藏来源影响：宽允许、GPO 阻止、GPO 受管规则与新增本地规则均可追溯。
	// 严格断言：Analyze 返回的 Related 必须列出全部来源相关规则（含被界面隐藏来源）及新增窄规则。
	if !qaPolicyRelatedHas(v, wide.Key(), "") || !qaPolicyRelatedHas(v, block.Key(), "") || !qaPolicyRelatedHas(v, managed.Key(), "") {
		t.Errorf("Analyze 关联结果 Related 必须包含全部来源相关规则（产品缺陷：Related 为空）：len=%d Related=%+v", len(v.Related), v.Related)
	}
	// 不依赖 Related 切片，独立用产品 ChangeExpectedActive / matchRuleFlow 核实新增本地窄规则未进入活动匹配且原因指向 MergeLocal。
	var narrowInSim *Rule
	for _, r := range sim.Rules {
		if r.Name == "narrow-guest" {
			rc := r
			narrowInSim = &rc
			break
		}
	}
	if narrowInSim == nil {
		t.Fatalf("模拟策略中未找到新增的窄允许规则")
	}
	expActive, whyNA := ChangeExpectedActive(sim, *narrowInSim)
	if expActive || !strings.Contains(whyNA, "合并本地规则") {
		t.Errorf("MergeLocal 关闭下新增本地规则不应预期进入活动判定且须说明本地合并限制：expActive=%v reason=%s", expActive, whyNA)
	}
	mn := matchRuleFlow(*narrowInSim, guestFlow)
	if mn.state != triYes {
		t.Errorf("窄规则本身条件与来宾流量应相符（问题在未合并生效而非条件写错）：%+v", mn)
	}
	if !reflect.DeepEqual(p.Profiles, profilesBefore) {
		t.Fatalf("预览/分析不得修改输入 Profiles：got=%+v want=%+v", p.Profiles, profilesBefore)
	}
}

// AC-43：双网卡示例的两类可写冲突（宽允许与跨网卡阻止）经快捷步骤与冲突方案处理后按端口/来源独立判定。
func TestFWAcceptPolicyAC43DualNICQuickAndConflicts(t *testing.T) {
	wide10808 := qaPolicyRule("wide-10808", "qa-wide-10808", Inbound, Allow, TCP, "10808", Any, []string{Any})
	blockCross := qaPolicyRule("cross-block-20128", "qa-cross-block", Inbound, Block, TCP, "20128", Any, []string{qaPolicyWifiGUID, qaPolicyVmGUID})
	loopAllow := qaPolicyRule("loopback-baseline", "qa-loop-allow", Inbound, Allow, TCP, Any, Any, []string{Any})
	loopAllow.LocalAddr = "127.0.0.1"
	loopAllow.Writable = false

	p := qaPolicyPolicy(wide10808, blockCross, loopAllow)
	const qaPolicyLoopGUID = "33333333-3333-3333-3333-333333333333"
	p.Adapters = append(p.Adapters, Adapter{GUID: qaPolicyLoopGUID, Name: "QA-Loopback", Up: true, Addresses: []string{"127.0.0.1"}, Profiles: []string{Private}, Index: 1})
	tags := qaPolicyTags()

	// 等价端口页快捷配置产出的目标步骤：Wi-Fi 阻止，VMnet8 指定来源 192.168.2.133。
	// UI 快捷弹窗真实入口与 buildQuickSteps 由 internal/ui 的 AC-43 测试直接驱动。
	mk := func(title, path string, port string, localIP string) []Step {
		w := qaPolicyDraft(title+"-wifi", Inbound, Block, TCP, port, Any, []string{qaPolicyWifiGUID})
		w.Program = path
		w.LocalAddr = localIP
		w.Profiles = []string{Private}
		v := qaPolicyDraft(title+"-vm", Inbound, Allow, TCP, port, "192.168.2.133", []string{qaPolicyVmGUID})
		v.Program = path
		v.LocalAddr = "192.168.2.1"
		v.Profiles = []string{Private}
		return []Step{
			{Group: "q-" + port, Kind: Create, After: &w, Reason: "Wi-Fi 阻止"},
			{Group: "q-" + port, Kind: Create, After: &v, Exclusive: true, Reason: "VMnet8 指定来源"},
		}
	}
	steps := append(mk("svc10808", `C:\QA\Tools\sing-box.exe`, "10808", "192.168.1.50"), mk("svc20128", `C:\QA\runtime\node.exe`, "20128", "192.168.2.1")...)
	req := Request{Title: "AC-43 dual nic", Kind: Change, Steps: steps}
	pBefore, _ := Clone(p)
	tagsBefore, _ := Clone(tags)

	p0 := BuildChangePlan(context.Background(), req, p, tags, nil, nil, nil, false, "QaAc43Seed")
	choices := map[string]string{}
	for _, c := range p0.Conflicts {
		switch c.Kind {
		case "exclusive":
			choices[c.ID] = "block_complement"
		case "wide_allow":
			choices[c.ID] = "narrow"
		case "explicit_block":
			if _, ok := qaPolicyOptEnabled(c, "narrow"); ok {
				choices[c.ID] = "narrow"
			} else {
				t.Fatalf("跨网卡可写阻止应支持无损收窄：%+v", c.Options)
			}
		case "shared_process":
			choices[c.ID] = "whole_program"
		}
	}
	plan := BuildChangePlan(context.Background(), req, p, tags, nil, nil, choices, false, "QaAc43Seed")
	if len(plan.Blockers) != 0 {
		var details []string
		for _, it := range plan.Items {
			for _, c := range plan.Conflicts {
				if c.ItemKey == it.Key && !c.Resolved {
					details = append(details, c.Title+" => "+c.Detail)
				}
			}
		}
		t.Errorf("AC-43 Wi-Fi 阻止（RemoteAddr=任意）经快捷预览须可执行，实际被 BuildChangePlan 自身校验阻断：blockers=%v details=%v", plan.Blockers, details)
	}

	// 补充核对：将 Wi-Fi 阻止远端写成等价 Wi-Fi 外部子网（非 Any 地址）时，完整计划与四类来源×两端口策略判定矩阵是否满足。
	altSteps := []Step{}
	for _, s := range steps {
		cs := s
		if cs.After != nil && cs.After.Action == Block {
			cAfter := CloneRule(*cs.After)
			cAfter.RemoteAddr = "192.168.1.0/24"
			cs.After = &cAfter
		}
		altSteps = append(altSteps, cs)
	}
	reqAlt := Request{Title: "AC-43 alt subnet", Kind: Change, Steps: altSteps}
	pa0 := BuildChangePlan(context.Background(), reqAlt, p, tags, nil, nil, nil, false, "QaAc43Alt")
	choicesAlt := map[string]string{}
	for _, c := range pa0.Conflicts {
		switch c.Kind {
		case "exclusive":
			choicesAlt[c.ID] = "block_complement"
		case "wide_allow":
			choicesAlt[c.ID] = "narrow"
		case "explicit_block":
			choicesAlt[c.ID] = "narrow"
		case "shared_process":
			choicesAlt[c.ID] = "whole_program"
		}
	}
	planAlt := BuildChangePlan(context.Background(), reqAlt, p, tags, nil, nil, choicesAlt, false, "QaAc43Alt")
	if len(planAlt.Blockers) != 0 {
		t.Fatalf("非 Any 等价 Wi-Fi 阻止计划应无阻断：%v", planAlt.Blockers)
	}
	sim := qaPolicySimPolicy(p, planAlt.Steps)

	type sourceCase struct {
		name, laddr, raddr, guid string
	}
	sources := []sourceCase{
		{"回环", "127.0.0.1", "127.0.0.1", qaPolicyLoopGUID},
		{"指定来宾", "192.168.2.1", "192.168.2.133", qaPolicyVmGUID},
		{"其他VMnet8客户端", "192.168.2.1", "192.168.2.200", qaPolicyVmGUID},
		{"独立Wi-Fi客户端", "192.168.1.50", "192.168.1.200", qaPolicyWifiGUID},
	}
	results := map[string]map[uint16]string{}
	for _, sc := range sources {
		results[sc.name] = map[uint16]string{}
		for _, port := range []uint16{10808, 20128} {
			prog := `C:\QA\Tools\sing-box.exe`
			if port == 20128 {
				prog = `C:\QA\runtime\node.exe`
			}
			// 真实入站流量的本地进程归属为监听该端口的服务程序。
			f := qaPolicyFlow(Inbound, TCP, sc.laddr, sc.raddr, port, 60000, sc.guid, Private, prog, "")
			v := Analyze(sim, f)
			results[sc.name][port] = v.Summary
		}
	}
	for _, sc := range sources {
		for _, port := range []uint16{10808, 20128} {
			got := results[sc.name][port]
			if sc.name == "回环" || sc.name == "指定来宾" {
				if got != VerdictAllow {
					t.Errorf("AC-43 %s 端口 %d 应允许，got=%s", sc.name, port, got)
				}
			} else if got != VerdictBlock && got != VerdictDefBlock {
				t.Errorf("AC-43 %s 端口 %d 应明确受限（阻止或默认阻止而非未知），got=%s（独立证据：来源/目的/端口逐条记录）", sc.name, port, got)
			}
		}
	}
	// 端口维度独立：10808 的结果不依赖 20128 的规则，且两条服务路径互不串用。
	for _, r := range sim.Rules {
		if strings.Contains(r.Program, "sing-box.exe") {
			if ContainsPort(r.LocalPort, "20128") {
				t.Errorf("10808 服务规则不应扩展到 20128：%+v", r)
			}
		}
		if strings.Contains(r.Program, "node.exe") {
			if ContainsPort(r.LocalPort, "10808") {
				t.Errorf("20128 服务规则不应扩展到 10808：%+v", r)
			}
		}
	}
	if !reflect.DeepEqual(p, pBefore) {
		t.Fatalf("BuildChangePlan 不得修改输入策略（含 Profiles）")
	}
	if !reflect.DeepEqual(tags, tagsBefore) {
		t.Fatalf("BuildChangePlan 不得修改输入标签索引")
	}
	t.Logf("AC-43 逐来源逐端口策略判定矩阵：%v（跨设备真实连接离线未测，标未验证）", results)
}

// AC-49：仅限制所选程序经 Wi-Fi 到指定远端 TCP 443，其余程序/接口/目标保持默认允许基线；默认允许时窄允许不标独占。
func TestFWAcceptPolicyAC49OutboundProgramScope(t *testing.T) {
	p := qaPolicyPolicy() // Private DefaultOutbound = Allow
	const progA = `C:\QA\Apps\appA.exe`
	const progB = `C:\QA\Apps\appB.exe`
	const remote = "203.0.113.10"

	outTarget := qaPolicyDraft("block-A-wifi-443", Outbound, Block, TCP, Any, remote, []string{qaPolicyWifiGUID})
	outTarget.LocalAddr = "192.168.1.50" // 限定 Wi-Fi 本地地址，避开独立 Any 地址缺陷以便完整验证出站路径矩阵
	outTarget.Program = progA
	outTarget.RemotePort = "443"
	outTarget.Profiles = []string{Private}

	req := Request{Title: "AC-49 outbound block", Kind: Change, Steps: []Step{{Kind: Create, After: &outTarget}}}
	plan0 := BuildChangePlan(context.Background(), req, p, qaPolicyTags(), nil, nil, nil, false, "QaAc49Seed")
	conflict := qaPolicyConflict(plan0, "shared_process")
	if conflict == nil || !strings.Contains(conflict.Title, "出站") || !strings.Contains(conflict.Detail, "本地源端口不限") ||
		strings.Contains(conflict.Title+conflict.Detail, "存在其他受影响服务") || strings.Contains(conflict.Detail, "0 条") {
		t.Fatalf("出站范围应陈述实际限制，不虚构其他服务：%+v", conflict)
	}
	withOrigin := req
	withOrigin.Origin = []Flow{qaPolicyFlow(Outbound, TCP, "192.168.1.50", remote, 52001, 443, qaPolicyWifiGUID, Private, progA, "")}
	fromConn := BuildChangePlan(context.Background(), withOrigin, p, qaPolicyTags(), nil, nil, nil, false, "QaAc49Source")
	choice := qaPolicyConflict(fromConn, "shared_process")
	if choice == nil || len(fromConn.Blockers) == 0 {
		t.Fatal("程序范围仍须显式确认")
	}
	for _, option := range choice.Options {
		if option.ID == "limit_scope" || strings.Contains(option.Label, "52001") {
			t.Fatalf("出站连接临时端口不应成为原目标端口：%+v", option)
		}
	}
	// 本地端口为 Any 的共享进程提示存在时，选择 whole_program 或核对选项不把 Any 替换为示例端口。
	choices := map[string]string{}
	for _, c := range plan0.Conflicts {
		if c.Kind == "shared_process" {
			choices[c.ID] = "whole_program"
		}
	}
	plan := BuildChangePlan(context.Background(), req, p, qaPolicyTags(), nil, nil, choices, false, "QaAc49Seed")
	if len(plan.Blockers) != 0 {
		t.Fatalf("出站窄阻止计划不应被阻断：%v", plan.Blockers)
	}
	for _, s := range plan.Steps {
		if s.After != nil {
			if s.After.LocalPort != Any {
				t.Fatalf("本地临时源端口保持任意时不得被替换为示例端口：got %q", s.After.LocalPort)
			}
			if s.After.Direction != Outbound || s.After.Action != Block || s.After.RemotePort != "443" || s.After.RemoteAddr != remote || s.After.Program != progA {
				t.Fatalf("出站目标条件不符：%+v", s.After)
			}
		}
	}
	sim := qaPolicySimPolicy(p, plan.Steps)

	combos := []struct {
		name, prog, guid, raddr string
		rport                   uint16
		want                    string
	}{
		{"所选程序+WiFi+指定443", progA, qaPolicyWifiGUID, remote, 443, VerdictBlock},
		{"所选程序+WiFi+其他目标443", progA, qaPolicyWifiGUID, "203.0.113.99", 443, VerdictAllow},
		{"所选程序+另一接口+指定443", progA, qaPolicyVmGUID, remote, 443, VerdictAllow},
		{"另一程序+WiFi+指定443", progB, qaPolicyWifiGUID, remote, 443, VerdictAllow},
	}
	for _, tc := range combos {
		f := qaPolicyFlow(Outbound, TCP, "192.168.1.50", tc.raddr, 52001, tc.rport, tc.guid, Private, tc.prog, "")
		if tc.guid == qaPolicyVmGUID {
			f.LocalAddr = "192.168.2.1"
		}
		v := Analyze(sim, f)
		if v.Summary != tc.want {
			t.Errorf("AC-49 %s 期望 %s 实际 %s (%s)", tc.name, tc.want, v.Summary, v.Reason)
		}
		if tc.want == VerdictAllow && strings.Contains(v.Reason, "独占") && !strings.Contains(v.Reason, "不等于显式独占放行") {
			t.Errorf("AC-49 %s 不应被解释为独占放行：%s", tc.name, v.Reason)
		}
	}

	// 默认出站允许下仅追加普通窄允许：产生默认允许提示（Info），其他目标依旧按默认允许，不生成补集阻止。
	narrowOut := qaPolicyDraft("narrow-allow-out", Outbound, Allow, TCP, Any, remote, []string{qaPolicyWifiGUID})
	narrowOut.LocalAddr = "192.168.1.50"
	narrowOut.Program = progA
	narrowOut.RemotePort = "443"
	narrowOut.Profiles = []string{Private}
	narrowReq := Request{Title: "AC-49 narrow allow", Kind: Change, Steps: []Step{{Kind: Create, After: &narrowOut}}}
	pNarrow0 := BuildChangePlan(context.Background(), narrowReq, p, qaPolicyTags(), nil, nil, nil, false, "QaAc49Narrow")
	nChoices := map[string]string{}
	for _, c := range pNarrow0.Conflicts {
		if c.Kind == "shared_process" {
			nChoices[c.ID] = "whole_program"
		}
	}
	pNarrow := BuildChangePlan(context.Background(), narrowReq, p, qaPolicyTags(), nil, nil, nChoices, false, "QaAc49Narrow")
	if len(pNarrow.Blockers) != 0 {
		t.Fatalf("普通窄允许可写入但须提示非独占：blockers=%v", pNarrow.Blockers)
	}
	note := qaPolicyConflict(pNarrow, "outbound_default")
	if note == nil || note.Severity != ConflictInfo || !strings.Contains(note.Detail, "默认出站允许") {
		t.Fatalf("应有默认出站允许下非独占的说明：%+v", pNarrow.Conflicts)
	}
	simNarrow := qaPolicySimPolicy(p, pNarrow.Steps)
	other := Analyze(simNarrow, qaPolicyFlow(Outbound, TCP, "192.168.1.50", "203.0.113.99", 52002, 443, qaPolicyWifiGUID, Private, progA, ""))
	if other.Summary != VerdictAllow || !strings.Contains(other.Reason, "默认允许不等于显式独占放行") {
		t.Fatalf("普通窄允许不得限制其他目标，也不得标为独占：%+v", other)
	}

	// 独占意图未选方案前暂停确认；显式选普通窄允许后清除独占标志，不新增补集阻止。
	exclDraft := narrowOut
	exclDraft.Name = "excl-out"
	exclReq := Request{Title: "AC-49 exclusive", Kind: Change, Steps: []Step{{Kind: Create, After: &exclDraft, Exclusive: true}}}
	pEx0 := BuildChangePlan(context.Background(), exclReq, p, qaPolicyTags(), nil, nil, nil, false, "QaAc49Ex")
	od := qaPolicyConflict(pEx0, "outbound_default")
	if od == nil || od.Severity != ConflictChoice || len(pEx0.Blockers) == 0 {
		t.Fatalf("默认出站允许下的独占意图必须先暂停并提供显式方案：conflicts=%+v blockers=%v", pEx0.Conflicts, pEx0.Blockers)
	}
	exChoices := map[string]string{}
	for _, c := range pEx0.Conflicts {
		switch {
		case c.ID == od.ID:
			exChoices[c.ID] = "relax_to_normal"
		case c.Kind == "exclusive":
			exChoices[c.ID] = "narrow_wide"
		case c.Kind == "shared_process":
			exChoices[c.ID] = "whole_program"
		}
	}
	pEx := BuildChangePlan(context.Background(), exclReq, p, qaPolicyTags(), nil, nil, exChoices, false, "QaAc49Ex")
	if len(pEx.Blockers) != 0 {
		t.Fatalf("选择 relax_to_normal 后不应仍有阻断：%v", pEx.Blockers)
	}
	for _, s := range pEx.Steps {
		if s.Exclusive || (s.After != nil && s.After.Action == Block) {
			t.Fatalf("relax_to_normal 后不得残留独占标志或自动新增补集阻止：%+v", s)
		}
	}
	if !reflect.DeepEqual(p.Profiles, []Profile{qaPolicyProfile()}) {
		t.Fatalf("预览不得污染输入 Profiles 的默认出站等设置：%+v", p.Profiles)
	}
}

// AC-50：同名异标识删除按实例精确定位并回读核对同名项不变；只能按显示名操作时写前停止；跨来源不按 Name 删除。
func TestFWAcceptPolicyAC50SameNameDeleteIdentity(t *testing.T) {
	r1 := qaPolicyRule("同名规则", "native-0001", Inbound, Allow, TCP, "20128", Any, []string{Any})
	r1.ID.Source, r1.Origin = OriginNetShift, OriginNetShift
	r2 := qaPolicyRule("同名规则", "native-0002", Inbound, Block, UDP, "4000", Any, []string{Any})
	r2.ID.Source = OriginThirdPart
	r2.Origin = OriginThirdPart
	r2.Protocol = TCP

	p := qaPolicyPolicy(r1, r2)
	tags := qaPolicyTags()
	tag1 := []Tag{{Name: "仅第一条", Color: "#112233"}}
	tags.ByInstance[r1.Key()] = tag1

	b1 := CloneRule(r1)
	delReq := Request{Title: "AC-50 delete", Kind: Delete, Steps: []Step{{Kind: Delete, Before: &b1}}}
	plan := BuildChangePlan(context.Background(), delReq, p, tags, nil, nil, nil, false, "QaAc50Seed")
	if len(plan.Blockers) != 0 || len(plan.Steps) != 1 || plan.Steps[0].Kind != Delete {
		t.Fatalf("可按内部标识区分时同名应仅生成 1 个精确删除步骤：blockers=%v steps=%d", plan.Blockers, len(plan.Steps))
	}
	st := plan.Steps[0]
	if st.Before.ID != r1.ID || st.Before.Instance != r1.Instance || st.Before.ID.Source != r1.ID.Source {
		t.Fatalf("删除步骤必须冻结完整 RuleID 与实例代次：%+v", st.Before.ID)
	}
	if msg := verifyBeforeOnPolicy(p, st); msg != "" {
		t.Fatalf("实例可精确定位时写前复核应通过，got=%s", msg)
	}
	if !strings.Contains(plan.Items[0].Impact, "同名") || !strings.Contains(plan.Items[0].Impact, "native-0001") {
		t.Fatalf("预览须明示同名数量与定位标识：%s", plan.Items[0].Impact)
	}

	// 模拟回读：仅目标实例从持久与活动集消失，同名另一条保持原值（含版本）。
	pAfter := qaPolicyPolicy(r2)
	ruleOK, activeOK, _, _, _, detail, _ := evalTargetState(pAfter, st, 2)
	if !ruleOK || !activeOK {
		t.Fatalf("删除目标实例且同名项保留时应回读验证通过：%s", detail)
	}
	if got, ok := findRuleExact(pAfter, &r2); !ok || got.Version != r2.Version || got.Action != r2.Action {
		t.Fatalf("同名另一条原值被改变：ok=%v got=%+v", ok, got)
	}
	// 若误删同名另一条，产品回读判定必须失败而非误报成功。
	pWrongAfter := qaPolicyPolicy()
	ruleOKWrong, _, _, _, _, detailWrong, _ := evalTargetState(pWrongAfter, st, 2)
	if ruleOKWrong || !strings.Contains(detailWrong, "同名其他规则数量异常") {
		t.Fatalf("同名其他实例一并消失时回读必须报错，got ruleOK=%v detail=%s", ruleOKWrong, detailWrong)
	}

	// 跨来源保护：同一显示名、不同 Source/Store 的对象不能因 Before.Source 不符而误删。
	srcMismatch := b1
	srcMismatch.ID.Source = OriginThirdPart // 指向另一条来源或不存在来源的身份组合
	pSrcMismatch := BuildChangePlan(context.Background(), Request{Kind: Delete, Steps: []Step{{Kind: Delete, Before: &srcMismatch}}}, p, tags, nil, nil, nil, false, "QaAc50Src")
	if len(pSrcMismatch.Blockers) == 0 {
		t.Fatalf("Before 来源与原实例不符时必须产生阻断而非跨来源删除")
	}
	if ok, _ := RulesCanToggleDelete(qaPolicyManagedGpoRule()); ok {
		t.Fatalf("受管 GPO 来源规则不得被本地删除入口放行")
	}

	// 只能按显示名操作：ID.Name 等于显示名且全量存在同名项时，预览与写前复核均停止并说明同名冲突。
	t.Run("只能按显示名删除", func(t *testing.T) {
		d1 := qaPolicyRule("同名规则", "同名规则", Inbound, Allow, TCP, "20128", Any, []string{Any})
		d2 := qaPolicyRule("同名规则", "同名规则", Inbound, Allow, TCP, "4000", Any, []string{Any})
		d1.ID.Source = OriginNetShift
		d2.ID.Source = OriginThirdPart // 来源不同使完整 RuleID 可唯一定位；ID.Name 与显示名相同且相同
		d1.Instance, d2.Instance = "inst-A", "inst-B"
		pd := qaPolicyPolicy(d1, d2)
		before := CloneRule(d1)
		dp := BuildChangePlan(context.Background(), Request{Kind: Delete, Steps: []Step{{Kind: Delete, Before: &before}}}, pd, tags, nil, nil, nil, false, "QaAc50Dup")
		if len(dp.Blockers) == 0 || dp.DeleteCount != 0 {
			t.Fatalf("只能按显示名删除时计划必须阻断且零删除步骤：blockers=%v delCount=%d", dp.Blockers, dp.DeleteCount)
		}
		if !strings.Contains(strings.Join(dp.Blockers, ";"), "同名") {
			t.Fatalf("阻断原因须说明同名冲突：%v", dp.Blockers)
		}
		dstep := Step{Kind: Delete, Before: &before}
		if msg := verifyBeforeOnPolicy(pd, dstep); !strings.Contains(msg, "同名") || !strings.Contains(msg, "停止删除") {
			t.Fatalf("写前复核必须按全量同名项停止删除：%q", msg)
		}
	})

	t.Run("缺少内部标识零删除", func(t *testing.T) {
		d1 := qaPolicyRule("同名规则", "", Inbound, Allow, TCP, "20128", Any, []string{Any})
		d1.ID.Name = ""
		d2 := qaPolicyRule("同名规则", "native-other-1", Inbound, Allow, TCP, "4000", Any, []string{Any})
		pd := qaPolicyPolicy(d1, d2)
		before := CloneRule(d1)
		dp := BuildChangePlan(context.Background(), Request{Kind: Delete, Steps: []Step{{Kind: Delete, Before: &before}}}, pd, tags, nil, nil, nil, false, "QaAc50NoID")
		if dp.DeleteCount != 0 || len(dp.Steps) != 0 {
			t.Fatalf("缺少内部标识时不得生成删除写入步骤：%v", dp.Steps)
		}
		if msg := verifyBeforeOnPolicy(pd, Step{Kind: Delete, Before: &before}); msg == "" {
			t.Fatalf("缺少内部标识时写前复核也必须拦截")
		}
	})
	// 权限/存储边界：同来源但当前权限不可写（Writable=false）不产生删除步骤；ActiveStore 非持久项不可本地删除。
	roRule := CloneRule(r1)
	roRule.ID.Name = "native-readonly-perm"
	roRule.Instance = "inst-ro-perm"
	roRule.Writable = false
	roRule.ReadOnlyReason = "实例写入权限不足"
	pRO := qaPolicyPolicy(roRule)
	roBefore := CloneRule(roRule)
	roPlan := BuildChangePlan(context.Background(), Request{Kind: Delete, Steps: []Step{{Kind: Delete, Before: &roBefore}}}, pRO, tags, nil, nil, nil, false, "QaAc50RO")
	if roPlan.DeleteCount != 0 || len(roPlan.Steps) != 0 {
		t.Fatalf("权限不可写规则不得生成删除步骤：steps=%d", len(roPlan.Steps))
	}
	actOnly := CloneRule(r2)
	actOnly.ID.Store = "ActiveStore"
	actOnly.Persistent = false
	actOnly.Writable = false
	if ok, why := RulesCanToggleDelete(actOnly); ok || why == "" {
		t.Fatalf("ActiveStore 非持久项不得通过本地删除/启停权限检查：ok=%v why=%q", ok, why)
	}
	if !reflect.DeepEqual(tags.ByInstance[r1.Key()], tag1) {
		t.Fatalf("删除预览不得改动原标签关联")
	}
}

func qaPolicyManagedGpoRule() Rule {
	r := qaPolicyRule("gpo", "gpo-1", Inbound, Allow, TCP, "80", Any, []string{Any})
	r.Origin = OriginGPO
	r.ID.Source = OriginGPO
	r.ID.Store = "GPO"
	r.Persistent = true
	return r
}

// 回归：BuildChangePlan（含配置文件修改与冲突伴随步骤）与 ExpandRule 均为纯函数，不污染输入 Profiles/Rules/req/tags。
func TestFWAcceptPolicyRegressionPreviewDoesNotMutateInputs(t *testing.T) {
	wide := qaPolicyRule("wide", "reg-wide", Inbound, Allow, TCP, "20128,4000", Any, []string{Any})
	p := qaPolicyPolicy(wide)
	p.Profiles[0].Local = map[string]string{"DefaultInbound": "Block"}
	pBefore, err := Clone(p)
	if err != nil {
		t.Fatal(err)
	}
	tags := qaPolicyTags()
	tags.ByInstance[wide.Key()] = []Tag{{Name: "keep-tag", Color: "#123456"}}
	tagsBefore, _ := Clone(tags)

	profB, profA := p.Profiles[0], p.Profiles[0]
	profA.DefaultOutbound = Block
	target := qaPolicyDraft("reg-target", Inbound, Allow, TCP, "20128", "192.168.2.133", []string{qaPolicyVmGUID})
	target.Profiles = []string{Private}
	req := Request{
		Title: "regression", Kind: Change,
		Steps: []Step{
			{Kind: Settings, ProfileBefore: &profB, ProfileAfter: &profA},
			{Kind: Create, After: &target, Exclusive: true, TagsAfter: []Tag{{Name: "new", Color: "#abcdef"}}},
		},
	}
	reqBefore, _ := Clone(req)

	plan0 := BuildChangePlan(context.Background(), req, p, tags, nil, nil, nil, false, "QaRegSeed")
	choices := map[string]string{}
	for _, c := range plan0.Conflicts {
		if c.Severity == ConflictInfo {
			continue
		}
		switch {
		case c.Kind == "exclusive":
			choices[c.ID] = "block_complement"
		case c.ID == "high_risk|global":
			choices[c.ID] = "ack"
		default:
			for _, o := range c.Options {
				if !o.Disabled && o.ID != "skip" && o.ID != "keep" {
					choices[c.ID] = o.ID
					break
				}
			}
		}
	}
	_ = BuildChangePlan(context.Background(), req, p, tags, nil, nil, choices, false, "QaRegSeed")
	_, _ = ExpandRule(context.Background(), p, target)
	_ = Analyze(p, qaPolicyFlow(Inbound, TCP, "192.168.2.1", "192.168.2.133", 20128, 51000, qaPolicyVmGUID, Private, "", ""))

	if !reflect.DeepEqual(p, pBefore) {
		t.Fatalf("预览计算污染了输入 Policy（Profiles/Rules）：\ngot=%+v\nwant=%+v", p.Profiles, pBefore.Profiles)
	}
	if !reflect.DeepEqual(tags, tagsBefore) {
		t.Fatalf("预览计算污染了输入 TagIndex")
	}
	if !reflect.DeepEqual(req, reqBefore) {
		t.Fatalf("预览计算污染了调用方 Request")
	}
}

// AC-21：共享 node.exe 承载 20128/4000 时首次只改目标端口；整程序操作单列其他服务；条件不可区分时暂停单应用提交。
func TestFWAcceptPolicyAC21SharedRuntimeAndWholeProgram(t *testing.T) {
	const nodePath = `C:\QA\runtime\node.exe`
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.Local)
	f20128 := Flow{
		Process:   Process{PID: 4101, Started: now, Path: nodePath, Name: "node.exe", App: "9router"},
		Direction: Inbound, Protocol: TCP, Family: IPv4, LocalAddr: "0.0.0.0", LocalPort: 20128,
	}
	f4000 := Flow{
		Process:   Process{PID: 4102, Started: now, Path: nodePath, Name: "node.exe", App: "other-service"},
		Direction: Inbound, Protocol: TCP, Family: IPv4, LocalAddr: "0.0.0.0", LocalPort: 4000,
	}
	listeners := []Flow{f20128, f4000}

	// 1) 从 20128 发起入站配置：只生成含本地端口 20128 的规则，不触碰 4000。
	narrow := qaPolicyDraft("node-20128", Inbound, Allow, TCP, "20128", "192.168.2.133", []string{qaPolicyVmGUID})
	narrow.Program = nodePath
	narrow.LocalAddr = "192.168.2.1"
	narrow.Profiles = []string{Private}
	p := qaPolicyPolicy()
	plan1 := BuildChangePlan(context.Background(), Request{
		Title: "AC-21 20128 only", Kind: Change, Origin: []Flow{f20128},
		Steps: []Step{{Kind: Create, After: &narrow}},
	}, p, qaPolicyTags(), listeners, nil, nil, false, "QaAc21Seed")
	if len(plan1.Blockers) != 0 || len(plan1.Steps) != 1 {
		t.Fatalf("具体端口 20128 的配置不应被整程序共享冲突阻断：blockers=%v steps=%d", plan1.Blockers, len(plan1.Steps))
	}
	if plan1.Steps[0].After.LocalPort != "20128" || plan1.Steps[0].After.Program != nodePath {
		t.Fatalf("首次配置须限定程序与目标端口 20128：%+v", plan1.Steps[0].After)
	}
	sim1 := qaPolicySimPolicy(p, plan1.Steps)
	fIn20128 := qaPolicyFlow(Inbound, TCP, "192.168.2.1", "192.168.2.133", 20128, 51000, qaPolicyVmGUID, Private, nodePath, "")
	fIn4000 := qaPolicyFlow(Inbound, TCP, "192.168.2.1", "192.168.2.133", 4000, 51001, qaPolicyVmGUID, Private, nodePath, "")
	if Analyze(sim1, fIn20128).Summary != VerdictAllow || Analyze(sim1, fIn4000).Summary == VerdictAllow {
		t.Fatalf("端口限定规则不得顺带放行同程序 4000")
	}

	// 2) 尝试整程序/任意端口范围：shared_process 选择冲突列出其他监听端口 4000，未选前阻断确认。
	wpDraft := narrow
	wpDraft.LocalPort = Any
	wpDraft.Interfaces = []string{Any}
	wpDraft.RemoteAddr = "192.168.2.0/24"
	wpReq := Request{Title: "AC-21 whole program", Kind: Change, WholeProgram: true, Origin: []Flow{f20128}, Steps: []Step{{Kind: Create, After: &wpDraft}}}
	wp0 := BuildChangePlan(context.Background(), wpReq, p, qaPolicyTags(), listeners, nil, nil, false, "QaAc21Wp")
	sp := qaPolicyConflict(wp0, "shared_process")
	if sp == nil || sp.Severity != ConflictChoice || !strings.Contains(sp.Detail, "4000") || len(wp0.Blockers) == 0 {
		t.Fatalf("整程序操作须单列其他受影响端口 4000 并在未确认前阻断：sp=%+v blockers=%v", sp, wp0.Blockers)
	}
	if strings.Contains(sp.Detail, "20128") || strings.Contains(sp.Detail, "0 条") {
		t.Fatalf("原目标不应计为其他服务，未命中的规则不应列为影响项：%s", sp.Detail)
	}
	// 选 limit_scope：用真实来源观测端口收窄；另测非示例端口 45678 证明端口来自观测而非写死示例值。
	wpLimit := BuildChangePlan(context.Background(), wpReq, p, qaPolicyTags(), listeners, nil, map[string]string{sp.ID: "limit_scope"}, false, "QaAc21Wp")
	if len(wpLimit.Blockers) != 0 || len(wpLimit.Steps) == 0 {
		t.Fatalf("limit_scope 选择后应生成收窄计划：blockers=%v", wpLimit.Blockers)
	}
	for _, s := range wpLimit.Steps {
		if s.After != nil && s.After.LocalPort != "20128" {
			t.Fatalf("limit_scope 后本地端口应回到来源观测端口 20128，got=%q", s.After.LocalPort)
		}
	}
	f45678 := f20128
	f45678.LocalPort = 45678
	limit45678Draft := wpDraft
	req45678 := Request{Kind: Change, WholeProgram: true, Origin: []Flow{f45678}, Steps: []Step{{Kind: Create, After: &limit45678Draft}}}
	p45678_0 := BuildChangePlan(context.Background(), req45678, p, qaPolicyTags(), listeners, nil, nil, false, "QaAc21P45678")
	sp45678 := qaPolicyConflict(p45678_0, "shared_process")
	if sp45678 == nil {
		t.Fatalf("45678 任意端口草稿应有共享进程冲突")
	}
	wpLimit45678 := BuildChangePlan(context.Background(), req45678, p, qaPolicyTags(), listeners, nil, map[string]string{sp45678.ID: "limit_scope"}, false, "QaAc21P45678")
	if len(wpLimit45678.Blockers) != 0 || len(wpLimit45678.Steps) == 0 || wpLimit45678.Steps[0].After.LocalPort != "45678" {
		t.Fatalf("limit_scope 必须使用来源观测端口 45678（不得回退示例端口）：blockers=%v steps=%+v", wpLimit45678.Blockers, wpLimit45678.Steps)
	}
	// 选 whole_program：仅加明确影响警告，LocalPort 保持 Any（不篡改端口为示例值）。
	wpWhole := BuildChangePlan(context.Background(), wpReq, p, qaPolicyTags(), listeners, nil, map[string]string{sp.ID: "whole_program"}, false, "QaAc21Wp")
	if len(wpWhole.Blockers) != 0 || len(wpWhole.Warnings) == 0 {
		t.Fatalf("明确选择 whole_program 后应带影响警告放行计划：blockers=%v warns=%v", wpWhole.Blockers, wpWhole.Warnings)
	}
	for _, s := range wpWhole.Steps {
		if s.After != nil && s.After.LocalPort != Any {
			t.Fatalf("whole_program 不应把任意本地端口静默改成其他值：%q", s.After.LocalPort)
		}
	}
	// 无来源观测端口时 limit_scope 选项禁用，强传该选择也无法绕过阻断去填示例端口。
	noOriginDraft := wpDraft
	noOrgReq := Request{Kind: Change, Steps: []Step{{Kind: Create, After: &noOriginDraft}}}
	noOrgPlan0 := BuildChangePlan(context.Background(), noOrgReq, p, qaPolicyTags(), listeners, nil, nil, false, "QaAc21NoOrg")
	checkedNoOrigin := false
	for _, c := range noOrgPlan0.Conflicts {
		if c.Kind == "shared_process" {
			checkedNoOrigin = true
			if _, ok := qaPolicyOptEnabled(c, "limit_scope"); ok {
				t.Fatalf("缺少观测端口时 limit_scope 必须禁用，got enabled: %+v", c.Options)
			}
			noOrgForced := BuildChangePlan(context.Background(), noOrgReq, p, qaPolicyTags(), listeners, nil, map[string]string{c.ID: "limit_scope"}, false, "QaAc21NoOrg")
			if len(noOrgForced.Blockers) == 0 {
				t.Fatalf("limit_scope 无观测端口时必须因选项禁用/无法限定而阻断确认，blockers=%v", noOrgForced.Blockers)
			}
			// 任意端口不被回退成示例端口：失败后保留 Any（或禁用原稿值），绝不写 20128/4000/10808。
			for _, st := range noOrgForced.Steps {
				if st.After != nil && (st.After.LocalPort == "20128" || st.After.LocalPort == "4000" || st.After.LocalPort == "10808") {
					t.Fatalf("无观测端口时严禁把任意端口替换为示例端口：%q", st.After.LocalPort)
				}
			}
		}
	}
	if !checkedNoOrigin {
		t.Fatalf("任意本地端口应产生 shared_process 提示冲突")
	}

	// 3) 两个应用同路径且匹配条件完全相同：shared_indist 阻断单应用提交，skip 后零系统步骤。
	appBFlow := f20128
	appBFlow.Process.PID = 4201
	appBFlow.Process.App = "another-app"
	indDraft := qaPolicyDraft("indistinguishable-app", Inbound, Allow, TCP, Any, "192.168.2.0/24", []string{Any})
	indDraft.LocalAddr = "192.168.2.1"
	indDraft.Program = nodePath
	indReq := Request{Kind: Change, Origin: []Flow{f20128, appBFlow}, Steps: []Step{{Kind: Create, After: &indDraft}}}
	ind0 := BuildChangePlan(context.Background(), indReq, p, qaPolicyTags(), listeners, nil, nil, false, "QaAc21Ind")
	// shared_indist 的 Kind 为 shared_process，按 Title 识别“现有条件不足以区分应用”。
	var blockC *ChangeConflict
	for i := range ind0.Conflicts {
		if strings.Contains(ind0.Conflicts[i].Title, "现有条件不足以区分应用") {
			blockC = &ind0.Conflicts[i]
			break
		}
	}
	if blockC == nil || blockC.Severity != ConflictBlocker {
		t.Fatalf("应用不可区分时必须产生阻断级冲突：%+v", ind0.Conflicts)
	}
	if len(ind0.Blockers) == 0 {
		t.Fatalf("未选跳过前阻断级冲突须暂停确认")
	}
	indSkip := BuildChangePlan(context.Background(), indReq, p, qaPolicyTags(), listeners, nil, map[string]string{blockC.ID: "skip"}, false, "QaAc21Ind")
	if len(indSkip.Steps) != 0 || len(indSkip.Blockers) != 0 || indSkip.SkipCount != 1 {
		t.Fatalf("选择跳过后暂停单应用提交且零系统写入：steps=%d blockers=%v skipCount=%d items=%+v", len(indSkip.Steps), indSkip.Blockers, indSkip.SkipCount, indSkip.Items)
	}
}
