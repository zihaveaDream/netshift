package store

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

func exportStructEntry(i int, adapter, date string) string {
	return "===============================\r\n" +
		fmt.Sprintf("时间：%s 10:00:%02d\r\n", date, i%60) +
		"项目地点：北京\r\n" +
		"网卡：" + adapter + "\r\n" +
		fmt.Sprintf("IP地址：10.%d.%d.%d\r\n", i/65536%256, i/256%256, i%256) +
		"备注：" + strings.Repeat("x", 4000) + "\r\n" +
		"===============================\r\n"
}

func exportPlainStruct(i int, adapter, date string) string {
	return "===============================\n" +
		fmt.Sprintf("时间：%s 10:00:%02d\n", date, i%60) +
		"项目地点：北京\n" +
		"网卡：" + adapter + "\n" +
		fmt.Sprintf("IP地址：10.%d.%d.%d\n", i/65536%256, i/256%256, i%256) +
		"备注：" + strings.Repeat("x", 4000) + "\n" +
		"==============================="
}

func runStoreExport(t *testing.T, s *Store, filter LogFilter) (LogExportResult, []byte) {
	t.Helper()
	dst, err := os.CreateTemp(t.TempDir(), "log-export-*.out")
	if err != nil {
		t.Fatal(err)
	}
	name := dst.Name()
	res, err := s.ExportLog(dst, filter, LogExportOptions{})
	cerr := dst.Close()
	if err != nil {
		t.Fatalf("ExportLog: %v", err)
	}
	if cerr != nil {
		t.Fatal(cerr)
	}
	raw, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return res, raw
}

// TestExportLogBeyondClipboardLimit streams a >100 MB log (larger than the
// 64 MiB clipboard limit) for both full and filtered export. The clipboard
// helper still refuses that file, proving export no longer goes through it.
func TestExportLogBeyondClipboardLimit(t *testing.T) {
	s := New(t.TempDir())
	const wantBytes = 104 << 20
	f, err := os.Create(s.LogPath())
	if err != nil {
		t.Fatal(err)
	}
	w := bufio.NewWriterSize(f, 1<<20)
	var rawSize int64
	entries := 0
	wantMatched := 0
	for rawSize < wantBytes {
		adapter := "以太网"
		if entries%2 == 1 {
			adapter = "WLAN"
		} else {
			wantMatched++
		}
		entry := exportStructEntry(entries, adapter, "2026-12-15")
		n, werr := w.WriteString(entry)
		if werr != nil {
			t.Fatal(werr)
		}
		rawSize += int64(n)
		entries++
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if rawSize <= 100<<20 || rawSize <= int64(logWholeMaxBytes) {
		t.Fatalf("fixture too small: %d bytes", rawSize)
	}
	// The clipboard copy path keeps its protection.
	if _, err := s.ReadWholeLog(); err == nil || !strings.Contains(err.Error(), "复制上限") {
		t.Fatalf("ReadWholeLog over the clipboard limit = %v, want refusal", err)
	}
	// Full streaming export.
	res, outName, err := exportToFile(s, LogFilter{})
	if err != nil {
		t.Fatalf("full export: %v", err)
	}
	st, err := os.Stat(outName)
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() < 100<<20 {
		t.Errorf("full export size = %d, want >100 MB", st.Size())
	}
	if res.Filtered || res.Lines != entries*7 || res.SourceBytes != rawSize || res.Encoding != "UTF-8" {
		t.Errorf("full export result = %+v, want entries %d lines %d bytes %d", res, entries, entries*7, rawSize)
	}
	verifyExportEdges(t, outName, "IP地址：10.0.0.0\n", fmt.Sprintf("IP地址：10.%d.%d.%d\n", (entries-1)/65536%256, (entries-1)/256%256, (entries-1)%256))
	// Filtered streaming export over the same >100 MB source.
	res, outName, err = exportToFile(s, LogFilter{Adapter: "以太网", Date: "2026-12-15"})
	if err != nil {
		t.Fatalf("filtered export: %v", err)
	}
	st, err = os.Stat(outName)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Filtered || res.Total != entries || res.Matched != wantMatched {
		t.Errorf("filtered result = %+v, want matched %d total %d", res, wantMatched, entries)
	}
	if st.Size() < 50<<20 || st.Size() > rawSize*65/100 {
		t.Errorf("filtered export size = %d, source %d; want about half", st.Size(), rawSize)
	}
	if got := res.Lines; got != wantMatched*7 {
		t.Errorf("filtered lines = %d, want %d", got, wantMatched*7)
	}
	verifyNoSubstring(t, outName, []byte("WLAN"))
	verifyNoSubstring(t, outName, []byte("\r"))
	verifyHasSubstring(t, outName, []byte("网卡：以太网"))
}

func exportToFile(s *Store, filter LogFilter) (LogExportResult, string, error) {
	dst, err := os.CreateTemp(filepath.Dir(s.LogPath()), "log-export-*.out")
	if err != nil {
		return LogExportResult{}, "", err
	}
	name := dst.Name()
	res, err := s.ExportLog(dst, filter, LogExportOptions{})
	if cerr := dst.Close(); err == nil && cerr != nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(name)
		return res, "", err
	}
	return res, name, nil
}

func verifyExportEdges(t *testing.T, path, firstWant, lastWant string) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	head := make([]byte, 3+64<<10)
	n, _ := io.ReadFull(f, head)
	if n < 3 || !bytes.Equal(head[:3], []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatalf("export missing BOM")
	}
	if !bytes.Contains(head[:n], []byte(firstWant)) {
		t.Errorf("export head missing %q", firstWant)
	}
	st, _ := f.Stat()
	tail := make([]byte, 64<<10)
	if st.Size() > int64(len(tail)) {
		if _, err := f.Seek(-int64(len(tail)), io.SeekEnd); err != nil {
			t.Fatal(err)
		}
		n, _ = io.ReadFull(f, tail)
		tail = tail[:n]
	}
	if !bytes.Contains(tail, []byte(lastWant)) {
		t.Errorf("export tail missing %q", lastWant)
	}
	if len(tail) > 0 && tail[len(tail)-1] == '\n' {
		t.Errorf("export kept a trailing newline")
	}
}

func verifyNoSubstring(t *testing.T, path string, needle []byte) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	buf := make([]byte, 64<<10)
	overlap := make([]byte, 0, len(needle)-1)
	offset := int64(0)
	for {
		n, rerr := f.Read(buf)
		if n > 0 {
			window := append(append([]byte(nil), overlap...), buf[:n]...)
			if idx := bytes.Index(window, needle); idx >= 0 {
				t.Errorf("export contains %q near byte %d", needle, offset-int64(len(overlap))+int64(idx))
				return
			}
			if len(needle) > 1 {
				if len(buf[:n]) >= len(needle)-1 {
					overlap = append(overlap[:0], buf[n-(len(needle)-1):n]...)
				} else {
					overlap = append(overlap, buf[:n]...)
					if len(overlap) > len(needle)-1 {
						overlap = overlap[len(overlap)-(len(needle)-1):]
					}
				}
			}
			offset += int64(n)
		}
		if rerr == io.EOF {
			return
		}
		if rerr != nil {
			t.Fatal(rerr)
		}
	}
}

func verifyHasSubstring(t *testing.T, path string, needle []byte) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	buf := make([]byte, 64<<10)
	carry := []byte(nil)
	for {
		n, rerr := f.Read(buf)
		if n > 0 {
			window := append(carry, buf[:n]...)
			if bytes.Contains(window, needle) {
				return
			}
			if len(buf[:n]) >= len(needle) {
				carry = append(carry[:0], buf[n-len(needle):n]...)
			} else {
				carry = append(carry, buf[:n]...)
			}
			if len(carry) > len(needle)*2 {
				carry = carry[len(carry)-len(needle):]
			}
		}
		if rerr == io.EOF {
			t.Errorf("export is missing %q", needle)
			return
		}
		if rerr != nil {
			t.Fatal(rerr)
		}
	}
}

func writeRawLog(t *testing.T, s *Store, raw []byte) {
	t.Helper()
	if err := os.WriteFile(s.LogPath(), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func exportUTF16LEWithBOM(text string) []byte {
	units := utf16.Encode([]rune(text))
	out := make([]byte, 2+2*len(units))
	out[0], out[1] = 0xFF, 0xFE
	for i, u := range units {
		binary.LittleEndian.PutUint16(out[2+2*i:], u)
	}
	return out
}

func exportUTF16BEWithBOM(text string) []byte {
	units := utf16.Encode([]rune(text))
	out := make([]byte, 2+2*len(units))
	out[0], out[1] = 0xFE, 0xFF
	for i, u := range units {
		binary.BigEndian.PutUint16(out[2+2*i:], u)
	}
	return out
}

// TestExportLogCrossChunkEncodings forces tiny chunks so BOM, CRLF, Chinese
// characters and UTF-16 code units cross chunk boundaries, and checks full
// and filtered output against the plain expected text.
func TestExportLogCrossChunkEncodings(t *testing.T) {
	chunk := logExportChunk
	logExportChunk = 5
	defer func() { logExportChunk = chunk }()

	entry1 := "===============================\n" +
		"时间：2026-12-15 10:00:00\n" +
		"项目地点：北京总部\n" +
		"网卡：以太网\n" +
		"IP地址：192.168.1.10\n" +
		"==============================="
	entry2 := "===============================\n" +
		"时间：2026-12-15 11:00:00\n" +
		"项目地点：上海分部\n" +
		"网卡：WLAN 😀\n" +
		"IP地址：10.0.0.5\n" +
		"==============================="
	entry3 := "===============================\n" +
		"时间：2026-12-16 09:00:00\n" +
		"项目地点：北京总部\n" +
		"网卡：以太网\n" +
		"IP地址：192.168.1.11\n" +
		"==============================="
	plain := entry1 + "\n" + entry2 + "\n" + entry3
	crlf := strings.ReplaceAll(entry1, "\n", "\r\n") + "\r\n" +
		strings.ReplaceAll(entry2, "\n", "\r\n") + "\r\n" +
		strings.ReplaceAll(entry3, "\n", "\r\n") + "\r\n"
	cases := []struct {
		name string
		raw  []byte
	}{
		{"utf8-bom-crlf", append([]byte{0xEF, 0xBB, 0xBF}, []byte(crlf)...)},
		{"utf8-no-bom", []byte(strings.TrimRight(crlf, "\r\n"))},
		{"utf16le", exportUTF16LEWithBOM(crlf)},
		{"utf16be", exportUTF16BEWithBOM(crlf)},
	}
	filter := LogFilter{Adapter: "以太网"}
	filteredWant, _, _ := FilterLogText(plain, filter)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := New(t.TempDir())
			writeRawLog(t, s, tc.raw)
			res, got := runStoreExport(t, s, LogFilter{})
			if !bytes.Equal(got, []byte("\ufeff"+plain)) {
				t.Fatalf("full export differs: %+v got len %d want len %d", res, len(got), len(plain)+3)
			}
			if res.Lines != 18 {
				t.Errorf("full lines = %d, want 18", res.Lines)
			}
			if tc.name == "utf16le" && res.Encoding != "UTF-16LE" {
				t.Errorf("encoding = %q", res.Encoding)
			}
			if tc.name == "utf16be" && res.Encoding != "UTF-16BE" {
				t.Errorf("encoding = %q", res.Encoding)
			}
			res, got = runStoreExport(t, s, filter)
			if !bytes.Equal(got, []byte("\ufeff"+filteredWant)) {
				t.Fatalf("filtered export differs:\ngot %q\nwant %q", got, filteredWant)
			}
			if res.Matched != 2 || res.Total != 3 || !res.Filtered {
				t.Errorf("filtered result = %+v", res)
			}
			if res.Lines != 12 {
				t.Errorf("filtered lines = %d, want 12", res.Lines)
			}
		})
	}
}

func TestExportLogPartialTopMatchesFilterLogText(t *testing.T) {
	entry3 := "===============================\n" +
		"时间：2026-12-16 09:00:00\n" +
		"项目地点：北京总部\n" +
		"网卡：以太网\n" +
		"IP地址：192.168.1.11\n" +
		"==============================="
	// The source starts mid-entry: no opening rule, then a closing rule, then
	// the next complete entry.
	partial := "时间：2026-12-15 11:00:00\n" +
		"项目地点：上海分部\n" +
		"网卡：WLAN\n" +
		"IP地址：10.0.0.5\n" +
		"===============================\n" + entry3
	chunk := logExportChunk
	logExportChunk = 6
	defer func() { logExportChunk = chunk }()
	s := New(t.TempDir())
	writeRawLog(t, s, []byte(strings.ReplaceAll(partial, "\n", "\r\n")))
	for _, filter := range []LogFilter{{Adapter: "以太网"}, {Adapter: "WLAN"}, {Date: "2026-12-15"}} {
		res, got := runStoreExport(t, s, filter)
		want, matched, total := FilterLogText(partial, filter)
		if !bytes.Equal(got, []byte("\ufeff"+want)) {
			t.Errorf("filter %+v export differs:\ngot  %q\nwant %q", filter, got, want)
		}
		if res.Matched != matched || res.Total != total {
			t.Errorf("filter %+v counts = %d/%d, want %d/%d", filter, res.Matched, res.Total, matched, total)
		}
	}
}

func TestExportLogErrorsCancelAndBounds(t *testing.T) {
	// Missing and empty log.
	s := New(t.TempDir())
	if _, _, err := exportToFile(s, LogFilter{}); !errors.Is(err, ErrLogEmpty) {
		t.Errorf("missing source error = %v, want ErrLogEmpty", err)
	}
	writeRawLog(t, s, nil)
	if _, _, err := exportToFile(s, LogFilter{}); !errors.Is(err, ErrLogEmpty) {
		t.Errorf("empty source error = %v, want ErrLogEmpty", err)
	}
	dirStore := New(t.TempDir())
	if err := os.Mkdir(dirStore.LogPath(), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := exportToFile(dirStore, LogFilter{}); err == nil || !strings.Contains(err.Error(), "目录") {
		t.Errorf("directory source error = %v", err)
	}
	// Progress cancellation aborts early.
	writeRawLog(t, s, []byte(strings.Repeat("line\n", 20000)))
	dst, err := os.CreateTemp(t.TempDir(), "cancel-*.out")
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	stop := errors.New("stop requested")
	calls := 0
	res, err := s.ExportLog(dst, LogFilter{}, LogExportOptions{Progress: func(processed int64) error {
		calls++
		if processed > 1000 {
			return stop
		}
		return nil
	}})
	if !errors.Is(err, stop) {
		t.Fatalf("cancel error = %v, want stop", err)
	}
	if calls == 0 || res.SourceBytes > int64(len("line\n")*20000) || res.Lines != 0 {
		t.Errorf("cancel result = %+v, calls %d", res, calls)
	}
	// A line beyond the configured cap is refused instead of buffering
	// without bound.
	chunk, maxLine := logExportChunk, logExportMaxLineBytes
	logExportChunk = 8
	logExportMaxLineBytes = 32
	defer func() {
		logExportChunk = chunk
		logExportMaxLineBytes = maxLine
	}()
	writeRawLog(t, s, []byte(strings.Repeat("x", 200)+"\n"))
	dst2, err := os.CreateTemp(t.TempDir(), "long-*.out")
	if err != nil {
		t.Fatal(err)
	}
	defer dst2.Close()
	if _, err := s.ExportLog(dst2, LogFilter{}, LogExportOptions{}); err == nil || !strings.Contains(err.Error(), "缓冲上限") {
		t.Errorf("long line error = %v, want buffer limit", err)
	}
}
