package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestLogExportChangedTargetAndCancelButton(t *testing.T) {
	for _, mode := range []string{"changed", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			a := headlessApp(t)
			writeStructuredLog(t, a)
			target := filepath.Join(t.TempDir(), "out.log")
			if err := os.WriteFile(target, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			choose, hook := logChooseExportPath, logExportWriteHook
			defer func() { logChooseExportPath, logExportWriteHook = choose, hook }()
			logChooseExportPath = func(string) (string, error) { return target, nil }
			a.startLogExport()
			if !a.Log.ConfirmExport {
				t.Fatal("缺少覆盖确认")
			}
			tt := ui.NewTester(a.LogView, 740, 540)
			want := "original"
			logExportWriteHook = func(string) {
				if mode == "changed" {
					want = "unrelated replacement"
					if err := os.WriteFile(target, []byte(want), 0600); err != nil {
						t.Fatal(err)
					}
				} else {
					frame := ui.NewTester(a.LogView, 740, 540)
					if err := frame.Click("取消导出"); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := tt.Click("确认覆盖"); err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(target); err != nil || string(got) != want {
				t.Errorf("目标文件被覆盖: %q %v", got, err)
			}
			if a.Log.exporting || strings.Contains(a.statusText(), "✓ 已导出") || len(tempExportFiles(t, filepath.Dir(target))) != 0 {
				t.Errorf("导出状态错误: %s", a.statusText())
			}
		})
	}
}
