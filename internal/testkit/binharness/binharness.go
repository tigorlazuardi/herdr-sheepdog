package binharness

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Harness builds and runs Go main packages as black-box subprocesses.
//
// Sheepdog's product tests are expected to target binaries under cmd/, but the
// harness accepts any Go main package path so tests can also exercise failure
// fixtures without changing product binaries.
type Harness struct {
	RepoRoot string
	GoBinary string
}

type RunOptions struct {
	PackagePath string
	Args        []string
	Env         map[string]string
	Stdin       []byte
	Timeout     time.Duration
}

type Result struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

func New(repoRoot string) Harness {
	return Harness{RepoRoot: repoRoot, GoBinary: "go"}
}

func (h Harness) Run(ctx context.Context, opts RunOptions) (Result, error) {
	if opts.PackagePath == "" {
		return Result{}, errors.New("package path is required")
	}

	buildDir, err := os.MkdirTemp("", "binharness-*")
	if err != nil {
		return Result{}, fmt.Errorf("create build dir: %w", err)
	}
	defer cleanupDir(buildDir)

	binaryPath := filepath.Join(buildDir, filepath.Base(strings.TrimSuffix(opts.PackagePath, "/")))
	if err := h.build(ctx, opts.PackagePath, binaryPath); err != nil {
		return Result{}, err
	}

	runCtx := ctx
	cancel := func() {}
	if opts.Timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, opts.Timeout)
	}
	defer cancel()

	cmd := exec.CommandContext(runCtx, binaryPath, opts.Args...)
	cmd.Dir = h.RepoRoot
	cmd.Env = mergedEnv(opts.Env)
	cmd.Stdin = bytes.NewReader(opts.Stdin)

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err = cmd.Run()
	result := Result{
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		ExitCode: exitCode(err),
	}
	if err == nil {
		return result, nil
	}
	if runCtx.Err() != nil {
		return result, fmt.Errorf("run %s: %w", opts.PackagePath, runCtx.Err())
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return result, nil
	}
	return result, fmt.Errorf("run %s: %w", opts.PackagePath, err)
}

func (h Harness) build(ctx context.Context, packagePath, binaryPath string) error {
	goBinary := h.GoBinary
	if goBinary == "" {
		goBinary = "go"
	}

	cmd := exec.CommandContext(ctx, goBinary, "build", "-o", binaryPath, packagePath)
	cmd.Dir = h.RepoRoot
	cmd.Env = os.Environ()

	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("build %s: %w: %s", packagePath, err, strings.TrimSpace(string(output)))
	}
	return nil
}

func mergedEnv(extra map[string]string) []string {
	if len(extra) == 0 {
		return os.Environ()
	}

	env := os.Environ()
	for key, value := range extra {
		env = append(env, key+"="+value)
	}
	return env
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}

func cleanupDir(path string) {
	_ = os.RemoveAll(path)
}
