//go:build windows

package store

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func locationSample(t *testing.T, dir, name string, raw []byte) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestDataLocationSelection(t *testing.T) {
	local := t.TempDir()
	exe := t.TempDir()
	want := filepath.Join(local, "NetShift")
	resolve := func(install, dir string) {
		t.Helper()
		loc, err := ResolveLocation(exe, local, install)
		if err != nil || loc.Dir != dir {
			t.Fatalf("安装目录 %q：%+v %v", install, loc, err)
		}
	}
	resolve("", exe)
	resolve(t.TempDir(), exe)
	resolve(exe, want)
	locationSample(t, exe, ProfileFile, []byte("legacy"))
	resolve(exe, exe)
	if _, err := os.Stat(want); !os.IsNotExist(err) {
		t.Fatal("仅选择目录时写入了文件")
	}
	exe = filepath.Join(t.TempDir(), "Programs", "netshift")
	locationSample(t, exe, "Uninstall.exe", []byte("fixture"))
	locationSample(t, exe, ProfileFile, []byte("another user's data"))
	resolve("", want)
}

func TestDataLocationMigrationBackupAndResume(t *testing.T) {
	exe, local := t.TempDir(), t.TempDir()
	files := map[string][]byte{
		ProfileFile:         []byte("旧格式数据\r\n"),
		LogFile:             {0xff, 0xfe, 0x61, 0},
		DHCPHistoryFile:     []byte(`{"schema":2}`),
		"environments.json": []byte(`{"version":1}`),
		"settings.json":     []byte(`{"version":2,"other":{"keep":true}}`),
		filepath.Join(SnapshotsDir, "NIC-1.json"):    []byte("sample"),
		filepath.Join(IPv6RestoreDir, "sample.json"): []byte("sample-v6"),
		FirewallTagsFile:     []byte(`{"tags":[]}`),
		FirewallEvidenceFile: []byte(`{"records":[]}`),
		filepath.Join(FirewallSnapshotsDir, "manual-1.json"): []byte(`{"id":"manual-1"}`),
	}
	for name, data := range files {
		locationSample(t, exe, name, data)
	}
	locationSample(t, exe, "other.txt", []byte("not app data"))
	l, err := ResolveLocation(exe, local, exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.ScheduleMigration(true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(l.UserDir); !os.IsNotExist(err) {
		t.Fatal("未等重启就切换目录")
	}
	// 模拟退出前最后一次写入。
	files[LogFile] = append(files[LogFile], 0x62, 0)
	locationSample(t, exe, LogFile, files[LogFile])
	files[SettingsFile], err = os.ReadFile(filepath.Join(exe, SettingsFile))
	if err != nil || !bytes.Contains(files[SettingsFile], []byte("other")) {
		t.Fatal("计划覆盖了其他偏好")
	}
	got, err := ResolveLocation(exe, local, exe)
	if err != nil || got.Dir != l.UserDir || !got.Migrated || got.Pending {
		t.Fatalf("切换：%+v %v", got, err)
	}
	for name, data := range files {
		for _, dir := range []string{exe, l.UserDir, filepath.Join(l.UserDir, "backups", "before-migration")} {
			raw, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil || !bytes.Equal(raw, data) {
				t.Fatalf("%s/%s 不一致：%v", dir, name, err)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(l.UserDir, "other.txt")); !os.IsNotExist(err) {
		t.Fatal("额外复制了无关文件")
	}
	locationSample(t, l.UserDir, ProfileFile, []byte("updated"))
	next, err := ResolveLocation(exe, local, exe)
	if err != nil || next.Dir != l.UserDir || next.Migrated {
		t.Fatalf("重复迁移：%+v %v", next, err)
	}
	if data, err := os.ReadFile(filepath.Join(l.UserDir, ProfileFile)); err != nil || string(data) != "updated" {
		t.Fatal("覆盖了迁移后的新数据")
	}
	other, err := ResolveLocation(exe, t.TempDir(), "")
	if err != nil || other.Migrated || other.Dir != exe {
		t.Fatal("另一账户执行了迁移指令")
	}
}

func TestDataLocationRefuseOverwriteAndCancel(t *testing.T) {
	exe, local := t.TempDir(), t.TempDir()
	locationSample(t, exe, ProfileFile, []byte("old"))
	l, err := ResolveLocation(exe, local, exe)
	if err != nil {
		t.Fatal(err)
	}
	if err = l.ScheduleMigration(true); err != nil {
		t.Fatal(err)
	}
	locationSample(t, l.UserDir, ProfileFile, []byte("current"))
	got, err := ResolveLocation(exe, local, exe)
	if err == nil || !got.Pending || got.Dir != exe {
		t.Fatalf("目标冲突未阻止：%+v %v", got, err)
	}
	if data, err := os.ReadFile(filepath.Join(l.UserDir, ProfileFile)); err != nil || string(data) != "current" {
		t.Fatal("目标被覆盖")
	}
	if err = got.ScheduleMigration(false); err != nil {
		t.Fatal(err)
	}
	got, err = ResolveLocation(exe, local, exe)
	if err != nil || got.Pending || got.Dir != exe {
		t.Fatal("取消失败")
	}
	if err = got.ScheduleMigration(true); err == nil {
		t.Fatal("目标存在仍然安排了迁移")
	}
}

func TestDataLocationReadFailureDoesNotPublish(t *testing.T) {
	exe, local := t.TempDir(), t.TempDir()
	locationSample(t, exe, ProfileFile, []byte("old"))
	l, err := ResolveLocation(exe, local, exe)
	if err != nil {
		t.Fatal(err)
	}
	if err = l.ScheduleMigration(true); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(filepath.Join(exe, LogFile), 0700); err != nil {
		t.Fatal(err)
	}
	got, err := ResolveLocation(exe, local, exe)
	if err == nil || got.Dir != exe {
		t.Fatalf("失败仍切换：%+v %v", got, err)
	}
	if _, err := os.Stat(l.UserDir); !os.IsNotExist(err) {
		t.Fatal("迁移失败后发布了目标")
	}
}
