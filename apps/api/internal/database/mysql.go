// Package database opens MySQL connections and applies schema migrations.
package database

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/go-sql-driver/mysql"
)

// ParseDSN parses a go-sql-driver DSN and enforces the settings the
// application relies on: parsed DATETIME columns in UTC, utf8mb4, sane
// timeouts, and no multi-statement queries (limits SQL injection blast radius).
func ParseDSN(dsn string) (*mysql.Config, error) {
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		// The driver's parse errors do not echo the DSN, so credentials stay out of logs.
		return nil, fmt.Errorf("parse MySQL DSN: %w", err)
	}
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	cfg.MultiStatements = false
	// Report matched (not changed) rows so an UPDATE that sets identical values
	// is not mistaken for a missing row.
	cfg.ClientFoundRows = true
	// Charset is a driver option (SET NAMES), not a session variable.
	if err := cfg.Apply(mysql.Charset("utf8mb4", "utf8mb4_0900_ai_ci")); err != nil {
		return nil, fmt.Errorf("apply MySQL charset: %w", err)
	}
	// Unknown params are sent as `SET <name>=<value>` on connect.
	if cfg.Params == nil {
		cfg.Params = map[string]string{}
	}
	cfg.Params["time_zone"] = "'+00:00'"
	if cfg.Timeout == 0 {
		cfg.Timeout = 5 * time.Second
	}
	if cfg.ReadTimeout == 0 {
		cfg.ReadTimeout = 30 * time.Second
	}
	if cfg.WriteTimeout == 0 {
		cfg.WriteTimeout = 30 * time.Second
	}
	return cfg, nil
}

// Open returns a connection pool for dsn. It does not contact the server:
// availability is reported by readiness checks so the process can start (and
// report "not ready") while MySQL is still coming up.
func Open(dsn string) (*sql.DB, error) {
	cfg, err := ParseDSN(dsn)
	if err != nil {
		return nil, err
	}
	return openConfig(cfg)
}

func openConfig(cfg *mysql.Config) (*sql.DB, error) {
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return nil, fmt.Errorf("create MySQL connector: %w", err)
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(25)
	db.SetConnMaxLifetime(30 * time.Minute)
	db.SetConnMaxIdleTime(5 * time.Minute)
	return db, nil
}
