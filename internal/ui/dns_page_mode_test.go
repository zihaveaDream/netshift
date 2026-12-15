package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"netshift/internal/configsvc"
	"netshift/internal/model"
	"netshift/internal/netcfg"
)

// TestCoordinatorDNSPageModeRegression is the coordinator's DNS-page mode
// regression under its own name: explicit keep submits nothing, auto ignores
// residual rows, and manual empty stays a manual target.
func TestCoordinatorDNSPageModeRegression(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode model.Mode
		rows []AddressRow
	}{
		{"keep", model.ModeKeep, []AddressRow{{Value: "192.0.2.77"}}},
		{"auto-with-residual", model.ModeAuto, []AddressRow{{Value: "192.0.2.77"}}},
		{"manual-empty", model.ModeManual, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := headlessApp(t)
			ad := appliedEth()
			ad.DNSMode = netcfg.DNSConfig{Mode: model.ModeManual, Servers: ad.DNS}
			useAdapters(app, []netcfg.Adapter{ad})
			app.Apply.live = func() ([]netcfg.Adapter, error) { return []netcfg.Adapter{ad}, nil }
			got := make(chan applyJob, 1)
			app.Apply.confirm = func(j applyJob) { got <- j }
			app.Form.DNSMode = tc.mode
			app.Adv.Tab = 2
			app.Adv.DNS = tc.rows
			app.advancedApply(true)
			waitIdle(t, app)
			select {
			case j := <-got:
				r := j.plan.Request
				if tc.mode == model.ModeKeep || r.ResolveDNS() != tc.mode || r.ResolveAddress() != model.ModeKeep {
					t.Errorf("DNS page plan: want %s, got %s", tc.mode, r.ResolveDNS())
				}
				if r.ResolveMetric() != model.ModeKeep || j.plan.Target.Scope != configsvc.ScopeDNS {
					t.Errorf("DNS page wrote outside scope: metric=%s scope=%v", r.ResolveMetric(), j.plan.Target.Scope)
				}
			default:
				if tc.mode != model.ModeKeep {
					t.Errorf("no plan: %s", app.statusText())
				}
			}
		})
	}
}

// TestDNSPageExplicitModePlansAndCommands covers all four page modes with
// explicit forms, plus the legacy fallback (only ModeLegacy resolves from the
// list), checking the frozen request and the static command lines without
// running anything.
func TestDNSPageExplicitModePlansAndCommands(t *testing.T) {
	cases := []struct {
		name     string
		mode     model.Mode
		rows     []AddressRow
		wantPlan bool
		wantMode model.Mode
		wantDNS  []string
		check    func(t *testing.T, req netcfg.Request)
	}{
		{
			name: "keep", mode: model.ModeKeep, rows: []AddressRow{{Value: "203.0.113.77"}},
			wantPlan: false,
		},
		{
			name: "auto-with-residual", mode: model.ModeAuto, rows: []AddressRow{{Value: "203.0.113.77"}},
			wantPlan: true, wantMode: model.ModeAuto,
			check: func(t *testing.T, req netcfg.Request) {
				cmds, err := netcfg.DNSCommands(req)
				if err != nil || len(cmds) != 1 || !strings.Contains(cmds[0], "source=dhcp") || len(req.DNS) != 0 {
					t.Fatalf("auto commands = %v %v req.DNS=%v", cmds, err, req.DNS)
				}
				all, err := netcfg.Commands(req)
				if err != nil || strings.Join(all, "|") != strings.Join(cmds, "|") {
					t.Fatalf("auto touched more than DNS: all=%v dns=%v err=%v", all, cmds, err)
				}
			},
		},
		{
			name: "manual-empty", mode: model.ModeManual, rows: nil,
			wantPlan: true, wantMode: model.ModeManual,
			check: func(t *testing.T, req netcfg.Request) {
				cmds, err := netcfg.DNSCommands(req)
				if err != nil || len(cmds) != 1 || !strings.Contains(cmds[0], "source=static addr=none") || strings.Contains(cmds[0], "source=dhcp") {
					t.Fatalf("manual empty commands = %v %v", cmds, err)
				}
				all, err := netcfg.Commands(req)
				if err != nil || strings.Join(all, "|") != strings.Join(cmds, "|") {
					t.Fatalf("manual empty touched more than DNS: all=%v dns=%v err=%v", all, cmds, err)
				}
			},
		},
		{
			name: "manual-values", mode: model.ModeManual, rows: []AddressRow{{Value: "203.0.113.53"}, {Value: "203.0.113.54"}},
			wantPlan: true, wantMode: model.ModeManual, wantDNS: []string{"203.0.113.53", "203.0.113.54"},
			check: func(t *testing.T, req netcfg.Request) {
				cmds, err := netcfg.DNSCommands(req)
				if err != nil || len(cmds) != 2 || !strings.Contains(cmds[0], "static 203.0.113.53") ||
					!strings.Contains(cmds[1], "203.0.113.54") {
					t.Fatalf("manual commands = %v %v", cmds, err)
				}
				all, err := netcfg.Commands(req)
				if err != nil || strings.Join(all, "|") != strings.Join(cmds, "|") {
					t.Fatalf("manual values touched more than DNS: all=%v dns=%v err=%v", all, cmds, err)
				}
			},
		},
		// Legacy form (no recorded mode) keeps the old list-based semantics.
		{
			name: "legacy-empty", mode: model.ModeLegacy, rows: nil,
			wantPlan: true, wantMode: model.ModeAuto,
			check: func(t *testing.T, req netcfg.Request) {
				cmds, err := netcfg.DNSCommands(req)
				if err != nil || len(cmds) != 1 || !strings.Contains(cmds[0], "source=dhcp") {
					t.Fatalf("legacy empty commands = %v %v", cmds, err)
				}
			},
		},
		{
			name: "legacy-values", mode: model.ModeLegacy, rows: []AddressRow{{Value: "203.0.113.53"}},
			wantPlan: true, wantMode: model.ModeManual, wantDNS: []string{"203.0.113.53"},
			check: func(t *testing.T, req netcfg.Request) {
				cmds, err := netcfg.DNSCommands(req)
				if err != nil || len(cmds) != 1 || !strings.Contains(cmds[0], "static 203.0.113.53") {
					t.Fatalf("legacy values commands = %v %v", cmds, err)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := headlessApp(t)
			ad := appliedEth()
			ad.DNSMode = netcfg.DNSConfig{Mode: model.ModeManual, Servers: ad.DNS}
			useAdapters(app, []netcfg.Adapter{ad})
			app.Apply.live = func() ([]netcfg.Adapter, error) { return []netcfg.Adapter{ad}, nil }
			got := make(chan applyJob, 1)
			app.Apply.confirm = func(j applyJob) { got <- j }
			app.Form.DNSMode = tc.mode
			app.Adv.Tab = 2
			app.Adv.DNS = tc.rows
			app.advancedApply(true)
			waitIdle(t, app)
			select {
			case j := <-got:
				if !tc.wantPlan {
					t.Fatalf("keep submitted a plan: %+v", j.plan)
				}
				r := j.plan.Request
				if r.ResolveDNS() != tc.wantMode || r.ResolveAddress() != model.ModeKeep || r.ResolveMetric() != model.ModeKeep ||
					len(r.IPv4) != 0 || len(r.Masks) != 0 || len(r.Gateways) != 0 {
					t.Fatalf("DNS page request = %+v", r)
				}
				if strings.Join(r.DNS, ",") != strings.Join(tc.wantDNS, ",") {
					t.Fatalf("DNS servers = %v, want %v", r.DNS, tc.wantDNS)
				}
				if j.plan.Target.Scope != configsvc.ScopeDNS || j.plan.Write != configsvc.WriteDNS {
					t.Fatalf("plan scope/write = %v / %v", j.plan.Target.Scope, j.plan.Write)
				}
				if err := j.plan.Validate(); err != nil {
					t.Fatalf("plan validate = %v", err)
				}
				tc.check(t, r)
			default:
				if tc.wantPlan {
					t.Fatalf("missing DNS page plan: %s", app.statusText())
				}
				if !strings.Contains(app.statusText(), "保持不变") {
					t.Fatalf("keep status = %q", app.statusText())
				}
			}
		})
	}
}

// TestDNSPageModeExecutionIsolated writes each mode through a scripted
// executor: the request it receives carries the full DNS mode, the executed
// writer runs only static DNS commands, keep does nothing, and the status
// wording follows the mode (manual empty never says automatic).
func TestDNSPageModeExecutionIsolated(t *testing.T) {
	cases := []struct {
		name       string
		mode       model.Mode
		rows       []AddressRow
		after      func(netcfg.Adapter) netcfg.Adapter
		wantMode   model.Mode
		wantDNS    []string
		wantCmd    []string
		wantDone   string
		forbidText string
	}{
		{
			name: "keep-zero-write", mode: model.ModeKeep, rows: []AddressRow{{Value: "203.0.113.77"}},
			wantDone: "保持不变",
		},
		{
			name: "auto-dhcp", mode: model.ModeAuto, rows: []AddressRow{{Value: "203.0.113.77"}},
			after: func(ad netcfg.Adapter) netcfg.Adapter {
				ad.DNSMode = netcfg.DNSConfig{Mode: model.ModeAuto, Servers: ad.DNS}
				return ad
			},
			wantMode: model.ModeAuto, wantCmd: []string{"source=dhcp"},
			wantDone: "已恢复自动获取 DNS",
		},
		{
			name: "manual-values", mode: model.ModeManual,
			rows: []AddressRow{{Value: "203.0.113.53"}, {Value: "203.0.113.54"}},
			after: func(ad netcfg.Adapter) netcfg.Adapter {
				ad.DNS = []string{"203.0.113.53", "203.0.113.54"}
				ad.DNSMode = netcfg.DNSConfig{Mode: model.ModeManual, Servers: ad.DNS}
				return ad
			},
			wantMode: model.ModeManual, wantDNS: []string{"203.0.113.53", "203.0.113.54"},
			wantCmd:  []string{"static 203.0.113.53", "add dns"},
			wantDone: "已应用 2 个 DNS 服务器",
		},
		{
			name: "manual-empty", mode: model.ModeManual,
			after: func(ad netcfg.Adapter) netcfg.Adapter {
				ad.DNS = nil
				ad.DNSMode = netcfg.DNSConfig{Mode: model.ModeManual}
				return ad
			},
			wantMode: model.ModeManual, wantCmd: []string{"source=static addr=none"},
			wantDone: "已应用手动 DNS（无服务器）", forbidText: "恢复自动获取",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := headlessApp(t)
			before := appliedEth()
			before.DNSMode = netcfg.DNSConfig{Mode: model.ModeManual, Servers: before.DNS}
			after := before
			if tc.after != nil {
				after = tc.after(before)
			}
			useAdapters(app, []netcfg.Adapter{before})
			reads := 0
			next := func() ([]netcfg.Adapter, error) {
				reads++
				if reads <= 2 {
					return []netcfg.Adapter{before}, nil
				}
				return []netcfg.Adapter{after}, nil
			}
			app.Apply.live = next
			var captured []netcfg.Request
			app.Apply.exec = &configsvc.Executor{
				Read: next,
				WriteDNSRequest: func(r netcfg.Request) ([]string, error) {
					captured = append(captured, r)
					return netcfg.DNSCommands(r)
				},
			}
			app.Form.DNSMode = tc.mode
			app.Adv.Tab = 2
			app.Adv.DNS = tc.rows
			app.applyCurrentPage(app.currentAdapter())
			waitIdle(t, app)
			got := app.statusText()
			if !strings.Contains(got, tc.wantDone) {
				t.Fatalf("status = %q, want %q", got, tc.wantDone)
			}
			if tc.forbidText != "" && strings.Contains(got, tc.forbidText) {
				t.Fatalf("status = %q, forbids %q", got, tc.forbidText)
			}
			if tc.mode == model.ModeKeep {
				if len(captured) != 0 || reads != 0 || app.Apply.tasks.Count() != 0 {
					t.Fatalf("keep wrote: captured=%d reads=%d tasks=%d", len(captured), reads, app.Apply.tasks.Count())
				}
				return
			}
			if len(captured) != 1 {
				t.Fatalf("DNS executor requests = %d, status=%q", len(captured), got)
			}
			r := captured[0]
			if r.ResolveDNS() != tc.wantMode || r.ResolveAddress() != model.ModeKeep || r.ResolveMetric() != model.ModeKeep ||
				len(r.IPv4) != 0 || len(r.Masks) != 0 || len(r.Gateways) != 0 {
				t.Fatalf("executor request = %+v", r)
			}
			if strings.Join(r.DNS, ",") != strings.Join(tc.wantDNS, ",") {
				t.Fatalf("executor DNS = %v, want %v", r.DNS, tc.wantDNS)
			}
			cmds, err := netcfg.DNSCommands(r)
			if err != nil || len(cmds) != len(tc.wantCmd) {
				t.Fatalf("DNS commands = %v %v, want %v", cmds, err, tc.wantCmd)
			}
			for i, want := range tc.wantCmd {
				if !strings.Contains(cmds[i], want) {
					t.Fatalf("DNS command[%d] = %q, want %q", i, cmds[i], want)
				}
			}
			if tc.name == "manual-values" && !strings.Contains(cmds[1], "203.0.113.54") {
				t.Fatalf("second DNS command = %q", cmds[1])
			}
			// Commands (full request) equals DNSCommands: this page never
			// writes IP or the interface metric.
			all, err := netcfg.Commands(r)
			if err != nil || strings.Join(all, "|") != strings.Join(cmds, "|") {
				t.Fatalf("DNS page touched more than DNS: all=%v dns=%v err=%v", all, cmds, err)
			}
		})
	}
}

// TestAdvancedDNSViewShowsModeOptions checks the DNS tab exposes the same
// three-way choice as the main form, disables the list outside manual, and
// records the chosen explicit mode on the form.
func TestAdvancedDNSViewShowsModeOptions(t *testing.T) {
	app := headlessApp(t)
	app.Form.DNSMode = model.ModeAuto
	app.Adv.Tab = 2
	app.Adv.DNS = []AddressRow{{Value: "192.0.2.77"}}
	tt := ui.NewTester(app.AdvancedView, 720, 560)
	for _, want := range []string{"自动获取 DNS", "使用以下 DNS", "DNS 保持不变", "当前为自动获取 DNS：下列列表不会写入"} {
		if !tt.HasText(want) {
			t.Fatalf("DNS tab lacks %q: %v", want, tt.Texts())
		}
	}
	if err := tt.Click("使用以下 DNS"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	assertHoverHelp(t, tt, "DNS 服务器列表说明", "DNS 服务器按顺序写入")
	if app.Form.DNSMode != model.ModeManual || !tt.HasText("DNS 服务器列表") {
		t.Fatalf("mode switch: form=%q texts=%v", app.Form.DNSMode, tt.Texts())
	}
	if err := tt.Click("DNS 保持不变"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Form.DNSMode != model.ModeKeep || !tt.HasText("当前 DNS 保持不变") {
		t.Fatalf("keep switch: form=%q texts=%v", app.Form.DNSMode, tt.Texts())
	}
}
