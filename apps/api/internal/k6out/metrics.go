// Package k6out parses what k6 writes during and after a run: the JSON
// metrics stream (--out json), the end-of-test summary (handleSummary) and
// console output (--console-output, including engine debug lines).
package k6out

import (
	"bytes"
	"encoding/json"
	"math"
	"slices"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

// Point is one metric sample from the JSON output.
type Point struct {
	Metric string
	Time   time.Time
	Value  float64
	Tags   map[string]string
}

var pointMarker = []byte(`"type":"Point"`)

// ParseLine decodes a JSON output line; ok is false for non-point lines
// (metric declarations, blank or partial lines).
func ParseLine(line []byte) (Point, bool) {
	if !bytes.Contains(line, pointMarker) {
		return Point{}, false
	}
	var raw struct {
		Metric string `json:"metric"`
		Data   struct {
			Time  time.Time         `json:"time"`
			Value float64           `json:"value"`
			Tags  map[string]string `json:"tags"`
		} `json:"data"`
	}
	if err := json.Unmarshal(line, &raw); err != nil || raw.Metric == "" {
		return Point{}, false
	}
	return Point{Metric: raw.Metric, Time: raw.Data.Time, Value: raw.Data.Value, Tags: raw.Data.Tags}, true
}

type bucket struct {
	vus          uint32
	hasVUs       bool // a vus sample landed in this second
	requests     uint32
	failed       uint32
	failedPoints uint32 // http_req_failed samples seen
	durations    []float64
	checksPassed uint32
	checksFailed uint32
	dataSent     uint64
	dataRecv     uint64
	statusCodes  map[string]uint32
}

// Aggregator folds points into one-second buckets relative to the first point.
// Buckets older than the newest point by more than Lag are "closed" and
// returned by Flush exactly once.
type Aggregator struct {
	Lag     int // seconds a bucket stays open for late points (default 2)
	start   time.Time
	started bool
	buckets map[int]*bucket
	flushed int // all buckets < flushed have been emitted
	newest  int
	maxVUs  uint32
	lastVUs uint32 // carried into seconds without a vus sample
}

// NewAggregator returns an empty aggregator.
func NewAggregator() *Aggregator {
	return &Aggregator{Lag: 2, buckets: map[int]*bucket{}}
}

// Add folds p into its bucket. Points for already-flushed seconds are dropped.
func (a *Aggregator) Add(p Point) {
	if !a.started {
		a.start = p.Time.Truncate(time.Second)
		a.started = true
	}
	sec := int(p.Time.Sub(a.start) / time.Second)
	if sec < a.flushed || sec < 0 {
		return
	}
	a.newest = max(a.newest, sec)
	b := a.buckets[sec]
	if b == nil {
		b = &bucket{statusCodes: map[string]uint32{}}
		a.buckets[sec] = b
	}
	switch p.Metric {
	case "vus":
		v := uint32(max(p.Value, 0))
		b.vus = max(b.vus, v)
		b.hasVUs = true
		a.maxVUs = max(a.maxVUs, v)
	case "http_reqs":
		b.requests++
		if s := p.Tags["status"]; s != "" {
			b.statusCodes[s]++
		}
	case "http_req_failed":
		b.failedPoints++
		if p.Value != 0 {
			b.failed++
		}
	case "http_req_duration":
		b.durations = append(b.durations, p.Value)
	case "checks":
		if p.Value != 0 {
			b.checksPassed++
		} else {
			b.checksFailed++
		}
	case "data_sent":
		b.dataSent += uint64(max(p.Value, 0))
	case "data_received":
		b.dataRecv += uint64(max(p.Value, 0))
	}
}

// MaxVUs is the highest VU count seen.
func (a *Aggregator) MaxVUs() uint32 { return a.maxVUs }

// Flush returns closed buckets in order; with all=true every bucket is
// closed (end of run). Seconds without points are emitted as zero samples so
// charts have a continuous time axis.
func (a *Aggregator) Flush(all bool) []domain.MetricSample {
	if !a.started {
		return nil
	}
	upTo := a.newest - a.Lag // emit buckets <= upTo
	if all {
		upTo = a.newest
	}
	var out []domain.MetricSample
	for sec := a.flushed; sec <= upTo; sec++ {
		b := a.buckets[sec]
		delete(a.buckets, sec)
		s := sample(sec, b)
		// k6 samples the VU gauge about once per second, so a sample can
		// fall on either side of a bucket boundary: carry the last value.
		if b != nil && b.hasVUs {
			a.lastVUs = s.VUs
		} else {
			s.VUs = a.lastVUs
		}
		out = append(out, s)
	}
	if upTo >= a.flushed {
		a.flushed = upTo + 1
	}
	return out
}

func sample(sec int, b *bucket) domain.MetricSample {
	s := domain.MetricSample{T: uint32(sec)} //nolint:gosec // non-negative, bounded by run length
	if b == nil {
		return s
	}
	s.VUs, s.Requests, s.Failed = b.vus, b.requests, b.failed
	s.RPS = float64(b.requests)
	s.ChecksPassed, s.ChecksFailed = b.checksPassed, b.checksFailed
	s.DataSent, s.DataReceived = b.dataSent, b.dataRecv
	if b.failedPoints > 0 {
		s.ErrorRate = float64(b.failed) / float64(b.failedPoints)
	}
	if n := len(b.durations); n > 0 {
		sum := 0.0
		for _, d := range b.durations {
			sum += d
		}
		s.AvgMs = round3(sum / float64(n))
		s.P95Ms = round3(Percentile(b.durations, 95))
	}
	if len(b.statusCodes) > 0 {
		s.StatusCodes = b.statusCodes
	}
	return s
}

// Percentile returns the p-th percentile (nearest-rank with linear
// interpolation, as k6 computes trends). It sorts values in place.
func Percentile(values []float64, p float64) float64 {
	if len(values) == 0 {
		return 0
	}
	slices.Sort(values)
	if len(values) == 1 {
		return values[0]
	}
	rank := p / 100 * float64(len(values)-1)
	lo := int(math.Floor(rank))
	hi := min(lo+1, len(values)-1)
	frac := rank - float64(lo)
	return values[lo] + (values[hi]-values[lo])*frac
}

func round3(f float64) float64 { return math.Round(f*1000) / 1000 }
