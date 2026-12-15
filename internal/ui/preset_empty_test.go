package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func presetEmptyCenterX(r ui.Rect) float32 { return r.X + r.W/2 }

// assertPresetEmptyCentered 验证空态整体位于筛选控件与底部操作栏之间的可用区域内，
// 并且图标、标题、说明作为一组在水平和垂直方向都居中。
func assertPresetEmptyCentered(t *testing.T, tt *ui.Tester, width, height int, filtered bool) {
	t.Helper()
	area := bounds(t, tt, nsLabel("方案列表空状态", "Profile list empty state"))
	group := bounds(t, tt, nsLabel("方案列表空状态内容", "Profile list empty state content"))
	if area.W <= 0 || area.H <= 0 || group.W <= 0 || group.H <= 0 {
		t.Fatalf("空态区域未显示：area=%+v group=%+v", area, group)
	}
	if !nearly(presetEmptyCenterX(area), presetEmptyCenterX(group)) {
		t.Errorf("空态内容未水平居中：area=%+v group=%+v", area, group)
	}
	if !nearly(centerY(area), centerY(group)) {
		t.Errorf("空态内容未垂直居中：area=%+v group=%+v", area, group)
	}

	if filtered {
		msg := bounds(t, tt, tr("presets.empty_filter"))
		if !nearly(presetEmptyCenterX(msg), presetEmptyCenterX(area)) || msg.Y < group.Y-0.5 || msg.Y+msg.H > group.Y+group.H+0.5 {
			t.Errorf("筛选无结果文案未居中：msg=%+v area=%+v group=%+v", msg, area, group)
		}
	} else {
		title := bounds(t, tt, tr("main.presets.empty_title"))
		desc := bounds(t, tt, tr("presets.empty"))
		if !nearly(presetEmptyCenterX(title), presetEmptyCenterX(area)) {
			t.Errorf("空态标题未水平居中：title=%+v area=%+v", title, area)
		}
		if !nearly(presetEmptyCenterX(desc), presetEmptyCenterX(area)) {
			t.Errorf("空态说明未水平居中：desc=%+v area=%+v", desc, area)
		}
		if title.Y+title.H > desc.Y+0.5 {
			t.Errorf("空态标题与说明未上下分行：title=%+v desc=%+v", title, desc)
		}
	}

	filter := bounds(t, tt, tr("presets.group_by_location"))
	toolbar := bounds(t, tt, tr("presets.batch_location_action"))
	if area.Y < filter.Y+filter.H-0.5 {
		t.Errorf("空态区域越过筛选控件：area=%+v filter=%+v", area, filter)
	}
	if area.Y+area.H > toolbar.Y+0.5 {
		t.Errorf("空态区域越过底部操作栏：area=%+v toolbar=%+v", area, toolbar)
	}
	if toolbar.X < 0 || toolbar.Y < 0 || toolbar.X+toolbar.W > float32(width)+0.5 || toolbar.Y+toolbar.H > float32(height)+0.5 {
		t.Errorf("底部操作按钮超出窗口：toolbar=%+v window=%dx%d", toolbar, width, height)
	}
}

func TestPresetListEmptyStateCentered(t *testing.T) {
	cases := []struct {
		name     string
		width    int
		height   int
		embedded bool
	}{
		{"标准宽度", 1020, 620, true},
		{"紧凑宽度", 900, 620, true},
		{"窄窗小高度", 780, 580, true},
		{"独立渲染", 780, 580, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := newLayoutApp(t)
			view := app.PresetsView
			if tc.embedded {
				app.openPresets()
				view = app.MainView
			}
			tt := ui.NewTester(view, tc.width, tc.height)
			tt.Frame()
			assertPresetEmptyCentered(t, tt, tc.width, tc.height, false)

			// 保存方案后列表正常显示，空态与滚动列表切换。
			mustSaveProfile(t, app, manageTestProfile("北京办公", "北京", "192.168.1.10", "255.255.255.0", "192.168.1.1"))
			tt.Frame()
			if !tt.HasText("北京办公") {
				t.Fatalf("保存后列表未显示方案：%v", tt.Texts())
			}
			if _, ok := tt.Find(nsLabel("方案列表空状态", "Profile list empty state")); ok {
				t.Error("非空列表仍显示空态")
			}

			// 筛选无结果时保留不同文案并保持居中。
			app.Pre.Query = "不存在的方案"
			tt.Frame()
			if !tt.HasText(tr("presets.empty_filter")) || tt.HasText("北京办公") {
				t.Fatalf("筛选无结果文案或列表不正确：%v", tt.Texts())
			}
			assertPresetEmptyCentered(t, tt, tc.width, tc.height, true)

			// 清空筛选后恢复列表。
			app.Pre.Query = ""
			tt.Frame()
			if !tt.HasText("北京办公") || tt.HasText(tr("presets.empty_filter")) {
				t.Fatalf("清空筛选后列表未恢复：%v", tt.Texts())
			}
		})
	}
}
