package binharness

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestHarnessRunsSheepdogBinary(t *testing.T) {
	t.Parallel()

	configDir := t.TempDir()
	stateDir := t.TempDir()

	result, err := New(repoRoot(t)).Run(context.Background(), RunOptions{
		PackagePath: "./cmd/sheepdog",
		Env: map[string]string{
			"HERDR_PLUGIN_CONFIG_DIR": configDir,
			"HERDR_PLUGIN_STATE_DIR":  stateDir,
		},
	})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if result.ExitCode != 0 {
		t.Fatalf("ExitCode = %d, want 0 (stderr=%q)", result.ExitCode, result.Stderr)
	}
	if result.Stdout != "dev\n" {
		t.Fatalf("Stdout = %q, want %q", result.Stdout, "dev\n")
	}
	if result.Stderr != "" {
		t.Fatalf("Stderr = %q, want empty", result.Stderr)
	}
}

func TestHarnessCapturesNonZeroExit(t *testing.T) {
	t.Parallel()

	result, err := New(repoRoot(t)).Run(context.Background(), RunOptions{
		PackagePath: "./internal/testkit/binharness/testdata/failcmd",
	})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if result.ExitCode != 7 {
		t.Fatalf("ExitCode = %d, want 7 (stderr=%q)", result.ExitCode, result.Stderr)
	}
	if !strings.Contains(result.Stderr, "failing on purpose") {
		t.Fatalf("Stderr = %q, want failing message", result.Stderr)
	}
}

func TestHarnessHonorsTimeout(t *testing.T) {
	t.Parallel()

	result, err := New(repoRoot(t)).Run(context.Background(), RunOptions{
		PackagePath: "./internal/testkit/binharness/testdata/failcmd",
		Args:        []string{"sleep"},
		Timeout:     50 * time.Millisecond,
	})
	if err == nil {
		t.Fatal("Run returned nil error, want timeout")
	}
	if result.ExitCode != -1 {
		t.Fatalf("ExitCode = %d, want -1 for timeout", result.ExitCode)
	}
	if !strings.Contains(err.Error(), "context deadline exceeded") {
		t.Fatalf("error = %v, want context deadline exceeded", err)
	}
}

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("repo root %q missing go.mod: %v", root, err)
	}
	return root
}
