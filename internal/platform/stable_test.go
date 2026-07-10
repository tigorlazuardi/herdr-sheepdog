package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureStableBinaryStagesNoopsAndUpdates(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "state")
	source := filepath.Join(tmp, "source-bin")
	v1 := []byte("binary-content-v1")
	v2 := []byte("binary-content-v2")
	if err := os.WriteFile(source, v1, 0o644); err != nil {
		t.Fatal(err)
	}

	path, changed, hash, err := EnsureStableBinary(ctx, source, stateDir)
	if err != nil {
		t.Fatalf("EnsureStableBinary first: %v", err)
	}
	if path != StableBinaryPath(stateDir) || !changed || hash != sha256Hex(v1) {
		t.Fatalf("first result path=%q changed=%t hash=%q", path, changed, hash)
	}
	assertFileContent(t, path, v1)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&0o111 == 0 {
		t.Fatalf("stable binary mode %o lacks execute bits", info.Mode().Perm())
	}

	if err := os.Chmod(path, 0o750); err != nil {
		t.Fatal(err)
	}
	path, changed, hash, err = EnsureStableBinary(ctx, source, stateDir)
	if err != nil {
		t.Fatalf("EnsureStableBinary second: %v", err)
	}
	if path != StableBinaryPath(stateDir) || changed || hash != sha256Hex(v1) {
		t.Fatalf("second result path=%q changed=%t hash=%q", path, changed, hash)
	}
	info, err = os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o750 {
		t.Fatalf("no-op path rewrote mode to %o, want 750", got)
	}

	if err := os.WriteFile(source, v2, 0o644); err != nil {
		t.Fatal(err)
	}
	path, changed, hash, err = EnsureStableBinary(ctx, source, stateDir)
	if err != nil {
		t.Fatalf("EnsureStableBinary third: %v", err)
	}
	if path != StableBinaryPath(stateDir) || !changed || hash != sha256Hex(v2) {
		t.Fatalf("third result path=%q changed=%t hash=%q", path, changed, hash)
	}
	assertFileContent(t, path, v2)
	assertOnlyStableBinary(t, filepath.Join(stateDir, "bin"))
}

func TestDetectDrift(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "state")
	current := filepath.Join(tmp, "current")
	if err := os.WriteFile(current, []byte("current-content"), 0o755); err != nil {
		t.Fatal(err)
	}

	drifted, stableHash, currentHash, err := DetectDrift(stateDir, current)
	if err != nil {
		t.Fatalf("DetectDrift missing stable: %v", err)
	}
	if !drifted || stableHash != "" || currentHash != sha256Hex([]byte("current-content")) {
		t.Fatalf("missing stable drifted=%t stable=%q current=%q", drifted, stableHash, currentHash)
	}

	if _, changed, _, err := EnsureStableBinary(ctx, current, stateDir); err != nil || !changed {
		t.Fatalf("stage current changed=%t err=%v", changed, err)
	}
	drifted, stableHash, currentHash, err = DetectDrift(stateDir, current)
	if err != nil {
		t.Fatalf("DetectDrift matching: %v", err)
	}
	if drifted || stableHash != currentHash || currentHash != sha256Hex([]byte("current-content")) {
		t.Fatalf("matching drifted=%t stable=%q current=%q", drifted, stableHash, currentHash)
	}

	other := filepath.Join(tmp, "other")
	if err := os.WriteFile(other, []byte("other-content"), 0o755); err != nil {
		t.Fatal(err)
	}
	drifted, stableHash, currentHash, err = DetectDrift(stateDir, other)
	if err != nil {
		t.Fatalf("DetectDrift differing: %v", err)
	}
	if !drifted || stableHash != sha256Hex([]byte("current-content")) || currentHash != sha256Hex([]byte("other-content")) {
		t.Fatalf("differing drifted=%t stable=%q current=%q", drifted, stableHash, currentHash)
	}
}

func TestEnsureStableBinaryFailureDoesNotPanicOrLeaveTemp(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	source := filepath.Join(tmp, "source")
	if err := os.WriteFile(source, []byte("content"), 0o644); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(tmp, "state-file")
	if err := os.WriteFile(stateDir, []byte("not a directory"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, _, _, err := EnsureStableBinary(ctx, source, stateDir); err == nil {
		t.Fatal("EnsureStableBinary unexpectedly succeeded")
	}
	if entries, err := os.ReadDir(tmp); err == nil {
		for _, entry := range entries {
			if entry.Name()[:1] == "." && len(entry.Name()) >= len(".sheepdog.tmp-") && entry.Name()[:len(".sheepdog.tmp-")] == ".sheepdog.tmp-" {
				t.Fatalf("stray temp entry in %s: %s", tmp, entry.Name())
			}
		}
	}
}

func assertFileContent(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if string(got) != string(want) {
		t.Fatalf("content %q = %q, want %q", path, got, want)
	}
}

func assertOnlyStableBinary(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir %s: %v", dir, err)
	}
	if len(entries) != 1 || entries[0].Name() != StableBinaryName {
		t.Fatalf("entries in %s = %+v, want only %s", dir, entries, StableBinaryName)
	}
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
