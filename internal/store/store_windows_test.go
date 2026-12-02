//go:build windows

package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestLoadGBKProfileFile reads ip.dat written by the original batch tool in
// the ANSI code page of a Chinese Windows: every Chinese field must survive
// through MultiByteToWideChar, none turned into U+FFFD or "?".
func TestLoadGBKProfileFile(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	raw := "[\xB0\xEC\xB9\xAB\xCA\xD2]\r\n" + // [办公室]
		"Location=\xB1\xB1\xBE\xA9-XX\r\n" + // 北京-XX
		"Adapter=\xD2\xD4\xCC\xAB\xCD\xF8\r\n" + // 以太网
		"DHCP=0\r\n" +
		"IPv4=192.168.1.10\r\n" +
		"Masks=255.255.255.0\r\n" +
		"Gateways=192.168.1.1\r\n" +
		"DNS=192.168.1.1;8.8.8.8\r\n" +
		"Computer=\xB0\xEC\xB9\xAB-PC\r\n" + // 办公-PC
		"Workgroup=WORKGROUP\r\n" +
		"MAC=AABBCCDDEEFF\r\n" +
		"Usage=3\r\n"
	if err := os.WriteFile(filepath.Join(dir, ProfileFile), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	if utf8.ValidString(raw) {
		t.Fatal("the GBK sample must not be valid UTF-8")
	}
	got, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("loaded %d profiles, want 1: %+v", len(got), got)
	}
	p := got[0]
	if p.Name != "办公室" || p.Location != "北京-XX" || p.Adapter != "以太网" || p.Computer != "办公-PC" {
		t.Errorf("GBK text = %+v", p)
	}
	if p.PrimaryIP() != "192.168.1.10" || p.PrimaryMask() != "255.255.255.0" ||
		p.PrimaryGateway() != "192.168.1.1" || p.PrimaryDNS() != "192.168.1.1" ||
		p.SecondaryDNS() != "8.8.8.8" {
		t.Errorf("GBK addresses = %+v", p)
	}
	if p.MAC != "AABBCCDDEEFF" || p.Usage != 3 || p.DHCP {
		t.Errorf("GBK scalars = %+v", p)
	}
	for _, field := range []string{p.Name, p.Location, p.Adapter, p.Computer} {
		if !utf8.ValidString(field) || strings.ContainsAny(field, "?") || strings.ContainsRune(field, utf8.RuneError) {
			t.Errorf("a GBK field came out garbled: %q", field)
		}
	}
}

// TestImportLegacyGBK reads ip_history.txt as the batch script wrote it:
// GBK fields, with 未填写 for the empty ones.
func TestImportLegacyGBK(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	raw := "\xB1\xB1\xBE\xA9-XX,\xB0\xEC\xB9\xAB,\xD2\xD4\xCC\xAB\xCD\xF8,192.168.1.10,255.255.255.0,192.168.1.1,192.168.1.1,8.8.8.8\r\n" + // 北京-XX,办公,以太网,...
		"\xC9\xCF\xBA\xA3-YY,\xB2\xE2\xCA\xD4,\xD2\xD4\xCC\xAB\xCD\xF8,10.1.1.5,255.0.0.0,\xCE\xB4\xCC\xEE\xD0\xB4,\xCE\xB4\xCC\xEE\xD0\xB4,\xCE\xB4\xCC\xEE\xD0\xB4\r\n" // 上海-YY,测试,以太网,...,未填写,...
	if err := os.WriteFile(filepath.Join(dir, LegacyFile), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := s.ImportLegacy()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("imported %d profiles, want 2: %+v", len(got), got)
	}
	if got[0].Name != "北京-XX 办公" || got[0].Location != "北京-XX" || got[0].Adapter != "以太网" {
		t.Errorf("first profile text = %+v", got[0])
	}
	if got[0].PrimaryIP() != "192.168.1.10" || got[0].PrimaryGateway() != "192.168.1.1" ||
		got[0].PrimaryDNS() != "192.168.1.1" || got[0].SecondaryDNS() != "8.8.8.8" {
		t.Errorf("first profile addresses = %+v", got[0])
	}
	if got[1].Name != "上海-YY 测试" || got[1].Location != "上海-YY" || got[1].Adapter != "以太网" {
		t.Errorf("second profile text = %+v", got[1])
	}
	if got[1].PrimaryGateway() != "" || len(got[1].DNS) != 0 {
		t.Errorf("未填写 should import as empty: %+v", got[1])
	}
}

// TestReadRecentLogMixedGBKAndUTF8 reads the log the way it grows on a real
// machine: the batch script's old entries in GBK, this app's new ones in
// UTF-8. Every line must come out as UTF-8, none with U+FFFD.
func TestReadRecentLogMixedGBKAndUTF8(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	bar := "===============================\n"
	raw := bar +
		"\xCA\xB1\xBC\xE4\xA3\xBA2026-11-20 09:00:00\n" + // 时间：
		"\xCF\xEE\xC4\xBF\xB5\xD8\xB5\xE3\xA3\xBA\xB1\xB1\xBE\xA9\xBB\xFA\xB7\xBF\n" + // 项目地点：北京机房
		"\xCD\xF8\xBF\xA8\xA3\xBA\xD2\xD4\xCC\xAB\xCD\xF8\n" + // 网卡：以太网
		bar +
		"时间：2026-12-02 10:00:00\n项目地点：上海机房\n网卡：WLAN\n" +
		bar
	if err := os.WriteFile(s.LogPath(), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := s.ReadRecentLog(0)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"时间：2026-11-20 09:00:00",
		"项目地点：北京机房",
		"网卡：以太网",
		"时间：2026-12-02 10:00:00",
		"项目地点：上海机房",
		"网卡：WLAN",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("log is missing %q:\n%s", want, got)
		}
	}
	if strings.ContainsRune(got, utf8.RuneError) || strings.Contains(got, "û") {
		t.Errorf("the decoded log carries mojibake: %q", got)
	}
}

// TestLoadDHCPHistoryGBK reads a dhcp_history.json saved by an editor in the
// ANSI code page of a Chinese Windows: the adapter name and the source must
// survive intact, none turned into U+FFFD or "?".
func TestLoadDHCPHistoryGBK(t *testing.T) {
	s := New(t.TempDir())
	// {"limit": 50, "entries": [{"adapter": "以太网", "ip": "192.168.1.33", "source": "自动检测"}]}
	raw := []byte("{\"limit\": 50, \"entries\": [{\"adapter\": \"\xD2\xD4\xCC\xAB\xCD\xF8\", \"ip\": \"192.168.1.33\", \"source\": \"\xD7\xD4\xB6\xAF\xBC\xEC\xB2\xE2\"}]}")
	if utf8.ValidString(string(raw)) {
		t.Fatal("the GBK sample must not be valid UTF-8")
	}
	if err := os.WriteFile(s.DHCPHistoryPath(), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadDHCPHistory()
	if err != nil {
		t.Fatal(err)
	}
	if got.Limit != 50 || len(got.Entries) != 1 {
		t.Fatalf("GBK history = %+v, want one entry", got)
	}
	e := got.Entries[0]
	if e.Adapter != "以太网" || e.Source != "自动检测" || e.IP != "192.168.1.33" {
		t.Errorf("GBK entry = %+v", e)
	}
	for _, field := range []string{e.Adapter, e.Source} {
		if !utf8.ValidString(field) || strings.ContainsAny(field, "?") || strings.ContainsRune(field, utf8.RuneError) {
			t.Errorf("a GBK field came out garbled: %q", field)
		}
	}
}
