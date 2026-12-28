package ui

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"netshift/internal/configsvc"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/netdiag"
)

// 主界面也有“静态 IP”，只核对浮层实际显示的内容。
func checkApplyNoticeText(t *testing.T, tt *ui.Tester, want ...string) {
	t.Helper()
	texts := tt.Texts()
	i := slices.Index(texts, "操作提示")
	if i < 0 || !slices.Equal(texts[i+1:], want) {
		t.Fatalf("成功提示 %q，预期 %q", texts[i+1:], want)
	}
}

func TestApplyChangeNotice(t *testing.T) {
	resetLocaleForTest(t)
	resetAppearanceForTest(t)
	for _, tc := range []struct {
		name          string
		width, height int
		before, after string
	}{
		{"static", 1020, 620, "192.0.2.15", "192.0.2.99"},
		{"dhcp", 680, 540, "192.0.2.99", "192.0.2.15"},
		{"same", 1560, 900, "192.0.2.99", "192.0.2.99"},
		{"long", 680, 540, "192.168.100.201", "192.168.100.202"},
		{"overflow", 680, 540, "192.168.100.201", "192.168.100.202"},
		{"dns", 1020, 620, "192.0.2.15", "192.0.2.15"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := newLayoutApp(t)
			before := staticEth([]string{tc.before}, []string{"255.255.255.0"}, []string{"192.0.2.1"}, []string{"192.0.2.53"})
			after := staticEth([]string{tc.after}, before.Masks, before.Gateways, []string{"192.0.2.53", "192.0.2.54"})
			before.Name, after.Name = "WLAN", "WLAN"
			if tc.name == "long" {
				before.Name = "Ethernet 2 (USB Gigabit Network Adapter for the office)"
				after.Name = before.Name
			}
			if tc.name == "overflow" {
				before.Name = "Ethernet 2 (USB Gigabit Network Adapter for the office) - " + strings.Repeat("研发办公室", 9) + " - LAN 5"
				after.Name = before.Name
			}
			before.DHCP = tc.name != "dhcp" && tc.name != "dns"
			after.DHCP = tc.name == "dhcp"
			req := netcfg.Request{Adapter: after.Name, IPv4: after.IPv4, Masks: after.Masks,
				Gateways: []model.Gateway{{Addr: after.Gateways[0]}}, DNS: after.DNS}
			if tc.name == "dns" {
				req = netcfg.Request{Adapter: after.Name, AddressMode: model.ModeKeep, DNS: after.DNS}
			}
			target := configsvc.FullTarget(req)
			out := configsvc.Outcome{PreWrite: before, Written: true, Changed: true}
			if after.DHCP {
				target = configsvc.FullTarget(netcfg.Request{Adapter: after.Name, DHCP: true, DNSMode: model.ModeKeep})
				out.Lease = configsvc.LeaseResult{AdapterName: after.Name, Adapter: after, Found: true,
					Status: configsvc.LeaseVerified, IP: tc.after, Switched: true}
			} else {
				out.Result = configsvc.Result{AdapterName: after.Name, Adapter: after, Found: true,
					Status: configsvc.StatusVerified, Diff: configsvc.Compare(target, after)}
			}
			job := applyJob{plan: configsvc.Plan{Intent: configsvc.Intent{Target: target, Source: "表单"}}}
			report := applyReport{done: "已应用配置到 [" + after.Name + "]", log: "测试记录"}
			tt := ui.NewTester(app.MainView, tc.width, tc.height)
			app.applyOutcome(out, job, report)
			tt.Frame()
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
			if !strings.Contains(app.statusText(), "network_config.log 已记录") || slices.Contains(tt.Texts(), strings.TrimPrefix(app.statusText(), "✓ ")) {
				t.Fatalf("完整结果未与提示分开：%s", app.statusText())
			}
			box := bounds(t, tt, "操作提示")
			if bar := bounds(t, tt, app.statusText()); bar.Y <= box.Y+box.H {
				t.Fatalf("完整记录应位于弹窗下方的状态栏：%v %v", box, bar)
			}
			zoom := mainWindowZoom(float32(tc.width), float32(tc.height))
			t.Logf("成功提示 %.0f × %.0f DIP", box.W/zoom, box.H/zoom)
			if box.W > 270*zoom || box.H > 70*zoom || !nearly(box.X+box.W/2, float32(tc.width)/2) ||
				!nearly(centerY(box), float32(tc.height)/2) {
				t.Fatalf("提示未保持紧凑居中：%v", box)
			}
			want := []string{"DHCP", tc.before, "静态 IP", tc.after}
			switch tc.name {
			case "dhcp":
				want = []string{"静态 IP", tc.before, "DHCP", tc.after}
			case "same":
				want = []string{"静态 IP", tc.after}
			case "dns":
				want = []string{"DNS 已更新", "192.0.2.53, 192.0.2.54"}
			}
			checkApplyNoticeText(t, tt, want...)
			if !strings.Contains(app.statusText(), after.Name) {
				t.Fatalf("状态栏缺少完整网卡名：%s", app.statusText())
			}
			inside := func(text string) ui.Rect {
				t.Helper()
				r := bounds(t, tt, text)
				if r.W < 1 || r.X < box.X || r.X+r.W > box.X+box.W || r.Y < box.Y || r.Y+r.H > box.Y+box.H {
					t.Fatalf("文字越界：%s %v %v", text, box, r)
				}
				return r
			}
			current := inside(want[len(want)-1])
			if len(want) == 4 {
				old := inside(tc.before)
				if old.Y+old.H >= current.Y || !nearly(old.X, current.X) {
					t.Fatalf("新旧 IP 未按上旧下新对齐：%v %v", old, current)
				}
			} else if tc.name == "dns" && inside(want[0]).Y >= current.Y {
				t.Fatal("DNS 结果应位于标题下方")
			}
			tt.Advance(3 * time.Second)
			tt.Frame()
			if tt.HasText("操作提示") {
				t.Fatal("成功提示没有自动消失")
			}
		})
	}
}

func TestApplyNoticeRequiresVerifiedReadback(t *testing.T) {
	ad := appliedEth()
	req := targetReq()
	target := configsvc.FullTarget(req)
	for _, tc := range []struct {
		name string
		edit func(*configsvc.Outcome)
	}{
		{"failed", func(o *configsvc.Outcome) { o.Err = errors.New("写入失败") }},
		{"partial", func(o *configsvc.Outcome) { o.Result.Status = configsvc.StatusPartialVerified }},
		{"late", func(o *configsvc.Outcome) { o.Result.Late = true }},
		{"replaced", func(o *configsvc.Outcome) { o.Result.Replaced = true }},
		{"waiting", func(o *configsvc.Outcome) {
			o.Lease = configsvc.LeaseResult{Switched: true, Status: configsvc.LeaseWaiting}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := configsvc.Outcome{PreWrite: ad, Written: true,
				Result: configsvc.Result{Adapter: ad, AdapterName: ad.Name, Found: true, Status: configsvc.StatusVerified}}
			tc.edit(&out)
			if _, ok := verifiedChange(out, target); ok {
				t.Fatal("异常状态不能替换成配置成功提示")
			}
		})
	}
}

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
