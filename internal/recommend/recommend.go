// Package recommend matches saved profiles against the local network
// environment and proposes the ones that fit. It is pure computation: it
// reads no file, no registry, no Wi-Fi API and never writes the system. The
// UI supplies the environment snapshot and the saved preferences.
package recommend

import (
	"crypto/sha256"
	"fmt"
	"net"
	"sort"
	"strings"
	"time"

	"netshift/internal/model"
)

// EnvironmentIdentity is the local environment snapshot matching works on.
// SSID and DNSSuffix are supplied by an injected reader (they are optional
// and empty when unreadable); IPv4, Masks and Gateways come from the cached
// adapter list.
type EnvironmentIdentity struct {
	GUID      string
	SSID      string
	IPv4      []string
	Masks     []string
	Gateways  []string
	DNSSuffix string
}

// Normalized trims and canonicalises the snapshot; blank values are dropped.
func (e EnvironmentIdentity) Normalized() EnvironmentIdentity {
	out := EnvironmentIdentity{
		GUID:      model.NormalizeGUID(e.GUID),
		SSID:      strings.TrimSpace(e.SSID),
		DNSSuffix: strings.ToLower(strings.TrimSpace(e.DNSSuffix)),
	}
	for _, ip := range e.IPv4 {
		if ip = strings.TrimSpace(ip); ip != "" {
			out.IPv4 = append(out.IPv4, ip)
		}
	}
	for _, m := range e.Masks {
		if m = strings.TrimSpace(m); m != "" {
			out.Masks = append(out.Masks, m)
		}
	}
	seenGW := map[string]bool{}
	for _, g := range e.Gateways {
		g = strings.TrimSpace(g)
		if g == "" || seenGW[g] {
			continue
		}
		seenGW[g] = true
		out.Gateways = append(out.Gateways, g)
	}
	sort.Strings(out.Gateways)
	return out
}

// Empty reports whether the snapshot identifies nothing usable.
func (e EnvironmentIdentity) Empty() bool {
	n := e.Normalized()
	return n.GUID == "" && n.SSID == "" && n.DNSSuffix == "" && len(n.IPv4) == 0 && len(n.Gateways) == 0
}

// Subnets returns the sorted distinct IPv4 networks of the snapshot.
func (e EnvironmentIdentity) Subnets() []string {
	n := e.Normalized()
	seen := map[string]bool{}
	var out []string
	for i, ip := range n.IPv4 {
		mask := ""
		if i < len(n.Masks) {
			mask = n.Masks[i]
		}
		netStr := Network(ip, mask)
		if netStr == "" || seen[netStr] {
			continue
		}
		seen[netStr] = true
		out = append(out, netStr)
	}
	sort.Strings(out)
	return out
}

// EnvironmentKey 保留旧记录的匹配格式。新记录使用 StorageKey，避免把
// 可选的本机 Wi-Fi 名称和 DNS 后缀原文拼进设置文件。
func EnvironmentKey(e EnvironmentIdentity) string {
	n := e.Normalized()
	var parts []string
	if n.GUID != "" {
		parts = append(parts, "guid="+n.GUID)
	}
	if n.SSID != "" {
		parts = append(parts, "ssid="+n.SSID)
	}
	if n.DNSSuffix != "" {
		parts = append(parts, "dns="+n.DNSSuffix)
	}
	if subnets := n.Subnets(); len(subnets) > 0 {
		parts = append(parts, "subnet="+strings.Join(subnets, ","))
	}
	if len(n.Gateways) > 0 {
		parts = append(parts, "gw="+strings.Join(n.Gateways, ","))
	}
	return strings.Join(parts, ";")
}

func storageIdentity(e EnvironmentIdentity) EnvironmentIdentity {
	n := e.Normalized()
	digest := func(field, value string) string {
		if value == "" {
			return ""
		}
		return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(field+"\x00"+strings.ToLower(value))))
	}
	n.SSID = digest("ssid", n.SSID)
	n.DNSSuffix = digest("dns", n.DNSSuffix)
	return n
}

// StorageKey 用于用户明确保存的绑定与忽略记录。
func StorageKey(e EnvironmentIdentity) string {
	return EnvironmentKey(storageIdentity(e))
}

// Network returns the IPv4 network address in CIDR form for ip/mask, or ""
// when either value is not a valid IPv4 address/mask.
func Network(ip, mask string) string {
	ip = strings.TrimSpace(ip)
	mask = strings.TrimSpace(mask)
	if model.ValidateIPv4(ip) != nil || model.ValidateMask(mask) != nil {
		return ""
	}
	ip4 := net.ParseIP(ip).To4()
	m4 := net.ParseIP(mask).To4()
	if ip4 == nil || m4 == nil {
		return ""
	}
	prefix := model.MaskPrefix(mask)
	if prefix < 0 {
		return ""
	}
	netIP := make(net.IP, 4)
	for i := 0; i < 4; i++ {
		netIP[i] = ip4[i] & m4[i]
	}
	return fmt.Sprintf("%s/%d", netIP.String(), prefix)
}

// profileSubnets returns the sorted distinct IPv4 networks a static profile
// configures.
func profileSubnets(p model.Profile) []string {
	if p.EffectiveAddressMode() != model.ModeManual {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for i, ip := range p.IPv4 {
		mask := ""
		if i < len(p.Masks) {
			mask = p.Masks[i]
		}
		netStr := Network(ip, mask)
		if netStr == "" || seen[netStr] {
			continue
		}
		seen[netStr] = true
		out = append(out, netStr)
	}
	sort.Strings(out)
	return out
}

// Candidate is one recommended profile with the reasons it matched.
type Candidate struct {
	ProfileName string
	Score       int
	Reasons     []string
	Bound       bool
}

// Result is the recommendation run: candidates sorted by score (highest
// first, then name) and the environment signature they were computed for.
type Result struct {
	Environment EnvironmentIdentity
	Key         string
	Subnets     []string
	Candidates  []Candidate
}

// Compute returns the profiles recommended for env, excluding ignored ones
// and dead bindings. It considers explicit bindings (GUID, SSID, DNS suffix),
// matching address networks and gateways, and the profile's success count and
// most recent use. It never returns a candidate with no matching reason.
func Compute(env EnvironmentIdentity, profiles []model.Profile, prefs model.ProfilePreferences, state model.RecommendationState, now time.Time) Result {
	n := env.Normalized()
	key := EnvironmentKey(n)
	stored := storageIdentity(n)
	storedKey := EnvironmentKey(stored)
	envSubnets := n.Subnets()
	envSubnetSet := map[string]bool{}
	for _, s := range envSubnets {
		envSubnetSet[s] = true
	}
	envGW := map[string]bool{}
	for _, g := range n.Gateways {
		envGW[g] = true
	}
	res := Result{Environment: n, Key: key, Subnets: envSubnets}
	if n.Empty() {
		return res
	}
	seenProfile := map[string]bool{}
	for _, p := range profiles {
		name := strings.TrimSpace(p.Name)
		if name == "" || seenProfile[name] {
			continue
		}
		seenProfile[name] = true
		if state.IsIgnored(name, key) || (key != storedKey && state.IsIgnored(name, storedKey)) {
			continue
		}
		pref := prefs.Pref(name)
		c := Candidate{ProfileName: name}
		bound := false
		totalUse := max(p.Usage, pref.UseCount)

		// Explicit bindings for this profile matching the current signature.
		for _, b := range state.Bindings {
			if strings.TrimSpace(b.ProfileName) != name {
				continue
			}
			// 旧版原文和新版摘要均可匹配，未启用本机读取时两个值均为空。
			ssidMatch := n.SSID != "" && (b.SSID == stored.SSID || strings.EqualFold(b.SSID, n.SSID))
			dnsMatch := n.DNSSuffix != "" && (b.DNSSuffix == stored.DNSSuffix || strings.EqualFold(b.DNSSuffix, n.DNSSuffix))
			if k := strings.TrimSpace(b.EnvironmentKey); k == key || k == storedKey {
				bound = true
				c.Score += 100
				switch {
				case b.GUID != "" && n.GUID != "" && model.NormalizeGUID(b.GUID) == n.GUID:
					c.Reasons = append(c.Reasons, "绑定网卡 GUID "+n.GUID)
				case ssidMatch:
					c.Reasons = append(c.Reasons, "绑定 SSID "+n.SSID)
				case dnsMatch:
					c.Reasons = append(c.Reasons, "绑定 DNS 后缀 "+n.DNSSuffix)
				default:
					c.Reasons = append(c.Reasons, "已绑定当前环境")
				}
				continue
			}
			// A binding may still match by one of its recorded identifiers even
			// when another part of the environment changed (e.g. DHCP lease).
			switch {
			case b.GUID != "" && n.GUID != "" && model.NormalizeGUID(b.GUID) == n.GUID:
				if !hasReason(c.Reasons, "绑定网卡 GUID") {
					c.Score += 40
					c.Reasons = append(c.Reasons, "绑定网卡 GUID "+n.GUID)
				}
			case ssidMatch:
				if !hasReason(c.Reasons, "绑定 SSID") {
					c.Score += 35
					c.Reasons = append(c.Reasons, "绑定 SSID "+n.SSID)
				}
			case dnsMatch:
				if !hasReason(c.Reasons, "绑定 DNS 后缀") {
					c.Score += 20
					c.Reasons = append(c.Reasons, "绑定 DNS 后缀 "+n.DNSSuffix)
				}
			}
		}

		// Address network matches.
		for _, sub := range profileSubnets(p) {
			if envSubnetSet[sub] {
				c.Score += 50
				c.Reasons = append(c.Reasons, "地址网段匹配 "+sub)
				break
			}
		}
		// Gateway matches.
		for _, g := range p.Gateways {
			addr := strings.TrimSpace(g.Addr)
			if addr != "" && envGW[addr] {
				c.Score += 30
				c.Reasons = append(c.Reasons, "网关匹配 "+addr)
				break
			}
		}
		// Success count and recent use. Recent use is the last verified apply
		// recorded in profile_preferences, not the profile's save time: a
		// freshly saved configuration has not been used yet.
		if totalUse > 0 {
			bonus := totalUse * 2
			if bonus > 20 {
				bonus = 20
			}
			c.Score += bonus
			c.Reasons = append(c.Reasons, fmt.Sprintf("成功使用 %d 次", totalUse))
		}
		recent := pref.LastUsedAt
		if !recent.IsZero() && !now.IsZero() {
			age := now.Sub(recent)
			switch {
			case age < 0:
				// Clock skew: treat as recent rather than dropping the hint.
				c.Score += 5
				c.Reasons = append(c.Reasons, "最近使用 "+recent.Format("2006-01-02 15:04"))
			case age <= 7*24*time.Hour:
				c.Score += 10
				c.Reasons = append(c.Reasons, "最近使用 "+recent.Format("2006-01-02 15:04"))
			case age <= 30*24*time.Hour:
				c.Score += 5
				c.Reasons = append(c.Reasons, "最近使用 "+recent.Format("2006-01-02 15:04"))
			}
		}
		if c.Score == 0 || len(c.Reasons) == 0 {
			continue
		}
		c.Bound = bound
		res.Candidates = append(res.Candidates, c)
	}
	sort.SliceStable(res.Candidates, func(i, j int) bool {
		if res.Candidates[i].Score != res.Candidates[j].Score {
			return res.Candidates[i].Score > res.Candidates[j].Score
		}
		return res.Candidates[i].ProfileName < res.Candidates[j].ProfileName
	})
	return res
}

func hasReason(reasons []string, prefix string) bool {
	for _, r := range reasons {
		if strings.HasPrefix(r, prefix) {
			return true
		}
	}
	return false
}

// BindingFor builds the binding record of profile for env at time now, with
// the primary identifiers filled in for display.
func BindingFor(profile string, env EnvironmentIdentity, now time.Time) model.RecommendationBinding {
	n := storageIdentity(env)
	b := model.RecommendationBinding{
		ProfileName:    strings.TrimSpace(profile),
		EnvironmentKey: EnvironmentKey(n),
		GUID:           n.GUID,
		SSID:           n.SSID,
		DNSSuffix:      n.DNSSuffix,
		UpdatedAt:      now,
	}
	if subnets := n.Subnets(); len(subnets) > 0 {
		b.Subnet = strings.Join(subnets, ",")
	}
	if len(n.Gateways) > 0 {
		b.Gateway = strings.Join(n.Gateways, ",")
	}
	return b
}
