// Command migrate manages the MySQL schema using the migrations embedded in
// the binary. It reads MYSQL_DSN from the environment.
//
//	migrate up                 apply all pending migrations
//	migrate down [N|all]       roll back N migrations (default 1) or all
//	migrate version            print the current schema version
//	migrate force V            set the version without running SQL (recovery)
//	migrate create NAME        create an empty up/down pair (-dir sets the folder)
package main

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strconv"

	"github.com/williamthadd/api-auto-test/apps/api/internal/database"
	"github.com/williamthadd/api-auto-test/apps/api/migrations"
)

const usage = `usage: migrate [-dir DIR] <up | down [N|all] | version | force V | create NAME>`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "migrate:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fset := flag.NewFlagSet("migrate", flag.ContinueOnError)
	dir := fset.String("dir", "apps/api/migrations", "migrations folder (create only)")
	if err := fset.Parse(args); err != nil {
		return err
	}
	args = fset.Args()
	if len(args) == 0 {
		return errors.New(usage)
	}

	if args[0] == "create" {
		if len(args) != 2 {
			return errors.New("usage: migrate create NAME")
		}
		return create(*dir, args[1])
	}

	dsn := os.Getenv("MYSQL_DSN")
	if dsn == "" {
		return errors.New("MYSQL_DSN is not set (see .env.example)")
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	mg, err := database.NewMigrator(dsn, logger)
	if err != nil {
		return err
	}
	defer func() { _ = mg.Close() }()

	switch args[0] {
	case "up":
		if err := mg.Up(); err != nil {
			return err
		}
	case "down":
		n := 1
		if len(args) > 1 {
			if args[1] == "all" {
				n = 0
			} else if n, err = strconv.Atoi(args[1]); err != nil || n < 1 {
				return fmt.Errorf("down: N must be a positive integer or 'all', got %q", args[1])
			}
		}
		if err := mg.Down(n); err != nil {
			return err
		}
	case "version":
	case "force":
		if len(args) != 2 {
			return errors.New("usage: migrate force V")
		}
		v, err := strconv.Atoi(args[1])
		if err != nil {
			return fmt.Errorf("force: invalid version %q", args[1])
		}
		if err := mg.Force(v); err != nil {
			return err
		}
	default:
		return errors.New(usage)
	}

	v, dirty, ok, err := mg.Version()
	if err != nil {
		return err
	}
	if !ok {
		fmt.Println("schema version: none")
		return nil
	}
	fmt.Printf("schema version: %d (dirty=%v)\n", v, dirty)
	return nil
}

var validName = regexp.MustCompile(`^[a-z0-9_]+$`)

// create writes the next NNNNNN_name.{up,down}.sql pair, numbered after the
// highest embedded migration.
func create(dir, name string) error {
	if !validName.MatchString(name) {
		return fmt.Errorf("create: NAME must match %s", validName)
	}
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		return err
	}
	highest := 0
	for _, e := range entries {
		if v, err := strconv.Atoi(e.Name()[:min(6, len(e.Name()))]); err == nil && v > highest {
			highest = v
		}
	}
	// Files written since the binary was built are not embedded; check disk too.
	disk, _ := filepath.Glob(filepath.Join(dir, "[0-9][0-9][0-9][0-9][0-9][0-9]_*.sql"))
	for _, p := range disk {
		if v, err := strconv.Atoi(filepath.Base(p)[:6]); err == nil && v > highest {
			highest = v
		}
	}
	base := fmt.Sprintf("%06d_%s", highest+1, name)
	for _, suffix := range []string{".up.sql", ".down.sql"} {
		path := filepath.Join(dir, base+suffix)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) //nolint:gosec // dev tool writing into the repo
		if err != nil {
			return err
		}
		_, werr := fmt.Fprintf(f, "-- %s\n", base+suffix)
		if err := errors.Join(werr, f.Close()); err != nil {
			return err
		}
		fmt.Println("created", path)
	}
	return nil
}
