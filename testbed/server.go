package main

import (
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Deterministic, test-only credentials (documented in README.md). They
// protect nothing real and must never be reused anywhere.
const (
	BearerToken = "testbed-token"
	BasicUser   = "testuser"
	BasicPass   = "testpass"
	APIKey      = "testbed-api-key"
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

// LoggedRequest is one entry of the request log (GET /_testbed/requests).
type LoggedRequest struct {
	Time          time.Time `json:"time"`
	Method        string    `json:"method"`
	Path          string    `json:"path"`
	Query         string    `json:"query"`
	Status        int       `json:"status"`
	Authorization string    `json:"authorization,omitempty"`
	Body          string    `json:"body,omitempty"`
}

// server holds the testbed state: an item store and a bounded request log.
type server struct {
	logger *slog.Logger

	mu     sync.Mutex
	items  map[int]json.RawMessage
	nextID int
	log    []LoggedRequest
	logCap int

	auth *authState
}

// NewHandler returns the testbed's routes. GraphQL and WebSocket endpoints
// arrive in later phases (see README.md).
func NewHandler(logger *slog.Logger) http.Handler {
	s := &server{logger: logger, items: map[int]json.RawMessage{}, nextID: 1, logCap: 5000, auth: newAuthState()}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("/echo", handleEcho)
	mux.HandleFunc("/echo/", handleEcho) // any sub-path, reflected in "path"

	// CRUD-like resource covering every method.
	mux.HandleFunc("GET /items", s.listItems)
	mux.HandleFunc("POST /items", s.createItem)
	mux.HandleFunc("GET /items/{id}", s.getItem)
	mux.HandleFunc("PUT /items/{id}", s.replaceItem)
	mux.HandleFunc("PATCH /items/{id}", s.replaceItem)
	mux.HandleFunc("DELETE /items/{id}", s.deleteItem)
	mux.HandleFunc("OPTIONS /items", allowHandler("GET, POST, OPTIONS, HEAD"))
	mux.HandleFunc("OPTIONS /items/{id}", allowHandler("GET, PUT, PATCH, DELETE, OPTIONS, HEAD"))

	mux.HandleFunc("/slow", handleSlow)
	mux.HandleFunc("/flaky", handleFlaky)
	mux.HandleFunc("/status/{code}", handleStatus)
	mux.HandleFunc("GET /redirect/{n}", handleRedirectChain)
	mux.HandleFunc("GET /redirect-to", handleRedirectTo)

	// Digest, OAuth2 (/oauth/token, /oauth/protected), login and sessions.
	s.auth.routes(mux)

	// Protected endpoints for the static REST auth types.
	mux.HandleFunc("/auth/bearer", requireAuth(checkBearer, `Bearer realm="testbed"`))
	mux.HandleFunc("/auth/basic", requireAuth(checkBasic, `Basic realm="testbed"`))
	mux.HandleFunc("/auth/apikey-header", requireAuth(func(r *http.Request) bool { return equal(r.Header.Get("X-API-Key"), APIKey) }, ""))
	mux.HandleFunc("/auth/apikey-query", requireAuth(func(r *http.Request) bool { return equal(r.URL.Query().Get("api_key"), APIKey) }, ""))

	mux.HandleFunc("/graphql", s.graphql)
	mux.HandleFunc("/image", serveImage)
	mux.HandleFunc("/documents/", serveDocument)
	mux.HandleFunc("/ws/echo", wsEcho)
	mux.HandleFunc("/ws/auth", wsAuth)
	mux.HandleFunc("/ws/ticker", wsTicker)

	// Introspection for tests.
	mux.HandleFunc("GET /_testbed/requests", s.listRequests)
	mux.HandleFunc("POST /_testbed/reset", s.reset)
	return s.record(mux)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func handleEcho(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxEchoBody))
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "body too large"})
		return
	}
	resp := EchoResponse{
		Method: r.Method, Path: r.URL.Path, Query: r.URL.Query(), Headers: r.Header,
		BodyBytes: len(body), Host: r.Host,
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

// --- items -----------------------------------------------------------------

type item struct {
	ID   int             `json:"id"`
	Data json.RawMessage `json:"data"`
}

func readJSONBody(w http.ResponseWriter, r *http.Request) (json.RawMessage, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil || !json.Valid(body) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "body must be valid JSON"})
		return nil, false
	}
	return body, true
}

func (s *server) listItems(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	out := make([]item, 0, len(s.items))
	for id := 1; id < s.nextID; id++ {
		if d, ok := s.items[id]; ok {
			out = append(out, item{ID: id, Data: d})
		}
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *server) createItem(w http.ResponseWriter, r *http.Request) {
	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}
	s.mu.Lock()
	id := s.nextID
	s.nextID++
	s.items[id] = body
	s.mu.Unlock()
	w.Header().Set("Location", "/items/"+strconv.Itoa(id))
	writeJSON(w, http.StatusCreated, item{ID: id, Data: body})
}

func itemID(w http.ResponseWriter, r *http.Request) (int, bool) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id < 1 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return 0, false
	}
	return id, true
}

func (s *server) getItem(w http.ResponseWriter, r *http.Request) {
	id, ok := itemID(w, r)
	if !ok {
		return
	}
	s.mu.Lock()
	d, found := s.items[id]
	s.mu.Unlock()
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	writeJSON(w, http.StatusOK, item{ID: id, Data: d})
}

// replaceItem handles PUT and PATCH alike (upsert), which keeps load tests
// against arbitrary ids green.
func (s *server) replaceItem(w http.ResponseWriter, r *http.Request) {
	id, ok := itemID(w, r)
	if !ok {
		return
	}
	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}
	s.mu.Lock()
	s.items[id] = body
	if id >= s.nextID {
		s.nextID = id + 1
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, item{ID: id, Data: body})
}

func (s *server) deleteItem(w http.ResponseWriter, r *http.Request) {
	id, ok := itemID(w, r)
	if !ok {
		return
	}
	s.mu.Lock()
	delete(s.items, id)
	s.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func allowHandler(methods string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Allow", methods)
		w.WriteHeader(http.StatusNoContent)
	}
}

// --- behaviour endpoints ------------------------------------------------------

// handleSlow sleeps ms milliseconds (max 30000) before answering.
func handleSlow(w http.ResponseWriter, r *http.Request) {
	ms, _ := strconv.Atoi(r.URL.Query().Get("ms"))
	ms = min(max(ms, 0), 30_000)
	select {
	case <-time.After(time.Duration(ms) * time.Millisecond):
	case <-r.Context().Done():
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"sleptMs": ms})
}

// handleFlaky fails with 500 with probability rate (0..1, default 0.5).
func handleFlaky(w http.ResponseWriter, r *http.Request) {
	rate, err := strconv.ParseFloat(r.URL.Query().Get("rate"), 64)
	if err != nil {
		rate = 0.5
	}
	if rand.Float64() < rate { //nolint:gosec // test traffic, not security
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "flaky failure"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func handleStatus(w http.ResponseWriter, r *http.Request) {
	code, err := strconv.Atoi(r.PathValue("code"))
	if err != nil || code < 200 || code > 599 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "code must be 200..599"})
		return
	}
	if code == http.StatusNoContent || code == http.StatusNotModified {
		w.WriteHeader(code)
		return
	}
	writeJSON(w, code, map[string]int{"status": code})
}

// handleRedirectChain redirects n times, ending at /echo.
func handleRedirectChain(w http.ResponseWriter, r *http.Request) {
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 0 || n > 50 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "n must be 0..50"})
		return
	}
	if n == 0 {
		http.Redirect(w, r, "/echo", http.StatusFound)
		return
	}
	http.Redirect(w, r, "/redirect/"+strconv.Itoa(n-1), http.StatusFound)
}

// handleRedirectTo redirects to an arbitrary URL. Test-only: it exists to
// verify that the engine blocks redirects to forbidden addresses.
func handleRedirectTo(w http.ResponseWriter, r *http.Request) {
	target := r.URL.Query().Get("url")
	if target == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "url is required"})
		return
	}
	http.Redirect(w, r, target, http.StatusFound) //nolint:gosec // intentional open redirect: test-only target for redirect blocking
}

// --- auth ---------------------------------------------------------------------

func equal(got, want string) bool {
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func checkBearer(r *http.Request) bool {
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && equal(tok, BearerToken)
}

func checkBasic(r *http.Request) bool {
	u, p, ok := r.BasicAuth()
	return ok && equal(u, BasicUser) && equal(p, BasicPass)
}

func requireAuth(check func(*http.Request) bool, challenge string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !check(r) {
			if challenge != "" {
				w.Header().Set("WWW-Authenticate", challenge)
			}
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"authenticated": true, "method": r.Method})
	}
}

// --- request log ----------------------------------------------------------------

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// Flush keeps streaming responses working through the recorder.
func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// record logs every request (bounded) and emits debug log lines.
func (s *server) record(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body string
		if r.Body != nil && r.ContentLength > 0 && r.ContentLength <= 64<<10 && !strings.HasPrefix(r.URL.Path, "/_testbed") {
			b, _ := io.ReadAll(r.Body)
			body = string(b)
			r.Body = io.NopCloser(strings.NewReader(body))
		}
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if !strings.HasPrefix(r.URL.Path, "/_testbed") {
			s.mu.Lock()
			if len(s.log) >= s.logCap {
				s.log = s.log[1:]
			}
			s.log = append(s.log, LoggedRequest{
				Time: time.Now().UTC(), Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery,
				Status: rec.status, Authorization: r.Header.Get("Authorization"), Body: body,
			})
			s.mu.Unlock()
		}
		level := slog.LevelDebug // load tests generate a lot of traffic
		if rec.status >= 500 {
			level = slog.LevelWarn
		}
		s.logger.Log(r.Context(), level, "request", "method", r.Method, "path", r.URL.Path, "status", rec.status)
	})
}

// listRequests returns logged requests, optionally filtered by ?path= prefix.
func (s *server) listRequests(w http.ResponseWriter, r *http.Request) {
	prefix := r.URL.Query().Get("path")
	s.mu.Lock()
	out := make([]LoggedRequest, 0, len(s.log))
	for _, e := range s.log {
		if prefix == "" || strings.HasPrefix(e.Path, prefix) {
			out = append(out, e)
		}
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"requests": out})
}

func (s *server) reset(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	s.log = nil
	s.items = map[int]json.RawMessage{}
	s.nextID = 1
	s.mu.Unlock()
	s.auth.reset()
	w.WriteHeader(http.StatusNoContent)
}
