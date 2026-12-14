package routing

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// fakeSystem is a stand-in for the Windows routing table: it renders itself
// the way `route print -4` does, parses the `route add` / `route delete`
// commands the way route.exe does (a delete without "if" takes every
// matching route, with "if" only the interface's), and answers with the
// messages Windows prints. Commands and reads are recorded; a command or a
// read can be made to fail.
type fakeSystem struct {
	active     []RouteEntry
	persistent []RouteEntry
	local      []LocalAddress

	commands  []string         // every command run, in order
	failOnce  map[string]error // a command that fails once with this error
	readErrAt map[int]error    // the nth read (1-based) fails with this error
	beforeCmd func(cmd string) // called before a command is carried out, to change the table behind the run's back
	afterCmd  func(cmd string) // called after a command ran, to change the table behind the run's back
	// skipPersistent makes `route add … -p` leave the persistent table
	// alone, the way a registry write that fails would; keepPersistentOnDelete
	// makes `route delete` leave it alone too.
	skipPersistent         bool
	keepPersistentOnDelete bool
	reads                  int
}

func newFakeSystem() *fakeSystem {
	return &fakeSystem{failOnce: map[string]error{}, readErrAt: map[int]error{}}
}

// twoNicSystem is a machine with two adapters on one network, both with a
// default route through the same gateway: the situation a plain
// `route delete 0.0.0.0 192.168.1.1` gets wrong.
func twoNicSystem() *fakeSystem {
	f := newFakeSystem()
	f.local = []LocalAddress{
		{IP: "192.168.1.10", Mask: "255.255.255.0", IfIndex: 12, Adapter: "以太网"},
		{IP: "192.168.1.11", Mask: "255.255.255.0", IfIndex: 15, Adapter: "WLAN"},
	}
	f.active = []RouteEntry{
		{Dest: "0.0.0.0", Mask: "0.0.0.0", Gateway: "192.168.1.1", Interface: "192.168.1.10", Metric: "25"},
		{Dest: "0.0.0.0", Mask: "0.0.0.0", Gateway: "192.168.1.1", Interface: "192.168.1.11", Metric: "50"},
		{Dest: "127.0.0.0", Mask: "255.0.0.0", Gateway: "在链路上", Interface: "127.0.0.1", Metric: "331"},
		{Dest: "192.168.1.0", Mask: "255.255.255.0", Gateway: "在链路上", Interface: "192.168.1.10", Metric: "281"},
		{Dest: "192.168.1.0", Mask: "255.255.255.0", Gateway: "在链路上", Interface: "192.168.1.11", Metric: "281"},
		{Dest: "224.0.0.0", Mask: "240.0.0.0", Gateway: "在链路上", Interface: "192.168.1.10", Metric: "281"},
		{Dest: "255.255.255.255", Mask: "255.255.255.255", Gateway: "在链路上", Interface: "192.168.1.10", Metric: "281"},
	}
	return f
}

func twoNicPlan() Plan {
	return Plan{
		Adapter:     "以太网",
		IfIndex:     12,
		InterfaceIP: "192.168.1.10",
		Targets: []Target{
			{Net: "10.0.0.0", Mask: "255.0.0.0"},
			{Net: "172.16.0.0", Mask: "255.240.0.0"},
		},
		Gateway: "192.168.1.1",
	}
}

func (f *fakeSystem) executor() Executor {
	return Executor{Run: f.run, ReadTable: f.table, Local: func() []LocalAddress { return f.local }}
}

// confirmed is the fingerprint of the plan assessed against the table as it
// is now: what the screen would have shown.
func (f *fakeSystem) confirmed(t *testing.T, p Plan) string {
	t.Helper()
	asm := Assess(p, f.snapshot(), f.local)
	if err := asm.Blocking(); err != nil {
		t.Fatalf("plan is blocked before the run: %v", err)
	}
	return asm.Fingerprint()
}

func (f *fakeSystem) snapshot() []RouteEntry {
	text := &strings.Builder{}
	f.render(text)
	return ParseTable(text.String())
}

func (f *fakeSystem) render(b *strings.Builder) {
	fmt.Fprintln(b, "===========================================================================")
	fmt.Fprintln(b, "Interface List")
	fmt.Fprintln(b, "12.........以太网")
	fmt.Fprintln(b, "15.........WLAN")
	fmt.Fprintln(b, "===========================================================================")
	fmt.Fprintln(b, "\n活动路由:")
	fmt.Fprintln(b, "网络目标        网络掩码          网关       接口   跃点数")
	for _, e := range f.active {
		fmt.Fprintf(b, "%16s%16s%16s%16s%8s\n", e.Dest, e.Mask, e.Gateway, e.Interface, e.Metric)
	}
	fmt.Fprintln(b, "永久路由:")
	fmt.Fprintln(b, "  网络地址          网络掩码  网关地址  跃点数")
	for _, e := range f.persistent {
		fmt.Fprintf(b, "%16s%16s%16s%8s\n", e.Dest, e.Mask, e.Gateway, e.Metric)
	}
}

func (f *fakeSystem) table() (string, error) {
	f.reads++
	if err, ok := f.readErrAt[f.reads]; ok {
		return "", err
	}
	b := &strings.Builder{}
	f.render(b)
	return b.String(), nil
}

// routeCmd is a parsed `route add|delete` line.
type routeCmd struct {
	op             string
	dest, mask, gw string
	ifIndex        int
	metric         string
	persist        bool
}

func parseRouteCmd(cmd string) (routeCmd, bool) {
	f := strings.Fields(cmd)
	if len(f) < 3 || f[0] != "route" || (f[1] != "add" && f[1] != "delete") {
		return routeCmd{}, false
	}
	c := routeCmd{op: f[1], dest: f[2], mask: "255.255.255.255", metric: "1"}
	rest := f[3:]
	if len(rest) >= 2 && strings.EqualFold(rest[0], "mask") {
		c.mask = rest[1]
		rest = rest[2:]
	}
	if len(rest) > 0 && rest[0] != "if" && rest[0] != "metric" && rest[0] != "-p" {
		c.gw = rest[0]
		rest = rest[1:]
	}
	for len(rest) > 0 {
		switch rest[0] {
		case "if":
			if len(rest) < 2 {
				return routeCmd{}, false
			}
			fmt.Sscanf(rest[1], "%d", &c.ifIndex)
			rest = rest[2:]
		case "metric":
			if len(rest) < 2 {
				return routeCmd{}, false
			}
			c.metric = rest[1]
			rest = rest[2:]
		case "-p":
			c.persist = true
			rest = rest[1:]
		default:
			return routeCmd{}, false
		}
	}
	return c, true
}

// ifaceIP is the interface a command acts on: the one named by its index,
// else the first local address whose network holds the gateway.
func (f *fakeSystem) ifaceIP(c routeCmd) string {
	if c.ifIndex > 0 {
		for _, la := range f.local {
			if la.IfIndex == c.ifIndex {
				return la.IP
			}
		}
		return ""
	}
	for _, la := range f.local {
		if sameNetwork(la.IP, la.Mask, c.gw, la.Mask) && networkOf(la.IP, la.Mask).Equal(networkOf(c.gw, la.Mask)) {
			return la.IP
		}
	}
	return ""
}

func (f *fakeSystem) run(cmd string) (string, error) {
	f.commands = append(f.commands, cmd)
	c, ok := parseRouteCmd(cmd)
	if !ok {
		return "命令语法不正确", errors.New("exit status 1")
	}
	if f.beforeCmd != nil {
		f.beforeCmd(cmd)
	}
	if err, ok := f.failOnce[cmd]; ok {
		delete(f.failOnce, cmd)
		return err.Error(), err
	}
	iface := f.ifaceIP(c)
	if c.op == "add" {
		for _, e := range append(f.snapshot(), f.persistent...) {
			if e.Dest == c.dest && e.Mask == c.mask && e.Gateway == c.gw && (e.Persistent || e.Interface == iface) {
				return "对象已存在。", errors.New("exit status 1")
			}
		}
		f.active = append(f.active, RouteEntry{Dest: c.dest, Mask: c.mask, Gateway: c.gw, Interface: iface, Metric: c.metric})
		if c.persist && !f.skipPersistent {
			f.persistent = append(f.persistent, RouteEntry{Dest: c.dest, Mask: c.mask, Gateway: c.gw, Metric: c.metric, Persistent: true})
		}
		if f.afterCmd != nil {
			f.afterCmd(cmd)
		}
		return "", nil
	}
	n := 0
	keep := f.active[:0]
	for _, e := range f.active {
		if e.Dest == c.dest && e.Mask == c.mask && (c.gw == "" || e.Gateway == c.gw) && (c.ifIndex == 0 || e.Interface == iface) {
			n++
			continue
		}
		keep = append(keep, e)
	}
	f.active = keep
	if !f.keepPersistentOnDelete {
		keepP := f.persistent[:0]
		for _, e := range f.persistent {
			if e.Dest == c.dest && e.Mask == c.mask && (c.gw == "" || e.Gateway == c.gw) {
				n++
				continue
			}
			keepP = append(keepP, e)
		}
		f.persistent = keepP
	}
	if n == 0 {
		return "路由找不到。", errors.New("exit status 1")
	}
	if f.afterCmd != nil {
		f.afterCmd(cmd)
	}
	return "", nil
}

func hasActive(entries []RouteEntry, dest, mask, gw, iface string) bool {
	return presentActive(entries, dest, mask, gw, iface)
}

func errOnce(msg string) error { return errors.New(msg) }

// TestLegacyDeleteCommandRemovesOtherAdapterDefaultRoute is the problem this
// batch fixes: the plan's own delete command names no interface, so with two
// adapters through one gateway it takes both default routes, and WLAN loses
// its internet access.
func TestLegacyDeleteCommandRemovesOtherAdapterDefaultRoute(t *testing.T) {
	f := twoNicSystem()
	p := twoNicPlan()
	cmds, err := p.Commands()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.run(cmds[0]); err != nil {
		t.Fatal(err)
	}
	if hasActive(f.active, "0.0.0.0", "0.0.0.0", "192.168.1.1", "192.168.1.10") {
		t.Error("the target default route survived")
	}
	if hasActive(f.active, "0.0.0.0", "0.0.0.0", "192.168.1.1", "192.168.1.11") {
		t.Error("precondition: WLAN's default route should be gone after the plain delete")
	} else {
		t.Log("plain `route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1` removed WLAN's default route as well")
	}
}

// TestAssessTwoAdaptersSameNextHop checks the plan against a table where
// another adapter has a default route through the same gateway: the delete
// names the interface, the other route is listed as kept, nothing conflicts.
func TestAssessTwoAdaptersSameNextHop(t *testing.T) {
	f := twoNicSystem()
	asm := Assess(twoNicPlan(), f.snapshot(), f.local)
	if asm.Blocking() != nil {
		t.Fatalf("blocked: %v", asm.Blocking())
	}
	if len(asm.Steps) != 3 {
		t.Fatalf("steps = %+v", asm.Steps)
	}
	want := []string{"route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12", "route add 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12",
		"route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1 if 12"}
	if got := strings.Join(asm.Commands(), "\n"); got != strings.Join(want, "\n") {
		t.Errorf("commands = %s", got)
	}
	del := asm.Steps[2]
	if del.Kind != StepDeleteDefault || del.Entry.Interface != "192.168.1.10" || del.Entry.Metric != "25" {
		t.Errorf("delete step = %+v", del)
	}
	if len(del.Others) != 1 || del.Others[0].Interface != "192.168.1.11" {
		t.Errorf("others = %+v", del.Others)
	}
	if !strings.Contains(del.Note, "192.168.1.11") || !strings.Contains(del.Note, "不受影响") {
		t.Errorf("note = %q", del.Note)
	}
	// Keeping the default route turns the delete into a keep step that names it.
	p := twoNicPlan()
	p.KeepDefault = true
	asm = Assess(p, f.snapshot(), f.local)
	if last := asm.Steps[2]; last.Kind != StepKeepDefault || len(asm.Commands()) != 2 || !strings.Contains(last.Note, "跃点 25") {
		t.Errorf("keep step = %+v, commands %v", last, asm.Commands())
	}
	// Without the interface index the twin makes the delete impossible to aim.
	p = twoNicPlan()
	p.IfIndex = 0
	asm = Assess(p, f.snapshot(), f.local)
	if asm.Blocking() == nil || !strings.Contains(asm.Blocking().Error(), "接口索引") {
		t.Errorf("no index with a twin default should block: %v", asm.Blocking())
	}
	// With one default route alone the plain delete is precise enough.
	p = twoNicPlan()
	p.IfIndex = 0
	single := twoNicSystem()
	single.active = []RouteEntry{single.active[0]}
	asm = Assess(p, single.snapshot(), single.local)
	if asm.Blocking() != nil || asm.Commands()[2] != "route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1" {
		t.Errorf("single default without index: %v, %v", asm.Blocking(), asm.Commands())
	}
}

// TestAssessSecondaryAddressIsDirect: a target equal to the network of one
// of the adapter's additional addresses is direct, which the single-address
// IsDirect cannot see.
func TestAssessSecondaryAddressIsDirect(t *testing.T) {
	f := twoNicSystem()
	f.local = append(f.local, LocalAddress{IP: "10.20.30.40", Mask: "255.255.0.0", IfIndex: 12, Adapter: "以太网"})
	if IsDirect("192.168.1.10", "255.255.255.0", "10.20.0.0", "255.255.0.0") {
		t.Fatal("precondition: IsDirect only knows the first address")
	}
	p := twoNicPlan()
	p.Targets = []Target{{Net: "10.20.0.0", Mask: "255.255.0.0"}, {Net: "10.0.0.0", Mask: "255.0.0.0"}}
	asm := Assess(p, f.snapshot(), f.local)
	if asm.Steps[0].Kind != StepDirect || !strings.Contains(asm.Steps[0].Note, "10.20.30.40") {
		t.Errorf("secondary network = %+v", asm.Steps[0])
	}
	if len(asm.Commands()) != 2 {
		t.Errorf("commands = %v", asm.Commands())
	}
	if !IsDirectOn([]string{"192.168.1.10", "10.20.30.40"}, []string{"255.255.255.0", "255.255.0.0"}, "10.20.0.0", "255.255.0.0") {
		t.Error("IsDirectOn should see the secondary address")
	}
	// The other adapter's network is direct too, with a note naming it.
	p.Targets = []Target{{Net: "192.168.1.0", Mask: "255.255.255.0"}}
	asm = Assess(p, f.snapshot(), f.local)
	if asm.Steps[0].Kind != StepDirect || !strings.Contains(asm.Steps[0].Note, "以太网") {
		t.Errorf("own network = %+v", asm.Steps[0])
	}
	// Without local addresses the plan's own flag decides.
	asm = Assess(Plan{Adapter: "以太网", IfIndex: 12, InterfaceIP: "192.168.1.10", Targets: []Target{{Net: "192.168.1.0", Mask: "255.255.255.0", Direct: true}}, Gateway: "192.168.1.1"},
		f.snapshot(), nil)
	if asm.Steps[0].Kind != StepDirect {
		t.Errorf("plan flag = %+v", asm.Steps[0])
	}
}

// TestAssessTargetInsideConnectedNetworkConflicts: a destination that is a
// subnet of a connected network would redirect traffic through the gateway.
func TestAssessTargetInsideConnectedNetworkConflicts(t *testing.T) {
	f := newFakeSystem()
	f.local = []LocalAddress{{IP: "192.168.1.10", Mask: "255.255.0.0", IfIndex: 12, Adapter: "以太网"}}
	p := twoNicPlan()
	p.Targets = []Target{{Net: "192.168.1.0", Mask: "255.255.255.0"}}
	asm := Assess(p, f.snapshot(), f.local)
	if asm.Blocking() == nil || !strings.Contains(asm.Blocking().Error(), "直连网络 192.168.0.0/255.255.0.0 之内") {
		t.Errorf("conflict = %v", asm.Blocking())
	}
	// The parent network through the gateway is fine: the connected route is
	// the more specific one.
	p.Targets = []Target{{Net: "192.0.0.0", Mask: "255.0.0.0"}}
	if asm = Assess(p, f.snapshot(), f.local); asm.Blocking() != nil || asm.Steps[0].Kind != StepAdd {
		t.Errorf("parent network: %v %+v", asm.Blocking(), asm.Steps[0])
	}
}

// TestAssessExistingAndConflictingRoutes tells a route already in place
// from one that goes another way.
func TestAssessExistingAndConflictingRoutes(t *testing.T) {
	f := twoNicSystem()
	p := twoNicPlan()
	p.Targets = []Target{{Net: "10.0.0.0", Mask: "255.0.0.0"}}
	// A route through the planned gateway on this adapter: exists, skipped.
	f.active = append(f.active, RouteEntry{Dest: "10.0.0.0", Mask: "255.0.0.0", Gateway: "192.168.1.1", Interface: "192.168.1.10", Metric: "1"})
	asm := Assess(p, f.snapshot(), f.local)
	if asm.Blocking() != nil || asm.Steps[0].Kind != StepExists || len(asm.Commands()) != 1 {
		t.Fatalf("exists: %v %+v", asm.Blocking(), asm.Steps[0])
	}
	// Asking for a persistent copy while only the active one is there: still
	// skipped, with the reason.
	p.Persist = true
	asm = Assess(p, f.snapshot(), f.local)
	if asm.Steps[0].Kind != StepExists || !strings.Contains(asm.Steps[0].Note, "永久表没有") {
		t.Errorf("persistent over active = %+v", asm.Steps[0])
	}
	p.Persist = false
	// The same network through another gateway, or the same gateway on the
	// other adapter: a conflict, nothing runs.
	f.active[len(f.active)-1].Gateway = "192.168.1.254"
	asm = Assess(p, f.snapshot(), f.local)
	if asm.Blocking() == nil || !strings.Contains(asm.Blocking().Error(), "经 192.168.1.254") {
		t.Errorf("other gateway = %v", asm.Blocking())
	}
	f.active[len(f.active)-1].Gateway, f.active[len(f.active)-1].Interface = "192.168.1.1", "192.168.1.11"
	asm = Assess(p, f.snapshot(), f.local)
	if asm.Blocking() == nil || !strings.Contains(asm.Blocking().Error(), "接口 192.168.1.11") {
		t.Errorf("other interface = %v", asm.Blocking())
	}
	// A persistent copy alone: exists, waiting for the interface.
	f.active = f.active[:len(f.active)-1]
	f.persistent = []RouteEntry{{Dest: "10.0.0.0", Mask: "255.0.0.0", Gateway: "192.168.1.1", Metric: "1", Persistent: true}}
	asm = Assess(p, f.snapshot(), f.local)
	if asm.Steps[0].Kind != StepExists || !strings.Contains(asm.Steps[0].Note, "永久条目已存在") {
		t.Errorf("persistent alone = %+v", asm.Steps[0])
	}
}

// TestInterfaceIP picks the address the gateway is reached through.
func TestInterfaceIP(t *testing.T) {
	ips := []string{"10.20.30.40", "192.168.1.10"}
	masks := []string{"255.255.0.0", "255.255.255.0"}
	if got := InterfaceIP("192.168.1.1", ips, masks); got != "192.168.1.10" {
		t.Errorf("InterfaceIP = %s, want the address on the gateway's network", got)
	}
	if got := InterfaceIP("10.20.99.1", ips, masks); got != "10.20.30.40" {
		t.Errorf("InterfaceIP = %s", got)
	}
	if got := InterfaceIP("8.8.8.8", ips, masks); got != "10.20.30.40" {
		t.Errorf("no network holds the gateway: %s, want the first address", got)
	}
	if got := InterfaceIP("8.8.8.8", nil, nil); got != "" {
		t.Errorf("no addresses: %q", got)
	}
}

// TestExecuteTwoAdaptersKeepsOtherDefaultRoute runs the plan: two adds, each
// read back, then the delete by interface, read back, with WLAN's default
// route still there.
func TestExecuteTwoAdaptersKeepsOtherDefaultRoute(t *testing.T) {
	f := twoNicSystem()
	p := twoNicPlan()
	run := f.executor().Execute(p, f.confirmed(t, p))
	if run.Status != StatusVerified || run.Err != nil {
		t.Fatalf("status %v, err %v, steps %+v", run.Status, run.Err, run.Steps)
	}
	want := []string{"route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12", "route add 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12",
		"route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1 if 12"}
	if strings.Join(f.commands, "\n") != strings.Join(want, "\n") {
		t.Errorf("commands = %v", f.commands)
	}
	if f.reads != 4 {
		t.Errorf("reads = %d, want one before and one after each step", f.reads)
	}
	if hasActive(f.active, "0.0.0.0", "0.0.0.0", "192.168.1.1", "192.168.1.10") {
		t.Error("the target default route is still there")
	}
	if !hasActive(f.active, "0.0.0.0", "0.0.0.0", "192.168.1.1", "192.168.1.11") {
		t.Error("WLAN's default route was removed")
	}
	for _, s := range run.Steps {
		if s.State != StepDone || !strings.Contains(s.Note, "回读确认") {
			t.Errorf("step %+v = %v %q", s.Step.Kind, s.State, s.Note)
		}
	}
	rec := run.Record()
	if rec == nil || len(rec.Added) != 2 || rec.RemovedDefault == nil || rec.RemovedDefault.Metric != "25" || rec.IfIndex != 12 {
		t.Errorf("record = %+v", rec)
	}
	if !strings.HasPrefix(run.Summary(), "✓ 网卡 [以太网] 已执行 3 步并回读验证") {
		t.Errorf("summary = %q", run.Summary())
	}
	if len(run.Log) == 0 || !strings.Contains(run.Table, "172.16.0.0") {
		t.Errorf("log %v, table %q", run.Log, run.Table)
	}
}

// TestExecuteWithoutIndexAndTwinDefaultIsBlocked: unable to aim the delete,
// the run stops before any command.
func TestExecuteWithoutIndexAndTwinDefaultIsBlocked(t *testing.T) {
	f := twoNicSystem()
	p := twoNicPlan()
	p.IfIndex = 0
	run := f.executor().Execute(p, "whatever")
	if run.Status != StatusBlocked || len(f.commands) != 0 || f.reads != 1 {
		t.Errorf("status %v, commands %v, reads %d", run.Status, f.commands, f.reads)
	}
	if run.Err == nil || !strings.Contains(run.Err.Error(), "接口索引") || !strings.Contains(run.Summary(), "未执行任何命令") {
		t.Errorf("err %v, summary %q", run.Err, run.Summary())
	}
}

// TestExecuteDriftRequiresConfirmation: the table changed since the plan was
// confirmed, so nothing runs and the fresh assessment comes back.
func TestExecuteDriftRequiresConfirmation(t *testing.T) {
	f := twoNicSystem()
	p := twoNicPlan()
	old := f.confirmed(t, p)
	// Someone adds 10.0.0.0/8 by hand in the meantime.
	f.active = append(f.active, RouteEntry{Dest: "10.0.0.0", Mask: "255.0.0.0", Gateway: "192.168.1.1", Interface: "192.168.1.10", Metric: "1"})
	run := f.executor().Execute(p, old)
	if run.Status != StatusDrift || !errors.Is(run.Err, ErrDrift) || len(f.commands) != 0 {
		t.Fatalf("status %v, err %v, commands %v", run.Status, run.Err, f.commands)
	}
	if len(run.Assessment.Steps) != 3 || run.Assessment.Steps[0].Kind != StepExists || run.Assessment.Steps[1].Kind != StepAdd {
		t.Errorf("fresh assessment = %+v", run.Assessment.Steps)
	}
	if !strings.Contains(run.Summary(), "确认执行") {
		t.Errorf("summary = %q", run.Summary())
	}
	// Confirming the fresh plan runs it: one add and the delete.
	run = f.executor().Execute(p, run.Assessment.Fingerprint())
	if run.Status != StatusVerified || strings.Join(f.commands, ";") != "route add 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12;route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1 if 12" {
		t.Errorf("status %v, commands %v", run.Status, f.commands)
	}
	// The adapter losing its default route in between changes the plan too.
	g := twoNicSystem()
	g.active = g.active[1:]
	plan := twoNicPlan()
	run = g.executor().Execute(plan, g.confirmed(t, plan))
	if run.Status != StatusVerified {
		t.Fatalf("precondition: status %v", run.Status)
	}
	stamp := g.confirmed(t, plan) // confirmed with the default route absent
	g.active = append(g.active, RouteEntry{Dest: "0.0.0.0", Mask: "0.0.0.0", Gateway: "192.168.1.1", Interface: "192.168.1.10", Metric: "25"})
	g.commands = nil
	run = g.executor().Execute(plan, stamp)
	if run.Status != StatusDrift || len(g.commands) != 0 {
		t.Errorf("a default route appearing after the preview should be drift, got %v (%v)", run.Status, g.commands)
	}
}

// TestExecuteReadFailureRunsNothing.
func TestExecuteReadFailureRunsNothing(t *testing.T) {
	f := twoNicSystem()
	p := twoNicPlan()
	f.readErrAt[1] = errOnce("route print 退出码 1")
	run := f.executor().Execute(p, f.confirmed(t, p))
	if run.Status != StatusReadFailed || len(f.commands) != 0 || !strings.Contains(run.Err.Error(), "读取路由表失败：route print") {
		t.Errorf("status %v, err %v, commands %v", run.Status, run.Err, f.commands)
	}
	if run.Summary() != "✗ "+run.Err.Error() {
		t.Errorf("summary = %q", run.Summary())
	}
}

// TestExecuteRepeatApplyIsNoChange: the same plan again finds every route in
// place and the default route gone, and runs nothing, where the legacy
// Apply would have failed on 对象已存在.
func TestExecuteRepeatApplyIsNoChange(t *testing.T) {
	f := twoNicSystem()
	p := twoNicPlan()
	x := f.executor()
	if run := x.Execute(p, f.confirmed(t, p)); run.Status != StatusVerified {
		t.Fatalf("first run: %v %v", run.Status, run.Err)
	}
	// The legacy commands on the same table: the add is refused by Windows.
	if out, err := f.run("route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12"); err == nil || !objectExists(out) {
		t.Fatalf("precondition: a repeated add should be refused: %v %q", err, out)
	}
	f.commands = nil
	run := x.Execute(p, f.confirmed(t, p))
	if run.Status != StatusNoChange || len(f.commands) != 0 || run.Record() != nil {
		t.Fatalf("second run: %v %v, commands %v, record %+v", run.Status, run.Err, f.commands, run.Record())
	}
	kinds := make([]string, 0, len(run.Steps))
	for _, s := range run.Steps {
		kinds = append(kinds, s.Step.Kind.String()+":"+s.State.String())
	}
	if strings.Join(kinds, ",") != "已存在:跳过,已存在:跳过,默认路由已不存在:跳过" {
		t.Errorf("steps = %v", kinds)
	}
	if !strings.Contains(run.Summary(), "无需变更") {
		t.Errorf("summary = %q", run.Summary())
	}
}

// TestExecuteAllDirect: with every destination direct nothing is added; the
// default route is kept or removed as asked.
func TestExecuteAllDirect(t *testing.T) {
	p := twoNicPlan()
	p.Targets = []Target{{Net: "192.168.1.0", Mask: "255.255.255.0"}}
	p.KeepDefault = true
	f := twoNicSystem()
	run := f.executor().Execute(p, f.confirmed(t, p))
	if run.Status != StatusNoChange || len(f.commands) != 0 {
		t.Errorf("all direct, keep default: %v %v", run.Status, f.commands)
	}
	p.KeepDefault = false
	run = f.executor().Execute(p, f.confirmed(t, p))
	if run.Status != StatusVerified || strings.Join(f.commands, ";") != "route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1 if 12" {
		t.Errorf("all direct, remove default: %v %v", run.Status, f.commands)
	}
	// No gateway at all with a kept default: nothing to do.
	p.Gateway, p.KeepDefault = "", true
	p.Targets[0].Direct = true
	run = f.executor().Execute(p, f.confirmed(t, p))
	if run.Status != StatusNoChange || run.Steps[len(run.Steps)-1].Step.Kind != StepKeepDefault {
		t.Errorf("no gateway: %v %+v", run.Status, run.Steps)
	}
}

// TestExecuteSecondAddFailsCompensates: the first route was added when the
// second fails; it is removed again and the table is as it was.
func TestExecuteSecondAddFailsCompensates(t *testing.T) {
	f := twoNicSystem()
	before := fmt.Sprint(f.active)
	p := twoNicPlan()
	f.failOnce["route add 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12"] = errOnce("请求的操作需要提升")
	run := f.executor().Execute(p, f.confirmed(t, p))
	if run.Status != StatusCompensated || run.Record() != nil {
		t.Fatalf("status %v, record %+v", run.Status, run.Record())
	}
	want := []string{"route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12", "route add 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12",
		"route delete 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12"}
	if strings.Join(f.commands, "\n") != strings.Join(want, "\n") {
		t.Errorf("commands = %v", f.commands)
	}
	if fmt.Sprint(f.active) != before {
		t.Errorf("table not restored:\n%s\n%s", before, fmt.Sprint(f.active))
	}
	if run.Steps[0].State != StepUndone || run.Steps[1].State != StepFailed || run.Steps[2].State != StepPending {
		t.Errorf("states = %v %v %v", run.Steps[0].State, run.Steps[1].State, run.Steps[2].State)
	}
	if run.Steps[0].Undo == nil || !run.Steps[0].Undo.Verified {
		t.Errorf("undo = %+v", run.Steps[0].Undo)
	}
	if !strings.Contains(run.Err.Error(), "172.16.0.0 mask 255.240.0.0") || !strings.Contains(run.Summary(), "撤销本次全部变更") {
		t.Errorf("err %v, summary %q", run.Err, run.Summary())
	}
}

// TestExecuteDeleteFailsCompensatesAdds: the default route delete fails
// after both adds; both routes are removed again.
func TestExecuteDeleteFailsCompensatesAdds(t *testing.T) {
	f := twoNicSystem()
	before := fmt.Sprint(f.active)
	p := twoNicPlan()
	f.failOnce["route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1 if 12"] = errOnce("拒绝访问")
	run := f.executor().Execute(p, f.confirmed(t, p))
	if run.Status != StatusCompensated || fmt.Sprint(f.active) != before {
		t.Fatalf("status %v, err %v\n%s\n%s", run.Status, run.Err, before, fmt.Sprint(f.active))
	}
	want := []string{"route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12", "route add 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12",
		"route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1 if 12", "route delete 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12",
		"route delete 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12"}
	if strings.Join(f.commands, "\n") != strings.Join(want, "\n") {
		t.Errorf("commands = %v", f.commands)
	}
}

// TestExecuteReadbackFailureIsUndetermined: the first add runs but the table
// cannot be read back. The run stops there, writes nothing more (a blind
// delete could remove a route that is not this run's), reports the step as
// undetermined and leaves nothing for an undo; the user reads the table.
func TestExecuteReadbackFailureIsUndetermined(t *testing.T) {
	f := twoNicSystem()
	p := twoNicPlan()
	f.readErrAt[2] = errOnce("route print 退出码 1")
	run := f.executor().Execute(p, f.confirmed(t, p))
	if run.Status != StatusUndetermined || run.Record() != nil {
		t.Fatalf("status %v, record %+v", run.Status, run.Record())
	}
	if !strings.Contains(run.Steps[0].Err.Error(), "已执行但回读失败，状态未定：route print 退出码 1") || run.Steps[0].State != StepUndetermined || run.Steps[0].Owned {
		t.Errorf("step 0 = %v owned %v err %v", run.Steps[0].State, run.Steps[0].Owned, run.Steps[0].Err)
	}
	if strings.Join(f.commands, ";") != "route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12" {
		t.Errorf("commands = %v, want the one add and no blind undo", f.commands)
	}
	if !strings.Contains(run.Summary(), "状态未定，请刷新路由表人工核对") || !strings.Contains(strings.Join(run.LeftNotes(), ";"), "状态未定") {
		t.Errorf("summary %q, left %v", run.Summary(), run.LeftNotes())
	}
	// A failed command followed by a failed read is undetermined too.
	g := twoNicSystem()
	g.failOnce["route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12"] = errOnce("拒绝访问")
	g.readErrAt[2] = errOnce("x")
	run = g.executor().Execute(twoNicPlan(), g.confirmed(t, twoNicPlan()))
	if run.Status != StatusUndetermined || run.Steps[0].State != StepUndetermined || len(g.commands) != 1 {
		t.Errorf("failed command + failed read: %v %+v, commands %v", run.Status, run.Steps[0], g.commands)
	}
}

// TestExecuteRestoreFailureIsPartial: the undo of the first add fails, so
// the run ends partial with the route recorded for 撤销, which then removes
// it.
func TestExecuteRestoreFailureIsPartial(t *testing.T) {
	f := twoNicSystem()
	p := twoNicPlan()
	f.failOnce["route add 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12"] = errOnce("请求的操作需要提升")
	f.failOnce["route delete 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12"] = errOnce("拒绝访问")
	run := f.executor().Execute(p, f.confirmed(t, p))
	if run.Status != StatusPartial {
		t.Fatalf("status %v, err %v", run.Status, run.Err)
	}
	rec := run.Record()
	if rec == nil || len(rec.Added) != 1 || rec.Added[0].Dest != "10.0.0.0" {
		t.Fatalf("record = %+v", rec)
	}
	if run.Steps[0].State != StepUndoFailed || run.Steps[0].Undo == nil || !strings.Contains(run.Steps[0].Undo.Note, "撤销命令失败") {
		t.Errorf("step 0 = %v %+v", run.Steps[0].State, run.Steps[0].Undo)
	}
	if !strings.Contains(run.Summary(), "未撤销") || !strings.Contains(strings.Join(run.LeftNotes(), ";"), "10.0.0.0/8 经 192.168.1.1 未撤销") {
		t.Errorf("summary %q, left %v", run.Summary(), run.LeftNotes())
	}
	// 撤销 with the delete working: the route goes, read back.
	f.commands = nil
	undo := f.executor().Undo(*rec)
	if undo.Status != StatusVerified || undo.Steps[0].State != StepDone || hasActive(f.active, "10.0.0.0", "255.0.0.0", "192.168.1.1", "192.168.1.10") {
		t.Errorf("undo: %v %+v, table %+v", undo.Status, undo.Steps, f.active)
	}
	if strings.Join(f.commands, ";") != "route delete 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12" {
		t.Errorf("undo commands = %v", f.commands)
	}
	// Undoing again with nothing left is a no change.
	again := f.executor().Undo(*rec)
	if again.Status != StatusNoChange || again.Steps[0].State != StepSkipped || len(f.commands) != 1 {
		t.Errorf("undo again: %v %+v, commands %v", again.Status, again.Steps, f.commands)
	}
}

// TestUndoRestoresDefaultRouteAndKeepsExternalChanges: the undo puts the
// removed default route back with its metric, and leaves a route alone that
// someone changed meanwhile.
func TestUndoRestoresDefaultRouteAndKeepsExternalChanges(t *testing.T) {
	f := twoNicSystem()
	p := twoNicPlan()
	run := f.executor().Execute(p, f.confirmed(t, p))
	rec := run.Record()
	if rec == nil || rec.RemovedDefault == nil {
		t.Fatalf("record = %+v", rec)
	}
	// 10.0.0.0/8 is re-pointed by hand to another gateway: the undo keeps it.
	for i := range f.active {
		if f.active[i].Dest == "10.0.0.0" {
			f.active[i].Gateway = "192.168.1.254"
		}
	}
	f.commands = nil
	undo := f.executor().Undo(*rec)
	if undo.Status != StatusVerified {
		t.Fatalf("undo status %v, err %v, steps %+v", undo.Status, undo.Err, undo.Steps)
	}
	want := []string{"route delete 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12", "route add 0.0.0.0 mask 0.0.0.0 192.168.1.1 if 12 metric 25"}
	if strings.Join(f.commands, ";") != strings.Join(want, ";") {
		t.Errorf("commands = %v", f.commands)
	}
	if undo.Steps[1].State != StepSkipped || !strings.Contains(undo.Steps[1].Note, "外部") {
		t.Errorf("externally changed route = %v %q", undo.Steps[1].State, undo.Steps[1].Note)
	}
	if undo.Steps[2].State != StepDone || !hasActive(f.active, "0.0.0.0", "0.0.0.0", "192.168.1.1", "192.168.1.10") {
		t.Errorf("default route not restored: %v %+v", undo.Steps[2].State, f.active)
	}
	if !hasActive(f.active, "0.0.0.0", "0.0.0.0", "192.168.1.1", "192.168.1.11") {
		t.Error("WLAN's default route lost")
	}
}

// TestUndoRestoresDefaultRouteFailsIsPartial.
func TestUndoRestoresDefaultRouteFailsIsPartial(t *testing.T) {
	f := twoNicSystem()
	p := twoNicPlan()
	run := f.executor().Execute(p, f.confirmed(t, p))
	f.failOnce["route add 0.0.0.0 mask 0.0.0.0 192.168.1.1 if 12 metric 25"] = errOnce("拒绝访问")
	undo := f.executor().Undo(*run.Record())
	if undo.Status != StatusPartial || undo.Steps[2].State != StepFailed || hasActive(f.active, "0.0.0.0", "0.0.0.0", "192.168.1.1", "192.168.1.10") {
		t.Fatalf("undo status %v, steps %+v", undo.Status, undo.Steps)
	}
	if !strings.Contains(undo.Summary(), "撤销中断") || !strings.Contains(undo.Err.Error(), "route add 0.0.0.0") {
		t.Errorf("err = %v, summary %q", undo.Err, undo.Summary())
	}
}

// TestExecutePersistentVerifiedInBothTables: with -p the route must show in
// the active and the persistent table; one that does not is a failure that
// is compensated.
func TestExecutePersistentVerifiedInBothTables(t *testing.T) {
	f := twoNicSystem()
	f.active = f.active[1:] // WLAN has no default route here
	p := twoNicPlan()
	p.Persist = true
	p.Targets = []Target{{Net: "10.0.0.0", Mask: "255.0.0.0"}}
	p.KeepDefault = true
	run := f.executor().Execute(p, f.confirmed(t, p))
	if run.Status != StatusVerified || len(f.persistent) != 1 || !presentPersistent(f.snapshot(), "10.0.0.0", "255.0.0.0", "192.168.1.1") {
		t.Fatalf("status %v, persistent %+v", run.Status, f.persistent)
	}
	// The undo removes it from both tables.
	undo := f.executor().Undo(*run.Record())
	if undo.Status != StatusVerified || len(f.persistent) != 0 || hasActive(f.active, "10.0.0.0", "255.0.0.0", "192.168.1.1", "192.168.1.10") {
		t.Errorf("undo %v, persistent %+v, commands %v", undo.Status, f.persistent, f.commands)
	}
	// A persistent route that is already in the persistent table but not
	// active (interface was down when it was made) is "exists", not an add.
	g := twoNicSystem()
	g.persistent = []RouteEntry{{Dest: "10.0.0.0", Mask: "255.0.0.0", Gateway: "192.168.1.1", Metric: "1", Persistent: true}}
	asm := Assess(p, g.snapshot(), g.local)
	if asm.Steps[0].Kind != StepExists {
		t.Errorf("persistent alone = %+v", asm.Steps[0])
	}
}

// TestExecutePersistentDefaultRemovalRecordsPersistent: when the default
// route is also in the persistent table, the undo adds it back with -p.
func TestExecutePersistentDefaultRemovalRecordsPersistent(t *testing.T) {
	f := twoNicSystem()
	f.active = f.active[:1]
	f.persistent = []RouteEntry{{Dest: "0.0.0.0", Mask: "0.0.0.0", Gateway: "192.168.1.1", Metric: "25", Persistent: true}}
	p := twoNicPlan()
	p.Targets = []Target{{Net: "192.168.1.0", Mask: "255.255.255.0"}}
	asm := Assess(p, f.snapshot(), f.local)
	if asm.Steps[1].Kind != StepDeleteDefault || !asm.Steps[1].Persistent || !strings.Contains(asm.Steps[1].Note, "永久表") {
		t.Fatalf("delete step = %+v", asm.Steps[1])
	}
	run := f.executor().Execute(p, asm.Fingerprint())
	if run.Status != StatusVerified || len(f.persistent) != 0 {
		t.Fatalf("status %v, persistent %+v", run.Status, f.persistent)
	}
	undo := f.executor().Undo(*run.Record())
	if undo.Status != StatusVerified || len(f.persistent) != 1 || !strings.HasSuffix(f.commands[len(f.commands)-1], "metric 25 -p") {
		t.Errorf("undo %v, persistent %+v, commands %v", undo.Status, f.persistent, f.commands)
	}
}

// TestExecuteDeleteTakingOtherRoutesReportsThem: without an interface index
// the delete is plain, and a default route that comes up on the other adapter
// while the run is on goes with it. Whether this delete or someone else
// removed it cannot be told apart, so nothing is written back: the run
// reports the loss, keeps its own change for an undo, and the table is left
// as it is.
func TestExecuteDeleteTakingOtherRoutesReportsThem(t *testing.T) {
	f := twoNicSystem()
	f.active = append(f.active[:1], f.active[2:]...) // WLAN has no default route
	p := twoNicPlan()
	p.Targets = []Target{{Net: "10.0.0.0", Mask: "255.0.0.0"}}
	p.IfIndex = 0
	confirmed := f.confirmed(t, p)
	if !strings.Contains(confirmed, ":route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1:") {
		t.Fatalf("precondition: the delete should be plain, plan %q", confirmed)
	}
	twin := RouteEntry{Dest: "0.0.0.0", Mask: "0.0.0.0", Gateway: "192.168.1.1", Interface: "192.168.1.11", Metric: "50"}
	f.afterCmd = func(cmd string) {
		if strings.HasPrefix(cmd, "route add 10.0.0.0") {
			f.active = append(f.active, twin)
		}
	}
	run := f.executor().Execute(p, confirmed)
	if run.Status != StatusPartial || run.Err == nil || !strings.Contains(run.Err.Error(), "非目标路由 0.0.0.0/0.0.0.0 经 192.168.1.1 随之消失，未自动写回") {
		t.Fatalf("status %v, err %v", run.Status, run.Err)
	}
	want := []string{"route add 10.0.0.0 mask 255.0.0.0 192.168.1.1", "route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1"}
	if strings.Join(f.commands, ";") != strings.Join(want, ";") {
		t.Errorf("commands = %v, want no write-back", f.commands)
	}
	if hasActive(f.active, "0.0.0.0", "0.0.0.0", "192.168.1.1", "192.168.1.11") {
		t.Error("the vanished route was written back")
	}
	del := run.Steps[1]
	if del.State != StepDone || !del.Owned || len(del.Lost) != 1 || del.Lost[0].Interface != "192.168.1.11" || !strings.Contains(del.Note, "未自动写回") {
		t.Errorf("delete step = %v owned %v lost %+v note %q", del.State, del.Owned, del.Lost, del.Note)
	}
	// The run's own changes are still undoable, and the report names the loss.
	rec := run.Record()
	if rec == nil || len(rec.Added) != 1 || rec.RemovedDefault == nil {
		t.Errorf("record = %+v", rec)
	}
	if !strings.Contains(strings.Join(run.LeftNotes(), ";"), "未自动写回") || !strings.Contains(run.Summary(), "请到路由表管理核对") {
		t.Errorf("left %v, summary %q", run.LeftNotes(), run.Summary())
	}
}

// TestDeleteEntryPrecise: the table manager's single delete names the
// interface, leaves the twin alone, and refuses a route it cannot aim at.
func TestDeleteEntryPrecise(t *testing.T) {
	f := twoNicSystem()
	wlanDefault := f.active[1]
	run := f.executor().DeleteEntry(wlanDefault)
	if run.Status != StatusVerified || strings.Join(f.commands, ";") != "route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1 if 15" {
		t.Fatalf("status %v, err %v, commands %v", run.Status, run.Err, f.commands)
	}
	if hasActive(f.active, "0.0.0.0", "0.0.0.0", "192.168.1.1", "192.168.1.11") {
		t.Error("WLAN's default route is still there")
	}
	if !hasActive(f.active, "0.0.0.0", "0.0.0.0", "192.168.1.1", "192.168.1.10") {
		t.Error("以太网's default route was taken too")
	}
	if !strings.Contains(run.Steps[0].Note, "其他路由未受影响") {
		t.Errorf("note = %q", run.Steps[0].Note)
	}
	// Without the interface index a twin cannot be told apart: blocked.
	f = twoNicSystem()
	f.local = nil
	run = f.executor().DeleteEntry(f.active[0])
	if run.Status != StatusBlocked || len(f.commands) != 0 || !strings.Contains(run.Err.Error(), "无法唯一定位") {
		t.Errorf("twin without index: %v %v %v", run.Status, run.Err, f.commands)
	}
	// A route that is gone already is reported, not an error.
	f = twoNicSystem()
	run = f.executor().DeleteEntry(RouteEntry{Dest: "10.9.0.0", Mask: "255.255.0.0", Gateway: "192.168.1.1", Interface: "192.168.1.10", Metric: "1"})
	if run.Status != StatusNoChange || len(f.commands) != 0 || !strings.Contains(run.Err.Error(), "已不存在") {
		t.Errorf("gone: %v %v %v", run.Status, run.Err, f.commands)
	}
	// An on-link route present on two interfaces cannot be aimed at.
	f = twoNicSystem()
	run = f.executor().DeleteEntry(f.active[3])
	if run.Status != StatusBlocked || !strings.Contains(run.Err.Error(), "在链路上") {
		t.Errorf("on-link twin: %v %v", run.Status, run.Err)
	}
	// A single on-link route deletes plainly.
	f = twoNicSystem()
	f.active = append(f.active[:4], f.active[5:]...)
	run = f.executor().DeleteEntry(f.active[3])
	if run.Status != StatusVerified || f.commands[0] != "route delete 192.168.1.0 mask 255.255.255.0" {
		t.Errorf("on-link single: %v %v", run.Status, f.commands)
	}
	// A persistent entry deletes with -p; route.exe takes the active route it
	// gave rise to along, which is the same route, not collateral.
	f = twoNicSystem()
	f.active = append(f.active, RouteEntry{Dest: "10.0.0.0", Mask: "255.0.0.0", Gateway: "192.168.1.1", Interface: "192.168.1.10", Metric: "1"})
	f.persistent = []RouteEntry{{Dest: "10.0.0.0", Mask: "255.0.0.0", Gateway: "192.168.1.1", Metric: "1", Persistent: true}}
	run = f.executor().DeleteEntry(f.persistent[0])
	if run.Status != StatusVerified || f.commands[0] != "route delete 10.0.0.0 mask 255.0.0.0 192.168.1.1 -p" || len(f.persistent) != 0 ||
		hasActive(f.active, "10.0.0.0", "255.0.0.0", "192.168.1.1", "192.168.1.10") || len(f.commands) != 1 {
		t.Errorf("persistent: %v %v %v %+v", run.Status, run.Err, f.commands, f.persistent)
	}
	// A delete that fails or cannot be read back is partial.
	f = twoNicSystem()
	f.failOnce["route delete 0.0.0.0 mask 0.0.0.0 192.168.1.1 if 15"] = errOnce("拒绝访问")
	run = f.executor().DeleteEntry(f.active[1])
	if run.Status != StatusPartial || !strings.Contains(run.Err.Error(), "拒绝访问") {
		t.Errorf("failed delete: %v %v", run.Status, run.Err)
	}
	f = twoNicSystem()
	f.readErrAt[2] = errOnce("x")
	run = f.executor().DeleteEntry(f.active[1])
	if run.Status != StatusUndetermined || !strings.Contains(run.Err.Error(), "回读失败") {
		t.Errorf("unread delete: %v %v", run.Status, run.Err)
	}
}

// TestAssessFingerprintStableAcrossUnrelatedChanges: a route elsewhere in
// the table does not change the plan the user confirmed.
func TestAssessFingerprintStableAcrossUnrelatedChanges(t *testing.T) {
	f := twoNicSystem()
	p := twoNicPlan()
	a := Assess(p, f.snapshot(), f.local)
	f.active = append(f.active, RouteEntry{Dest: "8.8.8.8", Mask: "255.255.255.255", Gateway: "192.168.1.1", Interface: "192.168.1.10", Metric: "1"})
	b := Assess(p, f.snapshot(), f.local)
	if a.Fingerprint() != b.Fingerprint() {
		t.Error("an unrelated route changed the fingerprint")
	}
	f.active[1].Metric = "60"
	c := Assess(p, f.snapshot(), f.local)
	if a.Fingerprint() != c.Fingerprint() {
		t.Error("a metric change of a kept route changed the fingerprint")
	}
	p.Persist = true
	if Assess(p, f.snapshot(), f.local).Fingerprint() == a.Fingerprint() {
		t.Error("persistence is part of the plan")
	}
}

// TestExecuteObjectExistsIsNotOurs: a route the add finds already there was
// put in by someone else between the read and the command. The run goes on
// (the plan wants it there) but never counts it as its own: when a later
// step fails, that route is not deleted.
func TestExecuteObjectExistsIsNotOurs(t *testing.T) {
	f := twoNicSystem()
	p := twoNicPlan()
	f.beforeCmd = func(cmd string) {
		if strings.HasPrefix(cmd, "route add 10.0.0.0") {
			f.active = append(f.active, RouteEntry{Dest: "10.0.0.0", Mask: "255.0.0.0", Gateway: "192.168.1.1", Interface: "192.168.1.10", Metric: "5"})
		}
	}
	f.failOnce["route add 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12"] = errOnce("请求的操作需要提升")
	run := f.executor().Execute(p, f.confirmed(t, p))
	if run.Status != StatusCompensated || run.Record() != nil {
		t.Fatalf("status %v, record %+v", run.Status, run.Record())
	}
	if s := run.Steps[0]; s.State != StepSkipped || s.Owned || !strings.Contains(s.Note, "非本次添加") || strings.Contains(s.Note, "含永久条目") {
		t.Errorf("step 0 = %v owned %v %q", s.State, s.Owned, s.Note)
	}
	if strings.Join(f.commands, ";") != "route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12;route add 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12" {
		t.Errorf("commands = %v, want no delete of the foreign route", f.commands)
	}
	if !hasActive(f.active, "10.0.0.0", "255.0.0.0", "192.168.1.1", "192.168.1.10") {
		t.Error("the foreign 10.0.0.0/8 was removed")
	}
	// All targets present already and the default route gone: no change, and
	// still nothing claimed.
	f = twoNicSystem()
	f.active = f.active[1:] // 以太网's default route is gone already
	f.active = append(f.active,
		RouteEntry{Dest: "10.0.0.0", Mask: "255.0.0.0", Gateway: "192.168.1.1", Interface: "192.168.1.10", Metric: "1"},
		RouteEntry{Dest: "172.16.0.0", Mask: "255.240.0.0", Gateway: "192.168.1.1", Interface: "192.168.1.10", Metric: "1"})
	run = f.executor().Execute(p, f.confirmed(t, p))
	if run.Status != StatusNoChange || len(f.commands) != 0 {
		t.Errorf("no change: %v %v", run.Status, f.commands)
	}
}

// TestExecuteFailedAddLeavesForeignRoute: the second add fails, and the
// readback shows a route to that network anyway — someone else's. It is
// reported, not deleted, while the first add (this run's) is undone.
func TestExecuteFailedAddLeavesForeignRoute(t *testing.T) {
	f := twoNicSystem()
	p := twoNicPlan()
	foreign := RouteEntry{Dest: "172.16.0.0", Mask: "255.240.0.0", Gateway: "192.168.1.254", Interface: "192.168.1.10", Metric: "1"}
	f.failOnce["route add 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12"] = errOnce("拒绝访问")
	f.beforeCmd = func(cmd string) {
		if strings.HasPrefix(cmd, "route add 172.16.0.0") {
			f.active = append(f.active, foreign)
		}
	}
	run := f.executor().Execute(p, f.confirmed(t, p))
	if run.Status != StatusCompensated || run.Steps[1].State != StepFailed || run.Steps[1].Owned || !strings.Contains(run.Steps[1].Note, "其他下一跳或接口的路由，非本次添加，未处理") {
		t.Fatalf("status %v, step 1 = %v owned %v note %q", run.Status, run.Steps[1].State, run.Steps[1].Owned, run.Steps[1].Note)
	}
	if strings.Join(f.commands, ";") != "route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12;route add 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12;route delete 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12" {
		t.Errorf("commands = %v", f.commands)
	}
	if !hasEntry(f.snapshot(), foreign) {
		t.Error("the foreign 172.16.0.0/12 route was deleted")
	}
}

// TestExecuteDeleteNotFoundIsNotOurs: the default route is gone by the time
// the delete runs (someone else removed it). The command's 路由找不到 is not
// a failure, but the removal is not this run's either: nothing is restored
// for it later.
func TestExecuteDeleteNotFoundIsNotOurs(t *testing.T) {
	f := twoNicSystem()
	p := twoNicPlan()
	p.Targets = []Target{{Net: "10.0.0.0", Mask: "255.0.0.0"}}
	f.beforeCmd = func(cmd string) {
		if strings.HasPrefix(cmd, "route delete") {
			f.active = f.active[1:]
		}
	}
	run := f.executor().Execute(p, f.confirmed(t, p))
	if run.Status != StatusVerified || run.Steps[1].State != StepSkipped || run.Steps[1].Owned || !strings.Contains(run.Steps[1].Note, "非本次删除") {
		t.Fatalf("status %v, step 1 = %v owned %v %q", run.Status, run.Steps[1].State, run.Steps[1].Owned, run.Steps[1].Note)
	}
	rec := run.Record()
	if rec == nil || rec.RemovedDefault != nil || len(rec.Added) != 1 {
		t.Errorf("record = %+v, want the add alone", rec)
	}
	// The vanished default route is the target itself, not a non-target
	// loss: the note names it, nothing is restored for it.
	if len(run.Steps[1].Lost) != 0 {
		t.Errorf("lost = %+v", run.Steps[1].Lost)
	}
}

// TestCompensateAbortsWhenTableUnreadable: the undo of an owned add needs
// the table first (to know the route is still this run's); when it cannot be
// read, nothing is written, the change stays recorded, and a later undo with
// the table readable removes it.
func TestCompensateAbortsWhenTableUnreadable(t *testing.T) {
	f := twoNicSystem()
	p := twoNicPlan()
	f.failOnce["route add 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12"] = errOnce("请求的操作需要提升")
	f.readErrAt[4] = errOnce("route print 退出码 1") // the read before the undo of step 0 (1 table, 2 add readback, 3 presence read)
	run := f.executor().Execute(p, f.confirmed(t, p))
	if run.Status != StatusPartial || run.Steps[0].State != StepDone || !run.Steps[0].Owned || run.Steps[0].Undo == nil || !strings.Contains(run.Steps[0].Undo.Note, "撤销前回读失败，未执行撤销") {
		t.Fatalf("status %v, step 0 = %v owned %v undo %+v", run.Status, run.Steps[0].State, run.Steps[0].Owned, run.Steps[0].Undo)
	}
	if strings.Join(f.commands, ";") != "route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12;route add 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12" {
		t.Errorf("commands = %v, want no blind delete", f.commands)
	}
	rec := run.Record()
	if rec == nil || len(rec.Added) != 1 || !hasActive(f.active, "10.0.0.0", "255.0.0.0", "192.168.1.1", "192.168.1.10") {
		t.Fatalf("record = %+v, table %+v", rec, f.active)
	}
	if !strings.Contains(strings.Join(run.LeftNotes(), ";"), "已生效（撤销前回读失败，未执行撤销：route print 退出码 1）") {
		t.Errorf("left = %v", run.LeftNotes())
	}
	f.commands = nil
	undo := f.executor().Undo(*rec)
	if undo.Status != StatusVerified || hasActive(f.active, "10.0.0.0", "255.0.0.0", "192.168.1.1", "192.168.1.10") || strings.Join(f.commands, ";") != "route delete 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12" {
		t.Errorf("undo later: %v, table %+v, commands %v", undo.Status, f.active, f.commands)
	}
}

// TestUndoAbortsWhenTableUnreadable: 撤销 reads the table before every step;
// when that fails, nothing is written and the record is kept.
func TestUndoAbortsWhenTableUnreadable(t *testing.T) {
	f := twoNicSystem()
	p := twoNicPlan()
	run := f.executor().Execute(p, f.confirmed(t, p))
	rec := run.Record()
	f.readErrAt[5] = errOnce("route print 退出码 1") // the read before the first undo step
	f.commands = nil
	undo := f.executor().Undo(*rec)
	if undo.Status != StatusReadFailed || len(f.commands) != 0 || !strings.Contains(undo.Err.Error(), "读取路由表失败") {
		t.Fatalf("undo: %v %v, commands %v", undo.Status, undo.Err, f.commands)
	}
	// The read before the second undo step fails: the first route went, the
	// rest is kept and nothing else is written.
	f.reads = 0
	delete(f.readErrAt, 5)
	f.readErrAt[4] = errOnce("x") // 1 table, 2 before step 0, 3 after step 0, 4 before step 1
	f.commands = nil
	undo = f.executor().Undo(*rec)
	if undo.Status != StatusPartial || undo.Steps[1].State != StepFailed || !strings.Contains(undo.Steps[1].Err.Error(), "撤销前读取路由表失败，未执行") {
		t.Fatalf("undo: %v %+v", undo.Status, undo.Steps)
	}
	if strings.Join(f.commands, ";") != "route delete 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12" {
		t.Errorf("commands = %v", f.commands)
	}
	// The read after the first undo step that writes fails: that step's
	// outcome is unknown (172.16.0.0/12 is gone already, so the delete that
	// runs is 10.0.0.0/8's), nothing more is written.
	f.reads = 0
	delete(f.readErrAt, 4)
	f.readErrAt[4] = errOnce("x") // 1 table, 2 before step 0 (skipped), 3 before step 1, 4 after its delete
	f.commands = nil
	undo = f.executor().Undo(*rec)
	if undo.Status != StatusUndetermined || undo.Steps[1].State != StepUndetermined || len(f.commands) != 1 || !strings.Contains(undo.Summary(), "状态未定") {
		t.Errorf("unread undo step: %v %+v, commands %v", undo.Status, undo.Steps, f.commands)
	}
}

// TestUndoRestoreDistinguishesPersistentScope: the removed default route was
// persistent; the restore command runs but the persistent table does not get
// it back. The active route being there is not "restored": the step fails,
// says which scope is missing, and the record keeps it.
func TestUndoRestoreDistinguishesPersistentScope(t *testing.T) {
	f := twoNicSystem()
	f.active = f.active[:1]
	f.persistent = []RouteEntry{{Dest: "0.0.0.0", Mask: "0.0.0.0", Gateway: "192.168.1.1", Metric: "25", Persistent: true}}
	p := twoNicPlan()
	p.Targets = []Target{{Net: "10.0.0.0", Mask: "255.0.0.0"}}
	run := f.executor().Execute(p, f.confirmed(t, p))
	rec := run.Record()
	if run.Status != StatusVerified || len(f.persistent) != 0 || rec == nil || !rec.DefaultPersistent {
		t.Fatalf("precondition: %v, persistent %+v, record %+v", run.Status, f.persistent, rec)
	}
	f.skipPersistent = true
	undo := f.executor().Undo(*rec)
	last := undo.Steps[len(undo.Steps)-1]
	if undo.Status != StatusPartial || last.State != StepFailed || !strings.Contains(last.Err.Error(), "活动默认路由已恢复但永久表没有") {
		t.Fatalf("undo: %v %+v", undo.Status, undo.Steps)
	}
	if !strings.Contains(undo.Summary(), "撤销中断") || !strings.Contains(undo.Summary(), "永久表") {
		t.Errorf("summary = %q", undo.Summary())
	}
	// Retrying with the persistent table writable: the active route is there
	// already, so Windows would refuse the duplicate; the step says so
	// instead of claiming a full restore.
	undo = f.executor().Undo(*rec)
	last = undo.Steps[len(undo.Steps)-1]
	if last.State != StepSkipped || !strings.Contains(last.Note, "永久表没有") {
		t.Errorf("retry: %v %q", last.State, last.Note)
	}
}

// TestUndoDeleteVerifiesPersistentScope: undoing a persistent add must clear
// the persistent table too; a persistent copy that survives is a failed undo.
func TestUndoDeleteVerifiesPersistentScope(t *testing.T) {
	f := twoNicSystem()
	f.active = f.active[1:]
	p := twoNicPlan()
	p.Persist = true
	p.Targets = []Target{{Net: "10.0.0.0", Mask: "255.0.0.0"}}
	p.KeepDefault = true
	run := f.executor().Execute(p, f.confirmed(t, p))
	rec := run.Record()
	if run.Status != StatusVerified || len(f.persistent) != 1 {
		t.Fatalf("precondition: %v %+v", run.Status, f.persistent)
	}
	// The delete leaves the persistent copy (a registry write that fails).
	f.beforeCmd = func(cmd string) {
		if strings.HasPrefix(cmd, "route delete") {
			f.keepPersistentOnDelete = true
		}
	}
	undo := f.executor().Undo(*rec)
	if undo.Status != StatusPartial || undo.Steps[0].State != StepFailed || !strings.Contains(undo.Steps[0].Err.Error(), "永久表仍有该路由") {
		t.Fatalf("undo: %v %+v", undo.Status, undo.Steps)
	}
}

// TestCoordinatorForeignActiveWhileAddingPersistent reproduces the reported
// block: another program puts the active route in while this run is about to
// add it persistently. The command then reports 对象已存在 and the persistent
// table has no copy. The foreign active route must stay: this run adds
// nothing it can call its own, tries the add once, stops there, and leaves
// no undo record.
func TestCoordinatorForeignActiveWhileAddingPersistent(t *testing.T) {
	f := twoNicSystem()
	p := twoNicPlan()
	p.Persist = true
	p.KeepDefault = true
	p.Targets = p.Targets[:1]
	foreign := RouteEntry{Dest: "10.0.0.0", Mask: "255.0.0.0", Gateway: "192.168.1.1", Interface: "192.168.1.10", Metric: "5"}
	f.beforeCmd = func(cmd string) {
		if strings.HasPrefix(cmd, "route add 10.0.0.0") {
			f.active = append(f.active, foreign)
		}
	}
	run := f.executor().Execute(p, f.confirmed(t, p))
	if len(f.commands) != 1 || f.commands[0] != "route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12 -p" {
		t.Errorf("commands = %v, want the one add and nothing else", f.commands)
	}
	if !hasEntry(f.snapshot(), foreign) || len(f.persistent) != 0 {
		t.Errorf("the foreign active route was removed or a persistent copy appeared: %+v / %+v", f.active, f.persistent)
	}
	s := run.Steps[0]
	if s.State != StepFailed || s.Owned || s.Err == nil || !strings.Contains(s.Err.Error(), "对象已存在") || !strings.Contains(s.Err.Error(), "持久化未完成") {
		t.Errorf("step = %v owned %v err %v", s.State, s.Owned, s.Err)
	}
	if run.Status == StatusVerified || run.Status == StatusNoChange || run.Record() != nil {
		t.Errorf("status %v, record %+v", run.Status, run.Record())
	}
	for i, s := range run.Steps[1:] {
		if s.Ran() {
			t.Errorf("step %d ran after the stop: %+v", i+1, s)
		}
	}
	if strings.Contains(run.Summary(), "已验证") || !strings.Contains(run.Summary(), "本次未变更任何路由") {
		t.Errorf("summary = %q", run.Summary())
	}
}

// TestExecuteForeignActiveWithEarlierOwnedAdd: when an earlier target was
// genuinely added by this run and a later one turns out foreign (and its
// persistent copy missing), only the earlier, owned route is rolled back;
// the foreign one stays.
func TestExecuteForeignActiveWithEarlierOwnedAdd(t *testing.T) {
	f := twoNicSystem()
	p := twoNicPlan()
	p.Persist = true
	p.KeepDefault = true
	foreign := RouteEntry{Dest: "172.16.0.0", Mask: "255.240.0.0", Gateway: "192.168.1.1", Interface: "192.168.1.10", Metric: "5"}
	f.beforeCmd = func(cmd string) {
		if strings.HasPrefix(cmd, "route add 172.16.0.0") {
			f.active = append(f.active, foreign)
		}
	}
	run := f.executor().Execute(p, f.confirmed(t, p))
	want := []string{"route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12 -p", "route add 172.16.0.0 mask 255.240.0.0 192.168.1.1 if 12 -p",
		"route delete 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12 -p"}
	if strings.Join(f.commands, ";") != strings.Join(want, ";") {
		t.Errorf("commands = %v", f.commands)
	}
	if !hasEntry(f.snapshot(), foreign) || hasActive(f.active, "10.0.0.0", "255.0.0.0", "192.168.1.1", "192.168.1.10") || len(f.persistent) != 0 {
		t.Errorf("table = %+v / %+v, want the foreign 172.16.0.0/12 kept and this run's 10.0.0.0/8 gone", f.active, f.persistent)
	}
	if run.Status != StatusCompensated || run.Record() != nil || run.Steps[0].State != StepUndone || run.Steps[0].Owned {
		t.Errorf("status %v, record %+v, step 0 = %v owned %v", run.Status, run.Record(), run.Steps[0].State, run.Steps[0].Owned)
	}
	if s := run.Steps[1]; s.State != StepFailed || s.Owned || !strings.Contains(s.Err.Error(), "持久化未完成") {
		t.Errorf("step 1 = %v owned %v err %v", s.State, s.Owned, s.Err)
	}
	if s := run.Steps[2]; s.Ran() {
		t.Errorf("step 2 = %v, want the run stopped", s.State)
	}
}

// TestExecuteOwnedAddWhosePersistentWriteFailsIsCompensated is the opposite
// case: the active route really is this run's (the command succeeded) but
// the persistent copy did not land. The run owns the active route, says the
// persistence is incomplete, stops, and removes its own route again.
func TestExecuteOwnedAddWhosePersistentWriteFailsIsCompensated(t *testing.T) {
	f := twoNicSystem()
	f.skipPersistent = true // `route add … -p` leaves the persistent table alone
	p := twoNicPlan()
	p.Persist = true
	p.KeepDefault = true
	p.Targets = p.Targets[:1]
	run := f.executor().Execute(p, f.confirmed(t, p))
	if run.Status != StatusCompensated || run.Record() != nil {
		t.Fatalf("status %v, record %+v", run.Status, run.Record())
	}
	s := run.Steps[0]
	if s.State != StepUndone || s.Owned || !strings.Contains(run.Err.Error(), "永久表未找到新路由") {
		t.Errorf("step = %v owned %v, err %v", s.State, s.Owned, run.Err)
	}
	want := []string{"route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12 -p", "route delete 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12 -p"}
	if strings.Join(f.commands, ";") != strings.Join(want, ";") || hasActive(f.active, "10.0.0.0", "255.0.0.0", "192.168.1.1", "192.168.1.10") {
		t.Errorf("commands = %v, table %+v", f.commands, f.active)
	}
	if !strings.Contains(run.Summary(), "撤销本次全部变更") || strings.Contains(run.Summary(), "本次未变更任何路由") {
		t.Errorf("summary = %q", run.Summary())
	}
}

// TestAdapterIdentityCheck: the identity a plan was made with must still be
// there — same adapter, same interface index, same address — before anything
// is written through it.
func TestAdapterIdentityCheck(t *testing.T) {
	eth := AdapterIdentity{Name: "以太网", GUID: "ETH-1", IfIndex: 12, IPs: []string{"192.168.1.10", "10.20.30.40"}, Masks: []string{"255.255.255.0", "255.255.0.0"}}
	wlan := AdapterIdentity{Name: "WLAN", GUID: "WLAN-1", IfIndex: 15, IPs: []string{"192.168.1.11"}, Masks: []string{"255.255.255.0"}}
	live := []AdapterIdentity{eth, wlan}
	if why := eth.Check(live, "192.168.1.10"); why != "" {
		t.Errorf("unchanged: %q", why)
	}
	// Re-plugged: the same GUID, a new index.
	replugged := eth
	replugged.IfIndex = 20
	if why := eth.Check([]AdapterIdentity{replugged, wlan}, "192.168.1.10"); !strings.Contains(why, "接口索引已由 12 变为 20") {
		t.Errorf("re-plugged: %q", why)
	}
	// Index reuse: another adapter now holds index 12 and the old one is gone.
	other := AdapterIdentity{Name: "USB 网卡", GUID: "USB-1", IfIndex: 12, IPs: []string{"192.168.1.12"}, Masks: []string{"255.255.255.0"}}
	if why := eth.Check([]AdapterIdentity{other, wlan}, ""); !strings.Contains(why, "已不存在") {
		t.Errorf("index reused: %q", why)
	}
	// The address moved (DHCP), or its mask changed.
	moved := eth
	moved.IPs = []string{"192.168.1.99", "10.20.30.40"}
	if why := eth.Check([]AdapterIdentity{moved, wlan}, "192.168.1.10"); !strings.Contains(why, "地址 192.168.1.10 已不在该网卡上") {
		t.Errorf("address moved: %q", why)
	}
	re_masked := eth
	re_masked.Masks = []string{"255.255.0.0", "255.255.0.0"}
	if why := eth.Check([]AdapterIdentity{re_masked, wlan}, "192.168.1.10"); !strings.Contains(why, "掩码已由 255.255.255.0 变为 255.255.0.0") {
		t.Errorf("mask changed: %q", why)
	}
	// Without a GUID the name is the identity; the live index is trusted
	// only when it is known.
	noGUID := AdapterIdentity{Name: "以太网", IfIndex: 12}
	if why := noGUID.Check([]AdapterIdentity{{Name: "以太网", IfIndex: 0}}, ""); why != "" {
		t.Errorf("unknown live index should not block: %q", why)
	}
	if why := noGUID.Check([]AdapterIdentity{{Name: "WLAN", IfIndex: 12}}, ""); !strings.Contains(why, "网卡 以太网 已不存在") {
		t.Errorf("renamed: %q", why)
	}
	// An empty identity checks nothing.
	if why := (AdapterIdentity{}).Check(nil, ""); why != "" {
		t.Errorf("empty identity: %q", why)
	}
}
