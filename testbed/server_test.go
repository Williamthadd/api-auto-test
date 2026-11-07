package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEcho(t *testing.T) {
	srv := httptest.NewServer(NewHandler(slog.New(slog.NewTextHandler(io.Discard, nil))))
	t.Cleanup(srv.Close)

	tests := []struct {
		name       string
		method     string
		body       string
		wantBody   string
		wantBase64 string
	}{
		{name: "GET", method: http.MethodGet},
		{name: "POST json", method: http.MethodPost, body: `{"a":1}`, wantBody: `{"a":1}`},
		{name: "PUT", method: http.MethodPut, body: "put-body", wantBody: "put-body"},
		{name: "PATCH", method: http.MethodPatch, body: "patch-body", wantBody: "patch-body"},
		{name: "DELETE", method: http.MethodDelete},
		{name: "OPTIONS", method: http.MethodOptions},
		{name: "binary body", method: http.MethodPost, body: "\xff\xfe\x00", wantBase64: "//4A"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), tt.method, srv.URL+"/echo/ignored?x=1&x=2&y=z", strings.NewReader(tt.body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("X-Custom", "hello")
			res, err := srv.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = res.Body.Close() }()
			if res.StatusCode != http.StatusOK {
				t.Fatalf("status = %d", res.StatusCode)
			}
			var got EchoResponse
			if err := json.NewDecoder(res.Body).Decode(&got); err != nil {
				t.Fatal(err)
			}
			if got.Method != tt.method || got.Body != tt.wantBody || got.BodyBase64 != tt.wantBase64 {
				t.Errorf("echo = %+v", got)
			}
			if got.BodyBytes != len(tt.body) {
				t.Errorf("bodyBytes = %d, want %d", got.BodyBytes, len(tt.body))
			}
			if strings.Join(got.Query["x"], ",") != "1,2" || got.Query["y"][0] != "z" {
				t.Errorf("query = %v", got.Query)
			}
			if h := got.Headers["X-Custom"]; len(h) != 1 || h[0] != "hello" {
				t.Errorf("headers = %v", got.Headers)
			}
		})
	}
}

func TestEchoHEADAndHealth(t *testing.T) {
	h := NewHandler(slog.New(slog.NewTextHandler(io.Discard, nil)))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodHead, "/echo", nil))
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Errorf("HEAD /echo: code=%d body=%q", rec.Code, rec.Body)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok"`) {
		t.Errorf("GET /healthz: code=%d body=%q", rec.Code, rec.Body)
	}
}
