package launch

import (
	"errors"
	"testing"
)

func TestStartupSkipsMigrationWhileOldDirectoryInUse(t *testing.T) {
	b := newFakeBackend()
	src := t.TempDir()
	first := NewCoordinator(b)
	if _, _, err := first.Startup(src, func() (string, error) { return src, nil }, nil); err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second := NewCoordinator(b)
	defer second.Close()
	ran := false
	already, _, err := second.Startup(src, func() (string, error) { ran = true; return src + "-new", nil }, nil)
	if err != nil || !already || ran || b.wakeSig["data|"+src] != 1 {
		t.Fatalf("第二实例进入迁移流程：already=%v ran=%v err=%v", already, ran, err)
	}
}

func TestCloseDuringUACCancelDoesNotLeakNewLock(t *testing.T) {
	b := newFakeBackend()
	c := NewCoordinator(b)
	if _, _, err := c.Startup("exe", func() (string, error) { return "data", nil }, nil); err != nil {
		t.Fatal(err)
	}
	b.relaunchErr = errors.New("模拟取消")
	b.relaunchHook = func() {
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Elevate(); err == nil {
		t.Fatal("已关闭仍报告提权成功")
	}
	if b.hasLock("data|data") || b.triggerWake("data|data") {
		t.Error("关闭后重新取得了锁或留下了唤起监听")
	}
}
