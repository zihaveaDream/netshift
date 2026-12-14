package store

import "strings"

// LogFilter narrows the operation log by date, adapter and operation. An
// empty field matches everything; each non-empty field matches case
// insensitively by substring.
type LogFilter struct {
	Date      string
	Adapter   string
	Operation string
}

// Active reports whether any filter field is set.
func (f LogFilter) Active() bool {
	return strings.TrimSpace(f.Date) != "" || strings.TrimSpace(f.Adapter) != "" || strings.TrimSpace(f.Operation) != ""
}

type logRecord struct {
	text      string
	date      string
	adapter   string
	operation string
}

const logRuleLine = "==============================="

// splitLogRecords separates a decoded log into entries. A structured entry
// starts and ends with a rule line; unstructured lines (legacy or test logs)
// are kept as entries of their own, and a partial entry at the top of a tail
// stays one record rather than being dropped.
func splitLogRecords(text string) []logRecord {
	text = strings.TrimRight(text, "\n")
	if text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	isRule := func(s string) bool { return strings.TrimSpace(s) == logRuleLine }
	var out []logRecord
	for i := 0; i < len(lines); {
		if isRule(lines[i]) {
			// A rule followed by another rule (or the end) is the closing rule
			// of an entry above the tail, or an empty entry: nothing to keep.
			if i+1 >= len(lines) || isRule(lines[i+1]) {
				i++
				continue
			}
			j := i + 1
			for j < len(lines) && !isRule(lines[j]) {
				j++
			}
			if j < len(lines) {
				out = append(out, parseLogRecord(lines[i:j+1]))
				i = j + 1
			} else {
				out = append(out, parseLogRecord(lines[i:]))
				i = len(lines)
			}
			continue
		}
		j := i
		for j < len(lines) && !isRule(lines[j]) {
			j++
		}
		if j < len(lines) && (j+1 >= len(lines) || isRule(lines[j+1])) {
			// Non-rule lines closed by a rule: a partial entry at the top of
			// a tail; keep it whole so its fields can still be matched.
			out = append(out, parseLogRecord(lines[i:j+1]))
			i = j + 1
			continue
		}
		// Plain unstructured lines (legacy/test logs): one record per line.
		for k := i; k < j; k++ {
			out = append(out, parseLogRecord([]string{lines[k]}))
		}
		i = j
	}
	return out
}

func parseLogRecord(lines []string) logRecord {
	rec := logRecord{text: strings.Join(lines, "\n")}
	field := func(line, label string) string {
		i := strings.Index(line, label)
		if i < 0 {
			return ""
		}
		return strings.TrimSpace(line[i+len(label):])
	}
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		switch {
		case strings.Contains(line, "时间："):
			if rec.date == "" {
				rec.date = field(line, "时间：")
			}
		case strings.Contains(line, "网卡："):
			if rec.adapter == "" {
				rec.adapter = field(line, "网卡：")
			}
		case strings.Contains(line, "操作："):
			if rec.operation == "" {
				rec.operation = field(line, "操作：")
			}
		}
	}
	if rec.operation == "" {
		switch {
		case strings.Contains(rec.text, "目标网段：") || strings.Contains(rec.text, "下一跳网关："):
			rec.operation = "内网分流路由"
		case strings.Contains(rec.text, "项目地点：") || strings.Contains(rec.text, "IP地址：") || strings.Contains(rec.text, "获取方式："):
			rec.operation = "应用配置"
		}
	}
	return rec
}

// FilterLogText returns the records matching f joined as text, plus how many
// matched and how many records there were. With no active filter the text is
// returned unchanged.
func FilterLogText(text string, f LogFilter) (out string, matched, total int) {
	records := splitLogRecords(text)
	total = len(records)
	if !f.Active() {
		return text, total, total
	}
	date := strings.ToLower(strings.TrimSpace(f.Date))
	adapter := strings.ToLower(strings.TrimSpace(f.Adapter))
	op := strings.ToLower(strings.TrimSpace(f.Operation))
	kept := make([]string, 0, len(records))
	for _, rec := range records {
		if date != "" && !strings.Contains(strings.ToLower(rec.date), date) {
			continue
		}
		if adapter != "" && !strings.Contains(strings.ToLower(rec.adapter), adapter) {
			continue
		}
		if op != "" && !strings.Contains(strings.ToLower(rec.operation), op) {
			continue
		}
		kept = append(kept, rec.text)
	}
	matched = len(kept)
	if matched == 0 {
		return "", 0, total
	}
	return strings.Join(kept, "\n"), matched, total
}
