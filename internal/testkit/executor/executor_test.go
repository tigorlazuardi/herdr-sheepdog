package executor

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestFakeRunnerRecordsInvocations(t *testing.T) {
	t.Parallel()

	fake := &FakeRunner{
		Results: []Result{{Stdout: "ok", ExitCode: 3}},
	}

	result, err := fake.Run(context.Background(), Command{
		Path:  "fake-binary",
		Args:  []string{"--flag"},
		Dir:   "/tmp/work",
		Stdin: []byte("input"),
	})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if len(fake.Calls) != 1 {
		t.Fatalf("Calls = %d, want 1", len(fake.Calls))
	}
	if fake.Calls[0].Path != "fake-binary" {
		t.Fatalf("Path = %q, want %q", fake.Calls[0].Path, "fake-binary")
	}
	if result.Stdout != "ok" || result.ExitCode != 3 {
		t.Fatalf("result = %+v, want stdout ok and exit 3", result)
	}
}

func TestRealRunnerRunsGoNativeFixture(t *testing.T) {
	t.Parallel()

	result, err := RealRunner{}.Run(context.Background(), Command{
		Path: "go",
		Args: []string{"run", "./internal/testkit/executor/testdata/echocmd", "hello"},
		Dir:  repoRoot(t),
	})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if result.ExitCode != 0 {
		t.Fatalf("ExitCode = %d, want 0 (stderr=%q)", result.ExitCode, result.Stderr)
	}
	if result.Stdout != "hello\n" {
		t.Fatalf("Stdout = %q, want %q", result.Stdout, "hello\n")
	}
}

func TestRealRunnerReportsMissingBinary(t *testing.T) {
	t.Parallel()

	_, err := RealRunner{}.Run(context.Background(), Command{Path: "definitely-missing-binary"})
	if err == nil {
		t.Fatal("Run returned nil error, want missing binary error")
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
