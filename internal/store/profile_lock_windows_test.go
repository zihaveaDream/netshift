//go:build windows

package store

import (
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"netshift/internal/model"
)

func TestProfileSaveTransientLock(t *testing.T) {
	for _, change := range []bool{false, true} {
		s := New(t.TempDir())
		p := []model.Profile{transferTestProfile("office", "192.0.2.1", "255.255.255.0", "192.0.2.254")}
		if err := s.Save(p); err != nil {
			t.Fatal(err)
		}
		_, rev, err := s.ReadImportLibrary()
		if err != nil {
			t.Fatal(err)
		}
		path, err := windows.UTF16PtrFromString(s.profilePath())
		if err != nil {
			t.Fatal(err)
		}
		// 分别模拟持有只读句柄和持有写入句柄的编辑器；两者都暂时阻止替换。
		access := uint32(windows.GENERIC_READ)
		if change {
			access |= windows.GENERIC_WRITE
		}
		held, err := windows.CreateFile(path, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
		if err != nil {
			t.Fatal(err)
		}
		released := make(chan error, 1)
		go func() {
			time.Sleep(22 * time.Millisecond)
			var writeErr error
			if change {
				writeErr = os.WriteFile(s.profilePath(), []byte("; external"), 0600)
			}
			if err := windows.CloseHandle(held); writeErr == nil {
				writeErr = err
			}
			released <- writeErr
		}()
		p[0].Name = "changed"
		err = s.SaveIfRevision(p, &rev)
		if closeErr := <-released; closeErr != nil {
			t.Fatal(closeErr)
		}
		if change {
			raw, readErr := os.ReadFile(s.profilePath())
			if err == nil || readErr != nil || string(raw) != "; external" {
				t.Fatalf("重试覆盖外部更改：%v %v %q", err, readErr, raw)
			}
		} else if err != nil {
			t.Errorf("短暂占用后保存失败：%v", err)
		}
	}
}
