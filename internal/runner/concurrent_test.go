package runner

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/config"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/herdr"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/recovery"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/state"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/testkit/clock"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/testkit/fakeherdr"
)

func TestConcurrentHookReconcileDaemonSingleInjection(t *testing.T) {
	db := openRunnerTestDB(t)
	past := runnerNow.Add(-4 * time.Hour)
	if err := state.CreateEpisode(context.Background(), db, state.EpisodeSpec{
		ID: "ep-race", TargetID: "default:codex-a", SessionID: "default", StableTerminalID: "codex-a", PaneID: "pane-1",
		Adapter: "codex", Agent: "codex", FailureKind: state.FailureKindTransient, Classification: "Codex network error: gateway timeout; retry", TimingSource: state.TimingSourceImmediate, DueAt: &past,
	}, runnerNow); err != nil {
		t.Fatalf("create overdue episode: %v", err)
	}

	subscribed := make(chan struct{}, 1)
	server := startRunnerFakeHerdr(t, concurrentRunnerHandler(t, subscribed, []map[string]any{
		{"id": "codex-a", "agent": "codex", "pane_id": "pane-1", "status": "blocked", "detection_text": "Codex network error: gateway timeout; retry"},
	}))
	injector := &countingInjector{block: make(chan struct{})}
	sem := recovery.NewInjectionSemaphore()
	event := hookEventJSON(t, "pane.agent_detected", "pane-1", "default", "codex-a", "codex", "blocked", "Codex network error: gateway timeout; retry")
	start := make(chan struct{})
	var wg sync.WaitGroup
	var errs [2]error

	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		result, err := RunHookWorker(context.Background(), HookWorkerSpec{DB: db, EventJSON: event, Config: config.Defaults(), Clock: clock.NewFake(runnerNow), Injector: injector, Semaphore: sem})
		errs[0] = nonLeaseAttemptErr(err, result.AttemptErr)
	}()
	go func() {
		defer wg.Done()
		<-start
		_, errs[1] = RunReconcile(context.Background(), ReconcileSpec{DB: db, Client: herdr.NewClient(server.SocketPath()), Config: config.Defaults(), Clock: clock.NewFake(runnerNow), Injector: injector, Semaphore: sem, WorkerCount: 1})
	}()

	daemonCtx, cancelDaemon := context.WithCancel(context.Background())
	daemonDone := make(chan daemonRunResult, 1)
	go func() {
		<-start
		daemonDone <- runDaemonOnce(daemonCtx, DaemonSpec{DB: db, Client: daemonClient(server), Config: config.Defaults(), Clock: clock.NewFake(runnerNow), Injector: injector, Semaphore: sem, WorkerCount: 1})
	}()

	close(start)
	waitUntil(t, func() bool { return injector.count.Load() == 1 })
	close(injector.block)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("runner %d err = %v", i, err)
		}
	}
	select {
	case <-subscribed:
	case <-time.After(2 * time.Second):
		t.Fatal("daemon did not subscribe after bootstrap race")
	}
	cancelDaemon()
	select {
	case result := <-daemonDone:
		if result.err != nil {
			t.Fatalf("RunDaemon: %v", result.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("RunDaemon did not return after context cancel")
	}

	if got := injector.count.Load(); got != 1 {
		t.Fatalf("injections = %d, want 1", got)
	}
	if got := countEpisodesForTarget(t, db, "default:codex-a"); got != 1 {
		t.Fatalf("episodes for target = %d, want 1", got)
	}
	row := readEpisode(t, db, "ep-race")
	if row.state != state.EpisodeStateDue || row.attempts != 1 {
		t.Fatalf("row = %+v, want due with one attempt", row)
	}
}

func TestAttemptGuardAllowsNextDueCycleOnSameSemaphore(t *testing.T) {
	db := openRunnerTestDB(t)
	past := runnerNow.Add(-4 * time.Hour)
	if err := state.CreateEpisode(context.Background(), db, state.EpisodeSpec{
		ID: "ep-retry-cycle", TargetID: "default:codex-a", SessionID: "default", StableTerminalID: "codex-a", PaneID: "pane-1",
		Adapter: "codex", Agent: "codex", FailureKind: state.FailureKindTransient, Classification: "Codex network error: gateway timeout; retry", TimingSource: state.TimingSourceImmediate, DueAt: &past,
	}, runnerNow); err != nil {
		t.Fatalf("create overdue episode: %v", err)
	}

	clk := clock.NewFake(runnerNow)
	injector := &countingInjector{block: make(chan struct{})}
	sem := recovery.NewInjectionSemaphore()
	event := hookEventJSON(t, "pane.agent_detected", "pane-1", "default", "codex-a", "codex", "blocked", "Codex network error: gateway timeout; retry")
	runCycle := func(cycle int, wantCount int64) {
		t.Helper()
		start := make(chan struct{})
		var wg sync.WaitGroup
		errs := make([]error, 3)
		for i := range errs {
			wg.Add(1)
			go func(index int) {
				defer wg.Done()
				<-start
				result, err := RunHookWorker(context.Background(), HookWorkerSpec{DB: db, EventJSON: event, Config: config.Defaults(), Clock: clk, Injector: injector, Semaphore: sem})
				errs[index] = nonLeaseAttemptErr(err, result.AttemptErr)
			}(i)
		}
		close(start)
		waitUntil(t, func() bool { return injector.count.Load() == wantCount })
		close(injector.block)
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("cycle %d runner %d err = %v", cycle, i, err)
			}
		}
		if got := injector.count.Load(); got != wantCount {
			t.Fatalf("cycle %d injections = %d, want %d", cycle, got, wantCount)
		}
	}

	runCycle(1, 1)
	row := readEpisode(t, db, "ep-retry-cycle")
	if row.state != state.EpisodeStateDue || row.attempts != 1 {
		t.Fatalf("after cycle 1 row = %+v, want due with one attempt", row)
	}

	injector.block = make(chan struct{})
	clk.Advance(2 * time.Minute)
	runCycle(2, 2)
	row = readEpisode(t, db, "ep-retry-cycle")
	if row.state != state.EpisodeStateDue || row.attempts != 2 {
		t.Fatalf("after cycle 2 row = %+v, want due with two attempts", row)
	}
}

func TestConcurrentRunnersRobustShutdown(t *testing.T) {
	db := openRunnerTestDB(t)
	subscribed := make(chan struct{}, 1)
	server := startRunnerFakeHerdr(t, concurrentRunnerHandler(t, subscribed, nil))
	injector := &countingInjector{}
	sem := recovery.NewInjectionSemaphore()
	event := hookEventJSON(t, "pane.agent_detected", "pane-1", "default", "codex-a", "codex", "blocked", "Codex network error: gateway timeout; retry")

	ctx, cancel := context.WithCancel(context.Background())
	daemonDone := runDaemonAsync(t, ctx, DaemonSpec{DB: db, Client: daemonClient(server), Config: config.Defaults(), Clock: clock.NewFake(runnerNow), Injector: injector, Semaphore: sem, WorkerCount: 1})
	select {
	case <-subscribed:
	case <-time.After(2 * time.Second):
		t.Fatal("daemon did not subscribe")
	}

	hookDone := make(chan error, 1)
	go func() {
		result, err := RunHookWorker(context.Background(), HookWorkerSpec{DB: db, EventJSON: event, Config: config.Defaults(), Clock: clock.NewFake(runnerNow), Injector: injector, Semaphore: sem})
		hookDone <- nonLeaseAttemptErr(err, result.AttemptErr)
	}()
	reconcileDone := make(chan error, 1)
	go func() {
		_, err := RunReconcile(context.Background(), ReconcileSpec{DB: db, Client: herdr.NewClient(server.SocketPath()), Config: config.Defaults(), Clock: clock.NewFake(runnerNow), Injector: injector, Semaphore: sem, WorkerCount: 1})
		reconcileDone <- err
	}()

	waitUntil(t, func() bool {
		return injector.count.Load() == 1 && episodeAttempts(t, db) == 1 && noAttemptingEpisodes(t, db)
	})
	assertCleanRunnerReturn(t, "hook", hookDone)
	assertCleanRunnerReturn(t, "reconcile", reconcileDone)
	cancel()
	select {
	case result := <-daemonDone:
		if result.err != nil {
			t.Fatalf("RunDaemon: %v", result.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("RunDaemon did not return after context cancel")
	}
	if got := injector.count.Load(); got != 1 {
		t.Fatalf("injections = %d, want 1", got)
	}
}

func concurrentRunnerHandler(t *testing.T, subscribed chan<- struct{}, snapshotAgents []map[string]any) fakeherdr.Handler {
	t.Helper()
	return func(conn *fakeherdr.Connection, payload json.RawMessage) error {
		var req herdr.Request
		if err := json.Unmarshal(payload, &req); err != nil {
			return err
		}
		switch req.Method {
		case herdr.MethodSessionSnapshot:
			return conn.SendJSON(map[string]any{"id": req.ID, "result": map[string]any{"sessions": []map[string]any{{"name": "default", "agents": snapshotAgents}}}})
		case herdr.MethodEventsSubscribe:
			select {
			case subscribed <- struct{}{}:
			default:
			}
			return conn.SendJSON(map[string]any{"event": "events.subscription_started"})
		default:
			return errors.New("unexpected method " + string(req.Method))
		}
	}
}

func runDaemonOnce(ctx context.Context, spec DaemonSpec) daemonRunResult {
	result, err := RunDaemon(ctx, spec)
	return daemonRunResult{result: result, err: err}
}

func nonLeaseAttemptErr(err, attemptErr error) error {
	if err != nil {
		return err
	}
	if attemptErr != nil && !errors.Is(attemptErr, recovery.ErrLeaseUnavailable) {
		return attemptErr
	}
	return nil
}

func countEpisodesForTarget(t *testing.T, db *sql.DB, targetID string) int {
	t.Helper()
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM failure_episode WHERE target_id = ?`, targetID).Scan(&count); err != nil {
		t.Fatalf("count episodes for %s: %v", targetID, err)
	}
	return count
}

func assertCleanRunnerReturn(t *testing.T, name string, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("%s err = %v", name, err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("%s did not return", name)
	}
}
