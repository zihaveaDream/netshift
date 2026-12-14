package store

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

// writeLog writes text to the store's log file as the bytes given, whatever
// the encoding.
func writeLog(t *testing.T, s *Store, raw []byte) {
	t.Helper()
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.LogPath(), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

// logLines builds n numbered lines, the way an append-only log grows: the
// highest number is the newest, at the end.
func logLines(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "line-%07d 网卡：以太网 IP：192.168.1.%d\n", i, i%250+1)
	}
	return b.String()
}

// lastLines is the reference: what reading the whole file and cutting gives.
func lastLines(text string, n int) string {
	text = strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	lines := strings.Split(text, "\n")
	if n > 0 && len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func TestReadRecentLogTailOfLargeLog(t *testing.T) {
	s := New(t.TempDir())
	full := logLines(100000)
	writeLog(t, s, []byte(full))
	got, err := s.ReadRecentLog(300)
	if err != nil {
		t.Fatal(err)
	}
	if want := lastLines(full, 300); got != want {
		t.Errorf("tail differs from the whole-file cut: got %d bytes, want %d bytes", len(got), len(want))
	}
	if lines := strings.Split(got, "\n"); !strings.HasPrefix(lines[len(lines)-1], "line-0100000 ") {
		t.Errorf("the newest line is not last:\n%s", got[len(got)-200:])
	}
	if strings.Contains(got, "line-0099700") {
		t.Errorf("an older line than the 300 made it in")
	}
	tail, _ := s.LastLogTail()
	if tail.Lines != 300 || !tail.Truncated || tail.BudgetHit || tail.TotalLines != -1 || tail.FirstLine != 0 ||
		tail.LongLines != 0 || tail.Bytes != int64(len(full)) || tail.Encoding != "UTF-8" || tail.Err != "" {
		t.Errorf("tail = %+v", tail)
	}
	// Reading again is the same, and a larger window reaches further back.
	got, _ = s.ReadRecentLog(600)
	if want := lastLines(full, 600); got != want {
		t.Errorf("600-line tail differs from the whole-file cut")
	}
	if strings.Contains(got, "line-0099399") {
		t.Errorf("an older line than the 600 made it in")
	}
}

func TestReadLogTailSmallFileIsWhole(t *testing.T) {
	s := New(t.TempDir())
	writeLog(t, s, []byte("a\nb\nc"))
	got, err := s.ReadRecentLog(300)
	if err != nil || got != "a\nb\nc" {
		t.Fatalf("ReadRecentLog = %q, %v", got, err)
	}
	tail, _ := s.LastLogTail()
	if tail.Lines != 3 || tail.TotalLines != 3 || tail.FirstLine != 1 || tail.Truncated || tail.BudgetHit {
		t.Errorf("tail = %+v, want the whole file", tail)
	}
	// Fewer lines than the file: from the end, the file is known whole.
	got, _ = s.ReadRecentLog(2)
	if got != "b\nc" {
		t.Errorf("ReadRecentLog(2) = %q", got)
	}
	if tail, _ = s.LastLogTail(); tail.Lines != 2 || !tail.Truncated || tail.TotalLines != 3 || tail.FirstLine != 2 {
		t.Errorf("tail = %+v, want lines 2–3 of the 3-line file", tail)
	}
	// maxLines 0 or negative reads everything.
	if got, _ = s.ReadRecentLog(0); got != "a\nb\nc" {
		t.Errorf("ReadRecentLog(0) = %q", got)
	}
}

func TestReadRecentLogLineEndings(t *testing.T) {
	for raw, want := range map[string]string{
		"a\nb\n":          "a\nb",
		"a\r\nb\r\n\r\n":  "a\nb",
		"a\r\nb\r\nc":     "a\nb\nc",
		"a\n\nb":          "a\n\nb",
		"\n\n":            "",
		"":                "",
		"\xef\xbb\xbfa\n": "a",
		"only-one-line":   "only-one-line",
	} {
		s := New(t.TempDir())
		writeLog(t, s, []byte(raw))
		got, err := s.ReadRecentLog(300)
		if err != nil || got != want {
			t.Errorf("ReadRecentLog(%q) = %q, %v, want %q", raw, got, err, want)
		}
	}
}

func TestReadLogTailLongLineIsCutWithMarker(t *testing.T) {
	s := New(t.TempDir())
	long := strings.Repeat("x", 3*logMaxLineRunes) + "尾"
	writeLog(t, s, []byte("old1\nold2\nshort1\n"+long+"\nshort2\n"))
	got, err := s.ReadRecentLog(3)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(got, "\n")
	if len(lines) != 3 || lines[0] != "short1" || lines[2] != "short2" {
		t.Fatalf("lines = %q", lines)
	}
	if !strings.HasPrefix(lines[1], strings.Repeat("x", 100)) || strings.Contains(lines[1], "尾") {
		t.Errorf("the long line was not cut: %d bytes", len(lines[1]))
	}
	if !strings.Contains(lines[1], fmt.Sprintf("原长 %d 字符", 3*logMaxLineRunes+1)) {
		t.Errorf("the cut line does not say how long it was: ...%s", lines[1][len(lines[1])-60:])
	}
	if utf8.RuneCountInString(lines[1]) > logMaxLineRunes+40 {
		t.Errorf("the cut line is still %d runes", utf8.RuneCountInString(lines[1]))
	}
	tail, _ := s.LastLogTail()
	if tail.LongLines != 1 || tail.Lines != 3 || !tail.Truncated || tail.TotalLines != 5 || tail.FirstLine != 3 {
		t.Errorf("tail = %+v", tail)
	}
	// The whole file: known whole, the count includes the cut line.
	if got, _ = s.ReadRecentLog(0); strings.Count(got, "\n") != 4 || !strings.HasPrefix(got, "old1\nold2\n") {
		t.Errorf("whole read = %d lines", strings.Count(got, "\n")+1)
	}
	if tail, _ = s.LastLogTail(); tail.TotalLines != 5 || tail.LongLines != 1 || tail.Truncated || tail.FirstLine != 1 {
		t.Errorf("whole tail = %+v", tail)
	}
}

func TestReadLogTailBudgetIsReported(t *testing.T) {
	s := New(t.TempDir())
	chunk, perLine, max := logTailChunk, logTailBytesPerLine, logTailMaxBudget
	logTailChunk, logTailBytesPerLine, logTailMaxBudget = 256, 32, 1<<20
	defer func() { logTailChunk, logTailBytesPerLine, logTailMaxBudget = chunk, perLine, max }()
	// 300 lines × 32 bytes = 9600 bytes of budget: a 50 KB line before the
	// last five short lines is more than the budget reaches over.
	var b strings.Builder
	b.WriteString("start\n")
	b.WriteString(strings.Repeat("l", 50<<10))
	b.WriteString("\n")
	for i := 1; i <= 5; i++ {
		fmt.Fprintf(&b, "short-%d\n", i)
	}
	writeLog(t, s, []byte(b.String()))
	got, err := s.ReadRecentLog(300)
	if err != nil {
		t.Fatal(err)
	}
	// The partial long line the budget stopped in is dropped: the window
	// starts at the first whole line after it.
	lines := strings.Split(got, "\n")
	if len(lines) != 5 || lines[0] != "short-1" || lines[4] != "short-5" {
		t.Fatalf("lines = %d, first %q, last %q", len(lines), lines[0], lines[len(lines)-1])
	}
	tail, _ := s.LastLogTail()
	if !tail.BudgetHit || !tail.Truncated || tail.TotalLines != -1 || tail.Lines != 5 {
		t.Errorf("tail = %+v, want the budget hit with 5 whole lines", tail)
	}
	// A window that asks for more lines gets more budget and reaches the start.
	logTailBytesPerLine = 4096
	got, _ = s.ReadRecentLog(300)
	if tail, _ = s.LastLogTail(); tail.BudgetHit || tail.TotalLines != 7 || !strings.HasPrefix(got, "start\n") {
		t.Errorf("with a larger budget: tail %+v, text %q", tail, got[:20])
	}
	// A giant line with nothing else in reach: the window holds no line break,
	// so the partial line is kept, cut at the line limit and marked. A fresh
	// read (no previous window to grow from) gets the small budget only.
	logTailBytesPerLine = 32
	s.lastTail = nil
	writeLog(t, s, []byte("old\n"+strings.Repeat("l", 50<<10)+"\n"))
	got, _ = s.ReadRecentLog(300)
	lines = strings.Split(got, "\n")
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "llll") || !strings.Contains(lines[0], "已截断") {
		t.Fatalf("giant line: %d lines, first %q", len(lines), lines[0][len(lines[0])-40:])
	}
	if tail, _ = s.LastLogTail(); !tail.BudgetHit || tail.Lines != 1 || tail.LongLines != 1 {
		t.Errorf("giant tail = %+v", tail)
	}
	// With a budget that covers it, the giant line is whole (and still cut
	// for display) and the line above it shows.
	logTailBytesPerLine = 4096
	s.lastTail = nil
	got, _ = s.ReadRecentLog(300)
	lines = strings.Split(got, "\n")
	if len(lines) != 2 || lines[0] != "old" || !strings.Contains(lines[1], "已截断") {
		t.Fatalf("giant line with budget: %d lines, first %q", len(lines), lines[0])
	}
	if tail, _ = s.LastLogTail(); tail.BudgetHit || tail.TotalLines != 2 {
		t.Errorf("giant tail with budget = %+v", tail)
	}
}

func TestReadLogTailChunkBoundaryInsideRune(t *testing.T) {
	s := New(t.TempDir())
	chunk := logTailChunk
	logTailChunk = 11 // odd and short: boundaries land inside characters
	defer func() { logTailChunk = chunk }()
	var b strings.Builder
	words := []string{"网卡", "项目地点", "首选 DNS", "以太网", "备用 DNS：8.8.8.8", "北京总部-XX", "备", "注"}
	for i := 1; i <= 400; i++ {
		fmt.Fprintf(&b, "%d %s %s\n", i, words[i%len(words)], words[(i*3)%len(words)])
	}
	full := b.String()
	writeLog(t, s, []byte(full))
	for _, n := range []int{1, 2, 5, 37, 300} {
		got, err := s.ReadRecentLog(n)
		if err != nil {
			t.Fatal(err)
		}
		if want := lastLines(full, n); got != want {
			t.Errorf("ReadRecentLog(%d) differs at chunk boundaries:\n got %q\nwant %q", n, got[:min(80, len(got))], want[:min(80, len(want))])
		}
		if strings.ContainsRune(got, utf8.RuneError) {
			t.Errorf("ReadRecentLog(%d) holds a broken character", n)
		}
	}
}

func utf16Bytes(text string, little bool) []byte {
	units := utf16.Encode([]rune(text))
	out := make([]byte, 2, 2*len(units)+2)
	if little {
		out[0], out[1] = 0xFF, 0xFE
	} else {
		out[0], out[1] = 0xFE, 0xFF
	}
	for _, u := range units {
		if little {
			out = append(out, byte(u), byte(u>>8))
		} else {
			out = append(out, byte(u>>8), byte(u))
		}
	}
	return out
}

func TestReadLogTailUTF16(t *testing.T) {
	for _, tc := range []struct {
		name   string
		little bool
		code   string
	}{
		{"LE", true, "UTF-16LE"},
		{"BE", false, "UTF-16BE"},
	} {
		s := New(t.TempDir())
		text := "时间：2026-11-25 12:20:00\r\n项目地点：北京总部\r\n网卡：以太网\r\nIP地址：192.168.1.10 10.0.0.5\r\n首选 DNS：223.5.5.5\r\n\r\n"
		// 上 (U+4E0A) has 0x0A as its low unit: a byte scan for \n would split it.
		text += "备注：以上\r\n"
		writeLog(t, s, utf16Bytes(text, tc.little))
		got, err := s.ReadRecentLog(3)
		if err != nil || got != "首选 DNS：223.5.5.5\n\n备注：以上" {
			t.Errorf("%s: ReadRecentLog(3) = %q, %v", tc.name, got, err)
		}
		if got, _ = s.ReadRecentLog(300); got != lastLines(text, 0) {
			t.Errorf("%s: whole file = %q, want %q", tc.name, got, lastLines(text, 0))
		}
		tail, _ := s.LastLogTail()
		if tail.Encoding != tc.code || tail.Lines != 7 || tail.TotalLines != 7 || tail.Truncated {
			t.Errorf("%s: tail = %+v", tc.name, tail)
		}
		// A trailing odd byte is dropped, as DecodeText does.
		writeLog(t, s, append(utf16Bytes(text, tc.little), 0x41))
		if got, _ = s.ReadRecentLog(300); got != lastLines(text, 0) {
			t.Errorf("%s: odd tail byte changed the text: %q", tc.name, got)
		}
	}
}

func TestReadLogTailMissingEmptyAndUnreadable(t *testing.T) {
	s := New(t.TempDir())
	got, err := s.ReadRecentLog(300)
	if err != nil || got != "" {
		t.Errorf("missing file: %q, %v", got, err)
	}
	if tail, ok := s.LastLogTail(); !ok || tail.Lines != 0 || tail.Truncated || tail.Err != "" {
		t.Errorf("missing file tail = %+v, %v", tail, ok)
	}
	writeLog(t, s, nil)
	if got, _ = s.ReadRecentLog(300); got != "" {
		t.Errorf("empty file: %q", got)
	}
	// A log path that cannot be read: the error is returned and remembered.
	s2 := New(t.TempDir())
	if err := os.Mkdir(s2.LogPath(), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := s2.ReadRecentLog(300); err == nil {
		t.Errorf("a directory as the log read without an error: %q", got)
	}
	tail, ok := s2.LastLogTail()
	if !ok || tail.Err == "" || tail.Lines != 0 {
		t.Errorf("unreadable tail = %+v, %v", tail, ok)
	}
	// ReadRecentLog on a store that never read: no tail yet.
	if _, ok := New(t.TempDir()).LastLogTail(); ok {
		t.Error("a fresh store remembers a tail")
	}
}

func TestReadWholeLog(t *testing.T) {
	s := New(t.TempDir())
	writeLog(t, s, []byte("a\r\nb\n\nc\n\n"))
	got, err := s.ReadWholeLog()
	if err != nil || got != "a\nb\n\nc" {
		t.Fatalf("ReadWholeLog = %q, %v", got, err)
	}
	if got, err := s.ReadWholeLog(); err != nil || got != "a\nb\n\nc" {
		t.Fatalf("second ReadWholeLog = %q, %v", got, err)
	}
	// Missing: empty, no error. Too large: refused without reading it all.
	if got, err := New(t.TempDir()).ReadWholeLog(); err != nil || got != "" {
		t.Errorf("missing whole = %q, %v", got, err)
	}
	cap := logWholeMaxBytes
	logWholeMaxBytes = 5
	defer func() { logWholeMaxBytes = cap }()
	if got, err := s.ReadWholeLog(); err == nil || got != "" || !strings.Contains(err.Error(), "5") {
		t.Errorf("oversized whole = %q, %v, want a refusal naming the limit", got, err)
	}
	// The size check happens before the read: a directory is refused as a read error.
	s2 := New(t.TempDir())
	if err := os.Mkdir(s2.LogPath(), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := s2.ReadWholeLog(); err == nil {
		t.Error("a directory as the log read without an error")
	}
}

// TestReadLogTailDoesNotReadTheWholeFile checks the read stays bounded: a
// 20 MB log is answered with reads that stay well under its size.
func TestReadLogTailDoesNotReadTheWholeFile(t *testing.T) {
	s := New(t.TempDir())
	var b strings.Builder
	for i := 0; i < 20<<10; i++ { // 20 MB of 1 KB lines
		b.WriteString(strings.Repeat("y", 1000) + "\n")
	}
	writeLog(t, s, []byte(b.String()))
	read := 0
	s.countLogReads = func(n int) { read += n }
	if _, err := s.ReadRecentLog(300); err != nil {
		t.Fatal(err)
	}
	if read > 2*300*1100+2*logTailChunk+16 {
		t.Errorf("reading 300 lines of a 20 MB log read %d bytes", read)
	}
}

// BenchmarkReadRecentLog100MB is the plan's 100 MB log, last 300 lines.
func BenchmarkReadRecentLog100MB(b *testing.B) {
	s := New(b.TempDir())
	f, err := os.Create(s.LogPath())
	if err != nil {
		b.Fatal(err)
	}
	w := bufio.NewWriterSize(f, 1<<20)
	entry := LogFormat(time.Date(2026, 11, 25, 10, 20, 1, 0, time.Local), "北京总部-XX", "办公", "以太网", testProfile("办公室"))
	n := 0
	for size := 0; size < 100<<20; size += len(entry) {
		if _, err := w.WriteString(entry); err != nil {
			b.Fatal(err)
		}
		n++
	}
	if err := w.Flush(); err != nil {
		b.Fatal(err)
	}
	st, err := f.Stat()
	_ = f.Close()
	if err != nil {
		b.Fatal(err)
	}
	b.Logf("log: %d entries, %.1f MB", n, float64(st.Size())/(1<<20))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := s.ReadRecentLog(300)
		if err != nil || strings.Count(got, "\n") != 299 {
			b.Fatalf("tail = %d lines, %v", strings.Count(got, "\n")+1, err)
		}
	}
}

func TestAppendLogThenTailKeepsEncoding(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	if err := s.AppendLog("第一条\n"); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendLog("第二条\n"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, LogFile))
	if err != nil || string(raw) != "第一条\n第二条\n" {
		t.Fatalf("log = %q, %v", raw, err)
	}
	if got, _ := s.ReadRecentLog(1); got != "第二条" {
		t.Errorf("ReadRecentLog(1) = %q", got)
	}
}
