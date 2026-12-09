package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// fabi ledger — the single truth is queryable (SPEC #60).

func runLedgerCmd(args []string) {
	l := openLedger()
	defer l.close()
	if l.db == nil {
		fmt.Println(tr("ledger.nodb"))
		return
	}

	sub := "stats"
	var rest []string
	for _, a := range args {
		if a == "--json" {
			jsonOut = true
		} else {
			rest = append(rest, a)
		}
	}
	if len(rest) > 0 {
		sub = rest[0]
	}
	switch sub {
	case "stats", "":
		ledgerStats(l)
	case "events":
		kind := ""
		n := 10
		rest := args[1:]
		for i := 0; i < len(rest); i++ {
			switch rest[i] {
			case "-n", "--n":
				if i+1 < len(rest) {
					n, _ = strconv.Atoi(rest[i+1])
					i++
				}
			case "--kind", "-k":
				if i+1 < len(rest) {
					kind = rest[i+1]
					i++
				}
			case "--json":
				jsonOut = true
			}
		}
		ledgerTail(l, kind, n)
	case "export":
		ledgerExport(l)
	case "import":
		var iargs []string
		for _, a := range args[1:] {
			if a == "--json" {
				jsonOut = true
			} else {
				iargs = append(iargs, a)
			}
		}
		if len(iargs) < 1 {
			fmt.Println(tr("ledger.usage.import"))
			return
		}
		ledgerImport(l, iargs[0])
	default:
		fmt.Println(tr("ledger.usage"))
	}
}

func ledgerStats(l *ledger) {
	var total int64
	l.db.QueryRow("SELECT COUNT(*) FROM events").Scan(&total)
	var minTs, maxTs int64
	l.db.QueryRow("SELECT COALESCE(MIN(ts),0), COALESCE(MAX(ts),0) FROM events").Scan(&minTs, &maxTs)

	// --json: ledger stats as structured data — the append-only truth
	// becomes queryable by scripts.
	if jsonOut {
		byKind := map[string]int64{}
		rows, err := l.db.Query("SELECT kind, COUNT(*) FROM events GROUP BY kind")
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var k string
				var c int64
				rows.Scan(&k, &c)
				byKind[k] = c
			}
		}
		byOS := scansByOS(l)
		out, _ := json.MarshalIndent(map[string]any{
			"events": total, "first_ts": minTs, "last_ts": maxTs,
			"by_kind": byKind, "scans_by_os": byOS,
		}, "", "  ")
		fmt.Println(string(out))
		return
	}

	fmt.Println()
	fmt.Println(tr("ledger.title"))
	fmt.Println("─────────────────────────────────────────────")
	dir, _ := ledgerDir()
	if st, err := os.Stat(filepath.Join(dir, "ledger.db")); err == nil {
		fmt.Println(trf("ledger.file", filepath.Join(dir, "ledger.db"),
			float64(st.Size())/1024))
	}
	fmt.Println(trf("ledger.events.count", total))
	if minTs > 0 {
		fmt.Println(trf("ledger.range",
			time.UnixMilli(minTs).Format("2006-01-02 15:04"),
			time.UnixMilli(maxTs).Format("2006-01-02 15:04")))
	}
	fmt.Println()
	fmt.Println(tr("ledger.bykind"))
	rows, err := l.db.Query("SELECT kind, COUNT(*) FROM events GROUP BY kind ORDER BY COUNT(*) DESC")
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var k string
			var c int64
			rows.Scan(&k, &c)
			fmt.Printf("  %-28s %d\n", k, c)
		}
	}

	// Source breakdown: after `fabi ledger import`, events from other
	// machines live here too. scan.started carries goos — count scans
	// per OS so a merged estate still shows where each piece came from.
	fmt.Println()
	fmt.Println(tr("ledger.byos"))
	byOS := scansByOS(l)
	oses := make([]string, 0, len(byOS))
	for g := range byOS {
		oses = append(oses, g)
	}
	sort.Strings(oses)
	var osTotal int64
	for _, g := range oses {
		tag := ""
		if g == runtime.GOOS {
			tag = " (this machine)"
		}
		fmt.Printf("  %-12s %d scan(s)%s\n", g, byOS[g], tag)
		osTotal += byOS[g]
	}
	if osTotal == 0 {
		fmt.Println(tr("list.none"))
	}
}

// scansByOS counts scan.started events per payload goos. The parse
// happens in Go, not SQL json_extract, on purpose: one malformed-JSON
// payload made the SQL query fail outright (the whole breakdown went
// silently empty), and rows without a string goos — non-object legacy
// payloads, a missing field — grouped under NULL, which scanned as a
// blank label with count 0. Every scan is counted exactly once here;
// a payload with no string goos lands in the "(unknown)" bucket so
// the scan stays visible instead of being reported as zero.
func scansByOS(l *ledger) map[string]int64 {
	byOS := map[string]int64{}
	for _, e := range l.events("scan.started") {
		name := "(unknown)"
		var p map[string]any
		if json.Unmarshal([]byte(e.payload), &p) == nil {
			if g, ok := p["goos"].(string); ok && g != "" {
				name = g
			}
		}
		byOS[name]++
	}
	return byOS
}

func ledgerTail(l *ledger, kind string, n int) {
	if n <= 0 {
		n = 10
	}
	query := "SELECT ts, kind, payload FROM events "
	args := []any{}
	if kind != "" {
		query += "WHERE kind = ? "
		args = append(args, kind)
	}
	query += "ORDER BY id DESC LIMIT ?"
	args = append(args, n)

	rows, err := l.db.Query(query, args...)
	if err != nil {
		fmt.Println("fabi: ledger query failed:", err)
		return
	}
	defer rows.Close()
	if jsonOut {
		var jev []map[string]any
		for rows.Next() {
			var ts int64
			var k, payload string
			rows.Scan(&ts, &k, &payload)
			jev = append(jev, map[string]any{
				"ts": ts, "kind": k, "payload": payload,
				"time": time.UnixMilli(ts).Format("15:04:05.000"),
			})
		}
		out, _ := json.MarshalIndent(map[string]any{
			"kind": kind, "limit": n, "events": jev,
		}, "", "  ")
		fmt.Println(string(out))
		return
	}
	fmt.Println()
	fmt.Println(trf("ledger.events.hdr", n, kindSuffix(kind)))
	fmt.Println("─────────────────────────────────────────────")
	for rows.Next() {
		var ts int64
		var k, payload string
		rows.Scan(&ts, &k, &payload)
		fmt.Printf("%s  %-24s %s\n",
			time.UnixMilli(ts).Format("15:04:05.000"),
			k, truncate(payload, 90))
	}
}

// exportablePayload reports whether payload satisfies the contract
// importJSONL enforces: a JSON object. Legacy rows written before that
// guard existed can hold anything else (arrays, scalars, invalid JSON).
// Embedding such a payload via json.RawMessage either fails the marshal
// — which used to surface as a silently empty output line — or produces
// a line import rejects, so the loss only appeared at re-import time.
// Export decides per row instead and reports every skip.
func exportablePayload(payload string) bool {
	var obj map[string]json.RawMessage
	return json.Unmarshal([]byte(payload), &obj) == nil && obj != nil
}

func ledgerExport(l *ledger) {
	rows, err := l.db.Query("SELECT id, ts, kind, payload FROM events ORDER BY id")
	if err != nil {
		fmt.Fprintln(os.Stderr, "fabi: export failed:", err)
		return
	}
	defer rows.Close()
	var total, exported, skipped int
	for rows.Next() {
		total++
		var e ledgerEvent
		if err := rows.Scan(&e.id, &e.ts, &e.kind, &e.payload); err != nil {
			skipped++
			fmt.Fprintln(os.Stderr, "fabi: export: unreadable row skipped:", err)
			continue
		}
		if !exportablePayload(e.payload) {
			skipped++
			fmt.Fprintf(os.Stderr,
				"fabi: export: skipped event id=%d ts=%d kind=%s: payload is not a JSON object\n",
				e.id, e.ts, e.kind)
			continue
		}
		out, err := json.Marshal(map[string]any{
			"ts": e.ts, "kind": e.kind, "payload": json.RawMessage(e.payload),
		})
		if err != nil {
			skipped++
			fmt.Fprintf(os.Stderr,
				"fabi: export: skipped event id=%d ts=%d kind=%s: %v\n",
				e.id, e.ts, e.kind, err)
			continue
		}
		fmt.Println(string(out))
		exported++
	}
	if err := rows.Err(); err != nil {
		fmt.Fprintln(os.Stderr, "fabi: export failed:", err)
	}
	if skipped > 0 {
		fmt.Fprintf(os.Stderr,
			"fabi: export: incomplete: exported %d of %d events (%d skipped) — skipped events remain in the ledger but are missing from this export\n",
			exported, total, skipped)
	}
}

// ledgerImport merges another machine's exported JSONL into this ledger —
// the first multi-PC primitive (SPEC: estate merging). Original ts and
// payload are preserved; exact duplicates are skipped; the merge itself is
// recorded so provenance stays honest.
func ledgerImport(l *ledger, path string) {
	f, err := os.Open(path)
	if err != nil {
		fmt.Println("fabi: cannot open", path, "—", err)
		return
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	imported, dup, bad := importJSONL(l, sc, path)
	if jsonOut {
		out, _ := json.MarshalIndent(map[string]any{
			"ok": true, "file": path, "imported": imported,
			"duplicates": dup, "malformed": bad,
		}, "", "  ")
		fmt.Println(string(out))
		return
	}
	fmt.Println(trf("ledger.import.result", imported, dup, bad))
	if imported > 0 {
		fmt.Println(tr("ledger.merged"))
	}
}

// importJSONL merges exported events from any source (CLI file or API
// body) — dedupe on ts|kind|payload, provenance range recorded.
func importJSONL(l *ledger, sc *bufio.Scanner, source string) (imported, dup, bad int) {
	seen := map[string]bool{}
	rows, err := l.db.Query("SELECT ts, kind, payload FROM events")
	if err == nil {
		for rows.Next() {
			var ts int64
			var k, p string
			rows.Scan(&ts, &k, &p)
			seen[fmt.Sprintf("%d|%s|%s", ts, k, p)] = true
		}
		rows.Close()
	}
	var firstID int64
	l.db.QueryRow("SELECT COALESCE(MAX(id),0)+1 FROM events").Scan(&firstID)
	sc.Buffer(make([]byte, 1024*1024), 1024*1024)
	ins, _ := l.db.Prepare("INSERT INTO events (ts, kind, payload) VALUES (?, ?, ?)")
	defer ins.Close()
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var e struct {
			Ts      int64           `json:"ts"`
			Kind    string          `json:"kind"`
			Payload json.RawMessage `json:"payload"`
		}
		if err := json.Unmarshal([]byte(line), &e); err != nil || e.Kind == "" || e.Ts <= 0 {
			bad++
			continue
		}
		var payloadObj map[string]json.RawMessage
		if err := json.Unmarshal(e.Payload, &payloadObj); err != nil || payloadObj == nil {
			bad++
			continue
		}
		p := string(e.Payload)
		if seen[fmt.Sprintf("%d|%s|%s", e.Ts, e.Kind, p)] {
			dup++
			continue
		}
		if _, err := ins.Exec(e.Ts, e.Kind, p); err == nil {
			imported++
		}
	}
	if err := sc.Err(); err != nil {
		bad++
	}
	l.emit("ledger.imported", map[string]any{
		"source": source, "imported": imported,
		"duplicates_skipped": dup, "malformed": bad,
		"first_id": firstID, "last_id": firstID + int64(imported) - 1,
	})
	return imported, dup, bad
}

func kindSuffix(k string) string {
	if k == "" {
		return ""
	}
	return " (kind=" + k + ")"
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}
