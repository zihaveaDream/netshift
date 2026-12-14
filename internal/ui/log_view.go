package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"netshift/internal/store"
)

// logTailLines is how many lines of network_config.log the log window shows
// first, and how many 加载更早 brings in each time.
const logTailLines = 300

// logWholeMaxBytes is the largest log 复制完整日志 puts on the clipboard;
// it mirrors the store's own limit, which the button label explains.
const logWholeMaxBytes = 64 << 20

// loadMoreLog reads logTailLines more lines than the window shows now.
func (a *App) loadMoreLog() {
	tail, ok := a.store.LastLogTail()
	if !ok {
		a.reloadLog()
		return
	}
	more, err := a.store.ReadLogTail(tail.Lines + logTailLines)
	if err != nil {
		a.LogText = ""
		a.setStatus("✗ 读取日志失败：" + err.Error())
		return
	}
	a.LogText = more.Text
	switch {
	case more.Lines == tail.Lines:
		a.setStatus(fmt.Sprintf("已显示全部 %d 行，没有更早的记录", more.Lines))
	case more.BudgetHit && !tail.BudgetHit:
		a.setStatus(fmt.Sprintf("✓ 已加载最近 %d 行；读取预算已用尽，更早的内容需要再次加载", more.Lines))
	default:
		a.setStatus(fmt.Sprintf("✓ 已加载最近 %d 行", more.Lines))
	}
}

// copyShownLog copies the lines the window shows, and says how many.
func (a *App) copyShownLog(c *ui.Context) {
	if a.LogText == "" {
		a.setStatus("✗ 当前没有可复制的日志")
		return
	}
	n := strings.Count(a.LogText, "\n") + 1
	c.WriteClipboard(a.LogText)
	a.setStatus(fmt.Sprintf("✓ 已复制当前显示的 %d 行", n))
}

// copyWholeLog copies the whole log file, whatever the window shows.
func (a *App) copyWholeLog(c *ui.Context) {
	text, err := a.store.ReadWholeLog()
	if err != nil {
		a.setStatus("✗ 复制完整日志失败：" + err.Error())
		return
	}
	if text == "" {
		a.setStatus("✗ 日志文件不存在或为空")
		return
	}
	c.WriteClipboard(text)
	a.setStatus(fmt.Sprintf("✓ 已复制完整日志（%d 行）", strings.Count(text, "\n")+1))
}

// logRangeText says where the shown lines sit in the file, or why the read
// failed; "" when nothing is known about them.
func logRangeText(tail store.LogTail) string {
	switch {
	case tail.Err != "":
		return "读取日志失败：" + tail.Err
	case tail.Lines == 0:
		return ""
	case !tail.Truncated:
		return fmt.Sprintf("已显示全部 %d 行（第 1-%d 行）", tail.Lines, tail.Lines)
	case tail.TotalLines > 0:
		s := fmt.Sprintf("显示第 %d-%d 行，共 %d 行", tail.FirstLine, tail.FirstLine+tail.Lines-1, tail.TotalLines)
		return s + logRangeNotes(tail)
	default:
		s := fmt.Sprintf("显示最近 %d 行", tail.Lines)
		if tail.BudgetHit {
			s += "，读取预算已用尽，更早的内容未加载"
		} else {
			s += "，更早的未加载"
		}
		return s + logRangeNotes(tail)
	}
}

// logRangeNotes adds the cut lines to a range text.
func logRangeNotes(tail store.LogTail) string {
	if tail.LongLines == 0 {
		return ""
	}
	return fmt.Sprintf("，%d 行超长已截断", tail.LongLines)
}

// logFileText is the path line of the log window: the path, and the size
// and encoding once the file was read.
func logFileText(path string, tail store.LogTail, ok bool) string {
	s := "路径：" + path
	if !ok {
		return s
	}
	switch {
	case tail.Err != "" && tail.Bytes == 0:
		return s
	case tail.Bytes == 0:
		return s + "（文件不存在或为空）"
	default:
		return fmt.Sprintf("%s（%s，%s）", s, byteSizeText(tail.Bytes), tail.Encoding)
	}
}

// logWholeLabel is 复制完整日志's label, naming the size once it matters.
func logWholeLabel(tail store.LogTail, ok bool) string {
	if ok && tail.Bytes >= 1<<20 {
		return fmt.Sprintf("复制完整日志 (%s)", byteSizeText(tail.Bytes))
	}
	return "复制完整日志"
}

// logWholeAllowed reports whether 复制完整日志 can go through: the file
// exists and is not over the limit.
func logWholeAllowed(tail store.LogTail, ok bool) bool {
	return ok && tail.Bytes > 0 && tail.Bytes <= logWholeMaxBytes
}

// logWholeRefusal explains a disabled 复制完整日志.
func logWholeRefusal(tail store.LogTail, ok bool) string {
	if ok && tail.Bytes > logWholeMaxBytes {
		return fmt.Sprintf("日志文件有 %s，超过 %s 的复制上限，请直接打开该文件", byteSizeText(tail.Bytes), byteSizeText(logWholeMaxBytes))
	}
	return ""
}

// byteSizeText renders a size as MB, KB or bytes.
func byteSizeText(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d 字节", n)
	}
}
