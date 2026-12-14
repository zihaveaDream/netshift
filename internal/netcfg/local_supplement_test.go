package netcfg

import (
	"strings"
	"testing"
)

func withLocalReaders(t *testing.T, dns, wifi func(string) LocalReadResult) {
	t.Helper()
	oldDNS, oldWiFi := localDNSSuffixReader, localWiFiNameReader
	t.Cleanup(func() {
		localDNSSuffixReader, localWiFiNameReader = oldDNS, oldWiFi
	})
	if dns != nil {
		localDNSSuffixReader = dns
	}
	if wifi != nil {
		localWiFiNameReader = wifi
	}
}

func TestReadLocalSupplementCallsOnlyEnabledReaders(t *testing.T) {
	var dnsCalls, wifiCalls []string
	withLocalReaders(t, func(key string) LocalReadResult {
		dnsCalls = append(dnsCalls, key)
		return LocalReadResult{Value: "corp.local", Status: LocalReadOK}
	}, func(key string) LocalReadResult {
		wifiCalls = append(wifiCalls, key)
		return LocalReadResult{Value: "OfficeWiFi", Status: LocalReadOK}
	})

	// Both options off: nothing is read at all.
	info := ReadLocalSupplement("{AA-BB}", false, false)
	if len(dnsCalls) != 0 || len(wifiCalls) != 0 {
		t.Errorf("disabled options read the system: dns %v wifi %v", dnsCalls, wifiCalls)
	}
	if info.DNSSuffix.Status != LocalReadNotRead || info.WiFiName.Status != LocalReadNotRead {
		t.Errorf("disabled results = %+v", info)
	}
	// Only DNS: the Wi-Fi reader is never called.
	info = ReadLocalSupplement("{aa-bb}", true, false)
	if len(dnsCalls) != 1 || dnsCalls[0] != "AA-BB" || len(wifiCalls) != 0 {
		t.Errorf("dns-only calls: dns %v wifi %v", dnsCalls, wifiCalls)
	}
	if info.DNSSuffix.Status != LocalReadOK || info.DNSSuffix.Value != "corp.local" || info.WiFiName.Status != LocalReadNotRead {
		t.Errorf("dns-only result = %+v", info)
	}
	// Only Wi-Fi: the DNS reader is never called.
	info = ReadLocalSupplement("{aa-bb}", false, true)
	if len(dnsCalls) != 1 || len(wifiCalls) != 1 || wifiCalls[0] != "AA-BB" {
		t.Errorf("wifi-only calls: dns %v wifi %v", dnsCalls, wifiCalls)
	}
	if info.WiFiName.Status != LocalReadOK || info.WiFiName.Value != "OfficeWiFi" || info.DNSSuffix.Status != LocalReadNotRead {
		t.Errorf("wifi-only result = %+v", info)
	}
	// No GUID: no reader is called, both requested fields report unavailable.
	info = ReadLocalSupplement("{}", true, true)
	if len(dnsCalls) != 1 || len(wifiCalls) != 1 {
		t.Errorf("empty GUID still read: dns %v wifi %v", dnsCalls, wifiCalls)
	}
	if info.DNSSuffix.Status != LocalReadUnavailable || info.WiFiName.Status != LocalReadUnavailable {
		t.Errorf("empty GUID result = %+v", info)
	}
}

func TestReadLocalSupplementSanitizesAndLabelsStatuses(t *testing.T) {
	withLocalReaders(t, func(string) LocalReadResult {
		return LocalReadResult{Value: " line1\r\nline2\x00 " + strings.Repeat("x", 300), Status: LocalReadOK}
	}, func(string) LocalReadResult {
		return LocalReadResult{Status: LocalReadEmpty, Detail: "未连接到 Wi-Fi 网络"}
	})
	info := ReadLocalSupplement("{G}", true, true)
	if strings.ContainsAny(info.DNSSuffix.Value, "\r\n\x00") {
		t.Errorf("control characters survived: %q", info.DNSSuffix.Value)
	}
	if got := len([]rune(info.DNSSuffix.Value)); got > maxLocalReadValueRunes {
		t.Errorf("value length = %d", got)
	}
	if info.WiFiName.Status != LocalReadEmpty || info.WiFiName.Detail == "" {
		t.Errorf("empty result = %+v", info.WiFiName)
	}

	withLocalReaders(t, func(string) LocalReadResult {
		return LocalReadResult{Value: "should-not-leak", Status: LocalReadDenied, Detail: "系统拒绝访问（本程序不会主动请求位置权限）"}
	}, func(string) LocalReadResult {
		return LocalReadResult{Value: "leak", Status: LocalReadUnavailable, Detail: "WLAN 服务未运行"}
	})
	info = ReadLocalSupplement("{G}", true, true)
	if info.DNSSuffix.Status != LocalReadDenied || info.DNSSuffix.Value != "" || !strings.Contains(info.DNSSuffix.Detail, "拒绝") {
		t.Errorf("denied result = %+v", info.DNSSuffix)
	}
	if info.WiFiName.Status != LocalReadUnavailable || info.WiFiName.Value != "" {
		t.Errorf("unavailable result = %+v", info.WiFiName)
	}
	// An empty success becomes Empty, empty detail gets a readable default.
	withLocalReaders(t, func(string) LocalReadResult {
		return LocalReadResult{Value: "  ", Status: LocalReadOK}
	}, func(string) LocalReadResult {
		return LocalReadResult{Status: LocalReadStatus("invented")}
	})
	info = ReadLocalSupplement("{G}", true, true)
	if info.DNSSuffix.Status != LocalReadEmpty || info.DNSSuffix.Detail == "" {
		t.Errorf("empty success = %+v", info.DNSSuffix)
	}
	if info.WiFiName.Status != LocalReadFailed || info.WiFiName.Detail == "" {
		t.Errorf("unknown status = %+v", info.WiFiName)
	}
}

func TestNormalizeLocalGUID(t *testing.T) {
	for _, in := range []string{"{aa-bb}", "aa-bb", "  AA-BB "} {
		if got := NormalizeLocalGUID(in); got != "AA-BB" {
			t.Errorf("NormalizeLocalGUID(%q) = %q", in, got)
		}
	}
	if got := NormalizeLocalGUID(""); got != "" {
		t.Errorf("empty GUID normalized to %q", got)
	}
}
