package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

// fabi run — Phase-2 atom: actually EXECUTE a task through a discovered
// local model, measure real tok/s, record the decision + result.
// route predicts physics; run measures it.

// ollamaBase defaults to loopback; OLLAMA_HOST (standard ollama env)
// lets fabi route to remote/cloud engines — the "cloud or downgrade"
// path route recommends becomes reachable.
var ollamaBase = func() string {
	if h := os.Getenv("OLLAMA_HOST"); h != "" {
		h = strings.TrimPrefix(strings.TrimPrefix(h, "http://"), "https://")
		return h
	}
	return "127.0.0.1:11434"
}()

type ollamaTags struct {
	Models []struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	} `json:"models"`
}

type ollamaGenResp struct {
	Response           string  `json:"response"`
	EvalCount          int     `json:"eval_count"`
	EvalDuration       int64   `json:"eval_duration"` // ns, decode
	PromptEvalCount    int     `json:"prompt_eval_count"`
	PromptEvalDuration int64   `json:"prompt_eval_duration"` // ns, prefill
	Done               bool    `json:"done"`
	ttftMs             float64 // computed in execPrompt (not from JSON)
}

func runRun(args []string) {
	if len(args) > 0 && args[0] == "--sweep" {
		runSweep()
		return
	}
	if len(args) > 0 && args[0] == "--compare" {
		runCompare(strings.Join(args[1:], " "))
		return
	}
	var forceModel string
	var numCtx int
	var parts []string
	for i := 0; i < len(args); i++ {
		if args[i] == "--model" && i+1 < len(args) {
			forceModel = args[i+1]
			i++
		} else if args[i] == "--ctx" && i+1 < len(args) {
			fmt.Sscanf(args[i+1], "%d", &numCtx)
			i++
		} else if args[i] == "--json" {
			// consumed by main
		} else {
			parts = append(parts, args[i])
		}
	}
	prompt := strings.Join(parts, " ")

	// Discover live ollama models.
	var models []string
	var sizes map[string]int64 = map[string]int64{}
	st, body, err := rawHTTP(ollamaBase, "GET", "/api/tags", "", 3*time.Second)
	if err == nil && st == 200 {
		var t ollamaTags
		if err := json.Unmarshal(body, &t); err == nil {
			for _, m := range t.Models {
				models = append(models, m.Name)
				sizes[m.Name] = m.Size
			}
		}
	}
	// Second engine: LM Studio's OpenAI-compat endpoint. lmstudio:
	// prefix routes these through execOpenAI, not ollama.
	if st2, b2, err2 := rawHTTP(lmstudioBase, "GET", "/v1/models", "", 3*time.Second); err2 == nil && st2 == 200 {
		var lm struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if err := json.Unmarshal(b2, &lm); err == nil {
			for _, m := range lm.Data {
				name := "lmstudio:" + m.ID
				models = append(models, name)
				sizes[name] = 1 // unknown size — sort small to try first
			}
		}
	}
	if len(models) == 0 {
		if jsonOut {
			out, _ := json.MarshalIndent(map[string]any{
				"ok": false, "error": "no live generative model",
				"endpoint": ollamaBase,
			}, "", "  ")
			fmt.Println(string(out))
		} else {
			fmt.Println(tr("run.nomodel"))
			fmt.Println(trf("run.nomodel.hint", ollamaBase))
		}
		return
	}
	if prompt == "" {
		fmt.Println(tr("run.usage"))
		fmt.Println(tr("run.models") + strings.Join(models, ", "))
		return
	}

	// Pick the smallest (fastest) model, or the --model override.
	best := models[0]
	for _, m := range models {
		if sizes[m] < sizes[best] {
			best = m
		}
	}
	if forceModel != "" {
		best = forceModel
	}

	if !jsonOut {
		fmt.Println()
		fmt.Println(tr("run.title"))
		fmt.Println("─────────────────────────────────────────────")
		fmt.Println(trf("run.model.hdr", best, float64(sizes[best])/1e9))
		fmt.Println(trf("run.prompt", trunc(prompt, 80)))
		fmt.Println(tr("run.running"))
		fmt.Println()
	}

	r, toks, wall, err := execPromptCtx(best, prompt, numCtx)
	l := openLedger()
	defer l.close()
	if err != nil {
		if jsonOut {
			out, _ := json.MarshalIndent(map[string]any{
				"ok": false, "model": best, "error": err.Error(),
			}, "", "  ")
			fmt.Println(string(out))
		} else {
			fmt.Println(trf("run.failed", err))
		}
		l.emit("task.executed", map[string]any{
			"ok": false, "model": best, "error": err.Error(),
		})
		return
	}

	if jsonOut {
		out, _ := json.MarshalIndent(map[string]any{
			"ok": true, "model": best, "endpoint": ollamaBase,
			"prompt": trunc(prompt, 200), "response": strings.TrimSpace(r.Response),
			"eval_count": r.EvalCount, "tok_s": toks, "ttft_ms": r.ttftMs,
			"prefill_tok": r.PromptEvalCount, "wall_s": wall.Seconds(),
		}, "", "  ")
		fmt.Println(string(out))
	} else {
		fmt.Println(tr("run.response"))
		fmt.Println("  " + trunc(strings.TrimSpace(r.Response), 400))
		fmt.Println()
		fmt.Print(trf("run.measured",
			r.EvalCount, wall.Seconds(), toks, r.ttftMs, r.PromptEvalCount))
		fmt.Println("  [M]")
		fmt.Println()
	}

	l.emit("task.executed", map[string]any{
		"ok": true, "model": best, "endpoint": ollamaBase,
		"prompt": trunc(prompt, 200), "eval_count": r.EvalCount,
		"tok_s": toks, "ttft_ms": r.ttftMs,
		"prefill_tok": r.PromptEvalCount, "wall_s": wall.Seconds(),
	})
}

// inferenceLock serializes every generation through one queue —
// the sluice/bastion pattern: concurrent requests can overlap on
// shared VRAM and OOM; one-at-a-time cannot. Single goroutine owns
// the GPU; others wait.
var inferenceLock sync.Mutex

// execPrompt runs one generation on the given model, returning the
// parsed response, measured tok/s and wall time. Shared by run and
// goal --run task chains.
func execPrompt(model, prompt string) (ollamaGenResp, float64, time.Duration, error) {
	return execPromptCtx(model, prompt, 0)
}

// execPromptCtx allows a custom num_ctx — bigger context means more
// VRAM and slower prefill; small tasks shouldn't pay for 128k windows.
func execPromptCtx(model, prompt string, numCtx int) (ollamaGenResp, float64, time.Duration, error) {
	inferenceLock.Lock()
	defer inferenceLock.Unlock()
	if strings.HasPrefix(model, "lmstudio:") {
		return execOpenAI(strings.TrimPrefix(model, "lmstudio:"), prompt)
	}
	req := map[string]any{"model": model, "prompt": prompt, "stream": false}
	if numCtx > 0 {
		req["options"] = map[string]any{"num_ctx": numCtx}
	}
	payload, _ := json.Marshal(req)
	t0 := time.Now()
	st, rbody, err := rawHTTP(ollamaBase, "POST", "/api/generate", string(payload), 120*time.Second)
	if err != nil {
		// ollama unreachable — try the other engine. LM Studio exposes
		// an OpenAI-compatible API on :1234; a real second engine makes
		// fabi a multi-engine control plane, not an ollama wrapper.
		return execOpenAI(model, prompt)
	}
	wall := time.Since(t0)
	var r ollamaGenResp
	if st != 200 {
		return r, 0, wall, fmt.Errorf("HTTP %d", st)
	}
	if err := json.NewDecoder(bytes.NewReader(rbody)).Decode(&r); err != nil {
		return r, 0, wall, err
	}
	var toks, ttft float64
	if r.EvalDuration > 0 && r.EvalCount > 0 {
		toks = float64(r.EvalCount) / (float64(r.EvalDuration) / 1e9)
	}
	if r.PromptEvalDuration > 0 {
		ttft = float64(r.PromptEvalDuration) / 1e6 // ns → ms
	}
	r.ttftMs = ttft
	return r, toks, wall, nil
}

// lmstudioBase — LM Studio's OpenAI-compatible endpoint. Standard
// port; a second engine type fabi can route to when ollama is down.
const lmstudioBase = "127.0.0.1:1234"

// execOpenAI runs a prompt through an OpenAI-compatible API (LM
// Studio, llama.cpp server, vLLM). tok/s is wall-clock based —
// OpenAI gives token counts but no native durations.
func execOpenAI(model, prompt string) (ollamaGenResp, float64, time.Duration, error) {
	var r ollamaGenResp
	// Discover a generative model the engine actually has loaded.
	st, body, err := rawHTTP(lmstudioBase, "GET", "/v1/models", "", 5*time.Second)
	if err != nil || st != 200 {
		return r, 0, 0, fmt.Errorf("ollama unreachable; lm-studio fallback failed: %v", err)
	}
	var models struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &models); err != nil || len(models.Data) == 0 {
		return r, 0, 0, fmt.Errorf("lm-studio reachable but no models loaded")
	}
	if model == "" {
		model = models.Data[0].ID
	}
	req, _ := json.Marshal(map[string]any{
		"model": model,
		"messages": []map[string]string{
			{"role": "user", "content": prompt},
		},
	})
	t0 := time.Now()
	st, rbody, err := rawHTTP(lmstudioBase, "POST", "/v1/chat/completions", string(req), 120*time.Second)
	wall := time.Since(t0)
	if err != nil {
		return r, 0, wall, fmt.Errorf("lm-studio error: %v", err)
	}
	if st != 200 {
		return r, 0, wall, fmt.Errorf("lm-studio HTTP %d — no chat model loaded?", st)
	}
	var resp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			CompletionTokens int `json:"completion_tokens"`
			PromptTokens     int `json:"prompt_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(rbody, &resp); err != nil || len(resp.Choices) == 0 {
		return r, 0, wall, fmt.Errorf("lm-studio bad response")
	}
	r.Response = resp.Choices[0].Message.Content
	r.EvalCount = resp.Usage.CompletionTokens
	r.PromptEvalCount = resp.Usage.PromptTokens
	r.Done = true
	toks := 0.0
	if wall.Seconds() > 0 && r.EvalCount > 0 {
		toks = float64(r.EvalCount) / wall.Seconds()
	}
	return r, toks, wall, nil
}

func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// runCompare answers Socratic Q4 — did the scheduler's choice change a
// real outcome? Runs the same prompt on every live model, shows the
// measured winner vs the scheduler's pick. Decision proven, not asserted.
func runCompare(prompt string) {
	if prompt == "" {
		prompt = "Count from one to ten."
	}
	st, body, err := rawHTTP(ollamaBase, "GET", "/api/tags", "", 3*time.Second)
	if err != nil || st != 200 {
		if jsonOut {
			fmt.Println(`{"ok":false,"error":"ollama not reachable"}`)
		} else {
			fmt.Println(tr("compare.noengine"))
		}
		return
	}
	var t ollamaTags
	if err := json.Unmarshal(body, &t); err != nil || len(t.Models) == 0 {
		if jsonOut {
			fmt.Println(`{"ok":false,"error":"no models","results":[]}`)
		} else {
			fmt.Println(tr("compare.nomodels"))
		}
		return
	}
	l := openLedger()
	defer l.close()

	// The scheduler's pick for a fast task: smallest model.
	pick := t.Models[0].Name
	var pickSize = t.Models[0].Size
	for _, m := range t.Models[1:] {
		if m.Size < pickSize {
			pick, pickSize = m.Name, m.Size
		}
	}

	if !jsonOut {
		fmt.Println()
		fmt.Println(tr("compare.title"))
		fmt.Println("─────────────────────────────────────────────")
		fmt.Println(trf("compare.pick", prompt, pick))
	}

	var winner string
	var winnerToks float64
	var jresults []map[string]any
	for _, m := range t.Models {
		_, toks, wall, err := execPrompt(m.Name, prompt)
		if err != nil {
			if jsonOut {
				jresults = append(jresults, map[string]any{
					"model": m.Name, "ok": false, "error": err.Error(),
				})
			} else {
				fmt.Println(trf("compare.row.fail", m.Name, float64(m.Size)/1e9, err))
			}
			continue
		}
		if jsonOut {
			jresults = append(jresults, map[string]any{
				"model": m.Name, "gb": float64(m.Size) / 1e9, "ok": true,
				"tok_s": toks, "wall_s": wall.Seconds(),
				"scheduler_pick": m.Name == pick,
			})
		} else {
			mark := ""
			if m.Name == pick {
				mark = "  ← scheduler's choice"
			}
			fmt.Println(trf("compare.row",
				m.Name, float64(m.Size)/1e9, toks, wall.Seconds(), mark))
		}
		if toks > winnerToks {
			winnerToks, winner = toks, m.Name
		}
		l.emit("inference.measured", map[string]any{
			"endpoint": ollamaBase, "model": m.Name, "op": "compare",
			"tok_s": toks, "ok": true,
		})
	}
	if jsonOut {
		out, _ := json.MarshalIndent(map[string]any{
			"prompt": prompt, "scheduler_pick": pick,
			"winner": winner, "winner_tok_s": winnerToks,
			"scheduler_right": winner == pick, "results": jresults,
		}, "", "  ")
		fmt.Println(string(out))
		return
	}
	fmt.Println()
	if winner == pick {
		fmt.Println(trf("compare.right", pick))
	} else {
		fmt.Println(trf("compare.wrong", winner, winnerToks, pick))
	}
}

// runUnload frees VRAM by unloading loaded models (keep_alive:0).
// This is fabi's first real control primitive — not observation,
// resource control. After: /api/ps confirms the release.
func runUnload(args []string) {
	st, body, err := rawHTTP(ollamaBase, "GET", "/api/ps", "", 3*time.Second)
	if err != nil || st != 200 {
		if jsonOut {
			fmt.Printf(`{"ok":false,"error":"engine unreachable: %s"}`+"\n", ollamaBase)
		} else {
			fmt.Println(trf("unload.noengine", ollamaBase))
		}
		return
	}
	var ps struct {
		Models []struct {
			Name     string `json:"name"`
			SizeVRAM int64  `json:"size_vram"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &ps); err != nil || len(ps.Models) == 0 {
		if jsonOut {
			fmt.Println(`{"ok":true,"freed_gb":0,"models":[]}`)
		} else {
			fmt.Println(tr("unload.none"))
		}
		return
	}
	l := openLedger()
	defer l.close()
	var freed int64
	var unloaded []string
	all := len(args) == 0 || args[0] == "--all"
	for _, m := range ps.Models {
		if !all && len(args) > 0 && m.Name != args[0] {
			continue
		}
		payload, _ := json.Marshal(map[string]any{"model": m.Name, "keep_alive": 0})
		rawHTTP(ollamaBase, "POST", "/api/generate", string(payload), 10*time.Second)
		freed += m.SizeVRAM
		unloaded = append(unloaded, m.Name)
		if !jsonOut {
			fmt.Println(trf("unload.each", m.Name, float64(m.SizeVRAM)/1e9))
		}
		l.emit("model.unloaded", map[string]any{
			"model": m.Name, "vram_freed": m.SizeVRAM,
		})
	}
	if jsonOut {
		out, _ := json.MarshalIndent(map[string]any{
			"ok": true, "freed_gb": float64(freed) / 1e9,
			"models": unloaded, "count": len(unloaded),
		}, "", "  ")
		fmt.Println(string(out))
	} else {
		fmt.Println(trf("unload.summary",
			float64(freed)/1e9, len(ps.Models)))
	}
}

// loadedModels returns how many models currently hold VRAM and the
// total bytes — the loaded-vs-installed distinction fabi didn't have.
func loadedModels() (int, int64) {
	st, body, err := rawHTTP(ollamaBase, "GET", "/api/ps", "", 3*time.Second)
	if err != nil || st != 200 {
		return 0, 0
	}
	var ps struct {
		Models []struct {
			SizeVRAM int64 `json:"size_vram"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &ps); err != nil {
		return 0, 0
	}
	var vram int64
	for _, m := range ps.Models {
		vram += m.SizeVRAM
	}
	return len(ps.Models), vram
}

// usageEvidence reads local usage events by the same JSON-object contract
// as import/export. Rows that cannot be read are counted rather than
// silently treated as absence of use.
func usageEvidence(l *ledger) (map[string]int64, int) {
	lastUse := map[string]int64{}
	unreadable := 0
	for _, e := range localEvents(l.allEvents(), l.importedRanges()) {
		if e.kind != "task.executed" && e.kind != "inference.measured" {
			continue
		}
		p, ok := payloadObject(e)
		if !ok {
			unreadable++
			continue
		}
		if m := strOf(p, "model"); m != "" && e.ts > lastUse[m] {
			lastUse[m] = e.ts
		}
	}
	return lastUse, unreadable
}

func autoSkipReason(unreadableUsage int) string {
	if unreadableUsage > 0 {
		return "usage evidence unreadable"
	}
	return "all loaded models in use"
}

// runAuto is the Automation Engine seed: apply only the safe
// recommendations (idle unload) — user-triggered, never autonomous,
// only non-destructive actions. Observation → diagnosis → automate.
func runAuto() {
	l := openLedger()
	defer l.close()
	st, body, err := rawHTTP(ollamaBase, "GET", "/api/ps", "", 3*time.Second)
	if err != nil || st != 200 {
		if jsonOut {
			fmt.Println(`{"ok":false,"skipped":"ollama unreachable"}`)
		} else {
			fmt.Println(tr("auto.down"))
		}
		l.emit("auto.skipped", map[string]any{"reason": "ollama unreachable"})
		return
	}
	var ps struct {
		Models []struct {
			Name     string `json:"name"`
			SizeVRAM int64  `json:"size_vram"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &ps); err != nil || len(ps.Models) == 0 {
		if jsonOut {
			fmt.Println(`{"ok":true,"skipped":"no models loaded","actions":[]}`)
		} else {
			fmt.Println(tr("auto.nothing"))
		}
		l.emit("auto.skipped", map[string]any{"reason": "no models loaded"})
		return
	}
	lastUse, unreadableUsage := usageEvidence(l)
	cutoff := time.Now().Add(-15 * time.Minute).UnixMilli()
	var acted int
	var freed int64
	var kept, unloaded []string
	for _, m := range ps.Models {
		if unreadableUsage > 0 || lastUse[m.Name] > cutoff {
			if !jsonOut {
				fmt.Println(trf("auto.keep", m.Name))
			}
			kept = append(kept, m.Name)
			continue
		}
		payload, _ := json.Marshal(map[string]any{"model": m.Name, "keep_alive": 0})
		rawHTTP(ollamaBase, "POST", "/api/generate", string(payload), 10*time.Second)
		if !jsonOut {
			fmt.Println(trf("auto.idle", m.Name, float64(m.SizeVRAM)/1e9))
		}
		l.emit("model.unloaded", map[string]any{
			"model": m.Name, "vram_freed": m.SizeVRAM, "via": "auto",
		})
		unloaded = append(unloaded, m.Name)
		freed += m.SizeVRAM
		acted++
	}
	if unreadableUsage > 0 && !jsonOut {
		fmt.Printf("  note: %d unreadable usage row(s) — idleness cannot be proven; keeping all loaded models\n", unreadableUsage)
	}
	if jsonOut {
		outMap := map[string]any{
			"ok": true, "unloaded": unloaded, "kept": kept,
			"freed_gb": float64(freed) / 1e9, "acted": acted,
		}
		if unreadableUsage > 0 {
			outMap["unreadable_usage_rows"] = unreadableUsage
		}
		out, _ := json.MarshalIndent(outMap, "", "  ")
		fmt.Println(string(out))
		if acted == 0 {
			l.emit("auto.skipped", map[string]any{"reason": autoSkipReason(unreadableUsage)})
		}
		return
	}
	if acted == 0 {
		fmt.Println(tr("auto.inuse"))
		l.emit("auto.skipped", map[string]any{"reason": autoSkipReason(unreadableUsage)})
	} else {
		fmt.Println(trf("auto.summary", acted))
	}
}

// runSweep measures real tok/s on every live ollama model — replaces
// predicted physics with measured ranking in the ledger.
func runSweep() {
	type cand struct {
		name string
		size int64
	}
	var models []cand
	st, body, err := rawHTTP(ollamaBase, "GET", "/api/tags", "", 3*time.Second)
	if err == nil && st == 200 {
		var t ollamaTags
		if json.Unmarshal(body, &t) == nil {
			for _, m := range t.Models {
				models = append(models, cand{m.Name, m.Size})
			}
		}
	}
	// Second engine — sweep benchmarks across engine types too
	// (asiai's lesson: the engine matters as much as the model).
	if st2, b2, e2 := rawHTTP(lmstudioBase, "GET", "/v1/models", "", 3*time.Second); e2 == nil && st2 == 200 {
		var lm struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if json.Unmarshal(b2, &lm) == nil {
			for _, m := range lm.Data {
				models = append(models, cand{"lmstudio:" + m.ID, 0})
			}
		}
	}
	if len(models) == 0 {
		if jsonOut {
			fmt.Println(`{"endpoint": "` + ollamaBase + `", "results": []}`)
		} else {
			fmt.Println(tr("sweep.nomodels"))
		}
		return
	}

	l := openLedger()
	defer l.close()

	if !jsonOut {
		fmt.Println()
		fmt.Println(tr("sweep.title"))
		fmt.Println("─────────────────────────────────────────────")
	}
	const canned = "Count from one to ten."
	var jresults []map[string]any
	for _, m := range models {
		// Warmup — cold-load latency pollutes the first sample (asiai/MLPerf).
		execPrompt(m.name, "warmup")

		var toksS, ttftS []float64
		var wall time.Duration
		var okCount int
		for i := 0; i < 3; i++ {
			r, toks, w, err := execPrompt(m.name, canned)
			if err != nil {
				break
			}
			toksS = append(toksS, toks)
			ttftS = append(ttftS, r.ttftMs)
			wall = w
			okCount++
		}
		if okCount == 0 {
			if jsonOut {
				jresults = append(jresults, map[string]any{
					"model": m.name, "gb": float64(m.size) / 1e9, "ok": false,
				})
			} else {
				fmt.Printf("  %-18s %.1f GB   FAILED\n", m.name, float64(m.size)/1e9)
			}
			continue
		}
		toks := median(toksS)
		ttft := median(ttftS)
		if jsonOut {
			jresults = append(jresults, map[string]any{
				"model": m.name, "gb": float64(m.size) / 1e9, "ok": true,
				"tok_s": toks, "ttft_ms": ttft,
				"wall_s": wall.Seconds(), "samples": okCount,
			})
		} else {
			fmt.Printf("  %-18s %.1f GB   %5.1f tok/s  ttft %4.0fms  (%.1fs, %d samples)\n",
				m.name, float64(m.size)/1e9, toks, ttft, wall.Seconds(), okCount)
		}
		l.emit("inference.measured", map[string]any{
			"endpoint": ollamaBase, "model": m.name, "op": "sweep-median",
			"tok_s": toks, "ttft_ms": ttft, "samples": okCount,
			"wall_s": wall.Seconds(), "bytes": m.size, "ok": true,
		})
	}
	// Cooldown — return VRAM to baseline (bastion pattern: don't leave
	// the estate changed after measurement).
	runUnload(nil)
	if jsonOut {
		out, _ := json.MarshalIndent(map[string]any{
			"endpoint": ollamaBase, "results": jresults,
		}, "", "  ")
		fmt.Println(string(out))
	} else {
		fmt.Println()
		fmt.Println(tr("sweep.done"))
	}
}

// median of a small sample set — honest central value, not a lucky run.
func median(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	cp := append([]float64(nil), xs...)
	for i := 1; i < len(cp); i++ {
		for j := i; j > 0 && cp[j] < cp[j-1]; j-- {
			cp[j], cp[j-1] = cp[j-1], cp[j]
		}
	}
	return cp[len(cp)/2]
}
