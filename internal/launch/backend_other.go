//go:build !windows

package launch

import "errors"

type otherBackend struct{}

// NewBackend returns a non-Windows placeholder backend (this app targets
// Windows; the build exists only for tooling portability).
func NewBackend() Backend { return otherBackend{} }

func (otherBackend) AcquireLock(string) (Lock, bool, error) {
	return nil, false, errors.New("当前平台不支持单实例互斥锁")
}
func (otherBackend) SignalWake(string) error { return nil }
func (otherBackend) ListenWake(string, func()) (func(), error) {
	return func() {}, nil
}
func (otherBackend) IsElevated() bool        { return false }
func (otherBackend) ElevationDisabled() bool { return true }
func (otherBackend) RelaunchAsAdmin() error  { return errors.New("当前平台不支持 UAC 提权") }
func (otherBackend) OpenAtLogin() bool       { return false }
func (otherBackend) SetOpenAtLogin(bool) error {
	return errors.New("当前平台不支持登录启动")
}
