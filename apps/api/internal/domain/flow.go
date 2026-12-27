package domain

import (
	"cmp"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Limits of one flow.
const (
	MaxFlowNodes        = 50
	MaxFlowEdges        = 200
	MaxFlowMappings     = 50 // per line
	MaxFlowRetries      = 10
	MaxFlowDelayMs      = 300_000
	maxFlowCoordinate   = 1_000_000
	defaultRetryDelayMs = 1000
	// flowOrderBand is how far apart (in canvas units) two boxes must be
	// vertically before the upper one counts as being above, not beside.
	flowOrderBand = 80
)

// FlowOnFailure is what a flow does when a step fails.
type FlowOnFailure string

// What to do when a step fails.
const (
	FlowStop     FlowOnFailure = "stop"     // skip every later step (default)
	FlowContinue FlowOnFailure = "continue" // run the later steps anyway
)

// FlowNode is one box on the canvas: a saved request and how to run it.
type FlowNode struct {
	ID        string  `json:"id"`
	RequestID uint64  `json:"requestId"`
	X         float64 `json:"x"`
	Y         float64 `json:"y"`
	// Disabled boxes are left out of runs. Boxes connected through one keep their order.
	Disabled     bool          `json:"disabled"`
	OnFailure    FlowOnFailure `json:"onFailure"`
	DelayMs      int           `json:"delayMs"`      // wait before the first attempt
	Retries      int           `json:"retries"`      // extra attempts while the step fails
	RetryDelayMs int           `json:"retryDelayMs"` // wait between attempts
}

// Where a mapping reads its value in the source step's response.
const (
	FlowFromBody   = "body"   // Path is a JSONPath into the JSON body
	FlowFromHeader = "header" // Path is a response header name
	FlowFromCookie = "cookie" // Path is the name of a cookie set by the response
	FlowFromStatus = "status" // the status code; Path is empty
)

// Where a mapping puts its value in the target step's request.
const (
	FlowToQuery    = "query"
	FlowToHeader   = "header"
	FlowToBody     = "body"     // Name is a field name or a JSONPath into a JSON body
	FlowToVariable = "variable" // usable as {{name}} anywhere in the target and later steps
)

// FlowMapping passes one value from a line's source to its target.
type FlowMapping struct {
	From string `json:"from"`
	Path string `json:"path"`
	To   string `json:"to"`
	Name string `json:"name"`
	// Unverified marks a value that an AI chose without having seen a response.
	// It changes nothing about a run; the app asks the person to check it.
	Unverified bool `json:"unverified,omitempty"`
}

// FlowEdge is a line: target runs after source, optionally receiving values from it.
type FlowEdge struct {
	ID       string        `json:"id"`
	Source   string        `json:"source"`
	Target   string        `json:"target"`
	Mappings []FlowMapping `json:"mappings"`
}

// FlowGraph is the canvas: boxes and lines. It is stored in flows.definition.
type FlowGraph struct {
	Nodes []FlowNode `json:"nodes"`
	Edges []FlowEdge `json:"edges"`
}

// FlowSpec is the editable definition of a flow.
type FlowSpec struct {
	Name string `json:"name"`
	FlowGraph
}

// FlowLastRun is a flow's newest run, shown in the list of flows.
type FlowLastRun struct {
	ID         string     `json:"id"`
	Status     RunStatus  `json:"status"`
	QueuedAt   time.Time  `json:"queuedAt"`
	StartedAt  *time.Time `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt"`
}

// Flow is a stored automation flow.
type Flow struct {
	ID uint64 `json:"id"`
	FlowSpec
	LastRun *FlowLastRun `json:"lastRun"`
	Timestamps
}

// StartFlowInput starts a flow run.
type StartFlowInput struct {
	EnvironmentID *uint64 `json:"environmentId"`
}

var flowIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// Normalize applies defaults so stored flows are canonical. Call before Validate.
func (f *FlowSpec) Normalize() {
	f.Name = strings.TrimSpace(f.Name)
	if f.Nodes == nil {
		f.Nodes = []FlowNode{}
	}
	if f.Edges == nil {
		f.Edges = []FlowEdge{}
	}
	for i := range f.Nodes {
		n := &f.Nodes[i]
		if n.OnFailure == "" {
			n.OnFailure = FlowStop
		}
		if n.RetryDelayMs == 0 {
			n.RetryDelayMs = defaultRetryDelayMs
		}
	}
	for i := range f.Edges {
		e := &f.Edges[i]
		if e.Mappings == nil {
			e.Mappings = []FlowMapping{}
		}
		for j := range e.Mappings {
			m := &e.Mappings[j]
			m.Path, m.Name = strings.TrimSpace(m.Path), strings.TrimSpace(m.Name)
			if m.From == FlowFromStatus {
				m.Path = ""
			}
		}
	}
}

// Validate checks a normalized flow: every line connects two boxes, nothing
// loops, and no value is set twice on the same box.
func (f *FlowSpec) Validate() error {
	var v Validator
	ValidateName(&v, "name", f.Name)
	if len(f.Nodes) > MaxFlowNodes {
		v.Addf("nodes", "must have at most %d boxes", MaxFlowNodes)
	}
	if len(f.Edges) > MaxFlowEdges {
		v.Addf("edges", "must have at most %d lines", MaxFlowEdges)
	}
	if !v.Valid() {
		return v.Err()
	}
	nodes := make(map[string]bool, len(f.Nodes))
	for i, n := range f.Nodes {
		p := fmt.Sprintf("nodes[%d]", i)
		if v.Check(flowIDRe.MatchString(n.ID), p+".id", "must be 1 to 64 letters, digits, - or _") {
			v.Check(!nodes[n.ID], p+".id", "is used by another box")
		}
		nodes[n.ID] = true
		v.Check(n.RequestID > 0, p+".requestId", "is required")
		v.Check(validCoordinate(n.X) && validCoordinate(n.Y), p, "position is out of range")
		v.Check(n.OnFailure == FlowStop || n.OnFailure == FlowContinue, p+".onFailure", "must be stop or continue")
		v.Check(n.DelayMs >= 0 && n.DelayMs <= MaxFlowDelayMs, p+".delayMs", fmt.Sprintf("must be between 0 and %d", MaxFlowDelayMs))
		v.Check(n.Retries >= 0 && n.Retries <= MaxFlowRetries, p+".retries", fmt.Sprintf("must be between 0 and %d", MaxFlowRetries))
		v.Check(n.RetryDelayMs >= 1 && n.RetryDelayMs <= MaxFlowDelayMs, p+".retryDelayMs", fmt.Sprintf("must be between 1 and %d", MaxFlowDelayMs))
	}
	edgeIDs := make(map[string]bool, len(f.Edges))
	pairs := make(map[[2]string]bool, len(f.Edges))
	set := map[[3]string]bool{} // target box, destination, name
	for i, e := range f.Edges {
		p := fmt.Sprintf("edges[%d]", i)
		if v.Check(flowIDRe.MatchString(e.ID), p+".id", "must be 1 to 64 letters, digits, - or _") {
			v.Check(!edgeIDs[e.ID], p+".id", "is used by another line")
		}
		edgeIDs[e.ID] = true
		v.Check(nodes[e.Source], p+".source", "must be the id of a box in this flow")
		v.Check(nodes[e.Target], p+".target", "must be the id of a box in this flow")
		v.Check(e.Source != e.Target, p, "a box cannot be connected to itself")
		pair := [2]string{e.Source, e.Target}
		v.Check(!pairs[pair], p, "these two boxes are already connected")
		pairs[pair] = true
		if len(e.Mappings) > MaxFlowMappings {
			v.Addf(p+".mappings", "must have at most %d entries", MaxFlowMappings)
			continue
		}
		for j, m := range e.Mappings {
			mp := fmt.Sprintf("%s.mappings[%d]", p, j)
			if !m.Validate(&v, mp) {
				continue
			}
			key := [3]string{e.Target, m.To, m.DestinationKey()}
			v.Check(!set[key], mp+".name", fmt.Sprintf("%s %q of this box already receives a value", m.To, m.Name))
			set[key] = true
		}
	}
	if !v.Valid() {
		return v.Err()
	}
	if _, err := f.Order(); err != nil {
		return err
	}
	return nil
}

func validCoordinate(c float64) bool { return !math.IsNaN(c) && math.Abs(c) <= maxFlowCoordinate }

// DestinationKey identifies what a mapping sets, so "userId" and "$.userId", or
// "X-Id" and "x-id", count as the same destination.
func (m FlowMapping) DestinationKey() string {
	switch m.To {
	case FlowToHeader:
		return strings.ToLower(m.Name)
	case FlowToBody:
		return m.BodyPath()
	}
	return m.Name
}

// BodyPath is the JSONPath a body mapping writes to: a plain name such as
// "userId" or "user.id" is short for "$.userId" or "$.user.id".
func (m FlowMapping) BodyPath() string {
	if strings.HasPrefix(m.Name, "$") {
		return m.Name
	}
	return "$." + m.Name
}

// CheckTarget refuses a body mapping that the request it goes to cannot take.
func (m FlowMapping) CheckTarget(v *Validator, field string, req *RequestSpec) {
	if m.To != FlowToBody {
		return
	}
	switch {
	case req.Protocol == ProtocolGraphQL, req.BodyType == BodyJSON:
		v.Check(ValidJSONPath(m.BodyPath()), field,
			fmt.Sprintf("%q is not a field of a JSON body; use a name such as userId or a JSONPath such as $.items[0].id", m.Name))
	case req.BodyType == BodyFormURLEncoded, req.BodyType == BodyMultipart:
	default:
		v.Addf(field, "%q has no JSON or form body, so the body field %q cannot be set", req.Name, m.Name)
	}
}

// Validate checks a mapping by itself; p is its field name.
func (m FlowMapping) Validate(v *Validator, p string) bool {
	ok := true
	check := func(cond bool, field, msg string) {
		if !v.Check(cond, p+"."+field, msg) {
			ok = false
		}
	}
	switch m.From {
	case FlowFromBody:
		check(ValidJSONPath(m.Path), "path", "must be a JSONPath like $.data[0].id")
	case FlowFromHeader:
		check(headerToken.MatchString(m.Path) && len(m.Path) <= MaxNameLen, "path", "must be a response header name")
	case FlowFromCookie:
		check(m.Path != "" && len(m.Path) <= MaxNameLen && !strings.ContainsAny(m.Path, "=; \r\n\x00"), "path", "must be a cookie name")
	case FlowFromStatus:
	default:
		check(false, "from", "must be body, header, cookie or status")
	}
	switch m.To {
	case FlowToQuery:
		check(m.Name != "" && len(m.Name) <= 1024 && !strings.ContainsAny(m.Name, "\r\n\x00"), "name", "must be a parameter name")
	case FlowToHeader:
		check(headerToken.MatchString(m.Name) && len(m.Name) <= MaxNameLen, "name", "must be a valid header name")
	case FlowToBody:
		// Whether a plain name has to work as a path depends on the body type, which
		// is only known (and checked) when a run starts.
		valid := m.Name != "" && len(m.Name) <= 512 && !strings.ContainsAny(m.Name, "\r\n\x00") && m.Name != "$" &&
			(!strings.HasPrefix(m.Name, "$") || ValidJSONPath(m.Name))
		check(valid, "name", "must be a field name, or a JSONPath like $.items[0].id")
	case FlowToVariable:
		check(IdentifierRe.MatchString(m.Name), "name", "must start with a letter or _ and contain only letters, digits, - and _")
	default:
		check(false, "to", "must be query, header, body or variable")
	}
	return ok
}

// Order returns the indexes of all nodes in the order they run: a box runs
// after every box with a line into it. Among boxes that could run next, the
// upper one goes first, then the left one, so the order follows the drawing
// and never changes between runs. The web app computes the same order for the
// numbers on the boxes (testdata/flow_order.json is tested by both).
func (g FlowGraph) Order() ([]int, error) {
	index := make(map[string]int, len(g.Nodes))
	for i, n := range g.Nodes {
		index[n.ID] = i
	}
	waiting := make([]int, len(g.Nodes)) // unfinished sources per node
	next := make([][]int, len(g.Nodes))
	for _, e := range g.Edges {
		s, okS := index[e.Source]
		t, okT := index[e.Target]
		if okS && okT {
			next[s] = append(next[s], t)
			waiting[t]++
		}
	}
	before := func(a, b int) int {
		na, nb := g.Nodes[a], g.Nodes[b]
		return cmp.Or(
			cmp.Compare(math.Floor(na.Y/flowOrderBand), math.Floor(nb.Y/flowOrderBand)),
			cmp.Compare(na.X, nb.X), cmp.Compare(na.Y, nb.Y), cmp.Compare(a, b))
	}
	var ready []int
	for i, n := range waiting {
		if n == 0 {
			ready = append(ready, i)
		}
	}
	out := make([]int, 0, len(g.Nodes))
	for len(ready) > 0 {
		first := slices.MinFunc(ready, before)
		ready = slices.DeleteFunc(ready, func(i int) bool { return i == first })
		out = append(out, first)
		for _, t := range next[first] {
			if waiting[t]--; waiting[t] == 0 {
				ready = append(ready, t)
			}
		}
	}
	if len(out) < len(g.Nodes) {
		return nil, Invalid("edges", "the lines form a loop, so there is no order to run the boxes in")
	}
	return out, nil
}

// FlowRunInput is a value a step takes from an earlier step.
type FlowRunInput struct {
	FromStep int `json:"fromStep"` // position of the source step
	FlowMapping
}

// FlowRunStep is one step of a flow run, with the request as it was when the
// run started. Secret values are never stored.
type FlowRunStep struct {
	NodeID       string         `json:"nodeId"`
	RequestID    uint64         `json:"requestId"`
	Request      RequestSpec    `json:"request"`
	Auth         *AuthSnapshot  `json:"auth"`
	TargetHost   string         `json:"targetHost"`
	OnFailure    FlowOnFailure  `json:"onFailure"`
	DelayMs      int            `json:"delayMs"`
	Retries      int            `json:"retries"`
	RetryDelayMs int            `json:"retryDelayMs"`
	Inputs       []FlowRunInput `json:"inputs"`
}

// FlowRunSnapshot is stored in run_flows.snapshot. The environment and allowed
// hosts are shared by all steps and live in the run's request snapshot.
type FlowRunSnapshot struct {
	Steps        []FlowRunStep `json:"steps"` // in execution order
	TimeLimitSec int           `json:"timeLimitSec"`
}

// StepStatus is the state of one step of a flow run.
type StepStatus string

// Step statuses.
const (
	StepPending StepStatus = "pending"
	StepRunning StepStatus = "running"
	StepPassed  StepStatus = "passed"
	StepFailed  StepStatus = "failed"
	StepSkipped StepStatus = "skipped"
)

// RunStep is one step of a flow run, without its request and response.
type RunStep struct {
	Seq        uint32     `json:"seq"`
	NodeID     string     `json:"nodeId"`
	Name       string     `json:"name"`
	Method     string     `json:"method"`
	Status     StepStatus `json:"status"`
	HTTPStatus *int       `json:"httpStatus"` // null: nothing was sent; 0: no response was received
	Attempts   uint32     `json:"attempts"`
	DurationMs uint32     `json:"durationMs"` // of the last attempt's request
	Error      string     `json:"error,omitempty"`
}

// StepInput is a value a step received, as shown in results (masked, shortened).
type StepInput struct {
	FromStep int    `json:"fromStep"`
	From     string `json:"from"`
	Path     string `json:"path"`
	To       string `json:"to"`
	Name     string `json:"name"`
	Value    string `json:"value"`
}

// StepDetail is stored in run_steps.detail: what the step's last attempt sent
// and received (secrets masked, bodies size-limited).
type StepDetail struct {
	Request  *DebugRequest   `json:"request"`
	Response *DebugResponse  `json:"response"`
	Checks   []DebugCheck    `json:"checks"`
	Auth     []DebugAuthStep `json:"auth"`
	Inputs   []StepInput     `json:"inputs"`
	Warnings []string        `json:"warnings"`
}

// NewStepDetail returns an empty detail whose lists encode as [].
func NewStepDetail() StepDetail {
	return StepDetail{Checks: []DebugCheck{}, Auth: []DebugAuthStep{}, Inputs: []StepInput{}, Warnings: []string{}}
}

// RunStepDetail is one step with its request and response.
type RunStepDetail struct {
	RunStep
	StepDetail
}

// FlowRunCounts summarizes a flow run's steps.
type FlowRunCounts struct {
	Total   int `json:"total"`
	Passed  int `json:"passed"`
	Failed  int `json:"failed"`
	Skipped int `json:"skipped"`
}

// Settled returns the step as it should be shown for a run with status run.
func (s RunStep) Settled(run RunStatus) RunStep {
	if s.Status == StepRunning && run.Terminal() {
		// Nobody knows how far it got, so it must not look as if nothing was sent.
		noResponse := 0
		s.HTTPStatus = &noResponse
		s.Error = "the run ended before this step finished; its request may have been sent"
	}
	s.Status = SettledStep(s.Status, run)
	return s
}

// SettledStep returns the status to show for a step of a run with status run:
// a run that ended early (aborted, worker lost) leaves steps behind that never
// ran or never finished.
func SettledStep(step StepStatus, run RunStatus) StepStatus {
	if run.Terminal() {
		switch step {
		case StepPending:
			return StepSkipped
		case StepRunning:
			return StepFailed
		}
	}
	return step
}
