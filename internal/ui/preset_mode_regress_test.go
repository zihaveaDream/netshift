package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/store"
)

// headlessApp is an app built without New: no window, no adapter listing, the
// store in a temporary directory, one adapter installed.
func headlessApp(t *testing.T) *App {
	t.Helper()
	app := &App{store: store.New(t.TempDir()), loaded: true}
	useAdapters(app, []netcfg.Adapter{appliedEth()})
	return app
}

// TestAdvancedTablesStayStableAcrossSyncs: syncing the form into the advanced
// tables must be idempotent. Clearing both DNS fields leaves the rows beyond
// the form's two, and a request, a record and a second request built in a row
// all carry the same servers — the first sync used to compress the empty
// slots away, so the second one found nothing left to keep.
func TestAdvancedTablesStayStableAcrossSyncs(t *testing.T) {
	app := headlessApp(t)
	p := fullProfile("同步")
	app.Form.LoadFrom(p)
	app.loadAdvancedFromProfile(p)
	app.Form.DNS1, app.Form.DNS2 = "", ""
	first, err := app.request()
	if err != nil {
		t.Fatal(err)
	}
	next := app.buildFullProfile(p.Name, p.Location)
	last, err := app.request()
	if err != nil {
		t.Fatal(err)
	}
	want := p.DNS[2:]
	if !slices.Equal(first.DNS, want) || !slices.Equal(next.DNS, want) || !slices.Equal(last.DNS, want) {
		t.Errorf("DNS changed during synchronization: first=%v profile=%v last=%v want=%v", first.DNS, next.DNS, last.DNS, want)
	}
	// The advanced page shows the truth the request was built from: the two
	// form slots blank, the two extra rows in place.
	if len(app.Adv.DNS) != 4 || app.Adv.DNS[0].Value != "" || app.Adv.DNS[1].Value != "" || app.Adv.DNS[2].Value != want[0] {
		t.Errorf("advanced DNS rows = %+v", app.Adv.DNS)
	}
	// Commands built from the request apply exactly those servers.
	cmds, err := netcfg.Commands(first)
	if err != nil {
		t.Fatal(err)
	}
	if len(cmds) != len(first.IPv4)+len(want) || !strings.Contains(cmds[len(cmds)-1], want[1]) {
		t.Errorf("commands = %q, want %d address lines and the two extra servers", cmds, len(first.IPv4))
	}
}

// TestClearingOneSlotKeepsTheOthers: clearing only the primary or only the
// secondary DNS server, or the main address or the main gateway, keeps every
// other row — in the request, in the record and on the page.
func TestClearingOneSlotKeepsTheOthers(t *testing.T) {
	for _, tc := range []struct {
		name   string
		clear  func(*App)
		wantIP []string
		wantGW []model.Gateway
		wantDN []string
	}{
		{"only the primary dns", func(a *App) { a.Form.DNS1 = "" },
			[]string{"192.168.1.10", "10.20.30.40", "172.16.0.5"}, []model.Gateway{{Addr: "192.168.1.1", Metric: 10}, {Addr: "192.168.1.254", Metric: 20}}, []string{"114.114.114.114", "8.8.8.8", "1.1.1.1"}},
		{"only the secondary dns", func(a *App) { a.Form.DNS2 = "" },
			[]string{"192.168.1.10", "10.20.30.40", "172.16.0.5"}, []model.Gateway{{Addr: "192.168.1.1", Metric: 10}, {Addr: "192.168.1.254", Metric: 20}}, []string{"223.5.5.5", "8.8.8.8", "1.1.1.1"}},
		{"the main address", func(a *App) { a.Form.IP, a.Form.Mask = "", "" },
			[]string{"10.20.30.40", "172.16.0.5"}, []model.Gateway{{Addr: "192.168.1.1", Metric: 10}, {Addr: "192.168.1.254", Metric: 20}}, []string{"223.5.5.5", "114.114.114.114", "8.8.8.8", "1.1.1.1"}},
		{"the main gateway", func(a *App) { a.Form.Gateway = "" },
			[]string{"192.168.1.10", "10.20.30.40", "172.16.0.5"}, []model.Gateway{{Addr: "192.168.1.254", Metric: 20}}, []string{"223.5.5.5", "114.114.114.114", "8.8.8.8", "1.1.1.1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := headlessApp(t)
			p := fullProfile("槽位")
			app.Form.LoadFrom(p)
			app.loadAdvancedFromProfile(p)
			tc.clear(app)
			req, err := app.request()
			if err != nil {
				t.Fatal(err)
			}
			record := app.buildFullProfile(p.Name, p.Location)
			if !slices.Equal(req.IPv4, tc.wantIP) || !slices.Equal(req.Gateways, tc.wantGW) || !slices.Equal(req.DNS, tc.wantDN) {
				t.Errorf("request = ip %v gw %+v dns %v", req.IPv4, req.Gateways, req.DNS)
			}
			if !slices.Equal(record.IPv4, tc.wantIP) || !slices.Equal(record.Gateways, tc.wantGW) || !slices.Equal(record.DNS, tc.wantDN) {
				t.Errorf("record = ip %v gw %+v dns %v, want the request's", record.IPv4, record.Gateways, record.DNS)
			}
			again, _ := app.request()
			if !slices.Equal(again.DNS, req.DNS) || !slices.Equal(again.IPv4, req.IPv4) {
				t.Errorf("a second request differs: ip %v dns %v", again.IPv4, again.DNS)
			}
			if len(app.Adv.IPs) != 3 || len(app.Adv.GWs) != 2 || len(app.Adv.DNS) != 4 {
				t.Errorf("the page's rows shrank: %+v %+v %+v", app.Adv.IPs, app.Adv.GWs, app.Adv.DNS)
			}
		})
	}
}

// TestMetricChoiceSurvivesEditorAndMain: a profile's manual metric comes
// through the editor into the main window's advanced page and back into the
// request and the record as manual; a page that carries no choice is keep,
// the live reading of one adapter does not show for another, and a late
// answer for an earlier read or adapter is dropped.
func TestMetricChoiceSurvivesEditorAndMain(t *testing.T) {
	app := headlessApp(t)
	app.Adv.MetricAuto = true // the old boolean alone must not make the choice automatic
	p := fullProfile("接口跃点")
	p.InterfaceMetric = model.MetricSetting{Mode: model.ModeManual, Value: 56}
	app.loadIntoEditor(p)
	app.loadEditorIntoMain()
	if got := app.buildFullProfile(p.Name, p.Location).InterfaceMetric; got != p.InterfaceMetric {
		t.Errorf("manual metric lost: %+v", got)
	}
	if req, _ := app.request(); req.InterfaceMetric != p.InterfaceMetric {
		t.Errorf("request metric = %+v, want manual 56", req.InterfaceMetric)
	}
	if app.Adv.MetricMode != model.ModeManual || app.Adv.MetricAuto || app.Adv.MetricCustom != "56" {
		t.Errorf("advanced page = mode %q auto %v custom %q", app.Adv.MetricMode, app.Adv.MetricAuto, app.Adv.MetricCustom)
	}
	// A profile that carries no metric puts the page on keep.
	p.InterfaceMetric = model.MetricSetting{}
	app.loadIntoEditor(p)
	app.loadEditorIntoMain()
	if req, _ := app.request(); req.ResolveMetric() != model.ModeKeep || app.Adv.MetricMode != model.ModeKeep {
		t.Errorf("no metric in the profile: request %+v page %q", req.InterfaceMetric, app.Adv.MetricMode)
	}
	app.Adv.MetricRead = netcfg.InterfaceMetric{Read: true, Value: 56, Automatic: netcfg.No}
	app.loadAdvancedFromAdapter(netcfg.Adapter{Name: "B", Index: 23})
	if app.Adv.MetricRead.Read {
		t.Error("metric from previous adapter still shown")
	}
	app.loadAdvancedFromAdapter(netcfg.Adapter{Name: "C", Index: 24, InterfaceMetric: netcfg.InterfaceMetric{Read: true, Value: 3, Automatic: netcfg.Yes}})
	if !app.Adv.MetricRead.Read || app.Adv.MetricRead.Value != 3 {
		t.Errorf("a read metric on the adapter is not taken over: %+v", app.Adv.MetricRead)
	}
	// A stale answer is dropped: a later read, or another adapter.
	guid := app.currentAdapter().GUID
	app.Adv.MetricReadGen = 7
	if !app.metricReadCurrent(7, guid, app.currentAdapter().Index) {
		t.Error("the current read is not current")
	}
	app.Adv.MetricReadGen = 8
	if app.metricReadCurrent(7, guid, app.currentAdapter().Index) {
		t.Error("an answer for an earlier read passes")
	}
	app.Adv.MetricReadGen = 7
	if app.metricReadCurrent(7, "{other-guid}", app.currentAdapter().Index) || app.metricReadCurrent(7, guid, app.currentAdapter().Index+1) {
		t.Error("an answer for another adapter passes")
	}
}

// TestMigrationBackupIsMadeOverACommentNamingAKey: a pre-v0.2.0 file whose
// comment happens to name a mode key is still the old shape and gets its
// independent, verified backup on the first save in the new shape.
func TestMigrationBackupIsMadeOverACommentNamingAKey(t *testing.T) {
	dir := t.TempDir()
	s := store.New(dir)
	old := []byte("; AddressMode=auto\r\n[old]\r\nDHCP=1\r\n")
	if err := os.WriteFile(filepath.Join(dir, store.ProfileFile), old, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Save([]model.Profile{{Name: "new", DHCP: true, DNSMode: model.ModeAuto}}); err != nil {
		t.Fatal(err)
	}
	backups, err := filepath.Glob(filepath.Join(dir, "ip.dat.bak-migration-*"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("pre-migration backups=%d, err=%v", len(backups), err)
	}
	if back, err := os.ReadFile(backups[0]); err != nil || string(back) != string(old) {
		t.Errorf("backup = %q, %v, want the old bytes", back, err)
	}
	// A real key in the old file is the new shape: no backup.
	s2 := store.New(t.TempDir())
	if err := os.WriteFile(filepath.Join(s2.Dir, store.ProfileFile), []byte("[old]\nDHCP=1\nDNSMode=manual\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s2.Save([]model.Profile{{Name: "new", DHCP: true, DNSMode: model.ModeAuto}}); err != nil {
		t.Fatal(err)
	}
	if backups, _ := filepath.Glob(filepath.Join(s2.Dir, "ip.dat.bak-migration-*")); len(backups) != 0 {
		t.Errorf("a backup was made over a file already in the new shape: %v", backups)
	}
}

// TestPresetsListsEntryInViewByIdAtDefaultSize: with a full profile loaded,
// the 编辑高级列表 entry is inside the window at the presets window's default
// size (960x640) without scrolling, and so is 收起高级列表 once open; the main
// window at its default size shows the DNS choice and the apply button.
func TestPresetsListsEntryInViewByIdAtDefaultSize(t *testing.T) {
	app := headlessApp(t)
	p := fullProfile("多地址")
	app.Form.LoadFrom(p)
	app.loadAdvancedFromProfile(p)
	app.loadIntoEditor(p)
	tt := ui.NewTester(app.PresetsView, 960, 640)
	r, ok := tt.Find("编辑高级列表")
	if !ok {
		t.Fatalf("the entry is not in the frame: %v", tt.Texts())
	}
	if r.Y < 0 || r.Y+r.H > 640 || r.X+r.W > 960 {
		t.Errorf("the entry is outside the 960x640 window: %v", r)
	}
	if r.Y > 300 {
		t.Errorf("the entry sits at y=%v, far down the window", r.Y)
	}
	if err := tt.Click("编辑高级列表"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if r, ok := tt.Find("收起高级列表"); !ok || r.Y+r.H > 640 {
		t.Errorf("the collapse entry is not in view: %v %v", r, ok)
	}
	if !app.Pre.ListsOpen || !tt.HasText("接口跃点：") {
		t.Errorf("the lists did not open: %v", tt.Texts())
	}
	add := bounds(t, tt, "添加")
	footer := bounds(t, tt, "保存方案修改")
	if add.W < 24 || add.H < 24 || add.Y+add.H >= footer.Y {
		t.Errorf("展开高级列表后添加按钮必须在首屏完整可见：%+v，底栏 %+v", add, footer)
	}

	main := ui.NewTester(app.MainView, 1020, 620)
	for _, want := range []string{"IP 地址分配", "DNS 服务器", "自动获取", "手动设置", "保持不变", "预览变更"} {
		r, ok := main.Find(want)
		if !ok || r.Y+r.H > 620 {
			t.Errorf("main window: %q not in view at 1020x620 (ok=%v, %v)", want, ok, r)
		}
	}
}
