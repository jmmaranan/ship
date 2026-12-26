// Package ship defines the pure domain types, layout tree model, configuration
// contracts, error taxonomy, and boundary service interfaces for ship.
// It depends solely on the Go standard library.
package ship

import (
	"context"
	"errors"
	"strings"
)

// ErrorKind classifies domain and herdr-core JSON-RPC error categories.
type ErrorKind string

// Canonical ErrorKind values aligned with herdr-core's error.data.kind and RPC errors.
const (
	ErrAlreadyAdded          ErrorKind = "already_added"
	ErrBlocked               ErrorKind = "blocked"
	ErrCancelled             ErrorKind = "cancelled"
	ErrConfig                ErrorKind = "config"
	ErrConflict              ErrorKind = "conflict"
	ErrDenied                ErrorKind = "denied"
	ErrEditFailed            ErrorKind = "edit_failed"
	ErrFinished              ErrorKind = "finished"
	ErrHCMissing             ErrorKind = "hc_missing"
	ErrIncompatible          ErrorKind = "incompatible"
	ErrInternal              ErrorKind = "internal"
	ErrInvalid               ErrorKind = "invalid_params"
	ErrInvalidTemplate       ErrorKind = "invalid_template"
	ErrIO                    ErrorKind = "io"
	ErrLive                  ErrorKind = "live"
	ErrMachineUnknown        ErrorKind = "machine_unknown"
	ErrNameTaken             ErrorKind = "name_taken"
	ErrNeedsFramed           ErrorKind = "needs_framed"
	ErrNeedsTarget           ErrorKind = "needs_target"
	ErrNeedsUpdate           ErrorKind = "needs_update"
	ErrNotFound              ErrorKind = "not_found"
	ErrNotText               ErrorKind = "not_text"
	ErrRefused               ErrorKind = "refused"
	ErrSpawnFailed           ErrorKind = "spawn_failed"
	ErrStatusMismatch        ErrorKind = "status_mismatch"
	ErrUnavailable           ErrorKind = "unavailable"
	ErrUnreachable           ErrorKind = "unreachable"
	ErrUnsupportedGeneration ErrorKind = "unsupported_generation"
)

// Error is the structured domain error returned across package boundaries.
type Error struct {
	Kind    ErrorKind
	Op      string
	Code    int
	Message string
	Hint    string
	Err     error
}

// Error formats the error with operation, message, wrapped cause, or kind fallback.
func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	var b strings.Builder
	if e.Op != "" {
		b.WriteString(e.Op)
	}
	if e.Message != "" {
		writeSep(&b)
		b.WriteString(e.Message)
	}
	if e.Err != nil {
		writeSep(&b)
		b.WriteString(e.Err.Error())
	}
	if e.Message == "" && e.Err == nil {
		writeSep(&b)
		if e.Kind != "" {
			b.WriteString(string(e.Kind))
		} else {
			b.WriteString(string(ErrInternal))
		}
	}
	return b.String()
}

func writeSep(b *strings.Builder) {
	if b.Len() > 0 {
		b.WriteString(": ")
	}
}

// Unwrap returns the wrapped underlying error, if any.
func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func (e *Error) errKind() ErrorKind {
	if e == nil {
		return ""
	}
	return e.Kind
}

// ErrorKindOf returns the ErrorKind of err: "" for nil, the first non-empty *Error.Kind
// found while walking single or multi-error Unwrap chains, ErrCancelled for context
// cancellation or deadline errors, or ErrInternal otherwise.
func ErrorKindOf(err error) ErrorKind {
	if err == nil {
		return ""
	}
	if kind := findErrorKind(err); kind != "" {
		return kind
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return ErrCancelled
	}
	return ErrInternal
}

func findErrorKind(err error) ErrorKind {
	if err == nil {
		return ""
	}
	if ek, ok := err.(interface{ errKind() ErrorKind }); ok {
		if kind := ek.errKind(); kind != "" {
			return kind
		}
	}
	switch u := err.(type) { //nolint:errorlint // intentionally inspects only the current node while walking Unwrap chains in DFS order
	case interface{ Unwrap() error }:
		return findErrorKind(u.Unwrap())
	case interface{ Unwrap() []error }:
		for _, child := range u.Unwrap() {
			if kind := findErrorKind(child); kind != "" {
				return kind
			}
		}
	}
	return ""
}

// IsErrorKind reports whether err is non-nil and has the given ErrorKind.
func IsErrorKind(err error, kind ErrorKind) bool {
	return err != nil && ErrorKindOf(err) == kind
}
