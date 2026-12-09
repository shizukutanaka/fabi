package main

import (
	"io"
	"net"
	"strings"
	"testing"
)

// seedVerifiedSavings builds the report/doctor scenario: scan 1 finds
// a 5 GB model, doctor flags it for removal, scan 2 re-scans. When
// brokenLatest is true, the model's row in scan 2 is broken JSON —
// the model may still be on disk; only its record is unreadable.
func seedVerifiedSavings(t *testing.T, brokenLatest bool) {
	t.Helper()
	l := testLedger(t)
	insertPayload(t, l, 1000, "scan.started", `{"goos":"linux"}`)
	insertPayload(t, l, 1001, "resource.found", `{"kind":"model","name":"bigone","size_bytes":5000000000,"scan":1000}`)
	insertPayload(t, l, 1002, "resource.found", `{"kind":"tool","name":"alpha","scan":1000}`)
	insertPayload(t, l, 1500, "doctor.recommendation", `{"class":"remove","target":"bigone","detail":"dup","confidence":"high","reclaim_bytes":5000000000}`)
	insertPayload(t, l, 2000, "scan.started", `{"goos":"linux"}`)
	insertPayload(t, l, 2001, "resource.found", `{"kind":"tool","name":"alpha","scan":2000}`)
	if brokenLatest {
		insertPayload(t, l, 2002, "resource.found", `{broken`)
	}
}

// While the latest scan has unreadable rows, absence there proves
// nothing: report must not claim verified savings, in text or JSON.
func TestReportSuspendsVerifiedSavingsWhenLatestScanUnreadable(t *testing.T) {
	seedVerifiedSavings(t, true)

	jsonOut = false
	stdout, stderr := captureBoth(t, func() { runReport() })
	if strings.Contains(stdout, "VERIFIED:") || strings.Contains(stdout, "reclaimed, verified") {
		t.Fatalf("report claims verified savings from an unreadable scan:\n%s", stdout)
	}
	if !strings.Contains(stdout, "verified: suspended") {
		t.Fatalf("report text lacks the suspended-verification line:\n%s", stdout)
	}
	if !strings.Contains(stderr, "1 resource.found") {
		t.Fatalf("report stderr does not report the excluded rows:\n%s", stderr)
	}

	defer func() { jsonOut = false }()
	jsonOut = true
	stdout, _ = captureBoth(t, func() { runReport() })
	for _, want := range []string{
		`"unreadable_findings": 1`,
		`"verified_count": 0`,
		`"verified_savings": 0`,
		`"verified_reclaim": 0`,
	} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("report --json lacks %s:\n%s", want, stdout)
		}
	}
}

// Control: with a clean latest scan where the model is genuinely
// absent, the same history still earns the verified claim.
func TestReportVerifiesSavingsWhenLatestScanClean(t *testing.T) {
	seedVerifiedSavings(t, false)

	defer func() { jsonOut = false }()
	jsonOut = true
	stdout, _ := captureBoth(t, func() { runReport() })
	if !strings.Contains(stdout, `"verified_count": 1`) ||
		!strings.Contains(stdout, `"verified_savings": 5000000000`) {
		t.Fatalf("clean scan should verify the savings:\n%s", stdout)
	}
	if strings.Contains(stdout, "unreadable_findings") {
		t.Fatalf("clean scan must not report unreadable rows:\n%s", stdout)
	}
}

func TestDoctorReportsUnreadableFindings(t *testing.T) {
	seedVerifiedSavings(t, true)

	jsonOut = false
	_, stderr := captureBoth(t, func() { runDoctor() })
	if !strings.Contains(stderr, "1 resource.found") {
		t.Fatalf("doctor stderr does not report the excluded rows:\n%s", stderr)
	}

	defer func() { jsonOut = false }()
	jsonOut = true
	stdout, _ := captureBoth(t, func() { runDoctor() })
	if !strings.Contains(stdout, `"unreadable_findings": 1`) {
		t.Fatalf("doctor --json lacks unreadable_findings:\n%s", stdout)
	}
}

// A latest scan whose rows are all unreadable must not read as
// "no findings recorded yet" without the exclusion being reported.
func TestDoctorOnlyUnreadableScanStillReportsExclusion(t *testing.T) {
	l := testLedger(t)
	insertPayload(t, l, 1000, "scan.started", `{"goos":"linux"}`)
	insertPayload(t, l, 1001, "resource.found", `{broken`)
	insertPayload(t, l, 1002, "resource.found", `null`)

	jsonOut = false
	stdout, stderr := captureBoth(t, func() { runDoctor() })
	if !strings.Contains(stdout, "no findings recorded yet") {
		t.Fatalf("expected the empty-findings message:\n%s", stdout)
	}
	if !strings.Contains(stderr, "2 resource.found") {
		t.Fatalf("doctor stderr does not report the excluded rows:\n%s", stderr)
	}
}

func TestServeDiffReportsUnreadableFindings(t *testing.T) {
	seedVerifiedSavings(t, true)

	client, server := net.Pipe()
	done := make(chan struct{})
	go func() {
		serveDiff(server)
		server.Close()
		close(done)
	}()
	out, err := io.ReadAll(client)
	if err != nil {
		t.Fatal(err)
	}
	client.Close()
	<-done
	body := string(out)
	if !strings.Contains(body, `"unreadable_findings":1`) {
		t.Fatalf("serve /diff lacks unreadable_findings:\n%s", body)
	}
}

func TestStatusReportsUnreadableFindings(t *testing.T) {
	seedVerifiedSavings(t, true)

	jsonOut = false
	stdout, _ := captureBoth(t, func() { runStatus() })
	if !strings.Contains(stdout, "| unreadable 1") {
		t.Fatalf("status line lacks the unreadable segment:\n%s", stdout)
	}

	defer func() { jsonOut = false }()
	jsonOut = true
	stdout, _ = captureBoth(t, func() { runStatus() })
	if !strings.Contains(stdout, `"unreadable_findings": 1`) {
		t.Fatalf("status --json lacks unreadable_findings:\n%s", stdout)
	}
}

func TestServeViewsReportUnreadableFindings(t *testing.T) {
	seedVerifiedSavings(t, true)

	if got := statusJSON()["unreadable_findings"]; got != 1 {
		t.Fatalf("serve /status unreadable_findings = %v, want 1", got)
	}
	if got := findingsJSON()["unreadable_findings"]; got != 1 {
		t.Fatalf("serve findings unreadable_findings = %v, want 1", got)
	}
}

func TestTUINotesUnreadableFindings(t *testing.T) {
	l := testLedger(t)
	insertPayload(t, l, 1000, "scan.started", `{"goos":"linux"}`)
	insertPayload(t, l, 1001, "resource.found", `{"kind":"tool","name":"alpha","scan":1000}`)
	insertPayload(t, l, 1002, "resource.found", `{broken`)

	events := localEvents(l.allEvents(), l.importedRanges())
	windows := loadScanWindows(events)
	stdout, _ := captureBoth(t, func() { renderTUI(events, windows) })
	if !strings.Contains(stdout, "1 resource.found row(s)") ||
		!strings.Contains(stdout, "unreadable") {
		t.Fatalf("tui does not note the unreadable rows:\n%s", stdout)
	}
}
