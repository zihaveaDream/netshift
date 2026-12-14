package ui

import (
	"fmt"
	"strings"
	"time"

	"netshift/internal/model"
)

// The name-conflict dialog's buttons are 取消, 自动编号 and 覆盖, in that
// order; these are the two that act. 取消, Escape (AlertDismissed) and
// anything else change nothing.
const (
	conflictAutoNumber = 1
	conflictOverwrite  = 2
)

// commitProfiles persists next as the whole profile list and, only once the
// file holds it, makes it the app's list and refreshes the tray. A write that
// fails leaves a.profiles and the tray as they were and the old file in
// place; a file that does not read back as next is put back to the old list
// before the error is returned, so memory, disk and tray stay one state.
func (a *App) commitProfiles(next []model.Profile) error {
	model.SortProfiles(next)
	if err := a.store.Save(next); err != nil {
		return err
	}
	if err := a.verifyStoredProfiles(next); err != nil {
		if restore := a.store.Save(a.profiles); restore != nil {
			return fmt.Errorf("%v；恢复原文件也失败：%v", err, restore)
		}
		return err
	}
	a.profiles = next
	a.RefreshTrayMenu()
	return nil
}

// verifyStoredProfiles reloads ip.dat and checks it holds exactly the names
// of next, each as often.
func (a *App) verifyStoredProfiles(next []model.Profile) error {
	loaded, err := a.store.Load()
	if err != nil {
		return fmt.Errorf("写入后回读失败：%w", err)
	}
	count := make(map[string]int, len(next))
	for _, p := range next {
		count[p.Name]++
	}
	for _, p := range loaded {
		if count[p.Name]--; count[p.Name] < 0 {
			return fmt.Errorf("写入后回读不一致：文件多出方案「%s」", p.Name)
		}
	}
	for name, n := range count {
		if n > 0 {
			return fmt.Errorf("写入后回读不一致：文件缺少方案「%s」", name)
		}
	}
	return nil
}

// persistEditor runs save, and when it succeeds makes p the editor's saved
// profile — the name, the original name and the rows all follow what the
// file now holds — and reports ok.
func (a *App) persistEditor(p model.Profile, ok string, save func() error) {
	if err := save(); err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	if saved := a.profileNamed(p.Name); saved != nil {
		a.loadIntoEditor(*saved)
	}
	a.setStatus(ok)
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
	return a.commitProfiles(next)
}

// confirmDeleteProfile removes the profile the confirmation named and, when
// the editor held it, clears the editor; a failed write leaves both alone.
func (a *App) confirmDeleteProfile(name string) {
	if err := a.deleteProfile(name); err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	if a.Pre.EditingOld == name || (a.Pre.EditingOld == "" && strings.TrimSpace(a.Pre.Name) == name) {
		a.Pre.Name, a.Pre.EditingOld, a.Pre.Location = "", "", ""
		a.Pre.Selected = -1
		a.Pre.Draft = model.Profile{}
		a.Pre.IPs, a.Pre.GWs, a.Pre.DNS = nil, nil, nil
		a.Pre.Edit = Form{}
	}
	a.setStatus("✓ 已删除方案 " + name)
}

// resolveSaveConflict carries out the conflict dialog's answer for the save
// it holds: 自动编号 saves under the next free name, 覆盖 replaces the entry
// in the way (and drops the one renamed over it), 取消 and Escape keep
// everything as it was.
func (a *App) resolveSaveConflict(choice int) {
	pending := a.Pre.Pending
	a.Pre.Pending = nil
	if pending == nil {
		return
	}
	p, oldName, asNew := pending.profile, pending.oldName, pending.asNew
	saved := "✓ 已保存方案修改 "
	if asNew {
		saved = "✓ 已另存为方案 "
	}
	switch choice {
	case conflictAutoNumber:
		p.Name = a.uniqueProfileName(p.Name)
		a.persistEditor(p, saved+p.Name, func() error { return a.saveProfileModel(p, oldName, asNew) })
	case conflictOverwrite:
		if oldName != "" && oldName != p.Name {
			a.persistEditor(p, "✓ 已将方案 "+oldName+" 改名为 "+p.Name+"，并覆盖原有的 "+p.Name,
				func() error { return a.overwriteRename(p, oldName) })
			return
		}
		a.persistEditor(p, "✓ 已覆盖方案 "+p.Name, func() error { return a.saveProfileModel(p, oldName, asNew) })
	}
}

// conflictMessage is the text of the name-conflict dialog for the save it
// holds, naming both the entry in the way and what each choice does.
func (a *App) conflictMessage(pending *presetSave) string {
	p := pending.profile
	head := fmt.Sprintf("已有名为「%s」的方案。", p.Name)
	if pending.oldName != "" && pending.oldName != p.Name {
		head = fmt.Sprintf("将方案「%s」改名为「%s」，但已有名为「%s」的方案。", pending.oldName, p.Name, p.Name)
	}
	return head + fmt.Sprintf("\n\n覆盖：用当前内容替换已有的「%s」。\n自动编号：另存为「%s」，保留已有的「%s」。\n取消：不做任何修改。",
		p.Name, a.uniqueProfileName(p.Name), p.Name)
}
