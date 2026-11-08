package k6out

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

type summaryMetric struct {
	Type       string                       `json:"type"`
	Values     map[string]float64           `json:"values"`
	Thresholds map[string]struct{ OK bool } `json:"thresholds"`
}

type summaryGroup struct {
	Checks []struct {
		Name   string `json:"name"`
		Passes uint64 `json:"passes"`
		Fails  uint64 `json:"fails"`
	} `json:"checks"`
	Groups []summaryGroup `json:"groups"`
}

type rawSummary struct {
	Metrics   map[string]summaryMetric `json:"metrics"`
	RootGroup summaryGroup             `json:"root_group"`
	State     struct {
		TestRunDurationMs float64 `json:"testRunDurationMs"`
	} `json:"state"`
}

func collectChecks(g summaryGroup, into map[string]*domain.CheckResult) {
	for _, c := range g.Checks {
		r := into[c.Name]
		if r == nil {
			r = &domain.CheckResult{Name: c.Name}
			into[c.Name] = r
		}
		r.Passes += c.Passes
		r.Fails += c.Fails
	}
	for _, sub := range g.Groups {
		collectChecks(sub, into)
	}
}

// ParseSummary converts handleSummary's data into a RunSummary. statusCodes
// and maxVUs come from the aggregated stream (the summary has neither).
func ParseSummary(data []byte, statusCodes map[string]uint64, maxVUs uint32) (domain.RunSummary, error) {
	var raw rawSummary
	if err := json.Unmarshal(data, &raw); err != nil {
		return domain.RunSummary{}, fmt.Errorf("parse k6 summary: %w", err)
	}
	m := raw.Metrics
	val := func(metric, key string) float64 { return m[metric].Values[key] }

	s := domain.RunSummary{
		TotalRequests: uint64(val("http_reqs", "count")),
		// For the Rate metric http_req_failed, "passes" counts failed requests.
		FailedRequests: uint64(val("http_req_failed", "passes")),
		ErrorRate:      val("http_req_failed", "rate"),
		AvgRPS:         val("http_reqs", "rate"),
		MaxVUs:         max(maxVUs, uint32(val("vus_max", "max")), uint32(val("vus", "max"))),
		Duration: domain.DurationStats{
			Avg: val("http_req_duration", "avg"), P50: val("http_req_duration", "med"),
			P90: val("http_req_duration", "p(90)"), P95: val("http_req_duration", "p(95)"),
			P99: val("http_req_duration", "p(99)"), Max: val("http_req_duration", "max"),
		},
		DataSent:     uint64(val("data_sent", "count")),
		DataReceived: uint64(val("data_received", "count")),
		// Absent from the summary when no hook ever threw.
		ScriptErrors: uint64(val("script_errors", "count")),
		StatusCodes:  statusCodes,
		Thresholds:   []domain.ThresholdResult{},
		Checks:       []domain.CheckResult{},
	}
	if s.StatusCodes == nil {
		s.StatusCodes = map[string]uint64{}
	}
	for _, name := range slices.Sorted(keys(m)) {
		if strings.Contains(name, "{") { // sub-metrics are reported under their parent
			continue
		}
		for _, expr := range slices.Sorted(keys(m[name].Thresholds)) {
			s.Thresholds = append(s.Thresholds, domain.ThresholdResult{Metric: name, Expression: expr, OK: m[name].Thresholds[expr].OK})
		}
	}
	checks := map[string]*domain.CheckResult{}
	collectChecks(raw.RootGroup, checks)
	for _, name := range slices.Sorted(keys(checks)) {
		s.Checks = append(s.Checks, *checks[name])
	}
	return s, nil
}

func keys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}
