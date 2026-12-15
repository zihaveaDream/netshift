package ui

import (
	"fmt"
	"strings"
	"time"

	"netshift/internal/model"
	"netshift/internal/store"
)

// The name-conflict dialog's buttons are 取消, 自动编号 and 覆盖, in that
// order; these are the two that act. 取消, Escape (AlertDismissed) and
// anything else change nothing.
const (
	conflictAutoNumber = 1
	conflictOverwrite  = 2
)

// commitProfiles persists next as the whole profile list and, only once the
// file holds it — Store.Save has read the new file back by then — makes it
// the app's list and refreshes the tray. A write that fails leaves
// a.profiles and the tray as they were and the old file in place; nothing
// is ever written over ip.dat from memory to make up for a failure. While
// the first load runs nothing is written: the list in memory is not the
// file's yet, and saving it would replace the file with a list that lacks
// every profile the load has not read; after Shutdown nothing is written
// either.
func (a *App) commitProfiles(next []model.Profile) error {
	return a.commitProfilesIfRevision(next, nil)
}

func (a *App) commitProfilesIfRevision(next []model.Profile, expected *store.ProfileRevision) error {
	if err := a.LaunchWriteBlocked(); err != nil {
		return err
	}
	if a.isClosed() {
		return fmt.Errorf("程序已退出，未保存")
	}
	if a.isLoading() {
		return fmt.Errorf("数据尚未加载完成，暂不能保存方案")
	}
	model.SortProfiles(next)
	if err := a.store.SaveIfRevision(next, expected); err != nil {
		return err
	}
	a.profiles = next
	a.RefreshTrayMenu()
	return nil
}

// persistEditor runs save, and when it succeeds makes p the editor's saved
// profile — the name, the original name and the rows all follow what the
// file now holds — and reports ok.
func (a *App) persistEditor(p model.Profile, title, ok string, save func() error) {
	if err := save(); err != nil {
		a.setActionStatus("main", title, "✗ "+err.Error())
		return
	}
	if saved := a.profileNamed(p.Name); saved != nil {
		a.loadIntoEditor(*saved)
	}
	a.setActionStatus("main", title, ok)
}

// overwriteRename persists p under its name in place of the entry that name
// already has and drops oldName, the entry being renamed: the user chose
// 覆盖 for an in-place rename that collided. p keeps oldName's usage count.
func (a *App) overwriteRename(p model.Profile, oldName string) error {
	p.Name, p.Location = strings.TrimSpace(p.Name), strings.TrimSpace(p.Location)
	if err := p.Validate(); err != nil {
		return err
	}
	if oldName == "" || oldName == p.Name {
		return a.saveProfileModel(p, oldName, false)
	}
	p.UpdatedAt = time.Now()
	if previous := a.profileNamed(oldName); previous != nil {
		p.Usage = previous.Usage
	}
	next := make([]model.Profile, 0, len(a.profiles))
	replaced := false
	for _, q := range a.profiles {
		switch q.Name {
		case oldName:
			// The renamed entry gives way to p.
		case p.Name:
			next = append(next, p)
			replaced = true
		default:
			next = append(next, q)
		}
	}
	if !replaced {
		next = append(next, p)
	}
	if err := a.commitProfiles(next); err != nil {
		return err
	}
	a.profileOverwrittenByRename(oldName, p.Name)
	return nil
}

// confirmDeleteProfile removes the profile the confirmation named and, when
// the editor was editing that saved profile, clears the editor; a failed
// write leaves both alone.
func (a *App) confirmDeleteProfile(name string) {
	title := nsLabel("删除方案", "Delete profile")
	if err := a.deleteProfile(name); err != nil {
		a.setActionStatus("main", title, "✗ "+err.Error())
		return
	}
	if a.Pre.EditingOld == name {
		a.Pre.Name, a.Pre.EditingOld, a.Pre.Location = "", "", ""
		a.Pre.Selected = -1
		a.Pre.Draft = model.Profile{}
		a.Pre.IPs, a.Pre.GWs, a.Pre.DNS = nil, nil, nil
		a.Pre.Edit = Form{}
	}
	a.setActionStatus("main", title, "✓ 已删除方案 "+name)
}

// resolveSaveConflict carries out the conflict dialog's answer for the save
// it holds: 自动编号 saves under the next free name, 覆盖 replaces the entry
// in the way (and drops the one renamed over it), 取消 and Escape keep
// everything as it was. For an in-place save the entry being saved moves to
// the new name — it is a rename, not a second profile — and the status says
// so, matching what the dialog offered.
func (a *App) resolveSaveConflict(choice int) {
	pending := a.Pre.Pending
	a.Pre.Pending = nil
	if pending == nil {
		return
	}
	p, oldName, asNew := pending.profile, pending.oldName, pending.asNew
	rename := oldName != "" && oldName != p.Name
	title := nsLabel("保存方案", "Save profile")
	if asNew {
		title = nsLabel("另存为新方案", "Save as new profile")
	}
	switch choice {
	case conflictAutoNumber:
		taken := p.Name
		p.Name = a.uniqueProfileName(p.Name)
		ok := "✓ 已另存为方案 " + p.Name
		switch {
		case rename:
			ok = "✓ 已将方案 " + oldName + " 改名为 " + p.Name + "，保留已有的 " + taken
		case !asNew:
			ok = "✓ 已保存方案修改 " + p.Name
		}
		a.persistEditor(p, title, ok, func() error { return a.saveProfileModel(p, oldName, asNew) })
	case conflictOverwrite:
		if rename {
			a.persistEditor(p, title, "✓ 已将方案 "+oldName+" 改名为 "+p.Name+"，并替换已有的 "+p.Name,
				func() error { return a.overwriteRename(p, oldName) })
			return
		}
		a.persistEditor(p, title, "✓ 已覆盖方案 "+p.Name, func() error { return a.saveProfileModel(p, oldName, asNew) })
	}
}

// conflictMessage is the text of the name-conflict dialog for the save it
// holds, naming the entry in the way and saying what each choice does — for
// an in-place save, that the entry being saved is the one renamed, so 自动
// 编号 keeps the other profile and renames this one to the next free name.
func (a *App) conflictMessage(pending *presetSave) string {
	p := pending.profile
	if pending.oldName != "" && pending.oldName != p.Name {
		return fmt.Sprintf("将方案「%s」改名为「%s」，但已有名为「%s」的方案。\n\n覆盖：「%s」改名为「%s」并替换已有的「%s」。\n自动编号：「%s」改名为「%s」，保留已有的「%s」。\n取消：不做任何修改。",
			pending.oldName, p.Name, p.Name, pending.oldName, p.Name, p.Name,
			pending.oldName, a.uniqueProfileName(p.Name), p.Name)
	}
	return fmt.Sprintf("已有名为「%s」的方案。\n\n覆盖：用当前内容替换已有的「%s」。\n自动编号：另存为「%s」，保留已有的「%s」。\n取消：不做任何修改。",
		p.Name, p.Name, a.uniqueProfileName(p.Name), p.Name)
}
