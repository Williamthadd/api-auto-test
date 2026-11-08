package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestTopLevelFields(t *testing.T) {
	tests := []struct {
		query  string
		op     string
		fields []string
	}{
		{"{ hello }", "query", []string{"hello"}},
		{"query Q($n: Int) { items(first: $n) { id name } hello }", "query", []string{"items", "hello"}},
		{"mutation M($name: String!) {\n  createItem(name: $name) { id }\n}", "mutation", []string{"createItem"}},
		{"query { hello(x: \"a b\") }", "query", []string{"hello"}},
	}
	for _, tt := range tests {
		op, fields, ok := topLevel(tt.query)
		if !ok || op != tt.op || !reflect.DeepEqual(fields, tt.fields) {
			t.Errorf("topLevel(%q) = %q %v %v, want %q %v", tt.query, op, fields, ok, tt.op, tt.fields)
		}
	}
	if _, _, ok := topLevel("{ hello"); ok {
		t.Error("an unclosed selection set must not be accepted")
	}
}

func TestGraphQLEndpoint(t *testing.T) {
	srv := newTestServer(t)
	jsonHeader := map[string]string{"Content-Type": "application/json"}

	tests := []struct {
		name, method, path, body string
		hdr                      map[string]string
		status                   int
		contains                 string
	}{
		{"query", "POST", "/graphql", `{"query":"{ hello }"}`, jsonHeader, 200, `{"data":{"hello":"world"}}`},
		{"GET query", "GET", "/graphql?query=%7B%20hello%20%7D", "", nil, 200, `"hello":"world"`},
		{"mutation with variables", "POST", "/graphql", `{"query":"mutation M($name: String!) { createItem(name: $name) { id name } }","variables":{"name":"n1"}}`, jsonHeader, 200, `"name":"n1"`},
		{"protected field without a token", "POST", "/graphql", `{"query":"{ secret }"}`, jsonHeader, 200, `"message":"unauthorized"`},
		{"protected field with the bearer token", "POST", "/graphql", `{"query":"{ secret }"}`, map[string]string{"Content-Type": "application/json", "Authorization": "Bearer testbed-token"}, 200, `"secret":"classified"`},
		{"resolver error is in the body, not the status", "POST", "/graphql", `{"query":"{ boom }"}`, jsonHeader, 200, `"errors"`},
		{"unknown field is an HTTP error", "POST", "/graphql", `{"query":"{ nope }"}`, jsonHeader, 400, `Cannot query field`},
		{"not JSON", "POST", "/graphql", `hello`, jsonHeader, 400, `must be JSON`},
		{"variables must be an object", "POST", "/graphql", `{"query":"{ hello }","variables":[1]}`, jsonHeader, 400, `variables must be a JSON object`},
		{"subscriptions are not served over HTTP", "POST", "/graphql", `{"query":"subscription { hello }"}`, jsonHeader, 400, `does not serve`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, body := call(t, srv, tt.method, tt.path, tt.body, tt.hdr)
			if res.StatusCode != tt.status || !strings.Contains(body, tt.contains) {
				t.Errorf("= %d %s, want %d containing %q", res.StatusCode, body, tt.status, tt.contains)
			}
		})
	}
}
