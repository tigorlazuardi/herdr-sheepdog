package herdr

import (
	"errors"
	"fmt"
)

var (
	ErrUnknownSafetyEnum = errors.New("unknown safety enum")
	ErrProtocol          = errors.New("herdr protocol error")
)

type UnknownSafetyEnumError struct {
	Field string
	Value string
}

func (e *UnknownSafetyEnumError) Error() string {
	return fmt.Sprintf("%s: field %s has unrecognized value %q", ErrUnknownSafetyEnum, e.Field, e.Value)
}

func (e *UnknownSafetyEnumError) Unwrap() error { return ErrUnknownSafetyEnum }

type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *RPCError) Error() string {
	return fmt.Sprintf("herdr rpc error %d: %s", e.Code, e.Message)
}
