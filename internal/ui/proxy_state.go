package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/sysnet"
)

var proxyScopeLabels = []string{"当前用户 WinINet", "本机 WinHTTP（需管理员）", "两者"}
var proxyScopeKeys = []string{string(sysnet.ProxyScopeUser), string(sysnet.ProxyScopeWinHTTP), string(sysnet.ProxyScopeBoth)}

func proxyScopeKeyOfLabel(label string) string {
	for i, l := range proxyScopeLabels {
		if l == label {
			return proxyScopeKeys[i]
		}
	}
	return string(sysnet.ProxyScopeUser)
}

func proxyScopeLabelOf(scope sysnet.ProxyScope) string {
	key := string(sysnet.NormalizeProxyScope(scope))
	for i, k := range proxyScopeKeys {
		if k == key {
			return proxyScopeLabels[i]
		}
	}
	return proxyScopeLabels[0]
}

func (a *App) proxyService() *sysnet.ProxyService {
	if a.SysNet.ProxyService != nil {
		return a.SysNet.ProxyService
	}
	return sysnet.DefaultProxyService()
}

func proxySnapshotIssue(snap sysnet.ProxySnapshot) string {
	var parts []string
	if !snap.WinINet.OK {
		parts = append(parts, "用户 WinINet 读取失败："+snap.WinINet.Err)
	}
	if !snap.WinHTTP.OK {
		parts = append(parts, "WinHTTP 读取失败："+snap.WinHTTP.Err)
	}
	return strings.Join(parts, "；")
}

// ensureProxyPrefs loads the proxy_preferences namespace (local schemes,
// recent order, original snapshot) once; a read failure keeps defaults and
// reports the error without blocking the page.
func (a *App) ensureProxyPrefs() {
	if a.SysNet.ProxyPrefsLoaded {
		return
	}
	a.SysNet.ProxyPrefsLoaded = true
	if a.store == nil {
		a.SysNet.ProxyPrefsErr = "存储未初始化，无法读取代理方案偏好"
		return
	}
	prefs, err := a.store.LoadProxyPreferences()
	if err != nil {
		a.SysNet.ProxyPrefsErr = err.Error()
		return
	}
	a.SysNet.ProxyPrefs = prefs
	a.SysNet.ProxyPrefsErr = ""
}

// saveProxyPrefs persists next and adopts it only after the atomic settings
// write succeeded. Failure keeps the old in-memory and on-disk preferences.
func (a *App) saveProxyPrefs(next sysnet.ProxyPreferences, okMsg string) bool {
	if !a.permitWrite(false) {
		return false
	}
	if a.isClosed() {
		a.setStatus("✗ 程序已退出，未保存代理偏好")
		return false
	}
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能保存代理偏好")
		return false
	}
	next = next.Clone()
	next.Normalize()
	if a.store == nil {
		a.SysNet.ProxyPrefsErr = "存储未初始化，无法保存代理偏好"
		a.setStatus("✗ 存储未初始化，无法保存代理偏好")
		return false
	}
	if err := a.store.SaveProxyPreferences(next); err != nil {
		a.SysNet.ProxyPrefsErr = err.Error()
		a.setStatus("✗ 代理偏好保存失败：" + err.Error())
		return false
	}
	a.SysNet.ProxyPrefs = next
	a.SysNet.ProxyPrefsLoaded = true
	a.SysNet.ProxyPrefsErr = ""
	if okMsg != "" {
		a.setStatus(okMsg)
	}
	return true
}

func (a *App) syncProxyDraftScope() {
	if a.SysNet.ProxyScopeLabel == "" || !stringInSlice(a.SysNet.ProxyScopeLabel, proxyScopeLabels) {
		label := proxyScopeLabelOf(a.SysNet.Proxy.Scope)
		if label == "" {
			label = proxyScopeLabels[0]
		}
		a.SysNet.ProxyScopeLabel = label
	}
	a.SysNet.Proxy.Scope = sysnet.ProxyScope(proxyScopeKeyOfLabel(a.SysNet.ProxyScopeLabel))
}

func (a *App) proxyDraftConfig() sysnet.ProxyConfig {
	a.syncProxyDraftScope()
	cfg := sysnet.NormalizeConfig(sysnet.ProxyConfig{
		Enabled: a.SysNet.Proxy.Enabled, Server: a.SysNet.Proxy.Server,
		Override: a.SysNet.Proxy.Override, PAC: a.SysNet.Proxy.PAC,
		Scope: sysnet.ProxyScope(proxyScopeKeyOfLabel(a.SysNet.ProxyScopeLabel)),
	})
	cfg.Account = nil
	cfg.WinHTTP = nil
	return cfg
}

func (a *App) updateProxyDraftFromSnapshot(snap sysnet.ProxySnapshot) {
	if snap.WinINet.OK {
		ep := snap.WinINet.Config.Endpoint()
		a.SysNet.Proxy.Enabled, a.SysNet.Proxy.Server = ep.Enabled, ep.Server
		a.SysNet.Proxy.Override, a.SysNet.Proxy.PAC = ep.Override, ep.PAC
	}
	a.syncProxyDraftScope()
}

// loadSysNetProxy reads only the proxy state (both stores and account) and
// local scheme preferences. It never touches the hosts file or its draft; it
// does call the injected proxy service, so rendering never calls it.
func (a *App) loadSysNetProxy() {
	a.ensureProxyPrefs()
	svc := a.proxyService()
	snap := svc.ReadSnapshot()
	a.SysNet.ProxySnapshot = snap
	a.SysNet.ProxySnapshotLoaded = true
	a.SysNet.ProxyLoaded = snap.WinINet.OK
	a.SysNet.ProxyErr = proxySnapshotIssue(snap)
	a.updateProxyDraftFromSnapshot(snap)
}

// proxyPreview computes the read-only preview from the in-memory snapshot
// and draft. It performs no backend read and never writes anything.
func (a *App) proxyPreview() (sysnet.ProxyPreview, bool) {
	if !a.SysNet.ProxySnapshotLoaded {
		return sysnet.ProxyPreview{}, false
	}
	return a.proxyService().Preview(a.proxyDraftConfig(), a.SysNet.ProxySnapshot), true
}

// persistProxyOriginalBeforeWrite is the ApplyConfirmed beforeWrite hook: it
// merges the pre-write snapshot into the account-bound original preferences
// and persists them atomically before any system write. A store failure
// returns an error, so the service aborts without touching the system.
func (a *App) persistProxyOriginalBeforeWrite(snap sysnet.ProxySnapshot, scope sysnet.ProxyScope) error {
	a.ensureProxyPrefs()
	next := a.SysNet.ProxyPrefs.Clone()
	merged, changed, err := sysnet.MergeOriginalBeforeWrite(next.Original, snap, scope)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	next.Original = merged
	if !a.saveProxyPrefs(next, "") {
		if a.SysNet.ProxyPrefsErr != "" {
			return fmt.Errorf("%s", a.SysNet.ProxyPrefsErr)
		}
		return fmt.Errorf("代理偏好保存失败")
	}
	return nil
}

// clearProxyOriginalScopes removes only scopes verified and committed by a
// successful restore report; unverified or failed scopes stay recorded.
func clearProxyOriginalScopes(orig *sysnet.SavedOriginal, rep sysnet.ProxyApplyReport) *sysnet.SavedOriginal {
	if orig == nil || !rep.OK {
		return orig
	}
	clearedUser, clearedMach := false, false
	for _, sr := range rep.Scopes {
		verified := sr.NoChange || (sr.Written && sr.WriteErr == "" && sr.ReadbackOK && sr.Matched && !sr.RolledBack)
		if !verified {
			continue
		}
		switch sysnet.NormalizeProxyScope(sr.Scope) {
		case sysnet.ProxyScopeUser:
			clearedUser = true
		case sysnet.ProxyScopeWinHTTP:
			clearedMach = true
		}
	}
	if !clearedUser && !clearedMach {
		return orig
	}
	remaining := *orig
	scope := sysnet.NormalizeProxyScope(remaining.Scope)
	keepUser := scope.IncludesUser() && !clearedUser
	keepMach := scope.IncludesWinHTTP() && !clearedMach
	if !keepUser && !keepMach {
		return nil
	}
	switch {
	case keepUser && keepMach:
		remaining.Scope = sysnet.ProxyScopeBoth
	case keepMach:
		remaining.Scope = sysnet.ProxyScopeWinHTTP
	default:
		remaining.Scope = sysnet.ProxyScopeUser
	}
	return &remaining
}

// applyProxyReport installs a service report, refreshes the in-memory
// snapshot after an attempted write, manages the account-bound original
// snapshot clearing and scheme recent-use stats. restored=true clears only
// the scopes verified and committed by a successful restore.
func (a *App) applyProxyReport(rep sysnet.ProxyApplyReport, restored bool) {
	a.SysNet.ProxyReport = &rep
	scope := sysnet.NormalizeProxyScope(rep.Target.Scope)
	if rep.Target.Scope != "" {
		a.SysNet.ProxyScopeLabel = proxyScopeLabelOf(scope)
		a.SysNet.Proxy.Scope = scope
	}
	svc := a.proxyService()
	if rep.OK || len(rep.Scopes) > 0 {
		snap := svc.ReadSnapshot()
		a.SysNet.ProxySnapshot = snap
		a.SysNet.ProxySnapshotLoaded = true
		a.SysNet.ProxyLoaded = snap.WinINet.OK
		a.SysNet.ProxyErr = proxySnapshotIssue(snap)
		if restored && rep.OK {
			a.SysNet.Proxy = sysnet.NormalizeConfig(a.SysNet.Proxy)
			a.updateProxyDraftFromSnapshot(snap)
		}
	}
	statusText := rep.Summary()
	if rep.OK {
		a.ensureProxyPrefs()
		prefs := a.SysNet.ProxyPrefs.Clone()
		touched := false
		if restored {
			if prefs.Original != nil {
				prefs.Original = clearProxyOriginalScopes(prefs.Original, rep)
				touched = true
			}
		} else if !rep.NoChange {
			// Success is counted only for a verified real change (not a
			// no-change apply, validation failure or rolled-back failure).
			if name := strings.TrimSpace(a.SysNet.ProxySchemeName); name != "" {
				if prefs.MarkUsed(name, time.Now()) {
					touched = true
				}
			}
		}
		if touched {
			if !a.saveProxyPrefs(prefs, "") {
				statusText += "；但代理偏好未能保存：" + a.SysNet.ProxyPrefsErr
			}
		}
		if restored {
			statusText += "；已恢复原值快照并清除已验证的原值范围"
		}
	}
	a.setStatus(statusText)
}

func (a *App) saveProxyScheme() {
	a.ensureProxyPrefs()
	name := strings.TrimSpace(a.SysNet.ProxySchemeName)
	if name == "" {
		a.setStatus("✗ 请先填写代理方案名称")
		return
	}
	cfg := a.proxyDraftConfig()
	s := sysnet.ProxyScheme{Name: name, Enabled: cfg.Enabled, Server: cfg.Server,
		Override: cfg.Override, PAC: cfg.PAC, Scope: cfg.Scope}
	if err := s.Normalize(); err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	next := a.SysNet.ProxyPrefs.Clone()
	if err := next.Upsert(s, time.Now()); err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	if a.saveProxyPrefs(next, "✓ 已保存代理方案 "+name+"（仅本地配置，未写入系统）") {
		a.SysNet.ProxySchemeName = name
	}
}

func (a *App) loadProxyScheme(name string) {
	a.ensureProxyPrefs()
	s, ok := a.SysNet.ProxyPrefs.Find(name)
	if !ok {
		a.setStatus("✗ 代理方案「" + name + "」不存在")
		return
	}
	a.SysNet.ProxySchemeName = s.Name
	a.SysNet.Proxy.Enabled = s.Enabled
	a.SysNet.Proxy.Server = s.Server
	a.SysNet.Proxy.Override = s.Override
	a.SysNet.Proxy.PAC = s.PAC
	a.SysNet.Proxy.Scope = s.Scope
	a.SysNet.ProxyScopeLabel = proxyScopeLabelOf(s.Scope)
	a.syncProxyDraftScope()
	a.setStatus("已载入代理方案 " + s.Name + "，请先核对预览再保存生效")
}

func (a *App) deleteProxyScheme(name string) {
	a.ensureProxyPrefs()
	next := a.SysNet.ProxyPrefs.Clone()
	if !next.Delete(name) {
		a.setStatus("✗ 代理方案「" + name + "」不存在")
		return
	}
	if a.saveProxyPrefs(next, "✓ 已删除代理方案 "+name) {
		if strings.EqualFold(strings.TrimSpace(a.SysNet.ProxySchemeName), strings.TrimSpace(name)) {
			a.SysNet.ProxySchemeName = ""
		}
	}
}

// captureProxyOriginal stores the current account-bound snapshot as the
// original to restore later. It does not write any system setting.
func (a *App) captureProxyOriginal() {
	a.ensureProxyPrefs()
	if !a.SysNet.ProxySnapshotLoaded {
		a.setStatus("✗ 尚未读取系统代理状态，不能记录原值快照")
		return
	}
	if a.SysNet.ProxyPrefs.Original != nil {
		a.setStatus("✗ 已有原值快照，不覆盖；请先恢复后再记录")
		return
	}
	if !a.SysNet.ProxySnapshot.WinINet.OK && !a.SysNet.ProxySnapshot.WinHTTP.OK {
		a.setStatus("✗ 代理状态读取失败，不能记录原值快照")
		return
	}
	if !a.SysNet.ProxySnapshot.Account.Known {
		a.setStatus("✗ 无法确认当前操作账户，不能记录原值快照")
		return
	}
	scope := a.proxyDraftConfig().Scope
	next := a.SysNet.ProxyPrefs.Clone()
	orig := sysnet.SaveOriginal(a.SysNet.ProxySnapshot, scope)
	next.Original = &orig
	if a.saveProxyPrefs(next, "✓ 已按当前账户记录代理原值快照（"+scope.Label()+"）") {
		a.SysNet.ProxySchemeName = strings.TrimSpace(a.SysNet.ProxySchemeName)
	}
}

// restoreProxyOriginal restores the saved original through the same service
// validation, account and read-back path; another account is rejected.
func (a *App) restoreProxyOriginal() {
	if !a.permitWrite(false) {
		return
	}
	a.ensureProxyPrefs()
	if a.SysNet.ProxyPrefs.Original == nil {
		a.setStatus("✗ 尚未记录代理原值快照")
		return
	}
	orig := *a.SysNet.ProxyPrefs.Original
	rep := a.proxyService().Restore(orig)
	a.applyProxyReport(rep, true)
}

func (a *App) proxySchemeSummary(s sysnet.ProxyScheme) string {
	cfg := s.Config()
	var extra []string
	if s.UseCount > 0 {
		extra = append(extra, fmt.Sprintf("使用 %d 次", s.UseCount))
	}
	if !s.LastUsedAt.IsZero() {
		extra = append(extra, "最近 "+s.LastUsedAt.Format("01-02 15:04"))
	}
	text := sysnet.NormalizeProxyScope(s.Scope).Label() + "  " + cfg.Text()
	if len(extra) > 0 {
		text += "  " + strings.Join(extra, "  ")
	}
	return text
}

// proxyPanelContent draws the proxy page: account and both store statuses,
// local schemes/recent, scope, exceptions, PAC text, read-only preview,
// original snapshot controls and the detailed per-scope apply report.
// Rendering reads only in-memory state; it never calls the proxy backend.
func (a *App) proxyPanelContent(c *ui.Context) {
	a.ensureProxyPrefs()
	a.syncProxyDraftScope()
	headerRight := func() {
		if a.SysNet.Proxy.Enabled {
			pill(c, "草稿：启用手动代理", colInfo, colInfoBg, colInfoBorder)
		} else {
			pill(c, "草稿：关闭手动代理", colTextMuted, colSurfaceSubtle, colBorderSoft)
		}
	}
	nsSection(c, "shield", nsLabel("Windows 系统代理", "Windows proxy"), nsLabel(
		"WinINet 作用于当前用户，WinHTTP 作用于本机。应用前会按账户保存原值快照。方案只保存配置文本，不保存口令或带凭据的 URL。",
		"WinINet is per user and WinHTTP is system-wide. Original settings are saved per account before changes. Profiles store settings without passwords or URLs containing credentials."), headerRight, func() {
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).Gap(rowGap).Children(func() {
				// Account and independent WinINet/WinHTTP status.
				if a.SysNet.ProxySnapshotLoaded {
					ui.Text(c, "操作账户："+a.SysNet.ProxySnapshot.Account.Display()).
						FontSize(hintSize).TextColor(colLabel)
					statusLine := func(label string, st sysnet.ProxyScopeStatus) {
						text := label + "：" + st.SummaryText()
						color := colTextMuted
						if !st.OK {
							color = colDanger
						}
						ui.Text(c, text).FontSize(hintSize).TextColor(color)
					}
					statusLine("用户 WinINet 状态", a.SysNet.ProxySnapshot.WinINet)
					statusLine("WinHTTP 状态", a.SysNet.ProxySnapshot.WinHTTP)
				} else {
					hint(c, "尚未读取系统代理状态")
				}
				note(c, a.SysNet.ProxyErr)
				ui.Divider(c)

				// Local schemes and recent use.
				ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "本地代理方案:").Width(96).FontSize(bodySize).TextColor(colLabel).SingleLine()
					textField(c, &a.SysNet.ProxySchemeName, 160).Placeholder("方案名，如 公司代理")
					button(c, "保存方案", 100, a.saveProxyScheme).Disabled(a.busyNow())
					button(c, "记录原值快照", 136, a.captureProxyOriginal).Disabled(a.busyNow())
					button(c, "恢复原值快照", 136, a.restoreProxyOriginal).Disabled(a.busyNow())
				})
				ordered := a.SysNet.ProxyPrefs.OrderedSchemes()
				if len(ordered) == 0 {
					hint(c, "暂无本地代理方案")
				} else {
					for _, s := range ordered {
						s := s
						ui.Row(c).Height(24).Gap(6).AlignItems(ui.Center).Children(func() {
							ui.Text(c, s.Name+"："+a.proxySchemeSummary(s)).FontSize(hintSize).TextColor(colTextMuted).
								Grow(1).SingleLine().Ellipsis("…").MinWidth(0)
							quickChip(c, "载入方案", a.busyNow(), func() { a.loadProxyScheme(s.Name) })
							dangerChip(c, "删除代理方案", a.busyNow(), func() { a.deleteProxyScheme(s.Name) })
						})
					}
				}
				if a.SysNet.ProxyPrefs.Original != nil {
					o := *a.SysNet.ProxyPrefs.Original
					hint(c, fmt.Sprintf("已记录原值快照：账户 %s；范围 %s；时间 %s",
						o.Account.Display(), sysnet.NormalizeProxyScope(o.Scope).Label(), o.At.Format("2006-01-02 15:04")))
				} else {
					hint(c, "尚未记录原值快照")
				}
				note(c, a.SysNet.ProxyPrefsErr)
				ui.Divider(c)

				formRow(c, "作用范围:", func() {
					sel := ui.Select(c, &a.SysNet.ProxyScopeLabel, proxyScopeLabels).Width(196).Height(rowH - 2).FontSize(hintSize)
					if sel.Changed() {
						a.syncProxyDraftScope()
					}
				})
				ui.Checkbox(c, &a.SysNet.Proxy.Enabled, "启用手动代理服务器").FontSize(bodySize)
				ui.Divider(c)
				formRow(c, "代理地址:", func() {
					textField(c, &a.SysNet.Proxy.Server, 0).Grow(1).Placeholder("127.0.0.1:7890")
				})
				formRow(c, "例外列表:", func() {
					textField(c, &a.SysNet.Proxy.Override, 0).Grow(1).Placeholder("localhost;127.*;10.*;192.168.*;<local>")
					nsHelp(c, "例外列表", "地址之间用分号分隔。保存时会统一格式并去重。")
				})
				formRow(c, "PAC 文本:", func() {
					textField(c, &a.SysNet.Proxy.PAC, 0).Grow(1).Placeholder("http://wpad/wpad.dat")
					nsHelp(c, "PAC 文本", "只保存配置文本，不下载或执行脚本。WinHTTP 不支持 PAC。")
				})
				if overrides := sysnet.SplitOverrideList(a.SysNet.Proxy.Override); len(overrides) > 0 {
					hint(c, fmt.Sprintf("例外列表共 %d 项：%s", len(overrides), strings.Join(overrides, "；")))
				}
				ui.Row(c).Height(24).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "快捷填值:").FontSize(hintSize).TextColor(colLabel).SingleLine()
					quickChip(c, "本地 :7890", false, func() {
						a.SysNet.Proxy.Enabled = true
						a.SysNet.Proxy.Server = "127.0.0.1:7890"
						if a.SysNet.Proxy.Override == "" {
							a.SysNet.Proxy.Override = "localhost;127.*;10.*;172.16.*;192.168.*;<local>"
						}
					})
					quickChip(c, "本地 :10809", false, func() {
						a.SysNet.Proxy.Enabled = true
						a.SysNet.Proxy.Server = "127.0.0.1:10809"
					})
					quickChip(c, "补全内网忽略", false, func() {
						a.SysNet.Proxy.Override = "localhost;127.*;10.*;172.16.*;192.168.*;<local>"
					})
				})
				ui.Divider(c)

				// Read-only preview from the in-memory snapshot.
				if preview, ok := a.proxyPreview(); ok {
					hint(c, "预览（只读，不写入）：作用范围 "+sysnet.NormalizeProxyScope(preview.Target.Scope).Label()+"；操作账户 "+preview.Account.Display())
					for _, b := range preview.Blockers {
						note(c, "✗ "+b)
					}
					for _, ch := range preview.Changes {
						state := "无需变更"
						color := colTextMuted
						if ch.Changed {
							state = "将改变"
							color = colWarn
						}
						ui.Text(c, ch.Label+"："+state+" — "+ch.Detail).FontSize(hintSize).TextColor(color)
					}
				}
				if rep := a.SysNet.ProxyReport; rep != nil {
					ui.Divider(c)
					ui.Text(c, "上次应用报告（写入与回读分别报告）").FontSize(bodySize).FontWeight(weightHeading).TextColor(colLabel)
					color := colSuccess
					if !rep.OK {
						color = colDanger
					}
					ui.Text(c, rep.Summary()).FontSize(hintSize).TextColor(color)
					for _, sr := range rep.Scopes {
						line := sr.Label + "："
						switch {
						case sr.NoChange:
							line += "无需变更"
						case sr.WriteErr != "":
							line += "写入失败 — " + sr.WriteErr
						case sr.Written:
							line += "写入成功"
						default:
							line += "未写入"
						}
						if sr.Written || sr.NoChange {
							switch {
							case sr.ReadbackErr != "":
								line += "；回读失败 — " + sr.ReadbackErr
							case sr.ReadbackOK && sr.Matched:
								line += "；回读一致"
							case sr.ReadbackOK && !sr.Matched:
								line += "；回读不一致"
							}
						}
						if sr.RolledBack {
							line += "；已回滚"
						}
						if sr.RollbackErr != "" {
							line += "；" + sr.RollbackErr
						}
						if sr.NotifyErr != "" {
							line += "；系统通知失败：" + sr.NotifyErr
						}
						ui.Text(c, line).FontSize(hintSize).TextColor(colTextMuted)
					}
				}
				ui.Spacer(c).Grow(1)
			})
		})
	}).Grow(1)
}
