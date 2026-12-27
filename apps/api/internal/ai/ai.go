// Package ai talks to the AI models of the chat panel. Each provider has its own
// protocol; Client hides it. The package knows nothing about what the tools do,
// and never sees a stored request except in what a tool returned.
package ai

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"
)

// Tool is a function the model may ask for.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Schema      json.RawMessage `json:"schema"` // JSON Schema of the arguments, an object
}

// Call is the model asking for a tool.
type Call struct {
	ID   string
	Name string
	Args json.RawMessage
}

// Result is the answer to a call.
type Result struct {
	CallID  string
	Text    string
	IsError bool
}

// Message is one part of the conversation: exactly one of User, Results and the
// answer of the model (Native, or Text if it was cut off).
type Message struct {
	User    string
	Results []Result
	// Native is an earlier Reply.Native. It has to go back unchanged.
	Native json.RawMessage
	Text   string
}

// Request asks a model for the next part of a conversation.
type Request struct {
	Model    string
	System   string
	Tools    []Tool
	Messages []Message
}

// Stop is why a model stopped.
type Stop string

// Why a model stopped.
const (
	StopDone    Stop = "done"
	StopTools   Stop = "tools"   // it waits for the results of its calls
	StopLength  Stop = "length"  // the answer or the conversation is too long
	StopRefused Stop = "refused" // it declined
)

// Reply is what a model answered.
type Reply struct {
	Text   string
	Calls  []Call
	Stop   Stop
	Native json.RawMessage // empty if there is nothing to send back
}

// Event is a piece of a reply while it is written: more text of the answer, or a
// note about the progress.
type Event struct {
	Text string
	Note string
}

// Model is a model that a person can choose.
type Model struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// sortByName sorts models by name, with the recommended one first.
func sortByName(models []Model, first string) {
	slices.SortStableFunc(models, func(a, b Model) int {
		return cmp.Or(cmp.Compare(btoi(b.ID == first), btoi(a.ID == first)), cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)))
	})
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Client is a provider. token is an API key or an access token.
type Client interface {
	// Models lists the models that can use tools, the recommended one first. It
	// fails with KeyRejected if the token is not valid.
	Models(ctx context.Context, token string) ([]Model, error)
	// Reply asks for an answer and passes on its text while it is written.
	Reply(ctx context.Context, token string, r Request, on func(Event)) (Reply, error)
}

// ErrorKind says what a person can do about an error of a provider.
type ErrorKind string

// Kinds of errors.
const (
	KeyRejected ErrorKind = "key_rejected" // connect again
	NoCredit    ErrorKind = "no_credit"    // pay, or raise a limit
	Limited     ErrorKind = "rate_limited" // wait
	Unavailable ErrorKind = "unavailable"  // try again
	Rejected    ErrorKind = "rejected"     // the request was not accepted
)

// Error is an error of a provider. Message is for the person and holds no credential.
type Error struct {
	Kind    ErrorKind
	Message string
}

func (e *Error) Error() string { return e.Message }

// failure describes an HTTP error of a provider named name. detail is what it said.
func failure(name string, status int, detail, token string) *Error {
	e := &Error{}
	switch {
	case status == http.StatusUnauthorized:
		e.Kind, e.Message = KeyRejected, name+" did not accept the key or login. Connect again."
	case status == http.StatusPaymentRequired:
		e.Kind, e.Message = NoCredit, name+" says that there is no credit left."
	case status == http.StatusForbidden:
		e.Kind, e.Message = Rejected, name+" does not allow this."
	case status == http.StatusTooManyRequests:
		e.Kind, e.Message = Limited, name+" says that the limit is reached. Try again later."
	case status == http.StatusRequestEntityTooLarge:
		e.Kind, e.Message = Rejected, "This chat is too long for "+name+". Start a new one."
	case status >= http.StatusInternalServerError:
		e.Kind, e.Message = Unavailable, name+" has a problem right now. Try again."
	default:
		e.Kind, e.Message = Rejected, name+" did not accept the request."
	}
	if detail = strings.Join(strings.Fields(withoutToken(detail, token)), " "); detail != "" {
		if r := []rune(detail); len(r) > 500 {
			detail = string(r[:500]) + "…"
		}
		e.Message += " It said: " + detail
	}
	return e
}

func withoutToken(s, token string) string {
	if token == "" {
		return s
	}
	return strings.ReplaceAll(s, token, "[[hidden]]")
}

// unreachable describes an error of the connection to a provider named name. An
// end of ctx is returned as it is.
func unreachable(ctx context.Context, name string, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	message := "The connection to " + name + " broke off. Try again."
	var dns *net.DNSError
	var op *net.OpError
	if errors.As(err, &dns) || errors.As(err, &op) && op.Op == "dial" {
		message = name + " cannot be reached. Check the internet connection."
	}
	return &Error{Kind: Unavailable, Message: message}
}

// httpClient has no total time limit, because an answer can take minutes.
func httpClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = 5 * time.Minute
	return &http.Client{Transport: t, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse // never send a credential to another address
	}}
}
