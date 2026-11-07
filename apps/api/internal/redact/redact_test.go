package redact

import (
	"strings"
	"testing"
)

func TestRedactor(t *testing.T) {
	r := New([]string{"s3cr3t token", "abc", ""}, Basic{Username: "testuser", Password: "testpass"})
	tests := []struct{ in, want string }{
		{"Authorization: Bearer s3cr3t token", "Authorization: Bearer ***"},
		{"url?key=s3cr3t+token&x=1", "url?key=***&x=1"}, // query-encoded
		{"path/s3cr3t%20token/x", "path/***/x"},         // path-encoded
		{"Basic dGVzdHVzZXI6dGVzdHBhc3M=", "Basic ***"}, // basic credential
		{"b64 " + "czNjcjN0IHRva2Vu", "b64 ***"},        // base64 of the secret
		{"abcabc", "******"},                            // every occurrence
		{"nothing here", "nothing here"},
	}
	for _, tt := range tests {
		if got := r.String(tt.in); got != tt.want {
			t.Errorf("String(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
	if got := string(r.Bytes([]byte("x abc"))); got != "x ***" {
		t.Errorf("Bytes = %q", got)
	}
	// A secret containing another is masked whole.
	r2 := New([]string{"pass", "password123"})
	if got := r2.String("password123"); strings.Contains(got, "word") {
		t.Errorf("partial mask: %q", got)
	}
	var nilR *Redactor
	if nilR.String("x") != "x" || New(nil).String("x") != "x" {
		t.Error("empty redactors must be no-ops")
	}
}
