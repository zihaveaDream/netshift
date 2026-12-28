package firewall

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// 本文件全部为离线验收：仅调用解析、纯函数、内存监视器与快照序列化逻辑，
// 不订阅安全日志、不读取真实文本日志、不访问进程/套接字系统表、不改审计设置。

func qaTrafficSecXML(id uint32, kv map[string]string, ts string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `<Event xmlns="http://schemas.microsoft.com/win/2004/08/events/event"><System><Provider Name="Microsoft-Windows-Security-Auditing"/><EventID>%d</EventID>`, id)
	if ts != "" {
		fmt.Fprintf(&b, `<TimeCreated SystemTime="%s"/>`, ts)
	}
	b.WriteString(`</System><EventData>`)
	// 混入正文/命令行等不应被采集的附加字段，验证只保留元数据。
	b.WriteString(`<Data Name="PayloadBody">qa-traffic-secret-payload</Data>`)
	for k, v := range kv {
		if k == "" {
			continue
		}
		fmt.Fprintf(&b, `<Data Name="%s">%s</Data>`, k, v)
	}
	b.WriteString(`</EventData></Event>`)
	return b.String()
}

func qaTrafficMetaRule(name, guid, port, dir, action string, enabled bool) Rule {
	return Rule{
		ID:       RuleID{Device: "qa-dev", Source: OriginWindows, Store: "PersistentStore", Name: guid},
		Instance: "inst-" + guid, Version: "v1", Name: name,
		Origin: OriginWindows, Direction: dir, Action: action, Protocol: TCP,
		Program: qaTrafficCoreProgPath, Service: Any, InterfaceType: Any,
		LocalAddr: Any, RemoteAddr: Any, LocalPort: port, RemotePort: Any,
		Interfaces: []string{Any}, Profiles: []string{Any},
		Enabled: enabled, Persistent: true, Active: enabled, Writable: true,
		Extra: map[string]string{},
	}
}

const (
	qaTrafficCoreProgPath  = `C:\qa-traffic\node.exe`
	qaTrafficCoreOtherPath = `C:\qa-traffic\other.exe`
	qaTrafficCoreNICGUID   = "aaaaaaaa-1111-2222-3333-444444444444"
)

func qaTrafficCorePolicy(now time.Time) Policy {
	r1 := qaTrafficMetaRule("qa-web-20128", "guid-1", "20128", Inbound, Allow, true)
	p := Policy{
		Device: "qa-dev", Version: "pol-v1", At: now,
		Profiles: []Profile{{
			Name: Private, Source: "Local", Version: "pv1", Active: true, Enabled: true,
			MergeLocal: true, DefaultInbound: Block, DefaultOutbound: Allow, Writable: true,
		}},
		Adapters: []Adapter{{
			GUID: qaTrafficCoreNICGUID, Name: "VMnet8", Index: 7, Up: true,
			Addresses: []string{"192.168.2.1"}, Profiles: []string{Private},
		}},
		Rules: []Rule{r1}, ActiveRules: []Rule{r1},
	}
	return p
}

func TestFWAcceptTrafficAC30SourceParsing(t *testing.T) {
	baseTS := "2026-12-24T02:03:04.1234567Z"
	// 1) 5156 允许 + 入站 %%14592：本地端为目的端，远端为来源端。
	evIn, err := ParseTrafficSecurityXML(qaTrafficSecXML(5156, map[string]string{
		"Direction": "%%14592", "Protocol": "6", "ProcessId": "4321",
		"Application":   `\device\harddiskvolume3\qa-traffic\node.exe`,
		"SourceAddress": "192.168.2.133", "SourcePort": "51234",
		"DestAddress": "192.168.2.1", "DestPort": "20128", "FilterRTID": "9001",
	}, baseTS))
	if err != nil {
		t.Fatalf("解析 5156 XML 失败: %v", err)
	}
	if evIn.Result != Allow || evIn.EventID != 5156 || evIn.Flow.Direction != Inbound {
		t.Fatalf("5156 方向/结果不符: result=%q dir=%q", evIn.Result, evIn.Flow.Direction)
	}
	if evIn.Flow.LocalAddr != "192.168.2.1" || evIn.Flow.LocalPort != 20128 ||
		evIn.Flow.RemoteAddr != "192.168.2.133" || evIn.Flow.RemotePort != 51234 {
		t.Fatalf("入站事件本地/远端归属错误: %+v", evIn.Flow)
	}
	if evIn.Flow.Process.PID != 4321 || evIn.Flow.Process.Name != "node.exe" || evIn.FilterRTID != "9001" {
		t.Fatalf("进程或筛选器字段解析错误: %+v", evIn.Flow.Process)
	}
	// 附加正文/口令类字段不得进入事件结构。
	rawEv, _ := json.Marshal(evIn)
	if bytes.Contains(rawEv, []byte("qa-traffic-secret-payload")) {
		t.Fatalf("事件采集了非元数据正文字段: %s", rawEv)
	}
	// NT 路径转换使用显式映射表（纯字符串，不读系统 DOS 设备）。
	winPath := trafficConvertNTPath(evIn.Flow.Process.Path, map[string]string{`\device\harddiskvolume3`: `C:`})
	if winPath != qaTrafficCoreProgPath {
		t.Fatalf("NT 路径转换结果异常: %q", winPath)
	}

	// 2) 5157 阻止 + 出站 %%14593：本地端为源端，远端为目的端。
	evOut, err := ParseTrafficSecurityXML(qaTrafficSecXML(5157, map[string]string{
		"Direction": "%%14593", "Protocol": "17", "ProcessId": "4321",
		"Application":   `C:\qa-traffic\node.exe`,
		"SourceAddress": "192.168.2.1", "SourcePort": "20128",
		"DestAddress": "192.168.2.133", "DestPort": "53000",
	}, baseTS))
	if err != nil {
		t.Fatalf("解析 5157 XML 失败: %v", err)
	}
	if evOut.Result != Block || evOut.Flow.Direction != Outbound || evOut.Flow.Protocol != UDP ||
		evOut.Flow.LocalPort != 20128 || evOut.Flow.RemoteAddr != "192.168.2.133" || evOut.Flow.RemotePort != 53000 {
		t.Fatalf("5157 出站事件字段错误: %+v", evOut)
	}

	// 3) 方向字段无法识别：不得按端口大小猜测本地/远端，保留字段缺失说明。
	evUnknown, err := ParseTrafficSecurityXML(qaTrafficSecXML(5156, map[string]string{
		"Direction": "%%99999", "Protocol": "999",
		"SourceAddress": "10.1.2.3", "SourcePort": "80",
		"DestAddress": "192.168.2.1", "DestPort": "65000",
	}, baseTS))
	if err != nil {
		t.Fatal(err)
	}
	if evUnknown.Flow.Direction != "" || evUnknown.Flow.LocalAddr != "" || evUnknown.Flow.RemoteAddr != "" ||
		evUnknown.Flow.Protocol != "" || evUnknown.Flow.LocalPort != 0 {
		t.Fatalf("未知方向/未知协议被臆造推断: %+v", evUnknown.Flow)
	}
	if evUnknown.Result != Allow || !strings.Contains(evUnknown.FieldNote, "方向字段未识别") ||
		!strings.Contains(evUnknown.FieldNote, "协议号未识别") || !strings.Contains(evUnknown.FieldNote, "未提供程序路径") {
		t.Fatalf("缺失字段说明不完整: result=%q note=%q", evUnknown.Result, evUnknown.FieldNote)
	}
	if FormatTrafficEndpoint("", 0) != "未知" || FormatTrafficEndpoint("2001:db8::1", 443) != "[2001:db8::1]:443" {
		t.Fatalf("端点格式化缺失或 IPv6 括号不符: %q / %q", FormatTrafficEndpoint("", 0), FormatTrafficEndpoint("2001:db8::1", 443))
	}

	// 4) 非连接事件 ID 拒绝解析。
	if _, err := ParseTrafficSecurityXML(qaTrafficSecXML(4624, map[string]string{}, baseTS)); err == nil {
		t.Fatal("非 5156/5157 事件未被拒绝")
	}

	// 5) 合成 pfirewall 文本行：只有表头声明 direction 时才给方向；不含进程与规则标识。
	fields := []string{"date", "time", "action", "protocol", "src-ip", "dst-ip", "src-port", "dst-port"}
	lineAllow := "2026-12-24 10:00:00 ALLOW TCP 192.168.2.133 192.168.2.1 51234 20128"
	te, ok := ParseTrafficFirewallLine(lineAllow, fields)
	if !ok {
		t.Fatal("合法文本日志行解析失败")
	}
	if te.Result != Allow || te.Flow.Direction != "" || te.SourceKind != TrafficSourceTextLog ||
		te.Flow.Process.Path != "" || te.Flow.Process.PID != 0 || te.Flow.LocalAddr != "" {
		t.Fatalf("无 direction 列的文本日志不应推断方向或进程: %+v", te)
	}
	if !strings.Contains(te.FieldNote, "不含进程标识") || !strings.Contains(te.FieldNote, "方向未知") {
		t.Fatalf("文本日志缺失字段说明不足: %q", te.FieldNote)
	}
	fieldsDir := append(append([]string{}, fields...), "direction")
	tbDrop, ok := ParseTrafficFirewallLine("2026-12-24 10:00:01 DROP TCP 192.168.2.133 192.168.2.1 51235 20128 in", fieldsDir)
	if !ok || tbDrop.Result != Block || tbDrop.Flow.Direction != Inbound || tbDrop.Flow.LocalPort != 20128 {
		t.Fatalf("带 direction 的 DROP 文本日志解析错误: ok=%v %+v", ok, tbDrop)
	}
	// 未识别的 action 结果保持未知空串，不能猜成允许。
	tu, ok := ParseTrafficFirewallLine("2026-12-24 10:00:02 MYSTERY TCP 1.2.3.4 5.6.7.8 1234 443 out", fieldsDir)
	if !ok || tu.Result != "" || qaTrafficResultText(tu.Result) != "未知" {
		t.Fatalf("未知 action 应保留结果未知: ok=%v result=%q", ok, tu.Result)
	}
	if _, ok := ParseTrafficFirewallLine("#Fields: date time", fields); ok {
		t.Fatal("注释/表头行不应作为事件解析")
	}
	if _, ok := ParseTrafficFirewallLine("2026-12-24 10:00:02 ALLOW TCP", fields); ok {
		t.Fatal("列数不符的行不应解析成功")
	}
}

func qaTrafficResultText(r string) string {
	switch r {
	case Allow:
		return "允许"
	case Block:
		return "阻止"
	default:
		return "未知"
	}
}

func TestFWAcceptTrafficAC32MonitorPipeline(t *testing.T) {
	t0 := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	m := &TrafficAccessMonitor{nextSeq: 1}
	for i := 0; i < 1001; i++ {
		m.pushEvent(TrafficAccessEvent{Flow: Flow{At: t0.Add(time.Duration(i) * time.Millisecond), Protocol: TCP}, Result: Allow})
	}
	evs1, st1 := m.ReadSince(0)
	if len(evs1) != 1001 || st1.Cursor != 1001 || st1.Received != 1001 {
		t.Fatalf("首批事件读取数量/游标错误: len=%d cursor=%d received=%d", len(evs1), st1.Cursor, st1.Received)
	}
	// 模拟订阅中断：addGap + setError 应进入统计和断点说明。
	m.addGap("15:04:05 订阅通知中断（错误码 999），可能存在观测缺口")
	m.setError("安全日志订阅中断（错误码 999）；已保留现有记录和最后成功时间")
	_, stGap := m.ReadSince(st1.Cursor)
	if stGap.Gaps != 1 || len(stGap.GapNotes) == 0 || stGap.LastError == "" {
		t.Fatalf("中断统计未保留: %+v", stGap)
	}
	for i := 1001; i < 2001; i++ {
		m.pushEvent(TrafficAccessEvent{Flow: Flow{At: t0.Add(time.Duration(i) * time.Millisecond), Protocol: TCP}, Result: Block})
	}
	m.clearError()
	evs2, st2 := m.ReadSince(st1.Cursor)
	if len(evs2) != 1000 || st2.Cursor != 2001 || st2.Gaps != 1 || st2.LastError != "" || st2.Received != 2001 {
		t.Fatalf("恢复后增量事件或缺口统计错误: len=%d cursor=%d gaps=%d lastErr=%q", len(evs2), st2.Cursor, st2.Gaps, st2.LastError)
	}
	// 游标之前的重复读取不再重复交付。
	again, stAgain := m.ReadSince(st2.Cursor)
	if len(again) != 0 || stAgain.Cursor != 2001 {
		t.Fatalf("重复游标读取返回了重复事件: len=%d cursor=%d", len(again), stAgain.Cursor)
	}

	// 投递环溢出覆盖：未读取即被挤出的条数计入 Overrun（区别于 UI 2000 条淘汰）。
	m2 := &TrafficAccessMonitor{nextSeq: 1}
	for i := 0; i < 8250; i++ {
		m2.pushEvent(TrafficAccessEvent{Flow: Flow{At: t0.Add(time.Duration(i) * time.Second)}, Result: Allow})
	}
	ring, stRing := m2.ReadSince(0)
	if len(ring) != 8192 || stRing.Overrun != 58 {
		t.Fatalf("监视器环覆盖计数不符: len=%d overrun=%d（期望 8192 与 58）", len(ring), stRing.Overrun)
	}
}

func TestFWAcceptTrafficAC33MonitorCloseAndSnapshot(t *testing.T) {
	now := time.Date(2026, 12, 24, 11, 0, 0, 0, time.UTC)
	m := &TrafficAccessMonitor{nextSeq: 1}
	for i := 0; i < 3; i++ {
		m.pushEvent(TrafficAccessEvent{
			Flow:   Flow{At: now.Add(time.Duration(i) * time.Second)},
			Result: Allow, SrcAddr: "198.51.100.77", SrcPort: 51234,
		})
	}
	if err := m.Close(); err != nil {
		t.Fatalf("关闭无真实句柄的监视器失败: %v", err)
	}
	if !m.closed || len(m.events) != 0 {
		t.Fatalf("关闭后未清空待投递内存事件: closed=%v len=%d", m.closed, len(m.events))
	}
	// 关闭后的迟到事件必须被忽略，且不增加已收计数。
	m.pushEvent(TrafficAccessEvent{Flow: Flow{At: now.Add(time.Hour)}, Result: Block, SrcAddr: "198.51.100.99"})
	if m.received != 3 {
		t.Fatalf("关闭后仍接收迟到事件: received=%d", m.received)
	}
	if err := m.Close(); err != nil {
		t.Fatalf("重复关闭应幂等成功: %v", err)
	}
	if evs, _ := m.ReadSince(0); len(evs) != 0 {
		t.Fatalf("关闭后仍能读到缓存事件: %d", len(evs))
	}
	var nilMon *TrafficAccessMonitor
	if err := nilMon.Close(); err != nil {
		t.Fatalf("nil 监视器 Close 应安全返回: %v", err)
	}

	// 快照内容排除访问事件明细与正文：用独特的访问来源 IP 作为标记。
	p := qaTrafficCorePolicy(now)
	r := p.Rules[0]
	manual, err := NewManualSnapshot(p, TagIndex{Version: "tv1", ByInstance: map[string][]Tag{}}, "qa-traffic-manual")
	if err != nil {
		t.Fatalf("构建手动快照失败: %v", err)
	}
	stepRule := r
	stepRule.ID.Name = "guid-new-1"
	stepRule.Name = "qa-traffic-new-rule"
	stepRule.Instance = ""
	req := Request{
		Title: "qa-traffic-change", Kind: Change, PolicyVersion: p.Version, TagVersion: "tv1",
		Steps: []Step{{ID: "qa-traffic-step-1", Kind: Create, After: &stepRule}},
	}
	chg, err := BuildChangeSnapshot(req, p, TagIndex{Version: "tv1", ByInstance: map[string][]Tag{}})
	if err != nil {
		t.Fatalf("构建变更快照失败: %v", err)
	}
	for _, s := range []*Snapshot{&manual, &chg} {
		b, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		for _, forbidden := range [][]byte{[]byte("198.51.100.77"), []byte("51234"), []byte("FilterRTID"), []byte("SrcPort"), []byte("qa-traffic-secret-payload")} {
			if bytes.Contains(b, forbidden) {
				t.Errorf("快照包含访问事件字段/标记 %s", forbidden)
			}
		}
	}
	// 类型层面 Snapshot 不得持有访问事件切片。
	stType := reflect.TypeOf(Snapshot{})
	for i := 0; i < stType.NumField(); i++ {
		if stType.Field(i).Type == reflect.TypeOf([]TrafficAccessEvent{}) {
			t.Fatalf("Snapshot 含访问事件字段: %s", stType.Field(i).Name)
		}
	}
	// 落盘往返（目录在系统临时路径下，由测试框架自动清理；本机不写任何系统日志/策略）。
	dir := t.TempDir()
	if err := SaveSnapshot(dir, manual); err != nil {
		t.Fatalf("保存测试快照到临时目录失败: %v", err)
	}
	loaded, err := LoadSnapshot(dir, manual.ID)
	if err != nil || loaded.ID != manual.ID {
		t.Fatalf("快照回读校验失败: %v", err)
	}
	rawFile, err := os.ReadFile(filepath.Join(historySnapshotsPath(dir), manual.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(rawFile, []byte("198.51.100.77")) || bytes.Contains(rawFile, []byte("FilterRTID")) {
		t.Fatal("落盘快照文件含有访问事件明细标记")
	}
}

func TestFWAcceptTrafficAC09And31CoreIdentityAndMatch(t *testing.T) {
	t0 := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	baseProc := Process{PID: 4321, Started: t0, Path: qaTrafficCoreProgPath, Name: "node.exe"}
	if !baseProc.Identified() {
		t.Fatal("完整进程样本应判定为已核实")
	}
	// PID 复用：启动时间不同 -> 非同一实例；路径不同 -> 非同一实例；Problem 非空 -> 不完整。
	reused := baseProc
	reused.Started = t0.Add(time.Hour)
	if ok, why := trafficSameProcessInstance(baseProc, reused); ok || !strings.Contains(why, "复用") {
		t.Fatalf("PID 复用未被识别: ok=%v why=%q", ok, why)
	}
	moved := baseProc
	moved.Path = qaTrafficCoreOtherPath
	if ok, _ := trafficSameProcessInstance(baseProc, moved); ok {
		t.Fatal("路径不同的进程被误判为同一实例")
	}

	// RecheckFlow 在参数不完整/归属受限时于任何系统查询前直接返回错误。
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, tc := range []struct {
		name string
		p    Process
		want string
	}{
		{"缺路径", Process{PID: 4321, Started: t0, Name: "node.exe"}, "进程身份不完整"},
		{"缺启动时间", Process{PID: 4321, Path: qaTrafficCoreProgPath, Name: "node.exe"}, "进程身份不完整"},
		{"归属受限", Process{PID: 4321, Path: qaTrafficCoreProgPath, Started: t0, Name: "node.exe", Problem: "权限不足无法读取"}, "进程归属受限"},
	} {
		err := RecheckFlow(ctx, Flow{Protocol: TCP, LocalAddr: "192.168.2.1", LocalPort: 20128, Process: tc.p})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: RecheckFlow 返回=%v，期望包含 %q", tc.name, err, tc.want)
		}
	}

	// MatchTrafficAccessRule：FilterRTID 唯一匹配冻结规则快照；多条匹配不标已关联；早于策略快照不确认当时关联。
	p := qaTrafficCorePolicy(t0)
	r1 := qaTrafficMetaRule("qa-rule-A", "guid-A", "20128", Inbound, Allow, true)
	r1.Extra["FilterRTID"] = "9001"
	r2 := qaTrafficMetaRule("qa-rule-B", "guid-B", "20128", Inbound, Allow, true)
	r2.Extra["FilterRTID"] = "9002"
	r3 := qaTrafficMetaRule("qa-rule-C-dup-rtid", "guid-C", "20128", Inbound, Allow, true)
	r3.Extra["FilterRTID"] = "9001"
	p.Rules = []Rule{r1, r2, r3}
	p.ActiveRules = []Rule{r1, r2, r3}

	// 去掉 r3 时 RTID 9001 唯一匹配。
	pOnly1 := p
	pOnly1.Rules = []Rule{r1, r2}
	pOnly1.ActiveRules = []Rule{r1, r2}
	evXML, err := ParseTrafficSecurityXML(qaTrafficSecXML(5156, map[string]string{
		"Direction": "%%14592", "Protocol": "6", "ProcessId": "4321", "Application": qaTrafficCoreProgPath,
		"SourceAddress": "192.168.2.133", "SourcePort": "51234", "DestAddress": "192.168.2.1", "DestPort": "20128",
		"FilterRTID": "9001",
	}, t0.Add(time.Minute).Format(time.RFC3339Nano)))
	if err != nil {
		t.Fatal(err)
	}
	origResult := evXML.Result
	evXML.Flow.At = t0.Add(time.Minute)
	origAt := evXML.Flow.At
	MatchTrafficAccessRule(&evXML, pOnly1)
	if evXML.MatchedRule == nil || evXML.MatchedRule.Name != "qa-rule-A" || evXML.LinkBasis == "" {
		t.Fatalf("唯一 FilterRTID 未标已关联: %+v", evXML.MatchedRule)
	}
	// 后续修改原规则名不得改写已冻结的事件规则快照。
	pOnly1.Rules[0].Name = "外部改名"
	pOnly1.ActiveRules[0].Name = "外部改名"
	if evXML.MatchedRule.Name != "qa-rule-A" {
		t.Fatal("策略内规则改名影响了事件内冻结的规则快照")
	}
	if evXML.Result != origResult || !evXML.Flow.At.Equal(origAt) {
		t.Fatal("匹配过程改写了原始事件结果或时间")
	}

	evDup, _ := ParseTrafficSecurityXML(qaTrafficSecXML(5156, map[string]string{
		"Direction": "%%14592", "Protocol": "6", "SourceAddress": "192.168.2.133", "SourcePort": "51234",
		"DestAddress": "192.168.2.1", "DestPort": "20128", "FilterRTID": "9001",
	}, t0.Add(time.Minute).Format(time.RFC3339Nano)))
	evDup.Flow.At = t0.Add(time.Minute)
	MatchTrafficAccessRule(&evDup, p)
	if evDup.MatchedRule != nil {
		t.Fatalf("两条规则命中同一 RTID 时不应标为唯一已关联: %s", evDup.MatchedRule.Name)
	}
	evEarly, _ := ParseTrafficSecurityXML(qaTrafficSecXML(5156, map[string]string{
		"Direction": "%%14592", "Protocol": "6", "SourceAddress": "192.168.2.133", "SourcePort": "51234",
		"DestAddress": "192.168.2.1", "DestPort": "20128", "FilterRTID": "9002",
	}, t0.Add(-time.Minute).Format(time.RFC3339Nano)))
	evEarly.Flow.At = t0.Add(-time.Minute)
	MatchTrafficAccessRule(&evEarly, pOnly1)
	if evEarly.MatchedRule != nil {
		t.Fatal("事件早于策略采样时间时不应声称唯一指向当时策略")
	}
	// 快照只读冻结验证：重新解析一份干净事件并关联，随后修改策略切片里的规则名不影响事件快照。
	pOnly1.Rules[0].Name = "qa-rule-A"
	pOnly1.ActiveRules[0].Name = "qa-rule-A"
	evClean, _ := ParseTrafficSecurityXML(qaTrafficSecXML(5156, map[string]string{
		"Direction": "%%14592", "Protocol": "6", "SourceAddress": "192.168.2.133", "SourcePort": "51234",
		"DestAddress": "192.168.2.1", "DestPort": "20128", "FilterRTID": "9001",
	}, t0.Add(time.Minute).Format(time.RFC3339Nano)))
	evClean.Flow.At = t0.Add(time.Minute)
	MatchTrafficAccessRule(&evClean, pOnly1)
	pOnly1.Rules[0].Name = "改名后的规则"
	pOnly1.ActiveRules[0].Name = "改名后的规则"
	if evClean.MatchedRule == nil || evClean.MatchedRule.Name != "qa-rule-A" {
		t.Fatalf("策略后续改名影响了事件关联时的规则快照: %+v", evClean.MatchedRule)
	}
}

func TestFWAcceptTrafficAC31EventTimeSourceCore(t *testing.T) {
	baseTS := "2026-12-24T02:03:04.1234567Z"
	ev, err := ParseTrafficSecurityXML(qaTrafficSecXML(5156, map[string]string{
		"Direction": "%%14592", "Protocol": "6",
		"SourceAddress": "192.168.2.133", "SourcePort": "51234", "DestAddress": "192.168.2.1", "DestPort": "20128",
	}, baseTS))
	if err != nil {
		t.Fatal(err)
	}
	wantAt, _ := time.Parse(time.RFC3339Nano, baseTS)
	if !ev.Flow.At.Equal(wantAt) || !strings.Contains(ev.Precision, "7") {
		t.Errorf("事件时间未采用 XML TimeCreated SystemTime 属性: gotAt=%s wantAt=%s precision=%q", ev.Flow.At.Format(time.RFC3339Nano), wantAt.Format(time.RFC3339Nano), ev.Precision)
	}
	// 缺失 SystemTime 属性时允许回退到达时间并注明兜底，但解析出的时间不能偏离真实字段。
	secTS := "2026-12-24T02:03:05Z"
	ev2, err := ParseTrafficSecurityXML(qaTrafficSecXML(5157, map[string]string{
		"Direction": "%%14593", "Protocol": "6",
		"SourceAddress": "192.168.2.1", "SourcePort": "20128", "DestAddress": "192.168.2.133", "DestPort": "53000",
	}, secTS))
	if err != nil {
		t.Fatal(err)
	}
	want2, _ := time.Parse(time.RFC3339Nano, secTS)
	if !ev2.Flow.At.Equal(want2) {
		t.Errorf("5157 整数秒 SystemTime 也未生效: got=%s want=%s", ev2.Flow.At, want2)
	}
}
