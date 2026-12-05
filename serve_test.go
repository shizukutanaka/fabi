package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServeRequestAllowed(t *testing.T) {
	cases := []struct {
		name                                  string
		method, path, host, origin, fetchSite string
		want                                  bool
	}{
		{"cli curl", "GET", "/status", "127.0.0.1:11435", "", "", true},
		{"cli localhost", "POST", "/scan", "localhost:11435", "", "", true},
		{"no host (HTTP/1.0)", "GET", "/status", "", "", "", true},
		{"bare loopback host", "GET", "/status", "localhost", "", "", true},
		{"ui fetch same-origin", "GET", "/status", "127.0.0.1:11435", "", "same-origin", true},
		{"ui POST same-origin", "POST", "/unload", "127.0.0.1:11435", "http://127.0.0.1:11435", "same-origin", true},
		{"ui via localhost", "POST", "/scan", "localhost:11435", "http://localhost:11435", "same-origin", true},
		{"typed url", "GET", "/ledger", "127.0.0.1:11435", "", "none", true},
		{"ipv6 loopback", "GET", "/status", "[::1]:11435", "http://[::1]:11435", "same-origin", true},
		{"dns rebinding", "GET", "/ledger", "rebind.evil.example:11435", "", "", false},
		{"rebinding to ui", "GET", "/ui", "rebind.evil.example:11435", "", "", false},
		{"wrong port host", "GET", "/status", "127.0.0.1:8080", "", "", false},
		{"csrf pattern url", "POST", "/pattern", "127.0.0.1:11435", "https://evil.example", "cross-site", false},
		{"csrf no fetch-site", "POST", "/import", "127.0.0.1:11435", "https://evil.example", "", false},
		{"other local port", "POST", "/run", "127.0.0.1:11435", "http://127.0.0.1:3000", "same-site", false},
		{"opaque origin", "POST", "/unload", "127.0.0.1:11435", "null", "cross-site", false},
		{"img tag get", "GET", "/update", "127.0.0.1:11435", "", "cross-site", false},
		{"https origin spoof", "POST", "/scan", "127.0.0.1:11435", "https://127.0.0.1:11435", "", false},
		{"link to ui", "GET", "/ui", "127.0.0.1:11435", "", "cross-site", true},
	}
	for _, c := range cases {
		if got := serveRequestAllowed(c.method, c.path, c.host, c.origin, c.fetchSite); got != c.want {
			t.Errorf("%s: serveRequestAllowed(%q %q host=%q origin=%q site=%q) = %v, want %v",
				c.name, c.method, c.path, c.host, c.origin, c.fetchSite, got, c.want)
		}
	}
}

func TestServePatternPostRefusesMalformedUserFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FABI_HOME", dir)
	path := filepath.Join(dir, "patterns.json")
	broken := []byte(`{"exePatterns": [`)
	if err := os.WriteFile(path, broken, 0644); err != nil {
		t.Fatal(err)
	}

	status, body := callServePattern(t, `{"field":"exe","value":"new.exe"}`, true)

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(broken) {
		t.Fatalf("malformed patterns.json was overwritten\nbefore: %q\nafter:  %q", broken, got)
	}
	if status != 500 {
		t.Fatalf("status = %d, want 500; body %q", status, body)
	}
	if !strings.Contains(body, path) || !strings.Contains(body, "unexpected end of JSON input") {
		t.Fatalf("error lacks path or parse error: %q", body)
	}
}

func TestServePatternGetRefusesMalformedUserFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FABI_HOME", dir)
	path := filepath.Join(dir, "patterns.json")
	broken := []byte(`{"exePatterns": [`)
	if err := os.WriteFile(path, broken, 0644); err != nil {
		t.Fatal(err)
	}

	status, body := callServePattern(t, "", false)

	if status != 500 {
		t.Fatalf("status = %d, want 500; body %q", status, body)
	}
	if strings.Contains(body, "user_patterns") {
		t.Fatalf("malformed file was presented as an empty pattern list: %q", body)
	}
	if !strings.Contains(body, path) || !strings.Contains(body, "unexpected end of JSON input") {
		t.Fatalf("error lacks path or parse error: %q", body)
	}
}

func TestServePatternPostAddsToValidUserFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FABI_HOME", dir)
	path := filepath.Join(dir, "patterns.json")
	initial := []byte(`{"exePatterns":["existing.exe"]}`)
	if err := os.WriteFile(path, initial, 0644); err != nil {
		t.Fatal(err)
	}

	status, body := callServePattern(t, `{"field":"exe","value":"new.exe"}`, true)

	if status != 200 {
		t.Fatalf("status = %d, want 200; body %q", status, body)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got patternSet
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("written patterns.json is invalid: %v\n%s", err, b)
	}
	if !hasString(got.ExePatterns, "existing.exe") || !hasString(got.ExePatterns, "new.exe") {
		t.Fatalf("written exe patterns = %v, want existing.exe and new.exe", got.ExePatterns)
	}
}

func TestServePatternPostInstallFailure(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FABI_HOME", dir)
	path := filepath.Join(dir, "patterns.json")
	initial := []byte(`{"exePatterns":["existing.exe"]}`)
	if err := os.WriteFile(path, initial, 0644); err != nil {
		t.Fatal(err)
	}

	status, body := callServePattern(t, `{"url":"http://127.0.0.1:1/patterns.json"}`, true)

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(initial) {
		t.Fatalf("patterns.json changed after failed install\nbefore: %q\nafter:  %q", initial, got)
	}
	if status != 500 {
		t.Fatalf("status = %d, want 500; body %q", status, body)
	}
	if strings.Contains(body, "installed") {
		t.Fatalf("failed install response claims success: %q", body)
	}
	var resp struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		t.Fatalf("error response is not JSON: %v; body %q", err, body)
	}
	if resp.Error == "" {
		t.Fatalf("failed install response has an empty error: %q", body)
	}
}

func TestAddPatternFieldRejectsInvalidElements(t *testing.T) {
	cases := []struct {
		name  string
		field string
		value string
	}{
		{"empty exe", "exe", ""},
		{"blank exe", "exe", " \t"},
		{"port zero", "port", "svc:0"},
		{"port negative", "port", "svc:-5"},
		{"port too high", "port", "svc:65536"},
		{"port without name", "port", ":9000"},
		{"port blank name", "port", "  :9000"},
	}
	for _, c := range cases {
		var user patternSet
		if err := addPatternField(&user, c.field, c.value); err == nil {
			t.Errorf("%s: addPatternField(%q, %q) accepted an invalid element", c.name, c.field, c.value)
		}
	}

	var user patternSet
	if err := addPatternField(&user, "port", "svc:65535"); err != nil {
		t.Fatalf("valid upper-bound port rejected: %v", err)
	}
	if !hasPort(user.Ports, "svc", 65535) {
		t.Fatalf("valid port was not added: %v", user.Ports)
	}
}

func TestServePatternPostRejectsEmptyValues(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FABI_HOME", dir)
	path := filepath.Join(dir, "patterns.json")

	bodies := []string{
		`{"field":"exe","value":""}`,
		`{"field":"exe","value":" \t"}`,
		`{"field":"exe","value":null}`,
	}
	for _, reqBody := range bodies {
		status, body := callServePattern(t, reqBody, true)
		if status != 400 {
			t.Fatalf("%s: status = %d, want 400; body %q", reqBody, status, body)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("patterns.json exists after rejected adds: %v", err)
	}
}

func callServePattern(t *testing.T, body string, write bool) (int, string) {
	t.Helper()
	client, server := net.Pipe()
	done := make(chan struct{})
	go func() {
		servePattern(server, body, "", write)
		server.Close()
		close(done)
	}()
	out, err := io.ReadAll(client)
	if err != nil {
		t.Fatal(err)
	}
	client.Close()
	<-done

	head, respBody, ok := strings.Cut(string(out), "\r\n\r\n")
	if !ok {
		t.Fatalf("malformed HTTP response: %q", out)
	}
	statusLine, _, _ := strings.Cut(head, "\r\n")
	var status int
	if _, err := fmt.Sscanf(statusLine, "HTTP/1.1 %d", &status); err != nil {
		t.Fatalf("malformed HTTP status line %q: %v", statusLine, err)
	}
	return status, respBody
}
