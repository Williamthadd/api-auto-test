package domain

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Global sanity bounds for load specs; workspace quotas are stricter and are
// enforced when a run is created.
const (
	MaxLoadVUs         = 100_000
	MaxLoadDurationSec = 7 * 24 * 3600
	MaxLoadStages      = 50
)

// LoadKind labels a profile in the UI (presets: load, stress, spike, soak).
type LoadKind string

// Load kinds.
const (
	KindLoad   LoadKind = "load"
	KindStress LoadKind = "stress"
	KindSpike  LoadKind = "spike"
	KindSoak   LoadKind = "soak"
	KindCustom LoadKind = "custom"
)

// Executors (k6 scenario executors) supported by the load model.
const (
	ExecConstantVUs         = "constant-vus"
	ExecRampingVUs          = "ramping-vus"
	ExecConstantArrivalRate = "constant-arrival-rate"
	ExecRampingArrivalRate  = "ramping-arrival-rate"
	ExecPerVUIterations     = "per-vu-iterations"
	ExecSharedIterations    = "shared-iterations"
)

// Stage is one ramp step: reach Target (VUs or iterations per time unit) over DurationSec.
type Stage struct {
	DurationSec int `json:"durationSec"`
	Target      int `json:"target"`
}

// ThinkTime pauses between iterations: fixed when MaxMs == MinMs, random in [MinMs, MaxMs] otherwise.
type ThinkTime struct {
	MinMs int `json:"minMs"`
	MaxMs int `json:"maxMs"`
}

// LoadSpec is the validated load model. It is deliberately not raw k6
// options: the worker translates it into a k6 scenario, so users cannot set
// options such as `hosts` that would bypass the target guard.
type LoadSpec struct {
	Executor        string    `json:"executor"`
	VUs             int       `json:"vus,omitempty"`
	DurationSec     int       `json:"durationSec,omitempty"`
	StartVUs        int       `json:"startVus,omitempty"`
	Stages          []Stage   `json:"stages,omitempty"`
	Rate            int       `json:"rate,omitempty"`
	StartRate       int       `json:"startRate,omitempty"`
	TimeUnitSec     int       `json:"timeUnitSec,omitempty"`
	PreAllocatedVUs int       `json:"preAllocatedVus,omitempty"`
	MaxVUs          int       `json:"maxVus,omitempty"`
	Iterations      int       `json:"iterations,omitempty"`
	MaxDurationSec  int       `json:"maxDurationSec,omitempty"`
	GracefulStopSec int       `json:"gracefulStopSec,omitempty"`
	ThinkTime       ThinkTime `json:"thinkTime"`
}

// Threshold is a pass/fail criterion, e.g. http_req_duration p(95) < 500.
type Threshold struct {
	Metric      string  `json:"metric"`
	Stat        string  `json:"stat"`
	Op          string  `json:"op"`
	Value       float64 `json:"value"`
	AbortOnFail bool    `json:"abortOnFail"`
}

// LoadProfileSpec is the editable part of a load profile.
type LoadProfileSpec struct {
	Name       string      `json:"name"`
	Kind       LoadKind    `json:"kind"`
	Spec       LoadSpec    `json:"spec"`
	Thresholds []Threshold `json:"thresholds"`
}

// LoadProfile is a stored load profile.
type LoadProfile struct {
	ID uint64 `json:"id"`
	LoadProfileSpec
	Timestamps
}

type metricType int

const (
	metricTrend metricType = iota
	metricRate
	metricCounter
	metricGauge
)

// Metrics that thresholds may reference, with their k6 metric type.
var thresholdMetrics = map[string]metricType{
	"http_req_duration":        metricTrend,
	"http_req_waiting":         metricTrend,
	"http_req_connecting":      metricTrend,
	"http_req_tls_handshaking": metricTrend,
	"http_req_failed":          metricRate,
	"http_reqs":                metricCounter,
	"iterations":               metricCounter,
	"iteration_duration":       metricTrend,
	"checks":                   metricRate,
	"data_received":            metricCounter,
	"data_sent":                metricCounter,
	"vus":                      metricGauge,
	"ws_connecting":            metricTrend,
	"ws_session_duration":      metricTrend,
	"ws_msgs_received":         metricCounter,
	"ws_msgs_sent":             metricCounter,
	"ws_expect_latency_ms":     metricTrend,
	"script_errors":            metricCounter,
}

var percentileRe = regexp.MustCompile(`^p\((\d{1,2}(\.\d{1,2})?|100)\)$`)

func statAllowed(mt metricType, stat string) bool {
	switch mt {
	case metricTrend:
		return stat == "avg" || stat == "min" || stat == "max" || stat == "med" || percentileRe.MatchString(stat)
	case metricRate:
		return stat == "rate"
	case metricCounter:
		return stat == "count" || stat == "rate"
	case metricGauge:
		return stat == "value"
	}
	return false
}

// Expression renders the threshold in k6 syntax ("p(95)<500"). It is built
// only from validated parts, never from free text.
func (t Threshold) Expression() string {
	return t.Stat + t.Op + strconv.FormatFloat(t.Value, 'f', -1, 64)
}

// Normalize trims names and removes fields irrelevant to the executor.
func (p *LoadProfileSpec) Normalize() {
	p.Name = strings.TrimSpace(p.Name)
	if p.Kind == "" {
		p.Kind = KindCustom
	}
	if p.Thresholds == nil {
		p.Thresholds = []Threshold{}
	}
	s := &p.Spec
	keep := LoadSpec{Executor: s.Executor, ThinkTime: s.ThinkTime, GracefulStopSec: s.GracefulStopSec}
	switch s.Executor {
	case ExecConstantVUs:
		keep.VUs, keep.DurationSec = s.VUs, s.DurationSec
	case ExecRampingVUs:
		keep.StartVUs, keep.Stages = s.StartVUs, s.Stages
	case ExecConstantArrivalRate:
		keep.Rate, keep.TimeUnitSec, keep.DurationSec, keep.PreAllocatedVUs, keep.MaxVUs = s.Rate, s.TimeUnitSec, s.DurationSec, s.PreAllocatedVUs, s.MaxVUs
	case ExecRampingArrivalRate:
		keep.StartRate, keep.TimeUnitSec, keep.Stages, keep.PreAllocatedVUs, keep.MaxVUs = s.StartRate, s.TimeUnitSec, s.Stages, s.PreAllocatedVUs, s.MaxVUs
	case ExecPerVUIterations, ExecSharedIterations:
		keep.VUs, keep.Iterations, keep.MaxDurationSec = s.VUs, s.Iterations, s.MaxDurationSec
	default:
		return
	}
	if (keep.Executor == ExecConstantArrivalRate || keep.Executor == ExecRampingArrivalRate) && keep.TimeUnitSec == 0 {
		keep.TimeUnitSec = 1
	}
	if keep.ThinkTime.MaxMs < keep.ThinkTime.MinMs {
		keep.ThinkTime.MaxMs = keep.ThinkTime.MinMs
	}
	*s = keep
}

// Validate checks a normalized load profile.
func (p *LoadProfileSpec) Validate() error {
	var v Validator
	ValidateName(&v, "name", p.Name)
	switch p.Kind {
	case KindLoad, KindStress, KindSpike, KindSoak, KindCustom:
	default:
		v.Addf("kind", "must be load, stress, spike, soak or custom")
	}
	v.Merge("spec", p.Spec.validate())
	if len(p.Thresholds) > 50 {
		v.Addf("thresholds", "must have at most 50 entries")
	}
	for i, t := range p.Thresholds {
		f := fmt.Sprintf("thresholds[%d]", i)
		mt, ok := thresholdMetrics[t.Metric]
		if !v.Check(ok, f+".metric", "is not a supported metric") {
			continue
		}
		v.Check(statAllowed(mt, t.Stat), f+".stat", "is not valid for metric "+t.Metric)
		switch t.Op {
		case "<", "<=", ">", ">=":
		default:
			v.Addf(f+".op", "must be <, <=, > or >=")
		}
		v.Check(t.Value >= 0 && t.Value <= 1e12, f+".value", "must be between 0 and 1e12")
	}
	return v.Err()
}

func between(v *Validator, field string, n, lo, hi int) {
	v.Check(n >= lo && n <= hi, field, fmt.Sprintf("must be between %d and %d", lo, hi))
}

func (s LoadSpec) validate() error {
	var v Validator
	switch s.Executor {
	case ExecConstantVUs:
		between(&v, "vus", s.VUs, 1, MaxLoadVUs)
		between(&v, "durationSec", s.DurationSec, 1, MaxLoadDurationSec)
	case ExecRampingVUs:
		between(&v, "startVus", s.StartVUs, 0, MaxLoadVUs)
		validateStages(&v, s.Stages, MaxLoadVUs)
	case ExecConstantArrivalRate:
		between(&v, "rate", s.Rate, 1, 1_000_000)
		between(&v, "durationSec", s.DurationSec, 1, MaxLoadDurationSec)
		validateArrivalVUs(&v, s)
	case ExecRampingArrivalRate:
		between(&v, "startRate", s.StartRate, 0, 1_000_000)
		validateStages(&v, s.Stages, 1_000_000)
		validateArrivalVUs(&v, s)
	case ExecPerVUIterations, ExecSharedIterations:
		between(&v, "vus", s.VUs, 1, MaxLoadVUs)
		between(&v, "iterations", s.Iterations, 1, 100_000_000)
		between(&v, "maxDurationSec", s.MaxDurationSec, 1, MaxLoadDurationSec)
		if s.Executor == ExecSharedIterations {
			v.Check(s.Iterations >= s.VUs, "iterations", "must be at least vus for shared-iterations")
		}
	default:
		v.Addf("executor", "must be one of constant-vus, ramping-vus, constant-arrival-rate, ramping-arrival-rate, per-vu-iterations, shared-iterations")
		return v.Err()
	}
	between(&v, "gracefulStopSec", s.GracefulStopSec, 0, 3600)
	between(&v, "thinkTime.minMs", s.ThinkTime.MinMs, 0, 600_000)
	between(&v, "thinkTime.maxMs", s.ThinkTime.MaxMs, 0, 600_000)
	if v.Valid() {
		v.Check(s.TotalDurationSec() <= MaxLoadDurationSec, "", "total duration must be at most 7 days")
	}
	return v.Err()
}

func validateArrivalVUs(v *Validator, s LoadSpec) {
	between(v, "timeUnitSec", s.TimeUnitSec, 1, 3600)
	between(v, "preAllocatedVus", s.PreAllocatedVUs, 1, MaxLoadVUs)
	between(v, "maxVus", s.MaxVUs, 1, MaxLoadVUs)
	v.Check(s.MaxVUs >= s.PreAllocatedVUs, "maxVus", "must be at least preAllocatedVus")
}

func validateStages(v *Validator, stages []Stage, maxTarget int) {
	if !v.Check(len(stages) >= 1 && len(stages) <= MaxLoadStages, "stages", fmt.Sprintf("must have 1 to %d stages", MaxLoadStages)) {
		return
	}
	for i, st := range stages {
		between(v, fmt.Sprintf("stages[%d].durationSec", i), st.DurationSec, 1, MaxLoadDurationSec)
		between(v, fmt.Sprintf("stages[%d].target", i), st.Target, 0, maxTarget)
	}
}

// PeakVUs is the most VUs the spec can run concurrently (used for quotas).
func (s LoadSpec) PeakVUs() int {
	switch s.Executor {
	case ExecRampingVUs:
		peak := s.StartVUs
		for _, st := range s.Stages {
			peak = max(peak, st.Target)
		}
		return peak
	case ExecConstantArrivalRate, ExecRampingArrivalRate:
		return s.MaxVUs
	default:
		return s.VUs
	}
}

// TotalDurationSec is the longest the spec can run, excluding graceful stop.
func (s LoadSpec) TotalDurationSec() int {
	switch s.Executor {
	case ExecRampingVUs, ExecRampingArrivalRate:
		total := 0
		for _, st := range s.Stages {
			total += st.DurationSec
		}
		return total
	case ExecPerVUIterations, ExecSharedIterations:
		return s.MaxDurationSec
	default:
		return s.DurationSec
	}
}

// MarshalSpec and MarshalThresholds produce the stored JSON.
func MarshalSpec(s LoadSpec) (json.RawMessage, error) { return json.Marshal(s) }

// MarshalThresholds encodes thresholds for storage.
func MarshalThresholds(t []Threshold) (json.RawMessage, error) { return json.Marshal(t) }
