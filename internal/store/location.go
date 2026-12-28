package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// DataLocation 不接受设置文件指定的任意路径。两个候选目录由启动进程提供。
type DataLocation struct {
	Dir, UserDir string
	Installed    bool
	Migrated     bool
	Pending      bool
	Problem      string
}

type locationPreference struct {
	Request string `json:"request,omitempty"`
}

const locationNamespace = "data_location"

// 迁移和导出保护只识别防火墙本地数据。访问事件始终在内存中。
const (
	FirewallSnapshotsDir = "firewall-snapshots"
	FirewallTagsFile     = "firewall-tags.json"
	FirewallEvidenceFile = "firewall-access-records.json"
)

func sameDirectory(a, b string) bool {
	return a != "" && b != "" && strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

// 记录迁移意图时只保存这对目录的摘要。复制到其他位置或换账户后指令失效。
func locationID(src, dst string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.ToLower(filepath.Clean(src)+"\x00"+filepath.Clean(dst)))))
}

func readLocation(dir string) (locationPreference, error) {
	var p locationPreference
	raw, err := os.ReadFile(filepath.Join(dir, SettingsFile))
	if os.IsNotExist(err) || (err == nil && settingsIsEmpty(raw)) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	var doc struct {
		Location locationPreference `json:"data_location"`
	}
	err = json.Unmarshal(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf}), &doc)
	return doc.Location, err
}

// ResolveLocation 仅在用户明确安排迁移时才复制数据；常规启动不创建文件。
func ResolveLocation(exeDir, localAppData, installDir string) (DataLocation, error) {
	if !filepath.IsAbs(exeDir) || !filepath.IsAbs(localAppData) {
		return DataLocation{}, fmt.Errorf("程序目录或当前账户的本地数据目录无效")
	}
	user := filepath.Join(localAppData, "NetShift")
	loc := DataLocation{Dir: exeDir, UserDir: user, Installed: sameDirectory(exeDir, installDir)}
	if sameDirectory(exeDir, user) {
		return loc, nil
	}
	// 同一台机器上另一用户的安装目录不作为本账户的便携数据源。
	if !loc.Installed && strings.EqualFold(filepath.Base(exeDir), "netshift") && strings.EqualFold(filepath.Base(filepath.Dir(exeDir)), "Programs") {
		if st, err := os.Stat(filepath.Join(exeDir, "Uninstall.exe")); err == nil && st.Mode().IsRegular() {
			loc.Installed = true
			if !sameDirectory(filepath.Dir(filepath.Dir(exeDir)), localAppData) {
				loc.Dir = user
				return loc, nil
			}
		}
	}
	id := locationID(exeDir, user)
	pref, prefErr := readLocation(exeDir)
	if prefErr == nil && pref.Request == id {
		loc.Pending = true
		if st, err := os.Lstat(user); os.IsNotExist(err) {
			if err := migrateLocation(exeDir, user); err != nil {
				return loc, fmt.Errorf("数据迁移未完成，保留原目录：%w", err)
			}
			loc.Migrated = true
		} else if err != nil {
			return loc, err
		} else if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return loc, fmt.Errorf("目标不是常规目录，已停止迁移：%s", user)
		} else if dest, err := readLocation(user); err != nil || dest.Request != id {
			return loc, fmt.Errorf("目标目录 %s 已存在且与迁移请求不符，已停止切换", user)
		}
		loc.Dir = user
		loc.Pending = false
		return loc, nil
	}
	if !loc.Installed {
		return loc, nil
	}
	for _, file := range []string{ProfileFile, LegacyFile} {
		if _, err := os.Stat(filepath.Join(exeDir, file)); err == nil {
			return loc, nil
		} else if !os.IsNotExist(err) {
			return loc, err
		}
	}
	loc.Dir = user
	return loc, nil
}

// ScheduleMigration 不在有活动写入时切换 Store；下一次启动取得单实例锁后执行。
func (l DataLocation) ScheduleMigration(enable bool) error {
	if !filepath.IsAbs(l.Dir) || !filepath.IsAbs(l.UserDir) || sameDirectory(l.Dir, l.UserDir) {
		return fmt.Errorf("没有可用的迁移目标")
	}
	p := locationPreference{}
	if enable {
		if _, err := os.Lstat(l.UserDir); err == nil {
			return fmt.Errorf("目标目录已存在，未覆盖：%s", l.UserDir)
		} else if !os.IsNotExist(err) {
			return err
		}
		p.Request = locationID(l.Dir, l.UserDir)
	}
	if _, err := readLocation(l.Dir); err != nil {
		return fmt.Errorf("原设置读取失败，未保存迁移计划：%w", err)
	}
	return New(l.Dir).saveSettingsNamespace(locationNamespace, []string{"request"}, p)
}

// 仅复制明确属于应用的数据文件，不遍历程序目录中的其他用户文件。
func migrationFiles(src string) ([]string, error) {
	var files []string
	add := func(name string) error {
		info, err := os.Lstat(filepath.Join(src, name))
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s 不是普通数据文件", name)
		}
		files = append(files, name)
		return nil
	}
	for _, file := range []string{SettingsFile, ProfileFile, LegacyFile, DHCPHistoryFile, "environments.json", LogFile, FirewallTagsFile, FirewallEvidenceFile} {
		if err := add(file); err != nil {
			return nil, err
		}
	}
	for _, folder := range []string{SnapshotsDir, IPv6RestoreDir, FirewallSnapshotsDir} {
		dir := filepath.Join(src, folder)
		info, err := os.Lstat(dir)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("快照目录类型异常")
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if !strings.HasSuffix(e.Name(), snapshotSuffix) {
				continue
			}
			if len(files) >= 4096 {
				return nil, fmt.Errorf("迁移文件数量超过 4096")
			}
			if err := add(filepath.Join(folder, e.Name())); err != nil {
				return nil, err
			}
		}
	}
	return files, nil
}

func fileDigest(path string) ([32]byte, error) {
	var sum [32]byte
	f, err := os.Open(path)
	if err != nil {
		return sum, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return sum, err
	}
	copy(sum[:], h.Sum(nil))
	return sum, nil
}

func copyLocationFile(src, dst string, expected [32]byte) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	got, err := fileDigest(dst)
	if err != nil {
		return err
	}
	if got != expected {
		return fmt.Errorf("%s 回读校验失败", dst)
	}
	return nil
}

func migrateLocation(src, dst string) error {
	files, err := migrationFiles(src)
	if err != nil {
		return err
	}
	stage, err := os.MkdirTemp(filepath.Dir(dst), ".netshift-migrate-")
	if err != nil {
		return err
	}
	// 失败时只清理本次创建的文件及空目录，不递归移除任何未知内容。
	backup := filepath.Join(stage, "backups", "before-migration")
	committed := false
	defer func() {
		if committed {
			return
		}
		for _, dir := range []string{stage, backup} {
			for _, file := range files {
				_ = os.Remove(filepath.Join(dir, file))
			}
			_ = os.Remove(filepath.Join(dir, SnapshotsDir))
			_ = os.Remove(filepath.Join(dir, IPv6RestoreDir))
			_ = os.Remove(filepath.Join(dir, FirewallSnapshotsDir))
		}
		_ = os.Remove(backup)
		_ = os.Remove(filepath.Dir(backup))
		_ = os.Remove(stage)
	}()
	sums := map[string][32]byte{}
	for _, file := range files {
		source := filepath.Join(src, file)
		sum, err := fileDigest(source)
		if err != nil {
			return err
		}
		sums[file] = sum
		if err := copyLocationFile(source, filepath.Join(backup, file), sum); err != nil {
			return err
		}
	}
	for _, file := range files {
		if err := copyLocationFile(filepath.Join(backup, file), filepath.Join(stage, file), sums[file]); err != nil {
			return err
		}
	}
	current, err := migrationFiles(src)
	if err != nil {
		return err
	}
	if len(current) != len(files) {
		return fmt.Errorf("复制期间文件列表变化，未切换")
	}
	for _, file := range current {
		sum, err := fileDigest(filepath.Join(src, file))
		if err != nil {
			return err
		}
		if expected, ok := sums[file]; !ok || sum != expected {
			return fmt.Errorf("复制期间 %s 已变化，未切换", file)
		}
	}
	if err := renameNoReplace(stage, dst); err != nil {
		return err
	}
	committed = true
	return nil
}
