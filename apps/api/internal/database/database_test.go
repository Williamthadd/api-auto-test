package database

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/testutil"
	"github.com/williamthadd/api-auto-test/apps/api/migrations"
)

func TestParseDSN(t *testing.T) {
	tests := []struct {
		name       string
		dsn        string
		wantErr    bool
		wantRead   time.Duration
		wantDBName string
	}{
		{name: "minimal", dsn: "u:p@tcp(127.0.0.1:3307)/aat", wantRead: 30 * time.Second, wantDBName: "aat"},
		{name: "multiStatements is forced off", dsn: "u:p@tcp(h:1)/aat?multiStatements=true", wantRead: 30 * time.Second, wantDBName: "aat"},
		{name: "explicit timeout kept", dsn: "u:p@tcp(h:1)/aat?readTimeout=5s", wantRead: 5 * time.Second, wantDBName: "aat"},
		{name: "invalid", dsn: "u:p@tcp(h:1", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := ParseDSN(tt.dsn)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error")
				}
				if strings.Contains(err.Error(), ":p@") {
					t.Errorf("error leaks credentials: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !cfg.ParseTime || cfg.Loc != time.UTC || cfg.MultiStatements {
				t.Errorf("parseTime=%v loc=%v multi=%v", cfg.ParseTime, cfg.Loc, cfg.MultiStatements)
			}
			if cfg.ReadTimeout != tt.wantRead || cfg.Timeout == 0 || cfg.WriteTimeout == 0 {
				t.Errorf("timeouts = %s/%s/%s", cfg.Timeout, cfg.ReadTimeout, cfg.WriteTimeout)
			}
			if cfg.DBName != tt.wantDBName {
				t.Errorf("DBName = %q", cfg.DBName)
			}
			if !strings.Contains(cfg.FormatDSN(), "charset=utf8mb4") {
				t.Errorf("charset not applied: %s", cfg.FormatDSN())
			}
		})
	}
}

var migrationName = regexp.MustCompile(`^(\d{6})_([a-z0-9_]+)\.(up|down)\.sql$`)

// TestMigrationFilesArePaired guards against missing down files, gaps in
// numbering and stray files that golang-migrate would silently ignore.
func TestMigrationFilesArePaired(t *testing.T) {
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	pairs := map[int]map[string]bool{}
	for _, e := range entries {
		m := migrationName.FindStringSubmatch(e.Name())
		if m == nil {
			t.Errorf("unexpected file in migrations: %s", e.Name())
			continue
		}
		v, _ := strconv.Atoi(m[1])
		if pairs[v] == nil {
			pairs[v] = map[string]bool{}
		}
		pairs[v][m[3]] = true
	}
	if len(pairs) == 0 {
		t.Fatal("no migrations embedded")
	}
	versions := make([]int, 0, len(pairs))
	for v, dirs := range pairs {
		versions = append(versions, v)
		if !dirs["up"] || !dirs["down"] {
			t.Errorf("migration %06d is missing its up or down file", v)
		}
	}
	slices.Sort(versions)
	for i, v := range versions {
		if v != i+1 {
			t.Errorf("migration numbering gap: expected %06d, found %06d", i+1, v)
			break
		}
	}
}

func listTables(t *testing.T, db *sql.DB) []string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rows, err := db.QueryContext(ctx,
		"SELECT table_name FROM information_schema.tables WHERE table_schema = DATABASE() ORDER BY table_name")
	if err != nil {
		t.Fatalf("list tables: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		names = append(names, n)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return names
}

func TestMigrationsUpDownIntegration(t *testing.T) {
	dsn := testutil.FreshMySQL(t)

	mg, err := NewMigrator(dsn, nil)
	if err != nil {
		t.Fatalf("NewMigrator: %v", err)
	}
	t.Cleanup(func() { _ = mg.Close() })

	if _, _, ok, err := mg.Version(); err != nil || ok {
		t.Fatalf("fresh DB: version ok=%v err=%v, want no version", ok, err)
	}

	db, err := Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	wantTables := []string{
		"audit_logs", "auth_profile_secrets", "auth_profiles", "collections", "dataset_contents",
		"datasets", "environment_variables", "environments", "flows", "load_profiles", "requests",
		"run_flows", "run_logs", "run_metrics", "run_steps", "run_summaries", "runs", "schema_migrations", "secrets", "target_allowlist",
		"users", "workspace_members", "workspace_quotas", "workspaces",
	}

	// Run the full cycle twice: down must leave the DB clean enough to re-apply.
	for cycle := 1; cycle <= 2; cycle++ {
		t.Run(fmt.Sprintf("cycle %d", cycle), func(t *testing.T) {
			if err := mg.Up(); err != nil {
				t.Fatalf("Up: %v", err)
			}
			if err := mg.Up(); err != nil {
				t.Fatalf("second Up must be a no-op: %v", err)
			}
			v, dirty, ok, err := mg.Version()
			if err != nil || !ok || dirty || v == 0 {
				t.Fatalf("after Up: v=%d dirty=%v ok=%v err=%v", v, dirty, ok, err)
			}
			if got := listTables(t, db); !slices.Equal(got, wantTables) {
				t.Fatalf("tables after Up:\n got  %v\n want %v", got, wantTables)
			}

			if err := mg.Down(0); err != nil {
				t.Fatalf("Down: %v", err)
			}
			if got := listTables(t, db); !slices.Equal(got, []string{"schema_migrations"}) {
				t.Fatalf("tables after Down = %v, want only schema_migrations", got)
			}
		})
	}
}
