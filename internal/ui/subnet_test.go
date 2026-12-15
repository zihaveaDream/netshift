package ui

import (
	"errors"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/store"
)

func TestSubnetCalcLinkageMaskPrefixAndBoundaries(t *testing.T) {
	app := newTestApp(t)
	app.Sub.Prefix = 24
	app.Sub.IP = "192.168.1.10/26"
	app.recalcSubnet()
	if app.Sub.IP != "192.168.1.10" || app.Sub.Prefix != 26 || app.Sub.PrefixText != "26" ||
		app.Sub.MaskText != "255.255.255.192" || app.Sub.Err != "" {
		t.Fatalf("CIDR linkage = %+v", app.Sub)
	}
	if app.Sub.Info.Network != "192.168.1.0" || app.Sub.Info.Broadcast != "192.168.1.63" || app.Sub.Info.Hosts != 62 {
		t.Errorf("CIDR result = %+v", app.Sub.Info)
	}
	// Mask field edits refresh prefix and result.
	app.Sub.IP = "10.0.0.5"
	app.Sub.MaskText = "255.255.254.0"
	app.Sub.MaskEditing = true
	if !app.applySubnetMaskText() {
		t.Fatalf("apply mask failed: %q", app.Sub.Err)
	}
	if app.Sub.Prefix != 23 || app.Sub.PrefixText != "23" || app.Sub.MaskText != "255.255.254.0" ||
		app.Sub.Info.Network != "10.0.0.0" || app.Sub.Info.Broadcast != "10.0.1.255" {
		t.Errorf("mask linkage = %+v info=%+v", app.Sub, app.Sub.Info)
	}
	// Invalid mask keeps text, reports error and clears result.
	app.Sub.MaskText = "255.0.255.0"
	app.Sub.MaskEditing = true
	if app.applySubnetMaskText() || !strings.Contains(app.Sub.Err, "不连续") || app.Sub.Info.Network != "" {
		t.Errorf("invalid mask = err %q info %+v", app.Sub.Err, app.Sub.Info)
	}
	if app.Sub.MaskText != "255.0.255.0" {
		t.Errorf("invalid mask text overwritten: %q", app.Sub.MaskText)
	}
	// Invalid IP/CIDR reports errors without panicking.
	for _, bad := range []string{"192.168.1.999", "192.168.1.1/33", "192.168.1.1/255.0.255.0", ""} {
		app.Sub.IP = bad
		app.Sub.Prefix = 24
		app.recalcSubnet()
		if app.Sub.Err == "" || app.Sub.Info.Network != "" {
			t.Errorf("bad input %q accepted: err=%q info=%+v", bad, app.Sub.Err, app.Sub.Info)
		}
	}
	// Prefix boundaries and overflow.
	app.Sub.IP = "0.0.0.0"
	app.Sub.Prefix = 0
	app.Sub.PrefixText = "0"
	app.recalcSubnet()
	if app.Sub.Info.Network != "0.0.0.0" || app.Sub.Info.Broadcast != "255.255.255.255" ||
		app.Sub.Info.Total != 4294967296 || app.Sub.Info.Hosts != 4294967294 || !strings.Contains(app.Sub.Note, "/0") {
		t.Errorf("/0 = %+v note=%q", app.Sub.Info, app.Sub.Note)
	}
	app.Sub.IP = "255.255.255.255/32"
	app.recalcSubnet()
	if app.Sub.Info.Hosts != 1 || !strings.Contains(app.Sub.Note, "/32") || !strings.Contains(app.Sub.Note, "单主机") {
		t.Errorf("/32 = %+v note=%q", app.Sub.Info, app.Sub.Note)
	}
	app.Sub.IP = "192.168.1.10/31"
	app.recalcSubnet()
	if app.Sub.Info.Hosts != 2 || !strings.Contains(app.Sub.Note, "/31") || !strings.Contains(app.Sub.Note, "Windows") {
		t.Errorf("/31 = %+v note=%q", app.Sub.Info, app.Sub.Note)
	}
	// UI quick chips drive prefix, mask and note.
	app2 := newTestApp(t)
	app2.Sub.IP = "192.168.1.10"
	app2.Sub.Prefix = 24
	app2.recalcSubnet()
	tt := ui.NewTester(app2.SubnetView, 760, 1400)
	if err := tt.Click("/26"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app2.Sub.Prefix != 26 || app2.Sub.MaskText != "255.255.255.192" || !tt.HasText("192.168.1.63") {
		t.Errorf("quick prefix /26 = %+v texts=%v", app2.Sub, tt.Texts())
	}
	if err := tt.Click("/31"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app2.Sub.Prefix != 31 || !tt.HasText("按 Windows 语义") {
		t.Errorf("/31 UI note missing: %+v", app2.Sub)
	}
}

func TestSubnetApplyMaskPreservesMainModeAndOtherDraft(t *testing.T) {
	for _, mode := range []int{formAddressAuto, formAddressKeep, formAddressManual} {
		app := newTestApp(t)
		app.Form = Form{
			Mode: mode, IP: "10.1.2.3", Mask: "255.255.0.0", Gateway: "10.1.0.1",
			DNSMode: model.ModeManual, DNS1: "223.5.5.5", DNS2: "114.114.114.114",
			Computer: "PC-1", Workgroup: "WORKGROUP", MAC: "02-1A-2B-3C-4D-5E",
		}
		before := app.Form
		app.Sub.IP = "192.168.1.10"
		app.Sub.Prefix = 24
		app.recalcSubnet()
		tt := ui.NewTester(app.SubnetView, 760, 1400)
		if err := tt.Click("填入主界面掩码"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if app.Form.Mask != "255.255.255.0" {
			t.Errorf("mode %d: mask not filled: %q", mode, app.Form.Mask)
		}
		if app.Form.Mode != mode {
			t.Errorf("mode changed: got %d want %d", app.Form.Mode, mode)
		}
		app.Form.Mask = before.Mask
		if app.Form != before {
			t.Errorf("apply mask touched unrelated draft fields: %+v vs %+v", app.Form, before)
		}
		if !strings.Contains(app.statusText(), "保留当前地址模式") {
			t.Errorf("status = %q", app.statusText())
		}
	}
}

func TestSubnetRelationSplitRangeAndRecentRecords(t *testing.T) {
	app := newTestApp(t)
	app.Sub.IP = "192.168.1.10/24"
	app.recalcSubnet()
	app.Sub.PairA = "192.168.1.0/25"
	app.Sub.PairB = "192.168.1.128/25"
	tt := ui.NewTester(app.SubnetView, 760, 1800)
	if !tt.HasText("相邻：可合并为 192.168.1.0/24") {
		t.Errorf("adjacent relation missing: %v", tt.Texts())
	}
	if err := tt.Click("合并结果填入 A"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Sub.PairA != "192.168.1.0/24" || app.Sub.PairB != "" {
		t.Errorf("merge into A = %q / %q", app.Sub.PairA, app.Sub.PairB)
	}
	app.Sub.PairA = "192.168.1.0/25"
	app.Sub.PairB = "192.168.1.128/25"
	tt.Frame()
	if err := tt.Click("记录关系"); err != nil {
		t.Fatal(err)
	}
	if len(app.Sub.Recent) != 1 || app.Sub.Recent[0].Kind != "relation" ||
		app.Sub.Recent[0].IP != "192.168.1.0/25" || app.Sub.Recent[0].Extra != "192.168.1.128/25" {
		t.Fatalf("recent relation = %+v", app.Sub.Recent)
	}
	// Overlap / containment / disjoint descriptions.
	app.Sub.PairA, app.Sub.PairB = "192.168.1.0/24", "192.168.1.64/26"
	tt.Frame()
	if !tt.HasText("包含：A（192.168.1.0/24）包含 B（192.168.1.64/26）") {
		t.Errorf("contains text missing: %v", tt.Texts())
	}
	app.Sub.PairA, app.Sub.PairB = "192.168.1.0/25", "10.0.0.0/8"
	tt.Frame()
	if !tt.HasText("不相邻且不重叠") {
		t.Errorf("disjoint text missing: %v", tt.Texts())
	}
	// Split valid, invalid and huge bounded error.
	app.Sub.SplitPrefixText = "26"
	if err := tt.Click("拆分网段"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(app.Sub.SplitResults) != 4 || app.Sub.SplitErr != "" || !strings.Contains(app.Sub.SplitNote, "4 个 /26") {
		t.Errorf("split = %+v err=%q note=%q", app.Sub.SplitResults, app.Sub.SplitErr, app.Sub.SplitNote)
	}
	app.Sub.SplitPrefixText = "abc"
	if app.subnetSplit() || app.Sub.SplitErr == "" || len(app.Sub.SplitResults) != 0 {
		t.Errorf("invalid split = %+v err=%q", app.Sub.SplitResults, app.Sub.SplitErr)
	}
	app.Sub.IP = "0.0.0.0/0"
	app.recalcSubnet()
	app.Sub.SplitPrefixText = "32"
	tt.Frame()
	if err := tt.Click("拆分网段"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Sub.SplitErr == "" || !strings.Contains(app.Sub.SplitErr, "4294967296") || !strings.Contains(app.Sub.SplitErr, "上限") {
		t.Errorf("huge split error = %q", app.Sub.SplitErr)
	}
	// Range conversion valid and invalid.
	app.Sub.RangeStart, app.Sub.RangeEnd = "10.0.0.1", "10.0.0.6"
	if err := tt.Click("转换为 CIDR"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	want := []string{"10.0.0.1/32", "10.0.0.2/31", "10.0.0.4/31", "10.0.0.6/32"}
	if app.Sub.RangeErr != "" || strings.Join(app.Sub.RangeCIDRs, ",") != strings.Join(want, ",") {
		t.Errorf("range = %v err=%q", app.Sub.RangeCIDRs, app.Sub.RangeErr)
	}
	app.Sub.RangeStart, app.Sub.RangeEnd = "10.0.0.9", "10.0.0.1"
	if app.subnetConvertRange() || app.Sub.RangeErr == "" || len(app.Sub.RangeCIDRs) != 0 {
		t.Errorf("bad range = %v err=%q", app.Sub.RangeCIDRs, app.Sub.RangeErr)
	}
	// Recent records persisted and bounded through the store namespace.
	loaded, err := app.store.LoadSubnetPrefs()
	if err != nil || len(loaded.Recent) < 3 {
		t.Fatalf("stored recent = %+v, %v", loaded, err)
	}
	if loaded.Recent[0].Kind != "range" || loaded.Recent[1].Kind != "split" {
		t.Errorf("recent order = %+v", loaded.Recent[:3])
	}
	if !tt.HasText("最近记录") || !tt.HasText("拆分 192.168.1.0/24 → /26") {
		t.Errorf("recent panel texts missing: %v", tt.Texts())
	}
	// Load a recent range record back into inputs and recompute.
	for _, rec := range app.Sub.Recent {
		if rec.Kind == "range" && rec.IP == "10.0.0.1" {
			app.Sub.RangeStart, app.Sub.RangeEnd = "", ""
			app.subnetUseRecent(rec)
			break
		}
	}
	if app.Sub.RangeStart != "10.0.0.1" || app.Sub.RangeEnd != "10.0.0.6" || len(app.Sub.RangeCIDRs) != 4 {
		t.Errorf("recent range reload = %q..%q %v", app.Sub.RangeStart, app.Sub.RangeEnd, app.Sub.RangeCIDRs)
	}
	if !app.clearSubnetRecent() {
		t.Fatal("clear recent failed")
	}
	if loaded, _ := app.store.LoadSubnetPrefs(); len(loaded.Recent) != 0 {
		t.Errorf("clear did not persist: %+v", loaded)
	}
}

func TestSubnetRecentFailureProtectionAndLoadError(t *testing.T) {
	app := newTestApp(t)
	app.Sub.RecentLoaded = false
	app.Sub.RecentLoad = func() (store.SubnetPrefs, error) {
		return store.SubnetPrefs{}, errors.New("模拟读取失败")
	}
	tt := ui.NewTester(app.SubnetView, 760, 1200)
	if !strings.Contains(app.Sub.RecentErr, "模拟读取失败") {
		t.Fatalf("recent load err = %q", app.Sub.RecentErr)
	}
	if !tt.HasText("最近记录读取/保存异常：模拟读取失败") {
		t.Errorf("load error note missing: %v", tt.Texts())
	}
	// Calculator still works with built-in math after recent load failure.
	app.Sub.IP = "192.168.1.10/24"
	app.recalcSubnet()
	if app.Sub.Info.Network != "192.168.1.0" {
		t.Errorf("calculator blocked by recent load error: %+v", app.Sub.Info)
	}

	app2 := newTestApp(t)
	app2.Sub.RecentLoaded = true
	old := []store.SubnetRecent{{Kind: "calc", IP: "10.0.0.1", Prefix: 24, Summary: "旧记录"}}
	app2.Sub.Recent = append([]store.SubnetRecent(nil), old...)
	app2.Sub.RecentSave = func(store.SubnetPrefs) error { return errors.New("模拟写入失败") }
	app2.Sub.IP = "192.168.1.10/24"
	app2.recalcSubnet()
	if app2.subnetRecordCalc() {
		t.Fatal("record succeeded despite save failure")
	}
	if len(app2.Sub.Recent) != 1 || app2.Sub.Recent[0] != old[0] {
		t.Errorf("failed save changed memory recent: %+v", app2.Sub.Recent)
	}
	if !strings.Contains(app2.Sub.RecentErr, "模拟写入失败") || !strings.Contains(app2.statusText(), "保存失败") {
		t.Errorf("save failure reporting: err=%q status=%q", app2.Sub.RecentErr, app2.statusText())
	}
	// Split/range result remains usable even when recording fails, with warning.
	app2.Sub.SplitPrefixText = "26"
	if !app2.subnetSplit() || len(app2.Sub.SplitResults) != 4 {
		t.Errorf("split result lost on recent failure: %+v err=%q", app2.Sub.SplitResults, app2.Sub.SplitErr)
	}
	if !strings.Contains(app2.statusText(), "最近记录保存失败") {
		t.Errorf("split warning status = %q", app2.statusText())
	}
}

func TestSubnetLayoutSmallWindowAndLargeFont(t *testing.T) {
	resetAppearanceForTest(t)
	applyAppearanceTokens(model.AppearanceSettings{FontScale: model.AppearanceFontScaleLarge, Density: model.AppearanceDensityCompact}, false, false)
	app := newTestApp(t)
	app.Sub.IP = "192.168.1.10/24"
	app.recalcSubnet()
	app.Sub.MemberIP = "192.168.1.200"
	app.Sub.CompareIP = "192.168.1.128/25"
	app.Sub.PairA = "192.168.1.0/25"
	app.Sub.PairB = "192.168.1.128/25"
	app.Sub.SplitPrefixText = "26"
	app.subnetSplit()
	app.Sub.RangeStart, app.Sub.RangeEnd = "10.0.0.1", "10.0.0.6"
	app.subnetConvertRange()
	for _, width := range []int{460, 620, 680} {
		tt := ui.NewTester(app.SubnetView, width, 1000)
		for _, label := range []string{
			"IP / CIDR：", "子网掩码：", "计算结果", "拆分网段", "转换为 CIDR", "记录当前计算",
			"填入主界面掩码", "复制主机范围", "退出到主界面",
		} {
			r := bounds(t, tt, label)
			if r.X < 0 || r.X+r.W > float32(width) {
				t.Errorf("w%d %s overflow: %+v", width, label, r)
			}
		}
	}
	// /31 and /32 explanations are visible.
	app.Sub.IP = "192.168.1.10/32"
	app.recalcSubnet()
	tt := ui.NewTester(app.SubnetView, 620, 900)
	if !tt.HasText("前缀 /32：单主机地址") {
		t.Errorf("/32 note missing: %v", tt.Texts())
	}
	app.Sub.IP = "192.168.1.10/31"
	app.recalcSubnet()
	tt.Frame()
	if !tt.HasText("前缀 /31：点对点链路地址") {
		t.Errorf("/31 note missing: %v", tt.Texts())
	}
}
