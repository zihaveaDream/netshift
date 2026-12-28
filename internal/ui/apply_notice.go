package ui

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"netshift/internal/configsvc"
)

// 状态栏与读屏保留完整结果。弹窗只用这次写入前和最终回读的值，不解析状态文字。
type applyChange struct {
	before, after         string
	beforeDHCP, afterDHCP bool
	dns                   string
}

func verifiedChange(out configsvc.Outcome, target configsvc.Target) (applyChange, bool) {
	before := out.PreWrite
	after, found, timely, _ := snapshotOutcomeSample(out)
	if !out.Success() || !found || !timely || !after.Up || before.Name == "" ||
		len(out.Result.Unverified()) > 0 || (out.Lease.Status != configsvc.LeaseNone && !out.Lease.LeaseGood()) {
		return applyChange{}, false
	}
	hasIP := target.Scope&configsvc.ScopeMode != 0
	dnsChanged := before.DNSMode.Mode != after.DNSMode.Mode || !slices.Equal(before.DNS, after.DNS)
	sameIP := before.DHCP == after.DHCP && previewSameAddressPairs(before.IPv4, before.Masks, after.IPv4, after.Masks)
	if target.Scope&configsvc.ScopeDNS != 0 && (!hasIP || (sameIP && dnsChanged)) {
		return applyChange{
			dns: strings.ReplaceAll(previewListText(after.DNS, after.DNSMode.Mode == configsvc.ModeAuto, false), "\n", ", "),
		}, true
	}
	if !hasIP || after.DHCP != target.DHCP {
		return applyChange{}, false
	}
	oldIP, newIP := before.CurrentIP(), after.CurrentIP()
	if before.DHCP {
		oldIP = before.UsableIPv4()
	}
	if after.DHCP {
		newIP = after.UsableIPv4()
	}
	if newIP == "" {
		return applyChange{}, false
	}
	if oldIP == newIP {
		oldIP = ""
	}
	return applyChange{before: oldIP, after: newIP, beforeDHCP: before.DHCP, afterDHCP: after.DHCP}, true
}

func drawApplyChange(c *ui.Context, change applyChange) {
	ui.Box(c).Size(22, 22).Shrink(0).Center().Radius(11).Background(colSuccess).
		Children(func() { nsIcon(c, "check", 15, colSurface) })
	ui.Column(c).MinWidth(0).Gap(5).Children(func() {
		if change.dns != "" {
			ui.Text(c, nsLabel("DNS 已更新", "DNS updated")).FontSize(bodySize).FontWeight(weightHeading).TextColor(colSuccess)
			monoText(c, change.dns).FontSize(bodySize).MinWidth(0)
			return
		}
		// 两行共用模式列宽，地址左对齐，网卡名称只在完整结果中展示。
		static := nsLabel("静态 IP", "Static IP")
		size := (hintSize + bodySize) / 2
		labelW, _ := c.MeasureText(0, ui.Span{Text: static, Size: size, Weight: weightHeading})
		row := func(ip string, dhcp, current bool) {
			mode := static
			if dhcp {
				mode = "DHCP"
			}
			labelColor, valueColor, weight := colTextMuted, colTextMuted, weightRegular
			if current {
				labelColor, valueColor, weight = colSuccess, colText, weightHeading
			}
			ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Text(c, mode).Width(max(47, labelW+2)).FontSize(size).FontWeight(weight).TextColor(labelColor).SingleLine()
				monoText(c, ip).FontSize(titleSize).FontWeight(weight).TextColor(valueColor)
			})
		}
		if change.before != "" {
			row(change.before, change.beforeDHCP, false)
		}
		row(change.after, change.afterDHCP, true)
	})
}
