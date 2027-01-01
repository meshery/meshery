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

// A profile's results page lists its newest runs first, whatever order the
// runs were stored in, and only that profile's runs.
func TestGetResultsListsAProfilesNewestRunsFirst(t *testing.T) {
	persister := newMesheryResultsPersisterForTest(t)
	profile := core.Uuid(uuid.Must(uuid.FromString("00000000-0000-0000-0000-0000000000aa")))
	other := core.Uuid(uuid.Must(uuid.FromString("00000000-0000-0000-0000-0000000000bb")))
	base := time.Date(2026, time.December, 1, 9, 0, 0, 0, time.UTC)

	for i, run := range []struct {
		name    string
		profile core.Uuid
		start   time.Time
	}{
		{"oldest", profile, base},
		{"other-profile", other, base.Add(72 * time.Hour)},
		{"middle", profile, base.Add(24 * time.Hour)},
		{"newest", profile, base.Add(48 * time.Hour)},
	} {
		start := run.start
		id := core.Uuid(uuid.Must(uuid.FromString(fmt.Sprintf("00000000-0000-0000-0000-00000000000%d", i+1))))
		data, err := json.Marshal(&MesheryResult{Name: run.name, PerformanceProfile: &run.profile, TestStartTime: &start})
		require.NoError(t, err)
		require.NoError(t, persister.WriteResult(id, data))
	}

	var names []string
	for page := uint64(0); page < 3; page++ {
		b, err := persister.GetResults(page, 1, profile.String(), nil)
		require.NoError(t, err)
		var got MesheryResultPage
		require.NoError(t, json.Unmarshal(b, &got))
		require.Equal(t, 3, got.TotalCount)
		require.Len(t, got.Results, 1)
		names = append(names, got.Results[0].Name)
	}
	require.Equal(t, []string{"newest", "middle", "oldest"}, names)
}
