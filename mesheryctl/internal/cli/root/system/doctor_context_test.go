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
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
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
	got := doctorContextSummary("B", ctx, doctorTokenConfigured)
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

	noToken := &config.Context{Endpoint: "http://a:9081", Platform: "docker"}
	noTokenCfg := &config.MesheryCtlConfig{Contexts: map[string]config.Context{"A": *noToken}}
	none := doctorContextSummary("A", noToken, doctorTokenState(noTokenCfg, "A"))
	if !strings.Contains(none, "Token    : not set") {
		t.Fatalf("expected 'Token    : not set':\n%s", none)
	}
	if strings.Contains(none, "Provider :") {
		t.Fatalf("unexpected Provider line:\n%s", none)
	}
}

// A context that names a token whose file does not exist must not be reported
// as configured: the auth check later says the token was not found.
func TestDoctorTokenState(t *testing.T) {
	dir := t.TempDir()
	present := filepath.Join(dir, "present.json")
	if err := os.WriteFile(present, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "missing.json")
	underFile := filepath.Join(present, "auth.json")
	origAuth, origFolder := utils.AuthConfigFile, utils.MesheryFolder
	utils.AuthConfigFile, utils.MesheryFolder = filepath.Join(dir, "auth.json"), dir
	t.Cleanup(func() { utils.AuthConfigFile, utils.MesheryFolder = origAuth, origFolder })

	tokens := []config.Token{
		{Name: "present", Location: present},
		{Name: "missing", Location: missing},
		{Name: "directory", Location: dir},
		{Name: "under-file", Location: underFile},
		{Name: "no-location"},
	}
	tests := map[string]struct {
		token string
		want  string
	}{
		"no token":                  {"", "not set"},
		"token file exists":         {"present", "configured"},
		"token file is missing":     {"missing", "missing not found at " + missing},
		"token not in meshconfig":   {"default", "default not found at " + utils.AuthConfigFile},
		"token path is a directory": {"directory", "directory at " + dir + " is not a regular file"},
		// Requests read an entry with no location as the Meshery folder
		// itself, which is not a token file either.
		"token entry without location": {"no-location", "no-location at " + dir + " is not a regular file"},
		// A path below a regular file fails with "not a directory", not
		// "does not exist", so its reason is shown.
		"token path cannot be checked": {"under-file", "under-file cannot be checked at " + underFile + ": "},
	}
	if runtime.GOOS == "windows" {
		// Windows reports a path below a file as not found, which doctor
		// prints as "not found", so this case only holds elsewhere.
		delete(tests, "token path cannot be checked")
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			cfg := &config.MesheryCtlConfig{
				Contexts: map[string]config.Context{"local": {Token: tt.token}},
				Tokens:   tokens,
			}
			got := doctorTokenState(cfg, "local")
			// A want ending in ": " is a prefix; the OS error follows it.
			prefixMatch := strings.HasSuffix(tt.want, ": ") && strings.HasPrefix(got, tt.want)
			if got != tt.want && !prefixMatch {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}
