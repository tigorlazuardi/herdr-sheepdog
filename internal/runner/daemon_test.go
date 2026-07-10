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

func TestDaemonBootstrapsFromSnapshotBeforeSubscribing(t *testing.T) {
	db := openRunnerTestDB(t)
	clk := clock.NewFake(runnerNow)
	injector := &countingInjector{}
	server := startRunnerFakeHerdr(t, orderedDaemonHandler(t, []map[string]any{{"id": "codex", "agent": "codex", "pane_id": "pane-1", "status": "blocked", "detection_text": "Codex network error: gateway timeout; retry"}}, nil))

	ctx, cancel := context.WithCancel(context.Background())
	done := runDaemonAsync(t, ctx, DaemonSpec{DB: db, Client: daemonClient(server), Config: instantConfig(), Clock: clk, Injector: injector, WorkerCount: 1})
	waitUntil(t, func() bool {
		return injector.count.Load() == 1 && episodeAttempts(t, db) == 1 && noAttemptingEpisodes(t, db)
	})
	cancel()
	result := <-done
	if result.err != nil {
		t.Fatalf("RunDaemon: %v", result.err)
	}
	if len(result.result.CreatedEpisodeIDs) != 1 || result.result.Attempted != 1 {
		t.Fatalf("result = %+v, want one bootstrap-created attempted episode", result.result)
	}
	row := readEpisode(t, db, result.result.CreatedEpisodeIDs[0])
	if row.targetID != "default:codex" || row.paneID != "pane-1" || row.attempts != 1 {
		t.Fatalf("row = %+v", row)
	}
}

func TestDaemonReconnectResubscribesAndResnapshots(t *testing.T) {
	db := openRunnerTestDB(t)
	injector := &countingInjector{}
	reconnected := make(chan struct{})
	server := startRunnerFakeHerdr(t, reconnectDaemonHandler(t, reconnected))

	ctx, cancel := context.WithCancel(context.Background())
	done := runDaemonAsync(t, ctx, DaemonSpec{DB: db, Client: daemonClient(server), Config: instantConfig(), Clock: clock.NewFake(runnerNow), Injector: injector})
	select {
	case <-reconnected:
	case <-time.After(2 * time.Second):
		t.Fatal("daemon did not survive disconnect and resubscribe")
	}
	waitUntil(t, func() bool {
		return injector.count.Load() == 1 && episodeAttempts(t, db) == 1 && noAttemptingEpisodes(t, db) && targetStateIs(t, db, "default:codex", state.EpisodeStateDue)
	})
	cancel()
	result := <-done
	if result.err != nil {
		t.Fatalf("RunDaemon: %v", result.err)
	}
	if got := countEpisodes(t, db); got != 1 {
		t.Fatalf("episodes = %d, want 1", got)
	}
	// Confirmation is a synchronous one-shot detector.Status check; this fake's snapshot never reports working, so the completed leased attempt returns to Due, matching TestHookWorkerTransientImmediateAttempt.
	assertTargetState(t, db, "default:codex", state.EpisodeStateDue)
}

func TestDaemonDedupeSkipsRepeatedInjectionForSameEvent(t *testing.T) {
	db := openRunnerTestDB(t)
	if err := state.CreateEpisode(context.Background(), db, state.EpisodeSpec{
		ID: "ep-marker", TargetID: "default:marker", SessionID: "default", StableTerminalID: "marker", PaneID: "pane-marker-old",
		Adapter: "codex", Agent: "codex", FailureKind: state.FailureKindTransient, Classification: "marker", TimingSource: state.TimingSourceImmediate, DueAt: &runnerNow,
	}, runnerNow); err != nil {
		t.Fatalf("create marker episode: %v", err)
	}
	injector := &countingInjector{}
	event := daemonEventFrame("pane.agent_detected", "default", map[string]any{"id": "codex", "agent": "codex", "pane_id": "pane-1", "status": "blocked", "detection_text": "Codex network error: gateway timeout; retry"})
	marker := daemonEventFrame("pane.moved", "default", map[string]any{"id": "marker", "agent": "codex", "old_pane_id": "pane-marker-old", "pane_id": "pane-marker-new"})
	server := startRunnerFakeHerdr(t, orderedDaemonHandler(t, nil, []map[string]any{event, event, marker}))

	ctx, cancel := context.WithCancel(context.Background())
	done := runDaemonAsync(t, ctx, DaemonSpec{DB: db, Client: daemonClient(server), Config: instantConfig(), Clock: clock.NewFake(runnerNow), Injector: injector})
	waitUntil(t, func() bool {
		return injector.count.Load() == 1 && countEpisodes(t, db) == 2 && episodeAttempts(t, db) == 1 && noAttemptingEpisodes(t, db) && markerPaneMoved(t, db)
	})
	cancel()
	result := <-done
	if result.err != nil {
		t.Fatalf("RunDaemon: %v", result.err)
	}
	if result.result.Deduped != 1 {
		t.Fatalf("result = %+v, want one deduped replay", result.result)
	}
	if got := injector.count.Load(); got != 1 {
		t.Fatalf("injections = %d, want 1", got)
	}
	row := readEpisode(t, db, result.result.EpisodeIDs[0])
	if row.attempts != 1 {
		t.Fatalf("attempts = %d, want 1", row.attempts)
	}
}

func TestDaemonPaneMovedUpdatesAddressNotIdentity(t *testing.T) {
	db := openRunnerTestDB(t)
	if err := state.CreateEpisode(context.Background(), db, state.EpisodeSpec{
		ID: "ep-move", TargetID: "default:term-1", SessionID: "default", StableTerminalID: "term-1", PaneID: "pane-old",
		Adapter: "codex", Agent: "codex", FailureKind: state.FailureKindTransient, Classification: "Codex network error: gateway timeout; retry", TimingSource: state.TimingSourceImmediate, DueAt: &runnerNow,
	}, runnerNow); err != nil {
		t.Fatalf("create episode: %v", err)
	}
	move := daemonEventFrame("pane.moved", "default", map[string]any{"id": "term-1", "agent": "codex", "old_pane_id": "pane-old", "pane_id": "pane-new"})
	classifyNewPane := daemonEventFrame("pane.agent_detected", "default", map[string]any{"id": "term-2", "agent": "codex", "pane_id": "pane-other", "status": "blocked", "detection_text": "Codex network error: gateway timeout; retry"})
	server := startRunnerFakeHerdr(t, orderedDaemonHandler(t, []map[string]any{{"id": "term-1", "agent": "codex", "pane_id": "pane-old", "status": "blocked", "detection_text": "Codex network error: gateway timeout; retry"}}, []map[string]any{move, classifyNewPane}))

	ctx, cancel := context.WithCancel(context.Background())
	done := runDaemonAsync(t, ctx, DaemonSpec{DB: db, Client: daemonClient(server), Config: instantConfig(), Clock: clock.NewFake(runnerNow), Injector: &countingInjector{}})
	waitUntil(t, func() bool {
		return countEpisodes(t, db) == 2 && episodeAttempts(t, db) >= 1 && noAttemptingEpisodes(t, db)
	})
	cancel()
	result := <-done
	if result.err != nil {
		t.Fatalf("RunDaemon: %v", result.err)
	}
	if result.result.Moved != 1 {
		t.Fatalf("result = %+v, want one move", result.result)
	}
	moved := readEpisode(t, db, "ep-move")
	if moved.targetID != "default:term-1" || moved.stableTerminalID != "term-1" || moved.paneID != "pane-new" {
		t.Fatalf("moved row = %+v, want same identity with new pane", moved)
	}
	var otherPane string
	if err := db.QueryRow(`SELECT pane_id FROM failure_episode WHERE target_id = ?`, "default:term-2").Scan(&otherPane); err != nil {
		t.Fatalf("read new target episode: %v", err)
	}
	if otherPane != "pane-other" {
		t.Fatalf("new pane episode pane = %q", otherPane)
	}
}

func TestDaemonGracefulShutdownOnContextCancel(t *testing.T) {
	db := openRunnerTestDB(t)
	subscribed := make(chan struct{})
	server := startRunnerFakeHerdr(t, blockingSubscribeHandler(t, subscribed))
	ctx, cancel := context.WithCancel(context.Background())
	done := runDaemonAsync(t, ctx, DaemonSpec{DB: db, Client: daemonClient(server), Config: config.Defaults(), Clock: clock.NewFake(runnerNow), Injector: &countingInjector{}})
	select {
	case <-subscribed:
	case <-time.After(2 * time.Second):
		t.Fatal("daemon did not subscribe")
	}
	cancel()
	select {
	case result := <-done:
		if result.err != nil {
			t.Fatalf("RunDaemon: %v", result.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("RunDaemon did not return after context cancel")
	}
}

type daemonRunResult struct {
	result DaemonResult
	err    error
}

func runDaemonAsync(t *testing.T, ctx context.Context, spec DaemonSpec) <-chan daemonRunResult {
	t.Helper()
	done := make(chan daemonRunResult, 1)
	go func() {
		result, err := RunDaemon(ctx, spec)
		done <- daemonRunResult{result: result, err: err}
	}()
	return done
}

func daemonClient(server *fakeherdr.Server) *herdr.Client {
	client := herdr.NewClient(server.SocketPath())
	client.Backoff = herdr.Backoff{Initial: time.Millisecond, Max: 5 * time.Millisecond}
	return client
}

func instantConfig() config.Config {
	cfg := config.Defaults()
	cfg.RetryPolicy.ConfirmationWindow = time.Hour
	return cfg
}

func orderedDaemonHandler(t *testing.T, snapshotAgents []map[string]any, events []map[string]any) fakeherdr.Handler {
	t.Helper()
	var mu sync.Mutex
	var sawSnapshot bool
	return func(conn *fakeherdr.Connection, payload json.RawMessage) error {
		var req herdr.Request
		if err := json.Unmarshal(payload, &req); err != nil {
			return err
		}
		switch req.Method {
		case herdr.MethodSessionSnapshot:
			mu.Lock()
			sawSnapshot = true
			mu.Unlock()
			return conn.SendJSON(map[string]any{"id": req.ID, "result": map[string]any{"sessions": []map[string]any{{"name": "default", "agents": snapshotAgents}}}})
		case herdr.MethodEventsSubscribe:
			mu.Lock()
			ok := sawSnapshot
			mu.Unlock()
			if !ok {
				return errors.New("subscribe before snapshot")
			}
			if err := conn.SendJSON(map[string]any{"event": "events.subscription_started"}); err != nil {
				return err
			}
			for _, event := range events {
				if err := conn.SendJSON(event); err != nil {
					return err
				}
			}
			return nil
		default:
			return errors.New("unexpected method " + string(req.Method))
		}
	}
}

func reconnectDaemonHandler(t *testing.T, reconnected chan<- struct{}) fakeherdr.Handler {
	t.Helper()
	var mu sync.Mutex
	subscribeCount := 0
	return func(conn *fakeherdr.Connection, payload json.RawMessage) error {
		var req herdr.Request
		if err := json.Unmarshal(payload, &req); err != nil {
			return err
		}
		switch req.Method {
		case herdr.MethodSessionSnapshot:
			return conn.SendJSON(map[string]any{"id": req.ID, "result": map[string]any{"sessions": []map[string]any{{"name": "default", "agents": []map[string]any{}}}}})
		case herdr.MethodEventsSubscribe:
			mu.Lock()
			subscribeCount++
			count := subscribeCount
			mu.Unlock()
			if err := conn.SendJSON(map[string]any{"event": "events.subscription_started"}); err != nil {
				return err
			}
			if count == 1 {
				return conn.Close()
			}
			select {
			case reconnected <- struct{}{}:
			default:
			}
			return conn.SendJSON(daemonEventFrame("pane.agent_detected", "default", map[string]any{"id": "codex", "agent": "codex", "pane_id": "pane-1", "status": "blocked", "detection_text": "Codex network error: gateway timeout; retry"}))
		default:
			return errors.New("unexpected method " + string(req.Method))
		}
	}
}

func blockingSubscribeHandler(t *testing.T, subscribed chan<- struct{}) fakeherdr.Handler {
	t.Helper()
	return func(conn *fakeherdr.Connection, payload json.RawMessage) error {
		var req herdr.Request
		if err := json.Unmarshal(payload, &req); err != nil {
			return err
		}
		switch req.Method {
		case herdr.MethodSessionSnapshot:
			return conn.SendJSON(map[string]any{"id": req.ID, "result": map[string]any{"sessions": []map[string]any{{"name": "default", "agents": []map[string]any{}}}}})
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

func daemonEventFrame(event, session string, data map[string]any) map[string]any {
	return map[string]any{"event": event, "session": session, "data": data}
}

func episodeAttempts(t *testing.T, db *sql.DB) int {
	t.Helper()
	var attempts int
	if err := db.QueryRow(`SELECT COALESCE(SUM(attempts), 0) FROM failure_episode`).Scan(&attempts); err != nil {
		t.Fatalf("sum episode attempts: %v", err)
	}
	return attempts
}

func noAttemptingEpisodes(t *testing.T, db *sql.DB) bool {
	t.Helper()
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM failure_episode WHERE state = ?`, state.EpisodeStateAttempting).Scan(&count); err != nil {
		t.Fatalf("count attempting episodes: %v", err)
	}
	return count == 0
}

func targetStateIs(t *testing.T, db *sql.DB, targetID, want string) bool {
	t.Helper()
	var got string
	if err := db.QueryRow(`SELECT state FROM failure_episode WHERE target_id = ?`, targetID).Scan(&got); err != nil {
		if err == sql.ErrNoRows {
			return false
		}
		t.Fatalf("read state for %s: %v", targetID, err)
	}
	return got == want
}

func markerPaneMoved(t *testing.T, db *sql.DB) bool {
	t.Helper()
	var paneID string
	if err := db.QueryRow(`SELECT pane_id FROM failure_episode WHERE target_id = ?`, "default:marker").Scan(&paneID); err != nil {
		t.Fatalf("read marker episode pane: %v", err)
	}
	return paneID == "pane-marker-new"
}

var _ recovery.Injector = (*countingInjector)(nil)
