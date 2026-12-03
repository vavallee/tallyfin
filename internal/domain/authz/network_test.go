package authz_test

import (
	"testing"

	"github.com/vavallee/tallyfin/internal/domain/authz"
)

func TestDecide_ListedNetworkNeedsNoCredentialOnlyWhereDeclared(t *testing.T) {
	open := authz.Route{Method: "GET", Path: "/metrics", Data: authz.NoData, Networks: true}
	for name, c := range map[string]struct {
		networks, from bool
		want           authz.Decision
	}{
		"declared and listed": {true, true, authz.Allow},
		"declared, elsewhere": {true, false, authz.Unauthenticated},
		"not declared":        {false, true, authz.Unauthenticated},
	} {
		route := open
		route.Networks, route.FromNetwork = c.networks, c.from

		if got := authz.Decide(authz.Principal{}, route); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

// Only a read of nothing that belongs to a user may be opened to a network.
func TestValidate_NetworksOnlyForReadsOfNoUserData(t *testing.T) {
	for name, route := range map[string]authz.Route{
		"change":    {Method: "POST", Path: "/x", Data: authz.NoData, Networks: true},
		"user data": {Method: "GET", Path: "/x", Data: authz.AllData, Networks: true},
		"own data":  {Method: "GET", Path: "/x", Data: authz.OwnData, Networks: true},
	} {
		if authz.Validate(route) == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if err := authz.Validate(authz.Route{Method: "GET", Path: "/x", Data: authz.NoData, Networks: true}); err != nil {
		t.Error(err)
	}
}
