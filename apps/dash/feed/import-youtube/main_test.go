package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	dir := t.TempDir()
	sources, csv := filepath.Join(dir, "sources.json"), filepath.Join(dir, "subscriptions.csv")
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := run(sources, csv); err == nil || !strings.Contains(err.Error(), "sources.example.json") {
		t.Errorf("no sources file: %v, want how to create it", err)
	}
	write(sources, "[]")
	write(csv, "Channel Id,Channel Url,Channel Title\nUCaaaaaaaaaaaaaaaaaaaaaa,http://x,Google\n")
	for _, want := range []int{1, 0} {
		if added, _, err := run(sources, csv); err != nil || added != want {
			t.Fatalf("added %d, want %d; %v", added, want, err)
		}
	}
	b, err := os.ReadFile(sources)
	if err != nil || !strings.Contains(string(b), `"name": "Google"`) {
		t.Errorf("%s, %v", b, err)
	}
	if info, _ := os.Stat(sources); info.Mode().Perm() != 0o640 {
		t.Errorf("mode %v, want it kept", info.Mode().Perm())
	}
	if files, _ := os.ReadDir(dir); len(files) != 2 {
		t.Errorf("temp file left behind: %v", files)
	}

	write(sources, "broken")
	if _, _, err := run(sources, csv); err == nil {
		t.Error("a broken sources file should fail")
	}
	if b, _ := os.ReadFile(sources); string(b) != "broken" {
		t.Errorf("a failed import changed the file: %s", b)
	}
}
