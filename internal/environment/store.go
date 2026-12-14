package environment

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
)

// Store keeps environments.json under Dir (the app's data directory). Every
// save goes to an exclusively created temporary file, is read back and
// checked byte for byte, and only then renamed over the old file. A file
// that is there but does not check out (checksum, parse, version) is backed
// up byte for byte first; when even that backup fails the file is not
// written over and the error says so.
type Store struct {
	Dir string

	// clock is the time source for backup names; tests replace it.
	clock func() time.Time
	// writeFile creates path exclusively and writes data; readFile and
	// rename are the seams tests replace to simulate disk failures.
	writeFile func(path string, data []byte) error
	readFile  func(path string) ([]byte, error)
	rename    func(src, dst string) error
	mkdirAll  func(path string) error

	// blocked holds the path whose corrupt content could not be backed up:
	// Save refuses to write it until a backup succeeds.
	blocked string
}

// NewStore returns a Store over dir with the real filesystem seams.
func NewStore(dir string) *Store {
	return &Store{Dir: dir, clock: time.Now, writeFile: writeFileExclusive,
		readFile: os.ReadFile, rename: os.Rename, mkdirAll: func(path string) error { return os.MkdirAll(path, 0o755) }}
}

// Path is the environment file's full path.
func (s *Store) Path() string { return filepath.Join(s.Dir, FileName) }

func (s *Store) now() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return time.Now()
}

func (s *Store) write(path string, data []byte) error {
	if s.writeFile != nil {
		return s.writeFile(path, data)
	}
	return writeFileExclusive(path, data)
}

func (s *Store) read(path string) ([]byte, error) {
	if s.readFile != nil {
		return s.readFile(path)
	}
	return os.ReadFile(path)
}

func (s *Store) move(src, dst string) error {
	if s.rename != nil {
		return s.rename(src, dst)
	}
	return os.Rename(src, dst)
}

func (s *Store) mkdir(path string) error {
	if s.mkdirAll != nil {
		return s.mkdirAll(path)
	}
	return os.MkdirAll(path, 0o755)
}

// writeFileExclusive creates path (failing when it exists) and writes data.
func writeFileExclusive(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, werr := f.Write(data); werr != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return werr
	}
	if serr := f.Sync(); serr != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return serr
	}
	if cerr := f.Close(); cerr != nil {
		_ = os.Remove(path)
		return cerr
	}
	return nil
}

// envelope is what environments.json holds: the layout version, the checksum
// of the state's compact JSON, and the state itself.
type envelope struct {
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	State    json.RawMessage `json:"state"`
}

const checksumAlgo = "sha256:"

func compact(raw []byte) []byte {
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return raw
	}
	return buf.Bytes()
}

// decodeState checks the file's bytes and parses them.
func decodeState(raw []byte) (*State, error) {
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("不是环境文件：%w", err)
	}
	if env.Version != Version {
		return nil, fmt.Errorf("环境文件版本 %d 与本程序的 %d 不同", env.Version, Version)
	}
	sum := sha256.Sum256(compact(env.State))
	if env.Checksum != checksumAlgo+hex.EncodeToString(sum[:]) {
		return nil, fmt.Errorf("校验和不符，文件内容已改变")
	}
	st := NewState()
	if len(bytes.TrimSpace(env.State)) > 0 {
		if err := json.Unmarshal(env.State, st); err != nil {
			return nil, fmt.Errorf("环境内容无法解析：%w", err)
		}
	}
	if st.Environments == nil {
		st.Environments = []*Environment{}
	}
	seen := map[string]bool{}
	for _, e := range st.Environments {
		if e == nil {
			return nil, fmt.Errorf("环境内容含有空记录")
		}
		if strings.TrimSpace(e.ID) == "" {
			return nil, fmt.Errorf("环境 %q 缺少标识", e.Name)
		}
		if seen[e.ID] {
			return nil, fmt.Errorf("环境标识 %s 重复", e.ID)
		}
		seen[e.ID] = true
	}
	return st, nil
}

// encodeState renders the state as a file: the state's compact JSON with
// its checksum in the envelope, indented for reading, with a byte order mark
// in front as the other data files have.
func encodeState(st *State) ([]byte, error) {
	body, err := json.Marshal(st)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(body)
	env := envelope{Version: Version, Checksum: checksumAlgo + hex.EncodeToString(sum[:]), State: body}
	out, err := json.MarshalIndent(env, "", " ")
	if err != nil {
		return nil, err
	}
	file := make([]byte, 0, len(out)+4)
	file = append(file, 0xEF, 0xBB, 0xBF)
	file = append(file, out...)
	return append(file, '\n'), nil
}

// Load reads environments.json. A missing file is an empty state. A file
// that does not check out is backed up byte for byte under a name of its
// own and an error says so; when even the backup cannot be written the
// error says that too and Save refuses to overwrite the file.
func (s *Store) Load() (*State, error) {
	path := s.Path()
	raw, err := s.read(path)
	if err != nil {
		if os.IsNotExist(err) {
			return NewState(), nil
		}
		return NewState(), err
	}
	st, derr := decodeState(raw)
	if derr == nil {
		return st, nil
	}
	backup, berr := s.backupCorrupt(path, raw)
	if berr != nil {
		s.blocked = path
		return NewState(), fmt.Errorf("%s 无法读取（%v），且无法备份（%v）；为避免覆盖后丢失原文件，备份成功前不会写入该文件", FileName, derr, berr)
	}
	s.blocked = ""
	return NewState(), fmt.Errorf("%s 无法读取（%v），原文件已备份为 %s", FileName, derr, filepath.Base(backup))
}

// Save writes the state to environments.json. Every environment is validated
// first; an invalid one refuses the whole save and leaves the file as it
// was. A file that exists but does not check out gets its backup first; a
// file that cannot be backed up is not written over.
func (s *Store) Save(st *State) error {
	if st == nil {
		return fmt.Errorf("没有可保存的环境数据")
	}
	for _, e := range st.Environments {
		if err := e.Validate(); err != nil {
			return fmt.Errorf("未保存：%w", err)
		}
	}
	path := s.Path()
	if raw, rerr := s.read(path); rerr == nil {
		if _, derr := decodeState(raw); derr != nil {
			if _, berr := s.backupCorrupt(path, raw); berr != nil {
				s.blocked = path
				return fmt.Errorf("%s 无法读取且无法备份（%v），已阻止覆盖以免丢失原文件；请手动备份或处理后重试", FileName, berr)
			}
			s.blocked = ""
		}
	} else if !os.IsNotExist(rerr) {
		return rerr
	}
	if s.blocked == path {
		return fmt.Errorf("%s 上一次损坏的文件尚未成功备份，已阻止覆盖", FileName)
	}
	data, err := encodeState(st)
	if err != nil {
		return err
	}
	if err := s.mkdir(s.Dir); err != nil {
		return err
	}
	tmp, err := s.tempName(path)
	if err != nil {
		return err
	}
	if err := s.write(tmp, data); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := s.verify(tmp, data); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := s.move(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// verify reads the written temporary file back and checks it decodes to the
// same bytes; the original file is untouched until then.
func (s *Store) verify(path string, written []byte) error {
	raw, err := s.read(path)
	if err != nil {
		return fmt.Errorf("环境文件写入后无法回读，原文件未改动：%w", err)
	}
	if !bytes.Equal(raw, written) {
		return fmt.Errorf("环境文件写入后回读不一致，原文件未改动")
	}
	if _, err := decodeState(raw); err != nil {
		return fmt.Errorf("环境文件写入后无法回读，原文件未改动：%w", err)
	}
	return nil
}

// tempName returns a free temporary file name next to the environment file.
func (s *Store) tempName(path string) (string, error) {
	candidates := []string{path + ".tmp"}
	stamp := s.now().Format("20060102-150405")
	for n := 0; n < 9; n++ {
		name := fmt.Sprintf("%s.%s-%d.tmp", path, stamp, os.Getpid())
		if n > 0 {
			name = fmt.Sprintf("%s.%s-%d-%d.tmp", path, stamp, os.Getpid(), n)
		}
		candidates = append(candidates, name)
	}
	for _, c := range candidates {
		if _, err := os.Lstat(c); os.IsNotExist(err) {
			return c, nil
		}
	}
	return "", fmt.Errorf("%s 的临时文件名均已占用", FileName)
}

// backupCorrupt copies raw next to the file as "<file>.bak-<time>", under
// the first free name, created exclusively and read back to equal raw. A
// backup that cannot be written or read back is removed and reported.
func (s *Store) backupCorrupt(path string, raw []byte) (string, error) {
	if back, ok := s.matchingBackup(path, raw); ok {
		return back, nil
	}
	stamp := s.now().Format("20060102-150405")
	name := ""
	for n := 1; n <= 9; n++ {
		cand := fmt.Sprintf("%s.bak-%s", path, stamp)
		if n > 1 {
			cand = fmt.Sprintf("%s.bak-%s-%d", path, stamp, n)
		}
		if _, err := os.Lstat(cand); os.IsNotExist(err) {
			name = cand
			break
		}
	}
	if name == "" {
		return "", fmt.Errorf("%s.bak-* 的备份名均已占用", FileName)
	}
	if err := s.write(name, raw); err != nil {
		return "", err
	}
	back, err := s.read(name)
	if err != nil || !bytes.Equal(back, raw) {
		_ = os.Remove(name)
		if err != nil {
			return "", err
		}
		return "", fmt.Errorf("备份 %s 回读与原文件不一致", filepath.Base(name))
	}
	return name, nil
}

// matchingBackup returns a backup of the file whose bytes are exactly raw,
// read back to be sure.
func (s *Store) matchingBackup(path string, raw []byte) (string, bool) {
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return "", false
	}
	prefix := filepath.Base(path) + ".bak-"
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		back := filepath.Join(filepath.Dir(path), e.Name())
		if b, err := s.read(back); err == nil && bytes.Equal(b, raw) {
			return back, true
		}
	}
	return "", false
}

// SaveExit persists the active exit record of the environment (upsert).
func (s *Store) SaveExit(rec ExitRecord) error {
	path := s.Path()
	raw, err := s.read(path)
	var st *State
	if err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		st = NewState()
	} else {
		st, err = decodeState(raw)
		if err != nil {
			return fmt.Errorf("读取环境文件失败，未记录退出恢复：%w", err)
		}
	}
	copyRec := rec
	st.PutActive(&copyRec)
	return s.Save(st)
}

// DropExit removes the active exit record of the environment from the file.
func (s *Store) DropExit(envID string) error {
	path := s.Path()
	raw, err := s.read(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	st, derr := decodeState(raw)
	if derr != nil {
		return fmt.Errorf("读取环境文件失败：%w", derr)
	}
	if !st.DropActive(envID) {
		return nil
	}
	return s.Save(st)
}

// SaveSnapshot persists the combined snapshot (upsert by ID). It is a
// standalone read-modify-write of environments.json, because the snapshot
// hook is called from the execution's worker goroutine with no other state
// in hand.
func (s *Store) SaveSnapshot(sn Snapshot) error {
	path := s.Path()
	raw, err := s.read(path)
	var st *State
	if err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		st = NewState()
	} else {
		st, err = decodeState(raw)
		if err != nil {
			return fmt.Errorf("读取环境文件失败，未保存组合快照：%w", err)
		}
	}
	copySn := sn.Clone()
	st.PutSnapshot(copySn)
	return s.Save(st)
}
