package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"netshift/internal/environment"
	"netshift/internal/model"
)

func transferTestProfile(name, ip, mask, gw string) model.Profile {
	p := model.Profile{
		Name: name, Location: "北京总部", Adapter: "以太网",
		DHCP: false, AddressMode: model.ModeManual, DNSMode: model.ModeManual,
		IPv4: []string{ip}, Masks: []string{mask},
		Gateways: []model.Gateway{{Addr: gw, Metric: 5}},
		DNS:      []string{"223.5.5.5", "114.114.114.114"},
		Computer: "PC-001", Workgroup: "WORKGROUP", MAC: "02-1A-2B-3C-4D-5E",
		Usage: 3, UpdatedAt: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC),
		InterfaceMetric: model.MetricSetting{Mode: model.ModeManual, Value: 10},
	}
	return p
}

func transferTestEnvironment() *environment.Environment {
	return &environment.Environment{
		ID: "env-1", Name: "办公室环境",
		Adapters: []environment.AdapterEntry{{
			GUID: "{ETH-1}", Name: "以太网", Role: environment.RoleBusiness,
			Address: environment.AddressSpec{Action: environment.ActionApply, Mode: environment.ModeStatic,
				IPv4: []string{"10.0.0.5"}, Masks: []string{"255.255.255.0"}},
			DNS:    environment.DNSSpec{Action: environment.ActionKeep},
			Metric: environment.MetricSpec{Action: environment.ActionKeep},
		}},
	}
}

func TestTransferBuildDocumentChecksumScopeAndUnknownFields(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	// Populate optional data from the store directory.
	if err := s.SaveSettings(model.Settings{FavoriteAdapters: []string{"GUID-1"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveProfilePreferences(model.ProfilePreferences{
		Profiles: map[string]model.ProfilePreference{"办公室": {Favorite: true, Note: "二楼"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveQuickFill(QuickFillPrefs{CustomMasks: []string{"/26"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSubnetPrefs(SubnetPrefs{Recent: []SubnetRecent{{Kind: "calc", IP: "192.168.1.10", Prefix: 24}}}); err != nil {
		t.Fatal(err)
	}
	hist := model.NewDHCPHistory()
	hist.Entries = []model.DHCPHistoryEntry{{At: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), Adapter: "以太网", IP: "192.168.1.33", Mask: "255.255.255.0", Gateway: "192.168.1.1", DNS: []string{"223.5.5.5"}, Note: "租约备注"}}
	if err := s.SaveDHCPHistory(hist); err != nil {
		t.Fatal(err)
	}
	envStore := environment.NewStore(dir)
	envState := environment.NewState()
	envState.Environments = []*environment.Environment{transferTestEnvironment()}
	envState.Active = []*environment.ExitRecord{{EnvironmentID: "active-restore-secret"}}
	envState.Snapshots = []*environment.Snapshot{{ID: "snapshot-secret", EnvironmentID: "env-1"}}
	if err := envStore.Save(envState); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.LogPath(), []byte("2026-12-15 LOG-SECRET-PASSWORD\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	profiles := []model.Profile{transferTestProfile("办公室", "192.168.1.10", "255.255.255.0", "192.168.1.1")}
	data, sum, err := s.BuildBackup(BackupExportOptions{
		Profiles:            profiles,
		AdapterGUIDByName:   map[string]string{"以太网": "{ETH-1}"},
		IncludePreferences:  true,
		IncludeDHCPHistory:  true,
		IncludeEnvironments: true,
		IncludeIdentity:     false,
		Now:                 time.Date(2026, 12, 15, 12, 34, 56, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	doc, payload, err := DecodeBackup(data)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Format != BackupFormat || doc.Version != BackupVersion || !strings.HasPrefix(doc.Checksum, "sha256:") ||
		!doc.ExportedAt.Equal(time.Date(2026, 12, 15, 12, 34, 56, 0, time.UTC)) {
		t.Errorf("doc envelope = %+v", doc)
	}
	if sum.Profiles != 1 || sum.DHCPEntries != 1 || sum.Environments != 1 || sum.IncludesIdentity {
		t.Errorf("summary = %+v", sum)
	}
	if len(payload.Profiles) != 1 || payload.Profiles[0].SourceAdapterGUID != "{ETH-1}" {
		t.Errorf("profile metadata = %+v", payload.Profiles)
	}
	p := payload.Profiles[0].Profile
	if p.Computer != "" || p.Workgroup != "" || p.MAC != "" {
		t.Errorf("identity fields not stripped by default: %+v", p)
	}
	if p.IPv4[0] != "192.168.1.10" || p.Masks[0] != "255.255.255.0" || p.AddressMode != model.ModeManual || len(p.DNS) != 2 {
		t.Errorf("profile fields lost: %+v", p)
	}
	if payload.ProfilePreferences == nil || !payload.ProfilePreferences.Pref("办公室").Favorite ||
		payload.Recommendations == nil || payload.QuickFill == nil || payload.SubnetTool == nil {
		t.Errorf("optional preferences missing: %+v", payload)
	}
	if payload.DHCPHistory == nil || len(payload.DHCPHistory.Entries) != 1 || payload.DHCPHistory.Entries[0].Note != "租约备注" {
		t.Errorf("DHCP history missing: %+v", payload.DHCPHistory)
	}
	if len(payload.Environments) != 1 || payload.Environments[0].Name != "办公室环境" {
		t.Errorf("environments = %+v", payload.Environments)
	}
	// Logs, active exit records and snapshots must never be in the backup.
	text := string(data)
	for _, secret := range []string{"LOG-SECRET-PASSWORD", "active-restore-secret", "snapshot-secret", "favorite_adapters"} {
		if strings.Contains(text, secret) {
			t.Errorf("backup leaked excluded content %q", secret)
		}
	}
	if strings.Contains(text, "appearance") || strings.Contains(text, "windows") {
		t.Errorf("backup leaked unrelated settings sections")
	}
	// Explicit identity includes the three fields.
	data2, _, err := s.BuildBackup(BackupExportOptions{Profiles: profiles, IncludeIdentity: true})
	if err != nil {
		t.Fatal(err)
	}
	_, payload2, err := DecodeBackup(data2)
	if err != nil || payload2.Profiles[0].Profile.Computer != "PC-001" || payload2.Profiles[0].Profile.MAC != "02-1A-2B-3C-4D-5E" {
		t.Errorf("identity include = %+v, %v", payload2.Profiles, err)
	}
	// Unknown envelope and payload fields are tolerated (compatibility).
	var rawDoc map[string]json.RawMessage
	if err := json.Unmarshal(data, &rawDoc); err != nil {
		t.Fatal(err)
	}
	var rawPayload map[string]json.RawMessage
	if err := json.Unmarshal(doc.Payload, &rawPayload); err != nil {
		t.Fatal(err)
	}
	rawPayload["future_section"] = json.RawMessage(`{"x":1}`)
	newPayload, _ := json.Marshal(rawPayload)
	sum256 := sha256.Sum256(newPayload)
	rawDoc["payload"] = newPayload
	rawDoc["checksum"] = json.RawMessage(`"sha256:` + hex.EncodeToString(sum256[:]) + `"`)
	rawDoc["future_envelope"] = json.RawMessage(`true`)
	patched, _ := json.Marshal(rawDoc)
	if _, payload3, err := DecodeBackup(patched); err != nil || len(payload3.Profiles) != 1 {
		t.Errorf("unknown fields broke decode: %v", err)
	}
}

func TestTransferDecodeValidationTamperAndLimits(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	profiles := []model.Profile{transferTestProfile("A", "10.0.0.2", "255.255.255.0", "10.0.0.1")}
	data, _, err := s.BuildBackup(BackupExportOptions{Profiles: profiles})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := DecodeBackup(data); err != nil {
		t.Fatal(err)
	}
	// Tampered payload fails checksum.
	var doc BackupDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	tampered := bytes.Replace(data, []byte("10.0.0.2"), []byte("10.0.0.9"), 1)
	if _, _, err := DecodeBackup(tampered); err == nil || !strings.Contains(err.Error(), "摘要校验失败") {
		t.Errorf("tampered decode = %v", err)
	}
	// Wrong format and newer version are refused.
	badFmt := doc
	badFmt.Format = "other"
	raw, _ := json.Marshal(badFmt)
	if _, _, err := DecodeBackup(raw); err == nil || !strings.Contains(err.Error(), "不是 NetShift") {
		t.Errorf("bad format = %v", err)
	}
	badVer := doc
	badVer.Version = 2
	raw, _ = json.Marshal(badVer)
	if _, _, err := DecodeBackup(raw); err == nil || !strings.Contains(err.Error(), "版本") {
		t.Errorf("bad version = %v", err)
	}
	if _, _, err := DecodeBackup([]byte("{not json")); err == nil {
		t.Error("corrupt JSON accepted")
	}
	if _, _, err := DecodeBackup([]byte("null")); err == nil {
		t.Error("null backup accepted")
	}
	if _, _, err := DecodeBackup(make([]byte, BackupMaxBytes+1)); err == nil || !strings.Contains(err.Error(), "超过上限") {
		t.Errorf("oversized decode = %v", err)
	}
	sparse := filepath.Join(t.TempDir(), "huge.json")
	f, err := os.Create(sparse)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(BackupMaxBytes + 1); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()
	if _, _, err := s.ReadBackupFile(sparse); err == nil || !strings.Contains(err.Error(), "超过上限") {
		t.Errorf("oversized file read = %v", err)
	}

	// Helper to build signed documents from a custom payload object.
	build := func(payload any) []byte {
		body, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		h := sha256.Sum256(body)
		d := BackupDocument{Format: BackupFormat, Version: BackupVersion, ExportedAt: time.Now(),
			Checksum: BackupChecksumAlgo + hex.EncodeToString(h[:]), Payload: body}
		out, _ := json.Marshal(d)
		return out
	}
	// Field validation.
	badProfile := transferTestProfile("B", "999.1.1.1", "255.255.255.0", "10.0.0.1")
	if _, _, err := DecodeBackup(build(BackupPayload{Profiles: []BackupProfile{{Profile: badProfile}}})); err == nil || !strings.Contains(err.Error(), "字段无效") {
		t.Errorf("bad profile IP = %v", err)
	}
	dup := []BackupProfile{
		{Profile: transferTestProfile("A", "10.0.0.2", "255.255.255.0", "10.0.0.1")},
		{Profile: transferTestProfile("a", "10.0.0.3", "255.255.255.0", "10.0.0.1")},
	}
	if _, _, err := DecodeBackup(build(BackupPayload{Profiles: dup})); err == nil || !strings.Contains(err.Error(), "重名") {
		t.Errorf("duplicate backup names = %v", err)
	}
	badHist := model.NewDHCPHistory()
	badHist.Entries = []model.DHCPHistoryEntry{{IP: "bad"}}
	if _, _, err := DecodeBackup(build(BackupPayload{DHCPHistory: &badHist})); err == nil || !strings.Contains(err.Error(), "DHCP 历史") {
		t.Errorf("bad DHCP = %v", err)
	}
	badEnv := transferTestEnvironment()
	badEnv.Adapters[0].GUID = ""
	if _, _, err := DecodeBackup(build(BackupPayload{Environments: []*environment.Environment{badEnv}})); err == nil || !strings.Contains(err.Error(), "命名环境") {
		t.Errorf("bad env = %v", err)
	}
	// Build count/size limits.
	many := make([]model.Profile, BackupMaxProfiles+1)
	for i := range many {
		many[i] = transferTestProfile("P"+itoaSmall(i), "10.0.0.2", "255.255.255.0", "10.0.0.1")
	}
	if _, _, err := s.BuildBackup(BackupExportOptions{Profiles: many}); err == nil || !strings.Contains(err.Error(), "超过备份上限") {
		t.Errorf("profile limit = %v", err)
	}
	if _, _, err := s.BuildBackup(BackupExportOptions{}); err == nil || !strings.Contains(err.Error(), "未选择") {
		t.Errorf("empty backup = %v", err)
	}
}

func TestTransferWriteFileAtomicConfirmProtectedAndBackup(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	profiles := []model.Profile{transferTestProfile("A", "10.0.0.2", "255.255.255.0", "10.0.0.1")}
	data, _, err := s.BuildBackup(BackupExportOptions{Profiles: profiles})
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out", "backup.json")
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.WriteBackupFile(out, data, false); err != nil {
		t.Fatal(err)
	}
	stored, _ := os.ReadFile(out)
	if !bytes.Equal(stored, data) {
		t.Error("written backup differs")
	}
	if entries, _ := os.ReadDir(filepath.Dir(out)); len(entries) != 1 {
		t.Errorf("temporary file left behind: %v", entries)
	}
	// Existing target requires explicit confirmation and stays untouched.
	sentinel := []byte("existing-user-file")
	if err := os.WriteFile(out, sentinel, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.WriteBackupFile(out, data, false); err == nil || !strings.Contains(err.Error(), "已存在") {
		t.Errorf("existing without confirm = %v", err)
	}
	if got, _ := os.ReadFile(out); !bytes.Equal(got, sentinel) {
		t.Error("existing file overwritten without confirmation")
	}
	if err := s.WriteBackupFile(out, data, true); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(out); !bytes.Equal(got, data) {
		t.Error("confirmed overwrite did not replace")
	}
	// App data files are protected even with confirmation.
	for _, protected := range []string{s.profilePath(), s.SettingsPath(), s.DHCPHistoryPath(), s.LogPath(), filepath.Join(s.Dir, environment.FileName)} {
		if err := s.WriteBackupFile(protected, data, true); err == nil || !strings.Contains(err.Error(), "不能覆盖应用自身数据") {
			t.Errorf("protected path %s = %v", protected, err)
		}
	}
	if err := s.WriteBackupFile(filepath.Join(s.Dir, "snapshots", "x.json"), data, true); err == nil {
		t.Error("snapshots path accepted")
	}
	// A directory target fails.
	if err := s.WriteBackupFile(dir, data, true); err == nil {
		t.Error("directory target accepted")
	}
	if err := s.WriteBackupFile("", data, true); err == nil {
		t.Error("empty target accepted")
	}
	if err := s.WriteBackupFile(filepath.Join(dir, "bad.json"), []byte("not a backup"), false); err == nil {
		t.Error("invalid backup data accepted")
	}
	if _, err := os.Stat(filepath.Join(dir, "bad.json")); !os.IsNotExist(err) {
		t.Error("invalid write created target")
	}

	// Exclusive, verified backup of ip.dat before import.
	if _, err := s.BackupProfilesBeforeImport(time.Now()); err != nil {
		t.Fatal(err)
	}
	// Missing ip.dat returns no backup.
	if p, err := s.BackupProfilesBeforeImport(time.Now()); err != nil || p != "" {
		t.Errorf("missing ip.dat backup = %q, %v", p, err)
	}
	oldRaw := []byte("\xEF\xBB\xBF; old ip.dat\n[Old]\nDHCP=0\n")
	if err := os.WriteFile(s.profilePath(), oldRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 15, 13, 0, 0, 0, time.UTC)
	path1, err := s.BackupProfilesBeforeImport(now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(filepath.Base(path1), "ip.dat.bak-import-20261215-130000") {
		t.Errorf("backup name = %s", path1)
	}
	if got, _ := os.ReadFile(path1); !bytes.Equal(got, oldRaw) {
		t.Error("import backup content mismatch")
	}
	path2, err := s.BackupProfilesBeforeImport(now)
	if err != nil || path2 == path1 {
		t.Errorf("second import backup = %q, %v", path2, err)
	}
	if got, _ := os.ReadFile(path2); !bytes.Equal(got, oldRaw) {
		t.Error("second import backup mismatch")
	}
}

func TestTransferImportPreviewConflictsActionsIdentityGUIDAndFingerprint(t *testing.T) {
	existing := []model.Profile{
		transferTestProfile("办公室", "192.168.1.10", "255.255.255.0", "192.168.1.1"),
		transferTestProfile("家里", "192.168.2.10", "255.255.255.0", "192.168.2.1"),
	}
	newProfile := transferTestProfile("现场", "10.0.0.5", "255.255.0.0", "10.0.0.1")
	remoteProfile := transferTestProfile("远程", "172.16.0.5", "255.255.0.0", "172.16.0.1")
	remoteProfile.Adapter = "办公室网卡（源机）"
	payload := BackupPayload{
		Profiles: []BackupProfile{
			{Profile: existing[0], SourceAdapterGUID: "{ETH-1}"},
			{Profile: newProfile, SourceAdapterGUID: "{ETH-2}"},
			{Profile: remoteProfile, SourceAdapterGUID: "{REMOTE-1}"},
		},
		ProfilePreferences: &model.ProfilePreferences{Profiles: map[string]model.ProfilePreference{"办公室": {Favorite: true}}},
		DHCPHistory:        &model.DHCPHistory{Schema: model.DHCPHistorySchema, Limit: 50, Entries: []model.DHCPHistoryEntry{{IP: "192.168.1.33"}}},
		Environments:       []*environment.Environment{transferTestEnvironment()},
	}
	local := map[string]string{"{LOCAL-ETH}": "本地以太网", "{LOCAL-WIFI}": "本地WLAN"}
	opts := ImportOptions{LocalAdapters: local, GUIDMapping: map[string]string{"{REMOTE-1}": "{LOCAL-WIFI}"}}
	preview, err := BuildImportPreview(existing, payload, "sha256:test", opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Items) != 3 || !preview.Items[0].Conflict || preview.Items[0].Action != ImportActionSkip ||
		preview.Items[0].ExistingName != "办公室" {
		t.Errorf("conflict preview = %+v", preview.Items[0])
	}
	if preview.Skipped != 1 || preview.Imported != 2 || preview.ArchivedSections == nil || len(preview.ArchivedSections) != 3 || !preview.Changed {
		t.Errorf("counts/archived = skipped %d imported %d archived %v changed %v", preview.Skipped, preview.Imported, preview.ArchivedSections, preview.Changed)
	}
	if preview.Items[2].ReboundGUID != "{LOCAL-WIFI}" || !preview.Items[2].CrossMachine ||
		preview.ResultProfiles[findProfileIndex(preview.ResultProfiles, "远程")].Adapter != "本地WLAN" {
		t.Errorf("GUID rebind = %+v result=%+v", preview.Items[2], preview.ResultProfiles)
	}
	for _, p := range preview.ResultProfiles {
		if p.Name == "现场" && (p.Computer != "" || p.Workgroup != "" || p.MAC != "") {
			t.Errorf("identity not stripped from new profile: %+v", p)
		}
	}
	if len(preview.Warnings) == 0 {
		t.Error("identity/archived warnings missing")
	}

	// Per-item overwrite, rename and identity opt-in.
	opts2 := normalizeImportOptions(opts)
	opts2.Items = map[int]ImportItemOption{
		0: {Action: ImportActionOverwrite},
		1: {Action: ImportActionRename, NewName: "现场-新"},
	}
	opts2.IncludeIdentity = true
	preview2, err := BuildImportPreview(existing, payload, "sha256:test", opts2)
	if err != nil {
		t.Fatal(err)
	}
	if preview2.Overwritten != 1 || preview2.Renamed != 1 || preview2.Items[0].EffectiveName != "办公室" ||
		preview2.Items[1].EffectiveName != "现场-新" {
		t.Errorf("per-item actions = %+v", preview2.Items)
	}
	office := preview2.ResultProfiles[findProfileIndex(preview2.ResultProfiles, "办公室")]
	if office.IPv4[0] != "192.168.1.10" || office.Computer != "PC-001" || office.MAC != "02-1A-2B-3C-4D-5E" {
		t.Errorf("overwrite/identity = %+v", office)
	}
	if findProfileIndex(preview2.ResultProfiles, "现场") >= 0 || findProfileIndex(preview2.ResultProfiles, "现场-新") < 0 {
		t.Errorf("rename result = %+v", preview2.ResultProfiles)
	}

	// Default rename name auto-numbers when the first candidate collides.
	optsAuto := normalizeImportOptions(opts)
	existingWithSuffix := append(append([]model.Profile(nil), existing...), transferTestProfile("办公室 (导入)", "10.9.9.9", "255.255.255.0", "10.9.9.1"))
	optsAuto.Items = map[int]ImportItemOption{0: {Action: ImportActionRename}}
	preview3, err := BuildImportPreview(existingWithSuffix, BackupPayload{Profiles: payload.Profiles[:1]}, "sha256:test", optsAuto)
	if err != nil || preview3.Items[0].RenameTo != "办公室 (导入 2)" {
		t.Errorf("auto rename = %+v, %v", preview3.Items, err)
	}
	// Conflicts with an explicit rename target, unknown mapping and invalid actions fail.
	badOpts := normalizeImportOptions(opts)
	badOpts.Items = map[int]ImportItemOption{0: {Action: ImportActionRename, NewName: "家里"}}
	if _, err := BuildImportPreview(existing, payload, "sha256:test", badOpts); err == nil || !strings.Contains(err.Error(), "改名目标") {
		t.Errorf("rename collision = %v", err)
	}
	badMap := normalizeImportOptions(opts)
	badMap.GUIDMapping = map[string]string{"{REMOTE-1}": "{MISSING}"}
	if _, err := BuildImportPreview(existing, payload, "sha256:test", badMap); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Errorf("unknown mapping = %v", err)
	}
	badAction := normalizeImportOptions(opts)
	badAction.Items = map[int]ImportItemOption{0: {Action: "bogus"}}
	if _, err := BuildImportPreview(existing, payload, "sha256:test", badAction); err == nil || !strings.Contains(err.Error(), "动作无效") {
		t.Errorf("bad action = %v", err)
	}
	// Fingerprint changes when the library or mapping changes.
	changed := append(append([]model.Profile(nil), existing...), transferTestProfile("新增", "10.1.1.1", "255.255.255.0", "10.1.1.254"))
	otherLib, err := BuildImportPreview(changed, payload, "sha256:test", opts)
	if err != nil {
		t.Fatal(err)
	}
	if otherLib.LibraryFingerprint == preview.LibraryFingerprint || otherLib.Fingerprint == preview.Fingerprint {
		t.Error("library change did not change fingerprint")
	}
	otherMap := normalizeImportOptions(opts)
	otherMap.GUIDMapping = map[string]string{"{REMOTE-1}": "{LOCAL-ETH}"}
	otherPreview, err := BuildImportPreview(existing, payload, "sha256:test", otherMap)
	if err != nil || otherPreview.Fingerprint == preview.Fingerprint {
		t.Errorf("mapping change fingerprint = %v", err)
	}
	// Archive-only backup has nothing to import and no library change.
	archiveOnly, err := BuildImportPreview(existing, BackupPayload{ProfilePreferences: &model.ProfilePreferences{}}, "sha256:test", ImportOptions{})
	if err != nil || archiveOnly.Changed || len(archiveOnly.ResultProfiles) != len(existing) {
		t.Errorf("archive-only preview = %+v, %v", archiveOnly, err)
	}
}
