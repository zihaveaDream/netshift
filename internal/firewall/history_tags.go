package firewall

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const tagStoreSchema = 1

// tagBinding 只按 Rule.Key()（含 RuleID 与 Instance）关联实例。Removed 记录该
// 实例已在完整读取中确认缺席；此后即使同标识再出现也不自动继承标签。
type tagBinding struct {
	Key      string `json:"key"`
	ID       RuleID `json:"id"`
	Instance string `json:"instance"`
	Tags     []Tag  `json:"tags"`
	Removed  bool   `json:"removed,omitempty"`
}

type tagDisk struct {
	Schema  int          `json:"schema"`
	Version string       `json:"version"`
	Tags    []Tag        `json:"tags"`
	Entries []tagBinding `json:"entries"`
}

var historyTagMu sync.Mutex

var defaultTagPalette = []string{
	"#2563EB", "#7C3AED", "#DB2777", "#DC2626", "#EA580C", "#D97706",
	"#059669", "#0D9488", "#0284C7", "#4F46E5", "#9333EA", "#64748B",
}

// ValidateTagName 去除首尾空白并校验 1–14 个字符、无控制字符，保留用户输入的大小写。
func ValidateTagName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if utf8.RuneCountInString(name) < 1 || utf8.RuneCountInString(name) > 14 {
		return "", fmt.Errorf("标签名称「%s」须为 1–14 个字符", name)
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("标签名称「%s」不能包含控制字符", name)
		}
	}
	return name, nil
}

// NormalizeTagColor 要求并统一为 #RRGGBB。
func NormalizeTagColor(color string) (string, error) {
	color = strings.ToUpper(strings.TrimSpace(color))
	if len(color) != 7 || color[0] != '#' {
		return "", fmt.Errorf("标签颜色 %q 无效，应为 #RRGGBB", color)
	}
	for _, r := range color[1:] {
		if !((r >= '0' && r <= '9') || (r >= 'A' && r <= 'F')) {
			return "", fmt.Errorf("标签颜色 %q 无效，应为 #RRGGBB", color)
		}
	}
	return color, nil
}

// HistoryCommonTags 返回常用本地标签建议，不代表任何规则已被标记。
func HistoryCommonTags() []Tag {
	return []Tag{
		{Name: "临时规则", Color: "#D97706"},
		{Name: "虚拟机", Color: "#2563EB"},
		{Name: "代理", Color: "#7C3AED"},
		{Name: "AI 服务", Color: "#059669"},
		{Name: "远程管理", Color: "#DC2626"},
	}
}

func defaultTagColor(name string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(name)))
	return defaultTagPalette[int(sum[0])%len(defaultTagPalette)]
}

func tagColorOrDefault(name, color string) (string, error) {
	if strings.TrimSpace(color) == "" {
		return defaultTagColor(name), nil
	}
	return NormalizeTagColor(color)
}

func historyTagVersion(d tagDisk) string {
	d.Version = ""
	d.Tags = slices.Clone(d.Tags)
	if d.Tags == nil {
		d.Tags = []Tag{}
	}
	d.Entries = slices.Clone(d.Entries)
	if d.Entries == nil {
		d.Entries = []tagBinding{}
	}
	for i := range d.Entries {
		// Removed 是派生生命周期状态；外部删除不改变仍有效实例的标签版本。
		d.Entries[i].Removed = false
	}
	raw, _ := json.Marshal(d)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func validateTagDisk(d *tagDisk, checkVersion bool) error {
	if d.Schema != tagStoreSchema {
		if d.Schema > tagStoreSchema {
			return fmt.Errorf("标签文件版本 %d 过新，当前支持 %d", d.Schema, tagStoreSchema)
		}
		return fmt.Errorf("标签文件版本 %d 不受支持", d.Schema)
	}
	if d.Tags == nil {
		d.Tags = []Tag{}
	}
	if d.Entries == nil {
		d.Entries = []tagBinding{}
	}
	catalog := make(map[string]bool, len(d.Tags))
	for i := range d.Tags {
		name, err := ValidateTagName(d.Tags[i].Name)
		if err != nil {
			return err
		}
		key := strings.ToLower(name)
		if catalog[key] {
			return fmt.Errorf("标签目录存在重复名称 %s", name)
		}
		catalog[key] = true
		color, err := NormalizeTagColor(d.Tags[i].Color)
		if err != nil {
			return err
		}
		d.Tags[i] = Tag{Name: name, Color: color}
	}
	seen := make(map[string]bool, len(d.Entries))
	for i := range d.Entries {
		b := &d.Entries[i]
		if b.Instance == "" || !b.ID.Valid() || b.Key != (Rule{ID: b.ID, Instance: b.Instance}).Key() {
			return fmt.Errorf("标签关联 %d 的实例身份不完整", i+1)
		}
		if seen[b.Key] {
			return fmt.Errorf("标签文件存在重复实例关联 %s", b.ID.Name)
		}
		seen[b.Key] = true
		tags, err := normalizeStoredTags(b.Tags, nil)
		if err != nil {
			return fmt.Errorf("实例标签无效：%w", err)
		}
		b.Tags = tags
	}
	if checkVersion {
		if want := historyTagVersion(*d); !strings.EqualFold(d.Version, want) {
			return errors.New("标签文件版本与内容摘要不一致，已停止读写以保护原数据")
		}
	}
	return nil
}

func normalizeStoredTags(in []Tag, catalog map[string]Tag) ([]Tag, error) {
	out := make([]Tag, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, t := range in {
		name, err := ValidateTagName(t.Name)
		if err != nil {
			return nil, err
		}
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		color := t.Color
		if catalog != nil {
			if existing, ok := catalog[key]; ok {
				name = existing.Name
				color = existing.Color
			}
		}
		var cerr error
		color, cerr = tagColorOrDefault(name, color)
		if cerr != nil {
			return nil, cerr
		}
		out = append(out, Tag{Name: name, Color: color})
	}
	if out == nil {
		out = []Tag{}
	}
	return out, nil
}

func emptyTagDisk() tagDisk {
	d := tagDisk{Schema: tagStoreSchema, Tags: []Tag{}, Entries: []tagBinding{}}
	d.Version = historyTagVersion(d)
	return d
}

func loadTagDisk(dir string) (d tagDisk, raw []byte, exists bool, err error) {
	if strings.TrimSpace(dir) == "" {
		return tagDisk{}, nil, false, errors.New("数据目录为空")
	}
	path := filepath.Join(dir, tagStoreFile)
	raw, err = os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return emptyTagDisk(), nil, false, nil
		}
		return tagDisk{}, nil, false, fmt.Errorf("读取本地标签失败：%w", err)
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		return tagDisk{}, raw, true, fmt.Errorf("本地标签文件损坏，已保留原文件：%w", err)
	}
	if err := validateTagDisk(&d, true); err != nil {
		return tagDisk{}, raw, true, err
	}
	return d, raw, true, nil
}

func saveTagDisk(dir string, d *tagDisk, prev []byte, hadPrev bool) error {
	d.Version = historyTagVersion(*d)
	if err := validateTagDisk(d, false); err != nil {
		return err
	}
	data, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := historyAtomicWrite(filepath.Join(dir, tagStoreFile), data, prev, hadPrev); err != nil {
		return err
	}
	back, _, _, err := loadTagDisk(dir)
	if err != nil {
		return fmt.Errorf("标签保存后回读失败：%w", err)
	}
	if back.Version != d.Version || !historySameJSONValue(back.Tags, d.Tags) || !historySameJSONValue(back.Entries, d.Entries) {
		return errors.New("标签保存后回读内容不一致")
	}
	return nil
}

func tagCatalogMap(tags []Tag) map[string]Tag {
	m := make(map[string]Tag, len(tags))
	for _, t := range tags {
		m[strings.ToLower(t.Name)] = t
	}
	return m
}

// historyReconcileTags 根据完整或部分策略计算当前有效关联。只有 p.Missing 为空
// 且同 RuleID 不存在其他实例时，才把缺席标为已移除；其余一律待核实。
func historyReconcileTags(d *tagDisk, p Policy) (TagIndex, bool) {
	changed := false
	cat := tagCatalogMap(d.Tags)
	for _, b := range d.Entries {
		for _, t := range b.Tags {
			if _, ok := cat[strings.ToLower(t.Name)]; !ok {
				d.Tags = append(d.Tags, t)
				cat[strings.ToLower(t.Name)] = t
				changed = true
			}
		}
	}
	cat = tagCatalogMap(d.Tags)
	exact := make(map[string]Rule, len(p.Rules))
	byID := make(map[string][]Rule, len(p.Rules))
	for _, r := range p.Rules {
		exact[r.Key()] = r
		byID[r.ID.Key()] = append(byID[r.ID.Key()], r)
	}
	out := TagIndex{
		Tags:       slices.Clone(d.Tags),
		ByInstance: make(map[string][]Tag),
	}
	removedCount, pendingCount, suspectCount := 0, 0, 0
	for i := range d.Entries {
		b := &d.Entries[i]
		cur, found := exact[b.Key]
		switch {
		case p.Device == "" || p.Device != b.ID.Device || p.Version == "" || len(byID[b.ID.Key()]) > 1:
			pendingCount++
		case found && !b.Removed:
			tags, _ := normalizeStoredTags(b.Tags, cat)
			out.ByInstance[cur.Key()] = tags
		case found && b.Removed:
			suspectCount++
		case len(byID[b.ID.Key()]) > 0:
			pendingCount++
		case len(p.Missing) > 0:
			pendingCount++
		default:
			if !b.Removed {
				b.Removed = true
				changed = true
			}
			removedCount++
		}
	}
	if pendingCount > 0 {
		out.Warnings = append(out.Warnings, fmt.Sprintf("%d 条本地标签关联待核实（实例变化或来源不完整），未按名称或内容自动继承", pendingCount))
	}
	if removedCount > 0 {
		out.Warnings = append(out.Warnings, fmt.Sprintf("%d 条本地标签关联的原规则已移除（历史对应关系保留）", removedCount))
	}
	if suspectCount > 0 {
		out.Warnings = append(out.Warnings, fmt.Sprintf("%d 条标签关联的原实例移除后又出现相同标识，须人工核对后重新标注", suspectCount))
	}
	out.Version = historyTagVersion(*d)
	return out, changed
}

// ReadTags 读取本地标签并关联到当前精确实例。标签文件读取或完整性失败时返回
// 错误，绝不以空索引覆盖；状态维护写入失败只作为警告，不影响已读出的标签。
func ReadTags(dir string, p Policy) (TagIndex, error) {
	historyTagMu.Lock()
	defer historyTagMu.Unlock()
	d, raw, exists, err := loadTagDisk(dir)
	if err != nil {
		return TagIndex{}, err
	}
	work, err := Clone(d)
	if err != nil {
		return TagIndex{}, fmt.Errorf("复制标签数据失败：%w", err)
	}
	out, changed := historyReconcileTags(&work, p)
	if changed {
		werr := saveTagDisk(dir, &work, raw, exists)
		if werr != nil {
			out.Warnings = append(out.Warnings, "标签实例状态未能写入本地目录："+werr.Error())
		} else {
			d = work
			out.Version = work.Version
		}
	}
	return out, nil
}

// CommitTags 以 expected 校验标签版本并应用显式步骤映射。目标规则必须在当前 p
// 中按精确 Rule.Key() 找到（或 After 指向回读出的新实例），绝不按名称映射。
// 仅改色步骤使用 Kind=Labels、ChangeTags=false 且 Before/After 均为 nil、TagsAfter
// 携带新颜色，它只更新颜色目录，不给任何规则添加标签。
func CommitTags(dir string, p Policy, expected string, steps []Step) (TagIndex, error) {
	historyTagMu.Lock()
	defer historyTagMu.Unlock()
	d, raw, exists, err := loadTagDisk(dir)
	if err != nil {
		return TagIndex{}, err
	}
	work, err := Clone(d)
	if err != nil {
		return TagIndex{}, fmt.Errorf("复制标签数据失败：%w", err)
	}
	_, _ = historyReconcileTags(&work, p)
	currentVersion := historyTagVersion(work)
	work.Version = currentVersion
	if expected == "" || expected != currentVersion {
		return TagIndex{}, errors.New("本地标签已更改或版本不匹配，请重新读取后再保存")
	}
	curByKey := make(map[string]Rule, len(p.Rules))
	countByID := make(map[RuleID]int, len(p.Rules))
	for _, r := range p.Rules {
		curByKey[r.Key()] = r
		countByID[r.ID]++
	}
	cat := tagCatalogMap(work.Tags)
	upsertCatalog := func(t Tag) (Tag, error) {
		name, err := ValidateTagName(t.Name)
		if err != nil {
			return Tag{}, err
		}
		key := strings.ToLower(name)
		if old, ok := cat[key]; ok {
			name = old.Name
			if strings.TrimSpace(t.Color) == "" {
				t.Color = old.Color
			}
		}
		color, err := tagColorOrDefault(name, t.Color)
		if err != nil {
			return Tag{}, err
		}
		nt := Tag{Name: name, Color: color}
		cat[key] = nt
		for i := range work.Tags {
			if strings.ToLower(work.Tags[i].Name) == key {
				work.Tags[i] = nt
				return nt, nil
			}
		}
		work.Tags = append(work.Tags, nt)
		return nt, nil
	}
	entryIndex := func(key string) int {
		for i := range work.Entries {
			if work.Entries[i].Key == key {
				return i
			}
		}
		return -1
	}
	for i, st := range steps {
		if st.Kind == Labels && !st.ChangeTags && st.Before == nil && st.After == nil {
			if st.TagsAfter == nil {
				return TagIndex{}, fmt.Errorf("步骤 %d 缺少颜色目录内容", i+1)
			}
			for _, t := range st.TagsAfter {
				if _, err := upsertCatalog(t); err != nil {
					return TagIndex{}, err
				}
			}
			continue
		}
		if !st.ChangeTags && !(st.Kind == Labels && st.TagsAfter != nil) {
			continue
		}
		var found Rule
		var ok bool
		if st.After != nil {
			found, ok = curByKey[st.After.Key()]
		} else if st.Before != nil {
			found, ok = curByKey[st.Before.Key()]
		}
		if !ok || !found.ID.Valid() || found.ID.Device != p.Device || countByID[found.ID] != 1 {
			return TagIndex{}, fmt.Errorf("标签目标实例已不存在或身份不匹配，未自动继承标签")
		}
		if found.Instance == "" {
			return TagIndex{}, fmt.Errorf("规则「%s」缺少实例代次标识，不能安全关联标签", found.Name)
		}
		for _, t := range st.TagsAfter {
			if _, err := upsertCatalog(t); err != nil {
				return TagIndex{}, err
			}
		}
		cat = tagCatalogMap(work.Tags)
		finalTags, err := normalizeStoredTags(st.TagsAfter, cat)
		if err != nil {
			return TagIndex{}, err
		}
		idx := entryIndex(found.Key())
		if len(finalTags) == 0 {
			if idx >= 0 {
				work.Entries = slices.Delete(work.Entries, idx, idx+1)
			}
			continue
		}
		b := tagBinding{Key: found.Key(), ID: found.ID, Instance: found.Instance, Tags: finalTags}
		if idx >= 0 {
			b.Removed = false
			work.Entries[idx] = b
		} else {
			work.Entries = append(work.Entries, b)
		}
	}
	_, _ = historyReconcileTags(&work, p)
	if work.Version == currentVersion && historySameJSONValue(work.Entries, d.Entries) && historySameJSONValue(work.Tags, d.Tags) {
		out, _ := historyReconcileTags(&d, p)
		out.Version = currentVersion
		return out, nil
	}
	if err := saveTagDisk(dir, &work, raw, exists); err != nil {
		return TagIndex{}, err
	}
	back, _, _, err := loadTagDisk(dir)
	if err != nil || back.Version != work.Version || !bytes.Equal(historyMustJSON(back), historyMustJSON(work)) {
		return TagIndex{}, errors.New("标签已写入但回读不一致，请重新读取核实")
	}
	out, _ := historyReconcileTags(&back, p)
	return out, nil
}

func historyMustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// HistoryTagLinkState 描述一条持久标签关联与当前实例的连续性核对结果。
type HistoryTagLinkState struct {
	Key, Status, Reason string
	ID                  RuleID
	Instance            string
	Tags                []Tag
	Candidates          []Rule
}

// TagLinkStatuses 返回全部持久关联的状态，包含已移除和待核实记录。它只读取
// 本地文件，不用当前同名对象替换关联键。
func TagLinkStatuses(dir string, p Policy) ([]HistoryTagLinkState, error) {
	historyTagMu.Lock()
	defer historyTagMu.Unlock()
	d, _, _, err := loadTagDisk(dir)
	if err != nil {
		return nil, err
	}
	exact := make(map[string]Rule, len(p.Rules))
	byID := make(map[string][]Rule)
	for _, r := range p.Rules {
		exact[r.Key()] = r
		byID[r.ID.Key()] = append(byID[r.ID.Key()], r)
	}
	out := make([]HistoryTagLinkState, 0, len(d.Entries))
	for _, b := range d.Entries {
		st := HistoryTagLinkState{Key: b.Key, ID: b.ID, Instance: b.Instance, Tags: slices.Clone(b.Tags)}
		_, found := exact[b.Key]
		switch {
		case found && !b.Removed:
			st.Status, st.Reason = "有效", "实例代次连续，按精确实例键关联"
		case found && b.Removed:
			st.Status, st.Reason = "待核实", "原关联曾确认移除后又出现相同实例标识，禁止自动继承；可在核对后针对当前对象重新标注"
			st.Candidates = []Rule{exact[b.Key]}
		case len(byID[b.ID.Key()]) > 0:
			st.Status, st.Reason = "待核实", "同一内部标识出现了不同 Instance 代次或旧关联已缺席，未自动继承标签"
			st.Candidates = slices.Clone(byID[b.ID.Key()])
		case len(p.Missing) > 0:
			st.Status, st.Reason = "待核实", "策略来源读取不完整，暂时无法确认外部删除，保留原关联并标待核实"
		default:
			st.Status, st.Reason = "原规则已移除", "已在完整重读中确认原实例缺席；关联退出当前有效规则并保留历史对应关系"
		}
		out = append(out, st)
	}
	slices.SortFunc(out, func(a, b HistoryTagLinkState) int { return strings.Compare(a.Key, b.Key) })
	return out, nil
}
