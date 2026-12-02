package jobs

import (
	"os/exec"
	"testing"
)

func TestExecAllowedInTests(t *testing.T) {
	if exec.ErrNotFound == nil {
		t.Fatal("unreachable")
	}
}
