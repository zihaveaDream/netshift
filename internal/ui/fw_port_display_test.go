//go:build windows

package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

func portDisplayFixture(t *testing.T) *App {
	a := qaViewNewApp(t)
	a.version = "0.2.2"
	s := &a.fw
	s.policy = qaTrafficBasePolicy()
	s.policy.Profiles[0].Interfaces = []string{qaTrafficWifiGUID, qaTrafficVMGUID}
	s.policy.Profiles = append(s.policy.Profiles, fw.Profile{Name: fw.Domain, Enabled: true}, fw.Profile{Name: fw.Public, Enabled: true})
	s.traffic.adapters = append([]fw.Adapter(nil), s.policy.Adapters...)
	for i, port := range []uint16{443, 3000, 5000, 8080} {
		host := "0.0.0.0"
		if port == 5000 {
			host = "127.0.0.1"
		}
		name := []string{"nginx.exe", "node.exe", "python.exe", "chrome.exe"}[i]
		g, _ := qaViewPortGroup("C:/Apps/"+name, name, uint32(1000+i), host, port, fw.TCP)
		s.traffic.ports = append(s.traffic.ports, g)
	}
	allow := qaTrafficRule("allow", "放行服务", fw.TCP, "443,8080", fw.Any, fw.Allow, true)
	deny := qaTrafficRule("deny", "隔离测试网", fw.TCP, "8080,3000", fw.Any, fw.Block, true)
	deny.Interfaces = []string{qaTrafficVMGUID}
	limited := qaTrafficRule("limited", "限定来源", fw.TCP, "3000", "192.0.2.0/24", fw.Allow, true)
	limited.Interfaces = []string{qaTrafficWifiGUID}
	s.policy.ActiveRules = []fw.Rule{allow, deny, limited}
	return a
}

func TestFWAcceptPortFastAndRetry(t *testing.T) {
	a := portDisplayFixture(t)
	s := &a.fw
	full := s.policy
	s.policy = fw.Policy{}
	s.traffic.portsLoading = true
	s.traffic.portsAt = time.Time{}
	s.reading = true
	tt := ui.NewTester(a.MainView, 1020, 620)
	tt.Frame()
	if tt.HasText("正在读取") || tt.HasText("读取中") || tt.HasText("当前没有监听端口") {
		t.Fatal("首屏在端口列表返回前出现了过渡提示")
	}
	tt.Advance(150 * time.Millisecond)
	s.traffic.portsLoading = false
	s.traffic.portsAt = tt.Now()
	s.policy = full
	tt.Frame()
	if !tt.HasText("仅特定 IP 访问") || tt.HasText("正在读取") {
		t.Fatal("快速读数应直接显示判定")
	}
	tt.Advance(time.Second)
	if tt.HasText("正在读取") || !s.traffic.portDeadline.IsZero() {
		t.Fatal("过期的延时重绘影响了已完成的页面")
	}
	s.reading = false
	s.policyErr = "读取权限不足"
	tt.Frame()
	if !tt.HasText("权限未知") || tt.HasText("允许外部访问") || !tt.HasText("仅本机访问") {
		t.Fatal("全局策略读取失败时展示了过期结果或丢失本机回环")
	}
	// 离线验证重读按钮的事件绑定：使用现有的未完成采样，禁止启动真实系统查询。
	a.closed = false
	defer func() { a.closed = true }()
	s.reading = true
	s.traffic.portsLoading = true
	s.traffic.portsLoadCtx = s.viewCtx
	if err := tt.Click("重新读取"); err != nil {
		t.Fatal(err)
	}
	if !s.traffic.portsAgain {
		t.Fatal("重读请求未进入采集队列")
	}
}

func TestFWAcceptPortDetailLastRead(t *testing.T) {
	for _, size := range [][2]int{{680, 540}, {1020, 620}, {1560, 900}} {
		for name, change := range map[string]func(*fwTrafficState){
			"进程退出": func(ts *fwTrafficState) { ts.ports = nil },
			"绑定变化": func(ts *fwTrafficState) { ts.ports[0].Bindings[0].Flow.LocalAddr = "10.0.0.6" },
			"同名换卡": func(ts *fwTrafficState) { ts.adapters[0].GUID = "55555555-5555-5555-5555-555555555555" },
		} {
			t.Run(fmt.Sprintf("%s-%d", name, size[0]), func(t *testing.T) {
				a := portDisplayFixture(t)
				ts := &a.fw.traffic
				a.openPortNICDetail(ts.ports[0], ts.adapters[0])
				dlg := a.fwTop()
				tt := ui.NewTester(a.MainView, size[0], size[1])
				tt.Frame()
				if dlg.Error != "" || !tt.HasText(portRuleAllow) {
					t.Fatalf("原网卡判断已失效：%q", dlg.Error)
				}
				change(ts)
				a.fw.policy.ActiveRules = nil
				tt.Frame()
				if !strings.Contains(dlg.Error, "保留最后一次读取的详情") || !tt.HasText(portRuleAllow) || !tt.HasText("10.0.0.5") {
					t.Fatalf("详情未保留最后一次有效值：%v", tt.Texts())
				}
				captureFWDialog(t, tt, fmt.Sprintf("port-stale-%s-%d", name, size[0]))
				// 背景表格也有“配置”。按弹窗的可访问名称定位，并确认与关闭按钮同行。
				closeBox := bounds(t, tt, "关闭")
				for _, label := range []string{"网卡详情配置", "网卡详情关联规则"} {
					box := bounds(t, tt, label)
					if box.X < closeBox.X+closeBox.W || box.X+box.W > float32(size[0]) ||
						box.Y > closeBox.Y+closeBox.H/2 || box.Y+box.H < closeBox.Y+closeBox.H/2 {
						t.Fatalf("未定位弹窗操作区：%s %+v", label, box)
					}
					if err := tt.Click(label); err != nil {
						t.Fatal(err)
					}
					tt.Frame()
					if a.fwTop() != dlg || ts.quickCheckSeq != 0 || ts.quickCheckStop != nil || a.fw.tab != fwPorts || a.fw.writing {
						t.Fatalf("已失效的 %s 仍触发了操作", label)
					}
				}
				if err := tt.Click("关闭"); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if a.fwTop() != nil {
					t.Fatal("同组关闭按钮未响应")
				}
			})
		}
	}
}

func TestFWAcceptQuickSourceValidationOnBlur(t *testing.T) {
	for _, size := range [][2]int{{680, 540}, {1020, 620}, {1560, 900}} {
		t.Run(fmt.Sprint(size[0]), func(t *testing.T) {
			a := portDisplayFixture(t)
			a.fw.policy.Adapters[1].Name = a.fw.policy.Adapters[0].Name
			ads := a.fwConnectedAdapters()
			g := a.fw.traffic.ports[0]
			a.fwOpenQuick(fw.Request{Origin: a.quickOriginsForGroup(g, "")})
			d := a.fwQuickDraft()
			tt := ui.NewTester(a.MainView, size[0], size[1])
			tt.Frame()
			first, second := fwAdapterDisplayName(ads[0], ads), fwAdapterDisplayName(ads[1], ads)
			if first == second || !tt.HasText(first) || !tt.HasText(second) {
				t.Fatalf("重名网卡未直接区分：%s / %s", first, second)
			}
			for _, cmd := range []string{"目标权限 " + first, "仅允许指定 IP/网段"} {
				if err := tt.Click(cmd); err != nil {
					t.Fatal(err)
				}
			}
			tt.Frame()
			if tt.HasText("请填写允许访问的 IP 或网段。") || d.previewBlocker == "" {
				t.Fatal("尚未输入时应禁用预览，暂不显示红色错误")
			}
			field := "允许来源 IP 或网段 " + first
			box := bounds(t, tt, field)
			tt.ClickAt(box.X+12, box.Y+box.H/2)
			tt.Type("192.0.2.999")
			tt.Frame()
			if !tt.Focused(field) || tt.HasText("地址格式无效") || d.previewBlocker == "" || d.advancedBlocker == "" {
				t.Fatal("输入期间提示过早，或无效输入未阻止预览和高级转换")
			}
			tt.Key(0, ui.KeyTab)
			tt.Frame()
			if !tt.HasText("地址格式无效") {
				t.Fatal("输入框失焦后缺少错误原因")
			}
			tt.ClickAt(box.X+12, box.Y+box.H/2)
			tt.Key(ui.Cmd, ui.KeyA)
			tt.Type("192.0.2.42")
			tt.Frame()
			if tt.HasText("地址格式无效") || d.previewBlocker != "" || d.advancedBlocker != "" {
				t.Fatalf("改正来源后未即时恢复：%s", d.previewBlocker)
			}
			captureFWDialog(t, tt, fmt.Sprintf("quick-source-%d", size[0]))
		})
	}
}

func TestFWAcceptPortAccessWording(t *testing.T) {
	test := func(f trafficFamilyVerdict, want string) {
		t.Helper()
		label, _ := trafficFamilyLabel(trafficPortGroup{}, f, fw.Private)
		if label != want {
			t.Errorf("%s：%s，期望 %s", f.Status, label, want)
		}
	}
	test(trafficFamilyVerdict{Status: fw.VerdictBlock}, "禁止全部外部访问")
	test(trafficFamilyVerdict{Status: fw.VerdictProtOff}, "防火墙已关闭")
	test(trafficFamilyVerdict{Status: "未绑定"}, "此网卡未监听")
	test(trafficFamilyVerdict{Status: fw.VerdictMixed, DefaultInbound: fw.Block}, "部分情况允许访问")
	test(trafficFamilyVerdict{Status: fw.VerdictMixed, DefaultInbound: fw.Allow}, "部分情况禁止访问")
	test(trafficFamilyVerdict{Status: fw.VerdictMixed, Verdict: fw.Verdict{Related: []fw.Related{{Category: fw.RelApplicable, Rule: fw.Rule{Action: fw.Allow}}}}}, "访问可能受限")
	nv := trafficNICVerdict{Fams: []trafficFamilyVerdict{{Family: fw.IPv4, Status: fw.VerdictAllow}, {Family: fw.IPv6, Status: fw.VerdictDefBlock}}}
	if label, _ := trafficNICLabel(trafficPortGroup{}, nv); label != "IPv4 和 IPv6 权限不同" {
		t.Fatalf("双栈文案：%s", label)
	}
}

func TestFWAcceptPortFailurePaged(t *testing.T) {
	a := portDisplayFixture(t)
	s := &a.fw
	s.policy.Adapters[0].Problem = "网络配置读取失败"
	for i := 0; i < 55; i++ {
		g, _ := qaViewPortGroup("C:/Apps/service.exe", "service.exe", 900, "0.0.0.0", uint16(10000+i), fw.TCP)
		s.traffic.ports = append(s.traffic.ports, g)
	}
	a.fwView().Sort = "port"
	tt := ui.NewTester(a.MainView, 680, 540)
	tt.Frame()
	captureFWDialog(t, tt, "status-failed-paged-680")
	if !tt.HasText("部分访问权限读取失败") || !tt.HasText("重新读取") || !tt.HasText("下页") {
		t.Fatal("窄窗口分页时缺少错误提示或页面操作")
	}
	message, details, pager := bounds(t, tt, "部分访问权限读取失败"), bounds(t, tt, "查看原因"), bounds(t, tt, "下页")
	if message.W < 10*hintSize || message.X+message.W > details.X || details.Y+details.H > pager.Y {
		t.Fatalf("错误提示受到分页栏挤压：%v %v %v", message, details, pager)
	}
}

func TestFWAcceptPortDisplayStates(t *testing.T) {
	for _, wh := range [][2]int{{680, 540}, {1020, 620}, {1560, 900}} {
		w, h := wh[0], wh[1]
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			a := portDisplayFixture(t)
			s := &a.fw
			full := s.policy
			s.reading = true
			s.policy = fw.Policy{}
			tt := ui.NewTester(a.MainView, w, h)
			capture := func(label string) {
				t.Helper()
				tt.Frame()
				captureFWDialog(t, tt, fmt.Sprintf("status-%s-%d", label, w))
			}
			checkQuiet := func() {
				t.Helper()
				for _, str := range []string{"正在读取", "读取中", "正在解析", "候选", "预判", "当前没有监听端口"} {
					if tt.HasText(str) {
						t.Errorf("短时等待或最终结果不应显示 %q", str)
					}
				}
			}
			tt.Frame()
			checkQuiet()
			tt.Advance(499 * time.Millisecond)
			checkQuiet()
			if tt.HasText("node.exe") || tt.HasText("—") {
				t.Error("500 毫秒内不应闪现占位行")
			}
			tt.Advance(time.Millisecond)
			capture("slow")
			if qaViewCountText(tt.Texts(), "正在读取防火墙策略…") != 1 || !tt.HasText("node.exe") || !tt.HasText("—") || !tt.HasText("仅本机访问") {
				t.Fatalf("慢加载应显示一个底部提示、端口信息、占位和回环结果：%v", tt.Texts())
			}
			if bounds(t, tt, "正在读取防火墙策略…").Y < bounds(t, tt, "chrome.exe").Y {
				t.Error("策略提示应在列表下方")
			}
			s.policy = full
			s.traffic.nicCache = nil
			s.showReading = true // 后台仍在核对其他数据。
			capture("ready")
			checkQuiet()
			for _, label := range []string{"允许外部访问", "仅特定 IP 访问", "仅本机访问"} {
				if !tt.HasText(label) {
					t.Errorf("缺少结果：%s", label)
				}
			}
			if w < 750 {
				a.fwView().Filters["nicGUID"] = qaTrafficVMGUID
				tt.Frame()
			}
			if !tt.HasText("禁止外部访问") {
				t.Fatal("VMnet8 应显示阻止规则")
			}
			s.reading, s.showReading = false, false
			s.policy.Adapters[1].Problem = "测试网络配置读取失败"
			s.policy.Version = "partial"
			capture("partial")
			if !tt.HasText("权限未知") || !tt.HasText("仅本机访问") || !tt.HasText("部分访问权限读取失败") {
				t.Fatalf("应保留可用网卡和回环结果：%v", tt.Texts())
			}
			reason, retry := bounds(t, tt, "查看原因"), bounds(t, tt, "重新读取")
			if reason.X+reason.W > retry.X || retry.X+retry.W > float32(w) || reason.Y < bounds(t, tt, "chrome.exe").Y {
				t.Fatalf("底部操作越界或重叠：%v %v", reason, retry)
			}
			if err := tt.Click("查看原因"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !tt.HasText("VMnet8") || !tt.HasText("测试网络配置读取失败") {
				t.Fatal("缺少失败网卡和具体原因")
			}
			a.fwPop()
			delete(a.fwView().Filters, "nicGUID")
			tt.Frame()
			if !tt.HasText("允许外部访问") || !tt.HasText("仅特定 IP 访问") {
				t.Fatal("异常网卡影响了正常的 Wi-Fi 判定")
			}
			s.policy.Adapters[1].Problem = ""
			s.policy.Version = "recovered"
			tt.Frame()
			if tt.HasText("权限未知") || tt.HasText("查看原因") || tt.HasText("重新读取") {
				t.Fatal("恢复后未清除失败提示")
			}
		})
	}
}
