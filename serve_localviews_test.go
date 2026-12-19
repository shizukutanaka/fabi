package main

import (
	"encoding/json"
	"io"
	"net"
	"strings"
	"testing"
)

// seedLocalThenImportedScans builds two local scans and then merges a
// third scan through the real import path. The import is deliberately
// newest: derived views must still read the newest local scan.
func seedLocalThenImportedScans(t *testing.T) {
	t.Helper()
	l := testLedger(t)
	insertPayload(t, l, 1000, "scan.started", `{"goos":"linux"}`)
	insertPayload(t, l, 1001, "resource.found", `{"kind":"tool","name":"alpha","scan":1000}`)
	insertPayload(t, l, 2000, "scan.started", `{"goos":"linux"}`)
	insertPayload(t, l, 2001, "resource.found", `{"kind":"tool","name":"alpha","scan":2000}`)
	insertPayload(t, l, 2002, "resource.found", `{"kind":"model","name":"local-model","scan":2000}`)
	insertPayload(t, l, 2100, "doctor.recommendation", `{"class":"remove","target":"local-target","detail":"local evidence","confidence":"high","evidence_ids":[2]}`)

	imported, dup, bad := importJSONL(l, jsonlScanner(
		`{"ts":3000,"kind":"scan.started","payload":{"goos":"windows"}}`,
		`{"ts":3001,"kind":"resource.found","payload":{"kind":"model","name":"foreign-model","scan":3000}}`,
		`{"ts":3002,"kind":"doctor.recommendation","payload":{"class":"remove","target":"foreign-target","detail":"foreign evidence","confidence":"high","evidence_ids":[1]}}`,
	), "test")
	if imported != 3 || dup != 0 || bad != 0 {
		t.Fatalf("importJSONL = (%d, %d, %d), want (3, 0, 0)", imported, dup, bad)
	}
}

func TestServeStatusAndFindingsExcludeImportedScans(t *testing.T) {
	seedLocalThenImportedScans(t)

	status := statusJSON()
	if got := status["scans"]; got != 2 {
		t.Fatalf("status scans = %v, want 2 local scans", got)
	}
	if got := status["models"]; got != 1 {
		t.Fatalf("status models = %v, want 1 local model", got)
	}

	findings := findingsJSON()
	groups, ok := findings["groups"].(map[string][]map[string]any)
	if !ok {
		t.Fatalf("findings groups has unexpected shape: %#v", findings["groups"])
	}
	models := groups["model"]
	if len(models) != 1 {
		t.Fatalf("findings models = %+v, want only the local model", models)
	}
	if got := models[0]["name"]; got != "local-model" {
		t.Fatalf("latest findings model = %v, want local-model", got)
	}
}

func TestServeDiffExcludesImportedScans(t *testing.T) {
	seedLocalThenImportedScans(t)

	client, server := net.Pipe()
	done := make(chan struct{})
	go func() {
		serveDiff(server)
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
	var resp struct {
		From  int64 `json:"from"`
		To    int64 `json:"to"`
		Added []struct {
			Kind string `json:"kind"`
			Name string `json:"name"`
		} `json:"added"`
		Removed []struct {
			Kind string `json:"kind"`
			Name string `json:"name"`
		} `json:"removed"`
	}
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		t.Fatalf("diff response is not JSON: %v\n%s", err, body)
	}
	if resp.From != 1000 || resp.To != 2000 {
		t.Fatalf("diff window = %d..%d, want local scans 1000..2000", resp.From, resp.To)
	}
	if len(resp.Added) != 1 || resp.Added[0].Kind != "model" || resp.Added[0].Name != "local-model" {
		t.Fatalf("diff added = %+v, want only local-model", resp.Added)
	}
	if len(resp.Removed) != 0 {
		t.Fatalf("diff removed = %+v, want none", resp.Removed)
	}
}

func TestServeDoctorAndWhyExcludeImportedRecommendations(t *testing.T) {
	seedLocalThenImportedScans(t)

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
	_, body, ok := strings.Cut(string(out), "\r\n\r\n")
	if !ok {
		t.Fatalf("malformed HTTP response: %q", out)
	}
	var doctorResp struct {
		Count           int `json:"count"`
		Recommendations []struct {
			Target string `json:"target"`
		} `json:"recommendations"`
	}
	if err := json.Unmarshal([]byte(body), &doctorResp); err != nil {
		t.Fatalf("doctor response is not JSON: %v\n%s", err, body)
	}
	if doctorResp.Count != 1 || len(doctorResp.Recommendations) != 1 ||
		doctorResp.Recommendations[0].Target != "local-target" {
		t.Fatalf("serve /doctor = %+v, want only local-target", doctorResp)
	}

	client, server = net.Pipe()
	done = make(chan struct{})
	go func() {
		serveWhy(server, "target=foreign-target")
		server.Close()
		close(done)
	}()
	out, err = io.ReadAll(client)
	if err != nil {
		t.Fatal(err)
	}
	client.Close()
	<-done
	head, body, ok := strings.Cut(string(out), "\r\n\r\n")
	if !ok {
		t.Fatalf("malformed HTTP response: %q", out)
	}
	if !strings.HasPrefix(head, "HTTP/1.1 404") {
		t.Fatalf("serve /why foreign-target status/body = %q / %q, want 404", head, body)
	}

	client, server = net.Pipe()
	done = make(chan struct{})
	go func() {
		serveWhy(server, "target=local-target")
		server.Close()
		close(done)
	}()
	out, err = io.ReadAll(client)
	if err != nil {
		t.Fatal(err)
	}
	client.Close()
	<-done
	_, body, ok = strings.Cut(string(out), "\r\n\r\n")
	if !ok {
		t.Fatalf("malformed HTTP response: %q", out)
	}
	var whyResp struct {
		Target   string `json:"target"`
		Evidence []struct {
			ID int64 `json:"id"`
		} `json:"evidence"`
	}
	if err := json.Unmarshal([]byte(body), &whyResp); err != nil {
		t.Fatalf("why response is not JSON: %v\n%s", err, body)
	}
	if whyResp.Target != "local-target" || len(whyResp.Evidence) != 1 || whyResp.Evidence[0].ID != 2 {
		t.Fatalf("serve /why local-target = %+v, want target with local evidence id 2", whyResp)
	}
}
