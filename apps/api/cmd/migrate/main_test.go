package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCreate(t *testing.T) {
	dir := t.TempDir()

	if err := create(dir, "add_things"); err != nil {
		t.Fatal(err)
	}
	// 000001 is embedded, so the first new pair is 000002.
	for _, f := range []string{"000002_add_things.up.sql", "000002_add_things.down.sql"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("expected %s: %v", f, err)
		}
	}
	// Files already on disk (not yet embedded) advance the sequence.
	if err := create(dir, "more"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "000003_more.up.sql")); err != nil {
		t.Errorf("expected 000003_more.up.sql: %v", err)
	}

	for _, bad := range []string{"", "Has-Caps", "../escape", "spa ce"} {
		if err := create(dir, bad); err == nil {
			t.Errorf("create(%q) should fail", bad)
		}
	}
}

func TestRunUsageErrors(t *testing.T) {
	t.Setenv("MYSQL_DSN", "")
	for _, args := range [][]string{{}, {"up"}, {"create"}} {
		if err := run(args); err == nil {
			t.Errorf("run(%v) should fail", args)
		}
	}
}
