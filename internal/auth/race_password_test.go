package auth_test

import (
	"context"
	"errors"
	"testing"

	"github.com/vavallee/tallyfin/internal/auth"
)

// meanwhile runs once, between a sign-in's password check and what it does
// next, as another request might.
type meanwhile struct {
	auth.Store
	then func()
}

func (m *meanwhile) LocalAccount(ctx context.Context, name string) (auth.Account, error) {
	account, err := m.Store.LocalAccount(ctx, name)
	if then := m.then; then != nil {
		m.then = nil
		then()
	}
	return account, err
}

// A password change ends every session. A sign-in already past its check of the
// old password must not start one afterwards, and its rehash must not write
// the old password back.
func TestSignIn_OvertakenByAPasswordChangeStartsNothing(t *testing.T) {
	for name, params := range map[string]auth.Params{
		"same costs":   cheap,
		"raised costs": {MemoryKiB: 8 * 1024, Iterations: 2, Parallelism: 1},
	} {
		f := newFixture(t, cheap)
		f.owner(t)
		store := &meanwhile{Store: f.store, then: func() {
			if _, err := f.service.ResetPassword(f.ctx, "owner", "a whole new password"); err != nil {
				t.Error(err)
			}
		}}
		slow := auth.New(auth.Config{Store: store, Keys: testRing(t), Hasher: auth.NewHasher(params)})

		_, err := slow.SignIn(f.ctx, "owner", password, home)

		sessions := f.text(t, `select id::text from session where revoked_at is null`)
		_, newOne := f.service.SignIn(f.ctx, "owner", "a whole new password", home)
		if !errors.Is(err, auth.ErrCredentials) || len(sessions) != 0 || newOne != nil {
			t.Errorf("%s: sign-in %v, live sessions %v, new password %v", name, err, sessions, newOne)
		}
	}
}

func (m *meanwhile) AccountByID(ctx context.Context, id int64) (auth.Account, error) {
	account, err := m.Store.AccountByID(ctx, id)
	if then := m.then; then != nil {
		m.then = nil
		then()
	}
	return account, err
}

// The operator resets a password because someone else may know the old one. A
// change that someone had already started must not undo the reset.
func TestChangePassword_OvertakenByAResetChangesNothing(t *testing.T) {
	f := newFixture(t, cheap)
	id := f.owner(t)
	store := &meanwhile{Store: f.store, then: func() {
		if _, err := f.service.ResetPassword(f.ctx, "owner", "set by the operator"); err != nil {
			t.Error(err)
		}
	}}
	slow := auth.New(auth.Config{Store: store, Keys: testRing(t), Hasher: auth.NewHasher(cheap)})

	_, err := slow.ChangePassword(f.ctx, id, password, "set by someone else", home)

	sessions := f.text(t, `select id::text from session where revoked_at is null`)
	_, operator := f.service.SignIn(f.ctx, "owner", "set by the operator", home)
	if !errors.Is(err, auth.ErrCredentials) || len(sessions) != 0 || operator != nil {
		t.Errorf("change %v, live sessions %v, the operator's password %v", err, sessions, operator)
	}
}

func (m *meanwhile) CreateToken(ctx context.Context, token auth.NewToken) (int64, error) {
	if then := m.then; then != nil {
		m.then = nil
		then()
	}
	return m.Store.CreateToken(ctx, token)
}
