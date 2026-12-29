package models

import (
	"github.com/google/uuid"
	"github.com/meshery/meshkit/encoding"
	meshsyncmodel "github.com/meshery/meshsync/pkg/model"
)

type kubernetesKeyValueWireOverlay struct {
	UniqueIDCamel *string `json:"uniqueId"`
	UniqueIDSnake *string `json:"unique_id"`
}

type kubernetesResourceMetaWireOverlay struct {
	ClusterIDCamel *string                         `json:"clusterId"`
	ClusterIDSnake *string                         `json:"cluster_id"`
	Labels         []kubernetesKeyValueWireOverlay `json:"labels"`
	Annotations    []kubernetesKeyValueWireOverlay `json:"annotations"`
}

type kubernetesResourceWireOverlay struct {
	ClusterIDCamel         *string                            `json:"clusterId"`
	ClusterIDSnake         *string                            `json:"cluster_id"`
	PatternResourceCamel   *uuid.UUID                         `json:"patternResource"`
	PatternResourceSnake   *uuid.UUID                         `json:"pattern_resource"`
	ComponentMetadataCamel map[string]interface{}             `json:"componentMetadata"`
	ComponentMetadataSnake map[string]interface{}             `json:"component_metadata"`
	Metadata               *kubernetesResourceMetaWireOverlay `json:"metadata"`
}

// UnmarshalKubernetesResource decodes a KubernetesResource JSON payload using a
// tolerant-reader strategy that accepts both legacy snake_case keys and canonical
// camelCase keys (preferring camelCase deterministically when both are present).
func UnmarshalKubernetesResource(data []byte) (meshsyncmodel.KubernetesResource, error) {
	var obj meshsyncmodel.KubernetesResource
	if err := encoding.Unmarshal(data, &obj); err != nil {
		return obj, err
	}

	var overlay kubernetesResourceWireOverlay
	if err := encoding.Unmarshal(data, &overlay); err != nil {
		return obj, err
	}

	if overlay.ClusterIDCamel != nil {
		obj.ClusterID = *overlay.ClusterIDCamel
	} else if overlay.ClusterIDSnake != nil {
		obj.ClusterID = *overlay.ClusterIDSnake
	}

	if overlay.PatternResourceCamel != nil {
		obj.PatternResource = overlay.PatternResourceCamel
	} else if overlay.PatternResourceSnake != nil {
		obj.PatternResource = overlay.PatternResourceSnake
	}

	if overlay.ComponentMetadataCamel != nil {
		obj.ComponentMetadata = overlay.ComponentMetadataCamel
	} else if overlay.ComponentMetadataSnake != nil {
		obj.ComponentMetadata = overlay.ComponentMetadataSnake
	}

	if obj.KubernetesResourceMeta != nil && overlay.Metadata != nil {
		if overlay.Metadata.ClusterIDCamel != nil {
			obj.KubernetesResourceMeta.ClusterID = *overlay.Metadata.ClusterIDCamel
		} else if overlay.Metadata.ClusterIDSnake != nil {
			obj.KubernetesResourceMeta.ClusterID = *overlay.Metadata.ClusterIDSnake
		}

		applyKeyValueOverlay(obj.KubernetesResourceMeta.Labels, overlay.Metadata.Labels)
		applyKeyValueOverlay(obj.KubernetesResourceMeta.Annotations, overlay.Metadata.Annotations)
	}

	return obj, nil
}

func applyKeyValueOverlay(items []*meshsyncmodel.KubernetesKeyValue, overlays []kubernetesKeyValueWireOverlay) {
	for i := 0; i < len(items) && i < len(overlays); i++ {
		if items[i] == nil {
			continue
		}
		if overlays[i].UniqueIDCamel != nil {
			items[i].UniqueID = *overlays[i].UniqueIDCamel
		} else if overlays[i].UniqueIDSnake != nil {
			items[i].UniqueID = *overlays[i].UniqueIDSnake
		}
	}
}
