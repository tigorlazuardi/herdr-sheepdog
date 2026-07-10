package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type module struct {
	Path    string
	Version string
	Main    bool
	Dir     string
}

type notice struct {
	Module  string
	Version string
	License string
	File    string
}

var incompatible = []string{"AGPL", "GPL", "LGPL"}

func main() {
	var writePath, govulncheck string
	flag.StringVar(&writePath, "write", "THIRD_PARTY_NOTICES.md", "write generated notices to this path")
	flag.StringVar(&govulncheck, "govulncheck", ".tmp/bin/govulncheck", "path to govulncheck")
	flag.Parse()
	if err := run(writePath, govulncheck); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(writePath, govulncheck string) error {
	if err := requirePinnedToolchain("go.mod", ".github/workflows/ci.yml", "1.26.5"); err != nil {
		return err
	}
	if err := execGo("mod", "verify"); err != nil {
		return err
	}
	if err := execCommand(govulncheck, "./..."); err != nil {
		return err
	}
	if err := execGo("mod", "download", "all"); err != nil {
		return err
	}
	mods, err := listModules()
	if err != nil {
		return err
	}
	notices, err := auditLicenses(mods)
	if err != nil {
		return err
	}
	data := render(notices)
	if writePath != "" {
		if err := os.WriteFile(writePath, data, 0o644); err != nil {
			return fmt.Errorf("write notices: %w", err)
		}
	}
	fmt.Printf("license audit passed: %d modules, no blocked licenses\n", len(notices))
	return nil
}

func requireToolchain(path, want string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read go.mod: %w", err)
	}
	if !strings.Contains(string(data), "\ntoolchain "+want+"\n") {
		return fmt.Errorf("go.mod must pin toolchain %s", want)
	}
	return nil
}

func requirePinnedToolchain(goMod, ciPath, version string) error {
	if err := requireToolchain(goMod, "go"+version); err != nil {
		return err
	}
	data, err := os.ReadFile(ciPath)
	if err != nil {
		return fmt.Errorf("read CI workflow: %w", err)
	}
	if !regexp.MustCompile(`go-version:\s*['\"]?` + regexp.QuoteMeta(version) + `['\"]?`).Match(data) {
		return fmt.Errorf("%s must pin go-version %s", ciPath, version)
	}
	return nil
}

func execGo(args ...string) error {
	return execCommand("go", args...)
}

func execCommand(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return nil
}

func listModules() ([]module, error) {
	cmd := exec.Command("go", "list", "-m", "-json", "all")
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return nil, fmt.Errorf("go list -m all: %s", exit.Stderr)
		}
		return nil, fmt.Errorf("go list -m all: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	var mods []module
	for dec.More() {
		var m module
		if err := dec.Decode(&m); err != nil {
			return nil, fmt.Errorf("decode go list module: %w", err)
		}
		if !m.Main {
			mods = append(mods, m)
		}
	}
	return mods, nil
}

func auditLicenses(mods []module) ([]notice, error) {
	var notices []notice
	for _, m := range mods {
		file, data, err := readLicense(m.Dir)
		if err != nil {
			return nil, fmt.Errorf("%s %s: %w", m.Path, m.Version, err)
		}
		license := classifyLicense(data)
		if license == "Unknown" {
			return nil, fmt.Errorf("%s %s: unknown license in %s", m.Path, m.Version, file)
		}
		for _, bad := range incompatible {
			if strings.Contains(license, bad) {
				return nil, fmt.Errorf("%s %s: incompatible license %s", m.Path, m.Version, license)
			}
		}
		notices = append(notices, notice{Module: m.Path, Version: m.Version, License: license, File: filepath.Base(file)})
	}
	sort.Slice(notices, func(i, j int) bool { return notices[i].Module < notices[j].Module })
	return notices, nil
}

func readLicense(dir string) (string, string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", "", fmt.Errorf("read module dir: %w", err)
	}
	var names []string
	for _, e := range entries {
		name := e.Name()
		upper := strings.ToUpper(name)
		if !e.IsDir() && (strings.HasPrefix(upper, "LICENSE") || strings.HasPrefix(upper, "LICENCE") || strings.HasPrefix(upper, "COPYING") || strings.HasPrefix(upper, "NOTICE")) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return "", "", errors.New("missing LICENSE/COPYING/NOTICE file")
	}
	sort.Strings(names)
	var joined strings.Builder
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return "", "", err
		}
		joined.Write(data)
		joined.WriteByte('\n')
	}
	return filepath.Join(dir, names[0]), joined.String(), nil
}

func classifyLicense(text string) string {
	upper := strings.ToUpper(text)
	var found []string
	checks := []struct{ id, needle string }{
		{"MPL-2.0", "MOZILLA PUBLIC LICENSE"},
		{"AGPL", "GNU AFFERO GENERAL PUBLIC LICENSE"},
		{"LGPL", "GNU LESSER GENERAL PUBLIC LICENSE"},
		{"GPL", "GNU GENERAL PUBLIC LICENSE"},
		{"EPL", "ECLIPSE PUBLIC LICENSE"},
		{"CDDL", "COMMON DEVELOPMENT AND DISTRIBUTION LICENSE"},
		{"Apache-2.0", "APACHE LICENSE"},
		{"BSD-3-Clause", "Redistribution and use in source and binary forms"},
		{"MIT", "MIT LICENSE"},
		{"MIT", "Permission is hereby granted, free of charge"},
		{"ISC", "ISC LICENSE"},
		{"ISC", "Permission to use, copy, modify, and/or distribute this software"},
		{"ISC", "Permission to use, copy, modify, and distribute this software"},
	}
	seen := map[string]bool{}
	for _, check := range checks {
		if seen["MPL-2.0"] && (check.id == "AGPL" || check.id == "LGPL" || check.id == "GPL") {
			continue
		}
		if strings.Contains(upper, strings.ToUpper(check.needle)) && !seen[check.id] {
			found = append(found, check.id)
			seen[check.id] = true
		}
	}
	if len(found) == 0 {
		return "Unknown"
	}
	sort.Strings(found)
	return strings.Join(found, ", ")
}

func render(notices []notice) []byte {
	var b strings.Builder
	b.WriteString("# Third-Party Notices\n\n")
	b.WriteString("Generated by `make supply-chain-check` from `go list -m all` and module LICENSE/COPYING/NOTICE files.\n\n")
	b.WriteString("| Module | Version | License | Source file |\n")
	b.WriteString("| --- | --- | --- | --- |\n")
	for _, n := range notices {
		fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", n.Module, n.Version, n.License, n.File)
	}
	return []byte(b.String())
}
