package ui

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"netshift/internal/environment"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/store"
)

func transferProfile(name, ip, mask, gw, location string) model.Profile {
	return model.Profile{
		Name: name, Location: location, Adapter: "以太网",
		DHCP: false, AddressMode: model.ModeManual, DNSMode: model.ModeManual,
		IPv4: []string{ip}, Masks: []string{mask},
		Gateways: []model.Gateway{{Addr: gw, Metric: 5}},
		DNS:      []string{"223.5.5.5", "114.114.114.114"},
		Computer: "PC-SECRET", Workgroup: "WORKGROUP-SECRET", MAC: "02-1A-2B-3C-4D-5E",
		Usage: 2, UpdatedAt: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC),
	}
}

func transferEnvState() *environment.State {
	st := environment.NewState()
	st.Environments = []*environment.Environment{{
		ID: "env-1", Name: "办公室环境",
		Adapters: []environment.AdapterEntry{{
			GUID: "{ETH-1}", Name: "以太网",
			Address: environment.AddressSpec{Action: environment.ActionApply, Mode: environment.ModeStatic,
				IPv4: []string{"10.0.0.5"}, Masks: []string{"255.255.255.0"}},
			DNS:    environment.DNSSpec{Action: environment.ActionKeep},
			Metric: environment.MetricSpec{Action: environment.ActionKeep},
		}},
	}}
	st.Active = []*environment.ExitRecord{{EnvironmentID: "active-secret"}}
	st.Snapshots = []*environment.Snapshot{{ID: "snapshot-secret"}}
	return st
}

func seedTransferStore(t *testing.T, app *App) {
	t.Helper()
	if err := app.store.SaveSettings(model.Settings{FavoriteAdapters: []string{"GUID-1"}}); err != nil {
		t.Fatal(err)
	}
	if err := app.store.SaveProfilePreferences(model.ProfilePreferences{
		Profiles: map[string]model.ProfilePreference{"办公室": {Favorite: true}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := app.store.SaveQuickFill(store.QuickFillPrefs{CustomMasks: []string{"/26"}}); err != nil {
		t.Fatal(err)
	}
	if err := app.store.SaveSubnetPrefs(store.SubnetPrefs{Recent: []store.SubnetRecent{{Kind: "calc", IP: "192.168.1.10", Prefix: 24}}}); err != nil {
		t.Fatal(err)
	}
	h := model.NewDHCPHistory()
	h.Entries = []model.DHCPHistoryEntry{{At: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), Adapter: "以太网", IP: "192.168.1.33", Mask: "255.255.255.0"}}
	if err := app.store.SaveDHCPHistory(h); err != nil {
		t.Fatal(err)
	}
	if err := environment.NewStore(app.store.Dir).Save(transferEnvState()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(app.store.LogPath(), []byte("LOG-SECRET\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestTransferExportUIScopeOverwriteAndProtectedTargets(t *testing.T) {
	app := headlessApp(t)
	profiles := []model.Profile{
		transferProfile("办公室", "192.168.1.10", "255.255.255.0", "192.168.1.1", "北京总部"),
		transferProfile("上海现场", "10.0.0.5", "255.255.0.0", "10.0.0.1", "上海"),
	}
	app.profiles = append([]model.Profile(nil), profiles...)
	if err := app.store.Save(profiles); err != nil {
		t.Fatal(err)
	}
	app.allAdapters = []netcfg.Adapter{{GUID: "{ETH-1}", Name: "以太网", Up: true, IfType: 6}}
	app.adapters = append([]netcfg.Adapter(nil), app.allAdapters...)
	seedTransferStore(t, app)

	outDir := t.TempDir()
	out := filepath.Join(outDir, "backup.json")
	app.Transfer.chooseSave = func(string) (string, error) { return out, nil }
	tt := ui.NewTester(app.TransferView, 860, 1800)
	if !tt.HasText("本地备份（导出）") || !tt.HasText("导出备份") || !tt.HasText("身份字段：计算机名、工作组、MAC（敏感内容默认不选）") {
		t.Fatalf("transfer view missing export controls: %v", tt.Texts())
	}
	if err := tt.Click("选择输出文件…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Transfer.OutputPath != out {
		t.Fatalf("chosen output = %q", app.Transfer.OutputPath)
	}
	// Location selection chooses matching profiles only.
	app.Transfer.LocationFilter = "北京总部"
	if !app.transferSelectLocation() {
		t.Fatal("select location failed")
	}
	if !app.Transfer.SelectedProfiles["办公室"] || app.Transfer.SelectedProfiles["上海现场"] {
		t.Errorf("location selection = %+v", app.Transfer.SelectedProfiles)
	}
	app.transferSelectAllProfiles()
	app.Transfer.IncludePreferences = true
	app.Transfer.IncludeDHCPHistory = true
	app.Transfer.IncludeEnvironments = true
	app.Transfer.IncludeIdentity = false
	tt.Frame()
	if err := tt.Click("导出备份"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Transfer.ExportErr != "" || !strings.Contains(app.Transfer.ExportMsg, "已导出备份") {
		t.Fatalf("export = err %q msg %q", app.Transfer.ExportErr, app.Transfer.ExportMsg)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	_, payload, err := store.DecodeBackup(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(payload.Profiles) != 2 || payload.Profiles[0].SourceAdapterGUID != "{ETH-1}" {
		t.Errorf("exported profiles = %+v", payload.Profiles)
	}
	for _, bp := range payload.Profiles {
		if bp.Profile.Computer != "" || bp.Profile.Workgroup != "" || bp.Profile.MAC != "" {
			t.Errorf("identity leaked by default: %+v", bp.Profile)
		}
	}
	if payload.ProfilePreferences == nil || payload.DHCPHistory == nil || len(payload.Environments) != 1 {
		t.Errorf("selected sections missing: %+v", payload)
	}
	for _, secret := range []string{"LOG-SECRET", "active-secret", "snapshot-secret", "favorite_adapters"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("backup leaked %q", secret)
		}
	}

	// Existing target requires explicit confirmation and keeps old bytes until then.
	sentinel := []byte("user-existing-file")
	if err := os.WriteFile(out, sentinel, 0o644); err != nil {
		t.Fatal(err)
	}
	app.Transfer.ConfirmOverwrite = false
	if app.transferExport() || app.Transfer.ExportErr == "" || !strings.Contains(app.Transfer.ExportErr, "已存在") {
		t.Errorf("existing without confirm = %v", app.Transfer.ExportErr)
	}
	if got, _ := os.ReadFile(out); !bytes.Equal(got, sentinel) {
		t.Error("existing target changed without confirmation")
	}
	app.Transfer.ConfirmOverwrite = true
	tt.Frame()
	if err := tt.Click("导出备份"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.DecodeBackup(mustRead(t, out)); err != nil {
		t.Errorf("confirmed overwrite invalid: %v", err)
	}
	// Protected app data path is refused even with confirmation.
	beforeSettings := mustRead(t, app.store.SettingsPath())
	app.Transfer.OutputPath = app.store.SettingsPath()
	app.Transfer.ConfirmOverwrite = true
	if app.transferExport() || !strings.Contains(app.Transfer.ExportErr, "不能覆盖应用自身数据") {
		t.Errorf("protected export = %v", app.Transfer.ExportErr)
	}
	if got := mustRead(t, app.store.SettingsPath()); !bytes.Equal(got, beforeSettings) {
		t.Error("protected settings file changed")
	}
	// Empty selection is refused before writing.
	app.Transfer.OutputPath = filepath.Join(outDir, "empty.json")
	app.Transfer.SelectedProfiles = map[string]bool{}
	app.Transfer.IncludePreferences, app.Transfer.IncludeDHCPHistory, app.Transfer.IncludeEnvironments = false, false, false
	if app.transferExport() || app.Transfer.ExportErr == "" {
		t.Error("empty export accepted")
	}
	if _, err := os.Stat(filepath.Join(outDir, "empty.json")); !os.IsNotExist(err) {
		t.Error("empty export created a file")
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestTransferImportPreviewApplyProtectionAndConsistency(t *testing.T) {
	app := headlessApp(t)
	oldOffice := transferProfile("办公室", "192.168.1.10", "255.255.255.0", "192.168.1.1", "北京")
	keepProfile := transferProfile("保留方案", "192.168.2.10", "255.255.255.0", "192.168.2.1", "北京")
	app.profiles = []model.Profile{oldOffice, keepProfile}
	if err := app.store.Save(app.profiles); err != nil {
		t.Fatal(err)
	}
	app.allAdapters = []netcfg.Adapter{
		{GUID: "{LOCAL-WIFI}", Name: "本地WLAN", Up: true, IfType: 71},
		{GUID: "{LOCAL-ETH}", Name: "本地以太网", Up: true, IfType: 6},
	}
	app.adapters = append([]netcfg.Adapter(nil), app.allAdapters...)
	seedTransferStore(t, app)

	// Build a source backup containing one conflict, one new profile with identity,
	// and archived preferences/history/environment sections.
	sourceOffice := transferProfile("办公室", "10.9.9.5", "255.255.0.0", "10.9.9.1", "北京")
	sourceNew := transferProfile("远程新方案", "172.16.0.5", "255.255.0.0", "172.16.0.1", "上海")
	sourceNew.Adapter = "源机WLAN"
	backupData, _, err := app.store.BuildBackup(store.BackupExportOptions{
		Profiles:            []model.Profile{sourceOffice, sourceNew},
		AdapterGUIDByName:   map[string]string{"以太网": "{ETH-1}", "源机WLAN": "{REMOTE-1}"},
		IncludePreferences:  true,
		IncludeDHCPHistory:  true,
		IncludeEnvironments: true,
		IncludeIdentity:     true,
		Now:                 time.Date(2026, 12, 15, 14, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	backupPath := filepath.Join(t.TempDir(), "source-backup.json")
	if err := app.store.WriteBackupFile(backupPath, backupData, false); err != nil {
		t.Fatal(err)
	}
	settingsBefore := mustRead(t, app.store.SettingsPath())
	envBefore := mustRead(t, filepath.Join(app.store.Dir, environment.FileName))
	dhcpBefore := mustRead(t, app.store.DHCPHistoryPath())
	ipBefore := mustRead(t, filepath.Join(app.store.Dir, store.ProfileFile))

	app.Transfer.chooseOpen = func(string) (string, error) { return backupPath, nil }
	tt := ui.NewTester(app.TransferView, 860, 2400)
	if err := tt.Click("选择备份文件…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Transfer.ImportPath != backupPath {
		t.Fatalf("chosen import = %q", app.Transfer.ImportPath)
	}
	if err := tt.Click("预览导入"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !app.Transfer.ImportLoaded || app.Transfer.ImportPreview == nil || app.Transfer.ImportErr != "" {
		t.Fatalf("preview = loaded %v err %q msg %q", app.Transfer.ImportLoaded, app.Transfer.ImportErr, app.Transfer.ImportMsg)
	}
	// Preview writes nothing.
	if got := mustRead(t, filepath.Join(app.store.Dir, store.ProfileFile)); !bytes.Equal(got, ipBefore) {
		t.Error("preview wrote ip.dat")
	}
	for _, want := range []string{"重名冲突", "其他归档分区（只归档，不导入）", "跨机网卡 GUID 映射", "确认写入方案库"} {
		if !tt.HasText(want) {
			t.Errorf("preview UI missing %q: %v", want, tt.Texts())
		}
	}
	// 预览只属于当时的文件与身份选项。还原输入后保留用户的逐项选择。
	app.Transfer.ImportPath = backupPath + ".other"
	tt.Frame()
	if tt.HasText("确认写入方案库") || !tt.HasText("请重新预览") {
		t.Error("更换备份路径后仍可确认旧预览")
	}
	app.Transfer.ImportPath = backupPath
	app.Transfer.IncludeImportIdentity = !app.Transfer.IncludeImportIdentity
	tt.Frame()
	if tt.HasText("确认写入方案库") || !tt.HasText("请重新预览") {
		t.Error("更换身份选项后仍可确认旧预览")
	}
	app.Transfer.IncludeImportIdentity = app.Transfer.ImportOptions.IncludeIdentity
	tt.Frame()
	if !tt.HasText("确认写入方案库") {
		t.Error("还原输入后预览未恢复")
	}
	// Defaults: conflict skipped, identity stripped, GUID mapped only when chosen.
	preview := app.Transfer.ImportPreview
	if len(preview.Items) != 2 || preview.Items[0].Action != store.ImportActionSkip || preview.Items[0].ExistingName != "办公室" {
		t.Fatalf("preview items = %+v", preview.Items)
	}
	for _, p := range preview.ResultProfiles {
		if p.Name == "远程新方案" && (p.Computer != "" || p.Workgroup != "" || p.MAC != "") {
			t.Errorf("identity imported by default: %+v", p)
		}
	}
	// Choose overwrite for the conflict and rebind the new profile's GUID to local WLAN.
	app.transferSetItemAction(0, store.ImportActionOverwrite)
	app.transferSetGUIDMapping("{REMOTE-1}", "{LOCAL-WIFI}")
	tt.Frame()
	if app.Transfer.ImportPreview == nil || app.Transfer.ImportPreview.Items[0].Action != store.ImportActionOverwrite {
		t.Fatalf("action update failed: %+v err=%q", app.Transfer.ImportPreview, app.Transfer.ImportErr)
	}
	rebound := app.Transfer.ImportPreview.Items[1]
	if !rebound.CrossMachine || rebound.ReboundGUID != "{LOCAL-WIFI}" {
		t.Errorf("GUID rebind preview = %+v", rebound)
	}
	found := false
	for _, p := range app.Transfer.ImportPreview.ResultProfiles {
		if p.Name == "远程新方案" {
			found = true
			if p.Adapter != "本地WLAN" || p.Computer != "" || p.MAC != "" {
				t.Errorf("rebound imported profile = %+v", p)
			}
		}
	}
	if !found {
		t.Errorf("new profile missing from result: %+v", app.Transfer.ImportPreview.ResultProfiles)
	}

	// Confirm consistency: a library change after preview refuses without writing.
	changed := append(append([]model.Profile(nil), app.profiles...), transferProfile("外部新增", "192.168.3.10", "255.255.255.0", "192.168.3.1", "北京"))
	if err := app.store.Save(changed); err != nil {
		t.Fatal(err)
	}
	afterExternal := mustRead(t, filepath.Join(app.store.Dir, store.ProfileFile))
	if app.transferConfirmImport() || !strings.Contains(app.Transfer.ImportErr, "预览后") {
		t.Errorf("consistency guard = %v", app.Transfer.ImportErr)
	}
	if got := mustRead(t, filepath.Join(app.store.Dir, store.ProfileFile)); !bytes.Equal(got, afterExternal) {
		t.Error("failed consistency check wrote ip.dat")
	}
	if backups, _ := filepath.Glob(filepath.Join(app.store.Dir, "ip.dat.bak-import-*")); len(backups) != 0 {
		t.Errorf("backup created despite consistency failure: %v", backups)
	}

	// Restore library to match a fresh preview and confirm real import.
	if err := app.store.Save([]model.Profile{oldOffice, keepProfile}); err != nil {
		t.Fatal(err)
	}
	app.profiles = []model.Profile{oldOffice, keepProfile}
	if err := os.WriteFile(app.store.LogPath(), []byte("LOG-SECRET\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !app.transferPreviewImport() {
		t.Fatalf("re-preview failed: %q", app.Transfer.ImportErr)
	}
	app.transferSetItemAction(0, store.ImportActionOverwrite)
	app.transferSetGUIDMapping("{REMOTE-1}", "{LOCAL-WIFI}")
	draftBefore := app.Form
	trayCalls := 0
	app.setTrayMenu = func(*mygo.Menu) { trayCalls++ }
	ipBeforeConfirm := mustRead(t, filepath.Join(app.store.Dir, store.ProfileFile))
	if err := tt.Click("确认写入方案库"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Transfer.ImportErr != "" || !strings.Contains(app.Transfer.ImportMsg, "已导入方案库") || !app.Transfer.ImportApplied {
		t.Fatalf("confirm import = err %q msg %q applied %v", app.Transfer.ImportErr, app.Transfer.ImportMsg, app.Transfer.ImportApplied)
	}
	if trayCalls == 0 {
		t.Error("commitProfiles did not refresh the tray")
	}
	if app.Form != draftBefore {
		t.Errorf("import modified current main draft: %+v vs %+v", app.Form, draftBefore)
	}
	loaded, err := app.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded) != 3 || findProfile(loaded, "办公室") == nil || findProfile(loaded, "远程新方案") == nil || findProfile(loaded, "保留方案") == nil {
		t.Fatalf("imported ip.dat = %+v", loaded)
	}
	office := findProfile(loaded, "办公室")
	if office.IPv4[0] != "10.9.9.5" || office.Computer != "" || office.MAC != "" {
		t.Errorf("overwritten office = %+v", office)
	}
	remote := findProfile(loaded, "远程新方案")
	if remote == nil || remote.Adapter != "本地WLAN" || remote.Computer != "" {
		t.Errorf("imported remote = %+v", remote)
	}
	// Other data files untouched; backup exists byte-for-byte.
	if got := mustRead(t, app.store.SettingsPath()); !bytes.Equal(got, settingsBefore) {
		t.Error("import changed settings.json")
	}
	if got := mustRead(t, filepath.Join(app.store.Dir, environment.FileName)); !bytes.Equal(got, envBefore) {
		t.Error("import changed environments.json")
	}
	if got := mustRead(t, app.store.DHCPHistoryPath()); !bytes.Equal(got, dhcpBefore) {
		t.Error("import changed dhcp_history.json")
	}
	backups, _ := filepath.Glob(filepath.Join(app.store.Dir, "ip.dat.bak-import-*"))
	if len(backups) != 1 {
		t.Fatalf("import backup count = %d", len(backups))
	}
	if got := mustRead(t, backups[0]); !bytes.Equal(got, ipBeforeConfirm) {
		t.Error("import backup content mismatch")
	}

	// Save failure protection: old file, profiles and draft stay intact.
	app2 := headlessApp(t)
	app2.profiles = []model.Profile{oldOffice}
	if err := app2.store.Save(app2.profiles); err != nil {
		t.Fatal(err)
	}
	app2.allAdapters = append([]netcfg.Adapter(nil), app.allAdapters...)
	app2.adapters = append([]netcfg.Adapter(nil), app.allAdapters...)
	app2.Transfer.ImportPath = backupPath
	if !app2.transferPreviewImport() {
		t.Fatalf("app2 preview failed: %q", app2.Transfer.ImportErr)
	}
	app2.transferSetItemAction(0, store.ImportActionOverwrite)
	app2.transferSetGUIDMapping("{REMOTE-1}", "{LOCAL-WIFI}")
	beforeFile := mustRead(t, filepath.Join(app2.store.Dir, store.ProfileFile))
	app2Before := append([]model.Profile(nil), app2.profiles...)
	draft2 := app2.Form
	if err := os.Mkdir(filepath.Join(app2.store.Dir, store.ProfileFile+".tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if app2.transferConfirmImport() || !strings.Contains(app2.Transfer.ImportErr, "写入方案库失败") {
		t.Errorf("save failure = %v", app2.Transfer.ImportErr)
	}
	if got := mustRead(t, filepath.Join(app2.store.Dir, store.ProfileFile)); !bytes.Equal(got, beforeFile) {
		t.Error("save failure changed ip.dat")
	}
	if len(app2.profiles) != len(app2Before) || app2.profiles[0].Name != app2Before[0].Name {
		t.Errorf("save failure changed memory profiles: %+v", app2.profiles)
	}
	if app2.Form != draft2 {
		t.Error("save failure changed draft")
	}
	if backups, _ := filepath.Glob(filepath.Join(app2.store.Dir, "ip.dat.bak-import-*")); len(backups) != 1 {
		t.Errorf("pre-import backup not kept on save failure: %v", backups)
	}
	_ = os.Remove(filepath.Join(app2.store.Dir, store.ProfileFile+".tmp"))

	// Invalid import file and missing preview fail cleanly.
	bad := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(bad, []byte("{bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	app2.Transfer.ImportPath = bad
	if app2.transferPreviewImport() || app2.Transfer.ImportErr == "" {
		t.Error("invalid backup preview accepted")
	}
	app2.Transfer.ImportLoaded = false
	app2.Transfer.ImportPreview = nil
	if app2.transferConfirmImport() || !strings.Contains(app2.Transfer.ImportErr, "请先生成导入预览") {
		t.Errorf("missing preview confirm = %v", app2.Transfer.ImportErr)
	}
	// Wrong path / chooser error is reported.
	app2.Transfer.chooseOpen = func(string) (string, error) { return "", errors.New("取消") }
	app2.transferChooseImportFile()
	if !strings.Contains(app2.Transfer.ImportErr, "取消") {
		t.Errorf("chooser error = %q", app2.Transfer.ImportErr)
	}
}

func findProfile(list []model.Profile, name string) *model.Profile {
	for i := range list {
		if list[i].Name == name {
			return &list[i]
		}
	}
	return nil
}
