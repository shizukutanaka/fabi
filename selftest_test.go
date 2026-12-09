package main

import "testing"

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
