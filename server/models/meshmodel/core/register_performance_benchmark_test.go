package core

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"
	cueJson "cuelang.org/go/encoding/json"

	_component "github.com/meshery/meshkit/utils/component"
)

// benchmarkManifest creates a synthetic OpenAPI manifest containing
// many Kubernetes resource schemas.
func benchmarkManifest(b *testing.B, schemaCount int) (string, []string) {
	b.Helper()

	schemas := make(map[string]interface{}, schemaCount)
	resources := make([]string, schemaCount)

	for i := 0; i < schemaCount; i++ {
		kind := fmt.Sprintf("Resource%04d", i)
		resources[i] = kind

		schemas[fmt.Sprintf("example.k8s.%s", kind)] = map[string]interface{}{
			"type": "object",
			"x-kubernetes-group-version-kind": []map[string]string{
				{
					"group":   "example.com",
					"kind":    kind,
					"version": "v1",
				},
			},
			"properties": map[string]interface{}{
				"apiVersion": map[string]string{"type": "string"},
				"kind":       map[string]string{"type": "string"},
				"spec":       map[string]interface{}{"type": "object"},
			},
		}
	}

	manifest := map[string]interface{}{
		"components": map[string]interface{}{
			"schemas": schemas,
		},
	}

	data, err := json.Marshal(manifest)
	if err != nil {
		b.Fatal(err)
	}

	return string(data), resources
}

// originalGetCRDsFromManifest reproduces the original repeated schema scan.
func originalGetCRDsFromManifest(
	manifest string,
	arrAPIResources []string,
) ([]crdResponse, error) {
	res := make([]crdResponse, 0)

	manifest, err := getResolvedManifest(manifest)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve manifest: %w", err)
	}

	cuectx := cuecontext.New()
	cueParsedManExpr, err := cueJson.Extract("", []byte(manifest))
	if err != nil {
		return nil, fmt.Errorf("failed to extract cue json from manifest: %w", err)
	}

	parsedManifest := cuectx.BuildExpr(cueParsedManExpr)
	definitions := parsedManifest.LookupPath(cue.ParsePath("components.schemas"))

	for _, name := range arrAPIResources {
		resource := strings.ToLower(name)
		fields, err := definitions.Fields()
		if err != nil {
			if !definitions.Exists() {
				continue
			}
			return nil, fmt.Errorf("failed to get schema fields: %w", err)
		}

		for fields.Next() {
			fieldVal := fields.Value()
			kindCue := fieldVal.LookupPath(
				cue.ParsePath(`"x-kubernetes-group-version-kind"[0].kind`),
			)
			if kindCue.Err() != nil {
				continue
			}

			kind, err := kindCue.String()
			if err != nil {
				continue
			}
			kind = strings.ToLower(kind)

			if kind != resource {
				continue
			}

			crd, err := fieldVal.MarshalJSON()
			if err != nil {
				continue
			}

			versionCue := fieldVal.LookupPath(
				cue.ParsePath(`"x-kubernetes-group-version-kind"[0].version`),
			)
			groupCue := fieldVal.LookupPath(
				cue.ParsePath(`"x-kubernetes-group-version-kind"[0].group`),
			)

			apiVersion, _ := versionCue.String()
			if group, _ := groupCue.String(); group != "" {
				apiVersion = group + "/" + apiVersion
			}

			modified := make(map[string]interface{})
			if err := json.Unmarshal(crd, &modified); err != nil {
				continue
			}

			modifiedProps, err := _component.UpdateProperties(
				fieldVal,
				cue.ParsePath("properties.spec"),
				apiVersion,
			)
			if err == nil {
				modified = modifiedProps
			}

			_component.DeleteFields(modified)

			crd, err = json.Marshal(modified)
			if err != nil {
				continue
			}

			res = append(res, crdResponse{
				name:       resource,
				kind:       name,
				schema:     string(crd),
				apiVersion: apiVersion,
			})
		}
	}

	return res, nil
}

func BenchmarkGetCRDsFromManifest(b *testing.B) {
	manifest, resources := benchmarkManifest(b, 300)

	original, err := originalGetCRDsFromManifest(manifest, resources)
	if err != nil {
		b.Fatal(err)
	}

	optimized, err := getCRDsFromManifest(manifest, resources)
	if err != nil {
		b.Fatal(err)
	}

	if len(original) != len(optimized) {
		b.Fatalf(
			"result count mismatch: original=%d optimized=%d",
			len(original),
			len(optimized),
		)
	}

	for i := range original {
		if original[i] != optimized[i] {
			b.Fatalf("result mismatch at index %d", i)
		}
	}

	b.Run("OriginalRepeatedScan", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()

		for i := 0; i < b.N; i++ {
			if _, err := originalGetCRDsFromManifest(manifest, resources); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("OptimizedKindIndex", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()

		for i := 0; i < b.N; i++ {
			if _, err := getCRDsFromManifest(manifest, resources); err != nil {
				b.Fatal(err)
			}
		}
	})
}
