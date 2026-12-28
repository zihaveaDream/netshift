package ui

import (
	"cmp"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

const (
	connFlowMode = iota
	connListMode
)

type connFlowView struct {
	mode             int
	selected         connProcessID
	lastName         string
	lastCount        int
	lastAt           time.Time
	filter           [8]string
	scroll           ui.ScrollState
	ascending, still bool
}

// 不以同名程序代替进程实例。缺少 PID 的回收记录单独归类。
type connProcessID struct {
	pid      uint32
	started  time.Time
	image    string
	released bool
}

func connIdentity(r *trafficConnRow) connProcessID {
	p := r.Flow.Process
	return connProcessID{
		pid: p.PID, started: p.Started.UTC(),
		image:    strings.ToLower(firstNonEmptyUI(p.Path, p.Name, p.App, "进程未知")),
		released: r.Released && p.PID == 0,
	}
}

type connProcess struct {
	id                connProcessID
	name              string
	sameName          bool
	rows, unknown     []*trafficConnRow
	in, out, released int
}

func (p *connProcess) pidText() string {
	if p.id.pid == 0 {
		if p.id.released {
			return "等待回收"
		}
		return "PID 未知"
	}
	if p.released > 0 {
		return fmt.Sprintf("PID %d，等待回收 %d 条", p.id.pid, p.released)
	}
	return fmt.Sprintf("PID %d", p.id.pid)
}

func (p *connProcess) caption() string {
	return p.name + "（" + p.pidText() + "）"
}

// 聚合在筛选之后、列表分页之前执行，切换视图不改变连接的顺序或数量。
func (v *connFlowView) group(rows []*trafficConnRow) ([]*connProcess, *connProcess) {
	byID := make(map[connProcessID]*connProcess)
	var processes []*connProcess
	for _, r := range rows {
		id := connIdentity(r)
		p := byID[id]
		if p == nil {
			proc := r.Flow.Process
			name := firstNonEmptyUI(proc.Name, proc.App, "进程未知")
			if id.released {
				name = "进程已释放"
			}
			p = &connProcess{id: id, name: name}
			byID[id] = p
			processes = append(processes, p)
		}
		p.rows = append(p.rows, r)
		if r.Released {
			p.released++
		}
		switch r.Flow.Direction {
		case fw.Inbound:
			p.in++
		case fw.Outbound:
			p.out++
		default:
			p.unknown = append(p.unknown, r)
		}
	}
	slices.SortStableFunc(processes, func(a, b *connProcess) int {
		d := cmp.Compare(len(b.rows), len(a.rows))
		if v.ascending {
			d = -d
		}
		return cmp.Or(d, cmp.Compare(a.name, b.name), cmp.Compare(a.id.pid, b.id.pid), a.id.started.Compare(b.id.started), cmp.Compare(a.id.image, b.id.image))
	})
	names := make(map[string]int, len(processes))
	for _, p := range processes {
		names[strings.ToLower(p.name)]++
	}
	for _, p := range processes {
		p.sameName = names[strings.ToLower(p.name)] > 1
	}
	current := byID[v.selected]
	// 仅首次打开或用户更改筛选时可自动选择，不让新进程接替已消失的实例。
	if current == nil && v.selected == (connProcessID{}) && len(processes) > 0 {
		current = processes[0]
		v.selected = current.id
		v.scroll.X, v.scroll.Y = 0, 0
	}
	if current != nil {
		v.lastName, v.lastCount = current.name, len(current.rows)
	}
	return processes, current
}

func (v *fwViewState) syncFlowFilter(rows []*trafficConnRow) {
	filter := [8]string{v.Query, v.Filters["process"], v.Filters["dir"], v.Filters["proto"], v.Filters["nicGUID"], v.Filters["family"], v.Filters["state"], v.Filters["released"]}
	if v.flow.filter == filter {
		return
	}
	v.flow.filter = filter
	for _, r := range rows {
		if connIdentity(r) == v.flow.selected {
			return
		}
	}
	v.flow.selected = connProcessID{}
	v.flow.lastName, v.flow.lastCount = "", 0
}

type connPeer struct {
	addr   string
	rows   []*trafficConnRow
	other  int
	active bool
}

func (p *connProcess) peers(dir string, limit int) []connPeer {
	var peers []connPeer
	index := make(map[string]int)
	for _, r := range p.rows {
		if r.Flow.Direction != dir {
			continue
		}
		addr := r.Flow.RemoteAddr
		if ip, err := netip.ParseAddr(addr); err == nil {
			addr = ip.String() // 保留 IPv6 作用域
		}
		i, ok := index[addr]
		if !ok {
			i = len(peers)
			index[addr] = i
			peers = append(peers, connPeer{addr: firstNonEmptyUI(addr, "未知地址")})
		}
		peers[i].rows = append(peers[i].rows, r)
		peers[i].active = peers[i].active || !r.Released
	}
	slices.SortFunc(peers, func(a, b connPeer) int {
		return cmp.Or(cmp.Compare(len(b.rows), len(a.rows)), cmp.Compare(a.addr, b.addr))
	})
	if limit > 0 && len(peers) > limit {
		tail := peers[limit-1:]
		more := connPeer{other: len(tail), addr: fmt.Sprintf("其他 %d 个地址", len(tail))}
		for _, peer := range tail {
			more.rows = append(more.rows, peer.rows...)
			more.active = more.active || peer.active
		}
		peers = append(peers[:limit-1], more)
	}
	return peers
}

func (g connPeer) subtitle() string {
	if !g.active {
		return "等待回收"
	}
	if g.other > 0 {
		return "查看剩余地址"
	}
	ports := make(map[uint16]bool)
	first := g.rows[0].Flow
	proto := first.Protocol
	for _, r := range g.rows {
		f := r.Flow
		if proto != f.Protocol {
			proto = "TCP / UDP"
		}
		port := f.RemotePort
		if f.Direction == fw.Inbound {
			port = f.LocalPort
		}
		if port != 0 {
			ports[port] = true
		}
	}
	var sorted []uint16
	for port := range ports {
		sorted = append(sorted, port)
	}
	slices.Sort(sorted)
	var labels []string
	for _, port := range sorted[:min(len(sorted), 2)] {
		labels = append(labels, strconv.Itoa(int(port)))
	}
	if len(sorted) > 2 {
		labels = append(labels, "…")
	}
	if len(labels) == 0 {
		labels = []string{"端口未知"}
	}
	if first.Direction == fw.Inbound {
		proto = "本机"
	}
	if ip, err := netip.ParseAddr(g.addr); err == nil && ip.IsLoopback() {
		proto = "本机回环"
	}
	return proto + " " + strings.Join(labels, ", ")
}

// 仅在当前连接视图内比较相邻采样，不启用访问日志，不补猜两次采样之间的握手。
const maxConnChanges = 240

type connChange struct {
	row   trafficConnRow
	at    time.Time
	ended bool
}

func (t *fwTrafficState) recordConnChanges(rows []trafficConnRow, current map[string]trafficConnRow, now time.Time) {
	previous := make(map[string]*trafficConnRow, len(t.conns))
	for i := range t.conns {
		r := &t.conns[i]
		if !r.Released {
			previous[r.Key] = r
		}
	}
	var updates []connChange
	for i := range rows {
		r := &rows[i]
		if r.Released {
			continue
		}
		old := previous[r.Key]
		if old == nil || old.StateText != r.StateText || r.IsUDP && !r.ObservedAt.Equal(old.ObservedAt) {
			updates = append(updates, connChange{row: *r, at: now})
			if len(updates) == maxConnChanges {
				break
			}
		}
	}
	for i := range t.conns {
		if len(updates) == maxConnChanges {
			break
		}
		r := &t.conns[i]
		if next, ok := current[r.Key]; !r.Released && (!ok || next.Released) {
			updates = append(updates, connChange{row: *r, at: now, ended: true})
		}
	}
	if len(updates) > 0 {
		t.connChanges = append(updates, t.connChanges[:min(len(t.connChanges), maxConnChanges-len(updates))]...)
	}
}

func (e connChange) state() string {
	if e.ended {
		if e.row.IsUDP {
			return "观测到期"
		}
		return "已结束"
	}
	if e.row.IsUDP {
		return "UDP 通信观测 " + trafficShortTime(firstTimeOr(e.row.ObservedAt, e.row.Flow.At))
	}
	s, _, _ := strings.Cut(e.row.StateText, "（")
	return firstNonEmptyUI(s, "状态未知")
}

func (v *fwViewState) changesFor(p *connProcess, changes []connChange) []connChange {
	var visible []connChange
	for i := range changes {
		e := &changes[i]
		if connIdentity(&e.row) == p.id && v.matchesConnection(&e.row) {
			visible = append(visible, *e)
		}
	}
	return visible
}
