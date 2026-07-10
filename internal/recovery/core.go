package recovery

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/config"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/state"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/testkit/clock"
)

const (
	DefaultWorkerCount = 4
	MinWorkerCount     = 1
	MaxWorkerCount     = 8
)

var ErrInvalidCoreInput = errors.New("invalid recovery core input")

type CoreValidationError struct {
	Field  string
	Reason string
}

func (e *CoreValidationError) Error() string {
	return fmt.Sprintf("%v: %s: %s", ErrInvalidCoreInput, e.Field, e.Reason)
}

func (e *CoreValidationError) Unwrap() error { return ErrInvalidCoreInput }

type EngineSpec struct {
	HolderID    string
	RunnerKind  string
	LeaseTTL    time.Duration
	WorkerCount int
	Config      config.Config
	Clock       clock.Clock
	Detector    Detector
	Injector    Injector
	Semaphore   *InjectionSemaphore
}

type Engine struct {
	db   *sql.DB
	spec EngineSpec
}

type SweepEpisodeResult struct {
	EpisodeID string
	Result    AttemptResult
	Err       error
}

type SweepResult struct {
	Episodes []SweepEpisodeResult
}

func NewEngine(db *sql.DB, spec EngineSpec) (*Engine, error) {
	if err := validateEngineSpec(spec); err != nil {
		return nil, err
	}
	spec.WorkerCount = clampWorkerCount(spec.WorkerCount)
	return &Engine{db: db, spec: spec}, nil
}

func (e *Engine) WorkerCount() int {
	return e.spec.WorkerCount
}

func (e *Engine) RunSweep(ctx context.Context) (SweepResult, error) {
	now := e.spec.Clock.Now()
	episodeIDs, err := e.queryDueEpisodes(ctx, now)
	if err != nil {
		return SweepResult{}, err
	}

	result := SweepResult{Episodes: make([]SweepEpisodeResult, len(episodeIDs))}
	pool := make(chan struct{}, e.WorkerCount())
	var wg sync.WaitGroup
	for i, episodeID := range episodeIDs {
		result.Episodes[i].EpisodeID = episodeID
		if err := ctx.Err(); err != nil {
			result.Episodes[i].Err = err
			continue
		}
		select {
		case pool <- struct{}{}:
			wg.Add(1)
			go func(index int, id string) {
				defer wg.Done()
				defer func() { <-pool }()
				attemptResult, attemptErr := RunLeasedAttempt(ctx, e.db, AttemptSpec{
					EpisodeID:  id,
					HolderID:   e.spec.HolderID,
					RunnerKind: e.spec.RunnerKind,
					LeaseTTL:   e.spec.LeaseTTL,
					Config:     e.spec.Config,
					Clock:      e.spec.Clock,
					Detector:   e.spec.Detector,
					Injector:   e.spec.Injector,
					Semaphore:  e.spec.Semaphore,
				})
				result.Episodes[index] = SweepEpisodeResult{EpisodeID: id, Result: attemptResult, Err: attemptErr}
			}(i, episodeID)
		case <-ctx.Done():
			result.Episodes[i].Err = ctx.Err()
		}
	}
	wg.Wait()
	return result, nil
}

func (e *Engine) queryDueEpisodes(ctx context.Context, now time.Time) ([]string, error) {
	rows, err := e.db.QueryContext(ctx, `SELECT id FROM failure_episode WHERE state = ? AND (due_at IS NULL OR due_at <= ?) ORDER BY due_at ASC, id ASC`, state.EpisodeStateDue, formatTimestamp(now))
	if err != nil {
		return nil, fmt.Errorf("query due failure episodes: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var episodeIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("query due failure episodes: %w", err)
		}
		episodeIDs = append(episodeIDs, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query due failure episodes: %w", err)
	}
	return episodeIDs, nil
}

func validateEngineSpec(spec EngineSpec) error {
	if spec.HolderID == "" {
		return &CoreValidationError{Field: "holder_id", Reason: "must not be empty"}
	}
	if spec.RunnerKind == "" {
		return &CoreValidationError{Field: "runner_kind", Reason: "must not be empty"}
	}
	if spec.LeaseTTL <= 0 {
		return &CoreValidationError{Field: "lease_ttl", Reason: "must be positive"}
	}
	if spec.Clock == nil {
		return &CoreValidationError{Field: "clock", Reason: "must not be nil"}
	}
	if spec.Detector == nil {
		return &CoreValidationError{Field: "detector", Reason: "must not be nil"}
	}
	if spec.Injector == nil {
		return &CoreValidationError{Field: "injector", Reason: "must not be nil"}
	}
	if spec.Semaphore == nil {
		return &CoreValidationError{Field: "semaphore", Reason: "must not be nil"}
	}
	return nil
}

func clampWorkerCount(workerCount int) int {
	if workerCount == 0 {
		return DefaultWorkerCount
	}
	if workerCount < MinWorkerCount {
		return MinWorkerCount
	}
	if workerCount > MaxWorkerCount {
		return MaxWorkerCount
	}
	return workerCount
}
