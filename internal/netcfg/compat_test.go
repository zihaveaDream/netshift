package netcfg

import (
	"errors"
	"strings"
	"testing"
)

func TestCheckOSVersion(t *testing.T) {
	rejected := []struct {
		name                string
		major, minor, build uint32
	}{
		{"Windows 7 SP1", 6, 1, 7601},
		{"Windows 8.1", 6, 3, 9600},
		{"Windows 10 1507", 10, 0, 10240},
		{"Windows 10 1511", 10, 0, 10586},
		{"Windows Server 2012 R2", 6, 3, 9600},
	}
	for _, tc := range rejected {
		err := checkOSVersion(tc.major, tc.minor, tc.build)
		if err == nil {
			t.Errorf("%s (%d.%d %d) accepted", tc.name, tc.major, tc.minor, tc.build)
			continue
		}
		for _, want := range []string{"1607", "14393", "Windows Server 2016"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: error %q does not name %q", tc.name, err, want)
			}
		}
		if tc.build == 10586 && !strings.Contains(err.Error(), "10.0 (Build 10586)") {
			t.Errorf("%s: error %q does not show the detected version", tc.name, err)
		}
	}
	accepted := []struct {
		name                string
		major, minor, build uint32
	}{
		{"Windows 10 1607", 10, 0, 14393},
		{"Windows 10 1703", 10, 0, 15063},
		{"Windows 10 1809", 10, 0, 17763},
		{"Windows 10 21H2", 10, 0, 19044},
		{"Windows 10 22H2", 10, 0, 19045},
		{"Windows 11 22H2", 10, 0, 22631},
		{"Windows 11 24H2", 10, 0, 26100},
		{"Windows Server 2016", 10, 0, 14393},
	}
	for _, tc := range accepted {
		if err := checkOSVersion(tc.major, tc.minor, tc.build); err != nil {
			t.Errorf("%s (%d.%d %d) rejected: %v", tc.name, tc.major, tc.minor, tc.build, err)
		}
	}
	if MinWin10Build != 14393 {
		t.Errorf("MinWin10Build = %d, want 14393", MinWin10Build)
	}
}

func TestCheckSystemDLLs(t *testing.T) {
	var loaded []string
	ok := func(name string) error {
		loaded = append(loaded, name)
		return nil
	}
	if err := checkSystemDLLs(ok); err != nil {
		t.Fatalf("all present: %v", err)
	}
	want := []string{"d3d11.dll", "dcomp.dll", "dwrite.dll", "d3dcompiler_47.dll"}
	if strings.Join(loaded, ",") != strings.Join(want, ",") {
		t.Errorf("loaded %v, want %v", loaded, want)
	}

	err := checkSystemDLLs(func(name string) error {
		if name == "dcomp.dll" || name == "dwrite.dll" {
			return errors.New("missing")
		}
		return nil
	})
	if err == nil {
		t.Fatal("missing DLLs accepted")
	}
	for _, name := range []string{"dcomp.dll", "dwrite.dll"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error %q does not name %s", err, name)
		}
	}
	if strings.Contains(err.Error(), "d3d11.dll") {
		t.Errorf("error %q names a DLL that loaded", err)
	}
}

func TestCheckCompatibilityRunsHere(t *testing.T) {
	// The machine running the tests is a supported Windows, or another
	// platform where the check is a no-op: either way it must pass.
	if err := CheckCompatibility(); err != nil {
		t.Errorf("CheckCompatibility = %v on the test machine", err)
	}
	if _, _, _, ok := OSVersionInfo(); !ok {
		t.Log("OSVersionInfo is not available on this platform")
	}
}
