// Package adapter classifies bottom-region terminal evidence for supported agents.
package adapter

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// FailureKind identifies an allowlisted resumable failure category.
type FailureKind string

const (
	// FailureKindRateLimit is a recognized provider rate-limit banner.
	FailureKindRateLimit FailureKind = "rate_limit"

	// FailureKindTransient is a recognized transient provider or network failure.
	FailureKindTransient FailureKind = "transient"
)

// Reset describes reset timing parsed from a recognized rate-limit banner.
type Reset struct {
	// After is set when the banner states a relative wait, such as "try again in 42 seconds".
	After time.Duration
	// Clock is set when the banner states a local clock time, such as "resets at 3pm".
	Clock ClockTime
	// ClockSet reports whether Clock was parsed. Midnight is a valid clock time.
	ClockSet bool
}

// ClockTime is a parsed local clock time without a date or location.
type ClockTime struct {
	Hour   int
	Minute int
}

// Classification is the result of adapter classification against bottom-region evidence.
type Classification struct {
	Matched bool
	Kind    FailureKind
	Reset   Reset
}

// HasReset reports whether the classification includes a parsed reset time or duration.
func (c Classification) HasReset() bool {
	return c.Reset.After > 0 || c.Reset.ClockSet
}

// Adapter classifies bottom-region evidence for one supported agent.
type Adapter interface {
	Name() string
	Classify(bottomRegion string) (Classification, bool)
	IsParked(bottomRegion string) bool
	ParseReset(bottomRegion string) (Reset, bool)
}

// Lookup returns the tested adapter for a supported agent name.
// It is the single allowlist used by callers that must distinguish Supported
// Agents from Observe-Only agents before taking adapter-owned actions.
func Lookup(name string) (Adapter, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case claudeName:
		return Claude(), true
	case codexName:
		return Codex(), true
	default:
		return nil, false
	}
}

// FinalLine returns the last non-empty line in bottomRegion after trimming terminal whitespace.
func FinalLine(bottomRegion string) string {
	trimmed := strings.TrimSpace(bottomRegion)
	if trimmed == "" {
		return ""
	}
	lines := strings.Split(trimmed, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line != "" {
			return line
		}
	}
	return ""
}

var durationResetPattern = regexp.MustCompile(`(?i)\b(?:try again|retry|resets?|available)\s+(?:again\s+)?in\s+(\d+)\s*(seconds?|secs?|s|minutes?|mins?|m|hours?|hrs?|h)\b`)
var clockResetPattern = regexp.MustCompile(`(?i)\b(?:try again|retry|resets?|available)\s+(?:again\s+)?at\s+(\d{1,2})(?::(\d{2}))?\s*(am|pm)?\b`)

// ParseResetText parses supported reset timing phrases from a banner line.
func ParseResetText(text string) (Reset, bool) {
	if match := durationResetPattern.FindStringSubmatch(text); match != nil {
		value, err := strconv.Atoi(match[1])
		if err != nil || value <= 0 {
			return Reset{}, false
		}
		unit := strings.ToLower(match[2])
		var d time.Duration
		switch unit {
		case "s", "sec", "secs", "second", "seconds":
			d = time.Duration(value) * time.Second
		case "m", "min", "mins", "minute", "minutes":
			d = time.Duration(value) * time.Minute
		case "h", "hr", "hrs", "hour", "hours":
			d = time.Duration(value) * time.Hour
		}
		if d > 0 {
			return Reset{After: d}, true
		}
	}

	if match := clockResetPattern.FindStringSubmatch(text); match != nil {
		hour, err := strconv.Atoi(match[1])
		if err != nil {
			return Reset{}, false
		}
		minute := 0
		if match[2] != "" {
			minute, err = strconv.Atoi(match[2])
			if err != nil {
				return Reset{}, false
			}
		}
		ampm := strings.ToLower(match[3])
		if ampm != "" {
			if hour < 1 || hour > 12 || minute > 59 {
				return Reset{}, false
			}
			if ampm == "pm" && hour != 12 {
				hour += 12
			}
			if ampm == "am" && hour == 12 {
				hour = 0
			}
		} else if hour > 23 || minute > 59 {
			return Reset{}, false
		}
		return Reset{Clock: ClockTime{Hour: hour, Minute: minute}, ClockSet: true}, true
	}

	return Reset{}, false
}
