package store

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Default log rotation: a 5 MB threshold and ten backup copies. Rotation is
// off by default and only runs for the current session when explicitly
// enabled; it never deletes a backup or any existing user file.
const (
	DefaultLogRotationBytes int64 = 5 << 20
	DefaultLogRotationKeep        = 10
)

// LogRotationConfig is the session-level rotation setting. Enabled is false
// by default; MaxBytes is the size at which the current log is archived, and
// Keep is how many rotation backups may be created before rotation stops
// (older backups are never deleted to make room).
type LogRotationConfig struct {
	Enabled  bool
	MaxBytes int64
	Keep     int
}

type logPathState struct {
	mu       sync.Mutex
	rotation LogRotationConfig
	notice   string
	rotated  int
}

var logStates = struct {
	sync.Mutex
	m map[string]*logPathState
}{m: map[string]*logPathState{}}

func logStateFor(path string) *logPathState {
	logStates.Lock()
	defer logStates.Unlock()
	st := logStates.m[path]
	if st == nil {
		st = &logPathState{rotation: LogRotationConfig{MaxBytes: DefaultLogRotationBytes, Keep: DefaultLogRotationKeep}}
		logStates.m[path] = st
	}
	return st
}

// SetLogRotation explicitly enables or disables session-level log rotation.
// The caller is expected to have explained the size threshold, the backup
// count and the impact to the user; the setting is not written to
// settings.json and resets to off on the next start.
func (s *Store) SetLogRotation(enabled bool, maxBytes int64, keep int) error {
	if enabled {
		if maxBytes <= 0 {
			return fmt.Errorf("日志轮换阈值必须大于 0 字节")
		}
		if keep <= 0 {
			return fmt.Errorf("日志轮换保留份数必须大于 0")
		}
	}
	st := logStateFor(s.LogPath())
	st.mu.Lock()
	defer st.mu.Unlock()
	if enabled {
		st.rotation = LogRotationConfig{Enabled: true, MaxBytes: maxBytes, Keep: keep}
		st.notice = fmt.Sprintf("日志轮换已开启：达到 %s 时保留备份并开始新日志，最多 %d 份；已有备份和用户文件不会自动删除", sizeText(maxBytes), keep)
	} else {
		st.rotation.Enabled = false
		st.notice = "日志轮换已关闭（本次运行）"
	}
	return nil
}

// LogRotation returns the current session configuration, the latest rotation
// notice and how many times this session rotated.
func (s *Store) LogRotation() (LogRotationConfig, string, int) {
	st := logStateFor(s.LogPath())
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.rotation, st.notice, st.rotated
}

// logBackupPrefix is the name prefix of rotation backups next to the log.
func logBackupPrefix(path string) string { return filepath.Base(path) + ".bak-" }

// countLogBackups counts existing rotation backups without ever removing
// them; pre-existing files with the same prefix count toward the limit and
// are left untouched.
func countLogBackups(path string) int {
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return 0
	}
	prefix := logBackupPrefix(path)
	n := 0
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), prefix) {
			n++
		}
	}
	return n
}

// appendLog rotates the log first when enabled and the threshold is reached,
// then appends text. Rotation writes a verified exclusive backup and starts a
// fresh log; at the retention limit it stops rotating instead of deleting any
// backup or user file.
func (s *Store) appendLog(text string) error {
	st := logStateFor(s.LogPath())
	st.mu.Lock()
	defer st.mu.Unlock()
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	if st.rotation.Enabled {
		if fi, err := os.Stat(s.LogPath()); err == nil && !fi.IsDir() && fi.Size() > 0 && fi.Size()+int64(len(text)) >= st.rotation.MaxBytes {
			s.rotateLogLocked(st)
		}
	}
	f, err := os.OpenFile(s.LogPath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(text)
	return err
}

func (s *Store) rotateLogLocked(st *logPathState) {
	path := s.LogPath()
	if n := countLogBackups(path); n >= st.rotation.Keep {
		st.notice = fmt.Sprintf("已有 %d 份日志轮换备份，达到保留数 %d，未再轮换；不会自动删除任何备份或用户文件", n, st.rotation.Keep)
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		st.notice = "读取日志以轮换失败，原日志保持不变：" + err.Error()
		return
	}
	base := filepath.Join(s.Dir, fmt.Sprintf("%s.bak-%s", filepath.Base(path), s.clock().Format("20060102-150405")))
	backup := ""
	for n := 0; n < dhcpBackupAttempts; n++ {
		backup = base
		if n > 0 {
			backup = fmt.Sprintf("%s-%d", base, n)
		}
		err = writeFileExclusive(backup, raw)
		if err == nil {
			break
		}
		if !os.IsExist(err) {
			st.notice = "创建日志备份失败，原日志保持不变：" + err.Error()
			return
		}
		if n == dhcpBackupAttempts-1 {
			st.notice = "日志备份文件名均已被占用，原日志保持不变"
			return
		}
	}
	back, err := os.ReadFile(backup)
	if err != nil || !bytes.Equal(back, raw) {
		_ = os.Remove(backup)
		st.notice = "日志备份回读校验失败，原日志保持不变"
		return
	}
	tmp, err := os.CreateTemp(s.Dir, filepath.Base(path)+".rotate-*.tmp")
	if err != nil {
		st.notice = "创建新日志临时文件失败，原日志保持不变：" + err.Error()
		return
	}
	tmpName := tmp.Name()
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		st.notice = "创建新日志临时文件失败，原日志保持不变：" + err.Error()
		return
	}
	if err := renameOverwrite(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		st.notice = "切换新日志失败，原日志保持不变：" + err.Error()
		return
	}
	st.rotated++
	st.notice = fmt.Sprintf("日志达到 %s，已保留备份 %s 并开始新日志", sizeText(int64(len(raw))), filepath.Base(backup))
}
