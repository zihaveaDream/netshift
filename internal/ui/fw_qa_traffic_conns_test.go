package ui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

func TestFWAcceptTrafficAC12DirectionAndUnknownFilter(t *testing.T) {
	now := time.Now()
	t0 := now.Add(-time.Hour)
	proc := qaTrafficProc(1011, "node.exe", qaTrafficProgPath, "9router", t0)
	procOther := qaTrafficProc(2022, "other.exe", qaTrafficOtherPth, "", t0)

	fIn := fw.Flow{
		Process: proc, Protocol: fw.TCP, Direction: fw.Inbound, Family: fw.IPv4,
		LocalAddr: "192.168.2.1", LocalPort: 20128, RemoteAddr: "192.168.2.133", RemotePort: 51000,
		InterfaceGUID: qaTrafficVMGUID, At: now, Evidence: "套接字方向字段/证据：入站",
	}
	fSnap := fw.Flow{
		Process: procOther, Protocol: fw.TCP, Direction: "", Family: fw.IPv4,
		LocalAddr: "192.168.2.1", LocalPort: 65000, RemoteAddr: "10.0.0.5", RemotePort: 80,
		At: now, Evidence: "IP Helper 套接字快照（无方向）",
	}

	// 1) 日志关闭：即使内存里恰好有 5156 记录，方向关联也不启用，查看连接页不会开启日志。
	a := qaTrafficApp()
	ts := &a.fw.traffic
	ts.logEnabled = false
	matchEv := func(at time.Time, dir string) fw.TrafficAccessEvent {
		return fw.TrafficAccessEvent{
			Flow: fw.Flow{
				Process: fSnap.Process, Protocol: fw.TCP, Direction: dir, At: at,
				LocalAddr: "192.168.2.1", LocalPort: 65000, RemoteAddr: "10.0.0.5", RemotePort: 80,
			},
			Result: fw.Allow, SourceKind: fw.TrafficSourceSecurity, EventID: 5156,
		}
	}
	ts.logEvents = []fw.TrafficAccessEvent{matchEv(now.Add(-time.Second), fw.Inbound)}
	dCorr, basis := a.correlateTCPDirectionLockedUI(fSnap, now)
	if dCorr != "" || basis != "" {
		t.Fatalf("日志关闭时不应借 5156 关联方向: dir=%q basis=%q", dCorr, basis)
	}

	// 2) 本地/远端视角与源→目的顺序（入站：对端→本机；出站：本机→对端；未知：不排列本地/远端归属）。
	inTxt := a.connSrcDstText(fIn)
	if !strings.Contains(inTxt, "源（对端）：192.168.2.133:51000") || !strings.Contains(inTxt, "目的（本机）：192.168.2.1:20128") {
		t.Fatalf("入站源/目的端点顺序错误: %q", inTxt)
	}
	fOut := fIn
	fOut.Direction = fw.Outbound
	fOut.LocalPort, fOut.RemotePort = 54321, 443
	outTxt := a.connSrcDstText(fOut)
	if !strings.Contains(outTxt, "源（本机）：192.168.2.1:54321") || !strings.Contains(outTxt, "目的（对端）：192.168.2.133:443") {
		t.Fatalf("出站源/目的端点顺序错误: %q", outTxt)
	}
	unkTxt := a.connSrcDstText(fSnap)
	if !strings.Contains(unkTxt, "方向未知") || strings.Contains(unkTxt, "源（对端）") ||
		!strings.Contains(unkTxt, fw.FormatTrafficEndpoint("192.168.2.1", 65000)) {
		t.Fatalf("未知方向不应臆造源目的顺序或丢失端点: %q", unkTxt)
	}
	// 即使本机端口大、对端端口小（65000 -> 80）也不得按端口大小推断为出站。
	if fSnap.Direction != "" || trafficDirLabel(fSnap.Direction) != "未知" {
		t.Fatal("未知方向被按端口大小推断")
	}

	// 3) 连接页「未知」方向筛选：仅显示无明确方向证据的会话，且未开启日志。
	rIn := trafficConnRow{Key: "r-in", Flow: fIn, DirEvidence: fIn.Evidence, NICGUID: qaTrafficVMGUID, NICName: "VMnet8"}
	rSnap := trafficConnRow{Key: "r-snap", Flow: fSnap, DirEvidence: fSnap.Evidence, NICName: "VMnet8"}
	ts.conns = []trafficConnRow{rIn, rSnap}
	ts.connsAt = now
	v := a.fwView()
	v.Filters["dir"] = "未知"
	tt := qaTrafficTester(t, 1300, 800, func(c *ui.Context) { a.fwConnectionsPage(c, 1260, 740) })
	if v.Shown != 1 || !tt.HasText("other.exe") || tt.HasText("9router") {
		t.Fatalf("方向=未知 筛选结果错误: shown=%d", v.Shown)
	}
	if ts.logEnabled || ts.logMon != nil {
		t.Fatal("查看实时连接页开启了访问日志")
	}

	// 4) 开启日志后的唯一 5156 关联：证据一致且唯一才给方向；多条冲突或 PID 实例不符保持未知。
	ts.logEnabled = true
	ts.logEvents = []fw.TrafficAccessEvent{matchEv(now.Add(-time.Second), fw.Inbound)}
	d1, b1 := a.correlateTCPDirectionLockedUI(fSnap, now)
	if d1 != fw.Inbound || !strings.Contains(b1, "唯一关联") {
		t.Fatalf("唯一 5156 事件关联未给出方向与依据: %q %q", d1, b1)
	}
	ts.logEvents = append(ts.logEvents, matchEv(now.Add(-2*time.Second), fw.Outbound))
	d2, b2 := a.correlateTCPDirectionLockedUI(fSnap, now)
	if d2 != "" || !strings.Contains(b2, "多条") {
		t.Fatalf("多条冲突方向证据不应给出确定方向: %q %q", d2, b2)
	}
	ts.logEvents = []fw.TrafficAccessEvent{matchEv(now.Add(-time.Second), fw.Inbound)}
	fOtherInstance := fSnap
	fOtherInstance.Process.Started = t0.Add(time.Minute) // 同 PID 新进程实例
	if d3, _ := a.correlateTCPDirectionLockedUI(fOtherInstance, now); d3 != "" {
		t.Fatal("PID 复用/实例不符时仍关联了方向")
	}
	// 超过 5 分钟的旧事件不得作为当前快照方向依据。
	ts.logEvents = []fw.TrafficAccessEvent{matchEv(now.Add(-6*time.Minute), fw.Inbound)}
	if d4, _ := a.correlateTCPDirectionLockedUI(fSnap, now); d4 != "" {
		t.Fatal("过期 5156 事件被用于当前会话方向推断")
	}

	// 5) 网卡来源标注：仅有 InterfaceGUID 明确标识时不应标成「按地址推断」；仅按本地地址匹配时才标；多路径返回未知。
	ads := a.fwTrafficAdapters()
	fWithGUID := fw.Flow{LocalAddr: "192.168.2.1", InterfaceGUID: qaTrafficVMGUID}
	guid, name, byAddr := a.trafficResolveFlowNIC(fWithGUID, ads)
	if guid != trafficNormGUID(qaTrafficVMGUID) || name != "VMnet8" || byAddr {
		t.Errorf("显式 InterfaceGUID 命中网卡却被标为按地址推断（来源误判）: guid=%s name=%s byAddr=%v", guid, name, byAddr)
	}
	inferred := fWithGUID
	inferred.InterfaceInferred = true
	if got, _, byIP := a.trafficResolveFlowNIC(inferred, ads); got != guid || !byIP {
		t.Errorf("采集阶段按本地地址补充的 GUID 必须保留推断标记：guid=%s byIP=%v", got, byIP)
	}
	replaced := fWithGUID
	replaced.InterfaceGUID = "00000000-9999-9999-9999-999999999999"
	if got, _, _ := a.trafficResolveFlowNIC(replaced, ads); got != "" {
		t.Errorf("原 GUID 消失后不应按同地址重新绑定：%s", got)
	}
	// 显式 InterfaceGUID 渲染到连接行也不应出现「按地址推断」。
	rByGUID := trafficConnRow{
		Key: "r-guid", Flow: fIn, NICGUID: guid, NICName: name, NICByAddr: byAddr,
		StateText: "已建立",
	}
	ts.conns = []trafficConnRow{rByGUID}
	ts.logEnabled = false
	v.Filters = map[string]string{}
	tt = qaTrafficTester(t, 1300, 800, func(c *ui.Context) { a.fwConnectionsPage(c, 1260, 740) })
	if tt.HasText("按地址推断") {
		t.Errorf("有明确 InterfaceGUID 的连接在列表中被错误标注为「按地址推断」")
	}
	// 仅按本地地址推断：byAddr 必须为 true。
	fOnlyAddr := fw.Flow{LocalAddr: "192.168.2.1"}
	g2, n2, b2Addr := a.trafficResolveFlowNIC(fOnlyAddr, ads)
	if g2 != trafficNormGUID(qaTrafficVMGUID) || n2 != "VMnet8" || !b2Addr {
		t.Fatalf("仅本地地址推断应返回 byAddr=true: %s %s %v", g2, n2, b2Addr)
	}
	// 多网卡拥有同一地址（多条路径可选）：返回未知。
	dupAD := ads
	dupAD = append(dupAD, fw.Adapter{GUID: "33333333-3333-3333-3333-333333333333", Name: "Second", Up: true, Addresses: []string{"192.168.2.1"}})
	_, n3, b3 := a.trafficResolveFlowNIC(fOnlyAddr, dupAD)
	if n3 != "未知" || b3 {
		t.Fatalf("多路径地址推断应显示未知: name=%q byAddr=%v", n3, b3)
	}
}

func TestFWAcceptTrafficAC13UDPEvidenceAndDirectionChoice(t *testing.T) {
	now := time.Now()
	t0 := now.Add(-time.Hour)
	proc := qaTrafficProc(1011, "node.exe", qaTrafficProgPath, "9router", t0)
	bindProc := qaTrafficProc(3030, "bindonly.exe", qaTrafficOtherPth, "udp-bind-svc", t0)

	// 1) 端口页标明 UDP 端口在用且无固定对端，区别于通信会话。
	bindFlow := fw.Flow{Process: bindProc, Protocol: fw.UDP, LocalAddr: "0.0.0.0", LocalPort: 5005, Family: fw.IPv4, At: now}
	gBind := buildTrafficPortGroups([]fw.Flow{bindFlow})[0]
	if len(gBind.Bindings) != 1 || !strings.Contains(trafficBindingDetailLine(gBind.Bindings[0]), "UDP 端口使用中（无固定对端）") {
		t.Fatalf("UDP 绑定详情缺少无固定对端标注: %s", trafficBindingDetailLine(gBind.Bindings[0]))
	}
	a := qaTrafficApp()
	a.fw.tab = fwPorts
	a.fw.traffic.ports = []trafficPortGroup{gBind}
	a.fw.traffic.portsAt = now
	vPorts := a.fwView()
	vPorts.Expanded[gBind.Key] = true
	tt := qaTrafficTester(t, 1300, 900, func(c *ui.Context) { a.fwPortsPage(c, 1260, 840) })
	if !tt.HasText("UDP 端口使用中（无固定对端）") || !tt.HasText("UDP 端口使用中") {
		t.Fatal("端口页未显示 UDP 端口在用和无固定对端说明")
	}

	// 2) 事件证据合并进连接页 UDP 观测：仅带端点的近期 Allow 观测进入 udpTrack；过期/未来/阻止/无对端不进入。
	a = qaTrafficApp()
	ts := &a.fw.traffic
	ts.logEnabled = true
	ts.logAllowOK, ts.logDenyOK = true, true
	ts.logStarted = now.Add(-time.Hour)

	parseUDPEv := func(id uint32, dir, srcIP string, srcPort int, dstIP string, dstPort int, at time.Time) fw.TrafficAccessEvent {
		dirCode := "%%14592"
		if dir == fw.Outbound {
			dirCode = "%%14593"
		}
		ev, err := fw.ParseTrafficSecurityXML(qaTrafficUDPXML(id, dirCode, srcIP, srcPort, dstIP, dstPort))
		if err != nil {
			t.Fatal(err)
		}
		ev.Flow.At = at // 显式设定事件发生时间（解析器 SystemTime 缺陷在 AC-30 单独断言）
		return ev
	}
	// 确保流量源/目的不被解析器默认值干扰，这里直接用解析后的真实字段校验归属。
	evIn := parseUDPEv(5156, fw.Inbound, "192.168.2.133", 53000, "192.168.2.1", 5505, now.Add(-5*time.Second))
	if evIn.Flow.LocalAddr != "192.168.2.1" || evIn.Flow.LocalPort != 5505 || evIn.Flow.RemoteAddr != "192.168.2.133" {
		t.Fatalf("UDP 入站事件本地/远端解析不符: %+v", evIn.Flow)
	}
	evOut := parseUDPEv(5156, fw.Outbound, "192.168.2.1", 5505, "192.168.2.200", 9000, now.Add(-2*time.Second))
	evOld := parseUDPEv(5156, fw.Inbound, "192.168.2.133", 53001, "192.168.2.1", 5506, now.Add(-31*time.Second))
	evBlock := parseUDPEv(5157, fw.Inbound, "192.168.2.133", 53002, "192.168.2.1", 5507, now.Add(-1*time.Second))
	evFuture := parseUDPEv(5156, fw.Inbound, "192.168.2.133", 53003, "192.168.2.1", 5508, now.Add(5*time.Minute))
	evNoPeer := evIn
	evNoPeer.Flow.RemotePort = 0
	evNoPeer.SrcPort = 0

	stBase := fw.TrafficAccessStats{LastReadOK: now}
	a.mergeTrafficAccessBatchUI([]fw.TrafficAccessEvent{evIn, evOut, evOld, evBlock, evFuture, evNoPeer}, stBase)
	if len(ts.udpTrack) != 2 {
		t.Fatalf("udpTrack 只应保留 2 条有端点的近期 Allow UDP 观测，实际 %d", len(ts.udpTrack))
	}
	// 预置一条超过 30 秒无新证据的旧观测，再合并一批新事件应触发清理。
	staleKey := "qa-stale-udp"
	ts.udpTrack[staleKey] = trafficUDPEntry{
		Flow:   fw.Flow{Protocol: fw.UDP, LocalAddr: "192.168.2.1", LocalPort: 5599, RemoteAddr: "192.168.2.99", RemotePort: 1234, At: now.Add(-40 * time.Second)},
		SeenAt: now.Add(-40 * time.Second),
	}
	a.mergeTrafficAccessBatchUI([]fw.TrafficAccessEvent{evIn}, stBase)
	if _, ok := ts.udpTrack[staleKey]; ok {
		t.Fatal("超过 30 秒无新证据的 UDP 观测未在批次合并时移出")
	}

	// 在连接页展示观测项（带时间、方向、远端端点）；纯绑定进程不出现在连接页。
	var rows []trafficConnRow
	for _, entry := range ts.udpTrack {
		f := entry.Flow
		rows = append(rows, trafficConnRow{
			Key: f.ObjectKey, Flow: f, IsUDP: true, StateText: "UDP 通信观测",
			ObservedAt: entry.SeenAt, DirEvidence: trafficFirstText(f.Evidence, "访问事件给出方向证据"), NICName: "VMnet8",
		})
	}
	ts.conns = rows
	ts.connsAt = now
	a.fw.tab = fwConnections
	a.fw.view = fwNewView()
	a.fw.views[fwConnections] = a.fw.view
	v := a.fwView()
	tt = qaTrafficTester(t, 1300, 900, func(c *ui.Context) { a.fwConnectionsPage(c, 1260, 840) })
	if v.Shown != 2 || !tt.HasText("UDP 通信观测") || !tt.HasText("观测 ") {
		t.Fatalf("连接页 UDP 观测项或观测时间缺失: shown=%d", v.Shown)
	}
	if !tt.HasText("192.168.2.133:53000") || tt.HasText("bindonly.exe") {
		t.Fatal("UDP 观测远端端点显示错误或纯绑定混入了连接页")
	}
	if !tt.HasText("入站") || !tt.HasText("出站") {
		t.Fatal("UDP 观测项方向未显示")
	}

	// 3) 方向未知时：查看关联规则与创建规则均先弹出方向选择，不直接给出单一方向规则。
	rUnkFlow := fw.Flow{
		Process: proc, Protocol: fw.UDP, Direction: "", Family: fw.IPv4,
		LocalAddr: "192.168.2.1", LocalPort: 5505, RemoteAddr: "192.168.2.133", RemotePort: 53000,
		At: now, Evidence: "仅有 UDP 端点观测，方向未知",
	}
	rUnk := trafficConnRow{Key: "r-udp-unk", Flow: rUnkFlow, NICGUID: qaTrafficVMGUID, NICName: "VMnet8"}
	ts.conns = append(ts.conns, rUnk)
	a.openConnRelatedRules(rUnk)
	top := a.fwTop()
	if top == nil || top.Title != "方向未知：请先明确方向" || a.fw.tab != fwConnections {
		t.Fatalf("方向未知的 UDP 记录未先弹方向选择: %+v", top)
	}
	ttChoice := qaTrafficTester(t, 1100, 800, func(c *ui.Context) {
		top.Body(c)
		top.Actions(c)
	})
	if !ttChoice.HasText("不按端口大小或监听重合推断方向") || !ttChoice.HasText("查看入站候选规则") || !ttChoice.HasText("查看出站候选规则") {
		t.Fatal("方向选择弹窗未同时给出入站/出站两类候选入口")
	}
	if err := ttChoice.Click("查看出站候选规则"); err != nil {
		t.Fatalf("点击出站候选规则失败: %v", err)
	}
	if a.fw.tab != fwRules || a.fw.view.Source == nil || len(a.fw.view.Source.Flows) != 1 ||
		a.fw.view.Source.Flows[0].Direction != fw.Outbound || a.fw.view.Source.Flows[0].RemotePort != 53000 {
		t.Fatalf("选择出站候选后带入的规则查询条件错误: tab=%d src=%+v", a.fw.tab, a.fw.view.Source)
	}
	// 切回连接页（保持 work.page != pageFirewall 避免真实刷新），测试创建规则前的方向选择。
	a.fw.tab = fwConnections
	a.fw.view = fwNewView()
	a.fw.views[fwConnections] = a.fw.view
	a.requestConnEditor(rUnkFlow)
	topCreate := a.fwTop()
	if topCreate == nil || topCreate.Title != "方向未知：请先明确方向" || a.fw.rules.editor != nil {
		t.Fatalf("方向未知直接打开了规则编辑器: %+v", topCreate)
	}
	ttCreate := qaTrafficTester(t, 1100, 800, func(c *ui.Context) {
		topCreate.Body(c)
		topCreate.Actions(c)
	})
	if err := ttCreate.Click("按入站配置"); err != nil {
		t.Fatalf("点击按入站配置失败: %v", err)
	}
	ed := a.fw.rules.editor
	if ed == nil || ed.seeds[0].draft.Direction != fw.Inbound || ed.seeds[0].draft.LocalPort != "5505" ||
		ed.seeds[0].draft.RemoteAddr != "192.168.2.133" {
		t.Fatalf("人工选定入站后草稿条件不符: %+v", ed)
	}
}

func qaTrafficUDPXML(id uint32, dir, srcIP string, srcPort int, dstIP string, dstPort int) string {
	return fmt.Sprintf(`<Event xmlns="http://schemas.microsoft.com/win/2004/08/events/event"><System><EventID>%d</EventID></System><EventData>`+
		`<Data Name="Direction">%s</Data><Data Name="Protocol">17</Data>`+
		`<Data Name="SourceAddress">%s</Data><Data Name="SourcePort">%d</Data>`+
		`<Data Name="DestAddress">%s</Data><Data Name="DestPort">%d</Data>`+
		`<Data Name="Application">C:\qa-traffic\node.exe</Data><Data Name="ProcessId">1011</Data>`+
		`</EventData></Event>`, id, dir, srcIP, srcPort, dstIP, dstPort)
}

func TestFWAcceptTrafficAC14OutboundDraftAndEndedDetail(t *testing.T) {
	t0 := time.Date(2026, 12, 24, 8, 0, 0, 0, time.Local)
	proc := qaTrafficProc(1011, "node.exe", qaTrafficProgPath, "9router", t0)
	fOut := fw.Flow{
		Process: proc, Protocol: fw.TCP, Direction: fw.Outbound, Family: fw.IPv4,
		LocalAddr: "192.168.2.1", LocalPort: 54321, RemoteAddr: "192.168.2.200", RemotePort: 443,
		InterfaceGUID: qaTrafficVMGUID, At: time.Now(), Evidence: "出站套接字观测",
	}
	a := qaTrafficApp()
	ts := &a.fw.traffic
	rOut := trafficConnRow{Key: trafficFlowLocalKey(fOut), Flow: fOut, NICGUID: qaTrafficVMGUID, NICName: "VMnet8", StateText: "已建立"}
	ts.conns = []trafficConnRow{rOut}
	ts.connsAt = time.Now()

	// 1) 暂停保护：refreshTrafficConns 在暂停期间直接返回，不改写冻结表格与序号。
	ts.paused = true
	ts.pausedAt = time.Now()
	ts.connsSerial = 42
	a.refreshTrafficConns(context.Background())
	if !ts.paused || ts.connsSerial != 42 || ts.connsLoading || len(ts.conns) != 1 {
		t.Fatalf("暂停期间采样未被冻结: paused=%v serial=%d loading=%v", ts.paused, ts.connsSerial, ts.connsLoading)
	}

	// 2) 暂停时打开关联规则：出站远端服务端口为 443，方向为出站。
	a.openConnRelatedRules(rOut)
	if a.fw.tab != fwRules || a.fw.view.Source == nil || len(a.fw.view.Source.Flows) != 1 {
		t.Fatalf("打开出站关联规则未进入规则页或来源丢失: tab=%d", a.fw.tab)
	}
	srcF := a.fw.view.Source.Flows[0]
	if srcF.Direction != fw.Outbound || srcF.RemotePort != 443 || srcF.RemoteAddr != "192.168.2.200" ||
		!strings.Contains(a.fw.view.Source.Summary, "443") {
		t.Fatalf("关联规则流未按出站远端 443 带入: %+v summary=%q", srcF, a.fw.view.Source.Summary)
	}

	// 3) 出站配置草稿：默认远端地址 443 端口；本地临时端口 54321 只作观测展示，不进入规则 LocalPort。
	a.fw.tab = fwConnections
	a.fw.view = fwNewView()
	a.fw.views[fwConnections] = a.fw.view
	a.requestConnEditor(fOut)
	ed := a.fw.rules.editor
	if ed == nil {
		t.Fatal("出站连接未打开编辑器草稿")
	}
	draft := ed.seeds[0].draft
	if draft.Direction != fw.Outbound || draft.RemotePort != "443" || draft.RemoteAddr != "192.168.2.200" {
		t.Fatalf("出站草稿远端目标/端口错误: dir=%s remote=%s:%s", draft.Direction, draft.RemoteAddr, draft.RemotePort)
	}
	if draft.LocalPort != fw.Any {
		t.Fatalf("本地临时端口 54321 被写入出站规则 LocalPort=%q，期望 Any", draft.LocalPort)
	}
	if draft.Program != qaTrafficProgPath || draft.Program == fw.Any || draft.Protocol != fw.TCP {
		t.Fatalf("出站草稿程序/协议限制错误: %+v", draft)
	}
	if !strings.Contains(strings.Join(ed.baseReq.Warnings, "\n"), "54321") ||
		!strings.Contains(strings.Join(ed.baseReq.Warnings, "\n"), "仅作展示") {
		t.Fatalf("缺少临时端口仅作展示的提示: %v", ed.baseReq.Warnings)
	}
	if len(ed.baseReq.Origin) != 1 || ed.baseReq.Origin[0].LocalPort != 54321 {
		t.Fatalf("Origin 未保留原观测本地端口供写前复核: %+v", ed.baseReq.Origin)
	}
	if reason := a.fwEditorBlocker(ed); reason != "" {
		t.Fatalf("原连接仍在时意外阻断草稿：%s", reason)
	}
	ts.conns[0].Flow.Process.Started = t0.Add(time.Minute)
	if reason := a.fwEditorBlocker(ed); reason == "" || ed.seeds[0].draft.RemotePort != "443" {
		t.Fatal("新的同名进程复用端点后应阻断原草稿，并保留编辑条件")
	}
	ts.conns[0] = rOut

	// 4) 部分读取失败时不把旧连接误标为已结束；完整读取后消失才标结束（源码位置 fw_traffic_state.go:338-352 与这里状态判断配合）。
	if ts.connsErrOnlyPartial() {
		t.Fatal("无缺失列表时 connsErrOnlyPartial 应为 false")
	}
	ts.connsMissing = []string{"TCP IPv6"}
	if !ts.connsErrOnlyPartial() {
		t.Fatal("存在缺失来源时 connsErrOnlyPartial 应为 true（阻止把读取缺失当断开）")
	}
	ts.connsMissing = nil

	// 5) 断开后继续：活动表不再显示该会话；已打开详情保留最后样本并标「已结束」，失效操作停止。
	a.openConnDetail(rOut)
	if len(ts.connDetails) != 1 {
		t.Fatalf("连接详情状态未登记到会话跟踪: %d", len(ts.connDetails))
	}
	var dState *trafficConnDetailState
	for d := range ts.connDetails {
		dState = d
	}
	// 模拟完整采样返回后无该连接（refreshTrafficConns 内对应分支将 d.ended 置 true）。
	ts.conns = nil
	ts.connsAt = time.Now()
	ts.connsErr = ""
	ts.connsMissing = nil
	dState.ended = true
	dState.endedAt = time.Now()

	ttLive := qaTrafficTester(t, 1300, 800, func(c *ui.Context) { a.fwConnectionsPage(c, 1260, 740) })
	if !ttLive.HasText("暂无活动连接") || ttLive.HasText("192.168.2.200:443") {
		t.Fatal("断开后实时连接表未移除已结束会话")
	}
	topDetail := a.fwTop()
	ttDetail := qaTrafficTester(t, 1100, 900, func(c *ui.Context) {
		topDetail.Body(c)
		topDetail.Actions(c)
	})
	if !ttDetail.HasText("已结束") || !ttDetail.HasText("相关操作已停止") || !ttDetail.HasText("192.168.2.200") {
		t.Fatal("已结束详情未显示结束标记或最后样本")
	}
	// 点击已禁用的「按当前条件配置」与「关联规则」不得再打开草稿或跳转。
	a.fw.rules.editor = nil
	_ = ttDetail.Click("按当前条件配置")
	_ = ttDetail.Click("关联规则")
	if a.fw.rules.editor != nil || a.fw.tab == fwRules {
		t.Fatal("已结束会话详情里的失效操作仍可执行")
	}

	// CheckCurrent 在对象消失时给出「原记录已结束或已移除」提示并取消选择。
	vCurrent := fwNewView()
	vCurrent.Current = rOut.Key
	vCurrent.Selected[rOut.Key] = true
	vCurrent.Expanded[rOut.Key] = true
	vCurrent.CheckCurrent(map[string]bool{})
	if vCurrent.Current != "" || vCurrent.Selected[rOut.Key] || vCurrent.Expanded[rOut.Key] ||
		vCurrent.Notice != "原记录已结束或已移除" {
		t.Fatalf("CheckCurrent 未正确处理消失对象: %+v", vCurrent)
	}
}

func TestFWAcceptTrafficAC15EmptyNoMatchFailureStale(t *testing.T) {
	t0 := time.Date(2026, 12, 24, 8, 0, 0, 0, time.Local)
	proc := qaTrafficProc(1011, "node.exe", qaTrafficProgPath, "9router", t0)
	g := buildTrafficPortGroups([]fw.Flow{{Process: proc, Protocol: fw.TCP, LocalAddr: "192.168.2.1", LocalPort: 20128, Family: fw.IPv4}})[0]
	fRow := fw.Flow{
		Process: proc, Protocol: fw.TCP, Direction: fw.Inbound, Family: fw.IPv4,
		LocalAddr: "192.168.2.1", LocalPort: 20128, RemoteAddr: "192.168.2.133", RemotePort: 51000, At: t0,
	}
	row := trafficConnRow{Key: "r1", Flow: fRow, NICGUID: qaTrafficVMGUID, NICName: "VMnet8", StateText: "已建立"}
	lastOK := time.Date(2026, 12, 24, 10, 15, 30, 0, time.Local)

	t.Run("端口页-空表/无匹配/首读失败/过期样本", func(t *testing.T) {
		// 空表
		a := qaTrafficApp()
		ts := &a.fw.traffic
		ts.ports = nil
		ts.portsAt = time.Now()
		tt := qaTrafficTester(t, 1300, 800, func(c *ui.Context) { a.fwPortsPage(c, 1260, 740) })
		if !tt.HasText("当前没有监听端口或 UDP 绑定") || tt.HasText("没有匹配的记录") || tt.HasText("首次读取端口与绑定失败") {
			t.Fatal("端口空表状态提示不正确")
		}

		// 无匹配 + 清除筛选按钮
		ts.ports = []trafficPortGroup{g}
		v := a.fwView()
		v.Query = "99999"
		tt = qaTrafficTester(t, 1300, 800, func(c *ui.Context) { a.fwPortsPage(c, 1260, 740) })
		if !tt.HasText("没有匹配的记录") || tt.HasText("当前没有监听端口或 UDP 绑定") || v.Shown != 0 {
			t.Fatal("端口无匹配状态未给出清除筛选提示")
		}
		if err := tt.Click("清除筛选"); err != nil {
			t.Fatalf("点击清除筛选失败: %v", err)
		}
		tt2 := qaTrafficTester(t, 1300, 800, func(c *ui.Context) { a.fwPortsPage(c, 1260, 740) })
		if v.Query != "" || v.Shown != 1 || !tt2.HasText("20128") {
			t.Fatalf("清除筛选后未恢复端口行: query=%q shown=%d", v.Query, v.Shown)
		}

		// 首读失败
		a2 := qaViewNewApp(t)
		ts2 := &a2.fw.traffic
		ts2.ports = nil
		ts2.portsAt = time.Time{}
		ts2.portsErr = "模拟 IP Helper 读取失败"
		tt3 := qaTrafficTester(t, 1300, 800, a2.MainView)
		if !tt3.HasText("首次读取端口与绑定失败") || !tt3.HasText("查看原因") || !tt3.HasText("重新读取") {
			t.Fatal("端口首读失败提示或重试入口缺失")
		}
		if err := tt3.Click("查看原因"); err != nil {
			t.Fatal(err)
		}
		tt3.Frame()
		if !tt3.HasText("IP Helper 套接字读取失败") || !tt3.HasText(ts2.portsErr) {
			t.Fatal("缺少原始失败原因")
		}
		a2.fwPop()

		// 上次成功样本过期
		ts2.ports = []trafficPortGroup{g}
		ts2.portsAt = lastOK
		ts2.portsErr = "模拟后续读取超时"
		ts2.portsMissing = nil
		tt4 := qaTrafficTester(t, 1300, 800, a2.MainView)
		if !tt4.HasText("端口数据已过期") || !tt4.HasText(trafficShortTime(lastOK)) || !tt4.HasText("20128") {
			t.Fatal("端口读取失败时未将上次成功样本标为已过期或未保留旧样本")
		}
	})

	t.Run("连接页-空表/无匹配/首读失败/过期样本", func(t *testing.T) {
		// 空表
		a := qaTrafficApp()
		ts := &a.fw.traffic
		ts.conns = nil
		ts.connsAt = time.Now()
		tt := qaTrafficTester(t, 1300, 800, func(c *ui.Context) { a.fwConnectionsPage(c, 1260, 740) })
		if !tt.HasText("暂无活动连接") || tt.HasText("没有匹配的记录") {
			t.Fatal("连接空表状态提示不正确")
		}

		// 无匹配 + 清除筛选保留来源条件（FW-N03）
		ts.conns = []trafficConnRow{row}
		v := a.fwView()
		v.Query = "不存在的程序xyz"
		tt = qaTrafficTester(t, 1300, 800, func(c *ui.Context) { a.fwConnectionsPage(c, 1260, 740) })
		if !tt.HasText("没有匹配的记录") || tt.HasText("暂无活动连接") || v.Shown != 0 {
			t.Fatal("连接无匹配状态提示不正确")
		}
		v.Source = &fwOrigin{Summary: "来源保留条件"}
		v.Filters["proto"] = fw.TCP
		if err := tt.Click("清除筛选"); err != nil {
			t.Fatalf("点击连接页清除筛选失败: %v", err)
		}
		if v.Query != "" || len(v.Filters) != 0 || v.Source == nil {
			t.Fatalf("ClearFilters 未清空搜索与手动筛选或未保留来源条件: %+v", v)
		}

		// 首读失败（保留筛选重试入口）
		a2 := qaTrafficApp()
		ts2 := &a2.fw.traffic
		ts2.conns = nil
		ts2.connsAt = time.Time{}
		ts2.connsErr = "模拟连接表读取失败"
		tt3 := qaTrafficTester(t, 1300, 800, func(c *ui.Context) { a2.fwConnectionsPage(c, 1260, 740) })
		if !tt3.HasText("连接表读取失败") || !tt3.HasText("重试（保留当前筛选）") {
			t.Fatal("连接首读失败提示或保留筛选重试入口缺失")
		}

		// 上次成功样本过期
		ts2.conns = []trafficConnRow{row}
		ts2.connsAt = lastOK
		tt4 := qaTrafficTester(t, 1300, 800, func(c *ui.Context) { a2.fwConnectionsPage(c, 1260, 740) })
		if !tt4.HasText("显示数据已过期") || !tt4.HasText(trafficShortTime(lastOK)) || !tt4.HasText("192.168.2.133:51000") {
			t.Fatal("连接读取失败时未标上次样本已过期或未保留旧行")
		}
	})
}
