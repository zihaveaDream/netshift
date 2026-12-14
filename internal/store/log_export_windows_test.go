//go:build windows

package store

import (
	"bytes"
	"strings"
	"testing"
)

const gbkEntryPlain = "===============================\n" +
	"时间：2025-03-04 09:30:00\n" +
	"项目地点：北京-XX\n" +
	"网卡：以太网\n" +
	"IP地址：192.168.1.10\n" +
	"==============================="

// TestExportLogWindowsEncodings checks streaming export over the historical
// pure-GBK and mixed GBK+UTF-8 logs, with tiny chunks forcing GBK bytes and
// CRLF pairs across chunk boundaries.
func TestExportLogWindowsEncodings(t *testing.T) {
	chunk := logExportChunk
	logExportChunk = 7
	defer func() { logExportChunk = chunk }()

	s := New(t.TempDir())
	writeRawLog(t, s, []byte(gbkEntry+gbkEntry))
	res, got := runStoreExport(t, s, LogFilter{})
	wantFull := "\ufeff" + gbkEntryPlain + "\n" + gbkEntryPlain
	if !bytes.Equal(got, []byte(wantFull)) {
		t.Fatalf("GBK full export differs:\ngot  %q\nwant %q", got, wantFull)
	}
	if res.Encoding != "ANSI/GBK" || res.Lines != 12 {
		t.Errorf("GBK full result = %+v", res)
	}
	res, got = runStoreExport(t, s, LogFilter{Date: "2025-03-04", Adapter: "以太网"})
	wantFiltered, _, _ := FilterLogText(gbkEntryPlain+"\n"+gbkEntryPlain, LogFilter{Date: "2025-03-04", Adapter: "以太网"})
	if !bytes.Equal(got, []byte("\ufeff"+wantFiltered)) {
		t.Fatalf("GBK filtered export differs:\ngot  %q\nwant %q", got, "\ufeff"+wantFiltered)
	}
	if res.Matched != 2 || res.Total != 2 || !res.Filtered {
		t.Errorf("GBK filtered result = %+v", res)
	}

	// Mixed: old GBK entries above a new UTF-8 entry. Each line is decoded
	// on its own without losing either encoding's characters.
	writeRawLog(t, s, []byte(gbkEntry+utf8Entry+gbkEntry))
	res, got = runStoreExport(t, s, LogFilter{})
	utf8Plain := strings.TrimRight(utf8Entry, "\n")
	wantMixed := "\ufeff" + gbkEntryPlain + "\n" + utf8Plain + "\n" + gbkEntryPlain
	if !bytes.Equal(got, []byte(wantMixed)) {
		t.Fatalf("mixed full export differs:\ngot  %q\nwant %q", got, wantMixed)
	}
	if res.Encoding != "混合" {
		t.Errorf("mixed export encoding = %q", res.Encoding)
	}
	filter := LogFilter{Date: "2026-11-25"}
	res, got = runStoreExport(t, s, filter)
	wantOne, _, _ := FilterLogText(gbkEntryPlain+"\n"+utf8Plain+"\n"+gbkEntryPlain, filter)
	if !bytes.Equal(got, []byte("\ufeff"+wantOne)) {
		t.Fatalf("mixed filtered export differs:\ngot  %q\nwant %q", got, "\ufeff"+wantOne)
	}
	if res.Matched != 1 || res.Total != 3 || !res.Filtered {
		t.Errorf("mixed filtered result = %+v", res)
	}
}
