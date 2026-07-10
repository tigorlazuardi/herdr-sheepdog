package runner

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/config"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/herdr"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/recovery"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/state"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/testkit/clock"
)

type ReconcileSpec struct {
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

type ReconcileResult struct {
	CreatedEpisodeIDs []string
	EpisodeIDs        []string
	Sweep             recovery.SweepResult
}

func RunReconcile(ctx context.Context, spec ReconcileSpec) (ReconcileResult, error) {
	if spec.DB == nil {
		return ReconcileResult{}, fmt.Errorf("db is required")
	}
	if spec.Client == nil {
		return ReconcileResult{}, fmt.Errorf("client is required")
	}
	if spec.Injector == nil {
		return ReconcileResult{}, fmt.Errorf("injector is required")
	}
	clk := spec.Clock
	if clk == nil {
		clk = clock.Real{}
	}
	if spec.HolderID == "" {
		spec.HolderID = "reconcile-run"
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
		return ReconcileResult{}, err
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

	result := ReconcileResult{}
	now := clk.Now()
	for _, session := range snapshot.Sessions {
		for _, agent := range session.Agents {
			candidate, ok, err := classifyCandidate(spec.Config, session.Name, agent.ID, agent.Agent, agent.PaneID, agent.DetectionText, now)
			if err != nil {
				return result, err
			}
			if !ok {
				continue
			}
			episodeID, created, err := createEpisodeIfAbsent(ctx, spec.DB, candidate, now)
			if err != nil {
				return result, err
			}
			result.EpisodeIDs = append(result.EpisodeIDs, episodeID)
			if created {
				result.CreatedEpisodeIDs = append(result.CreatedEpisodeIDs, episodeID)
			}
		}
	}
	engine, err := recovery.NewEngine(spec.DB, recovery.EngineSpec{
		HolderID:    spec.HolderID,
		RunnerKind:  state.RunnerKindReconcileRun,
		LeaseTTL:    spec.LeaseTTL,
		WorkerCount: spec.WorkerCount,
		Config:      spec.Config,
		Clock:       clk,
		Detector:    detector,
		Injector:    spec.Injector,
		Semaphore:   spec.Semaphore,
	})
	if err != nil {
		return result, err
	}
	sweep, err := engine.RunSweep(ctx)
	result.Sweep = sweep
	return result, err
}
