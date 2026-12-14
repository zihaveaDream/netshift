package sysnet

import (
	"errors"
	"strings"
	"testing"
	"time"
)

type fakeProxyBackend struct {
	account         ProxyAccount
	wininet         ProxyEndpoint
	winhttp         ProxyEndpoint
	wininetErr      error
	winhttpErr      error
	writeUserErr    error
	writeMachErr    error
	mismatchWrite   bool
	partialUserErr  error
	externalUserErr error
	noChangeUserErr error
	notifyErr       error
	notifyCalls     int
	writesUser      []ProxyEndpoint
	writesMach      []ProxyEndpoint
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
			if f.partialUserErr != nil {
				// Simulate a field-by-field write that changed two fields before
				// returning an error; only the first write is partial.
				err := f.partialUserErr
				f.partialUserErr = nil
				f.wininet.Enabled, f.wininet.Server = ep.Enabled, ep.Server
				return err
			}
			if f.externalUserErr != nil {
				err := f.externalUserErr
				f.externalUserErr = nil
				f.wininet.Server = "external:9999"
				return err
			}
			if f.noChangeUserErr != nil {
				err := f.noChangeUserErr
				f.noChangeUserErr = nil
				return err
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
		NotifyWinINet: func() error {
			f.notifyCalls++
			return f.notifyErr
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

	// Read-back mismatch with a third value is treated as an external change:
	// WinINet is rolled back and the WinHTTP external value is preserved.
	f.mismatchWrite = true
	rep = svc.ApplyDraft(ProxyConfig{Enabled: true, Server: "10.2.2.2:8080", Scope: ProxyScopeBoth})
	if rep.OK || rep.RolledBack || !rep.ExternalPreserved || !strings.Contains(rep.Summary(), "回读不一致") || !strings.Contains(rep.Summary(), "外部修改已保留") {
		t.Fatalf("readback mismatch report = %+v (%s)", rep, rep.Summary())
	}
	if rep.Scopes[1].ReadbackErr != "" || !rep.Scopes[1].ReadbackOK || rep.Scopes[1].Matched ||
		rep.Scopes[1].WriteErrorState != ProxyWriteErrExternal {
		t.Errorf("mismatch report = %+v", rep.Scopes[1])
	}
	if f.wininet.Server != "127.0.0.1:7890" || f.winhttp.Server != "9.9.9.9:1" {
		t.Errorf("external mismatch handling failed: %+v / %+v", f.wininet, f.winhttp)
	}
	// Restore both stores to a clean state for the read-error test below.
	f.winhttp = ProxyEndpoint{Enabled: true, Server: "127.0.0.1:7890", Override: "localhost;10.*"}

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

func TestProxyWriteErrorPartialFieldsAndExternalClassification(t *testing.T) {
	before := ProxyEndpoint{Enabled: false, Server: "old:1", Override: "localhost", PAC: "http://oldpac"}
	target := ProxyEndpoint{Enabled: true, Server: "new:2", Override: "10.*", PAC: ""}
	draft := ProxyConfig{Enabled: target.Enabled, Server: target.Server, Override: target.Override, PAC: target.PAC, Scope: ProxyScopeUser}

	// Write fails after changing two fields: read-back is a before/target mix,
	// so the service safely compensates back to before.
	f := &fakeProxyBackend{account: sameInteractiveAccount(), wininet: before}
	f.partialUserErr = errors.New("模拟逐字段写入失败")
	svc := f.service()
	rep := svc.ApplyDraft(draft)
	if rep.OK || rep.ExternalPreserved || !rep.RolledBack || len(rep.Scopes) != 1 {
		t.Fatalf("partial write report = %+v (%s)", rep, rep.Summary())
	}
	sr := rep.Scopes[0]
	if sr.WriteErr == "" || sr.WriteErrorState != ProxyWriteErrSafeMix || !sr.ReadbackOK || sr.Matched || !sr.RolledBack {
		t.Errorf("partial scope report = %+v", sr)
	}
	if !EndpointSame(f.wininet, before) {
		t.Errorf("partial write was not compensated: %+v", f.wininet)
	}
	if !strings.Contains(rep.Summary(), "写入失败") || !strings.Contains(rep.Summary(), "可安全补偿") {
		t.Errorf("partial summary = %q", rep.Summary())
	}

	// Write fails after introducing a third value: that is an external change
	// and must not be overwritten by rollback.
	f = &fakeProxyBackend{account: sameInteractiveAccount(), wininet: before}
	f.externalUserErr = errors.New("模拟写入失败时出现外部修改")
	svc = f.service()
	rep = svc.ApplyDraft(draft)
	if rep.OK || !rep.ExternalPreserved || rep.RolledBack || rep.Scopes[0].WriteErrorState != ProxyWriteErrExternal || rep.Scopes[0].RolledBack {
		t.Fatalf("external write error report = %+v (%s)", rep, rep.Summary())
	}
	if f.wininet.Server != "external:9999" {
		t.Errorf("rollback overwrote external value: %+v", f.wininet)
	}
	if !strings.Contains(rep.Summary(), "外部修改已保留") {
		t.Errorf("external summary = %q", rep.Summary())
	}

	// Write fails without changing anything: read-back confirms unchanged.
	f = &fakeProxyBackend{account: sameInteractiveAccount(), wininet: before}
	f.noChangeUserErr = errors.New("模拟写入前失败")
	svc = f.service()
	rep = svc.ApplyDraft(draft)
	if rep.OK || rep.ExternalPreserved || !rep.RolledBack || rep.Scopes[0].WriteErrorState != ProxyWriteErrUnchanged || !rep.Scopes[0].RolledBack {
		t.Fatalf("unchanged write error report = %+v (%s)", rep, rep.Summary())
	}
	if !EndpointSame(f.wininet, before) || len(f.writesUser) != 1 {
		t.Errorf("unchanged state or rollback write: %+v writes=%d", f.wininet, len(f.writesUser))
	}
	if !strings.Contains(rep.Summary(), "回读确认未修改") {
		t.Errorf("unchanged summary = %q", rep.Summary())
	}
}

func TestProxyApplyConfirmedDriftAccountAndBeforeWriteError(t *testing.T) {
	f := &fakeProxyBackend{
		account: sameInteractiveAccount(),
		wininet: ProxyEndpoint{Enabled: false, Server: "old:1"},
		winhttp: ProxyEndpoint{Enabled: true, Server: "corp:1"},
	}
	svc := f.service()
	expected := svc.ReadSnapshot()
	draft := ProxyConfig{Enabled: true, Server: "new:1", Scope: ProxyScopeBoth}
	hookCalls := 0
	var hookSnap ProxySnapshot
	rep := svc.ApplyConfirmed(draft, expected, func(snap ProxySnapshot, scope ProxyScope) error {
		hookCalls++
		hookSnap = snap
		if scope != ProxyScopeBoth {
			t.Errorf("hook scope = %q", scope)
		}
		return nil
	})
	if !rep.OK || hookCalls != 1 || len(f.writesUser) != 1 || len(f.writesMach) != 1 {
		t.Fatalf("confirmed apply = %+v hook=%d writes=%d/%d", rep, hookCalls, len(f.writesUser), len(f.writesMach))
	}
	if hookSnap.WinINet.Config.Endpoint().Server != "old:1" || hookSnap.WinHTTP.Config.Endpoint().Server != "corp:1" {
		t.Errorf("beforeWrite snapshot = %+v / %+v", hookSnap.WinINet, hookSnap.WinHTTP)
	}

	// State drift after the preview must block without re-planning or writing.
	expected = svc.ReadSnapshot()
	f.wininet.Server = "external:2"
	writesUser, writesMach := len(f.writesUser), len(f.writesMach)
	hookCalls = 0
	rep = svc.ApplyConfirmed(ProxyConfig{Enabled: true, Server: "new:2", Scope: ProxyScopeBoth}, expected, func(ProxySnapshot, ProxyScope) error {
		hookCalls++
		return nil
	})
	if rep.OK || len(f.writesUser) != writesUser || len(f.writesMach) != writesMach || hookCalls != 0 ||
		!strings.Contains(rep.Err, "预览后") || !strings.Contains(rep.Err, "重新读取并预览") {
		t.Fatalf("drift report = %+v writes=%d/%d hook=%d", rep, len(f.writesUser), len(f.writesMach), hookCalls)
	}

	// Account drift blocks too.
	expected = svc.ReadSnapshot()
	other := sameInteractiveAccount()
	other.User, other.SID = `DOM\admin`, "S-2"
	f.account = other
	rep = svc.ApplyConfirmed(ProxyConfig{Enabled: true, Server: "new:3", Scope: ProxyScopeUser}, expected, nil)
	if rep.OK || !strings.Contains(rep.Err, "预览后操作账户已变化") || len(f.writesUser) != writesUser {
		t.Fatalf("account drift report = %+v", rep)
	}
	f.account = sameInteractiveAccount()

	// A failing beforeWrite persistence hook blocks before any write.
	expected = svc.ReadSnapshot()
	rep = svc.ApplyConfirmed(ProxyConfig{Enabled: true, Server: "new:4", Scope: ProxyScopeBoth}, expected, func(ProxySnapshot, ProxyScope) error {
		return errors.New("磁盘只读")
	})
	if rep.OK || len(f.writesUser) != writesUser || len(f.writesMach) != writesMach ||
		!strings.Contains(rep.Err, "保存原值快照失败，未写入系统") {
		t.Fatalf("beforeWrite failure report = %+v writes=%d/%d", rep, len(f.writesUser), len(f.writesMach))
	}

	// A read error appearing after the preview blocks as drift.
	expected = svc.ReadSnapshot()
	f.winhttpErr = errors.New("模拟 WinHTTP 读取失败")
	rep = svc.ApplyConfirmed(ProxyConfig{Enabled: true, Server: "new:5", Scope: ProxyScopeBoth}, expected, nil)
	if rep.OK || !strings.Contains(rep.Err, "预览后") || len(f.writesUser) != writesUser || len(f.writesMach) != writesMach {
		t.Fatalf("read drift report = %+v", rep)
	}
	f.winhttpErr = nil
}

func TestProxyNotifyFailureReportedIndependently(t *testing.T) {
	f := &fakeProxyBackend{
		account:   sameInteractiveAccount(),
		wininet:   ProxyEndpoint{Enabled: false, Server: "old:1"},
		notifyErr: errors.New("模拟 InternetSetOption 失败"),
	}
	svc := f.service()
	rep := svc.ApplyDraft(ProxyConfig{Enabled: true, Server: "127.0.0.1:7890", Scope: ProxyScopeUser})
	if !rep.OK || rep.NoChange || len(rep.Scopes) != 1 || rep.Scopes[0].NotifyErr == "" || rep.Scopes[0].RollbackErr != "" {
		t.Fatalf("notify failure report = %+v (%s)", rep, rep.Summary())
	}
	if f.wininet.Server != "127.0.0.1:7890" || f.notifyCalls == 0 {
		t.Errorf("write/notify state = %+v calls=%d", f.wininet, f.notifyCalls)
	}
	if !strings.Contains(rep.Summary(), "系统通知失败") || !strings.Contains(rep.Scopes[0].NotifyErr, "InternetSetOption") {
		t.Errorf("notify summary = %q", rep.Summary())
	}
	// Environment path gets the notification failure as a typed independent error.
	f.wininet.Enabled = false
	f.writesUser = nil
	err := svc.WriteTarget(ProxyConfig{Enabled: true, Server: "127.0.0.1:7891", Scope: ProxyScopeUser})
	var ne *ProxyNotifyError
	if !errors.As(err, &ne) || ne.Err == nil || !strings.Contains(ne.Error(), "系统通知失败") {
		t.Fatalf("WriteTarget notify error = %v", err)
	}
	if f.wininet.Server != "127.0.0.1:7891" {
		t.Errorf("WriteTarget did not write before reporting notify: %+v", f.wininet)
	}
}

func TestMergeOriginalBeforeWriteAccountAndScope(t *testing.T) {
	good := sameInteractiveAccount()
	snap1 := ProxySnapshot{
		Account: good,
		WinINet: ProxyScopeStatus{Scope: ProxyScopeUser, OK: true, Config: ProxyEndpointConfig(ProxyEndpoint{Enabled: false, Server: "old:1"}, ProxyScopeUser)},
		WinHTTP: ProxyScopeStatus{Scope: ProxyScopeWinHTTP, OK: true, Config: ProxyEndpointConfig(ProxyEndpoint{Enabled: true, Server: "corp:1"}, ProxyScopeWinHTTP)},
	}
	orig, changed, err := MergeOriginalBeforeWrite(nil, snap1, ProxyScopeUser)
	if err != nil || !changed || orig == nil || NormalizeProxyScope(orig.Scope) != ProxyScopeUser || orig.WinINet.Server != "old:1" {
		t.Fatalf("initial merge = %+v changed=%v err=%v", orig, changed, err)
	}
	// Later WinINet is changed, then WinHTTP is changed under the same account.
	// The already-covered WinINet original must not be overwritten; the newly
	// covered WinHTTP original records its own pre-write value.
	snap2 := ProxySnapshot{
		Account: good,
		WinINet: ProxyScopeStatus{Scope: ProxyScopeUser, OK: true, Config: ProxyEndpointConfig(ProxyEndpoint{Enabled: true, Server: "new1:1"}, ProxyScopeUser)},
		WinHTTP: ProxyScopeStatus{Scope: ProxyScopeWinHTTP, OK: true, Config: ProxyEndpointConfig(ProxyEndpoint{Enabled: true, Server: "corp:2"}, ProxyScopeWinHTTP)},
	}
	merged, changed, err := MergeOriginalBeforeWrite(orig, snap2, ProxyScopeWinHTTP)
	if err != nil || !changed || merged == nil {
		t.Fatalf("merge winhttp = %+v changed=%v err=%v", merged, changed, err)
	}
	if NormalizeProxyScope(merged.Scope) != ProxyScopeBoth || merged.WinINet.Server != "old:1" || merged.WinHTTP.Server != "corp:2" {
		t.Errorf("merged original = %+v", merged)
	}
	// A repeat merge for already covered scopes is a no-op (never overwrites).
	again, changed, err := MergeOriginalBeforeWrite(merged, snap2, ProxyScopeBoth)
	if err != nil || changed || again.WinINet.Server != "old:1" || again.WinHTTP.Server != "corp:2" {
		t.Errorf("repeat merge = %+v changed=%v err=%v", again, changed, err)
	}
	// A different account cannot replace the recorded original.
	other := good
	other.User, other.SID = `DOM\admin`, "S-2"
	snapOther := snap2
	snapOther.Account = other
	if _, _, err := MergeOriginalBeforeWrite(merged, snapOther, ProxyScopeUser); err == nil || !strings.Contains(err.Error(), "不覆盖") {
		t.Errorf("cross-account merge error = %v", err)
	}
	// A credential-bearing original is refused.
	badSnap := snap1
	badSnap.WinINet.Config = ProxyEndpointConfig(ProxyEndpoint{Enabled: true, Server: "http://u:p@host:80"}, ProxyScopeUser)
	if _, _, err := MergeOriginalBeforeWrite(nil, badSnap, ProxyScopeUser); err == nil || !strings.Contains(err.Error(), "凭据") {
		t.Errorf("credential original error = %v", err)
	}
}
