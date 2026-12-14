package netcfg

import "strings"

// LocalReadStatus is the outcome of one optional read of the selected local
// interface's information. It distinguishes a value that was read from a
// refusal, an unavailable source, an unconnected interface or a failure so
// the UI can label each one clearly instead of showing an empty value.
type LocalReadStatus string

const (
	LocalReadNotRead      LocalReadStatus = ""              // not requested (option off)
	LocalReadOK           LocalReadStatus = "ok"            // value read
	LocalReadEmpty        LocalReadStatus = "empty"         // read succeeded, nothing configured
	LocalReadDenied       LocalReadStatus = "denied"        // system refused access
	LocalReadUnavailable  LocalReadStatus = "unavailable"   // interface/service/source unavailable
	LocalReadNotConnected LocalReadStatus = "not_connected" // selected interface is not connected
	LocalReadUnsupported  LocalReadStatus = "unsupported"   // this platform/system has no such API
	LocalReadFailed       LocalReadStatus = "failed"        // read failed
)

// LocalReadResult is one optional local-interface reading. Value is empty
// unless Status is LocalReadOK; Detail is a sanitized reason that never
// contains the read value or another sensitive field.
type LocalReadResult struct {
	Value  string
	Status LocalReadStatus
	Detail string
}

// LocalInterfaceInfo is the optional information read for the selected local
// interface only: its connection-specific DNS suffix and the name of the
// Wi-Fi network it is currently connected to. It is not persisted by this
// package and carries no scanning, enumeration or probing results.
type LocalInterfaceInfo struct {
	GUID      string
	DNSSuffix LocalReadResult
	WiFiName  LocalReadResult
}

// NormalizeLocalGUID canonicalises an adapter GUID for comparison: trimmed,
// braces removed and upper case.
func NormalizeLocalGUID(guid string) string {
	return strings.ToUpper(strings.Trim(strings.TrimSpace(guid), "{}"))
}

// The platform readers are variables so tests can replace them and never
// execute a real system read.
var (
	localDNSSuffixReader = readLocalDNSSuffixPlatform
	localWiFiNameReader  = readLocalWiFiNamePlatform
)

const maxLocalReadValueRunes = 255

// ReadLocalSupplement reads only the requested pieces of local interface
// information for the named adapter GUID. It calls only the selected
// reader for each enabled option: a disabled option is not read at all. It
// never scans for nearby Wi-Fi networks, never requests location permission
// and never starts a process.
func ReadLocalSupplement(guid string, wantDNSSuffix, wantWiFiName bool) LocalInterfaceInfo {
	key := NormalizeLocalGUID(guid)
	info := LocalInterfaceInfo{GUID: key}
	if wantDNSSuffix {
		if key == "" {
			info.DNSSuffix = LocalReadResult{Status: LocalReadUnavailable, Detail: "所选网卡缺少 GUID"}
		} else {
			info.DNSSuffix = sanitizeLocalRead(localDNSSuffixReader(key))
		}
	}
	if wantWiFiName {
		if key == "" {
			info.WiFiName = LocalReadResult{Status: LocalReadUnavailable, Detail: "所选网卡缺少 GUID"}
		} else {
			info.WiFiName = sanitizeLocalRead(localWiFiNameReader(key))
		}
	}
	return info
}

// sanitizeLocalRead trims and cleans one reading: values are kept only for a
// successful read, control characters are removed, values are capped and an
// empty success is reported as empty rather than OK.
func sanitizeLocalRead(r LocalReadResult) LocalReadResult {
	r.Value = cleanLocalValue(r.Value)
	r.Detail = cleanLocalDetail(r.Detail)
	switch r.Status {
	case LocalReadNotRead, LocalReadOK, LocalReadEmpty, LocalReadDenied,
		LocalReadUnavailable, LocalReadNotConnected, LocalReadUnsupported, LocalReadFailed:
	default:
		r.Status = LocalReadFailed
		if r.Detail == "" {
			r.Detail = "读取返回了未知状态"
		}
	}
	if r.Status == LocalReadOK && r.Value == "" {
		r.Status = LocalReadEmpty
		if r.Detail == "" {
			r.Detail = "未配置"
		}
	}
	if r.Status != LocalReadOK {
		r.Value = ""
	}
	return r
}

func cleanLocalValue(s string) string {
	s = strings.TrimSpace(strings.ToValidUTF8(s, ""))
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	runes := []rune(s)
	if len(runes) > maxLocalReadValueRunes {
		runes = runes[:maxLocalReadValueRunes]
	}
	return string(runes)
}

func cleanLocalDetail(s string) string {
	s = strings.TrimSpace(strings.ToValidUTF8(s, ""))
	s = strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\t' || r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	runes := []rune(strings.TrimSpace(s))
	if len(runes) > 200 {
		runes = runes[:200]
	}
	return string(runes)
}
