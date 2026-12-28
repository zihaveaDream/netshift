//go:build windows && amd64

package firewall

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestFWAcceptBridgeMissingCOMEntry(t *testing.T) {
	// 只模拟导出解析失败，既不连接 WMI，也不访问系统策略。
	saved := rulesProcCoInitEx
	t.Cleanup(func() { rulesProcCoInitEx = saved })
	rulesProcCoInitEx = rulesOle32.NewProc("NetShiftMissingCoInitializeEx")
	called := false
	err := rulesCOMTask(context.Background(), func() error {
		called = true
		return nil
	}, false)
	if called || err == nil || !strings.Contains(err.Error(), "NetShiftMissingCoInitializeEx") {
		t.Fatalf("缺少 COM 入口时应报告原始错误并终止读取：called=%v err=%v", called, err)
	}
}

// 只在进程内分配 OLE 字符串与数组，不建立 WMI 会话或读取系统策略。
func TestFWAcceptBridgeVariantText(t *testing.T) {
	want := []string{"本地规则", "Allow TCP", "2001:db8::1"}
	single, err := rulesVarFromBSTR(want[0])
	if err != nil {
		t.Fatal(err)
	}
	defer rulesVarClear(&single)
	if text, ok := rulesVariantToString(&single); !ok || text != want[0] {
		t.Errorf("BSTR 读取结果 %q，识别=%v", text, ok)
	}
	list, err := rulesVarStrArray(want)
	if err != nil {
		t.Fatal(err)
	}
	defer rulesVarClear(&list)
	got, err := rulesVarStringsFromAny(list)
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("SAFEARRAY 回读 %q，期望 %q，错误 %v", got, want, err)
	}
	if text := list.bstrString(); text != "" {
		t.Errorf("数组被当成单个 BSTR：%q", text)
	}
}
