//go:build !windows

package netcfg

import "strings"

// DecodeConsole returns b as UTF-8 on the platforms whose tools already write
// UTF-8, replacing whatever is not valid. UTF-16 output with a BOM is read
// as such.
func DecodeConsole(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	if s, ok := decodeUTF16BOM(b); ok {
		return s
	}
	return strings.ToValidUTF8(string(b), "?")
}

// DecodeText reads UTF-8 and UTF-16 files; there is no code page converter
// outside Windows, so other encodings come back with their bytes replaced.
func DecodeText(b []byte) string {
	return decodeTextWithCandidates(b, nil, nil)
}
