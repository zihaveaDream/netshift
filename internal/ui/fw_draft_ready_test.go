//go:build windows

package ui

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

func TestFWAcceptQuickDraftReadiness(t *testing.T) {
	forEachPortReviewSize(t, func(t *testing.T, a *App, w, h int) {
		s := &a.fw
		g, _ := qaViewPortGroup(qaTrafficProgPath, "node.exe", 85756, "0.0.0.0", 20128, fw.TCP)
		s.traffic.ports = []trafficPortGroup{g}
		s.traffic.portsAt = time.Now()
		policy, tags := s.policy, s.tags
		s.reading, s.policy, s.tags = true, fw.Policy{}, fw.TagIndex{}
		a.fwOpenQuick(fw.Request{Kind: fw.Change, Origin: a.quickOriginsForGroup(g, "")})
		d := a.fwQuickDraft()
		if d == nil {
			t.Fatal("未打开快捷配置")
		}
		tt := ui.NewTester(a.MainView, w, h)
		tt.Frame()
		for _, label := range []string{"目标权限 VMnet8", quickAddSources} {
			if err := tt.Click(label); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
		}
		field := "允许来源 IP 或网段 VMnet8"
		box := bounds(t, tt, field)
		tt.ClickAt(box.X+12, box.Y+box.H/2)
		tt.Type("192.168.2.196")
		tt.Frame()
		before := d.signature()
		if !tt.Focused(field) || !tt.HasText(fwPolicyChecking) || d.previewBlocker != fwPolicyChecking || tt.HasText("完整策略和本地标签") {
			t.Fatalf("读取期间应保留输入焦点并显示加载提示：%s", d.previewBlocker)
		}
		top, action := bounds(t, tt, fwPolicyChecking), bounds(t, tt, "预览变更")
		if top.Y+top.H > action.Y || action.Y+action.H > float32(h) {
			t.Fatalf("提示位置不正确：%v %v", top, action)
		}
		captureFWDialog(t, tt, fmt.Sprintf("draft-loading-%d", w))
		tt.Scroll(float32(w)-100, 210, 0, 500)
		tt.Frame()
		if after := bounds(t, tt, fwPolicyChecking); after.Y != top.Y {
			t.Fatal("加载提示被滚出操作区")
		}
		d.errText = fwPolicyChecking
		s.policy, s.tags, s.reading = policy, tags, false
		tt.Frame()
		if !tt.Focused(field) || tt.HasText(fwPolicyChecking) || d.previewBlocker != "" || d.signature() != before || d.policyVersion != policy.Version || d.tagVersion != tags.Version {
			t.Fatalf("完整数据就绪后未自动恢复预览：%q", d.previewBlocker)
		}
		captureFWDialog(t, tt, fmt.Sprintf("draft-ready-%d", w))
		s.policyErr = "模拟规则读取失败"
		tt.Frame()
		if !tt.HasText(fwPolicyLoadFailed) || !tt.HasText("重新读取") || tt.HasText(fwPolicyChecking) || d.previewBlocker == "" {
			t.Fatal("规则失败未显示重试入口")
		}
		captureFWDialog(t, tt, fmt.Sprintf("draft-read-failed-%d", w))
		if err := tt.Click("配置预览：查看原因"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a.fwTop() == d.dlg || !tt.HasText("模拟规则读取失败") {
			t.Fatalf("未显示失败详情：%s", a.fwTop().Title)
		}
		a.fwPop()
		s.policyErr, s.tagErr = "", "模拟标签失败"
		tt.Frame()
		if !tt.HasText(fwTagLoadFailed) || d.previewBlocker != fwTagLoadFailed || !tt.HasText("重新读取") {
			t.Fatal("未区分标签失败")
		}
		s.reading = true
		tt.Frame()
		if tt.HasText(fwTagLoadFailed) || !tt.HasText(fwPolicyChecking) {
			t.Fatal("重试期间保留了过期错误")
		}
		s.tagErr, s.reading = "", false
		tt.Frame()
		if d.signature() != before || d.previewBlocker != "" || s.writing || s.change.active != nil {
			t.Fatal("重试后草稿丢失或触发自动操作")
		}
		s.policy.Version += "-changed"
		tt.Frame()
		if d.previewBlocker == "" || d.policyVersion == s.policy.Version {
			t.Fatal("已绑定的旧草稿应要求重新核对")
		}
	})
}

func TestFWAcceptNewRuleDuringLoad(t *testing.T) {
	a := qaViewNewApp(t)
	s := &a.fw
	s.tab, s.view = fwRules, nil
	policy, tags := s.policy, s.tags
	s.reading, s.policy, s.tags = true, fw.Policy{}, fw.TagIndex{}
	tt := ui.NewTester(a.MainView, 1020, 620)
	tt.Frame()
	for _, label := range []string{"新增规则", "新增入站规则"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	ed := s.rules.editor
	if ed == nil {
		t.Fatal("读取时应能从规则管理打开新建表单")
	}
	if !ed.previewDisabled() || !tt.HasText(fwPolicyChecking) || a.fwTop().Dirty() {
		t.Fatal("初次读取状态异常")
	}
	captureFWDialog(t, tt, "new-rule-pending")
	field := bounds(t, tt, "规则名称")
	tt.ClickAt(field.X+10, field.Y+field.H/2)
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("Office TCP")
	tt.Frame()
	if !tt.Focused("规则名称") || ed.primary().Name != "Office TCP" || !a.fwTop().Dirty() {
		t.Fatalf("等待期间未能编辑规则名称：%q", ed.primary().Name)
	}
	before := ed.signature()
	s.policy, s.tags, s.reading = policy, tags, false
	tt.Frame()
	if ed.previewDisabled() || ed.policyVer != policy.Version || ed.tagVer != tags.Version || ed.signature() != before || !tt.Focused("规则名称") || tt.HasText(fwPolicyChecking) {
		t.Fatalf("首次就绪后被误判为旧版本：%s", ed.previewProblem())
	}
	tt.Key(0, ui.KeyTab)
	ed.localPortAny, ed.localPortText = false, "20128"
	tt.Frame()
	if err := tt.Click("生成变更预览"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if s.change.active == nil || s.change.active.preloading || s.writing || len(s.change.active.plan.Steps) != 1 {
		t.Fatal("固定端口预览应直接生成，不重复取数或写入")
	}
	if err := tt.Click("返回修改"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ed.primary().Name != "Office TCP" || ed.localPortText != "20128" {
		t.Fatal("原草稿丢失")
	}
	s.tags.Version += "-changed"
	tt.Frame()
	if !ed.previewDisabled() || ed.tagVer == s.tags.Version {
		t.Fatal("已绑定的标签版本发生变化后仍可预览")
	}
}

func TestFWAcceptTagOnlyRetryBounds(t *testing.T) {
	a := qaViewNewApp(t)
	s := &a.fw
	now := time.Now()
	s.policy.At = now
	s.stopWatch = func() {}
	s.tagErr = "error"
	if !s.canRetryTags(now) || s.canRetryTags(now.Add(30*time.Second)) {
		t.Fatal("标签重试应只使用近期完整策略")
	}
	s.watchErr = "watch"
	if s.canRetryTags(now) {
		t.Fatal("监听异常仍复用")
	}
	s.watchErr = ""
	s.reading = true
	if s.canRetryTags(now) {
		t.Fatal("读取期间重复启动")
	}
	s.reading, s.readAgain = false, true
	if s.canRetryTags(now) {
		t.Fatal("已请求全量刷新仍复用")
	}
	s.readAgain = false
	s.policy.Profiles[0].Missing = []string{"DefaultInbound"}
	if s.canRetryTags(now) {
		t.Fatal("网络配置不完整时需要重读策略和标签")
	}
	s.policy.Profiles[0].Missing = nil
	profiles := s.policy.Profiles
	s.policy.Profiles = nil
	if s.canRetryTags(now) {
		t.Fatal("缺少网络配置仍复用")
	}
	s.policy.Profiles = profiles
	s.policy.ActiveRules = nil
	if s.canRetryTags(now) {
		t.Fatal("缺少活动规则仍复用")
	}
}
