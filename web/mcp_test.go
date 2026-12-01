//nolint:testpackage // tests unexported MCP handler with mockJobRepo
package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func postMCP(t *testing.T, handler http.Handler, apiKey, body string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	if apiKey != "" {
		req.Header.Set("X-API-Key", apiKey)
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	return rec
}

func TestMCPAuthProtection(t *testing.T) {
	t.Parallel()

	repo := &mutableJobRepo{}
	svc := NewService(repo, t.TempDir())
	const secret = "mcp-secret-123"

	srv, err := New(svc, ":0", secret)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// Missing API key -> JSON 401
	rec := postMCP(t, srv.srv.Handler, "", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}

	if !strings.Contains(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("expected application/json 401, got %q", rec.Header().Get("Content-Type"))
	}

	// Valid API key -> 200 OK
	rec = postMCP(t, srv.srv.Handler, secret, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestMCPInitializeAndToolsList(t *testing.T) {
	t.Parallel()

	srv := newTestServer(t, t.TempDir())

	// Initialize
	rec := postMCP(t, srv.srv.Handler, "", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("initialize expected 200, got %d", rec.Code)
	}

	if rec.Header().Get("Mcp-Session-Id") == "" {
		t.Fatal("expected Mcp-Session-Id header")
	}

	var initResp jsonRPCResponse
	if err := json.NewDecoder(rec.Body).Decode(&initResp); err != nil {
		t.Fatalf("decode initialize: %v", err)
	}

	if initResp.Error != nil {
		t.Fatalf("unexpected error: %+v", initResp.Error)
	}

	// Notification -> 202 Accepted
	rec = postMCP(t, srv.srv.Handler, "", `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("notification expected 202, got %d", rec.Code)
	}

	// tools/list -> 4 tools
	rec = postMCP(t, srv.srv.Handler, "", `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("tools/list expected 200, got %d", rec.Code)
	}

	var listResp struct {
		Result struct {
			Tools []mcpToolDefinition `json:"tools"`
		} `json:"result"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&listResp); err != nil {
		t.Fatalf("decode tools/list: %v", err)
	}

	if len(listResp.Result.Tools) != 4 {
		t.Fatalf("expected 4 tools, got %d", len(listResp.Result.Tools))
	}
}

func TestMCPScrapeAndGetResults(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	repo := &mutableJobRepo{}
	svc := NewService(repo, dir)

	srv, err := New(svc, ":0")
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// 1. Start scrape job via MCP tools/call
	callBody := `{
		"jsonrpc":"2.0",
		"id":10,
		"method":"tools/call",
		"params":{
			"name":"scrape_google_maps",
			"arguments":{"query":"Dentists in Berlin","depth":2,"email":true}
		}
	}`
	rec := postMCP(t, srv.srv.Handler, "", callBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("scrape_google_maps expected 200, got %d", rec.Code)
	}

	if len(repo.jobs) != 1 {
		t.Fatalf("expected 1 created job, got %d", len(repo.jobs))
	}

	created := repo.jobs[0]
	if created.Data.Depth != 2 || !created.Data.Email || created.Data.Lang != "en" {
		t.Fatalf("unexpected job data: %+v", created.Data)
	}

	// Mark job complete and write sample CSV
	repo.jobs[0].Status = StatusOK
	repo.jobs[0].Date = time.Now().UTC()

	csvContent := "input_id,link,title,category,address,website,phone,review_count,review_rating,emails\n" +
		"1,https://maps.google.com/?cid=1,Berlin Smile Clinic,Dentist,Alexanderplatz 1,https://berlinsmile.de,+49123456,42,4.8,info@berlinsmile.de\n"
	if err := os.WriteFile(filepath.Join(dir, created.ID+".csv"), []byte(csvContent), 0o600); err != nil {
		t.Fatalf("write csv: %v", err)
	}

	// 2. Fetch results via get_scrape_results
	resultsBody, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      11,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "get_scrape_results",
			"arguments": map[string]any{
				"job_id": created.ID,
				"limit":  10,
				"format": "summary",
			},
		},
	})

	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(resultsBody))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("get_scrape_results expected 200, got %d", rec.Code)
	}

	var toolResp struct {
		Result mcpToolCallResult `json:"result"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&toolResp); err != nil {
		t.Fatalf("decode results: %v", err)
	}

	if toolResp.Result.IsError {
		t.Fatalf("unexpected tool error: %+v", toolResp.Result)
	}

	text := toolResp.Result.Content[0].Text
	for _, want := range []string{"Berlin Smile Clinic", "info@berlinsmile.de", "+49123456"} {
		if !strings.Contains(text, want) {
			t.Fatalf("expected %q in tool output:\n%s", want, text)
		}
	}
}
