package recovery

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/config"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/state"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/testkit/clock"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/testkit/sqlitetest"
)

var testNow = time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)

func TestPolicyRateLimitParsedReset(t *testing.T) {
	policy := config.Defaults().RetryPolicy
	reset := testNow.Add(17 * time.Minute)
	due, source, err := ComputeNextDueTime(state.FailureKindRateLimit, 0, policy, &reset, testNow)
	if err != nil {
		t.Fatalf("ComputeNextDueTime: %v", err)
	}
	want := reset.Add(policy.SafetyMargin)
	if !due.Equal(want) {
		t.Fatalf("due = %s, want %s", due, want)
	}
	if source != state.TimingSourceParsedReset {
		t.Fatalf("source = %q, want %q", source, state.TimingSourceParsedReset)
	}
}

func TestPolicyBoundedFallback(t *testing.T) {
	policy := config.Defaults().RetryPolicy
	for _, tc := range []struct {
		name     string
		attempts int
		want     time.Duration
	}{
		{name: "first", attempts: 0, want: time.Minute},
		{name: "second", attempts: 1, want: 2 * time.Minute},
		{name: "third", attempts: 2, want: 5 * time.Minute},
		{name: "fourth", attempts: 3, want: 10 * time.Minute},
		{name: "past configured sequence uses last bounded delay", attempts: 10, want: 10 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			due, source, err := ComputeNextDueTime(state.FailureKindRateLimit, tc.attempts, policy, nil, testNow)
			if err != nil {
				t.Fatalf("ComputeNextDueTime: %v", err)
			}
			if !due.Equal(testNow.Add(tc.want)) {
				t.Fatalf("due = %s, want %s", due, testNow.Add(tc.want))
			}
			if source != state.TimingSourceRetryPolicy {
				t.Fatalf("source = %q, want %q", source, state.TimingSourceRetryPolicy)
			}
		})
	}

	capped := config.RetryPolicy{BackoffSequence: []time.Duration{20 * time.Minute}, MaxAttempts: 1, MaxWait: time.Hour}
	due, source, err := ComputeNextDueTime(state.FailureKindRateLimit, 0, capped, nil, testNow)
	if err != nil {
		t.Fatalf("ComputeNextDueTime capped: %v", err)
	}
	if !due.Equal(testNow.Add(15 * time.Minute)) {
		t.Fatalf("capped due = %s, want %s", due, testNow.Add(15*time.Minute))
	}
	if source != state.TimingSourceRetryPolicy {
		t.Fatalf("capped source = %q, want %q", source, state.TimingSourceRetryPolicy)
	}
}

func TestPolicyTransientImmediateAttempt(t *testing.T) {
	fakeClock := clock.NewFake(testNow)
	policy := config.Defaults().RetryPolicy
	due, source, err := ComputeNextDueTime(state.FailureKindTransient, 0, policy, nil, fakeClock.Now())
	if err != nil {
		t.Fatalf("ComputeNextDueTime immediate: %v", err)
	}
	if !due.Equal(fakeClock.Now()) {
		t.Fatalf("immediate due = %s, want %s", due, fakeClock.Now())
	}
	if source != state.TimingSourceImmediate {
		t.Fatalf("immediate source = %q, want %q", source, state.TimingSourceImmediate)
	}

	fakeClock.Advance(30 * time.Second)
	due, source, err = ComputeNextDueTime(state.FailureKindTransient, 1, policy, nil, fakeClock.Now())
	if err != nil {
		t.Fatalf("ComputeNextDueTime backoff: %v", err)
	}
	if !due.Equal(fakeClock.Now().Add(time.Minute)) {
		t.Fatalf("backoff due = %s, want %s", due, fakeClock.Now().Add(time.Minute))
	}
	if source != state.TimingSourceRetryPolicy {
		t.Fatalf("backoff source = %q, want %q", source, state.TimingSourceRetryPolicy)
	}
}

func TestOverrideAppliesTimingOnly(t *testing.T) {
	db := openRecoveryTestDB(t)
	ctx := context.Background()
	future := testNow.Add(time.Hour)
	if err := state.CreateEpisode(ctx, db, testEpisodeSpec("ep-at", state.FailureKindRateLimit, &future), testNow); err != nil {
		t.Fatalf("create ep-at: %v", err)
	}
	resumeAt := testNow.Add(45 * time.Minute)
	appliedAt, err := ApplyOneShotOverride(ctx, db, OverrideSpec{ID: "ov-at", EpisodeID: "ep-at", ResumeAt: &resumeAt}, testNow)
	if err != nil {
		t.Fatalf("ApplyOneShotOverride resume-at: %v", err)
	}
	if !appliedAt.Equal(resumeAt) {
		t.Fatalf("applied resume-at = %s, want %s", appliedAt, resumeAt)
	}
	assertEpisodeTimingOnly(t, db, "ep-at", resumeAt, state.EpisodeStateWaiting)

	if err := state.CreateEpisode(ctx, db, testEpisodeSpec("ep-after", state.FailureKindTransient, nil), testNow); err != nil {
		t.Fatalf("create ep-after: %v", err)
	}
	appliedAt, err = ApplyOneShotOverride(ctx, db, OverrideSpec{ID: "ov-after", EpisodeID: "ep-after", ResumeAfter: 10 * time.Minute}, testNow)
	if err != nil {
		t.Fatalf("ApplyOneShotOverride resume-after: %v", err)
	}
	wantAfter := testNow.Add(10 * time.Minute)
	if !appliedAt.Equal(wantAfter) {
		t.Fatalf("applied resume-after = %s, want %s", appliedAt, wantAfter)
	}
	assertEpisodeTimingOnly(t, db, "ep-after", wantAfter, state.EpisodeStateWaiting)

	for _, overrideID := range []string{"ov-at", "ov-after"} {
		var consumed sql.NullString
		if err := db.QueryRow(`SELECT consumed_at FROM one_shot_override WHERE id = ?`, overrideID).Scan(&consumed); err != nil {
			t.Fatalf("read override %s: %v", overrideID, err)
		}
		if !consumed.Valid || consumed.String == "" {
			t.Fatalf("override %s was not consumed", overrideID)
		}
	}
}

func TestOverrideRejectsInactiveEpisode(t *testing.T) {
	db := openRecoveryTestDB(t)
	ctx := context.Background()
	if err := state.CreateEpisode(ctx, db, testEpisodeSpec("ep-needs", state.FailureKindRateLimit, nil), testNow); err != nil {
		t.Fatalf("create episode: %v", err)
	}
	if err := state.TransitionEpisode(ctx, db, "ep-needs", state.EpisodeStateNeedsAttention, testNow); err != nil {
		t.Fatalf("transition to needs_attention: %v", err)
	}
	resumeAt := testNow.Add(time.Hour)
	_, err := ApplyOneShotOverride(ctx, db, OverrideSpec{ID: "ov-needs", EpisodeID: "ep-needs", ResumeAt: &resumeAt}, testNow)
	if !errors.Is(err, state.ErrEpisodeNotActive) {
		t.Fatalf("ApplyOneShotOverride needs_attention error = %v, want ErrEpisodeNotActive", err)
	}

	if err := state.CreateEpisode(ctx, db, testEpisodeSpec("ep-cancelled", state.FailureKindRateLimit, nil), testNow); err != nil {
		t.Fatalf("create cancelled episode: %v", err)
	}
	if err := state.TransitionEpisode(ctx, db, "ep-cancelled", state.EpisodeStateCancelled, testNow); err != nil {
		t.Fatalf("cancel episode: %v", err)
	}
	_, err = ApplyOneShotOverride(ctx, db, OverrideSpec{ID: "ov-cancelled", EpisodeID: "ep-cancelled", ResumeAt: &resumeAt}, testNow)
	if !errors.Is(err, state.ErrEpisodeNotActive) {
		t.Fatalf("ApplyOneShotOverride cancelled error = %v, want ErrEpisodeNotActive", err)
	}
}

func TestEpisodeNeedsAttentionOnExhaustion(t *testing.T) {
	db := openRecoveryTestDB(t)
	ctx := context.Background()
	if err := state.CreateEpisode(ctx, db, testEpisodeSpec("ep-exhausted", state.FailureKindRateLimit, nil), testNow); err != nil {
		t.Fatalf("create episode: %v", err)
	}
	if _, err := db.Exec(`UPDATE failure_episode SET attempts = ? WHERE id = ?`, config.Defaults().RetryPolicy.MaxAttempts, "ep-exhausted"); err != nil {
		t.Fatalf("seed attempts: %v", err)
	}
	exhausted, err := TransitionEpisodeIfExhausted(ctx, db, "ep-exhausted", testNow.Add(time.Minute), config.Defaults().RetryPolicy, testNow.Add(time.Second))
	if err != nil {
		t.Fatalf("TransitionEpisodeIfExhausted: %v", err)
	}
	if !exhausted {
		t.Fatal("exhausted = false, want true")
	}
	if got := readEpisodeState(t, db, "ep-exhausted"); got != state.EpisodeStateNeedsAttention {
		t.Fatalf("state = %q, want %q", got, state.EpisodeStateNeedsAttention)
	}
}

func TestEpisodeNeedsAttentionRequiresAcknowledgement(t *testing.T) {
	db := openRecoveryTestDB(t)
	ctx := context.Background()
	if err := state.CreateEpisode(ctx, db, testEpisodeSpec("ep-ack", state.FailureKindRateLimit, nil), testNow); err != nil {
		t.Fatalf("create episode: %v", err)
	}
	if err := state.TransitionEpisode(ctx, db, "ep-ack", state.EpisodeStateNeedsAttention, testNow); err != nil {
		t.Fatalf("transition needs_attention: %v", err)
	}
	if err := state.TransitionEpisode(ctx, db, "ep-ack", state.EpisodeStateDue, testNow.Add(time.Second)); !errors.Is(err, state.ErrInvalidTransition) {
		t.Fatalf("needs_attention -> due error = %v, want ErrInvalidTransition", err)
	}
	if got := readEpisodeState(t, db, "ep-ack"); got != state.EpisodeStateNeedsAttention {
		t.Fatalf("state after invalid transition = %q, want %q", got, state.EpisodeStateNeedsAttention)
	}
	if err := state.AcknowledgeEpisode(ctx, db, "ep-ack", testNow.Add(2*time.Second)); err != nil {
		t.Fatalf("acknowledge: %v", err)
	}
	if got := readEpisodeState(t, db, "ep-ack"); got != state.EpisodeStateAcknowledged {
		t.Fatalf("state after acknowledge = %q, want %q", got, state.EpisodeStateAcknowledged)
	}
}

func TestExhaustionRespectsMaxWait(t *testing.T) {
	db := openRecoveryTestDB(t)
	ctx := context.Background()
	createdAt := testNow
	futureDue := createdAt.Add(6 * time.Minute)
	if err := state.CreateEpisode(ctx, db, testEpisodeSpec("ep-maxwait", state.FailureKindRateLimit, &futureDue), createdAt); err != nil {
		t.Fatalf("create episode: %v", err)
	}
	policy := config.Defaults().RetryPolicy
	policy.MaxWait = 5 * time.Minute
	exhausted, err := TransitionEpisodeIfExhausted(ctx, db, "ep-maxwait", futureDue, policy, createdAt.Add(time.Second))
	if err != nil {
		t.Fatalf("TransitionEpisodeIfExhausted: %v", err)
	}
	if !exhausted {
		t.Fatal("exhausted = false, want true")
	}
	if got := readEpisodeState(t, db, "ep-maxwait"); got != state.EpisodeStateNeedsAttention {
		t.Fatalf("state = %q, want %q", got, state.EpisodeStateNeedsAttention)
	}
}

func openRecoveryTestDB(t *testing.T) *sql.DB {
	t.Helper()
	temp := sqlitetest.Open(t)
	if err := temp.DB.Close(); err != nil {
		t.Fatalf("close sqlitetest bootstrap db: %v", err)
	}
	db, err := state.Open(context.Background(), temp.Path)
	if err != nil {
		t.Fatalf("open recovery test db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func testEpisodeSpec(id, failureKind string, dueAt *time.Time) state.EpisodeSpec {
	return state.EpisodeSpec{
		ID:               id,
		TargetID:         "target-" + id,
		SessionID:        "default",
		StableTerminalID: "terminal-" + id,
		PaneID:           "pane-" + id,
		Adapter:          "codex",
		Agent:            "worker",
		FailureKind:      failureKind,
		Classification:   "recognized " + failureKind,
		TimingSource:     state.TimingSourceRetryPolicy,
		DueAt:            dueAt,
	}
}

func assertEpisodeTimingOnly(t *testing.T, db *sql.DB, episodeID string, wantDue time.Time, wantState string) {
	t.Helper()
	var adapter, failureKind, classification, timingSource, episodeState, dueText string
	if err := db.QueryRow(`SELECT adapter, failure_kind, classification, timing_source, state, due_at FROM failure_episode WHERE id = ?`, episodeID).Scan(&adapter, &failureKind, &classification, &timingSource, &episodeState, &dueText); err != nil {
		t.Fatalf("read episode %s: %v", episodeID, err)
	}
	if adapter != "codex" {
		t.Fatalf("adapter = %q, want codex", adapter)
	}
	wantFailureKind := state.FailureKindRateLimit
	if episodeID == "ep-after" {
		wantFailureKind = state.FailureKindTransient
	}
	if failureKind != wantFailureKind {
		t.Fatalf("failure_kind = %q, want %q", failureKind, wantFailureKind)
	}
	if classification != "recognized "+wantFailureKind {
		t.Fatalf("classification = %q, want %q", classification, "recognized "+wantFailureKind)
	}
	if timingSource != state.TimingSourceOneShotOverride {
		t.Fatalf("timing_source = %q, want %q", timingSource, state.TimingSourceOneShotOverride)
	}
	if episodeState != wantState {
		t.Fatalf("state = %q, want %q", episodeState, wantState)
	}
	due, err := time.Parse(time.RFC3339Nano, dueText)
	if err != nil {
		t.Fatalf("parse due_at %q: %v", dueText, err)
	}
	if !due.Equal(wantDue) {
		t.Fatalf("due_at = %s, want %s", due, wantDue)
	}
}

func readEpisodeState(t *testing.T, db *sql.DB, episodeID string) string {
	t.Helper()
	var got string
	if err := db.QueryRow(`SELECT state FROM failure_episode WHERE id = ?`, episodeID).Scan(&got); err != nil {
		t.Fatalf("read state for %s: %v", episodeID, err)
	}
	return got
}
