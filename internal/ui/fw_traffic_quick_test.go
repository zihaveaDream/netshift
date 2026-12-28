package ui

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	fw "netshift/internal/firewall"
)

// 构造已取得读数的端口来源，不启动系统复核、预览读取或写入。
func qaPortQuickUDP(t *testing.T, guid, family string) (*App, *trafficQuickDraft) {
	t.Helper()
	a := qaTrafficApp()
	a.fw.policy.Adapters[0].Addresses = []string{"10.0.0.9", "10.0.0.5", "2001:db8:1::5"}
	a.fw.policy.Profiles[0].Interfaces = []string{qaTrafficWifiGUID, qaTrafficVMGUID}
	p := qaTrafficProc(801, "node.exe", qaTrafficProgPath, "服务", time.Unix(1, 0))
	flows := []fw.Flow{
		{Process: p, Protocol: fw.UDP, LocalPort: 20128, Family: fw.IPv4, LocalAddr: "0.0.0.0"},
		{Process: p, Protocol: fw.UDP, LocalPort: 20128, Family: fw.IPv6, LocalAddr: "::"},
	}
	a.fw.traffic.ports, a.fw.traffic.portsAt = buildTrafficPortGroups(flows), time.Unix(2, 0)
	a.fwView().Filters["family"] = family
	a.fwOpenQuick(fw.Request{Kind: fw.Change, Origin: a.quickOriginsForGroup(a.fw.traffic.ports[0], guid)})
	d := a.fwQuickDraft()
	if d == nil {
		t.Fatal("未打开端口快捷配置")
	}
	return a, d
}

func TestFWAcceptQuickUDPAdvancedScope(t *testing.T) {
	a, d := qaPortQuickUDP(t, qaTrafficWifiGUID, fw.IPv4)
	parent := a.fwTop()
	if d.quickCanPreview(a) || parent.Dirty() {
		t.Fatal("未调整权限时不应预览或标记草稿已修改")
	}
	req, problem := a.quickAdvancedRequest(d)
	if problem != "" || len(req.Steps) != 1 || len(req.Origin) != 1 || req.Origin[0].InterfaceGUID != qaTrafficWifiGUID {
		t.Fatalf("未按选中接口和地址族生成草稿：%s %+v", problem, req)
	}
	r := req.Steps[0].After
	if r == nil || r.Enabled || r.Program != qaTrafficProgPath || r.Protocol != fw.UDP || r.Direction != fw.Inbound ||
		r.LocalPort != "20128" || r.LocalAddr != "10.0.0.5,10.0.0.9" || !slices.Equal(r.Interfaces, []string{qaTrafficWifiGUID}) {
		t.Fatalf("未选择调整项时扩大了原始范围：%+v", r)
	}
	a.switchQuickToAdvanced(d)
	ed := a.fw.rules.editor
	if ed == nil || !ed.advanced || ed.programAny || ed.localPortAny || ed.localAny || ed.protoLabel != "UDP" ||
		ed.localPortText != "20128" || ed.programText != qaTrafficProgPath || len(a.fw.dialogs) != 2 || a.fw.dialogs[0] != parent {
		t.Fatal("未直接进入受限高级编辑，或原快捷弹窗丢失")
	}
	a.fwPop()
	if a.fwTop() != parent || parent.Dirty() || d.closed {
		t.Fatal("无编辑返回后丢失了原快捷配置")
	}
	// 已编辑草稿的顺序、状态、标签和来源必须原样往返。
	r.Enabled = true
	req.Steps[0].ChangeTags = true
	req.Steps[0].TagsAfter = []fw.Tag{{Name: "测试标签"}}
	other := fw.CloneRule(*r)
	other.RemoteAddr = "192.0.2.45"
	req.Steps = append(req.Steps, fw.Step{ID: "source-two", Kind: fw.Create, After: &other})
	a.fwReturnToQuick(req)
	next, problem := a.quickAdvancedRequest(d)
	if problem != "" || !reflect.DeepEqual(req.Steps, next.Steps) || !reflect.DeepEqual(req.Origin, next.Origin) || !parent.Dirty() {
		t.Fatalf("高级草稿往返丢失条件：%q %+v", problem, next.Steps)
	}
}

func TestFWAcceptQuickDeleteOnlyStaysInPreview(t *testing.T) {
	a, d := qaPortQuickUDP(t, qaTrafficWifiGUID, fw.IPv4)
	r := qaTrafficRule("reset", "原允许规则", fw.UDP, "20128", fw.Any, fw.Allow, true)
	r.Program, r.LocalAddr, r.Interfaces = qaTrafficProgPath, "10.0.0.5", []string{qaTrafficWifiGUID}
	a.fw.policy.Rules = []fw.Rule{r}
	d.passthrough = []fw.Step{{ID: "reset", Kind: fw.Delete, Before: &r, ResetDefault: true}}
	d.passthroughSig = quickStepsFingerprint(d.passthrough)
	preview, advanced := d.quickButtonProblems(a)
	if preview != "" || advanced == "" {
		t.Fatalf("只有恢复默认步骤时应保留预览，停用规则编辑：%q / %q", preview, advanced)
	}
	if req, reason := a.quickAdvancedRequest(d); reason == "" || len(req.Steps) != 0 {
		t.Fatal("删除步骤被转换成了新的规则草稿")
	}
}

func TestFWAcceptQuickResetBoundScope(t *testing.T) {
	for _, tc := range []struct {
		name, family, local, remote string
		want                        bool
	}{
		{"单地址", fw.IPv4, "10.0.0.5", fw.Any, true},
		{"同族全在范围", fw.IPv4, "10.0.0.5/32,10.0.0.9", "192.0.2.5", true},
		{"仅 IPv6", fw.IPv6, "2001:db8:1::5/128", fw.Any, true},
		{"不同地址族", fw.IPv4, "2001:db8:1::5", fw.Any, false},
		{"另一网卡", fw.IPv4, "192.168.2.1", fw.Any, false},
		{"跨族共用", fw.IPv4, "10.0.0.5,2001:db8:1::5", fw.Any, false},
		{"双栈时也保留跨族规则", "", "10.0.0.5,2001:db8:1::5", fw.Any, false},
		{"来源跨族", fw.IPv4, "10.0.0.5", "192.0.2.5,2001:db8::2", false},
		{"通配地址", fw.IPv4, fw.Any, fw.Any, false},
		{"本地网段", fw.IPv4, "10.0.0.0/24", fw.Any, false},
		{"地址段含未绑定地址", fw.IPv4, "10.0.0.5-10.0.0.9", fw.Any, false},
		{"IPv6 全部地址", fw.IPv6, "::/0", fw.Any, false},
		{"不完整地址", fw.IPv4, "", fw.Any, false},
		{"无法解析的原生地址", fw.IPv4, "LocalSubnet", fw.Any, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, d := qaPortQuickUDP(t, qaTrafficWifiGUID, tc.family)
			r := qaTrafficRule("reset", "本机例外", fw.UDP, "20128", tc.remote, fw.Allow, true)
			r.Program, r.LocalAddr, r.Interfaces = qaTrafficProgPath, tc.local, []string{qaTrafficWifiGUID}
			a.fw.policy.Rules = []fw.Rule{r}
			d.rows[qaTrafficWifiGUID].mode = "恢复默认"
			steps, warnings := a.buildQuickSteps(d, true)
			if tc.want {
				if len(steps) != 1 || steps[0].Kind != fw.Delete || !steps[0].ResetDefault || steps[0].Before == nil ||
					steps[0].Before.Key() != r.Key() || d.quickPreviewBlocker(a) != "" {
					t.Fatalf("精确绑定的例外未进入预览：%+v %s", steps, d.quickPreviewBlocker(a))
				}
			} else if len(steps) != 0 || d.quickCanPreview(a) || !strings.Contains(strings.Join(warnings, ""), "保留") {
				t.Fatalf("范围不明的规则未保留或未提示：%+v %v", steps, warnings)
			}
		})
	}
}

func TestFWAcceptQuickResetExplicitAddressAndRestoredSteps(t *testing.T) {
	a, d := qaPortQuickUDP(t, qaTrafficWifiGUID, fw.IPv4)
	d.origin[0].LocalAddr = "10.0.0.5"
	r := qaTrafficRule("bound", "例外", fw.UDP, "20128", fw.Any, fw.Allow, true)
	r.Program, r.LocalAddr, r.Interfaces = qaTrafficProgPath, "10.0.0.5", []string{qaTrafficWifiGUID}
	other := fw.CloneRule(r)
	other.ID.Name, other.Instance, other.LocalAddr = "other", "inst-other", "10.0.0.9"
	shared := fw.CloneRule(r)
	shared.ID.Name, shared.Instance, shared.Interfaces = "shared", "inst-shared", []string{qaTrafficWifiGUID, qaTrafficVMGUID}
	multi := fw.CloneRule(r)
	multi.ID.Name, multi.Instance, multi.LocalPort = "multi", "inst-multi", "20128,20129"
	a.fw.policy.Rules = []fw.Rule{r, other, shared, multi}
	d.rows[qaTrafficWifiGUID].mode = "恢复默认"
	steps, warnings := a.buildQuickSteps(d, true)
	if len(steps) != 1 || steps[0].Before == nil || steps[0].Before.Key() != r.Key() || !strings.Contains(strings.Join(warnings, ""), "3 条") {
		t.Fatalf("只应撤销实际绑定上的单卡单端口例外：%+v %v", steps, warnings)
	}
	// 原始步骤、透传步骤和用户再次编辑后的行都必须复核删除范围。
	bad := fw.Step{ID: "outside", Kind: fw.Delete, ResetDefault: true, Before: &other}
	a.restoreQuickSteps(d, fw.Request{Steps: []fw.Step{bad}})
	if got, _ := a.buildQuickSteps(d, true); len(got) != 0 || d.quickCanPreview(a) {
		t.Fatal("直接恢复了越界的高级步骤")
	}
	d.onlySelected = true
	if got, _ := a.buildQuickSteps(d, true); len(got) != 0 || d.quickCanPreview(a) {
		t.Fatal("编辑后重新带入越界例外")
	}
	a.restoreQuickSteps(d, fw.Request{Steps: []fw.Step{bad, steps[0]}})
	d.returned = nil
	if got, _ := a.buildQuickSteps(d, true); len(got) != 0 || d.quickCanPreview(a) {
		t.Fatal("透传步骤包含未核实的删除")
	}
}

func TestFWAcceptQuickKeepSelectedOnly(t *testing.T) {
	a, d := qaPortQuickUDP(t, "", "")
	d.onlySelected = true
	if d.quickCanPreview(a) {
		t.Fatal("尚未勾选保留对象时误生成全部阻止步骤")
	}
	d.rows[qaTrafficWifiGUID].selected = true
	if blocker := d.quickPreviewBlocker(a); blocker != "" {
		t.Fatalf("明确勾选保留网卡后预览被禁用：%s", blocker)
	}
	steps, warnings := a.buildQuickSteps(d, true)
	if len(steps) != 2 || !strings.Contains(strings.Join(warnings, ""), "VMnet8") {
		t.Fatalf("未列出未勾选网卡的两个地址族：%+v %v", steps, warnings)
	}
	for _, st := range steps {
		if r := st.After; r == nil || r.Action != fw.Block || !r.Enabled || r.Program != qaTrafficProgPath ||
			!slices.Equal(r.Interfaces, []string{qaTrafficVMGUID}) || r.Protocol != fw.UDP || r.LocalPort != "20128" ||
			!slices.Contains([]string{"192.168.2.1", "2001:db8:2::1"}, r.LocalAddr) {
			t.Fatalf("保留对象受影响或阻断范围不正确：%+v", r)
		}
	}
	plan := fw.BuildChangePlan(context.Background(), d.request(steps, warnings), a.fw.policy, a.fw.tags, nil, nil, nil, false, "offline-keep-selected")
	if len(plan.Steps) != 2 || len(plan.Blockers) != 0 {
		t.Fatalf("双栈阻止步骤未形成有效计划：%v %+v", plan.Blockers, plan.Steps)
	}
	d.rows[qaTrafficVMGUID].selected = true
	if d.quickCanPreview(a) {
		t.Fatal("没有未勾选网卡时生成了无差异预览")
	}
}

func TestFWAcceptQuickSnapshotGuards(t *testing.T) {
	for name, mutate := range map[string]func(*firewallWorkspace){
		"策略版本缺失": func(s *firewallWorkspace) { s.policy.Version = "" },
		"策略已变化":  func(s *firewallWorkspace) { s.policy.Version = "changed" },
		"策略读取中":  func(s *firewallWorkspace) { s.reading = true },
		"标签版本缺失": func(s *firewallWorkspace) { s.tags.Version = "" },
		"标签错误":   func(s *firewallWorkspace) { s.tagErr = "读取失败" },
		"标签已变化":  func(s *firewallWorkspace) { s.tags.Version = "changed" },
		"持久目录失败": func(s *firewallWorkspace) { s.policy.Missing = []string{"PersistentStore 读取失败：测试"} },
		"进程退出":   func(s *firewallWorkspace) { s.traffic.ports = nil },
		"PID 复用": func(s *firewallWorkspace) { s.traffic.ports[0].Process.Started = time.Unix(3, 0) },
		"绑定变化":   func(s *firewallWorkspace) { s.traffic.ports[0].Bindings[0].Flow.LocalAddr = "10.0.0.9" },
		"网卡移除":   func(s *firewallWorkspace) { s.traffic.adapters = []fw.Adapter{} },
		"地址变化":   func(s *firewallWorkspace) { s.policy.Adapters[0].Addresses[0] = "10.0.0.123" },
		"读取失败":   func(s *firewallWorkspace) { s.traffic.portsMissing = []string{"UDP IPv4"} },
	} {
		t.Run(name, func(t *testing.T) {
			a, d := qaPortQuickUDP(t, qaTrafficWifiGUID, fw.IPv4)
			d.rows[qaTrafficWifiGUID].mode = "阻止"
			if problem := d.quickPreviewBlocker(a); problem != "" {
				t.Fatalf("有效草稿预览条件异常：%s", problem)
			}
			before := d.signature()
			mutate(&a.fw)
			if d.quickCanPreview(a) || a.fwQuickOriginProblem() == "" || d.signature() != before {
				t.Fatal("失效来源未拦截或覆盖了草稿")
			}
			if req, problem := a.quickAdvancedRequest(d); problem == "" || len(req.Steps) != 0 {
				t.Fatal("失效来源生成了新的高级步骤")
			}
		})
	}
}

func TestFWAcceptQuickNoticeLifetime(t *testing.T) {
	for _, notice := range []string{portQuickProgress, "其他操作已完成"} {
		a := qaTrafficApp()
		cancelled := false
		ts := &a.fw.traffic
		ts.quickCheckSeq = 17
		ts.quickCheckStop = func() { cancelled = true }
		a.fw.view.Notice = notice
		dlg := a.fwPush(fwDialog{Title: "新详情"})
		want := notice
		if notice == portQuickProgress {
			want = ""
		}
		if !cancelled || ts.quickCheckStop != nil || ts.quickCheckSeq == 17 || a.fwTop() != dlg || a.fw.view.Notice != want {
			t.Fatalf("复核通知未正确隔离：%q -> %q", notice, a.fw.view.Notice)
		}
	}
}
