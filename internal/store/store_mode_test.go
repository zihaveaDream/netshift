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

// oldFormatFile is an ip.dat as v0.1.x wrote it: no mode keys.
const oldFormatFile = "\ufeff; NetShift 配置文件\n; 每个 [方案名] 是一份可应用的配置，日期格式为 RFC3339\n" +
	"[办公室]\nLocation=北京-XX\nAdapter=以太网\nDHCP=0\nIPv4=192.168.1.10\nMasks=255.255.255.0\n" +
	"Gateways=192.168.1.1\nDNS=192.168.1.1;8.8.8.8\nUsage=3\nUpdatedAt=2026-11-25T10:00:00+08:00\n"

func writeFile(t *testing.T, s *Store, content string) []byte {
	t.Helper()
	raw := []byte(content)
	if err := os.WriteFile(filepath.Join(s.Dir, ProfileFile), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return raw
}

func names(t *testing.T, s *Store, prefix string) []string {
	t.Helper()
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), prefix) {
			out = append(out, e.Name())
		}
	}
	return out
}

// TestOldFormatReadsAsLegacy: a file from before the modes existed loads
// with every mode legacy, which resolves to the old behaviour, and saving
// it unchanged keeps the old shape — no mode keys appear and no migration
// backup is made.
func TestOldFormatReadsAsLegacy(t *testing.T) {
	s := New(t.TempDir())
	writeFile(t, s, oldFormatFile)
	loaded, err := s.Load()
	if err != nil || len(loaded) != 1 {
		t.Fatalf("Load() = %+v, %v", loaded, err)
	}
	p := loaded[0]
	if p.AddressMode != model.ModeLegacy || p.DNSMode != model.ModeLegacy || p.InterfaceMetric.Mode != model.ModeLegacy {
		t.Errorf("modes of an old file = %q %q %q, want all legacy", p.AddressMode, p.DNSMode, p.InterfaceMetric.Mode)
	}
	if p.EffectiveAddressMode() != model.ModeManual || p.EffectiveDNSMode() != model.ModeManual {
		t.Errorf("old static record resolves to %q %q, want manual/manual", p.EffectiveAddressMode(), p.EffectiveDNSMode())
	}
	if err := s.Save(loaded); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(s.Dir, ProfileFile))
	if hasModeKeys(string(raw)) {
		t.Errorf("saving an unchanged old file wrote mode keys:\n%s", raw)
	}
	if got := names(t, s, "ip.dat.bak-migration-"); len(got) != 0 {
		t.Errorf("an unchanged old file triggered a migration backup: %v", got)
	}
}

// TestFirstSaveInTheNewShapeBacksUpTheOldFile: replacing a pre-v0.2.0 file
// with one carrying a mode is the first migration — the old bytes are copied
// to ip.dat.bak-migration-<time> and verified before the switch; the new
// file holds the modes and loads them back; saving again in the new shape
// makes no second backup.
func TestFirstSaveInTheNewShapeBacksUpTheOldFile(t *testing.T) {
	s := New(t.TempDir())
	original := writeFile(t, s, oldFormatFile)
	stamp := time.Date(2026, 12, 15, 9, 0, 0, 0, time.Local)
	defer setMigrationNow(t, stamp)()

	loaded, _ := s.Load()
	loaded[0].AddressMode = model.ModeManual
	loaded[0].DNSMode = model.ModeManual
	loaded[0].InterfaceMetric = model.MetricSetting{Mode: model.ModeManual, Value: 7}
	if err := s.Save(loaded); err != nil {
		t.Fatalf("Save() = %v", err)
	}
	want := filepath.Join(s.Dir, "ip.dat.bak-migration-"+stamp.Format("20060102-150405"))
	if got := names(t, s, "ip.dat.bak-migration-"); len(got) != 1 || filepath.Join(s.Dir, got[0]) != want {
		t.Fatalf("migration backups = %v, want %s", got, want)
	}
	if back, err := os.ReadFile(want); err != nil || !bytes.Equal(back, original) {
		t.Errorf("the migration backup is not the old file's bytes: %v", err)
	}
	raw, _ := os.ReadFile(filepath.Join(s.Dir, ProfileFile))
	for _, key := range []string{"AddressMode=", "DNSMode=manual", "InterfaceMetric=manual", "InterfaceMetricValue=7"} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("the new file lacks %s:\n%s", key, raw)
		}
	}
	reloaded, _ := s.Load()
	if p := reloaded[0]; p.DNSMode != model.ModeManual || p.InterfaceMetric != (model.MetricSetting{Mode: model.ModeManual, Value: 7}) || p.AddressMode != model.ModeManual {
		t.Errorf("modes after reload = %q %q %+v", p.AddressMode, p.DNSMode, p.InterfaceMetric)
	}
	// Saving again in the new shape is not a migration.
	loaded2, _ := s.Load()
	loaded2[0].Usage = 4
	if err := s.Save(loaded2); err != nil {
		t.Fatal(err)
	}
	if got := names(t, s, "ip.dat.bak-migration-"); len(got) != 1 {
		t.Errorf("a second migration backup was made: %v", got)
	}
	// The first-ever save needs no backup: there is no old file.
	s2 := New(t.TempDir())
	if err := s2.Save([]model.Profile{{Name: "x", DHCP: true, DNSMode: model.ModeAuto}}); err != nil {
		t.Fatal(err)
	}
	if got := names(t, s2, "ip.dat.bak-"); len(got) != 0 {
		t.Errorf("the first save made a backup: %v", got)
	}
}

// setMigrationNow fixes the clock the migration backup is stamped with, and
// returns the function that restores it.
func setMigrationNow(t *testing.T, now time.Time) func() {
	t.Helper()
	previous := migrationNow
	migrationNow = func() time.Time { return now }
	return func() { migrationNow = previous }
}

// TestMigrationBackupFailureKeepsTheOldFile: when the backup cannot be made
// — every name it could take is taken — the save is refused, the old file
// keeps its bytes and no temporary file is left.
func TestMigrationBackupFailureKeepsTheOldFile(t *testing.T) {
	s := New(t.TempDir())
	original := writeFile(t, s, oldFormatFile)
	stamp := time.Date(2026, 12, 15, 9, 30, 0, 0, time.Local)
	defer setMigrationNow(t, stamp)()
	base := "ip.dat.bak-migration-" + stamp.Format("20060102-150405")
	for n := 1; n <= freeNameTries; n++ {
		name := base
		if n > 1 {
			name = fmt.Sprintf("%s-%d", base, n)
		}
		if err := os.Mkdir(filepath.Join(s.Dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	loaded, _ := s.Load()
	loaded[0].AddressMode = model.ModeManual
	err := s.Save(loaded)
	if err == nil || !strings.Contains(err.Error(), "备份迁移前的 ip.dat 失败，未保存") {
		t.Fatalf("Save() = %v, want the migration backup failure reported", err)
	}
	if after, _ := os.ReadFile(filepath.Join(s.Dir, ProfileFile)); !bytes.Equal(after, original) {
		t.Error("the refused save changed the old file")
	}
	if _, err := os.Stat(filepath.Join(s.Dir, ProfileFile+".tmp")); !os.IsNotExist(err) {
		t.Errorf("a temporary file was left behind (%v)", err)
	}
}

// TestNewShapeRoundTripsEveryMode: each address mode, DNS mode and metric
// setting, in combination, survives Save and Load exactly; a legacy field
// stays absent and reads back legacy.
func TestNewShapeRoundTripsEveryMode(t *testing.T) {
	s := New(t.TempDir())
	label := func(m model.Mode) string {
		if m == model.ModeLegacy {
			return "legacy"
		}
		return m.String()
	}
	var in []model.Profile
	for _, addr := range []model.Mode{model.ModeLegacy, model.ModeAuto, model.ModeManual, model.ModeKeep} {
		for _, dns := range []model.Mode{model.ModeLegacy, model.ModeAuto, model.ModeManual, model.ModeKeep} {
			for _, metric := range []model.MetricSetting{{}, {Mode: model.ModeAuto}, {Mode: model.ModeManual, Value: 25}, {Mode: model.ModeKeep}} {
				in = append(in, model.Profile{
					Name: fmt.Sprintf("%s-%s-%s-%d", label(addr), label(dns), label(metric.Mode), metric.Value), DHCP: addr == model.ModeAuto,
					AddressMode: addr, DNSMode: dns, InterfaceMetric: metric,
					IPv4: []string{"10.0.0.1"}, Masks: []string{"255.0.0.0"}, DNS: []string{"1.1.1.1"},
				})
			}
		}
	}
	if err := s.Save(in); err != nil {
		t.Fatalf("Save() = %v", err)
	}
	got, err := s.Load()
	if err != nil || len(got) != len(in) {
		t.Fatalf("Load() = %d profiles, %v", len(got), err)
	}
	byName := map[string]model.Profile{}
	for _, p := range got {
		byName[p.Name] = p
	}
	for _, want := range in {
		p := byName[want.Name]
		if p.AddressMode != want.AddressMode || p.DNSMode != want.DNSMode || p.InterfaceMetric != want.InterfaceMetric || p.DHCP != want.DHCP {
			t.Errorf("%s: modes = %q %q %+v dhcp %v, want %q %q %+v dhcp %v", want.Name,
				p.AddressMode, p.DNSMode, p.InterfaceMetric, p.DHCP, want.AddressMode, want.DNSMode, want.InterfaceMetric, want.DHCP)
		}
	}
	// A manual value is kept even for an automatic metric; only the mode is
	// applied, and the value is not written for it.
	if p := byName["legacy-legacy-manual-25"]; p.InterfaceMetric.Value != 25 {
		t.Errorf("manual metric value lost: %+v", p.InterfaceMetric)
	}
}

// TestUnknownModeIsRefusedNotSilentlyDropped: a mode value this version
// does not know cannot be written — the file would read it back as legacy,
// which Save reports instead of losing it.
func TestUnknownModeIsRefusedNotSilentlyDropped(t *testing.T) {
	s := New(t.TempDir())
	for name, p := range map[string]model.Profile{
		"address": {Name: "x", AddressMode: "sometimes"},
		"dns":     {Name: "x", DNSMode: "sometimes"},
		"metric":  {Name: "x", InterfaceMetric: model.MetricSetting{Mode: "sometimes"}},
	} {
		err := s.Save([]model.Profile{p})
		if err == nil || !strings.Contains(err.Error(), name) && !strings.Contains(err.Error(), "模式") {
			t.Errorf("%s: Save() = %v, want the mode refused", name, err)
		}
	}
}

// TestHandWrittenModeValuesReadLeniently: a file edited by hand with an
// unknown mode value or a non-numeric metric loads — the unknown value reads
// as legacy, the bad number as zero — rather than the file being rejected.
func TestHandWrittenModeValuesReadLeniently(t *testing.T) {
	s := New(t.TempDir())
	writeFile(t, s, "[x]\nDHCP=1\nAddressMode=sometimes\nDNSMode=keep\nInterfaceMetric=auto\nInterfaceMetricValue=abc\n")
	got, err := s.Load()
	if err != nil || len(got) != 1 {
		t.Fatalf("Load() = %+v, %v", got, err)
	}
	if p := got[0]; p.AddressMode != model.ModeLegacy || p.DNSMode != model.ModeKeep || p.InterfaceMetric != (model.MetricSetting{Mode: model.ModeAuto}) {
		t.Errorf("modes = %q %q %+v", p.AddressMode, p.DNSMode, p.InterfaceMetric)
	}
}
