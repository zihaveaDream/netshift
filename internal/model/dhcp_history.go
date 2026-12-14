package model

import (
	"fmt"
	"strings"
	"time"
)

// DefaultDHCPHistoryLimit is how many DHCP leases the history keeps unless the
// user sets another limit.
const DefaultDHCPHistoryLimit = 50

// DHCPHistorySchema is the structure version of dhcp_history.json written by
// this build. Files from before the version was recorded have no schema field
// (schema 0); they are migrated after a verified exclusive backup.
const DHCPHistorySchema = 2

// DHCPHistoryEntry is one lease an adapter obtained through DHCP: what the
// main window needs to turn the address into a static configuration.
type DHCPHistoryEntry struct {
	At          time.Time `json:"at"`
	Adapter     string    `json:"adapter"`
	AdapterType string    `json:"adapter_type,omitempty"`
	MAC         string    `json:"mac,omitempty"`
	IP          string    `json:"ip"`
	Mask        string    `json:"mask,omitempty"`
	Gateway     string    `json:"gateway,omitempty"`
	DNS         []string  `json:"dns,omitempty"`
	Source      string    `json:"source,omitempty"`

	// Optional fields added with schema 2. Old records lack them: the
	// Effective* methods read them as the original record (At, At, 1).
	GUID      string    `json:"guid,omitempty"`       // adapter GUID; identity survives a rename
	FirstAt   time.Time `json:"first_at,omitempty"`   // first acquisition of this configuration
	LastAt    time.Time `json:"last_at,omitempty"`    // most recent acquisition of this configuration
	Count     int       `json:"count,omitempty"`      // acquisitions of this configuration so far
	Server    string    `json:"server,omitempty"`     // DHCP server; empty means unknown
	ExpiresAt time.Time `json:"expires_at,omitempty"` // lease expiry; zero means unknown
	Note      string    `json:"note,omitempty"`       // user note
	Favorite  bool      `json:"favorite,omitempty"`   // never cut by the limit
}

// DHCPHistory is the lease history: the newest entry first, cut to Limit
// entries unless Unlimited is set. The zero value is not meant to be used;
// NewDHCPHistory or Normalize gives a usable one.
//
// The fields beyond Entries are the backing array of Entries and caches
// derived from the entries (see dhcpIndex). A cache answers only while the
// entries still are the records it was built from, compared field by field
// with a copy of them, so a history assembled by hand, loaded from disk or
// changed through Entries directly, in place or as a whole, still answers
// correctly without anyone invalidating anything. They are not persisted.
type DHCPHistory struct {
	Schema    int                `json:"schema,omitempty"` // structure version; see DHCPHistorySchema
	Limit     int                `json:"limit"`            // >0: the most entries kept; the default is 50
	Unlimited bool               `json:"unlimited"`        // true: never cut, whatever Limit says
	Entries   []DHCPHistoryEntry `json:"entries"`          // newest first

	live frontBuffer[DHCPHistoryEntry] // the backing array of Entries, with room in front of it
	idx  *dhcpIndex                    // the caches; nil once dropped
}

// frontBuffer is a slice kept in a backing array with spare room in front of
// it, so a new element goes on top without copying the others until the room
// is used up; then a fresh array with new room is allocated once.
type frontBuffer[T any] struct {
	buf []T
	off int // where the slice starts in buf
}

// frontGap is the spare room a fresh backing array keeps in front of the
// slice, at least; a larger slice gets half its size.
const frontGap = 64

// holds reports whether view is the slice the buffer handed out: it starts
// at off and fits in buf. A slice replaced from elsewhere does not.
func (f *frontBuffer[T]) holds(view []T) bool {
	return f.buf != nil && f.off+len(view) <= len(f.buf) && (len(view) == 0 || &f.buf[f.off] == &view[0])
}

// prepend returns view with v in front, in the buffer's room when there is
// some, else in a fresh array with new room.
func (f *frontBuffer[T]) prepend(view []T, v T) []T {
	if !f.holds(view) || f.off == 0 {
		n := len(view)
		gap := n / 2
		if gap < frontGap {
			gap = frontGap
		}
		buf := make([]T, gap+n)
		copy(buf[gap:], view)
		f.buf, f.off = buf, gap
		view = buf[gap:]
	}
	f.off--
	f.buf[f.off] = v
	return f.buf[f.off : f.off+len(view)+1]
}

// dhcpIndex is what the history derives from its entries once per change:
// the newest entry of every adapter, the normalized text a search matches,
// the adapters to offer in the filter, and the last filter's result. They
// are kept in step with the entries by the history's own methods, and are
// trustworthy only as long as the entries equal snap, a copy of the records
// they were built from with DNS lists of their own, so that an edit in
// place of an entry shows in the comparison.
type dhcpIndex struct {
	latest     map[string]int        // adapter name → index in Entries of its newest entry
	latestGUID map[string]int        // normalized GUID → index in Entries of its newest entry
	configs    map[string]configStat // configuration key → acquisition summary
	legacyName map[string]int        // adapter names of records without a GUID

	snapBuf frontBuffer[DHCPHistoryEntry]
	snap    []DHCPHistoryEntry // the records the caches describe

	textsBuf frontBuffer[string]
	texts    []string    // SearchText lowercased, parallel to Entries; nil until built
	adapters []string    // the adapters with entries, the most recent first; nil until built
	filter   *dhcpFilter // the last Filter call
}

// configStat summarizes the acquisitions of one configuration (adapter
// identity plus address, mask, gateway and DNS servers in order). first and
// maxCount carry the cumulative history across trimming; rep is the record
// the summary was last built from, addressed from the end of Entries so a
// prepend does not move it, and -1 when that record has been trimmed away.
// A summary whose representative is still present is checked against the
// current record in O(1); a changed record rebuilds the index.
type configStat struct {
	first      time.Time
	maxCount   int
	records    int
	rep        DHCPHistoryEntry
	repFromEnd int
}

// dhcpFilter is one Filter result with the query that produced it.
type dhcpFilter struct {
	query, adapter string
	rows           []int
}

// NewDHCPHistory returns an empty history with the default limit.
func NewDHCPHistory() DHCPHistory {
	return DHCPHistory{Schema: DHCPHistorySchema, Limit: DefaultDHCPHistoryLimit}
}

// normalizeGUID is the GUID as a key: trimmed and upper case, with braces
// removed, so the spellings Windows and the registry use stay one identity.
func normalizeGUID(guid string) string {
	g := strings.ToUpper(strings.TrimSpace(guid))
	g = strings.TrimPrefix(g, "{")
	g = strings.TrimSuffix(g, "}")
	return g
}

// identityKey is the adapter identity of an entry: its GUID when it has one,
// else its adapter name (records from before GUIDs were kept).
func identityKey(e DHCPHistoryEntry) string {
	if g := normalizeGUID(e.GUID); g != "" {
		return "guid:" + g
	}
	return "name:" + strings.TrimSpace(e.Adapter)
}

// sameIdentity reports whether two entries belong to the same adapter: the
// same GUID when both carry one (a rename keeps it, a same-name replacement
// does not), else the same name, so an old record without a GUID still
// associates with its adapter.
func sameIdentity(a, b DHCPHistoryEntry) bool {
	ga, gb := normalizeGUID(a.GUID), normalizeGUID(b.GUID)
	if ga != "" && gb != "" {
		return ga == gb
	}
	return strings.TrimSpace(a.Adapter) == strings.TrimSpace(b.Adapter)
}

// configKeyOf is the key of an entry's configuration under the adapter
// identity id: the lease fields that make two acquisitions the same
// configuration, with DNS servers in order. It is empty for an entry without
// an adapter.
func configKeyOf(e DHCPHistoryEntry, id string) string {
	name := strings.TrimSpace(e.Adapter)
	if name == "" && normalizeGUID(e.GUID) == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(id) + len(e.IP) + len(e.Mask) + len(e.Gateway) + 48)
	b.WriteString(id)
	b.WriteByte('|')
	b.WriteString(strings.TrimSpace(e.IP))
	b.WriteByte('|')
	b.WriteString(strings.TrimSpace(e.Mask))
	b.WriteByte('|')
	b.WriteString(strings.TrimSpace(e.Gateway))
	for _, d := range e.DNS {
		b.WriteByte('|')
		b.WriteString(strings.TrimSpace(d))
	}
	if mac := strings.ToUpper(strings.TrimSpace(e.MAC)); mac != "" {
		b.WriteByte('|')
		b.WriteString(mac)
	}
	return b.String()
}

// identityID is the adapter identity as a config key prefix: the GUID when
// the entry has one, else the name. Legacy records are resolved to the GUID
// of their adapter by the caller when one is known.
func identityID(e DHCPHistoryEntry) string {
	if g := normalizeGUID(e.GUID); g != "" {
		return "guid:" + g
	}
	return "name:" + strings.TrimSpace(e.Adapter)
}

// configKey is the configuration key of an entry on its own.
func configKey(e DHCPHistoryEntry) string {
	if id := identityID(e); id != "name:" {
		return configKeyOf(e, id)
	}
	return configKeyOf(e, identityID(e))
}

// newestGUIDForName returns the GUID of the newest entry of the named adapter
// that carries one, associating old records without a GUID with the adapter
// as it is now.
func newestGUIDForName(entries []DHCPHistoryEntry, name string) string {
	for i := range entries {
		if strings.TrimSpace(entries[i].Adapter) == name {
			if g := normalizeGUID(entries[i].GUID); g != "" {
				return g
			}
		}
	}
	return ""
}

// resolvedConfigKey is configKey with old records without a GUID associated
// to the GUID of their adapter when a newer record of it carries one.
func resolvedConfigKey(entries []DHCPHistoryEntry, e DHCPHistoryEntry) string {
	if g := normalizeGUID(e.GUID); g != "" {
		return configKeyOf(e, "guid:"+g)
	}
	if g := newestGUIDForName(entries, strings.TrimSpace(e.Adapter)); g != "" {
		return configKeyOf(e, "guid:"+g)
	}
	return configKeyOf(e, identityID(e))
}

// EffectiveFirstAt is when the configuration was first acquired: the stored
// value, or the record's own time for an old record.
func (e DHCPHistoryEntry) EffectiveFirstAt() time.Time {
	if !e.FirstAt.IsZero() {
		return e.FirstAt
	}
	return e.At
}

// EffectiveLastAt is when the configuration was most recently acquired: the
// stored value, else the record's own time.
func (e DHCPHistoryEntry) EffectiveLastAt() time.Time {
	if !e.LastAt.IsZero() {
		return e.LastAt
	}
	if !e.At.IsZero() {
		return e.At
	}
	return e.FirstAt
}

// EffectiveCount is how many times the configuration had been acquired when
// this record was written: the stored count, or 1 for an old record.
func (e DHCPHistoryEntry) EffectiveCount() int {
	if e.Count > 0 {
		return e.Count
	}
	return 1
}

// rebuildIndex drops the caches and builds them anew from the entries.
func (h *DHCPHistory) rebuildIndex() {
	idx := &dhcpIndex{
		latest:     make(map[string]int),
		latestGUID: make(map[string]int),
		configs:    make(map[string]configStat),
		legacyName: make(map[string]int),
	}
	idx.snap = make([]DHCPHistoryEntry, len(h.Entries))
	for i, e := range h.Entries {
		idx.snap[i] = e
		idx.snap[i].DNS = cleanDNS(e.DNS)
		if normalizeGUID(e.GUID) == "" && strings.TrimSpace(e.Adapter) != "" {
			idx.legacyName[strings.TrimSpace(e.Adapter)]++
		}
	}
	nameGUID := make(map[string]string)
	for i := range h.Entries {
		name := strings.TrimSpace(h.Entries[i].Adapter)
		if name == "" || nameGUID[name] != "" {
			continue
		}
		if g := normalizeGUID(h.Entries[i].GUID); g != "" {
			nameGUID[name] = g
		}
	}
	// Oldest to newest, so the newest entry of an adapter wins.
	n := len(h.Entries)
	for i := n - 1; i >= 0; i-- {
		e := h.Entries[i]
		idx.latest[e.Adapter] = i
		if g := normalizeGUID(e.GUID); g != "" {
			idx.latestGUID[g] = i
		}
		id := identityID(e)
		if ga := nameGUID[strings.TrimSpace(e.Adapter)]; normalizeGUID(e.GUID) == "" && ga != "" {
			id = "guid:" + ga
		}
		if key := configKeyOf(e, id); key != "" {
			st, ok := idx.configs[key]
			if !ok {
				st = configStat{first: e.EffectiveFirstAt(), repFromEnd: -1}
			}
			if f := e.EffectiveFirstAt(); !f.IsZero() && (st.first.IsZero() || f.Before(st.first)) {
				st.first = f
			}
			if c := e.EffectiveCount(); c > st.maxCount {
				st.maxCount = c
			}
			st.records++
			st.rep = idx.snap[i]
			st.repFromEnd = n - 1 - i
			idx.configs[key] = st
		}
	}
	h.idx = idx
}

// index returns the caches for the entries as they are now, for what depends
// on the adapters only (the latest leases, the adapter options): they are
// rebuilt when the entries are gone or name other adapters. The search texts
// and the last filter depend on every field; Filter checks for that.
func (h *DHCPHistory) index() *dhcpIndex {
	if h.idx == nil || !sameAdapters(h.Entries, h.idx.snap) {
		h.rebuildIndex()
	}
	return h.idx
}

// indexAll is index for what depends on every field: the caches are rebuilt
// as soon as any record differs from the copy they were built from.
func (h *DHCPHistory) indexAll() *dhcpIndex {
	if h.idx == nil || !sameEntries(h.Entries, h.idx.snap) {
		h.rebuildIndex()
	}
	return h.idx
}

// sameAdapters reports whether a and b name the same adapters (and GUIDs) at
// the same indexes.
func sameAdapters(a, b []DHCPHistoryEntry) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Adapter != b[i].Adapter || normalizeGUID(a[i].GUID) != normalizeGUID(b[i].GUID) {
			return false
		}
	}
	return true
}

// sameEntries reports whether a and b hold the same records in the same
// order, every field compared as it is, DNS servers included. It is what
// tells a cache its entries were edited in place.
func sameEntries(a, b []DHCPHistoryEntry) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := &a[i], &b[i]
		if x.At != y.At || x.Adapter != y.Adapter || x.AdapterType != y.AdapterType || x.MAC != y.MAC ||
			x.IP != y.IP || x.Mask != y.Mask || x.Gateway != y.Gateway || x.Source != y.Source || !sameStrings(x.DNS, y.DNS) ||
			x.GUID != y.GUID || !x.FirstAt.Equal(y.FirstAt) || !x.LastAt.Equal(y.LastAt) || x.Count != y.Count ||
			x.Server != y.Server || !x.ExpiresAt.Equal(y.ExpiresAt) || x.Note != y.Note || x.Favorite != y.Favorite {
			return false
		}
	}
	return true
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// SameHistoryContent reports whether both histories would be written to the
// same file: the same limit settings and the same records in the same order,
// every field and DNS server included, times as instants. It compares the
// whole content, so an entry edited in place makes a difference.
func SameHistoryContent(a, b DHCPHistory) bool {
	if a.Schema != b.Schema || a.Limit != b.Limit || a.Unlimited != b.Unlimited || len(a.Entries) != len(b.Entries) {
		return false
	}
	for i := range a.Entries {
		x, y := &a.Entries[i], &b.Entries[i]
		if !x.At.Equal(y.At) || x.Adapter != y.Adapter || x.AdapterType != y.AdapterType || x.MAC != y.MAC ||
			x.IP != y.IP || x.Mask != y.Mask || x.Gateway != y.Gateway || x.Source != y.Source || !sameStrings(x.DNS, y.DNS) ||
			x.GUID != y.GUID || !x.FirstAt.Equal(y.FirstAt) || !x.LastAt.Equal(y.LastAt) || x.Count != y.Count ||
			x.Server != y.Server || !x.ExpiresAt.Equal(y.ExpiresAt) || x.Note != y.Note || x.Favorite != y.Favorite {
			return false
		}
	}
	return true
}

// Normalize repairs a history read from disk or built by hand: a limit that
// is not a positive number (unless unlimited) becomes the default, and
// entries without an address, which nothing can use, are dropped.
func (h *DHCPHistory) Normalize() {
	if !h.Unlimited && h.Limit <= 0 {
		h.Limit = DefaultDHCPHistoryLimit
	}
	kept := make([]DHCPHistoryEntry, 0, len(h.Entries))
	dropped := false
	for _, e := range h.Entries {
		if strings.TrimSpace(e.IP) == "" {
			dropped = true
			continue
		}
		kept = append(kept, e)
	}
	if !dropped {
		return
	}
	h.Entries = kept
	h.live = frontBuffer[DHCPHistoryEntry]{}
	h.idx = nil
}

// EffectiveLimit is the number of entries the history keeps: 0 when
// unlimited, the default when no valid limit is set, Limit otherwise.
func (h DHCPHistory) EffectiveLimit() int {
	if h.Unlimited {
		return 0
	}
	if h.Limit <= 0 {
		return DefaultDHCPHistoryLimit
	}
	return h.Limit
}

// LimitText is the limit shown in the limit field: the stored limit even
// while unlimited, so cancelling 无限制 returns to it.
func (h DHCPHistory) LimitText() string {
	if h.Limit <= 0 {
		return fmt.Sprint(DefaultDHCPHistoryLimit)
	}
	return fmt.Sprint(h.Limit)
}

// SetLimit changes the limit. Any positive number is accepted, however
// large. Unlimited keeps the current limit for when 无限制 is cancelled
// again, and never cuts; a limited history is cut to the new limit at once.
func (h *DHCPHistory) SetLimit(limit int, unlimited bool) error {
	if unlimited {
		h.Unlimited = true
		if h.Limit <= 0 {
			h.Limit = DefaultDHCPHistoryLimit
		}
		return nil
	}
	if limit < 1 {
		return fmt.Errorf("保留条数必须为大于 0 的整数")
	}
	h.Unlimited = false
	h.Limit = limit
	h.Trim()
	return nil
}

// Trim cuts the history to its effective limit; unlimited, it keeps all.
func (h *DHCPHistory) Trim() {
	h.trim(false)
}

// trim cuts the history; validated says the caches were checked against the
// entries just before (Record does), so they need no second look. Favorites
// are never cut: the limit counts the other records, so a favorite stays
// however old it is and however small the limit is.
func (h *DHCPHistory) trim(validated bool) {
	if h.Unlimited {
		return
	}
	lim := h.EffectiveLimit()
	if lim <= 0 || len(h.Entries) <= lim {
		return
	}
	favorites := false
	for i := range h.Entries {
		if h.Entries[i].Favorite {
			favorites = true
			break
		}
	}
	if favorites {
		kept := make([]DHCPHistoryEntry, 0, lim)
		normal := 0
		for _, e := range h.Entries {
			if e.Favorite {
				kept = append(kept, e)
				continue
			}
			if normal < lim {
				kept = append(kept, e)
				normal++
			}
		}
		if len(kept) == len(h.Entries) {
			return
		}
		h.Entries = kept
		h.live = frontBuffer[DHCPHistoryEntry]{}
		h.idx = nil
		return
	}
	if h.idx != nil && !(validated || sameAdapters(h.Entries, h.idx.snap)) {
		h.idx = nil
	}
	oldLen := len(h.Entries)
	h.Entries = h.Entries[:lim]
	if h.idx == nil {
		return
	}
	// The caches were right for the entries; drop what the cut took: the
	// latest leases beyond the new end, the texts beyond it, the adapters
	// that lost their last entry and the last filter. A configuration
	// summary whose representative is still present shifts its offset from
	// the end by the number cut; one whose representative was cut loses its
	// summary (its newest record is gone, so all its records are gone).
	idx := h.idx
	excess := oldLen - lim
	idx.snap = idx.snap[:lim]
	for k, i := range idx.latest {
		if i >= lim {
			delete(idx.latest, k)
		}
	}
	for k, i := range idx.latestGUID {
		if i >= lim {
			delete(idx.latestGUID, k)
		}
	}
	for k, st := range idx.configs {
		if st.repFromEnd >= 0 {
			oldIdx := oldLen - 1 - st.repFromEnd
			if oldIdx < 0 || oldIdx >= lim {
				delete(idx.configs, k)
				continue
			}
			st.repFromEnd -= excess
			idx.configs[k] = st
		}
	}
	if idx.texts != nil {
		idx.texts = idx.texts[:lim]
	}
	if idx.adapters != nil {
		kept := idx.adapters[:0]
		for _, ad := range idx.adapters {
			if _, ok := idx.latest[ad]; ok {
				kept = append(kept, ad)
			}
		}
		idx.adapters = kept
	}
	idx.filter = nil
}

// LatestForAdapter returns the newest entry of the adapter, from the index.
func (h *DHCPHistory) LatestForAdapter(adapter string) (DHCPHistoryEntry, bool) {
	if len(h.Entries) == 0 {
		return DHCPHistoryEntry{}, false
	}
	idx := h.index()
	i, ok := idx.latest[adapter]
	if !ok || i >= len(h.Entries) {
		return DHCPHistoryEntry{}, false
	}
	return h.Entries[i], true
}

// Record adds entry at the top of the history. Unless force is set, the
// adapter's newest entry is compared first: the same lease is left alone, so
// a refresh, a restart or a background poll never fills the history with
// one unchanged lease and never raises its acquisition count. It reports
// whether an entry was added; an entry without an address or an adapter is
// never added.
//
// An added record carries the configuration's cumulative history: FirstAt is
// the earliest acquisition of the same configuration on the same adapter
// identity, LastAt this acquisition, and Count the acquisitions so far. An
// entry forced in for a lease already at the top is still added as its own
// audit record; only its summary numbers grow.
func (h *DHCPHistory) Record(entry DHCPHistoryEntry, force bool) bool {
	entry.IP = strings.TrimSpace(entry.IP)
	entry.Adapter = strings.TrimSpace(entry.Adapter)
	if entry.IP == "" || entry.Adapter == "" {
		return false
	}
	if entry.At.IsZero() {
		entry.At = time.Now()
	}
	entry.AdapterType = strings.TrimSpace(entry.AdapterType)
	entry.MAC = strings.TrimSpace(entry.MAC)
	entry.Mask = strings.TrimSpace(entry.Mask)
	entry.Gateway = strings.TrimSpace(entry.Gateway)
	entry.Source = strings.TrimSpace(entry.Source)
	entry.GUID = strings.TrimSpace(entry.GUID)
	entry.Server = strings.TrimSpace(entry.Server)
	entry.Note = strings.TrimSpace(entry.Note)
	entry.DNS = cleanDNS(entry.DNS)
	idx := h.index()
	if !force {
		if i, ok := idx.latestOf(h.Entries, entry); ok && i < len(h.Entries) && h.Entries[i].SameLease(entry) {
			return false
		}
	}
	key := configKey(entry)
	if g := normalizeGUID(entry.GUID); g != "" {
		idx.migrateLegacyConfigs(entry.Adapter, g)
		key = configKeyOf(entry, "guid:"+g)
	} else {
		key = resolvedConfigKey(h.Entries, entry)
	}
	var st configStat
	if key != "" {
		idx, st, _ = h.configSummary(idx, key)
	}
	first := entry.FirstAt
	if !st.first.IsZero() && (first.IsZero() || st.first.Before(first)) {
		first = st.first
	}
	if first.IsZero() {
		first = entry.At
	}
	entry.FirstAt = first
	entry.LastAt = entry.At
	base := st.maxCount
	if st.records > base {
		base = st.records
	}
	if entry.Count <= base {
		entry.Count = base + 1
	}
	h.prepend(entry, idx)
	h.trim(true)
	return true
}

// migrateLegacyConfigs moves the summaries of old records without a GUID to
// the GUID their adapter now carries, so a legacy configuration and its new
// records share one acquisition summary. It runs only while legacy records
// of that name remain (legacyName), so the common case is O(1).
func (idx *dhcpIndex) migrateLegacyConfigs(name, guid string) {
	name = strings.TrimSpace(name)
	if guid == "" || name == "" || idx.legacyName[name] == 0 {
		return
	}
	oldPrefix := "name:" + name
	newPrefix := "guid:" + guid
	for k, st := range idx.configs {
		if !strings.HasPrefix(k, oldPrefix) {
			continue
		}
		tail := k[len(oldPrefix):]
		if tail != "" && tail[0] != '|' {
			continue
		}
		nk := newPrefix + tail
		if old, ok := idx.configs[nk]; ok {
			if !st.first.IsZero() && (old.first.IsZero() || st.first.Before(old.first)) {
				old.first = st.first
			}
			if st.maxCount > old.maxCount {
				old.maxCount = st.maxCount
			}
			old.records += st.records
			if old.repFromEnd < 0 {
				old.rep, old.repFromEnd = st.rep, st.repFromEnd
			}
			idx.configs[nk] = old
		} else {
			idx.configs[nk] = st
		}
		delete(idx.configs, k)
	}
	idx.legacyName[name] = 0
}

// configSummary returns the summary for key, checking in O(1) that the record
// it was built from still is what it was. A changed record means the entries
// were edited in place: the index is rebuilt first. It returns the index to
// keep using, which differs when it was rebuilt.
func (h *DHCPHistory) configSummary(idx *dhcpIndex, key string) (*dhcpIndex, configStat, bool) {
	st, ok := idx.configs[key]
	if !ok {
		return idx, configStat{}, false
	}
	if st.repFromEnd >= 0 {
		i := len(h.Entries) - 1 - st.repFromEnd
		if i < 0 || i >= len(h.Entries) || !h.Entries[i].SameLease(st.rep) {
			h.rebuildIndex()
			idx = h.idx
			st, ok = idx.configs[key]
			if !ok {
				return idx, configStat{}, false
			}
			if st.repFromEnd >= 0 {
				i = len(h.Entries) - 1 - st.repFromEnd
				if i < 0 || i >= len(h.Entries) || !h.Entries[i].SameLease(st.rep) {
					return idx, configStat{}, false
				}
			}
		}
	}
	return idx, st, true
}

// latestOf returns the index of the newest entry of entry's adapter: by GUID
// when both carry one (a rename finds the old name's record), else by name,
// refusing a name whose newest entry belongs to another GUID (the adapter was
// replaced by another with the same name).
func (idx *dhcpIndex) latestOf(entries []DHCPHistoryEntry, entry DHCPHistoryEntry) (int, bool) {
	if g := normalizeGUID(entry.GUID); g != "" {
		if i, ok := idx.latestGUID[g]; ok && i >= 0 && i < len(entries) {
			return i, true
		}
	}
	i, ok := idx.latest[entry.Adapter]
	if !ok || i < 0 || i >= len(entries) {
		return 0, false
	}
	stored := entries[i]
	if ge, gs := normalizeGUID(entry.GUID), normalizeGUID(stored.GUID); ge != "" && gs != "" && ge != gs {
		return 0, false
	}
	return i, true
}

// prepend puts entry in front of the others, in the backing array's room,
// and keeps the caches idx describes in step with it: the new entry is index
// 0 and every other index moved down one. idx must have been checked against
// the entries just before (index); the texts and the filter are checked
// again by Filter, so an edit in place elsewhere in the list that the
// adapter check did not see is caught there.
func (h *DHCPHistory) prepend(entry DHCPHistoryEntry, idx *dhcpIndex) {
	h.Entries = h.live.prepend(h.Entries, entry)
	// The copy of the record for the snapshot, with a DNS list of its own.
	copied := entry
	copied.DNS = cleanDNS(entry.DNS)
	idx.snap = idx.snapBuf.prepend(idx.snap, copied)
	for k, i := range idx.latest {
		idx.latest[k] = i + 1
	}
	idx.latest[entry.Adapter] = 0
	if g := normalizeGUID(entry.GUID); g != "" {
		idx.latestGUID[g] = 0
		idx.migrateLegacyConfigs(entry.Adapter, g)
	} else if strings.TrimSpace(entry.Adapter) != "" {
		idx.legacyName[strings.TrimSpace(entry.Adapter)]++
	}
	if key := resolvedConfigKey(h.Entries, entry); key != "" {
		st, ok := idx.configs[key]
		if !ok {
			st = configStat{first: entry.EffectiveFirstAt(), repFromEnd: -1}
		}
		if f := entry.EffectiveFirstAt(); !f.IsZero() && (st.first.IsZero() || f.Before(st.first)) {
			st.first = f
		}
		if c := entry.EffectiveCount(); c > st.maxCount {
			st.maxCount = c
		}
		st.records++
		st.rep = copied
		st.repFromEnd = len(h.Entries) - 1
		idx.configs[key] = st
	}
	if idx.texts != nil {
		idx.texts = idx.textsBuf.prepend(idx.texts, lowerSearchText(entry))
	}
	if idx.adapters != nil {
		idx.adapters = adapterFirst(entry.Adapter, idx.adapters)
	}
	idx.filter = nil
}

// adapterFirst returns adapters with ad first, its later occurrence removed.
func adapterFirst(ad string, adapters []string) []string {
	out := make([]string, 0, len(adapters)+1)
	out = append(out, ad)
	for _, a := range adapters {
		if a != ad {
			out = append(out, a)
		}
	}
	return out
}

// Restore puts back the entries a Record changed, as they were handed out
// before it (Entries before the call): the record is undone and the caches
// follow the restored list. It is for a save that failed after the record,
// so the memory holds what the file holds.
func (h *DHCPHistory) Restore(entries []DHCPHistoryEntry) {
	h.Entries = entries
	h.idx = nil
}

// cleanDNS trims the servers and drops the empty ones, in a slice of its own.
func cleanDNS(dns []string) []string {
	var out []string
	for _, d := range dns {
		if d = strings.TrimSpace(d); d != "" {
			out = append(out, d)
		}
	}
	return out
}

// SameLease reports whether both entries describe one lease of one adapter:
// the same adapter name (and the same GUID when both carry one), address,
// mask, gateway and DNS servers, and the same MAC when both carry one.
func (e DHCPHistoryEntry) SameLease(other DHCPHistoryEntry) bool {
	if strings.TrimSpace(e.Adapter) != strings.TrimSpace(other.Adapter) ||
		strings.TrimSpace(e.IP) != strings.TrimSpace(other.IP) ||
		strings.TrimSpace(e.Mask) != strings.TrimSpace(other.Mask) ||
		strings.TrimSpace(e.Gateway) != strings.TrimSpace(other.Gateway) {
		return false
	}
	if ga, gb := normalizeGUID(e.GUID), normalizeGUID(other.GUID); ga != "" && gb != "" && ga != gb {
		return false
	}
	a, b := cleanDNS(e.DNS), cleanDNS(other.DNS)
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	macA, macB := strings.TrimSpace(e.MAC), strings.TrimSpace(other.MAC)
	if macA != "" && macB != "" && !strings.EqualFold(macA, macB) {
		return false
	}
	return true
}

// searchExtras are the optional fields a search also matches: only those
// that hold something, so an old record's search text is unchanged.
func (e DHCPHistoryEntry) searchExtras() []string {
	var out []string
	add := func(s string) {
		if s != "" {
			out = append(out, s)
		}
	}
	add(e.GUID)
	add(e.Server)
	add(e.Note)
	if !e.FirstAt.IsZero() {
		add(e.FirstAt.Format("2006-01-02 15:04:05"))
	}
	if !e.LastAt.IsZero() {
		add(e.LastAt.Format("2006-01-02 15:04:05"))
	}
	if !e.ExpiresAt.IsZero() {
		add(e.ExpiresAt.Format("2006-01-02 15:04:05"))
	}
	return out
}

// SearchText is what a search matches the entry against: every field, the
// time as the window shows it.
func (e DHCPHistoryEntry) SearchText() string {
	base := []string{e.Adapter, e.AdapterType, e.IP, e.Mask, e.Gateway,
		strings.Join(e.DNS, " "), e.MAC, e.Source, e.At.Format("2006-01-02 15:04:05")}
	if x := e.searchExtras(); len(x) > 0 {
		base = append(base, x...)
	}
	return strings.Join(base, " ")
}

// SameRecord reports whether both entries are the same record: recorded at
// the same instant by the same adapter identity with the same type, MAC,
// lease, DNS servers and source. It identifies a record without the file
// carrying an id: the rows of the history window act on the record they were
// drawn from, whatever happened to the list since. The mutable annotations
// (note, favorite, acquisition summary, DHCP server and expiry) are not part
// of the identity, so a row still finds its record after one was edited.
func (e DHCPHistoryEntry) SameRecord(other DHCPHistoryEntry) bool {
	if !e.At.Equal(other.At) || e.Adapter != other.Adapter || e.AdapterType != other.AdapterType ||
		normalizeGUID(e.GUID) != normalizeGUID(other.GUID) ||
		e.MAC != other.MAC || e.IP != other.IP || e.Mask != other.Mask || e.Gateway != other.Gateway || e.Source != other.Source {
		return false
	}
	return sameStrings(e.DNS, other.DNS)
}

// Key is the record's identity as one line of text, for widget keys. It
// ignores the mutable annotations so a row keeps its key while a note or
// favorite is edited.
func (e DHCPHistoryEntry) Key() string {
	return strings.Join([]string{e.At.Format(time.RFC3339Nano), e.Adapter, e.AdapterType, e.MAC, e.IP, e.Mask, e.Gateway,
		strings.Join(e.DNS, ","), e.Source, normalizeGUID(e.GUID)}, "|")
}

// Find returns the index of the record entry, or ok false when it is gone.
func (h *DHCPHistory) Find(entry DHCPHistoryEntry) (index int, ok bool) {
	for i, e := range h.Entries {
		if e.SameRecord(entry) {
			return i, true
		}
	}
	return -1, false
}

// Delete removes the record entry and reports whether there was one.
func (h *DHCPHistory) Delete(entry DHCPHistoryEntry) bool {
	i, ok := h.Find(entry)
	if !ok {
		return false
	}
	return h.DeleteAt(i)
}

// DeleteAt removes the entry at index, reporting whether there was one.
func (h *DHCPHistory) DeleteAt(index int) bool {
	if index < 0 || index >= len(h.Entries) {
		return false
	}
	h.Entries = append(h.Entries[:index], h.Entries[index+1:]...)
	h.idx = nil
	return true
}

// Clear removes every entry and keeps the limit settings.
func (h *DHCPHistory) Clear() {
	h.Entries = nil
	h.live = frontBuffer[DHCPHistoryEntry]{}
	h.idx = nil
}

// Adapters returns the adapters the history holds entries of, each once,
// the one with the newest entry first. An adapter that was renamed appears
// under its newest name (its identity is the GUID, so the old name is not
// listed again); records from before GUIDs associate by name. The slice is
// the history's cache: read it, do not modify it.
func (h *DHCPHistory) Adapters() []string {
	idx := h.index()
	if idx.adapters == nil {
		seenIdent := make(map[string]bool, len(idx.latest))
		seenName := make(map[string]bool, len(idx.latest))
		out := []string{}
		for _, e := range h.Entries {
			if e.Adapter == "" {
				continue
			}
			key := identityKey(e)
			if seenIdent[key] {
				continue
			}
			seenIdent[key] = true
			if seenName[e.Adapter] {
				continue
			}
			seenName[e.Adapter] = true
			out = append(out, e.Adapter)
		}
		idx.adapters = out
	}
	return idx.adapters
}

// adapterIdentity resolves the filter's adapter name to the GUID its newest
// entry carries ("" for an old record or an unknown name).
func (h *DHCPHistory) adapterIdentity(name string) string {
	for i := range h.Entries {
		if h.Entries[i].Adapter == name {
			return normalizeGUID(h.Entries[i].GUID)
		}
	}
	return ""
}

// adapterFilterMatch reports whether an entry belongs to the adapter the
// filter names: the same GUID for entries that carry one (so a renamed
// adapter's older records stay with it), by name for old records and for a
// name whose newest record has no GUID.
func adapterFilterMatch(e DHCPHistoryEntry, name, guid string) bool {
	if guid == "" {
		return e.Adapter == name
	}
	if ge := normalizeGUID(e.GUID); ge != "" {
		return ge == guid
	}
	return e.Adapter == name
}

// Filter returns the indices in Entries of the entries that match: of the
// given adapter ("" for any) and holding query, case-insensitively, in their
// search text ("" for any), newest first. The result is computed once per
// query and history: the same call again hands back the same slice, as long
// as the entries are the same records. It is the history's cache: read it,
// do not modify it.
func (h *DHCPHistory) Filter(query, adapter string) []int {
	q := strings.ToLower(strings.TrimSpace(query))
	adapter = strings.TrimSpace(adapter)
	idx := h.indexAll()
	if f := idx.filter; f != nil && f.query == q && f.adapter == adapter {
		return f.rows
	}
	if idx.texts == nil {
		texts := make([]string, len(h.Entries))
		for i := range h.Entries {
			texts[i] = lowerSearchText(h.Entries[i])
		}
		idx.texts = texts
	}
	var rows []int
	guid := ""
	if adapter != "" {
		guid = h.adapterIdentity(adapter)
	}
	for i, text := range idx.texts {
		if adapter != "" && !adapterFilterMatch(h.Entries[i], adapter, guid) {
			continue
		}
		if q != "" && !strings.Contains(text, q) {
			continue
		}
		rows = append(rows, i)
	}
	idx.filter = &dhcpFilter{query: q, adapter: adapter, rows: rows}
	return rows
}

// lowerSearchText is SearchText in lower case, built in one buffer.
func lowerSearchText(e DHCPHistoryEntry) string {
	var b strings.Builder
	b.Grow(160)
	field := func(s string) {
		for _, r := range s {
			if r >= 'A' && r <= 'Z' {
				r += 'a' - 'A'
			}
			b.WriteRune(r)
		}
		b.WriteByte(' ')
	}
	field(e.Adapter)
	field(e.AdapterType)
	field(e.IP)
	field(e.Mask)
	field(e.Gateway)
	for _, d := range e.DNS {
		field(d)
	}
	field(e.MAC)
	field(e.Source)
	field(e.At.Format("2006-01-02 15:04:05"))
	for _, x := range e.searchExtras() {
		field(x)
	}
	return strings.TrimSuffix(b.String(), " ")
}

// NormalizedCopy returns the history as a file holds it: normalized and cut,
// a copy that writes to no slice of h's. The entries are copied in one piece;
// a DNS list that is already clean is shared, as it is only read.
func (h DHCPHistory) NormalizedCopy() DHCPHistory {
	c := h
	c.live, c.idx = frontBuffer[DHCPHistoryEntry]{}, nil
	c.Schema = DHCPHistorySchema
	if !c.Unlimited && c.Limit <= 0 {
		c.Limit = DefaultDHCPHistoryLimit
	}
	c.Entries = make([]DHCPHistoryEntry, 0, len(h.Entries))
	for _, e := range h.Entries {
		if strings.TrimSpace(e.IP) == "" {
			continue
		}
		if dns, dirty := normalizedDNS(e.DNS); dirty {
			e.DNS = dns
		}
		c.Entries = append(c.Entries, e)
	}
	c.Trim()
	return c
}

// normalizedDNS returns dns and false when it is clean (every server
// trimmed and none empty, no empty list), else the clean list, which is nil
// when nothing is left, and true.
func normalizedDNS(dns []string) ([]string, bool) {
	if dns == nil {
		return nil, false
	}
	if len(dns) == 0 {
		return nil, true
	}
	for _, d := range dns {
		if d == "" || d != strings.TrimSpace(d) {
			return cleanDNS(dns), true
		}
	}
	return dns, false
}

// Clone returns a copy that shares no slice with h.
func (h DHCPHistory) Clone() DHCPHistory {
	c := h
	c.live, c.idx = frontBuffer[DHCPHistoryEntry]{}, nil
	if len(h.Entries) == 0 {
		c.Entries = nil
		return c
	}
	c.Entries = make([]DHCPHistoryEntry, len(h.Entries))
	for i, e := range h.Entries {
		c.Entries[i] = e
		c.Entries[i].DNS = cleanDNS(e.DNS)
	}
	return c
}

// SetFavorite marks or unmarks the record entry as a favorite and reports
// whether it was there. Favorites are never cut by the limit.
func (h *DHCPHistory) SetFavorite(entry DHCPHistoryEntry, favorite bool) bool {
	i, ok := h.Find(entry)
	if !ok {
		return false
	}
	if h.Entries[i].Favorite != favorite {
		h.Entries[i].Favorite = favorite
		h.idx = nil
	}
	return true
}

// SetNote sets the note of the record entry and reports whether it was there.
func (h *DHCPHistory) SetNote(entry DHCPHistoryEntry, note string) bool {
	i, ok := h.Find(entry)
	if !ok {
		return false
	}
	note = strings.TrimSpace(note)
	if h.Entries[i].Note != note {
		h.Entries[i].Note = note
		h.idx = nil
	}
	return true
}

// DHCPLeaseGroup is one configuration shown merged: Entry is the newest
// record of the group, FirstAt and LastAt span every acquisition of it,
// Count is how many times it was acquired (at least the records shown),
// and Indices are the group's positions in Entries, newest first.
type DHCPLeaseGroup struct {
	Entry       DHCPHistoryEntry
	FirstAt     time.Time
	LastAt      time.Time
	Count       int
	Indices     []int
	Favorites   int
	AllFavorite bool
}

// MergeConfigs groups the given Entries indices by configuration (adapter
// identity plus lease fields, DNS servers in order), keeping the order of
// the first row each configuration appears in. Records of one adapter that
// differ only by a rename stay one group (same GUID); a same-name adapter
// with another GUID is its own group; old records without a GUID group by
// name. The order of Entries is never changed.
func (h *DHCPHistory) MergeConfigs(rows []int) []DHCPLeaseGroup {
	var out []DHCPLeaseGroup
	byKey := make(map[string]int, len(rows))
	for _, i := range rows {
		if i < 0 || i >= len(h.Entries) {
			continue
		}
		e := h.Entries[i]
		key := resolvedConfigKey(h.Entries, e)
		if key == "" {
			key = "row:" + e.Key()
		}
		g, ok := byKey[key]
		if !ok {
			g = len(out)
			byKey[key] = g
			out = append(out, DHCPLeaseGroup{
				Entry:   e,
				FirstAt: e.EffectiveFirstAt(),
				LastAt:  e.EffectiveLastAt(),
				Count:   e.EffectiveCount(),
			})
		}
		grp := &out[g]
		if f := e.EffectiveFirstAt(); !f.IsZero() && (grp.FirstAt.IsZero() || f.Before(grp.FirstAt)) {
			grp.FirstAt = f
		}
		if l := e.EffectiveLastAt(); l.After(grp.LastAt) {
			grp.LastAt = l
		}
		if c := e.EffectiveCount(); c > grp.Count {
			grp.Count = c
		}
		grp.Indices = append(grp.Indices, i)
		if e.Favorite {
			grp.Favorites++
		}
	}
	for i := range out {
		if len(out[i].Indices) > out[i].Count {
			out[i].Count = len(out[i].Indices)
		}
		out[i].AllFavorite = out[i].Favorites > 0 && out[i].Favorites == len(out[i].Indices)
	}
	return out
}
