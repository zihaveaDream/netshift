package store

import (
	"fmt"
	"strconv"
	"strings"

	"netshift/internal/subnet"
)

// SettingsSubnetTool is the optional subnet_tool namespace of settings.json.
// It stores the subnet calculator's recent records; every other top-level
// field is preserved by saveSettingsNamespace.
const SettingsSubnetTool = "subnet_tool"

// SubnetMaxRecent bounds the recent record list.
const SubnetMaxRecent = 12

var subnetToolKeys = []string{"recent"}

// SubnetRecent is one remembered subnet calculator operation.
type SubnetRecent struct {
	Kind    string `json:"kind"`
	IP      string `json:"ip,omitempty"`
	Prefix  int    `json:"prefix,omitempty"`
	Extra   string `json:"extra,omitempty"`
	Summary string `json:"summary,omitempty"`
}

// SubnetPrefs is the subnet_tool namespace of settings.json.
type SubnetPrefs struct {
	Recent []SubnetRecent `json:"recent,omitempty"`
}

// Clone returns a deep copy.
func (p SubnetPrefs) Clone() SubnetPrefs {
	return SubnetPrefs{Recent: append([]SubnetRecent(nil), p.Recent...)}
}

func trimSubnetText(s string, max int) string {
	s = strings.TrimSpace(s)
	if max > 0 && len([]rune(s)) > max {
		r := []rune(s)
		s = string(r[:max])
	}
	return s
}

// Normalize validates, canonicalizes, deduplicates and bounds the records in
// place. Invalid entries are dropped rather than written back.
func (p *SubnetPrefs) Normalize() {
	var out []SubnetRecent
	seen := map[string]bool{}
	for _, rec := range p.Recent {
		rec.Kind = strings.ToLower(strings.TrimSpace(rec.Kind))
		rec.Summary = trimSubnetText(rec.Summary, 240)
		rec.Extra = strings.TrimSpace(rec.Extra)
		switch rec.Kind {
		case "calc":
			v, err := subnet.ParseIPv4(rec.IP)
			if err != nil || rec.Prefix < 0 || rec.Prefix > 32 {
				continue
			}
			rec.IP = subnet.FormatIPv4(v)
		case "range":
			start, err := subnet.ParseIPv4(rec.IP)
			if err != nil {
				continue
			}
			end, err := subnet.ParseIPv4(rec.Extra)
			if err != nil || start > end {
				continue
			}
			rec.IP = subnet.FormatIPv4(start)
			rec.Extra = subnet.FormatIPv4(end)
		case "split":
			v, err := subnet.ParseIPv4(rec.IP)
			if err != nil || rec.Prefix < 0 || rec.Prefix > 32 {
				continue
			}
			target, err := strconv.Atoi(rec.Extra)
			if err != nil || target < rec.Prefix || target > 32 {
				continue
			}
			rec.IP = subnet.FormatIPv4(v)
			rec.Extra = strconv.Itoa(target)
		case "relation":
			a, err := subnet.ParseTarget(rec.IP)
			if err != nil {
				continue
			}
			b, err := subnet.ParseTarget(rec.Extra)
			if err != nil {
				continue
			}
			rec.IP = fmt.Sprintf("%s/%d", a.Network, a.Prefix)
			rec.Extra = fmt.Sprintf("%s/%d", b.Network, b.Prefix)
		default:
			continue
		}
		key := fmt.Sprintf("%s|%s|%d|%s", rec.Kind, rec.IP, rec.Prefix, rec.Extra)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, rec)
		if len(out) >= SubnetMaxRecent {
			break
		}
	}
	p.Recent = out
}

// LoadSubnetPrefs reads the subnet_tool namespace from settings.json. A
// missing or empty file yields empty preferences; damaged files and
// namespaces are backed up and verified by loadSettingsNamespace first.
func (s *Store) LoadSubnetPrefs() (SubnetPrefs, error) {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	var prefs SubnetPrefs
	found, err := s.loadSettingsNamespace(SettingsSubnetTool, &prefs)
	if err != nil {
		return SubnetPrefs{}, err
	}
	if found {
		prefs.Normalize()
	}
	return prefs, nil
}

// SaveSubnetPrefs writes only the subnet_tool namespace through the shared
// namespace writer (settingsMu locked, atomic and verified, preserving every
// other field and unknown inner key).
func (s *Store) SaveSubnetPrefs(prefs SubnetPrefs) error {
	prefs = prefs.Clone()
	prefs.Normalize()
	return s.saveSettingsNamespace(SettingsSubnetTool, subnetToolKeys, prefs)
}
