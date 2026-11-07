// Package dbtypes holds column types used by sqlc-generated code.
package dbtypes

import (
	"bytes"
	"database/sql/driver"
	"encoding/json"
	"fmt"
)

// NullJSON is a nullable JSON column. A nil/empty value maps to SQL NULL.
type NullJSON json.RawMessage

// Scan implements sql.Scanner.
func (j *NullJSON) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		*j = nil
	case []byte:
		*j = bytes.Clone(v)
	case string:
		*j = NullJSON(v)
	default:
		return fmt.Errorf("dbtypes.NullJSON: cannot scan %T", src)
	}
	return nil
}

// Value implements driver.Valuer.
func (j NullJSON) Value() (driver.Value, error) {
	if len(j) == 0 {
		return nil, nil
	}
	return []byte(j), nil
}

// Valid reports whether the value is non-NULL.
func (j NullJSON) Valid() bool { return len(j) > 0 }
