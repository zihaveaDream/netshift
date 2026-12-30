//go:build windows

package firewall

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	rulesStorePersistent = "PersistentStore"
	rulesStoreActive     = "ActiveStore"
)

// rulesFilterItem 保存一次枚举得到的原生筛选器字段（脱离 COM 对象生命周期）。
type rulesFilterItem struct {
	instanceID  string
	key         string
	protocol    string
	localPort   []string
	remotePort  []string
	icmpType    []string
	localAddr   []string
	remoteAddr  []string
	appPath     string
	pkg         string
	serviceName string
	ifaceAlias  []string
	ifaceType   uint64
	dynamic     uint64
	negated     bool
	auth        uint64
	encryption  uint64
	overrideBlk bool
	localUsers  string
	remoteUsers string
	remoteMach  string
}

type rulesFilterMaps struct {
	items      map[string][]rulesFilterItem // key: canonical native rule ID
	ok         bool
	incomplete map[string]bool // 关联存在但筛选器实例未解析的规则，单独标为不完整
}

type rulesFilterSnapshot struct {
	port      rulesFilterMaps
	addr      rulesFilterMaps
	app       rulesFilterMaps
	iface     rulesFilterMaps
	ifaceType rulesFilterMaps
	service   rulesFilterMaps
	security  rulesFilterMaps
}

func (fs *rulesFilterSnapshot) category(index int) *rulesFilterMaps {
	return []*rulesFilterMaps{&fs.port, &fs.addr, &fs.app, &fs.iface, &fs.ifaceType, &fs.service, &fs.security}[index]
}

type rulesRawRuleProps struct {
	instanceID      string
	installDate     string
	remoteKeywords  []string
	policyRuleName  string
	elementName     string
	displayName     string
	description     string
	ruleGroup       string
	displayGroup    string
	owner           string
	policyAppID     string
	policyStoreSrc  string
	policyStoreType uint64
	primaryStatus   uint64
	status          string
	enabled         uint64
	direction       uint64
	action          uint64
	profiles        uint64
	edgeTraversal   uint64
	looseSourceMap  bool
	localOnlyMap    bool
	platforms       []string
	nativeID        string
}

type rulesStoreSnapshot struct {
	store          string
	pathPrefix     string
	rules          []rulesRawRuleProps
	altToCanonical map[string]string // InstanceID 或 PolicyRuleName -> nativeID
	filters        rulesFilterSnapshot
}

type rulesFilterCategorySpec struct {
	key         string
	filterClass string
	assocClass  string
}

var rulesFilterCategorySpecs = []rulesFilterCategorySpec{
	{"port", "MSFT_NetProtocolPortFilter", "MSFT_NetFirewallRuleFilterByProtocolPort"},
	{"address", "MSFT_NetAddressFilter", "MSFT_NetFirewallRuleFilterByAddress"},
	{"application", "MSFT_NetApplicationFilter", "MSFT_NetFirewallRuleFilterByApplication"},
	{"interface", "MSFT_NetInterfaceFilter", "MSFT_NetFirewallRuleFilterByInterface"},
	{"interfaceType", "MSFT_NetInterfaceTypeFilter", "MSFT_NetFirewallRuleFilterByInterfaceType"},
	{"service", "MSFT_NetServiceFilter", "MSFT_NetFirewallRuleFilterByService"},
	{"security", "MSFT_NetNetworkLayerSecurityFilter", "MSFT_NetFirewallRuleFilterBySecurity"},
}

type rulesProfileResult struct {
	profiles []Profile
	ads      []Adapter
	networks rulesConnectionProfiles
	gaps     []string
	err      error
}

func rulesProfileBatch(ctx context.Context, adapters []Adapter) <-chan rulesProfileResult {
	profiles := make(chan rulesProfileResult, 1)
	go func() {
		r := rulesProfileResult{ads: append([]Adapter(nil), adapters...)}
		r.err = rulesCOMTask(ctx, func() error {
			s, err := rulesOpenWmiSession()
			if err != nil {
				return err
			}
			defer s.close()
			pol, err := rulesCoCreate(&rulesCLSIDFwPolicy2, &rulesIIDFwPolicy2)
			if err != nil {
				return err
			}
			defer rulesComRelease(pol)
			r.profiles = rulesReadProfiles(ctx, s, pol, r.ads, &r.gaps)
			r.networks, err = rulesReadConnectionProfiles(ctx, s)
			return err
		}, true)
		profiles <- r
	}()
	return profiles
}

// ReadPolicy 读取 PersistentStore 与 ActiveStore 规则、全部关联筛选器、配置文件与网卡。
func ReadPolicy(ctx context.Context) (Policy, error) {
	return ReadPolicyProgress(ctx, nil)
}

// ReadPolicyProgress 首先发布只读目录。目录没有策略版本，不能作为预览、
// 标签清理或写入依据；只有条件与配置文件读取结束才返回正式策略。
func ReadPolicyProgress(ctx context.Context, publish func(Policy)) (Policy, error) {
	p := Policy{Device: rulesDeviceID(), At: time.Now()}
	if p.Device == "" {
		if err := publishRulesCatalog(ctx, "", publish); err != nil {
			return Policy{}, fmt.Errorf("本机标识缺失，读取 Windows 防火墙目录失败：%w", err)
		}
		return Policy{}, fmt.Errorf("无法读取本机唯一标识，已暂停策略关联")
	}
	// 目录和活动配置文件相互独立。各自使用所属线程的 COM 会话，
	// 页面切换不会取消并重新启动同一轮全量读取。
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type catalogResult struct {
		policy Policy
		err    error
	}
	catalog := make(chan catalogResult, 1)
	var quick catalogResult
	var catalogCtx context.Context
	if publish != nil {
		var stop context.CancelFunc
		catalogCtx, stop = context.WithTimeout(ctx, 2*time.Second)
		defer stop()
		go func() {
			q, err := rulesQuickCatalog(catalogCtx, p.Device)
			catalog <- catalogResult{q, err}
		}()
	}
	// 初次读取与端口页共享一份原生活动条件，不重复枚举。
	type baseline struct {
		guard  string
		active []Rule
	}
	baselineCh := make(chan baseline, 1)
	go func() {
		key, active := rulesChangeGuard(ctx)
		baselineCh <- baseline{key, active}
	}()
	adapters, adErr := rulesReadAdapters()
	if adErr != nil {
		p.Missing = append(p.Missing, "网卡读取失败："+adErr.Error())
	}
	p.Adapters = adapters
	var guard string
	var initialActive []Rule
	select {
	case <-ctx.Done():
		return Policy{}, ctx.Err()
	case early := <-baselineCh:
		guard, initialActive = early.guard, early.active
	case <-time.After(450 * time.Millisecond):
		// 快速采样迟到时继续完整读取，本轮不复用策略。
	}
	type indexResult struct {
		store string
		snap  rulesStoreSnapshot
		gaps  []string
		err   error
	}
	indexes := make(chan indexResult, 2)
	// 按原生存储区先取条件表。等对应的目录返回后再验证标识和完整性。
	hydrate := rulesPrefetchFilters(ctx, rulesStorePersistent, rulesStoreActive)
	for _, store := range []string{rulesStorePersistent, rulesStoreActive} {
		go func() {
			var result indexResult
			result.store = store
			result.err = rulesCOMTask(ctx, func() error {
				session, err := rulesOpenWmiSession()
				if err != nil {
					return err
				}
				defer session.close()
				result.snap, err = rulesReadStoreIndex(ctx, session, store, &result.gaps)
				return err
			}, true)
			indexes <- result
		}()
	}
	profiles := rulesProfileBatch(ctx, adapters)
	// 大表查询与首屏读取互不等待。快速路径超时不重启 WMI 任务。
	var networkList map[string][]string
	var networkErr error
	if adErr == nil {
		networkCtx := catalogCtx
		if networkCtx == nil {
			var stop context.CancelFunc
			networkCtx, stop = context.WithTimeout(ctx, 2*time.Second)
			defer stop()
		}
		networkList, networkErr = rulesNetworkList(networkCtx)
	}
	if publish != nil {
		var ps []Profile
		var ads []Adapter
		var profileErr error
		if adErr == nil && networkErr == nil {
			ps, ads, profileErr = rulesCatalogProfiles(catalogCtx, adapters, networkList)
		}
		select {
		case <-ctx.Done():
			return Policy{}, ctx.Err()
		case quick = <-catalog:
		}
		if quick.err == nil && len(quick.policy.Rules) > 0 && ctx.Err() == nil {
			quick.policy.Adapters = adapters
			if adErr == nil && profileErr == nil && catalogProfilesReady(ps) {
				quick.policy.Profiles, quick.policy.Adapters = ps, ads
			}
			quick.policy.listenerRules = initialActive
			publish(quick.policy)
		}
	}
	var pers, act rulesStoreSnapshot
	for range 3 {
		select {
		case <-ctx.Done():
			return Policy{}, ctx.Err()
		case r := <-profiles:
			p.Adapters, p.Profiles = r.ads, r.profiles
			p.Missing = append(p.Missing, r.gaps...)
			if r.err != nil {
				p.Missing = append(p.Missing, "网络配置文件读取失败："+r.err.Error())
				// 读取失败时接口排除表不能当成实际网络归属。
				for i := range p.Profiles {
					p.Profiles[i].Interfaces = nil
				}
			} else {
				rulesAttachAdapterProfiles(&p, r.networks, networkList, networkErr, rulesEndpointInterface)
			}
			if len(quick.policy.Rules) > 0 && len(quick.policy.Profiles) == 0 && len(p.Missing) == 0 && ctx.Err() == nil {
				preview := quick.policy
				preview.Adapters = p.Adapters
				preview.Profiles = append([]Profile(nil), p.Profiles...)
				for i := range preview.Profiles {
					preview.Profiles[i].Writable = false
					preview.Profiles[i].Version = ""
					preview.Profiles[i].ReadOnlyReason = "正在核对完整策略"
				}
				publish(preview)
			}
		case r := <-indexes:
			if r.err != nil {
				p.Missing = append(p.Missing, r.store+" 读取失败："+r.err.Error())
				continue
			}
			if r.store == rulesStorePersistent {
				pers = r.snap
			} else {
				act = r.snap
			}
			if publish != nil && len(quick.policy.Rules) == 0 && ctx.Err() == nil && len(r.snap.rules) > 0 && (r.store == rulesStorePersistent || len(pers.rules) > 0) {
				publish(rulesIndexPolicy(p.Device, pers, act, adapters))
			}
		}
	}
	if pers.store == "" && act.store == "" {
		if quick.err != nil {
			p.Missing = append(p.Missing, "系统目录："+quick.err.Error())
		}
		return Policy{}, fmt.Errorf("Windows 防火墙策略读取失败：%s", strings.Join(p.Missing, "；"))
	}
	// 读取条件期间仍可取消，避免迟到任务触及已经交还的策略切片。
	type filtersResult struct {
		pers, act rulesStoreSnapshot
		gaps      []string
	}
	ready := make(chan filtersResult, 1)
	go func(pr, ac rulesStoreSnapshot) {
		var gaps []string
		hydrate(&gaps, &pr, &ac)
		ready <- filtersResult{pr, ac, gaps}
	}(pers, act)
	select {
	case <-ctx.Done():
		return Policy{}, ctx.Err()
	case result := <-ready:
		p.Missing = append(p.Missing, result.gaps...)
		p.Rules, p.ActiveRules = rulesMergeStores(p.Device, result.pers, result.act, p.Adapters)
		p.rulePaths = rulePathPrefixes{persistent: result.pers.pathPrefix, active: result.act.pathPrefix}
		if result.act.store == "" {
			// 区分未读到生效存储与已读取的空规则集，禁止按空集推导默认策略。
			p.ActiveRules = nil
		}
	}
	sort.Strings(p.Missing)
	sort.Slice(p.Rules, func(i, j int) bool { return p.Rules[i].ID.Key() < p.Rules[j].ID.Key() })
	sort.Slice(p.ActiveRules, func(i, j int) bool { return p.ActiveRules[i].ID.Key() < p.ActiveRules[j].ID.Key() })
	p.At = time.Now()
	p.Version = rulesPolicyVersion(p)
	if guard != "" && len(p.Missing) == 0 && p.ActiveRules != nil {
		if end, _ := rulesChangeGuard(ctx); end == guard {
			p.singleGuard = guard
		}
	}
	return p, nil
}

// 主机名称可重名、可变更。快照与规则身份使用本机标识的摘要。
func rulesDeviceID() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Cryptography`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return ""
	}
	defer k.Close()
	guid, _, err := k.GetStringValue("MachineGuid")
	if err != nil || !rulesIsGUIDText(guid) {
		return ""
	}
	return rulesHashHex("NetShift/firewall/" + rulesNormalizeGUID(guid))
}

func rulesLocalDeviceName() string {
	if h, err := os.Hostname(); err == nil && strings.TrimSpace(h) != "" {
		return strings.TrimSpace(h)
	}
	buf := make([]uint16, 256)
	n := uint32(len(buf))
	if err := windows.GetComputerNameEx(0, &buf[0], &n); err == nil && n > 0 {
		return windows.UTF16ToString(buf[:n])
	}
	return ""
}

func rulesHashHex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:32]
}

func rulesRuleVersion(r Rule) string {
	keys := make([]string, 0, len(r.Extra))
	for k := range r.Extra {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(stringKey(r.ID.Device, r.ID.Store, r.ID.Name, r.ID.Source, r.Instance, strconv.FormatBool(r.Writable),
		r.Name, r.Description, r.Group, r.Origin,
		r.Direction, r.Action, r.Protocol, r.ICMP, r.Program, r.Service,
		r.LocalAddr, r.RemoteAddr, r.LocalPort, r.RemotePort,
		r.InterfaceType, strconv.FormatBool(r.Enabled), strconv.FormatBool(r.Persistent), strconv.FormatBool(r.Active),
		strings.Join(r.Interfaces, "\x1f"), strings.Join(r.Profiles, "\x1f"), strings.Join(r.Missing, "\x1f")))
	for _, k := range keys {
		b.WriteByte('\x1e')
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(r.Extra[k])
	}
	return rulesHashHex(b.String())
}

func rulesPolicyVersion(p Policy) string {
	parts := make([]string, 0, len(p.Rules)+len(p.ActiveRules)+len(p.Profiles))
	for _, r := range p.Rules {
		parts = append(parts, "R:"+r.ID.Key()+"="+r.Version)
	}
	for _, r := range p.ActiveRules {
		parts = append(parts, "A:"+r.ID.Key()+"="+r.Version)
	}
	for _, pr := range p.Profiles {
		parts = append(parts, fmt.Sprintf("P:%s:%s:%v:%s:%s:%v:%v", pr.Name, pr.Source, pr.Enabled, pr.DefaultInbound, pr.DefaultOutbound, pr.BlockAll, pr.MergeLocal))
		parts = append(parts, "PV:"+stringKey(pr.Name, pr.Version, strconv.FormatBool(pr.Writable), strconv.FormatBool(pr.Active), strings.Join(pr.Interfaces, ","), strings.Join(pr.Missing, ",")))
		for k, v := range pr.Local {
			parts = append(parts, "PL:"+stringKey(pr.Name, k, v))
		}
	}
	for _, ad := range p.Adapters {
		addrs := append([]string(nil), ad.Addresses...)
		sort.Strings(addrs)
		parts = append(parts, "NIC:"+stringKey(ad.GUID, ad.Name, ad.Kind, strconv.Itoa(ad.Index), strconv.Itoa(ad.IPv6Index),
			strconv.FormatBool(ad.Up), strings.Join(addrs, ","), strings.Join(ad.Profiles, ","), ad.Problem))
	}
	for _, gap := range p.Missing {
		parts = append(parts, "missing:"+gap)
	}
	sort.Strings(parts)
	return rulesHashHex(strings.Join(parts, "|")) + "-" + rulesShortDeviceHash(p.Device)
}

func rulesShortDeviceHash(s string) string {
	if s == "" {
		return "nodev"
	}
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:8]
}

func rulesIndexPolicy(device string, pers, act rulesStoreSnapshot, adapters []Adapter) Policy {
	rules, _ := rulesMergeStores(device, pers, act, adapters)
	for i := range rules {
		rules[i].Writable = false
		rules[i].ReadOnlyReason = "正在加载关联条件，暂时只读"
	}
	sort.SliceStable(rules, func(i, j int) bool { return rules[i].ID.Key() < rules[j].ID.Key() })
	return Policy{Device: device, Rules: rules, Adapters: append([]Adapter(nil), adapters...), Missing: []string{"正在读取规则条件和活动策略"}}
}

func rulesReadStoreSnapshot(ctx context.Context, s *rulesWmiSession, store string, missing *[]string) (rulesStoreSnapshot, error) {
	snap, err := rulesReadStoreIndex(ctx, s, store, missing)
	if err == nil {
		rulesPrefetchFilters(ctx, store)(missing, &snap)
		err = ctx.Err()
	}
	return snap, err
}

func rulesReadStoreIndex(ctx context.Context, s *rulesWmiSession, store string, missing *[]string) (rulesStoreSnapshot, error) {
	snap := rulesStoreSnapshot{store: store, altToCanonical: map[string]string{}}
	wctx, err := rulesNewWmiContext(store)
	if err != nil {
		*missing = append(*missing, store+": 无法创建读取上下文："+err.Error())
		return snap, err
	}
	defer rulesComRelease(wctx)

	enumErr := s.enumEach(ctx, "MSFT_NetFirewallRule", wctx, func(obj unsafe.Pointer) error {
		props, err := rulesReadRuleProps(obj)
		if err != nil {
			return err
		}
		if len(snap.rules) < 8 && props.instanceID != "" && props.policyRuleName == "" {
			key, _, readErr := rulesObjStr(obj, "CreationClassName")
			if prefix, ok := strings.CutSuffix(key, props.instanceID); readErr == nil && ok && prefix != "" {
				snap.pathPrefix = prefix
			}
		}
		snap.rules = append(snap.rules, props)
		return nil
	})
	if enumErr != nil {
		*missing = append(*missing, store+": "+enumErr.Error())
		snap.rules = nil
		return snap, enumErr
	}
	for i := range snap.rules {
		rp := &snap.rules[i]
		rp.nativeID = rp.instanceID
		if rp.nativeID == "" {
			rp.nativeID = rp.policyRuleName
		}
		if rp.instanceID != "" {
			snap.altToCanonical[rp.instanceID] = rp.nativeID
		}
		if rp.policyRuleName != "" {
			snap.altToCanonical[rp.policyRuleName] = rp.nativeID
		}
	}

	return snap, nil
}

func rulesReadRuleProps(obj unsafe.Pointer) (rulesRawRuleProps, error) {
	var p rulesRawRuleProps
	var err error
	strProp := func(name string) string {
		if err != nil {
			return ""
		}
		v, _, e := rulesObjStr(obj, name)
		if e != nil {
			err = e
		}
		return v
	}
	uintProp := func(name string) uint64 {
		if err != nil {
			return 0
		}
		v, _, e := rulesObjUint(obj, name)
		if e != nil {
			err = e
		}
		return v
	}
	boolProp := func(name string) bool {
		if err != nil {
			return false
		}
		v, _, e := rulesObjBool(obj, name)
		if e != nil {
			err = e
		}
		return v
	}
	p.instanceID = strProp("InstanceID")
	p.installDate = strProp("InstallDate")
	p.policyRuleName = strProp("PolicyRuleName")
	p.elementName = strProp("ElementName")
	p.displayName = strProp("DisplayName")
	p.description = strProp("Description")
	p.ruleGroup = strProp("RuleGroup")
	p.displayGroup = strProp("DisplayGroup")
	p.owner = strProp("Owner")
	p.policyAppID = strProp("PolicyAppId")
	p.policyStoreSrc = strProp("PolicyStoreSource")
	p.policyStoreType = uintProp("PolicyStoreSourceType")
	p.primaryStatus = uintProp("PrimaryStatus")
	p.status = strProp("Status")
	p.enabled = uintProp("Enabled")
	p.direction = uintProp("Direction")
	p.action = uintProp("Action")
	p.profiles = uintProp("Profiles")
	p.edgeTraversal = uintProp("EdgeTraversalPolicy")
	p.looseSourceMap = boolProp("LooseSourceMapping")
	p.localOnlyMap = boolProp("LocalOnlyMapping")
	if err == nil {
		p.platforms, _, err = rulesObjStrings(obj, "Platforms")
	}
	if err == nil {
		p.remoteKeywords, _, err = rulesObjStrings(obj, "RemoteDynamicKeywordAddresses")
	}
	if err != nil {
		return p, fmt.Errorf("读取规则字段：%w", err)
	}
	return p, nil
}

// 按存储区、筛选器类别批量读取。每个工作线程有独立的 COM 会话，
// 不跨线程传递代理。限制并发，避免切换页签时堆积大量 WMI 调用。
var rulesQuerySlots = make(chan struct{}, 4)

func rulesQueryStore(ctx context.Context, store string, read func(*rulesWmiSession, unsafe.Pointer) error) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case rulesQuerySlots <- struct{}{}:
	}
	defer func() { <-rulesQuerySlots }()
	return rulesCOMTask(ctx, func() error {
		session, err := rulesOpenWmiSession()
		if err != nil {
			return err
		}
		defer session.close()
		wctx, err := rulesNewWmiContext(store)
		if err != nil {
			return err
		}
		defer rulesComRelease(wctx)
		return read(session, wctx)
	}, true)
}

// 传递只含 Go 值的结果，不在 COM 线程间共享会话。每个类别至多发送一次，
// 即使目录读取中断或界面切走，采集线程也能在取消后退出。
func rulesPrefetchFilters(ctx context.Context, stores ...string) func(*[]string, ...*rulesStoreSnapshot) {
	type batch struct {
		store string
		index int
		items []rulesFilterItem
		err   error
	}
	total := len(stores) * len(rulesFilterCategorySpecs)
	ready := make(chan batch, total)
	for _, store := range stores {
		for i, spec := range rulesFilterCategorySpecs {
			go func() {
				b := batch{store: store, index: i}
				b.err = rulesQueryStore(ctx, store, func(s *rulesWmiSession, wctx unsafe.Pointer) error {
					return s.enumEach(ctx, spec.filterClass, wctx, func(obj unsafe.Pointer) error {
						it, err := rulesReadFilterItem(obj, spec.key)
						if err != nil {
							return err
						}
						b.items = append(b.items, it)
						return nil
					})
				})
				ready <- b
			}()
		}
	}
	return func(missing *[]string, snaps ...*rulesStoreSnapshot) {
		byStore := make(map[string]*rulesStoreSnapshot)
		for _, snap := range snaps {
			byStore[snap.store] = snap
		}
		for range total {
			var b batch
			select {
			case <-ctx.Done():
				return
			case b = <-ready:
			}
			snap := byStore[b.store]
			if snap == nil || len(snap.rules) == 0 {
				continue
			}
			dst := snap.filters.category(b.index)
			spec := rulesFilterCategorySpecs[b.index]
			if b.err == nil {
				if joined, ok := rulesJoinInstances(b.items, snap.altToCanonical); ok {
					*dst = rulesFilterMaps{items: joined, ok: true}
					continue
				}
				b.err = rulesQueryStore(ctx, b.store, func(s *rulesWmiSession, wctx unsafe.Pointer) error {
					rows, orphan, err := rulesFilterAssociations(ctx, s, wctx, spec, b.items, snap.altToCanonical)
					if err == nil {
						*dst = rulesFilterMaps{items: rows, ok: true, incomplete: orphan}
					}
					return err
				})
			}
			if b.err != nil {
				*missing = append(*missing, fmt.Sprintf("%s %s 筛选器读取失败：%v", b.store, spec.key, b.err))
			}
		}
	}
}

// 仅使用同一策略存储内完整且一一对应的原生 InstanceID。
// 存在缺失、重复或提供器返回不同键时回到关联类核对，禁止按显示名称猜测。
func rulesJoinInstances(items []rulesFilterItem, ids map[string]string) (map[string][]rulesFilterItem, bool) {
	distinct := make(map[string]bool, len(ids))
	for _, canonical := range ids {
		if canonical != "" {
			distinct[canonical] = true
		}
	}
	if len(distinct) == 0 || len(items) != len(distinct) {
		return nil, false
	}
	out := make(map[string][]rulesFilterItem, len(items))
	for _, it := range items {
		id := ids[it.instanceID]
		if it.instanceID == "" || id == "" || len(out[id]) != 0 {
			return nil, false
		}
		out[id] = []rulesFilterItem{it}
	}
	return out, true
}

func rulesFilterAssociations(ctx context.Context, s *rulesWmiSession, wctx unsafe.Pointer, spec rulesFilterCategorySpec, items []rulesFilterItem, altToCanonical map[string]string) (map[string][]rulesFilterItem, map[string]bool, error) {
	keyIndex := map[string][]int{}
	keyIndexLower := map[string][]int{}
	for idx, it := range items {
		if it.key != "" {
			keyIndex[it.key] = append(keyIndex[it.key], idx)
			keyIndexLower[strings.ToLower(it.key)] = append(keyIndexLower[strings.ToLower(it.key)], idx)
		}
	}
	out := map[string][]rulesFilterItem{}
	orphan := map[string]bool{}
	seenAssoc := map[string]bool{}
	assocErr := s.enumEach(ctx, spec.assocClass, wctx, func(obj unsafe.Pointer) error {
		gc, _, err := rulesObjStr(obj, "GroupComponent")
		if err != nil {
			return err
		}
		pc, _, err := rulesObjStr(obj, "PartComponent")
		if err != nil {
			return err
		}
		gk := rulesParseRefKeys(gc)
		pk := rulesParseRefKeys(pc)
		ruleRef := firstNonEmpty(gk["InstanceID"], gk["PolicyRuleName"])
		canonical, ok := altToCanonical[ruleRef]
		if !ok {
			// 关联引用的规则不在本存储区枚举结果中：跳过，避免跨存储区串接筛选器。
			return nil
		}
		partKey := firstNonEmpty(pk["InstanceID"], pk["Name"], pk["PolicyRuleName"])
		cands := keyIndex[partKey]
		if len(cands) == 0 {
			cands = keyIndexLower[strings.ToLower(partKey)]
		}
		if len(cands) == 0 || len(cands) > 1 {
			// 仅将对应规则标为不完整并禁写条件，绝不把它当作无条件 Any。
			orphan[canonical] = true
			return nil
		}
		dedupKey := canonical + "|" + items[cands[0]].key
		if seenAssoc[dedupKey] {
			return nil
		}
		seenAssoc[dedupKey] = true
		out[canonical] = append(out[canonical], items[cands[0]])
		return nil
	})
	if assocErr != nil {
		return nil, nil, assocErr
	}
	for _, id := range altToCanonical {
		if len(out[id]) == 0 {
			orphan[id] = true
		}
	}
	return out, orphan, nil
}

func rulesReadFilterItem(obj unsafe.Pointer, cat string) (rulesFilterItem, error) {
	var it rulesFilterItem
	var err error
	sProp := func(n string) string {
		if err != nil {
			return ""
		}
		v, _, e := rulesObjStr(obj, n)
		if e != nil {
			err = e
		}
		return v
	}
	ssProp := func(n string) []string {
		if err != nil {
			return nil
		}
		v, _, e := rulesObjStrings(obj, n)
		if e != nil {
			err = e
		}
		return v
	}
	uProp := func(n string) uint64 {
		if err != nil {
			return 0
		}
		v, _, e := rulesObjUint(obj, n)
		if e != nil {
			err = e
		}
		return v
	}
	bProp := func(n string) bool {
		if err != nil {
			return false
		}
		v, _, e := rulesObjBool(obj, n)
		if e != nil {
			err = e
		}
		return v
	}
	it.instanceID = sProp("InstanceID")
	it.key = it.instanceID
	if it.key == "" {
		it.key = sProp("Name")
	}
	switch cat {
	case "port":
		it.protocol = sProp("Protocol")
		it.localPort = ssProp("LocalPort")
		it.remotePort = ssProp("RemotePort")
		it.icmpType = ssProp("IcmpType")
		it.dynamic = uProp("DynamicTransport")
		it.negated = bProp("IsNegated")
	case "address":
		it.localAddr = ssProp("LocalAddress")
		it.remoteAddr = ssProp("RemoteAddress")
		it.negated = bProp("IsNegated")
	case "application":
		it.appPath = sProp("AppPath")
		it.pkg = sProp("Package")
		it.negated = bProp("IsNegated")
	case "interface":
		it.ifaceAlias = ssProp("InterfaceAlias")
		it.negated = bProp("IsNegated")
	case "interfaceType":
		it.ifaceType = uProp("InterfaceType")
		it.negated = bProp("IsNegated")
	case "service":
		it.serviceName = sProp("ServiceName")
		it.negated = bProp("IsNegated")
	case "security":
		it.auth = uProp("Authentication")
		it.encryption = uProp("Encryption")
		it.overrideBlk = bProp("OverrideBlockRules")
		it.localUsers = sProp("LocalUsers")
		it.remoteUsers = sProp("RemoteUsers")
		it.remoteMach = sProp("RemoteMachines")
		it.negated = bProp("IsNegated")
	}
	if err != nil {
		return it, err
	}
	return it, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// rulesParseRefKeys 解析 WMI 对象路径引用中的键值对（支持转义引号与反斜杠）。
func rulesParseRefKeys(ref string) map[string]string {
	out := map[string]string{}
	colon := strings.LastIndex(ref, ":")
	body := ref
	if colon >= 0 {
		body = ref[colon+1:]
	}
	dot := strings.Index(body, ".")
	eqBefore := strings.Index(body, "=")
	if dot >= 0 && (eqBefore < 0 || dot < eqBefore) {
		body = body[dot+1:]
	}
	i := 0
	n := len(body)
	for i < n {
		for i < n && (body[i] == ',' || body[i] == ' ' || body[i] == '\t') {
			i++
		}
		eq := strings.IndexByte(body[i:], '=')
		if eq < 0 {
			break
		}
		key := strings.TrimSpace(body[i : i+eq])
		i += eq + 1
		for i < n && (body[i] == ' ' || body[i] == '\t') {
			i++
		}
		var val strings.Builder
		if i < n && body[i] == '"' {
			i++
			for i < n {
				c := body[i]
				if c == '\\' && i+1 < n {
					i++
					val.WriteByte(body[i])
					i++
					continue
				}
				if c == '"' {
					i++
					break
				}
				val.WriteByte(c)
				i++
			}
		} else {
			start := i
			for i < n && body[i] != ',' {
				i++
			}
			val.WriteString(strings.TrimSpace(body[start:i]))
		}
		if key != "" {
			out[key] = val.String()
		}
	}
	return out
}

func rulesNormalizeGUID(g string) string {
	g = strings.TrimSpace(g)
	if g == "" {
		return ""
	}
	if !strings.HasPrefix(g, "{") {
		g = "{" + g + "}"
	}
	return strings.ToUpper(g)
}

func rulesIsGUIDText(s string) bool {
	s = strings.Trim(strings.TrimSpace(s), "{}")
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
			continue
		}
		if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
			return false
		}
	}
	return true
}

func rulesReadAdapters() ([]Adapter, error) {
	var adapters []Adapter
	rootPath := `SYSTEM\CurrentControlSet\Control\Network\{4D36E972-E325-11CE-BFC1-08002BE10318}`
	root, err := registry.OpenKey(registry.LOCAL_MACHINE, rootPath, registry.READ)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	subKeys, err := root.ReadSubKeyNames(0)
	if err != nil {
		return nil, err
	}

	live, err := ListTrafficAdapters(context.Background())
	if err != nil {
		return nil, err
	}
	byGUID := make(map[string]Adapter, len(live))
	for _, ad := range live {
		if rulesIsGUIDText(ad.GUID) {
			ad.GUID = rulesNormalizeGUID(ad.GUID)
			byGUID[ad.GUID] = ad
		}
	}

	for _, sub := range subKeys {
		if !rulesIsGUIDText(sub) {
			continue
		}
		guid := rulesNormalizeGUID(sub)
		conn, err := registry.OpenKey(root, sub+`\Connection`, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		name, _, _ := conn.GetStringValue("Name")
		conn.Close()
		if strings.TrimSpace(name) == "" {
			continue
		}
		a := Adapter{GUID: guid, Name: name, Kind: "网络适配器"}
		if info, ok := byGUID[guid]; ok {
			a = info
			delete(byGUID, guid)
		} else {
			a.Problem = "网卡未在当前系统接口列表中出现（可能已断开）"
		}
		lowerName := strings.ToLower(name)
		switch {
		case strings.Contains(lowerName, "wi-fi") || strings.Contains(lowerName, "wlan") || strings.Contains(lowerName, "wireless") || strings.Contains(lowerName, "无线"):
			a.Kind = "无线"
		case strings.Contains(lowerName, "vethernet") || strings.Contains(lowerName, "virtual") || strings.Contains(lowerName, "vmnet") || strings.Contains(lowerName, "hyper-v"):
			a.Kind = "虚拟网卡"
		default:
			a.Kind = "有线/其他"
		}
		adapters = append(adapters, a)
	}
	for _, ad := range byGUID {
		adapters = append(adapters, ad)
	}
	sort.Slice(adapters, func(i, j int) bool {
		if adapters[i].Name == adapters[j].Name {
			return adapters[i].GUID < adapters[j].GUID
		}
		return adapters[i].Name < adapters[j].Name
	})
	return adapters, nil
}

// COM INetFwPolicy2 vtable 索引（含 IDispatch 7 项偏移）。
const (
	rulesFwGetCurrentProfiles = 7
	rulesFwGetEnabled         = 8
	rulesFwPutEnabled         = 9
	rulesFwGetExcludedIfaces  = 10
	rulesFwPutExcludedIfaces  = 11
	rulesFwGetBlockAll        = 12
	rulesFwPutBlockAll        = 13
	rulesFwGetDefInbound      = 23
	rulesFwPutDefInbound      = 24
	rulesFwGetDefOutbound     = 25
	rulesFwPutDefOutbound     = 26
	rulesFwGetLocalModState   = 28
)

func rulesComGetProfileBool(pol2 unsafe.Pointer, idx, ptype int) (bool, error) {
	var v uint16
	hr := rulesComCall(pol2, idx, uintptr(ptype), uintptr(unsafe.Pointer(&v)))
	if int32(hr) < 0 {
		return false, rulesHResultErr("读取防火墙配置文件开关", hr)
	}
	return v != 0, nil
}

func rulesComGetProfileAction(pol2 unsafe.Pointer, idx, ptype int) (string, error) {
	var act int32
	hr := rulesComCall(pol2, idx, uintptr(ptype), uintptr(unsafe.Pointer(&act)))
	if int32(hr) < 0 {
		return "", rulesHResultErr("读取默认动作", hr)
	}
	switch act {
	case 0: // COM NET_FW_ACTION_BLOCK = 0
		return Block, nil
	case 1: // COM NET_FW_ACTION_ALLOW = 1
		return Allow, nil
	}
	return "", fmt.Errorf("未知的配置文件默认动作值 %d", act)
}

type rulesCIMProfile struct {
	name          string
	enabled       uint64
	inbound       uint64
	outbound      uint64
	allowInRules  uint64
	allowLocalFw  uint64
	hasAllowLocal bool
	hasEnabled    bool
	hasIn         bool
	hasOut        bool
}

func rulesReadProfiles(ctx context.Context, s *rulesWmiSession, pol2 unsafe.Pointer, adapters []Adapter, missing *[]string) []Profile {
	cimMap := map[string]rulesCIMProfile{}
	cimWctx, err := rulesNewWmiContext(rulesStorePersistent)
	if err == nil {
		defer rulesComRelease(cimWctx)
		enumErr := s.enumEach(ctx, "MSFT_NetFirewallProfile", cimWctx, func(obj unsafe.Pointer) error {
			n, _, _ := rulesObjStr(obj, "Name")
			if n == "" {
				n, _, _ = rulesObjStr(obj, "ElementName")
			}
			var cp rulesCIMProfile
			cp.name = n
			if v, ok, e := rulesObjUint(obj, "Enabled"); e == nil && ok {
				cp.enabled, cp.hasEnabled = v, true
			}
			if v, ok, e := rulesObjUint(obj, "DefaultInboundAction"); e == nil && ok {
				cp.inbound, cp.hasIn = v, true
			}
			if v, ok, e := rulesObjUint(obj, "DefaultOutboundAction"); e == nil && ok {
				cp.outbound, cp.hasOut = v, true
			}
			if v, ok, e := rulesObjUint(obj, "AllowInboundRules"); e == nil && ok {
				cp.allowInRules = v
			}
			if v, ok, e := rulesObjUint(obj, "AllowLocalFirewallRules"); e == nil && ok {
				cp.allowLocalFw, cp.hasAllowLocal = v, true
			}
			cimMap[strings.ToLower(n)] = cp
			return nil
		})
		if enumErr != nil {
			*missing = append(*missing, "PersistentStore 配置文件："+enumErr.Error())
		}
	} else {
		*missing = append(*missing, "PersistentStore 配置文件 CIM 上下文："+err.Error())
	}

	return rulesEffectiveProfiles(pol2, adapters, cimMap, missing)
}

// 快速目录只使用 INetFwPolicy2 的生效值。完整读取另有 CIM 本地值和编辑资格。
func rulesEffectiveProfiles(pol2 unsafe.Pointer, adapters []Adapter, cimMap map[string]rulesCIMProfile, missing *[]string) []Profile {
	var cur, modifyState int32
	hr := rulesComCall(pol2, rulesFwGetCurrentProfiles, uintptr(unsafe.Pointer(&cur)))
	if int32(hr) < 0 {
		*missing = append(*missing, "CurrentProfileTypes: "+rulesHResultErr("读取活动配置文件", hr).Error())
	}
	hr = rulesComCall(pol2, rulesFwGetLocalModState, uintptr(unsafe.Pointer(&modifyState)))
	if int32(hr) < 0 {
		*missing = append(*missing, "LocalPolicyModifyState: "+rulesHResultErr("读取策略合并状态", hr).Error())
	}
	specs := []struct {
		name string
		bit  int32
	}{
		{Domain, 1}, {Private, 2}, {Public, 4},
	}
	out := make([]Profile, 0, 3)
	for _, sp := range specs {
		p := Profile{
			Name:       sp.name,
			Source:     "本地策略（Local）",
			Active:     (cur & sp.bit) != 0,
			Local:      map[string]string{},
			Interfaces: []string{Any},
		}
		var perr error
		if p.Enabled, perr = rulesComGetProfileBool(pol2, rulesFwGetEnabled, int(sp.bit)); perr != nil {
			p.Missing = append(p.Missing, "Enabled")
			p.Writable = false
			p.ReadOnlyReason = "原生配置文件开关读取失败：" + perr.Error()
		} else {
			p.Writable = true
		}
		if p.BlockAll, perr = rulesComGetProfileBool(pol2, rulesFwGetBlockAll, int(sp.bit)); perr != nil {
			p.Missing = append(p.Missing, "BlockAll")
		}
		if p.DefaultInbound, perr = rulesComGetProfileAction(pol2, rulesFwGetDefInbound, int(sp.bit)); perr != nil {
			p.Missing = append(p.Missing, "DefaultInboundAction")
			p.DefaultInbound = ""
		}
		if p.DefaultOutbound, perr = rulesComGetProfileAction(pol2, rulesFwGetDefOutbound, int(sp.bit)); perr != nil {
			p.Missing = append(p.Missing, "DefaultOutboundAction")
			p.DefaultOutbound = ""
		}
		if modifyState == 1 { // NET_FW_MODIFY_STATE_GP_OVERRIDE
			p.Source = "组策略覆盖本地规则"
			p.MergeLocal = false
			if p.ReadOnlyReason == "" {
				p.ReadOnlyReason = "组策略覆盖本地策略，本地规则写入可能不会在当前配置文件生效"
			}
		} else {
			p.MergeLocal = true
		}
		if cimMap == nil {
			p.Writable = false
			p.Source = "Windows 生效配置"
			p.ReadOnlyReason = "正在核对完整策略"
			p.MergeLocal = modifyState == 0
		} else if cp, ok := cimMap[strings.ToLower(sp.name)]; ok {
			if cp.hasAllowLocal && modifyState != 1 {
				p.MergeLocal = cp.allowLocalFw != 0
			}
			p.Local["cim.Enabled"] = strconv.FormatUint(cp.enabled, 10)
			p.Local["cim.DefaultInboundAction"] = strconv.FormatUint(cp.inbound, 10)
			p.Local["cim.DefaultOutboundAction"] = strconv.FormatUint(cp.outbound, 10)
			p.Local["cim.AllowLocalFirewallRules"] = strconv.FormatUint(cp.allowLocalFw, 10)
			p.Local["cim.AllowInboundRules"] = strconv.FormatUint(cp.allowInRules, 10)
		} else {
			p.Local["effective.Enabled"] = strconv.FormatBool(p.Enabled)
			p.Missing = append(p.Missing, "PersistentStore 配置文件")
		}
		if modifyState == 1 || len(p.Missing) > 0 {
			p.Writable = false
			if p.ReadOnlyReason == "" {
				p.ReadOnlyReason = "配置文件读取不完整：" + strings.Join(p.Missing, "、")
			}
		}
		p.Local["effective.DefaultInbound"] = p.DefaultInbound
		p.Local["effective.DefaultOutbound"] = p.DefaultOutbound
		if cimMap != nil {
			p.Version = rulesHashHex(fmt.Sprintf("%s|%v|%s|%s|%v|%v|%s", p.Name, p.Enabled, p.DefaultInbound, p.DefaultOutbound, p.BlockAll, p.MergeLocal, p.Source))
		}

		// 排除接口列表用于推导配置文件关联网卡。
		if len(adapters) > 0 {
			var excludedVariant rulesVariant
			hr := rulesComCall(pol2, rulesFwGetExcludedIfaces, uintptr(sp.bit), uintptr(unsafe.Pointer(&excludedVariant)))
			if int32(hr) >= 0 {
				excl, exErr := rulesVarStringsFromAny(excludedVariant)
				rulesVarClear(&excludedVariant)
				if exErr != nil || len(rulesUnresolvedInterfaceTokens(excl, adapters)) != 0 || containsString(excl, Any) || containsStringFold(excl, "Any") {
					p.Missing = append(p.Missing, "ExcludedInterfaces")
				}
				if exErr == nil && len(excl) > 0 {
					exSet := map[string]bool{}
					for _, e := range excl {
						for _, g := range rulesResolveInterfaceTokens([]string{e}, adapters) {
							exSet[g] = true
						}
					}
					var inc []string
					for _, a := range adapters {
						if !exSet[rulesNormalizeGUID(a.GUID)] {
							inc = append(inc, rulesNormalizeGUID(a.GUID))
						}
					}
					p.Interfaces = inc
				}
			} else {
				rulesVarClear(&excludedVariant)
				p.Missing = append(p.Missing, "ExcludedInterfaces")
			}
			if containsString(p.Missing, "ExcludedInterfaces") {
				p.Writable = false
				p.ReadOnlyReason = "未能完整读取排除网卡列表"
			}
		}
		out = append(out, p)
	}
	return out
}

func rulesVarStringsFromAny(v rulesVariant) ([]string, error) {
	switch v.vt {
	case 0, rulesVTNull:
		return nil, nil
	case rulesVTBSTR:
		if v.data == 0 {
			return nil, nil
		}
		return []string{v.bstrString()}, nil
	case rulesVTArrayBSTR, rulesVTArrayVar:
		return rulesSafeArrayStrings(v.vt, v.data)
	}
	return nil, fmt.Errorf("未知的接口列表类型 0x%x", v.vt)
}

type rulesConnectionProfiles struct {
	categories map[int]map[string]bool
	invalid    map[int]bool
}

func rulesReadConnectionProfiles(ctx context.Context, session *rulesWmiSession) (rulesConnectionProfiles, error) {
	out := rulesConnectionProfiles{categories: make(map[int]map[string]bool), invalid: make(map[int]bool)}
	err := session.enumEach(ctx, "MSFT_NetConnectionProfile", nil, func(obj unsafe.Pointer) error {
		idx, known, err := rulesObjUint(obj, "InterfaceIndex")
		if err != nil || !known || idx == 0 {
			return fmt.Errorf("网络连接缺少接口索引")
		}
		category, known, err := rulesObjUint(obj, "NetworkCategory")
		if err != nil || !known || category > 2 {
			out.invalid[int(idx)] = true
			return nil
		}
		if out.categories[int(idx)] == nil {
			out.categories[int(idx)] = map[string]bool{}
		}
		name := [...]string{Public, Private, Domain}[category]
		out.categories[int(idx)][name] = true
		return nil
	})
	return out, err
}

func rulesBindProfiles(profiles []Profile, adapters []Adapter, matches func(*Adapter, string) bool) {
	for i := range profiles {
		p := &profiles[i]
		allowed := p.Interfaces
		p.Interfaces = nil
		if !p.Active {
			continue
		}
		for j := range adapters {
			ad := &adapters[j]
			if !ad.Up || !matches(ad, p.Name) {
				continue
			}
			if !containsString(allowed, Any) && !containsStringFold(allowed, ad.GUID) {
				ad.Problem = listenerExcludedInterface
				continue
			}
			ad.Profiles = append(ad.Profiles, p.Name)
			p.Interfaces = append(p.Interfaces, ad.GUID)
		}
	}
}

func rulesResolveInterfaceTokens(items []string, adapters []Adapter) []string {
	seen := map[string]bool{}
	var out []string
	for _, item := range items {
		t := strings.TrimSpace(item)
		if t == "" || strings.EqualFold(t, "Any") || t == Any {
			continue
		}
		if rulesIsGUIDText(t) {
			g := rulesNormalizeGUID(t)
			if !seen[g] {
				seen[g] = true
				out = append(out, g)
			}
			continue
		}
		for _, a := range adapters {
			if strings.EqualFold(a.Name, t) {
				g := rulesNormalizeGUID(a.GUID)
				if !seen[g] {
					seen[g] = true
					out = append(out, g)
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

func containsString(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func containsStringFold(list []string, v string) bool {
	for _, s := range list {
		if strings.EqualFold(s, v) {
			return true
		}
	}
	return false
}
