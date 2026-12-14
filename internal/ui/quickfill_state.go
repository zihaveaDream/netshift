package ui

import (
	"fmt"
	"strings"

	"netshift/internal/model"
	"netshift/internal/store"
)

// quickFillState holds the main window quick-fill preferences and the
// management page's inputs. Loading and saving are lazy: the main window reads
// the quick_fill namespace once and a failed read keeps the built-in fill chips
// working while showing the error in the management page.
type quickFillState struct {
	Loaded bool
	Prefs  store.QuickFillPrefs
	Err    string

	MaskInput   string
	DNSInput    string
	MaskEditing string
	DNSEditing  string
	MaskErr     string
	DNSErr      string

	Load func() (store.QuickFillPrefs, error)
	Save func(store.QuickFillPrefs) error
}

type quickFillMaskPreset struct {
	Label string
	Mask  string
}

type quickFillDNSPreset struct {
	Label string
	Entry string
}

// Built-in quick fills stay first and unchanged.
var quickFillBuiltinMasks = []quickFillMaskPreset{
	{Label: "/24", Mask: "255.255.255.0"},
	{Label: "/16", Mask: "255.255.0.0"},
}

var quickFillBuiltinDNS = []quickFillDNSPreset{
	{Label: "阿里DNS", Entry: "223.5.5.5,223.6.6.6"},
	{Label: "114DNS", Entry: "114.114.114.114,114.114.115.115"},
	{Label: "Google", Entry: "8.8.8.8,8.8.4.4"},
}

func quickFillMaskLabel(mask string) string {
	if p := model.MaskPrefix(mask); p >= 0 {
		return fmt.Sprintf("/%d", p)
	}
	return mask
}

func quickFillDNSServers(entry string) []string {
	normalized, ok := store.NormalizeQuickFillDNS(entry)
	if !ok {
		return nil
	}
	return strings.Split(normalized, ",")
}

func quickFillDNSLabel(entry string) string {
	servers := quickFillDNSServers(entry)
	if len(servers) == 0 {
		return entry
	}
	if len(servers) == 1 {
		return servers[0]
	}
	return fmt.Sprintf("%s+%d", servers[0], len(servers)-1)
}

func quickFillDNSTooltip(entry string) string {
	return "DNS：" + strings.Join(quickFillDNSServers(entry), "、")
}

func quickFillMaskText(mask string) string {
	if label := quickFillMaskLabel(mask); label != mask {
		return mask + "（" + label + "）"
	}
	return mask
}

func quickFillDNSText(entry string) string {
	return strings.Join(quickFillDNSServers(entry), ", ")
}

func parseQuickFillMaskInput(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", fmt.Errorf("请输入子网掩码或前缀，例如 /26 或 255.255.255.192")
	}
	mask, ok := store.NormalizeQuickFillMask(v)
	if !ok {
		return "", fmt.Errorf("掩码 %q 无效：请输入 0~32 前缀或连续的点分掩码", v)
	}
	return mask, nil
}

func parseQuickFillDNSInput(raw string) (string, error) {
	v := normalizeSmartPaste(raw)
	if strings.TrimSpace(v) == "" {
		return "", fmt.Errorf("请输入 DNS 服务器地址，例如 1.1.1.1 或 223.5.5.5, 223.6.6.6")
	}
	fields := strings.FieldsFunc(strings.TrimSpace(v), func(r rune) bool {
		return r == ',' || r == ';' || r == '|' || r == ' ' || r == '\t'
	})
	valid := 0
	for _, f := range fields {
		if strings.TrimSpace(f) == "" {
			continue
		}
		if model.ValidateIPv4(strings.TrimSpace(f)) != nil {
			return "", fmt.Errorf("DNS 地址 %q 无效：请填写 IPv4 地址", strings.TrimSpace(f))
		}
		valid++
	}
	if valid == 0 {
		return "", fmt.Errorf("请输入 DNS 服务器地址")
	}
	if valid > store.QuickFillMaxDNSServers {
		return "", fmt.Errorf("一次最多填写 %d 个 DNS 服务器", store.QuickFillMaxDNSServers)
	}
	entry, ok := store.NormalizeQuickFillDNS(v)
	if !ok {
		return "", fmt.Errorf("DNS 地址无效或超过 %d 个", store.QuickFillMaxDNSServers)
	}
	return entry, nil
}

// ensureQuickFill loads the quick_fill namespace once. A read error keeps the
// built-in chips and records Err for the management page.
func (a *App) ensureQuickFill() {
	if a.work.Quick.Loaded {
		return
	}
	a.work.Quick.Loaded = true
	var prefs store.QuickFillPrefs
	var err error
	if a.work.Quick.Load != nil {
		prefs, err = a.work.Quick.Load()
	} else if a.store == nil {
		err = fmt.Errorf("存储未初始化，无法读取快填偏好")
	} else {
		prefs, err = a.store.LoadQuickFill()
	}
	if err != nil {
		a.work.Quick.Err = err.Error()
		return
	}
	prefs.Normalize()
	a.work.Quick.Prefs = prefs
	a.work.Quick.Err = ""
}

func (a *App) persistQuickFill(next store.QuickFillPrefs) error {
	if a.isClosed() {
		return fmt.Errorf("程序已退出，未保存快填偏好")
	}
	if a.isLoading() {
		return fmt.Errorf("数据尚未加载完成，暂不能保存快填偏好")
	}
	next = next.Clone()
	next.Normalize()
	var err error
	if a.work.Quick.Save != nil {
		err = a.work.Quick.Save(next)
	} else if a.store == nil {
		err = fmt.Errorf("存储未初始化，无法保存快填偏好")
	} else {
		err = a.store.SaveQuickFill(next)
	}
	if err != nil {
		a.work.Quick.Err = err.Error()
		return err
	}
	a.work.Quick.Prefs = next
	a.work.Quick.Loaded = true
	a.work.Quick.Err = ""
	return nil
}

func (a *App) saveQuickFill(next store.QuickFillPrefs, okMsg string) bool {
	if err := a.persistQuickFill(next); err != nil {
		a.setStatus("✗ 快填偏好保存失败：" + err.Error())
		return false
	}
	if okMsg != "" {
		a.setStatus(okMsg)
	}
	return true
}

func containsQuickFill(list []string, value string) bool {
	for _, v := range list {
		if v == value {
			return true
		}
	}
	return false
}

func quickFillSameList(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func prependQuickFillRecent(list []string, value string, max int) ([]string, bool) {
	out := []string{value}
	seen := map[string]bool{value: true}
	for _, v := range list {
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
		if len(out) >= max {
			break
		}
	}
	if len(out) > max {
		out = out[:max]
	}
	return out, !quickFillSameList(out, list)
}

func removeQuickFillValue(list []string, value string) ([]string, bool) {
	var out []string
	removed := false
	for _, v := range list {
		if v == value {
			removed = true
			continue
		}
		out = append(out, v)
	}
	return out, removed
}

func (a *App) quickFillAddMask() bool {
	a.ensureQuickFill()
	mask, err := parseQuickFillMaskInput(a.work.Quick.MaskInput)
	if err != nil {
		a.work.Quick.MaskErr = err.Error()
		a.setStatus("✗ " + err.Error())
		return false
	}
	next := a.work.Quick.Prefs.Clone()
	editing := a.work.Quick.MaskEditing
	if editing != "" {
		found := false
		for i, v := range next.CustomMasks {
			if v == mask && v != editing {
				a.work.Quick.MaskErr = "该掩码已在自定义列表中"
				a.setStatus("✗ 该掩码已在自定义列表中")
				return false
			}
			if v == editing {
				next.CustomMasks[i] = mask
				found = true
			}
		}
		if !found {
			a.work.Quick.MaskErr = "正在编辑的掩码已不存在"
			a.setStatus("✗ 正在编辑的掩码已不存在")
			return false
		}
	} else {
		if containsQuickFill(next.CustomMasks, mask) {
			a.work.Quick.MaskErr = "该掩码已在自定义列表中"
			a.setStatus("✗ 该掩码已在自定义列表中")
			return false
		}
		if len(next.CustomMasks) >= store.QuickFillMaxCustom {
			a.work.Quick.MaskErr = fmt.Sprintf("自定义掩码最多 %d 个，请先删除不用的条目", store.QuickFillMaxCustom)
			a.setStatus("✗ " + a.work.Quick.MaskErr)
			return false
		}
		next.CustomMasks = append(next.CustomMasks, mask)
	}
	next.Normalize()
	msg := "✓ 已添加自定义掩码 " + mask
	if editing != "" {
		msg = "✓ 已更新自定义掩码 " + mask
	}
	if !a.saveQuickFill(next, msg) {
		return false
	}
	a.work.Quick.MaskInput = ""
	a.work.Quick.MaskEditing = ""
	a.work.Quick.MaskErr = ""
	return true
}

func (a *App) quickFillEditMask(mask string) {
	a.work.Quick.MaskEditing = mask
	a.work.Quick.MaskInput = mask
	a.work.Quick.MaskErr = ""
	a.setStatus("已载入自定义掩码 " + mask + "，修改后点击「保存修改」")
}

func (a *App) quickFillCancelMaskEdit() {
	a.work.Quick.MaskEditing = ""
	a.work.Quick.MaskInput = ""
	a.work.Quick.MaskErr = ""
}

func (a *App) quickFillDeleteMask(mask string) bool {
	a.ensureQuickFill()
	next := a.work.Quick.Prefs.Clone()
	list, removed := removeQuickFillValue(next.CustomMasks, mask)
	if !removed {
		return false
	}
	next.CustomMasks = list
	if !a.saveQuickFill(next, "✓ 已删除自定义掩码 "+mask) {
		return false
	}
	if a.work.Quick.MaskEditing == mask {
		a.quickFillCancelMaskEdit()
	}
	return true
}

func (a *App) quickFillAddDNS() bool {
	a.ensureQuickFill()
	entry, err := parseQuickFillDNSInput(a.work.Quick.DNSInput)
	if err != nil {
		a.work.Quick.DNSErr = err.Error()
		a.setStatus("✗ " + err.Error())
		return false
	}
	next := a.work.Quick.Prefs.Clone()
	editing := a.work.Quick.DNSEditing
	if editing != "" {
		found := false
		for i, v := range next.CustomDNS {
			if v == entry && v != editing {
				a.work.Quick.DNSErr = "该 DNS 组合已在自定义列表中"
				a.setStatus("✗ 该 DNS 组合已在自定义列表中")
				return false
			}
			if v == editing {
				next.CustomDNS[i] = entry
				found = true
			}
		}
		if !found {
			a.work.Quick.DNSErr = "正在编辑的 DNS 条目已不存在"
			a.setStatus("✗ 正在编辑的 DNS 条目已不存在")
			return false
		}
	} else {
		if containsQuickFill(next.CustomDNS, entry) {
			a.work.Quick.DNSErr = "该 DNS 组合已在自定义列表中"
			a.setStatus("✗ 该 DNS 组合已在自定义列表中")
			return false
		}
		if len(next.CustomDNS) >= store.QuickFillMaxCustom {
			a.work.Quick.DNSErr = fmt.Sprintf("自定义 DNS 最多 %d 条，请先删除不用的条目", store.QuickFillMaxCustom)
			a.setStatus("✗ " + a.work.Quick.DNSErr)
			return false
		}
		next.CustomDNS = append(next.CustomDNS, entry)
	}
	next.Normalize()
	msg := "✓ 已添加自定义 DNS " + quickFillDNSText(entry)
	if editing != "" {
		msg = "✓ 已更新自定义 DNS " + quickFillDNSText(entry)
	}
	if !a.saveQuickFill(next, msg) {
		return false
	}
	a.work.Quick.DNSInput = ""
	a.work.Quick.DNSEditing = ""
	a.work.Quick.DNSErr = ""
	return true
}

func (a *App) quickFillEditDNS(entry string) {
	a.work.Quick.DNSEditing = entry
	a.work.Quick.DNSInput = quickFillDNSText(entry)
	a.work.Quick.DNSErr = ""
	a.setStatus("已载入自定义 DNS，修改后点击「保存修改」")
}

func (a *App) quickFillCancelDNSEdit() {
	a.work.Quick.DNSEditing = ""
	a.work.Quick.DNSInput = ""
	a.work.Quick.DNSErr = ""
}

func (a *App) quickFillDeleteDNS(entry string) bool {
	a.ensureQuickFill()
	next := a.work.Quick.Prefs.Clone()
	list, removed := removeQuickFillValue(next.CustomDNS, entry)
	if !removed {
		return false
	}
	next.CustomDNS = list
	if !a.saveQuickFill(next, "✓ 已删除自定义 DNS "+quickFillDNSText(entry)) {
		return false
	}
	if a.work.Quick.DNSEditing == entry {
		a.quickFillCancelDNSEdit()
	}
	return true
}

func (a *App) quickFillClearRecentMasks() bool {
	a.ensureQuickFill()
	if len(a.work.Quick.Prefs.RecentMasks) == 0 {
		return true
	}
	next := a.work.Quick.Prefs.Clone()
	next.RecentMasks = nil
	return a.saveQuickFill(next, "✓ 已清空最近使用的掩码")
}

func (a *App) quickFillClearRecentDNS() bool {
	a.ensureQuickFill()
	if len(a.work.Quick.Prefs.RecentDNS) == 0 {
		return true
	}
	next := a.work.Quick.Prefs.Clone()
	next.RecentDNS = nil
	return a.saveQuickFill(next, "✓ 已清空最近使用的 DNS")
}

func (a *App) quickFillRemoveRecentMask(mask string) bool {
	a.ensureQuickFill()
	next := a.work.Quick.Prefs.Clone()
	list, removed := removeQuickFillValue(next.RecentMasks, mask)
	if !removed {
		return false
	}
	next.RecentMasks = list
	return a.saveQuickFill(next, "已从最近使用中移除掩码 "+mask)
}

func (a *App) quickFillRemoveRecentDNS(entry string) bool {
	a.ensureQuickFill()
	next := a.work.Quick.Prefs.Clone()
	list, removed := removeQuickFillValue(next.RecentDNS, entry)
	if !removed {
		return false
	}
	next.RecentDNS = list
	return a.saveQuickFill(next, "已从最近使用中移除 DNS "+quickFillDNSText(entry))
}

func (a *App) recordQuickFillRecent(mask, dns string) error {
	a.ensureQuickFill()
	next := a.work.Quick.Prefs.Clone()
	changed := false
	if mask != "" {
		if list, ok := prependQuickFillRecent(next.RecentMasks, mask, store.QuickFillMaxRecent); ok {
			next.RecentMasks = list
			changed = true
		}
	}
	if dns != "" {
		if list, ok := prependQuickFillRecent(next.RecentDNS, dns, store.QuickFillMaxRecent); ok {
			next.RecentDNS = list
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return a.persistQuickFill(next)
}

// quickFillUsesMask fills only the form's mask draft when the address mode is
// explicitly manual. It never writes to the system and records the mask as
// recently used.
func (a *App) quickFillUsesMask(mask string) bool {
	normalized, ok := store.NormalizeQuickFillMask(mask)
	if !ok {
		a.setStatus("✗ 掩码无效，未填入")
		return false
	}
	if a.Form.Mode != formAddressManual {
		a.setStatus("✗ 当前地址模式不是「使用以下地址」，掩码快填已禁用")
		return false
	}
	a.Form.Mask = normalized
	a.work.Quick.MaskEditing = ""
	a.work.Quick.MaskErr = ""
	if err := a.recordQuickFillRecent(normalized, ""); err != nil {
		a.setStatus("⚠ 已填入子网掩码 " + normalized + "（仅草稿，未写入系统），但最近使用保存失败：" + err.Error())
		return true
	}
	a.setStatus("✓ 已填入子网掩码 " + normalized + "（仅表单草稿，未写入系统）")
	return true
}

// quickFillUsesDNS fills only the DNS draft when DNS mode is explicitly
// manual. It never touches address, mask or gateway, and never writes to the
// system.
func (a *App) quickFillUsesDNS(entry string) bool {
	normalized, ok := store.NormalizeQuickFillDNS(entry)
	if !ok {
		a.setStatus("✗ DNS 快填内容无效，未填入")
		return false
	}
	if a.Form.DNSChoice() != model.ModeManual {
		a.setStatus("✗ 当前 DNS 模式不是「使用以下 DNS」，DNS 快填已禁用")
		return false
	}
	servers := strings.Split(normalized, ",")
	if len(servers) == 0 {
		return false
	}
	a.Form.DNSMode = model.ModeManual
	a.Form.DNS1 = servers[0]
	a.Form.DNS2 = ""
	if len(servers) > 1 {
		a.Form.DNS2 = servers[1]
	}
	if len(servers) > 2 {
		rows := make([]AddressRow, 0, len(servers))
		for _, s := range servers {
			rows = append(rows, AddressRow{Value: s})
		}
		a.Adv.DNS = rows
	}
	a.work.Quick.DNSEditing = ""
	a.work.Quick.DNSErr = ""
	if err := a.recordQuickFillRecent("", normalized); err != nil {
		a.setStatus("⚠ 已填入 DNS " + strings.Join(servers, "、") + "（仅草稿，未写入系统），但最近使用保存失败：" + err.Error())
		return true
	}
	a.setStatus("✓ 已填入 DNS " + strings.Join(servers, "、") + "（仅表单草稿，未写入系统）")
	return true
}

// quickFillCopyText renders the current draft's whole address/mask, gateway
// and DNS group in a text format parseSmartPaste round-trips exactly.
func (a *App) quickFillCopyText() string {
	var b strings.Builder
	var addresses []string
	addAddr := func(value, mask string) {
		value, mask = strings.TrimSpace(value), strings.TrimSpace(mask)
		if value == "" {
			return
		}
		if strings.Contains(value, "/") {
			addresses = append(addresses, value)
			return
		}
		if mask != "" {
			addresses = append(addresses, value+"/"+mask)
		} else {
			addresses = append(addresses, value)
		}
	}
	if strings.TrimSpace(a.Form.IP) != "" || strings.TrimSpace(a.Form.Mask) != "" {
		addAddr(a.Form.IP, a.Form.Mask)
		for i := 1; i < len(a.Adv.IPs); i++ {
			addAddr(a.Adv.IPs[i].Value, a.Adv.IPs[i].Mask)
		}
	} else {
		for _, row := range a.Adv.IPs {
			addAddr(row.Value, row.Mask)
		}
	}
	var gateways []string
	if strings.TrimSpace(a.Form.Gateway) != "" {
		gateways = append(gateways, strings.TrimSpace(a.Form.Gateway))
		for i := 1; i < len(a.Adv.GWs); i++ {
			if v := strings.TrimSpace(a.Adv.GWs[i].Value); v != "" {
				gateways = append(gateways, v)
			}
		}
	} else {
		for _, row := range a.Adv.GWs {
			if v := strings.TrimSpace(row.Value); v != "" {
				gateways = append(gateways, v)
			}
		}
	}
	var dns []string
	if strings.TrimSpace(a.Form.DNS1) != "" || strings.TrimSpace(a.Form.DNS2) != "" {
		if v := strings.TrimSpace(a.Form.DNS1); v != "" {
			dns = append(dns, v)
		}
		if v := strings.TrimSpace(a.Form.DNS2); v != "" {
			dns = append(dns, v)
		}
		for i := 2; i < len(a.Adv.DNS); i++ {
			if v := strings.TrimSpace(a.Adv.DNS[i].Value); v != "" {
				dns = append(dns, v)
			}
		}
	} else {
		for _, row := range a.Adv.DNS {
			if v := strings.TrimSpace(row.Value); v != "" {
				dns = append(dns, v)
			}
		}
	}
	if len(addresses) > 0 {
		fmt.Fprintf(&b, "IP地址：%s\n", strings.Join(addresses, ", "))
	}
	if len(gateways) > 0 {
		fmt.Fprintf(&b, "网关：%s\n", strings.Join(gateways, ", "))
	}
	if len(dns) > 0 {
		fmt.Fprintf(&b, "DNS：%s\n", strings.Join(dns, ", "))
	}
	return strings.TrimRight(b.String(), "\n")
}
