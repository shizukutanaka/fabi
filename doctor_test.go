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

func TestLoadScanWindowsRejectsInvalidSizeBytes(t *testing.T) {
	cases := []struct {
		name    string
		payload string
	}{
		{"negative", `{"kind":"model","name":"bad","size_bytes":-9000,"scan":1000}`},
		{"string", `{"kind":"model","name":"bad","size_bytes":"5000","scan":1000}`},
		{"fractional", `{"kind":"model","name":"bad","size_bytes":1.5,"scan":1000}`},
		{"bool", `{"kind":"model","name":"bad","size_bytes":true,"scan":1000}`},
		{"null", `{"kind":"model","name":"bad","size_bytes":null,"scan":1000}`},
		{"unrepresentable", `{"kind":"model","name":"bad","size_bytes":1e999,"scan":1000}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			events := []ledgerEvent{
				{id: 1, ts: 1000, kind: "scan.started", payload: `{"goos":"linux"}`},
				{id: 2, ts: 1001, kind: "resource.found", payload: tc.payload},
			}

			windows := loadScanWindows(events)
			if len(windows) != 1 {
				t.Fatalf("windows = %d, want 1", len(windows))
			}
			if len(windows[0].findings) != 0 {
				t.Fatalf("findings = %#v, want no finding for invalid size_bytes", windows[0].findings)
			}
			if windows[0].unreadable != 1 {
				t.Fatalf("unreadable = %d, want 1", windows[0].unreadable)
			}
		})
	}
}

func TestLoadScanWindowsRejectsInvalidScanCorrelation(t *testing.T) {
	cases := []struct {
		name    string
		payload string
	}{
		{"fractional", `{"kind":"model","name":"bad","scan":1000.9}`},
		{"negative", `{"kind":"model","name":"bad","scan":-1000}`},
		{"string", `{"kind":"model","name":"bad","scan":"1000"}`},
		{"bool", `{"kind":"model","name":"bad","scan":true}`},
		{"null", `{"kind":"model","name":"bad","scan":null}`},
		{"unrepresentable", `{"kind":"model","name":"bad","scan":1e20}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			events := []ledgerEvent{
				{id: 1, ts: 1000, kind: "scan.started", payload: `{"goos":"linux"}`},
				{id: 2, ts: 1001, kind: "resource.found", payload: tc.payload},
			}

			windows := loadScanWindows(events)
			if len(windows) != 1 {
				t.Fatalf("windows = %d, want 1", len(windows))
			}
			if len(windows[0].findings) != 0 {
				t.Fatalf("findings = %#v, want no finding for invalid scan", windows[0].findings)
			}
			if windows[0].unreadable != 1 {
				t.Fatalf("unreadable = %d, want 1", windows[0].unreadable)
			}
		})
	}
}

func TestLoadScanWindowsInvalidScanUsesTimestampForUnreadableAttribution(t *testing.T) {
	events := []ledgerEvent{
		{id: 1, ts: 100, kind: "scan.started", payload: `{"goos":"linux"}`},
		{id: 2, ts: 200, kind: "scan.started", payload: `{"goos":"linux"}`},
		{id: 3, ts: 250, kind: "resource.found", payload: `{"kind":"tool","name":"correlated","scan":100}`},
		{id: 4, ts: 251, kind: "resource.found", payload: `{"kind":"tool","name":"bad","scan":100.9}`},
		{id: 5, ts: 252, kind: "resource.found", payload: `{"kind":"tool","name":"fallback"}`},
	}

	windows := loadScanWindows(events)
	if len(windows) != 2 {
		t.Fatalf("windows = %d, want 2", len(windows))
	}
	if len(windows[0].findings) != 1 || windows[0].findings[0].name != "correlated" {
		t.Fatalf("window 100 findings = %#v, want only the integer-scan finding", windows[0].findings)
	}
	if windows[0].unreadable != 0 {
		t.Fatalf("window 100 unreadable = %d, want 0", windows[0].unreadable)
	}
	if len(windows[1].findings) != 1 || windows[1].findings[0].name != "fallback" {
		t.Fatalf("window 200 findings = %#v, want only the timestamp-fallback finding", windows[1].findings)
	}
	if windows[1].unreadable != 1 {
		t.Fatalf("window 200 unreadable = %d, want 1", windows[1].unreadable)
	}
}

func TestLoadScanWindowsAcceptsValidAndMissingSizeBytes(t *testing.T) {
	events := []ledgerEvent{
		{id: 1, ts: 1000, kind: "scan.started", payload: `{"goos":"linux"}`},
		{id: 2, ts: 1001, kind: "resource.found", payload: `{"kind":"model","name":"sized","size_bytes":5000,"scan":1000}`},
		{id: 3, ts: 1002, kind: "resource.found", payload: `{"kind":"model","name":"zero","size_bytes":0,"scan":1000}`},
		{id: 4, ts: 1003, kind: "resource.found", payload: `{"kind":"model","name":"missing","scan":1000}`},
	}

	windows := loadScanWindows(events)
	if len(windows) != 1 {
		t.Fatalf("windows = %d, want 1", len(windows))
	}
	if len(windows[0].findings) != 3 {
		t.Fatalf("findings = %#v, want 3 valid findings", windows[0].findings)
	}
	wantSizes := []int64{5000, 0, 0}
	for i, want := range wantSizes {
		if windows[0].findings[i].size != want {
			t.Fatalf("finding %d size = %d, want %d", i, windows[0].findings[i].size, want)
		}
	}
	if windows[0].unreadable != 0 {
		t.Fatalf("unreadable = %d, want 0", windows[0].unreadable)
	}
}
