package ui

import (
	"go/scanner"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// 只约束程序内置文案。用户输入、真实进程名和文件路径按原样显示。
func TestFirewallUISeparators(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("读取界面源码清单失败：%v", err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		file := token.NewFileSet().AddFile(name, -1, len(src))
		var scan scanner.Scanner
		scan.Init(file, src, nil, 0)
		for {
			pos, tok, literal := scan.Scan()
			if tok == token.EOF {
				break
			}
			if tok != token.STRING && tok != token.CHAR {
				continue
			}
			text, err := strconv.Unquote(literal)
			if err != nil {
				t.Fatal(err)
			}
			if strings.ContainsRune(text, 0xB7) {
				t.Errorf("%s：界面文案包含禁止的中点分隔符", file.Position(pos))
			}
		}
	}
}
