package state

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

const (
	DefaultRetentionMaxAge  = 30 * 24 * time.Hour
	DefaultRetentionMaxRows = 1000
)

func PurgeCompleted(ctx context.Context, db *sql.DB, now time.Time, maxAge time.Duration, maxRows int) (int, error) {
	if maxAge <= 0 {
		maxAge = DefaultRetentionMaxAge
	}
	if maxRows <= 0 {
		maxRows = DefaultRetentionMaxRows
	}
	cutoff := formatTimestamp(now.Add(-maxAge))
	purged := 0
	err := withImmediateTx(ctx, db, func(conn *sql.Conn) error {
		res, err := conn.ExecContext(ctx, `
DELETE FROM failure_episode
WHERE completed_at IS NOT NULL
  AND state IN ('confirmed', 'acknowledged', 'superseded', 'cancelled')
  AND (
    completed_at < ?
    OR id NOT IN (
      SELECT id FROM failure_episode
      WHERE completed_at IS NOT NULL
        AND state IN ('confirmed', 'acknowledged', 'superseded', 'cancelled')
      ORDER BY completed_at DESC, id DESC
      LIMIT ?
    )
  )`, cutoff, maxRows)
		if err != nil {
			return fmt.Errorf("purge completed failure episodes: %w", err)
		}
		rows, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("read retention purge result: %w", err)
		}
		purged = int(rows)
		return nil
	})
	return purged, err
}
