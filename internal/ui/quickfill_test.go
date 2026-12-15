package ui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/store"
)

func quickFillTestApp(t *testing.T) *App {
	t.Helper()
	app := newLayoutApp(t)
	app.Form.Mode = formAddressManual
	app.Form.DNSMode = model.ModeManual
	app.Form.IP = "10.0.0.5"
	app.Form.Mask = "255.255.0.0"
	app.Form.Gateway = "10.0.0.1"
	app.Form.DNS1 = "223.5.5.5"
	app.Form.DNS2 = "114.114.114.114"
	return app
}

func TestQuickFillManageAddEditDeleteValidationAndPersistence(t *testing.T) {
	app := quickFillTestApp(t)
	// Seed other settings to verify quick_fill writes preserve them.
	if err := app.store.SaveSettings(model.Settings{
		FavoriteAdapters: []string{"GUID-1"},
		Appearance:       &model.AppearanceSettings{Theme: model.AppearanceThemeDark},
	}); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(app.QuickFillView, 680, 900)
	app.work.Quick.MaskInput = "/26"
	if err := tt.Click("添加掩码"); err != nil {
		t.Fatalf("click add mask: %v", err)
	}
	loaded, err := app.store.LoadQuickFill()
	if err != nil || len(loaded.CustomMasks) != 1 || loaded.CustomMasks[0] != "255.255.255.192" {
		t.Fatalf("saved custom masks = %+v, %v", loaded.CustomMasks, err)
	}
	if app.work.Quick.Prefs.CustomMasks[0] != "255.255.255.192" || app.work.Quick.MaskInput != "" {
		t.Errorf("in-memory mask state = %+v input=%q", app.work.Quick.Prefs, app.work.Quick.MaskInput)
	}
	// Duplicate and invalid masks are rejected without changing disk or memory.
	app.work.Quick.MaskInput = "255.255.255.192"
	if app.quickFillAddMask() {
		t.Error("duplicate mask accepted")
	}
	if !strings.Contains(app.work.Quick.MaskErr, "已在自定义") {
		t.Errorf("duplicate mask error = %q", app.work.Quick.MaskErr)
	}
	app.work.Quick.MaskInput = "255.0.255.0"
	if app.quickFillAddMask() {
		t.Error("non-contiguous mask accepted")
	}
	if app.work.Quick.MaskErr == "" {
		t.Error("invalid mask error missing")
	}
	// Edit the existing custom mask in place.
	app.quickFillEditMask("255.255.255.192")
	app.work.Quick.MaskInput = "/27"
	if !app.quickFillAddMask() || app.work.Quick.MaskEditing != "" {
		t.Fatalf("edit mask failed: err=%q prefs=%+v", app.work.Quick.MaskErr, app.work.Quick.Prefs)
	}
	loaded, _ = app.store.LoadQuickFill()
	if len(loaded.CustomMasks) != 1 || loaded.CustomMasks[0] != "255.255.255.224" {
		t.Errorf("edited mask = %+v", loaded.CustomMasks)
	}
	// Custom DNS group validation, dedupe, add, edit and delete.
	app.work.Quick.DNSInput = "223.5.5.5, 223.5.5.5"
	if !app.quickFillAddDNS() {
		t.Fatalf("add dns: %q", app.work.Quick.DNSErr)
	}
	loaded, _ = app.store.LoadQuickFill()
	if len(loaded.CustomDNS) != 1 || loaded.CustomDNS[0] != "223.5.5.5" {
		t.Errorf("deduped custom dns = %+v", loaded.CustomDNS)
	}
	app.work.Quick.DNSInput = "999.1.1.1"
	if app.quickFillAddDNS() || app.work.Quick.DNSErr == "" {
		t.Errorf("invalid dns accepted: err=%q", app.work.Quick.DNSErr)
	}
	app.work.Quick.DNSInput = "223.5.5.5"
	if app.quickFillAddDNS() {
		t.Error("duplicate dns accepted")
	}
	app.quickFillEditDNS("223.5.5.5")
	app.work.Quick.DNSInput = "1.1.1.1, 1.0.0.1"
	if !app.quickFillAddDNS() {
		t.Fatalf("edit dns: %q", app.work.Quick.DNSErr)
	}
	loaded, _ = app.store.LoadQuickFill()
	if len(loaded.CustomDNS) != 1 || loaded.CustomDNS[0] != "1.1.1.1,1.0.0.1" {
		t.Errorf("edited dns = %+v", loaded.CustomDNS)
	}
	// Delete via UI button and verify list empties on disk.
	tt.Frame()
	if err := tt.Click("删除"); err != nil {
		t.Fatalf("click delete: %v", err)
	}
	loaded, _ = app.store.LoadQuickFill()
	if len(loaded.CustomMasks) != 0 {
		t.Errorf("delete mask did not persist: %+v", loaded.CustomMasks)
	}
	// Other settings survive every quick_fill write.
	doc, err := app.store.LoadSettings()
	if err != nil || !doc.IsFavorite("GUID-1") || doc.AppearanceValue().EffectiveTheme() != model.AppearanceThemeDark {
		t.Errorf("other settings lost after quick_fill writes: %+v, %v", doc, err)
	}
}

func TestQuickFillBoundsAndRecentRecords(t *testing.T) {
	app := quickFillTestApp(t)
	for i := 0; i < store.QuickFillMaxCustom; i++ {
		app.work.Quick.Loaded = true
		app.work.Quick.MaskInput = "/" + itoaTest(20+i) // /20../27 all distinct
		if !app.quickFillAddMask() {
			t.Fatalf("add mask %d: %q", i, app.work.Quick.MaskErr)
		}
	}
	app.work.Quick.MaskInput = "/28"
	if app.quickFillAddMask() {
		t.Error("custom mask bound not enforced")
	}
	if len(app.work.Quick.Prefs.CustomMasks) != store.QuickFillMaxCustom {
		t.Errorf("custom mask count = %d", len(app.work.Quick.Prefs.CustomMasks))
	}
	// Recent masks are deduped, newest first, bounded.
	for i := 0; i < store.QuickFillMaxRecent+4; i++ {
		if !app.quickFillUsesMask(model.PrefixMask(2 + i)) {
			t.Fatalf("use mask %d failed", i)
		}
	}
	if len(app.work.Quick.Prefs.RecentMasks) != store.QuickFillMaxRecent {
		t.Errorf("recent masks count = %d", len(app.work.Quick.Prefs.RecentMasks))
	}
	if app.work.Quick.Prefs.RecentMasks[0] != model.PrefixMask(11) {
		t.Errorf("recent masks order = %v", app.work.Quick.Prefs.RecentMasks)
	}
	if !app.quickFillUsesMask(model.PrefixMask(11)) {
		t.Fatal("reuse mask failed")
	}
	if len(app.work.Quick.Prefs.RecentMasks) != store.QuickFillMaxRecent || app.work.Quick.Prefs.RecentMasks[0] != model.PrefixMask(11) {
		t.Errorf("recent mask dedupe failed: %v", app.work.Quick.Prefs.RecentMasks)
	}
	// Recent DNS records full groups and dedupes.
	for _, e := range []string{"1.1.1.1", "8.8.8.8,8.8.4.4", "1.1.1.1"} {
		if !app.quickFillUsesDNS(e) {
			t.Fatalf("use dns %q failed", e)
		}
	}
	if len(app.work.Quick.Prefs.RecentDNS) != 2 || app.work.Quick.Prefs.RecentDNS[0] != "1.1.1.1" {
		t.Errorf("recent DNS = %v", app.work.Quick.Prefs.RecentDNS)
	}
	loaded, _ := app.store.LoadQuickFill()
	if len(loaded.RecentDNS) != 2 || len(loaded.RecentMasks) != store.QuickFillMaxRecent {
		t.Errorf("recent persisted = %+v", loaded)
	}
}

func itoaTest(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func TestQuickFillDisabledByExplicitModesAndNeverWritesSystem(t *testing.T) {
	app := quickFillTestApp(t)
	app.work.Quick.Loaded = true
	app.work.Quick.Prefs = store.QuickFillPrefs{
		CustomMasks: []string{"255.255.255.192"},
		CustomDNS:   []string{"9.9.9.9"},
	}
	f := &fakeSystem{}
	f.install(t, app, app.currentAdapter())
	// Manual modes: custom chips fill only their related form fields.
	before := app.Form
	if !app.quickFillUsesMask("255.255.255.192") {
		t.Fatal("custom mask fill failed in manual mode")
	}
	if app.Form.Mask != "255.255.255.192" || app.Form.IP != before.IP || app.Form.Gateway != before.Gateway ||
		app.Form.DNS1 != before.DNS1 || app.Form.DNS2 != before.DNS2 {
		t.Errorf("mask fill touched unrelated fields: %+v", app.Form)
	}
	if !app.quickFillUsesDNS("9.9.9.9") {
		t.Fatal("custom DNS fill failed in manual mode")
	}
	if app.Form.DNS1 != "9.9.9.9" || app.Form.DNS2 != "" || app.Form.IP != before.IP ||
		app.Form.Mask != "255.255.255.192" || app.Form.Gateway != before.Gateway {
		t.Errorf("DNS fill touched unrelated fields: %+v", app.Form)
	}
	// Explicit non-manual modes disable both built-in and custom chips.
	app.Form.Mode = formAddressAuto
	app.Form.Mask = "255.255.255.0"
	if app.quickFillUsesMask("255.255.255.192") {
		t.Error("mask quick fill ran in automatic address mode")
	}
	if app.Form.Mask != "255.255.255.0" || !strings.Contains(app.statusText(), "掩码快填已禁用") {
		t.Errorf("auto address guard: mask=%q status=%q", app.Form.Mask, app.statusText())
	}
	app.Form.Mode = formAddressManual
	app.Form.DNSMode = model.ModeKeep
	app.Form.DNS1 = "223.5.5.5"
	if app.quickFillUsesDNS("9.9.9.9") {
		t.Error("DNS quick fill ran in keep DNS mode")
	}
	if app.Form.DNS1 != "223.5.5.5" || !strings.Contains(app.statusText(), "DNS 快填已禁用") {
		t.Errorf("keep DNS guard: dns=%q status=%q", app.Form.DNS1, app.statusText())
	}
	// UI chips are disabled in the rendered view too: clicking does nothing.
	app.Form.DNSMode = model.ModeAuto
	tt := ui.NewTester(app.MainView, 1020, 900)
	tt.Scroll(900, 300, 0, 300)
	tt.Frame()
	_ = tt.Click("9.9.9.9")
	tt.Frame()
	if app.Form.DNS1 != "223.5.5.5" {
		t.Errorf("disabled DNS chip changed the form: %q", app.Form.DNS1)
	}
	if len(f.writes) != 0 {
		t.Errorf("quick fill wrote to the system: %+v", f.writes)
	}
}

func TestQuickFillGroupCopyRoundTripsThroughSmartPaste(t *testing.T) {
	app := quickFillTestApp(t)
	app.Form.IP, app.Form.Mask = "10.0.0.5", "255.255.0.0"
	app.Form.Gateway = "10.0.0.1"
	app.Form.DNS1, app.Form.DNS2 = "223.5.5.5", "114.114.114.114"
	app.Adv.IPs = []AddressRow{{Value: "10.0.0.5", Mask: "255.255.0.0"}, {Value: "10.0.1.5", Mask: "255.255.255.0"}}
	app.Adv.GWs = []AddressRow{{Value: "10.0.0.1"}, {Value: "10.0.0.254"}}
	app.Adv.DNS = []AddressRow{{Value: "223.5.5.5"}, {Value: "114.114.114.114"}, {Value: "8.8.8.8"}, {Value: "1.1.1.1"}}
	tt := ui.NewTester(app.MainView, 1020, 900)
	tt.Scroll(760, 300, 0, 900)
	tt.Frame()
	changeLabel := "与当前配置一致"
	if n := app.draftChangeCount(); n > 0 {
		changeLabel = fmt.Sprintf("%d 项待应用", n)
	}
	if err := tt.Click(changeLabel); err != nil {
		t.Fatalf("open draft diff via %s: %v", changeLabel, err)
	}
	tt.Frame()
	if err := tt.Click("整组复制"); err != nil {
		t.Fatalf("click 整组复制: %v", err)
	}
	copied := tt.Clipboard()
	if !strings.Contains(copied, "10.0.0.5/255.255.0.0") || !strings.Contains(copied, "10.0.1.5/255.255.255.0") ||
		!strings.Contains(copied, "10.0.0.254") || !strings.Contains(copied, "8.8.8.8") || !strings.Contains(copied, "1.1.1.1") {
		t.Fatalf("copied group missing fields: %q", copied)
	}
	// Clear the draft and let smart paste refill it exactly.
	app.Form = Form{Mode: formAddressAuto, DNSMode: model.ModeAuto}
	app.Adv.IPs, app.Adv.GWs, app.Adv.DNS = nil, nil, nil
	app.openSmartPasteWith(copied)
	res := app.paste.Parsed
	if !res.Valid() || len(res.Errors) > 0 {
		t.Fatalf("copied group did not parse cleanly: %+v", res)
	}
	if !app.applyPastePreview() {
		t.Fatal("paste preview not applied")
	}
	if app.Form.IP != "10.0.0.5" || app.Form.Mask != "255.255.0.0" || app.Form.Gateway != "10.0.0.1" ||
		app.Form.DNS1 != "223.5.5.5" || app.Form.DNS2 != "114.114.114.114" ||
		app.Form.Mode != formAddressManual || app.Form.DNSMode != model.ModeManual {
		t.Errorf("round-trip form = %+v", app.Form)
	}
	if len(app.Adv.IPs) != 2 || app.Adv.IPs[1].Value != "10.0.1.5" || app.Adv.IPs[1].Mask != "255.255.255.0" {
		t.Errorf("round-trip extra IPs = %+v", app.Adv.IPs)
	}
	if len(app.Adv.GWs) != 2 || app.Adv.GWs[1].Value != "10.0.0.254" {
		t.Errorf("round-trip gateways = %+v", app.Adv.GWs)
	}
	if len(app.Adv.DNS) != 4 || app.Adv.DNS[2].Value != "8.8.8.8" || app.Adv.DNS[3].Value != "1.1.1.1" {
		t.Errorf("round-trip DNS rows = %+v", app.Adv.DNS)
	}
	// Separate multi-mask lines also pair with multi-address lines.
	parsed := parseSmartPaste("IPv4：10.0.0.5, 10.0.1.5\n掩码：255.255.0.0, 255.255.255.0\n网关：10.0.0.1, 10.0.0.254\nDNS：223.5.5.5, 114.114.114.114, 8.8.8.8")
	if len(parsed.Errors) != 0 || parsed.IP != "10.0.0.5" || parsed.Mask != "255.255.0.0" ||
		len(parsed.ExtraIPs) != 1 || parsed.ExtraIPs[0].Mask != "255.255.255.0" ||
		parsed.Gateway != "10.0.0.1" || len(parsed.ExtraGateways) != 1 || len(parsed.AllDNS()) != 3 {
		t.Errorf("multi-mask parse = %+v", parsed)
	}
}

func TestQuickFillLoadAndSaveFailureProtection(t *testing.T) {
	app := quickFillTestApp(t)
	app.work.Quick.Loaded = false
	app.work.Quick.Load = func() (store.QuickFillPrefs, error) {
		return store.QuickFillPrefs{}, errors.New("模拟读取失败")
	}
	tt := ui.NewTester(app.QuickFillView, 680, 900)
	if !strings.Contains(app.work.Quick.Err, "模拟读取失败") {
		t.Fatalf("load error not recorded: %q", app.work.Quick.Err)
	}
	if !tt.HasText("快填偏好读取/保存异常：模拟读取失败") {
		t.Errorf("load error not shown in manager: %v", tt.Texts())
	}
	// Built-in chips still work even when the preferences failed to load.
	if !app.quickFillUsesMask("255.255.255.0") {
		t.Error("built-in mask chip blocked by load error")
	}

	app2 := quickFillTestApp(t)
	app2.work.Quick.Loaded = true
	initial := store.QuickFillPrefs{CustomMasks: []string{"255.255.255.192"}}
	app2.work.Quick.Prefs = initial.Clone()
	app2.work.Quick.Save = func(store.QuickFillPrefs) error { return errors.New("磁盘写入失败") }
	app2.work.Quick.MaskInput = "/27"
	if app2.quickFillAddMask() {
		t.Fatal("add succeeded despite save failure")
	}
	if len(app2.work.Quick.Prefs.CustomMasks) != 1 || app2.work.Quick.Prefs.CustomMasks[0] != "255.255.255.192" {
		t.Errorf("memory changed after failed save: %+v", app2.work.Quick.Prefs)
	}
	if !strings.Contains(app2.statusText(), "快填偏好保存失败") || !strings.Contains(app2.work.Quick.Err, "磁盘写入失败") {
		t.Errorf("save failure not reported: status=%q err=%q", app2.statusText(), app2.work.Quick.Err)
	}
	// Selecting a quick fill still fills the draft, but keeps the previous
	// recent list when saving the recent record fails.
	app2.Form.Mode = formAddressManual
	app2.Form.Mask = "255.255.255.0"
	if !app2.quickFillUsesMask("255.255.255.192") {
		t.Error("mask fill blocked by recent save failure")
	}
	if app2.Form.Mask != "255.255.255.192" || len(app2.work.Quick.Prefs.RecentMasks) != 0 {
		t.Errorf("failed recent save state: mask=%q prefs=%+v", app2.Form.Mask, app2.work.Quick.Prefs)
	}
	if !strings.Contains(app2.statusText(), "最近使用保存失败") {
		t.Errorf("recent save warning missing: %q", app2.statusText())
	}
}

func TestQuickFillLayoutAtNarrowWidthsAndLargeFont(t *testing.T) {
	resetAppearanceForTest(t)
	applyAppearanceTokens(model.AppearanceSettings{FontScale: model.AppearanceFontScaleLarge, Density: model.AppearanceDensityCompact}, false, false)
	app := quickFillTestApp(t)
	app.work.Quick.Loaded = true
	app.work.Quick.Prefs = store.QuickFillPrefs{
		CustomMasks: []string{"255.255.255.192", "255.255.255.224", "255.255.255.240"},
		CustomDNS:   []string{"1.1.1.1", "9.9.9.9,9.9.9.10"},
		RecentMasks: []string{"255.255.255.248"},
		RecentDNS:   []string{"8.8.8.8,8.8.4.4"},
	}
	for _, width := range []int{680, 780, 1020} {
		tt := ui.NewTester(app.MainView, width, 900)
		for _, label := range []string{"掩码快填", "/24", "管理掩码快填", "DNS 快填", "阿里 DNS", "管理 DNS 快填"} {
			r := bounds(t, tt, label)
			if r.X < 0 || r.X+r.W > float32(width) {
				t.Errorf("w%d %s overflow: %+v", width, label, r)
			}
		}
		maskRow := bounds(t, tt, "掩码快填")
		dnsRow := bounds(t, tt, "DNS 快填")
		if dnsRow.Y <= maskRow.Y {
			t.Errorf("w%d 掩码与 DNS 快填未分成独立两行: mask=%+v dns=%+v", width, maskRow, dnsRow)
		}
		if !strings.Contains(strings.Join(tt.Texts(), " "), "更多 (") {
			t.Errorf("w%d 快填超出可见数量时缺少更多入口: %v", width, tt.Texts())
		}
	}
	app2 := quickFillTestApp(t)
	app2.work.Quick.Loaded = true
	app2.work.Quick.Prefs = store.QuickFillPrefs{CustomMasks: []string{"255.255.255.192"}, CustomDNS: []string{"1.1.1.1,1.0.0.1"}}
	tt := ui.NewTester(app2.QuickFillView, 680, 900)
	for _, label := range []string{"添加掩码", "添加 DNS", "清空最近掩码", "清空最近 DNS", "关闭"} {
		r := bounds(t, tt, label)
		if r.X < 0 || r.X+r.W > 680 {
			t.Errorf("manager %s overflow: %+v", label, r)
		}
	}
}
