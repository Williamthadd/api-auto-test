package main

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"unicode/utf8"
)

// maxEchoBody bounds how much of a request body /echo reads.
const maxEchoBody = 10 << 20

// EchoResponse reflects the received request back to the caller.
type EchoResponse struct {
	Method  string              `json:"method"`
	Path    string              `json:"path"`
	Query   map[string][]string `json:"query"`
	Headers map[string][]string `json:"headers"`
	// Body holds the body as text when it is valid UTF-8; otherwise
	// BodyBase64 holds the raw bytes.
	Body       string `json:"body"`
	BodyBase64 string `json:"bodyBase64,omitempty"`
	BodyBytes  int    `json:"bodyBytes"`
	Host       string `json:"host"`
}

// NewHandler returns the testbed's routes. Phase 2 adds the remaining REST,
// auth, GraphQL and WebSocket endpoints described in README.md.
func NewHandler(logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("/echo", handleEcho)
	mux.HandleFunc("/echo/", handleEcho) // any sub-path, reflected in "path"
	return logRequests(logger, mux)
}

func handleEcho(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxEchoBody))
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "body too large"})
		return
	}
	resp := EchoResponse{
		Method:    r.Method,
		Path:      r.URL.Path,
		Query:     r.URL.Query(),
		Headers:   r.Header,
		BodyBytes: len(body),
		Host:      r.Host,
	}
	if utf8.Valid(body) {
		resp.Body = string(body)
	} else {
		resp.BodyBase64 = base64.StdEncoding.EncodeToString(body)
	}
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func logRequests(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		level := slog.LevelDebug // load tests generate a lot of traffic
		if rec.status >= 500 {
			level = slog.LevelWarn
		}
		logger.Log(r.Context(), level, "request", "method", r.Method, "path", r.URL.Path, "status", rec.status)
	})
}
