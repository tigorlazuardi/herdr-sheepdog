package state

import (
	"errors"
	"fmt"
)

const (
	RunnerKindHookWorker   = "hook_worker"
	RunnerKindReconcileRun = "reconcile_run"
	RunnerKindDaemon       = "daemon"

	FailureKindRateLimit = "rate_limit"
	FailureKindTransient = "transient"

	TimingSourceParsedReset     = "parsed_reset"
	TimingSourceRetryPolicy     = "retry_policy"
	TimingSourceOneShotOverride = "one_shot_override"
	TimingSourceImmediate       = "immediate"

	EpisodeStateWaiting        = "waiting"
	EpisodeStateDue            = "due"
	EpisodeStateAttempting     = "attempting"
	EpisodeStateConfirming     = "confirming"
	EpisodeStateConfirmed      = "confirmed"
	EpisodeStateNeedsAttention = "needs_attention"
	EpisodeStateAcknowledged   = "acknowledged"
	EpisodeStateSuperseded     = "superseded"
	EpisodeStateCancelled      = "cancelled"
)

var (
	ErrValidation             = errors.New("state validation failed")
	ErrLeaseNotHeld           = errors.New("recovery lease is not held by holder")
	ErrInvalidTransition      = errors.New("invalid failure episode transition")
	ErrEpisodeNotActive       = errors.New("episode is not an active recognized Resumable Failure")
	ErrOverrideAlreadyPending = errors.New("episode already has an unconsumed one-shot override")
	ErrOverrideNotPending     = errors.New("one-shot override is not pending")
)

type ValidationError struct {
	Field  string
	Reason string
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("%v: %s: %s", ErrValidation, e.Field, e.Reason)
}

func (e *ValidationError) Unwrap() error { return ErrValidation }

type InvalidTransitionError struct {
	From string
	To   string
}

func (e *InvalidTransitionError) Error() string {
	return fmt.Sprintf("%v: %s -> %s", ErrInvalidTransition, e.From, e.To)
}

func (e *InvalidTransitionError) Unwrap() error { return ErrInvalidTransition }

func validateNonEmpty(field, value string) error {
	if value == "" {
		return &ValidationError{Field: field, Reason: "must not be empty"}
	}
	return nil
}

func validateOneOf(field, value string, allowed map[string]bool) error {
	if err := validateNonEmpty(field, value); err != nil {
		return err
	}
	if !allowed[value] {
		return &ValidationError{Field: field, Reason: "unsupported value " + value}
	}
	return nil
}

var allowedRunnerKinds = map[string]bool{
	RunnerKindHookWorker:   true,
	RunnerKindReconcileRun: true,
	RunnerKindDaemon:       true,
}

var allowedFailureKinds = map[string]bool{
	FailureKindRateLimit: true,
	FailureKindTransient: true,
}

var allowedTimingSources = map[string]bool{
	TimingSourceParsedReset:     true,
	TimingSourceRetryPolicy:     true,
	TimingSourceOneShotOverride: true,
	TimingSourceImmediate:       true,
}

var allowedEpisodeStates = map[string]bool{
	EpisodeStateWaiting:        true,
	EpisodeStateDue:            true,
	EpisodeStateAttempting:     true,
	EpisodeStateConfirming:     true,
	EpisodeStateConfirmed:      true,
	EpisodeStateNeedsAttention: true,
	EpisodeStateAcknowledged:   true,
	EpisodeStateSuperseded:     true,
	EpisodeStateCancelled:      true,
}

// isCompletedTerminalState is the single retention terminal set. Needs Attention
// is intentionally excluded even though it ends automatic retry: the product spec
// requires Needs Attention rows to remain available until explicit acknowledgement.
func isCompletedTerminalState(state string) bool {
	switch state {
	case EpisodeStateConfirmed, EpisodeStateAcknowledged, EpisodeStateSuperseded, EpisodeStateCancelled:
		return true
	default:
		return false
	}
}

func isOverrideActiveState(state string) bool {
	switch state {
	case EpisodeStateWaiting, EpisodeStateDue, EpisodeStateAttempting, EpisodeStateConfirming:
		return true
	default:
		return false
	}
}
