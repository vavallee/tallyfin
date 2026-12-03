package config_test

import (
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/vavallee/tallyfin/internal/config"
)

func TestLoad_LoggingAndMetrics(t *testing.T) {
	defaults, err := config.Load(lookup(validEnv(t)))
	if err != nil {
		t.Fatal(err)
	}
	vars := validEnv(t)
	vars["TALLYFIN_LOG_LEVEL"] = "Debug"
	vars["TALLYFIN_LOG_MASK_USERNAMES"] = "true"
	vars["TALLYFIN_METRICS_ALLOWED_NETWORKS"] = "10.1.0.0/16, 192.0.2.4"

	set, err := config.Load(lookup(vars))
	if err != nil {
		t.Fatal(err)
	}

	if defaults.LogLevel != slog.LevelInfo || defaults.LogMaskUsernames || len(defaults.MetricsNetworks) != 0 {
		t.Errorf("defaults %v %v %v", defaults.LogLevel, defaults.LogMaskUsernames, defaults.MetricsNetworks)
	}
	want := []netip.Prefix{netip.MustParsePrefix("10.1.0.0/16"), netip.MustParsePrefix("192.0.2.4/32")}
	if set.LogLevel != slog.LevelDebug || !set.LogMaskUsernames || !slices.Equal(set.MetricsNetworks, want) {
		t.Errorf("set %v %v %v", set.LogLevel, set.LogMaskUsernames, set.MetricsNetworks)
	}
}

func TestLoad_RefusesBadLoggingAndMetrics(t *testing.T) {
	for name, value := range map[string]string{
		"TALLYFIN_LOG_LEVEL": "trace", "TALLYFIN_METRICS_ALLOWED_NETWORKS": "everyone",
	} {
		vars := validEnv(t)
		vars[name] = value

		if _, err := config.Load(lookup(vars)); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s=%s: %v", name, value, err)
		}
	}
}
