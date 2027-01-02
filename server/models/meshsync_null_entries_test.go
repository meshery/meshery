package models

import (
	"testing"

	meshkitBroker "github.com/meshery/meshkit/broker"
	meshsyncmodel "github.com/meshery/meshsync/pkg/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// podWithNullEntries is a resource whose labels and annotations hold a null
// beside a valid entry. meshsyncmodel.SetID dereferences every entry, so a null
// that survives decoding panics the listener that received it.
func podWithNullEntries() map[string]any {
	return map[string]any{
		"apiVersion": "v1",
		"kind":       "Pod",
		"clusterId":  "cluster-a",
		"metadata": map[string]any{
			"name":        "web",
			"namespace":   "default",
			"labels":      []any{nil, map[string]any{"kind": "label", "key": "app", "value": "web"}},
			"annotations": []any{map[string]any{"kind": "annotation", "key": "owner", "value": "team"}, nil},
		},
	}
}

func TestMeshsyncEventsWithNullLabelsAndAnnotations(t *testing.T) {
	mh := newMeshsyncEventsTestHandler(t)

	obj, err := mh.Unmarshal(podWithNullEntries())
	require.NoError(t, err)
	meshsyncmodel.SetID(&obj)
	id := obj.ID

	for _, eventType := range []meshkitBroker.EventType{meshkitBroker.Add, meshkitBroker.Update} {
		require.NoError(t, mh.meshsyncEventsAccumulator(&meshkitBroker.Message{EventType: eventType, Object: podWithNullEntries()}))
		assert.EqualValues(t, 2, countMeshSyncRows(t, &mh.dbHandler, id)["key value"], "%s must keep the valid entries", eventType)
	}

	require.NoError(t, mh.meshsyncEventsAccumulator(&meshkitBroker.Message{EventType: meshkitBroker.Delete, Object: podWithNullEntries()}))
	assertMeshSyncRows(t, &mh.dbHandler, id, 0)
}

func TestPersistStoreUpdateWithNullLabelsAndAnnotations(t *testing.T) {
	mh := newMeshsyncEventsTestHandler(t)

	obj, err := mh.Unmarshal(podWithNullEntries())
	require.NoError(t, err)
	require.NoError(t, mh.persistStoreUpdate(&obj))

	assert.EqualValues(t, 2, countMeshSyncRows(t, &mh.dbHandler, obj.ID)["key value"])
}
