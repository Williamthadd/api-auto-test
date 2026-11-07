package k6out

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParseLineRealOutput(t *testing.T) {
	data, err := os.ReadFile("testdata/metrics.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var points []Point
	for line := range bytes.SplitSeq(data, []byte("\n")) {
		if p, ok := ParseLine(line); ok {
			points = append(points, p)
		}
	}
	if len(points) != 6 {
		t.Fatalf("points = %d, want 6 (metric declarations skipped)", len(points))
	}
	p := points[0]
	if p.Metric != "http_reqs" || p.Value != 1 || p.Tags["method"] != "GET" || p.Time.IsZero() {
		t.Errorf("first point = %+v", p)
	}
	for _, bad := range []string{"", "{}", `{"type":"Point"`, `{"type":"Metric","data":{}}`} {
		if _, ok := ParseLine([]byte(bad)); ok {
			t.Errorf("ParseLine(%q) accepted", bad)
		}
	}
}

func pt(metric string, sec float64, v float64, tags map[string]string) Point {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	return Point{Metric: metric, Time: base.Add(time.Duration(sec * float64(time.Second))), Value: v, Tags: tags}
}

func TestAggregator(t *testing.T) {
	a := NewAggregator()
	ok200 := map[string]string{"status": "200"}
	for _, p := range []Point{
		pt("vus", 0.1, 2, nil),
		pt("http_reqs", 0.2, 1, ok200), pt("http_req_duration", 0.2, 10, nil), pt("http_req_failed", 0.2, 0, nil),
		pt("http_reqs", 0.7, 1, map[string]string{"status": "500"}), pt("http_req_duration", 0.7, 30, nil), pt("http_req_failed", 0.7, 1, nil),
		pt("checks", 0.7, 1, nil), pt("checks", 0.8, 0, nil),
		pt("data_sent", 0.7, 100, nil), pt("data_received", 0.7, 250, nil),
		// second 1 is empty; second 2 has one request
		pt("vus", 2.1, 5, nil), pt("http_reqs", 2.5, 1, ok200), pt("http_req_duration", 2.5, 20, nil),
	} {
		a.Add(p)
	}
	// newest=2, lag=2: only second 0 is closed; 1 and 2 may still get late points.
	got := a.Flush(false)
	if len(got) != 1 || got[0].T != 0 {
		t.Fatalf("closed buckets = %+v", got)
	}
	a.Add(pt("vus", 4.0, 5, nil)) // newest=4 → seconds 1..2 close
	got = append(got, a.Flush(false)...)
	if len(got) != 3 {
		t.Fatalf("closed buckets = %+v", got)
	}
	s0 := got[0]
	if s0.T != 0 || s0.VUs != 2 || s0.Requests != 2 || s0.Failed != 1 || s0.RPS != 2 || s0.ErrorRate != 0.5 {
		t.Errorf("second 0 = %+v", s0)
	}
	if s0.AvgMs != 20 || s0.P95Ms != 29 || s0.ChecksPassed != 1 || s0.ChecksFailed != 1 || s0.DataSent != 100 || s0.DataReceived != 250 {
		t.Errorf("second 0 stats = %+v", s0)
	}
	if s0.StatusCodes["200"] != 1 || s0.StatusCodes["500"] != 1 {
		t.Errorf("status codes = %v", s0.StatusCodes)
	}
	// Second 1 has no samples at all: zero traffic, VUs carried from second 0.
	if got[1].T != 1 || got[1].Requests != 0 || got[1].VUs != 2 || got[2].Requests != 1 || got[2].VUs != 5 {
		t.Errorf("gap handling = %+v", got[1:])
	}

	a.Add(pt("http_reqs", 1.5, 1, ok200)) // late point for a flushed second: dropped
	rest := a.Flush(true)
	if len(rest) != 2 || rest[0].T != 3 || rest[1].T != 4 || a.MaxVUs() != 5 {
		t.Fatalf("final flush = %+v (maxVUs %d)", rest, a.MaxVUs())
	}
	if again := a.Flush(true); len(again) != 0 {
		t.Fatalf("flush must emit each second once: %+v", again)
	}
	if NewAggregator().Flush(true) != nil {
		t.Error("empty aggregator should flush nothing")
	}
}

func TestPercentile(t *testing.T) {
	tests := []struct {
		vals []float64
		p    float64
		want float64
	}{
		{nil, 95, 0},
		{[]float64{7}, 95, 7},
		{[]float64{10, 30}, 95, 29},
		{[]float64{5, 1, 3, 2, 4}, 50, 3},
		{[]float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, 90, 9.1},
		{[]float64{1, 2, 3}, 100, 3},
	}
	for _, tt := range tests {
		if got := Percentile(append([]float64(nil), tt.vals...), tt.p); round3(got) != tt.want {
			t.Errorf("Percentile(%v, %v) = %v, want %v", tt.vals, tt.p, got, tt.want)
		}
	}
}

func TestParseSummaryRealOutput(t *testing.T) {
	data, err := os.ReadFile("testdata/summary.json")
	if err != nil {
		t.Fatal(err)
	}
	s, err := ParseSummary(data, map[string]uint64{"404": 2}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if s.TotalRequests != 3 || s.FailedRequests != 2 || s.ErrorRate < 0.66 || s.ErrorRate > 0.67 {
		t.Errorf("requests = %+v", s)
	}
	if s.Duration.P95 == 0 || s.Duration.Max < s.Duration.P95 || s.MaxVUs != 1 || s.StatusCodes["404"] != 2 {
		t.Errorf("duration/vus = %+v", s)
	}
	if len(s.Thresholds) != 1 || s.Thresholds[0].Metric != "http_req_failed" || s.Thresholds[0].Expression != "rate<0.01" || s.Thresholds[0].OK {
		t.Errorf("thresholds = %+v", s.Thresholds)
	}
	if len(s.Checks) != 1 || s.Checks[0].Name != "is 200" || s.Checks[0].Fails != 1 {
		t.Errorf("checks = %+v", s.Checks)
	}
	if _, err := ParseSummary([]byte("{"), nil, 0); err == nil {
		t.Error("invalid summary accepted")
	}
}

func TestReadConsole(t *testing.T) {
	in := strings.Join([]string{
		`{"level":"info","msg":"__AAT_DEBUG__ {\"type\":\"response\",\"data\":{\"status\":200}}","time":"2026-01-01T00:00:00Z"}`,
		`{"level":"warning","msg":"user log line","time":"2026-01-01T00:00:01Z"}`,
		`{"level":"info","msg":"__AAT_DEBUG__ not json"}`,
		`plain text line`,
		``,
	}, "\n")
	logs, debug, err := ReadConsole(strings.NewReader(in), "__AAT_DEBUG__ ")
	if err != nil {
		t.Fatal(err)
	}
	if len(debug) != 1 || debug[0].Type != "response" || !strings.Contains(string(debug[0].Data), `"status":200`) {
		t.Errorf("debug = %+v", debug)
	}
	if len(logs) != 3 || logs[0].Level != "warning" || logs[0].Message != "user log line" || logs[2].Message != "plain text line" {
		t.Errorf("logs = %+v", logs)
	}
}

func TestStderrError(t *testing.T) {
	stderr := `{"level":"warning","msg":"Request Failed","error":"dial tcp: refused"}
{"level":"error","msg":"thresholds on metrics 'http_req_failed' have been crossed"}
`
	if got := StderrError(stderr); got != "thresholds on metrics 'http_req_failed' have been crossed" {
		t.Errorf("got %q", got)
	}
	if got := StderrError("panic: boom\n"); got != "panic: boom" {
		t.Errorf("plain = %q", got)
	}
	if got := StderrError(`{"level":"warning","msg":"Request Failed","error":"x"}`); got != "Request Failed: x" {
		t.Errorf("warning only = %q", got)
	}
}

func TestTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "metrics.json")
	done := make(chan struct{})
	var mu sync.Mutex
	var got []string
	errCh := make(chan error, 1)
	go func() {
		errCh <- Tail(context.Background(), path, done, 5*time.Millisecond, func(b []byte) {
			mu.Lock()
			got = append(got, string(b))
			mu.Unlock()
		})
	}()
	time.Sleep(20 * time.Millisecond) // file does not exist yet
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("one\ntw")
	time.Sleep(20 * time.Millisecond)
	_, _ = f.WriteString("o\nthree") // partial last line, flushed on finish
	_ = f.Close()
	close(done)
	if err := <-errCh; err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "one,two,three" {
		t.Fatalf("lines = %v", got)
	}
}
