package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func seedReportBytesGuardLedger(t *testing.T) *ledger {
	t.Helper()
	l := testLedger(t)
	insertPayload(t, l, 1000, "scan.started", `{"goos":"linux"}`)
	insertPayload(t, l, 1001, "resource.found", `{"kind":"tool","name":"alpha","scan":1000}`)
	return l
}

func reportJSONForTest(t *testing.T) map[string]any {
	t.Helper()
	oldJSONOut := jsonOut
	jsonOut = true
	stdout, _ := captureBoth(t, func() { runReport() })
	jsonOut = oldJSONOut
	var out map[string]any
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatalf("report --json is not an object: %v\n%s", err, stdout)
	}
	return out
}

func reportNumberForTest(t *testing.T, out map[string]any, key string) float64 {
	t.Helper()
	v, ok := out[key].(float64)
	if !ok {
		t.Fatalf("report --json key %q = %#v, want number", key, out[key])
	}
	return v
}

func TestReportRejectsMalformedRecommendationReclaimBytes(t *testing.T) {
	cases := []struct {
		name  string
		value string
	}{
		{"negative", "-9000"},
		{"string", `"5000"`},
		{"fraction", "1.5"},
		{"bool", "true"},
		{"null", "null"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := seedReportBytesGuardLedger(t)
			insertPayload(t, l, 1002, "doctor.recommendation",
				fmt.Sprintf(`{"class":"remove","target":"rogue-%s","reclaim_bytes":%s}`, tc.name, tc.value))

			out := reportJSONForTest(t)
			if got := reportNumberForTest(t, out, "invalid_recommendation_rows"); got != 1 {
				t.Fatalf("invalid_recommendation_rows = %v, want 1", got)
			}
			for _, key := range []string{"flagged_reclaim", "verified_count", "verified_savings"} {
				if got := reportNumberForTest(t, out, key); got != 0 {
					t.Fatalf("%s = %v, want 0 for malformed reclaim_bytes", key, got)
				}
			}
			classes, ok := out["recs_by_class"].(map[string]any)
			if !ok || len(classes) != 0 {
				t.Fatalf("recs_by_class = %#v, want empty after excluding the malformed row", out["recs_by_class"])
			}

			jsonOut = false
			_, stderr := captureBoth(t, func() { runReport() })
			if !strings.Contains(stderr, "1 doctor.recommendation") || !strings.Contains(stderr, "excluded") {
				t.Fatalf("report stderr does not surface the malformed row:\n%s", stderr)
			}
		})
	}
}

func TestReportAcceptsValidAndMissingRecommendationReclaimBytes(t *testing.T) {
	l := seedReportBytesGuardLedger(t)
	insertPayload(t, l, 1002, "doctor.recommendation", `{"class":"remove","target":"normal","reclaim_bytes":5000}`)
	insertPayload(t, l, 1003, "doctor.recommendation", `{"class":"remove","target":"missing-field"}`)
	insertPayload(t, l, 1004, "doctor.recommendation", `{"class":"remove","target":"zero","reclaim_bytes":0}`)

	out := reportJSONForTest(t)
	if _, exists := out["invalid_recommendation_rows"]; exists {
		t.Fatalf("valid rows were counted invalid: %#v", out["invalid_recommendation_rows"])
	}
	if got := reportNumberForTest(t, out, "flagged_reclaim"); got != 5000 {
		t.Fatalf("flagged_reclaim = %v, want 5000", got)
	}
	if got := reportNumberForTest(t, out, "verified_count"); got != 3 {
		t.Fatalf("verified_count = %v, want 3", got)
	}
	if got := reportNumberForTest(t, out, "verified_savings"); got != 5000 {
		t.Fatalf("verified_savings = %v, want 5000", got)
	}
	classes, ok := out["recs_by_class"].(map[string]any)
	if !ok || classes["remove"] != float64(3) {
		t.Fatalf("recs_by_class = %#v, want remove:3", out["recs_by_class"])
	}
}

func TestReportRejectsMalformedUnloadVramFreed(t *testing.T) {
	cases := []struct {
		name  string
		value string
	}{
		{"negative", "-9000"},
		{"string", `"5000"`},
		{"fraction", "1.5"},
		{"bool", "true"},
		{"null", "null"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := seedReportBytesGuardLedger(t)
			insertPayload(t, l, 1002, "model.unloaded",
				fmt.Sprintf(`{"model":"rogue-%s","vram_freed":%s}`, tc.name, tc.value))

			out := reportJSONForTest(t)
			if got := reportNumberForTest(t, out, "invalid_control_rows"); got != 1 {
				t.Fatalf("invalid_control_rows = %v, want 1", got)
			}

			jsonOut = false
			stdout, stderr := captureBoth(t, func() { runReport() })
			if strings.Contains(stdout, "control:") {
				t.Fatalf("malformed vram_freed manufactured a control total:\n%s", stdout)
			}
			if !strings.Contains(stderr, "1 model.unloaded") || !strings.Contains(stderr, "excluded") {
				t.Fatalf("report stderr does not surface the malformed row:\n%s", stderr)
			}
		})
	}
}

func TestReportAcceptsValidAndMissingUnloadVramFreed(t *testing.T) {
	l := seedReportBytesGuardLedger(t)
	insertPayload(t, l, 1002, "model.unloaded", `{"model":"normal","vram_freed":2048}`)
	insertPayload(t, l, 1003, "model.unloaded", `{"model":"missing-field"}`)

	out := reportJSONForTest(t)
	if _, exists := out["invalid_control_rows"]; exists {
		t.Fatalf("valid rows were counted invalid: %#v", out["invalid_control_rows"])
	}

	jsonOut = false
	stdout, _ := captureBoth(t, func() { runReport() })
	if !strings.Contains(stdout, "control: 2 VRAM release(s)") || !strings.Contains(stdout, "2 KB freed") {
		t.Fatalf("valid unload rows did not produce the expected control total:\n%s", stdout)
	}
}
