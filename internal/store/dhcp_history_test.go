package store

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"netshift/internal/model"
)

func testDHCPHistory() model.DHCPHistory {
	h := model.NewDHCPHistory()
	at := time.Date(2026, 12, 2, 10, 20, 1, 0, time.Local)
	h.Entries = []model.DHCPHistoryEntry{
		{At: at, Adapter: "以太网", AdapterType: "以太网", MAC: "02-1A-2B-3C-4D-5E", IP: "192.168.1.33",
			Mask: "255.255.255.0", Gateway: "192.168.1.1", DNS: []string{"223.5.5.5", "114.114.114.114"}, Source: "恢复DHCP"},
		{At: at.Add(-time.Hour), Adapter: "WLAN", AdapterType: "Wi-Fi", MAC: "02-1A-2B-3C-4D-5F", IP: "192.168.10.25",
			Mask: "255.255.255.0", Gateway: "192.168.10.1", DNS: []string{"192.168.10.1"}, Source: "自动检测"},
	}
	return h
}

func TestLoadDHCPHistoryMissingFile(t *testing.T) {
	s := New(t.TempDir())
	got, err := s.LoadDHCPHistory()
	if err != nil {
		t.Fatal(err)
	}
	if got.Limit != 50 || got.Unlimited || len(got.Entries) != 0 {
		t.Errorf("missing file: %+v, want the default empty history", got)
	}
}

func TestLoadDHCPHistoryEmptyFile(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	if err := os.WriteFile(s.DHCPHistoryPath(), []byte("  \r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadDHCPHistory()
	if err != nil || got.Limit != 50 || len(got.Entries) != 0 {
		t.Fatalf("empty file: %+v, %v", got, err)
	}
	// Nothing was backed up: an empty file has nothing worth keeping.
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("an empty file produced extra files: %v", entries)
	}
}

func TestSaveDHCPHistoryWritesBOMAndRoundTrips(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	in := testDHCPHistory()
	in.SetLimit(200, false)
	if err := s.SaveDHCPHistory(in); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(s.DHCPHistoryPath())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatalf("dhcp_history.json does not start with a UTF-8 BOM: %x", raw[:3])
	}
	if !bytes.HasSuffix(raw, []byte("\n")) {
		t.Error("the file does not end with a newline")
	}
	for _, want := range []string{`"limit": 200`, `"unlimited": false`, "以太网", "恢复DHCP", "192.168.1.33"} {
		if !bytes.Contains(raw, []byte(want)) {
			t.Errorf("file is missing %q:\n%s", want, raw)
		}
	}
	// No temporary file is left behind by the atomic write.
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != DHCPHistoryFile {
		t.Errorf("directory holds %v, want only %s", entries, DHCPHistoryFile)
	}

	got, err := s.LoadDHCPHistory()
	if err != nil {
		t.Fatal(err)
	}
	if got.Limit != 200 || got.Unlimited || len(got.Entries) != 2 {
		t.Fatalf("round trip = %+v", got)
	}
	first := got.Entries[0]
	if !first.At.Equal(in.Entries[0].At) || first.Adapter != "以太网" || first.AdapterType != "以太网" ||
		first.MAC != "02-1A-2B-3C-4D-5E" || first.IP != "192.168.1.33" || first.Mask != "255.255.255.0" ||
		first.Gateway != "192.168.1.1" || strings.Join(first.DNS, ";") != "223.5.5.5;114.114.114.114" || first.Source != "恢复DHCP" {
		t.Errorf("first entry = %+v", first)
	}
	if got.Entries[1].Adapter != "WLAN" || got.Entries[1].AdapterType != "Wi-Fi" || got.Entries[1].Source != "自动检测" {
		t.Errorf("second entry = %+v", got.Entries[1])
	}

	// Unlimited round-trips too, and keeps the stored limit.
	in.SetLimit(0, true)
	if err := s.SaveDHCPHistory(in); err != nil {
		t.Fatal(err)
	}
	got, err = s.LoadDHCPHistory()
	if err != nil || !got.Unlimited || got.Limit != 200 || got.EffectiveLimit() != 0 {
		t.Errorf("unlimited round trip = %+v, %v", got, err)
	}
}

func TestSaveDHCPHistoryCutsBeforeWriting(t *testing.T) {
	s := New(t.TempDir())
	h := model.DHCPHistory{Limit: 5}
	for i := 0; i < 12; i++ {
		h.Entries = append(h.Entries, model.DHCPHistoryEntry{Adapter: "以太网", IP: "10.0.0." + string(rune('0'+i))})
	}
	// One entry without an address, which Normalize drops, in the caller's slice.
	h.Entries = append(h.Entries, model.DHCPHistoryEntry{Adapter: "以太网"})
	if err := s.SaveDHCPHistory(h); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadDHCPHistory()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Entries) != 5 || got.Entries[0].IP != "10.0.0.0" || got.Entries[4].IP != "10.0.0.4" {
		t.Errorf("saved history = %+v, want the first 5 of 12", got.Entries)
	}
	// The caller's slice is untouched: Save worked on a copy.
	if len(h.Entries) != 13 || h.Entries[12].IP != "" {
		t.Errorf("SaveDHCPHistory changed the caller's history: %d entries, last = %+v", len(h.Entries), h.Entries[len(h.Entries)-1])
	}
}

func TestLoadDHCPHistoryNormalizesAndCuts(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	var b strings.Builder
	b.WriteString(`{"limit": 0, "unlimited": false, "entries": [`)
	for i := 0; i < 60; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"at":"2026-12-02T10:20:01+08:00","adapter":"以太网","ip":"10.0.0.%d","source":"自动检测"}`, i)
	}
	b.WriteString(`]}`)
	if err := os.WriteFile(s.DHCPHistoryPath(), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadDHCPHistory()
	if err != nil {
		t.Fatal(err)
	}
	if got.Limit != 50 || len(got.Entries) != 50 {
		t.Fatalf("limit 0 and 60 entries loaded as limit %d, %d entries; want 50 and 50", got.Limit, len(got.Entries))
	}
	if got.Entries[0].IP != "10.0.0.0" || got.Entries[49].Source != "自动检测" {
		t.Errorf("entries were not kept in order: %+v", got.Entries[:1])
	}

	// An unlimited file keeps every entry.
	raw := []byte(`{"limit": 0, "unlimited": true, "entries": [` +
		`{"adapter":"以太网","ip":"10.0.0.1"},{"adapter":"以太网","ip":"10.0.0.2"},{"adapter":"WLAN","ip":""}]}`)
	if err := os.WriteFile(s.DHCPHistoryPath(), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = s.LoadDHCPHistory()
	if err != nil || !got.Unlimited || len(got.Entries) != 2 || got.Limit != 0 || got.LimitText() != "50" {
		t.Errorf("unlimited file = %+v (limit text %q), %v", got, got.LimitText(), err)
	}
}

// TestLoadDHCPHistoryUTF16LE reads the file as Notepad's "Unicode" saves it.
func TestLoadDHCPHistoryUTF16LE(t *testing.T) {
	s := New(t.TempDir())
	body := `{"limit": 100, "entries": [{"at": "2026-12-02T10:20:01+08:00", "adapter": "以太网", "ip": "192.168.1.33", "source": "自动检测"}]}`
	raw := append([]byte{0xFF, 0xFE}, utf16LE(body)...)
	if err := os.WriteFile(s.DHCPHistoryPath(), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadDHCPHistory()
	if err != nil {
		t.Fatal(err)
	}
	if got.Limit != 100 || len(got.Entries) != 1 || got.Entries[0].Adapter != "以太网" || got.Entries[0].Source != "自动检测" {
		t.Errorf("UTF-16LE history = %+v", got)
	}
}

func TestLoadDHCPHistoryCorruptFileIsBackedUp(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	raw := []byte("\xEF\xBB\xBF{\"limit\": 50, \"entries\": [{\"adapter\": \"以太网\", \"ip\": \"192.168.1.33\"")
	if err := os.WriteFile(s.DHCPHistoryPath(), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadDHCPHistory()
	if err == nil {
		t.Fatal("a truncated JSON file loaded without an error")
	}
	if !strings.Contains(err.Error(), "已备份") {
		t.Errorf("error = %v, want it to name the backup", err)
	}
	if got.Limit != 50 || len(got.Entries) != 0 {
		t.Errorf("a damaged file yielded %+v, want the default empty history", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var backup []byte
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "dhcp_history.json.bak-") {
			backup, err = os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	if backup == nil {
		t.Fatalf("the damaged file was not backed up: %v", entries)
	}
	if !bytes.Equal(backup, raw) {
		t.Errorf("backup differs from the original file")
	}
	// The original stays where it was: the backup is a copy, nothing is lost
	// if the user wants to look at it.
	still, err := os.ReadFile(s.DHCPHistoryPath())
	if err != nil || !bytes.Equal(still, raw) {
		t.Errorf("the original file was changed: %v", err)
	}
}

func TestLogRoutesSingleTargetMatchesLogRoute(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local)
	legacy := LogRoute(now, "北京总部", "PC-0001", "以太网", "10.0.0.0", "255.0.0.0", "192.168.1.1", "备注文字")
	one := LogRoutes(now, "北京总部", "PC-0001", "以太网",
		[]RouteLogTarget{{Net: "10.0.0.0", Mask: "255.0.0.0"}}, "192.168.1.1", "备注文字")
	if one != legacy {
		t.Errorf("one target reads differently from LogRoute:\n%s\n---\n%s", one, legacy)
	}
	none := LogRoutes(now, "北京总部", "PC-0001", "以太网", nil, "192.168.1.1", "")
	if !strings.Contains(none, "操作：内网分流路由") || !strings.Contains(none, "网卡：以太网") {
		t.Errorf("no target lost the header:\n%s", none)
	}
}

func TestLogRoutesMultipleTargets(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local)
	text := LogRoutes(now, "北京总部", "", "以太网", []RouteLogTarget{
		{Net: "10.0.0.0", Mask: "255.0.0.0"},
		{Net: "172.16.0.0", Mask: "255.240.0.0"},
		{Net: "192.168.1.0", Mask: "255.255.255.0", Direct: true},
	}, "192.168.1.1", "共 3 个网段，1 个直连未添加")
	for _, want := range []string{
		"时间：2026-12-02 10:00:00",
		"操作：内网分流路由",
		"项目地点：北京总部",
		"网卡：以太网",
		"目标网段（共 3 个）：",
		"  10.0.0.0 255.0.0.0\n",
		"  172.16.0.0 255.240.0.0\n",
		"  192.168.1.0 255.255.255.0（直连，未添加）\n",
		"下一跳网关：192.168.1.1",
		"备注：共 3 个网段，1 个直连未添加",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("multi-target log is missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "系统名称") {
		t.Errorf("an empty system name was written:\n%s", text)
	}
	if strings.Count(text, "===============================\n") != 2 {
		t.Errorf("the entry is not closed by the rule:\n%s", text)
	}
}
