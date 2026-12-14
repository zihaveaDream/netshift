package ui

import (
	"netshift/internal/netcfg"
	"netshift/internal/routing"
	"testing"
	"time"
)

func TestEffectiveRouteMetricIsNotAddedTwice(t *testing.T) {
	a, b := wizardEth(), wizardWLAN()
	a.GatewayMetrics = map[string]int{a.Gateways[0]: 50}
	b.GatewayMetrics = map[string]int{b.Gateways[0]: 1}
	info := deriveDefaultEgress([]netcfg.Adapter{a, b}, []routing.RouteEntry{
		ovDefault(a.Gateways[0], a.IPv4[0], "60"), ovDefault(b.Gateways[0], b.IPv4[0], "41")}, true, time.Now(), nil)
	if info.AdapterGUID != b.GUID || info.Effective != 41 {
		t.Errorf("expected WLAN total=41, got %s %d", info.AdapterName, info.Effective)
	}
	if winner, ok := egressPreferredAdapter([]netcfg.Adapter{a, b}, info); !ok || winner.GUID != b.GUID {
		t.Error("role selected first candidate, not winner")
	}
}

func TestRouteWizardKeepsFrozenInputs(t *testing.T) {
	for _, name := range []string{"identical roles", "lost internet card", "preview discards edits", "shared state changed"} {
		t.Run(name, func(t *testing.T) {
			app, f := wizardTestApp(t, true)
			app.Wizard.Targets = []routing.Target{{Net: "10.0.0.0", Mask: "255.0.0.0"}}
			app.Wizard.RemoveDefault = true
			app.Form.IP = "192.168.1.33"
			if name == "identical roles" {
				app.Wizard.InternetGUID = app.Wizard.BusinessGUID
			}
			app.wizardPreparePlan()
			if name == "preview discards edits" {
				if app.Form.IP != "192.168.1.33" {
					t.Error("preview discarded unsubmitted draft")
				}
				return
			}
			if name == "lost internet card" {
				f.live = f.live[:1]
			}
			if name == "shared state changed" {
				app.Route.Targets = []routing.Target{{Net: "172.16.0.0", Mask: "255.240.0.0"}}
				app.computeRoute()
			}
			app.wizardConfirmApply()
			if len(f.commands) > 0 {
				t.Errorf("wrong target or stale plan still executed %d simulated commands", len(f.commands))
			}
		})
	}
}
