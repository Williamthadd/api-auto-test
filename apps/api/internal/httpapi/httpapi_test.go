package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/williamthadd/api-auto-test/apps/api/internal/config"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(m.Run())
}

type fakeWorkers struct {
	n   int64
	err error
}

func (f fakeWorkers) ActiveCount(context.Context, time.Duration) (int64, error) { return f.n, f.err }

func okCheck(name string) Checker {
	return Checker{Name: name, Check: func(context.Context) error { return nil }}
}

func failCheck(name string) Checker {
	return Checker{Name: name, Check: func(context.Context) error {
		return errors.New("dial tcp db.internal:3306: user:hunter2 refused")
	}}
}

func newTestRouter(t *testing.T, mutate func(*Deps)) *gin.Engine {
	t.Helper()
	d := Deps{
		Config: config.Config{
			Env:                 config.EnvDevelopment,
			CORSAllowedOrigins:  []string{"http://localhost:5173"},
			MaxRequestBodyBytes: 1024,
		},
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Checkers: []Checker{okCheck("mysql"), okCheck("redis")},
		Workers:  fakeWorkers{n: 1},
	}
	if mutate != nil {
		mutate(&d)
	}
	return NewRouter(d)
}

func do(t *testing.T, h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return v
}

func TestHealthEndpoints(t *testing.T) {
	tests := []struct {
		name        string
		checkers    []Checker
		workers     WorkerCounter
		path        string
		wantCode    int
		wantStatus  string
		wantWorkers string // "" = no workers block expected
	}{
		{name: "liveness ignores dependencies", checkers: []Checker{failCheck("mysql")}, path: "/healthz", wantCode: 200, wantStatus: "ok"},
		{name: "ready when all checks pass", path: "/readyz", wantCode: 200, wantStatus: "ok"},
		{name: "not ready when a check fails", checkers: []Checker{okCheck("redis"), failCheck("mysql")}, path: "/readyz", wantCode: 503, wantStatus: "unavailable"},
		{name: "details ok", workers: fakeWorkers{n: 2}, path: "/api/v1/health", wantCode: 200, wantStatus: "ok", wantWorkers: "ok"},
		{name: "details degraded is still 200", checkers: []Checker{failCheck("mysql")}, workers: fakeWorkers{n: 1}, path: "/api/v1/health", wantCode: 200, wantStatus: "degraded", wantWorkers: "ok"},
		{name: "no workers reported as unavailable", workers: fakeWorkers{n: 0}, path: "/api/v1/health", wantCode: 200, wantStatus: "ok", wantWorkers: "unavailable"},
		{name: "worker count error", workers: fakeWorkers{err: errors.New("redis down")}, path: "/api/v1/health", wantCode: 200, wantStatus: "ok", wantWorkers: "unavailable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newTestRouter(t, func(d *Deps) {
				if tt.checkers != nil {
					d.Checkers = tt.checkers
				}
				if tt.workers != nil {
					d.Workers = tt.workers
				}
			})
			rec := do(t, r, httptest.NewRequest(http.MethodGet, tt.path, nil))
			if rec.Code != tt.wantCode {
				t.Fatalf("code = %d, want %d (body %s)", rec.Code, tt.wantCode, rec.Body)
			}
			body := decode[HealthResponse](t, rec)
			if body.Status != tt.wantStatus {
				t.Errorf("status = %q, want %q", body.Status, tt.wantStatus)
			}
			if tt.wantWorkers != "" {
				if body.Workers == nil || body.Workers.Status != tt.wantWorkers {
					t.Errorf("workers = %+v, want status %q", body.Workers, tt.wantWorkers)
				}
			}
			if strings.Contains(rec.Body.String(), "hunter2") || strings.Contains(rec.Body.String(), "db.internal") {
				t.Errorf("response leaks dependency error details: %s", rec.Body)
			}
		})
	}
}

func TestHealthDetailsShape(t *testing.T) {
	r := newTestRouter(t, func(d *Deps) { d.Checkers = []Checker{okCheck("mysql"), failCheck("redis")} })
	body := decode[HealthResponse](t, do(t, r, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)))
	if body.Env != "development" || body.Version.Version == "" || body.Time.IsZero() {
		t.Errorf("missing metadata: %+v", body)
	}
	if len(body.Checks) != 2 || body.Checks[0].Name != "mysql" || body.Checks[1].Name != "redis" {
		t.Fatalf("checks out of order: %+v", body.Checks)
	}
	if body.Checks[0].Status != StatusOK || body.Checks[1].Status != StatusUnavailable {
		t.Errorf("check statuses = %+v", body.Checks)
	}
}

func TestSecureHeaders(t *testing.T) {
	for _, prod := range []bool{false, true} {
		env := config.EnvDevelopment
		if prod {
			env = config.EnvProduction
		}
		r := newTestRouter(t, func(d *Deps) { d.Config.Env = env })
		rec := do(t, r, httptest.NewRequest(http.MethodGet, "/healthz", nil))
		for _, h := range []string{"X-Content-Type-Options", "X-Frame-Options", "Content-Security-Policy", "Referrer-Policy", "Cache-Control"} {
			if rec.Header().Get(h) == "" {
				t.Errorf("env=%s: missing %s", env, h)
			}
		}
		if hsts := rec.Header().Get("Strict-Transport-Security"); (hsts != "") != prod {
			t.Errorf("env=%s: HSTS = %q", env, hsts)
		}
	}
}

func TestCORS(t *testing.T) {
	tests := []struct {
		name      string
		origins   []string
		method    string
		origin    string
		host      string
		wantCode  int
		wantAllow string
	}{
		{name: "allowed origin", origins: []string{"http://localhost:5173"}, method: http.MethodGet, origin: "http://localhost:5173", wantCode: 200, wantAllow: "http://localhost:5173"},
		{name: "preflight from allowed origin", origins: []string{"http://localhost:5173"}, method: http.MethodOptions, origin: "http://localhost:5173", wantCode: 204, wantAllow: "http://localhost:5173"},
		{name: "foreign origin rejected", origins: []string{"http://localhost:5173"}, method: http.MethodGet, origin: "https://evil.example", wantCode: 403},
		{name: "empty allowlist rejects cross-origin", origins: nil, method: http.MethodPost, origin: "https://evil.example", wantCode: 403},
		{name: "empty allowlist allows same-origin", origins: nil, method: http.MethodGet, origin: "http://api.local", host: "api.local", wantCode: 200},
		{name: "no origin header is not CORS", origins: nil, method: http.MethodGet, wantCode: 200},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newTestRouter(t, func(d *Deps) { d.Config.CORSAllowedOrigins = tt.origins })
			req := httptest.NewRequest(tt.method, "/healthz", nil)
			if tt.host != "" {
				req.Host = tt.host
			}
			if tt.origin != "" {
				req.Header.Set("Origin", tt.origin)
			}
			if tt.method == http.MethodOptions {
				req.Header.Set("Access-Control-Request-Method", http.MethodGet)
			}
			rec := do(t, r, req)
			if rec.Code != tt.wantCode {
				t.Fatalf("code = %d, want %d", rec.Code, tt.wantCode)
			}
			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != tt.wantAllow {
				t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, tt.wantAllow)
			}
		})
	}
}

func TestRequestID(t *testing.T) {
	tests := []struct {
		name     string
		incoming string
		wantSame bool
	}{
		{name: "generated when absent", incoming: ""},
		{name: "valid id propagated", incoming: "abc-123_DEF.9", wantSame: true},
		{name: "invalid id replaced", incoming: "bad id\nwith newline"},
		{name: "overlong id replaced", incoming: strings.Repeat("a", 65)},
	}
	r := newTestRouter(t, nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
			if tt.incoming != "" {
				req.Header.Set(HeaderRequestID, tt.incoming)
			}
			got := do(t, r, req).Header().Get(HeaderRequestID)
			if !validRequestID.MatchString(got) {
				t.Fatalf("response id %q is not well-formed", got)
			}
			if (got == tt.incoming) != tt.wantSame {
				t.Errorf("id = %q, incoming %q, wantSame=%v", got, tt.incoming, tt.wantSame)
			}
		})
	}
}

func TestBodyLimit(t *testing.T) {
	r := newTestRouter(t, nil) // limit: 1024 bytes
	var readErr error
	r.POST("/test/echo", func(c *gin.Context) {
		_, readErr = io.ReadAll(c.Request.Body)
		if readErr != nil {
			writeError(c, http.StatusRequestEntityTooLarge, "body_too_large", "too large")
			return
		}
		c.Status(http.StatusNoContent)
	})

	t.Run("declared oversize rejected before handler", func(t *testing.T) {
		rec := do(t, r, httptest.NewRequest(http.MethodPost, "/test/echo", strings.NewReader(strings.Repeat("x", 2048))))
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("code = %d", rec.Code)
		}
		if decode[ErrorBody](t, rec).Error.Code != "body_too_large" {
			t.Errorf("body = %s", rec.Body)
		}
	})
	t.Run("streamed oversize fails on read", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/test/echo", io.NopCloser(strings.NewReader(strings.Repeat("x", 2048))))
		req.ContentLength = -1
		rec := do(t, r, req)
		var mbe *http.MaxBytesError
		if rec.Code != http.StatusRequestEntityTooLarge || !errors.As(readErr, &mbe) {
			t.Fatalf("code = %d, readErr = %v", rec.Code, readErr)
		}
	})
	t.Run("within limit accepted", func(t *testing.T) {
		rec := do(t, r, httptest.NewRequest(http.MethodPost, "/test/echo", strings.NewReader("small")))
		if rec.Code != http.StatusNoContent {
			t.Fatalf("code = %d", rec.Code)
		}
	})
}

func TestRecoveryAndFallbacks(t *testing.T) {
	r := newTestRouter(t, nil)
	r.GET("/test/panic", func(*gin.Context) { panic("boom") })

	tests := []struct {
		name     string
		method   string
		path     string
		wantCode int
		wantErr  string
	}{
		{name: "panic becomes 500", method: http.MethodGet, path: "/test/panic", wantCode: 500, wantErr: "internal_error"},
		{name: "unknown route", method: http.MethodGet, path: "/nope", wantCode: 404, wantErr: "not_found"},
		{name: "wrong method", method: http.MethodDelete, path: "/healthz", wantCode: 405, wantErr: "method_not_allowed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(t, r, httptest.NewRequest(tt.method, tt.path, nil))
			if rec.Code != tt.wantCode {
				t.Fatalf("code = %d, want %d", rec.Code, tt.wantCode)
			}
			body := decode[ErrorBody](t, rec)
			if body.Error.Code != tt.wantErr || body.Error.RequestID == "" {
				t.Errorf("error body = %+v", body)
			}
			if strings.Contains(rec.Body.String(), "boom") {
				t.Errorf("panic value leaked to client: %s", rec.Body)
			}
		})
	}
}
