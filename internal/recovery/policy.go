package recovery

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/config"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/state"
)

const maxRetrySpacing = 15 * time.Minute

var (
	ErrInvalidPolicyInput  = errors.New("invalid recovery policy input")
	ErrInvalidOverrideSpec = errors.New("invalid one-shot override input")
)

type ValidationError struct {
	Field  string
	Reason string
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("%v: %s: %s", ErrInvalidPolicyInput, e.Field, e.Reason)
}

func (e *ValidationError) Unwrap() error { return ErrInvalidPolicyInput }

type OverrideValidationError struct {
	Field  string
	Reason string
}

func (e *OverrideValidationError) Error() string {
	return fmt.Sprintf("%v: %s: %s", ErrInvalidOverrideSpec, e.Field, e.Reason)
}

func (e *OverrideValidationError) Unwrap() error { return ErrInvalidOverrideSpec }

type OverrideSpec struct {
	ID          string
	EpisodeID   string
	ResumeAt    *time.Time
	ResumeAfter time.Duration
}

func ComputeNextDueTime(failureKind string, attemptsSoFar int, policy config.RetryPolicy, parsedReset *time.Time, now time.Time) (time.Time, string, error) {
	if attemptsSoFar < 0 {
		return time.Time{}, "", &ValidationError{Field: "attempts", Reason: "must be non-negative"}
	}
	switch failureKind {
	case state.FailureKindRateLimit:
		if parsedReset != nil {
			return parsedReset.Add(policy.SafetyMargin), state.TimingSourceParsedReset, nil
		}
		return retryPolicyDue(attemptsSoFar, policy, now)
	case state.FailureKindTransient:
		if attemptsSoFar == 0 {
			return now, state.TimingSourceImmediate, nil
		}
		return retryPolicyDue(attemptsSoFar-1, policy, now)
	default:
		return time.Time{}, "", &ValidationError{Field: "failure_kind", Reason: "unsupported value " + failureKind}
	}
}

func IsExhausted(attemptsSoFar int, createdAt, computedDueAt time.Time, policy config.RetryPolicy) bool {
	if attemptsSoFar >= policy.MaxAttempts {
		return true
	}
	return computedDueAt.After(createdAt.Add(policy.MaxWait))
}

func TransitionEpisodeIfExhausted(ctx context.Context, db *sql.DB, episodeID string, computedDueAt time.Time, policy config.RetryPolicy, now time.Time) (bool, error) {
	if episodeID == "" {
		return false, &ValidationError{Field: "episode_id", Reason: "must not be empty"}
	}
	var attempts int
	var createdAtText string
	var episodeState string
	if err := db.QueryRowContext(ctx, `SELECT attempts, created_at, state FROM failure_episode WHERE id = ?`, episodeID).Scan(&attempts, &createdAtText, &episodeState); err != nil {
		if err == sql.ErrNoRows {
			return false, state.ErrEpisodeNotActive
		}
		return false, fmt.Errorf("read failure episode for exhaustion: %w", err)
	}
	createdAt, err := time.Parse(time.RFC3339Nano, createdAtText)
	if err != nil {
		return false, fmt.Errorf("parse failure episode created_at: %w", err)
	}
	if !IsExhausted(attempts, createdAt, computedDueAt, policy) {
		return false, nil
	}
	if episodeState == state.EpisodeStateNeedsAttention {
		return true, nil
	}
	if episodeState == state.EpisodeStateWaiting {
		if err := state.TransitionEpisode(ctx, db, episodeID, state.EpisodeStateDue, now); err != nil {
			return false, fmt.Errorf("transition waiting episode to due before needs attention: %w", err)
		}
	}
	if err := state.TransitionEpisode(ctx, db, episodeID, state.EpisodeStateNeedsAttention, now); err != nil {
		return false, fmt.Errorf("transition exhausted episode to needs attention: %w", err)
	}
	return true, nil
}

func ApplyOneShotOverride(ctx context.Context, db *sql.DB, spec OverrideSpec, now time.Time) (time.Time, error) {
	resumeAt, err := resolveOverrideResumeAt(spec, now)
	if err != nil {
		return time.Time{}, err
	}
	if err := state.CreateOneShotOverride(ctx, db, spec.ID, spec.EpisodeID, resumeAt, now); err != nil {
		return time.Time{}, fmt.Errorf("create one-shot override: %w", err)
	}
	episodeState := state.EpisodeStateDue
	if resumeAt.After(now) {
		episodeState = state.EpisodeStateWaiting
	}
	res, err := db.ExecContext(ctx, `UPDATE failure_episode SET due_at = ?, timing_source = ?, state = ?, updated_at = ? WHERE id = ?`, formatTimestamp(resumeAt), state.TimingSourceOneShotOverride, episodeState, formatTimestamp(now), spec.EpisodeID)
	if err != nil {
		return time.Time{}, fmt.Errorf("apply one-shot override timing: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return time.Time{}, fmt.Errorf("read one-shot override timing result: %w", err)
	}
	if rows != 1 {
		return time.Time{}, state.ErrEpisodeNotActive
	}
	if err := state.ConsumeOneShotOverride(ctx, db, spec.ID, now); err != nil {
		return time.Time{}, fmt.Errorf("consume one-shot override: %w", err)
	}
	return resumeAt, nil
}

func retryPolicyDue(sequenceIndex int, policy config.RetryPolicy, now time.Time) (time.Time, string, error) {
	if len(policy.BackoffSequence) == 0 {
		return time.Time{}, "", &ValidationError{Field: "backoff_sequence", Reason: "must not be empty"}
	}
	if sequenceIndex < 0 {
		sequenceIndex = 0
	}
	if sequenceIndex >= len(policy.BackoffSequence) {
		sequenceIndex = len(policy.BackoffSequence) - 1
	}
	delay := policy.BackoffSequence[sequenceIndex]
	if delay <= 0 {
		return time.Time{}, "", &ValidationError{Field: fmt.Sprintf("backoff_sequence[%d]", sequenceIndex), Reason: "must be positive"}
	}
	if delay > maxRetrySpacing {
		delay = maxRetrySpacing
	}
	if policy.MaxWait > 0 && delay > policy.MaxWait {
		delay = policy.MaxWait
	}
	return now.Add(delay), state.TimingSourceRetryPolicy, nil
}

func resolveOverrideResumeAt(spec OverrideSpec, now time.Time) (time.Time, error) {
	if spec.ID == "" {
		return time.Time{}, &OverrideValidationError{Field: "id", Reason: "must not be empty"}
	}
	if spec.EpisodeID == "" {
		return time.Time{}, &OverrideValidationError{Field: "episode_id", Reason: "must not be empty"}
	}
	hasResumeAt := spec.ResumeAt != nil
	hasResumeAfter := spec.ResumeAfter != 0
	if hasResumeAt == hasResumeAfter {
		return time.Time{}, &OverrideValidationError{Field: "resume", Reason: "provide exactly one of resume_at or resume_after"}
	}
	if hasResumeAt {
		if spec.ResumeAt.IsZero() {
			return time.Time{}, &OverrideValidationError{Field: "resume_at", Reason: "must not be zero"}
		}
		return *spec.ResumeAt, nil
	}
	if spec.ResumeAfter < 0 {
		return time.Time{}, &OverrideValidationError{Field: "resume_after", Reason: "must be positive"}
	}
	return now.Add(spec.ResumeAfter), nil
}

func formatTimestamp(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}
