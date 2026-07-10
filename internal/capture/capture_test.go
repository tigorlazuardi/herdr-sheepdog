package capture

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestStrip(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "ansi color cursor and carriage return",
			raw:  "\x1b[2K\x1b[1;32mworking\x1b[0m\r\n",
			want: "working\n",
		},
		{
			name: "osc title",
			raw:  "before\x1b]0;secret title\x07after",
			want: "beforeafter",
		},
		{
			name: "literal escape spelling near miss",
			raw:  `literal text contains \x1b[31m but no escape byte`,
			want: `literal text contains \x1b[31m but no escape byte`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Strip(tt.raw); got != tt.want {
				t.Fatalf("Strip() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRedactPositiveFixtures(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "api key value keeps key visible",
			input: "api_key=sk-abcdefghijklmnopqrstuvwxyz123456",
			want:  "api_key=[redacted]",
		},
		{
			name:  "password colon value",
			input: "password: hunter2",
			want:  "password: [redacted]",
		},
		{
			name:  "authorization bearer keeps scheme visible",
			input: "Authorization: Bearer ghp_abcdEFGH1234567890abcdEFGH1234567890",
			want:  "Authorization: Bearer [redacted]",
		},
		{
			name:  "email address",
			input: "contact me@example.com now",
			want:  "contact [redacted-email] now",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, warnings := Redact(tt.input)
			if len(warnings) != 0 {
				t.Fatalf("warnings = %v, want none", warnings)
			}
			if got != tt.want {
				t.Fatalf("Redact() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRedactHomeDirectory(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skipf("os.UserHomeDir() unavailable: %v", err)
	}

	got, warnings := Redact("path: " + filepath.Join(home, "project", "file.txt"))
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v, want none", warnings)
	}
	want := "path: " + filepath.Join("~", "project", "file.txt")
	if got != want {
		t.Fatalf("Redact() = %q, want %q", got, want)
	}
}

func TestRedactNearMissFixtures(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{
			name:  "password prose without value pair",
			input: "the password field is required",
		},
		{
			name:  "token prose without value pair",
			input: "the token bucket algorithm is documented",
		},
		{
			name:  "at sign without valid tld",
			input: "look at user@example in docs",
		},
		{
			name:  "random long alphanumeric",
			input: "abcdefghijklmnopqrstuvwxyz1234567890abcdef",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, warnings := Redact(tt.input)
			if len(warnings) != 0 {
				t.Fatalf("warnings = %v, want none", warnings)
			}
			if got != tt.input {
				t.Fatalf("Redact() = %q, want unchanged %q", got, tt.input)
			}
		})
	}
}

func TestRedactInvalidUTF8Warning(t *testing.T) {
	got, warnings := Redact(string([]byte{0xff, 0xfe, 'o', 'k'}))
	if len(warnings) != 1 {
		t.Fatalf("warnings = %v, want one warning", warnings)
	}
	if !strings.Contains(warnings[0], "invalid UTF-8") {
		t.Fatalf("warning = %q, want invalid UTF-8", warnings[0])
	}
	if !utf8.ValidString(got) {
		t.Fatalf("Redact() output is not valid UTF-8: %q", got)
	}
}

func TestNewPreviewAndBanner(t *testing.T) {
	preview := NewPreview("codex", "\x1b[1;32mapi_key=sk-abcdefghijklmnopqrstuvwxyz123456\x1b[0m")
	if got := preview.Banner(); got != "Preview: bottom detection region with local redactions applied" {
		t.Fatalf("Banner() = %q", got)
	}
	if preview.Redacted != "api_key=[redacted]" {
		t.Fatalf("Preview.Redacted = %q, want stripped and redacted", preview.Redacted)
	}

	other := NewPreview("codex", "different content")
	if other.Banner() != preview.Banner() {
		t.Fatalf("Banner changed based on content: %q vs %q", other.Banner(), preview.Banner())
	}
}

func TestSaveFailClosedWithoutConfirmation(t *testing.T) {
	dir := t.TempDir()
	preview := NewPreview("codex", "safe content")

	result, err := Save(dir, preview, false, time.Date(2026, 7, 10, 1, 2, 3, 0, time.UTC))
	if !errors.Is(err, ErrNotConfirmed) {
		t.Fatalf("Save() error = %v, want ErrNotConfirmed", err)
	}
	if result.Path != "" || result.Uploaded || len(result.Warnings) != 0 {
		t.Fatalf("Save() result = %#v, want zero", result)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("entries = %v, want no files", entries)
	}
}

func TestSaveSuccess(t *testing.T) {
	dir := t.TempDir()
	preview := Preview{Target: "codex:like/agent", Redacted: "safe content", Warnings: []string{"warning one"}}
	now := time.Date(2026, 7, 10, 1, 2, 3, 0, time.UTC)

	result, err := Save(dir, preview, true, now)
	if err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	if result.Uploaded {
		t.Fatal("Result.Uploaded = true, want false")
	}
	if len(result.Warnings) != 1 || result.Warnings[0] != "warning one" {
		t.Fatalf("Result.Warnings = %v", result.Warnings)
	}
	if strings.Contains(filepath.Base(result.Path), ":") {
		t.Fatalf("filename contains raw colon: %q", filepath.Base(result.Path))
	}
	if !strings.Contains(filepath.Base(result.Path), "codex_like_agent") {
		t.Fatalf("filename = %q, want sanitized target", filepath.Base(result.Path))
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want exactly one final file", len(entries))
	}
	if strings.HasPrefix(entries[0].Name(), ".capture-") {
		t.Fatalf("leftover temp file: %q", entries[0].Name())
	}
	info, err := os.Stat(result.Path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("mode = %v, want 0600", got)
	}
	content, err := os.ReadFile(result.Path)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != preview.Redacted {
		t.Fatalf("content = %q, want %q", string(content), preview.Redacted)
	}
}

func TestCaptureSourceDoesNotImportNetworkPackages(t *testing.T) {
	data, err := os.ReadFile("capture.go")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(data), "\n")
	limit := 30
	if len(lines) < limit {
		limit = len(lines)
	}
	importPrefix := strings.Join(lines[:limit], "\n")
	for _, disallowed := range []string{"\"net/http\"", "\"net/rpc\""} {
		if strings.Contains(importPrefix, disallowed) {
			t.Fatalf("capture.go imports disallowed network package %s", disallowed)
		}
	}
}
