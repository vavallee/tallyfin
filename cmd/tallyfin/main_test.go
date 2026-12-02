package main

import (
	"bytes"
	"errors"
	"testing"
)

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("closed pipe") }

func TestRunPrintsTheBuildOnOneLine(t *testing.T) {
	var out bytes.Buffer
	if err := run(&out); err != nil {
		t.Fatalf("run() error = %v", err)
	}
	if got, want := out.String(), "tallyfin dev\n"; got != want {
		t.Errorf("run() wrote %q, want %q", got, want)
	}
}

func TestRunReturnsTheWriteError(t *testing.T) {
	if err := run(failingWriter{}); err == nil {
		t.Error("run() error = nil, want the writer's error")
	}
}
