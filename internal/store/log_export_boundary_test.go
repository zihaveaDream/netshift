package store

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestExportLogSourceIdentity(t *testing.T) {
	s := New(t.TempDir())
	const original = "original log\n"
	writeRawLog(t, s, []byte(original))
	dst, err := os.OpenFile(s.LogPath(), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.ExportLog(dst, LogFilter{}, LogExportOptions{})
	if closeErr := dst.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	data, readErr := os.ReadFile(s.LogPath())
	if err == nil || readErr != nil || string(data) != original {
		t.Fatalf("源文件保护失败: export=%v read=%v content=%q", err, readErr, data)
	}
}

func TestExportLogFrozenSize(t *testing.T) {
	s := New(t.TempDir())
	writeRawLog(t, s, []byte("before\n"))
	dst, err := os.CreateTemp(t.TempDir(), "export-*")
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	added := false
	r, err := s.ExportLog(dst, LogFilter{}, LogExportOptions{Progress: func(n int64) error {
		if n > 0 && !added {
			added = true
			f, err := os.OpenFile(s.LogPath(), os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = f.WriteString("after\n")
			return err
		}
		return nil
	}})
	if err != nil || !added || r.SourceBytes != 7 || r.Lines != 1 {
		t.Fatalf("导出范围改变: %+v %v", r, err)
	}
}

func TestExportLogFilterMatchesViewer(t *testing.T) {
	s := New(t.TempDir())
	for _, text := range []string{
		"网卡：甲\n" + strings.Repeat("备注\n", 300) + "操作：应用\n" + logRuleLine,
		logRuleLine + "\n网卡：乙\n" + logRuleLine + "\n网卡：甲\n操作：应用\n" + logRuleLine,
		"时间：昨天 网卡：甲 操作：应用",
	} {
		writeRawLog(t, s, []byte(text))
		filter := LogFilter{Adapter: "甲", Operation: "应用"}
		want, matched, total := FilterLogText(text, filter)
		res, got := runStoreExport(t, s, filter)
		if res.Matched != matched || res.Total != total || !bytes.Equal(got, []byte("\ufeff"+want)) {
			t.Errorf("筛选不一致: 文件 %d/%d，窗口 %d/%d", res.Matched, res.Total, matched, total)
		}
	}
}

func TestExportLogShortAndLongLines(t *testing.T) {
	s := New(t.TempDir())
	writeRawLog(t, s, []byte("A\r\n"))
	if _, data := runStoreExport(t, s, LogFilter{}); string(data) != "\ufeffA" {
		t.Errorf("短日志: %q", data)
	}
	old := logExportMaxLineBytes
	defer func() { logExportMaxLineBytes = old }()
	logExportMaxLineBytes = 10
	writeRawLog(t, s, []byte("12345678901\n"))
	if _, _, err := exportToFile(s, LogFilter{}); err == nil {
		t.Error("换行符与超限行在同一块时漏报")
	}
}
