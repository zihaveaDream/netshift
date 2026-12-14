//go:build windows

package store

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// gbkEntry is a log entry as the batch script wrote it: every Chinese field
// in the ANSI code page of a Chinese Windows (GBK), CRLF line ends.
const gbkEntry = "===============================\r\n" +
	"\xCA\xB1\xBC\xE4\xA3\xBA2025-03-04 09:30:00\r\n" + // 时间：2025-03-04 09:30:00
	"\xCF\xEE\xC4\xBF\xB5\xD8\xB5\xE3\xA3\xBA\xB1\xB1\xBE\xA9-XX\r\n" + // 项目地点：北京-XX
	"\xCD\xF8\xBF\xA8\xA3\xBA\xD2\xD4\xCC\xAB\xCD\xF8\r\n" + // 网卡：以太网
	"IP\xB5\xD8\xD6\xB7\xA3\xBA192.168.1.10\r\n" + // IP地址：192.168.1.10
	"===============================\r\n"

// utf8Entry is an entry as the app writes it.
const utf8Entry = "===============================\n" +
	"时间：2026-11-25 12:20:00\n" +
	"项目地点：上海分部\n" +
	"网卡：以太网\n" +
	"IP地址：10.0.0.5\n" +
	"===============================\n"

// TestReadLogTailGBKAndMixed covers the log's historical encodings: a file
// the batch script wrote in GBK, one the app wrote in UTF-8, and one holding
// both, read as a tail and as a whole. Every Chinese field must survive.
func TestReadLogTailGBKAndMixed(t *testing.T) {
	if utf8.ValidString(gbkEntry) {
		t.Fatal("the GBK sample must not be valid UTF-8")
	}
	// Pure GBK: the whole file, and a tail cut inside it.
	s := New(t.TempDir())
	writeLog(t, s, []byte(gbkEntry+gbkEntry))
	got, err := s.ReadRecentLog(300)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"项目地点：北京-XX", "网卡：以太网", "时间：2025-03-04 09:30:00"} {
		if strings.Count(got, want) != 2 {
			t.Errorf("GBK whole read is missing %q (found %d):\n%s", want, strings.Count(got, want), got)
		}
	}
	if strings.ContainsRune(got, utf8.RuneError) || strings.Contains(got, "?") {
		t.Errorf("GBK whole read lost characters:\n%s", got)
	}
	if tail, _ := s.LastLogTail(); tail.Encoding != "ANSI/GBK" || tail.TotalLines != 12 {
		t.Errorf("GBK tail = %+v", tail)
	}
	// A tail cut inside the GBK entry: the partial line is dropped, the rest decodes.
	if got, _ = s.ReadRecentLog(4); got != "项目地点：北京-XX\n网卡：以太网\nIP地址：192.168.1.10\n===============================" {
		t.Errorf("GBK tail(4) = %q", got)
	}
	// Mixed: old GBK entries above a new UTF-8 one.
	writeLog(t, s, []byte(gbkEntry+gbkEntry+utf8Entry))
	got, _ = s.ReadRecentLog(300)
	for _, want := range []string{"项目地点：北京-XX", "项目地点：上海分部", "时间：2025-03-04 09:30:00", "时间：2026-11-25 12:20:00"} {
		if !strings.Contains(got, want) {
			t.Errorf("mixed whole read is missing %q:\n%s", want, got)
		}
	}
	if strings.ContainsRune(got, utf8.RuneError) {
		t.Errorf("mixed whole read lost characters:\n%s", got)
	}
	if tail, _ := s.LastLogTail(); tail.Encoding != "混合" || tail.TotalLines != 18 {
		t.Errorf("mixed tail = %+v", tail)
	}
	// The last 6 lines are the UTF-8 entry alone: valid UTF-8, read as such.
	if got, _ = s.ReadRecentLog(6); got != strings.TrimSuffix(utf8Entry, "\n") {
		t.Errorf("mixed tail(6) = %q", got)
	}
	if tail, _ := s.LastLogTail(); tail.Encoding != "UTF-8" || !tail.Truncated || tail.TotalLines != 18 || tail.FirstLine != 13 || tail.Lines != 6 {
		t.Errorf("mixed tail(6) = %+v", tail)
	}
	// A tail that straddles the two encodings decodes each line its own way.
	if got, _ = s.ReadRecentLog(8); !strings.HasPrefix(got, "IP地址：192.168.1.10\n===============================\n===============================\n时间：2026-11-25") {
		t.Errorf("mixed tail(8) = %q", got)
	}
	if tail, _ := s.LastLogTail(); tail.Encoding != "混合" || tail.Lines != 8 || !tail.Truncated || tail.FirstLine != 11 || tail.TotalLines != 18 {
		t.Errorf("mixed tail(8) = %+v", tail)
	}
}
