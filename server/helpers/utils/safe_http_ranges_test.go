package utils

import (
	"net"
	"testing"
)

func TestIsRestrictedIP_TransitionRanges(t *testing.T) {
	// The "Teredo" case is the worked example from RFC 4380 section 4
	// (server 65.54.227.120, client 192.0.2.45:40000).
	for name, s := range map[string]string{
		"NAT64 well-known": "64:ff9b::808:808",
		"NAT64 local":      "64:ff9b:1::1",
		"6to4":             "2002:808:808::",
		"Teredo":           "2001:0:4136:e378:8000:63bf:3fff:fdd2",
		"Teredo start":     "2001::",
		"Teredo end":       "2001:0:ffff:ffff:ffff:ffff:ffff:ffff",
		"discard-only":     "100::1",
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
	// including global unicast addresses just outside Teredo's 2001::/32.
	for _, s := range []string{
		"2606:4700:4700::1111",
		"2001:200::1",
		"2001:4860:4860::8888",
	} {
		if ip := net.ParseIP(s); IsRestrictedIP(ip) {
			t.Errorf("IsRestrictedIP(%s) = true; want false", ip)
		}
	}
}
