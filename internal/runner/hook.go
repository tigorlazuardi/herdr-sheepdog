package runner

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/config"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/herdr"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/recovery"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/state"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/testkit/clock"
)

type HookWorkerSpec struct {
	DB        *sql.DB
	EventJSON []byte
	Config    config.Config
	Clock     clock.Clock
	HolderID  string
	LeaseTTL  time.Duration
	Detector  recovery.Detector
	Injector  recovery.Injector
	Semaphore *recovery.InjectionSemaphore
}

type HookWorkerResult struct {
	CreatedEpisodeID string
	EpisodeID        string
	Attempt          recovery.AttemptResult
	AttemptErr       error
	NoopReason       string
}

func RunHookWorker(ctx context.Context, spec HookWorkerSpec) (HookWorkerResult, error) {
	if spec.DB == nil {
		return HookWorkerResult{}, fmt.Errorf("db is required")
	}
	clk := spec.Clock
	if clk == nil {
		clk = clock.Real{}
	}
	if spec.HolderID == "" {
		spec.HolderID = "hook-worker"
	}
	if spec.LeaseTTL <= 0 {
		spec.LeaseTTL = time.Minute
	}
	if spec.Semaphore == nil {
		spec.Semaphore = recovery.NewInjectionSemaphore()
	}

	var event PluginEvent
	if err := json.Unmarshal(spec.EventJSON, &event); err != nil {
		return HookWorkerResult{}, fmt.Errorf("decode hook event: %w", err)
	}
	if event.Event != string(herdr.EventPaneAgentStatus) && event.Event != string(herdr.EventPaneAgentDetected) {
		return HookWorkerResult{NoopReason: "informational_event"}, nil
	}
	now := clk.Now()
	candidate, ok, err := classifyCandidate(spec.Config, event.Data.WorkspaceID, event.Data.AgentID, event.Data.Agent, event.Data.PaneID, event.Data.DetectionText, now)
	if err != nil || !ok {
		return HookWorkerResult{NoopReason: "not_resumable"}, err
	}
	episodeID, created, err := createEpisodeIfAbsent(ctx, spec.DB, candidate, now)
	if err != nil {
		return HookWorkerResult{}, err
	}
	result := HookWorkerResult{EpisodeID: episodeID}
	if created {
		result.CreatedEpisodeID = episodeID
	}
	dueNow := candidate.DueNow
	attempts := 0
	if !created {
		var err error
		dueNow, attempts, err = episodeDueNow(ctx, spec.DB, episodeID, now)
		if err != nil {
			return HookWorkerResult{}, err
		}
	}
	if !dueNow {
		return result, nil
	}
	if spec.Detector == nil {
		d := newSnapshotDetector(nil)
		d.Refresh(SessionSnapshot{Sessions: []SnapshotSession{{Name: candidate.Identity.SessionID, Agents: []SnapshotAgent{{ID: candidate.Identity.StableTerminalID, Agent: event.Data.Agent, PaneID: candidate.Identity.PaneID, Status: herdr.AgentStatusBlocked, DetectionText: event.Data.DetectionText}}}}})
		spec.Detector = d
	}
	if spec.Injector == nil {
		return result, fmt.Errorf("injector is required for due hook episode")
	}
	attempt, attemptErr, _ := runLeasedAttemptOnceForObservation(ctx, spec.Semaphore, observationAttemptKey(episodeID, candidate, attempts), func() (recovery.AttemptResult, error) {
		return recovery.RunLeasedAttempt(ctx, spec.DB, recovery.AttemptSpec{
			EpisodeID:  episodeID,
			HolderID:   spec.HolderID,
			RunnerKind: state.RunnerKindHookWorker,
			LeaseTTL:   spec.LeaseTTL,
			Config:     spec.Config,
			Clock:      clk,
			Detector:   spec.Detector,
			Injector:   spec.Injector,
			Semaphore:  spec.Semaphore,
		})
	})
	result.Attempt = attempt
	result.AttemptErr = attemptErr
	return result, nil
}
