package model

import (
	"strings"
	"time"
)

// SettingsVersion is the layout version of settings.json. A file from a newer
// version is not read, and is backed up before anything overwrites it.
const SettingsVersion = 1

// RouteNet is one destination network of a saved split-routing combination.
type RouteNet struct {
	Net  string `json:"net"`
	Mask string `json:"mask"`
}

// RouteWizardCombo is a named split-routing combination saved from the wizard:
// the two adapter roles, the destination networks, the next-hop gateway and
// whether the user explicitly chose to remove the business adapter's default
// route. Adapters are kept by GUID so a rename does not change the target,
// and a GUID that no longer exists is not silently matched by name.
type RouteWizardCombo struct {
	Name          string     `json:"name"`
	InternetGUID  string     `json:"internet_guid,omitempty"`
	BusinessGUID  string     `json:"business_guid,omitempty"`
	Networks      []RouteNet `json:"networks,omitempty"`
	Gateway       string     `json:"gateway,omitempty"`
	RemoveDefault bool       `json:"remove_default,omitempty"`
	UpdatedAt     time.Time  `json:"updated_at,omitempty"`
}

// Clone copies a combination and its networks.
func (c RouteWizardCombo) Clone() RouteWizardCombo {
	out := c
	out.Networks = append([]RouteNet(nil), c.Networks...)
	return out
}

// Settings is the optional local preferences file (settings.json). Every
// field is optional and unknown keys are ignored, so an older file without
// the new fields still reads, and a file written by a newer version is only
// replaced after an independent verified backup.
type Settings struct {
	Version           int                `json:"version,omitempty"`
	FavoriteAdapters  []string           `json:"favorite_adapters,omitempty"` // adapter GUIDs, upper-case, deduplicated
	RouteWizardCombos []RouteWizardCombo `json:"route_wizard_combos,omitempty"`
}

// NormalizeGUID is the identity key of an adapter GUID: trimmed and upper
// case, so two spellings of the same GUID find the same favorite. Blank GUIDs
// stay blank and are never stored.
func NormalizeGUID(guid string) string { return strings.ToUpper(strings.TrimSpace(guid)) }

// Normalize trims and deduplicates the settings in place, drops blank GUIDs
// and blank combo names, and fills the version when a file from before the
// field existed left it empty.
func (s *Settings) Normalize() {
	if s.Version <= 0 {
		s.Version = SettingsVersion
	}
	seen := map[string]bool{}
	var favs []string
	for _, g := range s.FavoriteAdapters {
		key := NormalizeGUID(g)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		favs = append(favs, key)
	}
	s.FavoriteAdapters = favs
	comboSeen := map[string]bool{}
	var combos []RouteWizardCombo
	for _, c := range s.RouteWizardCombos {
		c.Name = strings.TrimSpace(c.Name)
		if c.Name == "" || comboSeen[c.Name] {
			continue
		}
		comboSeen[c.Name] = true
		c.InternetGUID = NormalizeGUID(c.InternetGUID)
		c.BusinessGUID = NormalizeGUID(c.BusinessGUID)
		c.Gateway = strings.TrimSpace(c.Gateway)
		netSeen := map[string]bool{}
		var nets []RouteNet
		for _, n := range c.Networks {
			n.Net = strings.TrimSpace(n.Net)
			n.Mask = strings.TrimSpace(n.Mask)
			if n.Net == "" || n.Mask == "" {
				continue
			}
			key := n.Net + "/" + n.Mask
			if netSeen[key] {
				continue
			}
			netSeen[key] = true
			nets = append(nets, n)
		}
		c.Networks = nets
		combos = append(combos, c)
	}
	s.RouteWizardCombos = combos
}

// Clone returns a deep copy.
func (s Settings) Clone() Settings {
	out := s
	out.FavoriteAdapters = append([]string(nil), s.FavoriteAdapters...)
	out.RouteWizardCombos = make([]RouteWizardCombo, 0, len(s.RouteWizardCombos))
	for _, c := range s.RouteWizardCombos {
		out.RouteWizardCombos = append(out.RouteWizardCombos, c.Clone())
	}
	return out
}

// IsFavorite reports whether the adapter GUID is a favorite. The comparison
// is by normalized GUID, never by adapter name.
func (s Settings) IsFavorite(guid string) bool {
	key := NormalizeGUID(guid)
	if key == "" {
		return false
	}
	for _, g := range s.FavoriteAdapters {
		if NormalizeGUID(g) == key {
			return true
		}
	}
	return false
}

// SetFavorite adds or removes guid and returns whether the settings changed.
// A blank GUID changes nothing.
func (s *Settings) SetFavorite(guid string, on bool) bool {
	key := NormalizeGUID(guid)
	if key == "" {
		return false
	}
	has := s.IsFavorite(key)
	if has == on {
		return false
	}
	if on {
		s.FavoriteAdapters = append(s.FavoriteAdapters, key)
	} else {
		var kept []string
		for _, g := range s.FavoriteAdapters {
			if NormalizeGUID(g) != key {
				kept = append(kept, NormalizeGUID(g))
			}
		}
		s.FavoriteAdapters = kept
	}
	return true
}

// FindCombo returns the index of the named combination, or -1.
func (s Settings) FindCombo(name string) int {
	name = strings.TrimSpace(name)
	for i, c := range s.RouteWizardCombos {
		if c.Name == name {
			return i
		}
	}
	return -1
}

// UpsertCombo adds c or replaces the combination with the same name, keeping
// its position.
func (s *Settings) UpsertCombo(c RouteWizardCombo) {
	if i := s.FindCombo(c.Name); i >= 0 {
		s.RouteWizardCombos[i] = c.Clone()
		return
	}
	s.RouteWizardCombos = append(s.RouteWizardCombos, c.Clone())
}
