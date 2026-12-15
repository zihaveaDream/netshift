package ui

import (
	"errors"
	"github.com/egoist/mygo/ui"
	"netshift/internal/store"
	"strings"
	"testing"
)

func TestSubnetTypedCIDRAndInvalidateSplit(t *testing.T) {
	for _, input := range []string{"192.0.2.5/24", "192.0.2.5/255.255.255.0"} {
		a := newLayoutApp(t)
		a.Sub.IP = "198.51.100.1"
		a.Sub.Prefix = 24
		a.recalcSubnet()
		a.Sub.SplitPrefixText = "26"
		if !a.subnetSplit() {
			t.Fatal(a.Sub.SplitErr)
		}
		tt := ui.NewTester(a.SubnetView, 760, 760)
		rect := bounds(t, tt, "IP / CIDR：")
		tt.ClickAt(rect.X+rect.W+rowGap+22, rect.Y+rect.H/2)
		tt.Key(ui.Cmd, ui.KeyA)
		for _, ch := range input {
			tt.Type(string(ch))
			tt.Frame()
		}
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		if a.Sub.IP != "192.0.2.5" || a.Sub.Info.Network != "192.0.2.0" || a.Sub.Prefix != 24 {
			t.Errorf("逐键输入 %q 得到 %q，前缀 %v，错误 %s", input, a.Sub.IP, a.Sub.Prefix, a.Sub.Err)
		}
		if len(a.Sub.SplitResults) != 0 || a.Sub.SplitNote != "" {
			t.Error("输入已变化，仍显示上一网段的拆分结果")
		}
	}
}

func TestSubnetReadingCopiesOnlyValidResult(t *testing.T) {
	a := newLayoutApp(t)
	a.Sub.IP = "192.0.2.5/24"
	a.recalcSubnet()
	tt := ui.NewTester(a.SubnetView, 760, 760)
	if err := tt.Click("复制：网段 CIDR"); err != nil {
		t.Fatal(err)
	}
	if got := tt.Clipboard(); got != "192.0.2.0/24" || !strings.Contains(a.statusText(), got) {
		t.Fatalf("复制网段结果：剪贴板 %q，状态 %q", got, a.statusText())
	}
	a.Sub.IP = "192.0.2.5/33"
	a.recalcSubnet()
	tt.Frame()
	// 状态栏保留“已复制：网段 CIDR”，按完整控件名检查，避免命中历史反馈。
	if _, present := tt.Find("复制：网段 CIDR"); present || a.Sub.Info.Network != "" || !tt.HasText("等待有效的 IPv4 地址与掩码") {
		t.Fatalf("无效掩码未清空计算结果：%v", tt.Texts())
	}
	if got := tt.Clipboard(); got != "192.0.2.0/24" {
		t.Fatalf("无效掩码改变了剪贴板：%q", got)
	}
}

func TestSubnetSplitPaginationAndReadRecovery(t *testing.T) {
	a := newLayoutApp(t)
	a.Sub.IP = "192.0.2.25/24"
	a.recalcSubnet()
	a.Sub.SplitPrefixText = "32"
	unreadable := true
	a.Sub.RecentLoad = func() (store.SubnetPrefs, error) {
		if unreadable {
			return store.SubnetPrefs{}, errors.New("模拟拒绝读取")
		}
		return store.SubnetPrefs{Recent: []store.SubnetRecent{{Kind: "calc", IP: "192.0.2.30", Prefix: 32}}}, nil
	}
	writes := 0
	a.Sub.RecentSave = func(p store.SubnetPrefs) error { writes++; return nil }
	if !a.subnetSplit() || writes != 0 || len(a.Sub.SplitResults) != 256 {
		t.Fatal("读取历史失败时不得覆盖文件，也不影响离线拆分")
	}
	unreadable = false
	if !a.subnetRecordCalc() || writes != 1 || len(a.Sub.Recent) != 2 {
		t.Fatal("重试前应重新载入原记录")
	}
	tt := ui.NewTester(a.SubnetView, 760, 1700)
	for page := 1; page < 8; page++ {
		if err := tt.Click("下一页"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	if !tt.HasText("192.0.2.255/32") || !tt.HasText("第 8 / 8 页") {
		t.Fatal("末页未显示最后一个地址")
	}
	if err := tt.Click("上一页"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("第 7 / 8 页") {
		t.Fatal("向前翻页失败")
	}
	a.Sub.PairA = "192.0.2.128/25"
	a.Sub.PairB = "192.0.3.0/25"
	if a.subnetApplyMerged() || !strings.Contains(a.statusText(), "父网段") || a.Sub.PairA != "192.0.2.128/25" || a.Sub.PairB == "" {
		t.Error("跨父网段合并未保留输入")
	}
}
