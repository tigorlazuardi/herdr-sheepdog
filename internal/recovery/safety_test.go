package recovery

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/config"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/state"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/testkit/clock"
)

func TestJITRevalidationPassesAndConfirms(t *testing.T) {
	db := openRecoveryTestDB(t)
	ctx := context.Background()
	episode := createSafetyEpisode(t, db, "ep-jit-pass", nil)
	clk := clock.NewFake(testNow)
	detector := &fakeSafetyDetector{
		snapshot: TargetSnapshot{Identity: episode.Identity, Evidence: episode.Evidence, Status: TargetStatusParked, Parked: true},
		status:   TargetStatusSnapshot{Identity: episode.Identity, Status: TargetStatusWorking},
	}
	injector := &fakeSafetyInjector{}

	result, err := RunLeasedAttempt(ctx, db, safetyAttemptSpec("ep-jit-pass", clk, detector, injector, NewInjectionSemaphore()))
	if err != nil {
		t.Fatalf("RunLeasedAttempt: %v", err)
	}
	if !result.Injected || !result.Confirmed || result.Superseded {
		t.Fatalf("result = %+v, want injected+confirmed", result)
	}
	assertEpisodeStateAttemptsOutcome(t, db, "ep-jit-pass", state.EpisodeStateConfirmed, 1, "injected")
	if injector.calls != 1 {
		t.Fatalf("inject calls = %d, want 1", injector.calls)
	}
	assertLeaseReleased(t, db, episode.Identity.TargetID)
}

func TestIdentityMismatchSupersedesWithoutAttemptOrInjection(t *testing.T) {
	db := openRecoveryTestDB(t)
	ctx := context.Background()
	episode := createSafetyEpisode(t, db, "ep-identity-mismatch", nil)
	changed := episode.Identity
	changed.StableTerminalID = "other-terminal"
	detector := &fakeSafetyDetector{
		snapshot: TargetSnapshot{Identity: changed, Evidence: episode.Evidence, Status: TargetStatusParked, Parked: true},
		status:   TargetStatusSnapshot{Identity: episode.Identity, Status: TargetStatusWorking},
	}
	injector := &fakeSafetyInjector{}

	result, err := RunLeasedAttempt(ctx, db, safetyAttemptSpec("ep-identity-mismatch", clock.NewFake(testNow), detector, injector, NewInjectionSemaphore()))
	if !errors.Is(err, ErrJITRevalidation) {
		t.Fatalf("RunLeasedAttempt error = %v, want ErrJITRevalidation", err)
	}
	if !result.Superseded || result.Injected {
		t.Fatalf("result = %+v, want superseded without injection", result)
	}
	assertEpisodeStateAttemptsOutcome(t, db, "ep-identity-mismatch", state.EpisodeStateSuperseded, 0, "")
	if injector.calls != 0 {
		t.Fatalf("inject calls = %d, want 0", injector.calls)
	}
	assertLeaseReleased(t, db, episode.Identity.TargetID)
}

func TestJITRevalidationRejectsEvidenceChangeAndUnknownState(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(TargetSnapshot) TargetSnapshot
	}{
		{name: "evidence changed", mutate: func(snapshot TargetSnapshot) TargetSnapshot {
			snapshot.Evidence.Classification = "new prompt"
			return snapshot
		}},
		{name: "unknown state", mutate: func(snapshot TargetSnapshot) TargetSnapshot {
			snapshot.Status = TargetStatusUnknown
			snapshot.Parked = false
			return snapshot
		}},
		{name: "permission prompt", mutate: func(snapshot TargetSnapshot) TargetSnapshot {
			snapshot.Status = TargetStatusPermissionPrompt
			snapshot.Parked = false
			return snapshot
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := openRecoveryTestDB(t)
			ctx := context.Background()
			episodeID := "ep-" + tc.name
			episode := createSafetyEpisode(t, db, episodeID, nil)
			snapshot := tc.mutate(TargetSnapshot{Identity: episode.Identity, Evidence: episode.Evidence, Status: TargetStatusParked, Parked: true})
			detector := &fakeSafetyDetector{snapshot: snapshot, status: TargetStatusSnapshot{Identity: episode.Identity, Status: TargetStatusWorking}}
			injector := &fakeSafetyInjector{}

			_, err := RunLeasedAttempt(ctx, db, safetyAttemptSpec(episodeID, clock.NewFake(testNow), detector, injector, NewInjectionSemaphore()))
			if !errors.Is(err, ErrJITRevalidation) {
				t.Fatalf("RunLeasedAttempt error = %v, want ErrJITRevalidation", err)
			}
			assertEpisodeStateAttemptsOutcome(t, db, episodeID, state.EpisodeStateSuperseded, 0, "")
			if injector.calls != 0 {
				t.Fatalf("inject calls = %d, want 0", injector.calls)
			}
		})
	}
}

func TestConfirmationWithinWindowRequiresSameTargetWorking(t *testing.T) {
	db := openRecoveryTestDB(t)
	ctx := context.Background()
	episode := createSafetyEpisode(t, db, "ep-confirmed", nil)
	clk := clock.NewFake(testNow)
	detector := &fakeSafetyDetector{
		snapshot: TargetSnapshot{Identity: episode.Identity, Evidence: episode.Evidence, Status: TargetStatusParked, Parked: true},
		status:   TargetStatusSnapshot{Identity: episode.Identity, Status: TargetStatusWorking},
	}

	result, err := RunLeasedAttempt(ctx, db, safetyAttemptSpec("ep-confirmed", clk, detector, &fakeSafetyInjector{}, NewInjectionSemaphore()))
	if err != nil {
		t.Fatalf("RunLeasedAttempt: %v", err)
	}
	if !result.Confirmed {
		t.Fatalf("result = %+v, want confirmed", result)
	}
	assertEpisodeStateAttemptsOutcome(t, db, "ep-confirmed", state.EpisodeStateConfirmed, 1, "injected")
	assertConfirmationDeadline(t, db, "ep-confirmed", testNow.Add(config.Defaults().RetryPolicy.ConfirmationWindow))
}

func TestConfirmationTimeoutReturnsDueAndMarksFailedOutcome(t *testing.T) {
	db := openRecoveryTestDB(t)
	ctx := context.Background()
	episode := createSafetyEpisode(t, db, "ep-confirm-timeout", nil)
	clk := clock.NewFake(testNow)
	detector := &fakeSafetyDetector{
		snapshot: TargetSnapshot{Identity: episode.Identity, Evidence: episode.Evidence, Status: TargetStatusParked, Parked: true},
		status:   TargetStatusSnapshot{Identity: episode.Identity, Status: TargetStatusParked},
		onStatus: func() { clk.Advance(config.Defaults().RetryPolicy.ConfirmationWindow + time.Nanosecond) },
	}

	result, err := RunLeasedAttempt(ctx, db, safetyAttemptSpec("ep-confirm-timeout", clk, detector, &fakeSafetyInjector{}, NewInjectionSemaphore()))
	if err != nil {
		t.Fatalf("RunLeasedAttempt: %v", err)
	}
	if !result.Injected || result.Confirmed {
		t.Fatalf("result = %+v, want injected but not confirmed", result)
	}
	assertEpisodeStateAttemptsOutcome(t, db, "ep-confirm-timeout", state.EpisodeStateDue, 1, "confirmation_timeout")
}

func TestConfirmationSameTargetMismatchReturnsDue(t *testing.T) {
	db := openRecoveryTestDB(t)
	ctx := context.Background()
	episode := createSafetyEpisode(t, db, "ep-confirm-mismatch", nil)
	other := episode.Identity
	other.TargetID = "other-target"
	detector := &fakeSafetyDetector{
		snapshot: TargetSnapshot{Identity: episode.Identity, Evidence: episode.Evidence, Status: TargetStatusParked, Parked: true},
		status:   TargetStatusSnapshot{Identity: other, Status: TargetStatusWorking},
	}

	_, err := RunLeasedAttempt(ctx, db, safetyAttemptSpec("ep-confirm-mismatch", clock.NewFake(testNow), detector, &fakeSafetyInjector{}, NewInjectionSemaphore()))
	if !errors.Is(err, ErrConfirmationMismatch) {
		t.Fatalf("RunLeasedAttempt error = %v, want ErrConfirmationMismatch", err)
	}
	assertEpisodeStateAttemptsOutcome(t, db, "ep-confirm-mismatch", state.EpisodeStateDue, 1, "injected")
}

func TestAttemptAccountingIncrementsOnlyAfterInjectionBegins(t *testing.T) {
	db := openRecoveryTestDB(t)
	ctx := context.Background()
	episode := createSafetyEpisode(t, db, "ep-attempt-accounting", nil)
	detector := &fakeSafetyDetector{
		snapshot: TargetSnapshot{Identity: episode.Identity, Evidence: episode.Evidence, Status: TargetStatusParked, Parked: true},
		status:   TargetStatusSnapshot{Identity: episode.Identity, Status: TargetStatusWorking},
	}
	injector := &fakeSafetyInjector{err: errors.New("transport refused")}

	_, err := RunLeasedAttempt(ctx, db, safetyAttemptSpec("ep-attempt-accounting", clock.NewFake(testNow), detector, injector, NewInjectionSemaphore()))
	if err == nil {
		t.Fatal("RunLeasedAttempt error = nil, want injection error")
	}
	assertEpisodeStateAttemptsOutcome(t, db, "ep-attempt-accounting", state.EpisodeStateDue, 1, "injection_error")
	if injector.calls != 1 {
		t.Fatalf("inject calls = %d, want 1", injector.calls)
	}
}

func TestConcurrencySerializesInjectionGlobally(t *testing.T) {
	sem := NewInjectionSemaphore()
	ctx := context.Background()
	firstRelease, err := sem.Acquire(ctx)
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	if _, ok := sem.TryAcquire(ctx); ok {
		t.Fatal("second TryAcquire ok = true, want false while first injection in flight")
	}
	firstRelease()
	secondRelease, ok := sem.TryAcquire(ctx)
	if !ok {
		t.Fatal("TryAcquire after release ok = false, want true")
	}
	secondRelease()
}

func TestConcurrencyPerTargetLeaseStillAllowsDistinctTargetLease(t *testing.T) {
	db := openRecoveryTestDB(t)
	ctx := context.Background()
	episodeA := createSafetyEpisode(t, db, "ep-lease-a", nil)
	episodeB := createSafetyEpisode(t, db, "ep-lease-b", nil)
	acquired, err := state.AcquireLease(ctx, db, state.LeaseSpec{TargetID: episodeA.Identity.TargetID, SessionID: episodeA.Identity.SessionID, StableTerminalID: episodeA.Identity.StableTerminalID, PaneID: episodeA.Identity.PaneID, HolderID: "holder-a", RunnerKind: state.RunnerKindHookWorker}, testNow, time.Minute)
	if err != nil || !acquired {
		t.Fatalf("acquire target A lease acquired=%v err=%v", acquired, err)
	}
	acquired, err = state.AcquireLease(ctx, db, state.LeaseSpec{TargetID: episodeB.Identity.TargetID, SessionID: episodeB.Identity.SessionID, StableTerminalID: episodeB.Identity.StableTerminalID, PaneID: episodeB.Identity.PaneID, HolderID: "holder-b", RunnerKind: state.RunnerKindHookWorker}, testNow, time.Minute)
	if err != nil || !acquired {
		t.Fatalf("acquire target B lease acquired=%v err=%v", acquired, err)
	}
	acquired, err = state.AcquireLease(ctx, db, state.LeaseSpec{TargetID: episodeA.Identity.TargetID, SessionID: episodeA.Identity.SessionID, StableTerminalID: episodeA.Identity.StableTerminalID, PaneID: episodeA.Identity.PaneID, HolderID: "holder-c", RunnerKind: state.RunnerKindHookWorker}, testNow, time.Minute)
	if err != nil {
		t.Fatalf("contending target A lease: %v", err)
	}
	if acquired {
		t.Fatal("contending target A lease acquired = true, want false")
	}
}

func TestConcurrencyLeasedAttemptFailsClosedWhenLeaseUnavailable(t *testing.T) {
	db := openRecoveryTestDB(t)
	ctx := context.Background()
	episode := createSafetyEpisode(t, db, "ep-lease-held", nil)
	acquired, err := state.AcquireLease(ctx, db, state.LeaseSpec{TargetID: episode.Identity.TargetID, SessionID: episode.Identity.SessionID, StableTerminalID: episode.Identity.StableTerminalID, PaneID: episode.Identity.PaneID, HolderID: "other-holder", RunnerKind: state.RunnerKindHookWorker}, testNow, time.Minute)
	if err != nil || !acquired {
		t.Fatalf("pre-acquire lease acquired=%v err=%v", acquired, err)
	}
	detector := &fakeSafetyDetector{snapshot: TargetSnapshot{Identity: episode.Identity, Evidence: episode.Evidence, Status: TargetStatusParked, Parked: true}, status: TargetStatusSnapshot{Identity: episode.Identity, Status: TargetStatusWorking}}
	injector := &fakeSafetyInjector{}

	_, err = RunLeasedAttempt(ctx, db, safetyAttemptSpec("ep-lease-held", clock.NewFake(testNow), detector, injector, NewInjectionSemaphore()))
	if !errors.Is(err, ErrLeaseUnavailable) {
		t.Fatalf("RunLeasedAttempt error = %v, want ErrLeaseUnavailable", err)
	}
	assertEpisodeStateAttemptsOutcome(t, db, "ep-lease-held", state.EpisodeStateDue, 0, "")
	if injector.calls != 0 {
		t.Fatalf("inject calls = %d, want 0", injector.calls)
	}
}

type fakeSafetyDetector struct {
	mu       sync.Mutex
	snapshot TargetSnapshot
	status   TargetStatusSnapshot
	err      error
	onStatus func()
}

func (f *fakeSafetyDetector) Snapshot(context.Context, TargetIdentity) (TargetSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return TargetSnapshot{}, f.err
	}
	return f.snapshot, nil
}

func (f *fakeSafetyDetector) Status(context.Context, TargetIdentity) (TargetStatusSnapshot, error) {
	f.mu.Lock()
	onStatus := f.onStatus
	status := f.status
	err := f.err
	f.mu.Unlock()
	if onStatus != nil {
		onStatus()
	}
	if err != nil {
		return TargetStatusSnapshot{}, err
	}
	return status, nil
}

type fakeSafetyInjector struct {
	mu    sync.Mutex
	calls int
	err   error
}

func (f *fakeSafetyInjector) Inject(context.Context, TargetIdentity) error {
	f.mu.Lock()
	f.calls++
	err := f.err
	f.mu.Unlock()
	return err
}

func safetyAttemptSpec(episodeID string, clk clock.Clock, detector Detector, injector Injector, semaphore *InjectionSemaphore) AttemptSpec {
	return AttemptSpec{
		EpisodeID:  episodeID,
		HolderID:   "holder-" + episodeID,
		RunnerKind: state.RunnerKindHookWorker,
		LeaseTTL:   time.Minute,
		Config:     config.Defaults(),
		Clock:      clk,
		Detector:   detector,
		Injector:   injector,
		Semaphore:  semaphore,
	}
}

func createSafetyEpisode(t *testing.T, db *sql.DB, episodeID string, dueAt *time.Time) episodeSafetySnapshot {
	t.Helper()
	spec := testEpisodeSpec(episodeID, state.FailureKindRateLimit, dueAt)
	if err := state.CreateEpisode(context.Background(), db, spec, testNow); err != nil {
		t.Fatalf("create episode %s: %v", episodeID, err)
	}
	return episodeSafetySnapshot{
		Identity: TargetIdentity{TargetID: spec.TargetID, SessionID: spec.SessionID, StableTerminalID: spec.StableTerminalID, PaneID: spec.PaneID},
		Evidence: RecoveryEvidence{Adapter: spec.Adapter, Agent: spec.Agent, FailureKind: spec.FailureKind, Classification: spec.Classification},
	}
}

func assertEpisodeStateAttemptsOutcome(t *testing.T, db *sql.DB, episodeID, wantState string, wantAttempts int, wantOutcome string) {
	t.Helper()
	var gotState string
	var gotAttempts int
	var gotOutcome sql.NullString
	if err := db.QueryRow(`SELECT state, attempts, last_outcome FROM failure_episode WHERE id = ?`, episodeID).Scan(&gotState, &gotAttempts, &gotOutcome); err != nil {
		t.Fatalf("read episode %s: %v", episodeID, err)
	}
	if gotState != wantState {
		t.Fatalf("state = %q, want %q", gotState, wantState)
	}
	if gotAttempts != wantAttempts {
		t.Fatalf("attempts = %d, want %d", gotAttempts, wantAttempts)
	}
	if wantOutcome == "" {
		if gotOutcome.Valid {
			t.Fatalf("last_outcome = %q, want NULL", gotOutcome.String)
		}
		return
	}
	if !gotOutcome.Valid || gotOutcome.String != wantOutcome {
		t.Fatalf("last_outcome = %v/%q, want %q", gotOutcome.Valid, gotOutcome.String, wantOutcome)
	}
}

func assertLeaseReleased(t *testing.T, db *sql.DB, targetID string) {
	t.Helper()
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM recovery_lease WHERE target_id = ?`, targetID).Scan(&count); err != nil {
		t.Fatalf("count leases: %v", err)
	}
	if count != 0 {
		t.Fatalf("lease rows for %s = %d, want 0", targetID, count)
	}
}

func assertConfirmationDeadline(t *testing.T, db *sql.DB, episodeID string, want time.Time) {
	t.Helper()
	var text string
	if err := db.QueryRow(`SELECT confirmation_deadline_at FROM failure_episode WHERE id = ?`, episodeID).Scan(&text); err != nil {
		t.Fatalf("read confirmation_deadline_at: %v", err)
	}
	got, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		t.Fatalf("parse confirmation_deadline_at %q: %v", text, err)
	}
	if !got.Equal(want) {
		t.Fatalf("confirmation_deadline_at = %s, want %s", got, want)
	}
}
