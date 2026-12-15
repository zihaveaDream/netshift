package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSmartPasteParsesCommonFormats(t *testing.T) {
	cases := []struct {
		name    string
		text    string
		wantFmt string
		check   func(t *testing.T, r SmartPasteResult)
	}{
		{
			name:    "cidr",
			text:    "192.168.1.10/24",
			wantFmt: "中英文配置文本",
			check: func(t *testing.T, r SmartPasteResult) {
				if r.IP != "192.168.1.10" || r.Mask != "255.255.255.0" || !r.Valid() {
					t.Errorf("cidr parsed = %+v", r)
				}
			},
		},
		{
			name: "excel tsv with chinese header and two rows",
			text: "IP地址\t子网掩码\t默认网关\t首选DNS\t备用DNS\n" +
				"192.168.1.10\t255.255.255.0\t192.168.1.1\t223.5.5.5\t114.114.114.114\n" +
				"192.168.1.11\t255.255.255.0\t192.168.1.1\t223.5.5.5\t114.114.114.114",
			wantFmt: "表格/Excel 行",
			check: func(t *testing.T, r SmartPasteResult) {
				if r.IP != "192.168.1.10" || r.Mask != "255.255.255.255" && r.Mask != "255.255.255.0" || r.Gateway != "192.168.1.1" {
					t.Errorf("excel parsed = %+v", r)
				}
				if got := strings.Join(r.AllDNS(), ","); got != "223.5.5.5,114.114.114.114" {
					t.Errorf("excel DNS = %q", got)
				}
				if len(r.ExtraIPs) != 1 || r.ExtraIPs[0].Value != "192.168.1.11" || r.ExtraIPs[0].Mask != "255.255.255.0" {
					t.Errorf("excel extra IPs = %+v", r.ExtraIPs)
				}
			},
		},
		{
			name: "english ipconfig output",
			text: "Windows IP Configuration\n\n" +
				"   IPv4 Address. . . . . . . . . . . : 192.168.1.10\n" +
				"   Subnet Mask . . . . . . . . . . . : 255.255.255.0\n" +
				"   Default Gateway . . . . . . . . . : 192.168.1.1\n" +
				"   DNS Servers . . . . . . . . . . . : 223.5.5.5\n" +
				"                                       114.114.114.114\n",
			wantFmt: "ipconfig 输出",
			check: func(t *testing.T, r SmartPasteResult) {
				if r.IP != "192.168.1.10" || r.Mask != "255.255.255.0" || r.Gateway != "192.168.1.1" {
					t.Errorf("ipconfig parsed = %+v", r)
				}
				if got := strings.Join(r.AllDNS(), ","); got != "223.5.5.5,114.114.114.114" {
					t.Errorf("ipconfig DNS = %q", got)
				}
				if r.Format != "ipconfig 输出" {
					t.Errorf("format = %q", r.Format)
				}
			},
		},
		{
			name: "chinese ipconfig output",
			text: "以太网适配器 以太网:\n\n" +
				"   IPv4 地址 . . . . . . . . . . . . : 192.168.1.20\n" +
				"   子网掩码  . . . . . . . . . . . . : 255.255.255.0\n" +
				"   默认网关. . . . . . . . . . . . . : 192.168.1.1\n" +
				"   DNS 服务器  . . . . . . . . . . . : 223.5.5.5\n" +
				"                                       114.114.114.114\n",
			wantFmt: "ipconfig 输出",
			check: func(t *testing.T, r SmartPasteResult) {
				if r.IP != "192.168.1.20" || r.Mask != "255.255.255.0" || r.Gateway != "192.168.1.1" {
					t.Errorf("chinese ipconfig parsed = %+v", r)
				}
				if got := strings.Join(r.AllDNS(), ","); got != "223.5.5.5,114.114.114.114" {
					t.Errorf("chinese ipconfig DNS = %q", got)
				}
			},
		},
		{
			name:    "single line chinese separators",
			text:    "IP地址：192.168.1.10，子网掩码：255.255.255.0；默认网关：192.168.1.1、首选DNS：223.5.5.5，备用DNS：114.114.114.114",
			wantFmt: "中英文配置文本",
			check: func(t *testing.T, r SmartPasteResult) {
				if r.IP != "192.168.1.10" || r.Mask != "255.255.255.0" || r.Gateway != "192.168.1.1" ||
					r.DNS1 != "223.5.5.5" || r.DNS2 != "114.114.114.114" {
					t.Errorf("chinese separators parsed = %+v", r)
				}
				if !r.Valid() {
					t.Errorf("errors = %v", r.Errors)
				}
			},
		},
		{
			name:    "multi line addresses",
			text:    "192.168.1.10/24\n192.168.1.11/24",
			wantFmt: "多行地址",
			check: func(t *testing.T, r SmartPasteResult) {
				if r.IP != "192.168.1.10" || r.Mask != "255.255.255.0" || len(r.ExtraIPs) != 1 || r.ExtraIPs[0].Value != "192.168.1.11" {
					t.Errorf("multi-line parsed = %+v", r)
				}
			},
		},
		{
			name:    "dns list with chinese separators",
			text:    "DNS：223.5.5.5、114.114.114.114\n默认网关：192.168.1.1",
			wantFmt: "中英文配置文本",
			check: func(t *testing.T, r SmartPasteResult) {
				if r.DNS1 != "223.5.5.5" || r.DNS2 != "114.114.114.114" || r.Gateway != "192.168.1.1" {
					t.Errorf("DNS list parsed = %+v", r)
				}
			},
		},
		{
			name:    "excel cidr row without header",
			text:    "192.168.1.10/24\t192.168.1.1\t223.5.5.5",
			wantFmt: "表格/Excel 行",
			check: func(t *testing.T, r SmartPasteResult) {
				if r.IP != "192.168.1.10" || r.Mask != "255.255.255.0" || r.Gateway != "192.168.1.1" || r.DNS1 != "223.5.5.5" {
					t.Errorf("headerless excel parsed = %+v", r)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := parseSmartPaste(tc.text)
			if len(r.Errors) > 0 {
				t.Fatalf("unexpected errors: %v", r.Errors)
			}
			if tc.wantFmt != "" && r.Format != tc.wantFmt {
				t.Errorf("format = %q, want %q", r.Format, tc.wantFmt)
			}
			tc.check(t, r)
		})
	}
}

func TestSmartPasteValidationHintsAndErrors(t *testing.T) {
	netAddr := parseSmartPaste("192.168.1.0/24\n默认网关：192.168.1.1")
	if !hasWarning(netAddr, "网络地址") {
		t.Errorf("network address warning missing: %+v", netAddr.Warnings)
	}
	bcast := parseSmartPaste("192.168.1.255/24")
	if !hasWarning(bcast, "广播地址") {
		t.Errorf("broadcast warning missing: %+v", bcast.Warnings)
	}
	offSubnet := parseSmartPaste("IP地址：192.168.1.10\n子网掩码：255.255.255.0\n默认网关：10.0.0.1")
	if !hasWarning(offSubnet, "不在") {
		t.Errorf("gateway relation warning missing: %+v", offSubnet.Warnings)
	}
	dup := parseSmartPaste("DNS：223.5.5.5，223.5.5.5")
	if !hasWarning(dup, "重复") {
		t.Errorf("duplicate DNS warning missing: %+v", dup.Warnings)
	}
	bad := parseSmartPaste("IP地址：192.168.1.10/33")
	if bad.Valid() || len(bad.Errors) == 0 || !strings.Contains(strings.Join(bad.Errors, "|"), "第 1 行") {
		t.Errorf("bad CIDR errors = %v valid=%v", bad.Errors, bad.Valid())
	}
	badMask := parseSmartPaste("IP地址：192.168.1.10\n子网掩码：255.0.255.0")
	if badMask.Valid() || len(badMask.Errors) == 0 || !strings.Contains(strings.Join(badMask.Errors, "|"), "第 2 行") {
		t.Errorf("bad mask errors = %v valid=%v", badMask.Errors, badMask.Valid())
	}
	empty := parseSmartPaste("   ")
	if empty.Valid() || len(empty.Errors) == 0 {
		t.Errorf("empty text should not be valid: %+v", empty)
	}
}

func hasWarning(r SmartPasteResult, sub string) bool {
	for _, w := range r.Warnings {
		if strings.Contains(w, sub) {
			return true
		}
	}
	return false
}

// TestSmartPastePreviewOnlyFillsAfterConfirm drives the real main window
// dialog: opening reads the clipboard into a preview, the form is untouched
// until 填入表单 is clicked, and confirming fills only the draft — no system
// write function is called.
func TestSmartPastePreviewOnlyFillsAfterConfirm(t *testing.T) {
	app := newLayoutApp(t)
	f := &fakeSystem{}
	f.install(t, app, app.currentAdapter())
	before := app.Form

	tt := ui.NewTester(app.MainView, 1020, 900)
	tt.SetClipboard("IP地址：192.168.1.10，子网掩码：255.255.255.0；默认网关：192.168.1.1、首选DNS：223.5.5.5，备用DNS：114.114.114.114")
	tt.Scroll(200, 300, 0, 500)
	tt.Frame()
	if tt.HasText("智能粘贴…") {
		t.Error("main window still shows the old ellipsis paste label")
	}
	if err := tt.Click("智能粘贴"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, want := range []string{"智能粘贴预览", "识别格式", "中英文配置文本", "192.168.1.10", "255.255.255.0", "223.5.5.5", "填入表单"} {
		if !tt.HasText(want) {
			t.Errorf("preview missing %q; texts: %v", want, tt.Texts())
		}
	}
	if app.Form != before {
		t.Errorf("opening the preview changed the form before confirmation: %+v", app.Form)
	}
	if len(f.writes) != 0 {
		t.Fatalf("preview wrote to the system: %+v", f.writes)
	}

	// Confirm fills the draft form and advanced tables only.
	if err := tt.Click("填入表单"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Form.IP != "192.168.1.10" || app.Form.Mask != "255.255.255.0" || app.Form.Gateway != "192.168.1.1" ||
		app.Form.Mode != formAddressManual || app.Form.DNSMode != "manual" || app.Form.DNS1 != "223.5.5.5" || app.Form.DNS2 != "114.114.114.114" {
		t.Errorf("confirmed paste did not fill the form: %+v", app.Form)
	}
	if len(app.Adv.DNS) != 2 || app.Adv.DNS[0].Value != "223.5.5.5" || app.Adv.DNS[1].Value != "114.114.114.114" {
		t.Errorf("confirmed paste did not fill advanced DNS rows: %+v", app.Adv.DNS)
	}
	if len(f.writes) != 0 {
		t.Errorf("confirmed paste wrote to the system directly: %+v", f.writes)
	}
	if !strings.Contains(app.statusText(), "未写入系统") {
		t.Errorf("status does not say nothing was written: %q", app.statusText())
	}
}

// TestSmartPasteInvalidPreviewCannotFill: parse errors disable 填入表单 and
// leave the form unchanged.
func TestSmartPasteInvalidPreviewCannotFill(t *testing.T) {
	app := newLayoutApp(t)
	before := app.Form
	tt := ui.NewTester(app.MainView, 1020, 900)
	tt.SetClipboard("IP地址：999.1.1.1")
	tt.Scroll(200, 300, 0, 500)
	tt.Frame()
	if err := tt.Click("智能粘贴"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("第 1 行") {
		t.Errorf("invalid preview does not show the line error: %v", tt.Texts())
	}
	// Clicking a disabled control must not fill anything.
	_ = tt.Click("填入表单")
	tt.Frame()
	if app.Form != before {
		t.Errorf("invalid preview changed the form: %+v", app.Form)
	}
	// Escape cancels the preview without touching the form.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if app.paste.Open {
		t.Error("Escape did not close the smart paste preview")
	}
	if app.Form != before {
		t.Errorf("cancelling the preview changed the form: %+v", app.Form)
	}
}
