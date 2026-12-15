package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"netshift/internal/netcfg"
	"netshift/internal/store"
)

func adapterLabelByName(app *App, name string) string {
	for _, ad := range app.adapters {
		if ad.Name == name {
			return ad.Label()
		}
	}
	return ""
}

// TestWorkspaceDraftIsolationByGUID: each adapter keeps its own uncommitted
// draft by GUID; switching away saves it and switching back restores it,
// without leaking edits to the other adapter.
func TestWorkspaceDraftIsolationByGUID(t *testing.T) {
	app := &App{store: store.New(t.TempDir()), loaded: true}
	a := startupAdapter("A", "id-a", "192.0.2.1", false)
	b := startupAdapter("B", "id-b", "198.51.100.7", false)
	useAdapters(app, []netcfg.Adapter{a, b})
	labelA, labelB := adapterLabelByName(app, "A"), adapterLabelByName(app, "B")
	if labelA == "" || labelB == "" {
		t.Fatalf("adapter labels missing: A=%q B=%q", labelA, labelB)
	}
	app.selectAdapterByLabel(labelA)
	if ad, ok := app.currentAdapterOK(); !ok || ad.Name != "A" {
		t.Fatalf("could not select A: %+v", ad)
	}
	app.adoptAdapter(app.currentAdapter())
	liveA := app.Form

	// Edit A: a static draft with an extra address and a DNS edit.
	app.Form.IP = "10.0.0.5"
	app.Form.Mask = "255.0.0.0"
	app.Form.DNS1 = "8.8.8.8"
	app.Adv.IPs = append(app.Adv.IPs, AddressRow{Value: "10.0.0.6", Mask: "255.0.0.0"})
	if app.draftChangeCount() == 0 {
		t.Fatal("editing A did not produce draft changes")
	}

	// Switch to B: B shows its own live settings and has no draft.
	app.selectAdapterByLabel(labelB)
	if app.Form.IP != "198.51.100.7" || app.Form.Mask != "255.255.255.0" || app.Form.DNS1 != "223.5.5.5" {
		t.Fatalf("B did not load its live values: %+v", app.Form)
	}
	if got := app.draftChangeCount(); got != 0 {
		t.Errorf("A's draft leaked into B: %d changes", got)
	}

	// Edit B's gateway only.
	app.Form.Gateway = "198.51.100.1"

	// Switch back to A: A's draft returns exactly as left.
	app.selectAdapterByLabel(labelA)
	if app.Form.IP != "10.0.0.5" || app.Form.Mask != "255.0.0.0" || app.Form.DNS1 != "8.8.8.8" {
		t.Errorf("A's draft was not restored: %+v", app.Form)
	}
	if len(app.Adv.IPs) != 2 || app.Adv.IPs[1].Value != "10.0.0.6" {
		t.Errorf("A's extra address row was not restored: %+v", app.Adv.IPs)
	}
	if app.Form.Gateway != liveA.Gateway {
		t.Errorf("B's gateway edit leaked into A: %+v", app.Form)
	}

	// Switch to B again: B's own gateway draft is still there.
	app.selectAdapterByLabel(labelB)
	if app.Form.Gateway != "198.51.100.1" {
		t.Errorf("B's draft was lost: %+v", app.Form)
	}
}

// TestWorkspaceDraftDiffRestoreSingleAndDiscardAll: the change count follows
// the fields that differ from live, a single item restores just that field,
// and discard-all reloads the whole real configuration.
func TestWorkspaceDraftDiffRestoreSingleAndDiscardAll(t *testing.T) {
	app := newLayoutApp(t)
	live := app.Form
	if got := app.draftChangeCount(); got != 0 {
		t.Fatalf("fresh app has %d draft changes, want 0", got)
	}
	app.Form.IP = "10.0.0.9"
	app.Form.Mask = "255.0.0.0"
	app.Form.DNS1 = "8.8.8.8"
	changes := app.draftChanges()
	if len(changes) != 3 {
		t.Fatalf("changes = %+v, want 3", changes)
	}
	labels := map[string]bool{}
	for _, ch := range changes {
		labels[ch.Label] = true
	}
	for _, want := range []string{"IP 地址", "子网掩码", "首选 DNS"} {
		if !labels[want] {
			t.Errorf("diff is missing %q: %+v", want, changes)
		}
	}

	// Restore only the IP item.
	if !app.restoreDraftField("ip") {
		t.Fatal("restoreDraftField(ip) returned false")
	}
	if app.Form.IP != live.IP {
		t.Errorf("IP was not restored: %q, want %q", app.Form.IP, live.IP)
	}
	if app.Form.Mask != "255.0.0.0" || app.Form.DNS1 != "8.8.8.8" {
		t.Errorf("other draft fields were changed by a single restore: %+v", app.Form)
	}
	if got := app.draftChangeCount(); got != 2 {
		t.Errorf("after restoring IP: %d changes, want 2", got)
	}

	// The main window shows the count; 重置 asks first, and confirming in the
	// dialog reloads live.
	tt := ui.NewTester(app.MainView, 1020, 900)
	if !tt.HasText("2 项待应用") {
		t.Errorf("main window does not show the change count: %v", tt.Texts())
	}
	tt.Scroll(200, 300, 0, 500)
	tt.Frame()
	if err := tt.Click("重置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !app.work.ResetOpen {
		t.Fatal("clicking 重置 did not open the confirmation dialog")
	}
	if !tt.HasText("重置草稿") || !tt.HasText("将以下网卡的草稿重置为当前生效值：") {
		t.Fatalf("reset confirmation is not shown: %v", tt.Texts())
	}
	if got := app.draftChangeCount(); got != 2 {
		t.Errorf("draft changed before confirming the reset: %d changes", got)
	}
	// AlertDialog 的最后一个按钮是默认按钮，回车确认“重置”。
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if app.work.ResetOpen {
		t.Error("reset confirmation stayed open after Enter")
	}
	if app.Form != live {
		t.Errorf("discard-all did not restore live: %+v vs %+v", app.Form, live)
	}
	if got := app.draftChangeCount(); got != 0 {
		t.Errorf("after discard-all: %d changes, want 0", got)
	}
}

// TestWorkspaceExternalRefreshProtectsDraft: an external sample refreshes
// the live truth and the untouched fields, but keeps fields the user edited
// and marks that the draft survived an external update. A post-write sample
// (overwriteForm) replaces the form and clears the draft.
func TestWorkspaceExternalRefreshProtectsDraft(t *testing.T) {
	app := headlessApp(t)
	app.adoptAdapter(app.currentAdapter())
	app.setStatus("就绪")
	app.Form.IP = "10.0.0.5" // only IP edited

	ad := appliedEth()
	ad.IPv4 = []string{"192.168.1.99"}
	ad.Gateways = []string{"192.168.1.254"}
	ad.DNS = []string{"1.1.1.1"}
	app.applyRefreshedData([]netcfg.Adapter{ad}, app.host, false)

	if app.Form.IP != "10.0.0.5" {
		t.Errorf("external refresh overwrote the uncommitted IP: %q", app.Form.IP)
	}
	if app.Form.Gateway != "192.168.1.254" || app.Form.DNS1 != "1.1.1.1" {
		t.Errorf("untouched fields did not follow the new live values: %+v", app.Form)
	}
	if app.currentAdapter().CurrentIP() != "192.168.1.99" {
		t.Errorf("live adapter did not refresh: %q", app.currentAdapter().CurrentIP())
	}
	if app.statusText() != "就绪" {
		t.Errorf("quiet refresh touched the status bar: %q", app.statusText())
	}
	if !app.draftExternalNote() {
		t.Error("the draft did not record that it survived an external update")
	}
	if got := app.draftChangeCount(); got != 1 {
		t.Errorf("changes = %d, want 1 (only the edited IP): %+v", got, app.draftChanges())
	}

	// A post-write/rollback sample replaces the submitted draft.
	app.applyRefreshedData([]netcfg.Adapter{ad}, app.host, true)
	if app.Form.IP != "192.168.1.99" || app.draftChangeCount() != 0 {
		t.Errorf("overwriteForm did not reload live and clear the draft: %+v (%d changes)", app.Form, app.draftChangeCount())
	}
	if app.draftExternalNote() {
		t.Error("external note stayed after the draft was replaced")
	}
}

// TestWorkspaceDraftExternalRefreshKeepsAllUntouchedOnRename: an adapter
// renamed while its draft has multiple edits keeps the draft and follows the
// new live values for everything not edited.
func TestWorkspaceDraftExternalRefreshKeepsAllUntouchedOnRename(t *testing.T) {
	app := headlessApp(t)
	app.adoptAdapter(app.currentAdapter())
	app.Form.IP = "10.0.0.5"
	app.Form.Mask = "255.0.0.0"
	app.Adv.DNS = []AddressRow{{Value: app.Form.DNS1}, {Value: app.Form.DNS2}, {Value: "9.9.9.9"}}

	renamed := appliedEth()
	renamed.Name = "以太网 2"
	renamed.IPv4 = []string{"192.168.1.88"}
	app.applyRefreshedData([]netcfg.Adapter{renamed}, app.host, false)
	if app.Form.IP != "10.0.0.5" || app.Form.Mask != "255.0.0.0" {
		t.Errorf("draft edits lost across rename: %+v", app.Form)
	}
	if len(app.Adv.DNS) != 3 || app.Adv.DNS[2].Value != "9.9.9.9" {
		t.Errorf("extra DNS draft lost across rename: %+v", app.Adv.DNS)
	}
	if !strings.Contains(app.currentAdapter().Name, "以太网 2") {
		t.Errorf("selection did not follow the rename by GUID: %q", app.currentAdapter().Name)
	}
}
