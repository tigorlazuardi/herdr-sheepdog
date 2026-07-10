package recovery

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/config"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/state"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/testkit/clock"
)

var (
	ErrInvalidSafetyInput   = errors.New("invalid recovery safety input")
	ErrLeaseUnavailable     = errors.New("recovery lease is unavailable")
	ErrInjectionInFlight    = errors.New("recovery injection already in flight")
	ErrJITRevalidation      = errors.New("jit revalidation failed")
	ErrConfirmationMismatch = errors.New("confirmation did not match recovery target")
)

const (
	TargetStatusParked           = "parked"
	TargetStatusWorking          = "working"
	TargetStatusPermissionPrompt = "permission_prompt"
	TargetStatusUnknown          = "unknown"
)

type TargetIdentity struct {
	TargetID         string
	SessionID        string
	StableTerminalID string
	PaneID           string
}

type RecoveryEvidence struct {
	Adapter        string
	Agent          string
	FailureKind    string
	Classification string
}

type TargetSnapshot struct {
	Identity TargetIdentity
	Evidence RecoveryEvidence
	Status   string
	Parked   bool
}

type TargetStatusSnapshot struct {
	Identity TargetIdentity
	Status   string
}

type Detector interface {
	Snapshot(ctx context.Context, target TargetIdentity) (TargetSnapshot, error)
	Status(ctx context.Context, target TargetIdentity) (TargetStatusSnapshot, error)
}

type Injector interface {
	Inject(ctx context.Context, target TargetIdentity) error
}

type InjectionSemaphore struct {
	ch chan struct{}
}

func NewInjectionSemaphore() *InjectionSemaphore {
	return &InjectionSemaphore{ch: make(chan struct{}, 1)}
}

func (s *InjectionSemaphore) Acquire(ctx context.Context) (func(), error) {
	if s == nil {
		return nil, &SafetyValidationError{Field: "semaphore", Reason: "must not be nil"}
	}
	select {
	case s.ch <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-s.ch }) }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *InjectionSemaphore) TryAcquire(ctx context.Context) (func(), bool) {
	if s == nil {
		return nil, false
	}
	select {
	case s.ch <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-s.ch }) }, true
	case <-ctx.Done():
		return nil, false
	default:
		return nil, false
	}
}

type SafetyValidationError struct {
	Field  string
	Reason string
}

func (e *SafetyValidationError) Error() string {
	return fmt.Sprintf("%v: %s: %s", ErrInvalidSafetyInput, e.Field, e.Reason)
}

func (e *SafetyValidationError) Unwrap() error { return ErrInvalidSafetyInput }

type AttemptSpec struct {
	EpisodeID  string
	HolderID   string
	RunnerKind string
	LeaseTTL   time.Duration
	Config     config.Config
	Clock      clock.Clock
	Detector   Detector
	Injector   Injector
	Semaphore  *InjectionSemaphore
}

type AttemptResult struct {
	Injected   bool
	Confirmed  bool
	Superseded bool
}

func RunLeasedAttempt(ctx context.Context, db *sql.DB, spec AttemptSpec) (AttemptResult, error) {
	if err := validateAttemptSpec(spec); err != nil {
		return AttemptResult{}, err
	}
	now := spec.Clock.Now()
	episode, err := readEpisodeForSafety(ctx, db, spec.EpisodeID)
	if err != nil {
		return AttemptResult{}, err
	}
	leaseSpec := state.LeaseSpec{
		TargetID:         episode.Identity.TargetID,
		SessionID:        episode.Identity.SessionID,
		StableTerminalID: episode.Identity.StableTerminalID,
		PaneID:           episode.Identity.PaneID,
		HolderID:         spec.HolderID,
		RunnerKind:       spec.RunnerKind,
	}
	acquired, err := state.AcquireLease(ctx, db, leaseSpec, now, spec.LeaseTTL)
	if err != nil {
		return AttemptResult{}, fmt.Errorf("acquire recovery lease: %w", err)
	}
	if !acquired {
		return AttemptResult{}, ErrLeaseUnavailable
	}
	defer func() { _ = state.ReleaseLease(context.Background(), db, episode.Identity.TargetID, spec.HolderID) }()

	if err := state.TransitionEpisode(ctx, db, spec.EpisodeID, state.EpisodeStateAttempting, spec.Clock.Now()); err != nil {
		return AttemptResult{}, fmt.Errorf("transition episode to attempting: %w", err)
	}

	if err := revalidateJIT(ctx, spec.Detector, episode); err != nil {
		supersedeErr := state.SupersedeEpisode(ctx, db, spec.EpisodeID, spec.Clock.Now())
		if supersedeErr != nil {
			return AttemptResult{Superseded: false}, fmt.Errorf("supersede episode after jit failure: %w", supersedeErr)
		}
		return AttemptResult{Superseded: true}, err
	}

	releaseInjection, err := spec.Semaphore.Acquire(ctx)
	if err != nil {
		if transitionErr := state.TransitionEpisode(ctx, db, spec.EpisodeID, state.EpisodeStateDue, spec.Clock.Now()); transitionErr != nil {
			return AttemptResult{}, fmt.Errorf("transition episode to due after injection semaphore wait failed: %w", transitionErr)
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return AttemptResult{}, err
		}
		return AttemptResult{}, fmt.Errorf("acquire injection semaphore: %w", err)
	}
	injectErr := func() error {
		defer releaseInjection()
		return spec.Injector.Inject(ctx, episode.Identity)
	}()

	attemptAt := spec.Clock.Now()
	outcome := "injected"
	if injectErr != nil {
		outcome = "injection_error"
	}
	if err := state.RecordEpisodeAttempt(ctx, db, spec.EpisodeID, attemptAt, outcome); err != nil {
		return AttemptResult{Injected: true}, fmt.Errorf("record episode attempt: %w", err)
	}
	if injectErr != nil {
		if transitionErr := state.TransitionEpisode(ctx, db, spec.EpisodeID, state.EpisodeStateDue, spec.Clock.Now()); transitionErr != nil {
			return AttemptResult{Injected: true}, fmt.Errorf("transition episode to due after injection error: %w", transitionErr)
		}
		return AttemptResult{Injected: true}, fmt.Errorf("inject recovery input: %w", injectErr)
	}

	if err := state.TransitionEpisode(ctx, db, spec.EpisodeID, state.EpisodeStateConfirming, spec.Clock.Now()); err != nil {
		return AttemptResult{Injected: true}, fmt.Errorf("transition episode to confirming: %w", err)
	}
	policy := config.EffectiveRetryPolicy(spec.Config, episode.Evidence.Agent)
	deadline := spec.Clock.Now().Add(policy.ConfirmationWindow)
	if err := setConfirmationDeadline(ctx, db, spec.EpisodeID, deadline, spec.Clock.Now()); err != nil {
		return AttemptResult{Injected: true}, err
	}
	confirmed, err := checkSameTargetConfirmation(ctx, spec.Detector, episode.Identity, deadline, spec.Clock)
	if err != nil {
		if transitionErr := state.TransitionEpisode(ctx, db, spec.EpisodeID, state.EpisodeStateDue, spec.Clock.Now()); transitionErr != nil {
			return AttemptResult{Injected: true}, fmt.Errorf("transition episode to due after confirmation error: %w", transitionErr)
		}
		return AttemptResult{Injected: true}, err
	}
	if confirmed {
		if err := state.TransitionEpisode(ctx, db, spec.EpisodeID, state.EpisodeStateConfirmed, spec.Clock.Now()); err != nil {
			return AttemptResult{Injected: true}, fmt.Errorf("transition episode to confirmed: %w", err)
		}
		return AttemptResult{Injected: true, Confirmed: true}, nil
	}
	if _, err := db.ExecContext(ctx, `UPDATE failure_episode SET last_outcome = ?, updated_at = ? WHERE id = ?`, "confirmation_timeout", formatTimestamp(spec.Clock.Now()), spec.EpisodeID); err != nil {
		return AttemptResult{Injected: true}, fmt.Errorf("record confirmation timeout outcome: %w", err)
	}
	if err := state.TransitionEpisode(ctx, db, spec.EpisodeID, state.EpisodeStateDue, spec.Clock.Now()); err != nil {
		return AttemptResult{Injected: true}, fmt.Errorf("transition episode to due after confirmation timeout: %w", err)
	}
	return AttemptResult{Injected: true}, nil
}

func validateAttemptSpec(spec AttemptSpec) error {
	if spec.EpisodeID == "" {
		return &SafetyValidationError{Field: "episode_id", Reason: "must not be empty"}
	}
	if spec.HolderID == "" {
		return &SafetyValidationError{Field: "holder_id", Reason: "must not be empty"}
	}
	if spec.RunnerKind == "" {
		return &SafetyValidationError{Field: "runner_kind", Reason: "must not be empty"}
	}
	if spec.LeaseTTL <= 0 {
		return &SafetyValidationError{Field: "lease_ttl", Reason: "must be positive"}
	}
	if spec.Clock == nil {
		return &SafetyValidationError{Field: "clock", Reason: "must not be nil"}
	}
	if spec.Detector == nil {
		return &SafetyValidationError{Field: "detector", Reason: "must not be nil"}
	}
	if spec.Injector == nil {
		return &SafetyValidationError{Field: "injector", Reason: "must not be nil"}
	}
	if spec.Semaphore == nil {
		return &SafetyValidationError{Field: "semaphore", Reason: "must not be nil"}
	}
	policy := config.EffectiveRetryPolicy(spec.Config, "")
	if policy.ConfirmationWindow <= 0 {
		return &SafetyValidationError{Field: "confirmation_window", Reason: "must be positive"}
	}
	return nil
}

type episodeSafetySnapshot struct {
	Identity TargetIdentity
	Evidence RecoveryEvidence
}

func readEpisodeForSafety(ctx context.Context, db *sql.DB, episodeID string) (episodeSafetySnapshot, error) {
	var snapshot episodeSafetySnapshot
	var episodeState string
	err := db.QueryRowContext(ctx, `SELECT target_id, session_id, stable_terminal_id, pane_id, adapter, agent, failure_kind, classification, state FROM failure_episode WHERE id = ?`, episodeID).Scan(
		&snapshot.Identity.TargetID,
		&snapshot.Identity.SessionID,
		&snapshot.Identity.StableTerminalID,
		&snapshot.Identity.PaneID,
		&snapshot.Evidence.Adapter,
		&snapshot.Evidence.Agent,
		&snapshot.Evidence.FailureKind,
		&snapshot.Evidence.Classification,
		&episodeState,
	)
	if err != nil {
		if err == sql.ErrNoRows {
			return episodeSafetySnapshot{}, state.ErrEpisodeNotActive
		}
		return episodeSafetySnapshot{}, fmt.Errorf("read failure episode safety snapshot: %w", err)
	}
	return snapshot, nil
}

func revalidateJIT(ctx context.Context, detector Detector, expected episodeSafetySnapshot) error {
	current, err := detector.Snapshot(ctx, expected.Identity)
	if err != nil {
		return fmt.Errorf("%w: detector snapshot: %w", ErrJITRevalidation, err)
	}
	if current.Identity != expected.Identity {
		return fmt.Errorf("%w: identity changed", ErrJITRevalidation)
	}
	if current.Evidence != expected.Evidence {
		return fmt.Errorf("%w: evidence changed", ErrJITRevalidation)
	}
	if !current.Parked || current.Status != TargetStatusParked {
		return fmt.Errorf("%w: target is not parked", ErrJITRevalidation)
	}
	return nil
}

func setConfirmationDeadline(ctx context.Context, db *sql.DB, episodeID string, deadline, now time.Time) error {
	res, err := db.ExecContext(ctx, `UPDATE failure_episode SET confirmation_deadline_at = ?, updated_at = ? WHERE id = ?`, formatTimestamp(deadline), formatTimestamp(now), episodeID)
	if err != nil {
		return fmt.Errorf("set confirmation deadline: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("read confirmation deadline result: %w", err)
	}
	if rows != 1 {
		return state.ErrEpisodeNotActive
	}
	return nil
}

func checkSameTargetConfirmation(ctx context.Context, detector Detector, target TargetIdentity, deadline time.Time, clk clock.Clock) (bool, error) {
	status, err := detector.Status(ctx, target)
	if err != nil {
		return false, fmt.Errorf("check confirmation status: %w", err)
	}
	if status.Identity != target {
		return false, ErrConfirmationMismatch
	}
	if clk.Now().After(deadline) {
		return false, nil
	}
	return status.Status == TargetStatusWorking, nil
}
