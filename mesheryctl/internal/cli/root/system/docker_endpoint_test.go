// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package system

import "testing"

// TestIsLocalhostEndpoint pins the guard that replaced the unchecked
// strings.Split(endpoint, ":")[1] in runDockerHealthChecks: a missing or
// colon-less endpoint must not panic, and only a real localhost host counts as
// localhost.
func TestIsLocalhostEndpoint(t *testing.T) {
	cases := []struct {
		name     string
		endpoint string
		want     bool
	}{
		{"empty endpoint is not localhost", "", false},
		{"colon-less host is not localhost", "localhost", false},
		{"localhost url is localhost", "http://localhost:9081", true},
		{"remote endpoint is not localhost", "http://203.0.113.5:9081", false},
		{"ipv4 loopback endpoint is localhost", "http://127.0.0.1:9081", true},
		{"any 127.0.0.0/8 address is loopback", "http://127.0.0.2:9081", true},
		{"ipv6 loopback endpoint is localhost", "http://[::1]:9081", true},
		{"a hostname that only starts with localhost is not localhost", "http://localhost.example.com:9081", false},
		// isLoopbackHost compares localhost case-insensitively, so this is local
		// now although the old == "localhost" check treated it as remote.
		{"uppercase localhost url is localhost", "http://LOCALHOST:9081", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isLocalhostEndpoint(tc.endpoint); got != tc.want {
				t.Errorf("isLocalhostEndpoint(%q) = %v, want %v", tc.endpoint, got, tc.want)
			}
		})
	}
}
