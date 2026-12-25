package ship_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jmmaranan/ship"
)

func TestErrorFormatting(t *testing.T) {
	t.Parallel()

	cause := errors.New("connection refused")

	tests := []struct {
		name string
		err  *ship.Error
		want string
	}{
		{name: "nil receiver", err: nil, want: ""},
		{name: "all empty", err: &ship.Error{}, want: "internal"},
		{name: "kind only", err: &ship.Error{Kind: ship.ErrNotFound}, want: "not_found"},
		{name: "op only", err: &ship.Error{Op: "hc.Get"}, want: "hc.Get: internal"},
		{name: "op and kind", err: &ship.Error{Op: "hc.DocSet", Kind: ship.ErrConflict}, want: "hc.DocSet: conflict"},
		{name: "message only", err: &ship.Error{Message: "bad payload"}, want: "bad payload"},
		{name: "wrapped only", err: &ship.Error{Err: cause}, want: "connection refused"},
		{name: "op and message", err: &ship.Error{Op: "toml.Load", Message: "syntax error"}, want: "toml.Load: syntax error"},
		{name: "op and wrapped", err: &ship.Error{Op: "hc.Dial", Err: cause}, want: "hc.Dial: connection refused"},
		{name: "message and wrapped", err: &ship.Error{Message: "dial failed", Err: cause}, want: "dial failed: connection refused"},
		{
			name: "op message and wrapped",
			err: &ship.Error{
				Kind:    ship.ErrUnavailable,
				Op:      "hc.Dial",
				Code:    -32000,
				Message: "socket offline",
				Hint:    "start hc daemon",
				Err:     cause,
			},
			want: "hc.Dial: socket offline: connection refused",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.err.Error(); got != tc.want {
				t.Fatalf("Error() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestErrorUnwrapAndKindHelpers(t *testing.T) {
	t.Parallel()

	var nilErr *ship.Error
	if nilErr.Unwrap() != nil {
		t.Fatal("nil Error.Unwrap() must return nil")
	}

	sentinel := errors.New("boom")
	domainErr := &ship.Error{
		Kind:    ship.ErrConflict,
		Op:      "hc.DocSet",
		Message: "version mismatch",
		Err:     sentinel,
	}
	wrapped := fmt.Errorf("outer: %w", domainErr)

	if !errors.Is(wrapped, sentinel) {
		t.Fatal("errors.Is failed to traverse *ship.Error chain")
	}
	var target *ship.Error
	if !errors.As(wrapped, &target) || target.Op != "hc.DocSet" {
		t.Fatalf("errors.As failed to extract *ship.Error: %+v", target)
	}

	emptyOuterConflict := &ship.Error{Op: "tui.Save", Err: &ship.Error{Kind: ship.ErrConflict}}
	multiErr := fmt.Errorf("combined: %w + %w", sentinel, domainErr)
	cancelledWrapped := &ship.Error{Op: "hc.Call", Err: context.Canceled}
	deadlineWrapped := fmt.Errorf("rpc: %w", context.DeadlineExceeded)

	kindTests := []struct {
		name string
		err  error
		want ship.ErrorKind
	}{
		{name: "nil error", err: nil, want: ""},
		{name: "plain error", err: sentinel, want: ship.ErrInternal},
		{name: "empty kind", err: &ship.Error{Message: "x"}, want: ship.ErrInternal},
		{name: "direct domain error", err: domainErr, want: ship.ErrConflict},
		{name: "wrapped domain error", err: wrapped, want: ship.ErrConflict},
		{name: "empty outer kind wrapping conflict", err: emptyOuterConflict, want: ship.ErrConflict},
		{name: "multi error unwrap", err: multiErr, want: ship.ErrConflict},
		{name: "context canceled direct", err: context.Canceled, want: ship.ErrCancelled},
		{name: "context canceled wrapped", err: cancelledWrapped, want: ship.ErrCancelled},
		{name: "context deadline exceeded", err: deadlineWrapped, want: ship.ErrCancelled},
		{name: "denied kind", err: &ship.Error{Kind: ship.ErrDenied}, want: ship.ErrDenied},
	}
	for _, tc := range kindTests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := ship.ErrorKindOf(tc.err); got != tc.want {
				t.Fatalf("ErrorKindOf() = %q, want %q", got, tc.want)
			}
		})
	}

	if ship.IsErrorKind(nil, "") {
		t.Fatal("IsErrorKind(nil, \"\") must be false")
	}
	if ship.IsErrorKind(nil, ship.ErrInternal) {
		t.Fatal("IsErrorKind(nil, ErrInternal) must be false")
	}
	if !ship.IsErrorKind(wrapped, ship.ErrConflict) {
		t.Fatal("IsErrorKind(wrapped, ErrConflict) must be true")
	}
	if ship.IsErrorKind(wrapped, ship.ErrNotFound) {
		t.Fatal("IsErrorKind(wrapped, ErrNotFound) must be false")
	}
	if !ship.IsErrorKind(sentinel, ship.ErrInternal) {
		t.Fatal("IsErrorKind(sentinel, ErrInternal) must be true")
	}
}
