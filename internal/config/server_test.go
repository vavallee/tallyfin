package config_test

import (
	"net/netip"
	"slices"
	"testing"

	"github.com/vavallee/tallyfin/internal/config"
)

func TestLoad_ServerDefaults(t *testing.T) {
	cfg := mustLoad(t, validEnv(t))

	if len(cfg.TrustedProxies) != 0 || len(cfg.AllowedHosts) != 0 || !cfg.MigrateOnStart || !cfg.LogSignInAddress || !cfg.APIEnabled {
		t.Errorf("proxies %v, hosts %v, migrate %v", cfg.TrustedProxies, cfg.AllowedHosts, cfg.MigrateOnStart)
	}
}

func TestLoad_ServerSettings(t *testing.T) {
	env := validEnv(t)
	env["TALLYFIN_TRUSTED_PROXIES"] = "10.0.0.0/8, 192.0.2.5,2001:db8::/32"
	env["TALLYFIN_ALLOWED_HOSTS"] = "stats.lan, 192.0.2.9"
	env["TALLYFIN_MIGRATE_ON_START"] = "false"
	env["TALLYFIN_LOG_SIGNIN_ADDRESS"] = "false"
	env["TALLYFIN_API_TOKENS_ENABLED"] = "false"

	cfg := mustLoad(t, env)

	want := []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("192.0.2.5/32"), netip.MustParsePrefix("2001:db8::/32"),
	}
	if !slices.Equal(cfg.TrustedProxies, want) || !slices.Equal(cfg.AllowedHosts, []string{"stats.lan", "192.0.2.9"}) ||
		cfg.MigrateOnStart || cfg.LogSignInAddress || cfg.APIEnabled {
		t.Errorf("proxies %v, hosts %v, migrate %v", cfg.TrustedProxies, cfg.AllowedHosts, cfg.MigrateOnStart)
	}
}

func TestLoad_InvalidServerSettings(t *testing.T) {
	for name, value := range map[string]string{
		"TALLYFIN_TRUSTED_PROXIES":    "10.0.0.0/33",
		"TALLYFIN_ALLOWED_HOSTS":      "http://stats.lan",
		"TALLYFIN_MIGRATE_ON_START":   "yes please",
		"TALLYFIN_LOG_SIGNIN_ADDRESS": "sometimes",
		"TALLYFIN_API_TOKENS_ENABLED": "perhaps",
		"TALLYFIN_HTTP_ADDR":          "8080",
	} {
		env := validEnv(t)
		env[name] = value

		assertMentions(t, loadErr(t, env), name)
	}
}

// Trusting every address would let any client name itself.
func TestLoad_TrustingEveryAddressIsRefused(t *testing.T) {
	for _, value := range []string{"0.0.0.0/0", "::/0"} {
		env := validEnv(t)
		env["TALLYFIN_TRUSTED_PROXIES"] = value

		assertMentions(t, loadErr(t, env), "TALLYFIN_TRUSTED_PROXIES")
	}
}

func TestHosts_PublicURLLoopbackAndConfigured(t *testing.T) {
	env := validEnv(t)
	env["TALLYFIN_PUBLIC_URL"] = "https://stats.example.org:8443"
	env["TALLYFIN_ALLOWED_HOSTS"] = "stats.lan"

	got := mustLoad(t, env).Hosts()

	want := []string{"stats.example.org", "localhost", "127.0.0.1", "::1", "stats.lan"}
	if !slices.Equal(got, want) {
		t.Errorf("Hosts = %v, want %v", got, want)
	}
}

func TestHTTPAddr_ReadAlone(t *testing.T) {
	fallback, err1 := config.HTTPAddr(lookup(nil))
	given, err2 := config.HTTPAddr(lookup(map[string]string{"TALLYFIN_HTTP_ADDR": "[::]:9000"}))
	_, err3 := config.HTTPAddr(lookup(map[string]string{"TALLYFIN_HTTP_ADDR": "nine"}))

	if err1 != nil || fallback != ":8080" || err2 != nil || given != "[::]:9000" || err3 == nil {
		t.Errorf("%q %v, %q %v, %v", fallback, err1, given, err2, err3)
	}
}
