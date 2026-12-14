package store

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"netshift/internal/netcfg"
)

// ErrLogEmpty reports a log source that does not exist or has no content to
// export. Missing and empty logs are not an error for tail reads, but a file
// export with nothing to write must not create or replace a target.
var ErrLogEmpty = errors.New("日志文件不存在或为空")

// The export stream reads the source in bounded chunks. Tests shrink the
// chunk to force multibyte characters, CRLF pairs and lines across chunk
// boundaries; the line cap bounds memory for pathological single lines.
var (
	logExportChunk        = 64 << 10
	logExportMaxLineBytes = 16 << 20
)

const (
	logExportPrefixLines = 256
	logExportPrefixBytes = 256 << 10
)

// LogExportOptions carries the cancellation boundary for a streaming export.
// Progress is called after each raw chunk read; returning an error aborts the
// export before the temporary file is committed.
type LogExportOptions struct {
	Progress func(processedBytes int64) error
}

// LogExportResult summarizes a streaming export.
type LogExportResult struct {
	SourceBytes   int64
	ExportedBytes int64
	Lines         int
	Matched       int
	Total         int
	Filtered      bool
	Encoding      string
}

// logExportWriter is a small fixed-buffer writer over the exclusive temporary
// file. Mark/TrimTo make filtered record decisions without holding whole
// records in memory: an unmatched record is rolled back in the buffer or by
// truncating the temporary file to its earlier logical position.
type logExportWriter struct {
	f         *os.File
	buf       []byte
	fileBytes int64
}

func newLogExportWriter(f *os.File) *logExportWriter {
	return &logExportWriter{f: f, buf: make([]byte, 0, logExportChunk)}
}

func (w *logExportWriter) pos() int64 { return w.fileBytes + int64(len(w.buf)) }

func (w *logExportWriter) flush() error {
	if len(w.buf) == 0 {
		return nil
	}
	n, err := w.f.Write(w.buf)
	w.fileBytes += int64(n)
	if err != nil {
		return err
	}
	if n != len(w.buf) {
		return io.ErrShortWrite
	}
	w.buf = w.buf[:0]
	return nil
}

func (w *logExportWriter) writeString(s string) error {
	for len(s) > 0 {
		if len(s) >= cap(w.buf) {
			if err := w.flush(); err != nil {
				return err
			}
			n, err := w.f.WriteString(s)
			w.fileBytes += int64(n)
			if err != nil {
				return err
			}
			if n != len(s) {
				return io.ErrShortWrite
			}
			return nil
		}
		space := cap(w.buf) - len(w.buf)
		if space == 0 {
			if err := w.flush(); err != nil {
				return err
			}
			continue
		}
		if len(s) <= space {
			w.buf = append(w.buf, s...)
			return nil
		}
		w.buf = append(w.buf, s[:space]...)
		s = s[space:]
		if err := w.flush(); err != nil {
			return err
		}
	}
	return nil
}

func (w *logExportWriter) writeByte(b byte) error {
	if len(w.buf) >= cap(w.buf) {
		if err := w.flush(); err != nil {
			return err
		}
	}
	w.buf = append(w.buf, b)
	return nil
}

// trimTo rolls the logical output back to pos: buffered bytes after pos are
// dropped, and if pos lies in the flushed part of the temporary file, the
// file is truncated back to it. Bytes before pos, whether buffered or already
// flushed, are preserved.
func (w *logExportWriter) trimTo(pos int64) error {
	if pos >= w.pos() {
		return nil
	}
	if pos < 0 {
		pos = 0
	}
	if pos >= w.fileBytes {
		w.buf = w.buf[:int(pos-w.fileBytes)]
		return nil
	}
	if err := w.f.Truncate(pos); err != nil {
		return err
	}
	if _, err := w.f.Seek(pos, io.SeekStart); err != nil {
		return err
	}
	w.fileBytes = pos
	w.buf = w.buf[:0]
	return nil
}

// exportEncoding classifies the source log as it is decoded line by line.
type exportEncoding struct {
	kind string // set for UTF-16; empty means byte-oriented
	bad  bool
	cjk  bool
}

func (e *exportEncoding) decodeLine(raw []byte) string {
	if utf8.Valid(raw) {
		if !e.cjk && hasCJKBytes(raw) {
			e.cjk = true
		}
		return string(raw)
	}
	e.bad = true
	return netcfg.DecodeText(raw)
}

func (e *exportEncoding) name() string {
	if e.kind != "" {
		return e.kind
	}
	if e.bad {
		if e.cjk {
			return "混合"
		}
		return "ANSI/GBK"
	}
	return "UTF-8"
}

// ExportLog streams the whole log through dst, writing UTF-8 with a byte
// order mark. It never loads the whole file or whole records into memory: the
// source is read in bounded chunks, lines are decoded without splitting
// multibyte or UTF-16 units, and the fixed-size temporary-file writer rolls
// back unmatched records when a filter is active. The output keeps the old
// export shape: CRLF becomes LF and trailing line breaks are dropped. The
// caller owns dst and removes it on error, cancellation or stale work.
func (s *Store) ExportLog(dst *os.File, filter LogFilter, opts LogExportOptions) (LogExportResult, error) {
	var res LogExportResult
	if dst == nil {
		return res, errors.New("导出目标为空")
	}
	progress := func(n int64) error {
		if opts.Progress == nil {
			return nil
		}
		return opts.Progress(n)
	}
	if err := progress(0); err != nil {
		return res, err
	}
	f, err := os.Open(s.LogPath())
	if err != nil {
		if os.IsNotExist(err) {
			return res, ErrLogEmpty
		}
		return res, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return res, err
	}
	if st.IsDir() {
		return res, fmt.Errorf("%s 是一个目录，不是日志文件", s.LogPath())
	}
	res.SourceBytes = st.Size()
	if st.Size() == 0 {
		return res, ErrLogEmpty
	}
	w := newLogExportWriter(dst)
	if err := w.writeString("\ufeff"); err != nil {
		return res, err
	}
	enc := &exportEncoding{}
	filtered := filter.Active()
	res.Filtered = filtered
	var sink func(line string, terminated bool) error
	var parser *logExportRecordParser
	var lastNonNL int64
	var newlineCount, linesAtContent int
	if filtered {
		parser = newLogExportRecordParser(w, filter)
		pendingEmpty := 0
		sink = func(line string, terminated bool) error {
			if line == "" && terminated {
				pendingEmpty++
				return nil
			}
			for pendingEmpty > 0 {
				if err := parser.feedLine(""); err != nil {
					return err
				}
				pendingEmpty--
			}
			return parser.feedLine(line)
		}
	} else {
		lastNonNL = w.pos()
		sink = func(line string, terminated bool) error {
			if line != "" {
				if err := w.writeString(line); err != nil {
					return err
				}
				lastNonNL = w.pos()
				linesAtContent = newlineCount + 1
			}
			if terminated {
				if err := w.writeByte('\n'); err != nil {
					return err
				}
				newlineCount++
			}
			return nil
		}
	}
	readBytes, streamErr := streamLogLines(f, enc, sink, progress)
	if streamErr != nil {
		return res, streamErr
	}
	res.SourceBytes = readBytes
	if filtered {
		if err := parser.finish(); err != nil {
			return res, err
		}
		res.Matched, res.Total, res.Lines = parser.matched, parser.total, parser.outputLines
	} else {
		if err := w.trimTo(lastNonNL); err != nil {
			return res, err
		}
		res.Lines = linesAtContent
		if res.Lines == 0 {
			return res, ErrLogEmpty
		}
	}
	if err := w.flush(); err != nil {
		return res, err
	}
	res.Encoding = enc.name()
	res.ExportedBytes = w.pos()
	return res, nil
}

// streamLogLines decodes the open log into normalized text lines (without
// line endings; a trailing \r before \n is dropped), handling UTF-8 BOM,
// UTF-16LE/BE BOM, GBK and mixed GBK/UTF-8 lines across arbitrary chunk
// boundaries.
func streamLogLines(f *os.File, enc *exportEncoding, sink func(string, bool) error, progress func(int64) error) (int64, error) {
	var probe [3]byte
	n, err := io.ReadFull(f, probe[:])
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return 0, err
	}
	prefix := append([]byte(nil), probe[:n]...)
	processed := int64(n)
	if err := progress(processed); err != nil {
		return processed, err
	}
	unit, little := 1, false
	switch {
	case n >= 2 && prefix[0] == 0xFF && prefix[1] == 0xFE:
		unit, little, enc.kind = 2, true, "UTF-16LE"
		prefix = prefix[2:]
	case n >= 2 && prefix[0] == 0xFE && prefix[1] == 0xFF:
		unit, little, enc.kind = 2, false, "UTF-16BE"
		prefix = prefix[2:]
	case n >= 3 && prefix[0] == 0xEF && prefix[1] == 0xBB && prefix[2] == 0xBF:
		prefix = prefix[3:]
	}
	chunk := logExportChunk
	if chunk < 1 {
		chunk = 1
	}
	if unit == 2 {
		return streamUTF16Lines(f, prefix, little, chunk, enc, sink, progress, processed)
	}
	pending := prefix
	buf := make([]byte, chunk)
	for {
		n, rerr := f.Read(buf)
		if n > 0 {
			processed += int64(n)
			if err := progress(processed); err != nil {
				return processed, err
			}
			pending = append(pending, buf[:n]...)
			start := 0
			for {
				idx := bytes.IndexByte(pending[start:], '\n')
				if idx < 0 {
					break
				}
				end := start + idx
				raw := pending[start:end]
				if len(raw) > 0 && raw[len(raw)-1] == '\r' {
					raw = raw[:len(raw)-1]
				}
				if err := sink(enc.decodeLine(raw), true); err != nil {
					return processed, err
				}
				start = end + 1
			}
			if start > 0 {
				copy(pending, pending[start:])
				pending = pending[:len(pending)-start]
			}
			if len(pending) > logExportMaxLineBytes {
				return processed, fmt.Errorf("日志单行超过 %s 的导出缓冲上限", sizeText(int64(logExportMaxLineBytes)))
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return processed, rerr
		}
	}
	if len(pending) > 0 {
		if err := sink(enc.decodeLine(pending), false); err != nil {
			return processed, err
		}
	}
	return processed, nil
}

func streamUTF16Lines(f *os.File, prefix []byte, little bool, chunk int, enc *exportEncoding, sink func(string, bool) error, progress func(int64) error, processed int64) (int64, error) {
	unitAt := func(b []byte, i int) uint16 {
		if little {
			return uint16(b[i]) | uint16(b[i+1])<<8
		}
		return uint16(b[i])<<8 | uint16(b[i+1])
	}
	carry := append([]byte(nil), prefix...)
	line := make([]byte, 0, 256)
	process := func() error {
		i := 0
		for i+1 < len(carry) {
			u := unitAt(carry, i)
			if u == 0x000A {
				if len(line) >= 2 && unitAt(line, len(line)-2) == 0x000D {
					line = line[:len(line)-2]
				}
				units := make([]uint16, 0, len(line)/2)
				for j := 0; j+1 < len(line); j += 2 {
					units = append(units, unitAt(line, j))
				}
				if err := sink(string(utf16.Decode(units)), true); err != nil {
					return err
				}
				line = line[:0]
			} else {
				line = append(line, carry[i], carry[i+1])
			}
			i += 2
		}
		if i < len(carry) {
			copy(carry, carry[i:])
			carry = carry[:len(carry)-i]
		} else {
			carry = carry[:0]
		}
		if len(line) > logExportMaxLineBytes {
			return fmt.Errorf("日志单行超过 %s 的导出缓冲上限", sizeText(int64(logExportMaxLineBytes)))
		}
		return nil
	}
	if err := process(); err != nil {
		return processed, err
	}
	buf := make([]byte, chunk)
	for {
		n, rerr := f.Read(buf)
		if n > 0 {
			processed += int64(n)
			if err := progress(processed); err != nil {
				return processed, err
			}
			carry = append(carry, buf[:n]...)
			if err := process(); err != nil {
				return processed, err
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return processed, rerr
		}
	}
	// A trailing odd byte is dropped, as ReadLogTail does for UTF-16.
	if len(line) >= 2 {
		units := make([]uint16, 0, len(line)/2)
		for j := 0; j+1 < len(line); j += 2 {
			units = append(units, unitAt(line, j))
		}
		if err := sink(string(utf16.Decode(units)), false); err != nil {
			return processed, err
		}
	}
	return processed, nil
}

type logExportFields struct {
	date, adapter, operation    string
	hasTarget, hasNext, hasSite bool
	hasIP, hasMethod            bool
}

func (f *logExportFields) add(line string) {
	trim := strings.TrimSpace(line)
	field := func(label string) string {
		i := strings.Index(trim, label)
		if i < 0 {
			return ""
		}
		return strings.TrimSpace(trim[i+len(label):])
	}
	if f.date == "" && strings.Contains(trim, "时间：") {
		f.date = field("时间：")
	}
	if f.adapter == "" && strings.Contains(trim, "网卡：") {
		f.adapter = field("网卡：")
	}
	if f.operation == "" && strings.Contains(trim, "操作：") {
		f.operation = field("操作：")
	}
	if strings.Contains(line, "目标网段：") {
		f.hasTarget = true
	}
	if strings.Contains(line, "下一跳网关：") {
		f.hasNext = true
	}
	if strings.Contains(line, "项目地点：") {
		f.hasSite = true
	}
	if strings.Contains(line, "IP地址：") {
		f.hasIP = true
	}
	if strings.Contains(line, "获取方式：") {
		f.hasMethod = true
	}
}

func (f *logExportFields) operationValue() string {
	if f.operation != "" {
		return f.operation
	}
	switch {
	case f.hasTarget || f.hasNext:
		return "内网分流路由"
	case f.hasSite || f.hasIP || f.hasMethod:
		return "应用配置"
	}
	return ""
}

// logExportRecordParser keeps the record splitting and filtering rules of
// splitLogRecords/FilterLogText while streaming lines into the temporary
// writer. Structured entries are written tentatively between a mark and the
// closing rule and rolled back when they do not match.
type logExportRecordParser struct {
	w                 *logExportWriter
	date, adapter, op string

	matched, total, outputLines int

	inStructured bool
	recordMark   int64
	recordLines  int
	fields       logExportFields

	pendingRule     bool
	pendingRuleLine string

	prefix      []string
	prefixBytes int

	sawStructured bool
}

func newLogExportRecordParser(w *logExportWriter, filter LogFilter) *logExportRecordParser {
	return &logExportRecordParser{
		w:       w,
		date:    strings.ToLower(strings.TrimSpace(filter.Date)),
		adapter: strings.ToLower(strings.TrimSpace(filter.Adapter)),
		op:      strings.ToLower(strings.TrimSpace(filter.Operation)),
	}
}

func (p *logExportRecordParser) matches() bool {
	if p.date != "" && !strings.Contains(strings.ToLower(p.fields.date), p.date) {
		return false
	}
	if p.adapter != "" && !strings.Contains(strings.ToLower(p.fields.adapter), p.adapter) {
		return false
	}
	if p.op != "" && !strings.Contains(strings.ToLower(p.fields.operationValue()), p.op) {
		return false
	}
	return true
}

func (p *logExportRecordParser) startRecord(first string) error {
	p.recordMark = p.w.pos()
	p.recordLines = 0
	p.fields = logExportFields{}
	if p.matched > 0 {
		if err := p.w.writeByte('\n'); err != nil {
			return err
		}
	}
	return p.writeRecordLine(first)
}

func (p *logExportRecordParser) writeRecordLine(line string) error {
	if p.recordLines > 0 {
		if err := p.w.writeByte('\n'); err != nil {
			return err
		}
	}
	if err := p.w.writeString(line); err != nil {
		return err
	}
	p.recordLines++
	p.fields.add(line)
	return nil
}

func (p *logExportRecordParser) finishRecord() error {
	p.total++
	if p.matches() {
		p.matched++
		p.outputLines += p.recordLines
	} else if err := p.w.trimTo(p.recordMark); err != nil {
		return err
	}
	p.recordLines = 0
	p.fields = logExportFields{}
	return nil
}

func (p *logExportRecordParser) emitSingleLine(line string) error {
	if err := p.startRecord(line); err != nil {
		return err
	}
	return p.finishRecord()
}

func (p *logExportRecordParser) emitLines(lines []string) error {
	if len(lines) == 0 {
		return nil
	}
	if err := p.startRecord(lines[0]); err != nil {
		return err
	}
	for _, line := range lines[1:] {
		if err := p.writeRecordLine(line); err != nil {
			return err
		}
	}
	return p.finishRecord()
}

func (p *logExportRecordParser) flushPrefixLines() error {
	lines := p.prefix
	p.prefix = nil
	p.prefixBytes = 0
	for _, line := range lines {
		if err := p.emitSingleLine(line); err != nil {
			return err
		}
	}
	return nil
}

func (p *logExportRecordParser) clearPrefix() {
	p.prefix = nil
	p.prefixBytes = 0
}

func (p *logExportRecordParser) feedLine(line string) error {
	if strings.TrimSpace(line) == logRuleLine {
		return p.feedRule(line)
	}
	return p.feedContent(line)
}

func (p *logExportRecordParser) feedRule(line string) error {
	if p.inStructured {
		if err := p.writeRecordLine(line); err != nil {
			return err
		}
		p.inStructured = false
		p.sawStructured = true
		return p.finishRecord()
	}
	if len(p.prefix) > 0 {
		if p.pendingRule {
			lines := append(append([]string(nil), p.prefix...), p.pendingRuleLine)
			p.clearPrefix()
			p.pendingRule = false
			p.pendingRuleLine = ""
			if err := p.emitLines(lines); err != nil {
				return err
			}
			p.sawStructured = true
		}
		p.pendingRule = true
		p.pendingRuleLine = line
		return nil
	}
	p.pendingRule = true
	p.pendingRuleLine = line
	return nil
}

func (p *logExportRecordParser) feedContent(line string) error {
	if p.inStructured {
		return p.writeRecordLine(line)
	}
	if p.pendingRule {
		if len(p.prefix) > 0 {
			if err := p.flushPrefixLines(); err != nil {
				return err
			}
		}
		ruleLine := p.pendingRuleLine
		p.pendingRule = false
		p.pendingRuleLine = ""
		if err := p.startRecord(ruleLine); err != nil {
			return err
		}
		if err := p.writeRecordLine(line); err != nil {
			return err
		}
		p.inStructured = true
		p.sawStructured = true
		return nil
	}
	if !p.sawStructured {
		p.prefix = append(p.prefix, line)
		p.prefixBytes += len(line) + 1
		if len(p.prefix) > logExportPrefixLines || p.prefixBytes > logExportPrefixBytes {
			if err := p.flushPrefixLines(); err != nil {
				return err
			}
			p.sawStructured = true
		}
		return nil
	}
	return p.emitSingleLine(line)
}

func (p *logExportRecordParser) finish() error {
	if p.inStructured {
		p.inStructured = false
		if err := p.finishRecord(); err != nil {
			return err
		}
	}
	if len(p.prefix) > 0 {
		if p.pendingRule {
			lines := append(append([]string(nil), p.prefix...), p.pendingRuleLine)
			p.clearPrefix()
			p.pendingRule = false
			p.pendingRuleLine = ""
			return p.emitLines(lines)
		}
		return p.flushPrefixLines()
	}
	return nil
}
