package runner

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/config"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/herdr"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/recovery"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/state"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/testkit/clock"
)

type DaemonSpec struct {
	DB          *sql.DB
	Client      *herdr.Client
	Sessions    []string
	Config      config.Config
	Clock       clock.Clock
	HolderID    string
	LeaseTTL    time.Duration
	WorkerCount int
	Detector    recovery.Detector
	Injector    recovery.Injector
	Semaphore   *recovery.InjectionSemaphore
}

type DaemonResult struct {
	CreatedEpisodeIDs []string
	EpisodeIDs        []string
	Attempted         int
	Deduped           int
	Moved             int
}

type daemonEventData struct {
	PaneID        string `json:"pane_id"`
	OldPaneID     string `json:"old_pane_id"`
	WorkspaceID   string `json:"workspace_id"`
	Agent         string `json:"agent"`
	AgentID       string `json:"id"`
	Status        string `json:"status"`
	DetectionText string `json:"detection_text"`
}

func RunDaemon(ctx context.Context, spec DaemonSpec) (DaemonResult, error) {
	if spec.DB == nil {
		return DaemonResult{}, fmt.Errorf("db is required")
	}
	if spec.Client == nil {
		return DaemonResult{}, fmt.Errorf("client is required")
	}
	if spec.Injector == nil {
		return DaemonResult{}, fmt.Errorf("injector is required")
	}
	clk := spec.Clock
	if clk == nil {
		clk = clock.Real{}
	}
	if spec.HolderID == "" {
		spec.HolderID = "daemon"
	}
	if spec.LeaseTTL <= 0 {
		spec.LeaseTTL = time.Minute
	}
	if spec.Semaphore == nil {
		spec.Semaphore = recovery.NewInjectionSemaphore()
	}

	provider := ClientSnapshotProvider{Client: spec.Client, Sessions: spec.Sessions}
	snapshot, err := provider.Snapshot(ctx)
	if err != nil {
		return DaemonResult{}, err
	}
	detector := spec.Detector
	snapshotDet, _ := detector.(*snapshotDetector)
	if detector == nil {
		snapshotDet = newSnapshotDetector(provider)
		detector = snapshotDet
	}
	if snapshotDet != nil {
		snapshotDet.Refresh(snapshot)
	}

	runner := daemonRunner{spec: spec, clock: clk, detector: detector, seen: map[string]struct{}{}}
	result := DaemonResult{}
	// Bootstrap classification runs exactly once from the initial snapshot before
	// subscription processing starts. It intentionally does not populate the event
	// replay dedupe map: createEpisodeIfAbsent remains the durable identity guard,
	// and a later real-time event for the same target should still be evaluated for
	// due/attempt state rather than silently suppressed as a replay.
	if err := runner.handleSnapshot(ctx, snapshot, &result); err != nil {
		return result, err
	}

	sub := spec.Client.Subscribe(ctx, herdr.MethodEventsSubscribe, herdr.NewSubscribeParams(spec.Sessions))
	for {
		select {
		case <-ctx.Done():
			return result, nil
		case event, ok := <-sub.Events:
			if !ok {
				if ctx.Err() != nil {
					return result, nil
				}
				return result, nil
			}
			if err := runner.handleEvent(ctx, event, &result); err != nil {
				return result, err
			}
		case err, ok := <-sub.Errors:
			if !ok {
				if ctx.Err() != nil {
					return result, nil
				}
				return result, nil
			}
			// Client.Subscribe owns reconnect, backoff, and resnapshot-before-resubscribe.
			// A transient stream error is therefore telemetry-worthy for future callers but
			// not fatal to this pure runner API; keep consuming the persistent subscription.
			_ = err
		}
	}
}

type daemonRunner struct {
	spec     DaemonSpec
	clock    clock.Clock
	detector recovery.Detector
	seen     map[string]struct{}
}

func (r *daemonRunner) handleEvent(ctx context.Context, event herdr.Event, result *DaemonResult) error {
	switch event.Event {
	case herdr.EventPaneAgentStatus, herdr.EventPaneAgentDetected, herdr.EventPaneCreated:
		return r.handleClassifiableEvent(ctx, event, result)
	case herdr.EventPaneMoved:
		moved, err := r.handlePaneMoved(ctx, event)
		if moved {
			result.Moved++
		}
		return err
	case herdr.EventSessionSnapshot:
		var snapshot SessionSnapshot
		if len(event.Data) == 0 || json.Unmarshal(event.Data, &snapshot) != nil {
			return nil
		}
		if d, ok := r.detector.(*snapshotDetector); ok {
			d.Refresh(snapshot)
		}
		return nil
	default:
		return nil
	}
}

func (r *daemonRunner) handleSnapshot(ctx context.Context, snapshot SessionSnapshot, result *DaemonResult) error {
	now := r.clock.Now()
	for _, session := range snapshot.Sessions {
		for _, agent := range session.Agents {
			if err := r.classifyCreateAndAttempt(ctx, session.Name, agent.ID, agent.Agent, agent.PaneID, agent.DetectionText, now, result); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *daemonRunner) handleClassifiableEvent(ctx context.Context, event herdr.Event, result *DaemonResult) error {
	var data daemonEventData
	if len(event.Data) == 0 || json.Unmarshal(event.Data, &data) != nil {
		return nil
	}
	sessionID := firstNonEmpty(data.WorkspaceID, event.Session)
	key := daemonDedupeKey(event.Event, sessionID, data)
	if _, exists := r.seen[key]; exists {
		result.Deduped++
		return nil
	}
	r.seen[key] = struct{}{}

	if d, ok := r.detector.(*snapshotDetector); ok {
		d.upsertAgent(sessionID, SnapshotAgent{
			ID:            data.AgentID,
			Agent:         data.Agent,
			PaneID:        data.PaneID,
			Status:        herdr.AgentStatus(data.Status),
			DetectionText: data.DetectionText,
		})
	}

	return r.classifyCreateAndAttempt(ctx, sessionID, data.AgentID, data.Agent, data.PaneID, data.DetectionText, r.clock.Now(), result)
}

func (r *daemonRunner) classifyCreateAndAttempt(ctx context.Context, sessionID, agentID, agentKind, paneID, detectionText string, now time.Time, result *DaemonResult) error {
	candidate, ok, err := classifyCandidate(r.spec.Config, sessionID, agentID, agentKind, paneID, detectionText, now)
	if err != nil || !ok {
		return err
	}
	episodeID, created, err := createEpisodeIfAbsent(ctx, r.spec.DB, candidate, now)
	if err != nil {
		return err
	}
	result.EpisodeIDs = append(result.EpisodeIDs, episodeID)
	if created {
		result.CreatedEpisodeIDs = append(result.CreatedEpisodeIDs, episodeID)
	}
	dueNow := candidate.DueNow
	attempts := 0
	if !created {
		dueNow, attempts, err = episodeDueNow(ctx, r.spec.DB, episodeID, now)
		if err != nil {
			return err
		}
	}
	if !dueNow {
		return nil
	}
	attempt, attemptErr, _ := runLeasedAttemptOnceForObservation(ctx, r.spec.Semaphore, observationAttemptKey(episodeID, candidate, attempts), func() (recovery.AttemptResult, error) {
		return recovery.RunLeasedAttempt(ctx, r.spec.DB, recovery.AttemptSpec{
			EpisodeID:  episodeID,
			HolderID:   r.spec.HolderID,
			RunnerKind: state.RunnerKindDaemon,
			LeaseTTL:   r.spec.LeaseTTL,
			Config:     r.spec.Config,
			Clock:      r.clock,
			Detector:   r.detector,
			Injector:   r.spec.Injector,
			Semaphore:  r.spec.Semaphore,
		})
	})
	if attempt.Injected {
		result.Attempted++
	}
	if attemptErr != nil && ctx.Err() != nil {
		return nil
	}
	return attemptErr
}

func (r *daemonRunner) handlePaneMoved(ctx context.Context, event herdr.Event) (bool, error) {
	var data daemonEventData
	if len(event.Data) == 0 || json.Unmarshal(event.Data, &data) != nil {
		return false, nil
	}
	sessionID := firstNonEmpty(data.WorkspaceID, event.Session)
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(data.AgentID) == "" || strings.TrimSpace(data.PaneID) == "" || strings.TrimSpace(data.OldPaneID) == "" {
		return false, nil
	}
	identity := identityFor(sessionID, data.AgentID, data.PaneID)
	nowText := formatRunnerTimestamp(r.clock.Now())
	res, err := r.spec.DB.ExecContext(ctx, `UPDATE failure_episode SET pane_id = ?, updated_at = ? WHERE target_id = ? AND stable_terminal_id = ? AND pane_id = ? AND state NOT IN (?, ?, ?, ?)`,
		data.PaneID, nowText, identity.TargetID, identity.StableTerminalID, data.OldPaneID,
		state.EpisodeStateConfirmed,
		state.EpisodeStateAcknowledged,
		state.EpisodeStateSuperseded,
		state.EpisodeStateCancelled,
	)
	if err != nil {
		return false, fmt.Errorf("update moved pane address: %w", err)
	}
	if d, ok := r.detector.(*snapshotDetector); ok {
		d.updatePaneAddress(identity.TargetID, data.PaneID)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("read moved pane update result: %w", err)
	}
	return rows > 0, nil
}

func daemonDedupeKey(event herdr.EventName, sessionID string, data daemonEventData) string {
	// Herdr may replay lifecycle/output events after resnapshot+resubscribe. The
	// database create-if-absent guard remains authoritative for episode identity;
	// this in-memory key only suppresses redundant injection attempts for the same
	// logical observation. It includes stable terminal id (not just pane id) plus
	// agent kind and evidence text so a changed failure on the same target is still
	// evaluated while exact replays are skipped.
	s := strings.Join([]string{string(event), sessionID, data.AgentID, data.Agent, data.PaneID, data.DetectionText}, "\x00")
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func formatRunnerTimestamp(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}
