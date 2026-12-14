package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"netshift/internal/model"
)

// Namespace keys in settings.json owned by this file. Other keys — including
// favourite_adapters, route_wizard_combos and fields written by later builds —
// are preserved as raw JSON on every write.
const (
	SettingsProfilePreferences = "profile_preferences"
	SettingsRecommendations    = "recommendations"
)

var (
	profilePrefsKeys   = []string{"profiles", "collapsed_locations", "sort_mode"}
	recommendationKeys = []string{"bindings", "ignored"}
)

// LoadProfilePreferences reads the profile_preferences namespace from
// settings.json. A missing or empty file yields empty preferences. A damaged
// file or namespace is backed up byte for byte and verified before the error
// is returned; a version from a newer layout is refused the same way.
func (s *Store) LoadProfilePreferences() (model.ProfilePreferences, error) {
	var prefs model.ProfilePreferences
	found, err := s.loadSettingsNamespace(SettingsProfilePreferences, &prefs)
	if err != nil {
		return model.ProfilePreferences{}, err
	}
	if found {
		prefs.Normalize()
	}
	return prefs, nil
}

// SaveProfilePreferences writes the profile_preferences namespace of
// settings.json atomically, preserving every other field in the file. When
// the namespace is added to an existing settings.json for the first time the
// old file is backed up and verified before the replacement.
func (s *Store) SaveProfilePreferences(prefs model.ProfilePreferences) error {
	prefs = prefs.Clone()
	prefs.Normalize()
	return s.saveSettingsNamespace(SettingsProfilePreferences, profilePrefsKeys, prefs)
}

// LoadRecommendations reads the recommendations namespace from settings.json.
func (s *Store) LoadRecommendations() (model.RecommendationState, error) {
	var state model.RecommendationState
	found, err := s.loadSettingsNamespace(SettingsRecommendations, &state)
	if err != nil {
		return model.RecommendationState{}, err
	}
	if found {
		state.Normalize()
	}
	return state, nil
}

// SaveRecommendations writes the recommendations namespace of settings.json.
func (s *Store) SaveRecommendations(state model.RecommendationState) error {
	state = state.Clone()
	state.Normalize()
	return s.saveSettingsNamespace(SettingsRecommendations, recommendationKeys, state)
}

// readSettingsFile returns the raw bytes of settings.json, whether it exists
// and any read error other than not-exist. An empty or whitespace-only file
// is reported as absent content.
func (s *Store) readSettingsFile() (raw []byte, existed bool, err error) {
	raw, err = os.ReadFile(s.SettingsPath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF}))
	if len(trimmed) == 0 {
		return raw, true, nil
	}
	return raw, true, nil
}

// settingsVersionError reports a settings.json written by a newer layout.
// Load backs it up and reports it; Save refuses to overwrite it.
type settingsVersionError struct {
	got int
	max int
}

func (e settingsVersionError) Error() string {
	return fmt.Sprintf("设置文件版本 %d 高于本程序支持的 %d", e.got, e.max)
}

// parseSettingsObject validates that raw holds a JSON object with a version
// this build understands and returns its top-level fields.
func parseSettingsObject(raw []byte) (map[string]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF}))
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, fmt.Errorf("不是 JSON 设置文件")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &fields); err != nil {
		return nil, fmt.Errorf("设置文件无法解析：%w", err)
	}
	if fields == nil {
		return nil, fmt.Errorf("不是 JSON 设置文件")
	}
	if v, ok := fields["version"]; ok {
		var n int
		if err := json.Unmarshal(v, &n); err != nil {
			return nil, fmt.Errorf("设置文件版本无效：%w", err)
		}
		if n > model.SettingsVersion {
			return nil, settingsVersionError{got: n, max: model.SettingsVersion}
		}
	}
	return fields, nil
}

func settingsIsEmpty(raw []byte) bool {
	return len(bytes.TrimSpace(bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF}))) == 0
}

// loadSettingsNamespace reads one namespace from settings.json. Damaged files
// or namespaces are backed up and verified first; when even the backup fails
// the error says so and the caller keeps its defaults.
func (s *Store) loadSettingsNamespace(ns string, out any) (bool, error) {
	raw, existed, err := s.readSettingsFile()
	if err != nil {
		return false, err
	}
	if !existed || settingsIsEmpty(raw) {
		return false, nil
	}
	fields, perr := parseSettingsObject(raw)
	if perr != nil {
		backup, berr := s.backupSettings(raw)
		if berr != nil {
			return false, fmt.Errorf("%s 无法读取（%v），且无法备份（%v）；为避免覆盖后丢失原文件，备份成功前不会写入该文件", SettingsFile, perr, berr)
		}
		return false, fmt.Errorf("%s 无法读取（%v），原文件已备份为 %s", SettingsFile, perr, filepath.Base(backup))
	}
	nsRaw, ok := fields[ns]
	if !ok {
		return false, nil
	}
	trimmed := bytes.TrimSpace(nsRaw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return false, nil
	}
	if trimmed[0] != '{' {
		backup, berr := s.backupSettings(raw)
		if berr != nil {
			return false, fmt.Errorf("%s 的 %s 无法读取（不是 JSON 对象），且无法备份（%v）；为避免覆盖后丢失原文件，备份成功前不会写入该文件", SettingsFile, ns, berr)
		}
		return false, fmt.Errorf("%s 的 %s 无法读取（不是 JSON 对象），原文件已备份为 %s", SettingsFile, ns, filepath.Base(backup))
	}
	if err := json.Unmarshal(trimmed, out); err != nil {
		backup, berr := s.backupSettings(raw)
		if berr != nil {
			return false, fmt.Errorf("%s 的 %s 无法读取（%v），且无法备份（%v）；为避免覆盖后丢失原文件，备份成功前不会写入该文件", SettingsFile, ns, err, berr)
		}
		return false, fmt.Errorf("%s 的 %s 无法读取（%v），原文件已备份为 %s", SettingsFile, ns, err, filepath.Base(backup))
	}
	return true, nil
}

// saveSettingsNamespace merges value into one namespace of settings.json,
// preserving every other top-level field and every unknown key inside the
// namespace, then writes the file atomically.
func (s *Store) saveSettingsNamespace(ns string, knownKeys []string, value any) error {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	raw, existed, err := s.readSettingsFile()
	if err != nil {
		return err
	}
	fields := map[string]json.RawMessage{}
	backedUp := false
	if existed && !settingsIsEmpty(raw) {
		parsed, perr := parseSettingsObject(raw)
		if perr != nil {
			if _, newer := perr.(settingsVersionError); newer {
				return fmt.Errorf("%s，未保存", perr.Error())
			}
			if _, berr := s.backupSettings(raw); berr != nil {
				return fmt.Errorf("%s 无法读取（%v），且无法备份（%v）；已阻止覆盖以免丢失原文件", SettingsFile, perr, berr)
			}
			backedUp = true
		} else {
			fields = parsed
		}
	}
	// Merge the namespace, keeping unknown keys inside it.
	existing := map[string]json.RawMessage{}
	nsPresent := false
	if old, ok := fields[ns]; ok {
		nsPresent = true
		trimmed := bytes.TrimSpace(old)
		if len(trimmed) > 0 && bytes.Equal(trimmed, []byte("null")) == false {
			if err := json.Unmarshal(old, &existing); err != nil {
				return fmt.Errorf("%s 的 %s 无法合并（%v），未保存", SettingsFile, ns, err)
			}
		}
	}
	known := map[string]bool{}
	for _, k := range knownKeys {
		known[k] = true
	}
	hadKnown := false
	for k := range existing {
		if known[k] {
			hadKnown = true
			break
		}
	}
	foreignOnly := nsPresent && len(existing) > 0 && !hadKnown
	valRaw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	valMap := map[string]json.RawMessage{}
	if err := json.Unmarshal(valRaw, &valMap); err != nil {
		return err
	}
	for _, k := range knownKeys {
		if v, ok := valMap[k]; ok {
			existing[k] = v
		} else {
			delete(existing, k)
		}
	}
	for k, v := range valMap {
		if !known[k] {
			existing[k] = v
		}
	}
	mergedRaw, err := json.Marshal(existing)
	if err != nil {
		return err
	}
	fields[ns] = mergedRaw
	// Version: keep a valid existing version, fill it in when absent.
	version := model.SettingsVersion
	if v, ok := fields["version"]; ok {
		var n int
		if err := json.Unmarshal(v, &n); err == nil && n > 0 && n <= model.SettingsVersion {
			version = n
		}
	}
	versionRaw, _ := json.Marshal(version)
	fields["version"] = versionRaw

	// The first write of this namespace into an existing settings.json — or
	// the first write of our known keys into a namespace holding only foreign
	// keys — backs up and verifies the original before replacing it.
	needBackup := existed && !settingsIsEmpty(raw) && !backedUp && (!nsPresent || foreignOnly)

	if needBackup {
		if _, berr := s.backupSettings(raw); berr != nil {
			return fmt.Errorf("%s 无法备份原文件（%v），未保存", SettingsFile, berr)
		}
	}

	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(fields); err != nil {
		return err
	}
	data := buf.Bytes()
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	tmp := s.SettingsPath() + ".tmp"
	if err := writeFileExclusive(tmp, data); err != nil {
		return err
	}
	if err := verifyNamespaceFile(tmp, data, ns); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := renameOverwrite(tmp, s.SettingsPath()); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// verifyNamespaceFile reads the temporary file back: the bytes must match
// what was written, the document must parse with a supported version, and the
// namespace must be present and valid JSON.
func verifyNamespaceFile(path string, wantRaw []byte, ns string) error {
	back, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(back, wantRaw) {
		return fmt.Errorf("%s 写入后回读内容不一致，原文件未改动", SettingsFile)
	}
	fields, err := parseSettingsObject(back)
	if err != nil {
		return fmt.Errorf("%s 写入后无法回读，原文件未改动：%w", SettingsFile, err)
	}
	if _, ok := fields[ns]; !ok {
		return fmt.Errorf("%s 写入后缺少 %s，原文件未改动", SettingsFile, ns)
	}
	return nil
}
