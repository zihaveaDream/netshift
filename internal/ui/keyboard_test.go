package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"netshift/internal/hostsys"
	"netshift/internal/model"
	"netshift/internal/netcfg"
)

func keyboardTestProfiles() []model.Profile {
	return []model.Profile{
		{Name: "办公室", Adapter: "以太网", IPv4: []string{"10.1.1.10"}, Masks: []string{"255.255.255.0"},
			Gateways: []model.Gateway{{Addr: "10.1.1.1"}}, DNS: []string{"223.5.5.5"}, Usage: 9,
			AddressMode: model.ModeManual, DNSMode: model.ModeManual},
		{Name: "现场", Adapter: "以太网", IPv4: []string{"10.2.2.20"}, Masks: []string{"255.255.255.0"},
			Gateways: []model.Gateway{{Addr: "10.2.2.1"}}, DNS: []string{"114.114.114.114"}, Usage: 1,
			AddressMode: model.ModeManual, DNSMode: model.ModeManual},
	}
}

// TestMainShortcutsDispatch checks G1's window shortcuts: F5 refresh, Ctrl+S
// save, Ctrl+O presets, Ctrl+F search + Esc clear, Ctrl+H/D/L history/DHCP/
// log, and Ctrl+1..9 picking a common profile into the draft.
func TestMainShortcutsDispatch(t *testing.T) {
	app := newLayoutApp(t)
	app.profiles = keyboardTestProfiles()
	// Isolated refresh sources for F5 (no real system reads).
	lists := 0
	app.src.adapters = func() ([]netcfg.Adapter, error) { lists++; return []netcfg.Adapter{appliedEth()}, nil }
	app.src.host = func() (hostsys.Info, error) { return hostsys.Info{Name: "PC"}, nil }
	calls := map[string]int{}
	app.keys.hooks = &keyboardHooks{
		presets:         func() { calls["presets"]++ },
		snapshotHistory: func() { calls["history"]++ },
		dhcpHistory:     func() { calls["dhcp"]++ },
		log:             func() { calls["log"]++ },
		save:            func() { calls["save"]++ },
	}
	tt := ui.NewTester(app.MainView, 1020, 900)

	tt.Key(0, ui.KeyF5)
	if lists != 1 || !strings.HasPrefix(app.statusText(), "✓ 已刷新") {
		t.Errorf("F5 refresh: lists=%d status=%q", lists, app.statusText())
	}
	tt.Key(ui.Cmd, ui.KeyS)
	tt.Key(ui.Cmd, ui.KeyO)
	tt.Key(ui.Cmd, ui.KeyH)
	tt.Key(ui.Cmd, ui.KeyD)
	tt.Key(ui.Cmd, ui.KeyL)
	for _, name := range []string{"save", "presets", "history", "dhcp", "log"} {
		if calls[name] != 1 {
			t.Errorf("%s hook called %d times, want 1 (calls=%v)", name, calls[name], calls)
		}
	}

	// Ctrl+F focuses the common preset search; typing filters it; Esc clears.
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	tt.Type("现场")
	tt.Frame()
	if app.work.PresetQuery != "现场" {
		t.Errorf("Ctrl+F did not focus the preset search: %q", app.work.PresetQuery)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if app.work.PresetQuery != "" {
		t.Errorf("Esc did not clear the search: %q", app.work.PresetQuery)
	}

	// Ctrl+1 / Ctrl+2 pick the common profiles into the draft only.
	tt.Key(ui.Cmd, ui.Key2)
	tt.Frame()
	if app.Form.IP != "10.2.2.20" || app.Form.Gateway != "10.2.2.1" {
		t.Errorf("Ctrl+2 did not load 现场: %+v", app.Form)
	}
	if !strings.Contains(app.statusText(), "固定方案 2") {
		t.Errorf("Ctrl+2 status = %q", app.statusText())
	}
	tt.Key(ui.Cmd, ui.Key1)
	tt.Frame()
	if app.Form.IP != "10.1.1.10" {
		t.Errorf("Ctrl+1 did not load 办公室: %+v", app.Form)
	}
}

// TestMainShortcutsRespectLoadingAndModals: shortcuts never bypass a disabled
// control while loading, and wait behind an open modal dialog.
func TestMainShortcutsRespectLoadingAndModals(t *testing.T) {
	app := newLayoutApp(t)
	calls := 0
	app.keys.hooks = &keyboardHooks{presets: func() { calls++ }}
	tt := ui.NewTester(app.MainView, 1020, 900)

	app.Loading = true
	tt.Key(ui.Cmd, ui.KeyO)
	if calls != 0 || !strings.Contains(app.statusText(), "数据尚未加载完成") {
		t.Errorf("loading guard: calls=%d status=%q", calls, app.statusText())
	}
	app.Loading = false
	tt.Key(ui.Cmd, ui.KeyO)
	if calls != 1 {
		t.Fatalf("Ctrl+O after load: calls=%d", calls)
	}

	// Open the paste modal: window shortcuts behind it wait.
	app.openSmartPasteWith("IP地址：192.168.1.10/24")
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyO)
	if calls != 1 {
		t.Errorf("Ctrl+O fired while the modal was open: calls=%d", calls)
	}
	before := app.Form
	tt.Key(ui.Cmd, ui.KeyEnter)
	if app.Form != before {
		t.Errorf("Ctrl+Enter fired while the modal was open: %+v", app.Form)
	}
}

// TestMainShortcutsCtrlEnterAppliesThroughPlan: Ctrl+Enter runs the same
// unified apply path as the 应用配置 button, writing only through the
// injected test seam (the read-back verified the new address).
func TestMainShortcutsCtrlEnterAppliesThroughPlan(t *testing.T) {
	app := headlessApp(t)
	app.adoptAdapter(app.currentAdapter())
	f := &fakeSystem{}
	after := appliedEth()
	after.IPv4 = []string{"192.168.1.20"}
	f.installWrite(t, app, appliedEth(), after)
	app.Conflict.Enabled = false

	tt := ui.NewTester(app.MainView, 1020, 900)
	app.Form.IP = "192.168.1.20"
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyEnter)
	waitIdle(t, app)
	if len(f.writes) != 1 || f.writes[0].IPv4[0] != "192.168.1.20" {
		t.Errorf("Ctrl+Enter apply: writes=%+v status=%q", f.writes, app.statusText())
	}
	if !strings.Contains(app.statusText(), "已应用配置") && !strings.Contains(app.statusText(), "已验证") {
		t.Errorf("Ctrl+Enter status = %q", app.statusText())
	}
}

// TestMainShortcutsUndoFormEdit: Ctrl+Z restores the previous form snapshot
// for a field edit, while a focused text input keeps its own editing keys.
func TestMainShortcutsUndoFormEdit(t *testing.T) {
	app := newLayoutApp(t)
	tt := ui.NewTester(app.MainView, 1020, 900)
	if app.Form.Mode != formAddressManual {
		t.Fatalf("test adapter mode = %d", app.Form.Mode)
	}
	ipTitle := bounds(t, tt, "IP 地址分配")
	auto := bounds(t, tt, "自动获取")
	tt.ClickAt(auto.X+auto.W/2, ipTitle.Y+ipTitle.H/2)
	tt.Frame()
	if app.Form.Mode != formAddressAuto {
		t.Fatalf("radio click did not change mode: %d", app.Form.Mode)
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if app.Form.Mode != formAddressManual {
		t.Errorf("Ctrl+Z did not restore the previous form: %+v", app.Form)
	}

	// Focused DNS text input: Ctrl+Z belongs to the text input, not the
	// window-level form undo (the DNS mode radio change must stay).
	// DNS 组的同名分段按钮与地址组右对齐，用 DNS 组标题行定位“手动设置”。
	dnsTitle := bounds(t, tt, "DNS 服务器")
	manual := bounds(t, tt, "手动设置")
	tt.ClickAt(manual.X+manual.W/2, dnsTitle.Y+dnsTitle.H/2)
	tt.Frame()
	if app.Form.DNSMode != model.ModeManual {
		t.Fatalf("DNS radio did not change: %q", app.Form.DNSMode)
	}
	label := bounds(t, tt, "首选 DNS：")
	tt.ClickAt(label.X+label.W+rowGap+24, label.Y+label.H/2)
	tt.Key(0, ui.KeyEnd)
	tt.Type("9")
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if app.Form.DNSMode != model.ModeManual {
		t.Errorf("Ctrl+Z in a focused text input stole the window undo: %+v", app.Form)
	}
}
