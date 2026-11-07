// Package testutil provides helpers for integration tests that need real
// MySQL or Redis instances. Tests using them are skipped unless the matching
// AAT_TEST_* variable is set (see .env.example and `make test-integration`).
package testutil

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"os"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/redis/go-redis/v9"
)

// Environment variables that enable integration tests.
const (
	EnvMySQLDSN = "AAT_TEST_MYSQL_DSN" // server DSN with CREATE/DROP DATABASE rights, e.g. root:pw@tcp(127.0.0.1:3307)/
	EnvRedisURL = "AAT_TEST_REDIS_URL" // e.g. redis://127.0.0.1:6379/15
)

// RandomSuffix returns a short random hex string for unique test resource names.
func RandomSuffix(t testing.TB) string {
	t.Helper()
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("random suffix: %v", err)
	}
	return hex.EncodeToString(b)
}

// FreshMySQL creates an empty, uniquely named database, drops it when the test
// ends, and returns a DSN pointing at it. It skips the test when
// AAT_TEST_MYSQL_DSN is unset and fails it when the server is unreachable.
func FreshMySQL(t testing.TB) string {
	t.Helper()
	raw := os.Getenv(EnvMySQLDSN)
	if raw == "" {
		t.Skipf("%s not set; skipping MySQL integration test", EnvMySQLDSN)
	}
	cfg, err := mysql.ParseDSN(raw)
	if err != nil {
		t.Fatalf("parse %s: %v", EnvMySQLDSN, err)
	}
	cfg.DBName = ""

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	admin, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		t.Fatalf("open admin connection: %v", err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	if err := admin.PingContext(ctx); err != nil {
		t.Fatalf("MySQL at %s unreachable (is `make infra-up` running?): %v", cfg.Addr, err)
	}

	name := "aat_test_" + RandomSuffix(t)
	// Identifiers cannot be bound as parameters; name is generated above from hex only.
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE `"+name+"` CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci"); err != nil {
		t.Fatalf("create test database: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := admin.ExecContext(ctx, "DROP DATABASE IF EXISTS `"+name+"`"); err != nil {
			t.Errorf("drop test database %s: %v", name, err)
		}
	})

	cfg.DBName = name
	return cfg.FormatDSN()
}

// Redis returns a client for AAT_TEST_REDIS_URL, skipping the test when unset.
// Tests must use unique keys (see RandomSuffix) and delete them afterwards.
func Redis(t testing.TB) *redis.Client {
	t.Helper()
	raw := os.Getenv(EnvRedisURL)
	if raw == "" {
		t.Skipf("%s not set; skipping Redis integration test", EnvRedisURL)
	}
	opts, err := redis.ParseURL(raw)
	if err != nil {
		t.Fatalf("parse %s: %v", EnvRedisURL, err)
	}
	rdb := redis.NewClient(opts)
	t.Cleanup(func() { _ = rdb.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Fatalf("Redis at %s unreachable (is `make infra-up` running?): %v", opts.Addr, err)
	}
	return rdb
}
