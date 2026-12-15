package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/store"
)

// fullProfile is a configuration with more than the basic form shows: three
// addresses, two gateways with different metrics, four DNS servers.
func fullProfile(name string) model.Profile {
	return model.Profile{
		Name:     name,
		Location: "机房",
		Adapter:  "以太网",
		IPv4:     []string{"192.168.1.10", "10.20.30.40", "172.16.0.5"},
		Masks:    []string{"255.255.255.0", "255.255.0.0", "255.255.0.0"},
		Gateways: []model.Gateway{{Addr: "192.168.1.1", Metric: 10}, {Addr: "192.168.1.254", Metric: 20}},
		DNS:      []string{"223.5.5.5", "114.114.114.114", "8.8.8.8", "1.1.1.1"},
		Usage:    3,
	}
}

// assertFullProfile checks p still holds every address, gateway, metric and
// DNS server of fullProfile, with its first address replaced by firstIP.
func assertFullProfile(t *testing.T, p model.Profile, firstIP string) {
	t.Helper()
	wantIPs := []string{firstIP, "10.20.30.40", "172.16.0.5"}
	if strings.Join(p.IPv4, ",") != strings.Join(wantIPs, ",") {
		t.Errorf("IPv4 = %v, want %v", p.IPv4, wantIPs)
	}
	if strings.Join(p.Masks, ",") != "255.255.255.0,255.255.0.0,255.255.0.0" {
		t.Errorf("Masks = %v", p.Masks)
	}
	if len(p.Gateways) != 2 || p.Gateways[0] != (model.Gateway{Addr: "192.168.1.1", Metric: 10}) ||
		p.Gateways[1] != (model.Gateway{Addr: "192.168.1.254", Metric: 20}) {
		t.Errorf("Gateways = %+v, want two with metrics 10 and 20", p.Gateways)
	}
	if strings.Join(p.DNS, ",") != "223.5.5.5,114.114.114.114,8.8.8.8,1.1.1.1" {
		t.Errorf("DNS = %v", p.DNS)
	}
	if p.Adapter != "以太网" || p.Location != "机房" {
		t.Errorf("identity lost: adapter %q location %q", p.Adapter, p.Location)
	}
}

// profileNames lists the profiles by name, comma-separated, for messages.
func profileNames(ps []model.Profile) string {
	names := make([]string, 0, len(ps))
	for _, p := range ps {
		names = append(names, p.Name)
	}
	return strings.Join(names, ",")
}

// blockProfileWrite makes every later store.Save fail by putting a directory
// where it writes its temporary file. A file inside it keeps the directory
// there: Save removes its temporary path after a failure, which would
// otherwise clear the block for the next write. ip.dat itself stays readable.
func blockProfileWrite(t *testing.T, app *App) {
	t.Helper()
	block := filepath.Join(app.store.Dir, store.ProfileFile+".tmp")
	if err := os.Mkdir(block, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(block, "keep"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// loadDisk reads the profiles back from ip.dat.
func loadDisk(t *testing.T, app *App) []model.Profile {
	t.Helper()
	loaded, err := app.store.Load()
	if err != nil {
		t.Fatalf("ip.dat does not load: %v", err)
	}
	return loaded
}

// useSyntheticAdapter installs one adapter and selects it, so a profile's
// target adapter is a known name and never the machine's real one.
func useSyntheticAdapter(app *App, name string) {
	ad := netcfg.Adapter{Name: name, Up: true, IfType: 6, Category: netcfg.CategoryEthernet,
		IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}}
	ad.VirtualOrVPN = ad.IsVirtualOrVPN()
	useAdapters(app, []netcfg.Adapter{ad})
}

// TestPresetEditorKeepsEveryEntryOnSave is the A1 bug: editing a profile in
// the presets window went through the simplified form, so saving dropped the
// second and third address, the second gateway, every metric and the third
// and fourth DNS server, in memory and on disk, and retargeted the profile
// at the adapter the main window had selected.
func TestPresetEditorKeepsEveryEntryOnSave(t *testing.T) {
	app := newTestApp(t)
	useSyntheticAdapter(app, "WLAN") // what the main window has selected
	app.profiles = []model.Profile{fullProfile("多址")}
	app.loadIntoEditor(fullProfile("多址"))
	app.Pre.Edit.IP = "192.168.1.11"
	app.saveEditor(false)
	if len(app.profiles) != 1 {
		t.Fatalf("saved %d profiles, want 1", len(app.profiles))
	}
	assertFullProfile(t, app.profiles[0], "192.168.1.11")
	if app.profiles[0].Usage != 3 {
		t.Errorf("usage = %d, want kept 3", app.profiles[0].Usage)
	}
	reloaded := loadDisk(t, app)
	if len(reloaded) != 1 {
		t.Fatalf("reloaded = %+v", reloaded)
	}
	assertFullProfile(t, reloaded[0], "192.168.1.11")
	// The editor now holds the saved profile as saved.
	if app.Pre.EditingOld != "多址" || len(app.Pre.IPs) != 3 || app.Pre.GWs[1].Metric != "20" || len(app.Pre.DNS) != 4 {
		t.Errorf("editor after save: old %q, rows %+v %+v %+v", app.Pre.EditingOld, app.Pre.IPs, app.Pre.GWs, app.Pre.DNS)
	}
}

// TestPresetEditDoesNotTouchMainWindow: the editor keeps its own copy; a
// change on either side stays there until 载入到主界面 or 保存当前配置.
func TestPresetEditDoesNotTouchMainWindow(t *testing.T) {
	app := newTestApp(t)
	app.profiles = []model.Profile{fullProfile("多址")}
	app.Form = Form{Mode: 1, IP: "10.9.9.9", Mask: "255.0.0.0", DNS1: "9.9.9.9"}
	app.Adv.IPs = []AddressRow{{Value: "10.9.9.9", Mask: "255.0.0.0"}}

	app.loadIntoEditor(fullProfile("多址"))
	app.Pre.Edit.IP = "192.168.1.11"
	app.Pre.IPs = append(app.Pre.IPs, AddressRow{Value: "10.0.0.1", Mask: "255.255.255.0"})
	app.saveEditor(false)
	if app.Form.IP != "10.9.9.9" || app.Form.DNS1 != "9.9.9.9" || len(app.Adv.IPs) != 1 {
		t.Errorf("the preset editor wrote into the main window: form %+v adv %+v", app.Form, app.Adv.IPs)
	}

	app.Form.IP = "10.9.8.8"
	if app.Pre.Edit.IP != "192.168.1.11" || len(app.Pre.IPs) != 4 {
		t.Errorf("the main window wrote into the preset editor: form %+v rows %+v", app.Pre.Edit, app.Pre.IPs)
	}
}

// TestSaveCurrentKeepsAdvancedLists is the other half of the bug: 保存当前
// 配置 loaded only the main form, so the extra addresses, gateways and DNS
// servers of the advanced tables were lost the moment the presets editor
// saved the profile.
func TestSaveCurrentKeepsAdvancedLists(t *testing.T) {
	app := newTestApp(t)
	useSyntheticAdapter(app, "以太网")
	app.Form = Form{Mode: 1, IP: "192.168.1.10", Mask: "255.255.255.0", Gateway: "192.168.1.1", DNS1: "223.5.5.5", DNS2: "114.114.114.114"}
	app.Adv.IPs = []AddressRow{{Value: "192.168.1.10", Mask: "255.255.255.0"}, {Value: "10.20.30.40", Mask: "255.255.0.0"}, {Value: "172.16.0.5", Mask: "255.255.0.0"}}
	app.Adv.GWs = []AddressRow{{Value: "192.168.1.1", Metric: "10"}, {Value: "192.168.1.254", Metric: "20"}}
	app.Adv.DNS = []AddressRow{{Value: "223.5.5.5"}, {Value: "114.114.114.114"}, {Value: "8.8.8.8"}, {Value: "1.1.1.1"}}
	app.Pre.Location = "机房" // saveCurrent keeps the location the editor had

	// saveCurrent is loadCurrentIntoEditor plus opening the window, which
	// needs a running app; the loading is what loses data.
	app.loadCurrentIntoEditor()
	if app.Pre.EditingOld != "" || len(app.Pre.IPs) != 3 || len(app.Pre.GWs) != 2 || len(app.Pre.DNS) != 4 {
		t.Fatalf("保存当前配置 loaded only part of the configuration: rows %+v %+v %+v", app.Pre.IPs, app.Pre.GWs, app.Pre.DNS)
	}
	app.Pre.Name = "当前"
	// Editing the first address in the presets editor keeps the rest.
	app.Pre.Edit.IP = "192.168.1.11"
	app.saveEditor(true)
	if len(app.profiles) != 1 {
		t.Fatalf("saved %d profiles, want 1", len(app.profiles))
	}
	assertFullProfile(t, app.profiles[0], "192.168.1.11")
	if app.profiles[0].Name != "当前" {
		t.Errorf("name = %q", app.profiles[0].Name)
	}
	assertFullProfile(t, loadDisk(t, app)[0], "192.168.1.11")
}

// TestPresetLoadIntoMainLoadsWholeProfile: 载入到主界面 hands the main window
// every address, gateway with its metric and DNS server, not only the first
// ones the form has fields for.
func TestPresetLoadIntoMainLoadsWholeProfile(t *testing.T) {
	app := newTestApp(t)
	useSyntheticAdapter(app, "WLAN")
	app.profiles = []model.Profile{fullProfile("多址")}
	app.loadIntoEditor(fullProfile("多址"))
	app.Pre.Edit.IP = "192.168.1.11"
	tt := ui.NewTester(app.PresetsView, 960, 640)
	if err := tt.Click("载入到主界面"); err != nil {
		t.Fatal(err)
	}
	if app.Form.Mode != 1 || app.Form.IP != "192.168.1.11" || app.Form.Mask != "255.255.255.0" ||
		app.Form.Gateway != "192.168.1.1" || app.Form.DNS1 != "223.5.5.5" || app.Form.DNS2 != "114.114.114.114" {
		t.Errorf("form = %+v", app.Form)
	}
	if len(app.Adv.IPs) != 3 || app.Adv.IPs[1].Value != "10.20.30.40" || app.Adv.IPs[2].Mask != "255.255.0.0" {
		t.Errorf("advanced addresses = %+v", app.Adv.IPs)
	}
	if len(app.Adv.GWs) != 2 || app.Adv.GWs[0] != (AddressRow{Value: "192.168.1.1", Metric: "10"}) || app.Adv.GWs[1] != (AddressRow{Value: "192.168.1.254", Metric: "20"}) {
		t.Errorf("advanced gateways = %+v", app.Adv.GWs)
	}
	if len(app.Adv.DNS) != 4 || app.Adv.DNS[3].Value != "1.1.1.1" {
		t.Errorf("advanced DNS = %+v", app.Adv.DNS)
	}
	if !strings.HasPrefix(app.statusText(), "✓ 已载入到主界面") {
		t.Errorf("status = %q", app.statusText())
	}
	// Loading copies: the editor goes on holding its own rows.
	app.Form.IP = "10.9.9.9"
	if app.Pre.Edit.IP != "192.168.1.11" || app.Pre.IPs[0].Value != "192.168.1.11" {
		t.Errorf("the main form and the editor share state: %+v %+v", app.Form, app.Pre.IPs)
	}
}

// TestLoadAdvancedFromProfile checks the conversion the main window's
// advanced tables go through: a gateway's metric becomes text, automatic
// (0) stays blank, and an address without a mask gets a blank one.
func TestLoadAdvancedFromProfile(t *testing.T) {
	app := newTestApp(t)
	app.loadAdvancedFromProfile(model.Profile{
		IPv4:     []string{"192.168.1.10", "10.0.0.1"},
		Masks:    []string{"255.255.255.0"},
		Gateways: []model.Gateway{{Addr: "192.168.1.1"}, {Addr: "192.168.1.254", Metric: 7}},
		DNS:      []string{"223.5.5.5"},
	})
	want := Advanced{IPs: []AddressRow{{Value: "192.168.1.10", Mask: "255.255.255.0"}, {Value: "10.0.0.1"}},
		GWs: []AddressRow{{Value: "192.168.1.1"}, {Value: "192.168.1.254", Metric: "7"}},
		DNS: []AddressRow{{Value: "223.5.5.5"}}}
	if strings.Join(rowTexts(app.Adv.IPs), ";") != strings.Join(rowTexts(want.IPs), ";") ||
		strings.Join(rowTexts(app.Adv.GWs), ";") != strings.Join(rowTexts(want.GWs), ";") ||
		strings.Join(rowTexts(app.Adv.DNS), ";") != strings.Join(rowTexts(want.DNS), ";") {
		t.Errorf("advanced = %+v %+v %+v, want %+v %+v %+v", app.Adv.IPs, app.Adv.GWs, app.Adv.DNS, want.IPs, want.GWs, want.DNS)
	}
}

// rowTexts renders rows for comparison.
func rowTexts(rows []AddressRow) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Value+"/"+r.Mask+"/"+r.Metric)
	}
	return out
}

// TestPresetNameConflictChoices: 另存为新方案 under a name a saved profile
// has asks — cancel keeps both as they were, 自动编号 saves under the next
// free name, 覆盖 replaces the one in the way.
func TestPresetNameConflictChoices(t *testing.T) {
	app := newTestApp(t)
	useSyntheticAdapter(app, "以太网")
	if err := app.saveProfileModel(model.Profile{Name: "办公室", Adapter: "以太网", DHCP: true}, "", true); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(app.PresetsView, 960, 640)

	newEditor := func() {
		app.Pre.EditingOld = ""
		app.Pre.Name = "办公室"
		app.Pre.Edit = Form{Mode: 1, IP: "192.168.1.10", Mask: "255.255.255.0"}
		app.Pre.Draft = model.Profile{}
		app.Pre.IPs, app.Pre.GWs, app.Pre.DNS = nil, nil, nil
	}

	// 取消: nothing changes, the typed name stays in the editor.
	newEditor()
	if err := tt.Click("另存为新方案"); err != nil {
		t.Fatal(err)
	}
	if !app.Pre.ConflictOpen {
		t.Fatal("a colliding 另存为新方案 did not ask")
	}
	tt.Frame()
	for _, want := range []string{"方案名冲突", "已有名为「办公室」的方案", "自动编号：另存为「办公室 (2)」", "覆盖：用当前内容替换已有的「办公室」"} {
		if !tt.HasText(want) {
			t.Errorf("the conflict dialog does not say %q: %v", want, tt.Texts())
		}
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if app.Pre.ConflictOpen || app.Pre.Pending != nil || len(app.profiles) != 1 || app.profiles[0].DHCP != true {
		t.Errorf("取消 changed something: open %v pending %v profiles %+v", app.Pre.ConflictOpen, app.Pre.Pending, app.profiles)
	}
	if app.Pre.Name != "办公室" {
		t.Errorf("取消 lost the typed name: %q", app.Pre.Name)
	}

	// 自动编号: saved as 办公室 (2), 办公室 untouched.
	if err := tt.Click("另存为新方案"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("自动编号"); err != nil {
		t.Fatal(err)
	}
	if got := profileNames(app.profiles); got != "办公室,办公室 (2)" {
		t.Fatalf("after 自动编号: %s", got)
	}
	if app.profiles[0].DHCP != true || app.profiles[1].PrimaryIP() != "192.168.1.10" || app.Pre.EditingOld != "办公室 (2)" || app.Pre.Name != "办公室 (2)" {
		t.Errorf("自动编号: profiles %+v, editor old %q name %q", app.profiles, app.Pre.EditingOld, app.Pre.Name)
	}
	if got := profileNames(loadDisk(t, app)); got != "办公室,办公室 (2)" {
		t.Errorf("file after 自动编号: %s", got)
	}
	if !strings.HasPrefix(app.statusText(), "✓ 已另存为方案 办公室 (2)") {
		t.Errorf("status = %q", app.statusText())
	}

	// 覆盖: 办公室 is replaced; 办公室 (2) stays.
	newEditor()
	if err := tt.Click("另存为新方案"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("覆盖"); err != nil {
		t.Fatal(err)
	}
	for _, p := range app.profiles {
		if p.Name == "办公室" && (p.DHCP || p.PrimaryIP() != "192.168.1.10") {
			t.Errorf("覆盖 left the old 办公室: %+v", p)
		}
	}
	if got := profileNames(app.profiles); got != "办公室,办公室 (2)" || got != profileNames(loadDisk(t, app)) {
		t.Errorf("after 覆盖: memory %s, file %s", got, profileNames(loadDisk(t, app)))
	}
	if !strings.HasPrefix(app.statusText(), "✓ 已覆盖方案 办公室") {
		t.Errorf("status = %q", app.statusText())
	}
}

// TestPresetRenameCollisionChoices: 保存方案修改 that renames A onto B, a
// name another profile has, asks the same three ways.
func TestPresetRenameCollisionChoices(t *testing.T) {
	app := newTestApp(t)
	useSyntheticAdapter(app, "以太网")
	a := model.Profile{Name: "A", Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}, Usage: 5}
	b := model.Profile{Name: "B", Adapter: "以太网", IPv4: []string{"10.0.0.1"}, Masks: []string{"255.0.0.0"}, Usage: 9}
	if err := app.saveProfileModel(a, "", true); err != nil {
		t.Fatal(err)
	}
	if err := app.saveProfileModel(b, "", true); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(app.PresetsView, 960, 640)

	renameAToB := func() {
		if p := app.profileNamed("A"); p == nil {
			t.Fatal("precondition: A must exist")
		}
		app.loadIntoEditor(*app.profileNamed("A"))
		app.Pre.Name = "B"
	}

	// 取消 keeps A and B.
	renameAToB()
	if err := tt.Click("保存方案修改"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("将方案「A」改名为「B」，但已有名为「B」的方案") {
		t.Errorf("the dialog does not name both: %v", tt.Texts())
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if got := profileNames(app.profiles); got != "B,A" && got != "A,B" {
		t.Errorf("取消 changed the list: %s", got)
	}
	if app.Pre.Name != "B" || app.Pre.EditingOld != "A" {
		t.Errorf("取消 lost the editor state: name %q old %q", app.Pre.Name, app.Pre.EditingOld)
	}

	// 自动编号 renames A to B (2), keeping A's content and usage; B stays.
	renameAToB()
	if err := tt.Click("保存方案修改"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("自动编号"); err != nil {
		t.Fatal(err)
	}
	if got := profileNames(app.profiles); got != "B,B (2)" {
		t.Fatalf("after 自动编号: %s", got)
	}
	if p := app.profileNamed("B (2)"); p.PrimaryIP() != "192.168.1.10" || p.Usage != 5 {
		t.Errorf("B (2) = %+v, want A's address and usage", *p)
	}
	if p := app.profileNamed("B"); p.PrimaryIP() != "10.0.0.1" || p.Usage != 9 {
		t.Errorf("B changed: %+v", *p)
	}
	if got := profileNames(loadDisk(t, app)); got != "B,B (2)" {
		t.Errorf("file: %s", got)
	}
	if app.Pre.EditingOld != "B (2)" || app.Pre.Name != "B (2)" {
		t.Errorf("editor after rename: old %q name %q", app.Pre.EditingOld, app.Pre.Name)
	}

	// 覆盖: B gives way to A's content under the name B; A is gone. Put A
	// back and drop the (2) twin first.
	if err := app.saveProfileModel(a, "", true); err != nil {
		t.Fatal(err)
	}
	app.profiles = []model.Profile{*app.profileNamed("B"), *app.profileNamed("A")}
	if err := app.commitProfiles(app.profiles); err != nil {
		t.Fatal(err)
	}
	if got := profileNames(app.profiles); got != "B,A" {
		t.Fatalf("precondition: B,A, got %s", got)
	}
	renameAToB()
	if err := tt.Click("保存方案修改"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("覆盖"); err != nil {
		t.Fatal(err)
	}
	if got := profileNames(app.profiles); got != "B" {
		t.Fatalf("after 覆盖: %s", got)
	}
	if p := app.profileNamed("B"); p.PrimaryIP() != "192.168.1.10" || p.Usage != 5 {
		t.Errorf("B = %+v, want A's address and usage", *p)
	}
	if got := profileNames(loadDisk(t, app)); got != "B" {
		t.Errorf("file: %s", got)
	}
	if !strings.HasPrefix(app.statusText(), "✓ 已将方案 A 改名为 B，并替换已有的 B") {
		t.Errorf("status = %q", app.statusText())
	}
}

// TestPresetDeleteConfirmsOriginalIdentity: 删除当前方案 removes the profile
// selected in the list, by its original name — never the one the editor was
// renamed to — and only after the confirmation names it.
func TestPresetDeleteConfirmsOriginalIdentity(t *testing.T) {
	app := newTestApp(t)
	useSyntheticAdapter(app, "以太网")
	a := model.Profile{Name: "A", Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}}
	b := model.Profile{Name: "B", Adapter: "以太网", IPv4: []string{"10.0.0.1"}, Masks: []string{"255.0.0.0"}}
	if err := app.saveProfileModel(a, "", true); err != nil {
		t.Fatal(err)
	}
	if err := app.saveProfileModel(b, "", true); err != nil {
		t.Fatal(err)
	}
	app.loadIntoEditor(a)
	app.Pre.Name = "B" // typed, unsaved: another profile's name
	tt := ui.NewTester(app.PresetsView, 960, 640)

	if err := tt.Click("删除当前方案"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, want := range []string{"确认删除方案", "确定删除方案「A」吗", "编辑器中的名称「B」尚未保存"} {
		if !tt.HasText(want) {
			t.Errorf("the confirmation does not say %q: %v", want, tt.Texts())
		}
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if len(app.profiles) != 2 || app.Pre.DeleteTarget != "" || app.Pre.ConfirmDelete {
		t.Errorf("取消 changed something: %+v target %q", app.profiles, app.Pre.DeleteTarget)
	}

	if err := tt.Click("删除当前方案"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("确认删除"); err != nil {
		t.Fatal(err)
	}
	if got := profileNames(app.profiles); got != "B" {
		t.Fatalf("deleted the wrong profile: %s", got)
	}
	if got := profileNames(loadDisk(t, app)); got != "B" {
		t.Errorf("file: %s", got)
	}
	if app.Pre.EditingOld != "" || app.Pre.Name != "" || len(app.Pre.IPs) != 0 {
		t.Errorf("the editor still holds the deleted profile: %+v", app.Pre)
	}
	if !strings.HasPrefix(app.statusText(), "✓ 已删除方案 A") {
		t.Errorf("status = %q", app.statusText())
	}
	// Nothing selected and nothing typed: refused.
	app.deleteCurrentProfile()
	if !strings.HasPrefix(app.statusText(), "✗ 请先选择要删除的方案") || app.Pre.ConfirmDelete {
		t.Errorf("status = %q, confirm %v", app.statusText(), app.Pre.ConfirmDelete)
	}
	// A name typed into an empty editor is an unsaved draft's name, never a
	// delete target: not one no profile has, and not one a saved profile has.
	for _, typed := range []string{"不存在", "B"} {
		app.Pre.Name = typed
		app.deleteCurrentProfile()
		if !strings.HasPrefix(app.statusText(), "✗ 请先选择要删除的方案") || app.Pre.ConfirmDelete {
			t.Errorf("typed %q: status %q, confirm %v", typed, app.statusText(), app.Pre.ConfirmDelete)
		}
	}
	if got := profileNames(app.profiles); got != "B" {
		t.Errorf("a typed name deleted a saved profile: %s", got)
	}
	// The button on screen says the same.
	tt.Frame()
	if err := tt.Click("删除当前方案"); err != nil {
		t.Fatal(err)
	}
	if app.Pre.ConfirmDelete || !tt.HasText("✗ 请先选择要删除的方案") {
		t.Errorf("the button opened a confirmation for an unsaved draft: %v", app.Pre.ConfirmDelete)
	}
	// A selected profile that is no longer saved (removed from the file and
	// reloaded) is refused with its name.
	app.loadIntoEditor(b)
	app.profiles = nil
	app.deleteCurrentProfile()
	if !strings.HasPrefix(app.statusText(), "✗ 方案「B」已不在保存的方案中") || app.Pre.ConfirmDelete {
		t.Errorf("status = %q, confirm %v", app.statusText(), app.Pre.ConfirmDelete)
	}
}

// TestPresetSaveFailureKeepsMemory: a write that fails must leave the
// profiles in memory as they were.
func TestPresetSaveFailureKeepsMemory(t *testing.T) {
	app := newTestApp(t)
	useSyntheticAdapter(app, "以太网")
	if err := app.saveProfile("旧方案", ""); err != nil {
		t.Fatal(err)
	}
	before := loadDisk(t, app)
	blockProfileWrite(t, app)
	app.Pre.Name = "新方案"
	app.Pre.EditingOld = ""
	app.Pre.Edit = Form{Mode: 0}
	app.saveEditor(true)
	if !strings.HasPrefix(app.statusText(), "✗ ") {
		t.Errorf("status = %q, want the write error", app.statusText())
	}
	if len(app.profiles) != 1 || app.profiles[0].Name != "旧方案" {
		t.Errorf("a failed write changed memory: %+v", app.profiles)
	}
	if got := loadDisk(t, app); profileNames(got) != profileNames(before) {
		t.Errorf("a failed write changed the file: %s", profileNames(got))
	}
	// The editor keeps what was typed, so the user can retry elsewhere.
	if app.Pre.Name != "新方案" || app.Pre.EditingOld != "" {
		t.Errorf("a failed write changed the editor: name %q old %q", app.Pre.Name, app.Pre.EditingOld)
	}
}

// TestPresetRenameAndDeleteFailureKeepState: the same for an in-place save
// and a delete — the entry stays in memory and on disk, and the dialog's
// state is cleared.
func TestPresetRenameAndDeleteFailureKeepState(t *testing.T) {
	app := newTestApp(t)
	useSyntheticAdapter(app, "以太网")
	a := model.Profile{Name: "A", Adapter: "以太网", IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}, Usage: 4}
	b := model.Profile{Name: "B", Adapter: "以太网", IPv4: []string{"10.0.0.1"}, Masks: []string{"255.0.0.0"}}
	if err := app.saveProfileModel(a, "", true); err != nil {
		t.Fatal(err)
	}
	if err := app.saveProfileModel(b, "", true); err != nil {
		t.Fatal(err)
	}
	blockProfileWrite(t, app)

	app.loadIntoEditor(a)
	app.Pre.Name = "A2"
	app.saveEditor(false)
	if got := profileNames(app.profiles); !strings.HasPrefix(app.statusText(), "✗ ") || got != "A,B" {
		t.Errorf("failed rename: status %q profiles %s", app.statusText(), got)
	}
	if app.Pre.EditingOld != "A" || app.Pre.Name != "A2" {
		t.Errorf("failed rename changed the editor: old %q name %q", app.Pre.EditingOld, app.Pre.Name)
	}

	tt := ui.NewTester(app.PresetsView, 960, 640)
	if err := tt.Click("删除当前方案"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("确认删除"); err != nil {
		t.Fatal(err)
	}
	if got := profileNames(app.profiles); !strings.HasPrefix(app.statusText(), "✗ ") || got != "A,B" {
		t.Errorf("failed delete: status %q profiles %s", app.statusText(), got)
	}
	if app.Pre.ConfirmDelete || app.Pre.DeleteTarget != "" || app.Pre.EditingOld != "A" {
		t.Errorf("failed delete left the dialog or changed the editor: confirm %v target %q old %q", app.Pre.ConfirmDelete, app.Pre.DeleteTarget, app.Pre.EditingOld)
	}
	if got := profileNames(loadDisk(t, app)); got != "A,B" {
		t.Errorf("file: %s", got)
	}
}

// TestPresetSaveRefusesBadMetricBeforeWriting: a gateway row whose metric is
// not a number is reported and nothing is written.
func TestPresetSaveRefusesBadMetricBeforeWriting(t *testing.T) {
	app := newTestApp(t)
	useSyntheticAdapter(app, "以太网")
	if err := app.saveProfileModel(fullProfile("多址"), "", true); err != nil {
		t.Fatal(err)
	}
	app.loadIntoEditor(fullProfile("多址"))
	app.Pre.GWs[1].Metric = "abc"
	app.saveEditor(false)
	if !strings.HasPrefix(app.statusText(), "✗ 网关 192.168.1.254 的跃点数无效：abc") {
		t.Errorf("status = %q", app.statusText())
	}
	if got := profileNames(loadDisk(t, app)); got != "多址" {
		t.Errorf("file: %q", got)
	}
	if p := app.profileNamed("多址"); p == nil || p.Gateways[1].Metric != 20 {
		t.Errorf("memory changed: %+v", app.profiles)
	}
}

// TestPresetDHCPKeepsStaticRows: in DHCP mode the address and gateway rows
// are not edited by the form, and a save keeps them as they are, so
// switching back to static finds them.
func TestPresetDHCPKeepsStaticRows(t *testing.T) {
	app := newTestApp(t)
	useSyntheticAdapter(app, "以太网")
	app.profiles = []model.Profile{fullProfile("多址")}
	app.loadIntoEditor(fullProfile("多址"))
	app.Pre.Edit.Mode = 0
	app.Pre.Edit.DNS1 = "9.9.9.9"
	app.saveEditor(false)
	p := app.profiles[0]
	if !p.DHCP {
		t.Fatal("mode = static")
	}
	if len(p.IPv4) != 3 || len(p.Gateways) != 2 || p.Gateways[1].Metric != 20 {
		t.Errorf("DHCP save dropped the static rows: %+v", p)
	}
	if strings.Join(p.DNS, ",") != "9.9.9.9,114.114.114.114,8.8.8.8,1.1.1.1" {
		t.Errorf("DNS = %v", p.DNS)
	}
	if q := loadDisk(t, app)[0]; !q.DHCP || len(q.IPv4) != 3 || len(q.Gateways) != 2 || q.Gateways[1].Metric != 20 {
		t.Errorf("file after the DHCP save: %+v", q)
	}
	// Back to static: the form shows the first row again, the save is static.
	app.Pre.Edit.Mode = 1
	app.saveEditor(false)
	if p := app.profiles[0]; p.DHCP || len(p.IPv4) != 3 {
		t.Errorf("switching back lost the rows: %+v; status: %s", p, app.statusText())
	}
}

// TestPresetAdvancedListsEdit drives the lists under the basic form: the
// counts name what is additional, adding appends, deleting the first row
// moves the next one into the form, and the save writes the result.
func TestPresetAdvancedListsEdit(t *testing.T) {
	app := newTestApp(t)
	useSyntheticAdapter(app, "WLAN")
	app.profiles = []model.Profile{fullProfile("多址")}
	app.loadIntoEditor(fullProfile("多址"))
	// The expanded lists run past the default height; the editor scrolls, so
	// a taller frame stands in for scrolling to the add row.
	tt := ui.NewTester(app.PresetsView, 960, 1000)
	// The count line is one text; the tester may see it split into font runs
	// (CJK and Latin), so check its parts.
	for _, want := range []string{"高级列表：3 个 IP（附加 2）", "网关（附加 1）", "4 个 DNS（附加 2）"} {
		if !tt.HasText(want) {
			t.Errorf("counts lack %q: %v", want, tt.Texts())
		}
	}
	if tt.HasText("添加") || tt.HasText("↑") {
		t.Error("the lists are expanded before 编辑高级列表")
	}
	if err := tt.Click("编辑高级列表"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !app.Pre.ListsOpen || !tt.HasText("添加") || !tt.HasText("↑") || !tt.HasText("收起高级列表") {
		t.Fatalf("lists did not open: open %v texts %v", app.Pre.ListsOpen, tt.Texts())
	}

	// Add a fourth address through the add row.
	app.Pre.ListsDraft = AddressRow{Value: "10.0.0.9", Mask: "255.255.255.0"}
	if err := tt.Click("添加"); err != nil {
		t.Fatal(err)
	}
	if len(app.Pre.IPs) != 4 || app.Pre.IPs[3].Value != "10.0.0.9" || app.Pre.ListsDraft.Value != "" {
		t.Errorf("add: rows %+v draft %+v", app.Pre.IPs, app.Pre.ListsDraft)
	}
	if !tt.HasText("4 个 IP（附加 3）") {
		t.Errorf("counts after add: %v", tt.Texts())
	}
	// Delete the first row: the second address moves into the form.
	if err := tt.Click("删除"); err != nil {
		t.Fatal(err)
	}
	if len(app.Pre.IPs) != 3 || app.Pre.IPs[0].Value != "10.20.30.40" || app.Pre.Edit.IP != "10.20.30.40" || app.Pre.Edit.Mask != "255.255.0.0" {
		t.Errorf("after 删除: rows %+v form %+v", app.Pre.IPs, app.Pre.Edit)
	}

	// The gateway tab shows both metrics; the DNS tab all four servers.
	if err := tt.Click("网关地址"); err != nil {
		t.Fatal(err)
	}
	if app.Pre.ListsTab != 1 {
		t.Fatalf("tab = %d", app.Pre.ListsTab)
	}
	app.Pre.ListsDraft = AddressRow{Value: "10.0.0.254", Metric: "30"}
	if err := tt.Click("添加"); err != nil {
		t.Fatal(err)
	}
	if len(app.Pre.GWs) != 3 || app.Pre.GWs[2] != (AddressRow{Value: "10.0.0.254", Metric: "30"}) {
		t.Errorf("gateways = %+v", app.Pre.GWs)
	}
	if err := tt.Click("DNS 服务器"); err != nil {
		t.Fatal(err)
	}
	if app.Pre.ListsTab != 2 || app.Pre.ListsDraft.Value != "" {
		t.Fatalf("tab = %d, draft not cleared on tab change: %+v", app.Pre.ListsTab, app.Pre.ListsDraft)
	}
	// An invalid add is refused and keeps the add row.
	app.Pre.ListsDraft = AddressRow{Value: "999.1.1.1"}
	add, save := bounds(t, tt, "添加"), bounds(t, tt, "保存方案修改")
	if add.W < 24 || add.H < 24 || add.Y+add.H > save.Y {
		t.Errorf("DNS 添加按钮被裁切或与底栏重叠：添加 %+v，保存 %+v", add, save)
	}
	if err := tt.Click("添加"); err != nil {
		t.Fatal(err)
	}
	if len(app.Pre.DNS) != 4 || app.Pre.ListsDraft.Value != "999.1.1.1" || !strings.HasPrefix(app.statusText(), "✗ ") {
		t.Errorf("invalid add: dns %+v draft %+v status %q", app.Pre.DNS, app.Pre.ListsDraft, app.statusText())
	}

	// Collapse, then save: everything edited is written, the rest kept.
	if err := tt.Click("收起高级列表"); err != nil {
		t.Fatal(err)
	}
	if app.Pre.ListsOpen || tt.HasText("添加") {
		t.Error("the lists did not collapse")
	}
	app.saveEditor(false)
	p := app.profiles[0]
	if strings.Join(p.IPv4, ",") != "10.20.30.40,172.16.0.5,10.0.0.9" || strings.Join(p.Masks, ",") != "255.255.0.0,255.255.0.0,255.255.255.0" {
		t.Errorf("IPv4 = %v masks %v", p.IPv4, p.Masks)
	}
	if len(p.Gateways) != 3 || p.Gateways[2] != (model.Gateway{Addr: "10.0.0.254", Metric: 30}) || p.Gateways[0].Metric != 10 {
		t.Errorf("Gateways = %+v", p.Gateways)
	}
	if len(p.DNS) != 4 || p.Adapter != "以太网" {
		t.Errorf("DNS %v adapter %q", p.DNS, p.Adapter)
	}
	if q := loadDisk(t, app)[0]; strings.Join(q.IPv4, ",") != "10.20.30.40,172.16.0.5,10.0.0.9" || len(q.Gateways) != 3 {
		t.Errorf("file = %+v", q)
	}
}

// TestPresetTypingKeepsFormAndFirstRowTogether: the basic form's IP field
// and the first row of the address list are one entry — typing in either
// moves the other, and clearing the form's address leaves the next one.
func TestPresetTypingKeepsFormAndFirstRowTogether(t *testing.T) {
	app := newTestApp(t)
	useSyntheticAdapter(app, "WLAN")
	app.profiles = []model.Profile{fullProfile("多址")}
	app.loadIntoEditor(fullProfile("多址"))
	app.Pre.ListsOpen = true
	tt := ui.NewTester(app.PresetsView, 960, 1000)

	// Type into the basic form's IP field: append "5" to 192.168.1.10.
	ipLabel := bounds(t, tt, "IP 地址：")
	tt.ClickAt(ipLabel.X+ipLabel.W+rowGap+24, ipLabel.Y+ipLabel.H/2)
	tt.Key(0, ui.KeyEnd)
	tt.Type("5")
	if app.Pre.Edit.IP != "192.168.1.105" {
		t.Fatalf("typing into the form's IP field: %q", app.Pre.Edit.IP)
	}
	if len(app.Pre.IPs) != 3 || app.Pre.IPs[0].Value != "192.168.1.105" {
		t.Errorf("the first row did not follow the form: %+v", app.Pre.IPs)
	}

	// Type into the list's first row: append "6".
	header := bounds(t, tt, "地址")
	tt.ClickAt(header.X+24, header.Y+header.H+unit+rowH/2)
	tt.Key(0, ui.KeyEnd)
	tt.Type("6")
	if len(app.Pre.IPs) != 3 || app.Pre.IPs[0].Value != "192.168.1.1056" {
		t.Fatalf("typing into the list's first row: %+v", app.Pre.IPs)
	}
	if app.Pre.Edit.IP != "192.168.1.1056" {
		t.Errorf("the form did not follow the first row: %q", app.Pre.Edit.IP)
	}
}

// writeExternalProfiles rewrites ip.dat from outside the app, as an editor or
// a sync tool would.
func writeExternalProfiles(t *testing.T, app *App, list []model.Profile) []byte {
	t.Helper()
	if err := store.New(app.store.Dir).Save(list); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(app.store.Dir, store.ProfileFile))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// TestPresetReloadRefreshesListAndEditor: 重新加载方案 replaces the list
// with what the file holds (and refreshes the tray through it) while keeping
// the editor coherent: a clean editor showing a profile the file still has
// switches to the file's new copy; an unsaved draft, new or changed, is kept
// and the status says so; a selected profile the file no longer has leaves
// its content in the editor as a new draft; a file that does not load
// changes nothing.
func TestPresetReloadRefreshesListAndEditor(t *testing.T) {
	app := newTestApp(t)
	useSyntheticAdapter(app, "以太网")
	a := fullProfile("A")
	b := model.Profile{Name: "B", Adapter: "以太网", DHCP: true}
	if err := app.saveProfileModel(a, "", true); err != nil {
		t.Fatal(err)
	}
	if err := app.saveProfileModel(b, "", true); err != nil {
		t.Fatal(err)
	}
	app.loadIntoEditor(a)
	tt := ui.NewTester(app.PresetsView, 960, 640)

	// Externally: A's first address changes and C appears.
	changed := fullProfile("A")
	changed.IPv4 = []string{"192.168.1.99", "10.20.30.40", "172.16.0.5"}
	c := model.Profile{Name: "C", Adapter: "以太网", IPv4: []string{"10.9.9.9"}, Masks: []string{"255.255.255.0"}}
	writeExternalProfiles(t, app, []model.Profile{changed, b, c})
	if err := tt.Click("重新加载方案"); err != nil {
		t.Fatal(err)
	}
	if got := profileNames(app.profiles); got != "A,B,C" {
		t.Errorf("list after reload: %s", got)
	}
	if app.Pre.EditingOld != "A" || app.Pre.Edit.IP != "192.168.1.99" || len(app.Pre.IPs) != 3 {
		t.Errorf("a clean editor did not take the file's new copy: old %q form %+v rows %+v", app.Pre.EditingOld, app.Pre.Edit, app.Pre.IPs)
	}
	if got := app.statusText(); got != "✓ 已重新加载 3 个方案" {
		t.Errorf("status = %q", got)
	}

	// A changed editor is a draft: it survives the reload, and the status says so.
	app.Pre.Edit.IP = "192.168.1.111"
	if err := tt.Click("重新加载方案"); err != nil {
		t.Fatal(err)
	}
	if app.Pre.Edit.IP != "192.168.1.111" || app.Pre.EditingOld != "A" {
		t.Errorf("the reload overwrote an unsaved draft: %+v", app.Pre.Edit)
	}
	if got := app.statusText(); got != "✓ 已重新加载 3 个方案，编辑器中未保存的草稿已保留" {
		t.Errorf("status = %q", got)
	}

	// A new, unsaved draft is kept as well.
	app.Pre.EditingOld = ""
	app.Pre.Name = "草稿"
	app.Pre.Edit.IP = "1.2.3.4"
	if err := tt.Click("重新加载方案"); err != nil {
		t.Fatal(err)
	}
	if app.Pre.Name != "草稿" || app.Pre.Edit.IP != "1.2.3.4" || !strings.Contains(app.statusText(), "草稿已保留") {
		t.Errorf("a new draft did not survive: name %q form %+v status %q", app.Pre.Name, app.Pre.Edit, app.statusText())
	}

	// A selected profile the file no longer has: its content stays as a new
	// draft, no longer tied to a saved profile. Select the copy that is saved
	// now, so the editor is clean before the file changes under it.
	app.loadIntoEditor(*app.profileNamed("A"))
	writeExternalProfiles(t, app, []model.Profile{b, c})
	if err := tt.Click("重新加载方案"); err != nil {
		t.Fatal(err)
	}
	if got := profileNames(app.profiles); got != "B,C" {
		t.Errorf("list: %s", got)
	}
	if app.Pre.EditingOld != "" || app.Pre.Name != "A" || app.Pre.Edit.IP != "192.168.1.99" || len(app.Pre.IPs) != 3 {
		t.Errorf("the editor lost the vanished profile's content or kept its identity: %+v", app.Pre)
	}
	if got := app.statusText(); got != "✓ 已重新加载 2 个方案，方案「A」已不在文件中，编辑器保留其内容，可另存为新方案" {
		t.Errorf("status = %q", got)
	}

	// A file that does not load: the list and the editor stay, the status says why.
	raw, _ := os.ReadFile(filepath.Join(app.store.Dir, store.ProfileFile))
	if err := os.WriteFile(filepath.Join(app.store.Dir, store.ProfileFile), []byte("[坏的\n没有等号\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("重新加载方案"); err != nil {
		t.Fatal(err)
	}
	if got := profileNames(app.profiles); got != "B,C" || !strings.HasPrefix(app.statusText(), "✗ ") || app.Pre.Edit.IP != "192.168.1.99" {
		t.Errorf("a failed reload changed something: list %s status %q form %+v", got, app.statusText(), app.Pre.Edit)
	}
	_ = raw
}

// TestPresetSaveRefusesWhatTheFileCannotCarry: a profile whose content the
// file cannot hold — here a location with a line break, which Validate does
// not check — is refused by Save with the file untouched and the edit kept
// in the editor, instead of being written and found truncated on the next
// load.
func TestPresetSaveRefusesWhatTheFileCannotCarry(t *testing.T) {
	app := newTestApp(t)
	useSyntheticAdapter(app, "以太网")
	if err := app.saveProfileModel(fullProfile("多址"), "", true); err != nil {
		t.Fatal(err)
	}
	before := loadDisk(t, app)
	rawBefore, err := os.ReadFile(filepath.Join(app.store.Dir, store.ProfileFile))
	if err != nil {
		t.Fatal(err)
	}
	app.loadIntoEditor(fullProfile("多址"))
	app.Pre.Location = "机房\n二楼"
	app.saveEditor(false)
	if got := app.statusText(); !strings.HasPrefix(got, "✗ ip.dat 写入后无法回读，原文件未改动") {
		t.Errorf("status = %q", got)
	}
	if got := profileNames(app.profiles); got != "多址" {
		t.Errorf("memory: %s", got)
	}
	if rawAfter, _ := os.ReadFile(filepath.Join(app.store.Dir, store.ProfileFile)); string(rawAfter) != string(rawBefore) {
		t.Errorf("the refused save changed ip.dat")
	}
	if after := loadDisk(t, app); profileNames(after) != "多址" || after[0].Location != "机房" {
		t.Errorf("file after the refused save: %+v", after)
	}
	if app.Pre.Location != "机房\n二楼" || app.Pre.EditingOld != "多址" {
		t.Errorf("the refused save lost the edit: %+v", app.Pre)
	}
	_ = before
}

const startupLegacy = "北京-XX,办公,以太网,192.168.1.10,255.255.255.0,192.168.1.1,192.168.1.1,8.8.8.8\r\n" +
	"上海-YY,测试,以太网,10.1.1.5,255.0.0.0,未填写,未填写,未填写\r\n"

// legacyFiles lists the names in dir that the legacy import could have
// touched: ip.dat, the old file, its backups and its archives.
func legacyFiles(t *testing.T, dir string) (dat, old, backups, archives []string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := e.Name()
		switch {
		case name == store.ProfileFile:
			dat = append(dat, name)
		case name == "ip_history.txt":
			old = append(old, name)
		case strings.HasPrefix(name, "ip_history.bak-"):
			backups = append(backups, name)
		case strings.HasPrefix(name, "ip_history.") && strings.HasSuffix(name, ".txt"):
			archives = append(archives, name)
		}
	}
	return dat, old, backups, archives
}

// TestLegacyImportOnStartup: a first start on a machine with the batch
// script's ip_history.txt and no ip.dat imports it once — into ip.dat, the
// old file copied to a backup first and archived after — and says so; the
// next start, with ip.dat present, leaves everything alone.
func TestLegacyImportOnStartup(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ip_history.txt"), []byte(startupLegacy), 0o644); err != nil {
		t.Fatal(err)
	}
	app := New(dir, "test")
	if len(app.profiles) != 2 || app.profilesErr != "" {
		t.Fatalf("startup: %+v, err %q", app.profiles, app.profilesErr)
	}
	if got := app.statusText(); !strings.HasPrefix(got, "✓ 已从 ip_history.txt 导入 2 条历史配置，原文件已归档为 ip_history.") || !strings.HasSuffix(got, ".txt") {
		t.Errorf("status = %q", got)
	}
	dat, old, backups, archives := legacyFiles(t, dir)
	if len(dat) != 1 || len(old) != 0 || len(backups) != 1 || len(archives) != 1 {
		t.Errorf("files after the import: ip.dat %v old %v backups %v archives %v", dat, old, backups, archives)
	}
	if loaded, err := store.New(dir).Load(); err != nil || len(loaded) != 2 {
		t.Errorf("ip.dat = %+v, %v", loaded, err)
	}
	for _, name := range append(backups, archives...) {
		if raw, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(raw) != startupLegacy {
			t.Errorf("%s is not the original: %v", name, err)
		}
	}

	// The next start finds ip.dat and does not import again.
	app2 := New(dir, "test")
	if len(app2.profiles) != 2 || app2.statusText() != "就绪" {
		t.Errorf("second start: %+v status %q", app2.profiles, app2.statusText())
	}
	if _, _, backups2, archives2 := legacyFiles(t, dir); len(backups2) != 1 || len(archives2) != 1 {
		t.Errorf("the second start imported again: backups %v archives %v", backups2, archives2)
	}
}

// TestLegacyImportNeedsNoProfileFile: with an ip.dat on the machine — even
// one holding no profile — the old file is not touched.
func TestLegacyImportNeedsNoProfileFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ip_history.txt"), []byte(startupLegacy), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := store.New(dir).Save(nil); err != nil {
		t.Fatal(err)
	}
	app := New(dir, "test")
	if len(app.profiles) != 0 || app.statusText() != "就绪" {
		t.Errorf("startup with an empty ip.dat: %+v status %q", app.profiles, app.statusText())
	}
	if dat, old, backups, archives := legacyFiles(t, dir); len(dat) != 1 || len(old) != 1 || len(backups) != 0 || len(archives) != 0 {
		t.Errorf("files: ip.dat %v old %v backups %v archives %v", dat, old, backups, archives)
	}
}

// TestLegacyImportReportsArchiveFailure: when the old file cannot be renamed
// — held by another program — the import stands and the status says the
// archive failed, so the user knows why ip_history.txt is still there and
// that it will not be imported twice.
func TestLegacyImportReportsArchiveFailure(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ip_history.txt"), []byte(startupLegacy), 0o644); err != nil {
		t.Fatal(err)
	}
	held, err := os.Open(filepath.Join(dir, "ip_history.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	app := New(dir, "test")
	if len(app.profiles) != 2 {
		t.Fatalf("startup: %+v", app.profiles)
	}
	if got := app.statusText(); !strings.HasPrefix(got, "⚠ 已从 ip_history.txt 导入 2 条历史配置，但归档原文件失败") || !strings.Contains(got, "不会重复导入") {
		t.Errorf("status = %q", got)
	}
	if dat, old, backups, archives := legacyFiles(t, dir); len(dat) != 1 || len(old) != 1 || len(backups) != 1 || len(archives) != 0 {
		t.Errorf("files: ip.dat %v old %v backups %v archives %v", dat, old, backups, archives)
	}
	// With ip.dat in place the next start does not import again.
	app2 := New(dir, "test")
	if len(app2.profiles) != 2 || app2.statusText() != "就绪" {
		t.Errorf("second start: %+v status %q", app2.profiles, app2.statusText())
	}
}

// TestLegacyImportReportsIssues: a startup import with skipped and
// incomplete lines imports the profiles, archives the old file, and says so
// as a warning that counts and names the lines — not as a clean success, and
// without the lines' values.
func TestLegacyImportReportsIssues(t *testing.T) {
	dir := t.TempDir()
	legacy := "北京-XX,办公,以太网,192.168.1.10,255.255.255.0,192.168.1.1,192.168.1.1,8.8.8.8\r\n" +
		"坏网关,甲,以太网,10.0.0.1,255.255.255.0,gw-bad,1.1.1.1,\r\n" +
		"没有地址,乙,以太网,,255.255.255.0,,,\r\n" +
		"残缺,一行\r\n"
	if err := os.WriteFile(filepath.Join(dir, "ip_history.txt"), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	app := New(dir, "test")
	if len(app.profiles) != 2 || app.profilesErr != "" {
		t.Fatalf("startup: %+v, err %q", app.profiles, app.profilesErr)
	}
	status := app.statusText()
	want := "⚠ 已从 ip_history.txt 导入 2 条历史配置（跳过 2 行（第 3 行：IP 为空、第 4 行：字段数 2 不是 7 或 8）；1 条不完整（第 2 行：网关不是地址，未导入该网关）），原文件已归档为 ip_history."
	if !strings.HasPrefix(status, want) || !strings.HasSuffix(status, ".txt") {
		t.Errorf("status = %q, want the warning naming the lines", status)
	}
	for _, raw := range []string{"gw-bad", "残缺", "✓"} {
		if strings.Contains(status, raw) {
			t.Errorf("the status shows %q", raw)
		}
	}
	if dat, old, backups, archives := legacyFiles(t, dir); len(dat) != 1 || len(old) != 0 || len(backups) != 1 || len(archives) != 1 {
		t.Errorf("files: ip.dat %v old %v backups %v archives %v", dat, old, backups, archives)
	}
	// The next start has nothing more to import and nothing to report.
	if app2 := New(dir, "test"); len(app2.profiles) != 2 || app2.statusText() != "就绪" {
		t.Errorf("second start: %+v status %q", app2.profiles, app2.statusText())
	}
}

// TestLegacyImportWithDataButNoValidRecord: an old file with lines but no
// importable record is left as it is, nothing is written, and the status
// says there was nothing to import and why, line by line.
func TestLegacyImportWithDataButNoValidRecord(t *testing.T) {
	dir := t.TempDir()
	legacy := "地点,系统名,网卡,,掩码,网关,首选DNS,备用DNS\n残缺,一行\n"
	if err := os.WriteFile(filepath.Join(dir, "ip_history.txt"), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	app := New(dir, "test")
	if len(app.profiles) != 0 || app.profilesErr != "" {
		t.Errorf("startup: %+v, err %q", app.profiles, app.profilesErr)
	}
	want := "⚠ ip_history.txt 没有可导入的记录（跳过 2 行（第 1 行：IP 为空、第 2 行：字段数 2 不是 7 或 8）），原文件未改动"
	if got := app.statusText(); got != want {
		t.Errorf("status = %q, want %q", got, want)
	}
	if dat, old, backups, archives := legacyFiles(t, dir); len(dat) != 0 || len(old) != 1 || len(backups) != 0 || len(archives) != 0 {
		t.Errorf("files: ip.dat %v old %v backups %v archives %v", dat, old, backups, archives)
	}
}

// TestLegacyImportWriteFailureKeepsBackupAndReportsPath: when ip.dat cannot
// be written at startup, nothing is imported, the old file is untouched, the
// backup taken first stays, and the status names it. The next starts, still
// blocked, reuse that backup; once the block is gone the import completes
// on it.
func TestLegacyImportWriteFailureKeepsBackupAndReportsPath(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ip_history.txt"), []byte(startupLegacy), 0o644); err != nil {
		t.Fatal(err)
	}
	block := filepath.Join(dir, store.ProfileFile+".tmp")
	if err := os.Mkdir(block, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(block, "keep"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		app := New(dir, "test")
		if len(app.profiles) != 0 {
			t.Fatalf("start %d: a failed write still imported %+v", i, app.profiles)
		}
		status := app.statusText()
		if !strings.HasPrefix(status, "✗ 写入 ip.dat 失败，未迁移；原文件未改动，备份已保留为 ") || !strings.Contains(status, dir) {
			t.Errorf("start %d: status = %q, want the write failure naming the backup under the data directory", i, status)
		}
		if dat, old, backups, archives := legacyFiles(t, dir); len(dat) != 0 || len(old) != 1 || len(backups) != 1 || len(archives) != 0 {
			t.Errorf("start %d: ip.dat %v old %v backups %v archives %v, want the old file kept, no ip.dat, one backup, no archive", i, dat, old, backups, archives)
		} else if raw, err := os.ReadFile(filepath.Join(dir, backups[0])); err != nil || string(raw) != startupLegacy {
			t.Errorf("start %d: the backup is not the original (%v)", i, err)
		}
	}
	if err := os.RemoveAll(block); err != nil {
		t.Fatal(err)
	}
	app := New(dir, "test")
	if len(app.profiles) != 2 || !strings.HasPrefix(app.statusText(), "✓ 已从 ip_history.txt 导入 2 条历史配置，原文件已归档为 ") {
		t.Errorf("start after the block: %+v status %q", app.profiles, app.statusText())
	}
	if dat, old, backups, archives := legacyFiles(t, dir); len(dat) != 1 || len(old) != 0 || len(backups) != 1 || len(archives) != 1 {
		t.Errorf("files after the completed import: ip.dat %v old %v backups %v archives %v", dat, old, backups, archives)
	}
}
