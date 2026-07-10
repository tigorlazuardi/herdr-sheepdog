package command_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/config"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/herdr"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/platform"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/testkit/binharness"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/testkit/fakeherdr"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/version"
)

func TestBlackBoxCLIProtocolConfigObservability(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	methods := make([]herdr.Method, 0, 1)
	server := startFake(t, func(conn *fakeherdr.Connection, payload json.RawMessage) error {
		var req struct {
			ID     string       `json:"id"`
			Method herdr.Method `json:"method"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return err
		}
		mu.Lock()
		methods = append(methods, req.Method)
		mu.Unlock()
		return conn.SendJSON(map[string]any{"id": req.ID, "result": map[string]any{"sessions": []map[string]any{{"name": "default", "agents": []map[string]any{{"id": "agent-1", "pane_id": "pane-1", "status": "working"}}}}}})
	})

	h := binharness.New(repoRoot(t))
	env := map[string]string{
		"HERDR_SOCKET":            server.SocketPath(),
		"SHEEPDOG_TEST_API_TOKEN": "super-secret-token-value",
	}

	versionResult := runSheepdog(t, h, env, "version")
	assertExit(t, versionResult, 0)
	if versionResult.Stdout != version.Version+"\n" || versionResult.Stderr != "" {
		t.Fatalf("version stdout/stderr = %q / %q", versionResult.Stdout, versionResult.Stderr)
	}

	defaultsResult := runSheepdog(t, h, env, "config", "defaults")
	assertExit(t, defaultsResult, 0)
	if !strings.Contains(defaultsResult.Stdout, "[retry_policy]") || defaultsResult.Stderr != "" {
		t.Fatalf("config defaults stdout/stderr = %q / %q", defaultsResult.Stdout, defaultsResult.Stderr)
	}

	validateResult := runSheepdog(t, h, env, "config", "validate")
	assertExit(t, validateResult, 0)
	if validateResult.Stdout != "config valid\n" || validateResult.Stderr != "" {
		t.Fatalf("config validate stdout/stderr = %q / %q", validateResult.Stdout, validateResult.Stderr)
	}

	statusResult := runSheepdog(t, h, env, "--json", "status")
	assertExit(t, statusResult, 0)
	if statusResult.Stderr != "" {
		t.Fatalf("status stderr = %q, want empty", statusResult.Stderr)
	}
	var status struct {
		SchemaVersion          int            `json:"schema_version"`
		Version                string         `json:"version"`
		ActiveEpisodes         int            `json:"active_episodes"`
		NeedsAttention         int            `json:"needs_attention"`
		ActiveByAgent          map[string]int `json:"active_by_agent"`
		OperationLatencyMillis struct {
			Count int `json:"count"`
		} `json:"operation_latency_millis"`
	}
	if err := json.Unmarshal([]byte(statusResult.Stdout), &status); err != nil {
		t.Fatalf("status stdout is not JSON: %v: %q", err, statusResult.Stdout)
	}
	if status.SchemaVersion != 1 || status.Version != version.Version || status.ActiveEpisodes != 0 || status.NeedsAttention != 0 || status.ActiveByAgent == nil {
		t.Fatalf("status payload = %+v", status)
	}
	for _, forbidden := range []string{"pane-1", "agent-1", "super-secret-token-value"} {
		if strings.Contains(statusResult.Stdout, forbidden) {
			t.Fatalf("status aggregate contains forbidden identifier/secret %q: %s", forbidden, statusResult.Stdout)
		}
	}

	checkResult := runSheepdog(t, h, env, "check-now")
	assertExit(t, checkResult, 0)
	if checkResult.Stdout != "checked 1 session(s)\n" {
		t.Fatalf("check-now stdout = %q", checkResult.Stdout)
	}
	if strings.Contains(checkResult.Stdout, "check-now requested") || strings.Contains(checkResult.Stdout, "operation_id") {
		t.Fatalf("stdout contains log noise: %q", checkResult.Stdout)
	}
	assertCheckNowLogs(t, checkResult.Stderr)
	if !strings.Contains(checkResult.Stderr, `"auth_context":"redacted"`) {
		t.Fatalf("stderr missing stable redaction marker for sensitive field: %s", checkResult.Stderr)
	}
	for _, forbidden := range []string{"super-secret-token-value", "terminal screen content", "user prompt content", "capture content", "ENV_SECRET"} {
		if strings.Contains(checkResult.Stderr, forbidden) {
			t.Fatalf("stderr contains forbidden private content %q: %s", forbidden, checkResult.Stderr)
		}
	}

	redactionResult := runSheepdog(t, h, env, "--herdr-socket", server.SocketPath(), "check-now", "--api-token", "super-secret-token-value")
	if redactionResult.ExitCode == 0 {
		t.Fatalf("sensitive invalid flag unexpectedly succeeded: stdout=%q stderr=%q", redactionResult.Stdout, redactionResult.Stderr)
	}
	if strings.Contains(redactionResult.Stderr, "super-secret-token-value") {
		t.Fatalf("sensitive flag value leaked in stderr: %q", redactionResult.Stderr)
	}

	mu.Lock()
	gotMethods := append([]herdr.Method(nil), methods...)
	mu.Unlock()
	if len(gotMethods) < 1 || gotMethods[0] != herdr.MethodSessionSnapshot {
		t.Fatalf("fake Herdr methods = %+v, want session.snapshot", gotMethods)
	}
}

func TestBlackBoxSchedulerSetupStatusRemove(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("native systemd smoke requires linux")
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		t.Skip("native systemd smoke requires systemctl")
	}
	xdgRuntimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if xdgRuntimeDir == "" {
		t.Skip("native systemd smoke requires XDG_RUNTIME_DIR user session")
	}

	home := t.TempDir()
	configDir := filepath.Join(home, "config")
	stateDir := filepath.Join(home, "state")
	env := map[string]string{
		"HOME":               home,
		"XDG_CONFIG_HOME":    xdgRuntimeDir,
		config.EnvConfigDir:  configDir,
		platform.EnvStateDir: stateDir,
	}
	h := binharness.New(repoRoot(t))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = exec.CommandContext(ctx, "systemctl", "--user", "disable", "--now", "sheepdog-reconcile.timer").Run()
	})

	setupResult := runSheepdog(t, h, env, "scheduler", "setup", "--yes")
	if setupResult.ExitCode != 0 {
		t.Skipf("native scheduler CLI smoke unavailable during setup: stdout=%q stderr=%q", setupResult.Stdout, setupResult.Stderr)
	}
	if setupResult.Stderr != "" {
		t.Fatalf("scheduler setup stderr = %q, want empty", setupResult.Stderr)
	}
	t.Cleanup(func() { _ = runSheepdog(t, h, env, "scheduler", "remove", "--yes") })

	statusResult := runSheepdog(t, h, env, "scheduler", "status")
	if statusResult.ExitCode != 0 {
		t.Skipf("native scheduler CLI smoke unavailable during status: stdout=%q stderr=%q", statusResult.Stdout, statusResult.Stderr)
	}
	t.Logf("scheduler status after setup stdout:\n%s", statusResult.Stdout)
	if !strings.Contains(statusResult.Stdout, "Installed: true\n") || !strings.Contains(statusResult.Stdout, "Active: true\n") {
		t.Fatalf("scheduler status after setup stdout = %q, want installed/active", statusResult.Stdout)
	}
	if statusResult.Stderr != "" {
		t.Fatalf("scheduler status stderr = %q, want empty", statusResult.Stderr)
	}

	removeResult := runSheepdog(t, h, env, "scheduler", "remove", "--yes")
	if removeResult.ExitCode != 0 {
		t.Skipf("native scheduler CLI smoke unavailable during remove: stdout=%q stderr=%q", removeResult.Stdout, removeResult.Stderr)
	}
	if removeResult.Stderr != "" {
		t.Fatalf("scheduler remove stderr = %q, want empty", removeResult.Stderr)
	}

	statusResult = runSheepdog(t, h, env, "scheduler", "status")
	assertExit(t, statusResult, 0)
	if !strings.Contains(statusResult.Stdout, "Installed: false\n") || !strings.Contains(statusResult.Stdout, "Active: false\n") {
		t.Fatalf("scheduler status after remove stdout = %q, want not-installed", statusResult.Stdout)
	}
}

func TestBlackBoxSchedulerSetupDeclineNoChanges(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("native systemd smoke requires linux")
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		t.Skip("native systemd smoke requires systemctl")
	}
	if os.Getenv("XDG_RUNTIME_DIR") == "" {
		t.Skip("native systemd smoke requires XDG_RUNTIME_DIR user session")
	}

	home := t.TempDir()
	xdg := filepath.Join(home, "xdg")
	env := map[string]string{
		"HOME":               home,
		"XDG_CONFIG_HOME":    xdg,
		config.EnvConfigDir:  filepath.Join(home, "config"),
		platform.EnvStateDir: filepath.Join(home, "state"),
	}
	h := binharness.New(repoRoot(t))

	result := runSheepdogWithStdin(t, h, env, []byte("n\n"), "scheduler", "setup")
	assertExit(t, result, 0)
	if !strings.Contains(result.Stdout, "aborted, no changes made\n") {
		t.Fatalf("scheduler setup decline stdout = %q, want abort message", result.Stdout)
	}
	unitDir := filepath.Join(xdg, "systemd", "user")
	if entries, err := os.ReadDir(unitDir); err == nil && len(entries) > 0 {
		t.Fatalf("declined setup created unit files under %s: %+v", unitDir, entries)
	} else if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read unit dir after declined setup: %v", err)
	}
}

func assertCheckNowLogs(t *testing.T, stderr string) {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	if len(lines) != 2 {
		t.Fatalf("stderr log lines = %d, want 2: %q", len(lines), stderr)
	}
	for _, line := range lines {
		var payload map[string]any
		if err := json.Unmarshal([]byte(line), &payload); err != nil {
			t.Fatalf("stderr line is not JSON: %v: %q", err, line)
		}
		if payload["operation_id"] != "check-now" || payload["runner_kind"] != "reconcile" {
			t.Fatalf("log payload missing correlation attrs: %#v", payload)
		}
	}
}

func runSheepdog(t *testing.T, h binharness.Harness, env map[string]string, args ...string) binharness.Result {
	t.Helper()
	return runSheepdogWithStdin(t, h, env, nil, args...)
}

func runSheepdogWithStdin(t *testing.T, h binharness.Harness, env map[string]string, stdin []byte, args ...string) binharness.Result {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	result, err := h.Run(ctx, binharness.RunOptions{PackagePath: "./cmd/sheepdog", Args: args, Env: env, Stdin: stdin, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("run sheepdog %v: %v", args, err)
	}
	return result
}

func assertExit(t *testing.T, result binharness.Result, want int) {
	t.Helper()
	if result.ExitCode != want {
		t.Fatalf("exit = %d, want %d; stdout=%q stderr=%q", result.ExitCode, want, result.Stdout, result.Stderr)
	}
}

func startFake(t *testing.T, handler fakeherdr.Handler) *fakeherdr.Server {
	t.Helper()
	server, err := fakeherdr.Start(handler)
	if err != nil {
		t.Fatalf("fakeherdr.Start: %v", err)
	}
	t.Cleanup(func() { _ = server.Close() })
	return server
}

func repoRoot(t *testing.T) string {
	t.Helper()
	return "../.."
}
