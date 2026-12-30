//go:build windows

package ui

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

func captureFWDialog(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("NETSHIFT_FW_RENDER")
	if dir == "" {
		return
	}
	file, err := os.OpenFile(filepath.Join(dir, name+".png"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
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

func TestFWAcceptDialogLayouts(t *testing.T) {
	for _, width := range []int{680, 1020, 1560} {
		height := map[int]int{680: 540, 1020: 620, 1560: 900}[width]
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			a := polishFixture(t, fwPorts)
			g, flows := qaViewPortGroup(`C:\Programs\`+strings.Repeat("DevelopmentTools", 5)+`\node.exe`, "node.exe", 1234, "0.0.0.0", 20128, fw.TCP)
			tt := ui.NewTester(a.MainView, width, height)
			zoom := mainWindowZoom(float32(width), float32(height))
			check := func(name string, actions ...string) {
				t.Helper()
				tt.Frame()
				tt.Frame()
				if d := a.fwTop(); d != nil && d.Drawer {
					box := bounds(t, tt, "右侧面板："+d.Title)
					if box.X < 40*zoom || box.Y != 0 || box.X+box.W != float32(width) || box.H != float32(height) {
						t.Errorf("%s: 侧栏未贴右对齐或高度不稳定: %+v", name, box)
					}
				}
				captureFWDialog(t, tt, fmt.Sprintf("%s-%d", name, width))
				var end float32
				for _, action := range actions {
					r, ok := tt.Find(action)
					if !ok || r.X < end || r.W <= 0 || r.Y < 0 || r.X+r.W > float32(width) || r.Y+r.H > float32(height) {
						t.Errorf("%s: %s 超出窗口或遮挡：%+v", name, action, r)
					}
					end = r.X + r.W
				}
			}
			a.fw.traffic.ports = append(a.fw.traffic.ports, g)
			a.fwOpenQuick(fw.Request{Origin: flows, Kind: fw.Change})
			check("quick", "取消", "高级编辑", "预览变更")
			if err := tt.Click("程序信息"); err != nil {
				t.Fatal(err)
			}
			check("quick-program", "关闭")
			path, ok := tt.Find(flows[0].Process.Path)
			if !ok || path.H < 2*hintSize || path.X+path.W > float32(width)-52 {
				t.Errorf("长路径未完整换行：%+v", path)
			}
			a.fwPop()
			tt.Frame()
			var peer ui.Rect
			for _, label := range []string{"全部设为仅本机", "全部保持原值"} {
				r, ok := tt.Find(label)
				if !ok || r.W < (7*bodySize+24)*zoom || r.H < buttonH*zoom-0.5 || r.X+r.W > float32(width)-32*zoom {
					t.Errorf("按钮文字空间不足：%s %+v", label, r)
				}
				if peer.W > 0 && (r.W != peer.W || r.Y != peer.Y || r.X < peer.X+peer.W+6*zoom) {
					t.Errorf("同组按钮尺寸或间距异常：%+v、%+v", peer, r)
				}
				peer = r
			}
			if err := tt.Click("目标权限 VMnet8"); err != nil {
				t.Fatal(err)
			}
			if err := tt.Click("仅允许指定 IP/网段"); err != nil {
				t.Fatal(err)
			}
			check("quick-ip", "取消", "高级编辑", "预览变更")
			a.fwCloseAll()
			a.openPortNICDetail(g, a.fw.policy.Adapters[0])
			check("nic", "关闭", "网卡详情关联规则", "网卡详情配置")
			a.fwCloseAll()
			a.fwOpenProfiles()
			check("profiles", "关闭", "预览变更")
			if err := tt.Click("专用网络调整"); err != nil {
				t.Fatal(err)
			}
			check("profile-edit", "关闭", "预览变更")
			if _, ok := tt.Find("专用网络默认入站"); !ok {
				t.Fatal("当前网络未展开编辑控件")
			}
			a.fwCloseAll()
			a.fwOpenRuleDetail(a.fw.policy.Rules[0].Key())
			check("rule", "关闭", "关联端口", "编辑规则")
			if err := tt.Click("查看原始条件与判定依据"); err != nil {
				t.Fatal(err)
			}
			if !tt.HasText("策略存储区") {
				t.Fatal("展开后缺少原始策略信息")
			}
			a.fwCloseAll()
			a.fwOpenEditorForRule(a.fw.policy.Rules[0])
			check("editor", "取消", "生成变更预览")
			footer := bounds(t, tt, "生成变更预览")
			if !a.fwTop().Drawer || footer.Y < float32(height)-60*zoom {
				t.Fatalf("复杂表单缺少固定侧栏底部操作：%+v", footer)
			}
			if tt.HasText("返回快捷配置") || tt.HasText("切回快捷配置") {
				t.Fatal("从规则管理打开的编辑器不应出现端口快捷入口")
			}
			if err := tt.Click("高级设置"); err != nil {
				t.Fatal(err)
			}
			for i, tab := range []string{"基本条件", "地址与端口", "网卡与网络", "本地标签"} {
				if i > 0 {
					if err := tt.Click(tab); err != nil {
						t.Fatal(err)
					}
				}
				check(fmt.Sprintf("editor-%d", i), "取消", "生成变更预览")
				if current := bounds(t, tt, "生成变更预览"); current != footer {
					t.Fatalf("切换到%s后主要操作移动：%+v -> %+v", tab, footer, current)
				}
				if a.fw.rules.editor.section != i || a.fw.rules.editor.primary().Program != a.fw.policy.Rules[0].Program {
					t.Fatal("切换条件后未保留编辑对象")
				}
			}
			a.fwCloseAll()
			a.openConnDetail(a.fw.traffic.conns[0])
			check("conn", "关闭", "关联规则", "按当前条件配置")
			a.fwCloseAll()
			a.openAccessEventDetail(a.fw.traffic.logEvents[0])
			check("event", "关闭")
			a.fwCloseAll()
			a.fw.tab, a.fw.view = fwAccess, nil
			a.stopTrafficAccessSession(true)
			ts := &a.fw.traffic
			ts.logProbeDone = true
			ts.logSources = []fw.TrafficAccessSourceStatus{
				{Kind: fw.TrafficSourceSecurity, Name: "Windows 安全日志", Readable: true, Problem: "未配置筛选平台连接审核"},
				{Kind: fw.TrafficSourceTextLog, Name: "防火墙文本日志", Problem: "未启用防火墙文件记录"},
				{Kind: fw.TrafficSourceSessions, Name: "TCP 连接观测", Readable: true},
			}
			check("log", "开启连接观测", "查看设置说明")
			if err := tt.Click("开启连接观测"); err != nil {
				t.Fatal(err)
			}
			check("start", "取消", "确认开启")
			a.fwCloseAll()
			tt.Frame()
			if err := tt.Click("查看设置说明"); err != nil {
				t.Fatal(err)
			}
			check("guide", "关闭")
			for _, tab := range []string{"防火墙日志", "连接观测"} {
				if err := tt.Click(tab); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if ts.logMon != nil || ts.logEnabled {
					t.Fatal("查看帮助时开始了采集")
				}
			}
			if !tt.HasText("直接观察新的 TCP 连接") {
				t.Fatal("连接观测说明不可达")
			}
		})
	}
}

func TestFWAcceptPortLayoutWithVirtualNetworks(t *testing.T) {
	a := polishFixture(t, fwPorts)
	ads := a.fw.policy.Adapters
	ads[0].Name, ads[0].Kind, ads[0].Profiles = "VMware Network Adapter VMnet8", "虚拟网卡", nil
	a.fw.policy.Profiles[1].Interfaces = nil
	ads = append(ads, fw.Adapter{GUID: qaViewNIC3, Name: "VMware Network Adapter VMnet1", Kind: "虚拟网卡", Up: true, Addresses: []string{"192.0.2.17"}})
	a.fw.policy.Adapters = ads
	group, _ := qaViewPortGroup(`C:\Apps\local.exe`, "local.exe", 3445, "127.0.0.1", 2022, fw.TCP)
	a.fw.traffic.ports[2] = group
	tt := ui.NewTester(a.MainView, 1020, 620)
	tt.Frame()
	captureFWDialog(t, tt, "adapters")
	for _, label := range []string{"本地地址", "Wi-Fi", "VMnet1", "VMnet8", "仅本机访问", "外部访问权限不明"} {
		if !tt.HasText(label) {
			t.Errorf("缺少 %s", label)
		}
	}
	if err := tt.Click("状态说明"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("端口状态说明") || !tt.HasText("回环地址") {
		t.Fatal("状态说明未解释仅本机访问")
	}
	captureFWDialog(t, tt, "port-guide")
	a.fwPop()
	tt.Frame()
	prev := float32(0)
	for _, label := range []string{"本地开发服务", "系统服务", "local.exe", "数据检索服务"} {
		r, ok := tt.Find(label)
		if !ok || prev != 0 && (r.Y-prev < rowH || r.Y-prev > rowH+14) {
			t.Fatalf("默认行高度不一致：%s %v, 前一行 Y=%v", label, r, prev)
		}
		prev = r.Y
	}
}

func TestFWAcceptCurrentInterfaces(t *testing.T) {
	a := qaTrafficApp()
	wifi, vm := a.fw.policy.Adapters[0], a.fw.policy.Adapters[1]
	vm.Profiles = nil
	a.fw.policy.Adapters = []fw.Adapter{vm, wifi, {GUID: "stale", Up: true, Addresses: []string{"192.0.2.1"}}}
	a.fw.traffic.adapters = []fw.Adapter{
		vm, {GUID: "none", Up: true}, {GUID: "down", Addresses: []string{"192.0.2.2"}},
		{GUID: "lo", Up: true, Addresses: []string{"127.0.0.1", "::1"}},
		{GUID: "noaddr", Up: true, Addresses: []string{"0.0.0.0", "::"}},
		{GUID: "vpn", Up: true, Addresses: []string{"2001:db8::2"}},
		wifi, wifi,
	}
	ads := a.fwConnectedAdapters()
	if len(ads) != 3 || ads[0].Name != "Wi-Fi" || ads[1].Name != "VMnet8" || ads[2].GUID != "vpn" {
		t.Fatalf("接口列表没有按实时 GUID 去重或未优先显示活动网络：%+v", ads)
	}
	if trafficProfileForAdapter(&ads[1], a.fw.policy) != "" {
		t.Fatal("没有匹配配置文件的网卡被赋予了其他接口的网络类别")
	}
	a.fw.traffic.adapters = []fw.Adapter{}
	if len(a.fwConnectedAdapters()) != 0 || len(a.fw.policy.Adapters) != 3 {
		t.Fatal("实时列表为空时错误回填历史网卡或改写策略")
	}
}

func TestFWAcceptPortBindingLabels(t *testing.T) {
	a := qaTrafficApp()
	wifi, vm := a.fw.policy.Adapters[0], a.fw.policy.Adapters[1]
	vm.Profiles = nil
	a.fw.policy.Adapters[1] = vm
	g, _ := qaViewPortGroup(`C:\Tools\example.exe`, "example.exe", 4321, "0.0.0.0", 8080, fw.TCP)
	for _, tc := range []struct {
		ad   fw.Adapter
		want string
	}{{wifi, "默认禁止访问"}, {vm, "外部访问权限不明"}} {
		nv := a.trafficNICCached(g, tc.ad, a.fwConnectedAdapters(), nil)
		if label, _ := trafficNICLabel(g, nv); label != tc.want {
			t.Fatalf("%s: %s", tc.ad.Name, label)
		}
	}
	nv := evalTrafficNIC(g, vm, a.fwConnectedAdapters(), fw.Policy{}, "", nil)
	if nv.Title != "—" {
		t.Fatal("预加载阶段错误显示了最终结论")
	}
	nv = evalTrafficNIC(g, wifi, a.fwConnectedAdapters(), a.fw.policy, "读取失败", nil)
	if label, _ := trafficNICLabel(g, nv); label != "权限未知" {
		t.Fatal("读取失败时不应沿用过期判定")
	}
	a.fw.policy.Profiles[0].DefaultInbound = fw.Allow
	nv = evalTrafficNIC(g, wifi, a.fwConnectedAdapters(), a.fw.policy, "", nil)
	if label, _ := trafficNICLabel(g, nv); label != "默认允许访问" {
		t.Fatalf("默认放行与显式规则未区分：%s", label)
	}
	g.Protocol = fw.UDP
	nv = evalTrafficNIC(g, vm, a.fwConnectedAdapters(), a.fw.policy, "", nil)
	if label, _ := trafficNICLabel(g, nv); label != "外部访问权限不明" || !strings.Contains(trafficNICTooltip(g, nv, vm), "使用这个 UDP 端口") {
		t.Fatal("UDP 使用状态与外部访问权限应分开说明")
	}
}

func TestFWAcceptProcessFilter(t *testing.T) {
	for _, tc := range []struct {
		p    fw.Process
		want fwProgramKind
	}{
		{fw.Process{PID: 4}, fwSystemProgram},
		{fw.Process{Path: "System"}, fwSystemProgram},
		{fw.Process{Path: `%windir%\SysWOW64\x.exe`}, fwSystemProgram},
		{fw.Process{Path: `%SystemRoot%\System32\dns.exe`}, fwSystemProgram},
		{fw.Process{Path: fwWindowsRoot + `/system32/host.exe`}, fwSystemProgram},
		{fw.Process{Path: fwWindowsRoot + `.old\host.exe`}, fwApplication},
		{fw.Process{Path: `%ProgramFiles%\Tools\App.exe`}, fwApplication},
		{fw.Process{Name: "svchost.exe", Path: `C:\Apps\svchost.exe`}, fwApplication},
		{fw.Process{Name: "restricted.exe"}, fwUnclassified},
		{fw.Process{Path: fw.Any}, fwUnclassified},
		{fw.Process{Path: `%UNKNOWN%\host.exe`}, fwUnclassified},
	} {
		if got := fwProgramClass(tc.p); got != tc.want {
			t.Errorf("%+v => %d, want %d", tc.p, got, tc.want)
		}
	}
	for _, tab := range []int{fwPorts, fwRules, fwConnections} {
		t.Run(fmt.Sprint(tab), func(t *testing.T) {
			a := polishFixture(t, tab)
			for i, path := range []string{fwWindowsRoot + `\system32\host.exe`, ""} {
				a.fw.traffic.ports[i].Process.Path = path
				a.fw.traffic.conns[i].Flow.Process.Path = path
				a.fw.policy.Rules[i].Program = firstNonEmptyUI(path, fw.Any)
			}
			tt := ui.NewTester(a.MainView, 1020, 620)
			tt.Frame()
			v := a.fwView()
			for _, opt := range []struct {
				label string
				count int
			}{{fwHideSystem, 23}, {fwOnlyApps, 22}, {fwAllProcesses, 24}} {
				if err := tt.Click("进程筛选"); err != nil {
					t.Fatal(err)
				}
				if err := tt.Click(opt.label); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if opt.label == fwOnlyApps {
					captureFWDialog(t, tt, fmt.Sprintf("apps-%d", tab))
				}
				if v.Shown != opt.count || v.Total != 24 {
					t.Fatalf("%s：%d/%d", opt.label, v.Shown, v.Total)
				}
			}
			v.Filters["process"] = fwOnlyApps
			v.Query = "20128"
			tt.Frame()
			if v.Shown != 0 {
				t.Fatal("进程与搜索条件未取交集")
			}
			v.ClearFilters()
			tt.Frame()
			if v.Shown != 24 {
				t.Fatal("清空筛选未恢复全部记录")
			}
		})
	}
}
