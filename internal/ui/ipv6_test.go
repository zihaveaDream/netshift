package ui

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/ipv6"
	"netshift/internal/store"
	"netshift/internal/tasks"
)

// ipv6SampleState is the scripted IPv6 reading of the selected adapter
// (GUID NIC-1, 以太网): one link-local address, two manual addresses, one
// router-advertised address, a gateway and manual DNS.
func ipv6SampleState() ipv6.State {
	return ipv6.State{
		Target: ipv6.Target{GUID: "NIC-1", Index: 12, Name: "以太网"},
		Up:     true,
		Addresses: []ipv6.Address{
			{IP: "fe80::1234", Prefix: 64, Origin: ipv6.OriginLinkLayer},
			{IP: "2001:db8::5", Prefix: 64, Origin: ipv6.OriginManual},
			{IP: "2001:db8::77", Prefix: 64, Origin: ipv6.OriginRouterAdvertisement},
			{IP: "2001:db8::9", Prefix: 64, Origin: ipv6.OriginManual},
		},
		Gateways: []string{"fe80::1"},
		DNS:      ipv6.DNSState{Mode: ipv6.DNSManual, Servers: []string{"2001:db8::53"}},
	}
}

// ipv6Fake is the injected IPv6 system boundary: the reader returns state,
// the step runner simulates the machine (and can fail or lie), and the
// restore record goes through the real store in the test's temp directory
// unless a failure is scripted.
type ipv6Fake struct {
	state       ipv6.State
	readErr     error
	reads       int
	saveErr     error
	loadErr     error
	saveCalls   int
	attempted   []ipv6.Step
	succeeded   []ipv6.Step
	run         func(st *ipv6.State, step ipv6.Step, call int) error
	recordPaths []string
}

// applyIPv6StepToState simulates Windows accepting a step on state.
func applyIPv6StepToState(st *ipv6.State, step ipv6.Step) {
	switch step.Kind {
	case ipv6.StepAddAddress:
		for _, a := range st.Addresses {
			if a.IP == step.Address.IP {
				return
			}
		}
		st.Addresses = append(st.Addresses, ipv6.Address{IP: step.Address.IP, Prefix: step.Address.Prefix, Origin: ipv6.OriginManual})
	case ipv6.StepRemoveAddress:
		var kept []ipv6.Address
		for _, a := range st.Addresses {
			if a.IP != step.Address.IP {
				kept = append(kept, a)
			}
		}
		st.Addresses = kept
	case ipv6.StepSetDNSAuto:
		st.DNS = ipv6.DNSState{Mode: ipv6.DNSAuto, Servers: []string{"2001:db8::53"}}
	case ipv6.StepSetDNSManual:
		st.DNS = ipv6.DNSState{Mode: ipv6.DNSManual, Servers: append([]string(nil), step.Servers...)}
	}
}

func installIPv6Fake(t *testing.T, f *ipv6Fake) *App {
	t.Helper()
	app := headlessApp(t)
	app.version = "test"
	app.IPv6.read = func(guid string) (ipv6.State, error) {
		f.reads++
		if f.readErr != nil {
			return ipv6.State{}, f.readErr
		}
		return ipv6.CloneState(f.state), nil
	}
	app.IPv6.runStep = func(ctx context.Context, target ipv6.Target, step ipv6.Step) error {
		call := len(f.attempted)
		f.attempted = append(f.attempted, step)
		if f.run != nil {
			if err := f.run(&f.state, step, call); err != nil {
				return err
			}
			f.succeeded = append(f.succeeded, step)
			return nil
		}
		applyIPv6StepToState(&f.state, step)
		f.succeeded = append(f.succeeded, step)
		return nil
	}
	app.IPv6.saveRec = func(rec store.IPv6RestoreRecord) (string, error) {
		f.saveCalls++
		if f.saveErr != nil {
			return "", f.saveErr
		}
		path, err := app.store.SaveIPv6RestoreRecord(rec)
		if err == nil {
			f.recordPaths = append(f.recordPaths, path)
		}
		return path, err
	}
	app.IPv6.loadRec = func(path string) (store.IPv6RestoreRecord, error) {
		if f.loadErr != nil {
			return store.IPv6RestoreRecord{}, f.loadErr
		}
		return app.store.LoadIPv6RestoreRecord(path)
	}
	app.IPv6.now = func() time.Time { return time.Date(2026, 12, 15, 9, 30, 0, 0, time.UTC) }
	return app
}

func ipv6DraftAdd(t *testing.T, app *App, ip, prefix string) {
	t.Helper()
	app.IPv6.NewIP = ip
	app.IPv6.NewPrefix = prefix
	if !app.ipv6AddDraftAddress() {
		t.Fatalf("add draft %s/%s: %s", ip, prefix, app.IPv6.DraftErr)
	}
}

func ipv6StateAddress(t *testing.T, st ipv6.State, ip string) ipv6.Address {
	t.Helper()
	for _, a := range st.Addresses {
		if a.IP == ip {
			return a
		}
	}
	t.Fatalf("address %s not in state %+v", ip, st.Addresses)
	return ipv6.Address{}
}

func ipv6Texts(tt *ui.Tester) string {
	return strings.Join(tt.Texts(), "\n")
}

func TestIPv6WindowShowsReadOnlyInfoAndUnknownSource(t *testing.T) {
	f := &ipv6Fake{state: ipv6SampleState()}
	app := installIPv6Fake(t, f)
	if app.currentAdapter().GUID != "NIC-1" {
		t.Fatalf("selected adapter GUID = %q", app.currentAdapter().GUID)
	}
	if !app.loadIPv6() || !app.IPv6.Loaded {
		t.Fatalf("loadIPv6 failed: %s", app.IPv6.ReadErr)
	}
	tt := ui.NewTester(app.IPv6View, 900, 1600)
	text := ipv6Texts(tt)
	assertHoverHelp(t, tt, tr("v6.info")+"说明", "所选网卡的 IPv6 地址", "不进行任何主动探测", "也不会关闭 IPv6")
	for _, want := range []string{
		"本机 IPv6 信息",
		"以太网",
		"NIC-1",
		"fe80::1234/64",
		"2001:db8::5/64",
		"链路本地",
		"全局单播",
		"链路层地址自动",
		"路由器通告",
		"手动",
		"保留，不修改",
		"fe80::1",
		"2001:db8::53",
		"DNS 来源：手动",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("IPv6 window missing %q", want)
		}
	}
	if len(f.attempted) != 0 || f.saveCalls != 0 {
		t.Fatalf("rendering the window must not write: attempted=%d saves=%d", len(f.attempted), f.saveCalls)
	}

	// Unknown DNS source is displayed as unknown and explained; a change
	// that would touch DNS is refused, while an address-only draft still
	// previews.
	unknown := ipv6SampleState()
	unknown.DNS = ipv6.DNSState{Mode: ipv6.DNSUnknown, Servers: []string{"2001:db8::53"}}
	f = &ipv6Fake{state: unknown}
	app = installIPv6Fake(t, f)
	if !app.loadIPv6() {
		t.Fatal(app.IPv6.ReadErr)
	}
	tt = ui.NewTester(app.IPv6View, 900, 1600)
	text = ipv6Texts(tt)
	for _, want := range []string{"DNS 来源：未知", "DNS 来源未知", "不会修改 DNS"} {
		if !strings.Contains(text, want) {
			t.Errorf("unknown DNS source not shown: %q missing", want)
		}
	}
	app.IPv6.DNSChoice = ipv6DNSAutoChoice
	if app.ipv6Preview() || !strings.Contains(app.statusText(), "DNS 来源未知") {
		t.Fatalf("DNS change with unknown source not refused: status=%q preview=%+v", app.statusText(), app.IPv6.Preview)
	}
	if len(f.attempted) != 0 || f.saveCalls != 0 {
		t.Fatal("refused preview wrote or saved")
	}
	app.IPv6.DNSChoice = ipv6DNSKeepChoice
	ipv6DraftAdd(t, app, "2001:db8::20", "64")
	if !app.ipv6Preview() || app.IPv6.Preview == nil || len(app.IPv6.Preview.Steps) != 1 {
		t.Fatalf("address-only draft should preview with unknown DNS: status=%q", app.statusText())
	}
	if len(f.attempted) != 0 || f.saveCalls != 0 {
		t.Fatal("preview wrote or saved")
	}
}

func TestIPv6ToolboxHasEntry(t *testing.T) {
	app := headlessApp(t)
	tt := ui.NewTester(app.ToolboxView, 480, 1400)
	if !tt.HasText("IPv6 地址与 DNS") {
		t.Fatalf("toolbox missing IPv6 entry: %v", tt.Texts())
	}
}

func TestIPv6PreviewConfirmApplyVerifyAndRecord(t *testing.T) {
	f := &ipv6Fake{state: ipv6SampleState()}
	app := installIPv6Fake(t, f)
	if !app.loadIPv6() {
		t.Fatal(app.IPv6.ReadErr)
	}
	ipv4Before := append([]string(nil), app.currentAdapter().IPv4...)
	ipv6DraftAdd(t, app, "2001:0DB8::20", "64")
	ipv6DraftAdd(t, app, "fd00::20", "128")
	// An invalid draft address is refused and leaves the draft alone.
	app.IPv6.NewIP, app.IPv6.NewPrefix = "fe80::9", "64"
	if app.ipv6AddDraftAddress() || len(app.IPv6.DraftAdds) != 2 {
		t.Fatalf("link-local draft accepted: %+v", app.IPv6.DraftAdds)
	}
	app.IPv6.Remove[ipv6StateAddress(t, app.IPv6.State, "2001:db8::9").Key()] = true
	app.IPv6.DNSChoice = ipv6DNSManualChoice
	app.IPv6.DNSServers = "2001:db8::54, 2001:0DB8::55, 2001:db8::54"

	tt := ui.NewTester(app.IPv6View, 900, 1600)
	tt.Frame()
	if err := tt.Click("预览变更"); err != nil {
		t.Fatal(err)
	}
	if app.IPv6.Preview == nil || len(app.IPv6.Preview.Steps) != 4 {
		t.Fatalf("preview steps = %+v", app.IPv6.Preview)
	}
	if len(f.attempted) != 0 || f.saveCalls != 0 {
		t.Fatalf("preview must not write or save: attempted=%d saves=%d", len(f.attempted), f.saveCalls)
	}
	tt.Frame()
	text := ipv6Texts(tt)
	for _, want := range []string{
		"4 项待确认",
		"1. 添加手动地址 2001:db8::20/64",
		"2. 添加手动地址 fd00::20/128",
		"3. 删除手动地址 2001:db8::9/64",
		"IPv6 DNS 设为手动：2001:db8::54，2001:db8::55",
		"以上仅为预览，尚未写入",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("preview missing %q", want)
		}
	}

	beforeDNS := app.IPv6.DNSServers
	app.IPv6.DNSServers = "2001:db8::88"
	tt.Frame()
	if !tt.HasText("上次预览已失效") || tt.HasText("4 项待确认") {
		t.Error("DNS 草稿修改后仍显示旧计划")
	}
	app.IPv6.DNSServers = beforeDNS
	tt.Frame()
	// Confirm asks in a dialog; cancelling writes nothing.
	if err := tt.Click("确认并应用"); err != nil {
		t.Fatal(err)
	}
	if !app.IPv6.Confirm {
		t.Fatal("confirm dialog did not open")
	}
	tt.Frame()
	text = ipv6Texts(tt)
	for _, want := range []string{"确认应用 IPv6 变更", "网卡：以太网（IPv6 索引 12，GUID NIC-1）", "ipv6_restore", "确认应用"} {
		if !strings.Contains(text, want) {
			t.Errorf("confirmation dialog missing %q", want)
		}
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if app.IPv6.Confirm || len(f.attempted) != 0 || f.saveCalls != 0 || len(f.recordPaths) != 0 {
		t.Fatalf("cancel wrote or saved: confirm=%v attempted=%d saves=%d records=%d", app.IPv6.Confirm, len(f.attempted), f.saveCalls, len(f.recordPaths))
	}

	// Confirm for real: the record is saved and verified before the first
	// step, the steps run, the read-back verifies them.
	tt.Frame()
	if err := tt.Click("确认并应用"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("确认应用"); err != nil {
		t.Fatal(err)
	}
	if !app.IPv6.Applied || app.IPv6.Restored || app.IPv6.Preview != nil || app.IPv6.Confirm {
		t.Fatalf("apply state: applied=%v restored=%v preview=%+v confirm=%v lastErr=%q", app.IPv6.Applied, app.IPv6.Restored, app.IPv6.Preview, app.IPv6.Confirm, app.IPv6.LastErr)
	}
	if len(app.IPv6.Report) != 0 || app.IPv6.LastErr != "" {
		t.Fatalf("verified apply reported problems: report=%v err=%q", app.IPv6.Report, app.IPv6.LastErr)
	}
	if !strings.HasPrefix(app.statusText(), "✓") || !strings.Contains(app.statusText(), "已写入并回读验证") {
		t.Fatalf("status = %q", app.statusText())
	}
	if f.saveCalls != 1 || len(f.recordPaths) != 1 {
		t.Fatalf("restore record saves = %d, paths = %v", f.saveCalls, f.recordPaths)
	}
	// The record is a real checksummed file under <dir>/ipv6_restore and
	// holds the frozen before state and the steps, read back verified.
	recPath := f.recordPaths[0]
	if !strings.HasPrefix(recPath, app.store.IPv6RestoresPath()+string(os.PathSeparator)) {
		t.Errorf("record path = %s", recPath)
	}
	rec, err := app.store.LoadIPv6RestoreRecord(recPath)
	if err != nil {
		t.Fatalf("saved restore record does not verify: %v", err)
	}
	if rec.Before.DNS.Mode != ipv6.DNSManual || len(rec.Before.Addresses) != 4 || len(rec.Steps) != 4 {
		t.Errorf("record content = %+v", rec)
	}
	if ipv6StateAddress(t, rec.Before, "2001:db8::9").Prefix != 64 {
		t.Error("record before state does not hold the removed address")
	}
	if app.IPv6.RecordPath != recPath {
		t.Errorf("UI record path = %q, want %q", app.IPv6.RecordPath, recPath)
	}
	// The machine reading (fake) matches what was asked: addresses, DNS,
	// and the protected addresses untouched.
	if len(f.attempted) != 4 || len(f.succeeded) != 4 {
		t.Fatalf("attempted=%d succeeded=%d", len(f.attempted), len(f.succeeded))
	}
	if err := checkIPv6StateAfterApply(f.state); err != nil {
		t.Fatal(err)
	}
	// The page now shows the read-back state, and the applied draft is gone.
	if app.IPv6.State.DNS.Mode != ipv6.DNSManual || len(app.IPv6.State.DNS.Servers) != 2 {
		t.Errorf("shown DNS after apply = %+v", app.IPv6.State.DNS)
	}
	if len(app.IPv6.DraftAdds) != 0 || len(app.IPv6.Remove) != 0 || app.IPv6.DNSChoice != ipv6DNSKeepChoice {
		t.Errorf("draft not cleared after verified apply: %+v", app.IPv6)
	}
	// IPv4 is a separate page: its adapter data, form and list stay as they
	// were, and no IPv6 step named anything IPv4.
	if got := app.currentAdapter().IPv4; len(got) != len(ipv4Before) || got[0] != ipv4Before[0] {
		t.Errorf("IPv4 adapter data changed: %v", got)
	}
	for _, step := range f.succeeded {
		if strings.Contains(step.String(), "192.168") {
			t.Errorf("an IPv6 step carried an IPv4 address: %s", step)
		}
	}
	tt.Frame()
	text = ipv6Texts(tt)
	for _, want := range []string{"fd00::20/128", "已回读验证变更", "最近一次恢复记录：" + recPath} {
		if !strings.Contains(text, want) {
			t.Errorf("post-apply view missing %q", want)
		}
	}
}

func checkIPv6StateAfterApply(st ipv6.State) error {
	want := map[string]ipv6.Origin{
		"fe80::1234":   ipv6.OriginLinkLayer,
		"2001:db8::5":  ipv6.OriginManual,
		"2001:db8::77": ipv6.OriginRouterAdvertisement,
		"2001:db8::20": ipv6.OriginManual,
		"fd00::20":     ipv6.OriginManual,
	}
	if len(st.Addresses) != len(want) {
		return errors.New("address count after apply = " + strings.Join(ipv6AddressTexts(st), ", "))
	}
	for _, a := range st.Addresses {
		origin, ok := want[a.IP]
		if !ok {
			return errors.New("unexpected address after apply: " + a.String())
		}
		if origin != a.Origin {
			return errors.New("address origin changed: " + a.String())
		}
	}
	if st.DNS.Mode != ipv6.DNSManual || len(st.DNS.Servers) != 2 || st.DNS.Servers[0] != "2001:db8::54" || st.DNS.Servers[1] != "2001:db8::55" {
		return errors.New("DNS after apply = " + st.DNS.StateLabel())
	}
	return nil
}

func ipv6AddressTexts(st ipv6.State) []string {
	out := make([]string, 0, len(st.Addresses))
	for _, a := range st.Addresses {
		out = append(out, a.String())
	}
	return out
}

func TestIPv6PreviewRefusesUnknownOriginAndStaleSelection(t *testing.T) {
	state := ipv6SampleState()
	state.Addresses = append(state.Addresses, ipv6.Address{IP: "2001:db8::aa", Prefix: 64, Origin: ipv6.OriginUnknown})
	f := &ipv6Fake{state: state}
	app := installIPv6Fake(t, f)
	if !app.loadIPv6() {
		t.Fatal(app.IPv6.ReadErr)
	}
	unknownAddr := ipv6StateAddress(t, app.IPv6.State, "2001:db8::aa")
	// The toggle itself refuses anything not known manual.
	app.ipv6ToggleRemove(unknownAddr)
	if !strings.Contains(app.statusText(), "只有手动地址") || len(app.IPv6.Remove) != 0 {
		t.Fatalf("unknown-origin toggle accepted: %q %v", app.statusText(), app.IPv6.Remove)
	}
	// Even a forced selection is refused at preview with the unknown field
	// named, and nothing is written or saved.
	app.IPv6.Remove[unknownAddr.Key()] = true
	if app.ipv6Preview() || !strings.Contains(app.statusText(), "来源未知") {
		t.Fatalf("unknown-origin removal not refused: %q", app.statusText())
	}
	if app.IPv6.Preview != nil || len(f.attempted) != 0 || f.saveCalls != 0 {
		t.Fatal("refused preview prepared a write")
	}

	// A removal mark whose address vanished from the fresh read is an
	// error, never silently dropped.
	app.IPv6.Remove = map[string]bool{"2001:db8::5/64": true}
	f.state.Addresses = []ipv6.Address{{IP: "fe80::1234", Prefix: 64, Origin: ipv6.OriginLinkLayer}}
	if app.ipv6Preview() || !strings.Contains(app.statusText(), "已不在当前读取结果中") {
		t.Fatalf("stale removal mark not refused: %q", app.statusText())
	}
	if app.IPv6.Preview != nil || len(f.attempted) != 0 || f.saveCalls != 0 {
		t.Fatal("stale removal mark prepared a write")
	}
}

func TestIPv6ApplyRefusesRenameExternalChangeAndMismatch(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*ipv6.State)
		want   string
	}{
		{"renamed", func(s *ipv6.State) { s.Name = "以太网 2" }, "重命名"},
		{"reindexed", func(s *ipv6.State) { s.Index = 99 }, "索引"},
		{"other guid", func(s *ipv6.State) { s.GUID = "NIC-2" }, "GUID 不一致"},
		{"address appeared", func(s *ipv6.State) {
			s.Addresses = append(s.Addresses, ipv6.Address{IP: "2001:db8::30", Prefix: 64, Origin: ipv6.OriginManual})
		}, "外部修改"},
		{"manual prefix changed", func(s *ipv6.State) {
			for i := range s.Addresses {
				if s.Addresses[i].IP == "2001:db8::5" {
					s.Addresses[i].Prefix = 56
				}
			}
		}, "外部修改"},
		{"address origin changed", func(s *ipv6.State) {
			for i := range s.Addresses {
				if s.Addresses[i].IP == "2001:db8::77" {
					s.Addresses[i].Origin = ipv6.OriginManual
				}
			}
		}, "外部修改"},
		{"dns servers changed", func(s *ipv6.State) { s.DNS.Servers = []string{"2001:db8::99"} }, "外部修改"},
		{"link went down", func(s *ipv6.State) { s.Up = false }, "外部修改"},
	}
	for _, c := range cases {
		f := &ipv6Fake{state: ipv6SampleState()}
		app := installIPv6Fake(t, f)
		if !app.loadIPv6() {
			t.Fatal(app.IPv6.ReadErr)
		}
		ipv6DraftAdd(t, app, "2001:db8::20", "64")
		if !app.ipv6Preview() || app.IPv6.Preview == nil {
			t.Fatalf("%s: preview failed: %s", c.name, app.statusText())
		}
		c.mutate(&f.state)
		app.applyIPv6Preview()
		if len(f.attempted) != 0 || f.saveCalls != 0 {
			t.Errorf("%s: wrote or saved despite refusal: attempted=%d saves=%d", c.name, len(f.attempted), f.saveCalls)
		}
		if app.IPv6.Applied || app.IPv6.Restored {
			t.Errorf("%s: refused apply marked applied/restored", c.name)
		}
		if !strings.Contains(app.IPv6.LastErr, c.want) || !strings.HasPrefix(app.statusText(), "✗") {
			t.Errorf("%s: err=%q status=%q, want %q", c.name, app.IPv6.LastErr, app.statusText(), c.want)
		}
		if len(f.recordPaths) != 0 {
			t.Errorf("%s: refused apply left a restore record: %v", c.name, f.recordPaths)
		}
	}
}

func TestIPv6ApplyRefusesDraftEditedAfterPreview(t *testing.T) {
	f := &ipv6Fake{state: ipv6SampleState()}
	app := installIPv6Fake(t, f)
	if !app.loadIPv6() {
		t.Fatal(app.IPv6.ReadErr)
	}
	ipv6DraftAdd(t, app, "2001:db8::20", "64")
	if !app.ipv6Preview() || app.IPv6.Preview == nil {
		t.Fatal(app.statusText())
	}
	// The DNS text is edited after the preview without re-previewing.
	app.IPv6.DNSChoice = ipv6DNSManualChoice
	app.IPv6.DNSServers = "2001:db8::54"
	app.applyIPv6Preview()
	if len(f.attempted) != 0 || f.saveCalls != 0 {
		t.Fatalf("stale preview applied: attempted=%d saves=%d", len(f.attempted), f.saveCalls)
	}
	if app.IPv6.Preview != nil || !strings.Contains(app.IPv6.LastErr, "草稿在预览之后已修改") {
		t.Fatalf("stale preview not cleared or not reported: %+v %q", app.IPv6.Preview, app.IPv6.LastErr)
	}
	// Toggling an address mark also drops the preview.
	if !app.ipv6Preview() {
		t.Fatalf("re-preview failed: %s", app.statusText())
	}
	app.ipv6ToggleRemove(ipv6StateAddress(t, app.IPv6.State, "2001:db8::5"))
	if app.IPv6.Preview != nil {
		t.Error("draft edit kept the stale preview")
	}
	// A preview requires the preview command: applying without one writes
	// nothing.
	app.applyIPv6Preview()
	if len(f.attempted) != 0 || f.saveCalls != 0 || !strings.Contains(app.statusText(), "没有待确认") {
		t.Fatalf("apply without preview wrote: %q", app.statusText())
	}
}

func TestIPv6ApplySharesSchedulerKeyWithIPv4Apply(t *testing.T) {
	f := &ipv6Fake{state: ipv6SampleState()}
	app := installIPv6Fake(t, f)
	if !app.loadIPv6() {
		t.Fatal(app.IPv6.ReadErr)
	}
	ipv6DraftAdd(t, app, "2001:db8::20", "64")
	if !app.ipv6Preview() {
		t.Fatal(app.statusText())
	}
	// The IPv4 apply path holds the adapter's key (its GUID, lower case).
	held, err := app.Apply.tasks.Begin(tasks.Key("nic-1"), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	app.applyIPv6Preview()
	if len(f.attempted) != 0 || f.saveCalls != 0 {
		t.Fatalf("busy adapter written: attempted=%d saves=%d", len(f.attempted), f.saveCalls)
	}
	if !strings.Contains(app.IPv6.LastErr, "正在执行其他任务") || !strings.Contains(app.statusText(), "未写入") {
		t.Fatalf("busy refusal not reported: %q %q", app.IPv6.LastErr, app.statusText())
	}
	if _, still := app.Apply.tasks.Active(tasks.Key("nic-1")); !still {
		t.Fatal("the IPv4 task lost its key")
	}
	if app.IPv6.Preview == nil {
		t.Fatal("busy refusal dropped the preview before the user could retry")
	}
	app.Apply.tasks.End(held)
	// Retry after the other task ends: one task held and released.
	app.applyIPv6Preview()
	if app.Apply.tasks.Count() != 0 {
		t.Fatalf("scheduler tasks left active: %d", app.Apply.tasks.Count())
	}
	if !app.IPv6.Applied || len(f.attempted) != 1 {
		t.Fatalf("retry after busy did not apply: applied=%v attempted=%d status=%q", app.IPv6.Applied, len(f.attempted), app.statusText())
	}
}

func TestIPv6ApplyRefusesWhenRestoreRecordCannotBeSavedOrRead(t *testing.T) {
	// Save failure: nothing is written.
	f := &ipv6Fake{state: ipv6SampleState(), saveErr: errors.New("磁盘写入失败")}
	app := installIPv6Fake(t, f)
	if !app.loadIPv6() {
		t.Fatal(app.IPv6.ReadErr)
	}
	ipv6DraftAdd(t, app, "2001:db8::20", "64")
	if !app.ipv6Preview() {
		t.Fatal(app.statusText())
	}
	app.applyIPv6Preview()
	if len(f.attempted) != 0 || f.saveCalls != 1 {
		t.Fatalf("save failure still wrote: attempted=%d saves=%d", len(f.attempted), f.saveCalls)
	}
	if !strings.Contains(app.IPv6.LastErr, "保存 IPv6 恢复记录失败") || !strings.Contains(app.IPv6.LastErr, "未写入") {
		t.Fatalf("save failure not reported: %q", app.IPv6.LastErr)
	}
	if app.IPv6.Applied {
		t.Error("save failure marked applied")
	}

	// Read-back verification failure: nothing is written.
	f = &ipv6Fake{state: ipv6SampleState(), loadErr: errors.New("校验和不符，恢复记录内容已改变")}
	app = installIPv6Fake(t, f)
	if !app.loadIPv6() {
		t.Fatal(app.IPv6.ReadErr)
	}
	ipv6DraftAdd(t, app, "2001:db8::20", "64")
	if !app.ipv6Preview() {
		t.Fatal(app.statusText())
	}
	app.applyIPv6Preview()
	if len(f.attempted) != 0 || f.saveCalls != 1 {
		t.Fatalf("record read-back failure still wrote: attempted=%d saves=%d", len(f.attempted), f.saveCalls)
	}
	if !strings.Contains(app.IPv6.LastErr, "回读校验失败") || !strings.Contains(app.IPv6.LastErr, "未写入") {
		t.Fatalf("read-back failure not reported: %q", app.IPv6.LastErr)
	}

	// A record that reads back with different content: refused too.
	f = &ipv6Fake{state: ipv6SampleState()}
	app = installIPv6Fake(t, f)
	if !app.loadIPv6() {
		t.Fatal(app.IPv6.ReadErr)
	}
	ipv6DraftAdd(t, app, "2001:db8::20", "64")
	if !app.ipv6Preview() {
		t.Fatal(app.statusText())
	}
	app.IPv6.loadRec = func(path string) (store.IPv6RestoreRecord, error) {
		rec, err := app.store.LoadIPv6RestoreRecord(path)
		if err != nil {
			return rec, err
		}
		rec.Steps = []ipv6.Step{{Kind: ipv6.StepSetDNSAuto}}
		return rec, nil
	}
	app.applyIPv6Preview()
	if len(f.attempted) != 0 || f.saveCalls != 1 || !strings.Contains(app.IPv6.LastErr, "回读内容与预览不一致") {
		t.Fatalf("record mismatch: attempted=%d saves=%d err=%q", len(f.attempted), f.saveCalls, app.IPv6.LastErr)
	}
}

func TestIPv6PermissionDeniedReportsAndDoesNotWriteOrBypass(t *testing.T) {
	f := &ipv6Fake{
		state: ipv6SampleState(),
		run: func(st *ipv6.State, step ipv6.Step, call int) error {
			return errors.Join(ipv6.ErrNotApplied, ipv6.ErrAccessDenied, errors.New("请求的操作需要提升。"))
		},
	}
	app := installIPv6Fake(t, f)
	if !app.loadIPv6() {
		t.Fatal(app.IPv6.ReadErr)
	}
	ipv6DraftAdd(t, app, "2001:db8::20", "64")
	if !app.ipv6Preview() {
		t.Fatal(app.statusText())
	}
	app.applyIPv6Preview()
	if len(f.attempted) != 1 || len(f.succeeded) != 0 {
		t.Fatalf("permission refusal: attempted=%d succeeded=%d", len(f.attempted), len(f.succeeded))
	}
	if app.IPv6.Applied || app.IPv6.Restored {
		t.Error("permission refusal marked applied or restored")
	}
	last := app.IPv6.LastErr
	if !strings.Contains(last, "权限不足") || !strings.Contains(last, "不请求提权") || !strings.Contains(last, "无需回滚") {
		t.Fatalf("permission refusal not reported: %q", last)
	}
	// No rollback command was tried after the refusal (no extra attempts).
	if len(f.attempted) != 1 {
		t.Errorf("permission refusal tried more commands: %v", f.attempted)
	}
	// The record was still saved before the attempt, for audit.
	if f.saveCalls != 1 || len(f.recordPaths) != 1 {
		t.Errorf("restore record saves = %d", f.saveCalls)
	}
	// The draft is kept so the user can retry after elevating themselves.
	if len(app.IPv6.DraftAdds) != 1 {
		t.Errorf("draft lost after permission refusal: %+v", app.IPv6.DraftAdds)
	}
}

func TestIPv6StepFailureMidwayRollsBackFromRecord(t *testing.T) {
	f := &ipv6Fake{state: ipv6SampleState()}
	f.run = func(st *ipv6.State, step ipv6.Step, call int) error {
		if step.Kind == ipv6.StepRemoveAddress && call == 1 {
			return errors.New("模拟删除命令失败")
		}
		applyIPv6StepToState(st, step)
		return nil
	}
	app := installIPv6Fake(t, f)
	if !app.loadIPv6() {
		t.Fatal(app.IPv6.ReadErr)
	}
	before := ipv6.CloneState(app.IPv6.State)
	ipv6DraftAdd(t, app, "2001:db8::20", "64")
	app.ipv6ToggleRemove(ipv6StateAddress(t, app.IPv6.State, "2001:db8::9"))
	if !app.ipv6Preview() || len(app.IPv6.Preview.Steps) != 2 {
		t.Fatalf("preview: %s", app.statusText())
	}
	app.applyIPv6Preview()
	if !app.IPv6.Restored || app.IPv6.Applied {
		t.Fatalf("midway failure not marked restored: applied=%v restored=%v err=%q status=%q", app.IPv6.Applied, app.IPv6.Restored, app.IPv6.LastErr, app.statusText())
	}
	if !strings.HasPrefix(app.statusText(), "⚠") || !strings.Contains(app.statusText(), "已按恢复记录回滚") || !strings.Contains(app.IPv6.LastErr, "第 2 步") {
		t.Fatalf("midway rollback not reported: err=%q status=%q", app.IPv6.LastErr, app.statusText())
	}
	// Forward: add 20 (ok), remove 9 (failed). Rollback from the record:
	// 地址 9 仍在，跳过重复添加；仅撤销实际写入的地址 20。
	wantAttempts := []ipv6.StepKind{ipv6.StepAddAddress, ipv6.StepRemoveAddress, ipv6.StepRemoveAddress}
	if len(f.attempted) != len(wantAttempts) {
		t.Fatalf("attempted = %v", f.attempted)
	}
	for i, k := range wantAttempts {
		if f.attempted[i].Kind != k {
			t.Errorf("attempt %d kind = %s, want %s", i, f.attempted[i].Kind, k)
		}
	}
	if f.attempted[2].Address.IP != "2001:db8::20" {
		t.Errorf("rollback did not remove the added address: %v", f.attempted[2])
	}
	// The read-back state is the before state again.
	if !ipv6.SameConfig(before, app.IPv6.State) || app.IPv6.State.Name != before.Name {
		t.Errorf("state after rollback = %+v, want %+v", app.IPv6.State, before)
	}
	// The restore record is a real verified file.
	if len(f.recordPaths) != 1 {
		t.Fatalf("records = %v", f.recordPaths)
	}
	rec, err := app.store.LoadIPv6RestoreRecord(f.recordPaths[0])
	if err != nil || len(rec.Steps) != 2 {
		t.Fatalf("record = %+v, err %v", rec, err)
	}
}

func TestIPv6PartialDNSFailureRollsBack(t *testing.T) {
	f := &ipv6Fake{state: ipv6SampleState()}
	f.run = func(st *ipv6.State, step ipv6.Step, call int) error {
		if call == 0 {
			// The step wrote the first server, then its second command
			// failed: a plain error (not ErrNotApplied) means the step may
			// have partially applied and must be rolled back.
			st.DNS = ipv6.DNSState{Mode: ipv6.DNSManual, Servers: []string{"2001:db8::54"}}
			return errors.New("第 2 条命令失败：模拟第二条 DNS 命令失败")
		}
		applyIPv6StepToState(st, step)
		return nil
	}
	app := installIPv6Fake(t, f)
	if !app.loadIPv6() {
		t.Fatal(app.IPv6.ReadErr)
	}
	app.IPv6.DNSChoice = ipv6DNSManualChoice
	app.IPv6.DNSServers = "2001:db8::54, fd00::55"
	if !app.ipv6Preview() || len(app.IPv6.Preview.Steps) != 1 || app.IPv6.Preview.Steps[0].Kind != ipv6.StepSetDNSManual {
		t.Fatalf("preview: %s", app.statusText())
	}
	app.applyIPv6Preview()
	if !app.IPv6.Restored || app.IPv6.Applied {
		t.Fatalf("partial DNS failure not rolled back: applied=%v restored=%v err=%q", app.IPv6.Applied, app.IPv6.Restored, app.IPv6.LastErr)
	}
	// Rollback restored the recorded manual DNS list.
	if app.IPv6.State.DNS.Mode != ipv6.DNSManual || len(app.IPv6.State.DNS.Servers) != 1 || app.IPv6.State.DNS.Servers[0] != "2001:db8::53" {
		t.Errorf("DNS after rollback = %+v", app.IPv6.State.DNS)
	}
	if len(f.attempted) != 2 || f.attempted[1].Kind != ipv6.StepSetDNSManual || f.attempted[1].Servers[0] != "2001:db8::53" {
		t.Errorf("rollback attempts = %+v", f.attempted)
	}
	if !strings.Contains(app.IPv6.LastErr, "第 1 步") || !strings.Contains(app.IPv6.LastErr, "已按恢复记录回滚") {
		t.Errorf("partial DNS failure report = %q", app.IPv6.LastErr)
	}
}

func TestIPv6ReadbackMismatchKeepsUnownedPrefix(t *testing.T) {
	f := &ipv6Fake{state: ipv6SampleState()}
	f.run = func(st *ipv6.State, step ipv6.Step, call int) error {
		if call == 0 && step.Kind == ipv6.StepAddAddress {
			// The write "succeeded" but the read-back shows the wrong prefix.
			st.Addresses = append(st.Addresses, ipv6.Address{IP: "2001:db8::20", Prefix: 56, Origin: ipv6.OriginManual})
			return nil
		}
		applyIPv6StepToState(st, step)
		return nil
	}
	app := installIPv6Fake(t, f)
	if !app.loadIPv6() {
		t.Fatal(app.IPv6.ReadErr)
	}
	before := ipv6.CloneState(app.IPv6.State)
	ipv6DraftAdd(t, app, "2001:db8::20", "64")
	if !app.ipv6Preview() {
		t.Fatal(app.statusText())
	}
	app.applyIPv6Preview()
	if app.IPv6.Restored || app.IPv6.Applied {
		t.Fatalf("前缀变化时不应报告成功：applied=%v restored=%v err=%q", app.IPv6.Applied, app.IPv6.Restored, app.IPv6.LastErr)
	}
	if !strings.Contains(app.IPv6.LastErr, "回读验证不一致") || !strings.Contains(app.IPv6.LastErr, "前缀回读为 /56") || !strings.Contains(app.IPv6.LastErr, "请手动核对") {
		t.Fatalf("mismatch report = %q", app.IPv6.LastErr)
	}
	if len(app.IPv6.Report) == 0 || !strings.Contains(app.IPv6.Report[0], "新增地址 2001:db8::20 的前缀回读为 /56，预期 /64") {
		t.Errorf("report = %v", app.IPv6.Report)
	}
	if ipv6.SameConfig(before, app.IPv6.State) || ipv6StateAddress(t, app.IPv6.State, "2001:db8::20").Prefix != 56 {
		t.Errorf("未保留当前 /56 地址：%+v", app.IPv6.State.Addresses)
	}
	if len(f.attempted) != 1 || !strings.Contains(strings.Join(app.IPv6.Report, " "), "保留现场") {
		t.Errorf("rollback attempts = %+v", f.attempted)
	}
}

func TestIPv6RollbackFailureReported(t *testing.T) {
	f := &ipv6Fake{state: ipv6SampleState()}
	f.run = func(st *ipv6.State, step ipv6.Step, call int) error {
		if call == 0 {
			applyIPv6StepToState(st, step)
			return errors.New("模拟已写入后发生错误")
		}
		return errors.New("模拟回滚命令失败")
	}
	app := installIPv6Fake(t, f)
	if !app.loadIPv6() {
		t.Fatal(app.IPv6.ReadErr)
	}
	ipv6DraftAdd(t, app, "2001:db8::20", "64")
	if !app.ipv6Preview() {
		t.Fatal(app.statusText())
	}
	app.applyIPv6Preview()
	if app.IPv6.Applied || app.IPv6.Restored {
		t.Fatalf("failed rollback marked applied/restored: applied=%v restored=%v", app.IPv6.Applied, app.IPv6.Restored)
	}
	if !strings.HasPrefix(app.statusText(), "✗") || !strings.Contains(app.IPv6.LastErr, "回滚未完全成功") || !strings.Contains(app.IPv6.LastErr, "请手动核对") {
		t.Fatalf("rollback failure not reported: err=%q status=%q", app.IPv6.LastErr, app.statusText())
	}
	if !strings.Contains(app.IPv6.LastNotice, "回滚未完全成功") || !strings.Contains(app.IPv6.LastNotice, f.recordPaths[0]) {
		t.Errorf("notice = %q, record path %v", app.IPv6.LastNotice, f.recordPaths)
	}
	report := strings.Join(app.IPv6.Report, "\n")
	for _, want := range []string{"回滚第 1 步", "模拟回滚命令失败", "仍存在本次变更的地址 2001:db8::20/64"} {
		if !strings.Contains(report, want) {
			t.Errorf("report missing %q:\n%s", want, report)
		}
	}
	// The shown state is the truthful read-back, not the intended one.
	found := false
	for _, a := range app.IPv6.State.Addresses {
		if a.IP == "2001:db8::20" && a.Prefix == 64 {
			found = true
		}
	}
	if !found {
		t.Errorf("state does not show the read-back: %+v", app.IPv6.State.Addresses)
	}
	if len(f.recordPaths) != 1 {
		t.Errorf("no restore record kept for manual recovery: %v", f.recordPaths)
	}
}

func TestIPv6ReadFailureDoesNotPlanOrWrite(t *testing.T) {
	f := &ipv6Fake{readErr: errors.New("GetAdaptersAddresses(AF_INET6)：拒绝访问")}
	app := installIPv6Fake(t, f)
	if app.loadIPv6() || app.IPv6.Loaded {
		t.Fatal("failed read marked loaded")
	}
	if !strings.Contains(app.IPv6.ReadErr, "读取 IPv6 信息失败") || len(app.IPv6.State.Addresses) != 0 {
		t.Fatalf("read failure = %q, state %+v", app.IPv6.ReadErr, app.IPv6.State)
	}
	ipv6DraftAdd(t, app, "2001:db8::20", "64")
	if app.ipv6Preview() || app.IPv6.Preview != nil {
		t.Fatal("preview planned against a failed read")
	}
	if len(f.attempted) != 0 || f.saveCalls != 0 {
		t.Fatal("failed read led to a write")
	}
	tt := ui.NewTester(app.IPv6View, 900, 1600)
	if text := ipv6Texts(tt); !strings.Contains(text, "读取 IPv6 信息失败：GetAdaptersAddresses(AF_INET6)：拒绝访问") {
		t.Errorf("view does not show the read failure: %s", text)
	}
}

func TestIPv6AddDraftAddressRefusesBadInput(t *testing.T) {
	f := &ipv6Fake{state: ipv6SampleState()}
	app := installIPv6Fake(t, f)
	if !app.loadIPv6() {
		t.Fatal(app.IPv6.ReadErr)
	}
	bad := []struct{ ip, prefix, want string }{
		{"2001:db8::20", "abc", "前缀长度应为"},
		{"2001:db8::20", "0", "前缀长度"},
		{"2001:db8::20", "129", "前缀长度"},
		{"fe80::20", "64", "仅支持全局单播"},
		{"::1", "128", "仅支持全局单播"},
		{"192.168.1.20", "64", "仅支持原生 IPv6"},
		{"2001:db8::5", "64", "已存在"},
		{"", "64", "不能为空"},
	}
	for _, c := range bad {
		app.IPv6.NewIP, app.IPv6.NewPrefix = c.ip, c.prefix
		if app.ipv6AddDraftAddress() || len(app.IPv6.DraftAdds) != 0 {
			t.Errorf("input %q/%q accepted", c.ip, c.prefix)
		}
		if !strings.Contains(app.IPv6.DraftErr, c.want) {
			t.Errorf("input %q/%q error = %q, want containing %q", c.ip, c.prefix, app.IPv6.DraftErr, c.want)
		}
	}
	// Default prefix 64 when the prefix field is left blank.
	app.IPv6.NewIP, app.IPv6.NewPrefix = "2001:0DB8::20", ""
	if !app.ipv6AddDraftAddress() || app.IPv6.DraftAdds[0].String() != "2001:db8::20/64" {
		t.Fatalf("default prefix draft = %+v (%s)", app.IPv6.DraftAdds, app.IPv6.DraftErr)
	}
	// The same address twice in the draft is refused.
	app.IPv6.NewIP, app.IPv6.NewPrefix = "2001:0db8::20", "64"
	if app.ipv6AddDraftAddress() || len(app.IPv6.DraftAdds) != 1 || !strings.Contains(app.IPv6.DraftErr, "草稿中已有") {
		t.Fatalf("duplicate draft accepted: %+v %q", app.IPv6.DraftAdds, app.IPv6.DraftErr)
	}
	// Remove it from the draft.
	app.ipv6RemoveDraftAddress(app.IPv6.DraftAdds[0])
	if len(app.IPv6.DraftAdds) != 0 {
		t.Errorf("draft removal failed: %+v", app.IPv6.DraftAdds)
	}
}
