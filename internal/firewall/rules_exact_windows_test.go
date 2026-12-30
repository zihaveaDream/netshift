//go:build windows

package firewall

import (
	"context"
	"strings"
	"testing"
)

func TestFWAcceptSourceExactKeys(t *testing.T) {
	const id = "NetShift-0123456789abcdef-0001"
	const field = `.CreationClassName="sample-NetShift-0123456789abcdef-0001",`
	const tail = `="",SystemCreationClassName="",SystemName=""`
	path, err := rulesInstancePath("MSFT_NetFirewallRule", "sample-", id)
	if err != nil || path != "MSFT_NetFirewallRule"+field+"PolicyRuleName"+tail {
		t.Fatalf("规则组合键错误：%s %v", path, err)
	}
	for _, spec := range rulesFilterCategorySpecs {
		path, err = rulesInstancePath(spec.filterClass, "sample-", id)
		if err != nil || path != spec.filterClass+field+"Name"+tail {
			t.Fatalf("筛选器组合键错误：%s %v", path, err)
		}
	}
	if _, err := rulesInstancePath("other", "sample-", id); err == nil {
		t.Fatal("意外的对象类型")
	}
	if _, err := rulesInstancePath("MSFT_NetFirewallRule", "", id); err == nil {
		t.Fatal("缺少组合键前缀时应回退")
	}
	for _, bad := range []string{"", "a'b", "a\nb", "a\\b", strings.Repeat("a", 201)} {
		if _, err := activeRuleQuery(bad); err == nil {
			t.Fatal("无效标识不应直接查询")
		}
	}
	if q, err := activeRuleQuery(id); err != nil || q != "SELECT * FROM MSFT_NetFirewallRule WHERE InstanceID = '"+id+"'" {
		t.Fatalf("活动规则查询错误 %v", err)
	}
	ctx := context.WithValue(context.Background(), ruleReadKey{}, rulePathPrefixes{persistent: "sample-"})
	if _, _, err := rulesExactStore(ctx, nil, rulesStoreActive, id); err == nil {
		t.Fatal("不同存储区不可复用键布局")
	}
	p := qaEndpointPolicy()
	p.rulePaths = rulePathPrefixes{persistent: "p-", active: "a-"}
	if p.FreezeForChange().rulePaths != p.rulePaths {
		t.Fatal("变更会话丢失原生键布局")
	}
	snap, err := Clone(p)
	if err != nil || snap.rulePaths != (rulePathPrefixes{}) {
		t.Fatalf("普通快照混入临时原生键：%v", err)
	}
}
