package models

import (
	"testing"

	"github.com/google/uuid"
	"github.com/meshery/meshkit/logger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testSnakeClusterID   = "11111111-1111-4111-8111-111111111111"
	testCamelClusterID   = "22222222-2222-4222-8222-222222222222"
	testSnakePatternID   = "33333333-3333-4333-8333-333333333333"
	testCamelPatternID   = "44444444-4444-4444-8444-444444444444"
	testSnakeLabelUID    = "snake-label-uid"
	testCamelLabelUID    = "camel-label-uid"
	testSnakeAnnotUID    = "snake-annot-uid"
	testCamelAnnotUID    = "camel-annot-uid"
)

func TestUnmarshalKubernetesResource_SnakeCaseOnly(t *testing.T) {
	payload := []byte(`{
		"id": "res-1",
		"apiVersion": "v1",
		"kind": "Pod",
		"model": "kubernetes",
		"cluster_id": "` + testSnakeClusterID + `",
		"pattern_resource": "` + testSnakePatternID + `",
		"component_metadata": {"source": "snake"},
		"metadata": {
			"id": "meta-1",
			"name": "nginx",
			"namespace": "default",
			"cluster_id": "` + testSnakeClusterID + `",
			"labels": [
				{"id": "lbl-1", "unique_id": "` + testSnakeLabelUID + `", "kind": "label", "key": "app", "value": "web"}
			],
			"annotations": [
				{"id": "ann-1", "unique_id": "` + testSnakeAnnotUID + `", "kind": "annotation", "key": "note", "value": "v1"}
			]
		}
	}`)

	got, err := UnmarshalKubernetesResource(payload)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.ClusterID != testSnakeClusterID {
		t.Fatalf("ClusterID = %q, want %q", got.ClusterID, testSnakeClusterID)
	}
	if got.PatternResource == nil || *got.PatternResource != uuid.MustParse(testSnakePatternID) {
		t.Fatalf("PatternResource = %v, want %s", got.PatternResource, testSnakePatternID)
	}
	if got.ComponentMetadata["source"] != "snake" {
		t.Fatalf("ComponentMetadata = %v, want source=snake", got.ComponentMetadata)
	}
	if got.KubernetesResourceMeta == nil {
		t.Fatal("expected non-nil KubernetesResourceMeta")
	}
	if got.KubernetesResourceMeta.ClusterID != testSnakeClusterID {
		t.Fatalf("Meta.ClusterID = %q, want %q", got.KubernetesResourceMeta.ClusterID, testSnakeClusterID)
	}
	if len(got.KubernetesResourceMeta.Labels) != 1 || got.KubernetesResourceMeta.Labels[0].UniqueID != testSnakeLabelUID {
		t.Fatalf("Labels[0].UniqueID = %v, want %q", got.KubernetesResourceMeta.Labels, testSnakeLabelUID)
	}
	if len(got.KubernetesResourceMeta.Annotations) != 1 || got.KubernetesResourceMeta.Annotations[0].UniqueID != testSnakeAnnotUID {
		t.Fatalf("Annotations[0].UniqueID = %v, want %q", got.KubernetesResourceMeta.Annotations, testSnakeAnnotUID)
	}
}

func TestUnmarshalKubernetesResource_CamelCaseOnly(t *testing.T) {
	payload := []byte(`{
		"id": "res-2",
		"apiVersion": "apps/v1",
		"kind": "Deployment",
		"model": "kubernetes",
		"clusterId": "` + testCamelClusterID + `",
		"patternResource": "` + testCamelPatternID + `",
		"componentMetadata": {"source": "camel"},
		"metadata": {
			"id": "meta-2",
			"name": "api",
			"namespace": "prod",
			"clusterId": "` + testCamelClusterID + `",
			"labels": [
				{"id": "lbl-2", "uniqueId": "` + testCamelLabelUID + `", "kind": "label", "key": "tier", "value": "backend"}
			],
			"annotations": [
				{"id": "ann-2", "uniqueId": "` + testCamelAnnotUID + `", "kind": "annotation", "key": "owner", "value": "team"}
			]
		}
	}`)

	got, err := UnmarshalKubernetesResource(payload)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.ClusterID != testCamelClusterID {
		t.Fatalf("ClusterID = %q, want %q", got.ClusterID, testCamelClusterID)
	}
	if got.PatternResource == nil || *got.PatternResource != uuid.MustParse(testCamelPatternID) {
		t.Fatalf("PatternResource = %v, want %s", got.PatternResource, testCamelPatternID)
	}
	if got.ComponentMetadata["source"] != "camel" {
		t.Fatalf("ComponentMetadata = %v, want source=camel", got.ComponentMetadata)
	}
	if got.KubernetesResourceMeta == nil {
		t.Fatal("expected non-nil KubernetesResourceMeta")
	}
	if got.KubernetesResourceMeta.ClusterID != testCamelClusterID {
		t.Fatalf("Meta.ClusterID = %q, want %q", got.KubernetesResourceMeta.ClusterID, testCamelClusterID)
	}
	if len(got.KubernetesResourceMeta.Labels) != 1 || got.KubernetesResourceMeta.Labels[0].UniqueID != testCamelLabelUID {
		t.Fatalf("Labels[0].UniqueID = %v, want %q", got.KubernetesResourceMeta.Labels, testCamelLabelUID)
	}
	if len(got.KubernetesResourceMeta.Annotations) != 1 || got.KubernetesResourceMeta.Annotations[0].UniqueID != testCamelAnnotUID {
		t.Fatalf("Annotations[0].UniqueID = %v, want %q", got.KubernetesResourceMeta.Annotations, testCamelAnnotUID)
	}
}

func TestUnmarshalKubernetesResource_MixedCamelCaseWins(t *testing.T) {
	payload := []byte(`{
		"id": "res-3",
		"apiVersion": "v1",
		"kind": "Service",
		"cluster_id": "` + testSnakeClusterID + `",
		"clusterId": "` + testCamelClusterID + `",
		"pattern_resource": "` + testSnakePatternID + `",
		"patternResource": "` + testCamelPatternID + `",
		"component_metadata": {"source": "snake"},
		"componentMetadata": {"source": "camel"},
		"metadata": {
			"id": "meta-3",
			"name": "svc",
			"cluster_id": "` + testSnakeClusterID + `",
			"clusterId": "` + testCamelClusterID + `",
			"labels": [
				{"id": "lbl-3", "unique_id": "` + testSnakeLabelUID + `", "uniqueId": "` + testCamelLabelUID + `", "kind": "label", "key": "k", "value": "v"}
			],
			"annotations": [
				{"id": "ann-3", "unique_id": "` + testSnakeAnnotUID + `", "uniqueId": "` + testCamelAnnotUID + `", "kind": "annotation", "key": "k", "value": "v"}
			]
		}
	}`)

	got, err := UnmarshalKubernetesResource(payload)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.ClusterID != testCamelClusterID {
		t.Fatalf("ClusterID = %q, want camelCase %q", got.ClusterID, testCamelClusterID)
	}
	if got.PatternResource == nil || *got.PatternResource != uuid.MustParse(testCamelPatternID) {
		t.Fatalf("PatternResource = %v, want camelCase %s", got.PatternResource, testCamelPatternID)
	}
	if got.ComponentMetadata["source"] != "camel" {
		t.Fatalf("ComponentMetadata = %v, want camelCase source=camel", got.ComponentMetadata)
	}
	if got.KubernetesResourceMeta.ClusterID != testCamelClusterID {
		t.Fatalf("Meta.ClusterID = %q, want camelCase %q", got.KubernetesResourceMeta.ClusterID, testCamelClusterID)
	}
	if got.KubernetesResourceMeta.Labels[0].UniqueID != testCamelLabelUID {
		t.Fatalf("Labels[0].UniqueID = %q, want camelCase %q", got.KubernetesResourceMeta.Labels[0].UniqueID, testCamelLabelUID)
	}
	if got.KubernetesResourceMeta.Annotations[0].UniqueID != testCamelAnnotUID {
		t.Fatalf("Annotations[0].UniqueID = %q, want camelCase %q", got.KubernetesResourceMeta.Annotations[0].UniqueID, testCamelAnnotUID)
	}
}

func TestUnmarshalKubernetesResource_NullAndOmittedOptionalFields(t *testing.T) {
	t.Run("explicit null metadata and componentMetadata", func(t *testing.T) {
		payload := []byte(`{
			"id": "res-null",
			"kind": "ConfigMap",
			"clusterId": "` + testCamelClusterID + `",
			"metadata": null,
			"componentMetadata": null
		}`)
		got, err := UnmarshalKubernetesResource(payload)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.ClusterID != testCamelClusterID {
			t.Fatalf("ClusterID = %q, want %q", got.ClusterID, testCamelClusterID)
		}
		if got.KubernetesResourceMeta != nil {
			t.Fatalf("expected nil KubernetesResourceMeta, got %+v", got.KubernetesResourceMeta)
		}
		if got.ComponentMetadata != nil {
			t.Fatalf("expected nil ComponentMetadata, got %+v", got.ComponentMetadata)
		}
	})

	t.Run("omitted metadata and componentMetadata", func(t *testing.T) {
		payload := []byte(`{"id": "res-omitted", "kind": "Secret", "cluster_id": "` + testSnakeClusterID + `"}`)
		got, err := UnmarshalKubernetesResource(payload)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.ClusterID != testSnakeClusterID {
			t.Fatalf("ClusterID = %q, want %q", got.ClusterID, testSnakeClusterID)
		}
		if got.KubernetesResourceMeta != nil {
			t.Fatalf("expected nil KubernetesResourceMeta, got %+v", got.KubernetesResourceMeta)
		}
		if got.ComponentMetadata != nil {
			t.Fatalf("expected nil ComponentMetadata, got %+v", got.ComponentMetadata)
		}
	})
}

func TestMeshsyncDataHandler_UnmarshalTolerantReader(t *testing.T) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}
	mh := &MeshsyncDataHandler{log: log}

	eventObj := map[string]interface{}{
		"id":                "res-handler",
		"kind":              "Pod",
		"clusterId":         testCamelClusterID,
		"patternResource":   testCamelPatternID,
		"componentMetadata": map[string]interface{}{"displayName": "Pod"},
		"metadata": map[string]interface{}{
			"id":        "meta-handler",
			"name":      "web-0",
			"clusterId": testCamelClusterID,
			"labels": []interface{}{
				map[string]interface{}{
					"id":       "lbl-h",
					"uniqueId": testCamelLabelUID,
					"kind":     "label",
					"key":      "app",
					"value":    "web",
				},
			},
		},
	}

	got, err := mh.Unmarshal(eventObj)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.ClusterID != testCamelClusterID {
		t.Fatalf("ClusterID = %q, want %q", got.ClusterID, testCamelClusterID)
	}
	if got.PatternResource == nil || *got.PatternResource != uuid.MustParse(testCamelPatternID) {
		t.Fatalf("PatternResource = %v, want %s", got.PatternResource, testCamelPatternID)
	}
	if got.ComponentMetadata["displayName"] != "Pod" {
		t.Fatalf("ComponentMetadata = %v, want displayName=Pod", got.ComponentMetadata)
	}
	if got.KubernetesResourceMeta == nil || got.KubernetesResourceMeta.ClusterID != testCamelClusterID {
		t.Fatalf("Meta.ClusterID mismatch: %+v", got.KubernetesResourceMeta)
	}
	if len(got.KubernetesResourceMeta.Labels) != 1 || got.KubernetesResourceMeta.Labels[0].UniqueID != testCamelLabelUID {
		t.Fatalf("Labels[0].UniqueID mismatch: %+v", got.KubernetesResourceMeta.Labels)
	}
}

func TestUnmarshalKubernetesResource_MixedExplicitNullCamelCaseClearsSnakeCase(t *testing.T) {
	payload := []byte(`{
		"id": "res-mixed-null",
		"kind": "Deployment",
		"pattern_resource": "` + testSnakePatternID + `",
		"patternResource": null,
		"component_metadata": {"source": "snake"},
		"componentMetadata": null
	}`)

	got, err := UnmarshalKubernetesResource(payload)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.PatternResource != nil {
		t.Fatalf("expected nil PatternResource when camelCase patternResource is explicitly null, got %v", got.PatternResource)
	}
	if got.ComponentMetadata != nil {
		t.Fatalf("expected nil ComponentMetadata when camelCase componentMetadata is explicitly null, got %v", got.ComponentMetadata)
	}
}

func TestUnmarshalKubernetesResource_MalformedLosingSnakeCaseWithValidCamelCase(t *testing.T) {
	payload := []byte(`{
		"id": "res-malformed-losing",
		"kind": "Pod",
		"pattern_resource": "not-a-valid-uuid",
		"patternResource": "` + testCamelPatternID + `"
	}`)

	got, err := UnmarshalKubernetesResource(payload)
	if err != nil {
		t.Fatalf("unexpected error when valid camelCase alias is present: %v", err)
	}
	if got.PatternResource == nil || *got.PatternResource != uuid.MustParse(testCamelPatternID) {
		t.Fatalf("PatternResource = %v, want %s", got.PatternResource, testCamelPatternID)
	}
}

func TestMeshsyncDataHandler_UnmarshalMarshalError(t *testing.T) {
	mh := &MeshsyncDataHandler{}
	_, err := mh.Unmarshal(make(chan int))
	if err == nil {
		t.Fatal("expected error when utils.Marshal fails on unsupported channel value, got nil")
	}
}

func TestUnmarshalKubernetesResource_DropsNullLabelsAndAnnotations(t *testing.T) {
	// "Annotations" covers keys that differ only in case, which the decoder accepts.
	got, err := UnmarshalKubernetesResource([]byte(`{"metadata":{
		"labels":[null,{"key":"app","value":"web"},null],
		"Annotations":[null]
	}}`))
	require.NoError(t, err)
	require.NotNil(t, got.KubernetesResourceMeta)

	require.Len(t, got.KubernetesResourceMeta.Labels, 1)
	assert.Equal(t, "app", got.KubernetesResourceMeta.Labels[0].Key)
	assert.Empty(t, got.KubernetesResourceMeta.Annotations)
}
