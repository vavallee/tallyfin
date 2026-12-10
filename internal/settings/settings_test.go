package settings_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/crypto/secretbox"
	"github.com/vavallee/tallyfin/internal/settings"
	"github.com/vavallee/tallyfin/internal/store"
	"github.com/vavallee/tallyfin/internal/testdb"
)

const secret = "an-smtp-password" // a made-up test value

func definitions() []settings.Definition {
	return []settings.Definition{
		{Key: "t.flag", Kind: settings.Bool, Default: true},
		{Key: "t.count", Kind: settings.Int, Default: int64(5), Check: func(v any) error {
			if v.(int64) < 1 {
				return errors.New("at least 1")
			}
			return nil
		}},
		{Key: "t.name", Kind: settings.Text, Default: ""},
		{Key: "t.password", Kind: settings.Secret},
		{Key: "t.other_password", Kind: settings.Secret},
	}
}

type fixture struct {
	*settings.Service
	pool *pgxpool.Pool
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	pool := testdb.New(t)
	ring, err := secretbox.NewRing(secretbox.Key{ID: "k1", Material: bytes.Repeat([]byte("k"), 32)})
	if err != nil {
		t.Fatal(err)
	}
	service, err := settings.New(definitions(), store.NewSettings(pool), ring)
	if err != nil {
		t.Fatal(err)
	}
	return fixture{service, pool}
}

func patch(t *testing.T, f fixture, body string) ([]string, error) {
	t.Helper()
	var in map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &in); err != nil {
		t.Fatal(err)
	}
	return f.Patch(t.Context(), in)
}

func listed(t *testing.T, f fixture) map[string]settings.Item {
	t.Helper()
	items, err := f.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]settings.Item{}
	for _, item := range items {
		byKey[item.Key] = item
	}
	return byKey
}

func TestSettings_DefaultsUntilChangedAndNullResets(t *testing.T) {
	f := newFixture(t)
	before := listed(t, f)

	changed, err := patch(t, f, `{"t.flag":false,"t.count":9,"t.name":"x"}`)
	set := listed(t, f)
	_, resetErr := patch(t, f, `{"t.count":null}`)
	count, valueErr := f.Value(t.Context(), "t.count")

	if len(before) != 5 || before["t.flag"].Value != true || before["t.count"].Value != int64(5) || before["t.password"].Configured {
		t.Errorf("before %+v", before)
	}
	if err != nil || !slices.Equal(changed, []string{"t.count", "t.flag", "t.name"}) ||
		set["t.flag"].Value != false || set["t.count"].Value != int64(9) || set["t.name"].Value != "x" {
		t.Errorf("set %v %v %+v", changed, err, set)
	}
	if resetErr != nil || valueErr != nil || count != int64(5) {
		t.Errorf("reset %v %v %v", count, resetErr, valueErr)
	}
}

func TestSettings_UnknownKeyRefusedAndNothingApplied(t *testing.T) {
	f := newFixture(t)

	_, err := patch(t, f, `{"t.flag":false,"t.nope":1}`)

	var invalid *settings.Invalid
	if !errors.As(err, &invalid) || invalid.Fields["t.nope"] == "" || len(invalid.Fields) != 1 || listed(t, f)["t.flag"].Value != true {
		t.Errorf("%v", err)
	}
}

func TestSettings_EachKindRefusesOtherValues(t *testing.T) {
	f := newFixture(t)

	for key, value := range map[string]string{
		"t.flag": `"true"`, "t.count": `1.5`, "t.name": `3`, "t.password": `42`,
	} {
		_, err := patch(t, f, `{"`+key+`":`+value+`}`)

		var invalid *settings.Invalid
		if !errors.As(err, &invalid) || invalid.Fields[key] == "" {
			t.Errorf("%s=%s: %v", key, value, err)
		}
	}
	_, tooSmall := patch(t, f, `{"t.count":0}`)
	_, tooLong := patch(t, f, `{"t.name":"`+strings.Repeat("x", 5000)+`"}`)
	if tooSmall == nil || tooLong == nil {
		t.Errorf("validator %v, length %v", tooSmall, tooLong)
	}
}

func TestSettings_EmptySecretKeepsStoredValue(t *testing.T) {
	f := newFixture(t)
	if _, err := patch(t, f, `{"t.password":"`+secret+`"}`); err != nil {
		t.Fatal(err)
	}

	changed, err := patch(t, f, `{"t.password":""}`)
	kept, openErr := f.Secret(t.Context(), "t.password")

	if err != nil || len(changed) != 0 || openErr != nil || string(kept) != secret || !listed(t, f)["t.password"].Configured {
		t.Errorf("changed %v %v, kept %q %v", changed, err, kept, openErr)
	}
}

func TestSettings_ExplicitClearRemoves(t *testing.T) {
	f := newFixture(t)
	if _, err := patch(t, f, `{"t.password":"`+secret+`"}`); err != nil {
		t.Fatal(err)
	}

	changed, err := patch(t, f, `{"t.password":null}`)
	gone, openErr := f.Secret(t.Context(), "t.password")

	if err != nil || !slices.Equal(changed, []string{"t.password"}) || openErr != nil || gone != nil || listed(t, f)["t.password"].Configured {
		t.Errorf("changed %v %v, left %q %v", changed, err, gone, openErr)
	}
}

// A secret is stored encrypted for its own key, so a ciphertext moved to
// another setting does not open there.
func TestSettings_SecretStoredEncryptedForItsKey(t *testing.T) {
	f := newFixture(t)
	if _, err := patch(t, f, `{"t.password":"`+secret+`"}`); err != nil {
		t.Fatal(err)
	}
	var plain, rows int
	err := f.pool.QueryRow(t.Context(), `select
		(select count(*) from setting_secret where position(convert_to($1, 'UTF8') in ciphertext) > 0)
			+ (select count(*) from setting where value::text like '%' || $1 || '%'),
		(select count(*) from setting_secret)`, secret).Scan(&plain, &rows)
	if err != nil || plain != 0 || rows != 1 {
		t.Fatalf("plain %d of %d rows: %v", plain, rows, err)
	}
	if _, err := f.pool.Exec(t.Context(), `update setting_secret set key = 't.other_password'`); err != nil {
		t.Fatal(err)
	}

	moved, err := f.Secret(t.Context(), "t.other_password")

	if !errors.Is(err, secretbox.ErrDecrypt) || moved != nil {
		t.Errorf("%q %v", moved, err)
	}
}

// B32: what is in the table but not declared, or no longer valid, is not served.
func TestSettings_OnlyDeclaredAndValidRowsAreRead(t *testing.T) {
	f := newFixture(t)
	_, err := f.pool.Exec(t.Context(), `insert into setting (key, value) values
		('left.over', '"private"'), ('t.count', '-3'), ('t.flag', '"yes"')`)
	if err != nil {
		t.Fatal(err)
	}

	got := listed(t, f)

	if len(got) != 5 || got["t.count"].Value != int64(5) || got["t.flag"].Value != true {
		t.Errorf("%+v", got)
	}
}

func TestNew_RefusesBadDefinitions(t *testing.T) {
	for name, bad := range map[string][]settings.Definition{
		"twice":              {{Key: "a", Kind: settings.Bool, Default: true}, {Key: "a", Kind: settings.Bool, Default: true}},
		"no key":             {{Kind: settings.Bool, Default: true}},
		"unknown kind":       {{Key: "a", Kind: "list"}},
		"default of another": {{Key: "a", Kind: settings.Int, Default: 3}},
		"secret default":     {{Key: "a", Kind: settings.Secret, Default: "x"}},
	} {
		if _, err := settings.New(bad, nil, nil); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := settings.New(settings.Definitions(), nil, nil); err != nil {
		t.Errorf("this build's definitions: %v", err)
	}
}

// S §3.13: the activity refresh interval is how often a play that only moved on
// is announced; it is bounded so that it can be neither a flood nor a stall.
func TestDefinitions_ActivityRefreshIsBounded(t *testing.T) {
	var found settings.Definition
	for _, d := range settings.Definitions() {
		if d.Key == settings.ActivityRefreshSeconds {
			found = d
		}
	}

	if found.Key == "" || found.Kind != settings.Int || found.Default != int64(5) {
		t.Fatalf("definition = %+v", found)
	}
	for value, ok := range map[int64]bool{0: false, 1: true, 300: true, 301: false, -5: false} {
		if err := found.Check(value); (err == nil) != ok {
			t.Errorf("%d: %v", value, err)
		}
	}
}

// docs/SCOPE.md 5.2.
func TestDefinitions_Grouping(t *testing.T) {
	got := map[string]settings.Definition{}
	for _, d := range settings.Definitions() {
		got[d.Key] = d
	}
	tolerance := got[settings.ResumeToleranceSeconds]
	if got[settings.GroupHistory].Default != true || tolerance.Default != int64(60) ||
		tolerance.Check(int64(0)) != nil || tolerance.Check(int64(300)) != nil ||
		tolerance.Check(int64(-1)) == nil || tolerance.Check(int64(301)) == nil {
		t.Errorf("%+v", got)
	}
}
