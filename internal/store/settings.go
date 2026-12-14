package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"netshift/internal/model"
)

// errSettingsNewer marks a settings.json written by a newer layout. It is
// backed up and refused, never overwritten by this version.
var errSettingsNewer = errors.New("设置文件版本高于当前支持版本")

// SettingsFile is the optional preferences file next to ip.dat, created on
// demand when a favorite or a named wizard combination is saved.
const SettingsFile = "settings.json"

const settingsBackupAttempts = 20

// 多个 Store 实例可能共用同一个目录。设置文件的迁移和各分区的读改写必须串行。
var settingsMu sync.Mutex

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
		return model.Settings{}, fmt.Errorf("设置文件版本 %d 高于本程序支持的 %d：%w", s.Version, model.SettingsVersion, errSettingsNewer)
	}
	if s.Version <= 0 {
		s.Version = model.SettingsVersion
	}
	s.Normalize()
	return s, nil
}

// rawSettingsVersion reads the version field of a JSON object without
// applying defaults: a missing field is version 0 (older than the first
// explicit version), which still counts as an old layout to back up on its
// first structural upgrade.
func rawSettingsVersion(raw []byte) int {
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	var v struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return 0
	}
	return v.Version
}

// LoadSettings reads settings.json. A missing or empty file is an empty
// preference set and is not created. A file that does not parse, or was
// written by a newer layout, is backed up byte for byte and verified before
// the error is returned; when even that backup fails the error says so and
// SaveSettings refuses to overwrite the file. A file that cannot be read is
// also left untouched until a later load can read it.
func (s *Store) LoadSettings() (model.Settings, error) {
	settingsMu.Lock()
	defer settingsMu.Unlock()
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
		if rawSettingsVersion(raw) >= model.SettingsVersion {
			return settings, nil
		}
		// First structural upgrade of an older file: validate the decoded
		// content, keep a verified byte-for-byte backup, then write the
		// upgraded file atomically and read it back before using it.
		backup, berr := s.backupSettings(raw)
		if berr != nil {
			return empty, fmt.Errorf("%s 是旧版布局且无法备份（%v），已保留原文件不升级", SettingsFile, berr)
		}
		settings.Version = model.SettingsVersion
		if err := s.writeSettingsAtomic(settings, raw); err != nil {
			return empty, fmt.Errorf("%s 已备份为 %s，但旧版布局升级失败（%v），原文件保持不变", SettingsFile, filepath.Base(backup), err)
		}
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
	settingsMu.Lock()
	defer settingsMu.Unlock()
	return s.saveSettings(settings, nil)
}

// UpdateSettings 在最新磁盘内容上修改本模块负责的字段，提交成功后才返回新状态。
// mutate 仅修改传入的副本，不调用存储方法。
func (s *Store) UpdateSettings(mutate func(*model.Settings)) (model.Settings, error) {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	var next model.Settings
	err := s.saveSettings(model.Settings{}, func(current *model.Settings) {
		mutate(current)
		current.Normalize()
		next = current.Clone()
	})
	if err != nil {
		return model.Settings{}, err
	}
	return next, nil
}

func (s *Store) saveSettings(settings model.Settings, mutate func(*model.Settings)) error {
	path := s.SettingsPath()
	settings = settings.Clone()
	settings.Normalize()
	if settings.Version > model.SettingsVersion {
		return fmt.Errorf("设置文件版本 %d 高于本程序支持的 %d，未保存", settings.Version, model.SettingsVersion)
	}
	settings.Version = model.SettingsVersion
	var previous []byte
	if raw, err := os.ReadFile(path); err == nil {
		if len(bytes.TrimSpace(bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF}))) == 0 {
			raw = nil
		}
		existing, derr := decodeSettings(raw)
		if len(raw) == 0 {
			// 与 LoadSettings 一致，空文件按首次写入处理。
		} else if derr != nil {
			if errors.Is(derr, errSettingsNewer) {
				return fmt.Errorf("%s 版本高于本程序支持的版本，未保存以免降级覆盖（原文件保持不变）：%v", SettingsFile, derr)
			}
			if _, berr := s.backupSettings(raw); berr != nil {
				return fmt.Errorf("%s 无法读取且无法备份（%v），已阻止覆盖以免丢失原文件；请手动备份或处理后重试", SettingsFile, berr)
			}
			if mutate != nil {
				return fmt.Errorf("%s 已备份，无法在损坏的设置上保存局部修改：%w", SettingsFile, derr)
			}
		} else {
			previous = raw
			if mutate != nil {
				settings = existing
			} else {
				settings.Extra = mergeSettingsExtra(existing.Extra, settings.Extra)
			}
			if rawSettingsVersion(raw) < model.SettingsVersion {
				if _, berr := s.backupSettings(raw); berr != nil {
					return fmt.Errorf("%s 是旧版布局且无法备份（%v），已阻止覆盖以免丢失原文件", SettingsFile, berr)
				}
			}
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if mutate != nil {
		settings.Version = model.SettingsVersion
		mutate(&settings)
	}
	return s.writeSettingsAtomic(settings, previous)
}

// mergeSettingsExtra keeps every unknown field of existing that settings does
// not already carry; fields already present in settings take precedence.
func mergeSettingsExtra(settings, existing map[string]json.RawMessage) map[string]json.RawMessage {
	if len(existing) == 0 {
		return settings
	}
	if settings == nil {
		settings = map[string]json.RawMessage{}
	}
	for k, v := range existing {
		if _, ok := settings[k]; ok {
			continue
		}
		settings[k] = append(json.RawMessage(nil), v...)
	}
	return settings
}

// writeSettingsAtomic encodes settings, writes a temporary file exclusively,
// reads it back verified, then renames it over the real file.
func (s *Store) writeSettingsAtomic(settings model.Settings, previous []byte) error {
	path := s.SettingsPath()
	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	doc, err := settingsDocument(settings, previous)
	if err != nil {
		return err
	}
	if err := enc.Encode(doc); err != nil {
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
	if a.AppearanceValue() != b.AppearanceValue() {
		return false
	}
	aw, bw := a.WindowValue(), b.WindowValue()
	if (aw.Main == nil) != (bw.Main == nil) {
		return false
	}
	if aw.Main != nil && *aw.Main != *bw.Main {
		return false
	}
	if len(aw.Children) != len(bw.Children) {
		return false
	}
	for k, v := range aw.Children {
		if bw.Children[k] != v {
			return false
		}
	}
	if len(a.Extra) != len(b.Extra) {
		return false
	}
	for k, v := range a.Extra {
		w, ok := b.Extra[k]
		if !ok || !sameRawJSON(v, w) {
			return false
		}
	}
	return true
}

// sameRawJSON compares two JSON values regardless of whitespace.
func sameRawJSON(a, b json.RawMessage) bool {
	var ac, bc bytes.Buffer
	if json.Compact(&ac, a) != nil || json.Compact(&bc, b) != nil {
		return bytes.Equal(bytes.TrimSpace(a), bytes.TrimSpace(b))
	}
	return bytes.Equal(ac.Bytes(), bc.Bytes())
}
