package domain

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Size limits that are not configurable.
const (
	MaxNameLen          = 255
	MaxURLLen           = 2048
	MaxSecretValueBytes = 4000 // secrets.ciphertext is VARBINARY(4096) incl. the GCM tag
	MaxKVItems          = 200
	MaxKVValueBytes     = 8 << 10
	MaxVariables        = 500
	MaxVariableBytes    = 64 << 10
)

// Limits are the configurable input size limits (PROMPT.md §8.6).
type Limits struct {
	MaxScriptBytes     int // hooks.js
	MaxStoredBodyBytes int // request body / GraphQL query / variables
	MaxDatasetBytes    int
	MaxWSPayloadBytes  int
	MaxDebugBodyBytes  int // text response body returned by a debug send
	// MaxDebugBinaryBytes is the raw size up to which a binary response (a PDF, an image,
	// a Word file) is returned whole by a debug send. Its base64 form is larger by a third.
	MaxDebugBinaryBytes int
	MaxRunLogLines      int // captured script/engine log lines per run
}

// DefaultMaxDebugBinaryBytes is the default for Limits.MaxDebugBinaryBytes.
const DefaultMaxDebugBinaryBytes = 4 << 20

// DefaultLimits returns the limits used when configuration does not override them.
func DefaultLimits() Limits {
	return Limits{
		MaxScriptBytes:      256 << 10,
		MaxStoredBodyBytes:  1 << 20,
		MaxDatasetBytes:     5 << 20,
		MaxWSPayloadBytes:   64 << 10,
		MaxDebugBodyBytes:   256 << 10,
		MaxDebugBinaryBytes: DefaultMaxDebugBinaryBytes,
		MaxRunLogLines:      2000,
	}
}

// Timestamps are embedded in every stored entity.
type Timestamps struct {
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// ValidateName checks a display name.
func ValidateName(v *Validator, field, name string) {
	switch {
	case strings.TrimSpace(name) == "":
		v.Addf(field, "is required")
	case utf8.RuneCountInString(name) > MaxNameLen:
		v.Addf(field, "must be at most %d characters", MaxNameLen)
	case strings.ContainsAny(name, "\r\n\x00"):
		v.Addf(field, "must not contain line breaks or NUL")
	}
}

// HasTemplate reports whether s contains a {{...}} template expression.
func HasTemplate(s string) bool {
	i := strings.Index(s, "{{")
	return i >= 0 && strings.Contains(s[i:], "}}")
}

// ValidateTargetURL checks a request/token URL. Fully templated values (for
// example "{{baseUrl}}/users") are accepted as-is because they only resolve at
// run time, where the target guard checks them again.
func ValidateTargetURL(v *Validator, field, raw string, schemes ...string) {
	if raw == "" {
		v.Addf(field, "is required")
		return
	}
	if len(raw) > MaxURLLen {
		v.Addf(field, "must be at most %d characters", MaxURLLen)
		return
	}
	if strings.ContainsAny(raw, " \t\r\n\x00") {
		v.Addf(field, "must not contain whitespace")
		return
	}
	if HasTemplate(raw) {
		return
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		v.Addf(field, "must be an absolute URL such as %s://example.com/path", schemes[0])
		return
	}
	for _, s := range schemes {
		if u.Scheme == s {
			return
		}
	}
	v.Addf(field, "scheme must be one of %s", strings.Join(schemes, ", "))
}

var headerToken = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")

// KV is an ordered key/value pair (query parameter, header, cookie, form field).
type KV struct {
	Key     string `json:"key"`
	Value   string `json:"value"`
	Enabled bool   `json:"enabled"`
}

// KVKind selects the validation rules for a KV list.
type KVKind int

// KV list kinds.
const (
	KVQuery KVKind = iota
	KVHeader
	KVCookie
)

// ValidateKVs validates a list of pairs. Disabled rows may be incomplete
// (editors keep drafts), but every row is size-limited.
func ValidateKVs(v *Validator, field string, kvs []KV, kind KVKind) {
	if len(kvs) > MaxKVItems {
		v.Addf(field, "must have at most %d entries", MaxKVItems)
		return
	}
	for i, kv := range kvs {
		f := fmt.Sprintf("%s[%d]", field, i)
		if len(kv.Key) > 1024 {
			v.Addf(f+".key", "must be at most 1024 bytes")
		}
		if len(kv.Value) > MaxKVValueBytes {
			v.Addf(f+".value", "must be at most %d bytes", MaxKVValueBytes)
		}
		if kind != KVQuery && strings.ContainsAny(kv.Key+kv.Value, "\r\n\x00") {
			// Header injection guard.
			v.Addf(f, "must not contain line breaks or NUL")
			continue
		}
		if !kv.Enabled {
			continue
		}
		if kv.Key == "" {
			v.Addf(f+".key", "is required for enabled entries")
			continue
		}
		if kind == KVHeader && !HasTemplate(kv.Key) && !headerToken.MatchString(kv.Key) {
			v.Addf(f+".key", "is not a valid header name")
		}
		if kind == KVCookie && strings.ContainsAny(kv.Key, "=; ") {
			v.Addf(f+".key", "is not a valid cookie name")
		}
	}
}

// JSONPath subset understood by the engine: $ followed by .name, ['name'] or [index].
var jsonPathRe = regexp.MustCompile(`^\$(\.[A-Za-z_$][A-Za-z0-9_$-]*|\[\d+\]|\['[^'\\]*'\])*$`)

// ValidJSONPath reports whether p uses the supported JSONPath subset.
func ValidJSONPath(p string) bool { return len(p) <= 512 && jsonPathRe.MatchString(p) }

// IdentifierRe matches variable, column and secret names usable in {{templates}}.
var IdentifierRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]{0,63}$`)

// strictUnmarshal decodes data into dst rejecting unknown fields and trailing data.
func strictUnmarshal(data []byte, dst any) error {
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if dec.More() {
		return fmt.Errorf("unexpected data after JSON value")
	}
	return nil
}
