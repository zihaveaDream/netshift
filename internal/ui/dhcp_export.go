package ui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"netshift/internal/model"
	"netshift/internal/store"
)

// dhcpChooseExportPath asks the user where to write the exported records.
// It is a variable so tests stand in a path without a native dialog; the
// real one opens the system save dialog and returns "" when cancelled.
// Batch export only ever writes after this returned a chosen path.
var dhcpChooseExportPath = func(defaultName string) (string, error) {
	return mygo.Dialog.Save(mygo.SaveDialogOptions{
		Title:       "导出 DHCP 历史记录",
		DefaultPath: defaultName,
		Filters:     []mygo.FileFilter{{Name: "JSON 文件", Extensions: []string{"json"}}},
	})
}

// dhcpExportFile is the exported document: the filtered records in their
// original order with their original fields, for backup or analysis.
type dhcpExportFile struct {
	Format     string                   `json:"format"`
	Schema     int                      `json:"schema"`
	ExportedAt time.Time                `json:"exported_at"`
	Count      int                      `json:"count"`
	Query      string                   `json:"query,omitempty"`
	Adapter    string                   `json:"adapter,omitempty"`
	Favorites  bool                     `json:"favorites_only,omitempty"`
	Entries    []model.DHCPHistoryEntry `json:"entries"`
}

// dhcpFilteredEntries returns the records passing the current filter, newest
// first: every matching record, not only the current page and not merged.
func (a *App) dhcpFilteredEntries() []model.DHCPHistoryEntry {
	indices := a.dhcpHistoryFilteredIndices()
	out := make([]model.DHCPHistoryEntry, 0, len(indices))
	for _, i := range indices {
		if i >= 0 && i < len(a.dhcpHistory.Entries) {
			entry := a.dhcpHistory.Entries[i]
			entry.DNS = slices.Clone(entry.DNS)
			out = append(out, entry)
		}
	}
	return out
}

// startDHCPExport starts 导出筛选: it snapshots the filtered records, asks
// for a local file (off the UI thread when there is a window, so the native
// dialog never blocks the frame), and only writes once the user chose a path.
// A path that already exists goes to the overwrite confirmation first.
func (a *App) startDHCPExport() {
	if a.isClosed() || a.DHCPHist.exporting || a.DHCPHist.ConfirmExport {
		return
	}
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能导出")
		return
	}
	entries := a.dhcpFilteredEntries()
	if len(entries) == 0 {
		a.setStatus("✗ 筛选结果为空，没有可导出的记录")
		return
	}
	doc := &dhcpExportFile{
		Format: "netshift-dhcp-history", Schema: model.DHCPHistorySchema,
		ExportedAt: time.Now(), Count: len(entries), Entries: entries,
		Query: strings.TrimSpace(a.DHCPHist.Query), Favorites: a.DHCPHist.FavoritesOnly,
	}
	if f := strings.TrimSpace(a.DHCPHist.AdapterFilter); f != "" && f != dhcpAdapterFilterAll {
		doc.Adapter = f
	}
	a.DHCPHist.exporting = true
	defaultName := "dhcp_history_" + doc.ExportedAt.Format("20060102-150405") + ".json"
	if a.main == nil {
		path, err := dhcpChooseExportPath(defaultName)
		a.finishDHCPExportChoice(path, err, doc)
		return
	}
	go func() {
		path, err := dhcpChooseExportPath(defaultName)
		a.post(func() { a.finishDHCPExportChoice(path, err, doc) })
	}()
}

// finishDHCPExportChoice handles the chosen path: cancel writes nothing, an
// existing file waits for 确认覆盖, a free path is written at once.
func (a *App) finishDHCPExportChoice(path string, err error, doc *dhcpExportFile) {
	a.DHCPHist.exporting = false
	if err != nil {
		a.setStatus("✗ 选择导出文件失败，未写入任何文件：" + err.Error())
		return
	}
	path = strings.TrimSpace(path)
	if path == "" {
		a.setStatus("已取消导出，未写入任何文件")
		return
	}
	if filepath.Ext(path) == "" {
		path += ".json"
	}
	if st, statErr := os.Stat(path); statErr == nil && !st.IsDir() {
		a.DHCPHist.PendingExport = path
		a.DHCPHist.exportSnapshot = doc
		a.DHCPHist.ConfirmExport = true
		a.setStatus("已选择覆盖导出文件：" + path + "，确认后才会写入")
		return
	} else if statErr == nil && st.IsDir() {
		a.setStatus("✗ 导出路径是一个文件夹，未写入任何文件：" + path)
		return
	} else if !os.IsNotExist(statErr) {
		a.setStatus("✗ 导出失败，未能确认目标文件状态：" + statErr.Error())
		return
	}
	a.writeDHCPExport(path, doc, false)
}

// writeDHCPExport writes the records to path as UTF-8 with a BOM (so an old
// Notepad shows the Chinese text), atomically: a temporary file next to the
// target is written and renamed over it, so a failed write leaves an existing
// file whole. It is only called with a path the user chose, after the
// overwrite confirmation when the file already existed.
func (a *App) writeDHCPExport(path string, doc *dhcpExportFile, overwrite bool) {
	if a.isClosed() || doc == nil {
		return
	}
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能导出")
		return
	}
	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(&doc); err != nil {
		a.setStatus("✗ 导出失败，未写入任何文件：" + err.Error())
		return
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".netshift-dhcp-export-*.tmp")
	if err != nil {
		a.setStatus("✗ 导出失败，未改动目标文件：" + err.Error())
		return
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := tmp.Write(buf.Bytes()); err != nil {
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
	a.setStatus(fmt.Sprintf("✓ 已导出 %d 条 DHCP 记录到 %s", doc.Count, path))
}
