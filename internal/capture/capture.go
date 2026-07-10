// Package capture implements local Evidence Capture: deterministic bottom-region
// stripping, local redaction, explicit preview, and atomic user-only saves.
//
// This package is intentionally offline-only. It must not import net/http,
// net/rpc, or any other network package: Evidence Capture is local-only and is
// never uploaded.
package capture

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const previewBanner = "Preview: bottom detection region with local redactions applied"

var (
	secretKeyValueRE = regexp.MustCompile(`(?im)\b([A-Za-z0-9_.-]*(?:token|password|secret|api[_-]?key|credential|auth|cookie)[A-Za-z0-9_.-]*)(\s*[:=]\s*)([^\r\n]+)`)
	openAISecretRE   = regexp.MustCompile(`sk-[A-Za-z0-9]{20,}`)
	githubSecretRE   = regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{20,}`)
	awsAccessKeyRE   = regexp.MustCompile(`AKIA[0-9A-Z]{16}`)
	bearerTokenRE    = regexp.MustCompile(`(?i)\b(Bearer\s+)([^\s,;]+)`)
	emailRE          = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	safeTargetRE     = regexp.MustCompile(`[^A-Za-z0-9._-]`)
)

// ErrNotConfirmed is returned when a caller attempts to save without explicit
// user confirmation.
var ErrNotConfirmed = errors.New("capture not confirmed")

// Preview is the redacted evidence a caller may show to a user before saving.
type Preview struct {
	Target   string
	Redacted string
	Warnings []string
}

// Result describes a completed local capture save.
type Result struct {
	Path     string
	Uploaded bool
	Warnings []string
}

// Strip deterministically removes ANSI escape sequences and C0 control bytes
// from raw bottom-region text. Newline and tab are preserved.
func Strip(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))

	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if ch == 0x1b {
			if i+1 >= len(raw) {
				continue
			}
			switch raw[i+1] {
			case '[':
				i += 2
				for i < len(raw) {
					if raw[i] >= 0x40 && raw[i] <= 0x7e {
						break
					}
					i++
				}
			case ']':
				i += 2
				for i < len(raw) {
					if raw[i] == 0x07 {
						break
					}
					if raw[i] == 0x1b && i+1 < len(raw) && raw[i+1] == '\\' {
						i++
						break
					}
					i++
				}
			default:
				// Unknown escape sequence: drop the ESC byte only, then continue
				// scanning bytes deterministically.
			}
			continue
		}
		if ch < 0x20 && ch != '\n' && ch != '\t' {
			continue
		}
		b.WriteByte(ch)
	}

	return b.String()
}

// Redact applies deterministic local redaction rules to stripped bottom-region
// text. Sensitive field names remain visible; sensitive values do not.
func Redact(stripped string) (redacted string, warnings []string) {
	redacted = stripped
	if !utf8.ValidString(redacted) {
		redacted = strings.ToValidUTF8(redacted, "\uFFFD")
		warnings = append(warnings, "input contained invalid UTF-8; replaced with U+FFFD")
	}

	redacted = secretKeyValueRE.ReplaceAllStringFunc(redacted, func(match string) string {
		parts := secretKeyValueRE.FindStringSubmatch(match)
		if len(parts) != 4 {
			return match
		}
		value := parts[3]
		if bearer := bearerTokenRE.FindStringSubmatch(value); len(bearer) == 3 && strings.HasPrefix(value, bearer[0]) {
			return parts[1] + parts[2] + bearer[1] + "[redacted]"
		}
		return parts[1] + parts[2] + "[redacted]"
	})
	redacted = bearerTokenRE.ReplaceAllString(redacted, `${1}[redacted]`)
	redacted = openAISecretRE.ReplaceAllString(redacted, "[redacted]")
	redacted = githubSecretRE.ReplaceAllString(redacted, "[redacted]")
	redacted = awsAccessKeyRE.ReplaceAllString(redacted, "[redacted]")
	redacted = emailRE.ReplaceAllString(redacted, "[redacted-email]")
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		redacted = strings.ReplaceAll(redacted, home, "~")
	}

	return redacted, warnings
}

// NewPreview strips and redacts a raw bottom-region capture for mandatory user
// preview before saving.
func NewPreview(target, bottomRegion string) Preview {
	redacted, warnings := Redact(Strip(bottomRegion))
	return Preview{Target: target, Redacted: redacted, Warnings: warnings}
}

// Banner returns the fixed human preview banner from the CLI contract.
func (p Preview) Banner() string {
	return previewBanner
}

// Save atomically writes a confirmed local capture with user-only permissions.
func Save(dir string, preview Preview, confirmed bool, now time.Time) (Result, error) {
	if !confirmed {
		return Result{}, ErrNotConfirmed
	}
	if dir == "" {
		return Result{}, fmt.Errorf("capture directory is required")
	}
	if preview.Target == "" {
		return Result{}, fmt.Errorf("capture target is required")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Result{}, fmt.Errorf("create capture directory: %w", err)
	}

	timestamp := strings.ReplaceAll(now.Format(time.RFC3339), ":", "-")
	filename := fmt.Sprintf("%s-%s.txt", safeTargetRE.ReplaceAllString(preview.Target, "_"), timestamp)
	finalPath := filepath.Join(dir, filename)

	tmp, err := os.CreateTemp(dir, ".capture-*")
	if err != nil {
		return Result{}, fmt.Errorf("create capture temp file: %w", err)
	}
	tmpPath := tmp.Name()
	removeTemp := true
	defer func() {
		if removeTemp {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := os.Chmod(tmpPath, 0o600); err != nil {
		_ = tmp.Close()
		return Result{}, fmt.Errorf("chmod capture temp file: %w", err)
	}
	if _, err := tmp.WriteString(preview.Redacted); err != nil {
		_ = tmp.Close()
		return Result{}, fmt.Errorf("write capture temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return Result{}, fmt.Errorf("sync capture temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return Result{}, fmt.Errorf("close capture temp file: %w", err)
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		return Result{}, fmt.Errorf("rename capture temp file: %w", err)
	}
	removeTemp = false

	warnings := append([]string(nil), preview.Warnings...)
	return Result{Path: finalPath, Uploaded: false, Warnings: warnings}, nil
}
