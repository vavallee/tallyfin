// Package version reports which build of Tallyfin is running.
package version

import "fmt"

// Set at link time: -ldflags "-X github.com/vavallee/tallyfin/internal/version.version=...".
var (
	version string
	commit  string
)

// Info identifies one build.
type Info struct {
	Version string
	Commit  string
}

// Current returns the values the linker stamped into this binary.
func Current() Info {
	return Info{Version: version, Commit: commit}
}

func (i Info) String() string {
	name := i.Version
	if name == "" {
		name = "dev"
	}
	if i.Commit == "" {
		return "tallyfin " + name
	}
	return fmt.Sprintf("tallyfin %s (%s)", name, i.Commit)
}
