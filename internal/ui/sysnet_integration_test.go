package ui

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSysNetReadFailuresAreIsolated(t *testing.T) {
	a := headlessApp(t)
	missing := filepath.Join(t.TempDir(), "hosts")
	useHostsBoundaries(t, missing)
	f := &proxyUIFake{account: proxyUITestAccount(), wininetErr: errors.New("模拟读取失败")}
	a.SysNet.ProxyService = f.service()
	a.loadSysNet()
	if a.SysNet.HostsErr == "" || a.SysNet.ProxyErr == "" {
		t.Fatal("读取失败没有独立显示")
	}
	a.SysNet.NewHostIP = "192.0.2.5"
	a.SysNet.NewHostDomain = "fixture.test"
	a.addHostEntry()
	if a.SysNet.Hosts != nil || a.SysNet.NewHostIP == "" {
		t.Error("未成功载入原文件时创建了没有基线的草稿")
	}
	tt := ui.NewTester(a.SysNetView, 900, 850)
	if err := tt.Click("刷新读取"); err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(a.statusText(), "✓") || !strings.Contains(a.statusText(), "模拟读取失败") {
		t.Fatalf("刷新失败却显示成功：%s", a.statusText())
	}
	if len(f.writesMach)+len(f.writesUser) > 0 {
		t.Fatal("读取失败后发生了写入")
	}
}
