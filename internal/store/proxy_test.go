package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"netshift/internal/sysnet"
)

func TestProxyPreferencesRoundTripAndUnknownFieldPreservation(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	path := filepath.Join(dir, SettingsFile)
	original := "\xEF\xBB\xBF" + `{
  "version": 1,
  "favorite_adapters": ["{AAA}"],
  "future_feature": {"keep": 1},
  "proxy_preferences": {"future_inner": "keep-me"}
}
`
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	prefs := sysnet.ProxyPreferences{
		Schemes: []sysnet.ProxyScheme{
			{Name: "公司代理", Enabled: true, Server: "127.0.0.1:7890", Override: "localhost; 127.* ;localhost", PAC: "http://wpad/wpad.dat", Scope: sysnet.ProxyScopeUser, UseCount: 2, LastUsedAt: now},
			{Name: "双栈代理", Enabled: true, Server: "10.0.0.8:8080", Scope: sysnet.ProxyScopeBoth},
			// Invalid credential-bearing scheme is dropped by Normalize.
			{Name: "带口令", Enabled: true, Server: "http://user:pass@10.0.0.9:8080", Scope: sysnet.ProxyScopeUser},
			{Name: "带口令2", Enabled: true, Server: "10.0.0.9:8080", PAC: "http://user:pass@wpad/wpad.dat", Scope: sysnet.ProxyScopeUser},
		},
		Recent: []string{"公司代理", "不存在", "公司代理"},
		Original: &sysnet.SavedOriginal{
			Account: sysnet.ProxyAccount{User: `DOM\alice`, SID: "S-1-5-21-1", Elevated: true, Known: true},
			Scope:   sysnet.ProxyScopeBoth,
			WinINet: sysnet.ProxyEndpoint{Enabled: false, Server: "old:1", Override: "localhost"},
			WinHTTP: sysnet.ProxyEndpoint{Enabled: true, Server: "corp:3128", Override: "<local>"},
			At:      now,
		},
	}
	if err := s.SaveProxyPreferences(prefs); err != nil {
		t.Fatal(err)
	}
	loaded, err := s.LoadProxyPreferences()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Schemes) != 2 {
		t.Fatalf("schemes = %+v", loaded.Schemes)
	}
	office, ok := loaded.Find("公司代理")
	if !ok || !office.Enabled || office.Server != "127.0.0.1:7890" || office.Override != "localhost;127.*" ||
		office.PAC != "http://wpad/wpad.dat" || office.Scope != sysnet.ProxyScopeUser || office.UseCount != 2 {
		t.Errorf("公司代理 = %+v", office)
	}
	if _, ok := loaded.Find("带口令"); ok {
		t.Error("credential-bearing scheme was stored")
	}
	if _, ok := loaded.Find("带口令2"); ok {
		t.Error("credential-bearing PAC scheme was stored")
	}
	if len(loaded.Recent) != 1 || loaded.Recent[0] != "公司代理" {
		t.Errorf("recent = %v", loaded.Recent)
	}
	if loaded.Original == nil || loaded.Original.Account.SID != "S-1-5-21-1" || loaded.Original.Scope != sysnet.ProxyScopeBoth ||
		loaded.Original.WinINet.Server != "old:1" || !loaded.Original.WinHTTP.Enabled || loaded.Original.WinHTTP.Server != "corp:3128" {
		t.Errorf("original = %+v", loaded.Original)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "user:pass") || strings.Contains(string(raw), "pass@") {
		t.Errorf("credential text leaked into settings.json: %s", raw)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal([]byte(strings.TrimPrefix(string(raw), "\xEF\xBB\xBF")), &doc); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"favorite_adapters", "future_feature"} {
		if _, ok := doc[key]; !ok {
			t.Errorf("other settings field %q dropped", key)
		}
	}
	var ns map[string]json.RawMessage
	if err := json.Unmarshal(doc["proxy_preferences"], &ns); err != nil {
		t.Fatal(err)
	}
	if string(ns["future_inner"]) != `"keep-me"` {
		t.Errorf("unknown inner key dropped: %s", ns["future_inner"])
	}
	// First write onto an existing settings.json leaves a verified backup.
	backups, _ := filepath.Glob(filepath.Join(dir, SettingsFile+".bak-*"))
	if len(backups) == 0 {
		t.Fatal("no migration backup created")
	}
	if back, _ := os.ReadFile(backups[0]); string(back) != original {
		t.Errorf("backup content = %q", back)
	}
}

func TestProxyPreferencesFailureAndRecentOrder(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	now := time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC)
	prefs := sysnet.ProxyPreferences{}
	if err := prefs.Upsert(sysnet.ProxyScheme{Name: "A", Enabled: true, Server: "127.0.0.1:7890"}, now); err != nil {
		t.Fatal(err)
	}
	if err := prefs.Upsert(sysnet.ProxyScheme{Name: "B", Enabled: false, PAC: "file://wpad.dat", Scope: sysnet.ProxyScopeUser}, now); err != nil {
		t.Fatal(err)
	}
	if err := prefs.Upsert(sysnet.ProxyScheme{Name: "C", Enabled: true, Server: "10.0.0.8:8080", Scope: sysnet.ProxyScopeBoth}, now); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveProxyPreferences(prefs); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(s.SettingsPath())
	loaded, err := s.LoadProxyPreferences()
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.MarkUsed("A", now.Add(time.Minute)) || !loaded.MarkUsed("C", now.Add(2*time.Minute)) {
		t.Fatal("MarkUsed failed")
	}
	ordered := loaded.OrderedSchemes()
	if len(ordered) != 3 || ordered[0].Name != "C" || ordered[1].Name != "A" || ordered[2].Name != "B" {
		t.Errorf("ordered = %+v", ordered)
	}
	if loaded.Schemes[0].UseCount != 1 || loaded.Schemes[0].LastUsedAt.IsZero() {
		t.Errorf("use stats not updated: %+v", loaded.Schemes[0])
	}
	// Save failure keeps the previous file.
	if err := os.MkdirAll(filepath.Join(dir, SettingsFile+".tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, SettingsFile+".tmp", "keep"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveProxyPreferences(loaded); err == nil {
		t.Fatal("save with blocked temp path succeeded")
	}
	after, _ := os.ReadFile(s.SettingsPath())
	if string(after) != string(before) {
		t.Errorf("settings.json changed after failed save")
	}
	_ = os.RemoveAll(filepath.Join(dir, SettingsFile+".tmp"))
	if !loaded.Delete("B") {
		t.Error("Delete failed")
	}
	if _, ok := loaded.Find("B"); ok {
		t.Error("deleted scheme still present")
	}
	if err := s.SaveProxyPreferences(loaded); err != nil {
		t.Fatal(err)
	}
	reloaded, err := s.LoadProxyPreferences()
	if err != nil || len(reloaded.Schemes) != 2 || reloaded.Recent[0] != "C" {
		t.Errorf("reloaded = %+v, %v", reloaded, err)
	}
	// Credential-bearing original snapshots are never persisted.
	badOrig := reloaded.Clone()
	badOrig.Original = &sysnet.SavedOriginal{
		Account: sysnet.ProxyAccount{User: `DOM\alice`, SID: "S-1", Known: true},
		Scope:   sysnet.ProxyScopeUser,
		WinINet: sysnet.ProxyEndpoint{Enabled: true, Server: "http://u:p@10.0.0.1:8080"},
	}
	if err := s.SaveProxyPreferences(badOrig); err != nil {
		t.Fatal(err)
	}
	afterBad, err := s.LoadProxyPreferences()
	if err != nil || afterBad.Original != nil {
		t.Errorf("credential original persisted: %+v, %v", afterBad.Original, err)
	}
	raw, _ := os.ReadFile(s.SettingsPath())
	if strings.Contains(string(raw), "u:p@") {
		t.Errorf("credential text written to settings.json: %s", raw)
	}
}
