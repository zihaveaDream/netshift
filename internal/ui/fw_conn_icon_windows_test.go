//go:build windows

package ui

import (
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	fw "netshift/internal/firewall"
)

func TestConnIconCache(t *testing.T) {
	row := func(id uint32, path string) trafficConnRow {
		return trafficConnRow{Flow: fw.Flow{Process: fw.Process{PID: id, Path: path}}}
	}
	const path = "C:\\Programs\\Client.exe"
	rows := []trafficConnRow{row(1, path), row(2, strings.ToUpper(path)), row(1, "D:\\Other\\Client.exe"), row(0, "C:\\old.exe")}
	for _, s := range []string{"", "app.exe", "C:relative.exe", "C:\\App.dll", "C:\\App.exe:other.exe", "\\\\server\\share\\a.exe", "\\\\?\\C:\\Apps\\a.exe"} {
		if connIconLocalPath(s) {
			t.Fatalf("不应从此路径加载图标：%q", s)
		}
	}
	now := time.Now()
	var cache connIconCache
	got := cache.pending(rows, now)
	if len(got) != 2 || got[0] != path || got[1] != rows[2].Flow.Process.Path {
		t.Fatalf("按路径去重错误：%v", got)
	}
	cache.put(path, image.NewRGBA(image.Rect(0, 0, 32, 32)), now)
	cache.put(got[1], nil, now)
	picture := cache.lookup(rows[0].Flow.Process)
	if picture == nil || cache.lookup(rows[1].Flow.Process) != picture || cache.lookup(rows[2].Flow.Process) != nil {
		t.Fatal("同路径未共享图标或不同路径复用了旧图标")
	}
	if len(cache.pending(rows, now.Add(2*time.Second))) != 0 {
		t.Fatal("普通采样不应重复提取图标")
	}
	if retry := cache.pending(rows, now.Add(time.Minute)); len(retry) != 1 || retry[0] != got[1] {
		t.Fatal("缺失的图标应延后重试")
	}
	if len(cache.pending(rows, now.Add(10*time.Minute))) != 2 {
		t.Fatal("长期运行时图标应能更新")
	}
	rows = nil
	for i := 1; i <= connIconLimit+5; i++ {
		rows = append(rows, row(uint32(i), fmt.Sprintf("C:\\app%d.exe", i)))
	}
	if len(cache.pending(rows, now)) != connIconLimit || len(cache.entries) != connIconLimit {
		t.Fatal("缓存超过上限")
	}
	cache.put(path, image.NewRGBA(image.Rect(0, 0, 32, 32)), now)
	if len(cache.entries) != connIconLimit {
		t.Fatal("已淘汰进程的迟到图标被写回")
	}
}
