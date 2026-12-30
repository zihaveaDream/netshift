package ui

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"netshift/internal/configsvc"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/store"
	"netshift/internal/tasks"
)

// Snapshot sources.
const (
	snapshotSourceChange   = "修改配置"
	snapshotSourceRollback = "回退上次"
	snapshotSourceRestore  = "快照恢复"
	snapshotSourceTimed    = "倒计时恢复"
	snapshotSourceConfirm  = "未确认恢复"
	snapshotSourceExit     = "退出前恢复"
)

// snapshotPageSize is how many records the history window lists at a time.
const snapshotPageSize = 40

// restoreExecutor is everything a restore does to the system: the writes,
// the read-back, and the reads of what the adapter list does not carry.
// Production wraps the netcfg functions; tests install fakes, so no test
// can reach netsh. readDNS and readMetric are nil until the integration
// provides background reads: an adapter whose mode was not read stays
// unknown in the record, never guessed.
type restoreExecutor struct {
	apply         func(netcfg.Request) error
	applyGateways func(adapter string, gateways []model.Gateway) error
	readback      func() ([]netcfg.Adapter, error)
	readDNS       func(name string) netcfg.DNSConfig
	readMetric    func(index int) netcfg.InterfaceMetric
}

func productionRestoreExecutor() restoreExecutor {
	return restoreExecutor{
		apply: func(r netcfg.Request) error {
			_, err := writeRequest(r)
			return err
		},
		applyGateways: func(adapter string, gateways []model.Gateway) error {
			_, err := writeGateway(adapter, gateways)
			return err
		},
		readback: func() ([]netcfg.Adapter, error) { return readbackList() },
	}
}

// historyEntry is one adapter's history as the app holds it: the published
// history (never mutated; a change publishes a new one) behind a lock that
// serializes this adapter's transactions, and the error of the first load,
// which nothing is built on until a reload succeeds.
type historyEntry struct {
	mu      sync.Mutex
	h       *model.AdapterHistory
	loadErr error
}

// SnapshotState is the configuration history: the records per adapter, the
// history window's state, and the temporary configurations with their
// timer. The entries map is reached from the UI thread, from the work
// goroutines that finish a change, and from the timer, so it is locked; the
// window's fields are the UI thread's own.
type SnapshotState struct {
	mu        sync.Mutex
	entries   map[string]*historyEntry // by store.SnapshotKey
	err       string                   // the last history failure, for the window
	now       func() time.Time         // the clock the plans run on; tests fix it
	timerStop chan struct{}
	timerOn   bool
	exec      restoreExecutor

	// The window.
	Query       string
	Adapter     string // the adapter filter by connection name, "" or 全部网卡 for all
	Location    string
	Selected    string // the record shown in the read-only comparison dialog
	comparison  *model.Snapshot
	CompareWith string // the record to compare with, "" for the live adapter
	Page        int
	pageKey     string
	ConfirmID   string   // the restore waiting for the user's confirmation
	ConfirmWhy  []string // the external changes it would overwrite
	PlanID      string   // the schedule dialog's record
	PlanMinutes int
	PlanConfirm int
	NoteID      string
	NoteText    string
	restoring   map[string]bool // restores in flight, by record, so a second start is a no-op
	// manualPreview 是历史窗口手动恢复的对比与二次确认状态，仅 UI 线程读写。
	manualPreview *restorePreviewState

	// The exit question.
	ExitOpen  bool
	ExitAfter func()
	exitOK    bool     // set once the user answered: the quit may go on
	exitQueue []string // the restores 退出前恢复 still has to run, in order
	exitNote  string   // why the exit stopped, for the window

	// Found at start: the records the last run left unfinished.
	StartedAt         time.Time
	UnfinishedAtStart int
}

// newSnapshotState is the state before anything was read.
func newSnapshotState() SnapshotState {
	return SnapshotState{entries: map[string]*historyEntry{}, restoring: map[string]bool{}, exec: productionRestoreExecutor()}
}

// readSnapshots reads every adapter's history file. It touches nothing but
// the store, so it may run on any goroutine.
func (a *App) readSnapshots() ([]*model.AdapterHistory, []error) {
	return a.store.LoadAllSnapshots()
}

// applySnapshots publishes the histories the start read and counts the
// temporary configurations the previous run left: every plan taken before
// this run started, due or not. They are shown in the history window and
// never restored without the user.
func (a *App) applySnapshots(histories []*model.AdapterHistory, errs []error) {
	a.publishSnapshots(histories, errs, a.clock())
}

func (a *App) publishSnapshots(histories []*model.AdapterHistory, errs []error, startedAt time.Time) {
	a.Snap.mu.Lock()
	defer a.Snap.mu.Unlock()
	a.Snap.entries = map[string]*historyEntry{}
	for _, h := range histories {
		a.Snap.entries[store.SnapshotKey(h.Adapter.GUID)] = &historyEntry{h: h}
	}
	a.Snap.StartedAt = startedAt
	var msgs []string
	for _, err := range errs {
		msgs = append(msgs, err.Error())
	}
	a.Snap.err = strings.Join(msgs, "；")
	n := 0
	for _, h := range histories {
		for _, s := range h.Entries {
			if s.Pending() && a.unfinishedAtStartUnlocked(s) {
				n++
			}
		}
	}
	a.Snap.UnfinishedAtStart = n
}

// unfinishedAtStart reports whether a pending plan is a previous run's:
// taken before this run started. Such a plan is this run's to show only —
// never fired by its timer, never re-armed — until the user restores or
// keeps it.
func (a *App) unfinishedAtStart(s *model.Snapshot) bool {
	a.Snap.mu.Lock()
	defer a.Snap.mu.Unlock()
	return a.unfinishedAtStartUnlocked(s)
}

func (a *App) unfinishedAtStartUnlocked(s *model.Snapshot) bool {
	return s.Restore != nil && s.At.Before(a.Snap.StartedAt)
}

// loadSnapshots reads every history and publishes it, for the synchronous
// start (New) and the tests.
func (a *App) loadSnapshots() {
	histories, errs := a.readSnapshots()
	a.applySnapshots(histories, errs)
}

// announceUnfinishedSnapshots puts the unfinished temporary configurations
// the start found in the status bar, unless something more urgent is there.
func (a *App) announceUnfinishedSnapshots() {
	n := a.UnfinishedSnapshots()
	if n == 0 {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.status == "就绪" || a.status == "" {
		a.status = fmt.Sprintf("⚠ 发现 %d 项上次运行未完成的临时配置，请在「配置历史」中恢复或保留", n)
	}
}

// UnfinishedSnapshots is what the start found: the temporary configurations
// the last run did not finish.
func (a *App) UnfinishedSnapshots() int {
	a.Snap.mu.Lock()
	defer a.Snap.mu.Unlock()
	return a.Snap.UnfinishedAtStart
}

// SnapshotErr is the last history failure.
func (a *App) SnapshotErr() string {
	a.Snap.mu.Lock()
	defer a.Snap.mu.Unlock()
	return a.Snap.err
}

func (a *App) clock() time.Time {
	if a.Snap.now != nil {
		return a.Snap.now()
	}
	return time.Now()
}

func (a *App) setSnapshotErr(err error) {
	a.Snap.mu.Lock()
	defer a.Snap.mu.Unlock()
	if err == nil {
		a.Snap.err = ""
		return
	}
	a.Snap.err = err.Error()
}

// snapshotWritable refuses a change to the history while the first load is
// still running (the data it depends on is not in) or after Shutdown.
func (a *App) snapshotWritable() error {
	if a.isClosed() {
		return errors.New("程序已关闭，不再更改配置历史")
	}
	if a.isLoading() {
		return errors.New("数据尚未加载完成，暂不能更改配置历史")
	}
	return nil
}

// identityOf is the record identity of an adapter as the list gives it.
func identityOf(ad netcfg.Adapter) model.AdapterIdentity {
	return model.AdapterIdentity{GUID: strings.TrimSpace(ad.GUID), Name: ad.Name, MAC: ad.MAC, Index: ad.Index, Description: ad.Description}
}

// stateOf is an adapter's configuration as a record keeps it. The DNS
// source and the metric come from the adapter's own readings and nowhere
// else: not read is unknown, not guessed from a target or an earlier state.
func stateOf(ad netcfg.Adapter) model.ConfigState {
	cs := model.ConfigState{DHCP: ad.DHCP, IPv4: append([]string(nil), ad.IPv4...), Masks: append([]string(nil), ad.Masks...), DNS: append([]string(nil), ad.DNS...)}
	for _, gw := range ad.Gateways {
		if gw = strings.TrimSpace(gw); gw != "" {
			g := model.Gateway{Addr: gw}
			if metric, known := ad.GatewayMetrics[gw]; known {
				g.Metric = metric
			}
			cs.Gateways = append(cs.Gateways, g)
		}
	}
	switch ad.DNSMode.Mode {
	case model.ModeAuto:
		cs.DNSSource = model.DNSSourceAuto
	case model.ModeManual:
		cs.DNSSource = model.DNSSourceManual
	}
	if m := ad.InterfaceMetric; m.Read {
		cs.Metric = model.MetricRecord{Value: m.Value}
		switch m.Automatic {
		case netcfg.Yes:
			cs.Metric.Mode = model.MetricModeAuto
		case netcfg.No:
			cs.Metric.Mode = model.MetricModeManual
		}
	}
	return cs
}

// fillReadings reads the DNS source and the metric the adapter list does
// not carry, when the integration provided the readers; an adapter that
// already carries a reading, or a reader that is missing, leaves the
// field unknown.
func (a *App) fillReadings(ad *netcfg.Adapter) {
	if ad.DNSMode.Known() && ad.InterfaceMetric.Read {
		return
	}
	a.Snap.mu.Lock()
	exec := a.Snap.exec
	a.Snap.mu.Unlock()
	if !ad.DNSMode.Known() && exec.readDNS != nil && ad.Name != "" {
		if cfg := exec.readDNS(ad.Name); cfg.Known() {
			ad.DNSMode = cfg
		}
	}
	if !ad.InterfaceMetric.Read && exec.readMetric != nil && ad.Index != 0 {
		if m := exec.readMetric(ad.Index); m.Read {
			ad.InterfaceMetric = m
		}
	}
}

// stateRequest is the write that puts a recorded state back, narrowed to
// scope: every field the scope leaves out is 保持, so a DNS-only restore
// never touches the address, the gateways or the metric, and a DNS source
// that was not read stays as it is whatever servers the record holds.
func stateRequest(adapter string, cs model.ConfigState, scope model.Scope) netcfg.Request {
	req := netcfg.Request{Adapter: adapter, AddressMode: model.ModeKeep, DNSMode: model.ModeKeep, InterfaceMetric: model.MetricSetting{Mode: model.ModeKeep}}
	if scope&(model.ScopeMode|model.ScopeAddresses) != 0 {
		req.DHCP = cs.DHCP
		if cs.DHCP {
			req.AddressMode = model.ModeAuto
		} else {
			req.AddressMode, req.IPv4, req.Masks = model.ModeManual, append([]string(nil), cs.IPv4...), append([]string(nil), cs.Masks...)
		}
		if scope&model.ScopeGateways != 0 {
			req.Gateways = append([]model.Gateway(nil), cs.Gateways...)
		}
	}
	if scope&model.ScopeDNS != 0 && cs.DNSKnown() {
		req.DNSMode = cs.DNSMode()
		if req.DNSMode == model.ModeManual {
			// The servers only with 手动; automatic carries none, whatever the
			// record listed as in effect.
			req.DNS = append([]string(nil), cs.DNS...)
		}
	}
	if scope&model.ScopeMetric != 0 {
		req.InterfaceMetric = cs.MetricSetting()
	}
	return req
}

// stateTarget is the read-back target of a recorded state with the fields
// the list reads, for telling the live adapter from it. The DNS servers
// compare whatever their source, as the list shows them; a source whose
// read failed leaves them out, as nothing can vouch for them.
func stateTarget(adapter string, cs model.ConfigState) configsvc.Target {
	return configsvc.FullTarget(stateRequest(adapter, cs, cs.RestoreScope()))
}

// scopedTarget narrows a target to the fields in scope.
func scopedTarget(t configsvc.Target, scope model.Scope) configsvc.Target {
	t.Scope &= configsvc.Scope(scope)
	if t.Scope&configsvc.ScopeAddresses == 0 {
		t.IPv4, t.Masks = nil, nil
	}
	if t.Scope&configsvc.ScopeGateways == 0 {
		t.Gateways = nil
	}
	if t.Scope&configsvc.ScopeDNS == 0 {
		t.DNS, t.DNSAuto = nil, false
	}
	return t
}

// stateChanges lists the fields where the live adapter differs from the
// recorded state, as the read-back would name them.
func stateChanges(adapter string, cs model.ConfigState, live netcfg.Adapter) []configsvc.Item {
	return diffItems(configsvc.Compare(stateTarget(adapter, cs), live))
}

// diffItems keeps the items that differ.
func diffItems(d configsvc.Diff) []configsvc.Item {
	var out []configsvc.Item
	for _, it := range d.Items {
		if it.State == configsvc.StateDiffer {
			out = append(out, it)
		}
	}
	return out
}

func changeLines(items []configsvc.Item) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		s := string(it.Field)
		switch {
		case it.Target == "":
			s += "：" + it.Actual + "（多出）"
		case it.Actual == "":
			s += "：" + it.Target + "（缺少）"
		default:
			s += "：记录 " + it.Target + "，当前 " + it.Actual
		}
		if it.Detail != "" {
			s += "，" + it.Detail
		}
		out = append(out, s)
	}
	return out
}

func fieldNames(items []configsvc.Item) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, string(it.Field))
	}
	return out
}

// entry returns the adapter's history entry, loading its file the first
// time. A load error is kept with the entry: nothing is built on the empty
// history until a reload succeeds.
func (a *App) entry(guid string) (*historyEntry, error) {
	key := store.SnapshotKey(guid)
	if key == "" {
		return nil, fmt.Errorf("网卡缺少 GUID，无法按网卡保存配置快照")
	}
	a.Snap.mu.Lock()
	if a.Snap.entries == nil {
		a.Snap.entries = map[string]*historyEntry{}
	}
	if e, ok := a.Snap.entries[key]; ok {
		a.Snap.mu.Unlock()
		return e, e.loadErr
	}
	a.Snap.mu.Unlock()
	h, err := a.store.LoadSnapshots(model.AdapterIdentity{GUID: strings.TrimSpace(guid)})
	e := &historyEntry{h: h, loadErr: err}
	a.Snap.mu.Lock()
	if current, ok := a.Snap.entries[key]; ok {
		a.Snap.mu.Unlock()
		return current, current.loadErr
	}
	if a.Snap.entries == nil {
		a.Snap.entries = map[string]*historyEntry{}
	}
	a.Snap.entries[key] = e
	a.Snap.mu.Unlock()
	if err != nil {
		a.setSnapshotErr(fmt.Errorf("读取配置历史失败：%w", err))
	}
	return e, err
}

// historyFor returns the adapter's published history, read-only.
func (a *App) historyFor(guid string) (*model.AdapterHistory, error) {
	e, err := a.entry(guid)
	if err != nil {
		return nil, err
	}
	a.Snap.mu.Lock()
	h := e.h
	a.Snap.mu.Unlock()
	return h, nil
}

// transact changes the adapter's history through fn on a deep copy and
// commits the copy only once the store wrote it: a change that fails, in
// fn or on disk, leaves the published history, its plans and its notes as
// they were. The adapter's transactions take turns.
func (a *App) transact(guid string, fn func(h *model.AdapterHistory) error) error {
	if err := a.LaunchWriteBlocked(); err != nil {
		return err
	}
	e, err := a.entry(guid)
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.loadErr != nil {
		return e.loadErr
	}
	a.Snap.mu.Lock()
	cand := e.h.CloneDeep()
	a.Snap.mu.Unlock()
	if err := fn(cand); err != nil {
		return err
	}
	if err := a.store.SaveSnapshots(cand); err != nil {
		a.setSnapshotErr(fmt.Errorf("保存配置历史失败：%w", err))
		return err
	}
	a.Snap.mu.Lock()
	e.h = cand
	if strings.HasPrefix(a.Snap.err, "保存配置历史失败") || strings.HasPrefix(a.Snap.err, "读取配置历史失败") {
		a.Snap.err = ""
	}
	a.Snap.mu.Unlock()
	return nil
}

// errUnchanged is fn's way out of a transaction without a change and
// without a write.
var errUnchanged = errors.New("未更改")

func unchangedToNil(err error) error {
	if errors.Is(err, errUnchanged) {
		return nil
	}
	return err
}

// SaveSnapshotBefore is the entry of the unified pipeline: it records the
// adapter's state as the caller just read it (ad), the fields the change
// will touch and what makes it, and persists the record before anything is
// written. An adapter without a GUID, or a history file that cannot be
// written, is an error, and the caller must not write: nothing may depend
// on a restore the file does not hold, and nothing is kept in memory for a
// save that failed. The returned id is what FinishSnapshot and the
// operation result refer to.
func (a *App) SaveSnapshotBefore(ad netcfg.Adapter, scope model.Scope, source, location string, target *model.ConfigState) (string, error) {
	return a.saveSnapshotBefore(ad, scope, source, location, target, true)
}

// saveSnapshotBefore persists a record; remember says whether the in-memory
// latest snapshot moves to it. The unified pipeline persists on its worker
// goroutine and updates the in-memory snapshot on the UI thread only once
// the write actually changed something.
func (a *App) saveSnapshotBefore(ad netcfg.Adapter, scope model.Scope, source, location string, target *model.ConfigState, remember bool) (string, error) {
	if err := a.snapshotWritable(); err != nil {
		return "", err
	}
	if strings.TrimSpace(ad.Name) == "" {
		return "", fmt.Errorf("没有目标网卡，未保存配置快照")
	}
	id := identityOf(ad)
	if !id.Known() {
		a.Snap.mu.Lock()
		a.Snap.err = "网卡 " + ad.Name + " 缺少 GUID，本次快照只在内存中保留，不能写入历史"
		a.Snap.mu.Unlock()
		return "", fmt.Errorf("网卡 %s 缺少 GUID，无法按网卡保存配置快照", ad.Name)
	}
	a.fillReadings(&ad)
	now := a.clock()
	var rec *model.Snapshot
	err := a.transact(id.GUID, func(h *model.AdapterHistory) error {
		h.Adapter = id
		rec = &model.Snapshot{
			ID: h.UniqueID(model.NewSnapshotID(id, now)), Adapter: id, At: now, Scope: scope, Source: source, Location: location,
			Before: stateOf(ad), Target: target,
		}
		h.Add(rec)
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("保存 %s 的配置快照失败，未执行变更：%w", ad.Name, err)
	}
	if remember {
		a.rememberSnapshot(rec, ad)
	}
	return rec.ID, nil
}

// FinishSnapshot records how the change went: the state read back after it
// and the verdict, in the record SaveSnapshotBefore made. The read-back must
// come from the record's own adapter — by GUID — or nothing changes.
func (a *App) FinishSnapshot(id string, after netcfg.Adapter, result string) error {
	if err := a.snapshotWritable(); err != nil {
		return err
	}
	key, _, ok := splitSnapshotID(id)
	if !ok {
		return fmt.Errorf("快照编号无效：%s", id)
	}
	if after.Name != "" {
		if strings.TrimSpace(after.GUID) == "" {
			return fmt.Errorf("回读来自网卡 %s（缺少 GUID），无法确认是快照 %s 的网卡，历史未改动", after.Name, id)
		}
		if store.SnapshotKey(after.GUID) != key {
			return fmt.Errorf("回读来自网卡 %s（%s），不是快照 %s 的网卡，历史未改动", after.Name, after.GUID, id)
		}
	}
	return a.transact(key, func(h *model.AdapterHistory) error {
		rec, i := h.Find(id)
		if i < 0 {
			return fmt.Errorf("快照 %s 不在历史中", id)
		}
		rec = rec.Clone()
		rec.After = nil
		if after.Name != "" {
			filled := after
			a.fillReadings(&filled)
			st := stateOf(filled)
			rec.After = &st
		}
		rec.Result = result
		rec.DoneAt = a.clock()
		h.Entries[i] = rec
		return nil
	})
}

// splitSnapshotID reads the adapter key out of a record id.
func splitSnapshotID(id string) (key string, stamp string, ok bool) {
	i := strings.LastIndexByte(id, '@')
	if i <= 0 || i == len(id)-1 {
		return "", "", false
	}
	return store.SnapshotKey(id[:i]), id[i+1:], true
}

// rememberSnapshot keeps the record as the adapter's latest, for 回退上次.
// SaveSnapshotBefore calls it from the execution goroutine, so the map is
// guarded by the snapshot lock like the other readers.
func (a *App) rememberSnapshot(rec *model.Snapshot, ad netcfg.Adapter) {
	state := rec.Before.Clone()
	a.Snap.mu.Lock()
	defer a.Snap.mu.Unlock()
	if a.snapshots == nil {
		a.snapshots = map[string]AdapterSnapshot{}
	}
	a.snapshots[ad.Name] = AdapterSnapshot{ID: rec.ID, GUID: rec.Adapter.GUID, Name: ad.Name, At: rec.At,
		State: state, Request: rollbackRequest(ad.Name, state), Summary: rec.Before.Summary()}
}

// recordOf finds a record by id in the published histories and returns a copy.
func (a *App) recordOf(id string) (*model.AdapterHistory, *model.Snapshot) {
	key, _, ok := splitSnapshotID(id)
	if !ok {
		return nil, nil
	}
	h, err := a.historyFor(key)
	if err != nil || h == nil {
		return nil, nil
	}
	a.Snap.mu.Lock()
	defer a.Snap.mu.Unlock()
	if rec, i := h.Find(id); i >= 0 {
		return h, rec.Clone()
	}
	return nil, nil
}

// updateRecord changes a record through a transaction; fn returning false
// leaves the history as it was.
func (a *App) updateRecord(id string, fn func(rec *model.Snapshot) bool) error {
	key, _, ok := splitSnapshotID(id)
	if !ok {
		return fmt.Errorf("快照编号无效：%s", id)
	}
	return a.transact(key, func(h *model.AdapterHistory) error {
		rec, i := h.Find(id)
		if i < 0 {
			return fmt.Errorf("快照 %s 不在历史中", id)
		}
		rec = rec.Clone()
		if !fn(rec) {
			return errUnchanged
		}
		h.Entries[i] = rec
		return nil
	})
}

// SetSnapshotNote sets a record's note.
func (a *App) SetSnapshotNote(id, note string) error {
	if err := a.snapshotWritable(); err != nil {
		return err
	}
	return unchangedToNil(a.updateRecord(id, func(rec *model.Snapshot) bool {
		rec.Note = strings.TrimSpace(note)
		return true
	}))
}

// LockSnapshot marks or unmarks a record important.
func (a *App) LockSnapshot(id string, locked bool) error {
	if err := a.snapshotWritable(); err != nil {
		return err
	}
	return unchangedToNil(a.updateRecord(id, func(rec *model.Snapshot) bool {
		rec.Locked = locked
		return true
	}))
}

// ScheduleRestore makes the record's change temporary: the recorded state
// goes back after minutes (0: when the app exits), and unless the user
// keeps the change within confirmSeconds (0: no such window). The plan is
// committed before the timer is armed, and an adapter has one plan at a
// time. A plan of the last run, found unfinished at the start, cannot be
// re-armed: keep it or restore it.
func (a *App) ScheduleRestore(id string, minutes, confirmSeconds int) error {
	if err := a.snapshotWritable(); err != nil {
		return err
	}
	if minutes < 0 || confirmSeconds < 0 || minutes > 24*60 {
		return fmt.Errorf("临时保留时间无效")
	}
	key, _, ok := splitSnapshotID(id)
	if !ok {
		return fmt.Errorf("快照编号无效：%s", id)
	}
	err := a.transact(key, func(h *model.AdapterHistory) error {
		rec, i := h.Find(id)
		if i < 0 {
			return fmt.Errorf("快照 %s 不在历史中", id)
		}
		if a.unfinishedAtStart(rec) {
			return fmt.Errorf("该项是上次运行未完成的临时配置，不能重新计时；请恢复或保留它")
		}
		for _, other := range h.Entries {
			if other.ID != id && other.Pending() {
				return fmt.Errorf("网卡 %s 已有一项待恢复的临时配置（%s），先处理它再设定", rec.Adapter.Name, other.Restore.DueText(a.clock()))
			}
		}
		rec = rec.Clone()
		now := a.clock()
		plan := &model.RestorePlan{Mode: model.RestoreSession}
		if minutes > 0 {
			plan.Mode, plan.Minutes, plan.Due = model.RestoreTimed, minutes, now.Add(time.Duration(minutes)*time.Minute)
		}
		if confirmSeconds > 0 {
			plan.Confirm = &model.ConfirmWindow{Seconds: confirmSeconds, Due: now.Add(time.Duration(confirmSeconds) * time.Second)}
		}
		rec.Restore = plan
		h.Entries[i] = rec
		return nil
	})
	if err != nil {
		return err
	}
	a.ensureSnapshotTimer()
	if line := a.planStatus(); line != "" {
		a.setStatus(line)
	}
	return nil
}

// ExtendRestore pushes a timed plan's due time forward by minutes.
func (a *App) ExtendRestore(id string, minutes int) error {
	if err := a.snapshotWritable(); err != nil {
		return err
	}
	if minutes <= 0 {
		return fmt.Errorf("延长的时间必须大于 0")
	}
	key, _, ok := splitSnapshotID(id)
	if !ok {
		return fmt.Errorf("快照编号无效：%s", id)
	}
	err := a.transact(key, func(h *model.AdapterHistory) error {
		rec, i := h.Find(id)
		if i < 0 {
			return fmt.Errorf("快照 %s 不在历史中", id)
		}
		if rec.Restore == nil || rec.Restore.Mode != model.RestoreTimed || rec.Restore.Held != "" {
			return fmt.Errorf("该记录没有进行中的限时临时配置")
		}
		rec = rec.Clone()
		rec.Restore.Due = rec.Restore.Due.Add(time.Duration(minutes) * time.Minute)
		rec.Restore.Extended++
		h.Entries[i] = rec
		return nil
	})
	if err == nil {
		a.setStatus(a.planStatus())
	}
	return err
}

// KeepRestore drops the plan: the change stays for good. Only a committed
// drop counts; a drop the file could not hold is an error and the plan
// stays.
func (a *App) KeepRestore(id string) error {
	if err := a.snapshotWritable(); err != nil {
		return err
	}
	key, _, ok := splitSnapshotID(id)
	if !ok {
		return fmt.Errorf("快照编号无效：%s", id)
	}
	err := a.transact(key, func(h *model.AdapterHistory) error {
		rec, i := h.Find(id)
		if i < 0 {
			return fmt.Errorf("快照 %s 不在历史中", id)
		}
		if rec.Restore == nil {
			return errUnchanged
		}
		rec = rec.Clone()
		rec.Restore = nil
		if rec.Note == "" {
			rec.Note = "已保留"
		}
		h.Entries[i] = rec
		return nil
	})
	if errors.Is(err, errUnchanged) {
		// No plan to drop: nothing saved, nothing claimed.
		return nil
	}
	if err != nil {
		return err
	}
	a.releaseSnapshotTimer()
	if line := a.planStatus(); line != "" {
		a.setStatus(line)
	} else {
		a.setStatus("✓ 已保留本次变更，不再自动恢复")
	}
	return nil
}

// PendingRestores lists the records with a plan, newest first, over every
// adapter, the ones held for the user and the last run's included. The
// published histories never change in place, so the records are read
// as they are.
func (a *App) PendingRestores() []*model.Snapshot {
	a.Snap.mu.Lock()
	defer a.Snap.mu.Unlock()
	var out []*model.Snapshot
	for _, e := range a.Snap.entries {
		out = append(out, e.h.Pending()...)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out
}

// planStatus is the status line of the plans in flight: this run's, not
// held.
func (a *App) planStatus() string {
	pending := a.PendingRestores()
	now := a.clock()
	var active []*model.Snapshot
	for _, s := range pending {
		if s.Restore.Held == "" && !a.unfinishedAtStart(s) {
			active = append(active, s)
		}
	}
	switch len(active) {
	case 0:
		return ""
	case 1:
		s := active[0]
		return fmt.Sprintf("⏱ [%s] 临时配置：%s；「保留」可取消自动恢复", s.Adapter.Name, s.Restore.DueText(now))
	default:
		return fmt.Sprintf("⏱ %d 项临时配置待恢复，最近的一项 %s", len(active), active[0].Restore.DueText(now))
	}
}

// ensureSnapshotTimer starts the one-second timer of the plans; it runs
// only with a window, and only while a plan of this run is pending.
func (a *App) ensureSnapshotTimer() {
	a.Snap.mu.Lock()
	defer a.Snap.mu.Unlock()
	if a.Snap.timerOn || a.main == nil || !a.anyActiveUnlocked() {
		return
	}
	a.Snap.timerOn = true
	a.Snap.timerStop = make(chan struct{})
	stop := a.Snap.timerStop
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				a.post(func() { a.snapshotTick(time.Now()) })
			}
		}
	}()
}

// releaseSnapshotTimer stops the timer once no plan of this run is left.
func (a *App) releaseSnapshotTimer() {
	a.Snap.mu.Lock()
	defer a.Snap.mu.Unlock()
	if a.Snap.timerOn && !a.anyActiveUnlocked() {
		a.stopTimerUnlocked()
	}
}

// stopSnapshotTimer stops the timer for good, at Shutdown.
func (a *App) stopSnapshotTimer() {
	a.Snap.mu.Lock()
	defer a.Snap.mu.Unlock()
	if a.Snap.timerOn {
		a.stopTimerUnlocked()
	}
}

func (a *App) stopTimerUnlocked() {
	close(a.Snap.timerStop)
	a.Snap.timerOn = false
}

// anyActiveUnlocked reports whether a plan of this run is pending; the
// caller holds mu. The last run's plans and held ones do not keep a timer.
func (a *App) anyActiveUnlocked() bool {
	now := a.clock()
	started := a.Snap.StartedAt
	for _, e := range a.Snap.entries {
		for _, s := range e.h.Pending() {
			if s.Restore.Held == "" && !s.At.Before(started) && s.Restore.Pending(now) {
				return true
			}
		}
	}
	return false
}

// snapshotTick is the timer's step at now: a confirm window that closed
// restores the change at once; a due time that passed restores it. A plan
// of the last run, or one held for the user, is never fired by the timer.
// It runs on the UI thread; tests call it with their clock.
func (a *App) snapshotTick(now time.Time) {
	for _, s := range a.PendingRestores() {
		plan := s.Restore
		if plan == nil || plan.Held != "" || a.unfinishedAtStart(s) {
			continue
		}
		switch {
		case plan.Confirm != nil && !now.Before(plan.Confirm.Due):
			a.restoreSnapshotRecord(s.ID, snapshotSourceConfirm, false)
		case plan.Mode == model.RestoreTimed && plan.Confirm == nil && !now.Before(plan.Due):
			a.restoreSnapshotRecord(s.ID, snapshotSourceTimed, false)
		}
	}
	if line := a.planStatus(); line != "" && !a.busyNow() && strings.HasPrefix(a.statusText(), "⏱") {
		a.setStatus(line)
	}
}

// liveAdapterFor re-reads the machine for the adapter a record was taken
// from: by GUID, whatever its name is now, and by name only for a record
// without a GUID (the in-memory snapshots). The list is read fresh, never
// the UI's cache, so a renamed or swapped adapter is seen as it is.
func (a *App) liveAdapterFor(rec *model.Snapshot) (netcfg.Adapter, bool, error) {
	a.Snap.mu.Lock()
	read := a.Snap.exec.readback
	a.Snap.mu.Unlock()
	if read == nil {
		return netcfg.Adapter{}, false, errors.New("没有网卡列表的读取途径")
	}
	list, err := read()
	if err != nil {
		return netcfg.Adapter{}, false, err
	}
	for _, ad := range list {
		guid := strings.TrimSpace(ad.GUID)
		switch {
		case rec.Adapter.GUID != "" && guid != "":
			if store.SnapshotKey(guid) == store.SnapshotKey(rec.Adapter.GUID) {
				return ad, true, nil
			}
		case rec.Adapter.GUID == "" && guid == "" && ad.Name == rec.Adapter.Name:
			return ad, true, nil
		}
	}
	return netcfg.Adapter{}, false, nil
}

// RestoreSnapshot puts the recorded state back, through the same checks the
// window's 恢复 button makes: identity, and the external changes that need
// the user's confirmation unless force is set. It is the entry for callers
// that already asked.
func (a *App) RestoreSnapshot(id string, force bool) {
	a.restoreSnapshotRecord(id, snapshotSourceRestore, force)
}

// restoreSnapshotRecord carries out the restore of a record under source:
// the live re-read, the identity check, the confirmation of external
// changes unless force, then the write through executeRestorePlan with
// completeRestore at the end. The plan stays on the record until the
// restore is verified; a failed, cancelled or unverified one holds it with
// the reason for the user to retry.
func (a *App) restoreSnapshotRecord(id, source string, force bool) {
	if err := a.snapshotWritable(); err != nil {
		a.setActionStatus("main", nsLabel("另存预设", "Save preset"), "✗ "+err.Error())
		return
	}
	if a.busyNow() {
		return // the timer tries again; a click would see the busy buttons disabled
	}
	_, rec := a.recordOf(id)
	if rec == nil {
		a.setActionStatus("main", nsLabel("另存预设", "Save preset"), "✗ 快照 "+id+" 不在配置历史中")
		return
	}
	live, found, err := a.liveAdapterFor(rec)
	switch {
	case err != nil:
		a.holdRestore(id, "读取网卡列表失败")
		a.setStatus(fmt.Sprintf("✗ 恢复前无法读取网卡列表，已停止自动恢复：%v", err))
		return
	case !found:
		a.holdRestore(id, "网卡已不存在或被更换")
		a.setStatus(fmt.Sprintf("✗ 无法恢复：网卡 [%s] 已不存在或被更换，已停止自动恢复", rec.Adapter.Name))
		return
	}
	a.restoreRecord(rec, live, source, force)
}

// restoreRecord is the shared part of a restore for a record and the live
// adapter just read for it: the scope-limited plan, the external changes,
// and the execution. A record without an id (an in-memory snapshot) is
// restored but not recorded.
func (a *App) restoreRecord(rec *model.Snapshot, live netcfg.Adapter, source string, force bool) {
	id := rec.ID
	plan, err := planRestore(rec, live)
	if err != nil {
		if id != "" {
			a.holdRestore(id, err.Error())
		}
		a.setStatus("✗ 无法恢复：" + err.Error())
		return
	}
	if len(plan.steps) == 0 {
		if id != "" {
			_ = unchangedToNil(a.updateRecord(id, func(r *model.Snapshot) bool {
				if r.Restore == nil {
					return false
				}
				r.Restore = nil
				return true
			}))
		}
		a.releaseSnapshotTimer()
		a.setStatus(fmt.Sprintf("✓ [%s] 已符合快照 %s 的配置，无需恢复", rec.Adapter.Name, rec.At.Format("15:04:05")))
		return
	}
	if len(plan.external) > 0 && !force {
		if id != "" {
			a.holdRestore(id, "外部修改")
		}
		a.Snap.ConfirmID = id
		a.Snap.ConfirmWhy = changeLines(plan.external)
		a.setStatus(fmt.Sprintf("⚠ [%s] 在快照之后被外部修改（%s），恢复前请在「配置历史」中确认", rec.Adapter.Name, strings.Join(fieldNames(plan.external), "、")))
		return
	}
	a.Snap.ConfirmID = ""
	a.Snap.ConfirmWhy = nil
	a.freezeRestorePlan(&plan)
	a.executeRestorePlan(plan, source, func(outcome restoreOutcome) {
		outcome.historyErr = a.completeRestore(plan, source, outcome)
		a.showRestoreOutcome(plan, source, outcome)
	})
}

// restoreStep is one write of a restore.
type restoreStep struct {
	name     string               // 跃点, 地址, 网关, DNS
	gateways []model.Gateway      // set: the gateway-only write, through applyGateways
	req      netcfg.Request       // otherwise: the write, with every field's mode
	metric   *model.MetricSetting // set: the metric write, verified through the executor's read
	target   configsvc.Target     // the list's read-back of the step; Scope 0 when the list cannot verify it
}

// restorePlan is what a restore of a record will do: the steps in order,
// the changes the live adapter shows against the record, and the external
// ones against the read-back the record kept.
type restorePlan struct {
	rec      *model.Snapshot
	live     netcfg.Adapter
	identity configsvc.Identity // frozen at restore start: GUID, index and name
	steps    []restoreStep
	scope    model.Scope
	target   configsvc.Target // the list's read-back over every list-verifiable step
	will     []configsvc.Item
	external []configsvc.Item
	summary  string
	// UI values frozen on the UI thread before the restore runs, so the
	// worker never reads mutable form/preset fields.
	site     string
	computer string
}

// planRestore builds the restore of rec onto live: only the fields the
// change touched and the record can vouch for, each with its mode. The
// steps: the metric alone (the list cannot read it back), then the address
// with its gateways and the DNS when both are in scope — one write, as the
// apply paths do — or the gateways alone, or the DNS alone. An external
// change — live against the record's read-back — is listed for the
// confirmation, never undone silently, and never a field the restore does
// not touch.
func planRestore(rec *model.Snapshot, live netcfg.Adapter) (restorePlan, error) {
	scope := rec.Restorable()
	if scope == 0 {
		return restorePlan{}, fmt.Errorf("记录没有可确定恢复的字段（变更范围 %s，DNS 来源%s）", rec.Scope, dnsSourceText(rec.Before))
	}
	before := rec.Before
	adapter := live.Name
	p := restorePlan{rec: rec, live: live, identity: configsvc.IdentityOf(live), scope: scope, summary: before.Summary()}
	if scope&model.ScopeMetric != 0 {
		m := before.MetricSetting()
		p.steps = append(p.steps, restoreStep{name: "跃点", req: netcfg.Request{Adapter: adapter, AddressMode: model.ModeKeep, DNSMode: model.ModeKeep, InterfaceMetric: m}, metric: &m})
	}
	addressScope := scope & (model.ScopeMode | model.ScopeAddresses)
	switch {
	case addressScope != 0:
		// 接口跃点由上一步单独写入；地址步骤只携带本次请求的地址、网关和 DNS。
		req := stateRequest(adapter, before, scope&^model.ScopeMetric)
		t := configsvc.Target{Adapter: adapter, DHCP: req.AddressMode == model.ModeAuto, AddressMode: req.AddressMode, Scope: configsvc.ScopeMode}
		if req.AddressMode == model.ModeManual {
			t.Scope |= configsvc.ScopeAddresses
			t.IPv4, t.Masks = req.IPv4, req.Masks
		}
		if scope&model.ScopeGateways != 0 && req.AddressMode == model.ModeManual {
			t.Scope |= configsvc.ScopeGateways
			t.Gateways = req.Gateways
		}
		name := "地址"
		if req.DNSMode != model.ModeKeep {
			t.Scope |= configsvc.ScopeDNS
			t.DNS, t.DNSAuto, t.DNSMode = req.DNS, req.DNSMode == model.ModeAuto, targetMode(req.DNSMode)
			name = "地址与 DNS"
		}
		p.steps = append(p.steps, restoreStep{name: name, req: req, target: t})
	case scope&model.ScopeGateways != 0:
		p.steps = append(p.steps, restoreStep{name: "网关", gateways: append([]model.Gateway(nil), before.Gateways...),
			target: configsvc.GatewayTarget(adapter, before.Gateways)})
	}
	if scope&model.ScopeDNS != 0 && addressScope == 0 {
		mode := before.DNSMode()
		req := netcfg.Request{Adapter: adapter, AddressMode: model.ModeKeep, DNSMode: mode,
			InterfaceMetric: model.MetricSetting{Mode: model.ModeKeep}}
		if mode == model.ModeManual {
			req.DNS = append([]string(nil), before.DNS...)
		}
		p.steps = append(p.steps, restoreStep{name: "DNS", req: req,
			target: configsvc.Target{Adapter: adapter, DNS: req.DNS, DNSAuto: mode == model.ModeAuto, DNSMode: targetMode(mode), Scope: configsvc.ScopeDNS}})
	}
	p.target = configsvc.Target{Adapter: adapter}
	for _, step := range p.steps {
		t := step.target
		p.target.Scope |= t.Scope
		if t.Scope&configsvc.ScopeAddresses != 0 {
			p.target.IPv4, p.target.Masks = t.IPv4, t.Masks
		}
		if t.Scope&configsvc.ScopeGateways != 0 {
			p.target.Gateways = t.Gateways
		}
		if t.Scope&configsvc.ScopeDNS != 0 {
			p.target.DNS, p.target.DNSAuto, p.target.DNSMode = t.DNS, t.DNSAuto, t.DNSMode
		}
	}
	if p.target.Scope&configsvc.ScopeMode != 0 {
		for _, step := range p.steps {
			if step.target.Scope&configsvc.ScopeMode != 0 {
				p.target.DHCP = step.target.DHCP
				p.target.AddressMode = step.target.AddressMode
			}
		}
	}
	p.will = diffItems(configsvc.Compare(scopedTarget(stateTarget(adapter, before), scope), live))
	if rec.After != nil {
		p.external = diffItems(configsvc.Compare(scopedTarget(stateTarget(adapter, *rec.After), scope), live))
	}
	return p, nil
}

func dnsSourceText(cs model.ConfigState) string {
	switch cs.DNSSource {
	case model.DNSSourceAuto:
		return "自动"
	case model.DNSSourceManual:
		return "手动"
	case model.DNSSourceError:
		return "读取失败"
	}
	return "未读取"
}

// restoreOutcome is how a restore went: verified or not, the verdict text,
// the state read back (nil when nothing was read), the step that failed
// with its error, the fields the read-back could not verify, and a failure
// to persist the record.
type restoreOutcome struct {
	verified   bool
	verdict    string
	after      *model.ConfigState
	failed     string
	err        error
	unverified []string
	mismatch   []string
	result     *configsvc.Result
	historyErr error
}

type verifyOutcome int

const (
	verifyMatched verifyOutcome = iota
	verifyUnknown
	verifyMismatch
)

type restoreWait struct {
	staticWait
	identityOK  bool
	identityErr string
}

// executeRestorePlan is the one place a restore writes: the plan's steps
// in order, each read back, then done on the UI thread with the outcome.
// It runs under the app's busy count and the status line. The follow-up of
// a DHCP lease after an automatic address is the plan's own hook, for the
// unified pipeline to replace.
func (a *App) freezeRestorePlan(plan *restorePlan) {
	plan.site = a.profileLocation()
	plan.computer = a.Form.Computer
	if strings.TrimSpace(plan.identity.GUID) == "" {
		plan.identity = configsvc.IdentityOf(plan.live)
	}
}

func (a *App) executeRestorePlan(plan restorePlan, source string, done func(restoreOutcome)) bool {
	if !a.permitWrite(true) {
		return false
	}
	a.freezeRestorePlan(&plan)
	flightKey := plan.rec.ID
	if flightKey == "" {
		flightKey = plan.rec.Adapter.Name
	}
	a.Snap.mu.Lock()
	if a.Snap.restoring[flightKey] {
		a.Snap.mu.Unlock()
		a.setStatus("恢复仍在进行中，未重复执行")
		return false
	}
	a.Snap.mu.Unlock()
	// The restore and an ordinary apply write the same adapter: they share
	// the scheduler's key, so neither can start while the other runs.
	adapterKey := configsvc.IdentityOf(plan.live).Key()
	task, err := a.Apply.tasks.Begin(tasks.Key(adapterKey), applyTaskTimeout)
	if err != nil {
		a.setStatus(fmt.Sprintf("✗ [%s] 正在应用其他配置，请稍候再试", plan.live.Name))
		return false
	}
	a.Snap.mu.Lock()
	if a.Snap.restoring == nil {
		a.Snap.restoring = map[string]bool{}
	}
	if a.Snap.restoring[flightKey] {
		a.Snap.mu.Unlock()
		a.Apply.tasks.End(task)
		a.setStatus("恢复仍在进行中，未重复执行")
		return false
	}
	a.Snap.restoring[flightKey] = true
	a.Snap.mu.Unlock()
	if a.isClosed() || a.isLoading() {
		a.Snap.mu.Lock()
		delete(a.Snap.restoring, flightKey)
		a.Snap.mu.Unlock()
		a.Apply.tasks.End(task)
		return false
	}
	adapterName := plan.live.Name
	label := fmt.Sprintf("正在恢复 [%s] 至 %s…", adapterName, plan.summary)
	if source == snapshotSourceRollback {
		label = fmt.Sprintf("正在回退 [%s] 至 %s…", adapterName, plan.summary)
	}
	a.async(label, func() (string, error) {
		outcome := a.runRestoreSteps(task.Context(), plan)
		a.Snap.mu.Lock()
		delete(a.Snap.restoring, flightKey)
		a.Snap.mu.Unlock()
		var released atomic.Bool
		release := func() bool { return released.CompareAndSwap(false, true) }
		finish := func() {
			if !release() {
				return
			}
			// 完成回调可继续恢复同一网卡的环境，此时前一步已结束写入。
			a.Apply.tasks.End(task)
			done(outcome)
		}
		drop := func() {
			if release() {
				a.Apply.tasks.End(task)
			}
		}
		a.deliver(finish, drop)
		go func() {
			<-task.Done()
			deadline := time.Now().Add(applyReleaseGrace)
			for time.Now().Before(deadline) {
				if released.Load() {
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
			drop()
		}()
		return "", nil
	})
	return true
}

// onUIThread runs fn at once without a window (tests), on the main thread
// with one.
func (a *App) onUIThread(fn func()) {
	if a.main == nil {
		fn()
		return
	}
	a.post(fn)
}

// runRestoreSteps writes the plan's steps in order and reads the result
// back: every write is guarded by the task context and the closed state,
// the list and the extra readings are verified against the frozen identity,
// and any mismatch, unknown reading or partial verification keeps the plan.
func (a *App) runRestoreSteps(ctx context.Context, plan restorePlan) restoreOutcome {
	a.Snap.mu.Lock()
	exec := a.Snap.exec
	a.Snap.mu.Unlock()
	var out restoreOutcome
	stop := func(verdict string) restoreOutcome {
		out.verified = false
		out.verdict = verdict
		return out
	}
	for i := range plan.steps {
		if err := ctx.Err(); err != nil {
			return stop("已取消")
		}
		if a.isClosed() {
			return stop("程序已关闭，恢复未完成")
		}
		step := &plan.steps[i]
		var err error
		switch {
		case step.gateways != nil:
			if exec.applyGateways == nil {
				err = errors.New("没有网关写入途径")
			} else {
				err = exec.applyGateways(plan.live.Name, step.gateways)
			}
		default:
			if exec.apply == nil {
				err = errors.New("没有写入途径")
			} else {
				err = exec.apply(step.req)
			}
		}
		if err != nil {
			out.failed, out.err, out.verdict = step.name, err, "失败"
			out.verified = false
			return out
		}
	}
	if err := ctx.Err(); err != nil {
		return stop("已取消")
	}
	if a.isClosed() {
		return stop("程序已关闭，恢复未完成")
	}
	var (
		final      netcfg.Adapter
		finalOK    bool
		mismatches []string
		unknowns   []string
	)
	needReadback := plan.target.Scope != 0 || plan.scope&model.ScopeMetric != 0
	if needReadback {
		w := a.waitSnapshot(plan, ctx)
		if err := ctx.Err(); err != nil {
			return stop("已取消")
		}
		if a.isClosed() {
			return stop("程序已关闭，恢复未完成")
		}
		if plan.target.Scope != 0 {
			out.result = &w.Result
		}
		if w.identityErr != "" {
			out.verified = false
			out.verdict = "身份失配"
			out.err = fmt.Errorf("回读网卡身份失配或 GUID 丢失（%s），未采用该样本", w.identityErr)
			return out
		}
		if w.Result.Status == configsvc.StatusCanceled {
			return stop("已取消")
		}
		if w.Result.Late || w.Result.Status == configsvc.StatusTimeout {
			out.verified = false
			out.verdict = "验证超时"
			return out
		}
		if w.Result.Found && w.identityOK {
			final = w.Result.Adapter
			finalOK = true
			st := stateOf(final)
			out.after = &st
		}
		if plan.target.Scope != 0 {
			if !finalOK {
				out.verified = false
				if w.Result.AdapterName != "" {
					out.verdict = w.Result.Summary()
				} else {
					out.verdict = "回读未知"
				}
				return out
			}
			for _, it := range w.Result.Diff.Items {
				if it.Field == configsvc.FieldDNSSource || it.Field == configsvc.FieldGatewayMetric {
					continue
				}
				switch it.State {
				case configsvc.StateDiffer:
					mismatches = append(mismatches, restoreDiffNote(it))
				case configsvc.StateUnknown:
					unknowns = append(unknowns, restoreDiffNote(it))
				}
			}
		} else if !finalOK {
			return stop("回读未知：未取得可确认身份的网卡样本")
		}
		if plan.target.Scope&configsvc.ScopeDNS != 0 && plan.target.DNSMode != configsvc.ModeKeep {
			switch state, note := verifyDNSReading(modelModeOf(plan.target.DNSMode), final, exec); state {
			case verifyMismatch:
				mismatches = append(mismatches, note)
			case verifyUnknown:
				unknowns = append(unknowns, note)
			}
		}
		if plan.scope&model.ScopeGateways != 0 {
			for _, g := range plan.target.Gateways {
				addr := strings.TrimSpace(g.Addr)
				if addr == "" {
					continue
				}
				metric, known := final.GatewayMetrics[addr]
				if !known {
					unknowns = append(unknowns, fmt.Sprintf("网关跃点 %s：未读取，未验证", addr))
					continue
				}
				if metric != g.Metric {
					mismatches = append(mismatches, fmt.Sprintf("网关跃点 %s：目标 %d，当前 %d", addr, g.Metric, metric))
				}
			}
		}
	}
	if plan.scope&model.ScopeMetric != 0 {
		want := plan.rec.Before.MetricSetting()
		for i := range plan.steps {
			if step := &plan.steps[i]; step.metric != nil {
				want = *step.metric
				break
			}
		}
		if !finalOK {
			return stop("回读未知：未取得可确认身份的网卡样本")
		}
		switch state, note := verifyMetricReading(want, final, plan.live, exec); state {
		case verifyMismatch:
			mismatches = append(mismatches, note)
		case verifyUnknown:
			unknowns = append(unknowns, note)
		}
	}
	if err := ctx.Err(); err != nil {
		return stop("已取消")
	}
	if a.isClosed() {
		return stop("程序已关闭，恢复未完成")
	}
	out.unverified = append(out.unverified, unknowns...)
	out.mismatch = append(out.mismatch, mismatches...)
	if len(mismatches) > 0 {
		out.verified = false
		out.verdict = "明确不符：" + strings.Join(mismatches, "；")
		return out
	}
	if len(unknowns) > 0 {
		out.verified = false
		out.verdict = "部分验证"
		return out
	}
	out.verified = true
	out.verdict = "已验证"
	if out.result != nil {
		out.result.Status = configsvc.StatusVerified
	}
	return out
}

// verifyMetric keeps the old single-result helper shape; the restore path
// uses verifyMetricReading so it can tell a mismatch from an unreadable value.
func (a *App) verifyMetric(live netcfg.Adapter, want model.MetricSetting, exec restoreExecutor) string {
	state, note := verifyMetricReading(want, live, live, exec)
	if state == verifyMatched {
		return ""
	}
	return note
}

// verifyMetricReading prefers the adapter's own reading and falls back to
// the injected reader, distinguishing an exact match from unknown and a
// clear mismatch.
func verifyMetricReading(want model.MetricSetting, final, live netcfg.Adapter, exec restoreExecutor) (verifyOutcome, string) {
	got := final.InterfaceMetric
	if !got.Read && exec.readMetric != nil {
		idx := final.Index
		if idx == 0 {
			idx = live.Index
		}
		got = exec.readMetric(idx)
	}
	if !got.Read {
		return verifyUnknown, "跃点：未读取，未验证"
	}
	switch want.Mode {
	case model.ModeAuto:
		if got.Automatic == netcfg.Yes {
			return verifyMatched, ""
		}
		if got.Automatic == netcfg.No {
			return verifyMismatch, fmt.Sprintf("跃点：目标自动，当前 %s", got.String())
		}
		return verifyUnknown, fmt.Sprintf("跃点：模式未知（当前 %s），未验证", got.String())
	case model.ModeManual:
		if got.Automatic == netcfg.No && got.Value == want.Value {
			return verifyMatched, ""
		}
		if got.Automatic == netcfg.Yes || got.Automatic == netcfg.No {
			return verifyMismatch, fmt.Sprintf("跃点：目标 %d（手动），当前 %s", want.Value, got.String())
		}
		return verifyUnknown, fmt.Sprintf("跃点：模式未知（当前 %s），目标 %d 未验证", got.String(), want.Value)
	}
	return verifyMatched, ""
}

func verifyDNSReading(want model.Mode, final netcfg.Adapter, exec restoreExecutor) (verifyOutcome, string) {
	var got model.Mode
	known := final.DNSMode.Known()
	if known {
		got = final.DNSMode.Mode
	} else if exec.readDNS != nil && final.Name != "" {
		if cfg := exec.readDNS(final.Name); cfg.Known() {
			got, known = cfg.Mode, true
		}
	}
	if !known {
		return verifyUnknown, "DNS 来源：未读取，未验证"
	}
	if got == want {
		return verifyMatched, ""
	}
	return verifyMismatch, fmt.Sprintf("DNS 来源：目标%s，当前%s", modeText(want), modeText(got))
}

func targetMode(m model.Mode) configsvc.Mode {
	switch m {
	case model.ModeAuto:
		return configsvc.ModeAuto
	case model.ModeManual:
		return configsvc.ModeManual
	default:
		return configsvc.ModeKeep
	}
}

func modelModeOf(m configsvc.Mode) model.Mode {
	switch m {
	case configsvc.ModeAuto:
		return model.ModeAuto
	case configsvc.ModeManual:
		return model.ModeManual
	default:
		return model.ModeKeep
	}
}

func modeText(m model.Mode) string {
	switch m {
	case model.ModeAuto:
		return "自动获取"
	case model.ModeManual:
		return "手动"
	default:
		return "保持"
	}
}

func restoreDiffNote(it configsvc.Item) string {
	s := string(it.Field)
	switch {
	case it.Target != "" && it.Actual != "":
		s += fmt.Sprintf("：目标 %s，当前 %s", it.Target, it.Actual)
	case it.Target != "":
		s += "：目标 " + it.Target
	case it.Actual != "":
		s += "：" + it.Actual
	}
	if it.Detail != "" {
		s += "（" + it.Detail + "）"
	}
	return s
}

// waitSnapshot reads the adapter back until it matches target, checking
// every sample against the restore's frozen identity and never handing a
// replacement or GUID-less adapter to verification or the UI refresh.
func (a *App) waitSnapshot(plan restorePlan, parent context.Context) restoreWait {
	ctx, cancel, gen := a.armSync(parent, staticPollLimit)
	defer cancel()
	a.Snap.mu.Lock()
	read := a.Snap.exec.readback
	a.Snap.mu.Unlock()
	identity := plan.identity
	identityOK := false
	identityErr := ""
	wrapped := func() ([]netcfg.Adapter, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if a.isClosed() {
			return nil, errors.New("程序已关闭")
		}
		if read == nil {
			return nil, errors.New("没有网卡列表的读取途径")
		}
		list, err := read()
		if err != nil {
			identityOK = false
			identityErr = ""
			return nil, err
		}
		matched := -1
		reason := ""
		for i, ad := range list {
			ok, why := identityMatchesFrozen(identity, ad)
			if ok {
				matched = i
				break
			}
			if reason == "" && (ad.Name == identity.Name || (identity.GUID != "" && strings.EqualFold(strings.TrimSpace(ad.GUID), strings.TrimSpace(identity.GUID)))) {
				reason = why
			}
		}
		if matched < 0 {
			identityOK = false
			identityErr = reason
			return nil, nil
		}
		identityOK = true
		identityErr = ""
		out := make([]netcfg.Adapter, 0, len(list))
		for i, ad := range list {
			if i != matched && ad.Name == identity.Name {
				continue
			}
			out = append(out, ad)
		}
		return out, nil
	}
	res := configsvc.Wait(ctx, plan.target, wrapped, configsvc.Options{
		Interval: staticPollEvery,
		OnUpdate: func(list []netcfg.Adapter) {
			if identityOK && ctx.Err() == nil && !a.isClosed() {
				a.postAdapterRefreshIf(gen, list, true)
			}
		},
	})
	if res.Showable() && identityOK && !res.Late && res.Status != configsvc.StatusCanceled && ctx.Err() == nil && !a.isClosed() {
		a.postAdapterRefreshIf(gen, res.List, true)
	}
	res.Superseded = !a.syncValid(gen)
	return restoreWait{staticWait: staticWait{Result: res, gen: gen}, identityOK: identityOK, identityErr: identityErr}
}

func identityMatchesFrozen(id configsvc.Identity, ad netcfg.Adapter) (bool, string) {
	if strings.TrimSpace(id.GUID) == "" {
		return false, "恢复身份缺少 GUID"
	}
	if strings.TrimSpace(ad.GUID) == "" {
		return false, "GUID 丢失"
	}
	if !strings.EqualFold(strings.TrimSpace(ad.GUID), strings.TrimSpace(id.GUID)) {
		return false, "GUID 不同"
	}
	if id.Name != "" && ad.Name != id.Name {
		return false, "连接名称不同"
	}
	if ad.Index != id.IfIndex {
		return false, fmt.Sprintf("接口索引不同（%d → %d）", id.IfIndex, ad.Index)
	}
	return true, ""
}

// logEntry is the network_config.log entry of a verified restore.
func (p restorePlan) logEntry(now time.Time, site, computer string) string {
	profile := model.Profile{Name: "快照恢复", Location: site, Adapter: p.live.Name, DHCP: p.rec.Before.DHCP,
		IPv4: p.rec.Before.IPv4, Masks: p.rec.Before.Masks, Gateways: p.rec.Before.Gateways, DNS: p.rec.Before.DNS, Computer: computer}
	return store.LogFormat(now, site, computer, p.live.Name, profile)
}

// restoreStatus is the status line of a restore's outcome: the verdict
// with the fields read back and the log entry when verified, a failure
// named as such with the record kept; a failure of the history file is
// named separately, so a save that failed is never shown as a plain
// success.
func (a *App) restoreStatus(plan restorePlan, source string, out restoreOutcome) (string, error) {
	adapterName := plan.live.Name
	if !out.verified {
		detail := out.verdict
		if detail == "" {
			detail = "未验证"
		}
		if len(out.unverified) > 0 {
			detail += "；未验证：" + strings.Join(out.unverified, "、")
		}
		if out.err != nil {
			if out.failed != "" {
				return "", fmt.Errorf("恢复 [%s] 的%s失败（%s），待恢复记录已保留，可在「配置历史」中重试：%w", adapterName, out.failed, detail, out.err)
			}
			return "", fmt.Errorf("恢复 [%s] 失败（%s），待恢复记录已保留，可在「配置历史」中重试：%w", adapterName, detail, out.err)
		}
		line := fmt.Sprintf("⚠ 恢复 [%s] 至 %s 未通过回读（%s），待恢复记录已保留，可在「配置历史」中重试", adapterName, plan.summary, detail)
		if out.historyErr != nil {
			line += "；配置历史保存失败：" + out.historyErr.Error()
		}
		return line, nil
	}
	done := fmt.Sprintf("已恢复 [%s] 至 %s", adapterName, plan.summary)
	if source == snapshotSourceRollback {
		done = fmt.Sprintf("已回退 [%s] 至 %s", adapterName, plan.summary)
	}
	if out.historyErr != nil {
		return fmt.Sprintf("⚠ 恢复 [%s] 至 %s 已验证，但配置历史保存失败：%v，待恢复记录已保留", adapterName, plan.summary, out.historyErr), nil
	}
	report := applyReport{done: done}
	report.log = plan.logEntry(time.Now(), plan.site, plan.computer)
	logErr := a.store.AppendLog(report.log)
	var line string
	if out.result != nil {
		line = staticStatusLine(*out.result, report, logErr, nil)
	} else {
		line = "✓ " + done + "，" + out.verdict
		if logErr != nil {
			line += "；" + store.LogFile + " 写入失败：" + logErr.Error()
		} else {
			line += "；" + store.LogFile + " 已记录"
		}
	}
	return strings.TrimPrefix(line, "✓ "), nil
}

// showRestoreOutcome puts a restore's final status on the UI thread, never
// prefixing a bare success over a pause, mismatch or history failure.
func (a *App) showRestoreOutcome(plan restorePlan, source string, out restoreOutcome) {
	msg, err := a.restoreStatus(plan, source, out)
	if err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	if msg == "" {
		return
	}
	if strings.HasPrefix(msg, "✓") || strings.HasPrefix(msg, "⚠") || strings.HasPrefix(msg, "✗") {
		a.setStatus(msg)
		return
	}
	a.setStatus("✓ " + msg)
}

// completeRestore records the restore as a change of its own and settles
// the record's plan: a verified restore clears it; a failed, cancelled,
// mismatched or unverified one keeps it, held with the reason for the user
// to retry. The persistence error is returned so exitStep and the status
// line can pause on it instead of showing a success.
func (a *App) completeRestore(plan restorePlan, source string, out restoreOutcome) error {
	err := a.recordRestoreOutcome(plan, source, out)
	a.releaseSnapshotTimer()
	return err
}

// recordRestoreOutcome is completeRestore's transaction.
func (a *App) recordRestoreOutcome(plan restorePlan, source string, out restoreOutcome) error {
	live := plan.live
	now := a.clock()
	rec := &model.Snapshot{ID: model.NewSnapshotID(identityOf(live), now), Adapter: identityOf(live), At: now, Scope: plan.scope,
		Source: source, Location: plan.site, Before: stateOf(live), After: out.after, DoneAt: now}
	rec.Result = out.verdict
	if out.err != nil {
		rec.Result = "失败：" + out.err.Error()
	}
	if len(out.unverified) > 0 {
		rec.Result += "（未验证：" + strings.Join(out.unverified, "、") + "）"
	}
	id := plan.rec.ID
	if id == "" {
		return nil
	}
	key, _, _ := splitSnapshotID(id)
	return a.transact(key, func(h *model.AdapterHistory) error {
		h.Adapter = identityOf(live)
		rec.ID = h.UniqueID(rec.ID)
		h.Add(rec)
		if orig, i := h.Find(id); i >= 0 {
			orig = orig.Clone()
			switch {
			case orig.Restore == nil:
			case out.verified:
				orig.Restore = nil
			default:
				reason := "回读" + out.verdict
				if out.err != nil {
					reason = "恢复失败：" + out.err.Error()
				} else if len(out.unverified) > 0 {
					reason += "（未验证：" + strings.Join(out.unverified, "、") + "）"
				}
				orig.Restore.Held = reason
				orig.Restore.Confirm = nil
			}
			h.Entries[i] = orig
		}
		return nil
	})
}

// holdRestore marks a plan as waiting for the user, with the reason.
func (a *App) holdRestore(id, reason string) {
	if id == "" {
		return
	}
	_ = unchangedToNil(a.updateRecord(id, func(r *model.Snapshot) bool {
		if r.Restore == nil {
			r.Restore = &model.RestorePlan{Mode: model.RestoreSession}
		}
		r.Restore.Confirm = nil
		if r.Restore.Mode == model.RestoreTimed {
			// Past its time, the plan waits for the user rather than firing again.
			r.Restore.Due = a.clock()
		}
		r.Restore.Held = reason
		return true
	}))
}

// SaveSnapshotAsPreset stores the record's Before state as a preset, modes
// included; a preset of that name exists already, so the new one takes the
// next free number rather than writing over it.
func (a *App) SaveSnapshotAsPreset(id string) {
	if err := a.snapshotWritable(); err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	_, rec := a.recordOf(id)
	if rec == nil {
		a.setStatus("✗ 快照 " + id + " 不在配置历史中")
		return
	}
	base := fmt.Sprintf("快照 %s %s", rec.Adapter.Name, rec.At.Format("2006-01-02 15:04"))
	name := base
	for n := 2; a.presetNameTaken(name); n++ {
		name = fmt.Sprintf("%s (%d)", base, n)
	}
	p := model.Profile{
		Name: name, Location: rec.Location, Adapter: rec.Adapter.Name, DHCP: rec.Before.DHCP, AddressMode: model.ModeManual,
		DNSMode: rec.Before.DNSMode(),
		IPv4:    append([]string(nil), rec.Before.IPv4...), Masks: append([]string(nil), rec.Before.Masks...),
		Gateways: append([]model.Gateway(nil), rec.Before.Gateways...), DNS: append([]string(nil), rec.Before.DNS...),
		InterfaceMetric: rec.Before.MetricSetting(), Usage: 0, UpdatedAt: a.clock(),
	}
	if rec.Before.DHCP {
		p.AddressMode = model.ModeAuto
	}
	next := append(append([]model.Profile(nil), a.profiles...), p)
	model.SortProfiles(next)
	if err := a.commitProfiles(next); err != nil {
		a.setActionStatus("main", nsLabel("另存预设", "Save preset"), "✗ 另存预设失败："+err.Error())
		return
	}
	a.setActionStatus("main", nsLabel("另存预设", "Save preset"), "✓ 已另存为预设「"+name+"」")
}

func (a *App) presetNameTaken(name string) bool {
	for _, p := range a.profiles {
		if p.Name == name {
			return true
		}
	}
	return false
}

func (a *App) needsQuitDecision() bool {
	return a.ApplyBusy() || len(a.PendingRestores()) > 0 || a.envActiveCount() > 0
}

// RequestQuit is the exit path's: with temporary configurations pending,
// the main window asks what to do with them and quits once told; without
// any, it quits at once. The tray's 退出程序, the main window's close and
// the before-quit prompt call it with the real quit.
func (a *App) RequestQuit(quit func()) {
	if !a.ExitApproved() && a.fwHoldExit(quit) {
		return
	}
	if a.Launch.Elevating && !a.ExitApproved() {
		a.setStatus("管理员模式交接中，请等待系统确认")
		return
	}
	if a.ApplyBusy() {
		a.showMainWindow()
		a.setStatus("正在执行网络配置，请在写入和验证完成后退出")
		return
	}
	if !a.needsQuitDecision() {
		quit()
		return
	}
	a.Snap.ExitOpen = true
	a.Snap.ExitAfter = quit
	a.Snap.exitNote = ""
	a.showMainWindow()
	a.invalidateAll()
}

// ExitRestoreAll restores every pending configuration now, one after the
// other, each with its identity and external-change checks; the quit runs
// only when every restore was verified and every record saved. Otherwise
// the window stays with the reason.
func (a *App) ExitRestoreAll() {
	if len(a.PendingRestores()) > 0 && !a.permitWrite(true) {
		return
	}
	a.Snap.ExitOpen = false
	a.Snap.exitNote = ""
	a.Snap.exitQueue = nil
	for _, s := range a.PendingRestores() {
		a.Snap.exitQueue = append(a.Snap.exitQueue, s.ID)
	}
	a.exitStep()
}

// exitStep runs the next queued restore; each completion calls it again,
// so no wait is polled. A restore that cannot start, or did not verify,
// ends the exit with the reason shown.
func (a *App) exitStep() {
	if len(a.Snap.exitQueue) == 0 {
		if a.envActiveCount() != 0 {
			a.restoreEnvironmentBeforeQuit()
			return
		}
		a.exitDone("")
		return
	}
	id := a.Snap.exitQueue[0]
	a.Snap.exitQueue = a.Snap.exitQueue[1:]
	_, rec := a.recordOf(id)
	if rec == nil {
		a.exitStep()
		return
	}
	live, found, err := a.liveAdapterFor(rec)
	switch {
	case err != nil:
		a.exitDone(fmt.Sprintf("无法读取网卡列表，%s 的临时配置未恢复：%v", rec.Adapter.Name, err))
		return
	case !found:
		a.exitDone(fmt.Sprintf("网卡 [%s] 已不存在或被更换，其临时配置未恢复", rec.Adapter.Name))
		return
	}
	plan, err := planRestore(rec, live)
	if err != nil {
		a.exitDone(err.Error())
		return
	}
	if len(plan.steps) == 0 {
		if err := a.KeepRestore(id); err != nil {
			a.exitDone("清除已符合的临时配置失败：" + err.Error())
			return
		}
		a.exitStep()
		return
	}
	if len(plan.external) > 0 {
		a.holdRestore(id, "外部修改")
		a.Snap.ConfirmID = id
		a.Snap.ConfirmWhy = changeLines(plan.external)
		a.exitDone(fmt.Sprintf("[%s] 在变更之后被外部修改（%s），需先在「配置历史」中逐项确认", rec.Adapter.Name, strings.Join(fieldNames(plan.external), "、")))
		return
	}
	a.freezeRestorePlan(&plan)
	if !a.executeRestorePlan(plan, snapshotSourceExit, func(out restoreOutcome) {
		historyErr := a.completeRestore(plan, snapshotSourceExit, out)
		if !out.verified || historyErr != nil {
			reason := out.verdict
			if out.err != nil {
				reason = out.err.Error()
			}
			if len(out.unverified) > 0 {
				reason += "（未验证：" + strings.Join(out.unverified, "、") + "）"
			}
			if historyErr != nil {
				reason += "；配置历史保存失败：" + historyErr.Error()
			}
			a.Snap.exitQueue = nil
			a.exitDone(fmt.Sprintf("[%s] 的临时配置未成功恢复（%s），其余 %d 项未处理，请逐项确认后重试", rec.Adapter.Name, reason, len(a.PendingRestores())-1))
			return
		}
		a.exitStep()
	}) {
		a.exitDone(fmt.Sprintf("[%s] 正在应用其他配置，其临时配置未恢复", rec.Adapter.Name))
	}
}

// exitDone quits when the exit went through, or keeps the window with the
// reason and the question open.
func (a *App) exitDone(note string) {
	quit := a.Snap.ExitAfter
	if note != "" {
		a.Snap.exitNote = note
		a.Snap.ExitOpen = true
		a.setStatus("⚠ 退出已暂停：" + note)
		a.invalidateAll()
		return
	}
	if len(a.PendingRestores()) != 0 {
		a.Snap.ExitOpen = true
		a.Snap.exitNote = "仍有待恢复的临时配置"
		a.setStatus("⚠ 退出已暂停：仍有待恢复的临时配置")
		a.invalidateAll()
		return
	}
	a.Snap.ExitAfter = nil
	if quit != nil {
		a.Snap.exitOK = true
		quit()
	}
}

// ExitKeepAll keeps every pending configuration and quits; a keep the file
// could not hold stops the exit with the reason.
func (a *App) ExitKeepAll() {
	a.Snap.ExitOpen = false
	a.Snap.exitNote = ""
	for _, s := range a.PendingRestores() {
		if err := a.KeepRestore(s.ID); err != nil {
			a.exitDone("保留 " + s.Adapter.Name + " 的临时配置失败：" + err.Error())
			return
		}
	}
	a.exitDone("")
}

// ExitCancel closes the exit question.
func (a *App) ExitCancel() {
	a.Snap.ExitOpen = false
	a.Snap.ExitAfter = nil
	a.Snap.exitNote = ""
	a.Snap.exitQueue = nil
}

// ExitApproved reports whether the user's answer lets the quit through the
// close and before-quit prompts.
func (a *App) ExitApproved() bool {
	a.Snap.mu.Lock()
	defer a.Snap.mu.Unlock()
	return a.Snap.exitOK
}
