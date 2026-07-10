package runner

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/recovery"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/state"
)

var runnerAttemptGuards = struct {
	sync.Mutex
	bySemaphore map[*recovery.InjectionSemaphore]*runnerAttemptGuard
}{bySemaphore: map[*recovery.InjectionSemaphore]*runnerAttemptGuard{}}

type runnerAttemptGuard struct {
	mu      sync.Mutex
	entries map[string]*runnerAttemptGuardEntry
}

type runnerAttemptGuardEntry struct {
	cond     *sync.Cond
	running  bool
	injected bool
}

func guardForSemaphore(sem *recovery.InjectionSemaphore) *runnerAttemptGuard {
	runnerAttemptGuards.Lock()
	defer runnerAttemptGuards.Unlock()
	guard := runnerAttemptGuards.bySemaphore[sem]
	if guard == nil {
		guard = &runnerAttemptGuard{entries: map[string]*runnerAttemptGuardEntry{}}
		runnerAttemptGuards.bySemaphore[sem] = guard
	}
	return guard
}

func runLeasedAttemptOnceForObservation(ctx context.Context, sem *recovery.InjectionSemaphore, key string, run func() (recovery.AttemptResult, error)) (recovery.AttemptResult, error, bool) {
	if sem == nil || strings.TrimSpace(key) == "" {
		result, err := run()
		return result, err, false
	}
	guard := guardForSemaphore(sem)
	for {
		guard.mu.Lock()
		entry := guard.entries[key]
		if entry == nil {
			entry = &runnerAttemptGuardEntry{running: true}
			entry.cond = sync.NewCond(&guard.mu)
			guard.entries[key] = entry
			guard.mu.Unlock()

			result, err := run()

			guard.mu.Lock()
			entry.running = false
			entry.injected = result.Injected
			if !entry.injected {
				delete(guard.entries, key)
			}
			entry.cond.Broadcast()
			guard.mu.Unlock()
			return result, err, false
		}
		if entry.running {
			entry.cond.Wait()
			guard.mu.Unlock()
			if err := ctx.Err(); err != nil {
				return recovery.AttemptResult{}, err, true
			}
			continue
		}
		if entry.injected {
			guard.mu.Unlock()
			return recovery.AttemptResult{}, nil, true
		}
		delete(guard.entries, key)
		guard.mu.Unlock()
	}
}

func observationAttemptKey(episodeID string, candidate episodeCandidate, attempts int) string {
	return strings.Join([]string{
		episodeID,
		candidate.Identity.TargetID,
		candidate.Identity.StableTerminalID,
		candidate.Identity.PaneID,
		candidate.Evidence.Agent,
		candidate.Evidence.FailureKind,
		candidate.Evidence.Classification,
		strconv.Itoa(attempts),
	}, "\x00")
}

type sweepObservation struct {
	episodeID        string
	targetID         string
	stableTerminalID string
	paneID           string
	agent            string
	failureKind      string
	classification   string
	attempts         int
}

func (o sweepObservation) attemptKey() string {
	return strings.Join([]string{o.episodeID, o.targetID, o.stableTerminalID, o.paneID, o.agent, o.failureKind, o.classification, strconv.Itoa(o.attempts)}, "\x00")
}

func queryDueSweepObservations(ctx context.Context, db *sql.DB, now time.Time) ([]sweepObservation, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, target_id, stable_terminal_id, pane_id, agent, failure_kind, classification, attempts FROM failure_episode WHERE state = ? AND (due_at IS NULL OR due_at <= ?) ORDER BY due_at ASC, id ASC`, state.EpisodeStateDue, formatRunnerTimestamp(now))
	if err != nil {
		return nil, fmt.Errorf("query due failure episodes: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var observations []sweepObservation
	for rows.Next() {
		var observation sweepObservation
		if err := rows.Scan(&observation.episodeID, &observation.targetID, &observation.stableTerminalID, &observation.paneID, &observation.agent, &observation.failureKind, &observation.classification, &observation.attempts); err != nil {
			return nil, fmt.Errorf("query due failure episodes: %w", err)
		}
		observations = append(observations, observation)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query due failure episodes: %w", err)
	}
	return observations, nil
}

func runGuardedSweep(ctx context.Context, db *sql.DB, spec recovery.EngineSpec) (recovery.SweepResult, error) {
	observations, err := queryDueSweepObservations(ctx, db, spec.Clock.Now())
	if err != nil {
		return recovery.SweepResult{}, err
	}
	workerCount := spec.WorkerCount
	if workerCount <= 0 {
		workerCount = recovery.DefaultWorkerCount
	}
	if workerCount < recovery.MinWorkerCount {
		workerCount = recovery.MinWorkerCount
	}
	if workerCount > recovery.MaxWorkerCount {
		workerCount = recovery.MaxWorkerCount
	}

	result := recovery.SweepResult{Episodes: make([]recovery.SweepEpisodeResult, len(observations))}
	pool := make(chan struct{}, workerCount)
	var wg sync.WaitGroup
	for i, observation := range observations {
		result.Episodes[i].EpisodeID = observation.episodeID
		if err := ctx.Err(); err != nil {
			result.Episodes[i].Err = err
			continue
		}
		select {
		case pool <- struct{}{}:
			wg.Add(1)
			go func(index int, obs sweepObservation) {
				defer wg.Done()
				defer func() { <-pool }()
				attemptResult, attemptErr, _ := runLeasedAttemptOnceForObservation(ctx, spec.Semaphore, obs.attemptKey(), func() (recovery.AttemptResult, error) {
					return recovery.RunLeasedAttempt(ctx, db, recovery.AttemptSpec{
						EpisodeID:  obs.episodeID,
						HolderID:   spec.HolderID,
						RunnerKind: spec.RunnerKind,
						LeaseTTL:   spec.LeaseTTL,
						Config:     spec.Config,
						Clock:      spec.Clock,
						Detector:   spec.Detector,
						Injector:   spec.Injector,
						Semaphore:  spec.Semaphore,
					})
				})
				result.Episodes[index] = recovery.SweepEpisodeResult{EpisodeID: obs.episodeID, Result: attemptResult, Err: attemptErr}
			}(i, observation)
		case <-ctx.Done():
			result.Episodes[i].Err = ctx.Err()
		}
	}
	wg.Wait()
	return result, nil
}
