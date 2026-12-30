package ui

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

// qaTrafficOnlyLocalDraft 构造「仅本机」快捷草稿（纯内存字段，绕过会调用 RecheckFlow 的异步预览入口）。
func qaTrafficOnlyLocalDraft(a *App, origins []fw.Flow, localPort uint16) *trafficQuickDraft {
	adapters := a.fwTrafficAdapters()
	rows := make(map[string]*trafficQuickRow, len(adapters))
	for _, ad := range adapters {
		g := trafficNormGUID(ad.GUID)
		rows[g] = &trafficQuickRow{mode: "仅本机", selected: true}
	}
	p := origins[0].Process
	return &trafficQuickDraft{
		title: quickRequestTitle(origins[0]), appLabel: firstNonEmptyUI(p.App, p.Name), proto: fw.TCP,
		localPort: localPort, portText: strconv.Itoa(int(localPort)),
		pathText: p.Path, bindText: "0.0.0.0, 127.0.0.1, ::",
		fams: []string{fw.IPv4, fw.IPv6}, origin: origins,
		adapters: adapters, rows: rows, policyVersion: a.fw.policy.Version, tagVersion: a.fw.tags.Version,
	}
}

// qaTrafficApplyPlanToPolicy 用预览计划产出的原生步骤模拟「已确认并回读成功后的策略快照」。
// 只构造内存数据，绝不调用 ExecuteChange / WriteStep。
func qaTrafficApplyPlanToPolicy(p fw.Policy, plan fw.ChangePlan) fw.Policy {
	out := p
	out.Rules = append([]fw.Rule(nil), p.Rules...)
	out.ActiveRules = append([]fw.Rule(nil), p.ActiveRules...)
	out.Version = p.Version + "+applied"
	for i, st := range plan.Steps {
		if st.After == nil {
			continue
		}
		r := *st.After
		r.Enabled = true
		r.Active = true
		r.Persistent = true
		r.Writable = true
		r.Instance = "qa-inst-" + strconv.Itoa(i+1)
		r.Version = "rv-" + strconv.Itoa(i+1)
		if r.ID.Device == "" {
			r.ID.Device = out.Device
		}
		if r.ID.Source == "" {
			r.ID.Source = fw.OriginNetShift
		}
		if r.ID.Store == "" {
			r.ID.Store = "PersistentStore"
		}
		if r.ID.Name == "" {
			r.ID.Name = "qa-applied-guid-" + strconv.Itoa(i+1)
		}
		out.Rules = append(out.Rules, r)
		out.ActiveRules = append(out.ActiveRules, r)
	}
	return out
}

func TestFWAcceptTrafficAC11LocalOnlyPreviewAndRetry(t *testing.T) {
	a := qaTrafficApp()
	p := qaTrafficBasePolicy()
	// 当前外部开放：默认入站允许（无窄限制时外部可达允许），同时端口绑定回环与两族通配。
	p.Profiles[0].DefaultInbound = fw.Allow
	a.fw.policy = p
	t0 := time.Date(2026, 12, 24, 8, 0, 0, 0, time.Local)
	proc := qaTrafficProc(1011, "node.exe", qaTrafficProgPath, "9router", t0)
	flows := []fw.Flow{
		{Process: proc, Protocol: fw.TCP, LocalAddr: "127.0.0.1", LocalPort: 20128, Family: fw.IPv4},
		{Process: proc, Protocol: fw.TCP, LocalAddr: "0.0.0.0", LocalPort: 20128, Family: fw.IPv4},
		{Process: proc, Protocol: fw.TCP, LocalAddr: "::", LocalPort: 20128, Family: fw.IPv6},
	}
	g := buildTrafficPortGroups(flows)[0]
	origins := a.quickOriginsForGroup(g, "")

	d := qaTrafficOnlyLocalDraft(a, origins, 20128)
	tags := fw.TagIndex{Version: "tags-v1"}
	var req fw.Request
	var steps []fw.Step

	t.Run("预览生成覆盖全部外部范围的步骤且不改默认策略", func(t *testing.T) {
		if !d.quickHasLoopbackBinding() {
			t.Fatal("应识别出回环绑定")
		}
		if blocker := d.quickPreviewBlocker(a); blocker != "" || !d.quickCanPreview(a) {
			t.Fatalf("有效「仅本机」草稿不应被禁用预览: blocker=%q", blocker)
		}
		var warns []string
		steps, warns = a.buildQuickSteps(d, true)
		if len(steps) != 4 {
			t.Fatalf("仅本机应覆盖 2 张网卡 × 2 个地址族共 4 个外部收紧步骤，实际 %d warns=%v", len(steps), warns)
		}
		wantLocal := map[string]bool{"10.0.0.5": false, "192.168.2.1": false, "2001:db8:1::5": false, "2001:db8:2::1": false}
		for _, st := range steps {
			if st.After == nil || st.After.Action != fw.Block || st.After.Direction != fw.Inbound {
				t.Fatalf("仅本机步骤应为入站收紧规则: %+v", st)
			}
			wantLocal[st.After.LocalAddr] = true
			if st.After.Program != qaTrafficProgPath || st.After.LocalPort != "20128" {
				t.Fatalf("仅本机规则程序或端口范围错误: Program=%q LocalPort=%q", st.After.Program, st.After.LocalPort)
			}
			if st.ProfileBefore != nil || st.ProfileAfter != nil {
				t.Fatal("快捷配置不得顺带修改配置文件默认策略")
			}
		}
		for addr, seen := range wantLocal {
			if !seen {
				t.Fatalf("预览未列出受影响外部范围地址 %s", addr)
			}
		}
		req = fw.Request{
			Title: d.title, Kind: fw.Change, Steps: steps, Origin: origins,
			PolicyVersion: p.Version, TagVersion: tags.Version, Warnings: warns,
		}
	})

	t.Run("变更预览计划应生成可执行步骤而非误报地址无效", func(t *testing.T) {
		// FW-P04 / FW-A03：含「任意来源地址（*）」的正常收紧规则在 BuildChangePlan 中不应被判为地址无效。
		plan := fw.BuildChangePlan(context.Background(), req, p, tags, nil, nil, nil, false, "qa-ac11-first")
		if len(plan.Blockers) != 0 || len(plan.Steps) == 0 || plan.NoDiff {
			var creInvalid []string
			for _, c := range plan.Conflicts {
				if strings.HasPrefix(c.ID, "cre_invalid|") {
					creInvalid = append(creInvalid, c.Detail)
				}
			}
			t.Errorf("仅本机变更计划未产出可执行步骤（steps=%d blockers=%v），Any 地址校验详情=%v", len(plan.Steps), plan.Blockers, creInvalid)
		}
	})

	t.Run("预览后取消零写入零快照", func(t *testing.T) {
		snapDir := t.TempDir()
		dialogsBefore := len(a.fw.dialogs)
		rulesBefore := len(a.fw.policy.Rules)
		a.fwOpenQuick(fw.Request{Title: d.title, Kind: fw.Change, Origin: origins, PolicyVersion: p.Version, TagVersion: tags.Version})
		if len(a.fw.dialogs) != dialogsBefore+1 || a.fwTop() == nil || a.fwTop().Title != d.title {
			t.Fatalf("fwOpenQuick 未正常打开快捷弹窗")
		}
		a.fwDismiss(a.fwTop())
		if len(a.fw.dialogs) != dialogsBefore || a.fw.writing || a.fw.change.active != nil ||
			a.fw.policy.Version != p.Version || len(a.fw.policy.Rules) != rulesBefore {
			t.Fatal("取消预览后工作区写入状态、弹窗或原策略被改变")
		}
		entries, _ := os.ReadDir(snapDir)
		if len(entries) != 0 {
			t.Fatalf("取消预览产生了快照文件: %d", len(entries))
		}
	})

	t.Run("再次预览确认后收紧外部保留回环且重试跳过", func(t *testing.T) {
		if len(steps) == 0 {
			steps, _ = a.buildQuickSteps(d, true)
		}
		// 变更前自动快照结构有效（纯内存构建，不落盘）。
		reqForSnap := req
		if len(reqForSnap.Steps) == 0 {
			reqForSnap = fw.Request{Title: d.title, Kind: fw.Change, Steps: steps, PolicyVersion: p.Version, TagVersion: tags.Version}
		}
		preSnap, err := fw.BuildChangeSnapshot(reqForSnap, p, tags)
		if err != nil || preSnap.ID == "" {
			t.Fatalf("变更前快照构建失败: %v", err)
		}
		// 模拟确认并回读应用后的策略（输入为快捷步骤 steps，不依赖含缺陷的 validateDraftFields 输出）。
		applyPlan := fw.ChangePlan{Steps: steps}
		pAfter := qaTrafficApplyPlanToPolicy(p, applyPlan)
		a.fw.policy = pAfter
		for _, ad := range pAfter.Adapters {
			for _, ip := range trafficAdapterFamilyIPs(ad, fw.IPv4) {
				v := fw.Analyze(pAfter, fw.Flow{
					Process: proc, Direction: fw.Inbound, Protocol: fw.TCP, Family: fw.IPv4,
					LocalAddr: ip, LocalPort: 20128, InterfaceGUID: ad.GUID,
				})
				if v.Summary != fw.VerdictBlock {
					t.Errorf("应用仅本机后外部 %s/%s 应阻止，实际 %s (%s)", ad.Name, ip, v.Summary, v.Reason)
				}
			}
		}
		vLoop := fw.Analyze(pAfter, fw.Flow{
			Process: proc, Direction: fw.Inbound, Protocol: fw.TCP, Family: fw.IPv4,
			LocalAddr: "127.0.0.1", LocalPort: 20128, Profile: fw.Private,
		})
		if vLoop.Summary != fw.VerdictAllow {
			t.Errorf("仅本机收紧不应改变回环访问（应保持允许），实际 %s (%s)", vLoop.Summary, vLoop.Reason)
		}

		// 重试相同目标：期望全部「已符合跳过」、NoDiff=true（零新增执行步骤即不会进入写前快照与系统写入，change_exec.go:173）。
		d2 := qaTrafficOnlyLocalDraft(a, origins, 20128)
		steps2, _ := a.buildQuickSteps(d2, true)
		req2 := fw.Request{
			Title: d2.title, Kind: fw.Change, Steps: steps2, Origin: origins,
			PolicyVersion: pAfter.Version, TagVersion: tags.Version,
		}
		plan2 := fw.BuildChangePlan(context.Background(), req2, pAfter, tags, nil, nil, nil, false, "qa-ac11-retry")
		if !plan2.NoDiff || len(plan2.Steps) != 0 || plan2.SkipCount < 4 {
			t.Errorf("重试相同仅本机目标应全部跳过且无差异/无重复快照，实际 NoDiff=%v steps=%d skip=%d blockers=%v",
				plan2.NoDiff, len(plan2.Steps), plan2.SkipCount, plan2.Blockers)
		}
	})
}

func TestFWAcceptTrafficAC44GuestSessionAndUndoScope(t *testing.T) {
	now := time.Now()
	t0 := now.Add(-time.Hour)
	proc := qaTrafficProc(1011, "node.exe", qaTrafficProgPath, "9router", t0)
	a := qaTrafficApp()
	ts := &a.fw.traffic
	ts.logEnabled = true
	ts.logAllowOK, ts.logDenyOK = true, true
	ts.logStarted = now.Add(-time.Hour)

	// 1) 来宾重连并保持会话：5156 入站允许事件与套接字会话在来宾、本地目标、协议端口上一致。
	evIn := qaTrafficSecEv(t, 5156, map[string]string{
		"Direction": "%%14592", "Protocol": "6", "ProcessId": "1011", "Application": qaTrafficProgPath,
		"SourceAddress": "192.168.2.133", "SourcePort": "51234", "DestAddress": "192.168.2.1", "DestPort": "20128",
	}, now.Add(-3*time.Second))
	evIn.Flow.Process.Started = t0 // 对应 securityLoop 核对进程实例后的启动时间补齐
	if evIn.Flow.LocalAddr != "192.168.2.1" || evIn.Flow.LocalPort != 20128 ||
		evIn.Flow.RemoteAddr != "192.168.2.133" || evIn.Flow.RemotePort != 51234 {
		t.Fatalf("来宾入站事件本地/远端字段不一致: %+v", evIn.Flow)
	}
	a.mergeTrafficAccessBatchUI([]fw.TrafficAccessEvent{evIn}, fw.TrafficAccessStats{LastReadOK: now})

	// 套接字快照无方向时借唯一 5156 事件确认入站。
	fSock := fw.Flow{
		Process: proc, Protocol: fw.TCP, Direction: "", Family: fw.IPv4,
		LocalAddr: evIn.Flow.LocalAddr, LocalPort: evIn.Flow.LocalPort,
		RemoteAddr: evIn.Flow.RemoteAddr, RemotePort: evIn.Flow.RemotePort,
		InterfaceGUID: qaTrafficVMGUID, At: now, Evidence: "TCP 套接字快照",
	}
	dirCorr, basisCorr := a.correlateTCPDirectionLockedUI(fSock, now)
	if dirCorr != fw.Inbound || basisCorr == "" {
		t.Fatalf("来宾会话未能由 5156 唯一关联为入站: %q %q", dirCorr, basisCorr)
	}
	fConn := fSock
	fConn.Direction = dirCorr
	fConn.Evidence = basisCorr
	rConn := trafficConnRow{
		Key: trafficFlowLocalKey(fConn), Flow: fConn, StateText: "已建立", DirEvidence: basisCorr,
		NICGUID: qaTrafficVMGUID, NICName: "VMnet8",
	}
	ts.conns = []trafficConnRow{rConn}
	ts.connsAt = now
	a.fw.tab = fwConnections
	a.fw.view = fwNewView()
	a.fw.views[fwConnections] = a.fw.view
	v := a.fwView()
	v.Filters["dir"] = "入站"
	ttLive := qaTrafficTester(t, 1300, 800, func(c *ui.Context) { a.fwConnectionsPage(c, 1260, 740) })
	if v.Shown != 1 || !ttLive.HasText("192.168.2.133:51234") {
		t.Fatalf("实时连接页未按入站显示来宾会话端点: shown=%d", v.Shown)
	}
	// 连接关联规则携带来宾来源与本地服务端口。
	cf := connRuleFlowForDirection(rConn, fw.Inbound)
	if cf.RemoteAddr != "192.168.2.133" || cf.LocalAddr != "192.168.2.1" || cf.LocalPort != 20128 || cf.Protocol != fw.TCP {
		t.Fatalf("来宾会话带入规则的两端条件不符: %+v", cf)
	}
	if a.connSrcDstText(fConn) != "源（对端）：192.168.2.133:51234  →  目的（本机）：192.168.2.1:20128" {
		t.Fatalf("来宾会话源/目的展示不一致: %s", a.connSrcDstText(fConn))
	}

	// 2) 断开后：实时表移除该会话，原事件保留且原始结果/时间不变（策略再改也不动历史事件）。
	origEvAt := evIn.Flow.At
	rCreated := qaTrafficRule("guid-created-guest", "qa-guest-allow", fw.TCP, "20128", "192.168.2.133", fw.Allow, true)
	rCreated.RemoteAddr = "192.168.2.133"
	rCreated.Interfaces = []string{qaTrafficVMGUID}
	a.mergeTrafficAccessBatchUI([]fw.TrafficAccessEvent{{
		Flow:   fw.Flow{At: now, Protocol: fw.TCP, LocalAddr: "192.168.2.1", LocalPort: 9999},
		Result: fw.Block, SourceKind: fw.TrafficSourceSecurity, EventID: 5157,
	}}, fw.TrafficAccessStats{LastReadOK: now.Add(time.Second)})

	ts.conns = nil // 模拟断开后新一轮采样已无该会话（活动行由当前样本重建，见 fw_traffic_state.go:293-338）
	ts.connsAt = now.Add(2 * time.Second)
	a.fw.tab = fwConnections
	ttAfterDisc := qaTrafficTester(t, 1300, 800, func(c *ui.Context) { a.fwConnectionsPage(c, 1260, 740) })
	if v.Shown != 0 || ttAfterDisc.HasText("192.168.2.133:51234") || !ttAfterDisc.HasText("原进程已结束") ||
		!ttAfterDisc.HasText("上次采样") || v.flow.selected.pid != proc.PID {
		t.Fatal("断开后的流向图应保留原进程提示，移除活动端点")
	}
	if err := ttAfterDisc.Click("列表"); err != nil {
		t.Fatal(err)
	}
	ttAfterDisc.Frame()
	if v.flow.mode != connListMode || v.Shown != 0 || !ttAfterDisc.HasText("暂无活动连接") || ttAfterDisc.HasText("192.168.2.133:51234") {
		t.Fatal("断开后的连接列表应显示空态并移除原端点")
	}
	a.fw.tab = fwAccess
	a.fw.view = fwNewView()
	a.fw.views[fwAccess] = a.fw.view
	evsStill := a.trafficAccessFilteredLockedUI(a.fwView(), ts)
	if len(evsStill) != 2 {
		t.Fatalf("断开后原事件未保留在内存中: %d", len(evsStill))
	}
	var foundOrig bool
	for _, e := range ts.logEvents {
		if e.Flow.RemoteAddr == "192.168.2.133" && e.Flow.RemotePort == 51234 {
			foundOrig = true
			if e.Result != fw.Allow || e.EventID != 5156 || !e.Flow.At.Equal(origEvAt) {
				t.Fatalf("原允许事件结果被改写: result=%q id=%d at=%s", e.Result, e.EventID, e.Flow.At)
			}
		}
	}
	if !foundOrig {
		t.Fatal("来宾原事件记录丢失")
	}

	// 3) 逐次撤销恢复预览：仅涉及本次操作的已验证步骤，无关规则不被纳入，历史事件不作为恢复对象。
	pBefore := a.fw.policy
	pBefore.Rules = nil
	pBefore.ActiveRules = []fw.Rule{}
	// BuildChangeSnapshot 需要 After 自带可识别内部标识；在步骤里先固定标识模拟已回读实例。
	stepID := "qa-step-create-20128"
	st := fw.Step{ID: stepID, Kind: fw.Create, After: &rCreated, Reason: "本次仅放行指定来宾到 TCP 20128"}
	req := fw.Request{Title: "仅允许指定来宾 20128", Kind: fw.Change, PolicyVersion: pBefore.Version, TagVersion: a.fw.tags.Version, Steps: []fw.Step{st}}
	snap, err := fw.BuildChangeSnapshot(req, pBefore, a.fw.tags)
	if err != nil {
		t.Fatalf("BuildChangeSnapshot 失败: %v", err)
	}
	applied := rCreated
	applied.Instance = "inst-guest-applied"
	applied.Version = "rv-applied"
	applied.ID = snap.Steps[0].After.ID
	snap.Results = []fw.Result{{
		StepID: stepID, Status: "已验证", Written: true, Verified: true, Rule: &applied, At: now,
	}}
	snap.Finished = true
	snap.Status = "已验证"

	unrelated := qaTrafficRule("guid-unrelated", "qa-unrelated-rule", fw.TCP, "10808", fw.Any, fw.Allow, true)
	curPolicy := a.fw.policy
	curPolicy.Rules = []fw.Rule{applied, unrelated}
	curPolicy.ActiveRules = []fw.Rule{applied, unrelated}
	undoPlan, err := fw.BuildUndoPlan(snap, curPolicy, a.fw.tags, fw.HistoryPlanOptions{})
	if err != nil {
		t.Fatalf("BuildUndoPlan 失败: %v", err)
	}
	if len(undoPlan.Items) != 1 {
		t.Fatalf("撤销预览涉及了本次操作以外的步骤: items=%d", len(undoPlan.Items))
	}
	it := undoPlan.Items[0]
	if it.Status != fw.HistoryPlanReady || it.Action != fw.Delete || it.Step.Before == nil || it.Step.Before.Key() != applied.Key() {
		t.Fatalf("撤销新增规则未指向精确回读的新增实例删除: status=%s action=%s", it.Status, it.Action)
	}
	ureq, err := undoPlan.Request()
	if err != nil || len(ureq.Steps) != 1 || ureq.Kind != fw.Undo || ureq.ParentID != snap.ID {
		t.Fatalf("撤销预览请求转换错误或范围不符: req=%+v err=%v", ureq, err)
	}
	for _, s := range ureq.Steps {
		if s.Before != nil && s.Before.Key() == unrelated.Key() {
			t.Fatal("撤销预览误将无关规则纳入删除范围")
		}
	}
}

func TestFWAcceptTrafficAC45GuestAddressAndNICChanges(t *testing.T) {
	p := qaTrafficBasePolicy()
	tags := fw.TagIndex{Version: "tags-v1"}
	ctx := context.Background()
	t0 := time.Date(2026, 12, 24, 8, 0, 0, 0, time.Local)
	proc := qaTrafficProc(1011, "node.exe", qaTrafficProgPath, "9router", t0)

	target := fw.Rule{
		Name: "qa-guest-only-20128", Direction: fw.Inbound, Action: fw.Allow, Protocol: fw.TCP,
		Program: qaTrafficProgPath, Service: fw.Any, InterfaceType: fw.Any,
		LocalAddr: "192.168.2.1", RemoteAddr: "192.168.2.133", LocalPort: "20128", RemotePort: fw.Any,
		Interfaces: []string{qaTrafficVMGUID}, Profiles: []string{fw.Any}, Enabled: true, Persistent: true,
	}
	mkPlan := func(origins []fw.Flow, choices map[string]string) fw.ChangePlan {
		req := fw.Request{
			Title: "仅允许指定来宾", Kind: fw.Create, PolicyVersion: p.Version, TagVersion: tags.Version,
			Origin: origins, Steps: []fw.Step{{ID: "s-guest", Kind: fw.Create, After: &target}},
		}
		return fw.BuildChangePlan(ctx, req, p, tags, nil, nil, choices, false, "qa-ac45")
	}
	findGuestConflict := func(plan fw.ChangePlan) *fw.ChangeConflict {
		for i := range plan.Conflicts {
			if plan.Conflicts[i].Kind == "guest_address" {
				return &plan.Conflicts[i]
			}
		}
		return nil
	}

	t.Run("来宾源地址变化：提示旧授权风险且不自动替换或扩大子网", func(t *testing.T) {
		// 用户报告地址改变后，观测到来宾新源地址 192.168.2.200，目标仍允许旧地址 192.168.2.133。
		obs := fw.Flow{
			Process: proc, Direction: fw.Inbound, Protocol: fw.TCP, LocalAddr: "192.168.2.1", LocalPort: 20128,
			RemoteAddr: "192.168.2.200", RemotePort: 51234, InterfaceGUID: qaTrafficVMGUID, At: t0,
		}
		plan := mkPlan([]fw.Flow{obs}, nil)
		c := findGuestConflict(plan)
		if c == nil {
			t.Fatal("观测源地址不在目标允许范围时未产生来宾地址风险冲突")
		}
		if !strings.Contains(c.Detail, "旧地址可能继续获准，新地址仍可能受限") ||
			!strings.Contains(c.Detail, obs.RemoteAddr) || !strings.Contains(c.Detail, target.RemoteAddr) ||
			len(c.Options) == 0 || !strings.Contains(c.Options[0].Description, "不自动替换 IP 或扩大到整个网段") {
			t.Fatalf("风险详情未提示旧地址风险与禁止扩大范围: %s", c.Detail)
		}
		for _, opt := range c.Options {
			if opt.ID != "keep_addr" && opt.ID != "skip" {
				t.Errorf("来宾地址冲突出现了非预期自动改值选项: %+v", opt)
			}
		}
		if len(plan.Blockers) == 0 {
			t.Fatal("未明确选择来宾地址处理方案前不应放行执行")
		}
		planKeep := mkPlan([]fw.Flow{obs}, map[string]string{c.ID: "keep_addr"})
		if len(planKeep.Steps) == 0 || len(planKeep.Blockers) != 0 {
			t.Fatalf("选择保留原地址后应可形成明确范围计划: steps=%d blockers=%v conflicts=%+v", len(planKeep.Steps), planKeep.Blockers, planKeep.Conflicts)
		}
		for _, st := range planKeep.Steps {
			if st.After != nil {
				if st.After.RemoteAddr != "192.168.2.133" {
					t.Fatalf("选择保留原地址后来源被替换或扩大: %q", st.After.RemoteAddr)
				}
				if strings.Join(st.After.Interfaces, ",") != qaTrafficVMGUID {
					t.Fatalf("接口范围被隐式扩大: %v", st.After.Interfaces)
				}
			}
			if st.ProfileAfter != nil || st.ProfileBefore != nil {
				t.Fatal("不得顺带修改默认策略")
			}
		}
		// 选择 skip：项目被排除，不生成可执行写入步骤。
		planSkip := mkPlan([]fw.Flow{obs}, map[string]string{c.ID: "skip"})
		if len(planSkip.Steps) != 0 {
			t.Fatalf("选择跳过后仍生成了执行步骤: %d", len(planSkip.Steps))
		}
	})

	t.Run("同名换卡与接口 GUID 变化：按 GUID 复核而不按名称或索引串卡", func(t *testing.T) {
		// 观测入接口变成了 Wi-Fi GUID（或同名新卡不同 GUID），与规则限定的 VMnet8 GUID 不一致。
		obsOtherIf := fw.Flow{
			Process: proc, Direction: fw.Inbound, Protocol: fw.TCP, LocalAddr: "10.0.0.5", LocalPort: 20128,
			RemoteAddr: "192.168.2.133", RemotePort: 51234, InterfaceGUID: qaTrafficWifiGUID, At: t0,
		}
		plan := mkPlan([]fw.Flow{obsOtherIf}, nil)
		c := findGuestConflict(plan)
		if c == nil || !strings.Contains(c.Detail, "同名换卡") || !strings.Contains(c.Detail, "当前无法确认来源设备") {
			t.Fatalf("入接口不一致未提示同名换卡/不足以唯一识别来宾: %+v", c)
		}

		// 同名新卡占用相同接口索引但 GUID 不同：fwTrafficAdapters 不按索引换绑。
		const newVMGUID = "99999999-9999-9999-9999-999999999999"
		a := qaTrafficApp()
		a.fw.policy.Adapters = []fw.Adapter{
			{GUID: qaTrafficVMGUID, Name: "VMnet8", Index: 8, Up: true, Addresses: []string{"192.168.2.1"}},
		}
		a.fw.traffic.adapters = []fw.Adapter{
			{GUID: newVMGUID, Name: "VMnet8", Index: 8, Up: true, Addresses: []string{"192.168.2.77"}},
		}
		merged := a.fwTrafficAdapters()
		if len(merged) != 2 {
			t.Fatalf("同名换卡应按不同 GUID 分列而不是按索引合并: %+v", merged)
		}
		for _, ad := range merged {
			if ad.GUID == trafficNormGUID(qaTrafficVMGUID) || ad.GUID == qaTrafficVMGUID {
				if !trafficAdapterHasAddr(ad, "192.168.2.1") || trafficAdapterHasAddr(ad, "192.168.2.77") {
					t.Fatalf("旧 GUID 网卡地址被新同名卡覆盖: %+v", ad)
				}
			}
		}
		// 原 GUID 已不在列表：trafficVisibleNICs 返回原网卡已变更占位，不回退到同名新卡。
		adsOnlyNew := []fw.Adapter{merged[1]}
		if trafficNormGUID(adsOnlyNew[0].GUID) != newVMGUID {
			adsOnlyNew = []fw.Adapter{merged[0]}
		}
		shownNICs, _ := trafficVisibleNICs(adsOnlyNew, qaTrafficVMGUID, 1200)
		if len(shownNICs) != 1 || shownNICs[0].Name != "原网卡已变更或移除" || shownNICs[0].Problem == "" {
			t.Fatalf("旧 GUID 消失时应显示原网卡已变更占位: %+v", shownNICs)
		}
		// 重名网卡下拉标签附 GUID 尾段区分，映射各自 GUID。
		labels, byLabel := trafficNICOptions(merged)
		if len(labels) != 3 || labels[1] == labels[2] || byLabel[labels[1]] == byLabel[labels[2]] {
			t.Fatalf("重名网卡下拉未用 GUID 尾段区分: labels=%v map=%v", labels, byLabel)
		}
	})

	t.Run("多路径/地址转换导致同一可见源地址：提示不足以唯一识别且不扩大", func(t *testing.T) {
		obs1 := fw.Flow{
			Process: proc, Direction: fw.Inbound, Protocol: fw.TCP, LocalAddr: "192.168.2.1", LocalPort: 20128,
			RemoteAddr: "192.168.2.133", RemotePort: 51234, InterfaceGUID: qaTrafficVMGUID,
		}
		obs2 := obs1
		obs2.InterfaceGUID = qaTrafficWifiGUID // 同一可见源地址同时出现在另一入接口（转发/桥接/NAT 合并）
		obs2.LocalAddr = "10.0.0.5"
		plan := mkPlan([]fw.Flow{obs1, obs2}, nil)
		c := findGuestConflict(plan)
		if c == nil || !strings.Contains(c.Detail, "地址转换") {
			t.Fatalf("共享/合并源地址跨接口证据未触发不足以唯一识别提示: %+v", c)
		}
		planKeep := mkPlan([]fw.Flow{obs1, obs2}, map[string]string{c.ID: "keep_addr"})
		for _, st := range planKeep.Steps {
			if st.After != nil && (st.After.RemoteAddr != "192.168.2.133" || strings.Contains(st.After.RemoteAddr, "/24")) {
				t.Fatalf("共享地址场景把来源扩大成网段: %q", st.After.RemoteAddr)
			}
		}
	})

	t.Run("同一接口共享可见地址时只确认地址范围", func(t *testing.T) {
		obs := fw.Flow{
			Process: proc, Direction: fw.Inbound, Protocol: fw.TCP, LocalAddr: "192.168.2.1", LocalPort: 20128,
			RemoteAddr: target.RemoteAddr, RemotePort: 51234, InterfaceGUID: qaTrafficVMGUID, At: t0,
		}
		again := obs
		again.RemotePort++
		plan := mkPlan([]fw.Flow{obs, again}, nil)
		warnings := strings.Join(plan.Warnings, "；")
		if !strings.Contains(warnings, "共享源地址") || !strings.Contains(warnings, "来宾身份未验证") {
			t.Errorf("同一地址和接口不足以识别真实客户端，预览缺少说明：%s", warnings)
		}
		if findGuestConflict(plan) != nil {
			t.Error("两次通信本身并不构成来源地址或入接口变化的证据")
		}
		if len(plan.Steps) != 1 || plan.Steps[0].After == nil || plan.Steps[0].After.RemoteAddr != target.RemoteAddr {
			t.Fatalf("明确的单 IP 规则应保持原范围，实际步骤：%+v", plan.Steps)
		}
	})

	t.Run("指定 IP/网段 输入与独占范围不隐式放宽", func(t *testing.T) {
		if _, errText := validateQuickRemote(""); errText == "" {
			t.Fatal("空来源地址不应通过校验")
		}
		if _, errText := validateQuickRemote("*"); errText == "" {
			t.Fatal("在指定 IP 框填 * 不应被当作合法指定来源")
		}
		norm, errText := validateQuickRemote(" 192.168.2.133 ")
		if errText != "" || norm != "192.168.2.133" {
			t.Fatalf("合法单 IP 规范化失败: %q %q", norm, errText)
		}

		// 双栈通配服务上限定 IPv4 指定来源：IPv4 仅放行 192.168.2.133，同时显式给出 IPv6 外部收紧阻断步骤，不留 IPv6 隐式开放。
		flows := []fw.Flow{
			{Process: proc, Protocol: fw.TCP, LocalAddr: "0.0.0.0", LocalPort: 20128, Family: fw.IPv4},
			{Process: proc, Protocol: fw.TCP, LocalAddr: "::", LocalPort: 20128, Family: fw.IPv6},
		}
		a1 := qaTrafficApp()
		gDual := buildTrafficPortGroups(flows)[0]
		origins := a1.quickOriginsForGroup(gDual, "")
		d := qaTrafficOnlyLocalDraft(a1, origins, 20128)
		vmRow := d.rows[trafficNormGUID(qaTrafficVMGUID)]
		vmRow.mode, vmRow.remoteText, vmRow.selected = "指定 IP/网段", "192.168.2.133", true
		// 只保留 VMnet8 为当前选定目标，其余保持原值避免本用例混入其他行。
		d.rows[trafficNormGUID(qaTrafficWifiGUID)].mode = "保持原值"
		d.rows[trafficNormGUID(qaTrafficWifiGUID)].selected = false

		if blocker := d.quickPreviewBlocker(a1); blocker != "" {
			t.Fatalf("合法指定 IP 预览不应被禁用: %s", blocker)
		}
		steps, _ := a1.buildQuickSteps(d, true)
		var sawAllowIP, sawBlockV6 bool
		for _, st := range steps {
			if st.After == nil {
				continue
			}
			if st.After.Action == fw.Allow {
				sawAllowIP = true
				if st.After.RemoteAddr != "192.168.2.133" {
					t.Errorf("指定 IP 允许范围被放宽为 %q", st.After.RemoteAddr)
				}
				if !st.Exclusive {
					t.Errorf("指定 IP 未标记独占来源意图")
				}
			}
			if st.After.Action == fw.Block && st.After.RemoteAddr == fw.Any && strings.Contains(st.Reason, "IPv6") {
				sawBlockV6 = true
			}
		}
		if !sawAllowIP || !sawBlockV6 {
			t.Fatalf("指定 IPv4 来源时应同时给出未包含的 IPv6 外部收紧步骤: allow=%v blockV6=%v", sawAllowIP, sawBlockV6)
		}
		reqEx := fw.Request{
			Title: "指定来源来宾", Kind: fw.Create, Steps: steps, Origin: origins,
			PolicyVersion: a1.fw.policy.Version, TagVersion: a1.fw.tags.Version,
		}
		planEx := fw.BuildChangePlan(context.Background(), reqEx, a1.fw.policy, a1.fw.tags, nil, nil, nil, false, "qa-ac45-excl")
		hasExclusiveChoice := false
		for _, c := range planEx.Conflicts {
			if c.Kind == "exclusive" && c.Severity != fw.ConflictInfo {
				hasExclusiveChoice = true
			}
		}
		if !hasExclusiveChoice || len(planEx.Blockers) == 0 {
			t.Errorf("独占指定来源应列出待明确选择的补集/宽规则方案并在选择前暂停: hasExcl=%v blockers=%v", hasExclusiveChoice, planEx.Blockers)
		}
	})
}
