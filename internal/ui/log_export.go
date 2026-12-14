package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"netshift/internal/store"
)

// logChooseExportPath asks the user where to write the complete log export.
// It is a variable so tests can stand in a path without a native dialog.
var logChooseExportPath = func(defaultName string) (string, error) {
	return mygo.Dialog.Save(mygo.SaveDialogOptions{
		Title:       "导出完整日志",
		DefaultPath: defaultName,
		Filters:     []mygo.FileFilter{{Name: "日志文件", Extensions: []string{"log", "txt"}}},
	})
}

// logExportDoc is the frozen export: the complete log text (filtered by the
// current date/adapter/operation filters when active) and what produced it.
type logExportDoc struct {
	Text     string
	Filter   store.LogFilter
	Filtered bool
	Matched  int
	Total    int
	At       time.Time
}

// startLogExport exports the complete log file, not only the lines loaded in
// the tail viewer. File reading, filtering and the path dialog run off the UI
// thread when a window exists; writing happens only after a path is chosen,
// and an existing file asks for overwrite confirmation first.
func (a *App) startLogExport() {
	if a.isClosed() || a.Log.exporting || a.Log.ConfirmExport {
		return
	}
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能导出日志")
		return
	}
	a.Log.exporting = true
	filter := a.currentLogFilter()
	now := logExportNow()
	defaultName := "network_config_" + now.Format("20060102-150405") + ".log"
	finish := func(doc *logExportDoc, path string, chooseErr, readErr error) {
		a.Log.exporting = false
		if readErr != nil {
			a.setStatus("✗ 导出完整日志失败：" + readErr.Error())
			return
		}
		if doc == nil {
			a.setStatus("✗ 日志文件不存在或为空")
			return
		}
		if chooseErr != nil {
			a.setStatus("✗ 选择导出文件失败，未写入任何文件：" + chooseErr.Error())
			return
		}
		path = strings.TrimSpace(path)
		if path == "" {
			a.setStatus("已取消导出，未写入任何文件")
			return
		}
		if filepath.Ext(path) == "" {
			path += ".log"
		}
		if st, err := os.Stat(path); err == nil && !st.IsDir() {
			a.Log.PendingExport = path
			a.Log.exportDoc = doc
			a.Log.ConfirmExport = true
			a.setStatus("已选择覆盖导出文件：" + path + "，确认后才会写入")
			return
		} else if err == nil && st.IsDir() {
			a.setStatus("✗ 导出路径是一个文件夹，未写入任何文件：" + path)
			return
		} else if !os.IsNotExist(err) {
			a.setStatus("✗ 导出失败，未能确认目标文件状态：" + err.Error())
			return
		}
		a.writeLogExport(path, doc, false)
	}
	work := func() {
		text, err := a.store.ReadWholeLog()
		if err != nil {
			if a.main == nil {
				finish(nil, "", nil, err)
			} else {
				a.post(func() { finish(nil, "", nil, err) })
			}
			return
		}
		if text == "" {
			if a.main == nil {
				finish(nil, "", nil, nil)
			} else {
				a.post(func() { finish(nil, "", nil, nil) })
			}
			return
		}
		doc := &logExportDoc{Text: text, Filter: filter, At: now}
		if filter.Active() {
			out, matched, total := store.FilterLogText(text, filter)
			doc.Text, doc.Filtered, doc.Matched, doc.Total = out, true, matched, total
			if matched == 0 {
				if a.main == nil {
					finish(nil, "", nil, nil)
				} else {
					a.post(func() {
						a.Log.exporting = false
						a.setStatus("✗ 筛选结果为空，没有可导出的日志")
					})
				}
				return
			}
		}
		path, chooseErr := logChooseExportPath(defaultName)
		if a.main == nil {
			finish(doc, path, chooseErr, nil)
		} else {
			a.post(func() { finish(doc, path, chooseErr, nil) })
		}
	}
	if a.main == nil {
		work()
		return
	}
	go work()
}

// writeLogExport writes the frozen text as UTF-8 with a BOM atomically: a
// temporary file next to the target is written and renamed, so a failed write
// leaves an existing file whole.
func (a *App) writeLogExport(path string, doc *logExportDoc, overwrite bool) {
	if a.isClosed() || doc == nil {
		return
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".netshift-log-export-*.tmp")
	if err != nil {
		a.setStatus("✗ 导出失败，未改动目标文件：" + err.Error())
		return
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := tmp.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
		_ = tmp.Close()
		cleanup()
		a.setStatus("✗ 导出失败，未改动目标文件：" + err.Error())
		return
	}
	if _, err := tmp.WriteString(doc.Text); err != nil {
		_ = tmp.Close()
		cleanup()
		a.setStatus("✗ 导出失败，未改动目标文件：" + err.Error())
		return
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		a.setStatus("✗ 导出失败，未改动目标文件：" + err.Error())
		return
	}
	if overwrite {
		err = os.Rename(tmpName, path)
	} else {
		err = store.PublishNewFile(tmpName, path)
	}
	if err != nil {
		cleanup()
		a.setStatus("✗ 导出失败，未改动目标文件：" + err.Error())
		return
	}
	lines := 0
	if doc.Text != "" {
		lines = strings.Count(doc.Text, "\n") + 1
	}
	if doc.Filtered {
		a.setStatus(fmt.Sprintf("✓ 已导出完整日志的筛选结果 %d 条（共 %d 条，%d 行）到 %s", doc.Matched, doc.Total, lines, path))
	} else {
		a.setStatus(fmt.Sprintf("✓ 已导出完整日志（%d 行）到 %s", lines, path))
	}
}
