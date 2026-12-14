package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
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

var (
	errLogExportEmptyFilter  = errors.New("筛选结果为空")
	errLogExportCanceled     = errors.New("日志导出已取消")
	errLogExportTargetSource = errors.New("导出路径不能是源日志文件本身")
	errLogExportTargetDir    = errors.New("导出路径是一个文件夹")
	errLogExportTargetExists = errors.New("目标文件已存在")
)

// logExportWriteHook, when set by a test, runs after the exclusive temporary
// file was created and before the stream starts, so a test can observe the
// in-flight temp or trigger cancellation deterministically.
var logExportWriteHook func(tmpPath string)

// logExportDoc is the frozen export request: the date/adapter/operation
// filter captured when the user started the export, the generation token and
// the cancellation context. The file content is streamed into an exclusive
// temporary file at write time, never held whole in memory.
type logExportDoc struct {
	Filter store.LogFilter
	target os.FileInfo
	Token  uint64
	At     time.Time
	ctx    context.Context
	cancel context.CancelFunc
}

func (d *logExportDoc) stop() {
	if d != nil && d.cancel != nil {
		d.cancel()
	}
}

func (a *App) logExportAsync() bool {
	return a.main != nil || a.Log.asyncForTests
}

func (a *App) deliverLogExportResult(fn func()) {
	if a.logExportAsync() {
		a.postLogResult(fn)
		return
	}
	fn()
}

// sameLogFilePath reports whether target names the source log itself, by
// cleaned absolute path (case-insensitive on Windows) or by file identity.
func sameLogFilePath(source, target string) bool {
	as, err1 := filepath.Abs(filepath.Clean(source))
	at, err2 := filepath.Abs(filepath.Clean(target))
	if err1 == nil {
		source = as
	}
	if err2 == nil {
		target = at
	}
	if source == target || (runtime.GOOS == "windows" && strings.EqualFold(source, target)) {
		return true
	}
	si, err1 := os.Stat(source)
	ti, err2 := os.Stat(target)
	return err1 == nil && err2 == nil && os.SameFile(si, ti)
}

// cancelPendingLogExport cancels and clears the export waiting for overwrite
// confirmation, invalidating any late result of that generation.
func (a *App) cancelPendingLogExport() {
	a.Log.exportDoc.stop()
	a.Log.exportDoc = nil
	a.Log.PendingExport = ""
	a.Log.ConfirmExport = false
	a.Log.exporting = false
	a.Log.exportGen++
}

// startLogExport exports the complete log file, not only the lines loaded in
// the tail viewer. Source validation, the path dialog and the streaming write
// run off the UI thread when a window exists; the filter scope is frozen at
// this moment, and an existing target asks for overwrite confirmation first.
func (a *App) startLogExport() {
	if a.isClosed() || a.Log.exporting || a.Log.ConfirmExport {
		return
	}
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能导出日志")
		return
	}
	a.Log.exporting = true
	a.Log.exportGen++
	gen := a.Log.exportGen
	now := logExportNow()
	ctx, cancel := context.WithCancel(context.Background())
	doc := &logExportDoc{Filter: a.currentLogFilter(), Token: gen, At: now, ctx: ctx, cancel: cancel}
	defaultName := "network_config_" + now.Format("20060102-150405") + ".log"
	sourcePath := a.store.LogPath()

	finish := func(path string, chooseErr, readErr error, empty bool) {
		if a.isClosed() || doc.Token != a.Log.exportGen {
			doc.stop()
			return
		}
		a.Log.exporting = false
		if readErr != nil {
			doc.stop()
			if empty || errors.Is(readErr, store.ErrLogEmpty) {
				a.setStatus("✗ 日志文件不存在或为空")
			} else {
				a.setStatus("✗ 导出完整日志失败：" + readErr.Error())
			}
			return
		}
		if chooseErr != nil {
			doc.stop()
			a.setStatus("✗ 选择导出文件失败，未写入任何文件：" + chooseErr.Error())
			return
		}
		path = strings.TrimSpace(path)
		if path == "" {
			doc.stop()
			a.setStatus("已取消导出，未写入任何文件")
			return
		}
		if filepath.Ext(path) == "" {
			path += ".log"
		}
		if sameLogFilePath(sourcePath, path) {
			doc.stop()
			a.setStatus("✗ 导出路径不能是源日志文件本身，未写入任何文件：" + path)
			return
		}
		if st, err := os.Stat(path); err == nil && st.IsDir() {
			doc.stop()
			a.setStatus("✗ 导出路径是一个文件夹，未写入任何文件：" + path)
			return
		} else if err == nil {
			doc.target = st
			a.Log.PendingExport = path
			a.Log.exportDoc = doc
			a.Log.ConfirmExport = true
			a.setStatus("已选择覆盖导出文件：" + path + "，确认后才会写入")
			return
		} else if !os.IsNotExist(err) {
			doc.stop()
			a.setStatus("✗ 导出失败，未能确认目标文件状态：" + err.Error())
			return
		}
		a.writeLogExport(path, doc, false)
	}

	work := func() {
		if a.isClosed() {
			doc.stop()
			return
		}
		st, err := os.Stat(sourcePath)
		if err != nil {
			rerr := err
			empty := false
			if os.IsNotExist(err) {
				rerr = store.ErrLogEmpty
				empty = true
			}
			a.deliverLogExportResult(func() { finish("", nil, rerr, empty) })
			return
		}
		if st.IsDir() {
			a.deliverLogExportResult(func() {
				finish("", nil, fmt.Errorf("%s 是一个目录，不是日志文件", sourcePath), false)
			})
			return
		}
		if st.Size() == 0 {
			a.deliverLogExportResult(func() { finish("", nil, store.ErrLogEmpty, true) })
			return
		}
		path, chooseErr := logChooseExportPath(defaultName)
		if a.isClosed() {
			doc.stop()
			return
		}
		a.deliverLogExportResult(func() { finish(path, chooseErr, nil, false) })
	}

	if !a.logExportAsync() {
		work()
		return
	}
	a.Log.wg.Add(1)
	go func() {
		defer a.Log.wg.Done()
		work()
	}()
}

// writeLogExport streams the frozen export to path. The stream runs off the
// UI thread when a window is present; only after a complete temporary file
// was written, verified and accepted is it published to path. An existing
// target is only replaced when overwrite was confirmed; failures, cancellation
// and stale generations always clean up the exclusive temporary file.
func (a *App) writeLogExport(path string, doc *logExportDoc, overwrite bool) {
	if doc == nil {
		return
	}
	if a.isClosed() || doc.Token != a.Log.exportGen {
		doc.stop()
		return
	}
	a.Log.exporting = true
	a.Log.exportDoc = doc
	apply := func(res store.LogExportResult, err error) {
		doc.stop()
		if a.isClosed() || doc.Token != a.Log.exportGen {
			return
		}
		a.Log.exporting = false
		a.Log.exportDoc = nil
		if err != nil {
			switch {
			case errors.Is(err, errLogExportEmptyFilter):
				a.setStatus("✗ 筛选结果为空，没有可导出的日志")
			case errors.Is(err, store.ErrLogEmpty):
				a.setStatus("✗ 日志文件不存在或为空")
			case errors.Is(err, errLogExportTargetSource):
				a.setStatus("✗ 导出路径不能是源日志文件本身，未改动目标文件：" + path)
			case errors.Is(err, errLogExportTargetDir):
				a.setStatus("✗ 导出路径是一个文件夹，未改动目标文件：" + path)
			case errors.Is(err, errLogExportTargetExists):
				a.setStatus("✗ 导出失败，未覆盖已存在的目标文件：" + path)
			case errors.Is(err, context.Canceled), errors.Is(err, errLogExportCanceled):
				a.setStatus("已取消导出，未改动目标文件")
			default:
				a.setStatus("✗ 导出失败，未改动目标文件：" + err.Error())
			}
			return
		}
		if res.Filtered {
			a.setStatus(fmt.Sprintf("✓ 已导出完整日志的筛选结果 %d 条（共 %d 条，%d 行）到 %s", res.Matched, res.Total, res.Lines, path))
		} else {
			a.setStatus(fmt.Sprintf("✓ 已导出完整日志（%d 行）到 %s", res.Lines, path))
		}
	}
	if !a.logExportAsync() {
		res, err := a.performLogExport(path, doc, overwrite)
		apply(res, err)
		return
	}
	a.Log.wg.Add(1)
	go func() {
		defer a.Log.wg.Done()
		res, err := a.performLogExport(path, doc, overwrite)
		if a.isClosed() {
			doc.stop()
		}
		a.postLogResult(func() { apply(res, err) })
	}()
}

// performLogExport does the file work: exclusive temp creation, bounded
// streaming through store.ExportLog, target/source protection and the atomic
// publish step. It raises the original target only after everything succeeded.
func (a *App) performLogExport(path string, doc *logExportDoc, overwrite bool) (store.LogExportResult, error) {
	var res store.LogExportResult
	sourcePath := a.store.LogPath()
	if sameLogFilePath(sourcePath, path) {
		return res, errLogExportTargetSource
	}
	st, err := os.Stat(path)
	if err == nil && st.IsDir() {
		return res, errLogExportTargetDir
	}
	if err == nil && !overwrite {
		return res, errLogExportTargetExists
	}
	if err != nil && !os.IsNotExist(err) {
		return res, err
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".netshift-log-export-*.tmp")
	if err != nil {
		return res, err
	}
	tmpName := tmp.Name()
	closed, committed := false, false
	defer func() {
		if !closed {
			_ = tmp.Close()
		}
		if !committed {
			_ = os.Remove(tmpName)
		}
	}()
	if hook := logExportWriteHook; hook != nil {
		hook(tmpName)
	}
	ctx := doc.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	opts := store.LogExportOptions{Progress: func(int64) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if a.isClosed() {
			return errLogExportCanceled
		}
		return nil
	}}
	res, err = a.store.ExportLog(tmp, doc.Filter, opts)
	if cerr := tmp.Close(); cerr != nil && err == nil {
		err = cerr
	}
	closed = true
	if err != nil {
		return res, err
	}
	if res.Filtered && res.Matched == 0 {
		return res, errLogExportEmptyFilter
	}
	if !res.Filtered && res.Lines == 0 {
		return res, store.ErrLogEmpty
	}
	// Re-check just before publishing: the target must not have become the
	// source log (path or same file), and a confirmed overwrite must not hit
	// a directory that appeared meanwhile.
	if sameLogFilePath(sourcePath, path) {
		return res, errLogExportTargetSource
	}
	current, statErr := os.Stat(path)
	if statErr == nil && current.IsDir() {
		return res, errLogExportTargetDir
	} else if statErr != nil && !os.IsNotExist(statErr) {
		return res, statErr
	}
	if overwrite && (current == nil || doc.target == nil || !os.SameFile(doc.target, current) ||
		doc.target.Size() != current.Size() || !doc.target.ModTime().Equal(current.ModTime())) {
		return res, errors.New("确认后目标文件已变化，请重新选择并确认")
	}
	info, err := os.Stat(tmpName)
	if err != nil {
		return res, err
	}
	if info.Size() != res.ExportedBytes {
		return res, errors.New("导出文件大小与写入结果不一致")
	}
	if err := opts.Progress(res.SourceBytes); err != nil {
		return res, err
	}
	if overwrite {
		if err := os.Rename(tmpName, path); err != nil {
			return res, err
		}
		committed = true
		return res, nil
	}
	if err := store.PublishNewFile(tmpName, path); err != nil {
		return res, err
	}
	committed = true
	return res, nil
}
