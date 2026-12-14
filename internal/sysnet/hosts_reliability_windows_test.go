//go:build windows

package sysnet

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf8"
)

// TestHostsPreservesGBKAndMixedEncodingOnSave edits a pure GBK hosts file and
// a mixed GBK+UTF-8 hosts file using only temporary samples. Unedited legacy
// lines keep their original GBK bytes; edited/new lines round-trip in the
// file's encoding without U+FFFD.
func TestHostsPreservesGBKAndMixedEncodingOnSave(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts-gbk")
	// "127.0.0.1 localhost\r\n10.0.0.5 api.local # 中文备注\r\n"
	gbk := append([]byte("127.0.0.1 localhost\r\n"), []byte("10.0.0.5 api.local # ")...)
	gbk = append(gbk, 0xD6, 0xD0, 0xCE, 0xC4, 0xB1, 0xB8, 0xD7, 0xA2, '\r', '\n')
	if err := os.WriteFile(path, gbk, 0o644); err != nil {
		t.Fatal(err)
	}
	if utf8.Valid(gbk) {
		t.Fatal("GBK fixture must not be valid UTF-8")
	}
	hf, err := LoadHosts(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(hf.Entries) != 2 || hf.Entries[1].Comment != "中文备注" {
		t.Fatalf("GBK entries = %+v", hf.Entries)
	}
	// Add an ASCII entry (keeps pure GBK file decodable) and toggle the old
	// GBK commented line: its edited line carries the Chinese comment encoded
	// back to GBK, while the first unedited row stays byte-identical.
	hf.Entries[1].Enabled = true
	if err := hf.Add("10.0.0.6", "portal.local", "内网映射"); err != nil {
		t.Fatal(err)
	}
	if err := hf.Save(); err != nil {
		t.Fatalf("save GBK: %v", err)
	}
	out, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if utf8.Valid(out) && bytes.Contains(out, []byte("内网映射")) {
		t.Errorf("GBK file was rewritten as UTF-8: %q", out)
	}
	if !bytes.HasPrefix(out, []byte("127.0.0.1 localhost\r\n")) {
		t.Errorf("unedited GBK row bytes changed: %q", out)
	}
	if bytes.Contains(out, []byte("\uFFFD")) {
		t.Errorf("GBK save produced replacement characters: %q", out)
	}
	reloaded, err := LoadHosts(path)
	if err != nil {
		t.Fatalf("reload GBK: %v", err)
	}
	if len(reloaded.Entries) != 3 || reloaded.Entries[1].Comment != "中文备注" || reloaded.Entries[2].Comment != "内网映射" {
		t.Errorf("reloaded GBK entries = %+v", reloaded.Entries)
	}
	bak, err := os.ReadFile(path + ".netshift.bak")
	if err != nil || !bytes.Equal(bak, gbk) {
		t.Errorf("GBK backup mismatch: %v", err)
	}

	// Mixed file: old GBK line above a UTF-8 line. Unedited GBK raw line must
	// survive byte-for-byte; edited/new UTF-8 lines stay readable.
	mixedPath := filepath.Join(dir, "hosts-mixed")
	mixedRaw := append([]byte{}, gbk...)
	mixedRaw = append(mixedRaw, []byte("10.0.0.7 portal.local # 内网映射\r\n")...)
	if err := os.WriteFile(mixedPath, mixedRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	mh, err := LoadHosts(mixedPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(mh.Entries) != 3 || mh.Entries[1].Comment != "中文备注" || mh.Entries[2].Comment != "内网映射" {
		t.Fatalf("mixed entries = %+v", mh.Entries)
	}
	mh.Entries[2].Comment = "内网门户"
	if err := mh.Save(); err != nil {
		t.Fatalf("save mixed: %v", err)
	}
	mout, err := os.ReadFile(mixedPath)
	if err != nil {
		t.Fatal(err)
	}
	gbkLine := gbk[len("127.0.0.1 localhost\r\n"):]
	if !bytes.Contains(mout, gbkLine) {
		t.Errorf("unedited GBK line bytes changed in mixed file: %q", mout)
	}
	mreload, err := LoadHosts(mixedPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(mreload.Entries) != 3 || mreload.Entries[1].Comment != "中文备注" || mreload.Entries[2].Comment != "内网门户" {
		t.Errorf("reloaded mixed entries = %+v", mreload.Entries)
	}
	if bytes.Contains(mout, []byte("\uFFFD")) {
		t.Errorf("mixed save produced replacement characters")
	}
}
