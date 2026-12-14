//go:build windows

package store

import "syscall"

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
