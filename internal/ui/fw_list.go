package ui

import (
	"cmp"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

func (v *fwViewState) cycleSort(key string) {
	switch {
	case key == "" || v.Sort == key && v.Descending:
		v.Sort, v.Descending = "", false
	case v.Sort == key:
		v.Descending = true
	default:
		v.Sort, v.Descending = key, false
	}
	v.ResetScroll()
}

func fwSortHeading(c *ui.Context, v *fwViewState, key, title string, width float32, left bool, detail ...string) ui.Element {
	glyph, fg := "↕", colTextMuted
	next := "升序"
	if key == v.Sort {
		glyph, fg, next = "↑", colAccent, "降序"
		if v.Descending {
			glyph, next = "↓", "恢复默认"
		}
	}
	b := ui.ButtonBase(c).Width(width).Shrink(0).Height(rowH).Radius(ctrlRadius).Gap(3).AlignItems(ui.Center).
		Label("按" + title + "排序").OnClick(func() { v.cycleSort(key) })
	if left {
		b.Justify(ui.Start)
	} else {
		b.Justify(ui.Center)
	}
	if b.Hovered() || b.FocusVisible() {
		b.Background(colAccentSoft)
	}
	lines := append([]string{title + "\n点击" + next}, detail...)
	lines = append(lines, "顺序：升序 → 降序 → 默认")
	return nsTooltip(c, b, strings.Join(lines, "\n")).Children(func() {
		ui.Text(c, title).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel).SingleLine().MinWidth(0).Ellipsis("…")
		ui.Text(c, glyph).FontSize(hintSize).TextColor(fg).Shrink(0)
	})
}

func (v *fwViewState) pageCount(n int) int {
	if v.PageSize <= 0 {
		return 1
	}
	return max(1, (n+v.PageSize-1)/v.PageSize)
}
func (v *fwViewState) goPage(page int) {
	page = max(0, min(page, v.pageCount(v.Shown)-1))
	if v.Page != page {
		v.releasePortHold()
		v.anchor = fwScrollAnchor{}
		v.Page = page
		v.Scroll.Y = 0
	}
}

func fwPager(c *ui.Context, v *fwViewState) {
	pages := v.pageCount(v.Shown)
	v.goPage(v.Page)
	options := []string{"每页 50 条", "每页 100 条", "每页 200 条", "每页 500 条", "显示全部"}
	sizes := []int{50, 100, 200, 500, 0}
	selected := options[max(0, slices.Index(sizes, v.PageSize))]
	ui.Row(c).Gap(4).Shrink(0).AlignItems(ui.Center).Children(func() {
		if v.Sort != "" {
			nsTooltip(c, fwAction(c, "恢复默认", 66, colAccent, func() { v.cycleSort("") }), "恢复列表的初始顺序，保留筛选")
		}
		sel := ui.Select(c, &selected, options).MinWidth(0).Width(124).PaddingX(9).Height(rowH - 2).FontSize(bodySize - 1).Label("每页数量")
		if sel.Changed() {
			if i := slices.Index(options, selected); i >= 0 {
				v.PageSize = sizes[i]
				v.ResetScroll()
			}
		}
		if pages == 1 {
			if v.PageSize > 0 && v.Shown > 0 {
				ui.Text(c, "1 / 1").FontSize(hintSize).TextColor(colTextMuted).PaddingX(5).SingleLine()
			}
			return
		}
		link := func(label string, target int) {
			fwAction(c, label, 40, colLabel, func() { v.goPage(target) }).Disabled(target < 0 || target == v.Page || target >= pages)
		}
		link("首页", 0)
		link("上页", v.Page-1)
		ui.Text(c, fmt.Sprintf("%d / %d", v.Page+1, pages)).FontSize(hintSize).FontFeatures("tnum").TextColor(colText).PaddingX(5).SingleLine()
		link("下页", v.Page+1)
		link("末页", pages-1)
	})
}

// 排序在筛选结果上进行；只重排索引，不改采集快照或访问事件的缓存。
type fwOrderKey struct {
	addr netip.Addr
	n    int64
	text string
}

func fwTextKey(s string) fwOrderKey { return fwOrderKey{text: strings.ToLower(s)} }
func fwAddrKey(addr string, port uint16) fwOrderKey {
	ip, err := netip.ParseAddr(addr)
	if err != nil {
		return fwTextKey(fw.FormatTrafficEndpoint(addr, port))
	}
	return fwOrderKey{addr: ip, n: int64(port)}
}
func (a fwOrderKey) compare(b fwOrderKey) int {
	if c := a.addr.Compare(b.addr); c != 0 {
		return c
	}
	if c := cmp.Compare(a.n, b.n); c != 0 {
		return c
	}
	return strings.Compare(a.text, b.text)
}
func fwGridPage[T any](v *fwViewState, rows []T, key func(T) fwOrderKey) []T {
	n := len(rows)
	page := min(max(v.Page, 0), v.pageCount(n)-1)
	if page != v.Page {
		v.Page = page
		v.anchor = fwScrollAnchor{}
		v.Scroll.Y = 0
	}
	lo, hi := 0, n
	if v.PageSize > 0 {
		lo = page * v.PageSize
		hi = min(n, lo+v.PageSize)
	}
	if v.Sort == "" || n < 2 {
		return rows[lo:hi]
	}
	type index struct {
		i   int
		key fwOrderKey
	}
	order := make([]index, n)
	for i, r := range rows {
		order[i] = index{i, key(r)}
	}
	slices.SortStableFunc(order, func(a, b index) int {
		d := a.key.compare(b.key)
		if v.Descending {
			return -d
		}
		return d
	})
	out := make([]T, hi-lo)
	for i, entry := range order[lo:hi] {
		out[i] = rows[entry.i]
	}
	return out
}

func fwRuleOrder(key string, r fw.Rule, tags []fw.Tag) fwOrderKey {
	switch key {
	case "origin":
		return fwTextKey(r.Origin)
	case "port":
		ports := r.LocalPort
		if ports == "" || ports == fw.Any {
			ports = r.RemotePort
		}
		first, _, _ := strings.Cut(ports, ",")
		first, _, _ = strings.Cut(first, "-")
		n, err := strconv.ParseUint(strings.TrimSpace(first), 10, 16)
		if err != nil {
			n = 65536
		}
		return fwOrderKey{n: int64(n), text: r.Direction + r.Protocol + ports}
	case "policy":
		return fwTextKey(r.Action + strconv.FormatBool(r.Enabled))
	case "tags":
		if len(tags) > 0 {
			return fwTextKey(tags[0].Name)
		}
		return fwOrderKey{}
	}
	return fwTextKey(r.Name)
}

func fwEventOrder(key string, e fw.TrafficAccessEvent) fwOrderKey {
	switch key {
	case "program":
		return fwTextKey(firstNonEmptyUI(e.Flow.Process.Name, e.Flow.Process.App))
	case "port":
		return fwOrderKey{n: int64(e.Flow.LocalPort), text: e.Flow.Protocol}
	case "endpoint":
		if e.Flow.Direction == fw.Inbound {
			return fwAddrKey(e.SrcAddr, e.SrcPort)
		}
		if e.Flow.Direction == fw.Outbound {
			return fwAddrKey(e.DstAddr, e.DstPort)
		}
		if e.SourceKind == fw.TrafficSourceSessions {
			return fwAddrKey(e.Flow.RemoteAddr, e.Flow.RemotePort)
		}
		return fwAddrKey(e.SrcAddr, e.SrcPort)
	case "result":
		return fwTextKey(trafficResultLabel(e.Result))
	}
	return fwOrderKey{n: e.Flow.At.UnixNano()}
}
