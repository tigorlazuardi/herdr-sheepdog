package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/pelletier/go-toml/v2"
)

const (
	EnvConfigDir = "HERDR_PLUGIN_CONFIG_DIR"
	FileName     = "config.toml"
)

var ErrInvalidConfig = errors.New("invalid config")

type InvalidError struct {
	Path string
	Err  error
}

func (e *InvalidError) Error() string {
	if e.Path == "" {
		return fmt.Sprintf("%s: %v", ErrInvalidConfig, e.Err)
	}
	return fmt.Sprintf("%s %q: %v", ErrInvalidConfig, e.Path, e.Err)
}

func (e *InvalidError) Unwrap() error { return ErrInvalidConfig }

func (e *InvalidError) Detail() error { return e.Err }

type Config struct {
	RetryPolicy RetryPolicy            `toml:"retry_policy" json:"retry_policy"`
	Agents      map[string]AgentConfig `toml:"agents" json:"agents"`
}

type AgentConfig struct {
	RetryPolicy RetryPolicy `toml:"retry_policy" json:"retry_policy"`
}

// RetryPolicy durations are encoded as explicit Go duration strings in TOML,
// for example "1m" or "30s".
type RetryPolicy struct {
	RetryDelay         time.Duration   `toml:"retry_delay" json:"retry_delay"`
	BackoffSequence    []time.Duration `toml:"backoff_sequence" json:"backoff_sequence"`
	MaxAttempts        int             `toml:"max_attempts" json:"max_attempts"`
	MaxWait            time.Duration   `toml:"max_wait" json:"max_wait"`
	SafetyMargin       time.Duration   `toml:"safety_margin" json:"safety_margin"`
	ConfirmationWindow time.Duration   `toml:"confirmation_window" json:"confirmation_window"`
}

type documentOverride struct {
	RetryPolicy *retryPolicyOverride            `toml:"retry_policy"`
	Agents      map[string]*agentConfigOverride `toml:"agents"`
}

type agentConfigOverride struct {
	RetryPolicy *retryPolicyOverride `toml:"retry_policy"`
}

type retryPolicyOverride struct {
	RetryDelay         *string   `toml:"retry_delay"`
	BackoffSequence    *[]string `toml:"backoff_sequence"`
	MaxAttempts        *int      `toml:"max_attempts"`
	MaxWait            *string   `toml:"max_wait"`
	SafetyMargin       *string   `toml:"safety_margin"`
	ConfirmationWindow *string   `toml:"confirmation_window"`
}

func Defaults() Config {
	return Config{
		RetryPolicy: RetryPolicy{
			RetryDelay:         time.Minute,
			BackoffSequence:    []time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute},
			MaxAttempts:        4,
			MaxWait:            time.Hour,
			SafetyMargin:       30 * time.Second,
			ConfirmationWindow: 2 * time.Minute,
		},
		Agents: map[string]AgentConfig{},
	}
}

func PathFromEnv() string {
	dir := os.Getenv(EnvConfigDir)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, FileName)
}

func LoadFromEnv() (Config, error) {
	path := PathFromEnv()
	if path == "" {
		return Defaults(), nil
	}
	return Load(path)
}

func Load(path string) (Config, error) {
	cfg := Defaults()
	if path == "" {
		return cfg, nil
	}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return Config{}, &InvalidError{Path: path, Err: fmt.Errorf("open: %w", err)}
	}
	defer func() { _ = f.Close() }()
	return Decode(f, path)
}

func Decode(r io.Reader, source string) (Config, error) {
	cfg := Defaults()
	var override documentOverride
	decoder := toml.NewDecoder(r)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&override); err != nil {
		return Config{}, &InvalidError{Path: source, Err: fmt.Errorf("decode strict sparse TOML: %w", err)}
	}
	if override.RetryPolicy != nil {
		if err := mergeRetryPolicy(&cfg.RetryPolicy, *override.RetryPolicy); err != nil {
			return Config{}, &InvalidError{Path: source, Err: err}
		}
	}
	for agent, agentOverride := range override.Agents {
		if agentOverride == nil {
			return Config{}, &InvalidError{Path: source, Err: fmt.Errorf("agents.%s must be a table", agent)}
		}
		policy := cfg.RetryPolicy
		if agentOverride.RetryPolicy != nil {
			if err := mergeRetryPolicy(&policy, *agentOverride.RetryPolicy); err != nil {
				return Config{}, &InvalidError{Path: source, Err: fmt.Errorf("agents.%s.retry_policy: %w", agent, err)}
			}
		}
		cfg.Agents[agent] = AgentConfig{RetryPolicy: policy}
	}
	if err := Validate(cfg); err != nil {
		return Config{}, &InvalidError{Path: source, Err: err}
	}
	return cfg, nil
}

func Marshal(cfg Config) ([]byte, error) {
	if cfg.Agents == nil {
		cfg.Agents = map[string]AgentConfig{}
	}
	return toml.Marshal(cfg)
}

func EffectiveRetryPolicy(cfg Config, agent string) RetryPolicy {
	if agent == "" {
		return cfg.RetryPolicy
	}
	agentCfg, ok := cfg.Agents[agent]
	if !ok {
		return cfg.RetryPolicy
	}
	return agentCfg.RetryPolicy
}

func Validate(cfg Config) error {
	if cfg.Agents == nil {
		return fmt.Errorf("%w: agents must not be nil", ErrInvalidConfig)
	}
	if err := validateRetryPolicy("retry_policy", cfg.RetryPolicy); err != nil {
		return err
	}
	for agent, agentCfg := range cfg.Agents {
		if !validAgentName(agent) {
			return fmt.Errorf("%w: agents contains invalid agent name %q", ErrInvalidConfig, agent)
		}
		if err := validateRetryPolicy("agents."+agent+".retry_policy", agentCfg.RetryPolicy); err != nil {
			return err
		}
	}
	return nil
}

var agentNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

func validAgentName(agent string) bool { return agentNamePattern.MatchString(agent) }

func mergeRetryPolicy(policy *RetryPolicy, override retryPolicyOverride) error {
	if override.RetryDelay != nil {
		delay, err := parseDurationField("retry_delay", *override.RetryDelay)
		if err != nil {
			return err
		}
		policy.RetryDelay = delay
	}
	if override.BackoffSequence != nil {
		policy.BackoffSequence = make([]time.Duration, 0, len(*override.BackoffSequence))
		for i, raw := range *override.BackoffSequence {
			delay, err := parseDurationField(fmt.Sprintf("backoff_sequence[%d]", i), raw)
			if err != nil {
				return err
			}
			policy.BackoffSequence = append(policy.BackoffSequence, delay)
		}
	}
	if override.MaxAttempts != nil {
		policy.MaxAttempts = *override.MaxAttempts
	}
	if override.MaxWait != nil {
		delay, err := parseDurationField("max_wait", *override.MaxWait)
		if err != nil {
			return err
		}
		policy.MaxWait = delay
	}
	if override.SafetyMargin != nil {
		delay, err := parseDurationField("safety_margin", *override.SafetyMargin)
		if err != nil {
			return err
		}
		policy.SafetyMargin = delay
	}
	if override.ConfirmationWindow != nil {
		delay, err := parseDurationField("confirmation_window", *override.ConfirmationWindow)
		if err != nil {
			return err
		}
		policy.ConfirmationWindow = delay
	}
	return nil
}

func parseDurationField(field, raw string) (time.Duration, error) {
	delay, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("%w: %s must be a Go duration string: %w", ErrInvalidConfig, field, err)
	}
	return delay, nil
}

func validateRetryPolicy(prefix string, policy RetryPolicy) error {
	if policy.RetryDelay < 0 {
		return fmt.Errorf("%w: %s.retry_delay must be non-negative", ErrInvalidConfig, prefix)
	}
	if len(policy.BackoffSequence) == 0 {
		return fmt.Errorf("%w: %s.backoff_sequence must not be empty", ErrInvalidConfig, prefix)
	}
	var total time.Duration
	for i, delay := range policy.BackoffSequence {
		if delay <= 0 {
			return fmt.Errorf("%w: %s.backoff_sequence[%d] must be positive", ErrInvalidConfig, prefix, i)
		}
		if delay > 15*time.Minute {
			return fmt.Errorf("%w: %s.backoff_sequence[%d] exceeds 15m spacing cap", ErrInvalidConfig, prefix, i)
		}
		total += delay
	}
	if policy.MaxAttempts <= 0 {
		return fmt.Errorf("%w: %s.max_attempts must be positive", ErrInvalidConfig, prefix)
	}
	if policy.MaxAttempts > len(policy.BackoffSequence) {
		return fmt.Errorf("%w: %s.max_attempts must not exceed backoff_sequence length", ErrInvalidConfig, prefix)
	}
	if policy.MaxWait <= 0 {
		return fmt.Errorf("%w: %s.max_wait must be positive", ErrInvalidConfig, prefix)
	}
	if total > policy.MaxWait {
		return fmt.Errorf("%w: %s.backoff_sequence total exceeds max_wait", ErrInvalidConfig, prefix)
	}
	if policy.SafetyMargin < 0 {
		return fmt.Errorf("%w: %s.safety_margin must be non-negative", ErrInvalidConfig, prefix)
	}
	if policy.ConfirmationWindow <= 0 {
		return fmt.Errorf("%w: %s.confirmation_window must be positive", ErrInvalidConfig, prefix)
	}
	return nil
}
