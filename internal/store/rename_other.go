//go:build !windows

package store

// transientRenameError: other systems do not refuse a rename because a file
// is open, so nothing is retried.
func transientRenameError(error) bool { return false }
