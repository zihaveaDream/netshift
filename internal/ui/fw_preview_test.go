//go:build windows

package ui

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

// 使用内存网卡和规则生成真实变更计划。预览阶段不做系统写入。
func TestFWAcceptQuickPreviewLayout(t *testing.T) {
	for _, size := range [][2]int{{680, 540}, {1020, 620}, {1560, 900}} {
		w, h := size[0], size[1]
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			a := polishFixture(t, fwPorts)
			a.fw.policy = qaTrafficBasePolicy()
			a.fw.policy.Profiles[0].Interfaces = []string{qaTrafficWifiGUID, qaTrafficVMGUID}
			_, flows := qaViewPortGroup(qaTrafficProgPath, "node.exe", 2052, "0.0.0.0", 20128, fw.TCP)
			v6 := flows[0]
			v6.LocalAddr, v6.Family = "::", fw.IPv6
			flows = append(flows, v6)
			a.fw.traffic.ports = buildTrafficPortGroups(flows)
			tt := ui.NewTester(a.MainView, w, h)
			capture := func(label string) {
				t.Helper()
				tt.Frame()
				captureFWDialog(t, tt, fmt.Sprintf("%s-%d", label, w))
			}
			a.fwOpenQuick(fw.Request{Kind: fw.Change, Origin: flows})
			tt.Frame()
			if err := tt.Click("全部设为仅本机"); err != nil {
				t.Fatal(err)
			}
			capture("configured")
			a.fwCloseAll()
			d := qaTrafficOnlyLocalDraft(a, flows, 20128)
			steps, warnings := a.buildQuickSteps(d, true)
			sess := qaViewOfflinePreviewSession(t, a, fw.Request{Title: "node.exe / TCP 20128", Kind: fw.Change, Origin: flows, Steps: steps, Warnings: warnings})
			capture("preview")
			if sess.plan.AddCount != 4 || sess.confirmDisabledReason() != "" {
				t.Fatalf("两张网卡的双栈计划不完整：%d, %s", sess.plan.AddCount, sess.confirmDisabledReason())
			}
			if tt.HasText("冻结策略版本") || tt.HasText("设备标识") || tt.HasText("Step.Group") || tt.HasText("原生步骤") {
				t.Fatal("预览首页混入技术信息")
			}
			if !tt.HasText("变更前") || !tt.HasText("变更后") || !tt.HasText("新增 4") || !tt.HasText("拦截入站") {
				t.Fatal("变更清单缺少数量或前后对照")
			}
			confirm := bounds(t, tt, "确认应用")
			bottom := bounds(t, tt, "变更清单").Y
			for _, st := range sess.plan.Steps {
				row := bounds(t, tt, "查看变更 "+st.ID)
				if row.Y < bottom || row.Y+row.H >= confirm.Y || row.X+row.W > float32(w)-32 {
					t.Fatalf("步骤按钮重叠或未在首屏完整显示：%v，确认按钮：%v", row, confirm)
				}
				bottom = row.Y + row.H
			}
			if err := tt.Click("查看变更 " + sess.plan.Steps[0].ID); err != nil {
				t.Fatal(err)
			}
			capture("preview-detail")
			if !tt.HasText("变更详情") || !tt.HasText(qaTrafficProgPath) || !tt.HasText("适用网卡") {
				t.Fatal("步骤详情缺少程序或网卡范围")
			}
			if err := tt.Click("查看执行依据与原始条件"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !tt.HasText(sess.plan.Steps[0].ID) || !tt.HasText("影响与预期") {
				t.Fatal("原始步骤不可查看")
			}
			a.fwPop()
			tt.Frame()
			if err := tt.Click("操作说明"); err != nil {
				t.Fatal(err)
			}
			capture("preview-info")
			if !tt.HasText(sess.req.PolicyVersion) || !tt.HasText("备份与恢复") {
				t.Fatal("操作说明缺少快照或版本依据")
			}
			a.fwCloseAll()
			r := qaViewRule("blocked", fw.OriginNetShift, "PersistentStore", "拦截开发服务", "20128", true)
			r.Program, r.Action, r.ID.Device = qaTrafficProgPath, fw.Block, a.fw.policy.Device
			qaViewSetRules(a, []fw.Rule{r})
			d.ensureQuickRow(d.adapters[0]).mode = "允许"
			d.ensureQuickRow(d.adapters[1]).mode = "保持原值"
			d.fams = []string{fw.IPv4}
			steps, warnings = a.buildQuickSteps(d, true)
			sess = qaViewOfflinePreviewSession(t, a, fw.Request{Title: "node.exe / TCP 20128", Kind: fw.Change, Origin: flows, Steps: steps, Warnings: warnings})
			capture("conflict")
			if len(sess.plan.Blockers) == 0 || sess.confirmDisabledReason() == "" {
				t.Fatal("冲突未解决前不应允许执行")
			}
			if err := tt.Click("查看原因"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !tt.HasText(sess.plan.Blockers[0]) {
				t.Fatal("缺少完整的阻断原因")
			}
			a.fwPop()
			tt.Frame()
			if err := tt.Click("保留原规则，继续拦截"); err != nil {
				t.Fatal(err)
			}
			capture("conflict-choice")
			if len(sess.plan.Warnings) == 0 || sess.confirmDisabledReason() != "" || !tt.HasText("风险提示") || a.fw.writing {
				t.Fatal("选择处理方式后应更新风险和确认状态，并保持未执行")
			}
			if err := tt.Click(fmt.Sprintf("风险提示（%d）", len(sess.plan.Warnings))); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !tt.HasText(sess.plan.Warnings[0]) {
				t.Fatal("完整的风险提示不可达")
			}
			a.fwPop()
			tt.Frame()
			if err := tt.Click("停用冲突的可编辑规则，其他端口也可能受影响"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if len(sess.plan.Steps) != 2 || sess.plan.DisableCount != 1 || sess.plan.AddCount != 1 || a.fw.writing {
				t.Fatal("冲突处理生成的停用步骤与新增步骤应一起显示，预览期间保持零写入")
			}
			first := bounds(t, tt, "查看变更 "+sess.plan.Steps[0].ID)
			second := bounds(t, tt, "查看变更 "+sess.plan.Steps[1].ID)
			if first.Y+first.H >= second.Y {
				t.Fatal("冲突伴随步骤与执行顺序不一致")
			}
		})
	}
}

func TestFWAcceptPreviewChangedFields(t *testing.T) {
	r := qaTrafficRule("service", "服务", fw.TCP, "80", fw.Any, fw.Allow, true)
	after := fw.CloneRule(r)
	after.LocalPort, after.RemoteAddr = "443", "192.0.2.0/24"
	fields := fwPreviewFields(fw.Step{Kind: fw.Edit, Before: &r, After: &after}, nil)
	if len(fields) != 2 || fields[0] != (fwPreviewField{"本地端口", "80", "443"}) || fields[1] != (fwPreviewField{"远端地址", "全部地址", "192.0.2.0/24"}) {
		t.Fatalf("应仅对比改动的条件：%v", fields)
	}
	p := qaTrafficBasePolicy().Profiles[0]
	next := p
	next.Enabled = false
	fields = fwPreviewFields(fw.Step{Kind: fw.Settings, ProfileBefore: &p, ProfileAfter: &next}, nil)
	if len(fields) != 1 || fields[0] != (fwPreviewField{"防火墙", "开启", "关闭"}) {
		t.Fatalf("网络设置差异错误：%v", fields)
	}
	fields = fwPreviewFields(fw.Step{Kind: fw.Labels, Before: &r, TagsAfter: []fw.Tag{{Name: "办公"}}}, nil)
	if len(fields) != 1 || fields[0] != (fwPreviewField{"标签", "未标记", "办公"}) {
		t.Fatalf("标签操作不应显示为删除规则：%v", fields)
	}
}
