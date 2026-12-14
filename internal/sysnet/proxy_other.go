//go:build !windows

package sysnet

import "errors"

func defaultProxyBackend() ProxyBackend {
	unavailable := func() (ProxyEndpoint, error) {
		return ProxyEndpoint{}, errors.New("仅 Windows 支持系统代理读写")
	}
	writeUnavailable := func(ProxyEndpoint) error { return errors.New("仅 Windows 支持系统代理读写") }
	return ProxyBackend{
		Account:       func() ProxyAccount { return ProxyAccount{} },
		ReadWinINet:   unavailable,
		WriteWinINet:  writeUnavailable,
		ReadWinHTTP:   unavailable,
		WriteWinHTTP:  writeUnavailable,
		NotifyWinINet: func() error { return nil },
	}
}

// DefaultProxyService returns a service that reports the platform
// unavailable instead of touching any system setting.
func DefaultProxyService() *ProxyService {
	return NewProxyService(defaultProxyBackend())
}

// GetProxy and SetProxy keep the old WinINet entry points on other
// platforms, reporting the platform unavailable.
func GetProxy() (ProxyConfig, error) {
	return ProxyConfig{}, errors.New("仅 Windows 支持系统代理读写")
}

func SetProxy(cfg ProxyConfig) error {
	return errors.New("仅 Windows 支持系统代理读写")
}
