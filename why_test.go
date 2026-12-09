package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestWhyRawViewShowsNonObjectPayloads(t *testing.T) {
	l := testLedger(t)
	insertPayload(t, l, 1000, "scan.note", `"ollama is running"`)
	insertPayload(t, l, 1001, "scan.note2", `["ollama","array"]`)
	insertPayload(t, l, 1002, "scan.note3", `{ollama broken`)

	// The raw-observations view exists to show content; non-object
	// payloads used to render as an empty "map[]".
	out, _ := captureBoth(t, func() { runWhy([]string{"ollama"}) })
	for _, want := range []string{`"ollama is running"`, `["ollama","array"]`, `{ollama broken`} {
		if !strings.Contains(out, want) {
			t.Errorf("why raw view does not show %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "map[]") {
		t.Errorf("why raw view still hides payloads behind map[]:\n%s", out)
	}
}

func TestWhyJSONObservationsPreserveNonObjectPayloads(t *testing.T) {
	l := testLedger(t)
	insertPayload(t, l, 1000, "scan.note", `"ollama is running"`)
	insertPayload(t, l, 1001, "scan.note2", `["ollama","array"]`)
	insertPayload(t, l, 1002, "scan.note3", `{ollama broken`)

	defer func() { jsonOut = false }()
	out, _ := captureBoth(t, func() { runWhy([]string{"--json", "ollama"}) })
	var parsed struct {
		Observations []struct {
			Kind    string `json:"kind"`
			Payload any    `json:"payload"`
		} `json:"observations"`
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("why --json did not parse: %v\n%s", err, out)
	}
	byKind := map[string]any{}
	for _, o := range parsed.Observations {
		byKind[o.Kind] = o.Payload
	}
	if got := byKind["scan.note"]; got != "ollama is running" {
		t.Errorf("scan.note payload = %#v, want the string itself", got)
	}
	if got, ok := byKind["scan.note2"].([]any); !ok || len(got) != 2 || got[0] != "ollama" {
		t.Errorf("scan.note2 payload = %#v, want the array itself", byKind["scan.note2"])
	}
	if got := byKind["scan.note3"]; got != "{ollama broken" {
		t.Errorf("scan.note3 payload = %#v, want the raw text", got)
	}
}

func TestWhyEvidenceChainShowsRawPayload(t *testing.T) {
	l := testLedger(t)
	insertPayload(t, l, 1000, "probe.result", `{broken ollama evidence`)
	insertPayload(t, l, 1001, "doctor.recommendation",
		`{"target":"ollama thing","class":"info","detail":"d","confidence":"high","evidence_ids":[1]}`)

	out, _ := captureBoth(t, func() { runWhy([]string{"ollama"}) })
	if !strings.Contains(out, "{broken ollama evidence") {
		t.Fatalf("why evidence chain does not show the raw payload:\n%s", out)
	}
	if strings.Contains(out, "map[]") {
		t.Fatalf("why evidence chain still hides the payload behind map[]:\n%s", out)
	}
}
