package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

// The tools for automation tests. In the app a test is a drawing of boxes and
// lines; an AI reads and writes it as a list of steps in the order they run. The
// boxes and lines are made from that list here.

// Where new boxes go, as in the web app (flowGraph.ts).
const (
	boxStepX  = 320
	boxStepY  = 140
	boxPerRow = 4
)

type stepInput struct {
	FromStep string `json:"fromStep" jsonschema:"the id of an earlier step"`
	From     string `json:"from" jsonschema:"where the value is in the response of that step: body, header, cookie or status"`
	Path     string `json:"path,omitempty" jsonschema:"for body a JSONPath such as $.data[0].id; for header and cookie the name; for status nothing"`
	To       string `json:"to" jsonschema:"what it sets in the request of this step: query, header, body or variable. A variable is used as {{name}} anywhere in this step and in later ones, for example in the URL or as Bearer {{token}}"`
	Name     string `json:"name" jsonschema:"the name of the parameter, header, body field (or a JSONPath into the JSON body) or variable"`
	Seen     bool   `json:"seen,omitempty" jsonschema:"true only if the person showed you a response that has this value. Otherwise leave it out: the app then asks the person to check it"`
}

type testStep struct {
	ID           string       `json:"id" jsonschema:"short and unique in this test, such as login"`
	RequestID    uint64       `json:"requestId" jsonschema:"the saved request this step sends (REST or GraphQL)"`
	Inputs       *[]stepInput `json:"inputs,omitempty" jsonschema:"values taken from earlier responses; replaces all inputs of the step"`
	Enabled      *bool        `json:"enabled,omitempty" jsonschema:"false leaves the step out of runs; default true"`
	OnFailure    *string      `json:"onFailure,omitempty" jsonschema:"stop (default) or continue"`
	DelayMs      *int         `json:"delayMs,omitempty" jsonschema:"wait before the step"`
	Retries      *int         `json:"retries,omitempty" jsonschema:"extra attempts while the step fails, 0 to 10"`
	RetryDelayMs *int         `json:"retryDelayMs,omitempty"`
}

// --- reading ------------------------------------------------------------

type testStepView struct {
	testStep
	Name   string `json:"name"`
	Method string `json:"method,omitempty"`
	URL    string `json:"url,omitempty"`
}

type testView struct {
	ID    uint64         `json:"id"`
	Name  string         `json:"name"`
	Steps []testStepView `json:"steps"` // in the order they run
}

const deletedRequest = "a request that was deleted"

func viewTest(f domain.Flow, requests map[uint64]domain.Request) testView {
	out := testView{ID: f.ID, Name: hideText(f.Name), Steps: []testStepView{}}
	order, err := f.Order()
	if err != nil { // stored tests have no loops; show the boxes as they are
		for i := range f.Nodes {
			order = append(order, i)
		}
	}
	for _, i := range order {
		n := f.Nodes[i]
		step := testStepView{testStep: testStep{ID: n.ID, RequestID: n.RequestID}, Name: deletedRequest}
		if r, ok := requests[n.RequestID]; ok {
			step.Name, step.Method, step.URL = hideText(r.Name), r.Method, fullURL(r)
		}
		inputs := []stepInput{}
		for _, e := range f.Edges {
			if e.Target != n.ID {
				continue
			}
			for _, m := range e.Mappings {
				inputs = append(inputs, stepInput{FromStep: e.Source, From: m.From, Path: hideText(m.Path), To: m.To, Name: hideText(m.Name), Seen: !m.Unverified})
			}
		}
		if len(inputs) > 0 {
			step.Inputs = &inputs
		}
		step.Enabled = disabled(!n.Disabled)
		if n.OnFailure != domain.FlowStop {
			v := string(n.OnFailure)
			step.OnFailure = &v
		}
		if n.DelayMs > 0 {
			step.DelayMs = &n.DelayMs
		}
		if n.Retries > 0 {
			step.Retries, step.RetryDelayMs = &n.Retries, &n.RetryDelayMs
		}
		out.Steps = append(out.Steps, step)
	}
	return out
}

func (s *server) requestsByID(ctx context.Context, a domain.Actor) (map[uint64]domain.Request, error) {
	all, err := s.backend.ListRequests(ctx, a)
	if err != nil {
		return nil, err
	}
	out := make(map[uint64]domain.Request, len(all))
	for _, r := range all {
		out[r.ID] = r
	}
	return out, nil
}

func (s *server) listTests(ctx context.Context, _ workspaceArg) (any, error) {
	c := callFrom(ctx)
	a, err := c.workspace()
	if err != nil {
		return nil, err
	}
	flows, err := s.backend.ListFlows(ctx, a)
	if err != nil {
		return nil, err
	}
	type testRow struct {
		ID    uint64 `json:"id"`
		Name  string `json:"name"`
		Steps int    `json:"steps"`
	}
	out := make([]testRow, len(flows))
	for i, f := range flows {
		out[i] = testRow{ID: f.ID, Name: hideText(f.Name), Steps: len(f.Nodes)}
	}
	c.done(nil, "Listed %s", plural(len(out), "automation test"))
	return map[string]any{"automationTests": out}, nil
}

type getTestInput struct {
	workspaceArg
	ID uint64 `json:"id"`
}

func (s *server) getTest(ctx context.Context, in getTestInput) (any, error) {
	c := callFrom(ctx)
	c.attempt = fmt.Sprintf("read automation test %d", in.ID)
	a, err := c.workspace()
	if err != nil {
		return nil, err
	}
	f, err := s.backend.GetFlow(ctx, a, in.ID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, domain.NotFound("automation test")
	}
	if err != nil {
		return nil, err
	}
	requests, err := s.requestsByID(ctx, a)
	if err != nil {
		return nil, err
	}
	c.done([]domain.MCPItem{testItem(f, domain.MCPItemRead)}, "Read the automation test %s", quoteName(f.Name))
	return viewTest(f, requests), nil
}

// --- writing ------------------------------------------------------------

type createTestInput struct {
	workspaceArg
	Name  string     `json:"name" jsonschema:"what the test shows, such as Create and cancel an order"`
	Steps []testStep `json:"steps" jsonschema:"1 to 50 steps in the order they run"`
}

func (s *server) createTest(ctx context.Context, in createTestInput) (any, error) {
	c := callFrom(ctx)
	c.attempt = "create the automation test " + quoteName(in.Name)
	a, err := c.workspace()
	if err != nil {
		return nil, err
	}
	requests, err := s.requestsByID(ctx, a)
	if err != nil {
		return nil, err
	}
	graph, err := buildGraph(in.Steps, domain.FlowGraph{}, requests)
	if err != nil {
		return nil, err
	}
	f, err := s.backend.AddFlow(ctx, a, domain.FlowSpec{Name: in.Name, FlowGraph: graph})
	if err != nil {
		return nil, aboutSteps(err)
	}
	it := testItem(f, domain.MCPItemCreated)
	it.Changes = []domain.MCPChange{{Field: "steps", After: cut(stepsText(viewTest(f, requests)), maxLoggedText)}}
	c.done([]domain.MCPItem{it}, "Created the automation test %s with %s", quoteName(f.Name), plural(len(f.Nodes), "step"))
	return savedTest(c, f, requests), nil
}

type updateTestInput struct {
	workspaceArg
	ID    uint64      `json:"id"`
	Name  *string     `json:"name,omitempty"`
	Steps *[]testStep `json:"steps,omitempty" jsonschema:"all steps in the order they run; a step that is not in the list is removed. A step that keeps its id keeps the settings and inputs you leave out"`
}

func (s *server) updateTest(ctx context.Context, in updateTestInput) (any, error) {
	c := callFrom(ctx)
	c.attempt = fmt.Sprintf("change automation test %d", in.ID)
	a, err := c.workspace()
	if err != nil {
		return nil, err
	}
	requests, err := s.requestsByID(ctx, a)
	if err != nil {
		return nil, err
	}
	before, f, err := s.backend.EditFlow(ctx, a, in.ID, func(spec *domain.FlowSpec) error {
		c.attempt = "change the automation test " + quoteName(spec.Name)
		if in.Name != nil {
			spec.Name = *in.Name
		}
		if in.Steps == nil {
			return nil
		}
		graph, err := buildGraph(*in.Steps, spec.FlowGraph, requests)
		spec.FlowGraph = graph
		return err
	})
	if err != nil {
		return nil, aboutSteps(err)
	}
	it := testItem(f, domain.MCPItemUpdated)
	if before.Name != f.Name {
		it.Changes = append(it.Changes, domain.MCPChange{Field: "name", Before: hideText(before.Name), After: hideText(f.Name)})
	}
	if was, is := stepsText(viewTest(before, requests)), stepsText(viewTest(f, requests)); was != is {
		it.Changes = append(it.Changes, domain.MCPChange{Field: "steps", Before: cut(was, maxLoggedText), After: cut(is, maxLoggedText)})
	}
	if c.unchanged = len(it.Changes) == 0; c.unchanged {
		c.done([]domain.MCPItem{it}, "Saved the automation test %s as it was", quoteName(f.Name))
	} else {
		c.done([]domain.MCPItem{it}, "Changed the automation test %s: %s", quoteName(before.Name), fieldNames(it.Changes))
	}
	return savedTest(c, f, requests), nil
}

func testItem(f domain.Flow, outcome domain.MCPItemOutcome) domain.MCPItem {
	return domain.MCPItem{Type: "flow", ID: f.ID, Name: hideText(f.Name), Outcome: outcome}
}

type savedTestResult struct {
	Saved    testView `json:"saved"`
	Warnings []string `json:"warnings,omitempty"`
}

// savedTest is the answer to a change. Values nobody has seen in a response are
// named, because a wrong path only shows when the person runs the test.
func savedTest(c *call, f domain.Flow, requests map[uint64]domain.Request) savedTestResult {
	out := savedTestResult{Saved: viewTest(f, requests)}
	var guesses []string
	for _, st := range out.Saved.Steps {
		if st.Inputs == nil {
			continue
		}
		for _, in := range *st.Inputs {
			if !in.Seen {
				guesses = append(guesses, fmt.Sprintf("%s in step %q", in.source(), st.Name))
			}
		}
	}
	if len(guesses) > 0 {
		out.Warnings = append(out.Warnings, "These values were chosen without seeing a response, so check them on the first run: "+strings.Join(guesses, ", ")+".")
	}
	for _, w := range out.Warnings {
		c.detail.Warnings = append(c.detail.Warnings, cut(hideMessage(w), maxLoggedText))
	}
	return out
}

func (in stepInput) source() string { return strings.TrimSpace(in.From + " " + in.Path) }

// stepsText describes the steps for the activity log.
func stepsText(t testView) string {
	var b strings.Builder
	name := map[string]string{}
	for i, s := range t.Steps {
		name[s.ID] = fmt.Sprintf("step %d", i+1)
		fmt.Fprintf(&b, "%d. %s", i+1, s.Name)
		if s.URL != "" {
			fmt.Fprintf(&b, " (%s %s)", s.Method, s.URL)
		}
		b.WriteString(offMark(s.Enabled))
		if s.OnFailure != nil {
			b.WriteString(", goes on after a failure")
		}
		if s.DelayMs != nil {
			fmt.Fprintf(&b, ", waits %d ms", *s.DelayMs)
		}
		if s.Retries != nil {
			fmt.Fprintf(&b, ", up to %s every %d ms", retries(*s.Retries), *s.RetryDelayMs)
		}
		b.WriteByte('\n')
		if s.Inputs == nil {
			continue
		}
		for _, in := range *s.Inputs {
			fmt.Fprintf(&b, "   %s %s = %s of %s", in.To, in.Name, in.source(), name[in.FromStep])
			if !in.Seen {
				b.WriteString(" (not checked)")
			}
			b.WriteByte('\n')
		}
	}
	return strings.TrimSpace(b.String())
}

func retries(n int) string {
	if n == 1 {
		return "1 retry"
	}
	return fmt.Sprintf("%d retries", n)
}

// --- steps to boxes and lines -------------------------------------------

// buildGraph turns steps into boxes and lines whose order is the order of the
// list. Boxes and lines of old stay where they are when they still fit.
func buildGraph(steps []testStep, old domain.FlowGraph, requests map[uint64]domain.Request) (domain.FlowGraph, error) {
	var v domain.Validator
	if len(steps) < 1 || len(steps) > domain.MaxFlowNodes {
		return domain.FlowGraph{}, domain.Invalid("steps", "must have 1 to %d entries", domain.MaxFlowNodes)
	}
	at := make(map[string]int, len(steps)) // step id → position
	for i, st := range steps {
		if _, twice := at[st.ID]; twice {
			v.Addf(fmt.Sprintf("steps[%d].id", i), "is used by another step")
		}
		at[st.ID] = i
	}
	oldNodes := make(map[string]domain.FlowNode, len(old.Nodes))
	bottom := 0.0
	for i, n := range old.Nodes {
		oldNodes[n.ID] = n
		if i == 0 || n.Y > bottom {
			bottom = n.Y
		}
	}
	if len(old.Nodes) > 0 {
		bottom += boxStepY
	}

	out := domain.FlowGraph{Nodes: make([]domain.FlowNode, len(steps)), Edges: []domain.FlowEdge{}}
	lines := lineSet{graph: &out, old: old.Edges, at: map[[2]string]int{}}
	fresh := 0
	taken := map[[3]string]bool{} // what the inputs of each step set
	for i, st := range steps {
		field := fmt.Sprintf("steps[%d]", i)
		n, kept := oldNodes[st.ID]
		if !kept {
			n = domain.FlowNode{ID: st.ID, OnFailure: domain.FlowStop, X: float64(fresh % boxPerRow * boxStepX), Y: bottom + float64(fresh/boxPerRow*boxStepY)}
			fresh++
		}
		n.RequestID = st.RequestID
		st.applyTo(&n)
		out.Nodes[i] = n
		request, known := requests[st.RequestID]
		if known {
			v.Check(request.Protocol != domain.ProtocolWebSocket, field+".requestId", fmt.Sprintf("%q is a WebSocket request; automation tests can send REST and GraphQL requests", hideText(request.Name)))
		}

		inputs := keptInputs(st.ID, old, at)
		if st.Inputs != nil {
			inputs = *st.Inputs
		}
		for j, in := range inputs {
			inField := fmt.Sprintf("%s.inputs[%d]", field, j)
			source, ok := at[in.FromStep]
			if !v.Check(ok && source < i, inField+".fromStep", "must be the id of an earlier step") {
				continue
			}
			m := domain.FlowMapping{From: in.From, Path: strings.TrimSpace(in.Path), To: in.To, Name: strings.TrimSpace(in.Name)}
			if !m.Validate(&v, inField) {
				continue
			}
			destination := [3]string{st.ID, m.To, m.DestinationKey()}
			v.Check(!taken[destination], inField+".name", fmt.Sprintf("another input of this step sets %s %q already", m.To, m.Name))
			taken[destination] = true
			m.Unverified = !in.Seen && in.From != domain.FlowFromStatus && !wasVerified(old, in.FromStep, st.ID, m)
			if known {
				m.CheckTarget(&v, inField+".name", &request.RequestSpec)
			}
			lines.add(in.FromStep, st.ID, m)
		}
	}
	if err := v.Err(); err != nil {
		return domain.FlowGraph{}, err
	}

	// Lines that only set the order stay when they still point forward.
	for _, e := range old.Edges {
		source, okS := at[e.Source]
		target, okT := at[e.Target]
		if okS && okT && source < target {
			lines.add(e.Source, e.Target)
		}
	}
	// If that is not enough for the order of the list, each step is connected to
	// the next one. A new test always is: it is easier to read.
	if order, err := out.Order(); len(old.Nodes) == 0 || err != nil || !slices.IsSorted(order) {
		for i := 1; i < len(steps); i++ {
			lines.add(steps[i-1].ID, steps[i].ID)
		}
	}
	return out, nil
}

// aboutSteps names the steps in an error about boxes: they have the same order.
func aboutSteps(err error) error {
	var invalid *domain.ValidationError
	if !errors.As(err, &invalid) {
		return err
	}
	out := &domain.ValidationError{Fields: slices.Clone(invalid.Fields)}
	for i, f := range out.Fields {
		if rest, ok := strings.CutPrefix(f.Field, "nodes"); ok {
			out.Fields[i].Field = "steps" + rest
		}
	}
	return out
}

// applyTo sets what the step says about its box; the rest stays as it is.
func (st testStep) applyTo(n *domain.FlowNode) {
	if st.Enabled != nil {
		n.Disabled = !*st.Enabled
	}
	if st.OnFailure != nil {
		n.OnFailure = domain.FlowOnFailure(*st.OnFailure)
	}
	if st.DelayMs != nil {
		n.DelayMs = *st.DelayMs
	}
	if st.Retries != nil {
		n.Retries = *st.Retries
	}
	if st.RetryDelayMs != nil {
		n.RetryDelayMs = *st.RetryDelayMs
	}
}

// keptInputs are the inputs a step has now, without those of removed steps.
func keptInputs(step string, old domain.FlowGraph, at map[string]int) []stepInput {
	var out []stepInput
	for _, e := range old.Edges {
		if _, stays := at[e.Source]; e.Target != step || !stays {
			continue
		}
		for _, m := range e.Mappings {
			out = append(out, stepInput{FromStep: e.Source, From: m.From, Path: m.Path, To: m.To, Name: m.Name, Seen: !m.Unverified})
		}
	}
	return out
}

// wasVerified reports whether the same value was passed before and is known to be right.
func wasVerified(old domain.FlowGraph, source, target string, m domain.FlowMapping) bool {
	m.Unverified = false
	return slices.ContainsFunc(old.Edges, func(e domain.FlowEdge) bool {
		return e.Source == source && e.Target == target && slices.Contains(e.Mappings, m)
	})
}

// lineSet adds lines to a graph, at most one between two boxes.
type lineSet struct {
	graph *domain.FlowGraph
	old   []domain.FlowEdge // their ids are used again
	at    map[[2]string]int
}

func (l *lineSet) add(source, target string, values ...domain.FlowMapping) {
	pair := [2]string{source, target}
	i, ok := l.at[pair]
	if !ok {
		i = len(l.graph.Edges)
		l.at[pair] = i
		l.graph.Edges = append(l.graph.Edges, domain.FlowEdge{ID: l.id(pair), Source: source, Target: target, Mappings: []domain.FlowMapping{}})
	}
	l.graph.Edges[i].Mappings = append(l.graph.Edges[i].Mappings, values...)
}

func (l *lineSet) id(pair [2]string) string {
	taken := func(id string) bool {
		same := func(e domain.FlowEdge) bool { return e.ID == id }
		return slices.ContainsFunc(l.old, same) || slices.ContainsFunc(l.graph.Edges, same)
	}
	for _, e := range l.old {
		if e.Source == pair[0] && e.Target == pair[1] {
			return e.ID
		}
	}
	for n := len(l.graph.Edges) + 1; ; n++ {
		if id := fmt.Sprintf("line%d", n); !taken(id) {
			return id
		}
	}
}
