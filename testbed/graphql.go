package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// The testbed's GraphQL endpoint (POST JSON or GET query string). It is not a
// GraphQL implementation: it finds the operation type and the top-level field
// names with a small scanner and answers a fixed set of fields. Test-only.
//
//	hello                   query      → "world"
//	items                   query      → the stored items
//	createItem(name)        mutation   → stores and returns {id, name}
//	secret                  query      → "classified" with a bearer token, else an error
//	boom                    query      → an error in the response (HTTP 200)
//	anything else                      → HTTP 400

type gqlRequest struct {
	Query         string          `json:"query"`
	Variables     json.RawMessage `json:"variables"`
	OperationName string          `json:"operationName"`
}

func isNameStart(c byte) bool { return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }
func isNameByte(c byte) bool  { return isNameStart(c) || (c >= '0' && c <= '9') }

// topLevel returns the operation type and the top-level field names of a query.
func topLevel(q string) (op string, fields []string, ok bool) {
	s := strings.TrimSpace(q)
	op = "query"
	for _, kw := range []string{"query", "mutation", "subscription"} {
		if strings.HasPrefix(s, kw) {
			op = kw
			break
		}
	}
	open := strings.IndexByte(s, '{')
	if open < 0 {
		return op, nil, false
	}
	depth, parens := 0, 0
	for i := open; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '{':
			depth++
		case c == '}':
			depth--
			if depth == 0 {
				return op, fields, true
			}
		case c == '(':
			parens++
		case c == ')':
			parens--
		case depth == 1 && parens == 0 && isNameStart(c) && (i == 0 || !isNameByte(s[i-1])):
			j := i
			for j < len(s) && isNameByte(s[j]) {
				j++
			}
			fields = append(fields, s[i:j])
			i = j - 1
		}
	}
	return op, fields, false
}

func gqlError(msg string, path ...string) map[string]any {
	e := map[string]any{"message": msg}
	if len(path) > 0 {
		e["path"] = path
	}
	return e
}

func badRequest(w http.ResponseWriter, msg string) {
	writeJSON(w, http.StatusBadRequest, map[string]any{"errors": []any{gqlError(msg)}})
}

func (s *server) graphql(w http.ResponseWriter, r *http.Request) {
	var req gqlRequest
	switch r.Method {
	case http.MethodGet:
		q := r.URL.Query()
		req.Query, req.OperationName = q.Get("query"), q.Get("operationName")
		if v := q.Get("variables"); v != "" {
			req.Variables = json.RawMessage(v)
		}
	case http.MethodPost:
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			badRequest(w, "the body must be JSON with a query")
			return
		}
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"errors": []any{gqlError("use GET or POST")}})
		return
	}
	vars := map[string]any{}
	if len(req.Variables) > 0 && string(req.Variables) != "null" {
		if err := json.Unmarshal(req.Variables, &vars); err != nil {
			badRequest(w, "variables must be a JSON object")
			return
		}
	}
	op, fields, ok := topLevel(req.Query)
	if !ok || len(fields) == 0 || op == "subscription" {
		badRequest(w, "syntax error, or an operation this testbed does not serve")
		return
	}

	data := map[string]any{}
	var errs []any
	for _, f := range fields {
		switch {
		case f == "hello" && op == "query":
			data[f] = "world"
		case f == "items" && op == "query":
			s.mu.Lock()
			items := make([]json.RawMessage, 0, len(s.items))
			for id := 1; id < s.nextID; id++ {
				if it, found := s.items[id]; found {
					items = append(items, it)
				}
			}
			s.mu.Unlock()
			data[f] = items
		case f == "createItem" && op == "mutation":
			name, _ := vars["name"].(string)
			s.mu.Lock()
			id := s.nextID
			s.nextID++
			out := map[string]any{"id": id, "name": name}
			b, _ := json.Marshal(out)
			s.items[id] = b
			s.mu.Unlock()
			data[f] = out
		case f == "secret" && op == "query":
			if checkBearer(r) {
				data[f] = "classified"
			} else {
				data[f] = nil
				errs = append(errs, gqlError("unauthorized", f))
			}
		case f == "boom" && op == "query":
			data[f] = nil
			errs = append(errs, gqlError("boom: the resolver failed on purpose", f))
		default:
			badRequest(w, fmt.Sprintf("Cannot query field %q on type %q", f, op))
			return
		}
	}
	resp := map[string]any{"data": data}
	if len(errs) > 0 {
		resp["errors"] = errs
	}
	writeJSON(w, http.StatusOK, resp)
}
