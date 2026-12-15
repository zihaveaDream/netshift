package ui

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/recommend"
)

func localTestApp(t *testing.T) *App {
	t.Helper()
	app := newTestApp(t)
	useAdapters(app, []netcfg.Adapter{appliedEth()})
	mustSaveProfile(t, app, manageTestProfile("办公", "北京", "192.168.1.50", "255.255.255.0", "192.168.1.1"))
	return app
}

func TestLocalSupplementBindAndIgnoreKeepRawValuesInMemory(t *testing.T) {
	a := localTestApp(t)
	src := &a.Pre.RecSources
	src.EnableDNSSuffix, src.EnableWiFiName = true, true
	src.LocalReader = func(guid string, _, _ bool) netcfg.LocalInterfaceInfo {
		return netcfg.LocalInterfaceInfo{GUID: guid,
			DNSSuffix: netcfg.LocalReadResult{Status: netcfg.LocalReadOK, Value: "fixture.private"},
			WiFiName:  netcfg.LocalReadResult{Status: netcfg.LocalReadOK, Value: "PrivateFixtureWiFi"}}
	}
	if !a.requestLocalSupplementRead() {
		t.Fatal(a.statusText())
	}
	a.recommendationBind("办公")
	a.recommendationIgnore("办公")
	raw, err := os.ReadFile(a.store.SettingsPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"fixture.private", "PrivateFixtureWiFi"} {
		if strings.Contains(string(raw), s) || strings.Contains(a.trayFingerprint(), s) {
			t.Errorf("绑定或忽略后原始标识出现在设置或托盘指纹中：%s", s)
		}
	}
	state, err := a.store.LoadRecommendations()
	if err != nil || len(state.Bindings) != 1 || len(state.Ignored) != 1 {
		t.Fatalf("保存失败：%v", err)
	}
	env, err := a.recommendationIdentity()
	if err != nil {
		t.Fatal(err)
	}
	r := recommend.Compute(env, a.profiles, a.Pre.Prefs, state, time.Now())
	if len(r.Candidates) != 0 {
		t.Error("重载后忽略记录失效")
	}
	state.Ignored = nil
	env.GUID = "OTHER"
	env.DNSSuffix = ""
	r = recommend.Compute(env, a.profiles, a.Pre.Prefs, state, time.Now())
	if len(r.Candidates) != 1 || !strings.Contains(strings.Join(r.Candidates[0].Reasons, " "), "绑定 SSID") {
		t.Error("重载后无法按相同 Wi-Fi 匹配")
	}
}

func TestLocalSupplementDefaultsOffAndExplicitRead(t *testing.T) {
	app := localTestApp(t)
	var calls []string
	app.Pre.RecSources.LocalReader = func(guid string, wantDNS, wantWiFi bool) netcfg.LocalInterfaceInfo {
		calls = append(calls, guid+"/"+boolText(wantDNS)+"/"+boolText(wantWiFi))
		info := netcfg.LocalInterfaceInfo{GUID: guid}
		if wantDNS {
			info.DNSSuffix = netcfg.LocalReadResult{Value: "corp.local", Status: netcfg.LocalReadOK}
		}
		if wantWiFi {
			info.WiFiName = netcfg.LocalReadResult{Value: "OfficeWiFi", Status: netcfg.LocalReadOK}
		}
		return info
	}
	tt := ui.NewTester(app.PresetsView, 960, 950)
	if err := tt.Click("环境推荐"); err != nil {
		t.Fatal(err)
	}
	// Rendering the panel, computing recommendations and building the tray
	// must never start a local read while the options are off.
	app.computeRecommendations(time.Now())
	app.buildTrayMenu()
	app.RefreshTrayMenu()
	if len(calls) != 0 {
		t.Fatalf("default-off rendering/tray started reads: %v", calls)
	}
	if app.Pre.RecSources.EnableDNSSuffix || app.Pre.RecSources.EnableWiFiName {
		t.Fatal("optional local reads must default off")
	}
	if !tt.HasText("本机接口 DNS 后缀与 Wi-Fi 名称匹配未启用") {
		t.Errorf("disabled state not labelled: %v", tt.Texts())
	}
	env, err := app.recommendationIdentity()
	if err != nil || env.SSID != "" || env.DNSSuffix != "" {
		t.Errorf("disabled identity = %+v, %v", env, err)
	}
	if err := tt.Click("读取本机信息"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 0 || !strings.HasPrefix(app.statusText(), "✗ 请先勾选") {
		t.Errorf("read without opt-in: calls %v status %q", calls, app.statusText())
	}

	// Explicitly enabling DNS only: still no read until 读取本机信息.
	if err := tt.Click("匹配本机接口 DNS 后缀"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 0 {
		t.Fatalf("enabling the checkbox read immediately: %v", calls)
	}
	if !strings.Contains(app.statusText(), "已启用") || !strings.Contains(app.statusText(), "尚未读取") {
		t.Errorf("enable status = %q", app.statusText())
	}
	tt.Frame()
	if err := tt.Click("读取本机信息"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0] != "NIC-1/true/false" {
		t.Fatalf("dns-only read calls = %v", calls)
	}
	if !tt.HasText("本机接口 DNS 后缀：corp.local") {
		t.Errorf("dns read result not shown: %v", tt.Texts())
	}
	env, _ = app.recommendationIdentity()
	if env.DNSSuffix != "corp.local" || env.SSID != "" {
		t.Errorf("dns-only env = %+v", env)
	}
	if strings.Contains(app.statusText(), "corp.local") {
		t.Errorf("read value leaked into the status line: %q", app.statusText())
	}
	// Read values are not stored or logged without an explicit bind/user action.
	if _, err := os.Stat(app.store.SettingsPath()); !os.IsNotExist(err) {
		t.Errorf("reading created settings.json: %v", err)
	}
	if _, err := os.Stat(app.store.LogPath()); !os.IsNotExist(err) {
		t.Errorf("reading created the log: %v", err)
	}
	if fp := app.trayFingerprint(); strings.Contains(fp, "corp.local") || strings.Contains(fp, "OfficeWiFi") {
		t.Errorf("raw local values leaked into the tray fingerprint: %q", fp)
	}

	// Enabling Wi-Fi too clears the previous cache and reads both only after
	// the explicit action.
	if err := tt.Click("匹配当前 Wi-Fi 名称"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Fatalf("enabling Wi-Fi read immediately: %v", calls)
	}
	env, _ = app.recommendationIdentity()
	if env.DNSSuffix != "" || env.SSID != "" {
		t.Errorf("option change kept stale values: %+v", env)
	}
	tt.Frame()
	if err := tt.Click("读取本机信息"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[1] != "NIC-1/true/true" {
		t.Fatalf("both-options read calls = %v", calls)
	}
	tt.Frame()
	for _, want := range []string{"本机接口 DNS 后缀：corp.local", "当前 Wi-Fi 名称：OfficeWiFi"} {
		if !tt.HasText(want) {
			t.Errorf("local result missing %q: %v", want, tt.Texts())
		}
	}
	env, _ = app.recommendationIdentity()
	if env.DNSSuffix != "corp.local" || env.SSID != "OfficeWiFi" {
		t.Errorf("both-options env = %+v", env)
	}
	if _, err := os.Stat(app.store.SettingsPath()); !os.IsNotExist(err) {
		t.Errorf("reading both values created settings.json: %v", err)
	}

	// Disabling both clears the cache, labels it disabled and stops using it.
	if err := tt.Click("匹配本机接口 DNS 后缀"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("匹配当前 Wi-Fi 名称"); err != nil {
		t.Fatal(err)
	}
	env, _ = app.recommendationIdentity()
	if env.DNSSuffix != "" || env.SSID != "" {
		t.Errorf("disabling kept values: %+v", env)
	}
	tt.Frame()
	if !tt.HasText("本机接口 DNS 后缀与 Wi-Fi 名称匹配未启用") {
		t.Errorf("disabled state not restored: %v", tt.Texts())
	}
}

func TestLocalSupplementRefusalUnavailableLabels(t *testing.T) {
	app := localTestApp(t)
	mode := "denied"
	app.Pre.RecSources.LocalReader = func(guid string, wantDNS, wantWiFi bool) netcfg.LocalInterfaceInfo {
		if mode == "denied" {
			return netcfg.LocalInterfaceInfo{
				GUID:      guid,
				DNSSuffix: netcfg.LocalReadResult{Value: "leak-dns.local", Status: netcfg.LocalReadDenied, Detail: "系统拒绝访问（本程序不会主动请求位置权限）"},
				WiFiName:  netcfg.LocalReadResult{Value: "LeakWiFi", Status: netcfg.LocalReadUnavailable, Detail: "WLAN 服务未运行或已禁用"},
			}
		}
		return netcfg.LocalInterfaceInfo{
			GUID:      guid,
			DNSSuffix: netcfg.LocalReadResult{Status: netcfg.LocalReadUnsupported, Detail: "当前系统不支持读取本机接口 DNS 后缀"},
			WiFiName:  netcfg.LocalReadResult{Status: netcfg.LocalReadFailed, Detail: "读取当前 Wi-Fi 名称失败（错误码 5）"},
		}
	}
	tt := ui.NewTester(app.PresetsView, 960, 950)
	if err := tt.Click("环境推荐"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("匹配本机接口 DNS 后缀"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("匹配当前 Wi-Fi 名称"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("读取本机信息"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, want := range []string{"本机接口 DNS 后缀：已拒绝访问", "当前 Wi-Fi 名称：不可用"} {
		if !tt.HasText(want) {
			t.Errorf("refusal/unavailable label missing %q: %v", want, tt.Texts())
		}
	}
	if tt.HasText("leak-dns.local") || tt.HasText("LeakWiFi") {
		t.Errorf("non-OK values were displayed: %v", tt.Texts())
	}
	if !strings.Contains(app.statusText(), "部分项被拒绝或不可用") || strings.Contains(app.statusText(), "leak") {
		t.Errorf("status = %q", app.statusText())
	}
	env, _ := app.recommendationIdentity()
	if env.DNSSuffix != "" || env.SSID != "" {
		t.Errorf("refused/unavailable values entered matching: %+v", env)
	}
	view := app.localSupplementView()
	if view.Info.DNSSuffix.Value != "" || view.Info.WiFiName.Value != "" {
		t.Errorf("non-OK values kept in cache: %+v", view.Info)
	}

	mode = "unsupported"
	if err := tt.Click("读取本机信息"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, want := range []string{"本机接口 DNS 后缀：系统不支持", "当前 Wi-Fi 名称：读取失败"} {
		if !tt.HasText(want) {
			t.Errorf("unsupported/failed label missing %q: %v", want, tt.Texts())
		}
	}
}

func TestLocalSupplementStaleAdapterOptionsAndExpiry(t *testing.T) {
	app := newTestApp(t)
	first := appliedEth()
	first.GUID, first.Name, first.MAC = "GUID-1", "网卡一", "02AA00000001"
	second := appliedEth()
	second.GUID, second.Name, second.MAC = "GUID-2", "网卡二", "02AA00000002"
	second.IPv4 = []string{"192.168.1.30"}
	useAdapters(app, []netcfg.Adapter{first, second})
	app.selectAdapterByLabel(first.Label())
	if app.adapter != "网卡一" {
		t.Fatalf("setup adapter = %q", app.adapter)
	}

	app.Pre.RecSources.EnableDNSSuffix = true
	app.localSupplementOptionsChanged()
	var pending []func()
	app.Pre.RecSources.LocalPost = func(fn func()) { pending = append(pending, fn) }
	calls := 0
	app.Pre.RecSources.LocalReader = func(guid string, wantDNS, wantWiFi bool) netcfg.LocalInterfaceInfo {
		calls++
		return netcfg.LocalInterfaceInfo{GUID: guid, DNSSuffix: netcfg.LocalReadResult{
			Value: "dns-" + netcfg.NormalizeLocalGUID(guid) + ".local", Status: netcfg.LocalReadOK,
		}}
	}

	// A result arriving after switching to another adapter is dropped.
	if !app.requestLocalSupplementRead() || len(pending) != 1 {
		t.Fatalf("first request pending = %d", len(pending))
	}
	app.selectAdapterByLabel(second.Label())
	if app.adapter != "网卡二" {
		t.Fatalf("switch adapter = %q", app.adapter)
	}
	pending[0]()
	view := app.localSupplementView()
	if view.HasResult || view.StaleReason != "adapter_changed" {
		t.Errorf("stale adapter result was kept: %+v", view)
	}
	if env, _ := app.recommendationIdentity(); env.DNSSuffix != "" {
		t.Errorf("stale adapter value used: %+v", env)
	}

	// A superseded read on the same adapter is ignored; the newest one wins.
	app.requestLocalSupplementRead() // pending[1]
	app.requestLocalSupplementRead() // pending[2]
	if len(pending) != 3 {
		t.Fatalf("pending = %d", len(pending))
	}
	pending[1]()
	if view := app.localSupplementView(); view.HasResult || view.Reading == false {
		t.Errorf("superseded result was kept or stopped the pending state: %+v", view)
	}
	pending[2]()
	view = app.localSupplementView()
	if !view.HasResult || view.Info.DNSSuffix.Value != "dns-GUID-2.local" || view.StaleReason != "" {
		t.Errorf("latest result not applied: %+v", view)
	}
	if env, _ := app.recommendationIdentity(); env.DNSSuffix != "dns-GUID-2.local" {
		t.Errorf("latest value not matched: %+v", env)
	}

	// Changing an option invalidates an in-flight read and clears the cache.
	app.requestLocalSupplementRead() // pending[3]
	app.Pre.RecSources.EnableWiFiName = true
	app.localSupplementOptionsChanged()
	pending[3]()
	view = app.localSupplementView()
	if view.HasResult || view.Info.DNSSuffix.Value != "" {
		t.Errorf("option change kept a stale result: %+v", view)
	}
	if env, _ := app.recommendationIdentity(); env.DNSSuffix != "" || env.SSID != "" {
		t.Errorf("option change kept values for matching: %+v", env)
	}

	// Expiry: cached values stop matching and the panel labels them expired.
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	app.Pre.RecSources.LocalNow = func() time.Time { return now }
	app.Pre.RecSources.LocalPost = nil
	app.Pre.RecSources.EnableWiFiName = false
	app.localSupplementOptionsChanged()
	app.requestLocalSupplementRead()
	if env, _ := app.recommendationIdentity(); env.DNSSuffix != "dns-GUID-2.local" {
		t.Fatalf("fresh value = %+v", env)
	}
	now = now.Add(localSupplementTTL + time.Second)
	if env, _ := app.recommendationIdentity(); env.DNSSuffix != "" {
		t.Errorf("expired value still matched: %+v", env)
	}
	view = app.localSupplementView()
	if view.HasResult || view.StaleReason != "expired" {
		t.Errorf("expired view = %+v", view)
	}
	// A result delivered after the expiry window is also dropped.
	pending = nil
	app.Pre.RecSources.LocalPost = func(fn func()) { pending = append(pending, fn) }
	before := calls
	app.requestLocalSupplementRead()
	if len(pending) != 1 || calls != before+1 {
		t.Fatalf("in-flight read setup calls=%d pending=%d", calls, len(pending))
	}
	now = now.Add(localSupplementTTL + time.Second)
	pending[0]()
	view = app.localSupplementView()
	if view.HasResult || view.StaleReason != "expired" {
		t.Errorf("late expired result = %+v", view)
	}
	// The panel shows the expired label (render only, no new read).
	app.Pre.RecOpen = true
	tt := ui.NewTester(app.PresetsView, 960, 950)
	if !tt.HasText("本机接口信息已过期") {
		t.Errorf("expired label missing: %v", tt.Texts())
	}
	if calls != before+1 {
		t.Errorf("rendering started a read: %d -> %d", before+1, calls)
	}
}

func TestOptionalLocalReadFeedsRecommendationAndMainEntry(t *testing.T) {
	app := localTestApp(t)
	mustSaveProfile(t, app, manageTestProfile("绑定WiFi", "客户现场", "10.55.0.10", "255.255.255.0", ""))
	app.Pre.RecSources.LocalReader = func(guid string, wantDNS, wantWiFi bool) netcfg.LocalInterfaceInfo {
		return netcfg.LocalInterfaceInfo{GUID: guid, WiFiName: netcfg.LocalReadResult{Value: "OfficeWiFi", Status: netcfg.LocalReadOK}}
	}
	// Without the local read the SSID binding does not match.
	app.Pre.RecSources.EnableWiFiName = true
	app.localSupplementOptionsChanged()
	env, _ := app.recommendationIdentity()
	key := recommend.EnvironmentKey(recommend.EnvironmentIdentity{
		GUID: env.GUID, IPv4: env.IPv4, Masks: env.Masks, Gateways: env.Gateways,
		SSID: "OfficeWiFi",
	})
	if err := app.store.SaveRecommendations(model.RecommendationState{Bindings: []model.RecommendationBinding{{
		ProfileName: "绑定WiFi", EnvironmentKey: key, SSID: "OfficeWiFi",
	}}}); err != nil {
		t.Fatal(err)
	}
	app.Pre.RecLoaded = false
	app.ensureRecommendations()
	app.Pre.RecSources.LocalPost = func(fn func()) { fn() }
	hasBindingCandidate := func() (bool, string) {
		res, err := app.computeRecommendations(time.Now())
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range res.Candidates {
			if c.ProfileName == "绑定WiFi" {
				return true, strings.Join(c.Reasons, "；")
			}
		}
		return false, ""
	}
	if ok, reasons := hasBindingCandidate(); ok {
		t.Errorf("SSID binding matched without the local read: %s", reasons)
	}
	if !app.requestLocalSupplementRead() {
		t.Fatal("read request failed")
	}
	ok, reasons := hasBindingCandidate()
	if !ok || !strings.Contains(reasons, "绑定 SSID OfficeWiFi") {
		t.Errorf("SSID binding did not match after local read: ok=%v reasons=%q", ok, reasons)
	}
	// Main window entry reuses a.computeRecommendations and sees the same
	// recommendation without starting any read of its own.
	beforeCalls := 0
	app.Pre.RecSources.LocalReader = func(guid string, wantDNS, wantWiFi bool) netcfg.LocalInterfaceInfo {
		beforeCalls++
		return netcfg.LocalInterfaceInfo{}
	}
	tt := ui.NewTester(app.MainView, 1020, 620)
	texts := tt.Texts()
	hasExact := func(want string) bool {
		for _, s := range texts {
			if s == want {
				return true
			}
		}
		return false
	}
	if _, ok := tt.Find("查看推荐"); !ok || !hasExact("推荐") || !hasExact("绑定WiFi") {
		t.Errorf("main window recommendation missing: %v", texts)
	}
	if beforeCalls != 0 {
		t.Errorf("main window rendering started a local read: %d", beforeCalls)
	}
	// Disabling Wi-Fi clears the cached value and the binding stops matching.
	app.Pre.RecSources.EnableWiFiName = false
	app.localSupplementOptionsChanged()
	if ok, _ := hasBindingCandidate(); ok {
		t.Error("SSID binding still matched after disabling the local read")
	}
}

func boolText(v bool) string {
	if v {
		return "true"
	}
	return "false"
}
