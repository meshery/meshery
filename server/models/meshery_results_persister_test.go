package models

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seedMesheryResult(t *testing.T, db *database.Handler, profileID uuid.UUID, name, mesh string, startedAt time.Time) uuid.UUID {
	t.Helper()

	id := uuid.Must(uuid.NewV4())
	mrp := &MesheryResultsPersister{DB: db}
	payload, err := json.Marshal(&MesheryResult{
		ID:                 id,
		Name:               name,
		Mesh:               mesh,
		PerformanceProfile: &profileID,
		Result:             map[string]interface{}{"ok": true},
	})
	require.NoError(t, err)
	require.NoError(t, mrp.WriteResult(id, payload))
	require.NoError(t, db.Table("meshery_results").Where("id = ?", id).Update("test_start_time", startedAt).Error)
	return id
}

func resultNames(page *MesheryResultPage) []string {
	names := make([]string, 0, len(page.Results))
	for _, r := range page.Results {
		names = append(names, r.Name)
	}
	return names
}

func TestLocalProviderFetchResults_SearchAndOrder(t *testing.T) {
	db := newMigratedDB(t)
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	require.NoError(t, err)

	provider := &DefaultLocalProvider{
		ResultPersister: &MesheryResultsPersister{DB: db},
		Log:             log,
	}

	profile1 := uuid.Must(uuid.NewV4())
	profile2 := uuid.Must(uuid.NewV4())
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	seedMesheryResult(t, db, profile1, "beta-fortio", "istio", base.Add(1*time.Minute))
	seedMesheryResult(t, db, profile1, "alpha-wrk2", "linkerd", base.Add(3*time.Minute))
	seedMesheryResult(t, db, profile1, "gamma-fortio", "cilium", base.Add(2*time.Minute))
	seedMesheryResult(t, db, profile2, "other-profile-fortio", "istio", base.Add(4*time.Minute))

	t.Run("FetchResults defaults to test_start_time desc and scopes by profile", func(t *testing.T) {
		raw, err := provider.FetchResults("", "0", "10", "", "", profile1.String())
		require.NoError(t, err)

		var page MesheryResultPage
		require.NoError(t, json.Unmarshal(raw, &page))
		assert.Equal(t, 3, page.TotalCount)
		assert.Equal(t, []string{"alpha-wrk2", "gamma-fortio", "beta-fortio"}, resultNames(&page))
	})

	t.Run("FetchResults filters by search on name or mesh case-insensitively", func(t *testing.T) {
		raw, err := provider.FetchResults("", "0", "10", "FORTIO", "name asc", profile1.String())
		require.NoError(t, err)

		var page MesheryResultPage
		require.NoError(t, json.Unmarshal(raw, &page))
		assert.Equal(t, 2, page.TotalCount)
		assert.Equal(t, []string{"beta-fortio", "gamma-fortio"}, resultNames(&page))

		rawMesh, err := provider.FetchResults("", "0", "10", "LINK", "", profile1.String())
		require.NoError(t, err)
		var meshPage MesheryResultPage
		require.NoError(t, json.Unmarshal(rawMesh, &meshPage))
		assert.Equal(t, 1, meshPage.TotalCount)
		assert.Equal(t, []string{"alpha-wrk2"}, resultNames(&meshPage))
	})

	t.Run("FetchResults orders by camelCase testStartTime asc and sanitizes invalid order", func(t *testing.T) {
		raw, err := provider.FetchResults("", "0", "10", "", "testStartTime asc", profile1.String())
		require.NoError(t, err)

		var page MesheryResultPage
		require.NoError(t, json.Unmarshal(raw, &page))
		assert.Equal(t, []string{"beta-fortio", "gamma-fortio", "alpha-wrk2"}, resultNames(&page))

		rawBad, err := provider.FetchResults("", "0", "10", "", "name; DROP TABLE meshery_results-- asc", profile1.String())
		require.NoError(t, err)
		var badOrderPage MesheryResultPage
		require.NoError(t, json.Unmarshal(rawBad, &badOrderPage))
		assert.Equal(t, 3, badOrderPage.TotalCount)
		assert.Equal(t, []string{"alpha-wrk2", "gamma-fortio", "beta-fortio"}, resultNames(&badOrderPage))

		rawDirFallback, err := provider.FetchResults("", "0", "10", "", "name sideways", profile1.String())
		require.NoError(t, err)
		var dirFallbackPage MesheryResultPage
		require.NoError(t, json.Unmarshal(rawDirFallback, &dirFallbackPage))
		assert.Equal(t, []string{"alpha-wrk2", "beta-fortio", "gamma-fortio"}, resultNames(&dirFallbackPage))
	})

	t.Run("FetchAllResults filters by search and orders across all profiles", func(t *testing.T) {
		raw, err := provider.FetchAllResults("", "0", "10", "istio", "name desc", "", "")
		require.NoError(t, err)

		var page MesheryResultPage
		require.NoError(t, json.Unmarshal(raw, &page))
		assert.Equal(t, 2, page.TotalCount)
		assert.Equal(t, []string{"other-profile-fortio", "beta-fortio"}, resultNames(&page))
	})

	t.Run("FetchAllResults returns empty slice when search matches nothing", func(t *testing.T) {
		raw, err := provider.FetchAllResults("", "0", "10", "no-such-result", "", "", "")
		require.NoError(t, err)

		var page MesheryResultPage
		require.NoError(t, json.Unmarshal(raw, &page))
		assert.Equal(t, 0, page.TotalCount)
		assert.Empty(t, page.Results)
	})

	t.Run("search treats SQL LIKE wildcards as literal characters", func(t *testing.T) {
		wildcardProfile := uuid.Must(uuid.NewV4())
		seedMesheryResult(t, db, wildcardProfile, "load_test", "istio", base.Add(5*time.Minute))
		seedMesheryResult(t, db, wildcardProfile, "load test", "istio", base.Add(6*time.Minute))
		seedMesheryResult(t, db, wildcardProfile, "100% real", "istio", base.Add(7*time.Minute))

		raw, err := provider.FetchResults("", "0", "10", "load_test", "", wildcardProfile.String())
		require.NoError(t, err)
		var underscorePage MesheryResultPage
		require.NoError(t, json.Unmarshal(raw, &underscorePage))
		assert.Equal(t, 1, underscorePage.TotalCount)
		assert.Equal(t, []string{"load_test"}, resultNames(&underscorePage))

		raw, err = provider.FetchResults("", "0", "10", "100%", "", wildcardProfile.String())
		require.NoError(t, err)
		var percentPage MesheryResultPage
		require.NoError(t, json.Unmarshal(raw, &percentPage))
		assert.Equal(t, 1, percentPage.TotalCount)
		assert.Equal(t, []string{"100% real"}, resultNames(&percentPage))
	})
}
