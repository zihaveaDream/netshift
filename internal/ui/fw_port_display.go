package ui

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

const (
	portQuietPeriod       = 500 * time.Millisecond
	portPlaceholder       = "—"
	portUnknown           = "权限未知"
	portChecking          = "正在读取防火墙策略…"
	portPartialFailure    = "部分访问权限读取失败"
	portDefaultDeny       = "默认禁止访问"
	portDefaultAllow      = "默认允许访问"
	portRuleDeny          = "禁止外部访问"
	portRuleAllow         = "允许外部访问"
	portAllBlocked        = "禁止全部外部访问"
	portLocalOnly         = "仅本机访问"
	portSpecificIP        = "仅特定 IP 访问"
	portUnconfirmed       = "外部访问权限不明"
	portNotListening      = "此网卡未监听"
	portFirewallOff       = "防火墙已关闭"
	portConditionalAllow  = "部分情况允许访问"
	portConditionalDeny   = "部分情况禁止访问"
	portRestricted        = "访问可能受限"
	portDifferentFamilies = "IPv4 和 IPv6 权限不同"
)

type fwPortDisplay struct {
	quiet           bool
	message, reason string
}

func (a *App) fwPortFeedback(c *ui.Context, display fwPortDisplay) {
	if display.reason == "" {
		ui.Text(c, display.message).FontSize(hintSize).TextColor(colLabel).SingleLine().Grow(1).MinWidth(0)
		return
	}
	status := ui.Text(c, display.message).SingleLine().MinWidth(0).Grow(1).FontSize(hintSize).TextColor(colDanger).Ellipsis("…")
	nsTooltip(c, status, display.reason)
	nsAction(c, "", "查看原因", func() { a.fwDetails("读取失败原因", display.reason) }).Shrink(0)
	nsAction(c, "refresh", "重新读取", a.fwRefresh).Shrink(0)
}

// 计时只针对首次取得端口和可判定的策略。原生入站数据就绪后，
// 后台核实持久规则、标签及后续定时采样均不触发等待提示。
func (s *firewallWorkspace) portDisplay(c *ui.Context, ads []fw.Adapter) fwPortDisplay {
	ts := &s.traffic
	ready := s.policy.HasListenerPolicy()
	// 已确认的接口直接显示。缺少类别的接口等完整范围返回，超时只给一次页脚提示。
	waitingNetworks := ready && s.policy.Version == "" && s.reading && slices.ContainsFunc(ads, func(ad fw.Adapter) bool {
		return len(ad.Profiles) == 0 && ad.Problem == "" && slices.ContainsFunc(ts.ports, func(g trafficPortGroup) bool {
			bound, _ := trafficGroupBoundOnAdapter(g, ad)
			return bound
		})
	})
	waiting := (s.reading && (!ready || waitingNetworks) && s.policyErr == "") || (ts.portsLoading && ts.portsAt.IsZero() && ts.portsErr == "")
	if !waiting {
		ts.portDeadline = time.Time{}
	} else if ts.portDeadline.IsZero() {
		ts.portDeadline = c.Now().Add(portQuietPeriod)
	}
	var issues []string
	if msg := s.portPolicyProblem(); msg != "" {
		issues = append(issues, msg)
	} else if s.policy.Version != "" {
		// 只在页脚汇总一次。具体受影响的进程、地址和端口由入站索引逐项判断。
		for _, r := range s.policy.ActiveRules {
			if r.Direction == fw.Outbound || !r.Enabled && !slices.Contains(r.Missing, "Enabled") || len(r.Missing) == 0 {
				continue
			}
			issues = append(issues, "生效规则「"+firstNonEmptyUI(r.Name, r.ID.Name)+"」读取不完整："+strings.Join(r.Missing, "、"))
			break
		}
	}
	if ts.portsErr != "" {
		issues = append(issues, "IP Helper 套接字读取失败："+ts.portsErr)
	}
	if len(ts.portsMissing) > 0 {
		issues = append(issues, "缺少："+strings.Join(ts.portsMissing, "、")+"。已暂停依赖这些数据的写入。")
	}
	for _, ad := range ads {
		if problem := s.portNetworkProblem(ad); problem != "" {
			issues = append(issues, fwAdapterDisplayName(ad, ads)+"："+problem)
		}
	}
	if len(issues) > 0 {
		msg := portPartialFailure
		if ts.portsErr != "" && ts.portsAt.IsZero() {
			msg = "端口信息读取失败"
		} else if ts.portsErr != "" && len(ts.portsMissing) == 0 {
			msg = "端口数据已过期（上次成功 " + trafficShortTime(ts.portsAt) + "）"
		}
		return fwPortDisplay{message: msg, reason: strings.Join(issues, "\n")}
	}
	if waiting {
		if left := ts.portDeadline.Sub(c.Now()); left > 0 {
			c.After(left)
			return fwPortDisplay{quiet: !waitingNetworks}
		}
		return fwPortDisplay{message: portChecking}
	}
	return fwPortDisplay{}
}

func (s *firewallWorkspace) portNetworkProblem(ad fw.Adapter) string {
	if len(ad.Profiles) == 0 && s.policy.Version == "" && s.policy.HasListenerPolicy() && portPersistentGap(s.policyErr) {
		return "未能读取网卡的完整网络适用范围：" + s.policyErr
	}
	_, problem := s.policy.ListenerNetworkStatus(ad)
	return problem
}

func (s *firewallWorkspace) portPolicyProblem() string {
	if s.traffic.adaptersErr != "" {
		return "网卡信息读取失败：" + s.traffic.adaptersErr
	}
	if s.policyErr != "" {
		if s.policy.Version == "" && s.policy.HasListenerPolicy() && portPersistentGap(s.policyErr) {
			return ""
		}
		return "防火墙策略读取失败：" + s.policyErr
	}
	if s.policy.Version != "" {
		if s.policy.ActiveRules == nil {
			return "未能读取 Windows 生效规则"
		}
		if gap := portGlobalGap(s.policy); gap != "" {
			return "策略读取不完整：" + gap
		}
	}
	return ""
}

func portGlobalGap(p fw.Policy) string {
	for _, gap := range p.Missing {
		if guid, ok := strings.CutPrefix(gap, "网络类型读取失败："); ok && guid != "" &&
			slices.ContainsFunc(p.Adapters, func(ad fw.Adapter) bool { return ad.GUID == guid && ad.Problem == "网络类型读取失败" }) {
			continue
		}
		if !portPersistentGap(gap) && !portLocalizedFilterGap(gap, p.ActiveRules) {
			return gap
		}
	}
	return ""
}

// 通用分析器会将策略级缺失应用到所有端口。只在端口只读副本中排除已明确
// 归属持久目录或各生效规则的故障。保留规则上的缺项和编辑、写入所用的完整策略。
func portListenerIndex(p fw.Policy) *fw.ListenerIndex {
	if p.Version != "" && p.ActiveRules != nil && len(p.Missing) > 0 && portGlobalGap(p) == "" {
		p.Missing = nil
	}
	return fw.NewListenerIndex(p)
}

// 只接受原生读取器明确标识的单一存储区；混合故障和未分类错误保持失败。
func portPersistentGap(gap string) bool {
	gap = strings.TrimSpace(gap)
	return (strings.HasPrefix(gap, "PersistentStore ") || strings.HasPrefix(gap, "PersistentStore:") ||
		strings.HasPrefix(gap, "PersistentStore：")) && !strings.Contains(gap, "ActiveStore") && !strings.ContainsAny(gap, "；\n")
}

func portLocalizedFilterGap(gap string, active []fw.Rule) bool {
	field, ok := strings.CutPrefix(gap, "ActiveStore ")
	if !ok {
		return false
	}
	field, _, ok = strings.Cut(field, " 筛选器读取失败：")
	if !ok || field == "" || len(active) == 0 {
		return false
	}
	for _, r := range active {
		if !slices.Contains(r.Missing, "Filter:"+field) {
			return false
		}
	}
	return true
}

// 写入前仍按原始网卡状态拦截明确排除的接口。
func portAdapterProblem(ad fw.Adapter, p fw.Policy) string {
	if ad.Problem != "" {
		return ad.Problem
	}
	_, problem := p.ListenerNetworkStatus(ad)
	return problem
}
