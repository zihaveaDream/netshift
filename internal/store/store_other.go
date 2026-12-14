//go:build !windows

package store

import "os"

func openProfileForPublish(path string) (*os.File, error) { return os.Open(path) }

// renameNoReplace moves src to dst and fails when dst exists: a hard link
// taken under the new name — which the file system refuses when that name
// is taken — and then the old name removed. Windows has MoveFile for this
// (store_windows.go); the app ships for Windows only, this keeps the
// package building elsewhere.
func renameNoReplace(src, dst string) error {
	if err := os.Link(src, dst); err != nil {
		return err
	}
	return os.Remove(src)
}
