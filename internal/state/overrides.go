package state

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// CreateOneShotOverride rejects creation when an episode already has a pending
// unconsumed override. The spec only says one override should logically apply;
// rejecting makes duplicate CLI input explicit instead of silently changing time.
func CreateOneShotOverride(ctx context.Context, db *sql.DB, id, episodeID string, resumeAt, now time.Time) error {
	if err := validateNonEmpty("id", id); err != nil {
		return err
	}
	if err := validateNonEmpty("episode_id", episodeID); err != nil {
		return err
	}
	return withImmediateTx(ctx, db, func(conn *sql.Conn) error {
		state, err := episodeState(ctx, conn, episodeID)
		if err != nil {
			return err
		}
		if !isOverrideActiveState(state) {
			return ErrEpisodeNotActive
		}
		var pending int
		if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM one_shot_override WHERE episode_id = ? AND consumed_at IS NULL`, episodeID).Scan(&pending); err != nil {
			return fmt.Errorf("count pending one-shot overrides: %w", err)
		}
		if pending > 0 {
			return ErrOverrideAlreadyPending
		}
		_, err = conn.ExecContext(ctx, `INSERT INTO one_shot_override (id, episode_id, resume_at, created_at) VALUES (?, ?, ?, ?)`, id, episodeID, formatTimestamp(resumeAt), formatTimestamp(now))
		if err != nil {
			return fmt.Errorf("create one-shot override: %w", err)
		}
		return nil
	})
}

func ConsumeOneShotOverride(ctx context.Context, db *sql.DB, id string, now time.Time) error {
	if err := validateNonEmpty("id", id); err != nil {
		return err
	}
	nowText := formatTimestamp(now)
	return withImmediateTx(ctx, db, func(conn *sql.Conn) error {
		res, err := conn.ExecContext(ctx, `UPDATE one_shot_override SET consumed_at = ? WHERE id = ? AND consumed_at IS NULL`, nowText, id)
		if err != nil {
			return fmt.Errorf("consume one-shot override: %w", err)
		}
		rows, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("read one-shot override consume result: %w", err)
		}
		if rows != 1 {
			return ErrOverrideNotPending
		}
		return nil
	})
}
