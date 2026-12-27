// Package config loads process configuration from environment variables.
//
// All configuration is read from the environment (12-factor). Local
// development reads values from the repo-root .env file, which the Makefile
// and scripts/ source before starting a process; see .env.example.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/secrets"
)

// Env is the deployment environment. It selects secure defaults.
type Env string

// Supported environments.
const (
	EnvDevelopment Env = "development"
	EnvProduction  Env = "production"
)

// Authentication modes for the app itself.
const (
	AuthModeDev  = "dev"  // fixed local user and workspace; refused in production
	AuthModeOIDC = "oidc" // JWTs from an OIDC provider (phase 8)
)

// Log output formats.
const (
	LogFormatText = "text"
	LogFormatJSON = "json"
)

// Config is the fully validated process configuration.
type Config struct {
	Env                 Env
	HTTPAddr            string
	LogLevel            slog.Level
	LogFormat           string
	MySQLDSN            string
	RedisURL            string
	CORSAllowedOrigins  []string
	MaxRequestBodyBytes int64
	ShutdownTimeout     time.Duration
	AuthMode            string
	// Keyring encrypts secrets and dataset contents at rest. Key material is
	// never logged.
	Keyring *secrets.Keyring
	Limits  domain.Limits
	// RateLimitRPS / RateLimitBurst bound API requests per user.
	RateLimitRPS   float64
	RateLimitBurst int

	// Run execution and safety policy.
	AllowPrivateTargets bool     // ALLOW_PRIVATE_TARGETS: let runs hit private/loopback addresses
	RequireAllowlist    bool     // REQUIRE_TARGET_ALLOWLIST: target hosts must be verified
	RunsDisabled        bool     // RUNS_DISABLED: global kill switch
	GuardBlockedCIDRs   []string // GUARD_BLOCKED_CIDRS: extra ranges (e.g. cluster networks)
	K6Binary            string   // K6_BIN
	// LoopbackTargetHost (LOOPBACK_TARGET_HOST) is the machine that "localhost"
	// and "127.0.0.1" mean in a target URL. Empty: the worker's own machine. A
	// containerized worker sets it to the Docker host.
	LoopbackTargetHost string
	EngineDir          string // ENGINE_DIR: k6/engine scripts copied into each run dir
	WorkDir            string // RUN_WORK_DIR: parent of per-run temp dirs
	WorkerLoadSlots    int    // concurrent load runs per worker
	WorkerDebugSlots   int    // concurrent debug sends per worker
	WorkerFlowSlots    int    // concurrent automation flow runs per worker
	DebugTimeout       time.Duration
	MaxRunDuration     time.Duration

	// AITestProviderURL (AI_TEST_PROVIDER_URL) sends the AI chat to a fake
	// provider instead of the real ones, to test the app. Keys go there too.
	AITestProviderURL string
}

// IsProduction reports whether the process runs with production defaults.
func (c Config) IsProduction() bool { return c.Env == EnvProduction }

// LogValue implements slog.LogValuer. Connection strings are deliberately
// omitted because they may carry credentials.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("env", string(c.Env)),
		slog.String("http_addr", c.HTTPAddr),
		slog.String("log_level", c.LogLevel.String()),
		slog.String("log_format", c.LogFormat),
		slog.Any("cors_allowed_origins", c.CORSAllowedOrigins),
		slog.Int64("max_request_body_bytes", c.MaxRequestBodyBytes),
		slog.String("auth_mode", c.AuthMode),
		slog.Int("encryption_key_version", int(c.keyVersion())),
		slog.Int("max_dataset_bytes", c.Limits.MaxDatasetBytes),
		slog.Int("max_script_bytes", c.Limits.MaxScriptBytes),
		slog.Float64("rate_limit_rps", c.RateLimitRPS),
		slog.Bool("allow_private_targets", c.AllowPrivateTargets),
		slog.Bool("require_allowlist", c.RequireAllowlist),
		slog.Bool("runs_disabled", c.RunsDisabled),
		slog.String("k6_bin", c.K6Binary),
	)
}

func (c Config) keyVersion() uint16 {
	if c.Keyring == nil {
		return 0
	}
	return c.Keyring.CurrentVersion()
}

// Load reads configuration from the process environment.
func Load() (Config, error) {
	return FromLookup(os.LookupEnv)
}

// LookupFunc matches os.LookupEnv so tests can inject an environment.
type LookupFunc func(key string) (string, bool)

// FromLookup builds and validates a Config using lookup to read variables.
// All validation errors are reported together.
func FromLookup(lookup LookupFunc) (Config, error) {
	get := func(key string) string {
		v, _ := lookup(key)
		return strings.TrimSpace(v)
	}

	var errs []error
	cfg := Config{}

	switch env := Env(strings.ToLower(get("APP_ENV"))); env {
	case "", EnvDevelopment:
		cfg.Env = EnvDevelopment
	case EnvProduction:
		cfg.Env = EnvProduction
	default:
		errs = append(errs, fmt.Errorf("APP_ENV: must be %q or %q, got %q", EnvDevelopment, EnvProduction, env))
		cfg.Env = EnvDevelopment
	}
	prod := cfg.Env == EnvProduction

	// Bind to loopback in development so the dev API is not exposed on the LAN.
	cfg.HTTPAddr = orDefault(get("HTTP_ADDR"), pick(prod, ":8080", "127.0.0.1:8088"))

	level, err := parseLogLevel(orDefault(get("LOG_LEVEL"), "info"))
	if err != nil {
		errs = append(errs, err)
	}
	cfg.LogLevel = level

	cfg.LogFormat = strings.ToLower(orDefault(get("LOG_FORMAT"), pick(prod, LogFormatJSON, LogFormatText)))
	if cfg.LogFormat != LogFormatText && cfg.LogFormat != LogFormatJSON {
		errs = append(errs, fmt.Errorf("LOG_FORMAT: must be %q or %q, got %q", LogFormatText, LogFormatJSON, cfg.LogFormat))
	}

	cfg.MySQLDSN = get("MYSQL_DSN")
	if cfg.MySQLDSN == "" {
		errs = append(errs, errors.New("MYSQL_DSN: required (see .env.example)"))
	}

	// Required, not defaulted: a default of :6379 could silently share another
	// project's local Redis.
	cfg.RedisURL = get("REDIS_URL")
	if cfg.RedisURL == "" {
		errs = append(errs, errors.New("REDIS_URL: required (see .env.example)"))
	}

	origins, err := parseOrigins(get("CORS_ALLOWED_ORIGINS"), pick(prod, "", "http://localhost:5173,http://127.0.0.1:5173"))
	if err != nil {
		errs = append(errs, err)
	}
	cfg.CORSAllowedOrigins = origins

	cfg.MaxRequestBodyBytes, err = parsePositiveInt(get("MAX_REQUEST_BODY_BYTES"), "MAX_REQUEST_BODY_BYTES", 8<<20)
	if err != nil {
		errs = append(errs, err)
	}

	cfg.ShutdownTimeout, err = parseDuration(get("SHUTDOWN_TIMEOUT"), "SHUTDOWN_TIMEOUT", 15*time.Second)
	if err != nil {
		errs = append(errs, err)
	}

	cfg.AuthMode = strings.ToLower(orDefault(get("AUTH_MODE"), pick(prod, AuthModeOIDC, AuthModeDev)))
	switch {
	case cfg.AuthMode == AuthModeDev && prod:
		errs = append(errs, errors.New("AUTH_MODE: dev mode is not allowed when APP_ENV=production"))
	case cfg.AuthMode != AuthModeDev && cfg.AuthMode != AuthModeOIDC:
		errs = append(errs, fmt.Errorf("AUTH_MODE: must be %q or %q, got %q", AuthModeDev, AuthModeOIDC, cfg.AuthMode))
	}

	var keyVersion uint16
	if kv, err := parsePositiveInt(get("APP_ENCRYPTION_KEY_VERSION"), "APP_ENCRYPTION_KEY_VERSION", 1); err != nil {
		errs = append(errs, err)
	} else if kv > math.MaxUint16 {
		errs = append(errs, fmt.Errorf("APP_ENCRYPTION_KEY_VERSION: must be at most %d", math.MaxUint16))
	} else {
		keyVersion = uint16(kv) //nolint:gosec // bounded by the check above
	}
	if key := get("APP_ENCRYPTION_KEY"); keyVersion == 0 {
		// version invalid; already reported
	} else if key == "" {
		errs = append(errs, errors.New("APP_ENCRYPTION_KEY: required; generate one with `openssl rand -base64 32` (`make env` does this)"))
	} else if kr, kerr := secrets.ParseKeyring(key, keyVersion, get("APP_ENCRYPTION_PREVIOUS_KEYS")); kerr != nil {
		errs = append(errs, fmt.Errorf("APP_ENCRYPTION_KEY / APP_ENCRYPTION_PREVIOUS_KEYS: %w", kerr))
	} else {
		cfg.Keyring = kr
	}

	cfg.Limits = domain.DefaultLimits()
	for _, l := range []struct {
		name string
		dst  *int
		max  int64
	}{
		{"MAX_DATASET_BYTES", &cfg.Limits.MaxDatasetBytes, 16<<20 - 1024}, // MEDIUMBLOB minus GCM overhead margin
		{"MAX_SCRIPT_BYTES", &cfg.Limits.MaxScriptBytes, 4 << 20},
		{"MAX_STORED_BODY_BYTES", &cfg.Limits.MaxStoredBodyBytes, 8 << 20},
		{"MAX_WS_PAYLOAD_BYTES", &cfg.Limits.MaxWSPayloadBytes, 4 << 20},
		{"MAX_DEBUG_BODY_BYTES", &cfg.Limits.MaxDebugBodyBytes, 4 << 20},
		{"MAX_DEBUG_BINARY_BYTES", &cfg.Limits.MaxDebugBinaryBytes, 8 << 20}, // its base64 fits one console line
		{"MAX_RUN_LOG_LINES", &cfg.Limits.MaxRunLogLines, 100_000},
	} {
		n, err := parsePositiveInt(get(l.name), l.name, int64(*l.dst))
		if err == nil && n > l.max {
			err = fmt.Errorf("%s: must be at most %d", l.name, l.max)
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		*l.dst = int(n)
	}

	rps, err := parsePositiveInt(get("RATE_LIMIT_RPS"), "RATE_LIMIT_RPS", 20)
	if err != nil {
		errs = append(errs, err)
	}
	cfg.RateLimitRPS = float64(rps)
	burst, err := parsePositiveInt(get("RATE_LIMIT_BURST"), "RATE_LIMIT_BURST", 60)
	if err == nil && burst > 100_000 {
		err = errors.New("RATE_LIMIT_BURST: must be at most 100000")
	}
	if err != nil {
		errs = append(errs, err)
	}
	cfg.RateLimitBurst = int(burst)

	boolVar := func(name string, def bool) bool {
		v := strings.ToLower(get(name))
		switch v {
		case "":
			return def
		case "1", "true", "yes", "on":
			return true
		case "0", "false", "no", "off":
			return false
		}
		errs = append(errs, fmt.Errorf("%s: must be true or false, got %q", name, v))
		return def
	}
	cfg.AllowPrivateTargets = boolVar("ALLOW_PRIVATE_TARGETS", !prod)
	cfg.RequireAllowlist = boolVar("REQUIRE_TARGET_ALLOWLIST", prod)
	cfg.RunsDisabled = boolVar("RUNS_DISABLED", false)
	if raw := get("GUARD_BLOCKED_CIDRS"); raw != "" {
		for c := range strings.SplitSeq(raw, ",") {
			c = strings.TrimSpace(c)
			if c == "" {
				continue
			}
			if _, err := netip.ParsePrefix(c); err != nil {
				errs = append(errs, fmt.Errorf("GUARD_BLOCKED_CIDRS: %q is not a CIDR", c))
				continue
			}
			cfg.GuardBlockedCIDRs = append(cfg.GuardBlockedCIDRs, c)
		}
	}
	cfg.K6Binary = orDefault(get("K6_BIN"), "k6")
	cfg.LoopbackTargetHost = get("LOOPBACK_TARGET_HOST")
	cfg.EngineDir = orDefault(get("ENGINE_DIR"), "k6/engine")
	cfg.WorkDir = orDefault(get("RUN_WORK_DIR"), filepath.Join(os.TempDir(), "aat-runs"))
	for _, n := range []struct {
		name string
		dst  *int
		def  int64
		max  int64
	}{
		{"WORKER_LOAD_SLOTS", &cfg.WorkerLoadSlots, 5, 64},
		{"WORKER_DEBUG_SLOTS", &cfg.WorkerDebugSlots, 4, 64},
		{"WORKER_FLOW_SLOTS", &cfg.WorkerFlowSlots, 3, 64},
	} {
		v, err := parsePositiveInt(get(n.name), n.name, n.def)
		if err == nil && v > n.max {
			err = fmt.Errorf("%s: must be at most %d", n.name, n.max)
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		*n.dst = int(v)
	}
	cfg.DebugTimeout, err = parseDuration(get("DEBUG_TIMEOUT"), "DEBUG_TIMEOUT", 30*time.Second)
	if err != nil {
		errs = append(errs, err)
	}
	cfg.MaxRunDuration, err = parseDuration(get("MAX_RUN_DURATION"), "MAX_RUN_DURATION", 170*time.Hour)
	if err != nil {
		errs = append(errs, err)
	}

	if cfg.AITestProviderURL = strings.TrimSuffix(get("AI_TEST_PROVIDER_URL"), "/"); cfg.AITestProviderURL != "" {
		u, err := url.Parse(cfg.AITestProviderURL)
		switch {
		case prod:
			errs = append(errs, errors.New("AI_TEST_PROVIDER_URL: is not allowed when APP_ENV=production"))
		case err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil:
			errs = append(errs, errors.New("AI_TEST_PROVIDER_URL: must be an http(s) URL without a login"))
		}
	}

	if len(errs) > 0 {
		return Config{}, fmt.Errorf("invalid configuration: %w", errors.Join(errs...))
	}
	return cfg, nil
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func pick(cond bool, ifTrue, ifFalse string) string {
	if cond {
		return ifTrue
	}
	return ifFalse
}

func parseLogLevel(s string) (slog.Level, error) {
	var l slog.Level
	if err := l.UnmarshalText([]byte(s)); err != nil {
		return slog.LevelInfo, fmt.Errorf("LOG_LEVEL: must be debug, info, warn or error, got %q", s)
	}
	return l, nil
}

func parsePositiveInt(s, name string, def int64) (int64, error) {
	if s == "" {
		return def, nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return def, fmt.Errorf("%s: must be a positive integer, got %q", name, s)
	}
	return n, nil
}

func parseDuration(s, name string, def time.Duration) (time.Duration, error) {
	if s == "" {
		return def, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return def, fmt.Errorf("%s: must be a positive duration such as 15s, got %q", name, s)
	}
	return d, nil
}

// parseOrigins parses a comma-separated list of exact origins
// (scheme://host[:port]). Wildcards are rejected because the API allows
// credentials, which browsers forbid with "*".
func parseOrigins(raw, def string) ([]string, error) {
	if raw == "" {
		raw = def
	}
	origins := []string{}
	for part := range strings.SplitSeq(raw, ",") {
		o := strings.TrimSpace(part)
		if o == "" {
			continue
		}
		u, err := url.Parse(o)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
			strings.Contains(u.Host, "*") || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			return nil, fmt.Errorf("CORS_ALLOWED_ORIGINS: %q is not an exact origin like https://app.example.com", o)
		}
		origins = append(origins, u.Scheme+"://"+u.Host)
	}
	return origins, nil
}
