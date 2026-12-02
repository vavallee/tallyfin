package store_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/crypto/secretbox"
	"github.com/vavallee/tallyfin/internal/store"
	"github.com/vavallee/tallyfin/internal/testdb"
)

func keyRing(t *testing.T, ids ...string) *secretbox.Ring {
	t.Helper()
	keys := make([]secretbox.Key, len(ids))
	for i, id := range ids {
		keys[i] = secretbox.Key{ID: id, Material: bytes.Repeat([]byte(id[len(id)-1:]), 32)}
	}
	r, err := secretbox.NewRing(keys...)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// addCredential stores a sealed secret and the upstream that owns it.
func addCredential(t *testing.T, pool *pgxpool.Pool, ring *secretbox.Ring, upstream int64, secret string) {
	t.Helper()
	sealed, err := ring.Seal([]byte(secret), secretbox.Binding{Type: "jellyfin_api_key", OwnerID: upstream})
	if err != nil {
		t.Fatal(err)
	}
	exec(t, pool, `with c as (
			insert into credential (type, key_id, ciphertext) values ('jellyfin_api_key', $1, $2) returning id)
		insert into upstream (id, kind, base_url, credential_id)
		overriding system value select $3, 'jellyfin', 'http://jellyfin.invalid', id from c`,
		sealed.KeyID, sealed.Ciphertext, upstream)
}

func openCredential(t *testing.T, pool *pgxpool.Pool, ring *secretbox.Ring, upstream int64) (keyID, secret string) {
	t.Helper()
	var sealed secretbox.Sealed
	err := pool.QueryRow(t.Context(), `select c.key_id, c.ciphertext from credential c
		join upstream u on u.credential_id = c.id where u.id = $1`, upstream).Scan(&sealed.KeyID, &sealed.Ciphertext)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := ring.Open(sealed, secretbox.Binding{Type: "jellyfin_api_key", OwnerID: upstream})
	if err != nil {
		t.Fatalf("open upstream %d: %v", upstream, err)
	}
	return sealed.KeyID, string(plain)
}

func TestRekey_RewritesAllCiphertextsOffline(t *testing.T) {
	pool := testdb.New(t)
	addCredential(t, pool, keyRing(t, "k1"), 1, "first")
	addCredential(t, pool, keyRing(t, "k1"), 2, "second")
	addCredential(t, pool, keyRing(t, "k2"), 3, "already-new")

	result, err := store.Rekey(t.Context(), pool, keyRing(t, "k2", "k1"))
	if err != nil {
		t.Fatalf("Rekey: %v", err)
	}

	if result != (store.RekeyResult{Total: 3, Rewritten: 2}) {
		t.Errorf("result = %+v", result)
	}
	onlyNew := keyRing(t, "k2") // k1 can now be removed
	for upstream, want := range map[int64]string{1: "first", 2: "second", 3: "already-new"} {
		if keyID, secret := openCredential(t, pool, onlyNew, upstream); keyID != "k2" || secret != want {
			t.Errorf("upstream %d: %s %q", upstream, keyID, secret)
		}
	}
}

func TestRekey_AllOrNothing(t *testing.T) {
	pool := testdb.New(t)
	addCredential(t, pool, keyRing(t, "k1"), 1, "first")
	addCredential(t, pool, keyRing(t, "k3"), 2, "key-not-in-ring")

	_, err := store.Rekey(t.Context(), pool, keyRing(t, "k2", "k1"))

	if !errors.Is(err, secretbox.ErrUnknownKey) {
		t.Fatalf("err = %v, want ErrUnknownKey", err)
	}
	if keyID, _ := openCredential(t, pool, keyRing(t, "k1"), 1); keyID != "k1" {
		t.Errorf("upstream 1 was rewritten under %s by a failed rekey", keyID)
	}
}

func TestRekey_RefusesACredentialWithoutAnOwner(t *testing.T) {
	pool := testdb.New(t)
	exec(t, pool, `insert into credential (type, key_id, ciphertext) values ('t', 'k1', '\x00')`)

	_, err := store.Rekey(t.Context(), pool, keyRing(t, "k1"))

	if !errors.Is(err, store.ErrOrphanCredential) {
		t.Errorf("err = %v, want ErrOrphanCredential", err)
	}
}

func TestSchema_CredentialBelongsToOneUpstream(t *testing.T) {
	pool := testdb.New(t)
	addCredential(t, pool, keyRing(t, "k1"), 1, "x")

	// An explicit id, so the primary key cannot be what refuses the row.
	expectState(t, pool, uniqueViolation, `insert into upstream (id, kind, base_url, credential_id)
		overriding system value
		select 2, 'jellyfin', 'http://other.invalid', credential_id from upstream`)
}
