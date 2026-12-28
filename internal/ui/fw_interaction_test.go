//go:build windows

package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

// 只驱动构造读数和 MyGo 控件，不启动采样、日志订阅或策略写入。
func TestFWAcceptDialogKeyboardReturn(t *testing.T) {
	a := polishFixture(t, fwRules)
	tt := ui.NewTester(a.MainView, 680, 540)
	key := func(k ui.Key) { tt.Key(0, k); tt.Frame(); tt.Frame() }
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	for i := 0; i < 16 && !tt.Focused("新增规则"); i++ {
		key(ui.KeyTab)
	}
	if !tt.Focused("新增规则") {
		t.Fatal("键盘无法定位新增规则")
	}
	key(ui.KeyEnter)
	if !tt.Focused("取消") || a.fwTop() == nil {
		t.Fatal("弹窗默认焦点应为取消")
	}
	key(ui.KeyEscape)
	if !tt.Focused("新增规则") || a.fwTop() != nil {
		t.Fatal("关闭后未恢复到新增规则")
	}
	a.fwOpenEditorForRule(a.fw.policy.Rules[0])
	tt.Frame()
	if err := tt.Click("规则名称"); err != nil {
		t.Fatal(err)
	}
	tt.Type("已修改")
	tt.Frame()
	original := a.fwTop()
	if !original.Dirty() {
		t.Fatal("未识别规则名变化")
	}
	key(ui.KeyEscape)
	if !tt.Focused("继续编辑") {
		t.Fatal("没有默认保留草稿")
	}
	key(ui.KeyEscape)
	if a.fwTop() != original || !tt.Focused("规则名称") || !strings.Contains(a.fw.rules.editor.primary().Name, "已修改") {
		t.Fatal("关闭子弹窗未保留草稿和输入焦点")
	}
	// 再次打开确认窗口时更换焦点目标，确保句柄绑定本次控件而非上次输入框。
	for _, label := range []string{"规则本地端口", "规则名称"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !tt.Focused(label) {
			t.Fatalf("未聚焦 %s", label)
		}
		key(ui.KeyEscape)
		if !tt.Focused("继续编辑") {
			t.Fatal("重复打开子窗口时默认焦点错误")
		}
		key(ui.KeyEscape)
		if a.fwTop() != original || !tt.Focused(label) {
			t.Fatalf("未恢复到本次输入框 %s", label)
		}
	}
}

func TestFWAcceptPreviewReturnAndVersion(t *testing.T) {
	a := polishFixture(t, fwRules)
	r := a.fw.policy.Rules[0]
	a.fwOpenEditorForRule(r)
	parent, ed := a.fwTop(), a.fw.rules.editor
	ed.primary().Description = "保留草稿"
	after := fw.CloneRule(*ed.primary())
	req := fw.Request{Kind: fw.Edit, Steps: []fw.Step{{ID: "edit", Kind: fw.Edit, Before: &r, After: &after}}}
	tt := ui.NewTester(a.MainView, 680, 540)
	s := qaViewOfflinePreviewSession(t, a, req)
	tt.Frame()
	a.fw.tags.Version = "new-tags"
	tt.Frame()
	if !tt.HasText("本次预览已失效") || s.confirmDisabledReason() == "" {
		t.Fatal("标签变化未使预览失效")
	}
	captureFWDialog(t, tt, "preview-invalid-680")
	if err := tt.Click("返回修改"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.fwTop() != parent || a.fw.rules.editor != ed || ed.primary().Description != "保留草稿" || a.fwChangeCurrent(s) {
		t.Fatal("未返回同一草稿或旧会话仍可更新界面")
	}
	a.fwCloseAll()
	s = qaViewOfflinePreviewSession(t, a, fw.Request{Kind: fw.Delete, Steps: []fw.Step{{ID: "remove", Kind: fw.Delete, Before: &r}}})
	a.fw.policy.Version = "new-policy"
	tt.Frame()
	if !tt.HasText("本次预览已失效") || s.confirmDisabledReason() == "" || tt.HasText("返回高级编辑") {
		t.Fatal("删除预览可沿用旧版本或错误地转为编辑")
	}
	cancelled := false
	s.retryStop = func() { cancelled = true }
	a.fwPop()
	if !cancelled || a.fwChangeCurrent(s) || a.fw.rules.editor != nil {
		t.Fatal("离开预览后残留旧任务")
	}
	a.fwOpenProfiles()
	st := a.fw.rules.profiles
	st.items[0].enabledSel = "关闭防护"
	s = qaViewOfflinePreviewSession(t, a, fw.Request{Kind: fw.Settings, Steps: st.buildSteps()})
	a.fwChangeBackToEditor(s)
	if a.fw.rules.profiles != st || len(st.buildSteps()) != 1 || a.fw.rules.editor != nil {
		t.Fatal("防护设置预览返回后更换了编辑对象")
	}
}

func TestFWAcceptPreWriteFailureKeepsForm(t *testing.T) {
	a := polishFixture(t, fwRules)
	r := a.fw.policy.Rules[0]
	a.fwOpenEditorForRule(r)
	ed, form := a.fw.rules.editor, a.fwTop()
	ed.primary().Description = "保留这项修改"
	after := fw.CloneRule(*ed.primary())
	s := qaViewOfflinePreviewSession(t, a, fw.Request{Kind: fw.Edit, Steps: []fw.Step{{ID: "edit", Kind: fw.Edit, Before: &r, After: &after}}})
	s.execSteps = s.req.Steps
	a.fwFinishChange(s, fw.ChangeExecOutcome{
		Snapshot: fw.Snapshot{ID: "reserved-but-not-saved"}, PreWriteErr: "模拟快照保存失败",
		Results: []fw.Result{{StepID: "edit", Status: fw.ChangeNotRun}},
	})
	tt := ui.NewTester(a.MainView, 680, 540)
	tt.Frame()
	if s.snapshotID != "" || s.execSnap.ID != "" || tt.HasText("访问验证") || tt.HasText("重新验证") || !tt.HasText("模拟快照保存失败") {
		t.Fatal("尚未保存的备份不应提供验证入口")
	}
	if err := tt.Click("返回修改"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.fwTop() != form || a.fw.rules.editor != ed || ed.primary().Description != "保留这项修改" {
		t.Fatal("写前失败后未保留原表单")
	}
	tagFailure := &fwChangeSession{
		execSteps: []fw.Step{{Kind: fw.Labels}}, results: []fw.Result{{Status: fw.ChangeTagFail, Written: true}},
	}
	if got := tagFailure.stats(); got.TagFailed != 1 || got.Failed != 0 || got.Unverified != 0 {
		t.Fatalf("纯标签写入失败应单独统计一次：%+v", got)
	}
}

func TestFWAcceptResultTransitions(t *testing.T) {
	for _, size := range [][2]int{{680, 540}, {1020, 620}, {1560, 900}} {
		w, h := size[0], size[1]
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			a := polishFixture(t, fwRules)
			r := a.fw.policy.Rules[0]
			s := qaViewOfflinePreviewSession(t, a, fw.Request{Kind: fw.Delete, Steps: []fw.Step{{ID: "remove", Kind: fw.Delete, Before: &r}}})
			tt := ui.NewTester(a.MainView, w, h)
			s.auxErr = "模拟启动失败"
			tt.Frame()
			if s.dlg.Error != s.auxErr || a.fwView().Notice != "" {
				t.Fatal("未在预览中显示启动错误")
			}
			s.auxErr = ""
			s.running = true
			s.execSteps = []fw.Step{{ID: "ok", Kind: fw.Edit, After: &r}, {ID: "timeout", Kind: fw.Edit, After: &r}, {ID: "bad", Kind: fw.Disable, Before: &r}}
			s.progressTotal = 3
			s.syncStage()
			tt.Frame()
			if !tt.HasText("正在应用变更") || !tt.HasText("停止后续步骤") {
				t.Fatal("进度页标题或操作不完整")
			}
			out := fw.ChangeExecOutcome{Started: true, Results: []fw.Result{
				{StepID: "ok", Status: fw.ChangeVerifOK, Verified: true, Written: true, Rule: &r},
				{StepID: "timeout", Status: fw.ChangeVerifTO, Written: true, Problem: "模拟超时"},
				{StepID: "bad", Status: fw.ChangeApplyFail, Problem: "模拟权限错误"},
			}}
			out.Snapshot = fw.Snapshot{ID: "mock-result-id", Results: out.Results}
			a.fwFinishChange(s, out)
			tt.Frame()
			tt.Frame()
			if s.dlg.Title != "变更结果" || s.dlg.Cancel != "关闭" || tt.HasText("正在处理") || tt.HasText("mock-result-id") ||
				tt.HasText("已补偿 0") || !tt.HasText("失败 1 项") || !tt.HasText("待验证 1 项") || !tt.HasText("已验证 1 项") {
				t.Fatal("结果页标题、统计或信息层级不正确")
			}
			if order := s.resultOrder(); order[0] != 1 || order[1] != 2 || order[2] != 0 || s.results[0].StepID != "ok" {
				t.Fatal("未将待处理结果置顶或修改了真实执行顺序")
			}
			for _, label := range []string{"关闭", "查看历史", "重试未完成项", "访问验证"} {
				box := bounds(t, tt, label)
				if box.X < 0 || box.Y < 0 || box.X+box.W > float32(w) || box.Y+box.H > float32(h) {
					t.Fatalf("%s 操作越界：%v", label, box)
				}
			}
			captureFWDialog(t, tt, fmt.Sprintf("change-result-%d", w))
			if err := tt.Click("查看原因"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !tt.HasText("模拟超时") || a.fw.writing {
				t.Fatal("排序后打开的结果与所选行不一致")
			}
		})
	}
}

func TestFWAcceptConnectionAndLogReview(t *testing.T) {
	for _, size := range [][2]int{{680, 540}, {1020, 620}, {1560, 900}} {
		w, h := size[0], size[1]
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			a := polishFixture(t, fwConnections)
			ts := &a.fw.traffic
			v := a.fwView()
			tt := ui.NewTester(a.MainView, w, h)
			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				tt.Frame()
			}
			first := v.flow.selected
			if !tt.HasText("PID 9009") {
				t.Fatal("同名进程缺少 PID")
			}
			click("更多筛选")
			click("暂停显示")
			ts.connsErr = "模拟中断"
			tt.Frame()
			tt.Frame()
			hub := bounds(t, tt, "进程连接明细")
			if hub.Y+hub.H > bounds(t, tt, "流向动画").Y || hub.H < 80 {
				t.Fatalf("暂停及错误状态裁切中心卡片：%v", hub)
			}
			captureFWDialog(t, tt, fmt.Sprintf("flow-pause-error-%d", w))
			ts.connsErr = ""
			ts.paused = false
			for i := range ts.conns {
				if connIdentity(&ts.conns[i]) == first {
					ts.conns = append(ts.conns[:i], ts.conns[i+1:]...)
					break
				}
			}
			tt.Frame()
			if v.flow.selected != first || !tt.HasText("原进程已结束") {
				t.Fatal("消失的进程被另一个同名实例替换")
			}
			click("indexer.exe（PID 9009）")
			if v.flow.selected.pid != 9009 {
				t.Fatal("未能手动切换进程")
			}
			row := ts.conns[0]
			row.NICByAddr = true
			a.openConnDetail(row)
			tt.Frame()
			if !tt.HasText("按地址推断") {
				t.Fatal("连接详情省略了归属依据")
			}
			click("关闭")
			row.Released = true
			a.openConnRelatedRules(row)
			if a.fw.tab != fwConnections || a.fwTop() != nil {
				t.Fatal("回收记录仍可跳转关联规则")
			}
			a.fwSelectTab(fwAccess)
			ts.logKind = fw.TrafficSourceSessions
			ts.logSources = []fw.TrafficAccessSourceStatus{{Kind: fw.TrafficSourceSessions, Readable: true}}
			event := fw.TrafficAccessEvent{Seq: 1, SourceKind: fw.TrafficSourceSessions, Result: fw.TrafficEstablished,
				Flow: fw.Flow{At: time.Now(), Protocol: fw.TCP, LocalAddr: "192.0.2.10", LocalPort: 50000, RemoteAddr: "192.0.2.50", RemotePort: 8443}}
			ts.logEvents = []fw.TrafficAccessEvent{event}
			ts.logInterrupted = "模拟中断"
			a.fwView().Query = "8443"
			tt.Frame()
			if tt.HasText("记录中") || !tt.HasText("来源中断") || a.fwView().Shown != 1 {
				t.Fatal("日志状态或远端端口筛选错误")
			}
			click("记录选项")
			menu := tt.Menu()
			tt.CloseMenu()
			if !slices.Contains(menu, "只读重新检测来源") || slices.Contains(menu, "切换数据源") {
				t.Fatalf("单一来源的菜单不正确: %v", menu)
			}
			a.openAccessEnableDialog(true)
			if a.fwTop() != nil || len(ts.logEvents) != 1 {
				t.Fatal("只有当前来源时不应提供清空切换")
			}
			a.fwView().Notice = ""
			ts.logProbeErr = "来源检测中断，请重新检测"
			ts.logOpening = true
			tt.Frame()
			if !tt.HasText("正在重新连接") || tt.HasText("访问日志已关闭") || !tt.HasText("192.0.2.50:8443") ||
				tt.HasText(ts.logProbeErr) || tt.HasText("上次来源检测失败") || tt.HasText("来源中断") {
				t.Fatal("重连状态与旧提示冲突或已有记录不可见")
			}
			captureFWDialog(t, tt, fmt.Sprintf("log-reconnecting-%d", w))
			ts.logOpening = false
			tt.Frame()
			if !tt.HasText("上次来源检测失败") || !tt.HasText("来源中断") {
				t.Fatal("重连结束后丢失独立的检测结果")
			}
			click("上次来源检测失败")
			if !tt.HasText(ts.logProbeErr) || ts.logProbing || ts.logMon != nil {
				t.Fatal("查看历史原因不应启动检测或记录")
			}
			click("关闭")
			captureFWDialog(t, tt, fmt.Sprintf("log-interrupted-%d", w))
			rules, detail := bounds(t, tt, "规则"), bounds(t, tt, "详情")
			if rules.W != detail.W || rules.X+rules.W > detail.X || detail.X+detail.W > float32(w)-10 {
				t.Fatalf("行内操作重叠或未等宽：%v %v", rules, detail)
			}
			click("详情")
			click("查看判定依据")
			if !tt.HasText("进程 ID") || !tt.HasText("未知") {
				t.Fatal("事件详情缺失字段未明确标注")
			}
			click("关闭")
			click("规则")
			if a.fwTop() == nil || a.fwTop().Title != "选择查询方向" {
				t.Fatal("未知方向未提供查询选择")
			}
			click("按出站查规则")
			if a.fw.tab != fwRules || a.fwView().Source.Flows[0].RemotePort != 8443 {
				t.Fatal("规则查询丢失观察端口")
			}
			a.fwBack()
			event.Flow.Protocol = ""
			a.jumpEventRules(event, fw.Outbound)
			if !strings.Contains(a.fwView().Source.Summary, "协议未知") || a.fwView().Source.Flows[0].Protocol != "" {
				t.Fatal("缺少协议时虚构了 TCP")
			}
		})
	}
}

func TestFWAcceptUDPEndpointLayout(t *testing.T) {
	for _, size := range [][2]int{{680, 540}, {1020, 620}, {1560, 900}} {
		w, h := size[0], size[1]
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			a := polishFixture(t, fwConnections)
			v, ts := a.fwView(), &a.fw.traffic
			v.flow.mode = connListMode
			r := ts.conns[0]
			r.Flow.LocalAddr = "2001:db8:aaaa:bbbb:cccc:dddd:eeee:ffff"
			r.Flow.RemoteAddr = "2001:db8:1111:2222:abcd:2345:6789:cdef"
			r.Flow.LocalPort = 20128
			r.Flow.Direction, r.Flow.Protocol, r.Flow.Family = "", fw.UDP, fw.IPv6
			r.IsUDP, r.ObservedAt, r.StateText = true, r.Flow.At, "UDP 通信观测"
			ts.conns = []trafficConnRow{r}
			want := r.StateText
			if w >= 1020 {
				want += " " + trafficShortTime(r.ObservedAt)
			}
			local := fw.FormatTrafficEndpoint(r.Flow.LocalAddr, r.Flow.LocalPort)
			var textW, endpointW, lineH float32
			tt := ui.NewTester(func(c *ui.Context) {
				a.MainView(c)
				textW, _ = c.MeasureText(0, ui.Span{Text: want, Size: bodySize - 1})
				endpointW, lineH = c.MeasureText(0, ui.Span{Text: local, Font: monoFont, Size: bodySize})
			}, w, h)
			tt.Frame()
			z := mainWindowZoom(float32(w), float32(h))
			if box := bounds(t, tt, want); box.W+1 < textW*z {
				t.Fatalf("状态列放不下完整文字：%v 需要 %.2f", box, textW*z)
			}
			captureFWDialog(t, tt, fmt.Sprintf("udp-status-%d", w))
			if err := tt.Click("规则"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			box := bounds(t, tt, local)
			if a.fwTop() == nil || box.W+1 < endpointW*z || box.H > lineH*z+1 || box.X+box.W > float32(w)-16 {
				t.Fatalf("方向弹窗 IPv6 端点被拆分或裁切: %v，需要 %.2f × %.2f", box, endpointW*z, lineH*z)
			}
			captureFWDialog(t, tt, fmt.Sprintf("udp-direction-%d", w))
			a.fwPop()
			tt.Frame()
			if err := tt.Click("详情"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !tt.HasText(trafficFullTime(r.ObservedAt)) || !tt.HasText(local) {
				t.Fatal("未在连接详情保留完整观测时间和端点")
			}
			captureFWDialog(t, tt, fmt.Sprintf("udp-evidence-%d", w))
		})
	}
}

func TestFWAcceptReadAnchor(t *testing.T) {
	v := fwNewView()
	v.Scroll.Y = 2*(rowH+11) + 5
	rows := []fw.TrafficAccessEvent{{Seq: 3}, {Seq: 2}, {Seq: 1}}
	fwKeepReadingRow(v, rows)
	fwKeepReadingRow(v, append([]fw.TrafficAccessEvent{{Seq: 4}}, rows...))
	if v.Scroll.Y != 3*(rowH+11)+5 {
		t.Fatal("新增日志改变了阅读位置")
	}
	v.ResetScroll()
	fwKeepReadingRow(v, rows)
	if v.Scroll.Y != 0 || v.anchor.key != nil {
		t.Fatal("主动更改筛选未解除位置固定")
	}
}
