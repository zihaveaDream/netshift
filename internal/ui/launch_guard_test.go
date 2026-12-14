package ui

import (
	"os"
	"strings"
	"testing"

	"netshift/internal/launch"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/routing"
	"netshift/internal/store"
)

func TestLaunchGuardSeparatesLibraryAndSystemWrites(t *testing.T) {
	ctrl := &fakeLaunchController{}
	a := newLayoutApp(t)
	a.SetLaunchController(ctrl)
	f := &fakeSystem{}
	old := appliedEth()
	f.install(t, a, old)
	a.Form.IP = "192.168.1.70"
	a.Conflict.Enabled = false
	a.applyNow()
	waitIdle(t, a)
	if len(f.writes) != 0 || !strings.Contains(a.statusText(), "管理员") {
		t.Errorf("普通账户执行系统写入：%v %s", len(f.writes), a.statusText())
	}
	if err := a.commitProfiles(keyboardTestProfiles()); err != nil {
		t.Fatal("普通账户未能保存本地方案", err)
	}
	ctrl.writeErr = launch.ErrLockUnavailable
	ctrl.elevated = true
	if err := a.commitProfiles(nil); err == nil {
		t.Error("丢失锁后覆盖了方案库")
	}
	if err := a.saveSettingsWith(func(s *model.Settings) { s.SetFavorite("B", true) }); err == nil {
		t.Error("丢失锁后保存了偏好")
	}
	if a.recordDHCPFromAdapters([]netcfg.Adapter{dhcpLease("以太网", "192.0.2.99")}, "自动检测", "") != 0 {
		t.Error("丢失锁后仍追加租约")
	}
	if err := a.persistQuickFill(store.QuickFillPrefs{}); err == nil {
		t.Error("丢失锁后仍保存快填")
	}
}

func TestLaunchGuardCoversWizardAndPendingMigration(t *testing.T) {
	a, r := wizardTestApp(t, true)
	ctrl := &fakeLaunchController{}
	a.SetLaunchController(ctrl)
	a.Wizard.Targets = []routing.Target{{Net: "10.0.0.0", Mask: "255.0.0.0"}}
	a.wizardPreparePlan()
	a.wizardConfirmApply()
	if len(r.commands) > 0 || !strings.Contains(a.Wizard.Err, "管理员") {
		t.Fatalf("向导未阻止写入：%v %s", r.commands, a.Wizard.Err)
	}
	a.DataLocation.Pending = true
	a.Launch.quitForElevation = func() { t.Error("迁移尚待处理就退出") }
	a.requestElevation()
	a.confirmElevationRequest()
	if ctrl.elevateCalls != 0 || !strings.Contains(a.statusText(), "迁移") {
		t.Fatalf("未检查待迁移目录：%s", a.statusText())
	}
}

func TestLaunchConfirmRechecksActivityAndShutdownSkipsPlacement(t *testing.T) {
	ctrl := &fakeLaunchController{}
	a, s := newLaunchTestApp(t, ctrl)
	a.Launch.quitForElevation = func() {}
	a.requestElevation()
	a.busy++
	a.confirmElevationRequest()
	if ctrl.elevateCalls != 0 {
		t.Error("出现并发工作后仍交接锁")
	}
	a.busy = 0
	a.rememberWindowPlacement("main", model.WindowPlacement{Width: 800, Height: 600})
	ctrl.writeErr = launch.ErrLockUnavailable
	a.Shutdown()
	if _, err := os.Stat(s.SettingsPath()); !os.IsNotExist(err) {
		t.Fatal("旧实例在失去数据锁后仍然写入窗口位置")
	}
}
