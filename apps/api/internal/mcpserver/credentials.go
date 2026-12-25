package mcpserver

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

// hiddenMark stands for a credential in everything the server returns. Requests
// often hold them directly: an Authorization header, the password of a login body.
const hiddenMark = "[[hidden]]"

var (
	// Names of fields that hold credentials, compared without separators ("api-key", "apiKey").
	credentialPart = regexp.MustCompile(`passw|passphrase|passcode|secret|token|apikey|credential|authoriz|session|privatekey|accesskey|signature|cookie`)
	credentialWord = regexp.MustCompile(`(?:^|_)(?:auth|pwd|pass|pin|otp|jwt|sid|bearer|key)(?:_|$)`)
	camelBoundary  = regexp.MustCompile(`([a-z0-9])([A-Z])`)
	notAlnum       = regexp.MustCompile(`[^A-Za-z0-9]+`)

	// Values that are credentials whatever the field is called.
	credentialValue = regexp.MustCompile(`eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]+(?:\.[A-Za-z0-9_-]*)?` + // JWT
		`|(?i:\b(?:bearer|basic)\s+[A-Za-z0-9._~+/=-]{8,})` +
		`|\b(?:gh[pousr]_|github_pat_|glpat-|xox[abeoprs]-|sk-|sk_live_|sk_test_|rk_live_|AKIA|ASIA|AIza)[A-Za-z0-9_-]{8,}` +
		`|-----BEGIN [A-Z ]*PRIVATE KEY-----`)
	// "password=x", "token: x", "<password>x" in free text.
	credentialText = regexp.MustCompile(`(?i)(?:passw\w*|passphrase|pwd|secret|token|api[_-]?key|authorization|credentials?|session\w*|cookie)["'\\]*\s*[:=>]\s*["'\\]*[^\s"'\\<{]`)

	// {"key": "password", "value": "x"}: the name is a value itself.
	namedPair = regexp.MustCompile(`(?i)"(?:key|name|field|param(?:eter)?|id|type)"\s*:\s*"([^"]*)"`)
	bareValue = regexp.MustCompile(`^(?:-?[0-9][0-9.eE+-]*|true|false|null|\{\{[^{}]*\}\})$`)

	template    = regexp.MustCompile(`\{\{[^{}]*\}\}`)
	authScheme  = regexp.MustCompile(`(?i)^\s*(?:bearer|basic|token|apikey|digest)?\s*$`)
	userinfo    = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]*://)([^/?#@]+)@`)
	graphQLText = regexp.MustCompile(`([A-Za-z_]\w*)(\s*:\s*)"((?:[^"\\]|\\.)*)"`)
)

func isCredentialName(name string) bool {
	words := strings.ToLower(notAlnum.ReplaceAllString(camelBoundary.ReplaceAllString(name, "${1}_$2"), "_"))
	return credentialWord.MatchString(words) || credentialPart.MatchString(strings.ReplaceAll(words, "_", ""))
}

// onlyTemplates reports a value such as "Bearer {{token}}", which refers to a
// credential without holding it.
func onlyTemplates(v string) bool {
	return template.MatchString(v) && authScheme.MatchString(template.ReplaceAllString(v, ""))
}

// hideValue returns the value of a named field without credentials.
func hideValue(name, value string) string {
	switch {
	case value == "" || onlyTemplates(value):
		return value
	case isCredentialName(name):
		return hiddenMark
	default:
		return hideText(value)
	}
}

// hideText hides free text that holds a credential, as a whole: there is no
// safe way to tell where the credential ends.
func hideText(s string) string {
	if credentialValue.MatchString(s) || credentialText.MatchString(s) {
		return hiddenMark
	}
	return s
}

// hideURL hides the login in a URL and the values of its credential parameters.
func hideURL(raw string) string {
	raw = userinfo.ReplaceAllStringFunc(raw, func(m string) string {
		parts := userinfo.FindStringSubmatch(m)
		if onlyTemplates(parts[2]) {
			return m
		}
		return parts[1] + hiddenMark + "@"
	})
	base, query, found := strings.Cut(raw, "?")
	if !found {
		return hideInPath(base)
	}
	pairs := strings.Split(query, "&")
	for i, p := range pairs {
		if k, v, ok := strings.Cut(p, "="); ok {
			pairs[i] = k + "=" + hideValue(k, v)
		}
	}
	return hideInPath(base) + "?" + strings.Join(pairs, "&")
}

func hideInPath(base string) string { return credentialValue.ReplaceAllString(base, hiddenMark) }

// hideJSON hides the credentials in JSON text and keeps the rest as it is
// written. Text that is not complete JSON is treated as free text.
func hideJSON(s string) string {
	out, ok := rewriteJSON(s, func(v jsonValue) string {
		if v.text == "null" || v.text == "true" || v.text == "false" {
			return v.text
		}
		plain := v.text
		if v.quoted {
			if json.Unmarshal([]byte(v.text), &plain) != nil {
				return strconv.Quote(hiddenMark)
			}
		}
		if hideValue(v.name, plain) == plain && (!v.secret || onlyTemplates(plain) || plain == "") {
			return v.text
		}
		return strconv.Quote(hiddenMark)
	})
	if !ok {
		return hideText(s)
	}
	for _, m := range namedPair.FindAllStringSubmatch(out, -1) {
		if isCredentialName(m[1]) && strings.Contains(strings.ToLower(out), `"value"`) {
			return hiddenMark
		}
	}
	return out
}

func hideGraphQL(query string) string {
	query = graphQLText.ReplaceAllStringFunc(query, func(m string) string {
		p := graphQLText.FindStringSubmatch(m)
		if hideValue(p[1], p[3]) == p[3] {
			return m
		}
		return p[1] + p[2] + strconv.Quote(hiddenMark)
	})
	return credentialValue.ReplaceAllString(query, hiddenMark)
}

// jsonValue is one string, number, boolean, null or bare template in JSON text.
type jsonValue struct {
	path    string // "user.password"; empty name parts are possible
	name    string // the field it belongs to
	text    string // as written, with quotes
	quoted  bool
	secret  bool // inside a field with a credential name
	inArray bool // the path goes through an array
}

// rewriteJSON replaces every scalar of JSON text by the result of fn. Unlike
// encoding/json it keeps the formatting and accepts {{templates}} without
// quotes. ok is false when the text is not a complete JSON document.
func rewriteJSON(s string, fn func(jsonValue) string) (out string, ok bool) {
	type frame struct {
		array, wantKey, secret, inArray bool
		path, key                       string
	}
	var (
		b     strings.Builder
		stack []frame
		done  int // values at the top level
	)
	current := func() jsonValue {
		if len(stack) == 0 {
			return jsonValue{}
		}
		f := &stack[len(stack)-1]
		if f.array {
			return jsonValue{path: f.path + "[]", name: f.key, secret: f.secret, inArray: true}
		}
		return jsonValue{path: f.path + "." + f.key, name: f.key, secret: f.secret || isCredentialName(f.key), inArray: f.inArray}
	}
	// scalar reports false for text that JSON does not allow here, such as {password: x}.
	scalar := func(text string, quoted bool) bool {
		if len(stack) > 0 && stack[len(stack)-1].wantKey || !quoted && !bareValue.MatchString(text) {
			return false
		}
		v := current()
		v.text, v.quoted = text, quoted
		b.WriteString(fn(v))
		if len(stack) == 0 {
			done++
		}
		return true
	}
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case strings.HasPrefix(s[i:], "{{"):
			end := strings.Index(s[i:], "}}")
			if end < 0 {
				return "", false
			}
			if !scalar(s[i:i+end+2], false) {
				return "", false
			}
			i += end + 2
		case c == '{' || c == '[':
			v := current()
			stack = append(stack, frame{array: c == '[', wantKey: c == '{', secret: v.secret, inArray: v.inArray, path: v.path, key: v.name})
			b.WriteByte(c)
			i++
		case c == '}' || c == ']':
			if len(stack) == 0 || stack[len(stack)-1].array != (c == ']') {
				return "", false
			}
			if stack = stack[:len(stack)-1]; len(stack) == 0 {
				done++
			}
			b.WriteByte(c)
			i++
		case c == ',':
			if len(stack) == 0 {
				return "", false
			}
			f := &stack[len(stack)-1]
			f.wantKey = !f.array
			b.WriteByte(c)
			i++
		case c == '"':
			end := i + 1
			for end < len(s) && s[end] != '"' {
				if s[end] == '\\' {
					end++
				}
				end++
			}
			if end >= len(s) {
				return "", false
			}
			text := s[i : end+1]
			i = end + 1
			if len(stack) > 0 && stack[len(stack)-1].wantKey {
				f := &stack[len(stack)-1]
				if json.Unmarshal([]byte(text), &f.key) != nil {
					return "", false
				}
				f.wantKey = false
				b.WriteString(text)
				continue
			}
			if !scalar(text, true) {
				return "", false
			}
		case strings.IndexByte(" \t\r\n:", c) >= 0:
			b.WriteByte(c)
			i++
		default:
			end := i
			for end < len(s) && strings.IndexByte(" \t\r\n,:{}[]\"", s[end]) < 0 {
				end++
			}
			if !scalar(s[i:end], false) {
				return "", false
			}
			i = end
		}
	}
	return b.String(), len(stack) == 0 && done == 1
}

// --- putting stored values back ------------------------------------------

// restore replaces the marks in a text the AI wrote by what the stored text has
// at the same place. ok is false if a mark is left: its place is unclear.
func restore(text, stored string, hide func(string) string) (string, bool) {
	if !strings.Contains(text, hiddenMark) {
		return text, true
	}
	if text == hide(stored) {
		return stored, true
	}
	return "", false
}

func restoreURL(text, stored string) (string, bool) {
	if out, ok := restore(text, stored, hideURL); ok {
		return out, true
	}
	if m := userinfo.FindStringSubmatch(stored); m != nil {
		text = strings.Replace(text, "://"+hiddenMark+"@", "://"+m[2]+"@", 1)
	}
	base, query, _ := strings.Cut(text, "?")
	_, storedQuery, _ := strings.Cut(stored, "?")
	pairs := strings.Split(query, "&")
	for i, p := range pairs {
		if k, v, _ := strings.Cut(p, "="); v == hiddenMark {
			if value, ok := onlyValue(strings.Split(storedQuery, "&"), func(s string) (string, bool) {
				sk, sv, _ := strings.Cut(s, "=")
				return sv, sk == k
			}); ok {
				pairs[i] = k + "=" + value
			}
		}
	}
	if query != "" {
		base += "?" + strings.Join(pairs, "&")
	}
	return base, !strings.Contains(base, hiddenMark)
}

// restoreJSON restores by path. A place inside a list is not restored, because
// the list may have been reordered: another entry's password could end up there.
func restoreJSON(text, stored string) (string, bool) {
	if out, ok := restore(text, stored, hideJSON); ok {
		return out, true
	}
	values := map[string]string{}
	if _, ok := rewriteJSON(stored, func(v jsonValue) string {
		if !v.inArray {
			values[v.path] = v.text
		}
		return v.text
	}); !ok {
		return "", false
	}
	out, ok := rewriteJSON(text, func(v jsonValue) string {
		if was, found := values[v.path]; found && v.text == strconv.Quote(hiddenMark) && !v.inArray {
			return was
		}
		return v.text
	})
	return out, ok && !strings.Contains(out, hiddenMark)
}

// onlyValue returns the value of the matching items if they all have the same.
func onlyValue[T any](items []T, match func(T) (string, bool)) (value string, ok bool) {
	for _, it := range items {
		v, is := match(it)
		if !is {
			continue
		}
		if ok && v != value {
			return "", false
		}
		value, ok = v, true
	}
	return value, ok
}
