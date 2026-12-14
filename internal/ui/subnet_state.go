package ui

import (
	"fmt"
	"strconv"
	"strings"

	"netshift/internal/model"
	"netshift/internal/store"
	"netshift/internal/subnet"
)

const (
	subnetViewSplitDisplayMax = 32
	subnetRecentDisplayMax    = store.SubnetMaxRecent
)

func subnetInfoCIDR(info subnet.Info) string {
	if info.Network == "" {
		return ""
	}
	return fmt.Sprintf("%s/%d", info.Network, info.Prefix)
}

func subnetRelationDescription(a, b subnet.Info) string {
	rel := subnet.Compare(a, b)
	switch {
	case rel.Same:
		return "相同网段：" + subnetInfoCIDR(a)
	case rel.ContainsAB:
		return fmt.Sprintf("包含：A（%s）包含 B（%s）", subnetInfoCIDR(a), subnetInfoCIDR(b))
	case rel.ContainsBA:
		return fmt.Sprintf("被包含：B（%s）包含 A（%s）", subnetInfoCIDR(b), subnetInfoCIDR(a))
	case rel.Overlap:
		return fmt.Sprintf("重叠：交集 %s ~ %s", rel.OverlapStart, rel.OverlapEnd)
	case rel.Adjacent && rel.CanMerge:
		return fmt.Sprintf("相邻：可合并为 %s", subnetInfoCIDR(rel.Merged))
	case rel.Adjacent:
		if a.Prefix == b.Prefix {
			return fmt.Sprintf("相邻，但跨越 /%d 网段边界，无法直接合并", a.Prefix-1)
		}
		return "相邻，但前缀长度不同，无法直接合并"
	default:
		return fmt.Sprintf("不相邻且不重叠：A=%s，B=%s", subnetInfoCIDR(a), subnetInfoCIDR(b))
	}
}

func parseSubnetPair(aText, bText string) (subnet.Info, subnet.Info, error) {
	aText, bText = strings.TrimSpace(aText), strings.TrimSpace(bText)
	if aText == "" || bText == "" {
		return subnet.Info{}, subnet.Info{}, fmt.Errorf("请输入两个 CIDR 网段（如 192.168.1.0/25 和 192.168.1.128/25）")
	}
	a, err := subnet.ParseTarget(aText)
	if err != nil {
		return subnet.Info{}, subnet.Info{}, fmt.Errorf("网段 A：%w", err)
	}
	b, err := subnet.ParseTarget(bText)
	if err != nil {
		return subnet.Info{}, subnet.Info{}, fmt.Errorf("网段 B：%w", err)
	}
	return a, b, nil
}

func (a *App) ensureSubnetRecent() {
	if a.Sub.RecentLoaded {
		return
	}
	a.Sub.RecentLoaded = true
	var prefs store.SubnetPrefs
	var err error
	if a.Sub.RecentLoad != nil {
		prefs, err = a.Sub.RecentLoad()
	} else if a.store == nil {
		err = fmt.Errorf("存储未初始化，无法读取最近记录")
	} else {
		prefs, err = a.store.LoadSubnetPrefs()
	}
	if err != nil {
		a.Sub.RecentErr = err.Error()
		a.Sub.RecentReadFailed = true
		return
	}
	a.Sub.RecentReadFailed = false
	prefs.Normalize()
	a.Sub.Recent = prefs.Recent
	a.Sub.RecentErr = ""
}

func (a *App) persistSubnetRecent(next []store.SubnetRecent) error {
	if err := a.LaunchWriteBlocked(); err != nil {
		return err
	}
	if a.isClosed() {
		return fmt.Errorf("程序已退出，未保存子网最近记录")
	}
	if a.isLoading() {
		return fmt.Errorf("数据尚未加载完成，暂不能保存子网最近记录")
	}
	prefs := store.SubnetPrefs{Recent: append([]store.SubnetRecent(nil), next...)}
	prefs.Normalize()
	var err error
	if a.Sub.RecentSave != nil {
		err = a.Sub.RecentSave(prefs)
	} else if a.store == nil {
		err = fmt.Errorf("存储未初始化，无法保存子网最近记录")
	} else {
		err = a.store.SaveSubnetPrefs(prefs)
	}
	if err != nil {
		a.Sub.RecentErr = err.Error()
		return err
	}
	a.Sub.Recent = prefs.Recent
	a.Sub.RecentLoaded = true
	a.Sub.RecentErr = ""
	return nil
}

func (a *App) addSubnetRecent(rec store.SubnetRecent, okMsg string) bool {
	if a.Sub.RecentReadFailed {
		// 只在下一次主动记录时重试，避免窗口绘制反复访问文件。
		a.Sub.RecentLoaded = false
	}
	a.ensureSubnetRecent()
	if a.Sub.RecentReadFailed {
		a.setStatus("✗ 子网最近记录读取失败，未覆盖原记录：" + a.Sub.RecentErr)
		return false
	}
	list := append([]store.SubnetRecent{rec}, a.Sub.Recent...)
	if err := a.persistSubnetRecent(list); err != nil {
		a.setStatus("✗ 子网最近记录保存失败：" + err.Error() + "；已保留原记录")
		return false
	}
	if okMsg != "" {
		a.setStatus(okMsg)
	}
	return true
}

func (a *App) clearSubnetRecent() bool {
	a.ensureSubnetRecent()
	if len(a.Sub.Recent) == 0 {
		return true
	}
	if err := a.persistSubnetRecent(nil); err != nil {
		a.setStatus("✗ 清空子网最近记录失败：" + err.Error())
		return false
	}
	a.setStatus("✓ 已清空子网最近记录")
	return true
}

func (a *App) removeSubnetRecent(target store.SubnetRecent) bool {
	a.ensureSubnetRecent()
	var kept []store.SubnetRecent
	removed := false
	for _, rec := range a.Sub.Recent {
		if rec == target {
			removed = true
			continue
		}
		kept = append(kept, rec)
	}
	if !removed {
		return false
	}
	if err := a.persistSubnetRecent(kept); err != nil {
		a.setStatus("✗ 删除子网最近记录失败：" + err.Error())
		return false
	}
	a.setStatus("已删除一条子网最近记录")
	return true
}

// subnetMaskInputReady lets dotted masks apply as soon as they are complete
// and delays bare prefix digits until focus leaves or Enter is pressed.
func subnetMaskInputReady(raw string) bool {
	v := strings.TrimSpace(raw)
	if v == "" {
		return true
	}
	if strings.HasPrefix(v, "/") {
		if len(v) < 3 {
			return false
		}
		_, _, err := subnet.ParseMaskInput(v)
		return err == nil
	}
	if strings.Contains(v, ".") {
		_, _, err := subnet.ParseMaskInput(v)
		return err == nil
	}
	return false
}

// applySubnetMaskText parses the linked mask field and updates prefix +
// calculation. Invalid input reports an error and leaves the text for editing.
func (a *App) applySubnetMaskText() bool {
	a.Sub.MaskEditing = false
	a.Sub.clearSplit()
	mask, prefix, err := subnet.ParseMaskInput(a.Sub.MaskText)
	if err != nil {
		a.Sub.Err = err.Error()
		a.Sub.Info = subnet.Info{}
		a.Sub.Note = ""
		a.setStatus("✗ " + err.Error())
		return false
	}
	a.Sub.Prefix = float64(prefix)
	a.Sub.PrefixText = strconv.Itoa(prefix)
	a.Sub.MaskText = mask
	a.recalcSubnet()
	if a.Sub.Err != "" {
		a.setStatus("✗ " + a.Sub.Err)
		return false
	}
	return true
}

func (s *SubnetState) clearSplit() {
	s.SplitResults = nil
	s.SplitPage = 0
	s.SplitNote, s.SplitErr = "", ""
}

func (s *SubnetState) clearRange() {
	s.RangeCIDRs = nil
	s.RangeNote, s.RangeErr = "", ""
}

// subnetSplit performs the bounded split of the current subnet.
func (a *App) subnetSplit() bool {
	a.Sub.clearSplit()
	if a.Sub.Info.Network == "" {
		a.Sub.SplitErr = "请先得到有效的当前网段"
		a.setStatus("✗ " + a.Sub.SplitErr)
		return false
	}
	raw := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(a.Sub.SplitPrefixText), "/"))
	n, err := strconv.ParseUint(raw, 10, 8)
	target := int(n)
	if err != nil {
		a.Sub.SplitErr = "目标前缀应为 0~32 的数字"
		a.setStatus("✗ " + a.Sub.SplitErr)
		return false
	}
	parts, err := subnet.SplitInfo(a.Sub.Info, target, subnet.DefaultSplitLimit)
	if err != nil {
		a.Sub.SplitErr = err.Error()
		a.setStatus("✗ " + err.Error())
		return false
	}
	a.Sub.SplitResults = parts
	a.Sub.SplitErr = ""
	a.Sub.SplitNote = fmt.Sprintf("已拆分为 %d 个 /%d 子网", len(parts), target)
	rec := store.SubnetRecent{
		Kind: "split", IP: a.Sub.Info.Network, Prefix: a.Sub.Info.Prefix, Extra: strconv.Itoa(target),
		Summary: fmt.Sprintf("%d 个 /%d 子网", len(parts), target),
	}
	if !a.addSubnetRecent(rec, "✓ "+a.Sub.SplitNote) {
		a.setStatus("⚠ " + a.Sub.SplitNote + "；最近记录保存失败：" + a.Sub.RecentErr)
	}
	return true
}

// subnetConvertRange converts the inclusive IPv4 range to minimal CIDRs.
func (a *App) subnetConvertRange() bool {
	cidrs, err := subnet.RangeToCIDR(a.Sub.RangeStart, a.Sub.RangeEnd, subnet.DefaultRangeCIDRLimit)
	if err != nil {
		a.Sub.RangeErr = err.Error()
		a.Sub.RangeCIDRs = nil
		a.Sub.RangeNote = ""
		a.setStatus("✗ " + err.Error())
		return false
	}
	a.Sub.RangeCIDRs = cidrs
	a.Sub.RangeErr = ""
	a.Sub.RangeNote = fmt.Sprintf("共转换为 %d 个 CIDR 块", len(cidrs))
	rec := store.SubnetRecent{Kind: "range", IP: a.Sub.RangeStart, Extra: a.Sub.RangeEnd, Summary: a.Sub.RangeNote}
	if !a.addSubnetRecent(rec, "✓ "+a.Sub.RangeNote) {
		a.setStatus("⚠ " + a.Sub.RangeNote + "；最近记录保存失败：" + a.Sub.RecentErr)
	}
	return true
}

func (a *App) subnetRecordCalc() bool {
	if a.Sub.Info.Network == "" {
		a.setStatus("✗ 当前没有有效的子网计算结果")
		return false
	}
	summary := fmt.Sprintf("%s · 可用 %d 个地址", subnetInfoCIDR(a.Sub.Info), a.Sub.Info.Hosts)
	rec := store.SubnetRecent{Kind: "calc", IP: a.Sub.Info.IP, Prefix: a.Sub.Info.Prefix, Summary: summary}
	return a.addSubnetRecent(rec, "✓ 已记录当前子网计算："+summary)
}

func (a *App) subnetRecordRelation() bool {
	infoA, infoB, err := parseSubnetPair(a.Sub.PairA, a.Sub.PairB)
	if err != nil {
		a.setStatus("✗ " + err.Error())
		return false
	}
	desc := subnetRelationDescription(infoA, infoB)
	rec := store.SubnetRecent{Kind: "relation", IP: subnetInfoCIDR(infoA), Extra: subnetInfoCIDR(infoB), Summary: desc}
	return a.addSubnetRecent(rec, "✓ 已记录网段关系："+desc)
}

// subnetApplyMerged replaces pair A with the merged supernet when possible.
func (a *App) subnetApplyMerged() bool {
	infoA, infoB, err := parseSubnetPair(a.Sub.PairA, a.Sub.PairB)
	if err != nil {
		a.setStatus("✗ " + err.Error())
		return false
	}
	merged, err := subnet.MergeAdjacent(infoA, infoB)
	if err != nil {
		a.setStatus("✗ " + err.Error())
		return false
	}
	cidr := subnetInfoCIDR(merged)
	a.Sub.PairA = cidr
	a.Sub.PairB = ""
	a.setStatus("✓ 已合并为 " + cidr + " 并填入网段 A")
	return true
}

// subnetUseRecent loads a recent record back into the inputs and recomputes.
func (a *App) subnetUseRecent(rec store.SubnetRecent) {
	switch rec.Kind {
	case "calc":
		a.Sub.IP = rec.IP
		a.Sub.Prefix = float64(rec.Prefix)
		a.Sub.PrefixText = strconv.Itoa(rec.Prefix)
		a.Sub.MaskText = model.PrefixMask(rec.Prefix)
		a.Sub.MaskEditing = false
		a.recalcSubnet()
		if a.Sub.Err == "" {
			a.setStatus("✓ 已载入最近计算 " + subnetInfoCIDR(a.Sub.Info))
		}
	case "range":
		a.Sub.RangeStart = rec.IP
		a.Sub.RangeEnd = rec.Extra
		a.subnetConvertRange()
	case "split":
		a.Sub.IP = rec.IP
		a.Sub.Prefix = float64(rec.Prefix)
		a.Sub.PrefixText = strconv.Itoa(rec.Prefix)
		a.Sub.MaskText = model.PrefixMask(rec.Prefix)
		a.Sub.MaskEditing = false
		a.recalcSubnet()
		a.Sub.SplitPrefixText = rec.Extra
		a.subnetSplit()
	case "relation":
		a.Sub.PairA = rec.IP
		a.Sub.PairB = rec.Extra
		a.setStatus("已载入最近网段对比：" + rec.IP + " 与 " + rec.Extra)
	}
}

// subnetRecentText renders one recent record for the list.
func subnetRecentText(rec store.SubnetRecent) string {
	switch rec.Kind {
	case "calc":
		base := fmt.Sprintf("%s/%d", rec.IP, rec.Prefix)
		if rec.Summary != "" {
			return "计算 " + base + " · " + rec.Summary
		}
		return "计算 " + base
	case "range":
		text := "范围 " + rec.IP + " - " + rec.Extra
		if rec.Summary != "" {
			text += " · " + rec.Summary
		}
		return text
	case "split":
		text := fmt.Sprintf("拆分 %s/%d → /%s", rec.IP, rec.Prefix, rec.Extra)
		if rec.Summary != "" {
			text += " · " + rec.Summary
		}
		return text
	case "relation":
		text := "关系 " + rec.IP + " ↔ " + rec.Extra
		if rec.Summary != "" {
			text += " · " + rec.Summary
		}
		return text
	}
	return rec.Kind + " " + rec.IP
}
