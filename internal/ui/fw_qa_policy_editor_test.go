package ui

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	fw "netshift/internal/firewall"
)

const (
	qaPolicyUiWifiGUID = "11111111-1111-1111-1111-111111111111"
	qaPolicyUiVmGUID   = "22222222-2222-2222-2222-222222222222"
)

func qaPolicyUiAdapters() []fw.Adapter {
	return []fw.Adapter{
		{GUID: qaPolicyUiWifiGUID, Name: "QA-Wi-Fi", Up: true, Addresses: []string{"192.168.1.50"}, Profiles: []string{fw.Private}, Index: 11, IPv6Index: 21},
		{GUID: qaPolicyUiVmGUID, Name: "VMware Network Adapter VMnet8", Up: true, Addresses: []string{"192.168.2.1"}, Profiles: []string{fw.Private}, Index: 12, IPv6Index: 22},
	}
}

func qaPolicyUiPolicy(rules ...fw.Rule) fw.Policy {
	act := []fw.Rule{}
	for _, r := range rules {
		if r.Enabled {
			act = append(act, fw.CloneRule(r))
		}
	}
	return fw.Policy{
		Device: "qa-device-1", Version: "pv-ui-1", Adapters: qaPolicyUiAdapters(),
		Profiles: []fw.Profile{{
			Name: fw.Private, Source: "Local", Version: "prof-v1", Active: true, Enabled: true,
			MergeLocal: true, DefaultInbound: fw.Block, DefaultOutbound: fw.Allow,
			Interfaces: []string{qaPolicyUiWifiGUID, qaPolicyUiVmGUID}, Writable: true,
		}},
		Rules: rules, ActiveRules: act,
	}
}

func qaPolicyUiRule(name, nativeID string) fw.Rule {
	return fw.Rule{
		ID:   fw.RuleID{Device: "qa-device-1", Source: fw.OriginNetShift, Store: "PersistentStore", Name: nativeID},
		Name: name, Direction: fw.Inbound, Action: fw.Allow, Protocol: fw.TCP,
		Program: fw.Any, Service: fw.Any, LocalAddr: fw.Any, RemoteAddr: fw.Any,
		LocalPort: "20128", RemotePort: fw.Any,
		Interfaces: []string{fw.Any}, Profiles: []string{fw.Any}, InterfaceType: fw.Any,
		Enabled: true, Persistent: true, Active: true, Writable: true,
		Instance: "inst-" + nativeID, Version: "rv-" + nativeID,
		Extra: map[string]string{},
	}
}

func qaPolicyUiDraft() fw.Rule {
	r := qaPolicyUiRule("QA-高级草稿", "")
	r.ID = fw.RuleID{Device: "qa-device-1", Source: fw.OriginNetShift, Store: "PersistentStore"}
	r.Instance, r.Version, r.Active = "", "", false
	r.Program = `C:\QA\Apps\app.exe`
	return r
}

func qaPolicyUiOpenEditor(t *testing.T, a *App, req fw.Request) *fwRuleEditorState {
	t.Helper()
	a.fwOpenEditor(req)
	if a.fw.rules.editor == nil {
		t.Fatalf("预期打开编辑器但未成功：dialogs=%d", len(a.fw.dialogs))
	}
	return a.fw.rules.editor
}

func TestFWAcceptRuleDraftDismiss(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*fwRuleEditorState)
	}{
		{"名称", func(ed *fwRuleEditorState) { ed.primary().Name = "重新命名" }},
		{"描述", func(ed *fwRuleEditorState) { ed.primary().Description = "未提交说明" }},
		{"状态", func(ed *fwRuleEditorState) { ed.primary().Enabled = false }},
		{"本地端口", func(ed *fwRuleEditorState) { ed.localPortText = "5001" }},
		{"输入未通过校验", func(ed *fwRuleEditorState) { ed.localPortText = "0" }},
		{"网卡", func(ed *fwRuleEditorState) { ed.primary().Interfaces = []string{qaPolicyUiVmGUID} }},
		{"标签输入", func(ed *fwRuleEditorState) { ed.newTagText = "未提交" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &App{}
			a.fw.policy = qaPolicyUiPolicy()
			draft := qaPolicyUiDraft()
			ed := qaPolicyUiOpenEditor(t, a, fw.Request{Kind: fw.Create, Steps: []fw.Step{{Kind: fw.Create, After: &draft}}})
			dialog := a.fwTop()
			ed.advanced, ed.section = true, 2
			if dialog.Dirty() {
				t.Fatal("切换显示模式误判为修改")
			}
			tc.change(ed)
			if !dialog.Dirty() {
				t.Fatal("原始编辑值未进入草稿签名")
			}
			a.fwEditorComputeValidation(ed)
			edited := ed.signature()
			a.fwDismiss(dialog)
			if a.fwTop() == nil || a.fwTop().Title != "放弃未保存的更改" {
				t.Fatal("修改后直接关闭了编辑器")
			}
			a.fwPop()
			if a.fwTop() != dialog || a.fw.rules.editor != ed || ed.signature() != edited {
				t.Fatal("继续编辑没有保留原始草稿")
			}
		})
	}
}

func TestFWAcceptRuleEditorMixedIntents(t *testing.T) {
	a := &App{}
	original := qaPolicyUiRule("原例外", "reset")
	a.fw.policy = qaPolicyUiPolicy(original)
	a.fw.tags.Version = "local-v1"
	remove := fw.Step{ID: "reset", Kind: fw.Delete, Before: &original, ResetDefault: true, Group: "nic"}
	a.fwOpenEditor(fw.Request{Kind: fw.Delete, Steps: []fw.Step{remove}})
	if a.fw.rules.editor != nil {
		t.Fatal("删除意图被转换为编辑原对象")
	}
	draft := qaPolicyUiDraft()
	draft.Interfaces = []string{qaPolicyUiVmGUID}
	draft.LocalAddr = "192.168.2.1"
	draft.RemoteAddr = "192.168.2.0/24"
	other := fw.CloneRule(draft)
	other.Name = "独立草稿"
	other.LocalPort = "8123"
	keepTags := []fw.Tag{{Name: "原标签", Color: "#123456"}}
	req := fw.Request{
		Kind: fw.Change, PolicyVersion: a.fw.policy.Version, TagVersion: a.fw.tags.Version,
		Steps: []fw.Step{
			remove,
			{Kind: fw.Create, Group: "nic", After: &draft, Exclusive: true},
			{Kind: fw.Create, Group: "other", After: &other, ChangeTags: true, TagsAfter: keepTags},
		},
		Origin: []fw.Flow{{Direction: fw.Inbound, LocalPort: 20128, Protocol: fw.TCP}},
	}
	ed := qaPolicyUiOpenEditor(t, a, req)
	if ed.fromQuick || ed.seeds[0].stepIdx != 1 {
		t.Fatal("来源流量被误判为快捷弹窗，或可编辑项定位错误")
	}
	if msg := addEditorCustomTag(ed, "Custom"); msg != "" {
		t.Fatal(msg)
	}
	a.fwEditorComputeValidation(ed)
	if ed.previewDisabled() {
		t.Fatal(ed.previewProblem())
	}
	out := ed.buildQuickReturnRequest()
	if len(out.Steps) != 3 || out.Steps[0].Kind != fw.Delete || out.Steps[0].After != nil || !out.Steps[0].ResetDefault || out.Steps[0].Before.Key() != original.Key() {
		t.Fatalf("恢复默认步骤被丢弃或重写：%+v", out.Steps)
	}
	created := out.Steps[1]
	if !created.Exclusive || created.Group != "nic" || !fw.ChangeSameConditions(*created.After, draft) || !created.ChangeTags || len(created.TagsAfter) != 1 || created.TagsAfter[0].Name != "Custom" {
		t.Fatalf("主草稿条件或标签改变：%+v", created)
	}
	if !out.Steps[2].ChangeTags || len(out.Steps[2].TagsAfter) != 1 || out.Steps[2].TagsAfter[0] != keepTags[0] {
		t.Fatal("主草稿的标签覆盖了另一项的独立标签")
	}
	if out.PolicyVersion != req.PolicyVersion || out.TagVersion != req.TagVersion || len(out.Origin) != 1 || out.Origin[0].LocalPort != 20128 {
		t.Fatal("原始版本或来源丢失")
	}
}

func TestFWAcceptRuleRiskAndTagState(t *testing.T) {
	a := &App{}
	r := qaPolicyUiRule("限定端口", "restricted")
	a.fw.policy = qaPolicyUiPolicy(r)
	a.fw.tags.Version = "tags-v1"
	a.fw.tags.Tags = []fw.Tag{{Name: "Maint", Color: "#123456"}}
	a.fwOpenEditorForRule(r)
	ed := a.fw.rules.editor
	for _, name := range []string{"maint", "Night", "night"} {
		if msg := addEditorCustomTag(ed, name); msg != "" {
			t.Fatal(msg)
		}
	}
	if !ed.tagSel["Maint"] || !ed.tagSel["Night"] || len(ed.customTags) != 1 || len(ed.selectedTags(a.fw.tags)) != 2 {
		t.Fatal("标签复用、去重或选择状态错误")
	}
	ed.localPortAny = true
	a.fwEditorComputeValidation(ed)
	if !ed.previewDisabled() || !strings.Contains(ed.previewProblem(), "扩大作用范围") || len(ed.previewSteps) == 0 {
		t.Fatalf("扩大范围前必须明确确认：%s", ed.previewProblem())
	}
	ed.riskAck = true
	a.fwEditorComputeValidation(ed)
	if ed.previewDisabled() {
		t.Fatal(ed.previewProblem())
	}
	ed.wholeProgram = true
	a.fwEditorComputeValidation(ed)
	if ed.riskAck || !ed.previewDisabled() {
		t.Fatal("作用范围再次变化时沿用了旧确认")
	}
	ed.riskAck = true
	a.fw.tags.Version = "changed"
	a.fwEditorComputeValidation(ed)
	if !ed.previewDisabled() || !ed.tagSel["Night"] || !ed.localPortAny {
		t.Fatal("标签版本变化后未阻止提交，或覆盖了当前草稿")
	}
}

func TestFWAcceptRuleScopeExpansion(t *testing.T) {
	localPort := func(r *fw.Rule) *string { return &r.LocalPort }
	remotePort := func(r *fw.Rule) *string { return &r.RemotePort }
	localAddr := func(r *fw.Rule) *string { return &r.LocalAddr }
	remoteAddr := func(r *fw.Rule) *string { return &r.RemoteAddr }
	for _, tc := range []struct {
		name          string
		field         func(*fw.Rule) *string
		before, after string
		risk          bool
	}{
		{"本地单端口扩为区间", localPort, "20128", "20128-20130", true},
		{"远端新增离散端口", remotePort, "443", "443,8443", true},
		{"补齐端口空隙", localPort, "80,82", "80-82", true},
		{"相邻端口并集", remotePort, "65535,65533-65534", "65533-65535", false},
		{"端口重叠和重复", localPort, "80-85,82-90", "80,84-89,84", false},
		{"完整端口与任意等价", localPort, "1-65535", fw.Any, false},
		{"端口收窄", remotePort, fw.Any, "1,65535", false},
		{"单 IP 扩为网段", remoteAddr, "192.0.2.42", "192.0.2.0/24", true},
		{"新增本地地址", localAddr, "192.0.2.42", "192.0.2.42,192.0.2.43", true},
		{"补齐地址空隙", remoteAddr, "192.0.2.0-192.0.2.4,192.0.2.6-192.0.2.9", "192.0.2.0-192.0.2.9", true},
		{"覆盖末端外一位", localAddr, "192.0.2.0-192.0.2.4", "192.0.2.0-192.0.2.5", true},
		{"相邻网段等价", remoteAddr, "192.0.2.128/25,192.0.2.0/25", "192.0.2.42/24", false},
		{"区间缩为多个地址", localAddr, "192.0.2.0-192.0.2.255", "192.0.2.1,192.0.2.128/25", false},
		{"IPv6 范围扩大", localAddr, "2001:db8::1", "2001:db8::/64", true},
		{"IPv6 前缀等价", remoteAddr, "2001:db8::1/126", "2001:db8::-2001:db8::3", false},
		{"IPv6 上界", remoteAddr, "::/0", "ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff", false},
		{"IPv6 作用域不同", remoteAddr, "fe80::1%3", "fe80::1%4", true},
		{"IPv6 作用域收窄", remoteAddr, "fe80::/64", "fe80::1%4", false},
		{"新增另一地址族", localAddr, "0.0.0.0/0", fw.Any, true},
		{"双栈等价", remoteAddr, "0.0.0.0/0,::/0", fw.Any, false},
		{"双栈收窄", localAddr, "192.0.2.0/24,2001:db8::/64", "2001:db8::4", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &App{}
			before := qaPolicyUiRule("有范围的规则", "coverage")
			*tc.field(&before) = tc.before
			after := fw.CloneRule(before)
			*tc.field(&after) = tc.after
			a.fw.policy, a.fw.tags.Version = qaPolicyUiPolicy(before), "tags-v1"
			ed := qaPolicyUiOpenEditor(t, a, fw.Request{Kind: fw.Edit, Steps: []fw.Step{{Kind: fw.Edit, Before: &before, After: &after}}})
			a.fwEditorComputeValidation(ed)
			if len(ed.errFields) > 0 || len(ed.previewSteps) == 0 || (ed.riskScope != "") != tc.risk || ed.previewDisabled() != tc.risk {
				t.Fatalf("%q → %q：预期确认=%v，实际=%q，校验=%v", tc.before, tc.after, tc.risk, ed.previewProblem(), ed.errFields)
			}
			if tc.risk {
				ed.riskAck = true
				a.fwEditorComputeValidation(ed)
				if ed.previewDisabled() {
					t.Fatalf("确认后仍阻断：%s", ed.previewProblem())
				}
			}
		})
	}
}

func TestFWAcceptRuleScopePairsAndSource(t *testing.T) {
	before := qaPolicyUiDraft()
	before.LocalAddr, before.RemoteAddr = "192.0.2.42", "0.0.0.0/0"
	a := &App{}
	a.fw.policy, a.fw.tags.Version = qaPolicyUiPolicy(), "tags-v1"
	ed := qaPolicyUiOpenEditor(t, a, fw.Request{Kind: fw.Create, Origin: []fw.Flow{{Protocol: fw.TCP, Direction: fw.Inbound, LocalPort: 20128}},
		Steps: []fw.Step{{Kind: fw.Create, After: &before}}})
	ed.remoteAny = true
	a.fwEditorComputeValidation(ed)
	if ed.previewDisabled() || ed.riskScope != "" {
		t.Fatal("本地限定 IPv4 时，全部 IPv4 远端与同族任意等价")
	}
	ed.localAddrText = "192.0.2.42,2001:db8::1"
	a.fwEditorComputeValidation(ed)
	if !ed.previewDisabled() || len(ed.previewSteps) != 2 || ed.riskScope == "" {
		t.Fatal("来源草稿增加 IPv6 流量未要求确认")
	}
	ed.riskAck = true
	a.fwEditorComputeValidation(ed)
	if ed.previewDisabled() {
		t.Fatal(ed.previewProblem())
	}
	ed.localPortText = "20128-20130"
	a.fwEditorComputeValidation(ed)
	if ed.riskAck || !ed.previewDisabled() {
		t.Fatal("扩大端口范围沿用了旧地址确认")
	}
	ed.riskAck = true
	ed.localPortText = "65536"
	a.fwEditorComputeValidation(ed)
	if ed.riskAck || !ed.previewDisabled() || len(ed.previewSteps) != 0 {
		t.Fatal("无效输入没有清除旧确认")
	}
	ed.localAddrText, ed.localPortText = before.LocalAddr, before.LocalPort
	a.fwEditorComputeValidation(ed)
	if ed.riskAck || ed.previewDisabled() {
		t.Fatal("恢复原覆盖范围后未恢复预览")
	}
}

func TestFWAcceptRuleScopeNonAddressConditions(t *testing.T) {
	for _, tc := range []struct {
		name   string
		adjust func(*fw.Rule, *fw.Rule)
		risk   bool
	}{
		{"双向收窄", func(b, n *fw.Rule) { b.Direction = fw.Both; n.Direction = fw.Outbound }, false},
		{"双协议收窄", func(b, n *fw.Rule) { b.Protocol = fw.TCPUDP; n.Protocol = fw.UDP }, false},
		{"新增服务", func(b, n *fw.Rule) { b.Service = "Spooler"; n.Service = fw.Any }, true},
		{"路径仅大小写与分隔符不同", func(b, n *fw.Rule) { b.Program = "C:/Apps/App.exe"; n.Program = "c:\\apps\\app.exe" }, false},
		{"新增网卡", func(b, n *fw.Rule) {
			b.Interfaces = []string{qaPolicyUiWifiGUID}
			n.Interfaces = []string{qaPolicyUiWifiGUID, qaPolicyUiVmGUID}
		}, true},
		{"全部网络等价", func(b, n *fw.Rule) {
			b.Profiles = []string{fw.Private, fw.Public, fw.Domain}
			n.Profiles = []string{fw.Any}
		}, false},
		{"扩大网络", func(b, n *fw.Rule) { b.Profiles = []string{fw.Private}; n.Profiles = []string{fw.Private, fw.Domain} }, true},
		{"扩大 ICMP 代码", func(b, n *fw.Rule) {
			b.Protocol, n.Protocol = fw.ICMPv6, fw.ICMPv6
			b.LocalPort, n.LocalPort = fw.Any, fw.Any
			b.ICMP, n.ICMP = "128:0", "128:*"
		}, true},
		{"收窄 ICMP 代码", func(b, n *fw.Rule) {
			b.Protocol, n.Protocol = fw.ICMPv4, fw.ICMPv4
			b.LocalPort, n.LocalPort = fw.Any, fw.Any
			b.ICMP, n.ICMP = "8", "8:0"
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, after := qaPolicyUiDraft(), qaPolicyUiDraft()
			tc.adjust(&before, &after)
			parts, err := fw.ExpandRule(context.Background(), fw.Policy{}, before)
			if err != nil {
				t.Fatal(err)
			}
			next, err := fw.ExpandRule(context.Background(), fw.Policy{}, after)
			if err != nil {
				t.Fatal(err)
			}
			if fwEditorScopeOf(parts).extends(next) != tc.risk {
				t.Fatalf("范围变化判定错误：%s", tc.name)
			}
		})
	}
}

// AC-18：端口 1、65535、重复/重叠区间规范化；0、65536、倒序、空分项与空值定位字段并禁用确认。
func TestFWAcceptPolicyAC18PortValidationAndLocalization(t *testing.T) {
	a := &App{}
	a.fw.policy, a.fw.tags.Version = qaPolicyUiPolicy(), "tags-v1"
	draft := qaPolicyUiDraft()
	ed := qaPolicyUiOpenEditor(t, a, fw.Request{Title: "AC-18", Kind: fw.Create, Steps: []fw.Step{{Kind: fw.Create, After: &draft}}})

	for _, tc := range []struct{ in, want string }{
		{"1", "1"},
		{"65535", "65535"},
		{"20128,20128,20120-20130,4000-4010,4005-4020", "4000-4020,20120-20130"},
	} {
		ed.localPortAny = false
		ed.localPortText = tc.in
		a.fwEditorComputeValidation(ed)
		if len(ed.errFields) != 0 || ed.previewDisabled() || len(ed.previewSteps) == 0 {
			t.Fatalf("合法端口输入 %q 不应报错：errFields=%v", tc.in, ed.errFields)
		}
		if got := ed.previewSteps[0].After.LocalPort; got != tc.want {
			t.Fatalf("端口 %q 规范化结果期望 %q，实际 %q", tc.in, tc.want, got)
		}
	}

	for _, bad := range []string{"0", "65536", "20130-20128", "20128,,4000", "20128,", ""} {
		ed.localPortAny = false
		ed.localPortText = bad
		a.fwEditorComputeValidation(ed)
		if ed.errFields["lport"] == "" {
			t.Fatalf("非法本地端口 %q 须定位到 lport 字段，errFields=%v", bad, ed.errFields)
		}
		if !ed.previewDisabled() || len(ed.previewSteps) != 0 {
			t.Fatalf("非法本地端口 %q 必须禁用确认且不生成预览步骤", bad)
		}
		if ed.firstErrorSummary() == "" {
			t.Fatalf("非法端口须给出可读字段错误摘要")
		}
		// BuildChangePlan 侧同步拒绝非法目标，不因 UI 状态绕过。
		badRule := qaPolicyUiDraft()
		badRule.LocalPort = bad
		plan := fw.BuildChangePlan(context.Background(), fw.Request{Kind: fw.Create, Steps: []fw.Step{{Kind: fw.Create, After: &badRule}}}, qaPolicyUiPolicy(), fw.TagIndex{Version: "tv1"}, nil, nil, nil, false, "QaUi18")
		if len(plan.Blockers) == 0 || len(plan.Steps) != 0 {
			t.Fatalf("BuildChangePlan 必须同步阻断非法端口 %q：blockers=%v steps=%d", bad, plan.Blockers, len(plan.Steps))
		}
	}

	// 远端端口非法定位 rport 而非 lport。
	ed.localPortText = "20128"
	ed.remotePortAny = false
	ed.remotePortText = "0"
	a.fwEditorComputeValidation(ed)
	if ed.errFields["rport"] == "" || ed.errFields["lport"] != "" || !ed.previewDisabled() {
		t.Fatalf("远端端口 0 须定位 rport 并禁用确认：%v", ed.errFields)
	}
}

// AC-19：CIDR 实际覆盖网段、单 IPv6、越界前缀、混合任意互斥、跨族配对、ICMPv6 残留端口与地址族校验。
func TestFWAcceptPolicyAC19AddressFamiliesAndICMPv6(t *testing.T) {
	a := &App{}
	a.fw.policy, a.fw.tags.Version = qaPolicyUiPolicy(), "tags-v1"
	draft := qaPolicyUiDraft()
	ed := qaPolicyUiOpenEditor(t, a, fw.Request{Title: "AC-19", Kind: fw.Create, Steps: []fw.Step{{Kind: fw.Create, After: &draft}}})

	// 带主机位 CIDR 显示实际覆盖网段。
	if hint := fwAddrCanonicalHint("192.168.2.133/24"); !strings.Contains(hint, "192.168.2.0/24") {
		t.Fatalf("CIDR 提示须显示规范化网段 192.168.2.0/24：%q", hint)
	}
	ed.localAny = false
	ed.localAddrText = "192.168.2.133/24"
	ed.remoteAny = true
	a.fwEditorComputeValidation(ed)
	if len(ed.errFields) != 0 || len(ed.previewSteps) == 0 || ed.previewSteps[0].After.LocalAddr != "192.168.2.0/24" {
		t.Fatalf("192.168.2.133/24 应规范为 192.168.2.0/24：steps=%d err=%v", len(ed.previewSteps), ed.errFields)
	}
	ranges, err := fw.ParseAddresses(ed.previewSteps[0].After.LocalAddr)
	if err != nil || len(ranges) != 1 || ranges[0].First.String() != "192.168.2.0" || ranges[0].Last.String() != "192.168.2.255" {
		t.Fatalf("规范化网段实际覆盖范围应为 192.168.2.0–192.168.2.255：%+v err=%v", ranges, err)
	}

	// 单个 IPv6 地址。
	ed.localAddrText = "2001:db8::1"
	ed.remoteAny = false
	ed.remoteAddrText = "2001:db8::2"
	a.fwEditorComputeValidation(ed)
	if len(ed.errFields) != 0 || len(ed.previewSteps) != 1 || fw.RulesFamilyOf(*ed.previewSteps[0].After) != fw.IPv6 {
		t.Fatalf("单个 IPv6 地址应生成单一 IPv6 规则：steps=%d err=%v", len(ed.previewSteps), ed.errFields)
	}

	// 越界前缀定位本地地址字段。
	for _, badCIDR := range []string{"192.168.2.1/33", "2001:db8::1/129"} {
		ed.remoteAny = true
		ed.localAddrText = badCIDR
		a.fwEditorComputeValidation(ed)
		if ed.errFields["laddr"] == "" || !ed.previewDisabled() {
			t.Fatalf("越界前缀 %s 须定位 laddr 并禁用确认：%v", badCIDR, ed.errFields)
		}
	}

	// 混合任意与指定值互斥（地址串内、Interfaces、Profiles）。
	ed.localAddrText = "*,192.168.2.1"
	a.fwEditorComputeValidation(ed)
	if ed.errFields["laddr"] == "" || !ed.previewDisabled() {
		t.Fatalf("地址中混合 * 与指定值必须阻止：%v", ed.errFields)
	}
	if _, err := fw.ExpandRule(context.Background(), a.fw.policy, qaPolicyUiRuleWithSet([]string{"*", qaPolicyUiVmGUID}, []string{fw.Any})); err == nil {
		t.Fatalf("网卡「任意」与指定 GUID 互斥")
	}
	if _, err := fw.ExpandRule(context.Background(), a.fw.policy, qaPolicyUiRuleWithSet([]string{fw.Any}, []string{fw.Any, fw.Private})); err == nil {
		t.Fatalf("配置文件「任意」与指定项互斥")
	}

	// 两端无法按族配对（一端纯 IPv4、另一端纯 IPv6）必须阻止；两端混合多地址按族配对。
	ed.localAddrText = "192.168.2.1"
	ed.localAny = false
	ed.remoteAny = false
	ed.remoteAddrText = "2001:db8::1"
	a.fwEditorComputeValidation(ed)
	if len(ed.errFields) == 0 || !ed.previewDisabled() {
		t.Fatalf("本地仅 IPv4 远端仅 IPv6 无配对族时必须阻止提交：%v", ed.errFields)
	}
	ed.remoteAny = true
	a.fwEditorComputeValidation(ed)
	ed.localAddrText = "192.168.2.1,2001:db8::1"
	a.fwEditorComputeValidation(ed)
	if len(ed.errFields) != 0 || len(ed.previewSteps) != 2 {
		t.Fatalf("本地混合两族地址配 Any 远端应拆成 2 条同族配对规则：steps=%d err=%v", len(ed.previewSteps), ed.errFields)
	}
	famSeen := map[string]bool{}
	for _, st := range ed.previewSteps {
		famSeen[fw.RulesFamilyOf(*st.After)] = true
	}
	if !famSeen[fw.IPv4] || !famSeen[fw.IPv6] {
		t.Fatalf("拆分结果应同时覆盖 IPv4 与 IPv6 配对：%v", famSeen)
	}

	// 切换到 ICMPv6：残留 TCP 端口必须明确处理，未清除前禁用预览；确认清除后 ICMPv6 仅接受 IPv6/任意。
	ed.protoLabel = "ICMPv6"
	ed.localAny = false
	ed.localAddrText = "2001:db8::1"
	ed.remoteAny = true
	ed.localPortAny = false
	ed.localPortText = "20128"
	ed.remotePortAny = true
	a.fwEditorComputeValidation(ed)
	if ed.errFields["ports"] == "" || !ed.previewDisabled() || len(ed.previewSteps) != 0 {
		t.Fatalf("切换 ICMPv6 残留端口须标 ports 冲突并禁用确认：%v", ed.errFields)
	}
	// 执行与「确认清除端口条件（设为任意）」按钮相同的字段更新。
	ed.localPortAny = true
	ed.localPortText = ""
	ed.remotePortAny = true
	ed.remotePortText = ""
	a.fwEditorComputeValidation(ed)
	if len(ed.errFields) != 0 || len(ed.previewSteps) != 1 {
		t.Fatalf("明确清除端口后 ICMPv6 草稿应可展开：err=%v", ed.errFields)
	}
	icmpStep := ed.previewSteps[0].After
	if icmpStep.Protocol != fw.ICMPv6 || icmpStep.LocalPort != fw.Any || icmpStep.RemotePort != fw.Any || icmpStep.ICMP != fw.Any {
		t.Fatalf("ICMPv6 展开结果协议/端口/ICMP 字段不符：%+v", icmpStep)
	}
	// ICMPv6 拒绝 IPv4 地址。
	ed.localAny = false
	ed.localAddrText = "192.168.2.10"
	a.fwEditorComputeValidation(ed)
	if len(ed.errFields) == 0 || !ed.previewDisabled() {
		t.Fatalf("ICMPv6 混入 IPv4 地址必须被阻止：%v", ed.errFields)
	}
	// ICMP 类型越界定位 icmp 字段。
	ed.localAddrText = "2001:db8::10"
	ed.icmpAny = false
	ed.icmpText = "256"
	a.fwEditorComputeValidation(ed)
	if ed.errFields["icmp"] == "" || !ed.previewDisabled() {
		t.Fatalf("ICMP 类型 256 越界须定位 icmp 字段：%v", ed.errFields)
	}
}

func qaPolicyUiRuleWithSet(ifaces, profiles []string) fw.Rule {
	r := qaPolicyUiDraft()
	r.Interfaces, r.Profiles = ifaces, profiles
	return r
}

// AC-20：UI 层只读拦截、另存草稿不覆盖原件且保留 Service/Extra。
func TestFWAcceptPolicyAC20EditorReadOnlyAndCopyDraft(t *testing.T) {
	a := &App{}
	r := qaPolicyUiRule("受保护服务规则", "qa-protected-svc")
	r.Service = "qaSvcA"
	r.Extra = map[string]string{"SecurityAuth": "1", "UnsupportedConditions": "需保留的原生附加条件：SecurityAuth"}
	r.Writable = false
	r.ReadOnlyReason = "需保留的原生附加条件：SecurityAuth"
	origCopy := fw.CloneRule(r)

	// 1) 直接编辑只读规则：不进入编辑器，弹说明对话框。
	a.fwOpenEditorForRule(r)
	if a.fw.rules.editor != nil {
		t.Fatalf("不可写规则不得进入可覆盖编辑器")
	}
	if len(a.fw.dialogs) == 0 || a.fwTop().Title != "规则不可编辑" {
		t.Fatalf("只读编辑须弹出限制原因说明，title=%v", a.fwTop())
	}
	// 直接通过 fwOpenEditor 提交 Edit 也被前置拦截。
	a.fwOpenEditor(fw.Request{Kind: fw.Edit, Steps: []fw.Step{{Kind: fw.Edit, Before: &r, After: &r}}})
	if a.fw.rules.editor != nil {
		t.Fatalf("fwOpenEditor 对非只写 Before 不得生成编辑器草稿")
	}
	a.fwCloseAll()

	// 2) 另存为新草稿：新建独立 Create 草稿，ID/Instance 清空，Service 与 Extra 原值保留。
	a.fwOpenCopyRuleDraft(r)
	ed := a.fw.rules.editor
	if ed == nil {
		t.Fatalf("另存草稿应打开编辑器")
	}
	d := ed.seeds[0].draft
	if ed.baseReq.Kind != fw.Create || ed.seeds[0].kind != fw.Create || d.ID.Name != "" || d.Instance != "" {
		t.Fatalf("另存草稿必须是全新 Create 且不携带原件标识：kind=%s id=%q inst=%q", ed.baseReq.Kind, d.ID.Name, d.Instance)
	}
	if d.Service != "qaSvcA" || d.Extra["SecurityAuth"] != "1" {
		t.Fatalf("另存草稿须保留已读 Service 与附加条件供核对：service=%q extra=%v", d.Service, d.Extra)
	}
	foundWarn := false
	for _, w := range ed.baseReq.Warnings {
		if strings.Contains(w, "原规则") && strings.Contains(w, "不会被修改") {
			foundWarn = true
		}
	}
	if !foundWarn {
		t.Fatalf("另存草稿须明确说明原件不会被修改：%v", ed.baseReq.Warnings)
	}
	// 编辑器修改程序字段不影响已保留的 Service 与 Extra，也不触碰原规则结构。
	ed.programText = `C:\Other\new.exe`
	ed.programAny = false
	ed.syncFromUI(a.fw.policy)
	if ed.primary().Service != "qaSvcA" || ed.primary().Extra["SecurityAuth"] != "1" {
		t.Fatalf("同步 UI 程序字段不得丢失服务/附加条件")
	}
	if r.ID.Name != origCopy.ID.Name || r.Service != origCopy.Service || !strings.EqualFold(r.ReadOnlyReason, origCopy.ReadOnlyReason) {
		t.Fatalf("原件数据被改动：got=%+v want=%+v", r, origCopy)
	}
}

// AC-21：编辑器层对同路径且可执行匹配条件完全相同的多个应用暂停单应用提交；不同端口条件可区分时不误报。
func TestFWAcceptPolicyAC21EditorIndistinguishableApps(t *testing.T) {
	a := &App{}
	a.fw.policy, a.fw.tags.Version = qaPolicyUiPolicy(), "tags-v1"
	const nodePath = `C:\QA\runtime\node.exe`
	start := time.Date(2026, 12, 24, 10, 0, 0, 0, time.Local)
	f1 := fw.Flow{
		Process:  fw.Process{PID: 101, Started: start, Path: nodePath, Name: "node.exe", App: "app-alpha"},
		Protocol: fw.TCP, Direction: fw.Inbound, LocalPort: 20128, LocalAddr: "0.0.0.0",
	}
	f2 := fw.Flow{
		Process:  fw.Process{PID: 102, Started: start, Path: nodePath, Name: "node.exe", App: "app-beta"},
		Protocol: fw.TCP, Direction: fw.Inbound, LocalPort: 20128, LocalAddr: "0.0.0.0",
	}
	draft := qaPolicyUiDraft()
	draft.Program = nodePath
	draft.LocalPort = "20128"
	ed := qaPolicyUiOpenEditor(t, a, fw.Request{
		Title: "AC-21 shared", Kind: fw.Create, Origin: []fw.Flow{f1, f2},
		Steps: []fw.Step{{Kind: fw.Create, After: &draft}},
	})
	a.fwEditorComputeValidation(ed)
	if ed.errFields["prog"] == "" || !strings.Contains(ed.errFields["prog"], "现有条件不足以区分应用") || !ed.previewDisabled() {
		t.Fatalf("条件完全相同的两个应用必须提示不足以区分并禁用单应用预览：%v", ed.errFields)
	}

	// 若两个观测实例端口不同（可区分条件），对 20128 的配置不触发“完全相同条件”阻断。
	f2.LocalPort = 4000
	ed.baseReq.Origin = []fw.Flow{f1, f2}
	a.fwEditorComputeValidation(ed)
	if ed.errFields["prog"] != "" || ed.previewDisabled() {
		t.Fatalf("不同端口条件可区分时不应误报不可区分：%v", ed.errFields)
	}

	// 勾选整程序时仍输出影响警告，不静默扩大范围。
	ed.wholeProgram = true
	a.fwEditorComputeValidation(ed)
	warnFound := false
	for _, w := range ed.previewWarns {
		if strings.Contains(w, "整程序") || strings.Contains(w, "其他服务") {
			warnFound = true
		}
	}
	if !warnFound {
		t.Fatalf("按整个程序应用须在预览警告中明示覆盖其他端口/服务：%v", ed.previewWarns)
	}
}

// AC-34：界面筛选隐藏其他来源时，BuildChangePlan 与 Analyze 仍基于完整 Policy 列出隐藏来源的冲突与相关条件。
func TestFWAcceptPolicyAC34HiddenFilterDoesNotNarrowPlan(t *testing.T) {
	wide := qaPolicyUiRule("third-party-wide", "qa-ui-wide")
	wide.Origin = fw.OriginThirdPart
	wide.ID.Source = fw.OriginThirdPart
	block := qaPolicyUiRule("gpo-block", "qa-ui-gpo-block")
	block.Action = fw.Block
	block.Origin = fw.OriginGPO
	block.ID.Source = fw.OriginGPO
	block.ID.Store = "GPO"
	block.Writable = false
	block.ReadOnlyReason = "组策略只读"

	p := qaPolicyUiPolicy(wide, block)
	a := &App{}
	a.fw.policy = p

	v := fwNewView()
	v.Filters["origin"] = fw.OriginThirdPart
	var shown []fw.Rule
	for _, r := range p.Rules {
		if a.fwRuleMatches(r, nil, v) {
			shown = append(shown, r)
		}
	}
	if len(shown) != 1 || shown[0].ID.Name != wide.ID.Name {
		t.Fatalf("前置：筛选应只显示第三方宽规则，got=%d", len(shown))
	}

	narrow := qaPolicyUiDraft()
	narrow.Name = "netshift-narrow"
	narrow.RemoteAddr = "192.168.2.133"
	narrow.Interfaces = []string{qaPolicyUiVmGUID}
	plan := fw.BuildChangePlan(context.Background(), fw.Request{
		Kind: fw.Create, PolicyVersion: p.Version, Steps: []fw.Step{{Kind: fw.Create, After: &narrow}},
	}, p, fw.TagIndex{Version: "tv1"}, nil, nil, nil, false, "QaUi34")

	hasWide, hasBlock := false, false
	for _, c := range plan.Conflicts {
		for _, r := range c.Rules {
			if r.ID.Name == wide.ID.Name && c.Kind == "wide_allow" {
				hasWide = true
			}
			if r.ID.Name == block.ID.Name && c.Kind == "explicit_block" {
				hasBlock = true
			}
		}
	}
	if !hasWide || !hasBlock {
		t.Fatalf("隐藏来源不得缩小 BuildChangePlan 冲突分析范围：wide=%v block=%v conflicts=%+v", hasWide, hasBlock, plan.Conflicts)
	}
	if len(plan.Blockers) == 0 {
		t.Fatalf("未解决冲突时 UI 确认须阻断")
	}
}

// AC-35：会话确认按钮阻断原因与启动入口在过期/阻断计划或运行中时不进入执行器。
func TestFWAcceptPolicyAC35SessionConfirmGuards(t *testing.T) {
	a := &App{}
	sRunning := &fwChangeSession{running: true, plan: fw.ChangePlan{Steps: []fw.Step{{ID: "x"}}}}
	if sRunning.confirmDisabledReason() == "" {
		t.Fatalf("运行中的会话必须禁用重复确认")
	}
	a.fwChangeStartExecution(sRunning) // 首行 running 即返回，不启动 goroutine。
	if sRunning.auxErr != "" {
		t.Fatalf("运行中重复点击应直接返回而不改写状态：auxErr=%q", sRunning.auxErr)
	}

	sBlocked := &fwChangeSession{
		dir: "qa-dir",
		plan: fw.ChangePlan{
			Steps:    []fw.Step{{ID: "s1"}},
			Blockers: []string{"策略版本已变化，旧预览已失效，请重新预览"},
		},
	}
	if sBlocked.confirmDisabledReason() == "" {
		t.Fatalf("存在 Blockers 时必须禁用确认")
	}
	a.fwChangeStartExecution(sBlocked)
	if sBlocked.running || sBlocked.auxErr == "" || !strings.Contains(sBlocked.auxErr, "阻断") {
		t.Fatalf("阻断计划经 fwChangeStartExecution 应拒绝启动且不进入后台执行：running=%v auxErr=%q", sBlocked.running, sBlocked.auxErr)
	}
	if len(a.fw.dialogs) != 0 {
		// 本路径只用 fwNotice，不应新增弹窗或副作用。
		t.Fatalf("意外弹窗：%d", len(a.fw.dialogs))
	}
}

// AC-38：工作区写锁串行（重复 fwBeginWrite 失败）、取消标志幂等传播、会话统计不把超时计为已验证。
func TestFWAcceptPolicyAC38WriteLockCancelAndStats(t *testing.T) {
	a := &App{} // viewCtx 为 nil，fwEndWrite->fwRefresh 直接返回，不触发 ReadPolicy。
	if err := a.fwBeginWrite(true); err != nil {
		t.Fatalf("首次 fwBeginWrite 应成功：%v", err)
	}
	if err := a.fwBeginWrite(true); err == nil || !strings.Contains(err.Error(), "已有操作正在执行") {
		t.Fatalf("写锁期间重复开始写必须返回串行错误：%v", err)
	}
	if !a.fw.writing {
		t.Fatalf("第二次失败不得清掉当前写锁")
	}
	a.fwEndWrite()
	if a.fw.writing || a.busy != 0 {
		t.Fatalf("fwEndWrite 后写锁与 busy 计数应复位：writing=%v busy=%d", a.fw.writing, a.busy)
	}
	// 释放锁后同范围可再次开始（串行而非永久锁死）。
	if err := a.fwBeginWrite(true); err != nil {
		t.Fatalf("释放后重新获取写锁应成功：%v", err)
	}
	a.fwEndWrite()

	flag := &atomic.Bool{}
	sess := &fwChangeSession{running: true, cancelFlag: flag, progressTotal: 3}
	a.fwChangeRequestStop(sess)
	a.fwChangeRequestStop(sess) // 幂等
	if !flag.Load() || !sess.cancelRequested || !strings.Contains(sess.progressLabel, "停止后续步骤") {
		t.Fatalf("取消执行必须原子置位取消标志供执行器 Cancelled 回调读取：%+v", sess)
	}
	hooks := fw.ChangeExecHooks{Cancelled: func() bool { return flag.Load() }}
	if !hooks.Cancelled() {
		t.Fatalf("ChangeExecHooks.Cancelled 须透传取消标志")
	}

	sess.results = []fw.Result{
		{StepID: "a", Status: fw.ChangeVerifTO, Written: true, Verified: false},
		{StepID: "b", Status: fw.ChangeVerifOK, Written: true, Verified: true},
		{StepID: "c", Status: fw.ChangePendingRec},
	}
	st := sess.stats()
	if st.Unverified != 1 || st.Verified != 1 || st.PendingRecover != 1 {
		t.Fatalf("结果统计须严格区分未验证、已验证与待恢复：%+v", st)
	}
}

// AC-43：端口快捷弹窗真实入口保留 10808/20128 目标端口与程序路径，Wi-Fi 阻止 + VMnet8 指定来源生成正确快捷步骤。
func TestFWAcceptPolicyAC43QuickDialogStepsAndPorts(t *testing.T) {
	p := qaPolicyUiPolicy()
	a := &App{}
	a.fw.policy = p
	a.fw.tags = fw.TagIndex{Version: "tv1"}

	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.Local)
	proc := fw.Process{PID: 8001, Started: now, Path: `C:\QA\Tools\sing-box.exe`, Name: "sing-box.exe", App: "v2rayN"}
	origins := []fw.Flow{
		{Process: proc, Direction: fw.Inbound, Protocol: fw.TCP, Family: fw.IPv4, LocalAddr: "127.0.0.1", LocalPort: 10808, InterfaceGUID: ""},
		{Process: proc, Direction: fw.Inbound, Protocol: fw.TCP, Family: fw.IPv4, LocalAddr: "192.168.2.1", LocalPort: 10808, InterfaceGUID: qaPolicyUiVmGUID},
		{Process: proc, Direction: fw.Inbound, Protocol: fw.TCP, Family: fw.IPv4, LocalAddr: "192.168.1.50", LocalPort: 10808, InterfaceGUID: qaPolicyUiWifiGUID},
	}
	a.fwOpenQuick(fw.Request{Title: "v2rayN / TCP 10808", Kind: fw.Change, Origin: origins, PolicyVersion: p.Version, TagVersion: "tv1"})
	if len(a.fw.dialogs) != 1 || !strings.Contains(a.fwTop().Title, "10808") {
		t.Fatalf("端口快捷弹窗标题须含真实目标端口 10808：title=%q", a.fwTop().Title)
	}

	// 构造与 fwOpenQuick 初始化一致的草稿状态，驱动真实 buildQuickSteps / quickPreviewBlocker。
	d := &trafficQuickDraft{
		title: "v2rayN / TCP 10808", appLabel: "v2rayN", proto: fw.TCP, localPort: 10808, portText: "10808",
		fams: []string{fw.IPv4}, origin: origins, adapters: qaPolicyUiAdapters(),
		rows: map[string]*trafficQuickRow{}, kind: fw.Change, policyVersion: p.Version, tagVersion: "tv1",
	}
	for _, ad := range d.adapters {
		d.ensureQuickRow(ad)
	}
	if !d.quickHasLoopbackBinding() {
		t.Fatalf("存在 127.0.0.1 监听时应识别回环绑定")
	}
	if d.quickPreviewBlocker(a) == "" {
		t.Fatalf("默认全部「保持原值」无差异时预览须禁用（无差异零写入）")
	}
	d.ensureQuickRow(p.Adapters[0]).mode = "阻止" // Wi-Fi
	vmRow := d.ensureQuickRow(p.Adapters[1])    // VMnet8
	vmRow.mode = "指定 IP/网段"
	vmRow.remoteText = "192.168.2.133"

	if reason := d.quickPreviewBlocker(a); reason != "" {
		t.Fatalf("有效 Wi-Fi 阻止 + VMnet8 指定来宾输入应允许预览：%s", reason)
	}
	steps, _ := a.buildQuickSteps(d, true)
	var sawWifiBlock, sawVmAllow bool
	for _, st := range steps {
		r := st.After
		if r == nil {
			continue
		}
		if r.LocalPort != "10808" || r.Program != proc.Path || r.LocalPort == "*" {
			t.Fatalf("快捷步骤须严格限定目标端口 10808 与程序路径：%+v", r)
		}
		if qaPolicyUiHasString(r.Interfaces, qaPolicyUiWifiGUID) && r.Action == fw.Block {
			sawWifiBlock = true
		}
		if qaPolicyUiHasString(r.Interfaces, qaPolicyUiVmGUID) && r.Action == fw.Allow && r.RemoteAddr == "192.168.2.133" && st.Exclusive {
			sawVmAllow = true
		}
	}
	if !sawWifiBlock || !sawVmAllow {
		t.Fatalf("快捷步骤须分别包含 Wi-Fi 阻止与 VMnet8 单 IP 独占允许：steps=%+v", steps)
	}

	// 20128 服务独立端口回归 + 非法来源输入禁用预览。
	d2 := &trafficQuickDraft{
		title: "9router / TCP 20128", appLabel: "9router", proto: fw.TCP, localPort: 20128, portText: "20128",
		fams: []string{fw.IPv4}, origin: []fw.Flow{{
			Process:   fw.Process{PID: 8002, Started: now, Path: `C:\QA\node.exe`, Name: "node.exe"},
			Direction: fw.Inbound, Protocol: fw.TCP, Family: fw.IPv4, LocalAddr: "192.168.2.1", LocalPort: 20128, InterfaceGUID: qaPolicyUiVmGUID,
		}},
		adapters: qaPolicyUiAdapters(), rows: map[string]*trafficQuickRow{}, kind: fw.Change, policyVersion: p.Version, tagVersion: "tv1",
	}
	for _, ad := range d2.adapters {
		d2.ensureQuickRow(ad)
	}
	d2.ensureQuickRow(p.Adapters[1]).mode = "指定 IP/网段"
	d2.ensureQuickRow(p.Adapters[1]).remoteText = "192.168.2.133/33" // 越界前缀
	if d2.quickPreviewBlocker(a) == "" || d2.quickCanPreview(a) {
		t.Fatalf("指定来源越界前缀须禁用快捷预览")
	}
	d2.ensureQuickRow(p.Adapters[1]).remoteText = "192.168.2.133"
	steps2, _ := a.buildQuickSteps(d2, true)
	for _, st := range steps2 {
		if st.After != nil && st.After.LocalPort != "20128" {
			t.Fatalf("20128 服务快捷配置不得串用 10808 或其他示例端口：%s", st.After.LocalPort)
		}
	}

	// 任意端口步骤从高级回传时不被替换为示例端口（经 passthrough 原样保留）。
	anyStep := fw.Step{Kind: fw.Create, After: func() *fw.Rule {
		r := qaPolicyUiDraft()
		r.LocalPort = fw.Any
		return &r
	}()}
	a.applyQuickSteps(d2, []fw.Step{anyStep})
	foundAnyPassthrough := false
	for _, ps := range d2.passthrough {
		if ps.After != nil && ps.After.LocalPort == fw.Any {
			foundAnyPassthrough = true
		}
	}
	if !foundAnyPassthrough {
		t.Fatalf("任意本地端口步骤不得被静默改写成示例端口")
	}
}

// AC-43：真实快捷弹窗 buildQuickSteps 产出的 Wi-Fi 阻止 + VMnet8 指定来源步骤直接交给 BuildChangePlan 须可预览。
// 严格断言保留产品缺陷失败（Wi-Fi 阻止 RemoteAddr 为任意地址 "*"）。
func TestFWAcceptPolicyAC43QuickStepsToPlanPipeline(t *testing.T) {
	p := qaPolicyUiPolicy()
	a := &App{}
	a.fw.policy = p
	a.fw.tags = fw.TagIndex{Version: "tv1"}
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.Local)
	proc := fw.Process{PID: 8001, Started: now, Path: `C:\QA\Tools\sing-box.exe`, Name: "sing-box.exe", App: "v2rayN"}
	d := &trafficQuickDraft{
		title: "v2rayN / TCP 10808", appLabel: "v2rayN", proto: fw.TCP, localPort: 10808, portText: "10808",
		fams: []string{fw.IPv4},
		origin: []fw.Flow{
			{Process: proc, Direction: fw.Inbound, Protocol: fw.TCP, Family: fw.IPv4, LocalAddr: "192.168.2.1", LocalPort: 10808, InterfaceGUID: qaPolicyUiVmGUID},
			{Process: proc, Direction: fw.Inbound, Protocol: fw.TCP, Family: fw.IPv4, LocalAddr: "192.168.1.50", LocalPort: 10808, InterfaceGUID: qaPolicyUiWifiGUID},
		},
		adapters: qaPolicyUiAdapters(), rows: map[string]*trafficQuickRow{}, kind: fw.Change, policyVersion: p.Version, tagVersion: "tv1",
	}
	for _, ad := range d.adapters {
		d.ensureQuickRow(ad)
	}
	d.ensureQuickRow(p.Adapters[0]).mode = "阻止"
	vmRow := d.ensureQuickRow(p.Adapters[1])
	vmRow.mode = "指定 IP/网段"
	vmRow.remoteText = "192.168.2.133"
	if d.quickPreviewBlocker(a) != "" {
		t.Fatalf("快捷输入有效且可预览")
	}
	steps, _ := a.buildQuickSteps(d, true)
	plan0 := fw.BuildChangePlan(context.Background(), fw.Request{
		Kind: fw.Change, Steps: steps, PolicyVersion: p.Version, TagVersion: "tv1",
	}, p, a.fw.tags, nil, nil, nil, false, "QaUi43Pipe")
	choices := map[string]string{}
	for _, c := range plan0.Conflicts {
		switch c.Kind {
		case "exclusive":
			choices[c.ID] = "block_complement"
		case "wide_allow":
			choices[c.ID] = "narrow"
		case "explicit_block":
			choices[c.ID] = "keep"
		}
	}
	plan := fw.BuildChangePlan(context.Background(), fw.Request{
		Kind: fw.Change, Steps: steps, PolicyVersion: p.Version, TagVersion: "tv1",
	}, p, a.fw.tags, nil, nil, choices, false, "QaUi43Pipe")
	if len(plan.Blockers) != 0 {
		var details []string
		for _, c := range plan.Conflicts {
			if !c.Resolved {
				details = append(details, c.Title+": "+c.Detail)
			}
		}
		t.Fatalf("真实快捷步骤经 BuildChangePlan 生成预览必须可执行，实际阻断=%v 详情=%v", plan.Blockers, details)
	}
}

func qaPolicyUiHasString(list []string, want string) bool {
	for _, s := range list {
		if strings.EqualFold(s, want) {
			return true
		}
	}
	return false
}

// AC-50：筛选只显示同名两条之一时，勾选与删除预览仅指向选定实例；跨来源身份混淆不产生删除步骤。
func TestFWAcceptPolicyAC50FilterSelectionAndDeleteRequest(t *testing.T) {
	r1 := qaPolicyUiRule("同名服务", "native-alpha-1")
	r1.LocalPort = "20128"
	r2 := qaPolicyUiRule("同名服务", "native-beta-2")
	r2.LocalPort = "4000"
	r2.Origin = fw.OriginThirdPart
	r2.ID.Source = fw.OriginThirdPart

	p := qaPolicyUiPolicy(r1, r2)
	a := &App{}
	a.fw.policy = p
	a.fw.tags = fw.TagIndex{Version: "tv1", ByInstance: map[string][]fw.Tag{
		r1.Key(): {{Name: "标签一", Color: "#112233"}},
	}}

	v := fwNewView()
	// 用内部标识中的字母部分作为查询过滤（纯数字 query 会按端口搜索）。
	v.Query = "native-alpha"
	var shown []fw.Rule
	for _, r := range p.Rules {
		if a.fwRuleMatches(r, a.fw.tags.ByInstance[r.Key()], v) {
			shown = append(shown, r)
		}
	}
	if len(shown) != 1 || shown[0].ID.Name != r1.ID.Name {
		t.Fatalf("筛选应只显示其中一条同名规则，got=%d", len(shown))
	}

	st := &fwRuleState{sel: map[string]*bool{}}
	yes1, yes2 := true, true
	st.sel[r1.Key()] = &yes1
	st.sel[r2.Key()] = &yes2 // 模拟之前跨筛选曾勾选过另一条
	gotVisible := a.fwSelectedRules(st, true, shown)
	if len(gotVisible) != 1 || gotVisible[0].ID.Name != r1.ID.Name {
		t.Fatalf("visibleOnly=true 批量/删除选择不得混入隐藏筛选的同名另一条：%+v", gotVisible)
	}

	before := fw.CloneRule(gotVisible[0])
	delPlan := fw.BuildChangePlan(context.Background(), fw.Request{
		Kind: fw.Delete, PolicyVersion: p.Version, TagVersion: "tv1",
		Steps: []fw.Step{{Kind: fw.Delete, Before: &before}},
	}, p, a.fw.tags, nil, nil, nil, false, "QaUi50")
	if len(delPlan.Blockers) != 0 || len(delPlan.Steps) != 1 || delPlan.Steps[0].Before.ID != r1.ID {
		t.Fatalf("同名可定位项删除预览须只针对选中实例：steps=%d blockers=%v", len(delPlan.Steps), delPlan.Blockers)
	}
	if delPlan.Steps[0].Before.Instance != r1.Instance {
		t.Fatalf("删除 Before 实例代次不匹配：%s", delPlan.Steps[0].Before.Instance)
	}
}
