package sysnet

import (
	"errors"
	"strings"
	"testing"
	"time"
)

type fakeProxyBackend struct {
	account       ProxyAccount
	wininet       ProxyEndpoint
	winhttp       ProxyEndpoint
	wininetErr    error
	winhttpErr    error
	writeUserErr  error
	writeMachErr  error
	mismatchWrite bool
	writesUser    []ProxyEndpoint
	writesMach    []ProxyEndpoint
}

func (f *fakeProxyBackend) service() *ProxyService {
	svc := NewProxyService(ProxyBackend{
		Account: func() ProxyAccount { return f.account },
		ReadWinINet: func() (ProxyEndpoint, error) {
			if f.wininetErr != nil {
				return ProxyEndpoint{}, f.wininetErr
			}
			return f.wininet, nil
		},
		WriteWinINet: func(ep ProxyEndpoint) error {
			f.writesUser = append(f.writesUser, ep)
			if f.writeUserErr != nil {
				return f.writeUserErr
			}
			f.wininet = ep
			return nil
		},
		ReadWinHTTP: func() (ProxyEndpoint, error) {
			if f.winhttpErr != nil {
				return ProxyEndpoint{}, f.winhttpErr
			}
			return f.winhttp, nil
		},
		WriteWinHTTP: func(ep ProxyEndpoint) error {
			f.writesMach = append(f.writesMach, ep)
			if f.writeMachErr != nil {
				return f.writeMachErr
			}
			if f.mismatchWrite {
				f.mismatchWrite = false
				f.winhttp = ProxyEndpoint{Enabled: true, Server: "9.9.9.9:1"}
				return nil
			}
			f.winhttp = ep
			return nil
		},
	})
	svc.SetNow(func() time.Time { return time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC) })
	return svc
}

func sameInteractiveAccount() ProxyAccount {
	return ProxyAccount{User: `DOM\alice`, SID: "S-1", Elevated: true,
		InteractiveUser: `DOM\alice`, InteractiveSID: "S-1", InteractiveKnown: true, Known: true}
}

func TestProxyValidationScopeOverridePACAndCredentials(t *testing.T) {
	if got := NormalizeOverride(" localhost ;127.*;localhost; ; 10.* "); got != "localhost;127.*;10.*" {
		t.Errorf("override normalization = %q", got)
	}
	if got := SplitOverrideList("localhost;127.*;localhost"); len(got) != 2 {
		t.Errorf("split override = %v", got)
	}
	if !ContainsProxyCredentials("http://user:pass@10.0.0.1:8080") || !ContainsProxyCredentials("user:pass@host:80") {
		t.Error("credentials not detected")
	}
	if ContainsProxyCredentials("127.0.0.1:7890") {
		t.Error("plain proxy flagged as credentials")
	}
	cases := []struct {
		name string
		cfg  ProxyConfig
		want string
	}{
		{"enabled no server", ProxyConfig{Enabled: true, Scope: ProxyScopeUser}, "启用代理时必须填写代理服务器地址"},
		{"credential server", ProxyConfig{Enabled: true, Server: "http://u:p@1.2.3.4:80", Scope: ProxyScopeUser}, "不能包含用户名口令"},
		{"credential pac", ProxyConfig{PAC: "http://u:p@wpad/wpad.dat", Scope: ProxyScopeUser}, "PAC 配置文本不能包含用户名口令"},
		{"pac on winhttp", ProxyConfig{PAC: "http://wpad/wpad.dat", Scope: ProxyScopeWinHTTP}, "WinHTTP 不支持 PAC"},
		{"pac on both", ProxyConfig{Enabled: true, Server: "127.0.0.1:7890", PAC: "http://wpad/wpad.dat", Scope: ProxyScopeBoth}, "WinHTTP 不支持 PAC"},
		{"bad scope", ProxyConfig{Enabled: true, Server: "127.0.0.1:7890", Scope: "bogus"}, "作用范围无效"},
		{"scheme url", ProxyConfig{Enabled: true, Server: "http://127.0.0.1:7890", Scope: ProxyScopeUser}, "不要填写带协议的 URL"},
	}
	for _, tc := range cases {
		err := ValidateProxyConfig(tc.cfg)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
		if err != nil && strings.Contains(err.Error(), "u:p") {
			t.Errorf("%s leaked credential in error: %v", tc.name, err)
		}
	}
	if err := ValidateProxyConfig(ProxyConfig{Enabled: true, Server: "127.0.0.1:7890", Override: "localhost;10.*", PAC: "file://wpad.dat", Scope: ProxyScopeUser}); err != nil {
		t.Errorf("valid user config rejected: %v", err)
	}
	if err := ValidateProxyConfig(ProxyConfig{Enabled: true, Server: "127.0.0.1:7890", Scope: ProxyScopeBoth}); err != nil {
		t.Errorf("valid both config rejected: %v", err)
	}
	if err := ValidateProxyConfig(ProxyConfig{Enabled: true, Server: "127.0.0.1:7890", Scope: ProxyScopeWinHTTP}); err != nil {
		t.Errorf("valid winhttp config rejected: %v", err)
	}
}

func TestProxyAccountGuardAndDisplay(t *testing.T) {
	good := sameInteractiveAccount()
	if err := good.CheckWrite(ProxyScopeBoth); err != nil {
		t.Errorf("same account with elevation rejected: %v", err)
	}
	if got := good.Display(); !strings.Contains(got, `DOM\alice`) || !strings.Contains(got, "管理员") || !strings.Contains(got, "登录会话") {
		t.Errorf("display = %q", got)
	}
	different := good
	different.User, different.SID = `DOM\admin`, "S-2"
	if err := different.CheckWrite(ProxyScopeUser); err == nil || !strings.Contains(err.Error(), "不一致") {
		t.Errorf("multi-account elevated write not blocked: %v", err)
	}
	unknownInteractive := good
	unknownInteractive.InteractiveKnown = false
	if err := unknownInteractive.CheckWrite(ProxyScopeUser); err == nil || !strings.Contains(err.Error(), "无法确认当前登录会话账户") {
		t.Errorf("unknown interactive user not blocked: %v", err)
	}
	nonElevated := good
	nonElevated.Elevated = false
	if err := nonElevated.CheckWrite(ProxyScopeWinHTTP); err == nil || !strings.Contains(err.Error(), "需要管理员权限") {
		t.Errorf("non-elevated WinHTTP not blocked: %v", err)
	}
	if err := nonElevated.CheckWrite(ProxyScopeUser); err != nil {
		t.Errorf("non-elevated same-user WinINet should be allowed: %v", err)
	}
	unknown := ProxyAccount{}
	if err := unknown.CheckWrite(ProxyScopeUser); err == nil || !strings.Contains(err.Error(), "无法确认当前操作账户") {
		t.Errorf("unknown account not blocked: %v", err)
	}
}

func TestProxyServiceSnapshotSeparatesScopesAndApplyRollback(t *testing.T) {
	f := &fakeProxyBackend{
		account: sameInteractiveAccount(),
		wininet: ProxyEndpoint{Enabled: false, Server: "old:1", Override: "localhost"},
		winhttp: ProxyEndpoint{Enabled: true, Server: "corp:3128"},
	}
	svc := f.service()
	snap := svc.ReadSnapshot()
	if snap.Account.User != `DOM\alice` || !snap.WinINet.OK || !snap.WinHTTP.OK {
		t.Fatalf("snapshot = %+v", snap)
	}
	if snap.WinINet.Config.Endpoint().Server != "old:1" || snap.WinHTTP.Config.Endpoint().Server != "corp:3128" {
		t.Fatalf("scope states = %+v / %+v", snap.WinINet, snap.WinHTTP)
	}

	// Preview only, no writes; changes shown per scope.
	draft := ProxyConfig{Enabled: true, Server: "127.0.0.1:7890", Override: "localhost;10.*", Scope: ProxyScopeBoth}
	preview := svc.Preview(draft, snap)
	if len(preview.Blockers) != 0 || len(preview.Changes) != 2 {
		t.Fatalf("preview = %+v", preview)
	}
	for _, c := range preview.Changes {
		if !c.Changed {
			t.Errorf("expected change for %s", c.Label)
		}
	}
	if len(f.writesUser) != 0 || len(f.writesMach) != 0 {
		t.Fatalf("preview wrote: %+v %+v", f.writesUser, f.writesMach)
	}

	// Apply both scopes: writes both, reads both back independently.
	rep := svc.ApplyDraft(draft)
	if !rep.OK || rep.NoChange || rep.RolledBack || len(rep.Scopes) != 2 {
		t.Fatalf("apply report = %+v (%s)", rep, rep.Summary())
	}
	if len(f.writesUser) != 1 || len(f.writesMach) != 1 {
		t.Fatalf("writes = %d/%d", len(f.writesUser), len(f.writesMach))
	}
	if !strings.Contains(rep.Summary(), "写入成功、回读一致") || !strings.Contains(rep.Summary(), "操作账户") {
		t.Errorf("summary = %q", rep.Summary())
	}
	if !f.wininet.Enabled || f.wininet.Server != "127.0.0.1:7890" || !f.winhttp.Enabled || f.winhttp.Server != "127.0.0.1:7890" {
		t.Errorf("states after apply = %+v / %+v", f.wininet, f.winhttp)
	}

	// Reapplying is a no-change success with no new writes.
	beforeUser, beforeMach := len(f.writesUser), len(f.writesMach)
	repeat := svc.ApplyDraft(draft)
	if !repeat.OK || !repeat.NoChange || len(f.writesUser) != beforeUser || len(f.writesMach) != beforeMach {
		t.Errorf("repeat apply = %+v", repeat)
	}

	// WinHTTP write failure after WinINet succeeded: WinINet is rolled back
	// and the report marks write failure separately from read-back.
	f.writeMachErr = errors.New("模拟 WinHTTP 写入失败")
	rep = svc.ApplyDraft(ProxyConfig{Enabled: true, Server: "10.1.1.1:8080", Scope: ProxyScopeBoth})
	if rep.OK || rep.Err == "" || !rep.RolledBack {
		t.Fatalf("failed apply report = %+v", rep)
	}
	if f.wininet.Server != "127.0.0.1:7890" || f.winhttp.Server != "127.0.0.1:7890" {
		t.Errorf("rollback failed: %+v / %+v", f.wininet, f.winhttp)
	}
	if rep.Scopes[1].WriteErr == "" || rep.Scopes[0].RolledBack != true || !strings.Contains(rep.Summary(), "已回滚") {
		t.Errorf("per-scope failure report = %+v (%s)", rep.Scopes, rep.Summary())
	}
	f.writeMachErr = nil

	// Read-back mismatch: write succeeds, read-back reports mismatch and
	// rolls back both scopes.
	f.mismatchWrite = true
	rep = svc.ApplyDraft(ProxyConfig{Enabled: true, Server: "10.2.2.2:8080", Scope: ProxyScopeBoth})
	if rep.OK || !rep.RolledBack || !strings.Contains(rep.Summary(), "回读不一致") {
		t.Fatalf("readback mismatch report = %+v (%s)", rep, rep.Summary())
	}
	if rep.Scopes[1].ReadbackErr != "" {
		t.Errorf("mismatch should not be reported as read error: %+v", rep.Scopes[1])
	}
	if !rep.Scopes[1].ReadbackOK || rep.Scopes[1].Matched {
		t.Errorf("mismatch report = %+v", rep.Scopes[1])
	}
	if f.wininet.Server != "127.0.0.1:7890" || f.winhttp.Server != "127.0.0.1:7890" {
		t.Errorf("mismatch rollback failed: %+v / %+v", f.wininet, f.winhttp)
	}

	// Read error on one scope is reported independently; the other scope's
	// state stays readable in the snapshot.
	f.winhttpErr = errors.New("模拟 WinHTTP 读取失败")
	snap = svc.ReadSnapshot()
	if !snap.WinINet.OK || snap.WinHTTP.OK || !strings.Contains(snap.WinHTTP.Err, "WinHTTP") {
		t.Errorf("independent read failure snapshot = %+v", snap)
	}
	preview = svc.Preview(ProxyConfig{Enabled: true, Server: "127.0.0.1:7890", Scope: ProxyScopeWinHTTP}, snap)
	if len(preview.Blockers) == 0 {
		t.Error("WinHTTP read failure should block its preview")
	}
	// User-only scope is not blocked by the WinHTTP read failure.
	preview = svc.Preview(ProxyConfig{Enabled: true, Server: "127.0.0.1:7890", Scope: ProxyScopeUser}, snap)
	if len(preview.Blockers) != 0 {
		t.Errorf("user preview blocked by WinHTTP read failure: %+v", preview.Blockers)
	}
	f.winhttpErr = nil
	// A credential-bearing system value is not exposed through a snapshot.
	f.wininet = ProxyEndpoint{Enabled: true, Server: "http://user:pass@10.0.0.1:8080"}
	snap = svc.ReadSnapshot()
	if snap.WinINet.OK || !strings.Contains(snap.WinINet.Err, "拒绝读取") || strings.Contains(snap.WinINet.Err, "user:pass") {
		t.Errorf("credential snapshot = %+v", snap.WinINet)
	}
}

func TestProxyRestoreAccountBoundAndScope(t *testing.T) {
	f := &fakeProxyBackend{
		account: sameInteractiveAccount(),
		wininet: ProxyEndpoint{Enabled: false, Server: "old:1"},
		winhttp: ProxyEndpoint{Enabled: true, Server: "corp:3128"},
	}
	svc := f.service()
	snap := svc.ReadSnapshot()
	original := SaveOriginal(snap, ProxyScopeBoth)
	if err := svc.ApplyDraft(ProxyConfig{Enabled: true, Server: "127.0.0.1:7890", Scope: ProxyScopeUser}).OK; !err {
		t.Fatal("apply before restore failed")
	}
	// The user-scope apply leaves WinHTTP untouched.
	if f.winhttp.Server != "corp:3128" {
		t.Errorf("user apply changed WinHTTP: %+v", f.winhttp)
	}
	rep := svc.Restore(original)
	if !rep.OK {
		t.Fatalf("restore report = %+v (%s)", rep, rep.Summary())
	}
	if f.wininet.Enabled || f.wininet.Server != "old:1" {
		t.Errorf("WinINet not restored: %+v", f.wininet)
	}
	// Another elevated account cannot restore the saved original.
	other := sameInteractiveAccount()
	other.User, other.SID = `DOM\admin`, "S-2"
	f.account = other
	beforeUser := len(f.writesUser)
	rep = svc.Restore(original)
	if rep.OK || len(f.writesUser) != beforeUser || !strings.Contains(rep.Err, "不属于") && !strings.Contains(rep.Err, "不一致") {
		t.Errorf("cross-account restore not blocked: %+v", rep)
	}
}
