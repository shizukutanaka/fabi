package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadPatternsMergesUserScriptHosts(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FABI_HOME", dir)
	data := []byte(`{
  "exePatterns": ["user-ai-tool.exe"],
  "scriptHosts": ["user-script-host"]
}`)
	if err := os.WriteFile(filepath.Join(dir, "patterns.json"), data, 0644); err != nil {
		t.Fatal(err)
	}

	old := activePatterns
	activePatterns = nil
	defer func() { activePatterns = old }()

	ps := loadPatterns()
	if !hasString(ps.ExePatterns, "user-ai-tool.exe") {
		t.Errorf("user exe pattern missing from merged patterns: %v", ps.ExePatterns)
	}
	if !hasString(ps.ScriptHosts, "user-script-host") {
		t.Errorf("user script host missing from merged patterns: %v", ps.ScriptHosts)
	}
}

func hasString(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}

func TestRunPatternAddRefusesMalformedUserFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FABI_HOME", dir)
	path := filepath.Join(dir, "patterns.json")
	broken := []byte(`{"exePatterns": [`)
	if err := os.WriteFile(path, broken, 0644); err != nil {
		t.Fatal(err)
	}

	stderr := captureStderr(t, func() {
		runPattern([]string{"add", "exe", "x.exe"})
	})

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(broken) {
		t.Fatalf("malformed patterns.json was overwritten\nbefore: %q\nafter:  %q", broken, got)
	}
	if !strings.Contains(stderr, path) || !strings.Contains(stderr, "unexpected end of JSON input") {
		t.Fatalf("warning lacks path or parse error: %q", stderr)
	}
}

func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	fn()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	os.Stderr = old
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	return string(out)
}
