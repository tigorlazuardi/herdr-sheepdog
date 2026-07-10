package platform

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/testkit/executor"
)

type OS string

const (
	OSLinux  OS = "linux"
	OSDarwin OS = "darwin"

	EnvStateDir = "HERDR_PLUGIN_STATE_DIR"

	defaultUnitName = "sheepdog-reconcile"
	defaultLabel    = "com.herdr.sheepdog.reconcile"
)

var ErrUnsupportedPlatform = errors.New("unsupported platform")

func DetectOS(goos string) (OS, error) {
	switch goos {
	case string(OSLinux):
		return OSLinux, nil
	case string(OSDarwin):
		return OSDarwin, nil
	default:
		return "", ErrUnsupportedPlatform
	}
}

type ServiceConfig struct {
	BinaryPath string
	ConfigDir  string
	StateDir   string
	Interval   time.Duration
}

func BuildSystemdService(cfg ServiceConfig) (string, error) {
	if err := validateConfig(cfg); err != nil {
		return "", err
	}
	return "[Unit]\n" +
		"Description=Herdr Sheepdog Reconcile Run\n\n" +
		"[Service]\n" +
		"Type=oneshot\n" +
		"ExecStart=" + systemdToken(cfg.BinaryPath) + " check-now\n" +
		"Environment=HERDR_PLUGIN_CONFIG_DIR=" + systemdEnvValue(cfg.ConfigDir) + "\n" +
		"Environment=HERDR_PLUGIN_STATE_DIR=" + systemdEnvValue(cfg.StateDir) + "\n", nil
}

func BuildSystemdTimer(cfg ServiceConfig) (string, error) {
	if err := validateConfig(cfg); err != nil {
		return "", err
	}
	return "[Unit]\n" +
		"Description=Run Herdr Sheepdog Reconcile Run periodically\n\n" +
		"[Timer]\n" +
		"OnBootSec=" + formatSystemdDuration(cfg.Interval) + "\n" +
		"OnUnitActiveSec=" + formatSystemdDuration(cfg.Interval) + "\n" +
		"Persistent=true\n\n" +
		"[Install]\n" +
		"WantedBy=timers.target\n", nil
}

func BuildLaunchdPlist(cfg ServiceConfig) (string, error) {
	if err := validateConfig(cfg); err != nil {
		return "", err
	}
	seconds := int64(cfg.Interval.Round(time.Second) / time.Second)
	if seconds <= 0 {
		return "", fmt.Errorf("interval must be at least one second")
	}
	// launchd StartInterval runs once after wake for a missed interval; no
	// additional persistence key is needed to avoid replaying every missed tick.
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + xmlEscape(defaultLabel) + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + xmlEscape(cfg.BinaryPath) + `</string>
		<string>check-now</string>
	</array>
	<key>EnvironmentVariables</key>
	<dict>
		<key>HERDR_PLUGIN_CONFIG_DIR</key>
		<string>` + xmlEscape(cfg.ConfigDir) + `</string>
		<key>HERDR_PLUGIN_STATE_DIR</key>
		<string>` + xmlEscape(cfg.StateDir) + `</string>
	</dict>
	<key>StartInterval</key>
	<integer>` + strconv.FormatInt(seconds, 10) + `</integer>
</dict>
</plist>
`, nil
}

type Paths struct {
	ServiceFile string
	TimerFile   string
	PlistFile   string
}

func ResolvePaths(osName OS, home, xdgConfigHome string) (Paths, error) {
	return resolvePaths(osName, home, xdgConfigHome, defaultUnitName, defaultLabel)
}

type Manager struct {
	Runner        executor.Runner
	OS            OS
	Home          string
	XDGConfigHome string
	// UnitName is test-only/advanced override for Linux native smoke isolation.
	// Empty uses sheepdog-reconcile, the public product unit name.
	UnitName string
}

type Preview struct {
	OS          OS
	Description string
	Files       map[string]string
}

type Status struct {
	Installed   bool   `json:"installed"`
	Active      bool   `json:"active"`
	Drifted     bool   `json:"drifted"`
	StableHash  string `json:"stable_hash,omitempty"`
	CurrentHash string `json:"current_hash,omitempty"`
	Detail      string `json:"detail"`
}

func (m Manager) Preview(cfg ServiceConfig) (Preview, error) {
	paths, err := m.paths()
	if err != nil {
		return Preview{}, err
	}
	switch m.OS {
	case OSLinux:
		service, err := BuildSystemdService(cfg)
		if err != nil {
			return Preview{}, err
		}
		timer, err := BuildSystemdTimer(cfg)
		if err != nil {
			return Preview{}, err
		}
		return Preview{OS: m.OS, Description: "install and enable user-level systemd service and timer", Files: map[string]string{paths.ServiceFile: service, paths.TimerFile: timer}}, nil
	case OSDarwin:
		plist, err := BuildLaunchdPlist(cfg)
		if err != nil {
			return Preview{}, err
		}
		return Preview{OS: m.OS, Description: "install and load user-level launchd agent", Files: map[string]string{paths.PlistFile: plist}}, nil
	default:
		return Preview{}, ErrUnsupportedPlatform
	}
}

func (m Manager) Setup(ctx context.Context, cfg ServiceConfig) (Preview, error) {
	preview, err := m.Preview(cfg)
	if err != nil {
		return Preview{}, err
	}
	for path, content := range preview.Files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return Preview{}, fmt.Errorf("create scheduler directory: %w", err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return Preview{}, fmt.Errorf("write scheduler file %q: %w", path, err)
		}
	}
	runner := m.runner()
	switch m.OS {
	case OSLinux:
		if _, err := runner.Run(ctx, executor.Command{Path: "systemctl", Args: []string{"--user", "daemon-reload"}, Env: m.commandEnv()}); err != nil {
			return Preview{}, err
		}
		if _, err := runner.Run(ctx, executor.Command{Path: "systemctl", Args: []string{"--user", "enable", "--now", m.timerUnit()}, Env: m.commandEnv()}); err != nil {
			return Preview{}, err
		}
	case OSDarwin:
		paths, _ := m.paths()
		if _, err := runner.Run(ctx, executor.Command{Path: "launchctl", Args: []string{"load", "-w", paths.PlistFile}}); err != nil {
			return Preview{}, err
		}
	default:
		return Preview{}, ErrUnsupportedPlatform
	}
	return preview, nil
}

func (m Manager) Status(ctx context.Context) (Status, error) {
	paths, err := m.paths()
	if err != nil {
		return Status{}, err
	}
	installed, detail, err := m.installed(paths)
	if err != nil || !installed {
		return Status{Installed: false, Active: false, Detail: detail}, err
	}
	runner := m.runner()
	switch m.OS {
	case OSLinux:
		result, err := runner.Run(ctx, executor.Command{Path: "systemctl", Args: []string{"--user", "is-active", m.timerUnit()}, Env: m.commandEnv()})
		if err != nil {
			return Status{}, err
		}
		out := strings.TrimSpace(result.Stdout)
		return Status{Installed: true, Active: result.ExitCode == 0 && out == "active", Detail: strings.TrimSpace(result.Stdout + result.Stderr)}, nil
	case OSDarwin:
		result, err := runner.Run(ctx, executor.Command{Path: "launchctl", Args: []string{"list", m.label()}})
		if err != nil {
			return Status{}, err
		}
		return Status{Installed: true, Active: result.ExitCode == 0, Detail: strings.TrimSpace(result.Stdout + result.Stderr)}, nil
	default:
		return Status{}, ErrUnsupportedPlatform
	}
}

func (m Manager) Remove(ctx context.Context) (Preview, error) {
	paths, err := m.paths()
	if err != nil {
		return Preview{}, err
	}
	preview := Preview{OS: m.OS, Files: map[string]string{}}
	switch m.OS {
	case OSLinux:
		preview.Description = "remove user-level systemd service and timer"
		preview.Files[paths.ServiceFile] = ""
		preview.Files[paths.TimerFile] = ""
	case OSDarwin:
		preview.Description = "unload and remove user-level launchd agent"
		preview.Files[paths.PlistFile] = ""
	default:
		return Preview{}, ErrUnsupportedPlatform
	}
	runner := m.runner()
	switch m.OS {
	case OSLinux:
		_, _ = runner.Run(ctx, executor.Command{Path: "systemctl", Args: []string{"--user", "disable", "--now", m.timerUnit()}, Env: m.commandEnv()})
		_ = os.Remove(paths.ServiceFile)
		_ = os.Remove(paths.TimerFile)
	case OSDarwin:
		_, _ = runner.Run(ctx, executor.Command{Path: "launchctl", Args: []string{"unload", paths.PlistFile}})
		_ = os.Remove(paths.PlistFile)
	default:
		return Preview{}, ErrUnsupportedPlatform
	}
	return preview, nil
}

func validateConfig(cfg ServiceConfig) error {
	if cfg.BinaryPath == "" {
		return fmt.Errorf("binary path is required")
	}
	if cfg.Interval <= 0 {
		return fmt.Errorf("interval must be positive")
	}
	for name, value := range map[string]string{"binary path": cfg.BinaryPath, "config dir": cfg.ConfigDir, "state dir": cfg.StateDir} {
		if strings.ContainsAny(value, "\r\n") {
			return fmt.Errorf("%s must not contain newlines", name)
		}
	}
	return nil
}

func resolvePaths(osName OS, home, xdgConfigHome, unitName, label string) (Paths, error) {
	switch osName {
	case OSLinux:
		if home == "" && xdgConfigHome == "" {
			return Paths{}, fmt.Errorf("HOME or XDG_CONFIG_HOME is required for Linux scheduler paths")
		}
		configHome := xdgConfigHome
		if configHome == "" {
			configHome = filepath.Join(home, ".config")
		}
		unitDir := filepath.Join(configHome, "systemd", "user")
		return Paths{ServiceFile: filepath.Join(unitDir, unitName+".service"), TimerFile: filepath.Join(unitDir, unitName+".timer")}, nil
	case OSDarwin:
		if home == "" {
			return Paths{}, fmt.Errorf("HOME is required for launchd scheduler paths")
		}
		return Paths{PlistFile: filepath.Join(home, "Library", "LaunchAgents", label+".plist")}, nil
	default:
		return Paths{}, ErrUnsupportedPlatform
	}
}

func (m Manager) paths() (Paths, error) {
	return resolvePaths(m.OS, m.Home, m.XDGConfigHome, m.unitName(), m.label())
}
func (m Manager) unitName() string {
	if m.UnitName != "" {
		return m.UnitName
	}
	return defaultUnitName
}
func (m Manager) timerUnit() string { return m.unitName() + ".timer" }
func (m Manager) label() string {
	if m.UnitName != "" {
		return defaultLabel + "." + m.UnitName
	}
	return defaultLabel
}
func (m Manager) runner() executor.Runner {
	if m.Runner != nil {
		return m.Runner
	}
	return executor.RealRunner{}
}
func (m Manager) commandEnv() []string {
	if m.OS == OSLinux && m.XDGConfigHome != "" {
		return append(os.Environ(), "XDG_CONFIG_HOME="+m.XDGConfigHome)
	}
	return nil
}

func (m Manager) installed(paths Paths) (bool, string, error) {
	switch m.OS {
	case OSLinux:
		if _, err := os.Stat(paths.ServiceFile); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return false, "scheduler service file not installed", nil
			}
			return false, "", err
		}
		if _, err := os.Stat(paths.TimerFile); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return false, "scheduler timer file not installed", nil
			}
			return false, "", err
		}
		return true, "scheduler unit files installed", nil
	case OSDarwin:
		if _, err := os.Stat(paths.PlistFile); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return false, "scheduler launchd plist not installed", nil
			}
			return false, "", err
		}
		return true, "scheduler launchd plist installed", nil
	default:
		return false, "", ErrUnsupportedPlatform
	}
}

func formatSystemdDuration(d time.Duration) string {
	seconds := int64(d.Round(time.Second) / time.Second)
	if seconds <= 0 {
		seconds = 1
	}
	return strconv.FormatInt(seconds, 10) + "s"
}

func systemdToken(value string) string {
	if value == "" {
		return value
	}
	if strings.ContainsAny(value, " \t\"'\\") {
		return strconv.Quote(value)
	}
	return value
}

func systemdEnvValue(value string) string {
	if value == "" {
		return value
	}
	return strconv.Quote(value)
}

func xmlEscape(value string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(value))
	return b.String()
}
