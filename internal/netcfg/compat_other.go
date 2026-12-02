//go:build !windows

package netcfg

// OSVersionInfo reports no version: the compatibility check is a Windows
// concern, kept here so callers compile everywhere.
func OSVersionInfo() (major, minor, build uint32, ok bool) { return 0, 0, 0, false }

// CheckCompatibility never fails outside Windows.
func CheckCompatibility() error { return nil }
