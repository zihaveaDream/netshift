package store

import (
	"encoding/json"

	"netshift/internal/locale"
	"netshift/internal/model"
)

// LocaleSectionKey is the settings.json subsection that keeps the interface
// language choice. It is independent of the appearance and window sections so
// both can be updated on their own while sharing the same save lock.
const LocaleSectionKey = "locale"

// LocaleSettings is the locale subsection of settings.json. The empty
// language (or an unknown one) resolves to the default Simplified Chinese UI.
type LocaleSettings struct {
	Language string `json:"language,omitempty"`
}

// Normalize maps aliases and unknown values to a supported language code.
func (l LocaleSettings) Normalize() LocaleSettings {
	return LocaleSettings{Language: locale.Normalize(l.Language)}
}

// EffectiveLanguage is the supported code to show, defaulting to Chinese.
func (l LocaleSettings) EffectiveLanguage() string { return locale.Normalize(l.Language) }

// LocaleFromSettings reads the locale subsection out of a decoded
// settings.json document. A missing, malformed or unknown value reads as the
// default Simplified Chinese language.
func LocaleFromSettings(settings model.Settings) LocaleSettings {
	raw, ok := settings.Extra[LocaleSectionKey]
	if !ok {
		return LocaleSettings{Language: locale.Chinese}
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return LocaleSettings{Language: locale.Chinese}
	}
	var lang string
	if value, ok := doc["language"]; ok {
		_ = json.Unmarshal(value, &lang)
	}
	return LocaleSettings{Language: locale.Normalize(lang)}
}

// ApplyLocaleSettings updates the locale subsection of settings in place,
// keeping every other field of that subsection and every other section of
// settings.json untouched. It only edits the copy passed in; the store's
// UpdateSettings writes it under the shared settings lock.
func ApplyLocaleSettings(settings *model.Settings, lang string) {
	if settings == nil {
		return
	}
	doc := map[string]json.RawMessage{}
	if raw, ok := settings.Extra[LocaleSectionKey]; ok {
		var existing map[string]json.RawMessage
		if err := json.Unmarshal(raw, &existing); err == nil && existing != nil {
			doc = existing
		}
	}
	encoded, err := json.Marshal(locale.Normalize(lang))
	if err != nil {
		return
	}
	doc["language"] = encoded
	raw, err := json.Marshal(doc)
	if err != nil {
		return
	}
	if settings.Extra == nil {
		settings.Extra = map[string]json.RawMessage{}
	}
	settings.Extra[LocaleSectionKey] = raw
}

// LoadLocaleSettings reads the stored interface language through the same
// protected settings loader as every other section.
func (s *Store) LoadLocaleSettings() (LocaleSettings, error) {
	settings, err := s.LoadSettings()
	if err != nil {
		return LocaleSettings{Language: locale.Chinese}, err
	}
	return LocaleFromSettings(settings), nil
}

// SaveLocaleSettings persists the interface language atomically under the
// shared settings lock, merging with the latest file so concurrent changes to
// appearance, windows or unknown sections are preserved. On any failure the
// old file stays as it was.
func (s *Store) SaveLocaleSettings(settings LocaleSettings) error {
	normalized := settings.Normalize()
	_, err := s.UpdateSettings(func(current *model.Settings) {
		ApplyLocaleSettings(current, normalized.Language)
	})
	return err
}
