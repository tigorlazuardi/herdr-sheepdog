package release

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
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

func TestVerifyChecksumContract(t *testing.T) {
	payload := "release binary"
	sum := sha256.Sum256([]byte(payload))
	manifest := fmt.Sprintf("%s  dist/sheepdog_linux_amd64\n", hex.EncodeToString(sum[:]))
	checksums, err := ParseChecksums(strings.NewReader(manifest))
	if err != nil {
		t.Fatalf("ParseChecksums: %v", err)
	}
	if err := VerifyChecksum(strings.NewReader(payload), "dist/sheepdog_linux_amd64", checksums); err != nil {
		t.Fatalf("VerifyChecksum accept: %v", err)
	}
	wantErr(t, VerifyChecksum(strings.NewReader("tampered"), "dist/sheepdog_linux_amd64", checksums), "checksum mismatch")
	wantErr(t, VerifyChecksum(strings.NewReader(payload), "dist/sheepdog_darwin_amd64", checksums), "missing checksum")
}

func TestParseChecksumsFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name string
		text string
		want string
	}{
		{name: "malformed", text: "not enough fields\n", want: "malformed"},
		{name: "not sha256", text: "abc  dist/sheepdog\n", want: "not SHA256"},
		{name: "empty", text: "\n", want: "empty"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseChecksums(strings.NewReader(tc.text))
			wantErr(t, err, tc.want)
		})
	}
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
