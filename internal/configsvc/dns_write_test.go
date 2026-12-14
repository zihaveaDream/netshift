package configsvc

import (
	"context"
	"strings"
	"testing"

	"netshift/internal/model"
	"netshift/internal/netcfg"
)

// TestDNSOnlyWriteUsesFullModeRequest proves a DNS-only execution hands the
// mode-aware writer the complete request (mode included), that the request
// stays DNS-only, and that the commands match the mode: auto -> DHCP,
// manual values -> ordered servers, manual empty -> static none.
func TestDNSOnlyWriteUsesFullModeRequest(t *testing.T) {
	cases := []struct {
		name    string
		mode    model.Mode
		servers []string
		applied func(netcfg.Adapter) netcfg.Adapter
		wantCmd []string
	}{
		{
			name: "auto-dhcp", mode: model.ModeAuto,
			applied: func(ad netcfg.Adapter) netcfg.Adapter {
				ad.DNSMode = netcfg.DNSConfig{Mode: model.ModeAuto, Servers: ad.DNS}
				return ad
			},
			wantCmd: []string{"source=dhcp"},
		},
		{
			name: "manual-values", mode: model.ModeManual, servers: []string{"203.0.113.53", "203.0.113.54"},
			applied: func(ad netcfg.Adapter) netcfg.Adapter {
				ad.DNS = []string{"203.0.113.53", "203.0.113.54"}
				ad.DNSMode = netcfg.DNSConfig{Mode: model.ModeManual, Servers: ad.DNS}
				return ad
			},
			wantCmd: []string{"static 203.0.113.53", "add dns"},
		},
		{
			name: "manual-empty", mode: model.ModeManual,
			applied: func(ad netcfg.Adapter) netcfg.Adapter {
				ad.DNS = nil
				ad.DNSMode = netcfg.DNSConfig{Mode: model.ModeManual}
				return ad
			},
			wantCmd: []string{"source=static addr=none"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			live := staticSample("192.168.1.20", "255.255.255.0", nil, []string{"198.51.100.1"})
			live.GUID = "abc"
			req := netcfg.Request{Adapter: "以太网", AddressMode: model.ModeKeep, DNSMode: tc.mode,
				InterfaceMetric: model.MetricSetting{Mode: model.ModeKeep}}
			if tc.mode == model.ModeManual {
				req.DNS = append([]string(nil), tc.servers...)
			}
			target := DNSTargetMode("以太网", tc.mode, tc.servers)
			if target.Scope != ScopeDNS || target.AddressMode != ModeKeep {
				t.Fatalf("DNS target = %+v", target)
			}
			plan := NewPlan(Intent{Source: "DNS 页", Adapter: live, Target: target, Request: req, Write: WriteDNS}, live)
			if err := plan.Validate(); err != nil {
				t.Fatalf("plan validate = %v", err)
			}
			applied := tc.applied(live)
			applied.GUID = "abc"
			f := &fakeExecutor{samples: func(n int) ([]netcfg.Adapter, error) {
				if n == 1 {
					return []netcfg.Adapter{live}, nil
				}
				return []netcfg.Adapter{applied}, nil
			}}
			o := Execute(context.Background(), plan, f.exec(), fastOpts())
			if !o.Success() || o.Result.Status != StatusVerified || len(o.Steps) != 1 || o.Steps[0].Name != "DNS" {
				t.Fatalf("execution = %+v steps=%+v", o, o.Steps)
			}
			if len(f.requests) != 1 {
				t.Fatalf("DNS writer requests = %d", len(f.requests))
			}
			got := f.requests[0]
			if got.ResolveDNS() != tc.mode || got.ResolveAddress() != model.ModeKeep || got.ResolveMetric() != model.ModeKeep ||
				len(got.IPv4) != 0 || len(got.Masks) != 0 || len(got.Gateways) != 0 {
				t.Fatalf("writer request = %+v", got)
			}
			wantDNS := tc.servers
			if tc.mode != model.ModeManual {
				wantDNS = nil
			}
			if strings.Join(got.DNS, ",") != strings.Join(wantDNS, ",") {
				t.Fatalf("writer DNS = %v, want %v", got.DNS, wantDNS)
			}
			cmds, err := netcfg.DNSCommands(got)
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
			if tc.mode == model.ModeManual && len(tc.servers) == 0 && strings.Contains(strings.Join(cmds, " "), "source=dhcp") {
				t.Fatalf("manual empty became DHCP: %v", cmds)
			}
			all, err := netcfg.Commands(got)
			if err != nil || strings.Join(all, "|") != strings.Join(cmds, "|") {
				t.Fatalf("DNS-only write touched more than DNS: all=%v dns=%v err=%v", all, cmds, err)
			}
		})
	}
}

// TestDNSOnlyWriteLegacyWriterStillWorks keeps the old list-only executor
// seam compatible while the mode-aware path is used by the UI.
func TestDNSOnlyWriteLegacyWriterStillWorks(t *testing.T) {
	live := staticSample("192.168.1.20", "255.255.255.0", nil, []string{"198.51.100.1"})
	live.GUID = "abc"
	req := netcfg.Request{Adapter: "以太网", DNS: []string{"203.0.113.53"}}
	plan := NewPlan(intentOf(WriteDNS, req, live), live)
	if err := plan.Validate(); err != nil {
		t.Fatalf("plan validate = %v", err)
	}
	applied := staticSample("192.168.1.20", "255.255.255.0", nil, []string{"203.0.113.53"})
	applied.GUID = "abc"
	reads := 0
	ex := Executor{
		Read: func() ([]netcfg.Adapter, error) {
			reads++
			if reads == 1 {
				return []netcfg.Adapter{live}, nil
			}
			return []netcfg.Adapter{applied}, nil
		},
		WriteDNS: func(name string, servers []string) ([]string, error) {
			if name != "以太网" || strings.Join(servers, ",") != "203.0.113.53" {
				t.Fatalf("legacy writer got %q %v", name, servers)
			}
			return []string{"legacy-dns"}, nil
		},
	}
	o := Execute(context.Background(), plan, ex, fastOpts())
	if !o.Success() || len(o.Steps) != 1 || o.Steps[0].Commands[0] != "legacy-dns" {
		t.Fatalf("legacy execution = %+v steps=%+v", o, o.Steps)
	}
}

// TestDNSOnlyPlanValidatesBeforeWrite checks an invalid DNS-only plan is
// rejected before any read, snapshot or write.
func TestDNSOnlyPlanValidatesBeforeWrite(t *testing.T) {
	live := staticSample("192.168.1.20", "255.255.255.0", nil, nil)
	live.GUID = "abc"
	req := netcfg.Request{Adapter: "以太网", AddressMode: model.ModeKeep, DNSMode: model.ModeManual,
		InterfaceMetric: model.MetricSetting{Mode: model.ModeKeep}, DNS: []string{"999.1.1.1"}}
	target := DNSTargetMode("以太网", model.ModeManual, req.DNS)
	plan := NewPlan(Intent{Source: "DNS 页", Adapter: live, Target: target, Request: req, Write: WriteDNS}, live)
	if err := plan.Validate(); err == nil || !strings.Contains(err.Error(), "写入命令无效") {
		t.Fatalf("invalid DNS validate = %v", err)
	}
	f := &fakeExecutor{}
	o := Execute(context.Background(), plan, f.exec(), fastOpts())
	if !o.Blocked || o.Written || f.reads != 0 || f.snapshots != 0 || len(f.requests) != 0 {
		t.Fatalf("invalid DNS execution = %+v reads=%d writes=%d snaps=%d", o, f.reads, len(f.requests), f.snapshots)
	}
}
