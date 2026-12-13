package policies

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

// newestKubernetesVersions returns the two newest Kubernetes versions that ship
// relationship definitions, so a model sync does not break the test.
func newestKubernetesVersions(t *testing.T) (newer, older string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(repoRoot(t), "models", "kubernetes", "*", "v1.0.0", "relationships", "*.json"))
	if err != nil {
		t.Fatalf("globbing kubernetes relationship definitions: %v", err)
	}
	seen := map[string]bool{}
	var versions []string
	for _, file := range files {
		version := filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(file))))
		if !seen[version] {
			seen[version] = true
			versions = append(versions, version)
		}
	}
	if len(versions) < 2 {
		t.Fatalf("need two kubernetes versions with relationship definitions, found %v", versions)
	}
	sort.Slice(versions, func(i, j int) bool { return versionLess(versions[i], versions[j]) })
	return versions[len(versions)-1], versions[len(versions)-2]
}

// registeredKubernetesRelationships loads every Kubernetes relationship
// definition shipped for version and gives each a distinct id, as registration
// does, so that two versions of one definition are two registry rows.
func registeredKubernetesRelationships(t *testing.T, version string) []map[string]any {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(repoRoot(t), "models", "kubernetes", version, "v1.0.0", "relationships", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no relationship definitions for kubernetes %s: %v", version, err)
	}
	rels := make([]map[string]any, 0, len(files))
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("reading %s: %v", file, err)
		}
		var rel map[string]any
		if err := json.Unmarshal(raw, &rel); err != nil {
			t.Fatalf("parsing %s: %v", file, err)
		}
		rel["id"] = uuid.NewV5(uuid.NamespaceURL, version+"/"+filepath.Base(file)).String()
		rels = append(rels, rel)
	}
	return rels
}

func modelVersionScopeDesign(version string) map[string]any {
	model := map[string]any{
		"name":    "kubernetes",
		"version": "v1.0.0",
		"model":   map[string]any{"version": version},
	}
	return map[string]any{
		"id":            "00000000-0000-0000-0000-000000000001",
		"name":          "service-and-deployment",
		"schemaVersion": "designs.meshery.io/v1beta1",
		"version":       "0.0.1",
		"components": []any{
			map[string]any{
				"id":            "aaaaaaaa-0000-0000-0000-000000000003",
				"displayName":   "prod",
				"component":     map[string]any{"kind": "Namespace", "version": "v1"},
				"model":         model,
				"configuration": map[string]any{"metadata": map[string]any{"name": "prod"}},
			},
			map[string]any{
				"id":          "aaaaaaaa-0000-0000-0000-000000000001",
				"displayName": "web",
				"component":   map[string]any{"kind": "Service", "version": "v1"},
				"model":       model,
				"configuration": map[string]any{
					"metadata": map[string]any{"name": "web", "namespace": "prod"},
					"spec": map[string]any{
						"selector": map[string]any{"app": "web"},
						"ports":    []any{map[string]any{"port": 80, "targetPort": 8080, "protocol": "TCP"}},
					},
				},
			},
			map[string]any{
				"id":          "aaaaaaaa-0000-0000-0000-000000000002",
				"displayName": "web",
				"component":   map[string]any{"kind": "Deployment", "version": "apps/v1"},
				"model":       model,
				"configuration": map[string]any{
					"metadata": map[string]any{"name": "web", "namespace": "prod"},
					"spec": map[string]any{
						"selector": map[string]any{"matchLabels": map[string]any{"app": "web"}},
						"template": map[string]any{
							"metadata": map[string]any{"labels": map[string]any{"app": "web"}},
							"spec": map[string]any{
								"containers": []any{map[string]any{
									"name":  "web",
									"image": "nginx",
									"ports": []any{map[string]any{"containerPort": 8080, "protocol": "TCP"}},
								}},
							},
						},
					},
				},
			},
		},
		"relationships": []any{},
		"preferences":   map[string]any{},
	}
}

// toJSONValue round-trips v through JSON so Go-typed and map-based results
// can be inspected the same way.
func toJSONValue(t *testing.T, v any, out any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("encoding: %v", err)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		t.Fatalf("decoding: %v", err)
	}
}

// evaluatedDesign is the part of an evaluated design the tests compare.
type evaluatedDesign struct {
	Components []struct {
		ID        string `json:"id"`
		Component struct {
			Kind string `json:"kind"`
		} `json:"component"`
	} `json:"components"`
	Relationships []map[string]any `json:"relationships"`
}

func evaluateWithRego(t *testing.T, design map[string]any, rels []map[string]any) evaluatedDesign {
	t.Helper()
	pq := prepareOPAQuery(t, "data.relationship_evaluation_policy.evaluate", design, map[string]any{"relationships": rels})
	rs, err := pq.Eval(context.Background())
	if err != nil {
		t.Fatalf("rego evaluation: %v", err)
	}
	if len(rs) == 0 || len(rs[0].Expressions) == 0 {
		t.Fatal("rego evaluation returned no result")
	}
	var result struct {
		Design evaluatedDesign `json:"design"`
	}
	toJSONValue(t, rs[0].Expressions[0].Value, &result)
	return result.Design
}

func evaluateWithGo(t *testing.T, design map[string]any, rels []map[string]any) evaluatedDesign {
	t.Helper()
	var typedDesign pattern.PatternFile
	toJSONValue(t, design, &typedDesign)
	var typedRels []*relationship.RelationshipDefinition
	toJSONValue(t, rels, &typedRels)

	log, err := logger.New("model-version-scope", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("logger: %v", err)
	}
	resp, err := NewGoEngine(log).EvaluateDesign(typedDesign, typedRels)
	if err != nil {
		t.Fatalf("go evaluation: %v", err)
	}
	assertWasmMatches(t, typedDesign, typedRels, resp)

	var result evaluatedDesign
	toJSONValue(t, resp.Design, &result)
	return result
}

// relationshipSummaries describes each relationship by the kinds it connects,
// since the Rego engine seeds relationship and added component ids with the
// evaluation time.
func relationshipSummaries(t *testing.T, design evaluatedDesign) []string {
	t.Helper()
	kinds := make(map[string]string, len(design.Components))
	for _, c := range design.Components {
		kinds[c.ID] = c.Component.Kind
	}
	summaries := make([]string, 0, len(design.Relationships))
	for _, rel := range design.Relationships {
		var r struct {
			Kind    string `json:"kind"`
			Type    string `json:"type"`
			SubType string `json:"subType"`
			Status  string `json:"status"`
			Model   struct {
				Model struct {
					Version string `json:"version"`
				} `json:"model"`
			} `json:"model"`
			Selectors []struct {
				Allow struct {
					From []struct {
						ID string `json:"id"`
					} `json:"from"`
					To []struct {
						ID string `json:"id"`
					} `json:"to"`
				} `json:"allow"`
			} `json:"selectors"`
		}
		toJSONValue(t, rel, &r)
		from, to := "", ""
		if len(r.Selectors) > 0 && len(r.Selectors[0].Allow.From) > 0 && len(r.Selectors[0].Allow.To) > 0 {
			from, to = kinds[r.Selectors[0].Allow.From[0].ID], kinds[r.Selectors[0].Allow.To[0].ID]
		}
		summaries = append(summaries, fmt.Sprintf("%s/%s/%s %s %s->%s %s", r.Kind, r.Type, r.SubType, r.Status, from, to, r.Model.Model.Version))
	}
	sort.Strings(summaries)
	return summaries
}

func assertDistinctIDs(t *testing.T, rels []map[string]any) {
	t.Helper()
	seen := make(map[any]bool, len(rels))
	for _, rel := range rels {
		if seen[rel["id"]] {
			t.Errorf("relationship id %v appears more than once", rel["id"])
		}
		seen[rel["id"]] = true
	}
}

// TestEvaluationUsesNewestRegisteredModelVersion registers two Kubernetes
// versions and checks that both engines identify exactly what they identify
// when only the newest version is registered, whatever the registry order.
func TestEvaluationUsesNewestRegisteredModelVersion(t *testing.T) {
	newerVersion, olderVersion := newestKubernetesVersions(t)
	newer := registeredKubernetesRelationships(t, newerVersion)
	older := registeredKubernetesRelationships(t, olderVersion)

	engines := map[string]func(*testing.T, map[string]any, []map[string]any) evaluatedDesign{
		"rego": evaluateWithRego,
		"go":   evaluateWithGo,
	}
	for name, evaluate := range engines {
		t.Run(name, func(t *testing.T) {
			want := relationshipSummaries(t, evaluate(t, modelVersionScopeDesign(newerVersion), newer))
			if !strings.Contains(strings.Join(want, "\n"), "edge/non-binding/network") {
				t.Fatalf("newest version alone identified no network edge: %v", want)
			}

			registries := map[string][]map[string]any{
				"newest registered first": append(append([]map[string]any{}, newer...), older...),
				"oldest registered first": append(append([]map[string]any{}, older...), newer...),
			}
			for order, rels := range registries {
				got := evaluate(t, modelVersionScopeDesign(newerVersion), rels)
				assertDistinctIDs(t, got.Relationships)
				if summaries := relationshipSummaries(t, got); strings.Join(summaries, "\n") != strings.Join(want, "\n") {
					t.Errorf("%s:\n got %v\nwant %v", order, summaries, want)
				}
			}
		})
	}
}

func TestVersionLess(t *testing.T) {
	ascending := []string{
		"",
		"*",
		"1.0.0-100000000000000000000",
		"1.0.0-99999999999999999999",
		"agent",
		"datadog-3.227.1",
		"v01.2.3",
		"v1.2",
		"1.0.0-999999999999999999",
		"1.0.0-alpha",
		"1.0.0-alpha.1",
		"1.0.0-alpha.beta",
		"1.0.0-beta",
		"1.0.0-beta.2",
		"1.0.0-beta.11",
		"1.0.0-rc.1",
		"1.0.0",
		"1.0.0+build.1",
		"1.0.0+build.2",
		"v1.0.0",
		"v1.9.0",
		"v1.10.0",
		"v1.38.0-rc.1",
		"v1.38.0",
	}
	for i, a := range ascending {
		for j, b := range ascending {
			if got := versionLess(a, b); got != (i < j) {
				t.Errorf("versionLess(%q, %q) = %v, want %v", a, b, got, i < j)
			}
		}
	}
}

// TestVersionOrderMatchesRego checks that versionLess and core_utils.version_less
// agree on hand-picked edge cases and on every model version shipped in models/.
func TestVersionOrderMatchesRego(t *testing.T) {
	versions := map[string]bool{}
	dirs, err := filepath.Glob(filepath.Join(repoRoot(t), "models", "*", "*"))
	if err != nil {
		t.Fatalf("globbing model versions: %v", err)
	}
	for _, dir := range dirs {
		versions[filepath.Base(dir)] = true
	}
	for _, v := range []string{"", "v1.0.0", "1.0.0", "1.0.0+build.1", "1.0.0-01", "v01.2.3", "1.0.0-rc.1", "1.0.0-alpha.10", "1.0.0-alpha.9", "vv1.0.0", "V1.0.0", "1.0.0+build.2", "1.0.0-999999999999999999", "1.0.0-99999999999999999999", "1.0.0-100000000000000000000", "100000000000000000000.0.0"} {
		versions[v] = true
	}
	sorted := make([]string, 0, len(versions))
	for v := range versions {
		sorted = append(sorted, v)
	}
	sort.Slice(sorted, func(i, j int) bool { return versionLess(sorted[i], sorted[j]) })

	// Both orders are total, so agreeing on every adjacent pair of the Go
	// order means agreeing on every pair.
	pq := prepareOPAQuery(t, `{[a, b] |
		some i in numbers.range(0, count(input.versions) - 2)
		a := input.versions[i]
		b := input.versions[i + 1]
		not data.core_utils.version_less(a, b)
	} | {[b, a] |
		some i in numbers.range(0, count(input.versions) - 2)
		a := input.versions[i]
		b := input.versions[i + 1]
		data.core_utils.version_less(b, a)
	}`, map[string]any{"versions": sorted}, map[string]any{})
	rs, err := pq.Eval(context.Background())
	if err != nil {
		t.Fatalf("rego evaluation: %v", err)
	}
	if len(rs) == 0 || len(rs[0].Expressions) == 0 {
		t.Fatal("rego evaluation returned no result")
	}
	if disagreements, _ := rs[0].Expressions[0].Value.([]any); len(disagreements) > 0 {
		t.Errorf("rego orders these %d pairs differently from versionLess: %v", len(disagreements), disagreements)
	}
	t.Logf("compared %d versions", len(sorted))
}
