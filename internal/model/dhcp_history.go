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
type DHCPHistory struct {
	Limit     int                `json:"limit"`     // >0: the most entries kept; the default is 50
	Unlimited bool               `json:"unlimited"` // true: never cut, whatever Limit says
	Entries   []DHCPHistoryEntry `json:"entries"`   // newest first
}

// NewDHCPHistory returns an empty history with the default limit.
func NewDHCPHistory() DHCPHistory {
	return DHCPHistory{Limit: DefaultDHCPHistoryLimit}
}

// Normalize repairs a history read from disk or built by hand: a limit that
// is not a positive number (unless unlimited) becomes the default, and
// entries without an address, which nothing can use, are dropped.
func (h *DHCPHistory) Normalize() {
	if !h.Unlimited && h.Limit <= 0 {
		h.Limit = DefaultDHCPHistoryLimit
	}
	kept := make([]DHCPHistoryEntry, 0, len(h.Entries))
	for _, e := range h.Entries {
		if strings.TrimSpace(e.IP) == "" {
			continue
		}
		kept = append(kept, e)
	}
	h.Entries = kept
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
	if lim := h.EffectiveLimit(); lim > 0 && len(h.Entries) > lim {
		h.Entries = h.Entries[:lim:lim]
	}
}

// LatestForAdapter returns the newest entry of the adapter.
func (h *DHCPHistory) LatestForAdapter(adapter string) (DHCPHistoryEntry, bool) {
	for _, e := range h.Entries {
		if e.Adapter == adapter {
			return e, true
		}
	}
	return DHCPHistoryEntry{}, false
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
	h.Entries = append([]DHCPHistoryEntry{entry}, h.Entries...)
	h.Trim()
	return true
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

// DeleteAt removes the entry at index, reporting whether there was one.
func (h *DHCPHistory) DeleteAt(index int) bool {
	if index < 0 || index >= len(h.Entries) {
		return false
	}
	h.Entries = append(h.Entries[:index], h.Entries[index+1:]...)
	return true
}

// Clear removes every entry and keeps the limit settings.
func (h *DHCPHistory) Clear() {
	h.Entries = nil
}

// Clone returns a copy that shares no slice with h.
func (h DHCPHistory) Clone() DHCPHistory {
	c := h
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
