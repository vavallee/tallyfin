// Package config reads Tallyfin's configuration from the environment and
// refuses to start on anything invalid (docs/ARCHITECTURE.md 2.6).
//
// Every secret can be given as NAME or as NAME_FILE, a path to a file holding
// it (a Kubernetes Secret volume or a Docker secret), which keeps it out of
// /proc/<pid>/environ. Setting both is an error.
package config

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"github.com/vavallee/tallyfin/internal/retention"
	"log/slog"
	"net/netip"
	"net/url"
	"strconv"
)

// LookupFunc reports the value of an environment variable; os.LookupEnv is one.
type LookupFunc func(name string) (string, bool)

// Config is the process configuration.
//
// Every field carries the variable it is read from (env) and whether it is a
// credential (secret). A credential is a Secret or a Keyring, so it cannot be
// printed, and Dump shows only whether it is configured.
type Config struct {
	HTTPAddr    string  `env:"TALLYFIN_HTTP_ADDR" secret:"false"`
	PublicURL   string  `env:"TALLYFIN_PUBLIC_URL" secret:"false"`
	DatabaseURL Secret  `env:"TALLYFIN_DATABASE_URL" secret:"true"`
	Keyring     Keyring `env:"TALLYFIN_KEYRING" secret:"true"`
	SessionKey  Secret  `env:"TALLYFIN_SESSION_KEY" secret:"true"`
	CacheDir    string  `env:"TALLYFIN_CACHE_DIR" secret:"false"`
	ExportDir   string  `env:"TALLYFIN_EXPORT_DIR" secret:"false"`

	TrustedProxies []netip.Prefix `env:"TALLYFIN_TRUSTED_PROXIES" secret:"false"`
	AllowedHosts   []string       `env:"TALLYFIN_ALLOWED_HOSTS" secret:"false"`
	MigrateOnStart bool           `env:"TALLYFIN_MIGRATE_ON_START" secret:"false"`
	// LogSignInAddress puts the client address in the failed sign-in line.
	LogSignInAddress bool `env:"TALLYFIN_LOG_SIGNIN_ADDRESS" secret:"false"`
	// APIEnabled false refuses every API token.
	APIEnabled bool `env:"TALLYFIN_API_TOKENS_ENABLED" secret:"false"`
	// Retention (THREAT_MODEL.md section 8).
	StoreAddresses       bool `env:"TALLYFIN_STORE_ADDRESSES" secret:"false"`
	AddressRetentionDays int  `env:"TALLYFIN_ADDRESS_RETENTION_DAYS" secret:"false"`
	RawRetentionDays     int  `env:"TALLYFIN_RAW_PAYLOAD_RETENTION_DAYS" secret:"false"`
	AuditRetentionDays   int  `env:"TALLYFIN_AUDIT_RETENTION_DAYS" secret:"false"`
	HistoryRetentionDays int  `env:"TALLYFIN_HISTORY_RETENTION_DAYS" secret:"false"` // zero keeps all
	SyncIntervalHours    int  `env:"TALLYFIN_SYNC_INTERVAL_HOURS" secret:"false"`    // users and libraries

	LogLevel         slog.Level     `env:"TALLYFIN_LOG_LEVEL" secret:"false"`
	LogMaskUsernames bool           `env:"TALLYFIN_LOG_MASK_USERNAMES" secret:"false"`
	MetricsNetworks  []netip.Prefix `env:"TALLYFIN_METRICS_ALLOWED_NETWORKS" secret:"false"`
}

const (
	databaseURLName = "TALLYFIN_DATABASE_URL"
	keyringName     = "TALLYFIN_KEYRING"

	defaultHTTPAddr  = ":8080"
	defaultPublicURL = "http://localhost:8080"
	defaultCacheDir  = "/var/lib/tallyfin/cache"
	defaultExportDir = "/var/lib/tallyfin/exports"

	// minSessionKeyBytes is the shortest session key accepted (B18): the
	// length of an HMAC-SHA256 key that gives the full 256-bit strength.
	minSessionKeyBytes = 32
)

// Load reads and validates the configuration. It reports every problem it
// finds, joined into one error, so an operator can fix them in one pass. No
// error text contains a secret value.
func Load(lookup LookupFunc) (Config, error) {
	l := &loader{lookup: lookup}
	cfg := Config{
		HTTPAddr:    l.httpAddr(),
		PublicURL:   l.publicURL("TALLYFIN_PUBLIC_URL"),
		DatabaseURL: Secret{l.secret(databaseURLName)},
		Keyring:     l.keyring(keyringName),
		SessionKey:  l.sessionKey("TALLYFIN_SESSION_KEY"),
		CacheDir:    l.writableDir("TALLYFIN_CACHE_DIR", defaultCacheDir),
		ExportDir:   l.writableDir("TALLYFIN_EXPORT_DIR", defaultExportDir),

		TrustedProxies: l.networks("TALLYFIN_TRUSTED_PROXIES"),
		AllowedHosts:   l.hostList("TALLYFIN_ALLOWED_HOSTS"),
		MigrateOnStart: l.boolean("TALLYFIN_MIGRATE_ON_START", true),

		LogSignInAddress: l.boolean("TALLYFIN_LOG_SIGNIN_ADDRESS", true),
		APIEnabled:       l.boolean("TALLYFIN_API_TOKENS_ENABLED", true),

		StoreAddresses:       l.boolean("TALLYFIN_STORE_ADDRESSES", true),
		AddressRetentionDays: l.days("TALLYFIN_ADDRESS_RETENTION_DAYS", 90, retention.MinAddressDays),
		RawRetentionDays:     l.days("TALLYFIN_RAW_PAYLOAD_RETENTION_DAYS", 30, 1),
		AuditRetentionDays:   l.days("TALLYFIN_AUDIT_RETENTION_DAYS", 365, retention.MinAuditDays),
		HistoryRetentionDays: l.days("TALLYFIN_HISTORY_RETENTION_DAYS", 0, 0),
		SyncIntervalHours:    l.hours("TALLYFIN_SYNC_INTERVAL_HOURS", 12),

		LogLevel:         l.logLevel("TALLYFIN_LOG_LEVEL"),
		LogMaskUsernames: l.boolean("TALLYFIN_LOG_MASK_USERNAMES", false),
		MetricsNetworks:  l.networks("TALLYFIN_METRICS_ALLOWED_NETWORKS"),
	}
	l.requireDistinctKeys(cfg)
	if err := errors.Join(l.errs...); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (l *loader) publicURL(name string) string {
	raw := l.plain(name, defaultPublicURL)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		l.fail("%s must be an absolute http or https URL", name)
	}
	return raw
}

func (l *loader) keyring(name string) Keyring {
	raw := l.secret(name)
	if raw == nil {
		return Keyring{}
	}
	ring, err := parseKeyring(name, string(raw))
	if err != nil {
		l.errs = append(l.errs, err)
	}
	return ring
}

func (l *loader) sessionKey(name string) Secret {
	raw := l.secret(name)
	if raw == nil {
		return Secret{}
	}
	key, err := base64.StdEncoding.DecodeString(string(raw))
	switch {
	case err != nil:
		l.fail("%s must be base64; generate one with: openssl rand -base64 32", name)
	case len(key) < minSessionKeyBytes:
		l.fail("%s must decode to at least %d bytes; generate one with: openssl rand -base64 32", name, minSessionKeyBytes)
	}
	return Secret{key}
}

// requireDistinctKeys refuses a session key that is also an encryption key, so
// one leaked key cannot both forge sessions and decrypt stored credentials.
func (l *loader) requireDistinctKeys(cfg Config) {
	for _, k := range cfg.Keyring.keys {
		if cfg.SessionKey.IsSet() && bytes.Equal(k.Material.value, cfg.SessionKey.value) {
			l.fail("TALLYFIN_SESSION_KEY must differ from every TALLYFIN_KEYRING key")
			return
		}
	}
}

func (l *loader) fail(format string, args ...any) {
	l.errs = append(l.errs, fmt.Errorf(format, args...))
}

// DatabaseURL reads only the database URL, for the subcommands that need
// nothing else.
func DatabaseURL(lookup LookupFunc) (Secret, error) {
	l := &loader{lookup: lookup}
	url := Secret{l.secret(databaseURLName)}
	return url, errors.Join(l.errs...)
}

// LoadKeyring reads only the keyring.
func LoadKeyring(lookup LookupFunc) (Keyring, error) {
	l := &loader{lookup: lookup}
	ring := l.keyring(keyringName)
	return ring, errors.Join(l.errs...)
}

// maxHours is a week.
const maxHours = 7 * 24

func (l *loader) hours(name string, fallback int) int {
	raw := l.value(name)
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 1 || value > maxHours {
		l.fail("%s must be a number of hours from 1 to %d", name, maxHours)
		return fallback
	}
	return value
}
