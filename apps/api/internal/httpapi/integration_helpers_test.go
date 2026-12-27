package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/williamthadd/api-auto-test/apps/api/internal/authn"
	"github.com/williamthadd/api-auto-test/apps/api/internal/config"
	"github.com/williamthadd/api-auto-test/apps/api/internal/database"
	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/repository"
	"github.com/williamthadd/api-auto-test/apps/api/internal/secrets"
	"github.com/williamthadd/api-auto-test/apps/api/internal/service"
	"github.com/williamthadd/api-auto-test/apps/api/internal/testutil"
)

// headerAuth authenticates as the user named in X-Test-User; names starting
// with "admin" are administrators. Test-only.
type headerAuth struct{}

func (headerAuth) Authenticate(r *http.Request) (authn.Identity, error) {
	sub := r.Header.Get("X-Test-User")
	if sub == "" {
		return authn.Identity{}, domain.ErrUnauthenticated
	}
	return authn.Identity{Subject: "sub-" + sub, Email: sub + "@example.test", Name: sub, IsAdmin: strings.HasPrefix(sub, "admin")}, nil
}

type testAPI struct {
	t       *testing.T
	handler http.Handler
	db      *sql.DB
	svc     *service.Service
	keyring *secrets.Keyring
	dsn     string

	mu     sync.Mutex
	bodies []string // every response body, for leak checks
}

const testDatasetLimit = 4096

func newKeyring(t *testing.T, current uint16, keys map[uint16]string) *secrets.Keyring {
	t.Helper()
	raw := map[uint16][]byte{}
	for v, k := range keys {
		raw[v] = []byte(k)
	}
	kr, err := secrets.NewKeyring(current, raw)
	if err != nil {
		t.Fatal(err)
	}
	return kr
}

// newTestAPI migrates a fresh database and mounts the full API. extend can add to it.
func newTestAPI(t *testing.T, extend ...func(*Deps)) *testAPI {
	t.Helper()
	dsn := testutil.FreshMySQL(t)
	mg, err := database.NewMigrator(dsn, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := mg.Up(); err != nil {
		t.Fatal(err)
	}
	_ = mg.Close()

	db, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	kr := newKeyring(t, 1, map[uint16]string{1: strings.Repeat("k", 32)})
	limits := domain.DefaultLimits()
	limits.MaxDatasetBytes = testDatasetLimit
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := service.New(repository.NewStore(db), kr, limits, logger)

	deps := Deps{
		Config: config.Config{
			Env: config.EnvDevelopment, MaxRequestBodyBytes: 1 << 20,
			RateLimitRPS: 10_000, RateLimitBurst: 10_000,
		},
		Logger:        logger,
		Service:       svc,
		Authenticator: headerAuth{},
	}
	for _, f := range extend {
		f(&deps)
	}
	return &testAPI{t: t, handler: NewRouter(deps), db: db, svc: svc, keyring: kr, dsn: dsn}
}

type resp struct {
	t    *testing.T
	Code int
	Body []byte
}

func (r resp) decode(dst any) {
	r.t.Helper()
	if err := json.Unmarshal(r.Body, dst); err != nil {
		r.t.Fatalf("decode %s: %v", r.Body, err)
	}
}

// expect fails the test unless the status matches.
func (r resp) expect(code int) resp {
	r.t.Helper()
	if r.Code != code {
		r.t.Fatalf("status = %d, want %d; body: %s", r.Code, code, r.Body)
	}
	return r
}

func (r resp) errorBody() ErrorDetail {
	r.t.Helper()
	var b ErrorBody
	r.decode(&b)
	return b.Error
}

func (r resp) fieldNames() []string {
	var names []string
	for _, f := range r.errorBody().Fields {
		names = append(names, f.Field)
	}
	return names
}

func (api *testAPI) send(req *http.Request) resp {
	api.t.Helper()
	rec := httptest.NewRecorder()
	api.handler.ServeHTTP(rec, req)
	api.mu.Lock()
	api.bodies = append(api.bodies, rec.Body.String())
	api.mu.Unlock()
	return resp{t: api.t, Code: rec.Code, Body: rec.Body.Bytes()}
}

// do sends a JSON request as user. body may be nil, a string (raw JSON) or a value.
func (api *testAPI) do(user, method, path string, body any) resp {
	api.t.Helper()
	var r io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		r = strings.NewReader(b)
	default:
		buf, err := json.Marshal(b)
		if err != nil {
			api.t.Fatal(err)
		}
		r = bytes.NewReader(buf)
	}
	req := httptest.NewRequestWithContext(context.Background(), method, "/api/v1"+path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if user != "" {
		req.Header.Set("X-Test-User", user)
	}
	return api.send(req)
}

func (api *testAPI) upload(user, path string, fields map[string]string, fileName string, content []byte) resp {
	api.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		_ = mw.WriteField(k, v)
	}
	if fileName != "" {
		fw, err := mw.CreateFormFile("file", fileName)
		if err != nil {
			api.t.Fatal(err)
		}
		_, _ = fw.Write(content)
	}
	_ = mw.Close()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/v1"+path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Test-User", user)
	return api.send(req)
}

// workspace creates a workspace owned by user and returns its path prefix.
func (api *testAPI) workspace(user, name string) (uint64, string) {
	api.t.Helper()
	var w domain.Workspace
	api.do(user, http.MethodPost, "/workspaces", map[string]string{"name": name}).expect(http.StatusCreated).decode(&w)
	return w.ID, fmt.Sprintf("/workspaces/%d", w.ID)
}

// create POSTs body and decodes the 201 response into a struct with an ID.
func create[T any](api *testAPI, user, path string, body any) T {
	api.t.Helper()
	var out T
	api.do(user, http.MethodPost, path, body).expect(http.StatusCreated).decode(&out)
	return out
}

func get[T any](api *testAPI, user, path string) T {
	api.t.Helper()
	var out T
	api.do(user, http.MethodGet, path, nil).expect(http.StatusOK).decode(&out)
	return out
}
