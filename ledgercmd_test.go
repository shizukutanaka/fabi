package main

import (
	"bufio"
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

func TestImportJSONLScannerErrorCountsAsBad(t *testing.T) {
	l := testLedger(t)
	longLine := `{"ts":1,"kind":"test.event","payload":{"big":"` + strings.Repeat("x", 1024*1024) + `"}}`
	normalLine := `{"ts":2,"kind":"test.event","payload":{"ok":true}}`
	imported, dup, bad := importJSONL(l, jsonlScanner(longLine, normalLine), "test")
	if bad < 1 {
		t.Fatalf("scanner failure was silent: imported=%d dup=%d bad=%d, want bad >= 1", imported, dup, bad)
	}
}
