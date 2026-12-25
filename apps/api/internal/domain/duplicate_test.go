package domain

import "testing"

func TestRequestMatcher(t *testing.T) {
	str := func(s string) *string { return &s }
	m := NewRequestMatcher([]Environment{
		{Name: "dev", Variables: []Variable{{Key: "baseUrl", Value: str("https://dev.example.test/api/")}, {Key: "version", Value: str("v1")}, {Key: "host", IsSecret: true, HasValue: true}}},
		{Name: "prod", Variables: []Variable{{Key: "baseUrl", Value: str("https://example.test/api")}}},
	})
	get := func(url string) RequestSpec { return RequestSpec{Method: "GET", URL: url} }
	post := func(url, body string) RequestSpec {
		return RequestSpec{Method: "POST", URL: url, BodyType: BodyJSON, Body: &body}
	}
	gql := func(query, vars string) RequestSpec {
		return RequestSpec{Protocol: ProtocolGraphQL, URL: "https://example.test/graphql", GraphQL: &GraphQL{Query: query, Variables: vars}}
	}
	param := func(r RequestSpec, kvs ...KV) RequestSpec { r.QueryParams = kvs; return r }
	header := func(r RequestSpec, kvs ...KV) RequestSpec { r.Headers = kvs; return r }
	profile := uint64(7)
	withProfile := get("https://example.test/me")
	withProfile.AuthMode, withProfile.AuthProfileID = AuthModeProfile, &profile

	const (
		other = iota
		endpoint
		identical
	)
	for name, tc := range map[string]struct {
		a, b RequestSpec
		want int
	}{
		"same":                     {get("https://example.test/orders"), get("https://example.test/orders"), identical},
		"scheme, case, port, /":    {get("https://Example.test/orders"), get("http://example.test:80/orders/"), endpoint},
		"other method":             {get("https://example.test/orders"), post("https://example.test/orders", ""), other},
		"other path":               {get("https://example.test/orders"), get("https://example.test/users"), other},
		"path case matters":        {get("https://example.test/Orders"), get("https://example.test/orders"), other},
		"other host":               {get("https://dev.example.test/orders"), get("https://example.test/orders"), other},
		"other path length":        {get("https://example.test/orders"), get("https://example.test/orders/{{id}}"), other},
		"name of the id":           {get("https://example.test/orders/{{id}}"), get("https://example.test/orders/{{orderId}}"), endpoint},
		"kinds of ids":             {get("https://example.test/orders/:id"), get("https://example.test/orders/42"), endpoint},
		"uuid and braces":          {get("https://example.test/o/{id}"), get("https://example.test/o/0b9fd1c2-6d6e-4a57-9d33-0d5a5c1d2e3f"), endpoint},
		"variable, first env":      {get("{{baseUrl}}/orders"), get("https://dev.example.test/api/orders"), endpoint},
		"variable, second env":     {get("https://example.test/api/orders"), get("{{ baseUrl }}/orders"), endpoint},
		"variable in the path":     {get("https://a.test/{{version}}/x"), get("https://a.test/v1/x"), endpoint},
		"spaces in a template":     {get("{{baseUrl}}/orders"), get("{{ baseUrl }}/orders"), endpoint},
		"unknown variables differ": {get("{{ordersUrl}}/list"), get("{{usersUrl}}/list"), other},
		"secret variable is unknown": {
			get("https://{{host}}/x"), get("https://example.test/x"), other,
		},
		"query in the URL or in the list": {
			get("https://example.test/list?page=1&size=5"), param(get("https://example.test/list"), KV{Key: "size", Value: "5", Enabled: true}, KV{Key: "page", Value: "1", Enabled: true}), identical,
		},
		"other query":       {get("https://example.test/list?page=1"), get("https://example.test/list?page=2"), endpoint},
		"disabled param":    {get("https://example.test/list"), param(get("https://example.test/list"), KV{Key: "page", Value: "2"}), identical},
		"JSON formatting":   {post("https://example.test/a", `{"a":1,"b":2}`), post("https://example.test/a", "{\n \"b\": 2, \"a\": 1 }"), identical},
		"big numbers":       {post("https://example.test/a", `{"a":9007199254740993}`), post("https://example.test/a", `{"a":9007199254740992}`), endpoint},
		"other body":        {post("https://example.test/a", `{"a":1}`), post("https://example.test/a", `{"a":2}`), endpoint},
		"header case":       {header(get("https://example.test/a"), KV{Key: "Accept", Value: "x", Enabled: true}), header(get("https://example.test/a"), KV{Key: "accept", Value: "x", Enabled: true}), identical},
		"other auth":        {withProfile, get("https://example.test/me"), endpoint},
		"graphql operation": {gql("query Users { users { id } }", ""), gql("query Orders { orders { id } }", ""), other},
		"graphql spacing":   {gql("query Users { users { id } }", "{}"), gql("query Users {\n  users { id }\n}", "{ }"), identical},
		"graphql variables": {gql("query User { user }", `{"id":1}`), gql("query User { user }", `{"id":2}`), endpoint},
		"graphql unnamed":   {gql("{ users }", ""), gql("{ orders }", ""), other},
		"websocket":         {RequestSpec{Protocol: ProtocolWebSocket, URL: "wss://example.test/ws", WS: &WSConfig{}}, get("https://example.test/ws"), other},
	} {
		t.Run(name, func(t *testing.T) {
			tc.a.Normalize()
			tc.b.Normalize()
			a, b := m.Fingerprint(&tc.a), m.Fingerprint(&tc.b)
			got := other
			if a.SameEndpoint(b) {
				got = endpoint
			}
			if a.Identical(b) {
				got = identical
			}
			if got != tc.want {
				t.Errorf("got %d, want %d\n a: %+v\n b: %+v", got, tc.want, a, b)
			}
			if a.SameEndpoint(b) != b.SameEndpoint(a) || a.Identical(b) != b.Identical(a) {
				t.Error("the comparison depends on the order")
			}
		})
	}
}
