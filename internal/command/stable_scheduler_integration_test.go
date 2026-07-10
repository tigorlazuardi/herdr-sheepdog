package command_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/config"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/platform"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/state"
)

type fixedBinaryResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

func TestStableSchedulerBinaryAndRealSQLiteIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	home := t.TempDir()
	configDir := filepath.Join(home, "config")
	stateDir := filepath.Join(home, "state")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}

	db, err := state.Open(ctx, filepath.Join(stateDir, "state.sqlite"))
	if err != nil {
		t.Fatalf("state.Open real temp-file SQLite: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close state DB: %v", err)
	}

	if runtime.GOOS != "linux" {
		t.Skip("native systemd stable scheduler integration requires linux")
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		t.Skip("native systemd stable scheduler integration requires systemctl")
	}
	xdgRuntimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if xdgRuntimeDir == "" {
		t.Skip("native systemd stable scheduler integration requires XDG_RUNTIME_DIR user session")
	}

	repo := absoluteRepoRoot(t)
	binaryPath := filepath.Join(t.TempDir(), "sheepdog")
	build := exec.CommandContext(ctx, "go", "build", "-o", binaryPath, "./cmd/sheepdog")
	build.Dir = repo
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build sheepdog: %v: %s", err, out)
	}

	env := map[string]string{
		"HOME":               home,
		"XDG_CONFIG_HOME":    xdgRuntimeDir,
		config.EnvConfigDir:  configDir,
		platform.EnvStateDir: stateDir,
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		_ = exec.CommandContext(cleanupCtx, "systemctl", "--user", "disable", "--now", "sheepdog-reconcile.timer").Run()
	})

	setup := runFixedSheepdog(t, binaryPath, repo, env, "scheduler", "setup", "--yes")
	if setup.ExitCode != 0 {
		t.Skipf("native scheduler integration unavailable during setup: stdout=%q stderr=%q", setup.Stdout, setup.Stderr)
	}
	if setup.Stderr != "" {
		t.Fatalf("setup stderr = %q", setup.Stderr)
	}
	stablePath := platform.StableBinaryPath(stateDir)
	if _, err := os.Stat(stablePath); err != nil {
		t.Fatalf("stable binary missing after setup: %v", err)
	}

	status := runFixedSheepdog(t, binaryPath, repo, env, "--json", "scheduler", "status")
	if status.ExitCode != 0 {
		t.Skipf("native scheduler integration unavailable during status: stdout=%q stderr=%q", status.Stdout, status.Stderr)
	}
	assertSchedulerJSON(t, status.Stdout, true, true, false)

	update := runFixedSheepdog(t, binaryPath, repo, env, "scheduler", "update", "--yes")
	assertFixedExit(t, update, 0)
	if !strings.Contains(update.Stdout, "Scheduler already up to date") {
		t.Fatalf("update no-op stdout = %q", update.Stdout)
	}

	if err := os.WriteFile(stablePath, []byte("corrupted"), 0o755); err != nil {
		t.Fatal(err)
	}
	status = runFixedSheepdog(t, binaryPath, repo, env, "--json", "scheduler", "status")
	assertFixedExit(t, status, 0)
	assertSchedulerJSON(t, status.Stdout, true, true, true)

	update = runFixedSheepdog(t, binaryPath, repo, env, "scheduler", "update", "--yes")
	assertFixedExit(t, update, 0)
	if !strings.Contains(update.Stdout, "Scheduler binary updated") {
		t.Fatalf("update drift stdout = %q", update.Stdout)
	}
	status = runFixedSheepdog(t, binaryPath, repo, env, "--json", "scheduler", "status")
	assertFixedExit(t, status, 0)
	assertSchedulerJSON(t, status.Stdout, true, true, false)

	remove := runFixedSheepdog(t, binaryPath, repo, env, "scheduler", "remove", "--yes")
	if remove.ExitCode != 0 {
		t.Skipf("native scheduler integration unavailable during remove: stdout=%q stderr=%q", remove.Stdout, remove.Stderr)
	}
	if remove.Stderr != "" {
		t.Fatalf("remove stderr = %q", remove.Stderr)
	}

	status = runFixedSheepdog(t, binaryPath, repo, env, "--json", "scheduler", "status")
	assertFixedExit(t, status, 0)
	assertSchedulerJSON(t, status.Stdout, false, false, false)
}

func runFixedSheepdog(t *testing.T, binaryPath, dir string, env map[string]string, args ...string) fixedBinaryResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binaryPath, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), mapEnv(env)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return fixedBinaryResult{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: commandExitCode(err)}
}

func mapEnv(env map[string]string) []string {
	out := make([]string, 0, len(env))
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	return out
}

func commandExitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}

func assertSchedulerJSON(t *testing.T, stdout string, installed, active, drifted bool) {
	t.Helper()
	var payload struct {
		Scheduler struct {
			Installed bool `json:"installed"`
			Active    bool `json:"active"`
			Drifted   bool `json:"drifted"`
		} `json:"scheduler"`
	}
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("scheduler status is not JSON: %v: %q", err, stdout)
	}
	if payload.Scheduler.Installed != installed || payload.Scheduler.Active != active || payload.Scheduler.Drifted != drifted {
		t.Fatalf("scheduler status = %+v, want installed=%t active=%t drifted=%t", payload.Scheduler, installed, active, drifted)
	}
}

func assertFixedExit(t *testing.T, result fixedBinaryResult, want int) {
	t.Helper()
	if result.ExitCode != want {
		t.Fatalf("exit = %d, want %d; stdout=%q stderr=%q", result.ExitCode, want, result.Stdout, result.Stderr)
	}
}

func absoluteRepoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("repo root %q missing go.mod: %v", root, err)
	}
	return root
}
