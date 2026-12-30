package ui

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

func qaViewTruePtr(b bool) *bool { return &b }

func TestFWAcceptRuleLinkedBatchScope(t *testing.T) {
	for _, kind := range []string{fw.Enable, fw.Disable, fw.Delete} {
		t.Run(kind, func(t *testing.T) {
			a := qaViewNewApp(t)
			a.fw.tab, a.fw.view = fwRules, nil
			v := a.fwView()
			v.PageSize, v.Page = 1, 1
			v.Source = &fwOrigin{Flows: []fw.Flow{{Direction: fw.Inbound, Protocol: fw.TCP, LocalPort: 8123, Profile: fw.Private}}}
			v.Query, v.Filters["tag"], v.Filters["proto"] = "服务", "维护", "TCP 和 UDP"
			var rules []fw.Rule
			for i, port := range []string{"8123", "8123", "9000", "8123", "8123"} {
				r := qaViewRule(fmt.Sprintf("scope-%d", i), fw.OriginNetShift, "PersistentStore", "服务", port, true)
				r.Program = fw.Any
				r.Enabled = kind != fw.Enable
				if i == 3 {
					r.Name = "其他"
				}
				if i != 4 {
					a.fw.tags.ByInstance[r.Key()] = []fw.Tag{{Name: "维护"}}
				}
				rules = append(rules, r)
				a.fw.rules.setSelected(r.Key(), v, true)
			}
			qaViewSetRules(a, rules)
			shown, _, _, _ := a.fwRuleMatchesInView(v)
			sel := a.fwRuleSelection(&a.fw.rules, shown)
			if len(shown) != 2 || sel.total != 5 || sel.hidden != 3 || sel.writable != 2 || sel.readonly != 0 {
				t.Fatalf("来源与查询、标签交集或分页前计数错误：%+v", sel)
			}
			batch := a.fwFreezeRuleBatch(kind)
			if len(batch.hidden) != 3 || len(batch.keys) != 2 || len(batch.snapshot) != 2 {
				t.Fatalf("隐藏项误入批量清单：%+v", batch.keys)
			}
			req, issue := a.fwBatchRequest(batch)
			if issue != "" || len(req.Steps) != 2 {
				t.Fatalf("跨页可处理范围错误：%s %+v", issue, req)
			}
			for i, step := range req.Steps {
				if step.Kind != kind || step.Before == nil || step.Before.Key() != rules[i].Key() ||
					kind == fw.Delete && step.After != nil || kind != fw.Delete && (step.After == nil || step.After.Enabled != (kind == fw.Enable)) {
					t.Fatalf("批量步骤的对象或意图错误：%+v", step)
				}
			}
			v.Source.Flows[0].LocalPort = 9000
			if req, issue = a.fwBatchRequest(batch); issue == "" || len(req.Steps) != 0 {
				t.Fatal("来源变化后仍可使用旧清单")
			}
		})
	}
}

func TestFWAcceptRuleBatchAndProfileReadGuards(t *testing.T) {
	for name, invalidate := range map[string]func(*firewallWorkspace){
		"读取中":    func(s *firewallWorkspace) { s.reading = true },
		"排队重读":   func(s *firewallWorkspace) { s.readAgain = true },
		"生效集未就绪": func(s *firewallWorkspace) { s.policy.ActiveRules = nil },
		"标签未就绪":  func(s *firewallWorkspace) { s.tags.Version = "" },
		"策略未就绪":  func(s *firewallWorkspace) { s.policy.Version = "" },
		"设备未就绪":  func(s *firewallWorkspace) { s.policy.Device = "" },
		"策略缺失":   func(s *firewallWorkspace) { s.policy.Missing = []string{"PersistentStore 读取失败"} },
		"策略失败":   func(s *firewallWorkspace) { s.policyErr = "模拟失败" },
		"标签失败":   func(s *firewallWorkspace) { s.tagErr = "模拟失败" },
	} {
		t.Run(name, func(t *testing.T) {
			a := qaViewNewApp(t)
			s := &a.fw
			s.tab, s.view = fwRules, nil
			r := qaViewRule("editable", fw.OriginNetShift, "PersistentStore", "可编辑项", "20128", true)
			qaViewSetRules(a, []fw.Rule{r})
			s.rules.setSelected(r.Key(), a.fwView(), true)
			policy, tags := s.policy, s.tags
			reset := func() {
				s.reading, s.readAgain = false, false
				s.policyErr, s.tagErr = "", ""
				s.policy, s.tags = policy, tags
			}
			tt := ui.NewTester(a.MainView, 680, 540)
			assertGuard := func() {
				t.Helper()
				tt.Frame()
				if reason := s.draftReadProblem(); reason == "" || a.fwTop().Error != reason || !tt.HasText(reason) {
					t.Fatalf("读取错误没有显示在当前弹窗：%q / %q", reason, a.fwTop().Error)
				}
				if s.change.active != nil || s.writing {
					t.Fatal("禁用状态触发了提交")
				}
			}
			batch := a.fwFreezeRuleBatch(fw.Disable)
			a.fwOpenBatchDialog(fw.Disable)
			tt.Frame()
			if a.fwTop().Drawer || a.fwTop().Error != "" {
				t.Fatal("批量确认应以普通弹窗打开")
			}
			invalidate(s)
			assertGuard()
			if req, reason := a.fwBatchRequest(batch); reason != s.draftReadProblem() || len(req.Steps) != 0 {
				t.Fatal("无效读数仍生成批量步骤")
			}
			reset()
			tt.Frame()
			if req, reason := a.fwBatchRequest(batch); reason != "" || len(req.Steps) != 1 || !s.rules.selected(r.Key()) || a.fwTop().Error != "" {
				t.Fatal("读数恢复后批量选择或预览状态丢失")
			}
			a.fwPop()

			a.fwOpenProfiles()
			parent, st := a.fwTop(), s.rules.profiles
			st.items[1].inboundSel = "允许"
			steps := st.buildSteps()
			tt.Frame()
			if !parent.Drawer || !st.hasHighRisk(steps) {
				t.Fatal("防护草稿未准备好")
			}
			invalidate(s)
			assertGuard()
			if st.problem(a) != s.draftReadProblem() || !reflect.DeepEqual(steps, st.buildSteps()) {
				t.Fatal("读取异常覆盖了防护草稿")
			}
			reset()
			tt.Frame()
			if parent.Error != "" || st.problem(a) != "" {
				t.Fatal("读数恢复后防护设置未解除阻断")
			}
			a.fwProfilesHighRiskConfirm(st, steps)
			tt.Frame()
			if a.fwTop().Drawer {
				t.Fatal("高风险二次确认不应使用抽屉")
			}
			invalidate(s)
			assertGuard()
			a.fwPop()
			reset()
			tt.Frame()
			if a.fwTop() != parent || s.rules.profiles != st || !reflect.DeepEqual(steps, st.buildSteps()) {
				t.Fatal("退出二次确认时原防护草稿丢失")
			}
			a.fwCloseAll()
		})
	}
}

func TestFWAcceptRuleDrawerScopeConfirmation(t *testing.T) {
	const ack = "我已了解扩大作用范围的风险，继续预览"
	for _, size := range [][2]int{{680, 540}, {1020, 620}, {1560, 900}} {
		w, h := size[0], size[1]
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			a := qaViewNewApp(t)
			a.fw.tab, a.fw.view = fwRules, nil
			r := qaViewRule("rule", fw.OriginNetShift, "PersistentStore", "办公服务", "20128", true)
			qaViewSetRules(a, []fw.Rule{r})
			a.fwOpenEditorForRule(r)
			dlg, ed := a.fwTop(), a.fw.rules.editor
			tt := ui.NewTester(a.MainView, w, h)
			tt.Frame()
			tt.Frame()
			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				tt.Frame()
			}
			if !dlg.Drawer || dlg.Confirm == nil {
				t.Fatal("编辑器缺少独立确认区")
			}
			click("高级设置")
			click("地址与端口")
			if ed.section != 1 {
				t.Fatal("未进入地址与端口")
			}
			if _, ok := tt.Find(ack); ok {
				t.Fatal("范围未变化时出现风险勾选框")
			}
			bottom := bounds(t, tt, "生成变更预览")
			stable := func() bool {
				now := bounds(t, tt, "生成变更预览")
				return nearly(now.X, bottom.X) && nearly(now.Y, bottom.Y) && nearly(now.W, bottom.W) && nearly(now.H, bottom.H)
			}
			click("规则本地端口")
			tt.Key(ui.Cmd, ui.KeyA)
			tt.Type("20128-20130")
			tt.Frame()
			tt.Frame()
			box := bounds(t, tt, ack)
			if !tt.Focused("规则本地端口") || box.H < bodySize || box.Y < 0 || box.X+box.W > float32(w) || box.Y+box.H >= bottom.Y ||
				!ed.previewDisabled() || !tt.HasText("请先确认影响") || !stable() {
				t.Fatalf("风险确认抢焦点、遮挡或移动了预览按钮：%v %v", box, bottom)
			}
			click(ack)
			if !ed.riskAck || ed.previewDisabled() || ed.primary().LocalPort != "20128-20130" {
				t.Fatal("确认风险后未保留可预览的草稿")
			}
			click("本地标签")
			if ed.section != 3 || !stable() || bounds(t, tt, ack).H < bodySize {
				t.Fatal("切页后底栏位置或确认条件变化")
			}
			a.fwCloseAll()
		})
	}
}

func TestFWAcceptRulesFiltersAndIdentity(t *testing.T) {
	a := qaViewNewApp(t)
	a.fw.tab, a.fw.view = fwRules, nil
	v := a.fwView()
	name := strings.Repeat("网络服务", 30)
	var rules []fw.Rule
	for i, proto := range []string{fw.TCP, fw.UDP, fw.TCPUDP, fw.ICMPv6} {
		r := qaViewRule(fmt.Sprintf("native-%d-same-suffix", i), fw.OriginWindows, "PersistentStore", name, "443", true)
		r.Protocol, r.Interfaces = proto, []string{qaViewNIC1}
		if i == 1 {
			r.Interfaces = []string{qaViewNIC2}
		}
		if i == 2 {
			r.Instance = ""
		}
		if i == 3 {
			r.ID.Name = ""
		}
		rules = append(rules, r)
	}
	qaViewSetRules(a, rules)
	for _, tc := range []struct {
		proto string
		count int
	}{{"TCP 和 UDP", 3}, {fw.TCPUDP, 3}, {fw.TCP, 2}, {fw.UDP, 2}, {fw.ICMPv6, 1}} {
		v.Filters["proto"] = tc.proto
		if shown, _, _, _ := a.fwRuleMatchesInView(v); len(shown) != tc.count {
			t.Fatalf("协议 %s 应匹配 %d 条，实际 %d", tc.proto, tc.count, len(shown))
		}
	}
	v.ClearFilters()
	a.fw.policy.Adapters[1].Name = a.fw.policy.Adapters[0].Name
	v.Filters["nicGUID"] = qaViewNIC2
	if shown, _, _, _ := a.fwRuleMatchesInView(v); len(shown) != 1 || shown[0].Key() != rules[1].Key() {
		t.Fatal("同名网卡误按名称合并")
	}
	if fwRuleIfaceSummary(rules[0], a.fw.policy.Adapters) == fwRuleIfaceSummary(rules[1], a.fw.policy.Adapters) {
		t.Fatal("两个同名网卡的可见标识相同")
	}
	v.ClearFilters()
	st := &a.fw.rules
	st.setMatchingSelected(v, rules, true)
	if len(st.sel) != 2 || !st.selected(rules[0].Key()) || !st.selected(rules[1].Key()) || st.selected(rules[2].Key()) || st.selected(rules[3].Key()) {
		t.Fatal("全选没有按单选条件排除缺少身份的规则")
	}
	badges := fwRuleIdentityBadges(rules)
	if badges[rules[0].Key()] == "" || badges[rules[0].Key()] == badges[rules[1].Key()] {
		t.Fatal("同名同尾段规则缺少独立标识")
	}
	v.More = true
	for _, size := range [][2]int{{680, 540}, {1020, 620}, {1560, 900}} {
		tt := ui.NewTester(a.MainView, size[0], size[1])
		tt.Frame()
		for _, label := range []string{"全部标签", "清除筛选条件", "网卡筛选", "新增规则", "全选当前筛选结果", badges[rules[0].Key()]} {
			b, ok := tt.Find(label)
			if !ok || b.X < 0 || b.W <= 0 || b.X+b.W > float32(size[0]) || b.Y+b.H > float32(size[1]) {
				t.Fatalf("%dx%d 入口或独立标识缺失、越界：%s %+v", size[0], size[1], label, b)
			}
		}
		if !tt.HasText("已选 2    可写 2    只读 0    隐藏 0") {
			t.Fatal("窄窗选择时筛选栏或批量统计被隐藏")
		}
	}
}

func TestFWAcceptRuleMissingAndStaleDetails(t *testing.T) {
	a := qaViewNewApp(t)
	a.fw.tab, a.fw.view = fwRules, nil
	if fwRuleAnyText("", "任意") != "未读取" || fwRuleAnyText(fw.Any, "任意") != "任意" {
		t.Fatal("混淆了未读取的条件和明确的任意条件")
	}
	r := qaViewRule("detail", fw.OriginNetShift, "PersistentStore", "原规则", "443", true)
	r.Program, r.Service, r.LocalAddr = "", "", ""
	r.Missing = []string{"Filter:application", "Filter:address", "Filter:service"}
	r.Writable = false
	qaViewSetRules(a, []fw.Rule{r})
	a.fwOpenRuleDetail(r.Key())
	tt := ui.NewTester(a.MainView, 1020, 620)
	tt.Frame()
	if !tt.HasText("未读取") || tt.HasText("全部程序") || tt.HasText("全部服务") || draftWritableClean(r) {
		t.Fatal("详情将未读取的条件表示为全部，或允许直接另存")
	}
	a.fwCloseAll()
	r = qaViewRule("detail", fw.OriginNetShift, "PersistentStore", "原规则", "443", true)
	qaViewSetRules(a, []fw.Rule{r})
	a.fwOpenRuleDetail(r.Key())
	dialog := a.fwTop()
	tt.Frame()
	changed := fw.CloneRule(r)
	changed.Name, changed.Version = "修改后的规则", "v2"
	qaViewSetRules(a, []fw.Rule{changed})
	tt.Frame()
	if a.fwTop() != dialog || !tt.HasText("该规则已变更") || !tt.HasText("原规则") {
		t.Fatal("更新后原详情未保留或缺少变更提示")
	}
	qaViewSetRules(a, nil)
	tt.Frame()
	if a.fwTop() != dialog || !tt.HasText("该规则已移除") || !tt.HasText("原规则") {
		t.Fatal("移除后原详情未保留或缺少提示")
	}
	for _, label := range []string{"编辑规则", "关联端口"} {
		b := bounds(t, tt, label)
		tt.ClickAt(b.X+b.W/2, b.Y+b.H/2)
		tt.Frame()
		if a.fwTop() != dialog || a.fw.rules.editor != nil || a.fw.tab != fwRules {
			t.Fatal("失效详情仍可操作原对象：" + label)
		}
	}
}

func TestFWAcceptRuleEmptySourceDefaults(t *testing.T) {
	a := qaViewNewApp(t)
	v := fwNewView()
	v.Source = &fwOrigin{Flows: []fw.Flow{{Direction: fw.Inbound, Protocol: fw.TCP, LocalPort: 8123, Profile: fw.Private}}}
	for _, tc := range []struct{ dir, want string }{{fw.Inbound, "默认入站动作：阻止"}, {fw.Outbound, "默认出站动作：允许"}} {
		v.Source.Flows[0].Direction = tc.dir
		shown, _, _, text := a.fwRuleMatchesInView(v)
		if len(shown) > 0 || !strings.Contains(text, tc.want) {
			t.Fatalf("没有关联规则时未说明默认动作：%s", text)
		}
	}
	a.fw.policy.ActiveRules = nil
	if _, _, _, text := a.fwRuleMatchesInView(v); !strings.Contains(text, "活动策略读取不完整") {
		t.Fatalf("缺少活动策略时仍给出确定动作：%s", text)
	}
}

func TestFWAcceptRuleEditorModesAndTagErrors(t *testing.T) {
	a := qaViewNewApp(t)
	a.fw.tab, a.fw.view = fwRules, nil
	a.fw.policy.Adapters = nil
	a.fwOpenNewRuleDraft(fw.Inbound)
	ed := a.fw.rules.editor
	ed.primary().Name = "本地草稿"
	ed.primary().Interfaces = []string{qaViewNIC1}
	tt := ui.NewTester(a.MainView, 680, 540)
	tt.Frame()
	if _, ok := tt.Find("返回快捷配置"); ok {
		t.Fatal("普通新建规则错误显示快捷配置入口")
	}
	for _, label := range []string{"高级设置", "网卡与网络"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	if !tt.HasText("当前没有可选的在线网卡") || !tt.HasText("保留离线选择") ||
		ed.primary().Name != "本地草稿" || !reflect.DeepEqual(ed.primary().Interfaces, []string{qaViewNIC1}) {
		t.Fatal("网卡为空时覆盖了既有草稿或离线选择")
	}
	if err := tt.Click("本地标签"); err != nil {
		t.Fatal(err)
	}
	ed.newTagText = strings.Repeat("名", 15)
	tt.Frame()
	if err := tt.Click("添加标签"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("1–14 个字符") || ed.tagError == "" || !ed.previewDisabled() ||
		qaViewCountText(tt.Texts(), ed.tagError) != 1 || a.fwTop().Error != ed.tagError {
		t.Fatal("标签错误应只在固定提示栏显示一次，并暂停预览")
	}
	ed.newTagText = "可撤销"
	tt.Frame()
	if err := tt.Click("添加标签"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ed.tagError != "" || !tt.HasText("✓ 可撤销") || len(ed.previewSteps) != 1 || !ed.previewSteps[0].ChangeTags {
		t.Fatal("添加标签后错误未清除，或标签不可见")
	}
	if err := tt.Click("✓ 可撤销"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(ed.currentSelectedTagsOnly()) != 0 || len(ed.customTags) != 0 || ed.previewSteps[0].ChangeTags {
		t.Fatal("撤销后预览仍包含刚添加的标签")
	}
}

func TestFWAcceptRuleBatchPagesAndProfileImpacts(t *testing.T) {
	a := qaViewNewApp(t)
	a.fw.tab, a.fw.view = fwRules, nil
	v := a.fwView()
	var rules []fw.Rule
	for i := 1; i <= 31; i++ {
		r := qaViewRule(fmt.Sprintf("batch-%d", i), fw.OriginNetShift, "PersistentStore", fmt.Sprintf("第 %d 条", i), "443", true)
		rules = append(rules, r)
		a.fw.rules.setSelected(r.Key(), v, true)
	}
	qaViewSetRules(a, rules)
	v.PageSize = 1
	a.fwOpenBatchDialog(fw.Disable)
	tt := ui.NewTester(a.MainView, 680, 540)
	tt.Frame()
	if err := tt.Click("展开可处理"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, action := range []string{"取消", "返回调整勾选", "生成变更预览"} {
		r := bounds(t, tt, action)
		if r.Y+r.H > 540 || r.X+r.W > 680 {
			t.Fatalf("批量操作区越界：%s %+v", action, r)
		}
	}
	if err := tt.Click("可处理下页"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("第 31 条") {
		t.Fatal("批量清单末项不可达")
	}
	a.fwCloseAll()
	ads := a.fw.policy.Adapters
	ads[1].Name = ads[0].Name
	ads[1].Profiles = []string{fw.Private}
	impact := fwProfileAdapters(fw.Profile{Name: fw.Private, Interfaces: []string{qaViewNIC1, "{" + qaViewNIC1 + "}", "missing"}}, ads)
	if len(impact) != 3 || impact[0].name == impact[1].name || impact[2].guid != "missing" {
		t.Fatalf("防护影响范围未合并双向关联、同名网卡或离线标识：%+v", impact)
	}
}

func qaViewAC16(t *testing.T) {
	app := qaViewNewApp(t)
	local := qaViewRule("NetShift-Local-A1B2C3", fw.OriginNetShift, "PersistentStore", "同名防火墙规则", "20128", true)
	local.Program = `C:\Apps\local-svc.exe`
	local.Interfaces = []string{qaViewNIC1}

	third := qaViewRule("ThirdParty-Rule-Z9Y8X7", fw.OriginThirdPart, "PersistentStore", "同名防火墙规则", "20128", true)
	third.Program = `C:\Apps\third-svc.exe`
	third.RemoteAddr = "192.168.2.50"
	third.Origin = fw.OriginThirdPart

	gpo := qaViewRule("GPO-Managed-Q7W6E5", fw.OriginGPO, "ActiveStore", "同名防火墙规则", "59999", false)
	gpo.Origin = fw.OriginGPO
	gpo.Persistent = false
	gpo.ID.Store = "ActiveStore"
	gpo.Program = `C:\Apps\gpo-svc.exe`
	gpo.ReadOnlyReason = "组策略（GPO）来源，原策略受管理只读"
	qaViewSetRules(app, []fw.Rule{local, third, gpo})
	app.fw.tags.Tags = []fw.Tag{{Name: "受管标签", Color: "#2563EB"}}
	app.fw.tags.ByInstance = map[string][]fw.Tag{third.Key(): {{Name: "受管标签", Color: "#2563EB"}}}

	app.fw.tab = fwRules
	app.fw.view = app.fw.views[fwRules]
	v := app.fwView()
	v.More = true
	tt := ui.NewTester(app.MainView, 1280, 860)
	tt.Frame()

	// 重名规则显示区分标识尾段；三种来源同时可见。
	for _, r := range []fw.Rule{local, third, gpo} {
		wantLine := fwRuleShortID(r.ID.Name)
		if _, ok := tt.Find(wantLine); !ok {
			t.Fatalf("同名规则未展示身份尾段 %q: %v", wantLine, tt.Texts())
		}
	}
	if !tt.HasText("第三方应用") || !tt.HasText("组策略") || !tt.HasText("NetShift") {
		t.Fatalf("来源分类未分别显示: %v", tt.Texts())
	}

	// 按来源下拉筛选「组策略」。
	if err := tt.Click("全部来源"); err != nil {
		t.Fatalf("点击来源筛选下拉: %v", err)
	}
	// 来源列也含有同名文本。使用下拉控件的键盘选择，避免命中表格。
	tt.Key(0, ui.KeyHome)
	for range 4 {
		tt.Key(0, ui.KeyDown)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if v.Filters["origin"] != fw.OriginGPO || v.Shown != 1 {
		t.Fatalf("来源筛选结果错误: origin=%q shown=%d", v.Filters["origin"], v.Shown)
	}
	if _, ok := tt.Find(fwRuleShortID(third.ID.Name)); ok {
		t.Fatalf("筛选后隐藏的其他来源规则仍被渲染")
	}

	// 清除筛选条件恢复全部来源列表。
	if err := tt.Click("清除筛选条件"); err != nil {
		t.Fatalf("点击清除筛选条件: %v", err)
	}
	tt.Frame()
	if (v.Filters["origin"] != "" && v.Filters["origin"] != "全部来源") || v.Shown != 3 {
		t.Fatalf("清除筛选条件未恢复全部规则: filters=%v shown=%d", v.Filters, v.Shown)
	}

	// 可写项编辑精确定位到对应原生实例（同名不误取）。
	app.fwOpenEditorForRule(local)
	ed := app.fw.rules.editor
	if ed == nil || len(ed.seeds) != 1 || ed.seeds[0].draft.ID.Name != local.ID.Name || ed.seeds[0].before == nil || ed.seeds[0].before.Key() != local.Key() {
		t.Fatalf("本地规则编辑草稿未精确定位原实例: %+v", ed)
	}
	app.fwPop()
	app.fwOpenEditorForRule(third)
	ed2 := app.fw.rules.editor
	if ed2 == nil || ed2.seeds[0].draft.Program != third.Program || ed2.seeds[0].before.Key() != third.Key() {
		t.Fatalf("第三方同名规则编辑草稿定位错误: %+v", ed2)
	}
	app.fwPop()

	// 受管项：详情解释身份/范围/限制，编辑按钮禁用且入口给原因，不生成编辑草稿。
	app.fwOpenRuleDetail(gpo.Key())
	tt.Frame()
	if !tt.HasText(gpo.ID.Name) || !tt.HasText(fw.OriginGPO) || !tt.HasText("系统写入限制："+gpo.ReadOnlyReason) || !tt.HasText("系统字段写操作受限，已保留标签入口") {
		t.Fatalf("受管规则详情缺少身份或限制说明: %v", tt.Texts())
	}
	// 跟随右侧详情区的实际位置滚动，避免操作到背景列表。
	scrollDetail := func() {
		closeBtn := bounds(t, tt, "关闭")
		tt.Scroll(closeBtn.X+closeBtn.W, closeBtn.Y-200, 0, 1500)
	}
	scrollDetail()
	tt.Frame()
	if rEdit, ok := tt.Find("编辑规则"); !ok || rEdit.Y+rEdit.H > 860 {
		t.Fatalf("滚动弹窗正文后仍无法查看底部编辑按钮: %v ok=%v", rEdit, ok)
	}
	if err := tt.Click("编辑规则"); err != nil {
		t.Fatalf("点击受管详情中的编辑按钮（应禁用忽略）: %v", err)
	}
	if app.fw.rules.editor != nil {
		t.Fatalf("受管规则的详情编辑按钮绕过只读限制生成了草稿")
	}
	app.fwPop()
	app.fwOpenEditorForRule(gpo)
	if app.fw.rules.editor != nil || app.fwTop() == nil || !strings.Contains(app.fwTop().Title, "规则不可编辑") || !tt.HasText(gpo.ReadOnlyReason) {
		t.Fatalf("直接尝试编辑受管规则未给出限制解释")
	}
	app.fwPop()

	// 可写项详情显示原生标识、范围与同名计数，编辑按钮打开对应实例。
	app.fwOpenRuleDetail(local.Key())
	tt.Frame()
	if !tt.HasText(local.ID.Name) || !tt.HasText("同名规则 3 条") || !tt.HasText(local.Program) {
		t.Fatalf("本地规则详情身份信息不完整")
	}
	scrollDetail()
	tt.Frame()
	if err := tt.Click("编辑规则"); err != nil {
		t.Fatalf("滚动后点击本地规则详情编辑按钮: %v", err)
	}
	if app.fw.rules.editor == nil || app.fw.rules.editor.seeds[0].before.Key() != local.Key() {
		t.Fatalf("详情「编辑规则」未定位本地原实例")
	}
	app.fwPop()

	// 关联端口：有监听的可写规则匹配监听行；未监听项保留条件并可返回规则管理。
	gLocal, _ := qaViewPortGroup(local.Program, "local-svc.exe", 9101, "192.168.2.10", 20128, fw.TCP)
	app.fw.traffic.ports = []trafficPortGroup{gLocal}
	app.fwOpenRuleDetail(local.Key())
	tt.Frame()
	scrollDetail()
	tt.Frame()
	if err := tt.Click("关联端口"); err != nil {
		t.Fatalf("点击本地规则关联端口: %v", err)
	}
	tt.Frame()
	if app.fw.tab != fwPorts || app.fwView().Source == nil || app.fwView().Source.Rule == nil || app.fwView().Source.Rule.Key() != local.Key() {
		t.Fatalf("规则详情「关联端口」未携带原规则进入端口页")
	}
	if app.fwView().Shown != 1 || !tt.HasText("20128") {
		t.Fatalf("关联端口未匹配到对应监听行: shown=%d", app.fwView().Shown)
	}
	// 返回规则管理后原关联来源栈清空回普通规则视图，再测未监听项。
	app.fwSelectTab(fwRules)
	qaViewSetRules(app, []fw.Rule{local, third, gpo})
	app.fwOpenRuleDetail(gpo.Key())
	tt.Frame()
	scrollDetail()
	tt.Frame()
	if err := tt.Click("关联端口"); err != nil {
		t.Fatalf("点击未监听规则关联端口: %v", err)
	}
	tt.Frame()
	if app.fw.tab != fwPorts || app.fwView().Source == nil || app.fwView().Source.Rule == nil || app.fwView().Source.Rule.LocalPort != "59999" || !tt.HasText("当前没有符合该规则条件的监听或绑定") {
		t.Fatalf("未监听关联项未保留条件与说明: tab=%d texts=%v", app.fw.tab, tt.Texts())
	}
	if err := tt.Click("返回来源"); err != nil {
		t.Fatalf("点击未监听项「返回来源」: %v", err)
	}
	tt.Frame()
	if app.fw.tab != fwRules {
		t.Fatalf("未监听关联项返回未回到规则管理: tab=%d", app.fw.tab)
	}
}

func qaViewAC17(t *testing.T) {
	app := qaViewNewApp(t)
	progPath := `C:\Tools\node-qa.exe`
	g, _ := qaViewPortGroup(progPath, "node-qa.exe", 20128, "192.168.2.10", 20128, fw.TCP)
	app.fw.traffic.ports = []trafficPortGroup{g}
	origins := app.quickOriginsForGroup(g, qaViewNIC1)
	if len(origins) == 0 {
		t.Fatal("quickOriginsForGroup 为空")
	}
	// 从 TCP 监听行进入快捷配置（等价 requestPortQuick 复核通过后的真实构造，避开系统 RecheckFlow）。
	app.fwOpenQuick(fw.Request{
		Title: quickRequestTitle(origins[0]), Kind: fw.Change, Origin: origins,
		PolicyVersion: app.fw.policy.Version, TagVersion: app.fw.tags.Version,
	})
	tt := ui.NewTester(app.MainView, 1280, 900)
	tt.Frame()
	quick := app.fwTop()
	if quick == nil || !strings.Contains(quick.Title, "TCP 20128") || !tt.HasText("node-qa.exe（PID 20128）") {
		t.Fatalf("快捷配置弹窗未带入程序与端口: %+v", app.fwTop())
	}
	if err := tt.Click("程序信息"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.fwTop() == quick || !tt.HasText(progPath) || !tt.HasText("192.168.2.10") {
		t.Fatal("程序信息未保留原始程序路径或绑定")
	}
	if err := tt.Click("关闭"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if app.fwTop() != quick {
		t.Fatal("关闭程序信息后未返回原快捷配置")
	}

	// 在快捷配置中选择指定 IP/网段，填允许来源（真实下拉与输入框交互）。
	if err := tt.Click("目标权限 以太网-来宾"); err != nil {
		t.Fatalf("点击快捷行目标权限下拉: %v", err)
	}
	if err := tt.Click("仅允许指定 IP/网段"); err != nil {
		t.Fatalf("选择指定 IP/网段: %v", err)
	}
	tt.Frame()
	remoteField := bounds(t, tt, "允许来源 IP 或网段 以太网-来宾")
	tt.ClickAt(remoteField.X+30, remoteField.Y+remoteField.H/2)
	tt.Type("192.168.2.0/24")
	tt.Frame()

	// 端口快捷弹窗保留在栈中，直接进入高级设置。
	if err := tt.Click("高级编辑"); err != nil {
		t.Fatalf("点击高级编辑: %v", err)
	}
	tt.Frame()
	ed := app.fw.rules.editor
	if ed == nil {
		t.Fatal("高级编辑未打开编辑器")
	}
	if ed.programText != progPath || ed.localPortText != "20128" || ed.protoLabel != "TCP" {
		t.Fatalf("高级编辑未保留程序、端口、协议: prog=%q lport=%q proto=%q", ed.programText, ed.localPortText, ed.protoLabel)
	}

	if !ed.advanced || !ed.fromQuick || len(app.fw.dialogs) != 2 || app.fw.dialogs[0] != quick || !app.fwTop().Drawer {
		t.Fatal("未直接进入高级设置，或原快捷配置已丢失")
	}

	// 选择双向、TCP 和 UDP（通过真实 Select 下拉），填两端限制。
	if err := tt.Click("入站"); err != nil {
		t.Fatalf("点击方向下拉: %v", err)
	}
	if err := tt.Click("双向"); err != nil {
		t.Fatalf("选择双向: %v", err)
	}
	if err := tt.Click("规则协议"); err != nil {
		t.Fatalf("点击协议下拉: %v", err)
	}
	if err := tt.Click("TCP 和 UDP"); err != nil {
		t.Fatalf("选择 TCP 和 UDP: %v", err)
	}
	ed.localAny = false
	ed.localAddrText = "192.168.2.10"
	ed.remoteAny = false
	ed.remoteAddrText = "192.168.2.0/24"
	ed.localPortAny = false
	ed.localPortText = "20128"
	ed.remotePortAny = false
	ed.remotePortText = "4000"
	tt.Frame()
	tt.Frame()

	if len(ed.errFields) != 0 {
		t.Fatalf("高级两端限制校验失败: %v", ed.errFields)
	}
	if ed.dirLabel != "双向" || ed.protoLabel != "TCP 和 UDP" {
		t.Fatalf("方向或协议未切换: %q %q", ed.dirLabel, ed.protoLabel)
	}

	qaViewAssertFourCombos := func(stage string) {
		t.Helper()
		if len(ed.previewSteps) != 4 {
			t.Errorf("产品缺陷 AC-17 (%s): 期望 4 条方向×协议拆分步骤, 实际 %d (split=%s)", stage, len(ed.previewSteps), ed.splitSummary)
		}
		want := map[[2]string]bool{
			{fw.Inbound, fw.TCP}: false, {fw.Inbound, fw.UDP}: false,
			{fw.Outbound, fw.TCP}: false, {fw.Outbound, fw.UDP}: false,
		}
		for _, st := range ed.previewSteps {
			r := st.After
			if r == nil {
				t.Fatalf("%s: 步骤缺 After", stage)
			}
			key := [2]string{r.Direction, r.Protocol}
			if _, ok := want[key]; !ok {
				t.Fatalf("%s: 意外方向/协议组合 %v", stage, key)
			}
			want[key] = true
			if r.LocalAddr != "192.168.2.10" || r.RemoteAddr != "192.168.2.0/24" ||
				r.LocalPort != "20128" || r.RemotePort != "4000" || !strings.EqualFold(r.Program, progPath) {
				t.Fatalf("%s: 组合 %v 丢失两端限制: %+v", stage, key, r)
			}
		}
		for k, seen := range want {
			if !seen {
				t.Errorf("%s: 缺少方向协议组合 %v", stage, k)
			}
		}
		if !tt.HasText("输入条件拆分为 4 条原生规则") {
			t.Errorf("%s: 拆分摘要未展示 4 条组合: %s", stage, ed.splitSummary)
		}
	}
	qaViewAssertFourCombos("高级设置四项预览")
	if !ed.previewDisabled() || !tt.HasText("请先确认影响") {
		t.Fatal("从单一协议扩展到双向双协议时未要求确认")
	}
	if err := tt.Click("本地标签"); err != nil {
		t.Fatal(err)
	}
	ed.newTagText = "维护窗口"
	tt.Frame()
	if err := tt.Click("添加标签"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("✓ 维护窗口") || !ed.tagSel["维护窗口"] {
		t.Fatal("新标签没有即时显示和选中")
	}
	if err := tt.Click("我已了解扩大作用范围的风险，继续预览"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ed.previewDisabled() {
		t.Fatalf("确认扩大范围后仍阻断：%s", ed.previewProblem())
	}
	for _, step := range ed.previewSteps {
		if !step.ChangeTags || len(step.TagsAfter) != 1 || step.TagsAfter[0].Name != "维护窗口" {
			t.Fatalf("拆分丢失标签：%+v", step)
		}
	}

	// 切回基本设置并点「预览拆分影响」（纯内存计算，真实按钮处理逻辑）。
	if err := tt.Click("基本设置"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("预览拆分影响"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ed.advanced {
		t.Fatal("未切回基本设置")
	}
	qaViewAssertFourCombos("切回基本设置预览")
	if !tt.HasText("已保留的高级设置") || !tt.HasText("远端地址限制：192.168.2.0/24") || !tt.HasText("本地标签：维护窗口") {
		t.Fatalf("基本设置未以摘要保留高级限制: %v", tt.Texts())
	}

	// 再经「返回快捷配置」回到原端口快捷弹窗，扩展条件保留且可再进高级核对。
	if err := tt.Click("返回快捷配置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.fw.rules.editor != nil || app.fwTop() != quick || !strings.Contains(app.fwTop().Title, "TCP 20128") {
		t.Fatalf("切回快捷配置未回到快捷弹窗")
	}
	if !tt.HasText("已保留高级编辑器传来的 4 项扩展条件") {
		t.Fatalf("快捷配置弹窗未显示保留的扩展条件: %v", tt.Texts())
	}
	if err := tt.Click("高级编辑"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	ed = app.fw.rules.editor
	if ed == nil {
		t.Fatal("再次进入高级编辑失败")
	}
	tt.Frame()
	qaViewAssertFourCombos("快捷配置往返后再核对")
	if !ed.advanced || !ed.tagSel["维护窗口"] || ed.dirLabel != "双向" || ed.protoLabel != "TCP 和 UDP" || !reflect.DeepEqual(ed.baseReq.Origin, origins) {
		t.Fatal("往返后组合字段、标签或端口来源丢失")
	}
	app.fwCloseAll()
}

func qaViewAC22(t *testing.T) {
	app := qaViewNewApp(t)
	rExec := qaViewRule("NetShift-batch-exec", fw.OriginNetShift, "PersistentStore", "可见-执行目标", "3001", true)
	rAlready := qaViewRule("NetShift-batch-already", fw.OriginNetShift, "PersistentStore", "可见-已符合项", "3002", true)
	rAlready.Enabled = false
	rHidden := qaViewRule("NetShift-batch-hidden", fw.OriginNetShift, "PersistentStore", "隐藏-勾选保留", "3003", true)
	rROGPO := qaViewRule("GPO-batch-ro", fw.OriginGPO, "ActiveStore", "可见-组策略只读", "3004", false)
	rROGPO.Origin = fw.OriginGPO
	rROGPO.ID.Store = "ActiveStore"
	rROGPO.Persistent = false

	// 原生采集可写来源但带未支持条件导致 Writable=false 的持久只读项
	// （rules_assemble_windows.go: r.Writable = nativeWritable && len(Missing)==0 && len(editBlock)==0）。
	rROCond := qaViewRule("ThirdParty-batch-cond", fw.OriginThirdPart, "PersistentStore", "可见-条件受限只读", "3005", false)
	rROCond.Origin = fw.OriginThirdPart
	rROCond.ReadOnlyReason = "需保留的原生附加条件：RemoteAddress"

	// 勾选后消失项：仍在 sel 中，但已从当前 policy.Rules 消失。
	rGone := qaViewRule("NetShift-batch-gone", fw.OriginNetShift, "PersistentStore", "消失项", "3006", true)

	rules := []fw.Rule{rExec, rAlready, rHidden, rROGPO, rROCond}
	qaViewSetRules(app, rules)
	origEnabled := map[string]bool{}
	for _, r := range app.fw.policy.Rules {
		origEnabled[r.Key()] = r.Enabled
	}
	app.fw.tab = fwRules
	app.fw.view = app.fw.views[fwRules]
	v := app.fwView()
	st := &app.fw.rules
	for _, r := range rules {
		*st.selPtr(r.Key(), v) = true
	}
	st.sel[rGone.Key()] = qaViewTruePtr(true)
	v.Query = "可见" // 仅 rHidden 一条勾选规则被筛选隐藏。

	bs := app.fwFreezeRuleBatch(fw.Disable)
	if len(bs.hidden) != 1 || bs.hidden[0].Key() != rHidden.Key() || len(bs.keys) != 5 {
		t.Fatalf("隐藏/冻结清单构造不符: hidden=%d keys=%d", len(bs.hidden), len(bs.keys))
	}

	// 打开真实批量停用对话框：隐藏项排除并列明数量，选择计数同步显示隐藏数。
	app.fwOpenBatchDialog(fw.Disable)
	tt := ui.NewTester(app.MainView, 1280, 900)
	tt.Frame()
	if app.fwTop() == nil || !strings.Contains(app.fwTop().Title, "批量停用") {
		t.Fatalf("批量停用对话框未打开: %+v", app.fwTop())
	}
	if !tt.HasText("已排除筛选隐藏 1 项") {
		t.Fatalf("批量对话框未列明排除 1 条隐藏项: %v", tt.Texts())
	}
	if !tt.HasText("已选 6    可写 2    只读 2    隐藏 2") {
		t.Fatalf("选择栏未展示已选、可写、只读和隐藏数量: %v", tt.Texts())
	}

	g := app.fwBatchClassify(bs)
	findIn := func(list []fw.Rule, key string) bool {
		for _, r := range list {
			if r.Key() == key {
				return true
			}
		}
		return false
	}
	if len(g.exec) != 1 || g.exec[0].Key() != rExec.Key() {
		t.Errorf("产品缺陷 AC-22: 可执行子集应只有 1 个目标可写启用项, 实际 exec=%v（PersistentStore 且 Writable=false 的只读规则被 RulesCanToggleDelete/fwBatchClassify 归入可执行）", qaViewRuleIDs(g.exec))
	}
	if len(g.already) != 1 || g.already[0].Key() != rAlready.Key() {
		t.Errorf("已符合（已停用）项未单列: already=%v", qaViewRuleIDs(g.already))
	}
	if !findIn(g.readonly, rROGPO.Key()) || !findIn(g.readonly, rROCond.Key()) || len(g.readonly) != 2 {
		t.Errorf("产品缺陷 AC-22: 只读/受限项未全部单列（期望 readonly 2，实际 %v；exec=%v）", qaViewRuleIDs(g.readonly), qaViewRuleIDs(g.exec))
	}
	if len(g.gone) != 1 || g.gone[0] != rGone.Key() {
		t.Errorf("勾选后消失项未单列: gone=%v", g.gone)
	}
	if !tt.HasText("已符合 1") || !tt.HasText("只读/受限 2") || !tt.HasText("已消失 1") || !tt.HasText("可处理 1") {
		t.Errorf("批量对话框分组计数文本不符（期望 可处理1/已符合1/只读2/已消失1）: %v", tt.Texts())
	}

	// 存在非可执行项时默认暂停预览，要求明确「仅处理可执行项」。
	if _, problem := app.fwBatchRequest(bs); problem == "" {
		t.Fatal("子集尚未确认时生成了可执行请求")
	}
	if err := tt.Click("展开只读/受限"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(rROGPO.ReadOnlyReason) || !tt.HasText(rROCond.ReadOnlyReason) {
		t.Fatalf("展开后缺失逐项只读原因：%v", tt.Texts())
	}
	if err := tt.Click("仅处理可执行项"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find("生成变更预览"); !ok {
		t.Fatal("选择仅处理可执行项后未出现批量预览按钮")
	}

	// 「返回调整勾选」关闭批量框且不写入。
	app.fwCloseAll()
	tt.Frame()
	app.fwOpenBatchDialog(fw.Disable)
	tt.Frame()
	if err := tt.Click("返回调整勾选"); err != nil {
		t.Fatal(err)
	}
	if app.fwTop() != nil || app.fw.writing {
		t.Fatalf("返回调整勾选未关闭对话框或触发了写入")
	}

	// 仅对 g.exec 生成停用步骤并 BuildChangePlan：隐藏/只读/已符合/消失均不进入系统步骤。
	execSet := map[string]bool{rExec.Key(): true}
	bs.subsetOK = true
	req, problem := app.fwBatchRequest(bs)
	if problem != "" || len(req.Steps) != 1 || req.Steps[0].Before.Key() != rExec.Key() {
		t.Fatalf("仅处理可执行项的请求范围错误：%s %+v", problem, req)
	}
	plan := fw.BuildChangePlan(context.Background(), req, app.fw.policy, app.fw.tags, nil, nil, map[string]string{}, true, "ac22seed")
	for _, stp := range plan.Steps {
		if stp.Before != nil && !execSet[stp.Before.Key()] {
			t.Fatalf("变更计划包含非指定行（隐藏/只读/消失）: %s", stp.Before.Name)
		}
	}
	if app.fw.writing || app.fw.change.active != nil {
		t.Fatalf("未确认批量流程产生了执行会话")
	}
	for _, r := range app.fw.policy.Rules {
		if r.Enabled != origEnabled[r.Key()] {
			t.Fatalf("未确认批量预览改动了规则 %s 原启停状态", r.Name)
		}
	}
}

func qaViewRuleIDs(rs []fw.Rule) []string {
	out := make([]string, 0, len(rs))
	for _, r := range rs {
		out = append(out, r.ID.Name)
	}
	return out
}

func qaViewAC23(t *testing.T) {
	app := qaViewNewApp(t)
	rSel := qaViewRule("NetShift-ac23-shared", fw.OriginNetShift, "PersistentStore", "两个关联视图同选规则", "20128", true)
	rEnable := qaViewRule("NetShift-ac23-enable", fw.OriginNetShift, "PersistentStore", "待启用冲突规则", "20128", true)
	rEnable.Enabled = false
	rEnable.Action = fw.Allow
	rEnable.RemoteAddr = "192.168.2.0/24"
	rEnable.Program = `C:\Tools\qa-service.exe`

	rBlock := qaViewRule("NetShift-ac23-block", fw.OriginThirdPart, "PersistentStore", "既有显式阻止规则", "20128", true)
	rBlock.Action = fw.Block
	rBlock.RemoteAddr = fw.Any
	rBlock.Program = fw.Any

	rClean := qaViewRule("NetShift-ac23-clean", fw.OriginNetShift, "PersistentStore", "同组干净规则", "31888", true)
	rClean.Enabled = false
	rDel := qaViewRule("NetShift-ac23-del", fw.OriginNetShift, "PersistentStore", "批量删除对象", "30999", true)
	qaViewSetRules(app, []fw.Rule{rSel, rEnable, rBlock, rClean, rDel})
	qaViewSetRules(app, app.fw.policy.Rules) // 确保 ActiveRules 包含启用规则

	app.fw.tab = fwRules
	app.fw.view = app.fw.views[fwRules]
	vA := app.fwView()
	app.fwRelatedRules([]fw.Flow{{Direction: fw.Inbound, Protocol: fw.TCP, LocalPort: 20128}}, "关联视图A")
	vLinkA := app.fwView()
	bA := app.fw.rules.selPtr(rSel.Key(), vLinkA)
	*bA = true
	app.fwLink(fwRules, fwOrigin{Summary: "关联视图B", Flows: []fw.Flow{{Direction: fw.Inbound, Protocol: fw.TCP, LocalPort: 20128}}})
	vLinkB := app.fwView()
	bB := app.fw.rules.selPtr(rSel.Key(), vLinkB)
	*bB = true
	_ = vA

	tt := ui.NewTester(app.MainView, 1280, 920)
	tt.Frame()
	if bA != bB || len(app.fw.rules.sel) != 1 {
		t.Fatalf("同一规则在两个关联视图选中未共享稳定身份勾选: len(sel)=%d", len(app.fw.rules.sel))
	}
	if !tt.HasText("已选 1    可写 1    只读 0    隐藏 0") {
		t.Fatalf("选择栏未按原生实例去重计数: %v", tt.Texts())
	}
	app.fw.rules.clearSelection(vLinkB)
	tt.Frame()
	if len(app.fw.rules.sel) != 0 {
		t.Fatal("清空选择后重绘又将未选中的规则写入了选择表")
	}
	rowLabel := "选择规则 " + rSel.Name + " " + fwRuleShortID(rSel.ID.Name)
	for _, want := range []bool{true, false} {
		if err := tt.Click(rowLabel); err != nil {
			t.Fatalf("切换单行勾选：%v", err)
		}
		tt.Frame()
		if app.fw.rules.selected(rSel.Key()) != want || vLinkB.Selected[rSel.Key()] != want {
			t.Fatalf("当前视图和跨视图勾选状态应均为 %v", want)
		}
	}
	for _, count := range []int{3, 0} {
		if err := tt.Click("全选当前筛选结果"); err != nil {
			t.Fatalf("切换筛选内全选：%v", err)
		}
		tt.Frame()
		if len(app.fw.rules.sel) != count || app.fw.rules.selected(rClean.Key()) || app.fw.rules.selected(rDel.Key()) {
			t.Fatalf("期望只勾选当前关联范围内的 %d 条规则，实际 %d 条", count, len(app.fw.rules.sel))
		}
	}
	app.fwCloseAll()
	app.fwSelectTab(fwRules)
	st := &app.fw.rules
	st.sel[rEnable.Key()] = qaViewTruePtr(true)
	st.sel[rClean.Key()] = qaViewTruePtr(true)

	// 保留实际批量父窗，仅给离线计划补上同组依赖，复用产品请求构造。
	app.fwOpenBatchDialog(fw.Enable)
	batchDialog := app.fwTop()
	reqEnable, problem := app.fwBatchRequest(app.fwFreezeRuleBatch(fw.Enable))
	if problem != "" || len(reqEnable.Steps) != 2 || batchDialog == nil {
		t.Fatalf("建立批量启用父窗和离线请求失败：%s %+v", problem, reqEnable)
	}
	for i := range reqEnable.Steps {
		reqEnable.Steps[i].Group = "ac23-dep-grp"
	}
	sess := qaViewOfflinePreviewSession(t, app, reqEnable)
	tt.Frame()

	// 目标 rEnable 与既有显式阻止冲突 -> 未解决时暂停确认，冲突卡可见。
	var blockConflict *fw.ChangeConflict
	for i := range sess.plan.Conflicts {
		if sess.plan.Conflicts[i].Kind == "explicit_block" {
			blockConflict = &sess.plan.Conflicts[i]
			break
		}
	}
	if blockConflict == nil {
		t.Fatalf("启用允许规则未识别出与显式阻止规则的冲突: conflicts=%+v blockers=%v", sess.plan.Conflicts, sess.plan.Blockers)
	}
	if blockConflict.Resolved || sess.confirmDisabledReason() == "" || len(sess.plan.Blockers) == 0 {
		t.Fatalf("冲突未解决时未暂停确认: resolved=%v reason=%q blockers=%v", blockConflict.Resolved, sess.confirmDisabledReason(), sess.plan.Blockers)
	}
	if !tt.HasText("待明确选择") || !tt.HasText("确认已禁用") {
		t.Fatalf("预览 UI 未展示未决冲突与确认禁用横幅: %v", tt.Texts())
	}
	// 点击确认按钮（禁用态）不产生执行或写入。
	if err := tt.Click(sess.confirmLabel()); err != nil {
		// 禁用按钮文本仍可 Find/ClickAt；忽略错误但核对状态。
		_ = err
	}
	tt.Frame()
	if sess.running || sess.done || app.fw.writing || app.fw.change.active != sess {
		t.Fatalf("冲突未解决时点击确认触发了执行")
	}

	// 依赖组不可只执行一部分：onlyExec 下未决冲突项与同 Group 干净项整组排除。
	sess.onlyExec = true
	sess.rebuild()
	tt.Frame()
	if sess.plan.NoDiff || sess.plan.PureTags || sess.confirmDisabledReason() == "" || len(sess.plan.Steps) != 0 {
		t.Fatal("整组排除应保持禁用，不能显示为已符合目标或纯标签操作")
	}
	for _, stp := range sess.plan.Steps {
		if stp.Before != nil && (stp.Before.Key() == rEnable.Key() || stp.Before.Key() == rClean.Key()) {
			t.Errorf("onlyExec 下未解决依赖组仍进入了可执行 plan.Steps: %+v", stp)
		}
	}
	visGroupItems := 0
	for _, it := range sess.plan.Items {
		if it.Group == "ac23-dep-grp" {
			if !it.Excluded || it.ExcludeReason == "" || len(it.Steps) != 0 {
				t.Errorf("onlyExec 下同组依赖项未标记 Excluded: %+v", it)
			}
			visGroupItems++
		}
	}
	if visGroupItems != 2 || !tt.HasText("本次不执行") {
		t.Errorf("产品缺陷 AC-23: 依赖组虽在 plan.Steps 中排除（len(Steps)=%d），但被排除项未保留在 plan.Items（可见组项=%d/2）且 UI 未显示「本次不执行」（change_plan.go excluded continue 跳过 plan.Items 追加）",
			len(sess.plan.Steps), visGroupItems)
	}
	sess.onlyExec = false
	sess.rebuild()
	tt.Frame()

	// 选择处理方案解决冲突后，冲突标记已选择，计划含伴随步骤；未点击最终确认前仍零写入。
	var optDisable fw.ChangeOption
	foundOpt := false
	for _, o := range blockConflict.Options {
		if o.ID == "disable" && !o.Disabled {
			optDisable = o
			foundOpt = true
		}
	}
	if !foundOpt {
		t.Fatalf("explicit_block 冲突缺少可用的停用方案: %+v", blockConflict.Options)
	}
	if _, ok := tt.Find(optDisable.Label); !ok {
		t.Fatalf("冲突处理 Radio 方案未渲染: %s", optDisable.Label)
	}
	sess.choices[blockConflict.ID] = "disable"
	sess.rebuild()
	tt.Frame()
	resolvedOK := false
	for _, cf := range sess.plan.Conflicts {
		if cf.ID == blockConflict.ID {
			resolvedOK = cf.Resolved
		}
	}
	if !resolvedOK {
		t.Fatalf("explicit_block 选择方案后仍未标记已解决: %+v", sess.plan.Conflicts)
	}
	// 同目标还可能叠加宽允许等其他非信息冲突；逐项明确选择非 skip 的可用方案后再核对放行。
	for _, cf := range sess.plan.Conflicts {
		if cf.Severity == fw.ConflictInfo || sess.choices[cf.ID] != "" {
			continue
		}
		chosenID := ""
		for _, o := range cf.Options {
			if !o.Disabled && o.ID == "keep" {
				chosenID = o.ID
				break
			}
		}
		if chosenID == "" {
			for _, o := range cf.Options {
				if !o.Disabled && o.ID != "skip" {
					chosenID = o.ID
					break
				}
			}
		}
		if chosenID != "" {
			sess.choices[cf.ID] = chosenID
		}
	}
	sess.rebuild()
	tt.Frame()
	if sess.confirmDisabledReason() != "" {
		t.Fatalf("逐项选择冲突方案后确认仍被阻断: reason=%s blockers=%v", sess.confirmDisabledReason(), sess.plan.Blockers)
	}
	hasTargetEnable, hasBlockDisable := false, false
	for _, stp := range sess.plan.Steps {
		if stp.After != nil && stp.After.Key() == rEnable.Key() && stp.After.Enabled {
			hasTargetEnable = true
		}
		if stp.Kind == fw.Disable && stp.Before != nil && stp.Before.Key() == rBlock.Key() {
			hasBlockDisable = true
		}
	}
	if !hasTargetEnable || !hasBlockDisable {
		t.Fatalf("解决冲突后的计划缺少目标启用或冲突伴随停用步骤: enable=%v blockDisable=%v", hasTargetEnable, hasBlockDisable)
	}
	for _, r := range app.fw.policy.Rules {
		for _, orig := range []fw.Rule{rEnable, rBlock, rClean} {
			if r.Key() == orig.Key() && r.Enabled != orig.Enabled {
				t.Fatalf("预览未确认时内存规则启停被改动: %s", r.Name)
			}
		}
	}

	// 批量来源直接返回原勾选窗。无父窗的启用操作只取消，不补造规则编辑步骤。
	if err := tt.Click("返回修改"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.fwTop() != batchDialog || app.fw.rules.editor != nil || !sess.closed || !st.selected(rEnable.Key()) || !st.selected(rClean.Key()) {
		t.Fatal("预览未返回原批量弹窗、丢失勾选或错误生成了规则编辑草稿")
	}
	app.fwCloseAll()
	reqEnable.Steps = reqEnable.Steps[:1]
	single := qaViewOfflinePreviewSession(t, app, reqEnable)
	tt.Frame()
	if tt.HasText("返回高级编辑") || tt.HasText("返回修改") {
		t.Fatal("没有父窗的启用请求不应进入编辑器")
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !single.closed || app.fw.rules.editor != nil || app.fwTop() != nil {
		t.Fatal("独立启用预览取消后生成了编辑草稿")
	}

	// 同一原生对象多个步骤在 BuildChangePlan 中去重只计一次。
	b1 := fw.CloneRule(rDel)
	b2 := fw.CloneRule(rDel)
	delPlan := fw.BuildChangePlan(context.Background(), fw.Request{
		Kind: fw.Delete, PolicyVersion: app.fw.policy.Version, TagVersion: app.fw.tags.Version,
		Steps: []fw.Step{
			{ID: "dup-1", Kind: fw.Delete, Before: &b1},
			{ID: "dup-2", Kind: fw.Delete, Before: &b2},
		},
	}, app.fw.policy, app.fw.tags, nil, nil, map[string]string{}, false, "dedupseed")
	if len(delPlan.Items) != 1 || delPlan.DeleteCount != 1 {
		t.Fatalf("同一原生对象重复删除步骤未去重: items=%d deleteCount=%d", len(delPlan.Items), delPlan.DeleteCount)
	}

	// 批量删除预览：默认取消/未确认零写入，Esc 取消后规则仍在原值。
	db := fw.CloneRule(rDel)
	sessDel := qaViewOfflinePreviewSession(t, app, fw.Request{
		Title: "批量删除（1 项）", Kind: fw.Delete,
		Steps: []fw.Step{{ID: rDel.ID.Name, Kind: fw.Delete, Before: &db}},
	})
	tt.Frame()
	if sessDel.confirmLabel() != "确认删除" || sessDel.plan.DeleteCount != 1 {
		t.Fatalf("删除预览标签或计数异常: %q %d", sessDel.confirmLabel(), sessDel.plan.DeleteCount)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !sessDel.closed || sessDel.running || sessDel.done || app.fw.writing {
		t.Fatalf("Esc 取消删除预览后发生执行")
	}
	foundDel := false
	for _, r := range app.fw.policy.Rules {
		if r.Key() == rDel.Key() {
			foundDel = true
		}
	}
	if !foundDel || !func() bool {
		for _, rr := range app.fw.policy.Rules {
			if reflect.DeepEqual(rr, rDel) {
				return true
			}
		}
		return false
	}() {
		t.Fatalf("取消删除预览后原规则被移除")
	}
}

func qaViewAC24(t *testing.T) {
	app := qaViewNewApp(t)
	// 混合状态：域开(可写)、专用关(可写)、公用开(受管不可写)。
	profs := []fw.Profile{
		{Name: fw.Domain, Enabled: true, DefaultInbound: fw.Block, DefaultOutbound: fw.Allow, MergeLocal: true, Writable: true, Interfaces: []string{qaViewNIC3}, Source: "本地持久策略"},
		{Name: fw.Private, Enabled: false, DefaultInbound: fw.Block, DefaultOutbound: fw.Allow, MergeLocal: true, Active: true, Writable: true, Interfaces: []string{qaViewNIC1}, Source: "本地持久策略"},
		{Name: fw.Public, Enabled: true, DefaultInbound: fw.Allow, DefaultOutbound: fw.Allow, MergeLocal: false, Writable: false, ReadOnlyReason: "组策略统一管理，禁止本地更改", Interfaces: []string{qaViewNIC2}, Source: "GPO:企业边界策略"},
	}
	app.fw.policy.Profiles = profs
	origProfiles, err := fw.Clone(profs)
	if err != nil {
		t.Fatal(err)
	}
	backupProfiles, err := fw.Clone(profs)
	if err != nil {
		t.Fatal(err)
	}

	// 盾牌汇总四态判定。
	if got := app.fwShield(); got != "部分开启" {
		t.Fatalf("混合状态盾牌 = %q, 期望 部分开启", got)
	}
	app.fw.policy.Profiles[0].Enabled = false
	if got := app.fwShield(); got != "部分开启" { // 域关、专用关、公用开 -> 部分开启
		t.Fatalf("两关一开应部分开启, 实际 %q", got)
	}
	app.fw.policy.Profiles[2].Enabled = false
	if got := app.fwShield(); got != "防护已关闭" {
		t.Fatalf("全关应防护已关闭, 实际 %q", got)
	}
	app.fw.policy.Profiles, _ = fw.Clone(backupProfiles)
	app.fw.policyErr = "读取受限"
	if got := app.fwShield(); got != "状态不完整" {
		t.Fatalf("读取失败应状态不完整, 实际 %q", got)
	}
	app.fw.policyErr = ""

	tt := ui.NewTester(app.MainView, 1280, 960)
	// 点击顶部盾牌（标签为「部分开启」）打开配置文件详情。
	if err := tt.Click("部分开启"); err != nil {
		t.Fatalf("点击盾牌: %v", err)
	}
	tt.Frame()
	st := app.fw.rules.profiles
	if st == nil || len(st.items) != 3 || app.fwTop() == nil {
		t.Fatalf("点击盾牌未打开配置文件编辑状态")
	}
	if !tt.HasText("盾牌汇总：部分开启") || !tt.HasText("只读，编辑受限") || !tt.HasText("GPO:企业边界策略") {
		t.Fatalf("详情未展示混合状态、受管限制或管理来源: %v", tt.Texts())
	}
	for _, adName := range []string{"有线-办公", "以太网-来宾", "Wi-Fi"} {
		if !tt.HasText(adName) {
			t.Fatalf("详情未展示配置文件关联网卡 %s", adName)
		}
	}

	// 混合状态下未选择时全部保持各自原值，不形成统一步骤。
	if len(st.buildSteps()) != 0 || st.items[1].target().Enabled != false || st.items[2].target().DefaultInbound != fw.Allow {
		t.Fatalf("混合状态进入详情时未保留各自原值")
	}

	// 修改一个可写配置文件（专用）的默认入站动作为允许 -> 仅该项产生步骤且属高风险。
	wPriv := st.items[1]
	wPriv.inboundSel = "允许"
	tt.Frame()
	steps := st.buildSteps()
	if len(steps) != 1 || steps[0].ProfileBefore.Name != fw.Private || steps[0].ProfileAfter.DefaultInbound != fw.Allow {
		t.Fatalf("单项默认动作修改步骤不正确: %+v", steps)
	}
	if steps[0].ProfileAfter.Enabled != false || steps[0].ProfileAfter.DefaultOutbound != wPriv.orig.DefaultOutbound {
		t.Fatalf("未选字段被顺带改动: %+v", steps[0].ProfileAfter)
	}
	if wPubT := st.items[2].target(); wPubT.DefaultInbound != fw.Allow || wPubT.Enabled != true || st.items[2].changed() {
		t.Fatalf("受管配置文件目标值被改变")
	}
	if !st.hasHighRisk(steps) || !tt.HasText("确认高风险影响") || !app.fwTop().Dirty() {
		t.Fatalf("默认入站改允许未识别为高风险并给出单独确认入口")
	}

	// 纯内存 BuildChangePlan 核对未选/受管项不进入配置步骤（不调会触发 ListListeners 的 submitPreview）。
	plan := fw.BuildChangePlan(context.Background(), fw.Request{
		Kind: fw.Settings, Steps: steps, PolicyVersion: st.policyVer, TagVersion: st.tagVer,
	}, app.fw.policy, app.fw.tags, nil, nil, map[string]string{}, false, "ac24seed")
	for _, pIt := range plan.Items {
		if pIt.Key == "P:public" {
			t.Fatalf("受管 Public 配置文件进入了计划: %+v", pIt)
		}
	}

	// 点击高风险单独确认 -> 风险弹窗列出风险与受影响网卡 -> Esc 取消不提交。
	closeBtn := bounds(t, tt, "关闭")
	tt.Scroll(closeBtn.X+closeBtn.W, closeBtn.Y-200, 0, 1800)
	tt.Frame()
	if err := tt.Click("确认高风险影响"); err != nil {
		t.Fatalf("点击高风险确认入口: %v", err)
	}
	tt.Frame()
	if app.fwTop() == nil || app.fwTop().Title != "确认高风险影响" {
		t.Fatalf("未打开独立高风险确认弹窗: %+v", app.fwTop())
	}
	if !tt.HasText("默认入站：阻止 → 允许") || !tt.HasText("可能受影响网卡") || !tt.HasText("以太网-来宾") || !tt.HasText("远程管理连接可能中断") {
		t.Fatalf("高风险确认缺少风险或受影响网卡说明: %v", tt.Texts())
	}
	if tt.HasText(qaViewNIC1) {
		t.Fatal("未展开前显示了完整网卡标识")
	}
	if err := tt.Click("查看网卡标识"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(qaViewNIC1) {
		t.Fatal("展开后未显示受影响网卡标识")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if app.fwTop() == nil || !strings.Contains(app.fwTop().Title, "防护状态与配置文件") {
		t.Fatalf("取消高风险确认后未返回配置文件详情")
	}

	// 预览「全部关闭」总防护：只作用于可写项；取消后原值完全不变。
	tt.Scroll(closeBtn.X+closeBtn.W, closeBtn.Y-200, 0, -2500) // 滚回顶部找统一开关
	tt.Frame()
	if err := tt.Click("全部关闭"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if st.items[0].enabledSel != "关闭防护" || st.items[1].enabledSel != "关闭防护" {
		t.Fatalf("全部关闭未选择可写配置文件")
	}
	if st.items[2].enabledSel != "保持原值" {
		t.Fatalf("全部关闭误选了受管配置文件: %q", st.items[2].enabledSel)
	}
	tt.Scroll(closeBtn.X+closeBtn.W, closeBtn.Y-200, 0, 1800)
	tt.Frame()
	if err := tt.Click("确认高风险影响"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.fwTop() == nil || !tt.HasText("防火墙规则筛选失效") {
		t.Fatalf("关闭总防护未弹出单独高风险确认或风险说明: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape) // 关闭高风险确认
	tt.Frame()
	tt.Key(0, ui.KeyEscape) // 已有未提交选择，须先确认放弃。
	tt.Frame()
	if app.fwTop() == nil || app.fwTop().Title != "放弃未保存的更改" {
		t.Fatal("未提交的防护选择被直接丢弃")
	}
	if err := tt.Click("继续编辑"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.fw.rules.profiles != st || st.items[0].enabledSel != "关闭防护" || wPriv.inboundSel != "允许" {
		t.Fatal("继续编辑没有保留原防护设置草稿")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if err := tt.Click("放弃更改"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.fwTop() != nil || app.fw.rules.profiles != nil {
		t.Fatalf("取消后弹窗或配置文件草稿状态未清理: top=%v", app.fwTop())
	}
	after, _ := fw.Clone(app.fw.policy.Profiles)
	if !reflect.DeepEqual(after, origProfiles) {
		t.Fatalf("取消配置文件修改后原策略配置文件值发生变化:\nafter=%+v\nwant=%+v", after, origProfiles)
	}
	if app.fw.writing || app.fw.change.active != nil {
		t.Fatalf("取消后存在写入或活动变更会话")
	}
}
