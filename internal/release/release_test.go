package release

import (
	"errors"
	"strings"
	"testing"
)

func TestCheckSizes(t *testing.T) {
	base := Baseline{"linux/amd64": {RawBytes: 100, GzipBytes: 50}}
	t.Run("accepts under caps and regression limit", func(t *testing.T) {
		if err := CheckSizes(Baseline{"linux/amd64": {RawBytes: 110, GzipBytes: 55}}, base); err != nil {
			t.Fatalf("CheckSizes: %v", err)
		}
	})
	t.Run("rejects absolute raw cap", func(t *testing.T) {
		wantErr(t, CheckSizes(Baseline{"linux/amd64": {RawBytes: MaxRawBytes + 1, GzipBytes: 50}}, base), "raw size")
	})
	t.Run("rejects absolute gzip cap", func(t *testing.T) {
		wantErr(t, CheckSizes(Baseline{"linux/amd64": {RawBytes: 100, GzipBytes: MaxGzipBytes + 1}}, base), "gzip size")
	})
	t.Run("rejects regression growth", func(t *testing.T) {
		wantErr(t, CheckSizes(Baseline{"linux/amd64": {RawBytes: 111, GzipBytes: 50}}, base), "10% growth")
	})
	t.Run("rejects missing baseline entry", func(t *testing.T) {
		wantErr(t, CheckSizes(Baseline{"linux/arm64": {RawBytes: 100, GzipBytes: 50}}, base), "missing baseline entry")
	})
	t.Run("rejects missing built target", func(t *testing.T) {
		wantErr(t, CheckSizes(Baseline{}, base), "missing from build")
	})
}

func TestLoadBaselineRejectsCorruptJSON(t *testing.T) {
	_, err := LoadBaseline(strings.NewReader(`{"linux/amd64":`))
	wantErr(t, err, "decode baseline")
}

func TestCheckVersion(t *testing.T) {
	if err := CheckVersion("1.2.3", "1.2.3", "", false); err != nil {
		t.Fatalf("CheckVersion untagged: %v", err)
	}
	wantErr(t, CheckVersion("1.2.3", "1.2.4", "", false), "does not match")
	wantErr(t, CheckVersion("1.2", "1.2", "", false), "SemVer")
	wantErr(t, CheckVersion("1.2.3", "1.2.3", "v1.2.4", true), "git tag")
}

func wantErr(t *testing.T, err error, contains string) {
	t.Helper()
	if err == nil {
		t.Fatalf("err = nil, want %q", contains)
	}
	if !errors.Is(err, ErrReleaseCheck) {
		t.Fatalf("err = %v, want ErrReleaseCheck", err)
	}
	if !strings.Contains(err.Error(), contains) {
		t.Fatalf("err = %q, want containing %q", err.Error(), contains)
	}
}
