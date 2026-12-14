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
	"time"

	"netshift/internal/ipv6"
)

// IPv6RestoreDir is the directory the IPv6 restore records live in, next to
// the app's other files: one immutable JSON file per change, named by the
// adapter GUID and the time. A record is written and read back verified
// before the change starts, and loaded and checksum-verified again when a
// failure is rolled back.
const IPv6RestoreDir = "ipv6_restore"

// IPv6RestoreVersion is the layout version of a restore record file.
const IPv6RestoreVersion = 1

const (
	ipv6RestoreSuffix       = ".json"
	ipv6RestoreTmpSuffix    = ".tmp"
	ipv6RestoreNameTries    = 9
	ipv6RestoreChecksumAlgo = "sha256:"
)

// IPv6RestoreRecord is one saved restore record: the interface identity,
// the state read before the change (frozen into the plan) and the ordered
// steps the change was about to run. It is enough to undo the change exactly
// and to verify the undo afterwards.
type IPv6RestoreRecord struct {
	ID        string      `json:"id"`
	CreatedAt time.Time   `json:"created_at"`
	Target    ipv6.Target `json:"target"`
	Before    ipv6.State  `json:"before"`
	Steps     []ipv6.Step `json:"steps"`
}

// ipv6RestoreEnvelope is what a record file holds: the layout version, the
// checksum of the record's compact JSON and the record itself.
type ipv6RestoreEnvelope struct {
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	Record   json.RawMessage `json:"record"`
}

// IPv6RestoresPath returns the directory the IPv6 restore records live in.
func (s *Store) IPv6RestoresPath() string { return filepath.Join(s.Dir, IPv6RestoreDir) }

// ValidateIPv6RestoreRecord checks that a record is complete enough to
// restore from: a known interface identity, a before state of that same
// interface, and at least one valid step.
func ValidateIPv6RestoreRecord(rec IPv6RestoreRecord) error {
	if err := rec.Target.Validate(); err != nil {
		return fmt.Errorf("恢复记录的接口身份不完整：%w", err)
	}
	if err := rec.Before.Target.Validate(); err != nil {
		return fmt.Errorf("恢复记录的修改前状态身份不完整：%w", err)
	}
	if ipv6.NormalizeGUID(rec.Target.GUID) != ipv6.NormalizeGUID(rec.Before.Target.GUID) {
		return fmt.Errorf("恢复记录的目标 GUID 与修改前状态的 GUID 不一致")
	}
	if rec.Target.Name != rec.Before.Name || rec.Target.Index != rec.Before.Index {
		return fmt.Errorf("恢复记录的目标身份与修改前状态不一致")
	}
	if len(rec.Steps) == 0 {
		return fmt.Errorf("恢复记录没有变更步骤")
	}
	for i, s := range rec.Steps {
		if err := s.Validate(); err != nil {
			return fmt.Errorf("恢复记录第 %d 步无效：%w", i+1, err)
		}
	}
	return nil
}

// cloneIPv6RestoreRecord deep-copies a record.
func cloneIPv6RestoreRecord(rec IPv6RestoreRecord) IPv6RestoreRecord {
	out := rec
	out.Before = ipv6.CloneState(rec.Before)
	out.Steps = make([]ipv6.Step, len(rec.Steps))
	for i, s := range rec.Steps {
		out.Steps[i] = ipv6.Step{Kind: s.Kind, Address: s.Address, Servers: append([]string(nil), s.Servers...)}
	}
	return out
}

// encodeIPv6RestoreEnvelope serializes a record with its checksum. The
// checksum is taken over the record's compact JSON so the file may be
// indented for reading without breaking it.
func encodeIPv6RestoreEnvelope(rec IPv6RestoreRecord) ([]byte, error) {
	body, err := json.Marshal(rec)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(body)
	env := ipv6RestoreEnvelope{
		Version:  IPv6RestoreVersion,
		Checksum: ipv6RestoreChecksumAlgo + hex.EncodeToString(sum[:]),
		Record:   json.RawMessage(body),
	}
	out, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// decodeIPv6Restore checks a record file's bytes and parses them: layout
// version, checksum over the compact record JSON, then the record itself.
func decodeIPv6Restore(raw []byte) (IPv6RestoreRecord, error) {
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	var env ipv6RestoreEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return IPv6RestoreRecord{}, fmt.Errorf("不是 IPv6 恢复记录：%w", err)
	}
	if env.Version != IPv6RestoreVersion {
		return IPv6RestoreRecord{}, fmt.Errorf("IPv6 恢复记录版本 %d 与本程序的 %d 不同", env.Version, IPv6RestoreVersion)
	}
	sum := sha256.Sum256(compactJSON(env.Record))
	if env.Checksum != ipv6RestoreChecksumAlgo+hex.EncodeToString(sum[:]) {
		return IPv6RestoreRecord{}, fmt.Errorf("校验和不符，恢复记录内容已改变")
	}
	var rec IPv6RestoreRecord
	if err := json.Unmarshal(env.Record, &rec); err != nil {
		return IPv6RestoreRecord{}, fmt.Errorf("恢复记录内容无法解析：%w", err)
	}
	if rec.ID == "" {
		return IPv6RestoreRecord{}, fmt.Errorf("恢复记录缺少标识")
	}
	if err := ValidateIPv6RestoreRecord(rec); err != nil {
		return IPv6RestoreRecord{}, err
	}
	return rec, nil
}

// ipv6RestoreFile validates a record ID for a file name and returns the path.
func (s *Store) ipv6RestoreFile(id string) (string, error) {
	if id == "" {
		return "", fmt.Errorf("IPv6 恢复记录缺少标识")
	}
	for _, r := range id {
		switch {
		case r >= '0' && r <= '9', r >= 'A' && r <= 'Z', r == '-', r == '_':
		default:
			return "", fmt.Errorf("IPv6 恢复记录标识 %q 含有不能用于文件名的字符", id)
		}
	}
	return filepath.Join(s.IPv6RestoresPath(), id+ipv6RestoreSuffix), nil
}

// sameIPv6RestoreRecord reports whether two records hold the same content.
func sameIPv6RestoreRecord(a, b IPv6RestoreRecord) bool {
	if a.ID != b.ID || !a.CreatedAt.Equal(b.CreatedAt) || a.Target != b.Target {
		return false
	}
	if !sameIPv6State(a.Before, b.Before) {
		return false
	}
	return ipv6.SameSteps(a.Steps, b.Steps)
}

// sameIPv6State compares two readings field by field: identity, link state,
// addresses with their origin, DNS source and servers, and gateways.
func sameIPv6State(a, b ipv6.State) bool {
	if ipv6.NormalizeGUID(a.GUID) != ipv6.NormalizeGUID(b.GUID) || a.Name != b.Name || a.Index != b.Index {
		return false
	}
	if len(a.Gateways) != len(b.Gateways) {
		return false
	}
	for i := range a.Gateways {
		if a.Gateways[i] != b.Gateways[i] {
			return false
		}
	}
	return ipv6.SameConfig(a, b)
}

// verifyIPv6RestoreFile reads the temporary file back, checks it parses
// with a valid checksum and holds exactly the record that was written.
func verifyIPv6RestoreFile(path string, want IPv6RestoreRecord) error {
	back, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	got, err := decodeIPv6Restore(back)
	if err != nil {
		return fmt.Errorf("IPv6 恢复记录写入后无法回读：%w", err)
	}
	if !sameIPv6RestoreRecord(got, want) {
		return fmt.Errorf("IPv6 恢复记录写入后回读与写入内容不一致")
	}
	return nil
}

// SaveIPv6RestoreRecord writes a new restore record under the store's
// ipv6_restore directory: a temporary file created exclusively, read back
// and checksum-verified, then published under a fresh name that is never
// written over. The record is immutable once saved; the returned path is
// the one LoadIPv6RestoreRecord verifies again before a rollback uses it.
// A zero CreatedAt is stamped from the store's clock.
func (s *Store) SaveIPv6RestoreRecord(rec IPv6RestoreRecord) (string, error) {
	rec = cloneIPv6RestoreRecord(rec)
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = s.clock()
	}
	if err := ValidateIPv6RestoreRecord(rec); err != nil {
		return "", err
	}
	if err := os.MkdirAll(s.IPv6RestoresPath(), 0o755); err != nil {
		return "", err
	}
	base := ipv6.NormalizeGUID(rec.Target.GUID) + "-" + rec.CreatedAt.UTC().Format("20060102-150405")
	for attempt := 0; attempt < ipv6RestoreNameTries; attempt++ {
		id := base
		if attempt > 0 {
			id = fmt.Sprintf("%s-%d", base, attempt)
		}
		withID := rec
		withID.ID = id
		data, err := encodeIPv6RestoreEnvelope(withID)
		if err != nil {
			return "", err
		}
		path, err := s.ipv6RestoreFile(id)
		if err != nil {
			return "", err
		}
		tmp := path + ipv6RestoreTmpSuffix
		if err := writeFileExclusive(tmp, data); err != nil {
			if os.IsExist(err) {
				continue // another save or a leftover temporary file owns this name
			}
			return "", err
		}
		if err := verifyIPv6RestoreFile(tmp, withID); err != nil {
			_ = os.Remove(tmp)
			return "", err
		}
		if err := PublishNewFile(tmp, path); err != nil {
			_ = os.Remove(tmp)
			if os.IsExist(err) {
				continue
			}
			return "", err
		}
		return path, nil
	}
	return "", fmt.Errorf("IPv6 恢复记录 %s 的 %d 个文件名均已被占用，未保存", base, ipv6RestoreNameTries)
}

// LoadIPv6RestoreRecord reads and checksum-verifies one restore record.
// path must name a record file directly inside this store's ipv6_restore
// directory; a record whose checksum, version, content or ID does not check
// out is refused rather than used for a rollback.
func (s *Store) LoadIPv6RestoreRecord(path string) (IPv6RestoreRecord, error) {
	clean := filepath.Clean(path)
	dir := filepath.Clean(s.IPv6RestoresPath())
	if !strings.EqualFold(filepath.Dir(clean), dir) || !strings.HasSuffix(strings.ToLower(filepath.Base(clean)), ipv6RestoreSuffix) {
		return IPv6RestoreRecord{}, fmt.Errorf("不是本数据目录下的 IPv6 恢复记录：%s", path)
	}
	raw, err := os.ReadFile(clean)
	if err != nil {
		return IPv6RestoreRecord{}, err
	}
	rec, err := decodeIPv6Restore(raw)
	if err != nil {
		return IPv6RestoreRecord{}, fmt.Errorf("%s：%w", filepath.Base(clean), err)
	}
	wantID := strings.TrimSuffix(filepath.Base(clean), ipv6RestoreSuffix)
	if rec.ID != wantID {
		return IPv6RestoreRecord{}, fmt.Errorf("%s：恢复记录标识 %q 与文件名不一致", filepath.Base(clean), rec.ID)
	}
	return rec, nil
}

// ListIPv6RestoreRecords lists the restore records of one adapter GUID,
// newest first. A record that does not check out is skipped;
// invalid names the skipped files so the caller can report them. A missing
// directory is an empty list.
func (s *Store) ListIPv6RestoreRecords(guid string) (records []IPv6RestoreRecord, invalid []string, err error) {
	key := ipv6.NormalizeGUID(guid)
	if key == "" {
		return nil, nil, fmt.Errorf("网卡缺少 GUID，无法列出 IPv6 恢复记录")
	}
	entries, err := os.ReadDir(s.IPv6RestoresPath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, nil
		}
		return nil, nil, err
	}
	prefix := key + "-"
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(strings.ToUpper(name), prefix) || !strings.HasSuffix(strings.ToLower(name), ipv6RestoreSuffix) {
			continue
		}
		rec, lerr := s.LoadIPv6RestoreRecord(filepath.Join(s.IPv6RestoresPath(), name))
		if lerr != nil {
			invalid = append(invalid, name)
			continue
		}
		if ipv6.NormalizeGUID(rec.Target.GUID) != key {
			invalid = append(invalid, name)
			continue
		}
		records = append(records, rec)
	}
	// Newest first; the ID breaks ties in the same second.
	for i := 1; i < len(records); i++ {
		for j := i; j > 0 && ipv6RecordNewer(records[j], records[j-1]); j-- {
			records[j], records[j-1] = records[j-1], records[j]
		}
	}
	return records, invalid, nil
}

// ipv6RecordNewer reports whether a sorts before b in the newest-first list.
func ipv6RecordNewer(a, b IPv6RestoreRecord) bool {
	if !a.CreatedAt.Equal(b.CreatedAt) {
		return a.CreatedAt.After(b.CreatedAt)
	}
	return a.ID > b.ID
}
