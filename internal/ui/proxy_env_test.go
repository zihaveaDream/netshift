package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"netshift/internal/environment"
	"netshift/internal/sysnet"
)

func envProxyAccount() sysnet.ProxyAccount {
	return sysnet.ProxyAccount{User: `DOM\alice`, SID: "S-1", Elevated: true,
		InteractiveUser: `DOM\alice`, InteractiveSID: "S-1", InteractiveKnown: true, Known: true}
}

func TestEnvironmentProxyDraftScopePACValidationAndSharedApply(t *testing.T) {
	app, f := newEnvTestApp(t)
	good := envProxyAccount()
	oldWinHTTP := sysnet.ProxyEndpoint{Enabled: true, Server: "corp:3128", Override: "10.*"}
	f.proxy = environment.ProxyConfig{
		Enabled: false, Server: "old:1", Override: "localhost",
		WinHTTP: &oldWinHTTP, Account: &good,
	}

	app.envStartNew()
	fillSampleEnvDraft(app, "带代理环境")
	d := app.Env.Draft
	d.ProxyEnabled = true
	d.ProxyServer = "10.0.0.8:8080"
	d.ProxyOverride = " localhost ; 10.* ; localhost "
	d.ProxyPAC = "http://wpad/wpad.dat"
	d.ProxyScope = envProxyScopeLabels[0]
	app.envSaveDraft()
	if app.Env.Draft != nil {
		t.Fatalf("save with valid user PAC failed: %+v", app.Env.Draft)
	}
	if len(app.Env.Envs) != 1 || app.Env.Envs[0].Proxy == nil {
		t.Fatalf("saved env = %+v", app.Env.Envs)
	}
	saved := app.Env.Envs[0].Proxy
	if saved.PAC != "http://wpad/wpad.dat" || saved.Override != "localhost;10.*" ||
		sysnet.NormalizeProxyScope(saved.Scope) != sysnet.ProxyScopeUser {
		t.Errorf("saved proxy spec = %+v", saved)
	}

	// The editor shows the scope selector and PAC text field.
	app.envEditSelected()
	tt := ui.NewTester(app.EnvironmentsView, 1020, 900)
	for _, want := range []string{"代理 PAC:", "当前用户 WinINet"} {
		if !tt.HasText(want) {
			t.Errorf("environment editor missing %q: %v", want, tt.Texts())
		}
	}
	// Credential-bearing server is rejected by the shared validation and the
	// saved environment stays unchanged.
	d = app.Env.Draft
	d.ProxyServer = "http://user:pass@10.0.0.9:8080"
	app.envSaveDraft()
	if app.Env.Draft == nil || !strings.Contains(app.Env.Draft.Err, "用户名口令") {
		t.Fatalf("credential env accepted: %+v", app.Env.Draft)
	}
	if len(app.Env.Envs[0].Proxy.Server) == 0 || strings.Contains(app.Env.Envs[0].Proxy.Server, "user:pass") {
		t.Errorf("saved env mutated by rejected credential edit: %+v", app.Env.Envs[0].Proxy)
	}
	// PAC with WinHTTP scope is rejected too.
	d.ProxyServer = "10.0.0.9:8080"
	d.ProxyPAC = "http://wpad/wpad.dat"
	d.ProxyScope = envProxyScopeLabels[2]
	app.envSaveDraft()
	if app.Env.Draft == nil || !strings.Contains(app.Env.Draft.Err, "WinHTTP 不支持 PAC") {
		t.Fatalf("PAC+WinHTTP env accepted: %+v", app.Env.Draft)
	}
	// Valid both-scope direct proxy.
	d.ProxyPAC = ""
	d.ProxyServer = "10.0.0.9:8080"
	app.envSaveDraft()
	if app.Env.Draft != nil || len(app.Env.Envs) != 1 {
		t.Fatalf("both-scope env save failed: %+v", app.Env.Draft)
	}
	saved = app.Env.Envs[0].Proxy
	if sysnet.NormalizeProxyScope(saved.Scope) != sysnet.ProxyScopeBoth || saved.PAC != "" || saved.Server != "10.0.0.9:8080" {
		t.Errorf("both-scope saved spec = %+v", saved)
	}

	// A different elevated account blocks the preview through the shared
	// account guard and nothing is written.
	bad := good
	bad.User, bad.SID = `DOM\admin`, "S-2"
	f.proxy.Account = &bad
	app.envPreviewSelected()
	if app.Env.Preview == nil || len(app.Env.Preview.Blockers) == 0 ||
		!strings.Contains(strings.Join(app.Env.Preview.Blockers, "；"), "不一致") {
		t.Fatalf("multi-account environment preview not blocked: %+v", app.Env.Preview)
	}
	if len(f.proxyWrites) != 0 || len(f.writes) != 0 {
		t.Fatalf("blocked preview/apply wrote: proxy=%d adapters=%d", len(f.proxyWrites), len(f.writes))
	}
	app.envCancelPreview()

	// Same account: preview shows both scopes, confirm applies through the
	// shared executor path and exit restores both original endpoints.
	f.proxy.Account = &good
	app.envPreviewSelected()
	if app.Env.Preview == nil || len(app.Env.Preview.Blockers) != 0 {
		t.Fatalf("valid preview blockers = %+v", app.Env.Preview.Blockers)
	}
	var proxyItem *environment.Item
	for i := range app.Env.Preview.Items {
		if app.Env.Preview.Items[i].Field == environment.FieldProxy {
			proxyItem = &app.Env.Preview.Items[i]
		}
	}
	if proxyItem == nil || !strings.Contains(proxyItem.Want, "WinINet：") || !strings.Contains(proxyItem.Want, "WinHTTP：") {
		t.Errorf("both-scope preview item = %+v", proxyItem)
	}
	if len(f.proxyWrites) != 0 {
		t.Fatal("preview wrote proxy")
	}
	envID := app.Env.Envs[0].ID
	app.envConfirmApply()
	if app.Env.Report == nil || app.Env.Report.Status != environment.StatusVerified {
		t.Fatalf("apply report = %+v", app.Env.Report)
	}
	if len(f.proxyWrites) != 1 {
		t.Fatalf("proxy writes = %d", len(f.proxyWrites))
	}
	pw := f.proxyWrites[0]
	if sysnet.NormalizeProxyScope(pw.Scope) != sysnet.ProxyScopeBoth || !pw.Enabled || pw.Server != "10.0.0.9:8080" ||
		!pw.WinHTTPEndpoint().Enabled || pw.WinHTTPEndpoint().Server != "10.0.0.9:8080" {
		t.Errorf("written proxy = %+v", pw)
	}
	app.envExitActive(envID)
	if app.Env.Report == nil || app.Env.Report.Status != environment.StatusExitVerified {
		t.Fatalf("exit report = %+v", app.Env.Report)
	}
	if f.proxy.Enabled || f.proxy.Server != "old:1" || f.proxy.Override != "localhost" ||
		!f.proxy.WinHTTPEndpoint().Enabled || f.proxy.WinHTTPEndpoint().Server != "corp:3128" || f.proxy.WinHTTPEndpoint().Override != "10.*" {
		t.Errorf("exit did not restore both scopes: %+v / %+v", f.proxy, f.proxy.WinHTTPEndpoint())
	}
}
