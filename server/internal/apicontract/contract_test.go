// Package apicontract checks the server's HTTP responses against the OpenAPI
// spec it publishes in docs/data/openapi.yml.
//
// Mismatches that already existed are recorded in testdata/baseline.yml. The
// suite fails on a mismatch that is not recorded, and on a recorded one that no
// longer happens, so that fixes get recorded. After changing either side, run:
//
//	go test ./server/internal/apicontract -update
package apicontract

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/routers"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

var update = flag.Bool("update", false, "rewrite testdata/baseline.yml with the current mismatches")

var baselinePath = filepath.Join("testdata", "baseline.yml")

const baselineHeader = `# Known mismatches between the server's responses and docs/data/openapi.yml.
# Shrink this list by fixing the server, or the spec in meshery/schemas, then run:
#   go test ./server/internal/apicontract -update
`

// contractCase is one request and the status it should be answered with.
// Tokens in target and body are replaced with the ids in harness.ids.
type contractCase struct {
	method string
	target string
	body   string
	want   int
	// undocumented marks an endpoint that is not in the spec yet. It is skipped
	// until it is. Any other case fails when its endpoint is not in the spec.
	undocumented bool
}

// name identifies the case in test output and in the baseline.
func (c contractCase) name() string {
	return fmt.Sprintf("%s %s -> %d", c.method, c.target, c.want)
}

// Cases run in order against one server, so those that delete come last.
var contractCases = []contractCase{
	{method: "GET", target: "/api/system/version", want: 200},
	{method: "GET", target: "/api/system/database", want: 200},
	{method: "GET", target: "/api/system/controllers/config", want: 200},

	{method: "GET", target: "/api/registry/models", want: 200},
	{method: "GET", target: "/api/registry/models/kubernetes", want: 200},
	{method: "GET", target: "/api/registry/models/kubernetes/components", want: 200},
	{method: "GET", target: "/api/registry/models/kubernetes/relationships", want: 200},
	{method: "GET", target: "/api/registry/categories", want: 200},
	{method: "GET", target: "/api/registry/components", want: 200},
	{method: "GET", target: "/api/registry/relationships", want: 200},
	{method: "GET", target: "/api/registry/registrants", want: 200},
	{method: "GET", target: "/api/registry/connections", want: 200},
	{method: "GET", target: "/api/registry/connections/{unknownId}", want: 404},

	{method: "GET", target: "/api/identity/orgs", want: 200},
	{method: "GET", target: "/api/identity/orgs/{orgId}/users/keys", want: 200},
	{method: "GET", target: "/api/identity/orgs/{unknownId}/users/keys", want: 404},
	{method: "GET", target: "/api/identity/users/profile", want: 200},
	{method: "GET", target: "/api/identity/users/profile/{userId}", want: 200},
	{method: "GET", target: "/api/identity/users/profile/{unknownId}", want: 404},

	{method: "GET", target: "/api/integrations/connections", want: 200},
	{method: "GET", target: "/api/integrations/connections/{connectionId}", want: 200},
	{method: "GET", target: "/api/integrations/connections/{unknownId}", want: 404},
	{method: "POST", target: "/api/integrations/connections", body: `{`, want: 400},
	{method: "POST", target: "/api/integrations/connections/register", body: `{"kind":"Prometheus","status":"initialize"}`, want: 200},
	{method: "PUT", target: "/api/integrations/connections/{connectionId}", body: `{"name":"prometheus"}`, want: 200},
	{method: "GET", target: "/api/integrations/credentials", want: 200},
	{method: "GET", target: "/api/integrations/credentials/{credentialId}", want: 200},
	{method: "GET", target: "/api/integrations/credentials/{unknownId}", want: 404},
	{method: "POST", target: "/api/integrations/credentials", body: `{`, want: 400},

	{method: "GET", target: "/api/environments?orgId={orgId}", want: 200},
	{method: "GET", target: "/api/environments/{environmentId}?orgId={orgId}", want: 200},
	{method: "GET", target: "/api/environments/{environmentId}/connections", want: 200},
	{method: "GET", target: "/api/environments/{unknownId}?orgId={orgId}", want: 404},
	{method: "GET", target: "/api/environments/not-a-uuid?orgId={orgId}", want: 400},
	{method: "POST", target: "/api/environments", body: `{"name":"qa","organizationId":"{orgId}"}`, want: 201},
	{method: "POST", target: "/api/environments", body: `{`, want: 400},
	{method: "PUT", target: "/api/environments/{environmentId}", body: `{"name":"staging","organizationId":"{orgId}"}`, want: 200},

	{method: "GET", target: "/api/workspaces?orgId={orgId}", want: 200},
	{method: "GET", target: "/api/workspaces/{workspaceId}?orgId={orgId}", want: 200},
	{method: "GET", target: "/api/workspaces/{workspaceId}/environments", want: 200},
	{method: "GET", target: "/api/workspaces/{workspaceId}/designs", want: 200},
	{method: "GET", target: "/api/workspaces/{unknownId}?orgId={orgId}", want: 404},
	{method: "GET", target: "/api/workspaces/not-a-uuid?orgId={orgId}", want: 400},
	{method: "POST", target: "/api/workspaces", body: `{"name":"qa","organizationId":"{orgId}"}`, want: 201},
	{method: "POST", target: "/api/workspaces", body: `{`, want: 400},

	{method: "GET", target: "/api/performance/profiles", want: 200},
	{method: "GET", target: "/api/performance/profiles/{performanceProfileId}", want: 200},
	{method: "GET", target: "/api/performance/profiles/{unknownId}", want: 404},
	{method: "GET", target: "/api/performance/results", want: 200},

	{method: "GET", target: "/api/system/events", want: 200, undocumented: true},
	{method: "GET", target: "/api/pattern", want: 200, undocumented: true},

	{method: "DELETE", target: "/api/environments/{disposableEnvironmentId}", want: 204},
	{method: "DELETE", target: "/api/workspaces/{disposableWorkspaceId}", want: 204},
}

// setup loads the spec and starts a server. The unit test job runs with -short
// and the race detector, which makes parsing the spec slow, so the suite has a
// CI job of its own (api-contract-tests.yml).
func setup(t *testing.T) (routers.Router, *harness) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping the API contract tests in short mode")
	}
	spec, err := loadSpec()
	require.NoError(t, err)
	return spec, newHarness(t)
}

func TestAPIContract(t *testing.T) {
	spec, h := setup(t)
	baseline := readBaseline(t)

	cases := map[string]bool{}
	for _, c := range contractCases {
		name := c.name()
		require.False(t, cases[name], "duplicate case %q", name)
		cases[name] = true

		t.Run(name, func(t *testing.T) {
			req, res := h.do(t, c)
			got, err := violations(spec, req, res, c.want)
			if errors.Is(err, errUndocumented) {
				if *update {
					delete(baseline, name)
				}
				if c.undocumented {
					t.Skip(err)
				}
			}
			require.NoError(t, err)

			if *update {
				delete(baseline, name)
				if len(got) > 0 {
					baseline[name] = got
				}
				return
			}
			drift, fixed := compare(got, baseline[name])
			for _, v := range drift {
				t.Errorf("response does not match the spec: %s", v)
			}
			for _, v := range fixed {
				t.Errorf("no longer happens, remove it from %s: %s", baselinePath, v)
			}
			if len(drift) > 0 {
				t.Logf("response body: %.500s", res.body)
			}
		})
	}

	for name := range baseline {
		if !cases[name] {
			if *update {
				delete(baseline, name)
				continue
			}
			t.Errorf("%s has an entry for %q, which is not a case", baselinePath, name)
		}
	}
	if *update {
		writeBaseline(t, baseline)
	}
}

// TestContractBreakIsCaught breaks a real response in the ways the suite exists
// to catch, and checks that each one is reported as new drift.
func TestContractBreakIsCaught(t *testing.T) {
	spec, h := setup(t)
	c := contractCase{method: "GET", target: "/api/workspaces/{workspaceId}?orgId={orgId}", want: 200}
	req, res := h.do(t, c)
	require.Equal(t, http.StatusOK, res.status, "%s", res.body)
	known, err := violations(spec, req, res, c.want)
	require.NoError(t, err)

	edit := func(change func(body map[string]any)) []byte {
		var body map[string]any
		require.NoError(t, json.Unmarshal(res.body, &body))
		change(body)
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		return raw
	}
	jsonHeader := http.Header{"Content-Type": {"application/json"}}

	for name, tc := range map[string]struct {
		broken response
		want   string
	}{
		"undocumented status": {
			broken: response{http.StatusTeapot, jsonHeader, res.body},
			want:   "status 418 is not documented",
		},
		"documented but wrong status": {
			broken: response{http.StatusNotFound, jsonHeader, res.body},
			want:   "status 404, want 200",
		},
		"wrong content type": {
			broken: response{http.StatusOK, http.Header{"Content-Type": {"text/html"}}, res.body},
			want:   `content type "text/html", want application/json`,
		},
		"removed field": {
			broken: response{http.StatusOK, jsonHeader, edit(func(body map[string]any) { delete(body, "name") })},
			want:   "/name: required",
		},
		"added field": {
			broken: response{http.StatusOK, jsonHeader, edit(func(body map[string]any) { body["title"] = "platform" })},
			want:   "/title: not in the spec",
		},
		"changed type": {
			broken: response{http.StatusOK, jsonHeader, edit(func(body map[string]any) { body["name"] = 7 })},
			want:   "/name: type, got number",
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := violations(spec, req, tc.broken, c.want)
			require.NoError(t, err)
			drift, _ := compare(got, known)
			require.Contains(t, drift, tc.want)
		})
	}
}

func TestCompare(t *testing.T) {
	drift, fixed := compare([]string{"known", "new"}, []string{"known", "gone"})
	require.Equal(t, []string{"new"}, drift)
	require.Equal(t, []string{"gone"}, fixed)

	drift, fixed = compare([]string{"known"}, []string{"known"})
	require.Empty(t, drift)
	require.Empty(t, fixed)
}

func TestCollectProperties(t *testing.T) {
	part := &openapi3.Schema{Properties: openapi3.Schemas{"name": {}}}
	schema := &openapi3.Schema{Properties: openapi3.Schemas{"id": {}}}
	schema.AllOf = openapi3.SchemaRefs{{Value: part}, {Ref: "#/unresolved"}}
	part.AnyOf = openapi3.SchemaRefs{{Value: schema}}

	found := map[string]bool{}
	collectProperties(schema, found, map[*openapi3.Schema]bool{})
	require.Equal(t, map[string]bool{"id": true, "name": true}, found)
}

// compare returns the violations that are not in the baseline, and the
// baseline entries that no longer happen.
func compare(got, known []string) (drift, fixed []string) {
	for _, v := range got {
		if !slices.Contains(known, v) {
			drift = append(drift, v)
		}
	}
	for _, v := range known {
		if !slices.Contains(got, v) {
			fixed = append(fixed, v)
		}
	}
	return drift, fixed
}

func readBaseline(t *testing.T) map[string][]string {
	t.Helper()
	baseline := map[string][]string{}
	raw, err := os.ReadFile(baselinePath)
	if *update && errors.Is(err, os.ErrNotExist) {
		return baseline
	}
	require.NoError(t, err)
	require.NoError(t, yaml.Unmarshal(raw, &baseline))
	return baseline
}

func writeBaseline(t *testing.T, baseline map[string][]string) {
	t.Helper()
	raw, err := yaml.Marshal(baseline)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(baselinePath, append([]byte(baselineHeader), raw...), 0o644))
}
