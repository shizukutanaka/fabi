package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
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

func hasPort(xs []portTarget, name string, port int) bool {
	for _, x := range xs {
		if x.Name == name && x.Port == port {
			return true
		}
	}
	return false
}

func TestInvalidUserPatternElementsAreDropped(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FABI_HOME", dir)
	path := filepath.Join(dir, "patterns.json")
	data := []byte(`{
  "exePatterns": ["user-ai-tool.exe", null, " ", "\t"],
  "cmdPatterns": [null, "user-cmd"],
  "scriptHosts": [""],
  "scanDirs": [" "],
  "modelRoots": [null],
  "pkgAITools": [""],
  "pkgRuntimes": ["\n"],
  "ports": [
    {"name":"user-service","port":12345},
    {"name":"too-high","port":65536},
    {"name":"zero","port":0},
    {"name":"negative","port":-5},
    {"name":"","port":8080},
    {"name":"   ","port":8081}
  ]
}`)
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}

	old := activePatterns
	activePatterns = nil
	defer func() { activePatterns = old }()

	assertNoBlankStrings := func(name string, xs []string) {
		t.Helper()
		for _, x := range xs {
			if strings.TrimSpace(x) == "" {
				t.Errorf("%s still contains a blank pattern: %q", name, xs)
			}
		}
	}
	assertValidPatternSet := func(name string, ps patternSet) {
		t.Helper()
		assertNoBlankStrings(name+".exePatterns", ps.ExePatterns)
		assertNoBlankStrings(name+".cmdPatterns", ps.CmdPatterns)
		assertNoBlankStrings(name+".scriptHosts", ps.ScriptHosts)
		assertNoBlankStrings(name+".scanDirs", ps.ScanDirs)
		assertNoBlankStrings(name+".modelRoots", ps.ModelRoots)
		assertNoBlankStrings(name+".pkgAITools", ps.PkgAITools)
		assertNoBlankStrings(name+".pkgRuntimes", ps.PkgRuntimes)
		for _, p := range ps.Ports {
			if p.Port < 1 || p.Port > 65535 || strings.TrimSpace(p.Name) == "" {
				t.Errorf("%s.ports still contains an invalid target: %+v", name, p)
			}
		}
	}

	var merged *patternSet
	stderr := captureStderr(t, func() {
		merged = loadPatterns()
	})

	if !hasString(merged.ExePatterns, "user-ai-tool.exe") || !hasString(merged.CmdPatterns, "user-cmd") {
		t.Fatalf("valid user patterns missing after normalization: exe=%v cmd=%v", merged.ExePatterns, merged.CmdPatterns)
	}
	if !hasPort(merged.Ports, "user-service", 12345) {
		t.Fatalf("valid user port missing after normalization: %v", merged.Ports)
	}
	assertValidPatternSet("merged", *merged)
	if !strings.Contains(stderr, path) || !strings.Contains(stderr, "invalid pattern element") {
		t.Fatalf("normalization warning lacks path or reason: %q", stderr)
	}

	var user patternSet
	var readErr error
	stderr = captureStderr(t, func() {
		user, readErr = readUserPatterns(path)
	})
	if readErr != nil {
		t.Fatal(readErr)
	}
	assertValidPatternSet("user", user)
	if !strings.Contains(stderr, path) || !strings.Contains(stderr, "invalid pattern element") {
		t.Fatalf("readUserPatterns warning lacks path or reason: %q", stderr)
	}
}

func TestUnknownUserPatternFieldsAreSurfaced(t *testing.T) {
	tests := []struct {
		name    string
		data    string
		unknown string
	}{
		{
			name: "top-level typo",
			data: `{
  "exePattern": ["typo-user-ai-tool.exe"],
  "cmdPatterns": ["valid-cmd-should-not-merge"]
}`,
			unknown: `"exePattern"`,
		},
		{
			name: "nested port typo",
			data: `{
  "cmdPatterns": ["valid-cmd-should-not-merge"],
  "ports": [{"name":"user-service","port":12345,"porrt":12346}]
}`,
			unknown: `"porrt"`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("FABI_HOME", dir)
			path := filepath.Join(dir, "patterns.json")
			if err := os.WriteFile(path, []byte(tc.data), 0644); err != nil {
				t.Fatal(err)
			}

			old := activePatterns
			activePatterns = nil
			defer func() { activePatterns = old }()

			var merged *patternSet
			stderr := captureStderr(t, func() {
				merged = loadPatterns()
			})
			if hasString(merged.CmdPatterns, "valid-cmd-should-not-merge") {
				t.Fatalf("user patterns from a file with an unknown field were merged: %v", merged.CmdPatterns)
			}
			if !strings.Contains(stderr, path) || !strings.Contains(stderr, "malformed") || !strings.Contains(stderr, tc.unknown) {
				t.Fatalf("unknown field was not surfaced in loadPatterns warning: %q", stderr)
			}

			if _, err := readUserPatterns(path); err == nil {
				t.Fatal("readUserPatterns accepted a file with an unknown field")
			} else if !strings.Contains(err.Error(), "unknown field") || !strings.Contains(err.Error(), tc.unknown) {
				t.Fatalf("readUserPatterns error does not identify the unknown field: %v", err)
			}
		})
	}
}

func TestKnownUserPatternFieldsStillLoad(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FABI_HOME", dir)
	path := filepath.Join(dir, "patterns.json")
	data := []byte(`{
  "exePatterns": ["known-user-ai-tool.exe"],
  "cmdPatterns": ["known-user-cmd"],
  "scriptHosts": ["known-user-script-host"],
  "ports": [{"name":"known-user-service","port":12345}],
  "scanDirs": ["known-user-scan-dir"],
  "modelRoots": ["known-user-model-root"],
  "pkgAITools": ["known-user-ai-package"],
  "pkgRuntimes": ["known-user-runtime"]
}`)
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}

	old := activePatterns
	activePatterns = nil
	defer func() { activePatterns = old }()

	merged := loadPatterns()
	if !hasString(merged.ExePatterns, "known-user-ai-tool.exe") ||
		!hasString(merged.CmdPatterns, "known-user-cmd") ||
		!hasString(merged.ScriptHosts, "known-user-script-host") ||
		!hasString(merged.ScanDirs, "known-user-scan-dir") ||
		!hasString(merged.ModelRoots, "known-user-model-root") ||
		!hasString(merged.PkgAITools, "known-user-ai-package") ||
		!hasString(merged.PkgRuntimes, "known-user-runtime") ||
		!hasPort(merged.Ports, "known-user-service", 12345) {
		t.Fatalf("known user pattern fields were not merged: %+v", merged)
	}

	var user patternSet
	var readErr error
	stderr := captureStderr(t, func() {
		user, readErr = readUserPatterns(path)
	})
	if readErr != nil {
		t.Fatal(readErr)
	}
	if stderr != "" {
		t.Fatalf("valid user patterns produced a warning: %q", stderr)
	}
	if !hasString(user.ExePatterns, "known-user-ai-tool.exe") || !hasPort(user.Ports, "known-user-service", 12345) {
		t.Fatalf("readUserPatterns dropped valid fields: %+v", user)
	}
}

func TestInstallPatternPackMergesOnlyValidElements(t *testing.T) {
	dir := t.TempDir()
	mixed := `{
  "exePatterns": ["pack-ai-tool.exe", null, " "],
  "cmdPatterns": ["pack-cmd", null],
  "scriptHosts": [" "],
  "scanDirs": [""],
  "modelRoots": [null],
  "pkgAITools": [" "],
  "pkgRuntimes": [""],
  "ports": [
    {"name":"pack-service","port":12346},
    {"name":"too-high","port":65536},
    {"name":"","port":1}
  ]
}`
	invalidOnly := `{"exePatterns":[null," "],"ports":[{"name":"bad","port":0}]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/invalid" {
			_, _ = io.WriteString(w, invalidOnly)
			return
		}
		_, _ = io.WriteString(w, mixed)
	}))
	defer server.Close()

	path := filepath.Join(dir, "patterns.json")
	var user patternSet
	var installErr error
	stderr := captureStderr(t, func() {
		installErr = installPatternPack(server.URL+"/mixed", path, &user)
	})
	if installErr != nil {
		t.Fatal(installErr)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got patternSet
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("installed patterns.json is invalid: %v\n%s", err, b)
	}
	if len(got.ExePatterns) != 1 || got.ExePatterns[0] != "pack-ai-tool.exe" ||
		len(got.CmdPatterns) != 1 || got.CmdPatterns[0] != "pack-cmd" {
		t.Fatalf("invalid string elements were installed: %s", b)
	}
	if len(got.Ports) != 1 || got.Ports[0].Name != "pack-service" || got.Ports[0].Port != 12346 {
		t.Fatalf("invalid ports were installed: %s", b)
	}
	if len(got.ScriptHosts)+len(got.ScanDirs)+len(got.ModelRoots)+len(got.PkgAITools)+len(got.PkgRuntimes) != 0 {
		t.Fatalf("blank-only lists were installed: %s", b)
	}
	if !strings.Contains(stderr, server.URL+"/mixed") || !strings.Contains(stderr, "invalid pattern element") {
		t.Fatalf("pack normalization warning lacks URL or reason: %q", stderr)
	}

	invalidPath := filepath.Join(dir, "invalid-patterns.json")
	var invalidUser patternSet
	if err := installPatternPack(server.URL+"/invalid", invalidPath, &invalidUser); err == nil {
		t.Fatal("pack with only invalid elements was accepted")
	}
	if _, err := os.Stat(invalidPath); !os.IsNotExist(err) {
		t.Fatalf("invalid-only pack wrote a user file: %v", err)
	}
}

func TestInstallPatternPackRejectsUnknownFields(t *testing.T) {
	tests := []struct {
		name     string
		data     string
		unknown  string
		existing bool
	}{
		{
			name:    "top-level typo",
			data:    `{"exePatternz":["pack-ai-tool.exe"],"cmdPatterns":["should-not-merge"]}`,
			unknown: `"exePatternz"`,
		},
		{
			name:     "nested port typo",
			data:     `{"ports":[{"name":"pack-service","port":12346,"porrt":12347}]}`,
			unknown:  `"porrt"`,
			existing: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, tc.data)
			}))
			defer server.Close()

			dir := t.TempDir()
			path := filepath.Join(dir, "patterns.json")
			var before []byte
			if tc.existing {
				before = []byte(`{"cmdPatterns":["keep-me"]}`)
				if err := os.WriteFile(path, before, 0644); err != nil {
					t.Fatal(err)
				}
			}

			var user patternSet
			err := installPatternPack(server.URL, path, &user)
			if err == nil {
				t.Fatal("pack with an unknown field was accepted")
			}
			if !strings.Contains(err.Error(), tr("pattern.notpack")) || !strings.Contains(err.Error(), tc.unknown) {
				t.Fatalf("error does not identify both pattern.notpack and the unknown field: %v", err)
			}

			if tc.existing {
				after, readErr := os.ReadFile(path)
				if readErr != nil {
					t.Fatal(readErr)
				}
				if string(after) != string(before) {
					t.Fatalf("rejected pack changed the user file\nbefore: %q\nafter:  %q", before, after)
				}
			} else if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
				t.Fatalf("rejected pack wrote a user file: %v", statErr)
			}
		})
	}
}

func TestPatternInstallCLIExitsNonzeroOnFailure(t *testing.T) {
	if os.Getenv("FABI_PATTERN_INSTALL_HELPER") == "1" {
		os.Args = []string{"fabi", "pattern", "install", os.Getenv("FABI_PATTERN_INSTALL_URL")}
		main()
		return
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bad.json":
			_, _ = io.WriteString(w, `{bad json`)
		case "/empty.json":
			_, _ = io.WriteString(w, `{}`)
		default:
			_, _ = io.WriteString(w, `{"exePatterns":["ok.exe"]}`)
		}
	}))
	defer server.Close()

	baseEnv := make([]string, 0, len(os.Environ()))
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "FABI_PATTERN_INSTALL_HELPER=") ||
			strings.HasPrefix(kv, "FABI_PATTERN_INSTALL_URL=") ||
			strings.HasPrefix(kv, "FABI_HOME=") ||
			strings.HasPrefix(kv, "FABI_LANG=") {
			continue
		}
		baseEnv = append(baseEnv, kv)
	}

	tests := []struct {
		name    string
		url     string
		wantOut string
		broken  bool
	}{
		{"invalid url", "not-a-url", "need http(s) URL", false},
		{"fetch failure", "http://127.0.0.1:1/patterns.json", "fetch failed", false},
		{"malformed pack", server.URL + "/bad.json", "not a pattern pack", false},
		{"empty pack", server.URL + "/empty.json", "pack was empty", false},
		{"malformed existing user file", server.URL + "/ok.json", "refusing to overwrite user patterns", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			broken := []byte(`{"exePatterns": [`)
			if tc.broken {
				if err := os.WriteFile(filepath.Join(home, "patterns.json"), broken, 0644); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestPatternInstallCLIExitsNonzeroOnFailure$")
			cmd.Env = append(baseEnv,
				"FABI_PATTERN_INSTALL_HELPER=1",
				"FABI_PATTERN_INSTALL_URL="+tc.url,
				"FABI_HOME="+home,
				"FABI_LANG=en",
			)
			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("failed pattern install exited successfully; output %q", out)
			}
			exitErr, ok := err.(*exec.ExitError)
			if !ok {
				t.Fatalf("helper process failure was not an exit status: %v; output %q", err, out)
			}
			if exitErr.ExitCode() != 1 {
				t.Fatalf("failed pattern install exit code = %d, want 1; output %q", exitErr.ExitCode(), out)
			}
			if !strings.Contains(string(out), tc.wantOut) {
				t.Fatalf("failure output lost the install error %q: %q", tc.wantOut, out)
			}
			got, statErr := os.ReadFile(filepath.Join(home, "patterns.json"))
			if tc.broken {
				if statErr != nil {
					t.Fatal(statErr)
				}
				if string(got) != string(broken) {
					t.Fatalf("failed install changed malformed patterns.json\nbefore: %q\nafter:  %q", broken, got)
				}
			} else if !os.IsNotExist(statErr) {
				t.Fatalf("failed install wrote patterns.json: %v", statErr)
			}
		})
	}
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
