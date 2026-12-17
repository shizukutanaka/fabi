package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newUsageOllamaFake(t *testing.T) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/ps":
			_ = json.NewEncoder(w).Encode(map[string]any{"models": []map[string]any{
				{"name": "loaded-model", "size_vram": 1000000000},
			}})
		case "/api/tags":
			_ = json.NewEncoder(w).Encode(map[string]any{"models": []map[string]any{
				{"name": "loaded-model", "size": 1000000000},
				{"name": "never-model", "size": 1000000000},
				{"name": "used-model", "size": 1000000000},
			}})
		case "/api/generate":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"response": "ok", "done": true,
				"eval_count": 10, "eval_duration": 1000000000,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	oldBase := ollamaBase
	ollamaBase = strings.TrimPrefix(server.URL, "http://")
	t.Cleanup(func() {
		ollamaBase = oldBase
		server.Close()
	})
}

func idleRecommendationTargets(recs []recommendation) map[string]bool {
	out := map[string]bool{}
	for _, r := range recs {
		if r.class == "idle" {
			out[r.target] = true
		}
	}
	return out
}

func TestUsageEvidenceFromEventsCountsOnlyNonObjectUsageRows(t *testing.T) {
	events := []ledgerEvent{
		{ts: 1, kind: "task.executed", payload: `{"model":"model-a"}`},
		{ts: 2, kind: "inference.measured", payload: `{"model":"model-b","tok_s":42}`},
		{ts: 3, kind: "task.executed", payload: `{broken`},
		{ts: 4, kind: "inference.measured", payload: `[1,2]`},
		{ts: 5, kind: "inference.measured", payload: `null`},
		{ts: 6, kind: "scan.started", payload: `{broken`},
		{ts: 7, kind: "inference.measured", payload: `{"tok_s":42}`},
	}
	u := usageEvidenceFromEvents(events)
	if u.unreadable != 3 {
		t.Fatalf("unreadable = %d, want 3", u.unreadable)
	}
	if u.lastUse["model-a"] != 1 || u.lastUse["model-b"] != 2 {
		t.Fatalf("lastUse = %#v, want model-a@1 and model-b@2", u.lastUse)
	}
	if !u.usedModels["model-a"] || !u.usedModels["model-b"] {
		t.Fatalf("usedModels = %#v, want model-a and model-b", u.usedModels)
	}
}

func TestDoctorUsageRulesSuspendWhenUsageEvidenceUnreadable(t *testing.T) {
	newUsageOllamaFake(t)
	now := time.Now().UnixMilli()
	events := []ledgerEvent{
		{ts: now, kind: "inference.measured", payload: `{"model":"used-model","tok_s":42}`},
	}
	windows := []scanWindow{{startTs: now - 1000}}
	latest := windows[0]

	cleanRecs, cleanUnreadable := computeRecommendationsWithUsage(events, windows, latest)
	if cleanUnreadable != 0 {
		t.Fatalf("clean unreadable = %d, want 0", cleanUnreadable)
	}
	cleanIdle := idleRecommendationTargets(cleanRecs)
	if !cleanIdle["model loaded-model"] || !cleanIdle["model never-model"] {
		t.Fatalf("clean evidence should yield the absence-based idle recs, got %#v", cleanIdle)
	}

	brokenEvents := append(append([]ledgerEvent(nil), events...),
		ledgerEvent{ts: now + 1, kind: "task.executed", payload: `{broken`})
	brokenRecs, brokenUnreadable := computeRecommendationsWithUsage(brokenEvents, windows, latest)
	if brokenUnreadable != 1 {
		t.Fatalf("broken unreadable = %d, want 1", brokenUnreadable)
	}
	brokenIdle := idleRecommendationTargets(brokenRecs)
	if brokenIdle["model loaded-model"] || brokenIdle["model never-model"] {
		t.Fatalf("unreadable usage evidence must not become absence-based idle recs: %#v", brokenIdle)
	}
}

func TestDoctorReportsUnreadableUsageEvidence(t *testing.T) {
	l := testLedger(t)
	newUsageOllamaFake(t)
	insertPayload(t, l, 1000, "scan.started", `{"goos":"linux"}`)
	insertPayload(t, l, 1001, "resource.found", `{"kind":"tool","name":"alpha","running":true,"scan":1000}`)
	insertPayload(t, l, 1002, "inference.measured", `{broken`)

	defer func() { jsonOut = false }()
	jsonOut = true
	stdout, _ := captureBoth(t, func() { runDoctor() })
	if !strings.Contains(stdout, `"unreadable_usage_rows": 1`) {
		t.Fatalf("doctor --json lacks unreadable_usage_rows:\n%s", stdout)
	}

	jsonOut = false
	_, stderr := captureBoth(t, func() { runDoctor() })
	if !strings.Contains(stderr, "1 task.executed/inference.measured") ||
		!strings.Contains(stderr, "absence-based") ||
		!strings.Contains(stderr, "throughput-regression") {
		t.Fatalf("doctor stderr lacks the unreadable usage consequence:\n%s", stderr)
	}
}

func TestMeasuredTokSWithUnreadableCountsNonObjectRows(t *testing.T) {
	l := testLedger(t)
	insertPayload(t, l, 1, "inference.measured", `{"model":"model-a","tok_s":10}`)
	insertPayload(t, l, 2, "inference.measured", `{"model":"model-a","tok_s":20}`)
	insertPayload(t, l, 3, "inference.measured", `{broken`)
	insertPayload(t, l, 4, "inference.measured", `[1,2]`)
	insertPayload(t, l, 5, "inference.measured", `null`)

	measured, unreadable := measuredTokSWithUnreadable(l)
	if unreadable != 3 {
		t.Fatalf("unreadable = %d, want 3", unreadable)
	}
	if got := measured["model-a"]; got != 20 {
		t.Fatalf("measured[model-a] = %v, want upper median 20", got)
	}
}

func TestModelForTaskWithEvidencePropagatesUnreadableCount(t *testing.T) {
	l := testLedger(t)
	newUsageOllamaFake(t)
	insertPayload(t, l, 1, "inference.measured", `{broken`)

	_, unreadable := modelForTaskWithEvidence(taskProfiles["reasoning"])
	if unreadable != 1 {
		t.Fatalf("modelForTaskWithEvidence unreadable = %d, want 1", unreadable)
	}
}

func TestRunGoalTaskSurfacesUnreadableInferenceRows(t *testing.T) {
	l := testLedger(t)
	newUsageOllamaFake(t)
	insertPayload(t, l, 1, "inference.measured", `{broken`)

	_, stderr := captureBoth(t, func() {
		runGoalTask(l, "test goal", []string{"reasoning"})
	})
	if !strings.Contains(stderr, "1 inference.measured") ||
		!strings.Contains(stderr, "measured tok/s scheduling") {
		t.Fatalf("goal stderr lacks the unreadable measurement note:\n%s", stderr)
	}
	events := l.events("task.executed")
	if len(events) != 1 {
		t.Fatalf("task.executed events = %d, want 1", len(events))
	}
	p, ok := payloadObject(events[0])
	if !ok {
		t.Fatalf("task.executed payload is not an object: %q", events[0].payload)
	}
	if got := p["unreadable_inference_rows"]; got != float64(1) {
		t.Fatalf("unreadable_inference_rows = %#v, want 1; payload %#v", got, p)
	}
}

func TestTUINotesUnreadableUsageEvidence(t *testing.T) {
	l := testLedger(t)
	newUsageOllamaFake(t)
	insertPayload(t, l, 1000, "scan.started", `{"goos":"linux"}`)
	insertPayload(t, l, 1001, "resource.found", `{"kind":"tool","name":"alpha","running":true,"scan":1000}`)
	insertPayload(t, l, 1002, "inference.measured", `{broken`)

	events := localEvents(l.allEvents(), l.importedRanges())
	windows := loadScanWindows(events)
	stdout, _ := captureBoth(t, func() { renderTUI(events, windows) })
	if !strings.Contains(stdout, "1 task.executed/inference.measured") ||
		!strings.Contains(stdout, "absence-based") {
		t.Fatalf("tui does not note the unreadable usage evidence:\n%s", stdout)
	}
}

func callServeGoal(t *testing.T, body string) (int, string) {
	t.Helper()
	client, server := net.Pipe()
	done := make(chan struct{})
	go func() {
		serveGoal(server, body)
		server.Close()
		close(done)
	}()
	out, err := io.ReadAll(client)
	if err != nil {
		t.Fatal(err)
	}
	client.Close()
	<-done

	head, respBody, ok := strings.Cut(string(out), "\r\n\r\n")
	if !ok {
		t.Fatalf("malformed HTTP response: %q", out)
	}
	statusLine, _, _ := strings.Cut(head, "\r\n")
	var status int
	if _, err := fmt.Sscanf(statusLine, "HTTP/1.1 %d", &status); err != nil {
		t.Fatalf("malformed HTTP status line %q: %v", statusLine, err)
	}
	return status, respBody
}

func TestServeGoalSurfacesUnreadableInferenceRows(t *testing.T) {
	l := testLedger(t)
	newUsageOllamaFake(t)
	insertPayload(t, l, 1, "inference.measured", `{broken`)

	status, body := callServeGoal(t, `{"goal":"explain this","run":true}`)
	if status != 200 {
		t.Fatalf("status = %d, want 200; body %q", status, body)
	}
	if !strings.Contains(body, `"unreadable_inference_rows":1`) {
		t.Fatalf("serve /goal response lacks unreadable_inference_rows: %q", body)
	}
	events := l.events("task.executed")
	if len(events) == 0 {
		t.Fatal("serve /goal emitted no task.executed events")
	}
	p, ok := payloadObject(events[0])
	if !ok {
		t.Fatalf("task.executed payload is not an object: %q", events[0].payload)
	}
	if got := p["unreadable_inference_rows"]; got != float64(1) {
		t.Fatalf("task.executed unreadable_inference_rows = %#v, want 1; payload %#v", got, p)
	}
}

func TestInferenceTokStatsCountsUnreadableRows(t *testing.T) {
	events := []ledgerEvent{
		{ts: 1, kind: "inference.measured", payload: `{"model":"model-a","tok_s":10}`},
		{ts: 2, kind: "inference.measured", payload: `{"model":"model-a","tok_s":20}`},
		{ts: 3, kind: "inference.measured", payload: `{broken`},
		{ts: 4, kind: "inference.measured", payload: `"text"`},
	}
	stats, order, unreadable := inferenceTokStats(events)
	if unreadable != 2 {
		t.Fatalf("unreadable = %d, want 2", unreadable)
	}
	if len(order) != 1 || order[0] != "model-a" {
		t.Fatalf("order = %#v, want only model-a", order)
	}
	s := stats["model-a"]
	if s == nil || s.n != 2 || s.sum != 30 || s.mn != 10 || s.mx != 20 {
		t.Fatalf("model-a stats = %#v, want n=2 sum=30 min=10 max=20", s)
	}
}

func TestReportSurfacesUnreadableInferenceRows(t *testing.T) {
	seedVerifiedSavings(t, false)
	l := openLedger()
	t.Cleanup(l.close)
	insertPayload(t, l, 3000, "inference.measured", `{"model":"model-a","tok_s":42}`)
	insertPayload(t, l, 3001, "inference.measured", `{broken`)

	jsonOut = false
	_, stderr := captureBoth(t, func() { runReport() })
	if !strings.Contains(stderr, "1 inference.measured") ||
		!strings.Contains(stderr, "tok/s statistics") {
		t.Fatalf("report stderr lacks the excluded inference rows:\n%s", stderr)
	}

	defer func() { jsonOut = false }()
	jsonOut = true
	stdout, _ := captureBoth(t, func() { runReport() })
	if !strings.Contains(stdout, `"unreadable_inference_rows": 1`) {
		t.Fatalf("report --json lacks unreadable_inference_rows:\n%s", stdout)
	}
}

func hasThroughputRegressionRec(recs []recommendation, target string) bool {
	for _, r := range recs {
		if r.class == "investigate" && r.target == target {
			return true
		}
	}
	return false
}

func regressionMeasurementEvents() []ledgerEvent {
	return []ledgerEvent{
		{id: 1, ts: 1, kind: "inference.measured", payload: `{"model":"model-a","tok_s":100}`},
		{id: 2, ts: 2, kind: "inference.measured", payload: `{"model":"model-a","tok_s":100}`},
		{id: 3, ts: 3, kind: "inference.measured", payload: `{"model":"model-a","tok_s":40}`},
		{id: 4, ts: 4, kind: "inference.measured", payload: `{"model":"model-a","tok_s":40}`},
	}
}

func TestDoctorThroughputRegressionSuspendsWhenUsageEvidenceUnreadable(t *testing.T) {
	newUsageOllamaFake(t)
	windows := []scanWindow{{startTs: 1}}
	latest := windows[0]
	clean := regressionMeasurementEvents()

	cleanRecs, cleanUnreadable := computeRecommendationsWithUsage(clean, windows, latest)
	if cleanUnreadable != 0 {
		t.Fatalf("clean unreadable = %d, want 0", cleanUnreadable)
	}
	if !hasThroughputRegressionRec(cleanRecs, "inference model-a") {
		t.Fatalf("clean regression series produced no throughput regression rec: %#v", cleanRecs)
	}

	withBrokenInference := append(append([]ledgerEvent(nil), clean...),
		ledgerEvent{id: 5, ts: 5, kind: "inference.measured", payload: `{broken`})
	brokenInferenceRecs, brokenInferenceUnreadable := computeRecommendationsWithUsage(withBrokenInference, windows, latest)
	if brokenInferenceUnreadable != 1 {
		t.Fatalf("broken inference unreadable = %d, want 1", brokenInferenceUnreadable)
	}
	if hasThroughputRegressionRec(brokenInferenceRecs, "inference model-a") {
		t.Fatalf("unreadable inference evidence did not suspend the throughput regression rec: %#v", brokenInferenceRecs)
	}

	withBrokenTask := append(append([]ledgerEvent(nil), clean...),
		ledgerEvent{id: 5, ts: 5, kind: "task.executed", payload: `{broken`})
	brokenTaskRecs, brokenTaskUnreadable := computeRecommendationsWithUsage(withBrokenTask, windows, latest)
	if brokenTaskUnreadable != 1 {
		t.Fatalf("broken task unreadable = %d, want 1", brokenTaskUnreadable)
	}
	if hasThroughputRegressionRec(brokenTaskRecs, "inference model-a") {
		t.Fatalf("unreadable task evidence did not suspend the throughput regression rec: %#v", brokenTaskRecs)
	}
}
