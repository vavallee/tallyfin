package store_test

import (
	"testing"

	"github.com/vavallee/tallyfin/internal/crypto/secretbox"
	"github.com/vavallee/tallyfin/internal/settings"
	"github.com/vavallee/tallyfin/internal/store"
	"github.com/vavallee/tallyfin/internal/testdb"
)

func TestRekey_IncludesSecretSettings(t *testing.T) {
	ctx := t.Context()
	pool := testdb.New(t)
	sealed, err := keyRing(t, "k1").Seal([]byte("value"), settings.Binding("t.password"))
	if err != nil {
		t.Fatal(err)
	}
	target := store.NewSettings(pool)
	if err := target.Apply(ctx, settings.Changes{SetSecrets: map[string]secretbox.Sealed{"t.password": sealed}}); err != nil {
		t.Fatal(err)
	}
	addCredential(t, pool, keyRing(t, "k1"), 1, "first")

	result, rekeyErr := store.Rekey(ctx, pool, keyRing(t, "k2", "k1"))
	stored, err := target.Secrets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	plain, openErr := keyRing(t, "k2").Open(stored["t.password"], settings.Binding("t.password"))

	if rekeyErr != nil || result != (store.RekeyResult{Total: 2, Rewritten: 2}) || openErr != nil || string(plain) != "value" {
		t.Errorf("%+v %v, %q %v", result, rekeyErr, plain, openErr)
	}
}
