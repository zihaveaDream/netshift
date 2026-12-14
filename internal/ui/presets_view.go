package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
)

// filteredProfiles returns the profiles the presets list shows: the search
// matches the name, location, adapter, computer, every IP, mask, gateway and
// DNS server and the note/colour tag; the type filter narrows by address mode
// or duplicate configuration; favourite and pinned switches narrow further.
// The result is ordered by the stored sort mode.
func (a *App) filteredProfiles() []model.Profile {
	a.ensureProfilePrefs()
	q := strings.ToLower(strings.TrimSpace(a.Pre.Query))
	filter := strings.TrimSpace(a.Pre.TypeFilter)
	adapterFilter := strings.TrimSpace(a.Pre.RecSources.AdapterTypeFilter)
	var dups map[string][]string
	if filter == "重复配置" {
		dups = duplicateProfiles(a.profiles)
	}
	var adapterTypes map[string]string
	needAdapterFilter := adapterFilter != "" && adapterFilter != profileAdapterTypeAll
	if needAdapterFilter {
		adapterTypes = a.profileAdapterTypes()
	}
	// 搜索结果通常只占列表的一小部分，避免为每个按键预分配整份方案库。
	var out []model.Profile
	if q == "" && !needAdapterFilter && !a.Pre.OnlyFavorites && !a.Pre.OnlyPinned && (filter == "" || filter == "全部类型") {
		out = append(out, a.profiles...)
		sortProfilesForDisplay(out, a.Pre.Prefs)
		return out
	}
	for _, p := range a.profiles {
		if !a.profileMatchesSearch(p, q) {
			continue
		}
		if !a.profileMatchesType(p, filter, dups) {
			continue
		}
		if needAdapterFilter && !profileMatchesAdapterType(adapterTypes[p.Name], adapterFilter) {
			continue
		}
		pref := a.Pre.Prefs.Pref(p.Name)
		if a.Pre.OnlyFavorites && !pref.Favorite {
			continue
		}
		if a.Pre.OnlyPinned && !pref.Pinned {
			continue
		}
		out = append(out, p)
	}
	sortProfilesForDisplay(out, a.Pre.Prefs)
	return out
}

// loadIntoEditor puts a profile into the presets editor: a clone as the
// draft, every entry as a row, and the basic form showing the first ones.
// The draft keeps the profile's adapter, so saving an edit targets the
// adapter it was saved for, not the one the main window has selected.
func (a *App) loadIntoEditor(p model.Profile) {
	a.Pre.Name = p.Name
	a.Pre.EditingOld = p.Name
	a.Pre.Location = p.Location
	a.Pre.Draft = p.Clone()
	// A profile that carries no metric setting shows as 不改, the choice that
	// applies nothing, so the radios always have a selection.
	if !a.Pre.Draft.InterfaceMetric.Mode.IsKnown() {
		a.Pre.Draft.InterfaceMetric.Mode = model.ModeKeep
	}
	a.Pre.MetricValue = ""
	if a.Pre.Draft.InterfaceMetric.Mode == model.ModeManual {
		a.Pre.MetricValue = strconv.Itoa(a.Pre.Draft.InterfaceMetric.Value)
	}
	a.Pre.IPs, a.Pre.GWs, a.Pre.DNS = profileRows(p)
	a.Pre.Edit = Form{}
	a.Pre.Edit.LoadFrom(p)
	a.loadEditorPrefs(p.Name)
}

// PresetsView draws the presets window: saved profiles on the left, editor on
// the right, dedicated action bar and status bar at the bottom.
func (a *App) PresetsView(c *ui.Context) {
	useTheme(c)
	a.localeEnsureLoaded()
	a.ensureProfilePrefs()
	a.ensureRecommendations()
	if a.Pre.TypeFilter == "" {
		a.Pre.TypeFilter = "全部类型"
	}
	if a.Pre.RecSources.AdapterTypeFilter == "" {
		a.Pre.RecSources.AdapterTypeFilter = profileAdapterTypeAll
	}
	if a.Pre.SortLabel == "" {
		a.Pre.SortLabel = profileSortLabel(a.Pre.Prefs.SortMode)
	}
	list := a.filteredProfiles()
	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		ui.Row(c).Grow(1).Padding(windowPad).Gap(colGap).AlignItems(ui.Stretch).Children(func() {
			a.presetsListPanel(c, list)
			a.presetsEditorPanel(c)
		})
		footerBar(c, func() {
			button(c, tr("presets.reload"), 122, a.reloadProfiles).Disabled(a.busyNow())
			button(c, tr("presets.load_main"), 122, a.loadEditorIntoMain).Disabled(a.busyNow())
			dangerButton(c, tr("presets.delete"), 122, a.deleteCurrentProfile).Disabled(a.busyNow())
			ui.Spacer(c).Grow(1)
			button(c, tr("presets.save"), 122, func() { a.saveEditor(false) }).Disabled(a.busyNow())
			button(c, tr("presets.save_as"), 122, func() { a.saveEditor(true) }).Disabled(a.busyNow())
			primaryButton(c, tr("presets.apply"), 126, a.applyEditor).Disabled(a.busyNow())
			button(c, tr("common.close"), 70, func() { a.closeWindow("presets") })
		})
		statusBar(c, a.statusText(), a.Version(), a.busyNow())
	})
	if a.Pre.ConfirmDelete {
		a.presetDeleteDialog(c)
	}
	if a.Pre.ConflictOpen {
		a.presetConflictDialog(c)
	}
}

// presetDeleteDialog asks before removing the profile 删除当前方案 named,
// which is the selected profile's original name — not the name in the editor,
// which may be an unsaved rename of another profile.
func (a *App) presetDeleteDialog(c *ui.Context) {
	name := a.Pre.DeleteTarget
	message := fmt.Sprintf("确定删除方案「%s」吗？此操作不可恢复。", name)
	if typed := strings.TrimSpace(a.Pre.Name); a.Pre.EditingOld == name && typed != name {
		message += fmt.Sprintf("\n编辑器中的名称「%s」尚未保存，不受影响。", typed)
	}
	res := ui.AlertDialog(c, &a.Pre.ConfirmDelete, "确认删除方案", message, "取消", "确认删除")
	if res == 1 {
		a.confirmDeleteProfile(name)
	}
	if res != -1 {
		a.Pre.DeleteTarget = ""
	}
}

// presetConflictDialog settles a save whose name another saved profile has:
// overwrite that one, save under the next free number, or change nothing.
func (a *App) presetConflictDialog(c *ui.Context) {
	if a.Pre.Pending == nil {
		a.Pre.ConflictOpen = false
		return
	}
	res := ui.AlertDialog(c, &a.Pre.ConflictOpen, "方案名冲突", a.conflictMessage(a.Pre.Pending), "取消", "自动编号", "覆盖")
	if res != -1 {
		a.resolveSaveConflict(res)
	}
}

// reloadProfiles replaces the saved profiles with what ip.dat holds now and
// refreshes the tray. The editor is not thrown away: a draft that is not
// saved as it stands — a new one, or a selected profile changed since it was
// loaded — stays untouched and the status says so; an unchanged editor
// showing a profile the file still holds switches to the file's new copy;
// one whose profile the file no longer has keeps its content as a new draft.
// A file that does not load leaves the list as it was.
func (a *App) reloadProfiles() {
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能重新加载方案")
		return
	}
	loaded, err := a.store.Load()
	if err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	dirty := a.editorDirty()
	selected := a.Pre.EditingOld
	a.profiles = loaded
	a.RefreshTrayMenu()
	note := ""
	switch {
	case dirty:
		note = "，编辑器中未保存的草稿已保留"
	case selected != "":
		if p := a.profileNamed(selected); p != nil {
			a.loadIntoEditor(*p)
		} else {
			a.Pre.EditingOld = ""
			note = fmt.Sprintf("，方案「%s」已不在文件中，编辑器保留其内容，可另存为新方案", selected)
		}
	}
	a.setStatus(fmt.Sprintf("✓ 已重新加载 %d 个方案%s", len(loaded), note))
}

func (a *App) presetsListPanel(c *ui.Context, list []model.Profile) {
	a.ensureProfilePrefs()
	if a.Pre.TypeFilter == "" {
		a.Pre.TypeFilter = "全部类型"
	}
	if a.Pre.RecSources.AdapterTypeFilter == "" {
		a.Pre.RecSources.AdapterTypeFilter = profileAdapterTypeAll
	}
	if a.Pre.SortLabel == "" {
		a.Pre.SortLabel = profileSortLabel(a.Pre.Prefs.SortMode)
	}
	dups := duplicateProfiles(a.profiles)
	headerRight := func() {
		pill(c, fmt.Sprintf("%d", len(list)), colTextMuted, colSurfaceSubtle, colBorderSoft)
	}
	panelHeader(c, tr("presets.list.title"), 276, headerRight, func() {
		searchField(c, &a.Pre.Query, tr("presets.search"))
		ui.Row(c).Height(24).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Checkbox(c, &a.Pre.OnlyFavorites, tr("presets.only_favorites")).FontSize(hintSize)
			ui.Checkbox(c, &a.Pre.OnlyPinned, tr("presets.only_pinned")).FontSize(hintSize)
		})
		ui.Row(c).Height(24).Gap(4).AlignItems(ui.Center).Children(func() {
			ui.Select(c, &a.Pre.TypeFilter, profileTypeFilters).Width(104).Height(22).FontSize(hintSize)
			ui.Checkbox(c, &a.Pre.GroupByLocation, tr("presets.group_by_location")).FontSize(hintSize)
		})
		ui.Row(c).Height(24).Gap(4).AlignItems(ui.Center).Children(func() {
			ui.Select(c, &a.Pre.RecSources.AdapterTypeFilter, profileAdapterTypeFilters).Width(132).Height(22).FontSize(hintSize)
			hint(c, tr("presets.local_adapter_link"))
		})
		ui.Row(c).Height(24).Gap(4).AlignItems(ui.Center).Children(func() {
			sel := ui.Select(c, &a.Pre.SortLabel, profileSortLabels).Grow(1).Height(22).FontSize(hintSize)
			if sel.Changed() {
				a.applySortLabel()
			}
		})
		if a.Pre.PrefsErr != "" {
			note(c, trf("presets.prefs_error", map[string]string{"error": a.Pre.PrefsErr}))
		}
		if a.Pre.BatchMode {
			ui.Row(c).Height(30).Gap(4).AlignItems(ui.Center).Children(func() {
				textField(c, &a.Pre.BatchLocation, 0).Grow(1).Placeholder(tr("presets.batch_location"))
				quickChip(c, tr("presets.apply_selected"), a.busyNow(), a.applyBatchLocation)
				quickChip(c, tr("presets.cancel_batch"), false, a.toggleBatchMode)
			})
			hint(c, trf("presets.batch_hint", map[string]string{"count": strconv.Itoa(a.batchCheckedCount())}))
		} else {
			ui.Row(c).Height(24).Gap(4).AlignItems(ui.Center).Children(func() {
				favLabel := tr("presets.favorite")
				if a.selectedSavedProfile() != "" && a.profilePref(a.selectedSavedProfile()).Favorite {
					favLabel = tr("presets.unfavorite")
				}
				pinLabel := tr("presets.pin")
				if a.selectedSavedProfile() != "" && a.profilePref(a.selectedSavedProfile()).Pinned {
					pinLabel = tr("presets.unpin")
				}
				quickChip(c, favLabel, a.busyNow(), a.toggleFavoriteSelected)
				quickChip(c, pinLabel, a.busyNow(), a.togglePinnedSelected)
				quickChip(c, tr("presets.copy"), a.busyNow(), a.copySelectedProfile)
			})
			ui.Row(c).Height(24).Gap(4).AlignItems(ui.Center).Children(func() {
				quickChip(c, tr("presets.batch_location_action"), a.busyNow(), a.toggleBatchMode)
				quickChip(c, tr("presets.move_up"), a.busyNow(), func() { a.moveSelectedProfile(-1) })
				quickChip(c, tr("presets.move_down"), a.busyNow(), func() { a.moveSelectedProfile(1) })
			})
		}
		ui.Scroll(c).Grow(1).Children(func() {
			if len(list) == 0 {
				ui.Column(c).PaddingY(16).Gap(4).Children(func() {
					if strings.TrimSpace(a.Pre.Query) != "" || (a.Pre.TypeFilter != "" && a.Pre.TypeFilter != "全部类型") || a.Pre.OnlyFavorites || a.Pre.OnlyPinned || (a.Pre.RecSources.AdapterTypeFilter != "" && a.Pre.RecSources.AdapterTypeFilter != profileAdapterTypeAll) {
						hint(c, tr("presets.empty_filter"))
					} else {
						hint(c, tr("presets.empty"))
					}
				})
				return
			}
			renderRow := func(p model.Profile) {
				selected := a.Pre.EditingOld == p.Name || (a.Pre.EditingOld == "" && a.Pre.Name == p.Name)
				pref := a.Pre.Prefs.Pref(p.Name)
				rowHeight := float32(44)
				if pref.Note != "" || len(dups[p.Name]) > 0 {
					rowHeight = 58
				}
				row := ui.Row(c.Key("preset-" + p.Name)).Height(rowHeight).PaddingX(8).Gap(8).
					AlignItems(ui.Center).Radius(ctrlRadius)
				if selected {
					row = row.Background(colSurfacePressed).Border(1, colInfoBorder)
				} else {
					row = row.Background(colSurfaceSubtle).Border(1, colBorderSoft)
				}
				row.OnClick(func() {
					if a.Pre.BatchMode {
						a.toggleBatchChecked(p.Name)
						return
					}
					a.Pre.Selected = a.profileIndex(p.Name)
					a.loadIntoEditor(p)
					a.setStatus("已选择方案 " + p.Name)
				}).Children(func() {
					if a.Pre.BatchMode {
						marked := a.Pre.Checked[p.Name]
						if marked {
							ui.Text(c, "✓").FontSize(hintSize).TextColor(colAccent).SingleLine()
						} else {
							ui.Text(c, "□").FontSize(hintSize).TextColor(colTextMuted).SingleLine()
						}
					} else if selected {
						ui.Box(c).Size(3, 24).Background(colAccent).Radius(2)
					}
					if pref.ColorTag != "" {
						ui.Box(c).Size(4, rowHeight-12).Background(profileColorUI(pref.ColorTag)).Radius(2)
					}
					// MinWidth(0) lets the column shrink below its text, and the
					// two lines end in an ellipsis instead of running past the
					// row or cutting a character in half on a long Chinese name.
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
							ui.Text(c, p.Name).FontSize(bodySize).FontWeight(weightHeading).TextColor(colText).
								SingleLine().Ellipsis("…").MinWidth(0).Grow(1)
							if pref.Favorite {
								ui.Text(c, tr("presets.favorite_badge")).FontSize(hintSize).TextColor(colWarn).SingleLine()
							}
							if pref.Pinned {
								ui.Text(c, tr("presets.pinned_badge")).FontSize(hintSize).TextColor(colAccent).SingleLine()
							}
						})
						ui.Text(c, profileSubtitle(p)).FontSize(hintSize).TextColor(colTextMuted).
							SingleLine().Ellipsis("…").MinWidth(0)
						if pref.Note != "" {
							ui.Text(c, trf("presets.note_prefix", map[string]string{"note": pref.Note})).FontSize(hintSize).TextColor(colTextMuted).
								SingleLine().Ellipsis("…").MinWidth(0)
						}
						if peers := dups[p.Name]; len(peers) > 0 {
							ui.Text(c, trf("presets.duplicate_prefix", map[string]string{"peers": strings.Join(peers, "、")})).FontSize(hintSize).TextColor(colWarn).
								SingleLine().Ellipsis("…").MinWidth(0)
						}
					})
					if p.Usage > 0 {
						ui.Text(c, fmt.Sprintf("%d次", p.Usage)).FontSize(hintSize).TextColor(colTextMuted).SingleLine()
					}
				})
			}
			ui.Column(c).Gap(3).Children(func() {
				if a.Pre.GroupByLocation {
					for _, g := range groupProfilesByLocation(list) {
						g := g
						collapsed := a.Pre.Prefs.IsCollapsed(g.Key)
						ui.Row(c.Key("preset-group-" + g.Key)).Height(24).PaddingX(6).AlignItems(ui.Center).
							Background(colPanelHeader).Radius(ctrlRadius).
							OnClick(func() { a.toggleLocationCollapsed(g.Key) }).Children(func() {
							ui.Text(c, groupHeading(g, collapsed)).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel).SingleLine()
						})
						if collapsed {
							continue
						}
						for _, p := range g.Profiles {
							renderRow(p)
						}
					}
					return
				}
				for _, p := range list {
					renderRow(p)
				}
			})
		})
	})
}

// profileIndex returns the position of name in a.profiles, or -1.
func (a *App) profileIndex(name string) int {
	for i := range a.profiles {
		if a.profiles[i].Name == name {
			return i
		}
	}
	return -1
}

// profileColorUI maps a colour tag to the palette colour of its list bar.
func profileColorUI(tag string) ui.Color {
	switch model.NormalizeProfileColorTag(tag) {
	case model.ProfileColorRed:
		return colDanger
	case model.ProfileColorOrange, model.ProfileColorYellow:
		return colWarn
	case model.ProfileColorGreen:
		return colSuccess
	case model.ProfileColorBlue:
		return colInfo
	case model.ProfileColorPurple:
		return colAccent
	}
	return colBorder
}

// profileSubtitle is the second line of a profile row: the location, then
// the address or 自动获取, with a placeholder when a static profile has no
// address so the row keeps its height.
func profileSubtitle(p model.Profile) string {
	detail := p.PrimaryIP()
	if p.DHCP {
		detail = "自动获取 (DHCP)"
	} else if detail == "" {
		detail = "未配置 IP"
	}
	if p.Location != "" {
		detail = p.Location + " · " + detail
	}
	return detail
}

func (a *App) presetsEditorPanel(c *ui.Context) {
	// The lists' entry sits in the card's title bar, so it is in view at the
	// window's default size without scrolling; the body below scrolls.
	panelHeader(c, tr("presets.editor.title"), 0, func() {
		button(c, a.presetRecommendToggleLabel(), 88, a.togglePresetRecommendations)
		button(c, a.presetListsToggleLabel(), 112, a.togglePresetLists)
	}, func() {
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).Gap(rowGap).Children(func() {
				if a.Pre.RecOpen {
					a.presetRecommendPanel(c)
				}
				formRow(c, tr("presets.name"), func() {
					textField(c, &a.Pre.Name, 0).Grow(1).Placeholder(tr("presets.name_placeholder"))
				})
				formRow(c, tr("presets.location"), func() {
					textField(c, &a.Pre.Location, 0).Grow(1).Placeholder(tr("presets.location_placeholder"))
					button(c, tr("presets.inherit"), 136, a.inheritFromLocation)
				})
				ui.Divider(c)
				ui.RadioGroup(c, func() {
					ui.Radio(c, &a.Pre.Edit.Mode, formAddressAuto, tr("main.ipv4.auto")).FontSize(bodySize)
					ui.Radio(c, &a.Pre.Edit.Mode, formAddressManual, tr("main.ipv4.manual")).FontSize(bodySize)
					ui.Radio(c, &a.Pre.Edit.Mode, formAddressKeep, tr("main.ipv4.keep")).FontSize(bodySize)
				}).Row().Gap(colGap)
				auto := a.Pre.Edit.Mode != formAddressManual
				// editMono and editText bind a field of the form; onInput runs
				// in the frame the user typed in it, so the row the form shows
				// follows the form as it changes (see pushAddress and the rest).
				editMono := func(label string, value *string, disabled bool, ph string, onInput func()) {
					formRow(c, label, func() {
						in := monoField(c, value, 0).Grow(1).Disabled(disabled).Placeholder(ph)
						if onInput != nil && in.Changed() {
							onInput()
						}
					})
				}
				editText := func(label string, value *string, ph string) {
					formRow(c, label, func() {
						textField(c, value, 0).Grow(1).Placeholder(ph)
					})
				}
				editMono(tr("main.ipv4.ip"), &a.Pre.Edit.IP, auto, "192.168.1.10", a.pushAddress)
				editMono(tr("main.ipv4.mask"), &a.Pre.Edit.Mask, auto, "255.255.255.0", a.pushAddress)
				editMono(tr("main.ipv4.gateway"), &a.Pre.Edit.Gateway, auto, "192.168.1.1", a.pushGateway)
				// The DNS servers are chosen apart from the address, as on the main
				// window: a form that carries no choice shows automatic, which is
				// what the old records meant.
				ui.RadioGroup(c, func() {
					ui.Radio(c, &a.Pre.Edit.DNSMode, model.ModeAuto, tr("main.ipv4.dns_auto")).FontSize(bodySize)
					ui.Radio(c, &a.Pre.Edit.DNSMode, model.ModeManual, tr("main.ipv4.dns_manual")).FontSize(bodySize)
					ui.Radio(c, &a.Pre.Edit.DNSMode, model.ModeKeep, tr("main.ipv4.dns_keep")).FontSize(bodySize)
				}).Row().Gap(colGap)
				dnsOff := a.Pre.Edit.DNSChoice() != model.ModeManual
				editMono(tr("main.ipv4.dns1"), &a.Pre.Edit.DNS1, dnsOff, "192.168.1.1", a.pushDNS)
				editMono(tr("main.ipv4.dns2"), &a.Pre.Edit.DNS2, dnsOff, "8.8.8.8", a.pushDNS)
				ui.Divider(c)
				editText(tr("main.computer.name"), &a.Pre.Edit.Computer, "可选，留空不修改")
				editText(tr("main.computer.workgroup"), &a.Pre.Edit.Workgroup, "可选，留空不修改")
				editMono(tr("main.mac.label"), &a.Pre.Edit.MAC, false, "可选，AA-BB-CC-DD-EE-FF", nil)
				ui.Divider(c)
				// The advanced lists come last, so expanding them moves nothing
				// above and the scroll takes up the extra height; the entry button
				// is in the card's title bar.
				ui.Row(c).Height(rowH).AlignItems(ui.Center).Children(func() {
					ui.Text(c, a.presetCounts()).FontSize(hintSize).TextColor(colTextMuted).
						SingleLine().Ellipsis("…").MinWidth(0).Grow(1)
				})
				if a.Pre.ListsOpen {
					a.presetLists(c)
				}
				ui.Divider(c)
				formRow(c, tr("presets.note"), func() {
					textField(c, &a.Pre.Note, 0).Grow(1).Placeholder(tr("presets.note_placeholder"))
				})
				formRow(c, tr("presets.color"), func() {
					ui.Select(c, &a.Pre.ColorLabel, profileColorLabels).Width(96).Height(rowH - 2).FontSize(bodySize)
					button(c, tr("presets.save_note"), 112, a.saveNoteTagSelected)
				})
			})
		})
	}).Grow(1)
}

// saveCurrent opens the presets window with the main window's whole
// configuration — the form and every extra address, gateway and DNS server of
// the advanced tables — loaded as a new profile.
func (a *App) saveCurrent() {
	a.loadCurrentIntoEditor()
	a.openPresets()
	a.setStatus("确认方案名后点「另存为新方案」")
}

// loadCurrentIntoEditor puts the main window's whole configuration into the
// presets editor as a new profile, under the name profileName suggests. It
// is the loading half of saveCurrent, on its own so it runs without a window.
func (a *App) loadCurrentIntoEditor() {
	a.Pre.Name = a.profileName()
	a.Pre.EditingOld = ""
	a.Pre.Selected = -1
	a.Pre.Draft = a.buildFullProfile(a.Pre.Name, a.Pre.Location)
	if !a.Pre.Draft.InterfaceMetric.Mode.IsKnown() {
		a.Pre.Draft.InterfaceMetric.Mode = model.ModeKeep
	}
	a.Pre.MetricValue = ""
	if a.Pre.Draft.InterfaceMetric.Mode == model.ModeManual {
		a.Pre.MetricValue = strconv.Itoa(a.Pre.Draft.InterfaceMetric.Value)
	}
	a.Pre.IPs, a.Pre.GWs, a.Pre.DNS = profileRows(a.Pre.Draft)
	a.Pre.Edit = a.Form
	a.Pre.Edit.DNSMode = a.Form.DNSChoice()
}

// loadEditorIntoMain copies the editor's whole configuration into the main
// window: the basic form and the advanced tables, every address, gateway and
// DNS server of the draft. The editor keeps its own copy; the two no longer
// share anything.
func (a *App) loadEditorIntoMain() {
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能载入到主界面")
		return
	}
	p, err := a.profileFromEditor()
	if err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	a.Form.LoadFrom(p)
	a.loadAdvancedFromProfile(p)
	a.setStatus("✓ 已载入到主界面，确认后点「应用配置」")
}

// saveEditor persists the editor as a profile: in place of the selected one
// (EditingOld) for 保存方案修改, as a new one for 另存为新方案. A name
// another saved profile already has is the user's call — overwrite it, save
// under the next free number, or cancel — so the save waits in a dialog
// instead of replacing it silently.
func (a *App) saveEditor(asNew bool) {
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能保存方案")
		return
	}
	p, err := a.profileFromEditor()
	if err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	if err := p.Validate(); err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	oldName := ""
	if !asNew {
		oldName = a.Pre.EditingOld
	}
	if other := a.profileNamed(p.Name); other != nil && other.Name != oldName {
		a.Pre.Pending = &presetSave{profile: p, oldName: oldName, asNew: asNew}
		a.Pre.ConflictOpen = true
		return
	}
	saved := "✓ 已保存方案修改 " + p.Name
	if asNew {
		saved = "✓ 已另存为方案 " + p.Name
	}
	a.persistEditor(p, saved, func() error { return a.saveProfileModel(p, oldName, asNew) })
}

// inheritFromLocation fills the editor's mask/gateway/DNS from the most used
// profile of the same location, preserving an IP the user already typed, and
// writes them into the first rows as a save would.
func (a *App) inheritFromLocation() {
	site := strings.TrimSpace(a.Pre.Location)
	if site == "" {
		a.setStatus("✗ 请先填写项目地点")
		return
	}
	var pick *model.Profile
	for i := range a.profiles {
		p := &a.profiles[i]
		if p.Location != site || p.Name == a.Pre.Name {
			continue
		}
		if pick == nil || p.Usage > pick.Usage {
			pick = p
		}
	}
	if pick == nil {
		a.setStatus("✗ 地点「" + site + "」还没有可继承的方案")
		return
	}
	if strings.TrimSpace(a.Pre.Edit.IP) == "" {
		a.Pre.Edit.IP = pick.PrimaryIP()
	}
	a.Pre.Edit.Mask = pick.PrimaryMask()
	a.Pre.Edit.Gateway = pick.PrimaryGateway()
	a.Pre.Edit.DNS1 = pick.PrimaryDNS()
	a.Pre.Edit.DNS2 = pick.SecondaryDNS()
	a.Pre.Edit.Mode = pickMode(pick)
	a.Pre.Edit.DNSMode = pick.EffectiveDNSMode()
	if a.Pre.Edit.Mode == formAddressManual {
		a.pushAddress()
		a.pushGateway()
	}
	a.pushDNS()
	a.setStatus("✓ 已从方案「" + pick.Name + "」继承掩码/网关/DNS，可修改 IP")
}

func pickMode(p *model.Profile) int {
	if p.DHCP {
		return 0
	}
	return 1
}

// deleteCurrentProfile asks to delete the profile selected in the list, by
// its original name (EditingOld). A name typed into the editor is never a
// target: an unsaved draft, whatever it is called, cannot remove a saved
// profile, so with nothing selected the button refuses.
func (a *App) deleteCurrentProfile() {
	target := strings.TrimSpace(a.Pre.EditingOld)
	if target == "" {
		a.setStatus("✗ 请先选择要删除的方案（只能删除列表中选中的已保存方案，不按编辑框中的名称）")
		return
	}
	if a.profileNamed(target) == nil {
		a.setStatus("✗ 方案「" + target + "」已不在保存的方案中，请先重新加载方案")
		return
	}
	a.Pre.DeleteTarget = target
	a.Pre.ConfirmDelete = true
}

// applyEditor applies the editor's configuration, every entry of it, to the
// selected adapter.
func (a *App) applyEditor() {
	p, err := a.profileFromEditor()
	if err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	if err := p.Validate(); err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	a.applyProfile(p)
}
