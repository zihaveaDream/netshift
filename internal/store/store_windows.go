//go:build windows

package store

import (
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

// 校验期间仅共享读取。Windows 重命名前须释放本次核对打开的句柄。
func openProfileForPublish(path string) (*os.File, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

// renameNoReplace moves src to dst and fails when dst exists: MoveFile
// without MOVEFILE_REPLACE_EXISTING. The archive step uses it so that an
// archive or backup appearing under the chosen name between the check and
// the move is never written over.
func renameNoReplace(src, dst string) error {
	from, err := syscall.UTF16PtrFromString(src)
	if err != nil {
		return err
	}
	to, err := syscall.UTF16PtrFromString(dst)
	if err != nil {
		return err
	}
	return syscall.MoveFile(from, to)
}
