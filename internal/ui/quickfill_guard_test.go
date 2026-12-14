package ui

import (
	"strings"
	"testing"
)

func TestQuickFillReplacementAndUndo(t *testing.T) {
	a := quickFillTestApp(t)
	a.resetFormUndo()
	a.recordFormUndoTick()
	const full = "1.1.1.1,1.0.0.1,8.8.8.8,8.8.4.4"
	for _, entry := range []string{full, "1.1.1.1,1.0.0.1,9.9.9.9", "192.0.2.1"} {
		if !a.quickFillUsesDNS(entry) {
			t.Fatal(a.statusText())
		}
		a.recordFormUndoTick()
		req, err := a.request()
		if err != nil || strings.Join(req.DNS, ",") != entry {
			t.Errorf("期望 %s，实际 %v，错误 %v", entry, req.DNS, err)
		}
	}
	for _, want := range []string{"1.1.1.1,1.0.0.1,9.9.9.9", full} {
		if !a.undoFormEdit() {
			t.Fatal("缺少可撤销的 DNS 组合")
		}
		req, err := a.request()
		if err != nil || strings.Join(req.DNS, ",") != want {
			t.Errorf("撤销后期望 %s，实际 %v，错误 %v", want, req.DNS, err)
		}
	}
}

func TestQuickFillClearedFieldsStayEmpty(t *testing.T) {
	a := quickFillTestApp(t)
	a.syncFormToAdvanced()
	a.Form.Gateway, a.Form.DNS1, a.Form.DNS2 = "", "", ""
	copied := a.quickFillCopyText()
	if strings.Contains(copied, "网关") || strings.Contains(copied, "DNS") {
		t.Fatalf("已清空的字段再次出现：%s", copied)
	}
}

func TestSmartPasteRejectsUnpairedMasks(t *testing.T) {
	parsed := parseSmartPaste("IPv4：10.0.0.5, 10.0.1.5\n掩码：255.255.0.0, 255.255.255.0, 255.255.255.240")
	if parsed.Valid() {
		t.Fatal("应拒绝多出的掩码，不能静默丢弃")
	}
}
