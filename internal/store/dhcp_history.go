package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"netshift/internal/model"
	"netshift/internal/netcfg"
)

// DHCPHistoryFile holds the DHCP lease history, next to ip.dat.
const DHCPHistoryFile = "dhcp_history.json"

// DHCPHistoryPath returns the full path of dhcp_history.json.
func (s *Store) DHCPHistoryPath() string { return filepath.Join(s.Dir, DHCPHistoryFile) }

func (s *Store) dhcpHistoryBackupPath(t time.Time) string {
	return filepath.Join(s.Dir, fmt.Sprintf("%s.bak-%s", DHCPHistoryFile, t.Format("20060102-150405")))
}

// clock is the time the backup file names carry; tests fix it.
func (s *Store) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// savedHistory is the history the store last wrote: its version and the size
// and modification time of the file it became. A save of the same version
// over an unchanged file is skipped.
type savedHistory struct {
	version model.DHCPVersion
	size    int64
	mod     time.Time
}

// LoadDHCPHistory reads the DHCP lease history, whatever encoding an editor
// left the file in (see netcfg.DecodeText). A missing or empty file is not an
// error and yields an empty history with the default limit. A file that does
// not parse is backed up byte for byte and replaced in memory by an empty
// history, so a damaged file never stops the app; the error says so. When
// even the backup cannot be written, the error says that too and the store
// refuses to write the file until a backup succeeds (see SaveDHCPHistory),
// so an automatic save never destroys the one copy of what the user had.
func (s *Store) LoadDHCPHistory() (model.DHCPHistory, error) {
	raw, err := os.ReadFile(s.DHCPHistoryPath())
	if err != nil {
		if os.IsNotExist(err) {
			s.damaged = false
			return model.NewDHCPHistory(), nil
		}
		return model.NewDHCPHistory(), err
	}
	text := strings.TrimPrefix(netcfg.DecodeText(raw), "\ufeff")
	if strings.TrimSpace(text) == "" {
		s.damaged = false
		return model.NewDHCPHistory(), nil
	}
	var h model.DHCPHistory
	if err := json.Unmarshal([]byte(text), &h); err != nil {
		if berr := s.backupDHCPHistory(raw); berr != nil {
			s.damaged = true
			return model.NewDHCPHistory(), fmt.Errorf("%s 无法解析，且无法备份（%v）；为避免覆盖后丢失原文件，备份成功前不会写入该文件", DHCPHistoryFile, berr)
		}
		s.damaged = false
		return model.NewDHCPHistory(), fmt.Errorf("%s 无法解析（原文件已备份为 dhcp_history.json.bak-时间戳）：%w", DHCPHistoryFile, err)
	}
	s.damaged = false
	h.Normalize()
	h.Trim()
	return h, nil
}

// backupDHCPHistory copies raw next to the history as a time-stamped backup.
func (s *Store) backupDHCPHistory(raw []byte) error {
	return os.WriteFile(s.dhcpHistoryBackupPath(s.clock()), raw, 0o644)
}

// backupDamaged backs up the damaged file now, for a save that would
// overwrite it. A file that is gone is nothing to protect any more.
func (s *Store) backupDamaged() error {
	raw, err := os.ReadFile(s.DHCPHistoryPath())
	if err != nil {
		if os.IsNotExist(err) {
			s.damaged = false
			return nil
		}
		return err
	}
	if err := s.backupDHCPHistory(raw); err != nil {
		return err
	}
	s.damaged = false
	return nil
}

// SaveDHCPHistory writes the history as UTF-8 with a byte order mark, the
// way Save writes ip.dat, so the Notepad of an older Windows 10 cannot turn
// the Chinese adapter names into mojibake. The history is normalized and cut
// first, on a copy: the caller's entries are not touched. It writes a
// temporary file and renames it over the old one, so an interrupted save
// leaves the previous file whole. Saving the version the file already holds
// is skipped, unless the file changed since; a damaged file that could not
// be backed up is not overwritten until its backup succeeds.
func (s *Store) SaveDHCPHistory(h model.DHCPHistory) error {
	if s.damaged {
		if err := s.backupDamaged(); err != nil {
			return fmt.Errorf("%s 无法解析且无法备份（%v），已阻止覆盖以免丢失原文件；请手动备份或处理后重试", DHCPHistoryFile, err)
		}
	}
	h = h.NormalizedCopy()
	version := h.Version()
	if s.saved != nil && s.saved.version == version && s.historyFileUnchanged() {
		return nil
	}
	var buf bytes.Buffer
	// The previous file's size is the best guess of this one's; a growing
	// buffer would otherwise be copied several times on the way.
	if s.saved != nil && s.saved.size < 1<<30 {
		buf.Grow(int(s.saved.size) + 1024)
	} else {
		buf.Grow(256*len(h.Entries) + 1024)
	}
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(&h); err != nil {
		return err
	}
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	tmp := s.DHCPHistoryPath() + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := renameOverwrite(tmp, s.DHCPHistoryPath()); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	s.writes++
	s.saved = nil
	if st, err := os.Stat(s.DHCPHistoryPath()); err == nil {
		s.saved = &savedHistory{version: version, size: st.Size(), mod: st.ModTime()}
	}
	return nil
}

// renameOverwrite renames tmp over dst, trying a few more times when
// Windows refuses because another process holds one of the files for a
// moment (see transientRenameError): 5, 10, 20 and 40 ms apart. Any other
// error is returned at once; the temporary file is the caller's to remove.
func renameOverwrite(tmp, dst string) error {
	err := os.Rename(tmp, dst)
	for attempt := 0; err != nil && transientRenameError(err) && attempt < 4; attempt++ {
		time.Sleep(time.Duration(5<<attempt) * time.Millisecond)
		err = os.Rename(tmp, dst)
	}
	return err
}

// historyFileUnchanged reports whether the history file still is what the
// store last wrote.
func (s *Store) historyFileUnchanged() bool {
	st, err := os.Stat(s.DHCPHistoryPath())
	return err == nil && s.saved != nil && st.Size() == s.saved.size && st.ModTime().Equal(s.saved.mod)
}
