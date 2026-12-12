package main

import (
	"strings"
	"testing"
)

// The status and TUI "latest" readers used to stop at the newest row
// of their kind — a malformed or non-numeric newest payload ended the
// scan and the older valid measurement vanished from the display.
// These tests pin the skip-unreadable behavior: newest readable wins,
// unreadable rows are skipped, never allowed to blank real evidence.

func TestLatestGPUSampleSkipsUnreadableNewest(t *testing.T) {
	events := []ledgerEvent{
		{ts: 1, kind: "measurement.sampled",
			payload: `{"gpu_util":55,"gpu_temp_c":60,"vram_used_mib":2000,"vram_total_mib":12000}`},
		{ts: 2, kind: "measurement.sampled", payload: `{"gpu_util":`},
	}
	util, tempC, used, total := latestGPUSample(events)
	if util != 55 || tempC != 60 || used != 2000 || total != 12000 {
		t.Fatalf("latestGPUSample = (%v, %v, %v, %v), want (55, 60, 2000, 12000)",
			util, tempC, used, total)
	}
}

func TestLatestGPUSampleSkipsNonNumericUtil(t *testing.T) {
	events := []ledgerEvent{
		{ts: 1, kind: "measurement.sampled",
			payload: `{"gpu_util":55,"gpu_temp_c":60,"vram_used_mib":2000,"vram_total_mib":12000}`},
		// Readable object, but gpu_util is not a number — not a measurement.
		{ts: 2, kind: "measurement.sampled", payload: `{"gpu_util":"high"}`},
	}
	util, _, _, _ := latestGPUSample(events)
	if util != 55 {
		t.Fatalf("latestGPUSample util = %v, want 55", util)
	}
}

func TestLatestGPUSampleNoReadableRows(t *testing.T) {
	events := []ledgerEvent{
		{ts: 1, kind: "measurement.sampled", payload: `{"gpu_util":`},
		{ts: 2, kind: "measurement.sampled", payload: `{"gpu_util":"fast"}`},
	}
	util, tempC, used, total := latestGPUSample(events)
	if util != 0 || tempC != 0 || used != 0 || total != 0 {
		t.Fatalf("latestGPUSample = (%v, %v, %v, %v), want zeros",
			util, tempC, used, total)
	}
}

func TestLatestInferenceSkipsUnreadableNewest(t *testing.T) {
	events := []ledgerEvent{
		{ts: 1, kind: "inference.measured",
			payload: `{"model":"goodmodel","tok_s":42,"ok":true}`},
		{ts: 2, kind: "inference.measured", payload: `{broken`},
	}
	tok, model := latestInference(events)
	if tok != 42 || model != "goodmodel" {
		t.Fatalf("latestInference = (%v, %q), want (42, %q)", tok, model, "goodmodel")
	}
}

func TestLatestInferenceSkipsNonPositiveTok(t *testing.T) {
	events := []ledgerEvent{
		{ts: 1, kind: "inference.measured",
			payload: `{"model":"goodmodel","tok_s":42}`},
		{ts: 2, kind: "inference.measured", payload: `{"model":"bad","tok_s":"fast"}`},
		{ts: 3, kind: "inference.measured", payload: `{"model":"zero","tok_s":0}`},
	}
	tok, model := latestInference(events)
	if tok != 42 || model != "goodmodel" {
		t.Fatalf("latestInference = (%v, %q), want (42, %q)", tok, model, "goodmodel")
	}
}

func TestLatestInferenceNoReadableRows(t *testing.T) {
	events := []ledgerEvent{
		{ts: 1, kind: "inference.measured", payload: `{broken`},
		{ts: 2, kind: "inference.measured", payload: `{"tok_s":"fast"}`},
	}
	tok, model := latestInference(events)
	if tok != 0 || model != "" {
		t.Fatalf("latestInference = (%v, %q), want (0, %q)", tok, model, "")
	}
}

// End-to-end: `fabi status` must keep showing the older valid
// measurement even when the newest measurement.sampled and
// inference.measured rows are malformed.
func TestRunStatusSkipsBrokenNewestRows(t *testing.T) {
	l := testLedger(t)
	insertPayload(t, l, 1000, "scan.started", `{"trigger":"test"}`)
	insertPayload(t, l, 1001, "resource.found",
		`{"kind":"tool","name":"ollama","running":false}`)
	insertPayload(t, l, 1002, "measurement.sampled",
		`{"gpu_util":55,"gpu_temp_c":60,"vram_used_mib":2000,"vram_total_mib":12000}`)
	insertPayload(t, l, 1003, "inference.measured",
		`{"model":"goodmodel","tok_s":42,"ok":true}`)
	insertPayload(t, l, 1004, "measurement.sampled", `{"gpu_util":`)
	insertPayload(t, l, 1005, "inference.measured", `{broken`)
	stdout, _ := captureBoth(t, runStatus)
	if !strings.Contains(stdout, "gpu 55%") {
		t.Fatalf("status lost the older GPU sample: %q", stdout)
	}
	if !strings.Contains(stdout, "42 tok/s goodmodel") {
		t.Fatalf("status lost the older inference sample: %q", stdout)
	}
}

func TestRunStatusBrokenOnlyShowsNoMeasurement(t *testing.T) {
	l := testLedger(t)
	insertPayload(t, l, 1000, "scan.started", `{"trigger":"test"}`)
	insertPayload(t, l, 1001, "resource.found",
		`{"kind":"tool","name":"ollama","running":false}`)
	insertPayload(t, l, 1002, "measurement.sampled", `{"gpu_util":`)
	insertPayload(t, l, 1003, "inference.measured", `{broken`)
	stdout, _ := captureBoth(t, runStatus)
	if !strings.Contains(stdout, "gpu 0%") {
		t.Fatalf("status should show zero GPU reading: %q", stdout)
	}
	if strings.Contains(stdout, "tok/s") {
		t.Fatalf("status should show no tok/s reading: %q", stdout)
	}
}
