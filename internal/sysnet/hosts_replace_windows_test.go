//go:build windows

package sysnet

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestHostsReplaceFileWReportsMergeFailureAndUsesFlagsZero injects a failure
// of the native ReplaceFileW replacement: flags must be 0 (never ignore ACL
// merge errors), the source and draft stay intact, the temp is cleaned, and a
// later un-injected save succeeds through the real ReplaceFileW.
func TestHostsReplaceFileWReportsMergeFailureAndUsesFlagsZero(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	raw0 := "127.0.0.1 localhost\r\n"
	if err := os.WriteFile(path, []byte(raw0), 0o644); err != nil {
		t.Fatal(err)
	}
	hf, err := LoadHosts(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := hf.Add("10.0.0.5", "api.local", "项目：社保"); err != nil {
		t.Fatal(err)
	}
	origReplace := hostsReplaceFile
	var gotReplaced, gotReplacement string
	var gotFlags uint32
	hostsReplaceFile = func(replaced, replacement string, flags uint32) error {
		gotReplaced, gotReplacement, gotFlags = replaced, replacement, flags
		if _, err := os.Stat(replacement); err != nil {
			t.Errorf("replacement temp missing during native replace: %v", err)
		}
		return errors.New("模拟 ACL 合并失败")
	}
	err = hf.Save()
	hostsReplaceFile = origReplace
	if err == nil || !strings.Contains(err.Error(), "模拟 ACL 合并失败") {
		t.Fatalf("Save with failing native replace = %v, want merge failure", err)
	}
	if gotFlags != 0 {
		t.Errorf("ReplaceFileW flags = %d, want 0 (never ignore merge errors)", gotFlags)
	}
	if gotReplaced != path {
		t.Errorf("ReplaceFileW replaced = %q, want %q", gotReplaced, path)
	}
	if !strings.HasPrefix(filepath.Base(gotReplacement), ".netshift-hosts-") {
		t.Errorf("ReplaceFileW replacement temp = %q", gotReplacement)
	}
	if got, _ := os.ReadFile(path); string(got) != raw0 {
		t.Errorf("source changed after native replace failure: %q", got)
	}
	if len(hf.Entries) != 2 || !hf.Dirty() {
		t.Errorf("draft lost after native replace failure: %+v", hf.Entries)
	}
	if temps := hostsTempFiles(t, dir); len(temps) != 0 {
		t.Errorf("native replace failure left temp: %v", temps)
	}
	// Without the injected failure the real ReplaceFileW replaces the target.
	if err := hf.Save(); err != nil {
		t.Fatalf("subsequent real ReplaceFileW save failed: %v", err)
	}
	if got, _ := os.ReadFile(path); !strings.Contains(string(got), "api.local") {
		t.Errorf("real native replace did not publish content: %q", got)
	}
	if temps := hostsTempFiles(t, dir); len(temps) != 0 {
		t.Errorf("successful native replace left temp: %v", temps)
	}
}

// TestHostsNewTargetUsesExclusiveMove checks a missing target is created via
// the exclusive move primitive (no overwrite), preserving the no-replace
// semantics for a new file.
func TestHostsNewTargetUsesExclusiveMove(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts-new")
	hf := ParseHosts(path, "127.0.0.1 localhost\r\n")
	origMove := hostsMoveFileExclusive
	calls := 0
	hostsMoveFileExclusive = func(from, to string) error {
		calls++
		if to != path {
			t.Errorf("move target = %q, want %q", to, path)
		}
		return origMove(from, to)
	}
	defer func() { hostsMoveFileExclusive = origMove }()
	if err := hf.Save(); err != nil {
		t.Fatalf("save new hosts: %v", err)
	}
	if calls != 1 {
		t.Errorf("exclusive move calls = %d, want 1", calls)
	}
	if got, _ := os.ReadFile(path); !strings.Contains(string(got), "localhost") {
		t.Errorf("new target content = %q", got)
	}
	if temps := hostsTempFiles(t, dir); len(temps) != 0 {
		t.Errorf("new target save left temp: %v", temps)
	}
}

// TestHostsNewTargetRaceIsNotOverwritten has the target appear in the tiny
// window before the exclusive move: the appeared file must be kept, the temp
// cleaned and the draft preserved.
func TestHostsNewTargetRaceIsNotOverwritten(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts-race")
	hf := ParseHosts(path, "127.0.0.1 localhost\r\n")
	if err := hf.Add("10.0.0.5", "api.local", ""); err != nil {
		t.Fatal(err)
	}
	origMove := hostsMoveFileExclusive
	hostsMoveFileExclusive = func(from, to string) error {
		if err := os.WriteFile(to, []byte("raced-new-target"), 0o644); err != nil {
			t.Errorf("create raced target: %v", err)
		}
		return origMove(from, to)
	}
	defer func() { hostsMoveFileExclusive = origMove }()
	if err := hf.Save(); err == nil {
		t.Fatal("exclusive move overwrote a target that appeared")
	}
	if got, _ := os.ReadFile(path); string(got) != "raced-new-target" {
		t.Errorf("raced target was overwritten: %q", got)
	}
	if len(hf.Entries) != 2 || !hf.Dirty() {
		t.Errorf("draft lost after new-target race: %+v", hf.Entries)
	}
	if temps := hostsTempFiles(t, dir); len(temps) != 0 {
		t.Errorf("new-target race left temp: %v", temps)
	}
}
