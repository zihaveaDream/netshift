//go:build windows

package netcfg

import (
	"context"
	"errors"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"netshift/internal/ipv6"
)

// ipv6FakeSystem replaces both IPv6 system seams for one test: the reader
// returns the scripted reading and the runner records every argument vector
// instead of starting a real process. No real API is called and no real
// program is started.
type ipv6FakeSystem struct {
	live    func(guid string) (ipv6.State, error)
	run     func(ctx context.Context, exe string, args []string) (string, error)
	reads   []string
	exe     []string
	argSets [][]string
}

func withIPv6Fake(t *testing.T, live func(string) (ipv6.State, error), run func(context.Context, string, []string) (string, error)) *ipv6FakeSystem {
	t.Helper()
	t.Setenv("SystemRoot", `C:\TestWin`)
	f := &ipv6FakeSystem{live: live, run: run}
	oldRead, oldRun := readIPv6StatePlatform, runIPv6ArgsPlatform
	readIPv6StatePlatform = func(guid string) (ipv6.State, error) {
		f.reads = append(f.reads, guid)
		if f.live == nil {
			return ipv6.State{}, errors.New("no scripted reading")
		}
		return f.live(guid)
	}
	runIPv6ArgsPlatform = func(ctx context.Context, exe string, args []string) (string, error) {
		f.exe = append(f.exe, exe)
		f.argSets = append(f.argSets, append([]string(nil), args...))
		if f.run == nil {
			return "", errors.New("runner must not be called")
		}
		return f.run(ctx, exe, args)
	}
	t.Cleanup(func() {
		readIPv6StatePlatform, runIPv6ArgsPlatform = oldRead, oldRun
	})
	return f
}

// liveStateFor returns a real-looking live reading whose identity matches
// the target, as the pre-write identity check expects.
func liveStateFor(target ipv6.Target) ipv6.State {
	return ipv6.State{
		Target: target,
		Up:     true,
		Addresses: []ipv6.Address{
			{IP: "fe80::1234", Prefix: 64, Origin: ipv6.OriginLinkLayer},
			{IP: "2001:db8::5", Prefix: 64, Origin: ipv6.OriginManual},
		},
		DNS: ipv6.DNSState{Mode: ipv6.DNSManual, Servers: []string{"2001:db8::53"}},
	}
}

func TestApplyIPv6StepRunsFixedArgsOnMatchingInterface(t *testing.T) {
	target := ipv6TestTarget()
	f := withIPv6Fake(t,
		func(guid string) (ipv6.State, error) { return liveStateFor(target), nil },
		func(ctx context.Context, exe string, args []string) (string, error) { return "", nil },
	)
	step := ipv6.Step{Kind: ipv6.StepAddAddress, Address: ipv6.Address{IP: "2001:db8::20", Prefix: 64, Origin: ipv6.OriginManual}}
	if err := ApplyIPv6Step(context.Background(), target, step); err != nil {
		t.Fatalf("ApplyIPv6Step: %v", err)
	}
	if len(f.reads) != 1 || f.reads[0] != target.GUID {
		t.Errorf("identity read = %v, want one read of %s", f.reads, target.GUID)
	}
	if len(f.exe) != 1 || f.exe[0] != `C:\TestWin\System32\netsh.exe` {
		t.Errorf("executable = %v, want the fixed system netsh", f.exe)
	}
	want := []string{"interface", "ipv6", "add", "address", "interface=以太网", "address=2001:db8::20/64", "type=manual", "store=persistent"}
	if len(f.argSets) != 1 || !reflect.DeepEqual(f.argSets[0], want) {
		t.Errorf("args = %#v, want %#v", f.argSets, want)
	}
	// The fixed program name is netsh.exe directly: never a shell.
	lowerExe := strings.ToLower(f.exe[0])
	if strings.Contains(lowerExe, "cmd.exe") || strings.Contains(lowerExe, "powershell") || strings.Contains(lowerExe, "cmd /") {
		t.Errorf("a shell executable was used: %s", f.exe[0])
	}
	if _, err := exec.LookPath(f.exe[0]); err == nil {
		t.Error("the scripted executable path must not exist on this machine")
	}
}

func TestApplyIPv6StepRefusesRenamedOrReindexedInterface(t *testing.T) {
	target := ipv6TestTarget()
	cases := []struct {
		name   string
		mutate func(*ipv6.State)
		want   string
	}{
		{"renamed", func(s *ipv6.State) { s.Name = "以太网 2" }, "重命名"},
		{"reindexed", func(s *ipv6.State) { s.Index = 99 }, "索引"},
		{"other guid", func(s *ipv6.State) { s.GUID = "0A1B2C3D-0000-0000-0000-000000000002" }, "GUID 不一致"},
		{"unknown fields", func(s *ipv6.State) { s.Target = ipv6.Target{GUID: target.GUID} }, "字段不完整"},
	}
	for _, c := range cases {
		live := liveStateFor(target)
		c.mutate(&live)
		f := withIPv6Fake(t,
			func(guid string) (ipv6.State, error) { return live, nil },
			nil,
		)
		step := ipv6.Step{Kind: ipv6.StepSetDNSAuto}
		err := ApplyIPv6Step(context.Background(), target, step)
		if err == nil {
			t.Errorf("%s: write not refused", c.name)
			continue
		}
		if !errors.Is(err, ipv6.ErrNotApplied) {
			t.Errorf("%s: error %v should mark that nothing was applied", c.name, err)
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %q missing %q", c.name, err, c.want)
		}
		if len(f.argSets) != 0 {
			t.Errorf("%s: runner called despite refusal: %v", c.name, f.argSets)
		}
	}

	// A reader failure (adapter gone, API error) refuses the write too.
	f := withIPv6Fake(t, func(guid string) (ipv6.State, error) { return ipv6.State{}, errors.New("未找到 IPv6 接口") }, nil)
	err := ApplyIPv6Step(context.Background(), target, ipv6.Step{Kind: ipv6.StepSetDNSAuto})
	if err == nil || !errors.Is(err, ipv6.ErrNotApplied) || len(f.argSets) != 0 || !strings.Contains(err.Error(), "未找到 IPv6 接口") {
		t.Errorf("reader failure: err=%v runs=%d", err, len(f.argSets))
	}
}

func TestApplyIPv6StepPermissionDeniedStopsWithoutBypass(t *testing.T) {
	target := ipv6TestTarget()
	outputs := []struct {
		out string
		err error
	}{
		{"The requested operation requires elevation (Run as administrator).", errors.New("exit status 1")},
		{"请求的操作需要提升。", errors.New("exit status 1")},
		{"Access is denied.", errors.New("exit status 1")},
		{"拒绝访问。", errors.New("exit status 1")},
	}
	for _, o := range outputs {
		f := withIPv6Fake(t,
			func(guid string) (ipv6.State, error) { return liveStateFor(target), nil },
			func(ctx context.Context, exe string, args []string) (string, error) { return o.out, o.err },
		)
		step := ipv6.Step{Kind: ipv6.StepSetDNSManual, Servers: []string{"2001:db8::54", "fd00::55"}}
		err := ApplyIPv6Step(context.Background(), target, step)
		if err == nil {
			t.Fatalf("permission refusal treated as success: %q", o.out)
		}
		if !errors.Is(err, ipv6.ErrAccessDenied) {
			t.Errorf("output %q: error %v is not classified as permission denied", o.out, err)
		}
		if !errors.Is(err, ipv6.ErrNotApplied) {
			t.Errorf("output %q: error %v should mark that nothing was applied", o.out, err)
		}
		// Only the first command was tried; no retry and no other program.
		if len(f.argSets) != 1 {
			t.Errorf("output %q: %d commands ran, want 1", o.out, len(f.argSets))
		}
		if len(f.exe) != 1 || f.exe[0] != `C:\TestWin\System32\netsh.exe` {
			t.Errorf("output %q: executables = %v", o.out, f.exe)
		}
	}
}

func TestApplyIPv6StepPartialDNSFailureIsNotMarkedNotApplied(t *testing.T) {
	target := ipv6TestTarget()
	calls := 0
	f := withIPv6Fake(t,
		func(guid string) (ipv6.State, error) { return liveStateFor(target), nil },
		func(ctx context.Context, exe string, args []string) (string, error) {
			calls++
			if calls == 1 {
				return "", nil
			}
			return "The filename, directory name, or volume label syntax is incorrect.", errors.New("exit status 1")
		},
	)
	step := ipv6.Step{Kind: ipv6.StepSetDNSManual, Servers: []string{"2001:db8::54", "fd00::55"}}
	err := ApplyIPv6Step(context.Background(), target, step)
	if err == nil {
		t.Fatal("second command failure not reported")
	}
	if errors.Is(err, ipv6.ErrNotApplied) || errors.Is(err, ipv6.ErrAccessDenied) {
		t.Errorf("partial failure must be left for rollback, got %v", err)
	}
	if !strings.Contains(err.Error(), "第 2 条命令失败") {
		t.Errorf("error = %v", err)
	}
	if len(f.argSets) != 2 || f.argSets[1][1] != "ipv6" || f.argSets[1][2] != "add" {
		t.Errorf("arg sets = %#v", f.argSets)
	}
}

func TestApplyIPv6StepValidationRefusedBeforeAnyReadOrRun(t *testing.T) {
	target := ipv6TestTarget()
	f := withIPv6Fake(t,
		func(guid string) (ipv6.State, error) { return liveStateFor(target), nil },
		nil,
	)
	badSteps := []ipv6.Step{
		{Kind: ipv6.StepAddAddress, Address: ipv6.Address{IP: "fe80::9", Prefix: 64}},
		{Kind: ipv6.StepSetDNSManual, Servers: []string{"8.8.8.8"}},
		{Kind: ipv6.StepSetDNSManual},
		{Kind: ipv6.StepSetDNSAuto, Servers: []string{"2001:db8::54"}},
		{Kind: ipv6.StepKind(42)},
	}
	for _, step := range badSteps {
		err := ApplyIPv6Step(context.Background(), target, step)
		if err == nil || !errors.Is(err, ipv6.ErrNotApplied) {
			t.Errorf("step %+v: err = %v, want ErrNotApplied", step, err)
		}
	}
	if len(f.reads) != 0 || len(f.argSets) != 0 {
		t.Errorf("invalid steps reached the system: reads=%d runs=%d", len(f.reads), len(f.argSets))
	}
	// An unsafe interface name is refused the same way.
	unsafe := ipv6TestTarget()
	unsafe.Name = "a&calc"
	if err := ApplyIPv6Step(context.Background(), unsafe, ipv6.Step{Kind: ipv6.StepSetDNSAuto}); err == nil || !errors.Is(err, ipv6.ErrNotApplied) {
		t.Errorf("unsafe name: err = %v", err)
	}
	if len(f.reads) != 0 || len(f.argSets) != 0 {
		t.Errorf("unsafe name reached the system: reads=%d runs=%d", len(f.reads), len(f.argSets))
	}
}
