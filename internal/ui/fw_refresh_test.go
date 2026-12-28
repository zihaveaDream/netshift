package ui

import (
	"context"
	"testing"
	"time"
)

// 在全量结果尚未返回时模拟用户再次刷新。规则页没有定时端口采样。
func TestFWAcceptRefreshKeepsFirstRead(t *testing.T) {
	a := qaViewNewApp(t)
	a.closed = false
	defer func() { a.closed = true }()
	s := &a.fw
	s.tab, s.reading = fwRules, true
	cancelled := 0
	s.stopPolicy = func() { cancelled++ }
	s.policy.Version = ""
	s.traffic.nicCache = map[string]trafficNICVerdict{"test": {Title: "仅本机"}}
	for range 3 {
		a.fwRefresh()
	}
	if cancelled != 0 || s.readAgain || !s.reading || len(s.policy.Profiles) != 3 || len(s.policy.Adapters) == 0 || s.traffic.nicCache["test"].Title != "仅本机" {
		t.Fatalf("手动刷新丢弃了首屏结果或排队重复读取：again=%t profiles=%d", s.readAgain, len(s.policy.Profiles))
	}
	// 确实有策略变更时，旧判定仍应立即失效。
	a.fwReadPolicy()
	a.fwReadPolicy()
	if cancelled != 1 || !s.readAgain || s.traffic.nicCache != nil || len(s.policy.Profiles) != 0 {
		t.Fatal("系统变更没有使旧判定失效")
	}
}

func TestFWAcceptPolicyPageReuse(t *testing.T) {
	a := qaViewNewApp(t)
	s := &a.fw
	now := time.Now()
	s.policy.At = now
	if !s.needsPolicyOnEnter(now) {
		t.Fatal("没有变更监听时必须重读")
	}
	// 夹具的首个视图自带取消函数，工作区独立于该视图。
	s.ctx = context.Background()
	ctx, cancel := context.WithCancel(s.ctx)
	s.stopWatch = cancel
	defer cancel()
	if s.needsPolicyOnEnter(now.Add(time.Second)) || !s.needsPolicyOnEnter(now.Add(30*time.Second)) {
		t.Fatal("只有监听有效期内的近期读数可复用")
	}
	s.policyErr = "读取失败"
	if !s.needsPolicyOnEnter(now) {
		t.Fatal("过期策略需要重新读取")
	}
	s.policyErr = ""
	s.policy.Missing = []string{"条件不完整"}
	if !s.needsPolicyOnEnter(now) {
		t.Fatal("缺少条件时必须重新核对")
	}
	s.policy.Missing = nil
	a.closed = false
	defer func() { a.closed = true }()
	for _, tab := range []int{fwRules, fwAccess, fwRules} {
		a.fwSelectTab(tab)
		if ctx.Err() != nil || s.policySerial != 0 || s.reading {
			t.Fatal("工作区内切换页签重新创建了策略任务")
		}
	}
	a.fwSuspend()
	if ctx.Err() == nil || s.stopWatch != nil || !s.needsPolicyOnEnter(now) {
		t.Fatal("离开防火墙后未释放监听或沿用了失效读数")
	}
}
