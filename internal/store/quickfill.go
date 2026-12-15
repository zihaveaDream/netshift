package store

import (
	"net"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"netshift/internal/model"
)

// SettingsQuickFill is the optional quick_fill namespace of settings.json.
// It stores custom and recently used DNS / mask quick fills; every other
// top-level field of settings.json is preserved by saveSettingsNamespace.
const SettingsQuickFill = "quick_fill"

// Bounds for the quick fill lists. Custom entries are kept until removed;
// recent entries keep only the newest few uses.
const (
	QuickFillMaxCustom     = 8
	QuickFillMaxRecent     = 6
	QuickFillMaxDNSServers = 4
	QuickFillMaxNameLen    = 20
)

var quickFillKeys = []string{"custom_dns", "custom_masks", "recent_dns", "recent_masks", "dns_names", "mask_names"}

// QuickFillPrefs is the quick_fill section of settings.json. DNS entries are
// canonical comma-separated IPv4 lists (one or more servers); mask entries are
// canonical dotted masks. DNSNames/MaskNames map canonical entries to optional
// user-defined display names; empty names mean the default label is used.
type QuickFillPrefs struct {
	CustomDNS   []string          `json:"custom_dns,omitempty"`
	CustomMasks []string          `json:"custom_masks,omitempty"`
	RecentDNS   []string          `json:"recent_dns,omitempty"`
	RecentMasks []string          `json:"recent_masks,omitempty"`
	DNSNames    map[string]string `json:"dns_names,omitempty"`
	MaskNames   map[string]string `json:"mask_names,omitempty"`
}

// Clone returns a deep copy of the preferences.
func (p QuickFillPrefs) Clone() QuickFillPrefs {
	out := QuickFillPrefs{
		CustomDNS:   append([]string(nil), p.CustomDNS...),
		CustomMasks: append([]string(nil), p.CustomMasks...),
		RecentDNS:   append([]string(nil), p.RecentDNS...),
		RecentMasks: append([]string(nil), p.RecentMasks...),
	}
	if p.DNSNames != nil {
		out.DNSNames = make(map[string]string, len(p.DNSNames))
		for k, v := range p.DNSNames {
			out.DNSNames[k] = v
		}
	}
	if p.MaskNames != nil {
		out.MaskNames = make(map[string]string, len(p.MaskNames))
		for k, v := range p.MaskNames {
			out.MaskNames[k] = v
		}
	}
	return out
}

// NormalizeQuickFillMask validates a dotted mask or a /prefix (or bare prefix
// number) and returns the canonical dotted mask.
func NormalizeQuickFillMask(s string) (string, bool) {
	v := strings.TrimSpace(s)
	if v == "" {
		return "", false
	}
	if strings.HasPrefix(v, "/") {
		n, err := strconv.Atoi(strings.TrimPrefix(v, "/"))
		if err != nil || n < 0 || n > 32 {
			return "", false
		}
		return model.PrefixMask(n), true
	}
	if n, err := strconv.Atoi(v); err == nil {
		if n < 0 || n > 32 {
			return "", false
		}
		return model.PrefixMask(n), true
	}
	if model.ValidateMask(v) != nil {
		return "", false
	}
	return v, true
}

// NormalizeQuickFillDNS validates one DNS entry (one or more IPv4 servers
// separated by commas/spaces) and returns its canonical comma-separated form
// with duplicates removed.
func NormalizeQuickFillDNS(s string) (string, bool) {
	fields := strings.FieldsFunc(strings.TrimSpace(s), func(r rune) bool {
		return r == ',' || r == ';' || r == '|' || r == ' ' || r == '\t' || r == '、'
	})
	if len(fields) == 0 {
		return "", false
	}
	var servers []string
	seen := map[string]bool{}
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		ip := net.ParseIP(f)
		if ip == nil || ip.To4() == nil {
			return "", false
		}
		canon := ip.To4().String()
		if seen[canon] {
			continue
		}
		seen[canon] = true
		servers = append(servers, canon)
		if len(servers) > QuickFillMaxDNSServers {
			return "", false
		}
	}
	if len(servers) == 0 {
		return "", false
	}
	return strings.Join(servers, ","), true
}

func addUniqueBounded(list []string, value string, max int) []string {
	out := make([]string, 0, len(list)+1)
	out = append(out, value)
	for _, v := range list {
		if v == value {
			continue
		}
		out = append(out, v)
		if len(out) >= max {
			break
		}
	}
	if len(out) > max {
		out = out[:max]
	}
	return out
}

func normalizeQuickFillList(list []string, max int, normalize func(string) (string, bool)) []string {
	var out []string
	seen := map[string]bool{}
	for _, raw := range list {
		v, ok := normalize(raw)
		if !ok || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
		if len(out) >= max {
			break
		}
	}
	return out
}

// NormalizeQuickFillName trims a display name and enforces the length bound.
// Empty input is rejected; callers treat "no custom name" separately.
func NormalizeQuickFillName(s string) (string, bool) {
	v := strings.TrimSpace(s)
	if v == "" || strings.ContainsAny(v, "\r\n\t\x00") {
		return "", false
	}
	if utf8.RuneCountInString(v) > QuickFillMaxNameLen {
		return "", false
	}
	return v, true
}

func normalizeQuickFillNames(in map[string]string, normalize func(string) (string, bool)) map[string]string {
	if len(in) == 0 {
		return nil
	}
	// 先排序键，确保重复的规范化键在加载时得到稳定结果。
	keys := make([]string, 0, len(in))
	for key := range in {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := map[string]string{}
	for _, rawKey := range keys {
		key, ok := normalize(rawKey)
		if !ok {
			continue
		}
		if _, exists := out[key]; exists {
			continue
		}
		name, ok := NormalizeQuickFillName(in[rawKey])
		if !ok {
			continue
		}
		out[key] = name
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// Normalize validates, canonicalizes, deduplicates and bounds every list in
// place.
func (p *QuickFillPrefs) Normalize() {
	p.CustomDNS = normalizeQuickFillList(p.CustomDNS, QuickFillMaxCustom, NormalizeQuickFillDNS)
	p.CustomMasks = normalizeQuickFillList(p.CustomMasks, QuickFillMaxCustom, NormalizeQuickFillMask)
	p.RecentDNS = normalizeQuickFillList(p.RecentDNS, QuickFillMaxRecent, NormalizeQuickFillDNS)
	p.RecentMasks = normalizeQuickFillList(p.RecentMasks, QuickFillMaxRecent, NormalizeQuickFillMask)
	p.DNSNames = normalizeQuickFillNames(p.DNSNames, NormalizeQuickFillDNS)
	p.MaskNames = normalizeQuickFillNames(p.MaskNames, NormalizeQuickFillMask)
}

// LoadQuickFill reads the quick_fill namespace of settings.json. A missing or
// empty file yields empty preferences; damaged files and namespaces are
// backed up and verified by loadSettingsNamespace before reporting the error.
func (s *Store) LoadQuickFill() (QuickFillPrefs, error) {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	var prefs QuickFillPrefs
	found, err := s.loadSettingsNamespace(SettingsQuickFill, &prefs)
	if err != nil {
		return QuickFillPrefs{}, err
	}
	if found {
		prefs.Normalize()
	}
	return prefs, nil
}

// SaveQuickFill writes only the quick_fill namespace of settings.json through
// the shared namespace writer (settingsMu protected, atomic, verified and
// preserving every other field and unknown inner key).
func (s *Store) SaveQuickFill(prefs QuickFillPrefs) error {
	prefs = prefs.Clone()
	prefs.Normalize()
	return s.saveSettingsNamespace(SettingsQuickFill, quickFillKeys, prefs)
}
