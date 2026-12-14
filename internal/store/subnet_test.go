package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"netshift/internal/model"
)

func TestSubnetPrefsNormalizeValidateDedupeAndBounds(t *testing.T) {
	prefs := SubnetPrefs{Recent: []SubnetRecent{
		{Kind: "CALC", IP: "192.168.1.10", Prefix: 24, Summary: "网络 192.168.1.0"},
		{Kind: "calc", IP: "192.168.1.10", Prefix: 24, Summary: "duplicate"},
		{Kind: "calc", IP: "999.1.1.1", Prefix: 24},
		{Kind: "calc", IP: "10.0.0.1", Prefix: 33},
		{Kind: "range", IP: "10.0.0.1", Extra: "10.0.0.6", Summary: "4 个 CIDR"},
		{Kind: "range", IP: "10.0.0.6", Extra: "10.0.0.1"},
		{Kind: "split", IP: "192.168.1.0", Prefix: 24, Extra: "26", Summary: "4 个子网"},
		{Kind: "split", IP: "192.168.1.0", Prefix: 26, Extra: "24"},
		{Kind: "relation", IP: "192.168.1.5/25", Extra: "192.168.1.128 255.255.255.128", Summary: "相邻"},
		{Kind: "relation", IP: "bad", Extra: "10.0.0.0/8"},
		{Kind: "unknown", IP: "10.0.0.1"},
	}}
	for i := 0; i < SubnetMaxRecent+5; i++ {
		prefs.Recent = append(prefs.Recent, SubnetRecent{Kind: "calc", IP: "10.0.0." + itoaSmall(i+1), Prefix: 32})
	}
	prefs.Normalize()
	if len(prefs.Recent) != SubnetMaxRecent {
		t.Fatalf("recent count = %d, want %d", len(prefs.Recent), SubnetMaxRecent)
	}
	if prefs.Recent[0].Kind != "calc" || prefs.Recent[0].IP != "192.168.1.10" {
		t.Errorf("first = %+v", prefs.Recent[0])
	}
	if prefs.Recent[1].Kind != "range" || prefs.Recent[1].IP != "10.0.0.1" || prefs.Recent[1].Extra != "10.0.0.6" {
		t.Errorf("range = %+v", prefs.Recent[1])
	}
	if prefs.Recent[2].Kind != "split" || prefs.Recent[2].Extra != "26" {
		t.Errorf("split = %+v", prefs.Recent[2])
	}
	if prefs.Recent[3].Kind != "relation" || prefs.Recent[3].IP != "192.168.1.0/25" || prefs.Recent[3].Extra != "192.168.1.128/25" {
		t.Errorf("relation = %+v", prefs.Recent[3])
	}
}

func TestSubnetPrefsRoundTripPreservesOtherSettingsAndBacksUpFirstWrite(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	if _, err := s.LoadSubnetPrefs(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, SettingsFile)); !os.IsNotExist(err) {
		t.Fatalf("reading missing subnet_tool created settings.json: %v", err)
	}
	original := "\xEF\xBB\xBF" + `{
  "version": 2,
  "favorite_adapters": ["{AAA}"],
  "quick_fill": {"custom_masks":["255.255.255.192"]},
  "profile_preferences": {"profiles":{"A":{"pinned":true}}},
  "subnet_tool": {"future_inner":"keep-me"}
}
`
	if err := os.WriteFile(s.SettingsPath(), []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	want := SubnetPrefs{Recent: []SubnetRecent{{Kind: "calc", IP: "192.168.1.10", Prefix: 24, Summary: "计算"}}}
	if err := s.SaveSubnetPrefs(want); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(s.SettingsPath())
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal([]byte(strings.TrimPrefix(string(raw), "\xEF\xBB\xBF")), &doc); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"favorite_adapters", "quick_fill", "profile_preferences"} {
		if _, ok := doc[key]; !ok {
			t.Errorf("other field %q dropped", key)
		}
	}
	var ns map[string]json.RawMessage
	if err := json.Unmarshal(doc["subnet_tool"], &ns); err != nil {
		t.Fatal(err)
	}
	if string(ns["future_inner"]) != `"keep-me"` {
		t.Errorf("unknown inner key dropped: %s", ns["future_inner"])
	}
	loaded, err := s.LoadSubnetPrefs()
	if err != nil || len(loaded.Recent) != 1 || loaded.Recent[0].IP != "192.168.1.10" {
		t.Errorf("loaded = %+v, %v", loaded, err)
	}
	backups, _ := filepath.Glob(filepath.Join(dir, SettingsFile+".bak-*"))
	if len(backups) != 1 {
		t.Fatalf("first write backup count = %d", len(backups))
	}
	if back, _ := os.ReadFile(backups[0]); string(back) != original {
		t.Error("backup content changed")
	}
	// Other namespace writes keep subnet_tool and vice versa.
	if err := s.SaveQuickFill(QuickFillPrefs{CustomMasks: []string{"/26"}}); err != nil {
		t.Fatal(err)
	}
	if loaded, err := s.LoadSubnetPrefs(); err != nil || len(loaded.Recent) != 1 {
		t.Errorf("subnet_tool clobbered by quick_fill: %+v, %v", loaded, err)
	}
	if err := s.SaveSubnetPrefs(SubnetPrefs{}); err != nil {
		t.Fatal(err)
	}
	settings, err := s.LoadSettings()
	if err != nil || !settings.IsFavorite("{AAA}") {
		t.Errorf("other settings lost: %+v, %v", settings, err)
	}
	again, _ := filepath.Glob(filepath.Join(dir, SettingsFile+".bak-*"))
	if len(again) != len(backups) {
		t.Errorf("backup count changed on second save: %d -> %d", len(backups), len(again))
	}
}

func TestSubnetPrefsCorruptNewerWriteFailureAndConcurrency(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	if err := os.WriteFile(s.SettingsPath(), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadSubnetPrefs(); err == nil || !strings.Contains(err.Error(), "已备份") {
		t.Fatalf("corrupt load = %v", err)
	}
	if err := s.SaveSubnetPrefs(SubnetPrefs{Recent: []SubnetRecent{{Kind: "calc", IP: "10.0.0.1", Prefix: 24}}}); err != nil {
		t.Fatal(err)
	}
	if loaded, err := s.LoadSubnetPrefs(); err != nil || len(loaded.Recent) != 1 {
		t.Errorf("after repair = %+v, %v", loaded, err)
	}

	dir2 := t.TempDir()
	s2 := New(dir2)
	newer := []byte(`{"version":99,"subnet_tool":{"recent":[{"kind":"calc","ip":"10.0.0.1","prefix":24}]}}`)
	if err := os.WriteFile(s2.SettingsPath(), newer, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s2.LoadSubnetPrefs(); err == nil || !strings.Contains(err.Error(), "高于本程序支持") {
		t.Errorf("newer load = %v", err)
	}
	if err := s2.SaveSubnetPrefs(SubnetPrefs{}); err == nil || !strings.Contains(err.Error(), "高于本程序支持") {
		t.Errorf("newer save = %v", err)
	}
	if now, _ := os.ReadFile(s2.SettingsPath()); string(now) != string(newer) {
		t.Error("newer settings overwritten")
	}

	dir3 := t.TempDir()
	s3 := New(dir3)
	if err := s3.SaveSubnetPrefs(SubnetPrefs{Recent: []SubnetRecent{{Kind: "calc", IP: "10.0.0.1", Prefix: 24}}}); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(s3.SettingsPath())
	if err := os.MkdirAll(s3.SettingsPath()+".tmp", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s3.SaveSubnetPrefs(SubnetPrefs{Recent: []SubnetRecent{{Kind: "calc", IP: "10.0.0.2", Prefix: 24}}}); err == nil {
		t.Fatal("save into blocked temp path succeeded")
	}
	after, _ := os.ReadFile(s3.SettingsPath())
	if string(after) != string(before) {
		t.Error("failed save changed settings.json")
	}

	dir4 := t.TempDir()
	if err := New(dir4).SaveSettings(model.Settings{FavoriteAdapters: []string{"g1"}}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for _, update := range []func(*Store) error{
		func(st *Store) error {
			return st.SaveSubnetPrefs(SubnetPrefs{Recent: []SubnetRecent{{Kind: "calc", IP: "10.0.0.1", Prefix: 24}}})
		},
		func(st *Store) error {
			return st.SaveQuickFill(QuickFillPrefs{CustomMasks: []string{"/26"}})
		},
		func(st *Store) error {
			_, err := st.UpdateSettings(func(doc *model.Settings) {
				doc.Appearance = &model.AppearanceSettings{Theme: model.AppearanceThemeDark}
			})
			return err
		},
	} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := update(New(dir4)); err != nil {
				t.Error(err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if doc, err := New(dir4).LoadSettings(); err != nil || !doc.IsFavorite("g1") || !doc.IsFavorite("g1") || doc.AppearanceValue().EffectiveTheme() != model.AppearanceThemeDark {
		t.Fatalf("settings = %+v, %v", doc, err)
	}
	if prefs, err := New(dir4).LoadSubnetPrefs(); err != nil || len(prefs.Recent) != 1 {
		t.Fatalf("subnet prefs = %+v, %v", prefs, err)
	}
	if prefs, err := New(dir4).LoadQuickFill(); err != nil || len(prefs.CustomMasks) != 1 {
		t.Fatalf("quick fill = %+v, %v", prefs, err)
	}
}
