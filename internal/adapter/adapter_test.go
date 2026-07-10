package adapter

import (
	"testing"
	"time"
)

func TestClaudeClassifiesPositiveFixtures(t *testing.T) {
	tests := []struct {
		name         string
		bottom       string
		kind         FailureKind
		wantAfter    time.Duration
		wantClock    ClockTime
		wantClockSet bool
	}{
		{
			name:      "rate limit duration",
			bottom:    "╭─ Claude Code ─╮\n│ working... │\nClaude Code rate limit reached. Please try again in 42 seconds.",
			kind:      FailureKindRateLimit,
			wantAfter: 42 * time.Second,
		},
		{
			name:         "rate limit clock",
			bottom:       "Claude rate limit reached; resets at 3pm",
			kind:         FailureKindRateLimit,
			wantClock:    ClockTime{Hour: 15, Minute: 0},
			wantClockSet: true,
		},
		{
			name:   "rate limit without reset",
			bottom: "Claude Code rate limit reached.",
			kind:   FailureKindRateLimit,
		},
		{
			name:   "transient provider failure",
			bottom: "Claude API error: upstream connect error; retry",
			kind:   FailureKindTransient,
		},
	}

	adapter := Claude()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			classification, ok := adapter.Classify(tt.bottom)
			if !ok || !classification.Matched {
				t.Fatalf("Classify matched = %v/%v, want true", ok, classification.Matched)
			}
			if classification.Kind != tt.kind {
				t.Fatalf("Kind = %q, want %q", classification.Kind, tt.kind)
			}
			if classification.Reset.After != tt.wantAfter {
				t.Fatalf("Reset.After = %v, want %v", classification.Reset.After, tt.wantAfter)
			}
			if classification.Reset.Clock != tt.wantClock {
				t.Fatalf("Reset.Clock = %#v, want %#v", classification.Reset.Clock, tt.wantClock)
			}
			if classification.Reset.ClockSet != tt.wantClockSet {
				t.Fatalf("Reset.ClockSet = %v, want %v", classification.Reset.ClockSet, tt.wantClockSet)
			}
			if !adapter.IsParked(tt.bottom) {
				t.Fatal("IsParked = false, want true")
			}
		})
	}
}

func TestCodexClassifiesPositiveFixtures(t *testing.T) {
	tests := []struct {
		name         string
		bottom       string
		kind         FailureKind
		wantAfter    time.Duration
		wantClock    ClockTime
		wantClockSet bool
	}{
		{
			name:      "rate limit duration",
			bottom:    "Codex CLI rate limit reached. Retry in 2 minutes.",
			kind:      FailureKindRateLimit,
			wantAfter: 2 * time.Minute,
		},
		{
			name:         "rate limit clock",
			bottom:       "Codex request rate limited; available at 11:30am",
			kind:         FailureKindRateLimit,
			wantClock:    ClockTime{Hour: 11, Minute: 30},
			wantClockSet: true,
		},
		{
			name:   "rate limit without reset",
			bottom: "Codex too many requests",
			kind:   FailureKindRateLimit,
		},
		{
			name:   "transient network failure",
			bottom: "Codex network error: gateway timeout; retry",
			kind:   FailureKindTransient,
		},
	}

	adapter := Codex()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			classification, ok := adapter.Classify(tt.bottom)
			if !ok || !classification.Matched {
				t.Fatalf("Classify matched = %v/%v, want true", ok, classification.Matched)
			}
			if classification.Kind != tt.kind {
				t.Fatalf("Kind = %q, want %q", classification.Kind, tt.kind)
			}
			if classification.Reset.After != tt.wantAfter {
				t.Fatalf("Reset.After = %v, want %v", classification.Reset.After, tt.wantAfter)
			}
			if classification.Reset.Clock != tt.wantClock {
				t.Fatalf("Reset.Clock = %#v, want %#v", classification.Reset.Clock, tt.wantClock)
			}
			if classification.Reset.ClockSet != tt.wantClockSet {
				t.Fatalf("Reset.ClockSet = %v, want %v", classification.Reset.ClockSet, tt.wantClockSet)
			}
			if !adapter.IsParked(tt.bottom) {
				t.Fatal("IsParked = false, want true")
			}
		})
	}
}

func TestClaudeRejectsNearMissFixtures(t *testing.T) {
	tests := []struct {
		name   string
		bottom string
	}{
		{
			name:   "permission approval prompt",
			bottom: "Claude Code wants permission to edit /tmp/example. Approve? [y/N]",
		},
		{
			name:   "human input request",
			bottom: "Claude needs your input: choose option 1 or 2 to continue",
		},
		{
			name:   "scrollback prose mentions rate limit",
			bottom: "Earlier log: Claude Code rate limit reached. Please try again in 42 seconds.\nNow explain how retry policy should work.",
		},
		{
			name:   "malformed truncated banner",
			bottom: "Claude Code rate limit reached. Please try again in",
		},
		{
			name:   "not parked active output below banner",
			bottom: "Claude Code rate limit reached. Please try again in 42 seconds.\nStreaming token 187: continuing analysis...",
		},
		{
			name:   "generic error prose",
			bottom: "I saw an upstream connect error in yesterday's test output, please summarize it.",
		},
	}

	assertNoMatch(t, Claude(), tests)
}

func TestCodexRejectsNearMissFixtures(t *testing.T) {
	tests := []struct {
		name   string
		bottom string
	}{
		{
			name:   "permission approval prompt",
			bottom: "Codex wants to run: rm -rf build. Allow command? [y/N]",
		},
		{
			name:   "human input request",
			bottom: "Codex needs clarification: which package should I update?",
		},
		{
			name:   "scrollback prose mentions rate limit",
			bottom: "Codex CLI rate limit reached. Retry in 2 minutes.\nUser: write a test proving this text is ignored in scrollback.",
		},
		{
			name:   "malformed truncated banner",
			bottom: "Codex CLI rate limit reached. Retry in",
		},
		{
			name:   "not parked active output below banner",
			bottom: "Codex network error: gateway timeout; retry\n▲ generating patch...",
		},
		{
			name:   "generic error prose",
			bottom: "The documentation mentions 500 errors and rate limit handling in passing.",
		},
	}

	assertNoMatch(t, Codex(), tests)
}

func TestParseResetRejectsNonRateLimitEvidence(t *testing.T) {
	tests := []struct {
		name    string
		adapter Adapter
		bottom  string
	}{
		{name: "claude transient", adapter: Claude(), bottom: "Claude API error: HTTP 503 service unavailable; retry"},
		{name: "codex transient", adapter: Codex(), bottom: "Codex provider error: HTTP 502 bad gateway; retry"},
		{name: "unknown prose", adapter: Claude(), bottom: "retry in 2 minutes after lunch"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reset, ok := tt.adapter.ParseReset(tt.bottom)
			if ok || reset != (Reset{}) {
				t.Fatalf("ParseReset = (%#v, %v), want zero false", reset, ok)
			}
		})
	}
}

func assertNoMatch(t *testing.T, adapter Adapter, tests []struct {
	name   string
	bottom string
}) {
	t.Helper()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			classification, ok := adapter.Classify(tt.bottom)
			if ok || classification.Matched {
				t.Fatalf("Classify = (%#v, %v), want no match", classification, ok)
			}
			if adapter.IsParked(tt.bottom) {
				t.Fatal("IsParked = true, want false")
			}
		})
	}
}
