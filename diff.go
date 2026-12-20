package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
)

// fabi diff — what changed between scans. The ledger holds every
// scan; `fabi diff` compares last-2, `fabi diff N` compares the
// latest against N scans back (a whole watch session's drift).
func runDiff(args []string) {
	l := openLedger()
	defer l.close()
	windows := loadScanWindows(localEvents(l.allEvents(), l.importedRanges()))
	if len(windows) < 2 {
		fmt.Println(tr("diff.need2"))
		return
	}
	back := 1
	if len(args) > 0 {
		fmt.Sscanf(args[0], "%d", &back)
	}
	if back < 1 || back >= len(windows) {
		back = len(windows) - 1
	}
	prev, latest := windows[len(windows)-1-back], windows[len(windows)-1]

	key := func(f findingRec) string {
		if f.kind == "tool" {
			return "tool:" + normalizeToolName(f.name) +
				map[bool]string{true: "|r", false: "|i"}[f.running]
		}
		return f.kind + ":" + strings.ToLower(f.name)
	}
	having := map[string]findingRec{}
	for _, f := range prev.findings {
		having[key(f)] = f
	}
	now := map[string]findingRec{}
	for _, f := range latest.findings {
		now[key(f)] = f
	}

	var added, removed []findingRec
	for k, f := range now {
		if _, ok := having[k]; !ok {
			added = append(added, f)
		}
	}
	for k, f := range having {
		if _, ok := now[k]; !ok {
			removed = append(removed, f)
		}
	}

	// resource.found rows with non-object payloads yield no finding;
	// without this note their absence reads as "the resource is gone".
	unreadable := prev.unreadable + latest.unreadable

	// --json: estate delta as structured data — scripts consume the
	// change detection without parsing the text layout.
	if jsonOut {
		mk := func(list []findingRec) []map[string]any {
			var out []map[string]any
			for _, f := range list {
				out = append(out, map[string]any{
					"kind": f.kind, "name": f.name,
					"detail": f.detail, "running": f.running,
					"size_bytes": f.size,
				})
			}
			return out
		}
		out := map[string]any{
			"from_ts":    prev.startTs,
			"to_ts":      latest.startTs,
			"scans_back": back,
			"appeared":   mk(added),
			"gone":       mk(removed),
		}
		if unreadable > 0 {
			out["unreadable_findings"] = unreadable
		}
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(b))
		return
	}

	fmt.Println()
	fmt.Println(trf("diff.hdr",
		time.UnixMilli(prev.startTs).Format("15:04"),
		time.UnixMilli(latest.startTs).Format("15:04"), back))
	fmt.Println("─────────────────────────────────────────────")
	if unreadable > 0 {
		fmt.Fprintf(os.Stderr,
			"fabi: diff: %d resource.found event(s) in the compared scans have payloads that are not readable as findings and were excluded from this comparison\n",
			unreadable)
	}
	if len(added) == 0 && len(removed) == 0 {
		fmt.Println(tr("diff.none"))
		return
	}
	for _, f := range added {
		fmt.Println(trf("diff.added", f.kind, f.name, trunc(f.detail, 50)))
	}
	for _, f := range removed {
		fmt.Println(trf("diff.removed", f.kind, f.name, trunc(f.detail, 50)))
	}
	fmt.Println(trf("diff.delta", len(added), len(removed)))
}
