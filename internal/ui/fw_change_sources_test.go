//go:build windows

package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

// 使用真实快捷配置和预览渲染；只注入内存中的端口、计划和执行结果。
func TestFWAcceptQuickSourceChanges(t *testing.T) {
	forEachPortReviewSize(t, func(t *testing.T, a *App, w, h int) {
		g, _ := qaViewPortGroup(qaTrafficProgPath, "node.exe", 85756, "0.0.0.0", 20128, fw.TCP)
		g.Bindings[0].Flow.RemoteAddr = "0.0.0.0"
		a.fw.traffic.ports = []trafficPortGroup{g}
		a.fw.traffic.portsAt = time.Now()
		a.fwOpenQuick(fw.Request{Kind: fw.Change, Origin: a.quickOriginsForGroup(g, "")})
		d := a.fwQuickDraft()
		if d == nil {
			t.Fatal("没有打开快捷配置")
		}
		tt := ui.NewTester(a.MainView, w, h)
		tt.Frame()
		click := func(label string) {
			t.Helper()
			if err := tt.Click(label); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
		}
		click("目标权限 VMnet8")
		click("添加允许的 IP/网段")
		box := bounds(t, tt, "允许来源 IP 或网段 VMnet8")
		tt.ClickAt(box.X+12, box.Y+box.H/2)
		tt.Type("192.168.2.196")
		tt.Frame()
		if d.previewBlocker != "" {
			t.Fatal(d.previewBlocker)
		}
		captureFWDialog(t, tt, fmt.Sprintf("source-input-%d", w))
		req, problem := a.quickAdvancedRequest(d)
		if problem != "" || len(req.Steps) != 1 || req.Steps[0].Exclusive {
			t.Fatalf("追加草稿：%v %s", req.Steps, problem)
		}
		a.restoreQuickSteps(d, req)
		row := d.rows[trafficNormGUID(qaTrafficVMGUID)]
		if row.mode != quickAddSources || row.remoteText != "192.168.2.196" {
			t.Fatal("高级编辑返回后丢失追加意图")
		}
		steps, notes := a.buildQuickSteps(d, true)
		s := qaViewOfflinePreviewSession(t, a, d.request(steps, notes))
		tt.Frame()
		if len(s.plan.Steps) != 1 || s.confirmDisabledReason() != "" || len(s.plan.Conflicts) != 0 ||
			!tt.HasText("其他来源的现有权限保持不变") || tt.HasText("ms-resource") {
			t.Fatalf("追加预览异常：%s %+v", s.confirmDisabledReason(), s.plan.Conflicts)
		}
		r := s.plan.Steps[0].After
		if r.Action != fw.Allow || r.Program != qaTrafficProgPath || r.RemoteAddr != "192.168.2.196" ||
			r.LocalAddr != "192.168.2.1" || r.Protocol != fw.TCP || r.LocalPort != "20128" ||
			len(r.Interfaces) != 1 || trafficNormGUID(r.Interfaces[0]) != trafficNormGUID(qaTrafficVMGUID) {
			t.Fatalf("限定范围发生变化：%+v", r)
		}
		for _, label := range []string{"返回修改", "确认应用"} {
			b := bounds(t, tt, label)
			if b.X < 0 || b.Y < 0 || b.X+b.W > float32(w) || b.Y+b.H > float32(h) {
				t.Fatalf("操作越界 %s: %+v", label, b)
			}
		}
		captureFWDialog(t, tt, fmt.Sprintf("source-add-%d", w))
		a.fw.reading = true
		tt.Frame()
		if s.confirmDisabledReason() != fwPolicyChecking || s.dlg.Error != "" {
			t.Fatal("刷新应暂停确认并显示等待提示")
		}
		a.fw.reading = false
		tt.Frame()
		if s.confirmDisabledReason() != "" {
			t.Fatal("刷新结束后确认仍被禁用")
		}
		click("返回修改")
		click("目标权限 VMnet8")
		click("仅允许指定 IP/网段")
		if row.remoteText != "192.168.2.196" {
			t.Fatal("切换目标后来源输入被清空")
		}
		steps, notes = a.buildQuickSteps(d, true)
		s = qaViewOfflinePreviewSession(t, a, d.request(steps, notes))
		tt.Frame()
		if s.confirmDisabledReason() == "" || tt.HasText("只添加允许规则") {
			t.Fatal("应要求明确处理其他来源")
		}
		click("阻止其他来源访问")
		if s.confirmDisabledReason() != "" || len(s.plan.Steps) != 2 {
			t.Fatalf("独占预览异常：%s", s.confirmDisabledReason())
		}
		tt.Frame()
		captureFWDialog(t, tt, fmt.Sprintf("source-exclusive-%d", w))
		s.execSteps = s.plan.Steps
		s.running, s.progressDone, s.progressTotal = true, 1, len(s.execSteps)
		s.progressLabel = "核对并撤销本组已写入的修改"
		s.syncStage()
		tt.Frame()
		if !tt.HasText(s.progressLabel) || !tt.HasText("已处理 1 / 2 项") || !tt.HasText("停止后续步骤") {
			t.Fatal("回退时未显示当前阶段、已处理数量和停止入口")
		}
		captureFWDialog(t, tt, fmt.Sprintf("source-progress-%d", w))
		s.firstIssue = "VMnet8 的网络归属已变化"
		a.fwFinishChange(s, fw.ChangeExecOutcome{Started: true, Snapshot: fw.Snapshot{ID: "mock-vm8"}, Results: []fw.Result{
			{StepID: s.execSteps[0].ID, Status: fw.ChangeCompensate, Written: true, Compensated: true, Problem: s.firstIssue + "；已撤销新增规则"},
			{StepID: s.execSteps[1].ID, Status: fw.ChangeNotRun, Problem: "前置步骤失败"},
		}})
		tt.Frame()
		if !tt.HasText("已恢复原有设置") || !tt.HasText(s.firstIssue) || tt.HasText("已补偿") || tt.HasText("访问验证") || a.fw.writing ||
			!strings.Contains(fwResultObject(&s.execSteps[0], 0), "阻止其他 IPv4") {
			t.Fatal("回退结果缺少原始原因或实际操作")
		}
		captureFWDialog(t, tt, fmt.Sprintf("source-restored-%d", w))
		click("返回修改")
		if a.fwQuickDraft() != d || row.remoteText != "192.168.2.196" || row.mode != quickOnlySources {
			t.Fatal("回退后没有保留草稿")
		}
	})
}

func TestFWAcceptQuickAddDualStack(t *testing.T) {
	a, d := qaPortQuickUDP(t, qaTrafficVMGUID, "")
	row := d.rows[trafficNormGUID(qaTrafficVMGUID)]
	row.mode, row.remoteText, row.selected = quickAddSources, "192.168.2.196", true
	steps, _ := a.buildQuickSteps(d, true)
	if len(steps) != 1 || steps[0].After.Action != fw.Allow || steps[0].Exclusive {
		t.Fatal("双栈追加 IPv4 不应封锁 IPv6")
	}
	row.remoteText += ",2001:db8:2::196"
	steps, _ = a.buildQuickSteps(d, true)
	if len(steps) != 2 || steps[0].Group != steps[1].Group || steps[1].After.Action != fw.Allow ||
		steps[1].After.LocalAddr != "2001:db8:2::1" || steps[1].After.RemoteAddr != "2001:db8:2::196" {
		t.Fatalf("双栈追加范围：%+v", steps)
	}
}
