package routing

import (
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"

	"netshift/internal/model"
)

// ErrDrift is the error of a Run that found the table no longer matching the
// assessment the user confirmed. Nothing ran; the fresh assessment is in
// Run.Assessment so the screen can show it and ask again.
var ErrDrift = errors.New("路由表与预览时不一致")

// LocalAddress is one IPv4 address this machine holds: the address, the mask
// it was configured with, the interface it belongs to and that interface's
// connection name. The whole machine's list is what tells a network that is
// reached directly from one that needs a route.
type LocalAddress struct {
	IP      string
	Mask    string
	IfIndex int
	Adapter string
}

// LocalAddressesOf pairs ips with masks into one adapter's local addresses;
// an address without a mask is skipped.
func LocalAddressesOf(ips, masks []string, ifIndex int, adapter string) []LocalAddress {
	var out []LocalAddress
	for i, ip := range ips {
		if i >= len(masks) || strings.TrimSpace(masks[i]) == "" || strings.TrimSpace(ip) == "" {
			continue
		}
		out = append(out, LocalAddress{IP: strings.TrimSpace(ip), Mask: strings.TrimSpace(masks[i]), IfIndex: ifIndex, Adapter: adapter})
	}
	return out
}

// DefaultDest and DefaultMask are the default route's destination.
const (
	DefaultDest = "0.0.0.0"
	DefaultMask = "0.0.0.0"
)

// ipv4 parses a dotted IPv4 address, or nil.
func ipv4(s string) net.IP { return net.ParseIP(strings.TrimSpace(s)).To4() }

// networkOf is ip masked by mask, or nil when either does not parse.
func networkOf(ip, mask string) net.IP {
	i, m := ipv4(ip), ipv4(mask)
	if i == nil || m == nil {
		return nil
	}
	n := make(net.IP, 4)
	for k := range n {
		n[k] = i[k] & m[k]
	}
	return n
}

// sameNetwork reports whether network/mask and ip/ipMask describe the same
// connected network: the same mask and the same network address.
func sameNetwork(network, mask, ip, ipMask string) bool {
	if strings.TrimSpace(mask) != strings.TrimSpace(ipMask) {
		return false
	}
	n, o := networkOf(network, mask), networkOf(ip, ipMask)
	return n != nil && o != nil && n.Equal(o)
}

// contains reports whether child (childNet/childMask) lies inside parent
// (parentNet/parentMask): a strictly shorter mask whose network covers the
// child's. A network equal to the parent is not "inside" it; that is
// sameNetwork.
func contains(parentNet, parentMask, childNet, childMask string) bool {
	pb, cb := model.MaskPrefix(parentMask), model.MaskPrefix(childMask)
	if pb < 0 || cb < 0 || pb >= cb {
		return false
	}
	n, p := networkOf(childNet, parentMask), ipv4(parentNet)
	return n != nil && p != nil && n.Equal(p)
}

// InterfaceIP picks the adapter's address a gateway is reached through: the
// one whose network holds the gateway, else the first address. The routing
// table lists an interface by this address.
func InterfaceIP(gateway string, ips, masks []string) string {
	if gw := ipv4(gateway); gw != nil {
		for i, ip := range ips {
			if i >= len(masks) {
				break
			}
			m := ipv4(masks[i])
			if n := networkOf(ip, masks[i]); n != nil && m != nil {
				g := make(net.IP, 4)
				for k := range g {
					g[k] = gw[k] & m[k]
				}
				if g.Equal(n) {
					return strings.TrimSpace(ip)
				}
			}
		}
	}
	if len(ips) > 0 && strings.TrimSpace(ips[0]) != "" {
		return strings.TrimSpace(ips[0])
	}
	return ""
}

// IsDirectOn reports whether network/mask is the connected network of any of
// the address/mask pairs: same network address and same mask.
func IsDirectOn(ips, masks []string, network, mask string) bool {
	for i, ip := range ips {
		if i >= len(masks) {
			break
		}
		if sameNetwork(network, mask, ip, masks[i]) {
			return true
		}
	}
	return false
}

// directOn reports which local address reaches network/mask directly.
func directOn(local []LocalAddress, network, mask string) (LocalAddress, bool) {
	for _, la := range local {
		if sameNetwork(network, mask, la.IP, la.Mask) {
			return la, true
		}
	}
	return LocalAddress{}, false
}

// IndexForInterface returns the interface index of the interface holding ip,
// or 0 when no local address names it.
func IndexForInterface(local []LocalAddress, ip string) int {
	ip = strings.TrimSpace(ip)
	for _, la := range local {
		if la.IP == ip && la.IfIndex > 0 {
			return la.IfIndex
		}
	}
	return 0
}

// StepKind is what one step of an assessment does.
type StepKind int

const (
	StepAdd            StepKind = iota // add a route for the destination network
	StepDeleteDefault                  // remove the adapter's default route
	StepRemoveAdded                    // undo: remove a route an earlier run added
	StepRestoreDefault                 // undo: add back a default route an earlier run removed
	StepKeepDefault                    // the default route stays as it is
	StepGone                           // the default route to remove is gone already
	StepExists                         // a route for the network is in the table already
	StepDirect                         // the network is reached directly, no route
)

// String names the step the way the screen shows it.
func (k StepKind) String() string {
	switch k {
	case StepAdd:
		return "新增"
	case StepDeleteDefault:
		return "删除默认路由"
	case StepRemoveAdded:
		return "删除已加路由"
	case StepRestoreDefault:
		return "恢复默认路由"
	case StepKeepDefault:
		return "保留默认路由"
	case StepGone:
		return "默认路由已不存在"
	case StepExists:
		return "已存在"
	case StepDirect:
		return "直连"
	}
	return "未知"
}

// Runs reports whether the step executes a command.
func (k StepKind) Runs() bool {
	switch k {
	case StepAdd, StepDeleteDefault, StepRemoveAdded, StepRestoreDefault:
		return true
	}
	return false
}

// Step is one planned change.
type Step struct {
	Kind       StepKind
	Target     Target       // the destination network, for Add/Exists/Direct
	Entry      RouteEntry   // DeleteDefault/RemoveAdded/RestoreDefault: the route; Exists: the one found
	Others     []RouteEntry // DeleteDefault: the other default routes through the same gateway, on other interfaces
	Command    string       // the command to run; empty when nothing runs
	Persistent bool         // Add: the route is added with -p. DeleteDefault/RestoreDefault: the route is also in the persistent table
	Note       string       // what the screen says about the step
}

// scope names the table an entry is in.
func scope(e RouteEntry) string {
	if e.Persistent {
		return "永久"
	}
	return "活动"
}

// key is the fingerprint of the step's effect: what runs, and which other
// routes the step knows about.
func (s Step) key() string {
	if !s.Kind.Runs() {
		return fmt.Sprintf("%d:%s/%s", s.Kind, strings.TrimSpace(s.Target.Net), strings.TrimSpace(s.Target.Mask))
	}
	others := make([]string, 0, len(s.Others))
	for _, o := range s.Others {
		others = append(others, o.Gateway+">"+o.Interface)
	}
	sort.Strings(others)
	return fmt.Sprintf("%d:%s:%v:%s", s.Kind, s.Command, s.Persistent, strings.Join(others, ","))
}

// Assessment is a plan checked against the routing table and the machine's
// addresses: one step per destination network, then the default route.
type Assessment struct {
	Steps     []Step
	Conflicts []string // why nothing may run; the screen shows them and no command
}

// Commands lists the commands of the steps that run, in execution order.
func (a Assessment) Commands() []string {
	var out []string
	for _, s := range a.Steps {
		if s.Kind.Runs() {
			out = append(out, s.Command)
		}
	}
	return out
}

// ChangeCount is the number of steps that run a command.
func (a Assessment) ChangeCount() int {
	n := 0
	for _, s := range a.Steps {
		if s.Kind.Runs() {
			n++
		}
	}
	return n
}

// Fingerprint identifies the steps, so the assessment made at execution can
// be compared with the one the user confirmed.
func (a Assessment) Fingerprint() string {
	parts := make([]string, 0, len(a.Steps))
	for _, s := range a.Steps {
		parts = append(parts, s.key())
	}
	return strings.Join(parts, "|")
}

// Blocking returns an error naming every conflict, or nil.
func (a Assessment) Blocking() error {
	if len(a.Conflicts) == 0 {
		return nil
	}
	return errors.New(strings.Join(a.Conflicts, "；"))
}

// Assess checks p against the routing table entries and the machine's local
// addresses and lists what would change: the routes to add come first, then
// the default route. A destination that is a connected network of any local
// address is direct and gets no route; one already routed as planned is left
// alone; one routed differently, or inside a connected network, is a conflict
// and nothing runs. The default route is kept unless the plan removes it, and
// is then removed through the adapter's interface only, so another adapter's
// default route through the same gateway stays.
func Assess(p Plan, entries []RouteEntry, local []LocalAddress) Assessment {
	var a Assessment
	for _, t := range p.EffectiveTargets() {
		a.Steps = append(a.Steps, assessTarget(p, t, entries, local, &a))
	}
	a.Steps = append(a.Steps, assessDefault(p, entries, &a))
	return a
}

// assessTarget is the step for one destination network.
func assessTarget(p Plan, t Target, entries []RouteEntry, local []LocalAddress, a *Assessment) Step {
	netStr, maskStr := strings.TrimSpace(t.Net), strings.TrimSpace(t.Mask)
	gw := strings.TrimSpace(p.Gateway)
	if la, ok := directOn(local, netStr, maskStr); ok {
		who := la.Adapter
		if who == "" {
			who = la.IP
		}
		return Step{Kind: StepDirect, Target: t, Note: fmt.Sprintf("与网卡 %s 的直连网络相同（%s %s），不添加路由", who, la.IP, la.Mask)}
	}
	if len(local) == 0 && t.Direct {
		return Step{Kind: StepDirect, Target: t, Note: "与当前网卡的直连网络相同，不添加路由"}
	}
	for _, la := range local {
		if contains(networkOf(la.IP, la.Mask).String(), la.Mask, netStr, maskStr) {
			who := la.Adapter
			if who == "" {
				who = la.IP
			}
			a.Conflicts = append(a.Conflicts, fmt.Sprintf("目标 %s/%s 在网卡 %s 的直连网络 %s/%s 之内，添加后会改走网关；请移除该网段", netStr, maskStr, who, networkOf(la.IP, la.Mask), la.Mask))
		}
	}
	var active, persistent *RouteEntry
	for i := range entries {
		e := &entries[i]
		if strings.TrimSpace(e.Dest) != netStr || strings.TrimSpace(e.Mask) != maskStr {
			continue
		}
		if e.Persistent {
			if strings.TrimSpace(e.Gateway) == gw {
				persistent = e
			}
			continue
		}
		sameHere := strings.TrimSpace(e.Gateway) == gw && (p.InterfaceIP == "" || strings.TrimSpace(e.Interface) == strings.TrimSpace(p.InterfaceIP))
		if !sameHere {
			a.Conflicts = append(a.Conflicts, fmt.Sprintf("目标 %s/%s 已有%s路由经 %s、接口 %s，与计划不同；请先在「IPv4 路由表管理」处理", netStr, maskStr, scope(*e), e.Gateway, e.Interface))
			continue
		}
		if active == nil {
			active = e
		}
	}
	switch {
	case active != nil && p.Persist && persistent == nil:
		return Step{Kind: StepExists, Target: t, Entry: *active, Persistent: true,
			Note: fmt.Sprintf("活动条目已存在（跃点 %s）；永久表没有，Windows 不允许重复添加，如需永久请先删除该条目再勾选持久", active.Metric)}
	case active != nil:
		return Step{Kind: StepExists, Target: t, Entry: *active, Note: fmt.Sprintf("活动条目已存在（跃点 %s），跳过", active.Metric)}
	case persistent != nil:
		return Step{Kind: StepExists, Target: t, Entry: *persistent, Persistent: true,
			Note: "永久条目已存在，活动表暂无（接口连接后生效），跳过"}
	}
	return Step{Kind: StepAdd, Target: t, Command: addCommand(netStr, maskStr, gw, p.IfIndex, p.Persist), Persistent: p.Persist}
}

// assessDefault is the step for the adapter's default route.
func assessDefault(p Plan, entries []RouteEntry, a *Assessment) Step {
	gw := strings.TrimSpace(p.Gateway)
	iface := strings.TrimSpace(p.InterfaceIP)
	if p.KeepDefault {
		if e, ok := defaultRoute(entries, gw, iface); ok {
			return Step{Kind: StepKeepDefault, Entry: e, Note: fmt.Sprintf("保留经 %s 的默认路由（跃点 %s）", gw, e.Metric)}
		}
		return Step{Kind: StepKeepDefault, Note: "保留默认路由"}
	}
	if gw == "" {
		return Step{Kind: StepKeepDefault, Note: "未填写下一跳网关，默认路由不变"}
	}
	mine, others := splitDefaults(entries, gw, iface)
	persistent := hasPersistentDefault(entries, gw)
	if len(mine) == 0 {
		return Step{Kind: StepGone, Entry: RouteEntry{Dest: DefaultDest, Mask: DefaultMask, Gateway: gw, Interface: iface}, Others: others, Persistent: persistent,
			Note: fmt.Sprintf("经 %s 的默认路由已不存在，无需删除", gw)}
	}
	if len(mine) > 1 {
		a.Conflicts = append(a.Conflicts, fmt.Sprintf("经 %s 的默认路由在本网卡上有 %d 条，无法唯一定位；请先在「IPv4 路由表管理」处理", gw, len(mine)))
		return Step{Kind: StepDeleteDefault, Entry: mine[0], Others: others, Persistent: persistent}
	}
	if len(others) > 0 && p.IfIndex == 0 {
		a.Conflicts = append(a.Conflicts, fmt.Sprintf("接口 %s 也有经 %s 的默认路由，而当前网卡没有接口索引，无法只删除本网卡的；请刷新网卡信息后重试", ifaceList(others), gw))
	}
	suffix := ""
	if p.IfIndex > 0 {
		suffix = fmt.Sprintf(" if %d", p.IfIndex)
	}
	cmd := fmt.Sprintf("route delete %s mask %s %s%s", DefaultDest, DefaultMask, gw, suffix)
	note := fmt.Sprintf("删除本网卡经 %s 的默认路由（跃点 %s）", gw, mine[0].Metric)
	if p.IfIndex > 0 {
		note += fmt.Sprintf("，按接口 %d 精确匹配", p.IfIndex)
	}
	if len(others) > 0 {
		note += fmt.Sprintf("；接口 %s 经同一网关的默认路由不受影响", ifaceList(others))
	}
	if persistent {
		note += "；永久表中也有此默认路由"
	}
	return Step{Kind: StepDeleteDefault, Entry: mine[0], Others: others, Command: cmd, Persistent: persistent, Note: note}
}

// ifaceList joins the interface addresses of entries.
func ifaceList(entries []RouteEntry) string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Interface)
	}
	return strings.Join(out, "、")
}

// defaultRoute finds the active default route through gw on iface; an empty
// gw or iface matches any.
func defaultRoute(entries []RouteEntry, gw, iface string) (RouteEntry, bool) {
	for _, e := range entries {
		if e.Persistent || !isDefault(e) {
			continue
		}
		if (gw == "" || e.Gateway == gw) && (iface == "" || e.Interface == iface) {
			return e, true
		}
	}
	return RouteEntry{}, false
}

// splitDefaults divides the active default routes through gw into the ones on
// iface (mine) and the ones on other interfaces (others). An empty iface
// puts them all in mine.
func splitDefaults(entries []RouteEntry, gw, iface string) (mine, others []RouteEntry) {
	for _, e := range entries {
		if e.Persistent || !isDefault(e) || strings.TrimSpace(e.Gateway) != gw {
			continue
		}
		if iface == "" || strings.TrimSpace(e.Interface) == iface {
			mine = append(mine, e)
		} else {
			others = append(others, e)
		}
	}
	return mine, others
}

// hasPersistentDefault reports whether the persistent table lists a default
// route through gw.
func hasPersistentDefault(entries []RouteEntry, gw string) bool {
	for _, e := range entries {
		if e.Persistent && isDefault(e) && strings.TrimSpace(e.Gateway) == gw {
			return true
		}
	}
	return false
}

// isDefault reports whether e is a default route.
func isDefault(e RouteEntry) bool {
	return strings.TrimSpace(e.Dest) == DefaultDest && strings.TrimSpace(e.Mask) == DefaultMask
}

// addCommand is the `route add` of a destination network.
func addCommand(netStr, maskStr, gw string, ifIndex int, persist bool) string {
	cmd := fmt.Sprintf("route add %s mask %s %s", netStr, maskStr, gw)
	if ifIndex > 0 {
		cmd += fmt.Sprintf(" if %d", ifIndex)
	}
	if persist {
		cmd += " -p"
	}
	return cmd
}

// deleteRouteCommand is the `route delete` of one route through gw; the
// interface is named whenever its index is known, so a twin route through
// the same gateway on another adapter stays.
func deleteRouteCommand(netStr, maskStr, gw string, ifIndex int, persist bool) string {
	cmd := fmt.Sprintf("route delete %s mask %s %s", netStr, maskStr, gw)
	if ifIndex > 0 {
		cmd += fmt.Sprintf(" if %d", ifIndex)
	}
	if persist {
		cmd += " -p"
	}
	return cmd
}

// restoreDefaultCommand adds back a default route e as it was, through the
// interface when its index is known, with the metric it had.
func restoreDefaultCommand(e RouteEntry, ifIndex int, persist bool) string {
	cmd := fmt.Sprintf("route add %s mask %s %s", DefaultDest, DefaultMask, strings.TrimSpace(e.Gateway))
	if ifIndex > 0 {
		cmd += fmt.Sprintf(" if %d", ifIndex)
	}
	if model.ValidateIPv4(e.Gateway) == nil && strings.TrimSpace(e.Metric) != "" && !strings.ContainsAny(e.Metric, " \t") {
		cmd += " metric " + strings.TrimSpace(e.Metric)
	}
	if persist {
		cmd += " -p"
	}
	return cmd
}

// restoreRouteCommand adds back a route e as it was. Routes reached on-link
// have no gateway to name and are not restored.
func restoreRouteCommand(e RouteEntry, ifIndex int) string {
	if ipv4(e.Gateway) == nil {
		return ""
	}
	cmd := fmt.Sprintf("route add %s mask %s %s", strings.TrimSpace(e.Dest), strings.TrimSpace(e.Mask), strings.TrimSpace(e.Gateway))
	if ifIndex > 0 {
		cmd += fmt.Sprintf(" if %d", ifIndex)
	}
	if strings.TrimSpace(e.Metric) != "" && !strings.ContainsAny(e.Metric, " \t") {
		cmd += " metric " + strings.TrimSpace(e.Metric)
	}
	if e.Persistent {
		cmd += " -p"
	}
	return cmd
}

// presentActive reports whether the active table holds dest/mask through gw;
// iface is matched too when it is not empty.
func presentActive(entries []RouteEntry, dest, mask, gw, iface string) bool {
	for _, e := range entries {
		if e.Persistent {
			continue
		}
		if matchesRoute(e, dest, mask, gw, iface) {
			return true
		}
	}
	return false
}

// presentPersistent reports whether the persistent table holds dest/mask
// through gw.
func presentPersistent(entries []RouteEntry, dest, mask, gw string) bool {
	for _, e := range entries {
		if e.Persistent && matchesRoute(e, dest, mask, gw, "") {
			return true
		}
	}
	return false
}

// matchesRoute reports whether e is dest/mask through gw (and on iface,
// when given).
func matchesRoute(e RouteEntry, dest, mask, gw, iface string) bool {
	if strings.TrimSpace(e.Dest) != strings.TrimSpace(dest) || strings.TrimSpace(e.Mask) != strings.TrimSpace(mask) {
		return false
	}
	if gw != "" && strings.TrimSpace(e.Gateway) != strings.TrimSpace(gw) {
		return false
	}
	if iface != "" && strings.TrimSpace(e.Interface) != strings.TrimSpace(iface) {
		return false
	}
	return true
}

// sameEntry reports whether two active table rows are the same route.
func sameEntry(a, b RouteEntry) bool {
	return matchesRoute(a, b.Dest, b.Mask, b.Gateway, b.Interface) && a.Persistent == b.Persistent
}

// hasEntry reports whether entries holds the same route as e.
func hasEntry(entries []RouteEntry, e RouteEntry) bool {
	for _, o := range entries {
		if sameEntry(o, e) {
			return true
		}
	}
	return false
}
