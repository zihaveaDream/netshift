package ui

import (
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/store"
)

// 仅解释本机读数，不用尚未提交的表单推断接口状态。
func localAddressSummary(ad netcfg.Adapter) string {
	var valid, linkLocal []string
	for _, raw := range ad.IPv4 {
		ip, err := netip.ParseAddr(strings.TrimSpace(raw))
		if err != nil || !ip.Is4() {
			continue
		}
		switch {
		case ip.IsLinkLocalUnicast():
			linkLocal = append(linkLocal, ip.String())
		case ip.IsGlobalUnicast() && ip.As4()[0] != 0 && ip.As4()[0] < 240:
			valid = append(valid, ip.String())
		}
	}
	text := "无有效 IPv4 地址"
	if len(valid) > 0 {
		text = "IPv4：" + strings.Join(valid, "、")
	}
	if len(linkLocal) > 0 {
		text += "；自动专用地址（APIPA）：" + strings.Join(linkLocal, "、")
		if len(valid) == 0 && ad.DHCP {
			text += "，尚未看到可用的 DHCP 租约"
		}
	}
	return text
}

func (a *App) localChangeSummary(guid string) string {
	key := store.SnapshotKey(guid)
	if key == "" {
		return "缺少网卡 GUID，未关联历史"
	}
	a.Snap.mu.Lock()
	defer a.Snap.mu.Unlock()
	entry := a.Snap.entries[key]
	if entry == nil {
		return "暂无记录"
	}
	if entry.loadErr != nil {
		return "配置历史读取失败"
	}
	if entry.h == nil {
		return "暂无记录"
	}
	last := entry.h.Latest()
	if last == nil || store.SnapshotKey(last.Adapter.GUID) != key {
		return "暂无记录"
	}
	result := strings.TrimSpace(last.Result)
	if result == "" {
		result = "尚无完成记录"
	}
	return fmt.Sprintf("%s  %s  %s", last.At.Local().Format("2006-01-02 15:04:05"), last.Source, result)
}

func localEgressSummary(info EgressInfo, selected netcfg.Adapter) string {
	text := info.Summary
	if info.State == EgressOK && selected.GUID != "" && info.AdapterGUID != "" {
		if model.NormalizeGUID(info.AdapterGUID) == model.NormalizeGUID(selected.GUID) {
			text += "（所选网卡）"
		} else {
			text += "（与所选网卡不同）"
		}
	}
	if !info.TableAt.IsZero() {
		text += "，读取于 " + info.TableAt.Local().Format("15:04:05")
	}
	return text
}

func (a *App) localDiagnosticPanel(c *ui.Context) {
	ad, ok := a.currentAdapterOK()
	nsSection(c, "monitor", "本机网络状态", nsLabel("仅解释本机读数：所选网卡地址、接口 DNS、最近配置记录与系统默认出口；不会用尚未提交的表单推断接口状态。", "Explains local readings only: selected adapter addresses, interface DNS, latest configuration record and system default egress; unapplied form drafts are not used to infer interface state."), func() {
		quickChip(c, nsLabel("刷新默认出口", "Refresh egress"), a.busyNow(), func() { a.overviewRefreshFor("diag") })
	}, func() {
		if a.adaptersErr != "" {
			note(c, "网卡读取失败，以下为上次读数："+a.adaptersErr)
		}
		ui.Column(c).Gap(unit).Children(func() {
			line := func(label, value, font string) {
				ui.Row(c).Gap(rowGap).MinHeight(rowH - 4).AlignItems(ui.Center).Children(func() {
					ui.Text(c, label).Width(toolLabelWidth()).Shrink(0).FontSize(hintSize).TextColor(colTextMuted)
					longNameText(c, value, font, bodySize, colText).Grow(1)
				})
			}
			if ok {
				line(nsLabel("所选网卡", "Adapter"), ad.Name+"  "+ad.Status()+"  "+localAddressSummary(ad), "")
				source, servers, _ := adapterDNSLines(ad)
				line(nsLabel("接口 DNS", "DNS"), source+"  "+servers, monoFont)
				line(nsLabel("最近配置记录", "Last change"), a.localChangeSummary(ad.GUID), "")
			} else {
				hint(c, nsLabel("未选择网卡", "No adapter selected"))
			}
			line(nsLabel("默认出口", "Egress"), localEgressSummary(a.overviewEgress(), ad), "")
		})
	})
}

func (a *App) diagnosticContext() string {
	if a.Diag.reportAdapter != "" && !a.Diag.Report.At.IsZero() {
		return fmt.Sprintf("上次所选：%s，耗时 %d ms。", a.Diag.reportAdapter, a.Diag.elapsed.Round(time.Millisecond).Milliseconds())
	}
	return ""
}
