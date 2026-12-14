package routing

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Runner runs one route command line and returns what it printed.
type Runner func(line string) (string, error)

// Executor runs plans against the routing table through functions a test can
// replace. The zero value runs the real commands.
type Executor struct {
	Run       Runner                 // runs one command; nil runs it for real
	ReadTable func() (string, error) // returns `route print -4` output; nil reads the real table
	Local     func() []LocalAddress  // the machine's addresses; nil means unknown
}

func (x Executor) runner() Runner {
	if x.Run != nil {
		return x.Run
	}
	return liveRun
}

func (x Executor) reader() func() (string, error) {
	if x.ReadTable != nil {
		return x.ReadTable
	}
	return liveTable
}

func (x Executor) addresses() []LocalAddress {
	if x.Local == nil {
		return nil
	}
	return x.Local()
}

// read runs the table reader, parses the entries and keeps them as the run's
// latest view of the table; text is what the reader printed.
func (x Executor) read(run *Run) (entries []RouteEntry, text string, err error) {
	text, err = x.reader()()
	if err != nil {
		return nil, text, err
	}
	entries = ParseTable(text)
	run.Table = text
	run.last = entries
	return entries, text, nil
}

// Status is how a run ended.
type Status int

const (
	StatusNoChange     Status = iota // nothing to do: every route was in place and the default route is as asked
	StatusVerified                   // every step ran and was read back
	StatusCompensated                // a step failed and every change this run owned was undone and read back
	StatusPartial                    // a change this run owned was not undone, or a delete took routes it should not have: the table is not as it was
	StatusUndetermined               // a command ran but the table could not be read back: the outcome is unknown, read the table and check
	StatusBlocked                    // conflicts, or the target could not be located: nothing ran
	StatusDrift                      // the table changed since the confirmed plan: nothing ran, confirm the new plan
	StatusReadFailed                 // the table could not be read before the first command: nothing ran
)

// String names the status the way the screen shows it.
func (s Status) String() string {
	switch s {
	case StatusNoChange:
		return "无需变更"
	case StatusVerified:
		return "已验证"
	case StatusCompensated:
		return "失败已补偿"
	case StatusPartial:
		return "部分完成"
	case StatusUndetermined:
		return "状态未定"
	case StatusBlocked:
		return "已阻止"
	case StatusDrift:
		return "需重新确认"
	case StatusReadFailed:
		return "读取失败"
	}
	return "未知"
}

// Changed reports whether the run may have left something in the table that
// an undo can still reverse.
func (s Status) Changed() bool { return s == StatusVerified || s == StatusPartial }

// StepState is how one step of a run ended.
type StepState int

const (
	StepPending      StepState = iota // not reached
	StepDone                          // this run's command changed the table and the readback confirmed it
	StepSkipped                       // nothing to run, or the route is as wanted without this run changing it
	StepFailed                        // the command failed, or the readback did not show the change
	StepUndetermined                  // the command ran but the table could not be read back: unknown
	StepUndone                        // a later step failed and this step's change was undone and read back
	StepUndoFailed                    // the undo was not done or could not be read back: the change remains
)

// String names the state the way the screen shows it.
func (s StepState) String() string {
	switch s {
	case StepPending:
		return "未执行"
	case StepDone:
		return "已完成"
	case StepSkipped:
		return "跳过"
	case StepFailed:
		return "失败"
	case StepUndetermined:
		return "状态未定"
	case StepUndone:
		return "已撤销"
	case StepUndoFailed:
		return "撤销失败"
	}
	return "未知"
}

// UndoAttempt is how one step was compensated, or why it was not.
type UndoAttempt struct {
	Command  string
	Output   string
	Err      error
	Verified bool
	Note     string
}

// StepRun is one executed step.
type StepRun struct {
	Step   Step
	State  StepState
	Owned  bool   // this run's command changed the table and the readback confirmed it: only such a step is ever undone
	Output string // what the command printed
	Err    error  // why it failed
	Undo   *UndoAttempt
	Note   string       // what the readback or the undo found
	Lost   []RouteEntry // DeleteDefault: routes that vanished with it; left as they are, for the report
}

// UndoRecord is what a run left changed, for 撤销上次分流.
type UndoRecord struct {
	Adapter           string
	Identity          AdapterIdentity // the adapter the changes were made through; it must still be there to undo
	InterfaceIP       string          // the adapter's address the routing table names the interface by
	IfIndex           int
	Persistent        bool         // the added routes were -p
	Added             []RouteEntry // active routes the run added
	RemovedDefault    *RouteEntry  // the default route the run removed
	DefaultPersistent bool         // the removed default route was also in the persistent table
	At                time.Time
}

// Empty reports whether there is nothing to undo.
func (r *UndoRecord) Empty() bool {
	return r == nil || (len(r.Added) == 0 && r.RemovedDefault == nil)
}

// Run is what Execute, Undo or DeleteEntry did.
type Run struct {
	Plan       Plan
	Assessment Assessment
	Status     Status
	Err        error
	Steps      []StepRun
	Log        []string     // "> command" and what it printed, in order
	Table      string       // the last table read
	last       []RouteEntry // the entries of the last table read
	owned      int          // steps whose change this run owned and gave back, or tried to
	StartedAt  time.Time
	FinishedAt time.Time
}

// Record is what an undo would reverse — the changes this run owned and did
// not give up — or nil when nothing is left.
func (r *Run) Record() *UndoRecord {
	if r == nil || !r.Status.Changed() {
		return nil
	}
	rec := &UndoRecord{Adapter: r.Plan.Adapter, Identity: r.Plan.Identity, InterfaceIP: r.Plan.InterfaceIP, IfIndex: r.Plan.IfIndex, Persistent: r.Plan.Persist, At: r.FinishedAt}
	for _, s := range r.Steps {
		if !s.Owned || (s.State != StepDone && s.State != StepUndoFailed) {
			continue
		}
		switch s.Step.Kind {
		case StepAdd:
			rec.Added = append(rec.Added, s.Step.Entry)
		case StepDeleteDefault:
			e := s.Step.Entry
			rec.RemovedDefault = &e
			rec.DefaultPersistent = s.Step.Persistent
		}
	}
	if rec.Empty() {
		return nil
	}
	return rec
}

// logLine records a command and its output for the raw view.
func (r *Run) logLine(cmd, out string) {
	r.Log = append(r.Log, "> "+cmd)
	if strings.TrimSpace(out) != "" {
		r.Log = append(r.Log, strings.TrimSpace(out))
	}
}

// Commands lists the commands that ran, in order.
func (r *Run) Commands() []string {
	var out []string
	for _, s := range r.Steps {
		if s.Ran() {
			out = append(out, s.Step.Command)
		}
		if s.Undo != nil && s.Undo.Command != "" {
			out = append(out, s.Undo.Command)
		}
	}
	return out
}

// Ran reports whether the step's command was issued.
func (s StepRun) Ran() bool {
	return s.State == StepDone || s.State == StepFailed || s.State == StepUndetermined || s.State == StepUndone || s.State == StepUndoFailed
}

// routeName is "dest/mask 经 gw" of a step's route.
func routeName(s Step) string {
	switch s.Kind {
	case StepAdd, StepExists, StepDirect:
		name := s.Target.CIDR()
		if ipv4(s.Entry.Gateway) != nil {
			name += " 经 " + s.Entry.Gateway
		}
		return name
	}
	name := strings.TrimSpace(s.Entry.Dest) + "/" + strings.TrimSpace(s.Entry.Mask)
	if ipv4(s.Entry.Gateway) != nil {
		name += " 经 " + s.Entry.Gateway
	}
	if s.Entry.Interface != "" {
		name += " 接口 " + s.Entry.Interface
	}
	return name
}

// LeftNotes names the changes an undo could still reverse, the routes that
// vanished and were not put back, and the steps whose outcome is unknown.
func (r *Run) LeftNotes() []string {
	var out []string
	for _, s := range r.Steps {
		name := routeName(s.Step)
		switch {
		case s.State == StepUndetermined:
			out = append(out, s.Step.Kind.String()+" "+name+" 状态未定（回读失败，请刷新路由表核对）")
		case len(s.Lost) > 0:
			out = append(out, "非目标路由 "+ifaceListRoute(s.Lost)+" 随删除消失，未自动写回")
		case s.State == StepUndoFailed:
			note := s.Step.Kind.String() + " " + name + " 未撤销"
			out = append(out, note+"（"+undoNote(s)+"）")
		case s.State == StepFailed && (s.Step.Kind == StepRemoveAdded || s.Step.Kind == StepRestoreDefault):
			out = append(out, s.Step.Kind.String()+" "+name+" 未完成（"+s.Err.Error()+"）")
		case s.State == StepDone && s.Owned && (s.Step.Kind == StepAdd || s.Step.Kind == StepDeleteDefault):
			note := s.Step.Kind.String() + " " + name + " 已生效"
			if s.Undo != nil && !s.Undo.Verified {
				note += "（" + undoNote(s) + "）"
			}
			out = append(out, note)
		}
	}
	return out
}

func undoNote(s StepRun) string {
	if s.Undo == nil {
		return ""
	}
	switch {
	case s.Undo.Err != nil && s.Undo.Note != "":
		return s.Undo.Note + "：" + s.Undo.Err.Error()
	case s.Undo.Err != nil:
		return s.Undo.Err.Error()
	}
	return s.Undo.Note
}

// Summary is the one-line outcome the status bar shows, with its ✓/✗/⚠.
func (r *Run) Summary() string {
	if r.Plan.Adapter == "" {
		return r.deleteSummary()
	}
	if r.isUndo() {
		return r.undoSummary()
	}
	switch r.Status {
	case StatusNoChange:
		return "✓ 路由已符合计划，无需变更（" + strings.Join(r.skipNotes(), "；") + "）"
	case StatusVerified:
		return fmt.Sprintf("✓ 网卡 [%s] 已执行 %d 步并回读验证：%s", r.Plan.Adapter, len(r.Commands()), strings.Join(r.Commands(), "；"))
	case StatusCompensated:
		if r.owned == 0 {
			return fmt.Sprintf("✗ %v；本次未变更任何路由，无需撤销", r.Err)
		}
		return fmt.Sprintf("✗ %v；已按相反顺序撤销本次全部变更并回读确认，路由表恢复原状", r.Err)
	case StatusPartial:
		return fmt.Sprintf("✗ %v；%s；可用「撤销上次分流」重试或到路由表管理核对", r.Err, strings.Join(r.LeftNotes(), "；"))
	case StatusUndetermined:
		return fmt.Sprintf("⚠ %v；本次确认的变更已全部撤销，但该步状态未定，请刷新路由表人工核对：%s", r.Err, strings.Join(r.LeftNotes(), "；"))
	case StatusBlocked:
		return "✗ 已停止，未执行任何命令：" + r.Err.Error()
	case StatusDrift:
		return "⚠ 路由表与预览时不一致，已按当前路由表重新生成计划，请核对后点击「确认执行」"
	case StatusReadFailed:
		return "✗ " + r.Err.Error()
	}
	return ""
}

// isUndo reports whether the run reversed an earlier run.
func (r *Run) isUndo() bool {
	for _, s := range r.Steps {
		if s.Step.Kind == StepRemoveAdded || s.Step.Kind == StepRestoreDefault {
			return true
		}
	}
	return false
}

func (r *Run) undoSummary() string {
	done := r.Commands()
	switch r.Status {
	case StatusVerified, StatusNoChange:
		if len(done) == 0 {
			return "✓ 上次分流的变更已不存在，无需撤销"
		}
		return "✓ 已撤销上次分流并回读确认：" + strings.Join(done, "；")
	case StatusPartial:
		return "✗ 撤销中断：" + r.Err.Error() + "；剩余：" + strings.Join(r.LeftNotes(), "；")
	case StatusUndetermined:
		return "⚠ 撤销命令已执行但回读失败，状态未定，请刷新路由表人工核对：" + r.Err.Error()
	case StatusReadFailed:
		return "✗ " + r.Err.Error()
	}
	return ""
}

// deleteSummary is the status bar line of a single-route delete.
func (r *Run) deleteSummary() string {
	name := ""
	if len(r.Steps) > 0 {
		name = routeName(r.Steps[0].Step)
	}
	switch r.Status {
	case StatusVerified:
		return "✓ 已删除并回读确认：" + strings.Join(r.Commands(), "；")
	case StatusNoChange:
		return "⚠ " + r.Err.Error()
	case StatusBlocked:
		return "✗ 未删除 " + name + "：" + r.Err.Error()
	}
	return "✗ " + r.Err.Error()
}

// skipNotes is what the steps that ran nothing say.
func (r *Run) skipNotes() []string {
	var out []string
	for _, s := range r.Steps {
		if s.Step.Kind == StepKeepDefault {
			out = append(out, s.Step.Note)
			continue
		}
		out = append(out, s.Step.Kind.String()+" "+routeName(s.Step))
	}
	return out
}

// Windows route command results, in both languages.
func objectExists(out string) bool {
	o := strings.ToLower(out)
	return strings.Contains(o, "对象已存在") || strings.Contains(o, "object already exists")
}

func routeNotFound(out string) bool {
	o := strings.ToLower(out)
	return strings.Contains(o, "路由找不到") || strings.Contains(o, "not found") || strings.Contains(o, "找不到")
}

// addedEntry is the active table row a route add of the plan produces.
func addedEntry(p Plan, t Target) RouteEntry {
	return RouteEntry{Dest: strings.TrimSpace(t.Net), Mask: strings.TrimSpace(t.Mask),
		Gateway: strings.TrimSpace(p.Gateway), Interface: strings.TrimSpace(p.InterfaceIP)}
}

// Execute runs p the way the screen confirmed it: the table is read, the plan
// assessed against it and the machine's addresses, and the result compared
// with confirmed (the Fingerprint of the assessment the user saw). A
// different table is ErrDrift with nothing run. Then every route to add is
// added and read back, then the default route is removed and read back,
// including a check for routes that vanished with it (they are reported and
// left alone, never written back). A step is owned — and so ever undone —
// only when its command succeeded and the readback showed the change; a
// route someone else added or removed meanwhile is never claimed, and a
// readback that fails leaves the step undetermined. The first failure stops
// the run and undoes every owned change in reverse order, reading each undo
// back; an undo that is not done leaves the run StatusPartial with what is
// left in Record.
func (x Executor) Execute(p Plan, confirmed string) *Run {
	run := &Run{Plan: p, StartedAt: time.Now()}
	defer func() { run.FinishedAt = time.Now() }()
	if err := p.Validate(); err != nil {
		run.Status = StatusBlocked
		run.Err = err
		return run
	}
	before, _, err := x.read(run)
	if err != nil {
		run.Status = StatusReadFailed
		run.Err = fmt.Errorf("读取路由表失败：%w", err)
		return run
	}
	run.Assessment = Assess(p, before, x.addresses())
	if blk := run.Assessment.Blocking(); blk != nil {
		run.Status = StatusBlocked
		run.Err = blk
		return run
	}
	if run.Assessment.Fingerprint() != confirmed {
		run.Status = StatusDrift
		run.Err = ErrDrift
		return run
	}
	run.Steps = make([]StepRun, len(run.Assessment.Steps))
	for i, st := range run.Assessment.Steps {
		if st.Kind == StepAdd {
			st.Entry = addedEntry(p, st.Target)
		}
		run.Steps[i].Step = st
		if !st.Kind.Runs() {
			run.Steps[i].State = StepSkipped
		}
	}
	if run.Assessment.ChangeCount() == 0 {
		run.Status = StatusNoChange
		return run
	}
	failed := -1
	for i := range run.Steps {
		sr := &run.Steps[i]
		switch sr.Step.Kind {
		case StepAdd:
			if !x.add(sr, run) {
				failed = i
			}
		case StepDeleteDefault:
			if !x.removeDefault(sr, run) {
				failed = i
			}
		}
		if failed >= 0 {
			break
		}
	}
	if failed < 0 {
		run.Status = StatusVerified
		if lost := run.LostRoutes(); len(lost) > 0 {
			run.Status = StatusPartial
			run.Err = fmt.Errorf("删除默认路由时非目标路由 %s 随之消失，未自动写回，请到路由表管理核对", ifaceListRoute(lost))
		}
		return run
	}
	run.Err = run.Steps[failed].Err
	undone, undetermined := x.compensate(run, failed)
	switch {
	case !undone:
		run.Status = StatusPartial
	case undetermined:
		run.Status = StatusUndetermined
	default:
		run.Status = StatusCompensated
	}
	return run
}

// LostRoutes is every route that vanished with a delete of this run and was
// not put back.
func (r *Run) LostRoutes() []RouteEntry {
	var out []RouteEntry
	for _, s := range r.Steps {
		out = append(out, s.Lost...)
	}
	return out
}

// add runs one route add and reads the table back for it. The step is owned
// only when the command succeeded and the readback shows the route; a route
// the command found already there is someone else's, and is left alone.
func (x Executor) add(sr *StepRun, run *Run) bool {
	st := sr.Step
	p := run.Plan
	out, err := x.runner()(st.Command)
	run.logLine(st.Command, out)
	sr.Output = out
	if err != nil && !objectExists(out) {
		sr.State = StepFailed
		sr.Err = fmt.Errorf("%s 失败：%w", st.Command, err)
		x.reportPresence(sr, run, st.Target.Net, st.Target.Mask, p.Gateway, p.InterfaceIP)
		return false
	}
	after, _, rerr := x.read(run)
	if rerr != nil {
		sr.State = StepUndetermined
		sr.Err = fmt.Errorf("%s 已执行但回读失败，状态未定：%v", st.Command, rerr)
		return false
	}
	if !presentActive(after, st.Target.Net, st.Target.Mask, p.Gateway, p.InterfaceIP) {
		sr.State = StepFailed
		sr.Err = fmt.Errorf("%s 已执行但回读未找到新路由", st.Command)
		return false
	}
	if err != nil {
		// 对象已存在: the route was put there by someone else between the
		// read and the command. It is never this run's, whatever the
		// persistent table says.
		if st.Persistent && !presentPersistent(after, st.Target.Net, st.Target.Mask, p.Gateway) {
			sr.State = StepFailed
			sr.Err = fmt.Errorf("%s 报告对象已存在：该活动路由非本次添加，永久表没有该条目，持久化未完成；已停止后续操作，原活动条目保留", st.Command)
			return false
		}
		sr.State = StepSkipped
		sr.Note = "命令报告对象已存在：该路由非本次添加，回读确认存在（含永久条目），未计入本次变更"
		return true
	}
	if st.Persistent && !presentPersistent(after, st.Target.Net, st.Target.Mask, p.Gateway) {
		// The active route is this run's (the command succeeded); the
		// persistent copy did not land. The run owns the active route and
		// gives it back.
		sr.State = StepFailed
		sr.Owned = true
		sr.Err = fmt.Errorf("%s 已执行但永久表未找到新路由，持久化未完成（活动条目为本次新增，将撤销）", st.Command)
		return false
	}
	sr.State = StepDone
	sr.Owned = true
	sr.Note = "回读确认"
	return true
}

// reportPresence reads the table after a failed command, only to tell the
// user whether the route is there; it never claims the route. A readback
// that fails leaves the step undetermined.
func (x Executor) reportPresence(sr *StepRun, run *Run, dest, mask, gw, iface string) {
	after, _, rerr := x.read(run)
	if rerr != nil {
		sr.State = StepUndetermined
		sr.Err = fmt.Errorf("%v；回读也失败，状态未定，请人工核对", sr.Err)
		return
	}
	switch {
	case presentActive(after, dest, mask, gw, iface):
		sr.Note = "回读：该路由当前存在，非本次添加或删除，未处理"
	case presentActive(after, dest, mask, "", "") || presentPersistent(after, dest, mask, ""):
		sr.Note = "回读：该网段当前已有其他下一跳或接口的路由，非本次添加，未处理"
	default:
		sr.Note = "回读：该路由当前不存在"
	}
}

// removeDefault runs the default route delete, reads the table back for it,
// and lists the routes that vanished with it: they are reported and left as
// they are, since whether this delete or someone else removed them cannot be
// told apart. The step is owned only when the command succeeded and the
// readback shows the route gone.
func (x Executor) removeDefault(sr *StepRun, run *Run) bool {
	st := sr.Step
	baseline := run.last // the table as of the latest read, after the last add
	out, err := x.runner()(st.Command)
	run.logLine(st.Command, out)
	sr.Output = out
	if err != nil && !routeNotFound(out) {
		sr.State = StepFailed
		sr.Err = fmt.Errorf("%s 失败：%w", st.Command, err)
		x.reportPresence(sr, run, st.Entry.Dest, st.Entry.Mask, st.Entry.Gateway, st.Entry.Interface)
		return false
	}
	after, _, rerr := x.read(run)
	if rerr != nil {
		sr.State = StepUndetermined
		sr.Err = fmt.Errorf("%s 已执行但回读失败，状态未定：%v", st.Command, rerr)
		return false
	}
	if presentActive(after, st.Entry.Dest, st.Entry.Mask, st.Entry.Gateway, st.Entry.Interface) {
		sr.State = StepFailed
		sr.Err = fmt.Errorf("%s 已执行但回读仍存在该默认路由", st.Command)
		return false
	}
	for _, e := range baseline {
		if e.Persistent || sameEntry(e, st.Entry) || hasEntry(after, e) {
			continue
		}
		sr.Lost = append(sr.Lost, e)
	}
	if err != nil {
		sr.State = StepSkipped
		sr.Note = "命令报告路由找不到：该默认路由非本次删除，回读确认已不存在，未计入本次变更"
	} else {
		sr.State = StepDone
		sr.Owned = true
		sr.Note = "回读确认"
	}
	if len(sr.Lost) > 0 {
		sr.Note += "；非目标路由 " + ifaceListRoute(sr.Lost) + " 随之消失，未自动写回，请到路由表管理核对"
	}
	return true
}

// compensate undoes every owned step up to and including failed, in reverse
// order, reading each undo back; a step whose outcome is unknown is left
// alone and reported. It reports whether every owned change was undone, and
// whether any step is undetermined. The number of owned steps is kept, so
// the report can tell a run that never changed anything from one that gave
// its changes back.
func (x Executor) compensate(run *Run, failed int) (undone, undetermined bool) {
	undone = true
	for i := failed; i >= 0; i-- {
		sr := &run.Steps[i]
		if sr.State == StepUndetermined {
			undetermined = true
		}
		if !sr.Owned {
			continue
		}
		run.owned++
		if !x.undoStep(sr, run) {
			undone = false
		}
	}
	return undone, undetermined
}

// undoStep reverses one owned step: a route this run added is deleted, a
// default route this run removed is added back, each read back in both the
// active and the persistent scope. Nothing is written while the table cannot
// be read. External changes are kept: a route someone else changed or removed
// is not touched, a default route someone else added is not duplicated.
func (x Executor) undoStep(sr *StepRun, run *Run) bool {
	p := run.Plan
	st := sr.Step
	before, _, berr := x.read(run)
	if berr != nil {
		sr.Undo = &UndoAttempt{Err: berr, Note: "撤销前回读失败，未执行撤销"}
		return false
	}
	var cmd string
	switch st.Kind {
	case StepAdd:
		ours := presentActive(before, st.Target.Net, st.Target.Mask, p.Gateway, p.InterfaceIP) ||
			(st.Persistent && presentPersistent(before, st.Target.Net, st.Target.Mask, p.Gateway))
		if !ours {
			sr.Owned = false
			sr.State = StepSkipped
			sr.Undo = &UndoAttempt{Verified: true, Note: routeStillThere(before, st.Target.Net, st.Target.Mask)}
			return true
		}
		cmd = deleteRouteCommand(st.Target.Net, st.Target.Mask, p.Gateway, p.IfIndex, st.Persistent)
	case StepDeleteDefault:
		if presentActive(before, DefaultDest, DefaultMask, st.Entry.Gateway, st.Entry.Interface) {
			sr.Owned = false
			sr.State = StepSkipped
			sr.Undo = &UndoAttempt{Verified: true, Note: "默认路由已存在（外部添加或从未删除），保留"}
			return true
		}
		cmd = restoreDefaultCommand(st.Entry, p.IfIndex, st.Persistent)
	default:
		return true
	}
	out, err := x.runner()(cmd)
	run.logLine(cmd, out)
	ua := &UndoAttempt{Command: cmd, Output: out, Err: err}
	sr.Undo = ua
	if err != nil && !(st.Kind == StepAdd && routeNotFound(out)) && !(st.Kind == StepDeleteDefault && objectExists(out)) {
		sr.State = StepUndoFailed
		ua.Note = "撤销命令失败"
		return false
	}
	after, _, rerr := x.read(run)
	if rerr != nil {
		sr.State = StepUndoFailed
		ua.Note = "撤销后回读失败，无法确认"
		return false
	}
	switch st.Kind {
	case StepAdd:
		if presentActive(after, st.Target.Net, st.Target.Mask, p.Gateway, p.InterfaceIP) {
			sr.State = StepUndoFailed
			ua.Note = "撤销后活动路由仍在"
			return false
		}
		if st.Persistent && presentPersistent(after, st.Target.Net, st.Target.Mask, p.Gateway) {
			sr.State = StepUndoFailed
			ua.Note = "活动路由已删除，永久表仍有该路由"
			return false
		}
		ua.Note = "已删除并回读确认"
	case StepDeleteDefault:
		if !presentActive(after, DefaultDest, DefaultMask, st.Entry.Gateway, st.Entry.Interface) {
			sr.State = StepUndoFailed
			ua.Note = "撤销后默认路由仍不存在"
			return false
		}
		if st.Persistent && !presentPersistent(after, DefaultDest, DefaultMask, st.Entry.Gateway) {
			sr.State = StepUndoFailed
			ua.Note = "活动默认路由已恢复，永久表未恢复"
			return false
		}
		ua.Note = "已恢复并回读确认"
	}
	ua.Verified = true
	sr.State = StepUndone
	sr.Owned = false
	return true
}

// routeStillThere says, for a destination whose planned route is not in the
// table, whether some other route to it is (changed externally, kept) or
// none is (gone already).
func routeStillThere(entries []RouteEntry, dest, mask string) string {
	if presentActive(entries, dest, mask, "", "") || presentPersistent(entries, dest, mask, "") {
		return "该网段的路由已被外部改为其他下一跳或接口，保留"
	}
	return "该路由已不存在（外部删除），未撤销"
}

// Undo reverses rec: the routes an earlier run added are deleted, in reverse
// order, only while they still match what was added, and the default route it
// removed is added back unless one is there already. Nothing is written while
// the table cannot be read; every step is read back in both scopes.
func (x Executor) Undo(rec UndoRecord) *Run {
	run := &Run{Plan: Plan{Adapter: rec.Adapter, IfIndex: rec.IfIndex, Persist: rec.Persistent, Identity: rec.Identity}, StartedAt: time.Now()}
	defer func() { run.FinishedAt = time.Now() }()
	for i := len(rec.Added) - 1; i >= 0; i-- {
		e := rec.Added[i]
		run.Steps = append(run.Steps, StepRun{Step: Step{Kind: StepRemoveAdded, Entry: e, Persistent: rec.Persistent,
			Command: deleteRouteCommand(e.Dest, e.Mask, e.Gateway, rec.IfIndex, rec.Persistent)}})
	}
	if rec.RemovedDefault != nil {
		run.Steps = append(run.Steps, StepRun{Step: Step{Kind: StepRestoreDefault, Entry: *rec.RemovedDefault, Persistent: rec.DefaultPersistent,
			Command: restoreDefaultCommand(*rec.RemovedDefault, rec.IfIndex, rec.DefaultPersistent)}})
	}
	if _, _, err := x.read(run); err != nil {
		run.Status = StatusReadFailed
		run.Err = fmt.Errorf("读取路由表失败：%w", err)
		return run
	}
	stopped := false
	for i := range run.Steps {
		sr := &run.Steps[i]
		var ok bool
		switch sr.Step.Kind {
		case StepRemoveAdded:
			ok = x.removeAdded(sr, run)
		case StepRestoreDefault:
			ok = x.restoreDefault(sr, run)
		}
		if !ok {
			stopped = true
			break
		}
	}
	switch {
	case stopped && run.hasUndetermined():
		run.Status = StatusUndetermined
		run.Err = lastErr(run.Steps)
	case stopped:
		run.Status = StatusPartial
		run.Err = lastErr(run.Steps)
	case run.doneCount() == 0:
		run.Status = StatusNoChange
	default:
		run.Status = StatusVerified
	}
	return run
}

func (r *Run) hasUndetermined() bool {
	for _, s := range r.Steps {
		if s.State == StepUndetermined {
			return true
		}
	}
	return false
}

func lastErr(steps []StepRun) error {
	for i := len(steps) - 1; i >= 0; i-- {
		if steps[i].Err != nil {
			return steps[i].Err
		}
	}
	return errors.New("未知错误")
}

// doneCount is the number of undo steps that changed something.
func (r *Run) doneCount() int {
	n := 0
	for _, s := range r.Steps {
		if s.State == StepDone {
			n++
		}
	}
	return n
}

// removeAdded deletes one route an earlier run added, when it is still that
// route. Nothing is written while the table cannot be read.
func (x Executor) removeAdded(sr *StepRun, run *Run) bool {
	e := sr.Step.Entry
	before, _, err := x.read(run)
	if err != nil {
		sr.State = StepFailed
		sr.Err = fmt.Errorf("撤销前读取路由表失败，未执行 %s：%v", sr.Step.Command, err)
		return false
	}
	if !presentActive(before, e.Dest, e.Mask, e.Gateway, e.Interface) {
		sr.State = StepSkipped
		if presentPersistent(before, e.Dest, e.Mask, e.Gateway) {
			sr.Note = "永久条目仍在但活动条目已不是本路由，请在路由表管理核对"
		} else {
			sr.Note = routeStillThere(before, e.Dest, e.Mask)
		}
		return true
	}
	out, cerr := x.runner()(sr.Step.Command)
	run.logLine(sr.Step.Command, out)
	sr.Output = out
	if cerr != nil && !routeNotFound(out) {
		sr.State = StepFailed
		sr.Err = fmt.Errorf("%s 失败：%w", sr.Step.Command, cerr)
		return false
	}
	after, _, rerr := x.read(run)
	if rerr != nil {
		sr.State = StepUndetermined
		sr.Err = fmt.Errorf("%s 已执行但回读失败，状态未定：%v", sr.Step.Command, rerr)
		return false
	}
	if presentActive(after, e.Dest, e.Mask, e.Gateway, e.Interface) {
		sr.State = StepFailed
		sr.Err = fmt.Errorf("%s 已执行但回读仍存在该路由", sr.Step.Command)
		return false
	}
	if sr.Step.Persistent && presentPersistent(after, e.Dest, e.Mask, e.Gateway) {
		sr.State = StepFailed
		sr.Err = fmt.Errorf("%s 已执行，活动路由已删除但永久表仍有该路由", sr.Step.Command)
		return false
	}
	var lost []RouteEntry
	for _, o := range before {
		if o.Persistent || sameEntry(o, e) || hasEntry(after, o) {
			continue
		}
		lost = append(lost, o)
	}
	sr.State = StepDone
	sr.Owned = true
	sr.Note = "已删除并回读确认"
	if len(lost) > 0 {
		sr.Lost = lost
		sr.Note += "；非目标路由 " + ifaceListRoute(lost) + " 随之消失，未自动写回，请到路由表管理核对"
	}
	return true
}

func ifaceListRoute(entries []RouteEntry) string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, strings.TrimSpace(e.Dest)+"/"+strings.TrimSpace(e.Mask)+" 经 "+strings.TrimSpace(e.Gateway))
	}
	return strings.Join(out, "、")
}

// restoreDefault adds back a default route an earlier run removed, unless
// one is there already. Nothing is written while the table cannot be read.
func (x Executor) restoreDefault(sr *StepRun, run *Run) bool {
	e := sr.Step.Entry
	before, _, err := x.read(run)
	if err != nil {
		sr.State = StepFailed
		sr.Err = fmt.Errorf("恢复前读取路由表失败，未执行 %s：%v", sr.Step.Command, err)
		return false
	}
	if presentActive(before, DefaultDest, DefaultMask, e.Gateway, e.Interface) {
		sr.State = StepSkipped
		if sr.Step.Persistent && !presentPersistent(before, DefaultDest, DefaultMask, e.Gateway) {
			sr.Note = "活动默认路由已存在但永久表没有；Windows 不允许对已存在的路由再添加永久条目，请在路由表管理手动处理"
		} else {
			sr.Note = "默认路由已存在，保留"
		}
		return true
	}
	out, cerr := x.runner()(sr.Step.Command)
	run.logLine(sr.Step.Command, out)
	sr.Output = out
	if cerr != nil && !objectExists(out) {
		sr.State = StepFailed
		sr.Err = fmt.Errorf("%s 失败：%w", sr.Step.Command, cerr)
		return false
	}
	after, _, rerr := x.read(run)
	if rerr != nil {
		sr.State = StepUndetermined
		sr.Err = fmt.Errorf("%s 已执行但回读失败，状态未定：%v", sr.Step.Command, rerr)
		return false
	}
	if !presentActive(after, DefaultDest, DefaultMask, e.Gateway, e.Interface) {
		sr.State = StepFailed
		sr.Err = fmt.Errorf("%s 已执行但回读未找到默认路由", sr.Step.Command)
		return false
	}
	if sr.Step.Persistent && !presentPersistent(after, DefaultDest, DefaultMask, e.Gateway) {
		sr.State = StepFailed
		sr.Err = fmt.Errorf("%s 已执行，活动默认路由已恢复但永久表没有", sr.Step.Command)
		return false
	}
	sr.State = StepDone
	sr.Owned = true
	sr.Note = "已恢复并回读确认"
	return true
}

// DeleteEntry removes exactly one route e from the table. The table is read
// first: a route that is gone already is reported as such, and one that
// cannot be told apart from a twin (same destination, mask and gateway on
// another interface) while its interface index is unknown blocks the delete.
// The command names the interface whenever its index is known, and the table
// is read back to confirm e is gone; routes that vanished with it are
// reported and left alone.
func (x Executor) DeleteEntry(e RouteEntry) *Run {
	run := &Run{StartedAt: time.Now()}
	defer func() { run.FinishedAt = time.Now() }()
	before, _, err := x.read(run)
	if err != nil {
		run.Status = StatusReadFailed
		run.Err = fmt.Errorf("读取路由表失败：%w", err)
		return run
	}
	local := x.addresses()
	cmd, why := preciseDeleteCommand(e, IndexForInterface(local, e.Interface), before)
	sr := StepRun{Step: Step{Kind: StepRemoveAdded, Entry: e, Command: cmd, Persistent: e.Persistent}}
	run.Steps = []StepRun{sr}
	if !hasEntry(before, e) {
		run.Status = StatusNoChange
		run.Err = fmt.Errorf("目标路由 %s 已不存在，未执行任何命令", routeName(sr.Step))
		run.Steps[0].State = StepSkipped
		run.Steps[0].Note = "已不存在"
		return run
	}
	if why != "" {
		run.Status = StatusBlocked
		run.Err = errors.New(why)
		run.Steps[0].State = StepSkipped
		run.Steps[0].Note = why
		return run
	}
	out, cerr := x.runner()(cmd)
	run.logLine(cmd, out)
	s := &run.Steps[0]
	s.Output = out
	if cerr != nil && !routeNotFound(out) {
		s.State = StepFailed
		run.Status = StatusPartial
		run.Err = fmt.Errorf("%s 失败：%w", cmd, cerr)
		return run
	}
	after, _, rerr := x.read(run)
	if rerr != nil {
		s.State = StepUndetermined
		run.Status = StatusUndetermined
		run.Err = fmt.Errorf("%s 已执行但回读失败，状态未定：%v", cmd, rerr)
		return run
	}
	if hasEntry(after, e) || (e.Persistent && presentPersistent(after, e.Dest, e.Mask, e.Gateway)) {
		s.State = StepFailed
		run.Status = StatusPartial
		run.Err = fmt.Errorf("%s 已执行但回读仍存在该路由", cmd)
		return run
	}
	// A persistent entry and the active route it gives rise to are one route:
	// route.exe removes both, and only the rest counts as collateral.
	twin := func(o RouteEntry) bool {
		return e.Persistent && matchesRoute(o, e.Dest, e.Mask, e.Gateway, "")
	}
	for _, o := range before {
		if o.Persistent || sameEntry(o, e) || twin(o) || hasEntry(after, o) {
			continue
		}
		s.Lost = append(s.Lost, o)
	}
	s.State = StepDone
	s.Owned = true
	if len(s.Lost) > 0 {
		s.Note = "已删除；非目标路由 " + ifaceListRoute(s.Lost) + " 随之消失，未自动写回，请刷新路由表核对"
		run.Status = StatusPartial
		run.Err = fmt.Errorf("%s 删除影响了非目标路由 %s；未自动写回，请刷新路由表核对", cmd, ifaceListRoute(s.Lost))
		return run
	}
	if e.Persistent {
		s.Note = "已删除并回读确认（永久条目及其活动条目），其他路由未受影响"
	} else {
		s.Note = "已删除并回读确认，其他路由未受影响"
	}
	run.Status = StatusVerified
	return run
}

// preciseDeleteCommand is the command that removes e and only e, and why it
// cannot when it cannot.
func preciseDeleteCommand(e RouteEntry, index int, entries []RouteEntry) (cmd, why string) {
	if e.Persistent {
		cmd, err := DeleteCommand(e)
		if err != nil {
			return "", err.Error()
		}
		return cmd, ""
	}
	dest, mask, gw := strings.TrimSpace(e.Dest), strings.TrimSpace(e.Mask), strings.TrimSpace(e.Gateway)
	if ipv4(gw) == nil {
		// On-link: no gateway to name, so the delete is precise only when
		// the destination/mask is on one interface alone.
		n := 0
		for _, o := range entries {
			if !o.Persistent && strings.TrimSpace(o.Dest) == dest && strings.TrimSpace(o.Mask) == mask {
				n++
			}
		}
		if n > 1 {
			return "", fmt.Sprintf("路由 %s/%s 在 %d 个接口上都有（在链路上），无法唯一定位；请在路由表管理中核对", dest, mask, n)
		}
		return fmt.Sprintf("route delete %s mask %s", dest, mask), ""
	}
	if index > 0 {
		return fmt.Sprintf("route delete %s mask %s %s if %d", dest, mask, gw, index), ""
	}
	n := 0
	for _, o := range entries {
		if !o.Persistent && strings.TrimSpace(o.Dest) == dest && strings.TrimSpace(o.Mask) == mask && strings.TrimSpace(o.Gateway) == gw {
			n++
		}
	}
	if n > 1 {
		return "", fmt.Sprintf("路由 %s/%s 经 %s 在 %d 个接口上都有，而接口 %s 的索引未知，无法唯一定位；请刷新网卡信息后重试", dest, mask, gw, n, e.Interface)
	}
	return fmt.Sprintf("route delete %s mask %s %s", dest, mask, gw), ""
}
