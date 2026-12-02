package netcfg

import (
	"bytes"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// utf8BOM is the byte order mark Windows tools sometimes prepend to output.
var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// The byte order marks of UTF-16 files, as Notepad's "Unicode" and
// "Unicode big endian" encodings write them.
var (
	utf16LEBOM = []byte{0xFF, 0xFE}
	utf16BEBOM = []byte{0xFE, 0xFF}
)

// mbErrInvalidChars is MultiByteToWideChar's MB_ERR_INVALID_CHARS flag: make the
// conversion fail instead of substituting U+FFFD for bytes the code page has no
// mapping for.
const mbErrInvalidChars = 0x00000008

// codePageCandidates merges the code pages command output may be encoded in,
// dropping duplicates, 0 (unknown) and 65001: UTF-8 is recognized on its own by
// utf8.Valid, so 65001 would only ever be tried on bytes that are not UTF-8.
// raw holds the code pages as the system reports them, fallbacks the ones to try
// when the system reports nothing usable, in order.
func codePageCandidates(raw []uint32, fallbacks ...uint32) []uint32 {
	var out []uint32
	seen := make(map[uint32]bool, len(raw)+len(fallbacks))
	for _, group := range [][]uint32{raw, fallbacks} {
		for _, cp := range group {
			if cp == 0 || cp == 65001 || seen[cp] {
				continue
			}
			seen[cp] = true
			out = append(out, cp)
		}
	}
	return out
}

// decodeWithCandidates turns console output copied from a Windows command into
// UTF-8 by trying the code pages it may be encoded in. Output that a program
// wrote as UTF-8 (or with a UTF-8 BOM) is returned untouched; otherwise the
// first code page that maps every byte cleanly wins, with a lenient retry and a
// final lossy pass as fallbacks. convert is MultiByteToWideChar on Windows and
// a fake in tests.
func decodeWithCandidates(b []byte, cps []uint32, convert func(cp, flags uint32, data []byte) (string, bool)) string {
	if len(b) == 0 {
		return ""
	}
	if bytes.HasPrefix(b, utf8BOM) {
		b = b[len(utf8BOM):]
		if len(b) == 0 {
			return ""
		}
	}
	if utf8.Valid(b) {
		return string(b)
	}
	if convert != nil {
		for _, cp := range cps {
			flags := uint32(mbErrInvalidChars)
			if !supportsStrictMB(cp) {
				flags = 0
			}
			if s, ok := convert(cp, flags, b); ok && !strings.ContainsRune(s, utf8.RuneError) {
				return s
			}
		}
		// Second, lenient round: let the most likely code page replace what it
		// cannot map, which still beats decoding the bytes as UTF-8.
		if len(cps) > 0 {
			if s, ok := convert(cps[0], 0, b); ok {
				return s
			}
		}
	}
	return strings.ToValidUTF8(string(b), "?")
}

// DecodeText turns the bytes of a text file into UTF-8 whatever Windows
// editor wrote it: UTF-8 with or without BOM, UTF-16LE/BE with BOM (Notepad's
// "Unicode"), a single ANSI/OEM code page (a GBK ip.dat, ip_history.txt or
// hosts from a Chinese Windows), or a GBK and UTF-8 mix (a log whose old
// entries came from the batch script and whose new ones from this app). The
// result is always valid UTF-8.
func decodeTextWithCandidates(b []byte, cps []uint32, convert func(cp, flags uint32, data []byte) (string, bool)) string {
	if len(b) == 0 {
		return ""
	}
	// A BOM says exactly what the file is; nothing else has to be guessed.
	if s, ok := decodeUTF16BOM(b); ok {
		return s
	}
	b = bytes.TrimPrefix(b, utf8BOM)
	if len(b) == 0 {
		return ""
	}
	if utf8.Valid(b) {
		return string(b)
	}
	if !mixedEncodingLines(b) {
		// One code page for the whole file. Decoding line by line here would
		// let a short GBK word that happens to be valid UTF-8 through as Latin-1
		// gibberish: 没 (C3 BB) would read as "û".
		return validUTF8(decodeWithCandidates(b, cps, convert))
	}
	// Old lines in the ANSI code page, new lines in UTF-8: keep each valid
	// line and convert only the others. A double-byte character never spans
	// lines, so converting per line loses nothing. The \r of a CRLF ending
	// is put back after the conversion.
	lines := bytes.Split(b, []byte("\n"))
	for i, line := range lines {
		if utf8.Valid(line) {
			continue
		}
		cr := bytes.HasSuffix(line, []byte("\r"))
		if cr {
			line = line[:len(line)-1]
		}
		decoded := []byte(decodeWithCandidates(line, cps, convert))
		if cr {
			decoded = append(decoded, '\r')
		}
		lines[i] = decoded
	}
	return validUTF8(string(bytes.Join(lines, []byte("\n"))))
}

// decodeUTF16BOM decodes a UTF-16 file that starts with its byte order mark,
// little or big endian, dropping a trailing odd byte. ok is false when b
// carries neither mark.
func decodeUTF16BOM(b []byte) (string, bool) {
	if len(b) < 2 {
		return "", false
	}
	var little bool
	switch {
	case bytes.HasPrefix(b, utf16LEBOM):
		little = true
	case bytes.HasPrefix(b, utf16BEBOM):
	default:
		return "", false
	}
	body := b[2:]
	units := make([]uint16, len(body)/2)
	for i := range units {
		first, second := body[2*i], body[2*i+1]
		if little {
			units[i] = uint16(first) | uint16(second)<<8
		} else {
			units[i] = uint16(second) | uint16(first)<<8
		}
	}
	return string(utf16.Decode(units)), true
}

// mixedEncodingLines reports whether b holds both a line of valid UTF-8 with
// CJK or full-width characters and a line that is not valid UTF-8: the shape
// of a log written by a GBK batch script and later appended to in UTF-8, or
// the other way round. A file in one encoding has only one kind.
func mixedEncodingLines(b []byte) bool {
	cjkUTF8, invalid := false, false
	for _, line := range bytes.Split(b, []byte("\n")) {
		switch {
		case !utf8.Valid(line):
			invalid = true
		case hasCJK(line):
			cjkUTF8 = true
		}
	}
	return cjkUTF8 && invalid
}

// hasCJK reports whether valid UTF-8 text contains a CJK ideograph, a CJK
// punctuation mark or a full-width form: the characters a Chinese Windows
// file is written with, and the ones a misread GBK byte pair cannot produce.
func hasCJK(b []byte) bool {
	for _, r := range string(b) {
		if r >= 0x4E00 && r <= 0x9FFF || r >= 0x3000 && r <= 0x303F || r >= 0xFF00 && r <= 0xFFEF {
			return true
		}
	}
	return false
}

// validUTF8 makes good the promise that decoded text is valid UTF-8 even if
// a converter returned something that is not.
func validUTF8(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	return strings.ToValidUTF8(s, "\uFFFD")
}

// supportsStrictMB reports whether a code page accepts MB_ERR_INVALID_CHARS,
// the flag the strict round relies on; the others are only tried leniently.
func supportsStrictMB(cp uint32) bool {
	switch {
	case cp == 54936, cp == 52936, cp == 65000, cp == 65001:
		return false
	case cp >= 50220 && cp <= 50229: // ISO-2022-JP and its siblings
		return false
	}
	return true
}
