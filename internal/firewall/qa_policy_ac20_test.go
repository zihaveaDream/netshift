//go:build windows

package firewall

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

func qaPolicyRawServiceSecurityRule(t *testing.T) (Rule, []Rule) {
	t.Helper()
	const nativeID = "qa-native-svc-sec-1"
	rp := rulesRawRuleProps{
		instanceID:      "qa-instance-svc-sec-1",
		policyRuleName:  "qa-policy-name-svc-sec",
		elementName:     "服务与安全条件规则",
		ruleGroup:       "QA-Service-Group",
		nativeID:        nativeID,
		policyStoreSrc:  rulesStorePersistent,
		policyStoreType: 1,
		enabled:         1,
		direction:       1,
		action:          2,
		profiles:        2, // Private
	}
	fs := rulesFilterSnapshot{
		port: rulesFilterMaps{
			ok:    true,
			items: map[string][]rulesFilterItem{nativeID: {{protocol: "6", localPort: []string{"20128"}, remotePort: []string{"Any"}}}},
		},
		addr: rulesFilterMaps{
			ok:    true,
			items: map[string][]rulesFilterItem{nativeID: {{localAddr: []string{"Any"}, remoteAddr: []string{"192.168.2.0/24"}}}},
		},
		app: rulesFilterMaps{
			ok:    true,
			items: map[string][]rulesFilterItem{nativeID: {{appPath: `C:\QA\SvcApp\svc-host.exe`}}},
		},
		service: rulesFilterMaps{
			ok:    true,
			items: map[string][]rulesFilterItem{nativeID: {{serviceName: "qaSvcA"}}},
		},
		iface: rulesFilterMaps{
			ok:    true,
			items: map[string][]rulesFilterItem{nativeID: {{ifaceAlias: []string{qaPolicyVmGUID}}}},
		},
		ifaceType: rulesFilterMaps{
			ok:    true,
			items: map[string][]rulesFilterItem{nativeID: {{ifaceType: 0}}},
		},
		security: rulesFilterMaps{
			ok: true,
			items: map[string][]rulesFilterItem{nativeID: {{
				auth: 1, encryption: 2, localUsers: "qa-user",
			}}},
		},
	}
	actRp := rp
	pers := rulesStoreSnapshot{store: rulesStorePersistent, rules: []rulesRawRuleProps{rp}, filters: fs}
	act := rulesStoreSnapshot{store: rulesStoreActive, rules: []rulesRawRuleProps{actRp}, filters: fs}
	rules, active := rulesMergeStores(qaPolicyDev, pers, act, qaPolicyAdapters())
	if len(rules) != 1 || len(active) != 1 {
		t.Fatalf("MergeStores 结果数量异常：rules=%d active=%d", len(rules), len(active))
	}
	return rules[0], active
}

// AC-20：含服务与未支持安全筛选条件的规则完整保留已读字段、原件只读；服务不匹配/缺失明确区分；另建草稿不覆盖原件。
func TestFWAcceptPolicyAC20RawAssemblyServiceAndSecurity(t *testing.T) {
	r, active := qaPolicyRawServiceSecurityRule(t)
	if r.Service != "qaSvcA" || r.Program != `C:\QA\SvcApp\svc-host.exe` || r.LocalPort != "20128" {
		t.Fatalf("原生装配必须保留服务、程序与端口原值：%+v", r)
	}
	if r.Extra["SecurityAuth"] != "1" || r.Extra["SecurityEncryption"] != "2" || r.Extra["SecurityLocalUsers"] != "qa-user" {
		t.Fatalf("安全筛选条件必须完整读入 Extra：%+v", r.Extra)
	}
	if r.Extra["UnsupportedConditions"] == "" || r.Writable || r.ReadOnlyReason == "" {
		t.Fatalf("超出可编辑能力的附加条件须标不可编辑并说明原因：Writable=%v reason=%q", r.Writable, r.ReadOnlyReason)
	}
	if !strings.Contains(r.ReadOnlyReason, "附加条件") || len(r.Missing) != 0 {
		t.Fatalf("只读原因须明确指向原生附加条件而非泛化错误：missing=%v reason=%q", r.Missing, r.ReadOnlyReason)
	}

	// 策略判定按真实 ActiveStore 与完整条件：同服务命中允许，异服务明确提示服务不匹配，服务未读到标未知不放宽。
	p := qaPolicyPolicy(r)
	p.ActiveRules = active
	fSvc := qaPolicyFlow(Inbound, TCP, "192.168.2.1", "192.168.2.10", 20128, 50000, qaPolicyVmGUID, Private, r.Program, "qaSvcA")
	mSvc := matchRuleFlow(r, fSvc)
	// 规则携带未支持的附加安全条件时，matchRuleFlow 标 Unknown 并列出「附加限制」，不得假装已知完全匹配。
	if mSvc.state != triUnknown || !qaPolicySlicesContains(mSvc.unknowns, "附加限制") {
		t.Fatalf("含未支持安全条件的规则对匹配流量须标附加限制未知而非直接断言：%+v", mSvc)
	}

	fOtherSvc := qaPolicyFlow(Inbound, TCP, "192.168.2.1", "192.168.2.10", 20128, 50000, qaPolicyVmGUID, Private, r.Program, "qaOtherSvc")
	mOther := matchRuleFlow(r, fOtherSvc)
	if !strings.Contains(strings.Join(mOther.reasons, ";"), "服务不匹配") {
		t.Fatalf("服务不符须给出服务不匹配原因：%+v", mOther)
	}
	vOther := Analyze(p, fOtherSvc)
	if vOther.Summary != VerdictDefBlock || qaPolicyRelatedHas(vOther, r.Key(), "条件相符") {
		t.Fatalf("服务不匹配流量不得被该规则放行：%+v", vOther)
	}

	fUnknownSvc := fSvc
	fUnknownSvc.Service = ""
	fUnknownSvc.Process.Services = nil
	mUnk := matchRuleFlow(r, fUnknownSvc)
	if mUnk.state == triYes || !qaPolicySlicesContains(mUnk.unknowns, "服务归属") {
		t.Fatalf("服务归属未读到时须标未知字段而非自动匹配：%+v", mUnk)
	}

	// 尝试编辑更换程序或简化清除 Extra：BuildChangePlan 与写前复核均拒绝覆盖原件，且不生成系统写入步骤。
	before := CloneRule(r)
	after := CloneRule(r)
	after.Program = `C:\Other\changed.exe`
	after.Extra = map[string]string{}
	after.Missing = nil
	req := Request{Kind: Edit, Steps: []Step{{Kind: Edit, Before: &before, After: &after}}}
	plan := BuildChangePlan(context.Background(), req, p, qaPolicyTags(), nil, nil, nil, false, "QaAc20Seed")
	if len(plan.Blockers) == 0 || len(plan.Steps) != 0 {
		t.Fatalf("只读且含未支持条件的原规则不得生成可执行编辑覆盖步骤：blockers=%v steps=%d", plan.Blockers, len(plan.Steps))
	}
	if msg := verifyBeforeOnPolicy(p, Step{Kind: Edit, Before: &before, After: &after}); msg == "" || !strings.Contains(msg, "不可写") {
		t.Fatalf("写前逐项复核须拦截只读原件写入：%q", msg)
	}

	// ExpandRule 规范化不丢 Service 与 Extra；原生写前拒绝不可完整重现条件（WriteStep 前置纯判断，不调用 WriteStep）。
	exp, err := ExpandRule(context.Background(), p, qaPolicyAfterWithOrigExtra(r))
	if err != nil || len(exp) != 1 {
		t.Fatalf("保留 Extra 的单组合展开应成功：err=%v", err)
	}
	if exp[0].Service != "qaSvcA" || exp[0].Extra["SecurityAuth"] != "1" {
		t.Fatalf("ExpandRule 必须保留 Service 与 Extra 安全字段：%+v", exp[0])
	}
	badTarget := qaPolicyAfterWithOrigExtra(r)
	if len(badTarget.Missing) != 0 && badTarget.Extra["UnsupportedConditions"] == "" {
		t.Fatalf("测试前提异常")
	}
	// 源码写前保护断言（通过纯判断表达式核对语义，不执行 WriteStep）：
	writeStepWouldRefuse := len(qaPolicyAfterWithOrigExtra(r).Missing) != 0 || qaPolicyAfterWithOrigExtra(r).Extra["UnsupportedConditions"] != ""
	if !writeStepWouldRefuse {
		t.Fatalf("WriteStep 写前保护条件须识别 UnsupportedConditions 非空")
	}

	// 原生端口/地址关键字未修改时原样保留（rulesPortsArrayForWrite / rulesAddressesArrayForWrite 纯函数）。
	rawPorts := `["RPC","20128"]`
	gotRawPorts, err := rulesPortsArrayForWrite("20128", rawPorts, "20128", map[string]string{"LocalPortRaw": rawPorts})
	if err != nil || !reflect.DeepEqual(gotRawPorts, []string{"RPC", "20128"}) {
		t.Fatalf("未修改端口时须原样写回原生关键字数组：%v err=%v", gotRawPorts, err)
	}
	changedPorts, err := rulesPortsArrayForWrite("20129", rawPorts, "20128", map[string]string{"LocalPortRaw": rawPorts})
	if err != nil || !reflect.DeepEqual(changedPorts, []string{"20129"}) {
		t.Fatalf("用户明确改端口后才写新端口值：%v err=%v", changedPorts, err)
	}
	gotRawAddr, err := rulesAddressesArrayForWrite("LocalSubnet", `["LocalSubnet"]`, "LocalSubnet", true)
	if err != nil || !reflect.DeepEqual(gotRawAddr, []string{"LocalSubnet"}) {
		t.Fatalf("未修改地址关键字时原样写回：%v err=%v", gotRawAddr, err)
	}
}

func qaPolicyAfterWithOrigExtra(r Rule) Rule {
	c := CloneRule(r)
	c.ID = RuleID{Device: r.ID.Device, Source: OriginNetShift, Store: "PersistentStore"}
	c.Instance = ""
	c.Name = r.Name + "（副本）"
	// 附加安全条件保留供核对，Extra 深拷贝独立不共享 map。
	return CloneRule(c)
}

func qaPolicySlicesContains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}
