//go:build windows

package ui

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

func TestFWAcceptHistoryEvidenceBranches(t *testing.T) {
	a := qaHistoryUIApp(t.TempDir(), qaHistoryUIPolicy("ev"), fw.TagIndex{})
	d := &fwEvidenceDraft{
		scopeID: "udp:3009", sourceKindLabel: "外部客户端", sourceAddr: "192.0.2.9",
		targetAddr: "192.168.2.1", protocol: fw.UDP, portText: "3009", methodLabel: "新连接",
		atText: "2026-12-20 13:10:11", outcomeLabel: "超时",
		listening: "已监听", networkPath: "客户端有路由", appResponse: "客户端超时", blockEvents: "未检查",
	}
	rec, err := d.recordFromForm(a)
	if err != nil || rec.Reason != "访问失败，原因未知" || rec.AppResponse != d.appResponse {
		t.Fatalf("超时记录没有保留实际检查依据：%+v %v", rec, err)
	}
	d.outcomeLabel = "成功"
	for _, missing := range []string{"", "   ", "未知", "未验证"} {
		d.successResponse = missing
		if _, err := d.recordFromForm(a); err == nil {
			t.Fatalf("缺少真实成功依据仍可写入：%q", missing)
		}
	}
	d.successResponse = "服务端返回状态 204"
	rec, err = d.recordFromForm(a)
	if err != nil || rec.AppResponse != d.successResponse || rec.Listening != "" || rec.BlockEvents != "" || rec.NetworkPath != "" {
		t.Fatalf("成功回执混入失败依据：%+v %v", rec, err)
	}
	d.outcomeLabel = "未验证"
	rec, err = d.recordFromForm(a)
	if err != nil || rec.Outcome != fw.HistoryAccessOutcomeUnverified || rec.AppResponse != "" || rec.Listening != "" || rec.BlockEvents != "" || rec.NetworkPath != "" {
		t.Fatalf("未验证记录带有隐藏的成功或失败信息：%+v %v", rec, err)
	}
	if d.appResponse != "客户端超时" || d.successResponse != "服务端返回状态 204" {
		t.Fatal("切换结果时覆盖了草稿")
	}
	d.dialog = &fwDialog{}
	d.tab = fwEvidenceNew
	d.dialog.scroll.Y = 62
	d.switchPage(fwEvidenceList)
	d.switchPage(fwEvidenceNew)
	if d.dialog.scroll.Y != 62 || d.sourceAddr != "192.0.2.9" {
		t.Fatal("切换记录和新增页丢失草稿或滚动位置")
	}
	d.afterSave()
	if d.dirty() || d.outcomeLabel != "未验证" || d.successResponse != "" || d.appResponse != "" || d.tab != fwEvidenceList {
		t.Fatal("保存后错误复用了上次实测结果")
	}
}

func TestFWAcceptHistoryRestoreOnlyTags(t *testing.T) {
	current := qaHistoryUIRule("item", "inst", "待还原", fw.OriginThirdPart, "PersistentStore", true)
	extra := qaHistoryUIRule("extra", "extra-inst", "备份后新增", fw.OriginThirdPart, "PersistentStore", true)
	p := qaHistoryUIPolicy("policy", current, extra)
	saved := current
	saved.LocalPort = "9090"
	tags := fw.TagIndex{Version: "tags", ByInstance: map[string][]fw.Tag{}}
	key := "extra:" + extra.Key()
	d := &fwHistPlanDraft{
		snap: fw.Snapshot{Kind: fw.Manual, Device: p.Device, ID: "manual-1", Rules: []fw.Rule{saved}, Complete: true,
			Tags: fw.TagIndex{ByInstance: map[string][]fw.Tag{current.Key(): fw.HistoryCommonTags()[:1]}}},
		mode: fw.Restore, selected: map[string]bool{key: true}, confirmed: map[string]bool{key: true}, onlyTags: true,
	}
	d.compute(p, tags)
	req, err := d.plan.Request()
	if err != nil || len(req.Steps) != 1 || req.Steps[0].Kind != fw.Labels || !req.Steps[0].ChangeTags {
		t.Fatalf("仅标签模式不应提交系统字段或删除步骤：%+v %v", req, err)
	}
	d.onlyTags = false
	d.compute(p, tags)
	req, err = d.plan.Request()
	if err != nil || len(req.Steps) != 2 || req.Steps[1].Kind != fw.Delete || req.Steps[0].After.LocalPort != "9090" {
		t.Fatalf("切回完整模式后原选择未保留：%+v %v", req, err)
	}
	d.conflicts = map[string]string{"item|LocalPort": fw.HistoryChoiceApplyTarget}
	p.Version = "updated"
	d.compute(p, tags)
	if !d.selected[key] || d.confirmed[key] || len(d.conflicts) != 0 || !d.reviewChanges {
		t.Fatal("读取新策略后应保留勾选、清除旧删除和覆盖确认")
	}
	if _, err = d.plan.Request(); err == nil {
		t.Fatal("未逐项确认的删除不应进入预览")
	}
}

func TestFWAcceptHistoryLayouts(t *testing.T) {
	for _, size := range [][2]int{{680, 540}, {1020, 620}, {1560, 900}} {
		w, h := size[0], size[1]
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			a := polishFixture(t, fwHistory)
			r := a.fw.policy.Rules[0]
			a.fw.policy.Rules = []fw.Rule{r}
			next := r
			next.LocalPort = "4780"
			s := fw.Snapshot{
				ID: "history-only-identifier", Device: a.fw.policy.Device, Name: strings.Repeat("同名备份", 7), Kind: fw.Change, At: a.fw.policy.At,
				Rules: []fw.Rule{r}, Complete: true, Finished: true, Status: "处理成功",
				Steps:   []fw.Step{{ID: "step-test", Kind: fw.Edit, Before: &r, After: &next}},
				Results: []fw.Result{{StepID: "step-test", Written: true, Verified: true, Status: fw.ChangeVerifOK}},
			}
			a.fw.history.items[0] = s
			a.fw.history.items[1].Name = s.Name
			a.fw.history.items[1].At = s.At
			a.fw.history.items[1].ID = "manual-backup-12345"
			tt := ui.NewTester(a.MainView, w, h)
			frame := func(label string) {
				t.Helper()
				tt.Frame()
				captureFWDialog(t, tt, fmt.Sprintf("history-%s-%d", label, w))
			}
			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
			}
			actions := func(labels ...string) {
				t.Helper()
				var last ui.Rect
				for i, label := range labels {
					r := bounds(t, tt, label)
					// 外框使用按钮自己的辅助标签定位，标题文字独立核对。
					if _, title, labelled := strings.Cut(label, "："); labelled {
						if qaViewCountText(tt.Texts(), title) == 0 || r.W < float32(len([]rune(title)))*bodySize+16 {
							t.Fatalf("操作文字缺失或空间不足：%s %+v", title, r)
						}
					}
					if r.W <= 0 || r.Y < 0 || r.X < last.X+last.W || r.X+r.W > float32(w)-8 || r.Y+r.H > float32(h) {
						t.Fatalf("%s 操作不可见或重叠：%v", label, r)
					}
					if i > 0 && (math.Abs(float64(last.Y-r.Y)) > 1 || math.Abs(float64(last.W-r.W)) > 1) {
						t.Fatalf("%s 操作不等宽或未对齐：%v，前项 %v", label, r, last)
					}
					tt.Move(r.X+r.W/2, r.Y+r.H/2)
					tt.Frame()
					if moved := bounds(t, tt, label); moved != r {
						t.Fatalf("%s 悬停后移动：%v -> %v", label, r, moved)
					}
					last = r
				}
			}
			frame("list")
			actions("恢复", "撤销", "详情", "展开", "访问记录")
			if !tt.HasText("#ifier") || !tt.HasText("#12345") {
				t.Fatal("同名同秒备份缺少独立短编号")
			}
			if !tt.HasText("按时间排序") || !tt.HasText(s.At.Local().Format("15:04:05")) || !tt.HasText("按状态排序") {
				t.Fatal("窄窗丢失时间或状态列")
			}
			if w >= 1020 && (!tt.HasText("按类型排序") || !tt.HasText("按规则数排序")) {
				t.Fatal("常规窗口丢失类型或规则数列")
			}
			click("展开")
			if !a.fwView().Expanded[s.ID] || !tt.HasText(s.ID) {
				t.Fatal("展开没有标明对应备份编号")
			}
			click("收起")
			a.fwOpenManualBackup()
			frame("manual")
			actions("保存备份")
			if a.fwTop().Title != "备份当前规则" || !tt.HasText("默认入站阻止") || tt.HasText("Complete=") {
				t.Fatal("手动备份范围或网络动作展示错误")
			}
			a.fwPop()
			a.fwHistShowDetails(s)
			frame("details")
			for _, label := range []string{"基本信息", "规则变更", "防护设置变更", "标签变更", "执行结果"} {
				if !tt.HasText(label) {
					t.Fatalf("备份详情缺少%s", label)
				}
			}
			if tt.HasText(s.ID) || tt.HasText("Before：") || tt.HasText("Complete=") {
				t.Fatal("默认显示了原始编号或序列化数据")
			}
			a.fwPop()
			manual := s
			manual.Kind, manual.Rules, manual.Steps, manual.Results = fw.Manual, []fw.Rule{next}, nil, nil
			manual.ID = "manual-backup-12345"
			a.fw.history.items[1] = manual
			a.fwHistOpenPlan(manual, fw.Restore)
			frame("restore")
			actions("计划操作：查看变更摘要", "计划操作：预览变更")
			plan := a.fwTop()
			if plan.Title != "恢复规则" || plan.Error != "" || !tt.HasText("当前值") || !tt.HasText("备份值") {
				t.Fatalf("恢复前后值错误：%s %s", plan.Title, plan.Error)
			}
			click("查看变更摘要")
			frame("summary")
			if !tt.HasText("4780") || !tt.HasText(r.LocalPort) || a.fw.writing {
				t.Fatal("变更摘要缺失真实前后值或触发了写入")
			}
			a.fwPop()
			if a.fwTop() != plan {
				t.Fatal("查看摘要后丢失恢复草稿")
			}
			a.fwPop()
			a.fw.policy.Rules[0] = next
			a.fwHistOpenPlan(s, fw.Undo)
			frame("undo")
			actions("计划操作：查看变更摘要", "计划操作：预览变更")
			if a.fwTop().Title != "撤销变更" || !tt.HasText("操作前") || !tt.HasText("操作后") || !tt.HasText("当前值") {
				t.Fatal("撤销缺少三方对照")
			}
			a.fwPop()
			a.fwHistOpenEvidencePrompt()
			tt.Frame()
			click("打开记录")
			if a.fwTop().Error != "请填写关联编号" || a.fwView().Notice != "" {
				t.Fatal("空编号错误未在弹窗原位展示")
			}
			a.fwPop()
			a.fwOpenEvidence("tcp:4780")
			frame("records")
			if tt.HasText("测试时间") || !tt.HasText("新增记录") {
				t.Fatal("记录页混入新增表单")
			}
			click("新增记录")
			frame("new")
			if !tt.HasText("未验证") || !tt.HasText("保存记录") || tt.HasText("监听检查") || tt.HasText("应用响应") {
				t.Fatal("新增页默认结果或归因区域错误")
			}
			click("返回记录")
			if !tt.HasText("新增记录") {
				t.Fatal("新增页未返回记录列表")
			}
			a.fwPop()
			long := strings.Repeat("长", 14)
			a.fw.tags.Tags = []fw.Tag{{Name: long, Color: "#2563EB"}}
			a.fwOpenTags([]fw.Rule{next})
			frame("tags")
			actions("标签操作：标签关联状态", "标签操作：重新读取", "标签操作：保存标签")
			if a.fwTop().Title != "编辑标签" || !tt.HasText(long) || tt.HasText("改色将同步") {
				t.Fatal("标签名丢失或提前显示颜色影响范围")
			}
			click("标签颜色 " + long)
			if !tt.HasText("自选颜色") {
				t.Fatal("色块没有打开调色板")
			}
			click("选择颜色 #7C3AED")
			frame("tag-color")
			if !tt.HasText("改色将同步") || !a.fwTop().Dirty() {
				t.Fatal("标签改色后没有显示影响范围或保留草稿")
			}
			click("还原")
			if tt.HasText("改色将同步") || a.fwTop().Dirty() {
				t.Fatal("还原标签颜色后仍保留错误提示或待提交的更改")
			}
			if a.fw.writing {
				t.Fatal("浏览历史弹窗触发写入")
			}
		})
	}
}

func TestFWAcceptHistoryEvidenceDeleteTarget(t *testing.T) {
	a := polishFixture(t, fwHistory)
	r := fw.HistoryAccessRecord{ID: "new", ScopeID: "tcp:8080", SourceKind: fw.HistoryAccessSourceExternal, SourceAddr: "192.0.2.78", TargetAddr: "192.168.2.10", Protocol: fw.TCP, Port: 8080, Method: fw.HistoryAccessMethodNew, Outcome: fw.HistoryAccessOutcomeTimeout, At: time.Date(2026, 12, 20, 12, 30, 45, 0, time.Local)}
	other := r
	other.ID, other.SourceAddr = "old", "192.0.2.11"
	d := &fwEvidenceDraft{dir: a.store.Dir, scopeID: r.ScopeID, index: fw.HistoryAccessIndex{Records: []fw.HistoryAccessRecord{other, r}}}
	a.fwHistConfirmDeleteEvidence(d, r.ID)
	tt := ui.NewTester(a.MainView, 680, 540)
	tt.Frame()
	for _, s := range []string{r.SourceAddr, r.TargetAddr, "TCP 8080", "12:30:45", "超时", "确认删除"} {
		if !tt.HasText(s) {
			t.Fatalf("删除确认没有指明目标：%s", s)
		}
	}
	if tt.HasText(other.SourceAddr) || a.fw.writing {
		t.Fatal("删除目标混淆或未确认即写入")
	}
}
