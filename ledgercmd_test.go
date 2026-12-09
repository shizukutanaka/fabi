package main

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
)

func testLedger(t *testing.T) *ledger {
	t.Helper()
	t.Setenv("FABI_HOME", t.TempDir())
	l := openLedger()
	if l.db == nil {
		t.Fatal("test ledger did not open")
	}
	t.Cleanup(l.close)
	return l
}

func jsonlScanner(lines ...string) *bufio.Scanner {
	return bufio.NewScanner(strings.NewReader(strings.Join(lines, "\n") + "\n"))
}

func TestImportJSONLRejectsNonObjectPayloadsAndBadTs(t *testing.T) {
	l := testLedger(t)
	lines := []string{
		`{"ts":1,"kind":"test.event"}`,
		`{"ts":2,"kind":"test.event","payload":123}`,
		`{"ts":3,"kind":"test.event","payload":[1,2]}`,
		`{"ts":4,"kind":"test.event","payload":"text"}`,
		`{"ts":5,"kind":"test.event","payload":null}`,
		`{"ts":6,"kind":"test.event","payload":true}`,
		`{"ts":-5,"kind":"test.event","payload":{"ok":true}}`,
	}
	imported, dup, bad := importJSONL(l, jsonlScanner(lines...), "test")
	if imported != 0 || dup != 0 || bad != len(lines) {
		t.Fatalf("importJSONL = (%d, %d, %d), want (0, 0, %d)", imported, dup, bad, len(lines))
	}
	if got := len(l.events("test.event")); got != 0 {
		t.Fatalf("malformed events were stored: got %d", got)
	}
}

func TestImportJSONLStillImportsObjectPayloadsAndDuplicates(t *testing.T) {
	l := testLedger(t)
	line := `{"ts":123,"kind":"test.event","payload":{"a":1}}`
	imported, dup, bad := importJSONL(l, jsonlScanner(line), "test")
	if imported != 1 || dup != 0 || bad != 0 {
		t.Fatalf("first importJSONL = (%d, %d, %d), want (1, 0, 0)", imported, dup, bad)
	}
	events := l.events("test.event")
	if len(events) != 1 {
		t.Fatalf("stored events = %d, want 1", len(events))
	}
	if events[0].ts != 123 || events[0].payload != `{"a":1}` {
		t.Fatalf("stored event = ts %d payload %q, want ts 123 payload %q", events[0].ts, events[0].payload, `{"a":1}`)
	}
	if got := len(l.events("ledger.imported")); got != 1 {
		t.Fatalf("provenance events = %d, want 1", got)
	}

	imported, dup, bad = importJSONL(l, jsonlScanner(line), "test")
	if imported != 0 || dup != 1 || bad != 0 {
		t.Fatalf("second importJSONL = (%d, %d, %d), want (0, 1, 0)", imported, dup, bad)
	}
}

// captureBoth runs fn with stdout and stderr redirected to pipes and
// returns what was written to each.
func captureBoth(t *testing.T, fn func()) (stdout, stderr string) {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	rOut, wOut, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	rErr, wErr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout, os.Stderr = wOut, wErr
	fn()
	os.Stdout, os.Stderr = oldOut, oldErr
	wOut.Close()
	wErr.Close()
	outB, _ := io.ReadAll(rOut)
	errB, _ := io.ReadAll(rErr)
	return string(outB), string(errB)
}

func insertPayload(t *testing.T, l *ledger, ts int64, kind, payload string) {
	t.Helper()
	if _, err := l.db.Exec("INSERT INTO events (ts, kind, payload) VALUES (?, ?, ?)", ts, kind, payload); err != nil {
		t.Fatalf("insert %s: %v", kind, err)
	}
}

func captureExport(t *testing.T, l *ledger) (stdout, stderr string) {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	rOut, wOut, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	rErr, wErr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout, os.Stderr = wOut, wErr
	ledgerExport(l)
	os.Stdout, os.Stderr = oldOut, oldErr
	wOut.Close()
	wErr.Close()
	outB, _ := io.ReadAll(rOut)
	errB, _ := io.ReadAll(rErr)
	return string(outB), string(errB)
}

func TestExportSkipsNonObjectPayloadsAndReports(t *testing.T) {
	l := testLedger(t)
	rows := []struct {
		ts      int64
		kind    string
		payload string
	}{
		{1000, "test.good", `{"a":1}`},
		{1001, "test.invalid", `{broken`},
		{1002, "test.array", `[1,2]`},
		{1003, "test.null", `null`},
		{1004, "test.empty", ``},
	}
	for _, r := range rows {
		if _, err := l.db.Exec("INSERT INTO events (ts, kind, payload) VALUES (?, ?, ?)", r.ts, r.kind, r.payload); err != nil {
			t.Fatalf("insert %s: %v", r.kind, err)
		}
	}
	stdout, stderr := captureExport(t, l)
	lines := strings.Split(strings.TrimRight(stdout, "\n"), "\n")
	if len(lines) != 1 {
		t.Fatalf("export lines = %d, want 1 (no empty lines): %q", len(lines), stdout)
	}
	if !strings.Contains(lines[0], `"kind":"test.good"`) || !strings.Contains(lines[0], `"payload":{"a":1}`) {
		t.Fatalf("exported line = %q, want the test.good event", lines[0])
	}
	for _, kind := range []string{"test.invalid", "test.array", "test.null", "test.empty"} {
		if !strings.Contains(stderr, "kind="+kind) {
			t.Errorf("stderr does not report skipped %s:\n%s", kind, stderr)
		}
	}
	if !strings.Contains(stderr, "exported 1 of 5 events (4 skipped)") {
		t.Errorf("stderr lacks the incomplete-export summary:\n%s", stderr)
	}
	// What export writes must be fully re-importable: the loss is
	// reported at export time, never discovered later as bad lines.
	l2 := testLedger(t)
	imported, dup, bad := importJSONL(l2, bufio.NewScanner(strings.NewReader(stdout)), "test")
	if imported != 1 || dup != 0 || bad != 0 {
		t.Fatalf("reimport of export = (%d, %d, %d), want (1, 0, 0)", imported, dup, bad)
	}
}

func TestExportAllObjectPayloadsReportsNothing(t *testing.T) {
	l := testLedger(t)
	l.emit("test.one", map[string]any{"a": 1})
	l.emit("test.two", map[string]any{"b": 2})
	stdout, stderr := captureExport(t, l)
	if stderr != "" {
		t.Fatalf("stderr = %q, want empty for a clean export", stderr)
	}
	lines := strings.Split(strings.TrimRight(stdout, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("export lines = %d, want 2: %q", len(lines), stdout)
	}
	for _, ln := range lines {
		if ln == "" {
			t.Fatal("empty line in a clean export")
		}
	}
}

func TestStatsScansByOSCountsEveryScan(t *testing.T) {
	l := testLedger(t)
	payloads := []string{
		`{"goos":"linux"}`, `{"goos":"windows"}`,
		`[1,2]`, `null`, `"text"`, `{broken`, `{"other":1}`, `{"goos":123}`,
	}
	for i, p := range payloads {
		insertPayload(t, l, int64(1000+i), "scan.started", p)
	}

	// Every scan counted exactly once; payloads without a string goos
	// land in "(unknown)" — previously the NULL group scanned as a
	// blank label with count 0, and the malformed row failed the SQL
	// json_extract query so the whole breakdown went empty.
	byOS := scansByOS(l)
	want := map[string]int64{"linux": 1, "windows": 1, "(unknown)": 6}
	if len(byOS) != len(want) {
		t.Fatalf("scansByOS = %v, want %v", byOS, want)
	}
	for k, c := range want {
		if byOS[k] != c {
			t.Fatalf("scansByOS[%q] = %d, want %d (full: %v)", k, byOS[k], c, byOS)
		}
	}

	defer func() { jsonOut = false }()
	jsonOut = true
	out, _ := captureBoth(t, func() { ledgerStats(l) })
	var parsed struct {
		ScansByOS map[string]int64 `json:"scans_by_os"`
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("stats --json did not parse: %v\n%s", err, out)
	}
	if _, ok := parsed.ScansByOS[""]; ok {
		t.Fatalf("scans_by_os has a bogus empty-string key: %v", parsed.ScansByOS)
	}
	if parsed.ScansByOS["(unknown)"] != 6 {
		t.Fatalf("scans_by_os = %v, want (unknown)=6", parsed.ScansByOS)
	}

	jsonOut = false
	out, _ = captureBoth(t, func() { ledgerStats(l) })
	if !strings.Contains(out, "(unknown)") || !strings.Contains(out, "6 scan(s)") {
		t.Fatalf("text stats does not show the unknown bucket:\n%s", out)
	}
	if !strings.Contains(out, "linux") || !strings.Contains(out, "windows") {
		t.Fatalf("text stats lost known OS rows:\n%s", out)
	}
}

func TestTailDisplaysNonObjectPayloadsRaw(t *testing.T) {
	l := testLedger(t)
	insertPayload(t, l, 1000, "test.good", `{"a":1}`)
	insertPayload(t, l, 1001, "test.array", `[1,2]`)
	insertPayload(t, l, 1002, "test.broken", `{broken`)
	insertPayload(t, l, 1003, "test.str", `"hello"`)

	// ledgerTail never interprets payloads — pin that the raw text,
	// broken or not, stays visible in both output modes.
	out, _ := captureBoth(t, func() { ledgerTail(l, "", 10) })
	for _, want := range []string{`{"a":1}`, `[1,2]`, `{broken`, `"hello"`} {
		if !strings.Contains(out, want) {
			t.Errorf("text tail does not show %q:\n%s", want, out)
		}
	}

	defer func() { jsonOut = false }()
	jsonOut = true
	out, _ = captureBoth(t, func() { ledgerTail(l, "", 10) })
	for _, want := range []string{`"payload": "[1,2]"`, `"payload": "{broken"`} {
		if !strings.Contains(out, want) {
			t.Errorf("json tail does not carry %s:\n%s", want, out)
		}
	}
}

func TestImportJSONLScannerErrorCountsAsBad(t *testing.T) {
	l := testLedger(t)
	longLine := `{"ts":1,"kind":"test.event","payload":{"big":"` + strings.Repeat("x", 1024*1024) + `"}}`
	normalLine := `{"ts":2,"kind":"test.event","payload":{"ok":true}}`
	imported, dup, bad := importJSONL(l, jsonlScanner(longLine, normalLine), "test")
	if bad < 1 {
		t.Fatalf("scanner failure was silent: imported=%d dup=%d bad=%d, want bad >= 1", imported, dup, bad)
	}
}
