package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// mygo v0.7.4 的纵向滚动条轨道位于滚动区右侧末端 12 DIP
// （ui/paint.go 的 scrollBars：默认 6 DIP 滑块加 6 DIP 留白），
// 内容控件的右边缘必须留在轨道左侧。
const presetScrollbarTrackWidth = float32(12)

func presetScrollBy(tt *ui.Tester, scroll ui.Rect, dy float32) {
	tt.Scroll(scroll.X+scroll.W/2, centerY(scroll), 0, dy)
	tt.Frame()
}

// presetRevealControl 滚动编辑区直到目标控件进入可见区域，返回其矩形。
func presetRevealControl(t *testing.T, tt *ui.Tester, scroll ui.Rect, label string) ui.Rect {
	t.Helper()
	for range 24 {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("未找到控件 %q，当前文本：%v", label, tt.Texts())
		}
		if r.W > 0 && r.H > 0 && r.Y >= scroll.Y-0.5 && r.Y+r.H <= scroll.Y+scroll.H+0.5 {
			return r
		}
		if r.Y+r.H <= scroll.Y+0.5 {
			presetScrollBy(tt, scroll, -120)
		} else {
			presetScrollBy(tt, scroll, 120)
		}
	}
	r, ok := tt.Find(label)
	t.Fatalf("滚动后仍无法完整显示控件 %q：%+v，ok=%v，滚动区 %+v", label, r, ok, scroll)
	return ui.Rect{}
}

// presetAssertInsideScrollTrack 检查控件水平方向不越过滚动区左边缘，
// 且右边缘不进入右侧末端 12 DIP 的纵向滚动条轨道。
func presetAssertInsideScrollTrack(t *testing.T, tt *ui.Tester, scroll ui.Rect, label string, r ui.Rect) {
	t.Helper()
	if r.W <= 0 || r.H <= 0 {
		t.Fatalf("%q 未完整显示：%+v，滚动区 %+v，当前文本：%v", label, r, scroll, tt.Texts())
	}
	if r.X < scroll.X-0.5 {
		t.Errorf("%q 左边缘 %.1f 超出滚动区左边缘 %.1f：%+v", label, r.X, scroll.X, r)
	}
	limit := scroll.X + scroll.W - presetScrollbarTrackWidth
	if r.X+r.W > limit+0.5 {
		t.Errorf("%q 右边缘 %.1f 进入滚动条预留轨道（上限 %.1f，滚动区 %+v）：%+v", label, r.X+r.W, limit, scroll, r)
	}
}

// TestPresetEditorScrollKeepsControlsOffScrollbar 验证 1020x620 与 780x580 下，
// 普通与展开高级列表时“继承同地点配置”和高级列表“添加”按钮都停在滚动条
// 轨道左侧，并且真实滚动能够到达下方“保存备注标签”，位置确实发生移动。
func TestPresetEditorScrollKeepsControlsOffScrollbar(t *testing.T) {
	sizes := []struct {
		name   string
		width  int
		height int
	}{
		{"1020x620", 1020, 620},
		{"780x580", 780, 580},
	}
	for _, sz := range sizes {
		for _, expanded := range []bool{false, true} {
			mode := "普通"
			if expanded {
				mode = "展开高级"
			}
			t.Run(sz.name+"/"+mode, func(t *testing.T) {
				app := newNetworkTabsApp(t)
				app.openPresets()
				tt := ui.NewTester(app.MainView, sz.width, sz.height)
				tt.Frame()

				if expanded {
					if err := tt.Click(app.presetListsToggleLabel()); err != nil {
						t.Fatalf("点按展开高级列表：%v", err)
					}
					tt.Frame()
					if !app.Pre.ListsOpen {
						t.Fatal("点按后高级列表未展开")
					}
				}

				scroll := bounds(t, tt, "方案编辑滚动区")
				if scroll.W <= 0 || scroll.H <= 0 {
					t.Fatalf("方案编辑滚动区为空：%+v", scroll)
				}

				// 普通模式首屏检查“继承同地点配置”；展开后该按钮在列表下方，先滚动显示。
				inheritLabel := tr("presets.inherit")
				inherit := presetRevealControl(t, tt, scroll, inheritLabel)
				presetAssertInsideScrollTrack(t, tt, scroll, inheritLabel, inherit)

				if expanded {
					addLabel := nsLabel("添加", "Add")
					add := presetRevealControl(t, tt, scroll, addLabel)
					presetAssertInsideScrollTrack(t, tt, scroll, addLabel, add)
				}

				// 回到顶部，再逐步向下滚动，确认“保存备注标签”能从下方滚入可见区。
				presetScrollBy(tt, scroll, -2*scroll.H)
				saveLabel := tr("presets.save_note")
				before := bounds(t, tt, saveLabel)
				after := presetRevealControl(t, tt, scroll, saveLabel)
				if after.Y >= before.Y-1 {
					t.Errorf("滚动位置没有实际移动：保存备注标签滚动前 %+v，滚动后 %+v", before, after)
				}
				presetAssertInsideScrollTrack(t, tt, scroll, saveLabel, after)
			})
		}
	}
}
