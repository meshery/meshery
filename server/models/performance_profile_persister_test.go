package models

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/database"
	mkerrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
	"github.com/stretchr/testify/require"
)

func TestPerformanceProfileIndexPreservesQueries(t *testing.T) {
	db := newMigratedDB(t)
	ppp := &PerformanceProfilePersister{DB: db}
	ids := []core.Uuid{mustUUID(t), mustUUID(t), mustUUID(t)}
	for i, name := range []string{"alpha", "beta", "empty"} {
		if err := db.Create(&PerformanceProfile{ID: ids[i], Owner: mustUUID(t), Name: name}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i, profile := range []core.Uuid{ids[0], ids[0], ids[1]} {
		if err := db.Exec("INSERT INTO meshery_results (id, name, performance_profile, test_start_time, result) VALUES (?, ?, ?, ?, ?)",
			mustUUID(t), "run", profile, time.Date(2026, 1, i+1, 0, 0, 0, 0, time.UTC), `{"ok":true}`).Error; err != nil {
			t.Fatal(err)
		}
	}
	// Compare the actual persister responses on the same rows, first without
	// the index and then with it; this pins sorting, filtering and pagination.
	if err := db.Exec("DROP INDEX idx_meshery_results_performance_profile").Error; err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		search, order string
		page, size    uint64
	}{
		{"", "name asc", 0, 3},
		{"", "name asc", 1, 1},
		{"a", "name desc", 0, 1},
		{"", "lastRun desc", 0, 3},
	}
	before := make([]string, len(cases))
	for i, tc := range cases {
		raw, err := ppp.GetPerformanceProfiles("", tc.search, tc.order, tc.page, tc.size)
		if err != nil {
			t.Fatal(err)
		}
		before[i] = string(raw)
	}
	var page PerformanceProfilePage
	if err := json.Unmarshal([]byte(before[0]), &page); err != nil {
		t.Fatal(err)
	}
	if page.TotalCount != 3 || len(page.Profiles) != 3 ||
		page.Profiles[0].TotalResults != 2 || page.Profiles[1].TotalResults != 1 ||
		page.Profiles[2].TotalResults != 0 || page.Profiles[2].LastRun.Valid {
		t.Fatalf("unexpected profile aggregates: %s", before[0])
	}
	if !page.Profiles[0].LastRun.Valid || !strings.HasPrefix(page.Profiles[0].LastRun.Time.Format(time.RFC3339), "2026-01-02") {
		t.Fatalf("lastRun must reflect latest saved result: %s", before[0])
	}
	var filtered, second, byLastRun PerformanceProfilePage
	if err := json.Unmarshal([]byte(before[2]), &filtered); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(before[1]), &second); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(before[3]), &byLastRun); err != nil {
		t.Fatal(err)
	}
	if filtered.TotalCount != 2 || len(filtered.Profiles) != 1 || filtered.Profiles[0].Name != "beta" ||
		second.TotalCount != 3 || len(second.Profiles) != 1 || second.Profiles[0].Name != "beta" ||
		byLastRun.Profiles[0].Name != "beta" {
		t.Fatalf("filter/order/pagination changed: filtered=%s second=%s lastRun=%s", before[2], before[1], before[3])
	}
	mrp := &MesheryResultsPersister{DB: db}
	resultsBefore, err := mrp.GetResults(0, 10, ids[0].String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrateMesheryResultsProfileIndex(db); err != nil {
		t.Fatal(err)
	}
	for i, tc := range cases {
		raw, err := ppp.GetPerformanceProfiles("", tc.search, tc.order, tc.page, tc.size)
		if err != nil || string(raw) != before[i] {
			t.Fatalf("list case %d changed after indexing: err=%v before=%s after=%s", i, err, before[i], raw)
		}
	}
	resultsAfter, err := mrp.GetResults(0, 10, ids[0].String(), nil)
	if err != nil || string(resultsAfter) != string(resultsBefore) {
		t.Fatalf("profile result page changed: err=%v before=%s after=%s", err, resultsBefore, resultsAfter)
	}
	var results MesheryResultPage
	if err := json.Unmarshal(resultsAfter, &results); err != nil {
		t.Fatal(err)
	}
	if results.TotalCount != 2 || len(results.Results) != 2 {
		t.Fatalf("profile-scoped retrieval: %s", resultsAfter)
	}
	for i, want := range []int{1, 0} {
		raw, err := mrp.GetResults(0, 10, ids[i+1].String(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &results); err != nil {
			t.Fatal(err)
		}
		if results.TotalCount != want || len(results.Results) != want {
			t.Fatalf("profile %d result count = %s, want %d", i+1, raw, want)
		}
	}
}

// newMigratedDB returns an in-memory database carrying exactly the schema boot
// creates, so these tests read the same columns a running server does.
func newMigratedDB(t *testing.T) *database.Handler {
	t.Helper()

	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: ":memory:"})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	if err := AutoMigrateSystemTables(&db); err != nil {
		t.Fatalf("AutoMigrateSystemTables: %v", err)
	}
	return &db
}

func mustUUID(t *testing.T) core.Uuid {
	t.Helper()

	id, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("new uuid: %v", err)
	}
	return core.Uuid(id)
}

// TestGetPerformanceProfilesReadsMigratedColumns is the regression test for a
// silent total failure of performance-profile listing on the local provider.
//
// PerformanceProfile is the schemas type, and schemas renamed its owner field
// from UserID (`db:"user_id"`) to Owner (`db:"owner"`). AutoMigrate therefore
// creates an `owner` column, but the SELECT here still named `user_id`. Every
// read failed with "no such column: user_id", and because the gorm errors were
// discarded the persister answered HTTP 200 with an empty list - the UI and
// `mesheryctl perf profile` showed zero profiles no matter how many were saved,
// and nothing was logged.
//
// A saved profile MUST come back, and its owner MUST survive the round trip.
func TestGetPerformanceProfilesReadsMigratedColumns(t *testing.T) {
	db := newMigratedDB(t)
	ppp := &PerformanceProfilePersister{DB: db}

	owner := mustUUID(t)
	profile := &PerformanceProfile{
		ID:       mustUUID(t),
		Name:     "istio-30s",
		Owner:    owner,
		Duration: "30s",
	}
	if err := ppp.SavePerformanceProfile(profile.ID, profile); err != nil {
		t.Fatalf("SavePerformanceProfile: %v", err)
	}

	raw, err := ppp.GetPerformanceProfiles("", "", "", 0, 10)
	if err != nil {
		t.Fatalf("GetPerformanceProfiles: %v", err)
	}

	var page PerformanceProfilePage
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatalf("unmarshal page: %v", err)
	}

	if page.TotalCount != 1 || len(page.Profiles) != 1 {
		t.Fatalf("saved profile did not come back: totalCount=%d profiles=%d body=%s",
			page.TotalCount, len(page.Profiles), raw)
	}
	if got := page.Profiles[0].Name; got != "istio-30s" {
		t.Errorf("name = %q, want %q", got, "istio-30s")
	}
	if got := page.Profiles[0].Owner; got != owner {
		t.Errorf("owner = %q, want %q; the owner column is not being selected", got, owner)
	}
}

func TestGetPerformanceProfilesIncludesSchedule(t *testing.T) {
	db := newMigratedDB(t)
	ppp := &PerformanceProfilePersister{DB: db}

	schedule := mustUUID(t)
	profile := &PerformanceProfile{
		ID:       mustUUID(t),
		Name:     "scheduled-profile",
		Owner:    mustUUID(t),
		Schedule: &schedule,
	}
	if err := ppp.SavePerformanceProfile(profile.ID, profile); err != nil {
		t.Fatalf("SavePerformanceProfile: %v", err)
	}

	byID, err := ppp.GetPerformanceProfile(profile.ID)
	if err != nil {
		t.Fatalf("GetPerformanceProfile: %v", err)
	}
	if byID.Schedule == nil || *byID.Schedule != schedule {
		t.Fatalf("GetPerformanceProfile schedule = %v, want %s", byID.Schedule, schedule)
	}

	raw, err := ppp.GetPerformanceProfiles("", "", "", 0, 10)
	if err != nil {
		t.Fatalf("GetPerformanceProfiles: %v", err)
	}
	var page PerformanceProfilePage
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatalf("unmarshal page: %v", err)
	}
	if len(page.Profiles) != 1 || page.Profiles[0].ID != profile.ID {
		t.Fatalf("saved profile did not come back: body=%s", raw)
	}
	if got := page.Profiles[0].Schedule; got == nil || *got != schedule {
		t.Errorf("listed schedule = %v, want %s", got, schedule)
	}
}

// TestGetPerformanceProfileReadsMigratedColumns covers the single-profile read,
// which carried the same pre-rename column name. Unlike the list path it does
// surface the error, so this one 500'd rather than lying - both are fixed by
// selecting the column AutoMigrate actually creates.
func TestGetPerformanceProfileReadsMigratedColumns(t *testing.T) {
	db := newMigratedDB(t)
	ppp := &PerformanceProfilePersister{DB: db}

	owner := mustUUID(t)
	profile := &PerformanceProfile{
		ID:       mustUUID(t),
		Name:     "consul-15s",
		Owner:    owner,
		Duration: "15s",
	}
	if err := ppp.SavePerformanceProfile(profile.ID, profile); err != nil {
		t.Fatalf("SavePerformanceProfile: %v", err)
	}

	got, err := ppp.GetPerformanceProfile(profile.ID)
	if err != nil {
		t.Fatalf("GetPerformanceProfile: %v", err)
	}
	if got.Name != "consul-15s" {
		t.Errorf("name = %q, want %q", got.Name, "consul-15s")
	}
	if got.Owner != owner {
		t.Errorf("owner = %q, want %q; the owner column is not being selected", got.Owner, owner)
	}
}

func TestGetPerformanceProfileRunHistory(t *testing.T) {
	db := newMigratedDB(t)
	persister := &PerformanceProfilePersister{DB: db}
	profile := PerformanceProfile{ID: mustUUID(t), Owner: mustUUID(t), Name: "target"}
	other := PerformanceProfile{ID: mustUUID(t), Owner: mustUUID(t), Name: "other"}
	require.NoError(t, persister.SavePerformanceProfile(profile.ID, &profile))
	require.NoError(t, persister.SavePerformanceProfile(other.ID, &other))

	earlier := time.Date(2026, 11, 1, 1, 50, 0, 0, time.FixedZone("EDT", -4*60*60))
	later := time.Date(2026, 11, 1, 1, 10, 0, 0, time.FixedZone("EST", -5*60*60))
	wantLastRun := time.Date(2026, 11, 1, 6, 10, 0, 0, time.UTC)
	addResult := func(id core.Uuid, start time.Time) {
		t.Helper()
		result := localMesheryResultDBRepresentation{
			ID: mustUUID(t), Name: "run", PerformanceProfile: &id, TestStartTime: &start,
		}
		require.NoError(t, db.Table("meshery_results").Create(&result).Error)
	}
	addResult(other.ID, later.Add(time.Hour))

	got, err := persister.GetPerformanceProfile(profile.ID)
	require.NoError(t, err)
	require.Zero(t, got.TotalResults)
	require.False(t, got.LastRun.Valid)

	assertHistory := func(count int) {
		t.Helper()
		got, err := persister.GetPerformanceProfile(profile.ID)
		require.NoError(t, err)

		raw, err := persister.GetPerformanceProfiles("", profile.Name, "", 0, 10)
		require.NoError(t, err)
		var page PerformanceProfilePage
		require.NoError(t, json.Unmarshal(raw, &page))
		require.Len(t, page.Profiles, 1)
		for _, result := range []PerformanceProfile{*got, page.Profiles[0]} {
			require.Equal(t, profile.ID, result.ID)
			require.Equal(t, count, result.TotalResults)
			require.True(t, result.LastRun.Valid)
			require.True(t, wantLastRun.Equal(result.LastRun.Time), "last run = %v, want %v", result.LastRun.Time, wantLastRun)
		}
	}

	addResult(profile.ID, later)
	assertHistory(1)
	addResult(profile.ID, earlier)
	assertHistory(2)
}

// TestGetPerformanceProfilesPropagatesQueryError pins the second half of the
// defect: a failing query must be reported, not flattened into an empty page.
// Dropping the gorm errors is what let the column rename go unnoticed.
func TestGetPerformanceProfilesPropagatesQueryError(t *testing.T) {
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: ":memory:"})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	// Deliberately un-migrated: performance_profiles does not exist.
	ppp := &PerformanceProfilePersister{DB: &db}

	raw, err := ppp.GetPerformanceProfiles("", "", "", 0, 10)
	if raw != nil {
		t.Errorf("expected nil raw body on DB error, got %s", raw)
	}
	if err == nil {
		t.Fatalf("expected an error querying a missing table, got body %s", raw)
	}
	if code := mkerrors.GetCode(err); code != ErrDBReadCode {
		t.Errorf("error code = %q, want %q (err: %v)", code, ErrDBReadCode, err)
	}
}

func TestGetPerformanceProfiles_FindDBError(t *testing.T) {
	db := newMigratedDB(t)
	if err := db.Exec("DROP TABLE meshery_results").Error; err != nil {
		t.Fatalf("drop meshery_results: %v", err)
	}
	ppp := &PerformanceProfilePersister{DB: db}

	raw, err := ppp.GetPerformanceProfiles("", "", "", 0, 10)
	if raw != nil {
		t.Errorf("expected nil raw body on DB error, got %s", raw)
	}
	if err == nil {
		t.Fatalf("expected ErrDBRead on missing meshery_results table, got nil")
	}
	if code := mkerrors.GetCode(err); code != ErrDBReadCode {
		t.Errorf("error code = %q, want %q (err: %v)", code, ErrDBReadCode, err)
	}
}

// TestDeletePerformanceProfileRemovesStoredProfile pins the success path: a
// stored profile is deleted and the persister reports the id it removed.
func TestDeletePerformanceProfileRemovesStoredProfile(t *testing.T) {
	db := newMigratedDB(t)
	ppp := &PerformanceProfilePersister{DB: db}

	profile := &PerformanceProfile{ID: mustUUID(t), Name: "linkerd-10s", Owner: mustUUID(t), Duration: "10s"}
	if err := ppp.SavePerformanceProfile(profile.ID, profile); err != nil {
		t.Fatalf("SavePerformanceProfile: %v", err)
	}

	raw, err := ppp.DeletePerformanceProfile(profile.ID)
	if err != nil {
		t.Fatalf("DeletePerformanceProfile: %v", err)
	}

	var deleted PerformanceProfile
	if err := json.Unmarshal(raw, &deleted); err != nil {
		t.Fatalf("unmarshal deleted profile: %v", err)
	}
	if deleted.ID != profile.ID {
		t.Errorf("deleted id = %s, want %s", deleted.ID, profile.ID)
	}

	page, err := ppp.GetPerformanceProfiles("", "", "", 0, 10)
	if err != nil {
		t.Fatalf("GetPerformanceProfiles: %v", err)
	}
	var after PerformanceProfilePage
	if err := json.Unmarshal(page, &after); err != nil {
		t.Fatalf("unmarshal page: %v", err)
	}
	if after.TotalCount != 0 {
		t.Errorf("profile still stored after delete: totalCount=%d", after.TotalCount)
	}
}

// TestDeletePerformanceProfileReportsMissingProfile is the regression test for
// a silent success: deleting an id that was never stored affects no row, which
// gorm does not treat as an error, so the persister marshalled the stub profile
// it had just built (carrying only the caller's id) and the handler answered 200.
// A client could not tell "deleted" from "never existed". It must be not-found.
func TestDeletePerformanceProfileReportsMissingProfile(t *testing.T) {
	db := newMigratedDB(t)
	ppp := &PerformanceProfilePersister{DB: db}

	raw, err := ppp.DeletePerformanceProfile(mustUUID(t))
	if err == nil {
		t.Fatalf("expected a not-found error, got body %s", raw)
	}
	if got := mkerrors.GetCode(err); got != ErrResultNotFoundCode {
		t.Errorf("error code = %q, want %q (err: %v)", got, ErrResultNotFoundCode, err)
	}
	if raw != nil {
		t.Errorf("expected no body for a missing profile, got %s", raw)
	}
}

// TestPerformanceProfilePersister_NilGuards verifies that calling persister methods
// on a nil receiver or an uninitialized DB returns ErrDBConnection rather than panicking.
func TestPerformanceProfilePersister_NilGuards(t *testing.T) {
	cases := []struct {
		name string
		ppp  *PerformanceProfilePersister
	}{
		{name: "nil receiver", ppp: nil},
		{name: "nil db handler", ppp: &PerformanceProfilePersister{DB: nil}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.ppp.GetPerformanceProfiles("", "", "", 0, 10); !errors.Is(err, ErrDBConnection) {
				t.Errorf("GetPerformanceProfiles: expected ErrDBConnection, got %v", err)
			}
			if got, err := tc.ppp.GetPerformanceProfile(mustUUID(t)); !errors.Is(err, ErrDBConnection) || got != nil {
				t.Errorf("GetPerformanceProfile: expected (nil, ErrDBConnection), got (%v, %v)", got, err)
			}
			if _, err := tc.ppp.DeletePerformanceProfile(mustUUID(t)); !errors.Is(err, ErrDBConnection) {
				t.Errorf("DeletePerformanceProfile: expected ErrDBConnection, got %v", err)
			}
			if err := tc.ppp.SavePerformanceProfile(mustUUID(t), &PerformanceProfile{}); !errors.Is(err, ErrDBConnection) {
				t.Errorf("SavePerformanceProfile: expected ErrDBConnection, got %v", err)
			}
		})
	}
}

// TestGetPerformanceProfile_NotFound verifies that requesting a non-existent profile ID
// returns nil (not a pointer to an empty struct) and an error with ErrResultNotFoundCode.
func TestGetPerformanceProfile_NotFound(t *testing.T) {
	db := newMigratedDB(t)
	ppp := &PerformanceProfilePersister{DB: db}

	id := mustUUID(t)
	got, err := ppp.GetPerformanceProfile(id)
	if got != nil {
		t.Errorf("expected nil profile for missing id, got %+v", got)
	}
	if err == nil {
		t.Fatalf("expected ErrResultNotFound, got nil error")
	}
	if code := mkerrors.GetCode(err); code != ErrResultNotFoundCode {
		t.Errorf("error code = %q, want %q (err: %v)", code, ErrResultNotFoundCode, err)
	}
}

// TestGetPerformanceProfile_DBError verifies that when a database read fails,
// ErrDBRead is returned with a nil profile pointer.
func TestGetPerformanceProfile_DBError(t *testing.T) {
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: ":memory:"})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	// Deliberately un-migrated: performance_profiles table does not exist.
	ppp := &PerformanceProfilePersister{DB: &db}

	got, err := ppp.GetPerformanceProfile(mustUUID(t))
	if got != nil {
		t.Errorf("expected nil profile on DB error, got %+v", got)
	}
	if err == nil {
		t.Fatalf("expected ErrDBRead on unmigrated table, got nil error")
	}
	if code := mkerrors.GetCode(err); code != ErrDBReadCode {
		t.Errorf("error code = %q, want %q (err: %v)", code, ErrDBReadCode, err)
	}
}

// TestDeletePerformanceProfile_DBError verifies that when a database delete fails,
// ErrDBDelete is returned with nil body.
func TestDeletePerformanceProfile_DBError(t *testing.T) {
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: ":memory:"})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	// Deliberately un-migrated: performance_profiles table does not exist.
	ppp := &PerformanceProfilePersister{DB: &db}

	raw, err := ppp.DeletePerformanceProfile(mustUUID(t))
	if raw != nil {
		t.Errorf("expected nil raw body on DB error, got %s", raw)
	}
	if err == nil {
		t.Fatalf("expected ErrDBDelete on unmigrated table, got nil error")
	}
	if code := mkerrors.GetCode(err); code != ErrDBDeleteCode {
		t.Errorf("error code = %q, want %q (err: %v)", code, ErrDBDeleteCode, err)
	}
}

// TestSavePerformanceProfile_NilGuard verifies that passing a nil profile to
// SavePerformanceProfile returns an ErrInvalidPerformanceProfile coded error
// rather than panicking or returning an uncoded error.
func TestSavePerformanceProfile_NilGuard(t *testing.T) {
	db := newMigratedDB(t)
	ppp := &PerformanceProfilePersister{DB: db}

	err := ppp.SavePerformanceProfile(mustUUID(t), nil)
	if err == nil {
		t.Fatalf("expected error when saving nil profile, got nil")
	}
	if code := mkerrors.GetCode(err); code != ErrInvalidPerformanceProfileCode {
		t.Errorf("error code = %q, want %q (err: %v)", code, ErrInvalidPerformanceProfileCode, err)
	}
}

func TestSavePerformanceProfile_DBErrors(t *testing.T) {
	t.Run("update error returns ErrDBPut", func(t *testing.T) {
		db, err := database.New(database.Options{Engine: database.SQLITE, Filename: ":memory:"})
		if err != nil {
			t.Fatalf("open database: %v", err)
		}
		ppp := &PerformanceProfilePersister{DB: &db}

		profile := &PerformanceProfile{ID: mustUUID(t), Name: "unmigrated"}
		err = ppp.SavePerformanceProfile(profile.ID, profile)
		if err == nil {
			t.Fatalf("expected ErrDBPut on unmigrated table, got nil")
		}
		if code := mkerrors.GetCode(err); code != ErrDBPutCode {
			t.Errorf("error code = %q, want %q (err: %v)", code, ErrDBPutCode, err)
		}
	})

	t.Run("create error returns ErrDBCreate", func(t *testing.T) {
		db := newMigratedDB(t)
		if err := db.Exec(`CREATE TRIGGER block_perf_profile_insert BEFORE INSERT ON performance_profiles BEGIN SELECT RAISE(ABORT, 'insert blocked'); END`).Error; err != nil {
			t.Fatalf("create trigger: %v", err)
		}
		ppp := &PerformanceProfilePersister{DB: db}

		profile := &PerformanceProfile{ID: mustUUID(t), Name: "blocked", Owner: mustUUID(t), Duration: "10s"}
		err := ppp.SavePerformanceProfile(profile.ID, profile)
		if err == nil {
			t.Fatalf("expected ErrDBCreate when insert fails, got nil")
		}
		if code := mkerrors.GetCode(err); code != ErrDBCreateCode {
			t.Errorf("error code = %q, want %q (err: %v)", code, ErrDBCreateCode, err)
		}
	})
}
