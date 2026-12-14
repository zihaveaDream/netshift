package model

import (
	"sort"
	"strings"
	"time"
)

// ProfileSortMode names how the presets list orders profiles.
const (
	ProfileSortDefault  = ""
	ProfileSortCustom   = "custom"
	ProfileSortName     = "name"
	ProfileSortLocation = "location"
	ProfileSortRecent   = "recent"
	ProfileSortUsage    = "usage"
)

// ProfileColorTag is the colour label shown beside a profile in the list.
const (
	ProfileColorNone   = ""
	ProfileColorRed    = "red"
	ProfileColorOrange = "orange"
	ProfileColorYellow = "yellow"
	ProfileColorGreen  = "green"
	ProfileColorBlue   = "blue"
	ProfileColorPurple = "purple"
)

// ProfilePreference is the per-profile preference stored in settings.json
// under the profile_preferences namespace, keyed by profile name. It is kept
// apart from ip.dat so older builds still read the profile file and adding a
// field never rewrites the saved configurations.
type ProfilePreference struct {
	Favorite   bool      `json:"favorite,omitempty"`
	Pinned     bool      `json:"pinned,omitempty"`
	Note       string    `json:"note,omitempty"`
	ColorTag   string    `json:"color_tag,omitempty"`
	Order      int       `json:"order,omitempty"`
	LastUsedAt time.Time `json:"last_used_at,omitempty"`
	UseCount   int       `json:"use_count,omitempty"`
}

// Normalize trims the text and drops a colour tag the UI does not know.
func (p *ProfilePreference) Normalize() {
	p.Note = strings.TrimSpace(p.Note)
	p.ColorTag = NormalizeProfileColorTag(p.ColorTag)
	if p.UseCount < 0 {
		p.UseCount = 0
	}
	if p.Order < 0 {
		p.Order = 0
	}
}

// NormalizeProfileColorTag returns the canonical colour key, or "" when the
// tag is empty or unknown.
func NormalizeProfileColorTag(tag string) string {
	switch strings.ToLower(strings.TrimSpace(tag)) {
	case ProfileColorRed:
		return ProfileColorRed
	case ProfileColorOrange:
		return ProfileColorOrange
	case ProfileColorYellow:
		return ProfileColorYellow
	case ProfileColorGreen:
		return ProfileColorGreen
	case ProfileColorBlue:
		return ProfileColorBlue
	case ProfileColorPurple:
		return ProfileColorPurple
	}
	return ProfileColorNone
}

// ProfilePreferences is the profile_preferences namespace of settings.json:
// per-profile favourites, pins, notes, colour labels, custom order and use
// statistics, plus the collapsed location groups and the list sort mode.
type ProfilePreferences struct {
	Profiles           map[string]ProfilePreference `json:"profiles,omitempty"`
	CollapsedLocations []string                     `json:"collapsed_locations,omitempty"`
	SortMode           string                       `json:"sort_mode,omitempty"`
}

// Normalize trims keys and values, drops blank profile names, deduplicates
// collapsed locations and falls back to the default sort mode for an unknown
// value.
func (p *ProfilePreferences) Normalize() {
	if p.Profiles != nil {
		clean := make(map[string]ProfilePreference, len(p.Profiles))
		for name, pref := range p.Profiles {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			pref.Normalize()
			if pref == (ProfilePreference{}) {
				continue
			}
			clean[name] = pref
		}
		p.Profiles = clean
	}
	seen := map[string]bool{}
	var collapsed []string
	for _, loc := range p.CollapsedLocations {
		loc = strings.TrimSpace(loc)
		if loc == "" || seen[loc] {
			continue
		}
		seen[loc] = true
		collapsed = append(collapsed, loc)
	}
	sort.Strings(collapsed)
	p.CollapsedLocations = collapsed
	switch p.SortMode {
	case ProfileSortDefault, ProfileSortCustom, ProfileSortName, ProfileSortLocation, ProfileSortRecent, ProfileSortUsage:
	default:
		p.SortMode = ProfileSortDefault
	}
}

// Clone returns a deep copy.
func (p ProfilePreferences) Clone() ProfilePreferences {
	out := p
	if p.Profiles != nil {
		out.Profiles = make(map[string]ProfilePreference, len(p.Profiles))
		for name, pref := range p.Profiles {
			out.Profiles[name] = pref
		}
	}
	out.CollapsedLocations = append([]string(nil), p.CollapsedLocations...)
	return out
}

// Pref returns the stored preference of name, or a zero value.
func (p ProfilePreferences) Pref(name string) ProfilePreference {
	if p.Profiles == nil {
		return ProfilePreference{}
	}
	return p.Profiles[strings.TrimSpace(name)]
}

// SetPref stores pref for name. An empty or zero preference removes the
// entry. It reports whether the stored value changed.
func (p *ProfilePreferences) SetPref(name string, pref ProfilePreference) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	pref.Normalize()
	old := p.Pref(name)
	if pref == old {
		return false
	}
	if pref == (ProfilePreference{}) {
		delete(p.Profiles, name)
		return true
	}
	if p.Profiles == nil {
		p.Profiles = map[string]ProfilePreference{}
	}
	p.Profiles[name] = pref
	return true
}

// DeleteProfile removes the preference of a deleted profile.
func (p *ProfilePreferences) DeleteProfile(name string) bool {
	name = strings.TrimSpace(name)
	if _, ok := p.Profiles[name]; !ok {
		return false
	}
	delete(p.Profiles, name)
	return true
}

// RenameProfile moves a preference to the profile's new name. A preference
// already under the new name is replaced only when the old one existed.
func (p *ProfilePreferences) RenameProfile(oldName, newName string) bool {
	oldName, newName = strings.TrimSpace(oldName), strings.TrimSpace(newName)
	if oldName == "" || newName == "" || oldName == newName {
		return false
	}
	pref, ok := p.Profiles[oldName]
	if !ok {
		return false
	}
	delete(p.Profiles, oldName)
	p.Profiles[newName] = pref
	return true
}

// IsCollapsed reports whether the location group is collapsed.
func (p ProfilePreferences) IsCollapsed(location string) bool {
	location = strings.TrimSpace(location)
	for _, loc := range p.CollapsedLocations {
		if loc == location {
			return true
		}
	}
	return false
}

// SetCollapsed adds or removes a location from the collapsed set and reports
// whether it changed.
func (p *ProfilePreferences) SetCollapsed(location string, collapsed bool) bool {
	location = strings.TrimSpace(location)
	if location == "" {
		return false
	}
	has := p.IsCollapsed(location)
	if has == collapsed {
		return false
	}
	var kept []string
	for _, loc := range p.CollapsedLocations {
		if loc != location {
			kept = append(kept, loc)
		}
	}
	if collapsed {
		kept = append(kept, location)
	}
	sort.Strings(kept)
	p.CollapsedLocations = kept
	return true
}

// RecommendationBinding binds one saved profile to a local environment
// identity: adapter GUID, Wi-Fi SSID, DNS suffix, address network or gateway.
// The EnvironmentKey is the full stable signature the binding was made for.
type RecommendationBinding struct {
	ProfileName    string    `json:"profile_name"`
	EnvironmentKey string    `json:"environment_key"`
	GUID           string    `json:"guid,omitempty"`
	SSID           string    `json:"ssid,omitempty"`
	DNSSuffix      string    `json:"dns_suffix,omitempty"`
	Subnet         string    `json:"subnet,omitempty"`
	Gateway        string    `json:"gateway,omitempty"`
	UpdatedAt      time.Time `json:"updated_at,omitempty"`
}

// RecommendationIgnore hides one profile from the recommendations of one
// environment signature until the user removes the record.
type RecommendationIgnore struct {
	ProfileName    string    `json:"profile_name"`
	EnvironmentKey string    `json:"environment_key"`
	At             time.Time `json:"at,omitempty"`
}

// RecommendationState is the recommendations namespace of settings.json:
// user bindings and ignored recommendations.
type RecommendationState struct {
	Bindings []RecommendationBinding `json:"bindings,omitempty"`
	Ignored  []RecommendationIgnore  `json:"ignored,omitempty"`
}

// Normalize trims and deduplicates the records.
func (s *RecommendationState) Normalize() {
	seenBind := map[string]bool{}
	var binds []RecommendationBinding
	for _, b := range s.Bindings {
		b.ProfileName = strings.TrimSpace(b.ProfileName)
		b.EnvironmentKey = strings.TrimSpace(b.EnvironmentKey)
		b.GUID = NormalizeGUID(b.GUID)
		b.SSID = strings.TrimSpace(b.SSID)
		b.DNSSuffix = strings.ToLower(strings.TrimSpace(b.DNSSuffix))
		b.Subnet = strings.TrimSpace(b.Subnet)
		b.Gateway = strings.TrimSpace(b.Gateway)
		if b.ProfileName == "" || b.EnvironmentKey == "" {
			continue
		}
		key := b.ProfileName + "\x00" + b.EnvironmentKey
		if seenBind[key] {
			continue
		}
		seenBind[key] = true
		binds = append(binds, b)
	}
	s.Bindings = binds
	seenIgnore := map[string]bool{}
	var ignores []RecommendationIgnore
	for _, ig := range s.Ignored {
		ig.ProfileName = strings.TrimSpace(ig.ProfileName)
		ig.EnvironmentKey = strings.TrimSpace(ig.EnvironmentKey)
		if ig.ProfileName == "" || ig.EnvironmentKey == "" {
			continue
		}
		key := ig.ProfileName + "\x00" + ig.EnvironmentKey
		if seenIgnore[key] {
			continue
		}
		seenIgnore[key] = true
		ignores = append(ignores, ig)
	}
	s.Ignored = ignores
}

// Clone returns a deep copy.
func (s RecommendationState) Clone() RecommendationState {
	out := RecommendationState{
		Bindings: append([]RecommendationBinding(nil), s.Bindings...),
		Ignored:  append([]RecommendationIgnore(nil), s.Ignored...),
	}
	return out
}

// BindingFor returns the binding of profile for the environment signature.
func (s RecommendationState) BindingFor(profile, envKey string) (RecommendationBinding, bool) {
	profile, envKey = strings.TrimSpace(profile), strings.TrimSpace(envKey)
	for _, b := range s.Bindings {
		if strings.TrimSpace(b.ProfileName) == profile && strings.TrimSpace(b.EnvironmentKey) == envKey {
			return b, true
		}
	}
	return RecommendationBinding{}, false
}

// Bind adds or replaces the binding and reports whether the state changed.
func (s *RecommendationState) Bind(b RecommendationBinding) bool {
	b.ProfileName = strings.TrimSpace(b.ProfileName)
	b.EnvironmentKey = strings.TrimSpace(b.EnvironmentKey)
	if b.ProfileName == "" || b.EnvironmentKey == "" {
		return false
	}
	b.GUID = NormalizeGUID(b.GUID)
	b.SSID = strings.TrimSpace(b.SSID)
	b.DNSSuffix = strings.ToLower(strings.TrimSpace(b.DNSSuffix))
	b.Subnet = strings.TrimSpace(b.Subnet)
	b.Gateway = strings.TrimSpace(b.Gateway)
	for i := range s.Bindings {
		if strings.TrimSpace(s.Bindings[i].ProfileName) == b.ProfileName &&
			strings.TrimSpace(s.Bindings[i].EnvironmentKey) == b.EnvironmentKey {
			if s.Bindings[i] == b {
				return false
			}
			s.Bindings[i] = b
			return true
		}
	}
	s.Bindings = append(s.Bindings, b)
	return true
}

// DeleteBinding removes the binding of profile for the environment
// signature and reports whether one was removed.
func (s *RecommendationState) DeleteBinding(profile, envKey string) bool {
	profile, envKey = strings.TrimSpace(profile), strings.TrimSpace(envKey)
	var kept []RecommendationBinding
	removed := false
	for _, b := range s.Bindings {
		if strings.TrimSpace(b.ProfileName) == profile && strings.TrimSpace(b.EnvironmentKey) == envKey {
			removed = true
			continue
		}
		kept = append(kept, b)
	}
	s.Bindings = kept
	return removed
}

// IsIgnored reports whether the recommendation of profile for the
// environment signature is ignored.
func (s RecommendationState) IsIgnored(profile, envKey string) bool {
	profile, envKey = strings.TrimSpace(profile), strings.TrimSpace(envKey)
	for _, ig := range s.Ignored {
		if strings.TrimSpace(ig.ProfileName) == profile && strings.TrimSpace(ig.EnvironmentKey) == envKey {
			return true
		}
	}
	return false
}

// Ignore adds or refreshes an ignored recommendation and reports whether the
// state changed.
func (s *RecommendationState) Ignore(profile, envKey string, at time.Time) bool {
	profile, envKey = strings.TrimSpace(profile), strings.TrimSpace(envKey)
	if profile == "" || envKey == "" {
		return false
	}
	for i := range s.Ignored {
		if strings.TrimSpace(s.Ignored[i].ProfileName) == profile && strings.TrimSpace(s.Ignored[i].EnvironmentKey) == envKey {
			if s.Ignored[i].At.Equal(at) {
				return false
			}
			s.Ignored[i].At = at
			return true
		}
	}
	s.Ignored = append(s.Ignored, RecommendationIgnore{ProfileName: profile, EnvironmentKey: envKey, At: at})
	return true
}

// DeleteIgnore removes an ignored recommendation and reports whether one was
// removed.
func (s *RecommendationState) DeleteIgnore(profile, envKey string) bool {
	profile, envKey = strings.TrimSpace(profile), strings.TrimSpace(envKey)
	var kept []RecommendationIgnore
	removed := false
	for _, ig := range s.Ignored {
		if strings.TrimSpace(ig.ProfileName) == profile && strings.TrimSpace(ig.EnvironmentKey) == envKey {
			removed = true
			continue
		}
		kept = append(kept, ig)
	}
	s.Ignored = kept
	return removed
}

// DeleteProfileRecommendations removes the bindings and ignores referring to
// a profile that no longer exists.
func (s *RecommendationState) DeleteProfileRecommendations(profile string) bool {
	profile = strings.TrimSpace(profile)
	if profile == "" {
		return false
	}
	changed := false
	var binds []RecommendationBinding
	for _, b := range s.Bindings {
		if strings.TrimSpace(b.ProfileName) == profile {
			changed = true
			continue
		}
		binds = append(binds, b)
	}
	s.Bindings = binds
	var ignores []RecommendationIgnore
	for _, ig := range s.Ignored {
		if strings.TrimSpace(ig.ProfileName) == profile {
			changed = true
			continue
		}
		ignores = append(ignores, ig)
	}
	s.Ignored = ignores
	return changed
}
