//go:build windows

package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

func renameFixture(a *App) fw.Rule {
	id := "abcdefab-1111-2222-3333-444444444444"
	p := qaTrafficBasePolicy()
	p.Adapters[1].GUID = "{" + strings.ToUpper(id) + "}"
	p.Adapters[1].Name = "VMware Network Adapter VMnet8"
	p.Profiles[0].Interfaces = []string{p.Adapters[1].GUID}
	p.Adapters[1].Profiles = nil
	a.fw.policy = p
	r := qaTrafficRule("NetShift-rename", "NetShift    Node.js JavaScript Runtime TCP 20128    VMware Network Adapter VMnet8 IPv4", fw.TCP, "20128", "192.168.2.196", fw.Allow, true)
	r.ID.Source, r.Origin = fw.OriginNetShift, fw.OriginNetShift
	r.Interfaces = []string{p.Adapters[1].GUID}
	r.Program, r.LocalAddr = qaTrafficProgPath, "192.168.2.1"
	rules := []fw.Rule{r}
	for i := range 42 {
		other := qaTrafficRule(fmt.Sprintf("pkg-%d", i), "@{Microsoft.Todos?ms-resource://Resources/app_name}", fw.TCP, fw.Any, fw.Any, fw.Allow, true)
		other.Writable = false
		other.Extra["Package"] = "S-1-15-2-12345"
		other.Extra["UnsupportedConditions"] = "Package"
		rules = append(rules, other)
	}
	qaViewSetRules(a, rules)
	return r
}

func TestFWAcceptRenameOnly(t *testing.T) {
	forEachPortReviewSize(t, func(t *testing.T, a *App, w, h int) {
		a.fw.tab = fwRules
		r := renameFixture(a)
		a.fwOpenEditorForRule(r)
		ed := a.fw.rules.editor
		if ed == nil {
			t.Fatal("没有打开规则")
		}
		ed.primary().Name = "VM-ubuntu 访问 9router"
		a.fwEditorComputeValidation(ed)
		if ed.riskScope != "" || ed.previewDisabled() || len(ed.previewWarns) != 0 {
			t.Errorf("改名误报范围变化：%s", ed.previewProblem())
		}
		s := qaViewOfflinePreviewSession(t, a, ed.buildQuickReturnRequest())
		if len(s.plan.Steps) != 1 || !fw.ChangeSameConditions(r, *s.plan.Steps[0].After) || s.plan.EditCount != 1 || s.plan.DisableCount != 0 ||
			len(s.plan.Warnings)+len(s.plan.Conflicts)+len(s.plan.Blockers) != 0 || s.confirmDisabledReason() != "" {
			t.Fatalf("仅改名时冲突=%d 提示=%d 阻断=%d", len(s.plan.Conflicts), len(s.plan.Warnings), len(s.plan.Blockers))
		}
		tt := ui.NewTester(a.MainView, w, h)
		tt.Frame()
		previewText := func() string {
			_, text, found := strings.Cut(strings.Join(tt.Texts(), "\n"), s.dlg.Title+"\n")
			if !found {
				t.Fatal("没有找到变更预览窗口")
			}
			return text
		}
		text := previewText()
		if !strings.Contains(text, "只修改规则名称，访问权限不变") || !strings.Contains(text, r.Name) || !strings.Contains(text, ed.primary().Name) || strings.Contains(text, "风险提示") || strings.Contains(text, "ms-resource") {
			t.Fatalf("改名预览异常：%s", text)
		}
		captureFWDialog(t, tt, fmt.Sprintf("rule-rename-%d", w))
		s.execSteps = s.plan.Steps
		s.running, s.progressTotal, s.progressLabel = true, 1, "正在检查规则"
		s.syncStage()
		tt.Frame()
		if !tt.HasText("正在检查规则") || tt.HasText("0 / 1") || tt.HasText("停止后续步骤") || tt.HasText("恢复快照") {
			t.Fatal("单项检查混入批量操作提示")
		}
		captureFWDialog(t, tt, fmt.Sprintf("rule-one-%d", w))
		s.running = false
		s.syncStage()
		tt.Frame()
		if err := tt.Click("返回修改"); err != nil {
			t.Fatal(err)
		}
		ed.remoteAddrText = "192.168.2.0/24"
		a.fwEditorComputeValidation(ed)
		if ed.riskScope == "" || !ed.previewDisabled() {
			t.Fatal("实际扩大来源范围应保留确认")
		}
		ed.riskAck = true
		a.fwEditorComputeValidation(ed)
		if len(ed.previewWarns) != 1 || !strings.Contains(ed.previewWarns[0], "允许的来源将从 192.168.2.196 改为 192.168.2.0/24") {
			t.Fatalf("未说明来源的实际变化：%v", ed.previewWarns)
		}
		s = qaViewOfflinePreviewSession(t, a, ed.buildQuickReturnRequest())
		if len(s.plan.Conflicts) != 1 || s.plan.Conflicts[0].Kind != "wide_allow" || len(s.plan.Conflicts[0].Rules) != 42 {
			t.Fatal("实际改权限应保留待核对的规则")
		}
		c := s.plan.Conflicts[0]
		found := false
		for _, opt := range c.Options {
			if opt.ID == "disable" {
				found = opt.Disabled && opt.Reason != ""
			}
		}
		if !found {
			t.Fatal("没有可修改的规则却可选择停用")
		}
		s.choices[c.ID] = "disable"
		s.rebuild()
		if s.confirmDisabledReason() == "" || s.plan.DisableCount != 0 || len(s.plan.Warnings) > 1 {
			t.Fatal("过期停用选择不应生效或产生逐条提示")
		}
		s.choices[c.ID] = "keep"
		s.rebuild()
		tt.Frame()
		text = previewText()
		if s.confirmDisabledReason() != "" || strings.Contains(text, "ms-resource") || strings.Contains(text, "宽允许") || strings.Contains(text, "补集") || strings.Contains(text, "风险提示（44）") {
			t.Fatalf("权限预览异常：%s", text)
		}
		captureFWDialog(t, tt, fmt.Sprintf("rule-permissions-%d", w))
	})
}
