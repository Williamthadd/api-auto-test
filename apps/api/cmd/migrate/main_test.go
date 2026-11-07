package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/williamthadd/api-auto-test/apps/api/migrations"
)

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func TestCreate(t *testing.T) {
	dir := t.TempDir()

	// The first new pair follows the highest embedded migration.
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	highest := 0
	for _, e := range entries {
		if v, err := strconv.Atoi(e.Name()[:6]); err == nil {
			highest = max(highest, v)
		}
	}

	if err := create(dir, "add_things"); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{".up.sql", ".down.sql"} {
		f := fmt.Sprintf("%06d_add_things%s", highest+1, suffix)
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("expected %s: %v", f, err)
		}
	}
	// Files already on disk (not yet embedded) advance the sequence.
	if err := create(dir, "more"); err != nil {
		t.Fatal(err)
	}
	if f := fmt.Sprintf("%06d_more.up.sql", highest+2); !fileExists(filepath.Join(dir, f)) {
		t.Errorf("expected %s", f)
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
