package ui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/store"
)

func transferImportActionLabel(action string) string {
	switch action {
	case store.ImportActionOverwrite:
		return "覆盖"
	case store.ImportActionSkip:
		return "跳过"
	case store.ImportActionRename:
		return "改名"
	default:
		return "导入"
	}
}

func transferImportActionFromLabel(label string) string {
	switch strings.TrimSpace(label) {
	case "覆盖":
		return store.ImportActionOverwrite
	case "跳过":
		return store.ImportActionSkip
	case "改名":
		return store.ImportActionRename
	default:
		return store.ImportActionImport
	}
}

func transferArchivedLabel(sections []string) string {
	if len(sections) == 0 {
		return "无"
	}
	names := map[string]string{
		"appearance":          "外观",
		"profile_preferences": "方案偏好",
		"recommendations":     "推荐记录",
		"quick_fill":          "快填偏好",
		"subnet_tool":         "子网最近记录",
		"dhcp_history":        "DHCP 历史",
		"environments":        "命名环境",
	}
	var out []string
	for _, s := range sections {
		if label, ok := names[s]; ok {
			out = append(out, label)
		} else {
			out = append(out, s)
		}
	}
	return strings.Join(out, "、")
}

// TransferView draws the backup/export and import preview window. Export
// writes only the user-chosen local file; import preview validates and
// archives other sections in the document without writing them, and only
// the confirmed import writes profiles through commitProfiles (ip.dat + tray).
func (a *App) TransferView(c *ui.Context) {
	useTheme(c)
	a.localeEnsureLoaded()
	a.transferEnsureSelection()
	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).Padding(windowPad).Gap(colGap).Children(func() {
				a.transferExportPanel(c)
				a.transferImportPanel(c)
			})
		})
		footerBar(c, func() {
			ui.Spacer(c).Grow(1)
			button(c, tr("common.close"), 84, func() { a.closeWindow("transfer") })
		})
		statusBar(c, a.statusText(), a.Version(), a.busyNow())
	})
}

func (a *App) transferExportPanel(c *ui.Context) {
	nsSection(c, "box", tr("transfer.export.title"), nsLabel(
		"只导出当前 NetShift 数据目录与本地方案；不含日志、临时运行态、待恢复项、快照或凭据。敏感身份字段与 DHCP 历史默认不选。",
		"Exports only the current NetShift data directory and local profiles; logs, runtime state, pending restores, snapshots and credentials are excluded. Identity fields and DHCP history are unselected by default."), func() {
		selected := 0
		for _, p := range a.profiles {
			if a.Transfer.SelectedProfiles[p.Name] {
				selected++
			}
		}
		pill(c, fmt.Sprintf(nsLabel("已选 %d / %d 个方案", "%d / %d profiles selected"), selected, len(a.profiles)), colInfo, colInfoBg, colInfoBorder)
	}, func() {
		toolFormRow(c, tr("transfer.output"), func() {
			if textField(c, &a.Transfer.OutputPath, 0).Grow(1).MinWidth(0).Placeholder("选择或填写本地备份 JSON 路径").Changed() {
				a.Transfer.ConfirmOverwrite = false
			}
			button(c, tr("transfer.choose_output"), 156, a.transferChooseOutputFile)
		})
		ui.Row(c).MarginStart(toolLabelWidth() + rowGap).Gap(unit).AlignItems(ui.Center).Children(func() {
			ui.Checkbox(c, &a.Transfer.ConfirmOverwrite, nsLabel("允许覆盖已有备份文件", "Allow replacing an existing backup")).FontSize(bodySize)
			nsHelp(c, nsLabel("覆盖备份", "Replace backup"), nsLabel("更换输出路径后要重新勾选。应用自身的数据文件始终受到保护。", "Changing the output path clears this option. Application data files are protected."))
		})
		ui.Divider(c)
		toolFormRow(c, nsLabel("按地点筛选：", "Location:"), func() {
			textField(c, &a.Transfer.LocationFilter, 0).Grow(1).MinWidth(0).Placeholder("如 北京总部")
			button(c, nsLabel("选中该地点方案", "Select location"), 156, func() { a.transferSelectLocation() })
		})
		toolField(c, nsLabel("备份方案：", "Profiles:"), func() {
			ui.Grid(c).Columns(3).Gap(2 * unit).Children(func() {
				quickChip(c, nsLabel("全选方案", "Select all"), false, a.transferSelectAllProfiles).Height(rowH - 2)
				quickChip(c, nsLabel("清空选择", "Clear selection"), false, a.transferClearProfileSelection).Height(rowH - 2)
				nsTooltip(c, quickChip(c, nsLabel("整包选择", "Full backup"), false, a.transferSelectWholeBackup).Height(rowH-2), "选中全部方案与可选偏好、DHCP 历史、命名环境。身份字段需单独勾选。")
			})
			if len(a.profiles) == 0 {
				toolEmpty(c, "layers", nsLabel("当前没有可导出的方案。", "No profiles to export"), nsLabel("可单独选择下方的偏好、DHCP 历史或网络环境", "Select preferences, DHCP history or environments below"))
				return
			}
			toolList(c, nsLabel("备份方案列表", "Backup profiles"), len(a.profiles), 5, rowH+6, func() {
				for _, p := range a.profiles {
					on := a.Transfer.SelectedProfiles[p.Name]
					toolDataRow(c.Key(p.Name)).Children(func() {
						box := nsTooltip(c, ui.Checkbox(c, &on, p.Name).FontSize(bodySize).Grow(1).Shrink(1).MinWidth(0), p.Name)
						if box.Changed() {
							a.Transfer.SelectedProfiles[p.Name] = on
						}
						longNameText(c, emptyDash(p.Location), "", hintSize, colTextMuted).Width(8 * hintSize)
						longNameText(c, emptyDash(p.PrimaryIP()), monoFont, hintSize, colLabel).Width(10 * hintSize)
					})
				}
			})
		})
		toolField(c, nsLabel("仅归档：", "Archive only:"), func() {
			toolChoiceGrid(c, 3, 3, 10*bodySize, func() {
				for _, option := range []struct {
					value         *bool
					label, detail string
				}{
					{&a.Transfer.IncludePreferences, nsLabel("可选偏好", "Preferences"), nsLabel("外观、方案偏好、推荐记录、快填偏好与子网最近记录。", "Appearance, profile preferences, recommendations, quick fill and recent subnets.")},
					{&a.Transfer.IncludeDHCPHistory, nsLabel("DHCP 历史", "DHCP history"), nsLabel("含 GUID 和备注。MAC 按下方身份选项处理。", "Includes GUIDs and notes. The identity option controls MAC addresses.")},
					{&a.Transfer.IncludeEnvironments, nsLabel("命名环境", "Environments"), nsLabel("含命名环境配置，排除待恢复记录与组合快照。", "Named environments only. Pending restores and combined snapshots are excluded.")},
				} {
					ui.Row(c).Height(rowH).Gap(unit).AlignItems(ui.Center).Children(func() {
						ui.Checkbox(c, option.value, option.label).FontSize(bodySize)
						nsTip(c, "info", option.label, option.detail)
					})
				}
			})
		})
		toolField(c, nsLabel("敏感信息：", "Identity:"), func() {
			ui.Checkbox(c, &a.Transfer.IncludeIdentity, nsLabel("包含身份字段：计算机名、工作组、MAC（敏感内容默认不选）", "Include computer name, workgroup and MAC (off by default)")).FontSize(bodySize).MinHeight(rowH)
		})
		if a.Transfer.ExportErr != "" {
			note(c, a.Transfer.ExportErr)
		}
		if a.Transfer.ExportMsg != "" {
			hint(c, a.Transfer.ExportMsg)
		}
		actionRow(c, func() {
			primaryButton(c, tr("transfer.export"), 156, func() { a.transferExport() })
			nsHelp(c, tr("transfer.export"), nsLabel(
				"备份校验通过后才替换目标文件。",
				"The target file is replaced only after the backup verifies."))
		})
	})
}

func (a *App) transferImportPanel(c *ui.Context) {
	nsSection(c, "down", tr("transfer.import.title"), nsLabel(
		"先校验格式、版本、大小、条数、字段与 SHA-256 内容摘要；其他备份分区只在文档中归档，不导入、不改动当前设置/环境/DHCP 历史/子网记录。",
		"Validates format, version, size, counts, fields and the SHA-256 digest first; other backup sections are only archived in the document and are not imported or applied to settings, environments, DHCP history or subnet records."), func() {
		if a.Transfer.ImportApplied && strings.TrimSpace(a.Transfer.ImportPath) == a.Transfer.previewPath {
			pill(c, nsLabel("已导入", "Imported"), colSuccess, colSuccessBg, colSuccessBorder)
		} else {
			pill(c, nsLabel("确认前不写入", "Preview only"), colInfo, colInfoBg, colInfoBorder)
		}
	}, func() {
		toolFormRow(c, tr("transfer.backup_file"), func() {
			textField(c, &a.Transfer.ImportPath, 0).Grow(1).MinWidth(0).Placeholder("选择要预览的本地备份 JSON 文件")
			button(c, tr("transfer.choose_backup"), 156, a.transferChooseImportFile)
		})
		toolField(c, nsLabel("敏感信息：", "Identity:"), func() {
			ui.Checkbox(c, &a.Transfer.IncludeImportIdentity, nsLabel("导入身份字段：计算机名、工作组、MAC（默认不导入）", "Import computer name, workgroup and MAC (off by default)")).FontSize(bodySize).MinHeight(rowH)
		})
		if a.Transfer.ImportErr != "" {
			note(c, a.Transfer.ImportErr)
		}
		hasPreview := a.Transfer.ImportLoaded && a.Transfer.ImportPreview != nil
		stale := hasPreview && (strings.TrimSpace(a.Transfer.ImportPath) != a.Transfer.previewPath ||
			a.Transfer.IncludeImportIdentity != a.Transfer.ImportOptions.IncludeIdentity)
		if stale {
			pill(c, nsLabel("文件或身份选项已更改，请重新预览", "File or identity options changed. Preview again."), colWarn, colWarnBg, colWarnBorder)
		} else if a.Transfer.ImportMsg != "" && strings.TrimSpace(a.Transfer.ImportPath) == a.Transfer.previewPath {
			hint(c, a.Transfer.ImportMsg)
		}
		actionRow(c, func() {
			preview := primaryButton
			if hasPreview && !stale && a.Transfer.ImportErr == "" {
				preview = button
			}
			preview(c, tr("transfer.preview_import"), 156, func() { a.transferPreviewImport() })
			nsHelp(c, tr("transfer.preview_import"), nsLabel(
				"预览不会写入任何文件；进入下方逐项选择与确认。",
				"Preview writes no files; it opens item-by-item choices and confirmation below."))
		})
		if hasPreview && !stale {
			a.transferImportPreviewBody(c, a.Transfer.ImportPreview)
		}
	})
}

func (a *App) transferImportPreviewBody(c *ui.Context, preview *store.ImportPreview) {
	ui.Divider(c)
	summary := store.BackupSummarize(a.Transfer.ImportPayload)
	toolFacts(c, 3,
		toolFact{nsLabel("备份格式", "Format"), fmt.Sprintf("%s v%d", a.Transfer.ImportDoc.Format, a.Transfer.ImportDoc.Version), monoFont},
		toolFact{nsLabel("导出时间", "Exported"), a.Transfer.ImportDoc.ExportedAt.Format("2006-01-02 15:04:05"), monoFont},
		toolFact{nsLabel("方案数量", "Profiles"), fmt.Sprint(summary.Profiles), monoFont},
	)
	hint(c, "其他归档分区（只归档，不导入）："+transferArchivedLabel(preview.ArchivedSections))
	for _, w := range preview.Warnings {
		hint(c, "⚠ "+w)
	}
	// Source adapter GUID mapping for cross-machine rebind.
	sourceGUIDs := a.transferSourceGUIDs()
	if len(sourceGUIDs) > 0 {
		ui.Divider(c)
		ui.Row(c).Gap(unit).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "跨机网卡 GUID 映射").FontSize(bodySize).FontWeight(weightHeading).TextColor(colText)
			nsHelp(c, "跨机网卡 GUID 映射", "为源网卡选择本地网卡。导入后方案的目标网卡名会更新为所选本地网卡。")
		})
		localGUIDs := make([]string, 0, len(a.Transfer.ImportLocal))
		for guid := range a.Transfer.ImportLocal {
			localGUIDs = append(localGUIDs, guid)
		}
		sort.Strings(localGUIDs)
		labelToGUID := map[string]string{"保持原网卡名称": ""}
		choices := []string{"保持原网卡名称"}
		for _, guid := range localGUIDs {
			label := fmt.Sprintf("%s  %s", a.Transfer.ImportLocal[guid], guid)
			choices = append(choices, label)
			labelToGUID[label] = guid
		}
		for _, src := range sourceGUIDs {
			srcKey := model.NormalizeGUID(src)
			mapped := a.Transfer.ImportOptions.GUIDMapping[srcKey]
			currentLabel := "保持原网卡名称"
			if mapped != "" {
				for label, guid := range labelToGUID {
					if guid == mapped {
						currentLabel = label
						break
					}
				}
			}
			ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
				longNameText(c, "源网卡 "+src, monoFont, hintSize, colLabel).Width(280)
				show := currentLabel
				sel := ui.Select(c, &show, choices).Grow(1).Height(rowH - 2).FontSize(hintSize)
				if sel.Changed() {
					a.transferSetGUIDMapping(src, labelToGUID[show])
				}
			})
		}
	}
	ui.Divider(c)
	hint(c, "逐项处理（重名默认跳过，可选择覆盖或改名）：")
	items := preview.Items
	for _, item := range items {
		item := item
		ui.Column(c).Padding(6).Gap(4).Background(colSurfaceSubtle).Border(1, colBorderSoft).Radius(ctrlRadius).Children(func() {
			ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
				title := fmt.Sprintf("%d. %s", item.Index+1, item.SourceName)
				if item.SourceAdapter != "" {
					title += "  → 网卡 " + item.SourceAdapter
				}
				longNameText(c, title, "", bodySize, colText).FontWeight(weightHeading).Grow(1)
				if item.Conflict {
					pill(c, "重名冲突", colDanger, colDangerBg, colDangerBorder)
				} else {
					pill(c, "新方案", colSuccess, colSuccessBg, colSuccessBorder)
				}
				label := transferImportActionLabel(item.Action)
				choices := []string{"导入", "覆盖", "跳过", "改名"}
				sel := ui.Select(c, &label, choices).Width(96).Height(rowH - 2).FontSize(hintSize)
				if sel.Changed() {
					a.transferSetItemAction(item.Index, transferImportActionFromLabel(label))
				}
			})
			if item.Action == store.ImportActionRename {
				name := item.RenameTo
				if opt, ok := a.Transfer.ImportOptions.Items[item.Index]; ok && opt.NewName != "" {
					name = opt.NewName
				}
				ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
					ui.Text(c, tr("transfer.rename_target")).Width(toolLabelWidth()).FontSize(hintSize).TextColor(colLabel).SingleLine()
					in := textField(c, &name, 0).Grow(1).Placeholder("输入不重复的新方案名")
					if in.Changed() {
						a.transferSetItemRename(item.Index, name)
					}
				})
			}
			if item.Conflict {
				hint(c, "与现有方案「"+item.ExistingName+"」重名；当前动作："+transferImportActionLabel(item.Action))
			} else if item.EffectiveName != "" {
				hint(c, "有效目标名称："+item.EffectiveName+"（动作："+transferImportActionLabel(item.Action)+"）")
			}
			if item.ReboundGUID != "" {
				hint(c, "已绑定本地网卡 GUID："+item.ReboundGUID)
			}
			for _, w := range item.Warnings {
				hint(c, "⚠ "+w)
			}
		})
	}
	ui.Divider(c)
	actionRow(c, func() {
		primaryButton(c, tr("transfer.confirm_import"), localeWidth(148, 168), func() { a.transferConfirmImport() }).Disabled(a.Transfer.ImportErr != "")
		nsHelp(c, tr("transfer.confirm_import"), nsLabel(
			"确认时会再次核对当前方案库、GUID 映射与预览是否一致；改写前独占备份并核对原 ip.dat。",
			"Confirmation rechecks the current profile store, GUID mapping and preview; before writing it takes an exclusive backup and verifies the original ip.dat."))
	})
	hint(c, nsLabel(
		"导入只写入方案库 ip.dat 并刷新托盘：不写系统、不应用、不改设置/环境/DHCP 历史/子网记录；失败保留旧文件与草稿。",
		"Import writes only the profile store ip.dat and refreshes the tray: no system changes, nothing applied, settings/environments/DHCP history/subnet records untouched; failures keep the old file and draft."))
}
