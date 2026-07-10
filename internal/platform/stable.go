package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const StableBinaryName = "sheepdog"

func StableBinaryPath(stateDir string) string {
	return filepath.Join(stateDir, "bin", StableBinaryName)
}

// EnsureStableBinary atomically stages sourcePath's current content into
// stateDir's stable binary location if it differs from what's already staged.
func EnsureStableBinary(ctx context.Context, sourcePath, stateDir string) (path string, changed bool, hash string, err error) {
	if sourcePath == "" {
		return "", false, "", fmt.Errorf("source binary path is required")
	}
	if stateDir == "" {
		return "", false, "", fmt.Errorf("%s is required to stage scheduler binary", EnvStateDir)
	}
	if err := ctx.Err(); err != nil {
		return "", false, "", err
	}

	finalPath := StableBinaryPath(stateDir)
	sourceHash, err := fileSHA256(sourcePath)
	if err != nil {
		return "", false, "", fmt.Errorf("hash source binary %q: %w", sourcePath, err)
	}
	stableHash, err := fileSHA256(finalPath)
	if err == nil && stableHash == sourceHash {
		return finalPath, false, sourceHash, nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", false, "", fmt.Errorf("hash staged scheduler binary %q: %w", finalPath, err)
	}

	binDir := filepath.Dir(finalPath)
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return "", false, "", fmt.Errorf("create stable binary directory %q: %w", binDir, err)
	}

	src, err := os.Open(sourcePath)
	if err != nil {
		return "", false, "", fmt.Errorf("open source binary %q: %w", sourcePath, err)
	}
	defer func() { _ = src.Close() }()

	tmp, err := os.CreateTemp(binDir, ".sheepdog.tmp-*")
	if err != nil {
		return "", false, "", fmt.Errorf("create temporary stable binary in %q: %w", binDir, err)
	}
	tmpPath := tmp.Name()
	renamed := false
	defer func() {
		if !renamed {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := io.Copy(tmp, src); err != nil {
		_ = tmp.Close()
		return "", false, "", fmt.Errorf("copy source binary to temporary stable binary: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", false, "", fmt.Errorf("sync temporary stable binary: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", false, "", fmt.Errorf("close temporary stable binary: %w", err)
	}
	if err := os.Chmod(tmpPath, 0o755); err != nil {
		return "", false, "", fmt.Errorf("chmod temporary stable binary: %w", err)
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		return "", false, "", fmt.Errorf("rename temporary stable binary into place: %w", err)
	}
	renamed = true
	return finalPath, true, sourceHash, nil
}

// DetectDrift reports whether the staged stable binary differs from currentBinaryPath.
func DetectDrift(stateDir, currentBinaryPath string) (drifted bool, stableHash, currentHash string, err error) {
	if stateDir == "" {
		return false, "", "", fmt.Errorf("%s is required to detect scheduler binary drift", EnvStateDir)
	}
	if currentBinaryPath == "" {
		return false, "", "", fmt.Errorf("current binary path is required")
	}
	currentHash, err = fileSHA256(currentBinaryPath)
	if err != nil {
		return false, "", "", fmt.Errorf("hash current binary %q: %w", currentBinaryPath, err)
	}
	stableHash, err = fileSHA256(StableBinaryPath(stateDir))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return true, "", currentHash, nil
		}
		return false, "", "", fmt.Errorf("hash staged scheduler binary %q: %w", StableBinaryPath(stateDir), err)
	}
	return stableHash != currentHash, stableHash, currentHash, nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
