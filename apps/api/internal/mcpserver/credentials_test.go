package mcpserver

import (
	"strings"
	"testing"
)

const jwt = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJhbmEifQ.c2lnbmF0dXJl"

func TestCredentialNames(t *testing.T) {
	for _, n := range []string{"password", "user_password", "newPassword", "Passwd", "pwd", "X-Api-Key", "x-api-key", "apikey", "Authorization", "Proxy-Authorization",
		"access_token", "refreshToken", "client_secret", "clientSecret", "Cookie", "sessionId", "auth", "X-Auth", "otp", "PIN", "jwt", "key", "private-key", "X-Signature"} {
		if !isCredentialName(n) {
			t.Errorf("%q should be a credential name", n)
		}
	}
	for _, n := range []string{"", "username", "email", "author", "authorId", "page", "Accept", "Content-Type", "keyword", "monkey", "shipping", "opinion", "side", "client_id", "grant_type"} {
		if isCredentialName(n) {
			t.Errorf("%q should not be a credential name", n)
		}
	}
}

func TestHideValue(t *testing.T) {
	for _, tc := range []struct{ name, value, want string }{
		{"Authorization", "Bearer abc", hiddenMark},
		{"Authorization", "Bearer {{token}}", "Bearer {{token}}"},
		{"Authorization", "{{token}}", "{{token}}"},
		{"Authorization", "Bearer {{token}}extra", hiddenMark},
		{"password", "", ""},
		{"X-Trace", "abc", "abc"},
		{"X-Trace", "Bearer abcdefgh1234", hiddenMark},
		{"X-Anything", jwt, hiddenMark},
		{"note", "password=hunter2", hiddenMark},
		{"note", "how to reset a password", "how to reset a password"},
		{"q", "sk-abcdefgh12345678", hiddenMark},
	} {
		if got := hideValue(tc.name, tc.value); got != tc.want {
			t.Errorf("hideValue(%q, %q) = %q, want %q", tc.name, tc.value, got, tc.want)
		}
	}
}

func TestHideURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://example.test/a?page=1&api_key=abc&x": "https://example.test/a?page=1&api_key=[[hidden]]&x",
		"https://ana:pw@example.test/a":               "https://[[hidden]]@example.test/a",
		"https://{{user}}@example.test/a":             "https://{{user}}@example.test/a",
		"{{baseUrl}}/a?token={{token}}":               "{{baseUrl}}/a?token={{token}}",
		"https://example.test/r/" + jwt + "/done":     "https://example.test/r/[[hidden]]/done",
		"https://example.test/users/a@example.test":   "https://example.test/users/a@example.test",
	} {
		if got := hideURL(in); got != want {
			t.Errorf("hideURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHideJSON(t *testing.T) {
	for in, want := range map[string]string{
		`{"user": "ana",  "password":"p\"w,}"}`:                `{"user": "ana",  "password":"[[hidden]]"}`,
		`{"a":{"pin":1234,"ok":true},"token":null}`:            `{"a":{"pin":"[[hidden]]","ok":true},"token":null}`,
		`{"credentials":{"user":"ana","x":["b",2]},"n":1}`:     `{"credentials":{"user":"[[hidden]]","x":["[[hidden]]","[[hidden]]"]},"n":1}`,
		`{"id":{{id}},"token":"{{token}}","secret":{{s}}}`:     `{"id":{{id}},"token":"{{token}}","secret":{{s}}}`,
		`[{"password":"a"},{"name":"b"}]`:                      `[{"password":"[[hidden]]"},{"name":"b"}]`,
		`{"payload":"{\"password\":\"x\"}"}`:                   `{"payload":"[[hidden]]"}`,
		`{"passwords":["a","b"]}`:                              `{"passwords":["[[hidden]]","[[hidden]]"]}`,
		`{"p\u0061ssword":"x"}`:                                `{"p\u0061ssword":"[[hidden]]"}`,
		`{"note":"` + jwt + `"}`:                               `{"note":"[[hidden]]"}`,
		`{"tokens":{"nested":{"deep":"x"}},"after":"visible"}`: `{"tokens":{"nested":{"deep":"[[hidden]]"}},"after":"visible"}`,
		`{"password":"x"`:                                      hiddenMark, // cut off
		`{"password":"x"} trailing`:                            hiddenMark,
		`{password: x}`:                                        hiddenMark,
		`{'password': 'x'}`:                                    hiddenMark,
		`user=ana&password=x`:                                  hiddenMark,
		`[{"name":"password","value":"x"}]`:                    hiddenMark,
		`[{"name":"page","value":"x"}]`:                        `[{"name":"page","value":"x"}]`,
		`<login><password>x</password></login>`:                hiddenMark,
		`plain text`:                                           `plain text`,
		``:                                                     ``,
		`"just a string"`:                                      `"just a string"`,
	} {
		if got := hideJSON(in); got != want {
			t.Errorf("hideJSON(%s)\n got %s\nwant %s", in, got, want)
		}
	}
}

func TestHideGraphQL(t *testing.T) {
	got := hideGraphQL(`mutation { login(user: "ana", password: "p\"w") { token } }`)
	if want := `mutation { login(user: "ana", password: "[[hidden]]") { token } }`; got != want {
		t.Errorf("got %s", got)
	}
}

func TestRestore(t *testing.T) {
	stored := `{"user":"ana","password":"pw-1","list":[{"token":"t1"},{"token":"t2"}]}`
	for in, want := range map[string]string{
		`{"user":"budi"}`: `{"user":"budi"}`,
		hideJSON(stored):  stored,
		`{"password":"[[hidden]]", "user":"budi"}`: `{"password":"pw-1", "user":"budi"}`,
		`{"password":"new"}`:                       `{"password":"new"}`,
		`{"other":"[[hidden]]"}`:                   "",
		`{"list":[{"token":"[[hidden]]"}]}`:        "", // which of the two?
		`{"password":"x [[hidden]]"}`:              "",
	} {
		got, ok := restoreJSON(in, stored)
		if ok != (want != "") || ok && got != want {
			t.Errorf("restoreJSON(%s) = %s, %v", in, got, ok)
		}
	}
	const storedURL = "https://ana:pw@example.test/a?api_key=k1&page=1"
	for in, want := range map[string]string{
		"https://[[hidden]]@example.test/b?page=2&api_key=[[hidden]]": "https://ana:pw@example.test/b?page=2&api_key=k1",
		"https://example.test/b":                  "https://example.test/b",
		"https://example.test/b?other=[[hidden]]": "",
	} {
		got, ok := restoreURL(in, storedURL)
		if ok != (want != "") || ok && got != want {
			t.Errorf("restoreURL(%s) = %s, %v", in, got, ok)
		}
	}
}

func FuzzHideJSON(f *testing.F) {
	f.Add(`{"a":[{"b":1}],"password":"CANARY"}`)
	f.Add(`{"password":CANARY`)
	f.Add(`[[{"x":"\"CANARY"`)
	f.Fuzz(func(t *testing.T, s string) {
		out := hideJSON(s) // must not panic or loop
		if again := hideJSON(out); !strings.Contains(out, hiddenMark) && again != out {
			t.Errorf("not stable: %q → %q → %q", s, out, again)
		}
	})
}
