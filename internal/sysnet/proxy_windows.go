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
		Account:       readProxyAccount,
		ReadWinINet:   readWinINetEndpoint,
		WriteWinINet:  writeWinINetEndpoint,
		ReadWinHTTP:   readWinHTTPEndpoint,
		WriteWinHTTP:  writeWinHTTPEndpoint,
		NotifyWinINet: notifyProxyChanged,
	}
}

// DefaultProxyService returns the production proxy service.
func DefaultProxyService() *ProxyService {
	return NewProxyService(defaultProxyBackend())
}

// winINetKeyReader is the registry boundary used by readWinINetEndpoint; it
// is a variable so tests can inject missing/erroring field reads without
// touching the real registry.
type winINetKeyReader interface {
	GetIntegerValue(name string) (uint64, uint32, error)
	GetStringValue(name string) (string, uint32, error)
	Close() error
}

type realWinINetKey struct{ key registry.Key }

func (r realWinINetKey) GetIntegerValue(name string) (uint64, uint32, error) {
	return r.key.GetIntegerValue(name)
}
func (r realWinINetKey) GetStringValue(name string) (string, uint32, error) {
	return r.key.GetStringValue(name)
}
func (r realWinINetKey) Close() error { return r.key.Close() }

var openWinINetKey = func() (winINetKeyReader, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, internetSettingsKey, registry.QUERY_VALUE)
	if err != nil {
		return nil, err
	}
	return realWinINetKey{key: key}, nil
}

func readWinINetEndpoint() (ProxyEndpoint, error) {
	key, err := openWinINetKey()
	if err != nil {
		return ProxyEndpoint{}, fmt.Errorf("读取用户 WinINet 代理设置失败：%w", err)
	}
	defer key.Close()
	var ep ProxyEndpoint
	fieldErr := func(name string, err error) error {
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("读取 WinINet %s 失败：%w", name, err)
	}
	if v, _, err := key.GetIntegerValue("ProxyEnable"); err == nil {
		ep.Enabled = v != 0
	} else if ferr := fieldErr("ProxyEnable", err); ferr != nil {
		return ProxyEndpoint{}, ferr
	}
	if s, _, err := key.GetStringValue("ProxyServer"); err == nil {
		ep.Server = s
	} else if ferr := fieldErr("ProxyServer", err); ferr != nil {
		return ProxyEndpoint{}, ferr
	}
	if o, _, err := key.GetStringValue("ProxyOverride"); err == nil {
		ep.Override = o
	} else if ferr := fieldErr("ProxyOverride", err); ferr != nil {
		return ProxyEndpoint{}, ferr
	}
	if p, _, err := key.GetStringValue("AutoConfigURL"); err == nil {
		ep.PAC = p
	} else if ferr := fieldErr("AutoConfigURL", err); ferr != nil {
		return ProxyEndpoint{}, ferr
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

func notifyProxyChanged() error {
	wininet := windows.NewLazySystemDLL("wininet.dll")
	proc := wininet.NewProc("InternetSetOptionW")
	if err := proc.Find(); err != nil {
		return fmt.Errorf("wininet.dll InternetSetOptionW 不可用：%w", err)
	}
	const (
		internetOptionRefresh         = 37
		internetOptionSettingsChanged = 39
	)
	r1, _, callErr := proc.Call(0, internetOptionSettingsChanged, 0, 0)
	if r1 == 0 {
		if callErr != nil && callErr != syscall.Errno(0) {
			return fmt.Errorf("InternetSetOptionW(SettingsChanged) 失败：%w", callErr)
		}
		return errors.New("InternetSetOptionW(SettingsChanged) 返回失败")
	}
	r2, _, callErr2 := proc.Call(0, internetOptionRefresh, 0, 0)
	if r2 == 0 {
		if callErr2 != nil && callErr2 != syscall.Errno(0) {
			return fmt.Errorf("InternetSetOptionW(Refresh) 失败：%w", callErr2)
		}
		return errors.New("InternetSetOptionW(Refresh) 返回失败")
	}
	return nil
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
	if err := writeWinINetEndpoint(ep); err != nil {
		return err
	}
	if err := notifyProxyChanged(); err != nil {
		return fmt.Errorf("代理已写入，但系统通知失败：%w", err)
	}
	return nil
}
