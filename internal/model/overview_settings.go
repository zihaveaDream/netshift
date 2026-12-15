package model

import (
	"encoding/json"
	"strings"
	"time"
)

// SettingsVersion is the layout version of settings.json. A file from a newer
// version is not read, and is backed up before anything overwrites it.
const SettingsVersion = 2

// Appearance theme, density, text-size, font, accent and weight choices.
// Empty values are the defaults (light, standard, standard, system sans-serif,
// cobalt blue, bold accents), so an older settings.json without an appearance
// section reads as the current default look.
const (
	AppearanceThemeLight        = "light"
	AppearanceThemeDark         = "dark"
	AppearanceThemeSystem       = "system"
	AppearanceThemeHighContrast = "high_contrast"

	AppearanceDensityStandard = "standard"
	AppearanceDensityCompact  = "compact"

	AppearanceFontScaleStandard = "standard"
	AppearanceFontScaleLarge    = "large"

	AppearanceFontSerif  = "serif"
	AppearanceFontYaHei  = "yahei"
	AppearanceFontSystem = "system"
	AppearanceFontMono   = "mono"

	AppearanceAccentBlue   = "blue"
	AppearanceAccentTeal   = "teal"
	AppearanceAccentViolet = "violet"

	AppearanceWeightNormal = "normal"
	AppearanceWeightStrong = "strong"
)

// AppearanceSettings is the appearance section of settings.json.
type AppearanceSettings struct {
	Theme     string `json:"theme,omitempty"`
	Density   string `json:"density,omitempty"`
	FontScale string `json:"font_scale,omitempty"`
	Font      string `json:"font,omitempty"`
	Accent    string `json:"accent,omitempty"`
	Weight    string `json:"weight,omitempty"`
}

// Normalize turns unknown values into defaults and keeps canonical defaults
// empty, so a default appearance stays compact in the file.
func (a AppearanceSettings) Normalize() AppearanceSettings {
	switch a.Theme {
	case AppearanceThemeDark, AppearanceThemeSystem, AppearanceThemeHighContrast:
	case AppearanceThemeLight:
		a.Theme = ""
	default:
		a.Theme = ""
	}
	switch a.Density {
	case AppearanceDensityCompact:
	default:
		a.Density = ""
	}
	switch a.FontScale {
	case AppearanceFontScaleLarge:
	default:
		a.FontScale = ""
	}
	// 显式宋体必须保留：默认字体已改为系统无衬线，不能再把宋体折叠成默认值。
	switch a.Font {
	case AppearanceFontSerif, AppearanceFontYaHei, AppearanceFontSystem, AppearanceFontMono:
	default:
		a.Font = ""
	}
	switch a.Accent {
	case AppearanceAccentTeal, AppearanceAccentViolet:
	default:
		a.Accent = ""
	}
	switch a.Weight {
	case AppearanceWeightStrong:
	default:
		a.Weight = ""
	}
	return a
}

// EffectiveTheme is the chosen theme, with the empty value meaning light.
func (a AppearanceSettings) EffectiveTheme() string {
	switch a.Theme {
	case AppearanceThemeDark, AppearanceThemeSystem, AppearanceThemeHighContrast:
		return a.Theme
	}
	return AppearanceThemeLight
}

// EffectiveDensity is the chosen density, with the empty value meaning standard.
func (a AppearanceSettings) EffectiveDensity() string {
	if a.Density == AppearanceDensityCompact {
		return AppearanceDensityCompact
	}
	return AppearanceDensityStandard
}

// EffectiveFontScale is the chosen text size, with the empty value meaning standard.
func (a AppearanceSettings) EffectiveFontScale() string {
	if a.FontScale == AppearanceFontScaleLarge {
		return AppearanceFontScaleLarge
	}
	return AppearanceFontScaleStandard
}

// EffectiveFont is the chosen font family, with the empty value meaning the
// default system sans-serif UI font. Explicit serif stays selectable.
func (a AppearanceSettings) EffectiveFont() string {
	switch a.Font {
	case AppearanceFontSerif, AppearanceFontYaHei, AppearanceFontSystem, AppearanceFontMono:
		return a.Font
	}
	return AppearanceFontSystem
}

// EffectiveAccent is the chosen accent color, with the empty value meaning
// the default cobalt blue.
func (a AppearanceSettings) EffectiveAccent() string {
	switch a.Accent {
	case AppearanceAccentTeal, AppearanceAccentViolet:
		return a.Accent
	}
	return AppearanceAccentBlue
}

// EffectiveWeight is the chosen font weight mode, with the empty value meaning
// bold accents only.
func (a AppearanceSettings) EffectiveWeight() string {
	if a.Weight == AppearanceWeightStrong {
		return AppearanceWeightStrong
	}
	return AppearanceWeightNormal
}

// IsDefault reports whether the appearance is the default look.
func (a AppearanceSettings) IsDefault() bool { return a.Normalize() == AppearanceSettings{} }

// WindowPlacement is a window's remembered outer rectangle in DIPs. The zero
// value is not a valid placement; Width and Height must be positive.
type WindowPlacement struct {
	X         int  `json:"x"`
	Y         int  `json:"y"`
	Width     int  `json:"width"`
	Height    int  `json:"height"`
	Maximized bool `json:"maximized,omitempty"`
}

// Valid reports whether the placement has a positive size.
func (p WindowPlacement) Valid() bool { return p.Width > 0 && p.Height > 0 }

// WindowSettings is the windows section of settings.json: the remembered
// placement of the main window and of each child window, keyed by the stable
// window key used by openWindow.
type WindowSettings struct {
	Main     *WindowPlacement           `json:"main,omitempty"`
	Children map[string]WindowPlacement `json:"children,omitempty"`
}

// Clone returns a deep copy.
func (w WindowSettings) Clone() WindowSettings {
	out := WindowSettings{}
	if w.Main != nil {
		m := *w.Main
		out.Main = &m
	}
	if len(w.Children) > 0 {
		out.Children = make(map[string]WindowPlacement, len(w.Children))
		for k, v := range w.Children {
			out.Children[k] = v
		}
	}
	return out
}

// Normalize drops invalid placements and empty children.
func (w *WindowSettings) Normalize() {
	if w.Main != nil && !w.Main.Valid() {
		w.Main = nil
	}
	if len(w.Children) > 0 {
		children := make(map[string]WindowPlacement, len(w.Children))
		for k, v := range w.Children {
			k = strings.TrimSpace(k)
			if k == "" || !v.Valid() {
				continue
			}
			children[k] = v
		}
		if len(children) > 0 {
			w.Children = children
		} else {
			w.Children = nil
		}
	}
}

func settingsKnownKey(k string) bool {
	switch k {
	case "version", "favorite_adapters", "route_wizard_combos", "appearance", "windows":
		return true
	}
	return false
}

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
	Version           int                 `json:"version,omitempty"`
	FavoriteAdapters  []string            `json:"favorite_adapters,omitempty"` // adapter GUIDs, upper-case, deduplicated
	RouteWizardCombos []RouteWizardCombo  `json:"route_wizard_combos,omitempty"`
	Appearance        *AppearanceSettings `json:"appearance,omitempty"`
	Windows           *WindowSettings     `json:"windows,omitempty"`

	// Extra keeps unknown top-level fields from settings.json, such as the
	// profile_preferences and recommendations another branch writes, so a
	// load followed by a save does not silently drop them.
	Extra map[string]json.RawMessage `json:"-"`
}

// UnmarshalJSON reads the known fields and keeps every unknown top-level key
// as raw JSON in Extra.
func (s *Settings) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	type plain Settings
	var p plain
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	*s = Settings(p)
	s.Extra = nil
	for k, v := range raw {
		if settingsKnownKey(k) {
			continue
		}
		if s.Extra == nil {
			s.Extra = map[string]json.RawMessage{}
		}
		s.Extra[k] = append(json.RawMessage(nil), v...)
	}
	return nil
}

// MarshalJSON writes the known fields plus any preserved unknown fields.
func (s Settings) MarshalJSON() ([]byte, error) {
	type plain Settings
	base, err := json.Marshal(plain(s))
	if err != nil {
		return nil, err
	}
	if len(s.Extra) == 0 {
		return base, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(base, &fields); err != nil {
		return nil, err
	}
	for k, v := range s.Extra {
		if settingsKnownKey(k) {
			continue
		}
		if _, exists := fields[k]; exists {
			continue
		}
		if len(v) == 0 || !json.Valid(v) {
			continue
		}
		fields[k] = append(json.RawMessage(nil), v...)
	}
	return json.Marshal(fields)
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
	if s.Appearance != nil {
		a := s.Appearance.Normalize()
		s.Appearance = &a
	}
	if s.Windows != nil {
		w := s.Windows.Clone()
		w.Normalize()
		if w.Main == nil && len(w.Children) == 0 {
			s.Windows = nil
		} else {
			s.Windows = &w
		}
	}
}

// AppearanceValue returns the normalized appearance, defaulting a nil section.
func (s Settings) AppearanceValue() AppearanceSettings {
	if s.Appearance == nil {
		return AppearanceSettings{}
	}
	return s.Appearance.Normalize()
}

// WindowValue returns the normalized windows section, defaulting a nil section.
func (s Settings) WindowValue() WindowSettings {
	if s.Windows == nil {
		return WindowSettings{}
	}
	w := s.Windows.Clone()
	w.Normalize()
	return w
}

// Clone returns a deep copy.
func (s Settings) Clone() Settings {
	out := s
	out.FavoriteAdapters = append([]string(nil), s.FavoriteAdapters...)
	out.RouteWizardCombos = make([]RouteWizardCombo, 0, len(s.RouteWizardCombos))
	for _, c := range s.RouteWizardCombos {
		out.RouteWizardCombos = append(out.RouteWizardCombos, c.Clone())
	}
	if s.Appearance != nil {
		a := *s.Appearance
		out.Appearance = &a
	}
	if s.Windows != nil {
		w := s.Windows.Clone()
		out.Windows = &w
	}
	if len(s.Extra) > 0 {
		out.Extra = make(map[string]json.RawMessage, len(s.Extra))
		for k, v := range s.Extra {
			out.Extra[k] = append(json.RawMessage(nil), v...)
		}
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
