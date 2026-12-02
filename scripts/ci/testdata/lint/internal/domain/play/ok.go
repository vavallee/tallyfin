// Package play may use the standard library and other domain packages.
package play

import (
	"strings"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/stats"
)

var (
	_ = strings.TrimSpace
	_ = time.Second
	_ = stats.Zero
)
