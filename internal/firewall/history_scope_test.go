package firewall

import (
	"strings"
	"testing"
)

func TestFWAcceptHistoryEmptySelectionMessages(t *testing.T) {
	for _, tc := range []struct {
		name string
		item HistoryPlanItem
		want string
	}{
		{"待关联", HistoryPlanItem{Status: HistoryPlanConflict}, "冲突待处理"},
		{"已取消勾选", HistoryPlanItem{Status: HistoryPlanReady, HasChanges: true}, "尚未选择"},
		{"受限", HistoryPlanItem{Status: HistoryPlanBlocked}, "不可执行"},
		{"无差异", HistoryPlanItem{Status: HistoryPlanSkipped}, "没有需要执行的变更"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := HistoryPlan{Kind: Restore, Items: []HistoryPlanItem{tc.item}}
			req, err := p.Request()
			if err == nil || len(req.Steps) != 0 || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "均已符合目标") {
				t.Fatalf("空选择提示或门控错误：%+v %v", req, err)
			}
		})
	}
}

func TestFWAcceptHistoryRestoreNormalizedGUID(t *testing.T) {
	const guid = "aaaa1111-1234-1234-1234-000000000001"
	const different = "aaaa2222-1234-1234-1234-000000000001"
	r := qaHistoryRule("netshift-nic", "nic-original", "指定网卡", OriginNetShift, "PersistentStore", true)
	r.Interfaces = []string{"{" + strings.ToUpper(guid) + "}"}
	snap := Snapshot{Kind: Manual, ID: "nic", Device: qaHistoryDevice, Complete: true, Rules: []Rule{r}, InterfaceNames: map[string]string{guid: "办公网络"}}
	cur := CloneRule(r)
	cur.Interfaces = []string{guid}
	plan := func(rules []Rule, id string) HistoryPlan {
		t.Helper()
		current := qaHistoryPolicy("present", rules...)
		current.Adapters = []Adapter{{GUID: id, Name: "办公网络", Up: true}}
		p, err := BuildRestorePlan(snap, current, TagIndex{}, HistoryPlanOptions{})
		if err != nil || len(p.Items) != 1 {
			t.Fatalf("计划创建失败：%+v %v", p, err)
		}
		return p
	}
	if got := plan([]Rule{cur}, guid).Items[0]; got.Status != HistoryPlanSkipped || got.HasChanges {
		t.Fatalf("同一网卡只是标识书写形式不同，不应生成系统变更：%+v", got)
	}
	cur.LocalPort = "9090"
	for _, rules := range [][]Rule{nil, {cur}} {
		req, err := plan(rules, guid).Request()
		if err != nil || len(req.Steps) != 1 || req.Steps[0].After == nil || len(req.Steps[0].After.Interfaces) != 1 ||
			req.Steps[0].After.Interfaces[0] != r.Interfaces[0] {
			t.Fatalf("重建或编辑未保留原网卡标识：%+v %v", req, err)
		}
		blocked := plan(rules, different)
		if blocked.Items[0].Status != HistoryPlanBlocked || !strings.Contains(blocked.Items[0].Reason, "办公网络") {
			t.Fatalf("同名的新网卡被当成了原网卡：%+v", blocked.Items[0])
		}
		blocked.Items[0].Selected = true
		if _, err := blocked.Request(); err == nil {
			t.Fatal("原网卡缺失时仍允许预览写入")
		}
	}
	before := CloneRule(cur)
	before.Interfaces = []string{different}
	after := CloneRule(r)
	after.LocalPort = cur.LocalPort
	merged, fields, conflict := mergeRuleFields(before, after, cur, "nic", nil)
	if conflict || len(fields) != 1 || fields[0].Field != "Interfaces" || merged.Interfaces[0] != different {
		t.Fatalf("三方比较将同一 GUID 的格式差异视为冲突：%+v %+v", fields, merged.Interfaces)
	}
}
