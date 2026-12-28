// Package ui draws the app and runs its actions: the main window, the advanced
// options, the presets, and the toolbox screens.
package ui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"netshift/internal/configsvc"
	"netshift/internal/hostsys"
	"netshift/internal/macaddr"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/pingfan"
	"netshift/internal/routing"
	"netshift/internal/store"
	"netshift/internal/subnet"
)

// Form is what the main window's controls hold.
type Form struct {
	Mode      int // address: 0 obtain automatically, 1 use the addresses below, 2 leave as it is
	IP        string
	Mask      string
	Gateway   string
	DNS1      string
	DNS2      string
	Computer  string
	Workgroup string
	MAC       string

	// DNSMode is the DNS choice apart from the address: automatic, manual
	// (the two servers below and the advanced list) or kept. Legacy, the zero
	// value, is how a form built without a choice reads — from the code and
	// from a form filled before the choice existed — and resolves to the old
	// behaviour: DNS from DHCP with DHCP, the servers with a static address.
	DNSMode model.Mode
}

// Form address modes.
const (
	formAddressAuto   = 0
	formAddressManual = 1
	formAddressKeep   = 2
)

// addressMode maps the form's address choice to a profile mode.
func addressMode(mode int) model.Mode {
	switch mode {
	case formAddressAuto:
		return model.ModeAuto
	case formAddressKeep:
		return model.ModeKeep
	}
	return model.ModeManual
}

// formAddressMode is the form's address choice for a profile mode.
func formAddressMode(m model.Mode) int {
	switch m {
	case model.ModeAuto:
		return formAddressAuto
	case model.ModeKeep:
		return formAddressKeep
	}
	return formAddressManual
}

// DNSChoice is the DNS mode the form shows: its own, or — for a form
// carrying no choice — automatic, which is what the old form meant when the
// address is automatic; a static address with servers is manual.
func (f Form) DNSChoice() model.Mode {
	if f.DNSMode.IsKnown() {
		return f.DNSMode
	}
	if f.Mode != formAddressAuto && (strings.TrimSpace(f.DNS1) != "" || strings.TrimSpace(f.DNS2) != "") {
		return model.ModeManual
	}
	return model.ModeAuto
}

// Profile turns the form into a profile for adapter.
func (f Form) Profile(name, location, adapter string) model.Profile {
	p := model.Profile{Name: name, Location: location, Adapter: adapter}
	p.DHCP = f.Mode == formAddressAuto
	p.AddressMode = addressMode(f.Mode)
	p.DNSMode = f.DNSMode
	if f.Mode == formAddressManual {
		if v := strings.TrimSpace(f.IP); v != "" {
			p.IPv4 = []string{v}
		}
		if v := strings.TrimSpace(f.Mask); v != "" {
			p.Masks = []string{v}
		}
		if v := strings.TrimSpace(f.Gateway); v != "" {
			p.Gateways = []model.Gateway{{Addr: v}}
		}
	}
	if v := strings.TrimSpace(f.DNS1); v != "" {
		p.DNS = append(p.DNS, v)
	}
	if v := strings.TrimSpace(f.DNS2); v != "" {
		p.DNS = append(p.DNS, v)
	}
	p.Computer = strings.TrimSpace(f.Computer)
	p.Workgroup = strings.TrimSpace(f.Workgroup)
	p.MAC = strings.TrimSpace(f.MAC)
	return p
}

// LoadFrom fills the form from a profile.
func (f *Form) LoadFrom(p model.Profile) {
	f.Mode = formAddressMode(p.EffectiveAddressMode())
	f.DNSMode = p.EffectiveDNSMode()
	f.IP = p.PrimaryIP()
	f.Mask = p.PrimaryMask()
	f.Gateway = p.PrimaryGateway()
	f.DNS1 = p.PrimaryDNS()
	f.DNS2 = p.SecondaryDNS()
	f.Computer = p.Computer
	f.Workgroup = p.Workgroup
	f.MAC = p.MAC
}

// LoadFromAdapter fills the form with what the adapter has now.
func (f *Form) LoadFromAdapter(a netcfg.Adapter, host hostsys.Info) {
	if a.DHCP {
		f.Mode = formAddressAuto
	} else {
		f.Mode = formAddressManual
	}
	f.IP = a.CurrentIP()
	f.Mask = ""
	if len(a.Masks) > 0 {
		f.Mask = a.Masks[0]
	}
	f.Gateway = ""
	if len(a.Gateways) > 0 {
		f.Gateway = a.Gateways[0]
	}
	f.DNS1, f.DNS2 = "", ""
	if len(a.DNS) > 0 {
		f.DNS1 = a.DNS[0]
	}
	if len(a.DNS) > 1 {
		f.DNS2 = a.DNS[1]
	}
	// The DNS choice apart from the address: what was read from Windows when
	// it was; otherwise the one the old form meant, so the radios always show
	// a selection — DNS from DHCP with DHCP, the servers otherwise.
	f.DNSMode = a.DNSMode.Mode
	if !f.DNSMode.IsKnown() {
		f.DNSMode = f.DNSChoice()
	}
	f.Computer = host.Name
	f.Workgroup = host.Workgroup
	f.MAC = macaddr.Format(a.MAC)
}

// AddressRow is one editable entry of the advanced options tables.
type AddressRow struct {
	Value  string // IP, gateway or DNS server
	Mask   string // subnet mask, for the IP table
	Metric string // metric, for the gateway table
}

// Advanced is the state of the advanced options window.
type Advanced struct {
	Tab          int
	LastTab      int
	IPs          []AddressRow
	GWs          []AddressRow
	DNS          []AddressRow
	Draft        AddressRow
	MetricAuto   bool
	MetricCustom string
	PageOnly     bool

	// MetricMode is what the advanced page asks to do with the interface
	// metric: keep it (the default — an unknown or untouched page changes
	// nothing), let Windows compute it, or set MetricCustom. MetricAuto stays
	// in step with it for callers that know only the boolean.
	MetricMode model.Mode
	// MetricRead is the adapter's interface metric as last read from Windows
	// (ReadInterfaceMetric, on demand from the 其他功能 page); unread until
	// then, so the page can say 未知 rather than show a guess. MetricReadGen
	// counts the reads so a late answer for an earlier adapter or an earlier
	// read is dropped.
	MetricRead    netcfg.InterfaceMetric
	MetricReadGen uint64
}

// MetricSetting is the interface metric the advanced page asks for: keep,
// automatic, or the custom value (an unparseable custom value is manual with
// 0, which Validate reports by name).
func (a *App) MetricSetting() model.MetricSetting {
	switch a.Adv.MetricMode {
	case model.ModeAuto:
		return model.MetricSetting{Mode: model.ModeAuto}
	case model.ModeManual:
		value, _ := strconv.Atoi(strings.TrimSpace(a.Adv.MetricCustom))
		return model.MetricSetting{Mode: model.ModeManual, Value: value}
	}
	return model.MetricSetting{}
}

// setAdvancedMetric puts the page's metric choice and its value in step.
func (a *App) setAdvancedMetric(setting model.MetricSetting) {
	a.Adv.MetricMode = setting.Effective()
	if a.Adv.MetricMode == model.ModeLegacy {
		a.Adv.MetricMode = model.ModeKeep
	}
	a.Adv.MetricCustom = ""
	if a.Adv.MetricMode == model.ModeManual {
		a.Adv.MetricCustom = strconv.Itoa(setting.Value)
	}
	a.Adv.MetricAuto = a.Adv.MetricMode != model.ModeManual
}

// Presets is the state of the presets window. The editor works on a complete
// profile: Draft is the loaded profile as cloned, keeping the adapter, usage
// and update time the next save carries over; IPs, GWs and DNS hold every
// address, gateway and DNS server of the profile as rows; and Edit, the basic
// form, shows and edits the first address, the first gateway and the first two
// DNS servers. The other rows are the profile's additional entries, which the
// form has no field for and a save must keep (see commitEditor).
type Presets struct {
	Query      string
	Selected   int
	EditingOld string // original name of the selected profile, for in-place rename
	Pick       int
	Name       string
	Location   string
	Edit       Form
	Dirty      bool

	Draft model.Profile
	IPs   []AddressRow // every static address with its mask; row 0 is the form's
	GWs   []AddressRow // every gateway with its metric text; row 0 is the form's
	DNS   []AddressRow // every DNS server; rows 0 and 1 are the form's

	ListsOpen     bool        // the advanced lists are expanded under the basic form
	ListsTab      int         // 0: addresses, 1: gateways, 2: DNS servers
	ListsLastTab  int         // the tab of the previous frame, to clear the add row on a change
	ListsDraft    AddressRow  // the add row of the advanced lists
	MetricValue   string      // the interface metric text of the editor, applied when the metric is manual
	ConfirmDelete bool        // the delete confirmation is open
	DeleteTarget  string      // the profile it names and removes: the selected profile's original name
	ConflictOpen  bool        // the name-conflict dialog is open
	Pending       *presetSave // the save waiting for that dialog's answer

	// Management, filtering and preferences (preset_state_ext.go,
	// preset_manage.go, preset_recommend.go). Prefs and Rec live in the
	// independent profile_preferences and recommendations namespaces of
	// settings.json; the function seams are optional and nil means a.store.
	TypeFilter      string
	OnlyFavorites   bool
	OnlyPinned      bool
	GroupByLocation bool
	BatchMode       bool
	BatchLocation   string
	Checked         map[string]bool
	Note            string
	ColorLabel      string
	SortLabel       string
	PrefsLoaded     bool
	PrefsErr        string
	Prefs           model.ProfilePreferences
	PrefsLoad       func() (model.ProfilePreferences, error)
	PrefsSave       func(model.ProfilePreferences) error
	RecLoaded       bool
	RecErr          string
	Rec             model.RecommendationState
	RecLoad         func() (model.RecommendationState, error)
	RecSave         func(model.RecommendationState) error
	RecOpen         bool
	RecEnv          recommendationEnvironment
	RecKey          string
	RecErrLive      string
	RecItems        []recommendationItem
	RecSources      recommendationSources
}

// presetSave is a save the conflict dialog holds until the user chooses.
type presetSave struct {
	profile model.Profile
	oldName string // the entry an in-place save replaces; "" for a new profile
	asNew   bool
}

// SubnetState is the subnet calculator's state.
type SubnetState struct {
	IP          string
	Prefix      float64
	PrefixText  string
	MaskText    string
	Manual      bool
	MaskEditing bool
	Info        subnet.Info
	Note        string
	Err         string

	MemberIP  string
	CompareIP string
	PairA     string
	PairB     string

	SplitPrefixText string
	SplitResults    []subnet.Info
	SplitPage       int
	SplitNote       string
	SplitErr        string

	RangeStart string
	RangeEnd   string
	RangeCIDRs []string
	RangeNote  string
	RangeErr   string

	Recent           []store.SubnetRecent
	RecentLoaded     bool
	RecentReadFailed bool
	RecentErr        string
	RecentLoad       func() (store.SubnetPrefs, error)
	RecentSave       func(store.SubnetPrefs) error
}

// PingState is the C-class ping screen's state.
type PingState struct {
	Prefix       string
	Workers      int
	WorkersText  string
	Timeout      float64 // milliseconds
	TimeoutText  string
	State        [256]int // 0 unknown, 1 online, 2 offline
	RTT          [256]int
	Running      bool
	Done         int
	Online       int
	SelectedHost int // last clicked host octet (1..254)
	cancel       context.CancelFunc
}

// RouteState is the split-routing screen's state.
type RouteState struct {
	Tab            int // 0: split-route config, 1: IPv4 route table manager
	Adapter        string
	Net            string // the custom-add field; also the single-network form when Targets is empty
	Mask           string
	Targets        []routing.Target // the selected destination networks, any number
	Gateway        string
	NetChoice      string
	MaskChoice     string
	KeepDefault    bool
	Persist        bool
	Preview        []string
	Output         string
	Entries        []routing.RouteEntry
	Filter         string
	OnlyPersistent bool
	ShowRawOutput  bool
	Err            string
	Done           bool

	// Steps is the plan checked against the routing table in Entries, and
	// PlanStamp the fingerprint 执行 must find again; both are empty until a
	// table was read, when the preview is the plan's plain commands and 执行
	// asks for confirmation of the checked plan first. Pending is the plan
	// after the table changed, shown for a second confirmation. Last is the
	// last run's result, LastUndo the last undo's, LogErr a log write that
	// failed, and Undo what the last run left for 撤销上次分流, behind
	// ConfirmUndo. previewGen counts the previews: a result arriving from the
	// background may only refresh the preview of the generation it left.
	Steps       []routing.Step
	PlanStamp   string
	TableAt     time.Time
	Pending     *routing.Assessment
	Last        *routing.Run
	LastUndo    *routing.Run
	LogErr      error
	Undo        *routing.UndoRecord
	ConfirmUndo bool
	previewGen  uint64

	// run, readTable, local, ifIndex and liveAdapters are what the commands,
	// the table reads, the address list, the netsh interface-index fallback
	// and the pre-write adapter read go through; nil means the real ones.
	// Tests stand in here.
	run          routing.Runner
	readTable    func() (string, error)
	local        func() []routing.LocalAddress
	ifIndex      func(netcfg.Adapter) int
	liveAdapters func() ([]netcfg.Adapter, error)
}

// DHCPHistoryState is the DHCP lease history window's state.
type DHCPHistoryState struct {
	Query         string
	AdapterFilter string // "全部网卡" or the name of one adapter
	LimitText     string // the limit field; the effective one is dhcpHistory's
	Unlimited     bool   // the 无限制 box
	ConfirmClear  bool   // the 清空历史 confirmation is open

	// Display and edit state of the enhanced history (schema 2).
	MergeSameConfig bool   // 合并同配置展示: one row per adapter identity + lease configuration
	FavoritesOnly   bool   // 只看收藏
	detailKey       string // 展开的租约详情跟随记录，不随筛选后的行号移动。
	NoteEditKey     string // Key of the record whose note is being edited
	NoteText        string // the note editor's draft
	PendingExport   string // the chosen export file waiting for overwrite confirmation
	ConfirmExport   bool   // the overwrite confirmation of PendingExport is open
	exporting       bool
	exportSnapshot  *dhcpExportFile

	// The list shows one page of dhcpHistoryPageSize rows at a time. Page is
	// reset to 0 when the query or the filter it was set for changes, and
	// clamped to the last page when the list shrinks.
	Page       int
	pageQuery  string
	pageFilter string
	pageMerge  bool
	pageFav    bool
}

// App is the whole application state.
type App struct {
	store *store.Store

	// allAdapters is every adapter the machine has, classified and sorted;
	// adapters is what the dropdown shows: allAdapters minus the virtual and
	// VPN adapters while they are hidden.
	allAdapters  []netcfg.Adapter
	adapters     []netcfg.Adapter
	adaptersErr  string
	adapter      string
	adapterLabel string // value bound to the adapter select

	ShowVirtualVPN     bool // virtual and VPN adapters are listed; hidden by default
	HiddenVirtualCount int  // how many virtual/VPN adapters the filter hides
	VirtualFallback    bool // no physical adapter exists, so all are listed
	ConfirmShowVirtual bool // the ask-before-showing dialog is open

	host        hostsys.Info
	hostErr     string
	profiles    []model.Profile
	profilesErr string
	elevated    bool

	Form     Form
	Adv      Advanced
	Pre      Presets
	Sub      SubnetState
	Ping     PingState
	Route    RouteState
	Overview OverviewState
	Wizard   RouteWizardState
	Conflict ConflictState
	Diag     DiagState
	SysNet   SysNetState
	fw       firewallWorkspace

	// dhcpHistory is the DHCP lease history, loaded before the adapters so the
	// first adapter list can be recorded into it; dhcpHistoryErr says why the
	// file could not be read, if it could not.
	dhcpHistory    model.DHCPHistory
	dhcpHistoryErr string
	DHCPHist       DHCPHistoryState

	// DHCP history persistence: dhcpVersion is the latest mutation's version,
	// dhcpPersisted the last snapshot known to be on disk, and
	// dhcpAsyncForTests lets tests exercise the asynchronous writer without a
	// window. In production the writer runs off the UI thread whenever a
	// main window exists.
	dhcpVersion       uint64
	dhcpPersisted     model.DHCPHistory
	dhcpAsyncForTests bool
	dhcpResultMu      sync.Mutex
	dhcpResults       []func()

	// dhcpWaitAdapter names the adapter whose lease a background DHCP wait is
	// following (dhcpWaitGen is that wait's generation): the passive recorder
	// leaves it alone until the wait is over, so the stale static address of
	// the first sample never passes for a lease and the lease is recorded once,
	// by the wait, with the reason the user switched.
	dhcpWaitAdapter string
	dhcpWaitGen     uint64

	snapshots map[string]AdapterSnapshot

	// Snap is the configuration history: the records per adapter GUID, the
	// history window's state and the temporary configurations' timer. The
	// in-memory snapshots above stay the main window's one-click rollback.
	Snap      SnapshotState
	quitArmed bool // the close and before-quit prompts are registered

	// Apply is the unified apply path's state: the write scheduler and the
	// plan awaiting confirmation in the preview dialog (apply_state.go).
	Apply ApplyState
	// Env is the network environments window's state: the named
	// multi-adapter environments, exit records, editor draft, combined
	// preview and last report (environment_state.go).
	Env EnvironmentState
	// Appearance is the appearance settings window's state and the active
	// palette/system-probe boundary (appearance_state.go).
	Appearance AppearanceState
	// Locale is the interface-language state (locale.go).
	Locale          LocaleState
	DataLocation    store.DataLocation
	confirmDataMove bool
	// Transfer is the local backup and import preview window's state (transfer_state.go).
	Transfer TransferState
	Launch   LaunchState
	// IPv6 is the IPv6 address and DNS window's state (ipv6_state.go).
	IPv6 IPv6State

	// work holds the main window's per-GUID drafts and responsive layout
	// state, paste the smart paste preview, and keys the form undo stack.
	work  workspaceState
	paste PasteState
	keys  keyboardState

	LogText        string
	Log            LogState
	ConfirmRestart bool

	status  string
	notices map[string]pendingActionNotice
	version string
	busy    int
	mu      sync.Mutex

	// syncGen changes whenever a background adapter wait is superseded;
	// syncCancel stops the wait that is still running.
	syncGen    uint64
	syncCancel context.CancelFunc

	main   *mygo.Window
	tray   *mygo.Tray
	wins   map[string]*mygo.Window
	loaded bool

	// Loading is the startup state: true from NewShell until Start applied
	// the last part. Writes are refused and the status bar spins while it
	// lasts. The synchronous New never shows it.
	Loading bool
	// starting, startParts, adaptersIn and hostIn coordinate Start's parts;
	// onLoaded runs once the last part is applied.
	starting    bool
	startParts  int
	adaptersIn  bool
	hostIn      bool
	onLoaded    func()
	adapterGUID string // the selected adapter's GUID: the selection survives a rename

	// src stands in for the machine reads in tests; nil fields mean the real
	// reads (see startup.go).
	src dataSources

	// closed is set by Shutdown: after it nothing applies, writes or posts —
	// not a refresh, a startup part, a late callback or a tray menu.
	closed bool
	// startMu serializes the startup parts' applies, which without a window
	// run on the readers' goroutines.
	startMu sync.Mutex
	// quietInFlight and quietPending bound the quiet refreshes to one read at
	// a time, with one more for what arrived meanwhile.
	quietInFlight    bool
	quietPending     bool
	changeDuringLoad bool // a change noticed while the first load ran: refreshed once it is done
	// switchedFrom names the adapter the selection had to leave because it
	// was gone; the draft typed for it is not carried to the next one.
	switchedFrom string

	// refreshGen opens a generation per refresh so a slow sample never
	// overwrites a newer one; lastAdapterFP is what the screen shows.
	refreshGen      uint64
	lastAdapterFP   string
	watching        bool
	watchStop       func() error
	lastInvalidated []string // the windows the last post invalidated, for tests

	// trayFP is the tray menu's content fingerprint: the menu is rebuilt only
	// when it changes; menuBuilds counts the builds; setTrayMenu is where the
	// menu goes (the tray's SetMenu, or a test's stand-in).
	trayFP      string
	menuBuilds  int
	setTrayMenu func(*mygo.Menu)
}

// New prepares the app: it reads the adapters, the computer name and the saved
// profiles, and imports the batch script's history once — synchronously, for
// tests and callers that want the data at once. The window path builds the
// app with NewShell and loads in the background with Start.
func New(dir, version string) *App {
	a := newApp(dir, version)
	a.load()
	// The configuration history comes after the adapters: the start finds
	// the temporary configurations the last run left unfinished, and the
	// window compares them with the adapters as they are now.
	a.loadSnapshots()
	a.announceUnfinishedSnapshots()
	return a
}

// load reads everything synchronously: profiles (and the legacy import), the
// DHCP history, the adapters — the first list records the machine's leases
// into the history, so the history comes first — the computer name, then
// the form. The loaders and appliers are the ones Start uses in the
// background (startup.go), so both paths load the same way.
func (a *App) load() {
	a.applyProfiles(a.loadProfiles())
	h := a.loadHistory()
	a.applyHistory(h.history, h.err)
	a.applyAdapterList(a.listAdapters())
	host := a.loadHost()
	a.applyHost(host.info, host.err)
	a.adoptInitialForm()
	a.finishLoad()
	a.markLoaded()
}

// Store returns the app's file store.
func (a *App) Store() *store.Store { return a.store }

// SetMainWindow tells the app which window to post background results to,
// and — when there is one — starts watching the machine's network changes so
// the window follows them; a closed window stops the watcher and the
// adapter wait, so their updates never run against a destroyed window. It
// also arms the exit question: closing the window or quitting with
// temporary configurations pending asks first (RequestQuit), and the
// answer lets the close and the quit through.
func (a *App) SetMainWindow(w *mygo.Window) {
	a.main = w
	if w == nil {
		a.stopNetworkWatch()
		return
	}
	w.OnClosed(func() { a.Shutdown() })
	w.OnHide(a.fwSuspend)
	w.OnMinimize(a.fwSuspend)
	w.OnShow(a.fwResume)
	w.OnRestore(a.fwResume)
	a.armQuitPrompts(w)
	a.startNetworkWatch()
	a.consumePendingLaunchWake()
}

// armQuitPrompts is the exit question's wiring: the main window's close and
// the application's quit are held while temporary configurations are
// pending, until the user answers in the main view; the answer then runs
// the close or the quit that was asked for, with ExitApproved set so the
// prompts let it through.
func (a *App) armQuitPrompts(w *mygo.Window) {
	if a.quitArmed {
		return
	}
	a.quitArmed = true
	w.OnClose(func(e *mygo.CloseEvent) {
		if a.ExitApproved() {
			return
		}
		a.launchEnsureLoaded()
		if a.Launch.Elevating {
			e.PreventDefault()
			return
		}
		if a.mainCloseShouldHide() {
			e.PreventDefault()
			a.hideMainToTray()
			return
		}
		if a.fwHoldExit(w.Close) {
			e.PreventDefault()
			return
		}
		if !a.needsQuitDecision() {
			return
		}
		e.PreventDefault()
		a.RequestQuit(w.Close)
	})
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		if a.Launch.Elevating && !a.ExitApproved() {
			e.PreventDefault()
			return
		}
		if !a.ExitApproved() && a.fwHoldExit(a.quitApp) {
			e.PreventDefault()
			return
		}
		if a.ExitApproved() || !a.needsQuitDecision() {
			return
		}
		e.PreventDefault()
		a.RequestQuit(a.quitApp)
	})
}

// quitApp is the real quit behind the exit question, what the tray's
// 退出程序 does once the answer let it: shut down, drop the tray, quit.
func (a *App) quitApp() {
	a.Shutdown()
	if a.tray != nil {
		a.tray.Destroy()
		a.tray = nil
	}
	a.Launch.TrayUsable = false
	mygo.App.Quit()
}

// Version returns the version string shown in the status bar.
func (a *App) Version() string { return a.version }

// IdealMainSize calculates the recommended main window width & height in DIPs
// so that the longest visible network adapter label fits completely in the
// dropdown without ellipsis truncation. Hidden virtual adapters (VMware
// Network Adapter VMnet8 and the like) do not count, or they would stretch
// the window for names the user never sees.
func (a *App) IdealMainSize() (int, int) {
	const (
		minWantW = 1020
		wantH    = 620
	)
	var maxTextPx float64
	for _, ad := range a.adapters {
		w := estimateLabelWidthDIP(ad.Label())
		if w > maxTextPx {
			maxTextPx = w
		}
	}
	// Left panel inner chrome: panelPad*2 (26) + labelW (88) + gaps (18) +
	// select padding/chevron (56) + refresh button (92) = 280 DIP.
	// Outer window chrome + gap + full-width right column: 28 + 14 + 420 = 462 DIP.
	neededW := int(maxTextPx) + 280 + 462
	if neededW < minWantW {
		neededW = minWantW
	}
	return neededW, wantH
}

func estimateLabelWidthDIP(s string) float64 {
	var px float64
	for _, r := range s {
		if r > 0x7f {
			px += 14.5
		} else if r >= 'A' && r <= 'Z' || r == 'm' || r == 'w' {
			px += 9.5
		} else {
			px += 7.8
		}
	}
	return px
}

// refreshAdapters re-reads the adapter list and keeps the selection.
func (a *App) refreshAdapters() {
	a.applyAdapterList(a.listAdapters())
}

// applyAdapters takes the complete, sorted adapter list and derives the
// visible one from it and ShowVirtualVPN, keeping the selection when it is
// still visible — by GUID first, so an adapter that was renamed is followed
// wherever its name went and a name another interface took is not mistaken
// for it; by name only when the GUIDs do not tell — and falling back to the
// first visible adapter otherwise. A selection that had to move is recorded
// in switchedFrom: the draft typed for the vanished adapter is not the next
// one's.
func (a *App) applyAdapters(list []netcfg.Adapter) {
	a.adaptersErr = ""
	a.allAdapters = list
	visible, hidden := netcfg.FilterAdapters(list, a.ShowVirtualVPN)
	a.adapters = visible
	a.HiddenVirtualCount = hidden
	// Every adapter hidden would leave an empty dropdown: FilterAdapters then
	// hands back the whole list, which the user should be told about. The
	// whole list comes back only in that case, so compare lengths, not the
	// visible and hidden counts, which can happen to be equal.
	a.VirtualFallback = !a.ShowVirtualVPN && hidden > 0 && len(visible) == len(list)
	previous := a.adapter
	kept := false
	if a.adapterGUID != "" {
		for _, ad := range visible {
			if ad.GUID != "" && ad.GUID == a.adapterGUID {
				a.adapter = ad.Name
				kept = true
				break
			}
		}
	}
	if !kept && a.adapter != "" {
		for _, ad := range visible {
			if ad.Name == a.adapter && (ad.GUID == "" || a.adapterGUID == "") {
				kept = true
				break
			}
		}
	}
	if !kept {
		if len(visible) > 0 {
			a.adapter = visible[0].Name
		} else {
			a.adapter = ""
		}
		if previous != "" {
			a.switchedFrom = previous
		}
	}
	if ad, ok := a.currentAdapterOK(); ok {
		a.adapterGUID = ad.GUID
	} else {
		a.adapterGUID = ""
	}
	a.adapterLabel = a.adapterChoice()
	// Every list that reaches the app is a chance to pick up a lease: an
	// unchanged lease adds nothing, a new one is recorded once.
	a.recordDHCPFromAdapters(list, "自动检测", "")
}

func (a *App) refreshHost() {
	h := a.loadHost()
	a.applyHost(h.info, h.err)
}

// currentAdapter returns the selected adapter from the in-memory cache, or zero value.
// Never performs Win32/registry I/O so it is safe to call every frame.
func (a *App) currentAdapter() netcfg.Adapter {
	ad, _ := a.currentAdapterOK()
	return ad
}

func (a *App) currentAdapterOK() (netcfg.Adapter, bool) {
	for _, ad := range a.adapters {
		if ad.Name == a.adapter {
			return ad, true
		}
	}
	return netcfg.Adapter{}, false
}

// adapterNames returns the labels shown in the adapter select.
func (a *App) adapterNames() []string {
	out := make([]string, 0, len(a.adapters))
	for _, ad := range a.adapters {
		out = append(out, ad.Label())
	}
	return out
}

// adapterChoice returns the label of the selected adapter from cached list.
func (a *App) adapterChoice() string {
	if ad, ok := a.currentAdapterOK(); ok {
		return ad.Label()
	}
	return a.adapter
}

// selectAdapterByLabel sets the selection from a label the select returned,
// remembering the adapter's GUID so the selection survives a rename.
func (a *App) selectAdapterByLabel(label string) {
	for _, ad := range a.adapters {
		if ad.Label() == label {
			if ad.Name != a.adapter || ad.GUID != a.adapterGUID {
				a.saveCurrentDraft()
				a.cancelAdapterSync()
				a.adapter = ad.Name
				a.adapterGUID = ad.GUID
				a.adapterLabel = ad.Label()
				msg := "已切换网卡：" + ad.Name
				if a.restoreDraftFor(ad) {
					msg += "（已恢复该网卡未提交的草稿）"
				}
				a.setStatus(msg)
			}
			return
		}
	}
}

// adoptAdapter loads ad's live settings into the main form, the advanced
// tables and the subnet calculator.
func (a *App) adoptAdapter(ad netcfg.Adapter) {
	a.switchedFrom = ""
	a.Form.LoadFromAdapter(ad, a.host)
	a.loadAdvancedFromAdapter(ad)
	a.Sub.IP = ad.CurrentIP()
	if a.Sub.IP == "" {
		a.Sub.IP = "192.168.1.10"
	}
	if p := model.MaskPrefix(a.Form.Mask); p >= 0 {
		a.Sub.Prefix = float64(p)
		a.Sub.PrefixText = strconv.Itoa(p)
	}
	a.recalcSubnet()
	a.resetFormUndo()
}

// virtualToggleButtonLabel is the text of the virtual/VPN switch in the
// hardware panel.
func (a *App) virtualToggleButtonLabel() string {
	switch {
	case a.ShowVirtualVPN:
		return tr("main.virtual.hide")
	case a.VirtualFallback:
		return fmt.Sprintf("%s (%d)", tr("main.virtual.only"), a.HiddenVirtualCount)
	case a.HiddenVirtualCount > 0:
		return fmt.Sprintf("%s (%d)", tr("main.virtual.show"), a.HiddenVirtualCount)
	default:
		return tr("main.virtual.hidden")
	}
}

// toggleVirtualVPN is the switch's click: one step hides the virtual and VPN
// adapters, showing them again goes through a confirmation first.
func (a *App) toggleVirtualVPN() {
	if a.ShowVirtualVPN {
		a.hideVirtualVPN()
		return
	}
	a.ConfirmShowVirtual = true
}

// showVirtualVPN adds the virtual and VPN adapters to the dropdown, behind
// the physical ones, and refreshes the list from the machine in the
// background when the window is up.
func (a *App) showVirtualVPN() {
	// Count before applyAdapters: showing them clears HiddenVirtualCount.
	count := 0
	for _, ad := range a.allAdapters {
		if ad.VirtualOrVPN {
			count++
		}
	}
	a.ShowVirtualVPN = true
	a.applyAdapters(a.allAdapters)
	a.RefreshTrayMenu()
	if count == 0 {
		a.setActionStatus("main", nsLabel("虚拟网卡", "Virtual adapters"), "✓ 已开启显示虚拟/VPN 网卡（当前未检测到虚拟/VPN 网卡）")
	} else {
		a.setActionStatus("main", nsLabel("虚拟网卡", "Virtual adapters"), fmt.Sprintf("✓ 已将 %d 个虚拟/VPN 网卡加入适配器列表", count))
	}
	a.reloadAdaptersQuietly()
}

// hideVirtualVPN removes the virtual and VPN adapters at once. An adapter of
// theirs that was selected is replaced by the first visible one, whose
// settings are loaded into the form.
func (a *App) hideVirtualVPN() {
	before := a.adapter
	a.ShowVirtualVPN = false
	a.applyAdapters(a.allAdapters)
	if a.adapter != before {
		if ad, ok := a.currentAdapterOK(); ok {
			a.cancelAdapterSync()
			a.adoptAdapter(ad)
		}
	}
	a.RefreshTrayMenu()
	switch {
	case a.VirtualFallback:
		a.setActionStatus("main", nsLabel("虚拟网卡", "Virtual adapters"), "⚠ 当前未检测到物理网卡，暂保留全部虚拟/VPN 网卡以便配置")
	case a.HiddenVirtualCount == 0:
		a.setActionStatus("main", nsLabel("虚拟网卡", "Virtual adapters"), "✓ 已开启屏蔽虚拟/VPN 网卡（当前无虚拟/VPN 网卡）")
	default:
		a.setActionStatus("main", nsLabel("虚拟网卡", "Virtual adapters"), fmt.Sprintf("✓ 已一键屏蔽 %d 个虚拟/VPN 网卡", a.HiddenVirtualCount))
	}
}

// reloadAdaptersQuietly re-reads the adapter list off the UI thread and feeds
// it to applyRefreshedData without touching the status bar, for changes that
// just made the list itself stale (the virtual/VPN switch was flipped). A
// sample a newer refresh superseded is dropped.
func (a *App) reloadAdaptersQuietly() {
	if a.main == nil {
		return
	}
	a.refreshAdaptersQuietly()
}

// loadAdvancedFromAdapter seeds the advanced tables with all live addresses of ad
// and the metric page with the adapter's interface metric when it was read;
// the reading of another adapter does not carry over.
func (a *App) loadAdvancedFromAdapter(ad netcfg.Adapter) {
	a.loadAdvancedAddresses(ad)
	a.loadAdvancedDNS(ad)
	// 完整加载网卡时清除上张卡的写入意图，系统读数和待修改的值分别保存。
	a.Adv.MetricReadGen++
	a.setAdvancedMetric(model.MetricSetting{Mode: model.ModeKeep})
	a.Adv.MetricRead = ad.InterfaceMetric
	if !a.Adv.MetricRead.Read {
		a.Adv.MetricRead = netcfg.InterfaceMetric{}
	}
}

func (a *App) loadAdvancedAddresses(ad netcfg.Adapter) {
	a.Adv.IPs = nil
	a.Adv.GWs = nil
	for i, ip := range ad.IPv4 {
		mask := ""
		if i < len(ad.Masks) {
			mask = ad.Masks[i]
		}
		a.Adv.IPs = append(a.Adv.IPs, AddressRow{Value: ip, Mask: mask})
	}
	for _, gw := range ad.Gateways {
		a.Adv.GWs = append(a.Adv.GWs, AddressRow{Value: gw})
	}
}

func (a *App) loadAdvancedDNS(ad netcfg.Adapter) {
	a.Adv.DNS = nil
	for _, d := range ad.DNS {
		a.Adv.DNS = append(a.Adv.DNS, AddressRow{Value: d})
	}
}

// loadAdvancedFromForm seeds the advanced tables from the main form.
func (a *App) loadAdvancedFromForm() {
	a.Adv.IPs = nil
	a.Adv.GWs = nil
	a.Adv.DNS = nil
	if strings.TrimSpace(a.Form.IP) != "" {
		a.Adv.IPs = append(a.Adv.IPs, AddressRow{Value: strings.TrimSpace(a.Form.IP), Mask: strings.TrimSpace(a.Form.Mask)})
	}
	if strings.TrimSpace(a.Form.Gateway) != "" {
		a.Adv.GWs = append(a.Adv.GWs, AddressRow{Value: strings.TrimSpace(a.Form.Gateway)})
	}
	if strings.TrimSpace(a.Form.DNS1) != "" {
		a.Adv.DNS = append(a.Adv.DNS, AddressRow{Value: strings.TrimSpace(a.Form.DNS1)})
	}
	if strings.TrimSpace(a.Form.DNS2) != "" {
		a.Adv.DNS = append(a.Adv.DNS, AddressRow{Value: strings.TrimSpace(a.Form.DNS2)})
	}
}

// syncFormToAdvanced writes the form's address, gateway and two DNS servers
// into the first row of the advanced tables. It is idempotent: the first row
// keeps its place even when the form's slot is blank, so syncing again
// writes the same rows and the rows after the first are never touched; blank
// rows are left out only when a request or a record is built from the tables,
// which keeps the request, the record and what the advanced page shows in
// agreement. The first gateway keeps its metric when its address changes.
func (a *App) syncFormToAdvanced() {
	ip, mask := strings.TrimSpace(a.Form.IP), strings.TrimSpace(a.Form.Mask)
	if len(a.Adv.IPs) == 0 && (ip != "" || mask != "") {
		a.Adv.IPs = []AddressRow{{}}
	}
	if len(a.Adv.IPs) > 0 {
		a.Adv.IPs[0].Value = ip
		a.Adv.IPs[0].Mask = mask
	}

	gw := strings.TrimSpace(a.Form.Gateway)
	if len(a.Adv.GWs) == 0 && gw != "" {
		a.Adv.GWs = []AddressRow{{}}
	}
	if len(a.Adv.GWs) > 0 {
		a.Adv.GWs[0].Value = gw
	}

	d1, d2 := strings.TrimSpace(a.Form.DNS1), strings.TrimSpace(a.Form.DNS2)
	if len(a.Adv.DNS) == 0 && (d1 != "" || d2 != "") {
		a.Adv.DNS = []AddressRow{{}, {}}
	}
	if len(a.Adv.DNS) == 1 && d2 != "" {
		a.Adv.DNS = append(a.Adv.DNS, AddressRow{})
	}
	if len(a.Adv.DNS) >= 1 {
		a.Adv.DNS[0].Value = d1
	}
	if len(a.Adv.DNS) >= 2 {
		a.Adv.DNS[1].Value = d2
	}
}

// formFromAdvanced writes the advanced tables back into the main form.
func (a *App) formFromAdvanced() {
	if len(a.Adv.IPs) > 0 {
		a.Form.IP = a.Adv.IPs[0].Value
		a.Form.Mask = a.Adv.IPs[0].Mask
	} else {
		a.Form.IP, a.Form.Mask = "", ""
	}
	if len(a.Adv.GWs) > 0 {
		a.Form.Gateway = a.Adv.GWs[0].Value
	} else {
		a.Form.Gateway = ""
	}
	a.Form.DNS1, a.Form.DNS2 = "", ""
	if len(a.Adv.DNS) > 0 {
		a.Form.DNS1 = a.Adv.DNS[0].Value
	}
	if len(a.Adv.DNS) > 1 {
		a.Form.DNS2 = a.Adv.DNS[1].Value
	}
}

// request builds the netcfg request from Form + extra entries in Adv. The
// address is set only when the form says so (automatic or manual) and the DNS
// servers only when the DNS choice is manual; a kept one is left out. The
// interface metric rides along as the advanced page asks for it — keep by
// default, so a page nobody touched changes nothing.
func (a *App) request() (netcfg.Request, error) {
	if a.adapter == "" {
		return netcfg.Request{}, fmt.Errorf("没有可用的网卡")
	}
	a.syncFormToAdvanced()
	var servers []string
	for _, d := range a.Adv.DNS {
		if v := strings.TrimSpace(d.Value); v != "" {
			servers = append(servers, v)
		}
	}
	req := netcfg.Request{Adapter: a.adapter, DHCP: a.Form.Mode == formAddressAuto, AddressMode: addressMode(a.Form.Mode), DNSMode: a.Form.DNSMode}
	// The interface metric as the advanced page asks for it: keep (the
	// default) gives no command, automatic and a value give theirs.
	req.InterfaceMetric = a.MetricSetting()
	// A form carrying no DNS choice means what it did: DNS from DHCP with
	// DHCP, else the servers — all of them, the advanced rows included.
	if !req.DNSMode.IsKnown() {
		req.DNSMode = model.Profile{DHCP: req.DHCP, DNS: servers}.EffectiveDNSMode()
	}
	if err := req.InterfaceMetric.Validate(); err != nil {
		return netcfg.Request{}, err
	}
	if req.ResolveAddress() == model.ModeManual {
		for _, row := range a.Adv.IPs {
			v := strings.TrimSpace(row.Value)
			if v == "" {
				continue
			}
			req.IPv4 = append(req.IPv4, v)
			req.Masks = append(req.Masks, strings.TrimSpace(row.Mask))
		}
		for _, g := range a.Adv.GWs {
			v := strings.TrimSpace(g.Value)
			if v == "" {
				continue
			}
			m := 0
			if ms := strings.TrimSpace(g.Metric); ms != "" {
				parsed, err := strconv.Atoi(ms)
				if err != nil || parsed < 0 || parsed > 9999 {
					return netcfg.Request{}, fmt.Errorf("网关 %s 的跃点数无效：%s", v, ms)
				}
				m = parsed
			}
			req.Gateways = append(req.Gateways, model.Gateway{Addr: v, Metric: m})
		}
	}
	if req.ResolveDNS() == model.ModeManual {
		req.DNS = servers
	}
	return req, nil
}

// buildFullProfile builds a complete Profile (including multi-IP/GW/DNS from
// Adv and the interface metric the advanced page asks for). The lists are
// recorded only when their mode applies them: an automatic or kept DNS leaves
// no servers in the record, as an automatic address leaves no address list.
func (a *App) buildFullProfile(name, location string) model.Profile {
	a.syncFormToAdvanced()
	p := a.Form.Profile(name, location, a.adapter)
	// The metric page validates its own value when it applies it; a value
	// that does not parse is not recorded rather than blocking an apply that
	// does not touch the metric.
	if metric := a.MetricSetting(); metric.Validate() == nil {
		p.InterfaceMetric = metric
	}
	// The modes are resolved before the lists are rebuilt, and a form that
	// carries no DNS choice resolves from all its servers, the advanced rows
	// included, as the old form did.
	addressMode := p.EffectiveAddressMode()
	dnsMode := p.DNSMode
	if !dnsMode.IsKnown() {
		dnsMode = model.Profile{DHCP: p.DHCP, DNS: dnsRows(a.Adv.DNS)}.EffectiveDNSMode()
	}
	if addressMode == model.ModeManual {
		p.IPv4, p.Masks = nil, nil
		for _, row := range a.Adv.IPs {
			if v := strings.TrimSpace(row.Value); v != "" {
				p.IPv4 = append(p.IPv4, v)
				p.Masks = append(p.Masks, strings.TrimSpace(row.Mask))
			}
		}
		p.Gateways = nil
		for _, g := range a.Adv.GWs {
			if v := strings.TrimSpace(g.Value); v != "" {
				m, _ := strconv.Atoi(strings.TrimSpace(g.Metric))
				p.Gateways = append(p.Gateways, model.Gateway{Addr: v, Metric: m})
			}
		}
	} else {
		p.IPv4, p.Masks, p.Gateways = nil, nil, nil
	}
	p.DNS = nil
	if dnsMode == model.ModeManual {
		p.DNS = dnsRows(a.Adv.DNS)
	}
	return p
}

// dnsRows is the DNS list of the advanced rows, trimmed, blank rows left out.
func dnsRows(rows []AddressRow) []string {
	var out []string
	for _, d := range rows {
		if v := strings.TrimSpace(d.Value); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// post runs fn on the main UI thread via Window.Update and invalidates the
// main window and every open child window, so every view reflects state
// changes immediately. Callers that know which windows their change touches
// use postAffecting and leave the others alone.
func (a *App) post(fn func()) {
	a.postAffecting(nil, fn)
}

// postAffecting is post for a change that touches only the named windows
// (keys of a.wins, and "main" for the main window); nil means all of them.
// Without a window nothing runs: headless callers apply their results
// themselves.
func (a *App) postAffecting(windows []string, fn func()) {
	if a.main == nil || a.isClosed() {
		return
	}
	a.main.Update(func() {
		if a.isClosed() {
			return
		}
		fn()
		a.invalidateWindows(windows...)
	})
}

// postAffectingIf is postAffecting for a result that decides on the UI
// thread whether it changed anything: the windows are invalidated only when
// fn reports that it applied.
func (a *App) postAffectingIf(windows []string, fn func() bool) {
	if a.main == nil || a.isClosed() {
		return
	}
	a.main.Update(func() {
		if a.isClosed() {
			return
		}
		if fn() {
			a.invalidateWindows(windows...)
		}
	})
}

// invalidateWindows asks the named windows to redraw; nil means the main
// window and all open children. Destroyed windows are skipped. The keys are
// recorded in lastInvalidated for the tests.
func (a *App) invalidateWindows(keys ...string) {
	a.lastInvalidated = append([]string(nil), keys...)
	all := keys == nil
	// 旧的按业务区刷新通知同样需要重绘对应的主窗页签。
	refreshMain := all || stringInList(keys, "main") ||
		(a.work.page == pageSnapshots && stringInList(keys, "snapshots")) ||
		(a.work.page == pagePresets && stringInList(keys, "presets")) ||
		(a.work.page == pageToolbox && stringInList(keys, "toolbox"))
	if refreshMain && a.main != nil && !a.main.IsDestroyed() {
		a.main.Invalidate()
	}
	for key, w := range a.wins {
		if w == nil || w.IsDestroyed() {
			continue
		}
		if all || stringInList(keys, key) {
			w.Invalidate()
		}
	}
}

func (a *App) invalidateChildren() {
	for _, w := range a.wins {
		if w != nil && !w.IsDestroyed() {
			w.Invalidate()
		}
	}
}

func (a *App) invalidateAll() {
	if a.main != nil && !a.main.IsDestroyed() {
		a.main.Invalidate()
	}
	a.invalidateChildren()
}

// async runs work off the UI thread and reports back on the main one. While
// the first load is still running nothing is started: the data a write
// depends on is not in yet, and the status bar says so.
func (a *App) async(label string, work func() (string, error)) bool {
	return a.asyncAction("", "", label, work)
}

// 手动动作传入窗口和标题；后台任务不指定窗口，只更新状态栏。
func (a *App) asyncAction(window, title, label string, work func() (string, error)) bool {
	if a.isClosed() {
		return false
	}
	if a.isLoading() {
		a.setActionStatus(window, title, "⚠ 数据尚未加载完成，暂不能执行："+strings.TrimPrefix(label, "正在"))
		return false
	}
	a.mu.Lock()
	a.busy++
	a.status = label
	a.mu.Unlock()
	a.invalidateAll()
	go func() {
		msg, err := work()
		finish := func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			a.busy--
			if err != nil {
				a.setResultLocked(window, title, "✗ "+err.Error(), nil)
			} else if msg != "" {
				a.setResultLocked(window, title, "✓ "+msg, nil)
			}
		}
		if a.main == nil {
			finish()
		} else {
			a.post(finish)
		}
	}()
	return true
}

// busyNow reports whether a job is running or the first load is: the
// status bar spins and the write buttons stay disabled either way.
func (a *App) busyNow() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.busy > 0 || a.Loading
}

// isLoading reports whether the first load is still running.
func (a *App) isLoading() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.Loading
}

func (a *App) setStatus(s string) {
	a.mu.Lock()
	a.status = s
	a.mu.Unlock()
	a.invalidateAll()
}

// statusText returns the status bar text; while the first load runs and
// nothing more specific was said, it says what is being read.
func (a *App) statusText() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.status == "" && a.Loading {
		return "正在读取网卡、方案与历史记录…"
	}
	return a.status
}

// applyNow applies the form's configuration to the selected adapter: a plan
// through submitPlan, which runs the ARP+ICMP IP conflict pre-check for a
// static IP (when enabled and a window is up) and shows the diff before
// writing.
func (a *App) applyNow() {
	req, err := a.request()
	if err != nil {
		a.setActionStatus("main", nsLabel("预览变更", "Preview changes"), "✗ "+err.Error())
		return
	}
	profile := a.buildFullProfile(a.profileName(), a.profileLocation())
	if err := profile.Validate(); err != nil {
		a.setActionStatus("main", nsLabel("预览变更", "Preview changes"), "✗ "+err.Error())
		return
	}
	if a.adapter == "" {
		a.setActionStatus("main", nsLabel("预览变更", "Preview changes"), "✗ 没有可用的网卡")
		return
	}
	a.submitPlan(applyJob{plan: configsvc.NewPlan(a.formIntent(req, profile, true), a.currentAdapter()), history: dhcpHistoryReason(req, "应用配置")})
}

// formIntent freezes the form's request as an intent against the selected
// adapter; conflictCheck is whether the entry's policy runs the IP conflict
// pre-check first.
func (a *App) formIntent(req netcfg.Request, profile model.Profile, conflictCheck bool) configsvc.Intent {
	ad := a.currentAdapter()
	if ad.Name != req.Adapter {
		ad = netcfg.Adapter{Name: req.Adapter}
	}
	prevStatic := ""
	if req.ResolveAddress() == model.ModeAuto {
		prevStatic = a.prevStaticIP(req.Adapter)
	}
	conflict := conflictCheck && req.ResolveAddress() == model.ModeManual && len(req.IPv4) > 0
	return configsvc.Intent{
		Source:        "表单",
		Adapter:       ad,
		Target:        configsvc.FullTarget(req),
		Request:       req,
		Write:         configsvc.WriteFull,
		PrevStatic:    prevStatic,
		Profile:       profile,
		Site:          profile.Location,
		Computer:      profile.Computer,
		ConflictCheck: conflict,
	}
}

// dhcpHistoryReason is the DHCP history's word for a switch to automatic
// addressing, "" for anything else.
func dhcpHistoryReason(req netcfg.Request, reason string) string {
	if req.ResolveAddress() == model.ModeAuto {
		return reason
	}
	return ""
}

// profileName is the name a saved profile gets by default.
func (a *App) profileName() string {
	if strings.TrimSpace(a.Pre.Name) != "" {
		return strings.TrimSpace(a.Pre.Name)
	}
	if strings.TrimSpace(a.Form.Computer) != "" && a.adapter != "" {
		return a.adapter + "-" + strings.TrimSpace(a.Form.Computer)
	}
	if a.adapter != "" {
		return a.adapter
	}
	return "默认方案"
}

func (a *App) profileLocation() string {
	return a.Pre.Location
}

// applyDHCP switches the adapter back to automatic addressing: a plan
// through submitPlan, from the main window or the tray alike.
func (a *App) applyDHCP() {
	adapterName := a.adapter
	if adapterName == "" {
		a.setActionStatus("main", nsLabel("恢复自动获取", "Restore DHCP"), "✗ 没有可用的网卡")
		return
	}
	ad := a.currentAdapter()
	if ad.Name != adapterName {
		ad = netcfg.Adapter{Name: adapterName}
	}
	a.Form.Mode = 0
	// Automatic for the address and the DNS, as the button always meant; the
	// interface metric is left as it is.
	req := netcfg.Request{Adapter: adapterName, DHCP: true, AddressMode: model.ModeAuto, DNSMode: model.ModeAuto}
	profile := a.Form.Profile(a.profileName(), a.profileLocation(), adapterName)
	in := configsvc.Intent{
		Source:     "恢复自动获取",
		Adapter:    ad,
		Target:     configsvc.FullTarget(req),
		Request:    req,
		Write:      configsvc.WriteFull,
		PrevStatic: a.prevStaticIP(adapterName),
		Profile:    profile,
		Site:       profile.Location,
		Computer:   profile.Computer,
	}
	a.submitPlan(applyJob{plan: configsvc.NewPlan(in, ad), history: "恢复DHCP"})
}

// applyRefreshedData updates cached adapters/host on the UI thread.
// When overwriteForm is true (explicit Refresh button), all form fields are
// reloaded from live adapter values; otherwise static edits in progress are
// kept. The list is applied as it is, empty too: a read that came back with
// no adapters means there are none, and the selection is cleared (a read
// that failed never gets here). When the selected adapter is gone and the
// selection moved to another one, the draft typed for the vanished adapter
// is not carried over silently: the new adapter's live settings fill the
// form and the status bar says what became of the draft.
func (a *App) applyRefreshedData(list []netcfg.Adapter, host hostsys.Info, overwriteForm bool) {
	prevAd, hadPrev := a.currentAdapterOK()
	prevLive := workspaceLive{}
	hadDraft := false
	if hadPrev {
		prevLive = a.workspaceLiveFor(prevAd)
		hadDraft = a.draftDiffers(prevLive)
		if hadDraft && !overwriteForm {
			// Keep the uncommitted edit under the adapter's own GUID key
			// before the list (and possibly the selection) changes.
			a.saveDraftFor(prevAd, prevLive)
		}
	}
	prevKey := draftKey(prevAd)
	a.applyAdapters(list)
	if host.Name != "" {
		a.host = host
		a.hostErr = ""
	}
	ad, ok := a.currentAdapterOK()
	if !ok {
		return
	}
	if from := a.switchedFrom; from != "" {
		draft := strings.TrimSpace(a.Form.IP)
		if hadPrev {
			if d := a.work.drafts[prevKey]; d != nil {
				draft = strings.TrimSpace(d.Form.IP)
			}
		}
		restored := a.restoreDraftFor(ad)
		msg := fmt.Sprintf("⚠ 网卡 [%s] 已不存在，其未提交的修改（IP %s）未应用到 [%s]；已切换到 [%s]，请核对后重新填写", from, emptyDash(draft), ad.Name, ad.Name)
		if restored {
			msg += "（已恢复该网卡此前保存的草稿）"
		}
		a.setStatus(msg)
		return
	}
	key := draftKey(ad)
	newLive := a.workspaceLiveFor(ad)
	sameAdapter := hadPrev && prevKey == key
	if sameAdapter {
		if overwriteForm {
			// A post-write sample (apply, restore, rollback): the real values
			// are the new truth; drop the submitted draft and show them.
			a.Form.LoadFromAdapter(ad, a.host)
			a.loadAdvancedFromAdapter(ad)
			a.Sub.IP = ad.CurrentIP()
			if a.Sub.IP == "" {
				a.Sub.IP = "192.168.1.10"
			}
			a.recalcSubnet()
			a.resetFormUndo()
			if a.work.drafts != nil {
				delete(a.work.drafts, key)
			}
			if a.work.externalNote != nil {
				delete(a.work.externalNote, key)
			}
		} else {
			// External or explicit refresh: refresh the real values while
			// keeping every uncommitted edit as it was typed.
			a.protectDraftOnRefresh(prevLive, newLive, ad)
		}
	} else {
		a.restoreDraftFor(ad)
	}
	liveMoved := prevKey == key && (formDiffers(prevLive.Form, newLive.Form) ||
		extraIPsDiffer(prevLive.IPs, newLive.IPs) || extraGWsDiffer(prevLive.GWs, newLive.GWs) || extraDNSDiffer(prevLive.DNS, newLive.DNS))
	a.markDraftAfterRefresh(ad, newLive, hadDraft, liveMoved)
}

// toggleAdapter enables or disables the selected adapter.
func (a *App) toggleAdapter(on bool) {
	if !a.permitWrite(true) {
		return
	}
	if a.main == nil {
		a.setActionStatus("main", nsLabel("网卡开关", "Adapter state"), "✗ 没有主窗口，未执行网卡启停")
		return
	}
	adapterName := a.adapter
	if adapterName == "" {
		a.setActionStatus("main", nsLabel("网卡开关", "Adapter state"), "✗ 没有可用的网卡")
		return
	}
	ad, ok := a.currentAdapterOK()
	if !ok || ad.Name != adapterName || strings.TrimSpace(ad.GUID) == "" {
		a.setActionStatus("main", nsLabel("网卡开关", "Adapter state"), "✗ 目标网卡信息不完整（缺少 GUID），未执行网卡启停")
		return
	}
	targetName, targetGUID := ad.Name, ad.GUID
	label := "启用"
	if !on {
		label = "禁用"
	}
	a.asyncAction("main", nsLabel("网卡开关", "Adapter state"), "正在"+label+"网卡 ["+adapterName+"]…", func() (string, error) {
		if err := ndToggleAdapterLive(a, targetName, targetGUID, on); err != nil {
			return "", err
		}
		if on {
			a.syncAdapterOnline(targetName)
		} else {
			a.syncAdapterDisabled(targetName)
		}
		return label + "网卡成功", nil
	})
}

// refreshData re-reads everything asynchronously when a live window exists
// (or synchronously in headless tests) and reports it in the status bar. The
// cached driver entries are dropped first, so a manual refresh sees a driver
// that changed; a sample a newer refresh superseded is dropped, so two quick
// clicks never apply the older one last.
func (a *App) refreshData() {
	a.refreshDataFor("main")
}

func (a *App) refreshDataFor(window string) {
	title := nsLabel("刷新网卡", "Refresh adapters")
	if a.isClosed() {
		return
	}
	if a.isLoading() {
		a.setActionStatus(window, title, "⚠ 数据尚未加载完成，加载完成后会自动读取网卡")
		return
	}
	a.cancelAdapterSync()
	netcfg.InvalidateClassCache()
	if a.main == nil {
		a.refreshAdapters()
		if a.adaptersErr != "" {
			a.setActionStatus(window, title, "✗ "+a.adaptersErr)
			return
		}
		a.refreshHost()
		if ad, ok := a.currentAdapterOK(); ok {
			a.adoptAdapter(ad)
		}
		a.lastAdapterFP = adapterFingerprint(a.allAdapters)
		a.setActionStatus(window, title, refreshSummary(len(a.adapters), a.HiddenVirtualCount, a.VirtualFallback))
		return
	}
	// The goroutine must not read the app's lists: the counts come from its
	// own sample, filtered the way the dropdown is right now.
	showVirtual := a.ShowVirtualVPN
	gen := a.beginRefresh()
	a.asyncAction(window, title, "正在刷新网卡与系统信息…", func() (string, error) {
		list, err := a.listAdapters()
		if err != nil {
			return "", err
		}
		h := a.loadHost()
		visible, hidden := netcfg.FilterAdapters(list, showVirtual)
		a.postRefresh(gen, list, h, false, true)
		// Every adapter hidden hands the whole list back: same test as
		// applyAdapters, on this goroutine's own sample.
		fallback := !showVirtual && hidden > 0 && len(visible) == len(list)
		return strings.TrimPrefix(refreshSummary(len(visible), hidden, fallback), "✓ "), nil
	})
}

// refreshSummary says how many adapters the list shows and how many virtual
// or VPN ones it hides. fallback is true when the machine has no physical
// adapter and the virtual ones stay listed for lack of anything else; equal
// counts alone do not mean that, a machine can show two physical and hide
// two virtual adapters.
func refreshSummary(visible, hidden int, fallback bool) string {
	s := fmt.Sprintf("已刷新：%d 个网卡", visible)
	switch {
	case hidden == 0:
	case fallback:
		s += "（均为虚拟/VPN 网卡，未检测到物理网卡）"
	default:
		s += fmt.Sprintf("，已屏蔽 %d 个虚拟/VPN 网卡", hidden)
	}
	return "✓ " + s
}

// renameComputer applies the computer name field.
func (a *App) renameComputer() {
	if !a.permitWrite(true) {
		return
	}
	name := strings.TrimSpace(a.Form.Computer)
	if err := hostsys.ValidateName(name); err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	a.async("正在修改计算机名为 "+name+"…", func() (string, error) {
		if _, err := hostsys.Rename(name); err != nil {
			return "", err
		}
		return "计算机名已改为 " + name + "，重启后生效", nil
	})
}

// joinWorkgroup applies the workgroup field.
func (a *App) joinWorkgroup() {
	if !a.permitWrite(true) {
		return
	}
	name := strings.TrimSpace(a.Form.Workgroup)
	if err := hostsys.ValidateWorkgroup(name); err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	a.async("正在修改工作组为 "+name+"…", func() (string, error) {
		if _, err := hostsys.JoinWorkgroup(name); err != nil {
			return "", err
		}
		return "工作组已改为 " + name + "，重启后生效", nil
	})
}

// restartComputer triggers a system restart after confirmation.
func (a *App) restartComputer() {
	if !a.permitWrite(true) {
		return
	}
	a.async("正在调度系统重启（5 秒后）…", func() (string, error) {
		if err := hostsys.Restart(); err != nil {
			return "", err
		}
		return "系统将在 5 秒后重启（可运行 shutdown /a 取消）", nil
	})
}

// setMAC writes the MAC field to the adapter.
func (a *App) setMAC() {
	if !a.permitWrite(true) {
		return
	}
	ad := a.currentAdapter()
	if ad.Name == "" {
		a.setStatus("✗ 没有可用的网卡")
		return
	}
	raw := strings.TrimSpace(a.Form.MAC)
	norm, err := macaddr.Normalize(raw)
	if err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	formatted := macaddr.Format(norm)
	a.Form.MAC = formatted
	a.async("正在修改 ["+ad.Name+"] 的 MAC 地址…", func() (string, error) {
		if err := macaddr.Set(ad, norm); err != nil {
			return "", err
		}
		// The adapter restarts with the new MAC: follow it until it is back.
		a.syncAdapterOnline(ad.Name)
		return "MAC 已改为 " + formatted + "（网卡已重启）", nil
	})
}

// restoreMAC removes a MAC set earlier.
func (a *App) restoreMAC() {
	if !a.permitWrite(true) {
		return
	}
	ad := a.currentAdapter()
	if ad.Name == "" {
		a.setStatus("✗ 没有可用的网卡")
		return
	}
	a.async("正在还原 ["+ad.Name+"] 的 MAC 地址…", func() (string, error) {
		if err := macaddr.Restore(ad); err != nil {
			return "", err
		}
		a.syncAdapterOnline(ad.Name)
		return "MAC 已还原为网卡原始地址（网卡已重启）", nil
	})
}

// saveProfile stores the main form as a profile, replacing one with the same name.
func (a *App) saveProfile(name, location string) error {
	p := a.buildFullProfile(strings.TrimSpace(name), strings.TrimSpace(location))
	return a.saveProfileModel(p, "", true)
}

// saveProfileModel validates p and persists it into a.profiles and ip.dat.
// When asNew is false and oldName is non-empty, it replaces the entry named
// oldName (an in-place edit, or a rename when p.Name differs); otherwise it
// replaces the entry named p.Name, or adds p when there is none. Another entry
// already carrying p.Name is refused: the caller settles that with the user
// first (see saveEditor). A failed write leaves a.profiles as it was.
func (a *App) saveProfileModel(p model.Profile, oldName string, asNew bool) error {
	p.Name = strings.TrimSpace(p.Name)
	p.Location = strings.TrimSpace(p.Location)
	if err := p.Validate(); err != nil {
		return err
	}
	p.UpdatedAt = time.Now()
	target := p.Name
	if !asNew && oldName != "" {
		target = oldName
	}
	if target != p.Name && a.profileNamed(p.Name) != nil {
		return fmt.Errorf("已有名为「%s」的方案", p.Name)
	}
	next := make([]model.Profile, 0, len(a.profiles)+1)
	replaced := false
	for _, q := range a.profiles {
		if q.Name == target {
			p.Usage = q.Usage
			next = append(next, p)
			replaced = true
			continue
		}
		next = append(next, q)
	}
	if !replaced {
		next = append(next, p)
	}
	if err := a.commitProfiles(next); err != nil {
		return err
	}
	if target != "" && target != p.Name {
		a.profileIdentityChanged(target, p.Name)
	}
	return nil
}

// deleteProfile removes the profile named name and persists the list; a
// failed write leaves a.profiles as it was. A name no profile has is an
// error, and nothing is written.
func (a *App) deleteProfile(name string) error {
	next := make([]model.Profile, 0, len(a.profiles))
	for _, p := range a.profiles {
		if p.Name != name {
			next = append(next, p)
		}
	}
	if len(next) == len(a.profiles) {
		return fmt.Errorf("没有名为「%s」的方案", name)
	}
	if err := a.commitProfiles(next); err != nil {
		return err
	}
	a.profileRemoved(name)
	return nil
}

// applyProfile applies a saved profile: a plan through submitPlan, from the
// presets window, the editor or the tray alike; the use counts once the
// read-back verified it.
func (a *App) applyProfile(p model.Profile) {
	if a.adapter == "" {
		a.setStatus("✗ 没有可用的网卡")
		return
	}
	p = p.Clone()
	ad := a.currentAdapter()
	if ad.Name != a.adapter {
		ad = netcfg.Adapter{Name: a.adapter}
	}
	// The request carries the profile's three modes as it resolves them
	// (a record from before the modes resolves from DHCP and the lists);
	// a kept setting carries no values, so nothing is written for it.
	req := netcfg.Request{Adapter: a.adapter, DHCP: p.DHCP,
		AddressMode: p.EffectiveAddressMode(), DNSMode: p.EffectiveDNSMode(),
		InterfaceMetric: model.MetricSetting{Mode: p.EffectiveMetric(), Value: p.InterfaceMetric.Value}}
	if req.AddressMode == model.ModeManual {
		req.IPv4 = p.IPv4
		req.Masks = p.Masks
		req.Gateways = p.Gateways
	}
	if req.DNSMode == model.ModeManual {
		req.DNS = p.DNS
	}
	prevStatic := ""
	if req.AddressMode == model.ModeAuto {
		prevStatic = a.prevStaticIP(a.adapter)
	}
	in := configsvc.Intent{
		Source:       "方案",
		Adapter:      ad,
		Target:       configsvc.FullTarget(req),
		Request:      req,
		Write:        configsvc.WriteFull,
		PrevStatic:   prevStatic,
		Profile:      p,
		Site:         p.Location,
		Computer:     p.Computer,
		CountProfile: p.Name,
	}
	job := applyJob{plan: configsvc.NewPlan(in, ad), history: dhcpHistoryReason(req, "应用方案"),
		// The form shows the profile only once the plan is confirmed and on
		// its way: the user's draft stays as it is until then.
		onConfirmed: func() {
			a.Form.LoadFrom(p)
			a.loadAdvancedFromProfile(p)
		}}
	a.submitPlan(job)
}

// currentSummary builds a clean multi-line text summary of the current adapter
// for one-click clipboard copy.
func (a *App) currentSummary() string {
	ad := a.currentAdapter()
	var b strings.Builder
	fmt.Fprintf(&b, "网卡：%s (%s)\n", emptyDash(ad.Name), ad.Status())
	fmt.Fprintf(&b, "MAC：%s\n", emptyDash(macaddr.Format(ad.MAC)))
	if ad.DHCP {
		b.WriteString("方式：DHCP 自动获取\n")
	} else {
		b.WriteString("方式：静态配置\n")
	}
	fmt.Fprintf(&b, "IPv4：%s\n", emptyDash(strings.Join(ad.IPv4, ", ")))
	fmt.Fprintf(&b, "掩码：%s\n", emptyDash(strings.Join(ad.Masks, ", ")))
	fmt.Fprintf(&b, "网关：%s\n", emptyDash(strings.Join(ad.Gateways, ", ")))
	fmt.Fprintf(&b, "DNS：%s\n", emptyDash(strings.Join(ad.DNS, ", ")))
	fmt.Fprintf(&b, "计算机：%s / %s", emptyDash(a.host.Name), emptyDash(a.host.Workgroup))
	return b.String()
}

// recalcSubnet refreshes the subnet calculator's result: the IP/CIDR field
// may carry a /prefix or /dotted-mask suffix, otherwise the prefix and mask
// fields stay linked through PrefixText/MaskText.
func (a *App) recalcSubnet() {
	a.Sub.clearSplit()
	prefix := int(a.Sub.Prefix + 0.5)
	if prefix < 0 {
		prefix = 0
	}
	if prefix > 32 {
		prefix = 32
	}
	a.Sub.Prefix = float64(prefix)
	a.Sub.PrefixText = strconv.Itoa(prefix)
	a.Sub.MaskText = model.PrefixMask(prefix)
	ipStr := strings.TrimSpace(a.Sub.IP)
	ip, p, err := subnet.ParseCalcInput(ipStr, prefix)
	if err != nil {
		a.Sub.Err = err.Error()
		a.Sub.Info = subnet.Info{}
		a.Sub.Note = ""
		return
	}
	a.Sub.IP = ip
	a.Sub.Prefix = float64(p)
	a.Sub.PrefixText = strconv.Itoa(p)
	a.Sub.MaskText = model.PrefixMask(p)
	info, err := subnet.ComputePrefix(ip, p)
	if err != nil {
		a.Sub.Err = err.Error()
		a.Sub.Info = subnet.Info{}
		a.Sub.Note = ""
		return
	}
	a.Sub.Err = ""
	a.Sub.Info = info
	a.Sub.Note = subnet.PrefixNote(p)
}

// startPing probes the /24 network of the ping screen with throttled UI batches
// and supports immediate cancellation via stopPing.
func (a *App) startPing() {
	if a.Ping.Running {
		return
	}
	rawPrefix := strings.TrimSpace(a.Ping.Prefix)
	if rawPrefix == "" {
		ip := a.currentAdapter().CurrentIP()
		if i := strings.LastIndexByte(ip, '.'); i > 0 {
			rawPrefix = ip[:i]
			a.Ping.Prefix = rawPrefix
		}
	}
	prefix, err := pingfan.ValidatePrefix(rawPrefix)
	if err != nil {
		a.setActionStatus("ping", nsLabel("连通性测试", "Connectivity test"), "✗ "+err.Error())
		return
	}
	a.Ping.Prefix = prefix

	workers := a.Ping.Workers
	if n, err := strconv.Atoi(strings.TrimSpace(a.Ping.WorkersText)); err == nil && n >= 1 && n <= 128 {
		workers = n
		a.Ping.Workers = n
	}
	timeoutMs := a.Ping.Timeout
	if n, err := strconv.Atoi(strings.TrimSpace(a.Ping.TimeoutText)); err == nil && n >= 100 && n <= 5000 {
		timeoutMs = float64(n)
		a.Ping.Timeout = timeoutMs
	}

	ctx, cancel := context.WithCancel(context.Background())
	a.Ping.cancel = cancel
	a.Ping.Running = true
	a.Ping.Done = 0
	a.Ping.Online = 0
	a.Ping.State = [256]int{}
	a.Ping.RTT = [256]int{}
	timeout := time.Duration(timeoutMs) * time.Millisecond
	a.setStatus("正在探测 " + prefix + ".1-254 …")

	go func() {
		defer cancel()
		var (
			batchMu sync.Mutex
			pending []pingfan.Result
			done    int
			online  int
		)
		flush := func(final bool) {
			batchMu.Lock()
			items := pending
			pending = nil
			curDone := done
			curOnline := online
			batchMu.Unlock()
			if len(items) == 0 && !final {
				return
			}
			a.post(func() {
				for _, r := range items {
					n := r.Host
					if n <= 0 {
						if i := strings.LastIndexByte(r.IP, '.'); i > 0 {
							fmt.Sscanf(r.IP[i+1:], "%d", &n)
						}
					}
					if n >= 1 && n <= 254 {
						if r.Online {
							a.Ping.State[n] = 1
							a.Ping.RTT[n] = int(r.RTT / time.Millisecond)
						} else {
							a.Ping.State[n] = 2
						}
					}
				}
				a.Ping.Done = curDone
				a.Ping.Online = curOnline
				if final {
					a.Ping.Running = false
					a.Ping.cancel = nil
					if ctx.Err() != nil {
						a.setStatus(fmt.Sprintf("已停止探测（已完成 %d/254，在线 %d 台）", curDone, curOnline))
					} else {
						a.setActionStatus("ping", nsLabel("测试完成", "Test complete"), fmt.Sprintf("✓ 群 Ping 完成：%s.1-254 在线 %d 台", prefix, curOnline))
					}
				}
			})
		}

		ticker := time.NewTicker(60 * time.Millisecond)
		stopTicker := make(chan struct{})
		go func() {
			defer ticker.Stop()
			for {
				select {
				case <-ticker.C:
					flush(false)
				case <-stopTicker:
					return
				}
			}
		}()

		pingfan.FanContext(ctx, prefix, workers, timeout, func(r pingfan.Result) {
			batchMu.Lock()
			done++
			if r.Online {
				online++
			}
			pending = append(pending, r)
			batchMu.Unlock()
		})
		close(stopTicker)
		flush(true)
	}()
}

// stopPing cancels an in-progress C-class ping sweep.
func (a *App) stopPing() {
	if a.Ping.cancel != nil {
		a.Ping.cancel()
	}
}

// onlineIPs returns all IPs currently marked online in the ping grid.
func (a *App) onlineIPs() []string {
	prefix := strings.TrimSuffix(strings.TrimSpace(a.Ping.Prefix), ".")
	var out []string
	for n := 1; n <= 254; n++ {
		if a.Ping.State[n] == 1 {
			out = append(out, fmt.Sprintf("%s.%d", prefix, n))
		}
	}
	return out
}

// computeRoute refreshes the route preview from the selected target networks
// and, when a routing table was read, checks the plan against it: the steps
// then say what will be added, what exists already, what is direct and what
// happens to the default route, and PlanStamp is what 执行 must find again.
// A change here drops a plan that waited for confirmation.
func (a *App) computeRoute() {
	a.Route.Pending = nil
	a.Route.previewGen++
	ad := a.currentAdapter()
	if ad.Name == "" {
		a.setRouteError("没有可用的网卡")
		return
	}
	a.Route.Adapter = ad.Name
	a.Route.Err = ""
	plan, _ := a.buildRoutePlan(ad)
	if err := plan.Validate(); err != nil {
		a.setRouteError(err.Error())
		return
	}
	if len(a.Route.Entries) > 0 {
		asm := routing.Assess(plan, a.Route.Entries, a.routeLocalAddresses())
		a.Route.Steps = asm.Steps
		if err := asm.Blocking(); err != nil {
			a.setRouteError(err.Error())
			return
		}
		a.Route.Preview = asm.Commands()
		a.Route.PlanStamp = asm.Fingerprint()
		return
	}
	cmds, err := plan.Commands()
	if err != nil {
		a.setRouteError(err.Error())
		return
	}
	a.Route.Steps = nil
	a.Route.PlanStamp = ""
	a.Route.Preview = cmds
}

// setRouteError shows why the plan cannot run and clears the preview.
func (a *App) setRouteError(msg string) {
	a.Route.Err = msg
	a.Route.Preview = nil
	a.Route.Steps = nil
	a.Route.PlanStamp = ""
}

// buildRoutePlan builds the split-route plan for ad from the selected target
// networks, falling back to the single custom network field when nothing is
// selected. Each target's Direct flag is computed again from all of the
// adapter's current addresses, so it never goes stale after the adapter
// changed, and a secondary address's network counts as direct too. The plan
// names the interface by the address the gateway is reached through, the way
// the routing table does.
func (a *App) buildRoutePlan(ad netcfg.Adapter) (routing.Plan, []routing.Target) {
	targets := append([]routing.Target(nil), a.Route.Targets...)
	if len(targets) == 0 && strings.TrimSpace(a.Route.Net) != "" {
		targets = []routing.Target{{Net: a.Route.Net, Mask: a.Route.Mask}}
	}
	for i := range targets {
		targets[i].Direct = routing.IsDirectOn(ad.IPv4, ad.Masks, targets[i].Net, targets[i].Mask)
	}
	return routing.Plan{
		Adapter:     ad.Name,
		IfIndex:     a.routeAdapterIndex(ad),
		InterfaceIP: routing.InterfaceIP(a.Route.Gateway, ad.IPv4, ad.Masks),
		Identity:    routeIdentityOf(ad),
		Targets:     targets,
		Gateway:     a.Route.Gateway,
		KeepDefault: a.Route.KeepDefault,
		Persist:     a.Route.Persist,
	}, targets
}

func firstMask(masks []string) string {
	if len(masks) == 0 {
		return ""
	}
	return masks[0]
}

// routeAdapterIndex returns the adapter's IPv4 interface index, asking netsh
// when the adapter list did not report one.
func (a *App) routeAdapterIndex(ad netcfg.Adapter) int {
	if ad.Index > 0 {
		return ad.Index
	}
	if a.Route.ifIndex != nil {
		return a.Route.ifIndex(ad)
	}
	return routing.InterfaceIndex(ad.Name)
}

// loadRouteTable loads `route print -4` asynchronously, parses structured
// entries for the manager tab and re-checks the preview against them.
func (a *App) loadRouteTable() {
	if a.main == nil {
		text, err := a.routeReader()()
		if err != nil {
			a.setActionStatus("route", nsLabel("路由表", "Routing table"), "✗ "+err.Error())
			return
		}
		a.applyRouteTable(text)
		a.Route.Tab = 1
		a.setActionStatus("route", nsLabel("路由表", "Routing table"), fmt.Sprintf("✓ 已读取 IPv4 路由表（共 %d 条路由）", len(a.Route.Entries)))
		return
	}
	a.asyncAction("route", nsLabel("路由表", "Routing table"), "正在读取 IPv4 路由表…", func() (string, error) {
		text, err := a.routeReader()()
		if err != nil {
			return "", err
		}
		entries := routing.ParseTable(text)
		a.post(func() {
			a.applyRouteTable(text)
			a.Route.Tab = 1
		})
		return fmt.Sprintf("已读取 IPv4 路由表（共 %d 条路由）", len(entries)), nil
	})
}

// applyRoute runs the split route plan the user saw, through the executor
// that checks the table, reads every step back and compensates a failure
// (see route_apply.go).
func (a *App) applyRoute() { a.applyRouteWith(false) }

// routeApplyNote is the log note of an applied split route: the one line the
// batch script wrote for a direct network, and a count when several networks
// were applied and some of them are the adapter's own.
func routeApplyNote(targets []routing.Target) string {
	if len(targets) <= 1 {
		if len(targets) == 1 && targets[0].Direct {
			return "目标网段为网卡直连，未添加路由"
		}
		return ""
	}
	direct := 0
	for _, t := range targets {
		if t.Direct {
			direct++
		}
	}
	switch direct {
	case 0:
		return fmt.Sprintf("共 %d 个网段", len(targets))
	case len(targets):
		return fmt.Sprintf("共 %d 个网段，均为网卡直连，未添加路由", len(targets))
	default:
		return fmt.Sprintf("共 %d 个网段，其中 %d 个为网卡直连未添加", len(targets), direct)
	}
}

// advancedApply applies the advanced page: only the current tab when pageOnly
// is set, otherwise the whole form with the metric.
func (a *App) advancedApply(pageOnly bool) {
	a.formFromAdvanced()
	ad := a.currentAdapter()
	if ad.Name == "" {
		a.setStatus("✗ 没有可用的网卡")
		return
	}
	if pageOnly {
		a.applyCurrentPage(ad)
		return
	}
	// The metric choice is the page's three-way one (keep, automatic, a
	// value); the legacy boolean alone decides nothing. Keep is the form's
	// own apply; a value must be in range; either way the request carries
	// the setting and the plan's single write applies it once.
	setting := a.MetricSetting()
	if setting.Effective() == model.ModeKeep {
		a.applyNow()
		return
	}
	if err := setting.Validate(); err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	// Snapshot immutable values on the UI thread to prevent data races.
	req, err := a.request()
	if err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	profile := a.buildFullProfile(a.profileName(), a.profileLocation())
	if err := profile.Validate(); err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	if req.ResolveMetric() != setting.Effective() || (setting.Effective() == model.ModeManual && req.InterfaceMetric.Value != setting.Value) {
		a.setStatus("✗ 跃点数设置与请求不一致，请重新打开高级选项")
		return
	}
	in := a.formIntent(req, profile, false)
	in.Source = "高级选项"
	a.submitPlan(applyJob{plan: configsvc.NewPlan(in, in.Adapter), history: dhcpHistoryReason(req, "应用配置")})
}

// applyCurrentPage applies only what the open tab edits, leaving the adapter's
// other settings alone.
func (a *App) applyCurrentPage(ad netcfg.Adapter) {
	switch a.Adv.Tab {
	case 0:
		// Blank rows stay in the table as empty slots and are never written.
		req := netcfg.Request{Adapter: ad.Name, AddressMode: model.ModeManual, DNSMode: model.ModeKeep,
			InterfaceMetric: model.MetricSetting{Mode: model.ModeKeep}}
		for _, row := range a.Adv.IPs {
			if strings.TrimSpace(row.Value) == "" {
				continue
			}
			req.IPv4 = append(req.IPv4, strings.TrimSpace(row.Value))
			req.Masks = append(req.Masks, strings.TrimSpace(row.Mask))
		}
		if len(req.IPv4) == 0 {
			a.setStatus("✗ IP 地址页没有有效条目")
			return
		}
		for _, row := range a.Adv.GWs {
			if v := strings.TrimSpace(row.Value); v != "" {
				metric, _ := strconv.Atoi(strings.TrimSpace(row.Metric))
				req.Gateways = append(req.Gateways, model.Gateway{Addr: v, Metric: metric})
			}
		}
		// The page sets the addresses and the gateways beside them, not DNS.
		a.submitPlan(applyJob{plan: pagePlan(ad, "IP 地址页", configsvc.WriteAddresses, configsvc.AddressTarget(req), req)})
	case 1:
		if len(a.Adv.GWs) == 0 {
			a.setStatus("✗ 网关地址页没有条目")
			return
		}
		var gateways []model.Gateway
		for _, row := range a.Adv.GWs {
			v := strings.TrimSpace(row.Value)
			if v == "" {
				continue
			}
			var metric int
			if ms := strings.TrimSpace(row.Metric); ms != "" {
				m, err := strconv.Atoi(ms)
				if err != nil || m < 0 || m > 9999 {
					a.setStatus(fmt.Sprintf("✗ 网关 %s 跃点数无效：%s", v, ms))
					return
				}
				metric = m
			}
			gateways = append(gateways, model.Gateway{Addr: v, Metric: metric})
		}
		if len(gateways) == 0 {
			a.setStatus("✗ 网关地址页没有有效条目")
			return
		}
		req := netcfg.Request{Adapter: ad.Name, AddressMode: model.ModeKeep, DNSMode: model.ModeKeep,
			InterfaceMetric: model.MetricSetting{Mode: model.ModeKeep}, Gateways: gateways}
		a.submitPlan(applyJob{plan: pagePlan(ad, "网关页", configsvc.WriteGateways, configsvc.GatewayTarget(ad.Name, gateways), req)})
	case 2:
		servers := dnsRows(a.Adv.DNS)
		// An explicit mode (including keep, auto with residual rows and
		// manual with an empty list) is authoritative; only a legacy form
		// with no recorded choice resolves from the list as before.
		dnsMode := a.Form.DNSMode
		if dnsMode == model.ModeLegacy {
			dnsMode = (model.Profile{DNS: servers}).EffectiveDNSMode()
		}
		if dnsMode == model.ModeKeep {
			a.setStatus("✓ DNS 保持不变，未提交写入")
			return
		}
		req := netcfg.Request{Adapter: ad.Name, AddressMode: model.ModeKeep, DNSMode: dnsMode,
			InterfaceMetric: model.MetricSetting{Mode: model.ModeKeep}}
		if dnsMode == model.ModeManual {
			req.DNS = servers
		}
		a.submitPlan(applyJob{plan: pagePlan(ad, "DNS 页", configsvc.WriteDNS, configsvc.DNSTargetMode(ad.Name, dnsMode, servers), req)})
	default:
		a.setStatus("✗ 「其他功能」页没有可单独应用的列表")
	}
}

// pagePlan freezes a page-only write as a plan.
func pagePlan(ad netcfg.Adapter, source string, kind configsvc.WriteKind, target configsvc.Target, req netcfg.Request) configsvc.Plan {
	return configsvc.NewPlan(configsvc.Intent{Source: source, Adapter: ad, Target: target, Request: req, Write: kind}, ad)
}

// reloadLog reads the last logTailLines lines of network_config.log for the
// LogView window. The text goes into LogText; where those lines sit in the
// file, and a read error, are kept by the store (LastLogTail) for the view.
func (a *App) reloadLog() {
	a.startLogRead(logTailLines, nil)
}

// releaseIP, renewIP and flushDNS are the advanced page's ipconfig actions.
func (a *App) releaseIP() {
	if !a.permitWrite(true) {
		return
	}
	ad := a.currentAdapter()
	if ad.Name == "" {
		a.setActionStatus("advanced", nsLabel("释放 IP 地址", "Release IP address"), "✗ 没有可用的网卡")
		return
	}
	a.cancelAdapterSync()
	a.asyncAction("advanced", nsLabel("释放 IP 地址", "Release IP address"), "正在释放 IP 地址…", func() (string, error) {
		out, err := netcfg.Release(ad.Name)
		list, _ := netcfg.List()
		host, _ := hostsys.Current()
		a.post(func() {
			a.applyRefreshedData(list, host, false)
			a.RefreshTrayMenu()
		})
		return strings.TrimSpace(out), err
	})
}

func (a *App) renewIP() {
	if !a.permitWrite(true) {
		return
	}
	ad := a.currentAdapter()
	if ad.Name == "" {
		a.setActionStatus("advanced", nsLabel("更新 IP 地址", "Renew IP address"), "✗ 没有可用的网卡")
		return
	}
	a.cancelAdapterSync()
	a.asyncAction("advanced", nsLabel("更新 IP 地址", "Renew IP address"), "正在更新 IP 地址…", func() (string, error) {
		out, err := netcfg.Renew(ad.Name)
		list, _ := netcfg.List()
		host, _ := hostsys.Current()
		a.post(func() {
			// The renewed lease is recorded before the refresh so the passive
			// recorder sees it as the adapter's latest and adds no twin.
			a.recordDHCPFromAdapters(list, "更新IP", ad.Name)
			a.applyRefreshedData(list, host, false)
			a.RefreshTrayMenu()
		})
		return strings.TrimSpace(out), err
	})
}

func (a *App) flushDNS() {
	if !a.permitWrite(true) {
		return
	}
	a.asyncAction("advanced", nsLabel("清除 DNS 缓存", "Flush DNS cache"), "正在清除 DNS 解析程序缓存…", func() (string, error) {
		out, err := netcfg.FlushDNS()
		return strings.TrimSpace(out), err
	})
}

// openNetworkConnections launches ncpa.cpl without blocking the UI thread.
func (a *App) openNetworkConnections() {
	if err := netcfg.OpenNetworkConnections(); err != nil {
		a.setStatus("✗ 打开网络连接失败：" + err.Error())
		return
	}
	a.setStatus("已打开 Windows 网络连接")
}
