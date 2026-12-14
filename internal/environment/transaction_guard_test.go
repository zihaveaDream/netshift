package environment

import (
	"context"
	"errors"
	"strings"
	"testing"

	"netshift/internal/netcfg"
)

func TestEnvironmentRouteRecoverySurvivesIntermediateSaveFailure(t *testing.T) {
	f := newFakeSystem()
	env := sampleEnv()
	ex := f.executor()
	p, err := ex.Preview(env, nil)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	ex.SaveExit = func(rec ExitRecord) error {
		calls++
		if calls == 2 {
			return errors.New("保存路由状态失败")
		}
		return f.saveExit(rec)
	}
	f.routeErr = func(cmd string) error {
		if strings.HasPrefix(cmd, "route delete ") {
			return errors.New("模拟路由撤销失败")
		}
		return nil
	}
	result := ex.Execute(context.Background(), env, nil, p.Fingerprint)
	rec := f.activeExit(env.ID)
	if result.Status != StatusPartial || rec == nil || rec.Routes.Unset() || len(f.activeRoutes) == 0 {
		t.Fatalf("未撤销路由应保留退出记录：状态 %s，记录存在=%t", result.Status, rec != nil)
	}
	f.routeErr = nil
	if retry := ex.RestoreExit(context.Background(), rec); retry.Status != StatusExitVerified || len(f.activeRoutes) != 0 {
		t.Fatalf("未能重试路由恢复：%v", retry.Summary())
	}
}

func TestEnvironmentProxyReadbackFailure(t *testing.T) {
	for _, persistent := range []bool{false, true} {
		f := newFakeSystem()
		before := f.proxy
		env := sampleEnv()
		ex := f.executor()
		plan, err := ex.Preview(env, nil)
		if err != nil {
			t.Fatal(err)
		}
		failed := false
		ex.ReadProxy = func() (ProxyConfig, error) {
			if len(f.proxyWrites) > 0 && (persistent || !failed) {
				failed = true
				return ProxyConfig{}, errors.New("模拟写入后读取失败")
			}
			return f.readProxy()
		}
		result := ex.Execute(context.Background(), env, nil, plan.Fingerprint)
		if !failed {
			t.Fatal("未触发代理回读故障")
		}
		if persistent {
			active := f.activeExit(env.ID)
			if result.Status != StatusPartial || active == nil || active.Proxy == nil || !active.Proxy.Before.Same(before) {
				t.Errorf("持续回读失败时恢复依据丢失：%v", result.Status)
			}
		} else if result.Status != StatusCompensated || !f.proxy.Same(before) {
			t.Errorf("瞬时回读失败后未恢复原代理：%v 写入次数=%d", result.Status, len(f.proxyWrites))
		}
	}
}

func TestEnvironmentRecheckAfterSnapshot(t *testing.T) {
	f := newFakeSystem()
	ex := f.executor()
	env := sampleEnv()
	plan, err := ex.Preview(env, nil)
	if err != nil {
		t.Fatal(err)
	}
	ex.SaveExit = func(rec ExitRecord) error {
		f.adapters[0].DNS = []string{"192.0.2.80"}
		f.adapters[0].DNSMode.Servers = []string{"192.0.2.80"}
		return f.saveExit(rec)
	}
	out := ex.Execute(context.Background(), env, nil, plan.Fingerprint)
	if len(f.writeCalls) > 0 || len(f.routeCmds) > 0 || len(f.proxyWrites) > 0 || f.adapters[0].DNS[0] != "192.0.2.80" {
		t.Errorf("保存恢复信息后外部改动被覆盖：%v, 网卡写入=%d", out.Status, len(f.writeCalls))
	}
}

func TestEnvironmentReapplyFailurePreservesActiveState(t *testing.T) {
	f := newFakeSystem()
	ex := f.executor()
	env := sampleEnv()
	env.Routes, env.Proxy = nil, nil
	plan, err := ex.Preview(env, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out := ex.Execute(context.Background(), env, nil, plan.Fingerprint); out.Status != StatusVerified {
		t.Fatal(out.Summary())
	}
	active := f.activeExit(env.ID)
	previous := f.adapters[0].DNS[0]
	env.Adapters[0].DNS.Servers = []string{"192.0.2.54"}
	env.Adapters[1].DNS = DNSSpec{Action: ActionApply, Mode: ModeManual, Servers: []string{"192.0.2.75"}}
	plan, err = ex.Preview(env, active)
	if err != nil {
		t.Fatal(err)
	}
	f.writeErr = func(req netcfg.Request) error {
		if req.Adapter == "WLAN" {
			return errors.New("第二张网卡更新失败")
		}
		return nil
	}
	out := ex.Execute(context.Background(), env, active, plan.Fingerprint)
	if len(f.adapters[0].DNS) == 0 || f.adapters[0].DNS[0] != previous || out.Status != StatusCompensated {
		t.Fatalf("环境内更新失败应还原至更新前：原 DNS=%s，实际=%v，结果=%s", previous, f.adapters[0].DNS, out.Status)
	}
	f.writeErr = nil
	if exit := ex.RestoreExit(context.Background(), f.activeExit(env.ID)); exit.Status != StatusExitVerified || f.adapters[0].DNS[0] != adapterA().DNS[0] {
		t.Fatalf("退出环境未恢复最初配置：%s", exit.Status)
	}
}
