package aichat

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sync"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/ai"
	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/service"
)

const (
	loginTime   = 15 * time.Minute // for the person to log in
	renewTime   = 30 * time.Second
	endTime     = 10 * time.Second
	renewBefore = 6 * time.Minute // the longest wait for an answer to begin, and a bit
)

// LoginState is a login that has not worked, or not yet.
type LoginState struct {
	Waiting bool   `json:"waiting"` // for the person, in the other window
	Problem string `json:"problem"` // why it did not work
}

// logins are the logins that people have started, at most one per person and
// provider. They are kept in memory: after a restart the person starts again.
type logins struct {
	mu  sync.Mutex
	all map[loginKey]*login
}

type loginKey struct {
	user     uint64
	provider domain.AIProvider
}

type login struct {
	attempt ai.Attempt
	ends    time.Time
	taken   bool   // the person has come back
	problem string // set if it did not work
}

func (l *logins) start(k loginKey, a ai.Attempt) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.all == nil {
		l.all = map[loginKey]*login{}
	}
	for k, v := range l.all { // forget old ones
		if time.Now().After(v.ends) {
			delete(l.all, k)
		}
	}
	l.all[k] = &login{attempt: a, ends: time.Now().Add(loginTime)}
}

// take returns the login that state belongs to. That works once.
func (l *logins) take(p domain.AIProvider, state string) (loginKey, ai.Attempt, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for k, v := range l.all {
		if k.provider == p && !v.taken && time.Now().Before(v.ends) && subtle.ConstantTimeCompare([]byte(v.attempt.State), []byte(state)) == 1 {
			v.taken = true
			return k, v.attempt, true
		}
	}
	return loginKey{}, ai.Attempt{}, false
}

func (l *logins) fail(k loginKey, problem string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if v := l.all[k]; v != nil && v.taken { // not if the person has started again
		v.problem = problem
	}
}

func (l *logins) drop(user uint64, p domain.AIProvider) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.all, loginKey{user, p})
}

func (l *logins) state(user uint64, p domain.AIProvider) *LoginState {
	l.mu.Lock()
	defer l.mu.Unlock()
	v := l.all[loginKey{user, p}]
	if v == nil || time.Now().After(v.ends) {
		return nil
	}
	return &LoginState{Waiting: v.problem == "", Problem: v.problem}
}

func (e *Engine) loginClient(p domain.AIProvider) (ai.Login, error) {
	client, err := e.client(p)
	if err != nil {
		return nil, err
	}
	login, ok := client.(ai.Login)
	if !ok {
		return nil, domain.NotFound("login")
	}
	return login, nil
}

// StartLogin returns the page at the provider where the person logs in. It leads
// back to path at origin, which is where they have opened the app. another: with a
// different account than before.
func (e *Engine) StartLogin(ctx context.Context, user domain.User, p domain.AIProvider, origin, path string, another bool) (string, error) {
	client, err := e.loginClient(p)
	if err != nil {
		return "", err
	}
	a := ai.Attempt{State: random(), Verifier: random(), Nonce: random()}
	if a.Callback, err = callback(p, origin, path); err != nil {
		return "", err
	}
	if p == domain.AIChatGPT {
		r, err := e.store.AIRegistration(ctx, user.ID, p)
		if err != nil {
			return "", err
		}
		if another {
			r = service.AIRegistration{HostID: r.HostID}
		}
		a.Registration = ai.Registration(r)
	}
	e.logins.start(loginKey{user.ID, p}, a)
	return client.LoginURL(a), nil
}

func random() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // it never fails
	return base64.RawURLEncoding.EncodeToString(b)
}

// callback is where a login leads back to. The code in it must not travel over a
// network without encryption, and ChatGPT only accepts 127.0.0.1.
func callback(p domain.AIProvider, origin, path string) (string, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return "", domain.Conflict("a login can only be started from the page of the app")
	}
	ip := net.ParseIP(u.Hostname())
	local := u.Scheme == "http" && (u.Hostname() == "localhost" || ip != nil && ip.IsLoopback())
	switch {
	case p == domain.AIChatGPT && !local:
		return "", domain.Conflict("a login with ChatGPT only works on the computer that runs the app; open it at http://localhost")
	case !local && u.Scheme != "https":
		return "", domain.Conflict("a login only works at http://localhost or with https; use an API key instead")
	}
	out := url.URL{Scheme: u.Scheme, Host: u.Host, Path: path}
	if p == domain.AIChatGPT {
		out.Host = "127.0.0.1"
		if port := u.Port(); port != "" {
			out.Host += ":" + port
		}
	}
	return out.String(), nil
}

// CancelLogin forgets a login that was started.
func (e *Engine) CancelLogin(user domain.User, p domain.AIProvider) { e.logins.drop(user.ID, p) }

// FinishLogin handles the answer of the provider's page. It is not known who sent
// it, but only the browser that was sent to that page can know its state. problem
// is for the person; it is empty if the login has worked.
func (e *Engine) FinishLogin(ctx context.Context, ip string, p domain.AIProvider, answer url.Values) (problem string) {
	client, err := e.loginClient(p)
	if err != nil {
		return "This page does not exist."
	}
	key, attempt, ok := e.logins.take(p, answer.Get("state"))
	if !ok {
		return "This login was canceled, or it took too long. Start it again in the app."
	}
	// The code works once, so the login is finished even if the browser goes away.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), renewTime)
	defer cancel()
	s, err := client.Finish(ctx, attempt, answer)
	if err == nil {
		err = e.saveLogin(ctx, key, ip, attempt, s)
	}
	if err == nil {
		e.logins.drop(key.user, p)
		return ""
	}
	var known *ai.Error
	if !errors.As(err, &known) {
		e.logger.ErrorContext(ctx, "login at ai provider failed", "provider", p, "error", err)
		known = &ai.Error{Message: "The login could not be saved because of an internal error; the log of the app has the details."}
	}
	e.logins.fail(key, known.Message)
	return known.Message
}

func (e *Engine) saveLogin(ctx context.Context, k loginKey, ip string, a ai.Attempt, s ai.Session) error {
	if k.provider == domain.AIChatGPT {
		r := service.AIRegistration{HostID: a.Registration.HostID, ClientID: s.ClientID, Subject: s.Subject, Account: s.Account}
		if err := e.store.SaveAIRegistration(ctx, k.user, k.provider, r); err != nil {
			return err
		}
	}
	b, err := json.Marshal(credential{Login: &s})
	if err != nil {
		return fmt.Errorf("encode login: %w", err)
	}
	return e.store.SaveAIConnection(ctx, k.user, ip, domain.AIConnection{Provider: k.provider, Method: domain.AIMethodLogin, Account: s.Account}, b)
}

// token returns what a request to the provider is signed with. A login that ends
// soon is renewed first.
func (e *Engine) token(ctx context.Context, userID uint64, p domain.AIProvider) (string, error) {
	c, err := e.credential(ctx, userID, p)
	switch {
	case err != nil:
		return "", err
	case !endsSoon(c.Login):
		return tokenOf(c), nil
	}
	client, err := e.loginClient(p)
	if err != nil {
		return "", err
	}

	// The provider gives out the next refresh token only once, so nothing may run
	// at the same time or stop in between.
	e.renewing.Lock()
	defer e.renewing.Unlock()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), renewTime)
	defer cancel()
	if c, err = e.credential(ctx, userID, p); err != nil {
		return "", err
	}
	if !endsSoon(c.Login) { // someone else has just done it
		return tokenOf(c), nil
	}
	s, err := client.Renew(ctx, *c.Login)
	var problem *ai.Error
	switch {
	case errors.As(err, &problem) && problem.Kind == ai.KeyRejected:
		if err := e.store.DeleteAIConnection(ctx, userID, "", p); err != nil {
			return "", err
		}
		return "", problem
	case err != nil && time.Until(c.Login.Expires) > time.Minute:
		e.logger.WarnContext(ctx, "login at ai provider not renewed yet", "provider", p, "error", err)
		return c.Login.Token, nil
	case err != nil:
		return "", err
	}
	b, err := json.Marshal(credential{Login: &s})
	if err != nil {
		return "", fmt.Errorf("encode login: %w", err)
	}
	return s.Token, e.store.RenewAICredential(ctx, userID, p, b)
}

func endsSoon(s *ai.Session) bool {
	return s != nil && !s.Expires.IsZero() && time.Until(s.Expires) < renewBefore
}

func tokenOf(c credential) string {
	if c.Login != nil {
		return c.Login.Token
	}
	return c.Key
}
