package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/plugin"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/release"
)

var targets = []release.Target{
	{GOOS: "linux", GOARCH: "amd64"},
	{GOOS: "linux", GOARCH: "arm64"},
	{GOOS: "darwin", GOARCH: "amd64"},
	{GOOS: "darwin", GOARCH: "arm64"},
}

func main() {
	var sbomTool string
	var writeBaseline string
	flag.StringVar(&sbomTool, "sbom-tool", "cyclonedx-gomod", "path to cyclonedx-gomod")
	flag.StringVar(&writeBaseline, "write-baseline", "", "write computed sizes to this baseline JSON path")
	flag.Parse()

	if err := run(context.Background(), sbomTool, writeBaseline); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, sbomTool, writeBaseline string) error {
	manifest, err := loadManifest("internal/plugin/manifest.json")
	if err != nil {
		return err
	}
	if err := checkGitTag(ctx, manifest.Version); err != nil {
		return err
	}
	if err := os.RemoveAll("dist"); err != nil {
		return fmt.Errorf("clean dist: %w", err)
	}
	if err := os.MkdirAll("dist", 0o755); err != nil {
		return fmt.Errorf("create dist: %w", err)
	}

	actual := release.Baseline{}
	var artifacts []string
	for _, target := range targets {
		name := fmt.Sprintf("sheepdog_%s_%s", target.GOOS, target.GOARCH)
		path := filepath.Join("dist", name)
		if err := build(ctx, target, manifest.Version, path); err != nil {
			return err
		}
		gzPath, gzSize, err := gzipFile(path)
		if err != nil {
			return err
		}
		rawInfo, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("stat %s: %w", path, err)
		}
		actual[target.Key()] = release.Size{RawBytes: rawInfo.Size(), GzipBytes: gzSize}
		artifacts = append(artifacts, path, gzPath)
	}
	if err := checkHostBinary(ctx, manifest.Version); err != nil {
		return err
	}
	if err := writeChecksums("dist/checksums.txt", artifacts); err != nil {
		return err
	}
	if err := writeSBOM(ctx, sbomTool); err != nil {
		return err
	}
	if err := validateWorkflow(".github/workflows/release.yml"); err != nil {
		return err
	}
	if writeBaseline != "" {
		if err := writeBaselineFile(writeBaseline, actual); err != nil {
			return err
		}
	} else {
		file, err := os.Open("release/baseline-sizes.json")
		if err != nil {
			return fmt.Errorf("open baseline: %w", err)
		}
		baseline, err := release.LoadBaseline(file)
		closeErr := file.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return fmt.Errorf("close baseline: %w", closeErr)
		}
		if err := release.CheckSizes(actual, baseline); err != nil {
			return err
		}
	}
	for _, target := range targets {
		size := actual[target.Key()]
		fmt.Printf("%s raw=%d gzip=%d\n", target.Key(), size.RawBytes, size.GzipBytes)
	}
	fmt.Println("release-check passed")
	return nil
}

func loadManifest(path string) (plugin.Manifest, error) {
	file, err := os.Open(path)
	if err != nil {
		return plugin.Manifest{}, fmt.Errorf("open manifest: %w", err)
	}
	defer func() { _ = file.Close() }()
	manifest, err := plugin.Parse(file)
	if err != nil {
		return plugin.Manifest{}, err
	}
	if err := plugin.Validate(manifest); err != nil {
		return plugin.Manifest{}, err
	}
	return manifest, nil
}

func checkGitTag(ctx context.Context, version string) error {
	out, err := exec.CommandContext(ctx, "git", "describe", "--tags", "--exact-match", "HEAD").Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return release.CheckVersion(version, version, "", false)
		}
		return fmt.Errorf("read exact git tag: %w", err)
	}
	return release.CheckVersion(version, version, strings.TrimSpace(string(out)), true)
}

func build(ctx context.Context, target release.Target, version, output string) error {
	args := []string{"build", "-trimpath", "-ldflags", "-s -w -X github.com/tigorlazuardi/herdr-sheepdog/internal/version.Version=" + version, "-o", output, "./cmd/sheepdog"}
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+target.GOOS, "GOARCH="+target.GOARCH)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("build %s: %w", target.Key(), err)
	}
	return nil
}

func checkHostBinary(ctx context.Context, version string) error {
	path := filepath.Join("dist", fmt.Sprintf("sheepdog_%s_%s", runtime.GOOS, runtime.GOARCH))
	out, err := exec.CommandContext(ctx, path, "version").Output()
	if err != nil {
		return fmt.Errorf("run host binary version: %w", err)
	}
	got := strings.TrimSpace(string(out))
	return release.CheckVersion(version, got, "", false)
}

func gzipFile(path string) (string, int64, error) {
	in, err := os.Open(path)
	if err != nil {
		return "", 0, fmt.Errorf("open %s: %w", path, err)
	}
	defer func() { _ = in.Close() }()
	gzPath := path + ".gz"
	out, err := os.Create(gzPath)
	if err != nil {
		return "", 0, fmt.Errorf("create %s: %w", gzPath, err)
	}
	zw, err := gzip.NewWriterLevel(out, gzip.BestCompression)
	if err != nil {
		_ = out.Close()
		return "", 0, fmt.Errorf("create gzip writer: %w", err)
	}
	_, copyErr := io.Copy(zw, in)
	closeGzipErr := zw.Close()
	closeErr := out.Close()
	if copyErr != nil {
		return "", 0, fmt.Errorf("gzip %s: %w", path, copyErr)
	}
	if closeGzipErr != nil {
		return "", 0, fmt.Errorf("finish gzip %s: %w", path, closeGzipErr)
	}
	if closeErr != nil {
		return "", 0, fmt.Errorf("close %s: %w", gzPath, closeErr)
	}
	info, err := os.Stat(gzPath)
	if err != nil {
		return "", 0, fmt.Errorf("stat %s: %w", gzPath, err)
	}
	return gzPath, info.Size(), nil
}

func writeChecksums(path string, artifacts []string) error {
	sort.Strings(artifacts)
	var buf bytes.Buffer
	for _, artifact := range artifacts {
		data, err := os.ReadFile(artifact)
		if err != nil {
			return fmt.Errorf("read %s: %w", artifact, err)
		}
		sum := sha256.Sum256(data)
		fmt.Fprintf(&buf, "%s  %s\n", hex.EncodeToString(sum[:]), filepath.ToSlash(artifact))
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func writeSBOM(ctx context.Context, tool string) error {
	path := filepath.Join("dist", "sbom.cdx.json")
	cmd := exec.CommandContext(ctx, tool, "mod", "-json", "-output", path, ".")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("generate SBOM: %w", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read SBOM: %w", err)
	}
	var doc struct {
		BOMFormat string `json:"bomFormat"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("parse SBOM JSON: %w", err)
	}
	if doc.BOMFormat != "CycloneDX" {
		return fmt.Errorf("SBOM bomFormat = %q, want CycloneDX", doc.BOMFormat)
	}
	return nil
}

func validateWorkflow(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read release workflow: %w", err)
	}
	var node yaml.Node
	if err := yaml.Unmarshal(data, &node); err != nil {
		return fmt.Errorf("release workflow YAML is invalid: %w", err)
	}
	text := strings.Split(string(data), "\n")
	uses := 0
	for i, line := range text {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "uses:") {
			continue
		}
		uses++
		ref := strings.TrimSpace(strings.TrimPrefix(trimmed, "uses:"))
		ref = strings.Trim(ref, "'\"")
		at := strings.LastIndex(ref, "@")
		if at < 0 || at == len(ref)-1 {
			return fmt.Errorf("%s:%d uses action without ref: %s", path, i+1, ref)
		}
		version := ref[at+1:]
		switch version {
		case "main", "master", "latest", "HEAD":
			return fmt.Errorf("%s:%d uses unpinned action ref %q", path, i+1, version)
		}
	}
	if uses == 0 {
		return fmt.Errorf("%s contains no uses entries", path)
	}
	for _, want := range []string{"id-token: write", "attestations: write", "actions/attest-build-provenance@", "dist/checksums.txt"} {
		if !strings.Contains(string(data), want) {
			return fmt.Errorf("%s missing %q", path, want)
		}
	}
	return nil
}

func writeBaselineFile(path string, sizes release.Baseline) error {
	data, err := json.MarshalIndent(sizes, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return err
	}
	fmt.Printf("wrote %s at %s\n", path, time.Now().Format(time.RFC3339))
	return nil
}
