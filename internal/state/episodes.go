package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/go-jet/jet/v2/qrm"
	. "github.com/go-jet/jet/v2/sqlite"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/state/gen/model"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/state/gen/table"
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
	var due *string
	if spec.DueAt != nil {
		dueText := formatTimestamp(*spec.DueAt)
		due = &dueText
	}
	nowText := formatTimestamp(now)
	id := spec.ID
	stmt := table.FailureEpisode.INSERT(
		table.FailureEpisode.ID,
		table.FailureEpisode.TargetID,
		table.FailureEpisode.SessionID,
		table.FailureEpisode.StableTerminalID,
		table.FailureEpisode.PaneID,
		table.FailureEpisode.Adapter,
		table.FailureEpisode.Agent,
		table.FailureEpisode.FailureKind,
		table.FailureEpisode.Classification,
		table.FailureEpisode.TimingSource,
		table.FailureEpisode.State,
		table.FailureEpisode.Attempts,
		table.FailureEpisode.DueAt,
		table.FailureEpisode.CreatedAt,
		table.FailureEpisode.UpdatedAt,
	).MODEL(model.FailureEpisode{
		ID:               &id,
		TargetID:         spec.TargetID,
		SessionID:        spec.SessionID,
		StableTerminalID: spec.StableTerminalID,
		PaneID:           spec.PaneID,
		Adapter:          spec.Adapter,
		Agent:            spec.Agent,
		FailureKind:      spec.FailureKind,
		Classification:   spec.Classification,
		TimingSource:     spec.TimingSource,
		State:            state,
		Attempts:         0,
		DueAt:            due,
		CreatedAt:        nowText,
		UpdatedAt:        nowText,
	})
	if _, err := stmt.ExecContext(ctx, db); err != nil {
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
		res, err := table.FailureEpisode.
			UPDATE().
			SET(
				table.FailureEpisode.Attempts.SET(table.FailureEpisode.Attempts.ADD(Int(1))),
				table.FailureEpisode.LastAttemptAt.SET(String(nowText)),
				table.FailureEpisode.LastOutcome.SET(String(outcome)),
				table.FailureEpisode.UpdatedAt.SET(String(nowText)),
			).
			WHERE(table.FailureEpisode.ID.EQ(String(episodeID))).
			ExecContext(ctx, conn)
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

func episodeState(ctx context.Context, q qrm.Queryable, episodeID string) (string, error) {
	stmt := SELECT(table.FailureEpisode.State).
		FROM(table.FailureEpisode).
		WHERE(table.FailureEpisode.ID.EQ(String(episodeID)))
	var episode model.FailureEpisode
	if err := stmt.QueryContext(ctx, q, &episode); err != nil {
		if errors.Is(err, qrm.ErrNoRows) {
			return "", ErrEpisodeNotActive
		}
		return "", fmt.Errorf("read failure episode state: %w", err)
	}
	return episode.State, nil
}

func setEpisodeState(ctx context.Context, conn *sql.Conn, episodeID, toState string, now time.Time, stateTimestampColumn string) error {
	nowText := formatTimestamp(now)
	assignments := []ColumnAssigment{
		table.FailureEpisode.State.SET(String(toState)),
		table.FailureEpisode.UpdatedAt.SET(String(nowText)),
	}
	if isCompletedTerminalState(toState) {
		// Preserve any prior completed_at (COALESCE(completed_at, nowText)); a
		// non-terminal target left completed_at unchanged, so only assign here.
		assignments = append(assignments, table.FailureEpisode.CompletedAt.SET(
			StringExp(Func("COALESCE", table.FailureEpisode.CompletedAt, String(nowText))),
		))
	}
	switch stateTimestampColumn {
	case "":
		// no state-specific timestamp column requested
	case "acknowledged_at":
		assignments = append(assignments, table.FailureEpisode.AcknowledgedAt.SET(String(nowText)))
	case "superseded_at":
		assignments = append(assignments, table.FailureEpisode.SupersededAt.SET(String(nowText)))
	default:
		return fmt.Errorf("unsupported state timestamp column %q", stateTimestampColumn)
	}
	res, err := table.FailureEpisode.
		UPDATE().
		SET(assignments[0], toAnySlice(assignments[1:])...).
		WHERE(table.FailureEpisode.ID.EQ(String(episodeID))).
		ExecContext(ctx, conn)
	if err != nil {
		return fmt.Errorf("transition failure episode: %w", err)
	}
	return expectOneRow(res, "transition failure episode")
}

func toAnySlice(assignments []ColumnAssigment) []any {
	out := make([]any, len(assignments))
	for i, a := range assignments {
		out[i] = a
	}
	return out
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
