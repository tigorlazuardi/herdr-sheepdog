package release

import (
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
