// Package redact masks known secret values in text captured from runs
// (k6 logs, console output, debug requests and responses, error messages)
// before it is stored, streamed or returned.
package redact

import (
	"encoding/base64"
	"net/url"
	"slices"
	"strings"
)

// Mask replaces secret values.
const Mask = "***"

// Redactor replaces every occurrence of its secrets, including common
// encodings that appear on the wire.
type Redactor struct {
	replacer *strings.Replacer
	empty    bool
}

// Basic pairs a username with a password so the combined Basic-auth
// credential ("user:pass" in base64) is masked too.
type Basic struct{ Username, Password string }

// New builds a Redactor for values; basics adds Basic-auth credentials.
func New(values []string, basics ...Basic) *Redactor {
	seen := map[string]bool{}
	var all []string
	add := func(s string) {
		if s != "" && !seen[s] {
			seen[s] = true
			all = append(all, s)
		}
	}
	for _, v := range values {
		add(v)
		add(url.QueryEscape(v))
		add(url.PathEscape(v))
		add(base64.StdEncoding.EncodeToString([]byte(v)))
	}
	for _, b := range basics {
		add(base64.StdEncoding.EncodeToString([]byte(b.Username + ":" + b.Password)))
	}
	if len(all) == 0 {
		return &Redactor{empty: true}
	}
	// Longest first so a secret that contains another is masked whole.
	slices.SortFunc(all, func(a, b string) int { return len(b) - len(a) })
	pairs := make([]string, 0, 2*len(all))
	for _, s := range all {
		pairs = append(pairs, s, Mask)
	}
	return &Redactor{replacer: strings.NewReplacer(pairs...)}
}

// String masks s.
func (r *Redactor) String(s string) string {
	if r == nil || r.empty {
		return s
	}
	return r.replacer.Replace(s)
}

// Bytes masks b.
func (r *Redactor) Bytes(b []byte) []byte {
	if r == nil || r.empty {
		return b
	}
	return []byte(r.replacer.Replace(string(b)))
}
