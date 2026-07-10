package main

import (
	"bytes"
	"errors"
	"testing"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/version"
)

func TestRunWritesVersion(t *testing.T) {
	var stdout bytes.Buffer

	if err := run(&stdout); err != nil {
		t.Fatalf("run returned error: %v", err)
	}

	want := version.Version + "\n"
	if got := stdout.String(); got != want {
		t.Fatalf("run output = %q, want %q", got, want)
	}
}

func TestRunPropagatesWriterFailure(t *testing.T) {
	wantErr := errors.New("write failed")

	err := run(failingWriter{err: wantErr})
	if !errors.Is(err, wantErr) {
		t.Fatalf("run error = %v, want %v", err, wantErr)
	}
}

type failingWriter struct {
	err error
}

func (w failingWriter) Write(p []byte) (int, error) {
	return 0, w.err
}
