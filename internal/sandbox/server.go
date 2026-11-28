package sandbox

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// Server is the HTTP surface of the sandbox service: one streaming
// execution endpoint plus health probes. It is stateless besides the
// concurrency semaphore.
const (
	// maxConcurrentRuns caps how many programs execute at once; extra
	// requests get 429.
	maxConcurrentRuns = 4
	// maxBodyBytes bounds the JSON request body (code + tool list).
	maxBodyBytes = 8 << 20
)

// wireLogLine is one NDJSON log record.
type wireLogLine struct {
	Type  string `json:"type"`
	Level string `json:"level"`
	Text  string `json:"text"`
}

// wireDone is the final NDJSON record of a run.
type wireDone struct {
	Type    string          `json:"type"`
	OK      bool            `json:"ok"`
	Return  json.RawMessage `json:"return,omitempty"`
	Error   *RunError       `json:"error,omitempty"`
	Logs    []LogLine       `json:"logs"`
	Metrics Metrics         `json:"metrics"`
}

type Server struct {
	engine Engine
	runs   chan struct{}
}

// NewServer builds the service handler around an engine. maxRuns caps
// concurrent executions (non-positive falls back to maxConcurrentRuns).
func NewServer(engine Engine, maxRuns int) *Server {
	if maxRuns < 1 {
		maxRuns = maxConcurrentRuns
	}
	return &Server{
		engine: engine,
		runs:   make(chan struct{}, maxRuns),
	}
}

// Handler returns the routed HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /readyz", s.handleHealth)
	mux.HandleFunc("POST /v1/execute", s.handleExecute)
	return mux
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprint(w, `{"status":"ok"}`)
}

func (s *Server) handleExecute(w http.ResponseWriter, r *http.Request) {
	var req RunRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err := dec.Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("decode request: %v", err))
		return
	}
	if msg := validateRunRequest(&req); msg != "" {
		writeJSONError(w, http.StatusBadRequest, msg)
		return
	}
	if len(req.Code) > req.Limits.MaxCodeBytes {
		writeJSONError(w, http.StatusRequestEntityTooLarge,
			fmt.Sprintf("code exceeds max_code_bytes (%d > %d)", len(req.Code), req.Limits.MaxCodeBytes))
		return
	}

	// Concurrency gate: never queue, reject instead.
	select {
	case s.runs <- struct{}{}:
	default:
		writeJSONError(w, http.StatusTooManyRequests, "too many concurrent executions")
		return
	}
	defer func() { <-s.runs }()

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	writeLine := func(v interface{}) {
		enc := json.NewEncoder(w)
		if err := enc.Encode(v); err != nil {
			return // client is gone; the engine context handles the rest
		}
		if flusher != nil {
			flusher.Flush()
		}
	}

	dispatch := NewHTTPDispatcher(req.Callback, req.ExecutionID)
	onLog := func(l LogLine) {
		writeLine(wireLogLine{Type: "log", Level: l.Level, Text: l.Text})
	}

	// The request context makes a client disconnect abort the run.
	res, err := s.engine.Run(r.Context(), req, dispatch, onLog)
	if err != nil {
		// The stream is already committed (200 + log lines), so an
		// infrastructure failure still ends with a done record.
		writeLine(wireDone{
			Type:    "done",
			OK:      false,
			Error:   &RunError{Kind: "internal", Message: err.Error()},
			Logs:    []LogLine{},
			Metrics: Metrics{},
		})
		return
	}
	writeLine(wireDone{
		Type:    "done",
		OK:      res.OK,
		Return:  res.Return,
		Error:   res.Error,
		Logs:    res.Logs,
		Metrics: res.Metrics,
	})
}

func validateRunRequest(req *RunRequest) string {
	switch {
	case req.ExecutionID == "":
		return "execution_id is required"
	case req.Code == "":
		return "code is required"
	case req.Callback.URL == "":
		return "callback.url is required"
	case req.Callback.Token == "":
		return "callback.token is required"
	case req.Limits.WallClock <= 0:
		return "limits.wall_clock_ms must be positive"
	case req.Limits.Compute <= 0:
		return "limits.compute_ms must be positive"
	case req.Limits.MaxToolCalls <= 0:
		return "limits.max_tool_calls must be positive"
	case req.Limits.MaxCodeBytes <= 0:
		return "limits.max_code_bytes must be positive"
	case req.Limits.MaxParallelCalls <= 0:
		return "limits.max_parallel_calls must be positive"
	}
	return ""
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	fmt.Fprintf(w, `{"error":%s}`, mustJSON(msg))
}

func mustJSON(v string) string {
	data, err := json.Marshal(v)
	if err != nil {
		return `""`
	}
	return string(data)
}
