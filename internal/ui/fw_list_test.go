//go:build windows

package ui

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

func TestFWAcceptPortFirstRead(t *testing.T) {
	a := qaViewNewApp(t)
	s := &a.fw
	g, _ := qaViewPortGroup("C:/Tools/qa-service.exe", "qa-service.exe", 203, "0.0.0.0", 8080, fw.TCP)
	s.traffic.ports = []trafficPortGroup{g}
	full := s.policy
	full.Adapters = full.Adapters[:1]
	deny := qaViewRule("deny", fw.OriginWindows, "ActiveStore", "显式阻止", "8080", false)
	deny.Program, deny.Action = g.Process.Path, fw.Block
	full.ActiveRules = []fw.Rule{deny}
	s.policy, s.reading = fw.Policy{}, true
	s.traffic.adapters = full.Adapters
	tt := ui.NewTester(a.MainView, 1020, 620)
	tt.Frame()
	if tt.HasText("读取中") || tt.HasText("正在读取") {
		t.Fatal("首屏不应闪现加载提示")
	}
	quick := full
	quick.Profiles = slices.Clone(full.Profiles)
	for i := range quick.Profiles {
		quick.Profiles[i].Writable = false
	}
	quick.Version, quick.ActiveRules = "", nil
	quick.Missing = []string{"正在核对 Windows 持久策略和活动条件"}
	r := qaViewRule("", fw.OriginUnknown, "INetFwPolicy2", "应用候选", "8080", false)
	r.Active, r.Version, r.Program = false, "", g.Process.Path
	quick.Rules = []fw.Rule{r}
	s.resetPortPolicy()
	s.policy = quick
	tt.Advance(501 * time.Millisecond)
	tt.Frame()
	if tt.HasText("允许候选") || !tt.HasText("—") || s.traffic.listeners != nil {
		t.Fatal("只读目录只展示占位，不能作为端口判定")
	}
	a.fwPreview(fw.Request{})
	if d := a.fwTop(); d == nil || d.Title != "策略尚未就绪" {
		t.Fatal("目录阶段不应允许提交变更")
	}
	a.fwPop()
	a.openPortNICDetail(g, full.Adapters[0])
	tt.Frame()
	s.resetPortPolicy()
	s.policy, s.reading = full, false
	tt.Frame()
	if tt.HasText("允许候选") || !tt.HasText("禁止外部访问") || s.traffic.listeners == nil {
		t.Fatal("完整结果没有更新端口页和已打开的详情")
	}
	a.fwPop()
	s.policy, s.reading = quick, true
	tt.Frame()
	a.fwStopPolicy()
	if s.traffic.listeners != nil || s.traffic.nicCache != nil || len(s.policy.Profiles) != 0 {
		t.Fatal("取消读取后仍然保留候选")
	}
	s.policyErr = "测试读取失败"
	nv := a.trafficNICCached(g, full.Adapters[0], full.Adapters, nil)
	if nv.Title != fw.VerdictUnknown || !nv.Fams[0].ReadFailed {
		t.Fatal("读取失败后应恢复为未知")
	}
}

func TestFWAcceptPortReadingPosition(t *testing.T) {
	for _, width := range []int{680, 1020, 1560} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			a := polishFixture(t, fwPorts)
			ts := &a.fw.traffic
			original := slices.Clone(ts.ports)
			tt := ui.NewTester(a.MainView, width, 660)
			tt.Frame()
			v := a.fwView()
			v.Scroll.Y = 3 * (rowH + 11)
			tt.Frame()
			// 点击已滚动到的第四行，而不是第一个文本为“详情”的控件。
			btn := bounds(t, tt, "详情")
			portLabel := "20131"
			if width == 680 {
				portLabel = trafficPortStateLine(original[3])
			}
			item := bounds(t, tt, portLabel)
			tt.ClickAt(btn.X+btn.W/2, item.Y+item.H/2)
			tt.Frame()
			if v.portHold == nil || v.Current != original[3].Key {
				t.Fatalf("未固定目标端口：%q", v.Current)
			}
			captureFWDialog(t, tt, fmt.Sprintf("detail-%d", width))
			prev := bounds(t, tt, portLabel)
			check := func() {
				t.Helper()
				tt.Frame()
				if r := bounds(t, tt, portLabel); r.Y != prev.Y {
					t.Fatalf("端口位置受进程变化影响 %v -> %v", prev, r)
				}
				for _, label := range []string{"查看关联规则", "配置入站权限"} {
					r := bounds(t, tt, label)
					if r.X < 0 || r.X+r.W > float32(width)-20 || r.W < 6*bodySize+24 || r.Y+r.H > 620 {
						t.Fatalf("操作按钮文字空间不足：%s %v", label, r)
					}
				}
			}
			check()
			ts.ports = slices.Clone(original[2:])
			check()
			ts.ports = append(slices.Clone(original[:2]), original...)
			check()
			ts.ports = nil
			check()
			if !tt.HasText("原进程已结束") {
				t.Fatal("未提示过期快照")
			}
			if err := tt.Click("配置入站权限"); err != nil {
				t.Fatal(err)
			}
			if ts.quickCheckSeq != 0 || a.fwTop() != nil {
				t.Fatal("已消失的端口触发了配置")
			}
			if err := tt.Click("收起"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if v.portHold != nil || v.Shown != 0 || tt.HasText("20131") {
				t.Fatal("收起后未返回实时列表")
			}
		})
	}
}

func TestFWAcceptReadablePortTips(t *testing.T) {
	a := polishFixture(t, fwPorts)
	tt := ui.NewTester(a.MainView, 1020, 620)
	tt.Frame()
	target := a.fw.traffic.ports[0]
	ad := a.fwConnectedAdapters()[0]
	nv := a.trafficNICCached(target, ad, a.fwConnectedAdapters(), nil)
	hoverHelp(t, tt, target.Process.Name+" "+ad.Name+" 允许外部访问")
	captureFWDialog(t, tt, "tip-allow")
	var last float32
	for _, line := range strings.Split(trafficNICTooltip(target, nv, ad), "\n") {
		r := bounds(t, tt, line)
		if r.Y < last || r.X < 0 || r.X+r.W > 1020 || r.Y+r.H > 620 {
			t.Errorf("提示重叠或越界 %q %v", line, r)
		}
		last = r.Y + r.H + 2
	}
	tt.Move(1, 1)
	tt.Advance(time.Second)
	tt.Frame()
	if tt.HasText("点击查看完整依据与关联规则") {
		t.Fatal("鼠标移走后提示未消失")
	}
	r := a.fw.policy.Rules[0]
	r.RemotePort = "3000"
	qaViewSetRules(a, []fw.Rule{r})
	tt.Frame()
	nv = a.trafficNICCached(target, ad, a.fwConnectedAdapters(), nil)
	if label, _ := trafficNICLabel(target, nv); label != "部分情况允许访问" {
		t.Fatalf("条件放行错误展示为 %s", label)
	}
	hoverHelp(t, tt, target.Process.Name+" "+ad.Name+" 部分情况允许访问")
	captureFWDialog(t, tt, "tip-exceptions")
	if !tt.HasText("待核条件：远端端口") || !tt.HasText("满足允许规则时可放行") {
		t.Fatal("未解释例外条件")
	}
	if tt.HasText("视条件而定") {
		t.Fatal("出现了笼统提示")
	}
}

func TestFWAcceptSortAndPageControls(t *testing.T) {
	for tab, header := range []string{fwPorts: "端口", fwRules: "规则", fwConnections: "本地端口", fwAccess: "时间", fwHistory: "规则数"} {
		t.Run(fwTabNames[tab], func(t *testing.T) {
			a := polishFixture(t, tab)
			tt := ui.NewTester(a.MainView, 1020, 620)
			tt.Frame()
			v := a.fwView()
			if tab == fwConnections {
				if err := tt.Click("列表"); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
			}
			for i := 0; i < 3; i++ {
				if err := tt.Click("按" + header + "排序"); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if (v.Sort == "") != (i == 2) || v.Descending != (i == 1) {
					t.Fatalf("第 %d 次点击：%q desc=%t", i+1, v.Sort, v.Descending)
				}
			}
			if err := tt.Click("按" + header + "排序"); err != nil {
				t.Fatal(err)
			}
			if err := tt.Click("恢复默认"); err != nil {
				t.Fatal(err)
			}
			if v.Sort != "" {
				t.Fatal("未重置排序")
			}
			if r := bounds(t, tt, "每页数量"); r.X < 600 || r.Y < 510 || r.Y+r.H > 590 {
				t.Fatalf("页大小位置错误：%+v", r)
			}
			for _, size := range []int{100, 200, 500, 0, 50} {
				if err := tt.Click("每页数量"); err != nil {
					t.Fatal(err)
				}
				label := fmt.Sprintf("每页 %d 条", size)
				if size == 0 {
					label = "显示全部"
				}
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if v.PageSize != size || v.Page != 0 {
					t.Fatalf("页大小 %d 设置后：%d/%d", size, v.PageSize, v.Page)
				}
			}
		})
	}
}

func TestFWAcceptScrollAnchorBoundaries(t *testing.T) {
	const stride = 41
	if fwFirstVisibleRow(200, 0, 5) != 0 {
		t.Fatal("尚未计算行高时应从首行开始")
	}
	for _, tc := range []struct {
		offset      float32
		count, want int
	}{
		{0, 0, 0}, {-1, 3, 0}, {40.9, 3, 0}, {41, 3, 1}, {82, 3, 2},
		{123, 3, 2}, {math.MaxFloat32, 612, 611}, {float32(math.Inf(1)), 3, 2}, {float32(math.NaN()), 3, 0},
	} {
		if got := fwFirstVisibleRow(tc.offset, stride, tc.count); got != tc.want {
			t.Errorf("偏移 %v、%d 行对应下标 %d，期望 %d", tc.offset, tc.count, got, tc.want)
		}
	}
}

func TestFWAcceptListRangeAndAll(t *testing.T) {
	v := fwNewView()
	ports := []int{443, 80, 9001, 22, 3000}
	key := func(port int) fwOrderKey { return fwOrderKey{n: int64(port)} }
	v.PageSize = 2
	v.cycleSort("port")
	if got := fwGridPage(v, ports, key); !slices.Equal(got, []int{22, 80}) {
		t.Fatal(got)
	}
	v.Page = 2
	if got := fwGridPage(v, ports, key); !slices.Equal(got, []int{9001}) {
		t.Fatal(got)
	}
	v.cycleSort("port")
	if got := fwGridPage(v, ports, key); !slices.Equal(got, []int{9001, 3000}) {
		t.Fatal(got)
	}
	v.cycleSort("port")
	if got := fwGridPage(v, ports, key); !slices.Equal(got, []int{443, 80}) {
		t.Fatal(got)
	}
	a := polishFixture(t, fwRules)
	rules := make([]fw.Rule, 612)
	for i := range rules {
		rules[i] = qaViewRule(fmt.Sprintf("id-%03d", i), fw.OriginWindows, "PersistentStore", fmt.Sprintf("记录 %03d", i), fmt.Sprint(9000-i), true)
	}
	qaViewSetRules(a, rules)
	tt := ui.NewTester(a.MainView, 680, 540)
	tt.Frame()
	for _, label := range []string{"末页", "按规则排序", "按规则排序"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	v = a.fwView()
	if v.Page != 0 || !tt.HasText("记录 611") {
		t.Fatal("未对全量结果降序排序")
	}
	captureFWDialog(t, tt, "pager-narrow")
	if err := tt.Click("每页数量"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("显示全部"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if v.PageSize != 0 || tt.HasText("末页") || v.Scroll.MaxY <= 0 {
		t.Fatal("显示全部时未切换为连续滚动列表")
	}
	v.Scroll.Y = math.MaxFloat32
	tt.Frame()
	tt.Frame()
	r := bounds(t, tt, "记录 000")
	if r.Y < 160 || r.Y+r.H > 475 {
		t.Fatalf("滚动至末尾未显示最后一条：%v", r)
	}
	captureFWDialog(t, tt, "all-end")
	if err := tt.Click("恢复默认"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if v.Scroll.Y != 0 || !tt.HasText("记录 000") {
		t.Fatal("重置后未还原数据顺序和位置")
	}
}
func TestFWAcceptAccessDoesNotAutoProbe(t *testing.T) {
	a := qaViewNewApp(t)
	a.fw.tab, a.fw.view = fwAccess, nil
	tt := ui.NewTester(a.MainView, 1020, 620)
	for range 3 {
		a.fwRefreshPage()
		tt.Frame()
	}
	ts := &a.fw.traffic
	if ts.logProbing || ts.logProbeDone || ts.logEnabled || ts.logMon != nil || !tt.HasText("检测日志来源") {
		t.Fatal("首次进入应等待用户选择")
	}
	captureFWDialog(t, tt, "manual")
	ts.logProbeDone = true
	ts.logSources = []fw.TrafficAccessSourceStatus{{Kind: fw.TrafficSourceSessions, Readable: true}}
	a.fwRefreshPage()
	tt.Frame()
	if ts.logProbing || len(ts.logSources) != 1 || !tt.HasText("开启连接观测") {
		t.Fatal("刷新覆盖了已有手动检测结果")
	}
}
