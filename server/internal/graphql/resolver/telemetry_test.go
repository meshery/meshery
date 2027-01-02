package resolver

import (
	"context"
	"testing"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/database"
	meshsyncmodel "github.com/meshery/meshsync/pkg/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type telemetryTestProvider struct {
	models.Provider
	dbHandler *database.Handler
}

func (p *telemetryTestProvider) GetGenericPersister() *database.Handler {
	return p.dbHandler
}

func seedTelemetryResource(t *testing.T, db *database.Handler, id, kind, clusterID, name, specAttr, statusAttr string) {
	t.Helper()
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResource{
		ID:        id,
		Kind:      kind,
		ClusterID: clusterID,
	}).Error)
	if name != "" {
		require.NoError(t, db.Create(&meshsyncmodel.KubernetesResourceObjectMeta{
			ID:        id,
			Name:      name,
			ClusterID: clusterID,
		}).Error)
	}
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResourceSpec{
		ID:        id,
		Attribute: specAttr,
	}).Error)
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResourceStatus{
		ID:        id,
		Attribute: statusAttr,
	}).Error)
}

func TestGetTelemetryComps_ReturnsMatchingTelemetryServices(t *testing.T) {
	db := setupResolverTestDB(t)
	t.Cleanup(func() {
		_ = db.DBClose()
	})

	seedTelemetryResource(t, db, "svc-prom", "Service", "cluster-1", "prometheus", `{"type":"ClusterIP"}`, `{"loadBalancer":{}}`)
	seedTelemetryResource(t, db, "svc-graf", "Service", "cluster-1", "grafana", `{"type":"NodePort"}`, `{"loadBalancer":{}}`)
	// Non-telemetry service in target cluster should be excluded
	seedTelemetryResource(t, db, "svc-other", "Service", "cluster-1", "coredns", `{"type":"ClusterIP"}`, `{}`)
	// Non-Service kind with telemetry name should be excluded
	seedTelemetryResource(t, db, "pod-prom", "Pod", "cluster-1", "prometheus", `{"containers":[]}`, `{}`)
	// Telemetry service in another cluster should be excluded
	seedTelemetryResource(t, db, "svc-prom-other", "Service", "cluster-2", "prometheus", `{"type":"ClusterIP"}`, `{}`)
	// Orphaned service with missing object meta should be safely skipped
	seedTelemetryResource(t, db, "svc-orphan", "Service", "cluster-1", "", `{"type":"ClusterIP"}`, `{}`)

	r := &Resolver{}
	comps, err := r.getTelemetryComps(context.Background(), &telemetryTestProvider{dbHandler: db}, []string{"cluster-1"})
	require.NoError(t, err)
	require.Len(t, comps, 2)

	names := []string{comps[0].Name, comps[1].Name}
	assert.ElementsMatch(t, []string{"prometheus", "grafana"}, names)
	for _, c := range comps {
		switch c.Name {
		case "prometheus":
			assert.Equal(t, `{"type":"ClusterIP"}`, c.Spec)
			assert.Equal(t, `{"loadBalancer":{}}`, c.Status)
		case "grafana":
			assert.Equal(t, `{"type":"NodePort"}`, c.Spec)
			assert.Equal(t, `{"loadBalancer":{}}`, c.Status)
		}
	}
}

func TestGetTelemetryComps_NilAndEmptyGuards(t *testing.T) {
	r := &Resolver{}
	ctx := context.Background()

	t.Run("empty cluster IDs returns ErrEmptyCurrentK8sContext", func(t *testing.T) {
		comps, err := r.getTelemetryComps(ctx, &telemetryTestProvider{}, nil)
		assert.Nil(t, comps)
		assert.ErrorIs(t, err, ErrEmptyCurrentK8sContext)
	})

	t.Run("nil provider returns empty slice without panic", func(t *testing.T) {
		comps, err := r.getTelemetryComps(ctx, nil, []string{"cluster-1"})
		require.NoError(t, err)
		assert.NotNil(t, comps)
		assert.Empty(t, comps)
	})

	t.Run("nil persister handler returns empty slice without panic", func(t *testing.T) {
		comps, err := r.getTelemetryComps(ctx, &telemetryTestProvider{dbHandler: nil}, []string{"cluster-1"})
		require.NoError(t, err)
		assert.NotNil(t, comps)
		assert.Empty(t, comps)
	})

	t.Run("nil inner DB returns empty slice without panic", func(t *testing.T) {
		comps, err := r.getTelemetryComps(ctx, &telemetryTestProvider{dbHandler: &database.Handler{DB: nil}}, []string{"cluster-1"})
		require.NoError(t, err)
		assert.NotNil(t, comps)
		assert.Empty(t, comps)
	})

	t.Run("query error with nil logger returns error without panic", func(t *testing.T) {
		db := setupResolverTestDB(t)
		require.NoError(t, db.DBClose())
		comps, err := r.getTelemetryComps(ctx, &telemetryTestProvider{dbHandler: db}, []string{"cluster-1"})
		assert.Nil(t, comps)
		assert.Error(t, err)
	})
}
