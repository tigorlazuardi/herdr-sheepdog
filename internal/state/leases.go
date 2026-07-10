package state

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type LeaseSpec struct {
	TargetID         string
	SessionID        string
	StableTerminalID string
	PaneID           string
	HolderID         string
	RunnerKind       string
}

func AcquireLease(ctx context.Context, db *sql.DB, spec LeaseSpec, now time.Time, ttl time.Duration) (bool, error) {
	if err := validateLeaseSpec(spec); err != nil {
		return false, err
	}
	if ttl <= 0 {
		return false, &ValidationError{Field: "ttl", Reason: "must be positive"}
	}

	acquired := false
	nowText := formatTimestamp(now)
	expiresText := formatTimestamp(now.Add(ttl))
	err := withImmediateTx(ctx, db, func(conn *sql.Conn) error {
		res, err := conn.ExecContext(ctx, `
INSERT INTO recovery_lease (target_id, session_id, stable_terminal_id, pane_id, holder_id, runner_kind, acquired_at, expires_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(target_id) DO UPDATE SET
    session_id = excluded.session_id,
    stable_terminal_id = excluded.stable_terminal_id,
    pane_id = excluded.pane_id,
    holder_id = excluded.holder_id,
    runner_kind = excluded.runner_kind,
    acquired_at = excluded.acquired_at,
    expires_at = excluded.expires_at,
    updated_at = excluded.updated_at
WHERE recovery_lease.expires_at <= ?`,
			spec.TargetID, spec.SessionID, spec.StableTerminalID, spec.PaneID, spec.HolderID, spec.RunnerKind, nowText, expiresText, nowText, nowText)
		if err != nil {
			return fmt.Errorf("acquire recovery lease: %w", err)
		}
		rows, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("read recovery lease acquire result: %w", err)
		}
		acquired = rows == 1
		return nil
	})
	return acquired, err
}

func RenewLease(ctx context.Context, db *sql.DB, targetID, holderID string, now time.Time, ttl time.Duration) error {
	if err := validateNonEmpty("target_id", targetID); err != nil {
		return err
	}
	if err := validateNonEmpty("holder_id", holderID); err != nil {
		return err
	}
	if ttl <= 0 {
		return &ValidationError{Field: "ttl", Reason: "must be positive"}
	}
	nowText := formatTimestamp(now)
	expiresText := formatTimestamp(now.Add(ttl))
	return withImmediateTx(ctx, db, func(conn *sql.Conn) error {
		res, err := conn.ExecContext(ctx, `UPDATE recovery_lease SET expires_at = ?, updated_at = ? WHERE target_id = ? AND holder_id = ?`, expiresText, nowText, targetID, holderID)
		if err != nil {
			return fmt.Errorf("renew recovery lease: %w", err)
		}
		rows, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("read recovery lease renew result: %w", err)
		}
		if rows != 1 {
			return ErrLeaseNotHeld
		}
		return nil
	})
}

func ReleaseLease(ctx context.Context, db *sql.DB, targetID, holderID string) error {
	if err := validateNonEmpty("target_id", targetID); err != nil {
		return err
	}
	if err := validateNonEmpty("holder_id", holderID); err != nil {
		return err
	}
	return withImmediateTx(ctx, db, func(conn *sql.Conn) error {
		res, err := conn.ExecContext(ctx, `DELETE FROM recovery_lease WHERE target_id = ? AND holder_id = ?`, targetID, holderID)
		if err != nil {
			return fmt.Errorf("release recovery lease: %w", err)
		}
		rows, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("read recovery lease release result: %w", err)
		}
		if rows != 1 {
			return ErrLeaseNotHeld
		}
		return nil
	})
}

func validateLeaseSpec(spec LeaseSpec) error {
	for field, value := range map[string]string{
		"target_id":          spec.TargetID,
		"session_id":         spec.SessionID,
		"stable_terminal_id": spec.StableTerminalID,
		"pane_id":            spec.PaneID,
		"holder_id":          spec.HolderID,
	} {
		if err := validateNonEmpty(field, value); err != nil {
			return err
		}
	}
	return validateOneOf("runner_kind", spec.RunnerKind, allowedRunnerKinds)
}
