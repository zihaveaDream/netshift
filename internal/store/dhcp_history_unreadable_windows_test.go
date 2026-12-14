//go:build windows

package store

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"netshift/internal/model"
)

// TestLoadDHCPHistoryUnreadableIsNotOverwritten is the protection of a file
// the app could not read, as when another program holds it locked at
// startup: the app starts with an empty history, nothing overwrites the file
// while it stays unreadable, nor after it is released until a load has read
// it, and once it has, saves go through.
func TestLoadDHCPHistoryUnreadableIsNotOverwritten(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	raw := []byte("\xEF\xBB\xBF{\"limit\": 50, \"entries\": [{\"adapter\": \"以太网\", \"ip\": \"192.168.1.33\", \"source\": \"自动检测\"}]}")
	if err := os.WriteFile(s.DHCPHistoryPath(), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	// Held with no sharing at all, as a program that locks the file does.
	p, err := windows.UTF16PtrFromString(s.DHCPHistoryPath())
	if err != nil {
		t.Fatal(err)
	}
	held, err := windows.CreateFile(p, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.LoadDHCPHistory()
	if err == nil || !strings.Contains(err.Error(), "无法读取") || !strings.Contains(err.Error(), "不会写入") {
		t.Fatalf("load error = %v, want it to say the file could not be read and is not written", err)
	}
	if h.Limit != 50 || len(h.Entries) != 0 {
		t.Errorf("an unreadable file yielded %+v, want the default empty history", h)
	}
	// Nothing writes over it while it is unreadable.
	h.Record(model.DHCPHistoryEntry{Adapter: "WLAN", IP: "10.0.0.9", At: time.Now()}, true)
	if err := s.SaveDHCPHistory(h); err == nil || !strings.Contains(err.Error(), "无法读取") || !strings.Contains(err.Error(), "已阻止") {
		t.Fatalf("save over an unreadable file = %v, want it refused", err)
	}
	if s.writes != 0 {
		t.Errorf("%d writes went through", s.writes)
	}
	// Released: the file is still not overwritten until a load has read it.
	windows.CloseHandle(held)
	if err := s.SaveDHCPHistory(h); err == nil || !strings.Contains(err.Error(), "重启") {
		t.Fatalf("save after the release = %v, want it refused until a load reads the file", err)
	}
	if got, err := os.ReadFile(s.DHCPHistoryPath()); err != nil || !bytes.Equal(got, raw) {
		t.Errorf("the unreadable file changed: %v", err)
	}
	// A file that is gone is nothing to protect any more.
	if err := os.Remove(s.DHCPHistoryPath()); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveDHCPHistory(h); err != nil {
		t.Fatalf("save after the file vanished: %v", err)
	}
	// Read again (as a restart does): saves are allowed, the loaded file
	// and the new record together.
	s2 := New(dir)
	loaded, err := s2.LoadDHCPHistory()
	if err != nil || len(loaded.Entries) != 1 || loaded.Entries[0].IP != "10.0.0.9" {
		t.Fatalf("load after the release = %+v, %v", loaded, err)
	}
	if err := s2.SaveDHCPHistory(loaded); err != nil {
		t.Fatalf("save after a good load: %v", err)
	}
}

// TestLoadDHCPHistoryUnreadableThenReleased checks the release path on its
// own: once a load reads the file, the store that could not read it writes
// again, on top of what was read.
func TestLoadDHCPHistoryUnreadableThenReleased(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	raw := []byte(`{"limit": 50, "entries": [{"adapter": "以太网", "ip": "192.168.1.33"}]}`)
	if err := os.WriteFile(s.DHCPHistoryPath(), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := windows.UTF16PtrFromString(s.DHCPHistoryPath())
	if err != nil {
		t.Fatal(err)
	}
	held, err := windows.CreateFile(p, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadDHCPHistory(); err == nil {
		windows.CloseHandle(held)
		t.Fatal("the locked file loaded without an error")
	}
	windows.CloseHandle(held)
	loaded, err := s.LoadDHCPHistory()
	if err != nil || len(loaded.Entries) != 1 || loaded.Entries[0].IP != "192.168.1.33" {
		t.Fatalf("load after the release = %+v, %v", loaded, err)
	}
	loaded.Record(model.DHCPHistoryEntry{Adapter: "WLAN", IP: "10.0.0.9", At: time.Now()}, true)
	if err := s.SaveDHCPHistory(loaded); err != nil {
		t.Fatalf("save after a good load: %v", err)
	}
	if got, _ := s.LoadDHCPHistory(); len(got.Entries) != 2 {
		t.Errorf("file = %+v", got.Entries)
	}
}
