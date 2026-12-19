package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestNormalizeToolName(t *testing.T) {
	cases := map[string]string{
		"ollama.exe":               "ollama",
		".ollama":                  "ollama",
		"Ollama":                   "ollama",
		"LM Studio":                "lm studio",
		"lm-studio.exe":            "lm studio",
		"python.exe [strata]":      "python|strata",
		"python.exe (ai-workload)": "python",
		"ComfyUI":                  "comfyui",
	}
	for in, want := range cases {
		if got := normalizeToolName(in); got != want {
			t.Errorf("normalizeToolName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeRuntimeKey(t *testing.T) {
	cases := map[string]string{
		"Python 3.11.9 (64-bit)":         "python@3.11",
		"Python 3.11.9 Core Interpreter": "python@3.11",
		"Python 3.14.7 (32-bit)":         "python@3.14",
		"Git 2.56.0.4":                   "git@2.56",
		"Visual Studio Code 1.96":        "visual@1.96",
		"Python Launcher":                "python",
	}
	for in, want := range cases {
		if got := normalizeRuntimeKey(in); got != want {
			t.Errorf("normalizeRuntimeKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestExpandDir(t *testing.T) {
	if got := expandDir("~/x"); !strings.HasSuffix(got, "x") {
		t.Errorf("expandDir(~/x) = %q", got)
	}
	if runtime.GOOS == "windows" {
		if got := expandDir("%APPDATA%/x"); !strings.Contains(strings.ToLower(got), "appdata") {
			t.Errorf("expandDir(%%APPDATA%%/x) = %q", got)
		}
	}
}

func TestEvalTask(t *testing.T) {
	tp := taskProfiles["reasoning"]
	r := evalTask(tp, "NVIDIA RTX A2000 12GB", 12000)
	if r.toks <= 0 {
		t.Fatalf("toks should be positive, got %f", r.toks)
	}
	// 288 GB/s ÷ 4.7 GB ≈ 61 tok/s
	if r.toks < 50 || r.toks > 75 {
		t.Errorf("toks %f out of expected range", r.toks)
	}
	if r.verdict != "TOO SLOW" {
		t.Errorf("reasoning on A2000 should be TOO SLOW, got %q", r.verdict)
	}
}

func TestBandwidthForGPU(t *testing.T) {
	if bw := bandwidthForGPU("NVIDIA RTX A2000 12GB"); bw != 288 {
		t.Errorf("A2000 bandwidth = %f, want 288", bw)
	}
	if bw := bandwidthForGPU("GeForce RTX 4090"); bw != 1008 {
		t.Errorf("4090 bandwidth = %f, want 1008", bw)
	}
	if bw := bandwidthForGPU("Unknown GPU"); bw != 200 {
		t.Errorf("unknown bandwidth = %f, want 200 default", bw)
	}
}

// whyAction — the command that closes the observe→recommend→act loop.
// Every class must map to a concrete command, not an empty string.
func TestWhyAction(t *testing.T) {
	cases := map[string]string{
		"idle":        "fabi unload ollama",
		"remove":      "fabi report (then manual removal — L9)",
		"investigate": "fabi scan",
		"info":        "fabi auto",
		"unknown":     "fabi auto", // falls through to the safe default
	}
	for class, want := range cases {
		if got := whyAction(class, "ollama"); got != want {
			t.Errorf("whyAction(%q) = %q, want %q", class, got, want)
		}
	}
}

// computeRecommendations — the 8 evidence rules over scan history.
// No findings → no recommendations; dup models → a remove rec.
func TestComputeRecommendations(t *testing.T) {
	// Empty estate produces no recommendations (no evidence).
	windows := []scanWindow{{findings: nil}}
	if recs := computeRecommendations(nil, windows, windows[0]); len(recs) != 0 {
		t.Errorf("empty estate produced %d recs, want 0", len(recs))
	}
	// Two identical-name models in the latest scan → a remove rec.
	findings := []findingRec{
		{kind: "model", name: "qwen2", size: 100, path: "/a"},
		{kind: "model", name: "qwen2", size: 100, path: "/b"},
	}
	w := []scanWindow{{findings: findings}}
	recs := computeRecommendations(nil, w, w[0])
	var found bool
	for _, r := range recs {
		if r.class == "remove" || r.class == "investigate" {
			found = true
		}
	}
	if !found {
		t.Errorf("dup models produced no rec, got %v", recs)
	}
}

func TestDuplicateReclaimIsPerGroup(t *testing.T) {
	dir := t.TempDir()
	writeSized := func(name string, size int, fill byte) string {
		path := filepath.Join(dir, name)
		content := make([]byte, size)
		for i := range content {
			content[i] = fill
		}
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	findings := []findingRec{
		{id: 1, kind: "model", name: "a.gguf", size: 100, path: writeSized("a1.gguf", 100, 'a')},
		{id: 2, kind: "model", name: "a.gguf", size: 100, path: writeSized("a2.gguf", 100, 'a')},
		{id: 3, kind: "model", name: "b.gguf", size: 50, path: writeSized("b1.gguf", 50, 'b')},
		{id: 4, kind: "model", name: "b.gguf", size: 50, path: writeSized("b2.gguf", 50, 'b')},
	}
	windows := []scanWindow{{findings: findings}}
	recs := computeRecommendations(nil, windows, windows[0])

	got := map[string]int64{}
	for _, r := range recs {
		if r.class == "remove" {
			got[r.target] = r.reclaim
		}
	}
	if len(got) != 2 {
		t.Fatalf("remove recommendations = %d, want 2: %#v", len(got), recs)
	}
	if got["a.gguf"] != 100 {
		t.Errorf("a.gguf reclaim = %d, want 100", got["a.gguf"])
	}
	if got["b.gguf"] != 50 {
		t.Errorf("b.gguf reclaim = %d, want 50", got["b.gguf"])
	}
}

func TestComputeRecommendationsRunningToolIsNotIdleWhenInstalledProbeFirst(t *testing.T) {
	var windows []scanWindow
	var id int64
	for wi := 0; wi < 2; wi++ {
		id++
		installedID := id
		id++
		runningID := id
		windows = append(windows, scanWindow{findings: []findingRec{
			{id: installedID, kind: "tool", name: "Ollama", detail: "~/.ollama"},
			{id: runningID, kind: "tool", name: "ollama.exe", detail: "1 proc", running: true},
		}})
	}
	recs := computeRecommendations(nil, windows, windows[len(windows)-1])
	for _, r := range recs {
		if r.class == "idle" && r.target == "ollama" {
			t.Fatalf("running tool was reported idle: %#v", r)
		}
	}

	var installedOnly []scanWindow
	for wi := 0; wi < 2; wi++ {
		id++
		installedOnly = append(installedOnly, scanWindow{findings: []findingRec{
			{id: id, kind: "tool", name: "Ollama", detail: "~/.ollama"},
		}})
	}
	recs = computeRecommendations(nil, installedOnly, installedOnly[len(installedOnly)-1])
	foundIdle := false
	for _, r := range recs {
		if r.class == "idle" && r.target == "ollama" {
			foundIdle = true
		}
	}
	if !foundIdle {
		t.Fatalf("positive control missing: installed-only tool did not produce the idle rec: %#v", recs)
	}
}
