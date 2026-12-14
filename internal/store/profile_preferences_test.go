package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"netshift/internal/model"
)

func TestConcurrentSettingsWritersKeepAllNamespaces(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	if err := s.SaveSettings(model.Settings{FavoriteAdapters: []string{"g1"}}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for _, update := range []func(*Store) error{
		func(st *Store) error {
			return st.SaveProfilePreferences(model.ProfilePreferences{Profiles: map[string]model.ProfilePreference{"A": {Pinned: true}}})
		},
		func(st *Store) error {
			var state model.RecommendationState
			state.Ignore("A", "env", time.Now())
			return st.SaveRecommendations(state)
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
	if err != nil || !doc.IsFavorite("g1") || doc.AppearanceValue().Theme != model.AppearanceThemeDark {
		t.Fatalf("doc=%+v err=%v", doc, err)
	}
	prefs, err := s.LoadProfilePreferences()
	if err != nil || !prefs.Pref("A").Pinned {
		t.Fatalf("prefs=%+v err=%v", prefs, err)
	}
	rec, err := s.LoadRecommendations()
	if err != nil || len(rec.Ignored) != 1 {
		t.Fatalf("rec=%+v err=%v", rec, err)
	}
}

func TestSaveProfilePreferencesPreservesUnknownFieldsAndMigratesBackup(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	// An existing settings.json from a newer field set: unknown top-level and
	// known fields from other features must survive our write.
	original := "\xEF\xBB\xBF" + `{
  "version": 1,
  "favorite_adapters": ["{AAA}"],
  "route_wizard_combos": [{"name":"办公分流","gateway":"10.0.0.1"}],
  "future_feature": {"enabled": true, "items": [1,2,3]},
  "profile_preferences": {"future_inner": "keep-me"}
}
`
	path := filepath.Join(dir, SettingsFile)
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	prefs := model.ProfilePreferences{
		Profiles: map[string]model.ProfilePreference{
			"办公室": {Favorite: true, Pinned: true, Note: " 二楼 ", ColorTag: "BLUE", UseCount: 3, LastUsedAt: time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)},
			"  ":  {Favorite: true},
		},
		CollapsedLocations: []string{" 上海 ", "上海", ""},
		SortMode:           "bogus",
	}
	if err := s.SaveProfilePreferences(prefs); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal([]byte(strings.TrimPrefix(string(raw), "\xEF\xBB\xBF")), &doc); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"favorite_adapters", "route_wizard_combos", "future_feature"} {
		if _, ok := doc[key]; !ok {
			t.Errorf("unknown/other field %q was dropped", key)
		}
	}
	var ns map[string]json.RawMessage
	if err := json.Unmarshal(doc["profile_preferences"], &ns); err != nil {
		t.Fatal(err)
	}
	if string(ns["future_inner"]) != `"keep-me"` {
		t.Errorf("unknown inner key was dropped: %s", ns["future_inner"])
	}
	loaded, err := s.LoadProfilePreferences()
	if err != nil {
		t.Fatal(err)
	}
	office := loaded.Pref("办公室")
	if !office.Favorite || !office.Pinned || office.Note != "二楼" || office.ColorTag != model.ProfileColorBlue || office.UseCount != 3 {
		t.Errorf("office pref = %+v", office)
	}
	if loaded.SortMode != model.ProfileSortDefault || len(loaded.CollapsedLocations) != 1 || loaded.CollapsedLocations[0] != "上海" {
		t.Errorf("normalized prefs = %+v", loaded)
	}
	if _, ok := loaded.Profiles[""]; ok {
		t.Error("blank profile key was stored")
	}
	// The first write of a namespace onto an existing settings.json keeps a
	// byte-for-byte verified backup of the original.
	backups, _ := filepath.Glob(filepath.Join(dir, SettingsFile+".bak-*"))
	if len(backups) == 0 {
		t.Fatal("no pre-migration backup was created")
	}
	back, err := os.ReadFile(backups[0])
	if err != nil || string(back) != original {
		t.Errorf("backup = %q, %v", back, err)
	}
	// A second save does not create another migration backup.
	if err := s.SaveProfilePreferences(loaded); err != nil {
		t.Fatal(err)
	}
	again, _ := filepath.Glob(filepath.Join(dir, SettingsFile+".bak-*"))
	if len(again) != len(backups) {
		t.Errorf("backup count changed on second save: %d -> %d", len(backups), len(again))
	}
	// Comments in another feature's route combos and unknown fields stay intact.
	var combo map[string]any
	if err := json.Unmarshal(doc["route_wizard_combos"], &combo); err == nil {
		t.Error("route_wizard_combos should be an array")
	}
	var combos []map[string]any
	if err := json.Unmarshal(doc["route_wizard_combos"], &combos); err != nil || len(combos) != 1 || combos[0]["name"] != "办公分流" {
		t.Errorf("combos after save = %v, %v", combos, err)
	}
}

func TestSaveRecommendationsAndLoadIndependentNamespaces(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	if _, err := s.LoadProfilePreferences(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadRecommendations(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, SettingsFile)); !os.IsNotExist(err) {
		t.Fatalf("reading a missing settings.json created it: %v", err)
	}
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	state := model.RecommendationState{
		Bindings: []model.RecommendationBinding{
			{ProfileName: "办公室", EnvironmentKey: "guid={AAA}", GUID: "{aaa}", Subnet: "192.168.1.0/24", UpdatedAt: now},
			{ProfileName: "办公室", EnvironmentKey: "guid={AAA}", GUID: "{aaa}"}, // duplicate
		},
		Ignored: []model.RecommendationIgnore{
			{ProfileName: "家里", EnvironmentKey: "guid={BBB}", At: now},
		},
	}
	if err := s.SaveRecommendations(state); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadRecommendations()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Bindings) != 1 || got.Bindings[0].GUID != "{AAA}" || got.Bindings[0].ProfileName != "办公室" {
		t.Errorf("bindings = %+v", got.Bindings)
	}
	if len(got.Ignored) != 1 || !got.IsIgnored("家里", "guid={BBB}") {
		t.Errorf("ignored = %+v", got.Ignored)
	}
	// Saving prefs afterward (over a fresh file read) preserves the
	// recommendations namespace and vice versa.
	if err := s.SaveProfilePreferences(model.ProfilePreferences{Profiles: map[string]model.ProfilePreference{"办公室": {Favorite: true}}}); err != nil {
		t.Fatal(err)
	}
	got2, err := s.LoadRecommendations()
	if err != nil || len(got2.Bindings) != 1 {
		t.Errorf("recommendations clobbered by prefs save: %+v, %v", got2, err)
	}
	prefs, err := s.LoadProfilePreferences()
	if err != nil || !prefs.Pref("办公室").Favorite {
		t.Errorf("prefs = %+v, %v", prefs, err)
	}
	// Removing all preferences deletes known keys but keeps the namespace
	// valid and the file readable.
	if err := s.SaveProfilePreferences(model.ProfilePreferences{}); err != nil {
		t.Fatal(err)
	}
	prefs, err = s.LoadProfilePreferences()
	if err != nil || len(prefs.Profiles) != 0 {
		t.Errorf("cleared prefs = %+v, %v", prefs, err)
	}
}

func TestProfilePreferencesCorruptFileBackedUpAndProtected(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	path := filepath.Join(dir, SettingsFile)
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadProfilePreferences(); err == nil || !strings.Contains(err.Error(), "已备份") {
		t.Fatalf("corrupt load error = %v", err)
	}
	backups, _ := filepath.Glob(filepath.Join(dir, SettingsFile+".bak-*"))
	if len(backups) != 1 {
		t.Fatalf("backups = %v", backups)
	}
	if raw, _ := os.ReadFile(backups[0]); string(raw) != "{not json" {
		t.Errorf("backup content = %q", raw)
	}
	// Save still backs up (another timestamp suffix) and succeeds, leaving a
	// valid file rather than silently discarding the damaged one.
	if err := s.SaveProfilePreferences(model.ProfilePreferences{Profiles: map[string]model.ProfilePreference{"A": {Pinned: true}}}); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(path); !strings.Contains(string(raw), "pinned") {
		t.Errorf("file after save = %q", raw)
	}
}

func TestProfilePreferencesNewerVersionRefused(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	path := filepath.Join(dir, SettingsFile)
	if err := os.WriteFile(path, []byte(`{"version":99,"profile_preferences":{"profiles":{"A":{"pinned":true}}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadProfilePreferences(); err == nil || !strings.Contains(err.Error(), "高于本程序支持") {
		t.Errorf("load error = %v", err)
	}
	if err := s.SaveProfilePreferences(model.ProfilePreferences{}); err == nil || !strings.Contains(err.Error(), "高于本程序支持") {
		t.Errorf("save error = %v", err)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), `"version":99`) {
		t.Errorf("newer file was overwritten: %s", raw)
	}
}

func TestProfilePreferencesSaveFailureKeepsOldFile(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	if err := s.SaveProfilePreferences(model.ProfilePreferences{Profiles: map[string]model.ProfilePreference{"A": {Favorite: true}}}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(dir, SettingsFile))
	if err != nil {
		t.Fatal(err)
	}
	// Block the temporary file with a directory the way the existing store
	// tests do: the save fails and the previous file must be untouched.
	if err := os.MkdirAll(filepath.Join(dir, SettingsFile+".tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveProfilePreferences(model.ProfilePreferences{Profiles: map[string]model.ProfilePreference{"A": {Pinned: true}}}); err == nil {
		t.Fatal("save into blocked temp path succeeded")
	}
	after, err := os.ReadFile(filepath.Join(dir, SettingsFile))
	if err != nil || string(after) != string(before) {
		t.Errorf("old file changed after failed save: %q, %v", after, err)
	}
	_ = os.RemoveAll(filepath.Join(dir, SettingsFile+".tmp"))
	if err := s.SaveProfilePreferences(model.ProfilePreferences{Profiles: map[string]model.ProfilePreference{"A": {Pinned: true}}}); err != nil {
		t.Fatal(err)
	}
	loaded, err := s.LoadProfilePreferences()
	if err != nil || !loaded.Pref("A").Pinned {
		t.Errorf("loaded after retry = %+v, %v", loaded, err)
	}
}
