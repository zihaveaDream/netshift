package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"netshift/internal/model"
)

// SettingsFile is the optional preferences file next to ip.dat, created on
// demand when a favorite or a named wizard combination is saved.
const SettingsFile = "settings.json"

const settingsBackupAttempts = 20

// SettingsPath returns the full path of settings.json.
func (s *Store) SettingsPath() string { return filepath.Join(s.Dir, SettingsFile) }

// decodeSettings validates and parses the preferences file. Every field is
// optional; unknown keys are ignored, so an older file still loads. A file
// from a newer layout is refused rather than silently downgraded.
func decodeSettings(raw []byte) (model.Settings, error) {
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return model.Settings{}, fmt.Errorf("不是 JSON 设置文件")
	}
	var s model.Settings
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return model.Settings{}, fmt.Errorf("设置文件无法解析：%w", err)
	}
	if s.Version > model.SettingsVersion {
		return model.Settings{}, fmt.Errorf("设置文件版本 %d 高于本程序支持的 %d", s.Version, model.SettingsVersion)
	}
	if s.Version <= 0 {
		s.Version = model.SettingsVersion
	}
	s.Normalize()
	return s, nil
}

// LoadSettings reads settings.json. A missing or empty file is an empty
// preference set and is not created. A file that does not parse, or was
// written by a newer layout, is backed up byte for byte and verified before
// the error is returned; when even that backup fails the error says so and
// SaveSettings refuses to overwrite the file. A file that cannot be read is
// also left untouched until a later load can read it.
func (s *Store) LoadSettings() (model.Settings, error) {
	empty := model.Settings{Version: model.SettingsVersion}
	raw, err := os.ReadFile(s.SettingsPath())
	if err != nil {
		if os.IsNotExist(err) {
			return empty, nil
		}
		return empty, err
	}
	if len(bytes.TrimSpace(bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF}))) == 0 {
		return empty, nil
	}
	settings, derr := decodeSettings(raw)
	if derr == nil {
		return settings, nil
	}
	backup, berr := s.backupSettings(raw)
	if berr != nil {
		return empty, fmt.Errorf("%s 无法读取（%v），且无法备份（%v）；为避免覆盖后丢失原文件，备份成功前不会写入该文件", SettingsFile, derr, berr)
	}
	return empty, fmt.Errorf("%s 无法读取（%v），原文件已备份为 %s", SettingsFile, derr, filepath.Base(backup))
}

// backupSettings copies raw to a fresh time-stamped backup name, created
// exclusively, and checks the copy by reading it back. An existing file is
// never overwritten; the next free suffix is tried instead.
func (s *Store) backupSettings(raw []byte) (string, error) {
	base := filepath.Join(s.Dir, fmt.Sprintf("%s.bak-%s", SettingsFile, s.clock().Format("20060102-150405")))
	for n := 0; n < settingsBackupAttempts; n++ {
		path := base
		if n > 0 {
			path = fmt.Sprintf("%s-%d", base, n)
		}
		err := writeExclusiveVerified(path, raw)
		if err == nil {
			return path, nil
		}
		if !os.IsExist(err) {
			return "", err
		}
	}
	return "", fmt.Errorf("%s 的 %d 个备份名均已被占用", filepath.Base(base), settingsBackupAttempts)
}

// SaveSettings writes settings.json atomically: a temporary file created
// exclusively in the same directory, read back and checked to parse as the
// same normalized content, then renamed over the old file. An existing file
// that does not check out is backed up and verified before being replaced; a
// backup or write that fails leaves the old file exactly as it was. Callers'
// settings are normalized on a copy and never modified in place.
func (s *Store) SaveSettings(settings model.Settings) error {
	path := s.SettingsPath()
	settings = settings.Clone()
	settings.Normalize()
	if settings.Version > model.SettingsVersion {
		return fmt.Errorf("设置文件版本 %d 高于本程序支持的 %d，未保存", settings.Version, model.SettingsVersion)
	}
	settings.Version = model.SettingsVersion
	if raw, err := os.ReadFile(path); err == nil {
		if _, derr := decodeSettings(raw); derr != nil {
			if _, berr := s.backupSettings(raw); berr != nil {
				return fmt.Errorf("%s 无法读取且无法备份（%v），已阻止覆盖以免丢失原文件；请手动备份或处理后重试", SettingsFile, berr)
			}
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(&settings); err != nil {
		return err
	}
	data := buf.Bytes()
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := writeFileExclusive(tmp, data); err != nil {
		return err
	}
	if err := verifySettingsFile(tmp, data, settings); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := renameOverwrite(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// verifySettingsFile reads the temporary file back, checks it parses and
// holds exactly the normalized settings that were written.
func verifySettingsFile(path string, wantRaw []byte, want model.Settings) error {
	back, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(back, wantRaw) {
		return fmt.Errorf("%s 写入后回读内容不一致，原文件未改动", SettingsFile)
	}
	got, err := decodeSettings(back)
	if err != nil {
		return fmt.Errorf("%s 写入后无法回读，原文件未改动：%w", SettingsFile, err)
	}
	if !sameSettings(got, want) {
		return fmt.Errorf("%s 写入后回读与写入内容不一致，原文件未改动", SettingsFile)
	}
	return nil
}

// sameSettings compares two normalized settings, comparing times by instant
// because JSON drops the monotonic clock reading.
func sameSettings(a, b model.Settings) bool {
	if a.Version != b.Version || len(a.FavoriteAdapters) != len(b.FavoriteAdapters) || len(a.RouteWizardCombos) != len(b.RouteWizardCombos) {
		return false
	}
	for i := range a.FavoriteAdapters {
		if a.FavoriteAdapters[i] != b.FavoriteAdapters[i] {
			return false
		}
	}
	for i := range a.RouteWizardCombos {
		x, y := a.RouteWizardCombos[i], b.RouteWizardCombos[i]
		if x.Name != y.Name || x.InternetGUID != y.InternetGUID || x.BusinessGUID != y.BusinessGUID ||
			x.Gateway != y.Gateway || x.RemoveDefault != y.RemoveDefault || len(x.Networks) != len(y.Networks) {
			return false
		}
		if !x.UpdatedAt.Equal(y.UpdatedAt) {
			return false
		}
		for k := range x.Networks {
			if x.Networks[k] != y.Networks[k] {
				return false
			}
		}
	}
	return true
}
