package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"netshift/internal/ipv6"
)

func sampleIPv6Record() IPv6RestoreRecord {
	before := ipv6.State{
		Target: ipv6.Target{GUID: "0A1B2C3D-0000-0000-0000-000000000001", Index: 12, Name: "以太网"},
		Up:     true,
		Addresses: []ipv6.Address{
			{IP: "fe80::1234", Prefix: 64, Origin: ipv6.OriginLinkLayer},
			{IP: "2001:db8::5", Prefix: 64, Origin: ipv6.OriginManual},
		},
		Gateways: []string{"fe80::1"},
		DNS:      ipv6.DNSState{Mode: ipv6.DNSManual, Servers: []string{"2001:db8::53"}},
	}
	return IPv6RestoreRecord{
		CreatedAt: time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC),
		Target:    before.Target,
		Before:    before,
		Steps: []ipv6.Step{
			{Kind: ipv6.StepAddAddress, Address: ipv6.Address{IP: "2001:db8::20", Prefix: 64, Origin: ipv6.OriginManual}},
			{Kind: ipv6.StepSetDNSManual, Servers: []string{"2001:db8::54", "fd00::53"}},
		},
	}
}

func TestIPv6RestoreRecordSaveLoadRoundTrip(t *testing.T) {
	s := New(t.TempDir())
	rec := sampleIPv6Record()
	path, err := s.SaveIPv6RestoreRecord(rec)
	if err != nil {
		t.Fatalf("SaveIPv6RestoreRecord: %v", err)
	}
	if filepath.Dir(path) != s.IPv6RestoresPath() {
		t.Errorf("record not under IPv6RestoresPath: %s", path)
	}
	if filepath.Base(path) != "0A1B2C3D-0000-0000-0000-000000000001-20261215-103000.json" {
		t.Errorf("record name = %s", filepath.Base(path))
	}
	if rec.ID != "" {
		t.Error("save must not mutate the caller's record ID")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"version": 1`, `"checksum": "sha256:`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("record file missing %q", want)
		}
	}
	got, err := s.LoadIPv6RestoreRecord(path)
	if err != nil {
		t.Fatalf("LoadIPv6RestoreRecord: %v", err)
	}
	if got.ID != "0A1B2C3D-0000-0000-0000-000000000001-20261215-103000" {
		t.Errorf("id = %q", got.ID)
	}
	want := rec
	want.ID = got.ID
	if !sameIPv6RestoreRecord(got, want) {
		t.Errorf("loaded record differs:\n got %+v\nwant %+v", got, want)
	}
	if len(got.Steps) != 2 || got.Steps[1].Servers[1] != "fd00::53" || got.Before.Addresses[0].Origin != ipv6.OriginLinkLayer {
		t.Errorf("loaded content = %+v", got)
	}
}

func TestIPv6RestoreRecordZeroTimeUsesStoreClock(t *testing.T) {
	s := New(t.TempDir())
	s.now = func() time.Time { return time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC) }
	rec := sampleIPv6Record()
	rec.CreatedAt = time.Time{}
	path, err := s.SaveIPv6RestoreRecord(rec)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(path) != "0A1B2C3D-0000-0000-0000-000000000001-20261215-110000.json" {
		t.Errorf("path = %s", path)
	}
	got, err := s.LoadIPv6RestoreRecord(path)
	if err != nil {
		t.Fatal(err)
	}
	if !got.CreatedAt.Equal(s.now()) {
		t.Errorf("created_at = %v", got.CreatedAt)
	}
}

func TestIPv6RestoreRecordRejectsIncomplete(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*IPv6RestoreRecord)
		want   string
	}{
		{"no target guid", func(r *IPv6RestoreRecord) { r.Target.GUID = "" }, "身份"},
		{"no index", func(r *IPv6RestoreRecord) { r.Target.Index = 0 }, "身份"},
		{"no steps", func(r *IPv6RestoreRecord) { r.Steps = nil }, "没有变更步骤"},
		{"before guid differs", func(r *IPv6RestoreRecord) { r.Before.GUID = "0A1B2C3D-0000-0000-0000-000000000002" }, "GUID 不一致"},
		{"before name differs", func(r *IPv6RestoreRecord) { r.Before.Name = "另一个网卡" }, "不一致"},
		{"before index differs", func(r *IPv6RestoreRecord) { r.Before.Index = 13 }, "不一致"},
		{"invalid step", func(r *IPv6RestoreRecord) {
			r.Steps = append(r.Steps, ipv6.Step{Kind: ipv6.StepAddAddress, Address: ipv6.Address{IP: "fe80::9", Prefix: 64}})
		}, "第 3 步无效"},
		{"unknown step kind", func(r *IPv6RestoreRecord) {
			r.Steps = []ipv6.Step{{Kind: ipv6.StepKind(77)}}
		}, "第 1 步无效"},
		{"dns step with address", func(r *IPv6RestoreRecord) {
			r.Steps = []ipv6.Step{{Kind: ipv6.StepSetDNSAuto, Address: ipv6.Address{IP: "2001:db8::20", Prefix: 64}}}
		}, "第 1 步无效"},
	}
	for _, c := range cases {
		s := New(t.TempDir())
		rec := sampleIPv6Record()
		c.mutate(&rec)
		if path, err := s.SaveIPv6RestoreRecord(rec); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error = %v (path %s), want containing %q", c.name, err, path, c.want)
		}
		if entries, _ := os.ReadDir(s.IPv6RestoresPath()); len(entries) != 0 {
			t.Errorf("%s: refused record left files behind: %v", c.name, entries)
		}
	}
}

func TestIPv6RestoreRecordTamperDetection(t *testing.T) {
	s := New(t.TempDir())
	path, err := s.SaveIPv6RestoreRecord(sampleIPv6Record())
	if err != nil {
		t.Fatal(err)
	}
	orig, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	write := func(data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// One address changed in the file: the checksum refuses it.
	tampered := []byte(strings.ReplaceAll(string(orig), "2001:db8::20", "2001:db8::21"))
	if string(tampered) == string(orig) {
		t.Fatal("test fixture did not change")
	}
	write(tampered)
	if _, err := s.LoadIPv6RestoreRecord(path); err == nil || !strings.Contains(err.Error(), "校验和不符") {
		t.Errorf("tampered record accepted or wrong error: %v", err)
	}

	// Newer layout version.
	write([]byte(strings.Replace(string(orig), `"version": 1`, `"version": 2`, 1)))
	if _, err := s.LoadIPv6RestoreRecord(path); err == nil || !strings.Contains(err.Error(), "版本") {
		t.Errorf("newer version accepted or wrong error: %v", err)
	}

	// Not JSON at all.
	write([]byte("not json"))
	if _, err := s.LoadIPv6RestoreRecord(path); err == nil || !strings.Contains(err.Error(), "不是 IPv6 恢复记录") {
		t.Errorf("garbage accepted or wrong error: %v", err)
	}

	// The record checks out but was moved to another name: the ID in it no
	// longer matches its file.
	write(orig)
	renamed := filepath.Join(s.IPv6RestoresPath(), "0A1B2C3D-0000-0000-0000-000000000001-20261215-103001.json")
	if err := os.Rename(path, renamed); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadIPv6RestoreRecord(renamed); err == nil || !strings.Contains(err.Error(), "与文件名不一致") {
		t.Errorf("renamed record accepted or wrong error: %v", err)
	}
}

func TestIPv6RestoreRecordRefusesPathsOutsideStoreDir(t *testing.T) {
	s := New(t.TempDir())
	other := New(t.TempDir())
	path, err := other.SaveIPv6RestoreRecord(sampleIPv6Record())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadIPv6RestoreRecord(path); err == nil || !strings.Contains(err.Error(), "不是本数据目录下") {
		t.Errorf("foreign record accepted: %v", err)
	}
	if _, err := s.LoadIPv6RestoreRecord(filepath.Join(s.Dir, "ip.dat")); err == nil || !strings.Contains(err.Error(), "不是本数据目录下") {
		t.Errorf("non-record path accepted: %v", err)
	}
	if _, err := s.LoadIPv6RestoreRecord(filepath.Join(s.IPv6RestoresPath(), "..", "x.json")); err == nil || !strings.Contains(err.Error(), "不是本数据目录下") {
		t.Errorf("escaped path accepted: %v", err)
	}
	if _, err := s.LoadIPv6RestoreRecord(filepath.Join(s.IPv6RestoresPath(), "missing.json")); err == nil {
		t.Error("missing record loaded")
	}
}

func TestIPv6RestoreRecordNeverOverwrites(t *testing.T) {
	s := New(t.TempDir())
	rec := sampleIPv6Record()
	first, err := s.SaveIPv6RestoreRecord(rec)
	if err != nil {
		t.Fatal(err)
	}
	firstRaw, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	second := rec
	second.Steps = []ipv6.Step{{Kind: ipv6.StepSetDNSAuto}}
	path2, err := s.SaveIPv6RestoreRecord(second)
	if err != nil {
		t.Fatal(err)
	}
	if path2 == first {
		t.Fatal("second save reused the first record's file")
	}
	if filepath.Base(path2) != "0A1B2C3D-0000-0000-0000-000000000001-20261215-103000-1.json" {
		t.Errorf("second name = %s", filepath.Base(path2))
	}
	after, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(firstRaw) {
		t.Error("first record was rewritten by the second save")
	}
	got2, err := s.LoadIPv6RestoreRecord(path2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got2.Steps) != 1 || got2.Steps[0].Kind != ipv6.StepSetDNSAuto {
		t.Errorf("second record = %+v", got2)
	}
}

func TestIPv6RestoreRecordSaveFailureLeavesNothing(t *testing.T) {
	s := New(t.TempDir())
	// A plain file where the record directory should be makes creating the
	// directory fail.
	if err := os.WriteFile(s.IPv6RestoresPath(), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveIPv6RestoreRecord(sampleIPv6Record()); err == nil {
		t.Fatal("save succeeded without a record directory")
	}
}

func TestListIPv6RestoreRecords(t *testing.T) {
	s := New(t.TempDir())
	if records, invalid, err := s.ListIPv6RestoreRecords("0A1B2C3D-0000-0000-0000-000000000001"); err != nil || len(records) != 0 || len(invalid) != 0 {
		t.Fatalf("missing directory should list nothing: %v %v %v", records, invalid, err)
	}
	recA := sampleIPv6Record()
	pathA, err := s.SaveIPv6RestoreRecord(recA)
	if err != nil {
		t.Fatal(err)
	}
	recB := sampleIPv6Record()
	recB.CreatedAt = recA.CreatedAt.Add(2 * time.Minute)
	pathB, err := s.SaveIPv6RestoreRecord(recB)
	if err != nil {
		t.Fatal(err)
	}
	other := sampleIPv6Record()
	other.Target.GUID = "0A1B2C3D-0000-0000-0000-000000000002"
	other.Before.GUID = other.Target.GUID
	if _, err := s.SaveIPv6RestoreRecord(other); err != nil {
		t.Fatal(err)
	}
	// A damaged record with this adapter's prefix is reported, not listed.
	damaged := filepath.Join(s.IPv6RestoresPath(), "0A1B2C3D-0000-0000-0000-000000000001-20261215-120000.json")
	if err := os.WriteFile(damaged, []byte(`{"version":1,"checksum":"sha256:00","record":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// A file of another adapter is ignored entirely.
	if err := os.WriteFile(filepath.Join(s.IPv6RestoresPath(), "0A1B2C3D-0000-0000-0000-000000000002-broken.json"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	records, invalid, err := s.ListIPv6RestoreRecords("{0a1b2c3d-0000-0000-0000-000000000001}")
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 {
		t.Fatalf("records = %d, want 2", len(records))
	}
	if records[0].ID != strings.TrimSuffix(filepath.Base(pathB), ".json") || records[1].ID != strings.TrimSuffix(filepath.Base(pathA), ".json") {
		t.Errorf("records not newest first: %s, %s", records[0].ID, records[1].ID)
	}
	if len(invalid) != 1 || invalid[0] != filepath.Base(damaged) {
		t.Errorf("invalid = %v", invalid)
	}
	if _, _, err := s.ListIPv6RestoreRecords(""); err == nil {
		t.Error("blank GUID should be refused")
	}
}
