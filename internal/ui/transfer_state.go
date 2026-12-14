package ui

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"netshift/internal/model"
	"netshift/internal/store"
)

// TransferState is the backup/import window's state and injectable file
// chooser seam (nil uses the native mygo dialog in production).
type TransferState struct {
	OutputPath          string
	ConfirmOverwrite    bool
	SelectedProfiles    map[string]bool
	LocationFilter      string
	IncludePreferences  bool
	IncludeDHCPHistory  bool
	IncludeEnvironments bool
	IncludeIdentity     bool
	ExportErr           string
	ExportMsg           string

	ImportPath            string
	previewPath           string
	revision              store.ProfileRevision
	IncludeImportIdentity bool
	ImportLoaded          bool
	ImportDoc             store.BackupDocument
	ImportPayload         store.BackupPayload
	ImportChecksum        string
	ImportLibrary         []model.Profile
	ImportLocal           map[string]string
	ImportOptions         store.ImportOptions
	ImportPreview         *store.ImportPreview
	ImportErr             string
	ImportMsg             string
	ImportApplied         bool

	chooseSave func(current string) (string, error)
	chooseOpen func(current string) (string, error)
}

func (a *App) openTransfer() {
	a.transferEnsureSelection()
	a.openWindow("transfer", "备份与导入 - NetShift", 860, 840, 700, 560, a.TransferView)
}

func (a *App) transferEnsureSelection() {
	if a.Transfer.SelectedProfiles != nil {
		return
	}
	a.Transfer.SelectedProfiles = map[string]bool{}
	for _, p := range a.profiles {
		a.Transfer.SelectedProfiles[p.Name] = true
	}
}

func (a *App) transferLocalAdapters() map[string]string {
	out := map[string]string{}
	for _, ad := range a.allAdapters {
		guid := model.NormalizeGUID(ad.GUID)
		name := strings.TrimSpace(ad.Name)
		if guid != "" && name != "" {
			out[guid] = name
		}
	}
	for _, ad := range a.adapters {
		guid := model.NormalizeGUID(ad.GUID)
		name := strings.TrimSpace(ad.Name)
		if guid != "" && name != "" {
			out[guid] = name
		}
	}
	return store.SortedLocalAdapters(out)
}

func (a *App) transferAdapterGUIDByName() map[string]string {
	out := map[string]string{}
	for _, ad := range a.allAdapters {
		name := strings.ToLower(strings.TrimSpace(ad.Name))
		if name != "" && strings.TrimSpace(ad.GUID) != "" {
			out[name] = strings.TrimSpace(ad.GUID)
		}
	}
	for _, ad := range a.adapters {
		name := strings.ToLower(strings.TrimSpace(ad.Name))
		if name != "" && strings.TrimSpace(ad.GUID) != "" {
			out[name] = strings.TrimSpace(ad.GUID)
		}
	}
	return out
}

func (a *App) transferChooseOutputFile() {
	var path string
	var err error
	if fn := a.Transfer.chooseSave; fn != nil {
		path, err = fn(a.Transfer.OutputPath)
	} else if mygo.App.IsReady() {
		path, err = mygo.Dialog.Save(mygo.SaveDialogOptions{
			Title:       "导出 NetShift 备份",
			DefaultPath: a.Transfer.OutputPath,
			ButtonLabel: "保存备份",
			Filters:     []mygo.FileFilter{{Name: "NetShift 备份 (*.json)", Extensions: []string{"json"}}},
		})
	} else {
		a.setStatus("✗ 当前环境无法打开文件选择框，请直接填写本地路径")
		return
	}
	if err != nil {
		a.Transfer.ExportErr = "选择输出文件失败：" + err.Error()
		a.setStatus("✗ " + a.Transfer.ExportErr)
		return
	}
	if strings.TrimSpace(path) != "" {
		a.Transfer.OutputPath = path
		a.Transfer.ConfirmOverwrite = false
		a.Transfer.ExportErr = ""
	}
}

func (a *App) transferChooseImportFile() {
	var path string
	var err error
	if fn := a.Transfer.chooseOpen; fn != nil {
		path, err = fn(a.Transfer.ImportPath)
	} else if mygo.App.IsReady() {
		paths, oerr := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Title:       "选择 NetShift 备份文件",
			DefaultPath: a.Transfer.ImportPath,
			ButtonLabel: "打开备份",
			Filters:     []mygo.FileFilter{{Name: "NetShift 备份 (*.json)", Extensions: []string{"json"}}},
		})
		if oerr != nil {
			err = oerr
		} else if len(paths) == 0 {
			err = fmt.Errorf("未选择文件")
		} else {
			path = paths[0]
		}
	} else {
		a.setStatus("✗ 当前环境无法打开文件选择框，请直接填写本地路径")
		return
	}
	if err != nil {
		a.Transfer.ImportErr = "选择备份文件失败：" + err.Error()
		a.setStatus("✗ " + a.Transfer.ImportErr)
		return
	}
	if strings.TrimSpace(path) != "" {
		a.Transfer.ImportPath = path
		a.Transfer.ImportErr = ""
	}
}

func transferSummaryText(sum store.BackupSummary) string {
	var parts []string
	if sum.Profiles > 0 {
		parts = append(parts, fmt.Sprintf("方案 %d 个", sum.Profiles))
	}
	if len(sum.PreferenceParts) > 0 {
		parts = append(parts, "偏好（"+strings.Join(sum.PreferenceParts, "、")+"）")
	}
	if sum.DHCPEntries > 0 || len(sum.ArchivedSections) > 0 && strings.Contains(strings.Join(sum.ArchivedSections, ","), "dhcp_history") {
		parts = append(parts, fmt.Sprintf("DHCP 历史 %d 条", sum.DHCPEntries))
	}
	if sum.Environments > 0 || strings.Contains(strings.Join(sum.ArchivedSections, ","), "environments") {
		parts = append(parts, fmt.Sprintf("命名环境 %d 个", sum.Environments))
	}
	if sum.IncludesIdentity {
		parts = append(parts, "含身份字段")
	} else {
		parts = append(parts, "不含身份字段")
	}
	if len(parts) == 0 {
		parts = append(parts, "无内容")
	}
	return strings.Join(parts, "，")
}

func (a *App) transferExport() bool {
	if !a.permitWrite(false) {
		return false
	}
	if a.isClosed() {
		a.Transfer.ExportErr = "程序已退出，未导出"
		a.setStatus("✗ " + a.Transfer.ExportErr)
		return false
	}
	if a.isLoading() {
		a.Transfer.ExportErr = "数据尚未加载完成，暂不能导出备份"
		a.setStatus("✗ " + a.Transfer.ExportErr)
		return false
	}
	a.transferEnsureSelection()
	selected := make([]model.Profile, 0, len(a.profiles))
	for _, p := range a.profiles {
		if a.Transfer.SelectedProfiles[p.Name] {
			selected = append(selected, p.Clone())
		}
	}
	if len(selected) == 0 && !a.Transfer.IncludePreferences && !a.Transfer.IncludeDHCPHistory && !a.Transfer.IncludeEnvironments {
		a.Transfer.ExportErr = "请至少选择一个方案、可选偏好、DHCP 历史或命名环境"
		a.setStatus("✗ " + a.Transfer.ExportErr)
		return false
	}
	if strings.TrimSpace(a.Transfer.OutputPath) == "" {
		a.Transfer.ExportErr = "请选择本地输出文件路径"
		a.setStatus("✗ " + a.Transfer.ExportErr)
		return false
	}
	opts := store.BackupExportOptions{
		Profiles:            selected,
		AdapterGUIDByName:   a.transferAdapterGUIDByName(),
		IncludePreferences:  a.Transfer.IncludePreferences,
		IncludeDHCPHistory:  a.Transfer.IncludeDHCPHistory,
		IncludeEnvironments: a.Transfer.IncludeEnvironments,
		IncludeIdentity:     a.Transfer.IncludeIdentity,
		AppVersion:          a.Version(),
		Now:                 time.Now(),
	}
	data, summary, err := a.store.BuildBackup(opts)
	if err != nil {
		a.Transfer.ExportErr = err.Error()
		a.Transfer.ExportMsg = ""
		a.setStatus("✗ 导出备份失败：" + err.Error())
		return false
	}
	overwrite := a.Transfer.ConfirmOverwrite
	a.Transfer.ConfirmOverwrite = false
	if err := a.store.WriteBackupFile(a.Transfer.OutputPath, data, overwrite); err != nil {
		a.Transfer.ExportErr = err.Error()
		a.Transfer.ExportMsg = ""
		a.setStatus("✗ 导出备份失败：" + err.Error())
		return false
	}
	a.Transfer.ExportErr = ""
	a.Transfer.ExportMsg = fmt.Sprintf("✓ 已导出备份：%s（%s，%d 字节）", filepath.Clean(a.Transfer.OutputPath), transferSummaryText(summary), summary.Bytes)
	a.setStatus(a.Transfer.ExportMsg)
	return true
}

func (a *App) transferPreviewImport() bool {
	a.Transfer.ImportErr = ""
	a.Transfer.ImportMsg = ""
	a.Transfer.ImportPreview = nil
	a.Transfer.ImportLoaded = false
	a.Transfer.ImportApplied = false
	path := strings.TrimSpace(a.Transfer.ImportPath)
	if path == "" {
		a.Transfer.ImportErr = "请选择要预览的备份文件"
		a.setStatus("✗ " + a.Transfer.ImportErr)
		return false
	}
	doc, payload, err := a.store.ReadBackupFile(path)
	if err != nil {
		a.Transfer.ImportErr = err.Error()
		a.setStatus("✗ 读取备份失败：" + err.Error())
		return false
	}
	existing, revision, err := a.store.ReadImportLibrary()
	if err != nil {
		a.Transfer.ImportErr = "读取当前方案库失败：" + err.Error()
		a.setStatus("✗ " + a.Transfer.ImportErr)
		return false
	}
	local := a.transferLocalAdapters()
	opts := store.ImportOptions{
		IncludeIdentity: a.Transfer.IncludeImportIdentity,
		LocalAdapters:   local,
		GUIDMapping:     map[string]string{},
		Items:           map[int]store.ImportItemOption{},
	}
	preview, err := store.BuildImportPreview(existing, payload, doc.Checksum, opts)
	if err != nil {
		a.Transfer.ImportErr = err.Error()
		a.Transfer.ImportLibrary = existing
		a.Transfer.ImportLocal = local
		a.Transfer.ImportDoc = doc
		a.Transfer.ImportPayload = payload
		a.Transfer.ImportChecksum = doc.Checksum
		a.Transfer.ImportOptions = opts
		a.setStatus("✗ 生成导入预览失败：" + err.Error())
		return false
	}
	a.Transfer.ImportDoc = doc
	a.Transfer.ImportPayload = payload
	a.Transfer.ImportChecksum = doc.Checksum
	a.Transfer.ImportLibrary = existing
	a.Transfer.ImportLocal = local
	a.Transfer.ImportOptions = opts
	a.Transfer.ImportLoaded = true
	a.Transfer.previewPath = path
	a.Transfer.revision = revision
	a.Transfer.ImportPreview = &preview
	a.Transfer.ImportMsg = fmt.Sprintf("✓ 预览已生成：可导入 %d 个，覆盖 %d 个，改名 %d 个，跳过 %d 个；确认前尚未写入任何数据。",
		preview.Imported, preview.Overwritten, preview.Renamed, preview.Skipped)
	a.setStatus(a.Transfer.ImportMsg)
	return true
}

func (a *App) transferRebuildPreview() bool {
	if !a.Transfer.ImportLoaded {
		return false
	}
	opts := a.Transfer.ImportOptions
	opts.IncludeIdentity = a.Transfer.IncludeImportIdentity
	opts.LocalAdapters = a.Transfer.ImportLocal
	preview, err := store.BuildImportPreview(a.Transfer.ImportLibrary, a.Transfer.ImportPayload, a.Transfer.ImportChecksum, opts)
	if err != nil {
		a.Transfer.ImportErr = err.Error()
		a.setStatus("✗ " + err.Error())
		return false
	}
	a.Transfer.ImportOptions = opts
	a.Transfer.ImportPreview = &preview
	a.Transfer.ImportErr = ""
	a.Transfer.ImportMsg = fmt.Sprintf("✓ 预览已更新：可导入 %d 个，覆盖 %d 个，改名 %d 个，跳过 %d 个。",
		preview.Imported, preview.Overwritten, preview.Renamed, preview.Skipped)
	return true
}

func (a *App) transferSetItemAction(index int, action string) {
	if a.Transfer.ImportOptions.Items == nil {
		a.Transfer.ImportOptions.Items = map[int]store.ImportItemOption{}
	}
	opt := a.Transfer.ImportOptions.Items[index]
	opt.Action = action
	if action != store.ImportActionRename {
		opt.NewName = ""
	}
	a.Transfer.ImportOptions.Items[index] = opt
	a.transferRebuildPreview()
}

func (a *App) transferSetItemRename(index int, name string) {
	if a.Transfer.ImportOptions.Items == nil {
		a.Transfer.ImportOptions.Items = map[int]store.ImportItemOption{}
	}
	opt := a.Transfer.ImportOptions.Items[index]
	opt.Action = store.ImportActionRename
	opt.NewName = strings.TrimSpace(name)
	a.Transfer.ImportOptions.Items[index] = opt
	a.transferRebuildPreview()
}

func (a *App) transferSetGUIDMapping(sourceGUID, localGUID string) {
	if a.Transfer.ImportOptions.GUIDMapping == nil {
		a.Transfer.ImportOptions.GUIDMapping = map[string]string{}
	}
	src := model.NormalizeGUID(sourceGUID)
	if src == "" {
		return
	}
	localGUID = model.NormalizeGUID(localGUID)
	if localGUID == "" {
		delete(a.Transfer.ImportOptions.GUIDMapping, src)
	} else {
		a.Transfer.ImportOptions.GUIDMapping[src] = localGUID
	}
	a.transferRebuildPreview()
}

func (a *App) transferConfirmImport() bool {
	if !a.permitWrite(false) {
		return false
	}
	if a.isClosed() {
		a.Transfer.ImportErr = "程序已退出，未导入"
		a.setStatus("✗ " + a.Transfer.ImportErr)
		return false
	}
	if a.isLoading() {
		a.Transfer.ImportErr = "数据尚未加载完成，暂不能导入方案"
		a.setStatus("✗ " + a.Transfer.ImportErr)
		return false
	}
	if !a.Transfer.ImportLoaded || a.Transfer.ImportPreview == nil {
		a.Transfer.ImportErr = "请先生成导入预览"
		a.setStatus("✗ " + a.Transfer.ImportErr)
		return false
	}
	if a.Transfer.ImportErr != "" {
		a.Transfer.ImportErr = "预览存在错误，请先修正或重新预览：" + a.Transfer.ImportErr
		a.setStatus("✗ " + a.Transfer.ImportErr)
		return false
	}
	if strings.TrimSpace(a.Transfer.ImportPath) != a.Transfer.previewPath {
		a.Transfer.ImportErr = "备份路径在预览后发生变化，请重新预览"
		a.setStatus("✗ " + a.Transfer.ImportErr)
		return false
	}
	doc, payload, err := a.store.ReadBackupFile(a.Transfer.previewPath)
	if err != nil || doc.Checksum != a.Transfer.ImportChecksum {
		a.Transfer.ImportErr = "备份在预览后发生变化或无法读取，请重新预览"
		if err != nil {
			a.Transfer.ImportErr += "：" + err.Error()
		}
		a.setStatus("✗ " + a.Transfer.ImportErr)
		return false
	}
	current, revision, err := a.store.ReadImportLibrary()
	if err != nil {
		a.Transfer.ImportErr = "读取当前方案库失败，未导入：" + err.Error()
		a.setStatus("✗ " + a.Transfer.ImportErr)
		return false
	}
	opts := a.Transfer.ImportOptions
	opts.IncludeIdentity = a.Transfer.IncludeImportIdentity
	opts.LocalAdapters = a.transferLocalAdapters()
	fresh, err := store.BuildImportPreview(current, payload, doc.Checksum, opts)
	if err != nil {
		a.Transfer.ImportErr = "确认前重新校验失败，未导入：" + err.Error()
		a.setStatus("✗ " + a.Transfer.ImportErr)
		return false
	}
	if revision != a.Transfer.revision || fresh.Fingerprint != a.Transfer.ImportPreview.Fingerprint {
		a.Transfer.ImportErr = "方案库、网卡映射或导入选项在预览后发生变化，请重新预览后再确认"
		a.setStatus("✗ " + a.Transfer.ImportErr)
		return false
	}
	if !fresh.Changed {
		msg := "✓ 备份未包含可导入的方案变更（其他分区仅归档），未写入任何数据。"
		a.Transfer.ImportMsg = msg
		a.Transfer.ImportErr = ""
		a.Transfer.ImportApplied = true
		a.Transfer.ImportLoaded = false
		a.Transfer.ImportPreview = nil
		a.Transfer.ImportPayload = store.BackupPayload{}
		a.Transfer.ImportOptions = store.ImportOptions{}
		a.setStatus(msg)
		return true
	}
	backupPath, err := a.store.BackupProfilesBeforeImport(time.Now())
	if err != nil {
		a.Transfer.ImportErr = "导入前备份 ip.dat 失败，未写入：" + err.Error()
		a.setStatus("✗ " + a.Transfer.ImportErr)
		return false
	}
	if err := a.commitProfilesIfRevision(fresh.ResultProfiles, &revision); err != nil {
		a.Transfer.ImportErr = "写入方案库失败，原文件与草稿保留：" + err.Error()
		a.setStatus("✗ " + a.Transfer.ImportErr)
		return false
	}
	msg := fmt.Sprintf("✓ 已导入方案库：导入 %d 个，覆盖 %d 个，改名 %d 个，跳过 %d 个；仅写入 ip.dat，未改设置/环境/DHCP/历史，未写系统。",
		fresh.Imported, fresh.Overwritten, fresh.Renamed, fresh.Skipped)
	if backupPath != "" {
		msg += " 原 ip.dat 已备份为 " + filepath.Base(backupPath) + "。"
	}
	a.Transfer.ImportMsg = msg
	a.Transfer.ImportErr = ""
	a.Transfer.ImportApplied = true
	a.Transfer.ImportLoaded = false
	a.Transfer.ImportPreview = nil
	a.Transfer.ImportPayload = store.BackupPayload{}
	a.Transfer.ImportOptions = store.ImportOptions{}
	a.setStatus(msg)
	return true
}

// transferSelectLocation selects only profiles whose location matches the
// filter (case-insensitive trimmed equality).
func (a *App) transferSelectLocation() bool {
	loc := strings.TrimSpace(a.Transfer.LocationFilter)
	if loc == "" {
		a.Transfer.ExportErr = "请先填写要选择的地点名称"
		a.setStatus("✗ " + a.Transfer.ExportErr)
		return false
	}
	a.transferEnsureSelection()
	next := map[string]bool{}
	count := 0
	for _, p := range a.profiles {
		if strings.EqualFold(strings.TrimSpace(p.Location), loc) {
			next[p.Name] = true
			count++
		}
	}
	if count == 0 {
		a.Transfer.ExportErr = "没有找到地点为「" + loc + "」的方案"
		a.setStatus("✗ " + a.Transfer.ExportErr)
		return false
	}
	a.Transfer.SelectedProfiles = next
	a.Transfer.ExportErr = ""
	a.setStatus(fmt.Sprintf("已按地点「%s」选中 %d 个方案", loc, count))
	return true
}

func (a *App) transferSelectAllProfiles() {
	a.transferEnsureSelection()
	for _, p := range a.profiles {
		a.Transfer.SelectedProfiles[p.Name] = true
	}
	a.Transfer.ExportErr = ""
}

func (a *App) transferClearProfileSelection() {
	a.transferEnsureSelection()
	a.Transfer.SelectedProfiles = map[string]bool{}
}

func (a *App) transferSelectWholeBackup() {
	a.transferEnsureSelection()
	for _, p := range a.profiles {
		a.Transfer.SelectedProfiles[p.Name] = true
	}
	a.Transfer.IncludePreferences = true
	a.Transfer.IncludeDHCPHistory = true
	a.Transfer.IncludeEnvironments = true
	// 身份字段（主机名/工作组/MAC）保持显式选择，整包选择默认不勾选。
}

// transferSourceGUIDs lists the distinct source adapter GUIDs in the loaded
// backup for the mapping UI.
func (a *App) transferSourceGUIDs() []string {
	seen := map[string]bool{}
	var out []string
	for _, bp := range a.Transfer.ImportPayload.Profiles {
		guid := model.NormalizeGUID(bp.SourceAdapterGUID)
		if guid != "" && !seen[guid] {
			seen[guid] = true
			out = append(out, guid)
		}
	}
	sort.Strings(out)
	return out
}
