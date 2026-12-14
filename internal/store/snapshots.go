package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"netshift/internal/model"
)

// SnapshotsDir is the directory the configuration histories live in, one
// file per adapter, next to the app's other files.
const SnapshotsDir = "snapshots"

// snapshotFileShape is a history file's name: the adapter's GUID, ".json".
// A backup of a damaged one is "<guid>.json.bak-<time>" in the same
// directory, created exclusively and never written over.
const (
	snapshotSuffix       = ".json"
	snapshotTmpSuffix    = ".tmp"
	snapshotBakInfix     = ".bak-"
	snapshotNameTries    = 9
	snapshotChecksumAlgo = "sha256:"
)

// SnapshotsPath returns the directory the histories live in.
func (s *Store) SnapshotsPath() string { return filepath.Join(s.Dir, SnapshotsDir) }

// SnapshotKey is the key a history is stored under: the GUID as Windows
// spells it, trimmed and upper case, so a lower-case spelling finds the
// same file. It is "" for a blank GUID.
func SnapshotKey(guid string) string { return strings.ToUpper(strings.TrimSpace(guid)) }

// snapshotFile validates the key for a file name and returns the path.
func (s *Store) snapshotFile(key string) (string, error) {
	if key == "" {
		return "", fmt.Errorf("网卡缺少 GUID，无法按网卡保存配置快照")
	}
	for _, r := range key {
		switch {
		case r >= '0' && r <= '9', r >= 'A' && r <= 'Z', r == '-', r == '_', r == '{', r == '}':
		default:
			return "", fmt.Errorf("网卡 GUID %q 含有不能用于文件名的字符", key)
		}
	}
	return filepath.Join(s.SnapshotsPath(), key+snapshotSuffix), nil
}

// snapshotEnvelope is what a history file holds: the layout version, the
// checksum of the history, and the history itself. The checksum is taken
// over the history's compact JSON, so the file may be indented for reading
// without breaking it.
type snapshotEnvelope struct {
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	History  json.RawMessage `json:"history"`
}

// LoadSnapshots reads the history of the adapter id from its file. A
// missing file is an empty history. A file that does not check out — the
// checksum differs, it does not parse, a newer layout wrote it, or its
// history or a record names another adapter than the file's key — is
// backed up byte for byte under a name of its own, and the error says so;
// when even the backup cannot be written the error says that too, and
// SaveSnapshots refuses to write the file until a backup succeeds.
func (s *Store) LoadSnapshots(id model.AdapterIdentity) (*model.AdapterHistory, error) {
	empty := model.NewAdapterHistory(id)
	key := SnapshotKey(id.GUID)
	path, err := s.snapshotFile(key)
	if err != nil {
		return empty, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return empty, nil
		}
		return empty, err
	}
	h, derr := decodeSnapshots(raw)
	if derr == nil {
		derr = historyKeyErr(h, key)
	}
	if derr == nil {
		// The GUID is the key; the name is whatever the caller knows the
		// adapter by now, and the file's when the caller named none.
		if strings.TrimSpace(id.Name) != "" {
			h.Adapter.Name = strings.TrimSpace(id.Name)
			h.Adapter.MAC, h.Adapter.Index, h.Adapter.Description = id.MAC, id.Index, id.Description
		}
		return h, nil
	}
	backup, berr := s.backupSnapshots(path, raw)
	if berr != nil {
		return empty, fmt.Errorf("%s 无法读取（%v），且无法备份（%v）；为避免覆盖后丢失原文件，备份成功前不会写入该文件", filepath.Base(path), derr, berr)
	}
	return empty, fmt.Errorf("%s 无法读取（%v），原文件已备份为 %s", filepath.Base(path), derr, filepath.Base(backup))
}

// historyKeyErr reports a history whose adapter, or any record, is not the
// adapter the file is kept under: such a file is not this adapter's
// history, whatever else it says.
func historyKeyErr(h *model.AdapterHistory, key string) error {
	if SnapshotKey(h.Adapter.GUID) != key {
		return fmt.Errorf("历史的网卡 %q 与文件名 %s 不是同一网卡", h.Adapter.GUID, key)
	}
	for _, e := range h.Entries {
		if SnapshotKey(e.Adapter.GUID) != key {
			return fmt.Errorf("记录 %s 属于网卡 %q，不是 %s 的历史", e.ID, e.Adapter.GUID, key)
		}
	}
	return nil
}

// decodeSnapshots checks a history file's bytes and parses them.
func decodeSnapshots(raw []byte) (*model.AdapterHistory, error) {
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	var env snapshotEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("不是快照文件：%w", err)
	}
	if env.Version != model.SnapshotVersion {
		return nil, fmt.Errorf("快照文件版本 %d 与本程序的 %d 不同", env.Version, model.SnapshotVersion)
	}
	sum := sha256.Sum256(compactJSON(env.History))
	if env.Checksum != snapshotChecksumAlgo+hex.EncodeToString(sum[:]) {
		return nil, fmt.Errorf("校验和不符，文件内容已改变")
	}
	var h model.AdapterHistory
	if err := json.Unmarshal(env.History, &h); err != nil {
		return nil, fmt.Errorf("快照内容无法解析：%w", err)
	}
	for _, e := range h.Entries {
		if e == nil {
			return nil, fmt.Errorf("快照内容含有空记录")
		}
	}
	return &h, nil
}

// compactJSON removes the insignificant whitespace of a JSON document, the
// form the checksum is taken over.
func compactJSON(raw []byte) []byte {
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return raw
	}
	return buf.Bytes()
}

// encodeSnapshots renders a history as a file: the history's compact JSON
// with its checksum in the envelope, indented for reading, with a byte order
// mark in front as the other files have, so an old Notepad reads the Chinese
// names.
func encodeSnapshots(h *model.AdapterHistory) ([]byte, error) {
	body, err := json.Marshal(h)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(body)
	env := snapshotEnvelope{Version: model.SnapshotVersion, Checksum: snapshotChecksumAlgo + hex.EncodeToString(sum[:]), History: body}
	out, err := json.MarshalIndent(env, "", " ")
	if err != nil {
		return nil, err
	}
	file := make([]byte, 0, len(out)+4)
	file = append(file, 0xEF, 0xBB, 0xBF)
	file = append(file, out...)
	return append(file, '\n'), nil
}

// SaveSnapshots writes the history to its file: trimmed to its keep count
// first, in a temporary file created exclusively, read back and checked
// byte for byte, then renamed over the old one. A file that is there but
// does not check out, or was written by a newer layout, gets its backup
// first; a file that cannot be backed up is not written over.
func (s *Store) SaveSnapshots(h *model.AdapterHistory) error {
	key := SnapshotKey(h.Adapter.GUID)
	path, err := s.snapshotFile(key)
	if err != nil {
		return err
	}
	if raw, rerr := os.ReadFile(path); rerr == nil {
		if _, derr := decodeSnapshots(raw); derr != nil {
			if _, berr := s.backupSnapshots(path, raw); berr != nil {
				return fmt.Errorf("%s 无法读取且无法备份（%v），已阻止覆盖以免丢失原文件；请手动备份或处理后重试", filepath.Base(path), berr)
			}
		}
	} else if !os.IsNotExist(rerr) {
		return rerr
	}
	h.Version = model.SnapshotVersion
	if h.Keep <= 0 {
		h.Keep = model.DefaultSnapshotKeep
	}
	if err := historyKeyErr(h, key); err != nil {
		return fmt.Errorf("未保存：%w", err)
	}
	h.Trim()
	data, err := encodeSnapshots(h)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.SnapshotsPath(), 0o755); err != nil {
		return err
	}
	tmp, err := s.newSnapshotTemp(path)
	if err != nil {
		return err
	}
	if err := writeFileExclusive(tmp, data); err != nil {
		return err
	}
	if err := verifySnapshotFile(tmp, data); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := renameOverwrite(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// verifySnapshotFile reads the written file back and checks it decodes to
// the same history bytes; the original is untouched until then.
func verifySnapshotFile(path string, written []byte) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	h, err := decodeSnapshots(raw)
	if err != nil {
		return fmt.Errorf("快照文件写入后无法回读，原文件未改动：%w", err)
	}
	_ = h
	if !bytes.Equal(raw, written) {
		return fmt.Errorf("快照文件写入后回读不一致，原文件未改动")
	}
	return nil
}

// newSnapshotTemp returns a free temporary file name next to the history
// file: "<guid>.json.tmp", or a time-stamped variant when that is taken
// (another NetShift saving, a leftover of a crash), never one that exists.
func (s *Store) newSnapshotTemp(path string) (string, error) {
	candidates := []string{path + snapshotTmpSuffix}
	stamp := s.clock().Format("20060102-150405")
	for n := 0; n < snapshotNameTries; n++ {
		name := fmt.Sprintf("%s.%s-%d%s", path, stamp, os.Getpid(), snapshotTmpSuffix)
		if n > 0 {
			name = fmt.Sprintf("%s.%s-%d-%d%s", path, stamp, os.Getpid(), n, snapshotTmpSuffix)
		}
		candidates = append(candidates, name)
	}
	for _, c := range candidates {
		if _, err := os.Lstat(c); os.IsNotExist(err) {
			return c, nil
		}
	}
	return "", fmt.Errorf("%s*.tmp 的临时文件名均已占用", filepath.Base(path))
}

// backupSnapshots copies raw next to the history file as
// "<guid>.json.bak-<time>", under the first free name, created exclusively
// and read back to equal raw; a copy that cannot be written or read back is
// removed and reported.
func (s *Store) backupSnapshots(path string, raw []byte) (string, error) {
	if back, ok := s.matchingSnapshotBackup(path, raw); ok {
		return back, nil
	}
	stamp := s.clock().Format("20060102-150405")
	var name string
	for n := 1; n <= snapshotNameTries; n++ {
		name = fmt.Sprintf("%s%s%s", path, snapshotBakInfix, stamp)
		if n > 1 {
			name = fmt.Sprintf("%s%s%s-%d", path, snapshotBakInfix, stamp, n)
		}
		if _, err := os.Lstat(name); os.IsNotExist(err) {
			break
		}
		name = ""
	}
	if name == "" {
		return "", fmt.Errorf("%s%s*.bak 的备份名均已占用", filepath.Base(path), snapshotBakInfix)
	}
	if err := writeFileExclusive(name, raw); err != nil {
		return "", err
	}
	back, err := os.ReadFile(name)
	if err != nil || !bytes.Equal(back, raw) {
		_ = os.Remove(name)
		if err != nil {
			return "", err
		}
		return "", fmt.Errorf("备份 %s 回读与原文件不一致", filepath.Base(name))
	}
	return name, nil
}

// matchingSnapshotBackup returns a backup of the history file whose bytes
// are exactly raw, read back to be sure.
func (s *Store) matchingSnapshotBackup(path string, raw []byte) (string, bool) {
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return "", false
	}
	prefix := filepath.Base(path) + snapshotBakInfix
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		back := filepath.Join(filepath.Dir(path), e.Name())
		if b, err := os.ReadFile(back); err == nil && bytes.Equal(b, raw) {
			return back, true
		}
	}
	return "", false
}

// SnapshotKeys lists the adapters that have a history file, by key.
func (s *Store) SnapshotKeys() ([]string, error) {
	entries, err := os.ReadDir(s.SnapshotsPath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var keys []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, snapshotSuffix) || strings.Contains(name, snapshotBakInfix) {
			continue
		}
		keys = append(keys, strings.TrimSuffix(name, snapshotSuffix))
	}
	return keys, nil
}

// LoadAllSnapshots reads every adapter's history for the start of the app,
// to find temporary configurations the last run left unfinished. A file
// that does not check out is reported with its adapter and does not stop
// the others; its bytes are backed up as LoadSnapshots does.
func (s *Store) LoadAllSnapshots() ([]*model.AdapterHistory, []error) {
	keys, err := s.SnapshotKeys()
	if err != nil {
		return nil, []error{err}
	}
	var (
		out  []*model.AdapterHistory
		errs []error
	)
	for _, key := range keys {
		h, err := s.LoadSnapshots(model.AdapterIdentity{GUID: key})
		if err != nil {
			errs = append(errs, err)
		}
		if h != nil && len(h.Entries) > 0 {
			out = append(out, h)
		}
	}
	return out, errs
}

// RemoveSnapshots deletes the history file of the adapter, for tests.
func (s *Store) RemoveSnapshots(guid string) error {
	path, err := s.snapshotFile(SnapshotKey(guid))
	if err != nil {
		return err
	}
	err = os.Remove(path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
