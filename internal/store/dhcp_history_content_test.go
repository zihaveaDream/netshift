package store

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"netshift/internal/model"
)

// threeLeases is the history of the regression: three records whose DNS
// servers differ from the addresses, so a search for an address finds
// nothing until an entry is edited to hold it.
func threeLeases() model.DHCPHistory {
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	h := model.NewDHCPHistory()
	h.SetLimit(0, true)
	h.Entries = []model.DHCPHistoryEntry{
		{Adapter: "以太网", IP: "192.0.2.10", Mask: "255.255.255.0", Gateway: "192.0.2.1", DNS: []string{"192.0.2.53"}, Source: "自动检测", At: base},
		{Adapter: "WLAN", IP: "192.0.2.11", Mask: "255.255.255.0", Gateway: "192.0.2.1", DNS: []string{"192.0.2.53"}, Source: "自动检测", At: base.Add(time.Minute)},
		{Adapter: "以太网", IP: "192.0.2.12", Mask: "255.255.255.0", Gateway: "192.0.2.1", DNS: []string{"192.0.2.53"}, Source: "自动检测", At: base.Add(2 * time.Minute)},
	}
	return h
}

// TestLeaseEditSurvivesRoundTrip is the regression for a save skipped after
// an entry was edited in place: the filter and the save must see the edit,
// not a summary of the list's ends. Every edit is made in place, without
// any method of the history, after the caches and the file were written.
func TestLeaseEditSurvivesRoundTrip(t *testing.T) {
	type edit struct {
		name  string
		idx   int // the entry the edit changes
		apply func(h *model.DHCPHistory)
		query string // finds the edited entry, and nothing before the edit
	}
	middle := func(f func(e *model.DHCPHistoryEntry)) func(h *model.DHCPHistory) {
		return func(h *model.DHCPHistory) { f(&h.Entries[1]) }
	}
	edits := []edit{
		{"middle DNS in place", 1, middle(func(e *model.DHCPHistoryEntry) { e.DNS[0] = "192.0.2.54" }), "192.0.2.54"},
		{"middle mask in place", 1, middle(func(e *model.DHCPHistoryEntry) { e.Mask = "255.255.0.0" }), "255.255.0.0"},
		{"middle gateway in place", 1, middle(func(e *model.DHCPHistoryEntry) { e.Gateway = "192.0.2.254" }), "192.0.2.254"},
		{"middle IP in place", 1, middle(func(e *model.DHCPHistoryEntry) { e.IP = "192.0.2.99" }), "192.0.2.99"},
		{"first DNS in place", 0, func(h *model.DHCPHistory) { h.Entries[0].DNS[0] = "192.0.2.54" }, "192.0.2.54"},
		{"last DNS in place", 2, func(h *model.DHCPHistory) { h.Entries[2].DNS[0] = "192.0.2.54" }, "192.0.2.54"},
		{"middle source in place", 1, middle(func(e *model.DHCPHistoryEntry) { e.Source = "手动采集" }), "手动采集"},
		{"middle record replaced in place", 1, middle(func(e *model.DHCPHistoryEntry) {
			*e = model.DHCPHistoryEntry{Adapter: "VPN", IP: "10.9.9.9", DNS: []string{"10.9.9.1"}, At: e.At}
		}), "10.9.9.9"},
		{"whole slice replaced, same ends", 1, func(h *model.DHCPHistory) {
			other := threeLeases()
			other.Entries[1].DNS = []string{"192.0.2.54"}
			h.Entries = other.Entries
		}, "192.0.2.54"},
	}
	for _, tc := range edits {
		t.Run(tc.name, func(t *testing.T) {
			s := New(t.TempDir())
			h := threeLeases()
			if err := s.SaveDHCPHistory(h); err != nil {
				t.Fatal(err)
			}
			// Warm every cache on the old content.
			if rows := h.Filter(tc.query, ""); len(rows) != 0 {
				t.Fatalf("precondition: %q matched %v", tc.query, rows)
			}
			h.Adapters()
			h.LatestForAdapter("WLAN")
			tc.apply(&h)
			wantIdx := tc.idx
			if rows := h.Filter(tc.query, ""); len(rows) != 1 || rows[0] != wantIdx {
				t.Fatalf("after the edit Filter(%q) = %v, want [%d]", tc.query, rows, wantIdx)
			}
			if err := s.SaveDHCPHistory(h); err != nil {
				t.Fatalf("save after the edit: %v", err)
			}
			if s.writes != 2 {
				t.Errorf("writes = %d, want 2: the edited history was not written", s.writes)
			}
			loaded, err := s.LoadDHCPHistory()
			if err != nil {
				t.Fatal(err)
			}
			if len(loaded.Entries) != 3 || !model.SameHistoryContent(loaded, h) {
				t.Errorf("the file does not hold the edited history:\nfile   %+v\nmemory %+v", loaded.Entries, h.Entries)
			}
			if rows := loaded.Filter(tc.query, ""); len(rows) != 1 || rows[0] != wantIdx {
				t.Errorf("the loaded file's filter = %v", rows)
			}
			// Saving the same content again, through another equal history,
			// is still free.
			before := s.writes
			twin := h
			twin.Entries = append([]model.DHCPHistoryEntry(nil), h.Entries...)
			if err := s.SaveDHCPHistory(twin); err != nil {
				t.Fatal(err)
			}
			if s.writes != before {
				t.Errorf("an equal history was written again: writes %d → %d", before, s.writes)
			}
		})
	}
}

// TestDHCPHistorySaveSeesInPlaceEditAfterSkip checks the sequence the app
// runs: a save, a redundant save that is skipped, then an in-place edit and
// a save that must go through.
func TestDHCPHistorySaveSeesInPlaceEditAfterSkip(t *testing.T) {
	s := New(t.TempDir())
	h := threeLeases()
	if err := s.SaveDHCPHistory(h); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveDHCPHistory(h); err != nil {
		t.Fatal(err)
	}
	if s.writes != 1 {
		t.Fatalf("precondition: the second save was not skipped (writes = %d)", s.writes)
	}
	h.Entries[1].DNS[0] = "192.0.2.54"
	if err := s.SaveDHCPHistory(h); err != nil {
		t.Fatal(err)
	}
	if s.writes != 2 {
		t.Fatalf("the save after the in-place edit was skipped: writes = %d", s.writes)
	}
	loaded, _ := s.LoadDHCPHistory()
	if loaded.Entries[1].DNS[0] != "192.0.2.54" {
		t.Errorf("file DNS = %v", loaded.Entries[1].DNS)
	}
	// A limit change without an entry change is written too.
	h.Limit = 7
	h.Unlimited = false
	h.Trim()
	if err := s.SaveDHCPHistory(h); err != nil {
		t.Fatal(err)
	}
	if s.writes != 3 || len(loaded.Entries) != 3 {
		t.Errorf("writes = %d", s.writes)
	}
	loaded, _ = s.LoadDHCPHistory()
	if loaded.Limit != 7 || !model.SameHistoryContent(loaded, h) {
		t.Errorf("file = %+v", loaded)
	}
}

// TestNormalizedCopyDropsAllEmptyDNS checks the normalization of a DNS list
// that holds only empty servers: it must become no list at all, as Clone
// and Record make it, and the file must not carry it.
func TestNormalizedCopyDropsAllEmptyDNS(t *testing.T) {
	for _, dns := range [][]string{{""}, {"", ""}, {" ", ""}, nil, {}} {
		h := model.DHCPHistory{Limit: 5, Entries: []model.DHCPHistoryEntry{
			{Adapter: "以太网", IP: "192.0.2.10", DNS: dns},
			{Adapter: "WLAN", IP: "192.0.2.11", DNS: []string{" 192.0.2.53 ", ""}},
		}}
		c := h.NormalizedCopy()
		if got := c.Entries[0].DNS; got != nil {
			t.Errorf("DNS %q normalized to %q, want nil", dns, got)
		}
		if got := c.Entries[1].DNS; strings.Join(got, "|") != "192.0.2.53" {
			t.Errorf("DNS %q normalized to %q", c.Entries[1].DNS, got)
		}
		s := New(t.TempDir())
		if err := s.SaveDHCPHistory(h); err != nil {
			t.Fatal(err)
		}
		raw, _ := os.ReadFile(s.DHCPHistoryPath())
		if bytes.Contains(raw, []byte(`""`)) || bytes.Contains(raw, []byte(`"dns": []`)) || bytes.Contains(raw, []byte(`"dns":[]`)) {
			t.Errorf("the file carries an empty DNS server:\n%s", raw)
		}
		loaded, _ := s.LoadDHCPHistory()
		if loaded.Entries[0].DNS != nil || strings.Join(loaded.Entries[1].DNS, "|") != "192.0.2.53" {
			t.Errorf("loaded DNS = %v / %v", loaded.Entries[0].DNS, loaded.Entries[1].DNS)
		}
	}
}

// TestBackupHistoryNeverOverwritesAnExistingBackup checks the backup of a
// damaged file is created exclusively: a file of the same second's name is
// left as it is and the next number is used; the backup holds the original
// bytes; and once every number is taken the backup fails, which keeps the
// overwrite protection in place.
func TestBackupHistoryNeverOverwritesAnExistingBackup(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	at := time.Date(2026, 12, 14, 10, 0, 0, 0, time.Local)
	s.now = func() time.Time { return at }
	damaged := []byte("\xEF\xBB\xBF{\"limit\": 50, \"entries\": [{\"adapter\": \"以太网\", \"ip\": \"192.168.1.33\"")
	if err := os.WriteFile(s.DHCPHistoryPath(), damaged, 0o644); err != nil {
		t.Fatal(err)
	}
	// An older backup of the same second's name, with other content.
	base := s.dhcpHistoryBackupPath(at)
	older := []byte("older backup, not to be lost")
	if err := os.WriteFile(base, older, 0o644); err != nil {
		t.Fatal(err)
	}
	h, err := s.LoadDHCPHistory()
	if err == nil || !strings.Contains(err.Error(), "已备份") {
		t.Fatalf("load error = %v, want a backed-up damaged file", err)
	}
	if got, _ := os.ReadFile(base); !bytes.Equal(got, older) {
		t.Errorf("the older backup was overwritten: %q", got)
	}
	numbered := base + "-1"
	if got, err := os.ReadFile(numbered); err != nil || !bytes.Equal(got, damaged) {
		t.Errorf("numbered backup = %d bytes, %v, want the damaged original (%d bytes)", len(got), err, len(damaged))
	}
	if s.damaged {
		t.Error("the store still considers the file damaged after a good backup")
	}
	// The second damaged file of the same second goes to -2.
	if err := os.WriteFile(s.DHCPHistoryPath(), []byte("{also broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadDHCPHistory(); err == nil {
		t.Fatal("the second damaged file loaded without an error")
	}
	if got, _ := os.ReadFile(base + "-2"); string(got) != "{also broken" {
		t.Errorf("second numbered backup = %q", got)
	}
	if got, _ := os.ReadFile(base); !bytes.Equal(got, older) {
		t.Errorf("the older backup changed: %q", got)
	}
	// Every name taken: the backup fails, the file is marked unbacked, and a
	// save is refused.
	for n := 3; n < dhcpBackupAttempts; n++ {
		if err := os.WriteFile(fmt.Sprintf("%s-%d", base, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(s.DHCPHistoryPath(), []byte("{broken again"), 0o644); err != nil {
		t.Fatal(err)
	}
	h, err = s.LoadDHCPHistory()
	if err == nil || !strings.Contains(err.Error(), "无法备份") {
		t.Fatalf("load error = %v, want the backup to have failed", err)
	}
	if !s.damaged {
		t.Fatal("the store did not mark the file damaged and unbacked")
	}
	if err := s.SaveDHCPHistory(h); err == nil || !strings.Contains(err.Error(), "已阻止") {
		t.Fatalf("save over the unbacked damaged file = %v, want it refused", err)
	}
	if got, _ := os.ReadFile(s.DHCPHistoryPath()); string(got) != "{broken again" {
		t.Errorf("the damaged original changed: %q", got)
	}
}
