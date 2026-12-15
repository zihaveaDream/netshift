package ui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"netshift/internal/sysnet"
)

func newHostsUIApp() *App {
	return &App{version: "test"}
}

func useHostsBoundaries(t *testing.T, path string) (*int, *error) {
	t.Helper()
	origDefault, origLoad, origFlush := hostsDefaultPath, hostsLoadFile, hostsFlushDNS
	calls := 0
	var flushErr error
	hostsDefaultPath = func() string { return path }
	hostsLoadFile = func(p string) (*sysnet.HostFile, error) {
		if strings.TrimSpace(p) == "" {
			p = path
		}
		return sysnet.LoadHosts(p)
	}
	hostsFlushDNS = func() (string, error) {
		calls++
		return "", flushErr
	}
	t.Cleanup(func() {
		hostsDefaultPath, hostsLoadFile, hostsFlushDNS = origDefault, origLoad, origFlush
	})
	return &calls, &flushErr
}

func writeHostsSample(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func hostsTemps(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".netshift-hosts-") {
			out = append(out, e.Name())
		}
	}
	return out
}

// TestHostsRefreshKeepsProxyDraftAndHostsDraft checks the Hosts-specific
// loader: the footer refresh reloads only Hosts and never touches the proxy
// draft; a dirty Hosts draft is preserved and an external change is reported
// instead of silently discarded; explicit discard reloads the disk state.
func TestHostsRefreshKeepsProxyDraftAndHostsDraft(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	writeHostsSample(t, path, "127.0.0.1 localhost # 本机\r\n10.0.0.5 api.local # 项目：社保\r\n")
	useHostsBoundaries(t, path)
	app := newHostsUIApp()
	app.SysNet.Proxy.Server = "127.0.0.1:7890"
	app.SysNet.Proxy.Override = "proxy-draft"
	app.SysNet.Proxy.Enabled = true
	app.SysNet.Tab = 1

	msg, ok := app.loadHostsOnly(false)
	if !ok || !strings.Contains(msg, "已重新读取") {
		t.Fatalf("initial load = %q, %v", msg, ok)
	}
	if len(app.SysNet.Hosts.Entries) != 2 {
		t.Fatalf("loaded entries = %+v", app.SysNet.Hosts.Entries)
	}
	if app.SysNet.Proxy.Server != "127.0.0.1:7890" || app.SysNet.Proxy.Override != "proxy-draft" || !app.SysNet.Proxy.Enabled {
		t.Errorf("hosts loader reset proxy draft: %+v", app.SysNet.Proxy)
	}

	// External change, clean Hosts draft: footer refresh reloads Hosts only.
	writeHostsSample(t, path, "127.0.0.1 localhost # 本机\r\n10.0.0.6 portal.local # 项目：内网\r\n")
	app.refreshHostsAction()
	if !strings.HasPrefix(app.statusText(), "✓") {
		t.Errorf("refresh status = %q", app.statusText())
	}
	if len(app.SysNet.Hosts.Entries) != 2 || app.SysNet.Hosts.Entries[1].Host != "portal.local" {
		t.Errorf("refresh did not reload external hosts: %+v", app.SysNet.Hosts.Entries)
	}
	if app.SysNet.Proxy.Server != "127.0.0.1:7890" || app.SysNet.Proxy.Override != "proxy-draft" {
		t.Errorf("refresh reset proxy draft: %+v", app.SysNet.Proxy)
	}

	// Dirty Hosts draft + external change: refresh preserves the draft and
	// reports the external modification; disk is not overwritten.
	if err := app.SysNet.Hosts.Add("10.0.0.9", "draft.local", "项目：草稿"); err != nil {
		t.Fatal(err)
	}
	external3 := "10.9.9.9 external.local # 外部三\r\n"
	writeHostsSample(t, path, external3)
	app.refreshHostsAction()
	if !strings.HasPrefix(app.statusText(), "⚠") {
		t.Errorf("dirty refresh status = %q", app.statusText())
	}
	if len(app.SysNet.Hosts.Entries) != 3 || app.SysNet.Hosts.Entries[2].Host != "draft.local" {
		t.Errorf("refresh lost dirty draft: %+v", app.SysNet.Hosts.Entries)
	}
	if !app.SysNet.HostsExternal || !strings.Contains(app.SysNet.HostsErr, "外部修改") {
		t.Errorf("external change not reported: external=%v err=%q", app.SysNet.HostsExternal, app.SysNet.HostsErr)
	}
	if got, _ := os.ReadFile(path); string(got) != external3 {
		t.Errorf("refresh changed disk hosts: %q", got)
	}
	// A failed load while draft is dirty also keeps the draft.
	origLoad := hostsLoadFile
	hostsLoadFile = func(string) (*sysnet.HostFile, error) { return nil, errors.New("模拟读取失败") }
	app.refreshHostsAction()
	hostsLoadFile = origLoad
	if len(app.SysNet.Hosts.Entries) != 3 || app.SysNet.Hosts.Entries[2].Host != "draft.local" {
		t.Errorf("read failure lost draft: %+v", app.SysNet.Hosts.Entries)
	}
	if !strings.Contains(app.SysNet.HostsErr, "模拟读取失败") {
		t.Errorf("read failure not reported: %q", app.SysNet.HostsErr)
	}
	// Explicit discard reloads the disk state.
	app.discardHostsDraftAndReload()
	if !strings.HasPrefix(app.statusText(), "✓") || !strings.Contains(app.statusText(), "放弃草稿") {
		t.Errorf("discard status = %q", app.statusText())
	}
	if len(app.SysNet.Hosts.Entries) != 1 || app.SysNet.Hosts.Entries[0].Host != "external.local" || app.SysNet.Hosts.Dirty() {
		t.Errorf("discard did not reload disk: %+v", app.SysNet.Hosts.Entries)
	}
	if app.SysNet.Proxy.Server != "127.0.0.1:7890" || app.SysNet.Proxy.Override != "proxy-draft" {
		t.Errorf("discard reset proxy draft: %+v", app.SysNet.Proxy)
	}

	// The footer button uses that loader: write externally, click 重新读取,
	// proxy draft stays untouched and Hosts reloads.
	writeHostsSample(t, path, "127.0.0.1 localhost # 本机\r\n10.0.0.7 footer.local # 页脚\r\n")
	tt := ui.NewTester(app.SysNetView, 760, 580)
	if err := tt.Click("重新读取"); err != nil {
		t.Fatal(err)
	}
	if len(app.SysNet.Hosts.Entries) != 2 || app.SysNet.Hosts.Entries[1].Host != "footer.local" {
		t.Errorf("footer refresh did not reload Hosts: %+v", app.SysNet.Hosts.Entries)
	}
	if app.SysNet.Proxy.Server != "127.0.0.1:7890" || app.SysNet.Proxy.Override != "proxy-draft" {
		t.Errorf("footer refresh reset proxy draft: %+v", app.SysNet.Proxy)
	}
}

func checkHostsDetails(t *testing.T, tt *ui.Tester, action string, expected ...string) {
	t.Helper()
	if err := tt.Click(action); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, want := range expected {
		if !tt.HasText(want) {
			t.Errorf("%s 未展示 %q：%v", action, want, tt.Texts())
		}
	}
	if err := tt.Click("返回列表"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("返回列表") {
		t.Fatalf("%s 未关闭", action)
	}
}

// TestHostsPanelDiffGroupsDuplicatesAndGroupToggle drives the Hosts panel:
// project grouping controls, duplicate domain warning and the live diff
// preview.
func TestHostsPanelDiffGroupsDuplicatesAndGroupToggle(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	writeHostsSample(t, path, "127.0.0.1 localhost # 项目：社保\r\n"+
		"10.0.0.5 api.local # 项目：社保\r\n"+
		"10.0.0.6 api.local # 项目：社保\r\n")
	useHostsBoundaries(t, path)
	app := newHostsUIApp()
	if _, ok := app.loadHostsOnly(false); !ok {
		t.Fatal("load failed")
	}
	app.SysNet.Tab = 1
	tt := ui.NewTester(app.SysNetView, 760, 580)
	for _, want := range []string{"项目分组：社保（3 条）", "启用本组", "停用本组", "重复域名 1 组", "版本化备份", "尚无备份"} {
		if !tt.HasText(want) {
			t.Errorf("hosts panel missing %q: %v", want, tt.Texts()[:12])
		}
	}
	checkHostsDetails(t, tt, "重复域名提示", "api.local", "2 条映射，启用 2")
	if tt.HasText("差异预览") {
		t.Errorf("clean hosts panel shows a diff preview")
	}
	if err := tt.Click("停用本组"); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(app.statusText(), "已停用项目「社保」") {
		t.Errorf("group disable status = %q", app.statusText())
	}
	for _, e := range app.SysNet.Hosts.Entries {
		if e.Enabled {
			t.Errorf("group disable left an entry enabled: %+v", e)
		}
	}
	tt.Frame()
	checkHostsDetails(t, tt, "差异预览", "差异预览（3 处", "[停用]", "3 处差异待保存")
	checkHostsDetails(t, tt, "重复域名提示", "api.local", "2 条映射，启用 0")
	// Enable the group again returns to the loaded baseline: no diff.
	if err := tt.Click("启用本组"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.SysNet.Hosts.Dirty() || tt.HasText("差异预览") {
		t.Errorf("after restoring baseline the diff remains: %+v", app.SysNet.Hosts.Diff())
	}
	// Toggle one entry directly: diff preview names the changed line.
	app.SysNet.Hosts.Entries[1].Enabled = false
	tt.Frame()
	checkHostsDetails(t, tt, "差异预览", "差异预览（1 处，尚未保存）：", "[停用] 10.0.0.5 api.local # 项目：社保 → # 10.0.0.5\tapi.local # 项目：社保")
}

// TestHostsSaveIndependentFlushAndFailureKeepsDraft checks that save and DNS
// cache flush are reported independently and that save failures preserve the
// source file and the draft.
func TestHostsSaveIndependentFlushAndFailureKeepsDraft(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	raw0 := "127.0.0.1 localhost\r\n"
	writeHostsSample(t, path, raw0)
	calls, flushErr := useHostsBoundaries(t, path)
	app := newHostsUIApp()
	if _, ok := app.loadHostsOnly(false); !ok {
		t.Fatal("load failed")
	}
	if err := app.SysNet.Hosts.Add("10.0.0.5", "api.local", "项目：社保"); err != nil {
		t.Fatal(err)
	}
	*flushErr = errors.New("模拟 DNS 缓存刷新失败")
	app.saveHosts()
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "api.local") {
		t.Errorf("hosts was not saved despite flush failure: %q", raw)
	}
	if *calls != 1 {
		t.Errorf("flush calls = %d, want 1", *calls)
	}
	if !strings.Contains(app.SysNet.HostsFlushErr, "模拟 DNS 缓存刷新失败") {
		t.Errorf("flush error state = %q", app.SysNet.HostsFlushErr)
	}
	if app.SysNet.HostsSaveErr != "" {
		t.Errorf("save error set on successful save: %q", app.SysNet.HostsSaveErr)
	}
	if !strings.HasPrefix(app.statusText(), "⚠") || !strings.Contains(app.statusText(), "hosts 已保存") || !strings.Contains(app.statusText(), "刷新 DNS 缓存失败") {
		t.Errorf("flush failure status = %q", app.statusText())
	}
	if len(app.SysNet.Hosts.Entries) != 2 || len(app.SysNet.HostsBackups) != 1 {
		t.Errorf("after save: entries=%d backups=%d", len(app.SysNet.Hosts.Entries), len(app.SysNet.HostsBackups))
	}
	app.SysNet.Tab = 1
	tt := ui.NewTester(app.SysNetView, 760, 580)
	if !tt.HasText("缓存刷新结果（独立）") || !tt.HasText("刷新 DNS 缓存失败") {
		t.Errorf("panel does not report flush failure independently")
	}

	// External change: save refuses to overwrite, source keeps external bytes,
	// draft keeps its pending edit, no backup/temp is created, flush not run.
	*flushErr = nil
	beforeCalls := *calls
	if err := app.SysNet.Hosts.Add("10.0.0.6", "portal.local", "项目：内网"); err != nil {
		t.Fatal(err)
	}
	external := "10.9.9.9 external.local # 外部\r\n"
	writeHostsSample(t, path, external)
	app.saveHosts()
	if !strings.HasPrefix(app.statusText(), "✗") || !strings.Contains(app.statusText(), "外部修改") {
		t.Errorf("external change status = %q", app.statusText())
	}
	if got, _ := os.ReadFile(path); string(got) != external {
		t.Errorf("save overwrote external hosts: %q", got)
	}
	if len(app.SysNet.Hosts.Entries) != 3 || app.SysNet.Hosts.Entries[2].Host != "portal.local" || !app.SysNet.Hosts.Dirty() {
		t.Errorf("draft lost after external-change refusal: %+v", app.SysNet.Hosts.Entries)
	}
	if len(app.SysNet.HostsBackups) != 1 {
		t.Errorf("refused save created backups: %+v", app.SysNet.HostsBackups)
	}
	if *calls != beforeCalls {
		t.Errorf("refused save still flushed DNS: calls %d -> %d", beforeCalls, *calls)
	}
	if temps := hostsTemps(t, dir); len(temps) != 0 {
		t.Errorf("refused save left temp files: %v", temps)
	}
	if !app.SysNet.HostsExternal || app.SysNet.HostsSaveErr == "" {
		t.Errorf("external/save error state missing: external=%v saveErr=%q", app.SysNet.HostsExternal, app.SysNet.HostsSaveErr)
	}

	// Reload the external file cleanly, then an invalid inline edit fails
	// validation without touching disk or losing the edit.
	app.discardHostsDraftAndReload()
	if err := app.SysNet.Hosts.Add("10.0.0.7", "bad.local", ""); err != nil {
		t.Fatal(err)
	}
	app.SysNet.Hosts.Entries[1].IP = "not-an-ip"
	app.saveHosts()
	if !strings.HasPrefix(app.statusText(), "✗") || !strings.Contains(app.statusText(), "无效的 IP") {
		t.Errorf("validation status = %q", app.statusText())
	}
	if app.SysNet.Hosts.Entries[1].IP != "not-an-ip" {
		t.Errorf("validation failure lost draft edit: %+v", app.SysNet.Hosts.Entries[1])
	}
	if got, _ := os.ReadFile(path); string(got) != external {
		t.Errorf("validation failure changed source: %q", got)
	}
	if temps := hostsTemps(t, dir); len(temps) != 0 {
		t.Errorf("validation failure left temp: %v", temps)
	}
}

// TestHostsPanelSaveAndRestoreBackupFromUI exercises the production save
// button, versioned backup list/confirmation and restore path.
func TestHostsPanelSaveAndRestoreBackupFromUI(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	raw0 := "127.0.0.1 localhost # 本机\r\n10.0.0.5 api.local # 项目：社保\r\n"
	writeHostsSample(t, path, raw0)
	calls, _ := useHostsBoundaries(t, path)
	app := newHostsUIApp()
	if _, ok := app.loadHostsOnly(false); !ok {
		t.Fatal("load failed")
	}
	app.SysNet.Tab = 1
	tt := ui.NewTester(app.SysNetView, 760, 580)
	// Add through the panel's 添加 button, then save through 保存并刷新 DNS.
	app.SysNet.NewHostIP = "10.0.0.6"
	app.SysNet.NewHostDomain = "portal.local"
	app.SysNet.NewHostNote = "项目：内网"
	if err := tt.Click("添加"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	checkHostsDetails(t, tt, "差异预览", "差异预览（1 处，尚未保存）：", "[新增] + 10.0.0.6\tportal.local # 项目：内网")
	if err := tt.Click("保存并刷新 DNS"); err != nil {
		t.Fatal(err)
	}
	raw1, _ := os.ReadFile(path)
	if !strings.Contains(string(raw1), "portal.local") || *calls != 1 {
		t.Errorf("panel save failed: raw=%q flushCalls=%d", raw1, *calls)
	}
	if !strings.HasPrefix(app.statusText(), "✓") || len(app.SysNet.HostsBackups) != 1 {
		t.Errorf("after panel save: status=%q backups=%d", app.statusText(), len(app.SysNet.HostsBackups))
	}
	tt.Frame()
	if !tt.HasText("版本化备份：") || !tt.HasText("恢复所选备份") {
		t.Errorf("backup controls missing after save")
	}

	// Save a second version.
	if err := app.SysNet.Hosts.Add("10.0.0.7", "third.local", "项目：内网"); err != nil {
		t.Fatal(err)
	}
	app.saveHosts()
	raw2, _ := os.ReadFile(path)
	if len(app.SysNet.HostsBackups) != 2 {
		t.Fatalf("backups after second save = %+v", app.SysNet.HostsBackups)
	}
	// Choose the v1 backup and restore via confirmation dialog.
	tt.Frame()
	v1, ok := app.SysNet.HostsBackups[1], false
	for _, b := range app.SysNet.HostsBackups {
		if b.Version == 1 {
			v1, ok = b, true
		}
	}
	if !ok {
		t.Fatal("v1 backup missing")
	}
	app.SysNet.HostsBackupChoice = hostsBackupLabel(v1)
	tt.Frame()
	if err := tt.Click("恢复所选备份"); err != nil {
		t.Fatal(err)
	}
	if !app.SysNet.HostsRestoreConfirm {
		t.Fatal("restore did not ask for confirmation")
	}
	tt.Frame()
	if !tt.HasText("恢复 hosts 备份") || !tt.HasText("确认恢复") {
		t.Fatalf("restore confirmation dialog missing")
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != string(raw2) {
		t.Errorf("cancel changed hosts file")
	}
	if app.SysNet.HostsRestoreConfirm {
		t.Error("cancel left restore confirmation open")
	}
	// Confirm restore: back to v1 raw0/content, current raw2 backed up as v3.
	if err := tt.Click("恢复所选备份"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("确认恢复"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != raw0 {
		t.Errorf("restored hosts = %q, want original %q", got, raw0)
	}
	if len(app.SysNet.Hosts.Entries) != 2 || app.SysNet.Hosts.Entries[1].Host != "api.local" {
		t.Errorf("restored UI draft = %+v", app.SysNet.Hosts.Entries)
	}
	if len(app.SysNet.HostsBackups) != 3 {
		t.Errorf("backups after restore = %+v", app.SysNet.HostsBackups)
	}
	if !strings.HasPrefix(app.statusText(), "✓") || !strings.Contains(app.statusText(), "已恢复 hosts 备份 v1") {
		t.Errorf("restore status = %q", app.statusText())
	}
	tt.Frame()
	if !tt.HasText("版本化备份：") || app.SysNet.Hosts.Dirty() {
		t.Errorf("panel after restore dirty or backup controls missing")
	}
	if temps := hostsTemps(t, dir); len(temps) != 0 {
		t.Errorf("restore left temp files: %v", temps)
	}
}

// TestHostsSaveBackupFailureFromPanel keeps source and draft when the backup
// path is blocked from the UI save button.
func TestHostsSaveBackupFailureFromPanel(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	raw0 := "127.0.0.1 localhost\r\n"
	writeHostsSample(t, path, raw0)
	_, _ = useHostsBoundaries(t, path)
	app := newHostsUIApp()
	if _, ok := app.loadHostsOnly(false); !ok {
		t.Fatal("load failed")
	}
	if err := app.SysNet.Hosts.Add("10.0.0.5", "api.local", ""); err != nil {
		t.Fatal(err)
	}
	// Block creation of the first backup version.
	if err := os.Mkdir(path+".netshift.bak", 0o755); err != nil {
		t.Fatal(err)
	}
	app.saveHosts()
	if !strings.HasPrefix(app.statusText(), "✗") || !strings.Contains(app.statusText(), "备份失败") {
		t.Errorf("backup failure status = %q", app.statusText())
	}
	if got, _ := os.ReadFile(path); string(got) != raw0 {
		t.Errorf("source changed on backup failure: %q", got)
	}
	if len(app.SysNet.Hosts.Entries) != 2 || !app.SysNet.Hosts.Dirty() {
		t.Errorf("draft lost on backup failure: %+v", app.SysNet.Hosts.Entries)
	}
	if temps := hostsTemps(t, dir); len(temps) != 0 {
		t.Errorf("backup failure left temp: %v", temps)
	}
}
