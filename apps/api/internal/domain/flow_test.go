package domain

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

// The web app runs the same cases, so the numbers on the boxes are the order
// the engine uses.
func TestFlowOrder(t *testing.T) {
	raw, err := os.ReadFile("testdata/flow_order.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name  string
		Nodes []FlowNode
		Edges [][2]string
		Order []string
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			g := FlowGraph{Nodes: tc.Nodes}
			for _, e := range tc.Edges {
				g.Edges = append(g.Edges, FlowEdge{Source: e[0], Target: e[1]})
			}
			order, err := g.Order()
			if tc.Order == nil {
				if err == nil {
					t.Fatalf("order = %v, want an error", order)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := make([]string, len(order))
			for i, n := range order {
				got[i] = g.Nodes[n].ID
			}
			if !slices.Equal(got, tc.Order) {
				t.Errorf("order = %v, want %v", got, tc.Order)
			}
		})
	}
}

func TestFlowNormalizeDefaults(t *testing.T) {
	f := FlowSpec{Name: "  Checkout  ", FlowGraph: FlowGraph{
		Nodes: []FlowNode{{ID: "a", RequestID: 1}, {ID: "b", RequestID: 1}},
		Edges: []FlowEdge{{ID: "e", Source: "a", Target: "b", Mappings: []FlowMapping{{From: "status", Path: "ignored", To: "query", Name: " code "}}}},
	}}
	f.Normalize()
	if err := f.Validate(); err != nil {
		t.Fatal(err)
	}
	if f.Name != "Checkout" || f.Nodes[0].OnFailure != FlowStop || f.Nodes[0].RetryDelayMs != 1000 {
		t.Errorf("defaults not applied: %+v", f)
	}
	if m := f.Edges[0].Mappings[0]; m.Path != "" || m.Name != "code" {
		t.Errorf("mapping = %+v", m)
	}
	var empty FlowSpec
	empty.Normalize()
	b, err := json.Marshal(empty)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `{"name":"","nodes":[],"edges":[]}` {
		t.Errorf("empty flow encodes as %s", b)
	}
}

func TestFlowValidate(t *testing.T) {
	node := func(id string) FlowNode {
		return FlowNode{ID: id, RequestID: 1, OnFailure: FlowStop, RetryDelayMs: 1000}
	}
	edge := func(id, s, t string, m ...FlowMapping) FlowEdge {
		return FlowEdge{ID: id, Source: s, Target: t, Mappings: m}
	}
	mapping := func(from, path, to, name string) FlowMapping {
		return FlowMapping{From: from, Path: path, To: to, Name: name}
	}
	abc := []FlowNode{node("a"), node("b"), node("c")}
	many := make([]FlowNode, MaxFlowNodes+1)
	for i := range many {
		many[i] = node(fmt.Sprintf("n%d", i))
	}
	bad := node("a")
	bad.OnFailure, bad.Retries, bad.DelayMs, bad.RequestID, bad.X = "retry", 11, -1, 0, 2e6
	tests := []struct {
		name  string
		nodes []FlowNode
		edges []FlowEdge
		want  []string // invalid fields; nil = valid
	}{
		{"no boxes yet", nil, nil, nil},
		{"every source and destination", abc, []FlowEdge{edge("1", "a", "b",
			mapping("body", "$.data[0].id", "query", "caseId"), mapping("header", "X-Trace", "header", "X-Parent"),
			mapping("cookie", "session", "variable", "session_id"), mapping("status", "", "body", "$.last.status"),
			mapping("body", "$", "body", "previous"))}, nil},
		{"the same value into two boxes", abc, []FlowEdge{
			edge("1", "a", "b", mapping("body", "$.id", "query", "id")), edge("2", "a", "c", mapping("body", "$.id", "query", "id"))}, nil},
		{"too many boxes", many, nil, []string{"nodes"}},
		{"bad box settings", []FlowNode{bad}, nil, []string{"nodes[0].requestId", "nodes[0]", "nodes[0].onFailure", "nodes[0].delayMs", "nodes[0].retries"}},
		{"duplicate box id", []FlowNode{node("a"), node("a")}, nil, []string{"nodes[1].id"}},
		{"unsafe box id", []FlowNode{node("a/../b")}, nil, []string{"nodes[0].id"}},
		{"line to nowhere", abc, []FlowEdge{edge("1", "a", "x")}, []string{"edges[0].target"}},
		{"line to itself", abc, []FlowEdge{edge("1", "a", "a")}, []string{"edges[0]"}},
		{"connected twice", abc, []FlowEdge{edge("1", "a", "b"), edge("2", "a", "b")}, []string{"edges[1]"}},
		{"loop", abc, []FlowEdge{edge("1", "a", "b"), edge("2", "b", "c"), edge("3", "c", "a")}, []string{"edges"}},
		{"bad source values", abc, []FlowEdge{edge("1", "a", "b",
			mapping("body", "data.id", "query", "a"), mapping("header", "bad header", "query", "b"),
			mapping("cookie", "", "query", "c"), mapping("form", "x", "query", "d"))},
			[]string{"edges[0].mappings[0].path", "edges[0].mappings[1].path", "edges[0].mappings[2].path", "edges[0].mappings[3].from"}},
		{"bad destinations", abc, []FlowEdge{edge("1", "a", "b",
			mapping("status", "", "query", ""), mapping("status", "", "header", "X-A\r\nX-B"), mapping("status", "", "body", "$"),
			mapping("status", "", "variable", "1st"), mapping("status", "", "url", "x"))},
			[]string{"edges[0].mappings[0].name", "edges[0].mappings[1].name", "edges[0].mappings[2].name", "edges[0].mappings[3].name", "edges[0].mappings[4].to"}},
		{"one destination, two values", abc, []FlowEdge{
			edge("1", "a", "c", mapping("status", "", "body", "user.id"), mapping("status", "", "header", "X-Id")),
			edge("2", "b", "c", mapping("status", "", "body", "$.user.id"), mapping("status", "", "header", "x-id"))},
			[]string{"edges[1].mappings[0].name", "edges[1].mappings[1].name"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := FlowSpec{Name: "f", FlowGraph: FlowGraph{Nodes: tt.nodes, Edges: tt.edges}}
			err := f.Validate()
			if got := fieldsOf(err); !slices.Equal(got, tt.want) {
				t.Errorf("fields = %v, want %v (%v)", got, tt.want, err)
			}
		})
	}
	if err := (&FlowSpec{Name: strings.Repeat("x", 300)}).Validate(); !slices.Equal(fieldsOf(err), []string{"name"}) {
		t.Errorf("long name: %v", err)
	}
}

func TestSettledSaysThatAnInterruptedRequestMayHaveBeenSent(t *testing.T) {
	s := RunStep{Status: StepRunning, Attempts: 1}.Settled(RunAborted)
	if s.Status != StepFailed || s.HTTPStatus == nil || *s.HTTPStatus != 0 || !strings.Contains(s.Error, "may have been sent") {
		t.Errorf("interrupted step = %+v", s)
	}
	if s := (RunStep{Status: StepRunning}).Settled(RunRunning); s.Status != StepRunning || s.Error != "" || s.HTTPStatus != nil {
		t.Errorf("step of an active run = %+v", s)
	}
	if s := (RunStep{Status: StepPending}).Settled(RunAborted); s.Status != StepSkipped || s.HTTPStatus != nil {
		t.Errorf("step that never started = %+v", s)
	}
}

func TestSettledStep(t *testing.T) {
	for _, tc := range []struct {
		step StepStatus
		run  RunStatus
		want StepStatus
	}{
		{StepPending, RunQueued, StepPending},
		{StepRunning, RunRunning, StepRunning},
		{StepPending, RunAborted, StepSkipped},
		{StepRunning, RunError, StepFailed},
		{StepPassed, RunFailed, StepPassed},
	} {
		if got := SettledStep(tc.step, tc.run); got != tc.want {
			t.Errorf("SettledStep(%s, %s) = %s, want %s", tc.step, tc.run, got, tc.want)
		}
	}
}
