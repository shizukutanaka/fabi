package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
)

// fabi goal — Goal → Task → Capability → Model → Hardware (SPEC #6, #30).
// The user states a purpose; physics decides what's feasible.

// goalTaskMap: purpose keywords → task profile names.
var goalTaskMap = []struct {
	kws   []string
	tasks []string
}{
	{[]string{"homepage", "website", "site", "ホームページ", "ページ"}, []string{"planning", "code_review", "image_gen"}},
	{[]string{"translate", "翻訳"}, []string{"translate"}},
	{[]string{"image", "picture", "画像", "写真", "generate"}, []string{"image_gen"}},
	{[]string{"video", "動画"}, []string{"video"}},
	{[]string{"summarize", "summary", "要約", "まとめ"}, []string{"summarize"}},
	{[]string{"research", "search", "研究", "調査", "find"}, []string{"search", "reasoning"}},
	{[]string{"code", "program", "build", "make", "作成", "作る", "実装"}, []string{"planning", "code_review"}},
	{[]string{"accounting", "invoice", "経理", "請求", "receipt"}, []string{"ocr", "reasoning"}},
	{[]string{"meeting", "minutes", "議事録"}, []string{"summarize", "reasoning"}},
	{[]string{"email", "mail", "メール", "letter"}, []string{"summarize", "translate"}},
}

type evalResult struct {
	task    string
	profile taskProfile
	toks    float64
	latency float64
	fitVRAM bool
	verdict string
}

func evalTask(tp taskProfile, gpuName string, vramMiB float64) evalResult {
	resident := modelBytes[tp.modelClass]
	fitVRAM := float64(resident)/1048576 <= vramMiB

	// Image gen isn't token-decode bound — verdict is VRAM fit only.
	if tp.modelClass == "img" {
		v := "VRAM FIT (gen time varies)"
		if !fitVRAM {
			v = "DOESN'T FIT"
		}
		return evalResult{"", tp, 0, 0, fitVRAM, v}
	}

	bw := bandwidthForGPU(gpuName)
	toks := bw * 1e9 / float64(resident)
	latency := float64(tp.outTokens) / toks
	verdict := "LOCAL OK"
	switch {
	case !fitVRAM:
		verdict = "DOESN'T FIT"
	case latency <= tp.latencyS:
		verdict = "LOCAL OK"
	case latency <= tp.latencyS*3:
		verdict = "POSSIBLE (slow)"
	default:
		verdict = "TOO SLOW"
	}
	return evalResult{"", tp, toks, latency, fitVRAM, verdict}
}

func runGoal(args []string) {
	var doRun bool
	var parts []string
	for _, a := range args {
		if a == "--run" {
			doRun = true
		} else {
			parts = append(parts, a)
		}
	}
	goal := strings.Join(parts, " ")
	if goal == "" {
		fmt.Println(tr("goal.usage"))
		fmt.Println(tr("goal.example"))
		return
	}

	// Goal → tasks via keyword match (first match wins; default is generic).
	var tasks []string
	gl := strings.ToLower(goal)
	for _, m := range goalTaskMap {
		for _, kw := range m.kws {
			if strings.Contains(gl, kw) {
				tasks = m.tasks
				break
			}
		}
		if tasks != nil {
			break
		}
	}
	if tasks == nil {
		tasks = []string{"planning", "reasoning"}
	}

	// Hardware from ledger (latest gpu finding with metrics).
	l := openLedger()
	defer l.close()
	var vramMiB float64
	var gpuName string
	for _, e := range localEvents(l.events("resource.found"), l.importedRanges()) {
		if strings.Contains(e.payload, `"kind":"gpu"`) &&
			!strings.Contains(e.payload, "unattributed") {
			var p struct {
				Name    string             `json:"name"`
				Metrics map[string]float64 `json:"metrics"`
			}
			if err := json.Unmarshal([]byte(e.payload), &p); err == nil && p.Metrics != nil {
				if t := p.Metrics["vram_total_mib"]; t > 0 {
					vramMiB = t
					gpuName = p.Name
				}
			}
		}
	}

	fmt.Println()
	if !jsonOut {
		fmt.Println(trf("goal.hdr", goal))
		fmt.Println("─────────────────────────────────────────────")
		fmt.Println(trf("goal.tasks", len(tasks), strings.Join(tasks, ", ")))
		if gpuName != "" {
			fmt.Println(trf("goal.hw", gpuName, vramMiB/1024))
		} else {
			fmt.Println(tr("goal.nogpu"))
		}
		fmt.Println()
	}

	ok := 0
	var jtasks []map[string]any
	for _, tn := range tasks {
		tp, has := taskProfiles[tn]
		if !has {
			continue
		}
		r := evalTask(tp, gpuName, vramMiB)
		r.task = tn
		if !jsonOut {
			if tp.modelClass == "img" {
				fmt.Println(trf("goal.row.diff", tn, tp.modelClass, r.verdict))
			} else {
				fmt.Println(trf("goal.row.toks",
					tn, tp.modelClass, r.toks, r.latency, tp.latencyS, r.verdict))
			}
		}
		if r.verdict == "LOCAL OK" {
			ok++
		}
		jtasks = append(jtasks, map[string]any{
			"task": tn, "class": tp.modelClass, "verdict": r.verdict,
			"tok_s": r.toks, "latency_s": r.latency, "target_s": tp.latencyS,
		})
	}
	if jsonOut {
		out, _ := json.MarshalIndent(map[string]any{
			"goal": goal, "tasks": jtasks,
			"local_ok": ok, "total": len(tasks),
			"gpu": gpuName, "vram_mib": vramMiB,
		}, "", "  ")
		fmt.Println(string(out))
		l.emit("goal.evaluated", map[string]any{
			"goal": goal, "tasks": tasks,
			"local_ok": ok, "gpu": gpuName, "vram_mib": vramMiB,
		})
		return
	}
	fmt.Println()
	fmt.Print(trf("goal.verdict", ok, len(tasks)))
	switch {
	case ok == len(tasks):
		fmt.Println(tr("goal.go"))
	case ok == 0:
		fmt.Println(tr("goal.cloud"))
	default:
		fmt.Println(tr("goal.hybrid"))
	}
	fmt.Println()

	l.emit("goal.evaluated", map[string]any{
		"goal": goal, "tasks": tasks,
		"local_ok": ok, "gpu": gpuName, "vram_mib": vramMiB,
	})

	if doRun {
		runGoalTask(l, goal, tasks)
	}
}

// runGoalTask picks the first text-generatable task and executes it on
// the fastest measured local model — spec's core UX: purpose only.
func runGoalTask(l *ledger, goal string, tasks []string) {
	prompts := map[string]string{
		"planning":    "You are a planner. Produce a short 5-step plan for: " + goal,
		"code_review": "Briefly list quality risks for: " + goal,
		"summarize":   "Summarize in one sentence what this means: " + goal,
		"translate":   "Translate to English: " + goal,
		"reasoning":   "Explain briefly: " + goal,
		"search":      "List 3 key questions to research about: " + goal,
		"ocr":         "Briefly describe how to extract text for: " + goal,
	}
	var prev string
	var executed int
	var skipped []string
	unreadableNotePrinted := false
	for _, tn := range tasks {
		p, ok := prompts[tn]
		if !ok {
			skipped = append(skipped, tn)
			continue
		}
		if prev != "" {
			p += "\n\nContext from previous step:\n" + trunc(prev, 600)
		}
		model, unreadableInference := modelForTaskWithEvidence(taskProfiles[tn])
		if unreadableInference > 0 && !unreadableNotePrinted {
			fmt.Fprintf(os.Stderr,
				"fabi: goal: %d inference.measured event(s) have payloads that are not JSON objects and were excluded from measured tok/s scheduling\n",
				unreadableInference)
			unreadableNotePrinted = true
		}
		fmt.Printf("── step %d: %s → %s ──\n", executed+1, tn, model)
		r, toks, wall, err := execPrompt(model, p)
		if err != nil {
			fmt.Println(trf("goal.failed", err))
			break
		}
		fmt.Println(trf("goal.step.result", toks, wall.Seconds(),
			trunc(strings.TrimSpace(r.Response), 200)))
		payload := map[string]any{
			"ok": true, "model": model, "task": tn, "goal": goal,
			"step": executed + 1, "eval_count": r.EvalCount,
			"tok_s": toks, "wall_s": wall.Seconds(),
		}
		if unreadableInference > 0 {
			payload["unreadable_inference_rows"] = unreadableInference
		}
		l.emit("task.executed", payload)
		executed++
		prev = r.Response
	}
	if len(skipped) > 0 {
		fmt.Println()
		fmt.Println(tr("goal.skipped"))
		for _, s := range skipped {
			fmt.Println("  - " + s)
		}
		// Actionable hint: ComfyUI is the estate's image engine. If it's
		// installed but down, starting it enables these tasks — route
		// the user to the fix instead of a dead end.
		if st, _, err := rawHTTP("127.0.0.1:8188", "GET", "/", "", 2*time.Second); err == nil && st > 0 {
			fmt.Println(tr("goal.comfy.up"))
		} else {
			fmt.Println(tr("goal.comfy.idle"))
		}
	}
	if executed == 0 {
		fmt.Println()
		fmt.Println(tr("goal.notext"))
	} else {
		fmt.Println(trf("goal.chain", executed))
	}
}

// modelForTask is the real scheduler (CARROT-lite): quality-first
// under a latency constraint. Prefer the LARGEST model whose measured
// throughput can meet the task's latency target; if nothing meets it,
// take the fastest available. Measured tok/s beats physics.
func modelForTask(tp taskProfile) string {
	model, _ := modelForTaskWithEvidence(tp)
	return model
}

func modelForTaskWithEvidence(tp taskProfile) (string, int) {
	st, body, err := rawHTTP(ollamaBase, "GET", "/api/tags", "", 3*time.Second)
	if err != nil || st != 200 {
		return "", 0
	}
	var t ollamaTags
	if err := json.Unmarshal(body, &t); err != nil || len(t.Models) == 0 {
		return "", 0
	}
	l := openLedger()
	defer l.close()
	measured, unreadable := measuredTokSWithUnreadable(l)
	bw := gpuBandwidth(l)

	var best, fastest string
	var bestSize, fastestToks int64
	for _, m := range t.Models {
		mToks := measured[m.Name]
		if mToks <= 0 && m.Size > 0 {
			mToks = bw * 1e9 / float64(m.Size) // physics fallback
		}
		if int64(mToks) > fastestToks {
			fastestToks = int64(mToks)
			fastest = m.Name
		}
		// Does this model meet the latency target?
		est := float64(tp.outTokens) / mToks
		if est <= tp.latencyS && m.Size > bestSize {
			best, bestSize = m.Name, m.Size
		}
	}
	if best != "" {
		return best, unreadable
	}
	return fastest, unreadable // nothing meets target — minimize damage
}

// gpuBandwidth returns measured GPU memory bandwidth from ledger
// resource.found events — same source route uses.
func gpuBandwidth(l *ledger) float64 {
	var gpuName string
	for _, e := range localEvents(l.events("resource.found"), l.importedRanges()) {
		if strings.Contains(e.payload, `"kind":"gpu"`) &&
			!strings.Contains(e.payload, "unattributed") {
			var p struct{ Name string }
			if err := json.Unmarshal([]byte(e.payload), &p); err == nil {
				gpuName = p.Name
			}
		}
	}
	return bandwidthForGPU(gpuName)
}

// measuredTokS collects median tok/s per model from inference.measured.
func measuredTokS(l *ledger) map[string]float64 {
	out, _ := measuredTokSWithUnreadable(l)
	return out
}

func measuredTokSWithUnreadable(l *ledger) (map[string]float64, int) {
	out := map[string]float64{}
	var xs = map[string][]float64{}
	unreadable := 0
	for _, e := range localEvents(l.events("inference.measured"), l.importedRanges()) {
		p, ok := payloadObject(e)
		if !ok {
			unreadable++
			continue
		}
		if v, ok := p["tok_s"].(float64); ok && v > 0 {
			xs[strOf(p, "model")] = append(xs[strOf(p, "model")], v)
		}
	}
	for m, vals := range xs {
		out[m] = median(vals)
	}
	return out, unreadable
}

// bestLocalModel picks the smallest model on ollama.
func bestLocalModel() string {
	st, body, err := rawHTTP(ollamaBase, "GET", "/api/tags", "", 3*time.Second)
	if err != nil || st != 200 {
		// ollama down — try the other engine. lmstudio: prefix tells
		// execPrompt which engine owns this model (multi-engine routing).
		return lmstudioModel()
	}
	var t ollamaTags
	if err := json.Unmarshal(body, &t); err != nil || len(t.Models) == 0 {
		return ""
	}
	best := t.Models[0].Name
	var bestSize int64 = t.Models[0].Size
	for _, m := range t.Models[1:] {
		if m.Size < bestSize {
			best, bestSize = m.Name, m.Size
		}
	}
	return best
}

// lmstudioModel finds a loaded model on the OpenAI-compatible engine.
// "lmstudio:" prefix routes the caller away from ollama entirely.
func lmstudioModel() string {
	st, body, err := rawHTTP(lmstudioBase, "GET", "/v1/models", "", 3*time.Second)
	if err != nil || st != 200 {
		return ""
	}
	var m struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &m); err != nil || len(m.Data) == 0 {
		return ""
	}
	return "lmstudio:" + m.Data[0].ID
}
