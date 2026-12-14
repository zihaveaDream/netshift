package ui

import (
	"strings"

	"netshift/internal/model"
	"netshift/internal/routing"
)

// targetFromIPMask normalizes an address/mask pair into a destination network
// with host bits cleared, or reports false when either is invalid.
func targetFromIPMask(ip, mask string) (routing.Target, bool) {
	ip = strings.TrimSpace(ip)
	mask = strings.TrimSpace(mask)
	if ip == "" || mask == "" {
		return routing.Target{}, false
	}
	prefix := model.MaskPrefix(mask)
	if prefix < 0 {
		return routing.Target{}, false
	}
	t, err := routing.ParseTarget(ip+"/"+itoaPrefix(prefix), "")
	if err != nil {
		return routing.Target{}, false
	}
	return t, true
}

func itoaPrefix(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func appendUniqueTarget(list []routing.Target, t routing.Target) []routing.Target {
	for _, x := range list {
		if x.Key() == t.Key() {
			return list
		}
	}
	return append(list, t)
}

func toggleRouteWizardTarget(list []routing.Target, t routing.Target) []routing.Target {
	for i, x := range list {
		if x.Key() == t.Key() {
			return append(list[:i], list[i+1:]...)
		}
	}
	return append(list, t)
}

func hasRouteWizardTarget(list []routing.Target, t routing.Target) bool {
	for _, x := range list {
		if x.Key() == t.Key() {
			return true
		}
	}
	return false
}

// savedRouteNetworks lists destination networks from the saved presets'
// manual addresses, normalized and deduplicated in profile order.
func savedRouteNetworks(profiles []model.Profile) []routing.Target {
	var out []routing.Target
	for _, p := range profiles {
		if p.EffectiveAddressMode() == model.ModeAuto {
			continue
		}
		for i, ip := range p.IPv4 {
			if i >= len(p.Masks) {
				break
			}
			if t, ok := targetFromIPMask(ip, p.Masks[i]); ok {
				out = appendUniqueTarget(out, t)
			}
		}
	}
	return out
}

// historyRouteNetworks lists destination networks from the DHCP lease history
// and the configuration snapshot histories (target, before and after states),
// normalized and deduplicated.
func historyRouteNetworks(leases []model.DHCPHistoryEntry, histories []*model.AdapterHistory) []routing.Target {
	var out []routing.Target
	addState := func(st model.ConfigState) {
		for i, ip := range st.IPv4 {
			if i >= len(st.Masks) {
				break
			}
			if t, ok := targetFromIPMask(ip, st.Masks[i]); ok {
				out = appendUniqueTarget(out, t)
			}
		}
	}
	for _, e := range leases {
		if t, ok := targetFromIPMask(e.IP, e.Mask); ok {
			out = appendUniqueTarget(out, t)
		}
	}
	for _, h := range histories {
		if h == nil {
			continue
		}
		for _, s := range h.Entries {
			if s == nil {
				continue
			}
			addState(s.Before)
			if s.Target != nil {
				addState(*s.Target)
			}
			if s.After != nil {
				addState(*s.After)
			}
		}
	}
	return out
}

// routeNetsFromTargets converts selected targets to the persisted shape.
func routeNetsFromTargets(list []routing.Target) []model.RouteNet {
	out := make([]model.RouteNet, 0, len(list))
	for _, t := range list {
		out = append(out, model.RouteNet{Net: strings.TrimSpace(t.Net), Mask: strings.TrimSpace(t.Mask)})
	}
	return out
}

// targetsFromRouteNets normalizes persisted networks back into targets.
func targetsFromRouteNets(nets []model.RouteNet) []routing.Target {
	var out []routing.Target
	for _, n := range nets {
		t, err := routing.ParseTarget(strings.TrimSpace(n.Net), strings.TrimSpace(n.Mask))
		if err != nil {
			continue
		}
		out = appendUniqueTarget(out, t)
	}
	return out
}

// comboSummary is the one-line description of a saved wizard combination.
func comboSummary(c model.RouteWizardCombo) string {
	parts := []string{}
	if len(c.Networks) > 0 {
		nets := make([]string, 0, len(c.Networks))
		for _, n := range c.Networks {
			prefix := model.MaskPrefix(n.Mask)
			if prefix >= 0 {
				nets = append(nets, n.Net+"/"+itoaPrefix(prefix))
			} else {
				nets = append(nets, n.Net+" ("+n.Mask+")")
			}
		}
		parts = append(parts, strings.Join(nets, "、"))
	}
	if c.Gateway != "" {
		parts = append(parts, "网关 "+c.Gateway)
	}
	if c.RemoveDefault {
		parts = append(parts, "删除业务卡默认出口")
	} else {
		parts = append(parts, "保留默认出口")
	}
	return strings.Join(parts, "；")
}
