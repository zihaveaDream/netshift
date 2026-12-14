package model

import (
	"fmt"
	"strings"
	"time"
)

// DefaultDHCPHistoryLimit is how many DHCP leases the history keeps unless the
// user sets another limit.
const DefaultDHCPHistoryLimit = 50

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
	Limit     int                `json:"limit"`     // >0: the most entries kept; the default is 50
	Unlimited bool               `json:"unlimited"` // true: never cut, whatever Limit says
	Entries   []DHCPHistoryEntry `json:"entries"`   // newest first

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
	latest map[string]int // adapter → index in Entries of its newest entry

	snapBuf frontBuffer[DHCPHistoryEntry]
	snap    []DHCPHistoryEntry // the records the caches describe

	textsBuf frontBuffer[string]
	texts    []string    // SearchText lowercased, parallel to Entries; nil until built
	adapters []string    // the adapters with entries, the most recent first; nil until built
	filter   *dhcpFilter // the last Filter call
}

// dhcpFilter is one Filter result with the query that produced it.
type dhcpFilter struct {
	query, adapter string
	rows           []int
}

// NewDHCPHistory returns an empty history with the default limit.
func NewDHCPHistory() DHCPHistory {
	return DHCPHistory{Limit: DefaultDHCPHistoryLimit}
}

// rebuildIndex drops the caches and builds them anew from the entries.
func (h *DHCPHistory) rebuildIndex() {
	idx := &dhcpIndex{latest: make(map[string]int)}
	idx.snap = make([]DHCPHistoryEntry, len(h.Entries))
	for i, e := range h.Entries {
		idx.snap[i] = e
		idx.snap[i].DNS = cleanDNS(e.DNS)
	}
	// Oldest to newest, so the newest entry of an adapter wins.
	for i := len(h.Entries) - 1; i >= 0; i-- {
		idx.latest[h.Entries[i].Adapter] = i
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

// sameAdapters reports whether a and b name the same adapters at the same
// indexes.
func sameAdapters(a, b []DHCPHistoryEntry) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Adapter != b[i].Adapter {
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
			x.IP != y.IP || x.Mask != y.Mask || x.Gateway != y.Gateway || x.Source != y.Source || !sameStrings(x.DNS, y.DNS) {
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
	if a.Limit != b.Limit || a.Unlimited != b.Unlimited || len(a.Entries) != len(b.Entries) {
		return false
	}
	for i := range a.Entries {
		x, y := &a.Entries[i], &b.Entries[i]
		if !x.At.Equal(y.At) || x.Adapter != y.Adapter || x.AdapterType != y.AdapterType || x.MAC != y.MAC ||
			x.IP != y.IP || x.Mask != y.Mask || x.Gateway != y.Gateway || x.Source != y.Source || !sameStrings(x.DNS, y.DNS) {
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
// entries just before (Record does), so they need no second look.
func (h *DHCPHistory) trim(validated bool) {
	if h.Unlimited {
		return
	}
	lim := h.EffectiveLimit()
	if lim <= 0 || len(h.Entries) <= lim {
		return
	}
	if h.idx != nil && !(validated || sameAdapters(h.Entries, h.idx.snap)) {
		h.idx = nil
	}
	h.Entries = h.Entries[:lim]
	if h.idx == nil {
		return
	}
	// The caches were right for the entries; drop what the cut took: the
	// latest leases beyond the new end, the texts beyond it, the adapters
	// that lost their last entry and the last filter.
	idx := h.idx
	idx.snap = idx.snap[:lim]
	for k, i := range idx.latest {
		if i >= lim {
			delete(idx.latest, k)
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
// one unchanged lease. It reports whether an entry was added; an entry
// without an address or an adapter is never added.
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
	entry.DNS = cleanDNS(entry.DNS)
	idx := h.index()
	if !force {
		if i, ok := idx.latest[entry.Adapter]; ok && i < len(h.Entries) && h.Entries[i].SameLease(entry) {
			return false
		}
	}
	h.prepend(entry, idx)
	h.trim(true)
	return true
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
// the same adapter, address, mask, gateway and DNS servers, and the same MAC
// when both carry one.
func (e DHCPHistoryEntry) SameLease(other DHCPHistoryEntry) bool {
	if strings.TrimSpace(e.Adapter) != strings.TrimSpace(other.Adapter) ||
		strings.TrimSpace(e.IP) != strings.TrimSpace(other.IP) ||
		strings.TrimSpace(e.Mask) != strings.TrimSpace(other.Mask) ||
		strings.TrimSpace(e.Gateway) != strings.TrimSpace(other.Gateway) {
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

// SearchText is what a search matches the entry against: every field, the
// time as the window shows it.
func (e DHCPHistoryEntry) SearchText() string {
	return strings.Join([]string{e.Adapter, e.AdapterType, e.IP, e.Mask, e.Gateway,
		strings.Join(e.DNS, " "), e.MAC, e.Source, e.At.Format("2006-01-02 15:04:05")}, " ")
}

// SameRecord reports whether both entries are the same record: recorded at
// the same instant with the same adapter, type, MAC, lease, DNS servers and
// source. It identifies a record without the file carrying an id: the rows
// of the history window act on the record they were drawn from, whatever
// happened to the list since.
func (e DHCPHistoryEntry) SameRecord(other DHCPHistoryEntry) bool {
	if !e.At.Equal(other.At) || e.Adapter != other.Adapter || e.AdapterType != other.AdapterType ||
		e.MAC != other.MAC || e.IP != other.IP || e.Mask != other.Mask || e.Gateway != other.Gateway || e.Source != other.Source {
		return false
	}
	return sameStrings(e.DNS, other.DNS)
}

// Key is the record's identity as one line of text, for widget keys.
func (e DHCPHistoryEntry) Key() string {
	return strings.Join([]string{e.At.Format(time.RFC3339Nano), e.Adapter, e.AdapterType, e.MAC, e.IP, e.Mask, e.Gateway,
		strings.Join(e.DNS, ","), e.Source}, "|")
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
// the one with the newest entry first. The slice is the history's cache:
// read it, do not modify it.
func (h *DHCPHistory) Adapters() []string {
	idx := h.index()
	if idx.adapters == nil {
		seen := make(map[string]bool, len(idx.latest))
		out := []string{}
		for _, e := range h.Entries {
			if e.Adapter == "" || seen[e.Adapter] {
				continue
			}
			seen[e.Adapter] = true
			out = append(out, e.Adapter)
		}
		idx.adapters = out
	}
	return idx.adapters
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
	for i, text := range idx.texts {
		if adapter != "" && h.Entries[i].Adapter != adapter {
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
	return strings.TrimSuffix(b.String(), " ")
}

// NormalizedCopy returns the history as a file holds it: normalized and cut,
// a copy that writes to no slice of h's. The entries are copied in one piece;
// a DNS list that is already clean is shared, as it is only read.
func (h DHCPHistory) NormalizedCopy() DHCPHistory {
	c := h
	c.live, c.idx = frontBuffer[DHCPHistoryEntry]{}, nil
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
