package sysnet

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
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

// ListHostsBackups lists versioned backups next to path, newest version first.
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
		if e.IsDir() {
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
		if err != nil {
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

// writeHostsBytesAtomic writes want into a temporary file in the same
// directory, verifies the read-back bytes, preserves perm and replaces path
// atomically. On any failure the temporary file is removed and the original
// target is untouched.
func writeHostsBytesAtomic(path string, want []byte, perm os.FileMode) error {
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
	if err := os.Chmod(tmpName, perm); err != nil {
		return fmt.Errorf("设置 hosts 权限失败，原文件未改动：%w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("替换 hosts 文件失败，原文件未改动：%w", err)
	}
	committed = true
	back, err = os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("回读 hosts 文件失败：%w", err)
	}
	if !bytes.Equal(back, want) {
		return fmt.Errorf("hosts 文件回读校验不一致")
	}
	return nil
}

// RestoreHostsBackup restores the raw bytes of a versioned backup. Before
// replacing the current file it creates a fresh versioned backup of the
// current bytes; any backup/write/verification failure leaves the current
// hosts file whole.
func RestoreHostsBackup(path string, backup HostsBackup) error {
	if path == "" {
		path = DefaultHostsPath()
	}
	raw, err := os.ReadFile(backup.Path)
	if err != nil {
		return fmt.Errorf("读取 hosts 备份失败，当前文件未改动：%w", err)
	}
	perm := os.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		if st.IsDir() {
			return fmt.Errorf("%s 是一个目录，不能恢复 hosts", path)
		}
		perm = st.Mode().Perm()
		currentRaw, rerr := os.ReadFile(path)
		if rerr != nil {
			return fmt.Errorf("读取当前 hosts 失败，未恢复：%w", rerr)
		}
		if _, berr := writeHostsBackup(path, currentRaw); berr != nil {
			return fmt.Errorf("恢复前备份当前 hosts 失败，未恢复：%w", berr)
		}
	} else if !os.IsNotExist(err) {
		return err
	} else if bst, err := os.Stat(backup.Path); err == nil {
		perm = bst.Mode().Perm()
	}
	if err := writeHostsBytesAtomic(path, raw, perm); err != nil {
		return err
	}
	return nil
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
