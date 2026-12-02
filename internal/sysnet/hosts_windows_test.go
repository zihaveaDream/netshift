//go:build windows

package sysnet

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestLoadHostsMixedGBKAndUTF8OnWindows reads a hosts file an ANSI editor
// wrote over and this app appended to: the GBK comment line must be decoded
// and the UTF-8 lines kept, none of them turned into U+FFFD.
func TestLoadHostsMixedGBKAndUTF8OnWindows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hosts")
	raw := "127.0.0.1 localhost\r\n" +
		"10.0.0.5 api.local # \xD6\xD0\xCE\xC4\xB1\xB8\xD7\xA2\r\n" + // 中文备注 in GBK
		"10.0.0.6 portal.local # 内网映射\r\n" // UTF-8
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	hf, err := LoadHosts(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(hf.Entries) != 3 {
		t.Fatalf("parsed %d entries, want 3: %+v", len(hf.Entries), hf.Entries)
	}
	if hf.Entries[1].Host != "api.local" || hf.Entries[1].Comment != "中文备注" {
		t.Errorf("GBK line = %+v", hf.Entries[1])
	}
	if hf.Entries[2].Host != "portal.local" || hf.Entries[2].Comment != "内网映射" {
		t.Errorf("UTF-8 line = %+v", hf.Entries[2])
	}
	rendered := hf.Render()
	if strings.ContainsRune(rendered, utf8.RuneError) {
		t.Errorf("the rendered file carries U+FFFD: %q", rendered)
	}
	if !strings.Contains(rendered, "中文备注") || !strings.Contains(rendered, "内网映射") {
		t.Errorf("comments were lost when rendering: %q", rendered)
	}
}
