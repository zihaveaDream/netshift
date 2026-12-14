package environment

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"netshift/internal/sysnet"
)

func proxyTestAccount() sysnet.ProxyAccount {
	return sysnet.ProxyAccount{User: `DOM\alice`, SID: "S-1", Elevated: true,
		InteractiveUser: `DOM\alice`, InteractiveSID: "S-1", InteractiveKnown: true, Known: true}
}

func TestEnvironmentProxySharedValidationAndLegacyFormat(t *testing.T) {
	// Old saved proxy JSON without scope/pac/winhttp still reads and applies
	// as the current user's WinINet proxy.
	var spec ProxySpec
	if err := json.Unmarshal([]byte(`{"action":"apply","enabled":true,"server":"127.0.0.1:7890","override":"localhost;127.*"}`), &spec); err != nil {
		t.Fatal(err)
	}
	if spec.Scope != "" || spec.PAC != "" {
		t.Fatalf("legacy spec fields = %+v", spec)
	}
	env := sampleEnv()
	env.Proxy = &spec
	if err := env.Validate(); err != nil {
		t.Fatalf("legacy proxy environment rejected: %v", err)
	}

	bad := []struct {
		name string
		spec ProxySpec
		want string
	}{
		{"credential server", ProxySpec{Action: ActionApply, Enabled: true, Server: "http://user:pass@10.0.0.9:8080"}, "不能包含用户名口令"},
		{"credential pac", ProxySpec{Action: ActionApply, Enabled: true, Server: "127.0.0.1:7890", PAC: "http://user:pass@wpad/wpad.dat"}, "PAC 配置文本不能包含用户名口令"},
		{"pac on winhttp", ProxySpec{Action: ActionApply, Enabled: true, Server: "127.0.0.1:7890", PAC: "http://wpad/wpad.dat", Scope: sysnet.ProxyScopeWinHTTP}, "WinHTTP 不支持 PAC"},
		{"pac on both", ProxySpec{Action: ActionApply, Enabled: true, Server: "127.0.0.1:7890", PAC: "http://wpad/wpad.dat", Scope: sysnet.ProxyScopeBoth}, "WinHTTP 不支持 PAC"},
		{"bad scope", ProxySpec{Action: ActionApply, Enabled: true, Server: "127.0.0.1:7890", Scope: "bogus"}, "作用范围无效"},
		{"enabled no server", ProxySpec{Action: ActionApply, Enabled: true}, "启用代理时必须填写代理服务器地址"},
	}
	for _, tc := range bad {
		e := sampleEnv()
		e.Proxy = &tc.spec
		err := e.Validate()
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want containing %q", tc.name, err, tc.want)
		}
		if err != nil && strings.Contains(err.Error(), "user:pass") {
			t.Errorf("%s leaked credential in error: %v", tc.name, err)
		}
	}
	// Valid user PAC and both-scope direct proxy are accepted.
	for _, sp := range []ProxySpec{
		{Action: ActionApply, Enabled: true, Server: "127.0.0.1:7890", Override: "localhost ; 10.* ; localhost", PAC: "http://wpad/wpad.dat", Scope: sysnet.ProxyScopeUser},
		{Action: ActionApply, Enabled: true, Server: "127.0.0.1:7890", Scope: sysnet.ProxyScopeBoth},
	} {
		e := sampleEnv()
		e.Proxy = &sp
		if err := e.Validate(); err != nil {
			t.Errorf("valid spec %+v rejected: %v", sp, err)
		}
	}
}

func proxyOnlyEnv(spec *ProxySpec) *Environment {
	env := sampleEnv()
	env.ID, env.Name = "proxy-only", "代理环境"
	env.Adapters = nil
	env.Routes = nil
	env.Proxy = spec
	return env
}

func TestEnvironmentProxyBothScopesAccountGuardAndExitRestore(t *testing.T) {
	f := newFakeSystem()
	good := proxyTestAccount()
	other := good
	other.User, other.SID = `DOM\admin`, "S-2"
	winHTTPBefore := sysnet.ProxyEndpoint{Enabled: true, Server: "corp:3128", Override: "10.*"}
	f.proxy = ProxyConfig{
		Enabled: false, Server: "old:1", Override: "localhost",
		WinHTTP: &winHTTPBefore,
		Account: &good,
	}
	env := proxyOnlyEnv(&ProxySpec{Action: ActionApply, Enabled: true, Server: "10.0.0.8:8080", Override: "localhost; 10.* ;localhost",
		Scope: sysnet.ProxyScopeBoth})
	ex := f.executor()
	plan, err := ex.Preview(env, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Blockers) != 0 {
		t.Fatalf("valid both-scope preview blocked: %v", plan.Blockers)
	}
	var proxyItem *Item
	for i := range plan.Items {
		if plan.Items[i].Field == FieldProxy {
			proxyItem = &plan.Items[i]
		}
	}
	if proxyItem == nil || proxyItem.State != ItemChange || !strings.Contains(proxyItem.Want, "WinINet：") || !strings.Contains(proxyItem.Want, "WinHTTP：") ||
		!strings.Contains(proxyItem.Detail, "操作账户") {
		t.Fatalf("proxy preview item = %+v", proxyItem)
	}
	if len(f.proxyWrites) != 0 {
		t.Fatal("preview wrote proxy")
	}
	if res := ex.Execute(context.Background(), env, nil, plan.Fingerprint); res.Status != StatusVerified {
		t.Fatalf("apply both scopes failed: %s %v", res.Status, res.Err)
	}
	if len(f.proxyWrites) != 1 {
		t.Fatalf("proxy writes = %d", len(f.proxyWrites))
	}
	w := f.proxyWrites[0]
	if sysnet.NormalizeProxyScope(w.Scope) != sysnet.ProxyScopeBoth || !w.Enabled || w.Server != "10.0.0.8:8080" ||
		w.Override != "localhost;10.*" || w.WinHTTPEndpoint().Server != "10.0.0.8:8080" {
		t.Errorf("written proxy target = %+v", w)
	}
	rec := f.activeExit(env.ID)
	if rec == nil || rec.Proxy == nil {
		t.Fatal("missing proxy exit record")
	}
	before := rec.Proxy.Before
	if before.Server != "old:1" || before.WinHTTPEndpoint().Server != "corp:3128" ||
		sysnet.NormalizeProxyScope(before.Scope) != sysnet.ProxyScopeBoth || before.Account == nil || before.Account.SID != "S-1" {
		t.Errorf("exit record before = %+v", before)
	}

	// A different elevated account cannot restore the recorded original.
	f.proxy.Account = &other
	blocked := ex.RestoreExit(context.Background(), rec)
	if blocked.Status != StatusExitPartial || len(f.proxyWrites) != 1 {
		t.Fatalf("cross-account exit restore not blocked: %s writes=%d", blocked.Status, len(f.proxyWrites))
	}
	foundReason := false
	for _, it := range blocked.Items {
		if it.Field == FieldProxy && (strings.Contains(it.Detail, "不一致") || strings.Contains(it.Detail, "账户")) {
			foundReason = true
		}
	}
	if !foundReason {
		t.Errorf("cross-account detail missing: %v", blocked.Details())
	}

	// Back on the same account, exit restores both stores to their own old
	// values.
	f.proxy.Account = &good
	exit := ex.RestoreExit(context.Background(), rec)
	if exit.Status != StatusExitVerified {
		t.Fatalf("exit restore failed: %s %v %v", exit.Status, exit.Err, exit.Details())
	}
	if f.proxy.Enabled || f.proxy.Server != "old:1" || f.proxy.Override != "localhost" ||
		!f.proxy.WinHTTPEndpoint().Enabled || f.proxy.WinHTTPEndpoint().Server != "corp:3128" ||
		f.proxy.WinHTTPEndpoint().Override != "10.*" {
		t.Errorf("restored proxy state = %+v / %+v", f.proxy, f.proxy.WinHTTPEndpoint())
	}
}

func TestEnvironmentProxyAccountMismatchBlocksPreviewAndScopeReadError(t *testing.T) {
	f := newFakeSystem()
	good := proxyTestAccount()
	bad := good
	bad.User, bad.SID = `DOM\admin`, "S-2"
	f.proxy = ProxyConfig{Enabled: false, Server: "127.0.0.1:7890", Account: &bad}
	env := proxyOnlyEnv(&ProxySpec{Action: ActionApply, Enabled: true, Server: "10.0.0.8:8080", Scope: sysnet.ProxyScopeUser})
	ex := f.executor()
	plan, err := ex.Preview(env, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Blockers) == 0 || !strings.Contains(strings.Join(plan.Blockers, "；"), "不一致") {
		t.Fatalf("multi-account preview not blocked: %v", plan.Blockers)
	}
	if res := ex.Execute(context.Background(), env, nil, plan.Fingerprint); res.Status != StatusBlocked || len(f.proxyWrites) != 0 {
		t.Errorf("blocked apply wrote: %s writes=%d", res.Status, len(f.proxyWrites))
	}

	// WinHTTP read error blocks a WinHTTP/both target but not a user-only one.
	f.proxy = ProxyConfig{Enabled: false, Server: "127.0.0.1:7890", Account: &good, WinHTTPReadErr: "模拟 WinHTTP 读取失败"}
	env.Proxy = &ProxySpec{Action: ActionApply, Enabled: true, Server: "10.0.0.8:8080", Scope: sysnet.ProxyScopeBoth}
	plan, _ = ex.Preview(env, nil)
	if len(plan.Blockers) == 0 || !strings.Contains(strings.Join(plan.Blockers, "；"), "WinHTTP") {
		t.Errorf("WinHTTP read error did not block both scope: %v", plan.Blockers)
	}
	env.Proxy.Scope = sysnet.ProxyScopeUser
	plan, _ = ex.Preview(env, nil)
	if len(plan.Blockers) != 0 {
		t.Errorf("user-only scope blocked by WinHTTP read error: %v", plan.Blockers)
	}
	if res := ex.Execute(context.Background(), env, nil, plan.Fingerprint); res.Status != StatusVerified || len(f.proxyWrites) != 1 {
		t.Errorf("user-only apply with WinHTTP read error failed: %s %v writes=%d", res.Status, res.Err, len(f.proxyWrites))
	}
}

func TestEnvironmentProxyPartialBothWriteCompensatesOnlyWrittenScope(t *testing.T) {
	f := newFakeSystem()
	good := proxyTestAccount()
	oldMach := sysnet.ProxyEndpoint{Enabled: true, Server: "corp:3128"}
	f.proxy = ProxyConfig{Enabled: false, Server: "old:1", WinHTTP: &oldMach, Account: &good}
	env := proxyOnlyEnv(&ProxySpec{Action: ActionApply, Enabled: true, Server: "10.0.0.9:8080", Scope: sysnet.ProxyScopeBoth})
	ex := f.executor()
	plan, err := ex.Preview(env, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate the WinINet scope being written and the WinHTTP write failing,
	// as a multi-scope production write can leave the system.
	ex.WriteProxy = func(cfg ProxyConfig) error {
		f.proxyWrites = append(f.proxyWrites, cfg)
		scope := sysnet.NormalizeProxyScope(cfg.Scope)
		if scope.IncludesUser() {
			f.proxy.Enabled, f.proxy.Server, f.proxy.Override = cfg.Endpoint().Enabled, cfg.Endpoint().Server, cfg.Endpoint().Override
		}
		if scope.IncludesWinHTTP() {
			return errors.New("模拟 WinHTTP 写入失败")
		}
		return nil
	}
	res := ex.Execute(context.Background(), env, nil, plan.Fingerprint)
	if res.Status != StatusCompensated {
		t.Fatalf("partial both-scope failure should compensate, got %s (%v) %v", res.Status, res.Err, res.Details())
	}
	if f.proxy.Enabled || f.proxy.Server != "old:1" || !f.proxy.WinHTTPEndpoint().Enabled || f.proxy.WinHTTPEndpoint().Server != "corp:3128" {
		t.Errorf("partial write not restored: %+v / %+v", f.proxy, f.proxy.WinHTTPEndpoint())
	}
	if len(f.proxyWrites) < 2 || sysnet.NormalizeProxyScope(f.proxyWrites[len(f.proxyWrites)-1].Scope) != sysnet.ProxyScopeUser {
		t.Errorf("compensation did not write the WinINet scope back: %+v", f.proxyWrites)
	}
	if rec := f.activeExit(env.ID); rec != nil {
		t.Errorf("compensated failure left an active exit record: %+v", rec)
	}
}

func TestEnvironmentProxyExitPreservesExternalScopeAndRestoresOther(t *testing.T) {
	f := newFakeSystem()
	good := proxyTestAccount()
	oldMach := sysnet.ProxyEndpoint{Enabled: true, Server: "corp:3128"}
	f.proxy = ProxyConfig{Enabled: false, Server: "old:1", WinHTTP: &oldMach, Account: &good}
	env := proxyOnlyEnv(&ProxySpec{Action: ActionApply, Enabled: true, Server: "10.0.0.9:8080", Scope: sysnet.ProxyScopeBoth})
	ex := f.executor()
	plan, _ := ex.Preview(env, nil)
	if res := ex.Execute(context.Background(), env, nil, plan.Fingerprint); res.Status != StatusVerified {
		t.Fatalf("apply failed: %s %v", res.Status, res.Err)
	}
	// Externally change only the WinINet scope; WinHTTP still holds our value.
	f.proxy.Enabled, f.proxy.Server = true, "198.51.100.9:3128"
	rec := f.activeExit(env.ID)
	exit := ex.RestoreExit(context.Background(), rec)
	if exit.Status != StatusExitVerified {
		t.Fatalf("exit should restore non-external scope, got %s (%v) %v", exit.Status, exit.Err, exit.Details())
	}
	if f.proxy.Server != "198.51.100.9:3128" {
		t.Errorf("external WinINet change not preserved: %+v", f.proxy)
	}
	if !f.proxy.WinHTTPEndpoint().Enabled || f.proxy.WinHTTPEndpoint().Server != "corp:3128" {
		t.Errorf("WinHTTP scope not restored: %+v", f.proxy.WinHTTPEndpoint())
	}
}

func TestEnvironmentProxyNotifyFailureReportedIndependently(t *testing.T) {
	f := newFakeSystem()
	good := proxyTestAccount()
	f.proxy = ProxyConfig{Enabled: false, Server: "old:1", Account: &good}
	env := proxyOnlyEnv(&ProxySpec{Action: ActionApply, Enabled: true, Server: "10.0.0.9:8080", Scope: sysnet.ProxyScopeUser})
	ex := f.executor()
	baseWrite := ex.WriteProxy
	ex.WriteProxy = func(cfg ProxyConfig) error {
		if err := baseWrite(cfg); err != nil {
			return err
		}
		return &sysnet.ProxyNotifyError{Scope: sysnet.ProxyScopeUser, Err: errors.New("模拟系统通知失败")}
	}
	plan, err := ex.Preview(env, nil)
	if err != nil {
		t.Fatal(err)
	}
	res := ex.Execute(context.Background(), env, nil, plan.Fingerprint)
	if res.Status != StatusVerified {
		t.Fatalf("notify failure should not fail verified write: %s %v %v", res.Status, res.Err, res.Details())
	}
	if f.proxy.Server != "10.0.0.9:8080" {
		t.Errorf("write did not complete: %+v", f.proxy)
	}
	found := false
	for _, it := range res.Items {
		if it.Field == FieldProxy && strings.Contains(it.Detail, "系统通知失败") {
			found = true
		}
	}
	if !found {
		t.Errorf("notify failure not reported independently: %v", res.Details())
	}
	// Exit restore also reports the independent notification warning while
	// completing the restore.
	f.proxy.Account = &good
	exit := ex.RestoreExit(context.Background(), f.activeExit(env.ID))
	if exit.Status != StatusExitVerified {
		t.Fatalf("exit with notify failure = %s %v %v", exit.Status, exit.Err, exit.Details())
	}
	if f.proxy.Enabled || f.proxy.Server != "old:1" {
		t.Errorf("exit did not restore: %+v", f.proxy)
	}
	found = false
	for _, it := range exit.Items {
		if it.Field == FieldProxy && strings.Contains(it.Detail, "系统通知失败") {
			found = true
		}
	}
	if !found {
		t.Errorf("exit notify failure not reported: %v", exit.Details())
	}
}
