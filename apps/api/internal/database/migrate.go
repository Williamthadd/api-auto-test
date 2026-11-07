package database

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"strings"

	"github.com/golang-migrate/migrate/v4"
	migratemysql "github.com/golang-migrate/migrate/v4/database/mysql"
	"github.com/golang-migrate/migrate/v4/source/iofs"

	"github.com/williamthadd/api-auto-test/apps/api/migrations"
)

// Migrator applies the SQL migrations embedded in the binary.
type Migrator struct {
	m *migrate.Migrate
}

// NewMigrator connects to dsn with a dedicated connection that allows
// multi-statement migration files. Application pools never enable that.
//
// The connection is built from a parsed mysql.Config instead of a migrate URL
// because migrate's URL form query-unescapes passwords (breaking any that
// contain '%' or '+').
func NewMigrator(dsn string, logger *slog.Logger) (*Migrator, error) {
	return newMigrator(dsn, migrations.FS, logger)
}

func newMigrator(dsn string, fsys fs.FS, logger *slog.Logger) (*Migrator, error) {
	cfg, err := ParseDSN(dsn)
	if err != nil {
		return nil, err
	}
	if cfg.DBName == "" {
		return nil, errors.New("MySQL DSN must name a database to migrate")
	}
	cfg.MultiStatements = true

	db, err := openConfig(cfg)
	if err != nil {
		return nil, err
	}
	driver, err := migratemysql.WithInstance(db, &migratemysql.Config{DatabaseName: cfg.DBName})
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("connect migration driver: %w", err)
	}
	src, err := iofs.New(fsys, ".")
	if err != nil {
		_ = driver.Close()
		return nil, fmt.Errorf("load embedded migrations: %w", err)
	}
	m, err := migrate.NewWithInstance("iofs", src, "mysql", driver)
	if err != nil {
		_ = driver.Close()
		return nil, fmt.Errorf("init migrator: %w", err)
	}
	if logger != nil {
		m.Log = migrateLogger{logger}
	}
	return &Migrator{m: m}, nil
}

// Up applies all pending migrations. Having nothing to apply is not an error.
func (mg *Migrator) Up() error {
	if err := mg.m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("migrate up: %w", err)
	}
	return nil
}

// Down rolls back n migrations, or all of them when n <= 0.
func (mg *Migrator) Down(n int) error {
	var err error
	if n <= 0 {
		err = mg.m.Down()
	} else {
		err = mg.m.Steps(-n)
	}
	if err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("migrate down: %w", err)
	}
	return nil
}

// Version returns the current schema version. ok is false when no migration
// has been applied yet.
func (mg *Migrator) Version() (version uint, dirty, ok bool, err error) {
	v, d, err := mg.m.Version()
	if errors.Is(err, migrate.ErrNilVersion) {
		return 0, false, false, nil
	}
	if err != nil {
		return 0, false, false, fmt.Errorf("read schema version: %w", err)
	}
	return v, d, true, nil
}

// Force sets the schema version without running migrations, clearing the
// dirty flag. Use only to recover from a failed migration.
func (mg *Migrator) Force(version int) error {
	if err := mg.m.Force(version); err != nil {
		return fmt.Errorf("force version %d: %w", version, err)
	}
	return nil
}

// Close releases the migration connection.
func (mg *Migrator) Close() error {
	srcErr, dbErr := mg.m.Close()
	return errors.Join(srcErr, dbErr)
}

type migrateLogger struct{ l *slog.Logger }

func (ml migrateLogger) Printf(format string, v ...any) {
	// golang-migrate format strings end with "\n"; slog adds its own line break.
	ml.l.Info(strings.TrimSpace(fmt.Sprintf(format, v...)))
}

func (migrateLogger) Verbose() bool { return false }
