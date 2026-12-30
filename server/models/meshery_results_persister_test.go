package models

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/schemas/models/core"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newMesheryResultsPersisterForTest(t *testing.T) *MesheryResultsPersister {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&MesheryResult{}))

	return &MesheryResultsPersister{DB: &database.Handler{DB: db}}
}

func writeAndReadMesheryResult(
	t *testing.T,
	persister *MesheryResultsPersister,
	result *MesheryResult,
) *MesheryResult {
	t.Helper()

	key := core.Uuid(uuid.Must(uuid.NewV4()))
	data, err := json.Marshal(result)
	require.NoError(t, err)
	require.NoError(t, persister.WriteResult(key, data))

	saved, err := persister.GetResult(key, nil)
	require.NoError(t, err)
	return saved
}

func TestWriteResultUsesRunnerStartTime(t *testing.T) {
	const runnerStartTime = "2026-12-18T18:43:15.789602673+07:00"
	want := time.Date(2026, time.December, 18, 18, 43, 15, 789602673, time.FixedZone("UTC+7", 7*60*60))

	saved := writeAndReadMesheryResult(t, newMesheryResultsPersisterForTest(t), &MesheryResult{
		Result: map[string]interface{}{"StartTime": runnerStartTime},
	})

	require.NotNil(t, saved.TestStartTime)
	require.True(
		t,
		want.Equal(*saved.TestStartTime),
		"saved start time = %s, want %s",
		saved.TestStartTime,
		want,
	)
	require.Equal(t, want.Nanosecond(), saved.TestStartTime.Nanosecond())
}

func TestWriteResultPreservesExplicitTestStartTime(t *testing.T) {
	explicitStartTime := time.Date(2026, time.December, 19, 9, 10, 11, 123456789, time.UTC)
	saved := writeAndReadMesheryResult(t, newMesheryResultsPersisterForTest(t), &MesheryResult{
		TestStartTime: &explicitStartTime,
		Result:        map[string]interface{}{"StartTime": "2026-12-18T18:43:15.789602673+07:00"},
	})

	require.NotNil(t, saved.TestStartTime)
	require.True(
		t,
		explicitStartTime.Equal(*saved.TestStartTime),
		"saved start time = %s, want %s",
		saved.TestStartTime,
		explicitStartTime,
	)
}

func TestWriteResultFallsBackToSaveTimeWithoutRunnerStartTime(t *testing.T) {
	tests := []struct {
		name   string
		result map[string]interface{}
	}{
		{name: "missing", result: map[string]interface{}{"qps": 1.0}},
		{name: "invalid", result: map[string]interface{}{"StartTime": "not-a-timestamp"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			persister := newMesheryResultsPersisterForTest(t)
			result := &MesheryResult{Result: test.result}

			beforeSave := time.Now()
			saved := writeAndReadMesheryResult(t, persister, result)
			afterSave := time.Now()

			require.NotNil(t, saved.TestStartTime)
			require.False(
				t,
				saved.TestStartTime.Before(beforeSave),
				"fallback timestamp %s predates save",
				saved.TestStartTime,
			)
			require.False(
				t,
				saved.TestStartTime.After(afterSave),
				"fallback timestamp %s follows save",
				saved.TestStartTime,
			)
		})
	}
}

func TestGetResultsAndGetAllResultsSearchAndSort(t *testing.T) {
	persister := newMesheryResultsPersisterForTest(t)
	profileA := core.Uuid(uuid.Must(uuid.NewV4()))
	profileB := core.Uuid(uuid.Must(uuid.NewV4()))
	base := time.Date(2026, time.December, 1, 10, 0, 0, 0, time.UTC)

	seed := []MesheryResult{
		{
			Name:               "Beta load test",
			Mesh:               "Istio",
			PerformanceProfile: &profileA,
			TestStartTime:      ptrTime(base.Add(1 * time.Hour)),
			Result:             map[string]interface{}{"ActualQPS": 100.0},
		},
		{
			Name:               "Alpha smoke test",
			Mesh:               "Linkerd",
			PerformanceProfile: &profileA,
			TestStartTime:      ptrTime(base.Add(3 * time.Hour)),
			Result:             map[string]interface{}{"ActualQPS": 200.0},
		},
		{
			Name:               "Gamma mesh test",
			Mesh:               "istio",
			PerformanceProfile: &profileA,
			TestStartTime:      ptrTime(base.Add(2 * time.Hour)),
			Result:             map[string]interface{}{"ActualQPS": 300.0},
		},
		{
			Name:               "Other profile Istio",
			Mesh:               "Consul",
			PerformanceProfile: &profileB,
			TestStartTime:      ptrTime(base.Add(4 * time.Hour)),
			Result:             map[string]interface{}{"ActualQPS": 400.0},
		},
	}

	for i := range seed {
		data, err := json.Marshal(&seed[i])
		require.NoError(t, err)
		require.NoError(t, persister.WriteResult(core.Uuid(uuid.Must(uuid.NewV4())), data))
	}

	namesOf := func(page MesheryResultPage) []string {
		names := make([]string, len(page.Results))
		for i, r := range page.Results {
			names[i] = r.Name
		}
		return names
	}

	fetch := func(t *testing.T, raw []byte, err error) MesheryResultPage {
		t.Helper()
		require.NoError(t, err)
		var page MesheryResultPage
		require.NoError(t, json.Unmarshal(raw, &page))
		return page
	}

	t.Run("default order is test_start_time desc", func(t *testing.T) {
		raw, err := persister.GetResults(0, 10, "", "", profileA.String(), nil)
		page := fetch(t, raw, err)
		require.Equal(t, 3, page.TotalCount)
		require.Equal(t, []string{"Alpha smoke test", "Gamma mesh test", "Beta load test"}, namesOf(page))
	})

	t.Run("sort by name asc and desc", func(t *testing.T) {
		rawAsc, err := persister.GetResults(0, 10, "", "name asc", profileA.String(), nil)
		require.Equal(t, []string{"Alpha smoke test", "Beta load test", "Gamma mesh test"}, namesOf(fetch(t, rawAsc, err)))

		rawDesc, err := persister.GetResults(0, 10, "", "name desc", profileA.String(), nil)
		require.Equal(t, []string{"Gamma mesh test", "Beta load test", "Alpha smoke test"}, namesOf(fetch(t, rawDesc, err)))
	})

	t.Run("sort by mesh asc and desc", func(t *testing.T) {
		rawAsc, err := persister.GetResults(0, 10, "", "mesh asc", profileA.String(), nil)
		pageAsc := fetch(t, rawAsc, err)
		require.Equal(t, 3, pageAsc.TotalCount)
		// SQLite's default BINARY collation orders "Istio" < "Linkerd" < "istio".
		require.Equal(t, []string{"Beta load test", "Alpha smoke test", "Gamma mesh test"}, namesOf(pageAsc))

		rawDesc, err := persister.GetResults(0, 10, "", "mesh desc", profileA.String(), nil)
		require.Equal(t, []string{"Gamma mesh test", "Alpha smoke test", "Beta load test"}, namesOf(fetch(t, rawDesc, err)))
	})

	t.Run("sort by camelCase testStartTime asc", func(t *testing.T) {
		raw, err := persister.GetResults(0, 10, "", "testStartTime asc", profileA.String(), nil)
		page := fetch(t, raw, err)
		require.Equal(t, []string{"Beta load test", "Gamma mesh test", "Alpha smoke test"}, namesOf(page))
	})

	t.Run("invalid order falls back to default", func(t *testing.T) {
		raw, err := persister.GetResults(0, 10, "", "name desc; DROP TABLE meshery_results", profileA.String(), nil)
		page := fetch(t, raw, err)
		require.Equal(t, 3, page.TotalCount)
		require.Equal(t, []string{"Alpha smoke test", "Gamma mesh test", "Beta load test"}, namesOf(page))
	})

	t.Run("case-insensitive search matches name and mesh and updates totalCount", func(t *testing.T) {
		raw, err := persister.GetResults(0, 10, "ISTIO", "name asc", profileA.String(), nil)
		page := fetch(t, raw, err)
		require.Equal(t, 2, page.TotalCount)
		require.Equal(t, []string{"Beta load test", "Gamma mesh test"}, namesOf(page))

		rawName, err := persister.GetResults(0, 10, "smoke", "", profileA.String(), nil)
		pageName := fetch(t, rawName, err)
		require.Equal(t, 1, pageName.TotalCount)
		require.Equal(t, []string{"Alpha smoke test"}, namesOf(pageName))
	})

	t.Run("GetAllResults applies search and sort across profiles", func(t *testing.T) {
		raw, err := persister.GetAllResults(0, 10, "istio", "name asc", nil)
		page := fetch(t, raw, err)
		require.Equal(t, 3, page.TotalCount)
		require.Equal(t, []string{"Beta load test", "Gamma mesh test", "Other profile Istio"}, namesOf(page))

		rawPaged, err := persister.GetAllResults(1, 2, "istio", "name asc", nil)
		paged := fetch(t, rawPaged, err)
		require.Equal(t, 3, paged.TotalCount)
		require.Equal(t, []string{"Other profile Istio"}, namesOf(paged))
	})

	t.Run("whitespace-only search does not filter", func(t *testing.T) {
		raw, err := persister.GetResults(0, 10, "   ", "", profileA.String(), nil)
		page := fetch(t, raw, err)
		require.Equal(t, 3, page.TotalCount)
	})
}

func TestDefaultLocalProviderFetchResultsForwardsSearchAndOrder(t *testing.T) {
	persister := newMesheryResultsPersisterForTest(t)
	provider := &DefaultLocalProvider{ResultPersister: persister}
	profileA := core.Uuid(uuid.Must(uuid.NewV4()))
	profileB := core.Uuid(uuid.Must(uuid.NewV4()))
	base := time.Date(2026, time.December, 1, 10, 0, 0, 0, time.UTC)

	seed := []MesheryResult{
		{Name: "Beta", Mesh: "Istio", PerformanceProfile: &profileA, TestStartTime: ptrTime(base.Add(1 * time.Hour)), Result: map[string]interface{}{"ActualQPS": 100.0}},
		{Name: "Alpha", Mesh: "Istio", PerformanceProfile: &profileA, TestStartTime: ptrTime(base.Add(2 * time.Hour)), Result: map[string]interface{}{"ActualQPS": 200.0}},
		{Name: "Gamma", Mesh: "Linkerd", PerformanceProfile: &profileB, TestStartTime: ptrTime(base.Add(3 * time.Hour)), Result: map[string]interface{}{"ActualQPS": 300.0}},
	}
	for i := range seed {
		data, err := json.Marshal(&seed[i])
		require.NoError(t, err)
		require.NoError(t, persister.WriteResult(core.Uuid(uuid.Must(uuid.NewV4())), data))
	}

	raw, err := provider.FetchResults("", "0", "10", "istio", "name asc", profileA.String())
	require.NoError(t, err)
	var page MesheryResultPage
	require.NoError(t, json.Unmarshal(raw, &page))
	require.Equal(t, 2, page.TotalCount)
	require.Equal(t, "Alpha", page.Results[0].Name)
	require.Equal(t, "Beta", page.Results[1].Name)

	rawAll, err := provider.FetchAllResults("", "0", "10", "gamma", "name desc", "", "")
	require.NoError(t, err)
	var allPage MesheryResultPage
	require.NoError(t, json.Unmarshal(rawAll, &allPage))
	require.Equal(t, 1, allPage.TotalCount)
	require.Equal(t, "Gamma", allPage.Results[0].Name)
}

func ptrTime(t time.Time) *time.Time {
	return &t
}
