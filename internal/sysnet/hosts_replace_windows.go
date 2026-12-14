//go:build windows

package sysnet

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procReplaceFileW = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReplaceFileW")

// hostsReplaceFile is the native replace boundary; tests replace it to inject
// ACL-merge failures and assert flags stay 0 (REPLACEFILE_IGNORE_MERGE_ERRORS
// is never set).
var hostsReplaceFile = func(replaced, replacement string, flags uint32) error {
	replacedPtr, err := windows.UTF16PtrFromString(replaced)
	if err != nil {
		return err
	}
	replacementPtr, err := windows.UTF16PtrFromString(replacement)
	if err != nil {
		return err
	}
	r1, _, lastErr := procReplaceFileW.Call(
		uintptr(unsafe.Pointer(replacedPtr)),
		uintptr(unsafe.Pointer(replacementPtr)),
		0,
		uintptr(flags),
		0,
		0,
	)
	if r1 == 0 {
		if lastErr != nil && lastErr != windows.ERROR_SUCCESS {
			return fmt.Errorf("ReplaceFileW 失败（flags=%d）：%w", flags, lastErr)
		}
		return fmt.Errorf("ReplaceFileW 失败（flags=%d）", flags)
	}
	return nil
}

// hostsMoveFileExclusive moves a new file into place without replacing an
// existing destination (MoveFileEx without MOVEFILE_REPLACE_EXISTING).
var hostsMoveFileExclusive = func(from, to string) error {
	fromPtr, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	toPtr, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(fromPtr, toPtr, 0)
}

// publishHostsTemp publishes the verified temp file while preserving an
// existing target's native permissions/attributes via ReplaceFileW with
// flags=0 (ACL merge errors are reported, never ignored). A missing target is
// created with an exclusive move so an appearing target is never overwritten.
func publishHostsTemp(tmp, path string, existed bool, perm os.FileMode) error {
	if existed {
		return hostsReplaceFile(path, tmp, 0)
	}
	if err := os.Chmod(tmp, perm); err != nil {
		return fmt.Errorf("设置新 hosts 文件权限失败：%w", err)
	}
	if err := hostsMoveFileExclusive(tmp, path); err != nil {
		return fmt.Errorf("独占创建 hosts 文件失败：%w", err)
	}
	return nil
}
