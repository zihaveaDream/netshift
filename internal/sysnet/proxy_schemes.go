package sysnet

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// ProxyScheme is one locally saved proxy configuration. It stores only
// configuration text (no credentials, PAC is never downloaded/executed) and
// its usage statistics for the recent list.
type ProxyScheme struct {
	Name       string     `json:"name"`
	Enabled    bool       `json:"enabled,omitempty"`
	Server     string     `json:"server,omitempty"`
	Override   string     `json:"override,omitempty"`
	PAC        string     `json:"pac,omitempty"`
	Scope      ProxyScope `json:"scope,omitempty"`
	UpdatedAt  time.Time  `json:"updated_at,omitempty"`
	LastUsedAt time.Time  `json:"last_used_at,omitempty"`
	UseCount   int        `json:"use_count,omitempty"`
}

// Config returns the scheme as a draft proxy config.
func (s ProxyScheme) Config() ProxyConfig {
	return ProxyConfig{
		Enabled: s.Enabled, Server: s.Server, Override: s.Override, PAC: s.PAC,
		Scope: NormalizeProxyScope(s.Scope),
	}
}

// Normalize trims and validates the scheme. It returns an error for an
// invalid name/config (credential-bearing fields included).
func (s *ProxyScheme) Normalize() error {
	s.Name = strings.TrimSpace(s.Name)
	if s.Name == "" {
		return fmt.Errorf("代理方案名不能为空")
	}
	if strings.ContainsAny(s.Name, "\r\n\t") {
		return fmt.Errorf("代理方案名不能包含换行或制表符")
	}
	ep := NormalizeEndpoint(ProxyEndpoint{Enabled: s.Enabled, Server: s.Server, Override: s.Override, PAC: s.PAC})
	s.Enabled, s.Server, s.Override, s.PAC = ep.Enabled, ep.Server, ep.Override, ep.PAC
	s.Scope = NormalizeProxyScope(s.Scope)
	if err := ValidateProxyConfig(s.Config()); err != nil {
		return err
	}
	if s.UseCount < 0 {
		s.UseCount = 0
	}
	return nil
}

// ProxyPreferences is the proxy_preferences namespace of settings.json:
// local schemes, recent-use order and the last account-bound original
// snapshot.
type ProxyPreferences struct {
	Schemes  []ProxyScheme  `json:"schemes,omitempty"`
	Recent   []string       `json:"recent,omitempty"`
	Original *SavedOriginal `json:"original,omitempty"`
}

// Normalize cleans the schemes, removes duplicates/invalid credential-bearing
// entries, keeps recent names pointing at existing schemes and normalises
// the saved original snapshot.
func (p *ProxyPreferences) Normalize() {
	seen := map[string]bool{}
	var schemes []ProxyScheme
	for _, s := range p.Schemes {
		if err := s.Normalize(); err != nil {
			continue
		}
		key := strings.ToLower(s.Name)
		if seen[key] {
			continue
		}
		seen[key] = true
		schemes = append(schemes, s)
	}
	p.Schemes = schemes
	seenRecent := map[string]bool{}
	var recent []string
	for _, name := range p.Recent {
		name = strings.TrimSpace(name)
		if name == "" || seenRecent[strings.ToLower(name)] {
			continue
		}
		if p.find(name) < 0 {
			continue
		}
		seenRecent[strings.ToLower(name)] = true
		recent = append(recent, name)
		if len(recent) >= 10 {
			break
		}
	}
	p.Recent = recent
	if p.Original != nil {
		o := *p.Original
		o.Scope = NormalizeProxyScope(o.Scope)
		o.WinINet = NormalizeEndpoint(o.WinINet)
		o.WinHTTP = normalizeWinHTTPEndpoint(o.WinHTTP)
		if ContainsProxyCredentials(o.WinINet.Server) || ContainsProxyCredentials(o.WinINet.PAC) ||
			ContainsProxyCredentials(o.WinHTTP.Server) || ContainsProxyCredentials(o.WinHTTP.PAC) {
			// Never persist credential-bearing original values.
			p.Original = nil
		} else {
			p.Original = &o
		}
	}
}

// Clone returns a deep copy.
func (p ProxyPreferences) Clone() ProxyPreferences {
	out := ProxyPreferences{
		Schemes: append([]ProxyScheme(nil), p.Schemes...),
		Recent:  append([]string(nil), p.Recent...),
	}
	if p.Original != nil {
		o := *p.Original
		out.Original = &o
	}
	return out
}

func (p ProxyPreferences) find(name string) int {
	name = strings.TrimSpace(name)
	for i := range p.Schemes {
		if strings.EqualFold(strings.TrimSpace(p.Schemes[i].Name), name) {
			return i
		}
	}
	return -1
}

// Find returns the named scheme and true, or false.
func (p ProxyPreferences) Find(name string) (ProxyScheme, bool) {
	if i := p.find(name); i >= 0 {
		return p.Schemes[i], true
	}
	return ProxyScheme{}, false
}

// Upsert adds or replaces a scheme by name (case-insensitive), keeping its
// existing usage statistics when replacing. It validates first and never
// stores credential-bearing fields.
func (p *ProxyPreferences) Upsert(s ProxyScheme, now time.Time) error {
	if err := s.Normalize(); err != nil {
		return err
	}
	if i := p.find(s.Name); i >= 0 {
		s.Name = p.Schemes[i].Name
		s.UseCount = p.Schemes[i].UseCount
		s.LastUsedAt = p.Schemes[i].LastUsedAt
		p.Schemes[i] = s
		p.Recent = putRecentFront(p.Recent, s.Name)
		return nil
	}
	s.UpdatedAt = now
	p.Schemes = append(p.Schemes, s)
	return nil
}

// Delete removes a scheme and its recent entry.
func (p *ProxyPreferences) Delete(name string) bool {
	i := p.find(name)
	if i < 0 {
		return false
	}
	removed := p.Schemes[i].Name
	p.Schemes = append(p.Schemes[:i], p.Schemes[i+1:]...)
	var kept []string
	for _, r := range p.Recent {
		if !strings.EqualFold(strings.TrimSpace(r), strings.TrimSpace(removed)) {
			kept = append(kept, r)
		}
	}
	p.Recent = kept
	return true
}

// MarkUsed records one successful use: increments the count, sets the last
// used time and moves the name to the front of the recent list.
func (p *ProxyPreferences) MarkUsed(name string, now time.Time) bool {
	i := p.find(name)
	if i < 0 {
		return false
	}
	p.Schemes[i].UseCount++
	p.Schemes[i].LastUsedAt = now
	p.Recent = putRecentFront(p.Recent, p.Schemes[i].Name)
	return true
}

func putRecentFront(recent []string, name string) []string {
	out := []string{name}
	for _, r := range recent {
		if strings.EqualFold(strings.TrimSpace(r), strings.TrimSpace(name)) {
			continue
		}
		out = append(out, r)
	}
	if len(out) > 10 {
		out = out[:10]
	}
	return out
}

// OrderedSchemes returns the schemes in display order: recent list first in
// recent order, then the remaining schemes sorted by last used time and name.
// When no recent history exists the original order is kept.
func (p ProxyPreferences) OrderedSchemes() []ProxyScheme {
	if len(p.Recent) == 0 {
		out := append([]ProxyScheme(nil), p.Schemes...)
		sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
		return out
	}
	var out []ProxyScheme
	used := map[string]bool{}
	for _, name := range p.Recent {
		if s, ok := p.Find(name); ok {
			out = append(out, s)
			used[strings.ToLower(s.Name)] = true
		}
	}
	var rest []ProxyScheme
	for _, s := range p.Schemes {
		if !used[strings.ToLower(s.Name)] {
			rest = append(rest, s)
		}
	}
	sort.SliceStable(rest, func(i, j int) bool {
		if !rest[i].LastUsedAt.Equal(rest[j].LastUsedAt) {
			return rest[i].LastUsedAt.After(rest[j].LastUsedAt)
		}
		return rest[i].Name < rest[j].Name
	})
	return append(out, rest...)
}
