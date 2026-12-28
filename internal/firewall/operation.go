package firewall

import (
	"errors"
	"time"
)

const (
	Create   = "create"
	Edit     = "edit"
	Enable   = "enable"
	Disable  = "disable"
	Delete   = "delete"
	Settings = "profile"
	Labels   = "tags"

	Manual  = "manual"
	Change  = "change"
	Restore = "restore"
	Undo    = "undo"
)

// Step 一项对应一个原生对象；同一 Group 的成员有依赖关系。
// Before/After 为 nil 分别表示原先不存在/删除。标签未勾选修改时保持原状。
type Step struct {
	ID, Group, Kind, Reason string
	Before, After           *Rule
	ProfileBefore           *Profile
	ProfileAfter            *Profile
	ChangeTags              bool
	TagsBefore, TagsAfter   []Tag
	// 仅允许所列来源或目标、恢复默认等意图需要分析其补集。
	Exclusive, ResetDefault bool
}

// Request 是尚未提交的意图，不是可直接执行的命令。Origin 用于预览及
// 写前核对进程/端点，不进入快照。恢复和撤销用 ParentID 指向原记录。
type Request struct {
	Title, Kind, ParentID     string
	PolicyVersion, TagVersion string
	Steps                     []Step
	Origin                    []Flow
	WholeProgram              bool
	Warnings                  []string
}

// Result 区分接口调用和回读，保留删除后的缺席证明以及写后实际值。
type Result struct {
	StepID, Status, Problem string
	Rule                    *Rule
	Profile                 *Profile
	Tags                    []Tag
	Written, Verified       bool
	TagsVerified            bool
	Compensated             bool
	At                      time.Time
}

const SnapshotSchema = 1

// CanUndo 区分持久条件回读与活动策略生效。未适用也可能已修改了持久值，
// 但超时、失败、未经确认的接口返回和已补偿项都不具备撤销依据。
func (s Step) CanUndo(r Result) bool {
	if s.ID == "" || r.StepID != s.ID || r.Compensated || !r.Written {
		return false
	}
	if stepIsPureTag(s) {
		return r.TagsVerified
	}
	if r.Verified {
		return true
	}
	if r.Status != ChangeWrittenNA || s.After == nil || r.Rule == nil || !r.Rule.Persistent ||
		!r.Rule.ID.Valid() || r.Rule.Instance == "" || !ChangeRuleMatchesTarget(*r.Rule, *s.After) {
		return false
	}
	if s.Kind == Create {
		return r.Rule.ID.Name == s.After.ID.Name && r.Rule.ID.Device == s.After.ID.Device
	}
	return s.Before != nil && r.Rule.Key() == s.Before.Key()
}

// Snapshot 是防火墙独立历史。手动备份使用 Rules/Profiles/Tags；
// 自动记录仅含本次影响的条件和标签。明确排除套接字、事件、网卡 IP 配置。
type Snapshot struct {
	Schema                           int
	ID, Device, Name, Kind, ParentID string
	At                               time.Time
	PolicyVersion, TagVersion        string
	InterfaceNames                   map[string]string // GUID -> 创建时的名称
	Rules                            []Rule
	Profiles                         []Profile
	Tags                             TagIndex
	Steps                            []Step
	Results                          []Result
	Missing                          []string
	Complete, Finished               bool
	Status, UndoneBy                 string
}

// Freeze 在打开预览时固定数据版本。调用方传来的旧版本不能替换为新值。
func (req Request) Freeze(policy Policy, tags TagIndex) (Request, error) {
	if len(req.Steps) == 0 {
		return Request{}, errors.New("没有待处理的项目")
	}
	if req.Kind == "" {
		req.Kind = Change
	}
	if req.PolicyVersion == "" {
		req.PolicyVersion = policy.Version
	}
	if req.TagVersion == "" {
		req.TagVersion = tags.Version
	}
	if req.PolicyVersion != policy.Version || req.TagVersion != tags.Version {
		return Request{}, errors.New("策略或标签已更改，请重新读取并核对原对象")
	}
	return Clone(req)
}
