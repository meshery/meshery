package models

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

// REGISTER_STATIC_K8S=false keeps the bundled Kubernetes model, and only that
// model, out of the registry. Leaving it unset registers everything.
func TestSeedComponentsHonorsRegisterStaticK8s(t *testing.T) {
	tests := map[string]struct {
		value any
		want  []string
	}{
		"unset": {value: nil, want: []string{"kubernetes", "kubernetes-chaos"}},
		"true":  {value: "true", want: []string{"kubernetes", "kubernetes-chaos"}},
		"false": {value: "false", want: []string{"kubernetes-chaos"}},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			previous := viper.Get("REGISTER_STATIC_K8S")
			t.Cleanup(func() { viper.Set("REGISTER_STATIC_K8S", previous) })
			viper.Set("REGISTER_STATIC_K8S", tt.value)
			viper.Set("REGISTRY_LOG_FILE", filepath.Join(t.TempDir(), "registry-errors.log"))
			t.Cleanup(func() { viper.Set("REGISTRY_LOG_FILE", "") })

			originalModelsPath := ModelsPath
			t.Cleanup(func() { ModelsPath = originalModelsPath })
			ModelsPath = t.TempDir()
			for _, model := range []string{"kubernetes", "kubernetes-chaos"} {
				dir := filepath.Join(ModelsPath, model, "v1.0.0", "v1.0.0")
				require.NoError(t, os.MkdirAll(dir, 0o750))
				definition := fmt.Sprintf(`{"schemaVersion":"models.meshery.io/v1beta1","version":"v1.0.0","name":%q,
					"displayName":%q,"status":"enabled","model":{"version":"v1.0.0"},
					"category":{"name":"Orchestration"},
					"registrant":{"name":"github","kind":"github","type":"registry","subType":"git","status":"registered"}}`, model, model)
				require.NoError(t, os.WriteFile(filepath.Join(dir, "model.json"), []byte(definition), 0o600))
				// Registration ignores a model that has no components or relationships.
				relationship := fmt.Sprintf(`{"schemaVersion":"relationships.meshery.io/v1alpha3","version":"v1.0.0","status":"enabled",
					"kind":"edge","type":"non-binding","subType":"network",
					"model":{"name":%q,"model":{"version":"v1.0.0"}},"selectors":[]}`, model)
				require.NoError(t, os.WriteFile(filepath.Join(dir, "relationship.json"), []byte(relationship), 0o600))
			}

			db, regm := seedTestRegistry(t)
			SeedComponents(newSeedTestLogger(t), newRegistryLogTestConfig(t, db), regm, db)

			var got []string
			require.NoError(t, db.Table("model_dbs").Pluck("name", &got).Error)
			require.ElementsMatch(t, tt.want, got)
		})
	}
}
