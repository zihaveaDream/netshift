package store

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"netshift/internal/model"
)

func TestTransferPortableAppearanceAndLeaseIdentity(t *testing.T) {
	s := New(t.TempDir())
	if err := os.WriteFile(s.SettingsPath(), []byte(`{"version":2,"appearance":{"theme":"dark"},"data_location":{"request":"machine-only"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	h := model.NewDHCPHistory()
	const mac = "02-00-00-00-00-FA"
	h.Entries = []model.DHCPHistoryEntry{{At: time.Now(), Adapter: "fixture", IP: "192.0.2.3", Mask: "255.255.255.0", MAC: mac}}
	if err := s.SaveDHCPHistory(h); err != nil {
		t.Fatal(err)
	}
	for _, include := range []bool{false, true} {
		data, _, err := s.BuildBackup(BackupExportOptions{IncludePreferences: true, IncludeDHCPHistory: true, IncludeIdentity: include})
		if err != nil {
			t.Fatal(err)
		}
		_, payload, err := DecodeBackup(data)
		if err != nil || payload.Appearance == nil || payload.Appearance.Theme != "dark" || bytes.Contains(data, []byte("machine-only")) {
			t.Fatalf("设置归档错误：%v", err)
		}
		if bytes.Contains(data, []byte(mac)) != include {
			t.Errorf("MAC 身份开关错误：%v", include)
		}
	}
}

func TestTransferGuardProtectedFilesAndLateChange(t *testing.T) {
	s := New(t.TempDir())
	p := []model.Profile{transferTestProfile("A", "192.0.2.1", "255.255.255.0", "192.0.2.254")}
	if err := s.Save(p); err != nil {
		t.Fatal(err)
	}
	data, _, err := s.BuildBackup(BackupExportOptions{Profiles: p})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ip.dat.bak-import-previous", "settings.json.tmp", filepath.Join("backups", "before-migration", "ip.dat")} {
		if err := s.WriteBackupFile(filepath.Join(s.Dir, name), data, true); err == nil {
			t.Errorf("未保护 %s", name)
		}
	}
	_, rev, err := s.ReadImportLibrary()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.profilePath(), []byte("; independent edit"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveIfRevision(p, &rev); err == nil {
		t.Fatal("确认后发生的外部更新未阻断导入")
	}
	if raw, err := os.ReadFile(s.profilePath()); err != nil || string(raw) != "; independent edit" {
		t.Fatal("外部更新被覆盖")
	}
}
