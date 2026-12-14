package locale

import (
	"strings"
	"testing"
)

func TestNormalizeAndDisplayName(t *testing.T) {
	cases := map[string]string{
		"":               Chinese,
		"zh":             Chinese,
		"zh-CN":          Chinese,
		"zh_cn":          Chinese,
		"zh-Hans-CN":     Chinese,
		"en":             English,
		"EN-us":          English,
		" en_GB ":        English,
		"fr-FR":          Chinese,
		"not a language": Chinese,
	}
	for input, want := range cases {
		if got := Normalize(input); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", input, got, want)
		}
	}
	if got := DisplayName(Chinese); got != "简体中文" {
		t.Errorf("DisplayName(zh) = %q", got)
	}
	if got := DisplayName(English); got != "English" {
		t.Errorf("DisplayName(en) = %q", got)
	}
}

func TestCatalogsMatchAndKeepChineseDefault(t *testing.T) {
	if len(catalogZhCN) == 0 {
		t.Fatal("Chinese catalog is empty")
	}
	for key, zh := range catalogZhCN {
		if strings.TrimSpace(zh) == "" {
			t.Errorf("Chinese key %q is blank", key)
		}
		en, ok := catalogEn[key]
		if !ok {
			t.Errorf("English catalog is missing key %q (Chinese %q)", key, zh)
			continue
		}
		if strings.TrimSpace(en) == "" {
			t.Errorf("English key %q is blank", key)
		}
	}
	for key := range catalogEn {
		if _, ok := catalogZhCN[key]; !ok {
			t.Errorf("English catalog has key %q that the Chinese source lacks", key)
		}
	}
	// Chinese is the source: its existing labels are unchanged.
	if got := Text(Chinese, "common.close"); got != "关闭" {
		t.Errorf("Chinese close = %q", got)
	}
	if got := Text("", "window.toolbox"); got != "工具箱 - NetShift" {
		t.Errorf("default language window title = %q", got)
	}
	if got := Text(English, "window.toolbox"); got != "Toolbox - NetShift" {
		t.Errorf("English window title = %q", got)
	}
}

func TestMissingKeyFallsBackToChineseThenKey(t *testing.T) {
	small := map[string]map[string]string{
		Chinese: {"a.only_zh": "只有中文", "a.both": "两边都有"},
		English: {"a.both": "both"},
	}
	if got := lookup(small, English, "a.only_zh"); got != "只有中文" {
		t.Errorf("missing English key = %q, want Chinese fallback", got)
	}
	if got := lookup(small, English, "a.both"); got != "both" {
		t.Errorf("present English key = %q", got)
	}
	if got := lookup(small, English, "a.missing"); got != "a.missing" {
		t.Errorf("missing everywhere = %q, want the key itself", got)
	}
	if got := lookup(small, Chinese, "a.missing"); got != "a.missing" {
		t.Errorf("missing Chinese key = %q, want the key itself", got)
	}
	if got := lookup(small, "fr", "a.only_zh"); got != "只有中文" {
		t.Errorf("unknown language falls back to Chinese = %q", got)
	}
	// Empty translations count as missing so a blank label never shows.
	small[English]["a.both"] = ""
	if got := lookup(small, English, "a.both"); got != "两边都有" {
		t.Errorf("blank English translation = %q, want Chinese fallback", got)
	}
	if got := Text(English, "definitely.not.a.key"); got != "definitely.not.a.key" {
		t.Errorf("unknown key in real catalog = %q", got)
	}
	if HasKey(English, "common.close") != true || HasKey(English, "definitely.not.a.key") != false {
		t.Error("HasKey disagrees with the catalog")
	}
}

func TestFormatPlaceholders(t *testing.T) {
	zh := Format(Chinese, "tray.profile_switch", map[string]string{"name": "办公室", "sub": "10.0.0.5"})
	if zh != "切换方案：办公室 (10.0.0.5)" {
		t.Errorf("Chinese format = %q", zh)
	}
	en := Format(English, "tray.profile_switch", map[string]string{"name": "Office", "sub": "DHCP"})
	if en != "Switch profile: Office (DHCP)" {
		t.Errorf("English format = %q", en)
	}
	// Different word order between languages comes from the catalog text.
	if got := Format(English, "tray.adapter_prefix", map[string]string{"name": "Ethernet"}); got != "Adapter: Ethernet" {
		t.Errorf("English adapter prefix = %q", got)
	}
	if got := Format(Chinese, "tray.adapter_prefix", map[string]string{"name": "以太网"}); got != "网卡：以太网" {
		t.Errorf("Chinese adapter prefix = %q", got)
	}
	// Missing values and unknown placeholders stay literal.
	got := Format(English, "presets.batch_hint", map[string]string{"count": "3"})
	if got != "Batch location: 3 selected; click a profile name to toggle" {
		t.Errorf("format with all values = %q", got)
	}
	got = Format(English, "locale.save_failed", map[string]string{})
	if !strings.Contains(got, "{error}") {
		t.Errorf("missing placeholder value was dropped: %q", got)
	}
	// Inserted values are not scanned for more placeholders.
	got = Format(English, "tray.adapter_prefix", map[string]string{"name": "{error}"})
	if got != "Adapter: {error}" {
		t.Errorf("value was rescanned or dropped: %q", got)
	}
	// Repeated placeholders are all replaced.
	got = Format(English, "x.repeat", nil)
	if got != "x.repeat" {
		t.Errorf("missing key format = %q", got)
	}
	repeated := replacePlaceholders("{a}-{a}-{b}-{unknown}", map[string]string{"a": "1", "b": "2"})
	if repeated != "1-1-2-{unknown}" {
		t.Errorf("repeated placeholders = %q", repeated)
	}
	if got := replacePlaceholders("plain text", map[string]string{"a": "1"}); got != "plain text" {
		t.Errorf("plain text changed: %q", got)
	}
	if got := replacePlaceholders("{bad name} {a}", map[string]string{"bad name": "x", "a": "y"}); got != "{bad name} y" {
		t.Errorf("invalid placeholder name = %q", got)
	}
}
