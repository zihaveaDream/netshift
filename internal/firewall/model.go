// Package firewall 管理宿主机视角下的 Windows 防火墙策略和用户确认的变更。
package firewall

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"
)

// 规则中 Any 是用户明确选择的任意条件。观测值留空表示未读到，
// 不能用它生成任意条件。方向和两端字段始终以宿主机为参照。
const (
	Any      = "*"
	Inbound  = "Inbound"
	Outbound = "Outbound"
	Both     = "Both"
	Allow    = "Allow"
	Block    = "Block"

	TCP     = "TCP"
	UDP     = "UDP"
	TCPUDP  = "TCP+UDP"
	ICMPv4  = "ICMPv4"
	ICMPv6  = "ICMPv6"
	IPv4    = "IPv4"
	IPv6    = "IPv6"
	Domain  = "Domain"
	Private = "Private"
	Public  = "Public"
)

type Process struct {
	PID             uint32
	Started         time.Time
	Path, Name, App string
	Services        []string
	Problem         string
	// 仅本次进程句柄验证的结果，不进入历史数据或写入条件。
	unpackaged bool
}

func (p Process) Identified() bool {
	return p.PID != 0 && !p.Started.IsZero() && p.Path != "" && p.Problem == ""
}

// Flow 只在内存中传递。端口 0 表示未知；进程、方向、网卡须各自有证据。
type Flow struct {
	Process                      Process
	Direction, Protocol, Family  string
	LocalAddr, RemoteAddr        string
	LocalPort, RemotePort        uint16
	InterfaceGUID, Profile       string
	InterfaceInferred            bool // GUID 仅由本地地址推断时为 true
	Service, Evidence, ObjectKey string
	At                           time.Time
}

type Adapter struct {
	GUID, Name, Kind string
	Index, IPv6Index int
	Addresses        []string
	Profiles         []string
	Up               bool
	Problem          string
}

// ID 定位原生策略对象，Instance 标识其连续存在的一代。内容版本单独保存，
// 以便同实例改名时继续保留标签，而标识被复用时停止继承。
type RuleID struct {
	Device, Source, Store, Name string
}

func (id RuleID) Valid() bool {
	return id.Device != "" && id.Source != "" && id.Store != "" && id.Name != ""
}

func (id RuleID) Key() string {
	return stringKey(id.Device, id.Source, id.Store, id.Name)
}

func stringKey(fields ...string) string {
	var b strings.Builder
	for _, s := range fields {
		b.WriteString(strconv.Itoa(len(s)))
		b.WriteByte(':')
		b.WriteString(s)
	}
	return b.String()
}

// 多值条件用逗号分隔。Interfaces 是 GUID 列表，Profiles 是配置文件列表；
// 两者选择全部时用 []string{Any}，不使用空列表表示全部。
type Rule struct {
	ID                                    RuleID
	Instance, Version                     string
	Name, Description, Group, Origin      string
	Direction, Action, Protocol, ICMP     string
	Program, Service                      string
	LocalAddr, RemoteAddr                 string
	LocalPort, RemotePort                 string
	Interfaces, Profiles                  []string
	InterfaceType                         string
	Enabled, Persistent, Active, Writable bool
	ReadOnlyReason                        string
	Missing                               []string
	Extra                                 map[string]string
}

func (r Rule) Key() string { return stringKey(r.ID.Key(), r.Instance) }

type Profile struct {
	Name, Source, Version                 string
	Active, Enabled, BlockAll, MergeLocal bool
	DefaultInbound, DefaultOutbound       string
	Interfaces, Missing                   []string
	Writable                              bool
	ReadOnlyReason                        string
	// 存储策略可能继承默认项。保留原始值供差异预览和精确恢复。
	Local map[string]string
}

// Rules 是供查阅的并集。ActiveRules 专用于实际判定，不能由可见行或
// PersistentStore 推断。Version 不包含采样时间，变化时旧预览作废。
type Policy struct {
	Device, Version string
	At              time.Time
	Adapters        []Adapter
	Profiles        []Profile
	Rules           []Rule
	ActiveRules     []Rule
	Missing         []string
	// 首次目录附带的本机生效入站条件，仅供端口页使用。不会序列化，
	// 不填充公共 ActiveRules，也不产生编辑、备份、标签所需的策略版本。
	listenerRules []Rule
	// 仅用于端口解释和当前变更会话，不写回接口归属或持久快照。
	listenerNetworks map[string]listenerNetwork
	// 仅本轮完整读取所得的 WMI 对象键布局，不作为权限或实例归属证据。
	rulePaths rulePathPrefixes
	// 完整读取前后均稳定的变更依据。普通快照不携带，无法复用时重新全量读取。
	singleGuard string
}

type rulePathPrefixes struct{ persistent, active string }
type ruleReadKey struct{}

type Tag struct {
	Name, Color string
}

type TagIndex struct {
	Version    string
	Tags       []Tag
	ByInstance map[string][]Tag // Rule.Key()
	Warnings   []string
}

type Related struct {
	Rule             Rule
	Category, Reason string
}

type Verdict struct {
	Summary, Reason string
	Related         []Related
	Unknown         bool
}

// Clone 复制本包内可持久化的值；异步任务不借用仍在编辑的切片或映射。
func Clone[T any](v T) (T, error) {
	var copy T
	raw, err := json.Marshal(v)
	if err != nil {
		return copy, err
	}
	err = json.Unmarshal(raw, &copy)
	// 请求的进程包身份仅在当前会话内传递，不写入历史。
	if err == nil {
		if dst, ok := any(&copy).(*Request); ok {
			for i, f := range any(v).(Request).Origin {
				dst.Origin[i].Process.unpackaged = f.Process.unpackaged
			}
		}
	}
	return copy, err
}

// FreezeForChange 只为同次预览与执行复制策略，普通快照仍由 Clone 隔离临时证据。
// 策略复制不经 JSON；未就绪的活动集保留 nil，区别于已确认的空集。
func (p Policy) FreezeForChange() Policy {
	out := p
	out.listenerRules = nil
	out.Missing = slices.Clone(p.Missing)
	out.Adapters = slices.Clone(p.Adapters)
	for i, ad := range out.Adapters {
		out.Adapters[i].Addresses = slices.Clone(ad.Addresses)
		out.Adapters[i].Profiles = slices.Clone(ad.Profiles)
	}
	out.Profiles = slices.Clone(p.Profiles)
	for i, pr := range out.Profiles {
		out.Profiles[i] = CloneProfile(pr)
	}
	out.Rules = slices.Clone(p.Rules)
	out.ActiveRules = slices.Clone(p.ActiveRules)
	for _, list := range [][]Rule{out.Rules, out.ActiveRules} {
		for i := range list {
			list[i] = CloneRule(list[i])
		}
	}
	if p.Version != "" && p.listenerNetworks != nil {
		out.listenerNetworks = make(map[string]listenerNetwork, len(p.listenerNetworks))
		for id, scope := range p.listenerNetworks {
			scope.names = slices.Clone(scope.names)
			out.listenerNetworks[id] = scope
		}
	} else {
		out.listenerNetworks = nil
	}
	return out
}
