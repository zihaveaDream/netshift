package ui

import (
	"fmt"
	"strings"
	"time"

	"netshift/internal/model"
)

// dhcpHistoryFavoriteCount counts the favorite records of the history.
func (a *App) dhcpHistoryFavoriteCount() int {
	n := 0
	for i := range a.dhcpHistory.Entries {
		if a.dhcpHistory.Entries[i].Favorite {
			n++
		}
	}
	return n
}

// dhcpGUIDText is the GUID a row shows: the record's own, or that old records
// have none and associate by adapter name.
func dhcpGUIDText(e model.DHCPHistoryEntry) string {
	if g := strings.TrimSpace(e.GUID); g != "" {
		return g
	}
	return "未记录（旧记录按网卡名关联）"
}

// dhcpSummaryText is the acquisition summary line of a row: first time, most
// recent time and how many times the configuration was acquired. For an old
// record without the stored fields it reads At / At / 1.
func dhcpSummaryText(row dhcpHistoryRow) string {
	first, last := row.firstAt, row.lastAt
	if first.IsZero() {
		first = row.entry.EffectiveFirstAt()
	}
	if last.IsZero() {
		last = row.entry.EffectiveLastAt()
	}
	count := row.count
	if count <= 0 {
		count = row.entry.EffectiveCount()
	}
	return fmt.Sprintf("首次 %s · 最近 %s · 共 %d 次", dhcpTimeText(first), dhcpTimeText(last), count)
}

// dhcpTimeText formats a time, "-" when it is unknown.
func dhcpTimeText(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Format("2006-01-02 15:04:05")
}

// dhcpLeaseInfoText is the DHCP server and lease expiry line of a row. Both
// are shown as 未知 when the record does not carry them (old records, or a
// system read that could not get them): nothing is guessed.
func dhcpLeaseInfoText(e model.DHCPHistoryEntry) string {
	server := strings.TrimSpace(e.Server)
	if server == "" {
		server = "未知"
	}
	expiry := "未知"
	if !e.ExpiresAt.IsZero() {
		expiry = e.ExpiresAt.Format("2006-01-02 15:04:05")
	}
	return fmt.Sprintf("DHCP 服务器: %s · 租约到期: %s", server, expiry)
}

// toggleDHCPFavorite flips the favorite flag of a row's record — or of every
// record of a merged group, so the whole configuration is protected from
// trimming — and saves; a failed save puts the records back as they were.
func (a *App) toggleDHCPFavorite(row dhcpHistoryRow) {
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能修改收藏")
		return
	}
	target := !row.entry.Favorite
	records := []model.DHCPHistoryEntry{row.entry}
	if row.merged && len(row.entries) > 0 {
		target = !row.allFavorite
		records = row.entries
	}
	before := a.dhcpHistory.Clone()
	changed := 0
	for _, e := range records {
		if a.dhcpHistory.SetFavorite(e, target) {
			changed++
		}
	}
	if changed == 0 {
		a.setStatus("⚠ 该记录已不存在（列表已更新），未修改收藏")
		return
	}
	if err := a.store.SaveDHCPHistory(a.dhcpHistory); err != nil {
		a.dhcpHistory = before
		a.setStatus("✗ 保存 DHCP 历史失败，已恢复修改前的收藏状态：" + err.Error())
		return
	}
	if target {
		a.setStatus(fmt.Sprintf("✓ 已收藏 %d 条记录（不参与上限裁剪）", changed))
	} else {
		a.setStatus(fmt.Sprintf("✓ 已取消收藏 %d 条记录", changed))
	}
}

// startDHCPNoteEdit opens the note editor of a row with the record's note.
func (a *App) startDHCPNoteEdit(row dhcpHistoryRow) {
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能编辑备注")
		return
	}
	a.DHCPHist.NoteEditKey = row.entry.Key()
	a.DHCPHist.NoteText = row.entry.Note
}

// cancelDHCPNoteEdit closes the note editor without changing anything.
func (a *App) cancelDHCPNoteEdit() {
	a.DHCPHist.NoteEditKey = ""
	a.DHCPHist.NoteText = ""
}

// saveDHCPNote writes the note editor's text onto the row's record and
// saves; a failed save puts the record back as it was and leaves the editor
// open with the draft.
func (a *App) saveDHCPNote(row dhcpHistoryRow) {
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能保存备注")
		return
	}
	before := a.dhcpHistory.Clone()
	if !a.dhcpHistory.SetNote(row.entry, a.DHCPHist.NoteText) {
		a.setStatus("⚠ 该记录已不存在（列表已更新），未保存备注")
		a.cancelDHCPNoteEdit()
		return
	}
	if err := a.store.SaveDHCPHistory(a.dhcpHistory); err != nil {
		a.dhcpHistory = before
		a.setStatus("✗ 保存 DHCP 历史失败，已恢复修改前的备注：" + err.Error())
		return
	}
	a.cancelDHCPNoteEdit()
	a.setStatus("✓ 已保存备注")
}

// deleteDHCPRows removes the records of a row: a merged group's every record
// (the whole configuration) or, for a single row, its one record. A failed
// save puts every record back.
func (a *App) deleteDHCPRows(row dhcpHistoryRow) {
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能删除记录")
		return
	}
	if !row.merged || len(row.entries) < 2 {
		a.deleteDHCPEntry(row.entry)
		return
	}
	before := a.dhcpHistory.Clone()
	removed := 0
	for _, e := range row.entries {
		if a.dhcpHistory.Delete(e) {
			removed++
		}
	}
	if removed == 0 {
		a.setStatus("⚠ 该记录已不存在（列表已更新），未删除任何记录")
		return
	}
	if err := a.store.SaveDHCPHistory(a.dhcpHistory); err != nil {
		a.dhcpHistory = before
		a.setStatus("✗ 保存 DHCP 历史失败，已恢复删除前的记录：" + err.Error())
		return
	}
	a.setStatus(fmt.Sprintf("✓ 已删除 %d 条 DHCP 记录（同一配置），剩余 %d 条", removed, len(a.dhcpHistory.Entries)))
}

// dhcpProfileFromEntry turns a history record into a complete profile: a
// manual static address with the record's mask, gateway and every DNS server
// in the order recorded (no truncation to two servers).
func dhcpProfileFromEntry(e model.DHCPHistoryEntry, name string) (model.Profile, error) {
	mask := strings.TrimSpace(e.Mask)
	if mask == "" {
		return model.Profile{}, fmt.Errorf("该记录缺少子网掩码，无法保存为完整预设")
	}
	p := model.Profile{
		Name:        strings.TrimSpace(name),
		Adapter:     strings.TrimSpace(e.Adapter),
		AddressMode: model.ModeManual,
		DNSMode:     model.ModeManual,
		IPv4:        []string{strings.TrimSpace(e.IP)},
		Masks:       []string{mask},
	}
	if gw := strings.TrimSpace(e.Gateway); gw != "" {
		p.Gateways = []model.Gateway{{Addr: gw}}
	}
	for _, d := range e.DNS {
		if d = strings.TrimSpace(d); d != "" {
			p.DNS = append(p.DNS, d)
		}
	}
	p.DHCP = false
	return p, nil
}

// saveDHCPAsProfile saves the row's record as a full profile in ip.dat
// (presets), keeping every DNS server in order. The name is made unique when
// a profile of that name already exists; a failed write leaves the existing
// profiles and file alone.
func (a *App) saveDHCPAsProfile(row dhcpHistoryRow, _ bool) {
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能保存方案")
		return
	}
	e := row.entry
	base := strings.TrimSpace("DHCP " + e.Adapter + " " + e.IP)
	if base == "" {
		base = "DHCP 记录"
	}
	name := a.uniqueProfileName(base)
	p, err := dhcpProfileFromEntry(e, name)
	if err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	if err := p.Validate(); err != nil {
		a.setStatus("✗ 该记录无法保存为方案：" + err.Error())
		return
	}
	if err := a.saveProfileModel(p, "", true); err != nil {
		a.setStatus("✗ 保存方案失败：" + err.Error())
		return
	}
	a.setStatus(fmt.Sprintf("✓ 已保存为完整预设「%s」（含 %d 条 DNS，顺序保持）", p.Name, len(p.DNS)))
}

// dhcpLeaseAgeText describes how old a history lease is and whether its
// recorded expiry has passed: history is a snapshot, not a live lease.
func dhcpLeaseAgeText(e model.DHCPHistoryEntry, now time.Time) string {
	at := e.EffectiveLastAt()
	if at.IsZero() {
		return "；该记录没有采集时间，租约可能已变化"
	}
	age := now.Sub(at)
	if age < 0 {
		age = 0
	}
	ageText := dhcpDurationText(age)
	s := fmt.Sprintf("；该租约为历史记录（%s 前采集），当前网络可能已重新分配", ageText)
	if !e.ExpiresAt.IsZero() {
		if !e.ExpiresAt.After(now) {
			s += fmt.Sprintf("；记录中的租约已于 %s 到期，请确认当前网络仍分配此地址", e.ExpiresAt.Format("2006-01-02 15:04:05"))
		} else {
			s += fmt.Sprintf("；记录中的租约到期时间为 %s，请确认当前网络仍分配此地址", e.ExpiresAt.Format("2006-01-02 15:04:05"))
		}
	} else {
		s += "；历史记录未包含租约到期时间"
	}
	return s
}

// dhcpDurationText is a coarse Chinese duration for a lease's age.
func dhcpDurationText(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "不到 1 分钟"
	case d < time.Hour:
		return fmt.Sprintf("%d 分钟", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d 小时", int(d/time.Hour))
	default:
		return fmt.Sprintf("%d 天", int(d/(24*time.Hour)))
	}
}
