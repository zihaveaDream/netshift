//go:build windows

package netcfg

import "golang.org/x/sys/windows"

// OSVersionInfo returns the real operating system version through
// ntdll!RtlGetVersion, which the compatibility shim does not rewrite the way
// it does GetVersionEx. ok is always true on Windows.
func OSVersionInfo() (major, minor, build uint32, ok bool) {
	info := windows.RtlGetVersion()
	return info.MajorVersion, info.MinorVersion, info.BuildNumber, true
}

// CheckCompatibility reports why the app cannot run on this system, or nil
// when it can: the Windows build must be at least MinWin10Build and the
// system libraries the UI renders with must load, from the system directory
// only.
func CheckCompatibility() error {
	major, minor, build, _ := OSVersionInfo()
	if err := checkOSVersion(major, minor, build); err != nil {
		return err
	}
	return checkSystemDLLs(func(name string) error { return windows.NewLazySystemDLL(name).Load() })
}
