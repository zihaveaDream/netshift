//go:build windows

package ui

import (
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

func polishFixture(t *testing.T, tab int) *App {
	a := qaViewNewApp(t)
	a.version = "0.2.1"
	a.fw.tab = tab
	a.fw.view = nil
	a.fw.policy.Adapters = a.fw.policy.Adapters[:2]
	a.fw.policy.Adapters[0].Name = "VMnet8"
	a.fw.policy.Profiles[2].Active = true
	at := a.fw.policy.At
	ts := &a.fw.traffic
	ts.logEnabled, ts.logAllowOK, ts.logDenyOK = true, true, true
	ts.logProbeDone = true
	ts.logStarted, ts.logLastAt = at.Add(-time.Minute), at
	ts.logKind = fw.TrafficSourceSecurity
	a.fw.history.loaded, a.fw.history.at = true, at
	apps := []string{"本地开发服务", "系统服务", "文件同步", "数据检索服务", "本地测试代理", "文档预览"}
	names := []string{"node.exe", "svchost.exe", "sync.exe", "indexer.exe", "proxy.exe", "viewer.exe"}
	var rules []fw.Rule
	for i := 0; i < 24; i++ {
		n := i % len(names)
		port := uint16(20128 + i)
		g, flows := qaViewPortGroup("C:\\Apps\\"+names[n], names[n], uint32(i+9000), "0.0.0.0", port, fw.TCP)
		g.Process.App = apps[n]
		ts.ports = append(ts.ports, g)
		f := flows[0]
		f.At, f.Process = at.Add(-time.Duration(i)*time.Second), g.Process
		f.LocalAddr, f.RemoteAddr, f.RemotePort = "192.168.2.10", fmt.Sprintf("192.0.2.%d", i+1), 443
		f.Direction = fw.Outbound
		if i%3 == 0 {
			f.Direction = fw.Inbound
		}
		if i%4 == 3 {
			f.Direction = ""
		}
		ts.conns = append(ts.conns, trafficConnRow{Key: fmt.Sprint(i), Flow: f, StateText: "已建立", NICName: "VMnet8", NICGUID: qaViewNIC1})
		result := fw.Allow
		if i%3 == 1 {
			result = fw.Block
		}
		ev := fw.TrafficAccessEvent{Seq: uint64(24 - i), Flow: f, Result: result, SourceKind: fw.TrafficSourceSecurity, SrcAddr: f.LocalAddr, DstAddr: f.RemoteAddr, SrcPort: f.LocalPort, DstPort: f.RemotePort}
		if f.Direction == fw.Inbound {
			ev.SrcAddr, ev.DstAddr = f.RemoteAddr, f.LocalAddr
			ev.SrcPort, ev.DstPort = f.RemotePort, f.LocalPort
		}
		ts.logEvents = append([]fw.TrafficAccessEvent{ev}, ts.logEvents...)
		r := qaViewRule(fmt.Sprintf("test-%03d", i), fw.OriginNetShift, "PersistentStore", apps[n]+fmt.Sprintf(" TCP %d", port), fmt.Sprint(port), i%4 != 1)
		r.Program, r.Action = f.Process.Path, result
		rules = append(rules, r)
		if i%2 == 0 {
			a.fw.tags.ByInstance[r.Key()] = []fw.Tag{{Name: "虚拟机", Color: "#2563EB"}}
		}
		a.fw.history.items = append(a.fw.history.items, fw.Snapshot{ID: fmt.Sprint(i + 1), Name: fmt.Sprintf("本地规则备份 %02d", i+1), At: f.At, Kind: fw.Manual, Complete: true, Finished: true, Rules: []fw.Rule{r}, Status: "已备份"})
	}
	qaViewSetRules(a, rules)
	return a
}

// 使用和正式窗口相同的视图，数据均为构造值，禁止启动任何原生采集。
func TestFWAcceptPolishTables(t *testing.T) {
	for _, width := range []int{680, 1020, 1920} {
		for tab := fwPorts; tab < fwTabCount; tab++ {
			t.Run(fmt.Sprintf("%d-%d", width, tab), func(t *testing.T) {
				a := polishFixture(t, tab)
				h := map[int]int{680: 540, 1020: 620, 1920: 1080}[width]
				tt := ui.NewTester(a.MainView, width, h)
				tt.Frame()
				if dir := os.Getenv("NETSHIFT_FW_RENDER"); dir != "" {
					file, err := os.OpenFile(filepath.Join(dir, fmt.Sprintf("fw-%d-%d.png", tab, width)), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
					if err != nil {
						t.Fatal(err)
					}
					if err := png.Encode(file, tt.Image()); err != nil {
						file.Close()
						t.Fatal(err)
					}
					if err := file.Close(); err != nil {
						t.Fatal(err)
					}
				}
				if tt.HasText("NetShift › 防火墙") {
					t.Error("重复显示工作区标题")
				}
				if tab != fwPorts {
					return
				}
				buttons := []string{"配置", "规则", "详情"}
				var first ui.Rect
				for i, label := range buttons {
					r, ok := tt.Find(label)
					if !ok || r.X < 0 || r.X+r.W > float32(width)-10 {
						t.Errorf("操作按钮超出列表：%s %+v", label, r)
						continue
					}
					if i == 0 {
						first = r
					}
					if math.Abs(float64(r.Y-first.Y)) > 1 || math.Abs(float64(r.W-first.W)) > 1 {
						t.Errorf("操作行未等分对齐：%s %+v，首项 %+v", label, r, first)
					}
					tt.Move(r.X+r.W/2, r.Y+r.H/2)
					tt.Frame()
					if moved, ok := tt.Find(label); !ok || moved != r {
						t.Errorf("悬停后按钮移动：%s %v -> %v", label, r, moved)
					}
				}
			})
		}
	}
}

func TestFWAcceptPolishLogChoices(t *testing.T) {
	a := polishFixture(t, fwAccess)
	a.stopTrafficAccessSession(true)
	ts := &a.fw.traffic
	ts.logProbeDone = true
	ts.logSources = []fw.TrafficAccessSourceStatus{
		{Kind: fw.TrafficSourceSecurity, Name: "Windows 安全日志", Readable: true, Problem: "未配置筛选平台连接审核", AllowReason: "未启用成功审核", DenyReason: "未启用失败审核"},
		{Kind: fw.TrafficSourceTextLog, Name: "防火墙文本日志", Problem: "未启用防火墙文件记录", AllowReason: "未启用允许连接记录", DenyReason: "未启用丢弃记录"},
		{Kind: fw.TrafficSourceSessions, Name: "TCP 连接观测", Readable: true},
	}
	tt := ui.NewTester(a.MainView, 1020, 620)
	tt.Frame()
	if dir := os.Getenv("NETSHIFT_FW_RENDER"); dir != "" {
		file, err := os.OpenFile(filepath.Join(dir, "access-disabled.png"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(file, tt.Image()); err != nil {
			file.Close()
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if ts.logEnabled || ts.logMon != nil || !tt.HasText("未开启") {
		t.Fatal("未确认即开启或状态不明确")
	}
	if err := tt.Click("开启连接观测"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("不记录阻止事件") || !tt.HasText("确认开启") || ts.logEnabled || ts.logMon != nil {
		t.Fatal("缺少观测范围说明，或跳过了确认")
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ts.logEnabled || ts.logMon != nil || a.fwTop() != nil {
		t.Fatal("取消后存在后台记录或未关闭确认窗口")
	}
	f := fw.Flow{Protocol: fw.TCP, LocalAddr: "127.0.0.1", RemoteAddr: "127.0.0.1", LocalPort: 55000, RemotePort: 8080}
	ev := fw.TrafficAccessEvent{SourceKind: fw.TrafficSourceSessions, Result: fw.TrafficEstablished, Flow: f}
	if trafficResultLabel(ev.Result) != "已建立" || eventCandidateFlow(ev, fw.Inbound).LocalPort != 55000 {
		t.Fatal("连接观测被误作放行或丢失本地视角")
	}
}

func TestFWAcceptPolishClosedAndLoopback(t *testing.T) {
	a := polishFixture(t, fwConnections)
	_, name, inferred := a.trafficResolveFlowNIC(fw.Flow{LocalAddr: "::1"}, nil)
	if name != "本机回环" || inferred {
		t.Fatalf("回环被误标为网卡：%q", name)
	}
	ts := &a.fw.traffic
	ts.conns = ts.conns[:2]
	ts.conns[1].Released = true
	ts.conns[1].StateText = "等待回收（TIME-WAIT）"
	tt := ui.NewTester(a.MainView, 1020, 620)
	tt.Frame()
	if a.fwView().Shown != 1 || tt.HasText("等待回收") {
		t.Fatal("已释放记录混入默认活动连接")
	}
	if err := tt.Click("显示回收中（1）"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.fwView().Shown != 2 || !tt.HasText("等待回收") {
		t.Fatal("无法按需查看回收中的端点")
	}
}

func TestFWAcceptPolishRulePaging(t *testing.T) {
	a := polishFixture(t, fwRules)
	rules := make([]fw.Rule, 882)
	for i := range rules {
		rules[i] = qaViewRule(fmt.Sprintf("id-%d", i), fw.OriginWindows, "PersistentStore", fmt.Sprintf("演练规则 %04d", i), "443", false)
	}
	qaViewSetRules(a, rules)
	tt := ui.NewTester(a.MainView, 1020, 620)
	tt.Frame()
	if a.fwView().Total != 882 || !tt.HasText("演练规则 0000") || tt.HasText("演练规则 0881") {
		t.Fatal("总数与首屏不匹配")
	}
	if err := tt.Click("末页"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("演练规则 0881") {
		t.Fatal("末页不可达")
	}
	v := a.fwView()
	v.Query = "演练规则 0100"
	v.ResetScroll()
	tt.Frame()
	if v.Shown != 1 || !tt.HasText("演练规则 0100") {
		t.Fatal("筛选被当前页截断")
	}
}
