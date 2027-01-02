package models

import (
	"encoding/json"
	"fmt"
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

// The performance calendar asks for a range of days with from and to, and shows
// each run on the date it was recorded on. The start times below are stored in
// different offsets: the range compares the recorded dates, both ends included,
// and the order compares the instants.
func TestGetAllResultsFiltersByDateRangeNewestFirst(t *testing.T) {
	persister := newMesheryResultsPersisterForTest(t)
	for name, start := range map[string]time.Time{
		"nov":       time.Date(2026, time.November, 15, 12, 0, 0, 0, time.UTC),
		"dec-mid":   time.Date(2026, time.December, 10, 12, 0, 0, 0, time.FixedZone("UTC-5", -5*60*60)),
		"dec-late":  time.Date(2026, time.December, 31, 23, 30, 0, 0, time.FixedZone("UTC+7", 7*60*60)),
		"dec-west":  time.Date(2026, time.December, 31, 20, 0, 0, 0, time.FixedZone("UTC-5", -5*60*60)),
		"jan-first": time.Date(2027, time.January, 1, 3, 0, 0, 0, time.FixedZone("UTC+5:30", 5*60*60+30*60)),
		"jan":       time.Date(2027, time.January, 10, 8, 0, 0, 0, time.UTC),
	} {
		writeAndReadMesheryResult(t, persister, &MesheryResult{Name: name, TestStartTime: &start})
	}

	for _, tc := range []struct {
		name, from, to string
		page, size     uint64
		want           []string
		total          int
	}{
		{"no range", "", "", 0, 10, []string{"jan", "dec-west", "jan-first", "dec-late", "dec-mid", "nov"}, 6},
		{"december", "2026-12-01", "2026-12-31", 0, 10, []string{"dec-west", "dec-late", "dec-mid"}, 3},
		{"january", "2027-01-01", "2027-01-31", 0, 10, []string{"jan", "jan-first"}, 2},
		{"from only", "2026-12-01", "", 0, 10, []string{"jan", "dec-west", "jan-first", "dec-late", "dec-mid"}, 5},
		{"to is inclusive", "", "2026-12-10", 0, 10, []string{"dec-mid", "nov"}, 2},
		{"malformed from is not applied", "2026-13-01", "2026-12-31", 0, 10, []string{"dec-west", "dec-late", "dec-mid", "nov"}, 4},
		{"malformed to is not applied", "2027-01-01", "2027-02-30", 0, 10, []string{"jan", "jan-first"}, 2},
		{"second page", "", "", 1, 1, []string{"dec-west"}, 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, err := persister.GetAllResults(tc.page, tc.size, "", "", tc.from, tc.to, nil)
			require.NoError(t, err)
			var got MesheryResultPage
			require.NoError(t, json.Unmarshal(b, &got))
			var names []string
			for _, r := range got.Results {
				names = append(names, r.Name)
			}
			require.Equal(t, tc.want, names)
			require.Equal(t, tc.total, got.TotalCount)
		})
	}
}

// Runs started within the same second still come back newest first.
func TestGetAllResultsOrdersWithinOneSecond(t *testing.T) {
	persister := newMesheryResultsPersisterForTest(t)
	base := time.Date(2026, time.December, 10, 12, 0, 0, 0, time.UTC)
	// The ids run the other way, so the id tiebreaker alone would list early first.
	for _, run := range []struct {
		name, id string
		offset   time.Duration
	}{
		{"early", "00000000-0000-0000-0000-000000000003", 100 * time.Millisecond},
		{"middle", "00000000-0000-0000-0000-000000000002", 500 * time.Millisecond},
		{"late", "00000000-0000-0000-0000-000000000001", 900 * time.Millisecond},
	} {
		start := base.Add(run.offset)
		data, err := json.Marshal(&MesheryResult{Name: run.name, TestStartTime: &start})
		require.NoError(t, err)
		require.NoError(t, persister.WriteResult(core.Uuid(uuid.Must(uuid.FromString(run.id))), data))
	}

	for page, want := range []string{"late", "middle", "early"} {
		b, err := persister.GetAllResults(uint64(page), 1, "", "", "", "", nil)
		require.NoError(t, err)
		var got MesheryResultPage
		require.NoError(t, json.Unmarshal(b, &got))
		require.Len(t, got.Results, 1)
		require.Equal(t, want, got.Results[0].Name, "page %d", page)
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
		require.Len(t, pageAsc.Results, 3)
		require.ElementsMatch(t, []string{"Beta load test", "Gamma mesh test"}, namesOf(pageAsc)[:2])
		require.Equal(t, "Alpha smoke test", pageAsc.Results[2].Name)

		rawDesc, err := persister.GetResults(0, 10, "", "mesh desc", profileA.String(), nil)
		pageDesc := fetch(t, rawDesc, err)
		require.Equal(t, 3, pageDesc.TotalCount)
		require.Len(t, pageDesc.Results, 3)
		require.Equal(t, "Alpha smoke test", pageDesc.Results[0].Name)
		require.ElementsMatch(t, []string{"Beta load test", "Gamma mesh test"}, namesOf(pageDesc)[1:])
	})

	t.Run("sort by name is case-insensitive", func(t *testing.T) {
		casePersister := newMesheryResultsPersisterForTest(t)
		caseSeed := []MesheryResult{
			{Name: "Beta", Mesh: "Istio", PerformanceProfile: &profileA, TestStartTime: ptrTime(base.Add(1 * time.Hour)), Result: map[string]interface{}{"ActualQPS": 1.0}},
			{Name: "alpha", Mesh: "Istio", PerformanceProfile: &profileA, TestStartTime: ptrTime(base.Add(2 * time.Hour)), Result: map[string]interface{}{"ActualQPS": 2.0}},
			{Name: "Gamma", Mesh: "Istio", PerformanceProfile: &profileA, TestStartTime: ptrTime(base.Add(3 * time.Hour)), Result: map[string]interface{}{"ActualQPS": 3.0}},
		}
		for i := range caseSeed {
			data, err := json.Marshal(&caseSeed[i])
			require.NoError(t, err)
			require.NoError(t, casePersister.WriteResult(core.Uuid(uuid.Must(uuid.NewV4())), data))
		}

		rawAsc, err := casePersister.GetResults(0, 10, "", "name asc", profileA.String(), nil)
		require.Equal(t, []string{"alpha", "Beta", "Gamma"}, namesOf(fetch(t, rawAsc, err)))

		rawDesc, err := casePersister.GetResults(0, 10, "", "name desc", profileA.String(), nil)
		require.Equal(t, []string{"Gamma", "Beta", "alpha"}, namesOf(fetch(t, rawDesc, err)))
	})

	t.Run("search escapes SQL LIKE wildcards", func(t *testing.T) {
		escapePersister := newMesheryResultsPersisterForTest(t)
		escapeSeed := []MesheryResult{
			{Name: "run_1", Mesh: "mesh_a", PerformanceProfile: &profileA, TestStartTime: ptrTime(base.Add(1 * time.Hour)), Result: map[string]interface{}{"ActualQPS": 1.0}},
			{Name: "runA1", Mesh: "meshXa", PerformanceProfile: &profileA, TestStartTime: ptrTime(base.Add(2 * time.Hour)), Result: map[string]interface{}{"ActualQPS": 2.0}},
			{Name: "50% load", Mesh: "100%", PerformanceProfile: &profileA, TestStartTime: ptrTime(base.Add(3 * time.Hour)), Result: map[string]interface{}{"ActualQPS": 3.0}},
			{Name: "500 load", Mesh: "1000", PerformanceProfile: &profileA, TestStartTime: ptrTime(base.Add(4 * time.Hour)), Result: map[string]interface{}{"ActualQPS": 4.0}},
			{Name: `a\b`, Mesh: `c\d`, PerformanceProfile: &profileA, TestStartTime: ptrTime(base.Add(5 * time.Hour)), Result: map[string]interface{}{"ActualQPS": 5.0}},
			{Name: "ab", Mesh: "cd", PerformanceProfile: &profileA, TestStartTime: ptrTime(base.Add(6 * time.Hour)), Result: map[string]interface{}{"ActualQPS": 6.0}},
		}
		for i := range escapeSeed {
			data, err := json.Marshal(&escapeSeed[i])
			require.NoError(t, err)
			require.NoError(t, escapePersister.WriteResult(core.Uuid(uuid.Must(uuid.NewV4())), data))
		}

		tests := []struct {
			search string
			want   []string
		}{
			{search: "run_1", want: []string{"run_1"}},
			{search: "mesh_a", want: []string{"run_1"}},
			{search: "50%", want: []string{"50% load"}},
			{search: "100%", want: []string{"50% load"}},
			{search: `a\b`, want: []string{`a\b`}},
			{search: `c\d`, want: []string{`a\b`}},
		}
		for _, tc := range tests {
			raw, err := escapePersister.GetResults(0, 10, tc.search, "name asc", profileA.String(), nil)
			page := fetch(t, raw, err)
			require.Equal(t, len(tc.want), page.TotalCount, "search %q", tc.search)
			require.Equal(t, tc.want, namesOf(page), "search %q", tc.search)

			rawAll, err := escapePersister.GetAllResults(0, 10, tc.search, "name asc", "", "", nil)
			allPage := fetch(t, rawAll, err)
			require.Equal(t, len(tc.want), allPage.TotalCount, "GetAllResults search %q", tc.search)
			require.Equal(t, tc.want, namesOf(allPage), "GetAllResults search %q", tc.search)
		}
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
		raw, err := persister.GetAllResults(0, 10, "istio", "name asc", "", "", nil)
		page := fetch(t, raw, err)
		require.Equal(t, 3, page.TotalCount)
		require.Equal(t, []string{"Beta load test", "Gamma mesh test", "Other profile Istio"}, namesOf(page))

		rawPaged, err := persister.GetAllResults(1, 2, "istio", "name asc", "", "", nil)
		paged := fetch(t, rawPaged, err)
		require.Equal(t, 3, paged.TotalCount)
		require.Equal(t, []string{"Other profile Istio"}, namesOf(paged))
	})

	t.Run("whitespace-only search does not filter", func(t *testing.T) {
		raw, err := persister.GetResults(0, 10, "   ", "", profileA.String(), nil)
		page := fetch(t, raw, err)
		require.Equal(t, 3, page.TotalCount)
	})

	t.Run("search matches Unicode and ASCII case-insensitively", func(t *testing.T) {
		unicodePersister := newMesheryResultsPersisterForTest(t)
		unicodeSeed := []MesheryResult{
			{Name: "Éclair", Mesh: "Café", PerformanceProfile: &profileA, TestStartTime: ptrTime(base.Add(1 * time.Hour)), Result: map[string]interface{}{"ActualQPS": 1.0}},
			{Name: "Eclair", Mesh: "Istio", PerformanceProfile: &profileA, TestStartTime: ptrTime(base.Add(2 * time.Hour)), Result: map[string]interface{}{"ActualQPS": 2.0}},
		}
		for i := range unicodeSeed {
			data, err := json.Marshal(&unicodeSeed[i])
			require.NoError(t, err)
			require.NoError(t, unicodePersister.WriteResult(core.Uuid(uuid.Must(uuid.NewV4())), data))
		}

		tests := []struct {
			search string
			want   string
		}{
			{search: "Éclair", want: "Éclair"},
			{search: "éclair", want: "Éclair"},
			{search: "ÉCLAIR", want: "Éclair"},
			{search: "café", want: "Éclair"},
			{search: "CAFÉ", want: "Éclair"},
			{search: "Eclair", want: "Eclair"},
			{search: "eclair", want: "Eclair"},
		}
		for _, tc := range tests {
			raw, err := unicodePersister.GetResults(0, 10, tc.search, "name asc", profileA.String(), nil)
			page := fetch(t, raw, err)
			require.Equal(t, 1, page.TotalCount, "GetResults search %q", tc.search)
			require.Len(t, page.Results, 1, "GetResults search %q", tc.search)
			require.Equal(t, tc.want, page.Results[0].Name, "GetResults search %q", tc.search)

			rawAll, err := unicodePersister.GetAllResults(0, 10, tc.search, "name asc", "", "", nil)
			allPage := fetch(t, rawAll, err)
			require.Equal(t, 1, allPage.TotalCount, "GetAllResults search %q", tc.search)
			require.Len(t, allPage.Results, 1, "GetAllResults search %q", tc.search)
			require.Equal(t, tc.want, allPage.Results[0].Name, "GetAllResults search %q", tc.search)
		}
	})

	t.Run("sort by test_start_time is chronological across timezone offsets with nulls last", func(t *testing.T) {
		tzPersister := newMesheryResultsPersisterForTest(t)
		profileID := core.Uuid(uuid.Must(uuid.NewV4()))

		earlier := time.Date(2026, time.December, 31, 23, 30, 0, 0, time.FixedZone("UTC+7", 7*60*60)) // 2026-12-31T16:30:00Z
		later := time.Date(2026, time.December, 31, 20, 0, 0, 0, time.FixedZone("UTC-5", -5*60*60))   // 2027-01-01T01:00:00Z
		middle := time.Date(2026, time.December, 31, 20, 0, 0, 0, time.UTC)                           // 2026-12-31T20:00:00Z

		for _, r := range []MesheryResult{
			{Name: "earlier-plus07", Mesh: "Istio", PerformanceProfile: &profileID, TestStartTime: &earlier, Result: map[string]interface{}{"ActualQPS": 1.0}},
			{Name: "later-minus05", Mesh: "Istio", PerformanceProfile: &profileID, TestStartTime: &later, Result: map[string]interface{}{"ActualQPS": 2.0}},
			{Name: "middle-utc", Mesh: "Istio", PerformanceProfile: &profileID, TestStartTime: &middle, Result: map[string]interface{}{"ActualQPS": 3.0}},
		} {
			data, err := json.Marshal(&r)
			require.NoError(t, err)
			require.NoError(t, tzPersister.WriteResult(core.Uuid(uuid.Must(uuid.NewV4())), data))
		}

		// WriteResult fills nil TestStartTime with time.Now(), so insert NULL directly.
		require.NoError(t, tzPersister.DB.Table("meshery_results").Create(&localMesheryResultDBRepresentation{
			ID:                 core.Uuid(uuid.Must(uuid.NewV4())),
			Name:               "missing-start-time",
			Mesh:               "Istio",
			PerformanceProfile: &profileID,
			Result:             []byte(`{}`),
			TestStartTime:      nil,
		}).Error)

		cases := []struct {
			name   string
			search string
			order  string
			want   []string
		}{
			{name: "default desc", order: "", want: []string{"later-minus05", "middle-utc", "earlier-plus07", "missing-start-time"}},
			{name: "explicit desc", order: "testStartTime desc", want: []string{"later-minus05", "middle-utc", "earlier-plus07", "missing-start-time"}},
			{name: "explicit asc", order: "testStartTime asc", want: []string{"earlier-plus07", "middle-utc", "later-minus05", "missing-start-time"}},
			{name: "searched desc", search: "istio", order: "testStartTime desc", want: []string{"later-minus05", "middle-utc", "earlier-plus07", "missing-start-time"}},
			{name: "searched asc", search: "istio", order: "testStartTime asc", want: []string{"earlier-plus07", "middle-utc", "later-minus05", "missing-start-time"}},
		}
		for _, tc := range cases {
			raw, err := tzPersister.GetResults(0, 10, tc.search, tc.order, profileID.String(), nil)
			page := fetch(t, raw, err)
			require.Equal(t, 4, page.TotalCount, tc.name)
			require.Equal(t, tc.want, namesOf(page), tc.name)

			rawAll, err := tzPersister.GetAllResults(0, 10, tc.search, tc.order, "", "", nil)
			allPage := fetch(t, rawAll, err)
			require.Equal(t, 4, allPage.TotalCount, "GetAllResults %s", tc.name)
			require.Equal(t, tc.want, namesOf(allPage), "GetAllResults %s", tc.name)
		}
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
		{Name: "Gamma", Mesh: "Istio", PerformanceProfile: &profileB, TestStartTime: ptrTime(base.Add(3 * time.Hour)), Result: map[string]interface{}{"ActualQPS": 300.0}},
		{Name: "Delta", Mesh: "Linkerd", PerformanceProfile: &profileA, TestStartTime: ptrTime(base.Add(4 * time.Hour)), Result: map[string]interface{}{"ActualQPS": 400.0}},
	}
	for i := range seed {
		data, err := json.Marshal(&seed[i])
		require.NoError(t, err)
		require.NoError(t, persister.WriteResult(core.Uuid(uuid.Must(uuid.NewV4())), data))
	}

	raw, err := provider.FetchResults("", "0", "10", "istio", "name desc", profileA.String())
	require.NoError(t, err)
	var page MesheryResultPage
	require.NoError(t, json.Unmarshal(raw, &page))
	require.Equal(t, 2, page.TotalCount)
	require.Len(t, page.Results, 2)
	require.Equal(t, "Beta", page.Results[0].Name)
	require.Equal(t, "Alpha", page.Results[1].Name)

	rawAll, err := provider.FetchAllResults("", "0", "10", "istio", "name desc", "", "")
	require.NoError(t, err)
	var allPage MesheryResultPage
	require.NoError(t, json.Unmarshal(rawAll, &allPage))
	require.Equal(t, 3, allPage.TotalCount)
	require.Len(t, allPage.Results, 3)
	require.Equal(t, "Gamma", allPage.Results[0].Name)
	require.Equal(t, "Beta", allPage.Results[1].Name)
	require.Equal(t, "Alpha", allPage.Results[2].Name)
}

func TestGetResultsSearchExceedingSQLiteVariableLimit(t *testing.T) {
	const totalRows = 32767

	persister := newMesheryResultsPersisterForTest(t)
	profileA := core.Uuid(uuid.Must(uuid.NewV4()))
	base := time.Date(2026, time.December, 1, 10, 0, 0, 0, time.UTC)

	rows := make([]localMesheryResultDBRepresentation, totalRows)
	for i := range rows {
		ts := base.Add(time.Duration(i) * time.Second)
		rows[i] = localMesheryResultDBRepresentation{
			ID:                 core.Uuid(uuid.Must(uuid.NewV4())),
			Name:               fmt.Sprintf("load-%05d", i),
			Mesh:               "Istio",
			PerformanceProfile: &profileA,
			Result:             []byte(`{}`),
			TestStartTime:      &ts,
		}
	}
	require.NoError(t, persister.DB.Table("meshery_results").CreateInBatches(&rows, 100).Error)

	for _, tc := range []struct {
		name  string
		fetch func() ([]byte, error)
	}{
		{
			name: "GetResults",
			fetch: func() ([]byte, error) {
				return persister.GetResults(0, totalRows, "load-", "name asc", profileA.String(), nil)
			},
		},
		{
			name: "GetAllResults",
			fetch: func() ([]byte, error) {
				return persister.GetAllResults(0, totalRows, "load-", "name asc", "", "", nil)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := tc.fetch()
			require.NoError(t, err)

			var page MesheryResultPage
			require.NoError(t, json.Unmarshal(raw, &page))
			require.Equal(t, totalRows, page.TotalCount)
			require.Len(t, page.Results, totalRows)
			require.Equal(t, "load-00000", page.Results[0].Name)
			require.Equal(t, "load-00899", page.Results[899].Name)
			require.Equal(t, "load-00900", page.Results[900].Name)
			require.Equal(t, fmt.Sprintf("load-%05d", totalRows-1), page.Results[totalRows-1].Name)
		})
	}
}

func ptrTime(t time.Time) *time.Time {
	return &t
}
