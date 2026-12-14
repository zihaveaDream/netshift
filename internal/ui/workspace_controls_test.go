package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestMainMaskConversionAndClearGateway checks the mask/CIDR conversion in
// the main form and the one-click gateway clear chip, both draft-only edits.
func TestMainMaskConversionAndClearGateway(t *testing.T) {
	app := newLayoutApp(t)
	tt := ui.NewTester(app.MainView, 1020, 900)

	// Type an IP/CIDR into the real IP field: the mask fills from the prefix.
	ipLabel := bounds(t, tt, "IP 地址:")
	tt.ClickAt(ipLabel.X+ipLabel.W+rowGap+24, ipLabel.Y+ipLabel.H/2)
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("10.0.0.5/24")
	tt.Frame()
	if app.Form.IP != "10.0.0.5" || app.Form.Mask != "255.255.255.0" {
		t.Errorf("IP/CIDR input not converted: %+v", app.Form)
	}

	// Type a prefix number into the mask field: converts to dotted mask.
	maskLabel := bounds(t, tt, "子网掩码:")
	tt.ClickAt(maskLabel.X+maskLabel.W+rowGap+24, maskLabel.Y+maskLabel.H/2)
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("/16")
	tt.Frame()
	if app.Form.Mask != "255.255.0.0" {
		t.Errorf("prefix mask input not converted: %q", app.Form.Mask)
	}
	if !tt.HasText("/16") {
		t.Errorf("mask prefix hint missing: %v", tt.Texts())
	}

	// The clear gateway chip clears only the gateway draft.
	gatewayLabel := bounds(t, tt, "默认网关:")
	tt.ClickAt(gatewayLabel.X+gatewayLabel.W+rowGap+24, gatewayLabel.Y+gatewayLabel.H/2)
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("10.0.0.1")
	tt.Frame()
	if app.Form.Gateway != "10.0.0.1" {
		t.Fatalf("typing gateway failed: %q", app.Form.Gateway)
	}
	if err := tt.Click("清空网关"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Form.Gateway != "" {
		t.Errorf("清空网关 did not clear the gateway: %q", app.Form.Gateway)
	}
	if app.Form.IP != "10.0.0.5" || app.Form.Mask != "255.255.0.0" {
		t.Errorf("清空网关 touched other fields: %+v", app.Form)
	}
}
