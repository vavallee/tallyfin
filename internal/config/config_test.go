package config_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/vavallee/tallyfin/internal/config"
)

// Canary secrets: distinct, valid values whose text must never appear in a
// dump, a formatted Config, JSON or a log line.
var (
	canaryDatabaseURL = "postgres://tallyfin:canary-db-password@db.invalid/tallyfin" //nolint:gosec // G101: a test canary, not a credential
	canaryKey1        = key(0x11)
	canaryKey2        = key(0x22)
	canarySessionKey  = key(0x33)
)

// key returns the base64 text of 32 bytes starting at seed and counting up,
// so no two seeds share a key.
func key(seed byte) string {
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = seed + byte(i)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

// validEnv is a complete, valid environment. Tests change one thing in it.
func validEnv(t *testing.T) map[string]string {
	t.Helper()
	return map[string]string{
		"TALLYFIN_DATABASE_URL": canaryDatabaseURL,
		"TALLYFIN_KEYRING":      "k2:" + canaryKey2 + ",k1:" + canaryKey1,
		"TALLYFIN_SESSION_KEY":  canarySessionKey,
		"TALLYFIN_CACHE_DIR":    filepath.Join(t.TempDir(), "cache"),
		"TALLYFIN_EXPORT_DIR":   filepath.Join(t.TempDir(), "exports"),
	}
}

func lookup(env map[string]string) config.LookupFunc {
	return func(name string) (string, bool) {
		v, ok := env[name]
		return v, ok
	}
}

func mustLoad(t *testing.T, env map[string]string) config.Config {
	t.Helper()
	cfg, err := config.Load(lookup(env))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return cfg
}

func loadErr(t *testing.T, env map[string]string) error {
	t.Helper()
	_, err := config.Load(lookup(env))
	if err == nil {
		t.Fatal("Load succeeded; want an error")
	}
	return err
}

func writeFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func assertMentions(t *testing.T, err error, want string) {
	t.Helper()
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error %q does not mention %q", err, want)
	}
}

func assertNoCanary(t *testing.T, where, text string) {
	t.Helper()
	for _, canary := range []string{canaryDatabaseURL, "canary-db-password", canaryKey1, canaryKey2, canarySessionKey} {
		if strings.Contains(text, canary) {
			t.Errorf("%s contains the secret %q:\n%s", where, canary, text)
		}
	}
}

func TestLoad_Defaults(t *testing.T) {
	cfg := mustLoad(t, validEnv(t))

	if cfg.HTTPAddr != ":8080" {
		t.Errorf("HTTPAddr = %q, want :8080", cfg.HTTPAddr)
	}
	if cfg.PublicURL != "http://localhost:8080" {
		t.Errorf("PublicURL = %q, want http://localhost:8080", cfg.PublicURL)
	}
}

func TestLoad_ReadsEverySetting(t *testing.T) {
	env := validEnv(t)
	env["TALLYFIN_HTTP_ADDR"] = "127.0.0.1:9000"
	env["TALLYFIN_PUBLIC_URL"] = "https://stats.example.org"

	cfg := mustLoad(t, env)

	if cfg.HTTPAddr != "127.0.0.1:9000" || cfg.PublicURL != "https://stats.example.org" {
		t.Errorf("HTTPAddr, PublicURL = %q, %q", cfg.HTTPAddr, cfg.PublicURL)
	}
	if string(cfg.DatabaseURL.Reveal()) != canaryDatabaseURL {
		t.Errorf("DatabaseURL not read from TALLYFIN_DATABASE_URL")
	}
	if cfg.SessionKey.Len() != 32 {
		t.Errorf("SessionKey has %d bytes, want the 32 decoded bytes", cfg.SessionKey.Len())
	}
	if cfg.CacheDir != env["TALLYFIN_CACHE_DIR"] || cfg.ExportDir != env["TALLYFIN_EXPORT_DIR"] {
		t.Errorf("CacheDir, ExportDir = %q, %q", cfg.CacheDir, cfg.ExportDir)
	}
}

func TestLoad_SecretFromFile(t *testing.T) {
	for _, name := range []string{"TALLYFIN_DATABASE_URL", "TALLYFIN_KEYRING", "TALLYFIN_SESSION_KEY"} {
		t.Run(name, func(t *testing.T) {
			env := validEnv(t)
			want := mustLoad(t, env)
			// The trailing newline is what `echo` and most editors write.
			env[name+"_FILE"] = writeFile(t, env[name]+"\n")
			delete(env, name)

			got := mustLoad(t, env)

			if !reflect.DeepEqual(got, want) {
				t.Errorf("loading %s from %s_FILE gave a different Config", name, name)
			}
		})
	}
}

func TestLoad_FileAndEnvBothSetIsError(t *testing.T) {
	env := validEnv(t)
	env["TALLYFIN_SESSION_KEY_FILE"] = writeFile(t, canarySessionKey)

	err := loadErr(t, env)

	assertMentions(t, err, "TALLYFIN_SESSION_KEY and TALLYFIN_SESSION_KEY_FILE")
}

func TestLoad_UnreadableSecretFileIsError(t *testing.T) {
	env := validEnv(t)
	delete(env, "TALLYFIN_DATABASE_URL")
	env["TALLYFIN_DATABASE_URL_FILE"] = filepath.Join(t.TempDir(), "missing")

	err := loadErr(t, env)

	assertMentions(t, err, "TALLYFIN_DATABASE_URL_FILE")
}

func TestLoad_RequiredSecretsMissing(t *testing.T) {
	env := validEnv(t)
	delete(env, "TALLYFIN_DATABASE_URL")
	delete(env, "TALLYFIN_KEYRING")
	delete(env, "TALLYFIN_SESSION_KEY")

	err := loadErr(t, env)

	// Every problem is reported at once, so an operator fixes them in one pass.
	for _, name := range []string{"TALLYFIN_DATABASE_URL", "TALLYFIN_KEYRING", "TALLYFIN_SESSION_KEY"} {
		assertMentions(t, err, name+" is required")
	}
}

func TestLoad_EmptySecretFileIsMissing(t *testing.T) {
	env := validEnv(t)
	delete(env, "TALLYFIN_SESSION_KEY")
	env["TALLYFIN_SESSION_KEY_FILE"] = writeFile(t, "\n")

	err := loadErr(t, env)

	assertMentions(t, err, "TALLYFIN_SESSION_KEY is required")
}

func TestLoad_ShortSessionKeyFailsClosed(t *testing.T) {
	env := validEnv(t)
	env["TALLYFIN_SESSION_KEY"] = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 31))

	err := loadErr(t, env)

	assertMentions(t, err, "TALLYFIN_SESSION_KEY must decode to at least 32 bytes")
}

func TestLoad_SessionKeyNotBase64(t *testing.T) {
	env := validEnv(t)
	env["TALLYFIN_SESSION_KEY"] = "not base64!" + canarySessionKey

	err := loadErr(t, env)

	assertMentions(t, err, "TALLYFIN_SESSION_KEY must be base64")
	assertNoCanary(t, "the error", err.Error())
}

func TestLoad_SessionKeyReusedFromKeyringIsError(t *testing.T) {
	env := validEnv(t)
	env["TALLYFIN_SESSION_KEY"] = canaryKey1

	err := loadErr(t, env)

	assertMentions(t, err, "TALLYFIN_SESSION_KEY must differ from every TALLYFIN_KEYRING key")
}

func TestLoad_KeyringFirstEntryIsActive(t *testing.T) {
	cfg := mustLoad(t, validEnv(t))

	active := cfg.Keyring.Active()
	if active.ID != "k2" {
		t.Errorf("active key id = %q, want k2 (the first entry)", active.ID)
	}
	if got := len(cfg.Keyring.Keys()); got != 2 {
		t.Errorf("keyring has %d keys, want 2", got)
	}
}

func TestLoad_InvalidKeyring(t *testing.T) {
	cases := map[string]struct{ keyring, want string }{
		"entry without id":   {canaryKey1, `TALLYFIN_KEYRING entry 1 must be "id:base64-key"`},
		"empty id":           {":" + canaryKey1, "TALLYFIN_KEYRING entry 1 has an invalid id"},
		"id with spaces":     {"a b:" + canaryKey1, "TALLYFIN_KEYRING entry 1 has an invalid id"},
		"key not base64":     {"k1:%%%" + canaryKey1, "TALLYFIN_KEYRING key k1 must be base64"},
		"key too short":      {"k1:" + base64.StdEncoding.EncodeToString(make([]byte, 16)), "TALLYFIN_KEYRING key k1 must decode to 32 bytes"},
		"duplicate id":       {"k1:" + canaryKey1 + ",k1:" + canaryKey2, "TALLYFIN_KEYRING has the id k1 twice"},
		"duplicate material": {"k1:" + canaryKey1 + ",k2:" + canaryKey1, "TALLYFIN_KEYRING keys k1 and k2 are the same key"},
		"empty entry":        {"k1:" + canaryKey1 + ",", "TALLYFIN_KEYRING entry 2 is empty"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			env := validEnv(t)
			env["TALLYFIN_KEYRING"] = tc.keyring

			err := loadErr(t, env)

			assertMentions(t, err, tc.want)
			assertNoCanary(t, "the error", err.Error())
		})
	}
}

func TestLoad_InvalidPublicURL(t *testing.T) {
	for _, value := range []string{"ftp://stats.example.org", "stats.example.org", "https://", "http://[::1"} {
		t.Run(value, func(t *testing.T) {
			env := validEnv(t)
			env["TALLYFIN_PUBLIC_URL"] = value

			err := loadErr(t, env)

			assertMentions(t, err, "TALLYFIN_PUBLIC_URL must be an absolute http or https URL")
		})
	}
}

func TestLoad_CreatesMissingDirectories(t *testing.T) {
	env := validEnv(t)

	mustLoad(t, env)

	for _, name := range []string{"TALLYFIN_CACHE_DIR", "TALLYFIN_EXPORT_DIR"} {
		if info, err := os.Stat(env[name]); err != nil || !info.IsDir() {
			t.Errorf("%s was not created: %v", name, err)
		}
	}
}

func TestLoad_UnwritableDirectoryFailsClosed(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes to read-only directories")
	}
	env := validEnv(t)
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o500); err != nil { //nolint:gosec // G302: a read-only directory is the case under test
		t.Fatal(err)
	}
	env["TALLYFIN_EXPORT_DIR"] = dir

	err := loadErr(t, env)

	assertMentions(t, err, "TALLYFIN_EXPORT_DIR is not writable")
}

func TestLoad_RelativeDirectoryIsError(t *testing.T) {
	env := validEnv(t)
	env["TALLYFIN_CACHE_DIR"] = "cache"

	err := loadErr(t, env)

	assertMentions(t, err, "TALLYFIN_CACHE_DIR must be an absolute path")
}

// secretShapedName matches field names that hold credentials. A field with
// such a name must be a redacting type and carry secret:"true".
var secretShapedName = regexp.MustCompile(`(?i)key|secret|password|token|credential|database`)

var redactingTypes = map[reflect.Type]bool{
	reflect.TypeOf(config.Secret{}):  true,
	reflect.TypeOf(config.Keyring{}): true,
}

func TestDump_RedactsEverySecretField(t *testing.T) {
	cfg := mustLoad(t, validEnv(t))
	dump := fmt.Sprint(cfg.Dump())
	typ := reflect.TypeOf(cfg)

	for i := range typ.NumField() {
		field := typ.Field(i)
		env, secret := field.Tag.Get("env"), field.Tag.Get("secret")
		if env == "" || (secret != "true" && secret != "false") {
			t.Errorf("field %s needs an env tag and secret:\"true\" or secret:\"false\"", field.Name)
			continue
		}
		isSecret := secret == "true"
		if isSecret != redactingTypes[field.Type] {
			t.Errorf("field %s: secret:%q but type %s; secrets are config.Secret or config.Keyring and nothing else is", field.Name, secret, field.Type)
		}
		if secretShapedName.MatchString(field.Name) && !isSecret {
			t.Errorf("field %s looks like a credential but is not secret:\"true\"", field.Name)
		}
		if !strings.Contains(dump, env) {
			t.Errorf("Dump has no row for %s", env)
		}
	}
	assertNoCanary(t, "Dump", dump)
}

func TestDump_ShowsPlainValuesAndSecretState(t *testing.T) {
	cfg := mustLoad(t, validEnv(t))

	rows := map[string]string{}
	for _, s := range cfg.Dump() {
		rows[s.Name] = s.Value
	}

	if rows["TALLYFIN_HTTP_ADDR"] != ":8080" {
		t.Errorf("TALLYFIN_HTTP_ADDR row = %q, want :8080", rows["TALLYFIN_HTTP_ADDR"])
	}
	if rows["TALLYFIN_SESSION_KEY"] != "configured" {
		t.Errorf("TALLYFIN_SESSION_KEY row = %q, want configured", rows["TALLYFIN_SESSION_KEY"])
	}
}

func TestDump_UnsetSecretShowsNotSet(t *testing.T) {
	for _, s := range (config.Config{}).Dump() {
		if s.Name == "TALLYFIN_KEYRING" && s.Value != "not set" {
			t.Errorf("TALLYFIN_KEYRING row of a zero Config = %q, want not set", s.Value)
		}
	}
}

func TestConfig_SecretsNeverFormatted(t *testing.T) {
	cfg := mustLoad(t, validEnv(t))
	var logged bytes.Buffer
	slog.New(slog.NewJSONHandler(&logged, nil)).Info("config", "cfg", cfg, "key", cfg.SessionKey, "ring", cfg.Keyring)
	asJSON, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}

	assertNoCanary(t, "%v", fmt.Sprintf("%v", cfg))
	assertNoCanary(t, "%+v", fmt.Sprintf("%+v", cfg))
	assertNoCanary(t, "%#v", fmt.Sprintf("%#v", cfg))
	assertNoCanary(t, "%s and %q of the active key", fmt.Sprintf("%s %q", cfg.Keyring.Active().Material, cfg.Keyring.Active().Material))
	assertNoCanary(t, "JSON", string(asJSON))
	assertNoCanary(t, "slog", logged.String())
}

// migrate and db-check need the database and nothing else.
func TestDatabaseURL_NeedsNoOtherSetting(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"variable": {"TALLYFIN_DATABASE_URL": canaryDatabaseURL},
		"file":     {"TALLYFIN_DATABASE_URL_FILE": writeFile(t, canaryDatabaseURL+"\n")},
	} {
		got, err := config.DatabaseURL(lookup(env))
		if err != nil || string(got.Reveal()) != canaryDatabaseURL {
			t.Errorf("%s: DatabaseURL = %v", name, err)
		}
	}
}

func TestDatabaseURL_Missing(t *testing.T) {
	_, err := config.DatabaseURL(lookup(nil))

	if err == nil || !strings.Contains(err.Error(), "TALLYFIN_DATABASE_URL is required") {
		t.Errorf("err = %v", err)
	}
}

// rekey needs the database and the keyring and nothing else.
func TestKeyring_ReadAlone(t *testing.T) {
	ring, err := config.LoadKeyring(lookup(map[string]string{"TALLYFIN_KEYRING": "k1:" + canaryKey1}))

	if err != nil || ring.Active().ID != "k1" {
		t.Errorf("LoadKeyring = %v, %v", ring.IsSet(), err)
	}
}

func TestKeyring_ReadAloneReportsProblems(t *testing.T) {
	for env, want := range map[string]string{"": "TALLYFIN_KEYRING is required", "k1": `must be "id:base64-key"`} {
		_, err := config.LoadKeyring(lookup(map[string]string{"TALLYFIN_KEYRING": env}))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v", env, err)
		}
	}
}

func TestLoad_SyncInterval(t *testing.T) {
	env := validEnv(t)
	if got := mustLoad(t, env).SyncIntervalHours; got != 12 {
		t.Errorf("default %d", got)
	}
	env["TALLYFIN_SYNC_INTERVAL_HOURS"] = "6"
	if got := mustLoad(t, env).SyncIntervalHours; got != 6 {
		t.Errorf("read %d", got)
	}
	for _, bad := range []string{"0", "169", "soon"} {
		env["TALLYFIN_SYNC_INTERVAL_HOURS"] = bad
		if _, err := config.Load(lookup(env)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
