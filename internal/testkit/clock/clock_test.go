package clock

import (
	"testing"
	"time"
)

func TestFakeClockAdvancesDeterministically(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	fake := NewFake(start)

	if got := fake.Now(); !got.Equal(start) {
		t.Fatalf("Now = %v, want %v", got, start)
	}
	if got := fake.Advance(90 * time.Second); !got.Equal(start.Add(90 * time.Second)) {
		t.Fatalf("Advance returned %v, want %v", got, start.Add(90*time.Second))
	}
	if got := fake.Now(); !got.Equal(start.Add(90 * time.Second)) {
		t.Fatalf("Now after advance = %v, want %v", got, start.Add(90*time.Second))
	}
}

func TestRealClockMovesForwardIndependently(t *testing.T) {
	t.Parallel()

	realClock := Real{}
	fake := NewFake(time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC))

	first := realClock.Now()
	time.Sleep(10 * time.Millisecond)
	second := realClock.Now()
	if !second.After(first) {
		t.Fatalf("real clock second = %v, want after %v", second, first)
	}
	if got := fake.Now(); !got.Equal(time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("fake clock drifted to %v", got)
	}
}

func TestFakeClockCanMoveBackwardExplicitly(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	fake := NewFake(start)
	fake.Advance(5 * time.Minute)
	fake.Set(start)

	if got := fake.Now(); !got.Equal(start) {
		t.Fatalf("Now = %v, want reset time %v", got, start)
	}
}
