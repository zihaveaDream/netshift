//go:build windows

package firewall

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/mgr"
)

func rulesNewNativeID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "NetShift-" + hex.EncodeToString(b[:]), nil
}

func expandWindowsEnv(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	src, err := windows.UTF16PtrFromString(s)
	if err != nil {
		return s
	}
	buf := make([]uint16, 32768)
	n, err := windows.ExpandEnvironmentStrings(src, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 {
		return s
	}
	if n > uint32(len(buf)) {
		buf = make([]uint16, n)
		n2, err2 := windows.ExpandEnvironmentStrings(src, &buf[0], uint32(len(buf)))
		if err2 != nil || n2 == 0 || n2 > uint32(len(buf)) {
			return s
		}
		n = n2
	}
	if n > 0 && buf[n-1] == 0 {
		return windows.UTF16ToString(buf[:n-1])
	}
	return windows.UTF16ToString(buf[:n])
}

func rulesExtractBinaryPath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if s[0] == '"' {
		if end := strings.IndexByte(s[1:], '"'); end >= 0 {
			return s[1 : 1+end]
		}
		return strings.Trim(s, `"`)
	}
	lower := strings.ToLower(s)
	if idx := strings.Index(lower, ".exe"); idx >= 0 {
		return s[:idx+4]
	}
	if idx := strings.IndexAny(s, " \t"); idx >= 0 {
		return s[:idx]
	}
	return s
}

func serviceSummaryNative(service string) string {
	m, err := mgr.Connect()
	if err != nil {
		return "读取服务管理器失败：" + err.Error()
	}
	defer m.Disconnect()
	svc, err := m.OpenService(service)
	if err != nil {
		return "服务不存在或当前权限不可读（" + err.Error() + "）"
	}
	defer svc.Close()
	cfg, err := svc.Config()
	if err != nil {
		return "读取服务配置失败：" + err.Error()
	}
	bin := rulesExtractBinaryPath(cfg.BinaryPathName)
	return fmt.Sprintf("显示名：%s；宿主程序：%s", cfg.DisplayName, bin)
}

func validateRulesProgramServiceNative(program, service string) error {
	progClean := ""
	if program != Any && program != "" {
		p := filepath.Clean(expandWindowsEnv(program))
		if !filepath.IsAbs(p) {
			return fmt.Errorf("程序路径展开后不是绝对路径：%s", p)
		}
		info, err := os.Stat(p)
		if err != nil {
			return fmt.Errorf("程序路径不存在或不可访问（%s）：%w", p, err)
		}
		if info.IsDir() {
			return fmt.Errorf("程序路径指向目录而非可执行映像：%s", p)
		}
		progClean = p
	}
	if service == Any || service == "" {
		return nil
	}
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("连接服务控制管理器失败：%w", err)
	}
	defer m.Disconnect()
	svc, err := m.OpenService(service)
	if err != nil {
		return fmt.Errorf("服务 %q 不存在或当前权限不可读取，请重选服务：%w", service, err)
	}
	defer svc.Close()
	cfg, err := svc.Config()
	if err != nil {
		return fmt.Errorf("读取服务 %q 配置失败，归属不明：%w", service, err)
	}
	if progClean != "" {
		svcBin := strings.TrimSpace(rulesExtractBinaryPath(cfg.BinaryPathName))
		if svcBin == "" {
			return fmt.Errorf("服务 %q 未配置可核实的宿主程序路径，禁止绑定程序条件", service)
		}
		svcClean := filepath.Clean(expandWindowsEnv(svcBin))
		if !strings.EqualFold(svcClean, progClean) {
			return fmt.Errorf("服务 %s 的宿主程序为 %s，与所选程序 %s 不一致（程序与服务关系不匹配）", service, svcClean, progClean)
		}
	}
	return nil
}

// rulesSameRuleContent 比较规则持久条件内容，不受 Version/Active 计算字段影响。
func rulesSameRuleContent(a, b Rule) bool {
	return a.ID == b.ID &&
		a.Name == b.Name && a.Description == b.Description && a.Group == b.Group &&
		a.Enabled == b.Enabled && a.Direction == b.Direction && a.Action == b.Action &&
		a.Protocol == b.Protocol && a.ICMP == b.ICMP &&
		a.Program == b.Program && a.Service == b.Service &&
		a.LocalAddr == b.LocalAddr && a.RemoteAddr == b.RemoteAddr &&
		a.LocalPort == b.LocalPort && a.RemotePort == b.RemotePort &&
		a.InterfaceType == b.InterfaceType &&
		slices.Equal(a.Interfaces, b.Interfaces) && slices.Equal(a.Profiles, b.Profiles)
}

func rulesBitmaskFromProfiles(profiles []string) (uint16, error) {
	p, err := normalizeProfiles(profiles)
	if err != nil {
		return 0, err
	}
	if len(p) == 1 && p[0] == Any {
		return 0, nil
	}
	var mask uint16
	for _, name := range p {
		switch name {
		case Domain:
			mask |= 1
		case Private:
			mask |= 2
		case Public:
			mask |= 4
		}
	}
	return mask, nil
}

func rulesProfilesArrayForCIM(s string) []string {
	t := strings.TrimSpace(s)
	if t == Any || strings.EqualFold(t, "Any") {
		return []string{"Any"}
	}
	parts := strings.Split(t, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func rulesPortsArrayForWrite(portStr, rawJSON, beforePort string, beforeExtra map[string]string) ([]string, error) {
	if beforeExtra != nil && rawJSON != "" && portStr == beforePort {
		var raw []string
		if err := json.Unmarshal([]byte(rawJSON), &raw); err == nil && len(raw) > 0 {
			return raw, nil
		}
	}
	return rulesProfilesArrayForCIM(portStr), nil
}

func rulesAddressesArrayForWrite(addrStr, rawJSON, beforeAddr string, preserveRaw bool) ([]string, error) {
	if preserveRaw && rawJSON != "" && addrStr == beforeAddr {
		var raw []string
		if err := json.Unmarshal([]byte(rawJSON), &raw); err == nil && len(raw) > 0 {
			return raw, nil
		}
	}
	return rulesProfilesArrayForCIM(addrStr), nil
}

func rulesInterfaceAliasArrayForWrite(target Rule, before *Rule, adapters []Adapter) ([]string, error) {
	if len(target.Interfaces) == 1 && target.Interfaces[0] == Any {
		return []string{"Any"}, nil
	}
	if len(target.Interfaces) == 0 {
		return nil, errors.New("网卡列表为空，拒绝写入（不能将未知网卡扩展为全部网卡）")
	}
	byGUID := map[string]string{}
	byName := map[string]int{}
	for _, a := range adapters {
		byName[strings.ToLower(a.Name)]++
		if a.Up && a.Problem == "" && rulesIsGUIDText(a.GUID) {
			byGUID[rulesNormalizeGUID(a.GUID)] = a.Name
		}
	}
	var out []string
	for _, g := range target.Interfaces {
		ng := rulesNormalizeGUID(g)
		name, ok := byGUID[ng]
		if !ok || strings.TrimSpace(name) == "" || byName[strings.ToLower(name)] != 1 || strings.ContainsAny(name, "*?[]") {
			return nil, fmt.Errorf("网卡 GUID %s 未在当前适配器中核实，拒绝按名称写入", g)
		}
		out = append(out, name)
	}
	return out, nil
}

func rulesInterfaceTypeUint32(s string) (uint32, error) {
	switch strings.TrimSpace(s) {
	case "", Any:
		return 0, nil
	case RuleIfaceWired:
		return 1, nil
	case RuleIfaceWireless:
		return 2, nil
	case RuleIfaceRemoteAccess:
		return 4, nil
	default:
		n, err := strconv.ParseUint(strings.TrimSpace(s), 10, 32)
		if err != nil {
			return 0, fmt.Errorf("网卡类型条件 %q 无法转换为原生位掩码", s)
		}
		return uint32(n), nil
	}
}

func rulesCtxPutUint32(ctx unsafe.Pointer, key string, val uint32) error {
	v := rulesVarUint32(val)
	defer rulesVarClear(&v)
	ws, err := windows.UTF16PtrFromString(key)
	if err != nil {
		return err
	}
	hr := rulesComCall(ctx, 8, uintptr(unsafe.Pointer(ws)), 0, uintptr(unsafe.Pointer(&v)))
	if int32(hr) < 0 {
		return rulesHResultErr("设置上下文选项 "+key, hr)
	}
	return nil
}

// rulesPutFilterFields 将已展开目标规则的条件写入指定类型的筛选器实例。
// 只 Put 该筛选器自身管理的属性，Package、DynamicTransport、安全条件等其他原生属性保持原样。
func rulesPutFilterFields(obj unsafe.Pointer, cat string, target Rule, before *Rule, adapters []Adapter) error {
	switch cat {
	case "port":
		if err := rulesObjPutStr(obj, "Protocol", rulesNativeProtocol(target.Protocol)); err != nil {
			return err
		}
		var beforeLP, beforeRP string
		var beforeExtra map[string]string
		if before != nil {
			beforeLP, beforeRP = before.LocalPort, before.RemotePort
			beforeExtra = before.Extra
		}
		lRaw, rRaw := "", ""
		if target.Extra != nil {
			lRaw, rRaw = target.Extra["LocalPortRaw"], target.Extra["RemotePortRaw"]
		}
		lp, err := rulesPortsArrayForWrite(target.LocalPort, lRaw, beforeLP, beforeExtra)
		if err != nil {
			return err
		}
		rp, err := rulesPortsArrayForWrite(target.RemotePort, rRaw, beforeRP, beforeExtra)
		if err != nil {
			return err
		}
		if err := rulesObjPutStrings(obj, "LocalPort", lp); err != nil {
			return err
		}
		if err := rulesObjPutStrings(obj, "RemotePort", rp); err != nil {
			return err
		}
		if target.Protocol == ICMPv4 || target.Protocol == ICMPv6 {
			icmpItems := []string{"Any"}
			if normalizeAnyToken(target.ICMP) != Any {
				icmpItems = rulesProfilesArrayForCIM(target.ICMP)
			}
			if err := rulesObjPutStrings(obj, "IcmpType", icmpItems); err != nil {
				return err
			}
		}
	case "address":
		var beforeLA, beforeRA string
		preserve := before != nil && before.Extra != nil && before.Extra["AddressKeyword"] == "1"
		if before != nil {
			beforeLA, beforeRA = before.LocalAddr, before.RemoteAddr
		}
		lRaw, rRaw := "", ""
		if target.Extra != nil {
			lRaw, rRaw = target.Extra["LocalAddressRaw"], target.Extra["RemoteAddressRaw"]
		}
		la, err := rulesAddressesArrayForWrite(target.LocalAddr, lRaw, beforeLA, preserve)
		if err != nil {
			return err
		}
		ra, err := rulesAddressesArrayForWrite(target.RemoteAddr, rRaw, beforeRA, preserve)
		if err != nil {
			return err
		}
		if err := rulesObjPutStrings(obj, "LocalAddress", la); err != nil {
			return err
		}
		if err := rulesObjPutStrings(obj, "RemoteAddress", ra); err != nil {
			return err
		}
	case "application":
		prog := target.Program
		if normalizeAnyToken(prog) != Any {
			prog = expandWindowsEnv(prog)
		} else {
			prog = "Any"
		}
		if err := rulesObjPutStr(obj, "AppPath", prog); err != nil {
			return err
		}
	case "interface":
		aliases, err := rulesInterfaceAliasArrayForWrite(target, before, adapters)
		if err != nil {
			return err
		}
		if err := rulesObjPutStrings(obj, "InterfaceAlias", aliases); err != nil {
			return err
		}
	case "interfaceType":
		v, err := rulesInterfaceTypeUint32(target.InterfaceType)
		if err != nil {
			return err
		}
		if err := rulesObjPutUint32(obj, "InterfaceType", v); err != nil {
			return err
		}
	case "service":
		svc := normalizeAnyToken(target.Service)
		if svc == Any || svc == "" {
			svc = "Any"
		}
		if err := rulesObjPutStr(obj, "ServiceName", svc); err != nil {
			return err
		}
	}
	return nil
}

type rulesAssocFilterTarget struct {
	partRef string
	relPath string
}

func rulesFindAssociatedFilters(ctx context.Context, sess *rulesWmiSession, spec rulesFilterCategorySpec, wctx unsafe.Pointer, nativeID string) ([]rulesAssocFilterTarget, error) {
	// 先读取筛选器 Name -> 路径映射，再读关联。
	byName := map[string]string{}
	err := sess.enumEach(ctx, spec.filterClass, wctx, func(obj unsafe.Pointer) error {
		name, _, err := rulesObjStr(obj, "Name")
		if err != nil {
			return err
		}
		rel, _, err := rulesObjPath(obj)
		if err != nil {
			return err
		}
		if name != "" {
			byName[name] = rel
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	relMap := byName

	var found []rulesAssocFilterTarget
	err = sess.enumEach(ctx, spec.assocClass, wctx, func(obj unsafe.Pointer) error {
		gc, _, err := rulesObjStr(obj, "GroupComponent")
		if err != nil {
			return err
		}
		pc, _, err := rulesObjStr(obj, "PartComponent")
		if err != nil {
			return err
		}
		gk := rulesParseRefKeys(gc)
		gid := firstNonEmpty(gk["InstanceID"], gk["PolicyRuleName"])
		if gid != nativeID {
			return nil
		}
		pk := rulesParseRefKeys(pc)
		pname := firstNonEmpty(pk["Name"], pk["InstanceID"], pk["PolicyRuleName"])
		rel := relMap[pname]
		found = append(found, rulesAssocFilterTarget{partRef: pc, relPath: rel})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return found, nil
}

func (sess *rulesWmiSession) findFilterInstanceByKey(ctx context.Context, className, filterName string, wctx unsafe.Pointer) (obj unsafe.Pointer, fullPath, relPath string, err error) {
	var found unsafe.Pointer
	var fFull, fRel string
	enumErr := sess.enumEach(ctx, className, wctx, func(o unsafe.Pointer) error {
		n, _, err := rulesObjStr(o, "Name")
		if err != nil {
			return err
		}
		if n != filterName {
			return nil
		}
		full, _ := rulesObjStrSafe(o, "__PATH")
		rel, _ := rulesObjStrSafe(o, "__RELPATH")
		found = o
		rulesComCall(o, 1) // AddRef，抵消枚举回调返回后的 Release
		fFull, fRel = full, rel
		return nil
	})
	if enumErr != nil {
		return nil, "", "", enumErr
	}
	if found == nil {
		return nil, "", "", fmt.Errorf("回读筛选器 %s 未找到指定键 %s", className, filterName)
	}
	return found, fFull, fRel, nil
}

func rulesObjStrSafe(obj unsafe.Pointer, name string) (string, error) {
	s, _, err := rulesObjStr(obj, name)
	return s, err
}

func (sess *rulesWmiSession) findRuleRelPathsByNativeID(ctx context.Context, targetID string, wctx unsafe.Pointer) (relPaths []string, fullPaths []string, err error) {
	err = sess.enumEach(ctx, "MSFT_NetFirewallRule", wctx, func(o unsafe.Pointer) error {
		id, _, err := rulesObjStr(o, "InstanceID")
		if err != nil {
			return err
		}
		prn, _, _ := rulesObjStr(o, "PolicyRuleName")
		match := id != "" && id == targetID
		if !match && id == "" && prn == targetID {
			match = true
		}
		if !match && rulesIsGUIDText(targetID) && (strings.EqualFold(id, targetID) || strings.EqualFold(prn, targetID)) {
			match = true
		}
		if !match {
			return nil
		}
		rel, full, err := rulesObjPath(o)
		if err != nil {
			return err
		}
		relPaths = append(relPaths, rel)
		fullPaths = append(fullPaths, full)
		return nil
	})
	return relPaths, fullPaths, err
}

type rulesLiveStoreView struct {
	byID    map[string][]Rule
	idToRel map[string][]string
}

func rulesLoadLivePersistentView(ctx context.Context, sess *rulesWmiSession, targetID string) (*rulesLiveStoreView, error) {
	if exact, rel, err := rulesExactStore(ctx, sess, rulesStorePersistent, targetID); err == nil {
		ads, adErr := rulesReadAdapters()
		device := rulesDeviceID()
		if adErr == nil && device != "" {
			r := rulesBuildRuleFromRaw(device, rulesStorePersistent, exact.rules[0], exact.filters, ads, true, 1)
			if r.Writable && len(r.Missing) == 0 && r.Instance != "" {
				return &rulesLiveStoreView{byID: map[string][]Rule{targetID: {r}}, idToRel: map[string][]string{targetID: {rel}}}, nil
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	wctx, err := rulesNewWmiContext(rulesStorePersistent)
	if err != nil {
		return nil, err
	}
	defer rulesComRelease(wctx)
	missing := []string{}
	snap, err := rulesReadStoreSnapshot(ctx, sess, rulesStorePersistent, &missing)
	if err != nil {
		return nil, fmt.Errorf("回读 PersistentStore 失败：%w", err)
	}
	if len(missing) != 0 {
		return nil, fmt.Errorf("持久策略缺少来源：%s", strings.Join(missing, "、"))
	}
	adapters, aErr := rulesReadAdapters()
	if aErr != nil {
		return nil, fmt.Errorf("读取网卡列表失败：%w", aErr)
	}

	v := &rulesLiveStoreView{byID: map[string][]Rule{}, idToRel: map[string][]string{}}
	err = sess.enumEach(ctx, "MSFT_NetFirewallRule", wctx, func(o unsafe.Pointer) error {
		id, _, err := rulesObjStr(o, "InstanceID")
		if err != nil {
			return err
		}
		if id == "" {
			id, _, _ = rulesObjStr(o, "PolicyRuleName")
		}
		rel, _, err := rulesObjPath(o)
		if err != nil {
			return err
		}
		v.idToRel[id] = append(v.idToRel[id], rel)
		return nil
	})
	if err != nil {
		return nil, err
	}
	idCounts := map[string]int{}
	for _, rp := range snap.rules {
		idCounts[rp.nativeID]++
	}
	device := rulesDeviceID()
	if device == "" {
		return nil, errors.New("本机唯一标识不可用")
	}
	for _, rp := range snap.rules {
		b := rulesBuildRuleFromRaw(device, rulesStorePersistent, rp, snap.filters, adapters, true, idCounts[rp.nativeID])
		v.byID[rp.nativeID] = append(v.byID[rp.nativeID], b)
	}
	return v, nil
}

// WriteStep 按原生唯一标识精确执行一项已确认的系统步骤。纯标签变更不在此处理。
func WriteStep(ctx context.Context, s Step) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.Kind == Labels {
		return errors.New("纯标签变更由本地标签存储处理，不写入 Windows 策略")
	}
	if s.After != nil && (len(s.After.Missing) != 0 || s.After.Extra["UnsupportedConditions"] != "") {
		return errors.New("目标含缺失或不可完整重现的条件，已停止写入")
	}
	if s.Kind == Settings {
		return rulesWriteSettingsStep(ctx, s)
	}
	return withRulesCOM(ctx, func() error {
		switch s.Kind {
		case Create, Edit, Enable, Disable, Delete:
			sess, err := rulesOpenWmiSession()
			if err != nil {
				return err
			}
			defer sess.close()
			if s.Kind == Enable || s.Kind == Disable || s.Kind == Delete {
				if err := rulesRequireOriginal(ctx, sess, s.Before); err != nil {
					return err
				}
			}
			switch s.Kind {
			case Create:
				return rulesWriteCreateRule(ctx, sess, s)
			case Edit:
				return rulesWriteEditRule(ctx, sess, s)
			case Enable, Disable:
				return rulesWriteToggleRule(ctx, sess, s)
			case Delete:
				return rulesWriteDeleteRule(ctx, sess, s)
			}
		}
		return fmt.Errorf("不支持的原生步骤类型 %q", s.Kind)
	})
}

func rulesRequireOriginal(ctx context.Context, sess *rulesWmiSession, original *Rule) error {
	if original == nil || !original.ID.Valid() || original.Instance == "" {
		return errors.New("原生规则身份不完整")
	}
	view, err := rulesLoadLivePersistentView(ctx, sess, original.ID.Name)
	if err != nil {
		return err
	}
	rows := view.byID[original.ID.Name]
	if len(rows) != 1 || !rows[0].Writable || rows[0].Key() != original.Key() || !rulesSameRuleContent(*original, rows[0]) {
		return errors.New("原生规则、条件或可写性已变化，请重新读取")
	}
	return nil
}

// 先写停用状态，按唯一原生标识读回全部筛选器，证实范围未被放宽才启用。
func rulesFinishStaged(ctx context.Context, sess *rulesWmiSession, target Rule) error {
	view, err := rulesLoadLivePersistentView(ctx, sess, target.ID.Name)
	if err != nil {
		return fmt.Errorf("读取暂存规则失败，未执行启用：%w", err)
	}
	list := view.byID[target.ID.Name]
	if len(list) != 1 || !list[0].Writable || list[0].Enabled {
		return errors.New("暂存规则身份、可写性或停用状态不符，未执行启用")
	}
	expected := target
	expected.Enabled = false
	if !ChangeRuleMatchesTarget(list[0], expected) {
		return errors.New("暂存规则的原生条件与预览不一致，保持停用，请查看恢复记录")
	}
	if !target.Enabled {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	paths := view.idToRel[target.ID.Name]
	if len(paths) != 1 || paths[0] == "" {
		return errors.New("暂存对象路径不唯一，未执行启用")
	}
	return rulesToggleAtPath(ctx, sess, Step{Kind: Enable, Before: &list[0], After: &target}, paths[0])
}

func rulesWriteCreateRule(ctx context.Context, sess *rulesWmiSession, s Step) error {
	if s.After == nil {
		return errors.New("新增步骤缺少 After 目标规则")
	}
	if strings.TrimSpace(s.After.Name) == "" {
		return errors.New("规则名称不能为空")
	}
	expanded, err := ExpandRule(ctx, Policy{}, *s.After)
	if err != nil {
		return err
	}
	if len(expanded) != 1 {
		return fmt.Errorf("目标草稿可拆分为 %d 条规则，请先用 ExpandRule 拆分后逐项提交", len(expanded))
	}
	target := expanded[0]
	if err := ValidateProgramService(target.Program, target.Service); err != nil {
		return err
	}

	nativeID := strings.TrimSpace(target.ID.Name)
	if nativeID == "" {
		return errors.New("新增步骤缺少预览时确定的原生标识")
	}
	if len(nativeID) > 200 || strings.ContainsAny(nativeID, "\r\n\x00\"") {
		return errors.New("原生规则标识包含非法字符或过长")
	}

	wctx, err := rulesNewWmiContext(rulesStorePersistent)
	if err != nil {
		return err
	}
	defer rulesComRelease(wctx)

	// 已在快照前后核实完整策略中该标识不存在，创建仍强制 CreateOnly。
	if protected, _ := ctx.Value(guardedChangeKey{}).(string); protected != nativeID {
		existing, _, err := sess.findRuleRelPathsByNativeID(ctx, nativeID, wctx)
		if err != nil {
			return err
		}
		if len(existing) > 0 {
			return fmt.Errorf("原生标识 %s 已存在于 PersistentStore，拒绝覆盖", nativeID)
		}
	}

	// 读取当前网卡以按 GUID 核实并映射别名。
	adapters, aErr := rulesReadAdapters()
	if aErr != nil {
		return fmt.Errorf("读取网卡列表失败，无法核对 GUID：%w", aErr)
	}

	// 使用原生 CIM CreateInstance 操作选项一次创建规则及其内嵌筛选器（与 NetSecurity New 语义一致）。
	if err := rulesCtxPutStr(wctx, "Protocol", rulesNativeProtocol(target.Protocol)); err != nil {
		return err
	}
	if err := rulesCtxPutStrArray(wctx, "LocalAddress", rulesProfilesArrayForCIM(target.LocalAddr)); err != nil {
		return err
	}
	if err := rulesCtxPutStrArray(wctx, "RemoteAddress", rulesProfilesArrayForCIM(target.RemoteAddr)); err != nil {
		return err
	}
	if err := rulesCtxPutStrArray(wctx, "LocalPort", rulesProfilesArrayForCIM(target.LocalPort)); err != nil {
		return err
	}
	if err := rulesCtxPutStrArray(wctx, "RemotePort", rulesProfilesArrayForCIM(target.RemotePort)); err != nil {
		return err
	}
	if target.Protocol == ICMPv4 || target.Protocol == ICMPv6 {
		icmpItems := []string{"Any"}
		if normalizeAnyToken(target.ICMP) != Any {
			icmpItems = rulesProfilesArrayForCIM(target.ICMP)
		}
		if err := rulesCtxPutStrArray(wctx, "IcmpType", icmpItems); err != nil {
			return err
		}
	}
	prog := "Any"
	if normalizeAnyToken(target.Program) != Any {
		prog = expandWindowsEnv(target.Program)
	}
	if err := rulesCtxPutStr(wctx, "Program", prog); err != nil {
		return err
	}
	svcName := "Any"
	if normalizeAnyToken(target.Service) != Any {
		svcName = target.Service
	}
	if err := rulesCtxPutStr(wctx, "Service", svcName); err != nil {
		return err
	}
	if !(len(target.Interfaces) == 1 && target.Interfaces[0] == Any) {
		aliases, err := rulesInterfaceAliasArrayForWrite(target, nil, adapters)
		if err != nil {
			return err
		}
		if err := rulesCtxPutStrArray(wctx, "InterfaceAlias", aliases); err != nil {
			return err
		}
	}
	if itVal, err := rulesInterfaceTypeUint32(target.InterfaceType); err != nil {
		return err
	} else if itVal != 0 {
		if err := rulesCtxPutUint32(wctx, "InterfaceType", itVal); err != nil {
			return err
		}
	}

	inst, err := sess.spawnInstance("MSFT_NetFirewallRule")
	if err != nil {
		return err
	}
	defer rulesComRelease(inst)

	profMask, err := rulesBitmaskFromProfiles(target.Profiles)
	if err != nil {
		return err
	}
	dirVal := uint16(1)
	if target.Direction == Outbound {
		dirVal = 2
	}
	actVal := uint16(2)
	if target.Action == Block {
		actVal = 4
	}
	enVal := uint16(2)

	for _, kv := range []struct{ k, v string }{
		{"InstanceID", nativeID},
		{"ElementName", target.Name},
		{"Description", target.Description},
	} {
		if err := rulesObjPutStr(inst, kv.k, kv.v); err != nil {
			return err
		}
	}
	if target.Group != "" {
		if err := rulesObjPutStr(inst, "RuleGroup", target.Group); err != nil {
			return err
		}
	}
	for _, p := range []struct {
		name string
		val  uint16
	}{{"Enabled", enVal}, {"Direction", dirVal}, {"Action", actVal}, {"Profiles", profMask}} {
		if err := rulesObjPutUint16(inst, p.name, p.val); err != nil {
			return err
		}
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	if err := sess.putInstance(inst, rulesWBEMFlagCreateOnly, wctx); err != nil {
		return fmt.Errorf("创建原生防火墙规则失败：%w", err)
	}

	// 暂存核对同时验证原生身份和所有筛选器，避免再枚举一次规则表。
	return rulesFinishStaged(ctx, sess, target)
}

func rulesSyncEditFilters(ctx context.Context, sess *rulesWmiSession, nativeID, ruleFullPath string, target Rule, before Rule, adapters []Adapter) error {
	// 只同步可完整表达的六类条件筛选器；security 筛选器保持原生原值不触碰。
	cats := []rulesFilterCategorySpec{
		rulesFilterCategorySpecs[0], // port
		rulesFilterCategorySpecs[1], // address
		rulesFilterCategorySpecs[2], // application
		rulesFilterCategorySpecs[3], // interface
		rulesFilterCategorySpecs[4], // interfaceType
		rulesFilterCategorySpecs[5], // service
	}
	wctx, err := rulesNewWmiContext(rulesStorePersistent)
	if err != nil {
		return err
	}
	defer rulesComRelease(wctx)

	for _, spec := range cats {
		found, err := rulesFindAssociatedFilters(ctx, sess, spec, wctx, nativeID)
		if err != nil {
			return fmt.Errorf("核对现有 %s 筛选器关联失败：%w", spec.key, err)
		}
		if len(found) > 1 {
			return fmt.Errorf("规则关联了 %d 个 %s 筛选器，超出单筛选器编辑能力，已停止写入", len(found), spec.key)
		}
		if len(found) == 1 {
			filterObj, err := sess.getObject(found[0].partRef, wctx)
			if err != nil || filterObj == nil {
				return fmt.Errorf("按原生引用读取 %s 筛选器失败：%w", spec.key, err)
			}
			err = rulesPutFilterFields(filterObj, spec.key, target, &before, adapters)
			if err == nil {
				err = sess.putInstance(filterObj, rulesWBEMFlagUpdateOnly, wctx)
			}
			rulesComRelease(filterObj)
			if err != nil {
				return fmt.Errorf("更新 %s 筛选器失败：%w", spec.key, err)
			}
			continue
		}

		// 原先该筛选器为隐式 Any，而目标改为具体条件：创建筛选器实例并建立原生关联。
		filterName := nativeID
		if len(found) == 0 && spec.key == "interface" {
			// 只有目标确实为指定网卡时才新建；全部网卡时保持无显式筛选器。
			if len(target.Interfaces) == 1 && target.Interfaces[0] == Any {
				continue
			}
		}
		inst, err := sess.spawnInstance(spec.filterClass)
		if err != nil {
			return err
		}
		err = rulesObjPutStr(inst, "Name", filterName)
		if err == nil {
			_ = rulesObjPutStr(inst, "CreationClassName", spec.filterClass)
			_ = rulesObjPutStr(inst, "SystemCreationClassName", "CIM_ComputerSystem")
			_ = rulesObjPutStr(inst, "SystemName", rulesLocalDeviceName())
			err = rulesPutFilterFields(inst, spec.key, target, nil, adapters)
		}
		if err == nil {
			err = sess.putInstance(inst, rulesWBEMFlagCreateOnly, wctx)
		}
		rulesComRelease(inst)
		if err != nil {
			return fmt.Errorf("新建 %s 筛选器失败：%w", spec.key, err)
		}

		fObj, fFull, fRel, err := sess.findFilterInstanceByKey(ctx, spec.filterClass, filterName, wctx)
		if fObj != nil {
			rulesComRelease(fObj)
		}
		if err != nil {
			return err
		}
		partPath := fFull
		if partPath == "" {
			partPath = fRel
		}
		rulePath := ruleFullPath
		assocInst, err := sess.spawnInstance(spec.assocClass)
		if err != nil {
			return err
		}
		gv, _ := rulesVarFromBSTR(rulePath)
		pv, _ := rulesVarFromBSTR(partPath)
		err = rulesObjPut(assocInst, "GroupComponent", &gv, 102) // CIM_REFERENCE
		rulesVarClear(&gv)
		if err == nil {
			err = rulesObjPut(assocInst, "PartComponent", &pv, 102)
		}
		rulesVarClear(&pv)
		if err == nil {
			err = sess.putInstance(assocInst, rulesWBEMFlagCreateOnly, wctx)
		}
		rulesComRelease(assocInst)
		if err != nil {
			return fmt.Errorf("建立规则与 %s 筛选器关联失败：%w", spec.key, err)
		}
	}
	return nil
}

func rulesWriteEditRule(ctx context.Context, sess *rulesWmiSession, s Step) error {
	if s.Before == nil || s.After == nil {
		return errors.New("编辑步骤必须同时提供 Before 与 After")
	}
	beforeID := strings.TrimSpace(s.Before.ID.Name)
	if beforeID == "" {
		return errors.New("缺少原生规则标识 ID.Name，拒绝按显示名编辑")
	}
	if s.Before.ID.Store != "" && s.Before.ID.Store != rulesStorePersistent {
		return errors.New("非 PersistentStore 本地规则禁止编辑覆盖")
	}
	if strings.TrimSpace(s.After.ID.Name) != "" && s.After.ID.Name != beforeID {
		return errors.New("编辑步骤不允许更改原生规则标识 ID.Name")
	}
	if strings.TrimSpace(s.After.Name) == "" {
		return errors.New("规则名称不能为空")
	}
	expanded, err := ExpandRule(ctx, Policy{}, *s.After)
	if err != nil {
		return err
	}
	if len(expanded) != 1 {
		return fmt.Errorf("编辑目标拆分为 %d 条规则，请先用 ExpandRule 生成成组拆分步骤", len(expanded))
	}
	target := expanded[0]
	target.ID.Name = beforeID

	adapters, aErr := rulesReadAdapters()
	if aErr != nil {
		return fmt.Errorf("读取网卡失败，无法核对 GUID：%w", aErr)
	}
	// 检查网卡选择对应的原生约束在写入前仍可解析。
	if _, err := rulesInterfaceAliasArrayForWrite(target, s.Before, adapters); err != nil {
		return err
	}

	if target.Program != s.Before.Program || target.Service != s.Before.Service {
		if err := ValidateProgramService(target.Program, target.Service); err != nil {
			return err
		}
	} else if target.Program != Any {
		if err := validateRuleProgramFormat(target.Program); err != nil {
			return err
		}
	}

	view, err := rulesLoadLivePersistentView(ctx, sess, beforeID)
	if err != nil {
		return err
	}
	lives := view.byID[beforeID]
	if len(lives) != 1 || len(view.idToRel[beforeID]) != 1 {
		return fmt.Errorf("原生标识 %s 在 PersistentStore 中匹配到 %d 个实例，停止写入", beforeID, len(lives))
	}
	live := lives[0]
	if !live.Writable {
		return fmt.Errorf("当前原生规则只读或条件不可完整保留：%s", live.ReadOnlyReason)
	}
	if s.Before.Key() != live.Key() || !rulesSameRuleContent(*s.Before, live) {
		return errors.New("原规则已在外部被修改，与 Before 快照不一致；已停止写入，请重新读取并预览")
	}
	if live.Enabled && live.Action == Block && !ChangeSameConditions(live, target) {
		return errors.New("生效中的阻止规则须先建立替换项，再按预览移除原项")
	}

	// 地址关键字仅在未修改时原样保留；若用户改为规范地址则由新值替换。
	targetExtra := map[string]string{}
	for k, v := range target.Extra {
		targetExtra[k] = v
	}
	if s.Before.Extra != nil {
		if _, ok := targetExtra["LocalPortRaw"]; !ok {
			if v := s.Before.Extra["LocalPortRaw"]; v != "" && target.LocalPort == s.Before.LocalPort {
				targetExtra["LocalPortRaw"] = v
			}
		}
		if v := s.Before.Extra["RemotePortRaw"]; v != "" && target.RemotePort == s.Before.RemotePort && targetExtra["RemotePortRaw"] == "" {
			targetExtra["RemotePortRaw"] = v
		}
		if v := s.Before.Extra["LocalAddressRaw"]; v != "" && target.LocalAddr == s.Before.LocalAddr && targetExtra["LocalAddressRaw"] == "" {
			targetExtra["LocalAddressRaw"] = v
		}
		if v := s.Before.Extra["RemoteAddressRaw"]; v != "" && target.RemoteAddr == s.Before.RemoteAddr && targetExtra["RemoteAddressRaw"] == "" {
			targetExtra["RemoteAddressRaw"] = v
		}
		if v := s.Before.Extra["AddressKeyword"]; v != "" {
			targetExtra["AddressKeyword"] = v
		}
	}
	target.Extra = targetExtra

	// 先更新规则标量字段。
	relPath := view.idToRel[beforeID][0]
	wctx, err := rulesNewWmiContext(rulesStorePersistent)
	if err != nil {
		return err
	}
	defer rulesComRelease(wctx)
	rObj, err := sess.getObject(relPath, wctx)
	if err != nil {
		return err
	}
	profMask, err := rulesBitmaskFromProfiles(target.Profiles)
	if err != nil {
		rulesComRelease(rObj)
		return err
	}
	dirVal := uint16(1)
	if target.Direction == Outbound {
		dirVal = 2
	}
	actVal := uint16(2)
	if target.Action == Block {
		actVal = 4
	}
	// 标签、名称与描述的变更不用重写筛选器；其他编辑在停用状态下逐项提交。
	metadataOnly := ChangeSameConditions(live, target)
	if live.Name != target.Name {
		err = rulesObjPutStr(rObj, "ElementName", target.Name)
	}
	if err == nil && live.Description != target.Description {
		err = rulesObjPutStr(rObj, "Description", target.Description)
	}
	if !metadataOnly && err == nil {
		err = rulesObjPutUint16(rObj, "Enabled", 2)
	}
	if !metadataOnly && err == nil {
		err = rulesObjPutUint16(rObj, "Direction", dirVal)
	}
	if !metadataOnly && err == nil {
		err = rulesObjPutUint16(rObj, "Action", actVal)
	}
	if !metadataOnly && err == nil {
		err = rulesObjPutUint16(rObj, "Profiles", profMask)
	}
	if err == nil {
		err = sess.putInstance(rObj, rulesWBEMFlagUpdateOnly, wctx)
	}
	fullPath, _ := rulesObjStrSafe(rObj, "__PATH")
	rulesComRelease(rObj)
	if err != nil {
		return fmt.Errorf("更新规则基本字段失败：%w", err)
	}
	if metadataOnly {
		return nil
	}

	rulePathForRef := fullPath
	if rulePathForRef == "" {
		rulePathForRef = relPath
	}
	if err := rulesSyncEditFilters(ctx, sess, beforeID, rulePathForRef, target, *s.Before, adapters); err != nil {
		return err
	}

	return rulesFinishStaged(ctx, sess, target)
}

func rulesWriteToggleRule(ctx context.Context, sess *rulesWmiSession, s Step) error {
	return rulesToggleAtPath(ctx, sess, s, "")
}

func rulesToggleAtPath(ctx context.Context, sess *rulesWmiSession, s Step, path string) error {
	ref := s.Before
	if ref == nil {
		ref = s.After
	}
	if ref == nil || strings.TrimSpace(ref.ID.Name) == "" {
		return errors.New("启停步骤缺少原生规则标识")
	}
	targetEnabled := s.Kind == Enable
	wctx, err := rulesNewWmiContext(rulesStorePersistent)
	if err != nil {
		return err
	}
	defer rulesComRelease(wctx)
	if path == "" {
		relList, _, err := sess.findRuleRelPathsByNativeID(ctx, ref.ID.Name, wctx)
		if err != nil {
			return err
		}
		if len(relList) != 1 {
			return fmt.Errorf("原生标识匹配到 %d 个持久规则，启停已停止", len(relList))
		}
		path = relList[0]
	}

	// 通过原生精确对象路径只修改 Enabled（使用实例方法 Enable/Disable 保留其他全部条件）。
	relObj, err := sess.getObject(path, wctx)
	if err != nil {
		return err
	}
	live, err := rulesReadRuleProps(relObj)
	rulesComRelease(relObj)
	if err != nil {
		return err
	}
	if firstNonEmpty(live.instanceID, live.policyRuleName) != ref.ID.Name || live.installDate != ref.Extra["InstallDate"] ||
		(live.enabled != 1 && live.enabled != 2) || (live.enabled == 1) != ref.Enabled {
		return errors.New("启停前规则实例或状态已变化，请重新预览")
	}
	pst := live.policyStoreType
	// 原生来源保护：不依赖调用方传入的 Origin 文本。
	if pst == 2 || pst == 5 || pst == 6 || ref.Origin == OriginGPO || ref.Origin == OriginMDM {
		return errors.New("受管来源规则（组策略/MDM/系统硬编码）禁止本地启停")
	}
	method := "Disable"
	if targetEnabled {
		method = "Enable"
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := sess.execMethod(path, method, wctx); err != nil {
		return err
	}
	backObj, err := sess.getObject(path, wctx)
	if err != nil {
		return fmt.Errorf("启停后回读失败：%w", err)
	}
	defer rulesComRelease(backObj)
	got, ok, err := rulesObjUint(backObj, "Enabled")
	if err != nil || !ok {
		return errors.New("启停后未能读取 Enabled 字段")
	}
	isEnabled := got == 1
	if isEnabled != targetEnabled {
		return fmt.Errorf("启停回读不一致：期望 Enabled=%v，实际原生值 %d", targetEnabled, got)
	}
	return nil
}

func rulesWriteDeleteRule(ctx context.Context, sess *rulesWmiSession, s Step) error {
	if s.Before == nil || strings.TrimSpace(s.Before.ID.Name) == "" {
		return errors.New("删除步骤缺少 Before 原生规则标识，拒绝按显示名删除")
	}
	nativeID := s.Before.ID.Name
	if s.Before.ID.Store != "" && s.Before.ID.Store != rulesStorePersistent {
		return errors.New("非本地持久规则禁止本地删除（可能来自组策略或动态策略）")
	}
	if s.Before.Origin == OriginGPO || s.Before.Origin == OriginMDM || s.Before.Origin == OriginUnknown {
		return fmt.Errorf("受管来源规则禁止本地删除：%s", s.Before.ReadOnlyReason)
	}
	wctx, err := rulesNewWmiContext(rulesStorePersistent)
	if err != nil {
		return err
	}
	defer rulesComRelease(wctx)
	relList, _, err := sess.findRuleRelPathsByNativeID(ctx, nativeID, wctx)
	if err != nil {
		return err
	}
	if len(relList) == 0 {
		return errors.New("目标规则已不存在（可能已被外部删除），未执行删除")
	}
	if len(relList) > 1 {
		return fmt.Errorf("原生标识匹配到 %d 个对象，拒绝删除", len(relList))
	}

	// 记录同名其他原生标识集合，确保删除后同名对象不受影响。
	sameNameOthers := map[string]int{}
	allIDs := map[string]string{}
	displayName := ""
	err = sess.enumEach(ctx, "MSFT_NetFirewallRule", wctx, func(o unsafe.Pointer) error {
		id, _, _ := rulesObjStr(o, "InstanceID")
		if id == "" {
			id, _, _ = rulesObjStr(o, "PolicyRuleName")
		}
		en, _, _ := rulesObjStr(o, "ElementName")
		allIDs[id] = en
		if id == nativeID {
			displayName = en
		}
		return nil
	})
	if err != nil {
		return err
	}
	// 复核目标来源及状态未在外部变化。
	tObj, err := sess.getObject(relList[0], wctx)
	if err != nil {
		return err
	}
	enU, _, _ := rulesObjUint(tObj, "Enabled")
	dirU, _, _ := rulesObjUint(tObj, "Direction")
	actU, _, _ := rulesObjUint(tObj, "Action")
	pstU, _, _ := rulesObjUint(tObj, "PolicyStoreSourceType")
	rulesComRelease(tObj)
	if pstU == 2 || pstU == 5 || pstU == 6 {
		return errors.New("目标属于组策略/MDM/系统硬编码来源，禁止本地删除")
	}
	if s.Before.Enabled != (enU == 1) || (dirU == 1) != (s.Before.Direction == Inbound) || (dirU == 2) != (s.Before.Direction == Outbound) || (actU == 2) != (s.Before.Action == Allow) {
		return errors.New("删除前核对发现规则状态已在外部变化，请重新预览后再删除")
	}
	for id, name := range allIDs {
		if id != nativeID && name == displayName {
			sameNameOthers[id]++
		}
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	if err := sess.deleteInstance(relList[0], wctx); err != nil {
		return fmt.Errorf("按原生对象路径删除失败：%w", err)
	}

	backRel, _, err := sess.findRuleRelPathsByNativeID(ctx, nativeID, wctx)
	if err != nil {
		return fmt.Errorf("删除后回读失败：%w", err)
	}
	if len(backRel) != 0 {
		return errors.New("删除后原原生实例仍存在（回读验证未通过）")
	}
	afterIDs := map[string]bool{}
	err = sess.enumEach(ctx, "MSFT_NetFirewallRule", wctx, func(o unsafe.Pointer) error {
		id, _, _ := rulesObjStr(o, "InstanceID")
		if id == "" {
			id, _, _ = rulesObjStr(o, "PolicyRuleName")
		}
		en, _, _ := rulesObjStr(o, "ElementName")
		if en == displayName {
			afterIDs[id] = true
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(afterIDs) != len(sameNameOthers) {
		return fmt.Errorf("删除后同名其他规则数量发生变化（删除前 %d，删除后 %d），请立即检查", len(sameNameOthers), len(afterIDs))
	}
	return nil
}

func rulesProfileCIMEnabled(name string) (int, bool) {
	switch name {
	case Domain:
		return 1, true
	case Private:
		return 2, true
	case Public:
		return 4, true
	}
	return 0, false
}

func rulesWriteSettingsStep(ctx context.Context, s Step) error {
	if s.ProfileBefore == nil || s.ProfileAfter == nil {
		return errors.New("配置文件步骤缺少 ProfileBefore/ProfileAfter")
	}
	before, after := s.ProfileBefore, s.ProfileAfter
	if before.Name != after.Name {
		return errors.New("配置文件步骤不允许更改配置文件名称")
	}
	if !before.Writable {
		return fmt.Errorf("配置文件不可写：%s", before.ReadOnlyReason)
	}
	ctype, ok := rulesProfileCIMEnabled(before.Name)
	if !ok {
		return fmt.Errorf("未知配置文件 %q", before.Name)
	}
	for _, act := range []string{after.DefaultInbound, after.DefaultOutbound} {
		if act != Allow && act != Block {
			return fmt.Errorf("默认动作 %q 无效，须为 Allow 或 Block", act)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	return withRulesCOM(ctx, func() error {
		pol2, err := rulesCoCreate(&rulesCLSIDFwPolicy2, &rulesIIDFwPolicy2)
		if err != nil {
			return err
		}
		defer rulesComRelease(pol2)

		liveEnabled, err := rulesComGetProfileBool(pol2, rulesFwGetEnabled, ctype)
		if err != nil {
			return err
		}
		liveIn, err := rulesComGetProfileAction(pol2, rulesFwGetDefInbound, ctype)
		if err != nil {
			return err
		}
		liveOut, err := rulesComGetProfileAction(pol2, rulesFwGetDefOutbound, ctype)
		if err != nil {
			return err
		}
		if liveEnabled != before.Enabled || liveIn != before.DefaultInbound || liveOut != before.DefaultOutbound {
			return errors.New("配置文件设置已在外部变更，与 Before 不一致，请重新预览")
		}

		vb := func(b bool) uintptr {
			if b {
				return 0xffff
			}
			return 0
		}
		if before.Enabled != after.Enabled {
			hr := rulesComCall(pol2, rulesFwPutEnabled, uintptr(ctype), vb(after.Enabled))
			if int32(hr) < 0 {
				return rulesHResultErr("修改配置文件防火墙开关", hr)
			}
		}
		comAct := func(a string) uintptr {
			if a == Allow {
				return 1
			}
			return 0
		}
		if before.DefaultInbound != after.DefaultInbound {
			hr := rulesComCall(pol2, rulesFwPutDefInbound, uintptr(ctype), comAct(after.DefaultInbound))
			if int32(hr) < 0 {
				return rulesHResultErr("修改默认入站动作", hr)
			}
		}
		if before.DefaultOutbound != after.DefaultOutbound {
			hr := rulesComCall(pol2, rulesFwPutDefOutbound, uintptr(ctype), comAct(after.DefaultOutbound))
			if int32(hr) < 0 {
				return rulesHResultErr("修改默认出站动作", hr)
			}
		}
		if before.BlockAll != after.BlockAll {
			hr := rulesComCall(pol2, rulesFwPutBlockAll, uintptr(ctype), vb(after.BlockAll))
			if int32(hr) < 0 {
				return rulesHResultErr("修改阻止所有入站例外", hr)
			}
		}

		if before.MergeLocal != after.MergeLocal {
			sess, err := rulesOpenWmiSession()
			if err != nil {
				return err
			}
			defer sess.close()
			wctx, err := rulesNewWmiContext(rulesStorePersistent)
			if err != nil {
				return err
			}
			defer rulesComRelease(wctx)
			doneUpdate := false
			err = sess.enumEach(ctx, "MSFT_NetFirewallProfile", wctx, func(o unsafe.Pointer) error {
				n, _, _ := rulesObjStr(o, "Name")
				if !strings.EqualFold(n, before.Name) {
					return nil
				}
				v := uint16(0)
				if after.MergeLocal {
					v = 1
				}
				if err := rulesObjPutUint16(o, "AllowLocalFirewallRules", v); err != nil {
					return err
				}
				if err := sess.putInstance(o, rulesWBEMFlagUpdateOnly, wctx); err != nil {
					return err
				}
				doneUpdate = true
				return nil
			})
			if err != nil {
				return fmt.Errorf("更新本地规则合并设置失败：%w", err)
			}
			if !doneUpdate {
				return errors.New("未找到对应 CIM 配置文件以更新本地规则合并状态")
			}
		}

		// 回读验证开关与默认动作。
		gotEnabled, err := rulesComGetProfileBool(pol2, rulesFwGetEnabled, ctype)
		if err != nil {
			return err
		}
		gotIn, err := rulesComGetProfileAction(pol2, rulesFwGetDefInbound, ctype)
		if err != nil {
			return err
		}
		gotOut, err := rulesComGetProfileAction(pol2, rulesFwGetDefOutbound, ctype)
		if err != nil {
			return err
		}
		if gotEnabled != after.Enabled || gotIn != after.DefaultInbound || gotOut != after.DefaultOutbound {
			return errors.New("配置文件修改后回读与目标不一致")
		}
		return nil
	})
}

// WatchPolicy 阻塞监听防火墙策略存储与策略覆盖键的原生变更通知，直到 ctx 取消或监听异常。
func WatchPolicy(ctx context.Context, changed func()) error {
	if changed == nil {
		return errors.New("WatchPolicy 缺少变更回调")
	}
	paths := []string{
		`SYSTEM\CurrentControlSet\Services\SharedAccess\Parameters\FirewallPolicy`,
		`SOFTWARE\Policies\Microsoft\WindowsFirewall`,
	}
	var keys []windows.Handle
	for _, p := range paths {
		wp, err := windows.UTF16PtrFromString(p)
		if err != nil {
			continue
		}
		var h windows.Handle
		err = windows.RegOpenKeyEx(windows.HKEY_LOCAL_MACHINE, wp, 0, windows.KEY_READ|windows.KEY_NOTIFY, &h)
		if err == nil {
			keys = append(keys, h)
		}
	}
	if len(keys) == 0 {
		return errors.New("无法打开任何防火墙策略注册表键，变更通知不可用")
	}
	defer func() {
		for _, h := range keys {
			windows.RegCloseKey(h)
		}
	}()

	events := make([]windows.Handle, len(keys))
	handles := make([]windows.Handle, 0, len(keys)+1)
	defer func() {
		for _, e := range events {
			if e != 0 {
				windows.CloseHandle(e)
			}
		}
	}()
	for i := range keys {
		e, err := windows.CreateEvent(nil, 1, 0, nil)
		if err != nil {
			return fmt.Errorf("创建策略通知事件失败：%w", err)
		}
		events[i] = e
		handles = append(handles, e)
	}
	cancelEv, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(cancelEv)
	handles = append(handles, cancelEv)
	cancelIdx := len(handles) - 1

	active := make([]bool, len(keys))
	rearm := func(i int) bool {
		if !active[i] {
			return false
		}
		err := windows.RegNotifyChangeKeyValue(keys[i], true, windows.REG_NOTIFY_CHANGE_NAME|windows.REG_NOTIFY_CHANGE_LAST_SET|windows.REG_NOTIFY_THREAD_AGNOSTIC, events[i], true)
		if err != nil {
			active[i] = false
			return false
		}
		return true
	}
	for i := range active {
		active[i] = true
	}
	activeCount := 0
	for i := range active {
		if rearm(i) {
			activeCount++
		}
	}
	if activeCount == 0 {
		return errors.New("注册表变更通知订阅全部失败")
	}

	doneWatcher, stopped := make(chan struct{}), make(chan struct{})
	defer func() {
		close(doneWatcher)
		<-stopped
	}()
	go func() {
		defer close(stopped)
		select {
		case <-ctx.Done():
			windows.SetEvent(cancelEv)
		case <-doneWatcher:
		}
	}()

	for {
		r, err := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
		if err != nil {
			return fmt.Errorf("等待策略变更通知失败：%w", err)
		}
		if int(r) == cancelIdx {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return nil
		}
		idx := int(r)
		if idx < 0 || idx >= len(events) || !active[idx] {
			continue
		}
		windows.ResetEvent(events[idx])
		// 合并一次写入触发的连续键值变更；只重挂本次触发键的监听后再回调，避免漏掉期间新变更。
		if cr, _ := windows.WaitForSingleObject(cancelEv, 250); cr == windows.WAIT_OBJECT_0 {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return nil
		}
		if !rearm(idx) {
			activeCount--
			if activeCount <= 0 {
				return errors.New("所有策略变更通知订阅均已中断")
			}
		}
		changed()
	}
}
