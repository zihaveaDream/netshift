package store

import (
	"netshift/internal/sysnet"
)

// SettingsProxyPreferences is the independent namespace in settings.json
// holding local proxy schemes, recent-use order and the account-bound
// original snapshot. It shares settingsMu and the atomic namespaced writer
// with the preference file's other namespaces, preserving unknown fields.
const SettingsProxyPreferences = "proxy_preferences"

var proxyPreferenceKeys = []string{"schemes", "recent", "original"}

// LoadProxyPreferences reads the proxy_preferences namespace from
// settings.json. A missing namespace yields empty preferences; a damaged
// file is backed up and reported by the shared namespace loader.
func (s *Store) LoadProxyPreferences() (sysnet.ProxyPreferences, error) {
	// Share settingsMu with every settings.json reader/writer so migration
	// backups and atomic namespace updates never interleave.
	settingsMu.Lock()
	defer settingsMu.Unlock()
	var prefs sysnet.ProxyPreferences
	found, err := s.loadSettingsNamespace(SettingsProxyPreferences, &prefs)
	if err != nil {
		return sysnet.ProxyPreferences{}, err
	}
	if found {
		prefs.Normalize()
	}
	return prefs, nil
}

// SaveProxyPreferences writes the proxy_preferences namespace atomically,
// preserving every other settings.json field and unknown namespace keys.
// The first write into an existing file backs up and verifies the original
// through the shared namespaced writer.
func (s *Store) SaveProxyPreferences(prefs sysnet.ProxyPreferences) error {
	prefs = prefs.Clone()
	prefs.Normalize()
	return s.saveSettingsNamespace(SettingsProxyPreferences, proxyPreferenceKeys, prefs)
}
