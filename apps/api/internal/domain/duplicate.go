package domain

import (
	"cmp"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

// RequestMatcher recognizes requests that already exist, so that a tool which
// adds many requests does not store the same one twice.
//
// Two requests have the same endpoint when protocol, method, host and path are
// equal. An id in the path ("/orders/{{orderId}}", "/orders/:id", "/orders/42")
// is the same place whatever its name, and "{{baseUrl}}/orders" is also compared
// with the values the variable has in the workspace's environments. For GraphQL
// the operation is part of the endpoint, as every operation has the same URL.
type RequestMatcher struct {
	environments []map[string]string
}

// NewRequestMatcher returns a matcher that knows the non-secret variables of envs.
func NewRequestMatcher(envs []Environment) RequestMatcher {
	m := RequestMatcher{environments: []map[string]string{nil}} // nil: the text as it is
	for _, e := range envs {
		vars := map[string]string{}
		for _, v := range e.Variables {
			if !v.IsSecret && v.Value != nil {
				vars[v.Key] = *v.Value
			}
		}
		if len(vars) > 0 {
			m.environments = append(m.environments, vars)
		}
	}
	return m
}

// RequestFingerprint is what a RequestMatcher compares.
type RequestFingerprint struct {
	endpoints []string // one per environment
	content   string   // everything that is sent
}

// Fingerprint describes a normalized request.
func (m RequestMatcher) Fingerprint(r *RequestSpec) RequestFingerprint {
	f := RequestFingerprint{content: requestContent(r)}
	for _, vars := range m.environments {
		if key := endpointKey(r, vars); !slices.Contains(f.endpoints, key) {
			f.endpoints = append(f.endpoints, key)
		}
	}
	return f
}

// SameEndpoint reports whether both requests call the same endpoint.
func (f RequestFingerprint) SameEndpoint(o RequestFingerprint) bool {
	return slices.ContainsFunc(f.endpoints, func(k string) bool { return slices.Contains(o.endpoints, k) })
}

// Identical reports whether both requests also send the same: parameters,
// headers, body and auth.
func (f RequestFingerprint) Identical(o RequestFingerprint) bool {
	return f.content == o.content && f.SameEndpoint(o)
}

var (
	templateRe = regexp.MustCompile(`\{\{\s*([^{}]+?)\s*\}\}`)
	schemeRe   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://`)
	// A path segment that only names or holds an id: :id, {id}, 42, a UUID, a 24-digit hex id.
	idSegmentRe = regexp.MustCompile(`^(?::[A-Za-z_]\w*|\{[^{}]*\}|\d+|[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}|[0-9a-fA-F]{24})$`)
	graphQLOpRe = regexp.MustCompile(`\b(?:query|mutation|subscription)\s+([A-Za-z_]\w*)`)
)

func resolveTemplates(s string, vars map[string]string) string {
	return templateRe.ReplaceAllStringFunc(s, func(t string) string {
		name := templateRe.FindStringSubmatch(t)[1]
		if v, ok := vars[name]; ok {
			return v
		}
		return "{{" + name + "}}"
	})
}

// splitURL separates the query (without "?") from the rest and drops a fragment.
func splitURL(raw string) (base, query string) {
	raw, _, _ = strings.Cut(raw, "#")
	base, query, _ = strings.Cut(raw, "?")
	return base, query
}

func endpointKey(r *RequestSpec, vars map[string]string) string {
	base, _ := splitURL(resolveTemplates(r.URL, vars))
	base = schemeRe.ReplaceAllString(strings.TrimSpace(base), "")
	host, path, _ := strings.Cut(base, "/")
	if at := strings.LastIndex(host, "@"); at >= 0 {
		host = host[at+1:]
	}
	if !HasTemplate(host) {
		host = strings.TrimSuffix(strings.TrimSuffix(strings.ToLower(host), ":443"), ":80")
	}
	parts := []string{string(r.Protocol), r.Method, host}
	if r.Protocol == ProtocolGraphQL && r.GraphQL != nil {
		parts[1] = graphQLOperation(r.GraphQL)
	}
	for seg := range strings.SplitSeq(path, "/") {
		switch {
		case seg == "": // "//" and a trailing "/" mean the same place
		case HasTemplate(seg), idSegmentRe.MatchString(seg):
			parts = append(parts, "{}")
		default:
			parts = append(parts, seg)
		}
	}
	return strings.Join(parts, "/")
}

func graphQLOperation(g *GraphQL) string {
	if g.OperationName != "" {
		return g.OperationName
	}
	if m := graphQLOpRe.FindStringSubmatch(g.Query); m != nil {
		return m[1]
	}
	return strings.Join(strings.Fields(g.Query), " ")
}

// requestContent is a canonical text of what a request sends besides its endpoint.
func requestContent(r *RequestSpec) string {
	base, query := splitURL(r.URL)
	params := enabledPairs(r.QueryParams, false)
	for p := range strings.SplitSeq(query, "&") {
		if k, v, _ := strings.Cut(p, "="); p != "" {
			params = append(params, [2]string{k, v})
		}
	}
	slices.SortStableFunc(params, func(a, b [2]string) int { return cmp.Compare(a[0], b[0]) })

	body := ""
	if r.Body != nil {
		body = *r.Body
	}
	form := slices.Clone(r.Form)
	form = slices.DeleteFunc(form, func(f FormField) bool { return !f.Enabled })
	b, _ := json.Marshal(map[string]any{ // strings, numbers and slices always marshal
		"path": base, "params": params, "headers": enabledPairs(r.Headers, true), "cookies": enabledPairs(r.Cookies, false),
		"bodyType": r.BodyType, "body": canonicalJSON(body), "form": form, "graphql": canonicalGraphQL(r.GraphQL), "ws": r.WS,
		"auth": r.AuthMode, "profile": r.AuthProfileID,
	})
	return string(b)
}

func enabledPairs(kvs []KV, foldCase bool) [][2]string {
	out := [][2]string{}
	for _, kv := range kvs {
		if !kv.Enabled {
			continue
		}
		if foldCase {
			kv.Key = strings.ToLower(kv.Key)
		}
		out = append(out, [2]string{kv.Key, kv.Value})
	}
	slices.SortStableFunc(out, func(a, b [2]string) int { return cmp.Compare(a[0], b[0]) })
	return out
}

func canonicalGraphQL(g *GraphQL) []string {
	if g == nil {
		return nil
	}
	return []string{strings.Join(strings.Fields(g.Query), " "), canonicalJSON(g.Variables)}
}

// canonicalJSON removes differences in spacing and key order. Text that is not
// JSON (or holds unquoted templates) is only trimmed.
func canonicalJSON(s string) string {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil || dec.More() {
		return strings.TrimSpace(s)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return strings.TrimSpace(s)
	}
	return string(b)
}
