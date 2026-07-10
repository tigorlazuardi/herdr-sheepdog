package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadMissingFileReturnsDefaults(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), FileName))
	if err != nil {
		t.Fatalf("Load missing file error = %v", err)
	}
	if cfg.RetryPolicy.MaxAttempts != 4 {
		t.Fatalf("MaxAttempts = %d, want default 4", cfg.RetryPolicy.MaxAttempts)
	}
	if len(cfg.Agents) != 0 {
		t.Fatalf("Agents length = %d, want 0", len(cfg.Agents))
	}
}

func TestLoadStrictSparseMerge(t *testing.T) {
	path := writeConfig(t, `
[retry_policy]
max_attempts = 2
safety_margin = "45s"

[agents.claude.retry_policy]
retry_delay = "2m"
backoff_sequence = ["2m", "4m"]
confirmation_window = "30s"
`)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load error = %v", err)
	}
	if cfg.RetryPolicy.MaxAttempts != 2 {
		t.Fatalf("global MaxAttempts = %d, want 2", cfg.RetryPolicy.MaxAttempts)
	}
	if cfg.RetryPolicy.SafetyMargin != 45*time.Second {
		t.Fatalf("global SafetyMargin = %v, want 45s", cfg.RetryPolicy.SafetyMargin)
	}
	policy := EffectiveRetryPolicy(cfg, "claude")
	if policy.RetryDelay != 2*time.Minute {
		t.Fatalf("claude RetryDelay = %v, want 2m", policy.RetryDelay)
	}
	if got := policy.BackoffSequence; len(got) != 2 || got[0] != 2*time.Minute || got[1] != 4*time.Minute {
		t.Fatalf("claude BackoffSequence = %#v, want [2m 4m]", got)
	}
	if policy.MaxAttempts != 2 {
		t.Fatalf("claude inherited MaxAttempts = %d, want 2", policy.MaxAttempts)
	}
	if policy.SafetyMargin != 45*time.Second {
		t.Fatalf("claude inherited SafetyMargin = %v, want 45s", policy.SafetyMargin)
	}
	if policy.ConfirmationWindow != 30*time.Second {
		t.Fatalf("claude ConfirmationWindow = %v, want 30s", policy.ConfirmationWindow)
	}
}

func TestLoadUnknownKeyFailsClosed(t *testing.T) {
	path := writeConfig(t, `
[retry_policy]
max_attempts = 1
unknown = "unsafe"
`)
	_, err := Load(path)
	if !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("Load error = %v, want ErrInvalidConfig", err)
	}
	if !strings.Contains(err.Error(), "strict") {
		t.Fatalf("Load error = %q, want strict-mode detail", err.Error())
	}
}

func TestLoadUnknownNestedKeyFailsClosed(t *testing.T) {
	path := writeConfig(t, `
[agents.claude]
unsafe = true
`)
	_, err := Load(path)
	if !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("Load error = %v, want ErrInvalidConfig", err)
	}
}

func TestValidateRejectsUnsafePolicy(t *testing.T) {
	path := writeConfig(t, `
[retry_policy]
backoff_sequence = ["20m"]
max_attempts = 1
`)
	_, err := Load(path)
	if !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("Load error = %v, want ErrInvalidConfig", err)
	}
	if !strings.Contains(err.Error(), "15m") {
		t.Fatalf("Load error = %q, want spacing cap detail", err.Error())
	}
}

func TestLoadFromEnvUsesConfigDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte("[retry_policy]\nmax_attempts = 3\n"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	t.Setenv(EnvConfigDir, dir)
	cfg, err := LoadFromEnv()
	if err != nil {
		t.Fatalf("LoadFromEnv error = %v", err)
	}
	if cfg.RetryPolicy.MaxAttempts != 3 {
		t.Fatalf("MaxAttempts = %d, want 3", cfg.RetryPolicy.MaxAttempts)
	}
}

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), FileName)
	if err := os.WriteFile(path, []byte(strings.TrimSpace(content)+"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return path
}
