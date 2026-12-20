package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type errAfterContext struct {
	context.Context
	calls       int
	cancelAfter int
}

func (c *errAfterContext) Err() error {
	c.calls++
	if c.calls >= c.cancelAfter {
		return context.Canceled
	}
	return nil
}

// A resource.found row is not merely any JSON object: the scan schema
// requires a non-empty kind and name. Object rows missing or mistyping
// those fields must not become blank phantom findings in scan windows.
func TestLoadScanWindowsRejectsSchemaInvalidFindings(t *testing.T) {
	events := []ledgerEvent{
		{id: 1, ts: 1000, kind: "scan.started", payload: `{"goos":"linux"}`},
		{id: 2, ts: 1001, kind: "resource.found", payload: `{"kind":"tool","name":"alpha","scan":1000}`},
		{id: 3, ts: 1002, kind: "resource.found", payload: `{}`},
		{id: 4, ts: 1003, kind: "resource.found", payload: `{"kind":"tool","scan":1000}`},
		{id: 5, ts: 1004, kind: "resource.found", payload: `{"name":"alpha","scan":1000}`},
		{id: 6, ts: 1005, kind: "resource.found", payload: `{"kind":123,"name":"bad","scan":1000}`},
		{id: 7, ts: 1006, kind: "resource.found", payload: `{"kind":"tool","name":123,"scan":1000}`},
	}

	windows := loadScanWindows(events)
	if len(windows) != 1 {
		t.Fatalf("windows = %d, want 1", len(windows))
	}
	if len(windows[0].findings) != 1 {
		t.Fatalf("findings = %#v, want only the schema-valid finding", windows[0].findings)
	}
	if got := windows[0].findings[0].name; got != "alpha" {
		t.Fatalf("finding name = %q, want alpha", got)
	}
	if windows[0].unreadable != 5 {
		t.Fatalf("unreadable = %d, want 5 schema-invalid rows", windows[0].unreadable)
	}
}

func callServeLedger(t *testing.T, query string) string {
	t.Helper()
	client, server := net.Pipe()
	done := make(chan struct{})
	go func() {
		serveLedger(server, query)
		server.Close()
		close(done)
	}()
	out, err := io.ReadAll(client)
	if err != nil {
		t.Fatal(err)
	}
	client.Close()
	<-done
	_, body, ok := strings.Cut(string(out), "\r\n\r\n")
	if !ok {
		t.Fatalf("malformed HTTP response: %q", out)
	}
	return body
}

// GET /ledger is the raw truth query. A legacy row whose payload is
// not a JSON object must not collapse to null: null and unreadable
// content are different facts.
func TestServeLedgerPreservesNonObjectPayloads(t *testing.T) {
	l := testLedger(t)
	insertPayload(t, l, 1, "test.raw", `{broken`)
	insertPayload(t, l, 2, "test.raw", `[1,2]`)
	insertPayload(t, l, 3, "test.raw", `{"ok":true}`)

	body := callServeLedger(t, "kind=test.raw&n=10")
	for _, want := range []string{
		`"payload":"{broken"`,
		`"payload":[1,2]`,
		`"payload":{"ok":true}`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("/ledger response lacks %s:\n%s", want, body)
		}
	}
	if strings.Count(body, `"payload":null`) != 0 {
		t.Fatalf("/ledger collapsed payload content to null:\n%s", body)
	}
}

// /events is the same ledger truth as a stream; it must use the same
// lossless payload representation as /ledger.
func TestServeEventsPreservesNonObjectPayloads(t *testing.T) {
	l := testLedger(t)
	insertPayload(t, l, 1, "test.raw", `{broken`)

	client, server := net.Pipe()
	go serveSSE(server)
	defer client.Close()
	_ = client.SetReadDeadline(time.Now().Add(2 * time.Second))
	r := bufio.NewReader(client)
	var data string
	for data == "" {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("reading SSE stream: %v", err)
		}
		if strings.HasPrefix(line, "data: ") {
			data = line
		}
	}
	if !strings.Contains(data, `"payload":"{broken"`) {
		t.Fatalf("SSE event collapsed the payload:\n%s", data)
	}
}

// The documented port pattern grammar is name:port. fmt.Sscanf accepts
// a numeric prefix and drops trailing junk, so "svc:9000junk" used to
// become a different pattern (svc:9000) without the user being told.
func TestAddPatternFieldRejectsTrailingPortJunk(t *testing.T) {
	var user patternSet
	if err := addPatternField(&user, "port", "svc:9000junk"); err == nil {
		t.Fatalf("trailing port junk was silently accepted: %#v", user.Ports)
	}
	if len(user.Ports) != 0 {
		t.Fatalf("rejected port was still added: %#v", user.Ports)
	}
}

// Query strings are percent-encoded on the wire. Without decoding,
// the documented API cannot address even fabi's own prominent
// recommendation target "hidden compute": a conforming client must
// send hidden%20compute, which the old literal match never found.
func TestServeWhyDecodesPercentEncodedTarget(t *testing.T) {
	l := testLedger(t)
	insertPayload(t, l, 1, "doctor.recommendation", `{"class":"investigate","target":"hidden compute","detail":"owner gap","confidence":"info"}`)

	client, server := net.Pipe()
	done := make(chan struct{})
	go func() {
		serveWhy(server, "target=hidden%20compute")
		server.Close()
		close(done)
	}()
	out, err := io.ReadAll(client)
	if err != nil {
		t.Fatal(err)
	}
	client.Close()
	<-done
	body := string(out)
	if !strings.HasPrefix(body, "HTTP/1.1 200") {
		t.Fatalf("percent-encoded target was not found:\n%s", body)
	}
	if !strings.Contains(body, `"target":"hidden compute"`) {
		t.Fatalf("response lacks the decoded target:\n%s", body)
	}
}

// null is valid JSON but not an event object, and an object without
// its identifying field is not a valid event either. Counting those rows
// as real recommendations or VRAM releases manufactures control-plane
// work that never happened; the statement must apply the same object
// contract as the other ledger consumers.
func TestReportDoesNotCountInvalidControlOrRecommendationRows(t *testing.T) {
	l := testLedger(t)
	insertPayload(t, l, 1000, "scan.started", `{"goos":"linux"}`)
	insertPayload(t, l, 1001, "resource.found", `{"kind":"tool","name":"alpha","scan":1000}`)
	insertPayload(t, l, 1002, "doctor.recommendation", `null`)
	insertPayload(t, l, 1003, "model.unloaded", `null`)
	insertPayload(t, l, 1004, "doctor.recommendation", `{"class":"remove","target":123}`)
	insertPayload(t, l, 1005, "model.unloaded", `{"vram_freed":1024}`)

	jsonOut = false
	stdout, stderr := captureBoth(t, func() { runReport() })
	if strings.Contains(stdout, "recommendations open: 1") || strings.Contains(stdout, "recommendations open: 2") {
		t.Fatalf("invalid recommendations inflated the open count:\n%s", stdout)
	}
	if strings.Contains(stdout, "control: 1 VRAM release") || strings.Contains(stdout, "control: 2 VRAM release") {
		t.Fatalf("invalid unload rows manufactured VRAM releases:\n%s", stdout)
	}
	if !strings.Contains(stdout, "recommendations open: 0") {
		t.Fatalf("clean open-count baseline missing:\n%s", stdout)
	}
	if !strings.Contains(stderr, "2 doctor.recommendation") || !strings.Contains(stderr, "excluded") {
		t.Fatalf("report does not surface the excluded recommendation rows:\n%s", stderr)
	}
	if !strings.Contains(stderr, "2 model.unloaded") || !strings.Contains(stderr, "excluded") {
		t.Fatalf("report does not surface the excluded unload rows:\n%s", stderr)
	}

	defer func() { jsonOut = false }()
	jsonOut = true
	stdout, _ = captureBoth(t, func() { runReport() })
	for _, want := range []string{`"invalid_recommendation_rows": 2`, `"invalid_control_rows": 2`} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("report --json lacks %s:\n%s", want, stdout)
		}
	}
}

func TestServeDoctorDropsTargetlessRecommendationRows(t *testing.T) {
	l := testLedger(t)
	insertPayload(t, l, 1, "doctor.recommendation", `{"class":"remove","target":123,"detail":"bad"}`)
	insertPayload(t, l, 2, "doctor.recommendation", `{"class":"remove","target":"","detail":"bad"}`)
	insertPayload(t, l, 3, "doctor.recommendation", `null`)
	insertPayload(t, l, 4, "doctor.recommendation", `{"class":"idle","target":"alpha","detail":"valid"}`)

	client, server := net.Pipe()
	done := make(chan struct{})
	go func() {
		serveDoctor(server)
		server.Close()
		close(done)
	}()
	out, err := io.ReadAll(client)
	if err != nil {
		t.Fatal(err)
	}
	client.Close()
	<-done
	body := string(out)
	if !strings.Contains(body, `"count":1`) || !strings.Contains(body, `"target":"alpha"`) ||
		!strings.Contains(body, `"invalid_rows":3`) {
		t.Fatalf("/doctor did not reduce to the valid recommendation:\n%s", body)
	}
	if strings.Contains(body, `"target":""`) || strings.Contains(body, `"target":123`) {
		t.Fatalf("/doctor returned targetless rows:\n%s", body)
	}
}

// The model probe's context is the scan-time cap. Once it expires,
// continuing to walk every remaining directory defeats the cap even if
// no more findings are appended: the walk itself is the unbounded work.
func TestProbeModelsStopsWalkingWhenContextExpires(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	appdata := t.TempDir()
	t.Setenv("APPDATA", appdata)
	root := filepath.Join(appdata, "Jan", "models")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		name := filepath.Join(root, fmt.Sprintf("m%02d.gguf", i))
		if err := os.WriteFile(name, []byte("model"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	old := activePatterns
	activePatterns = nil
	t.Cleanup(func() { activePatterns = old })

	ctx := &errAfterContext{Context: context.Background(), cancelAfter: 3}
	_, _ = probeModels(ctx)
	if ctx.calls > 8 {
		t.Fatalf("context was consulted %d times; expired walk kept traversing instead of stopping", ctx.calls)
	}
}
