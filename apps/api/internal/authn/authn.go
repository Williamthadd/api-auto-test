// Package authn authenticates users of the application itself (not the
// auth profiles used against test targets).
package authn

import (
	"net/http"
)

// Identity is an authenticated principal as asserted by an Authenticator.
type Identity struct {
	Subject string // stable id, stored as users.external_sub
	Email   string
	Name    string
	IsAdmin bool
}

// Authenticator extracts an Identity from a request. Implementations return
// domain.ErrUnauthenticated (wrapped or not) when credentials are missing or invalid.
type Authenticator interface {
	Authenticate(r *http.Request) (Identity, error)
}

// DevIdentity is the fixed local user of AUTH_MODE=dev.
var DevIdentity = Identity{Subject: "dev-user", Email: "dev@localhost", Name: "Developer", IsAdmin: true}

// Dev authenticates every request as DevIdentity. Config refuses this mode
// when APP_ENV=production.
type Dev struct{}

// Authenticate implements Authenticator.
func (Dev) Authenticate(*http.Request) (Identity, error) { return DevIdentity, nil }
