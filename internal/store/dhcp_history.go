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

// dhcpBackupAttempts is how many names the backup of a damaged history file
// tries: the time-stamped one, then -1, -2, … up to this many in all.
const dhcpBackupAttempts = 20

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

// savedHistory is the history the store last wrote: its limit settings and
// records as written, with DNS lists of their own so an edit in place of
// the caller's entries shows in the comparison, and the size and time of
// the file it became. A save of the same content over an unchanged file is
// skipped. While a structural migration is blocked because its pre-migration
// backup could not be written, migrationBlocked says so and every save
// retries the backup first instead of writing.
type savedHistory struct {
	schema           int
	limit            int
	unlimited        bool
	entries          []model.DHCPHistoryEntry
	size             int64
	mod              time.Time
	migrationBlocked bool
}

func (s *savedHistory) history() model.DHCPHistory {
	return model.DHCPHistory{Schema: s.schema, Limit: s.limit, Unlimited: s.unlimited, Entries: s.entries}
}

// dhcpMigrationBackupPath is the name of the pre-migration copy of the
// history: apart from the .bak-<time> copies of files that did not parse,
// so a rollback can name the file the migration started from.
func (s *Store) dhcpMigrationBackupPath(t time.Time) string {
	return filepath.Join(s.Dir, fmt.Sprintf("%s.bak-migration-%s", DHCPHistoryFile, t.Format("20060102-150405")))
}

// existingDHCPMigrationBackup reports whether a pre-migration backup with
// exactly raw's bytes already sits next to the file: the migration runs
// once, and a retried load or save does not pile up copies.
func (s *Store) existingDHCPMigrationBackup(raw []byte) bool {
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return false
	}
	prefix := DHCPHistoryFile + ".bak-migration-"
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		if got, err := os.ReadFile(filepath.Join(s.Dir, e.Name())); err == nil && bytes.Equal(got, raw) {
			return true
		}
	}
	return false
}

// backupDHCPMigration copies raw, the bytes of an old-structure history
// about to be replaced by the current structure, to an exclusive
// pre-migration file and reads it back byte for byte. An existing verified
// backup of the same bytes is reused. Nothing is overwritten; a backup that
// cannot be written, does not read back or differs is removed and reported.
func (s *Store) backupDHCPMigration(raw []byte) error {
	if s.existingDHCPMigrationBackup(raw) {
		return nil
	}
	base := s.dhcpMigrationBackupPath(s.clock())
	path := ""
	for n := 0; n < dhcpBackupAttempts; n++ {
		path = base
		if n > 0 {
			path = fmt.Sprintf("%s-%d", base, n)
		}
		err := writeFileExclusive(path, raw)
		if err == nil {
			break
		}
		if !os.IsExist(err) {
			return err
		}
		if n == dhcpBackupAttempts-1 {
			return fmt.Errorf("%s 的 %d 个备份名均已被占用", filepath.Base(base), dhcpBackupAttempts)
		}
	}
	back, err := os.ReadFile(path)
	if err != nil {
		_ = os.Remove(path)
		return err
	}
	if !bytes.Equal(back, raw) {
		_ = os.Remove(path)
		return fmt.Errorf("备份 %s 与原文件不一致", filepath.Base(path))
	}
	return nil
}

// LoadDHCPHistory reads the DHCP lease history, whatever encoding an editor
// left the file in (see netcfg.DecodeText). A missing or empty file is not an
// error and yields an empty history with the default limit. A file that does
// not parse is backed up byte for byte and replaced in memory by an empty
// history, so a damaged file never stops the app; the error says so. When
// even the backup cannot be written, the error says that too and the store
// refuses to write the file until a backup succeeds (see SaveDHCPHistory),
// so an automatic save never destroys the one copy of what the user had.
// A file that cannot be read at all is never written over either, until a
// load has read it.
func (s *Store) LoadDHCPHistory() (model.DHCPHistory, error) {
	q := dhcpQueueFor(s.DHCPHistoryPath())
	q.writeMu.Lock()
	defer q.writeMu.Unlock()
	raw, err := os.ReadFile(s.DHCPHistoryPath())
	if err != nil {
		if os.IsNotExist(err) {
			s.damaged, s.unreadable = false, false
			return model.NewDHCPHistory(), nil
		}
		s.unreadable = true
		return model.NewDHCPHistory(), fmt.Errorf("%s 无法读取（%v）；为避免覆盖未读出的内容，在成功读取之前（关闭占用该文件的程序后重启 NetShift）不会写入该文件", DHCPHistoryFile, err)
	}
	s.unreadable = false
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
	if h.Schema < model.DHCPHistorySchema {
		// An old-structure file: back it up exclusively and verify the copy
		// byte for byte before anything may write the new structure. When
		// that fails the original stays as it is and no save is allowed
		// until the backup succeeds.
		if err := s.backupDHCPMigration(raw); err != nil {
			s.saved = &savedHistory{schema: h.Schema, migrationBlocked: true}
			h.Normalize()
			h.Trim()
			return h, fmt.Errorf("%s 结构迁移前的备份无法写入或核对失败（%v）；原文件保持不变，备份成功前不会写入该文件", DHCPHistoryFile, err)
		}
		h.Schema = model.DHCPHistorySchema
	}
	s.damaged = false
	h.Normalize()
	h.Trim()
	return h, nil
}

// backupDHCPHistory copies raw next to the history as a time-stamped
// backup. The backup is created exclusively, so a file of that name (a
// backup written in the same second) is never overwritten: the next free
// number is used instead, up to dhcpBackupAttempts. The bytes written are
// read back and must equal raw, or the backup counts as failed.
func (s *Store) backupDHCPHistory(raw []byte) error {
	base := s.dhcpHistoryBackupPath(s.clock())
	path := ""
	for n := 0; n < dhcpBackupAttempts; n++ {
		path = base
		if n > 0 {
			path = fmt.Sprintf("%s-%d", base, n)
		}
		err := writeFileExclusive(path, raw)
		if err == nil {
			break
		}
		if !os.IsExist(err) {
			return err
		}
		if n == dhcpBackupAttempts-1 {
			return fmt.Errorf("%s 的 %d 个备份名均已被占用", filepath.Base(base), dhcpBackupAttempts)
		}
	}
	back, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(back, raw) {
		return fmt.Errorf("备份 %s 与原文件不一致", filepath.Base(path))
	}
	return nil
}

// writeFileExclusive writes data to a new file, and only a new one: an
// existing file of that name is an error, not overwritten. A failed write
// leaves nothing behind.
func writeFileExclusive(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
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
// leaves the previous file whole. Saving the content the file already holds
// is skipped, compared record by record, unless the file changed since; a
// damaged file that could not be backed up is not overwritten until its
// backup succeeds, and a file that could not be read is not overwritten at
// all until a load has read it.
func (s *Store) saveDHCPHistoryLocked(h model.DHCPHistory) error {
	if s.unreadable {
		if _, err := os.Stat(s.DHCPHistoryPath()); !os.IsNotExist(err) {
			return fmt.Errorf("%s 上次无法读取，已阻止覆盖以免丢失未读出的内容；请关闭占用该文件的程序后重启 NetShift", DHCPHistoryFile)
		}
		s.unreadable = false
	}
	if s.damaged {
		if err := s.backupDamaged(); err != nil {
			return fmt.Errorf("%s 无法解析且无法备份（%v），已阻止覆盖以免丢失原文件；请手动备份或处理后重试", DHCPHistoryFile, err)
		}
	}
	if s.saved != nil && s.saved.migrationBlocked {
		raw, err := os.ReadFile(s.DHCPHistoryPath())
		if err != nil {
			if os.IsNotExist(err) {
				s.saved = nil
			} else {
				return fmt.Errorf("%s 结构迁移前的备份尚未成功（%v），已阻止写入以免覆盖原文件", DHCPHistoryFile, err)
			}
		} else if err := s.backupDHCPMigration(raw); err != nil {
			return fmt.Errorf("%s 结构迁移前的备份无法写入或核对失败（%v），已阻止写入以免覆盖原文件", DHCPHistoryFile, err)
		} else {
			s.saved = nil
		}
	}
	// A first save over an old-structure file this store never loaded still
	// migrates safely: the old bytes are backed up exclusively and verified
	// before the new structure replaces them.
	if s.saved == nil {
		if raw, err := os.ReadFile(s.DHCPHistoryPath()); err == nil && len(bytes.TrimSpace(raw)) > 0 {
			text := strings.TrimPrefix(netcfg.DecodeText(raw), "\ufeff")
			var probe struct {
				Schema int `json:"schema"`
			}
			if json.Unmarshal([]byte(text), &probe) == nil && probe.Schema < model.DHCPHistorySchema {
				if err := s.backupDHCPMigration(raw); err != nil {
					return fmt.Errorf("%s 结构迁移前的备份无法写入或核对失败（%v），已阻止写入以免覆盖原文件", DHCPHistoryFile, err)
				}
			}
		}
	}
	h = h.NormalizedCopy()
	if s.saved != nil && model.SameHistoryContent(s.saved.history(), h) && s.historyFileUnchanged() {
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
	if err := writeFileExclusive(tmp, buf.Bytes()); err != nil {
		return err
	}
	if err := renameOverwrite(tmp, s.DHCPHistoryPath()); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	s.writes++
	s.saved = &savedHistory{schema: h.Schema, limit: h.Limit, unlimited: h.Unlimited, entries: h.Clone().Entries}
	if st, err := os.Stat(s.DHCPHistoryPath()); err == nil {
		s.saved.size, s.saved.mod = st.Size(), st.ModTime()
	}
	return nil
}

// renameOverwrite renames tmp over dst, trying a few more times when
// Windows refuses because another process holds one of the files for a
// moment (see transientRenameError): 5, 10, 20 and 40 ms apart. Any other
// error is returned at once; the temporary file is the caller's to remove.
func renameOverwrite(tmp, dst string) error {
	return retryPublish(func() error { return os.Rename(tmp, dst) })
}

// 临时占用时仅重试发布步骤。需要核对旧文件的调用方每次都在回调中检查。
func retryPublish(publish func() error) error {
	err := publish()
	for attempt := 0; err != nil && transientRenameError(err) && attempt < 4; attempt++ {
		time.Sleep(time.Duration(5<<attempt) * time.Millisecond)
		err = publish()
	}
	return err
}

// historyFileUnchanged reports whether the history file still is what the
// store last wrote.
func (s *Store) historyFileUnchanged() bool {
	st, err := os.Stat(s.DHCPHistoryPath())
	return err == nil && s.saved != nil && st.Size() == s.saved.size && st.ModTime().Equal(s.saved.mod)
}
