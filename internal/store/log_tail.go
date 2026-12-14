package store

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"unicode/utf16"
	"unicode/utf8"

	"netshift/internal/netcfg"
)

// logReadMu serializes tail reads: background log reads from different
// generations must not race on the remembered tail or the read budget.
var logReadMu sync.Mutex

// The knobs of a tail read, variables so tests can shrink them.
var (
	logTailChunk        = 64 << 10 // bytes read per step from the end of the file
	logTailBytesPerLine = 32 << 10 // bytes a requested line is allowed: the budget is maxLines of these
	logTailMaxBudget    = 32 << 20 // bytes one read scans at most, however many lines were asked for
	logMaxLineRunes     = 4000     // a longer line is cut for display, with a marker saying so
	logWholeMaxBytes    = 64 << 20 // ReadWholeLog refuses a larger file: the clipboard is no place for it
)

// LogTail is what ReadLogTail found at the end of network_config.log: the
// last lines, and where they sit in the file.
type LogTail struct {
	Text        string // the lines joined with \n, read as UTF-8; "" when the file is missing, empty or unreadable
	Lines       int    // lines in Text
	TotalLines  int    // lines in the whole file; -1 when the read stopped before the file's start
	FirstLine   int    // 1-based number of Text's first line in the file; 0 when TotalLines is -1
	Truncated   bool   // the file has lines above Text: more can be loaded
	BudgetHit   bool   // the read budget stopped the scan before the start. Text then starts at the first whole line in reach, or holds the tail of one line when none was
	Budget      int64  // bytes the read was allowed to scan; 0 when the whole file was read
	BudgetMaxed bool   // BudgetHit at the largest budget a read ever gets: asking for more lines cannot reach further back
	Window      int64  // bytes the read took as the window, before a partial first line was dropped
	LongLines   int    // lines of Text that were cut at the display length
	Bytes       int64  // size of the file
	Encoding    string // UTF-8, UTF-16LE, UTF-16BE, ANSI/GBK or 混合 (old GBK lines above new UTF-8 ones)
	Err         string // why the file could not be read, when it could not
}

// ReadLogTail reads up to the last maxLines lines of network_config.log
// from the end of the file, reading only what those lines need: the file is
// scanned backwards in chunks until enough line ends are found, or a budget
// of maxLines × 32 KB (at most 32 MB) is spent, or the start is reached.
// maxLines 0 or less reads the whole file. The log may hold GBK entries from
// the batch script above UTF-8 entries from this app, or be UTF-16 as an
// editor saved it; the window is decoded whole, so a line cut by a chunk
// boundary is never decoded on its own. Lines longer than the display length
// are cut with a marker. A missing file is not an error and yields no lines.
// The result is remembered for LastLogTail.
func (s *Store) ReadLogTail(maxLines int) (LogTail, error) {
	logReadMu.Lock()
	defer logReadMu.Unlock()
	tail := LogTail{TotalLines: -1}
	f, err := os.Open(s.LogPath())
	if err != nil {
		if os.IsNotExist(err) {
			tail.TotalLines = 0
			s.rememberTail(tail)
			return tail, nil
		}
		return s.failedTail(tail, err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return s.failedTail(tail, err)
	}
	if st.IsDir() {
		// Windows opens a directory; reading it would fail later on.
		return s.failedTail(tail, fmt.Errorf("%s 是一个目录，不是日志文件", s.LogPath()))
	}
	size := st.Size()
	tail.Bytes = size

	// The encoding the bytes come in: UTF-16 with a byte order mark is read
	// in 2-byte units, everything else (UTF-8, GBK, ANSI) byte by byte. \n
	// never occurs inside a UTF-8 or GBK character, but it is a UTF-16 unit
	// of its own (上 is 0x4E0A), so UTF-16 is scanned in units.
	unit, order, dataStart := 1, "", int64(0)
	if size >= 2 {
		var bom [2]byte
		if _, err := f.ReadAt(bom[:], 0); err != nil {
			return s.failedTail(tail, err)
		}
		s.countLogRead(2)
		switch {
		case bom[0] == 0xFF && bom[1] == 0xFE:
			unit, order, dataStart = 2, "LE", 2
		case bom[0] == 0xFE && bom[1] == 0xFF:
			unit, order, dataStart = 2, "BE", 2
		}
	}
	chunk := logTailChunk &^ (unit - 1)
	// isNewline is the unit a line ends with; isBreakUnit also takes the \r
	// of a CRLF end, which only matters while the line breaks at the end of
	// the file are skipped: a lone \r inside a line is content.
	isNewline := func(b []byte) bool {
		if unit == 1 {
			return b[0] == '\n'
		}
		if order == "LE" {
			return b[1] == 0 && b[0] == '\n'
		}
		return b[0] == 0 && b[1] == '\n'
	}
	isBreakUnit := func(b []byte) bool {
		if unit == 1 {
			return b[0] == '\n' || b[0] == '\r'
		}
		if order == "LE" {
			return b[1] == 0 && (b[0] == '\n' || b[0] == '\r')
		}
		return b[0] == 0 && (b[1] == '\n' || b[1] == '\r')
	}
	// A trailing odd byte of a UTF-16 file is dropped, as DecodeText does.
	end := size
	if unit == 2 {
		end &^= 1
	}

	// Phase 1: walk backwards, skipping the line breaks the file ends with,
	// until maxLines line ends are found (the window then starts right after
	// the last one found), or the start of the file is reached (the window
	// is the whole file), or the budget is spent.
	var data []byte
	start, found, budgetHit := dataStart, false, false
	trimming := true
	// When the window is found in the chunk that starts the file, the lines
	// above it are counted too: the whole file's line count is then exact.
	aboveBreaks, aboveContent, aboveCounted := 0, false, false
	if maxLines > 0 {
		remaining := maxLines
		budget := s.logTailBudget(maxLines, size)
		tail.Budget = budget
		scanned := int64(0)
		pos := end
		buf := make([]byte, chunk)
	scan:
		for pos > dataStart {
			chunkStart := pos - int64(chunk)
			if chunkStart < dataStart {
				chunkStart = dataStart
			}
			n := int(pos - chunkStart)
			if _, err := f.ReadAt(buf[:n], chunkStart); err != nil && err != io.EOF {
				return s.failedTail(tail, err)
			}
			s.countLogRead(n)
			scanned += int64(n)
			for i := n - unit; i >= 0; i -= unit {
				if trimming {
					if isBreakUnit(buf[i : i+unit]) {
						continue
					}
					// The last character of the last line: the window ends here.
					trimming = false
					end = chunkStart + int64(i+unit)
					continue
				}
				if isNewline(buf[i : i+unit]) {
					remaining--
					if remaining == 0 {
						start = chunkStart + int64(i+unit)
						found = true
						if chunkStart == dataStart {
							aboveCounted = true
							for j := 0; j+unit <= i; j += unit {
								if isNewline(buf[j : j+unit]) {
									aboveBreaks++
								} else if !isBreakUnit(buf[j : j+unit]) {
									aboveContent = true
								}
							}
						}
						break scan
					}
				}
			}
			if scanned >= budget && chunkStart > dataStart {
				budgetHit = true
				start = chunkStart
				break
			}
			pos = chunkStart
		}
		if trimming {
			// Nothing but line breaks.
			tail.TotalLines = 0
			s.rememberTail(tail)
			return tail, nil
		}
		if found && start == dataStart {
			// The window is the whole file after all.
			found = false
		}
	} else {
		start = dataStart
		data = make([]byte, end-start)
		if len(data) > 0 {
			if _, err := f.ReadAt(data, start); err != nil && err != io.EOF {
				return s.failedTail(tail, err)
			}
			s.countLogRead(len(data))
		}
		// The line breaks the file ends with are skipped in memory.
		for len(data) >= unit && isBreakUnit(data[len(data)-unit:]) {
			data = data[:len(data)-unit]
		}
		end = start + int64(len(data))
	}

	// Phase 2: read the window and decode it whole.
	if data == nil {
		data = make([]byte, end-start)
		if len(data) > 0 {
			if _, err := f.ReadAt(data, start); err != nil && err != io.EOF {
				return s.failedTail(tail, err)
			}
			s.countLogRead(len(data))
		}
	}
	if budgetHit {
		// The window begins in the middle of a line: begin at the first
		// whole line in reach, unless the window holds part of one line only.
		if i := indexLogBreak(data, unit, order); i >= 0 {
			data = data[i+unit:]
		}
	}
	tail.Truncated = found || budgetHit
	tail.BudgetHit = budgetHit
	tail.BudgetMaxed = budgetHit && tail.Budget >= int64(logTailMaxBudget)
	tail.Window = end - start
	if !tail.Truncated {
		tail.TotalLines, tail.FirstLine = 0, 1
	}
	text, enc := decodeLogWindow(data, unit, order, start == 0)
	tail.Encoding = enc
	text = strings.ReplaceAll(text, "\r\n", "\n")
	var lines []string
	if text != "" {
		lines = strings.Split(text, "\n")
	}
	for i, line := range lines {
		if cut, ok := cutLogLine(line); ok {
			lines[i] = cut
			tail.LongLines++
		}
	}
	tail.Lines = len(lines)
	tail.Text = strings.Join(lines, "\n")
	if !tail.Truncated {
		tail.TotalLines, tail.FirstLine = tail.Lines, 1
	} else if aboveCounted {
		above := aboveBreaks
		if aboveContent {
			above++
		}
		tail.TotalLines = tail.Lines + above
		tail.FirstLine = above + 1
	}
	s.rememberTail(tail)
	return tail, nil
}

// logTailBudget is how many bytes a read of maxLines lines may scan:
// maxLines × 32 KB, at least a chunk, at most logTailMaxBudget. A read that
// asks for more lines than the last one (加载更早) may scan twice the window
// the last one took, so each step reaches further back even when the lines
// in reach are huge, up to the maximum.
func (s *Store) logTailBudget(maxLines int, size int64) int64 {
	budget := int64(maxLines) * int64(logTailBytesPerLine)
	if prev := s.lastTail; prev != nil && maxLines > prev.Lines && prev.Window > 0 {
		if grown := 2 * prev.Window; grown > budget {
			budget = grown
		}
	}
	if budget < int64(logTailChunk) {
		budget = int64(logTailChunk)
	}
	if budget > int64(logTailMaxBudget) {
		budget = int64(logTailMaxBudget)
	}
	if budget > size {
		budget = size
	}
	return budget
}

// indexLogBreak returns the offset of the first line end in data, or -1.
func indexLogBreak(data []byte, unit int, order string) int {
	if unit == 1 {
		return bytes.IndexByte(data, '\n')
	}
	for i := 0; i+1 < len(data); i += 2 {
		if order == "LE" && data[i] == '\n' && data[i+1] == 0 || order == "BE" && data[i] == 0 && data[i+1] == '\n' {
			return i
		}
	}
	return -1
}

// decodeLogWindow turns the window into UTF-8 and names its encoding.
func decodeLogWindow(data []byte, unit int, order string, atStart bool) (string, string) {
	if unit == 2 {
		units := make([]uint16, len(data)/2)
		for i := range units {
			if order == "LE" {
				units[i] = uint16(data[2*i]) | uint16(data[2*i+1])<<8
			} else {
				units[i] = uint16(data[2*i])<<8 | uint16(data[2*i+1])
			}
		}
		return string(utf16.Decode(units)), "UTF-16" + order
	}
	if atStart {
		// A UTF-8 byte order mark, as DecodeText drops it.
		data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	}
	if len(data) == 0 || utf8.Valid(data) {
		return string(data), "UTF-8"
	}
	enc := "ANSI/GBK"
	if mixedLogEncodings(data) {
		enc = "混合"
	}
	// The system's code page, line by line when old GBK entries sit under
	// UTF-8 ones; see netcfg.DecodeText.
	return netcfg.DecodeText(data), enc
}

// mixedLogEncodings reports whether data holds both a line of valid UTF-8
// with CJK characters and a line that is not valid UTF-8: the shape of a log
// the batch script wrote in GBK and this app appended to in UTF-8.
func mixedLogEncodings(data []byte) bool {
	cjk, invalid := false, false
	for _, line := range bytes.Split(data, []byte("\n")) {
		if !utf8.Valid(line) {
			invalid = true
		} else if hasCJKBytes(line) {
			cjk = true
		}
	}
	return cjk && invalid
}

// hasCJKBytes reports whether valid UTF-8 bytes hold a CJK ideograph, CJK
// punctuation or a full-width form.
func hasCJKBytes(b []byte) bool {
	for _, r := range string(b) {
		if r >= 0x4E00 && r <= 0x9FFF || r >= 0x3000 && r <= 0x303F || r >= 0xFF00 && r <= 0xFFEF {
			return true
		}
	}
	return false
}

// cutLogLine cuts a line longer than the display length, saying how long it
// was; ok is false for a line that fits. The line is scanned, never turned
// into a rune slice: a line of many megabytes is cut without a copy of it.
func cutLogLine(line string) (string, bool) {
	total := utf8.RuneCountInString(line)
	if total <= logMaxLineRunes {
		return line, false
	}
	n := 0
	for i := range line {
		if n == logMaxLineRunes {
			cut := strings.TrimSuffix(line[:i], "\uFFFD")
			return fmt.Sprintf("%s…（超长行已截断，原长 %d 字符）", cut, total), true
		}
		n++
	}
	return line, false
}

// sizeText renders a size for a message: MB, KB or bytes.
func sizeText(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d 字节", n)
	}
}

// ReadWholeLog reads the whole log as UTF-8 with CRLF line ends normalized
// and the trailing line breaks dropped, for exporting it. A file larger than
// logWholeMaxBytes is refused: the error says so. A missing file is "".
func (s *Store) ReadWholeLog() (string, error) {
	logReadMu.Lock()
	defer logReadMu.Unlock()
	f, err := os.Open(s.LogPath())
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	if st.IsDir() {
		return "", fmt.Errorf("%s 是一个目录，不是日志文件", s.LogPath())
	}
	if st.Size() > int64(logWholeMaxBytes) {
		return "", fmt.Errorf("日志文件有 %s，超过 %s 的复制上限，请直接打开该文件", sizeText(st.Size()), sizeText(int64(logWholeMaxBytes)))
	}
	raw, err := io.ReadAll(f)
	if err != nil {
		return "", err
	}
	text := strings.ReplaceAll(netcfg.DecodeText(raw), "\r\n", "\n")
	return strings.TrimRight(text, "\n"), nil
}

// rememberTail keeps the result of the last read for LastLogTail.
func (s *Store) rememberTail(tail LogTail) { s.lastTail = &tail }

// failedTail remembers a read that failed and returns it with the error.
func (s *Store) failedTail(tail LogTail, err error) (LogTail, error) {
	tail.Err = err.Error()
	s.rememberTail(tail)
	return tail, err
}

// LastLogTail returns what the last ReadLogTail or ReadRecentLog on this
// store found, for a view that keeps only the text; ok is false before the
// first read.
func (s *Store) LastLogTail() (LogTail, bool) {
	if s.lastTail == nil {
		return LogTail{}, false
	}
	return *s.lastTail, true
}

// countLogRead counts the bytes read, for the tests that check a read stays bounded.
func (s *Store) countLogRead(n int) {
	if s.countLogReads != nil {
		s.countLogReads(n)
	}
}
