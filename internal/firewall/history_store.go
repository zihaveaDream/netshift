package firewall

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"netshift/internal/store"
)

const (
	historySnapshotDir = store.FirewallSnapshotsDir
	tagStoreFile       = store.FirewallTagsFile
	accessStoreFile    = store.FirewallEvidenceFile
)

// SnapshotIssue 描述单个无法读取的历史文件。损坏记录不会被空值替代或自动覆盖。
type SnapshotIssue struct {
	ID, File, Problem string
}

type snapshotEnvelope struct {
	Schema   int      `json:"schema"`
	Digest   string   `json:"digest"`
	Snapshot Snapshot `json:"snapshot"`
}

var historySnapshotMu sync.Mutex

func historySnapshotsPath(dir string) string {
	return filepath.Join(dir, historySnapshotDir)
}

func historyValidID(id string) bool {
	if id == "" || len(id) > 96 {
		return false
	}
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return false
	}
	return true
}

// NewSnapshotID 生成不可预测且可直接用作文件名的记录编号。
func NewSnapshotID(prefix string) string {
	prefix = strings.ToLower(strings.TrimSpace(prefix))
	if prefix == "" {
		prefix = "snap"
	}
	var clean strings.Builder
	for _, r := range prefix {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			clean.WriteRune(r)
		}
	}
	if clean.Len() == 0 || clean.Len() > 20 {
		prefix = "snap"
	} else {
		prefix = clean.String()
	}
	var raw [8]byte
	_, _ = rand.Read(raw[:])
	return prefix + "-" + time.Now().UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(raw[:])
}

// historyAtomicWrite 写入同目录临时文件并核对内容后再发布。覆盖已有文件前会再次
// 确认原字节未被外部替换；首次创建使用不覆盖已存在目标的原子发布。
func historyAtomicWrite(path string, data, prev []byte, hadPrev bool) error {
	parent := filepath.Dir(path)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(parent, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := func() { _ = os.Remove(tmp) }
	defer cleanup()
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	written := 0
	for written < len(data) {
		n, werr := f.Write(data[written:])
		written += n
		if werr != nil {
			_ = f.Close()
			return werr
		}
		if n == 0 {
			_ = f.Close()
			return errors.New("写入临时文件时未前进")
		}
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	back, err := os.ReadFile(tmp)
	if err != nil || !bytes.Equal(back, data) {
		if err != nil {
			return fmt.Errorf("临时文件回读失败：%w", err)
		}
		return errors.New("临时文件回读内容不一致，已放弃发布")
	}
	current, readErr := os.ReadFile(path)
	if hadPrev {
		if readErr != nil {
			return fmt.Errorf("覆盖前原文件已无法读取，拒绝覆盖：%w", readErr)
		}
		if !bytes.Equal(current, prev) {
			return errors.New("文件在本次读取后被其他进程修改，拒绝覆盖，请重新读取")
		}
	} else if readErr == nil {
		return errors.New("目标文件已存在，拒绝覆盖")
	} else if !os.IsNotExist(readErr) {
		return fmt.Errorf("无法确认目标文件状态：%w", readErr)
	}
	if !hadPrev {
		err = store.PublishNewFile(tmp, path)
	} else {
		for attempt := 0; ; attempt++ {
			err = os.Rename(tmp, path)
			if err == nil || attempt >= 4 {
				break
			}
			time.Sleep(time.Duration(5<<attempt) * time.Millisecond)
		}
	}
	if err != nil {
		return err
	}
	committed, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("发布历史后回读失败：%w", err)
	}
	if !bytes.Equal(committed, data) {
		return errors.New("发布历史后回读字节不一致")
	}
	return nil
}

func historyHasControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func validateSnapshotForSave(s *Snapshot) error {
	if s.Schema == 0 {
		s.Schema = SnapshotSchema
	}
	if s.Schema != SnapshotSchema {
		if s.Schema > SnapshotSchema {
			return fmt.Errorf("快照版本 %d 过新，当前仅支持版本 %d", s.Schema, SnapshotSchema)
		}
		return fmt.Errorf("快照版本 %d 不受支持", s.Schema)
	}
	if !historyValidID(s.ID) {
		return errors.New("快照编号为空或包含非法字符")
	}
	if strings.TrimSpace(s.Device) == "" {
		return errors.New("快照缺少来源设备标识")
	}
	s.Name = strings.TrimSpace(s.Name)
	if len(s.Name) > 240 || historyHasControl(s.Name) {
		return errors.New("快照名称过长或包含控制字符")
	}
	switch s.Kind {
	case "":
		s.Kind = Change
	case Manual, Change, Restore, Undo, Labels:
	default:
		return fmt.Errorf("快照操作类型 %q 不受支持", s.Kind)
	}
	if s.At.IsZero() {
		s.At = time.Now()
	}
	if s.Name == "" {
		s.Name = s.At.Local().Format("2006-01-02 15:04:05") + " " + s.Kind
	}
	// 部分来源缺失时绝不能标为完整备份。
	if len(s.Missing) > 0 {
		s.Complete = false
	}
	seenRules := make(map[string]bool, len(s.Rules))
	for _, r := range s.Rules {
		if seenRules[r.Key()] {
			return fmt.Errorf("快照包含重复规则实例 %s", r.Name)
		}
		seenRules[r.Key()] = true
	}
	seenSteps := make(map[string]bool, len(s.Steps))
	for i := range s.Steps {
		id := s.Steps[i].ID
		if id == "" {
			return fmt.Errorf("快照步骤 %d 缺少唯一编号", i+1)
		}
		if seenSteps[id] {
			return fmt.Errorf("快照包含重复步骤编号 %s", id)
		}
		seenSteps[id] = true
	}
	return nil
}

func encodeSnapshotEnvelope(s Snapshot) ([]byte, error) {
	canonical, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(canonical)
	env := snapshotEnvelope{Schema: SnapshotSchema, Digest: hex.EncodeToString(sum[:]), Snapshot: s}
	out, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

func decodeSnapshotEnvelope(raw []byte, expectedID string) (Snapshot, error) {
	var env snapshotEnvelope
	if len(raw) == 0 {
		return Snapshot{}, errors.New("快照文件为空")
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return Snapshot{}, fmt.Errorf("快照文件不是有效 JSON：%w", err)
	}
	if env.Schema > SnapshotSchema || env.Snapshot.Schema > SnapshotSchema {
		v := max(env.Schema, env.Snapshot.Schema)
		return Snapshot{}, fmt.Errorf("快照版本 %d 过新，当前版本为 %d", v, SnapshotSchema)
	}
	if env.Schema != SnapshotSchema || env.Snapshot.Schema != SnapshotSchema {
		return Snapshot{}, fmt.Errorf("快照版本不受支持（外层 %d，内容 %d）", env.Schema, env.Snapshot.Schema)
	}
	s := env.Snapshot
	if expectedID != "" && s.ID != expectedID {
		return Snapshot{}, fmt.Errorf("快照编号 %q 与文件名 %q 不一致", s.ID, expectedID)
	}
	canonical, err := json.Marshal(s)
	if err != nil {
		return Snapshot{}, err
	}
	sum := sha256.Sum256(canonical)
	if !strings.EqualFold(env.Digest, hex.EncodeToString(sum[:])) {
		return Snapshot{}, errors.New("快照完整性校验失败（内容摘要与文件不符）")
	}
	if !historyValidID(s.ID) {
		return Snapshot{}, errors.New("快照编号无效")
	}
	if strings.TrimSpace(s.Device) == "" || s.At.IsZero() {
		return Snapshot{}, errors.New("快照缺少来源设备标识或生成时间")
	}
	return s, nil
}

func historySameJSONValue(a, b any) bool {
	ra, ea := json.Marshal(a)
	rb, eb := json.Marshal(b)
	return ea == nil && eb == nil && bytes.Equal(ra, rb)
}

// SaveSnapshot 保存首次、逐步及完成状态的历史快照。已有损坏或版本过新的文件、
// 被外部修改的原步骤前值、被清除的撤销标记均会阻止覆盖并保留原文件。
func SaveSnapshot(dir string, s Snapshot) error {
	if strings.TrimSpace(dir) == "" {
		return errors.New("数据目录为空")
	}
	copySnap, err := Clone(s)
	if err != nil {
		return fmt.Errorf("快照不可序列化：%w", err)
	}
	if err := validateSnapshotForSave(&copySnap); err != nil {
		return err
	}
	historySnapshotMu.Lock()
	defer historySnapshotMu.Unlock()
	path := filepath.Join(historySnapshotsPath(dir), copySnap.ID+".json")
	oldRaw, readErr := os.ReadFile(path)
	hadPrev := readErr == nil
	if readErr != nil && !os.IsNotExist(readErr) {
		return fmt.Errorf("无法读取已有快照，拒绝覆盖：%w", readErr)
	}
	if hadPrev {
		old, derr := decodeSnapshotEnvelope(oldRaw, copySnap.ID)
		if derr != nil {
			return fmt.Errorf("已有快照未通过读取或完整性校验，已保留原文件并拒绝覆盖：%w", derr)
		}
		if old.Kind != copySnap.Kind || (old.Device != "" && old.Device != copySnap.Device) {
			return errors.New("同一快照编号的操作类型或所属设备不可更改")
		}
		if old.ParentID != "" && old.ParentID != copySnap.ParentID {
			return errors.New("历史记录的 ParentID 不可更改")
		}
		copySnap.At = old.At
		copySnap.Device = old.Device
		if old.Finished && !copySnap.Finished {
			return errors.New("已完成的历史记录不能退回未完成状态")
		}
		if old.UndoneBy != "" {
			if copySnap.UndoneBy != "" && copySnap.UndoneBy != old.UndoneBy {
				return errors.New("历史记录已被其他撤销记录处理，不能改写撤销关系")
			}
			copySnap.UndoneBy = old.UndoneBy
		}
		if len(copySnap.Steps) < len(old.Steps) {
			return errors.New("历史记录的原始步骤不可删减")
		}
		for i, oldStep := range old.Steps {
			match := -1
			if oldStep.ID != "" {
				for j := range copySnap.Steps {
					if copySnap.Steps[j].ID == oldStep.ID {
						match = j
						break
					}
				}
			} else {
				match = i
			}
			if match < 0 {
				return errors.New("历史记录缺少已有步骤")
			}
			cur := copySnap.Steps[match]
			if !historySameJSONValue(oldStep.Before, cur.Before) || !historySameJSONValue(oldStep.ProfileBefore, cur.ProfileBefore) || !historySameJSONValue(oldStep.TagsBefore, cur.TagsBefore) {
				return errors.New("历史记录的操作前值不可改写")
			}
		}
	}
	if err := validateSnapshotForSave(&copySnap); err != nil {
		return err
	}
	data, err := encodeSnapshotEnvelope(copySnap)
	if err != nil {
		return err
	}
	if err := historyAtomicWrite(path, data, oldRaw, hadPrev); err != nil {
		return err
	}
	loaded, err := LoadSnapshot(dir, copySnap.ID)
	if err != nil {
		return fmt.Errorf("快照发布后回读失败：%w", err)
	}
	if !historySameJSONValue(loaded, copySnap) {
		return errors.New("快照回读值与写入值不一致")
	}
	return nil
}

// LoadSnapshot 按编号读取并校验快照摘要、Schema 和身份。
func LoadSnapshot(dir, id string) (Snapshot, error) {
	if strings.TrimSpace(dir) == "" || !historyValidID(id) {
		return Snapshot{}, errors.New("快照目录或编号无效")
	}
	path := filepath.Join(historySnapshotsPath(dir), id+".json")
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Snapshot{}, fmt.Errorf("快照 %s 不存在", id)
		}
		return Snapshot{}, fmt.Errorf("读取快照 %s 失败：%w", id, err)
	}
	s, err := decodeSnapshotEnvelope(raw, id)
	if err != nil {
		return Snapshot{}, fmt.Errorf("快照 %s 不可用：%w", id, err)
	}
	return s, nil
}

// ListSnapshots 返回按生成时间倒序的快照及逐文件错误。目录本身不可读时返回
// error，由界面保留上一份列表；目录尚不存在表示零备份。
func ListSnapshots(dir string) ([]Snapshot, []SnapshotIssue, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, nil, errors.New("数据目录为空")
	}
	entries, err := os.ReadDir(historySnapshotsPath(dir))
	if err != nil {
		if os.IsNotExist(err) {
			return []Snapshot{}, []SnapshotIssue{}, nil
		}
		return nil, nil, fmt.Errorf("无法读取防火墙历史目录：%w", err)
	}
	out := make([]Snapshot, 0, len(entries))
	issues := make([]SnapshotIssue, 0)
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(name), ".json") || strings.Contains(name, ".tmp") {
			continue
		}
		id := strings.TrimSuffix(name, filepath.Ext(name))
		s, lerr := LoadSnapshot(dir, id)
		if lerr != nil {
			issues = append(issues, SnapshotIssue{ID: id, File: filepath.Join(historySnapshotsPath(dir), name), Problem: lerr.Error()})
			continue
		}
		out = append(out, s)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].At.Equal(out[j].At) {
			return out[i].ID > out[j].ID
		}
		return out[i].At.After(out[j].At)
	})
	sort.SliceStable(issues, func(i, j int) bool { return issues[i].ID < issues[j].ID })
	return out, issues, nil
}

// NewManualSnapshot 固定当前完整策略范围，不受调用方页面筛选或勾选影响。
func NewManualSnapshot(p Policy, tags TagIndex, name string) (Snapshot, error) {
	if p.Device == "" || p.Version == "" {
		return Snapshot{}, errors.New("策略尚未完整读取，不能备份当前规则")
	}
	frozenP, err := Clone(p)
	if err != nil {
		return Snapshot{}, err
	}
	frozenT, err := Clone(tags)
	if err != nil {
		return Snapshot{}, err
	}
	now := time.Now()
	name = strings.TrimSpace(name)
	if name == "" {
		name = now.Local().Format("2006-01-02 15:04:05") + " 手动备份"
	}
	if len(name) > 240 || historyHasControl(name) {
		return Snapshot{}, errors.New("备份名称过长或包含控制字符")
	}
	if frozenT.ByInstance == nil {
		frozenT.ByInstance = make(map[string][]Tag)
	}
	allowed := make(map[string]bool, len(frozenP.Rules))
	ifIndex := make(map[string]string, len(frozenP.Adapters))
	for _, r := range frozenP.Rules {
		allowed[r.Key()] = true
	}
	for k := range frozenT.ByInstance {
		if !allowed[k] {
			delete(frozenT.ByInstance, k)
		}
	}
	for _, a := range frozenP.Adapters {
		if a.GUID != "" {
			ifIndex[a.GUID] = a.Name
		}
	}
	s := Snapshot{
		Schema: SnapshotSchema, ID: NewSnapshotID("manual"), Device: frozenP.Device,
		Name: name, Kind: Manual, At: now, PolicyVersion: frozenP.Version, TagVersion: frozenT.Version,
		InterfaceNames: ifIndex, Rules: frozenP.Rules, Profiles: frozenP.Profiles, Tags: frozenT,
		Missing: slices.Clone(frozenP.Missing), Complete: len(frozenP.Missing) == 0, Finished: true,
	}
	if s.Complete {
		s.Status = "完整备份"
	} else {
		s.Status = "部分备份（存在缺失来源）"
	}
	return s, nil
}

// BuildChangeSnapshot 为系统或标签变更生成写前自动快照（Finished=false）。
// req 先按当前 p/tags Freeze，未写入结果留给执行方逐步回写。
func BuildChangeSnapshot(req Request, p Policy, tags TagIndex) (Snapshot, error) {
	frozenReq, err := req.Freeze(p, tags)
	if err != nil {
		return Snapshot{}, err
	}
	if p.Device == "" {
		return Snapshot{}, errors.New("策略缺少本机标识，不能保存变更前快照")
	}
	now := time.Now()
	kind := frozenReq.Kind
	if kind != Restore && kind != Undo && kind != Labels {
		kind = Change
	}
	steps := slices.Clone(frozenReq.Steps)
	affected := make(map[string]bool)
	var rules []Rule
	var profiles []Profile
	seenRule, seenProfile := make(map[string]bool), make(map[string]bool)
	for i := range steps {
		st := &steps[i]
		if st.TagsBefore == nil {
			ref := st.Before
			if ref == nil {
				ref = st.After
			}
			if ref != nil {
				st.TagsBefore = slices.Clone(tags.ByInstance[ref.Key()])
			}
		}
		if st.Before != nil {
			affected[st.Before.Key()] = true
			if !seenRule[st.Before.Key()] {
				seenRule[st.Before.Key()] = true
				rules = append(rules, *historyPtrCloneRule(st.Before))
			}
		}
		if st.After != nil {
			affected[st.After.Key()] = true
		}
		if st.ProfileBefore != nil && !seenProfile[st.ProfileBefore.Name] {
			seenProfile[st.ProfileBefore.Name] = true
			profiles = append(profiles, *st.ProfileBefore)
		}
	}
	impactTags := TagIndex{Version: tags.Version, ByInstance: make(map[string][]Tag), Warnings: slices.Clone(tags.Warnings)}
	addTag := func(t Tag) {
		for _, have := range impactTags.Tags {
			if strings.EqualFold(have.Name, t.Name) {
				return
			}
		}
		impactTags.Tags = append(impactTags.Tags, t)
	}
	for k := range affected {
		for _, t := range tags.ByInstance[k] {
			addTag(t)
		}
		if list, ok := tags.ByInstance[k]; ok {
			impactTags.ByInstance[k] = slices.Clone(list)
		}
	}
	for _, st := range steps {
		for _, t := range st.TagsBefore {
			addTag(t)
		}
	}
	ifIndex := make(map[string]string, len(p.Adapters))
	for _, a := range p.Adapters {
		if a.GUID != "" {
			ifIndex[a.GUID] = a.Name
		}
	}
	name := strings.TrimSpace(frozenReq.Title)
	if name == "" {
		name = now.Local().Format("2006-01-02 15:04:05") + " 变更前快照"
	}
	return Snapshot{
		Schema: SnapshotSchema, ID: NewSnapshotID("change"), Device: p.Device, Name: name, Kind: kind,
		At: now, PolicyVersion: p.Version, TagVersion: tags.Version, InterfaceNames: ifIndex,
		Rules: rules, Profiles: profiles, Tags: impactTags, Steps: steps,
		Missing: slices.Clone(p.Missing), Complete: len(p.Missing) == 0,
		Finished: false, Status: "待执行",
	}, nil
}
