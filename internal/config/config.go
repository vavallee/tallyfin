// Package config reads Tallyfin's configuration from the environment.
package config

// LookupFunc reports the value of an environment variable; os.LookupEnv is one.
type LookupFunc func(name string) (string, bool)

// Config is the process configuration.
type Config struct {
	HTTPAddr    string  `env:"TALLYFIN_HTTP_ADDR" secret:"false"`
	PublicURL   string  `env:"TALLYFIN_PUBLIC_URL" secret:"false"`
	DatabaseURL Secret  `env:"TALLYFIN_DATABASE_URL" secret:"true"`
	Keyring     Keyring `env:"TALLYFIN_KEYRING" secret:"true"`
	SessionKey  Secret  `env:"TALLYFIN_SESSION_KEY" secret:"true"`
	CacheDir    string  `env:"TALLYFIN_CACHE_DIR" secret:"false"`
	ExportDir   string  `env:"TALLYFIN_EXPORT_DIR" secret:"false"`
}

// Secret holds a secret value.
type Secret struct{ value []byte }

// Reveal returns the secret bytes.
func (s Secret) Reveal() []byte { return s.value }

// Len returns the length of the secret.
func (s Secret) Len() int { return len(s.value) }

// Key is one keyring entry.
type Key struct {
	ID       string
	Material Secret
}

// Keyring holds the encryption keys.
type Keyring struct{ keys []Key }

// Active returns the key new ciphertexts use.
func (k Keyring) Active() Key { return Key{} }

// Keys returns every key.
func (k Keyring) Keys() []Key { return k.keys }

// Setting is one row of the configuration dump.
type Setting struct{ Name, Value string }

// Load reads the configuration.
func Load(LookupFunc) (Config, error) { return Config{}, nil }

// Dump lists every setting.
func (c Config) Dump() []Setting { return nil }
