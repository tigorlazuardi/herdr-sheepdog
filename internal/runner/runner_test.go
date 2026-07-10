package runner

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/config"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/herdr"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/recovery"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/state"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/testkit/clock"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/testkit/fakeherdr"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/testkit/sqlitetest"
)

var runnerNow = time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)

func TestHookWorkerCreatesEpisodeFromRateLimit(t *testing.T) {
	db := openRunnerTestDB(t)
	clk := clock.NewFake(runnerNow)
	injector := &countingInjector{}
	event := hookEventJSON(t, "pane.agent_status_changed", "pane-1", "default", "claude-1", "claude", "blocked", "Claude Code rate limit reached. Please try again in 42 seconds.")

	result, err := RunHookWorker(context.Background(), HookWorkerSpec{
		DB:        db,
		EventJSON: event,
		Config:    config.Defaults(),
		Clock:     clk,
		Injector:  injector,
	})
	if err != nil {
		t.Fatalf("RunHookWorker: %v", err)
	}
	if result.CreatedEpisodeID == "" || result.EpisodeID != result.CreatedEpisodeID {
		t.Fatalf("result = %+v, want created episode", result)
	}
	if result.Attempt.Injected || result.AttemptErr != nil {
		t.Fatalf("attempt = %+v err=%v, want no immediate attempt", result.Attempt, result.AttemptErr)
	}
	row := readEpisode(t, db, result.EpisodeID)
	if row.targetID != "default:claude-1" || row.stableTerminalID != "claude-1" || row.paneID != "pane-1" {
		t.Fatalf("identity = target %q stable %q pane %q", row.targetID, row.stableTerminalID, row.paneID)
	}
	if row.state != state.EpisodeStateWaiting || row.failureKind != state.FailureKindRateLimit || row.timingSource != state.TimingSourceParsedReset {
		t.Fatalf("episode row = %+v", row)
	}
	wantDue := runnerNow.Add(42*time.Second + config.Defaults().RetryPolicy.SafetyMargin)
	if !row.dueAt.Equal(wantDue) {
		t.Fatalf("due_at = %s, want %s", row.dueAt, wantDue)
	}
	if got := injector.count.Load(); got != 0 {
		t.Fatalf("injections = %d, want 0", got)
	}
}

func TestHookWorkerObserveOnlyAndInformationalEventsNoop(t *testing.T) {
	db := openRunnerTestDB(t)
	for _, event := range [][]byte{
		hookEventJSON(t, "pane.agent_status_changed", "pane-1", "default", "unknown-1", "unknown", "blocked", "Claude Code rate limit reached. Please try again in 42 seconds."),
		hookEventJSON(t, "pane.agent_status_changed", "pane-1", "default", "", "claude", "blocked", "Claude Code rate limit reached. Please try again in 42 seconds."),
		hookEventJSON(t, "pane.created", "pane-1", "default", "claude-1", "claude", "blocked", "Claude Code rate limit reached. Please try again in 42 seconds."),
		hookEventJSON(t, "pane.agent_detected", "pane-1", "default", "claude-1", "claude", "blocked", ""),
	} {
		if _, err := RunHookWorker(context.Background(), HookWorkerSpec{DB: db, EventJSON: event, Config: config.Defaults(), Clock: clock.NewFake(runnerNow), Injector: &countingInjector{}}); err != nil {
			t.Fatalf("RunHookWorker noop: %v", err)
		}
	}
	if got := countEpisodes(t, db); got != 0 {
		t.Fatalf("episodes = %d, want 0", got)
	}
}

func TestHookWorkerTransientImmediateAttempt(t *testing.T) {
	db := openRunnerTestDB(t)
	clk := clock.NewFake(runnerNow)
	injector := &countingInjector{}
	evidence := "Codex network error: gateway timeout; retry"
	event := hookEventJSON(t, "pane.agent_detected", "pane-1", "default", "codex-a", "codex", "blocked", evidence)

	result, err := RunHookWorker(context.Background(), HookWorkerSpec{DB: db, EventJSON: event, Config: config.Defaults(), Clock: clk, Injector: injector})
	if err != nil {
		t.Fatalf("RunHookWorker: %v", err)
	}
	if result.CreatedEpisodeID == "" || result.AttemptErr != nil || !result.Attempt.Injected {
		t.Fatalf("result = %+v err=%v, want injected immediate attempt", result, result.AttemptErr)
	}
	if got := injector.count.Load(); got != 1 {
		t.Fatalf("injections = %d, want 1", got)
	}
	row := readEpisode(t, db, result.EpisodeID)
	if row.state != state.EpisodeStateDue || row.attempts != 1 || row.failureKind != state.FailureKindTransient || row.timingSource != state.TimingSourceImmediate {
		t.Fatalf("episode row = %+v", row)
	}
}

func TestHookWorkerIdempotentActiveEpisode(t *testing.T) {
	db := openRunnerTestDB(t)
	event := hookEventJSON(t, "pane.agent_detected", "pane-1", "default", "codex-a", "codex", "blocked", "Codex CLI rate limit reached. Retry in 2 minutes.")
	first, err := RunHookWorker(context.Background(), HookWorkerSpec{DB: db, EventJSON: event, Config: config.Defaults(), Clock: clock.NewFake(runnerNow), Injector: &countingInjector{}})
	if err != nil {
		t.Fatalf("first RunHookWorker: %v", err)
	}
	second, err := RunHookWorker(context.Background(), HookWorkerSpec{DB: db, EventJSON: event, Config: config.Defaults(), Clock: clock.NewFake(runnerNow), Injector: &countingInjector{}})
	if err != nil {
		t.Fatalf("second RunHookWorker: %v", err)
	}
	if second.CreatedEpisodeID != "" || second.EpisodeID != first.EpisodeID {
		t.Fatalf("second result = %+v, first = %+v", second, first)
	}
	if got := countEpisodes(t, db); got != 1 {
		t.Fatalf("episodes = %d, want 1", got)
	}
}

func TestReconcileRunInspectsWaitingPanesAndSweepsDue(t *testing.T) {
	db := openRunnerTestDB(t)
	clk := clock.NewFake(runnerNow)
	injector := &countingInjector{}
	server := startRunnerFakeHerdr(t, snapshotHandler(t, []map[string]any{
		{"id": "claude-1", "agent": "claude", "pane_id": "pane-waiting", "status": "blocked", "detection_text": "Claude Code rate limit reached. Please try again in 2 minutes."},
		{"id": "codex-a", "agent": "codex", "pane_id": "pane-due", "status": "blocked", "detection_text": "Codex provider error: bad gateway; retry"},
		{"id": "unknown-1", "agent": "unknown", "pane_id": "pane-observe", "status": "blocked", "detection_text": "Codex provider error: bad gateway; retry"},
	}))

	result, err := RunReconcile(context.Background(), ReconcileSpec{DB: db, Client: herdr.NewClient(server.SocketPath()), Config: config.Defaults(), Clock: clk, Injector: injector, WorkerCount: 1})
	if err != nil {
		t.Fatalf("RunReconcile: %v", err)
	}
	if len(result.CreatedEpisodeIDs) != 2 {
		t.Fatalf("created = %v, want 2", result.CreatedEpisodeIDs)
	}
	if got := countEpisodes(t, db); got != 2 {
		t.Fatalf("episodes = %d, want 2", got)
	}
	if got := injector.count.Load(); got != 1 {
		t.Fatalf("injections = %d, want 1", got)
	}
	assertTargetState(t, db, "default:claude-1", state.EpisodeStateWaiting)
	assertTargetState(t, db, "default:codex-a", state.EpisodeStateDue)
	if len(result.Sweep.Episodes) != 1 || result.Sweep.Episodes[0].Err != nil || !result.Sweep.Episodes[0].Result.Injected {
		t.Fatalf("sweep = %+v", result.Sweep)
	}
}

func TestReconcileRunDecodesAdditiveDetectionTextWithoutHerdrSharedStruct(t *testing.T) {
	db := openRunnerTestDB(t)
	server := startRunnerFakeHerdr(t, snapshotHandler(t, []map[string]any{
		{"id": "codex-a", "agent": "codex", "pane_id": "pane-1", "status": "blocked", "detection_text": "Codex CLI rate limit reached. Retry in 2 minutes.", "extra": "ignored"},
		{"agent": "claude", "pane_id": "pane-missing-id", "status": "blocked", "detection_text": "Claude Code rate limit reached. Please try again in 2 minutes."},
	}))
	result, err := RunReconcile(context.Background(), ReconcileSpec{DB: db, Client: herdr.NewClient(server.SocketPath()), Config: config.Defaults(), Clock: clock.NewFake(runnerNow), Injector: &countingInjector{}})
	if err != nil {
		t.Fatalf("RunReconcile: %v", err)
	}
	if len(result.CreatedEpisodeIDs) != 1 {
		t.Fatalf("created = %v, want 1", result.CreatedEpisodeIDs)
	}
	assertTargetState(t, db, "default:codex-a", state.EpisodeStateWaiting)
}

func TestOverdueCollapseSingleInjection(t *testing.T) {
	db := openRunnerTestDB(t)
	past := runnerNow.Add(-4 * time.Hour)
	if err := state.CreateEpisode(context.Background(), db, state.EpisodeSpec{
		ID: "ep-overdue", TargetID: "default:codex-a", SessionID: "default", StableTerminalID: "codex-a", PaneID: "pane-1",
		Adapter: "codex", Agent: "codex", FailureKind: state.FailureKindTransient, Classification: "Codex network error: gateway timeout; retry", TimingSource: state.TimingSourceImmediate, DueAt: &past,
	}, runnerNow); err != nil {
		t.Fatalf("create overdue episode: %v", err)
	}
	injector := &countingInjector{}
	server := startRunnerFakeHerdr(t, snapshotHandler(t, []map[string]any{{"id": "codex-a", "agent": "codex", "pane_id": "pane-1", "status": "blocked", "detection_text": "Codex network error: gateway timeout; retry"}}))

	result, err := RunReconcile(context.Background(), ReconcileSpec{DB: db, Client: herdr.NewClient(server.SocketPath()), Config: config.Defaults(), Clock: clock.NewFake(runnerNow), Injector: injector, WorkerCount: 1})
	if err != nil {
		t.Fatalf("RunReconcile: %v", err)
	}
	if len(result.Sweep.Episodes) != 1 || result.Sweep.Episodes[0].EpisodeID != "ep-overdue" {
		t.Fatalf("sweep episodes = %+v, want one overdue episode", result.Sweep.Episodes)
	}
	if got := injector.count.Load(); got != 1 {
		t.Fatalf("injections = %d, want 1", got)
	}
	row := readEpisode(t, db, "ep-overdue")
	if row.state != state.EpisodeStateDue || row.attempts != 1 {
		t.Fatalf("row = %+v, want due with one attempt", row)
	}
}

func TestOverdueConcurrentHookAndReconcileSingleInjection(t *testing.T) {
	db := openRunnerTestDB(t)
	past := runnerNow.Add(-4 * time.Hour)
	if err := state.CreateEpisode(context.Background(), db, state.EpisodeSpec{
		ID: "ep-race", TargetID: "default:codex-a", SessionID: "default", StableTerminalID: "codex-a", PaneID: "pane-1",
		Adapter: "codex", Agent: "codex", FailureKind: state.FailureKindTransient, Classification: "Codex network error: gateway timeout; retry", TimingSource: state.TimingSourceImmediate, DueAt: &past,
	}, runnerNow); err != nil {
		t.Fatalf("create overdue episode: %v", err)
	}
	injector := &countingInjector{block: make(chan struct{})}
	server := startRunnerFakeHerdr(t, snapshotHandler(t, []map[string]any{{"id": "codex-a", "agent": "codex", "pane_id": "pane-1", "status": "blocked", "detection_text": "Codex network error: gateway timeout; retry"}}))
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
		if err == nil && result.AttemptErr != nil && !errors.Is(result.AttemptErr, recovery.ErrLeaseUnavailable) {
			err = result.AttemptErr
		}
		errs[0] = err
	}()
	go func() {
		defer wg.Done()
		<-start
		_, errs[1] = RunReconcile(context.Background(), ReconcileSpec{DB: db, Client: herdr.NewClient(server.SocketPath()), Config: config.Defaults(), Clock: clock.NewFake(runnerNow), Injector: injector, Semaphore: sem, WorkerCount: 1})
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
	if got := injector.count.Load(); got != 1 {
		t.Fatalf("injections = %d, want 1", got)
	}
	row := readEpisode(t, db, "ep-race")
	if row.state != state.EpisodeStateDue || row.attempts != 1 {
		t.Fatalf("row = %+v, want due with one attempt", row)
	}
}

type countingInjector struct {
	count atomic.Int64
	block chan struct{}
}

func (i *countingInjector) Inject(ctx context.Context, _ recovery.TargetIdentity) error {
	i.count.Add(1)
	if i.block != nil {
		select {
		case <-i.block:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

type episodeRow struct {
	targetID, stableTerminalID, paneID, state, failureKind, timingSource string
	dueAt                                                                time.Time
	attempts                                                             int
}

func openRunnerTestDB(t *testing.T) *sql.DB {
	t.Helper()
	temp := sqlitetest.Open(t)
	if err := temp.DB.Close(); err != nil {
		t.Fatalf("close sqlitetest bootstrap db: %v", err)
	}
	db, err := state.Open(context.Background(), temp.Path)
	if err != nil {
		t.Fatalf("state.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func hookEventJSON(t *testing.T, event, paneID, workspaceID, agentID, agent, status, detectionText string) []byte {
	t.Helper()
	payload := map[string]any{"event": event, "data": map[string]any{"pane_id": paneID, "workspace_id": workspaceID, "id": agentID, "agent": agent, "agent_status": status, "detection_text": detectionText}}
	out, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal hook event: %v", err)
	}
	return out
}

func startRunnerFakeHerdr(t *testing.T, handler fakeherdr.Handler) *fakeherdr.Server {
	t.Helper()
	server, err := fakeherdr.Start(handler)
	if err != nil {
		t.Fatalf("fakeherdr.Start: %v", err)
	}
	t.Cleanup(func() { _ = server.Close() })
	return server
}

func snapshotHandler(t *testing.T, agents []map[string]any) fakeherdr.Handler {
	t.Helper()
	return func(conn *fakeherdr.Connection, payload json.RawMessage) error {
		var req herdr.Request
		if err := json.Unmarshal(payload, &req); err != nil {
			return err
		}
		if req.Method != herdr.MethodSessionSnapshot {
			return errors.New("unexpected method " + string(req.Method))
		}
		return conn.SendJSON(map[string]any{"id": req.ID, "result": map[string]any{"sessions": []map[string]any{{"name": "default", "agents": agents}}}})
	}
}

func readEpisode(t *testing.T, db *sql.DB, episodeID string) episodeRow {
	t.Helper()
	var row episodeRow
	var dueText sql.NullString
	if err := db.QueryRow(`SELECT target_id, stable_terminal_id, pane_id, state, failure_kind, timing_source, due_at, attempts FROM failure_episode WHERE id = ?`, episodeID).Scan(&row.targetID, &row.stableTerminalID, &row.paneID, &row.state, &row.failureKind, &row.timingSource, &dueText, &row.attempts); err != nil {
		t.Fatalf("read episode %s: %v", episodeID, err)
	}
	if dueText.Valid && dueText.String != "" {
		var err error
		row.dueAt, err = time.Parse(time.RFC3339Nano, dueText.String)
		if err != nil {
			t.Fatalf("parse due_at %q: %v", dueText.String, err)
		}
	}
	return row
}

func countEpisodes(t *testing.T, db *sql.DB) int {
	t.Helper()
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM failure_episode`).Scan(&count); err != nil {
		t.Fatalf("count episodes: %v", err)
	}
	return count
}

func assertTargetState(t *testing.T, db *sql.DB, targetID, want string) {
	t.Helper()
	var got string
	if err := db.QueryRow(`SELECT state FROM failure_episode WHERE target_id = ?`, targetID).Scan(&got); err != nil {
		t.Fatalf("read state for %s: %v", targetID, err)
	}
	if got != want {
		t.Fatalf("state for %s = %q, want %q", targetID, got, want)
	}
}

func waitUntil(t *testing.T, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition not reached before deadline")
}

var _ recovery.Injector = (*countingInjector)(nil)
