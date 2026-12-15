package ui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"netshift/internal/hostsys"
	"netshift/internal/locale"
	"netshift/internal/netcfg"
)

// ndTestView 只渲染设备弹窗，避免主窗口同名文本干扰按标签点击。
func ndTestView(a *App) func(c *ui.Context) {
	return func(c *ui.Context) { a.networkDeviceDialogs(c) }
}

func ndChinese(t *testing.T) {
	t.Helper()
	resetLocaleForTest(t)
}

func TestNetworkDeviceAdaptersDialogSwitchesAndCleans(t *testing.T) {
	ndChinese(t)
	app := headlessApp(t)
	a := appliedEth()
	a.Name, a.GUID = "A", "NIC-A"
	b := appliedEth()
	b.Name, b.GUID = "B", "NIC-B"
	b.IPv4 = []string{"198.51.100.7"}
	b.Masks = []string{"255.255.255.0"}
	b.Category = netcfg.CategoryWiFi
	b.IfType = 71
	useAdapters(app, []netcfg.Adapter{a, b})
	app.adoptAdapter(app.currentAdapter())

	target := "A"
	if app.currentAdapter().Name == "A" {
		target = "B"
	}
	app.work.AdaptersOpen = true
	tt := ui.NewTester(ndTestView(app), 1020, 620)
	if !tt.HasText("选择网卡") || !tt.HasText("以太网") {
		t.Fatalf("adapters dialog missing labels: %v", tt.Texts())
	}
	for _, name := range []string{"A", "B"} {
		if !tt.HasText(name) {
			t.Errorf("adapter %q missing from dialog: %v", name, tt.Texts())
		}
	}
	if err := tt.Click("切换"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.currentAdapter().Name != target {
		t.Errorf("selected adapter = %q, want %q", app.currentAdapter().Name, target)
	}
	if app.work.AdaptersOpen {
		t.Error("adapters dialog stayed open after switching")
	}
	if app.work.Devices.adaptersSeen || app.work.Devices.adaptersScroll.Y != 0 {
		t.Errorf("adapters state was not cleaned: %+v", app.work.Devices)
	}
}

func TestNetworkDeviceAdaptersHeightAndScroll(t *testing.T) {
	ndChinese(t)
	for _, n := range []int{2, 12} {
		app := headlessApp(t)
		list := make([]netcfg.Adapter, n)
		for i := range list {
			list[i] = appliedEth()
			list[i].Name = fmt.Sprintf("有线网卡 %02d", i)
			list[i].GUID = fmt.Sprintf("NIC-%02d", i)
		}
		useAdapters(app, list)
		app.work.AdaptersOpen = true
		tt := ui.NewTester(ndTestView(app), 1020, 620)
		last := list[n-1].Name
		cancel := bounds(t, tt, "取消")
		if n == 2 {
			if r := bounds(t, tt, last); cancel.Y-r.Y > 170 {
				t.Fatalf("网卡较少时对话框留白过大：%+v %+v", r, cancel)
			}
			continue
		}
		before := bounds(t, tt, last)
		tt.Scroll(500, 310, 0, 1400)
		tt.Frame()
		r := bounds(t, tt, last)
		if r.H <= 0 || r.Y >= before.Y || r.Y < 0 || r.Y+r.H > cancel.Y {
			t.Fatalf("滚动后无法看到最后一张网卡：%+v -> %+v", before, r)
		}
	}
}

func TestNetworkDeviceAdaptersVirtualToggleKeepsConfirmation(t *testing.T) {
	ndChinese(t)
	app := headlessApp(t)
	eth := appliedEth()
	vm := netcfg.Adapter{
		Name: "VMware Network Adapter VMnet8", GUID: "VM-1", MAC: "000C29AABBCC",
		Up: true, Category: netcfg.CategoryVirtual, VirtualOrVPN: true,
		IPv4: []string{"192.168.56.1"}, Masks: []string{"255.255.255.0"},
	}
	useAdapters(app, []netcfg.Adapter{eth, vm})
	app.adoptAdapter(app.currentAdapter())
	app.work.AdaptersOpen = true
	tt := ui.NewTester(ndTestView(app), 1020, 620)
	label := app.virtualToggleButtonLabel()
	if !tt.HasText(label) {
		t.Fatalf("virtual toggle %q missing: %v", label, tt.Texts())
	}
	if !tt.HasText("当前屏蔽 1 个虚拟/VPN 网卡") {
		t.Errorf("hidden count note missing: %v", tt.Texts())
	}
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.work.AdaptersOpen || app.work.Devices.adaptersSeen {
		t.Error("adapters dialog did not close before the confirmation")
	}
	if app.ShowVirtualVPN || !app.ConfirmShowVirtual {
		t.Errorf("virtual toggle bypassed confirmation: shown=%v confirm=%v",
			app.ShowVirtualVPN, app.ConfirmShowVirtual)
	}
	if app.currentAdapter().Name != eth.Name {
		t.Errorf("virtual toggle changed selection: %q", app.currentAdapter().Name)
	}
	app.ConfirmShowVirtual = false
}

func TestNetworkDeviceLiveDialogShowsRealValuesNotDraft(t *testing.T) {
	ndChinese(t)
	app := headlessApp(t)
	ad := staticEth(
		[]string{"192.168.1.10", "10.0.0.20"},
		[]string{"255.255.255.0", "255.255.0.0"},
		[]string{"192.168.1.1", "192.168.1.254"},
		[]string{"223.5.5.5", "114.114.114.114", "9.9.9.9"},
	)
	ad.GUID = "LIVE-GUID-1"
	ad.InterfaceMetric = netcfg.InterfaceMetric{Value: 25, Automatic: netcfg.No, Read: true}
	ad.GatewayMetrics = map[string]int{"192.168.1.1": 10}
	useAdapters(app, []netcfg.Adapter{ad})
	app.adoptAdapter(ad)
	app.Form.IP = "172.31.31.31"
	app.Form.DNS1 = "203.0.113.53"
	app.work.LiveOpen = true
	tt := ui.NewTester(ndTestView(app), 1020, 620)
	for _, want := range []string{
		"当前配置",
		"192.168.1.10/255.255.255.0",
		"10.0.0.20/255.255.0.0",
		"192.168.1.254",
		"223.5.5.5",
		"9.9.9.9",
		"手动 25",
		"LIVE-GUID-1",
	} {
		if !tt.HasText(want) {
			t.Errorf("live dialog is missing %q: %v", want, tt.Texts())
		}
	}
	if tt.HasText("172.31.31.31") || tt.HasText("203.0.113.53") {
		t.Errorf("live dialog showed the uncommitted draft: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if app.work.LiveOpen || app.work.Devices.liveSeen {
		t.Error("Escape did not close and clean the live dialog")
	}
}

func TestNetworkDeviceSwitchDialogRequiresBoundTarget(t *testing.T) {
	ndChinese(t)
	app := headlessApp(t)
	a := appliedEth()
	a.Name, a.GUID = "A", "NIC-A"
	b := appliedEth()
	b.Name, b.GUID = "B", "NIC-B"
	b.IPv4 = []string{"198.51.100.7"}
	useAdapters(app, []netcfg.Adapter{a, b})
	app.adoptAdapter(app.currentAdapter())
	if app.currentAdapter().Name != "A" {
		app.selectAdapterByLabel(adapterLabelByName(app, "A"))
	}
	app.work.SwitchOpen = true
	tt := ui.NewTester(ndTestView(app), 1020, 620)
	for _, want := range []string{
		"启用或禁用网卡",
		"断线或未获取地址只表示链路当前未连接，不等同于网卡已被禁用",
		"启用所选网卡",
		"禁用所选网卡",
	} {
		if !tt.HasText(want) {
			t.Errorf("switch dialog is missing %q: %v", want, tt.Texts())
		}
	}
	if app.work.Devices.switchName != "A" || app.work.Devices.switchGUID != "NIC-A" || !app.work.Devices.switchHasTarget {
		t.Fatalf("switch dialog did not bind the opened target: %+v", app.work.Devices)
	}

	// Simulate an asynchronous refresh or selection change while the dialog is open.
	app.selectAdapterByLabel(adapterLabelByName(app, "B"))
	tt.Frame()
	if !tt.HasText("当前所选网卡已变化或目标网卡已不存在") {
		t.Errorf("switch dialog did not warn about the changed selection: %v", tt.Texts())
	}
	if _, ok := app.ndCurrentBoundAdapter(app.work.Devices.switchName, app.work.Devices.switchGUID); ok {
		t.Error("bound target matched after the selection changed to another adapter")
	}
	if app.busyNow() {
		t.Error("selection change started asynchronous work")
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.work.SwitchOpen || app.work.Devices.switchSeen || app.work.Devices.switchGUID != "" {
		t.Errorf("switch state was not cleaned after cancel: %+v", app.work.Devices)
	}
}

func TestNetworkDeviceSystemDialogDraftPreviewAndEscape(t *testing.T) {
	ndChinese(t)
	app := headlessApp(t)
	ad := appliedEth()
	useAdapters(app, []netcfg.Adapter{ad})
	app.adoptAdapter(ad)
	app.host = hostsys.Info{Name: "PC-0001", Workgroup: "WORKGROUP"}
	app.Form.Computer = "MAIN-DRAFT"
	app.Form.Workgroup = "MAIN-WG"
	app.Form.MAC = "AA-BB-CC-DD-EE-FF"
	app.work.SystemOpen = true
	tt := ui.NewTester(ndTestView(app), 1020, 620)
	for _, want := range []string{
		"计算机与网卡", "接口索引", "接口跃点", "连接状态", "链路速率",
		"还原原始 MAC", "随机", "随机生成", "预览变更", "重启电脑",
	} {
		if !tt.HasText(want) {
			t.Errorf("system dialog is missing %q: %v", want, tt.Texts())
		}
	}
	d := &app.work.Devices
	if d.systemComputer != "PC-0001" || d.systemWorkgroup != "WORKGROUP" || d.systemOrigMAC != "02-1A-2B-3C-4D-5E" {
		t.Fatalf("system draft did not copy real values: %+v", d)
	}
	for i := 0; i < 5 && d.systemComputer == "PC-0001"; i++ {
		if err := tt.Click("随机"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	name := d.systemComputer
	if name == "" || name == "PC-0001" {
		t.Errorf("random computer name did not change the local draft: %q", name)
	}
	if app.Form.Computer != "MAIN-DRAFT" {
		t.Errorf("system draft polluted the main form: %q", app.Form.Computer)
	}
	origMAC := d.systemOrigMAC
	if err := tt.Click("随机生成"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if d.systemMAC == origMAC || d.systemMAC == "" {
		t.Errorf("random MAC did not change the local draft: %q", d.systemMAC)
	}
	if app.Form.MAC != "AA-BB-CC-DD-EE-FF" {
		t.Errorf("random MAC polluted the main form: %q", app.Form.MAC)
	}
	if err := tt.Click("还原原始 MAC"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !d.systemRestoreMAC {
		t.Error("restore original MAC did not mark the local draft")
	}
	if err := tt.Click("预览变更"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !d.systemPreview || !tt.HasText("预览计算机与网卡变更") || !tt.HasText("当前值 → 修改后") {
		t.Fatalf("preview did not open: preview=%v texts=%v", d.systemPreview, tt.Texts())
	}
	if !tt.HasText("PC-0001") || !tt.HasText(name) || !tt.HasText("原始 MAC（清除自定义地址）") {
		t.Errorf("preview is missing old/new values: %v", tt.Texts())
	}
	if !tt.HasText("返回修改") || !tt.HasText("确认修改") {
		t.Errorf("preview actions missing: %v", tt.Texts())
	}
	if app.Form.Computer != "MAIN-DRAFT" || app.Form.MAC != "AA-BB-CC-DD-EE-FF" {
		t.Errorf("preview modified the main form: %+v", app.Form)
	}
	if err := tt.Click("返回修改"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if d.systemPreview || d.systemComputer != name || !d.systemRestoreMAC {
		t.Errorf("back from preview lost the local draft: %+v", d)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if app.work.SystemOpen || d.systemSeen || d.systemComputer != "" || d.systemGUID != "" || d.systemPlan.Rows != nil {
		t.Errorf("Escape did not close and clean the system dialog: open=%v %+v", app.work.SystemOpen, d)
	}
	if app.Form.Computer != "MAIN-DRAFT" || app.Form.MAC != "AA-BB-CC-DD-EE-FF" {
		t.Errorf("closing the dialog changed the main form: %+v", app.Form)
	}
}

func TestNetworkDeviceSystemValidationAndRestartEntry(t *testing.T) {
	ndChinese(t)
	app := headlessApp(t)
	ad := appliedEth()
	useAdapters(app, []netcfg.Adapter{ad})
	app.adoptAdapter(ad)
	app.host = hostsys.Info{Name: "PC-0001", Workgroup: "WORKGROUP"}
	app.work.SystemOpen = true
	tt := ui.NewTester(ndTestView(app), 1020, 620)
	if err := tt.Click("预览变更"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.work.Devices.systemPreview {
		t.Error("preview opened without any changes")
	}
	if !tt.HasText("计算机与网卡设置没有变化") {
		t.Errorf("missing no-change validation: %v", tt.Texts())
	}
	if err := tt.Click("重启电脑"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.work.SystemOpen || app.work.Devices.systemSeen {
		t.Error("restart entry did not close and clean the system dialog")
	}
	if !app.ConfirmRestart {
		t.Error("restart entry did not set ConfirmRestart for the existing confirmation")
	}
	if app.busyNow() {
		t.Error("restart entry started work before the confirmation")
	}
	app.ConfirmRestart = false
}

func TestNetworkDeviceLiveAdapterValidationBlocksWrongDevice(t *testing.T) {
	ndChinese(t)
	oldSet, oldRename, oldJoin, oldMACSet, oldMACRestore := ndSetAdapterEnabled, ndRenameComputer, ndJoinWorkgroup, ndMACSet, ndMACRestore
	t.Cleanup(func() {
		ndSetAdapterEnabled, ndRenameComputer, ndJoinWorkgroup, ndMACSet, ndMACRestore = oldSet, oldRename, oldJoin, oldMACSet, oldMACRestore
	})
	setCalls, renameCalls, joinCalls, macSetCalls, macRestoreCalls := 0, 0, 0, 0, 0
	ndSetAdapterEnabled = func(string, bool) error { setCalls++; return nil }
	ndRenameComputer = func(string) (string, error) { renameCalls++; return "", nil }
	ndJoinWorkgroup = func(string) (string, error) { joinCalls++; return "", nil }
	ndMACSet = func(netcfg.Adapter, string) error { macSetCalls++; return nil }
	ndMACRestore = func(netcfg.Adapter) error { macRestoreCalls++; return nil }

	app := headlessApp(t)
	base := appliedEth()
	base.Name = "以太网"
	base.GUID = "GUID-ORIG"
	base.MAC = "021A2B3C4D5E"
	useAdapters(app, []netcfg.Adapter{base})
	app.adoptAdapter(app.currentAdapter())
	var live []netcfg.Adapter
	app.src.adapters = func() ([]netcfg.Adapter, error) { return append([]netcfg.Adapter(nil), live...), nil }

	for _, tc := range []struct {
		name string
		list []netcfg.Adapter
		guid string
		want bool
	}{{
		name: "same-name replacement",
		list: []netcfg.Adapter{func() netcfg.Adapter { ad := base; ad.GUID = "GUID-NEW"; return ad }()},
		guid: base.GUID,
	}, {
		name: "renamed adapter",
		list: []netcfg.Adapter{func() netcfg.Adapter { ad := base; ad.Name = "以太网 2"; return ad }()},
		guid: base.GUID,
	}, {
		name: "empty GUID",
		list: []netcfg.Adapter{base},
		guid: "",
	}, {
		name: "matching adapter",
		list: []netcfg.Adapter{base},
		guid: base.GUID,
		want: true,
	}} {
		t.Run("toggle "+tc.name, func(t *testing.T) {
			live = tc.list
			setCalls = 0
			err := ndToggleAdapterLive(app, base.Name, tc.guid, true)
			if tc.want && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !tc.want && err == nil {
				t.Fatal("expected the live identity check to stop the write")
			}
			if tc.want && setCalls != 1 {
				t.Fatalf("set calls = %d, want 1", setCalls)
			}
			if !tc.want && setCalls != 0 {
				t.Fatalf("write ran despite validation failure: %d", setCalls)
			}
		})
	}

	plan := systemEditPlan{ChangeMAC: true, MAC: "02-AA-BB-CC-DD-EE"}
	for _, tc := range []struct {
		name string
		list []netcfg.Adapter
		tgt  netcfg.Adapter
	}{{
		name: "same-name replacement",
		list: []netcfg.Adapter{func() netcfg.Adapter { ad := base; ad.GUID = "GUID-NEW"; return ad }()},
		tgt:  base,
	}, {
		name: "renamed adapter",
		list: []netcfg.Adapter{func() netcfg.Adapter { ad := base; ad.Name = "以太网 2"; return ad }()},
		tgt:  base,
	}, {
		name: "original MAC changed",
		list: []netcfg.Adapter{func() netcfg.Adapter { ad := base; ad.MAC = "02AABBCCDDEE"; return ad }()},
		tgt:  base,
	}, {
		name: "empty GUID",
		list: []netcfg.Adapter{base},
		tgt:  func() netcfg.Adapter { ad := base; ad.GUID = ""; return ad }(),
	}} {
		t.Run("mac "+tc.name, func(t *testing.T) {
			live = tc.list
			macSetCalls, macRestoreCalls = 0, 0
			res := ndApplySystemPlan(plan, tc.tgt, app)
			if res.err == nil {
				t.Fatalf("expected failure, got %q", res.message)
			}
			if macSetCalls != 0 || macRestoreCalls != 0 {
				t.Fatalf("MAC write ran despite validation failure: set=%d restore=%d", macSetCalls, macRestoreCalls)
			}
			if res.doneMACSet || res.doneMACRestore {
				t.Fatalf("unexpected success flag: %+v", res)
			}
		})
	}
	t.Run("mac restore mismatch", func(t *testing.T) {
		live = []netcfg.Adapter{func() netcfg.Adapter { ad := base; ad.GUID = "GUID-NEW"; return ad }()}
		macSetCalls, macRestoreCalls = 0, 0
		res := ndApplySystemPlan(systemEditPlan{RestoreMAC: true}, base, app)
		if res.err == nil || macRestoreCalls != 0 || macSetCalls != 0 {
			t.Fatalf("restore ran despite mismatch: err=%v set=%d restore=%d", res.err, macSetCalls, macRestoreCalls)
		}
	})
	t.Run("mac matching adapter writes", func(t *testing.T) {
		live = []netcfg.Adapter{base}
		macSetCalls, macRestoreCalls, renameCalls, joinCalls = 0, 0, 0, 0
		res := ndApplySystemPlan(plan, base, app)
		if res.err != nil || macSetCalls != 1 || macRestoreCalls != 0 {
			t.Fatalf("matching adapter write failed: err=%v set=%d restore=%d", res.err, macSetCalls, macRestoreCalls)
		}
		if renameCalls != 0 || joinCalls != 0 {
			t.Fatalf("unexpected computer/workgroup writes: rename=%d join=%d", renameCalls, joinCalls)
		}
	})
}

func TestNetworkDeviceLostLockStopsEachWriteStep(t *testing.T) {
	ndChinese(t)
	oldSet, oldRename, oldJoin, oldMACSet, oldMACRestore := ndSetAdapterEnabled, ndRenameComputer, ndJoinWorkgroup, ndMACSet, ndMACRestore
	t.Cleanup(func() {
		ndSetAdapterEnabled, ndRenameComputer, ndJoinWorkgroup, ndMACSet, ndMACRestore = oldSet, oldRename, oldJoin, oldMACSet, oldMACRestore
	})
	ctrl := &fakeLaunchController{}
	app := headlessApp(t)
	app.SetLaunchController(ctrl)
	base := appliedEth()
	base.Name = "以太网"
	base.GUID = "GUID-ORIG"
	base.MAC = "021A2B3C4D5E"
	useAdapters(app, []netcfg.Adapter{base})
	app.adoptAdapter(app.currentAdapter())
	app.src.adapters = func() ([]netcfg.Adapter, error) { return []netcfg.Adapter{base}, nil }

	setCalls, renameCalls, joinCalls, macSetCalls, macRestoreCalls := 0, 0, 0, 0, 0
	loseAfterRename := false
	ndSetAdapterEnabled = func(string, bool) error { setCalls++; return nil }
	ndRenameComputer = func(string) (string, error) {
		renameCalls++
		if loseAfterRename {
			ctrl.writeErr = errors.New("lock lost")
		}
		return "", nil
	}
	ndJoinWorkgroup = func(string) (string, error) { joinCalls++; return "", nil }
	ndMACSet = func(netcfg.Adapter, string) error { macSetCalls++; return nil }
	ndMACRestore = func(netcfg.Adapter) error { macRestoreCalls++; return nil }

	plan := systemEditPlan{
		Computer: "PC-NEW", ChangeComputer: true,
		Workgroup: "WG-NEW", ChangeWorkgroup: true,
		MAC: "02-AA-BB-CC-DD-EE", ChangeMAC: true,
	}
	ctrl.writeErr = errors.New("lock lost")
	res := ndApplySystemPlan(plan, base, app)
	if res.err == nil || res.doneComputer || res.doneWorkgroup || res.doneMACSet || res.doneMACRestore {
		t.Fatalf("lost lock did not stop before writes: %+v", res)
	}
	if renameCalls != 0 || joinCalls != 0 || macSetCalls != 0 || macRestoreCalls != 0 {
		t.Fatalf("writes ran after losing lock: rename=%d join=%d mac=%d restore=%d", renameCalls, joinCalls, macSetCalls, macRestoreCalls)
	}
	if err := ndToggleAdapterLive(app, base.Name, base.GUID, true); err == nil || setCalls != 0 {
		t.Fatalf("toggle ignored lost lock: err=%v calls=%d", err, setCalls)
	}

	ctrl.writeErr = nil
	loseAfterRename = true
	renameCalls, joinCalls, macSetCalls, macRestoreCalls = 0, 0, 0, 0
	res = ndApplySystemPlan(plan, base, app)
	if res.err == nil || !res.doneComputer || res.doneWorkgroup || res.doneMACSet || res.doneMACRestore {
		t.Fatalf("expected partial completion before lock loss: %+v", res)
	}
	if renameCalls != 1 || joinCalls != 0 || macSetCalls != 0 || macRestoreCalls != 0 {
		t.Fatalf("later steps continued after lock loss: rename=%d join=%d mac=%d restore=%d", renameCalls, joinCalls, macSetCalls, macRestoreCalls)
	}
	if !strings.Contains(res.message, "部分完成") || !strings.Contains(res.message, "未执行") {
		t.Fatalf("partial failure not reported: %q", res.message)
	}
}

func TestNetworkDeviceHeadlessCommitWritesNothingAndKeepsDrafts(t *testing.T) {
	ndChinese(t)
	oldSet, oldRename, oldJoin, oldMACSet, oldMACRestore := ndSetAdapterEnabled, ndRenameComputer, ndJoinWorkgroup, ndMACSet, ndMACRestore
	t.Cleanup(func() {
		ndSetAdapterEnabled, ndRenameComputer, ndJoinWorkgroup, ndMACSet, ndMACRestore = oldSet, oldRename, oldJoin, oldMACSet, oldMACRestore
	})
	setCalls, renameCalls, joinCalls, macSetCalls, macRestoreCalls := 0, 0, 0, 0, 0
	ndSetAdapterEnabled = func(string, bool) error { setCalls++; return nil }
	ndRenameComputer = func(string) (string, error) { renameCalls++; return "", nil }
	ndJoinWorkgroup = func(string) (string, error) { joinCalls++; return "", nil }
	ndMACSet = func(netcfg.Adapter, string) error { macSetCalls++; return nil }
	ndMACRestore = func(netcfg.Adapter) error { macRestoreCalls++; return nil }

	app := headlessApp(t)
	base := appliedEth()
	base.Name = "以太网"
	base.GUID = "GUID-ORIG"
	base.MAC = "021A2B3C4D5E"
	useAdapters(app, []netcfg.Adapter{base})
	app.adoptAdapter(app.currentAdapter())
	app.host = hostsys.Info{Name: "PC-OLD", Workgroup: "WG-OLD"}
	app.Form.Computer = "MAIN-DRAFT"
	app.Form.Workgroup = "MAIN-WG"
	app.Form.MAC = "AA-BB-CC-DD-EE-FF"
	app.resetFormUndo()
	app.pushFormUndo(formUndo{form: Form{Computer: "PREV-NAME"}})
	undoBefore := append([]formUndo(nil), app.keys.undo...)
	lastBefore := app.keys.last

	d := &app.work.Devices
	d.systemSeen = true
	d.systemHasAdapter = true
	d.systemName = base.Name
	d.systemGUID = base.GUID
	d.systemDevice = ndSnapshot(base)
	d.systemComputer = "PC-NEW"
	d.systemOrigComputer = "PC-OLD"
	d.systemWorkgroup = "WG-NEW"
	d.systemOrigWorkgroup = "WG-OLD"
	d.systemMAC = "02-AA-BB-CC-DD-EE"
	d.systemOrigMAC = "02-1A-2B-3C-4D-5E"
	d.systemHasMAC = true
	d.systemPreview = true
	plan, msg := ndSystemPlanFor(d)
	if msg != "" || len(plan.Rows) != 3 {
		t.Fatalf("plan = %+v, msg=%q", plan, msg)
	}
	d.systemPlan = plan
	app.ndCommitSystem(d)
	if setCalls != 0 || renameCalls != 0 || joinCalls != 0 || macSetCalls != 0 || macRestoreCalls != 0 {
		t.Fatalf("headless commit ran writes: set=%d rename=%d join=%d mac=%d restore=%d",
			setCalls, renameCalls, joinCalls, macSetCalls, macRestoreCalls)
	}
	if d.systemRunning {
		t.Fatal("headless commit left running flag set")
	}
	if !d.systemPreview || d.systemComputer != "PC-NEW" || d.systemWorkgroup != "WG-NEW" || d.systemMAC != "02-AA-BB-CC-DD-EE" {
		t.Fatalf("headless commit lost the system draft: %+v", d)
	}
	if d.systemError == "" {
		t.Fatal("headless commit did not explain why nothing ran")
	}
	if app.Form.Computer != "MAIN-DRAFT" || app.Form.Workgroup != "MAIN-WG" || app.Form.MAC != "AA-BB-CC-DD-EE-FF" {
		t.Fatalf("headless commit changed main form: %+v", app.Form)
	}

	app.work.SwitchOpen = true
	app.work.Devices.switchSeen = true
	app.work.Devices.switchName = base.Name
	app.work.Devices.switchGUID = base.GUID
	app.work.Devices.switchHasTarget = true
	app.work.Devices.switchTarget = ndSnapshot(base)
	app.ndRequestSwitch(&app.work.Devices, true)
	if setCalls != 0 {
		t.Fatalf("headless switch ran write: %d", setCalls)
	}
	if app.work.Devices.switchError == "" || !app.work.SwitchOpen {
		t.Fatalf("headless switch did not keep dialog and report error: %+v", app.work.Devices)
	}
	if app.busyNow() {
		t.Fatal("headless entry started background work")
	}
	if len(app.keys.undo) != len(undoBefore) || !app.keys.last.equal(lastBefore) {
		t.Fatal("headless commit changed the undo baseline")
	}
}

func TestNetworkDeviceFinishSystemCommitKeepsFormAndHost(t *testing.T) {
	ndChinese(t)
	app := headlessApp(t)
	base := appliedEth()
	base.Name = "以太网"
	base.GUID = "GUID-ORIG"
	base.MAC = "021A2B3C4D5E"
	useAdapters(app, []netcfg.Adapter{base})
	app.adoptAdapter(app.currentAdapter())
	app.host = hostsys.Info{Name: "PC-OLD", Workgroup: "WG-OLD"}
	app.Form.Computer = "MAIN-DRAFT"
	app.Form.Workgroup = "MAIN-WG"
	app.Form.MAC = "AA-BB-CC-DD-EE-FF"
	app.resetFormUndo()
	app.pushFormUndo(formUndo{form: Form{Computer: "PREV-NAME"}})
	undoBefore := append([]formUndo(nil), app.keys.undo...)
	lastBefore := app.keys.last

	d := &app.work.Devices
	d.systemSeen = true
	d.systemRunning = true
	d.systemPreview = true
	d.systemComputer = "PC-NEW"
	d.systemOrigComputer = "PC-OLD"
	d.systemWorkgroup = "WG-NEW"
	d.systemOrigWorkgroup = "WG-OLD"
	plan := systemEditPlan{Computer: "PC-NEW", ChangeComputer: true, Workgroup: "WG-NEW", ChangeWorkgroup: true}
	res := systemCommitResult{
		message:      "部分完成：计算机名已写入，重启后生效：PC-NEW；工作组失败：join failed；未执行：MAC 地址",
		err:          errors.New("partial"),
		doneComputer: true,
	}
	app.ndFinishSystemCommit(d, plan, res)
	if app.host.Name != "PC-OLD" || app.host.Workgroup != "WG-OLD" {
		t.Fatalf("finish treated pending restart values as live host: %+v", app.host)
	}
	if app.Form.Computer != "MAIN-DRAFT" || app.Form.Workgroup != "MAIN-WG" || app.Form.MAC != "AA-BB-CC-DD-EE-FF" {
		t.Fatalf("finish changed the main form: %+v", app.Form)
	}
	if d.systemRunning || d.systemPreview || d.systemWorkgroup != "WG-NEW" {
		t.Fatalf("partial failure state wrong: %+v", d)
	}
	if !strings.Contains(d.systemError, "部分完成") || !strings.Contains(d.systemError, "重启后生效") {
		t.Fatalf("pending restart not stated in error: %q", d.systemError)
	}
	if len(app.keys.undo) != len(undoBefore) || !app.keys.last.equal(lastBefore) {
		t.Fatal("finish changed the undo baseline")
	}

	d.systemRunning = true
	app.ndFinishSystemCommit(d, plan, systemCommitResult{
		message:       "计算机名已写入，重启后生效：PC-NEW",
		doneComputer:  true,
		doneWorkgroup: true,
	})
	if app.host.Name != "PC-OLD" || app.host.Workgroup != "WG-OLD" {
		t.Fatalf("success treated pending restart values as live host: %+v", app.host)
	}
	if app.Form.Computer != "MAIN-DRAFT" || app.Form.Workgroup != "MAIN-WG" {
		t.Fatalf("success changed the main form: %+v", app.Form)
	}
	if len(app.keys.undo) != len(undoBefore) || !app.keys.last.equal(lastBefore) {
		t.Fatal("success changed the undo baseline")
	}
}

func TestNetworkDeviceMACFailureRefreshesAdapters(t *testing.T) {
	ndChinese(t)
	oldMACSet, oldMACRestore := ndMACSet, ndMACRestore
	t.Cleanup(func() { ndMACSet, ndMACRestore = oldMACSet, oldMACRestore })
	ndMACSet = func(netcfg.Adapter, string) error { return errors.New("mac write failed") }
	ndMACRestore = func(netcfg.Adapter) error { return errors.New("mac restore failed") }

	app := headlessApp(t)
	base := appliedEth()
	base.Name = "以太网"
	base.GUID = "GUID-ORIG"
	base.MAC = "021A2B3C4D5E"
	useAdapters(app, []netcfg.Adapter{base})
	app.adoptAdapter(app.currentAdapter())
	refreshed := base
	refreshed.IPv4 = []string{"203.0.113.50"}
	reads := 0
	app.src.adapters = func() ([]netcfg.Adapter, error) {
		reads++
		if reads == 1 {
			return []netcfg.Adapter{base}, nil
		}
		return []netcfg.Adapter{refreshed}, nil
	}
	res := ndApplySystemPlan(systemEditPlan{ChangeMAC: true, MAC: "02-AA-BB-CC-DD-EE"}, base, app)
	if res.err == nil || res.doneMACSet {
		t.Fatalf("MAC failure reported success: %+v", res)
	}
	if reads < 2 {
		t.Fatalf("MAC failure did not refresh adapters: reads=%d", reads)
	}
	if got := app.currentAdapter(); len(got.IPv4) == 0 || got.IPv4[0] != "203.0.113.50" {
		t.Fatalf("MAC failure refresh did not apply the live sample: %+v", got)
	}
}

func TestNetworkDeviceSystemDialogFitsNarrowScreen(t *testing.T) {
	ndChinese(t)
	app := headlessApp(t)
	ad := appliedEth()
	useAdapters(app, []netcfg.Adapter{ad})
	app.adoptAdapter(ad)
	app.host = hostsys.Info{Name: "PC-0001", Workgroup: "WORKGROUP"}
	app.work.SystemOpen = true
	const w, h = 390, 620
	tt := ui.NewTester(ndTestView(app), w, h)
	for _, label := range []string{"计算机与网卡", "重启电脑", "取消", "预览变更"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("%q missing at narrow width: %v", label, tt.Texts())
		}
		if r.X < 0 || r.Y < 0 || r.X+r.W > w || r.Y+r.H > h {
			t.Errorf("%q out of the narrow window: %+v", label, r)
		}
	}
	for i := 0; i < 5 && app.work.Devices.systemComputer == "PC-0001"; i++ {
		if err := tt.Click("随机"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	if err := tt.Click("预览变更"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, label := range []string{"预览计算机与网卡变更", "返回修改", "确认修改"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("%q missing in narrow preview: %v", label, tt.Texts())
		}
		if r.X < 0 || r.Y < 0 || r.X+r.W > w || r.Y+r.H > h {
			t.Errorf("%q out of the narrow preview: %+v", label, r)
		}
	}
}

// TestNetworkDeviceAdaptersColumnsAlignAcrossCards 验证两张网卡的状态徽标列和
// 当前/操作列各自成固定宽度列：不同卡片的列中心上下对齐，两列位于卡片最右端，
// 与左侧长名称和详情分开，并在中英文及较窄窗口下保持可见且不互相覆盖。
func TestNetworkDeviceAdaptersColumnsAlignAcrossCards(t *testing.T) {
	resetLocaleForTest(t)
	longCurrent := "主用有线网卡（办公楼三层会议室超长名称）"
	longOther := "备用无线网卡（访客网络超长名称用于验证省略与对齐）"
	cases := []struct {
		name                                  string
		lang                                  string
		width, height                         int
		connected, offline, inUse, switchText string
	}{
		{"zh-wide", locale.Chinese, 1020, 620, "已连接", "已断开", "使用中", "切换"},
		{"en-wide", locale.English, 1020, 620, "Connected", "Disconnected", "In use", "Switch"},
		{"zh-narrow", locale.Chinese, 390, 620, "已连接", "已断开", "使用中", "切换"},
		{"en-narrow", locale.English, 390, 620, "Connected", "Disconnected", "In use", "Switch"},
	}
	near := func(a, b float32) bool {
		d := a - b
		return d <= 0.75 && d >= -0.75
	}
	centerX := func(r ui.Rect) float32 { return r.X + r.W/2 }
	centerY := func(r ui.Rect) float32 { return r.Y + r.H/2 }

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setUILanguage(tc.lang)
			app := headlessApp(t)
			a := appliedEth()
			a.Name, a.GUID = longCurrent, "NIC-A"
			a.Description = "Intel(R) Ethernet Controller I225-V"
			b := appliedEth()
			b.Name, b.GUID = longOther, "NIC-B"
			b.Description = "Intel(R) Wi-Fi 6 AX201 160MHz"
			b.Up = false
			b.IPv4 = nil
			b.Masks = nil
			b.Gateways = nil
			b.DNS = nil
			b.IfType = 71
			b.Category = netcfg.CategoryWiFi
			useAdapters(app, []netcfg.Adapter{a, b})
			app.adapter, app.adapterGUID = a.Name, a.GUID
			app.adoptAdapter(a)
			app.work.AdaptersOpen = true

			tt := ui.NewTester(ndTestView(app), tc.width, tc.height)
			nameA := bounds(t, tt, longCurrent)
			nameB := bounds(t, tt, longOther)
			statusA := bounds(t, tt, tc.connected)
			statusB := bounds(t, tt, tc.offline)
			actionA := bounds(t, tt, tc.inUse)
			actionB := bounds(t, tt, tc.switchText)

			if !near(centerX(statusA), centerX(statusB)) {
				t.Errorf("status column centers misaligned: connected=%v offline=%v", statusA, statusB)
			}
			if !near(centerX(actionA), centerX(actionB)) {
				t.Errorf("action column centers misaligned: in-use=%v switch=%v", actionA, actionB)
			}
			if !near(centerY(statusA), centerY(actionA)) || !near(centerY(statusB), centerY(actionB)) {
				t.Errorf("status and action not vertically centered in cards: %v %v / %v %v",
					statusA, actionA, statusB, actionB)
			}
			if centerX(actionA)-centerX(statusA) < 70 {
				t.Errorf("status and action columns too close: status=%v action=%v", statusA, actionA)
			}
			if nameA.X+nameA.W > statusA.X || nameB.X+nameB.W > statusB.X {
				t.Errorf("left text runs into status column: names=%v %v status=%v %v",
					nameA, nameB, statusA, statusB)
			}
			if statusA.X+statusA.W > actionA.X || statusB.X+statusB.W > actionB.X {
				t.Errorf("status column overlaps action column: status=%v %v action=%v %v",
					statusA, statusB, actionA, actionB)
			}
			for _, r := range []ui.Rect{nameA, nameB} {
				if r.W < 40 {
					t.Errorf("adapter name squeezed to width %.1f: %v", r.W, r)
				}
			}
			for _, r := range []ui.Rect{statusA, statusB, actionA, actionB} {
				if r.X < 0 || r.X+r.W > float32(tc.width) || r.Y < 0 || r.Y+r.H > float32(tc.height) {
					t.Errorf("column control clipped by window at %dx%d: %v", tc.width, tc.height, r)
				}
			}
			for _, r := range []ui.Rect{actionA, actionB} {
				if r.W < 40 || r.H < 27.5 {
					t.Errorf("action control squeezed: %v", r)
				}
			}
		})
	}
}
