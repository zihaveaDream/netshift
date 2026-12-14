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
	StatusNoChange    Status = iota // nothing to do: every route was in place and the default route is as asked
	StatusVerified                  // every step ran and was read back
	StatusCompensated               // a step failed and every change of this run was undone and read back
	StatusPartial                   // a step failed and some change was not undone: the table is not as it was
	StatusBlocked                   // conflicts, or the target could not be located: nothing ran
	StatusDrift                     // the table changed since the confirmed plan: nothing ran, confirm the new plan
	StatusReadFailed                // the table could not be read before the first command: nothing ran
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
	StepPending    StepState = iota // not reached
	StepDone                        // the command ran and the readback confirmed it
	StepSkipped                     // nothing to run, or the target was already as wanted
	StepFailed                      // the command failed, or the readback did not show it
	StepUndone                      // a later step failed and this step's change was undone and read back
	StepUndoFailed                  // the undo failed or could not be read back: the change may remain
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
	case StepUndone:
		return "已撤销"
	case StepUndoFailed:
		return "撤销失败"
	}
	return "未知"
}

// UndoAttempt is how one step was compensated.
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
	Output string // what the command printed
	Err    error  // why it failed
	Undo   *UndoAttempt
	Note   string // what the readback or the undo found
}

// Ran reports whether the step's command was issued.
func (s StepRun) Ran() bool {
	return s.State == StepDone || s.State == StepFailed || s.State == StepUndone || s.State == StepUndoFailed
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
	StartedAt  time.Time
	FinishedAt time.Time
}

// UndoRecord is what a run left changed, for 撤销上次分流.
type UndoRecord struct {
	Adapter           string
	IfIndex           int
	Persistent        bool         // the added routes were -p
	Added             []RouteEntry // active routes the run added
	RemovedDefault    *RouteEntry  // the default route the run removed
	DefaultPersistent bool         // the removed default route was also in the persistent table
	At                time.Time
}

// Empty reports whether there is nothing to undo.
func (r *UndoRecord) Empty() bool { return r == nil || (len(r.Added) == 0 && r.RemovedDefault == nil) }

// Record is what an undo would reverse, or nil when nothing is left.
func (r *Run) Record() *UndoRecord {
	if r == nil || !r.Status.Changed() {
		return nil
	}
	rec := &UndoRecord{Adapter: r.Plan.Adapter, IfIndex: r.Plan.IfIndex, Persistent: r.Plan.Persist, At: r.FinishedAt}
	for _, s := range r.Steps {
		if s.State != StepDone && s.State != StepUndoFailed {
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

// LeftNotes names the changes an undo could still reverse.
func (r *Run) LeftNotes() []string {
	var out []string
	for _, s := range r.Steps {
		switch {
		case s.State == StepUndoFailed:
			note := s.Step.Kind.String() + " " + routeName(s.Step) + " 未撤销"
			if s.Undo != nil && (s.Undo.Err != nil || s.Undo.Note != "") {
				if s.Undo.Err != nil {
					note += "（" + s.Undo.Err.Error() + "）"
				} else {
					note += "（" + s.Undo.Note + "）"
				}
			}
			out = append(out, note)
		case s.State == StepDone && (s.Step.Kind == StepAdd || s.Step.Kind == StepDeleteDefault):
			out = append(out, s.Step.Kind.String()+" "+routeName(s.Step)+" 已生效")
		}
	}
	return out
}

// Summary is the one-line outcome the status bar shows, with its ✓/✗/⚠.
func (r *Run) Summary() string {
	if r.Plan.Adapter == "" {
		return r.deleteSummary()
	}
	switch r.Status {
	case StatusNoChange:
		return "✓ 路由已符合计划，无需变更（" + strings.Join(r.skipNotes(), "；") + "）"
	case StatusVerified:
		return fmt.Sprintf("✓ 网卡 [%s] 已执行 %d 步并回读验证：%s", r.Plan.Adapter, len(r.Commands()), strings.Join(r.Commands(), "；"))
	case StatusCompensated:
		return fmt.Sprintf("✗ %v；已按相反顺序撤销本次全部变更并回读确认，路由表恢复原状", r.Err)
	case StatusPartial:
		return fmt.Sprintf("✗ %v；部分变更未能撤销：%s；可用「撤销上次分流」重试或到路由表管理核对", r.Err, strings.Join(r.LeftNotes(), "；"))
	case StatusBlocked:
		return "✗ 已停止，未执行任何命令：" + r.Err.Error()
	case StatusDrift:
		return "⚠ 路由表与预览时不一致，已按当前路由表重新生成计划，请核对后点击「确认执行」"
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
	case StatusPartial:
		return "✗ " + r.Err.Error()
	case StatusReadFailed:
		return "✗ " + r.Err.Error()
	}
	return ""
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
// including a check that no other route went with it. The first failure stops
// the run and undoes every change of this run in reverse order, reading each
// undo back; an undo that fails leaves the run StatusPartial with what is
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
			if !x.removeDefault(sr, run, x.addresses()) {
				failed = i
			}
		}
		if failed >= 0 {
			break
		}
	}
	if failed < 0 {
		run.Status = StatusVerified
		return run
	}
	run.Err = run.Steps[failed].Err
	if x.compensate(run, failed) {
		run.Status = StatusCompensated
	} else {
		run.Status = StatusPartial
	}
	return run
}

// add runs one route add and reads the table back for it.
func (x Executor) add(sr *StepRun, run *Run) bool {
	st := sr.Step
	p := run.Plan
	out, err := x.runner()(st.Command)
	run.logLine(st.Command, out)
	sr.Output = out
	if err != nil && !objectExists(out) {
		sr.State = StepFailed
		sr.Err = fmt.Errorf("%s 失败：%w", st.Command, err)
		return false
	}
	if err != nil {
		sr.Note = "命令报告对象已存在；"
	}
	after, _, rerr := x.read(run)
	if rerr != nil {
		sr.State = StepFailed
		sr.Err = fmt.Errorf("%s 已执行但回读失败：%v", st.Command, rerr)
		return false
	}
	if !presentActive(after, st.Target.Net, st.Target.Mask, p.Gateway, p.InterfaceIP) {
		sr.State = StepFailed
		sr.Err = fmt.Errorf("%s 已执行但回读未找到新路由", st.Command)
		return false
	}
	if st.Persistent && !presentPersistent(after, st.Target.Net, st.Target.Mask, p.Gateway) {
		sr.State = StepFailed
		sr.Err = fmt.Errorf("%s 已执行但永久表未找到新路由", st.Command)
		return false
	}
	sr.State = StepDone
	sr.Note += "回读确认"
	return true
}

// removeDefault runs the default route delete, reads the table back for it,
// and checks that no other route went with it; one that did is added back
// when its interface is known, and read back too.
func (x Executor) removeDefault(sr *StepRun, run *Run, local []LocalAddress) bool {
	st := sr.Step
	before := run.last // the table as of the latest read, after the last add
	out, err := x.runner()(st.Command)
	run.logLine(st.Command, out)
	sr.Output = out
	if err != nil && !routeNotFound(out) {
		sr.State = StepFailed
		sr.Err = fmt.Errorf("%s 失败：%w", st.Command, err)
		return false
	}
	if err != nil {
		sr.Note = "命令报告路由找不到；"
	}
	after, _, rerr := x.read(run)
	if rerr != nil {
		sr.State = StepFailed
		sr.Err = fmt.Errorf("%s 已执行但回读失败：%v", st.Command, rerr)
		return false
	}
	if presentActive(after, st.Entry.Dest, st.Entry.Mask, st.Entry.Gateway, st.Entry.Interface) {
		sr.State = StepFailed
		sr.Err = fmt.Errorf("%s 已执行但回读仍存在该默认路由", st.Command)
		return false
	}
	var lost, unrestorable []RouteEntry
	for _, e := range before {
		if e.Persistent || sameEntry(e, st.Entry) || hasEntry(after, e) {
			continue
		}
		idx := IndexForInterface(local, e.Interface)
		if idx == 0 {
			unrestorable = append(unrestorable, e)
			continue
		}
		cmd := restoreRouteCommand(e, idx)
		rout, rerr := x.runner()(cmd)
		run.logLine(cmd, rout)
		if rerr != nil {
			unrestorable = append(unrestorable, e)
			continue
		}
		lost = append(lost, e)
	}
	if len(lost) > 0 || len(unrestorable) > 0 {
		names := ifaceListRoute(append(append([]RouteEntry(nil), lost...), unrestorable...))
		if len(unrestorable) > 0 {
			sr.State = StepFailed
			sr.Err = fmt.Errorf("%s 删除影响了非目标路由 %s，且无法恢复（接口索引未知或恢复命令失败）；请在路由表管理核对", st.Command, names)
			return false
		}
		after2, _, rerr2 := x.read(run)
		if rerr2 != nil {
			sr.State = StepFailed
			sr.Err = fmt.Errorf("%s 已执行，恢复非目标路由 %s 后回读失败：%v", st.Command, names, rerr2)
			return false
		}
		for _, e := range lost {
			if !hasEntry(after2, e) {
				sr.State = StepFailed
				sr.Err = fmt.Errorf("%s 删除影响了非目标路由 %s/%s 经 %s，恢复后回读仍缺失", st.Command, e.Dest, e.Mask, e.Gateway)
				return false
			}
		}
		sr.Note += fmt.Sprintf("删除带走了非目标路由 %s，已重新添加并回读确认；", names)
	}
	sr.State = StepDone
	sr.Note += "回读确认"
	return true
}

// compensate undoes every step up to and including failed, in reverse
// order, reading each undo back. It reports whether the table is back to
// what it was, as far as this run changed it.
func (x Executor) compensate(run *Run, failed int) bool {
	all := true
	for i := failed; i >= 0; i-- {
		sr := &run.Steps[i]
		if !sr.Ran() {
			continue
		}
		if !x.undoStep(sr, run) {
			all = false
		}
	}
	return all
}

// undoStep reverses one step that ran: a route that was added is deleted,
// a default route that was removed is added back. External changes are kept:
// a route someone else changed is not deleted, a default route someone else
// added is not duplicated.
func (x Executor) undoStep(sr *StepRun, run *Run) bool {
	p := run.Plan
	st := sr.Step
	var cmd string
	switch st.Kind {
	case StepAdd:
		cmd = deleteRouteCommand(st.Target.Net, st.Target.Mask, p.Gateway, p.IfIndex, st.Persistent)
	case StepDeleteDefault:
		cmd = restoreDefaultCommand(st.Entry, p.IfIndex, st.Persistent)
	default:
		return true
	}
	before, _, berr := x.read(run)
	if berr == nil {
		switch st.Kind {
		case StepAdd:
			if !presentActive(before, st.Target.Net, st.Target.Mask, p.Gateway, p.InterfaceIP) &&
				!presentPersistent(before, st.Target.Net, st.Target.Mask, p.Gateway) {
				// Not the route this run added: either it never took, or
				// someone removed or changed it. Either way, nothing to undo.
				sr.Undo = &UndoAttempt{Verified: true, Note: routeStillThere(before, st.Target.Net, st.Target.Mask)}
				if sr.State == StepDone {
					sr.State = StepUndone
				}
				return true
			}
		case StepDeleteDefault:
			if presentActive(before, DefaultDest, DefaultMask, st.Entry.Gateway, st.Entry.Interface) {
				sr.State = StepUndone
				sr.Undo = &UndoAttempt{Verified: true, Note: "默认路由已存在（外部添加），保留"}
				return true
			}
		}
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
		if presentActive(after, st.Target.Net, st.Target.Mask, p.Gateway, p.InterfaceIP) || presentPersistent(after, st.Target.Net, st.Target.Mask, p.Gateway) {
			sr.State = StepUndoFailed
			ua.Note = "撤销后路由仍在"
			return false
		}
		ua.Note = "已删除并回读确认"
	case StepDeleteDefault:
		if !presentActive(after, DefaultDest, DefaultMask, st.Entry.Gateway, st.Entry.Interface) {
			sr.State = StepUndoFailed
			ua.Note = "撤销后默认路由仍不存在"
			return false
		}
		if presentPersistent(after, DefaultDest, DefaultMask, st.Entry.Gateway) != st.Persistent {
			// The active route is back, which is what matters now; the
			// persistent table is not as it was.
			ua.Note = "默认路由已恢复并回读确认；永久表与原来不同"
		} else {
			ua.Note = "已恢复并回读确认"
		}
	}
	ua.Verified = true
	sr.State = StepUndone
	return true
}

// Undo reverses rec: the routes an earlier run added are deleted, in reverse
// order, only while they still match what was added, and the default route it
// removed is added back unless one is there already. Every step is read back.
func (x Executor) Undo(rec UndoRecord) *Run {
	run := &Run{Plan: Plan{Adapter: rec.Adapter, IfIndex: rec.IfIndex, Persist: rec.Persistent}, StartedAt: time.Now()}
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
	_, _, err := x.read(run)
	if err != nil {
		run.Status = StatusReadFailed
		run.Err = fmt.Errorf("读取路由表失败：%w", err)
		return run
	}
	failed := false
	for i := range run.Steps {
		sr := &run.Steps[i]
		switch sr.Step.Kind {
		case StepRemoveAdded:
			if !x.removeAdded(sr, run) {
				failed = true
			}
		case StepRestoreDefault:
			if !x.restoreDefault(sr, run) {
				failed = true
			}
		}
		if failed {
			break
		}
	}
	switch {
	case failed:
		run.Status = StatusPartial
		run.Err = fmt.Errorf("撤销中断：%v", lastErr(run.Steps))
	case run.doneCount() == 0:
		run.Status = StatusNoChange
	default:
		run.Status = StatusVerified
	}
	return run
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

// routeStillThere says, for a destination whose planned route is not in the
// table, whether some other route to it is (changed externally, kept) or
// none is (gone already).
func routeStillThere(entries []RouteEntry, dest, mask string) string {
	if presentActive(entries, dest, mask, "", "") || presentPersistent(entries, dest, mask, "") {
		return "该网段的路由已被外部改为其他下一跳或接口，保留"
	}
	return "未生效或已不存在，无需撤销"
}

// removeAdded deletes one route an earlier run added, when it is still that
// route.
func (x Executor) removeAdded(sr *StepRun, run *Run) bool {
	e := sr.Step.Entry
	before, _, err := x.read(run)
	if err == nil && !presentActive(before, e.Dest, e.Mask, e.Gateway, e.Interface) {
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
		sr.State = StepFailed
		sr.Err = fmt.Errorf("%s 已执行但回读失败：%v", sr.Step.Command, rerr)
		return false
	}
	if presentActive(after, e.Dest, e.Mask, e.Gateway, e.Interface) || presentPersistent(after, e.Dest, e.Mask, e.Gateway) {
		sr.State = StepFailed
		sr.Err = fmt.Errorf("%s 已执行但回读仍存在该路由", sr.Step.Command)
		return false
	}
	if err == nil {
		var lost []RouteEntry
		for _, o := range before {
			if o.Persistent || sameEntry(o, e) || hasEntry(after, o) {
				continue
			}
			lost = append(lost, o)
		}
		if len(lost) > 0 {
			sr.Note = "删除带走了非目标路由 " + ifaceListRoute(lost) + "，请在路由表管理核对；"
		}
	}
	sr.State = StepDone
	sr.Note += "已删除并回读确认"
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
// one is there already.
func (x Executor) restoreDefault(sr *StepRun, run *Run) bool {
	e := sr.Step.Entry
	before, _, err := x.read(run)
	if err == nil && presentActive(before, DefaultDest, DefaultMask, e.Gateway, e.Interface) {
		sr.State = StepSkipped
		sr.Note = "默认路由已存在，保留"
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
		sr.State = StepFailed
		sr.Err = fmt.Errorf("%s 已执行但回读失败：%v", sr.Step.Command, rerr)
		return false
	}
	if !presentActive(after, DefaultDest, DefaultMask, e.Gateway, e.Interface) {
		sr.State = StepFailed
		sr.Err = fmt.Errorf("%s 已执行但回读未找到默认路由", sr.Step.Command)
		return false
	}
	sr.State = StepDone
	sr.Note = "已恢复并回读确认"
	return true
}

// DeleteEntry removes exactly one route e from the table. The table is read
// first: a route that is gone already is reported as such, and one that
// cannot be told apart from a twin (same destination, mask and gateway on
// another interface) while its interface index is unknown blocks the delete.
// The command names the interface whenever its index is known, and the table
// is read back to confirm e is gone and nothing else went with it; a route
// that did go with it is added back when its interface is known.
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
		s.State = StepFailed
		run.Status = StatusPartial
		run.Err = fmt.Errorf("%s 已执行但回读失败：%v", cmd, rerr)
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
	var lost []RouteEntry
	for _, o := range before {
		if o.Persistent || sameEntry(o, e) || twin(o) || hasEntry(after, o) {
			continue
		}
		lost = append(lost, o)
	}
	for _, o := range lost {
		idx := IndexForInterface(local, o.Interface)
		if idx == 0 {
			continue
		}
		rc := restoreRouteCommand(o, idx)
		rout, _ := x.runner()(rc)
		run.logLine(rc, rout)
	}
	s.State = StepDone
	if len(lost) > 0 {
		run.Status = StatusPartial
		run.Err = fmt.Errorf("%s 删除影响了非目标路由 %s；已尝试重新添加，请刷新路由表核对", cmd, ifaceListRoute(lost))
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
