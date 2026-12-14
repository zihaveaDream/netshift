package store

import (
	"bufio"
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

// ExportLog streams the whole log through an empty read/write temp file dst, writing UTF-8 with a byte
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
	var lastRead int64
	progress := func(n int64) error {
		lastRead = n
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
	target, err := dst.Stat()
	if err != nil {
		return res, err
	}
	if os.SameFile(st, target) {
		return res, errors.New("导出目标是源日志文件")
	}
	if !target.Mode().IsRegular() || target.Size() != 0 {
		return res, errors.New("日志导出需要空的临时文件")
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
		parser.check = func() error { return progress(lastRead) }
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
	// 以打开时的长度为界。追加的记录留到下次导出，提前截断则中止发布。
	readBytes, streamErr := streamLogLines(io.LimitReader(f, st.Size()), enc, sink, progress)
	if streamErr != nil {
		return res, streamErr
	}
	if readBytes != st.Size() {
		return res, fmt.Errorf("导出期间源日志已缩短：%w", io.ErrUnexpectedEOF)
	}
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
	if err := progress(readBytes); err != nil {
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
func streamLogLines(f io.Reader, enc *exportEncoding, sink func(string, bool) error, progress func(int64) error) (int64, error) {
	var probe [3]byte
	n, err := io.ReadFull(f, probe[:])
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return 0, err
	}
	prefix := append([]byte(nil), probe[:n]...)
	processed := int64(n)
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
	// 文件可能只有探测区的几个字节，探测区本身也要按行切分。
	f = io.MultiReader(bytes.NewReader(prefix), f)
	processed -= int64(len(prefix))
	var pending []byte
	buf := make([]byte, chunk)
	scanned := 0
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
				idx := bytes.IndexByte(pending[scanned:], '\n')
				if idx < 0 {
					break
				}
				end := scanned + idx
				raw := pending[start:end]
				if len(raw) > 0 && raw[len(raw)-1] == '\r' {
					raw = raw[:len(raw)-1]
				}
				if len(raw) > logExportMaxLineBytes {
					return processed, fmt.Errorf("日志单行超过 %s 的导出缓冲上限", sizeText(int64(logExportMaxLineBytes)))
				}
				if err := sink(enc.decodeLine(raw), true); err != nil {
					return processed, err
				}
				start = end + 1
				scanned = start
			}
			if start > 0 {
				copy(pending, pending[start:])
				pending = pending[:len(pending)-start]
			}
			scanned = len(pending)
			if len(pending) > logExportMaxLineBytes && !(len(pending) == logExportMaxLineBytes+1 && pending[len(pending)-1] == '\r') {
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
		if len(pending) > logExportMaxLineBytes {
			return processed, fmt.Errorf("日志单行超过 %s 的导出缓冲上限", sizeText(int64(logExportMaxLineBytes)))
		}
		if err := sink(enc.decodeLine(pending), false); err != nil {
			return processed, err
		}
	}
	return processed, nil
}

func streamUTF16Lines(f io.Reader, prefix []byte, little bool, chunk int, enc *exportEncoding, sink func(string, bool) error, progress func(int64) error, processed int64) (int64, error) {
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
				if len(line) > logExportMaxLineBytes && !(len(line) <= logExportMaxLineBytes+2 && u == 0x000D) {
					return fmt.Errorf("日志单行超过 %s 的导出缓冲上限", sizeText(int64(logExportMaxLineBytes)))
				}
			}
			i += 2
		}
		if i < len(carry) {
			copy(carry, carry[i:])
			carry = carry[:len(carry)-i]
		} else {
			carry = carry[:0]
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
	if len(carry) > 0 {
		return processed, fmt.Errorf("UTF-16 日志末尾不完整：%w", io.ErrUnexpectedEOF)
	}
	if len(line) > logExportMaxLineBytes {
		return processed, fmt.Errorf("日志单行超过 %s 的导出缓冲上限", sizeText(int64(logExportMaxLineBytes)))
	}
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
	switch {
	case strings.Contains(trim, "时间："):
		if f.date == "" {
			f.date = field("时间：")
		}
	case strings.Contains(trim, "网卡："):
		if f.adapter == "" {
			f.adapter = field("网卡：")
		}
	case strings.Contains(trim, "操作："):
		if f.operation == "" {
			f.operation = field("操作：")
		}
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

	check func() error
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

// 非分隔行直到读到下一条分隔线的后一行，才能判断是一条缺首行的
// 记录还是多条普通日志。借用导出临时文件暂存，避免按行数猜测或无限缓存。
func (p *logExportRecordParser) finishPlain() error {
	if p.recordLines == 0 {
		return nil
	}
	if p.recordLines == 1 {
		return p.finishRecord()
	}
	if err := p.w.flush(); err != nil {
		return err
	}
	start := p.recordMark
	if p.matched > 0 {
		start++
	}
	rd := bufio.NewReader(io.NewSectionReader(p.w.f, start, p.w.pos()-start))
	pos := p.recordMark
	for i := 0; i < p.recordLines; i++ {
		if i%256 == 0 && p.check != nil {
			if err := p.check(); err != nil {
				return err
			}
		}
		line, err := rd.ReadString('\n')
		if err != nil && err != io.EOF {
			return err
		}
		line = strings.TrimSuffix(line, "\n")
		p.total++
		p.fields = logExportFields{}
		p.fields.add(line)
		if !p.matches() {
			continue
		}
		// 只向已读过的位置压缩；WriteAt 不改变读取游标。
		if p.matched > 0 {
			line = "\n" + line
		}
		n, err := p.w.f.WriteAt([]byte(line), pos)
		if err != nil {
			return err
		}
		pos += int64(n)
		p.matched++
		p.outputLines++
	}
	p.recordLines = 0
	p.fields = logExportFields{}
	return p.w.trimTo(pos)
}

func (p *logExportRecordParser) feedLine(line string) error {
	rule := strings.TrimSpace(line) == logRuleLine
	if p.inStructured {
		if err := p.writeRecordLine(line); err != nil {
			return err
		}
		if !rule {
			return nil
		}
		p.inStructured = false
		return p.finishRecord()
	}
	if rule {
		if p.pendingRule && p.recordLines > 0 {
			if err := p.writeRecordLine(p.pendingRuleLine); err != nil {
				return err
			}
			if err := p.finishRecord(); err != nil {
				return err
			}
		}
		p.pendingRule = true
		p.pendingRuleLine = line
		return nil
	}
	if p.pendingRule {
		if err := p.finishPlain(); err != nil {
			return err
		}
		if err := p.startRecord(p.pendingRuleLine); err != nil {
			return err
		}
		p.pendingRule = false
		p.pendingRuleLine = ""
		p.inStructured = true
	}
	if p.recordLines == 0 {
		return p.startRecord(line)
	}
	return p.writeRecordLine(line)
}

func (p *logExportRecordParser) finish() error {
	if p.recordLines == 0 {
		return nil
	}
	if p.pendingRule {
		if err := p.writeRecordLine(p.pendingRuleLine); err != nil {
			return err
		}
		return p.finishRecord()
	}
	if p.inStructured {
		return p.finishRecord()
	}
	return p.finishPlain()
}
