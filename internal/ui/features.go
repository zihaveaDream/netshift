package ui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"netshift/internal/configsvc"
	"netshift/internal/hostsys"
	"netshift/internal/macaddr"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/netdiag"
	"netshift/internal/routing"
	"netshift/internal/store"
	"netshift/internal/sysnet"
)

// The waits below cover the delay between a netsh call and the state Windows
// reports afterwards: an adapter switch to DHCP releases the old address at once
// but only gets a lease after a few seconds.
const (
	enableStartWait = 500 * time.Millisecond // an adapter restarts after enable/MAC change
	disablePollWait = 3 * time.Second
	disablePollRate = 250 * time.Millisecond
)

// The waits' timings are variables so tests can shorten them: the first
// look after switching to DHCP, the lease wait's polling and limit, and the
// static wait's limit (also the age from which a lease equal to the released
// static address counts as a fresh one).
var (
	dhcpSampleDelay = 400 * time.Millisecond
	syncPollTimeout = 12 * time.Second // how long a background wait follows an adapter
	syncPollEvery   = 500 * time.Millisecond
	staticPollLimit = 2500 * time.Millisecond
	staticPollEvery = 250 * time.Millisecond
)

// The system boundaries of the apply paths, as variables so tests run a
// simulated write against a scripted read-back instead of the machine's
// adapters. Production leaves them alone.
var (
	writeRequest    = netcfg.Apply          // executeApplyReq, applyProfile, advancedApply, rollbackSnapshot
	writeAddress    = netcfg.ApplyAddresses // the IP address page
	writeGateway    = netcfg.ApplyGateways  // the gateway page
	writeDNSRequest = netcfg.ApplyDNSRequest
	readbackList    = netcfg.List // what waitAdapterStatic polls
)

// cancelAdapterSync stops the background adapter wait and bumps the generation
// stamp, so a goroutine still running drops its late UI updates instead of
// painting over a newer sample.
func (a *App) cancelAdapterSync() {
	a.mu.Lock()
	a.syncGen++
	cancel := a.syncCancel
	a.syncCancel = nil
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// startAdapterSync cancels the previous wait, arms a new timeout and returns the
// context together with the generation its updates must match.
func (a *App) startAdapterSync(timeout time.Duration) (context.Context, context.CancelFunc, uint64) {
	return a.armSync(context.Background(), timeout)
}

// armSync is startAdapterSync over a parent context: an apply task's own
// context, so that ending the task ends its read-back too, while a newer
// sync still cancels it through the registered cancel.
func (a *App) armSync(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc, uint64) {
	a.cancelAdapterSync()
	ctx, cancel := context.WithTimeout(parent, timeout)
	a.mu.Lock()
	a.syncCancel = cancel
	gen := a.syncGen
	a.mu.Unlock()
	return ctx, cancel, gen
}

// syncValid reports whether a background sample may still be shown: no newer
// sync started meanwhile and the main window is alive.
func (a *App) syncValid(gen uint64) bool {
	a.mu.Lock()
	current := a.syncGen == gen
	a.mu.Unlock()
	if !current {
		return false
	}
	return a.main == nil || !a.main.IsDestroyed()
}

// 网卡刷新复用现有主机信息；仅完整刷新和主机信息变更需要重新读取。
func (a *App) postAdapterRefresh(list []netcfg.Adapter, overwriteForm bool) {
	if a.main == nil {
		a.applyRefreshedData(list, a.host, overwriteForm)
		return
	}
	a.postAffecting(adapterWindows, func() {
		a.applyRefreshedData(list, a.host, overwriteForm)
		a.RefreshTrayMenu()
	})
}

// postAdapterRefreshIf pushes a fresh adapter sample only while gen is still
// the active sync generation, checking again on the UI thread to prevent stale
// queued callbacks from overwriting newer state.
func (a *App) postAdapterRefreshIf(gen uint64, list []netcfg.Adapter, overwriteForm bool) {
	if !a.syncValid(gen) {
		return
	}
	if a.main == nil {
		if a.syncValid(gen) {
			a.applyRefreshedData(list, a.host, overwriteForm)
		}
		return
	}
	a.postAffecting(adapterWindows, func() {
		if !a.syncValid(gen) {
			return
		}
		a.applyRefreshedData(list, a.host, overwriteForm)
		a.RefreshTrayMenu()
	})
}

// prevStaticIP returns the static address an adapter had before it was switched
// to DHCP, or "" when it was already automatic: the wait for a lease uses it to
// tell the freshly assigned address from the one that was just released.
// It looks at every adapter, hidden virtual ones included.
func (a *App) prevStaticIP(adapterName string) string {
	for _, ad := range a.allAdapters {
		if ad.Name == adapterName {
			if ad.DHCP {
				return ""
			}
			return ad.CurrentIP()
		}
	}
	for _, ad := range a.adapters {
		if ad.Name == adapterName {
			if ad.DHCP {
				return ""
			}
			return ad.CurrentIP()
		}
	}
	return ""
}

// adapterByName finds an adapter in a freshly listed snapshot.
func adapterByName(list []netcfg.Adapter, name string) (netcfg.Adapter, bool) {
	for _, ad := range list {
		if ad.Name == name {
			return ad, true
		}
	}
	return netcfg.Adapter{}, false
}

// dhcpWaitingFor reports whether a background DHCP wait is following name's
// lease right now.
func (a *App) dhcpWaitingFor(name string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.dhcpWaitAdapter == name
}

// markDHCPWait flags adapterName as followed by the wait of generation gen,
// for the passive recorder to skip it; the flag is only set while gen is
// still the current wait, or a newer wait would lose its own flag.
func (a *App) markDHCPWait(adapterName string, gen uint64) {
	a.mu.Lock()
	if a.syncGen == gen {
		a.dhcpWaitAdapter, a.dhcpWaitGen = adapterName, gen
	}
	a.mu.Unlock()
}

// endDHCPWait clears the flag of the wait gen, unless a newer DHCP wait has
// taken the flag over meanwhile.
func (a *App) endDHCPWait(gen uint64) {
	a.mu.Lock()
	if a.dhcpWaitGen == gen {
		a.dhcpWaitAdapter, a.dhcpWaitGen = "", 0
	}
	a.mu.Unlock()
}

// dhcpHistoryEntry turns an adapter's current DHCP lease into a history
// entry under source. The adapter's GUID is kept as its identity (a rename
// keeps it); the DHCP server and lease expiry come from the isolated
// read-only system reader and stay empty/zero when it cannot read them, so
// the window says 未知 rather than guessing.
func dhcpHistoryEntry(ad netcfg.Adapter, source string, at time.Time) model.DHCPHistoryEntry {
	ip := ad.UsableIPv4()
	mask := firstMask(ad.Masks)
	for i, v := range ad.IPv4 {
		if strings.TrimSpace(v) == ip && i < len(ad.Masks) {
			mask = ad.Masks[i]
			break
		}
	}
	leaseInfo := dhcpLeaseDetailsFor(ad.GUID)
	return model.DHCPHistoryEntry{
		At:          at,
		Adapter:     ad.Name,
		AdapterType: ad.TypeLabel(),
		MAC:         macaddr.Format(ad.MAC),
		IP:          ip,
		Mask:        mask,
		Gateway:     firstOr(ad.Gateways),
		DNS:         append([]string(nil), ad.DNS...),
		Source:      source,
		GUID:        strings.TrimSpace(ad.GUID),
		Server:      strings.TrimSpace(leaseInfo.Server),
		ExpiresAt:   leaseInfo.ExpiresAt,
	}
}

// dhcpRecordable reports whether ad holds a lease worth recording: one it
// obtained through DHCP while up, with a usable address (169.254.x.x is not
// one), on a physical adapter unless the machine has nothing else. reason
// says why not.
func (a *App) dhcpRecordable(ad netcfg.Adapter) (ok bool, reason string) {
	switch {
	case ad.Name == "":
		return false, "未检测到网卡"
	case !ad.Up:
		return false, "当前网卡未连接"
	case !ad.DHCP:
		return false, "当前为静态 IP，不是 DHCP 自动获取"
	case !ad.HasUsableIPv4():
		return false, "暂无可用 DHCP 地址（169.254 自动地址不计入）"
	case !a.VirtualFallback && ad.IsVirtualOrVPN():
		return false, "虚拟/VPN 网卡不记录（未检测到物理网卡时除外）"
	}
	return true, ""
}

// recordDHCPFromAdapters records the DHCP leases of list into the history
// under source, and saves when anything was added. forceAdapter, when not
// empty, has its lease recorded even if it is unchanged: the user asked for
// that one. The other adapters are recorded passively, so an unchanged lease
// adds nothing; and an adapter whose DHCP wait is still running is left to
// that wait, which records the lease once with the reason of the switch. It
// returns how many entries were added. When the save fails, the records are
// taken back out of the history, so the memory holds what the file holds
// and the next refresh or collection records and saves them again; the
// failure is reported in dhcpHistoryErr and nothing counts as added.
func (a *App) recordDHCPFromAdapters(list []netcfg.Adapter, source, forceAdapter string) int {
	return a.recordDHCPFromAdaptersDone(list, source, forceAdapter, nil)
}

// recordDHCPFromAdaptersDone is recordDHCPFromAdapters with a completion
// callback for callers such as 立即采集当前 that report the save outcome. The
// callback runs with the write result on the UI thread (or directly when
// headless). In production the save is queued on the store's per-file serial
// writer so high-frequency refreshes leave the UI thread.
func (a *App) recordDHCPFromAdaptersDone(list []netcfg.Adapter, source, forceAdapter string, done func(added int, res store.DHCPHistorySaveResult)) int {
	if err := a.LaunchWriteBlocked(); err != nil {
		if done != nil {
			done(0, store.DHCPHistorySaveResult{Err: err})
		}
		return 0
	}
	added := 0
	// The entries before the first record, put back if the save fails.
	var before []model.DHCPHistoryEntry
	for _, ad := range list {
		force := forceAdapter != "" && ad.Name == forceAdapter
		if !force && a.dhcpWaitingFor(ad.Name) {
			continue
		}
		if ok, _ := a.dhcpRecordable(ad); !ok {
			continue
		}
		if added == 0 {
			before = a.dhcpHistory.Entries
		}
		if a.dhcpHistory.Record(dhcpHistoryEntry(ad, source, time.Now()), force) {
			added++
		}
	}
	if added == 0 {
		return 0
	}
	if !a.dhcpPersistAsync() {
		if err := a.saveDHCPHistorySync(); err != nil {
			a.restoreDHCPAfterFailedSave(model.DHCPHistory{Schema: a.dhcpHistory.Schema, Limit: a.dhcpHistory.Limit, Unlimited: a.dhcpHistory.Unlimited, Entries: before})
			a.dhcpHistoryErr = "保存 DHCP 历史失败（本次记录已撤销，下次刷新或采集时重试）：" + err.Error()
			return 0
		}
		a.dhcpHistoryErr = ""
		if done != nil {
			done(added, store.DHCPHistorySaveResult{Version: a.dhcpVersion, Written: true})
		}
		return added
	}
	fallback := model.DHCPHistory{Schema: a.dhcpHistory.Schema, Limit: a.dhcpHistory.Limit, Unlimited: a.dhcpHistory.Unlimited, Entries: before}
	a.enqueueDHCPHistorySave(func(res store.DHCPHistorySaveResult) {
		a.postDHCPResult(func() {
			if a.isClosed() {
				return
			}
			if res.Version != a.dhcpVersion {
				// An older task never changes current state or status; a
				// superseded result may still let a caller settle its own
				// pending indicator.
				if res.Superseded && done != nil {
					done(added, res)
				}
				return
			}
			if res.Superseded {
				if done != nil {
					done(added, res)
				}
				return
			}
			if res.Err != nil {
				a.rollbackDHCPAsyncFailure(res.Err.Error(), fallback)
				if done != nil {
					done(added, res)
				}
				return
			}
			a.dhcpHistoryErr = ""
			a.dhcpPersisted = a.dhcpHistory.NormalizedCopy()
			if done != nil {
				done(added, res)
			}
		})
	})
	return added
}

// syncAdapterOnline refreshes the UI after an adapter was enabled or restarted
// (MAC change) and keeps following it until it is up with a usable address, so
// the dropdown, the badge and the form pick the new address up by themselves.
func (a *App) syncAdapterOnline(adapterName string) {
	a.cancelAdapterSync()
	time.Sleep(enableStartWait)
	list, _ := netcfg.List()
	a.postAdapterRefresh(list, false)
	if a.main == nil {
		return
	}
	if ad, ok := adapterByName(list, adapterName); ok && ad.Up && (!ad.DHCP || ad.HasUsableIPv4()) {
		return
	}

	ctx, cancel, gen := a.startAdapterSync(syncPollTimeout)
	go func() {
		defer cancel()
		list, ad, ok := netcfg.AwaitAdapter(ctx, adapterName, syncPollEvery,
			func(ad netcfg.Adapter) bool { return ad.Up && (!ad.DHCP || ad.HasUsableIPv4()) },
			func(list []netcfg.Adapter, _ netcfg.Adapter) {
				a.postAdapterRefreshIf(gen, list, false)
			})
		if !a.syncValid(gen) {
			return
		}
		host, _ := hostsys.Current()
		a.post(func() {
			if !a.syncValid(gen) {
				return
			}
			a.applyRefreshedData(list, host, false)
			a.RefreshTrayMenu()
			switch {
			case ok && ad.HasUsableIPv4():
				a.setStatus(fmt.Sprintf("✓ [%s] 已获取 IP：%s", adapterName, ad.UsableIPv4()))
			case ok && ad.Up:
				a.setStatus("✓ [" + adapterName + "] 网卡已启用")
			default:
				a.setStatus("⚠ [" + adapterName + "] 网卡已启用，暂未获取到 IP，请稍后点击「刷新数据」")
			}
		})
	}()
}

// syncAdapterDisabled polls briefly until a disabled adapter reports down, then
// refreshes the UI.
func (a *App) syncAdapterDisabled(adapterName string) {
	ctx, cancel, gen := a.startAdapterSync(disablePollWait)
	defer cancel()
	list, _, _ := netcfg.AwaitAdapter(ctx, adapterName, disablePollRate,
		func(ad netcfg.Adapter) bool { return !ad.Up },
		func(list []netcfg.Adapter, _ netcfg.Adapter) {
			a.postAdapterRefreshIf(gen, list, false)
		})
	if len(list) == 0 {
		list, _ = netcfg.List()
	}
	a.postAdapterRefreshIf(gen, list, false)
}

// staticWait is what waitAdapterStatic hands back: the read-back's verdict
// and the adapter-sync generation it ran under. reportStatic checks that
// generation again when its UI callback runs, so a report queued behind a
// newer operation does not overwrite the status bar or count a use.
type staticWait struct {
	configsvc.Result
	gen uint64
}

// waitAdapterStatic reads the adapter back until it matches target, within
// the scope target says the write changed, refreshing the UI as the state
// changes, and returns what the read-back learned. It reports nothing itself:
// the caller turns the result into the status line and the log entry, so a
// write the adapter never reports back is never shown as a plain success.
// A wait that a newer adapter sync superseded comes back marked Superseded;
// its caller then says nothing, as the newer operation owns the status bar.
func (a *App) waitAdapterStatic(target configsvc.Target, overwriteForm bool) staticWait {
	// UI 的等待时间包含建立超时上下文和登记代次，早于内部回读计时。
	started := time.Now()
	ctx, cancel, gen := a.startAdapterSync(staticPollLimit)
	defer cancel()
	res := configsvc.Wait(ctx, target, readbackList, configsvc.Options{
		Interval: staticPollEvery,
		OnUpdate: func(list []netcfg.Adapter) { a.postAdapterRefreshIf(gen, list, overwriteForm) },
	})
	res.Elapsed = time.Since(started)
	if res.Showable() {
		// Only a timely sample of the adapter goes to the UI: a late read, a
		// cancelled wait, a missing adapter or a failed latest read would
		// paint a picture the verdict does not vouch for.
		a.postAdapterRefreshIf(gen, res.List, overwriteForm)
	}
	res.Superseded = !a.syncValid(gen)
	return staticWait{Result: res, gen: gen}
}

// applyReport is what the caller of an apply adds to its outcome: the
// words the verified status line starts with, the log entry to write once
// the read-back verifies the configuration ("" writes none), what to run
// on the UI thread once it is verified (an error from it is reported on its
// own after the outcome), and the DHCP history's reason word.
type applyReport struct {
	done       string       // "已应用方案 办公室"
	log        string       // the network_config.log entry, written only when verified
	onVerified func() error // on the UI thread, once verified: the use count of a profile
	history    string       // the DHCP history's reason, for a switch to automatic addressing
}

// reportStatic shows a read-back's outcome in the status bar and writes
// its log entry only once the read-back verified the configuration: a write
// the adapter does not report back, or only partly, is neither recorded as
// applied nor counted as a use. The outcome is told apart as verified,
// partially verified, unverified, timed out, partial, not in effect, unknown
// (no fresh sample) or cancelled. The generation is checked when the report
// runs on the UI thread, not only when it is queued: a newer adapter sync
// that started in between owns the status bar and the count. It returns
// "", nil: the status is its own, so async must not prefix a bare success
// over anything less than a verified write. The apply path reports through
// applyOutcome; this is the read-back alone.
func (a *App) reportStatic(w staticWait, r applyReport) (string, error) {
	if w.Superseded || !a.syncValid(w.gen) {
		return "", nil
	}
	show := a.staticShow(w, r)
	if a.main == nil {
		show()
		return "", nil
	}
	a.post(show)
	return "", nil
}

// staticShow builds the UI-thread callback of reportStatic: it re-checks the
// generation first, then logs, counts and sets the status, in that order,
// each reported separately.
func (a *App) staticShow(w staticWait, r applyReport) func() {
	return func() {
		if !a.syncValid(w.gen) {
			return
		}
		var logErr, countErr error
		if w.Status.Success() {
			if r.log != "" {
				logErr = a.store.AppendLog(r.log)
			}
			if r.onVerified != nil {
				countErr = r.onVerified()
			}
		}
		a.setStatus(staticStatusLine(w.Result, r, logErr, countErr))
	}
}

// logPart is the status line's word on the log entry: nothing for a caller
// without one (a page-only write never logs), the failure otherwise.
func logPart(r applyReport, logErr error) string {
	switch {
	case r.log == "":
		return ""
	case logErr != nil:
		return "；" + store.LogFile + " 写入失败：" + logErr.Error()
	default:
		return "；" + store.LogFile + " 已记录"
	}
}

// unloggedPart is the status line's word for a caller with a log entry
// whose outcome did not earn one.
func unloggedPart(r applyReport) string {
	if r.log != "" {
		return "；未记录日志"
	}
	return ""
}

// staticStatusLine is the status bar text of a static write's read-back.
// Only a verified write gets the check mark and its log entry; a partially
// verified or unverified one the warning, named with what could not be read,
// a partial one the warning with what the adapter listed instead, a timed-
// out, unconfirmed or unreadable one the cross.
func staticStatusLine(res configsvc.Result, r applyReport, logErr, countErr error) string {
	name := res.AdapterName
	unlogged := unloggedPart(r)
	switch res.Status {
	case configsvc.StatusCanceled:
		return "已取消 [" + name + "] 的回读等待"
	case configsvc.StatusVerified:
		s := "✓ " + r.done
		if res.Diff.Compared() > 0 {
			s += "，" + res.Summary()
		}
		s += logPart(r, logErr)
		if countErr != nil {
			s += "；" + countErr.Error()
		}
		return s
	case configsvc.StatusPartialVerified, configsvc.StatusUnverified:
		return "⚠ 已写入 [" + name + "]，" + res.Summary() + unlogged
	case configsvc.StatusTimeout, configsvc.StatusUnknown:
		return "✗ 已写入 [" + name + "]，" + res.Summary() + unlogged
	default:
		wait := fmt.Sprintf("等待 %.1f 秒", res.Elapsed.Seconds())
		mark := "✗ "
		if res.Status == configsvc.StatusPartial {
			mark = "⚠ "
		}
		return mark + "已写入 [" + name + "]，" + res.Summary() + "（" + wait + "）" + unlogged
	}
}

// countProfileUse adds one use to the profile named name, sorts the list
// and saves it, working on a copy: the app's list changes only once the file
// holds the new count, and a failed save leaves it as it was and is returned
// for the status bar. It runs on the UI thread, as the list is the UI's.
func (a *App) countProfileUse(name string) error {
	if err := a.LaunchWriteBlocked(); err != nil {
		return err
	}
	next := make([]model.Profile, len(a.profiles))
	copy(next, a.profiles)
	found := false
	for i := range next {
		if next[i].Name == name {
			next[i].Usage++
			found = true
		}
	}
	if !found {
		return nil
	}
	model.SortProfiles(next)
	if err := a.store.Save(next); err != nil {
		return fmt.Errorf("方案 %s 的使用次数未能保存：%w", name, err)
	}
	a.profiles = next
	if err := a.recordProfileUsePref(name); err != nil {
		return fmt.Errorf("方案 %s 的使用次数已保存，但最近使用偏好未能保存：%w", name, err)
	}
	a.RefreshTrayMenu()
	return nil
}

// AdapterSnapshot is an adapter's latest change as the main window's
// 回退上次 needs it: the state recorded right before the change, and the id
// of the record in the configuration history when the adapter could be
// identified by its GUID; "" when it could not, and the snapshot lives in
// memory for this session only.
type AdapterSnapshot struct {
	ID      string
	GUID    string
	Name    string // the connection name the adapter had when the record was taken
	At      time.Time
	State   model.ConfigState // the recorded state; its readings decide what a restore may set
	Request netcfg.Request    // the same state as the one-click rollback request
	Summary string
}

// ConflictState holds the IP conflict pre-check state and pending apply dialog.
type ConflictState struct {
	Enabled        bool // when true, applyNow runs ARP+ICMP conflict check before writing
	DialogOpen     bool
	Result         netdiag.ConflictResult
	PendingReq     netcfg.Request
	PendingProfile model.Profile
}

// DiagState holds state for the network connectivity diagnostic window.
type DiagState struct {
	DNSArg        string
	InternetArg   string
	PortHost      string
	PortNum       string
	Running       bool
	Report        netdiag.Report
	reportAdapter string
	elapsed       time.Duration
	PortRunning   bool
	PortResults   []netdiag.CheckItem
}

// SysNetState holds state for the System Proxy & Hosts manager window.
type SysNetState struct {
	Tab                       int
	Proxy                     sysnet.ProxyConfig
	ProxyLoaded               bool
	ProxyErr                  string
	Hosts                     *sysnet.HostFile
	HostsQuery                string
	hostsDetailsOpen          bool
	hostsShowDiff             bool
	HostsErr                  string
	HostsExternal             bool
	HostsSaveErr              string
	HostsFlushErr             string
	HostsNotice               string
	HostsBackups              []sysnet.HostsBackup
	HostsBackupChoice         string
	HostsBackupErr            string
	HostsRestoreConfirm       bool
	HostsPendingRestore       sysnet.HostsBackup
	HostsPendingRestoreTarget sysnet.HostsFingerprint
	HostsPendingRestoreBackup sysnet.HostsFingerprint
	NewHostIP                 string
	NewHostDomain             string
	NewHostNote               string

	// Proxy section state (proxy*.go): injected service for tests, the last
	// snapshot with separate WinINet/WinHTTP status and operation account,
	// local schemes/recent/original preferences, and the last apply report.
	ProxyService        *sysnet.ProxyService
	ProxySnapshot       sysnet.ProxySnapshot
	ProxySnapshotLoaded bool
	ProxyScopeLabel     string
	ProxySchemeName     string
	ProxyPrefs          sysnet.ProxyPreferences
	ProxyPrefsLoaded    bool
	ProxyPrefsErr       string
	ProxyReport         *sysnet.ProxyApplyReport
}

// captureSnapshot records the adapter's current configuration before a
// change: in the configuration history, persisted before anything is
// written, and as the adapter's latest for 回退上次. The change is recorded
// with every field in scope and no named source: the callers are the
// one-click paths; the unified pipeline calls SaveSnapshotBefore with what
// it knows. An adapter without a GUID, or a history file that cannot be
// written, keeps its snapshot in memory only, and the history window says
// so; the one-click paths go on as they did.
func (a *App) captureSnapshot(adapterName string) {
	if adapterName == "" {
		return
	}
	ad, found := a.cachedAdapter(adapterName)
	if !found {
		return
	}
	// Keep the in-memory rollback snapshot first: the one-click paths go on
	// as they did even when the history file cannot be written or the
	// adapter has no GUID.
	a.snapshotAdapter(ad)
	// Then persist it before the change; SaveSnapshotBefore remembers the
	// stored record as the latest when it succeeds, and leaves the in-memory
	// snapshot and the history window's error when it fails.
	_, _ = a.SaveSnapshotBefore(ad, model.ScopeAll, snapshotSourceChange, a.profileLocation(), nil)
}

// rollbackRequest turns a recorded state back into the request a one-click
// rollback writes. A DNS source or metric mode that was not read is left
// unresolved or kept, never guessed; the lists themselves are the record's.
func rollbackRequest(adapter string, cs model.ConfigState) netcfg.Request {
	req := netcfg.Request{Adapter: adapter, DHCP: cs.DHCP}
	req.IPv4 = append([]string(nil), cs.IPv4...)
	req.Masks = append([]string(nil), cs.Masks...)
	req.Gateways = append([]model.Gateway(nil), cs.Gateways...)
	req.DNS = append([]string(nil), cs.DNS...)
	if cs.DHCP {
		req.AddressMode = model.ModeAuto
	} else {
		req.AddressMode = model.ModeManual
	}
	req.DNSMode = cs.DNSMode()
	if req.DNSMode != model.ModeManual {
		req.DNS = nil
	}
	if metric := cs.MetricSetting(); metric.Mode != model.ModeKeep {
		req.InterfaceMetric = metric
	} else {
		req.InterfaceMetric = model.MetricSetting{Mode: model.ModeKeep}
	}
	return req
}

// snapshotAdapter records ad as the configuration to roll back to, from
// the live sample taken right before a write (not the UI's cache). A
// rejected, skipped or drifted plan never reaches it, so it cannot move the
// previous valid snapshot.
func (a *App) snapshotAdapter(ad netcfg.Adapter) { a.snapshotAdapterRecord(ad, "") }

// snapshotAdapterRecord records ad as the latest snapshot and, when id is
// the persistent record saved before the write, links the two so rollback
// and the history agree on the same record.
func (a *App) snapshotAdapterRecord(ad netcfg.Adapter, id string) {
	if strings.TrimSpace(ad.Name) == "" {
		return
	}
	state := stateOf(ad)
	next := AdapterSnapshot{
		ID:      id,
		GUID:    ad.GUID,
		Name:    ad.Name,
		At:      a.clock(),
		State:   state,
		Request: rollbackRequest(ad.Name, state),
		Summary: state.Summary(),
	}
	if id != "" {
		if _, rec := a.recordOf(id); rec != nil {
			next.At = rec.At
		}
	}
	a.Snap.mu.Lock()
	defer a.Snap.mu.Unlock()
	if a.snapshots == nil {
		a.snapshots = map[string]AdapterSnapshot{}
	}
	a.snapshots[ad.Name] = next
}

// cachedAdapter finds the adapter in the lists the last refresh produced.
func (a *App) cachedAdapter(adapterName string) (netcfg.Adapter, bool) {
	for _, list := range [][]netcfg.Adapter{a.adapters, a.allAdapters} {
		for _, ad := range list {
			if ad.Name == adapterName {
				return ad, true
			}
		}
	}
	return netcfg.Adapter{}, false
}

func cloneAdapterSnapshot(s AdapterSnapshot) AdapterSnapshot {
	c := s
	c.State = s.State.Clone()
	c.Request = cloneRollbackRequest(s.Request)
	return c
}

func cloneRollbackRequest(req netcfg.Request) netcfg.Request {
	c := req
	c.IPv4 = append([]string(nil), req.IPv4...)
	c.Masks = append([]string(nil), req.Masks...)
	c.Gateways = append([]model.Gateway(nil), req.Gateways...)
	c.DNS = append([]string(nil), req.DNS...)
	return c
}

func (a *App) currentSnapshot() (AdapterSnapshot, bool) {
	a.Snap.mu.Lock()
	defer a.Snap.mu.Unlock()
	if a.snapshots == nil || a.adapter == "" {
		return AdapterSnapshot{}, false
	}
	s, ok := a.snapshots[a.adapter]
	if !ok {
		return AdapterSnapshot{}, false
	}
	return cloneAdapterSnapshot(s), true
}

// snapshotForAdapter 按快照的网卡身份找最新快照，不依赖当前选中的网卡。
func (a *App) snapshotForAdapter(guid, name string) (AdapterSnapshot, bool) {
	a.Snap.mu.Lock()
	defer a.Snap.mu.Unlock()
	if len(a.snapshots) == 0 {
		return AdapterSnapshot{}, false
	}
	guid = strings.TrimSpace(guid)
	if guid != "" {
		for _, s := range a.snapshots {
			if strings.EqualFold(strings.TrimSpace(s.GUID), guid) {
				return cloneAdapterSnapshot(s), true
			}
		}
		// 旧数据可能没有记录 GUID，只按同名且无 GUID 的旧快照兼容查找。
		if name != "" {
			if s, ok := a.snapshots[name]; ok && strings.TrimSpace(s.GUID) == "" {
				return cloneAdapterSnapshot(s), true
			}
		}
		return AdapterSnapshot{}, false
	}
	if name == "" {
		return AdapterSnapshot{}, false
	}
	s, ok := a.snapshots[name]
	if !ok {
		return AdapterSnapshot{}, false
	}
	return cloneAdapterSnapshot(s), true
}

// rollbackSnapshot restores the adapter to the configuration captured right
// before the last applied change: a confirmed plan like any other, with the
// form reloaded from the restored state. The snapshot carries both the
// persistent record and the in-memory request, so one-click rollback works
// whether or not the adapter could be persisted.
func (a *App) rollbackSnapshot() {
	snap, ok := a.currentSnapshot()
	if !ok {
		a.setActionStatus("main", nsLabel("回退上次配置", "Roll back"), "✗ 当前网卡暂无可回退的历史快照")
		return
	}
	req := snap.Request
	if req.Adapter == "" || (len(req.IPv4) == 0 && len(req.Gateways) == 0 && len(req.DNS) == 0 && !req.DHCP) {
		req = rollbackRequest(snap.Name, snap.State)
	}
	adapterName := req.Adapter
	if adapterName == "" {
		adapterName = snap.Name
		req.Adapter = adapterName
	}
	// 计划身份取自快照自身，不用当前选中的其他网卡顶替；submitPlan 仍会用
	// 实时读取的网卡列表核对 GUID 与名称。
	ad := netcfg.Adapter{GUID: snap.GUID, Name: adapterName}
	if cached, ok := a.cachedAdapter(adapterName); ok &&
		(strings.TrimSpace(snap.GUID) == "" || strings.EqualFold(strings.TrimSpace(cached.GUID), strings.TrimSpace(snap.GUID))) {
		ad = cached
		ad.Name = adapterName
	}
	snapCopy := cloneAdapterSnapshot(snap)
	snapCopy.Request = cloneRollbackRequest(req)
	prevStatic := ""
	if req.ResolveAddress() == model.ModeAuto {
		prevStatic = a.prevStaticIP(adapterName)
	}
	in := configsvc.Intent{
		Source:     "回退快照",
		Adapter:    ad,
		Target:     configsvc.FullTarget(req),
		Request:    req,
		Write:      configsvc.WriteFull,
		PrevStatic: prevStatic,
		Profile: model.Profile{
			Name:     "回退快照",
			Location: a.profileLocation(),
			Adapter:  adapterName,
			DHCP:     req.DHCP,
			IPv4:     append([]string(nil), req.IPv4...),
			Masks:    append([]string(nil), req.Masks...),
			Gateways: append([]model.Gateway(nil), req.Gateways...),
			DNS:      append([]string(nil), req.DNS...),
			Computer: a.Form.Computer,
		},
		Site:     a.profileLocation(),
		Computer: a.Form.Computer,
	}
	job := applyJob{plan: configsvc.NewPlan(in, ad), overwriteForm: true, history: "快照回退",
		done: fmt.Sprintf("已回退 [%s] 至 %s", adapterName, snap.Summary), rollback: &snapCopy}
	if plan := job.plan; plan.NothingToDo {
		// Already back where the snapshot was taken.
		a.setActionStatus("main", nsLabel("回退上次配置", "Roll back"), "✓ ["+adapterName+"] 已是回退快照的配置，未写入")
		return
	}
	a.submitPlan(job)
}

// localMACSet returns all normalized MAC addresses belonging to this machine so
// conflict checks do not falsely flag the machine's own IP. It covers the
// hidden virtual and VPN adapters too: their addresses are this machine's
// whether or not the dropdown lists them.
func (a *App) localMACSet() map[string]bool {
	m := make(map[string]bool, len(a.allAdapters)+len(a.adapters))
	for _, list := range [][]netcfg.Adapter{a.allAdapters, a.adapters} {
		for _, ad := range list {
			if ad.MAC != "" {
				m[strings.ToUpper(ad.MAC)] = true
			}
		}
	}
	return m
}

// checkConflictOnly manually probes the IP currently typed in the main form.
func (a *App) checkConflictOnly() {
	ip := strings.TrimSpace(a.Form.IP)
	title := nsLabel("IP 冲突检测", "IP conflict check")
	if err := model.ValidateIPv4(ip); err != nil {
		a.setActionStatus("main", title, "✗ "+nsLabel("请先填写合法的 IPv4 地址", "Enter a valid IPv4 address first"))
		return
	}
	check := a.Apply.checkConflict
	if check == nil {
		check = netdiag.CheckConflict
	}
	localMACs := a.localMACSet()
	a.asyncAction("main", title, "正在检测 "+ip+" 是否冲突（ARP + ICMP）…", func() (string, error) {
		res := check(ip, localMACs, 1200*time.Millisecond)
		if res.Err != nil {
			return "", fmt.Errorf("检测失败：%s，%w", ip, res.Err)
		}
		if res.Occupied {
			if res.MAC != "" {
				return "", fmt.Errorf("检测到 IP 冲突：%s 已被设备 %s 占用（ARP）", ip, res.MAC)
			}
			return "", fmt.Errorf("检测到 IP 冲突：%s 有主机响应（ICMP %d ms）", ip, res.RTT.Milliseconds())
		}
		return fmt.Sprintf("%s 未检测到冲突", ip), nil
	})
}

// executeApplyReq runs the form's configuration as a confirmed plan: the
// entry applyNow's conflict dialog and the headless path both end here.
func (a *App) executeApplyReq(req netcfg.Request, profile model.Profile) {
	ad := a.currentAdapter()
	if ad.Name != req.Adapter {
		ad = netcfg.Adapter{Name: req.Adapter}
	}
	prevStatic := ""
	if req.ResolveAddress() == model.ModeAuto {
		prevStatic = a.prevStaticIP(req.Adapter)
	}
	in := configsvc.Intent{
		Source:     "表单",
		Adapter:    ad,
		Target:     configsvc.FullTarget(req),
		Request:    req,
		Write:      configsvc.WriteFull,
		PrevStatic: prevStatic,
		Profile:    profile,
		Site:       profile.Location,
		Computer:   profile.Computer,
	}
	history := ""
	if req.ResolveAddress() == model.ModeAuto {
		history = "应用配置"
	}
	a.runPlan(applyJob{plan: configsvc.NewPlan(in, ad), history: history})
}

// runBasicDiag runs gateway, DNS and internet reachability checks concurrently.
func (a *App) runBasicDiag() {
	if a.Diag.Running {
		return
	}
	ad := a.currentAdapter()
	gw := firstOr(ad.Gateways)
	dnsHost := strings.TrimSpace(a.Diag.DNSArg)
	inetHost := strings.TrimSpace(a.Diag.InternetArg)
	a.Diag.Running = true
	started := time.Now()
	a.setStatus("正在执行连通性诊断（网关 / DNS / 外网）…")
	go func() {
		report := netdiag.RunBasic(context.Background(), gw, dnsHost, inetHost)
		elapsed := time.Since(started)
		okCount := 0
		for _, it := range report.Items {
			if it.OK {
				okCount++
			}
		}
		a.post(func() {
			a.Diag.Running = false
			a.Diag.Report = report
			a.Diag.reportAdapter, a.Diag.elapsed = ad.Name, elapsed
			prefix := "✓ "
			if okCount != len(report.Items) || okCount == 0 {
				prefix = "⚠ "
			}
			a.setActionStatus("diag", nsLabel("连通性诊断", "Connectivity"), fmt.Sprintf("%s连通性诊断完成：%d/%d 项正常", prefix, okCount, len(report.Items)))
		})
	}()
}

// runPortProbe tests a single TCP host:port and prepends the result to PortResults.
func (a *App) runPortProbe(host string, port int) {
	if a.Diag.PortRunning {
		return
	}
	host = strings.TrimSpace(host)
	if host == "" {
		a.setActionStatus("diag", "TCP", "✗ 请填写目标主机或 IP")
		return
	}
	if port < 1 || port > 65535 {
		a.setActionStatus("diag", "TCP", "✗ 端口号应在 1..65535 之间")
		return
	}
	a.Diag.PortRunning = true
	a.setStatus(fmt.Sprintf("正在探测 TCP %s:%d …", host, port))
	go func() {
		res := netdiag.ProbeTCP(context.Background(), host, port, 2*time.Second)
		a.post(func() {
			a.Diag.PortRunning = false
			a.Diag.PortResults = append([]netdiag.CheckItem{res}, a.Diag.PortResults...)
			if len(a.Diag.PortResults) > 12 {
				a.Diag.PortResults = a.Diag.PortResults[:12]
			}
			if res.OK {
				a.setActionStatus("diag", "TCP", fmt.Sprintf("✓ %s %s", res.Target, res.Detail))
			} else {
				a.setActionStatus("diag", "TCP", fmt.Sprintf("✗ %s %s", res.Target, res.Detail))
			}
		})
	}()
}

// deleteRouteEntry removes exactly one route: the executor reads the table
// first (a route that is gone is reported as such, one that cannot be told
// apart from a twin on another interface is refused), names the interface
// when it is known, and reads the table back to confirm the route is gone
// and nothing else went with it (see routing.Executor.DeleteEntry).
func (a *App) deleteRouteEntry(e routing.RouteEntry) {
	if !a.permitWrite(true) {
		return
	}
	exe := a.routeExecutor(a.routeLocalAddresses())
	if a.main == nil {
		a.applyDeleteRun(exe.DeleteEntry(e), nil)
		return
	}
	a.async("正在删除路由 "+e.Dest+"/"+e.Mask+"…", func() (string, error) {
		run := exe.DeleteEntry(e)
		a.post(func() { a.applyDeleteRun(run, nil) })
		return "", nil
	})
}

// 打开管理窗口时读取两页；各页的刷新按钮只操作自己的数据。
func (a *App) loadSysNet() {
	a.SysNet.hostsDetailsOpen = false
	a.loadSysNetProxy()
	a.loadHostsOnly(false)
}

// saveProxy applies the proxy draft through the shared proxy service, which
// validates, checks the operation account, writes the targeted scopes, reads
// them back independently and rolls back on failure. The detailed report is
// kept in SysNet.ProxyReport and summarised in the status bar.
func (a *App) saveProxy(cfg sysnet.ProxyConfig) {
	if !a.permitWrite(false) {
		return
	}
	if a.isClosed() {
		return
	}
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能应用系统代理")
		return
	}
	if !a.SysNet.ProxySnapshotLoaded {
		a.setStatus("✗ 尚未读取并预览系统代理状态，请先点「刷新读取」")
		return
	}
	svc := a.proxyService()
	a.syncProxyDraftScope()
	cfg.Scope = sysnet.ProxyScope(proxyScopeKeyOfLabel(a.SysNet.ProxyScopeLabel))
	rep := svc.ApplyConfirmed(cfg, a.SysNet.ProxySnapshot, a.persistProxyOriginalBeforeWrite)
	a.applyProxyReport(rep, false)
}

func (a *App) saveHosts() {
	a.saveHostsAction()
}

func (a *App) addHostEntry() {
	if a.SysNet.Hosts == nil {
		a.setStatus("✗ 尚未读取 Hosts 原文件，请先重新读取。已保留输入内容")
		return
	}
	if err := a.SysNet.Hosts.Add(a.SysNet.NewHostIP, a.SysNet.NewHostDomain, a.SysNet.NewHostNote); err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	a.SysNet.NewHostIP = ""
	a.SysNet.NewHostDomain = ""
	a.SysNet.NewHostNote = ""
	a.setStatus("已添加到列表，点击「保存并刷新 DNS」生效")
}

// useSelectedPingIP copies the chosen host from the C-class ping grid into the
// main window's static IP field.
func (a *App) useSelectedPingIP() {
	n := a.Ping.SelectedHost
	if n < 1 || n > 254 {
		a.setStatus("✗ 请先在网格中点击选择一个主机号")
		return
	}
	prefix := strings.TrimSuffix(strings.TrimSpace(a.Ping.Prefix), ".")
	if prefix == "" {
		a.setStatus("✗ 网段前缀为空")
		return
	}
	ip := fmt.Sprintf("%s.%d", prefix, n)
	a.Form.Mode = 1
	a.Form.IP = ip
	if strings.TrimSpace(a.Form.Mask) == "" {
		a.Form.Mask = "255.255.255.0"
	}
	if strings.TrimSpace(a.Form.Gateway) == "" {
		a.Form.Gateway = prefix + ".1"
	}
	a.showNetworkPage()
	a.setStatus("✓ 已将 " + ip + " 填入主界面静态 IP")
}

func parsePortText(s string) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return 0
	}
	return n
}
