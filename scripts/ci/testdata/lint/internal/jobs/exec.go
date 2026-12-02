// Package jobs must not start processes.
package jobs

import "os/exec" // want "depguard"

var _ = exec.ErrNotFound
