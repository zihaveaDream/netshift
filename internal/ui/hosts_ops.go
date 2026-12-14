package ui

import (
	"errors"
	"fmt"
	"strings"

	"netshift/internal/netcfg"
	"netshift/internal/sysnet"
)

// Injectable boundaries for the Hosts page: production uses the system hosts
// path, LoadHosts and netcfg.FlushDNS; tests replace them with temporary
// samples and a fake flush so no real Hosts, permission or DNS cache is
// touched.
var (
	hostsDefaultPath = func() string { return sysnet.DefaultHostsPath() }
	hostsLoadFile    = func(path string) (*sysnet.HostFile, error) { return sysnet.LoadHosts(path) }
	hostsFlushDNS    = func() (string, error) { return netcfg.FlushDNS() }
	// hostsSaveFunc and hostsRestoreFunc are operation boundaries; tests
	// inject failures without touching a real hosts file.
	hostsSaveFunc    = func(hf *sysnet.HostFile) error { return hf.Save() }
	hostsRestoreFunc = func(path string, b sysnet.HostsBackup, targetFP, backupFP sysnet.HostsFingerprint) error {
		return sysnet.RestoreHostsBackupChecked(path, b, targetFP, backupFP)
	}
)

func (a *App) hostsPath() string {
	if a.SysNet.Hosts != nil && strings.TrimSpace(a.SysNet.Hosts.Path) != "" {
		return a.SysNet.Hosts.Path
	}
	return hostsDefaultPath()
}

func (a *App) hostsDirty() bool {
	return a.SysNet.Hosts != nil && a.SysNet.Hosts.Dirty()
}

// loadHostsOnly is the Hosts-specific loader used by the Hosts refresh footer
// and by loadSysNet. It never touches the proxy draft. A dirty hosts draft is
// kept (and an external change is reported) unless force is set.
func (a *App) loadHostsOnly(force bool) (string, bool) {
	path := a.hostsPath()
	hf, err := hostsLoadFile(path)
	if err != nil {
		msg := "读取 hosts 文件失败：" + err.Error()
		a.SysNet.HostsErr = msg
		if a.SysNet.Hosts != nil && a.SysNet.Hosts.Dirty() {
			return "读取 hosts 失败，已保留未保存草稿：" + err.Error(), false
		}
		return msg, false
	}
	if existing := a.SysNet.Hosts; existing != nil && !force && existing.Dirty() {
		changed := existing.ExternalChanged()
		a.SysNet.HostsExternal = changed
		if changed {
			a.SysNet.HostsErr = "磁盘上的 hosts 已被外部修改；当前有未保存修改，已保留草稿，未覆盖。"
			return "已保留 hosts 草稿（检测到外部修改），未重新加载", false
		}
		a.SysNet.HostsErr = ""
		return "已保留未保存的 hosts 草稿，未重新加载", false
	}
	a.SysNet.Hosts = hf
	a.SysNet.HostsErr = ""
	a.SysNet.HostsSaveErr = ""
	a.SysNet.HostsFlushErr = ""
	a.SysNet.HostsNotice = ""
	a.SysNet.HostsExternal = false
	a.refreshHostsBackups(path)
	return "已重新读取 hosts 文件", true
}

// refreshHostsAction is the Hosts footer's 重新读取: it calls only the Hosts
// loader, so the proxy tab's unsubmitted edits are untouched.
func (a *App) refreshHostsAction() {
	if a.busyNow() || a.SysNet.HostsRestoreConfirm {
		return
	}
	msg, ok := a.loadHostsOnly(false)
	switch {
	case ok:
		a.setStatus("✓ " + msg)
	case strings.Contains(msg, "保留"):
		a.setStatus("⚠ " + msg)
	default:
		a.setStatus("✗ " + msg)
	}
}

// discardHostsDraftAndReload explicitly abandons the draft and reads the file.
func (a *App) discardHostsDraftAndReload() {
	if a.busyNow() || a.SysNet.HostsRestoreConfirm {
		return
	}
	msg, ok := a.loadHostsOnly(true)
	if ok {
		a.setStatus("✓ 已放弃草稿并重新读取 hosts 文件")
		return
	}
	a.setStatus("✗ " + msg)
}

func (a *App) refreshHostsBackups(path string) {
	backups, err := sysnet.ListHostsBackups(path)
	if err != nil {
		a.SysNet.HostsBackupErr = err.Error()
		return
	}
	a.SysNet.HostsBackupErr = ""
	a.SysNet.HostsBackups = backups
	options := hostsBackupLabels(backups)
	if len(options) == 0 {
		a.SysNet.HostsBackupChoice = ""
		return
	}
	valid := false
	for _, opt := range options {
		if opt == a.SysNet.HostsBackupChoice {
			valid = true
			break
		}
	}
	if !valid {
		a.SysNet.HostsBackupChoice = options[0]
	}
}

func hostsBackupLabel(b sysnet.HostsBackup) string {
	return fmt.Sprintf("v%d · %s · %s", b.Version, b.ModTime.Format("2006-01-02 15:04:05"), byteSizeText(b.Size))
}

func hostsBackupLabels(backups []sysnet.HostsBackup) []string {
	out := make([]string, len(backups))
	for i, b := range backups {
		out[i] = hostsBackupLabel(b)
	}
	return out
}

func (a *App) selectedHostsBackup() (sysnet.HostsBackup, bool) {
	for _, b := range a.SysNet.HostsBackups {
		if hostsBackupLabel(b) == a.SysNet.HostsBackupChoice {
			return b, true
		}
	}
	if len(a.SysNet.HostsBackups) > 0 {
		return a.SysNet.HostsBackups[0], true
	}
	return sysnet.HostsBackup{}, false
}

func (a *App) requestRestoreSelectedHostsBackup() {
	b, ok := a.selectedHostsBackup()
	if !ok {
		a.setStatus("✗ 没有可恢复的 hosts 备份")
		return
	}
	path := a.hostsPath()
	backupFP, err := sysnet.CheckHostsBackup(path, b)
	if err != nil {
		a.SysNet.HostsErr = "所选备份无效：" + err.Error()
		a.setStatus("✗ 所选 hosts 备份不是该路径对应的常规版本文件：" + err.Error())
		return
	}
	targetFP, err := sysnet.FingerprintHostsFile(path)
	if err != nil {
		a.SysNet.HostsErr = "读取当前 hosts 指纹失败：" + err.Error()
		a.setStatus("✗ 无法冻结当前 hosts 内容指纹，未打开恢复确认：" + err.Error())
		return
	}
	a.SysNet.HostsPendingRestore = b
	a.SysNet.HostsPendingRestoreTarget = targetFP
	a.SysNet.HostsPendingRestoreBackup = backupFP
	a.SysNet.HostsRestoreConfirm = true
	a.setStatus(fmt.Sprintf("已选择 hosts 备份 v%d 并冻结当前文件与备份指纹，确认后才会恢复", b.Version))
}

func (a *App) restoreHostsBackup(b sysnet.HostsBackup) {
	if !a.permitWrite(true) {
		return
	}
	path := a.hostsPath()
	targetFP := a.SysNet.HostsPendingRestoreTarget
	backupFP := a.SysNet.HostsPendingRestoreBackup
	a.SysNet.HostsRestoreConfirm = false
	a.SysNet.HostsPendingRestore = sysnet.HostsBackup{}
	a.SysNet.HostsPendingRestoreTarget = sysnet.HostsFingerprint{}
	a.SysNet.HostsPendingRestoreBackup = sysnet.HostsFingerprint{}
	if err := hostsRestoreFunc(path, b, targetFP, backupFP); err != nil {
		a.SysNet.HostsErr = "恢复 hosts 备份失败：" + err.Error()
		switch {
		case errors.Is(err, sysnet.ErrHostsPublishedVerify):
			a.setStatus("✗ hosts 备份已发布，但发布后回读校验失败，磁盘文件已被替换，草稿保留：" + err.Error())
		case errors.Is(err, sysnet.ErrHostsChanged), errors.Is(err, sysnet.ErrHostsBackupChanged):
			a.setStatus("✗ 恢复 hosts 备份失败，确认后文件或备份发生变化，当前文件未改动，草稿保留：" + err.Error())
		default:
			a.setStatus("✗ 恢复 hosts 备份失败，当前文件未改动：" + err.Error())
		}
		return
	}
	// The restore was published; reload the restored file and report the DNS
	// cache refresh as an independent result.
	_, flushErr := hostsFlushDNS()
	_, loadOK := a.loadHostsOnly(true)
	if flushErr != nil {
		a.SysNet.HostsFlushErr = flushErr.Error()
	} else {
		a.SysNet.HostsFlushErr = ""
	}
	if !loadOK {
		msg := fmt.Sprintf("hosts 备份 v%d 已恢复，但重新读取失败", b.Version)
		if flushErr != nil {
			msg += "；且刷新 DNS 缓存失败：" + flushErr.Error()
		}
		a.setStatus("⚠ " + msg)
		return
	}
	if flushErr != nil {
		a.setStatus(fmt.Sprintf("⚠ hosts 备份已恢复（v%d），但刷新 DNS 缓存失败：%s", b.Version, flushErr.Error()))
		return
	}
	a.setStatus(fmt.Sprintf("✓ 已恢复 hosts 备份 v%d（恢复前已备份当前文件；已刷新 DNS 缓存）", b.Version))
}

type hostsSaveOutcome struct {
	saveErr   error
	flushErr  error
	reloaded  *sysnet.HostFile
	saved     *sysnet.HostFile
	reloadErr error
}

// saveHostsAction validates/saves through HostFile.Save (external change
// check, verified exclusive versioned backup, atomic write with read-back and
// permission preservation), then runs the DNS cache flush as an independent
// step. The background save works on a deep clone of the draft; if the user
// edits the live draft while it runs, the late result keeps the newer draft
// and only advances its saved baseline. A save failure keeps both the source
// file and the draft; a post-publish read-back failure is reported as such
// (the target was already replaced), never as an untouched source.
func (a *App) saveHostsAction() {
	if !a.permitWrite(true) {
		return
	}
	if a.busyNow() || a.SysNet.HostsRestoreConfirm {
		return
	}
	if a.SysNet.Hosts == nil {
		a.setStatus("✗ 未加载 hosts 文件")
		return
	}
	uiHF := a.SysNet.Hosts
	snapshot := uiHF.Clone()
	apply := func(out hostsSaveOutcome) {
		a.SysNet.HostsSaveErr = ""
		a.SysNet.HostsFlushErr = ""
		a.SysNet.HostsNotice = ""
		if out.saveErr != nil {
			a.SysNet.HostsSaveErr = out.saveErr.Error()
			switch {
			case errors.Is(out.saveErr, sysnet.ErrHostsPublishedVerify):
				a.SysNet.HostsErr = out.saveErr.Error()
				a.setStatus("✗ hosts 文件已发布，但发布后回读校验失败，磁盘文件已更新，草稿已保留：" + out.saveErr.Error())
			case errors.Is(out.saveErr, sysnet.ErrHostsChanged):
				a.SysNet.HostsExternal = true
				a.SysNet.HostsErr = out.saveErr.Error()
				a.setStatus("✗ 保存 hosts 失败，原文件与草稿已保留：" + out.saveErr.Error())
			default:
				a.SysNet.HostsErr = out.saveErr.Error()
				a.setStatus("✗ 保存 hosts 失败，原文件与草稿已保留：" + out.saveErr.Error())
			}
			return
		}
		cur := a.SysNet.Hosts
		keptNewDraft := false
		switch {
		case cur == nil || cur != uiHF:
			a.SysNet.HostsNotice = "后台保存完成，但界面已切换到新的 Hosts 状态，未覆盖当前草稿"
		case cur.SameDraft(snapshot):
			if out.reloaded != nil {
				a.SysNet.Hosts = out.reloaded
				a.SysNet.HostsErr = ""
				a.SysNet.HostsExternal = false
			} else if out.saved != nil {
				a.SysNet.Hosts = out.saved
				a.SysNet.HostsExternal = false
			}
		default:
			// Newer edits arrived while the background save ran: keep them
			// and move only the external-change baseline to the saved file.
			if !cur.RebaseDraft(snapshot, out.saved) {
				a.SysNet.HostsExternal = true
				a.SysNet.HostsErr = "文件已保存，无法自动合并保存期间的草稿，请核对后重新读取"
				a.setStatus("⚠ " + a.SysNet.HostsErr)
				return
			}
			a.SysNet.HostsExternal = false
			a.SysNet.HostsErr = ""
			a.SysNet.HostsNotice = "保存期间检测到新的草稿修改，已保留新草稿（磁盘已保存提交时的快照）"
			keptNewDraft = true
		}
		if !keptNewDraft && out.reloadErr != nil {
			a.SysNet.HostsNotice = "hosts 已保存，但重新读取核对失败：" + out.reloadErr.Error()
		}
		a.refreshHostsBackups(a.hostsPath())
		if out.flushErr != nil {
			a.SysNet.HostsFlushErr = out.flushErr.Error()
			msg := "⚠ hosts 已保存，但刷新 DNS 缓存失败：" + out.flushErr.Error()
			if keptNewDraft {
				msg += "；保存期间的新草稿已保留"
			}
			a.setStatus(msg)
			return
		}
		if keptNewDraft {
			a.setStatus("✓ hosts 已保存并已刷新 DNS 解析缓存；保存期间的新草稿已保留（磁盘为提交时快照）")
			return
		}
		if out.reloadErr != nil {
			a.setStatus("⚠ " + a.SysNet.HostsNotice)
			return
		}
		a.setStatus("✓ hosts 已保存并已刷新 DNS 解析缓存")
	}
	run := func() hostsSaveOutcome {
		var out hostsSaveOutcome
		// Save 会用已发布的行号替换接收者；保留提交时的行号供 UI 合并。
		saved := snapshot.Clone()
		if err := hostsSaveFunc(saved); err != nil {
			out.saveErr = err
			return out
		}
		out.saved = saved
		if _, err := hostsFlushDNS(); err != nil {
			out.flushErr = err
		}
		reloaded, err := hostsLoadFile(snapshot.Path)
		if err != nil {
			out.reloadErr = err
		} else {
			out.reloaded = reloaded
		}
		return out
	}
	if a.main == nil {
		apply(run())
		return
	}
	a.async("正在保存 hosts 并刷新 DNS 缓存…", func() (string, error) {
		out := run()
		a.post(func() { apply(out) })
		return "", nil
	})
}

func hostsDuplicateText(dups []sysnet.HostDuplicate) string {
	parts := make([]string, 0, len(dups))
	for _, d := range dups {
		parts = append(parts, fmt.Sprintf("%s（%d 条映射，启用 %d）", d.Domain, len(d.Indices), d.Enabled))
	}
	return "重复域名提示：" + strings.Join(parts, "；")
}

func hostsDiffText(d sysnet.HostDiff) string {
	switch d.Kind {
	case sysnet.DiffAdded:
		return fmt.Sprintf("[%s] + %s", d.Kind.String(), d.After)
	case sysnet.DiffRemoved:
		return fmt.Sprintf("[%s] - %s", d.Kind.String(), d.Before)
	default:
		return fmt.Sprintf("[%s] %s → %s", d.Kind.String(), d.Before, d.After)
	}
}
