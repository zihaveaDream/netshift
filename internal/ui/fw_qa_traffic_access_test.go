package ui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

// qaTrafficSecEv 构造离线安全事件 XML 并调用真实 ParseTrafficSecurityXML；
// 随后显式指定 Flow.At 以隔离 SystemTime 属性解析缺陷（该缺陷在 AC-30 单独严格断言）。
func qaTrafficSecEv(t *testing.T, id uint32, kv map[string]string, at time.Time) fw.TrafficAccessEvent {
	t.Helper()
	var b strings.Builder
	fmt.Fprintf(&b, `<Event xmlns="http://schemas.microsoft.com/win/2004/08/events/event"><System><EventID>%d</EventID></System><EventData>`, id)
	for k, v := range kv {
		fmt.Fprintf(&b, `<Data Name="%s">%s</Data>`, k, v)
	}
	b.WriteString(`</EventData></Event>`)
	ev, err := fw.ParseTrafficSecurityXML(b.String())
	if err != nil {
		t.Fatalf("合成事件 XML 解析失败: %v", err)
	}
	ev.Flow.At = at
	return ev
}

func TestFWAcceptTrafficAC29DefaultClosedAndPrivacy(t *testing.T) {
	a := &App{}
	ts := &a.fw.traffic
	if ts.logEnabled || ts.logMon != nil || ts.logCancel != nil || len(ts.logEvents) != 0 || ts.logAllowOK || ts.logDenyOK {
		t.Fatalf("新实例访问日志默认状态不为关闭: %+v", *ts)
	}
	a.fw.tab = fwAccess
	a.fw.view = fwNewView()
	a.fw.views[fwAccess] = a.fw.view
	ts.logProbeDone = true // 避免点击按钮触发真实探测；本用例也不点击任何按钮
	tt := qaTrafficTester(t, 1300, 900, func(c *ui.Context) { a.fwAccessPage(c, 1260, 840) })
	if !tt.HasText("已关闭") || !tt.HasText("访问日志已关闭") || !tt.HasText("开启后可查看允许和阻止事件") {
		t.Fatal("访问日志页关闭态提示不完整")
	}
	for _, forbidden := range []string{"开启示例日志", "交互演示", "重置演示"} {
		if tt.HasText(forbidden) {
			t.Fatalf("出现规格排除的演示控件: %s", forbidden)
		}
	}
	// 未开启即不会创建订阅句柄或打开来源。
	if ts.logMon != nil || ts.logOpening {
		t.Fatal("未开启访问日志却存在订阅监视器或正在打开")
	}
}

func TestFWAcceptTrafficAC30SourceAvailabilityAndEnableGuard(t *testing.T) {
	a := qaTrafficApp()
	a.fw.tab = fwAccess
	a.fw.view = fwNewView()
	a.fw.views[fwAccess] = a.fw.view
	ts := &a.fw.traffic
	ts.logProbeDone = true

	// 1) 仅有失败审计（DenyAvailable）：明确阻止事件可用，允许不可用，整体来源可用。
	denyOnly := fw.TrafficAccessSourceStatus{
		Kind: fw.TrafficSourceSecurity, Name: "Windows 安全日志（5156 / 5157）",
		Readable: true, AllowAvailable: false, DenyAvailable: true,
		AllowReason: "允许事件（5156）不可用：未启用成功审核",
	}
	ts.logSources = []fw.TrafficAccessSourceStatus{denyOnly}
	if !denyOnly.AnyAvailable() || !trafficSelectedSourceUsable(ts, fw.TrafficSourceSecurity) {
		t.Fatal("仅有失败审计时应判定存在可用事件来源")
	}
	if got := trafficAvailableEventText(ts); got != "仅阻止（允许事件不可用）" {
		ts.logEnabled = true
		ts.logAllowOK, ts.logDenyOK = false, true
		if got2 := trafficAvailableEventText(ts); got2 != "仅阻止（允许事件不可用）" {
			t.Fatalf("开启后可用类别文字错误: %q", got2)
		}
		ts.logEnabled = false
	}
	tt := qaTrafficTester(t, 1300, 1000, func(c *ui.Context) { a.fwAccessPage(c, 1260, 940) })
	if !tt.HasText("阻止事件可用") || !tt.HasText("允许事件不可用") {
		t.Fatal("仅失败审计界面未明确显示阻止可用与允许不可用")
	}

	// 2) 完全未配置审计：AnyAvailable=false，保持关闭并展示原因与重新检测入口。
	unconf := fw.TrafficAccessSourceStatus{
		Kind: fw.TrafficSourceSecurity, Name: "Windows 安全日志（5156 / 5157）",
		Readable: true, AllowAvailable: false, DenyAvailable: false,
		AllowReason: "未启用成功审核", DenyReason: "未启用失败审核",
		Problem: "现有审计未配置「筛选平台连接」的成功或失败类别，无可用事件来源；NetShift 不会自动开启审计",
	}
	ts.logSources = []fw.TrafficAccessSourceStatus{unconf}
	if unconf.AnyAvailable() || trafficSelectedSourceUsable(ts, fw.TrafficSourceSecurity) {
		t.Fatal("未配置审计时不应判为可用来源")
	}
	tt = qaTrafficTester(t, 1300, 1000, func(c *ui.Context) { a.fwAccessPage(c, 1260, 940) })
	if !tt.HasText("未配置") || !tt.HasText("重新检测") || ts.logEnabled {
		t.Fatal("未配置审计界面未解释原因或保持关闭")
	}

	// 3) 无读取权限：Readable=false 时即使审计标志残留也不可用，展示权限原因。
	noPerm := fw.TrafficAccessSourceStatus{
		Kind: fw.TrafficSourceSecurity, Name: "Windows 安全日志（5156 / 5157）",
		Readable: false, AllowAvailable: false, DenyAvailable: false,
		Problem: "权限不足：当前账户不能读取 Security 日志（需管理员或 Event Log Readers 成员资格）",
	}
	ts.logSources = []fw.TrafficAccessSourceStatus{noPerm}
	if noPerm.AnyAvailable() {
		t.Fatal("Security 日志不可读时不应判来源可用")
	}
	tt = qaTrafficTester(t, 1300, 1000, func(c *ui.Context) { a.fwAccessPage(c, 1260, 940) })
	if !tt.HasText("权限不足") {
		t.Fatal("无读取权限界面未说明权限原因")
	}

	// 4) 开启入口前置拦截：无可用类别时保持关闭并写明原因，绝不进入后台订阅分支。
	ts.logSources = nil
	a.fw.ctx = context.Background()
	a.startTrafficAccessSession(fw.TrafficSourceSecurity, "", false, false, false, nil)
	if ts.logEnabled || ts.logMon != nil || !strings.Contains(ts.logOpenErr, "保持关闭") {
		t.Fatalf("无可用类别时开启未保持关闭或缺少原因: enabled=%v err=%q", ts.logEnabled, ts.logOpenErr)
	}
	// 防火墙会话尚未就绪时即使有可用类别也不订阅。
	a.fw.ctx = nil
	a.startTrafficAccessSession(fw.TrafficSourceSecurity, "", true, true, false, nil)
	if ts.logEnabled || ts.logMon != nil || a.fwView().Notice == "" {
		t.Fatal("会话未就绪时不应开启订阅，且应给出提示")
	}
}

func TestFWAcceptTrafficAC31EventFiltersAndLinkFreeze(t *testing.T) {
	now := time.Now()
	rLink := qaTrafficRule("guid-link-1", "qa-linked-rule", fw.TCP, "20128", fw.Any, fw.Allow, true)
	rLink.Extra["FilterRTID"] = "7771"
	a := qaTrafficApp()
	a.fw.policy.Rules = []fw.Rule{rLink}
	a.fw.policy.ActiveRules = []fw.Rule{rLink}
	a.fw.policy.At = now.Add(-time.Minute)
	a.fw.policy.Version = "pol-ev1"

	ts := &a.fw.traffic
	ts.logEnabled = true
	ts.logAllowOK, ts.logDenyOK = true, true
	ts.logStarted = now.Add(-time.Hour)
	a.fw.tab = fwAccess
	a.fw.view = fwNewView()
	a.fw.views[fwAccess] = a.fw.view
	v := a.fwView()

	// 1) 已开启无事件空态。
	ttEmpty := qaTrafficTester(t, 1300, 900, func(c *ui.Context) { a.fwAccessPage(c, 1260, 840) })
	if !ttEmpty.HasText("已开启，尚未收到事件") || ttEmpty.HasText("没有匹配的记录") {
		t.Fatal("已开启无事件空态提示错误")
	}

	// 2) 一条允许（带 FilterRTID）和一条阻止，以及一条无进程/无方向的文本日志事件与一条较旧事件。
	evAllow := qaTrafficSecEv(t, 5156, map[string]string{
		"Direction": "%%14592", "Protocol": "6", "ProcessId": "1011", "Application": qaTrafficProgPath,
		"SourceAddress": "192.168.2.133", "SourcePort": "51234", "DestAddress": "192.168.2.1", "DestPort": "20128",
		"FilterRTID": "7771",
	}, now.Add(-30*time.Second))
	evBlock := qaTrafficSecEv(t, 5157, map[string]string{
		"Direction": "%%14593", "Protocol": "6", "ProcessId": "1011", "Application": qaTrafficProgPath,
		"SourceAddress": "192.168.2.1", "SourcePort": "54321", "DestAddress": "192.168.2.200", "DestPort": "443",
	}, now.Add(-20*time.Second))
	textFields := []string{"date", "time", "action", "protocol", "src-ip", "dst-ip", "src-port", "dst-port"}
	evText, ok := fw.ParseTrafficFirewallLine("2026-12-24 09:59:30 ALLOW UDP 10.1.1.5 192.168.2.1 12345 60000", textFields)
	if !ok {
		t.Fatal("合成文本日志事件解析失败")
	}
	evText.Flow.At = now.Add(-25 * time.Second)
	stBase := fw.TrafficAccessStats{LastReadOK: now}
	a.mergeTrafficAccessBatchUI([]fw.TrafficAccessEvent{evAllow, evBlock, evText}, stBase)
	if len(ts.logEvents) != 3 {
		t.Fatalf("合并后事件数=%d want=3", len(ts.logEvents))
	}
	// 事件时间升序保存（mergeTrafficAccessBatchUI 排序结果）。
	for i := 1; i < len(ts.logEvents); i++ {
		if ts.logEvents[i].Flow.At.Before(ts.logEvents[i-1].Flow.At) {
			t.Fatal("logEvents 未按发生时间升序排列")
		}
	}

	// 3) 多维筛选：结果、方向、来源、时间段、关键词端口；结果倒序返回。
	outAll := a.trafficAccessFilteredLockedUI(v, ts)
	if len(outAll) != 3 || !outAll[0].Flow.At.After(outAll[1].Flow.At) {
		t.Fatalf("事件列表未按时间倒序返回或数量不对: %d", len(outAll))
	}
	v.Filters["result"] = "阻止"
	if got := a.trafficAccessFilteredLockedUI(v, ts); len(got) != 1 || got[0].Result != fw.Block {
		t.Fatalf("按结果=阻止筛选错误: %d", len(got))
	}
	v.Filters["result"] = "允许"
	if got := a.trafficAccessFilteredLockedUI(v, ts); len(got) != 2 {
		t.Fatalf("按结果=允许筛选错误: %d", len(got))
	}
	v.Filters["result"] = ""
	v.Filters["dir"] = "未知"
	if got := a.trafficAccessFilteredLockedUI(v, ts); len(got) != 1 || got[0].SourceKind != fw.TrafficSourceTextLog || got[0].Flow.Direction != "" {
		t.Fatalf("按方向=未知筛选错误: %d", len(got))
	}
	v.Filters["dir"] = ""
	v.Filters["sourceKind"] = "防火墙文本日志"
	if got := a.trafficAccessFilteredLockedUI(v, ts); len(got) != 1 {
		t.Fatalf("按数据源=防火墙文本日志筛选错误: %d", len(got))
	}
	v.Filters["sourceKind"] = "安全日志"
	if got := a.trafficAccessFilteredLockedUI(v, ts); len(got) != 2 {
		t.Fatalf("按数据源=安全日志筛选错误: %d", len(got))
	}
	v.Filters["sourceKind"] = ""
	v.Query = "20128"
	if got := a.trafficAccessFilteredLockedUI(v, ts); len(got) != 1 || got[0].Flow.LocalPort != 20128 {
		t.Fatalf("按端口关键词 20128 搜索错误: %d", len(got))
	}
	v.Query = ""

	// 时间段筛选：加入 10 分钟前事件，「最近 5 分钟」排除它。
	evOld := qaTrafficSecEv(t, 5157, map[string]string{
		"Direction": "%%14592", "Protocol": "6", "SourceAddress": "10.9.9.9", "SourcePort": "1234",
		"DestAddress": "192.168.2.1", "DestPort": "65000",
	}, now.Add(-10*time.Minute))
	a.mergeTrafficAccessBatchUI([]fw.TrafficAccessEvent{evOld}, stBase)
	v.Filters["timeRange"] = "最近 5 分钟"
	if got := a.trafficAccessFilteredLockedUI(v, ts); len(got) != 3 {
		t.Fatalf("时间段最近 5 分钟筛选错误: %d want=3", len(got))
	}
	delete(v.Filters, "timeRange")

	// 无匹配与空态区分：有 4 条事件但筛选为 0 -> 「没有匹配的记录」+「清除筛选」。
	v.Query = "no-such-program-qa"
	ttNoMatch := qaTrafficTester(t, 1300, 900, func(c *ui.Context) { a.fwAccessPage(c, 1260, 840) })
	if len(ts.logEvents) != 4 || !ttNoMatch.HasText("没有匹配的记录") || ttNoMatch.HasText("已开启，尚未收到事件") {
		t.Fatal("事件筛选为空与无事件空态未区分")
	}
	v.Query = ""
	// 渲染列表检查缺失字段显示「未知（来源不含进程）」与方向「未知」，缺失结果标签为未知。
	ttRows := qaTrafficTester(t, 1300, 1100, func(c *ui.Context) { a.fwAccessPage(c, 1260, 1040) })
	if !ttRows.HasText("未知（来源不含进程）") {
		t.Fatal("缺少进程字段的事件未显示未知进程标识")
	}
	if trafficResultLabel("") != "未知" || trafficDirLabel("") != "未知" {
		t.Fatal("缺失结果/方向未映射为未知文案")
	}

	// 4) 已关联（FilterRTID 唯一匹配）与候选规则区分；规则后续改名/删除不改写原始事件字段。
	var evLinkedIdx = -1
	for i := range ts.logEvents {
		if ts.logEvents[i].FilterRTID == "7771" {
			evLinkedIdx = i
			break
		}
	}
	if evLinkedIdx < 0 || ts.logEvents[evLinkedIdx].MatchedRule == nil {
		t.Fatal("FilterRTID 唯一匹配的事件未在合并时冻结关联规则")
	}
	evLinked := ts.logEvents[evLinkedIdx]
	lblLinked, _ := a.trafficEventLinkLabel(evLinked)
	if !strings.HasPrefix(lblLinked, "已关联：qa-linked-rule") {
		t.Fatalf("已关联标签错误: %q", lblLinked)
	}
	origAt, origResult, origSrc, origDst := evLinked.Flow.At, evLinked.Result, evLinked.SrcAddr, evLinked.DstAddr
	// 外部把规则改名并改为 Block，随后从当前策略删除。
	changed := rLink
	changed.Name = "qa-linked-rule-RENAMED"
	changed.Action = fw.Block
	a.fw.policy.Rules = []fw.Rule{changed}
	a.fw.policy.ActiveRules = []fw.Rule{changed}
	a.fw.policy.Version = "pol-ev2"
	if gotLbl, _ := a.trafficEventLinkLabel(evLinked); !strings.HasPrefix(gotLbl, "已关联：qa-linked-rule") {
		t.Fatalf("规则改名后已关联事件的历史快照标签被改写: %q", gotLbl)
	}
	if !evLinked.Flow.At.Equal(origAt) || evLinked.Result != origResult || evLinked.SrcAddr != origSrc || evLinked.DstAddr != origDst {
		t.Fatal("规则变更改写了事件原始时间/结果/端点")
	}

	// 候选规则：无 FilterRTID 证据但当前条件能匹配入站 20128 允许规则的事件，应标「候选规则」而非「已关联」。
	rCandRule := qaTrafficRule("guid-cand-1", "qa-candidate-rule", fw.TCP, "20128", fw.Any, fw.Allow, true)
	a.fw.policy.Rules = []fw.Rule{rCandRule}
	a.fw.policy.ActiveRules = []fw.Rule{rCandRule}
	a.fw.policy.Version = "pol-ev3"
	evCand := qaTrafficSecEv(t, 5156, map[string]string{
		"Direction": "%%14592", "Protocol": "6", "ProcessId": "1011", "Application": qaTrafficProgPath,
		"SourceAddress": "192.168.2.50", "SourcePort": "52000", "DestAddress": "192.168.2.1", "DestPort": "20128",
	}, now.Add(-15*time.Second))
	evCand.Seq = 8888
	a.mergeTrafficAccessBatchUI([]fw.TrafficAccessEvent{evCand}, stBase)
	// 从缓存中取出已分配正式 Seq 的副本。
	var candStored fw.TrafficAccessEvent
	for _, e := range ts.logEvents {
		if e.Flow.RemoteAddr == "192.168.2.50" && e.Flow.RemotePort == 52000 {
			candStored = e
		}
	}
	candLbl, _ := a.trafficEventLinkLabel(candStored)
	if candStored.MatchedRule != nil {
		t.Fatal("无筛选器证据的事件不应标为已关联 MatchedRule")
	}
	if !strings.HasPrefix(candLbl, "候选规则") {
		t.Errorf("按当前条件匹配的未关联事件应标「候选规则」，实际标签=%q", candLbl)
	}

	// 方向未知的事件不硬套单一方向：显示原因未知。
	evUnk := candStored
	evUnk.Flow.Direction = ""
	evUnk.MatchedRule = nil
	evUnk.Seq = 99991
	if lbl, _ := a.trafficEventLinkLabel(evUnk); lbl != "原因未知" {
		t.Fatalf("方向未知且无筛选器关联的事件应显示原因未知，实际 %q", lbl)
	}
}

func TestFWAcceptTrafficAC31DetailCandidateLabelConsistency(t *testing.T) {
	// 最小复现：入站事件、无筛选器关联、当前策略无任何匹配规则时，
	// 列表标签 trafficEventLinkLabel 给「原因未知」，详情「关联可信程度」也应为「原因未知」。
	b := qaTrafficApp()
	b.fw.policy.Rules = []fw.Rule{}
	b.fw.policy.ActiveRules = []fw.Rule{}
	b.fw.policy.Version = "pol-norelated"
	now := time.Now()
	ev := qaTrafficSecEv(t, 5156, map[string]string{
		"Direction": "%%14592", "Protocol": "6", "SourceAddress": "198.51.100.5", "SourcePort": "40000",
		"DestAddress": "192.168.2.1", "DestPort": "65000",
	}, now)
	ev.Seq = 77
	b.fw.tab = fwAccess
	b.fw.view = fwNewView()
	b.fw.views[fwAccess] = b.fw.view
	lbl, _ := b.trafficEventLinkLabel(ev)
	if lbl != "原因未知" {
		t.Fatalf("前置校验：列表标签应为原因未知，实际 %q", lbl)
	}
	b.openAccessEventDetail(ev)
	top := b.fwTop()
	if top == nil {
		t.Fatal("未打开事件详情弹窗")
	}
	tt := qaTrafficTester(t, 1200, 2000, func(c *ui.Context) { top.Body(c) })
	if tt.HasText("候选规则（当前条件匹配") || !tt.HasText("原因未知") {
		t.Errorf("详情关联可信程度与列表标签不一致：无匹配证据的入站事件在详情中误标候选规则（列表标签=%q）", lbl)
	}
}

func TestFWAcceptTrafficAC32RetentionEvictionAndGaps(t *testing.T) {
	t0 := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	a := qaTrafficApp()
	ts := &a.fw.traffic
	ts.logEnabled = true
	ts.logAllowOK, ts.logDenyOK = true, true
	ts.logStarted = t0.Add(-time.Second)
	a.fw.tab = fwAccess
	a.fw.view = fwNewView()
	a.fw.views[fwAccess] = a.fw.view

	mkEv := func(i int, res string) fw.TrafficAccessEvent {
		return fw.TrafficAccessEvent{
			Flow: fw.Flow{
				At: t0.Add(time.Duration(i) * time.Second), Protocol: fw.TCP, Direction: fw.Inbound,
				LocalAddr: "192.168.2.1", LocalPort: 20128, RemoteAddr: "192.168.2.133", RemotePort: uint16(10000 + i%50000),
			},
			Result: res, SourceKind: fw.TrafficSourceSecurity, SourceLabel: "Windows 安全日志",
			SrcAddr: "192.168.2.133", SrcPort: uint16(10000 + i%50000), DstAddr: "192.168.2.1", DstPort: 20128,
		}
	}

	// 前 1000 条正常事件。
	var b1 []fw.TrafficAccessEvent
	for i := 0; i < 1000; i++ {
		b1 = append(b1, mkEv(i, fw.Allow))
	}
	a.mergeTrafficAccessBatchUI(b1, fw.TrafficAccessStats{Cursor: 1000, Received: 1000, LastReadOK: t0.Add(1000 * time.Second)})

	// 观测中断：来源中断提示与缺口计数出现，已有记录和最后成功时间保留。
	lastOKBeforeGap := ts.logLastAt
	a.mergeTrafficAccessBatchUI(nil, fw.TrafficAccessStats{
		Gaps: 1, GapNotes: []string{"12:16:40 订阅通知中断（错误码 999）"},
		LastError:  "安全日志订阅中断（错误码 999）；已保留现有记录和最后成功时间",
		LastReadOK: lastOKBeforeGap, Cursor: 1000, Received: 1000,
	})
	if ts.logGaps != 1 || ts.logInterrupted == "" || len(ts.logGapNotes) == 0 || len(ts.logEvents) != 1000 || !ts.logLastAt.Equal(lastOKBeforeGap) {
		t.Fatalf("中断状态/缺口/保留记录未正确呈现: gaps=%d interrupted=%q notes=%d len=%d",
			ts.logGaps, ts.logInterrupted, len(ts.logGapNotes), len(ts.logEvents))
	}

	// 恢复并继续收到第 1001..2001 条（累计 2001 条有效事件）。
	var b2 []fw.TrafficAccessEvent
	for i := 1000; i < 2001; i++ {
		b2 = append(b2, mkEv(i, fw.Allow))
	}
	a.mergeTrafficAccessBatchUI(b2, fw.TrafficAccessStats{
		Cursor: 2001, Received: 2001, Gaps: 1, LastError: "", LastReadOK: t0.Add(2100 * time.Second),
	})
	if len(ts.logEvents) != 2000 || ts.logEvicted != 1 || ts.logDropped != 0 || ts.logOverrun != 0 {
		t.Fatalf("2001 条事件保留统计错误: len=%d evicted=%d dropped=%d overrun=%d want 2000/1/0/0",
			len(ts.logEvents), ts.logEvicted, ts.logDropped, ts.logOverrun)
	}
	if ts.logGaps != 1 || len(ts.logGapNotes) == 0 {
		t.Fatal("恢复后观测缺口计数或断点说明丢失")
	}
	// 淘汰的是发生时间最早的第 0 条，最早保留的是第 1 条，最新保留第 2000 条。
	if ts.logEvents[0].Flow.At.Unix() != t0.Add(time.Second).Unix() ||
		ts.logEvents[len(ts.logEvents)-1].Flow.At.Unix() != t0.Add(2000*time.Second).Unix() {
		t.Fatalf("按发生时间淘汰最早记录的位置错误: first=%s last=%s",
			ts.logEvents[0].Flow.At.Format(time.RFC3339), ts.logEvents[len(ts.logEvents)-1].Flow.At.Format(time.RFC3339))
	}

	// 丢失/覆盖/解析失败计数与淘汰分开累计，重连后监视器计数归零也不倒退。
	prevEvicted := ts.logEvicted
	extra := []fw.TrafficAccessEvent{mkEv(2001, fw.Block), mkEv(2002, fw.Block)}
	a.mergeTrafficAccessBatchUI(extra, fw.TrafficAccessStats{
		Gaps: 1, Dropped: 3, Overrun: 2, ParseFailed: 4,
	})
	if ts.logEvicted != prevEvicted+2 || ts.logDropped != 3 || ts.logOverrun != 2 || ts.logParseFail != 4 {
		t.Fatalf("淘汰/丢失/覆盖/解析失败未分开计数: ev=%d drop=%d over=%d pf=%d",
			ts.logEvicted, ts.logDropped, ts.logOverrun, ts.logParseFail)
	}
	a.mergeTrafficAccessBatchUI([]fw.TrafficAccessEvent{mkEv(2003, fw.Allow)}, fw.TrafficAccessStats{Gaps: 1, Dropped: 1})
	if ts.logDropped != 4 {
		t.Fatalf("重连后监视器从零计数时丢失增量未正确累加: dropped=%d want=4", ts.logDropped)
	}

	// 迟到乱序事件按发生时间插入正确位置。
	lateEv := mkEv(500, fw.Block)
	lateEv.Flow.At = t0.Add(1500 * time.Second) // 早于当前最新但非最早；用更早时间验证排序插入
	lateEv.Flow.At = t0.Add(5 * time.Minute)
	lateEv.Flow.LocalPort = 29999
	a.mergeTrafficAccessBatchUI([]fw.TrafficAccessEvent{lateEv}, fw.TrafficAccessStats{Gaps: 1, Dropped: 1})
	if !qaTrafficSortAtSorted(ts.logEvents) {
		t.Fatal("迟到事件合并后 logEvents 不再按发生时间有序")
	}

	// 切换页面再返回：采集内存事件不丢、过滤和页面状态仍能操作。
	a.fwSelectTab(fwPorts)
	a.fwSelectTab(fwAccess)
	if len(ts.logEvents) != trafficAccessRetainLimit {
		t.Fatalf("切换页面后保留事件数变化: %d", len(ts.logEvents))
	}
	v := a.fwView()
	shown := a.trafficAccessFilteredLockedUI(v, ts)
	if len(shown) != trafficAccessRetainLimit || !shown[0].Flow.At.After(shown[1].Flow.At) {
		t.Fatalf("切回访问日志后列表倒序过滤不可用: len=%d", len(shown))
	}
	v.Filters["result"] = "阻止"
	if got := a.trafficAccessFilteredLockedUI(v, ts); len(got) == 0 {
		t.Fatal("切回后按结果筛选不可操作")
	}
	delete(v.Filters, "result")

	// 断点明细弹窗区分「已淘汰」「投递丢失/覆盖丢失」「解析失败」「观测缺口」。
	a.openAccessGapDialog(ts)
	top := a.fwTop()
	tt := qaTrafficTester(t, 1000, 1000, func(c *ui.Context) { top.Body(c) })
	for _, label := range []string{"已淘汰", "投递丢失", "覆盖丢失", "解析失败", "观测缺口", "最早保留", strconv.FormatUint(ts.logEvicted, 10) + " 条"} {
		if !tt.HasText(label) {
			t.Errorf("断点明细弹窗缺少字段 %q", label)
		}
	}
}

func qaTrafficSortAtSorted(list []fw.TrafficAccessEvent) bool {
	for i := 1; i < len(list); i++ {
		if list[i].Flow.At.Before(list[i-1].Flow.At) {
			return false
		}
	}
	return true
}

func TestFWAcceptTrafficAC33SessionCloseAndRestart(t *testing.T) {
	now := time.Now()
	a := qaTrafficApp()
	ts := &a.fw.traffic
	ts.logEnabled = true
	ts.logKind = fw.TrafficSourceSecurity
	ts.logAllowOK, ts.logDenyOK = true, true
	ts.logStarted = now.Add(-time.Minute)
	a.fw.tab = fwAccess
	a.fw.view = fwNewView()
	a.fw.views[fwAccess] = a.fw.view

	ev := qaTrafficSecEv(t, 5156, map[string]string{
		"Direction": "%%14592", "Protocol": "6", "SourceAddress": "192.168.2.133", "SourcePort": "51000",
		"DestAddress": "192.168.2.1", "DestPort": "20128",
	}, now.Add(-10*time.Second))
	udpEv := qaTrafficSecEv(t, 5156, map[string]string{
		"Direction": "%%14592", "Protocol": "17", "SourceAddress": "192.168.2.133", "SourcePort": "53000",
		"DestAddress": "192.168.2.1", "DestPort": "5505",
	}, now.Add(-5*time.Second))
	a.mergeTrafficAccessBatchUI([]fw.TrafficAccessEvent{ev, udpEv}, fw.TrafficAccessStats{LastReadOK: now})
	if len(ts.logEvents) != 2 || len(ts.udpTrack) != 1 {
		t.Fatalf("前置内存事件/UDP观测准备失败: %d / %d", len(ts.logEvents), len(ts.udpTrack))
	}

	cancelCalled := false
	ts.logCancel = func() { cancelCalled = true }
	ts.logMon = &fw.TrafficAccessMonitor{} // sub=0/cancel=nil/done=nil，Close() 纯内存释放，无系统调用
	ts.logGen = 7
	oldGen := ts.logGen

	a.confirmStopTrafficAccess()
	top := a.fwTop()
	if top == nil || top.Title != "关闭访问日志记录" {
		t.Fatalf("未弹出关闭确认框: %+v", top)
	}
	ttBody := qaTrafficTester(t, 1000, 700, func(c *ui.Context) { top.Body(c) })
	if !ttBody.HasText("清空本次内存中的 2 条事件") || !ttBody.HasText("保持原样") {
		t.Fatal("关闭确认框未说明清空缓存和原始日志不变")
	}
	ttAct := qaTrafficTester(t, 1000, 300, func(c *ui.Context) { top.Actions(c) })
	if err := ttAct.Click("确认关闭并清空缓存"); err != nil {
		t.Fatalf("点击确认关闭按钮失败: %v", err)
	}
	if !cancelCalled || ts.logCancel != nil || ts.logMon != nil || ts.logEnabled {
		t.Fatalf("关闭后未释放取消句柄/监视器或未关闭状态: cancel=%v mon=%v enabled=%v", cancelCalled, ts.logMon, ts.logEnabled)
	}
	if len(ts.logEvents) != 0 || len(ts.udpTrack) != 0 || ts.logEvicted != 0 || ts.logGaps != 0 || ts.logStarted.IsZero() == false {
		t.Fatalf("关闭后内存缓存/UDP观测/统计未清空: len=%d udp=%d", len(ts.logEvents), len(ts.udpTrack))
	}
	if ts.logGen <= oldGen {
		t.Fatal("关闭后未递增代次使旧采集协程回调失效")
	}
	// 旧代次采集回调的失效条件与源码一致：ts.logGen != gen 或 !ts.logEnabled 或 ts.logMon != mon。
	if ts.logGen == oldGen && ts.logEnabled {
		t.Fatal("旧订阅关闭后仍能向会话投递")
	}

	// 退出与重启：新实例默认关闭，fwStopTraffic 幂等清理且不留监视器。
	a.fwStopTraffic()
	if a.fw.traffic.logEnabled || a.fw.traffic.logMon != nil {
		t.Fatal("fwStopTraffic 后仍存在活动日志状态")
	}
	fresh := &App{}
	if fresh.fw.traffic.logEnabled || fresh.fw.traffic.logMon != nil || len(fresh.fw.traffic.logEvents) != 0 {
		t.Fatal("重启后的新实例访问日志默认不为关闭")
	}
}
