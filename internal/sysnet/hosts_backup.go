package sysnet

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// HostsBackup is one versioned pre-change copy of a hosts file. Version 1 is
// the legacy hosts.netshift.bak file; later versions are -2, -3, … Each is
// created exclusively and verified by reading the bytes back.
type HostsBackup struct {
	Version int
	Path    string
	Size    int64
	ModTime time.Time
	Legacy  bool
}

func hostsBackupBase(path string) string { return path + ".netshift.bak" }

func hostsBackupPath(path string, version int) string {
	if version <= 1 {
		return hostsBackupBase(path)
	}
	return fmt.Sprintf("%s-%d", hostsBackupBase(path), version)
}

// ListHostsBackups lists regular versioned backup files next to path,
// newest version first. Directories, symlinks and unrelated files are not
// listed, so a restore target can never be a non-regular or foreign file.
func ListHostsBackups(path string) ([]HostsBackup, error) {
	if path == "" {
		path = DefaultHostsPath()
	}
	dir := filepath.Dir(path)
	base := filepath.Base(hostsBackupBase(path))
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []HostsBackup
	for _, e := range entries {
		if e.IsDir() || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		name := e.Name()
		version := 0
		switch {
		case name == base:
			version = 1
		case strings.HasPrefix(name, base+"-"):
			n, err := strconv.Atoi(strings.TrimPrefix(name, base+"-"))
			if err != nil || n < 2 {
				continue
			}
			version = n
		default:
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		out = append(out, HostsBackup{
			Version: version,
			Path:    filepath.Join(dir, name),
			Size:    info.Size(),
			ModTime: info.ModTime(),
			Legacy:  version == 1,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version > out[j].Version })
	return out, nil
}

func sameHostsBackupPath(a, b string) bool {
	as, err1 := filepath.Abs(filepath.Clean(a))
	bs, err2 := filepath.Abs(filepath.Clean(b))
	if err1 == nil {
		a = as
	}
	if err2 == nil {
		b = bs
	}
	return a == b || (runtime.GOOS == "windows" && strings.EqualFold(a, b))
}

// CheckHostsBackup verifies that backup is the regular versioned backup file
// corresponding to path and version, and returns its frozen content
// fingerprint.
func CheckHostsBackup(path string, backup HostsBackup) (HostsFingerprint, error) {
	if path == "" {
		path = DefaultHostsPath()
	}
	if backup.Version < 1 {
		return HostsFingerprint{}, fmt.Errorf("备份版本无效：v%d", backup.Version)
	}
	expected := hostsBackupPath(path, backup.Version)
	if !sameHostsBackupPath(backup.Path, expected) {
		return HostsFingerprint{}, fmt.Errorf("所选备份 %s 不是 hosts 的 v%d 版本备份文件", backup.Path, backup.Version)
	}
	_, fp, err := inspectHostsFile(backup.Path)
	if err != nil {
		return HostsFingerprint{}, err
	}
	if !fp.Exists || !fp.Regular {
		return HostsFingerprint{}, fmt.Errorf("所选备份 %s 不是常规版本文件", backup.Path)
	}
	return fp, nil
}

func maxHostsBackupVersion(path string) int {
	backups, err := ListHostsBackups(path)
	if err != nil || len(backups) == 0 {
		return 0
	}
	max := 0
	for _, b := range backups {
		if b.Version > max {
			max = b.Version
		}
	}
	return max
}

// writeHostsBackup creates the next versioned backup of raw exclusively and
// verifies it by reading the bytes back. Existing backup/user files are never
// overwritten; an error aborts the save before the source is touched.
func writeHostsBackup(path string, raw []byte) (HostsBackup, error) {
	version := maxHostsBackupVersion(path) + 1
	if version < 1 {
		version = 1
	}
	bakPath := hostsBackupPath(path, version)
	if err := writeExclusiveVerifiedHosts(bakPath, raw, 0o644); err != nil {
		return HostsBackup{}, err
	}
	st, err := os.Stat(bakPath)
	if err != nil {
		return HostsBackup{}, err
	}
	return HostsBackup{Version: version, Path: bakPath, Size: st.Size(), ModTime: st.ModTime(), Legacy: version == 1}, nil
}

func writeExclusiveVerifiedHosts(path string, raw []byte, perm os.FileMode) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	_, werr := f.Write(raw)
	cerr := f.Close()
	if werr != nil {
		_ = os.Remove(path)
		return werr
	}
	if cerr != nil {
		_ = os.Remove(path)
		return cerr
	}
	back, err := os.ReadFile(path)
	if err != nil {
		_ = os.Remove(path)
		return err
	}
	if !bytes.Equal(back, raw) {
		_ = os.Remove(path)
		return fmt.Errorf("备份 %s 回读校验失败", filepath.Base(path))
	}
	return nil
}

// Test injection points for publish/read-back failures; production uses the
// real file operations.
var (
	hostsBeforePublishHook func(tmpPath string)
	hostsReadAfterPublish  = os.ReadFile
)

// writeHostsBytesAtomic writes want into an exclusive temporary file in the
// same directory, verifies its read-back bytes, runs beforePublish (the last
// external-change check), then publishes it with platform-native semantics:
// existing targets are replaced through ReplaceFileW on Windows (preserving
// the original DACL/attributes and reporting ACL merge errors), while a new
// target is created exclusively without replacing anything that appeared.
// Pre-publish failures leave the original target untouched; a post-publish
// read-back failure returns ErrHostsPublishedVerify because the target was
// already replaced.
func writeHostsBytesAtomic(path string, want []byte, perm os.FileMode, existed bool, beforePublish func() error) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".netshift-hosts-*.tmp")
	if err != nil {
		return fmt.Errorf("创建 hosts 临时文件失败，原文件未改动：%w", err)
	}
	tmpName := tmp.Name()
	closed, committed := false, false
	defer func() {
		if !closed {
			_ = tmp.Close()
		}
		if !committed {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(want); err != nil {
		return fmt.Errorf("写入 hosts 临时文件失败，原文件未改动：%w", err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("同步 hosts 临时文件失败，原文件未改动：%w", err)
	}
	if err := tmp.Close(); err != nil {
		closed = true
		return fmt.Errorf("关闭 hosts 临时文件失败，原文件未改动：%w", err)
	}
	closed = true
	back, err := os.ReadFile(tmpName)
	if err != nil {
		return fmt.Errorf("回读 hosts 临时文件失败，原文件未改动：%w", err)
	}
	if !bytes.Equal(back, want) {
		return fmt.Errorf("hosts 临时文件回读校验失败，原文件未改动")
	}
	if hook := hostsBeforePublishHook; hook != nil {
		hook(tmpName)
	}
	if beforePublish != nil {
		if err := beforePublish(); err != nil {
			return err
		}
	}
	if err := publishHostsTemp(tmpName, path, existed, perm); err != nil {
		return fmt.Errorf("替换 hosts 文件失败，原文件未改动：%w", err)
	}
	committed = true
	back, err = hostsReadAfterPublish(path)
	if err != nil {
		return fmt.Errorf("%w：%v", ErrHostsPublishedVerify, err)
	}
	if !bytes.Equal(back, want) {
		return fmt.Errorf("%w：回读内容与写入不一致", ErrHostsPublishedVerify)
	}
	return nil
}

// RestoreHostsBackup restores the raw bytes of a versioned backup. It freezes
// the current target and selected backup fingerprints at call time and runs
// the same pre-publish final re-check as the checked UI flow.
func RestoreHostsBackup(path string, backup HostsBackup) error {
	if path == "" {
		path = DefaultHostsPath()
	}
	targetFP, err := FingerprintHostsFile(path)
	if err != nil {
		return fmt.Errorf("读取当前 hosts 指纹失败，未恢复：%w", err)
	}
	backupFP, err := CheckHostsBackup(path, backup)
	if err != nil {
		return err
	}
	return RestoreHostsBackupChecked(path, backup, targetFP, backupFP)
}

// RestoreHostsBackupChecked restores backup only if it is still the regular
// versioned file with expectedBackup fingerprint and the current target still
// matches expectedTarget, re-checking both immediately before publishing.
func RestoreHostsBackupChecked(path string, backup HostsBackup, expectedTarget, expectedBackup HostsFingerprint) error {
	if path == "" {
		path = DefaultHostsPath()
	}
	if backup.Version < 1 {
		return fmt.Errorf("备份版本无效：v%d", backup.Version)
	}
	if !sameHostsBackupPath(backup.Path, hostsBackupPath(path, backup.Version)) {
		return fmt.Errorf("所选备份 %s 不是 hosts 的 v%d 版本备份文件", backup.Path, backup.Version)
	}
	raw, backupNow, err := inspectHostsFile(backup.Path)
	if err != nil {
		return fmt.Errorf("读取 hosts 备份失败，当前文件未改动：%w", err)
	}
	if !backupNow.Exists || !backupNow.Regular {
		return fmt.Errorf("所选备份 %s 不是常规版本文件，当前文件未改动", backup.Path)
	}
	if !backupNow.Equal(expectedBackup) {
		return fmt.Errorf("%w（备份 v%d，当前文件未改动）", ErrHostsBackupChanged, backup.Version)
	}
	currentRaw, targetNow, err := inspectHostsFile(path)
	if err != nil {
		return fmt.Errorf("读取当前 hosts 失败，未恢复：%w", err)
	}
	if targetNow.Exists && !targetNow.Regular {
		return fmt.Errorf("%s 不是常规 hosts 文件，不能恢复", path)
	}
	if !targetNow.Equal(expectedTarget) {
		return fmt.Errorf("%w（确认后当前文件发生变化，未恢复）", ErrHostsChanged)
	}
	perm := os.FileMode(0o644)
	if targetNow.Exists {
		if st, err := os.Stat(path); err == nil {
			perm = st.Mode().Perm()
		} else if !os.IsNotExist(err) {
			return err
		}
		if _, berr := writeHostsBackup(path, currentRaw); berr != nil {
			return fmt.Errorf("恢复前备份当前 hosts 失败，未恢复：%w", berr)
		}
	} else if bst, err := os.Stat(backup.Path); err == nil {
		perm = bst.Mode().Perm()
	}
	beforePublish := func() error {
		_, fpNow, err := inspectHostsFile(path)
		if err != nil {
			return fmt.Errorf("发布前复查 hosts 文件失败：%w", err)
		}
		if !fpNow.Equal(expectedTarget) {
			return fmt.Errorf("%w（发布前复查发现当前文件变化，未恢复）", ErrHostsChanged)
		}
		_, bfp, err := inspectHostsFile(backup.Path)
		if err != nil {
			return fmt.Errorf("发布前复查 hosts 备份失败：%w", err)
		}
		if !bfp.Exists || !bfp.Regular || !bfp.Equal(expectedBackup) {
			return fmt.Errorf("%w（发布前复查发现备份变化，未恢复）", ErrHostsBackupChanged)
		}
		return nil
	}
	return writeHostsBytesAtomic(path, raw, perm, targetNow.Exists, beforePublish)
}

func encodeUTF16Hosts(text string, little bool) []byte {
	units := utf16.Encode([]rune(text))
	out := make([]byte, 2+2*len(units))
	if little {
		out[0], out[1] = 0xFF, 0xFE
		for i, u := range units {
			binary.LittleEndian.PutUint16(out[2+2*i:], u)
		}
	} else {
		out[0], out[1] = 0xFE, 0xFF
		for i, u := range units {
			binary.BigEndian.PutUint16(out[2+2*i:], u)
		}
	}
	return out
}
