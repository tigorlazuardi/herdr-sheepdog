package state

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	. "github.com/go-jet/jet/v2/sqlite"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/state/gen/model"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/state/gen/table"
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
		lease := model.RecoveryLease{
			TargetID:         &spec.TargetID,
			SessionID:        spec.SessionID,
			StableTerminalID: spec.StableTerminalID,
			PaneID:           spec.PaneID,
			HolderID:         spec.HolderID,
			RunnerKind:       spec.RunnerKind,
			AcquiredAt:       nowText,
			ExpiresAt:        expiresText,
			UpdatedAt:        nowText,
		}
		res, err := table.RecoveryLease.
			INSERT(table.RecoveryLease.AllColumns).
			MODEL(lease).
			ON_CONFLICT(table.RecoveryLease.TargetID).
			DO_UPDATE(
				SET(
					table.RecoveryLease.SessionID.SET(table.RecoveryLease.EXCLUDED.SessionID),
					table.RecoveryLease.StableTerminalID.SET(table.RecoveryLease.EXCLUDED.StableTerminalID),
					table.RecoveryLease.PaneID.SET(table.RecoveryLease.EXCLUDED.PaneID),
					table.RecoveryLease.HolderID.SET(table.RecoveryLease.EXCLUDED.HolderID),
					table.RecoveryLease.RunnerKind.SET(table.RecoveryLease.EXCLUDED.RunnerKind),
					table.RecoveryLease.AcquiredAt.SET(table.RecoveryLease.EXCLUDED.AcquiredAt),
					table.RecoveryLease.ExpiresAt.SET(table.RecoveryLease.EXCLUDED.ExpiresAt),
					table.RecoveryLease.UpdatedAt.SET(table.RecoveryLease.EXCLUDED.UpdatedAt),
				).WHERE(table.RecoveryLease.ExpiresAt.LT_EQ(String(nowText))),
			).
			ExecContext(ctx, conn)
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
		res, err := table.RecoveryLease.
			UPDATE(table.RecoveryLease.ExpiresAt, table.RecoveryLease.UpdatedAt).
			SET(expiresText, nowText).
			WHERE(
				table.RecoveryLease.TargetID.EQ(String(targetID)).
					AND(table.RecoveryLease.HolderID.EQ(String(holderID))),
			).
			ExecContext(ctx, conn)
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
		res, err := table.RecoveryLease.
			DELETE().
			WHERE(
				table.RecoveryLease.TargetID.EQ(String(targetID)).
					AND(table.RecoveryLease.HolderID.EQ(String(holderID))),
			).
			ExecContext(ctx, conn)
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
