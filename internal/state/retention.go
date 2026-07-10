package state

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	. "github.com/go-jet/jet/v2/sqlite"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/state/gen/table"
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
	terminalStates := []Expression{
		String(EpisodeStateConfirmed),
		String(EpisodeStateAcknowledged),
		String(EpisodeStateSuperseded),
		String(EpisodeStateCancelled),
	}
	completedTerminal := table.FailureEpisode.CompletedAt.IS_NOT_NULL().
		AND(table.FailureEpisode.State.IN(terminalStates...))
	recentKeep := SELECT(table.FailureEpisode.ID).
		FROM(table.FailureEpisode).
		WHERE(completedTerminal).
		ORDER_BY(table.FailureEpisode.CompletedAt.DESC(), table.FailureEpisode.ID.DESC()).
		LIMIT(int64(maxRows))
	err := withImmediateTx(ctx, db, func(conn *sql.Conn) error {
		res, err := table.FailureEpisode.
			DELETE().
			WHERE(
				completedTerminal.AND(
					table.FailureEpisode.CompletedAt.LT(String(cutoff)).
						OR(table.FailureEpisode.ID.NOT_IN(recentKeep)),
				),
			).
			ExecContext(ctx, conn)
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
