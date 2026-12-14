package ui

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"netshift/internal/configsvc"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/store"
)

// SnapshotState is the configuration history: the records per adapter, the
// history window's state, and the temporary configurations with their
// timer. The records and the error are reached from the UI thread, from
// the work goroutines that finish a change, and from the timer, so they
// are locked; the window's fields are the UI thread's own.
type SnapshotState struct {
	mu        sync.Mutex
	histories map[string]*model.AdapterHistory // by store.SnapshotKey
	err       string                           // the last history failure, for the window
	now       func() time.Time                 // the clock the plans run on; tests fix it
	timerStop chan struct{}
	timerOn   bool

	// The window.
	Query       string
	Adapter     string // the adapter filter: "" for all, else the history key
	Location    string
	Selected    string // the record the detail panel shows
	CompareWith string // the record to compare with, "" for the live adapter
	Page        int
	pageKey     string
	ConfirmID   string          // the restore waiting for the user's confirmation
	restoring   map[string]bool // restores in flight, by record, so a second start is a no-op
	ConfirmWhy  []string
	PlanID      string // the schedule dialog's record
	PlanMinutes int
	PlanConfirm int
	NoteID      string
	NoteText    string
	ExitOpen    bool
	ExitAfter   func()

	// Found at start: the records the last run left unfinished.
	StartedAt         time.Time
	UnfinishedAtStart int
}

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

// loadSnapshots reads every adapter's history at start and finds the
// temporary configurations the last run left unfinished: a timed plan whose
// time passed while the app was closed, or a session plan. They are shown
// in the history window; nothing is restored without the user.
func (a *App) loadSnapshots() {
	a.Snap.mu.Lock()
	defer a.Snap.mu.Unlock()
	a.Snap.histories = map[string]*model.AdapterHistory{}
	a.Snap.StartedAt = a.clock()
	histories, errs := a.store.LoadAllSnapshots()
	for _, h := range histories {
		a.Snap.histories[store.SnapshotKey(h.Adapter.GUID)] = h
	}
	var msgs []string
	for _, err := range errs {
		msgs = append(msgs, err.Error())
	}
	a.Snap.err = strings.Join(msgs, "；")
	n := 0
	for _, h := range histories {
		for _, s := range h.Entries {
			if s.Pending() && (s.Expired(a.Snap.StartedAt) || s.Restore.Mode == model.RestoreSession) {
				n++
			}
		}
	}
	a.Snap.UnfinishedAtStart = n
}

// UnfinishedSnapshots is what the start found: the temporary configurations
// the last run did not finish, with the adapter names, for the status bar.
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

// identityOf is the record identity of an adapter as the list gives it.
func identityOf(ad netcfg.Adapter) model.AdapterIdentity {
	return model.AdapterIdentity{GUID: strings.TrimSpace(ad.GUID), Name: ad.Name, MAC: ad.MAC, Index: ad.Index, Description: ad.Description}
}

// stateOf is an adapter's configuration as a record keeps it.
func stateOf(ad netcfg.Adapter) model.ConfigState {
	cs := model.ConfigState{DHCP: ad.DHCP, IPv4: append([]string(nil), ad.IPv4...), Masks: append([]string(nil), ad.Masks...), DNS: append([]string(nil), ad.DNS...)}
	for _, gw := range ad.Gateways {
		if gw = strings.TrimSpace(gw); gw != "" {
			cs.Gateways = append(cs.Gateways, model.Gateway{Addr: gw})
		}
	}
	return cs
}

// stateRequest is the write that puts a recorded state back: what the
// record can vouch for, and no DNS servers it cannot.
func stateRequest(adapter string, cs model.ConfigState) netcfg.Request {
	req := netcfg.Request{Adapter: adapter, DHCP: cs.DHCP, IPv4: append([]string(nil), cs.IPv4...), Masks: append([]string(nil), cs.Masks...),
		Gateways: append([]model.Gateway(nil), cs.Gateways...), DNS: append([]string(nil), cs.DNS...)}
	if cs.DHCP {
		req.IPv4, req.Masks, req.Gateways = nil, nil, nil
	}
	if !cs.RestoreSetsDNS() {
		req.DNS = nil
	}
	return req
}

// stateTarget is the read-back target of a recorded state with every field
// the record can vouch for, for telling the live adapter from it. The DNS
// servers compare whatever their source, as the list shows them; a source
// whose read failed leaves the servers out, as nothing can vouch for them.
func stateTarget(adapter string, cs model.ConfigState) configsvc.Target {
	scope := model.ScopeAll
	if cs.DNSSource == model.DNSSourceError {
		scope &^= model.ScopeDNS
	}
	return configsvc.Target{Adapter: adapter, DHCP: cs.DHCP, IPv4: append([]string(nil), cs.IPv4...), Masks: append([]string(nil), cs.Masks...),
		Gateways: append([]model.Gateway(nil), cs.Gateways...), DNS: append([]string(nil), cs.DNS...), DNSAuto: cs.DNSSource == model.DNSSourceAuto,
		Scope: configsvc.Scope(scope)}
}

// stateChanges lists the fields where the live adapter differs from the
// recorded state, as the read-back would name them.
func stateChanges(adapter string, cs model.ConfigState, live netcfg.Adapter) []configsvc.Item {
	var out []configsvc.Item
	for _, it := range configsvc.Compare(stateTarget(adapter, cs), live).Items {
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

// historyFor returns the adapter's history, loaded from its file the first
// time. An adapter without a GUID has no file: the error says so.
func (a *App) historyFor(guid string) (*model.AdapterHistory, error) {
	key := store.SnapshotKey(guid)
	if key == "" {
		return nil, fmt.Errorf("网卡缺少 GUID，无法按网卡保存配置快照")
	}
	a.Snap.mu.Lock()
	defer a.Snap.mu.Unlock()
	if a.Snap.histories == nil {
		a.Snap.histories = map[string]*model.AdapterHistory{}
	}
	if h, ok := a.Snap.histories[key]; ok {
		return h, nil
	}
	h, err := a.store.LoadSnapshots(model.AdapterIdentity{GUID: strings.TrimSpace(guid)})
	a.Snap.histories[key] = h
	return h, err
}

// persistHistory writes an adapter's history and keeps the error for the window.
func (a *App) persistHistory(h *model.AdapterHistory) error {
	a.Snap.mu.Lock()
	err := a.store.SaveSnapshots(h)
	a.Snap.histories[store.SnapshotKey(h.Adapter.GUID)] = h
	if err != nil {
		a.Snap.err = "保存配置历史失败：" + err.Error()
	} else if strings.HasPrefix(a.Snap.err, "保存配置历史失败") || strings.HasPrefix(a.Snap.err, "读取配置历史失败") {
		a.Snap.err = ""
	}
	a.Snap.mu.Unlock()
	return err
}

// SaveSnapshotBefore is the entry of the unified pipeline: it records the
// adapter's state as the caller just read it (ad), the fields the change
// will touch and what makes it, and persists the record before anything is
// written. An adapter without a GUID, or a history file that cannot be
// written, is an error, and the caller must not write: nothing may depend
// on a restore the file does not hold. The returned id is what
// FinishSnapshot and the operation result refer to.
func (a *App) SaveSnapshotBefore(ad netcfg.Adapter, scope model.Scope, source, location string, target *model.ConfigState) (string, error) {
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
	h, err := a.historyFor(id.GUID)
	if err != nil {
		a.Snap.mu.Lock()
		a.Snap.err = "读取配置历史失败：" + err.Error()
		a.Snap.mu.Unlock()
		return "", fmt.Errorf("读取 %s 的配置历史失败，未执行变更：%w", ad.Name, err)
	}
	now := a.clock()
	rec := &model.Snapshot{
		ID: h.UniqueID(model.NewSnapshotID(id, now)), Adapter: id, At: now, Scope: scope, Source: source, Location: location,
		Before: stateOf(ad), Target: target,
	}
	a.Snap.mu.Lock()
	h.Adapter = id
	h.Add(rec)
	a.Snap.mu.Unlock()
	if err := a.persistHistory(h); err != nil {
		return "", fmt.Errorf("保存 %s 的配置快照失败，未执行变更：%w", ad.Name, err)
	}
	a.rememberSnapshot(rec, ad)
	return rec.ID, nil
}

// FinishSnapshot records how the change went: the state read back after it
// and the verdict, in the record SaveSnapshotBefore made.
func (a *App) FinishSnapshot(id string, after netcfg.Adapter, result string) error {
	guid, _, ok := splitSnapshotID(id)
	if !ok {
		return fmt.Errorf("快照编号无效：%s", id)
	}
	h, err := a.historyFor(guid)
	if err != nil {
		return err
	}
	a.Snap.mu.Lock()
	rec, i := h.Find(id)
	if i < 0 {
		a.Snap.mu.Unlock()
		return fmt.Errorf("快照 %s 不在历史中", id)
	}
	rec = rec.Clone()
	rec.After = nil
	if after.Name != "" {
		st := stateOf(after)
		// The read-back lists the servers but not their source; when they are
		// the servers the change asked for, the source is the target's.
		if rec.Target != nil && sameServerLists(rec.Target.DNS, st.DNS) {
			st.DNSSource, st.Metric = rec.Target.DNSSource, rec.Target.Metric
		}
		rec.After = &st
	}
	rec.Result = result
	rec.DoneAt = a.clock()
	h.Entries[i] = rec
	a.Snap.mu.Unlock()
	return a.persistHistory(h)
}

// sameServerLists compares two server lists as the adapter list would show
// them: trimmed, empty ones left out, in order.
func sameServerLists(a, b []string) bool {
	a, b = cleanServers(a), cleanServers(b)
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func cleanServers(list []string) []string {
	var out []string
	for _, s := range list {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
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
func (a *App) rememberSnapshot(rec *model.Snapshot, ad netcfg.Adapter) {
	a.snapshots[ad.Name] = AdapterSnapshot{
		ID:      rec.ID,
		GUID:    rec.Adapter.GUID,
		At:      rec.At,
		Request: stateRequest(ad.Name, rec.Before),
		Summary: rec.Before.Summary(),
	}
}

// recordOf finds a record by id in the loaded histories.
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

// updateRecord changes a record under the lock, through fn, and persists
// the history; fn returns false to leave the history as it was.
func (a *App) updateRecord(id string, fn func(rec *model.Snapshot) bool) error {
	key, _, ok := splitSnapshotID(id)
	if !ok {
		return fmt.Errorf("快照编号无效：%s", id)
	}
	h, err := a.historyFor(key)
	if err != nil {
		return err
	}
	a.Snap.mu.Lock()
	i := -1
	var rec *model.Snapshot
	if h != nil {
		for j, s := range h.Entries {
			if s.ID == id {
				i, rec = j, s.Clone()
			}
		}
	}
	if rec == nil || !fn(rec) {
		a.Snap.mu.Unlock()
		if rec == nil {
			return fmt.Errorf("快照 %s 不在历史中", id)
		}
		return nil
	}
	h.Entries[i] = rec
	a.Snap.mu.Unlock()
	return a.persistHistory(h)
}

// SetSnapshotNote sets a record's note.
func (a *App) SetSnapshotNote(id, note string) error {
	return a.updateRecord(id, func(rec *model.Snapshot) bool {
		rec.Note = strings.TrimSpace(note)
		return true
	})
}

// LockSnapshot marks or unmarks a record important.
func (a *App) LockSnapshot(id string, locked bool) error {
	return a.updateRecord(id, func(rec *model.Snapshot) bool {
		rec.Locked = locked
		return true
	})
}

// ScheduleRestore makes the record's change temporary: the recorded state
// goes back after minutes (0: when the app exits), and unless the user
// keeps the change within confirmSeconds (0: no such window). The timer
// starts with the first plan.
func (a *App) ScheduleRestore(id string, minutes, confirmSeconds int) error {
	if minutes < 0 || confirmSeconds < 0 || minutes > 24*60 {
		return fmt.Errorf("临时保留时间无效")
	}
	err := a.updateRecord(id, func(rec *model.Snapshot) bool {
		now := a.clock()
		plan := &model.RestorePlan{Mode: model.RestoreSession}
		if minutes > 0 {
			plan.Mode, plan.Minutes, plan.Due = model.RestoreTimed, minutes, now.Add(time.Duration(minutes)*time.Minute)
		}
		if confirmSeconds > 0 {
			plan.Confirm = &model.ConfirmWindow{Seconds: confirmSeconds, Due: now.Add(time.Duration(confirmSeconds) * time.Second)}
		}
		rec.Restore = plan
		return true
	})
	if err == nil {
		a.ensureSnapshotTimer()
		a.setStatus(a.planStatus())
	}
	return err
}

// ExtendRestore pushes a timed plan's due time forward by minutes.
func (a *App) ExtendRestore(id string, minutes int) error {
	if minutes <= 0 {
		return fmt.Errorf("延长的时间必须大于 0")
	}
	if _, rec := a.recordOf(id); rec == nil || rec.Restore == nil || rec.Restore.Mode != model.RestoreTimed {
		return fmt.Errorf("该记录没有进行中的限时临时配置")
	}
	err := a.updateRecord(id, func(rec *model.Snapshot) bool {
		if rec.Restore == nil || rec.Restore.Mode != model.RestoreTimed {
			return false
		}
		rec.Restore.Due = rec.Restore.Due.Add(time.Duration(minutes) * time.Minute)
		rec.Restore.Extended++
		return true
	})
	if err == nil {
		a.setStatus(a.planStatus())
	}
	return err
}

// KeepRestore drops the plan: the change stays for good.
func (a *App) KeepRestore(id string) error {
	err := a.updateRecord(id, func(rec *model.Snapshot) bool {
		if rec.Restore == nil {
			return false
		}
		rec.Restore = nil
		if rec.Note == "" {
			rec.Note = "已保留"
		}
		return true
	})
	if err == nil {
		a.setStatus("✓ 已保留本次变更，不再自动恢复")
		a.releaseSnapshotTimer()
	}
	return err
}

// PendingRestores lists the records with a plan, newest first, over every
// adapter, the ones held for the user included.
func (a *App) PendingRestores() []*model.Snapshot {
	a.Snap.mu.Lock()
	defer a.Snap.mu.Unlock()
	var out []*model.Snapshot
	for _, h := range a.Snap.histories {
		out = append(out, h.Pending()...)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out
}

// planStatus is the status line of the plans in flight.
func (a *App) planStatus() string {
	pending := a.PendingRestores()
	switch len(pending) {
	case 0:
		return ""
	case 1:
		s := pending[0]
		return fmt.Sprintf("⏱ [%s] 临时配置：%s；「保留」可取消自动恢复", s.Adapter.Name, s.Restore.DueText(a.clock()))
	default:
		return fmt.Sprintf("⏱ %d 项临时配置待恢复，最近的一项 %s", len(pending), pending[0].Restore.DueText(a.clock()))
	}
}

// ensureSnapshotTimer starts the one-second timer of the plans.
func (a *App) ensureSnapshotTimer() {
	a.Snap.mu.Lock()
	defer a.Snap.mu.Unlock()
	if a.Snap.timerOn || a.main == nil {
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

// releaseSnapshotTimer stops the timer once no plan is left.
func (a *App) releaseSnapshotTimer() {
	a.Snap.mu.Lock()
	defer a.Snap.mu.Unlock()
	if a.Snap.timerOn && len(a.Snap.pendingUnlocked()) == 0 {
		close(a.Snap.timerStop)
		a.Snap.timerOn = false
	}
}

// pendingUnlocked lists the plans; the caller holds mu.
func (s *SnapshotState) pendingUnlocked() []*model.Snapshot {
	var out []*model.Snapshot
	for _, h := range s.histories {
		out = append(out, h.Pending()...)
	}
	return out
}

// snapshotTick is the timer's step at now: a confirm window that closed
// restores the change at once; a due time that passed restores it. A
// restore held by an external change stays for the user. It runs on the UI
// thread; tests call it with their clock.
func (a *App) snapshotTick(now time.Time) {
	for _, s := range a.PendingRestores() {
		plan := s.Restore
		if plan == nil || plan.Held != "" {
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

// restoreCheck is what a restore looks at before any write: the adapter the
// record belongs to, as the lists have it now.
type restoreCheck struct {
	live  netcfg.Adapter
	found bool
}

// checkRestore finds the adapter a record was taken from. Identity is the
// GUID: a record with a GUID restores only onto the adapter with that GUID,
// whatever its name is now, and onto nothing if that adapter is gone; a
// record without one (taken from an adapter the list did not identify)
// goes by name, as the one-click rollback always did. The visible list is
// searched before the complete one, so the state shown is the state used.
func (a *App) checkRestore(rec *model.Snapshot) restoreCheck {
	var c restoreCheck
	for _, list := range [][]netcfg.Adapter{a.adapters, a.allAdapters} {
		for _, ad := range list {
			guid := strings.TrimSpace(ad.GUID)
			switch {
			case rec.Adapter.GUID != "" && guid != "":
				if store.SnapshotKey(guid) == store.SnapshotKey(rec.Adapter.GUID) {
					c.live, c.found = ad, true
				}
			case rec.Adapter.GUID == "" && guid == "" && ad.Name == rec.Adapter.Name:
				c.live, c.found = ad, true
			}
		}
		if c.found {
			break
		}
	}
	return c
}

// RestoreSnapshot puts the recorded state back, through the same checks
// the window's 恢复 button makes: identity, and the external changes that
// need the user's confirmation unless force is set. It is the entry for
// callers that already asked.
func (a *App) RestoreSnapshot(id string, force bool) {
	rec, h := a.recordOf(id)
	if rec == nil || h == nil {
		a.setStatus("✗ 快照 " + id + " 不在配置历史中")
		return
	}
	a.restoreSnapshotRecord(id, snapshotSourceRestore, force)
}

// restoreSnapshotRecord carries out the restore of a record under source:
// the identity check, the confirmation of external changes unless force,
// the write with its read-back, and the records of both. The status line
// is the restore report's, as the one-click rollback's is.
func (a *App) restoreSnapshotRecord(id, source string, force bool) {
	_, rec := a.recordOf(id)
	if rec == nil {
		a.setStatus("✗ 快照 " + id + " 不在配置历史中")
		return
	}
	check := a.checkRestore(rec)
	a.restoreRecord(rec, check.live, check.found, source, force)
}

// restoreRecord carries out the restore of rec onto the live adapter (found
// says whether the adapter is there), through the checks: identity, the
// confirmation of external changes unless force, the write with its
// read-back, and the records of both. A record without an id (an
// in-memory snapshot) is restored but not recorded. The status line is the
// restore report's, as the one-click rollback's is.
func (a *App) restoreRecord(rec *model.Snapshot, live netcfg.Adapter, found bool, source string, force bool) {
	id := rec.ID
	if !found {
		if id != "" {
			a.holdRestore(id, "网卡已不存在或被更换")
		}
		a.setStatus(fmt.Sprintf("✗ 无法恢复：网卡 [%s] 已不存在或被更换，已停止自动恢复", rec.Adapter.Name))
		return
	}
	willChange := stateChanges(live.Name, rec.Before, live)
	var external []configsvc.Item
	if rec.After != nil {
		external = stateChanges(live.Name, *rec.After, live)
	}
	if len(willChange) == 0 {
		if id != "" {
			_ = a.updateRecord(id, func(r *model.Snapshot) bool {
				if r.Restore == nil {
					return false
				}
				r.Restore = nil
				return true
			})
		}
		a.releaseSnapshotTimer()
		a.setStatus(fmt.Sprintf("✓ [%s] 已符合快照 %s 的配置，无需恢复", rec.Adapter.Name, rec.At.Format("15:04:05")))
		return
	}
	if len(external) > 0 && !force {
		if id != "" {
			a.holdRestore(id, "外部修改")
		}
		a.Snap.ConfirmID = id
		a.Snap.ConfirmWhy = changeLines(external)
		a.setStatus(fmt.Sprintf("⚠ [%s] 在快照之后被外部修改（%s），恢复前请在「配置历史」中确认", rec.Adapter.Name, strings.Join(fieldNames(external), "、")))
		return
	}
	a.Snap.ConfirmID = ""
	a.Snap.ConfirmWhy = nil
	// One restore at a time per record: a second tick or click while the
	// write is in flight starts nothing.
	flightKey := rec.ID
	if flightKey == "" {
		flightKey = rec.Adapter.Name
	}
	a.Snap.mu.Lock()
	if a.Snap.restoring == nil {
		a.Snap.restoring = map[string]bool{}
	}
	if a.Snap.restoring[flightKey] {
		a.Snap.mu.Unlock()
		a.setStatus("恢复仍在进行中，未重复执行")
		return
	}
	a.Snap.restoring[flightKey] = true
	a.Snap.mu.Unlock()
	adapterName := live.Name
	before := stateOf(live)
	req := stateRequest(adapterName, rec.Before)
	site := a.profileLocation()
	sysName := a.Form.Computer
	profile := model.Profile{
		Name: "快照恢复", Location: site, Adapter: adapterName, DHCP: req.DHCP,
		IPv4: append([]string(nil), req.IPv4...), Masks: append([]string(nil), req.Masks...),
		Gateways: append([]model.Gateway(nil), req.Gateways...), DNS: append([]string(nil), req.DNS...), Computer: sysName,
	}
	prevStatic := ""
	if req.DHCP {
		prevStatic = a.prevStaticIP(adapterName)
	}
	// The plan is off the moment the restore starts, so a second tick or
	// click cannot start a twin; the restore itself gets its own record.
	if id != "" {
		_ = a.updateRecord(id, func(r *model.Snapshot) bool {
			if r.Restore == nil {
				return false
			}
			r.Restore = nil
			return true
		})
	}
	a.releaseSnapshotTimer()
	identity := identityOf(live)
	restoreID := model.NewSnapshotID(identity, a.clock())
	if h, _ := a.historyFor(identity.GUID); h != nil {
		a.Snap.mu.Lock()
		restoreID = h.UniqueID(restoreID)
		a.Snap.mu.Unlock()
	}
	summary := rec.Before.Summary()
	done := fmt.Sprintf("已恢复 [%s] 至 %s", adapterName, summary)
	label := fmt.Sprintf("正在恢复 [%s] 至 %s…", adapterName, summary)
	if source == snapshotSourceRollback {
		done = fmt.Sprintf("已回退 [%s] 至 %s", adapterName, summary)
		label = fmt.Sprintf("正在回退 [%s] 至 %s…", adapterName, summary)
	}
	a.async(label, func() (string, error) {
		defer a.clearRestoreInFlight(flightKey)
		// A record whose DNS servers cannot be vouched for — none were recorded
		// and the source is unknown, or the source's read failed — restores
		// the addresses alone and leaves the DNS as it is: nothing may turn
		// "not read" into "automatic". (Integration point: with a request
		// that carries the DNS and metric modes, a known source maps to its
		// mode and an unknown one to 保持.)
		write, target := writeRequest, configsvc.FullTarget(req)
		if !rec.Before.RestoreSetsDNS() {
			write, target = writeAddress, configsvc.AddressTarget(req)
		}
		if _, err := write(req); err != nil {
			a.finishRestoreRecord(restoreID, identity, source, before, nil, "失败："+err.Error())
			return "", err
		}
		logEntry := store.LogFormat(time.Now(), site, sysName, adapterName, profile)
		if req.DHCP {
			_ = a.store.AppendLog(logEntry)
			a.finishRestoreRecord(restoreID, identity, source, before, nil, "已切换为自动获取")
			a.syncAdapterDHCP(adapterName, prevStatic, true, source)
			return "", nil
		}
		res := a.waitAdapterStatic(target, true)
		var after *model.ConfigState
		if res.Result.Found {
			st := stateOf(res.Result.Adapter)
			after = &st
		}
		a.finishRestoreRecord(restoreID, identity, source, before, after, res.Result.Status.String())
		return a.reportStatic(res, staticReport{
			done: done,
			log:  logEntry,
		})
	})
}

// clearRestoreInFlight lets the next restore of the key start; the work
// goroutine calls it when the write and its read-back are over.
func (a *App) clearRestoreInFlight(key string) {
	a.Snap.mu.Lock()
	delete(a.Snap.restoring, key)
	a.Snap.mu.Unlock()
}

// holdRestore marks a plan as waiting for the user, with the reason.
func (a *App) holdRestore(id, reason string) {
	_ = a.updateRecord(id, func(r *model.Snapshot) bool {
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
	})
}

// finishRestoreRecord records the restore as a change of its own: the state
// it replaced, the state read back after it, and the verdict.
func (a *App) finishRestoreRecord(id string, adapter model.AdapterIdentity, source string, before model.ConfigState, after *model.ConfigState, result string) {
	h, err := a.historyFor(adapter.GUID)
	if err != nil {
		return
	}
	rec := &model.Snapshot{ID: id, Adapter: adapter, At: a.clock(), Scope: model.ScopeAll, Source: source, Location: a.profileLocation(), Before: before, After: after, Result: result, DoneAt: a.clock()}
	a.Snap.mu.Lock()
	h.Adapter = adapter
	h.Add(rec)
	a.Snap.mu.Unlock()
	_ = a.persistHistory(h)
}

func fieldNames(items []configsvc.Item) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, string(it.Field))
	}
	return out
}

// SaveSnapshotAsPreset stores the record's Before state as a preset.
func (a *App) SaveSnapshotAsPreset(id string) {
	h, rec := a.recordOf(id)
	if rec == nil || h == nil {
		a.setStatus("✗ 快照 " + id + " 不在配置历史中")
		return
	}
	name := fmt.Sprintf("快照 %s %s", rec.Adapter.Name, rec.At.Format("2006-01-02 15:04"))
	p := model.Profile{
		Name: name, Location: rec.Location, Adapter: rec.Adapter.Name, DHCP: rec.Before.DHCP,
		IPv4: append([]string(nil), rec.Before.IPv4...), Masks: append([]string(nil), rec.Before.Masks...),
		Gateways: append([]model.Gateway(nil), rec.Before.Gateways...), DNS: append([]string(nil), rec.Before.DNS...),
		Usage: 0, UpdatedAt: a.clock(),
	}
	next := append(append([]model.Profile(nil), a.profiles...), p)
	model.SortProfiles(next)
	if err := a.commitProfiles(next); err != nil {
		a.setStatus("✗ 另存预设失败：" + err.Error())
		return
	}
	a.setStatus("✓ 已另存为预设「" + name + "」")
}

// RequestQuit is the exit path's: with temporary configurations pending, the
// main window asks what to do with them and quits once told; without any,
// it quits at once. The tray's 退出程序 calls it with its own quit.
func (a *App) RequestQuit(quit func()) {
	if len(a.PendingRestores()) == 0 {
		quit()
		return
	}
	a.Snap.ExitOpen = true
	a.Snap.ExitAfter = quit
	a.showMainWindow()
	a.invalidateAll()
}

// ExitRestoreAll restores every pending configuration now and quits when
// the restores are done.
func (a *App) ExitRestoreAll() {
	a.Snap.ExitOpen = false
	quit := a.Snap.ExitAfter
	a.Snap.ExitAfter = nil
	pending := a.PendingRestores()
	for _, s := range pending {
		a.restoreSnapshotRecord(s.ID, snapshotSourceExit, true)
	}
	go func() {
		for a.busyNow() {
			time.Sleep(50 * time.Millisecond)
		}
		if a.main == nil {
			if quit != nil {
				quit()
			}
			return
		}
		a.post(quit)
	}()
}

// ExitKeepAll keeps every pending configuration and quits.
func (a *App) ExitKeepAll() {
	a.Snap.ExitOpen = false
	quit := a.Snap.ExitAfter
	a.Snap.ExitAfter = nil
	for _, s := range a.PendingRestores() {
		_ = a.KeepRestore(s.ID)
	}
	a.setStatus("")
	if quit != nil {
		quit()
	}
}

// ExitCancel closes the exit question.
func (a *App) ExitCancel() {
	a.Snap.ExitOpen = false
	a.Snap.ExitAfter = nil
}
