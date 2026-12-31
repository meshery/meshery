// # Copyright Meshery Authors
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

package relationships

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeRelFile(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

func TestLoadLatestCommittedRelationships_PicksNewestVersionPerModel(t *testing.T) {
	modelsDir := t.TempDir()

	// Older version should be ignored when a newer version exists.
	writeRelFile(t,
		filepath.Join(modelsDir, "aws-ec2", "v1.0.0", "v1.0.0", "relationships", "old-edge.json"),
		`{"schemaVersion":"relationships.meshery.io/v1beta2","kind":"edge","type":"binding","subType":"network","status":"approved","model":{"name":"aws-ec2","model":{"version":"v1.0.0"}},"metadata":{"description":"old edge"}}`,
	)
	// Newer version should be loaded.
	writeRelFile(t,
		filepath.Join(modelsDir, "aws-ec2", "v1.2.0", "v1.0.0", "relationships", "new-edge.json"),
		`{
			"schemaVersion":"relationships.meshery.io/v1beta2",
			"kind":"edge",
			"type":"binding",
			"subType":"firewall",
			"status":"approved",
			"evaluationQuery":"edge_firewall_policy",
			"model":{"name":"aws-ec2","model":{"version":"v1.2.0"}},
			"metadata":{"description":"new edge","isAnnotation":true,"styles":{"primaryColor":"#00B39F"}},
			"selectors":[{"allow":{"from":[{"kind":"VPC"}],"to":[{"kind":"Subnet"}]},"deny":{"from":[{"kind":"Pod"}],"to":[{"kind":"Pod"}]}}]
		}`,
	)
	// Non-semver directory alongside semver directory: semver wins via MeshKit ordering.
	writeRelFile(t,
		filepath.Join(modelsDir, "f5-networks", "f5-bigip-ctlr-customresourcedefinitions.yml", "v1.0.0", "relationships", "legacy.json"),
		`{"schemaVersion":"relationships.meshery.io/v1beta2","kind":"hierarchical","type":"parent","subType":"inventory","status":"approved","model":{"name":"f5-networks","model":{"version":"f5-bigip-ctlr-customresourcedefinitions.yml"}}}`,
	)
	writeRelFile(t,
		filepath.Join(modelsDir, "f5-networks", "v2.20.5", "v1.0.0", "relationships", "current.json"),
		`{"schemaVersion":"relationships.meshery.io/v1beta2","kind":"hierarchical","type":"parent","subType":"inventory","status":"disabled","model":{"name":"f5-networks","model":{"version":"v2.20.5"}},"metadata":{"description":"current f5"}}`,
	)

	records, err := LoadLatestCommittedRelationships(modelsDir, "")
	require.NoError(t, err)
	require.Len(t, records, 2)

	// Sorted by model name: aws-ec2 then f5-networks.
	aws := records[0]
	assert.Equal(t, "aws-ec2", aws.Model)
	assert.Equal(t, "v1.2.0", aws.Version)
	assert.Equal(t, "edge", aws.Kind)
	assert.Equal(t, "binding", aws.Type)
	assert.Equal(t, "firewall", aws.SubType)
	assert.Equal(t, "new edge", aws.Description)
	assert.Equal(t, "edge_firewall_policy", aws.EvalPolicy)
	assert.Equal(t, "true", aws.IsAnnotation)
	assert.Equal(t, "true", aws.PublishToRegistry)
	assert.Equal(t, `{"primaryColor":"#00B39F"}`, aws.Styles)
	assert.Equal(t, `[{"kind":"VPC"}]`, aws.SelectorsAllowFrom)
	assert.Equal(t, `[{"kind":"Subnet"}]`, aws.SelectorsAllowTo)
	assert.Equal(t, `[{"kind":"Pod"}]`, aws.SelectorsDenyFrom)
	assert.Equal(t, `[{"kind":"Pod"}]`, aws.SelectorsDenyTo)
	assert.NotEmpty(t, aws.CompleteDefinition)

	csvRec := aws.ToRelationshipCSV()
	assert.Equal(t, "aws-ec2", csvRec.Model)
	assert.Equal(t, "edge", csvRec.KIND)
	assert.Equal(t, "binding", csvRec.Type)
	assert.Equal(t, "new edge", csvRec.Description)

	f5 := records[1]
	assert.Equal(t, "f5-networks", f5.Model)
	assert.Equal(t, "v2.20.5", f5.Version)
	assert.Equal(t, "false", f5.PublishToRegistry)
	assert.Equal(t, "current.json", f5.Filename)

	// Case-insensitive model filter.
	filtered, err := LoadLatestCommittedRelationships(modelsDir, "AWS-EC2")
	require.NoError(t, err)
	require.Len(t, filtered, 1)
	assert.Equal(t, "aws-ec2", filtered[0].Model)
}

func TestLoadLatestCommittedRelationships_InvalidPath(t *testing.T) {
	_, err := LoadLatestCommittedRelationships(filepath.Join(t.TempDir(), "does-not-exist"), "")
	require.Error(t, err)

	filePath := filepath.Join(t.TempDir(), "not-a-dir")
	require.NoError(t, os.WriteFile(filePath, []byte("x"), 0o600))
	_, err = LoadLatestCommittedRelationships(filePath, "")
	require.Error(t, err)
}

func TestLoadLatestCommittedRelationships_FallsBackToNewestVersionWithRelationships(t *testing.T) {
	modelsDir := t.TempDir()

	// v1.0.0 and v1.1.0 both have relationships; v1.2.0 only has components (no relationships dir yet).
	writeRelFile(t,
		filepath.Join(modelsDir, "sample-model", "v1.0.0", "v1.0.0", "relationships", "oldest.json"),
		`{"kind":"edge","type":"binding","subType":"mount","status":"approved","model":{"name":"sample-model","model":{"version":"v1.0.0"}},"metadata":{"description":"v1.0.0 rel"}}`,
	)
	writeRelFile(t,
		filepath.Join(modelsDir, "sample-model", "v1.1.0", "v1.0.0", "relationships", "previous.json"),
		`{"kind":"edge","type":"binding","subType":"mount","status":"approved","model":{"name":"sample-model","model":{"version":"v1.1.0"}},"metadata":{"description":"v1.1.0 rel"}}`,
	)
	require.NoError(t, os.MkdirAll(filepath.Join(modelsDir, "sample-model", "v1.2.0", "v1.0.0", "components"), 0o755))

	records, err := LoadLatestCommittedRelationships(modelsDir, "")
	require.NoError(t, err)
	require.Len(t, records, 1)
	assert.Equal(t, "v1.1.0", records[0].Version)
	assert.Equal(t, "v1.1.0 rel", records[0].Description)
}

func TestLoadLatestCommittedRelationships_ExcludesRemovedKindsOnFallback(t *testing.T) {
	modelsDir := t.TempDir()

	// v1.0.0 has KeptKind and RemovedKind, plus:
	// - removed.json: allow endpoint references RemovedKind -> excluded
	// - nested-removed.json: allow nested match.to references RemovedKind -> excluded
	// - deny-only.json: allow references KeptKind, only deny references RemovedKind -> preserved
	// - kept.json: allow references KeptKind -> preserved
	writeRelFile(t, filepath.Join(modelsDir, "sample-model", "v1.0.0", "v1.0.0", "components", "KeptKind.json"), `{"component":{"kind":"KeptKind"}}`)
	writeRelFile(t, filepath.Join(modelsDir, "sample-model", "v1.0.0", "v1.0.0", "components", "RemovedKind.json"), `{"component":{"kind":"RemovedKind"}}`)
	writeRelFile(t,
		filepath.Join(modelsDir, "sample-model", "v1.0.0", "v1.0.0", "relationships", "removed.json"),
		`{"kind":"edge","type":"binding","subType":"mount","status":"approved","model":{"name":"sample-model","model":{"version":"v1.0.0"}},"selectors":[{"allow":{"from":[{"kind":"RemovedKind","model":{"name":"sample-model"}}],"to":[{"kind":"KeptKind","model":{"name":"sample-model"}}]}}]}`,
	)
	writeRelFile(t,
		filepath.Join(modelsDir, "sample-model", "v1.0.0", "v1.0.0", "relationships", "nested-removed.json"),
		`{"kind":"edge","type":"binding","subType":"mount","status":"approved","model":{"name":"sample-model","model":{"version":"v1.0.0"}},"selectors":[{"allow":{"from":[{"kind":"KeptKind","model":{"name":"sample-model"},"match":{"from":[{"kind":"self"}],"to":[{"kind":"RemovedKind"}]}}],"to":[{"kind":"KeptKind","model":{"name":"sample-model"}}]}}]}`,
	)
	writeRelFile(t,
		filepath.Join(modelsDir, "sample-model", "v1.0.0", "v1.0.0", "relationships", "deny-only.json"),
		`{"kind":"edge","type":"binding","subType":"mount","status":"approved","model":{"name":"sample-model","model":{"version":"v1.0.0"}},"selectors":[{"allow":{"from":[{"kind":"KeptKind","model":{"name":"sample-model"}}],"to":[{"kind":"KeptKind","model":{"name":"sample-model"}}]},"deny":{"from":[{"kind":"RemovedKind","model":{"name":"sample-model"}}],"to":[{"kind":"KeptKind","model":{"name":"sample-model"}}]}}]}`,
	)
	writeRelFile(t,
		filepath.Join(modelsDir, "sample-model", "v1.0.0", "v1.0.0", "relationships", "kept.json"),
		`{"kind":"edge","type":"binding","subType":"mount","status":"approved","model":{"name":"sample-model","model":{"version":"v1.0.0"}},"selectors":[{"allow":{"from":[{"kind":"KeptKind","model":{"name":"sample-model"}}],"to":[{"kind":"KeptKind","model":{"name":"sample-model"}}]}}]}`,
	)

	// v2.0.0 keeps KeptKind, removes RemovedKind, and has no relationships directory.
	writeRelFile(t, filepath.Join(modelsDir, "sample-model", "v2.0.0", "v1.0.0", "components", "KeptKind.json"), `{"component":{"kind":"KeptKind"}}`)

	records, err := LoadLatestCommittedRelationships(modelsDir, "")
	require.NoError(t, err)
	require.Len(t, records, 2)
	assert.Equal(t, []string{"deny-only.json", "kept.json"}, []string{records[0].Filename, records[1].Filename})
}
