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

func TestQuickFillNormalizeValidateDedupeAndBounds(t *testing.T) {
	prefs := QuickFillPrefs{
		CustomDNS: []string{
			"223.5.5.5, 223.6.6.6",
			"223.5.5.5,223.6.6.6", // duplicate entry
			"999.1.1.1",           // invalid dropped
			"1.1.1.1,1.1.1.1",     // inner duplicate collapsed
			"8.8.8.8,8.8.4.4,1.0.0.1,9.9.9.9,4.2.2.1",
		},
		CustomMasks: []string{"/26", "255.255.255.192", "255.0.255.0", "26", "255.255.255.240", "/27", "/28", "/29", "/30", "/31", "/32"},
		RecentDNS:   []string{"1.1.1.1", "1.1.1.1", "bad", "9.9.9.9", "8.8.8.8", "4.2.2.1", "7.7.7.7", "6.6.6.6"},
		RecentMasks: []string{"/30", "/30", "255.255.255.255", "/29", "/28", "/27", "/26", "/25", "/24"},
	}
	prefs.Normalize()
	if len(prefs.CustomDNS) != 2 || prefs.CustomDNS[0] != "223.5.5.5,223.6.6.6" ||
		prefs.CustomDNS[1] != "1.1.1.1" {
		t.Errorf("custom DNS = %v", prefs.CustomDNS)
	}
	if len(prefs.CustomMasks) != 7 || prefs.CustomMasks[0] != "255.255.255.192" ||
		prefs.CustomMasks[1] != "255.255.255.240" || prefs.CustomMasks[2] != "255.255.255.224" {
		t.Errorf("custom masks = %v", prefs.CustomMasks)
	}
	if len(prefs.RecentDNS) != QuickFillMaxRecent || prefs.RecentDNS[0] != "1.1.1.1" {
		t.Errorf("recent DNS = %v", prefs.RecentDNS)
	}
	if len(prefs.RecentMasks) != QuickFillMaxRecent || prefs.RecentMasks[0] != "255.255.255.252" {
		t.Errorf("recent masks = %v", prefs.RecentMasks)
	}
	// Too many servers in one entry is rejected instead of truncated.
	if _, ok := NormalizeQuickFillDNS("1.1.1.1,1.0.0.1,8.8.8.8,8.8.4.4,9.9.9.9"); ok {
		t.Error("five DNS servers accepted")
	}
	if got, ok := NormalizeQuickFillMask("0"); !ok || got != "0.0.0.0" {
		t.Errorf("prefix 0 = %q, %v", got, ok)
	}
	if _, ok := NormalizeQuickFillMask("33"); ok {
		t.Error("prefix 33 accepted")
	}
}

func TestQuickFillRoundTripPreservesOtherSettingsAndBacksUpFirstWrite(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	if _, err := s.LoadQuickFill(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, SettingsFile)); !os.IsNotExist(err) {
		t.Fatalf("reading missing quick_fill created settings.json: %v", err)
	}
	original := "\xEF\xBB\xBF" + `{
  "version": 2,
  "favorite_adapters": ["{AAA}"],
  "route_wizard_combos": [{"name":"办公分流","gateway":"10.0.0.1"}],
  "profile_preferences": {"profiles":{"A":{"pinned":true}}},
  "recommendations": {"ignored":[{"profile_name":"B"}]},
  "quick_fill": {"future_inner":"keep-me"}
}
`
	if err := os.WriteFile(s.SettingsPath(), []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	want := QuickFillPrefs{
		CustomDNS:   []string{"223.5.5.5,223.6.6.6"},
		CustomMasks: []string{"/26"},
		RecentDNS:   []string{"1.1.1.1"},
		RecentMasks: []string{"/26"},
	}
	if err := s.SaveQuickFill(want); err != nil {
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
	for _, key := range []string{"favorite_adapters", "route_wizard_combos", "profile_preferences", "recommendations"} {
		if _, ok := doc[key]; !ok {
			t.Errorf("other settings field %q dropped", key)
		}
	}
	var ns map[string]json.RawMessage
	if err := json.Unmarshal(doc["quick_fill"], &ns); err != nil {
		t.Fatal(err)
	}
	if string(ns["future_inner"]) != `"keep-me"` {
		t.Errorf("unknown quick_fill inner key dropped: %s", ns["future_inner"])
	}
	loaded, err := s.LoadQuickFill()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.CustomDNS) != 1 || loaded.CustomDNS[0] != "223.5.5.5,223.6.6.6" ||
		len(loaded.CustomMasks) != 1 || loaded.CustomMasks[0] != "255.255.255.192" ||
		loaded.RecentDNS[0] != "1.1.1.1" || loaded.RecentMasks[0] != "255.255.255.192" {
		t.Errorf("loaded quick fill = %+v", loaded)
	}
	backups, _ := filepath.Glob(filepath.Join(dir, SettingsFile+".bak-*"))
	if len(backups) != 1 {
		t.Fatalf("first quick_fill write backup count = %d", len(backups))
	}
	if back, _ := os.ReadFile(backups[0]); string(back) != original {
		t.Errorf("backup content changed")
	}
	// Saving another namespace keeps quick_fill and vice versa.
	if err := s.SaveProfilePreferences(model.ProfilePreferences{Profiles: map[string]model.ProfilePreference{"Z": {Favorite: true}}}); err != nil {
		t.Fatal(err)
	}
	loaded, err = s.LoadQuickFill()
	if err != nil || loaded.CustomMasks[0] != "255.255.255.192" {
		t.Errorf("quick_fill clobbered by profile prefs: %+v, %v", loaded, err)
	}
	if err := s.SaveQuickFill(QuickFillPrefs{}); err != nil {
		t.Fatal(err)
	}
	settings, err := s.LoadSettings()
	if err != nil || !settings.IsFavorite("{AAA}") || len(settings.RouteWizardCombos) != 1 {
		t.Errorf("existing settings lost after quick_fill save: %+v, %v", settings, err)
	}
	// Another save does not create a second migration backup.
	again, _ := filepath.Glob(filepath.Join(dir, SettingsFile+".bak-*"))
	if len(again) != len(backups) {
		t.Errorf("backup count changed on second save: %d -> %d", len(backups), len(again))
	}
}

func TestConcurrentQuickFillAndOtherNamespaceWritersKeepAllSections(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	if err := s.SaveSettings(model.Settings{FavoriteAdapters: []string{"g1"}}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for _, update := range []func(*Store) error{
		func(st *Store) error { return st.SaveQuickFill(QuickFillPrefs{CustomMasks: []string{"/26"}}) },
		func(st *Store) error {
			return st.SaveProfilePreferences(model.ProfilePreferences{Profiles: map[string]model.ProfilePreference{"A": {Pinned: true}}})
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
			if err := update(New(dir)); err != nil {
				t.Error(err)
			}
		}()
	}
	close(start)
	wg.Wait()
	doc, err := s.LoadSettings()
	if err != nil || !doc.IsFavorite("g1") || doc.AppearanceValue().EffectiveTheme() != model.AppearanceThemeDark {
		t.Fatalf("settings = %+v, %v", doc, err)
	}
	if prefs, err := s.LoadQuickFill(); err != nil || len(prefs.CustomMasks) != 1 {
		t.Fatalf("quick fill = %+v, %v", prefs, err)
	}
	if prefs, err := s.LoadProfilePreferences(); err != nil || !prefs.Pref("A").Pinned {
		t.Fatalf("profile prefs = %+v, %v", prefs, err)
	}
}

func TestQuickFillCorruptNewerAndWriteFailureProtection(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	path := filepath.Join(dir, SettingsFile)
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadQuickFill(); err == nil || !strings.Contains(err.Error(), "已备份") {
		t.Fatalf("corrupt load = %v", err)
	}
	if err := s.SaveQuickFill(QuickFillPrefs{CustomMasks: []string{"/26"}}); err != nil {
		t.Fatal(err)
	}
	if loaded, err := s.LoadQuickFill(); err != nil || loaded.CustomMasks[0] != "255.255.255.192" {
		t.Errorf("after repair = %+v, %v", loaded, err)
	}

	dir2 := t.TempDir()
	s2 := New(dir2)
	newer := []byte(`{"version":99,"quick_fill":{"custom_masks":["255.255.255.192"]}}`)
	if err := os.WriteFile(s2.SettingsPath(), newer, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s2.LoadQuickFill(); err == nil || !strings.Contains(err.Error(), "高于本程序支持") {
		t.Errorf("newer load = %v", err)
	}
	if err := s2.SaveQuickFill(QuickFillPrefs{}); err == nil || !strings.Contains(err.Error(), "高于本程序支持") {
		t.Errorf("newer save = %v", err)
	}
	if now, _ := os.ReadFile(s2.SettingsPath()); string(now) != string(newer) {
		t.Errorf("newer settings overwritten")
	}

	dir3 := t.TempDir()
	s3 := New(dir3)
	if err := s3.SaveQuickFill(QuickFillPrefs{CustomDNS: []string{"1.1.1.1"}}); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(s3.SettingsPath())
	if err := os.MkdirAll(s3.SettingsPath()+".tmp", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s3.SaveQuickFill(QuickFillPrefs{CustomDNS: []string{"8.8.8.8"}}); err == nil {
		t.Fatal("save into blocked temp path succeeded")
	}
	after, _ := os.ReadFile(s3.SettingsPath())
	if string(after) != string(before) {
		t.Errorf("failed save changed settings.json")
	}
	if loaded, err := s3.LoadQuickFill(); err != nil || loaded.CustomDNS[0] != "1.1.1.1" {
		t.Errorf("state after failed save = %+v, %v", loaded, err)
	}
}
