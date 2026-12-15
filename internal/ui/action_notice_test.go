package ui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"netshift/internal/netcfg"
	"netshift/internal/netdiag"
)

func TestManualConflictResultNotice(t *testing.T) {
	resetLocaleForTest(t)
	for _, tc := range []struct {
		name, ip, detail string
		result           netdiag.ConflictResult
	}{
		{"未发现冲突", "192.0.2.10", "192.0.2.10 未检测到冲突", netdiag.ConflictResult{}},
		{"占用", "192.0.2.11", "检测到 IP 冲突：192.0.2.11 已被设备 02-00-00-00-00-01 占用（ARP）", netdiag.ConflictResult{Occupied: true, MAC: "02-00-00-00-00-01"}},
		{"响应", "192.0.2.12", "检测到 IP 冲突：192.0.2.12 有主机响应（ICMP 7 ms）", netdiag.ConflictResult{Occupied: true, RTT: 7 * time.Millisecond}},
		{"失败", "192.0.2.13", "检测失败：192.0.2.13，读取失败", netdiag.ConflictResult{Err: errors.New("读取失败")}},
		{"输入无效", "999.1.2.3", "请先填写合法的 IPv4 地址", netdiag.ConflictResult{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := newLayoutApp(t)
			app.Form.IP = tc.ip
			checked := ""
			app.Apply.checkConflict = func(ip string, _ map[string]bool, _ time.Duration) netdiag.ConflictResult {
				checked = ip
				return tc.result
			}
			tt := ui.NewTester(app.MainView, 1020, 620)
			if err := tt.Click("检测冲突"); err != nil {
				t.Fatal(err)
			}
			waitIdle(t, app)
			tt.Frame()
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
			want := tc.ip
			if tc.name == "输入无效" {
				want = ""
			}
			if checked != want || !strings.Contains(app.statusText(), tc.detail) || app.Form.IP != tc.ip || app.Apply.Pending != nil {
				t.Fatalf("检测目标 %q，状态 %q，草稿 %q", checked, app.statusText(), app.Form.IP)
			}
			box := bounds(t, tt, "操作提示")
			detail := bounds(t, tt, tc.detail)
			if !nearly(box.X+box.W/2, 510) || !nearly(centerY(box), 310) || detail.W < 10 || detail.X+detail.W > box.X+box.W+1 || detail.Y+detail.H > box.Y+box.H+1 {
				t.Errorf("提示未居中或正文越界：%v %v", box, detail)
			}
			tt.Advance(4 * time.Second)
			tt.Frame()
			if _, ok := tt.Find("操作提示"); ok {
				t.Fatal("超时后提示仍在或重复出现")
			}
		})
	}
}

func TestActionNoticeRoutingAndSilentUpdates(t *testing.T) {
	resetLocaleForTest(t)
	app := newLayoutApp(t)
	tt := ui.NewTester(app.MainView, 1020, 620)
	app.setStatus("✓ 后台更新")
	app.async("初始化", func() (string, error) { return "自动读取完成", nil })
	waitIdle(t, app)
	tt.Frame()
	if tt.HasText("操作提示") {
		t.Fatal("被动更新弹出了提示")
	}
	app.runPortProbe("", 0)
	tt.Frame()
	if tt.HasText("操作提示") {
		t.Fatal("诊断窗口的提示出现在主窗")
	}
	child := ui.NewTester(func(c *ui.Context) {
		useTheme(c)
		app.windowNotices(c, "diag")
	}, 680, 600)
	if !child.HasText("操作提示") || !child.HasText("请填写目标主机或 IP") {
		t.Fatal(child.Texts())
	}
	if err := tt.Click("清空网关"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Form.Gateway != "" || !tt.HasText("操作提示") || !tt.HasText("已清空网关") {
		t.Fatal("清空网关没有反馈")
	}
	app.setActionStatus("main", "测试", "⚠ 保存未完成")
	tt.Frame()
	if tt.HasText("已清空网关") || !tt.HasText("保存未完成") {
		t.Fatal("新结果未替换旧结果")
	}
}

func TestActionNoticeButtons(t *testing.T) {
	resetLocaleForTest(t)
	app := newLayoutApp(t)
	app.src.adapters = func() ([]netcfg.Adapter, error) { return nil, errors.New("测试读取失败") }
	tt := ui.NewTester(app.MainView, 1020, 620)
	click := func(label, title string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
		box := bounds(t, tt, "操作提示")
		text := bounds(t, tt, title)
		if text.X < box.X || text.Y < box.Y || text.Y+text.H > box.Y+box.H+1 {
			t.Fatalf("%s 结果未显示在弹窗内：%v %v", label, box, text)
		}
	}
	click("刷新", "刷新网卡")
	if !tt.HasText("测试读取失败") {
		t.Fatal("手动刷新未返回错误原因")
	}
	click("/16", "已填入子网掩码 255.255.0.0（仅表单草稿，未写入系统）")
	if app.Form.Mask != "255.255.0.0" {
		t.Fatal("快填未更新草稿")
	}
	app.openPresets()
	tt.Frame()
	app.Pre.Name = "办公测试方案"
	tt.Frame()
	click(tr("presets.save_as"), "已另存为方案 办公测试方案")
	if app.profileNamed("办公测试方案") == nil {
		t.Fatal("未保存方案")
	}
}

func TestActionNoticeSeverityAndExpiry(t *testing.T) {
	a := newLayoutApp(t)
	for status, want := range map[string]string{"✓ 完成": "success", "⚠ 部分完成": "warning", "✗ 失败": "error", "无需更改": "info"} {
		a.setActionStatus("main", "操作", status)
		if got := a.notices["main"].toast.Type; got != want {
			t.Errorf("%q 的类型为 %s", status, got)
		}
	}
	stale := a.notices["main"]
	stale.expires = time.Now().Add(-time.Second)
	a.notices["main"] = stale
	tt := ui.NewTester(a.MainView, 1020, 620)
	if tt.HasText("操作提示") || len(a.notices) != 0 {
		t.Fatal("过期结果不应在窗口恢复时重放")
	}
}
