package auth_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/auth"
)

// cheap keeps tests fast where the costs are not what is tested.
var cheap = auth.Params{MemoryKiB: 8 * 1024, Iterations: 1, Parallelism: 1}

func TestDefaultParams(t *testing.T) {
	if auth.DefaultParams != (auth.Params{MemoryKiB: 64 * 1024, Iterations: 3, Parallelism: 2}) {
		t.Errorf("DefaultParams = %+v", auth.DefaultParams)
	}
}

func TestHasher_VerifiesWhatItHashed(t *testing.T) {
	h := auth.NewHasher(cheap)
	hash, err := h.Hash(t.Context(), "correct horse battery")
	if err != nil || !strings.HasPrefix(hash, "argon2id$v=19$m=8192,t=1,p=1$") {
		t.Fatalf("Hash = %q, %v", hash, err)
	}
	again, _ := h.Hash(t.Context(), "correct horse battery")

	right, rehash, err := h.Verify(t.Context(), hash, "correct horse battery")
	wrong, _, _ := h.Verify(t.Context(), hash, "correct horse batterz")

	if !right || rehash || err != nil || wrong || again == hash {
		t.Errorf("right %v rehash %v err %v wrong %v same salt %v", right, rehash, err, wrong, again == hash)
	}
}

func TestHasher_AsksForRehashWhenTheCostsChanged(t *testing.T) {
	old, err := auth.NewHasher(cheap).Hash(t.Context(), "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	raised := auth.NewHasher(auth.Params{MemoryKiB: 8 * 1024, Iterations: 2, Parallelism: 1})

	ok, rehash, err := raised.Verify(t.Context(), old, "correct horse battery")

	if !ok || !rehash || err != nil {
		t.Errorf("ok %v rehash %v err %v", ok, rehash, err)
	}
}

func TestHasher_RefusesPasswordsOutOfBounds(t *testing.T) {
	h := auth.NewHasher(cheap)
	for _, password := range []string{"elevenchars", strings.Repeat("a", 257)} {
		if _, err := h.Hash(t.Context(), password); !errors.Is(err, auth.ErrPasswordLength) {
			t.Errorf("%d bytes: %v", len(password), err)
		}
	}
}

// A stored hash is data: its costs must not be able to exhaust memory or make
// checking free.
func TestHasher_RefusesStoredHashesItShouldNotTrust(t *testing.T) {
	h := auth.NewHasher(cheap)
	good, _ := h.Hash(t.Context(), "correct horse battery")
	for _, stored := range []string{
		"", "plaintext", strings.Replace(good, "m=8192", "m=4194304", 1),
		strings.Replace(good, "m=8192", "m=8", 1), strings.Replace(good, "t=1", "t=0", 1),
		strings.Replace(good, "p=1", "p=1x", 1), good + "$more",
	} {
		ok, rehash, err := h.Verify(t.Context(), stored, "correct horse battery")
		if ok || rehash || err != nil {
			t.Errorf("%q: ok %v rehash %v err %v", stored, ok, rehash, err)
		}
	}
}

func TestHasher_RunsAtMostFourAtOnce(t *testing.T) {
	h := auth.NewHasher(auth.Params{MemoryKiB: 64 * 1024, Iterations: 4, Parallelism: 1})
	running, stop := context.WithCancel(t.Context())
	defer stop()
	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			for running.Err() == nil {
				_, _ = h.Hash(running, "correct horse battery")
			}
		})
	}
	// While four loops hold the four slots, a caller who cannot wait is turned
	// away. The slots are briefly free between hashes, so allow some tries.
	var err error
	for deadline := time.Now().Add(10 * time.Second); !errors.Is(err, auth.ErrBusy) && time.Now().Before(deadline); {
		short, cancel := context.WithTimeout(t.Context(), time.Millisecond)
		_, err = h.Hash(short, "correct horse battery")
		cancel()
	}
	stop()
	group.Wait()

	if !errors.Is(err, auth.ErrBusy) {
		t.Errorf("fifth caller: %v", err)
	}
}
