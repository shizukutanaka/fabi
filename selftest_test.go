package main

import (
	"strings"
	"testing"
)

// The falsification counts used to run in SQL with json_extract: one
// malformed-JSON payload on any row of the queried kind errored the
// whole query, and with the Scan error ignored the count silently
// read as zero evidence. These tests pin the Go-side counting: valid
// evidence still counts, unreadable rows are reported, never poison.

func TestCountSelfEventsSkipsUnreadablePayloads(t *testing.T) {
	l := testLedger(t)
	insertPayload(t, l, 1, "task.executed", `{"ok":true}`)
	insertPayload(t, l, 2, "task.executed", `{"ok":false}`)
	insertPayload(t, l, 3, "task.executed", `{broken`)
	insertPayload(t, l, 4, "task.executed", `[1,2]`)
	insertPayload(t, l, 5, "task.executed", `"text"`)
	insertPayload(t, l, 6, "task.executed", `123`)
	insertPayload(t, l, 7, "task.executed", `null`)
	matched, unreadable := countSelfEvents(l, "task.executed", okField)
	if matched != 1 || unreadable != 5 {
		t.Fatalf("countSelfEvents = (%d matched, %d unreadable), want (1, 5)",
			matched, unreadable)
	}
	// A malformed row of another kind does not leak into this count.
	insertPayload(t, l, 8, "scan.started", `{broken`)
	matched, unreadable = countSelfEvents(l, "task.executed", okField)
	if matched != 1 || unreadable != 5 {
		t.Fatalf("after foreign malformed row: (%d, %d), want (1, 5)",
			matched, unreadable)
	}
}

func TestOkFieldMirrorsSQLSemantics(t *testing.T) {
	cases := []struct {
		payload string
		want    bool
	}{
		{`{"ok":true}`, true},
		{`{"ok":1}`, true},
		{`{"ok":1.0}`, true},
		{`{"ok":"1"}`, false},
		{`{"ok":"true"}`, false},
		{`{"ok":0}`, false},
		{`{"ok":2}`, false},
		{`{"ok":false}`, false},
		{`{}`, false},
	}
	for _, c := range cases {
		p, ok := payloadObject(ledgerEvent{payload: c.payload})
		if !ok {
			t.Fatalf("payloadObject(%s) not an object", c.payload)
		}
		if got := okField(p); got != c.want {
			t.Errorf("okField(%s) = %v, want %v", c.payload, got, c.want)
		}
	}
}

func TestLatestSweepTokSkipsMalformedRows(t *testing.T) {
	l := testLedger(t)
	insertPayload(t, l, 1, "resource.found", `{"kind":"gpu","name":"RTX 4090"}`)
	insertPayload(t, l, 2, "inference.measured", `{"op":"sweep-median","tok_s":42.5}`)
	// A malformed row of the same kind used to poison the SQL query.
	insertPayload(t, l, 3, "inference.measured", `{bad`)
	// The newest sweep-median sample is unreadable as a measurement
	// (tok_s is a string) — the older readable sample is the evidence.
	insertPayload(t, l, 4, "inference.measured", `{"op":"sweep-median","tok_s":"99999"}`)
	// A truncated GPU row must not blank the GPU name either.
	insertPayload(t, l, 5, "resource.found", `{"kind":"gpu",`)
	tok, gpuName, unreadable, found := latestSweepTok(l)
	if !found || tok != 42.5 {
		t.Fatalf("latestSweepTok tok = %v (found %v), want 42.5 (true)", tok, found)
	}
	if gpuName != "RTX 4090" {
		t.Fatalf("gpuName = %q, want %q", gpuName, "RTX 4090")
	}
	if unreadable != 2 {
		t.Fatalf("unreadable = %d, want 2", unreadable)
	}
}

func TestLatestSweepTokNoReadableSample(t *testing.T) {
	l := testLedger(t)
	insertPayload(t, l, 1, "inference.measured", `{bad`)
	insertPayload(t, l, 2, "inference.measured", `{"op":"sweep-median","tok_s":"fast"}`)
	_, _, unreadable, found := latestSweepTok(l)
	if found {
		t.Fatal("found = true, want false (no readable sweep-median sample)")
	}
	if unreadable != 2 {
		t.Fatalf("unreadable = %d, want 2", unreadable)
	}
}

// The three claims below used to read their evidence with inline
// loops that skipped unmarshal failures with a bare continue, so
// unreadable rows vanished from the denominator: a malformed
// doctor.recommendation hid behind "1/1 recs fully resolve" PASS, a
// malformed task.executed hid behind "1/1 executed models real" PASS,
// a truncated resource.found manufactured a ghost FAIL, and a
// malformed probe.completed manufactured a missing-probe FAIL.
// These tests pin the counted-unreadable behavior.

func TestExplainabilityStatsCountsUnreadable(t *testing.T) {
	l := testLedger(t)
	insertPayload(t, l, 1, "scan.started", `{"x":1}`) // id 1: evidence target
	insertPayload(t, l, 2, "doctor.recommendation", `{"evidence_ids":[1]}`)
	insertPayload(t, l, 3, "doctor.recommendation", `{"evidence_ids":[999]}`)
	insertPayload(t, l, 4, "doctor.recommendation", `{broken`)
	insertPayload(t, l, 5, "doctor.recommendation", `[1,2]`)
	insertPayload(t, l, 6, "doctor.recommendation", `{"note":"no evidence"}`)
	withEv, resolved, unreadable := explainabilityStats(l)
	if withEv != 2 || resolved != 1 || unreadable != 2 {
		t.Fatalf("explainabilityStats = (%d, %d, %d), want (2, 1, 2)",
			withEv, resolved, unreadable)
	}
}

func TestExplainabilityVerdict(t *testing.T) {
	cases := []struct {
		name                 string
		withEv, resolved     int64
		unreadable           int64
		wantStatus           string
		wantMeasuredContains string
	}{
		{"no evidence-bearing recs", 0, 0, 0, "UNVERIFIED", "no evidence-bearing"},
		{"no readable recs, some unreadable", 0, 0, 2, "UNVERIFIED", "unreadable"},
		{"all resolve", 2, 2, 0, "PASS", "2/2 recs fully resolve"},
		{"all resolve but one rec unreadable", 2, 2, 1, "UNVERIFIED", "unreadable"},
		{"one dangles", 2, 1, 0, "FAIL", "1/2 recs fully resolve"},
		{"one dangles, some unreadable", 2, 1, 3, "FAIL", "1/2 recs fully resolve"},
	}
	for _, c := range cases {
		measured, status := explainabilityVerdict(c.withEv, c.resolved, c.unreadable)
		if status != c.wantStatus {
			t.Errorf("%s: status = %s, want %s", c.name, status, c.wantStatus)
		}
		if !strings.Contains(measured, c.wantMeasuredContains) {
			t.Errorf("%s: measured = %q, want it to contain %q",
				c.name, measured, c.wantMeasuredContains)
		}
	}
}

func TestExecutedModelStatsCountsUnreadable(t *testing.T) {
	l := testLedger(t)
	insertPayload(t, l, 1, "resource.found", `{"kind":"model","name":"real-model"}`)
	insertPayload(t, l, 2, "resource.found", `{"kind":"model","name":"x-model"`)
	insertPayload(t, l, 3, "resource.found", `{"kind":"gpu","name":"RTX 4090"}`)
	insertPayload(t, l, 4, "task.executed", `{"model":"real-model"}`)
	insertPayload(t, l, 5, "task.executed", `{"model":"ghost-model"}`)
	insertPayload(t, l, 6, "task.executed", `{broken`)
	insertPayload(t, l, 7, "task.executed", `{"ok":true}`)
	total, real, ghosts, unExecuted, unFound := executedModelStats(l)
	if total != 2 || real != 1 || unExecuted != 1 || unFound != 1 {
		t.Fatalf("executedModelStats = (%d total, %d real, %d unExecuted, %d unFound), want (2, 1, 1, 1)",
			total, real, unExecuted, unFound)
	}
	if len(ghosts) != 1 || ghosts[0] != "ghost-model" {
		t.Fatalf("ghosts = %v, want [ghost-model]", ghosts)
	}
}

func TestExecutedModelsVerdict(t *testing.T) {
	cases := []struct {
		name        string
		total, real int64
		ghosts      []string
		unExecuted  int64
		unFound     int64
		wantStatus  string
	}{
		{"no executions", 0, 0, nil, 0, 0, "UNVERIFIED"},
		{"no readable executions, some unreadable", 0, 0, nil, 2, 0, "UNVERIFIED"},
		{"all real", 2, 2, nil, 0, 0, "PASS"},
		{"all real but one execution unreadable", 2, 2, nil, 1, 0, "UNVERIFIED"},
		{"ghost, found set complete", 2, 1, []string{"g"}, 0, 0, "FAIL"},
		{"ghost, finding may be unreadable", 2, 1, []string{"g"}, 0, 1, "UNVERIFIED"},
		{"ghost, executions unreadable but found set complete", 2, 1, []string{"g"}, 1, 0, "FAIL"},
	}
	for _, c := range cases {
		_, status := executedModelsVerdict(c.total, c.real, c.ghosts, c.unExecuted, c.unFound)
		if status != c.wantStatus {
			t.Errorf("%s: status = %s, want %s", c.name, status, c.wantStatus)
		}
	}
}

func TestProbeCompletionCountsUnreadable(t *testing.T) {
	l := testLedger(t)
	insertPayload(t, l, 500, "probe.completed", `{"probe":"models"}`) // before the scan: excluded
	insertPayload(t, l, 1000, "scan.started", `{"x":1}`)
	insertPayload(t, l, 2000, "probe.completed", `{"probe":"process"}`)
	insertPayload(t, l, 2000, "probe.completed", `{"probe":"port"}`)
	insertPayload(t, l, 2000, "probe.completed", `{broken`)
	insertPayload(t, l, 2000, "probe.completed", `{"other":1}`)
	seen, unreadable := probeCompletion(l, 1000)
	if len(seen) != 2 || !seen["process"] || !seen["port"] {
		t.Fatalf("seen = %v, want {process, port}", seen)
	}
	if unreadable != 2 {
		t.Fatalf("unreadable = %d, want 2", unreadable)
	}
}

func TestProbesVerdict(t *testing.T) {
	cases := []struct {
		name       string
		lastScan   int64
		seenCount  int
		missing    int
		unreadable int64
		wantStatus string
	}{
		{"no scan yet", 0, 0, 0, 0, "UNVERIFIED"},
		{"all six seen", 1000, 6, 0, 0, "PASS"},
		{"all six seen, extra rows unreadable", 1000, 6, 0, 2, "PASS"},
		{"one missing, all rows readable", 1000, 5, 1, 0, "FAIL"},
		{"one missing, one row unreadable", 1000, 5, 1, 1, "UNVERIFIED"},
	}
	for _, c := range cases {
		_, status := probesVerdict(c.lastScan, c.seenCount, c.missing, c.unreadable)
		if status != c.wantStatus {
			t.Errorf("%s: status = %s, want %s", c.name, status, c.wantStatus)
		}
	}
}

func TestDenyByDefaultVerdict(t *testing.T) {
	cases := []struct {
		name                               string
		installed                          bool
		authed, lastInstall, lastUninstall int64
		unreadable                         int64
		wantStatus                         string
	}{
		{"launcher + authorized", true, 2, 100, 0, 0, "PASS"},
		{"launcher + authorized + unreadable", true, 1, 100, 0, 3, "PASS"},
		{"launcher, none authorized", true, 0, 0, 0, 0, "FAIL"},
		{"launcher, authorization unreadable", true, 0, 0, 0, 1, "UNVERIFIED"},
		{"lifecycle verified", false, 1, 100, 200, 0, "PASS"},
		{"lifecycle verified despite unreadable", false, 1, 100, 200, 2, "PASS"},
		{"removed outside fabi", false, 1, 200, 100, 0, "UNVERIFIED"},
		{"uninstall may be unreadable", false, 1, 200, 100, 1, "UNVERIFIED"},
		{"nothing installed, nothing authorized", false, 0, 0, 0, 0, "PASS"},
		{"nothing installed, history unreadable", false, 0, 0, 0, 1, "UNVERIFIED"},
	}
	for _, c := range cases {
		_, status := denyByDefaultVerdict(
			c.installed, c.authed, c.lastInstall, c.lastUninstall, c.unreadable)
		if status != c.wantStatus {
			t.Errorf("%s: status = %s, want %s", c.name, status, c.wantStatus)
		}
	}
}

// The verified-savings claim read its doctor.recommendation rows
// with an inline loop that skipped unmarshal failures with a bare
// continue: unreadable recommendations shrank the flagged
// denominator without a trace, and with every row unreadable the
// claim reported "no flagged targets". These tests pin the
// counted-unreadable behavior, including the report-side gate: while
// the latest scan has unreadable findings, absence is not proven
// and the claim must not PASS.

func TestVerifiedSavingsStatsCountsUnreadable(t *testing.T) {
	l := testLedger(t)
	insertPayload(t, l, 1, "doctor.recommendation", `{"target":"gone-model"}`)
	insertPayload(t, l, 2, "doctor.recommendation", `{"target":"still-here"}`)
	insertPayload(t, l, 3, "doctor.recommendation", `{broken`)
	insertPayload(t, l, 4, "doctor.recommendation", `[1,2]`)
	insertPayload(t, l, 5, "doctor.recommendation", `null`)
	insertPayload(t, l, 6, "doctor.recommendation", `{"note":"no target"}`)
	latestKeys := map[string]bool{"still-here": true}
	flagged, verified, unreadable := verifiedSavingsStats(l, latestKeys)
	if flagged != 2 || verified != 1 || unreadable != 3 {
		t.Fatalf("verifiedSavingsStats = (%d, %d, %d), want (2, 1, 3)",
			flagged, verified, unreadable)
	}
}

func TestVerifiedSavingsVerdict(t *testing.T) {
	cases := []struct {
		name                 string
		flagged, verified    int64
		unreadableRecs       int64
		unreadableLatest     int64
		wantStatus           string
		wantMeasuredContains string
	}{
		{"no flagged targets", 0, 0, 0, 0, "UNVERIFIED", "no flagged targets"},
		{"no readable targets, recs unreadable", 0, 0, 2, 0, "UNVERIFIED", "unreadable doctor.recommendation"},
		{"all absent", 2, 2, 0, 0, "PASS", "2 flagged, 2 absent latest"},
		{"one still present", 2, 1, 0, 0, "PASS", "2 flagged, 1 absent latest"},
		{"all absent but a rec is unreadable", 2, 2, 1, 0, "UNVERIFIED", "unreadable doctor.recommendation"},
		{"all absent but latest scan unreadable", 2, 2, 0, 1, "UNVERIFIED", "unreadable resource.found"},
		{"invariant broken", 1, 2, 0, 0, "FAIL", "1 flagged, 2 absent latest"},
		{"invariant broken despite unreadable", 1, 2, 1, 1, "FAIL", "1 flagged, 2 absent latest"},
	}
	for _, c := range cases {
		measured, status := verifiedSavingsVerdict(
			c.flagged, c.verified, c.unreadableRecs, c.unreadableLatest)
		if status != c.wantStatus {
			t.Errorf("%s: status = %s, want %s", c.name, status, c.wantStatus)
		}
		if !strings.Contains(measured, c.wantMeasuredContains) {
			t.Errorf("%s: measured = %q, want it to contain %q",
				c.name, measured, c.wantMeasuredContains)
		}
	}
}
