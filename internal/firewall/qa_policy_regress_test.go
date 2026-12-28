package firewall

import (
	"context"
	"testing"
)

// 产品缺陷最小复现（严格断言保留失败）：BuildChangePlan 对 LocalAddr/RemoteAddr 为任意（Any，即 "*"）的正常规则误报地址无效。
// 根因：change_plan.go validateDraftFields 将 ruleAnyValue(s) 返回的 "*" 直接交给 ParseAddresses（addressItem 仅 netip.ParseAddr），
// 未像 ExpandRule/canonicalAddressList 那样先放行 Any。
func TestFWAcceptPolicyRegressionBuildPlanAnyAddress(t *testing.T) {
	for _, tc := range []struct {
		name               string
		localAddr, remAddr string
	}{
		{"远端任意地址", "192.168.2.1", Any},
		{"本地任意地址", Any, "192.168.2.0/24"},
		{"两端均任意地址", Any, Any},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := qaPolicyDraft("any-addr-repro", Inbound, Allow, TCP, "20128", tc.remAddr, []string{Any})
			d.LocalAddr = tc.localAddr
			p := qaPolicyPolicy()
			plan := BuildChangePlan(context.Background(), Request{
				Kind: Change, Steps: []Step{{Kind: Create, After: &d}},
			}, p, qaPolicyTags(), nil, nil, nil, false, "QaRegAnyAddr")

			var conflictDetails []string
			for _, c := range plan.Conflicts {
				conflictDetails = append(conflictDetails, c.Title+"|"+c.Detail)
			}
			if len(plan.Blockers) != 0 || len(plan.Steps) != 1 {
				t.Fatalf("最小复现：合法规则（LocalAddr=%q, RemoteAddr=%q）应通过 BuildChangePlan 生成 1 条步骤，实际 Blockers=%v, Steps=%d, Conflicts=%v",
					tc.localAddr, tc.remAddr, plan.Blockers, len(plan.Steps), conflictDetails)
			}
		})
	}
}

// 产品缺陷最小复现（严格断言保留失败）：Analyze 正常计算了命中原因，但返回的 Verdict.Related 为空。
// 根因：change_analyze.go Analyze 末尾仅在 len(profNames)==0 或 truncated>0 时给 v.Related 赋值，正常路径直接 return v（漏掉 v.Related = related）。
func TestFWAcceptPolicyRegressionAnalyzeRelatedPopulated(t *testing.T) {
	allowRule := qaPolicyRule("rel-allow", "qa-rel-allow-1", Inbound, Allow, TCP, "20128", Any, []string{Any})
	blockRule := qaPolicyRule("rel-block", "qa-rel-block-1", Inbound, Block, TCP, "20128", Any, []string{Any})
	p := qaPolicyPolicy(allowRule, blockRule)
	f := qaPolicyFlow(Inbound, TCP, "192.168.2.1", "192.168.2.50", 20128, 51000, qaPolicyVmGUID, Private, "", "")

	v := Analyze(p, f)
	if v.Summary != VerdictBlock {
		t.Fatalf("前置：阻止优先下 Summary 应为阻止，got=%s reason=%s", v.Summary, v.Reason)
	}
	// 同时命中 2 条规则（Reason 中已说明命中 2 条），Related 必须非空且包含两条规则身份。
	if len(v.Related) == 0 || !qaPolicyRelatedHas(v, allowRule.Key(), "") || !qaPolicyRelatedHas(v, blockRule.Key(), "") {
		t.Fatalf("最小复现：Analyze Summary=%s Reason=%q 但 Verdict.Related 长度=%d（期望包含 %s 与 %s 两条相关规则）",
			v.Summary, v.Reason, len(v.Related), allowRule.ID.Name, blockRule.ID.Name)
	}
}
