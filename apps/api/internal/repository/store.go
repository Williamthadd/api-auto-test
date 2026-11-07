// Package repository is the data-access layer. Queries live in queries/*.sql
// and are compiled to Go by sqlc (files ending in .gen.go; run `make sqlc`).
// Every query on workspace-owned data filters by workspace_id: scoping is
// enforced in SQL, not only in the service layer.
package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"

	"github.com/go-sql-driver/mysql"
)

// Store wraps the connection pool and runs queries, optionally in a transaction.
type Store struct {
	db *sql.DB
	*Queries
}

// NewStore returns a Store using db.
func NewStore(db *sql.DB) *Store {
	return &Store{db: db, Queries: New(db)}
}

// DB exposes the pool (health checks, tests).
func (s *Store) DB() *sql.DB { return s.db }

// Tx runs fn in a transaction, committing if fn returns nil and rolling back otherwise.
func (s *Store) Tx(ctx context.Context, fn func(q *Queries) error) (err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	if err = fn(s.WithTx(tx)); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}

// MySQL error numbers the service layer reacts to.
const (
	errDuplicateEntry   = 1062
	errNoReferencedRow  = 1452
	errRowIsReferenced2 = 1451
)

func mysqlErrNumber(err error) uint16 {
	var me *mysql.MySQLError
	if errors.As(err, &me) {
		return me.Number
	}
	return 0
}

// IsDuplicateKey reports a unique-constraint violation.
func IsDuplicateKey(err error) bool { return mysqlErrNumber(err) == errDuplicateEntry }

// IsForeignKeyViolation reports an insert/update referencing a missing row or
// a delete of a row that is still referenced.
func IsForeignKeyViolation(err error) bool {
	n := mysqlErrNumber(err)
	return n == errNoReferencedRow || n == errRowIsReferenced2
}

// IsNotFound reports sql.ErrNoRows.
func IsNotFound(err error) bool { return errors.Is(err, sql.ErrNoRows) }

// LastInsertID returns the AUTO_INCREMENT id of an :execresult insert.
func LastInsertID(res sql.Result) (uint64, error) {
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("last insert id: %w", err)
	}
	if id <= 0 {
		return 0, errors.New("last insert id: no id generated")
	}
	return uint64(id), nil
}

// NullID converts an optional id to the nullable column type sqlc uses for
// BIGINT UNSIGNED NULL. Ids beyond MaxInt64 cannot come from AUTO_INCREMENT.
func NullID(id *uint64) sql.NullInt64 {
	if id == nil || *id > math.MaxInt64 {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(*id), Valid: true}
}

// SomeID is NullID for a known id.
func SomeID(id uint64) sql.NullInt64 { return NullID(&id) }

// IDPtr converts a nullable id column back to *uint64.
func IDPtr(n sql.NullInt64) *uint64 {
	if !n.Valid || n.Int64 < 0 {
		return nil
	}
	v := uint64(n.Int64)
	return &v
}

// NullString maps a nil pointer to NULL.
func NullString(s *string) sql.NullString {
	if s == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: *s, Valid: true}
}

// StringPtr converts a nullable string column to *string.
func StringPtr(n sql.NullString) *string {
	if !n.Valid {
		return nil
	}
	v := n.String
	return &v
}
