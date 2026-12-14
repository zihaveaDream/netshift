//go:build windows

// Package sysnet manages Windows system proxy settings (per-user WinINet
// HKCU Internet Settings + WinHTTP default proxy) and structured editing of
// the system hosts file.
package sysnet

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const internetSettingsKey = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`

// defaultProxyBackend wires the production Windows boundaries: WinINet in
// HKCU (current user), WinHTTP via winhttp.dll (machine-wide) and the
// current token/session account. Nothing here is called by tests unless they
// inject a different backend or explicitly exercise a fake.
func defaultProxyBackend() ProxyBackend {
	return ProxyBackend{
		Account:      readProxyAccount,
		ReadWinINet:  readWinINetEndpoint,
		WriteWinINet: writeWinINetEndpoint,
		ReadWinHTTP:  readWinHTTPEndpoint,
		WriteWinHTTP: writeWinHTTPEndpoint,
	}
}

// DefaultProxyService returns the production proxy service.
func DefaultProxyService() *ProxyService {
	return NewProxyService(defaultProxyBackend())
}

func readWinINetEndpoint() (ProxyEndpoint, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, internetSettingsKey, registry.QUERY_VALUE)
	if err != nil {
		return ProxyEndpoint{}, fmt.Errorf("读取用户 WinINet 代理设置失败：%w", err)
	}
	defer key.Close()
	var ep ProxyEndpoint
	if v, _, err := key.GetIntegerValue("ProxyEnable"); err == nil {
		ep.Enabled = v != 0
	}
	if s, _, err := key.GetStringValue("ProxyServer"); err == nil {
		ep.Server = s
	}
	if o, _, err := key.GetStringValue("ProxyOverride"); err == nil {
		ep.Override = o
	}
	if p, _, err := key.GetStringValue("AutoConfigURL"); err == nil {
		ep.PAC = p
	}
	return NormalizeEndpoint(ep), nil
}

func writeWinINetEndpoint(ep ProxyEndpoint) error {
	ep = NormalizeEndpoint(ep)
	key, _, err := registry.CreateKey(registry.CURRENT_USER, internetSettingsKey, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("打开用户 WinINet 注册表项失败：%w", err)
	}
	defer key.Close()
	val := uint32(0)
	if ep.Enabled {
		val = 1
	}
	if err := key.SetDWordValue("ProxyEnable", val); err != nil {
		return fmt.Errorf("写入 ProxyEnable 失败：%w", err)
	}
	if err := setOrDeleteString(key, "ProxyServer", ep.Server); err != nil {
		return fmt.Errorf("写入 ProxyServer 失败：%w", err)
	}
	if err := setOrDeleteString(key, "ProxyOverride", ep.Override); err != nil {
		return fmt.Errorf("写入 ProxyOverride 失败：%w", err)
	}
	if err := setOrDeleteString(key, "AutoConfigURL", ep.PAC); err != nil {
		return fmt.Errorf("写入 AutoConfigURL（PAC 配置文本）失败：%w", err)
	}
	notifyProxyChanged()
	return nil
}

func setOrDeleteString(key registry.Key, name, value string) error {
	if value == "" {
		err := key.DeleteValue(name)
		if err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return nil
	}
	return key.SetStringValue(name, value)
}

func notifyProxyChanged() {
	wininet := windows.NewLazySystemDLL("wininet.dll")
	proc := wininet.NewProc("InternetSetOptionW")
	if proc.Find() != nil {
		return
	}
	const (
		internetOptionRefresh         = 37
		internetOptionSettingsChanged = 39
	)
	_, _, _ = proc.Call(0, internetOptionSettingsChanged, 0, 0)
	_, _, _ = proc.Call(0, internetOptionRefresh, 0, 0)
}

// WinHTTP default proxy API structures and calls (winhttp.dll). Only the
// machine-wide default proxy configuration is read/written; no request,
// PAC download or auto-proxy script evaluation is performed.
type winHTTPProxyInfo struct {
	AccessType  uint32
	Proxy       *uint16
	ProxyBypass *uint16
}

const (
	winHTTPAccessTypeNoProxy    = 1
	winHTTPAccessTypeNamedProxy = 3
)

var (
	modWinhttp            = windows.NewLazySystemDLL("winhttp.dll")
	procWinHTTPGetDefault = modWinhttp.NewProc("WinHttpGetDefaultProxyConfiguration")
	procWinHTTPSetDefault = modWinhttp.NewProc("WinHttpSetDefaultProxyConfiguration")
	procKernelGlobalFree  = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalFree")
)

func readWinHTTPEndpoint() (ProxyEndpoint, error) {
	if err := modWinhttp.Load(); err != nil {
		return ProxyEndpoint{}, fmt.Errorf("系统没有 WinHTTP API：%w", err)
	}
	if err := procWinHTTPGetDefault.Find(); err != nil {
		return ProxyEndpoint{}, fmt.Errorf("WinHTTP 读取接口不可用：%w", err)
	}
	var info winHTTPProxyInfo
	r1, _, lastErr := procWinHTTPGetDefault.Call(uintptr(unsafe.Pointer(&info)))
	if r1 == 0 {
		if lastErr == nil || lastErr == syscall.Errno(0) {
			return ProxyEndpoint{}, errors.New("WinHttpGetDefaultProxyConfiguration 失败")
		}
		return ProxyEndpoint{}, fmt.Errorf("读取 WinHTTP 默认代理失败：%w", lastErr)
	}
	defer func() {
		if info.Proxy != nil {
			_, _, _ = procKernelGlobalFree.Call(uintptr(unsafe.Pointer(info.Proxy)))
		}
		if info.ProxyBypass != nil {
			_, _, _ = procKernelGlobalFree.Call(uintptr(unsafe.Pointer(info.ProxyBypass)))
		}
	}()
	var ep ProxyEndpoint
	if info.AccessType == winHTTPAccessTypeNamedProxy {
		ep.Enabled = true
		if info.Proxy != nil {
			ep.Server = windows.UTF16PtrToString(info.Proxy)
		}
		if info.ProxyBypass != nil {
			ep.Override = windows.UTF16PtrToString(info.ProxyBypass)
		}
	}
	return normalizeWinHTTPEndpoint(ep), nil
}

func writeWinHTTPEndpoint(ep ProxyEndpoint) error {
	if err := modWinhttp.Load(); err != nil {
		return fmt.Errorf("系统没有 WinHTTP API：%w", err)
	}
	if err := procWinHTTPSetDefault.Find(); err != nil {
		return fmt.Errorf("WinHTTP 写入接口不可用：%w", err)
	}
	ep = normalizeWinHTTPEndpoint(ep)
	var info winHTTPProxyInfo
	if ep.Enabled {
		info.AccessType = winHTTPAccessTypeNamedProxy
		srv, err := windows.UTF16PtrFromString(ep.Server)
		if err != nil {
			return err
		}
		info.Proxy = srv
		if ep.Override != "" {
			bypass, err := windows.UTF16PtrFromString(ep.Override)
			if err != nil {
				return err
			}
			info.ProxyBypass = bypass
		}
	} else {
		info.AccessType = winHTTPAccessTypeNoProxy
	}
	r1, _, lastErr := procWinHTTPSetDefault.Call(uintptr(unsafe.Pointer(&info)))
	if r1 == 0 {
		if lastErr == nil || lastErr == syscall.Errno(0) {
			return errors.New("WinHttpSetDefaultProxyConfiguration 失败")
		}
		return fmt.Errorf("写入 WinHTTP 默认代理失败：%w", lastErr)
	}
	return nil
}

// readProxyAccount reader detects the current process account, elevation and
// interactive logon session through token/WTS APIs. No external process is
// used and no profile or credential is read.
func readProxyAccount() ProxyAccount {
	var acc ProxyAccount
	token := windows.GetCurrentProcessToken()
	user, err := token.GetTokenUser()
	if err != nil || user == nil || user.User.Sid == nil {
		return acc
	}
	acc.SID = user.User.Sid.String()
	acc.Elevated = token.IsElevated()
	if name, domain, _, lerr := user.User.Sid.LookupAccount(""); lerr == nil && name != "" {
		if domain != "" {
			acc.User = domain + "\\" + name
		} else {
			acc.User = name
		}
	} else {
		acc.User = acc.SID
	}
	acc.Known = true
	// Interactive logon session user via WTS (current session only).
	if interactive, ok := readInteractiveSessionUser(); ok {
		acc.InteractiveKnown = true
		acc.InteractiveUser = interactive
	}
	return acc
}

func readInteractiveSessionUser() (string, bool) {
	var sid uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &sid); err != nil {
		return "", false
	}
	wts := windows.NewLazySystemDLL("wtsapi32.dll")
	query := wts.NewProc("WTSQuerySessionInformationW")
	free := wts.NewProc("WTSFreeMemory")
	if query.Find() != nil || free.Find() != nil {
		return "", false
	}
	readStr := func(infoClass uint32) string {
		var buf *uint16
		var n uint32
		r1, _, _ := query.Call(0, uintptr(sid), uintptr(infoClass), uintptr(unsafe.Pointer(&buf)), uintptr(unsafe.Pointer(&n)))
		if r1 == 0 || buf == nil {
			return ""
		}
		defer free.Call(uintptr(unsafe.Pointer(buf)))
		return windows.UTF16PtrToString(buf)
	}
	user := strings.TrimSpace(readStr(5)) // WTSUserName
	if user == "" {
		return "", false
	}
	domain := strings.TrimSpace(readStr(7)) // WTSDomainName
	if domain != "" {
		return domain + "\\" + user, true
	}
	return user, true
}

// GetProxy and SetProxy keep the older WinINet-only entry points for callers
// that still use them; new code uses ProxyService.
func GetProxy() (ProxyConfig, error) {
	ep, err := readWinINetEndpoint()
	if err != nil {
		return ProxyConfig{}, err
	}
	return ProxyEndpointConfig(ep, ProxyScopeUser), nil
}

func SetProxy(cfg ProxyConfig) error {
	ep := cfg.Endpoint()
	if err := ValidateProxyConfig(ProxyConfig{Enabled: ep.Enabled, Server: ep.Server, Override: ep.Override, PAC: ep.PAC, Scope: ProxyScopeUser}); err != nil {
		return err
	}
	return writeWinINetEndpoint(ep)
}
