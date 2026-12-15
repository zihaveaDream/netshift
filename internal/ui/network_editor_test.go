package ui

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
)

// networkEditorTestApp 构造带有一张固定网卡、表单与实值一致的无窗口应用。
func networkEditorTestApp(t *testing.T) *App {
	t.Helper()
	app := headlessApp(t)
	app.version = "test"
	app.adoptAdapter(app.currentAdapter())
	return app
}

// networkEditorTestView 在指定宽高的测试窗口中直接渲染右栏编辑器。
func networkEditorTestView(app *App, width, height float32) func(*ui.Context) {
	return func(c *ui.Context) {
		useTheme(c)
		app.localeEnsureLoaded()
		ui.Column(c).Fill().Background(colBackground).Children(func() {
			app.networkEditor(c, width, height)
		})
	}
}

func networkEditorBounds(t *testing.T, tt *ui.Tester, label string) ui.Rect {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("编辑器中缺少文本 %q；当前文本：%v", label, tt.Texts())
	}
	return r
}

func networkEditorNearly(a, b float32) bool {
	d := a - b
	if d < 0 {
		d = -d
	}
	return d < 0.5
}

// TestNetworkEditorLayoutFitsDefaultAndCompact 检查默认 571×516 与
// 780×580 右栏约 435×482 下，标题、两组字段、快填、底部行与操作栏都在首屏内，
// 字段标签同列、逐行向下，且所有文字与按钮不越过右边界。
func TestNetworkEditorLayoutFitsDefaultAndCompact(t *testing.T) {
	cases := []struct {
		name   string
		width  float32
		height float32
	}{
		{"default", 571, 516},
		{"compact", 435, 482},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := networkEditorTestApp(t)
			tt := ui.NewTester(networkEditorTestView(app, tc.width, tc.height), int(tc.width), int(tc.height))

			for _, want := range []string{
				"IPv4 与 DNS", "智能粘贴", "高级选项",
				"IP 地址分配", "DNS 服务器", "自动获取", "手动设置", "保持不变",
				"IP 地址：", "子网掩码：", "默认网关：", "首选 DNS：", "备用 DNS：",
				"应用前检测 IP 冲突", "恢复自动获取", "DHCP 历史",
				"重置", "存为方案", "预览变更",
			} {
				if !tt.HasText(want) {
					t.Errorf("%s：编辑器缺少 %q", tc.name, want)
				}
			}

			labels := []string{"IP 地址：", "子网掩码：", "默认网关：", "首选 DNS：", "备用 DNS："}
			var prev ui.Rect
			for i, label := range labels {
				r := networkEditorBounds(t, tt, label)
				if r.X < -0.5 || r.X+r.W > tc.width+0.5 {
					t.Errorf("%s：%q 横向越界：%+v（宽 %v）", tc.name, label, r, tc.width)
				}
				if r.Y < 0 || r.Y+r.H > tc.height+0.5 {
					t.Errorf("%s：%q 不在首屏内：%+v（高 %v）", tc.name, label, r, tc.height)
				}
				if i > 0 {
					if !networkEditorNearly(r.X, prev.X) || !networkEditorNearly(r.W, prev.W) {
						t.Errorf("%s：字段标签没有共用左对齐列：%q %+v 与 %+v", tc.name, label, r, prev)
					}
					if r.Y <= prev.Y {
						t.Errorf("%s：字段标签未按顺序向下：%q %+v 在 %+v 之后", tc.name, label, r, prev)
					}
				}
				prev = r
			}

			// 两组模式按钮同一水平行，且位于各自标题右侧（默认宽度下）。
			if tc.width >= 480 {
				ipTitle := networkEditorBounds(t, tt, "IP 地址分配")
				dnsTitle := networkEditorBounds(t, tt, "DNS 服务器")
				keep := networkEditorBounds(t, tt, "保持不变")
				if !networkEditorNearly(keep.Y+keep.H/2, ipTitle.Y+ipTitle.H/2) {
					t.Errorf("%s：地址模式按钮不在组标题行：%+v vs %+v", tc.name, keep, ipTitle)
				}
				if keep.X <= ipTitle.X {
					t.Errorf("%s：地址模式按钮不在标题右侧：%+v vs %+v", tc.name, keep, ipTitle)
				}
				if dnsTitle.Y <= ipTitle.Y {
					t.Errorf("%s：DNS 组不在 IP 组下方：%+v vs %+v", tc.name, dnsTitle, ipTitle)
				}
			}

			for _, key := range []string{"IPv4 与 DNS", "智能粘贴", "高级选项", "预览变更", "存为方案", "重置"} {
				r := networkEditorBounds(t, tt, key)
				if r.X < -0.5 || r.X+r.W > tc.width+0.5 {
					t.Errorf("%s：%q 横向越界：%+v（宽 %v）", tc.name, key, r, tc.width)
				}
				if r.Y < 0 || r.Y+r.H > tc.height+0.5 {
					t.Errorf("%s：%q 不在首屏内：%+v（高 %v）", tc.name, key, r, tc.height)
				}
			}
		})
	}
}

// TestNetworkEditorModesSwitchIndependently 检查地址和 DNS 分段按钮分别切到
// 自动获取/保持不变，互不改写另一组模式。
func TestNetworkEditorModesSwitchIndependently(t *testing.T) {
	app := networkEditorTestApp(t)
	app.Form.Mode = formAddressManual
	app.Form.DNSMode = model.ModeManual
	app.Form.IP = "192.168.10.25"
	app.Form.Mask = "255.255.255.0"
	app.Form.Gateway = "192.168.10.1"
	app.Form.DNS1 = "223.5.5.5"
	app.Form.DNS2 = "223.6.6.6"
	tt := ui.NewTester(networkEditorTestView(app, 571, 516), 571, 516)

	if err := tt.Click("自动获取"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Form.Mode != formAddressAuto {
		t.Errorf("点击地址自动获取后 Mode = %d，want %d", app.Form.Mode, formAddressAuto)
	}
	if app.Form.DNSChoice() != model.ModeManual {
		t.Errorf("切换地址模式改写了 DNS 模式：%q", app.Form.DNSChoice())
	}

	// 两组分段按钮右对齐，第一处“保持不变”的横坐标与 DNS 组同一按钮一致。
	keep := networkEditorBounds(t, tt, "保持不变")
	dnsTitle := networkEditorBounds(t, tt, "DNS 服务器")
	tt.ClickAt(keep.X+keep.W/2, dnsTitle.Y+dnsTitle.H/2)
	tt.Frame()
	if app.Form.DNSMode != model.ModeKeep {
		t.Errorf("点击 DNS 保持不变后 DNSMode = %q，want %q", app.Form.DNSMode, model.ModeKeep)
	}
	if app.Form.Mode != formAddressAuto {
		t.Errorf("切换 DNS 模式改写了地址模式：%d", app.Form.Mode)
	}
}

// TestNetworkEditorBottomActionsOpenDialogsWithoutDiscarding 检查重置只打开
// 主控确认弹窗、不直接丢弃草稿；差异计数按钮打开差异弹窗且不改表单。
func TestNetworkEditorBottomActionsOpenDialogsWithoutDiscarding(t *testing.T) {
	app := networkEditorTestApp(t)
	live, _, ok := app.currentLive()
	if !ok {
		t.Fatal("测试网卡未安装")
	}
	app.Form.IP = "192.168.1.99"
	if app.Form.IP == live.Form.IP {
		app.Form.IP = "192.168.1.100"
	}
	editedIP := app.Form.IP
	if got := app.draftChangeCount(); got == 0 {
		t.Fatal("修改 IP 后草稿没有变化")
	}
	tt := ui.NewTester(networkEditorTestView(app, 571, 516), 571, 516)

	if err := tt.Click("重置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !app.work.ResetOpen {
		t.Error("点击重置没有打开 ResetOpen 确认弹窗")
	}
	if app.Form.IP != editedIP {
		t.Errorf("点击重置直接改写了草稿：%q，want %q", app.Form.IP, editedIP)
	}

	wantLabel := fmt.Sprintf("%d 项待应用", app.draftChangeCount())
	if err := tt.Click(wantLabel); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !app.work.DiffOpen {
		t.Errorf("点击 %q 没有打开 DiffOpen 弹窗", wantLabel)
	}
	if app.draftChangeCount() == 0 {
		t.Error("打开差异弹窗后草稿被清空")
	}
}

// TestNetworkEditorExtraDNSCanBeCleared 检查 DNS 手动模式下附加 DNS 摘要可见，
// 清除只保留前两个服务器，不改变表单前两行。
func TestNetworkEditorExtraDNSCanBeCleared(t *testing.T) {
	app := networkEditorTestApp(t)
	app.Form.DNSMode = model.ModeManual
	app.Form.DNS1 = "223.5.5.5"
	app.Form.DNS2 = "223.6.6.6"
	app.Adv.DNS = []AddressRow{
		{Value: "223.5.5.5"},
		{Value: "223.6.6.6"},
		{Value: "8.8.8.8"},
	}
	tt := ui.NewTester(networkEditorTestView(app, 571, 516), 571, 516)
	if !tt.HasText("附加 DNS") || !tt.HasText("8.8.8.8") {
		t.Fatalf("附加 DNS 行没有显示：%v", tt.Texts())
	}
	if err := tt.Click("清除"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(app.Adv.DNS) > 2 {
		t.Errorf("清除附加 DNS 后仍有 %d 行：%+v", len(app.Adv.DNS), app.Adv.DNS)
	}
	if tt.HasText("附加 DNS") {
		t.Error("清除附加 DNS 后仍显示摘要行")
	}
	if app.Form.DNS1 != "223.5.5.5" || app.Form.DNS2 != "223.6.6.6" {
		t.Errorf("清除附加 DNS 改写了表单前两行：%q %q", app.Form.DNS1, app.Form.DNS2)
	}
}

// TestNetworkEditorPreviewDisabledKnownAndUnknown 检查预览按钮的禁用规则：
// 已知无变化或校验失败/忙碌时禁用，读数未知（尚未读取到实值）时不按无变化禁用。
func TestNetworkEditorPreviewDisabledKnownAndUnknown(t *testing.T) {
	if !netEditorPreviewDisabled(false, nil, true, false) {
		t.Error("已知无变化时预览应禁用")
	}
	if netEditorPreviewDisabled(false, nil, true, true) {
		t.Error("有变化时预览不应禁用")
	}
	if netEditorPreviewDisabled(false, nil, false, false) {
		t.Error("实值未知时不应误判为无变化而禁用预览")
	}
	err := fmt.Errorf("IP 地址无效")
	if !netEditorPreviewDisabled(false, err, true, true) {
		t.Error("校验失败时预览应禁用")
	}
	if !netEditorPreviewDisabled(true, nil, true, true) {
		t.Error("忙碌时预览应禁用")
	}
}
