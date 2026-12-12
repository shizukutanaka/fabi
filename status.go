package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// fabi status — one-line machine health from the ledger.
// The fastest possible answer: estate, gaps, and how old the data is.

// latestGPUSample returns the newest GPU measurement (util %, temp °C,
// VRAM used/total in MiB) recorded as a measurement.sampled event, or
// zeros when no scan has sampled the GPU yet. Shared by `fabi status`
// and the tray face of `fabi watch --tray` so both read the same truth.
func latestGPUSample(events []ledgerEvent) (util, tempC, vramUsedMiB, vramTotalMiB float64) {
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.kind != "measurement.sampled" || !strings.Contains(e.payload, "gpu_util") {
			continue
		}
		p, ok := payloadObject(e)
		if !ok {
			continue
		}
		if _, isNum := p["gpu_util"].(float64); !isNum {
			continue
		}
		return numOf(p, "gpu_util"), numOf(p, "gpu_temp_c"),
			numOf(p, "vram_used_mib"), numOf(p, "vram_total_mib")
	}
	return 0, 0, 0, 0
}

// latestInference returns the newest readable inference.measured
// sample (tok/s and model). Rows that are not JSON objects or whose
// tok_s is not a positive number are skipped — a malformed newest row
// must not hide older measurements. Shared by `fabi status` and
// `fabi tui` so both read the same truth.
func latestInference(events []ledgerEvent) (tok float64, model string) {
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.kind != "inference.measured" {
			continue
		}
		p, ok := payloadObject(e)
		if !ok {
			continue
		}
		if v := numOf(p, "tok_s"); v > 0 {
			return v, strOf(p, "model")
		}
	}
	return 0, ""
}

func runStatus() {
	l := openLedger()
	defer l.close()

	events := localEvents(l.allEvents(), l.importedRanges())
	if len(events) == 0 {
		fmt.Println(tr("status.empty.ledger"))
		return
	}
	windows := loadScanWindows(events)
	if len(windows) == 0 {
		fmt.Println(tr("status.empty.scans"))
		return
	}
	latest := windows[len(windows)-1]

	var running, installed, services, hidden, deadWSL, models int
	var gpuUtil, gpuTemp, vramUsed, vramTotal float64
	for _, f := range latest.findings {
		switch {
		case f.kind == "tool" && f.running:
			running++
		case f.kind == "tool":
			installed++
		case f.kind == "service":
			services++
			if strings.Contains(f.detail, "owner not visible") {
				hidden++
			}
		case f.kind == "model":
			models++
		case f.kind == "runtime" && strings.Contains(f.detail, "vhdx MISSING"):
			deadWSL++
		}
	}
	// GPU util from latest measurement.sampled
	gpuUtil, gpuTemp, vramUsed, vramTotal = latestGPUSample(events)

	// Latest measured inference (the heartbeat of execution).
	lastToks, lastModel := latestInference(events)

	age := time.Since(time.UnixMilli(latest.startTs))
	stale := ""
	if age > 24*time.Hour {
		stale = trf("status.stale", age.Hours())
	}
	// Watch-daemon liveness — a recent ui.state event means fabi watch is alive.
	var watchTs int64
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].kind == "ui.state" {
			watchTs = events[i].ts
			break
		}
	}
	watchAgeMin := int64(-1)
	if watchTs > 0 {
		watchAgeMin = time.Since(time.UnixMilli(watchTs)).Milliseconds() / 60000
	}

	// --json: the one-line health becomes a machine-readable object —
	// same numbers, scriptable.
	if jsonOut {
		n, vram := loadedModels()
		outMap := map[string]any{
			"running": running, "installed_idle": installed,
			"services": services, "hidden_services": hidden,
			"models": models, "dead_wsl": deadWSL,
			"gpu_util_pct": gpuUtil, "gpu_temp_c": gpuTemp,
			"vram_used_mib": vramUsed, "vram_total_mib": vramTotal,
			"last_tok_s": lastToks, "last_model": lastModel,
			"loaded_models": n, "loaded_vram_bytes": vram,
			"scan_age_s": age.Seconds(), "data_dir": dataDirForDisplay(),
			"watch_age_min": watchAgeMin,
		}
		if latest.unreadable > 0 {
			outMap["unreadable_findings"] = latest.unreadable
		}
		out, _ := json.MarshalIndent(outMap, "", "  ")
		fmt.Println(string(out))
		return
	}

	fmt.Print(trf("status.line",
		running, installed, services, hidden, models,
		gpuUtil, gpuTemp, vramUsed/1024, vramTotal/1024))
	if deadWSL > 0 {
		fmt.Printf(" | dead-wsl %d", deadWSL)
	}
	if latest.unreadable > 0 {
		fmt.Printf(" | unreadable %d", latest.unreadable)
	}
	if lastToks > 0 {
		fmt.Printf(" | %.0f tok/s %s", lastToks, lastModel)
	}
	// Loaded-model state — installed ≠ loaded. Which models hold VRAM?
	if n, vram := loadedModels(); n > 0 {
		fmt.Printf(" | loaded %d (%.1f GB)", n, float64(vram)/1e9)
	}
	if watchAgeMin >= 0 {
		if watchAgeMin < 10 {
			fmt.Printf(" | watch %dm", watchAgeMin)
		} else {
			fmt.Printf(" | watch stale %dm", watchAgeMin)
		}
	}
	fmt.Println(stale)
	fmt.Println(tr("status.hint"))
}
