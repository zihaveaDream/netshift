package ui

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"netshift/internal/hostsys"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/store"
)

// dataSources are the machine reads behind the startup and the refreshes;
// nil means the real one. Tests stand in here, so a test can order the
// reads, fail them, or deliver them out of turn.
type dataSources struct {
	profiles func(s *store.Store) profileLoad
	history  func(s *store.Store) (model.DHCPHistory, error)
	adapters func() ([]netcfg.Adapter, error)
	host     func() (hostsys.Info, error)
	// changes registers the network change notifications: it hands the
	// watcher's callback to the source and returns what unregisters it. nil
	// means the Windows IP Helper notifications with a bounded poll.
	changes func(onChange func(netcfg.Change)) (stop func() error, err error)
	// coalesce and poll are the watcher's windows when the real source is
	// used; tests set them short.
	coalesce time.Duration
	poll     time.Duration
}

// networkWatch is the watcher's window when the options name none: one
// Change per 150 ms of notifications, and the state fingerprinted every
// five seconds in case a change sends no notification (a DNS server set by
// another program, for instance).
const (
	defaultChangeCoalesce = 150 * time.Millisecond
	defaultChangePoll     = 5 * time.Second
)

// adapterWindows are the child windows whose views read the adapter list;
// a refresh invalidates them and the main window, and nothing else.
var adapterWindows = []string{"route", "diag", "advanced", "snapshots", "dhcp-history"}

// profileLoad is what reading the saved profiles produced: the profiles,
// the error when the file could not be read, and the one-time import of the
// batch script's history when it ran.
type profileLoad struct {
	profiles []model.Profile
	err      string
	legacy   legacyImport
}

// legacyImport is the outcome of the one-time import of the batch script's
// ip_history.txt (see migrateLegacy): the imported profiles and the status
// line, either empty when there was nothing to do.
type legacyImport struct {
	imported []model.Profile
	status   string
}

// historyResult and hostResult carry one read's outcome to the UI thread.
type historyResult struct {
	history model.DHCPHistory
	err     error
}

type hostResult struct {
	info hostsys.Info
	err  error
}

// newApp is the app before anything was read: no profiles, no history, no
// adapters, Loading until the first load applied.
func newApp(dir, version string) *App {
	return &App{
		store:     store.New(dir),
		version:   version,
		elevated:  netcfg.IsElevated(),
		wins:      map[string]*mygo.Window{},
		snapshots: map[string]AdapterSnapshot{},
		Adv:       Advanced{MetricAuto: true, MetricCustom: "10"},
		Ping:      PingState{Workers: 32, WorkersText: "32", Timeout: 1000, TimeoutText: "1000"},
		Sub:       SubnetState{Prefix: 24, PrefixText: "24"},
		Conflict:  ConflictState{Enabled: true},
		Diag:      DiagState{DNSArg: "www.baidu.com", InternetArg: "223.5.5.5", PortHost: "192.168.1.1", PortNum: "80"},
		Loading:   true,
		Snap:      newSnapshotState(),
	}
}

// NewShell is the app with nothing read yet: what main creates before the
// window exists, so the window shows at once and Start loads in the
// background. While Loading, writes are refused and the status bar says so.
func NewShell(dir, version string) *App { return newApp(dir, version) }

// Start loads everything in the background and applies each result on the
// UI thread: profiles (with the legacy import), the DHCP history, the
// computer name and the configuration histories are read in parallel, the
// adapters are listed once the history is applied — the first list records
// leases into it, and a save before the load would lose the protections the
// load sets up — and the form is adopted when the adapters and the computer
// name are both in. When the last part is applied Loading ends, the
// unfinished temporary configurations of the last run are announced, the
// tray menu is rebuilt and onLoaded runs, all on the UI thread. Without a
// window (tests) each result is applied as it arrives, on the reader's
// goroutine. A second Start is a no-op, during the load and after it.
func (a *App) Start(onLoaded func()) {
	a.mu.Lock()
	if a.loaded || a.starting {
		a.mu.Unlock()
		return
	}
	a.starting = true
	a.Loading = true
	a.startParts = 5
	a.onLoaded = onLoaded
	a.mu.Unlock()
	a.invalidateAll()

	profilesCh := make(chan profileLoad, 1)
	historyCh := make(chan historyResult, 1)
	hostCh := make(chan hostResult, 1)
	go func() { profilesCh <- a.loadProfiles() }()
	go func() { historyCh <- a.loadHistory() }()
	go func() { hostCh <- a.loadHost() }()
	// The configuration histories are files like the others: read in the
	// background, applied when read, never in the way of the first frame.
	go func() {
		histories, errs := a.readSnapshots()
		a.postStartup(func() { a.applySnapshots(histories, errs) })
	}()
	go func() {
		// The adapters wait for the history: the first list's leases are
		// recorded into it, and the store's protections for an unreadable
		// file only exist once it was loaded.
		h := <-historyCh
		a.postStartup(func() { a.applyHistory(h.history, h.err) })
		list, err := a.listAdapters()
		a.postStartup(func() {
			a.applyAdapterList(list, err)
			a.adoptWhenReady()
		})
	}()
	go func() {
		pl := <-profilesCh
		a.postStartup(func() { a.applyProfiles(pl) })
	}()
	go func() {
		h := <-hostCh
		a.postStartup(func() {
			a.applyHost(h.info, h.err)
			a.adoptWhenReady()
		})
	}()
}

// postStartup applies one startup part on the UI thread and counts it; the
// last part ends Loading. Without a window the part is applied at once, on
// the reader's goroutine — the applies take turns (startMu), so the parts
// never write over one another. After Shutdown nothing applies and nothing
// is counted: the startup is simply over.
func (a *App) postStartup(fn func()) {
	apply := func() {
		if a.isClosed() {
			return
		}
		a.startMu.Lock()
		fn()
		a.mu.Lock()
		a.startParts--
		last := a.startParts == 0
		a.mu.Unlock()
		a.startMu.Unlock()
		if last {
			a.finishLoad()
			if a.main != nil {
				a.RefreshTrayMenu()
			}
			a.catchUpAfterLoad()
			if a.onLoaded != nil {
				onLoaded := a.onLoaded
				a.onLoaded = nil
				onLoaded()
			}
			// Ready only once onLoaded ran, so a caller that waits for Ready
			// never sees the load without its callback.
			a.markLoaded()
		}
	}
	if a.main == nil {
		apply()
		return
	}
	a.post(apply)
}

// catchUpAfterLoad refreshes the adapters once when a change was noticed
// while the first load ran: the load's own list was read before it.
func (a *App) catchUpAfterLoad() {
	a.mu.Lock()
	pending := a.changeDuringLoad
	a.changeDuringLoad = false
	a.mu.Unlock()
	if pending {
		a.refreshAdaptersQuietly()
	}
}

// adoptWhenReady adopts the selected adapter into the form once the
// adapters and the computer name are both in; whichever arrives last does it.
func (a *App) adoptWhenReady() {
	if !a.adaptersIn || !a.hostIn {
		return
	}
	a.adoptInitialForm()
}

// finishLoad ends the startup: the status bar's default line, the
// unfinished temporary configurations of the last run announced over it,
// Loading off.
func (a *App) finishLoad() {
	a.mu.Lock()
	if a.status == "" {
		switch {
		case a.profilesErr != "":
			a.status = "✗ " + a.profilesErr
		case a.dhcpHistoryErr != "":
			a.status = "⚠ " + a.dhcpHistoryErr
		default:
			a.status = "就绪"
		}
	}
	a.Loading = false
	a.mu.Unlock()
	a.announceUnfinishedSnapshots()
	a.lastAdapterFP = adapterFingerprint(a.allAdapters)
	a.adapterGUID = a.currentAdapter().GUID
}

// markLoaded is the end of the synchronous load: Ready from here on. The
// background load marks it after onLoaded ran (postStartup), so a caller
// that waits for Ready never sees the load without its callback.
func (a *App) markLoaded() {
	a.mu.Lock()
	a.loaded = true
	a.mu.Unlock()
}

// loadProfiles reads the saved profiles and, when there are none and the
// batch script's history exists, imports it once. It touches nothing but
// the store, so it may run on any goroutine. After Shutdown the import does
// not run: it writes files, and the app is over.
func (a *App) loadProfiles() profileLoad {
	if a.src.profiles != nil {
		return a.src.profiles(a.store)
	}
	profiles, err := a.store.Load()
	pl := profileLoad{profiles: profiles}
	switch {
	case err != nil:
		pl.err = err.Error()
	case a.isClosed():
		// No import for an app that is shutting down.
	case a.store.ProfileFileMissing() && a.store.LegacyExists():
		pl.legacy = a.migrateLegacy()
	}
	return pl
}

// applyProfiles puts a profile load into the app: the profiles, the read
// error, and what the legacy import produced.
func (a *App) applyProfiles(pl profileLoad) {
	a.profiles = pl.profiles
	if pl.err != "" {
		a.profilesErr = pl.err
	}
	if pl.legacy.imported != nil {
		a.profiles = pl.legacy.imported
	}
	if pl.legacy.status != "" {
		a.mu.Lock()
		a.status = pl.legacy.status
		a.mu.Unlock()
	}
}

// migrateLegacy runs the one-time import of the batch script's ip_history.txt
// into a new ip.dat and reports how it went, line by line where it went
// wrong: a step that fails leaves the files as they were and is an error
// naming the backup kept; a rename of the old file that fails leaves the
// import in place and is a warning, since the next start finds ip.dat and
// does not import again; lines skipped or imported incomplete are counted
// and named, and such an import is a warning too, not a clean success. An
// old file with nothing in it is left alone, as before; one with lines but
// no importable record is left alone and said so. It touches nothing but
// the store, so it may run on any goroutine.
func (a *App) migrateLegacy() legacyImport {
	m, err := a.store.MigrateLegacy(time.Now())
	switch {
	case err != nil:
		return legacyImport{status: "✗ " + err.Error()}
	case len(m.Imported) == 0 && !m.Report.HasIssues():
		return legacyImport{}
	case len(m.Imported) == 0:
		return legacyImport{status: "⚠ ip_history.txt 没有可导入的记录（" + m.Report.Summary() + "），原文件未改动"}
	}
	imported := fmt.Sprintf("已从 ip_history.txt 导入 %d 条历史配置", len(m.Imported))
	mark := "✓ "
	if m.Report.HasIssues() {
		mark = "⚠ "
		imported += "（" + m.Report.Summary() + "）"
	}
	switch {
	case m.ArchiveErr != nil:
		// The import is in place but needs attention: always a warning.
		return legacyImport{imported: m.Imported, status: "⚠ " + imported + "，但归档原文件失败：" + m.ArchiveErr.Error() + "（原文件保留，不会重复导入）"}
	default:
		return legacyImport{imported: m.Imported, status: mark + imported + "，原文件已归档为 " + filepath.Base(m.Archived)}
	}
}

// importLegacy is migrateLegacy applied to the app.
func (a *App) importLegacy() {
	res := a.migrateLegacy()
	if res.imported != nil {
		a.profiles = res.imported
	}
	if res.status != "" {
		a.status = res.status
	}
}

// loadHistory reads the DHCP lease history from disk.
func (a *App) loadHistory() historyResult {
	if a.src.history != nil {
		h, err := a.src.history(a.store)
		return historyResult{history: h, err: err}
	}
	h, err := a.store.LoadDHCPHistory()
	return historyResult{history: h, err: err}
}

// applyHistory puts the history into the app and seeds the window's limit
// fields from it. A file that could not be read is reported in
// dhcpHistoryErr and the window, never in the way of starting the app.
func (a *App) applyHistory(h model.DHCPHistory, err error) {
	a.dhcpHistory = h
	if err != nil {
		a.dhcpHistoryErr = err.Error()
	} else {
		a.dhcpHistoryErr = ""
	}
	a.DHCPHist.AdapterFilter = dhcpAdapterFilterAll
	a.syncDHCPHistLimit()
}

// listAdapters reads the machine's adapters, classified and sorted.
func (a *App) listAdapters() ([]netcfg.Adapter, error) {
	if a.src.adapters != nil {
		return a.src.adapters()
	}
	return netcfg.List()
}

// applyAdapterList puts a fresh adapter list into the app, or the reason it
// could not be read; either way the adapters are in for the startup.
func (a *App) applyAdapterList(list []netcfg.Adapter, err error) {
	a.adaptersIn = true
	if err != nil {
		a.adaptersErr = err.Error()
		return
	}
	a.applyAdapters(list)
}

// loadHost reads the computer name and workgroup.
func (a *App) loadHost() hostResult {
	if a.src.host != nil {
		info, err := a.src.host()
		return hostResult{info: info, err: err}
	}
	info, err := hostsys.Current()
	return hostResult{info: info, err: err}
}

// applyHost puts the computer information into the app, or the reason it
// could not be read; either way it is in for the startup.
func (a *App) applyHost(info hostsys.Info, err error) {
	a.hostIn = true
	if err != nil {
		a.hostErr = err.Error()
		return
	}
	a.hostErr = ""
	a.host = info
}

// adoptInitialForm loads the selected adapter's live settings into the main
// form, the advanced tables and the subnet calculator, the way the first
// screen shows them; with no adapter the advanced tables follow the form.
func (a *App) adoptInitialForm() {
	a.adapterLabel = a.adapterChoice()
	if ad, ok := a.currentAdapterOK(); ok {
		a.Form.LoadFromAdapter(ad, a.host)
		a.loadAdvancedFromAdapter(ad)
	} else {
		a.loadAdvancedFromForm()
	}
	a.Sub.IP = a.Form.IP
	if a.Sub.IP == "" {
		a.Sub.IP = "192.168.1.10"
	}
	if p := model.MaskPrefix(a.Form.Mask); p >= 0 {
		a.Sub.Prefix = float64(p)
		a.Sub.PrefixText = strconv.Itoa(p)
	}
	a.recalcSubnet()
}

// Ready reports whether the first load is applied: until then the main
// window shows the loading state and every write is refused.
func (a *App) Ready() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.loaded && !a.Loading
}

// Shutdown closes the app for good: the network change watcher and the
// adapter wait stop, every refresh in flight becomes stale, and nothing that
// was still on its way — a startup part, a refresh sample, a late callback,
// a tray refresh — applies or writes afterwards. It is called when the main
// window closes and when the tray's quit runs.
func (a *App) Shutdown() {
	a.shutdownAppearance()
	a.mu.Lock()
	a.closed = true
	a.refreshGen++ // every refresh in flight is stale from here on
	a.mu.Unlock()
	a.fwShutdown()
	a.CancelApply()
	a.stopSnapshotTimer()
	a.cancelAdapterSync()
	a.stopNetworkWatch()
	if err := a.flushDHCPHistory(); err != nil {
		a.reportDHCPFlushFailure(err)
	}
}

// isClosed reports whether Shutdown ran.
func (a *App) isClosed() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.closed
}

// startNetworkWatch registers the change notifications and the poll. A
// source that cannot register is reported in the status bar; the poll runs
// all the same.
func (a *App) startNetworkWatch() {
	a.mu.Lock()
	if a.watching {
		a.mu.Unlock()
		return
	}
	a.watching = true
	a.mu.Unlock()
	onChange := func(ch netcfg.Change) { a.onNetworkChange(ch) }
	if a.src.changes != nil {
		stop, err := a.src.changes(onChange)
		a.mu.Lock()
		a.watchStop = stop
		a.mu.Unlock()
		if err != nil {
			a.setStatus("⚠ 网络变化通知注册失败，改为定时刷新：" + err.Error())
		}
		return
	}
	coalesce, poll := a.src.coalesce, a.src.poll
	if coalesce <= 0 {
		coalesce = defaultChangeCoalesce
	}
	if poll <= 0 {
		poll = defaultChangePoll
	}
	w := netcfg.NewWatcher(netcfg.IPHelperChanges(), netcfg.WatchOptions{Coalesce: coalesce, Poll: poll,
		Sample: a.stateFingerprint, OnChange: onChange})
	if err := w.Start(); err != nil {
		a.setStatus("⚠ 网络变化通知注册失败，改为定时刷新：" + err.Error())
	}
	a.mu.Lock()
	a.watchStop = func() error { w.Stop(); return nil }
	a.mu.Unlock()
}

// stopNetworkWatch unregisters the notifications and reports a cancellation
// that failed; late callbacks are ignored by the watcher, and nothing is
// refreshed after this.
func (a *App) stopNetworkWatch() {
	a.mu.Lock()
	stop, watching := a.watchStop, a.watching
	a.watchStop, a.watching = nil, false
	a.mu.Unlock()
	if stop == nil || !watching {
		return
	}
	if err := stop(); err != nil {
		a.setStatus("⚠ 网络变化通知注销失败：" + err.Error())
	}
}

// stateFingerprint is what the poll compares: the whole adapter list as the
// app shows it, with DNS servers and link state, so a change no notification
// carries still refreshes.
func (a *App) stateFingerprint() (string, error) {
	list, err := a.listAdapters()
	if err != nil {
		return "", err
	}
	return adapterFingerprint(list), nil
}

// onNetworkChange runs on the watcher's goroutine. After Shutdown it does
// nothing; during the first load it only notes that the machine moved — the
// load lists the adapters itself, and the screen is caught up once the load
// is done. An arrived interface invalidates the cached driver entries, a
// routing-table-only change asks the route window to redraw on the UI
// thread (the window map belongs to it), and anything else re-reads the
// adapters quietly, which keeps the user's unsubmitted edits.
func (a *App) onNetworkChange(ch netcfg.Change) {
	a.mu.Lock()
	watching, loading := a.watching, a.Loading
	if !watching || a.closed {
		a.mu.Unlock()
		return
	}
	if loading {
		a.changeDuringLoad = true
	}
	a.mu.Unlock()
	if loading {
		return
	}
	if ch.Device {
		netcfg.InvalidateClassCache()
	}
	a.postAffectingIf([]string{"main"}, func() bool {
		if a.fw.viewCtx == nil {
			return false
		}
		// 单纯路由变动不改变本地绑定或防火墙规则。接口、地址与轮询变化
		// 则必须使正在读取的旧策略失效，和手动刷新区分处理。
		if ch.Kinds == netcfg.ChangeRoute && !ch.Device && !ch.Polled {
			return false
		}
		a.fwReadPolicy()
		a.fwRefreshPage()
		return true
	})
	if ch.Kinds == netcfg.ChangeRoute {
		a.postAffecting([]string{"route"}, func() {})
		return
	}
	a.refreshAdaptersQuietly()
}

// adapterFingerprint is the state of an adapter list the app would redraw
// for: identity, link, addresses, gateways, DNS, DHCP flag and speed.
func adapterFingerprint(list []netcfg.Adapter) string {
	var b strings.Builder
	// The count first, so an empty list has a fingerprint of its own and is
	// never mistaken for "nothing measured yet".
	fmt.Fprintf(&b, "%d;", len(list))
	for _, ad := range list {
		fmt.Fprintf(&b, "%s|%s|%d|%v|%v|%v|%v|%v|%v|%v|%s|%d|%s|%t|%d|%d;", ad.Name, ad.GUID, ad.Index, ad.Up, ad.DHCP, ad.IPv4, ad.Masks,
			ad.Gateways, ad.DNS, ad.Category, ad.MAC, ad.LinkSpeedMbps, ad.DNSMode.Mode,
			ad.InterfaceMetric.Read, ad.InterfaceMetric.Automatic, ad.InterfaceMetric.Value)
		for _, gw := range ad.Gateways {
			metric, known := ad.GatewayMetrics[gw]
			fmt.Fprintf(&b, "%t:%d;", known, metric)
		}
	}
	return b.String()
}

// beginRefresh opens a refresh generation: results of an older generation
// are dropped, so a slow read never overwrites a newer one.
func (a *App) beginRefresh() uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.refreshGen++
	return a.refreshGen
}

// refreshCurrent reports whether gen is still the latest refresh.
func (a *App) refreshCurrent(gen uint64) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.refreshGen == gen
}

// refreshAdaptersQuietly re-reads the adapters off the UI thread and applies
// the sample on it without touching the status bar, for a change the
// watcher noticed: unsubmitted edits are kept, the selection survives a
// rename, and a sample that changes nothing redraws nothing. A sample of a
// generation that a newer refresh superseded is dropped. One read runs at a
// time: a change that arrives while one is in flight is remembered and read
// once more when it ends, so a storm never piles up reads.
func (a *App) refreshAdaptersQuietly() {
	if a.isClosed() {
		return
	}
	a.mu.Lock()
	if a.quietInFlight {
		a.quietPending = true
		a.mu.Unlock()
		return
	}
	a.quietInFlight = true
	a.mu.Unlock()
	go func() {
		for {
			gen := a.beginRefresh()
			list, err := a.listAdapters()
			if err == nil {
				a.postRefresh(gen, list, hostResult{}, false, false)
			}
			a.mu.Lock()
			if a.quietPending && !a.closed {
				a.quietPending = false
				a.mu.Unlock()
				continue
			}
			a.quietInFlight = false
			a.mu.Unlock()
			return
		}
	}()
}

// quietBusy reports whether a quiet refresh is reading right now or queued
// to; for the tests.
func (a *App) quietBusy() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.quietInFlight || a.quietPending
}

// postRefresh applies a refresh sample on the UI thread: only while gen is
// the latest refresh, and — unless forced — only when the sample differs
// from what the screen shows. A sample that is applied invalidates the main
// window and the windows that read the adapters, and rebuilds the tray menu
// when its content changed; a dropped or unchanged one touches nothing.
func (a *App) postRefresh(gen uint64, list []netcfg.Adapter, host hostResult, overwriteForm, force bool) {
	if a.isClosed() {
		return
	}
	apply := func() bool {
		if !a.refreshCurrent(gen) || a.isClosed() || a.isLoading() {
			return false
		}
		fp := adapterFingerprint(list)
		if !force && fp == a.lastAdapterFP {
			return false
		}
		if host.err != nil {
			a.hostErr = host.err.Error()
		}
		a.applyRefreshedData(list, host.info, overwriteForm)
		a.lastAdapterFP = fp
		a.RefreshTrayMenu()
		return true
	}
	windows := append([]string{"main"}, adapterWindows...)
	if a.main == nil {
		if apply() {
			a.invalidateWindows(windows...)
		}
		return
	}
	a.postAffectingIf(windows, apply)
}
