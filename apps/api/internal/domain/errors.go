// Package domain holds the application's core types, validation rules and
// errors. It has no dependencies on storage or transport; the JSON tags on
// its types define the public API shapes.
package domain

import (
	"errors"
	"fmt"
	"strings"
)

// Sentinel errors; match with errors.Is.
var (
	ErrNotFound        = errors.New("not found")
	ErrForbidden       = errors.New("forbidden")
	ErrConflict        = errors.New("conflict")
	ErrInvalid         = errors.New("invalid input")
	ErrUnauthenticated = errors.New("unauthenticated")
)

// NotFoundError names the missing entity. Callers use it for anything outside
// the actor's workspace too, so existence is never leaked across workspaces.
type NotFoundError struct{ Entity string }

func (e *NotFoundError) Error() string { return e.Entity + " not found" }

// Is makes errors.Is(err, ErrNotFound) true.
func (e *NotFoundError) Is(target error) bool { return target == ErrNotFound }

// NotFound returns a NotFoundError for entity.
func NotFound(entity string) error { return &NotFoundError{Entity: entity} }

// ConflictError reports a uniqueness or state conflict (HTTP 409).
type ConflictError struct{ Message string }

func (e *ConflictError) Error() string { return e.Message }

// Is makes errors.Is(err, ErrConflict) true.
func (e *ConflictError) Is(target error) bool { return target == ErrConflict }

// Conflict returns a ConflictError with a formatted message.
func Conflict(format string, args ...any) error {
	return &ConflictError{Message: fmt.Sprintf(format, args...)}
}

// ForbiddenError reports a permission failure (HTTP 403).
type ForbiddenError struct{ Message string }

func (e *ForbiddenError) Error() string { return e.Message }

// Is makes errors.Is(err, ErrForbidden) true.
func (e *ForbiddenError) Is(target error) bool { return target == ErrForbidden }

// Forbidden returns a ForbiddenError with a formatted message.
func Forbidden(format string, args ...any) error {
	return &ForbiddenError{Message: fmt.Sprintf(format, args...)}
}

// FieldError is one invalid field. Field uses JSON paths such as
// "headers[2].key".
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// ValidationError lists every invalid field of an input (HTTP 400).
type ValidationError struct{ Fields []FieldError }

func (e *ValidationError) Error() string {
	parts := make([]string, len(e.Fields))
	for i, f := range e.Fields {
		parts[i] = f.Field + ": " + f.Message
	}
	return "validation failed: " + strings.Join(parts, "; ")
}

// Is makes errors.Is(err, ErrInvalid) true.
func (e *ValidationError) Is(target error) bool { return target == ErrInvalid }

// Invalid returns a ValidationError for a single field.
func Invalid(field, format string, args ...any) error {
	return &ValidationError{Fields: []FieldError{{Field: field, Message: fmt.Sprintf(format, args...)}}}
}

// Validator accumulates field errors.
type Validator struct {
	fields []FieldError
}

// Addf records an error for field.
func (v *Validator) Addf(field, format string, args ...any) {
	v.fields = append(v.fields, FieldError{Field: field, Message: fmt.Sprintf(format, args...)})
}

// Check records msg for field when ok is false and returns ok.
func (v *Validator) Check(ok bool, field, msg string) bool {
	if !ok {
		v.fields = append(v.fields, FieldError{Field: field, Message: msg})
	}
	return ok
}

// Merge adds the fields of a ValidationError under prefix; other errors are
// recorded as a single message on prefix.
func (v *Validator) Merge(prefix string, err error) {
	if err == nil {
		return
	}
	var ve *ValidationError
	if !errors.As(err, &ve) {
		v.Addf(prefix, "%s", err.Error())
		return
	}
	for _, f := range ve.Fields {
		name := f.Field
		switch {
		case prefix == "":
		case name == "":
			name = prefix
		case strings.HasPrefix(name, "["):
			name = prefix + name
		default:
			name = prefix + "." + name
		}
		v.fields = append(v.fields, FieldError{Field: name, Message: f.Message})
	}
}

// Valid reports whether no errors were recorded.
func (v *Validator) Valid() bool { return len(v.fields) == 0 }

// Err returns a *ValidationError, or nil when valid.
func (v *Validator) Err() error {
	if len(v.fields) == 0 {
		return nil
	}
	return &ValidationError{Fields: v.fields}
}
