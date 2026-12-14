package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"netshift/internal/store"
)

func TestDataDirectoryPlanNeedsConfirmation(t *testing.T) {
	resetAppearanceForTest(t)
	a := headlessApp(t)
	local := t.TempDir()
	loc, err := store.ResolveLocation(a.store.Dir, local, "")
	if err != nil {
		t.Fatal(err)
	}
	a.DataLocation = loc
	tt := ui.NewTester(a.AppearanceView, 820, 1400)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	click("迁移至当前账户…")
	if !tt.HasText("确认数据迁移") || a.DataLocation.Pending {
		t.Fatal("未停留在确认界面")
	}
	click("取消")
	if _, err := os.Stat(a.store.SettingsPath()); !os.IsNotExist(err) {
		t.Fatal("取消时写入了设置")
	}
	click("迁移至当前账户…")
	click("安排迁移")
	if !a.DataLocation.Pending || a.store.Dir != loc.Dir {
		t.Fatalf("未正确安排：%s", a.statusText())
	}
	if _, err := os.Stat(filepath.Join(local, "NetShift")); !os.IsNotExist(err) {
		t.Fatal("当前会话提前切换目录")
	}
	click("取消迁移计划")
	got, err := store.ResolveLocation(loc.Dir, local, "")
	if err != nil || got.Dir != loc.Dir || got.Pending {
		t.Fatalf("撤销后仍然迁移：%+v %v", got, err)
	}
}
