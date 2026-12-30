package ui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

// keyboardHooks are the test seams for shortcuts that open a separate native
// window. Production leaves them nil and runs the real window openers.
type keyboardHooks struct {
	presets         func()
	snapshotHistory func()
	dhcpHistory     func()
	log             func()
	save            func()
}

// 主窗只有两个 DNS 输入框，快填还会替换其余服务器，撤销时需一起恢复。
type formUndo struct {
	form     Form
	extraDNS []AddressRow
}

func (a *App) undoSnapshot() formUndo {
	var extra []AddressRow
	if len(a.Adv.DNS) > 2 {
		extra = a.Adv.DNS[2:]
	}
	return formUndo{form: a.Form, extraDNS: extra}
}

func (s formUndo) equal(other formUndo) bool {
	return s.form == other.form && slices.Equal(s.extraDNS, other.extraDNS)
}

func (s formUndo) clone() formUndo {
	s.extraDNS = slices.Clone(s.extraDNS)
	return s
}

// keyboardState keeps the main form's undo history and the keyboard focus
// state that shortcuts rely on. The history stores whole Form snapshots so
// Ctrl+Z restores every field of the last edit in one step.
type keyboardState struct {
	undo        []formUndo
	last        formUndo
	initialized bool
	suppress    bool // the next frame's programmatic change starts a new baseline
	hooks       *keyboardHooks
}

// resetFormUndo starts a fresh undo baseline: a programmatic load (adapter
// switch, drawer restore, pasted preview fill or post-write refresh) is not
// an edit the user can undo back across adapters.
func (a *App) resetFormUndo() {
	a.work.ipEditing, a.work.maskEditing = false, false
	a.keys.undo = nil
	a.keys.last = a.undoSnapshot().clone()
	a.keys.initialized = true
	a.keys.suppress = true
}

// recordFormUndoTick runs once per main frame before the shortcuts: a form
// that changed since the last frame (a text field, a radio or a chip) pushes
// the previous form onto the undo stack.
func (a *App) recordFormUndoTick() {
	now := a.undoSnapshot()
	if !a.keys.initialized || a.keys.suppress {
		a.keys.initialized = true
		a.keys.suppress = false
		a.keys.last = now.clone()
		return
	}
	if !now.equal(a.keys.last) {
		a.pushFormUndo(a.keys.last)
		a.keys.last = now.clone()
	}
}

func (a *App) pushFormUndo(f formUndo) {
	const limit = 50
	if n := len(a.keys.undo); n > 0 && a.keys.undo[n-1].equal(f) {
		return
	}
	a.keys.undo = append(a.keys.undo, f)
	if len(a.keys.undo) > limit {
		a.keys.undo = slices.Clone(a.keys.undo[len(a.keys.undo)-limit:])
	}
}

// undoFormEdit restores the previous form snapshot. It returns false when
// there is nothing to undo.
func (a *App) undoFormEdit() bool {
	n := len(a.keys.undo)
	if n == 0 {
		return false
	}
	prev := a.keys.undo[n-1]
	a.keys.undo = a.keys.undo[:n-1]
	a.Form = prev.form
	a.Adv.DNS = append(make([]AddressRow, 2), prev.extraDNS...)
	a.keys.last = prev
	a.keys.suppress = true
	a.syncFormToAdvanced()
	a.setStatus("✓ 已撤销上一步表单修改")
	return true
}

// mainModalOpen reports whether one of the main window's dialogs owns the
// keyboard, so the window shortcuts wait behind it (the modal itself handles
// Escape, Enter and text focus).
func (a *App) mainModalOpen() bool {
	if len(a.fw.dialogs) != 0 || a.Launch.ConfirmElevate {
		return true
	}
	w := &a.work
	if w.SystemOpen || w.AdaptersOpen || w.LiveOpen || w.SwitchOpen || w.DiffOpen || w.ResetOpen || w.KeysOpen || a.restorePreviewOpen() {
		return true
	}
	if a.Pre.ConfirmDelete || a.Pre.ConflictOpen || a.paste.Open || a.ConfirmRestart || a.ConfirmShowVirtual {
		return true
	}
	if a.Apply.Pending != nil && a.Apply.Pending.Open {
		return true
	}
	if a.Snap.ConfirmID != "" || a.Snap.ExitOpen || w.page == pageSnapshots && a.Snap.Selected != "" {
		return true
	}
	return false
}

// shortcutReady applies the same loading/busy validation the visible buttons
// use, so a shortcut never bypasses a disabled control.
func (a *App) shortcutReady(label string, allowBusy bool) bool {
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能执行：" + label)
		return false
	}
	if !allowBusy && a.busyNow() {
		a.setStatus("⚠ 正在执行其他操作，暂不能执行：" + label)
		return false
	}
	return true
}

var shortcutDigits = []ui.Key{
	ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5,
	ui.Key6, ui.Key7, ui.Key8, ui.Key9,
}

// mainShortcuts implements the G1 window shortcuts with focus and dialog
// guards: F5 refresh, Ctrl+S save, Ctrl+O presets, Ctrl+Enter apply/Ctrl+Z
// form undo, Ctrl+F search, Ctrl+H history, Ctrl+D DHCP, Ctrl+L log,
// Ctrl+1..9 pick a common profile, and Escape closes the active dialog.
func (a *App) mainShortcuts(c *ui.Context) {
	if a.mainModalOpen() {
		return
	}
	cmd := ui.Cmd
	if c.Shortcut(cmd, ui.KeyO) && a.shortcutReady("打开方案管理", false) {
		if a.keys.hooks != nil && a.keys.hooks.presets != nil {
			a.keys.hooks.presets()
		} else {
			a.openPresets()
		}
		return
	}
	if c.Shortcut(cmd, ui.KeyH) && a.shortcutReady("打开配置历史", true) {
		if a.keys.hooks != nil && a.keys.hooks.snapshotHistory != nil {
			a.keys.hooks.snapshotHistory()
		} else {
			a.openSnapshotHistory()
		}
		return
	}
	if a.work.page != pageNetwork {
		// 非网络页中不要让 Ctrl+S、Ctrl+Enter 或撤销操作碰到隐藏的配置表单。
		if a.work.page == pageFirewall {
			if c.Shortcut(0, ui.KeyF5) {
				a.fwRefresh()
			}
			if c.Shortcut(cmd, ui.KeyF) {
				a.fw.focusSearch = true
			}
			// Esc 交给当前下拉框、搜索框和来源视图依次处理。
			return
		}
		if c.Shortcut(0, ui.KeyEscape) {
			if a.work.page == pageSnapshots && a.work.toolHistory {
				a.openToolbox()
			} else {
				a.showNetworkPage()
			}
		}
		return
	}
	if c.Shortcut(0, ui.KeyF5) {
		a.refreshData()
	}
	if c.Shortcut(cmd, ui.KeyS) {
		if a.shortcutReady("保存当前配置", false) {
			a.finishAddressInput()
			if a.keys.hooks != nil && a.keys.hooks.save != nil {
				a.keys.hooks.save()
			} else {
				a.saveCurrent()
			}
		}
	}
	if c.Shortcut(cmd, ui.KeyEnter) {
		if a.shortcutReady("应用配置", false) {
			a.finishAddressInput()
			a.applyNow()
		}
	}
	if c.Shortcut(cmd, ui.KeyZ) {
		if !a.undoFormEdit() {
			a.setStatus("⚠ 没有可撤销的表单修改")
		}
	}
	if c.Shortcut(cmd, ui.KeyF) {
		a.work.SearchFocus = true
		a.setStatus("已定位到「常用方案」搜索框，输入关键词筛选；Esc 清除搜索")
	}
	if c.Shortcut(cmd, ui.KeyD) {
		if a.shortcutReady("打开 DHCP 历史", false) {
			if a.keys.hooks != nil && a.keys.hooks.dhcpHistory != nil {
				a.keys.hooks.dhcpHistory()
			} else {
				a.openDHCPHistory()
			}
		}
	}
	if c.Shortcut(cmd, ui.KeyL) {
		if a.shortcutReady("打开操作日志", true) {
			if a.keys.hooks != nil && a.keys.hooks.log != nil {
				a.keys.hooks.log()
			} else {
				a.openLog()
			}
		}
	}
	for i, key := range shortcutDigits {
		if c.Shortcut(cmd, key) {
			a.selectFixedProfile(i + 1)
		}
	}
	if c.Shortcut(0, ui.KeyEscape) {
		if a.work.SearchOpen || strings.TrimSpace(a.work.PresetQuery) != "" {
			a.work.SearchOpen = false
			a.work.PresetQuery = ""
			a.setStatus("已清除常用方案搜索")
		}
	}
}

// selectFixedProfile fills the main form draft with the nth common profile
// (1-based). It never writes to the system.
func (a *App) selectFixedProfile(n int) {
	if !a.shortcutReady(fmt.Sprintf("选择第 %d 个固定方案", n), false) {
		return
	}
	list := a.commonProfiles()
	if n < 1 || n > len(list) {
		a.setStatus(fmt.Sprintf("⚠ 没有第 %d 个固定方案（当前共 %d 个）", n, len(list)))
		return
	}
	a.loadProfileIntoDraft(list[n-1])
	a.setStatus(fmt.Sprintf("✓ 已选择固定方案 %d「%s」填入表单草稿，尚未写入系统", n, list[n-1].Name))
}
