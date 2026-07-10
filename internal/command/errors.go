package command

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const ErrorSchemaVersion = 1

var (
	ErrUsage      = errors.New("usage error")
	ErrConnection = errors.New("herdr connection failure")
	ErrNotReady   = errors.New("not implemented")
)

type ErrorKind string

const (
	KindUsage      ErrorKind = "usage"
	KindConfig     ErrorKind = "config_invalid"
	KindConnection ErrorKind = "connection_failure"
	KindProtocol   ErrorKind = "protocol_error"
	KindNotReady   ErrorKind = "not_ready"
	KindInternal   ErrorKind = "internal"
)

type ExitError struct {
	Kind    ErrorKind `json:"kind"`
	Message string    `json:"message"`
	Exit    int       `json:"-"`
	Cause   error     `json:"-"`
	JSON    bool      `json:"-"`
}

func (e *ExitError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	if e.Cause != nil {
		return e.Cause.Error()
	}
	return string(e.Kind)
}

func (e *ExitError) Unwrap() error { return e.Cause }

func (e *ExitError) ExitCode() int { return e.Exit }

type jsonError struct {
	SchemaVersion int       `json:"schema_version"`
	Error         errorBody `json:"error"`
}

type errorBody struct {
	Kind    ErrorKind `json:"kind"`
	Message string    `json:"message"`
}

func writeError(w io.Writer, err error, jsonMode bool) error {
	if err == nil {
		return nil
	}
	exitErr := Classify(err)
	if jsonMode {
		payload := jsonError{SchemaVersion: ErrorSchemaVersion, Error: errorBody{Kind: exitErr.Kind, Message: exitErr.Error()}}
		enc := json.NewEncoder(w)
		return enc.Encode(payload)
	}
	_, writeErr := fmt.Fprintf(w, "Error: %s\n", exitErr.Error())
	return writeErr
}
