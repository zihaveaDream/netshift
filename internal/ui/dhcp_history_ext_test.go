package ui

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/store"
)

func blockDHCPHistoryTmp(t *testing.T, app *App) string {
	t.Helper()
	tmp := filepath.Join(app.Store().Dir, store.DHCPHistoryFile+".tmp")
	if err := os.Mkdir(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	return tmp
}

// 摘要行保留高频操作。展开后显示完整的获取时间、租约与网卡信息。
func TestDHCPHistoryRowShowsLeaseSummaryAndUnknown(t *testing.T) {
	app := newTestApp(t)
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	app.dhcpHistory.Entries = []model.DHCPHistoryEntry{
		{At: base.Add(2 * time.Hour), FirstAt: base, LastAt: base.Add(2 * time.Hour), Count: 3,
			Adapter: "以太网", AdapterType: "以太网", GUID: "G-1", IP: "192.168.1.33", Mask: "255.255.255.0",
			Gateway: "192.168.1.1", DNS: []string{"223.5.5.5", "114.114.114.114", "1.1.1.1"}, Source: "手动采集",
			Server: "192.168.1.254", ExpiresAt: base.Add(24 * time.Hour), Note: "会议室临时", Favorite: true},
		{At: base, Adapter: "WLAN", AdapterType: "Wi-Fi", IP: "10.20.30.40", Mask: "255.255.0.0", Source: "自动检测"},
	}
	tt := ui.NewTester(app.DHCPHistoryView, 920, 700)
	for _, want := range []string{
		"2026-12-14", "10:00:00", "共 3 次", "备注：会议室临时", "DNS +1",
		"收藏 1 条（不参与裁剪）", "取消收藏", "备注", "存为方案", "填入静态", "复制", "删除",
	} {
		if !tt.HasText(want) {
			t.Errorf("row view is missing %q", want)
		}
	}
	// The favorite row offers 取消收藏 and the other row 收藏.
	if got := strings.Count(strings.Join(tt.Texts(), "\n"), "\n收藏\n"); got == 0 && !tt.HasText("收藏") {
		t.Error("the non-favorite row has no 收藏 action")
	}
	if tt.HasText("GUID：") || tt.HasText("租约到期") || tt.HasText("未知") {
		t.Fatal("收起时不应重复显示租约和缺失字段")
	}
	toggle := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	toggle("展开租约详情 192.168.1.33")
	for _, value := range []string{"首次获取", "2026-12-14 08:00:00", "最近获取", "2026-12-14 10:00:00", "获取次数", "3",
		"DHCP 服务器", "192.168.1.254", "租约到期", "2026-12-15 08:00:00", "GUID：G-1", "备注：会议室临时", "DNS：223.5.5.5, 114.114.114.114, 1.1.1.1"} {
		if _, ok := tt.Find(value); !ok {
			t.Errorf("展开后缺少 %q", value)
		}
	}
	toggle("展开租约详情 10.20.30.40")
	if tt.HasText("GUID：G-1") || !tt.HasText("GUID：未记录（旧记录按网卡名关联）") ||
		strings.Count(strings.Join(tt.Texts(), "\n"), "未知") != 2 || !tt.HasText("2026-12-14 08:00:00") {
		t.Fatalf("切换详情后未正确显示旧记录：%v", tt.Texts())
	}
	toggle("收起租约详情 10.20.30.40")
	if tt.HasText("租约到期") || app.DHCPHist.detailKey != "" {
		t.Error("收起详情后仍显示租约数据")
	}
}

// TestDHCPHistoryFavoritePersistsAndSurvivesTrim checks 收藏 through the
// window: the click persists to the file, the favorite is never cut by a
// smaller limit, toggling off works, and a failed save restores the flag.
func TestDHCPHistoryFavoritePersistsAndSurvivesTrim(t *testing.T) {
	app := newTestApp(t)
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	for i := 0; i < 6; i++ {
		app.dhcpHistory.Record(model.DHCPHistoryEntry{At: base.Add(time.Duration(i) * time.Minute),
			Adapter: "以太网", IP: "10.0.0." + string(rune('0'+i)), Mask: "255.255.255.0", Source: "自动检测"}, true)
	}
	app.dhcpHistory.SetLimit(10, false)
	if err := app.Store().SaveDHCPHistory(app.dhcpHistory); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(app.DHCPHistoryView, 920, 700)
	// Click the first row's 收藏: the newest record (10.0.0.5) is favored.
	if err := tt.Click("收藏"); err != nil {
		t.Fatal(err)
	}
	if !app.dhcpHistory.Entries[0].Favorite || !strings.HasPrefix(app.statusText(), "✓ 已收藏 1 条") {
		t.Fatalf("favorite click: %+v status %q", app.dhcpHistory.Entries[0], app.statusText())
	}
	loaded, _ := app.Store().LoadDHCPHistory()
	if len(loaded.Entries) != 6 || !loaded.Entries[0].Favorite {
		t.Errorf("favorite not saved: %+v", loaded.Entries[0])
	}
	// A limit below the entry count cuts normal records but keeps the favorite.
	app.DHCPHist.LimitText = "2"
	app.saveDHCPHistoryLimit()
	if len(app.dhcpHistory.Entries) != 3 {
		t.Fatalf("after limit 2: %d entries, want 2 normal + 1 favorite: %+v", len(app.dhcpHistory.Entries), app.dhcpHistory.Entries)
	}
	foundFav := false
	for _, e := range app.dhcpHistory.Entries {
		if e.Favorite {
			foundFav = true
		}
	}
	if !foundFav {
		t.Errorf("the favorite was cut: %+v", app.dhcpHistory.Entries)
	}
	loaded, _ = app.Store().LoadDHCPHistory()
	if len(loaded.Entries) != 3 || !loaded.Entries[0].Favorite {
		t.Errorf("trimmed file lost the favorite: %+v", loaded.Entries)
	}
	// Toggle off through the window.
	tt.Frame()
	if err := tt.Click("取消收藏"); err != nil {
		t.Fatal(err)
	}
	if app.dhcpHistory.Entries[0].Favorite {
		t.Fatal("取消收藏 did not clear the favorite")
	}
	// A failed save puts the flag back.
	blocked := blockDHCPHistoryTmp(t, app)
	tt.Frame()
	if err := tt.Click("收藏"); err != nil {
		t.Fatal(err)
	}
	if app.dhcpHistory.Entries[0].Favorite {
		t.Error("the failed favorite save left the flag set")
	}
	if !strings.HasPrefix(app.statusText(), "✗") || !strings.Contains(app.statusText(), "已恢复") {
		t.Errorf("status = %q", app.statusText())
	}
	_ = os.Remove(blocked)
	tt.Frame()
	if err := tt.Click("收藏"); err != nil {
		t.Fatal(err)
	}
	if !app.dhcpHistory.Entries[0].Favorite {
		t.Error("retry after unblocking did not favorite the record")
	}
}

// TestDHCPHistoryNoteEditPersistsAndRollsBack checks 备注: the editor opens
// with the record's note, 保存备注 writes it to the file and the row shows
// it, a failed save restores the old note and keeps the draft, and cancel
// changes nothing.
func TestDHCPHistoryNoteEditPersistsAndRollsBack(t *testing.T) {
	app := newTestApp(t)
	at := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	app.dhcpHistory.Entries = []model.DHCPHistoryEntry{
		{At: at, Adapter: "以太网", IP: "10.0.0.1", Mask: "255.255.255.0", Source: "自动检测", Note: "旧备注"},
		{At: at.Add(-time.Minute), Adapter: "WLAN", IP: "10.1.0.1", Mask: "255.255.255.0", Source: "自动检测"},
	}
	tt := ui.NewTester(app.DHCPHistoryView, 920, 700)
	if err := tt.Click("备注"); err != nil {
		t.Fatal(err)
	}
	if app.DHCPHist.NoteEditKey == "" || app.DHCPHist.NoteText != "旧备注" {
		t.Fatalf("note editor state = %q %q", app.DHCPHist.NoteEditKey, app.DHCPHist.NoteText)
	}
	app.DHCPHist.NoteText = " 新备注 "
	if err := tt.Click("保存备注"); err != nil {
		t.Fatal(err)
	}
	if app.dhcpHistory.Entries[0].Note != "新备注" || !strings.HasPrefix(app.statusText(), "✓ 已保存备注") {
		t.Fatalf("note save: %+v status %q", app.dhcpHistory.Entries[0], app.statusText())
	}
	if app.DHCPHist.NoteEditKey != "" {
		t.Error("the note editor stayed open after saving")
	}
	loaded, _ := app.Store().LoadDHCPHistory()
	if len(loaded.Entries) != 2 || loaded.Entries[0].Note != "新备注" {
		t.Errorf("note not persisted: %+v", loaded.Entries)
	}
	tt.Frame()
	if !tt.HasText("备注：新备注") {
		t.Errorf("the row does not show the saved note: %v", tt.Texts())
	}
	// Cancel: the draft is dropped and nothing changes.
	if err := tt.Click("备注"); err != nil {
		t.Fatal(err)
	}
	app.DHCPHist.NoteText = "不应保存"
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if app.dhcpHistory.Entries[0].Note != "新备注" || app.DHCPHist.NoteEditKey != "" {
		t.Errorf("cancel changed the note or kept the editor: %+v %q", app.dhcpHistory.Entries[0], app.DHCPHist.NoteEditKey)
	}
	// Failed save: the old note is back and the draft stays for a retry.
	if err := tt.Click("备注"); err != nil {
		t.Fatal(err)
	}
	app.DHCPHist.NoteText = "失败的新备注"
	blocked := blockDHCPHistoryTmp(t, app)
	if err := tt.Click("保存备注"); err != nil {
		t.Fatal(err)
	}
	if app.dhcpHistory.Entries[0].Note != "新备注" || app.DHCPHist.NoteText != "失败的新备注" || app.DHCPHist.NoteEditKey == "" {
		t.Errorf("failed note save: note %q draft %q key %q", app.dhcpHistory.Entries[0].Note, app.DHCPHist.NoteText, app.DHCPHist.NoteEditKey)
	}
	if !strings.HasPrefix(app.statusText(), "✗") || !strings.Contains(app.statusText(), "已恢复修改前的备注") {
		t.Errorf("status = %q", app.statusText())
	}
	_ = os.Remove(blocked)
	if err := tt.Click("保存备注"); err != nil {
		t.Fatal(err)
	}
	if app.dhcpHistory.Entries[0].Note != "失败的新备注" {
		t.Errorf("retry did not save the note: %+v", app.dhcpHistory.Entries[0])
	}
}

// TestDHCPHistoryMergeAndFilters checks 合并同配置展示 and 只看收藏: same
// configuration records (including a renamed adapter with the same GUID)
// merge into one row with the cumulative count and span, a same-name
// replacement with another GUID stays separate, the filtered export and
// filtered view see only the matching records, and toggling resets the page.
func TestDHCPHistoryMergeAndFilters(t *testing.T) {
	app := newTestApp(t)
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	app.dhcpHistory.SetLimit(0, true)
	mk := func(guid, adapter, ip string, at time.Time, dns []string) model.DHCPHistoryEntry {
		return model.DHCPHistoryEntry{At: at, Adapter: adapter, AdapterType: "以太网", GUID: guid, IP: ip,
			Mask: "255.255.255.0", Gateway: "192.168.1.1", DNS: dns, Source: "自动检测"}
	}
	dns := []string{"223.5.5.5", "114.114.114.114"}
	app.dhcpHistory.Record(mk("G-1", "以太网", "10.0.0.5", base, dns), true)
	app.dhcpHistory.Record(mk("G-2", "WLAN", "10.1.0.9", base.Add(time.Minute), []string{"1.1.1.1"}), true)
	app.dhcpHistory.Record(mk("G-1", "以太网 2", "10.0.0.5", base.Add(2*time.Minute), dns), true)
	app.dhcpHistory.Record(mk("G-3", "以太网 2", "10.0.0.5", base.Add(3*time.Minute), dns), true)
	app.dhcpHistory.Record(mk("G-1", "以太网 2", "10.0.0.5", base.Add(4*time.Minute), dns), true)
	if len(app.dhcpHistory.Entries) != 5 {
		t.Fatalf("precondition: %d entries", len(app.dhcpHistory.Entries))
	}
	app.DHCPHist.MergeSameConfig = true
	tt := ui.NewTester(app.DHCPHistoryView, 920, 700)
	// 5 records, 3 configurations: G-1/10.0.0.5 (3 records, renamed),
	// G-3/10.0.0.5 (same name, another GUID) and G-2/WLAN.
	if !tt.HasText("筛选出 5 条，合并为 3 组") {
		t.Errorf("merged header = %v", tt.Texts())
	}
	if !tt.HasText("共 3 次") {
		t.Errorf("merged summary missing: %v", tt.Texts())
	}
	groups := app.filteredDHCPHistory()
	if len(groups) != 3 || dhcpSummaryText(groups[0]) != "首次 2026-12-14 08:00:00  最近 2026-12-14 08:04:00  共 3 次" ||
		dhcpSummaryText(groups[1]) != "首次 2026-12-14 08:03:00  最近 2026-12-14 08:03:00  共 1 次" {
		t.Errorf("same-name replacement merged with the old adapter: %v", groups)
	}
	// Search still covers the new fields; the filter narrows to the renamed
	// adapter's GUID identity, including its old name.
	app.DHCPHist.Query = "G-1"
	tt.Frame()
	if !tt.HasText("筛选出 3 条，合并为 1 组") {
		t.Errorf("GUID search header = %v", tt.Texts())
	}
	// Adapter filter with the new name resolves by GUID and shows all 4 G-1/G-3?
	// The newest entry named 以太网 2 is G-1, so the filter follows G-1 only:
	// its renamed records (3) and excludes G-3 (another GUID).
	app.DHCPHist.Query = ""
	app.DHCPHist.AdapterFilter = "以太网 2"
	tt.Frame()
	if !tt.HasText("筛选出 3 条，合并为 1 组") {
		t.Errorf("adapter filter by GUID = %v", tt.Texts())
	}
	if opts := app.dhcpHistoryAdapterOptions(); len(opts) != 3 || opts[0] != dhcpAdapterFilterAll {
		t.Errorf("adapter options = %v", opts)
	}
	// 只看收藏 narrows to favorites.
	app.DHCPHist.AdapterFilter = dhcpAdapterFilterAll
	app.DHCPHist.FavoritesOnly = true
	tt.Frame()
	if !tt.HasText("筛选出 0 条，合并为 0 组") || !tt.HasText("没有匹配当前筛选条件的记录。") {
		t.Errorf("favorites filter should be empty: %v", tt.Texts())
	}
	app.DHCPHist.FavoritesOnly = false
	if _, ok := app.dhcpHistory.Find(app.dhcpHistory.Entries[0]); !ok {
		t.Fatal("precondition: top record not found")
	}
	app.dhcpHistory.SetFavorite(app.dhcpHistory.Entries[0], true)
	app.DHCPHist.FavoritesOnly = true
	tt.Frame()
	if !tt.HasText("筛选出 1 条，合并为 1 组") || !tt.HasText("共 3 次") {
		t.Errorf("favorites filter = %v", tt.Texts())
	}
	// Toggling the merge or the favorite filter resets the page.
	app.DHCPHist.Query = "以太网"
	app.DHCPHist.MergeSameConfig = true
	tt.Frame()
	app.DHCPHist.Page = 1
	app.DHCPHist.MergeSameConfig = false
	tt.Frame()
	if app.DHCPHist.Page != 0 {
		t.Errorf("page after toggling merge = %d, want 0", app.DHCPHist.Page)
	}
	// Merged delete removes every record of the configuration.
	app.DHCPHist.Query = "G-1"
	app.DHCPHist.MergeSameConfig = true
	app.DHCPHist.FavoritesOnly = false
	tt.Frame()
	if err := tt.Click("删除"); err != nil {
		t.Fatal(err)
	}
	if len(app.dhcpHistory.Entries) != 2 {
		t.Errorf("merged delete left %d entries, want 2: %+v", len(app.dhcpHistory.Entries), app.dhcpHistory.Entries)
	}
	if !strings.HasPrefix(app.statusText(), "✓ 已删除 3 条 DHCP 记录（同一配置）") {
		t.Errorf("status = %q", app.statusText())
	}
	loaded, _ := app.Store().LoadDHCPHistory()
	if len(loaded.Entries) != 2 {
		t.Errorf("file after merged delete = %d entries", len(loaded.Entries))
	}
}

// TestDHCPHistorySaveAsCompletePreset checks 存为方案: the record becomes a
// full manual profile with its mask, gateway and all DNS servers in order
// (no two-server truncation), it round-trips through ip.dat, repeated saves
// get a unique name, and an invalid record changes nothing.
func TestDHCPHistorySaveAsCompletePreset(t *testing.T) {
	app := newTestApp(t)
	at := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	app.dhcpHistory.Entries = []model.DHCPHistoryEntry{
		{At: at, Adapter: "以太网", IP: "192.168.1.33", Mask: "255.255.255.0", Gateway: "192.168.1.1",
			DNS: []string{"223.5.5.5", "114.114.114.114", "1.1.1.1", "9.9.9.9"}, Source: "自动检测"},
		{At: at.Add(-time.Minute), Adapter: "WLAN", IP: "10.0.0.5", Source: "自动检测"},
	}
	tt := ui.NewTester(app.DHCPHistoryView, 920, 700)
	if err := tt.Click("存为方案"); err != nil {
		t.Fatal(err)
	}
	if len(app.profiles) != 1 {
		t.Fatalf("saved %d profiles, want 1", len(app.profiles))
	}
	p := app.profiles[0]
	if p.Name != "DHCP 以太网 192.168.1.33" || p.AddressMode != model.ModeManual || p.DNSMode != model.ModeManual || p.DHCP {
		t.Errorf("profile = %+v", p)
	}
	if len(p.IPv4) != 1 || p.IPv4[0] != "192.168.1.33" || len(p.Masks) != 1 || p.Masks[0] != "255.255.255.0" ||
		len(p.Gateways) != 1 || p.Gateways[0].Addr != "192.168.1.1" {
		t.Errorf("address part = %+v", p)
	}
	if strings.Join(p.DNS, ",") != "223.5.5.5,114.114.114.114,1.1.1.1,9.9.9.9" {
		t.Errorf("DNS order lost: %v", p.DNS)
	}
	if !strings.Contains(app.statusText(), "含 4 条 DNS，顺序保持") {
		t.Errorf("status = %q", app.statusText())
	}
	reloaded, err := app.Store().Load()
	if err != nil || len(reloaded) != 1 || strings.Join(reloaded[0].DNS, ",") != "223.5.5.5,114.114.114.114,1.1.1.1,9.9.9.9" {
		t.Errorf("ip.dat round trip = %+v, %v", reloaded, err)
	}
	// Saving the same record again picks a unique name instead of clobbering.
	tt.Frame()
	if err := tt.Click("存为方案"); err != nil {
		t.Fatal(err)
	}
	if len(app.profiles) != 2 || app.profiles[0].Name == app.profiles[1].Name {
		t.Errorf("repeated save names = %+v", app.profiles)
	}
	names := map[string]bool{}
	for _, pr := range app.profiles {
		names[pr.Name] = true
	}
	if !names[p.Name] || !names[p.Name+" (2)"] {
		t.Errorf("repeated save did not number the second profile: %+v", app.profiles)
	}
	// A record without a mask is refused and adds nothing.
	before := len(app.profiles)
	app.saveDHCPAsProfile(dhcpHistoryRow{entry: app.dhcpHistory.Entries[1]}, false)
	if len(app.profiles) != before || !strings.HasPrefix(app.statusText(), "✗") {
		t.Errorf("invalid record saved: profiles %d, status %q", len(app.profiles), app.statusText())
	}
}

// TestDHCPHistoryExportFilteredOnlyAfterChoice checks 导出筛选: cancelling the
// path dialog writes nothing, a chosen path receives only the filtered
// records with every field and original order, and an existing file is only
// overwritten after 确认覆盖.
func TestDHCPHistoryExportFilteredOnlyAfterChoice(t *testing.T) {
	oldChoose := dhcpChooseExportPath
	t.Cleanup(func() { dhcpChooseExportPath = oldChoose })
	app := newTestApp(t)
	dir := t.TempDir()
	at := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	app.dhcpHistory.Entries = []model.DHCPHistoryEntry{
		{At: at.Add(2 * time.Minute), Adapter: "以太网", GUID: "G-1", IP: "192.168.1.34", Mask: "255.255.255.0",
			Gateway: "192.168.1.1", DNS: []string{"223.5.5.5", "114.114.114.114", "9.9.9.9"}, Source: "自动检测",
			Server: "192.168.1.254", ExpiresAt: at.Add(24 * time.Hour), Note: "备用", Favorite: true},
		{At: at.Add(time.Minute), Adapter: "WLAN", IP: "10.20.30.40", Mask: "255.255.0.0", Source: "自动检测"},
		{At: at, Adapter: "以太网", IP: "192.168.1.33", Mask: "255.255.255.0", Source: "恢复DHCP"},
	}
	app.DHCPHist.Query = "以太网"
	tt := ui.NewTester(app.DHCPHistoryView, 920, 700)
	// Cancel: no file is written anywhere.
	asked := ""
	dhcpChooseExportPath = func(defaultName string) (string, error) {
		asked = defaultName
		return "", nil
	}
	if err := tt.Click("导出筛选"); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(asked, "dhcp_history_") || !strings.HasSuffix(asked, ".json") {
		t.Errorf("default export name = %q", asked)
	}
	if !strings.Contains(app.statusText(), "未写入任何文件") {
		t.Errorf("cancel status = %q", app.statusText())
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("cancel wrote files: %v", entries)
	}
	// Chosen path: only the two 以太网 records, newest first, every field kept.
	out := filepath.Join(dir, "export.json")
	dhcpChooseExportPath = func(string) (string, error) { return out, nil }
	tt.Frame()
	if err := tt.Click("导出筛选"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("export file not written: %v", err)
	}
	if !bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) {
		t.Error("export file has no UTF-8 BOM")
	}
	var doc dhcpExportFile
	if err := json.Unmarshal(raw[3:], &doc); err != nil {
		t.Fatalf("export is not valid JSON: %v", err)
	}
	if doc.Format != "netshift-dhcp-history" || doc.Schema != model.DHCPHistorySchema || doc.Count != 2 ||
		doc.Query != "以太网" || len(doc.Entries) != 2 {
		t.Fatalf("export header = %+v", doc)
	}
	if doc.Entries[0].IP != "192.168.1.34" || doc.Entries[1].IP != "192.168.1.33" {
		t.Errorf("export order = %+v", doc.Entries)
	}
	first := doc.Entries[0]
	if first.GUID != "G-1" || first.Server != "192.168.1.254" || !first.Favorite || first.Note != "备用" ||
		strings.Join(first.DNS, ",") != "223.5.5.5,114.114.114.114,9.9.9.9" || first.Mask != "255.255.255.0" {
		t.Errorf("exported fields = %+v", first)
	}
	if !strings.Contains(app.statusText(), "已导出 2 条 DHCP 记录") {
		t.Errorf("export status = %q", app.statusText())
	}
	if !tt.HasText("导出筛选") {
		t.Error("the export action is gone after exporting")
	}
	// Existing file: nothing is written until 确认覆盖; 取消 leaves it alone.
	if err := os.WriteFile(out, []byte("旧内容"), 0o644); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("导出筛选"); err != nil {
		t.Fatal(err)
	}
	if !app.DHCPHist.ConfirmExport || app.DHCPHist.PendingExport != out {
		t.Fatalf("overwrite confirmation not pending: %+v", app.DHCPHist)
	}
	if got, _ := os.ReadFile(out); string(got) != "旧内容" {
		t.Fatalf("existing file changed before confirming: %q", got)
	}
	tt.Frame()
	if !tt.HasText("确认覆盖导出文件") {
		t.Fatalf("no overwrite dialog: %v", tt.Texts())
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if app.DHCPHist.ConfirmExport || app.DHCPHist.PendingExport != "" {
		t.Errorf("cancel left the confirmation open: %+v", app.DHCPHist)
	}
	if got, _ := os.ReadFile(out); string(got) != "旧内容" {
		t.Errorf("cancel changed the existing file: %q", got)
	}
	// Confirm: now the file is replaced by the export.
	tt.Frame()
	if err := tt.Click("导出筛选"); err != nil {
		t.Fatal(err)
	}
	// 选择文件后，后台可收到新租约；待确认的导出范围应保持点选时的内容。
	app.dhcpHistory.Entries[0].DNS[0] = "192.0.2.88"
	app.dhcpHistory.Record(model.DHCPHistoryEntry{Adapter: "以太网", IP: "192.0.2.99"}, true)
	app.DHCPHist.Query = ""
	tt.Frame()
	if err := tt.Click("确认覆盖"); err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(out)
	if err != nil || !bytes.Contains(raw, []byte("192.168.1.34")) || bytes.Contains(raw, []byte("旧内容")) {
		t.Errorf("confirmed overwrite did not write the export: %v %q", err, raw)
	}
	var confirmed dhcpExportFile
	if len(raw) < 3 || json.Unmarshal(raw[3:], &confirmed) != nil || confirmed.Count != 2 ||
		confirmed.Query != "以太网" || len(confirmed.Entries) != 2 || len(confirmed.Entries[0].DNS) == 0 ||
		confirmed.Entries[0].DNS[0] != "223.5.5.5" {
		t.Errorf("确认覆盖时重新取了筛选范围或 DNS 数据：count=%d query=%q", confirmed.Count, confirmed.Query)
	}
	// A failing export leaves the existing file alone.
	dhcpChooseExportPath = func(string) (string, error) { return filepath.Join(dir, "missing-dir", "x.json"), nil }
	if err := tt.Click("导出筛选"); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(app.statusText(), "✗ 导出失败") {
		t.Errorf("failed export status = %q", app.statusText())
	}
}

// TestDHCPHistoryFillStaticKeepsAllDNSAndLeaseHint checks 填入静态 with three
// or more DNS servers: all of them stay in order in the advanced rows and
// the request, and the status says the lease is historical — how old, its
// recorded expiry or that it already expired, or that expiry is unknown.
func TestDHCPHistoryFillStaticKeepsAllDNSAndLeaseHint(t *testing.T) {
	app := newTestApp(t)
	app.adapter = "以太网"
	now := time.Now()
	entry := model.DHCPHistoryEntry{At: now.Add(-3 * time.Hour), Adapter: "以太网", IP: "192.168.1.33", Mask: "255.255.255.0",
		Gateway: "192.168.1.1", DNS: []string{"223.5.5.5", "114.114.114.114", "1.1.1.1", "9.9.9.9"}, Source: "自动检测",
		ExpiresAt: now.Add(2 * time.Hour)}
	app.fillStaticFromDHCP(entry)
	if !strings.HasPrefix(app.statusText(), "✓ 已将 192.168.1.33 填入主界面静态 IP") {
		t.Errorf("status prefix changed: %q", app.statusText())
	}
	if !strings.Contains(app.statusText(), "3 小时 前采集") && !strings.Contains(app.statusText(), "前采集") {
		t.Errorf("status does not say the lease is historical: %q", app.statusText())
	}
	if !strings.Contains(app.statusText(), "租约到期时间为") {
		t.Errorf("status does not mention the recorded expiry: %q", app.statusText())
	}
	if len(app.Adv.DNS) != 4 || app.Form.DNS1 != "223.5.5.5" || app.Form.DNS2 != "114.114.114.114" {
		t.Fatalf("form/advanced DNS = %q %q %+v", app.Form.DNS1, app.Form.DNS2, app.Adv.DNS)
	}
	for i, want := range entry.DNS {
		if app.Adv.DNS[i].Value != want {
			t.Errorf("advanced DNS[%d] = %q, want %q (order must be kept)", i, app.Adv.DNS[i].Value, want)
		}
	}
	req, err := app.request()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(req.DNS, ",") != "223.5.5.5,114.114.114.114,1.1.1.1,9.9.9.9" {
		t.Errorf("request DNS = %v, want all four in order", req.DNS)
	}
	// Expired recorded lease.
	expired := entry
	expired.ExpiresAt = now.Add(-time.Hour)
	app.fillStaticFromDHCP(expired)
	if !strings.Contains(app.statusText(), "已") || !strings.Contains(app.statusText(), "到期") {
		t.Errorf("expired lease status = %q", app.statusText())
	}
	// Unknown expiry is said explicitly.
	unknown := entry
	unknown.ExpiresAt = time.Time{}
	app.fillStaticFromDHCP(unknown)
	if !strings.Contains(app.statusText(), "未包含租约到期时间") {
		t.Errorf("unknown expiry status = %q", app.statusText())
	}
}

// TestDHCPHistoryCollectKeepsGUIDServerExpiryAndCount checks the lease
// conversion and collection: the system reader's GUID, DHCP server and lease
// expiry land on the record, passive refreshes do not inflate the count, and
// a forced manual collection adds one audit record and raises the count.
func TestDHCPHistoryCollectKeepsGUIDServerExpiryAndCount(t *testing.T) {
	oldDetails := dhcpLeaseDetailsFor
	t.Cleanup(func() { dhcpLeaseDetailsFor = oldDetails })
	expires := time.Date(2026, 12, 15, 8, 0, 0, 0, time.Local)
	asked := ""
	dhcpLeaseDetailsFor = func(guid string) dhcpLeaseDetails {
		asked = guid
		if guid == "G-ABC" {
			return dhcpLeaseDetails{Server: "192.168.1.254", ExpiresAt: expires}
		}
		return dhcpLeaseDetails{}
	}
	app := newTestApp(t)
	app.dhcpHistory.Clear()
	eth := netcfg.Adapter{GUID: "G-ABC", Name: "以太网", Up: true, DHCP: true, IfType: 6,
		IPv4: []string{"192.168.1.33"}, Masks: []string{"255.255.255.0"}, Gateways: []string{"192.168.1.1"},
		DNS: []string{"223.5.5.5", "114.114.114.114", "9.9.9.9"}}
	useDHCPAdapters(app, []netcfg.Adapter{eth})
	app.recordDHCPFromAdapters([]netcfg.Adapter{eth}, "自动检测", "")
	if len(app.dhcpHistory.Entries) != 1 {
		t.Fatalf("first list recorded %d entries, want 1", len(app.dhcpHistory.Entries))
	}
	e := app.dhcpHistory.Entries[0]
	if asked != "G-ABC" || e.GUID != "G-ABC" || e.Server != "192.168.1.254" || !e.ExpiresAt.Equal(expires) {
		t.Errorf("lease details not recorded: asked %q, entry %+v", asked, e)
	}
	if e.EffectiveCount() != 1 || e.Count != 1 || !e.FirstAt.Equal(e.At) || !e.LastAt.Equal(e.At) {
		t.Errorf("first record summary = %+v", e)
	}
	if strings.Join(e.DNS, ",") != "223.5.5.5,114.114.114.114,9.9.9.9" {
		t.Errorf("DNS order lost when collecting: %v", e.DNS)
	}
	// Passive refreshes of the unchanged lease add nothing and do not count.
	app.recordDHCPFromAdapters([]netcfg.Adapter{eth}, "自动检测", "")
	app.recordDHCPFromAdapters([]netcfg.Adapter{eth}, "自动检测", "")
	if len(app.dhcpHistory.Entries) != 1 || app.dhcpHistory.Entries[0].Count != 1 {
		t.Fatalf("passive refreshes inflated the history: %+v", app.dhcpHistory.Entries)
	}
	// Manual collection: one new audit record, count 2, first time kept.
	app.collectDHCPNow()
	if len(app.dhcpHistory.Entries) != 2 || app.dhcpHistory.Entries[0].Source != "手动采集" ||
		app.dhcpHistory.Entries[1].Source != "自动检测" {
		t.Fatalf("manual collection = %+v", app.dhcpHistory.Entries)
	}
	top := app.dhcpHistory.Entries[0]
	if top.Count != 2 || !top.FirstAt.Equal(e.At) || top.Server != "192.168.1.254" || top.GUID != "G-ABC" {
		t.Errorf("manual record summary = %+v", top)
	}
	loaded, _ := app.Store().LoadDHCPHistory()
	if len(loaded.Entries) != 2 || loaded.Entries[0].Count != 2 || loaded.Entries[0].Server != "192.168.1.254" ||
		!loaded.Entries[0].ExpiresAt.Equal(expires) || loaded.Entries[0].GUID != "G-ABC" {
		t.Errorf("saved collection = %+v", loaded.Entries)
	}
}

// TestDHCPHistoryLargeDataWithEnhancements renders the window with 10000
// entries: the first frame and a merged frame stay fast, only one page of
// rows is drawn, and filtering by the new fields works on the index.
func TestDHCPHistoryLargeDataWithEnhancements(t *testing.T) {
	app := newTestApp(t)
	app.dhcpHistory.SetLimit(0, true)
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	for i := 0; i < 10000; i++ {
		e := recordAt("网卡"+strconv.Itoa(i%4), "10."+strconv.Itoa(i/256)+"."+strconv.Itoa(i%256)+".7", base.Add(time.Duration(i)*time.Second))
		e.GUID = "G-" + strconv.Itoa(i%4)
		e.Server = "192.168.1.254"
		app.dhcpHistory.Record(e, true)
	}
	start := time.Now()
	tt := ui.NewTester(app.DHCPHistoryView, 920, 620)
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("first frame with 10000 entries took %v", d)
	}
	if len(tt.Texts()) > 2500 {
		t.Errorf("the frame draws %d texts: more than one page", len(tt.Texts()))
	}
	start = time.Now()
	app.DHCPHist.MergeSameConfig = true
	tt.Frame()
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("merged frame with 10000 entries took %v", d)
	}
	if !tt.HasText("合并为 10000 组") {
		t.Errorf("merged header over 10000 records: %v", tt.Texts()[:3])
	}
	app.DHCPHist.Query = "192.168.1.254"
	start = time.Now()
	tt.Frame()
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("server search frame took %v", d)
	}
	if !tt.HasText("筛选出 10000 条") {
		t.Errorf("server search did not match the records: %v", tt.Texts()[:3])
	}
}
