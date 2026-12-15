package ui

import (
	"errors"
	"strings"
	"testing"

	"netshift/internal/store"
)

// 名称映射必须随 settings.json 持久化，重启后仍能按规范化地址恢复。
func TestQuickFillNamesPersistAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	s := store.New(dir)
	want := store.QuickFillPrefs{
		CustomMasks: []string{"255.255.252.0"},
		CustomDNS:   []string{"10.20.0.53,10.20.0.54"},
		RecentMasks: []string{"255.255.255.0"},
		MaskNames: map[string]string{
			"255.255.252.0": "机房网段",
			"255.255.255.0": "常用掩码",
		},
		DNSNames: map[string]string{
			"10.20.0.53,10.20.0.54": "办公内网",
		},
	}
	if err := s.SaveQuickFill(want); err != nil {
		t.Fatal(err)
	}
	got, err := store.New(dir).LoadQuickFill()
	if err != nil {
		t.Fatal(err)
	}
	if got.MaskNames["255.255.252.0"] != "机房网段" || got.MaskNames["255.255.255.0"] != "常用掩码" {
		t.Errorf("重启后掩码名称 = %+v", got.MaskNames)
	}
	if got.DNSNames["10.20.0.53,10.20.0.54"] != "办公内网" {
		t.Errorf("重启后 DNS 名称 = %+v", got.DNSNames)
	}
}

// 存储层规范化会修剪名称、统一地址键，并丢弃无效、超长或空名称。
func TestQuickFillNamesNormalizeAndBounds(t *testing.T) {
	prefs := store.QuickFillPrefs{
		CustomMasks: []string{"255.255.252.0"},
		MaskNames: map[string]string{
			"/22":             " 机房网段 ",
			"bad-key":         "无效键",
			"255.255.255.0":   "",
			"255.255.255.128": strings.Repeat("长", store.QuickFillMaxNameLen+1),
			"255.255.255.192": "可用名称",
		},
		DNSNames: map[string]string{
			"10.20.0.53, 10.20.0.54": " 办公内网 ",
			"999.1.1.1":              "无效地址",
		},
	}
	prefs.Normalize()
	if len(prefs.MaskNames) != 2 || prefs.MaskNames["255.255.252.0"] != "机房网段" ||
		prefs.MaskNames["255.255.255.192"] != "可用名称" {
		t.Errorf("规范化后的掩码名称 = %+v", prefs.MaskNames)
	}
	if prefs.DNSNames["10.20.0.53,10.20.0.54"] != "办公内网" || len(prefs.DNSNames) != 1 {
		t.Errorf("规范化后的 DNS 名称 = %+v", prefs.DNSNames)
	}
}

// 管理操作覆盖只改名、改地址后名称跟随、重名/超长校验、删除清理和保存失败保护。
func TestQuickFillNamesManageEditFollowDeleteAndFailure(t *testing.T) {
	app := quickFillTestApp(t)
	app.work.Quick.Loaded = true

	app.work.Quick.MaskInput = "/22"
	app.work.Quick.MaskNameInput = "机房网段"
	if !app.quickFillAddMask() {
		t.Fatalf("添加带名称掩码失败：%q", app.work.Quick.MaskErr)
	}
	if app.work.Quick.Prefs.MaskNames["255.255.252.0"] != "机房网段" {
		t.Fatalf("新增掩码名称未保存：%+v", app.work.Quick.Prefs.MaskNames)
	}

	// 只改显示名称，不改变地址。
	app.quickFillEditMask("255.255.252.0")
	app.work.Quick.MaskNameInput = "设备网段"
	if !app.quickFillAddMask() {
		t.Fatalf("只改名保存失败：%q", app.work.Quick.MaskErr)
	}
	if len(app.work.Quick.Prefs.CustomMasks) != 1 || app.work.Quick.Prefs.CustomMasks[0] != "255.255.252.0" ||
		app.work.Quick.Prefs.MaskNames["255.255.252.0"] != "设备网段" {
		t.Errorf("只改名后的状态：%+v", app.work.Quick.Prefs)
	}

	// 与内置名称重名的输入不写入内存或磁盘。
	app.work.Quick.MaskInput = "/26"
	app.work.Quick.MaskNameInput = "/24"
	if app.quickFillAddMask() {
		t.Fatal("重名掩码节点被接受")
	}
	if !strings.Contains(app.work.Quick.MaskErr, "已被使用") {
		t.Errorf("重名错误提示 = %q", app.work.Quick.MaskErr)
	}
	app.work.Quick.MaskNameInput = strings.Repeat("长", store.QuickFillMaxNameLen+1)
	if app.quickFillAddMask() || app.work.Quick.MaskErr == "" {
		t.Errorf("超长名称未拒绝：err=%q", app.work.Quick.MaskErr)
	}

	// DNS 改地址后名称跟随新地址，旧键被清理。
	app.work.Quick.DNSInput = "10.20.0.53, 10.20.0.54"
	app.work.Quick.DNSNameInput = "办公内网"
	if !app.quickFillAddDNS() {
		t.Fatalf("添加带名称 DNS 失败：%q", app.work.Quick.DNSErr)
	}
	app.quickFillEditDNS("10.20.0.53,10.20.0.54")
	app.work.Quick.DNSInput = "10.20.0.53, 10.20.0.55"
	if !app.quickFillAddDNS() {
		t.Fatalf("DNS 改地址失败：%q", app.work.Quick.DNSErr)
	}
	// 规范化键是含两个服务器的组。
	if app.work.Quick.Prefs.DNSNames["10.20.0.53,10.20.0.55"] != "办公内网" {
		t.Errorf("DNS 名称未跟随新地址：%+v", app.work.Quick.Prefs.DNSNames)
	}
	if _, stale := app.work.Quick.Prefs.DNSNames["10.20.0.53,10.20.0.54"]; stale {
		t.Errorf("旧 DNS 名称未清理：%+v", app.work.Quick.Prefs.DNSNames)
	}

	// 删除自定义掩码后名称一并清理。
	if !app.quickFillDeleteMask("255.255.252.0") {
		t.Fatal("删除自定义掩码失败")
	}
	if _, ok := app.work.Quick.Prefs.MaskNames["255.255.252.0"]; ok {
		t.Errorf("删除后掩码名称仍在内存：%+v", app.work.Quick.Prefs.MaskNames)
	}

	// 保存失败时内存中的列表和名称都不变。
	before := app.work.Quick.Prefs.Clone()
	app.work.Quick.Save = func(store.QuickFillPrefs) error { return errors.New("磁盘写入失败") }
	app.work.Quick.DNSInput = "9.9.9.9"
	app.work.Quick.DNSNameInput = "Quad9"
	if app.quickFillAddDNS() {
		t.Fatal("保存失败仍报告添加成功")
	}
	if len(app.work.Quick.Prefs.CustomDNS) != len(before.CustomDNS) ||
		app.work.Quick.Prefs.DNSNames["9.9.9.9"] != "" ||
		app.work.Quick.Prefs.DNSNames["10.20.0.53,10.20.0.55"] != before.DNSNames["10.20.0.53,10.20.0.55"] {
		t.Errorf("保存失败改动了内存：%+v", app.work.Quick.Prefs)
	}
}
