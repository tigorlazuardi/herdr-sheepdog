package platform

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/testkit/executor"
)

func TestBuildDefinitions(t *testing.T) {
	cfg := ServiceConfig{BinaryPath: "/tmp/sheepdog", ConfigDir: "/tmp/config", StateDir: "/tmp/state", Interval: 5 * time.Minute}

	service, err := BuildSystemdService(cfg)
	if err != nil {
		t.Fatalf("BuildSystemdService: %v", err)
	}
	for _, want := range []string{"[Service]", "Type=oneshot", "ExecStart=/tmp/sheepdog check-now", "Environment=HERDR_PLUGIN_CONFIG_DIR=\"/tmp/config\"", "Environment=HERDR_PLUGIN_STATE_DIR=\"/tmp/state\""} {
		if !strings.Contains(service, want) {
			t.Fatalf("systemd service missing %q:\n%s", want, service)
		}
	}
	if strings.Contains(service, "/bin/sh") || strings.Contains(service, "sh -c") {
		t.Fatalf("systemd service uses shell: %s", service)
	}

	timer, err := BuildSystemdTimer(cfg)
	if err != nil {
		t.Fatalf("BuildSystemdTimer: %v", err)
	}
	for _, want := range []string{"[Timer]", "OnBootSec=300s", "OnUnitActiveSec=300s", "Persistent=true", "[Install]", "WantedBy=timers.target"} {
		if !strings.Contains(timer, want) {
			t.Fatalf("systemd timer missing %q:\n%s", want, timer)
		}
	}

	plist, err := BuildLaunchdPlist(cfg)
	if err != nil {
		t.Fatalf("BuildLaunchdPlist: %v", err)
	}
	for _, want := range []string{"<?xml version=\"1.0\"", "<!DOCTYPE plist", "<plist version=\"1.0\">", "<key>ProgramArguments</key>", "<array>", "<string>/tmp/sheepdog</string>", "<string>check-now</string>", "<key>EnvironmentVariables</key>", "<key>StartInterval</key>", "<integer>300</integer>", "com.herdr.sheepdog.reconcile"} {
		if !strings.Contains(plist, want) {
			t.Fatalf("launchd plist missing %q:\n%s", want, plist)
		}
	}
	if strings.Contains(plist, "<key>Program</key>") || strings.Contains(plist, "/bin/sh") {
		t.Fatalf("launchd plist uses shell/program string: %s", plist)
	}
}

func TestBuildDefinitionsRejectInvalidConfig(t *testing.T) {
	valid := ServiceConfig{BinaryPath: "/tmp/sheepdog", ConfigDir: "/tmp/config", StateDir: "/tmp/state", Interval: time.Minute}
	tests := []struct {
		name string
		cfg  ServiceConfig
	}{
		{name: "empty binary", cfg: ServiceConfig{ConfigDir: valid.ConfigDir, StateDir: valid.StateDir, Interval: valid.Interval}},
		{name: "zero interval", cfg: ServiceConfig{BinaryPath: valid.BinaryPath, ConfigDir: valid.ConfigDir, StateDir: valid.StateDir}},
		{name: "binary newline", cfg: ServiceConfig{BinaryPath: "/tmp/sheepdog\nExecStart=/bin/false", ConfigDir: valid.ConfigDir, StateDir: valid.StateDir, Interval: valid.Interval}},
		{name: "config newline", cfg: ServiceConfig{BinaryPath: valid.BinaryPath, ConfigDir: "/tmp/config\nBAD=1", StateDir: valid.StateDir, Interval: valid.Interval}},
		{name: "state newline", cfg: ServiceConfig{BinaryPath: valid.BinaryPath, ConfigDir: valid.ConfigDir, StateDir: "/tmp/state\nBAD=1", Interval: valid.Interval}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := BuildSystemdService(tt.cfg); err == nil {
				t.Fatalf("BuildSystemdService unexpectedly succeeded")
			}
			if _, err := BuildSystemdTimer(tt.cfg); err == nil {
				t.Fatalf("BuildSystemdTimer unexpectedly succeeded")
			}
			if _, err := BuildLaunchdPlist(tt.cfg); err == nil {
				t.Fatalf("BuildLaunchdPlist unexpectedly succeeded")
			}
		})
	}
}

func TestResolvePaths(t *testing.T) {
	tests := []struct {
		name    string
		osName  OS
		home    string
		xdg     string
		service string
		timer   string
		plist   string
		wantErr bool
	}{
		{name: "linux xdg", osName: OSLinux, home: "/home/me", xdg: "/xdg", service: "/xdg/systemd/user/sheepdog-reconcile.service", timer: "/xdg/systemd/user/sheepdog-reconcile.timer"},
		{name: "linux home fallback", osName: OSLinux, home: "/home/me", service: "/home/me/.config/systemd/user/sheepdog-reconcile.service", timer: "/home/me/.config/systemd/user/sheepdog-reconcile.timer"},
		{name: "darwin", osName: OSDarwin, home: "/Users/me", plist: "/Users/me/Library/LaunchAgents/com.herdr.sheepdog.reconcile.plist"},
		{name: "linux missing", osName: OSLinux, wantErr: true},
		{name: "darwin missing", osName: OSDarwin, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			paths, err := ResolvePaths(tt.osName, tt.home, tt.xdg)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("ResolvePaths unexpectedly succeeded")
				}
				return
			}
			if err != nil {
				t.Fatalf("ResolvePaths: %v", err)
			}
			if paths.ServiceFile != filepath.FromSlash(tt.service) || paths.TimerFile != filepath.FromSlash(tt.timer) || paths.PlistFile != filepath.FromSlash(tt.plist) {
				t.Fatalf("paths = %+v", paths)
			}
		})
	}
}

func TestManagerLinuxSetupStatusRemove(t *testing.T) {
	home := t.TempDir()
	xdg := filepath.Join(home, "xdg")
	runner := &executor.FakeRunner{Results: []executor.Result{{}, {}, {}, {}, {Stdout: "active\n", ExitCode: 0}, {}}}
	m := Manager{Runner: runner, OS: OSLinux, Home: home, XDGConfigHome: xdg}
	cfg := ServiceConfig{BinaryPath: "/tmp/sheepdog", ConfigDir: "/tmp/config", StateDir: "/tmp/state", Interval: time.Minute}

	preview, err := m.Setup(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Setup first: %v", err)
	}
	if len(preview.Files) != 2 {
		t.Fatalf("preview files = %d, want 2", len(preview.Files))
	}
	if _, err := m.Setup(context.Background(), cfg); err != nil {
		t.Fatalf("Setup second: %v", err)
	}
	paths, err := ResolvePaths(OSLinux, home, xdg)
	if err != nil {
		t.Fatal(err)
	}
	assertFileContainsMode(t, paths.ServiceFile, "ExecStart=/tmp/sheepdog check-now", 0o644)
	assertFileContainsMode(t, paths.TimerFile, "Persistent=true", 0o644)

	status, err := m.Status(context.Background())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if !status.Installed || !status.Active {
		t.Fatalf("status = %+v", status)
	}
	if _, err := m.Remove(context.Background()); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := os.Stat(paths.ServiceFile); !os.IsNotExist(err) {
		t.Fatalf("service still exists or stat failed: %v", err)
	}
	assertArgvSafe(t, runner.Calls)
}

func TestManagerStatusNoFilesDoesNotShellOut(t *testing.T) {
	runner := &executor.FakeRunner{}
	m := Manager{Runner: runner, OS: OSLinux, Home: t.TempDir()}
	status, err := m.Status(context.Background())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if status.Installed || status.Active {
		t.Fatalf("status = %+v", status)
	}
	if len(runner.Calls) != 0 {
		t.Fatalf("runner calls = %+v, want none", runner.Calls)
	}
}

func TestManagerRemoveNothingInstalledSucceeds(t *testing.T) {
	runner := &executor.FakeRunner{}
	m := Manager{Runner: runner, OS: OSLinux, Home: t.TempDir()}
	if _, err := m.Remove(context.Background()); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	assertArgvSafe(t, runner.Calls)
}

func TestNativeSystemdSmoke(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("native systemd smoke requires linux")
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		t.Skip("native systemd smoke requires systemctl")
	}
	xdg := os.Getenv("XDG_RUNTIME_DIR")
	if xdg == "" {
		t.Skip("native systemd smoke requires XDG_RUNTIME_DIR user session")
	}
	home := t.TempDir()
	unitName := "sheepdog-reconcile-test-" + strings.NewReplacer("/", "-", "_", "-").Replace(t.Name())
	m := Manager{Runner: executor.RealRunner{}, OS: OSLinux, Home: home, XDGConfigHome: xdg, UnitName: unitName}
	cfg := ServiceConfig{BinaryPath: "/bin/true", ConfigDir: filepath.Join(home, "config"), StateDir: filepath.Join(home, "state"), Interval: time.Hour}
	t.Cleanup(func() { _, _ = m.Remove(context.Background()) })

	if _, err := m.Setup(context.Background(), cfg); err != nil {
		t.Skipf("native systemd smoke unavailable during setup: %v", err)
	}
	status, err := m.Status(context.Background())
	if err != nil {
		t.Skipf("native systemd smoke unavailable during status: %v", err)
	}
	t.Logf("status after setup = %+v", status)
	if !status.Installed || !status.Active {
		t.Fatalf("status after setup = %+v, want Installed=true and Active=true", status)
	}
	if _, err := m.Remove(context.Background()); err != nil {
		t.Skipf("native systemd smoke unavailable during remove: %v", err)
	}
	status, err = m.Status(context.Background())
	if err != nil {
		t.Fatalf("status after remove: %v", err)
	}
	if status.Installed {
		t.Fatalf("status after remove = %+v, want Installed=false", status)
	}
}

func assertFileContainsMode(t *testing.T, path, want string, mode os.FileMode) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if !strings.Contains(string(b), want) {
		t.Fatalf("%s missing %q:\n%s", path, want, b)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if got := info.Mode().Perm(); got != mode {
		t.Fatalf("mode %s = %o, want %o", path, got, mode)
	}
}

func assertArgvSafe(t *testing.T, calls []executor.Command) {
	t.Helper()
	for _, call := range calls {
		if call.Path == "" || strings.ContainsAny(call.Path, ";|&`") || strings.Contains(call.Path, "$(") || strings.ContainsAny(call.Path, " \t\n") {
			t.Fatalf("unsafe command path: %+v", call)
		}
		for _, arg := range call.Args {
			if strings.ContainsAny(arg, ";|&`\n\t") || strings.Contains(arg, "$(") {
				t.Fatalf("unsafe arg in %+v", call)
			}
			if strings.Contains(arg, " ") && strings.HasPrefix(arg, "systemctl ") {
				t.Fatalf("concatenated shell command in %+v", call)
			}
		}
	}
}
