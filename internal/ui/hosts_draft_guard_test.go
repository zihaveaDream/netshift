package ui

import (
	"path/filepath"
	"strings"
	"testing"

	"netshift/internal/sysnet"
)

func TestHostsLateRevertStaysDirty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hosts")
	writeHostsSample(t, path, "127.0.0.1 localhost # old\r\n")
	useHostsBoundaries(t, path)
	a := newHostsUIApp()
	if _, ok := a.loadHostsOnly(false); !ok {
		t.Fatal(a.SysNet.HostsErr)
	}
	a.SysNet.Hosts.Entries[0].Comment = "submitted"
	write := hostsSaveFunc
	defer func() { hostsSaveFunc = write }()
	hostsSaveFunc = func(snapshot *sysnet.HostFile) error {
		a.SysNet.Hosts.Entries[0].Comment = "old"
		return write(snapshot)
	}
	a.saveHosts()
	diff := a.SysNet.Hosts.Diff()
	if len(diff) != 1 || !strings.Contains(diff[0].Before, "submitted") || !strings.Contains(diff[0].After, "old") {
		t.Errorf("迟到的撤销未按新磁盘版本生成差异：%+v", diff)
	}
	a.refreshHostsAction()
	if a.SysNet.Hosts.Entries[0].Comment != "old" || !a.hostsDirty() {
		t.Fatal("刷新覆盖了保存期间的新草稿")
	}
}

func TestHostsLateEditRebasesAddedAndRemovedLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hosts")
	writeHostsSample(t, path, "# keep\r\n127.0.0.1 one.test\r\n127.0.0.2 two.test\r\n")
	useHostsBoundaries(t, path)
	a := newHostsUIApp()
	if _, ok := a.loadHostsOnly(false); !ok {
		t.Fatal(a.SysNet.HostsErr)
	}
	h := a.SysNet.Hosts
	h.Delete(0)
	if err := h.Add("192.0.2.3", "three.test", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Add("192.0.2.4", "four.test", ""); err != nil {
		t.Fatal(err)
	}
	write := hostsSaveFunc
	defer func() { hostsSaveFunc = write }()
	hostsSaveFunc = func(snapshot *sysnet.HostFile) error {
		h.Delete(1)
		h.Entries[1].Comment = "changed"
		if err := h.Add("192.0.2.5", "five.test", ""); err != nil {
			return err
		}
		return write(snapshot)
	}
	a.saveHosts()
	diff := a.SysNet.Hosts.Diff()
	if len(diff) != 3 || diff[0].Kind != sysnet.DiffRemoved || !strings.Contains(diff[0].Before, "three.test") || diff[1].Kind != sysnet.DiffModified || !strings.Contains(diff[1].After, "changed") || diff[2].Kind != sysnet.DiffAdded {
		t.Errorf("新增行身份混淆：%+v", diff)
	}
}
