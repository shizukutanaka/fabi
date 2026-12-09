package main

import (
	"strings"
	"testing"
)

func TestDiffReportsUnreadableFindings(t *testing.T) {
	l := testLedger(t)
	insertPayload(t, l, 1000, "scan.started", `{"goos":"linux"}`)
	insertPayload(t, l, 1001, "resource.found", `{"kind":"tool","name":"alpha","scan":1000}`)
	insertPayload(t, l, 2000, "scan.started", `{"goos":"linux"}`)
	insertPayload(t, l, 2001, "resource.found", `[1,2]`)
	insertPayload(t, l, 2002, "resource.found", `null`)
	insertPayload(t, l, 2003, "resource.found", `{broken`)

	windows := loadScanWindows(localEvents(l.allEvents(), l.importedRanges()))
	if len(windows) != 2 {
		t.Fatalf("windows = %d, want 2", len(windows))
	}
	if len(windows[0].findings) != 1 {
		t.Fatalf("window 0 findings = %d, want 1", len(windows[0].findings))
	}
	// Non-object payloads yield no finding — and a `null` payload must
	// not become a phantom finding with empty kind and name either.
	if len(windows[1].findings) != 0 {
		t.Fatalf("window 1 findings = %d, want 0: %+v", len(windows[1].findings), windows[1].findings)
	}
	if windows[1].unreadable != 3 {
		t.Fatalf("window 1 unreadable = %d, want 3", windows[1].unreadable)
	}

	// The exclusion is reported, so the missing rows are not mistaken
	// for vanished resources.
	jsonOut = false
	_, stderr := captureBoth(t, func() { runDiff(nil) })
	if !strings.Contains(stderr, "3 resource.found") {
		t.Fatalf("diff stderr does not report the excluded rows:\n%s", stderr)
	}

	defer func() { jsonOut = false }()
	jsonOut = true
	stdout, _ := captureBoth(t, func() { runDiff(nil) })
	if !strings.Contains(stdout, `"unreadable_findings": 3`) {
		t.Fatalf("diff --json lacks unreadable_findings:\n%s", stdout)
	}
}
