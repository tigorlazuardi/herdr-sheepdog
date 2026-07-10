package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var testNow = time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)

func TestAcquireLeaseContentionExpiryRenewRelease(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	spec := testLeaseSpec("holder-1")
	acquired, err := AcquireLease(ctx, db, spec, testNow, time.Minute)
	if err != nil || !acquired {
		t.Fatalf("first acquire = %v, %v; want true, nil", acquired, err)
	}

	acquired, err = AcquireLease(ctx, db, testLeaseSpec("holder-2"), testNow.Add(30*time.Second), time.Minute)
	if err != nil {
		t.Fatalf("contending acquire: %v", err)
	}
	if acquired {
		t.Fatal("contending acquire won while lease is live")
	}

	if err := RenewLease(ctx, db, "target-1", "holder-2", testNow, time.Minute); !errors.Is(err, ErrLeaseNotHeld) {
		t.Fatalf("renew by stale holder error = %v, want ErrLeaseNotHeld", err)
	}
	if err := RenewLease(ctx, db, "target-1", "holder-1", testNow.Add(40*time.Second), time.Minute); err != nil {
		t.Fatalf("renew by holder: %v", err)
	}
	if err := ReleaseLease(ctx, db, "target-1", "holder-2"); !errors.Is(err, ErrLeaseNotHeld) {
		t.Fatalf("release by stale holder error = %v, want ErrLeaseNotHeld", err)
	}
	if err := ReleaseLease(ctx, db, "target-1", "holder-1"); err != nil {
		t.Fatalf("release by holder: %v", err)
	}

	acquired, err = AcquireLease(ctx, db, testLeaseSpec("holder-2"), testNow.Add(2*time.Minute), time.Minute)
	if err != nil || !acquired {
		t.Fatalf("acquire after release = %v, %v; want true, nil", acquired, err)
	}

	acquired, err = AcquireLease(ctx, db, testLeaseSpec("holder-3"), testNow.Add(4*time.Minute), time.Minute)
	if err != nil || !acquired {
		t.Fatalf("acquire expired lease = %v, %v; want true, nil", acquired, err)
	}
}

func TestAcquireLeaseValidatesRunnerKind(t *testing.T) {
	db := openTestDB(t)
	spec := testLeaseSpec("holder-1")
	spec.RunnerKind = "other"
	_, err := AcquireLease(context.Background(), db, spec, testNow, time.Minute)
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("AcquireLease error = %v, want ErrValidation", err)
	}
}

func TestEpisodeLifecycleValidationAttemptAndAcknowledgement(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	if err := CreateEpisode(ctx, db, testEpisodeSpec("ep-1", nil), testNow); err != nil {
		t.Fatalf("create episode: %v", err)
	}
	if err := TransitionEpisode(ctx, db, "ep-1", EpisodeStateConfirmed, testNow); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("invalid transition error = %v, want ErrInvalidTransition", err)
	}
	if err := TransitionEpisode(ctx, db, "ep-1", EpisodeStateAttempting, testNow.Add(time.Second)); err != nil {
		t.Fatalf("due -> attempting: %v", err)
	}
	if err := RecordEpisodeAttempt(ctx, db, "ep-1", testNow.Add(2*time.Second), "injected"); err != nil {
		t.Fatalf("record attempt: %v", err)
	}
	if err := TransitionEpisode(ctx, db, "ep-1", EpisodeStateConfirming, testNow.Add(3*time.Second)); err != nil {
		t.Fatalf("attempting -> confirming: %v", err)
	}
	if err := TransitionEpisode(ctx, db, "ep-1", EpisodeStateConfirmed, testNow.Add(4*time.Second)); err != nil {
		t.Fatalf("confirming -> confirmed: %v", err)
	}

	var attempts int
	var completedAt string
	if err := db.QueryRow(`SELECT attempts, completed_at FROM failure_episode WHERE id = 'ep-1'`).Scan(&attempts, &completedAt); err != nil {
		t.Fatalf("read completed episode: %v", err)
	}
	if attempts != 1 || completedAt == "" {
		t.Fatalf("attempts/completed_at = %d/%q, want 1/non-empty", attempts, completedAt)
	}

	if err := CreateEpisode(ctx, db, testEpisodeSpec("ep-2", nil), testNow); err != nil {
		t.Fatalf("create ep-2: %v", err)
	}
	if err := TransitionEpisode(ctx, db, "ep-2", EpisodeStateNeedsAttention, testNow); err != nil {
		t.Fatalf("due -> needs_attention: %v", err)
	}
	if err := AcknowledgeEpisode(ctx, db, "ep-1", testNow); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("ack confirmed error = %v, want ErrInvalidTransition", err)
	}
	if err := AcknowledgeEpisode(ctx, db, "ep-2", testNow.Add(time.Second)); err != nil {
		t.Fatalf("ack needs_attention: %v", err)
	}
}

func TestSupersedeEpisodeFromActiveOnly(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	future := testNow.Add(time.Hour)
	if err := CreateEpisode(ctx, db, testEpisodeSpec("ep-1", &future), testNow); err != nil {
		t.Fatalf("create episode: %v", err)
	}
	if err := SupersedeEpisode(ctx, db, "ep-1", testNow.Add(time.Second)); err != nil {
		t.Fatalf("supersede active: %v", err)
	}
	var state string
	var supersededAt string
	if err := db.QueryRow(`SELECT state, superseded_at FROM failure_episode WHERE id = 'ep-1'`).Scan(&state, &supersededAt); err != nil {
		t.Fatalf("read superseded episode: %v", err)
	}
	if state != EpisodeStateSuperseded || supersededAt == "" {
		t.Fatalf("state/superseded_at = %q/%q", state, supersededAt)
	}
	if err := SupersedeEpisode(ctx, db, "ep-1", testNow.Add(2*time.Second)); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("supersede terminal error = %v, want ErrInvalidTransition", err)
	}
}

func TestOneShotOverrideRequiresActiveEpisodeAndSinglePending(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	if err := CreateEpisode(ctx, db, testEpisodeSpec("ep-1", nil), testNow); err != nil {
		t.Fatalf("create episode: %v", err)
	}
	if err := CreateOneShotOverride(ctx, db, "ov-1", "ep-1", testNow.Add(time.Hour), testNow); err != nil {
		t.Fatalf("create override: %v", err)
	}
	if err := CreateOneShotOverride(ctx, db, "ov-2", "ep-1", testNow.Add(2*time.Hour), testNow); !errors.Is(err, ErrOverrideAlreadyPending) {
		t.Fatalf("second pending override error = %v, want ErrOverrideAlreadyPending", err)
	}
	if err := ConsumeOneShotOverride(ctx, db, "ov-1", testNow.Add(time.Minute)); err != nil {
		t.Fatalf("consume override: %v", err)
	}
	if err := CreateOneShotOverride(ctx, db, "ov-2", "ep-1", testNow.Add(2*time.Hour), testNow); err != nil {
		t.Fatalf("create override after consume: %v", err)
	}
	if err := TransitionEpisode(ctx, db, "ep-1", EpisodeStateCancelled, testNow.Add(2*time.Minute)); err != nil {
		t.Fatalf("cancel episode: %v", err)
	}
	if err := CreateOneShotOverride(ctx, db, "ov-3", "ep-1", testNow.Add(3*time.Hour), testNow); !errors.Is(err, ErrEpisodeNotActive) {
		t.Fatalf("override terminal episode error = %v, want ErrEpisodeNotActive", err)
	}
}

func TestPurgeCompletedAppliesAgeAndRowLimitButKeepsNeedsAttention(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	seedCompletedEpisode(t, db, "old", EpisodeStateConfirmed, testNow.Add(-40*24*time.Hour))
	seedCompletedEpisode(t, db, "recent-1", EpisodeStateConfirmed, testNow.Add(-3*time.Hour))
	seedCompletedEpisode(t, db, "recent-2", EpisodeStateCancelled, testNow.Add(-2*time.Hour))
	seedCompletedEpisode(t, db, "recent-3", EpisodeStateSuperseded, testNow.Add(-time.Hour))
	seedNeedsAttentionEpisode(t, db, "needs", testNow.Add(-60*24*time.Hour))
	if _, err := db.Exec(`INSERT INTO one_shot_override (id, episode_id, resume_at, created_at) VALUES ('ov-old', 'old', ?, ?)`, formatTimestamp(testNow), formatTimestamp(testNow)); err != nil {
		t.Fatalf("insert override for old episode: %v", err)
	}

	purged, err := PurgeCompleted(ctx, db, testNow, 30*24*time.Hour, 2)
	if err != nil {
		t.Fatalf("purge completed: %v", err)
	}
	if purged != 2 {
		t.Fatalf("purged = %d, want 2", purged)
	}
	wantPresent := []string{"recent-2", "recent-3", "needs"}
	for _, id := range wantPresent {
		if !episodeExists(t, db, id) {
			t.Fatalf("episode %s was purged unexpectedly", id)
		}
	}
	for _, id := range []string{"old", "recent-1"} {
		if episodeExists(t, db, id) {
			t.Fatalf("episode %s survived purge unexpectedly", id)
		}
	}
	var overrides int
	if err := db.QueryRow(`SELECT COUNT(*) FROM one_shot_override WHERE episode_id = 'old'`).Scan(&overrides); err != nil {
		t.Fatalf("count overrides: %v", err)
	}
	if overrides != 0 {
		t.Fatalf("override cascade count = %d, want 0", overrides)
	}
}

func TestAcquireLeaseMultiprocessExactlyOneWinner(t *testing.T) {
	if os.Getenv("SHEEPDOG_STATE_HELPER") == "acquire-lease" {
		runAcquireLeaseHelper(t)
		return
	}

	path := filepath.Join(t.TempDir(), "state.sqlite")
	db, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("open parent db: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close parent db: %v", err)
	}

	const procs = 8
	start := filepath.Join(t.TempDir(), "start")
	var wg sync.WaitGroup
	outputs := make([]string, procs)
	errs := make([]error, procs)
	for i := 0; i < procs; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			cmd := exec.Command(os.Args[0], "-test.run=TestAcquireLeaseMultiprocessExactlyOneWinner")
			cmd.Env = append(os.Environ(),
				"SHEEPDOG_STATE_HELPER=acquire-lease",
				"SHEEPDOG_STATE_DB="+path,
				"SHEEPDOG_STATE_START="+start,
				fmt.Sprintf("SHEEPDOG_STATE_HOLDER=holder-%d", i),
			)
			out, err := cmd.CombinedOutput()
			outputs[i] = string(out)
			errs[i] = err
		}(i)
	}
	if err := os.WriteFile(start, []byte("go"), 0o600); err != nil {
		t.Fatalf("release helper start gate: %v", err)
	}
	wg.Wait()

	winners := 0
	for i := 0; i < procs; i++ {
		if errs[i] != nil {
			t.Fatalf("helper %d failed: %v\n%s", i, errs[i], outputs[i])
		}
		if strings.Contains(outputs[i], "acquired=true") {
			winners++
		}
	}
	if winners != 1 {
		t.Fatalf("multiprocess winners = %d, want 1; outputs:\n%s", winners, strings.Join(outputs, "\n---\n"))
	}
}

func runAcquireLeaseHelper(t *testing.T) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if _, err := os.Stat(os.Getenv("SHEEPDOG_STATE_START")); err == nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	db, err := Open(context.Background(), os.Getenv("SHEEPDOG_STATE_DB"))
	if err != nil {
		t.Fatalf("helper open db: %v", err)
	}
	defer func() { _ = db.Close() }()
	acquired, err := AcquireLease(context.Background(), db, testLeaseSpec(os.Getenv("SHEEPDOG_STATE_HOLDER")), testNow, 5*time.Minute)
	if err != nil {
		t.Fatalf("helper acquire lease: %v", err)
	}
	fmt.Printf("acquired=%v\n", acquired)
}

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := Open(context.Background(), tempDBPath(t))
	if err != nil {
		t.Fatalf("open state db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func testLeaseSpec(holder string) LeaseSpec {
	return LeaseSpec{
		TargetID:         "target-1",
		SessionID:        "default",
		StableTerminalID: "terminal-1",
		PaneID:           "pane-1",
		HolderID:         holder,
		RunnerKind:       RunnerKindHookWorker,
	}
}

func testEpisodeSpec(id string, dueAt *time.Time) EpisodeSpec {
	return EpisodeSpec{
		ID:               id,
		TargetID:         "target-" + id,
		SessionID:        "default",
		StableTerminalID: "terminal-" + id,
		PaneID:           "pane-" + id,
		Adapter:          "codex",
		Agent:            "worker",
		FailureKind:      FailureKindRateLimit,
		Classification:   "rate limited",
		TimingSource:     TimingSourceRetryPolicy,
		DueAt:            dueAt,
	}
}

func seedCompletedEpisode(t *testing.T, db *sql.DB, id, state string, completedAt time.Time) {
	t.Helper()
	ts := formatTimestamp(completedAt)
	_, err := db.Exec(`INSERT INTO failure_episode (id, target_id, session_id, stable_terminal_id, pane_id, adapter, agent, failure_kind, classification, timing_source, state, attempts, completed_at, created_at, updated_at) VALUES (?, ?, 'default', ?, ?, 'codex', 'worker', 'rate_limit', 'rate limited', 'retry_policy', ?, 0, ?, ?, ?)`, id, "target-"+id, "terminal-"+id, "pane-"+id, state, ts, ts, ts)
	if err != nil {
		t.Fatalf("seed completed episode %s: %v", id, err)
	}
}

func seedNeedsAttentionEpisode(t *testing.T, db *sql.DB, id string, updatedAt time.Time) {
	t.Helper()
	ts := formatTimestamp(updatedAt)
	_, err := db.Exec(`INSERT INTO failure_episode (id, target_id, session_id, stable_terminal_id, pane_id, adapter, agent, failure_kind, classification, timing_source, state, attempts, created_at, updated_at) VALUES (?, ?, 'default', ?, ?, 'codex', 'worker', 'rate_limit', 'rate limited', 'retry_policy', 'needs_attention', 3, ?, ?)`, id, "target-"+id, "terminal-"+id, "pane-"+id, ts, ts)
	if err != nil {
		t.Fatalf("seed needs_attention episode %s: %v", id, err)
	}
}

func episodeExists(t *testing.T, db *sql.DB, id string) bool {
	t.Helper()
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM failure_episode WHERE id = ?`, id).Scan(&count); err != nil {
		t.Fatalf("count episode %s: %v", id, err)
	}
	return count == 1
}
