package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"netshift/internal/hostsys"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/store"
)

// useAdapter installs one adapter and selects it, with the live DNS mode and
// metric the test wants it to carry.
func useAdapter(app *App, name string, dhcp bool, dns []string, dnsMode netcfg.DNSConfig, metric netcfg.InterfaceMetric) {
	ad := netcfg.Adapter{Name: name, Up: true, DHCP: dhcp, IfType: 6, Category: netcfg.CategoryEthernet,
		IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}, DNS: dns, DNSMode: dnsMode, InterfaceMetric: metric}
	ad.VirtualOrVPN = ad.IsVirtualOrVPN()
	useAdapters(app, []netcfg.Adapter{ad})
}

// TestFormModesRoundTrip: the form's address choice and DNS choice reach the
// profile as its modes, and LoadFrom brings back the choices — a legacy
// record coming back as the choices it resolves to.
func TestFormModesRoundTrip(t *testing.T) {
	for _, addr := range []int{formAddressAuto, formAddressManual, formAddressKeep} {
		for _, dns := range []model.Mode{model.ModeAuto, model.ModeManual, model.ModeKeep} {
			f := Form{Mode: addr, DNSMode: dns, IP: "10.0.0.1", Mask: "255.0.0.0", DNS1: "1.1.1.1"}
			p := f.Profile("x", "", "以太网")
			if p.AddressMode != addressMode(addr) || p.DNSMode != dns || p.DHCP != (addr == formAddressAuto) {
				t.Errorf("addr %d dns %q: profile modes = %q %q dhcp %v", addr, dns, p.AddressMode, p.DNSMode, p.DHCP)
			}
			if addr == formAddressManual && len(p.IPv4) != 1 || addr != formAddressManual && len(p.IPv4) != 0 {
				t.Errorf("addr %d: IPv4 = %v, recorded only when manual", addr, p.IPv4)
			}
			var back Form
			back.LoadFrom(p)
			if back.Mode != addr || back.DNSMode != dns {
				t.Errorf("addr %d dns %q: LoadFrom = %d %q", addr, dns, back.Mode, back.DNSMode)
			}
		}
	}
	// A legacy record resolves in the form to the choices it always meant.
	var back Form
	back.LoadFrom(model.Profile{DHCP: true, DNS: []string{"1.1.1.1"}})
	if back.Mode != formAddressAuto || back.DNSMode != model.ModeAuto {
		t.Errorf("legacy dhcp record in the form = %d %q, want auto/auto (the residual DNS not switched on)", back.Mode, back.DNSMode)
	}
	back.LoadFrom(model.Profile{IPv4: []string{"10.0.0.1"}, Masks: []string{"255.0.0.0"}})
	if back.Mode != formAddressManual || back.DNSMode != model.ModeAuto {
		t.Errorf("legacy static record without servers = %d %q, want manual/auto", back.Mode, back.DNSMode)
	}
	// A form carrying no DNS choice shows the choice it resolves to.
	if got := (Form{Mode: formAddressManual, DNS1: "1.1.1.1"}).DNSChoice(); got != model.ModeManual {
		t.Errorf("DNSChoice() of a legacy static form with servers = %q", got)
	}
	if got := (Form{Mode: formAddressAuto, DNS1: "stale"}).DNSChoice(); got != model.ModeAuto {
		t.Errorf("DNSChoice() of a legacy dhcp form = %q", got)
	}
}

// TestRequestFollowsTheDNSChoiceApartFromTheAddress: DHCP with manual DNS
// carries the servers; a kept DNS leaves them out with a static address; a
// kept address leaves the address out with manual DNS (DNS-only change).
func TestRequestFollowsTheDNSChoiceApartFromTheAddress(t *testing.T) {
	app := newTestApp(t)
	useAdapter(app, "以太网", true, nil, netcfg.DNSConfig{}, netcfg.InterfaceMetric{})
	app.Form = Form{Mode: formAddressAuto, DNSMode: model.ModeManual, DNS1: "1.1.1.1", DNS2: "8.8.8.8"}
	req, err := app.request()
	if err != nil {
		t.Fatal(err)
	}
	if !req.DHCP || req.AddressMode != model.ModeAuto || req.DNSMode != model.ModeManual || len(req.IPv4) != 0 {
		t.Errorf("dhcp + manual dns request = %+v", req)
	}
	cmds, err := netcfg.Commands(req)
	if err != nil || len(cmds) != 3 || !strings.Contains(cmds[0], "source=dhcp") || !strings.Contains(cmds[1], "set dns") {
		t.Errorf("commands = %q, %v", cmds, err)
	}

	app.Form = Form{Mode: formAddressManual, DNSMode: model.ModeKeep, IP: "10.0.0.1", Mask: "255.0.0.0", DNS1: "1.1.1.1"}
	req, _ = app.request()
	if req.AddressMode != model.ModeManual || req.ResolveDNS() != model.ModeKeep || len(req.IPv4) != 1 || len(req.DNS) != 0 {
		t.Errorf("ip-only request = %+v", req)
	}
	app.Form = Form{Mode: formAddressKeep, DNSMode: model.ModeManual, IP: "10.0.0.1", DNS1: "1.1.1.1"}
	req, _ = app.request()
	if req.ResolveAddress() != model.ModeKeep || req.ResolveDNS() != model.ModeManual || len(req.IPv4) != 0 || len(req.DNS) != 1 {
		t.Errorf("dns-only request = %+v", req)
	}
	// The interface metric rides along as the page asks: keep gives none, a
	// manual value is the request's too.
	app.setAdvancedMetric(model.MetricSetting{})
	req, _ = app.request()
	if req.ResolveMetric() != model.ModeKeep {
		t.Errorf("kept metric rides into the request: %+v", req.InterfaceMetric)
	}
	app.setAdvancedMetric(model.MetricSetting{Mode: model.ModeManual, Value: 7})
	req, _ = app.request()
	if req.InterfaceMetric != (model.MetricSetting{Mode: model.ModeManual, Value: 7}) {
		t.Errorf("request metric = %+v, want manual 7", req.InterfaceMetric)
	}
}

// TestBuildFullProfileRecordsModesAndMetric: the record carries the DNS
// servers only when the DNS choice applies them, the address list only when
// the address does, and the metric setting when it is valid.
func TestBuildFullProfileRecordsModesAndMetric(t *testing.T) {
	app := newTestApp(t)
	useAdapter(app, "以太网", true, nil, netcfg.DNSConfig{}, netcfg.InterfaceMetric{})
	app.Form = Form{Mode: formAddressAuto, DNSMode: model.ModeManual, DNS1: "1.1.1.1", DNS2: "8.8.8.8"}
	app.Adv.DNS = []AddressRow{{Value: "1.1.1.1"}, {Value: "8.8.8.8"}}
	app.setAdvancedMetric(model.MetricSetting{Mode: model.ModeManual, Value: 7})
	p := app.buildFullProfile("x", "")
	if !p.DHCP || p.AddressMode != model.ModeAuto || p.DNSMode != model.ModeManual || len(p.DNS) != 2 || len(p.IPv4) != 0 {
		t.Errorf("dhcp + manual dns record = %+v", p)
	}
	if p.InterfaceMetric != (model.MetricSetting{Mode: model.ModeManual, Value: 7}) {
		t.Errorf("metric = %+v, want manual 7", p.InterfaceMetric)
	}
	if err := p.Validate(); err != nil {
		t.Errorf("Validate() = %v", err)
	}
	// The request carries the page's metric as it is: manual with its value,
	// automatic, and nothing for keep.
	req, err := app.request()
	if err != nil || req.InterfaceMetric != (model.MetricSetting{Mode: model.ModeManual, Value: 7}) {
		t.Errorf("request metric = %+v, %v", req.InterfaceMetric, err)
	}
	app.setAdvancedMetric(model.MetricSetting{Mode: model.ModeAuto})
	if p := app.buildFullProfile("x", ""); p.InterfaceMetric != (model.MetricSetting{Mode: model.ModeAuto}) {
		t.Errorf("automatic metric = %+v", p.InterfaceMetric)
	}
	if req, _ := app.request(); req.InterfaceMetric.Mode != model.ModeAuto {
		t.Errorf("request metric = %+v, want automatic", req.InterfaceMetric)
	}
	app.setAdvancedMetric(model.MetricSetting{})
	if req, _ := app.request(); req.ResolveMetric() != model.ModeKeep {
		t.Errorf("kept metric rides into the request: %+v", req.InterfaceMetric)
	}
	// A manual value that does not parse stops the request by name and is
	// not recorded.
	app.Adv.MetricMode, app.Adv.MetricCustom = model.ModeManual, "abc"
	if _, err := app.request(); err == nil || !strings.Contains(err.Error(), "接口跃点数应在 1..9999") {
		t.Errorf("request with an unparseable metric = %v", err)
	}
	if p := app.buildFullProfile("x", ""); p.InterfaceMetric != (model.MetricSetting{}) {
		t.Errorf("unparseable custom metric recorded: %+v", p.InterfaceMetric)
	}
	// A form without a DNS choice and with servers resolves to manual —
	// with a static address; with DHCP the old form meant automatic, so the
	// residual servers are not recorded.
	app.Form = Form{Mode: formAddressManual, IP: "10.0.0.1", Mask: "255.0.0.0", DNSMode: model.ModeKeep, DNS1: "1.1.1.1", DNS2: "8.8.8.8"}
	if p := app.buildFullProfile("x", ""); len(p.DNS) != 0 || p.DNSMode != model.ModeKeep {
		t.Errorf("kept dns record = %+v", p)
	}
	app.Form.DNSMode = model.ModeLegacy
	if p := app.buildFullProfile("x", ""); p.DNSMode != model.ModeLegacy || len(p.DNS) != 2 {
		t.Errorf("legacy static record with servers = %+v, want the servers kept", p)
	}
	app.Form.Mode = formAddressAuto
	if p := app.buildFullProfile("x", ""); len(p.DNS) != 0 {
		t.Errorf("legacy dhcp record = %+v, want the residual servers not recorded", p)
	}
}

// TestLoadFromAdapterDNSChoice: a live DNS mode read from Windows becomes the
// form's choice; unread, the form takes the choice the old form meant.
func TestLoadFromAdapterDNSChoice(t *testing.T) {
	var f Form
	f.LoadFromAdapter(netcfg.Adapter{Name: "以太网", DHCP: true, DNSMode: netcfg.DNSConfig{Mode: model.ModeManual, Servers: []string{"1.1.1.1"}}}, hostInfo())
	if f.Mode != formAddressAuto || f.DNSMode != model.ModeManual {
		t.Errorf("read dns mode: form = %d %q", f.Mode, f.DNSMode)
	}
	f.LoadFromAdapter(netcfg.Adapter{Name: "以太网", DHCP: true}, hostInfo())
	if f.DNSMode != model.ModeAuto {
		t.Errorf("unread dns mode with dhcp: form dns = %q, want auto", f.DNSMode)
	}
	f.LoadFromAdapter(netcfg.Adapter{Name: "以太网", DHCP: false, IPv4: []string{"10.0.0.1"}, DNS: []string{"1.1.1.1"}}, hostInfo())
	if f.Mode != formAddressManual || f.DNSMode != model.ModeManual {
		t.Errorf("unread dns mode with static address and servers: form = %d %q", f.Mode, f.DNSMode)
	}
}

// hostInfo is the host information LoadFromAdapter also fills in.
func hostInfo() hostsys.Info { return hostsys.Info{Name: "PC", Workgroup: "WORKGROUP"} }

// TestLegacyFormKeepsAdvancedDNSServers: a form carrying no DNS choice and a
// static address keeps applying the servers its advanced rows hold beyond the
// two form fields — the choice resolves from all the rows, as the old
// request and record did (the two form fields are the first two rows, which
// syncFormToAdvanced makes authoritative).
func TestLegacyFormKeepsAdvancedDNSServers(t *testing.T) {
	app := newTestApp(t)
	useAdapter(app, "以太网", false, nil, netcfg.DNSConfig{}, netcfg.InterfaceMetric{})
	app.Form = Form{Mode: formAddressManual, IP: "10.0.0.1", Mask: "255.0.0.0"} // DNSMode zero: no choice carried
	app.Adv.DNS = []AddressRow{{Value: "1.1.1.1"}, {Value: "8.8.8.8"}, {Value: "9.9.9.9"}}
	req, err := app.request()
	if err != nil {
		t.Fatal(err)
	}
	if req.ResolveDNS() != model.ModeManual || strings.Join(req.DNS, ",") != "9.9.9.9" {
		t.Errorf("legacy static request = dns %q servers %v, want manual with the row beyond the form's two", req.ResolveDNS(), req.DNS)
	}
	cmds, _ := netcfg.Commands(req)
	if len(cmds) != 2 || !strings.Contains(cmds[1], "set dns name=\"以太网\" static 9.9.9.9") {
		t.Errorf("commands = %q, want the address then the dns line", cmds)
	}
	// The record, from a fresh app so the rows are synced once, as applyNow
	// builds it: the mode stays legacy and the server is kept.
	app2 := newTestApp(t)
	useAdapter(app2, "以太网", false, nil, netcfg.DNSConfig{}, netcfg.InterfaceMetric{})
	app2.Form = Form{Mode: formAddressManual, IP: "10.0.0.1", Mask: "255.0.0.0"}
	app2.Adv.DNS = []AddressRow{{Value: "1.1.1.1"}, {Value: "8.8.8.8"}, {Value: "9.9.9.9"}}
	if p := app2.buildFullProfile("x", ""); p.DNSMode != model.ModeLegacy || strings.Join(p.DNS, ",") != "9.9.9.9" {
		t.Errorf("legacy static record = %+v, want the server kept with a legacy mode", p)
	}
	// With no server anywhere the old form meant automatic DNS.
	app.Adv.DNS = nil
	req, _ = app.request()
	if req.ResolveDNS() != model.ModeAuto || len(req.DNS) != 0 {
		t.Errorf("legacy static request without servers = %+v", req)
	}
	if cmds, _ := netcfg.Commands(req); len(cmds) != 2 || !strings.Contains(cmds[1], "set dns") || !strings.Contains(cmds[1], "source=dhcp") {
		t.Errorf("commands = %q, want the address then the dhcp dns line as before", cmds)
	}
}

// TestMainViewDNSChoice: the DNS radios on the main window pick the DNS mode
// apart from the address; the DNS fields are enabled only for a manual
// choice; a manual choice with no server is flagged before apply, since it
// would clear the adapter's DNS.
func TestMainViewDNSChoice(t *testing.T) {
	app := newTestApp(t)
	useAdapter(app, "以太网", true, nil, netcfg.DNSConfig{}, netcfg.InterfaceMetric{})
	app.Form = Form{Mode: formAddressAuto, DNSMode: model.ModeAuto, DNS1: "1.1.1.1"}
	tt := ui.NewTester(app.MainView, 1020, 620)
	for _, want := range []string{"IP 地址分配", "DNS 服务器", "自动获取", "手动设置", "保持不变"} {
		if !tt.HasText(want) {
			t.Errorf("main window lacks %q", want)
		}
	}
	// 地址与 DNS 两组分段控件共用同名文字，按各自标题行的高度定位并真实点击。
	clickSegment := func(title, label string) {
		t.Helper()
		tb, ok := tt.Find(title)
		if !ok {
			t.Fatalf("main window lacks group title %q", title)
		}
		lb, ok := tt.Find(label)
		if !ok {
			t.Fatalf("main window lacks segment %q", label)
		}
		tt.ClickAt(lb.X+lb.W/2, tb.Y+tb.H/2)
		tt.Frame()
	}
	clickSegment("DNS 服务器", "手动设置")
	if app.Form.DNSMode != model.ModeManual || app.Form.Mode != formAddressAuto {
		t.Errorf("after 使用以下 DNS: dns %q address %d", app.Form.DNSMode, app.Form.Mode)
	}
	// A DNS error shows with the address automatic, now that DNS can be set
	// on its own.
	app.Form.DNS1 = "not-an-address"
	if err := app.formError(); err == nil || !strings.Contains(err.Error(), "DNS") {
		t.Errorf("formError() with a bad server under dhcp = %v", err)
	}
	app.Form.DNS1, app.Form.DNS2 = "", ""
	app.Adv.DNS = nil
	if err := app.formError(); err == nil || !strings.Contains(err.Error(), "请填写 DNS 服务器") {
		t.Errorf("formError() with manual dns and no server = %v", err)
	}
	// A third advanced row is a server of its own: not "no server".
	app.Adv.DNS = []AddressRow{{Value: "1.1.1.1"}, {Value: ""}, {Value: "9.9.9.9"}}
	if err := app.formError(); err != nil {
		t.Errorf("formError() with a third-row server = %v", err)
	}
	tt.Frame()
	clickSegment("DNS 服务器", "保持不变")
	if app.Form.DNSMode != model.ModeKeep || app.formError() != nil {
		t.Errorf("after DNS 保持不变: dns %q, error %v", app.Form.DNSMode, app.formError())
	}
	tt.Frame()
	clickSegment("IP 地址分配", "保持不变")
	if app.Form.Mode != formAddressKeep {
		t.Errorf("after 地址保持不变: address %d", app.Form.Mode)
	}
}

// TestPresetEditorRecordsModesAndMetric: the preset editor picks the address
// and DNS modes apart from each other and the interface metric in its
// advanced section; the save records all three, the file keeps them, and the
// commands built from the saved profile do what the modes say.
func TestPresetEditorRecordsModesAndMetric(t *testing.T) {
	app := newTestApp(t)
	useAdapter(app, "WLAN", true, nil, netcfg.DNSConfig{}, netcfg.InterfaceMetric{})
	if err := app.saveProfileModel(model.Profile{Name: "多址", Adapter: "以太网", DHCP: true,
		IPv4: []string{"192.168.1.10", "10.0.0.5"}, Masks: []string{"255.255.255.0", "255.0.0.0"},
		DNS: []string{"1.1.1.1", "8.8.8.8"}}, "", true); err != nil {
		t.Fatal(err)
	}
	// The old record: DHCP with residual DNS, no modes — the editor shows
	// both automatic and the DNS rows kept.
	app.loadIntoEditor(*app.profileNamed("多址"))
	if app.Pre.Edit.Mode != formAddressAuto || app.Pre.Edit.DNSMode != model.ModeAuto || app.Pre.Draft.InterfaceMetric.Mode != model.ModeKeep {
		t.Fatalf("legacy record in the editor: %d %q %q", app.Pre.Edit.Mode, app.Pre.Edit.DNSMode, app.Pre.Draft.InterfaceMetric.Mode)
	}
	tt := ui.NewTester(app.PresetsView, 960, 1000)
	if !tt.HasText("接口跃点 不改") {
		t.Errorf("count line lacks the metric: %v", tt.Texts())
	}
	if err := tt.Click("编辑高级列表"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("自动"); err != nil {
		t.Fatal(err)
	}
	// The DNS radios sit above the lists; the address stays automatic.
	if err := tt.Click("DNS 设置：手动设置"); err != nil {
		t.Fatal(err)
	}
	if app.Pre.Edit.DNSMode != model.ModeManual || app.Pre.Edit.Mode != formAddressAuto || app.Pre.Draft.InterfaceMetric.Mode != model.ModeAuto {
		t.Fatalf("after the picks: dns %q address %d metric %q", app.Pre.Edit.DNSMode, app.Pre.Edit.Mode, app.Pre.Draft.InterfaceMetric.Mode)
	}
	if err := tt.Click("保存方案修改"); err != nil {
		t.Fatal(err)
	}
	saved := app.profileNamed("多址")
	if saved == nil || !saved.DHCP || saved.AddressMode != model.ModeAuto || saved.DNSMode != model.ModeManual ||
		saved.InterfaceMetric != (model.MetricSetting{Mode: model.ModeAuto}) || len(saved.DNS) != 2 || len(saved.IPv4) != 2 {
		t.Fatalf("saved = %+v", saved)
	}
	loaded, err := store.New(app.store.Dir).Load()
	if err != nil || len(loaded) != 1 || loaded[0].DNSMode != model.ModeManual || loaded[0].InterfaceMetric.Mode != model.ModeAuto || loaded[0].AddressMode != model.ModeAuto {
		t.Errorf("file = %+v, %v", loaded, err)
	}
	cmds, err := netcfg.Commands(netcfg.Request{Adapter: "以太网", DHCP: true, AddressMode: saved.AddressMode, DNSMode: saved.DNSMode, DNS: saved.DNS, InterfaceMetric: saved.InterfaceMetric})
	if err != nil || len(cmds) != 4 || !strings.Contains(cmds[0], "metric=automatic") || !strings.Contains(cmds[1], "source=dhcp") || !strings.Contains(cmds[2], "set dns") {
		t.Errorf("commands from the saved profile = %q, %v", cmds, err)
	}
	// A manual metric with a value, saved and reloaded.
	app.loadIntoEditor(*saved)
	if err := tt.Click("手动"); err != nil {
		t.Fatal(err)
	}
	app.Pre.MetricValue = "15"
	if err := tt.Click("保存方案修改"); err != nil {
		t.Fatal(err)
	}
	if saved = app.profileNamed("多址"); saved.InterfaceMetric != (model.MetricSetting{Mode: model.ModeManual, Value: 15}) {
		t.Errorf("manual metric = %+v", saved.InterfaceMetric)
	}
	if loaded, _ = store.New(app.store.Dir).Load(); loaded[0].InterfaceMetric.Value != 15 {
		t.Errorf("file metric = %+v", loaded[0].InterfaceMetric)
	}
	if !tt.HasText("接口跃点 15") {
		t.Errorf("count line lacks the manual value: %v", tt.Texts())
	}
	// A manual metric without a value is refused by name.
	app.Pre.MetricValue = ""
	if err := tt.Click("保存方案修改"); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(app.statusText(), "✗ 接口跃点数应在 1..9999 之间：0") {
		t.Errorf("status = %q", app.statusText())
	}
}

// TestPresetEditorModeChangeIsADraft: changing a mode in the editor makes it
// a draft the reload keeps, like any other edit.
func TestPresetEditorModeChangeIsADraft(t *testing.T) {
	app := newTestApp(t)
	useAdapter(app, "以太网", true, nil, netcfg.DNSConfig{}, netcfg.InterfaceMetric{})
	if err := app.saveProfileModel(model.Profile{Name: "A", Adapter: "以太网", DHCP: true}, "", true); err != nil {
		t.Fatal(err)
	}
	app.loadIntoEditor(*app.profileNamed("A"))
	if app.editorDirty() {
		t.Fatal("a freshly loaded profile is not a draft")
	}
	app.Pre.Edit.DNSMode = model.ModeKeep
	if !app.editorDirty() {
		t.Error("changing the DNS mode did not make the editor a draft")
	}
	if err := app.commitEditor(); err != nil {
		t.Fatal(err)
	}
	if app.Pre.Draft.AddressMode != model.ModeAuto || app.Pre.Draft.DNSMode != model.ModeKeep || !app.Pre.Draft.DHCP {
		t.Errorf("committed modes = %q %q dhcp %v, want auto/keep with the boolean in step", app.Pre.Draft.AddressMode, app.Pre.Draft.DNSMode, app.Pre.Draft.DHCP)
	}
}

// TestLoadInterfaceMetricHeadless: the 其他功能 page reads the live metric
// through the injectable reader, shows 未知 until then and the reading after,
// and reports a reading that could not be taken as such.
func TestLoadInterfaceMetricHeadless(t *testing.T) {
	// 使用无系统读取的夹具，避免真实网卡的初始读数影响未知状态。
	app := headlessApp(t)
	useAdapter(app, "以太网", true, nil, netcfg.DNSConfig{}, netcfg.InterfaceMetric{})
	app.adoptAdapter(app.currentAdapter())
	app.Adv.Tab = 3
	tt := ui.NewTester(app.AdvancedView, 760, 600)
	assertHoverHelp(t, tt, "接口跃点说明", "接口跃点数是网卡自身的优先级")
	for _, want := range []string{"当前实际值:", "未知", "读取当前跃点", "接口跃点说明"} {
		if !tt.HasText(want) {
			t.Errorf("metric page lacks %q: %v", want, tt.Texts())
		}
	}
	defer func(prev func(int) netcfg.InterfaceMetric) { readInterfaceMetric = prev }(readInterfaceMetric)
	readInterfaceMetric = func(index int) netcfg.InterfaceMetric {
		return netcfg.InterfaceMetric{Value: 45, Automatic: netcfg.Yes, Read: true}
	}
	app.loadInterfaceMetric()
	if app.Adv.MetricRead != (netcfg.InterfaceMetric{Value: 45, Automatic: netcfg.Yes, Read: true}) || !strings.HasPrefix(app.statusText(), "✓ [以太网] 当前接口跃点：自动 (45)") {
		t.Errorf("read = %+v status %q", app.Adv.MetricRead, app.statusText())
	}
	tt.Frame()
	if !tt.HasText("自动 (45)") {
		t.Errorf("the page does not show the reading: %v", tt.Texts())
	}
	readInterfaceMetric = func(int) netcfg.InterfaceMetric { return netcfg.InterfaceMetric{} }
	app.loadInterfaceMetric()
	if app.Adv.MetricRead.Read || !strings.HasPrefix(app.statusText(), "✗ 无法读取 [以太网] 的接口跃点") {
		t.Errorf("unread = %+v status %q", app.Adv.MetricRead, app.statusText())
	}
	// The metric the page asks for: keep, automatic or the custom value.
	if app.MetricSetting() != (model.MetricSetting{}) {
		t.Errorf("MetricSetting() with no choice = %+v, want keep", app.MetricSetting())
	}
	app.setAdvancedMetric(model.MetricSetting{Mode: model.ModeAuto})
	if app.MetricSetting() != (model.MetricSetting{Mode: model.ModeAuto}) || !app.Adv.MetricAuto {
		t.Errorf("MetricSetting() = %+v auto %v", app.MetricSetting(), app.Adv.MetricAuto)
	}
	app.setAdvancedMetric(model.MetricSetting{Mode: model.ModeManual, Value: 25})
	if app.MetricSetting() != (model.MetricSetting{Mode: model.ModeManual, Value: 25}) || app.Adv.MetricAuto || app.Adv.MetricCustom != "25" {
		t.Errorf("MetricSetting() = %+v auto %v custom %q", app.MetricSetting(), app.Adv.MetricAuto, app.Adv.MetricCustom)
	}
	app.setAdvancedMetric(model.MetricSetting{})
	if app.MetricSetting() != (model.MetricSetting{}) || app.Adv.MetricMode != model.ModeKeep {
		t.Errorf("MetricSetting() = %+v mode %q, want keep for a profile that carries none", app.MetricSetting(), app.Adv.MetricMode)
	}
	// The page shows the three choices with keep selected when nothing was chosen.
	app.Adv.MetricMode = model.ModeLegacy
	tt.Frame()
	for _, want := range []string{"保持", "自动", "手动"} {
		if !tt.HasText(want) {
			t.Errorf("metric page lacks the %q choice", want)
		}
	}
	if err := tt.Click("手动"); err != nil {
		t.Fatal(err)
	}
	if app.Adv.MetricMode != model.ModeManual || app.Adv.MetricAuto {
		t.Errorf("after 手动: mode %q auto %v", app.Adv.MetricMode, app.Adv.MetricAuto)
	}
	if err := tt.Click("保持"); err != nil {
		t.Fatal(err)
	}
	if app.Adv.MetricMode != model.ModeKeep || !app.Adv.MetricAuto {
		t.Errorf("after 保持: mode %q auto %v", app.Adv.MetricMode, app.Adv.MetricAuto)
	}
}
