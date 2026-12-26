package utils

import (
	"net"
	"testing"
)

func TestIsRestrictedIP_TransitionRanges(t *testing.T) {
	for name, s := range map[string]string{
		"NAT64 well-known": "64:ff9b::808:808",
		"NAT64 local":      "64:ff9b:1::1",
		"6to4":             "2002:808:808::",
		"discard-only":     "100::1",
		"Teredo":           "2001:0:4136:e378:8000:63bf:3fff:fdd2",
	} {
		ip := net.ParseIP(s)
		if ip == nil {
			t.Fatalf("%s: bad IP %q", name, s)
		}
		if !IsRestrictedIP(ip) {
			t.Errorf("%s: IsRestrictedIP(%s) = false; want true", name, s)
		}
	}
	// Negative control: a public IPv6 address must not be restricted.
	for _, pub := range []string{"2606:4700:4700::1111", "2001:4860:4860::8888"} {
		if ip := net.ParseIP(pub); IsRestrictedIP(ip) {
			t.Errorf("IsRestrictedIP(%s) = true; want false", ip)
		}
	}
}
