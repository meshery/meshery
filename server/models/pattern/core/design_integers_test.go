package core

import (
	"encoding/json"
	"testing"

	pattern "github.com/meshery/schemas/models/v1beta3/design"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// TestUnmarshalDesign_ConfigurationNumbers covers the number forms a component
// configuration can hold, at each nesting a Kubernetes resource uses.
// Intent: an integer above 2^53 in a design configuration comes back unchanged.
func TestUnmarshalDesign_ConfigurationNumbers(t *testing.T) {
	const designJSON = `{
  "name": "numbers",
  "schemaVersion": "designs.meshery.io/v1beta3",
  "components": [
    {"displayName": "no-configuration"},
    {"displayName": "web", "configuration": {
      "replicas": 3,
      "negative": -9007199254740993,
      "unsigned": 18446744073709551615,
      "ratio": 0.25,
      "text": "9007199254740993",
      "spec": {"securityContext": {"runAsUser": 9007199254740993}},
      "args": [1, {"fsGroup": 9007199254740995}]
    }}
  ]
}`
	var design pattern.PatternFile
	require.NoError(t, UnmarshalDesign([]byte(designJSON), &design))
	require.Len(t, design.Components, 2)
	assert.Nil(t, design.Components[0].Configuration)

	asJSON, err := json.Marshal(design.Components[1].Configuration)
	require.NoError(t, err)
	assert.Equal(t, `{"args":[1,{"fsGroup":9007199254740995}],"negative":-9007199254740993,"ratio":0.25,"replicas":3,"spec":{"securityContext":{"runAsUser":9007199254740993}},"text":"9007199254740993","unsigned":18446744073709551615}`, string(asJSON))

	asYAML, err := yaml.Marshal(design.Components[1].Configuration)
	require.NoError(t, err)
	assert.Equal(t, `args:
    - 1
    - fsGroup: 9007199254740995
negative: -9007199254740993
ratio: 0.25
replicas: 3
spec:
    securityContext:
        runAsUser: 9007199254740993
text: "9007199254740993"
unsigned: 18446744073709551615
`, string(asYAML))
}
