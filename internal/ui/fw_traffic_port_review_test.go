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

// 全部使用已有离线样例。不触发进程复核、系统读取或规则写入。
func forEachPortReviewSize(t *testing.T, check func(*testing.T, *App, int, int)) {
	t.Helper()
	for _, size := range [][2]int{{680, 540}, {1020, 620}, {1560, 900}} {
		t.Run(fmt.Sprint(size[0]), func(t *testing.T) {
			a := portDisplayFixture(t)
			a.fw.traffic.ports = a.fw.traffic.ports[:1]
			check(t, a, size[0], size[1])
		})
	}
}

func TestFWAcceptPortRestrictedActions(t *testing.T) {
	forEachPortReviewSize(t, func(t *testing.T, a *App, w, h int) {
		ts := &a.fw.traffic
		g := &ts.ports[0]
		const reason = "权限不足，未读取进程路径"
		g.Process.Path, g.Process.Problem = "", reason
		for i := range g.Bindings {
			g.Bindings[i].Flow.Process = g.Process
		}
		if g.Process.Identified() || portIdentityProblem(g.Process) == "" {
			t.Fatal("样例未明确限制身份，停止点击")
		}
		tt := ui.NewTester(a.MainView, w, h)
		tt.Frame()
		check := func(label string) {
			t.Helper()
			box := bounds(t, tt, label)
			if box.X < 0 || box.Y < 0 || box.X+box.W > float32(w) || box.Y+box.H > float32(h) {
				t.Fatalf("目标超界：%s %+v", label, box)
			}
			if err := tt.Click(label); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			t.Logf("%s：点击区域=%+v，弹窗=%v，复核序号=%d", label, box, a.fwTop() != nil, ts.quickCheckSeq)
			if a.fwTop() != nil || ts.quickCheckSeq != 0 || ts.quickCheckStop != nil || a.fw.writing {
				t.Fatalf("身份受限仍触发 %s", label)
			}
		}
		captureFWDialog(t, tt, fmt.Sprintf("port-restricted-row-%d", w))
		check("配置")
		if err := tt.Click("详情"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !tt.HasText(reason) || !tt.HasText("已暂停程序级配置") {
			t.Fatal("展开区未展示受限原因和暂停说明")
		}
		if box := bounds(t, tt, "配置入站权限"); box.H < buttonH-0.5 || box.Y+box.H >= bounds(t, tt, "每页数量").Y {
			tt.Scroll(240, 330, 0, 350)
			tt.Frame()
		}
		captureFWDialog(t, tt, fmt.Sprintf("port-restricted-expanded-%d", w))
		after, other := bounds(t, tt, "配置入站权限"), bounds(t, tt, "查看关联规则")
		if after.H < buttonH-0.5 || after.Y+after.H > bounds(t, tt, "每页数量").Y || after.W != other.W || after.Y != other.Y || after.X < other.X+other.W {
			t.Fatalf("滚动后操作不完整或未对齐：%+v %+v", other, after)
		}
		check("配置入站权限")
		if a.fwView().portHold == nil || a.fwView().Current != g.Key {
			t.Fatal("已停用操作改变了原端口详情")
		}
	})
}

func TestFWAcceptQuickPendingPolicy(t *testing.T) {
	forEachPortReviewSize(t, func(t *testing.T, a *App, w, h int) {
		s := &a.fw
		s.reading, s.policy = true, fw.Policy{}
		tt := ui.NewTester(a.MainView, w, h)
		tt.Frame()
		tt.Advance(500 * time.Millisecond)
		tt.Frame()
		captureFWDialog(t, tt, fmt.Sprintf("port-pending-%d", w))
		if !tt.HasText(portChecking) || !tt.HasText(portPlaceholder) || tt.HasText(portUnknown) {
			t.Fatal("策略未就绪时应显示等待和占位，不能标为权限未知")
		}
		g := s.traffic.ports[0]
		a.fwOpenQuick(fw.Request{Kind: fw.Change, Origin: a.quickOriginsForGroup(g, "")})
		tt.Frame()
		if err := tt.Click("全部设为仅本机"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		captureFWDialog(t, tt, fmt.Sprintf("port-quick-pending-%d", w))
		d := a.fwQuickDraft()
		if d == nil || !d.dlg.Dirty() || d.previewBlocker == "" || d.advancedBlocker == "" ||
			!strings.Contains(d.previewBlocker, "完整策略") || !tt.HasText(d.previewBlocker) || !tt.HasText("预览变更") {
			t.Fatal("已有调整但策略未就绪时应禁用预览并说明原因")
		}
		for _, ad := range d.adapters {
			nv := a.trafficNICCached(*d.source, ad, a.fwConnectedAdapters(), nil)
			if label, _ := trafficNICLabel(*d.source, nv); label != portPlaceholder {
				t.Fatalf("当前状态应为占位：%s", label)
			}
		}
		t.Logf("策略版本=%q；预览阻断=%s；当前状态=%s", s.policy.Version, d.previewBlocker, portPlaceholder)
		// 保持策略空、reading 为真，预览处理函数也会同步拦截。禁用控件不应调用它。
		if err := tt.Click("预览变更"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if d.errText != "" || d.gen != 0 || d.checking || a.fwTop() != d.dlg || s.writing || s.change.active != nil {
			t.Fatal("未就绪时点击预览仍触发动作")
		}
	})
}

func TestFWAcceptPortAddressOrderUI(t *testing.T) {
	forEachPortReviewSize(t, func(t *testing.T, a *App, w, h int) {
		s := &a.fw
		ad := s.policy.Adapters[0]
		ad.Addresses = []string{"10.0.0.5", "10.0.0.9"}
		s.policy.Adapters, s.traffic.adapters = []fw.Adapter{ad}, []fw.Adapter{ad}
		r := qaTrafficRule("local-five", "仅放行本地地址 10.0.0.5", fw.TCP, "443", fw.Any, fw.Allow, true)
		r.Interfaces, r.LocalAddr = []string{ad.GUID}, "10.0.0.5"
		qaViewSetRules(a, []fw.Rule{r})
		tt := ui.NewTester(a.MainView, w, h)
		for i, order := range []string{"first", "reversed"} {
			if i == 1 {
				slices.Reverse(ad.Addresses)
				s.traffic.nicCache = nil
			}
			tt.Frame()
			captureFWDialog(t, tt, fmt.Sprintf("port-row-%s-%d", order, w))
			if err := tt.Click("nginx.exe Wi-Fi " + portRestricted); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			captureFWDialog(t, tt, fmt.Sprintf("port-nic-%s-%d", order, w))
			if a.fwTop() == nil || !tt.HasText(portRuleAllow+"（10.0.0.5）") || !tt.HasText(portDefaultDeny+"（10.0.0.9）") {
				t.Fatalf("地址顺序 %v 时未完整展示各自结论：%v", ad.Addresses, tt.Texts())
			}
			t.Logf("%v：汇总=%s，.5=%s，.9=%s", ad.Addresses, portRestricted, portRuleAllow, portDefaultDeny)
			a.fwPop()
		}
	})
}

func TestFWAcceptQuickSameNameTarget(t *testing.T) {
	forEachPortReviewSize(t, func(t *testing.T, a *App, w, h int) {
		s := &a.fw
		s.policy.Adapters[1].Name, s.traffic.adapters[1].Name = "Wi-Fi", "Wi-Fi"
		a.fwOpenQuick(fw.Request{Kind: fw.Change, Origin: a.quickOriginsForGroup(s.traffic.ports[0], "")})
		tt := ui.NewTester(a.MainView, w, h)
		tt.Frame()
		first, second := "[1111] Wi-Fi", "[2222] Wi-Fi"
		if !tt.HasText(first) || !tt.HasText(second) {
			t.Fatal("同名网卡未直接区分")
		}
		for _, cmd := range []string{"目标权限 " + second, portRuleDeny} {
			if err := tt.Click(cmd); err != nil {
				t.Fatal(err)
			}
		}
		tt.Frame()
		captureFWDialog(t, tt, fmt.Sprintf("port-quick-second-%d", w))
		d := a.fwQuickDraft()
		steps, _ := a.buildQuickSteps(d, true)
		if d.rows[qaTrafficWifiGUID].mode != "保持原值" || d.rows[qaTrafficVMGUID].mode != "阻止" ||
			len(steps) != 1 || steps[0].After == nil || !slices.Equal(steps[0].After.Interfaces, []string{qaTrafficVMGUID}) ||
			steps[0].After.LocalAddr != "192.168.2.1" || s.writing {
			t.Fatalf("调整同名第二张网卡时误指其他网卡：%+v", steps)
		}
		t.Logf("目标=%s，步骤网卡=%v，本地地址=%s", second, steps[0].After.Interfaces, steps[0].After.LocalAddr)
	})
}

// 从等宽按钮的边界内外分别点击，实际检查草稿是否发生改变。
func TestFWAcceptQuickResetHitArea(t *testing.T) {
	forEachPortReviewSize(t, func(t *testing.T, a *App, w, h int) {
		g := a.fw.traffic.ports[0]
		a.fwOpenQuick(fw.Request{Kind: fw.Change, Origin: a.quickOriginsForGroup(g, "")})
		d := a.fwQuickDraft()
		tt := ui.NewTester(a.MainView, w, h)
		tt.Frame()
		initial := d.signature()
		for _, probe := range []struct {
			name          string
			right, inside bool
		}{{"left-out", false, false}, {"left-in", false, true}, {"right-out", true, false}, {"right-in", true, true}} {
			if err := tt.Click("全部设为仅本机"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			changed := d.signature()
			if changed == initial || !d.dlg.Dirty() {
				t.Fatal("设置仅本机后草稿未变化")
			}
			prev := bounds(t, tt, "全部设为仅本机")
			box := bounds(t, tt, "全部保持原值")
			scale := prev.W / fwButtonWidth("全部设为仅本机", "全部保持原值")
			left := box.X
			right := box.X + box.W
			y := box.Y + box.H/2
			if box.W != prev.W || box.H != prev.H || math.Abs(float64(left-prev.X-prev.W-8*scale)) > 1 || math.Abs(float64(y-prev.Y-prev.H/2)) > 1 {
				t.Fatalf("文字中心与预期点击区域不一致：%+v %+v", prev, box)
			}
			delta := 2 * scale
			if !probe.inside {
				delta = -delta
			}
			x := left + delta
			if probe.right {
				x = right - delta
			}
			tt.Move(x, y)
			tt.Frame()
			if b := bounds(t, tt, "全部保持原值"); b != box {
				t.Fatalf("鼠标移动后按钮位置变化：%+v -> %+v", box, b)
			}
			if probe.name == "left-in" {
				captureFWDialog(t, tt, fmt.Sprintf("ports-reset-hover-%d", w))
			}
			tt.ClickAt(x, y)
			tt.Frame()
			reset := d.signature() == initial && !d.dlg.Dirty()
			t.Logf("%s：预计范围 [%.2f, %.2f]，点击 (%.2f, %.2f)，恢复原值=%v", probe.name, left, right, x, y, reset)
			if a.fwTop() != d.dlg || reset != probe.inside || !probe.inside && d.signature() != changed || a.fw.writing {
				t.Fatalf("%s 按钮命中区域不符", probe.name)
			}
		}
		captureFWDialog(t, tt, fmt.Sprintf("ports-reset-after-%d", w))
	})
}

func TestFWAcceptPortQuickNativeViews(t *testing.T) {
	forEachPortReviewSize(t, func(t *testing.T, a *App, w, h int) {
		g, _ := qaViewPortGroup(qaTrafficProgPath, "node.exe", 801, "0.0.0.0", 20128, fw.UDP)
		a.fw.traffic.ports = []trafficPortGroup{g}
		v := a.fwView()
		v.Filters["family"], v.Filters["nicGUID"] = fw.IPv4, qaTrafficWifiGUID
		tt := ui.NewTester(a.MainView, w, h)
		capture := func(name string) {
			t.Helper()
			tt.Frame()
			captureFWDialog(t, tt, fmt.Sprintf("ports-%s-%d", name, w))
		}
		click := func(name string) {
			t.Helper()
			if err := tt.Click(name); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
		}
		actions := func(labels ...string) {
			t.Helper()
			var prev ui.Rect
			for i, label := range labels {
				b := bounds(t, tt, label)
				t.Logf("%s = %+v", label, b)
				if b.W <= 0 || b.X < prev.X+prev.W || b.Y < 0 || b.Y+b.H > float32(h) || b.X+b.W > float32(w) ||
					i != 0 && (b.W != prev.W || b.Y != prev.Y) {
					t.Errorf("%s 操作超界或未等宽对齐：%+v，前项 %+v", label, b, prev)
				}
				prev = b
			}
		}
		capture("udp")
		click("详情")
		capture("expanded")
		actions("查看关联规则", "配置入站权限")
		click("收起")
		click("node.exe Wi-Fi " + portDefaultDeny)
		capture("nic")
		if a.fwTop() == nil || !strings.Contains(a.fwTop().Title, "UDP 20128") {
			t.Fatalf("未打开所选 UDP 网卡详情：%+v", a.fwTop())
		}
		click("查看判定依据")
		capture("nic-basis")
		if !tt.HasText("按专用网络的默认入站动作阻止") || tt.HasText("按Private网络") {
			t.Fatal("判定依据未本地化")
		}
		a.fw.traffic.ports = nil
		capture("nic-stale")
		if !strings.Contains(a.fwTop().Error, "保留最后一次读取的详情") || !tt.HasText("10.0.0.5") {
			t.Errorf("过期后未保留原网卡信息：%s", a.fwTop().Error)
		}
		a.fwPop()
		a.fw.traffic.ports = []trafficPortGroup{g}

		// 用离线来源打开实际表单，不进入原生进程复核。
		a.fwOpenQuick(fw.Request{Kind: fw.Change, Origin: a.quickOriginsForGroup(g, qaTrafficWifiGUID)})
		capture("quick")
		actions("全部设为仅本机", "全部保持原值")
		actions("高级编辑", "预览变更")
		parent := a.fwTop()
		if parent == nil || !parent.Drawer {
			t.Fatal("快捷配置未使用侧边面板")
		}
		click("高级编辑")
		capture("advanced")
		ed := a.fw.rules.editor
		if ed == nil || !ed.advanced || !ed.fromQuick || ed.protoLabel != "UDP" || ed.localPortText != "20128" ||
			ed.localAny || ed.programAny || ed.localPortAny || ed.programText != qaTrafficProgPath || ed.primary().Enabled ||
			ed.primary().LocalAddr != "10.0.0.5" || !slices.Equal(ed.primary().Interfaces, []string{qaTrafficWifiGUID}) {
			t.Fatalf("直接高级编辑未保留原程序、UDP 端口、网卡和地址范围，或草稿默认开启：%+v", ed)
		}
		actions("返回快捷配置", "生成变更预览")
		click("返回快捷配置")
		if a.fwTop() != parent || parent.Dirty() {
			t.Fatal("无修改返回未保留原草稿")
		}
		a.fwPop()
		delete(v.Filters, "nicGUID")
		a.fwOpenQuick(fw.Request{Kind: fw.Change, Origin: a.quickOriginsForGroup(g, "")})
		tt.Frame()
		click("拦截来自未勾选网卡的访问")
		capture("none-checked")
		d := a.fwQuickDraft()
		if d == nil || !d.onlySelected || d.previewBlocker == "" {
			t.Fatal("未选择要保留的网卡时没有阻止预览")
		}
		click("选择网卡 Wi-Fi")
		capture("checked")
		steps, warnings := a.buildQuickSteps(d, true)
		if d.previewBlocker != "" || len(steps) != 1 || steps[0].After == nil || steps[0].After.Action != fw.Block ||
			!slices.Equal(steps[0].After.Interfaces, []string{qaTrafficVMGUID}) || steps[0].After.LocalAddr != "192.168.2.1" ||
			steps[0].After.Protocol != fw.UDP || steps[0].After.LocalPort != "20128" || !strings.Contains(strings.Join(warnings, ""), "VMnet8") {
			t.Fatalf("选择保留 Wi-Fi 后未正确生成 VMnet8 阻止项：%s %+v %v", d.previewBlocker, steps, warnings)
		}
		qaViewOfflinePreviewSession(t, a, d.request(steps, warnings))
		capture("checked-preview")
		if !tt.HasText("VMnet8") || !tt.HasText("拦截入站") || a.fw.writing {
			t.Error("预览缺少受影响网卡、操作说明或已触发写入")
		}
	})
}

func TestFWAcceptQuickScopedResetPlan(t *testing.T) {
	forEachPortReviewSize(t, func(t *testing.T, a *App, w, h int) {
		s := &a.fw
		p := &s.policy
		proc := qaTrafficProc(801, "node.exe", qaTrafficProgPath, "服务", time.Unix(1, 0))
		flows := []fw.Flow{
			{Process: proc, Protocol: fw.UDP, LocalPort: 20128, Family: fw.IPv4, LocalAddr: "0.0.0.0"},
			{Process: proc, Protocol: fw.UDP, LocalPort: 20128, Family: fw.IPv6, LocalAddr: "::"},
		}
		s.traffic.ports = buildTrafficPortGroups(flows)
		v := a.fwView()
		v.Filters["family"] = fw.IPv4
		v.Filters["nicGUID"] = qaTrafficWifiGUID
		var rules []fw.Rule
		for i, local := range []string{"10.0.0.5", "2001:db8:1::5"} {
			r := qaTrafficRule(fmt.Sprintf("reset-%d", i), "本机例外 "+local, fw.UDP, "20128", fw.Any, fw.Allow, true)
			r.Program, r.LocalAddr, r.Interfaces = qaTrafficProgPath, local, []string{qaTrafficWifiGUID}
			rules = append(rules, r)
		}
		p.Rules, p.ActiveRules = rules, slices.Clone(rules)
		tt := ui.NewTester(a.MainView, w, h)
		v.More = true
		tt.Frame()
		tt.Frame()
		captureFWDialog(t, tt, fmt.Sprintf("ports-reset-filter-%d", w))
		g := s.traffic.ports[0]
		a.fwOpenQuick(fw.Request{Kind: fw.Change, Origin: a.quickOriginsForGroup(g, qaTrafficWifiGUID)})
		tt.Frame()
		tt.Frame()
		for _, cmd := range []string{"目标权限 Wi-Fi", "恢复默认"} {
			if err := tt.Click(cmd); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			tt.Frame()
		}
		d := a.fwQuickDraft()
		if d == nil || len(d.origin) != 1 || d.origin[0].Family != fw.IPv4 || d.previewBlocker != "" || d.rows[qaTrafficWifiGUID].mode != "恢复默认" {
			t.Fatal("IPv4 选择前提未成立")
		}
		captureFWDialog(t, tt, fmt.Sprintf("ports-reset-quick-%d", w))
		steps, notes := a.buildQuickSteps(d, true)
		if len(steps) != 1 || steps[0].Before == nil || steps[0].Before.LocalAddr != "10.0.0.5" ||
			!strings.Contains(strings.Join(notes, ""), "保留") || !tt.HasText("保留") {
			t.Fatalf("未区分当前 IPv4 绑定和范围外规则：%+v %v", steps, notes)
		}
		s1 := qaViewOfflinePreviewSession(t, a, d.request(steps, notes))
		tt.Frame()
		tt.Frame()
		captureFWDialog(t, tt, fmt.Sprintf("ports-reset-plan-%d", w))
		var scope []string
		for _, st := range s1.plan.Steps {
			if st.Before != nil && st.Kind == fw.Delete {
				scope = append(scope, st.Before.LocalAddr)
			}
		}
		t.Logf("快捷来源地址族=%s 请求=%d 项 最终预览删除=%v 确认禁用原因=%q 真实写入标记=%v", d.origin[0].Family, len(steps), scope, s1.confirmDisabledReason(), s.writing)
		if s.writing || len(s1.plan.Steps) != 1 || !slices.Equal(scope, []string{"10.0.0.5"}) {
			t.Errorf("预览范围错误：%v", scope)
		}
	})
}
