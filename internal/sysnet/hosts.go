package sysnet

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"netshift/internal/netcfg"
)

// ErrHostsChanged is returned when the on-disk hosts file changed since it
// was loaded (or last saved). The save is refused so the external change is
// never overwritten and the draft stays in memory.
var ErrHostsChanged = errors.New("hosts 文件已被外部修改，未覆盖；请先重新读取后再保存")

// ErrHostsBackupChanged reports that the selected backup changed after the
// user's confirmation snapshot, so the restore is refused.
var ErrHostsBackupChanged = errors.New("所选 hosts 备份在确认后发生变化，未恢复")

// ErrHostsPublishedVerify reports that the replacement was published to the
// target but the post-publish read-back failed. Unlike pre-publish failures,
// the target file has already changed and callers must not claim it is intact.
var ErrHostsPublishedVerify = errors.New("hosts 文件已发布，但发布后回读校验失败")

// HostsFingerprint freezes the identity and content of a hosts file or
// backup. Fingerprints are compared before publishing so an external change
// made after load/confirmation is never overwritten.
type HostsFingerprint struct {
	Exists  bool
	Regular bool
	Size    int64
	SHA256  [32]byte
}

// Equal reports whether two fingerprints describe the same file state.
func (f HostsFingerprint) Equal(other HostsFingerprint) bool {
	return f.Exists == other.Exists && f.Regular == other.Regular && f.Size == other.Size && f.SHA256 == other.SHA256
}

// inspectHostsFile reads path only when it is a regular file. A missing path
// yields a zero Exists fingerprint; a symlink/directory yields Exists=true,
// Regular=false so callers can reject it without following the link.
func inspectHostsFile(path string) ([]byte, HostsFingerprint, error) {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, HostsFingerprint{}, nil
		}
		return nil, HostsFingerprint{}, err
	}
	if !info.Mode().IsRegular() {
		return nil, HostsFingerprint{Exists: true, Regular: false, Size: info.Size()}, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, HostsFingerprint{}, err
	}
	return raw, HostsFingerprint{Exists: true, Regular: true, Size: int64(len(raw)), SHA256: sha256.Sum256(raw)}, nil
}

// FingerprintHostsFile returns the current content fingerprint of path. A
// missing file is not an error (Exists false); a directory or symlink is
// rejected as not a regular file.
func FingerprintHostsFile(path string) (HostsFingerprint, error) {
	if path == "" {
		path = DefaultHostsPath()
	}
	_, fp, err := inspectHostsFile(path)
	if err != nil {
		return HostsFingerprint{}, err
	}
	if fp.Exists && !fp.Regular {
		return fp, fmt.Errorf("%s 不是常规文件", path)
	}
	return fp, nil
}

// DefaultHostsPath returns the Windows system hosts file path.
func DefaultHostsPath() string {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	return filepath.Join(root, "System32", "drivers", "etc", "hosts")
}

// HostEntry is one parsed mapping row in a hosts file.
type HostEntry struct {
	Enabled bool
	IP      string
	Host    string
	Comment string
	lineIdx int // 原始行号；新行使用互不重复的负数，避免保存期间增删导致身份错位。

	// Original values when loaded, so unedited lines keep their exact bytes
	// and the diff preview knows what changed. New entries have hasOrig false.
	hasOrig     bool
	origEnabled bool
	origIP      string
	origHost    string
	origComment string
}

type hostEncoding int

const (
	encUTF8 hostEncoding = iota
	encUTF8BOM
	encUTF16LE
	encUTF16BE
	encANSI
	encMixed
)

type hostLine struct {
	text      string
	ending    string
	rawLine   []byte
	rawEnding []byte
	rawOK     bool
	deleted   bool
}

// HostFile keeps all original lines intact so toggling or adding mappings
// never destroys existing user comments or formatting. Unedited lines keep
// their original raw bytes/encoding, comments (including multiple domains),
// and individual line endings.
type HostFile struct {
	Path    string
	Entries []HostEntry

	lines       []hostLine
	origEntries []HostEntry
	encoding    hostEncoding
	newline     string
	nextAdded   int

	baselineValid  bool
	baselineExists bool
	baselineSize   int64
	baselineHash   [32]byte
}

// HostDiff describes one change between the loaded file and the current
// draft. Before/After are the display lines (unedited original text or
// formatted entry).
type HostDiff struct {
	Kind    HostDiffKind
	LineIdx int
	Before  string
	After   string
}

type HostDiffKind int

const (
	DiffAdded HostDiffKind = iota
	DiffRemoved
	DiffEnabled
	DiffDisabled
	DiffModified
)

func (k HostDiffKind) String() string {
	switch k {
	case DiffAdded:
		return "新增"
	case DiffRemoved:
		return "删除"
	case DiffEnabled:
		return "启用"
	case DiffDisabled:
		return "停用"
	default:
		return "修改"
	}
}

// HostDuplicate reports a domain that appears in more than one host field
// (case-insensitive), including multiple domains on one line.
type HostDuplicate struct {
	Domain  string
	Indices []int
	Enabled int
}

// HostGroup is one project group of entries (project taken from the comment).
type HostGroup struct {
	Project string
	Count   int
	Enabled int
}

// LoadHosts reads and parses a hosts file. The original bytes and encoding are
// remembered for the external-change check and for writing back in the same
// encoding.
func LoadHosts(path string) (*HostFile, error) {
	if path == "" {
		path = DefaultHostsPath()
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取 hosts 文件失败：%w", err)
	}
	hf := parseHostsRaw(path, raw, detectHostEncoding(raw), true)
	hf.baselineValid = true
	hf.baselineExists = true
	hf.baselineSize = int64(len(raw))
	hf.baselineHash = sha256.Sum256(raw)
	return hf, nil
}

// ParseHosts parses hosts file content into a HostFile preserving raw lines.
// The content is treated as decoded text (no backing file baseline).
func ParseHosts(path, content string) *HostFile {
	content = strings.TrimPrefix(content, "\ufeff")
	hf := parseHostsText(path, content, encUTF8)
	return hf
}

func detectHostEncoding(raw []byte) hostEncoding {
	switch {
	case len(raw) >= 2 && raw[0] == 0xFF && raw[1] == 0xFE:
		return encUTF16LE
	case len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF:
		return encUTF16BE
	case len(raw) >= 3 && raw[0] == 0xEF && raw[1] == 0xBB && raw[2] == 0xBF:
		return encUTF8BOM
	case utf8.Valid(raw):
		return encUTF8
	}
	// Mixed GBK and UTF-8 lines: a valid UTF-8 line with CJK content plus a
	// line that is not valid UTF-8; otherwise it is one ANSI code page.
	cjk, invalid := false, false
	for _, line := range bytes.Split(raw, []byte("\n")) {
		if !utf8.Valid(line) {
			invalid = true
		} else if hasCJKBytes(line) {
			cjk = true
		}
	}
	if cjk && invalid {
		return encMixed
	}
	return encANSI
}

func hasCJKBytes(b []byte) bool {
	for _, r := range string(b) {
		if r >= 0x4E00 && r <= 0x9FFF || r >= 0x3000 && r <= 0x303F || r >= 0xFF00 && r <= 0xFFEF {
			return true
		}
	}
	return false
}

type splitTextLine struct {
	text   string
	ending string
}

type splitRawLine struct {
	line   []byte
	ending []byte
}

func splitHostText(text string) ([]splitTextLine, string) {
	var lines []splitTextLine
	crlf, lf := 0, 0
	for len(text) > 0 {
		i := strings.IndexByte(text, '\n')
		if i < 0 {
			lines = append(lines, splitTextLine{text: text})
			break
		}
		line := text[:i]
		ending := "\n"
		if strings.HasSuffix(line, "\r") {
			line = line[:len(line)-1]
			ending = "\r\n"
			crlf++
		} else {
			lf++
		}
		lines = append(lines, splitTextLine{text: line, ending: ending})
		text = text[i+1:]
	}
	if len(lines) == 0 {
		lines = append(lines, splitTextLine{})
	}
	dominant := "\r\n"
	if crlf == 0 && lf > 0 {
		dominant = "\n"
	} else if crlf > 0 && lf > crlf {
		dominant = "\n"
	}
	return lines, dominant
}

func splitRawHostLines(raw []byte) []splitRawLine {
	var lines []splitRawLine
	for len(raw) > 0 {
		i := bytes.IndexByte(raw, '\n')
		if i < 0 {
			lines = append(lines, splitRawLine{line: raw})
			break
		}
		line := raw[:i]
		ending := raw[i : i+1]
		if bytes.HasSuffix(line, []byte("\r")) {
			line = line[:len(line)-1]
			ending = raw[i-1 : i+1]
		}
		lines = append(lines, splitRawLine{line: append([]byte(nil), line...), ending: append([]byte(nil), ending...)})
		raw = raw[i+1:]
	}
	return lines
}

func parseHostsRaw(path string, raw []byte, enc hostEncoding, withBaseline bool) *HostFile {
	text := netcfg.DecodeText(raw)
	hf := parseHostsText(path, text, enc)
	if enc != encUTF16LE && enc != encUTF16BE {
		body := raw
		if enc == encUTF8BOM && len(body) >= 3 {
			body = body[3:]
		}
		rawLines := splitRawHostLines(body)
		if len(rawLines) == len(hf.lines) {
			for i := range hf.lines {
				hf.lines[i].rawLine = rawLines[i].line
				hf.lines[i].rawEnding = rawLines[i].ending
				hf.lines[i].rawOK = true
			}
		}
	}
	if withBaseline {
		// baseline is set by LoadHosts/Save; parsing itself carries no file state.
	}
	return hf
}

func parseHostsText(path, text string, enc hostEncoding) *HostFile {
	lines, newline := splitHostText(text)
	hf := &HostFile{Path: path, lines: make([]hostLine, 0, len(lines)), encoding: enc, newline: newline}
	for i, ls := range lines {
		hf.lines = append(hf.lines, hostLine{text: ls.text, ending: ls.ending})
		if entry, ok := parseHostLine(ls.text, i); ok {
			entry.origEnabled, entry.origIP, entry.origHost, entry.origComment = entry.Enabled, entry.IP, entry.Host, entry.Comment
			entry.hasOrig = true
			hf.Entries = append(hf.Entries, entry)
		}
	}
	hf.origEntries = snapshotOrigEntries(hf.Entries)
	return hf
}

func snapshotOrigEntries(entries []HostEntry) []HostEntry {
	out := make([]HostEntry, len(entries))
	for i, e := range entries {
		c := e
		c.origEnabled, c.origIP, c.origHost, c.origComment = e.Enabled, e.IP, e.Host, e.Comment
		c.hasOrig = true
		out[i] = c
	}
	return out
}

// parseHostLine recognizes active ("127.0.0.1 app.local # note") and commented
// ("# 127.0.0.1 app.local # note") mapping lines while skipping pure prose comments.
func parseHostLine(line string, idx int) (HostEntry, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return HostEntry{}, false
	}
	enabled := true
	body := trimmed
	if strings.HasPrefix(body, "#") {
		enabled = false
		body = strings.TrimSpace(strings.TrimLeft(body, "#"))
	}
	if body == "" {
		return HostEntry{}, false
	}
	comment := ""
	if ci := strings.IndexByte(body, '#'); ci >= 0 {
		comment = strings.TrimSpace(body[ci+1:])
		body = strings.TrimSpace(body[:ci])
	}
	fields := strings.Fields(body)
	if len(fields) < 2 {
		return HostEntry{}, false
	}
	ip := net.ParseIP(fields[0])
	if ip == nil {
		return HostEntry{}, false
	}
	return HostEntry{
		Enabled: enabled,
		IP:      fields[0],
		Host:    strings.Join(fields[1:], " "),
		Comment: comment,
		lineIdx: idx,
	}, true
}

func formatHostEntry(e HostEntry) string {
	var b strings.Builder
	if !e.Enabled {
		b.WriteString("# ")
	}
	b.WriteString(strings.TrimSpace(e.IP))
	b.WriteString("\t")
	b.WriteString(strings.TrimSpace(e.Host))
	if c := strings.TrimSpace(e.Comment); c != "" {
		b.WriteString(" # ")
		b.WriteString(c)
	}
	return b.String()
}

// ValidateHostEntry checks IP and hostname fields before adding/saving.
func ValidateHostEntry(ip, host string) error {
	ip = strings.TrimSpace(ip)
	host = strings.TrimSpace(host)
	if net.ParseIP(ip) == nil {
		return fmt.Errorf("无效的 IP 地址：%s", ip)
	}
	if host == "" {
		return fmt.Errorf("域名不能为空")
	}
	if strings.ContainsAny(host, "#\r\n") {
		return fmt.Errorf("域名不能包含 # 或换行")
	}
	return nil
}

// Validate checks every entry before saving so an invalid inline edit fails
// safely without touching the source file or losing the draft.
func (hf *HostFile) Validate() error {
	for i, e := range hf.Entries {
		if err := ValidateHostEntry(e.IP, e.Host); err != nil {
			return fmt.Errorf("第 %d 条映射无效：%w", i+1, err)
		}
		if strings.ContainsAny(e.Comment, "\r\n") {
			return fmt.Errorf("第 %d 条备注不能包含换行", i+1)
		}
	}
	return nil
}

// Add appends a new enabled mapping entry.
func (hf *HostFile) Add(ip, host, comment string) error {
	if err := ValidateHostEntry(ip, host); err != nil {
		return err
	}
	hf.nextAdded--
	hf.Entries = append(hf.Entries, HostEntry{
		Enabled: true,
		IP:      strings.TrimSpace(ip),
		Host:    strings.TrimSpace(host),
		Comment: strings.TrimSpace(comment),
		lineIdx: hf.nextAdded,
	})
	return nil
}

// Delete removes the entry at index idx.
func (hf *HostFile) Delete(idx int) {
	if idx < 0 || idx >= len(hf.Entries) {
		return
	}
	e := hf.Entries[idx]
	if e.lineIdx >= 0 && e.lineIdx < len(hf.lines) {
		hf.lines[e.lineIdx].deleted = true
	}
	hf.Entries = append(hf.Entries[:idx], hf.Entries[idx+1:]...)
}

// ProjectOf returns the project group of an entry. An explicit marker in the
// comment (项目：/project: /[项目]) wins; otherwise the trimmed comment is the
// project name, and an entry without a comment is 未分组.
func ProjectOf(e HostEntry) string {
	c := strings.TrimSpace(e.Comment)
	if c == "" {
		return "未分组"
	}
	for _, prefix := range []string{"项目：", "项目:", "project:", "project：", "PROJECT:", "PROJECT："} {
		if strings.HasPrefix(c, prefix) {
			rest := strings.TrimSpace(c[len(prefix):])
			if rest != "" {
				if i := strings.IndexAny(rest, "|;；"); i >= 0 {
					rest = strings.TrimSpace(rest[:i])
				}
				if rest != "" {
					return rest
				}
			}
		}
	}
	if strings.HasPrefix(c, "[") {
		if i := strings.IndexByte(c, ']'); i > 1 {
			if name := strings.TrimSpace(c[1:i]); name != "" {
				return name
			}
		}
	}
	return c
}

// Groups returns project groups in first-appearance order.
func (hf *HostFile) Groups() []HostGroup {
	var out []HostGroup
	index := map[string]int{}
	for _, e := range hf.Entries {
		name := ProjectOf(e)
		if i, ok := index[name]; ok {
			out[i].Count++
			if e.Enabled {
				out[i].Enabled++
			}
			continue
		}
		index[name] = len(out)
		g := HostGroup{Project: name, Count: 1}
		if e.Enabled {
			g.Enabled = 1
		}
		out = append(out, g)
	}
	return out
}

// SetGroupEnabled switches every entry of the project group and reports how
// many entries changed state.
func (hf *HostFile) SetGroupEnabled(project string, enabled bool) int {
	changed := 0
	for i := range hf.Entries {
		if ProjectOf(hf.Entries[i]) != project {
			continue
		}
		if hf.Entries[i].Enabled != enabled {
			hf.Entries[i].Enabled = enabled
			changed++
		}
	}
	return changed
}

// Duplicates returns domains appearing in more than one mapping (including
// multiple domains in one Host field), case-insensitively.
func (hf *HostFile) Duplicates() []HostDuplicate {
	byDomain := map[string][]int{}
	var order []string
	for i, e := range hf.Entries {
		seenInEntry := map[string]bool{}
		for _, d := range strings.Fields(e.Host) {
			key := strings.ToLower(d)
			if key == "" || seenInEntry[key] {
				continue
			}
			seenInEntry[key] = true
			if _, ok := byDomain[key]; !ok {
				order = append(order, key)
			}
			byDomain[key] = append(byDomain[key], i)
		}
	}
	var out []HostDuplicate
	for _, key := range order {
		idx := byDomain[key]
		if len(idx) < 2 {
			continue
		}
		dup := HostDuplicate{Domain: key, Indices: append([]int(nil), idx...)}
		for _, i := range idx {
			if hf.Entries[i].Enabled {
				dup.Enabled++
			}
		}
		out = append(out, dup)
	}
	return out
}

func (hf *HostFile) entryEdited(e HostEntry) bool {
	if !e.hasOrig {
		return true
	}
	return e.Enabled != e.origEnabled || strings.TrimSpace(e.IP) != e.origIP ||
		strings.TrimSpace(e.Host) != e.origHost || strings.TrimSpace(e.Comment) != e.origComment
}

// Diff compares the current draft with the loaded baseline and lists each
// changed, enabled/disabled, added or removed mapping line.
func (hf *HostFile) Diff() []HostDiff {
	origByLine := map[int]HostEntry{}
	for _, e := range hf.origEntries {
		if e.lineIdx >= 0 {
			origByLine[e.lineIdx] = e
		}
	}
	curByLine := map[int]HostEntry{}
	var added []HostEntry
	for _, e := range hf.Entries {
		if e.lineIdx >= 0 {
			if _, ok := origByLine[e.lineIdx]; ok && e.lineIdx < len(hf.lines) {
				curByLine[e.lineIdx] = e
				continue
			}
		}
		added = append(added, e)
	}
	var out []HostDiff
	for i := 0; i < len(hf.lines); i++ {
		orig, was := origByLine[i]
		cur, now := curByLine[i]
		if was && (!now || hf.lines[i].deleted) {
			before := hf.lines[i].text
			if before == "" {
				before = formatHostEntry(orig)
			}
			out = append(out, HostDiff{Kind: DiffRemoved, LineIdx: i, Before: before})
			continue
		}
		if !now {
			continue
		}
		if !was {
			out = append(out, HostDiff{Kind: DiffAdded, LineIdx: i, After: formatHostEntry(cur)})
			continue
		}
		enabledChanged := cur.Enabled != orig.Enabled
		fieldsChanged := strings.TrimSpace(cur.IP) != orig.IP || strings.TrimSpace(cur.Host) != orig.Host || strings.TrimSpace(cur.Comment) != orig.Comment
		if !enabledChanged && !fieldsChanged {
			continue
		}
		kind := DiffModified
		if enabledChanged && !fieldsChanged {
			if cur.Enabled {
				kind = DiffEnabled
			} else {
				kind = DiffDisabled
			}
		}
		out = append(out, HostDiff{Kind: kind, LineIdx: i, Before: hf.lines[i].text, After: formatHostEntry(cur)})
	}
	for _, e := range added {
		out = append(out, HostDiff{Kind: DiffAdded, LineIdx: e.lineIdx, After: formatHostEntry(e)})
	}
	return out
}

// Dirty reports whether the draft differs from the loaded baseline.
func (hf *HostFile) Dirty() bool { return len(hf.Diff()) > 0 }

type renderedHostLine struct {
	text      string
	ending    string
	rawLine   []byte
	rawEnding []byte
	rawOK     bool
	orig      bool
}

func (hf *HostFile) renderLines() []renderedHostLine {
	origByLine := map[int]HostEntry{}
	for _, e := range hf.origEntries {
		if e.lineIdx >= 0 {
			origByLine[e.lineIdx] = e
		}
	}
	curByLine := map[int]HostEntry{}
	var added []HostEntry
	for _, e := range hf.Entries {
		if e.lineIdx >= 0 {
			if _, ok := origByLine[e.lineIdx]; ok && e.lineIdx < len(hf.lines) {
				curByLine[e.lineIdx] = e
				continue
			}
		}
		added = append(added, e)
	}
	var out []renderedHostLine
	for i, hl := range hf.lines {
		if hl.deleted {
			continue
		}
		orig, was := origByLine[i]
		cur, now := curByLine[i]
		if was && !now {
			continue
		}
		line := renderedHostLine{text: hl.text, ending: hl.ending, orig: true}
		if now && (cur.hasOrig && cur.origEnabled == cur.Enabled && cur.origIP == strings.TrimSpace(cur.IP) &&
			cur.origHost == strings.TrimSpace(cur.Host) && cur.origComment == strings.TrimSpace(cur.Comment)) {
			line.rawLine, line.rawEnding, line.rawOK = hl.rawLine, hl.rawEnding, hl.rawOK
		} else if now {
			line.text = formatHostEntry(cur)
		} else if was {
			// not reachable: new entry with valid lineIdx handled below
			line.text = formatHostEntry(orig)
		}
		out = append(out, line)
	}
	if len(added) > 0 {
		if len(out) > 0 && out[len(out)-1].ending == "" {
			out[len(out)-1].ending = hf.defaultNewline()
			out[len(out)-1].rawOK = false
		}
		for i, e := range added {
			line := renderedHostLine{text: formatHostEntry(e)}
			if i < len(added)-1 {
				line.ending = hf.defaultNewline()
			}
			out = append(out, line)
		}
	}
	return out
}

func (hf *HostFile) defaultNewline() string {
	if hf.newline != "" {
		return hf.newline
	}
	return "\r\n"
}

func (hf *HostFile) renderText() string {
	var b strings.Builder
	for _, line := range hf.renderLines() {
		b.WriteString(line.text)
		b.WriteString(line.ending)
	}
	return b.String()
}

// Render rebuilds the hosts file text, preserving non-mapping comments, blank
// lines, original line endings and unedited mapping rows.
func (hf *HostFile) Render() string { return hf.renderText() }

func (hf *HostFile) renderBytes() ([]byte, error) {
	lines := hf.renderLines()
	text := hf.renderText()
	switch hf.encoding {
	case encUTF16LE:
		return encodeUTF16Hosts(text, true), nil
	case encUTF16BE:
		return encodeUTF16Hosts(text, false), nil
	case encUTF8BOM:
		out := make([]byte, 3, 3+len(text))
		out[0], out[1], out[2] = 0xEF, 0xBB, 0xBF
		return append(out, text...), nil
	case encUTF8:
		return []byte(text), nil
	}
	// Byte-oriented legacy ANSI/GBK or mixed files: keep unedited raw lines
	// byte-for-byte; encode edited/new lines in ANSI/GBK (or UTF-8 in a mixed
	// file, where UTF-8 lines already coexist).
	var b bytes.Buffer
	for _, line := range lines {
		if line.rawOK {
			b.Write(line.rawLine)
			b.Write(line.rawEnding)
			continue
		}
		if hf.encoding == encANSI {
			encoded, err := encodeANSIText(line.text)
			if err != nil {
				return nil, err
			}
			b.Write(encoded)
		} else {
			b.WriteString(line.text)
		}
		b.WriteString(line.ending)
	}
	return b.Bytes(), nil
}

// Save checks for external changes, validates the draft, writes a verified
// exclusive versioned backup of the current file (including the first
// structure/migration backup), then writes a temporary file, reads it back to
// verify, preserves the original permissions and atomically replaces the
// hosts file. Any failure leaves the source file and the in-memory draft
// untouched.
func (hf *HostFile) Save() error {
	if hf.Path == "" {
		hf.Path = DefaultHostsPath()
	}
	if err := hf.Validate(); err != nil {
		return err
	}
	path := hf.Path
	currentRaw, frozen, err := inspectHostsFile(path)
	if err != nil {
		return fmt.Errorf("读取 hosts 原文件失败，未写入：%w", err)
	}
	if frozen.Exists && !frozen.Regular {
		return fmt.Errorf("%s 不是常规 hosts 文件，不能保存", path)
	}
	if err := hf.checkBaseline(frozen); err != nil {
		return err
	}
	var perm os.FileMode = 0o644
	if frozen.Exists {
		if st, err := os.Stat(path); err == nil {
			perm = st.Mode().Perm()
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("读取 hosts 文件状态失败，未写入：%w", err)
		}
	}
	want, err := hf.renderBytes()
	if err != nil {
		return err
	}
	if frozen.Exists {
		if _, err := writeHostsBackup(path, currentRaw); err != nil {
			return fmt.Errorf("创建 hosts 备份失败，未覆盖原文件：%w", err)
		}
	}
	beforePublish := func() error {
		_, now, err := inspectHostsFile(path)
		if err != nil {
			return fmt.Errorf("发布前复查 hosts 文件失败：%w", err)
		}
		if !now.Equal(frozen) {
			return fmt.Errorf("%w（发布前复查发现变化，已取消写入）", ErrHostsChanged)
		}
		return nil
	}
	if err := writeHostsBytesAtomic(path, want, perm, frozen.Exists, beforePublish); err != nil {
		return err
	}
	updated := parseHostsRaw(path, want, hf.encoding, false)
	updated.baselineValid = true
	updated.baselineExists = true
	updated.baselineSize = int64(len(want))
	updated.baselineHash = sha256.Sum256(want)
	*hf = *updated
	return nil
}

func (hf *HostFile) checkBaseline(fp HostsFingerprint) error {
	if !hf.baselineValid {
		return nil
	}
	if fp.Exists != hf.baselineExists || !fp.Regular && fp.Exists {
		return ErrHostsChanged
	}
	if hf.baselineExists && (fp.Size != hf.baselineSize || fp.SHA256 != hf.baselineHash) {
		return ErrHostsChanged
	}
	return nil
}

// CheckExternal reports ErrHostsChanged when the file on disk differs from
// the loaded/saved baseline.
func (hf *HostFile) CheckExternal() error {
	path := hf.Path
	if path == "" {
		path = DefaultHostsPath()
	}
	_, fp, err := inspectHostsFile(path)
	if err != nil {
		return err
	}
	if fp.Exists && !fp.Regular {
		return fmt.Errorf("%s 不是常规 hosts 文件", path)
	}
	return hf.checkBaseline(fp)
}

// ExternalChanged is the boolean form of CheckExternal for UI banners.
func (hf *HostFile) ExternalChanged() bool { return hf.CheckExternal() != nil }

// ProjectNames returns just the group names in first-appearance order.
func (hf *HostFile) ProjectNames() []string {
	groups := hf.Groups()
	out := make([]string, len(groups))
	for i, g := range groups {
		out[i] = g.Project
	}
	return out
}

// Clone returns a deep copy with independent line/entry/raw slices so a
// background save can work on a frozen draft without racing UI edits.
func (hf *HostFile) Clone() *HostFile {
	if hf == nil {
		return nil
	}
	c := *hf
	c.Entries = make([]HostEntry, len(hf.Entries))
	copy(c.Entries, hf.Entries)
	c.origEntries = make([]HostEntry, len(hf.origEntries))
	copy(c.origEntries, hf.origEntries)
	c.lines = make([]hostLine, len(hf.lines))
	for i, l := range hf.lines {
		c.lines[i] = l
		c.lines[i].rawLine = append([]byte(nil), l.rawLine...)
		c.lines[i].rawEnding = append([]byte(nil), l.rawEnding...)
	}
	return &c
}

// SameDraft reports whether two host files render the same draft text.
func (hf *HostFile) SameDraft(other *HostFile) bool {
	if hf == nil || other == nil {
		return hf == nil && other == nil
	}
	return hf.Path == other.Path && hf.renderText() == other.renderText()
}

// RebaseDraft 把提交后的实际行号和原始值关联到仍在编辑的行。删除的行保持
// 缺失，保存期间新增的行保留临时编号，撤销到旧值也会相对新基线显示差异。
func (hf *HostFile) RebaseDraft(submitted, saved *HostFile) bool {
	if hf == nil || submitted == nil || saved == nil || hf.Path != saved.Path ||
		hf.Path != submitted.Path || len(submitted.Entries) != len(saved.Entries) {
		return false
	}
	byID := make(map[int]HostEntry, len(submitted.Entries))
	for i, row := range submitted.Entries {
		if _, exists := byID[row.lineIdx]; exists {
			return false
		}
		byID[row.lineIdx] = saved.Entries[i]
	}
	next := saved.Clone()
	next.Entries = make([]HostEntry, 0, len(hf.Entries))
	next.nextAdded = hf.nextAdded
	for _, edit := range hf.Entries {
		if base, ok := byID[edit.lineIdx]; ok {
			base.Enabled, base.IP, base.Host, base.Comment = edit.Enabled, edit.IP, edit.Host, edit.Comment
			next.Entries = append(next.Entries, base)
		} else if edit.lineIdx < 0 {
			next.Entries = append(next.Entries, edit)
		} else {
			return false
		}
	}
	*hf = *next
	return true
}

// ModTime returns the modification time of the backing file, if known.
func (hf *HostFile) ModTime() time.Time {
	if hf.Path == "" {
		return time.Time{}
	}
	if st, err := os.Stat(hf.Path); err == nil {
		return st.ModTime()
	}
	return time.Time{}
}
