//go:build windows

package ui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

// 复用离线窗口，构造与原生读取器同形的附加字段和带花括号的历史关联。
func qaHistoryWindow(t *testing.T) (*App, fw.Snapshot) {
	t.Helper()
	a := polishFixture(t, fwHistory)
	for i := range a.fw.policy.Adapters {
		a.fw.policy.Adapters[i].Name = "办公网络"
	}
	cur := qaViewRule("review-nic", fw.OriginNetShift, "PersistentStore", "研发文件服务", "4780", true)
	cur.Interfaces = []string{qaViewNIC1}
	extra := func(alias string) map[string]string {
		raw, err := json.Marshal([]string{alias})
		if err != nil {
			t.Fatal(err)
		}
		return map[string]string{"InterfaceAliasesRaw": string(raw), "PolicyStoreSourceType": "1", "PrimaryStatus": "1", "ProfilesRaw": "2"}
	}
	cur.Extra = extra("VMnet8")
	saved := fw.CloneRule(cur)
	saved.Interfaces = []string{"{" + qaViewNIC2 + "}"}
	saved.Extra = extra("Wi-Fi")
	qaViewSetRules(a, []fw.Rule{cur})
	a.fw.tags.ByInstance = map[string][]fw.Tag{}
	snap := fw.Snapshot{
		ID: "same-id", Device: a.fw.policy.Device, Name: "研发环境备份", Kind: fw.Manual, At: a.fw.policy.At,
		Rules: []fw.Rule{saved}, Complete: true, Finished: true,
		InterfaceNames: map[string]string{"{" + qaViewNIC1 + "}": "办公网络", qaViewNIC2: "办公网络"},
	}
	a.fw.history.items = []fw.Snapshot{snap}
	return a, snap
}

func TestFWAcceptHistoryPrivateConditions(t *testing.T) {
	for _, size := range [][2]int{{680, 540}, {1020, 620}, {1560, 900}} {
		w, h := size[0], size[1]
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			a, manual := qaHistoryWindow(t)
			cur, saved := a.fw.policy.Rules[0], manual.Rules[0]
			tt := ui.NewTester(a.MainView, w, h)
			frame := func(name string) {
				t.Helper()
				tt.Frame()
				tt.Frame()
				captureFWDialog(t, tt, fmt.Sprintf("history-conditions-%s-%d", name, w))
				for _, raw := range []string{"InterfaceAliasesRaw", "PrimaryStatus", "PolicyStoreSourceType", "ProfilesRaw", cur.Extra["InterfaceAliasesRaw"], saved.Extra["InterfaceAliasesRaw"], "ready", "skipped", "enable", "Step"} {
					if tt.HasText(raw) {
						t.Errorf("%s 默认正文暴露原始条件：%s", name, raw)
					}
				}
			}
			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
			}
			ads := a.fw.policy.Adapters
			first, second := fwAdapterDisplayName(ads[0], ads), fwAdapterDisplayName(ads[1], ads)
			if first == second || fwHistAdapterNames("{"+qaViewNIC1+"}", ads) != first || fwHistAdapterNames(qaViewNIC2, ads) != second {
				t.Fatal("同名网卡未按规范化 GUID 区分")
			}
			a.fwHistShowDetails(manual)
			tt.Frame()
			click("查看规则清单")
			frame("manual")
			if !tt.HasText(saved.Name) {
				t.Fatal("手动备份展开后缺少规则")
			}
			a.fwPop()
			for _, kind := range []string{fw.Edit, fw.Delete} {
				step := fw.Step{ID: "one", Kind: kind, Before: &cur}
				if kind == fw.Edit {
					step.After = &saved
				}
				auto := manual
				auto.Kind, auto.Steps = fw.Change, []fw.Step{step}
				a.fw.history.items[0] = auto
				a.fwHistShowDetails(auto)
				frame(kind)
				if !tt.HasText("网卡别名") || !tt.HasText(first) || kind == fw.Edit && !tt.HasText(second) {
					t.Errorf("自动快照缺少中文差异或同名标识：%v", tt.Texts())
				}
				a.fwPop()
			}
			a.fw.history.items[0] = manual
			a.fwHistOpenPlan(manual, fw.Restore)
			frame("restore")
			if a.fwTop().Error != "" || !tt.HasText("调整网卡别名") || !tt.HasText(first) || !tt.HasText(second) {
				t.Fatalf("恢复未列明网卡变更：%s %v", a.fwTop().Error, tt.Texts())
			}
			click("计划操作：查看变更摘要")
			frame("summary")
			if !tt.HasText(first+"  →  "+second) || !tt.HasText("调整网卡别名") {
				t.Fatalf("摘要未说明网卡的实际变化：%v", tt.Texts())
			}
			click("查看技术信息")
			if !tt.HasText("InterfaceAliasesRaw") || !tt.HasText("ProfilesRaw") {
				t.Fatal("原始条件在技术信息中也不可查")
			}
			captureFWDialog(t, tt, fmt.Sprintf("history-conditions-technical-%d", w))
			click("收起技术信息")
			if tt.HasText("InterfaceAliasesRaw") || !tt.HasText("调整网卡别名") {
				t.Fatal("收起技术信息后应恢复中文差异摘要")
			}
			a.fwCloseAll()
		})
	}
}

func TestFWAcceptHistorySourceRefresh(t *testing.T) {
	for _, form := range []string{"详情", "恢复"} {
		for _, reason := range []string{"已移除", "已变更", "校验失败"} {
			t.Run(form+reason, func(t *testing.T) {
				a, snap := qaHistoryWindow(t)
				h := &a.fw.history
				h.loaded, h.items = false, nil
				if form == "详情" {
					a.fwHistShowDetails(snap)
				} else {
					a.fwHistOpenPlan(snap, fw.Restore)
				}
				d := a.fwTop()
				tt := ui.NewTester(a.MainView, 680, 540)
				tt.Frame()
				if d.Error != "" {
					t.Fatalf("首次目录尚未加载时误报失效：%s", d.Error)
				}
				a.fwView().Query = "其他备份"
				h.loaded, h.items = true, []fw.Snapshot{snap}
				h.serial++
				tt.Frame()
				if d.Error != "" {
					t.Fatalf("被筛选隐藏后误报失效：%s", d.Error)
				}
				h.loading = true
				h.serial++
				tt.Frame()
				if d.Error != "" {
					t.Fatalf("读取中的目录误报失效：%s", d.Error)
				}
				h.loading = false
				h.at = h.at.Add(time.Second)
				switch reason {
				case "已移除":
					h.items = nil
				case "校验失败":
					h.items = nil
					h.issues = []fw.SnapshotIssue{{ID: snap.ID, Problem: "完整性校验失败"}}
				case "已变更":
					// 编号、时间和名称均相同，仅内层字段变化，原窗口仍保留旧值。
					h.items[0].Rules[0].LocalPort = "8123"
				}
				tt.Frame()
				tt.Frame()
				captureFWDialog(t, tt, "history-refresh-"+form+reason+"-680")
				if a.fwTop() != d || !strings.Contains(d.Error, reason) || !tt.HasText(snap.Name) {
					t.Fatalf("历史刷新后原窗口被替换或缺少失效提示：%s", d.Error)
				}
				label := "备份关联访问记录"
				if form == "恢复" {
					label = "计划操作：查看变更摘要"
					if h.planSource.snap.Rules[0].LocalPort != "4780" {
						t.Fatal("同编号的新内容覆盖了原草稿")
					}
					session := &fwChangeSession{req: fw.Request{Kind: fw.Restore, ParentID: snap.ID}}
					if a.fwHistoryOriginProblem(session) == "" {
						t.Fatal("原计划失效后仍可确认预览")
					}
				}
				b := bounds(t, tt, label)
				tt.ClickAt(b.X+b.W/2, b.Y+b.H/2)
				tt.Frame()
				if a.fwTop() != d || a.fw.writing {
					t.Fatal("失效窗口仍可操作原对象")
				}
				a.fwCloseAll()
				if h.planSource != nil {
					t.Fatal("结束计划后来源校验泄漏到其他窗口")
				}
			})
		}
	}
}

func TestFWAcceptHistoryPreviewSourceReplacement(t *testing.T) {
	a, snap := qaHistoryWindow(t)
	sess := &fwChangeSession{req: fw.Request{Kind: fw.Restore, ParentID: snap.ID}, origSnap: &snap}
	if a.fwHistoryOriginProblem(sess) != "" {
		t.Fatal("独立请求误用了历史窗口状态")
	}
	a.fwHistOpenPlan(snap, fw.Restore)
	if a.fwHistoryOriginProblem(sess) != "" {
		t.Fatal("同一快照误报失效")
	}
	next := snap
	next.UndoneBy = "different-outcome"
	sess.origSnap = &next
	if !strings.Contains(a.fwHistoryOriginProblem(sess), "已变更") {
		t.Fatal("同编号的回读变化未使预览失效")
	}
	sess.req.Kind = fw.Labels
	if a.fwHistoryOriginProblem(sess) != "" {
		t.Fatal("无关标签操作受历史校验影响")
	}
	a.fwCloseAll()
}

func TestFWAcceptHistoryPreviewReadGate(t *testing.T) {
	a, snap := qaHistoryWindow(t)
	policy, tags := a.fw.policy, a.fw.tags
	a.fwHistOpenPlan(snap, fw.Restore)
	plan := a.fwTop()
	tt := ui.NewTester(a.MainView, 680, 540)
	tt.Frame()
	if plan.Error != "" {
		t.Fatal(plan.Error)
	}
	a.fw.reading = true
	a.fw.policy, a.fw.tags = fw.Policy{}, fw.TagIndex{}
	tt.Frame()
	if plan.Error == "" || plan.Error != a.fw.draftReadProblem() || !tt.HasText("调整网卡别名") || !tt.HasText("已选 1 项") {
		t.Fatalf("等待策略期间未暂停预览，或丢失已知差异：%s", plan.Error)
	}
	if err := tt.Click("计划操作：查看变更摘要"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.fwTop() == plan || !tt.HasText("调整网卡别名") || !tt.HasText("办公网络") {
		t.Fatal("临时读取期间原摘要不可读")
	}
	a.fwPop()
	a.fw.reading = false
	a.fw.policy, a.fw.tags = policy, tags
	tt.Frame()
	if a.fwTop() != plan || plan.Error != "" || !tt.HasText("已选 1 项") || a.fw.writing || a.fw.change.active != nil {
		t.Fatalf("完整读数恢复后没有返回同一计划：%s", plan.Error)
	}
	a.fwCloseAll()
}

func TestFWAcceptHistoryUnselectedConflict(t *testing.T) {
	a, snap := qaHistoryWindow(t)
	one, two := fw.CloneRule(snap.Rules[0]), fw.CloneRule(snap.Rules[0])
	one.Instance, one.ID.Name, one.LocalPort = "a", "candidate-a", "8080"
	two.Instance, two.ID.Name, two.LocalPort = "b", "candidate-b", "9090"
	one.Interfaces = []string{qaViewNIC1}
	qaViewSetRules(a, []fw.Rule{one, two})
	a.fwHistOpenPlan(snap, fw.Restore)
	plan := a.fwTop()
	tt := ui.NewTester(a.MainView, 1020, 620)
	tt.Frame()
	if !tt.HasText("待处理冲突") || !tt.HasText("已选 0 项") || !strings.Contains(plan.Error, "冲突待处理") || tt.HasText("均已符合目标") {
		t.Fatalf("未关联的同名规则没有正确提示：%s", plan.Error)
	}
	for _, ad := range a.fw.policy.Adapters {
		if !tt.HasText(fwAdapterDisplayName(ad, a.fw.policy.Adapters)) {
			t.Fatal("同名候选缺少可区分的网卡范围")
		}
	}
	if err := tt.Click("计划操作：查看变更摘要"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("待处理冲突") || !tt.HasText("已选 0 项") || tt.HasText("均已符合目标") {
		t.Fatal("无选择时摘要隐去了未决冲突")
	}
	a.fwPop()
	tt.Frame()
	if err := tt.Click("实例映射选择"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyHome)
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if plan.Error != "" || !tt.HasText("2. 已启用，TCP 9090") {
		t.Fatalf("关联目标错误：%s", plan.Error)
	}
	if err := tt.Click("计划操作：查看变更摘要"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("9090  →  4780") || tt.HasText("8080  →  4780") || a.fw.writing {
		t.Fatal("摘要未精确对应所选的同名规则")
	}
}
