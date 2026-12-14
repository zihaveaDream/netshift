// Package locale holds NetShift's small local translation catalog. Chinese is
// the source language and the fallback for every other language: a key that
// has no translation in the chosen language reads from the Chinese catalog,
// and a key missing everywhere is shown as itself so a missing label is
// visible instead of blank.
package locale

import "strings"

// Supported interface languages. Chinese is the default and the source
// language of the catalog.
const (
	Chinese = "zh-CN"
	English = "en"
)

// catalogs maps a normalized language tag to its key -> text table.
var catalogs = map[string]map[string]string{
	Chinese: catalogZhCN,
	English: catalogEn,
}

// Normalize turns a language tag or one of its common aliases into a
// supported code. Empty and unknown values select the default Chinese UI.
func Normalize(lang string) string {
	tag := strings.ToLower(strings.TrimSpace(lang))
	tag = strings.ReplaceAll(tag, "_", "-")
	switch {
	case tag == "", tag == "zh", tag == "zh-cn", tag == "zh-hans", tag == "zh-hans-cn":
		return Chinese
	case tag == "en", tag == "en-us", tag == "en-gb":
		return English
	}
	return Chinese
}

// DisplayName returns the current language's own name for a language code.
func DisplayName(lang string) string {
	normalized := Normalize(lang)
	key := "locale.name.en"
	if normalized == Chinese {
		key = "locale.name.zh"
	}
	return Text(normalized, key)
}

// Text returns the text for key in lang, falling back to Chinese when the
// language has no entry, and to key itself when neither catalog does.
func Text(lang, key string) string {
	return lookup(catalogs, Normalize(lang), key)
}

// HasKey reports whether key has a translation in lang or its fallback.
func HasKey(lang, key string) bool {
	normalized := Normalize(lang)
	if _, ok := catalogs[normalized][key]; ok {
		return true
	}
	_, ok := catalogs[Chinese][key]
	return ok
}

// Format returns the key's text with {name} placeholders replaced from vars.
// Unknown placeholders and placeholders with no value stay literal, and
// inserted values are not scanned for more placeholders.
func Format(lang, key string, vars map[string]string) string {
	return replacePlaceholders(Text(lang, key), vars)
}

// lookup reads key from the chosen catalog with the Chinese fallback and
// then the key itself. It is separate from Text so fallback behaviour can be
// tested against small catalogs.
func lookup(texts map[string]map[string]string, lang, key string) string {
	if text, ok := texts[lang][key]; ok && text != "" {
		return text
	}
	if lang != Chinese {
		if text, ok := texts[Chinese][key]; ok && text != "" {
			return text
		}
	}
	return key
}

func replacePlaceholders(template string, vars map[string]string) string {
	if len(vars) == 0 || !strings.ContainsRune(template, '{') {
		return template
	}
	var out strings.Builder
	out.Grow(len(template))
	for i := 0; i < len(template); {
		start := strings.IndexByte(template[i:], '{')
		if start < 0 {
			out.WriteString(template[i:])
			break
		}
		start += i
		out.WriteString(template[i:start])
		end := strings.IndexByte(template[start+1:], '}')
		if end < 0 {
			out.WriteString(template[start:])
			break
		}
		end += start + 1
		name := template[start+1 : end]
		if value, ok := vars[name]; ok && validPlaceholderName(name) {
			out.WriteString(value)
		} else {
			out.WriteString(template[start : end+1])
		}
		i = end + 1
	}
	return out.String()
}

func validPlaceholderName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '.', r == '-':
		default:
			return false
		}
	}
	return true
}
