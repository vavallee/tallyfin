package netpolicy_test

import (
	"errors"
	"net/netip"
	"testing"

	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
)

var bothPolicies = []netpolicy.Policy{netpolicy.OperatorService, netpolicy.Public}

func check(p netpolicy.Policy, address string) error {
	return p.Check(netip.MustParseAddr(address))
}

func TestPolicy_RefusedRanges(t *testing.T) {
	refused := map[string][]string{
		"link-local":      {"169.254.0.1", "169.254.255.254", "fe80::1"},
		"metadata":        {"169.254.169.254", "100.100.100.200", "168.63.129.16", "192.0.0.192", "fd00:ec2::254", "fd20:ce::254"},
		"this network":    {"0.0.0.0", "0.1.2.3", "::"},
		"multicast":       {"224.0.0.1", "239.255.255.250", "ff02::1"},
		"reserved":        {"240.0.0.1", "255.255.255.255", "192.0.0.8", "192.88.99.1", "198.18.0.1", "100::1", "fec0::1", "2001:2::1", "5f00::1", "4000::1"},
		"documentation":   {"192.0.2.1", "198.51.100.1", "203.0.113.1", "2001:db8::1", "3fff::1"},
		"IPv4-mapped":     {"::ffff:169.254.169.254", "::ffff:0.0.0.0", "::ffff:224.0.0.1", "::ffff:100.100.100.200"},
		"NAT64":           {"64:ff9b::a9fe:a9fe", "64:ff9b::808:808", "64:ff9b:1::1"},
		"6to4":            {"2002:a9fe:a9fe::1"},
		"Teredo":          {"2001:0:4136:e378::1"},
		"IPv4-compatible": {"::8.8.8.8", "::127.0.0.1", "::2"},
		"zone id":         {"fe80::1%eth0", "::1%lo", "2606:4700::1%eth0"},
	}
	for name, addresses := range refused {
		for _, address := range addresses {
			for _, p := range bothPolicies {
				if err := check(p, address); !errors.Is(err, netpolicy.ErrAddressRefused) {
					t.Errorf("%s: %s under %s = %v, want refused", name, address, p, err)
				}
			}
		}
	}
}

func TestPolicy_PrivateAddressesOnlyForOperatorService(t *testing.T) {
	for _, address := range []string{"10.1.2.3", "172.16.0.1", "172.31.255.254", "192.168.1.10", "100.64.0.1", "127.0.0.1", "::1", "fd12:3456::1", "::ffff:192.168.1.10"} {
		if err := check(netpolicy.OperatorService, address); err != nil {
			t.Errorf("operator-service refused %s: %v", address, err)
		}
		if err := check(netpolicy.Public, address); !errors.Is(err, netpolicy.ErrAddressRefused) {
			t.Errorf("public allowed %s", address)
		}
	}
}

func TestPolicy_PublicUnicastAllowedByBoth(t *testing.T) {
	for _, address := range []string{"8.8.8.8", "1.1.1.1", "172.32.0.1", "100.128.0.1", "2606:4700::1111", "::ffff:8.8.8.8"} {
		for _, p := range bothPolicies {
			if err := check(p, address); err != nil {
				t.Errorf("%s refused %s: %v", p, address, err)
			}
		}
	}
}

func TestPolicy_UnknownPolicyAndInvalidAddressRefuse(t *testing.T) {
	if check(netpolicy.Policy("anything"), "8.8.8.8") == nil || check("", "8.8.8.8") == nil {
		t.Error("an unknown policy allowed an address")
	}
	if netpolicy.Public.Check(netip.Addr{}) == nil {
		t.Error("the zero address was allowed")
	}
}
