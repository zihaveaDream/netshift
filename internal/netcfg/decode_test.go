package netcfg

import (
	"bytes"
	"testing"
	"unicode/utf16"
	"unicode/utf8"
)

// CP936 bytes of the Chinese samples, as a GBK ip.dat or batch log holds them.
var (
	gbkMei     = []byte("\xC3\xBB")                     // 没: also valid UTF-8, reading as "û"
	gbkBangong = []byte("\xB0\xEC\xB9\xAB\xCA\xD2")     // 办公室
	gbkTime    = []byte("\xCA\xB1\xBC\xE4\xA3\xBA")     // 时间：
	gbkSite    = []byte("\xCF\xEE\xC4\xBF\xB5\xD8\xB5\xE3\xA3\xBA") // 项目地点：
)

// fakeConvert maps whole byte strings through table and fails on anything
// else, standing in for MultiByteToWideChar off Windows. Every call is
// recorded in calls when it is not nil.
func fakeConvert(table map[string]string, calls *[][]byte) func(cp, flags uint32, data []byte) (string, bool) {
	return func(_, _ uint32, data []byte) (string, bool) {
		if calls != nil {
			*calls = append(*calls, append([]byte(nil), data...))
		}
		s, ok := table[string(data)]
		return s, ok
	}
}

func utf16LE(s string) []byte {
	units := utf16.Encode([]rune(s))
	out := make([]byte, 2*len(units))
	for i, u := range units {
		out[2*i], out[2*i+1] = byte(u), byte(u>>8)
	}
	return out
}

func utf16BE(s string) []byte {
	units := utf16.Encode([]rune(s))
	out := make([]byte, 2*len(units))
	for i, u := range units {
		out[2*i], out[2*i+1] = byte(u>>8), byte(u)
	}
	return out
}

func TestDecodeTextUTF8(t *testing.T) {
	conv := fakeConvert(nil, nil)
	if got := decodeTextWithCandidates([]byte("[办公室]\nDHCP=1\n"), []uint32{936}, conv); got != "[办公室]\nDHCP=1\n" {
		t.Errorf("UTF-8 = %q", got)
	}
	if got := decodeTextWithCandidates(append([]byte{0xEF, 0xBB, 0xBF}, []byte("以太网")...), []uint32{936}, conv); got != "以太网" {
		t.Errorf("UTF-8 BOM = %q", got)
	}
	if got := decodeTextWithCandidates(nil, []uint32{936}, conv); got != "" {
		t.Errorf("empty = %q", got)
	}
	if got := decodeTextWithCandidates([]byte{0xEF, 0xBB, 0xBF}, []uint32{936}, conv); got != "" {
		t.Errorf("BOM only = %q", got)
	}
	if got := DecodeText([]byte("\ufeff[家里]\nDHCP=1\n")); got != "[家里]\nDHCP=1\n" {
		t.Errorf("DecodeText with BOM = %q", got)
	}
}

func TestDecodeTextUTF16BOM(t *testing.T) {
	le := append([]byte{0xFF, 0xFE}, utf16LE("[办公室]\nDHCP=1")...)
	be := append([]byte{0xFE, 0xFF}, utf16BE("[办公室]\nDHCP=1")...)
	conv := fakeConvert(nil, nil)
	if got := decodeTextWithCandidates(le, []uint32{936}, conv); got != "[办公室]\nDHCP=1" {
		t.Errorf("UTF-16LE = %q", got)
	}
	if got := decodeTextWithCandidates(be, []uint32{936}, conv); got != "[办公室]\nDHCP=1" {
		t.Errorf("UTF-16BE = %q", got)
	}
	// A trailing odd byte is dropped rather than decoded as garbage.
	odd := append(append([]byte{0xFF, 0xFE}, utf16LE("办公室")...), 'X')
	if got := decodeTextWithCandidates(odd, nil, nil); got != "办公室" {
		t.Errorf("odd byte = %q", got)
	}
	if got := DecodeText(le); got != "[办公室]\nDHCP=1" {
		t.Errorf("DecodeText(UTF-16LE) = %q", got)
	}
	if got := DecodeText(be); got != "[办公室]\nDHCP=1" {
		t.Errorf("DecodeText(UTF-16BE) = %q", got)
	}
	if got := DecodeConsole(le); got != "[办公室]\nDHCP=1" {
		t.Errorf("DecodeConsole(UTF-16LE) = %q", got)
	}
	if got := DecodeConsole(be); got != "[办公室]\nDHCP=1" {
		t.Errorf("DecodeConsole(UTF-16BE) = %q", got)
	}
	// Inputs that are not UTF-16 with a mark are left to the other paths.
	if _, ok := decodeUTF16BOM([]byte{0xFF}); ok {
		t.Error("one byte read as UTF-16")
	}
	if _, ok := decodeUTF16BOM([]byte{0xEF, 0xBB, 0xBF, 'a'}); ok {
		t.Error("UTF-8 BOM read as UTF-16")
	}
	if _, ok := decodeUTF16BOM([]byte("plain")); ok {
		t.Error("plain text read as UTF-16")
	}
}

// TestDecodeTextPureGBKDecodesWholeFile checks that a file in one non-UTF-8
// encoding is converted as a whole: line by line, the two bytes of 没 are
// valid UTF-8 and would sneak through as "û".
func TestDecodeTextPureGBKDecodesWholeFile(t *testing.T) {
	raw := append([]byte("[ "), gbkMei...)
	raw = append(raw, " ]\n"...)
	raw = append(raw, gbkBangong...)
	if utf8.Valid(raw) {
		t.Fatal("the sample must not be valid UTF-8")
	}
	var calls [][]byte
	conv := fakeConvert(map[string]string{string(raw): "[ 没 ]\n办公室"}, &calls)
	got := decodeTextWithCandidates(raw, []uint32{936}, conv)
	if got != "[ 没 ]\n办公室" {
		t.Errorf("whole-file decode = %q, want [ 没 ]\\n办公室", got)
	}
	if len(calls) != 1 || !bytes.Equal(calls[0], raw) {
		t.Errorf("convert ran %d times on %q, want once on the whole file", len(calls), calls)
	}
	// DecodeConsole goes through the same whole-buffer path, so the sample
	// must not be valid UTF-8 either: 没 alone is (C3 BB reads as "û"),
	// 没办公室 is not.
	short := append(append([]byte{}, gbkMei...), gbkBangong...)
	calls = nil
	conv = fakeConvert(map[string]string{string(short): "没办公室"}, &calls)
	if got := decodeWithCandidates(short, []uint32{936}, conv); got != "没办公室" {
		t.Errorf("console decode = %q, want 没办公室", got)
	}
}

// TestDecodeTextMixedLines checks a log whose old entries are GBK and whose
// new ones UTF-8: valid lines stay as they are, the others are converted.
func TestDecodeTextMixedLines(t *testing.T) {
	oldLine := append(append([]byte{}, gbkTime...), []byte("2026-11-20 09:00:00")...)
	oldSite := append(append([]byte{}, gbkSite...), []byte("\xB1\xB1\xBE\xA9\xBB\xFA\xB7\xBF")...) // 北京机房
	bar := "===============================\n"
	raw := bar + string(oldLine) + "\n" + string(oldSite) + "\n" + bar +
		bar + "时间：2026-12-02 10:00:00\n项目地点：上海机房\n" + bar
	if !mixedEncodingLines([]byte(raw)) {
		t.Fatal("the sample must be recognised as mixed encoding")
	}
	var calls [][]byte
	conv := fakeConvert(map[string]string{
		string(oldLine): "时间：2026-11-20 09:00:00",
		string(oldSite): "项目地点：北京机房",
	}, &calls)
	got := decodeTextWithCandidates([]byte(raw), []uint32{936}, conv)
	want := bar + "时间：2026-11-20 09:00:00\n项目地点：北京机房\n" + bar +
		bar + "时间：2026-12-02 10:00:00\n项目地点：上海机房\n" + bar
	if got != want {
		t.Errorf("mixed decode =\n%q\nwant\n%q", got, want)
	}
	if len(calls) != 2 {
		t.Errorf("convert ran %d times, want 2 (once per GBK line): %q", len(calls), calls)
	}
	if !utf8.ValidString(got) {
		t.Error("the result is not valid UTF-8")
	}
	// ASCII lines of the GBK part, and the CRLF endings, are untouched.
	raw = "a\r\n" + string(oldLine) + "\r\n" + "中文\r\n"
	got = decodeTextWithCandidates([]byte(raw), []uint32{936}, fakeConvert(map[string]string{string(oldLine): "时间"}, nil))
	if got != "a\r\n时间\r\n中文\r\n" {
		t.Errorf("CRLF mixed decode = %q", got)
	}
}

func TestMixedEncodingLines(t *testing.T) {
	// One encoding at a time is not mixed, whichever it is.
	if mixedEncodingLines([]byte("时间：2026-12-02\n项目地点：上海机房\n")) {
		t.Error("UTF-8 with CJK read as mixed")
	}
	if mixedEncodingLines(gbkBangong) {
		t.Error("GBK without any UTF-8 line read as mixed")
	}
	// Latin-1-looking bytes alone do not count as the UTF-8 side: 没 in GBK
	// is valid UTF-8 but carries no CJK.
	if mixedEncodingLines(append(append([]byte{}, gbkMei...), gbkBangong...)) {
		t.Error("GBK with a Latin-1-looking word read as mixed")
	}
	// Full-width punctuation is CJK enough.
	if !mixedEncodingLines([]byte("，。\n" + string(gbkBangong))) {
		t.Error("full-width punctuation not recognised as the UTF-8 side")
	}
}

func TestDecodeTextAlwaysValidUTF8(t *testing.T) {
	samples := [][]byte{
		nil,
		{0xFF, 0xFE, 'A'},
		{0xEF, 0xBB, 0xBF, 0xFF},
		[]byte("中文\x80abc"),
		append(utf16LE("a"), 0xDC, 0xD8), // ends in bytes that decode to a lone surrogate
	}
	for i, b := range samples {
		if got := decodeTextWithCandidates(b, []uint32{936}, nil); !utf8.ValidString(got) {
			t.Errorf("sample %d = %q is not valid UTF-8", i, got)
		}
	}
}
