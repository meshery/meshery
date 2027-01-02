package models

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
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
			b, err := persister.GetAllResults(tc.page, tc.size, tc.from, tc.to, nil)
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
		b, err := persister.GetAllResults(uint64(page), 1, "", "", nil)
		require.NoError(t, err)
		var got MesheryResultPage
		require.NoError(t, json.Unmarshal(b, &got))
		require.Len(t, got.Results, 1)
		require.Equal(t, want, got.Results[0].Name, "page %d", page)
	}
}

func TestMesheryResultsPersisterGetResults_SearchAndOrder(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to create in-memory database: %v", err)
	}
	if err := db.AutoMigrate(&MesheryResult{}); err != nil {
		t.Fatalf("failed to auto-migrate meshery results: %v", err)
	}
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}
	persister := &MesheryResultsPersister{DB: &database.Handler{DB: db}}
	profileID := uuid.Must(uuid.NewV4())
	otherProfileID := uuid.Must(uuid.NewV4())
	now := time.Now().UTC().Round(time.Second)

	seed := []struct {
		id        string
		name      string
		mesh      string
		profileID uuid.UUID
		startTime *time.Time
	}{
		{"11111111-1111-4111-8111-111111111111", "alpha-run", "istio", profileID, timePtr(now.Add(-3 * time.Hour))},
		{"22222222-2222-4222-8222-222222222222", "beta-run", "linkerd", profileID, timePtr(now.Add(-2 * time.Hour))},
		{"33333333-3333-4333-8333-333333333333", "gamma-test", "istio", profileID, timePtr(now.Add(-time.Hour))},
		{"44444444-4444-4444-8444-444444444444", "delta", "cilium", profileID, nil},
		{"55555555-5555-4555-8555-555555555555", "alpha-other", "istio", otherProfileID, timePtr(now)},
	}
	for _, s := range seed {
		err := db.Exec(
			"INSERT INTO meshery_results (id, name, mesh, performance_profile, result, test_start_time) VALUES (?, ?, ?, ?, ?, ?)",
			s.id, s.name, s.mesh, s.profileID.String(), "{}", s.startTime,
		).Error
		if err != nil {
			t.Fatalf("failed to seed result %s: %v", s.name, err)
		}
	}

	for _, tc := range []struct {
		search string
		order  string
		want   []string
	}{
		{"", "name asc", []string{"alpha-run", "beta-run", "delta", "gamma-test"}},
		{"", "name desc", []string{"gamma-test", "delta", "beta-run", "alpha-run"}},
		{"", "mesh asc", []string{"delta", "alpha-run", "gamma-test", "beta-run"}},
		{"", "mesh desc", []string{"beta-run", "alpha-run", "gamma-test", "delta"}},
		{"", "bogus desc", []string{"gamma-test", "beta-run", "alpha-run", "delta"}},
		{"", "testStartTime asc", []string{"alpha-run", "beta-run", "gamma-test", "delta"}},
		{"", "testStartTime desc", []string{"gamma-test", "beta-run", "alpha-run", "delta"}},
		{"RUN", "", []string{"beta-run", "alpha-run"}},
		{"gamma", "name asc", []string{"gamma-test"}},
	} {
		got, err := persister.GetResults(0, 10, tc.search, tc.order, profileID.String(), log)
		if err != nil {
			t.Fatalf("GetResults(search=%q, order=%q): %v", tc.search, tc.order, err)
		}
		var page MesheryResultPage
		if err := json.Unmarshal(got, &page); err != nil {
			t.Fatalf("search %q order %q: decode response: %v", tc.search, tc.order, err)
		}
		names := make([]string, 0, len(page.Results))
		for _, result := range page.Results {
			names = append(names, result.Name)
		}
		if !reflect.DeepEqual(names, tc.want) {
			t.Errorf("search %q order %q: got %v, want %v", tc.search, tc.order, names, tc.want)
		}
		if page.TotalCount != len(tc.want) {
			t.Errorf("search %q order %q: totalCount got %d, want %d", tc.search, tc.order, page.TotalCount, len(tc.want))
		}
	}
}

func timePtr(t time.Time) *time.Time {
	return &t
}

func TestMesheryResultsPersisterGetResults_SearchEscapesWildcards(t *testing.T) {
	persister := newMesheryResultsPersisterForTest(t)
	log, err := logger.New("test", logger.Options{})
	require.NoError(t, err)
	profileID := uuid.Must(uuid.NewV4())
	for i, name := range []string{"my_run", "myXrun", "Zebra-run", "alpha-run"} {
		err := persister.DB.DB.Exec(
			"INSERT INTO meshery_results (id, name, mesh, performance_profile, result) VALUES (?, ?, ?, ?, ?)",
			uuid.Must(uuid.NewV4()).String(), name, "istio", profileID.String(), "{}",
		).Error
		require.NoError(t, err, "seed %d", i)
	}
	namesFor := func(search, order string) []string {
		got, err := persister.GetResults(0, 10, search, order, profileID.String(), log)
		require.NoError(t, err)
		var page MesheryResultPage
		require.NoError(t, json.Unmarshal(got, &page))
		names := make([]string, 0, len(page.Results))
		for _, result := range page.Results {
			names = append(names, result.Name)
		}
		return names
	}
	require.Equal(t, []string{"my_run"}, namesFor("my_run", ""))
	require.Empty(t, namesFor("%", ""))
	require.Equal(t, []string{"alpha-run", "my_run", "myXrun", "Zebra-run"}, namesFor("", "name asc"))

	startTime := time.Now().UTC().Round(time.Second)
	for _, row := range []struct{ id, name string }{
		{"00000000-0000-4000-8000-000000000002", "tie-a"},
		{"00000000-0000-4000-8000-000000000001", "tie-z"},
	} {
		err := persister.DB.DB.Exec(
			"INSERT INTO meshery_results (id, name, mesh, performance_profile, result, test_start_time) VALUES (?, ?, ?, ?, ?, ?)",
			row.id, row.name, "istio", profileID.String(), "{}", startTime,
		).Error
		require.NoError(t, err)
	}
	require.Equal(t, []string{"tie-z", "tie-a"}, namesFor("tie", "testStartTime desc"))

	for _, row := range []struct {
		name      string
		startTime time.Time
	}{
		{"offset-a", time.Date(2026, time.December, 31, 23, 30, 0, 0, time.FixedZone("UTC+7", 7*60*60))},
		{"offset-b", time.Date(2026, time.December, 31, 20, 0, 0, 0, time.FixedZone("UTC-5", -5*60*60))},
	} {
		err := persister.DB.DB.Exec(
			"INSERT INTO meshery_results (id, name, mesh, performance_profile, result, test_start_time) VALUES (?, ?, ?, ?, ?, ?)",
			uuid.Must(uuid.NewV4()).String(), row.name, "istio", profileID.String(), "{}", row.startTime,
		).Error
		require.NoError(t, err)
	}
	require.Equal(t, []string{"offset-b", "offset-a"}, namesFor("offset", "testStartTime desc"))
	require.Equal(t, []string{"offset-a", "offset-b"}, namesFor("offset", "testStartTime asc"))

	err = persister.DB.DB.Exec(
		"INSERT INTO meshery_results (id, name, mesh, performance_profile, result) VALUES (?, ?, ?, ?, ?)",
		uuid.Must(uuid.NewV4()).String(), "Тест Ünit-run", "istio", profileID.String(), "{}",
	).Error
	require.NoError(t, err)
	require.Equal(t, []string{"Тест Ünit-run"}, namesFor("Тест", ""))
	require.Equal(t, []string{"Тест Ünit-run"}, namesFor("ÜNIT", ""))
}
