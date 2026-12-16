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

import (
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
)

func TestDoctorContextSummary(t *testing.T) {
	// Every line must come from this one context, and the endpoint must be the
	// normalised effective endpoint (trailing slash trimmed).
	ctx := &config.Context{
		Endpoint: "http://b-endpoint:9081/",
		Platform: "kubernetes",
		Provider: "Meshery",
		Token:    "secret",
	}
	got := doctorContextSummary("B", ctx)
	for _, want := range []string{
		"Context  : B",
		"Platform : kubernetes",
		"Endpoint : http://b-endpoint:9081",
		"Provider : Meshery",
		"Token    : configured",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("summary missing %q\n---\n%s", want, got)
		}
	}
	if strings.Contains(got, "9081/") {
		t.Fatalf("endpoint not normalised:\n%s", got)
	}

	none := doctorContextSummary("A", &config.Context{Endpoint: "http://a:9081", Platform: "docker"})
	if !strings.Contains(none, "Token    : not set") {
		t.Fatalf("expected 'Token    : not set':\n%s", none)
	}
	if strings.Contains(none, "Provider :") {
		t.Fatalf("unexpected Provider line:\n%s", none)
	}
}
