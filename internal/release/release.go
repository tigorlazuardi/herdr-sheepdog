package release

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

const (
	MaxRawBytes        int64 = 35 * 1024 * 1024
	MaxGzipBytes       int64 = 15 * 1024 * 1024
	RegressionPermille int64 = 100
)

var ErrReleaseCheck = errors.New("release check failed")
var semver = regexp.MustCompile(`^\d+\.\d+\.\d+(-[0-9A-Za-z-.]+)?(\+[0-9A-Za-z-.]+)?$`)

type Target struct {
	GOOS   string
	GOARCH string
}

func (t Target) Key() string { return t.GOOS + "/" + t.GOARCH }

type Size struct {
	RawBytes  int64 `json:"raw_bytes"`
	GzipBytes int64 `json:"gzip_bytes"`
}

type Baseline map[string]Size

func LoadBaseline(r io.Reader) (Baseline, error) {
	var b Baseline
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&b); err != nil {
		return nil, fmt.Errorf("%w: decode baseline: %v", ErrReleaseCheck, err)
	}
	if len(b) == 0 {
		return nil, fmt.Errorf("%w: baseline is empty", ErrReleaseCheck)
	}
	for key, size := range b {
		if size.RawBytes <= 0 || size.GzipBytes <= 0 {
			return nil, fmt.Errorf("%w: baseline %s has non-positive size", ErrReleaseCheck, key)
		}
	}
	return b, nil
}

func CheckSizes(actual, baseline Baseline) error {
	for key, size := range actual {
		if size.RawBytes > MaxRawBytes {
			return fmt.Errorf("%w: %s raw size %d exceeds cap %d", ErrReleaseCheck, key, size.RawBytes, MaxRawBytes)
		}
		if size.GzipBytes > MaxGzipBytes {
			return fmt.Errorf("%w: %s gzip size %d exceeds cap %d", ErrReleaseCheck, key, size.GzipBytes, MaxGzipBytes)
		}
		base, ok := baseline[key]
		if !ok {
			return fmt.Errorf("%w: missing baseline entry for %s", ErrReleaseCheck, key)
		}
		if grewMoreThan(size.RawBytes, base.RawBytes) {
			return fmt.Errorf("%w: %s raw size %d exceeds 10%% growth from baseline %d", ErrReleaseCheck, key, size.RawBytes, base.RawBytes)
		}
		if grewMoreThan(size.GzipBytes, base.GzipBytes) {
			return fmt.Errorf("%w: %s gzip size %d exceeds 10%% growth from baseline %d", ErrReleaseCheck, key, size.GzipBytes, base.GzipBytes)
		}
	}
	for key := range baseline {
		if _, ok := actual[key]; !ok {
			return fmt.Errorf("%w: baseline entry %s missing from build", ErrReleaseCheck, key)
		}
	}
	return nil
}

func grewMoreThan(actual, baseline int64) bool {
	return actual*1000 > baseline*(1000+RegressionPermille)
}

func CheckVersion(manifestVersion, binaryVersion, gitTag string, tagged bool) error {
	if !semver.MatchString(manifestVersion) {
		return fmt.Errorf("%w: manifest version %q is not strict SemVer", ErrReleaseCheck, manifestVersion)
	}
	if binaryVersion != manifestVersion {
		return fmt.Errorf("%w: binary version %q does not match manifest version %q", ErrReleaseCheck, binaryVersion, manifestVersion)
	}
	if tagged {
		trimmed := strings.TrimPrefix(gitTag, "v")
		if trimmed != manifestVersion {
			return fmt.Errorf("%w: git tag %q does not match manifest version %q", ErrReleaseCheck, gitTag, manifestVersion)
		}
	}
	return nil
}

func ParseChecksums(r io.Reader) (map[string]string, error) {
	checksums := map[string]string{}
	s := bufio.NewScanner(r)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			return nil, fmt.Errorf("%w: malformed checksum line %q", ErrReleaseCheck, line)
		}
		sum, name := fields[0], fields[1]
		if len(sum) != sha256.Size*2 {
			return nil, fmt.Errorf("%w: checksum for %s is not SHA256", ErrReleaseCheck, name)
		}
		if _, err := hex.DecodeString(sum); err != nil {
			return nil, fmt.Errorf("%w: checksum for %s is not hex", ErrReleaseCheck, name)
		}
		checksums[name] = strings.ToLower(sum)
	}
	if err := s.Err(); err != nil {
		return nil, fmt.Errorf("%w: read checksums: %v", ErrReleaseCheck, err)
	}
	if len(checksums) == 0 {
		return nil, fmt.Errorf("%w: checksums manifest is empty", ErrReleaseCheck)
	}
	return checksums, nil
}

func VerifyChecksum(binary io.Reader, name string, checksums map[string]string) error {
	want, ok := checksums[name]
	if !ok {
		return fmt.Errorf("%w: missing checksum for %s", ErrReleaseCheck, name)
	}
	h := sha256.New()
	if _, err := io.Copy(h, binary); err != nil {
		return fmt.Errorf("%w: hash %s: %v", ErrReleaseCheck, name, err)
	}
	got := hex.EncodeToString(h.Sum(nil))
	if got != strings.ToLower(want) {
		return fmt.Errorf("%w: checksum mismatch for %s", ErrReleaseCheck, name)
	}
	return nil
}
