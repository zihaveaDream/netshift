package ui

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"netshift/internal/model"
	"netshift/internal/store"
)

func TestTransferRejectsChangesAfterPreview(t *testing.T) {
	for _, kind := range []string{"source", "path", "deleted", "comment", "corrupt"} {
		t.Run(kind, func(t *testing.T) {
			a := headlessApp(t)
			a.profiles = []model.Profile{transferProfile("old", "192.0.2.2", "255.255.255.0", "192.0.2.1", "office")}
			if err := a.store.Save(a.profiles); err != nil {
				t.Fatal(err)
			}
			dst := filepath.Join(a.store.Dir, store.ProfileFile)
			src := filepath.Join(t.TempDir(), "backup.json")
			data, _, err := a.store.BuildBackup(store.BackupExportOptions{Profiles: []model.Profile{transferProfile("new", "192.0.2.3", "255.255.255.0", "192.0.2.1", "office")}})
			if err != nil {
				t.Fatal(err)
			}
			write := func(path string, data []byte) {
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			write(src, data)
			a.Transfer.ImportPath = src
			if kind == "corrupt" {
				write(dst, []byte("bad=1\r\n"))
				if a.transferPreviewImport() {
					t.Fatal("损坏库不应生成可提交的预览")
				}
			} else {
				if !a.transferPreviewImport() {
					t.Fatal(a.Transfer.ImportErr)
				}
				switch kind {
				case "source":
					write(src, []byte("{}"))
				case "path":
					a.Transfer.ImportPath = src + ".other"
				case "deleted":
					if err := os.Remove(dst); err != nil {
						t.Fatal(err)
					}
				case "comment":
					write(dst, append(mustRead(t, dst), []byte("\r\n; external change")...))
				}
				before, _ := os.ReadFile(dst)
				if a.transferConfirmImport() {
					t.Fatal("来源或目标变化后仍允许提交")
				}
				after, _ := os.ReadFile(dst)
				if !bytes.Equal(before, after) || len(a.profiles) != 1 {
					t.Fatal("拒绝导入时修改了原文件或内存")
				}
			}
			if list, _ := filepath.Glob(dst + ".bak*"); len(list) > 0 {
				t.Fatalf("仅预览或过期请求产生了备份 %v", list)
			}
		})
	}
}
