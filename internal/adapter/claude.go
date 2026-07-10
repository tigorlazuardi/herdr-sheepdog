package adapter

import "regexp"

const claudeName = "claude"

var claudeRateLimitPattern = regexp.MustCompile(`(?i)^(?:Claude(?: Code)?\s+)?(?:rate limit reached|you have reached (?:your )?(?:Claude )?(?:usage )?limit)(?:[.;:]?\s*(?:(?:please\s+)?(?:try again|retry|resets?|available)\s+(?:again\s+)?(?:in\s+\d+\s*(?:seconds?|secs?|s|minutes?|mins?|m|hours?|hrs?|h)|at\s+\d{1,2}(?::\d{2})?\s*(?:am|pm)?)))?\.?$`)
var claudeTransientPattern = regexp.MustCompile(`(?i)^(?:Claude(?: Code)?\s+)?(?:API error|provider error|network error|connection error):\s*(?:upstream connect error|connection (?:timed out|reset by peer)|(?:request )?timeout|HTTP\s+5\d\d|5\d\d\b.*|temporarily unavailable|service unavailable)(?:[.;:]?\s*(?:try again|retry).*)?$`)

// Claude returns the adapter for Claude Code terminal evidence.
func Claude() Adapter { return claudeAdapter{} }

type claudeAdapter struct{}

func (a claudeAdapter) Name() string { return claudeName }

func (a claudeAdapter) Classify(bottomRegion string) (Classification, bool) {
	line := FinalLine(bottomRegion)
	if line == "" {
		return Classification{}, false
	}
	if claudeRateLimitPattern.MatchString(line) {
		reset, _ := ParseResetText(line)
		return Classification{Matched: true, Kind: FailureKindRateLimit, Reset: reset}, true
	}
	if claudeTransientPattern.MatchString(line) {
		return Classification{Matched: true, Kind: FailureKindTransient}, true
	}
	return Classification{}, false
}

func (a claudeAdapter) IsParked(bottomRegion string) bool {
	_, ok := a.Classify(bottomRegion)
	return ok
}

func (a claudeAdapter) ParseReset(bottomRegion string) (Reset, bool) {
	line := FinalLine(bottomRegion)
	if !claudeRateLimitPattern.MatchString(line) {
		return Reset{}, false
	}
	return ParseResetText(line)
}
