package ui

import (
	"context"
	"errors"
	"netshift/internal/ipv6"
	"testing"
)

func TestIPv6IntegrationStopsStaleOrUnauthorizedApply(t *testing.T) {
	for _, mode := range []string{"ordinary", "cancel", "selection", "foreign-read"} {
		t.Run(mode, func(t *testing.T) {
			f := &ipv6Fake{state: ipv6SampleState()}
			a := installIPv6Fake(t, f)
			if mode == "foreign-read" {
				f.state.GUID = "not-selected"
			}
			if !a.loadIPv6() {
				if mode == "foreign-read" {
					return
				}
				t.Fatal(a.IPv6.ReadErr)
			}
			ipv6DraftAdd(t, a, "2001:db8::25", "64")
			if !a.ipv6Preview() {
				if mode == "foreign-read" {
					return
				}
				t.Fatal(a.statusText())
			}
			switch mode {
			case "ordinary":
				a.SetLaunchController(&fakeLaunchController{})
			case "selection":
				a.adapters[0].GUID = "NIC-2"
			case "cancel":
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				a.ipv6ApplyCore(ctx, a.IPv6.Preview.Clone())
			}
			if mode != "cancel" {
				a.applyIPv6Preview()
			}
			if f.saveCalls != 0 || len(f.attempted) > 0 || a.IPv6.Applied {
				t.Errorf("未阻断：恢复记录 %d，写入 %v", f.saveCalls, f.attempted)
			}
		})
	}
}

func TestIPv6IntegrationRollbackProtectsExternalDNS(t *testing.T) {
	f := &ipv6Fake{state: ipv6SampleState()}
	f.run = func(st *ipv6.State, step ipv6.Step, call int) error {
		if call == 0 {
			st.DNS = ipv6.DNSState{Mode: ipv6.DNSManual, Servers: []string{"2001:db8::99"}}
			return errors.New("模拟写入返回时已被其他应用更改")
		}
		applyIPv6StepToState(st, step)
		return nil
	}
	a := installIPv6Fake(t, f)
	if !a.loadIPv6() {
		t.Fatal(a.statusText())
	}
	a.IPv6.DNSChoice = ipv6DNSManualChoice
	a.IPv6.DNSServers = "2001:db8::54"
	if !a.ipv6Preview() {
		t.Fatal(a.statusText())
	}
	a.applyIPv6Preview()
	if a.IPv6.Applied || a.IPv6.Restored || len(f.attempted) != 1 || f.state.DNS.Servers[0] != "2001:db8::99" {
		t.Fatalf("回滚覆盖了外部 DNS：%v %s", f.attempted, a.statusText())
	}
}
