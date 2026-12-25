package hc

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jmmaranan/ship"
)

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func translateRPCError(op string, re *rpcError) *ship.Error {
	if re == nil {
		return &ship.Error{Kind: ship.ErrInternal, Op: op, Message: "unknown rpc error"}
	}
	var data struct {
		Kind string `json:"kind"`
		Hint string `json:"hint"`
	}
	if len(re.Data) > 0 {
		_ = json.Unmarshal(re.Data, &data)
	}
	kind := mapRPCErrorKind(data.Kind, re.Code)
	return &ship.Error{
		Kind:    kind,
		Op:      op,
		Code:    re.Code,
		Message: re.Message,
		Hint:    data.Hint,
	}
}

func mapRPCErrorKind(rawKind string, code int) ship.ErrorKind {
	switch rawKind {
	case "unknown_method":
		return ship.ErrNeedsUpdate
	case "parse_error", "invalid_request", "invalid_params":
		return ship.ErrInvalid
	case "":
		return fallbackRPCErrorKind(code)
	default:
		return ship.ErrorKind(rawKind)
	}
}

func fallbackRPCErrorKind(code int) ship.ErrorKind {
	switch code {
	case -32700, -32600, -32602:
		return ship.ErrInvalid
	case -32601:
		return ship.ErrNeedsUpdate
	default:
		return ship.ErrInternal
	}
}

func wrapContextErr(op string, err error) *ship.Error {
	if err == nil {
		err = context.Canceled
	}
	return &ship.Error{Kind: ship.ErrCancelled, Op: op, Err: err}
}

func wrapUnavailableErr(op, msg string, err error) *ship.Error {
	if msg == "" && err != nil {
		msg = err.Error()
	}
	return &ship.Error{Kind: ship.ErrUnavailable, Op: op, Message: msg, Err: err}
}

func wrapIOErr(op, msg string, err error) *ship.Error {
	if msg == "" && err != nil {
		msg = err.Error()
	}
	return &ship.Error{Kind: ship.ErrIO, Op: op, Message: msg, Err: err}
}

func invalidErr(op, msg string) *ship.Error {
	return &ship.Error{Kind: ship.ErrInvalid, Op: op, Message: msg}
}

func asShipError(op string, err error) *ship.Error {
	if err == nil {
		return nil
	}
	var se *ship.Error
	if errors.As(err, &se) {
		return se
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return wrapContextErr(op, err)
	}
	return wrapUnavailableErr(op, err.Error(), err)
}
