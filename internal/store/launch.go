package store

// SettingsLaunch is the launch/startup preferences namespace of settings.json.
// It is stored through the shared settings namespace writer, which takes the
// same settingsMu lock as appearance, profile preferences, recommendations and
// other namespaces and preserves every unknown top-level and inner field.
const SettingsLaunch = "launch"

var launchPrefKeys = []string{"close_to_tray", "open_at_login"}

// LaunchPrefs holds the user's launch and close-window choices. Everything is
// off by default, matching the original behavior: closing the main window
// exits and the app does not register a login startup entry.
type LaunchPrefs struct {
	CloseToTray bool `json:"close_to_tray,omitempty"`
	OpenAtLogin bool `json:"open_at_login,omitempty"`
}

// Clone returns a copy of the preferences.
func (p LaunchPrefs) Clone() LaunchPrefs { return p }

// LoadLaunchPrefs reads the launch namespace of settings.json. A missing file
// or namespace yields defaults (both false); damaged/newer files follow the
// shared protected loader and are reported without writing.
func (s *Store) LoadLaunchPrefs() (LaunchPrefs, error) {
	var prefs LaunchPrefs
	if _, err := s.loadSettingsNamespace(SettingsLaunch, &prefs); err != nil {
		return LaunchPrefs{}, err
	}
	return prefs, nil
}

// SaveLaunchPrefs writes only the launch namespace of settings.json through
// the shared namespace writer (settingsMu protected, atomic, verified and
// preserving every other field and unknown inner key).
func (s *Store) SaveLaunchPrefs(prefs LaunchPrefs) error {
	return s.saveSettingsNamespace(SettingsLaunch, launchPrefKeys, prefs.Clone())
}
