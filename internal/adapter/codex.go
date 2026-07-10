package adapter

import "regexp"

const codexName = "codex"

var codexRateLimitPattern = regexp.MustCompile(`(?i)^(?:Codex(?: CLI)?\s+)?(?:rate limit reached|request rate limited|too many requests)(?:[.;:]?\s*(?:(?:please\s+)?(?:try again|retry|resets?|available)\s+(?:again\s+)?(?:in\s+\d+\s*(?:seconds?|secs?|s|minutes?|mins?|m|hours?|hrs?|h)|at\s+\d{1,2}(?::\d{2})?\s*(?:am|pm)?)))?\.?$`)
var codexTransientPattern = regexp.MustCompile(`(?i)^(?:Codex(?: CLI)?\s+)?(?:provider error|network error|connection error|OpenAI API error):\s*(?:upstream connect error|connection (?:timed out|reset by peer)|(?:request )?timeout|HTTP\s+5\d\d|5\d\d\b.*|temporarily unavailable|service unavailable|bad gateway|gateway timeout)(?:[.;:]?\s*(?:try again|retry).*)?$`)

// Codex returns the adapter for Codex CLI terminal evidence.
func Codex() Adapter { return codexAdapter{} }

type codexAdapter struct{}

func (a codexAdapter) Name() string { return codexName }

func (a codexAdapter) Classify(bottomRegion string) (Classification, bool) {
	line := FinalLine(bottomRegion)
	if line == "" {
		return Classification{}, false
	}
	if codexRateLimitPattern.MatchString(line) {
		reset, _ := ParseResetText(line)
		return Classification{Matched: true, Kind: FailureKindRateLimit, Reset: reset}, true
	}
	if codexTransientPattern.MatchString(line) {
		return Classification{Matched: true, Kind: FailureKindTransient}, true
	}
	return Classification{}, false
}

func (a codexAdapter) IsParked(bottomRegion string) bool {
	_, ok := a.Classify(bottomRegion)
	return ok
}

func (a codexAdapter) ParseReset(bottomRegion string) (Reset, bool) {
	line := FinalLine(bottomRegion)
	if !codexRateLimitPattern.MatchString(line) {
		return Reset{}, false
	}
	return ParseResetText(line)
}
