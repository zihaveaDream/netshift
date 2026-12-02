package store

import (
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

// LoadDHCPHistory reads the DHCP lease history, whatever encoding an editor
// left the file in (see netcfg.DecodeText). A missing or empty file is not an
// error and yields an empty history with the default limit. A file that does
// not parse is backed up byte for byte and replaced in memory by an empty
// history, so a damaged file never stops the app; the error says so.
func (s *Store) LoadDHCPHistory() (model.DHCPHistory, error) {
	raw, err := os.ReadFile(s.DHCPHistoryPath())
	if err != nil {
		if os.IsNotExist(err) {
			return model.NewDHCPHistory(), nil
		}
		return model.NewDHCPHistory(), err
	}
	text := strings.TrimPrefix(netcfg.DecodeText(raw), "\ufeff")
	if strings.TrimSpace(text) == "" {
		return model.NewDHCPHistory(), nil
	}
	var h model.DHCPHistory
	if err := json.Unmarshal([]byte(text), &h); err != nil {
		_ = os.WriteFile(s.dhcpHistoryBackupPath(time.Now()), raw, 0o644)
		return model.NewDHCPHistory(), fmt.Errorf("%s 无法解析（原文件已备份为 dhcp_history.json.bak-时间戳）：%w", DHCPHistoryFile, err)
	}
	h.Normalize()
	h.Trim()
	return h, nil
}

// SaveDHCPHistory writes the history as UTF-8 with a byte order mark, the
// way Save writes ip.dat, so the Notepad of an older Windows 10 cannot turn
// the Chinese adapter names into mojibake. The history is normalized and cut
// first. It writes a temporary file and renames it over the old one, so an
// interrupted save leaves the previous file whole.
func (s *Store) SaveDHCPHistory(h model.DHCPHistory) error {
	h = h.Clone()
	h.Normalize()
	h.Trim()
	data, err := json.MarshalIndent(h, "", "  ")
	if err != nil {
		return err
	}
	out := make([]byte, 0, len(data)+4)
	out = append(out, '\xEF', '\xBB', '\xBF')
	out = append(out, data...)
	out = append(out, '\n')
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	tmp := s.DHCPHistoryPath() + ".tmp"
	if err := os.WriteFile(tmp, out, 0o644); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, s.DHCPHistoryPath()); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
