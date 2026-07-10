package command

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/config"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/herdr"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/observability"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/platform"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/testkit/executor"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/version"
)

const (
	EnvHerdrSocket = "HERDR_SOCKET"
)

type Options struct {
	Stdout io.Writer
	Stderr io.Writer
	Stdin  io.Reader
	Now    func() time.Time
	Logger *slog.Logger
}

func Run(ctx context.Context, args []string, opts Options) int {
	cmd := New(opts)
	if len(args) == 1 {
		args = append(args, "version")
	}
	jsonMode := wantsJSON(args)
	if err := cmd.Run(ctx, args); err != nil {
		_ = writeError(cmd.ErrWriter, err, jsonMode)
		return Classify(err).ExitCode()
	}
	return 0
}

func New(opts Options) *cli.Command {
	stdout := opts.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	stderr := opts.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}
	stdin := opts.Stdin
	if stdin == nil {
		stdin = os.Stdin
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	logger := opts.Logger

	cmd := &cli.Command{
		Name:                   "sheepdog",
		Usage:                  "recover recognized Herdr agent failures safely",
		Version:                version.Version,
		Writer:                 stdout,
		ErrWriter:              stderr,
		Reader:                 stdin,
		HideHelpCommand:        true,
		UseShortOptionHandling: true,
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "json", Usage: "write command output or errors as versioned JSON when supported"},
			&cli.StringFlag{Name: "config", Usage: "path to config TOML file"},
			&cli.StringFlag{Name: "herdr-socket", Usage: "path to Herdr Unix socket"},
			&cli.StringFlag{Name: "log-format", Usage: "log format: json or text", Value: string(observability.FormatJSON)},
		},
		ExitErrHandler: func(context.Context, *cli.Command, error) {},
	}
	cmd.Commands = []*cli.Command{
		versionCommand(stdout),
		configCommand(stdout),
		statusCommand(stdout),
		checkNowCommand(stdout, logger),
		resumeAtCommand(stdout, now),
		resumeAfterCommand(stdout, now),
		acknowledgeCommand(stdout),
		captureCommand(stdout),
		schedulerCommand(stdout),
		daemonCommand(stdout),
	}
	return cmd
}

func versionCommand(w io.Writer) *cli.Command {
	return &cli.Command{Name: "version", Usage: "print plugin version", Action: func(context.Context, *cli.Command) error {
		_, err := fmt.Fprintln(w, version.Version)
		return err
	}}
}

func configCommand(w io.Writer) *cli.Command {
	return &cli.Command{Name: "config", Usage: "inspect and validate Sheepdog configuration", Commands: []*cli.Command{
		{Name: "defaults", Usage: "print compiled default configuration", Action: func(context.Context, *cli.Command) error {
			b, err := config.Marshal(config.Defaults())
			if err != nil {
				return err
			}
			_, err = w.Write(b)
			return err
		}},
		{Name: "explain", Usage: "print effective configuration", Action: func(_ context.Context, c *cli.Command) error {
			cfg, err := loadConfig(c)
			if err != nil {
				return err
			}
			b, err := config.Marshal(cfg)
			if err != nil {
				return err
			}
			_, err = w.Write(b)
			return err
		}},
		{Name: "validate", Usage: "validate configuration", Action: func(_ context.Context, c *cli.Command) error {
			if _, err := loadConfig(c); err != nil {
				return err
			}
			_, err := fmt.Fprintln(w, "config valid")
			return err
		}},
	}}
}

func statusCommand(w io.Writer) *cli.Command {
	return &cli.Command{Name: "status", Usage: "show local recovery status", Action: func(_ context.Context, c *cli.Command) error {
		status := CurrentStatusShell()
		if c.Bool("json") {
			return WriteStatusJSON(w, status)
		}
		return WriteStatusHuman(w, status)
	}}
}

func checkNowCommand(w io.Writer, logger *slog.Logger) *cli.Command {
	return &cli.Command{Name: "check-now", Usage: "run one Reconcile Run now", Action: func(ctx context.Context, c *cli.Command) error {
		operationID := "check-now"
		logger := loggerForCommand(c, logger)
		logger.LogAttrs(ctx, slog.LevelInfo, "check-now requested", append(observability.Attrs(observability.Correlation{OperationID: operationID, RunnerKind: "reconcile"}), slog.String("auth_context", "local-user"))...)
		client, err := herdrClient(c)
		if err != nil {
			observability.LogRecoverableTransportFailure(ctx, logger, "herdr socket unavailable", observability.Correlation{OperationID: operationID, RunnerKind: "reconcile", FailureKind: "transport", Outcome: "failed"})
			return err
		}
		var snapshot herdr.SessionSnapshot
		if err := client.Call(ctx, herdr.MethodSessionSnapshot, herdr.NewSessionSnapshotParams(nil), &snapshot); err != nil {
			observability.LogRecoverableTransportFailure(ctx, logger, "herdr snapshot failed", observability.Correlation{OperationID: operationID, RunnerKind: "reconcile", FailureKind: "transport", Outcome: "failed"})
			return wrapConnection(err)
		}
		observability.LogTransition(ctx, logger, "check-now completed", observability.Correlation{OperationID: operationID, RunnerKind: "reconcile", State: "checked", Outcome: "success"})
		_, err = fmt.Fprintf(w, "checked %d session(s)\n", len(snapshot.Sessions))
		return err
	}}
}

func resumeAtCommand(w io.Writer, now func() time.Time) *cli.Command {
	_ = now
	return &cli.Command{Name: "resume-at", Usage: "set one active recognized Failure Episode resume time", Flags: []cli.Flag{
		&cli.StringFlag{Name: "episode", Usage: "Failure Episode id"},
	}, Action: func(context.Context, *cli.Command) error {
		return &ExitError{Kind: KindNotReady, Message: "resume-at requires recovery state implementation", Exit: 2, Cause: ErrNotReady}
	}}
}

func resumeAfterCommand(w io.Writer, now func() time.Time) *cli.Command {
	return &cli.Command{Name: "resume-after", Usage: "set one active recognized Failure Episode relative resume time", Flags: []cli.Flag{
		&cli.StringFlag{Name: "episode", Usage: "Failure Episode id"},
	}, Action: func(_ context.Context, c *cli.Command) error {
		episode := c.String("episode")
		if episode == "" || c.Args().Len() != 1 {
			return &ExitError{Kind: KindUsage, Message: "resume-after requires --episode and one duration", Exit: 2, Cause: ErrUsage}
		}
		delay, err := time.ParseDuration(c.Args().First())
		if err != nil || delay <= 0 {
			return &ExitError{Kind: KindUsage, Message: "resume-after duration must be positive", Exit: 2, Cause: ErrUsage}
		}
		_ = now().Add(delay)
		return &ExitError{Kind: KindNotReady, Message: "episode is not an active recognized Resumable Failure", Exit: 2, Cause: ErrNotReady}
	}}
}

func acknowledgeCommand(w io.Writer) *cli.Command {
	return &cli.Command{Name: "acknowledge", Usage: "acknowledge a Needs Attention episode", Flags: []cli.Flag{
		&cli.StringFlag{Name: "episode", Usage: "Failure Episode id"},
	}, Action: func(context.Context, *cli.Command) error {
		return &ExitError{Kind: KindNotReady, Message: "acknowledge requires recovery state implementation", Exit: 2, Cause: ErrNotReady}
	}}
}

func captureCommand(w io.Writer) *cli.Command {
	return &cli.Command{Name: "capture", Usage: "capture Observe-Only evidence after preview", Flags: []cli.Flag{
		&cli.StringFlag{Name: "target", Usage: "Observe-Only target"},
	}, Action: func(context.Context, *cli.Command) error {
		return &ExitError{Kind: KindNotReady, Message: "capture requires adapter evidence implementation", Exit: 2, Cause: ErrNotReady}
	}}
}

func schedulerCommand(w io.Writer) *cli.Command {
	return &cli.Command{Name: "scheduler", Usage: "manage external Reconcile Run scheduler", Commands: []*cli.Command{
		schedulerSetupCommand(w),
		schedulerStatusCommand(w),
		schedulerRemoveCommand(w),
		schedulerUpdateCommand(w),
	}}
}

func schedulerSetupCommand(w io.Writer) *cli.Command {
	return &cli.Command{Name: "setup", Usage: "install the external Reconcile Run scheduler", Flags: []cli.Flag{
		&cli.BoolFlag{Name: "yes", Usage: "apply without interactive confirmation"},
	}, Action: func(ctx context.Context, c *cli.Command) error {
		manager, cfg, _, _, _, err := schedulerManagerConfig(ctx, true)
		if err != nil {
			return schedulerExitError(err)
		}
		preview, err := manager.Preview(cfg)
		if err != nil {
			return schedulerExitError(err)
		}
		if err := printSchedulerPreview(w, preview); err != nil {
			return err
		}
		ok, err := confirmScheduler(c, w)
		if err != nil {
			return err
		}
		if !ok {
			_, err = fmt.Fprintln(w, "aborted, no changes made")
			return err
		}
		if _, err := manager.Setup(ctx, cfg); err != nil {
			return schedulerExitError(err)
		}
		_, err = fmt.Fprintln(w, "Scheduler active; next Reconcile Run shown by `sheepdog scheduler status`.")
		return err
	}}
}

func schedulerStatusCommand(w io.Writer) *cli.Command {
	return &cli.Command{Name: "status", Usage: "show external Reconcile Run scheduler status", Action: func(ctx context.Context, c *cli.Command) error {
		manager, _, stateDir, sourcePath, _, err := schedulerManagerConfig(ctx, false)
		if err != nil {
			return schedulerExitError(err)
		}
		status, err := manager.Status(ctx)
		if err != nil {
			return schedulerExitError(err)
		}
		drifted, stableHash, currentHash, err := platform.DetectDrift(stateDir, sourcePath)
		if err != nil {
			return schedulerExitError(err)
		}
		status.Drifted = drifted
		status.StableHash = stableHash
		status.CurrentHash = currentHash
		if c.Bool("json") {
			return json.NewEncoder(w).Encode(struct {
				SchemaVersion int             `json:"schema_version"`
				Scheduler     platform.Status `json:"scheduler"`
			}{SchemaVersion: 1, Scheduler: status})
		}
		if _, err := fmt.Fprintf(w, "Installed: %t\nActive: %t\nDrifted: %t\n", status.Installed, status.Active, status.Drifted); err != nil {
			return err
		}
		if status.Detail != "" {
			_, err = fmt.Fprintf(w, "Detail: %s\n", status.Detail)
			return err
		}
		return nil
	}}
}

func schedulerRemoveCommand(w io.Writer) *cli.Command {
	return &cli.Command{Name: "remove", Usage: "remove the external Reconcile Run scheduler", Flags: []cli.Flag{
		&cli.BoolFlag{Name: "yes", Usage: "remove without interactive confirmation"},
	}, Action: func(ctx context.Context, c *cli.Command) error {
		manager, cfg, _, _, _, err := schedulerManagerConfig(ctx, true)
		if err != nil {
			return schedulerExitError(err)
		}
		preview, err := manager.Preview(cfg)
		if err != nil {
			return schedulerExitError(err)
		}
		if err := printSchedulerPreview(w, preview); err != nil {
			return err
		}
		ok, err := confirmScheduler(c, w)
		if err != nil {
			return err
		}
		if !ok {
			_, err = fmt.Fprintln(w, "aborted, no changes made")
			return err
		}
		if _, err := manager.Remove(ctx); err != nil {
			return schedulerExitError(err)
		}
		_, err = fmt.Fprintln(w, "Scheduler removed.")
		return err
	}}
}

func schedulerUpdateCommand(w io.Writer) *cli.Command {
	return &cli.Command{Name: "update", Usage: "update the stable scheduler binary and scheduler definition", Flags: []cli.Flag{
		&cli.BoolFlag{Name: "yes", Usage: "apply without interactive confirmation"},
	}, Action: func(ctx context.Context, c *cli.Command) error {
		manager, cfg, _, _, changed, err := schedulerManagerConfig(ctx, true)
		if err != nil {
			return schedulerExitError(err)
		}
		preview, err := manager.Preview(cfg)
		if err != nil {
			return schedulerExitError(err)
		}
		if err := printSchedulerPreview(w, preview); err != nil {
			return err
		}
		ok, err := confirmScheduler(c, w)
		if err != nil {
			return err
		}
		if !ok {
			_, err = fmt.Fprintln(w, "aborted, no changes made")
			return err
		}
		if _, err := manager.Setup(ctx, cfg); err != nil {
			return schedulerExitError(err)
		}
		if changed {
			_, err = fmt.Fprintln(w, "Scheduler binary updated; ExecStart now points at the stable binary.")
			return err
		}
		_, err = fmt.Fprintln(w, "Scheduler already up to date; ExecStart points at the stable binary.")
		return err
	}}
}

func schedulerManagerConfig(ctx context.Context, ensureStable bool) (platform.Manager, platform.ServiceConfig, string, string, bool, error) {
	osName, err := platform.DetectOS(runtime.GOOS)
	if err != nil {
		return platform.Manager{}, platform.ServiceConfig{}, "", "", false, err
	}
	sourcePath, err := os.Executable()
	if err != nil {
		return platform.Manager{}, platform.ServiceConfig{}, "", "", false, fmt.Errorf("discover executable path: %w", err)
	}
	stateDir := os.Getenv(platform.EnvStateDir)
	if stateDir == "" {
		return platform.Manager{}, platform.ServiceConfig{}, "", "", false, fmt.Errorf("%s is required for scheduler setup/update/status", platform.EnvStateDir)
	}
	stablePath := platform.StableBinaryPath(stateDir)
	changed := false
	if ensureStable {
		stablePath, changed, _, err = platform.EnsureStableBinary(ctx, sourcePath, stateDir)
		if err != nil {
			return platform.Manager{}, platform.ServiceConfig{}, "", "", false, err
		}
	}
	manager := platform.Manager{Runner: executor.RealRunner{}, OS: osName, Home: os.Getenv("HOME"), XDGConfigHome: os.Getenv("XDG_CONFIG_HOME")}
	cfg := platform.ServiceConfig{BinaryPath: stablePath, ConfigDir: os.Getenv(config.EnvConfigDir), StateDir: stateDir, Interval: 5 * time.Minute}
	return manager, cfg, stateDir, sourcePath, changed, nil
}

func printSchedulerPreview(w io.Writer, preview platform.Preview) error {
	_, err := fmt.Fprintf(w, "Platform: %s\nProposed change: %s\n", preview.OS, preview.Description)
	return err
}

func confirmScheduler(c *cli.Command, w io.Writer) (bool, error) {
	if c.Bool("yes") {
		return true, nil
	}
	if _, err := fmt.Fprint(w, "Apply? [y/N] "); err != nil {
		return false, err
	}
	line, err := bufio.NewReader(c.Root().Reader).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes", nil
}

func schedulerExitError(err error) error {
	if errors.Is(err, platform.ErrUnsupportedPlatform) {
		return &ExitError{Kind: KindUsage, Message: "scheduler is unsupported on this platform", Exit: 2, Cause: ErrUsage}
	}
	if errors.Is(err, ErrUsage) {
		return err
	}
	return err
}

func daemonCommand(w io.Writer) *cli.Command {
	return &cli.Command{Name: "daemon", Usage: "manage optional Sheepdog daemon", Commands: stubSubcommands("daemon", []string{"start", "status", "stop"})}
}

func stubSubcommands(parent string, names []string) []*cli.Command {
	commands := make([]*cli.Command, 0, len(names))
	for _, name := range names {
		name := name
		commands = append(commands, &cli.Command{Name: name, Action: func(context.Context, *cli.Command) error {
			return &ExitError{Kind: KindNotReady, Message: parent + " " + name + " requires platform implementation", Exit: 2, Cause: ErrNotReady}
		}})
	}
	return commands
}

func loggerForCommand(c *cli.Command, fallback *slog.Logger) *slog.Logger {
	if fallback != nil {
		return fallback
	}
	format := observability.Format(c.String("log-format"))
	if format != observability.FormatText {
		format = observability.FormatJSON
	}
	return observability.NewLogger(c.ErrWriter, format, slog.LevelInfo)
}

func loadConfig(c *cli.Command) (config.Config, error) {
	path := c.String("config")
	if path != "" {
		return config.Load(path)
	}
	return config.LoadFromEnv()
}

func herdrClient(c *cli.Command) (*herdr.Client, error) {
	socket := c.String("herdr-socket")
	if socket == "" {
		socket = os.Getenv(EnvHerdrSocket)
	}
	if socket == "" {
		return nil, &ExitError{Kind: KindConnection, Message: "Herdr socket path is required", Exit: 3, Cause: ErrConnection}
	}
	return herdr.NewClient(socket), nil
}

func wrapConnection(err error) error {
	var opErr *net.OpError
	if errors.As(err, &opErr) || strings.Contains(err.Error(), "dial herdr unix socket") {
		return &ExitError{Kind: KindConnection, Message: err.Error(), Exit: 3, Cause: ErrConnection}
	}
	return err
}

func Classify(err error) *ExitError {
	var exitErr *ExitError
	if errors.As(err, &exitErr) {
		return exitErr
	}
	if errors.Is(err, config.ErrInvalidConfig) {
		return &ExitError{Kind: KindConfig, Message: err.Error(), Exit: 2, Cause: err}
	}
	if errors.Is(err, herdr.ErrProtocol) || errors.Is(err, herdr.ErrUnknownSafetyEnum) {
		return &ExitError{Kind: KindProtocol, Message: err.Error(), Exit: 4, Cause: err}
	}
	if errors.Is(err, ErrUsage) {
		return &ExitError{Kind: KindUsage, Message: err.Error(), Exit: 2, Cause: err}
	}
	return &ExitError{Kind: KindInternal, Message: err.Error(), Exit: 1, Cause: err}
}

func wantsJSON(args []string) bool {
	for _, arg := range args[1:] {
		if arg == "--" {
			return false
		}
		if arg == "--json" {
			return true
		}
		if !strings.HasPrefix(arg, "-") {
			continue
		}
	}
	return false
}
