package ui

import (
	"fmt"
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestWorkspaceScaleStableOnResize(t *testing.T) {
	resetLocaleForTest(t)
	resetAppearanceForTest(t)
	app := newLayoutApp(t)
	app.profiles = keyboardTestProfiles()
	var zoom float32
	tt := ui.NewTester(func(c *ui.Context) {
		app.MainView(c)
		zoom = c.Zoom()
	}, 1020, 620)
	base := bounds(t, tt, "IP 地址：")
	for _, tc := range []struct {
		w, h     int
		expected float32
	}{
		{1020, 620, 1}, {1366, 768, 1.1}, {1920, 1080, 1.5}, {2560, 1440, 2.05}, {2560, 1494, 2.1}, {3440, 1440, 2.05}, {1100, 620, 1}, {1020, 620, 1},
	} {
		tt.SetSize(tc.w, tc.h)
		for i := 0; i < 3; i++ {
			tt.Frame()
			if zoom != tc.expected {
				t.Fatalf("%dx%d: zoom %.2f", tc.w, tc.h, zoom)
			}
		}
		ip := bounds(t, tt, "IP 地址：")
		mask := bounds(t, tt, "子网掩码")
		dns := bounds(t, tt, "首选 DNS")
		if ip.H < base.H*zoom*.92 || dns.Y-mask.Y > 90*zoom {
			t.Errorf("%dx%d: text and rows at %.2fx: %+v, %+v, %+v", tc.w, tc.h, zoom, ip, mask, dns)
		}
		for _, label := range []string{"预览变更", "常用方案", "网卡总览", "计算机与网卡", "配置历史", "DNS 服务器", "备用 DNS："} {
			r := bounds(t, tt, label)
			if r.X < 0 || r.Y < 0 || r.X+r.W > float32(tc.w)+1 || r.Y+r.H > float32(tc.h)+1 {
				t.Errorf("%dx%d %s out of bounds: %+v", tc.w, tc.h, label, r)
			}
		}
		if err := tt.Click("工具箱"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !tt.HasText(tr("toolbox.overview.title")) || app.work.page != pageToolbox {
			t.Fatalf("%dx%d: toolbox not active", tc.w, tc.h)
		}
		if err := tt.Click("网络配置"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if app.work.page != pageNetwork || !tt.HasText("智能粘贴") {
			t.Fatalf("%dx%d: editor not active", tc.w, tc.h)
		}
	}
}

// 在主窗中量取真实控件，不用配置常量代替最终渲染边界。
func TestWorkspaceGridAndEmptyState(t *testing.T) {
	resetLocaleForTest(t)
	resetAppearanceForTest(t)
	for _, size := range [][2]int{{780, 580}, {1020, 620}, {1366, 768}, {1920, 1080}, {2560, 1494}} {
		w, h := size[0], size[1]
		t.Run(fmt.Sprintf("%dx%d", w, h), func(t *testing.T) {
			app := newLayoutApp(t)
			tt := ui.NewTester(app.MainView, w, h)
			z := mainWindowZoom(float32(w), float32(h))
			closeEnough := func(a, b float32) bool { return math.Abs(float64(a-b)) <= float64(z) }
			title := bounds(t, tt, "常用方案")
			empty := bounds(t, tt, "还没有保存的方案")
			hint := bounds(t, tt, tr("main.presets.empty"))
			if empty.Y-title.Y-title.H < 30*z || hint.Y < empty.Y+empty.H+3*z {
				t.Errorf("空态提示贴近标题或遮挡：%+v %+v %+v", title, empty, hint)
			}
			if !closeEnough(bounds(t, tt, "子网掩码").X, bounds(t, tt, "首选 DNS").X) ||
				!closeEnough(bounds(t, tt, "默认网关").X, bounds(t, tt, "备用 DNS").X) {
				t.Error("左栏实值两列错位")
			}
			for label, value := range map[string]string{
				"子网掩码": "255.255.255.0", "默认网关": "192.168.1.1",
				"首选 DNS": "223.5.5.5", "备用 DNS": "114.114.114.114",
			} {
				caption, number := bounds(t, tt, label), bounds(t, tt, value)
				if !closeEnough(caption.X+caption.W/2, number.X+number.W/2) || number.Y <= caption.Y+caption.H {
					t.Errorf("%s 的标签和值未上下居中对齐：%+v %+v", label, caption, number)
				}
			}
			check := bounds(t, tt, "检测冲突")
			first := bounds(t, tt, "编辑 IP 地址")
			for _, label := range []string{"编辑子网掩码", "编辑默认网关", "编辑首选 DNS", "编辑备用 DNS"} {
				r := bounds(t, tt, label)
				if !closeEnough(first.X, r.X) || !closeEnough(first.W, r.W) || !closeEnough(first.H, r.H) {
					t.Errorf("%s 没有和 IP 框对齐：%+v vs %+v", label, r, first)
				}
			}
			for _, label := range []string{"选择子网前缀", "清空网关", "管理掩码快填", "管理 DNS 快填"} {
				r := bounds(t, tt, label)
				if !closeEnough(check.X, r.X) || !closeEnough(check.W, r.W) {
					t.Errorf("%s 操作列错位：%+v vs %+v", label, r, check)
				}
			}
			if check.X-first.X-first.W < 6*z {
				t.Error("输入框和操作按钮间距过小")
			}
			if app.work.LeftScroll.MaxY > 1 || app.work.RightScroll.MaxY > 1 {
				t.Errorf("首屏有多余纵向滚动：左右 %.1f %.1f", app.work.LeftScroll.MaxY, app.work.RightScroll.MaxY)
			}
			author, v := bounds(t, tt, "Crafted By OAyy"), bounds(t, tt, "vtest")
			if !closeEnough(author.Y+author.H/2, v.Y+v.H/2) || author.X+author.W > v.X-6*z || tt.HasText("网络环境") {
				t.Error("页脚署名、版本或入口异常")
			}
			app.Form.IP = "192.0.2.72"
			tt.Frame()
			if r := bounds(t, tt, "编辑 IP 地址"); !closeEnough(first.X, r.X) || !closeEnough(first.W, r.W) {
				t.Errorf("出现还原按钮时输入框移动：%+v vs %+v", r, first)
			}
			t.Logf("输入宽 %.1f，输入与操作间隔 %.1f，操作列宽 %.1f，标题到空态 %.1f", first.W, check.X-first.X-first.W, check.W, empty.Y-title.Y-title.H)
		})
	}
}
func TestWorkspaceZoomDoesNotCompoundWindowsDPI(t *testing.T) {
	app := newLayoutApp(t)
	var zoom float32
	tt := ui.NewTester(func(c *ui.Context) { app.MainView(c); zoom = c.Zoom() }, 1280, 720)
	for _, dpi := range []float32{1, 1.25, 1.5, 1.75, 2} {
		tt.SetScale(dpi)
		tt.Frame()
		if zoom != 1 {
			t.Errorf("1280x720 DIP at scale %.2f: double scaled %.2f", dpi, zoom)
		}
	}
}
