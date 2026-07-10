package observability

import (
	"context"
	"io"
	"log/slog"
	"strings"
)

const RedactedValue = "redacted"

type Format string

const (
	FormatJSON Format = "json"
	FormatText Format = "text"
)

type Correlation struct {
	RunID       string
	OperationID string
	EpisodeID   string
	TargetID    string
	PaneID      string
	RunnerKind  string
	Agent       string
	FailureKind string
	State       string
	Attempt     int
	Outcome     string
}

func NewLogger(w io.Writer, format Format, level slog.Leveler) *slog.Logger {
	if level == nil {
		level = slog.LevelInfo
	}
	h := slog.Handler(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level}))
	if format == FormatText {
		h = slog.NewTextHandler(w, &slog.HandlerOptions{Level: level})
	}
	return slog.New(redactingHandler{next: h})
}

func Attrs(c Correlation) []slog.Attr {
	attrs := make([]slog.Attr, 0, 11)
	if c.RunID != "" {
		attrs = append(attrs, slog.String("run_id", c.RunID))
	}
	if c.OperationID != "" {
		attrs = append(attrs, slog.String("operation_id", c.OperationID))
	}
	if c.EpisodeID != "" {
		attrs = append(attrs, slog.String("episode_id", c.EpisodeID))
	}
	if c.TargetID != "" {
		attrs = append(attrs, slog.String("target_id", c.TargetID))
	}
	if c.PaneID != "" {
		attrs = append(attrs, slog.String("pane_id", c.PaneID))
	}
	if c.RunnerKind != "" {
		attrs = append(attrs, slog.String("runner_kind", c.RunnerKind))
	}
	if c.Agent != "" {
		attrs = append(attrs, slog.String("agent", c.Agent))
	}
	if c.FailureKind != "" {
		attrs = append(attrs, slog.String("failure_kind", c.FailureKind))
	}
	if c.State != "" {
		attrs = append(attrs, slog.String("state", c.State))
	}
	if c.Attempt > 0 {
		attrs = append(attrs, slog.Int("attempt", c.Attempt))
	}
	if c.Outcome != "" {
		attrs = append(attrs, slog.String("outcome", c.Outcome))
	}
	return attrs
}

func LogTransition(ctx context.Context, logger *slog.Logger, message string, c Correlation) {
	logAttrs(ctx, logger, slog.LevelInfo, message, Attrs(c))
}

func LogUserAction(ctx context.Context, logger *slog.Logger, message string, c Correlation) {
	logAttrs(ctx, logger, slog.LevelInfo, message, Attrs(c))
}

func LogContention(ctx context.Context, logger *slog.Logger, message string, c Correlation) {
	logAttrs(ctx, logger, slog.LevelWarn, message, Attrs(c))
}

func LogObserveOnly(ctx context.Context, logger *slog.Logger, message string, c Correlation) {
	logAttrs(ctx, logger, slog.LevelWarn, message, Attrs(c))
}

func LogUnconfirmedAttempt(ctx context.Context, logger *slog.Logger, message string, c Correlation) {
	logAttrs(ctx, logger, slog.LevelWarn, message, Attrs(c))
}

func LogCaptureRedactionWarning(ctx context.Context, logger *slog.Logger, message string, c Correlation) {
	logAttrs(ctx, logger, slog.LevelWarn, message, Attrs(c))
}

func LogRecoverableTransportFailure(ctx context.Context, logger *slog.Logger, message string, c Correlation) {
	logAttrs(ctx, logger, slog.LevelWarn, message, Attrs(c))
}

func LogMigrationOrCorruption(ctx context.Context, logger *slog.Logger, message string, c Correlation) {
	logAttrs(ctx, logger, slog.LevelError, message, Attrs(c))
}

func LogRepeatedConnectionFailure(ctx context.Context, logger *slog.Logger, message string, c Correlation) {
	logAttrs(ctx, logger, slog.LevelError, message, Attrs(c))
}

func LogServiceSetupFailure(ctx context.Context, logger *slog.Logger, message string, c Correlation) {
	logAttrs(ctx, logger, slog.LevelError, message, Attrs(c))
}

func logAttrs(ctx context.Context, logger *slog.Logger, level slog.Level, message string, attrs []slog.Attr) {
	if logger == nil || !logger.Enabled(ctx, level) {
		return
	}
	logger.LogAttrs(ctx, level, message, attrs...)
}

type redactingHandler struct {
	next slog.Handler
}

func (h redactingHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h redactingHandler) Handle(ctx context.Context, r slog.Record) error {
	out := slog.NewRecord(r.Time, r.Level, r.Message, r.PC)
	r.Attrs(func(a slog.Attr) bool {
		if sanitized, ok := sanitizeAttr(a); ok {
			out.AddAttrs(sanitized)
		}
		return true
	})
	return h.next.Handle(ctx, out)
}

func (h redactingHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	sanitized := make([]slog.Attr, 0, len(attrs))
	for _, attr := range attrs {
		if a, ok := sanitizeAttr(attr); ok {
			sanitized = append(sanitized, a)
		}
	}
	return redactingHandler{next: h.next.WithAttrs(sanitized)}
}

func (h redactingHandler) WithGroup(name string) slog.Handler {
	return redactingHandler{next: h.next.WithGroup(name)}
}

func sanitizeAttr(a slog.Attr) (slog.Attr, bool) {
	a.Value = a.Value.Resolve()
	if a.Value.Kind() == slog.KindGroup {
		group := a.Value.Group()
		kept := make([]slog.Attr, 0, len(group))
		for _, child := range group {
			if sanitized, ok := sanitizeAttr(child); ok {
				kept = append(kept, sanitized)
			}
		}
		if len(kept) == 0 {
			return slog.Attr{}, false
		}
		return slog.Group(a.Key, attrsToAny(kept)...), true
	}
	key := strings.ToLower(a.Key)
	if forbiddenField(key) {
		return slog.Attr{}, false
	}
	if sensitiveField(key) {
		return slog.String(a.Key, RedactedValue), true
	}
	return a, true
}

func attrsToAny(attrs []slog.Attr) []any {
	out := make([]any, len(attrs))
	for i := range attrs {
		out[i] = attrs[i]
	}
	return out
}

func sensitiveField(key string) bool {
	for _, needle := range []string{"token", "password", "secret", "api_key", "credential", "auth", "cookie", "key_material"} {
		if key == needle || strings.Contains(key, needle) {
			return true
		}
	}
	return false
}

func forbiddenField(key string) bool {
	for _, needle := range []string{"screen", "prompt", "free_text", "capture", "environment", "env_value", "env"} {
		if key == needle || strings.Contains(key, needle) {
			return true
		}
	}
	return false
}
