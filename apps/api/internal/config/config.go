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
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Env is the deployment environment. It selects secure defaults.
type Env string

// Supported environments.
const (
	EnvDevelopment Env = "development"
	EnvProduction  Env = "production"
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
	)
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
