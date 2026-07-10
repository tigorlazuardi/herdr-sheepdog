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
		var pending struct {
			Count int `alias:"count"`
		}
		countStmt := SELECT(COUNT(STAR).AS("count")).
			FROM(table.OneShotOverride).
			WHERE(
				table.OneShotOverride.EpisodeID.EQ(String(episodeID)).
					AND(table.OneShotOverride.ConsumedAt.IS_NULL()),
			)
		if err := countStmt.QueryContext(ctx, conn, &pending); err != nil {
			return fmt.Errorf("count pending one-shot overrides: %w", err)
		}
		if pending.Count > 0 {
			return ErrOverrideAlreadyPending
		}
		overrideID := id
		insertStmt := table.OneShotOverride.INSERT(
			table.OneShotOverride.ID,
			table.OneShotOverride.EpisodeID,
			table.OneShotOverride.ResumeAt,
			table.OneShotOverride.CreatedAt,
		).MODEL(model.OneShotOverride{
			ID:        &overrideID,
			EpisodeID: episodeID,
			ResumeAt:  formatTimestamp(resumeAt),
			CreatedAt: formatTimestamp(now),
		})
		if _, err := insertStmt.ExecContext(ctx, conn); err != nil {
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
		res, err := table.OneShotOverride.
			UPDATE().
			SET(table.OneShotOverride.ConsumedAt.SET(String(nowText))).
			WHERE(
				table.OneShotOverride.ID.EQ(String(id)).
					AND(table.OneShotOverride.ConsumedAt.IS_NULL()),
			).
			ExecContext(ctx, conn)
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
