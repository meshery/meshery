package utils

import (
	"net"
	"testing"
)

func TestIsRestrictedIP_TransitionRanges(t *testing.T) {
	for name, s := range map[string]string{
		"NAT64 well-known":   "64:ff9b::808:808",
		"NAT64 local":        "64:ff9b:1::1",
		"6to4":               "2002:808:808::",
		"discard-only":       "100::1",
		"Teredo":             "2001:0:4136:e378:8000:63bf:3fff:fdd2",
		"Teredo range start": "2001::",
		"Teredo range end":   "2001:0:ffff:ffff:ffff:ffff:ffff:ffff",
	} {
		ip := net.ParseIP(s)
		if ip == nil {
			t.Fatalf("%s: bad IP %q", name, s)
		}
		if !IsRestrictedIP(ip) {
			t.Errorf("%s: IsRestrictedIP(%s) = false; want true", name, s)
		}
	}
	// Negative controls: public IPv6 addresses must not be restricted,
	// including the first address outside the Teredo 2001::/32 range.
	for _, pub := range []string{
		"2606:4700:4700::1111",
		"2001:4860:4860::8888",
		"2001:1::1",
	} {
		if ip := net.ParseIP(pub); IsRestrictedIP(ip) {
			t.Errorf("IsRestrictedIP(%s) = true; want false", ip)
		}
	}
}
