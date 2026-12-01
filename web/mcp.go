package web

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
	"uuid"
)

const (
	mcpJSONRPCVersion      = "2.0"
	mcpProtocolLatest      = "2025-03-26"
	mcpProtocolLegacy      = "2024-11-05"
	mcpMaxRequestBodyBytes = 1 << 20
	mcpDefaultMaxTimeSec   = 600
	mcpDefaultRadius       = 10000
	mcpDefaultZoom         = 15
	mcpDefaultResultLimit  = 20
	mcpMaxResultLimit      = 200
	mcpDefaultListLimit    = 10
	mcpMaxListLimit        = 50
	mcpWaitTimeout         = 45 * time.Second
	mcpPollInterval        = 2 * time.Second
	mcpFormatSummary       = "summary"
	mcpFormatFull          = "full"
	mcpMethodNotFoundCode  = -32601
	mcpInvalidParamsCode   = -32602
	mcpParseErrorCode      = -32700
)

type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *jsonRPCError   `json:"error,omitempty"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpToolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type mcpTextContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type mcpToolCallResult struct {
	Content []mcpTextContent `json:"content"`
	IsError bool             `json:"isError,omitempty"`
}

func (s *Server) mcpHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)

		return
	case http.MethodGet:
		http.Error(w, methodNotAllowedMessage, http.StatusMethodNotAllowed)

		return
	case http.MethodPost:
	default:
		renderJSON(w, http.StatusMethodNotAllowed, apiError{
			Code:    http.StatusMethodNotAllowed,
			Message: methodNotAllowedMessage,
		})

		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, mcpMaxRequestBodyBytes)

	var req jsonRPCRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		renderJSON(w, http.StatusBadRequest, jsonRPCResponse{
			JSONRPC: mcpJSONRPCVersion,
			Error: &jsonRPCError{
				Code:    mcpParseErrorCode,
				Message: "invalid JSON-RPC payload: " + err.Error(),
			},
		})

		return
	}

	// JSON-RPC notifications have no id (or null id) and require 202 Accepted.
	if len(req.ID) == 0 || string(req.ID) == "null" || strings.HasPrefix(req.Method, "notifications/") {
		w.WriteHeader(http.StatusAccepted)

		return
	}

	switch req.Method {
	case "initialize":
		s.handleMCPInitialize(w, r, req)
	case "ping":
		renderJSON(w, http.StatusOK, jsonRPCResponse{
			JSONRPC: mcpJSONRPCVersion,
			ID:      req.ID,
			Result:  map[string]any{},
		})
	case "tools/list":
		renderJSON(w, http.StatusOK, jsonRPCResponse{
			JSONRPC: mcpJSONRPCVersion,
			ID:      req.ID,
			Result: map[string]any{
				"tools": mcpToolDefinitions(),
			},
		})
	case "tools/call":
		s.handleMCPToolCall(w, r, req)
	default:
		renderJSON(w, http.StatusOK, jsonRPCResponse{
			JSONRPC: mcpJSONRPCVersion,
			ID:      req.ID,
			Error: &jsonRPCError{
				Code:    mcpMethodNotFoundCode,
				Message: "method not found: " + req.Method,
			},
		})
	}
}

func (s *Server) handleMCPInitialize(w http.ResponseWriter, r *http.Request, req jsonRPCRequest) {
	var params struct {
		ProtocolVersion string `json:"protocolVersion"`
	}

	if len(req.Params) > 0 {
		_ = json.Unmarshal(req.Params, &params)
	}

	version := mcpProtocolLatest
	if params.ProtocolVersion == mcpProtocolLegacy {
		version = mcpProtocolLegacy
	}

	sessionID := r.Header.Get("Mcp-Session-Id")
	if sessionID == "" {
		sessionID = uuid.NewV4().String()
	}

	w.Header().Set("Mcp-Session-Id", sessionID)

	renderJSON(w, http.StatusOK, jsonRPCResponse{
		JSONRPC: mcpJSONRPCVersion,
		ID:      req.ID,
		Result: map[string]any{
			"protocolVersion": version,
			"capabilities": map[string]any{
				"tools": map[string]any{
					"listChanged": false,
				},
			},
			"serverInfo": map[string]any{
				"name":    "google-maps-scraper",
				"version": "1.0.0",
			},
		},
	})
}

func (s *Server) handleMCPToolCall(w http.ResponseWriter, r *http.Request, req jsonRPCRequest) {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}

	if err := json.Unmarshal(req.Params, &params); err != nil || params.Name == "" {
		renderJSON(w, http.StatusOK, jsonRPCResponse{
			JSONRPC: mcpJSONRPCVersion,
			ID:      req.ID,
			Error: &jsonRPCError{
				Code:    mcpInvalidParamsCode,
				Message: "invalid tools/call params",
			},
		})

		return
	}

	var result mcpToolCallResult

	switch params.Name {
	case "scrape_google_maps":
		result = s.mcpScrapeGoogleMaps(r.Context(), params.Arguments)
	case "get_scrape_status":
		result = s.mcpGetScrapeStatus(r.Context(), params.Arguments)
	case "get_scrape_results":
		result = s.mcpGetScrapeResults(r.Context(), params.Arguments)
	case "list_recent_jobs":
		result = s.mcpListRecentJobs(r.Context(), params.Arguments)
	default:
		renderJSON(w, http.StatusOK, jsonRPCResponse{
			JSONRPC: mcpJSONRPCVersion,
			ID:      req.ID,
			Error: &jsonRPCError{
				Code:    mcpInvalidParamsCode,
				Message: "unknown tool: " + params.Name,
			},
		})

		return
	}

	renderJSON(w, http.StatusOK, jsonRPCResponse{
		JSONRPC: mcpJSONRPCVersion,
		ID:      req.ID,
		Result:  result,
	})
}

func mcpToolError(msg string) mcpToolCallResult {
	return mcpToolCallResult{
		Content: []mcpTextContent{{Type: "text", Text: msg}},
		IsError: true,
	}
}

func mcpToolText(msg string) mcpToolCallResult {
	return mcpToolCallResult{
		Content: []mcpTextContent{{Type: "text", Text: msg}},
	}
}

func mcpToolDefinitions() []mcpToolDefinition {
	return []mcpToolDefinition{
		{
			Name:        "scrape_google_maps",
			Description: "Start a Google Maps scraping job to extract business leads (name, phone, website, public emails, rating, reviews, address).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "Search phrase, e.g. 'Dentists in Berlin, Germany' or 'Coffee shops in Dhaka'",
					},
					"depth": map[string]any{
						"type":        "integer",
						"description": "Scroll depth (1 page is ~20 results, default 1)",
						"default":     1,
					},
					"lang": map[string]any{
						"type":        "string",
						"description": "Two-letter Google Maps language code (default 'en')",
						"default":     "en",
					},
					"email": map[string]any{
						"type":        "boolean",
						"description": "Visit business websites to extract public email addresses (default true)",
						"default":     true,
					},
					"fast_mode": map[string]any{
						"type":        "boolean",
						"description": "Use HTTP-only fast mode (requires lat and lon coordinates; does not extract emails)",
						"default":     false,
					},
					"lat": map[string]any{
						"type":        "string",
						"description": "Latitude (required when fast_mode is true)",
					},
					"lon": map[string]any{
						"type":        "string",
						"description": "Longitude (required when fast_mode is true)",
					},
					"radius": map[string]any{
						"type":        "integer",
						"description": "Search radius in meters (default 10000)",
						"default":     mcpDefaultRadius,
					},
					"max_time_seconds": map[string]any{
						"type":        "integer",
						"description": "Maximum allowed runtime in seconds (default 600)",
						"default":     mcpDefaultMaxTimeSec,
					},
					"webhook_url": map[string]any{
						"type":        "string",
						"description": "Optional HTTP/HTTPS webhook URL notified when the job completes or fails",
					},
					"wait_for_results": map[string]any{
						"type":        "boolean",
						"description": "If true, wait up to 45 seconds for completion and return extracted leads directly",
						"default":     false,
					},
				},
				"required": []string{"query"},
			},
		},
		{
			Name:        "get_scrape_status",
			Description: "Check the current execution status (pending, working, ok, failed) of a scraping job.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"job_id": map[string]any{
						"type":        "string",
						"description": "UUID of the scraping job",
					},
				},
				"required": []string{"job_id"},
			},
		},
		{
			Name:        "get_scrape_results",
			Description: "Fetch extracted business leads from a completed scraping job as structured JSON.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"job_id": map[string]any{
						"type":        "string",
						"description": "UUID of the scraping job",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum number of rows to return (default 20, max 200)",
						"default":     mcpDefaultResultLimit,
					},
					"offset": map[string]any{
						"type":        "integer",
						"description": "Zero-based row offset for pagination (default 0)",
						"default":     0,
					},
					"format": map[string]any{
						"type":        "string",
						"enum":        []string{mcpFormatSummary, mcpFormatFull},
						"description": "'summary' returns key contact/rating fields; 'full' returns all 36 CSV columns",
						"default":     mcpFormatSummary,
					},
				},
				"required": []string{"job_id"},
			},
		},
		{
			Name:        "list_recent_jobs",
			Description: "List recent Google Maps scraping jobs on the server with their IDs and statuses.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum number of jobs to list (default 10, max 50)",
						"default":     mcpDefaultListLimit,
					},
				},
			},
		},
	}
}

func (s *Server) mcpScrapeGoogleMaps(ctx context.Context, rawArgs json.RawMessage) mcpToolCallResult {
	var args struct {
		Query          string `json:"query"`
		Depth          int    `json:"depth"`
		Lang           string `json:"lang"`
		Email          *bool  `json:"email"`
		FastMode       bool   `json:"fast_mode"`
		Lat            string `json:"lat"`
		Lon            string `json:"lon"`
		Radius         int    `json:"radius"`
		MaxTimeSeconds int    `json:"max_time_seconds"`
		WebhookURL     string `json:"webhook_url"`
		WaitForResults bool   `json:"wait_for_results"`
	}

	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return mcpToolError("invalid arguments: " + err.Error())
	}

	query := strings.TrimSpace(args.Query)
	if query == "" {
		return mcpToolError("query is required")
	}

	depth := args.Depth
	if depth < 1 {
		depth = 1
	}

	lang := strings.TrimSpace(args.Lang)
	if lang == "" {
		lang = "en"
	}

	extractEmail := true
	if args.Email != nil {
		extractEmail = *args.Email
	}

	radius := args.Radius
	if radius <= 0 {
		radius = mcpDefaultRadius
	}

	maxTimeSec := args.MaxTimeSeconds
	if maxTimeSec <= 0 {
		maxTimeSec = mcpDefaultMaxTimeSec
	}

	newJob := Job{
		ID:     uuid.NewV4().String(),
		Name:   "MCP: " + query,
		Date:   time.Now().UTC(),
		Status: StatusPending,
		Data: JobData{
			Keywords:   []string{query},
			Lang:       lang,
			Zoom:       mcpDefaultZoom,
			Lat:        strings.TrimSpace(args.Lat),
			Lon:        strings.TrimSpace(args.Lon),
			FastMode:   args.FastMode,
			Radius:     radius,
			Depth:      depth,
			Email:      extractEmail,
			MaxTime:    time.Duration(maxTimeSec) * time.Second,
			WebhookURL: strings.TrimSpace(args.WebhookURL),
		},
	}

	if err := newJob.Validate(); err != nil {
		return mcpToolError("validation error: " + err.Error())
	}

	if err := s.svc.Create(ctx, &newJob); err != nil {
		return mcpToolError("failed to create job: " + err.Error())
	}

	if !args.WaitForResults {
		return mcpToolText(fmt.Sprintf(
			"Scraping job started.\n- job_id: %s\n- query: %s\n- status: %s\n\nCall get_scrape_status or get_scrape_results with job_id %q once finished.",
			newJob.ID, query, newJob.Status, newJob.ID,
		))
	}

	finalJob, err := s.waitForJobCompletion(ctx, newJob.ID)
	if err != nil {
		return mcpToolError(fmt.Sprintf("job %s created, wait interrupted: %v", newJob.ID, err))
	}

	if finalJob.Status == StatusOK {
		return s.buildResultsResponse(ctx, newJob.ID, mcpDefaultResultLimit, 0, mcpFormatSummary)
	}

	return mcpToolText(fmt.Sprintf(
		"Job %s is currently '%s'. Call get_scrape_results with job_id %q shortly.",
		newJob.ID, finalJob.Status, newJob.ID,
	))
}

func (s *Server) waitForJobCompletion(ctx context.Context, jobID string) (Job, error) {
	waitCtx, cancel := context.WithTimeout(ctx, mcpWaitTimeout)
	defer cancel()

	ticker := time.NewTicker(mcpPollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-waitCtx.Done():
			job, err := s.svc.Get(ctx, jobID)
			if err != nil {
				return Job{ID: jobID, Status: StatusPending}, nil //nolint:nilerr // job was created; return best-known status on wait timeout
			}

			return job, nil
		case <-ticker.C:
			job, err := s.svc.Get(waitCtx, jobID)
			if err != nil {
				continue
			}

			if job.Status == StatusOK || job.Status == StatusFailed {
				return job, nil
			}
		}
	}
}

func (s *Server) mcpGetScrapeStatus(ctx context.Context, rawArgs json.RawMessage) mcpToolCallResult {
	var args struct {
		JobID string `json:"job_id"`
	}

	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return mcpToolError("invalid arguments: " + err.Error())
	}

	jobID := strings.TrimSpace(args.JobID)
	if jobID == "" {
		return mcpToolError("job_id is required")
	}

	job, err := s.svc.Get(ctx, jobID)
	if err != nil {
		return mcpToolError("job not found: " + err.Error())
	}

	payload, _ := json.MarshalIndent(map[string]any{
		"job_id":   job.ID,
		"name":     job.Name,
		"status":   job.Status,
		"date":     job.Date.Format(time.RFC3339),
		"keywords": job.Data.Keywords,
		"depth":    job.Data.Depth,
		"email":    job.Data.Email,
	}, "", "  ")

	return mcpToolText(string(payload))
}

func (s *Server) mcpGetScrapeResults(ctx context.Context, rawArgs json.RawMessage) mcpToolCallResult {
	var args struct {
		JobID  string `json:"job_id"`
		Limit  int    `json:"limit"`
		Offset int    `json:"offset"`
		Format string `json:"format"`
	}

	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return mcpToolError("invalid arguments: " + err.Error())
	}

	jobID := strings.TrimSpace(args.JobID)
	if jobID == "" {
		return mcpToolError("job_id is required")
	}

	job, err := s.svc.Get(ctx, jobID)
	if err != nil {
		return mcpToolError("job not found: " + err.Error())
	}

	if job.Status == StatusPending || job.Status == StatusWorking {
		return mcpToolText(fmt.Sprintf("Job %s is currently '%s'. Please wait and call get_scrape_results again.", job.ID, job.Status))
	}

	if job.Status == StatusFailed {
		return mcpToolError(fmt.Sprintf("Job %s failed.", job.ID))
	}

	return s.buildResultsResponse(ctx, job.ID, args.Limit, args.Offset, args.Format)
}

func (s *Server) buildResultsResponse(ctx context.Context, jobID string, limit, offset int, format string) mcpToolCallResult {
	if limit <= 0 {
		limit = mcpDefaultResultLimit
	}

	if limit > mcpMaxResultLimit {
		limit = mcpMaxResultLimit
	}

	if offset < 0 {
		offset = 0
	}

	if format != mcpFormatFull {
		format = mcpFormatSummary
	}

	records, totalRows, err := s.readJobCSVRecords(ctx, jobID, offset, limit, format == mcpFormatFull)
	if err != nil {
		return mcpToolError("failed to read job results: " + err.Error())
	}

	payload, _ := json.MarshalIndent(map[string]any{
		"job_id":       jobID,
		"total_rows":   totalRows,
		"offset":       offset,
		"returned":     len(records),
		"format":       format,
		"download_api": "/api/v1/jobs/" + jobID + "/download",
		"results":      records,
	}, "", "  ")

	return mcpToolText(string(payload))
}

func (s *Server) readJobCSVRecords(ctx context.Context, jobID string, offset, limit int, full bool) ([]map[string]string, int, error) {
	csvPath, err := s.svc.GetCSV(ctx, jobID)
	if err != nil {
		return nil, 0, err
	}

	f, err := os.Open(csvPath) //nolint:gosec // GetCSV validates id and confines path inside dataFolder
	if err != nil {
		return nil, 0, err
	}

	defer func() {
		_ = f.Close()
	}()

	reader := csv.NewReader(f)
	reader.FieldsPerRecord = -1

	headers, err := reader.Read()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return []map[string]string{}, 0, nil
		}

		return nil, 0, err
	}

	summaryKeys := []string{
		"title",
		"category",
		"phone",
		"emails",
		"website",
		"review_rating",
		"review_count",
		"address",
		"link",
		"place_id",
	}

	colIndex := make(map[string]int, len(headers))
	for i, h := range headers {
		colIndex[h] = i
	}

	results := make([]map[string]string, 0, limit)
	totalRows := 0

	for {
		row, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return nil, 0, err
		}

		if totalRows >= offset && len(results) < limit {
			record := make(map[string]string)

			if full {
				for i, h := range headers {
					if i < len(row) && row[i] != "" {
						record[h] = row[i]
					}
				}
			} else {
				for _, key := range summaryKeys {
					if idx, ok := colIndex[key]; ok && idx < len(row) && row[idx] != "" {
						record[key] = row[idx]
					}
				}
			}

			results = append(results, record)
		}

		totalRows++
	}

	return results, totalRows, nil
}

func (s *Server) mcpListRecentJobs(ctx context.Context, rawArgs json.RawMessage) mcpToolCallResult {
	var args struct {
		Limit int `json:"limit"`
	}

	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return mcpToolError("invalid arguments: " + err.Error())
		}
	}

	limit := args.Limit
	if limit <= 0 {
		limit = mcpDefaultListLimit
	}

	if limit > mcpMaxListLimit {
		limit = mcpMaxListLimit
	}

	page, err := s.svc.ListJobs(ctx, 1, limit)
	if err != nil {
		return mcpToolError("failed to list jobs: " + err.Error())
	}

	items := make([]map[string]any, 0, len(page.Jobs))
	for i := range page.Jobs {
		job := page.Jobs[i]
		items = append(items, map[string]any{
			"job_id":   job.ID,
			"name":     job.Name,
			"status":   job.Status,
			"date":     job.Date.Format(time.RFC3339),
			"keywords": job.Data.Keywords,
		})
	}

	payload, _ := json.MarshalIndent(map[string]any{
		"total_jobs": page.Total,
		"returned":   len(items),
		"jobs":       items,
	}, "", "  ")

	return mcpToolText(string(payload))
}
