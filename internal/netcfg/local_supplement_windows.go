//go:build windows

package netcfg

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Independent read-only local-interface reads for E2's optional matching.
// Only the selected adapter's own information is returned: GetAdaptersAddresses
// is used solely to locate that adapter's DnsSuffix, and WlanQueryInterface
// asks wlanapi.dll for the current connection of that interface GUID. Nothing
// here enumerates or scans nearby Wi-Fi networks, requests location permission
// or starts an external process.

const (
	localGAASkipUnicast   = 0x01
	localGAASkipAnycast   = 0x02
	localGAASkipMulticast = 0x04
	localGAASkipDNSServer = 0x08
)

const (
	wlanClientVersion           = 2
	wlanIntfOpcodeCurrentConn   = 7
	wlanInterfaceStateConnected = 1
	wlanMaxSSIDLength           = 32
	wlanConnectionInfoMinBytes  = 604
	errnoLocalWlanInvalidState  = syscall.Errno(5023)
)

var (
	modWlanapi             = windows.NewLazySystemDLL("wlanapi.dll")
	procWlanOpenHandle     = modWlanapi.NewProc("WlanOpenHandle")
	procWlanQueryInterface = modWlanapi.NewProc("WlanQueryInterface")
	procWlanCloseHandle    = modWlanapi.NewProc("WlanCloseHandle")
	procWlanFreeMemory     = modWlanapi.NewProc("WlanFreeMemory")
)

// wlanDot11SSID, wlanAssociationAttributes, wlanSecurityAttributes and
// wlanConnectionAttributes mirror the WLAN API structures in wlanapi.h. All
// fields are 4-byte aligned; the sizes are asserted in the package tests.
type wlanDot11SSID struct {
	Length uint32
	SSID   [wlanMaxSSIDLength]byte
}

type wlanAssociationAttributes struct {
	Dot11SSID         wlanDot11SSID
	Dot11BssType      uint32
	Dot11Bssid        [6]byte
	Dot11PhyType      uint32
	Dot11PhyIndex     uint32
	WlanSignalQuality uint32
	RxRate            uint32
	TxRate            uint32
}

type wlanSecurityAttributes struct {
	SecurityEnabled int32
	OneXEnabled     int32
	AuthAlgorithm   uint32
	CipherAlgorithm uint32
}

type wlanConnectionAttributes struct {
	IsState                   uint32
	WlanConnectionMode        uint32
	ProfileName               [256]uint16
	WlanAssociationAttributes wlanAssociationAttributes
	WlanSecurityAttributes    wlanSecurityAttributes
}

func localErrorCode(err error) string {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return fmt.Sprintf("（错误码 %d）", uint32(errno))
	}
	return ""
}

func classifyLocalOSError(err error, noun string) LocalReadResult {
	switch {
	case errors.Is(err, windows.ERROR_ACCESS_DENIED):
		return LocalReadResult{Status: LocalReadDenied, Detail: "系统拒绝访问（本程序不会主动请求位置权限）"}
	case errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE), errors.Is(err, windows.ERROR_SERVICE_DISABLED):
		return LocalReadResult{Status: LocalReadUnavailable, Detail: "相关系统服务未运行或已禁用"}
	case errors.Is(err, windows.ERROR_NOT_SUPPORTED):
		return LocalReadResult{Status: LocalReadUnsupported, Detail: "当前系统不支持读取" + noun}
	}
	return LocalReadResult{Status: LocalReadFailed, Detail: "读取" + noun + "失败" + localErrorCode(err)}
}

func classifyLocalWlanError(err error, call string) LocalReadResult {
	switch {
	case errors.Is(err, windows.ERROR_ACCESS_DENIED):
		return LocalReadResult{Status: LocalReadDenied, Detail: "系统拒绝访问当前 Wi-Fi 连接信息（本程序不会主动请求位置权限）"}
	case errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE), errors.Is(err, windows.ERROR_SERVICE_DISABLED):
		return LocalReadResult{Status: LocalReadUnavailable, Detail: "WLAN 服务未运行或已禁用"}
	case errors.Is(err, windows.ERROR_NOT_SUPPORTED):
		return LocalReadResult{Status: LocalReadUnsupported, Detail: "当前系统不支持读取当前 Wi-Fi 连接"}
	case errors.Is(err, errnoLocalWlanInvalidState):
		return LocalReadResult{Status: LocalReadNotConnected, Detail: "所选 Wi-Fi 接口当前未连接"}
	case errors.Is(err, windows.ERROR_INVALID_PARAMETER), errors.Is(err, windows.ERROR_NOT_FOUND):
		return LocalReadResult{Status: LocalReadUnavailable, Detail: "所选接口不是 Wi-Fi 网卡或当前不可查询"}
	}
	return LocalReadResult{Status: LocalReadFailed, Detail: call + " 失败" + localErrorCode(err)}
}

// readLocalDNSSuffixPlatform reads the connection-specific DNS suffix of the
// one local adapter matching key. It returns NotConnected when that adapter is
// down and Empty when it is up without a suffix.
func readLocalDNSSuffixPlatform(key string) LocalReadResult {
	if key == "" {
		return LocalReadResult{Status: LocalReadUnavailable, Detail: "所选网卡缺少 GUID"}
	}
	size := uint32(16 * 1024)
	for attempt := 0; attempt < 5; attempt++ {
		raw := make([]byte, size)
		buf := (*windows.IpAdapterAddresses)(unsafe.Pointer(&raw[0]))
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC,
			localGAASkipUnicast|localGAASkipAnycast|localGAASkipMulticast|localGAASkipDNSServer,
			0, buf, &size)
		if err == windows.ERROR_BUFFER_OVERFLOW {
			continue
		}
		if err != nil {
			if errors.Is(err, windows.ERROR_NO_DATA) {
				return LocalReadResult{Status: LocalReadUnavailable, Detail: "未找到所选本地接口"}
			}
			return classifyLocalOSError(err, "本机接口 DNS 后缀")
		}
		for p := buf; p != nil; p = p.Next {
			if NormalizeLocalGUID(windows.BytePtrToString(p.AdapterName)) != key {
				continue
			}
			if p.OperStatus != windows.IfOperStatusUp {
				return LocalReadResult{Status: LocalReadNotConnected, Detail: "所选接口当前未连接"}
			}
			suffix := ""
			if p.DnsSuffix != nil {
				suffix = windows.UTF16PtrToString(p.DnsSuffix)
			}
			if strings.TrimSpace(suffix) == "" {
				for s := p.FirstDnsSuffix; s != nil; s = s.Next {
					if v := windows.UTF16PtrToString(&s.String[0]); strings.TrimSpace(v) != "" {
						suffix = v
						break
					}
				}
			}
			return LocalReadResult{Value: suffix, Status: LocalReadOK}
		}
		return LocalReadResult{Status: LocalReadUnavailable, Detail: "未找到所选本地接口"}
	}
	return LocalReadResult{Status: LocalReadFailed, Detail: "读取本机接口 DNS 后缀失败（缓冲区不足）"}
}

// readLocalWiFiNamePlatform asks WlanQueryInterface for the current
// connection of the one interface GUID. It does not enumerate interfaces,
// call WlanScan or request available networks.
func readLocalWiFiNamePlatform(key string) LocalReadResult {
	if key == "" {
		return LocalReadResult{Status: LocalReadUnavailable, Detail: "所选网卡缺少 GUID"}
	}
	if err := modWlanapi.Load(); err != nil {
		return LocalReadResult{Status: LocalReadUnsupported, Detail: "系统没有 WLAN API（wlanapi.dll）"}
	}
	guid, err := windows.GUIDFromString("{" + key + "}")
	if err != nil {
		return LocalReadResult{Status: LocalReadUnavailable, Detail: "网卡 GUID 格式无效"}
	}
	var negotiated uint32
	var handle uintptr
	r1, _, _ := procWlanOpenHandle.Call(
		uintptr(wlanClientVersion), 0,
		uintptr(unsafe.Pointer(&negotiated)), uintptr(unsafe.Pointer(&handle)))
	if r1 != 0 {
		return classifyLocalWlanError(syscall.Errno(r1), "WlanOpenHandle")
	}
	defer procWlanCloseHandle.Call(handle, 0)

	var dataSize uint32
	var dataPtr unsafe.Pointer
	r1, _, _ = procWlanQueryInterface.Call(
		handle,
		uintptr(unsafe.Pointer(&guid)),
		uintptr(wlanIntfOpcodeCurrentConn),
		0,
		uintptr(unsafe.Pointer(&dataSize)),
		uintptr(unsafe.Pointer(&dataPtr)),
		0)
	if r1 != 0 {
		return classifyLocalWlanError(syscall.Errno(r1), "WlanQueryInterface")
	}
	if dataPtr == nil {
		return LocalReadResult{Status: LocalReadFailed, Detail: "WLAN API 未返回连接信息"}
	}
	defer procWlanFreeMemory.Call(uintptr(dataPtr))
	if dataSize < wlanConnectionInfoMinBytes || dataSize < uint32(unsafe.Sizeof(wlanConnectionAttributes{})) {
		return LocalReadResult{Status: LocalReadFailed, Detail: "WLAN API 返回的连接信息不完整"}
	}
	attrs := (*wlanConnectionAttributes)(dataPtr)
	if attrs.IsState != wlanInterfaceStateConnected {
		return LocalReadResult{Status: LocalReadNotConnected, Detail: "所选 Wi-Fi 接口当前未连接"}
	}
	n := int(attrs.WlanAssociationAttributes.Dot11SSID.Length)
	if n <= 0 {
		return LocalReadResult{Status: LocalReadEmpty, Detail: "未连接到 Wi-Fi 网络"}
	}
	if n > wlanMaxSSIDLength {
		n = wlanMaxSSIDLength
	}
	name := string(attrs.WlanAssociationAttributes.Dot11SSID.SSID[:n])
	if strings.TrimSpace(name) == "" {
		return LocalReadResult{Status: LocalReadEmpty, Detail: "未连接到 Wi-Fi 网络"}
	}
	return LocalReadResult{Value: name, Status: LocalReadOK}
}
