package firewall

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	HistoryAccessSourceLoopback  = "loopback"
	HistoryAccessSourceInterface = "interface"
	HistoryAccessSourceExternal  = "external"

	HistoryAccessMethodNew      = "new"
	HistoryAccessMethodExisting = "existing"

	HistoryAccessOutcomeSuccess    = "success"
	HistoryAccessOutcomeTimeout    = "timeout"
	HistoryAccessOutcomeRefused    = "refused"
	HistoryAccessOutcomeFailed     = "failed"
	HistoryAccessOutcomeUnverified = "unverified"
)

const accessStoreSchema = 1

// HistoryAccessRecord 是用户分来源录入的真实访问证据，不属于访问日志事件，也不进入
// 防火墙快照。Method=existing 的既有会话只作参考，不算新连接验证。
type HistoryAccessRecord struct {
	ID, ScopeID              string
	SourceKind, SourceAddr   string
	SourceLabel              string
	TargetAddr, Protocol     string
	Port                     uint16
	Method, Outcome          string
	Listening, NetworkPath   string
	AppResponse, BlockEvents string
	Reason, Note             string
	At                       time.Time
}

type HistoryAccessIndex struct {
	Schema  int                   `json:"schema"`
	Version string                `json:"version"`
	Records []HistoryAccessRecord `json:"records"`
}

var historyEvidenceMu sync.Mutex

func accessVersion(d HistoryAccessIndex) string {
	d.Version = ""
	d.Records = slices.Clone(d.Records)
	if d.Records == nil {
		d.Records = []HistoryAccessRecord{}
	}
	raw, _ := json.Marshal(d)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func validAccessText(s string) bool {
	return len(s) <= 1000 && !historyHasControl(s)
}

// ValidateAccessRecord 校验真实端点、来源、时间及失败归因依据。localAddrs 为
// 当前本机接口地址（可选）；提供时会核对本机回环/接口来源，外部来源不能使用
// 回环或本机接口地址冒充。
func ValidateAccessRecord(rec HistoryAccessRecord, localAddrs []string) (HistoryAccessRecord, error) {
	rec.ScopeID = strings.TrimSpace(rec.ScopeID)
	if rec.ScopeID == "" || !validAccessText(rec.ScopeID) {
		return HistoryAccessRecord{}, errors.New("访问记录缺少有效的关联编号")
	}
	rec.SourceAddr = strings.TrimSpace(rec.SourceAddr)
	src, err := netip.ParseAddr(rec.SourceAddr)
	if err != nil {
		return HistoryAccessRecord{}, fmt.Errorf("来源地址 %q 无效", rec.SourceAddr)
	}
	rec.TargetAddr = strings.TrimSpace(rec.TargetAddr)
	dst, err := netip.ParseAddr(rec.TargetAddr)
	if err != nil || dst.IsUnspecified() || dst.IsMulticast() {
		return HistoryAccessRecord{}, fmt.Errorf("目的地址 %q 无效，须填写具体 IP 地址", rec.TargetAddr)
	}
	localSet := make(map[string]bool, len(localAddrs))
	for _, raw := range localAddrs {
		a := strings.TrimSpace(raw)
		// 接口地址可能附带 CIDR。
		if slash := strings.IndexByte(a, '/'); slash >= 0 {
			if pfx, perr := netip.ParsePrefix(a); perr == nil {
				a = pfx.Addr().String()
			}
		}
		if parsed, perr := netip.ParseAddr(a); perr == nil {
			localSet[parsed.String()] = true
		}
	}
	switch rec.SourceKind {
	case HistoryAccessSourceLoopback:
		if !src.IsLoopback() || !dst.IsLoopback() {
			return HistoryAccessRecord{}, errors.New("本机回环测试的来源和目的地址都必须是回环地址")
		}
	case HistoryAccessSourceInterface:
		if src.IsLoopback() || src.IsUnspecified() || src.IsMulticast() {
			return HistoryAccessRecord{}, errors.New("本机接口来源须填写本机非回环接口 IP")
		}
		if len(localSet) > 0 && !localSet[src.String()] {
			return HistoryAccessRecord{}, errors.New("来源地址不属于当前已读取的本机接口地址")
		}
	case HistoryAccessSourceExternal:
		if src.IsLoopback() || src.IsUnspecified() || src.IsMulticast() {
			return HistoryAccessRecord{}, errors.New("外部测试来源须填写外部客户端的实际非回环 IP")
		}
		if localSet[src.String()] {
			return HistoryAccessRecord{}, errors.New("该来源地址是本机接口地址，不应冒充外部客户端；请选择本机接口来源")
		}
	default:
		return HistoryAccessRecord{}, errors.New("来源类型无效")
	}
	rec.Protocol = strings.ToUpper(strings.TrimSpace(rec.Protocol))
	if rec.Protocol != TCP && rec.Protocol != UDP {
		return HistoryAccessRecord{}, errors.New("访问记录协议须为 TCP 或 UDP")
	}
	if rec.Port == 0 {
		return HistoryAccessRecord{}, errors.New("访问端口须在 1–65535 之间")
	}
	switch rec.Method {
	case HistoryAccessMethodNew, HistoryAccessMethodExisting:
	default:
		return HistoryAccessRecord{}, errors.New("验证方式须为新连接或既有会话")
	}
	switch rec.Outcome {
	case HistoryAccessOutcomeSuccess, HistoryAccessOutcomeTimeout, HistoryAccessOutcomeRefused, HistoryAccessOutcomeFailed, HistoryAccessOutcomeUnverified:
	default:
		return HistoryAccessRecord{}, errors.New("访问结果无效")
	}
	if rec.At.IsZero() {
		rec.At = time.Now()
	}
	for _, pair := range [][2]string{
		{rec.SourceLabel, "来源说明"}, {rec.Listening, "监听检查"}, {rec.NetworkPath, "路径检查"},
		{rec.AppResponse, "应用响应检查"}, {rec.BlockEvents, "阻止事件依据"}, {rec.Note, "备注"},
	} {
		if !validAccessText(pair[0]) {
			return HistoryAccessRecord{}, fmt.Errorf("%s过长或包含控制字符", pair[1])
		}
	}
	rec.SourceLabel = strings.TrimSpace(rec.SourceLabel)
	rec.Note = strings.TrimSpace(rec.Note)
	rec.Reason = ""
	switch rec.Outcome {
	case HistoryAccessOutcomeSuccess:
		if rec.Method == HistoryAccessMethodExisting {
			rec.Reason = "既有会话观测成功（单独展示，不替代新连接验证）"
		} else {
			rec.Reason = "新连接访问成功"
		}
	case HistoryAccessOutcomeUnverified:
		rec.Reason = "未验证"
		if rec.Note != "" {
			rec.Reason += "：" + rec.Note
		}
	default:
		hasEvidence := func(s string) bool {
			s = strings.TrimSpace(s)
			return s != "" && s != "未知" && s != "未检查" && s != "未查"
		}
		complete := hasEvidence(rec.Listening) && hasEvidence(rec.NetworkPath) &&
			hasEvidence(rec.AppResponse) && hasEvidence(rec.BlockEvents)
		// 四项检查未全部给出依据时，不允许给出单一或确定归因。
		if !complete {
			rec.Reason = "访问失败，原因未知"
		} else {
			// 仅整理已录入的检查事实，不主动探测，也不声称唯一原因。
			rec.Reason = strings.TrimSpace("监听：" + rec.Listening + "；路径：" + rec.NetworkPath + "；应用：" + rec.AppResponse + "；阻止事件：" + rec.BlockEvents)
			if len(rec.Reason) > 1000 {
				rec.Reason = "四项检查已记录（详情见记录），缺少唯一归因依据"
			}
		}
	}
	return rec, nil
}

func loadAccessIndex(dir string) (HistoryAccessIndex, []byte, bool, error) {
	if strings.TrimSpace(dir) == "" {
		return HistoryAccessIndex{}, nil, false, errors.New("数据目录为空")
	}
	path := filepath.Join(dir, accessStoreFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			d := HistoryAccessIndex{Schema: accessStoreSchema, Records: []HistoryAccessRecord{}}
			d.Version = accessVersion(d)
			return d, nil, false, nil
		}
		return HistoryAccessIndex{}, nil, false, fmt.Errorf("读取独立访问记录失败：%w", err)
	}
	var d HistoryAccessIndex
	if err := json.Unmarshal(raw, &d); err != nil {
		return HistoryAccessIndex{}, raw, true, fmt.Errorf("独立访问记录文件损坏，已保留原文件：%w", err)
	}
	if d.Schema != accessStoreSchema {
		return HistoryAccessIndex{}, raw, true, fmt.Errorf("独立访问记录版本 %d 不受支持", d.Schema)
	}
	if d.Records == nil {
		d.Records = []HistoryAccessRecord{}
	}
	seen := make(map[string]bool, len(d.Records))
	for _, r := range d.Records {
		if r.ID == "" || seen[r.ID] {
			return HistoryAccessIndex{}, raw, true, errors.New("独立访问记录存在空编号或重复编号")
		}
		seen[r.ID] = true
	}
	if accessVersion(d) != d.Version {
		return HistoryAccessIndex{}, raw, true, errors.New("独立访问记录版本摘要不一致，已拒绝读写")
	}
	return d, raw, true, nil
}

func sortedAccessRecords(in []HistoryAccessRecord) []HistoryAccessRecord {
	out := slices.Clone(in)
	if out == nil {
		out = []HistoryAccessRecord{}
	}
	slices.SortStableFunc(out, func(a, b HistoryAccessRecord) int {
		if a.At.Equal(b.At) {
			return strings.Compare(b.ID, a.ID)
		}
		if a.At.After(b.At) {
			return -1
		}
		return 1
	})
	return out
}

func saveAccessIndex(dir string, d *HistoryAccessIndex, prev []byte, hadPrev bool) error {
	d.Version = accessVersion(*d)
	data, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := historyAtomicWrite(filepath.Join(dir, accessStoreFile), data, prev, hadPrev); err != nil {
		return err
	}
	back, _, _, err := loadAccessIndex(dir)
	if err != nil || back.Version != d.Version {
		return errors.New("独立访问记录保存后回读校验失败")
	}
	return nil
}

// LoadAccessRecords 读取全部独立访问记录（按时间倒序），不修改策略或事件缓存。
func LoadAccessRecords(dir string) (HistoryAccessIndex, error) {
	historyEvidenceMu.Lock()
	defer historyEvidenceMu.Unlock()
	d, _, _, err := loadAccessIndex(dir)
	if err != nil {
		return HistoryAccessIndex{}, err
	}
	d.Records = sortedAccessRecords(d.Records)
	return d, nil
}

// CommitAccessRecord 追加一条用户录入的真实记录；记录不可原地覆盖，纠正时以新
// 时间新记录追加，或明确删除误录条目。expected 必须等于当前索引版本。
func CommitAccessRecord(dir, expected string, rec HistoryAccessRecord, localAddrs []string) (HistoryAccessIndex, error) {
	historyEvidenceMu.Lock()
	defer historyEvidenceMu.Unlock()
	d, raw, exists, err := loadAccessIndex(dir)
	if err != nil {
		return HistoryAccessIndex{}, err
	}
	if expected != d.Version {
		return HistoryAccessIndex{}, errors.New("访问记录已发生变化，请重新读取后再录入")
	}
	checked, err := ValidateAccessRecord(rec, localAddrs)
	if err != nil {
		return HistoryAccessIndex{}, err
	}
	if checked.ID == "" {
		checked.ID = NewSnapshotID("access")
	}
	if !historyValidID(checked.ID) {
		return HistoryAccessIndex{}, errors.New("访问记录编号无效")
	}
	for _, old := range d.Records {
		if old.ID == checked.ID {
			return HistoryAccessIndex{}, errors.New("访问记录编号已存在，不会覆盖原始证据")
		}
	}
	d.Records = append(d.Records, checked)
	if err := saveAccessIndex(dir, &d, raw, exists); err != nil {
		return HistoryAccessIndex{}, err
	}
	d.Records = sortedAccessRecords(d.Records)
	return d, nil
}

// DeleteAccessRecord 删除用户明确确认的误录条目，并原子回读。
func DeleteAccessRecord(dir, expected, id string) (HistoryAccessIndex, error) {
	historyEvidenceMu.Lock()
	defer historyEvidenceMu.Unlock()
	d, raw, exists, err := loadAccessIndex(dir)
	if err != nil {
		return HistoryAccessIndex{}, err
	}
	if expected != d.Version {
		return HistoryAccessIndex{}, errors.New("访问记录已发生变化，请重新读取")
	}
	if !exists {
		return HistoryAccessIndex{}, errors.New("访问记录不存在")
	}
	found := false
	kept := make([]HistoryAccessRecord, 0, len(d.Records))
	for _, r := range d.Records {
		if r.ID == id {
			found = true
			continue
		}
		kept = append(kept, r)
	}
	if !found {
		return HistoryAccessIndex{}, errors.New("未找到要删除的访问记录")
	}
	d.Records = kept
	if err := saveAccessIndex(dir, &d, raw, exists); err != nil {
		return HistoryAccessIndex{}, err
	}
	d.Records = sortedAccessRecords(d.Records)
	return d, nil
}
