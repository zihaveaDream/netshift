package ui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"netshift/internal/model"
)

func TestSettingsChangesKeepOtherModulesLatestData(t *testing.T) {
	resetAppearanceForTest(t)
	for _, action := range []string{"appearance", "window", "favorite"} {
		t.Run(action, func(t *testing.T) {
			a := headlessApp(t)
			write := func(rev int) {
				raw := fmt.Sprintf(`{"version":%d,"profile_preferences":{"revision":%d,"extra":9007199254740993},"appearance":{"future":"preserve"},"windows":{"main":{"x":0,"y":0,"width":900,"height":600,"monitor":"left"}},"favorite_adapters":["GUID-%d"]}`, model.SettingsVersion, rev, rev)
				if err := os.WriteFile(a.store.SettingsPath(), []byte(raw), 0600); err != nil {
					t.Fatal(err)
				}
			}
			write(1)
			if err := a.LoadAppearance(); err != nil {
				t.Fatal(err)
			}
			write(2)
			switch action {
			case "appearance":
				a.Appearance.Draft.Theme = model.AppearanceThemeDark
				if err := a.appearanceApplyDraft(); err != nil {
					t.Fatal(err)
				}
			case "window":
				if err := a.saveWindowPlacements(map[string]model.WindowPlacement{"main": {Width: 930, Height: 620}}); err != nil {
					t.Fatal(err)
				}
			case "favorite":
				ad := appliedEth()
				ad.GUID = "GUID-3"
				a.overviewToggleFavorite(ad)
				if !a.Overview.Settings.IsFavorite(ad.GUID) {
					t.Fatal(a.Overview.SettingsErr)
				}
			}
			raw, err := os.ReadFile(a.store.SettingsPath())
			if err != nil {
				t.Fatal(err)
			}
			var doc struct {
				Pref struct {
					Revision int
					Extra    int64
				} `json:"profile_preferences"`
				Appearance struct{ Future string }
				Windows    struct{ Main struct{ Monitor string } }
				Favorites  []string `json:"favorite_adapters"`
			}
			if err = json.Unmarshal(bytes.TrimPrefix(raw, []byte{239, 187, 191}), &doc); err != nil {
				t.Fatal(err)
			}
			if doc.Pref.Revision != 2 || doc.Pref.Extra != 9007199254740993 || doc.Appearance.Future != "preserve" || doc.Windows.Main.Monitor != "left" || len(doc.Favorites) == 0 || doc.Favorites[0] != "GUID-2" {
				t.Errorf("保存时覆盖了其他设置：%s", raw)
			}
		})
	}
}
