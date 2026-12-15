package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/netcfg"
)

// 每个读数复制自身而非整行、多值提示或右栏未应用的草稿。
func TestNetworkSingleValueCopy(t *testing.T) {
	resetLocaleForTest(t)
	app := newLayoutApp(t)
	ad := app.currentAdapter()
	ad.IPv4 = []string{"192.168.1.10", "10.0.0.2"}
	ad.Masks = []string{"255.255.255.0", "255.0.0.0"}
	ad.Gateways = []string{"192.168.1.1", "10.0.0.1"}
	ad.DNS = []string{"223.5.5.5", "114.114.114.114", "8.8.4.4"}
	useAdapters(app, []netcfg.Adapter{ad})
	app.adoptAdapter(app.currentAdapter())
	app.Form.IP, app.Form.Mask, app.Form.Gateway = "172.20.8.25", "255.255.0.0", "172.20.0.1"
	app.Form.DNS1, app.Form.DNS2 = "1.1.1.1", "8.8.8.8"
	draft := app.Form
	tt := ui.NewTester(app.MainView, 1020, 620)
	copyByClick := func(target, want string) {
		t.Helper()
		tt.SetClipboard("保留")
		if err := tt.Click(target); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if got := tt.Clipboard(); got != want {
			t.Errorf("点击 %q 复制了 %q，期望 %q", target, got, want)
		}
		if app.Form != draft || app.work.AdaptersOpen || app.work.LiveOpen {
			t.Fatalf("复制 %q 时改变了草稿或误开弹窗", target)
		}
	}
	for _, field := range []struct{ label, live, input string }{
		{"IP 地址：", ad.IPv4[0], draft.IP},
		{"子网掩码：", ad.Masks[0], draft.Mask},
		{"默认网关：", ad.Gateways[0], draft.Gateway},
		{"首选 DNS：", ad.DNS[0], draft.DNS1},
		{"备用 DNS：", ad.DNS[1], draft.DNS2},
	} {
		copyByClick(field.live, field.live)
		copyByClick(field.label, field.input)
	}
	assertHoverHelp(t, tt, "114.114.114.114", "复制当前值", "223.5.5.5、114.114.114.114、8.8.4.4")
	assertHoverHelp(t, tt, "IP 地址：", "复制输入值")
}

// 复制不应让右侧输入框失焦或吞掉后续按键。
func TestNetworkCopyKeepsInputFocus(t *testing.T) {
	resetLocaleForTest(t)
	app := newLayoutApp(t)
	tt := ui.NewTester(app.MainView, 1020, 620)
	if err := tt.Click("编辑 IP 地址"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("10.0.0.1")
	for _, target := range []string{"IP 地址：", "255.255.255.0"} {
		if err := tt.Click(target); err != nil {
			t.Fatal(err)
		}
		tt.Type("2")
	}
	if app.Form.IP != "10.0.0.122" || tt.Clipboard() != "255.255.255.0" {
		t.Fatalf("单项复制后无法继续编辑：%s，剪贴板：%q", app.Form.IP, tt.Clipboard())
	}
}

func TestNetworkCopyHoverAndToast(t *testing.T) {
	resetLocaleForTest(t)
	for _, size := range [][2]int{{780, 580}, {1020, 620}, {1920, 1080}} {
		app := newLayoutApp(t)
		tt := ui.NewTester(app.MainView, size[0], size[1])
		for _, label := range []string{"192.168.1.10", "255.255.255.0", "192.168.1.1", "223.5.5.5", "114.114.114.114", "IP 地址：", "子网掩码：", "默认网关：", "首选 DNS：", "备用 DNS："} {
			tt.Move(2, 2)
			tt.Frame()
			if _, ok := tt.Find("复制图标"); ok {
				t.Fatal("鼠标移出后图标应收起")
			}
			before := bounds(t, tt, label)
			tt.Move(before.X+before.W/2, centerY(before))
			tt.Frame()
			icon := bounds(t, tt, "复制图标")
			if after := bounds(t, tt, label); before != after || icon.W < 10 || icon.H < 10 {
				t.Fatalf("悬停 %q 时布局变动或图标过小：%v %v %v", label, before, after, icon)
			}
			if strings.HasSuffix(label, "：") {
				name := strings.TrimSuffix(label, "：")
				button := bounds(t, tt, "复制草稿："+name)
				if !nearly(before.X+before.W/2, button.X+button.W/2) || !nearly(centerY(before), centerY(button)) {
					t.Fatalf("字段标题 %q 未与复制按钮中心对齐：%v %v", label, before, button)
				}
			}
			tt.SetClipboard("")
			tt.ClickAt(icon.X+icon.W/2, centerY(icon))
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
			if tt.Clipboard() == "" {
				t.Fatalf("点击 %s 的图标没有复制", label)
			}
			notice := bounds(t, tt, "复制成功")
			if !nearly(notice.X+notice.W/2, float32(size[0])/2) || !nearly(centerY(notice), float32(size[1])/2) {
				t.Fatalf("窗口 %v 中提示没有居中：%+v", size, notice)
			}
		}
		tt.Advance(2 * time.Second)
		tt.Frame()
		if _, ok := tt.Find("复制成功"); ok {
			t.Fatal("提示应自动消失")
		}
	}
}

// 重复复制覆盖上一条，不打断键盘输入，也不拦截提示下方的点击。
func TestNetworkCopyNoticePassThroughAndReplace(t *testing.T) {
	resetLocaleForTest(t)
	var clicks int
	tt := ui.NewTester(func(c *ui.Context) {
		useTheme(c)
		ui.Column(c).Fill().Center().Children(func() {
			ui.Button(c, "测试复制").OnClick(func() {
				clicks++
				addr := "192.0.2.1"
				if clicks > 1 {
					addr = "192.0.2.2"
				}
				copyWithNotice(c, addr, addr)
			})
		})
		networkCopyNotices(c)
	}, 440, 260)
	tt.ClickAt(220, 130)
	tt.Advance(time.Second)
	tt.Frame()
	if !tt.HasText("192.0.2.1") {
		t.Fatal("第一次复制后没有看到地址")
	}
	tt.ClickAt(220, 130)
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	if clicks != 2 || tt.Clipboard() != "192.0.2.2" || tt.HasText("192.0.2.1") || !tt.HasText("192.0.2.2") {
		t.Errorf("未更新到第二次复制内容：%d %v", clicks, tt.Texts())
	}
	tt.Advance(time.Second)
	tt.Frame()
	if _, ok := tt.Find("复制成功"); ok {
		t.Fatal("鼠标停留时提示未自动消失")
	}
}

func TestNetworkCopySkipsEmptyValues(t *testing.T) {
	resetLocaleForTest(t)
	app := newLayoutApp(t)
	ad := app.currentAdapter()
	ad.DNS = ad.DNS[:1]
	useAdapters(app, []netcfg.Adapter{ad})
	app.adoptAdapter(app.currentAdapter())
	app.Form.Gateway = ""
	tt := ui.NewTester(app.MainView, 1020, 620)
	tt.SetClipboard("保留")
	for _, label := range []string{"备用 DNS", "默认网关："} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		if _, ok := tt.Find("复制图标"); ok || tt.HasText("复制成功") {
			t.Fatalf("无值字段 %s 出现了复制提示", label)
		}
		if tt.Clipboard() != "保留" {
			t.Fatalf("%q 把缺失值或占位符写入剪贴板", label)
		}
	}
}
