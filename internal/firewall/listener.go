package firewall

import (
	"slices"
	"strings"
)

const catalogPending = "正在核对 Windows 持久策略和活动条件"

func directListener(f Flow) bool {
	return f.Direction == Inbound && f.LocalPort != 0 && f.RemoteAddr == "" && f.RemotePort == 0
}

func listenerProtocol(proto string) bool {
	return proto == Any || proto == TCP || proto == UDP || proto == TCPUDP
}

// ListenerIndex 属于一次只读采样，按协议、端口和程序排除明确不匹配的规则。
// 只读目录不参与判定。原生入站快照和完整策略共用 AnalyzeListener 的判定逻辑。
type ListenerIndex struct {
	policy Policy
	rules  []listenerRule
}

type listenerRule struct {
	entry             analysisRule
	protocol, program string
	ports             []PortRange
	missing           string
}

func catalogProfilesReady(profiles []Profile) bool {
	if len(profiles) != 3 {
		return false
	}
	covered := false
	for _, name := range []string{Domain, Private, Public} {
		prof := profileByName(Policy{Profiles: profiles}, name)
		if prof == nil || len(prof.Missing) != 0 || prof.Active && !prof.MergeLocal {
			return false
		}
		covered = covered || prof.Active && len(prof.Interfaces) != 0
	}
	return covered
}

// HasListenerPolicy 区分可判定入站权限的快照和只供浏览的目录。
func (p Policy) HasListenerPolicy() bool {
	return p.Version != "" || (p.listenerRules != nil && p.Device != "" && p.ActiveRules == nil &&
		len(p.Missing) == 1 && p.Missing[0] == catalogPending && catalogProfilesReady(p.Profiles))
}

func NewListenerIndex(p Policy) *ListenerIndex {
	if !p.HasListenerPolicy() {
		return nil
	}
	if p.Version == "" {
		// 独立于可见目录的原生动态存储，不把临时规则并入活动集。
		p = Policy{Adapters: p.Adapters, Profiles: p.Profiles, ActiveRules: p.listenerRules}
	}
	index := &ListenerIndex{policy: p}
	// 只检查 ActiveStore 的原生条件；持久目录缺失或停用条目不影响生效入站。
	incomplete := make(map[*Rule]string)
	for i := range p.ActiveRules {
		r := &p.ActiveRules[i]
		if !r.Enabled && !slices.Contains(r.Missing, "Enabled") {
			continue
		}
		switch {
		case len(r.Missing) > 0:
			incomplete[r] = strings.Join(r.Missing, "、")
		case r.Protocol == "" || r.Direction == "" || r.Action == "" || r.Program == "" || r.Service == "" ||
			r.LocalPort == "" || r.RemotePort == "" || r.LocalAddr == "" || r.RemoteAddr == "" ||
			len(r.Interfaces) == 0 || len(r.Profiles) == 0 || r.InterfaceType == "":
			incomplete[r] = "生效规则条件为空"
		}
	}
	for _, entry := range analysisRules(p) {
		r := entry.rule
		dir, proto := normDir(r.Direction), normProto(r.Protocol)
		gap := incomplete[r]
		if (dir != Inbound && dir != Both && dir != Any && !(dir == "" && gap != "")) || !listenerProtocol(proto) {
			continue
		}
		item := listenerRule{entry: entry, protocol: proto, program: normPath(r.Program), missing: gap}
		if !anyValue(r.LocalPort) {
			// 原生端口关键字无法解析时保留候选，由 matchPortCond 报告未知。
			item.ports, _ = ParsePorts(r.LocalPort)
		}
		index.rules = append(index.rules, item)
	}
	return index
}

func (i *ListenerIndex) Analyze(f Flow) Verdict {
	return i.analyze(f, nil)
}

// AnalyzeWithSources 与 Analyze 共用一次入站判定。仅当来源 IP 是唯一限制时
// 返回全部生效允许来源，独立于详情页关联规则数量和可见摘要的上限。
func (i *ListenerIndex) AnalyzeWithSources(f Flow) (Verdict, []string) {
	var sources []string
	v := i.analyze(f, &sources)
	if v.Summary != VerdictOnlyIP {
		sources = nil
	}
	return v, sources
}

func (i *ListenerIndex) analyze(f Flow, sources *[]string) Verdict {
	proto := normProto(f.Protocol)
	if !directListener(f) || proto != TCP && proto != UDP {
		if i.policy.Version == "" {
			return Verdict{Summary: VerdictUnknown, Unknown: true, Reason: "端口索引仅适用于直连入站监听端口"}
		}
		return AnalyzeListener(i.policy, f)
	}
	return i.candidates(f, proto).analyze(i.policy, f, sources)
}

type listenerCandidates struct {
	rules      []analysisRule
	incomplete []listenerRule
}

// 协议、端口和程序不随网络类型变化。一次过滤后，按各网络分别匹配剩余条件。
func (i *ListenerIndex) candidates(f Flow, proto string) listenerCandidates {
	path := normPath(f.Process.Path)
	var candidates listenerCandidates
	for _, item := range i.rules {
		if item.protocol != Any && item.protocol != TCPUDP && item.protocol != proto {
			continue
		}
		// System 的程序身份由 matchListenerRule 按 PID 和取反条件判断。
		if f.Process.PID != 4 && item.program != "" && path != "" && item.program != path {
			continue
		}
		if len(item.ports) != 0 && !slices.ContainsFunc(item.ports, func(span PortRange) bool {
			return span.First <= f.LocalPort && f.LocalPort <= span.Last
		}) {
			continue
		}
		if item.missing != "" {
			candidates.incomplete = append(candidates.incomplete, item)
			continue
		}
		candidates.rules = append(candidates.rules, item.entry)
	}
	return candidates
}

func (c listenerCandidates) analyze(p Policy, f Flow, sources *[]string) Verdict {
	v := analyzeRulesWithSources(p, f, c.rules, true, sources)
	if v.Summary == VerdictBlock || v.Summary == VerdictProtOff {
		return v
	}
	for _, item := range c.incomplete {
		// 只用已知字段排除无关项。局部副本用于检查可能相交，绝不加入允许或阻止集合。
		possible := *item.entry.rule
		if possible.Direction == "" {
			possible.Direction = f.Direction
		}
		if len(possible.Profiles) == 0 && f.Profile != "" {
			possible.Profiles = []string{f.Profile}
		}
		if matchListenerRule(possible, f).state != triNo {
			v.Summary, v.Unknown = VerdictUnknown, true
			v.Reason = "生效规则「" + possible.Name + "」读取不完整：" + item.missing
			break
		}
	}
	return v
}
