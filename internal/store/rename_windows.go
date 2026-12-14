//go:build windows

package store

import (
	"errors"

	"golang.org/x/sys/windows"
)

// transientRenameError reports whether a rename failed because another
// process holds one of the files for a moment: an antivirus scanning the
// fresh temporary file, the search indexer, a backup tool. Such a failure
// goes away by itself, so the rename is worth another try.
func transientRenameError(err error) bool {
	var errno windows.Errno
	if !errors.As(err, &errno) {
		return false
	}
	switch errno {
	case windows.ERROR_ACCESS_DENIED, windows.ERROR_SHARING_VIOLATION, windows.ERROR_LOCK_VIOLATION:
		return true
	}
	return false
}
