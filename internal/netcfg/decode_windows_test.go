//go:build windows

package netcfg

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// TestDecodeTextGBKOnWindows reads files written in CP936 through the real
// MultiByteToWideChar, the way ip.dat, ip_history.txt and network_config.log
// of a Chinese Windows hold them.
func TestDecodeTextGBKOnWindows(t *testing.T) {
	raw := []byte("\xB0\xEC\xB9\xAB\xCA\xD2") // 办公室
	if utf8.Valid(raw) {
		t.Fatal("the GBK sample must not be valid UTF-8")
	}
	if got := DecodeText(raw); got != "办公室" {
		t.Errorf("GBK 办公室 = %q, want 办公室 (code pages: %v)", got, consoleCodePages())
	}
	// A short word whose GBK bytes are also valid UTF-8 ("û"): alone it
	// stays as it is, but inside a file that is GBK as a whole it must be
	// converted with the rest, not come out as û inside Chinese text.
	short := []byte("[\xC3\xBB]\r\nLocation=\xB0\xEC\xB9\xAB\xCA\xD2\r\n")
	if utf8.Valid(short) {
		t.Fatal("the short GBK sample must not be valid UTF-8")
	}
	if got := DecodeText(short); got != "[没]\r\nLocation=办公室\r\n" {
		t.Errorf("GBK [没] = %q, want [没]\\r\\nLocation=办公室", got)
	} else if strings.ContainsRune(got, 'û') {
		t.Errorf("GBK 没 was read as û: %q", got)
	}
	// The same word inside a profile file.
	dat := "[\xB0\xEC\xB9\xAB\xCA\xD2]\r\nLocation=\xB1\xB1\xBE\xA9-XX\r\nAdapter=\xD2\xD4\xCC\xAB\xCD\xF8\r\nComputer=\xB0\xEC\xB9\xAB-PC\r\n"
	got := DecodeText([]byte(dat))
	want := "[办公室]\r\nLocation=北京-XX\r\nAdapter=以太网\r\nComputer=办公-PC\r\n"
	if got != want {
		t.Errorf("GBK ip.dat = %q, want %q", got, want)
	}
	if strings.ContainsRune(got, utf8.RuneError) {
		t.Errorf("the decoded text still carries U+FFFD: %q", got)
	}
}

// TestDecodeTextGBKMixedWithUTF8OnWindows reads a log with GBK entries from
// the batch script followed by UTF-8 entries from this app.
func TestDecodeTextGBKMixedWithUTF8OnWindows(t *testing.T) {
	bar := "===============================\n"
	raw := bar +
		"\xCA\xB1\xBC\xE4\xA3\xBA" + "2026-11-20 09:00:00\n" + // 时间：
		"\xCF\xEE\xC4\xBF\xB5\xD8\xB5\xE3\xA3\xBA\xB1\xB1\xBE\xA9\xBB\xFA\xB7\xBF\n" + // 项目地点：北京机房
		"\xCF\xB5\xCD\xB3\xC3\xFB\xB3\xC6\xA3\xBA\xB0\xEC\xB9\xAB\xB5\xE7\xC4\xD4\n" + // 系统名称：办公电脑
		"\xCD\xF8\xBF\xA8\xA3\xBA\xD2\xD4\xCC\xAB\xCD\xF8\n" + // 网卡：以太网
		"\x49\x50\xB5\xD8\xD6\xB7\xA3\xBA" + "192.168.1.10\n" + // IP地址：
		bar +
		bar + "时间：2026-12-02 10:00:00\n项目地点：上海机房\n网卡：WLAN\n" + bar
	got := DecodeText([]byte(raw))
	want := bar +
		"时间：2026-11-20 09:00:00\n项目地点：北京机房\n系统名称：办公电脑\n网卡：以太网\nIP地址：192.168.1.10\n" +
		bar +
		bar + "时间：2026-12-02 10:00:00\n项目地点：上海机房\n网卡：WLAN\n" + bar
	if got != want {
		t.Errorf("mixed log =\n%q\nwant\n%q", got, want)
	}
	if strings.ContainsRune(got, utf8.RuneError) {
		t.Errorf("the decoded log still carries U+FFFD: %q", got)
	}
}

// TestDecodeConsoleUTF16BOMOnWindows reads command output that came out as
// UTF-16, as some PowerShell and wmic configurations produce.
func TestDecodeConsoleUTF16BOMOnWindows(t *testing.T) {
	le := append([]byte{0xFF, 0xFE}, utf16LE("在链路上\r\n")...)
	if got := DecodeConsole(le); got != "在链路上\r\n" {
		t.Errorf("DecodeConsole(UTF-16LE) = %q", got)
	}
	be := append([]byte{0xFE, 0xFF}, utf16BE("以太网 已连接")...)
	if got := DecodeConsole(be); got != "以太网 已连接" {
		t.Errorf("DecodeConsole(UTF-16BE) = %q", got)
	}
}
