package main

import "testing"

func TestLoadScanWindowsNoScanStartedValidFinding(t *testing.T) {
	events := []ledgerEvent{
		{id: 1, ts: 1001, kind: "resource.found", payload: `{"kind":"tool","name":"alpha"}`},
	}

	windows := loadScanWindows(events)
	if len(windows) != 0 {
		t.Fatalf("windows = %d, want 0", len(windows))
	}
}

func TestLoadScanWindowsNoScanStartedBrokenFinding(t *testing.T) {
	events := []ledgerEvent{
		{id: 1, ts: 1001, kind: "resource.found", payload: `{broken`},
	}

	windows := loadScanWindows(events)
	if len(windows) != 0 {
		t.Fatalf("windows = %d, want 0", len(windows))
	}
}

func TestLoadScanWindowsPlacesFindingInStartedScan(t *testing.T) {
	events := []ledgerEvent{
		{id: 1, ts: 1000, kind: "scan.started", payload: `{"goos":"linux"}`},
		{id: 2, ts: 1001, kind: "resource.found", payload: `{"kind":"tool","name":"alpha","scan":1000}`},
	}

	windows := loadScanWindows(events)
	if len(windows) != 1 {
		t.Fatalf("windows = %d, want 1", len(windows))
	}
	if len(windows[0].findings) != 1 {
		t.Fatalf("findings = %d, want 1", len(windows[0].findings))
	}
	got := windows[0].findings[0]
	if got.kind != "tool" || got.name != "alpha" {
		t.Fatalf("finding = %#v, want tool alpha", got)
	}
}
