package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/config"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/herdr"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/state"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/testkit/clock"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/testkit/fakeherdr"
)

func TestEngineWorkerCountClamps(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input int
		want  int
	}{
		{name: "default", input: 0, want: 4},
		{name: "min", input: 1, want: 1},
		{name: "middle", input: 4, want: 4},
		{name: "max", input: 8, want: 8},
		{name: "above max", input: 9, want: 8},
		{name: "negative", input: -1, want: 1},
		{name: "far above max", input: 100, want: 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine, err := NewEngine(openRecoveryTestDB(t), validEngineSpec(tc.input, clock.NewFake(testNow), &fakeSafetyDetector{}, &fakeSafetyInjector{}))
			if err != nil {
				t.Fatalf("NewEngine: %v", err)
			}
			if got := engine.WorkerCount(); got != tc.want {
				t.Fatalf("WorkerCount() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestNewEngineRejectsInvalidSpec(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*EngineSpec)
	}{
		{name: "empty holder", mutate: func(spec *EngineSpec) { spec.HolderID = "" }},
		{name: "empty runner", mutate: func(spec *EngineSpec) { spec.RunnerKind = "" }},
		{name: "zero ttl", mutate: func(spec *EngineSpec) { spec.LeaseTTL = 0 }},
		{name: "negative ttl", mutate: func(spec *EngineSpec) { spec.LeaseTTL = -time.Second }},
		{name: "nil clock", mutate: func(spec *EngineSpec) { spec.Clock = nil }},
		{name: "nil detector", mutate: func(spec *EngineSpec) { spec.Detector = nil }},
		{name: "nil injector", mutate: func(spec *EngineSpec) { spec.Injector = nil }},
		{name: "nil semaphore", mutate: func(spec *EngineSpec) { spec.Semaphore = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := validEngineSpec(1, clock.NewFake(testNow), &fakeSafetyDetector{}, &fakeSafetyInjector{})
			tc.mutate(&spec)
			_, err := NewEngine(openRecoveryTestDB(t), spec)
			if err == nil {
				t.Fatal("NewEngine error = nil, want validation error")
			}
			if !errors.Is(err, ErrInvalidCoreInput) {
				t.Fatalf("NewEngine error = %v, want ErrInvalidCoreInput", err)
			}
			var validationErr *CoreValidationError
			if !errors.As(err, &validationErr) {
				t.Fatalf("NewEngine error = %T, want CoreValidationError", err)
			}
		})
	}
}

func TestEngineSweepProcessesMultipleDueTargetsAndSkipsNonDue(t *testing.T) {
	db := openRecoveryTestDB(t)
	ctx := context.Background()
	snapshots := make(map[string]episodeSafetySnapshot)
	for _, id := range []string{"ep-due-a", "ep-due-b", "ep-due-c"} {
		snapshots[id] = createSafetyEpisode(t, db, id, nil)
	}
	future := testNow.Add(time.Hour)
	_ = createSafetyEpisode(t, db, "ep-future", &future)
	_ = createSafetyEpisode(t, db, "ep-superseded", nil)
	if err := state.SupersedeEpisode(ctx, db, "ep-superseded", testNow); err != nil {
		t.Fatalf("supersede episode: %v", err)
	}

	detector := &mapSafetyDetector{snapshots: snapshots}
	engine, err := NewEngine(db, validEngineSpec(3, clock.NewFake(testNow), detector, &fakeSafetyInjector{}))
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	result, err := engine.RunSweep(ctx)
	if err != nil {
		t.Fatalf("RunSweep: %v", err)
	}
	if len(result.Episodes) != 3 {
		t.Fatalf("episodes = %d, want 3: %+v", len(result.Episodes), result.Episodes)
	}
	for _, episode := range result.Episodes {
		if episode.Err != nil {
			t.Fatalf("episode %s err = %v", episode.EpisodeID, episode.Err)
		}
		if !episode.Result.Confirmed {
			t.Fatalf("episode %s result = %+v, want confirmed", episode.EpisodeID, episode.Result)
		}
	}
	if got := readEpisodeState(t, db, "ep-future"); got != state.EpisodeStateWaiting {
		t.Fatalf("future state = %q, want waiting", got)
	}
	if got := readEpisodeState(t, db, "ep-superseded"); got != state.EpisodeStateSuperseded {
		t.Fatalf("superseded state = %q, want superseded", got)
	}
}

func TestEngineSweepBoundsConcurrencyToWorkerCount(t *testing.T) {
	db := openRecoveryTestDB(t)
	ctx := context.Background()
	snapshots := make(map[string]episodeSafetySnapshot)
	for _, id := range []string{"ep-concurrency-a", "ep-concurrency-b", "ep-concurrency-c", "ep-concurrency-d", "ep-concurrency-e"} {
		snapshots[id] = createSafetyEpisode(t, db, id, nil)
	}
	detector := newBlockingDetector(snapshots, 2)
	engine, err := NewEngine(db, validEngineSpec(2, clock.NewFake(testNow), detector, &fakeSafetyInjector{}))
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	result, err := engine.RunSweep(ctx)
	if err != nil {
		t.Fatalf("RunSweep: %v", err)
	}
	if len(result.Episodes) != 5 {
		t.Fatalf("episodes = %d, want 5", len(result.Episodes))
	}
	for _, episode := range result.Episodes {
		if episode.Err != nil || !episode.Result.Confirmed {
			t.Fatalf("episode %s = %+v err=%v, want confirmed", episode.EpisodeID, episode.Result, episode.Err)
		}
	}
	max := detector.maxObserved.Load()
	if max > 2 {
		t.Fatalf("max in-flight = %d, want <= 2", max)
	}
	if max <= 1 {
		t.Fatalf("max in-flight = %d, want parallelism > 1", max)
	}
}

func TestEngineSweepIsolatesPerEpisodeFailure(t *testing.T) {
	db := openRecoveryTestDB(t)
	ctx := context.Background()
	failure := createSafetyEpisode(t, db, "ep-fails", nil)
	success := createSafetyEpisode(t, db, "ep-succeeds", nil)
	snapshots := map[string]episodeSafetySnapshot{
		"ep-fails":    failure,
		"ep-succeeds": success,
	}
	changedFailure := failure
	changedFailure.Identity.StableTerminalID = "changed-terminal"
	detector := &mapSafetyDetector{
		snapshots: snapshots,
		overrides: map[TargetIdentity]TargetSnapshot{
			failure.Identity: {Identity: changedFailure.Identity, Evidence: failure.Evidence, Status: TargetStatusParked, Parked: true},
		},
	}
	engine, err := NewEngine(db, validEngineSpec(2, clock.NewFake(testNow), detector, &fakeSafetyInjector{}))
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	result, err := engine.RunSweep(ctx)
	if err != nil {
		t.Fatalf("RunSweep: %v", err)
	}
	if len(result.Episodes) != 2 {
		t.Fatalf("episodes = %d, want 2", len(result.Episodes))
	}
	byID := sweepResultsByID(result)
	if byID["ep-fails"].Err == nil || !errors.Is(byID["ep-fails"].Err, ErrJITRevalidation) {
		t.Fatalf("failing episode err = %v, want ErrJITRevalidation", byID["ep-fails"].Err)
	}
	if !byID["ep-fails"].Result.Superseded || byID["ep-fails"].Result.Confirmed {
		t.Fatalf("failing result = %+v, want superseded", byID["ep-fails"].Result)
	}
	if byID["ep-succeeds"].Err != nil {
		t.Fatalf("successful episode err = %v", byID["ep-succeeds"].Err)
	}
	if !byID["ep-succeeds"].Result.Confirmed {
		t.Fatalf("successful result = %+v, want confirmed", byID["ep-succeeds"].Result)
	}
	if got := readEpisodeState(t, db, "ep-fails"); got != state.EpisodeStateSuperseded {
		t.Fatalf("failed episode state = %q, want superseded", got)
	}
	if got := readEpisodeState(t, db, "ep-succeeds"); got != state.EpisodeStateConfirmed {
		t.Fatalf("successful episode state = %q, want confirmed", got)
	}
}

func TestEngineSweepEndToEndOverFakeHerdrSocket(t *testing.T) {
	db := openRecoveryTestDB(t)
	ctx := context.Background()
	episode := createSafetyEpisode(t, db, "ep-herdr", nil)
	var calls atomic.Int64
	server := startRecoveryFakeHerdr(t, func(conn *fakeherdr.Connection, payload json.RawMessage) error {
		var req herdr.Request
		if err := json.Unmarshal(payload, &req); err != nil {
			return err
		}
		if req.Method == herdr.MethodSessionSnapshot {
			calls.Add(1)
		}
		return conn.SendJSON(map[string]any{
			"id": req.ID,
			"result": map[string]any{
				"sessions": []map[string]any{{
					"name":   "default",
					"agents": []map[string]any{{"id": "agent-1", "pane_id": episode.Identity.PaneID, "status": "working"}},
				}},
			},
		})
	})
	detector := &herdrSocketDetector{
		client:   herdr.NewClient(server.SocketPath()),
		snapshot: TargetSnapshot{Identity: episode.Identity, Evidence: episode.Evidence, Status: TargetStatusParked, Parked: true},
	}
	engine, err := NewEngine(db, validEngineSpec(1, clock.NewFake(testNow), detector, &fakeSafetyInjector{}))
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	result, err := engine.RunSweep(ctx)
	if err != nil {
		t.Fatalf("RunSweep: %v", err)
	}
	if len(result.Episodes) != 1 {
		t.Fatalf("episodes = %d, want 1", len(result.Episodes))
	}
	if result.Episodes[0].Err != nil {
		t.Fatalf("episode err = %v", result.Episodes[0].Err)
	}
	if !result.Episodes[0].Result.Confirmed {
		t.Fatalf("result = %+v, want confirmed", result.Episodes[0].Result)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("session.snapshot calls = %d, want 1", got)
	}
}

func validEngineSpec(workerCount int, clk clock.Clock, detector Detector, injector Injector) EngineSpec {
	return EngineSpec{
		HolderID:    "engine-holder",
		RunnerKind:  state.RunnerKindHookWorker,
		LeaseTTL:    time.Minute,
		WorkerCount: workerCount,
		Config:      config.Defaults(),
		Clock:       clk,
		Detector:    detector,
		Injector:    injector,
		Semaphore:   NewInjectionSemaphore(),
	}
}

type mapSafetyDetector struct {
	mu        sync.Mutex
	snapshots map[string]episodeSafetySnapshot
	overrides map[TargetIdentity]TargetSnapshot
}

func (d *mapSafetyDetector) Snapshot(_ context.Context, target TargetIdentity) (TargetSnapshot, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if snapshot, ok := d.overrides[target]; ok {
		return snapshot, nil
	}
	for _, snapshot := range d.snapshots {
		if snapshot.Identity == target {
			return TargetSnapshot{Identity: snapshot.Identity, Evidence: snapshot.Evidence, Status: TargetStatusParked, Parked: true}, nil
		}
	}
	return TargetSnapshot{Identity: target, Status: TargetStatusUnknown}, nil
}

func (d *mapSafetyDetector) Status(_ context.Context, target TargetIdentity) (TargetStatusSnapshot, error) {
	return TargetStatusSnapshot{Identity: target, Status: TargetStatusWorking}, nil
}

type blockingDetector struct {
	base        *mapSafetyDetector
	barrierSize int
	barrier     chan struct{}
	releaseOnce sync.Once
	inFlight    atomic.Int64
	maxObserved atomic.Int64
}

func newBlockingDetector(snapshots map[string]episodeSafetySnapshot, barrierSize int) *blockingDetector {
	return &blockingDetector{
		base:        &mapSafetyDetector{snapshots: snapshots},
		barrierSize: barrierSize,
		barrier:     make(chan struct{}),
	}
}

func (d *blockingDetector) Snapshot(ctx context.Context, target TargetIdentity) (TargetSnapshot, error) {
	current := d.inFlight.Add(1)
	defer d.inFlight.Add(-1)
	for {
		max := d.maxObserved.Load()
		if current <= max || d.maxObserved.CompareAndSwap(max, current) {
			break
		}
	}
	if current >= int64(d.barrierSize) {
		d.releaseOnce.Do(func() { close(d.barrier) })
	}
	select {
	case <-d.barrier:
	case <-ctx.Done():
		return TargetSnapshot{}, ctx.Err()
	case <-time.After(time.Second):
		return TargetSnapshot{}, errors.New("timed out waiting for concurrency barrier")
	}
	return d.base.Snapshot(ctx, target)
}

func (d *blockingDetector) Status(ctx context.Context, target TargetIdentity) (TargetStatusSnapshot, error) {
	return d.base.Status(ctx, target)
}

type herdrSocketDetector struct {
	client   *herdr.Client
	snapshot TargetSnapshot
}

func (d *herdrSocketDetector) Snapshot(context.Context, TargetIdentity) (TargetSnapshot, error) {
	return d.snapshot, nil
}

func (d *herdrSocketDetector) Status(ctx context.Context, target TargetIdentity) (TargetStatusSnapshot, error) {
	var snapshot herdr.SessionSnapshot
	if err := d.client.Call(ctx, herdr.MethodSessionSnapshot, herdr.NewSessionSnapshotParams(nil), &snapshot); err != nil {
		return TargetStatusSnapshot{}, err
	}
	for _, session := range snapshot.Sessions {
		for _, agent := range session.Agents {
			if agent.PaneID == target.PaneID && agent.Status == herdr.AgentStatusWorking {
				return TargetStatusSnapshot{Identity: target, Status: TargetStatusWorking}, nil
			}
		}
	}
	mismatch := target
	mismatch.PaneID = ""
	return TargetStatusSnapshot{Identity: mismatch, Status: TargetStatusParked}, nil
}

func sweepResultsByID(result SweepResult) map[string]SweepEpisodeResult {
	byID := make(map[string]SweepEpisodeResult, len(result.Episodes))
	for _, episode := range result.Episodes {
		byID[episode.EpisodeID] = episode
	}
	return byID
}

func startRecoveryFakeHerdr(t *testing.T, handler fakeherdr.Handler) *fakeherdr.Server {
	t.Helper()
	server, err := fakeherdr.Start(handler)
	if err != nil {
		t.Fatalf("fakeherdr.Start returned error: %v", err)
	}
	t.Cleanup(func() {
		if err := server.Close(); err != nil {
			t.Fatalf("server.Close returned error: %v", err)
		}
	})
	return server
}

var _ Detector = (*mapSafetyDetector)(nil)
var _ Detector = (*blockingDetector)(nil)
var _ Detector = (*herdrSocketDetector)(nil)
var _ Injector = (*fakeSafetyInjector)(nil)
