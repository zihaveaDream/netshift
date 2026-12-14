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
// The fields beyond Entries are caches, built on demand and checked against
// the entries they were built for, so a history assembled by hand, loaded from
// disk or changed through Entries directly still answers correctly. They are
// not persisted.
type DHCPHistory struct {
	Limit     int                `json:"limit"`     // >0: the most entries kept; the default is 50
	Unlimited bool               `json:"unlimited"` // true: never cut, whatever Limit says
	Entries   []DHCPHistoryEntry `json:"entries"`   // newest first

	// buf is the backing array of Entries with spare room in front of it, so
	// Record puts a new entry on top without copying the others; off is where
	// Entries starts in buf. nil once Entries was replaced from elsewhere.
	buf []DHCPHistoryEntry
	off int

	idx *dhcpIndex      // the latest-lease index and the search index; nil once stale
	fp  dhcpFingerprint // the entries idx was built for
}

// dhcpFingerprint is what tells a cache its entries changed: how many there
// are, and the time, adapter, address and source of the newest and the
// oldest. Every method that changes the entries changes one of them, and so
// does replacing Entries from elsewhere, unless the replacement agrees with
// the old list at both ends and in length, which only a list of the same
// records does.
type dhcpFingerprint struct {
	n           int
	first, last dhcpEnd
}

// dhcpEnd is the part of an entry the fingerprint keeps.
type dhcpEnd struct {
	at               time.Time
	adapter, ip, src string
}

func endOf(e DHCPHistoryEntry) dhcpEnd {
	return dhcpEnd{at: e.At, adapter: e.Adapter, ip: e.IP, src: e.Source}
}

// dhcpIndex is what the history derives from its entries once per change:
// the newest entry of every adapter, the normalized text a search matches,
// the adapters to offer in the filter, and the last filter's result.
type dhcpIndex struct {
	latest   map[string]int // adapter → index in Entries of its newest entry
	texts    []string       // SearchText lowercased, parallel to Entries; nil until built
	adapters []string       // the adapters with entries, the most recent first; nil until built
	filter   *dhcpFilter    // the last Filter call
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

// fingerprint returns the cache key of the entries as they are now.
func (h *DHCPHistory) fingerprint() dhcpFingerprint {
	fp := dhcpFingerprint{n: len(h.Entries)}
	if fp.n > 0 {
		fp.first, fp.last = endOf(h.Entries[0]), endOf(h.Entries[fp.n-1])
	}
	return fp
}

// invalidate drops the caches; they are rebuilt on the next lookup.
func (h *DHCPHistory) invalidate() { h.idx = nil }

// index returns the caches for the entries as they are now, rebuilding them
// when they are missing or were built for other entries.
func (h *DHCPHistory) index() *dhcpIndex {
	if h.idx != nil && h.fp == h.fingerprint() {
		return h.idx
	}
	idx := &dhcpIndex{latest: make(map[string]int)}
	// Oldest to newest, so the newest entry of an adapter wins.
	for i := len(h.Entries) - 1; i >= 0; i-- {
		idx.latest[h.Entries[i].Adapter] = i
	}
	h.idx, h.fp = idx, h.fingerprint()
	return idx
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
	h.Entries, h.buf, h.off = kept, nil, 0
	h.invalidate()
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
	if h.Unlimited {
		return
	}
	lim := h.EffectiveLimit()
	if lim <= 0 || len(h.Entries) <= lim {
		return
	}
	valid := h.idx != nil && h.fp == h.fingerprint()
	h.Entries = h.Entries[:lim]
	if !valid {
		h.idx = nil
		return
	}
	// The index was right for the entries; drop what the cut took: the
	// latest entries beyond the new end, the texts beyond it, the adapters
	// that lost their last entry and the last filter.
	idx := h.idx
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
	h.fp = h.fingerprint()
}

// LatestForAdapter returns the newest entry of the adapter, from the index.
func (h *DHCPHistory) LatestForAdapter(adapter string) (DHCPHistoryEntry, bool) {
	if len(h.Entries) == 0 {
		return DHCPHistoryEntry{}, false
	}
	i, ok := h.index().latest[adapter]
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
	if !force {
		if latest, ok := h.LatestForAdapter(entry.Adapter); ok && latest.SameLease(entry) {
			return false
		}
	}
	h.prepend(entry)
	h.Trim()
	return true
}

// prepend puts entry in front of the others: into the spare room of the
// backing array when there is some, else into a fresh array with new room.
func (h *DHCPHistory) prepend(entry DHCPHistoryEntry) {
	if h.idx != nil && h.fp != h.fingerprint() {
		// Built for other entries: patching it would be wrong.
		h.idx = nil
	}
	if !h.frontRoom() {
		n := len(h.Entries)
		gap := n / 2
		if gap < dhcpPrependGap {
			gap = dhcpPrependGap
		}
		buf := make([]DHCPHistoryEntry, gap+n)
		copy(buf[gap:], h.Entries)
		h.buf, h.off = buf, gap
		h.Entries = buf[gap:]
	}
	h.off--
	h.buf[h.off] = entry
	h.Entries = h.buf[h.off : h.off+len(h.Entries)+1]
	if h.idx != nil {
		// The caches built for the previous entries: the new one is index 0
		// and every other index moved down one. The last filter is gone.
		for k, i := range h.idx.latest {
			h.idx.latest[k] = i + 1
		}
		h.idx.latest[entry.Adapter] = 0
		if h.idx.texts != nil {
			h.idx.texts = append([]string{lowerSearchText(entry)}, h.idx.texts...)
		}
		if h.idx.adapters != nil {
			h.idx.adapters = adapterFirst(entry.Adapter, h.idx.adapters)
		}
		h.idx.filter = nil
	}
	h.fp = h.fingerprint()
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

// dhcpPrependGap is the spare room a fresh backing array keeps in front of
// the entries, at least; larger histories get half their size.
const dhcpPrependGap = 64

// frontRoom reports whether Entries sits in buf with room in front of it.
func (h *DHCPHistory) frontRoom() bool {
	return h.buf != nil && h.off > 0 && h.off+len(h.Entries) <= len(h.buf) &&
		(len(h.Entries) == 0 || &h.buf[h.off] == &h.Entries[0])
}

// DHCPVersion identifies what a file holds: the limit settings and the
// identity of the entries. Two histories with one version are written to the
// same bytes, so a save of an unchanged history can be told apart.
type DHCPVersion struct {
	limit     int
	unlimited bool
	entries   dhcpFingerprint
}

// Version identifies the history's content as it is.
func (h DHCPHistory) Version() DHCPVersion {
	return DHCPVersion{limit: h.Limit, unlimited: h.Unlimited, entries: h.fingerprint()}
}

// NormalizedCopy returns the history as a file holds it: normalized and cut,
// a copy that writes to no slice of h's. The entries are copied in one piece;
// a DNS list that is already clean is shared, as it is only read.
func (h DHCPHistory) NormalizedCopy() DHCPHistory {
	c := h
	c.buf, c.off, c.idx = nil, 0, nil
	if !c.Unlimited && c.Limit <= 0 {
		c.Limit = DefaultDHCPHistoryLimit
	}
	c.Entries = make([]DHCPHistoryEntry, 0, len(h.Entries))
	for _, e := range h.Entries {
		if strings.TrimSpace(e.IP) == "" {
			continue
		}
		if dns := sharedCleanDNS(e.DNS); dns != nil {
			e.DNS = dns
		}
		c.Entries = append(c.Entries, e)
	}
	c.Trim()
	return c
}

// sharedCleanDNS returns nil when dns is already clean (trimmed, no empty
// server), else a clean list of its own.
func sharedCleanDNS(dns []string) []string {
	for _, d := range dns {
		if d == "" || d != strings.TrimSpace(d) {
			return cleanDNS(dns)
		}
	}
	return nil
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
	if len(e.DNS) != len(other.DNS) {
		return false
	}
	for i := range e.DNS {
		if e.DNS[i] != other.DNS[i] {
			return false
		}
	}
	return true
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
	h.invalidate()
	return true
}

// Clear removes every entry and keeps the limit settings.
func (h *DHCPHistory) Clear() {
	h.Entries, h.buf, h.off = nil, nil, 0
	h.invalidate()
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
// query and history: the same call again hands back the same slice. It is
// the history's cache: read it, do not modify it.
func (h *DHCPHistory) Filter(query, adapter string) []int {
	q := strings.ToLower(strings.TrimSpace(query))
	adapter = strings.TrimSpace(adapter)
	idx := h.index()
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

// Clone returns a copy that shares no slice with h.
func (h DHCPHistory) Clone() DHCPHistory {
	c := h
	c.buf, c.off, c.idx = nil, 0, nil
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
