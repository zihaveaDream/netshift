package ui

import (
	"fmt"
	"strings"
	"unicode/utf8"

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

	MaskInput     string
	DNSInput      string
	MaskNameInput string
	DNSNameInput  string
	MaskEditing   string
	DNSEditing    string
	MaskErr       string
	DNSErr        string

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

// quickFillMaskDisplayName 返回掩码的自定义显示名称，没有时按内置或默认标签显示。
func quickFillMaskDisplayName(prefs store.QuickFillPrefs, mask string) string {
	if name := strings.TrimSpace(prefs.MaskNames[mask]); name != "" {
		return name
	}
	for _, preset := range quickFillBuiltinMasks {
		if preset.Mask == mask {
			return preset.Label
		}
	}
	return quickFillMaskLabel(mask)
}

// quickFillDNSDisplayName 返回 DNS 条目的自定义显示名称，没有时按内置或默认标签显示。
func quickFillDNSDisplayName(prefs store.QuickFillPrefs, entry string) string {
	if name := strings.TrimSpace(prefs.DNSNames[entry]); name != "" {
		return name
	}
	for _, preset := range quickFillBuiltinDNS {
		if preset.Entry == entry {
			switch preset.Label {
			case "阿里DNS":
				return nsLabel("阿里 DNS", "AliDNS")
			}
			return preset.Label
		}
	}
	return quickFillDNSLabel(entry)
}

// validateQuickFillName 允许留空（使用默认标签），非空时限制长度和控制字符。
func validateQuickFillName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", nil
	}
	if strings.ContainsAny(name, "\r\n\t") || utf8.RuneCountInString(name) > store.QuickFillMaxNameLen {
		return "", fmt.Errorf(nsLabel("显示名称最多 %d 个字符且不能包含控制字符", "Display name can be at most %d characters and cannot contain control characters"), store.QuickFillMaxNameLen)
	}
	return name, nil
}

// quickFillNameTaken 检查同一类快填中是否已有条目使用该显示名称（忽略大小写）。
func (a *App) quickFillNameTaken(dns bool, name, exclude string) bool {
	if name == "" {
		return false
	}
	prefs := a.work.Quick.Prefs
	seen := map[string]bool{}
	taken := false
	check := func(key string) {
		if taken || key == "" || key == exclude || seen[key] {
			return
		}
		seen[key] = true
		display := quickFillMaskDisplayName(prefs, key)
		if dns {
			display = quickFillDNSDisplayName(prefs, key)
		}
		if strings.EqualFold(display, name) {
			taken = true
		}
	}
	if dns {
		for _, preset := range quickFillBuiltinDNS {
			check(preset.Entry)
		}
		for _, entry := range prefs.CustomDNS {
			check(entry)
		}
		for _, entry := range prefs.RecentDNS {
			check(entry)
		}
	} else {
		for _, preset := range quickFillBuiltinMasks {
			check(preset.Mask)
		}
		for _, mask := range prefs.CustomMasks {
			check(mask)
		}
		for _, mask := range prefs.RecentMasks {
			check(mask)
		}
	}
	return taken
}

func quickFillMaskBuiltin(mask string) bool {
	for _, preset := range quickFillBuiltinMasks {
		if preset.Mask == mask {
			return true
		}
	}
	return false
}

func quickFillDNSBuiltin(entry string) bool {
	for _, preset := range quickFillBuiltinDNS {
		if preset.Entry == entry {
			return true
		}
	}
	return false
}

func quickFillMaskNameReferenced(prefs store.QuickFillPrefs, mask string) bool {
	if quickFillMaskBuiltin(mask) {
		return true
	}
	for _, v := range prefs.CustomMasks {
		if v == mask {
			return true
		}
	}
	for _, v := range prefs.RecentMasks {
		if v == mask {
			return true
		}
	}
	return false
}

func quickFillDNSNameReferenced(prefs store.QuickFillPrefs, entry string) bool {
	if quickFillDNSBuiltin(entry) {
		return true
	}
	for _, v := range prefs.CustomDNS {
		if v == entry {
			return true
		}
	}
	for _, v := range prefs.RecentDNS {
		if v == entry {
			return true
		}
	}
	return false
}

func setQuickFillName(names *map[string]string, key, name string) {
	if name == "" {
		if *names != nil {
			delete(*names, key)
			if len(*names) == 0 {
				*names = nil
			}
		}
		return
	}
	if *names == nil {
		*names = map[string]string{}
	}
	(*names)[key] = name
}

// pruneQuickFillNames 清理已经不再被内置、自定义或最近列表引用的名称。
func pruneQuickFillMaskNames(prefs *store.QuickFillPrefs) {
	for key := range prefs.MaskNames {
		if !quickFillMaskNameReferenced(*prefs, key) {
			delete(prefs.MaskNames, key)
		}
	}
	if len(prefs.MaskNames) == 0 {
		prefs.MaskNames = nil
	}
}

func pruneQuickFillDNSNames(prefs *store.QuickFillPrefs) {
	for key := range prefs.DNSNames {
		if !quickFillDNSNameReferenced(*prefs, key) {
			delete(prefs.DNSNames, key)
		}
	}
	if len(prefs.DNSNames) == 0 {
		prefs.DNSNames = nil
	}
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
	if err := a.LaunchWriteBlocked(); err != nil {
		return err
	}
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
		a.setActionStatus("quickfill", nsLabel("管理快填", "Quick fills"), "✗ 快填偏好保存失败："+err.Error())
		return false
	}
	if okMsg != "" {
		a.setActionStatus("quickfill", nsLabel("管理快填", "Quick fills"), okMsg)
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
		a.setActionStatus("quickfill", nsLabel("自定义掩码", "Custom mask"), "✗ "+err.Error())
		return false
	}
	name, err := validateQuickFillName(a.work.Quick.MaskNameInput)
	if err != nil {
		a.work.Quick.MaskErr = err.Error()
		a.setActionStatus("quickfill", nsLabel("自定义掩码", "Custom mask"), "✗ "+err.Error())
		return false
	}
	next := a.work.Quick.Prefs.Clone()
	editing := a.work.Quick.MaskEditing
	if editing != "" {
		found := false
		for i, v := range next.CustomMasks {
			if v == mask && v != editing {
				a.work.Quick.MaskErr = "该掩码已在自定义列表中"
				a.setActionStatus("quickfill", nsLabel("自定义掩码", "Custom mask"), "✗ 该掩码已在自定义列表中")
				return false
			}
			if v == editing {
				next.CustomMasks[i] = mask
				found = true
			}
		}
		if !found {
			a.work.Quick.MaskErr = "正在编辑的掩码已不存在"
			a.setActionStatus("quickfill", nsLabel("自定义掩码", "Custom mask"), "✗ 正在编辑的掩码已不存在")
			return false
		}
	} else {
		if containsQuickFill(next.CustomMasks, mask) {
			a.work.Quick.MaskErr = "该掩码已在自定义列表中"
			a.setActionStatus("quickfill", nsLabel("自定义掩码", "Custom mask"), "✗ 该掩码已在自定义列表中")
			return false
		}
		if len(next.CustomMasks) >= store.QuickFillMaxCustom {
			a.work.Quick.MaskErr = fmt.Sprintf("自定义掩码最多 %d 个，请先删除不用的条目", store.QuickFillMaxCustom)
			a.setActionStatus("quickfill", nsLabel("自定义掩码", "Custom mask"), "✗ "+a.work.Quick.MaskErr)
			return false
		}
		next.CustomMasks = append(next.CustomMasks, mask)
	}
	if a.quickFillNameTaken(false, name, editing) {
		a.work.Quick.MaskErr = nsLabel("该显示名称已被使用，请换一个", "That display name is already in use")
		a.setActionStatus("quickfill", nsLabel("自定义掩码", "Custom mask"), "✗ "+a.work.Quick.MaskErr)
		return false
	}
	if editing != "" && editing != mask && !quickFillMaskBuiltin(editing) {
		setQuickFillName(&next.MaskNames, editing, "")
	}
	if name != "" {
		setQuickFillName(&next.MaskNames, mask, name)
	} else if editing == mask {
		setQuickFillName(&next.MaskNames, mask, "")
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
	a.work.Quick.MaskNameInput = ""
	a.work.Quick.MaskEditing = ""
	a.work.Quick.MaskErr = ""
	return true
}

func (a *App) quickFillEditMask(mask string) {
	a.work.Quick.MaskEditing = mask
	a.work.Quick.MaskInput = mask
	a.work.Quick.MaskNameInput = a.work.Quick.Prefs.MaskNames[mask]
	a.work.Quick.MaskErr = ""
	a.setStatus("已载入自定义掩码 " + mask + "，修改后点击「保存修改」")
}

func (a *App) quickFillCancelMaskEdit() {
	a.work.Quick.MaskEditing = ""
	a.work.Quick.MaskInput = ""
	a.work.Quick.MaskNameInput = ""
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
	if quickFillMaskBuiltin(mask) {
		pruneQuickFillMaskNames(&next)
	} else {
		setQuickFillName(&next.MaskNames, mask, "")
	}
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
		a.setActionStatus("quickfill", nsLabel("自定义 DNS", "Custom DNS"), "✗ "+err.Error())
		return false
	}
	name, err := validateQuickFillName(a.work.Quick.DNSNameInput)
	if err != nil {
		a.work.Quick.DNSErr = err.Error()
		a.setActionStatus("quickfill", nsLabel("自定义 DNS", "Custom DNS"), "✗ "+err.Error())
		return false
	}
	next := a.work.Quick.Prefs.Clone()
	editing := a.work.Quick.DNSEditing
	if editing != "" {
		found := false
		for i, v := range next.CustomDNS {
			if v == entry && v != editing {
				a.work.Quick.DNSErr = "该 DNS 组合已在自定义列表中"
				a.setActionStatus("quickfill", nsLabel("自定义 DNS", "Custom DNS"), "✗ 该 DNS 组合已在自定义列表中")
				return false
			}
			if v == editing {
				next.CustomDNS[i] = entry
				found = true
			}
		}
		if !found {
			a.work.Quick.DNSErr = "正在编辑的 DNS 条目已不存在"
			a.setActionStatus("quickfill", nsLabel("自定义 DNS", "Custom DNS"), "✗ 正在编辑的 DNS 条目已不存在")
			return false
		}
	} else {
		if containsQuickFill(next.CustomDNS, entry) {
			a.work.Quick.DNSErr = "该 DNS 组合已在自定义列表中"
			a.setActionStatus("quickfill", nsLabel("自定义 DNS", "Custom DNS"), "✗ 该 DNS 组合已在自定义列表中")
			return false
		}
		if len(next.CustomDNS) >= store.QuickFillMaxCustom {
			a.work.Quick.DNSErr = fmt.Sprintf("自定义 DNS 最多 %d 条，请先删除不用的条目", store.QuickFillMaxCustom)
			a.setActionStatus("quickfill", nsLabel("自定义 DNS", "Custom DNS"), "✗ "+a.work.Quick.DNSErr)
			return false
		}
		next.CustomDNS = append(next.CustomDNS, entry)
	}
	if a.quickFillNameTaken(true, name, editing) {
		a.work.Quick.DNSErr = nsLabel("该显示名称已被使用，请换一个", "That display name is already in use")
		a.setActionStatus("quickfill", nsLabel("自定义 DNS", "Custom DNS"), "✗ "+a.work.Quick.DNSErr)
		return false
	}
	if editing != "" && editing != entry && !quickFillDNSBuiltin(editing) {
		setQuickFillName(&next.DNSNames, editing, "")
	}
	if name != "" {
		setQuickFillName(&next.DNSNames, entry, name)
	} else if editing == entry {
		setQuickFillName(&next.DNSNames, entry, "")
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
	a.work.Quick.DNSNameInput = ""
	a.work.Quick.DNSEditing = ""
	a.work.Quick.DNSErr = ""
	return true
}

func (a *App) quickFillEditDNS(entry string) {
	a.work.Quick.DNSEditing = entry
	a.work.Quick.DNSInput = quickFillDNSText(entry)
	a.work.Quick.DNSNameInput = a.work.Quick.Prefs.DNSNames[entry]
	a.work.Quick.DNSErr = ""
	a.setStatus("已载入自定义 DNS，修改后点击「保存修改」")
}

func (a *App) quickFillCancelDNSEdit() {
	a.work.Quick.DNSEditing = ""
	a.work.Quick.DNSInput = ""
	a.work.Quick.DNSNameInput = ""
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
	if quickFillDNSBuiltin(entry) {
		pruneQuickFillDNSNames(&next)
	} else {
		setQuickFillName(&next.DNSNames, entry, "")
	}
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
	pruneQuickFillMaskNames(&next)
	return a.saveQuickFill(next, "✓ 已清空最近使用的掩码")
}

func (a *App) quickFillClearRecentDNS() bool {
	a.ensureQuickFill()
	if len(a.work.Quick.Prefs.RecentDNS) == 0 {
		return true
	}
	next := a.work.Quick.Prefs.Clone()
	next.RecentDNS = nil
	pruneQuickFillDNSNames(&next)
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
	pruneQuickFillMaskNames(&next)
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
	pruneQuickFillDNSNames(&next)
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
	return a.quickFillMaskFrom("main", mask)
}

func (a *App) quickFillMaskFrom(window, mask string) bool {
	title := nsLabel("掩码快填", "Mask fill")
	normalized, ok := store.NormalizeQuickFillMask(mask)
	if !ok {
		a.setActionStatus(window, title, "✗ 掩码无效，未填入")
		return false
	}
	if a.Form.Mode != formAddressManual {
		a.setActionStatus(window, title, "✗ 当前地址模式不是「使用以下地址」，掩码快填已禁用")
		return false
	}
	a.Form.Mask = normalized
	a.work.Quick.MaskEditing = ""
	a.work.Quick.MaskErr = ""
	if err := a.recordQuickFillRecent(normalized, ""); err != nil {
		a.setActionStatus(window, title, "⚠ 已填入子网掩码 "+normalized+"（仅草稿，未写入系统），但最近使用保存失败："+err.Error())
		return true
	}
	a.setActionStatus(window, title, "✓ 已填入子网掩码 "+normalized+"（仅表单草稿，未写入系统）")
	return true
}

// quickFillUsesDNS fills only the DNS draft when DNS mode is explicitly
// manual. It never touches address, mask or gateway, and never writes to the
// system.
func (a *App) quickFillUsesDNS(entry string) bool {
	return a.quickFillDNSFrom("main", entry)
}

func (a *App) quickFillDNSFrom(window, entry string) bool {
	title := nsLabel("DNS 快填", "DNS fill")
	normalized, ok := store.NormalizeQuickFillDNS(entry)
	if !ok {
		a.setActionStatus(window, title, "✗ DNS 快填内容无效，未填入")
		return false
	}
	if a.Form.DNSChoice() != model.ModeManual {
		a.setActionStatus(window, title, "✗ 当前 DNS 模式不是「使用以下 DNS」，DNS 快填已禁用")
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
	a.Adv.DNS = make([]AddressRow, max(2, len(servers)))
	for i, s := range servers {
		a.Adv.DNS[i].Value = s
	}
	a.work.Quick.DNSEditing = ""
	a.work.Quick.DNSErr = ""
	if err := a.recordQuickFillRecent("", normalized); err != nil {
		a.setActionStatus(window, title, "⚠ 已填入 DNS "+strings.Join(servers, "、")+"（仅草稿，未写入系统），但最近使用保存失败："+err.Error())
		return true
	}
	a.setActionStatus(window, title, "✓ 已填入 DNS "+strings.Join(servers, "、")+"（仅表单草稿，未写入系统）")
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
	// 表单拥有首个地址、网关和前两个 DNS 槽。即使清空，也不回退到上次同步的旧行。
	addAddr(a.Form.IP, a.Form.Mask)
	for i := 1; i < len(a.Adv.IPs); i++ {
		addAddr(a.Adv.IPs[i].Value, a.Adv.IPs[i].Mask)
	}
	values := func(rows []AddressRow, primary ...string) []string {
		var out []string
		for _, s := range primary {
			if v := strings.TrimSpace(s); v != "" {
				out = append(out, v)
			}
		}
		for i := len(primary); i < len(rows); i++ {
			if v := strings.TrimSpace(rows[i].Value); v != "" {
				out = append(out, v)
			}
		}
		return out
	}
	gateways := values(a.Adv.GWs, a.Form.Gateway)
	dns := values(a.Adv.DNS, a.Form.DNS1, a.Form.DNS2)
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
