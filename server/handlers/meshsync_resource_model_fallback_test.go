package handlers

import (
	"testing"

	"github.com/meshery/meshsync/pkg/model"
)

func TestKubernetesResourceToComponentDef_ModelFallback(t *testing.T) {
	tests := []struct {
		name      string
		resource  model.KubernetesResource
		wantModel string
		wantKind  string
		wantVer   string
	}{
		{
			name: "built-in core resource with empty model defaults to kubernetes",
			resource: model.KubernetesResource{
				APIVersion:        "v1",
				Kind:              "ConfigMap",
				Model:             "",
				ComponentMetadata: map[string]interface{}{},
			},
			wantModel: "kubernetes",
			wantKind:  "ConfigMap",
			wantVer:   "v1",
		},
		{
			name: "built-in apps/v1 resource with empty model defaults to kubernetes",
			resource: model.KubernetesResource{
				APIVersion:        "apps/v1",
				Kind:              "Deployment",
				Model:             "",
				ComponentMetadata: map[string]interface{}{},
			},
			wantModel: "kubernetes",
			wantKind:  "Deployment",
			wantVer:   "apps/v1",
		},
		{
			name: "built-in *.k8s.io resource with empty model defaults to kubernetes",
			resource: model.KubernetesResource{
				APIVersion:        "networking.k8s.io/v1",
				Kind:              "Ingress",
				Model:             "",
				ComponentMetadata: map[string]interface{}{},
			},
			wantModel: "kubernetes",
			wantKind:  "Ingress",
			wantVer:   "networking.k8s.io/v1",
		},
		{
			name: "built-in storage migration resource with empty model defaults to kubernetes",
			resource: model.KubernetesResource{
				APIVersion:        "storagemigration.k8s.io/v1alpha1",
				Kind:              "StorageVersionMigration",
				Model:             "",
				ComponentMetadata: map[string]interface{}{},
			},
			wantModel: "kubernetes",
			wantKind:  "StorageVersionMigration",
			wantVer:   "storagemigration.k8s.io/v1alpha1",
		},
		{
			name: "custom resource with empty model stays empty",
			resource: model.KubernetesResource{
				APIVersion:        "networking.istio.io/v1beta1",
				Kind:              "VirtualService",
				Model:             "",
				ComponentMetadata: map[string]interface{}{},
			},
			wantModel: "",
			wantKind:  "VirtualService",
			wantVer:   "networking.istio.io/v1beta1",
		},
		{
			name: "custom k8s.io resource with empty model stays empty",
			resource: model.KubernetesResource{
				APIVersion:        "custom.k8s.io/v1",
				Kind:              "CustomResource",
				Model:             "",
				ComponentMetadata: map[string]interface{}{},
			},
			wantModel: "",
			wantKind:  "CustomResource",
			wantVer:   "custom.k8s.io/v1",
		},
		{
			name: "custom resource with explicit model preserves resource.Model",
			resource: model.KubernetesResource{
				APIVersion:        "networking.istio.io/v1beta1",
				Kind:              "VirtualService",
				Model:             "istio",
				ComponentMetadata: map[string]interface{}{},
			},
			wantModel: "istio",
			wantKind:  "VirtualService",
			wantVer:   "networking.istio.io/v1beta1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.resource.KubernetesResourceMeta == nil {
				tt.resource.KubernetesResourceMeta = &model.KubernetesResourceObjectMeta{}
			}
			def, err := KubernetesResourceToComponentDef(tt.resource, false, false)
			if err != nil {
				t.Fatalf("KubernetesResourceToComponentDef returned error: %v", err)
			}
			if def.ModelReference.Name != tt.wantModel {
				t.Errorf("ModelReference.Name = %q, want %q", def.ModelReference.Name, tt.wantModel)
			}
			if def.Component.Kind != tt.wantKind {
				t.Errorf("Component.Kind = %q, want %q", def.Component.Kind, tt.wantKind)
			}
			if def.Component.Version != tt.wantVer {
				t.Errorf("Component.Version = %q, want %q", def.Component.Version, tt.wantVer)
			}
		})
	}
}
