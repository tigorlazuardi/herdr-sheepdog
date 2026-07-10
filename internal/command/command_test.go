package command

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/version"
)

func TestVersionCommandUsesVersionPackage(t *testing.T) {
	var stdout, stderr bytes.Buffer
	exit := Run(context.Background(), []string{"sheepdog", "version"}, Options{Stdout: &stdout, Stderr: &stderr})
	if exit != 0 {
		t.Fatalf("exit = %d, stderr = %q", exit, stderr.String())
	}
	if got, want := stdout.String(), version.Version+"\n"; got != want {
		t.Fatalf("stdout = %q, want %q", got, want)
	}
}

func TestConfigDefaultsCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	exit := Run(context.Background(), []string{"sheepdog", "config", "defaults"}, Options{Stdout: &stdout, Stderr: &stderr})
	if exit != 0 {
		t.Fatalf("exit = %d, stderr = %q", exit, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{"[retry_policy]", "max_attempts", "confirmation_window"} {
		if !strings.Contains(out, want) {
			t.Fatalf("defaults output %q does not contain %q", out, want)
		}
	}
}

func TestConfigValidateMapsInvalidConfigToExitCodeAndJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[retry_policy]\nunknown = true\n"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	var stdout, stderr bytes.Buffer
	exit := Run(context.Background(), []string{"sheepdog", "--json", "--config", path, "config", "validate"}, Options{Stdout: &stdout, Stderr: &stderr})
	if exit != 2 {
		t.Fatalf("exit = %d, want 2; stderr = %q", exit, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", stdout.String())
	}
	var payload struct {
		SchemaVersion int `json:"schema_version"`
		Error         struct {
			Kind    string `json:"kind"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(stderr.Bytes(), &payload); err != nil {
		t.Fatalf("stderr is not JSON: %v; %q", err, stderr.String())
	}
	if payload.SchemaVersion != 1 || payload.Error.Kind != "config_invalid" {
		t.Fatalf("payload = %+v, want schema 1 config_invalid", payload)
	}
}

func TestStatusJSONShell(t *testing.T) {
	var stdout, stderr bytes.Buffer
	exit := Run(context.Background(), []string{"sheepdog", "--json", "status"}, Options{Stdout: &stdout, Stderr: &stderr})
	if exit != 0 {
		t.Fatalf("exit = %d, stderr = %q", exit, stderr.String())
	}
	if !strings.Contains(stdout.String(), "\"schema_version\":1") || !strings.Contains(stdout.String(), "\"version\":") {
		t.Fatalf("status JSON = %q", stdout.String())
	}
}

func TestCommandTreeContainsSpecifiedCommands(t *testing.T) {
	cmd := New(Options{})
	for _, name := range []string{"scheduler", "daemon", "config", "status", "check-now", "resume-at", "resume-after", "acknowledge", "capture", "version"} {
		if cmd.Command(name) == nil {
			t.Fatalf("command %q missing", name)
		}
	}
	for _, name := range []string{"setup", "status", "remove", "update"} {
		if cmd.Command("scheduler").Command(name) == nil {
			t.Fatalf("scheduler subcommand %q missing", name)
		}
	}
	for _, name := range []string{"start", "status", "stop"} {
		if cmd.Command("daemon").Command(name) == nil {
			t.Fatalf("daemon subcommand %q missing", name)
		}
	}
}

func TestCheckNowWithoutSocketIsConnectionExit(t *testing.T) {
	var stdout, stderr bytes.Buffer
	exit := Run(context.Background(), []string{"sheepdog", "check-now"}, Options{Stdout: &stdout, Stderr: &stderr})
	if exit != 3 {
		t.Fatalf("exit = %d, want 3; stderr = %q", exit, stderr.String())
	}
	if !strings.Contains(stderr.String(), "Herdr socket path is required") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestResumeAfterValidatesBeforeStateLookup(t *testing.T) {
	var stdout, stderr bytes.Buffer
	exit := Run(context.Background(), []string{"sheepdog", "resume-after", "--episode", "ep_123", "45m"}, Options{
		Stdout: &stdout,
		Stderr: &stderr,
		Now:    func() time.Time { return time.Date(2026, 7, 9, 14, 0, 0, 0, time.UTC) },
	})
	if exit != 2 {
		t.Fatalf("exit = %d, want 2", exit)
	}
	if !strings.Contains(stderr.String(), "active recognized Resumable Failure") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}
