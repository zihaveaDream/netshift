//go:build windows

package netcfg

import (
	"errors"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// TestLocalWlanStructLayout checks the WLAN API structure layouts without
// calling any system read: the Go structs must match wlanapi.h for the
// fixed-size connection attributes record.
func TestLocalWlanStructLayout(t *testing.T) {
	if got := unsafe.Sizeof(wlanDot11SSID{}); got != 36 {
		t.Errorf("DOT11_SSID size = %d, want 36", got)
	}
	if got := unsafe.Sizeof(wlanAssociationAttributes{}); got != 68 {
		t.Errorf("WLAN_ASSOCIATION_ATTRIBUTES size = %d, want 68", got)
	}
	if got := unsafe.Sizeof(wlanConnectionAttributes{}); got != wlanConnectionInfoMinBytes {
		t.Errorf("WLAN_CONNECTION_ATTRIBUTES size = %d, want %d", got, wlanConnectionInfoMinBytes)
	}
}

// TestClassifyLocalWlanError maps the documented refusals and unavailable
// states without executing the API.
func TestClassifyLocalWlanError(t *testing.T) {
	cases := []struct {
		err    error
		status LocalReadStatus
		detail string
	}{
		{windows.ERROR_ACCESS_DENIED, LocalReadDenied, "拒绝"},
		{windows.ERROR_SERVICE_NOT_ACTIVE, LocalReadUnavailable, "WLAN 服务"},
		{windows.ERROR_NOT_SUPPORTED, LocalReadUnsupported, "不支持"},
		{errnoLocalWlanInvalidState, LocalReadNotConnected, "未连接"},
		{windows.ERROR_INVALID_PARAMETER, LocalReadUnavailable, "不是 Wi-Fi"},
	}
	for _, tc := range cases {
		got := classifyLocalWlanError(tc.err, "WlanQueryInterface")
		if got.Status != tc.status || !strings.Contains(got.Detail, tc.detail) {
			t.Errorf("classify(%v) = %+v, want %s containing %q", tc.err, got, tc.status, tc.detail)
		}
	}
	got := classifyLocalWlanError(windows.ERROR_GEN_FAILURE, "WlanQueryInterface")
	if got.Status != LocalReadFailed || !strings.Contains(got.Detail, "错误码 31") {
		t.Errorf("generic failure = %+v", got)
	}
	got = classifyLocalOSError(errors.New("opaque"), "本机接口 DNS 后缀")
	if got.Status != LocalReadFailed || strings.Contains(got.Detail, "opaque") {
		t.Errorf("opaque error leaked text or wrong status: %+v", got)
	}
}
