package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestVersionMetadata(t *testing.T) {
	read := func(path string) []byte {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	var data struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(read("mygo.json"), &data); err != nil {
		t.Fatal(err)
	}
	if data.Version != version {
		t.Errorf("mygo.json version = %q, application = %q", data.Version, version)
	}
	for _, path := range []string{"README.md", "README_en.md"} {
		body := string(read(path))
		for _, want := range []string{
			"badge/version-v" + version + "-",
			"netshift-v" + version + ".exe",
			"netshift-setup-v" + version + "-amd64.exe",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: missing %q", path, want)
			}
		}
	}
	if !strings.Contains(string(read("CHANGELOG.md")), "## [v"+version+"]") {
		t.Errorf("CHANGELOG.md: missing version %s", version)
	}
}
