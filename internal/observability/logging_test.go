package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
)

func TestLoggerRedactsSensitiveFieldsAndDropsForbiddenContent(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf, FormatJSON, slog.LevelInfo)
	logger.InfoContext(context.Background(), "redaction check",
		slog.String("api_token", "raw-secret-token"),
		slog.String("password", "raw-password"),
		slog.String("screen_text", "terminal screen content"),
		slog.String("prompt", "user prompt content"),
		slog.String("capture_content", "captured content"),
		slog.String("env", "ENV_SECRET=raw-env"),
		slog.String("operation_id", "op-1"),
	)

	line := buf.String()
	for _, forbidden := range []string{"raw-secret-token", "raw-password", "terminal screen content", "user prompt content", "captured content", "raw-env", "screen_text", "prompt", "capture_content"} {
		if strings.Contains(line, forbidden) {
			t.Fatalf("log line contains forbidden value/key %q: %s", forbidden, line)
		}
	}
	if !strings.Contains(line, `"api_token":"redacted"`) || !strings.Contains(line, `"password":"redacted"`) {
		t.Fatalf("log line does not contain stable redaction markers: %s", line)
	}
	if !strings.Contains(line, `"operation_id":"op-1"`) {
		t.Fatalf("log line missing correlation attr: %s", line)
	}
}

func TestCorrelationAttrsAndSeverityHelpers(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf, FormatJSON, slog.LevelInfo)
	LogTransition(context.Background(), logger, "state changed", Correlation{RunID: "run-1", OperationID: "op-1", EpisodeID: "ep-1", TargetID: "target-1", PaneID: "pane-1", RunnerKind: "hook", Agent: "codex", FailureKind: "rate_limit", State: "waiting", Attempt: 2, Outcome: "scheduled"})
	LogRecoverableTransportFailure(context.Background(), logger, "transport failed", Correlation{OperationID: "op-2", RunnerKind: "reconcile", FailureKind: "transport", Outcome: "failed"})

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want 2: %q", len(lines), buf.String())
	}
	var first map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatalf("first line is not JSON: %v", err)
	}
	if first["level"] != "INFO" || first["run_id"] != "run-1" || first["attempt"].(float64) != 2 || first["outcome"] != "scheduled" {
		t.Fatalf("first payload = %#v", first)
	}
	var second map[string]any
	if err := json.Unmarshal([]byte(lines[1]), &second); err != nil {
		t.Fatalf("second line is not JSON: %v", err)
	}
	if second["level"] != "WARN" || second["failure_kind"] != "transport" {
		t.Fatalf("second payload = %#v", second)
	}
}

func TestTextLoggerWritesText(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf, FormatText, slog.LevelInfo)
	LogUserAction(context.Background(), logger, "user action", Correlation{OperationID: "op-text", Outcome: "accepted"})
	out := buf.String()
	if !strings.Contains(out, "level=INFO") || !strings.Contains(out, "operation_id=op-text") {
		t.Fatalf("text log = %q", out)
	}
}
