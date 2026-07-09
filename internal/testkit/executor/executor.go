package executor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
)

type Runner interface {
	Run(context.Context, Command) (Result, error)
}

type Command struct {
	Path  string
	Args  []string
	Dir   string
	Env   []string
	Stdin []byte
}

type Result struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

type RealRunner struct{}

func (RealRunner) Run(ctx context.Context, command Command) (Result, error) {
	cmd := exec.CommandContext(ctx, command.Path, command.Args...)
	cmd.Dir = command.Dir
	cmd.Env = command.Env
	cmd.Stdin = bytes.NewReader(command.Stdin)

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	result := Result{
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		ExitCode: exitCode(err),
	}
	if err == nil {
		return result, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return result, nil
	}
	return result, fmt.Errorf("run %s: %w", command.Path, err)
}

type FakeRunner struct {
	Results []Result
	Errors  []error

	Calls []Command
}

func (f *FakeRunner) Run(ctx context.Context, command Command) (Result, error) {
	select {
	case <-ctx.Done():
		return Result{}, ctx.Err()
	default:
	}

	f.Calls = append(f.Calls, command)
	index := len(f.Calls) - 1

	var result Result
	if index < len(f.Results) {
		result = f.Results[index]
	}

	var err error
	if index < len(f.Errors) {
		err = f.Errors[index]
	}
	return result, err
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
