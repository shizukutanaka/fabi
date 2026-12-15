package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type autoOllamaFake struct {
	server         *httptest.Server
	mu             sync.Mutex
	generateBodies []string
}

func newAutoOllamaFake(t *testing.T, modelNames ...string) *autoOllamaFake {
	t.Helper()
	f := &autoOllamaFake{}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/ps":
			models := make([]map[string]any, 0, len(modelNames))
			for _, name := range modelNames {
				models = append(models, map[string]any{"name": name, "size_vram": 1000000000})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"models": models})
		case "/api/generate":
			body, _ := io.ReadAll(r.Body)
			f.mu.Lock()
			f.generateBodies = append(f.generateBodies, string(body))
			f.mu.Unlock()
			_, _ = io.WriteString(w, `{"done":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	oldBase := ollamaBase
	ollamaBase = strings.TrimPrefix(f.server.URL, "http://")
	t.Cleanup(func() {
		ollamaBase = oldBase
		f.server.Close()
	})
	return f
}

func (f *autoOllamaFake) generateCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.generateBodies...)
}

func captureRunAuto(t *testing.T, asJSON bool) string {
	t.Helper()
	oldJSON := jsonOut
	jsonOut = asJSON
	defer func() { jsonOut = oldJSON }()
	stdout, _ := captureBoth(t, func() { runAuto() })
	return stdout
}

func decodeRunAutoJSON(t *testing.T, stdout string) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatalf("runAuto --json did not emit JSON: %v\n%s", err, stdout)
	}
	return out
}

func jsonStringList(t *testing.T, v any) []string {
	t.Helper()
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		s, ok := item.(string)
		if !ok {
			t.Fatalf("non-string item in JSON list: %#v", item)
		}
		out = append(out, s)
	}
	return out
}

func requireSingleModel(t *testing.T, got []string, want string) {
	t.Helper()
	if len(got) != 1 || got[0] != want {
		t.Fatalf("models = %#v, want only %q", got, want)
	}
}

func TestRunAutoKeepsLoadedModelWhenUsageRowsUnreadable(t *testing.T) {
	l := testLedger(t)
	insertPayload(t, l, time.Now().UnixMilli(), "inference.measured", `{"model":"probe-model","tok_s":`)
	fake := newAutoOllamaFake(t, "probe-model")

	stdout := captureRunAuto(t, true)
	out := decodeRunAutoJSON(t, stdout)
	if got := out["unreadable_usage_rows"]; got != float64(1) {
		t.Fatalf("unreadable_usage_rows = %#v, want 1; output:\n%s", got, stdout)
	}
	requireSingleModel(t, jsonStringList(t, out["kept"]), "probe-model")
	if got := jsonStringList(t, out["unloaded"]); len(got) != 0 {
		t.Fatalf("unloaded = %#v, want empty; output:\n%s", got, stdout)
	}
	if calls := fake.generateCalls(); len(calls) != 0 {
		t.Fatalf("runAuto sent %d unload requests with unreadable usage evidence: %#v", len(calls), calls)
	}

	text := captureRunAuto(t, false)
	if !strings.Contains(text, "unreadable usage") || !strings.Contains(text, "keeping all loaded models") {
		t.Fatalf("text output lacks the unreadable-usage note:\n%s", text)
	}
}

func TestRunAutoKeepsModelWithReadableRecentUsage(t *testing.T) {
	l := testLedger(t)
	insertPayload(t, l, time.Now().UnixMilli(), "inference.measured", `{"model":"probe-model","tok_s":42}`)
	fake := newAutoOllamaFake(t, "probe-model")

	stdout := captureRunAuto(t, true)
	out := decodeRunAutoJSON(t, stdout)
	requireSingleModel(t, jsonStringList(t, out["kept"]), "probe-model")
	if _, present := out["unreadable_usage_rows"]; present {
		t.Fatalf("clean usage evidence must not emit unreadable_usage_rows:\n%s", stdout)
	}
	if calls := fake.generateCalls(); len(calls) != 0 {
		t.Fatalf("runAuto sent %d unload requests for a recently used model: %#v", len(calls), calls)
	}
}

func TestRunAutoUnloadsModelWithNoUsageRows(t *testing.T) {
	testLedger(t)
	fake := newAutoOllamaFake(t, "probe-model")

	stdout := captureRunAuto(t, true)
	out := decodeRunAutoJSON(t, stdout)
	requireSingleModel(t, jsonStringList(t, out["unloaded"]), "probe-model")
	if got := out["acted"]; got != float64(1) {
		t.Fatalf("acted = %#v, want 1; output:\n%s", got, stdout)
	}
	calls := fake.generateCalls()
	if len(calls) != 1 {
		t.Fatalf("unload requests = %d, want 1: %#v", len(calls), calls)
	}
	if !strings.Contains(calls[0], `"model":"probe-model"`) || !strings.Contains(calls[0], `"keep_alive":0`) {
		t.Fatalf("unload request body = %q", calls[0])
	}
}
