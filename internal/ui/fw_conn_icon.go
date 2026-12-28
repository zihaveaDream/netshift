package ui

import (
	"context"
	"image"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

const connIconLimit = 256

type connIconEntry struct {
	bitmap  *ui.Bitmap
	expires time.Time
}

type connIconCache struct {
	entries map[string]connIconEntry
	loading context.Context
}

func connIconLocalPath(path string) bool {
	// 不根据进程名搜索，也不访问 UNC、设备路径或备用数据流。
	return len(path) > 3 && path[1] == ':' && path[2] == '\\' &&
		filepath.IsAbs(path) && !strings.Contains(path[2:], ":") && strings.EqualFold(filepath.Ext(path), ".exe")
}

func (cache *connIconCache) lookup(p fw.Process) *ui.Bitmap {
	if p.PID == 0 || p.Path == "" {
		return nil
	}
	return cache.entries[strings.ToLower(p.Path)].bitmap
}

// 每轮连接采样只处理一次每个程序。相同路径的多个 PID、流向图与列表共用位图。
func (cache *connIconCache) pending(rows []trafficConnRow, now time.Time) []string {
	next := make(map[string]connIconEntry, min(len(rows), connIconLimit))
	var paths []string
	for i := range rows {
		p := rows[i].Flow.Process
		if p.PID == 0 || !connIconLocalPath(p.Path) {
			continue
		}
		key := strings.ToLower(p.Path)
		if _, seen := next[key]; seen {
			continue
		}
		entry := cache.entries[key]
		if !now.Before(entry.expires) {
			paths = append(paths, p.Path)
		}
		next[key] = entry
		if len(next) == connIconLimit {
			break
		}
	}
	cache.entries = next
	return paths
}

func (cache *connIconCache) put(path string, img *image.RGBA, now time.Time) {
	key := strings.ToLower(path)
	if _, ok := cache.entries[key]; !ok {
		return
	}
	// 无图标、程序已退出或路径受限时使用通用图标，避免每两秒重试。
	entry := connIconEntry{expires: now.Add(time.Minute)}
	if img != nil {
		entry.bitmap = ui.NewBitmap(img)
		entry.expires = now.Add(10 * time.Minute)
	}
	cache.entries[key] = entry
}

func (a *App) loadConnIcons(ctx context.Context) {
	s := &a.fw
	cache := &s.traffic.icons
	if ctx == nil || ctx.Err() != nil || s.viewCtx != ctx || s.tab != fwConnections || cache.loading == ctx || a.main == nil || a.isClosed() {
		return
	}
	paths := cache.pending(s.traffic.conns, time.Now())
	if len(paths) == 0 {
		return
	}
	cache.loading = ctx
	go func() {
		for len(paths) > 0 {
			batch := paths[:min(8, len(paths))]
			paths = paths[len(batch):]
			done := len(paths) == 0
			icons := make([]*image.RGBA, len(batch))
			for i, path := range batch {
				if ctx.Err() != nil {
					return
				}
				icons[i] = readConnProgramIcon(path)
			}
			a.postAffectingIf([]string{"main"}, func() bool {
				if ctx.Err() != nil || s.viewCtx != ctx || cache.loading != ctx {
					return false
				}
				now := time.Now()
				for i, img := range icons {
					cache.put(batch[i], img, now)
				}
				if done {
					cache.loading = nil
				}
				return true
			})
		}
	}()
}

func connProgramIcon(c *ui.Context, bitmap *ui.Bitmap, size float32, fallback string, fg ui.Color) {
	if bitmap != nil {
		ui.Image(c, bitmap).Size(size, size).Shrink(0)
		return
	}
	nsIcon(c, fallback, size, fg)
}
