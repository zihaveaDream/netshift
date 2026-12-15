package ui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/sysnet"
)

func proxyUITestAccount() sysnet.ProxyAccount {
	return sysnet.ProxyAccount{User: `DOM\alice`, SID: "S-1", Elevated: true,
		InteractiveUser: `DOM\alice`, InteractiveSID: "S-1", InteractiveKnown: true, Known: true}
}

type proxyUIFake struct {
	account      sysnet.ProxyAccount
	wininet      sysnet.ProxyEndpoint
	winhttp      sysnet.ProxyEndpoint
	wininetErr   error
	winhttpErr   error
	writeUserErr error
	writeMachErr error
	mismatch     bool
	notifyErr    error
	notifyCalls  int
	reads        int
	writesUser   []sysnet.ProxyEndpoint
	writesMach   []sysnet.ProxyEndpoint
}

func (f *proxyUIFake) service() *sysnet.ProxyService {
	svc := sysnet.NewProxyService(sysnet.ProxyBackend{
		Account: func() sysnet.ProxyAccount { return f.account },
		ReadWinINet: func() (sysnet.ProxyEndpoint, error) {
			f.reads++
			if f.wininetErr != nil {
				return sysnet.ProxyEndpoint{}, f.wininetErr
			}
			return f.wininet, nil
		},
		WriteWinINet: func(ep sysnet.ProxyEndpoint) error {
			f.writesUser = append(f.writesUser, ep)
			if f.writeUserErr != nil {
				return f.writeUserErr
			}
			f.wininet = ep
			return nil
		},
		ReadWinHTTP: func() (sysnet.ProxyEndpoint, error) {
			f.reads++
			if f.winhttpErr != nil {
				return sysnet.ProxyEndpoint{}, f.winhttpErr
			}
			return f.winhttp, nil
		},
		WriteWinHTTP: func(ep sysnet.ProxyEndpoint) error {
			f.writesMach = append(f.writesMach, ep)
			if f.writeMachErr != nil {
				return f.writeMachErr
			}
			if f.mismatch {
				f.mismatch = false
				f.winhttp = sysnet.ProxyEndpoint{Enabled: true, Server: "9.9.9.9:1"}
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
	svc.SetNow(func() time.Time { return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC) })
	return svc
}

func newProxyUITestApp(t *testing.T, f *proxyUIFake) *App {
	t.Helper()
	app := newTestApp(t)
	app.SysNet.ProxyService = f.service()
	app.SysNet.Tab = 0
	return app
}

func TestProxyPageReadsBothScopesAndRefreshKeepsHostsDraft(t *testing.T) {
	f := &proxyUIFake{
		account: proxyUITestAccount(),
		wininet: sysnet.ProxyEndpoint{Enabled: true, Server: "127.0.0.1:7890", Override: "localhost;10.*"},
		winhttp: sysnet.ProxyEndpoint{Enabled: true, Server: "corp:3128", Override: "<local>"},
	}
	app := newProxyUITestApp(t, f)
	app.SysNet.Hosts = sysnet.ParseHosts("hosts", "127.0.0.1 localhost\n")
	app.SysNet.Hosts.Entries[0].Comment = "未保存的草稿"
	app.SysNet.NewHostIP = "10.0.0.4"
	app.SysNet.NewHostDomain = "draft.local"
	hostsPtr := app.SysNet.Hosts

	app.loadSysNetProxy()
	if !app.SysNet.ProxySnapshotLoaded || !app.SysNet.ProxySnapshot.WinINet.OK || !app.SysNet.ProxySnapshot.WinHTTP.OK {
		t.Fatalf("snapshot = %+v", app.SysNet.ProxySnapshot)
	}
	if app.SysNet.Proxy.Server != "127.0.0.1:7890" || app.SysNet.Proxy.Override != "localhost;10.*" {
		t.Errorf("draft not seeded from WinINet: %+v", app.SysNet.Proxy)
	}
	readsAfterLoad := f.reads
	tt := ui.NewTester(app.SysNetView, 900, 860)
	assertHoverHelp(t, tt, "Windows 系统代理说明", "WinINet 作用于当前用户", "不保存口令")
	assertHoverHelp(t, tt, "例外列表说明", "用分号分隔")
	assertHoverHelp(t, tt, "PAC 文本说明", "WinHTTP 不支持 PAC")
	for _, want := range []string{
		"操作账户：DOM\\alice（管理员权限）", "登录会话 DOM\\alice",
		"用户 WinINet 状态", "启用 127.0.0.1:7890", "WinHTTP 状态", "启用 corp:3128",
		"本地方案：", "例外列表：", "PAC 文本：", "变更预览",
	} {
		if !tt.HasText(want) {
			t.Errorf("proxy page missing %q: %v", want, tt.Texts())
		}
	}
	// Rendering must not call the proxy backend.
	if f.reads != readsAfterLoad || len(f.writesUser) != 0 || len(f.writesMach) != 0 {
		t.Errorf("rendering touched backend: reads %d -> %d writes %d/%d", readsAfterLoad, f.reads, len(f.writesUser), len(f.writesMach))
	}

	// Refresh on the proxy page reloads only the proxy; the Hosts draft stays.
	f.wininet.Server = "10.9.9.9:3128"
	f.winhttp.Server = "corp2:3128"
	if err := tt.Click("刷新读取"); err != nil {
		t.Fatal(err)
	}
	if app.SysNet.ProxySnapshot.WinINet.Config.Endpoint().Server != "10.9.9.9:3128" ||
		app.SysNet.ProxySnapshot.WinHTTP.Config.Endpoint().Server != "corp2:3128" {
		t.Errorf("refresh did not reload proxy snapshot: %+v", app.SysNet.ProxySnapshot)
	}
	if app.SysNet.Hosts != hostsPtr || app.SysNet.Hosts.Entries[0].Comment != "未保存的草稿" ||
		app.SysNet.NewHostIP != "10.0.0.4" || app.SysNet.NewHostDomain != "draft.local" {
		t.Errorf("proxy refresh reset Hosts draft: %+v %q %q", app.SysNet.Hosts, app.SysNet.NewHostIP, app.SysNet.NewHostDomain)
	}
	if !strings.Contains(app.statusText(), "Hosts 草稿未改动") {
		t.Errorf("refresh status = %q", app.statusText())
	}
	if len(f.writesUser) != 0 || len(f.writesMach) != 0 {
		t.Errorf("refresh wrote proxy: %+v %+v", f.writesUser, f.writesMach)
	}
}

func TestProxySchemeApplyRecentOriginalFailureAndRestore(t *testing.T) {
	f := &proxyUIFake{
		account: proxyUITestAccount(),
		wininet: sysnet.ProxyEndpoint{Enabled: false, Server: "old:1", Override: "localhost"},
		winhttp: sysnet.ProxyEndpoint{Enabled: true, Server: "corp:3128"},
	}
	app := newProxyUITestApp(t, f)
	app.loadSysNetProxy()

	// Explicit original snapshot capture stores the account-bound snapshot
	// without writing any system setting.
	app.SysNet.ProxyScopeLabel = proxyScopeLabels[0]
	app.captureProxyOriginal()
	if !strings.HasPrefix(app.statusText(), "✓ 已按当前账户记录代理原值快照") {
		t.Errorf("capture original status = %q", app.statusText())
	}
	prefsCapture, _ := app.store.LoadProxyPreferences()
	if prefsCapture.Original == nil || prefsCapture.Original.Account.SID != "S-1" ||
		sysnet.NormalizeProxyScope(prefsCapture.Original.Scope) != sysnet.ProxyScopeUser ||
		prefsCapture.Original.WinINet.Server != "old:1" {
		t.Errorf("explicit original = %+v", prefsCapture.Original)
	}
	if len(f.writesUser) != 0 || len(f.writesMach) != 0 {
		t.Error("capturing original snapshot wrote proxy")
	}

	// Save a local scheme; override list is normalised and nothing is written.
	app.SysNet.ProxySchemeName = "公司代理"
	app.SysNet.Proxy.Enabled = true
	app.SysNet.Proxy.Server = "127.0.0.1:7890"
	app.SysNet.Proxy.Override = " localhost ; 127.* ; localhost "
	app.SysNet.Proxy.PAC = "http://wpad/wpad.dat"
	app.SysNet.ProxyScopeLabel = proxyScopeLabels[0]
	app.saveProxyScheme()
	if !strings.HasPrefix(app.statusText(), "✓ 已保存代理方案 公司代理") {
		t.Fatalf("save scheme status = %q", app.statusText())
	}
	if len(f.writesUser) != 0 || len(f.writesMach) != 0 {
		t.Fatalf("saving a scheme wrote the system: %+v %+v", f.writesUser, f.writesMach)
	}
	prefs, err := app.store.LoadProxyPreferences()
	if err != nil {
		t.Fatal(err)
	}
	s, ok := prefs.Find("公司代理")
	if !ok || !s.Enabled || s.Server != "127.0.0.1:7890" || s.Override != "localhost;127.*" ||
		s.PAC != "http://wpad/wpad.dat" || sysnet.NormalizeProxyScope(s.Scope) != sysnet.ProxyScopeUser {
		t.Fatalf("saved scheme = %+v", s)
	}

	// Apply the scheme through the page button: WinINet written once,
	// WinHTTP untouched; report, original snapshot and recent stats stored.
	tt := ui.NewTester(app.SysNetView, 900, 900)
	if err := tt.Click("保存并立即生效"); err != nil {
		t.Fatal(err)
	}
	if len(f.writesUser) != 1 || len(f.writesMach) != 0 {
		t.Fatalf("user apply writes = %d/%d", len(f.writesUser), len(f.writesMach))
	}
	if f.wininet.Server != "127.0.0.1:7890" || f.wininet.PAC != "http://wpad/wpad.dat" || !f.wininet.Enabled {
		t.Errorf("wininet after apply = %+v", f.wininet)
	}
	if f.winhttp.Server != "corp:3128" || !f.winhttp.Enabled {
		t.Errorf("user apply changed WinHTTP: %+v", f.winhttp)
	}
	if app.SysNet.ProxyReport == nil || !app.SysNet.ProxyReport.OK || len(app.SysNet.ProxyReport.Scopes) != 1 {
		t.Fatalf("report = %+v", app.SysNet.ProxyReport)
	}
	if !strings.Contains(app.statusText(), "已应用并回读一致") || !strings.Contains(app.statusText(), "写入成功、回读一致") {
		t.Errorf("apply status = %q", app.statusText())
	}
	prefs, _ = app.store.LoadProxyPreferences()
	if prefs.Original == nil || prefs.Original.Account.SID != "S-1" ||
		sysnet.NormalizeProxyScope(prefs.Original.Scope) != sysnet.ProxyScopeUser ||
		prefs.Original.WinINet.Server != "old:1" || prefs.Original.WinINet.Enabled {
		t.Errorf("original snapshot = %+v", prefs.Original)
	}
	updated, _ := prefs.Find("公司代理")
	if updated.UseCount != 1 || updated.LastUsedAt.IsZero() || len(prefs.Recent) != 1 || prefs.Recent[0] != "公司代理" {
		t.Errorf("recent use = %+v %v", updated, prefs.Recent)
	}
	tt.Frame()
	for _, want := range []string{"上次应用报告", "写入与回读分别报告", "回读一致", "已记录原值快照"} {
		if !tt.HasText(want) {
			t.Errorf("report/original not shown %q: %v", want, tt.Texts())
		}
	}

	// Save and apply a both-scope scheme: both stores written, recent first,
	// original snapshot from before the first apply stays unchanged.
	app.SysNet.ProxySchemeName = "双栈代理"
	app.SysNet.Proxy.Enabled = true
	app.SysNet.Proxy.Server = "10.0.0.8:8080"
	app.SysNet.Proxy.PAC = ""
	app.SysNet.ProxyScopeLabel = proxyScopeLabels[2]
	app.saveProxyScheme()
	app.saveProxy(app.SysNet.Proxy)
	if len(f.writesUser) != 2 || len(f.writesMach) != 1 {
		t.Fatalf("both apply writes = %d/%d", len(f.writesUser), len(f.writesMach))
	}
	if !f.wininet.Enabled || f.wininet.Server != "10.0.0.8:8080" || !f.winhttp.Enabled || f.winhttp.Server != "10.0.0.8:8080" {
		t.Errorf("both apply state = %+v / %+v", f.wininet, f.winhttp)
	}
	if app.SysNet.ProxyReport == nil || !app.SysNet.ProxyReport.OK || len(app.SysNet.ProxyReport.Scopes) != 2 {
		t.Errorf("both report = %+v", app.SysNet.ProxyReport)
	}
	prefs, _ = app.store.LoadProxyPreferences()
	if len(prefs.Recent) != 2 || prefs.Recent[0] != "双栈代理" {
		t.Errorf("recent after second apply = %v", prefs.Recent)
	}
	if prefs.Original == nil || prefs.Original.WinINet.Server != "old:1" {
		t.Errorf("original snapshot overwritten: %+v", prefs.Original)
	}

	// Scheme loading fills the draft without writing the system; deletion
	// removes the scheme and its recent entry.
	writesBeforeLoad := len(f.writesUser) + len(f.writesMach)
	app.loadProxyScheme("公司代理")
	if app.SysNet.ProxySchemeName != "公司代理" || !app.SysNet.Proxy.Enabled || app.SysNet.Proxy.Server != "127.0.0.1:7890" ||
		app.SysNet.Proxy.PAC != "http://wpad/wpad.dat" || app.SysNet.ProxyScopeLabel != proxyScopeLabels[0] {
		t.Errorf("loaded scheme draft = %+v / %q / %q", app.SysNet.Proxy, app.SysNet.ProxySchemeName, app.SysNet.ProxyScopeLabel)
	}
	if len(f.writesUser)+len(f.writesMach) != writesBeforeLoad {
		t.Error("loading a scheme wrote the system")
	}
	app.deleteProxyScheme("双栈代理")
	prefs, _ = app.store.LoadProxyPreferences()
	if _, ok := prefs.Find("双栈代理"); ok {
		t.Error("deleted scheme still present")
	}
	if len(prefs.Recent) != 1 || prefs.Recent[0] != "公司代理" {
		t.Errorf("recent after delete = %v", prefs.Recent)
	}
	// Restore the both-scope draft for the failure tests below.
	app.SysNet.ProxySchemeName = ""
	app.SysNet.Proxy.Enabled = true
	app.SysNet.Proxy.Server = "10.0.0.8:8080"
	app.SysNet.Proxy.Override = ""
	app.SysNet.Proxy.PAC = ""
	app.SysNet.ProxyScopeLabel = proxyScopeLabels[2]

	// WinHTTP write failure rolls WinINet back and reports write failure.
	beforeUserServer, beforeMachServer := f.wininet.Server, f.winhttp.Server
	f.writeMachErr = errors.New("模拟 WinHTTP 写入失败")
	app.SysNet.Proxy.Server = "10.1.1.1:8080"
	app.SysNet.ProxyScopeLabel = proxyScopeLabels[2]
	app.saveProxy(app.SysNet.Proxy)
	if app.SysNet.ProxyReport == nil || app.SysNet.ProxyReport.OK || !app.SysNet.ProxyReport.RolledBack {
		t.Fatalf("write failure report = %+v", app.SysNet.ProxyReport)
	}
	if f.wininet.Server != beforeUserServer || f.winhttp.Server != beforeMachServer {
		t.Errorf("rollback state = %+v / %+v", f.wininet, f.winhttp)
	}
	tt.Frame()
	if !tt.HasText("写入失败") || !tt.HasText("已回滚") || !strings.Contains(app.statusText(), "已回滚") {
		t.Errorf("write failure not clearly reported: %q %v", app.statusText(), tt.Texts())
	}
	f.writeMachErr = nil

	// Read-back mismatch with a third value is treated as an external change:
	// WinINet is rolled back, the WinHTTP external value is preserved.
	f.mismatch = true
	app.SysNet.Proxy.Server = "10.2.2.2:8080"
	app.saveProxy(app.SysNet.Proxy)
	rep := app.SysNet.ProxyReport
	if rep == nil || rep.OK || rep.RolledBack || !rep.ExternalPreserved || !strings.Contains(rep.Err, "回读不一致") {
		t.Fatalf("mismatch report = %+v", rep)
	}
	if len(rep.Scopes) != 2 || !rep.Scopes[1].Written || !rep.Scopes[1].ReadbackOK || rep.Scopes[1].Matched ||
		rep.Scopes[1].WriteErrorState != sysnet.ProxyWriteErrExternal {
		t.Errorf("mismatch scope report = %+v", rep.Scopes)
	}
	if f.wininet.Server != beforeUserServer || f.winhttp.Server != "9.9.9.9:1" {
		t.Errorf("mismatch rollback/external state = %+v / %+v", f.wininet, f.winhttp)
	}
	tt.Frame()
	if !tt.HasText("回读不一致") || !tt.HasText("外部修改已保留") {
		t.Errorf("mismatch UI = %v", tt.Texts())
	}

	// Independent read error: WinHTTP status fails while WinINet stays valid;
	// both-scope preview is blocked, user-only preview is not.
	f.winhttpErr = errors.New("模拟 WinHTTP 读取失败")
	app.loadSysNetProxy()
	if !app.SysNet.ProxySnapshot.WinINet.OK || app.SysNet.ProxySnapshot.WinHTTP.OK {
		t.Errorf("snapshot independent errors = %+v", app.SysNet.ProxySnapshot)
	}
	if !strings.Contains(app.SysNet.ProxyErr, "WinHTTP 读取失败") {
		t.Errorf("ProxyErr = %q", app.SysNet.ProxyErr)
	}
	tt.Frame()
	if !tt.HasText("WinHTTP 状态") || !tt.HasText("读取失败：模拟 WinHTTP 读取失败") {
		t.Errorf("read error not shown: %v", tt.Texts())
	}
	app.SysNet.ProxyScopeLabel = proxyScopeLabels[2]
	if prev, ok := app.proxyPreview(); !ok || len(prev.Blockers) == 0 {
		t.Errorf("both preview should be blocked by WinHTTP read error: %+v", prev.Blockers)
	}
	app.SysNet.ProxyScopeLabel = proxyScopeLabels[0]
	if prev, ok := app.proxyPreview(); !ok || len(prev.Blockers) != 0 {
		t.Errorf("user preview blocked by WinHTTP read error: %+v", prev.Blockers)
	}
	f.winhttpErr = nil
	app.SysNet.ProxyScopeLabel = proxyScopeLabels[0]

	// Another elevated account is refused before writing; memory/disk and the
	// original snapshot stay as they were.
	other := proxyUITestAccount()
	other.User, other.SID = `DOM\admin`, "S-2"
	f.account = other
	app.loadSysNetProxy()
	writesBefore := len(f.writesUser) + len(f.writesMach)
	app.SysNet.Proxy.Server = "10.5.5.5:8080"
	app.saveProxy(app.SysNet.Proxy)
	if app.SysNet.ProxyReport == nil || app.SysNet.ProxyReport.OK || len(f.writesUser)+len(f.writesMach) != writesBefore {
		t.Errorf("multi-account apply not blocked: %+v writes=%d", app.SysNet.ProxyReport, len(f.writesUser)+len(f.writesMach))
	}
	if !strings.Contains(app.SysNet.ProxyReport.Err, "不一致") {
		t.Errorf("multi-account error = %q", app.SysNet.ProxyReport.Err)
	}
	prefs, _ = app.store.LoadProxyPreferences()
	if prefs.Original == nil {
		t.Error("blocked apply cleared original snapshot")
	}
	// Cross-account restore is refused too.
	app.restoreProxyOriginal()
	if app.SysNet.ProxyReport == nil || app.SysNet.ProxyReport.OK || len(f.writesUser)+len(f.writesMach) != writesBefore {
		t.Errorf("cross-account restore not blocked: %+v", app.SysNet.ProxyReport)
	}
	prefs, _ = app.store.LoadProxyPreferences()
	if prefs.Original == nil {
		t.Error("cross-account restore cleared original")
	}

	// Back on the original account, restore puts WinINet back and clears the
	// recorded original; WinHTTP is not in the original scope.
	f.account = proxyUITestAccount()
	app.restoreProxyOriginal()
	if app.SysNet.ProxyReport == nil || !app.SysNet.ProxyReport.OK {
		t.Fatalf("restore failed: %+v", app.SysNet.ProxyReport)
	}
	if f.wininet.Enabled || f.wininet.Server != "old:1" || f.wininet.Override != "localhost" {
		t.Errorf("WinINet not restored: %+v", f.wininet)
	}
	prefs, _ = app.store.LoadProxyPreferences()
	if prefs.Original != nil {
		t.Errorf("restore did not clear original: %+v", prefs.Original)
	}
	if !strings.Contains(app.statusText(), "已恢复原值快照") {
		t.Errorf("restore status = %q", app.statusText())
	}
}

func TestProxyCredentialsPACValidationAndOneClickClose(t *testing.T) {
	f := &proxyUIFake{
		account: proxyUITestAccount(),
		wininet: sysnet.ProxyEndpoint{Enabled: false, Server: "old:1"},
		winhttp: sysnet.ProxyEndpoint{Enabled: false},
	}
	app := newProxyUITestApp(t, f)
	app.loadSysNetProxy()

	// Credential-bearing server/PAC rejected for schemes and apply; nothing
	// written, no credential stored or displayed.
	app.SysNet.ProxySchemeName = "坏方案"
	app.SysNet.Proxy.Enabled = true
	app.SysNet.Proxy.Server = "http://user:pass@10.0.0.9:8080"
	app.saveProxyScheme()
	if !strings.HasPrefix(app.statusText(), "✗ ") || !strings.Contains(app.statusText(), "用户名口令") {
		t.Errorf("credential scheme status = %q", app.statusText())
	}
	prefs, _ := app.store.LoadProxyPreferences()
	if len(prefs.Schemes) != 0 {
		t.Errorf("credential scheme saved: %+v", prefs.Schemes)
	}
	tt := ui.NewTester(app.SysNetView, 900, 900)
	if strings.Contains(strings.Join(tt.Texts(), " "), "user:pass") || strings.Contains(app.statusText(), "user:pass") {
		t.Errorf("credential displayed or in status: %v / %q", tt.Texts(), app.statusText())
	}
	app.saveProxy(app.SysNet.Proxy)
	if app.SysNet.ProxyReport == nil || app.SysNet.ProxyReport.OK || len(f.writesUser) != 0 {
		t.Errorf("credential apply not blocked: %+v writes=%d", app.SysNet.ProxyReport, len(f.writesUser))
	}
	if strings.Contains(app.SysNet.ProxyReport.Summary(), "user:pass") {
		t.Errorf("credential leaked in report: %q", app.SysNet.ProxyReport.Summary())
	}
	tt.Frame()
	if strings.Contains(strings.Join(tt.Texts(), " "), "user:pass") {
		t.Errorf("credential leaked in preview/report UI: %v", tt.Texts())
	}

	// PAC with credentials or with WinHTTP scope rejected; no writes.
	app.SysNet.Proxy.Server = "127.0.0.1:7890"
	app.SysNet.Proxy.PAC = "http://user:pass@wpad/wpad.dat"
	app.saveProxy(app.SysNet.Proxy)
	if app.SysNet.ProxyReport == nil || app.SysNet.ProxyReport.OK || len(f.writesUser) != 0 {
		t.Errorf("credential PAC not blocked: %+v", app.SysNet.ProxyReport)
	}
	app.SysNet.Proxy.PAC = "http://wpad/wpad.dat"
	app.SysNet.ProxyScopeLabel = proxyScopeLabels[1]
	app.saveProxy(app.SysNet.Proxy)
	if app.SysNet.ProxyReport == nil || app.SysNet.ProxyReport.OK || len(f.writesUser) != 0 || len(f.writesMach) != 0 {
		t.Errorf("PAC on WinHTTP not blocked: %+v writes=%d/%d", app.SysNet.ProxyReport, len(f.writesUser), len(f.writesMach))
	}
	if !strings.Contains(app.SysNet.ProxyReport.Err, "WinHTTP 不支持 PAC") {
		t.Errorf("PAC WinHTTP error = %q", app.SysNet.ProxyReport.Err)
	}

	// Valid user proxy applies, then 一键关闭代理 disables it and clears PAC.
	app.SysNet.ProxyScopeLabel = proxyScopeLabels[0]
	app.SysNet.Proxy.Enabled = true
	app.SysNet.Proxy.Server = "127.0.0.1:7890"
	app.SysNet.Proxy.Override = " localhost ; 10.* ; localhost "
	app.SysNet.Proxy.PAC = ""
	app.SysNet.ProxySchemeName = ""
	app.saveProxy(app.SysNet.Proxy)
	if app.SysNet.ProxyReport == nil || !app.SysNet.ProxyReport.OK || !f.wininet.Enabled || f.wininet.Override != "localhost;10.*" {
		t.Fatalf("valid apply failed: %+v / %+v", app.SysNet.ProxyReport, f.wininet)
	}
	tt.Frame()
	if err := tt.Click("一键关闭代理"); err != nil {
		t.Fatal(err)
	}
	if app.SysNet.ProxyReport == nil || !app.SysNet.ProxyReport.OK || f.wininet.Enabled || f.wininet.PAC != "" {
		t.Errorf("one-click close state = %+v / %+v", app.SysNet.ProxyReport, f.wininet)
	}
	// The local preference file never contains credentials.
	if raw, err := os.ReadFile(filepath.Join(app.store.Dir, "settings.json")); err == nil {
		if strings.Contains(string(raw), "user:pass") {
			t.Errorf("settings.json contains credentials: %s", raw)
		}
	}
}

func TestProxyPreWriteOriginalStorageFailureAndSuccessCount(t *testing.T) {
	f := &proxyUIFake{
		account: proxyUITestAccount(),
		wininet: sysnet.ProxyEndpoint{Enabled: false, Server: "old:1"},
		winhttp: sysnet.ProxyEndpoint{Enabled: true, Server: "corp:1"},
	}
	app := newProxyUITestApp(t, f)
	app.loadSysNetProxy()
	app.SysNet.ProxySchemeName = "双栈方案"
	app.SysNet.Proxy.Enabled = true
	app.SysNet.Proxy.Server = "10.0.0.9:8080"
	app.SysNet.Proxy.PAC = ""
	app.SysNet.ProxyScopeLabel = proxyScopeLabels[2]
	app.saveProxyScheme()

	// Storage failure of the original snapshot blocks the write before any
	// system change and does not count the scheme as used.
	clear := blockSettingsWrite(t, app)
	app.saveProxy(app.SysNet.Proxy)
	if app.SysNet.ProxyReport == nil || app.SysNet.ProxyReport.OK ||
		!strings.Contains(app.SysNet.ProxyReport.Err, "保存原值快照失败，未写入系统") {
		t.Fatalf("storage failure report = %+v", app.SysNet.ProxyReport)
	}
	if len(f.writesUser) != 0 || len(f.writesMach) != 0 {
		t.Fatalf("storage failure wrote the system: %d/%d", len(f.writesUser), len(f.writesMach))
	}
	if f.wininet.Server != "old:1" || f.winhttp.Server != "corp:1" {
		t.Errorf("storage failure changed backend: %+v / %+v", f.wininet, f.winhttp)
	}
	prefs, _ := app.store.LoadProxyPreferences()
	if prefs.Original != nil {
		t.Errorf("failed storage left original: %+v", prefs.Original)
	}
	if s, ok := prefs.Find("双栈方案"); !ok || s.UseCount != 0 {
		t.Errorf("blocked apply counted use: %+v", s)
	}
	clear()

	// A write failure after persistence still has both pre-write endpoints
	// recorded; rollback restores the system and no success is counted.
	f.writeMachErr = errors.New("模拟 WinHTTP 写入失败")
	app.saveProxy(app.SysNet.Proxy)
	rep := app.SysNet.ProxyReport
	if rep == nil || rep.OK || !rep.RolledBack {
		t.Fatalf("write failure report = %+v", rep)
	}
	if f.wininet.Server != "old:1" || f.winhttp.Server != "corp:1" {
		t.Errorf("rollback state = %+v / %+v", f.wininet, f.winhttp)
	}
	prefs, _ = app.store.LoadProxyPreferences()
	if prefs.Original == nil || sysnet.NormalizeProxyScope(prefs.Original.Scope) != sysnet.ProxyScopeBoth ||
		prefs.Original.WinINet.Server != "old:1" || !prefs.Original.WinHTTP.Enabled || prefs.Original.WinHTTP.Server != "corp:1" {
		t.Errorf("pre-write original missing: %+v", prefs.Original)
	}
	if s, ok := prefs.Find("双栈方案"); !ok || s.UseCount != 0 {
		t.Errorf("rolled-back apply counted use: %+v", s)
	}
	f.writeMachErr = nil

	// Verified change counts once; a no-change repeat does not count again.
	app.saveProxy(app.SysNet.Proxy)
	if app.SysNet.ProxyReport == nil || !app.SysNet.ProxyReport.OK || app.SysNet.ProxyReport.NoChange {
		t.Fatalf("verified apply report = %+v", app.SysNet.ProxyReport)
	}
	prefs, _ = app.store.LoadProxyPreferences()
	if s, ok := prefs.Find("双栈方案"); !ok || s.UseCount != 1 || s.LastUsedAt.IsZero() {
		t.Errorf("verified apply use = %+v", s)
	}
	app.saveProxy(app.SysNet.Proxy)
	if app.SysNet.ProxyReport == nil || !app.SysNet.ProxyReport.OK || !app.SysNet.ProxyReport.NoChange {
		t.Fatalf("repeat apply report = %+v", app.SysNet.ProxyReport)
	}
	prefs, _ = app.store.LoadProxyPreferences()
	if s, _ := prefs.Find("双栈方案"); s.UseCount != 1 {
		t.Errorf("no-change apply counted use: %+v", s)
	}
}

func TestProxyOriginalMergeScopesAndRestoreFailureKeepsOriginal(t *testing.T) {
	f := &proxyUIFake{
		account: proxyUITestAccount(),
		wininet: sysnet.ProxyEndpoint{Enabled: false, Server: "old:1"},
		winhttp: sysnet.ProxyEndpoint{Enabled: true, Server: "corp:1"},
	}
	app := newProxyUITestApp(t, f)
	app.loadSysNetProxy()
	app.SysNet.ProxySchemeName = ""
	// First apply only user WinINet.
	app.SysNet.ProxyScopeLabel = proxyScopeLabels[0]
	app.SysNet.Proxy.Enabled = true
	app.SysNet.Proxy.Server = "new1:1"
	app.saveProxy(app.SysNet.Proxy)
	if app.SysNet.ProxyReport == nil || !app.SysNet.ProxyReport.OK {
		t.Fatalf("user apply failed: %+v", app.SysNet.ProxyReport)
	}
	prefs, _ := app.store.LoadProxyPreferences()
	if prefs.Original == nil || sysnet.NormalizeProxyScope(prefs.Original.Scope) != sysnet.ProxyScopeUser || prefs.Original.WinINet.Server != "old:1" {
		t.Fatalf("initial original = %+v", prefs.Original)
	}
	// WinHTTP changes externally before the second (WinHTTP-scope) apply; the
	// new scope's pre-write value must be recorded while the already-covered
	// WinINet original is not overwritten.
	f.winhttp = sysnet.ProxyEndpoint{Enabled: true, Server: "corp:2"}
	app.loadSysNetProxy()
	app.SysNet.ProxyScopeLabel = proxyScopeLabels[1]
	app.SysNet.Proxy.Enabled = true
	app.SysNet.Proxy.Server = "new2:2"
	app.saveProxy(app.SysNet.Proxy)
	if app.SysNet.ProxyReport == nil || !app.SysNet.ProxyReport.OK || len(f.writesMach) != 1 {
		t.Fatalf("winhttp apply = %+v writes=%d", app.SysNet.ProxyReport, len(f.writesMach))
	}
	prefs, _ = app.store.LoadProxyPreferences()
	if prefs.Original == nil || sysnet.NormalizeProxyScope(prefs.Original.Scope) != sysnet.ProxyScopeBoth ||
		prefs.Original.WinINet.Server != "old:1" || prefs.Original.WinHTTP.Server != "corp:2" {
		t.Fatalf("merged original = %+v", prefs.Original)
	}
	// Restore failure keeps the recorded original (only verified committed
	// scopes are cleared).
	f.writeMachErr = errors.New("模拟恢复 WinHTTP 失败")
	app.restoreProxyOriginal()
	if app.SysNet.ProxyReport == nil || app.SysNet.ProxyReport.OK {
		t.Fatalf("restore failure report = %+v", app.SysNet.ProxyReport)
	}
	prefs, _ = app.store.LoadProxyPreferences()
	if prefs.Original == nil || sysnet.NormalizeProxyScope(prefs.Original.Scope) != sysnet.ProxyScopeBoth {
		t.Errorf("failed restore cleared original: %+v", prefs.Original)
	}
	if f.winhttp.Server != "new2:2" || f.wininet.Server != "new1:1" {
		t.Errorf("failed restore rolled back state = %+v / %+v", f.wininet, f.winhttp)
	}
	f.writeMachErr = nil
	app.restoreProxyOriginal()
	if app.SysNet.ProxyReport == nil || !app.SysNet.ProxyReport.OK {
		t.Fatalf("restore report = %+v", app.SysNet.ProxyReport)
	}
	if f.wininet.Enabled || f.wininet.Server != "old:1" || !f.winhttp.Enabled || f.winhttp.Server != "corp:2" {
		t.Errorf("restored endpoints = %+v / %+v", f.wininet, f.winhttp)
	}
	prefs, _ = app.store.LoadProxyPreferences()
	if prefs.Original != nil {
		t.Errorf("verified restore did not clear original: %+v", prefs.Original)
	}
}

func TestProxyDriftAfterPreviewBlocksUntilReRead(t *testing.T) {
	f := &proxyUIFake{
		account: proxyUITestAccount(),
		wininet: sysnet.ProxyEndpoint{Enabled: false, Server: "old1"},
		winhttp: sysnet.ProxyEndpoint{Enabled: true, Server: "corp1"},
	}
	app := newProxyUITestApp(t, f)
	app.loadSysNetProxy()
	app.SysNet.ProxyScopeLabel = proxyScopeLabels[0]
	app.SysNet.Proxy.Enabled = true
	app.SysNet.Proxy.Server = "new1:1"
	// External change after the preview snapshot was read.
	f.wininet.Server = "external2"
	app.saveProxy(app.SysNet.Proxy)
	rep := app.SysNet.ProxyReport
	if rep == nil || rep.OK || !strings.Contains(rep.Err, "预览后当前用户 WinINet 代理状态已变化") ||
		!strings.Contains(rep.Err, "重新读取并预览") {
		t.Fatalf("drift report = %+v", rep)
	}
	if len(f.writesUser) != 0 || len(f.writesMach) != 0 {
		t.Fatalf("drift wrote system: %d/%d", len(f.writesUser), len(f.writesMach))
	}
	prefs, _ := app.store.LoadProxyPreferences()
	if prefs.Original != nil {
		t.Errorf("drift persisted original: %+v", prefs.Original)
	}
	if app.SysNet.ProxySnapshot.WinINet.Config.Endpoint().Server != "old1" {
		t.Errorf("drift silently re-read snapshot: %+v", app.SysNet.ProxySnapshot.WinINet)
	}
	tt := ui.NewTester(app.SysNetView, 900, 900)
	if !tt.HasText("预览后当前用户 WinINet 代理状态已变化") {
		t.Errorf("drift not shown in UI: %v", tt.Texts())
	}
	// Re-reading shows the new state and a fresh preview; then apply succeeds
	// and records the fresh pre-write value.
	app.loadSysNetProxy()
	if app.SysNet.ProxySnapshot.WinINet.Config.Endpoint().Server != "external2" {
		t.Fatalf("refresh did not read external state: %+v", app.SysNet.ProxySnapshot.WinINet)
	}
	app.SysNet.Proxy.Enabled = true
	app.SysNet.Proxy.Server = "new1:1"
	app.SysNet.ProxyScopeLabel = proxyScopeLabels[0]
	app.saveProxy(app.SysNet.Proxy)
	if app.SysNet.ProxyReport == nil || !app.SysNet.ProxyReport.OK || len(f.writesUser) != 1 {
		t.Fatalf("apply after re-preview = %+v writes=%d", app.SysNet.ProxyReport, len(f.writesUser))
	}
	prefs, _ = app.store.LoadProxyPreferences()
	if prefs.Original == nil || prefs.Original.WinINet.Server != "external2" {
		t.Errorf("fresh original after re-preview = %+v", prefs.Original)
	}
	// Account drift after refresh also blocks.
	app.loadSysNetProxy()
	other := proxyUITestAccount()
	other.User, other.SID = `DOM\admin`, "S-2"
	f.account = other
	app.SysNet.Proxy.Enabled = true
	app.SysNet.Proxy.Server = "new3:3"
	app.saveProxy(app.SysNet.Proxy)
	if app.SysNet.ProxyReport == nil || app.SysNet.ProxyReport.OK || !strings.Contains(app.SysNet.ProxyReport.Err, "预览后操作账户已变化") ||
		len(f.writesUser) != 1 {
		t.Fatalf("account drift report = %+v writes=%d", app.SysNet.ProxyReport, len(f.writesUser))
	}
}

func TestProxyNotifyFailureReportedIndependentlyInUI(t *testing.T) {
	f := &proxyUIFake{
		account:   proxyUITestAccount(),
		wininet:   sysnet.ProxyEndpoint{Enabled: false, Server: "old1"},
		winhttp:   sysnet.ProxyEndpoint{Enabled: true, Server: "corp1"},
		notifyErr: errors.New("模拟系统通知失败"),
	}
	app := newProxyUITestApp(t, f)
	app.loadSysNetProxy()
	app.SysNet.ProxyScopeLabel = proxyScopeLabels[0]
	app.SysNet.Proxy.Enabled = true
	app.SysNet.Proxy.Server = "127.0.0.1:7890"
	app.saveProxy(app.SysNet.Proxy)
	rep := app.SysNet.ProxyReport
	if rep == nil || !rep.OK || len(rep.Scopes) != 1 || rep.Scopes[0].NotifyErr == "" {
		t.Fatalf("notify failure report = %+v", rep)
	}
	if f.wininet.Server != "127.0.0.1:7890" || f.notifyCalls == 0 {
		t.Errorf("write/notify state = %+v calls=%d", f.wininet, f.notifyCalls)
	}
	if !strings.Contains(app.statusText(), "系统通知失败") {
		t.Errorf("status missing notify failure: %q", app.statusText())
	}
	tt := ui.NewTester(app.SysNetView, 900, 900)
	if !tt.HasText("系统通知失败") {
		t.Errorf("UI missing notify failure: %v", tt.Texts())
	}
}

func TestProxyClearOriginalOnlyVerifiedScopes(t *testing.T) {
	orig := &sysnet.SavedOriginal{
		Account: proxyUITestAccount(), Scope: sysnet.ProxyScopeBoth,
		WinINet: sysnet.ProxyEndpoint{Enabled: false, Server: "old:1"},
		WinHTTP: sysnet.ProxyEndpoint{Enabled: true, Server: "corp:1"},
	}
	// Only WinINet verified: WinHTTP original stays recorded.
	rep := sysnet.ProxyApplyReport{OK: true, Scopes: []sysnet.ProxyScopeReport{
		{Scope: sysnet.ProxyScopeUser, Written: true, ReadbackOK: true, Matched: true},
	}}
	rem := clearProxyOriginalScopes(orig, rep)
	if rem == nil || sysnet.NormalizeProxyScope(rem.Scope) != sysnet.ProxyScopeWinHTTP ||
		rem.WinHTTP.Server != "corp:1" || orig.Scope != sysnet.ProxyScopeBoth {
		t.Errorf("partial clear = %+v (orig mutated? %+v)", rem, orig)
	}
	// Failed verification clears nothing.
	failed := sysnet.ProxyApplyReport{OK: false, Scopes: []sysnet.ProxyScopeReport{
		{Scope: sysnet.ProxyScopeUser, Written: true, ReadbackOK: true, Matched: true, RolledBack: true},
	}}
	if got := clearProxyOriginalScopes(orig, failed); got == nil || got.WinINet.Server != "old:1" || got.WinHTTP.Server != "corp:1" {
		t.Errorf("failed report cleared original: %+v", got)
	}
	// Both verified committed: original cleared.
	both := sysnet.ProxyApplyReport{OK: true, Scopes: []sysnet.ProxyScopeReport{
		{Scope: sysnet.ProxyScopeUser, Written: true, ReadbackOK: true, Matched: true},
		{Scope: sysnet.ProxyScopeWinHTTP, Written: true, ReadbackOK: true, Matched: true},
	}}
	if got := clearProxyOriginalScopes(orig, both); got != nil {
		t.Errorf("both verified did not clear original: %+v", got)
	}
	// NoChange on the remaining scope is already at original and verified.
	noChange := sysnet.ProxyApplyReport{OK: true, Scopes: []sysnet.ProxyScopeReport{
		{Scope: sysnet.ProxyScopeWinHTTP, NoChange: true},
	}}
	if got := clearProxyOriginalScopes(orig, noChange); got == nil || sysnet.NormalizeProxyScope(got.Scope) != sysnet.ProxyScopeUser {
		t.Errorf("nochange clear = %+v", got)
	}
}
