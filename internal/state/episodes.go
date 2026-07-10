package state

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type EpisodeSpec struct {
	ID               string
	TargetID         string
	SessionID        string
	StableTerminalID string
	PaneID           string
	Adapter          string
	Agent            string
	FailureKind      string
	Classification   string
	TimingSource     string
	DueAt            *time.Time
}

func CreateEpisode(ctx context.Context, db *sql.DB, spec EpisodeSpec, now time.Time) error {
	if err := validateEpisodeSpec(spec); err != nil {
		return err
	}
	state := EpisodeStateWaiting
	if spec.DueAt == nil || !spec.DueAt.After(now) {
		state = EpisodeStateDue
	}
	var due any
	if spec.DueAt != nil {
		due = formatTimestamp(*spec.DueAt)
	}
	nowText := formatTimestamp(now)
	_, err := db.ExecContext(ctx, `
INSERT INTO failure_episode (id, target_id, session_id, stable_terminal_id, pane_id, adapter, agent, failure_kind, classification, timing_source, state, attempts, due_at, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?)`,
		spec.ID, spec.TargetID, spec.SessionID, spec.StableTerminalID, spec.PaneID, spec.Adapter, spec.Agent, spec.FailureKind, spec.Classification, spec.TimingSource, state, due, nowText, nowText)
	if err != nil {
		return fmt.Errorf("create failure episode: %w", err)
	}
	return nil
}

func TransitionEpisode(ctx context.Context, db *sql.DB, episodeID, toState string, now time.Time) error {
	if err := validateNonEmpty("episode_id", episodeID); err != nil {
		return err
	}
	if err := validateOneOf("state", toState, allowedEpisodeStates); err != nil {
		return err
	}
	return withImmediateTx(ctx, db, func(conn *sql.Conn) error {
		from, err := episodeState(ctx, conn, episodeID)
		if err != nil {
			return err
		}
		if !canTransition(from, toState) {
			return &InvalidTransitionError{From: from, To: toState}
		}
		return setEpisodeState(ctx, conn, episodeID, toState, now, "")
	})
}

func RecordEpisodeAttempt(ctx context.Context, db *sql.DB, episodeID string, now time.Time, outcome string) error {
	if err := validateNonEmpty("episode_id", episodeID); err != nil {
		return err
	}
	if err := validateNonEmpty("outcome", outcome); err != nil {
		return err
	}
	nowText := formatTimestamp(now)
	return withImmediateTx(ctx, db, func(conn *sql.Conn) error {
		state, err := episodeState(ctx, conn, episodeID)
		if err != nil {
			return err
		}
		if state != EpisodeStateAttempting && state != EpisodeStateConfirming {
			return &InvalidTransitionError{From: state, To: "record_attempt"}
		}
		res, err := conn.ExecContext(ctx, `UPDATE failure_episode SET attempts = attempts + 1, last_attempt_at = ?, last_outcome = ?, updated_at = ? WHERE id = ?`, nowText, outcome, nowText, episodeID)
		if err != nil {
			return fmt.Errorf("record failure episode attempt: %w", err)
		}
		return expectOneRow(res, "record failure episode attempt")
	})
}

func AcknowledgeEpisode(ctx context.Context, db *sql.DB, episodeID string, now time.Time) error {
	if err := validateNonEmpty("episode_id", episodeID); err != nil {
		return err
	}
	return withImmediateTx(ctx, db, func(conn *sql.Conn) error {
		from, err := episodeState(ctx, conn, episodeID)
		if err != nil {
			return err
		}
		if from != EpisodeStateNeedsAttention {
			return &InvalidTransitionError{From: from, To: EpisodeStateAcknowledged}
		}
		return setEpisodeState(ctx, conn, episodeID, EpisodeStateAcknowledged, now, "acknowledged_at")
	})
}

func SupersedeEpisode(ctx context.Context, db *sql.DB, episodeID string, now time.Time) error {
	if err := validateNonEmpty("episode_id", episodeID); err != nil {
		return err
	}
	return withImmediateTx(ctx, db, func(conn *sql.Conn) error {
		from, err := episodeState(ctx, conn, episodeID)
		if err != nil {
			return err
		}
		if isCompletedTerminalState(from) || from == EpisodeStateNeedsAttention {
			return &InvalidTransitionError{From: from, To: EpisodeStateSuperseded}
		}
		return setEpisodeState(ctx, conn, episodeID, EpisodeStateSuperseded, now, "superseded_at")
	})
}

func episodeState(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, episodeID string) (string, error) {
	var state string
	if err := q.QueryRowContext(ctx, `SELECT state FROM failure_episode WHERE id = ?`, episodeID).Scan(&state); err != nil {
		if err == sql.ErrNoRows {
			return "", ErrEpisodeNotActive
		}
		return "", fmt.Errorf("read failure episode state: %w", err)
	}
	return state, nil
}

func setEpisodeState(ctx context.Context, conn *sql.Conn, episodeID, toState string, now time.Time, stateTimestampColumn string) error {
	nowText := formatTimestamp(now)
	completedAt := any(nil)
	if isCompletedTerminalState(toState) {
		completedAt = nowText
	}
	query := `UPDATE failure_episode SET state = ?, updated_at = ?, completed_at = COALESCE(completed_at, ?)`
	args := []any{toState, nowText, completedAt}
	if stateTimestampColumn != "" {
		query += `, ` + stateTimestampColumn + ` = ?`
		args = append(args, nowText)
	}
	query += ` WHERE id = ?`
	args = append(args, episodeID)
	res, err := conn.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("transition failure episode: %w", err)
	}
	return expectOneRow(res, "transition failure episode")
}

func expectOneRow(res sql.Result, operation string) error {
	rows, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("read %s result: %w", operation, err)
	}
	if rows != 1 {
		return ErrEpisodeNotActive
	}
	return nil
}

func canTransition(from, to string) bool {
	if from == to {
		return true
	}
	if isCompletedTerminalState(from) {
		return false
	}
	switch from {
	case EpisodeStateWaiting:
		return to == EpisodeStateDue || to == EpisodeStateCancelled || to == EpisodeStateSuperseded
	case EpisodeStateDue:
		return to == EpisodeStateAttempting || to == EpisodeStateCancelled || to == EpisodeStateSuperseded || to == EpisodeStateNeedsAttention
	case EpisodeStateAttempting:
		return to == EpisodeStateConfirming || to == EpisodeStateDue || to == EpisodeStateNeedsAttention || to == EpisodeStateCancelled || to == EpisodeStateSuperseded
	case EpisodeStateConfirming:
		return to == EpisodeStateConfirmed || to == EpisodeStateDue || to == EpisodeStateNeedsAttention || to == EpisodeStateCancelled || to == EpisodeStateSuperseded
	case EpisodeStateNeedsAttention:
		return to == EpisodeStateAcknowledged
	default:
		return false
	}
}

func validateEpisodeSpec(spec EpisodeSpec) error {
	for field, value := range map[string]string{
		"id":                 spec.ID,
		"target_id":          spec.TargetID,
		"session_id":         spec.SessionID,
		"stable_terminal_id": spec.StableTerminalID,
		"pane_id":            spec.PaneID,
		"adapter":            spec.Adapter,
		"agent":              spec.Agent,
		"classification":     spec.Classification,
	} {
		if err := validateNonEmpty(field, value); err != nil {
			return err
		}
	}
	if err := validateOneOf("failure_kind", spec.FailureKind, allowedFailureKinds); err != nil {
		return err
	}
	return validateOneOf("timing_source", spec.TimingSource, allowedTimingSources)
}
