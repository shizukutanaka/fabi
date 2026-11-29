package main

import (
	"os"
	"path/filepath"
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
