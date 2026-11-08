package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

// loggedRequest is one entry of the testbed's request log.
type loggedRequest struct {
	Method string
	Path   string
	Query  string
	Status int
	Body   string
}

// testbedLog returns this test's requests (those carrying its marker) under a
// path prefix, oldest first.
func (e *env) testbedLog(prefix string) []loggedRequest {
	e.t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, e.testbed+"/_testbed/requests?path="+url.QueryEscape(prefix), nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var all struct{ Requests []loggedRequest }
	if err := json.NewDecoder(res.Body).Decode(&all); err != nil {
		e.t.Fatal(err)
	}
	var mine []loggedRequest
	for _, r := range all.Requests {
		if strings.Contains(r.Query, "marker="+e.marker) {
			mine = append(mine, r)
		}
	}
	return mine
}

// newRequest creates a POST /echo request with the test's marker and any overrides.
func (e *env) newRequest(f fixture, over map[string]any) uint64 {
	e.t.Helper()
	body := map[string]any{
		"collectionId": f.colID, "name": "request", "method": "POST", "url": "{{baseUrl}}/echo",
		"queryParams": []map[string]any{{"key": "marker", "value": e.marker, "enabled": true}},
		"authMode":    "none",
		"checks":      okStatusOnly,
	}
	for k, v := range over {
		body[k] = v
	}
	var r domain.Request
	e.must(http.StatusCreated, "alice", http.MethodPost, f.ws+"/requests", body, &r)
	return r.ID
}

// uploadDataset uploads a CSV or JSON file as a dataset and returns its id.
func (e *env) uploadDataset(f fixture, name, filename, content string) uint64 {
	e.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("name", name)
	part, err := mw.CreateFormFile("file", filename)
	if err != nil {
		e.t.Fatal(err)
	}
	_, _ = part.Write([]byte(content))
	_ = mw.Close()
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, e.server.URL+"/api/v1"+f.ws+"/datasets", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Test-User", "alice")
	res, err := e.server.Client().Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var ds domain.Dataset
	if res.StatusCode != http.StatusCreated {
		e.t.Fatalf("upload dataset = %d", res.StatusCode)
	}
	if err := json.NewDecoder(res.Body).Decode(&ds); err != nil {
		e.t.Fatal(err)
	}
	return ds.ID
}

// runWith starts a load run with a dataset attachment.
func (e *env) runWith(f fixture, reqID uint64, vus, seconds int, use map[string]any, thresholds ...map[string]any) domain.Run {
	e.t.Helper()
	body := map[string]any{"requestId": reqID, "environmentId": f.envID, "load": load(vus, seconds, thresholds...)}
	for k, v := range use {
		body[k] = v
	}
	var run domain.Run
	e.must(http.StatusAccepted, "alice", http.MethodPost, f.ws+"/runs", body, &run)
	return e.waitRun(f.ws, run.ID, 120*time.Second)
}

// echoed decodes the JSON body a request sent to /echo (the testbed logs request bodies as text).
func echoed[T any](t *testing.T, r loggedRequest) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(r.Body), &v); err != nil {
		t.Fatalf("request body %q is not the expected JSON: %v", r.Body, err)
	}
	return v
}
