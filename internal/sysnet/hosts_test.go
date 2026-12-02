package sysnet

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"
)

// utf16LE encodes s as UTF-16LE units without a byte order mark.
func utf16LE(s string) []byte {
	units := utf16.Encode([]rune(s))
	out := make([]byte, 2*len(units))
	for i, u := range units {
		out[2*i], out[2*i+1] = byte(u), byte(u>>8)
	}
	return out
}

func TestParseToggleAddDeleteHosts(t *testing.T) {
	sample := "# Copyright comment\r\n\r\n127.0.0.1 localhost\r\n# 10.0.0.5 api.internal # staging\r\n# just a note line\r\n"
	hf := ParseHosts("hosts", sample)
	if len(hf.Entries) != 2 {
		t.Fatalf("parsed %d entries, want 2: %+v", len(hf.Entries), hf.Entries)
	}
	if !hf.Entries[0].Enabled || hf.Entries[0].IP != "127.0.0.1" || hf.Entries[0].Host != "localhost" {
		t.Errorf("entry 0 = %+v", hf.Entries[0])
	}
	if hf.Entries[1].Enabled || hf.Entries[1].IP != "10.0.0.5" || hf.Entries[1].Comment != "staging" {
		t.Errorf("entry 1 = %+v", hf.Entries[1])
	}

	// Enable entry 1, add a new entry, delete entry 0.
	hf.Entries[1].Enabled = true
	if err := hf.Add("192.168.1.50", "db.local", "prod"); err != nil {
		t.Fatal(err)
	}
	hf.Delete(0)

	rendered := hf.Render()
	if !strings.Contains(rendered, "# Copyright comment") || !strings.Contains(rendered, "# just a note line") {
		t.Errorf("prose comments lost:\n%s", rendered)
	}
	if strings.Contains(rendered, "127.0.0.1") {
		t.Errorf("deleted entry still present:\n%s", rendered)
	}
	if !strings.Contains(rendered, "10.0.0.5\tapi.internal # staging") {
		t.Errorf("toggled entry missing:\n%s", rendered)
	}
	if !strings.Contains(rendered, "192.168.1.50\tdb.local # prod") {
		t.Errorf("added entry missing:\n%s", rendered)
	}
}

func TestHostsSaveRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	if err := os.WriteFile(path, []byte("127.0.0.1 localhost\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hf, err := LoadHosts(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := hf.Add("10.1.1.1", "test.local", ""); err != nil {
		t.Fatal(err)
	}
	if err := hf.Save(); err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadHosts(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.Entries) != 2 {
		t.Fatalf("reloaded %d entries, want 2", len(reloaded.Entries))
	}
	if _, err := os.Stat(path + ".netshift.bak"); err != nil {
		t.Error("backup file was not created")
	}
}

// TestLoadHostsUTF16LEBOM reads a hosts file saved by Notepad's "Unicode"
// encoding: UTF-16LE with a byte order mark, Chinese comment included.
func TestLoadHostsUTF16LEBOM(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hosts")
	content := "127.0.0.1 localhost\r\n10.0.0.5 api.local # 中文备注\r\n"
	raw := append([]byte{0xFF, 0xFE}, utf16LE(content)...)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	hf, err := LoadHosts(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(hf.Entries) != 2 {
		t.Fatalf("parsed %d entries, want 2: %+v", len(hf.Entries), hf.Entries)
	}
	if hf.Entries[0].IP != "127.0.0.1" || hf.Entries[0].Host != "localhost" {
		t.Errorf("entry 0 = %+v", hf.Entries[0])
	}
	if hf.Entries[1].Host != "api.local" || hf.Entries[1].Comment != "中文备注" {
		t.Errorf("entry 1 = %+v", hf.Entries[1])
	}
	if strings.Contains(hf.Render(), "\ufeff") {
		t.Error("the byte order mark leaked into the rendered file")
	}
}

// TestLoadHostsDecodesANSIComment reads a hosts file saved by an ANSI editor:
// its Chinese comment is GBK, not UTF-8, and must not turn into U+FFFD.
func TestLoadHostsDecodesANSIComment(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hosts")
	// "127.0.0.1 localhost # 中文备注"
	raw := append([]byte("127.0.0.1 localhost # "), 0xD6, 0xD0, 0xCE, 0xC4, 0xB1, 0xB8, 0xD7, 0xA2, '\r', '\n')
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	hf, err := LoadHosts(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(hf.Entries) != 1 {
		t.Fatalf("parsed %d entries, want 1: %+v", len(hf.Entries), hf.Entries)
	}
	if got := hf.Entries[0].Comment; got != "中文备注" {
		t.Errorf("comment = %q, want 中文备注", got)
	}
	if !utf8.ValidString(hf.Entries[0].Comment) {
		t.Error("the decoded comment is not valid UTF-8")
	}
	// A file that already is UTF-8 is left alone.
	utf8Path := filepath.Join(t.TempDir(), "hosts")
	if err := os.WriteFile(utf8Path, []byte("127.0.0.1 localhost # 内网映射\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hf, err = LoadHosts(utf8Path)
	if err != nil {
		t.Fatal(err)
	}
	if len(hf.Entries) != 1 || hf.Entries[0].Comment != "内网映射" {
		t.Errorf("UTF-8 hosts changed: %+v", hf.Entries)
	}
}
