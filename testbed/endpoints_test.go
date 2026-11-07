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

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(NewHandler(slog.New(slog.NewTextHandler(io.Discard, nil))))
	t.Cleanup(srv.Close)
	return srv
}

type result struct {
	StatusCode int
	Header     http.Header
}

func call(t *testing.T, srv *httptest.Server, method, path, body string, hdr map[string]string) (result, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return result{StatusCode: res.StatusCode, Header: res.Header}, string(b)
}

func TestItemsCRUD(t *testing.T) {
	srv := newTestServer(t)
	steps := []struct {
		method, path, body string
		want               int
		contains           string
	}{
		{"POST", "/items", `{"name":"a"}`, 201, `"id":1`},
		{"POST", "/items", `not json`, 400, "valid JSON"},
		{"GET", "/items/1", "", 200, `"name":"a"`},
		{"PUT", "/items/1", `{"name":"b"}`, 200, `"name":"b"`},
		{"PATCH", "/items/7", `{"name":"c"}`, 200, `"id":7`},
		{"GET", "/items", "", 200, `"id":7`},
		{"HEAD", "/items/1", "", 200, ""},
		{"OPTIONS", "/items/1", "", 204, ""},
		{"DELETE", "/items/1", "", 204, ""},
		{"GET", "/items/1", "", 404, "not found"},
		{"GET", "/items/abc", "", 404, ""},
	}
	for _, st := range steps {
		res, body := call(t, srv, st.method, st.path, st.body, map[string]string{"Content-Type": "application/json"})
		if res.StatusCode != st.want || !strings.Contains(body, st.contains) {
			t.Errorf("%s %s = %d %q, want %d containing %q", st.method, st.path, res.StatusCode, body, st.want, st.contains)
		}
	}
}

func TestBehaviourEndpoints(t *testing.T) {
	srv := newTestServer(t)
	tests := []struct {
		path     string
		want     int
		location string
	}{
		{"/status/503", 503, ""},
		{"/status/204", 204, ""},
		{"/status/99", 400, ""},
		{"/slow?ms=5", 200, ""},
		{"/flaky?rate=1", 500, ""},
		{"/flaky?rate=0", 200, ""},
		{"/redirect/2", 302, "/redirect/1"},
		{"/redirect/0", 302, "/echo"},
		{"/redirect-to?url=http://169.254.169.254/", 302, "http://169.254.169.254/"},
		{"/redirect-to", 400, ""},
	}
	for _, tt := range tests {
		res, body := call(t, srv, "GET", tt.path, "", nil)
		if res.StatusCode != tt.want {
			t.Errorf("GET %s = %d (%s), want %d", tt.path, res.StatusCode, body, tt.want)
		}
		if tt.location != "" && res.Header.Get("Location") != tt.location {
			t.Errorf("GET %s Location = %q, want %q", tt.path, res.Header.Get("Location"), tt.location)
		}
	}
}

func TestAuthEndpoints(t *testing.T) {
	srv := newTestServer(t)
	basic := "Basic " + "dGVzdHVzZXI6dGVzdHBhc3M=" // testuser:testpass
	tests := []struct {
		name string
		path string
		hdr  map[string]string
		want int
	}{
		{"bearer ok", "/auth/bearer", map[string]string{"Authorization": "Bearer " + BearerToken}, 200},
		{"bearer wrong", "/auth/bearer", map[string]string{"Authorization": "Bearer nope"}, 401},
		{"bearer missing", "/auth/bearer", nil, 401},
		{"basic ok", "/auth/basic", map[string]string{"Authorization": basic}, 200},
		{"basic wrong", "/auth/basic", map[string]string{"Authorization": "Basic dTpw"}, 401},
		{"api key header ok", "/auth/apikey-header", map[string]string{"X-API-Key": APIKey}, 200},
		{"api key header wrong", "/auth/apikey-header", map[string]string{"X-API-Key": "x"}, 401},
		{"api key query ok", "/auth/apikey-query?api_key=" + APIKey, nil, 200},
		{"api key query missing", "/auth/apikey-query", nil, 401},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, m := range []string{"GET", "POST", "DELETE"} {
				res, _ := call(t, srv, m, tt.path, "", tt.hdr)
				if res.StatusCode != tt.want {
					t.Errorf("%s %s = %d, want %d", m, tt.path, res.StatusCode, tt.want)
				}
			}
		})
	}
	if res, _ := call(t, srv, "GET", "/auth/basic", "", nil); res.Header.Get("WWW-Authenticate") == "" {
		t.Error("basic challenge missing")
	}
}

func TestRequestLog(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/echo/x", `{"n":1}`, map[string]string{"Authorization": "Bearer abc"})
	call(t, srv, "GET", "/status/500", "", nil)

	_, body := call(t, srv, "GET", "/_testbed/requests?path=/echo", "", nil)
	var got struct {
		Requests []LoggedRequest `json:"requests"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Requests) != 1 || got.Requests[0].Body != `{"n":1}` || got.Requests[0].Authorization != "Bearer abc" || got.Requests[0].Method != "POST" {
		t.Fatalf("log = %+v", got.Requests)
	}

	call(t, srv, "POST", "/_testbed/reset", "", nil)
	_, body = call(t, srv, "GET", "/_testbed/requests", "", nil)
	if !strings.Contains(body, `"requests":[]`) {
		t.Fatalf("after reset: %s", body)
	}
}
