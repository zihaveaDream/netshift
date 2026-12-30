//go:build windows

package ui

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSnapshotComparisonModal(t *testing.T) {
	for _, size := range [][2]int{{680, 540}, {1020, 620}, {1560, 900}} {
		w, h := size[0], size[1]
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			resetLocaleForTest(t)
			resetAppearanceForTest(t)
			app, id, f, _, _ := restorePreviewFixture(t)
			app.work.page = pageSnapshots
			app.Snap.Query = "北京"
			tt := ui.NewTester(app.MainView, w, h)
			tt.Frame()
			origin := bounds(t, tt, "对比")
			if err := tt.Click("对比"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if app.Snap.Selected != id || !app.mainModalOpen() || !tt.HasText("配置对比") || !tt.HasText("记录（恢复后）") || !tt.HasText("192.168.1.20") || !tt.HasText("192.168.1.10") {
				t.Fatalf("未显示当前记录与网卡对比：%v", tt.Texts())
			}
			if app.restorePreviewOpen() || len(f.writes) != 0 {
				t.Fatal("只读对比触发了恢复")
			}
			closeButton := bounds(t, tt, "关闭对比")
			if closeButton.Y+closeButton.H > float32(h) || closeButton.X+closeButton.W > float32(w) {
				t.Fatal("关闭按钮越界")
			}
			captureFWDialog(t, tt, fmt.Sprintf("history-compare-%d", w))
			body := bounds(t, tt, "配置对比内容")
			tt.Scroll(body.X+body.W/2, body.Y+body.H/2, 0, 1200)
			tt.Frame()
			if after := bounds(t, tt, "关闭对比"); after.Y != closeButton.Y {
				t.Fatal("正文滚动后操作区移动")
			}
			tt.Key(ui.Cmd, ui.KeyO)
			tt.Frame()
			if app.work.page != pageSnapshots || !app.mainModalOpen() {
				t.Fatal("弹窗期间触发了主窗口快捷键")
			}
			tt.Key(0, ui.KeyEscape)
			tt.Frame()
			if app.mainModalOpen() || app.Snap.Selected != "" || app.Snap.comparison != nil || app.Snap.Query != "北京" || app.work.page != pageSnapshots || len(f.writes) != 0 {
				t.Fatal("Esc 没有只关闭对比或丢失原页面")
			}
			if back := bounds(t, tt, "对比"); back.Y != origin.Y {
				t.Fatal("历史列表位置改变")
			}
			if err := tt.Click("对比"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			app.adapters, app.allAdapters = nil, nil
			tt.Frame()
			if !tt.HasText("网卡已不存在或被更换") {
				t.Fatal("网卡消失后未提示")
			}
			app.Snap.mu.Lock()
			app.Snap.entries = nil
			app.Snap.mu.Unlock()
			tt.Frame()
			if !tt.HasText("原记录已移除") || app.Snap.Selected != id {
				t.Fatal("记录失效时应保留只读副本")
			}
			if err := tt.Click("关闭对比"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if app.mainModalOpen() || len(f.writes) != 0 {
				t.Fatal("对比关闭后仍为模态或写入了配置")
			}
		})
	}
}
