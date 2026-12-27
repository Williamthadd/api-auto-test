package config

import (
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"
)

func lookupFrom(m map[string]string) LookupFunc {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

const (
	testDSN   = "user:pass@tcp(127.0.0.1:3307)/aat"
	testRedis = "redis://127.0.0.1:6390/0"
	// 32 zero bytes; test-only.
	testKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
)

func TestFromLookup(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantErr []string // substrings that must all appear in the error
		check   func(t *testing.T, c Config)
	}{
		{
			name: "development defaults",
			env:  map[string]string{"MYSQL_DSN": testDSN, "REDIS_URL": testRedis, "APP_ENCRYPTION_KEY": testKey},
			check: func(t *testing.T, c Config) {
				if c.Env != EnvDevelopment || c.IsProduction() {
					t.Errorf("Env = %q, want development", c.Env)
				}
				if c.HTTPAddr != "127.0.0.1:8088" {
					t.Errorf("HTTPAddr = %q, want loopback default", c.HTTPAddr)
				}
				if c.LogFormat != LogFormatText || c.LogLevel != slog.LevelInfo {
					t.Errorf("log = %s/%s, want text/info", c.LogFormat, c.LogLevel)
				}
				if c.RedisURL != testRedis {
					t.Errorf("RedisURL = %q", c.RedisURL)
				}
				want := []string{"http://localhost:5173", "http://127.0.0.1:5173"}
				if !slices.Equal(c.CORSAllowedOrigins, want) {
					t.Errorf("CORSAllowedOrigins = %v, want %v", c.CORSAllowedOrigins, want)
				}
				if c.MaxRequestBodyBytes != 8<<20 || c.ShutdownTimeout != 15*time.Second {
					t.Errorf("limits = %d/%s", c.MaxRequestBodyBytes, c.ShutdownTimeout)
				}
			},
		},
		{
			name: "production defaults are locked down",
			env:  map[string]string{"APP_ENV": "Production", "MYSQL_DSN": testDSN, "REDIS_URL": testRedis, "APP_ENCRYPTION_KEY": testKey},
			check: func(t *testing.T, c Config) {
				if !c.IsProduction() {
					t.Fatalf("Env = %q, want production", c.Env)
				}
				if c.HTTPAddr != ":8080" || c.LogFormat != LogFormatJSON {
					t.Errorf("addr/format = %q/%q", c.HTTPAddr, c.LogFormat)
				}
				if len(c.CORSAllowedOrigins) != 0 {
					t.Errorf("CORSAllowedOrigins = %v, want none by default in production", c.CORSAllowedOrigins)
				}
			},
		},
		{
			name: "explicit values are trimmed and normalized",
			env: map[string]string{
				"MYSQL_DSN":              "  " + testDSN + " ",
				"REDIS_URL":              testRedis,
				"APP_ENCRYPTION_KEY":     testKey,
				"HTTP_ADDR":              ":9999",
				"LOG_LEVEL":              "DEBUG",
				"LOG_FORMAT":             "JSON",
				"CORS_ALLOWED_ORIGINS":   " https://app.example.com/ , http://localhost:3000,,",
				"MAX_REQUEST_BODY_BYTES": "1024",
				"SHUTDOWN_TIMEOUT":       "3s",
			},
			check: func(t *testing.T, c Config) {
				if c.MySQLDSN != testDSN || c.HTTPAddr != ":9999" {
					t.Errorf("dsn/addr = %q/%q", c.MySQLDSN, c.HTTPAddr)
				}
				if c.LogLevel != slog.LevelDebug || c.LogFormat != LogFormatJSON {
					t.Errorf("log = %s/%s", c.LogFormat, c.LogLevel)
				}
				want := []string{"https://app.example.com", "http://localhost:3000"}
				if !slices.Equal(c.CORSAllowedOrigins, want) {
					t.Errorf("CORSAllowedOrigins = %v, want %v", c.CORSAllowedOrigins, want)
				}
				if c.MaxRequestBodyBytes != 1024 || c.ShutdownTimeout != 3*time.Second {
					t.Errorf("limits = %d/%s", c.MaxRequestBodyBytes, c.ShutdownTimeout)
				}
			},
		},
		{
			name: "keyring, auth mode, limits and rate limit",
			env: map[string]string{
				"MYSQL_DSN": testDSN, "REDIS_URL": testRedis,
				"APP_ENCRYPTION_KEY":           "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=",
				"APP_ENCRYPTION_KEY_VERSION":   "2",
				"APP_ENCRYPTION_PREVIOUS_KEYS": "1:" + testKey,
				"MAX_DATASET_BYTES":            "1048576",
				"RATE_LIMIT_RPS":               "5",
				"RATE_LIMIT_BURST":             "10",
			},
			check: func(t *testing.T, c Config) {
				if c.Keyring == nil || c.Keyring.CurrentVersion() != 2 {
					t.Fatalf("keyring = %+v", c.Keyring)
				}
				if c.AuthMode != AuthModeDev || c.Limits.MaxDatasetBytes != 1<<20 || c.Limits.MaxScriptBytes != 256<<10 {
					t.Errorf("auth=%s limits=%+v", c.AuthMode, c.Limits)
				}
				if c.RateLimitRPS != 5 || c.RateLimitBurst != 10 {
					t.Errorf("rate = %v/%d", c.RateLimitRPS, c.RateLimitBurst)
				}
			},
		},
		{
			name: "run policy defaults follow APP_ENV",
			env:  map[string]string{"APP_ENV": "production", "MYSQL_DSN": testDSN, "REDIS_URL": testRedis, "APP_ENCRYPTION_KEY": testKey},
			check: func(t *testing.T, c Config) {
				if c.AllowPrivateTargets || !c.RequireAllowlist || c.RunsDisabled {
					t.Errorf("production policy = private %v allowlist %v disabled %v", c.AllowPrivateTargets, c.RequireAllowlist, c.RunsDisabled)
				}
				if c.WorkerLoadSlots != 5 || c.WorkerDebugSlots != 4 || c.DebugTimeout != 30*time.Second || c.K6Binary != "k6" {
					t.Errorf("worker defaults = %+v", c)
				}
				if c.Limits.MaxDebugBodyBytes != 256<<10 || c.Limits.MaxDebugBinaryBytes != 4<<20 || c.Limits.MaxRunLogLines != 2000 {
					t.Errorf("limits = %+v", c.Limits)
				}
			},
		},
		{
			name: "run policy overrides",
			env: map[string]string{"MYSQL_DSN": testDSN, "REDIS_URL": testRedis, "APP_ENCRYPTION_KEY": testKey,
				"ALLOW_PRIVATE_TARGETS": "false", "RUNS_DISABLED": "yes", "GUARD_BLOCKED_CIDRS": "10.96.0.0/12, 100.64.0.0/10", "K6_BIN": "/opt/k6"},
			check: func(t *testing.T, c Config) {
				if c.AllowPrivateTargets || c.RequireAllowlist || !c.RunsDisabled || len(c.GuardBlockedCIDRs) != 2 || c.K6Binary != "/opt/k6" {
					t.Errorf("overrides = %+v", c)
				}
			},
		},
		{
			name:    "invalid run policy values",
			env:     map[string]string{"MYSQL_DSN": testDSN, "REDIS_URL": testRedis, "APP_ENCRYPTION_KEY": testKey, "RUNS_DISABLED": "maybe", "GUARD_BLOCKED_CIDRS": "10.0.0.0/33", "WORKER_LOAD_SLOTS": "1000"},
			wantErr: []string{"RUNS_DISABLED", "GUARD_BLOCKED_CIDRS", "WORKER_LOAD_SLOTS"},
		},
		{
			name: "test provider of the AI chat",
			env:  map[string]string{"MYSQL_DSN": testDSN, "REDIS_URL": testRedis, "APP_ENCRYPTION_KEY": testKey, "AI_TEST_PROVIDER_URL": "http://127.0.0.1:9000/"},
			check: func(t *testing.T, c Config) {
				if c.AITestProviderURL != "http://127.0.0.1:9000" {
					t.Errorf("url = %q", c.AITestProviderURL)
				}
			},
		},
		{
			name:    "test provider refused in production",
			env:     map[string]string{"APP_ENV": "production", "MYSQL_DSN": testDSN, "REDIS_URL": testRedis, "APP_ENCRYPTION_KEY": testKey, "AI_TEST_PROVIDER_URL": "http://127.0.0.1:9000"},
			wantErr: []string{"AI_TEST_PROVIDER_URL: is not allowed"},
		},
		{
			name:    "test provider that is not a URL",
			env:     map[string]string{"MYSQL_DSN": testDSN, "REDIS_URL": testRedis, "APP_ENCRYPTION_KEY": testKey, "AI_TEST_PROVIDER_URL": "127.0.0.1:9000"},
			wantErr: []string{"AI_TEST_PROVIDER_URL: must be"},
		},
		{
			name:    "dev auth refused in production",
			env:     map[string]string{"APP_ENV": "production", "AUTH_MODE": "dev", "MYSQL_DSN": testDSN, "REDIS_URL": testRedis, "APP_ENCRYPTION_KEY": testKey},
			wantErr: []string{"AUTH_MODE: dev mode is not allowed"},
		},
		{
			name:    "unknown auth mode",
			env:     map[string]string{"AUTH_MODE": "magic", "MYSQL_DSN": testDSN, "REDIS_URL": testRedis, "APP_ENCRYPTION_KEY": testKey},
			wantErr: []string{"AUTH_MODE"},
		},
		{
			name:    "missing encryption key",
			env:     map[string]string{"MYSQL_DSN": testDSN, "REDIS_URL": testRedis},
			wantErr: []string{"APP_ENCRYPTION_KEY: required"},
		},
		{
			name:    "short encryption key",
			env:     map[string]string{"MYSQL_DSN": testDSN, "REDIS_URL": testRedis, "APP_ENCRYPTION_KEY": "c2hvcnQ="},
			wantErr: []string{"APP_ENCRYPTION_KEY", "32 bytes"},
		},
		{
			name:    "limits above maximum",
			env:     map[string]string{"MYSQL_DSN": testDSN, "REDIS_URL": testRedis, "APP_ENCRYPTION_KEY": testKey, "MAX_DATASET_BYTES": "999999999", "RATE_LIMIT_RPS": "0"},
			wantErr: []string{"MAX_DATASET_BYTES", "RATE_LIMIT_RPS"},
		},
		{
			name:    "missing DSN",
			env:     map[string]string{},
			wantErr: []string{"MYSQL_DSN: required", "REDIS_URL: required"},
		},
		{
			name: "all invalid values reported together",
			env: map[string]string{
				"APP_ENV":                "staging",
				"LOG_LEVEL":              "verbose",
				"LOG_FORMAT":             "xml",
				"MAX_REQUEST_BODY_BYTES": "-1",
				"SHUTDOWN_TIMEOUT":       "soon",
			},
			wantErr: []string{"APP_ENV", "LOG_LEVEL", "LOG_FORMAT", "MYSQL_DSN", "MAX_REQUEST_BODY_BYTES", "SHUTDOWN_TIMEOUT"},
		},
		{
			name:    "wildcard origin rejected",
			env:     map[string]string{"MYSQL_DSN": testDSN, "REDIS_URL": testRedis, "APP_ENCRYPTION_KEY": testKey, "CORS_ALLOWED_ORIGINS": "*"},
			wantErr: []string{"CORS_ALLOWED_ORIGINS"},
		},
		{
			name:    "subdomain wildcard rejected",
			env:     map[string]string{"MYSQL_DSN": testDSN, "REDIS_URL": testRedis, "APP_ENCRYPTION_KEY": testKey, "CORS_ALLOWED_ORIGINS": "https://*.example.com"},
			wantErr: []string{"CORS_ALLOWED_ORIGINS"},
		},
		{
			name:    "origin with path rejected",
			env:     map[string]string{"MYSQL_DSN": testDSN, "REDIS_URL": testRedis, "APP_ENCRYPTION_KEY": testKey, "CORS_ALLOWED_ORIGINS": "https://example.com/app"},
			wantErr: []string{"CORS_ALLOWED_ORIGINS"},
		},
		{
			name:    "non-http scheme rejected",
			env:     map[string]string{"MYSQL_DSN": testDSN, "REDIS_URL": testRedis, "APP_ENCRYPTION_KEY": testKey, "CORS_ALLOWED_ORIGINS": "ftp://example.com"},
			wantErr: []string{"CORS_ALLOWED_ORIGINS"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := FromLookup(lookupFrom(tt.env))
			if len(tt.wantErr) > 0 {
				if err == nil {
					t.Fatalf("expected error containing %v, got nil", tt.wantErr)
				}
				for _, s := range tt.wantErr {
					if !strings.Contains(err.Error(), s) {
						t.Errorf("error %q does not mention %q", err, s)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			tt.check(t, cfg)
		})
	}
}

func TestLogValueOmitsConnectionStrings(t *testing.T) {
	cfg, err := FromLookup(lookupFrom(map[string]string{
		"MYSQL_DSN":          "user:super-secret@tcp(db:3306)/aat",
		"REDIS_URL":          "redis://:redis-secret@cache:6379/0",
		"APP_ENCRYPTION_KEY": testKey,
	}))
	if err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	slog.New(slog.NewTextHandler(&sb, nil)).Info("config", "config", cfg)
	out := sb.String()
	for _, secret := range []string{"super-secret", "redis-secret", testKey} {
		if strings.Contains(out, secret) {
			t.Errorf("log output leaks %q: %s", secret, out)
		}
	}
}
