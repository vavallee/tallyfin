package store_test

import (
	"regexp"
	"testing"

	"github.com/vavallee/tallyfin/internal/store"
	"github.com/vavallee/tallyfin/internal/testdb"
)

func TestInstallID_IsMadeOnceAndKept(t *testing.T) {
	pool := testdb.New(t)

	first, errFirst := store.InstallID(t.Context(), pool)
	second, errSecond := store.InstallID(t.Context(), pool)

	if errFirst != nil || errSecond != nil || first != second ||
		!regexp.MustCompile(`^[0-9a-f-]{36}$`).MatchString(first) {
		t.Errorf("%q %v, %q %v", first, errFirst, second, errSecond)
	}
}
