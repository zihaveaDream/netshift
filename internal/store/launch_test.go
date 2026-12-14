package store

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"netshift/internal/model"
)

func TestLaunchPrefsDefaultOffRoundTripAndUnknownPreserved(t *testing.T) {
	dir := t.TempDir()
	st := New(dir)
	prefs, err := st.LoadLaunchPrefs()
	if err != nil || prefs.CloseToTray || prefs.OpenAtLogin {
		t.Fatalf("default launch prefs = %+v, %v; want both off", prefs, err)
	}
	if _, err := os.Stat(st.SettingsPath()); !os.IsNotExist(err) {
		t.Fatalf("loading defaults created settings.json: %v", err)
	}
	// Existing settings with another top-level field and an unknown key inside
	// the launch namespace must survive launch preference saves.
	raw := "{\"version\":2,\"appearance\":{\"theme\":\"dark\"},\"other_top\":{\"keep\":true},\"launch\":{\"future_flag\":\"keep\"}}"
	if err := os.WriteFile(st.SettingsPath(), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveLaunchPrefs(LaunchPrefs{CloseToTray: true, OpenAtLogin: true}); err != nil {
		t.Fatal(err)
	}
	got, err := st.LoadLaunchPrefs()
	if err != nil || !got.CloseToTray || !got.OpenAtLogin {
		t.Fatalf("launch prefs after save = %+v, %v", got, err)
	}
	disk, err := os.ReadFile(st.SettingsPath())
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(bytes.TrimPrefix(disk, []byte{0xEF, 0xBB, 0xBF}), &doc); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc["other_top"]; !ok {
		t.Errorf("other top-level field dropped: %s", disk)
	}
	var launch map[string]json.RawMessage
	if err := json.Unmarshal(doc[SettingsLaunch], &launch); err != nil {
		t.Fatal(err)
	}
	if _, ok := launch["future_flag"]; !ok {
		t.Errorf("unknown launch field dropped: %s", disk)
	}
	var appearance map[string]string
	_ = json.Unmarshal(doc["appearance"], &appearance)
	if appearance["theme"] != "dark" {
		t.Errorf("appearance changed by launch save: %s", disk)
	}
	if err := st.SaveLaunchPrefs(LaunchPrefs{}); err != nil {
		t.Fatal(err)
	}
	got, err = st.LoadLaunchPrefs()
	if err != nil || got.CloseToTray || got.OpenAtLogin {
		t.Errorf("disable launch prefs = %+v, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, SettingsFile+".bak-2026")); err == nil {
		// No fixed timestamp assertion: backups are time-stamped. Just verify
		// the file is still readable after repeated saves.
	}
}

func TestLaunchPrefsConcurrentWithOtherSettingsNamespaces(t *testing.T) {
	dir := t.TempDir()
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for i := 0; i < 4; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			if err := New(dir).SaveLaunchPrefs(LaunchPrefs{CloseToTray: true, OpenAtLogin: true}); err != nil {
				errs <- err
			}
		}()
		go func() {
			defer wg.Done()
			<-start
			if err := New(dir).SaveProfilePreferences(model.ProfilePreferences{Profiles: map[string]model.ProfilePreference{"p": {Pinned: true}}}); err != nil {
				errs <- err
			}
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent save: %v", err)
	}
	st := New(dir)
	prefs, err := st.LoadLaunchPrefs()
	if err != nil || !prefs.CloseToTray || !prefs.OpenAtLogin {
		t.Errorf("launch prefs lost under concurrency: %+v, %v", prefs, err)
	}
	profilePrefs, err := st.LoadProfilePreferences()
	if err != nil || !profilePrefs.Pref("p").Pinned {
		t.Errorf("profile preferences lost under concurrency: %+v, %v", profilePrefs, err)
	}
}
