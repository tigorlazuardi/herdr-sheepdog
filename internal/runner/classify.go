package runner

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/adapter"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/config"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/recovery"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/state"
)

type episodeCandidate struct {
	Identity recovery.TargetIdentity
	Evidence recovery.RecoveryEvidence
	Spec     state.EpisodeSpec
	DueAt    time.Time
	DueNow   bool
}

func identityFor(sessionID, stableInstanceID, paneID string) recovery.TargetIdentity {
	return recovery.TargetIdentity{
		TargetID:         sessionID + ":" + stableInstanceID,
		SessionID:        sessionID,
		StableTerminalID: stableInstanceID,
		PaneID:           paneID,
	}
}

func classifyCandidate(cfg config.Config, sessionID, stableInstanceID, agentKind, paneID, detectionText string, now time.Time) (episodeCandidate, bool, error) {
	if strings.TrimSpace(detectionText) == "" || strings.TrimSpace(sessionID) == "" || strings.TrimSpace(stableInstanceID) == "" || strings.TrimSpace(agentKind) == "" || strings.TrimSpace(paneID) == "" {
		return episodeCandidate{}, false, nil
	}
	ad, ok := adapter.Lookup(agentKind)
	if !ok {
		return episodeCandidate{}, false, nil
	}
	classification, ok := ad.Classify(detectionText)
	if !ok || !classification.Matched {
		return episodeCandidate{}, false, nil
	}

	policy := config.EffectiveRetryPolicy(cfg, agentKind)
	failureKind := string(classification.Kind)
	var parsedReset *time.Time
	if failureKind == state.FailureKindRateLimit {
		if reset, ok := ad.ParseReset(detectionText); ok {
			resolved := resolveReset(reset, now)
			if !resolved.IsZero() {
				parsedReset = &resolved
			}
		}
	}
	dueAt, timingSource, err := recovery.ComputeNextDueTime(failureKind, 0, policy, parsedReset, now)
	if err != nil {
		return episodeCandidate{}, false, err
	}
	identity := identityFor(sessionID, stableInstanceID, paneID)
	evidence := recovery.RecoveryEvidence{Adapter: ad.Name(), Agent: agentKind, FailureKind: failureKind, Classification: adapter.FinalLine(detectionText)}
	return episodeCandidate{
		Identity: identity,
		Evidence: evidence,
		Spec: state.EpisodeSpec{
			ID:               newEpisodeID(),
			TargetID:         identity.TargetID,
			SessionID:        identity.SessionID,
			StableTerminalID: identity.StableTerminalID,
			PaneID:           identity.PaneID,
			Adapter:          evidence.Adapter,
			Agent:            evidence.Agent,
			FailureKind:      evidence.FailureKind,
			Classification:   evidence.Classification,
			TimingSource:     timingSource,
			DueAt:            &dueAt,
		},
		DueAt:  dueAt,
		DueNow: !dueAt.After(now),
	}, true, nil
}

func resolveReset(reset adapter.Reset, now time.Time) time.Time {
	if reset.After > 0 {
		return now.Add(reset.After)
	}
	if reset.ClockSet {
		candidate := time.Date(now.Year(), now.Month(), now.Day(), reset.Clock.Hour, reset.Clock.Minute, 0, 0, now.Location())
		if !candidate.After(now) {
			candidate = candidate.Add(24 * time.Hour)
		}
		return candidate
	}
	return time.Time{}
}

func createEpisodeIfAbsent(ctx context.Context, db *sql.DB, candidate episodeCandidate, now time.Time) (string, bool, error) {
	var existing string
	err := db.QueryRowContext(ctx, `SELECT id FROM failure_episode WHERE target_id = ? AND state NOT IN (?, ?, ?, ?) ORDER BY created_at ASC LIMIT 1`,
		candidate.Identity.TargetID,
		state.EpisodeStateConfirmed,
		state.EpisodeStateAcknowledged,
		state.EpisodeStateSuperseded,
		state.EpisodeStateCancelled,
	).Scan(&existing)
	if err == nil {
		return existing, false, nil
	}
	if err != sql.ErrNoRows {
		return "", false, fmt.Errorf("query active failure episode: %w", err)
	}
	if err := state.CreateEpisode(ctx, db, candidate.Spec, now); err != nil {
		return "", false, err
	}
	return candidate.Spec.ID, true, nil
}

func episodeDueNow(ctx context.Context, db *sql.DB, episodeID string, now time.Time) (bool, int, error) {
	var stateText string
	var dueText sql.NullString
	var attempts int
	if err := db.QueryRowContext(ctx, `SELECT state, due_at, attempts FROM failure_episode WHERE id = ?`, episodeID).Scan(&stateText, &dueText, &attempts); err != nil {
		return false, 0, fmt.Errorf("read failure episode due time: %w", err)
	}
	if stateText != state.EpisodeStateDue {
		return false, attempts, nil
	}
	if !dueText.Valid || dueText.String == "" {
		return true, attempts, nil
	}
	dueAt, err := time.Parse(time.RFC3339Nano, dueText.String)
	if err != nil {
		return false, 0, fmt.Errorf("parse failure episode due_at: %w", err)
	}
	return !dueAt.After(now), attempts, nil
}

func newEpisodeID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("ep_%d", time.Now().UnixNano())
	}
	return "ep_" + hex.EncodeToString(b[:])
}
