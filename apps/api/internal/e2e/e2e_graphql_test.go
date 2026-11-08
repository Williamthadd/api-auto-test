package e2e

import (
	"net/http"
	"strings"
	"testing"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

// gqlRequest creates a GraphQL request against the testbed's /graphql endpoint.
func (e *env) gqlRequest(f fixture, name, query, variables, method string, auth uint64, checks []map[string]any) uint64 {
	e.t.Helper()
	body := map[string]any{
		"collectionId": f.colID, "name": name, "protocol": "graphql", "method": "POST",
		"url":      "{{baseUrl}}/graphql?marker=" + e.marker,
		"graphql":  map[string]any{"query": query, "variables": variables, "operationName": ""},
		"settings": map[string]any{"graphqlMethod": method},
		"checks":   checks,
	}
	if auth != 0 {
		body["authMode"], body["authProfileId"] = "profile", auth
	} else {
		body["authMode"] = "none"
	}
	var r domain.Request
	e.must(http.StatusCreated, "alice", http.MethodPost, f.ws+"/requests", body, &r)
	return r.ID
}

// checksPassed reports whether the request ran checks and every one passed.
func checksPassed(res domain.DebugResult) bool {
	if len(res.Checks) == 0 {
		return false
	}
	for _, c := range res.Checks {
		if !c.Passed {
			return false
		}
	}
	return true
}

func TestGraphQLOperations(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()
	const hello = "query Hello { hello }"

	t.Run("query over POST with the default checks", func(t *testing.T) {
		id := e.gqlRequest(f, "hello POST", hello, "{}", "POST", 0, nil)
		res := e.send(f, id)
		if res.Error != "" || res.Response == nil || res.Response.Status != 200 || !strings.Contains(res.Response.Body, `"hello":"world"`) {
			t.Fatalf("send = %+v error %q", res.Response, res.Error)
		}
		if !checksPassed(res) {
			t.Errorf("default checks = %+v", res.Checks)
		}
		if res.Request == nil || res.Request.Method != "POST" || !strings.Contains(res.Request.Body, `"query":"query Hello`) {
			t.Errorf("request sent = %+v", res.Request)
		}
	})

	t.Run("query over GET", func(t *testing.T) {
		id := e.gqlRequest(f, "hello GET", hello, "{}", "GET", 0, nil)
		res := e.send(f, id)
		if res.Response == nil || res.Response.Status != 200 || !checksPassed(res) {
			t.Fatalf("send = %+v checks %+v", res.Response, res.Checks)
		}
		if res.Request == nil || res.Request.Method != "GET" || !strings.Contains(res.Request.URL, "query=") {
			t.Errorf("request sent = %+v", res.Request)
		}
	})

	t.Run("mutation with variables", func(t *testing.T) {
		id := e.gqlRequest(f, "make item", "mutation Make($name: String!) { createItem(name: $name) { id name } }", `{"name":"gql-item-1"}`, "GET", 0, nil)
		res := e.send(f, id)
		if res.Response == nil || !strings.Contains(res.Response.Body, `"name":"gql-item-1"`) || !checksPassed(res) {
			t.Fatalf("send = %+v checks %+v", res.Response, res.Checks)
		}
		if res.Request == nil || res.Request.Method != "POST" {
			t.Errorf("a mutation must never be sent with GET: %+v", res.Request)
		}
	})

	t.Run("a protected field without credentials is caught by the default check", func(t *testing.T) {
		id := e.gqlRequest(f, "secret none", "{ secret }", "{}", "POST", 0, nil)
		res := e.send(f, id)
		if res.Response == nil || !strings.Contains(res.Response.Body, `"message":"unauthorized"`) || checksPassed(res) {
			t.Errorf("send = %+v checks %+v", res.Response, res.Checks)
		}
	})

	t.Run("the request's auth profile applies to GraphQL", func(t *testing.T) {
		id := e.gqlRequest(f, "secret bearer", "{ secret }", "{}", "POST", f.bearer, nil)
		res := e.send(f, id)
		if res.Response == nil || !strings.Contains(res.Response.Body, `"secret":"classified"`) || !checksPassed(res) {
			t.Errorf("send = %+v checks %+v", res.Response, res.Checks)
		}
		if res.Request == nil || len(res.Request.Headers["Authorization"]) != 1 || res.Request.Headers["Authorization"][0] != "Bearer ***" {
			t.Errorf("Authorization header = %+v", res.Request)
		}
	})

	t.Run("a resolver error is detected", func(t *testing.T) {
		id := e.gqlRequest(f, "boom", "{ boom }", "{}", "POST", 0, nil)
		res := e.send(f, id)
		if res.Response == nil || res.Response.Status != 200 || !strings.Contains(res.Response.Body, "boom:") || checksPassed(res) {
			t.Errorf("send = %+v checks %+v", res.Response, res.Checks)
		}
	})

	t.Run("an unknown field is an HTTP error", func(t *testing.T) {
		id := e.gqlRequest(f, "unknown", "{ nope }", "{}", "POST", 0, nil)
		res := e.send(f, id)
		if res.Response == nil || res.Response.Status != 400 || checksPassed(res) {
			t.Errorf("send = %+v checks %+v", res.Response, res.Checks)
		}
	})

	t.Run("load: passing and failing GraphQL requests", func(t *testing.T) {
		ok := e.gqlRequest(f, "hello load", hello, "{}", "POST", 0, nil)
		requirePassed(t, e.runLoad(f, ok, 2, 3, allOK, noFailures))

		bad := e.gqlRequest(f, "boom load", "{ boom }", "{}", "POST", 0, nil)
		run := e.runLoad(f, bad, 1, 2, allOK)
		if run.Status != domain.RunFailed || run.ExitCode == nil || *run.ExitCode != 99 {
			t.Errorf("a resolver error must fail the run through the checks threshold: status %s exit %v", run.Status, run.ExitCode)
		}
	})
}
