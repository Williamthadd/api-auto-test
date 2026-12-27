package mcpserver

import (
	"slices"
	"strings"
	"testing"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

func requestsFor(ids ...uint64) map[uint64]domain.Request {
	out := map[uint64]domain.Request{}
	for _, id := range ids {
		body := "{}"
		out[id] = domain.Request{ID: id, RequestSpec: domain.RequestSpec{Name: "R", Protocol: domain.ProtocolREST, BodyType: domain.BodyJSON, Body: &body}}
	}
	return out
}

func newSteps(ids ...string) []testStep {
	out := make([]testStep, len(ids))
	for i, id := range ids {
		out[i] = testStep{ID: id, RequestID: 1}
	}
	return out
}

// graph builds and checks a graph like the app does when it stores one.
func graph(t *testing.T, steps []testStep, old domain.FlowGraph) domain.FlowGraph {
	t.Helper()
	g, err := buildGraph(steps, old, requestsFor(1))
	if err != nil {
		t.Fatal(err)
	}
	spec := domain.FlowSpec{Name: "T", FlowGraph: g}
	spec.Normalize()
	if err := spec.Validate(); err != nil {
		t.Fatal(err)
	}
	order, err := spec.Order()
	if err != nil || !slices.IsSorted(order) {
		t.Errorf("order = %v, %v", order, err)
	}
	return spec.FlowGraph
}

func lines(g domain.FlowGraph) string {
	var out []string
	for _, e := range g.Edges {
		s := e.ID + ":" + e.Source + ">" + e.Target
		for _, m := range e.Mappings {
			s += " " + m.Name
		}
		out = append(out, s)
	}
	return strings.Join(out, ", ")
}

func TestBuildGraph(t *testing.T) {
	value := func(from, name string) stepInput {
		return stepInput{FromStep: from, From: "body", Path: "$.x", To: "variable", Name: name}
	}
	steps := newSteps("a", "b", "c", "d", "e")
	steps[2].Inputs = &[]stepInput{value("a", "one"), value("b", "two"), value("a", "three")}
	first := graph(t, steps, domain.FlowGraph{})
	if got := lines(first); got != "line1:a>c one three, line2:b>c two, line3:a>b, line4:c>d, line5:d>e" {
		t.Errorf("lines = %s", got)
	}
	if n := first.Nodes; n[3].X != 960 || n[3].Y != 0 || n[4].X != 0 || n[4].Y != 140 {
		t.Errorf("boxes = %+v", n)
	}

	// The person moved a box, set it to go on, and checked a value.
	first.Nodes[1].X, first.Nodes[1].Y, first.Nodes[1].OnFailure, first.Nodes[1].DelayMs = 50, 300, domain.FlowContinue, 200
	first.Edges[1].Mappings[0].Unverified = false

	// A step in the middle goes, one is added; the rest keeps place, settings and values.
	off, retries := false, 3
	steps = newSteps("a", "b", "new", "c", "e")
	steps[1].Retries, steps[4].Enabled = &retries, &off
	second := graph(t, steps, first)
	if got := lines(second); got != "line1:a>c one three, line2:b>c two, line3:a>b, line6:b>new, line7:new>c, line8:c>e" {
		t.Errorf("lines after a change = %s", got)
	}
	b := second.Nodes[1]
	if b.X != 50 || b.Y != 300 || b.OnFailure != domain.FlowContinue || b.DelayMs != 200 || b.Retries != 3 {
		t.Errorf("kept box = %+v", b)
	}
	if n := second.Nodes[2]; n.X != 0 || n.Y != 440 {
		t.Errorf("a new box is not below the others: %+v", n)
	}
	if !second.Nodes[4].Disabled || second.Edges[1].Mappings[0].Unverified || !second.Edges[0].Mappings[0].Unverified {
		t.Errorf("after a change = %+v", second)
	}

	// Another order. A value that would have to come from a later step is refused.
	if _, err := buildGraph(newSteps("c", "a", "b"), first, requestsFor(1)); err == nil || !strings.Contains(err.Error(), "steps[0].inputs[0].fromStep: must be the id of an earlier step") {
		t.Errorf("order against the values: %v", err)
	}
	steps = newSteps("c", "b", "a")
	steps[0].Inputs = &[]stepInput{}
	if got := lines(graph(t, steps, first)); got != "line6:c>b, line7:b>a" {
		t.Errorf("lines in another order = %s", got)
	}

	// Lines that a person drew side by side stay like that when the order fits.
	fan := domain.FlowGraph{Nodes: []domain.FlowNode{{ID: "a", RequestID: 1}, {ID: "b", RequestID: 1, X: 320}, {ID: "c", RequestID: 1, X: 640}},
		Edges: []domain.FlowEdge{{ID: "p", Source: "a", Target: "b"}, {ID: "q", Source: "a", Target: "c"}}}
	if got := lines(graph(t, newSteps("a", "b", "c"), fan)); got != "p:a>b, q:a>c" {
		t.Errorf("lines of a person = %s", got)
	}
}

func TestBuildGraphRefuses(t *testing.T) {
	with := func(in ...stepInput) []testStep {
		s := newSteps("a", "b")
		s[1].Inputs = &in
		return s
	}
	header := stepInput{FromStep: "a", From: "header", Path: "X-Id", To: "header", Name: "X-Id"}
	lower := header
	lower.Name = "x-id"
	for name, tc := range map[string]struct {
		steps []testStep
		want  string
	}{
		"no steps":           {nil, "steps: must have 1 to 50 entries"},
		"same id":            {newSteps("a", "a"), "steps[1].id: is used by another step"},
		"unknown source":     {with(stepInput{FromStep: "x", From: "status", To: "query", Name: "q"}), "steps[1].inputs[0].fromStep"},
		"twice the same":     {with(header, lower), "steps[1].inputs[1].name"},
		"not a body field":   {with(stepInput{FromStep: "a", From: "status", To: "body", Name: "a b[c"}), "steps[1].inputs[0].name"},
		"unknown target":     {with(stepInput{FromStep: "a", From: "status", To: "path", Name: "x"}), "steps[1].inputs[0].to"},
		"not a variable":     {with(stepInput{FromStep: "a", From: "status", To: "variable", Name: "{{x}}"}), "steps[1].inputs[0].name"},
		"a path without one": {with(stepInput{FromStep: "a", From: "body", To: "query", Name: "x"}), "steps[1].inputs[0].path"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := buildGraph(tc.steps, domain.FlowGraph{}, requestsFor(1)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestOrigin(t *testing.T) {
	for url, want := range map[string]string{
		"https://a.test/x?y=1":      "https://a.test",
		"https://a.test:8443":       "https://a.test:8443",
		"{{baseUrl}}/orders/{{id}}": "{{baseUrl}}",
		"a.test/x":                  "a.test",
		"https://a.test?u=http://b": "https://a.test",
	} {
		if got := origin(url); got != want {
			t.Errorf("origin(%q) = %q, want %q", url, got, want)
		}
	}
}
